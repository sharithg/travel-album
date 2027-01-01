package match

import (
	"testing"
	"time"
)

func TestCompare(t *testing.T) {
	src := frame(scene(1, 2000, 1500))
	base := printOf(src, 92)
	expect := func(name string, want Verdict, a, b Print) {
		t.Helper()
		if got := Compare(a, b); got != want {
			t.Errorf("%s: %d, want %d: %+v", name, got, want, Measure(a, b))
		}
	}
	whatsapp := printOf(resample(src, 1600), 70)
	expect("resized copy", Same, base, whatsapp)
	expect("recompressed", Same, base, printOf(src, 40))
	expect("another picture", Different, base, printOf(frame(scene(2, 2000, 1500)), 92))
	expect("something moved", Similar, printOf(subject(src, 0.4, 0.04), 90), printOf(subject(src, 0.43, 0.04), 90))
	expect("cropped", Similar, base, printOf(part(src, 0.01, 0.01, 0.98, 0.98), 92))
	expect("brightened", Similar, base, printOf(brighten(src, 12), 92))

	at := time.Date(2026, 5, 12, 10, 0, 0, 0, time.UTC)
	later := at.Add(time.Second)
	one, two, timed := base, whatsapp, base
	one.TakenAt, two.TakenAt, timed.TakenAt = &at, &later, &at
	expect("two shutter presses", Similar, one, two)
	expect("copy that lost its time", Same, one, whatsapp)
	expect("same time", Same, one, timed)

	low := whatsapp
	low.LowDetail = true
	expect("too little detail", Similar, base, low)
	flat := clone(src)
	for i := range flat.Pix {
		flat.Pix[i] = 200
	}
	if !printOf(flat, 90).LowDetail || base.LowDetail {
		t.Error("detail misjudged")
	}

	file := Print{SHA256: "a"}
	expect("same file, undecodable", Exact, file, file)
	expect("unknown", Different, Print{}, Print{})
	expect("undecodable", Different, file, base)

	if !Better(base, whatsapp) || Better(whatsapp, base) {
		t.Error("more pixels is better")
	}
	squeezed := printOf(src, 40)
	if !Better(base, squeezed) || Better(squeezed, base) {
		t.Error("less compressed is better")
	}
}
