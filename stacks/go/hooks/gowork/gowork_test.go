package gowork

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
)

// goEnv is the environment of a hook's tools, with the host's own go settings out of the way.
func goEnv(extra ...string) []string {
	return append(append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local", "GOFLAGS=", "GOWORK="), extra...)
}

// workspace writes the modules a, b (b/x.go), ( and ) and, unless work is "", a go.work with that text
// into a fresh folder; "ROOT" in work is that folder and "MODB" its folder b. It returns the folder, links resolved.
func workspace(t *testing.T, work string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"a/go.mod": "module example.com/a\n\ngo 1.22\n", "a/x.go": "package a\n",
		"b/go.mod": "module example.com/b\n\ngo 1.22\n", "b/x.go": "package b\n",
		"(/go.mod": "module example.com/open\n\ngo 1.22\n", ")/go.mod": "module example.com/close\n\ngo 1.22\n",
	}
	if work != "" {
		files["go.work"] = strings.NewReplacer("ROOT", root, "MODB", filepath.Join(root, "b")).Replace(work)
	}
	for rel, text := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
}

// TestListed: Excludes agrees with the go command, which loads the package in b only when the
// go.work lists that module.
func TestListed(t *testing.T) {
	tests := []struct {
		name, work string
		listed     bool
	}{
		{"line", "go 1.22\n\nuse ./b\n", true},
		{"second line", "go 1.22\n\nuse ./a\nuse ./b\n", true},
		{"block", "go 1.22\n\nuse (\n\t./a\n\t./b\n)\n", true},
		{"block without a space", "go 1.22\n\nuse(\n\t./b\n)\n", true},
		{"comments", "// modules\ngo 1.22\n\nuse ( // all\n\t// b\n\t./b // the second\n)\n", true},
		{"comment without a space", "go 1.22\n\nuse ./b//x\n", true},
		{"quoted", "go 1.22\n\nuse \"./b\"\n", true},
		{"not clean", "go 1.22\n\nuse ./a/../b/\n", true},
		{"CRLF", "go 1.22\r\n\r\nuse ./b\r\n", true},
		{"absolute path", "go 1.22\n\nuse MODB\n", true},
		{"absolute path with a slash", "go 1.22\n\nuse ROOT/b\n", filepath.Separator == '/'},
		{"absolute path not clean", "go 1.22\n\nuse ROOT/a/../b\n", false},
		{"absolute path with a last slash", "go 1.22\n\nuse ROOT/b/\n", false},
		{"quoted ( opens no block", "go 1.22\n\nuse \"(\"\nuse ./b\n", true},
		{"quoted ) closes no block", "go 1.22\n\nuse (\n\t\")\"\n\t./b\n)\n", true},
		{"other module", "go 1.22\n\nuse ./a\n", false},
		{"no use", "go 1.22\n", false},
		{"commented out", "go 1.22\n\nuse ./a\n// use ./b\n", false},
		{"folder of a replace block", "go 1.22\n\nuse ./a\n\nreplace (\n\texample.com/b => ./b\n)\n", false},
		{"link to the module", "go 1.22\n\nuse ./link\n", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := workspace(t, tc.work)
			if strings.Contains(tc.work, "link") {
				symlink(t, "b", filepath.Join(root, "link"))
			}
			mod := filepath.Join(root, "b")
			if got, err := Excludes(t.Context(), mod, goEnv()); err != nil || got != !tc.listed {
				t.Errorf("Excludes(b, %q) = %v, %v, want %v, nil", tc.work, got, err, !tc.listed)
			}
			cmd := exec.CommandContext(t.Context(), "go", "list", ".")
			cmd.Dir, cmd.Env = mod, goEnv()
			if out, err := cmd.CombinedOutput(); (err == nil) != tc.listed {
				t.Errorf("go list . in b with %q: %v, want loaded = %v\n%s", tc.work, err, tc.listed, out)
			}
		})
	}
}

