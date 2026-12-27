package gonotice

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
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

func TestIsNotice(t *testing.T) {
	tests := []struct {
		name string
		k    reported.Key
		want bool
	}{
		{"notice", Key("/p/m", CacheMissing), true},
		{"notice of another cause", Key("/p/m", SumMissing), true},
		{"gofmt finding", reported.Key{File: "/p/m/a.go", Message: "not gofmt-formatted"}, false},
		{"finding with the reason as message on a line", reported.Key{File: "/p/m", Line: 3, Message: string(CacheMissing)}, false},
		{"a not-checked cause as the message on a line", reported.Key{File: "/p/m", Line: 3, Message: string(VetTimeout)}, false},
		{"package not provided", Key("/p/m", NotProvided), true},
		{"vet over the cap", Key("/p/m", VetOverCap), true},
		{"vet timeout", Key("/p/m", VetTimeout), true},
		{"vet without go", Key("/p/m", VetNoGo), true},
		{"vet without the toolchain", Key("/p/m", VetNoToolchain), true},
		{"staticcheck over the cap", Key("/p/m", StaticcheckOverCap), true},
		{"staticcheck without go", Key("/p/m", StaticcheckNoGo), true},
		{"staticcheck without the toolchain", Key("/p/m", StaticcheckNoToolchain), true},
		{"staticcheck too old", Key("/p/m", StaticcheckTooOld), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsNotice(tc.k); got != tc.want {
				t.Errorf("IsNotice(%v) = %v, want %v", tc.k, got, tc.want)
			}
		})
	}
}

func TestTextPerCause(t *testing.T) {
	const head = "Go checks skipped in the module at svc/api: "
	const tail = "then the checks resume."
	tests := []struct {
		cause Cause
		want  string
	}{
		{CacheMissing, head + "its dependencies are not in the module cache (the hooks never download). Run go mod download there, " + tail},
		{SumMissing, head + "go.sum or go.mod is missing entries for its dependencies. Run go mod tidy there, " + tail},
		{NotProvided, head + "an imported package is in no required module or is not vendored. Run go get <its import path> there if go.mod does not require it (or fix a wrong import path), and go mod vendor where the module has a vendor folder, " + tail},
	}
	for _, tc := range tests {
		t.Run(string(tc.cause), func(t *testing.T) {
			if got := Text("svc/api", tc.cause, nil); got != tc.want {
				t.Errorf("Text(svc/api, %s) = %q, want %q", tc.cause, got, tc.want)
			}
		})
	}
	if got := Text(".", SumMissing, nil); !strings.HasPrefix(got, "Go checks skipped in the module at the project root: ") {
		t.Errorf("Text(., SumMissing) = %q, want the project root named", got)
	}
	if a, b := Key("/p/m", CacheMissing), Key("/p/m", SumMissing); a == b {
		t.Errorf("Key is %v for two causes, want one per cause", a)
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

func TestNoticeOfUncheckedFolders(t *testing.T) {
	for cause, why := range map[Cause]string{
		VetOverCap:                "output over the cap",
		VetTimeout:                "time",
		VetNoGo:                   "no go binary",
		VetNoToolchain:            "toolchain not available",
		StaticcheckOverCap:        "output over the cap",
		StaticcheckNoGo:           "no go binary",
		StaticcheckNoToolchain:    "toolchain not available",
		StaticcheckTooOld:         "staticcheck is built with an older Go",
		VetFailed:                 "go vet failed",
		VetLockUnusable:           "lock unusable",
		VetQueueFailed:            "queue not writable",
		StaticcheckFailed:         "staticcheck failed",
		StaticcheckNoPackage:      "a package does not load",
		StaticcheckNoPackageMaybe: "perhaps not loaded: a package does not load",
		StaticcheckPartial:        "does not load, nor do packages that import it",
		StaticcheckExcluded:       "build constraints exclude it; packages that import it are not checked either",
		StaticcheckConfig:         "staticcheck.conf cannot be read",
		StaticcheckConfigMaybe:    "perhaps stopped by a staticcheck.conf that cannot be read",
		StaticcheckMaybe:          "perhaps stopped by a package that does not load",
		StaticcheckListTimeout:    "time",
		StaticcheckListFailed:     "git failed",
		StaticcheckGitFailed:      "git failed",
		VetGitFailed:              "git failed",
		VetDependency:             "a package it imports does not build",
		VetAnalyzerFailed:         "an analyzer of go vet failed",
		VetNoGofmt:                "formatting: no gofmt in this Go's GOROOT/bin, install it there",
		VetExcludedFile:           "go vet: not in this host's build",
		StaticcheckExcludedFile:   "not in this host's build",
	} {
		t.Run(string(cause), func(t *testing.T) {
			want := "Not checked (" + why + "): a, b/c"
			if got := Text("svc", cause, []string{"a", "b/c"}); got != want {
				t.Errorf("Text(%s) = %q, want %q", cause, got, want)
			}
		})
	}
}

func TestUncheckedAppend(t *testing.T) {
	cwd := t.TempDir()
	u := &Unchecked{}
	u.Add("/p/m", VetTimeout)
	if got := u.Keys(); len(got) != 0 {
		t.Errorf("Keys() after Add without a folder = %v, want none", got)
	}
	u.Add("/p/m", VetOverCap, filepath.Join(cwd, "a"), filepath.Join(cwd, "a"))
	u.Add("/p/m", VetTimeout, filepath.Join(cwd, "b"))
	u.Add("/p/m", VetOverCap, filepath.Join(cwd, "c"))
	keys := u.Keys()
	if want := []reported.Key{Key("/p/m", VetOverCap), Key("/p/m", VetTimeout)}; !slices.Equal(keys, want) {
		t.Fatalf("Keys() = %v, want %v", keys, want)
	}
	const over, late = "Not checked (output over the cap): a, c", "Not checked (time): b"
	bytes := func(room int) model.HookEnv {
		return model.HookEnv{Budget: model.Budget{Unit: model.Bytes, Max: 1000}, Room: room}
	}
	for _, tc := range []struct {
		name, text, want string
		env              model.HookEnv
		added            []reported.Key
	}{
		{"no cap", "", over + "\n" + late, model.HookEnv{}, keys},
		{"after a text", "x", "x\n" + over + "\n" + late, model.HookEnv{}, keys},
		{"room for both", "x", "x\n" + over + "\n" + late, bytes(len("x\n" + over + "\n" + late)), keys},
		{"the text is counted", "x", "x\n" + over, bytes(len("x\n"+over+"\n"+late) - 1), keys[:1]},
		{"the shorter one still fits", "x", "x\n" + late, bytes(len("x\n" + late)), keys[1:]},
		{"no room", "x", "x", bytes(1), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, added := u.Append(tc.env, tc.text, cwd, keys)
			if got != tc.want || !slices.Equal(added, tc.added) {
				t.Errorf("Append = %q, %v, want %q, %v", got, added, tc.want, tc.added)
			}
		})
	}
}

// TestCauseOfAPlaceHasAKeyPerPlace: a cause that is the folder's or file's own is told for each, on
// one line; a cause of the module once for all.
func TestCauseOfAPlaceHasAKeyPerPlace(t *testing.T) {
	cwd := t.TempDir()
	a, b := filepath.Join(cwd, "a"), filepath.Join(cwd, "b")
	u := &Unchecked{}
	u.Add("/p/m", VetDependency, a, b)
	u.Add("/p/m", VetGitFailed, a, b)
	keys := u.Keys()
	if diff := cmp.Diff([]reported.Key{Key(a, VetDependency), Key(b, VetDependency), Key("/p/m", VetGitFailed)}, keys); diff != "" {
		t.Errorf("Keys (-want +got):\n%s", diff)
	}
	for _, tc := range []struct {
		name string
		keys []reported.Key
		want string
	}{
		{"all", keys, "Not checked (a package it imports does not build): a, b\nNot checked (git failed): a, b"},
		{"one told before", keys[1:2], "Not checked (a package it imports does not build): b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, added := u.Append(model.HookEnv{}, "", cwd, tc.keys)
			if got != tc.want || !slices.Equal(added, tc.keys) {
				t.Errorf("Append = %q, %v, want %q, %v", got, added, tc.want, tc.keys)
			}
		})
	}
}

