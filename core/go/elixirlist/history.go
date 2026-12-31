package elixirlist

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// playbookGlobs are the globs of each Elixir rule file and module, by its path below stacks/elixir/:
// those of the list of 0.14.0, the last one, and then each earlier list since 0.4.0. They are fixed:
// the list ended with 0.14.0.
func playbookGlobs() map[string][][]string {
	return map[string][][]string{
		"modules/accessibility.md": {{"lib/my_app_web/**", "assets/css/**", "assets/js/**"}},
		"modules/gen-auth-exceptions.md": {{"lib/my_app_web/user_auth.ex", "lib/my_app_web/live/user_live/**", "lib/my_app_web/controllers/user_*",
			"lib/my_app_web/controllers/user_*/**", "lib/my_app/accounts/**", "lib/my_app/accounts.ex"}},
		"modules/i18n.md":                      {{"lib/my_app_web/**", "lib/my_app/**", "priv/gettext/**"}},
		"modules/oban.md":                      {{"lib/**/workers/**", "config/config.exs", "test/**/workers/**", "config/test.exs"}},
		"modules/pubsub-payload.md":            {{"lib/**"}},
		"modules/pubsub-ping-reread.md":        {{"lib/**"}},
		"rules/assets-js.md":                   {{"assets/js/**", "assets/css/**"}, {"assets/js/**"}},
		"rules/choosing-the-tool.md":           {{"docs/**/specs/**", "docs/**/plans/**", "lib/my_app/application.ex", "lib/**/*supervisor*.ex"}},
		"rules/digest.md":                      {{}},
		"rules/ecto.md":                        {{"lib/my_app/**", "priv/repo/seeds.exs", "priv/repo/seeds/**", "test/support/fixtures/**"}},
		"rules/elixir.md":                      {{"lib/**", "test/**", "config/**", "priv/repo/**", "mix.exs"}},
		"rules/failure-paths.md":               {{"lib/**"}},
		"rules/liveview.md":                    {{"lib/my_app_web/**"}},
		"rules/migrations.md":                  {{"priv/repo/migrations/**"}},
		"rules/otp.md":                         {{"lib/my_app/**", "lib/mix/tasks/**", "lib/my_app_web/channels/**", "lib/my_app_web/{presence,telemetry,endpoint}.ex"}},
		"rules/pubsub.md":                      {{"lib/**"}},
		"rules/review.md":                      {{"docs/**/specs/*.md", "docs/**/plans/*.md"}},
		"rules/security-config.md":             {{"config/**", "rel/**", "mix.exs", "lib/my_app_web/endpoint.ex", "lib/my_app_web/router.ex"}},
		"rules/security-web.md":                {{"lib/my_app_web/**"}},
		"rules/security.md":                    {{"lib/my_app/**"}},
		"rules/testing.md":                     {{"test/**", "config/test.exs"}},
		"rules/unsafe-apis.md":                 {{"lib/**", "priv/repo/**", "test/support/**"}},
		"rules/writing-better-phoenix-code.md": {{"lib/my_app_web/live/**"}},
	}
}

// exampleApp is the app of the example config.
const exampleApp = "demo_app"

