package golden

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/elixirlist"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
)

// invalidOnPurpose names the cases whose config text is invalid on purpose (the case proves what
// the setup check does with it) and the refusals each may meet: every invalid buenzli.toml of such a
// case must fail with one of them, and each must be met at least once. Every other buenzli.toml a
// case writes must pass the full validation.
var invalidOnPurpose = map[string][]string{
	// proves the setup check fails open on an invalid [docs] or [spec] answer
	"docs-invalid-choice-fails-open": {
		"[docs] `choice` must be",
		"[docs] `format` must be a positive integer",
		"[spec] `choice` must be",
	},
	// proves a file without `stacks` is no rules project: fetch-rules refuses it
	"config-docs-only": {"`stacks` must be a list of strings"},
	// prove the advice for a file that fetch-rules refuses; TestAdviceEndsInAValidConfig applies it
	"stack-not-listed-no-repo":     {"`stacks` must be a list of strings"},
	"stacks-missing-elixir-and-go": {"`stacks` must be a list of strings"},
	"stacks-missing-no-stack":      {"`stacks` must be a list of strings"},
	"rules-ref-elixir-removed":     {"`ref` is refused when"},
	// proves an invalid [refresh] auto counts as not set
	"refresh-auto-inside-the-range": {"auto must be true or false"},
}

// configProblems checks the buenzli.toml texts one case writes against the validation and the
// case's expected refusals; it returns one line per problem.
func configProblems(name string, configs []string, expected []string) []string {
	var bad []string
	met := map[string]bool{}
	for _, text := range configs {
		pc, err := projconfig.Parse([]byte(text))
		if err == nil {
			_, err = elixirlist.Validate(pc)
		}
		if err == nil {
			continue
		}
		msg := strings.SplitN(err.Error(), "\n", 2)[0]
		hit := ""
		for _, want := range expected {
			if strings.Contains(msg, want) {
				hit = want
				break
			}
		}
		if hit == "" {
			bad = append(bad, name+": "+msg)
			continue
		}
		met[hit] = true
	}
	for _, want := range expected {
		if !met[want] {
			bad = append(bad, name+": no config meets the expected refusal "+want)
		}
	}
	return bad
}

// TestGoldenConfigsAreValid: a case that writes a buenzli.toml writes one `fetch-rules` accepts, so
// the setup check is not proven against a config the real tool refuses. Validate does not read
// mix.lock, so the pin needs no file here.
func TestGoldenConfigsAreValid(t *testing.T) {
	var files []string
	all := allCaseFiles(t)
	for _, area := range areas(t) {
		files = append(files, all[area]...)
	}
	var bad []string
	seen := map[string]bool{}
	for _, file := range files {
		c, err := loadCase(file)
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(file), err)
			continue
		}
		steps := append([]Step(nil), c.Steps...)
		for _, call := range c.Calls {
			steps = append(steps, call.Steps...)
		}
		var configs []string
		for _, s := range steps {
			if s.Write != nil && filepath.Base(*s.Write) == "buenzli.toml" {
				configs = append(configs, s.Text)
			}
		}
		seen[c.Name] = true
		bad = append(bad, configProblems(c.Name, configs, invalidOnPurpose[c.Name])...)
	}
	for name := range invalidOnPurpose {
		if !seen[name] {
			bad = append(bad, name+": listed in invalidOnPurpose, but no case has that name")
		}
	}
	slices.Sort(bad)
	for _, b := range bad {
		t.Error(b)
	}
}

// The guard itself: an exempt case fails on a refusal it does not expect, and on an expected
// refusal it no longer meets; a valid config passes everywhere.
func TestConfigProblemsKeysOnTheRefusal(t *testing.T) {
	const head = "repo = \"https://github.com/Che4ter/agent-buenzli.git\"\nref = \"v0.5.0\"\nstacks = []\n\n"
	valid := head + "[docs]\nchoice = \"own\"\n"
	badChoice := head + "[docs]\nchoice = \"mine\"\n"
	unknownKey := head + "nope = 1\n"
	exp := []string{"[docs] `choice` must be"}
	if got := configProblems("c", []string{valid, badChoice}, exp); len(got) != 0 {
		t.Errorf("expected refusal: %q", got)
	}
	if got := configProblems("c", []string{badChoice, unknownKey}, exp); len(got) != 1 || strings.Contains(got[0], "expected refusal") {
		t.Errorf("an accidental second invalid config: %q", got)
	}
	if got := configProblems("c", []string{valid}, exp); len(got) != 1 || !strings.Contains(got[0], "no config meets the expected refusal") {
		t.Errorf("a refusal no longer met: %q", got)
	}
	if got := configProblems("c", []string{badChoice}, nil); len(got) != 1 {
		t.Errorf("a case not exempt: %q", got)
	}
}
