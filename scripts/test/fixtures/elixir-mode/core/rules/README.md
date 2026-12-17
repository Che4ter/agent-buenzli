# Demo core rules

## Globs per stack

| Stack | `core-time.md` | `core-writes.md` | `core-structure.md` |
|---|---|---|---|
| Elixir | `lib/my_app/**` | `lib/my_app/**`, `lib/my_app_web/controllers/**` | `lib/**`, `apps/*/lib/**` |
| Android | `**/src/main/**/domain/**` | `**/src/main/**/data/**` | `**/src/main/**/domain/**` |
| Go | `**/domain/**/*.go` | `**/internal/**/*.go` | `**/*.go` |
