package clippycommit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

// write creates the file rel below dir.
func write(t *testing.T, dir, rel, content string) string {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// metadataJSON is what `cargo metadata` prints for the workspace root with a package of one
// library in each of the folders.
func metadataJSON(t *testing.T, root string, folders ...string) []byte {
	t.Helper()
	var packages []map[string]any
	for _, f := range folders {
		dir := filepath.Join(root, filepath.FromSlash(f))
		packages = append(packages, map[string]any{
			"id": "id-" + filepath.Base(dir), "name": filepath.Base(dir), "manifest_path": filepath.Join(dir, "Cargo.toml"),
			"targets": []map[string]any{{"kind": []string{"lib"}, "src_path": filepath.Join(dir, "src", "lib.rs")}},
		})
	}
	out, err := json.Marshal(map[string]any{"workspace_root": root, "packages": packages})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// metadataStub answers `cargo metadata` by the folder it runs in and records the folders.
type metadataStub struct {
	answers map[string]cargoproj.Output
	err     error
	calls   []string
}

func (s *metadataStub) run(_ context.Context, c cargoproj.Call) (cargoproj.Output, error) {
	s.calls = append(s.calls, c.Dir)
	if s.err != nil {
		return cargoproj.Output{Code: -1}, s.err
	}
	out, ok := s.answers[c.Dir]
	if !ok {
		return cargoproj.Output{Code: 101, Stderr: []byte("error: no answer\n")}, nil
	}
	return out, nil
}

// grouped is each unit as "root: ids | files", with paths relative to top.
func grouped(t *testing.T, top string, us []unit) []string {
	t.Helper()
	rel := func(p string) string {
		r, err := filepath.Rel(top, p)
		if err != nil {
			t.Fatal(err)
		}
		return filepath.ToSlash(r)
	}
	var out []string
	for _, u := range us {
		var ids, files []string
		for _, p := range u.pkgs {
			ids = append(ids, p.ID)
		}
		for _, f := range u.files {
			files = append(files, rel(f))
		}
		out = append(out, rel(u.meta.Root)+": "+strings.Join(ids, " ")+" | "+strings.Join(files, " "))
	}
	return out
}

const pkg = "[package]\nname = \"p\"\n"

func TestUnits(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "log")
	t.Setenv(cargoproj.LogVariable, logFile)
	logged := func(t *testing.T) string {
		t.Helper()
		data, err := os.ReadFile(logFile)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if err := os.Remove(logFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return string(data)
	}
	top := t.TempDir()
	write(t, top, "Cargo.toml", "[workspace]\nmembers = [\"a\", \"b\"]\nexclude = [\"nested\"]\n")
	write(t, top, "a/Cargo.toml", pkg)
	write(t, top, "b/Cargo.toml", pkg)
	write(t, top, "nested/Cargo.toml", pkg+"[workspace]\n")
	a1 := write(t, top, "a/src/lib.rs", "")
	a2 := write(t, top, "a/src/two.rs", "")
	b := write(t, top, "b/src/lib.rs", "")
	nested := write(t, top, "nested/src/lib.rs", "")
	virtual := write(t, top, "build.rs", "")
	root := cargoproj.Output{Stdout: metadataJSON(t, top, "a", "b")}
	stub := func() *metadataStub {
		return &metadataStub{answers: map[string]cargoproj.Output{
			filepath.Join(top, "a"):      root,
			filepath.Join(top, "b"):      root,
			filepath.Join(top, "nested"): {Stdout: metadataJSON(t, filepath.Join(top, "nested"), ".")},
		}}
	}
	check := func(t *testing.T, s *metadataStub, files []string, wantUnits []string, wantCalls int) []miss {
		t.Helper()
		us, misses, late := units(t.Context(), s.run, top, files)
		if len(late) != 0 {
			t.Errorf("units() late = %q, want none", late)
		}
		if got := grouped(t, top, us); !slices.Equal(got, wantUnits) {
			t.Errorf("units() = %q, want %q", got, wantUnits)
		}
		if len(s.calls) != wantCalls {
			t.Errorf("cargo ran %d times in %q, want %d", len(s.calls), s.calls, wantCalls)
		}
		return misses
	}
	t.Run("two packages of one workspace", func(t *testing.T) {
		check(t, stub(), []string{a1, a2, b}, []string{".: id-a id-b | a/src/lib.rs a/src/two.rs b/src/lib.rs"}, 1)
	})
	t.Run("excluded nested workspace", func(t *testing.T) {
		check(t, stub(), []string{a1, nested}, []string{".: id-a | a/src/lib.rs", "nested: id-nested | nested/src/lib.rs"}, 2)
	})
	t.Run("virtual root file", func(t *testing.T) {
		logged(t)
		misses := check(t, stub(), []string{virtual, b}, []string{".: id-b | b/src/lib.rs"}, 1)
		if len(misses) != 0 {
			t.Errorf("misses = %v, want none", misses)
		}
		if got := logged(t); !strings.Contains(got, `"reason":"no_package"`) || !strings.Contains(got, `"file":`) {
			t.Errorf("log = %q, want the file with reason no_package", got)
		}
	})
	t.Run("no manifest above", func(t *testing.T) {
		logged(t)
		bare := t.TempDir()
		f := write(t, bare, "x.rs", "")
		us, misses, late := units(t.Context(), stub().run, bare, []string{f})
		if len(us) != 0 || len(misses) != 0 || len(late) != 0 {
			t.Errorf("units() = %v, %v, %v, want nothing", us, misses, late)
		}
		if got := logged(t); !strings.Contains(got, `"reason":"no_package"`) {
			t.Errorf("log = %q, want reason no_package", got)
		}
	})
	t.Run("metadata fails", func(t *testing.T) {
		s := stub()
		delete(s.answers, filepath.Join(top, "a"))
		s.answers[filepath.Join(top, "a")] = cargoproj.Output{Code: 101, Stderr: []byte("error: it failed\n")}
		misses := check(t, s, []string{a1, a2, nested}, []string{"nested: id-nested | nested/src/lib.rs"}, 2)
		if len(misses) != 1 {
			t.Fatalf("misses = %v, want one for the package", misses)
		}
		m := misses[0]
		if want := filepath.Join(top, "a", "Cargo.toml"); m.manifest != want || m.root != top {
			t.Errorf("miss = %q in %q, want %q in %q", m.manifest, m.root, want, top)
		}
		if !errors.Is(m.err, cargoproj.ErrMetadata) || string(m.out.Stderr) != "error: it failed\n" {
			t.Errorf("miss = %v with stderr %q, want ErrMetadata and cargo's stderr", m.err, m.out.Stderr)
		}
	})
	// Only a manifest without a package is a file of no package; one that cannot be read is told.
	t.Run("manifest that cannot be read", func(t *testing.T) {
		bad := t.TempDir()
		write(t, bad, "Cargo.toml", "[package\n")
		f := write(t, bad, "src/lib.rs", "")
		s := &metadataStub{answers: map[string]cargoproj.Output{bad: {Code: 101, Stderr: []byte("error: failed to parse manifest\n")}}}
		_, misses, _ := units(t.Context(), s.run, bad, []string{f})
		if len(misses) != 1 || misses[0].manifest != filepath.Join(bad, "Cargo.toml") {
			t.Errorf("misses = %v, want the package", misses)
		}
	})
	t.Run("no cargo", func(t *testing.T) {
		s := stub()
		s.err = exec.ErrNotFound
		misses := check(t, s, []string{a1}, nil, 1)
		if len(misses) != 1 || !errors.Is(misses[0].err, exec.ErrNotFound) {
			t.Errorf("misses = %v, want exec.ErrNotFound", misses)
		}
	})
	// An answer that does not hold the package asked about is not a checked package.
	noRoot := bytes.Replace(metadataJSON(t, top, "a"), []byte(`"workspace_root"`), []byte(`"other"`), 1)
	for name, answer := range map[string][]byte{
		"no workspace root":    noRoot,
		"package not answered": metadataJSON(t, top, "b"),
	} {
		t.Run(name, func(t *testing.T) {
			s := stub()
			s.answers[filepath.Join(top, "a")] = cargoproj.Output{Stdout: answer}
			misses := check(t, s, []string{a1}, nil, 1)
			if len(misses) != 1 || misses[0].err == nil {
				t.Errorf("misses = %v, want one with an error", misses)
			}
		})
	}
	for name, cause := range map[string]error{"step cap": context.DeadlineExceeded, "cancelled": context.Canceled} {
		t.Run(name, func(t *testing.T) {
			s := stub()
			s.err = cause
			us, misses, late := units(t.Context(), s.run, top, []string{a1, nested, virtual})
			if len(us) != 0 || len(misses) != 0 || !slices.Equal(late, []string{a1, nested}) || len(s.calls) != 1 {
				t.Errorf("units() = %v, %v, %q after %d calls, want both package files late after 1", us, misses, late, len(s.calls))
			}
		})
	}
	// A file of a workspace that is known already is not late.
	t.Run("step cap at the second workspace", func(t *testing.T) {
		s := stub()
		calls := 0
		run := func(ctx context.Context, c cargoproj.Call) (cargoproj.Output, error) {
			if calls++; calls == 2 {
				return cargoproj.Output{Code: -1}, context.DeadlineExceeded
			}
			return s.run(ctx, c)
		}
		us, _, late := units(t.Context(), run, top, []string{a1, nested, b})
		if got, want := grouped(t, top, us), []string{".: id-a id-b | a/src/lib.rs b/src/lib.rs"}; !slices.Equal(got, want) || !slices.Equal(late, []string{nested}) {
			t.Errorf("units() = %q, late %q, want %q and the nested file late", got, late, want)
		}
	})
	t.Run("context over before the start", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		s := stub()
		if _, _, late := units(ctx, s.run, top, []string{a1}); !slices.Equal(late, []string{a1}) || len(s.calls) != 0 {
			t.Errorf("units() late = %q after %d calls, want the file after none", late, len(s.calls))
		}
	})
}
