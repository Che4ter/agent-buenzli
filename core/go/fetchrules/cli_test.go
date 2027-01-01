package fetchrules

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
)

const (
	elixirCfg  = "stacks = [\"elixir\"]\notp_app = \"demo_app\"\n"
	androidCfg = "repo = \"/nowhere\"\nref = \"v1\"\nstacks = [\"android\"]\n"
	liveviewT  = "[[elixir.files]]\nname = \"liveview.md\"\nsources = [\"phoenix:liveview\"]\n"
)

func writeCfg(t *testing.T, root, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, projconfig.Name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestReadFailuresAreNamed: a config that is a folder or not UTF-8 is exit 2 with one line.
func TestReadFailuresAreNamed(t *testing.T) {
	answer := func(t *testing.T, root string) string {
		t.Helper()
		var out, errb bytes.Buffer
		if code := (Options{}).Main(t.Context(), []string{"--root", root}, &out, &errb); code != 2 || out.Len() != 0 {
			t.Errorf("Main = %d, stdout %q, want 2 and nothing", code, out.String())
		}
		return errb.String()
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, projconfig.Name), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := answer(t, root), "fetch-rules: buenzli.toml is a folder\n"; got != want {
		t.Errorf("a folder: got %q, want %q", got, want)
	}
	root = t.TempDir()
	writeCfg(t, root, "ab\xe2\x82")
	if got, want := answer(t, root), "fetch-rules: buenzli.toml is not UTF-8 text (byte 3)\n"; got != want {
		t.Errorf("not UTF-8: got %q, want %q", got, want)
	}
}

// TestUnexpectedFailureIsAnswered: a crash is exit 2 with one line, never a traceback.
func TestUnexpectedFailureIsAnswered(t *testing.T) {
	panicky := func(string) (*projconfig.Config, error) { panic("synthetic") }
	var out, errb bytes.Buffer
	code := Options{}.mainWith(t.Context(), panicky, []string{"--root", t.TempDir()}, &out, &errb)
	if want := "fetch-rules: unexpected panic: synthetic\n"; code != 2 || out.Len() != 0 || errb.String() != want {
		t.Errorf("mainWith = %d %q %q, want 2 and %q", code, out.String(), errb.String(), want)
	}
}

func TestMainUsageAndModes(t *testing.T) {
	root := t.TempDir()
	writeCfg(t, root, elixirCfg+liveviewT)
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := Options{}.Main(t.Context(), append([]string{"--root", root}, args...), &out, &errb)
		return code, out.String(), errb.String()
	}
	if code, out, errs := run("--conv"); code != 2 || out != "" || !strings.Contains(errs, "unrecognized arguments: --conv") || !strings.HasPrefix(errs, "usage: fetch-rules") {
		t.Errorf("abbreviation: %d %q %q", code, out, errs)
	}
	if code, _, errs := run("--check", "--root"); code != 2 || !strings.Contains(errs, "argument --root: expected one argument") {
		t.Errorf("missing value: %d %q", code, errs)
	}
	for _, args := range [][]string{{}, {"--check"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			if code, _, errs := run(args...); code != 2 || !strings.HasPrefix(errs, "fetch-rules: ") || !strings.Contains(errs, "mix buenzli.rules_sync") {
				t.Errorf("plain run %v: %d %q", args, code, errs)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(root, ".claude")); err == nil {
		t.Error("a refused run wrote .claude")
	}
	if code, out, _ := run("--help"); code != 0 || !strings.HasPrefix(out, "usage: fetch-rules") {
		t.Errorf("help: %d %q", code, out)
	}
}

func TestHelpIsAnsweredAsSoonAsSeen(t *testing.T) {
	for _, args := range [][]string{{"-h", "--bogus"}, {"-h", "--root"}, {"--help", "--check=x"}, {"--bogus", "-h"}, {"--check", "-h", "--request"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var out, errb bytes.Buffer
			if code := (Options{}).Main(t.Context(), args, &out, &errb); code != 0 || !strings.HasPrefix(out.String(), "usage: fetch-rules") || errb.Len() != 0 {
				t.Errorf("%v: %d %q %q", args, code, out.String(), errb.String())
			}
		})
	}
	// an error before the help still wins
	for _, args := range [][]string{{"--root", "-h"}, {"--check=x", "-h"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var out, errb bytes.Buffer
			if code := (Options{}).Main(t.Context(), args, &out, &errb); code != 2 {
				t.Errorf("%v: %d %q", args, code, out.String())
			}
		})
	}
}

// TestCallFailed: the error names the path once and keeps the kind of its cause.
func TestCallFailed(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		text string
		kind errkind.Kind
	}{
		"a bare cause":        {syscall.ENOENT, "p: " + syscall.ENOENT.Error(), errkind.NotFound},
		"names the path":      {&fs.PathError{Op: "open", Path: "p", Err: syscall.EACCES}, "open p: " + syscall.EACCES.Error(), errkind.Permission},
		"names the two paths": {&os.LinkError{Op: "rename", Old: "p", New: "q", Err: syscall.EACCES}, "rename p q: " + syscall.EACCES.Error(), errkind.Permission},
	} {
		t.Run(name, func(t *testing.T) {
			err := callFailed("p", c.err)
			if err.Error() != c.text || errkind.Of(err) != c.kind {
				t.Errorf("callFailed(p, %v) = %q of kind %s, want %q of kind %s", c.err, err, errkind.Of(err), c.text, c.kind)
			}
		})
	}
}
