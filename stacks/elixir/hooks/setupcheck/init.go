package setupcheck

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
)

var appName = regexp.MustCompile(`\bapp:` + mixscan.PySpace + `*:([a-z][a-z0-9_]*)`)

// demoApp stands for the app's name in initBody, as in checks/buenzli.toml.example.
const demoApp = "demo_app"

// initBody is the [elixir] table --init writes: the entries of every rule file of
// checks/buenzli.toml.example, the one source of the globs (TestInitBodyEqualsExampleGlobs).
const initBody = `[elixir]

# Modules are opt-in and none is listed here: accessibility.md, gen-auth-exceptions.md, i18n.md,
# oban.md, pubsub-payload.md, pubsub-ping-reread.md (exactly one of the two pubsub modules). Copy
# their entries from deps/buenzli_elixir/stacks/elixir/checks/buenzli.toml.example.

[[elixir.files]]
name    = "assets-js.md"
sources = ["stacks/elixir/rules/assets-js.md"]
paths   = [
  "assets/js/**",
  "assets/css/**",
]

[[elixir.files]]
name    = "choosing-the-tool.md"
sources = ["stacks/elixir/rules/choosing-the-tool.md"]
paths   = [
  "docs/**/specs/**",
  "docs/**/plans/**",
  "lib/demo_app/application.ex",
  "lib/**/*supervisor*.ex",
]

[[elixir.files]]
name    = "digest.md"
sources = ["stacks/elixir/rules/digest.md"]
paths   = []

[[elixir.files]]
name    = "ecto.md"
sources = ["stacks/elixir/rules/ecto.md"]
paths   = [
  "lib/demo_app/**",
  "priv/repo/seeds.exs",
  "priv/repo/seeds/**",
  "test/support/fixtures/**",
]

[[elixir.files]]
name    = "elixir.md"
sources = ["stacks/elixir/rules/elixir.md"]
paths   = [
  "lib/**",
  "test/**",
  "config/**",
  "priv/repo/**",
  "mix.exs",
]

[[elixir.files]]
name    = "failure-paths.md"
sources = ["stacks/elixir/rules/failure-paths.md"]
paths   = [
  "lib/**",
]

[[elixir.files]]
name    = "liveview.md"
sources = ["stacks/elixir/rules/liveview.md"]
paths   = [
  "lib/demo_app_web/**",
]

[[elixir.files]]
name    = "migrations.md"
sources = ["stacks/elixir/rules/migrations.md"]
paths   = [
  "priv/repo/migrations/**",
]

[[elixir.files]]
name    = "otp.md"
sources = ["stacks/elixir/rules/otp.md"]
paths   = [
  "lib/demo_app/**",
  "lib/mix/tasks/**",
  "lib/demo_app_web/channels/**",
  "lib/demo_app_web/{presence,telemetry,endpoint}.ex",
]

[[elixir.files]]
name    = "pubsub.md"
sources = ["stacks/elixir/rules/pubsub.md"]
paths   = [
  "lib/**",
]

[[elixir.files]]
name    = "review.md"
sources = ["stacks/elixir/rules/review.md"]
paths   = [
  "docs/**/specs/*.md",
  "docs/**/plans/*.md",
]

[[elixir.files]]
name    = "security-config.md"
sources = ["stacks/elixir/rules/security-config.md"]
paths   = [
  "config/**",
  "rel/**",
  "mix.exs",
  "lib/demo_app_web/endpoint.ex",
  "lib/demo_app_web/router.ex",
]

[[elixir.files]]
name    = "security-web.md"
sources = ["stacks/elixir/rules/security-web.md"]
paths   = [
  "lib/demo_app_web/**",
]

[[elixir.files]]
name    = "security.md"
sources = ["stacks/elixir/rules/security.md"]
paths   = [
  "lib/demo_app/**",
]

[[elixir.files]]
name    = "testing.md"
sources = ["stacks/elixir/rules/testing.md"]
paths   = [
  "test/**",
  "config/test.exs",
]

[[elixir.files]]
name    = "unsafe-apis.md"
sources = ["stacks/elixir/rules/unsafe-apis.md"]
paths   = [
  "lib/**",
  "priv/repo/**",
  "test/support/**",
]

[[elixir.files]]
name    = "writing-better-phoenix-code.md"
sources = ["stacks/elixir/rules/writing-better-phoenix-code.md"]
paths   = [
  "lib/demo_app_web/live/**",
]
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
			part := fetchrules.InitPart{Stack: "elixir", Top: []string{fmt.Sprintf("otp_app = %q", m[1])}, Body: strings.ReplaceAll(initBody, demoApp, m[1])}
			if part.Pin, err = PinnedVersion(root); err != nil {
				part.Notes = []string{fmt.Sprintf("elixir: cannot read the pinned version (%v); what only newer versions accept is not written", err)}
			}
			return part, true, nil
		}
	}
	return fetchrules.InitPart{}, false, fmt.Errorf("no app: :<name> found in %s: set otp_app by hand, see the adopt skill (agent-buenzli:adopt), step 4", filepath.Join(root, "mix.exs"))
}
