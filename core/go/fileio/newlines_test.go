package fileio

import "testing"

func TestNewlines(t *testing.T) {
	const in, want = "a\r\nb\rc\nd\r\r\ne", "a\nb\nc\nd\n\ne"
	if got := Newlines(in); got != want {
		t.Errorf("Newlines(%q) = %q, want %q", in, got, want)
	}
}