// TestListedThroughASymlinkedFolder: the workspace reached through a link is the same workspace.
func TestListedThroughASymlinkedFolder(t *testing.T) {
	link := filepath.Join(t.TempDir(), "link")
	symlink(t, workspace(t, "go 1.22\n\nuse ./b\n"), link)
	for name, env := range map[string][]string{
		"physical folder": goEnv(),
		"PWD":             goEnv("PWD=" + filepath.Join(link, "b")),
		"GOWORK":          goEnv("GOWORK=" + filepath.Join(link, "go.work")),
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := Excludes(t.Context(), filepath.Join(link, "b"), env); err != nil || got {
				t.Errorf("Excludes(link/b) = %v, %v, want false, nil", got, err)
			}
		})
	}
}

func TestExcludesWithoutAWorkspace(t *testing.T) {
	tests := []struct {
		name, work string
		env        []string
	}{
		{"no go.work", "", nil},
		{"GOWORK=off", "go 1.22\n\nuse ./a\n", []string{Off}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := workspace(t, tc.work)
			if got, err := Excludes(t.Context(), filepath.Join(root, "b"), goEnv(tc.env...)); err != nil || got {
				t.Errorf("Excludes(b, %s) = %v, %v, want false, nil", tc.name, got, err)
			}
		})
	}
}

func TestExcludesNotKnown(t *testing.T) {
	tests := []struct {
		name, work string
		env        []string
		want       error // nil = any error
	}{
		{"two folders on a line", "go 1.22\n\nuse ./a ./b\n", nil, errSyntax},
		{"one-line block", "go 1.22\n\nuse ( ./b )\n", nil, errSyntax},
		{"parenthesis as the folder", "go 1.22\n\nuse )\n", nil, errSyntax},
		{"raw string", "go 1.22\n\nuse `./b`\n", nil, errSyntax},
		{"open string", "go 1.22\n\nuse \"./b\n", nil, errSyntax},
		{"open block", "go 1.22\n\nuse (\n\t./a\n", nil, errSyntax},
		{"missing GOWORK file", "", []string{"GOWORK=" + filepath.Join(t.TempDir(), "go.work")}, os.ErrNotExist},
		{"relative GOWORK", "", []string{"GOWORK=go.work"}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := workspace(t, tc.work)
			got, err := Excludes(t.Context(), filepath.Join(root, "b"), goEnv(tc.env...))
			if got || err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Errorf("Excludes(b, %s) = %v, %v, want false and the error %v", tc.name, got, err, tc.want)
			}
			cmd := exec.CommandContext(t.Context(), "go", "list", ".")
			cmd.Dir, cmd.Env = filepath.Join(root, "b"), goEnv(tc.env...)
			if out, err := cmd.CombinedOutput(); err == nil {
				t.Errorf("go list . in b with %s = %s, want an error as well", tc.name, out)
			}
		})
	}
}

func TestExcludesWithoutGo(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if got, err := Excludes(t.Context(), t.TempDir(), goEnv()); got || !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("Excludes(no go) = %v, %v, want false, exec.ErrNotFound", got, err)
	}
}

// TestExcludesReadsABoundedWorkFile: a go.work larger than workCap is an error, not a long read.
func TestExcludesReadsABoundedWorkFile(t *testing.T) {
	root := workspace(t, "go 1.22\n\nuse ./a\n//"+strings.Repeat("x", workCap)+"\n")
	got, err := Excludes(t.Context(), filepath.Join(root, "b"), goEnv())
	var tooLarge *fileio.TooLargeError
	if got || !errors.As(err, &tooLarge) {
		t.Errorf("Excludes(b, go.work above %d bytes) = %v, %v, want false and a *fileio.TooLargeError", workCap, got, err)
	}
}

// FuzzUses: no text makes the reader panic, and a path it returns is never a comment.
func FuzzUses(f *testing.F) {
	for _, s := range []string{"use ./a\n", "use (\n\t./a // x\n)\n", "use \"a\\tb\"//\n", "use `a`", "use(", ")", "\"", "use \"", "x ("} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		got, err := uses(text)
		if err != nil && got != nil {
			t.Errorf("uses(%q) = %q, %v, want no paths with an error", text, got, err)
		}
		if !strings.Contains(text, `"`) && slices.ContainsFunc(got, func(d string) bool { return strings.Contains(d, "//") }) {
			t.Errorf("uses(%q) = %q, want no comment in a path", text, got)
		}
	})
}
