package fetchrules

import (
	"errors"
	"testing"
)

// FuzzParseConfig: ParseConfig and the validators never panic. A text either parses or is one
// refusal (an *Error, or a read failure for bytes that are not UTF-8); a parsed text is accepted
// with a config or refused with one *Error by Validate, Spec and Choices alike, never with the
// "decode after the checks accepted it" error, which would mean a check let a type through.
func FuzzParseConfig(f *testing.F) {
	const files = "[[elixir.files]]\nname = \"liveview.md\"\nsources = [\"x\"]\n"
	for _, seed := range []string{
		"", androidCfg, elixirCfg, elixirCfg + liveviewT, elixirCfg + files + files,
		androidCfg + "[docs]\nchoice = \"own\"\nformat = 1\n[spec]\nspecs = [\"s/*.md\"]\n",
		androidCfg + "[modules]\nandroid = [\"Bad\"]\n", androidCfg + "[overrides.\"a.md\"]\npaths = [\"x\"]\nskip = true\n",
		androidCfg + "[spec]\nformat = \"x\"\n", androidCfg + "[docs]\nformat = 1.5\n",
		elixirCfg + "[elixir]\nhouse_dir = \"../x\"\n", elixirCfg + files + "paths = [\":oban_workers\"]\n",
		"stacks = 3\n", "stacks = [\"A\"]\n", "repo = 1\n", "[spec\n", "\ufeffstacks = []\n", "\xff",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		pc, err := ParseConfig(data, ConfigName)
		if err != nil {
			var refusal *Error
			if pc != nil || (!errors.As(err, &refusal) && !IsReadFailure(err)) {
				t.Fatalf("ParseConfig(%q) = %v, %v: want nil and one refusal", data, pc, err)
			}
			return
		}
		cfg, err := pc.Validate()
		if (cfg == nil) == (err == nil) {
			t.Errorf("ParseConfig(%q).Validate() = %v, %v: want a config or a refusal", data, cfg, err)
		}
		_, specErr := pc.Spec()
		_, choicesErr := pc.Choices()
		for name, err := range map[string]error{"Validate": err, "Spec": specErr, "Choices": choicesErr} {
			var refusal *Error
			if err != nil && !errors.As(err, &refusal) {
				t.Errorf("ParseConfig(%q).%s() = %v, want an *Error refusal", data, name, err)
			}
		}
	})
}
