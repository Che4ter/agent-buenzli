# stacks/elixir/rules

Project-neutral rule texts, one file per layer, each with `paths:` frontmatter (only `digest.md` has none and is always loaded). House rules live in the project (overlays that append to the copied file, with their own ids); never edit the copy.

**Getting them into a project.** Run `mix buenzli.rules_sync`, which writes `.claude/rules/*.md` (a versioned generated header, the `paths:` from your config, no `my_app` rewrite) and `glob-table.json` from the `:buenzli_elixir` dependency; the contract and the options are in `core/process/rule-delivery.md`, section 5. The config is `buenzli.toml` at the project root; the complete config with every rule file and module is [checks/buenzli.toml.example](../checks/buenzli.toml.example), and a minimal block is in [README.md](../README.md), step 5 of "Adopt". The task also writes the core rules (`core/rules/core-*.md`) from the same checkout (Elixir mode, the package downloads and checks the `buenzli` binary, or `BUENZLI_BIN` names one); a hand copy of them is in [core/rules/README.md](../../../core/rules/README.md).

Project overlays (house rules with their own ids) go in `rules/house/<file>` and are appended; `mix buenzli.rules_sync --check` belongs in CI. Never edit a generated file.

**Fallback without the task: copy by hand** from the pinned SHA:

1. Copy every `stacks/elixir/rules/*.md` **except `README.md`** (this guide: it has no `paths:`, so a copy would load in every session) and the chosen `stacks/elixir/modules/*.md` (see `../modules/README.md`; never its `README.md`) into the project's `.claude/rules/`. Elixir output names stay unprefixed (`liveview.md`, `oban.md`); new stacks prefix theirs (`android-testing.md`), see the root `CLAUDE.md` contracts.
2. In each copied file's frontmatter only, replace `my_app` with the app name; never edit rule text. The frontmatter is the block from line 1 (`---`) to the next `---` and holds nothing but `paths:` globs and comments; `digest.md` has none and is left as it is.

Both steps, touching only the files copied (house overlays in `.claude/rules/` stay as they are; works with GNU and BSD `sed`):

```sh
src=<scratch>/agent-buenzli/stacks/elixir   # the playbook clone at the pinned SHA
app=<app>                                   # lib/<app>/**, lib/<app>_web/**
mkdir -p .claude/rules
for f in "$src"/rules/*.md "$src"/modules/<module>.md; do   # one modules/ path per chosen module
  name=${f##*/}
  [ "$name" = README.md ] && continue                       # the guides, not rules
  cp "$f" ".claude/rules/$name"
  if [ "$(head -n 1 ".claude/rules/$name")" = "---" ]; then  # frontmatter only
    sed -i.bak "2,/^---\$/s/my_app/$app/g" ".claude/rules/$name" && rm ".claude/rules/$name.bak"
  fi
done
```

3. Record the SHA in the project's docs; on a pin bump, copy again and diff. A copy has no generated header and no `glob-table.json`; the sync task writes both.

**Umbrella projects** are not covered by the globs (`lib/**` never matches `apps/<app>/lib/**`): rewrite every `paths:` glob per app when copying (`apps/<app>/lib/**`, ...), or treat umbrellas as unsupported.

| File | Loads on (`paths:`) |
|---|---|
| `digest.md` | always loaded, no `paths:` |
| `elixir.md` | `lib/**`, `test/**`, `config/**`, `priv/repo/**`, `mix.exs` |
| `ecto.md` | `lib/my_app/**`, `priv/repo/seeds.exs`, `priv/repo/seeds/**`, `test/support/fixtures/**` |
| `migrations.md` | `priv/repo/migrations/**` |
| `failure-paths.md` | `lib/**` |
| `otp.md` | `lib/my_app/**`, `lib/mix/tasks/**`, `lib/my_app_web/channels/**`, `lib/my_app_web/{presence,telemetry,endpoint}.ex` |
| `pubsub.md` | `lib/**` (payload style: one module from `modules/`) |
| `unsafe-apis.md` | `lib/**`, `priv/repo/**`, `test/support/**` |
| `security.md` | `lib/my_app/**` |
| `security-web.md` | `lib/my_app_web/**` |
| `security-config.md` | `config/**`, `rel/**`, `mix.exs`, `lib/my_app_web/endpoint.ex`, `lib/my_app_web/router.ex` |
| `liveview.md` | `lib/my_app_web/**` (includes the form rules) |
| `testing.md` | `test/**`, `config/test.exs` (Oban worker tests: module `oban.md`) |
| `assets-js.md` | `assets/js/**`, `assets/css/**` (colocated hooks: LV-29 points here) |
| `choosing-the-tool.md` | `docs/**/specs/**`, `docs/**/plans/**`, `lib/my_app/application.ex`, `lib/**/*supervisor*.ex` (application module and supervisors, design time) |
| `review.md` | `docs/**/specs/*.md`, `docs/**/plans/*.md` (the review entry point and the LiveView self-review checklist: the digest's "For X read Y" names it; it holds no rule lines) |
| `writing-better-phoenix-code.md` | `lib/my_app_web/live/**`; a pointer without rules (the output name is a contract): its content is in the id'd rules and `review.md` |

**Load per edit:** a LiveView edit loads about 57 KB of generated rules (every file above, core files included), a context edit about 54 KB, a spec or plan about 29 KB (0.8.0; the numbers and how they are measured: [README.md](../README.md)). No rule moved off the edit load: Credo checks are chosen per project (Adopt step 2), so a check does not stand in for the rule text.

Rule ids (`ECTO-06`, `LV-20`, ...) are stable; a project overlay cites them and never reuses one. An own rule that replaces one of these says so at its end, `*(replaces ECTO-06)*`; `buenzli refresh` names it when that rule changes ([template](../../../core/templates/rule-file-template.md)). `(policy)` marks a rule that rests on a project decision rather than a doc.

Rule-line grammar (`**ID**`, `*prevents*`, the check annotation, the header comment, frontmatter): `core/templates/rule-file-template.md`.

**Checks named in the rules:** `*(check: X)*` names a check that exists in `stacks/elixir/checks/` (or a Credo built-in; for SEC-01 the library `boundary`, which the project chooses); `*(planned check: X)*` names one that does not exist yet, so the rule is review-only until it lands. A `*(review: question)*` rule has no check; the question is what the reviewer asks.

## Rule delivery: evidence and limits

The probe result and the limits of the transcript audit are stack-neutral and live in `core/process/rule-delivery.md` (section 3). One Elixir-specific consequence:

- **LiveViewTest rules arrive through `testing.md`.** `liveview.md` loads on
  `lib/my_app_web/**` only, so it never loads for a test file. The TEST-15..TEST-19 rules (the
  "LiveViewTest" section) reach test files through `testing.md`, whose `paths:` include `test/**`.
  Keep LiveViewTest rules in `testing.md`; a rule placed in `liveview.md` is not delivered when an
  agent edits a test.
