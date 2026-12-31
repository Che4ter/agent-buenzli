package fetchrules

import (
	"bytes"
	"encoding/json"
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

func accepted(t *testing.T, text string) *projconfig.Config {
	t.Helper()
	root := t.TempDir()
	writeCfg(t, root, text)
	cfg, err := projconfig.Load(root)
	if err != nil {
		t.Fatalf("config refused: %q: %v", text, err)
	}
	return cfg
}

func elixirJSON(t *testing.T, text string) (string, map[string]any) {
	t.Helper()
	out, err := ElixirConfigJSON(accepted(t, text))
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(out), &obj); err != nil {
		t.Fatalf("not JSON: %q", out)
	}
	return out, obj
}

func TestElixirConfigJsonDefaults(t *testing.T) {
	out, obj := elixirJSON(t, elixirCfg+liveviewT)
	want := `{"version": 1, "otp_app": "demo_app", "house_dir": "rules/house", "edits_file": "rules/upstream_edits.exs", ` +
		`"files": [{"name": "liveview.md", "sources": ["phoenix:liveview"], "paths": [], "house": null}]}`
	if out != want {
		t.Errorf("got  %s\nwant %s", out, want)
	}
	_ = obj
	_, obj = elixirJSON(t, "stacks = [\"elixir\"]\ncore = false\n")
	if obj["otp_app"] != nil || len(obj["files"].([]any)) != 0 {
		t.Errorf("core = false: %v", obj)
	}
	_, obj = elixirJSON(t, "stacks = [\"elixir\"]\ncore = false\notp_app = \"demo_app\"\n") // no core: the name stays out
	if obj["otp_app"] != nil {
		t.Errorf("otp_app %v", obj["otp_app"])
	}
}

func TestElixirConfigJSONMarksAWrittenEditsFile(t *testing.T) {
	_, obj := elixirJSON(t, elixirCfg+"[elixir]\nedits_file = \"rules/upstream_edits.exs\"\n"+liveviewT)
	if obj["edits_file_set"] != true {
		t.Errorf("edits_file written: edits_file_set = %v, want true", obj["edits_file_set"])
	}
	_, obj = elixirJSON(t, elixirCfg+"[elixir]\nhouse_dir = \"h\"\n"+liveviewT)
	if got, ok := obj["edits_file_set"]; ok {
		t.Errorf("edits_file left out: edits_file_set = %v, want no key", got)
	}
}

func TestElixirConfigJSONMarksAWrittenHouseDir(t *testing.T) {
	_, obj := elixirJSON(t, elixirCfg+"[elixir]\nhouse_dir = \"rules/house\"\n"+liveviewT)
	if obj["house_dir_set"] != true {
		t.Errorf("house_dir written: house_dir_set = %v, want true", obj["house_dir_set"])
	}
	_, obj = elixirJSON(t, elixirCfg+liveviewT)
	if got, ok := obj["house_dir_set"]; ok {
		t.Errorf("house_dir left out: house_dir_set = %v, want no key", got)
	}
}

func TestElixirConfigJsonByteEqualToZeroFour(t *testing.T) {
	text := elixirCfg + "[elixir]\nhouse_dir = \"priv/häus\\\"x\"\nedits_file = \"priv/e.exs\"\n" +
		"[[elixir.files]]\nname = \"testing.md\"\nsources = [\"a/ü\\\\b\", \"tab\\there\"]\npaths = [\"test/**\", \":oban_workers\"]\nhouse = \"shared.md\"\n" +
		liveviewT
	want := `{"version": 1, "otp_app": "demo_app", "house_dir": "priv/häus\"x", "house_dir_set": true, "edits_file": "priv/e.exs", "edits_file_set": true, "files": ` +
		`[{"name": "testing.md", "sources": ["a/ü\\b", "tab\there"], "paths": ["test/**", ":oban_workers"], "house": "shared.md"}, ` +
		`{"name": "liveview.md", "sources": ["phoenix:liveview"], "paths": [], "house": null}]}`
	out, _ := elixirJSON(t, text)
	if out != want {
		t.Errorf("got  %s\nwant %s", out, want)
	}
}

func TestElixirConfigNeedsElixir(t *testing.T) {
	if _, err := ElixirConfigJSON(accepted(t, androidCfg)); err == nil || !strings.Contains(err.Error(), "--elixir-config needs") {
		t.Errorf("err %v", err)
	}
}

