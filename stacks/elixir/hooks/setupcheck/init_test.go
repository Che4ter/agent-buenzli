package setupcheck

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
)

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

// TestInitBodyNamesEveryModule: the comment is where a user picks from.
func TestInitBodyNamesEveryModule(t *testing.T) {
	var want []string
	for _, name := range markdownNames(t, "modules") {
		want = append(want, `"`+strings.TrimSuffix(name, ".md")+`"`)
	}
	slices.Sort(want)
	if line := "# " + strings.Join(want, ", ") + "\n"; !strings.Contains(initBody, line) {
		t.Errorf("initBody = %q, want the line %q", initBody, line)
	}
}

// fetchRules runs the fetch-rules command with the Elixir contributor, as the binary wires it.
func fetchRules(t *testing.T, args ...string) (code int, stdout string) {
	t.Helper()
	var out, errb strings.Builder
	code = fetchrules.Options{Inits: map[string]fetchrules.InitFunc{"elixir": InitPart}}.Main(t.Context(), args, &out, &errb)
	return code, out.String() + errb.String()
}

// TestInitWritesTheShortForm: for one app and for an umbrella; the name of the app comes from Mix.
func TestInitWritesTheShortForm(t *testing.T) {
	for name, mix := range map[string]string{
		"one app":  "def project, do: [app: :lending]\n",
		"umbrella": "def project, do: [apps_path: \"apps\"]\n",
	} {
		t.Run(name, func(t *testing.T) {
			root := mixProject(t, "lending")
			writeFile(t, filepath.Join(root, "mix.exs"), mix)
			if code, out := fetchRules(t, "--init", "--root", root); code != 0 {
				t.Fatalf("--init = %d: %s", code, out)
			}
			cfg, err := projconfig.Load(root)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Elixir == nil || cfg.OTPApp != nil || len(cfg.OverrideNames) != 0 {
				t.Errorf("config = %+v, want elixir with nothing of its own", cfg)
			}
		})
	}
}

// TestInitOnlyAtTheMixRoot: a folder below it and one without Mix take no part.
func TestInitOnlyAtTheMixRoot(t *testing.T) {
	sub := filepath.Join(mixProject(t, "lending"), "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{sub, t.TempDir()} {
		if _, present, err := InitPart(t.Context(), root, nil); present || err != nil {
			t.Errorf("InitPart(%s) = %v, %v; want not present", root, present, err)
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

// TestInitPartCarriesThePin: --init reads the pin for what only newer versions accept; a
// mix.lock that cannot be read is a note, not a refusal.
func TestInitPartCarriesThePin(t *testing.T) {
	cases := []struct {
		name, lock string
		pin        string
		note       string
	}{
		{name: "tag", lock: lockWithTag("v0.17.0"), pin: "v0.17.0"},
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

// TestInitRefusesAnOldPin: that version refuses the short form, so nothing is written.
func TestInitRefusesAnOldPin(t *testing.T) {
	t.Setenv("MIX_DEPS_PATH", "")
	root := mixProject(t, "lending")
	write(t, filepath.Join(root, "mix.lock"), lockWithTag("v0.14.0"))
	if code, out := fetchRules(t, "--init", "--root", root); code != 2 || !strings.Contains(out, "pins v0.14.0, which does not read") || !strings.Contains(out, "mix deps.update buenzli_elixir") {
		t.Errorf("--init = %d %q, want 2 and the way out", code, out)
	}
	if _, err := os.Stat(filepath.Join(root, "buenzli.toml")); err == nil {
		t.Error("a refused --init wrote a config")
	}
}
