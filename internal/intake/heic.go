package intake

// HEIC photos are converted to JPEG before anything else looks at them. The
// decoder parses untrusted files and cannot be interrupted or capped from
// outside, so it runs in a child process: this same program, started again with
// an empty environment (no credentials), which is killed when it takes too long
// and ends itself when it grows too big. A crash there is only a refused file.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"io"
	"math"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"time"

	"github.com/gen2brain/h265/heic"

	"travel-album/internal/match"
)

const (
	// storedSize is the long side of the JPEG kept for a converted photo.
	storedSize    = 2560
	storedQuality = 90

	workerEnv = "ALBUM_HEIC_WORKER"
	// A worker over this much memory ends itself. A 48 MP photo needs about
	// a third of it.
	workerMemory = 1536 << 20
)

// workerTime is how long one conversion may take. Tests lower it.
var workerTime = 60 * time.Second

// ErrUnreadable means a file says it is HEIC but cannot be turned into a picture.
var ErrUnreadable = errors.New("This HEIC photo could not be read")

// IsHEIC reports whether b begins like a HEIC still picture. The box that says
// so is shared with AVIF and with video, which are not.
func IsHEIC(b []byte) bool {
	if len(b) < 16 || string(b[4:8]) != "ftyp" {
		return false
	}
	n := int(min(uint64(binary.BigEndian.Uint32(b)), uint64(len(b))))
	if n < 16 {
		return false
	}
	still := func(brand string) bool {
		return brand == "heic" || brand == "heix" || brand == "heim" || brand == "heis"
	}
	major := string(b[8:12])
	if still(major) {
		return true
	}
	if major != "mif1" { // the generic brand: the others say what is inside
		return false
	}
	found := false
	for i := 16; i+4 <= n; i += 4 {
		switch brand := string(b[i : i+4]); {
		case brand == "avif" || brand == "avis":
			return false
		case still(brand):
			found = true
		}
	}
	return found
}

// Accepts reports whether b looks like a picture that can be added.
func Accepts(b []byte) bool { return Ext(b) != "" || IsHEIC(b) }

// converted is what a worker answers with.
type converted struct {
	Width, Height int    // of the original, upright
	Profile       []byte // the ICC profile the JPEG carries, if any
	JPEG          []byte
}

// runWorker converts a HEIC file in a child process.
func runWorker(ctx context.Context, data []byte) (out converted, err error) {
	exe := "/proc/self/exe" // still this program if the file was replaced
	if runtime.GOOS != "linux" {
		if exe, err = os.Executable(); err != nil {
			return out, err
		}
	}
	limited, cancel := context.WithTimeout(ctx, workerTime)
	defer cancel()
	cmd := exec.CommandContext(limited, exe)
	cmd.Env = []string{workerEnv + "=1"}
	cmd.Stdin = bytes.NewReader(data)
	var stdout bytes.Buffer
	stderr := &head{max: 500}
	cmd.Stdout, cmd.Stderr = &stdout, stderr
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		return out, fmt.Errorf("start the HEIC converter: %w", err)
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		why, _, _ := strings.Cut(stderr.String(), "\n")
		return out, fmt.Errorf("%w (%v %s)", ErrUnreadable, err, why)
	}
	if err := gob.NewDecoder(&stdout).Decode(&out); err != nil {
		return out, fmt.Errorf("%w (%v)", ErrUnreadable, err)
	}
	return out, nil
}

// head keeps the start of what is written to it.
type head struct {
	bytes.Buffer
	max int
}

func (h *head) Write(p []byte) (int, error) {
	h.Buffer.Write(p[:min(len(p), max(0, h.max-h.Len()))])
	return len(p), nil
}

