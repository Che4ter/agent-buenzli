//go:build unix

package vetchanged

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOutputOverTheCapIsNotRead(t *testing.T) {
	logs := logLines(t)
	bin := t.TempDir()
	// a go that prints more than outputCap of go vet -json output
	script := "#!/bin/sh\n/usr/bin/env head -c 2000000 /dev/zero >&2\n"
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir := t.TempDir()
	run, err := goTools{}.vet(t.Context(), dir, "example.com/m")
	if !errors.Is(err, errCut) {
		t.Fatalf("vet = %d bytes of stderr, %v, want %v", len(run.stderr), err, errCut)
	}
	toolSkip(t.Context(), dir, "vet", ".", err)
	recs := logs()
	if len(recs) != 1 || recs[0]["outcome"] != "skipped" || recs[0]["reason"] != "output over the cap" {
		t.Errorf("log = %v, want one skipped line with reason %q", recs, "output over the cap")
	}
}

// TestImportPathThroughASymlink: the go command takes its folder from $PWD only when that is the
// folder it runs in, so an absolute path through a linked module folder lies outside the module.
func TestImportPathThroughASymlink(t *testing.T) {
	real := module(t, map[string]string{"a.go": "package m\n", "sub/a.go": "package sub\n"})
	link := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PWD", t.TempDir())
	t.Setenv("GOWORK", "off")
	for dir, want := range map[string]string{link: "example.com/m", filepath.Join(link, "sub"): "example.com/m/sub"} {
		got, err := goTools{}.importPath(t.Context(), link, dir)
		if err != nil || got != want {
			t.Errorf("importPath(%q, %q) = %q, %v, want %q, nil", link, dir, got, err, want)
		}
	}
}
