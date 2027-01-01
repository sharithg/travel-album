package album

import (
	"encoding/binary"
	"testing"
	"time"
)

// exifJPEG builds a JPEG with DateTimeOriginal and a GPS position.
func exifJPEG(o binary.AppendByteOrder, date, latRef, lngRef string) []byte {
	mark := "II"
	if o.String() == "BigEndian" {
		mark = "MM"
	}
	u16, u32 := o.AppendUint16, o.AppendUint32
	entry := func(b []byte, tag, typ uint16, count, value uint32) []byte {
		return u32(u32(u16(u16(b, tag), typ), count), value)
	}
	ascii := func(b []byte, tag uint16, s string) []byte {
		v := [4]byte{}
		copy(v[:], s)
		return append(u32(u16(u16(b, tag), 2), 2), v[:]...)
	}
	const ifd0, exifIFD, gpsIFD = 8, 8 + 2 + 2*12 + 4, 8 + 30 + 2 + 12 + 4
	const dateAt = gpsIFD + 2 + 4*12 + 4
	const latAt, lngAt = dateAt + 20, dateAt + 20 + 24
	b := u32(u16([]byte(mark), 42), ifd0)
	b = u16(b, 2)
	b = entry(b, tagExifIFD, typeLong, 1, exifIFD)
	b = entry(b, tagGPSIFD, typeLong, 1, gpsIFD)
	b = u32(b, 0)
	b = u16(b, 1)
	b = entry(b, tagDateOrig, typeASCII, 20, dateAt)
	b = u32(b, 0)
	b = u16(b, 4)
	b = ascii(b, 1, latRef)
	b = entry(b, 2, typeRat, 3, latAt)
	b = ascii(b, 3, lngRef)
	b = entry(b, 4, typeRat, 3, lngAt)
	b = u32(b, 0)
	b = append(append(b, date...), 0)
	for _, n := range []uint32{38, 42, 36, 9, 7, 48} {
		b = u32(u32(b, n), 1)
	}
	seg := append([]byte("Exif\x00\x00"), b...)
	out := binary.BigEndian.AppendUint16([]byte{0xFF, 0xD8, 0xFF, 0xE1}, uint16(len(seg)+2))
	return append(append(out, seg...), 0xFF, 0xD9)
}

func TestReadExif(t *testing.T) {
	for _, o := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
		full := exifJPEG(o, "2026:05:12 15:10:30", "N", "W")
		x := ReadExif(full)
		if x.TakenAt == nil || !x.TakenAt.Equal(time.Date(2026, 5, 12, 15, 10, 30, 0, time.UTC)) {
			t.Fatalf("%v: date %v", o, x.TakenAt)
		}
		if x.Lat == nil || *x.Lat < 38.71 || *x.Lat > 38.72 || x.Lng == nil || *x.Lng > -9.12 || *x.Lng < -9.14 {
			t.Fatalf("%v: position %v %v", o, x.Lat, x.Lng)
		}
		for n := range full { // every truncation must be harmless
			ReadExif(full[:n])
		}
		for i := range full { // as must every corrupted byte
			bad := append([]byte(nil), full...)
			bad[i] = 0xFF
			ReadExif(bad)
		}
	}
	for _, in := range [][]byte{nil, []byte("not a jpeg"), {0xFF, 0xD8, 0xFF, 0xE1, 0, 1}, {0xFF, 0xD8, 0xFF, 0xE1, 0xFF, 0xFF}} {
		if x := ReadExif(in); x.TakenAt != nil || x.Lat != nil {
			t.Fatalf("%q: got %+v", in, x)
		}
	}
	if x := ReadExif(exifJPEG(binary.BigEndian, "0000:00:00 00:00:00", "N", "E")); x.TakenAt != nil {
		t.Fatalf("zero date accepted: %v", x.TakenAt)
	}
}

func photo(id, when string) Photo {
	p := Photo{ID: id, URL: "/uploads/" + id}
	if when != "" {
		v, err := time.Parse("2006-01-02 15:04", when)
		if err != nil {
			panic(err)
		}
		p.TakenAt = &v
	}
	return p
}

func TestImportSortBuild(t *testing.T) {
	var tr Trip
	for _, p := range []Photo{
		photo("c", "2026-05-13 09:00"), photo("b", "2026-05-12 10:30"), photo("a", "2026-05-12 10:00"),
		photo("d", "2026-05-12 18:00"), photo("u", ""),
	} {
		tr.AddPhoto(p)
	}
	if len(tr.Days) != 2 || tr.Days[0].Date != "2026-05-12" {
		t.Fatalf("days %+v", tr.Days)
	}
	tr.Build()
	if len(tr.Moments) != 3 {
		t.Fatalf("want 3 moments, got %+v", tr.Moments)
	}
	if tr.Photo("a").MomentID != tr.Photo("b").MomentID || tr.Photo("u").MomentID != "" {
		t.Fatal("grouping wrong")
	}
	tr.Build()
	if len(tr.Moments) != 3 {
		t.Fatal("build is not idempotent")
	}
	tr.AddPhoto(photo("e", "2026-05-12 11:00"))
	tr.Build()
	if len(tr.Moments) != 3 || tr.Photo("e").MomentID != tr.Photo("a").MomentID {
		t.Fatal("late photo should join its moment")
	}
	old := tr.Photo("d").MomentID
	tr.MovePhoto("d", "2026-05-14")
	if tr.Moment(old) != nil || len(tr.Days) != 3 {
		t.Fatal("emptied automatic moment should go")
	}
	tr.MovePhoto("u", "2026-05-14")
	tr.Build()
	tr.Build()
	if len(tr.Moments) != 3 || tr.Photo("u").MomentID == "" || tr.Photo("u").MomentID != tr.Photo("d").MomentID {
		t.Fatalf("hand-placed photos: %+v", tr.Moments)
	}
}

func TestSeed(t *testing.T) {
	trips := Seed()
	for i, want := range []int{64, 41, 87} {
		if got := trips[i].PhotoCount(); got != want {
			t.Errorf("%s: %d photos, want %d", trips[i].Name, got, want)
		}
	}
	p := trips[0]
	if len(p.Days) != 5 || len(p.Moments) != 9 || p.DateRange() != "12 to 16 May 2026" {
		t.Fatalf("portugal: %d days, %d moments, %q", len(p.Days), len(p.Moments), p.DateRange())
	}
	for i, want := range []int{14, 12, 16, 9, 7} {
		n := 0
		for _, m := range p.DayMoments(p.Days[i].Date) {
			n += p.MomentCount(m)
		}
		if n != want {
			t.Errorf("day %d: %d, want %d", i+1, n, want)
		}
	}
}
