package cargoproj

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
)

// answer is a RunFunc that returns out and err.
func answer(out toolrun.Output, err error) RunFunc {
	return func(context.Context, toolrun.Call) (toolrun.Output, error) { return out, err }
}

func TestReadMetadata(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "workspace.json"))
	if err != nil {
		t.Fatal(err)
	}
	var call toolrun.Call
	var left time.Duration
	run := func(ctx context.Context, c toolrun.Call) (toolrun.Output, error) {
		call = c
		if deadline, ok := ctx.Deadline(); ok {
			left = time.Until(deadline)
		}
		return toolrun.Output{Stdout: data}, nil
	}
	got, _, err := ReadMetadata(t.Context(), run, "/w/crates/app")
	if err != nil {
		t.Fatalf("ReadMetadata = %v", err)
	}
	want := Metadata{Root: "/w", Packages: []Package{
		{ID: "path+file:///w/crates/core#0.1.0", Name: "core", Version: "0.1.0", Edition: "2021", Manifest: "/w/crates/core/Cargo.toml", Targets: []Target{
			{Name: "core", Kinds: []string{"rlib", "cdylib"}, SrcPath: "/w/crates/core/src/lib.rs", Test: true},
			{Name: "build-script-build", Kinds: []string{"custom-build"}, SrcPath: "/w/crates/core/build.rs"},
		}},
		{ID: "path+file:///w/crates/app#0.2.0", Name: "app", Version: "0.2.0", Edition: "2024", Manifest: "/w/crates/app/Cargo.toml", Targets: []Target{
			{Name: "app", Kinds: []string{"bin"}, SrcPath: "/w/crates/app/src/main.rs", Test: true, NeedsFeatures: true},
			{Name: "e", Kinds: []string{"example"}, SrcPath: "/w/crates/app/examples/e.rs"},
		}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ReadMetadata = %+v, want %+v", got, want)
	}
	wantCall := toolrun.Call{Dir: "/w/crates/app", Name: "cargo", Args: []string{"metadata", "--no-deps", "--offline", "--format-version", "1"}, MaxOut: 16 << 20}
	if !reflect.DeepEqual(call, wantCall) {
		t.Errorf("ReadMetadata ran %+v, want %+v", call, wantCall)
	}
	if left <= 0 || left > 5*time.Second {
		t.Errorf("ReadMetadata gave the child %v, want at most 5s", left)
	}
}

func TestPathDependencies(t *testing.T) {
	data := `{"workspace_root": "/w", "packages": [{"id": "a", "name": "a", "manifest_path": "/w/a/Cargo.toml", "targets": [], "dependencies": [
		{"name": "normal", "kind": null, "path": "/w/normal"},
		{"name": "built", "kind": "build", "path": "/w/built", "optional": true, "target": "cfg(windows)"},
		{"name": "tested", "kind": "dev", "path": "/w/tested"},
		{"name": "patched", "kind": null},
		{"name": "a", "kind": "dev"},
		{"name": "serde", "kind": null}]},
		{"id": "p", "name": "patched", "manifest_path": "/w/libs/p/Cargo.toml", "targets": []}]}`
	m, _, err := ReadMetadata(t.Context(), answer(toolrun.Output{Stdout: []byte(data)}, nil), "/w/a")
	if err != nil {
		t.Fatalf("ReadMetadata = %v", err)
	}
	got := m.Packages[0]
	if want := []string{filepath.FromSlash("/w/normal"), filepath.FromSlash("/w/built"), filepath.FromSlash("/w/libs/p")}; !reflect.DeepEqual(got.DependsOn, want) {
		t.Errorf("DependsOn = %q, want %q", got.DependsOn, want)
	}
	if want := []string{filepath.FromSlash("/w/tested")}; !reflect.DeepEqual(got.TestsDependOn, want) {
		t.Errorf("TestsDependOn = %q, want %q", got.TestsDependOn, want)
	}
}

func TestReadMetadataFailures(t *testing.T) {
	const stderr = "error: current package believes it's in a workspace when it's not:\n"
	boom := errors.New("boom")
	cases := []struct {
		name string
		out  toolrun.Output
		err  error
		want error  // by errors.Is; nil: any error
		text string // part of the message
	}{
		{"cargo exits 101", toolrun.Output{Code: 101, Status: "exit status 101", Stderr: []byte(stderr)}, nil, ErrMetadata, "101"},
		{"killed by a signal", toolrun.Output{Code: -1, Status: "signal: killed"}, nil, ErrMetadata, "signal: killed"},
		{"deadline", toolrun.Output{Code: -1}, context.DeadlineExceeded, context.DeadlineExceeded, ""},
		{"cancelled", toolrun.Output{Code: -1}, context.Canceled, context.Canceled, ""},
		{"no cargo", toolrun.Output{}, exec.ErrNotFound, exec.ErrNotFound, ""},
		{"another start error", toolrun.Output{}, boom, boom, ""},
		{"not JSON", toolrun.Output{Stdout: []byte("warning: x")}, nil, nil, "parse cargo metadata"},
		{"over the cap", toolrun.Output{Stdout: bytes.Repeat([]byte(" "), 16<<20), StdoutTruncated: true}, nil, nil, "over the cap"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, out, err := ReadMetadata(t.Context(), answer(tc.out, tc.err), "d")
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) || (tc.want != ErrMetadata && errors.Is(err, ErrMetadata)) {
				t.Fatalf("ReadMetadata = %v, want %v", err, tc.want)
			}
			if !strings.Contains(err.Error(), tc.text) {
				t.Errorf("ReadMetadata = %q, want a message with %q", err, tc.text)
			}
			if !reflect.DeepEqual(got, Metadata{}) || string(out.Stderr) != string(tc.out.Stderr) || out.Code != tc.out.Code {
				t.Errorf("ReadMetadata = %+v, %+v, want no metadata and the child's output %+v", got, out, tc.out)
			}
		})
	}
}

