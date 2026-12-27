package fetchrules

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
	"github.com/google/go-cmp/cmp"
)

const (
	elixirCfg  = "stacks = [\"elixir\"]\notp_app = \"demo_app\"\n"
	androidCfg = "repo = \"/nowhere\"\nref = \"v1\"\nstacks = [\"android\"]\n"
	liveviewT  = "[[elixir.files]]\nname = \"liveview.md\"\nsources = [\"phoenix:liveview\"]\n"
)

func writeCfg(t *testing.T, root, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, ConfigName), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// refused writes text as the config and asserts Load refuses it, naming every needle.
func refused(t *testing.T, text string, needles ...string) string {
	t.Helper()
	root := t.TempDir()
	writeCfg(t, root, text)
	cfg, err := Load(root)
	if err == nil {
		t.Fatalf("config accepted: %q -> %+v", text, cfg)
	}
	for _, n := range needles {
		if !strings.Contains(err.Error(), n) {
			t.Errorf("%q: error %q lacks %q", text, err.Error(), n)
		}
	}
	return err.Error()
}

func accepted(t *testing.T, text string) *Config {
	t.Helper()
	root := t.TempDir()
	writeCfg(t, root, text)
	cfg, err := Load(root)
	if err != nil {
		t.Fatalf("config refused: %q: %v", text, err)
	}
	return cfg
}

func TestRootConfigIsRead(t *testing.T) {
	cfg := accepted(t, androidCfg)
	if ConfigName != "buenzli.toml" || !cfg.Core || cfg.Elixir != nil {
		t.Errorf("unexpected config %+v", cfg)
	}
	if diff := cmp.Diff([]string{"android"}, cfg.Stacks); diff != "" {
		t.Errorf("cfg.Stacks mismatch (-want +got):\n%s", diff)
	}
}

func TestCoreStackRefused(t *testing.T) {
	refused(t, "repo = \"/nowhere\"\nref = \"v1\"\nstacks = []\ncore_stack = \"elixir\"\notp_app = \"demo_app\"\n", "core_stack", "0.4.0 entry of CHANGELOG.md")
}

func TestElixirNeedsOtpApp(t *testing.T) {
	refused(t, "stacks = [\"elixir\"]\n", "otp_app")
	for _, bad := range []string{"Demo", "1app", "demo-app", "", "demo app", "_demo"} {
		t.Run(bad, func(t *testing.T) {
			refused(t, "stacks = [\"elixir\"]\notp_app = \""+bad+"\"\n", "otp_app")
		})
	}
	refused(t, "stacks = [\"elixir\"]\notp_app = 1\n", "otp_app")
	for _, good := range []string{"demo_app", "a", "app2", "my_app_web"} {
		t.Run(good, func(t *testing.T) {
			cfg := accepted(t, "stacks = [\"elixir\"]\notp_app = \""+good+"\"\n")
			if cfg.OTPApp == nil || *cfg.OTPApp != good {
				t.Errorf("otp_app %q read as %v", good, cfg.OTPApp)
			}
		})
	}
	if accepted(t, "stacks = [\"elixir\"]\ncore = false\n").Core { // no core rules: no globs to fill
		t.Error("core = false read as true")
	}
	refused(t, "stacks = [\"elixir\"]\ncore = false\notp_app = \"Bad-Name\"\n", "otp_app") // checked without core too
	refused(t, androidCfg+"otp_app = \"demo_app\"\n", "otp_app", `"elixir"`)
}

func TestElixirRefusesRepoAndRef(t *testing.T) {
	for _, key := range []string{"repo", "ref"} {
		t.Run(key, func(t *testing.T) {
			refused(t, elixirCfg+key+" = \"x\"\n", "`"+key+"`", "mix.lock")
		})
	}
	refused(t, "stacks = [\"android\"]\n", "`repo`") // still required without elixir
}

func TestElixirTableWithoutElixirStackRefused(t *testing.T) {
	refused(t, androidCfg+"[elixir]\nhouse_dir = \"rules/house\"\n", "[elixir]", `"elixir"`)
	refused(t, androidCfg+liveviewT, "[elixir]")
}

func TestModulesElixirRefused(t *testing.T) {
	refused(t, elixirCfg+"[modules]\nelixir = [\"oban\"]\n", "[modules]", "elixir", "[[elixir.files]]")
}

func TestFileNameRules(t *testing.T) {
	files := func(names ...string) string {
		var b strings.Builder
		for _, n := range names {
			b.WriteString("[[elixir.files]]\nname = \"" + n + "\"\nsources = [\"x\"]\n")
		}
		return b.String()
	}
	refused(t, elixirCfg+files("core-x.md"), "core-x.md")
	refused(t, "stacks = [\"elixir\", \"android\"]\notp_app = \"demo_app\"\n"+files("android-x.md"), "android-x.md")
	if got := accepted(t, elixirCfg+files("android-x.md")).Elixir.Files[0].Name; got != "android-x.md" { // android not listed: no collision
		t.Errorf("name %q", got)
	}
	refused(t, elixirCfg+files("liveview.md", "liveview.md"), "liveview.md", "duplicate")
	for _, bad := range []string{"Bad.md", "x.txt", ".md", "-x.md", "a/b.md", "../x.md", "x y.md", "glob-table.json"} {
		t.Run(bad, func(t *testing.T) {
			refused(t, elixirCfg+files(bad), "name")
		})
	}
	refused(t, elixirCfg+"[[elixir.files]]\nsources = [\"x\"]\n", "name")
	refused(t, elixirCfg+"[[elixir.files]]\nname = 1\nsources = [\"x\"]\n", "name")
	for _, good := range []string{"liveview.md", "a.md", "0x.md", "ecto_queries.md", "oban-workers.md", "v1.2.md"} {
		t.Run(good, func(t *testing.T) {
			cfg := accepted(t, elixirCfg+files(good))
			if len(cfg.Elixir.Files) != 1 || cfg.Elixir.Files[0].Name != good {
				t.Errorf("good name %q read as %+v", good, cfg.Elixir.Files)
			}
		})
	}
}

