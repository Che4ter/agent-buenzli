package projconfig

import (
	"errors"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
)

// FuzzParse: Parse and the validators never panic. A text either parses or is one
// refusal (an *Error, or a read failure for bytes that are not UTF-8); a parsed text is accepted
// with a config or refused with one *Error by Validate, Spec and Choices alike, never with the
// "decode after the checks accepted it" error, which would mean a check let a type through.
func FuzzParse(f *testing.F) {
	const override = "[overrides.\"liveview.md\"]\nupstream = [\"phoenix:liveview\"]\n"
	for _, seed := range []string{
		"", androidCfg, elixirCfg, elixirCfg + override, elixirCfg + override + "house = \"x.md\"\n",
		androidCfg + "[docs]\nchoice = \"own\"\nformat = 1\n[spec]\nspecs = [\"s/*.md\"]\n",
		androidCfg + "[modules]\nandroid = [\"Bad\"]\n", androidCfg + "[overrides.\"a.md\"]\npaths = [\"x\"]\nskip = true\n",
		androidCfg + "[spec]\nformat = \"x\"\n", androidCfg + "[docs]\nformat = 1.5\n",
		elixirCfg + "[elixir]\nhouse_dir = \"../x\"\n", elixirCfg + override + "add_paths = [\":oban_workers\"]\n",
		"stacks = 3\n", "stacks = [\"A\"]\n", "repo = 1\n", "[spec\n", "\ufeffstacks = []\n", "\xff",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		pc, err := Parse(data)
		if err != nil {
			var refusal *Error
			if pc != nil || (!errors.As(err, &refusal) && errkind.Of(err) != errkind.Decode) {
				t.Fatalf("Parse(%q) = %v, %v: want nil and one refusal", data, pc, err)
			}
			return
		}
		cfg, err := pc.Validate()
		if (cfg == nil) == (err == nil) {
			t.Errorf("Parse(%q).Validate() = %v, %v: want a config or a refusal", data, cfg, err)
		}
		_, specErr := pc.Spec()
		_, choicesErr := pc.Choices()
		for name, err := range map[string]error{"Validate": err, "Spec": specErr, "Choices": choicesErr} {
			var refusal *Error
			if err != nil && !errors.As(err, &refusal) {
				t.Errorf("Parse(%q).%s() = %v, want an *Error refusal", data, name, err)
			}
		}
	})
}
