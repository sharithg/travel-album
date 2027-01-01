package drive

import (
	"bytes"
	"testing"
)

func TestSeal(t *testing.T) {
	s := &Service{cfg: Config{Key: bytes.Repeat([]byte{1}, 32)}}
	a, err := s.seal(purposeToken, []byte("refresh-me"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.seal(purposeToken, []byte("refresh-me"))
	if bytes.Equal(a, b) || bytes.Contains(a, []byte("refresh-me")) {
		t.Fatal("weak sealing")
	}
	if got, err := s.unseal(purposeToken, a); err != nil || string(got) != "refresh-me" {
		t.Fatal(string(got), err)
	}
	if _, err := s.unseal(purposeFlow, a); err == nil {
		t.Fatal("opened for another purpose")
	}
	a[len(a)-1] ^= 1
	if _, err := s.unseal(purposeToken, a); err == nil {
		t.Fatal("opened a changed value")
	}
	other := &Service{cfg: Config{Key: bytes.Repeat([]byte{2}, 32)}}
	if _, err := other.unseal(purposeToken, b); err == nil {
		t.Fatal("opened with another key")
	}
}

func TestSized(t *testing.T) {
	for in, want := range map[string]string{
		"https://lh3.googleusercontent.com/drive-storage/abc=s220": "https://lh3.googleusercontent.com/drive-storage/abc=s2560",
		"https://drive.google.com/thumbnail?id=1&sz=w200":          "https://drive.google.com/thumbnail?id=1&sz=w2560",
		"https://lh3.googleusercontent.com/abc":                    "https://lh3.googleusercontent.com/abc=s2560",
	} {
		if got := sized(in, 2560); got != want {
			t.Error(got)
		}
	}
}
