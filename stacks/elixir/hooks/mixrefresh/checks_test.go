package mixrefresh

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
)

const exampleText = `g = Buenzli.Credo
# {Module.concat(g, OnlyInAComment), []}
checks: %{extra: [
  {Module.concat(g, NoSystemClock), []},
  {Module.concat(g, ObanDiscardReturn),
   [files: %{included: ["lib/"]}]},
  {Module.concat(g, IndexFromParams), []}
]}
`

func TestUnknownChecks(t *testing.T) {
	const known = "{Buenzli.Credo.NoSystemClock, []},\n{Buenzli.Credo.ObanDiscardReturn, []},\n"
	for name, tc := range map[string]struct {
		configs []string
		want    []string
	}{
		"one is not named":               {[]string{known}, []string{"IndexFromParams"}},
		"each in one of the configs":     {[]string{known, "# IndexFromParams: off, no lists here\n"}, nil},
		"a longer name is another check": {[]string{known + "MyIndexFromParams, IndexFromParamsToo"}, []string{"IndexFromParams"}},
		"none, sorted":                   {[]string{"g = Buenzli.Credo\n"}, []string{"IndexFromParams", "NoSystemClock", "ObanDiscardReturn"}},
		"no config":                      {nil, nil},
		"a config without the package":   {[]string{"%{configs: []}\n"}, nil},
		"it reads the example itself":    {[]string{"g = Buenzli.Credo\n{c, _} = Code.eval_file(\"deps/buenzli_elixir/stacks/elixir/checks/config.credo.exs.example\")\n"}, nil},
		"the example only in a comment":  {[]string{known + "# from config.credo.exs.example\n"}, []string{"IndexFromParams"}},
	} {
		t.Run(name, func(t *testing.T) {
			if diff := cmp.Diff(tc.want, unknownChecks(exampleText, tc.configs)); diff != "" {
				t.Errorf("unknownChecks (-want +got):\n%s", diff)
			}
		})
	}
}

// The example of this repository is written in the form unknownChecks reads.
func TestUnknownChecksOfTheShippedExample(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "checks", "config.credo.exs.example"))
	if err != nil {
		t.Fatal(err)
	}
	if got := unknownChecks(string(data), []string{"Buenzli.Credo"}); len(got) < 40 {
		t.Errorf("unknownChecks of the shipped example = %q, want each of its more than 40 checks", got)
	}
	if got := unknownChecks(string(data), []string{string(data)}); got != nil {
		t.Errorf("unknownChecks of a copy of the example = %q, want none", got)
	}
}

func TestChecksNote(t *testing.T) {
	const example = "deps/buenzli_elixir/stacks/elixir/checks/config.credo.exs.example"
	want := func(files string) string {
		return "Checks in config.credo.exs.example that " + files + " not name: IndexFromParams, ObanDiscardReturn. " +
			"Add them, or name each in a comment with the reason. Rows whose parameters changed: see the CHANGELOG"
	}
	const umbrella = "def project do\n[apps_path: \"apps\"]\nend\n"
	const config = "{Buenzli.Credo.NoSystemClock, []}\n"
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"config/.credo.exs":         {map[string]string{example: exampleText, "config/.credo.exs": config}, want("config/.credo.exs does")},
		".credo.exs":                {map[string]string{example: exampleText, ".credo.exs": config}, want(".credo.exs does")},
		"in the app":                {map[string]string{example: exampleText, "apps/web/.credo.exs": config}, want("apps/web/.credo.exs does")},
		"in another app":            {map[string]string{example: exampleText, "mix.exs": umbrella, ".credo.exs": config, "apps/core/.credo.exs": config}, want(".credo.exs, apps/core/.credo.exs do")},
		"named in another app":      {map[string]string{example: exampleText, "mix.exs": umbrella, ".credo.exs": config, "apps/core/.credo.exs": exampleText}, ""},
		"no config":                 {map[string]string{example: exampleText}, ""},
		"no example":                {map[string]string{".credo.exs": config}, ""},
		"a config that is a folder": {map[string]string{example: exampleText, ".credo.exs/x": ""}, "Whether a Credo config lacks checks of config.credo.exs.example is not known"},
	} {
		t.Run(name, func(t *testing.T) {
			got := ""
			if note, ok := checksNote(t.Context(), project(t, tc.files), "apps/web/mix.exs"); ok {
				got = note.Text
			}
			if got != tc.want {
				t.Errorf("checksNote = %q, want %q", got, tc.want)
			}
		})
	}
}