func TestSourcesNonEmpty(t *testing.T) {
	refused(t, elixirCfg+"[[elixir.files]]\nname = \"a.md\"\n", "sources", "a.md")
	refused(t, elixirCfg+"[[elixir.files]]\nname = \"a.md\"\nsources = []\n", "sources")
	refused(t, elixirCfg+"[[elixir.files]]\nname = \"a.md\"\nsources = \"x\"\n", "sources")
	refused(t, elixirCfg+"[[elixir.files]]\nname = \"a.md\"\nsources = [1]\n", "sources")
}

func TestOverrideOfElixirFileRefused(t *testing.T) {
	refused(t, elixirCfg+liveviewT+"[overrides.\"liveview.md\"]\nskip = true\n", "liveview.md", "[overrides")
	cfg := accepted(t, elixirCfg+liveviewT+"[overrides.\"core-time.md\"]\npaths = [\"lib/demo_app/**\"]\n")
	want := map[string]Override{"core-time.md": {Paths: []string{"lib/demo_app/**"}, HasPaths: true}}
	if diff := cmp.Diff(want, cfg.Overrides); diff != "" {
		t.Errorf("cfg.Overrides mismatch (-want +got):\n%s", diff)
	}
}

func TestOverridesMustBeATable(t *testing.T) {
	for _, v := range []string{`"x"`, "1"} {
		t.Run(v, func(t *testing.T) {
			refused(t, androidCfg+"overrides = "+v+"\n", "[overrides]", "maps an output name")
		})
	}
}

func TestHouseDirOutsideRootRefused(t *testing.T) {
	for _, bad := range []string{"../x", "/abs/house", "rules/../../x", "rules/my house", `rules\thouse`, ""} {
		t.Run(bad, func(t *testing.T) {
			refused(t, elixirCfg+"[elixir]\nhouse_dir = \""+bad+"\"\n", "house_dir")
		})
	}
	cfg := accepted(t, elixirCfg+"[elixir]\nhouse_dir = \"priv/rules/../house\"\n") // stays inside
	if cfg.Elixir.HouseDir != "priv/rules/../house" {
		t.Errorf("house_dir %q", cfg.Elixir.HouseDir)
	}
}

func TestUnknownKeyInElixirFileRefused(t *testing.T) {
	refused(t, elixirCfg+liveviewT+"globs = [\"x\"]\n", "globs", "liveview.md")
	refused(t, elixirCfg+"[elixir]\nout_dir = \".claude/rules\"\n", "out_dir")
	refused(t, elixirCfg+"[elixir]\nplaybook = \"deps/x\"\n", "playbook")
	for _, v := range []string{`"x"`, "1"} {
		t.Run(v, func(t *testing.T) {
			refused(t, elixirCfg+"elixir = "+v+"\n", "must be the [elixir] table")
		})
	}
	refused(t, elixirCfg+"[elixir]\nfiles = \"x\"\n", "files")
	refused(t, elixirCfg+"[elixir]\nfiles = [\"x\"]\n", "files")
}

func TestElixirFieldTypes(t *testing.T) {
	base := "[[elixir.files]]\nname = \"a.md\"\nsources = [\"x\"]\n"
	for _, c := range [][2]string{{`paths = "x"`, "paths"}, {"paths = [1]", "paths"}, {"house = 1", "house"}} {
		t.Run(c[0], func(t *testing.T) {
			refused(t, elixirCfg+base+c[0]+"\n", "`"+c[1]+"`")
		})
	}
	for _, c := range [][2]string{{"house_dir = []", "house_dir"}, {"edits_file = 1", "edits_file"}} {
		t.Run(c[0], func(t *testing.T) {
			refused(t, elixirCfg+"[elixir]\n"+c[0]+"\n", "`"+c[1]+"`")
		})
	}
}

