package album

import (
	"encoding/binary"
	"os"
	"testing"
	"time"
)

func heicFixture(t testing.TB) []byte {
	b, err := os.ReadFile("../intake/testdata/tram.heic")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestReadExifHEIC(t *testing.T) {
	x := ReadExif(heicFixture(t))
	if x.TakenAt == nil || !x.TakenAt.Equal(time.Date(2026, 5, 14, 16, 20, 31, 0, time.UTC)) ||
		x.Lat == nil || x.Lng == nil || *x.Lat < 38.70 || *x.Lat > 38.71 || *x.Lng > -9.13 || *x.Lng < -9.14 || x.Orientation != 0 {
		t.Fatalf("%+v", x)
	}
}

// Whatever is cut off or overwritten, reading it must not panic.
func TestReadExifHEICDamaged(t *testing.T) {
	b := heicFixture(t)
	for n := range 8000 {
		ReadExif(b[:n])
	}
	for _, v := range []uint32{0, 1, 7, 1 << 20, 1<<32 - 1} {
		for i := 0; i < 8000; i++ {
			c := append([]byte(nil), b...)
			binary.BigEndian.PutUint32(c[i:], v)
			ReadExif(c)
		}
	}
}

func FuzzReadHEIF(f *testing.F) {
	f.Add(heicFixture(f))
	f.Fuzz(func(t *testing.T, b []byte) { readHEIF(b) })
}
