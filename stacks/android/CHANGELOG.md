# Changelog: stacks/android

> Frozen at 0.4.0: new entries go to the root [CHANGELOG.md](../../CHANGELOG.md).

Every new or tightened rule or check with its expected effect.

## 0.1.0 — first public release (2026-12-01)

Status: **early**. The rules are research-based (official Android and Kotlin guidance), from a young project, and not yet battle-tested; expect wording and globs to change. No custom checks and no plugin yet; the checks the rules name are stock tools (Android Lint, detekt, ktlint with compose-rules) or planned.

- The rule set: path-scoped rule files and opt-in modules (manual DI, Navigation 3, Room, KMP, background work, Roborazzi screenshots) with the ten Android id prefixes (`KT`, `KTCORO`, `KTTEST`, `ANDUI`, `ANDA11Y`, `ANDDATA`, `ANDARCH`, `AND`, `ANDSEC`, `GRADLE`), a digest, and globs by path convention. Dependency injection is a per-project decision (README, "Choosing dependency injection"). Rules cite stock tool checks or `*(planned check: X)*`.
- Markers: an exemption is the native suppression of the check's own id plus a `reason:` comment in a fixed position (`@Suppress("<CheckId>") // reason: <why>` in Kotlin; Lint forms elsewhere); README "Exemptions and markers".
- KT-15 cites TIME-03 (test clock) next to TIME-01 and TIME-02, so the Android form of ELX-03 matches the core time rules.
- Rule delivery with `core/scripts/fetch-rules` (`.claude/buenzli.toml`; output `android-*.md` plus the core rules as `core-*.md`, and `glob-table.json`; `--check` for CI); the hand copy is a fallback (`rules/README.md`).

