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
| `core-spec.md` | specs and plans for changes across screens or roles | `SPEC` |
| `core-fs.md` | replacing a file atomically without overwriting a newcomer | `FS` |
| `core-supply.md` | pins, minimum age and the security-fix exception for tools and dependencies | `SUPPLY` |
| `core-structure.md` | package boundaries, dependency direction and code that earns its place, while code is written | `STRUCT` |

## Globs per stack

The frontmatter ships the Elixir form with the placeholder `my_app`. When copying, set each file's `paths:` from this table; never edit the rule text. The files count against the stack's per-edit rule budget: the rules that load on every source file of a stack stay within about 40 lines with the digest. So they are scoped to the write layer, the domain code and the tests, not to every source file.

| Stack | `core-writes.md` | `core-time.md` | `core-time-tests.md` | `core-input.md` | `core-spec.md` | `core-fs.md` | `core-supply.md` | `core-structure.md` |
|---|---|---|---|---|---|---|---|---|
| None | — | — | — | — | `docs/**/specs/*.md`, `docs/**/plans/*.md` | — | `.github/workflows/**`, `requirements*.txt`, `pyproject.toml`, `uv.lock`, `Cargo.toml`, `Cargo.lock`, `go.mod`, `go.sum`, `mix.exs`, `mix.lock`, `package.json`, `package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`, `**/build.gradle*`, `libs.versions.toml` | — |
| Elixir | `lib/my_app/**`, `lib/my_app_web/live/**`, `lib/my_app_web/controllers/**` | `lib/my_app/**` | `test/**` | `lib/my_app/**`, `lib/my_app_web/live/**`, `lib/my_app_web/components/**`, `test/**` | `docs/**/specs/*.md`, `docs/**/plans/*.md` | `lib/my_app/**`, `lib/my_app_web/live/**`, `lib/my_app_web/controllers/**` | `.github/workflows/**`, `requirements*.txt`, `pyproject.toml`, `uv.lock`, `Cargo.toml`, `Cargo.lock`, `go.mod`, `go.sum`, `mix.exs`, `mix.lock`, `package.json`, `package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`, `**/build.gradle*`, `libs.versions.toml` | `lib/**`, `apps/*/lib/**` |
| Go | `**/internal/**/*.go`, `**/cmd/**/*.go` (test files included; Go globs cannot exclude them) | `**/internal/**/*.go` | `**/*_test.go` | `**/internal/**/*.go` (test files included) | `docs/**/specs/*.md`, `docs/**/plans/*.md` | `**/internal/**/*.go`, `**/cmd/**/*.go` (test files included; Go globs cannot exclude them) | `.github/workflows/**`, `requirements*.txt`, `pyproject.toml`, `uv.lock`, `Cargo.toml`, `Cargo.lock`, `go.mod`, `go.sum`, `mix.exs`, `mix.lock`, `package.json`, `package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`, `**/build.gradle*`, `libs.versions.toml` | `/*.go`, `**/internal/**/*.go`, `**/cmd/**/*.go`, `**/pkg/**/*.go` |
| Rust | `src/**` | `src/**` | `tests/**`, `src/**/tests.rs` | `src/**`, `tests/**` | `docs/**/specs/*.md`, `docs/**/plans/*.md` | `src/**` | `.github/workflows/**`, `requirements*.txt`, `pyproject.toml`, `uv.lock`, `Cargo.toml`, `Cargo.lock`, `go.mod`, `go.sum`, `mix.exs`, `mix.lock`, `package.json`, `package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`, `**/build.gradle*`, `libs.versions.toml` | `src/**` |
| Android | `**/src/main/**/data/**`, `**/src/commonMain/**/data/**`, `**/src/main/**/domain/**`, `**/src/commonMain/**/domain/**` | `**/src/main/**/domain/**`, `**/src/commonMain/**/domain/**`, `**/src/main/**/data/**`, `**/src/commonMain/**/data/**` | `**/src/test/**`, `**/src/androidTest/**`, `**/src/*Test/**` | `**/src/main/**/data/**`, `**/src/commonMain/**/data/**`, `**/src/main/**/domain/**`, `**/src/commonMain/**/domain/**`, `**/src/main/**/ui/**/*.kt`, `**/src/test/**`, `**/src/commonTest/**` | `docs/**/specs/*.md`, `docs/**/plans/*.md` | `**/src/main/**/data/**`, `**/src/commonMain/**/data/**`, `**/src/main/**/domain/**`, `**/src/commonMain/**/domain/**` | `.github/workflows/**`, `requirements*.txt`, `pyproject.toml`, `uv.lock`, `Cargo.toml`, `Cargo.lock`, `go.mod`, `go.sum`, `mix.exs`, `mix.lock`, `package.json`, `package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`, `**/build.gradle*`, `libs.versions.toml` | `**/src/main/**/data/**`, `**/src/commonMain/**/data/**`, `**/src/main/**/domain/**`, `**/src/commonMain/**/domain/**`, `**/src/main/**/ui/**/*.kt`, `**/src/test/**`, `**/src/commonTest/**` |

