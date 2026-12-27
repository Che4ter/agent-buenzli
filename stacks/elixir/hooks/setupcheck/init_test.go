package setupcheck

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/tomlfile"
)

func TestInitPartOtpApp(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	writeFile(t, filepath.Join(root, "mix.exs"), "defmodule Demo.MixProject do\n  # app: :commented\n  def project do\n    [\n      otp_app: :nope,\n      app: :demo_app,\n      deps: [{:x, app: false}]\n    ]\n  end\nend\n")
	part, present, err := InitPart(context.Background(), root, nil)
	if err != nil || !present {
		t.Fatalf("present %v, err %v", present, err)
	}
	if part.Stack != "elixir" || len(part.Top) != 1 || part.Top[0] != `otp_app = "demo_app"` {
		t.Errorf("part %+v", part)
	}
	// below a Mix root: not present
	sub := filepath.Join(root, "sub")
	os.MkdirAll(sub, 0o755)
	if _, present, err := InitPart(context.Background(), sub, nil); present || err != nil {
		t.Errorf("sub folder: present %v err %v", present, err)
	}
	// no mix.exs at all
	if _, present, err := InitPart(context.Background(), t.TempDir(), nil); present || err != nil {
		t.Errorf("empty: present %v err %v", present, err)
	}
}

func TestInitPartUmbrellaRefused(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	writeFile(t, filepath.Join(root, "mix.exs"), "defmodule U.MixProject do\n  def project, do: [apps_path: \"apps\"]\nend\n")
	_, _, err := InitPart(context.Background(), root, nil)
	if err == nil || !strings.Contains(err.Error(), "umbrella") || !strings.Contains(err.Error(), "step 4") {
		t.Errorf("err %v", err)
	}
	// no app: at all
	root2, _ := filepath.EvalSymlinks(t.TempDir())
	writeFile(t, filepath.Join(root2, "mix.exs"), "defmodule X.MixProject do\nend\n")
	if _, _, err := InitPart(context.Background(), root2, nil); err == nil || !strings.Contains(err.Error(), "step 4") {
		t.Errorf("no app: err %v", err)
	}
}

type configEntry struct {
	Name    string   `toml:"name"`
	Sources []string `toml:"sources"`
	Paths   []string `toml:"paths"`
}

// configEntries are the [[elixir.files]] entries of a buenzli.toml text, by name.
func configEntries(t *testing.T, text string) []configEntry {
	t.Helper()
	var cfg struct {
		Elixir struct {
			Files []configEntry `toml:"files"`
		} `toml:"elixir"`
	}
	if _, err := tomlfile.Decode(text, &cfg); err != nil {
		t.Fatalf("decode: %v\n%s", err, text)
	}
	slices.SortFunc(cfg.Elixir.Files, func(a, b configEntry) int { return strings.Compare(a.Name, b.Name) })
	return cfg.Elixir.Files
}

// exampleRuleEntries are the entries of buenzli.toml.example for the rule files (not the modules).
func exampleRuleEntries(t *testing.T, app string) []configEntry {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "checks", "buenzli.toml.example"))
	if err != nil {
		t.Fatal(err)
	}
	entries := configEntries(t, strings.ReplaceAll(string(data), "demo_app", app))
	return slices.DeleteFunc(entries, func(e configEntry) bool {
		return !strings.HasPrefix(e.Sources[0], "stacks/elixir/rules/")
	})
}

// markdownNames are the .md files of a folder of the stack that a consumer receives.
func markdownNames(t *testing.T, kind string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", kind, "*.md"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no files in %s: %v", kind, err)
	}
	var names []string
	for _, p := range paths {
		if name := filepath.Base(p); name != "README.md" {
			names = append(names, name)
		}
	}
	return names
}

func mixProject(t *testing.T, app string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "mix.exs"), "def project, do: [app: :"+app+"]\n")
	return root
}

func equalEntry(a, b configEntry) bool {
	return a.Name == b.Name && slices.Equal(a.Sources, b.Sources) && slices.Equal(a.Paths, b.Paths)
}

func TestInitBodyNamesEveryDeliveredRule(t *testing.T) {
	var got, want []string
	for _, e := range configEntries(t, initBody) {
		got = append(got, e.Name+" "+strings.Join(e.Sources, " "))
	}
	for _, name := range markdownNames(t, "rules") {
		want = append(want, name+" stacks/elixir/rules/"+name)
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("entries of initBody = %q, want %q", got, want)
	}
	for _, name := range markdownNames(t, "modules") {
		if !regexp.MustCompile(`(?m)^#.*[ :]` + regexp.QuoteMeta(name)).MatchString(initBody) {
			t.Errorf("initBody names the module %s in no comment", name)
		}
	}
}

func TestInitBodyEqualsExampleGlobs(t *testing.T) {
	got, want := configEntries(t, initBody), exampleRuleEntries(t, "demo_app")
	if !slices.EqualFunc(got, want, equalEntry) {
		t.Errorf("entries of initBody = %v, want %v (buenzli.toml.example)", got, want)
	}
}

