package fetchrules

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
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

func TestUnexpectedReadFailuresAnswerLikeZeroFour(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, projconfig.Name), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := (Options{}).Main(t.Context(), []string{"--root", root}, &out, &errb); code != 2 || out.Len() != 0 {
		t.Fatalf("code %d stdout %q", code, out.String())
	}
	want := "fetch-rules: unexpected IsADirectoryError: [Errno 21] Is a directory: " + pycompat.ReprString(filepath.Join(root, projconfig.Name)) + "\n"
	if errb.String() != want {
		t.Errorf("got  %s\nwant %s", errb.String(), want)
	}
	root = t.TempDir()
	for data, want := range map[string]string{
		"\xff":       "unexpected UnicodeDecodeError: 'utf-8' codec can't decode byte 0xff in position 0: invalid start byte",
		"ab\xe2\x82": "unexpected UnicodeDecodeError: 'utf-8' codec can't decode bytes in position 2-3: unexpected end of data",
		"a\xe2(":     "unexpected UnicodeDecodeError: 'utf-8' codec can't decode byte 0xe2 in position 1: invalid continuation byte",
	} {
		t.Run(data, func(t *testing.T) {
			writeCfg(t, root, data)
			errb.Reset()
			Options{}.Main(t.Context(), []string{"--root", root}, &out, &errb)
			if !strings.Contains(errb.String(), want) {
				t.Errorf("%q: got %s", data, errb.String())
			}
		})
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
	// an error before the help still wins, as with the 0.4.0 argument parser
	for _, args := range [][]string{{"--root", "-h"}, {"--check=x", "-h"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var out, errb bytes.Buffer
			if code := (Options{}).Main(t.Context(), args, &out, &errb); code != 2 {
				t.Errorf("%v: %d %q", args, code, out.String())
			}
		})
	}
}

func TestOSCallFailedKeepsTheCauseKind(t *testing.T) {
	for cause, want := range map[error]errkind.Kind{
		syscall.ENOENT: errkind.NotFound, syscall.EACCES: errkind.Permission, syscall.EISDIR: errkind.NotRegular,
	} {
		t.Run(fmt.Sprint(cause), func(t *testing.T) {
			err := osCallFailed("p", "", cause)
			if got := errkind.Of(err); got != want {
				t.Errorf("%v: kind %s, want %s", cause, got, want)
			}
			name, text := (&pycompat.OSError{Path: "p", Err: cause}).Exception()
			if err.Error() != name+": "+text {
				t.Errorf("%v: text %q", cause, err.Error())
			}
		})
	}
	if got := errkind.Of(&uncaughtError{Name: "IndexError", Text: "list index out of range"}); got != errkind.Other {
		t.Errorf("no cause: %s", got)
	}
}

// TestUnexpectedText: a failed step and a read failure are "unexpected <Name>: <text>", a refusal is
// its own text.
func TestUnexpectedText(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"a failed step": {&uncaughtError{Name: "ValueError", Text: "embedded null byte"}, "unexpected ValueError: embedded null byte"},
		"not UTF-8":     {&pycompat.DecodeError{Data: []byte("\xff")}, "unexpected UnicodeDecodeError: 'utf-8' codec can't decode byte 0xff in position 0: invalid start byte"},
		"a refusal":     {errf("no"), ""},
		"another error": {errors.New("x"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got, ok := unexpectedText(c.err); got != c.want || ok != (c.want != "") {
				t.Errorf("unexpectedText(%v) = %q, %v, want %q", c.err, got, ok, c.want)
			}
		})
	}
}
