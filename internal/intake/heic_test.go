package intake

// testdata: tram.heic is the app's tram drawing, 800×600 in Display P3 with a
// capture time and place, and tram-copy.jpg a recompression of it.
// turned.heic is four coloured quarters, 640×480 as stored, to be shown turned
// a quarter clockwise. All were made with macOS sips.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"image"
	"image/jpeg"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"

	"travel-album/internal/album"
	"travel-album/internal/blob/blobtest"
	"travel-album/internal/match"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ftyp is a file type box with the given brands.
func ftyp(major string, compatible ...string) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(16+4*len(compatible)))
	b = append(b, "ftyp"+major+"\x00\x00\x00\x00"+strings.Join(compatible, "")...)
	return append(b, make([]byte, 32)...)
}

func TestIsHEIC(t *testing.T) {
	for name, c := range map[string]struct {
		b    []byte
		want bool
	}{
		"iPhone":         {ftyp("heic", "mif1", "heic"), true},
		"10-bit":         {ftyp("heix", "mif1"), true},
		"generic":        {ftyp("mif1", "mif1", "heic"), true},
		"generic alone":  {ftyp("mif1", "mif1", "miaf"), false},
		"AVIF":           {ftyp("avif", "mif1", "miaf"), false},
		"generic AVIF":   {ftyp("mif1", "avif", "heic"), false},
		"MP4":            {ftyp("isom", "mp41", "heic"), false},
		"QuickTime":      {ftyp("qt  "), false},
		"image sequence": {ftyp("msf1", "hevc"), false},
		"short":          {[]byte("\x00\x00\x00\x18ftyphe"), false},
		"box of size 2":  {append([]byte("\x00\x00\x00\x02ftypheic"), make([]byte, 8)...), false},
		"box past end":   {append([]byte("\xff\xff\xff\xffftypmif1\x00\x00\x00\x00"), "heic"...), true},
		"JPEG":           {turned(20, 20, 1), false},
		"nothing at all": {nil, false},
	} {
		if got := IsHEIC(c.b); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func decodeJPEG(t *testing.T, b []byte) image.Image {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// quarter names the colour in the middle of a quarter of img.
func quarter(img image.Image, x, y int) string {
	r, g, _, _ := img.At(img.Bounds().Dx()*(1+2*x)/4, img.Bounds().Dy()*(1+2*y)/4).RGBA()
	switch {
	case r > 0x8000 && g > 0x8000:
		return "yellow"
	case r > 0x8000:
		return "red"
	case g > 0x8000:
		return "green"
	}
	return "blue"
}

func TestConvertTurnsOnce(t *testing.T) {
	out, err := convert(context.Background(), fixture(t, "turned.heic"))
	if err != nil {
		t.Fatal(err)
	}
	img := decodeJPEG(t, out.JPEG)
	if out.Width != 480 || out.Height != 640 || img.Bounds().Size() != image.Pt(480, 640) {
		t.Fatal(out.Width, out.Height, img.Bounds())
	}
	// Stored red, green / blue, yellow.
	got := []string{quarter(img, 0, 0), quarter(img, 1, 0), quarter(img, 0, 1), quarter(img, 1, 1)}
	if strings.Join(got, " ") != "blue red yellow green" {
		t.Fatal(got)
	}
	// The JPEG carries no orientation of its own to turn it again.
	if o := album.ReadExif(out.JPEG).Orientation; o != 0 {
		t.Fatal(o)
	}
}

type memory struct{ got album.Incoming }

func (m *memory) record(_ context.Context, in album.Incoming, stored bool) (album.Admission, error) {
	if !stored {
		return album.Admission{}, nil
	}
	m.got = in
	return album.Admission{Result: album.Added}, nil
}

func add(t *testing.T, data []byte) (album.Incoming, []byte, []byte) {
	t.Helper()
	blobs, m := &blobtest.Memory{}, &memory{}
	p, _, err := Add(context.Background(), blobs, Image{Data: data, Name: "a.heic"}, m.record)
	if err != nil {
		t.Fatal(err)
	}
	read := func(url string) []byte {
		if url == "" {
			return nil
		}
		r, _, err := blobs.Get(context.Background(), strings.TrimPrefix(url, "/uploads/"))
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		b.ReadFrom(r)
		return b.Bytes()
	}
	return m.got, read(p.URL), read(p.Thumb)
}

func TestAddHEIC(t *testing.T) {
	file := fixture(t, "tram.heic")
	got, stored, thumb := add(t, file)
	sum := sha256.Sum256(file)
	pr := got.Print
	if !strings.HasSuffix(got.Photo.URL, ".jpg") || pr.SHA256 != hex.EncodeToString(sum[:]) || pr.SrcFormat != "heic" ||
		pr.SrcBytes != int64(len(file)) || pr.Bytes != int64(len(stored)) ||
		pr.Width != 800 || pr.Height != 600 || pr.SrcWidth != 800 || pr.SrcHeight != 600 {
		t.Fatalf("%s %+v", got.Photo.URL, pr)
	}
	p := got.Photo
	if p.TakenAt == nil || !p.TakenAt.Equal(time.Date(2026, 5, 14, 16, 20, 31, 0, time.UTC)) ||
		p.Lat == nil || *p.Lat < 38.70 || *p.Lat > 38.71 || p.Lng == nil || *p.Lng > -9.13 || *p.Lng < -9.14 {
		t.Fatal(p.TakenAt, p.Lat, p.Lng)
	}
	// The wide colours are described in both copies.
	for name, b := range map[string][]byte{"stored": stored, "thumb": thumb} {
		decodeJPEG(t, b)
		if !bytes.Contains(b, []byte(iccMark)) {
			t.Error(name, "has no colour profile")
		}
	}
	if size := decodeJPEG(t, thumb).Bounds().Size(); size != image.Pt(480, 360) {
		t.Fatal(size)
	}

	copied, _, _ := add(t, fixture(t, "tram-copy.jpg"))
	// The recompressed copy is the same picture at the same size; the HEIC
	// file is smaller, being better compressed, so neither replaces the other
	// on size alone.
	if v := match.Compare(pr, copied.Print); v != match.Same {
		t.Fatal(v, match.Measure(pr, copied.Print))
	}
	if match.Better(copied.Print, pr) {
		t.Fatal("the copy would replace the original")
	}
	// A poorer, smaller copy.
	small := copied.Print
	small.Width, small.Height = 400, 300
	if !match.Better(pr, small) || match.Better(small, pr) {
		t.Fatal("the fuller picture is not the better one")
	}
}

// grown claims a far larger picture than the file holds.
func grown(b []byte) []byte {
	b = bytes.Clone(b)
	for rest := b; ; {
		i := bytes.Index(rest, []byte("ispe"))
		if i < 0 {
			return b
		}
		binary.BigEndian.PutUint32(rest[i+8:], 60000)
		binary.BigEndian.PutUint32(rest[i+12:], 60000)
		rest = rest[i+16:]
	}
}

func TestHostileHEIC(t *testing.T) {
	file := fixture(t, "tram.heic")
	bad := map[string][]byte{
		"header only": file[:64],
		"cut short":   file[:len(file)/2],
		"huge":        grown(file),
		"brands only": ftyp("heic"),
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range 8 {
		b := bytes.Clone(file)
		for range 40 {
			b[32+rng.IntN(len(b)-32)] ^= byte(1 << rng.IntN(8))
		}
		bad["flipped "+string(rune('a'+i))] = b
	}
	for name, b := range bad {
		out, err := convert(context.Background(), b)
		// Damage to the picture data alone may still decode.
		if strings.HasPrefix(name, "flipped") && err == nil {
			decodeJPEG(t, out.JPEG)
		} else if !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	blobs := &blobtest.Memory{}
	if _, _, err := Add(context.Background(), blobs, Image{Data: file[:len(file)/2]}, (&memory{}).record); !errors.Is(err, ErrUnreadable) || blobs.Len() != 0 {
		t.Fatal(err, blobs.Len())
	}
}

func TestConvertStops(t *testing.T) {
	file := fixture(t, "tram.heic")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := convert(cancelled, file); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	defer func(d time.Duration) { workerTime = d }(workerTime)
	workerTime = time.Microsecond
	if _, err := runWorker(context.Background(), file); err == nil {
		t.Fatal("no time limit")
	}
}

// HEIC is only ever parsed by the converter.
func TestShrinkLeavesHEIC(t *testing.T) {
	if _, ok := Shrink(fixture(t, "tram.heic"), 100); ok {
		t.Fatal("parsed in this process")
	}
}
