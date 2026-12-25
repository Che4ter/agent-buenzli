package logappend

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hook.log")
	for _, line := range []string{"one\n", "two\n"} {
		if err := Line(path, []byte(line)); err != nil {
			t.Fatalf("Line(%q) = %v", line, err)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "one\ntwo\n" {
		t.Errorf("the log holds %q, %v, want both lines", data, err)
	}
	if err := Line(filepath.Join(path, "below-a-file"), []byte("x\n")); err == nil {
		t.Error("Line(a path below a file) = nil, want an error")
	}
}
