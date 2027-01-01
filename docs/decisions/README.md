> **Status (2027-01-01):** current — the decision log index (MADR, https://adr.github.io/madr/).

# Decisions

One record per decision, `NNNN-<slug>.md`, from [adr-template.md](adr-template.md). Numbers are monotonic and never reused; a changed decision gets a new record and the old one stays with `status: superseded by ADR-NNNN`, or `accepted; partly superseded by ADR-NNNN (<what>)` when the rest of it stands. Reviewers read this index before reporting a finding: a finding that contradicts a record is not a finding unless it gives a "revisit if" reason.

| ADR | Title | Category | Status | Date |
|---|---|---|---|---|
| ADR-0001 | [One rule config at the consumer root](0001-one-rule-config.md) | architecture | accepted; partly superseded by ADR-0015 (two generators) | 2026-12-08 |
| ADR-0002 | [One hook implementation for both harnesses](0002-one-hook-implementation.md) | architecture | superseded by ADR-0006 | 2026-12-08 |
| ADR-0003 | [The export log is kept in the maintainers' repo](0003-export-log-in-the-maintainers-repo.md) | process | accepted | 2026-12-08 |
| ADR-0004 | [Hooks in Go from 0.5.0](0004-hooks-in-go-from-0-5-0.md) | architecture | accepted | 2026-12-08 |
| ADR-0005 | [0.4.0 ships after the Elixir currency plan; the spec phase moves out](0005-0-4-0-ships-after-p4.md) | process | accepted | 2026-12-08 |
| ADR-0006 | [One Go binary runs the hooks and `fetch-rules`](0006-one-go-binary.md) | architecture | accepted | 2026-12-09 |
| ADR-0007 | [The release builds the binaries once; a separate repo is the install source](0007-release-pipeline-and-install-source.md) | process | accepted | 2026-12-09 |
| ADR-0008 | [Hooks run the plugin's binary; every gate runs the binary the project pins](0008-gates-run-the-project-pinned-binary.md) | architecture | accepted | 2026-12-10 |
| ADR-0009 | [The binary supports the last two minor releases and names the fix outside them](0009-supported-version-range.md) | architecture | accepted; partly superseded by ADR-0011 (inside the range: silent) | 2026-12-25 |
| ADR-0010 | [Structure rules at code time; review-time rules leave the edit load only on evidence](0010-structure-at-code-time.md) | architecture | accepted | 2026-12-17 |
| ADR-0011 | [A rule refresh goes on a branch of its own that the project merges](0011-rule-refresh-on-a-branch.md) | architecture | accepted | 2026-12-25 |
| ADR-0012 | [Rust: a strict lint profile, rustfmt after an edit and Clippy before a commit](0012-rust-lints-and-hooks.md) | architecture | accepted | 2026-12-25 |
| ADR-0013 | [The core runs every check hook; a stack brings only its tool](0013-one-check-run-for-the-hooks.md) | architecture | accepted | 2026-12-30 |
| ADR-0014 | [The setup check and `buenzli refresh` share one plan for a pin](0014-one-plan-for-a-refresh.md) | architecture | accepted | 2026-12-31 |
| ADR-0015 | [The binary builds every rule file, and an Elixir project lists only what differs](0015-one-generator-for-the-rules.md) | architecture | accepted | 2026-12-31 |
| ADR-0016 | [A replaced rule says so in the generated files, and its check stays on](0016-a-replaced-rule-says-so.md) | architecture | accepted | 2026-12-31 |
| ADR-0017 | [YAML files of the user are parsed, with the library of the YAML organization](0017-yaml-is-parsed.md) | architecture | accepted | 2027-01-01 |

**Category legend** (every category a record uses is listed here; extend as needed): `architecture`, `process`.