// TestReadMetadataCutStderr: a cut stderr is no reason to call stdout over the cap.
func TestReadMetadataCutStderr(t *testing.T) {
	_, _, err := ReadMetadata(t.Context(), answer(toolrun.Output{Stdout: []byte("{"), StderrTruncated: true}, nil), "d")
	if err == nil || strings.Contains(err.Error(), "over the cap") {
		t.Errorf("ReadMetadata = %v, want a parse error that names no cap", err)
	}
}

// TestRequiredFeatures: a target needs features when one of those it names is not on for its
// package without feature flags. The rows are what cargo 1.100.1 built on Linux; a dependency of
// one platform only is not counted on any.
func TestRequiredFeatures(t *testing.T) {
	const (
		features = `{"default":["a","plainx/y","ren/y","weak?/y","later?/y","off?/y","dep:later","dep:weak",` +
			`"ghost/y","windows/z","winopt/z","winopt?/w","both/z","mix?/w"],` +
			`"a":["b"],"b":["a","dep:hidden"],"cli":[],"winopt":["dep:winopt"],"plainx":["f"],"f":[],"ren":["dep:ren"],"off":["dep:off"],` +
			`"own":["deeper"],"deeper":[],"winown":[],"other":[],"spare":["dep:ghost"]}`
		deps = `[{"name":"dflt","rename":"ren","optional":true,"kind":null,"target":null,"features":["declared"]},` +
			`{"name":"decl","rename":null,"optional":false,"kind":null,"target":null,"features":["y"]},` +
			`{"name":"dev","rename":null,"optional":false,"kind":"dev","target":null,"features":["y"]},` +
			`{"name":"build","rename":null,"optional":false,"kind":"build","target":null,"features":["y"]},` +
			`{"name":"windows","rename":null,"optional":false,"kind":null,"target":"cfg(windows)","features":["y"]},` +
			`{"name":"winopt","rename":null,"optional":true,"kind":null,"target":"cfg(windows)","features":["y"]},` +
			`{"name":"both","rename":null,"optional":false,"kind":null,"target":null,"features":[]},` +
			`{"name":"both","rename":null,"optional":false,"kind":"dev","target":"cfg(windows)","features":["w"]},` +
			// Optional, and a plain dev-dependency beside it: built in any case.
			`{"name":"mix","rename":null,"optional":true,"kind":null,"target":null,"features":[]},` +
			`{"name":"mix","rename":null,"optional":false,"kind":"dev","target":null,"features":[]},` +
			`{"name":"ghost","rename":null,"optional":true,"kind":null,"target":null,"features":["declared"]},` +
			// The package as its own dev-dependency, plain and renamed for one platform, and another path.
			`{"name":"app","rename":null,"optional":false,"kind":"dev","target":null,"features":["own"],"path":"/w/app"},` +
			`{"name":"app","rename":"me","optional":false,"kind":"dev","target":"cfg(windows)","features":["winown"],"path":"/w/app"},` +
			`{"name":"next","rename":null,"optional":false,"kind":"dev","target":null,"features":["other"],"path":"/w/app/next"},` +
			`{"name":"off","rename":null,"optional":true,"kind":null,"target":null,"features":["y"]},` +
			`{"name":"plainx","rename":null,"optional":false,"kind":null,"target":null,"features":[]},` +
			`{"name":"weak","rename":null,"optional":true,"kind":null,"target":null,"features":[]},` +
			`{"name":"later","rename":null,"optional":true,"kind":null,"target":null,"features":[]},` +
			`{"name":"hidden","rename":null,"optional":true,"kind":null,"target":null,"features":["y"]}]`
	)
	for _, tc := range []struct {
		required string
		needs    bool
	}{
		{`[]`, false},
		{`["default"]`, false},
		{`["a","b"]`, false}, // a chain that goes in a circle
		{`["a","cli"]`, true},
		{`["cli"]`, true},
		{`["plainx/y"]`, false},
		{`["plainx"]`, true}, // a dependency that is not optional has no feature of its name
		{`["f"]`, true},
		{`["ren"]`, false}, // an optional one has
		{`["ren/y"]`, false},
		{`["ren/declared"]`, false},
		{`["dflt/declared"]`, true},
		{`["weak/y"]`, false}, // "?" holds when something else switches the dependency on
		{`["later/y"]`, false},
		{`["off/y"]`, true},
		{`["off"]`, true},
		{`["decl/y"]`, false}, // declared with the dependency
		{`["hidden/y"]`, false},
		{`["dev/y"]`, false}, // the command builds tests and examples
		{`["build/y"]`, false},
		{`["windows/y"]`, true}, // declared for one platform
		{`["windows/z"]`, true}, // switched on for one platform
		{`["winopt/z"]`, true},
		{`["winopt/w"]`, true},
		{`["winopt"]`, true},  // only a dependency of one platform would switch it on
		{`["mix/w"]`, false},  // "?" holds: a dev-dependency builds it
		{`["both/z"]`, false}, // declared for every platform too
		{`["both/w"]`, true},
		{`["ghost/y"]`, false},
		{`["ghost/declared"]`, false}, // "x/y" builds an optional "x" that has no feature of its name
		{`["own","deeper"]`, false},
		{`["winown"]`, true},
		{`["other"]`, true},
		{`["no"]`, true},
	} {
		t.Run(tc.required, func(t *testing.T) {
			doc := `{"workspace_root":"/w","packages":[{"manifest_path":"/w/app/Cargo.toml","features":` + features + `,"dependencies":` + deps +
				`,"targets":[{"name":"x","kind":["bin"],"required-features":` + tc.required + `}]}]}`
			m, _, err := ReadMetadata(t.Context(), answer(toolrun.Output{Stdout: []byte(doc)}, nil), "d")
			if err != nil {
				t.Fatalf("ReadMetadata = %v", err)
			}
			if got := m.Packages[0].Targets[0].NeedsFeatures; got != tc.needs {
				t.Errorf("NeedsFeatures of %s = %v, want %v", tc.required, got, tc.needs)
			}
		})
	}
}