func TestUnknownPathsShorthandRefused(t *testing.T) {
	base := elixirCfg + "[[elixir.files]]\nname = \"a.md\"\nsources = [\"x\"]\n"
	refused(t, base+"paths = [\"lib/**\", \":foo\"]\n", ":foo")
	cfg := accepted(t, base+"paths = [\"lib/demo_app_web/**\", \":oban_workers\"]\n")
	got := cfg.Elixir.Files[0].Paths
	if diff := cmp.Diff([]string{"lib/demo_app_web/**", ":oban_workers"}, got); diff != "" {
		t.Errorf("cfg.Elixir.Files[0].Paths mismatch (-want +got):\n%s", diff)
	}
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

// An `edits_file` the project wrote is marked, also when it names the default: the Mix task then
// wants the file to exist.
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

// A `house_dir` the project wrote is marked, also when it names the default: the Mix task then
// wants the folder to exist.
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

// The expected line is the JSON form of 0.4.0 (no ASCII escaping):
// non-ASCII kept, quote, backslash and tab escaped, ", " and ": " separators.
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

// The repr quoting in the messages and sorted unknown keys (the 0.4.0 answers).
func TestUnknownKeysSortedWithPythonRepr(t *testing.T) {
	got := refused(t, "stacks = [\"a\"]\nrepo = \"x\"\nref = \"v\"\nzz = 1\nAa = 2\n\"ü\" = 3\n\"a\\u00a0b\" = 1\n")
	want := "buenzli.toml: unknown key(s) 'Aa', 'a\\xa0b', 'zz', 'ü'; allowed: code, core, docs, elixir, modules, otp_app, overrides, ref, refresh, repo, spec, stacks"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestMessagesByteEqualToZeroFour(t *testing.T) {
	cases := []struct{ text, want string }{
		{"stacks = [\"it's\"]\n", `buenzli.toml: invalid stack name "it's"`},
		{"stacks = [\"a\"]\nrepo=\"x\"\nref=\"v\"\n[modules]\na=[\"ok\", 1, \"B\"]\n", "buenzli.toml: invalid module name 1 for stack 'a' (a-z, 0-9, _ and -)"},
		{"stacks = [\"a\"]\nrepo=\"x\"\nref=\"v\"\n[modules]\na=[\"ok\", 1.5e-7, \"B\"]\n", "buenzli.toml: invalid module name 1.5e-07 for stack 'a' (a-z, 0-9, _ and -)"},
		{elixirCfg + "[[elixir.files]]\nname = 1.5e20\nsources=[\"x\"]\n", "buenzli.toml: [[elixir.files]] #1: `name` must be a file name such as liveview.md (a-z, 0-9, then also _ . -, ending .md), got 1.5e+20"},
		{"stacks = [\"a\"]\nrepo=\"x\"\nref=\"v\"\n[overrides.\"zz.md\"]\npaths=[\"a\"]\n[overrides.\"aa.md\"]\nbad=1\n", "buenzli.toml: [overrides.\"aa.md\"] allows only `paths` and `skip`"},
		{elixirCfg + "[elixir]\nhouse_dir = \"a b\"\n", "buenzli.toml: [elixir] `house_dir` must be a relative path inside the project, without whitespace (got 'a b'; the header names it)"},
	}
	for _, c := range cases {
		t.Run(c.text, func(t *testing.T) {
			if got := refused(t, c.text); got != c.want {
				t.Errorf("%q\ngot  %s\nwant %s", c.text, got, c.want)
			}
		})
	}
}

func TestOverridesKeepDocumentOrder(t *testing.T) {
	cfg := accepted(t, androidCfg+"[overrides.\"zz-a.md\"]\nskip = true\n[overrides.\"aa-b.md\"]\npaths = []\n")
	if diff := cmp.Diff([]string{"zz-a.md", "aa-b.md"}, cfg.OverrideNames); diff != "" {
		t.Errorf("cfg.OverrideNames mismatch (-want +got):\n%s", diff)
	}
	if !Truthy(cfg.Overrides["zz-a.md"].Skip) || cfg.Overrides["aa-b.md"].HasSkip {
		t.Errorf("skip %+v", cfg.Overrides)
	}
}

func TestTomlSyntaxErrorKeepsThePrefix(t *testing.T) {
	// The parser detail differs between parsers: only the 0.4.0 prefix is pinned.
	got := refused(t, "stacks = [\n")
	if !strings.HasPrefix(got, "buenzli.toml: ") || len(got) <= len("buenzli.toml: ") {
		t.Errorf("got %q", got)
	}
}

func TestOldLocationAndMissing(t *testing.T) {
	root := t.TempDir()
	_, err := Load(root)
	if err == nil || err.Error() != "buenzli.toml not found under "+root {
		t.Errorf("missing: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".claude", "buenzli.toml"), []byte(androidCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	writeCfg(t, root, androidCfg) // both files: still refused
	_, err = Load(root)
	if err == nil || !strings.Contains(err.Error(), ".claude/buenzli.toml") || !strings.Contains(err.Error(), "0.4.0 entry of CHANGELOG.md") {
		t.Errorf("old location: %v", err)
	}
}

func TestUnexpectedReadFailuresAnswerLikeZeroFour(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ConfigName), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := (Options{}).Main(t.Context(), []string{"--root", root, "--elixir-config"}, &out, &errb); code != 2 || errb.Len() != 0 {
		t.Fatalf("code %d stderr %q", code, errb.String())
	}
	msg := "fetch-rules: unexpected IsADirectoryError: [Errno 21] Is a directory: " + pyReprStr(filepath.Join(root, ConfigName))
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
	panicky := func(string) (*Config, error) { panic("synthetic") }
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

func TestPyRepr(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{
		{"plain", "'plain'"}, {"it's", `"it's"`}, {`a"b'c`, `'a"b\'c'`}, {"tab\t", `'tab\t'`}, {"\x01", `'\x01'`},
		{"é", "'é'"}, {"\u00a0", `'\xa0'`}, {"\u2028", `'\u2028'`}, {"\U0001F600", "'\U0001F600'"},
		{nil, "None"}, {true, "True"}, {false, "False"}, {int64(-3), "-3"},
		{1.5e20, "1.5e+20"}, {0.5, "0.5"}, {100.0, "100.0"}, {1e16, "1e+16"}, {1e-5, "1e-05"}, {123456789012345.0, "123456789012345.0"},
		{[]any{"a", int64(1)}, "['a', 1]"},
	} {
		t.Run(fmt.Sprintf("%#v", c.in), func(t *testing.T) {
			if got := pyRepr(c.in); got != c.want {
				t.Errorf("pyRepr(%#v) = %s, want %s", c.in, got, c.want)
			}
		})
	}
}

// The printed value of a refusal is bounded in time and length, however large the config is.
func TestReprOfALargeValueIsCut(t *testing.T) {
	var tables strings.Builder
	for i := range 8000 {
		fmt.Fprintf(&tables, "{k%d=1},", i)
	}
	start := time.Now()
	got := refused(t, elixirCfg+"[[elixir.files]]\nname = ["+tables.String()+"]\nsources=[\"x\"]\n")
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the refusal took %v, want under 2s", took)
	}
	if !strings.Contains(got, "got [{'k0': 1}, {'k1': 1}") || !strings.HasSuffix(got, " ...") || len(got) > maxReprRunes+300 {
		t.Errorf("refusal = %d bytes, %.200q ... %q; want the start of the value and \" ...\"", len(got), got, got[max(0, len(got)-20):])
	}
}

func TestLeadingBomIsRefusedLikeTomllib(t *testing.T) {
	// a BOM is refused, not stripped.
	got := refused(t, "\ufeff"+androidCfg)
	if got != "buenzli.toml: Invalid statement (at line 1, column 1)" {
		t.Errorf("got %q", got)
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

func TestReprOfDatesAndTablesFollowsPython(t *testing.T) {
	for value, want := range map[string]string{
		"2020-01-01":                  "datetime.date(2020, 1, 1)",
		"2020-01-01T10:20:30":         "datetime.datetime(2020, 1, 1, 10, 20, 30)",
		"2020-01-01T10:20:00":         "datetime.datetime(2020, 1, 1, 10, 20)",
		"2020-01-01T10:20:30.5":       "datetime.datetime(2020, 1, 1, 10, 20, 30, 500000)",
		"2020-01-01T10:20:30Z":        "datetime.datetime(2020, 1, 1, 10, 20, 30, tzinfo=datetime.timezone.utc)",
		"2020-01-01T10:20:30+01:00":   "datetime.datetime(2020, 1, 1, 10, 20, 30, tzinfo=datetime.timezone(datetime.timedelta(seconds=3600)))",
		"2020-01-01T10:20:30-01:00":   "datetime.datetime(2020, 1, 1, 10, 20, 30, tzinfo=datetime.timezone(datetime.timedelta(days=-1, seconds=82800)))",
		"10:20:30.000001":             "datetime.time(10, 20, 30, 1)",
		"10:20":                       "datetime.time(10, 20)",
		"{ b = 1, a = [2020-01-01] }": "{'b': 1, 'a': [datetime.date(2020, 1, 1)]}",
	} {
		t.Run(value, func(t *testing.T) {
			got := refused(t, "repo = \"r\"\nref = \"v\"\nstacks = [\"android\"]\n[modules]\nandroid = ["+value+"]\n", "invalid module name "+want+" for stack 'android'")
			_ = got
		})
	}
	refused(t, elixirCfg+"[[elixir.files]]\nname = 2020-01-01\nsources = [\"a\"]\n", "got datetime.date(2020, 1, 1)")
}

func TestConfigSpecTable(t *testing.T) {
	cfg := accepted(t, androidCfg+"[spec]\nspecs = [\"specs/*.md\"]\nplans = [\"plans/*.md\"]\ngate_allow = [\"docs/**\", \"fixtures/**\"]\n")
	if cfg.Spec == nil {
		t.Fatal("cfg.Spec = nil, want the [spec] table")
	}
	if diff := cmp.Diff([]string{"specs/*.md"}, cfg.Spec.Specs); diff != "" {
		t.Errorf("cfg.Spec.Specs mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"plans/*.md"}, cfg.Spec.Plans); diff != "" {
		t.Errorf("cfg.Spec.Plans mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"docs/**", "fixtures/**"}, cfg.Spec.GateAllow); diff != "" {
		t.Errorf("cfg.Spec.GateAllow mismatch (-want +got):\n%s", diff)
	}
	if cfg := accepted(t, androidCfg+"[spec]\nplans = [\"p/*.md\"]\n"); cfg.Spec == nil || cfg.Spec.Specs != nil || cfg.Spec.Plans == nil {
		t.Fatalf("partial table keeps unset keys nil: %+v", cfg.Spec)
	}
	if cfg := accepted(t, androidCfg); cfg.Spec != nil {
		t.Fatalf("absent table: %+v", cfg.Spec)
	}
	refused(t, androidCfg+"[spec]\nspecz = [\"a\"]\n", "[spec]: unknown key(s) 'specz'", "allowed: choice, format, gate_allow, plans, specs, ui")
	refused(t, androidCfg+"[spec]\nspecs = []\n", "[spec] `specs` must be a non-empty list of strings")
	refused(t, androidCfg+"[spec]\nplans = \"docs/*.md\"\n", "[spec] `plans` must be a non-empty list of strings")
	refused(t, androidCfg+"[spec]\ngate_allow = [1]\n", "[spec] `gate_allow` must be a non-empty list of strings")
	refused(t, androidCfg+"[spec]\nspecs = [\"\"]\n", "[spec] `specs` must be a non-empty list of strings")
	refused(t, androidCfg+"spec = 3\n", "`spec` must be the [spec] table")
}

func TestLoadSpecIndependentOfRuleConfig(t *testing.T) {
	load := func(text string) (*SpecTable, error) {
		root := t.TempDir()
		writeCfg(t, root, text)
		return LoadSpec(root)
	}
	// only [spec]: no stacks, no repo
	if st, err := load("[spec]\nspecs = [\"s/*.md\"]\n"); err != nil || st == nil || st.Specs[0] != "s/*.md" || st.Plans != nil {
		t.Fatalf("%+v %v", st, err)
	}
	// an unrelated refusal of Load (bad module name) does not stop LoadSpec
	if st, err := load(androidCfg + "[modules]\nandroid = [\"Bad Name\"]\n[spec]\nplans = [\"p/*.md\"]\n"); err != nil || st.Plans[0] != "p/*.md" {
		t.Fatalf("%+v %v", st, err)
	}
	// no [spec] table
	if st, err := load(androidCfg); err != nil || st != nil {
		t.Fatalf("%+v %v", st, err)
	}
	// an absent file
	if st, err := LoadSpec(t.TempDir()); err != nil || st != nil {
		t.Fatalf("%+v %v", st, err)
	}
	// still refused: unknown top key, invalid [spec], unparsable file
	for _, text := range []string{"[spec]\nspecs = []\n", "[spec]\nzz = [\"a\"]\n", "bogus = 1\n[spec]\nspecs = [\"a\"]\n", "[spec\n"} {
		t.Run(fmt.Sprintf("%q", text), func(t *testing.T) {
			if _, err := load(text); err == nil {
				t.Fatalf("accepted %q", text)
			}
		})
	}
}

func loadChoices(t *testing.T, text string) (Choices, error) {
	t.Helper()
	root := t.TempDir()
	writeCfg(t, root, text)
	return choicesOf(root)
}

func TestDocsTableAccepted(t *testing.T) {
	got, err := loadChoices(t, androidCfg+"[docs]\nchoice = \"own\"\nformat = 1\n")
	if err != nil || got.Docs != (Choice{Value: "own", Format: 1, Set: true}) || got.Spec.Set {
		t.Fatalf("%+v %v", got, err)
	}
	accepted(t, androidCfg+"[docs]\nchoice = \"playbook\"\nformat = 2\n")
	if got, err := choicesOf(t.TempDir()); err != nil || got != (Choices{}) {
		t.Fatalf("absent file: %+v %v", got, err)
	}
}

func TestSpecChoiceKeysAccepted(t *testing.T) {
	text := androidCfg + "[spec]\nchoice = \"playbook\"\nformat = 1\nspecs = [\"s/*.md\"]\n"
	got, err := loadChoices(t, text)
	if err != nil || got.Spec != (Choice{Value: "playbook", Format: 1, Set: true}) || got.Docs.Set {
		t.Fatalf("%+v %v", got, err)
	}
	if cfg := accepted(t, text); cfg.Spec.Choice.Value != "playbook" {
		t.Fatalf("%+v", cfg.Spec)
	}
	root := t.TempDir()
	writeCfg(t, root, text)
	if st, err := LoadSpec(root); err != nil || st == nil || st.Specs[0] != "s/*.md" {
		t.Fatalf("LoadSpec %+v %v", st, err)
	}
}

func TestChoiceInvalid(t *testing.T) {
	for _, c := range []struct{ body, table, key string }{
		{"[docs]\nchoice = \"mine\"\n", "[docs]", "`choice`"},
		{"[docs]\nchoice = 1\n", "[docs]", "`choice`"},
		{"[docs]\nformat = 0\n", "[docs]", "`format`"},
		{"[docs]\nformat = -1\n", "[docs]", "`format`"},
		{"[docs]\nformat = \"1\"\n", "[docs]", "`format`"},
		{"[docs]\nextra = 1\n", "[docs]", "extra"},
		{"docs = 3\n", "[docs]", "docs"},
		{"[spec]\nchoice = \"mine\"\n", "[spec]", "`choice`"},
		{"[spec]\nformat = 1.5\n", "[spec]", "`format`"},
		{"[spec]\nformat = \"1\"\n", "[spec]", "`format`"},
	} {
		t.Run(c.body, func(t *testing.T) {
			text := androidCfg + c.body
			_, err := loadChoices(t, text)
			var e *Error
			if !errors.As(err, &e) || !strings.Contains(err.Error(), c.table) || !strings.Contains(err.Error(), c.key) {
				t.Errorf("Choices %q: %v", c.body, err)
			}
			refused(t, text, c.table, c.key)
		})
	}
	// LoadSpec refuses an invalid [spec] choice too
	root := t.TempDir()
	writeCfg(t, root, androidCfg+"[spec]\nchoice = \"mine\"\n")
	if _, err := LoadSpec(root); err == nil {
		t.Error("LoadSpec accepted choice = mine")
	}
}

func TestEmptyStacksValid(t *testing.T) {
	cfg := accepted(t, "repo = \"/nowhere\"\nref = \"v1\"\nstacks = []\n")
	if len(cfg.Stacks) != 0 || !cfg.Core {
		t.Fatalf("%+v", cfg)
	}
	refused(t, "repo = \"/nowhere\"\nref = \"v1\"\nstacks = \"x\"\n", "`stacks` must be a list")
}

// TestChoiceFormatWithoutChoiceIsError: `format` alone in [docs] or [spec] is a config error naming
// the missing `choice` key, through every reader (an owner ruling, as for the other invalid answers).
func TestChoiceFormatWithoutChoiceIsError(t *testing.T) {
	for _, table := range []string{"docs", "spec"} {
		t.Run(table, func(t *testing.T) {
			text := androidCfg + "[" + table + "]\nformat = 1\n"
			want := "[" + table + "] choice"
			refused(t, text, want)
			_, err := loadChoices(t, text)
			var e *Error
			if !errors.As(err, &e) || !strings.Contains(err.Error(), want) {
				t.Errorf("Choices %q: %v, want an *Error naming %q", text, err, want)
			}
			root := t.TempDir()
			writeCfg(t, root, text)
			_, err = LoadSpec(root)
			if table == "spec" && (err == nil || !strings.Contains(err.Error(), want)) {
				t.Errorf("LoadSpec %q: %v, want an error naming %q", text, err, want)
			}
			if table == "docs" && err != nil {
				t.Errorf("LoadSpec reads [spec] only: %q: %v", text, err)
			}
		})
	}
}

// TestChoiceWithoutFormatValid: `choice` alone is an answer without a format version.
func TestChoiceWithoutFormatValid(t *testing.T) {
	for _, table := range []string{"docs", "spec"} {
		t.Run(table, func(t *testing.T) {
			text := androidCfg + "[" + table + "]\nchoice = \"own\"\n"
			accepted(t, text)
			got, err := loadChoices(t, text)
			want := Choice{Value: "own", Set: true}
			if err != nil || (table == "docs" && got.Docs != want) || (table == "spec" && got.Spec != want) {
				t.Errorf("%s: %+v %v", table, got, err)
			}
		})
	}
}

// TestUnknownTopKeyOnce: one top-level key check, so validate, LoadSpec and Choices refuse an
// unknown key (and the removed `core_stack`) with the same message.
func TestUnknownTopKeyOnce(t *testing.T) {
	for _, text := range []string{androidCfg + "bogus = 1\n[spec]\nspecs = [\"a\"]\n", androidCfg + "core_stack = \"elixir\"\n"} {
		t.Run(fmt.Sprintf("%q", text), func(t *testing.T) {
			root := t.TempDir()
			writeCfg(t, root, text)
			_, errLoad := Load(root)
			_, errSpec := LoadSpec(root)
			_, errChoices := choicesOf(root)
			if errLoad == nil || errSpec == nil || errChoices == nil {
				t.Fatalf("%q: accepted: %v / %v / %v", text, errLoad, errSpec, errChoices)
			}
			if errLoad.Error() != errSpec.Error() || errLoad.Error() != errChoices.Error() {
				t.Errorf("%q: messages differ:\n%s\n%s\n%s", text, errLoad, errSpec, errChoices)
			}
		})
	}
}

// TestParseConfigOnBytes: the one parse is callable on given bytes (no file), and its methods read
// the same tables as the file readers.
func TestParseConfigOnBytes(t *testing.T) {
	pc, err := ParseConfig([]byte(androidCfg+"[docs]\nchoice = \"own\"\nformat = 1\n[spec]\nspecs = [\"s/*.md\"]\n"), "x/buenzli.toml")
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := pc.Validate(); err != nil || cfg.Stacks[0] != "android" {
		t.Fatalf("Validate %+v %v", cfg, err)
	}
	if st, err := pc.Spec(); err != nil || st.Specs[0] != "s/*.md" {
		t.Fatalf("Spec %+v %v", st, err)
	}
	if c, err := pc.Choices(); err != nil || c.Docs != (Choice{Value: "own", Format: 1, Set: true}) {
		t.Fatalf("Choices %+v %v", c, err)
	}
	if _, err := ParseConfig([]byte("[spec\n"), "buenzli.toml"); err == nil {
		t.Fatal("unparsable text accepted")
	}
	var none *ParsedConfig // an absent file: no tables, no answers, and Validate refuses it
	var e *Error
	if cfg, err := none.Validate(); cfg != nil || !errors.As(err, &e) || !strings.Contains(err.Error(), "buenzli.toml not found") {
		t.Fatalf("nil Validate %+v %v", cfg, err)
	}
	if st, err := none.Spec(); st != nil || err != nil {
		t.Fatalf("nil Spec %+v %v", st, err)
	}
	if c, err := none.Choices(); c != (Choices{}) || err != nil {
		t.Fatalf("nil Choices %+v %v", c, err)
	}
}

// TestConfigOverTheCapIsRefused: buenzli.toml is read with a cap (rule INPUT-03) and only as a
// regular file; a folder still answers "Is a directory" (TestUnexpectedReadFailuresAnswerLikeZeroFour).
func TestConfigOverTheCapIsRefused(t *testing.T) {
	root := t.TempDir()
	writeCfg(t, root, "# "+strings.Repeat("x", MaxReadBytes)+"\n")
	if _, err := Load(root); err == nil || err.Error() != "buenzli.toml is larger than 1048576 bytes" {
		t.Fatalf("err = %v", err)
	}
}

// choicesOf is ReadConfig, then ParsedConfig.Choices: the reading the live callers make (the live callers
// read it this way).
func choicesOf(root string) (Choices, error) {
	pc, err := ReadConfig(root)
	if err != nil {
		return Choices{}, err
	}
	return pc.Choices()
}

// The folder answer carries the EISDIR number 21 on every OS: on Windows Go's syscall.EISDIR
// is an invented number (it leaked as "[Errno 536870954]" when the read went through fileio).
func TestFolderAnswerIsErrnoTwentyOneOnEveryOS(t *testing.T) {
	name, text, ok := pyExceptionText(&osCallError{path: "x", err: syscall.EISDIR})
	if !ok || name != "IsADirectoryError" || text != "[Errno 21] Is a directory: 'x'" {
		t.Fatalf("%v %q %q", ok, name, text)
	}
}

// TestFolderReadAnswerOnEveryOS: the error of reading a real folder as a file (EISDIR on POSIX,
// ERROR_INVALID_FUNCTION on Windows) answers as IsADirectoryError with errno 21 and kind
// not_regular on every OS.
func TestFolderReadAnswerOnEveryOS(t *testing.T) {
	dir := t.TempDir()
	_, readErr := os.ReadFile(dir)
	if readErr == nil {
		t.Fatalf("os.ReadFile(%q) = nil error, want one", dir)
	}
	call := &osCallError{path: dir, err: readErr}
	name, text, ok := pyExceptionText(call)
	want := "[Errno 21] Is a directory: " + pyReprStr(dir)
	if !ok || name != "IsADirectoryError" || text != want {
		t.Errorf("pyExceptionText(%v) = %v %q %q, want IsADirectoryError %q", readErr, ok, name, text, want)
	}
	if got := errkind.Of(call); got != errkind.NotRegular {
		t.Errorf("errkind.Of(osCallError{%q, %v}) = %q, want %q", dir, readErr, got, errkind.NotRegular)
	}
}

// TestOSCallAnswerIsLinuxOnEveryOS: real failed calls answer with the exception name, errno and
// message Linux gives (Windows codes go through CPython's winerror_to_errno, PC/errmap.h).
func TestOSCallAnswerIsLinuxOnEveryOS(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	writeFileT(t, file, "x")
	full := filepath.Join(dir, "full")
	writeFileT(t, filepath.Join(full, "f"), "x")
	enotempty := 39 // Linux's number, which Windows answers too
	if runtime.GOOS != "windows" {
		enotempty = int(syscall.ENOTEMPTY) // macOS: 66, as CPython there says
	}
	below := filepath.Join(file, "x")
	missingBelow := filepath.Join(dir, "absent", "x")
	_, belowErr := os.OpenFile(below, os.O_CREATE|os.O_WRONLY, 0o600)
	_, missingErr := os.OpenFile(missingBelow, os.O_CREATE|os.O_WRONLY, 0o600)
	missingSrc := filepath.Join(dir, "absent-src")
	renameErr := os.Rename(missingSrc, file)
	for _, c := range []struct {
		name, path, path2 string
		err               error
		wantName          string
		wantText          string
		wantKind          errkind.Kind
	}{
		{"rename a missing source over a file", missingSrc, file, renameErr, "FileNotFoundError", "[Errno 2] No such file or directory: " + pyReprStr(missingSrc) + " -> " + pyReprStr(file), errkind.NotFound},
		{"mkdir over a file", file, "", os.Mkdir(file, 0o755), "FileExistsError", "[Errno 17] File exists: " + pyReprStr(file), errkind.IO},
		{"create below a file", below, "", belowErr, "NotADirectoryError", "[Errno 20] Not a directory: " + pyReprStr(below), errkind.IO},
		{"create below a missing folder", missingBelow, "", missingErr, "FileNotFoundError", "[Errno 2] No such file or directory: " + pyReprStr(missingBelow), errkind.NotFound},
		{"remove a folder that is not empty", full, "", os.Remove(full), "OSError", fmt.Sprintf("[Errno %d] Directory not empty: %s", enotempty, pyReprStr(full)), errkind.IO},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.err == nil {
				t.Fatalf("%s: the call did not fail", c.name)
			}
			call := &osCallError{path: c.path, path2: c.path2, err: c.err}
			name, text, ok := pyExceptionText(call)
			if !ok || name != c.wantName || text != c.wantText {
				t.Errorf("pyExceptionText(%v) = %v %q %q, want %q %q", c.err, ok, name, text, c.wantName, c.wantText)
			}
			if got := errkind.Of(call); got != c.wantKind {
				t.Errorf("errkind.Of(osCallError{%q, %v}) = %q, want %q", c.path, c.err, got, c.wantKind)
			}
		})
	}
}

// TestWindowsCodesMapAsCPython: the Windows error codes and the errno CPython's winerror_to_errno
// (PC/errmap.h) gives them, answered as Linux names that errno; a pure table, run on every OS.
func TestWindowsCodesMapAsCPython(t *testing.T) {
	for _, c := range []struct {
		code      syscall.Errno
		underFile bool
		want      pyPosix
		ok        bool
	}{
		{2, false, pyENOENT, true}, {3, false, pyENOENT, true}, {15, false, pyENOENT, true},
		{53, false, pyENOENT, true}, {67, false, pyENOENT, true}, {161, false, pyENOENT, true},
		{206, false, pyENOENT, true},
		{2, true, pyENOTDIR, true}, {3, true, pyENOTDIR, true}, {267, false, pyENOTDIR, true},
		{5, false, pyEACCES, true}, {32, false, pyEACCES, true}, {33, false, pyEACCES, true},
		{65, false, pyEACCES, true}, {167, false, pyEACCES, true},
		{80, false, pyEEXIST, true}, {183, false, pyEEXIST, true},
		{145, false, pyENOTEMPTY, true},
		{1, false, pyPosix{}, false}, {112, false, pyPosix{}, false}, {87, false, pyPosix{}, false},
	} {
		got, ok := winPyPosix(c.code, c.underFile)
		if got != c.want || ok != c.ok {
			t.Errorf("winPyPosix(%d, %v) = %v %v, want %v %v", c.code, c.underFile, got, ok, c.want, c.ok)
		}
	}
}

// TestConfigReadFailuresAreErrors: a folder named buenzli.toml and a text that is not UTF-8 come
// back as errors from Load, ReadConfig and ParseConfig (never a panic), each carrying the exception name and text that Main prints after "unexpected ", and their kinds.
func TestConfigReadFailuresAreErrors(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ConfigName), 0o755); err != nil {
		t.Fatal(err)
	}
	dirMsg := "IsADirectoryError: [Errno 21] Is a directory: " + pyReprStr(filepath.Join(root, ConfigName))
	if _, err := Load(root); err == nil || err.Error() != dirMsg || !IsReadFailure(err) || errkind.Of(err) != errkind.NotRegular {
		t.Errorf("Load: %v", err)
	}
	if _, err := ReadConfig(root); err == nil || err.Error() != dirMsg || !IsReadFailure(err) {
		t.Errorf("ReadConfig: %v", err)
	}
	decMsg := "UnicodeDecodeError: 'utf-8' codec can't decode byte 0xff in position 0: invalid start byte"
	if _, err := ParseConfig([]byte("\xff"), ConfigName); err == nil || err.Error() != decMsg || !IsReadFailure(err) || errkind.Of(err) != errkind.Decode {
		t.Errorf("ParseConfig: %v", err)
	}
	root = t.TempDir()
	writeCfg(t, root, "\xff")
	if _, err := Load(root); err == nil || err.Error() != decMsg || !IsReadFailure(err) {
		t.Errorf("Load of invalid UTF-8: %v", err)
	}
	writeCfg(t, root, "[spec\n")
	if _, err := Load(root); err == nil || IsReadFailure(err) || errkind.Of(err) != errkind.Refused {
		t.Errorf("a refusal is not unexpected: %v", err)
	}
	// another failed step is unexpected but no read failure of the config
	if IsReadFailure(&uncaughtError{Name: "ValueError", Text: "embedded null byte"}) {
		t.Error("an uncaughtError is no read failure")
	}
	if text, ok := unexpectedText(&uncaughtError{Name: "ValueError", Text: "embedded null byte"}); !ok || text != "unexpected ValueError: embedded null byte" {
		t.Errorf("unexpectedText of an uncaughtError: %q %v", text, ok)
	}
}

// TestOSCallFailedKeepsTheCauseKind: the uncaughtError of a failed operating-system call keeps the
// kind of its cause, its text unchanged; one without a cause is errkind.Other.
func TestOSCallFailedKeepsTheCauseKind(t *testing.T) {
	for cause, want := range map[error]errkind.Kind{
		syscall.ENOENT: errkind.NotFound, syscall.EACCES: errkind.Permission, syscall.EISDIR: errkind.NotRegular,
	} {
		t.Run(fmt.Sprint(cause), func(t *testing.T) {
			err := osCallFailed("p", "", cause)
			if got := errkind.Of(err); got != want {
				t.Errorf("%v: kind %s, want %s", cause, got, want)
			}
			name, text, _ := pyExceptionText(&osCallError{path: "p", err: cause})
			if err.Error() != name+": "+text {
				t.Errorf("%v: text %q", cause, err.Error())
			}
		})
	}
	if got := errkind.Of(&uncaughtError{Name: "IndexError", Text: "list index out of range"}); got != errkind.Other {
		t.Errorf("no cause: %s", got)
	}
}

// writeFileT writes text to path, its folders made first.
func writeFileT(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestDecodeAfterTheChecksReportsADisagreement settles the open question on the post-check decode
// error: no buenzli.toml that the checks accept reaches it (a probe of wrong-typed,
// wrong-cased and out-of-range values for every key found none), but the branch stays, because the
// decoder and the checks are two readers of one text. This pins what it reports when they disagree
// (a check that lets a type through): the decoder's error, wrapped and named, never a zero value.
func TestDecodeAfterTheChecksReportsADisagreement(t *testing.T) {
	const prefix = "buenzli.toml: decode after the checks accepted it: "
	disagree := func(text string, raw map[string]any) *ParsedConfig {
		return &ParsedConfig{text: text, raw: raw}
	}
	for name, run := range map[string]func() error{
		"Validate's decodeConfig": func() error {
			_, err := disagree("repo = 1\n", map[string]any{}).decodeConfig()
			return err
		},
		"Spec": func() error {
			_, err := disagree("[spec]\nformat = \"x\"\n", map[string]any{"spec": map[string]any{}}).Spec()
			return err
		},
		"Choices": func() error {
			_, err := disagree("[docs]\nformat = \"x\"\n", map[string]any{"docs": map[string]any{}}).Choices()
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := run()
			if err == nil || !strings.HasPrefix(err.Error(), prefix) || errors.Unwrap(err) == nil {
				t.Errorf("%s on a text the checks did not see: error %v, want a wrapped error starting %q", name, err, prefix)
			}
		})
	}
}

const goCfg = "repo = \"/nowhere\"\nref = \"v1\"\nstacks = [\"go\"]\n"

func TestCodeAccepted(t *testing.T) {
	cfg := accepted(t, goCfg+"[code]\ngo = [\"auth/**/*.go\", \"hash/*.go\"]\n")
	if diff := cmp.Diff(map[string][]string{"go": {"auth/**/*.go", "hash/*.go"}}, cfg.Code); diff != "" {
		t.Errorf("cfg.Code mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"go"}, cfg.CodeNames); diff != "" {
		t.Errorf("cfg.CodeNames mismatch (-want +got):\n%s", diff)
	}
	if cfg := accepted(t, goCfg); cfg.Code != nil || cfg.CodeNames != nil {
		t.Errorf("absent [code]: %+v %+v", cfg.Code, cfg.CodeNames)
	}
}

func TestCodeRefusals(t *testing.T) {
	cases := []struct{ name, text, want string }{
		{"stack not listed", goCfg + "[code]\nandroid = [\"a/*.kt\"]\n", "[code] names a stack not in stacks: android"},
		{"elixir", elixirCfg + "[code]\nelixir = [\"lib/**\"]\n", "[code] elixir is not supported: the Elixir files take their globs from [[elixir.files]]"},
		{"empty table", goCfg + "[code]\n", "[code] is empty: add <stack> = [...] or remove the table"},
		{"empty list", goCfg + "[code]\ngo = []\n", "buenzli.toml: [code] go must be a non-empty list of non-empty glob strings"},
		{"non-string item", goCfg + "[code]\ngo = [1]\n", "buenzli.toml: [code] go must be a non-empty list of non-empty glob strings"},
		{"empty string", goCfg + "[code]\ngo = [\"\"]\n", "buenzli.toml: [code] go must be a non-empty list of non-empty glob strings"},
		{"non-table", goCfg + "code = 1\n", "buenzli.toml: [code] maps a listed stack to a list of package-folder globs"},
		{"bad key name", goCfg + "[code]\n\"Go\" = [\"a/*.go\"]\n", "buenzli.toml: invalid [code] key 'Go' (a stack name: a-z, 0-9, _ and -)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			refused(t, c.text, c.want)
		})
	}
}

func TestCodeNamesOrder(t *testing.T) {
	cfg := accepted(t, "repo = \"/nowhere\"\nref = \"v1\"\nstacks = [\"android\", \"go\"]\n[code]\ngo = [\"auth/*.go\"]\nandroid = [\"app/*.kt\"]\n")
	if diff := cmp.Diff([]string{"go", "android"}, cfg.CodeNames); diff != "" {
		t.Errorf("cfg.CodeNames mismatch (-want +got):\n%s", diff)
	}
}

func TestCodeElixirMode(t *testing.T) {
	cfg := accepted(t, "stacks = [\"elixir\", \"go\"]\notp_app = \"demo_app\"\n[code]\ngo = [\"auth/*.go\"]\n"+liveviewT)
	if diff := cmp.Diff(map[string][]string{"go": {"auth/*.go"}}, cfg.Code); diff != "" {
		t.Errorf("cfg.Code mismatch (-want +got):\n%s", diff)
	}
}

func TestLoadSpecAcceptsCode(t *testing.T) {
	root := t.TempDir()
	writeCfg(t, root, goCfg+"[code]\ngo = [\"auth/*.go\"]\n")
	if _, err := LoadSpec(root); err != nil {
		t.Fatal(err)
	}
}