func TestUnexpectedReadFailuresAnswerLikeZeroFour(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, projconfig.Name), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := (Options{}).Main(t.Context(), []string{"--root", root, "--elixir-config"}, &out, &errb); code != 2 || errb.Len() != 0 {
		t.Fatalf("code %d stderr %q", code, errb.String())
	}
	msg := "fetch-rules: unexpected IsADirectoryError: [Errno 21] Is a directory: " + pycompat.ReprString(filepath.Join(root, projconfig.Name))
	want := `{"error": ` + pycompat.JSONString(msg) + `, "kind": "config"}` + "\n"
	if out.String() != want {
		t.Errorf("got  %s\nwant %s", out.String(), want)
	}
	root = t.TempDir()
	for data, want := range map[string]string{
		"\xff":       "unexpected UnicodeDecodeError: 'utf-8' codec can't decode byte 0xff in position 0: invalid start byte",
		"ab\xe2\x82": "unexpected UnicodeDecodeError: 'utf-8' codec can't decode bytes in position 2-3: unexpected end of data",
		"a\xe2(":     "unexpected UnicodeDecodeError: 'utf-8' codec can't decode byte 0xe2 in position 1: invalid continuation byte",
	} {
		t.Run(data, func(t *testing.T) {
			writeCfg(t, root, data)
			out.Reset()
			Options{}.Main(t.Context(), []string{"--root", root, "--elixir-config"}, &out, &errb)
			if !strings.Contains(out.String(), want) {
				t.Errorf("%q: got %s", data, out.String())
			}
		})
	}
}

func TestElixirConfigFloorIsJson(t *testing.T) {
	// There is no version floor: every
	// machine-mode answer is a config answer.
	root := t.TempDir()
	for _, args := range [][]string{{"--elixir-config", "--bogus"}, {"--elixir-config", "--check"}, {"--elixir-config"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var out, errb bytes.Buffer
			if code := (Options{}).Main(t.Context(), append([]string{"--root", root}, args...), &out, &errb); code != 2 || errb.Len() != 0 {
				t.Fatalf("%v: code %d stderr %q", args, code, errb.String())
			}
			var obj map[string]string
			if err := json.Unmarshal(out.Bytes(), &obj); err != nil || obj["kind"] != "config" || !strings.HasPrefix(obj["error"], "fetch-rules: ") {
				t.Errorf("%v: %s", args, out.String())
			}
		})
	}
}

func TestElixirConfigUnexpectedExceptionIsJson(t *testing.T) {
	root := t.TempDir()
	writeCfg(t, root, elixirCfg)
	panicky := func(string) (*projconfig.Config, error) { panic("synthetic") }
	var out, errb bytes.Buffer
	if code := (Options{}).mainWith(t.Context(), panicky, []string{"--root", root, "--elixir-config"}, &out, &errb); code != 2 || errb.Len() != 0 {
		t.Fatalf("code %d stderr %q", code, errb.String())
	}
	var obj map[string]string
	if err := json.Unmarshal(out.Bytes(), &obj); err != nil || obj["kind"] != "config" ||
		obj["error"] != "fetch-rules: unexpected panic: synthetic" {
		t.Errorf("%s", out.String())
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
	if code, out, errs := run("--elixir-conf"); code != 2 || out != "" || !strings.Contains(errs, "unrecognized arguments: --elixir-conf") || !strings.HasPrefix(errs, "usage: fetch-rules") {
		t.Errorf("abbreviation: %d %q %q", code, out, errs)
	}
	if code, out, _ := run("--elixir-config", "--root"); code != 2 || !strings.Contains(out, "argument --root: expected one argument") {
		t.Errorf("missing value: %d %q", code, out)
	}
	if code, out, _ := run("--elixir-config", "--checkout", "x", "--sha", "y"); code != 2 || !strings.Contains(out, "takes no --check, --checkout or --sha") {
		t.Errorf("flags: %d %q", code, out)
	}
	for _, args := range [][]string{{}, {"--check"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			if code, _, errs := run(args...); code != 2 || !strings.HasPrefix(errs, "fetch-rules: ") || !strings.Contains(errs, "mix buenzli.rules_sync") {
				t.Errorf("plain run %v: %d %q", args, code, errs)
			}
		})
	}
	if code, _, errs := run("--checkout", "x"); code != 2 || !strings.Contains(errs, "go together") {
		t.Errorf("checkout alone: %d %q", code, errs)
	}
	if code, _, errs := run("--checkout", "x", "--sha", "abc"); code != 2 || !strings.Contains(errs, "40-character") {
		t.Errorf("short sha: %d %q", code, errs)
	}
	if _, err := os.Stat(filepath.Join(root, ".claude")); err == nil {
		t.Error("a refused run wrote .claude")
	}
	if code, out, _ := run("--help"); code != 0 || !strings.HasPrefix(out, "usage: fetch-rules") {
		t.Errorf("help: %d %q", code, out)
	}
}

func TestHelpIsAnsweredAsSoonAsSeen(t *testing.T) {
	for _, args := range [][]string{{"-h", "--bogus"}, {"-h", "--root"}, {"--help", "--check=x"}, {"--bogus", "-h"}, {"--elixir-config", "-h", "--sha"}} {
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
