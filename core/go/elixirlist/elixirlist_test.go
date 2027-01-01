package elixirlist

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
)

const (
	head  = "stacks = [\"elixir\"]\notp_app = \"demo_app\"\n"
	entry = "[[elixir.files]]\nname = \"liveview.md\"\nsources = [\"x\"]\n"
)

func parse(t *testing.T, text string) *projconfig.Parsed {
	t.Helper()
	pc, err := projconfig.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return pc
}

// TestValidate: the entries with everything they can hold, beside the parts of the config that both
// forms share.
func TestValidate(t *testing.T) {
	cfg, err := Validate(parse(t, "stacks = [\"elixir\", \"go\"]\notp_app = \"demo_app\"\n[modules]\ngo = [\"cli\"]\n"+
		"[overrides.\"core-time.md\"]\npaths = [\"lib/demo_app/**\"]\n[elixir]\nhouse_dir = \"rules/mine\"\n"+
		"[[elixir.files]]\nname = \"liveview.md\"\nsources = [\"phoenix:liveview\", \"stacks/elixir/rules/liveview.md\"]\n"+
		"[[elixir.files]]\nname = \"v1.2.md\"\nsources = [\"x\"]\npaths = [\"lib/**\", \":oban_workers\"]\nhouse = \"\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	empty := ""
	want := []File{
		{Name: "liveview.md", Sources: []string{"phoenix:liveview", "stacks/elixir/rules/liveview.md"}},
		{Name: "v1.2.md", Sources: []string{"x"}, Paths: []string{"lib/**", ":oban_workers"}, House: &empty},
	}
	if diff := cmp.Diff(want, cfg.Files); diff != "" {
		t.Errorf("Files mismatch (-want +got):\n%s", diff)
	}
	if cfg.Elixir.HouseDir != "rules/mine" || !cfg.Overrides["core-time.md"].HasPaths {
		t.Errorf("the shared parts = %+v, want the house folder and the override", cfg.Config)
	}
}

// TestValidateWithoutTheList: the short form and another stack are what projconfig says.
func TestValidateWithoutTheList(t *testing.T) {
	for _, text := range []string{
		"stacks = [\"elixir\"]\n[modules]\nelixir = [\"oban\"]\n[overrides.\"liveview.md\"]\nupstream = [\"phoenix:liveview\"]\n",
		"repo = \"r\"\nref = \"v1\"\nstacks = [\"go\"]\n",
	} {
		t.Run(text, func(t *testing.T) {
			want, err := parse(t, text).Validate()
			if err != nil {
				t.Fatal(err)
			}
			got, err := Validate(parse(t, text))
			if err != nil {
				t.Fatalf("Validate() = %v, want the config", err)
			}
			if diff := cmp.Diff(&Config{Config: want}, got); diff != "" {
				t.Errorf("Validate() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRefusals(t *testing.T) {
	const badName = "`name` must be a file name such as liveview.md (a-z, 0-9, then also _ . -, ending .md), got "
	cases := []struct{ name, text, want string }{
		{"files not a list", head + "[elixir]\nfiles = 3\n", "[elixir] `files` must be [[elixir.files]] tables"},
		{"an item not a table", head + "[elixir]\nfiles = [1]\n", "[elixir] `files` must be [[elixir.files]] tables"},
		{"name ending", head + "[[elixir.files]]\nname = \"x.txt\"\n", "[[elixir.files]] #1: " + badName + "\"x.txt\""},
		{"name in a folder", head + "[[elixir.files]]\nname = \"../x.md\"\n", "[[elixir.files]] #1: " + badName + "\"../x.md\""},
		{"name absent", head + entry + "[[elixir.files]]\nsources = [\"x\"]\n", "[[elixir.files]] #2: " + badName + "nothing"},
		{"name of a core file", head + "[[elixir.files]]\nname = \"core-x.md\"\n", "[[elixir.files]] \"core-x.md\": the name collides with the core-*.md files that fetch-rules writes; pick another name"},
		{"name of another stack's file", "stacks = [\"elixir\", \"go\"]\n[[elixir.files]]\nname = \"go-x.md\"\n", "[[elixir.files]] \"go-x.md\": the name collides with the go-*.md files that fetch-rules writes; pick another name"},
		{"duplicate", head + entry + entry, "[[elixir.files]] \"liveview.md\": duplicate name"},
		{"unknown key", head + entry + "x = 1\n", "[[elixir.files]] \"liveview.md\": unknown key \"x\"; allowed: house, name, paths, sources"},
		{"no sources", head + "[[elixir.files]]\nname = \"a.md\"\n", "[[elixir.files]] \"a.md\": `sources` must be a non-empty list of strings"},
		{"empty sources", head + "[[elixir.files]]\nname = \"a.md\"\nsources = []\n", "[[elixir.files]] \"a.md\": `sources` must be a non-empty list of strings"},
		{"sources of another type", head + "[[elixir.files]]\nname = \"a.md\"\nsources = [1]\n", "[[elixir.files]] \"a.md\": `sources` must be a non-empty list of strings"},
		{"paths", head + entry + "paths = \"x\"\n", "[[elixir.files]] \"liveview.md\": `paths` must be a list of strings"},
		{"paths shorthand", head + entry + "paths = [\":foo\"]\n", "[[elixir.files]] \"liveview.md\": unknown `paths` shorthand \":foo\"; the only shorthand is :oban_workers"},
		{"house", head + entry + "house = 1\n", "[[elixir.files]] \"liveview.md\": `house` must be a string"},
		{"no otp_app", "stacks = [\"elixir\"]\n" + entry, "[[elixir.files]] with core rules needs `otp_app = \"<otp_app>\"`: it replaces `my_app` in the core globs"},
		{"override of a listed file", head + entry + "[overrides.\"liveview.md\"]\nskip = true\n", "[overrides.\"liveview.md\"] names an [[elixir.files]] file: set its `paths` in [[elixir.files]] (the mix task writes it)"},
		{"modules of the short form", head + entry + "[modules]\nelixir = [\"oban\"]\n", "[modules] elixir and [[elixir.files]] do not go together: the list names the modules too"},
		{"override of the short form", head + entry + "[overrides.\"oban.md\"]\nadd_paths = [\"x\"]\n", "[overrides.\"oban.md\"] allows only `paths` and `skip` beside [[elixir.files]]"},
		{"a fault elsewhere", head + entry + "[spec]\nx = 1\n", "[spec]: unknown key(s) \"x\"; allowed: choice, format, gate_allow, plans, specs, ui"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Validate(parse(t, c.text))
			if want := "buenzli.toml: " + c.want; err == nil || err.Error() != want {
				t.Errorf("Validate() = %v\nwant %s", err, want)
			}
		})
	}
	t.Run("no core rules need no otp_app", func(t *testing.T) {
		if _, err := Validate(parse(t, "stacks = [\"elixir\"]\ncore = false\n"+entry)); err != nil {
			t.Errorf("Validate() = %v, want the config", err)
		}
	})
	t.Run("no file", func(t *testing.T) {
		var refusal *projconfig.Error
		if _, err := Validate(nil); !errors.As(err, &refusal) {
			t.Errorf("Validate(nil) = %v, want projconfig's refusal", err)
		}
	})
}

func TestLoad(t *testing.T) {
	root := t.TempDir()
	if _, err := Load(root); err == nil {
		t.Error("Load() without a file = nil error")
	}
	if err := os.WriteFile(filepath.Join(root, projconfig.Name), []byte(head+entry), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]File{{Name: "liveview.md", Sources: []string{"x"}}}, cfg.Files); diff != "" {
		t.Errorf("Load().Files mismatch (-want +got):\n%s", diff)
	}
}

// TestNames: also in a config that is refused.
func TestNames(t *testing.T) {
	for name, c := range map[string]struct {
		text string
		want []string
	}{
		"refused entries":  {"zz = 1\n" + entry + "[[elixir.files]]\nsources = []\n", []string{"liveview.md", ""}},
		"without the list": {head, nil},
		"not a list":       {head + "[elixir]\nfiles = 3\n", nil},
	} {
		t.Run(name, func(t *testing.T) {
			if diff := cmp.Diff(c.want, Names(parse(t, c.text))); diff != "" {
				t.Errorf("Names(%q) mismatch (-want +got):\n%s", c.text, diff)
			}
		})
	}
	if got := Names(nil); got != nil {
		t.Errorf("Names(nil) = %q, want none", got)
	}
}

// FuzzValidate: any text that parses gives a config or one refusal, never a panic.
func FuzzValidate(f *testing.F) {
	for _, seed := range []string{head, head + entry, head + entry + "paths = [\":x\"]\n", head + "[elixir]\nfiles = [1, {}]\n", "elixir = 3\n", ""} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		pc, err := projconfig.Parse(data)
		if err != nil {
			return
		}
		cfg, err := Validate(pc)
		var refusal *Error
		var shared *projconfig.Error
		if (cfg == nil) == (err == nil) || err != nil && !errors.As(err, &refusal) && !errors.As(err, &shared) {
			t.Errorf("Validate(%q) = %v, %v; want a config or a refusal", data, cfg, err)
		}
	})
}

func TestNeedsList(t *testing.T) {
	for pin, want := range map[string]bool{"v0.13.0": true, "0.4.0": true, "v0.15.0": false, "v0.15.0-rc.1": false, "v1.0.0": false,
		"v" + version.String(): false, "main": false, "": false} {
		if got := NeedsList(pin); got != want {
			t.Errorf("NeedsList(%q) = %v, want %v", pin, got, want)
		}
	}
}
