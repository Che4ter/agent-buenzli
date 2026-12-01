# core/rules

Rules that name no language, one file per topic, each with `paths:` frontmatter. Ids use the prefixes registered for stack `core` in `core/id-prefixes.txt` and follow the grammar in `core/templates/rule-file-template.md`; changes are recorded in `core/CHANGELOG.md`.

- A neutral rule that a stack rule already states keeps the stack's id; the core file points to it (tables below) instead of minting a new one.
- A neutral rule that **widens** a stack rule gets a core id; the stack rule then keeps only its API form and points to the core id (FP-11 → WRITE-01, WRITE-02, WRITE-06; the pointer is the Elixir stack's change).
- A stack without a rule listed in the tables below adds one to its own rules; the core files do not cover it.

Output names carry the `core-` prefix, so a copy never collides with a stack's files.

| File | Topic | Prefix |
|---|---|---|
| `core-writes.md` | writes whose outcome is unknown, concurrent deletes, error messages | `WRITE` |
| `core-time.md` | domain time versus real-world time | `TIME` |
| `core-time-tests.md` | domain time in tests | `TIME` |
| `core-input.md` | lenient decoders, identifier validators, length units, prefilters | `INPUT` |

## Globs per stack

The frontmatter ships the Elixir form with the placeholder `my_app`. When copying, set each file's `paths:` from this table; never edit the rule text. The files count against the stack's per-edit rule budget: the rules that load on every source file of a stack stay within about 40 lines with the digest. So they are scoped to the write layer, the domain code and the tests, not to every source file.

| Stack | `core-writes.md` | `core-time.md` | `core-time-tests.md` | `core-input.md` |
|---|---|---|---|---|
| Elixir | `lib/my_app/**`, `lib/my_app_web/live/**`, `lib/my_app_web/controllers/**` | `lib/my_app/**` | `test/**` | `lib/my_app/**`, `lib/my_app_web/live/**`, `lib/my_app_web/components/**`, `test/**` |
| Go | `internal/**/*.go`, `cmd/**/*.go` (test files included; Go globs cannot exclude them) | `internal/**/*.go` | `**/*_test.go` | `internal/**/*.go` (test files included) |
| Rust | `src/**` | `src/**` | `tests/**`, `src/**/tests.rs` | `src/**`, `tests/**` |
| Android | `**/src/main/**/data/**`, `**/src/commonMain/**/data/**`, `**/src/main/**/domain/**`, `**/src/commonMain/**/domain/**` | `**/src/main/**/domain/**`, `**/src/commonMain/**/domain/**`, `**/src/main/**/data/**`, `**/src/commonMain/**/data/**` | `**/src/test/**`, `**/src/androidTest/**`, `**/src/*Test/**` | `**/src/main/**/data/**`, `**/src/commonMain/**/data/**`, `**/src/main/**/domain/**`, `**/src/commonMain/**/domain/**`, `**/src/main/**/ui/**/*.kt`, `**/src/test/**`, `**/src/commonTest/**` |

## Getting them into a project

**Non-Elixir stacks:** `core/scripts/fetch-rules` writes the `core-*.md` files with the globs of the table above (`core = true`, the default; `core/process/rule-delivery.md` section 5). **Elixir:** the rules sync (`mix guardrails.rules_sync`) does not see these files, because the Elixir dependency is a sparse checkout of `stacks/elixir`. `fetch-rules` delivers them in core-only mode: `.claude/buenzli.toml` with `repo`, `ref` (the pin of the dependency), `stacks = []`, `core_stack = "elixir"` and `otp_app = "<otp_app>"` (replaces `my_app` in the Elixir row), then `fetch-rules` (recipe below) and `--check` in CI; it keeps the entries of the mix task in `glob-table.json` (section 5). Fallback by hand, from the same pinned SHA:

```sh
src=<scratch>/agent-buenzli          # the playbook clone at the pinned SHA
app=<app>                            # Elixir: lib/<app>/**, lib/<app>_web/**
for f in "$src"/core/rules/core-*.md; do
  name=${f##*/}
  cp "$f" ".claude/rules/$name"
  sed -i.bak "2,/^---\$/s/my_app/$app/g" ".claude/rules/$name" && rm ".claude/rules/$name.bak"   # frontmatter only
done
grep -l 'my_app' .claude/rules/core-*.md && echo "placeholder left: these files load nowhere"   # must print nothing
```

Other stacks replace the whole `paths:` block with the row of the table above. Then verify delivery: edit one file of each layer once and confirm in the transcript that the rule file loaded (`core/process/rule-delivery.md` section 3); a glob that matches nothing raises no error. A drift test compares a copy with its source **without the frontmatter**, because the globs are rewritten on copy.

### Elixir: the playbook clone and the command

`fetch-rules` needs Python >= 3.11.4 and a playbook clone at the sha the project pins. Read the sha from `mix.lock` (the `phoenix_guardrails` git entry), clone, check it out, and run the script from the clone against the project:

```sh
sha=$(grep '"phoenix_guardrails"' mix.lock | grep -oE '[0-9a-f]{40}' | head -1)
scratch=$(mktemp -d)
git clone --filter=blob:none https://github.com/Che4ter/agent-buenzli.git "$scratch/agent-buenzli"
git -C "$scratch/agent-buenzli" checkout "$sha"
BUENZLI_CHECKOUT="$scratch/agent-buenzli" "$scratch/agent-buenzli/core/scripts/fetch-rules" --root "$PWD"
```

`BUENZLI_CHECKOUT` makes the script read that clone instead of fetching (the clone must be at `ref`, with `core/rules` clean); `--root` is the project (default: the current directory). In `.claude/buenzli.toml`, `ref` is the same sha, and `repo` is the https URL above: a mix dependency written as `github: "Che4ter/agent-buenzli"` is spelled out in `repo` (`https://github.com/Che4ter/agent-buenzli.git`). Commit `.claude/buenzli.toml`, the `core-*.md` files and `.claude/rules/glob-table.json`. CI makes the same clone and runs the same command with `--check` (exit 1 is drift). Rerun it after every pin bump.

### Elixir umbrellas

The Elixir row names `lib/<otp_app>/**` of one app. An umbrella sets the globs per file, for **every** `core-*.md` (`core-writes.md`, `core-time.md`, `core-time-tests.md`, `core-input.md`), with a `paths` override; a file left out keeps globs that match nothing in an umbrella and loads nowhere (use `skip = true` to drop one). The script warns on stderr, naming each such file, when `mix.exs` has `apps_path`:

```toml
[overrides."core-writes.md"]
paths = ["apps/shop/lib/shop/**", "apps/shop_web/lib/shop_web/live/**", "apps/shop_web/lib/shop_web/controllers/**"]
[overrides."core-time.md"]
paths = ["apps/shop/lib/shop/**"]
[overrides."core-time-tests.md"]
paths = ["apps/*/test/**"]
[overrides."core-input.md"]
paths = ["apps/shop/lib/shop/**", "apps/shop_web/lib/shop_web/live/**", "apps/shop_web/lib/shop_web/components/**", "apps/*/test/**"]
```

## Forms in the stacks

Rules the core files rely on or point to, by stack. "—" means the stack has none yet.

| Neutral rule | Elixir | Other stacks |
|---|---|---|
| A failing domain function returns a tagged error and its contract lists every reason | FP-01 | Android: KT-12 |
| A write branch on errors has no catch-all fallback (writes only) | FP-03 | Android: KT-07, KT-09 (partial: no catch-all catch, no empty catch) |
| An event handler reads what the client names or another user can change with the non-raising function and handles every branch | FP-08 | — |
| A call to another process or service on a user path turns every exit (dead, slow, shutting down) into a tagged error, never a silent success; a boot-critical server may let the exit crash the caller | OTP-06, OTP-22 | — |
| A refusal that retrying cannot fix does not say "try again" | FP-09 | — |
| A create carries a client request id where a duplicate harms: the Elixir form for creates; WRITE-01, WRITE-02 and WRITE-06 widen it to every write with an unknown outcome | FP-11 | — |
| Domain time is a value tests can supply | ELX-03 | Android: KT-15 |
| No-system-clock lint with a reasoned marker (TIME-01) | NoSystemClock, `# clock-ok: <reason>` (all of `test/` today, not yet scoped by freeze as TIME-03 needs) | — |
| Bound every input before work (body, frame and upload size, list sizes, id parsing, search length); the INPUT rules assume it | SEC-10 | — |
| WRITE-04, WRITE-07 (not-found on a concurrently deleted parent) and WRITE-05 (one reason-to-message place) | — | Android: ANDUI-06 (WRITE-05 form) |
