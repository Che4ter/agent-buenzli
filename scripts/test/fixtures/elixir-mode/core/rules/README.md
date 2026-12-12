# Demo core rules

## Globs per stack

| Stack | `core-time.md` | `core-writes.md` |
|---|---|---|
| Elixir | `lib/my_app/**` | `lib/my_app/**`, `lib/my_app_web/controllers/**` |
| Android | `**/src/main/**/domain/**` | `**/src/main/**/data/**` |
| Go | `**/domain/**/*.go` | `**/internal/**/*.go` |
