package setupcheck

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
)

var appName = regexp.MustCompile(`\bapp:` + mixscan.PySpace + `*:([a-z][a-z0-9_]*)`)

// initBody is the minimal [elixir] form of the README, Adopt step 5 (TestInitBodyEqualsReadme).
const initBody = `[elixir]

[[elixir.files]]
name    = "digest.md"
sources = ["stacks/elixir/rules/digest.md"]

[[elixir.files]]
name    = "elixir.md"
sources = ["stacks/elixir/rules/elixir.md"]
paths   = ["lib/**", "test/**", "config/**"]

[[elixir.files]]
name    = "review.md"
sources = ["stacks/elixir/rules/review.md"]
paths   = ["docs/**/specs/*.md", "docs/**/plans/*.md"]
`

// InitPart is the Elixir contributor of `buenzli fetch-rules --init`: present when root is a Mix
// root; otp_app comes from the first live `app:` of its mix.exs. An umbrella or a mix.exs with no
// `app:` is an error, the adopt skill sets otp_app by hand there.
func InitPart(ctx context.Context, root string, _ []string) (fetchrules.InitPart, bool, error) {
	mixRoot, err := MixRoot(ctx, root, root)
	if err != nil {
		return fetchrules.InitPart{}, false, err
	}
	if mixRoot == "" || mixRoot != root {
		return fetchrules.InitPart{}, false, nil
	}
	data, err := mixscan.ReadCapped(filepath.Join(root, "mix.exs"))
	if err != nil {
		return fetchrules.InitPart{}, false, fmt.Errorf("cannot read mix.exs: %w", err)
	}
	lines := mixscan.Decode(data)
	for _, line := range lines {
		if line.IsUmbrella() {
			return fetchrules.InitPart{}, false, fmt.Errorf("%s is an umbrella (apps_path:): set otp_app by hand, see the adopt skill (agent-buenzli:adopt), step 4", filepath.Join(root, "mix.exs"))
		}
	}
	for _, line := range lines {
		if m := appName.FindStringSubmatch(line.Code); m != nil {
			return fetchrules.InitPart{Stack: "elixir", Top: []string{fmt.Sprintf("otp_app = %q", m[1])}, Body: initBody}, true, nil
		}
	}
	return fetchrules.InitPart{}, false, fmt.Errorf("no app: :<name> found in %s: set otp_app by hand, see the adopt skill (agent-buenzli:adopt), step 4", filepath.Join(root, "mix.exs"))
}