func TestInitUsesTheAppName(t *testing.T) {
	part, _, err := InitPart(t.Context(), mixProject(t, "lending"), nil)
	if err != nil {
		t.Fatal(err)
	}
	got, want := configEntries(t, part.Body), exampleRuleEntries(t, "lending")
	if !slices.EqualFunc(got, want, equalEntry) {
		t.Errorf("entries of InitPart(lending).Body = %v, want %v", got, want)
	}
	if strings.Contains(part.Body, "demo_app") {
		t.Errorf("InitPart(lending).Body still names demo_app:\n%s", part.Body)
	}
}

// fetchRules runs the fetch-rules command with the Elixir contributor, as the binary wires it.
func fetchRules(t *testing.T, args ...string) (code int, stdout string) {
	t.Helper()
	var out, errb strings.Builder
	code = fetchrules.Options{Inits: map[string]fetchrules.InitFunc{"elixir": InitPart}}.Main(t.Context(), args, &out, &errb)
	return code, out.String() + errb.String()
}

func TestInitWritesAConfigElixirModeAccepts(t *testing.T) {
	root := mixProject(t, "lending")
	if code, out := fetchRules(t, "--init", "--root", root); code != 0 {
		t.Fatalf("--init = %d: %s", code, out)
	}
	code, out := fetchRules(t, "--elixir-config", "--root", root)
	if code != 0 {
		t.Fatalf("--elixir-config = %d, want 0: %s", code, out)
	}
	for _, name := range markdownNames(t, "rules") {
		if !strings.Contains(out, `"stacks/elixir/rules/`+name+`"`) {
			t.Errorf("--elixir-config lists no %s: %s", name, out)
		}
	}
}

func TestInitLeavesAnExistingConfig(t *testing.T) {
	root := mixProject(t, "lending")
	const own = "stacks = [\"elixir\"]\n"
	writeFile(t, filepath.Join(root, "buenzli.toml"), own)
	if code, out := fetchRules(t, "--init", "--root", root); code != 2 {
		t.Errorf("--init over a config = %d, want 2: %s", code, out)
	}
	got, err := os.ReadFile(filepath.Join(root, "buenzli.toml"))
	if err != nil || string(got) != own {
		t.Errorf("config = %q, %v; want %q", got, err, own)
	}
}

func TestAppNameIgnoresStringsAndHeredocs(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	mix := "defmodule D.MixProject do\n" +
		"  @s \"app: :in_string\"\n" +
		"  @t ~s(app: :in_sigil)\n" +
		"  @u ~S[app: :in_upper_sigil]\n" +
		"  @h \"\"\"\n  app: :in_heredoc\n  \"\"\"\n" +
		"  @c ?\"\n" +
		"  @x 1 # app: :in_comment\n" +
		"  def project, do: [app: :lending]\n" +
		"end\n"
	writeFile(t, filepath.Join(root, "mix.exs"), mix)
	part, present, err := InitPart(context.Background(), root, nil)
	if err != nil || !present || part.Top[0] != `otp_app = "lending"` {
		t.Fatalf("part %+v present %v err %v", part, present, err)
	}
	writeFile(t, filepath.Join(root, "mix.exs"), "defmodule D do\n  @s \"app: :x\" # app: :y\n  @h ~s(app: :z)\nend\n")
	if _, present, err := InitPart(context.Background(), root, nil); present || err == nil || !strings.Contains(err.Error(), "no app:") {
		t.Errorf("only text: present %v err %v", present, err)
	}
}

func TestUmbrellaCheckIgnoresStrings(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	writeFile(t, filepath.Join(root, "mix.exs"), "defmodule D do\n  @s \"apps_path: x\"\n  # apps_path: \"apps\"\n  def project, do: [app: :demo]\nend\n")
	if part, present, err := InitPart(context.Background(), root, nil); err != nil || !present || part.Top[0] != `otp_app = "demo"` {
		t.Errorf("not an umbrella: %+v %v %v", part, present, err)
	}
}

// TestInitPartCarriesThePin: --init reads the pin for what only newer versions accept; a
// mix.lock that cannot be read is a note, not a refusal.
func TestInitPartCarriesThePin(t *testing.T) {
	cases := []struct {
		name, lock string
		pin        string
		note       string
	}{
		{name: "tag", lock: lockWithTag("v0.10.0"), pin: "v0.10.0"},
		{name: "no lock"},
		{name: "lock too big", lock: strings.Repeat("x", 1<<20+1), note: "elixir: cannot read the pinned version ("},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("MIX_DEPS_PATH", "")
			root := mixProject(t, "lending")
			if c.lock != "" {
				write(t, filepath.Join(root, "mix.lock"), c.lock)
			}
			part, present, err := InitPart(t.Context(), root, nil)
			if !present || err != nil {
				t.Fatalf("InitPart = %v, %v", present, err)
			}
			if part.Pin != c.pin {
				t.Errorf("Pin = %q, want %q", part.Pin, c.pin)
			}
			if c.note == "" && len(part.Notes) != 0 || c.note != "" && (len(part.Notes) != 1 || !strings.HasPrefix(part.Notes[0], c.note)) {
				t.Errorf("Notes = %q, want %q", part.Notes, c.note)
			}
		})
	}
}
