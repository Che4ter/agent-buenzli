package buildinputs_test

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/buildinputs"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestCacheSeesSources runs go test on a module whose one test reads the inputs: the second run is
// cached, a run after a change of a source is not.
func TestCacheSeesSources(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	source, err := os.ReadFile("buildinputs.go")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for path, text := range map[string]string{
		"go.mod":                       "module example.test/m\n\ngo 1.24\n",
		"go.sum":                       "",
		"VERSION":                      "1.0.0\n",
		"scripts/build-binary":         "#!/bin/sh\n",
		"core/go/buildinputs/build.go": string(source),
		"core/go/deep/er/a.go":         "package er\n",
		"core/templates/a.md":          "a\n",
		"stacks/x/hooks/h/h.go":        "package h\n",
		"use/use_test.go": "package use\n\nimport (\n\t\"testing\"\n\n\t\"example.test/m/core/go/buildinputs\"\n)\n\n" +
			"func TestUse(t *testing.T) {\n\tif err := buildinputs.Read(\"..\"); err != nil {\n\t\tt.Fatal(err)\n\t}\n}\n",
	} {
		write(t, filepath.Join(root, filepath.FromSlash(path)), text)
	}
	cached := func() bool {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "go", "test", "./use")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go test: %v\n%s", err, out)
		}
		return strings.Contains(string(out), "(cached)")
	}
	cached()
	if !cached() {
		t.Error("the second run without a change is not cached")
	}
	for _, path := range []string{"core/go/deep/er/a.go", "core/templates/a.md", "stacks/x/hooks/h/h.go", "go.mod", "go.sum", "VERSION", "scripts/build-binary"} {
		file := filepath.Join(root, filepath.FromSlash(path))
		old, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		write(t, file, string(old)+"\n")
		if cached() {
			t.Errorf("after a change of %s the run is still cached", path)
		}
	}
}

// A folder that cannot be read ends nothing either: on Windows one that is being removed looks so.
func TestReadUnreadableFolder(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("the mode of a folder keeps nobody out here")
	}
	root := t.TempDir()
	for _, path := range []string{"core/a.go", "stacks/x/h.go", "stacks/shut/h.go", "go.mod", "go.sum", "VERSION", "scripts/build-binary"} {
		write(t, filepath.Join(root, filepath.FromSlash(path)), "x\n")
	}
	shut := filepath.Join(root, "stacks", "shut")
	if err := os.Chmod(shut, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(shut, 0o755) }) // so that TempDir can remove it
	if err := buildinputs.Read(root); err != nil {
		t.Errorf("Read = %v, want no error", err)
	}
}

func TestReadMissingFolder(t *testing.T) {
	if err := buildinputs.Read(t.TempDir()); err == nil {
		t.Error("Read of an empty folder = nil, want an error")
	}
}

// Other suites write beside the sources while the tests run: what they remove meanwhile is no source.
func TestReadWhileFoldersVanish(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{"core/a.go", "stacks/x/h.go", "go.mod", "go.sum", "VERSION", "scripts/build-binary"} {
		write(t, filepath.Join(root, filepath.FromSlash(path)), "x\n")
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			var dirs []string
			for _, name := range strings.Split("abcdefghijklmnop", "") {
				dir := filepath.Join(root, "stacks", "x", "out", name)
				_ = os.MkdirAll(filepath.Join(dir, "in"), 0o755) // a failed round only makes the race rarer
				dirs = append(dirs, dir)
			}
			for _, dir := range dirs {
				_ = os.RemoveAll(dir)
			}
		}
	}()
	defer func() { close(stop); <-done }()
	for range 500 {
		if err := buildinputs.Read(root); err != nil {
			t.Fatalf("Read = %v, want no error for a folder that vanished", err)
		}
	}
}

// buildsBinary matches the arguments of a build of the binary in a child process.
var buildsBinary = regexp.MustCompile(`"build",[^\n]*|"build-binary"|append\(append\(\[\]string\{"build"`)

// TestEveryBuilderReadsInputs: a Go package that builds the binary in a child process has a test
// that calls Read.
func TestEveryBuilderReadsInputs(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	builds, reads := map[string]bool{}, map[string]bool{}
	for _, top := range []string{"core", "stacks", "harnesses", "scripts"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) && path != filepath.Join(root, top) {
				return nil
			}
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "testdata" || d.Name() == "deps" || d.Name() == "_build" || d.Name() == "tmp" || d.Name() == "buildinputs") {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			text, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			dir := filepath.Dir(path)
			if buildsBinary.Match(text) && regexp.MustCompile(`cmd/buenzli"|"build-binary"`).Match(text) {
				builds[dir] = true
			}
			if strings.HasSuffix(path, "_test.go") && strings.Contains(string(text), "buildinputs.Read(") {
				reads[dir] = true
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(builds) < 4 {
		t.Errorf("found %d packages that build the binary, want the 4 known ones at least: %v", len(builds), builds)
	}
	for dir := range builds {
		if !reads[dir] {
			t.Errorf("%s builds the binary in a child process, but no test of it calls buildinputs.Read: go test would answer from its cache after a change of the sources", dir)
		}
	}
}
