package match

import "testing"

func TestBetterAfterConversion(t *testing.T) {
	jpeg := Print{Width: 4032, Height: 3024, SrcWidth: 4032, SrcHeight: 3024, SrcBytes: 2_000_000, SrcFormat: "jpeg", Bytes: 2_000_000}
	// A converted original: its stored file is bigger, which says nothing.
	converted := jpeg
	converted.SrcFormat, converted.SrcBytes, converted.Bytes = "heic", 1_500_000, 5_000_000
	if Better(converted, jpeg) || Better(jpeg, converted) {
		t.Error("sizes of different formats were compared")
	}
	// Drive's smaller copy of a bigger original does not oust a file held whole.
	drive := jpeg
	drive.SrcWidth, drive.SrcHeight, drive.SrcBytes = 8064, 6048, 9_000_000
	if Better(drive, jpeg) {
		t.Error("an original's size replaced an equal picture")
	}
	larger := converted
	larger.Width, larger.Height, larger.SrcWidth, larger.SrcHeight = 8064, 6048, 8064, 6048
	if !Better(larger, jpeg) || Better(jpeg, larger) {
		t.Error("a larger original did not win")
	}
}