// A worker is this program started again, so it is caught before main (or a
// test's main) runs.
func init() {
	if os.Getenv(workerEnv) != "1" {
		return
	}
	debug.SetMemoryLimit(workerMemory * 2 / 3)
	go watchMemory()
	if err := work(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func watchMemory() {
	s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	for range time.Tick(10 * time.Millisecond) {
		metrics.Read(s)
		if s[0].Value.Uint64()-s[1].Value.Uint64() > workerMemory {
			fmt.Fprintln(os.Stderr, "too much memory")
			os.Exit(3)
		}
	}
}

// work reads a HEIC file and writes it converted: upright, no longer than
// storedSize, its colours described.
func work(r io.Reader, w io.Writer) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	cfg, err := heic.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return errors.New("picture too large")
	}
	// AutoRotate applies the container's rotation, the only one that counts.
	img, colour, err := heic.DecodeColor(bytes.NewReader(data), heic.Options{AutoRotate: true, FrameSizeLimit: maxPixels})
	if err != nil {
		return err
	}
	full := opaque(img)
	out := converted{Width: full.Rect.Dx(), Height: full.Rect.Dy()}
	if long := max(out.Width, out.Height); long > storedSize {
		full = match.Average(full, max(1, out.Width*storedSize/long), max(1, out.Height*storedSize/long))
	}
	switch {
	case rgbProfile(colour.ICCP):
		out.Profile = colour.ICCP
	case colour.Primaries == primariesP3:
		p3ToSRGB(full)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, full, &jpeg.Options{Quality: storedQuality}); err != nil {
		return err
	}
	out.JPEG = withProfile(buf.Bytes(), out.Profile)
	return gob.NewEncoder(w).Encode(out)
}

// opaque is img on white. An opaque NRGBA, the usual result, is laid out as
// RGBA is, so it is not copied.
func opaque(img image.Image) *image.RGBA {
	if n, ok := img.(*image.NRGBA); ok && n.Opaque() && n.Rect.Min == (image.Point{}) {
		return &image.RGBA{Pix: n.Pix, Stride: n.Stride, Rect: n.Rect}
	}
	r := img.Bounds()
	full := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(full, full.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(full, full.Bounds(), img, r.Min, draw.Over)
	return full
}

const (
	primariesP3 = 12 // Display P3 in the file's colour description
	maxProfile  = 1 << 20
	iccMark     = "ICC_PROFILE\x00"
	iccChunk    = 65535 - 2 - len(iccMark) - 2
)

func rgbProfile(p []byte) bool {
	return len(p) >= 128 && len(p) <= maxProfile && string(p[16:20]) == "RGB "
}

// withProfile puts an ICC profile into a JPEG just written by this program, so
// that browsers show its colours as meant.
func withProfile(b, profile []byte) []byte {
	if len(profile) == 0 || len(b) < 2 {
		return b
	}
	count := (len(profile) + iccChunk - 1) / iccChunk
	out := append([]byte(nil), b[:2]...)
	for i := range count {
		part := profile[i*iccChunk : min(len(profile), (i+1)*iccChunk)]
		out = append(out, 0xFF, 0xE2)
		out = binary.BigEndian.AppendUint16(out, uint16(2+len(iccMark)+2+len(part)))
		out = append(out, iccMark...)
		out = append(out, byte(i+1), byte(count))
		out = append(out, part...)
	}
	return append(out, b[2:]...)
}

// p3ToSRGB converts Display P3 pixels, for a file that names its colours
// without carrying a profile. The two share their tone curve.
func p3ToSRGB(img *image.RGBA) {
	var linear [256]float64
	for i := range linear {
		v := float64(i) / 255
		if v <= 0.04045 {
			linear[i] = v / 12.92
		} else {
			linear[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	var curve [4097]uint8
	for i := range curve {
		v := float64(i) / 4096
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = 1.055*math.Pow(v, 1/2.4) - 0.055
		}
		curve[i] = uint8(math.Round(v * 255))
	}
	enc := func(v float64) uint8 { return curve[int(max(0, min(1, v))*4096+0.5)] }
	for i := 0; i+4 <= len(img.Pix); i += 4 {
		p := img.Pix[i : i+3 : i+3]
		r, g, b := linear[p[0]], linear[p[1]], linear[p[2]]
		p[0] = enc(1.2249401*r - 0.2249404*g)
		p[1] = enc(-0.0420569*r + 1.0420571*g)
		p[2] = enc(-0.0196376*r - 0.0786361*g + 1.0982735*b)
	}
}
