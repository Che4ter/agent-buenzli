# modules

Opt-in rule files. A project lists the modules it takes and copies those into `.claude/rules/` like the stack's `rules/` files, renamed to `go-<file>.md` (procedure: `../rules/README.md`). Each file opens with a **Use when** paragraph: read it to decide. Ids come from the stack's prefixes like in `rules/`; a module mixes them by subject (a test rule is `GOTEST-`). House overlays live in the project.

| File | Loads on (`paths:`) | Take when |
|---|---|---|
| `cli.md` | `**/cmd/**/*.go`, `**/main.go`, `**/cli/**/*.go` | the module ships a command-line tool with subcommands (flag parsing per subcommand, the stdout, stderr and exit-code contract, a testable entry function) |
| `http-service.md` | `**/*{handler,server,middleware,client}*.go`, `**/{http,api,server,web}/**/*.go` | the module serves or calls HTTP (server timeouts and shutdown, client timeouts, closing response bodies, status code constants) |
| `library.md` | `/*.go`, `**/pkg/**/*.go`, `**/go.mod` | the module is imported by other modules (compatible API growth, major versions, `replace` and `retract`, examples) |

`/*.go` is anchored at the project root by buenzli's matcher (`core/go/globs`); Claude Code documents the same for its own `paths:` matcher (https://code.claude.com/docs/en/memory, "Path-specific rules": `/*.md` matches ".md files directly in the base directory, not in subfolders"; read 2026-12-11).

No cgo module yet: a project that uses cgo follows https://pkg.go.dev/cmd/cgo ("Passing pointers").