func TestReadMetadataNoCargo(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, _, err := ReadMetadata(t.Context(), Run, t.TempDir()); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("ReadMetadata = %v, want exec.ErrNotFound", err)
	}
}

func TestHasLib(t *testing.T) {
	cases := []struct {
		name             string
		kinds            [][]string // one list per target
		wantLib, wantBin bool
	}{
		{"lib", [][]string{{"lib"}}, true, false},
		{"cdylib", [][]string{{"cdylib"}}, true, false},
		{"proc-macro", [][]string{{"proc-macro"}}, true, false},
		{"rlib and cdylib", [][]string{{"rlib", "cdylib"}}, true, false},
		{"bin only", [][]string{{"bin"}}, false, true},
		{"build script beside a bin", [][]string{{"custom-build"}, {"bin"}}, false, true},
		{"example, test and bench", [][]string{{"example"}, {"test"}, {"bench"}}, false, false},
		{"lib and bin", [][]string{{"lib"}, {"bin"}}, true, true},
		{"no target", nil, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p Package
			for _, k := range tc.kinds {
				p.Targets = append(p.Targets, Target{Kinds: k})
			}
			if lib, bin := p.HasLib(), p.HasBin(); lib != tc.wantLib || bin != tc.wantBin {
				t.Errorf("HasLib, HasBin of %v = %v, %v, want %v, %v", tc.kinds, lib, bin, tc.wantLib, tc.wantBin)
			}
		})
	}
}

func TestMetadataPackage(t *testing.T) {
	root := build(t, map[string]string{"Cargo.toml": "[workspace]\n", "crates/app/Cargo.toml": packageToml, "crates/lib/Cargo.toml": packageToml})
	link := filepath.Join(t.TempDir(), "link")
	symlink(t, root, link)
	m := Metadata{Root: root, Packages: []Package{
		{Name: "lib", Manifest: join(root, "crates/lib/Cargo.toml")},
		{Name: "app", Manifest: join(root, "crates/app/Cargo.toml")},
	}}
	cases := []struct{ name, manifest, want string }{
		{"as cargo spells it", join(root, "crates/app/Cargo.toml"), "app"},
		{"through a link", join(link, "crates/app/Cargo.toml"), "app"},
		{"virtual root", join(root, "Cargo.toml"), ""},
		{"missing folder", join(root, "crates/no/Cargo.toml"), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := m.Package(tc.manifest)
			if got.Name != tc.want || ok != (tc.want != "") {
				t.Errorf("Package(%q) = %q, %v, want %q", tc.manifest, got.Name, ok, tc.want)
			}
		})
	}
}
