package projconfig

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestWritten: the values as they stand in the file, also in one that fetch-rules refuses.
func TestWritten(t *testing.T) {
	for name, c := range map[string]struct {
		text     string
		want     Written
		noStacks bool
	}{
		"empty file": {"", Written{}, false},
		"valid": {"repo = \"r\"\nref = \"v1\"\nstacks = [\"go\"]\n",
			Written{Repo: "r", HasRepo: true, Ref: "v1", HasRef: true, Stacks: []string{"go"}, HasStacks: true}, false},
		"no stacks":            {"stacks = []\n", Written{HasStacks: true}, true},
		"stacks is no list":    {"stacks = \"go\"\n", Written{HasStacks: true, StacksRefused: true}, false},
		"a stack is no string": {"stacks = [\"go\", 1]\n", Written{Stacks: []string{"go"}, HasStacks: true, StacksRefused: true}, false},
		"only refused stacks":  {"stacks = [1]\n", Written{HasStacks: true, StacksRefused: true}, false},
		"wrong types": {"repo = 1\nref = []\ncore = \"no\"\notp_app = 3\nelixir = 4\n",
			Written{HasRepo: true, HasRef: true, HasOTPApp: true, HasElixir: true}, false},
		"unknown key": {"zz = 1\nstacks = [\"go\"]\n", Written{Stacks: []string{"go"}, HasStacks: true}, false},
		"elixir": {"core = false\n[[elixir.files]]\nname = \"a.md\"\n[[elixir.files]]\nsources = []\n",
			Written{CoreOff: true, HasElixir: true, ElixirFiles: []string{"a.md", ""}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			pc, err := Parse([]byte(c.text))
			if err != nil {
				t.Fatal(err)
			}
			got := pc.Written()
			if diff := cmp.Diff(c.want, got); diff != "" {
				t.Errorf("Parse(%q).Written() mismatch (-want +got):\n%s", c.text, diff)
			}
			if got.NoStacks() != c.noStacks {
				t.Errorf("Parse(%q).Written().NoStacks() = %v, want %v", c.text, got.NoStacks(), c.noStacks)
			}
		})
	}
	t.Run("no file", func(t *testing.T) {
		var absent *Parsed
		if diff := cmp.Diff(Written{}, absent.Written()); diff != "" {
			t.Errorf("Written() of an absent file (-want +got):\n%s", diff)
		}
	})
}