// oldAdvice are the comments about the list in the example configs and in what --init wrote, up to
// 0.14.0; in the new form they would mislead.
const oldAdvice = "# The `buenzli.toml` of an Elixir project for `mix buenzli.rules_sync`, with every rule file and\n" +
	"# module of the playbook. Copy it to the project root as `buenzli.toml` and edit it:\n" +
	"# module of the playbook. Copy it to the project root as `buenzli.toml` and edit it, or let\n" +
	"# `buenzli fetch-rules --init` write the rule entries and add the modules you take from here.\n" +
	"# - `otp_app` replaces `demo_app` in the core rules' globs; use the app's name.\n" +
	"# - In the `paths` globs replace `demo_app` with the app's directory name\n" +
	"#   (`lib/demo_app/**`, `lib/demo_app_web/**`); in an umbrella use `apps/<app>/lib/**`.\n" +
	"# - The playbook is the `:buenzli_elixir` git dependency; mix.lock pins its sha, so there is no\n" +
	"#   `repo` or `ref` key and no `playbook:` key.\n" +
	"# The package test `test/mix/buenzli_toml_example_test.exs` keeps this file in step with the files\n" +
	"# under `stacks/elixir/rules/` and `stacks/elixir/modules/` and their frontmatter globs, and runs\n" +
	"# it through `fetch-rules --elixir-config`.\n" +
	"# Rule files come first and are the default set. The modules after them are opt-in: delete the\n" +
	"# entries of the modules the project does not use. To add the upstream text of another package\n" +
	"# (for example Phoenix' own `usage-rules/liveview.md`), put `\"phoenix:liveview\"` before the\n" +
	"# playbook source in that file's `sources`. The `oban.md` module also applies to worker files\n" +
	"# elsewhere: add `\":oban_workers\"` to its `paths` (every `lib/**/*.ex` with `use Oban.Worker`).\n" +
	"# elsewhere: add `\":oban_workers\"` to its `paths` (every `lib/**/*.ex` and `apps/*/lib/**/*.ex` with `use Oban.Worker` or `use Oban.Pro.Worker`).\n" +
	"# --- rules ---\n" +
	"# --- modules (opt-in) ---\n" +
	"# Modules are opt-in and none is listed here: accessibility.md, gen-auth-exceptions.md, i18n.md,\n" +
	"# oban.md, pubsub-payload.md, pubsub-ping-reread.md (exactly one of the two pubsub modules). Copy\n" +
	"# their entries from deps/buenzli_elixir/stacks/elixir/checks/buenzli.toml.example.\n"

func isOldAdvice(comment string) bool { return strings.Contains("\n"+oldAdvice, "\n"+comment+"\n") }

// releases maps the commit of each public release that had the list to its version.
func releases() map[string]string {
	return map[string]string{
		"3d92a6414b85ca58a64c3d0cf1ceb2c9c6257984": "0.5.0",
		"7e7d8b02b61cb6cba1744d5c241bef58675ee98c": "0.6.0",
		"b5411cb353738d4cf9888ef141ed7bdebe1b0668": "0.6.1",
		"947d293df9a81189146899ffb4b72b7177ea9902": "0.7.0",
		"f455fa1990c4514ee9998f4ed75608c634829a8c": "0.8.0",
		"b4ba5061c014702b89ad1c8d9ac4e372fcfb62e1": "0.9.0",
		"426eceb118d36726a876a849d4dee7947deaf172": "0.10.0",
		"cea1dea7806432e3ae69484e221351fb2f4f10ef": "0.11.0",
		"7b462ef34bc901491db8bc0a77f950dae5e593f7": "0.12.0",
		"c83bd9efebfbb01771f54fd1657e1a0a1002a6e1": "0.13.0",
		"85f0ce4e174db803b7ec299d98af19d64c3a1e17": "0.14.0",
	}
}

// hadFile reports whether the release version had the rule file: all but one are older than the
// oldest of releases.
func hadFile(version, file string) bool {
	if _, listed := playbookGlobs()[file]; !listed || version == "" {
		return false
	}
	return file != "rules/review.md" || versions.AtLeastMinor("v"+version, 0, 7)
}

// headBytes is far more than the header of a generated file with its sources takes.
const headBytes = 16 << 10

// writtenBy returns the version that wrote the files of the list below folder, as their headers
// name the commit of the package; "" where that is unknown, or not one version.
func writtenBy(folder, pkg string, files []File) string {
	origin := regexp.MustCompile(`(?m)^  ` + regexp.QuoteMeta(pkg) + ` ([0-9a-f]{40}) stacks/`)
	commit := ""
	for _, f := range files {
		head, err := fileio.Head(filepath.Join(folder, f.Name), headBytes)
		if err != nil {
			continue // not written so far, or not readable: the others tell
		}
		for _, m := range origin.FindAllStringSubmatch(string(head), -1) {
			if commit != "" && commit != m[1] {
				return ""
			}
			commit = m[1]
		}
	}
	return releases()[commit]
}