// TestUncheckedAppendBoundsTheFolders: a list larger than the room names as many folders as fit
// and counts the rest.
func TestUncheckedAppendBoundsTheFolders(t *testing.T) {
	cwd := t.TempDir()
	u := &Unchecked{}
	for i := range 300 {
		u.Add("/p/m", VetTimeout, filepath.Join(cwd, fmt.Sprintf("ü%03d", i)))
	}
	const head = "é\nNot checked (time): "
	const two, one, none = head + "ü000, ü001 (298 more)", head + "ü000 (299 more)", head + "(300 more)"
	for _, unit := range []model.Unit{model.Bytes, model.UTF16} {
		b := model.Budget{Unit: unit, Max: 10000}
		for _, tc := range []struct {
			name, want string
			room       int
		}{
			{"two fit", two, b.Len(two)},
			{"one short of two", one, b.Len(two) - 1},
			{"only the count fits", none, b.Len(one) - 1},
			{"the count fits exactly", none, b.Len(none)},
			{"not even the count", "é", b.Len(none) - 1},
		} {
			t.Run(fmt.Sprintf("%v/%s", unit, tc.name), func(t *testing.T) {
				got, added := u.Append(model.HookEnv{Budget: b, Room: tc.room}, "é", cwd, u.Keys())
				wantAdded := u.Keys()
				if tc.want == "é" {
					wantAdded = nil
				}
				if got != tc.want || !slices.Equal(added, wantAdded) {
					t.Errorf("Append = %q, %v, want %q, %v", got, added, tc.want, wantAdded)
				}
			})
		}
	}
}
