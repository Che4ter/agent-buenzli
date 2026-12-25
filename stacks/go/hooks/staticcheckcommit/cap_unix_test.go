//go:build unix

package staticcheckcommit

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOutputOverTheCapIsNotRead(t *testing.T) {
	dir := t.TempDir()
	tool := filepath.Join(dir, "staticcheck")
	// more than outputCap of standard output
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nhead -c 5000000 /dev/zero\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := runStaticcheck(t.Context(), dir, os.Environ(), []string{tool}, []string{"."})
	if !errors.Is(err, errCut) {
		t.Errorf("runStaticcheck = %d findings, %v, want %v", len(res.findings), err, errCut)
	}
}