Go: the leading `**/` matches `internal/` and `cmd/` at any depth, so a module nested in a repository (`svc/internal/...`) loads the files too. Package folders elsewhere (`auth/`, `store/`) are added once with `[code] go = [...]` in `buenzli.toml`, which `buenzli fetch-rules --init --stack go` writes ([stacks/go/README.md](../../stacks/go/README.md), "Package folders"). `core-structure.md` loads on the Go stack's code globs, `/*.go` included, so a flat module gets it without an override; it is not loaded on every `.go` file, so it stays outside the 40-line budget. A flat module (every `.go` file at the root) loads `core-writes.md`, `core-time.md`, `core-input.md` and `core-fs.md` only through an override such as `[overrides."core-writes.md"] paths = ["/*.go"]` ([stacks/go/README.md](../../stacks/go/README.md), "Flat modules and the core rules").

## Getting them into a project

**Non-Elixir stacks:** `buenzli fetch-rules` writes the `core-*.md` files with the globs of the table above (`core = true`, the default; `core/process/rule-delivery.md` section 5). **Elixir:** `mix buenzli.rules_sync` writes them with the other Elixir rule files (Elixir mode: it runs `fetch-rules` against the dependency checkout at the `mix.lock` sha; the `buenzli.toml` `otp_app` key replaces `my_app`; the package downloads and checks the `buenzli` binary, or `BUENZLI_BIN` names one). Fallback by hand, from the same pinned SHA:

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

### Elixir umbrellas

`core-spec.md` loads on `docs/**`, `core-supply.md` on workflow, manifest and lock files and `core-structure.md` on `lib/**` and `apps/*/lib/**`: they name no app, so the umbrella warning skips them and they need no override. The Elixir row names `lib/<otp_app>/**` of one app. An umbrella sets the globs per file, for **every** other `core-*.md` (`core-writes.md`, `core-time.md`, `core-time-tests.md`, `core-input.md`, `core-fs.md`), with a `paths` override; a file left out keeps globs that match nothing in an umbrella and loads nowhere (use `skip = true` to drop one). The script warns on stderr, naming each such file, when `mix.exs` has `apps_path:` as code (not in a comment, string, heredoc or sigil):

```toml
[overrides."core-writes.md"]
paths = ["apps/shop/lib/shop/**", "apps/shop_web/lib/shop_web/live/**", "apps/shop_web/lib/shop_web/controllers/**"]
[overrides."core-fs.md"]
paths = ["apps/shop/lib/shop/**", "apps/shop_web/lib/shop_web/live/**", "apps/shop_web/lib/shop_web/controllers/**"]
[overrides."core-time.md"]
paths = ["apps/shop/lib/shop/**"]
[overrides."core-time-tests.md"]
paths = ["apps/*/test/**"]
[overrides."core-input.md"]
paths = ["apps/shop/lib/shop/**", "apps/shop_web/lib/shop_web/live/**", "apps/shop_web/lib/shop_web/components/**", "apps/*/test/**"]
```

## Sources of `core-structure.md`

STRUCT-01 and STRUCT-02 rest on each stack's official style guidance, cited per stack in the stack's README (Go: [stacks/go/README.md](../../stacks/go/README.md), "Sources per rule"); STRUCT-03 to STRUCT-06 are `(policy)`. Read 2026-12-17.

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
