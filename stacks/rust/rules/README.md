# stacks/rust/rules

Project-neutral rule texts, one file per area, each with `paths:` frontmatter (only `digest.md` has none and is always loaded). House rules live in the project, in its own files with its own ids; never edit a copy. An own rule that replaces one of these says so at its end, `*(replaces RS-01)*`; `buenzli refresh` names it when that rule changes ([template](../../../core/templates/rule-file-template.md)).

| File | Loads on | Ids | Holds |
|---|---|---|---|
| `digest.md` | every session | cites ids | the rules that matter most |
| `code.md` | `**/*.rs` | `RS-01`–`RS-05`, `RS-67`, `RS-68` | panics, suppression, unit tests, structure |
| `api.md` | `**/src/**/*.rs` (`code: true`) | `RS-06`–`RS-08`, `RS-66` | types, visibility, doc comments |
| `errors.md` | `**/src/**/*.rs` (`code: true`) | `RSERR-01`–`RSERR-08` | results, error types, saved files |
| `security.md` | `**/src/**/*.rs` (`code: true`) | `RSSEC-01`–`RSSEC-09` | outside data, secrets, `unsafe` |
| `testing.md` | `**/tests/**/*.rs`, `**/benches/**/*.rs`, `**/src/**/tests.rs`, `**/src/**/tests/**` | `RSTEST-01`–`RSTEST-16` | tests |
| `dependencies.md` | `**/Cargo.toml`, `Cargo.lock`, `**/.cargo/**`, `**/build.rs`, `**/clippy.toml`, `**/rustfmt.toml`, `**/deny.toml` | `RSDEP-01`–`RSDEP-18` | Cargo, dependencies, the gate |
| `design.md` | `docs/**/specs/*.md`, `docs/**/plans/*.md` | `RSDESIGN-01`–`RSDESIGN-20` | what a spec records before code |
| `review.md` | `docs/**/specs/*.md`, `docs/**/plans/*.md` | `RS-09`–`RS-26`, `RS-84` | what no tool reports, and default lints nobody may switch off |

Unit tests sit at the end of their source file, where `testing.md` does not load: `code.md` says to read it. Modules and their globs: [../modules/README.md](../modules/README.md). Output names carry the stack prefix (`rust-*.md`).

**Getting them into a project.** Copy every `stacks/rust/rules/*.md` **except `README.md`** (this guide: it has no `paths:`, so a copy would load in every session) and the chosen `stacks/rust/modules/*.md` (never its `README.md`) into the project's `.claude/rules/`, each renamed to `rust-<file>.md`. Touching only the files copied:

```sh
src=<scratch>/agent-buenzli/stacks/rust   # the playbook clone at the pinned SHA
mkdir -p .claude/rules
for f in "$src"/rules/*.md "$src"/modules/<module>.md; do   # one modules/ path per chosen module
  name=${f##*/}
  [ "$name" = README.md ] && continue                       # the guides, not rules
  cp "$f" ".claude/rules/rust-$name"
done
```

Record the SHA in the project's docs; on a pin bump, copy again and diff. A project that already has Rust rules reads the [migration steps](../README.md#migration) first.

`(policy)` marks a rule that rests on a project decision rather than a doc. `*(check: <tool> X)*` names a check that the [lint profile](../README.md#lint-profile) turns on, or that the line itself asks for; `*(planned check: X)*` names one that does not run without more setup (a ban in `clippy.toml`) or not at all; `*(test: …)*` names the test the project keeps; `*(review: …)*` names what a reviewer reads.
