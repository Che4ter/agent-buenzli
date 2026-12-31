package gonotice

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/checkrun"
)

// TestClassify: the go command's texts (go 1.27.5), one row or more per cause.
func TestClassify(t *testing.T) {
	const sum = "a.go:3:8: missing go.sum entry for module providing package example.com/dep (imported by example.com/demo); to add:"
	const goModSum = "go: example.com/dep@v1.0.0: missing go.sum entry for go.mod file; to add it:"
	const noRequire = "a.go:3:8: no required module provides package example.com/dep; to add it:"
	const vendored = "a.go:3:8: cannot find module providing package example.com/dep: import lookup disabled by -mod=vendor"
	const modMod = "a.go:3:8: cannot find module providing package example.com/dep: module lookup disabled by GOPROXY=off"
	const inconsistent = "go: inconsistent vendoring in /tmp/demo:"
	tests := []struct {
		name, text string
		wantCause  Cause
		wantLine   string
		wantOK     bool
	}{
		{"vet with GOPROXY=off",
			"go: downloading example.com/dep v1.0.0\npkg/file.go:9:2: module lookup disabled by GOPROXY=off\n",
			CacheMissing, "pkg/file.go:9:2: module lookup disabled by GOPROXY=off", true},
		{"go list, go 1.16", "go: example.com/dep@v1.0.0: module lookup disabled by GOPROXY=off\n",
			CacheMissing, "go: example.com/dep@v1.0.0: module lookup disabled by GOPROXY=off", true},
		{"go.sum entry", sum + "\n\tgo get example.com/demo\n", SumMissing, sum, true},
		{"go.sum entry of a go.mod", goModSum + "\n\tgo mod download example.com/dep\n", SumMissing, goModSum, true},
		{"go.mod not up to date", "go: updates to go.mod needed; to update it:\n\tgo mod tidy\n",
			SumMissing, "go: updates to go.mod needed; to update it:", true},
		{"no required module", noRequire + "\n\tgo get example.com/dep\n", NotProvided, noRequire, true},
		{"not vendored", vendored + "\n\t(Go version in go.mod is at least 1.14 and vendor directory exists.)\n",
			NotProvided, vendored, true},
		{"mod=mod, both markers on one line", "go: finding module for package example.com/dep\n" + modMod + "\n",
			NotProvided, modMod, true},
		{"inconsistent vendoring", inconsistent + "\n\texample.com/dep@v1.0.0: is explicitly required in go.mod\n",
			NotProvided, inconsistent, true},
		{"downloading only", "go: downloading example.com/dep v1.0.0\n", CacheMissing, "go: downloading example.com/dep v1.0.0", true},
		{"downloading with a compile error", "go: downloading example.com/dep v1.0.0\n# example.com/m\nvet: ./a.go:3:2: undefined: x\n", "", "", false},
		{"undefined name", "# example.com/m\nvet: a.go:3:2: undefined: x\n", "", "", false},
		{"not in std", "a.go:3:8: package fmtx is not in std (/usr/lib/go/src/fmtx)\n", "", "", false},
		{"empty", "", "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cause, line, ok := classify(tc.text)
			if cause != tc.wantCause || line != tc.wantLine || ok != tc.wantOK {
				t.Errorf("classify(%q) = %q, %q, %v, want %q, %q, %v", tc.text, cause, line, ok, tc.wantCause, tc.wantLine, tc.wantOK)
			}
		})
	}
}

// TestClassifyInOwnPackage: an import of the module's own package that does not exist is a compile
// error, not a dependency to get.
func TestClassifyInOwnPackage(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("// demo\nmodule \"example.com/demo\" // ours\n\ngo 1.27\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	line := func(pkg string) string {
		return "a.go:3:8: no required module provides package " + pkg + "; to add it:\n\tgo get " + pkg + "\n"
	}
	tests := []struct {
		name, root, text string
		want             Cause
	}{
		{"own package", root, line("example.com/demo/nothing"), ""},
		{"own package, mod=mod", root, "go: finding module for package example.com/demo/x\na.go:3:8: cannot find module providing package example.com/demo/x: module lookup disabled by GOPROXY=off\n", ""},
		{"a longer module path", root, line("example.com/demo2/x"), NotProvided},
		{"own and a dependency", root, line("example.com/demo/x") + line("example.com/dep"), NotProvided},
		{"no go.mod", t.TempDir(), line("example.com/demo/nothing"), NotProvided},
		{"go.sum entry below the own path (a nested module)", root, "a.go:3:8: missing go.sum entry for module providing package example.com/demo/tools (imported by example.com/demo); to add:\n", SumMissing},
		{"the module root package", root, line("example.com/demo"), ""},
		{"the module root package, mod=mod", root, "a.go:3:8: cannot find module providing package example.com/demo: module lookup disabled by GOPROXY=off\n", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if cause, _, _ := ClassifyIn(tc.root, tc.text); cause != tc.want {
				t.Errorf("ClassifyIn(%q) = %q, want %q", tc.text, cause, tc.want)
			}
		})
	}
}

func TestKeyResolvesSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges")
	}
	real, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if got, want := Key(link, CacheMissing), Key(real, CacheMissing); got != want || got.File != real {
		t.Errorf("Key(symlink) = %v, want %v", got, want)
	}
	if got := Key("/no/such/dir", CacheMissing); got.File != "/no/such/dir" {
		t.Errorf("Key(missing dir) = %v, want the path as given", got)
	}
}

// TestGaps: a cause of the module has one key for all of its folders, one of the place a key for each,
// and dependencies that cannot be loaded are one line for the module.
func TestGaps(t *testing.T) {
	var job checkrun.Job
	const head = "Go checks skipped in the module at /p/m: "
	const tail = ", then the checks resume."
	line := func(cause Cause, text string) []checkrun.Gap {
		return []checkrun.Gap{{Key: Key("/p/m", cause), Text: head + text + tail}}
	}
	named := func(cause Cause, why string, keys ...string) []checkrun.Gap {
		return []checkrun.Gap{
			{Key: Key(keys[0], cause), Head: "Not checked by go vet (" + why + ")", Text: "/p/m/a"},
			{Key: Key(keys[1], cause), Head: "Not checked by go vet (" + why + ")", Text: "/p/m/b"},
		}
	}
	for cause, want := range map[Cause][]checkrun.Gap{
		CacheMissing:  line(CacheMissing, "its dependencies are not in the module cache (the hooks never download). Run go mod download there"),
		SumMissing:    line(SumMissing, "go.sum or go.mod is missing entries for its dependencies. Run go mod tidy there"),
		NotProvided:   line(NotProvided, "an imported package is in no required module or is not vendored. Run go get <its import path> there if go.mod does not require it (or fix a wrong import path), and go mod vendor where the module has a vendor folder"),
		VetNoGo:       named(VetNoGo, "no go binary", "/p/m", "/p/m"),
		VetDependency: named(VetDependency, "a package it imports does not build", "/p/m/a", "/p/m/b"),
	} {
		t.Run(string(cause), func(t *testing.T) {
			if diff := cmp.Diff(want, Gaps(job.For("go vet"), "/p/m", cause, "/p/m/a", "/p/m/b")); diff != "" {
				t.Errorf("Gaps(%s) (-want +got):\n%s", cause, diff)
			}
		})
	}
}
