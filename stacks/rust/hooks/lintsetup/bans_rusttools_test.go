//go:build rusttools

package lintsetup

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/internal/rusttest"
)

// TestBanPaths: every banned path of the README names an item of the real crate. The entries are
// written without allow-invalid, which would hide a wrong path. It fetches the crates of
// testdata/bans, so it needs the network.
func TestBanPaths(t *testing.T) {
	rusttest.ToolsAnswer(t, "cargo", "cargo-clippy")
	rusttest.UnsetMachineSettings(t)
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "bans"))); err != nil {
		t.Fatal(err)
	}

	// Clippy says nothing about a crate that is not there.
	manifest, err := os.ReadFile(filepath.Join(dir, "Cargo.toml"))
	if err != nil {
		t.Fatal(err)
	}
	dependencies := table(decode(t, "testdata/bans/Cargo.toml", string(manifest)), "dependencies")
	read := 0
	for _, heading := range banHeadings {
		got, _ := bans(t, heading)
		for _, paths := range got {
			read += len(paths)
			for _, path := range paths {
				if crate, _, _ := strings.Cut(path, "::"); crate != "std" && dependencies[crate] == nil {
					t.Errorf("%s: %s: testdata/bans/Cargo.toml lacks the crate %s", heading, path, crate)
				}
			}
		}
	}

	arrays, written := banArrays(t)
	if written != read {
		t.Fatalf("clippy.toml: %d entries written, the blocks hold %d", written, read)
	}
	conf := strings.ReplaceAll(arrays, ", allow-invalid = true", "")
	if strings.Contains(conf, "allow-invalid") {
		t.Fatal("clippy.toml: an allow-invalid is left, written in another form")
	}
	write(t, filepath.Join(dir, "clippy.toml"), conf)
	t.Setenv("CARGO_TARGET_DIR", filepath.Join(dir, "target"))

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	fetch := exec.CommandContext(ctx, "cargo", "fetch", "--locked")
	fetch.Dir = dir
	if out, err := fetch.CombinedOutput(); err != nil {
		t.Fatalf("cargo fetch --locked (needs the network): %v\n%s", err, out)
	}
	clippy(t, dir)
}
