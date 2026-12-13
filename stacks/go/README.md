# stacks/go (Go)

Rules for agent-written Go: modules, packages, errors, context and goroutines, tests, dependencies and security. Status: **early** (2026-12-11): research-based, every rule from an official or primary source, not yet battle-tested in a consuming project. There is no `checks/` package and no Go stack hook yet; the checks the rules name are the stock Go tools (`gofmt`, `go vet`, staticcheck, `go test -race`, govulncheck) or planned ones.

| Folder | What |
|---|---|
| `rules/` | path-scoped rule files (`paths:` frontmatter), `digest.md` always loaded; copy procedure in [rules/README.md](rules/README.md) |
| `modules/` | opt-in rule files with a **Use when** paragraph (command-line tools, HTTP services, libraries): [modules/README.md](modules/README.md) |

Changes are recorded in the root [CHANGELOG.md](../../CHANGELOG.md) under `### go`.

- **Rule ids** come from the Go prefixes in `core/id-prefixes.txt`: `GO-` (language, naming, API and package design, doc comments, performance, commands), `GOERR-` (errors and panics), `GOCONC-` (context, goroutines, synchronisation), `GOTEST-` (tests, fuzzing, benchmarks), `GODEP-` (modules, dependencies, toolchain, vulnerability scanning; not `GOMOD`, which is a `go env` variable), `GOSEC-` (security), `GODESIGN-` (the decisions a spec records before code). Ids have two or three digits (`GOERR-01`), gap-free per prefix, and are permanent. A Go vulnerability id (`GO-2026-1234`, four digits) is not a rule id. File shape and rule-line grammar: [core/templates/rule-file-template.md](../../core/templates/rule-file-template.md).
- **Rule budget:** rules whose `paths:` match every `.go` file total at most about 40 lines, digest included (the Android budget). Those are `digest.md` and `code.md`: 16 and 19 non-blank lines below the frontmatter, 35 in all (2026-12-11). Per-edit cost: a non-test edit under `internal/` loads the digest, `code`, `api`, `errors`, `concurrency` and `security`, about 20 KB of `go-*.md` files (with every module and `commands`: about 26 KB). Everything else is scoped by role (tests, `go.mod`, commands) or by the code paths below, or left out where a tool already enforces it.
- **Exemptions:** the native suppression of the tool, always with a reason; see "Exemptions" below. No `-ok:` markers.

## Layer globs

Go has no file-name role convention (no `*ViewModel.kt`), and a flat module keeps all its code at the root, so the files load on three kinds of globs: every `.go` file (the budget), the code paths, and the roles Go has (`_test.go`, `go.mod`, `cmd/`). `CODE` below stands for `/*.go`, `**/internal/**/*.go`, `**/cmd/**/*.go`, `**/pkg/**/*.go`: the root package of a flat or library module, internal and command code at any depth, and the `pkg/` convention. buenzli's matcher (`core/go/globs`) anchors `/*.go` at the project root; Claude Code documents the same for its own `paths:` matcher: `/*.md` matches ".md files directly in the base directory, not in subfolders" (https://code.claude.com/docs/en/memory, "Path-specific rules"; read 2026-12-11). Checked live in Claude Code 2.1.346 (2026-12-11): a rule file with `paths: ["/*.go"]` loaded when the session read a root `main.go` and stayed unloaded when it read only `sub/deep.go`, while a `**/*.go` rule loaded on both (the `InstructionsLoaded` hook's `path_glob_match` records). It misses library packages nested outside `internal/`, `cmd/` and `pkg/` (`auth/token/*.go`); such a project adds its folders once, in the `[code]` table of `buenzli.toml` (`[code] go = ["auth/**/*.go"]`), which every code-layer file takes after its own globs (below, "Package folders"). Each file lists its globs one per line.

| Output file | Ids | `paths:` | State |
|---|---|---|---|
| `go-digest.md` | cites all | none (always loaded; counts against the 40-line budget) | current |
| `go-code.md` | `GO-01`–`GO-16`, `GO-58` | `**/*.go` (counts against the 40-line budget) | current |
| `go-api.md` | `GO-17`–`GO-42`, `GO-59` | CODE, `**/doc.go` | current |
| `go-errors.md` | `GOERR-01`–`GOERR-17` | CODE | current |
| `go-concurrency.md` | `GOCONC-01`–`GOCONC-21` | CODE | current |
| `go-security.md` | `GOSEC-01`–`GOSEC-08` | CODE | current |
| `go-testing.md` | `GOTEST-01`–`GOTEST-18` | `**/*_test.go`, `**/testdata/**` | current |
| `go-modules.md` | `GODEP-01`–`GODEP-10` | `**/go.mod`, `**/go.sum`, `**/go.work`, `**/staticcheck.conf` | current |
| `go-commands.md` | `GO-43`–`GO-47` | `**/cmd/**/*.go`, `**/main.go` | current |
| `go-design.md` | `GODESIGN-01`–`GODESIGN-20` | `docs/**/specs/*.md`, `docs/**/plans/*.md` (loads on specs and plans, never on code) | current |

Modules and their globs: [modules/README.md](modules/README.md). Output names carry the stack prefix (`go-*.md`; root `CLAUDE.md`, "Rule output names"). The digest (`rules/digest.md`, copied as `go-digest.md`) follows the Elixir pattern: one numbered line per rule that matters most, each citing its rule ids.

**Package folders: `[code]`.** The files marked `code: true` in their frontmatter (`go-api.md`, `go-errors.md`, `go-concurrency.md`, `go-security.md`, the `library` module, and the core files `core-writes.md`, `core-time.md`, `core-input.md`) are the code layer: besides their own `paths:` they take the globs of `[code] go = [...]` in `buenzli.toml`, so one list reaches every code-layer file. `buenzli fetch-rules --init --stack go` writes it: it walks the module (bounded to 20000 entries and 5 s, reading only the first 4 KiB of each `.go` file, skipping hidden, `_`, `testdata`, `vendor` and `node_modules` folders and generated or build-ignored files) and adds a glob for every package folder the default code globs do not reach. A top-level folder collapses to `<top>/**/*.go`, even when it holds a folder that is already covered (`cmd/` with only `package main`: a covered folder gains nothing); only an uncovered unclear folder under it blocks the collapse, and then each clear folder gets `<dir>/*.go`. The walk never writes `**/*.go`. Unclear folders are left out and listed as a comment under `[code]` and as a `not added (unclear): <dir>/` note after the `wrote` line, for you to decide: the names `example`, `examples`, `tools`, `hack`, `scripts` and `bench*` (at any depth) and folders holding only `package main` in `main.go`. A folder whose name has a character outside letters, digits and `._/+@%~ -` is only noted (`not added (unusual folder name)`), never written. If the walk takes more than 5 s or passes the entry bound, nothing is written and a note says so. A `[code]` list that reaches nothing is refused: `no generated file takes [code] go (the ref predates [code]); raise ref or remove the line` (a `buenzli` binary before rc.8 refuses the key as unknown), `[code] go reaches no file` (every code-layer file has `[overrides]` paths or skip), `[code] go adds nothing` (every glob is already in the defaults). A file with its own `[overrides."<file>"] paths` keeps exactly those globs: the override wins and `[code]` is not added to it (`buenzli` prints a `note:`).

**Setup item `go.code_globs`.** The session-start check (the Go stack carries no hook, only this item) warns, once `buenzli.toml` lists `go` and `.claude/rules/glob-table.json` has the `go-errors.md` row, about package folders that row does not reach: "Go package folders that load none of go-errors.md, …: <count> (<folders>)." It names at most five folders, only the folders the `--init` walk would write (never unclear ones), and the agent asks before it adds the globs to `[code] go` (the `ref` must be v0.5.0-rc.8 or newer, and so must the plugin and the CI setup version). The module root is the nearest folder with a `go.mod` or `go.work`; a repository whose only module is nested (`svc/go.mod`) without a root `go.work` is not detected from the repository root, and without Git the search stops below `$HOME` (folder identity, whatever the spelling of the path, and never the file-system root). The stack is detected by the nearest `go.mod` or `go.work`.

**Flat modules and the core rules.** A module whose packages all sit under `internal/`, `cmd/` or `pkg/` needs nothing: the core rule files (`core-writes.md`, `core-time.md`, `core-input.md`; [core/rules/README.md](../../core/rules/README.md), "Globs per stack") load on role paths at any depth (`core-writes.md` on `**/internal/**/*.go` and `**/cmd/**/*.go`, `core-time.md` and `core-input.md` on `**/internal/**/*.go`; a module nested in a repository gets them too), so they stay inside the budget. Packages elsewhere get them through `[code] go` (above). A flat module (all `.go` files at the root) still gets them only through an override, for example `[overrides."core-writes.md"] paths = ["/*.go"]` (likewise for `core-time.md` and `core-input.md`), at the cost of about 27 more lines on every root-level edit; or it does without them: `[code]` would add `/*.go`, which the default code globs already hold. `core-time-tests.md` loads on every `**/*_test.go` in any layout. The Go stack's own files use CODE, which includes `/*.go`, so they load in a flat module without an override.

## Sources per file

The official pages each rule file rests on; the section per rule is in "Sources per rule" below. They stay out of the rule files, so a copied file spends its lines on rules. Read 2026-12-11.

| File | Sources |
|---|---|
| `rules/digest.md` | the sources of the files it cites |
| `rules/code.md` | https://pkg.go.dev/sort, https://staticcheck.dev/docs/configuration/, https://pkg.go.dev/cmd/vet, https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck, https://go.dev/wiki/CodeReviewComments, https://google.github.io/styleguide/go/guide, https://google.github.io/styleguide/go/decisions, https://google.github.io/styleguide/go/best-practices, https://go.dev/doc/effective_go, https://staticcheck.dev/docs/checks/ |
| `rules/api.md` | https://go.dev/doc/comment, https://go.dev/doc/effective_go, https://pkg.go.dev/cmd/vet, https://go.dev/wiki/CodeReviewComments, https://google.github.io/styleguide/go/decisions, https://google.github.io/styleguide/go/best-practices, https://go.dev/blog/when-generics, https://staticcheck.dev/docs/checks/ |
| `rules/errors.md` | https://pkg.go.dev/os, https://go.dev/blog/go1.13-errors, https://google.github.io/styleguide/go/best-practices, https://google.github.io/styleguide/go/decisions, https://go.dev/wiki/CodeReviewComments, https://go.dev/doc/effective_go, https://pkg.go.dev/cmd/vet, https://staticcheck.dev/docs/checks/ |
| `rules/concurrency.md` | https://pkg.go.dev/context, https://pkg.go.dev/os/exec, https://pkg.go.dev/net/http, https://pkg.go.dev/time, https://go.dev/wiki/CodeReviewComments, https://google.github.io/styleguide/go/decisions, https://google.github.io/styleguide/go/best-practices, https://pkg.go.dev/testing, https://go.dev/doc/security/best-practices, https://go.dev/blog/context-and-structs, https://go.dev/blog/pipelines, https://go.dev/ref/mem, https://pkg.go.dev/sync, https://pkg.go.dev/golang.org/x/sync/errgroup, https://go.dev/blog/loopvar-preview, https://pkg.go.dev/errors, https://go.dev/doc/effective_go, https://pkg.go.dev/cmd/vet, https://staticcheck.dev/docs/checks/ |
| `rules/security.md` | https://go.dev/doc/security/best-practices, https://pkg.go.dev/os, https://pkg.go.dev/path/filepath, https://go.dev/wiki/CodeReviewComments, https://pkg.go.dev/crypto/rand, https://staticcheck.dev/docs/checks/, https://go.dev/doc/database/sql-injection, https://pkg.go.dev/html/template, https://pkg.go.dev/os/exec, https://go.dev/blog/osroot, https://pkg.go.dev/log/slog, https://pkg.go.dev/net/http |
| `rules/testing.md` | https://go.dev/wiki/TestComments, https://pkg.go.dev/cmd/vet, https://staticcheck.dev/docs/checks/, https://pkg.go.dev/testing, https://pkg.go.dev/testing/synctest, https://pkg.go.dev/slices, https://pkg.go.dev/maps, https://go.dev/doc/security/fuzz/, https://google.github.io/styleguide/go/decisions, https://google.github.io/styleguide/go/best-practices |
| `rules/modules.md` | https://go.dev/ref/mod, https://pkg.go.dev/cmd/go, https://google.github.io/styleguide/go/guide, https://pkg.go.dev/cmd/vet, https://go.dev/doc/tutorial/govulncheck, https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck, https://go.dev/doc/security/best-practices |
| `rules/commands.md` | https://go.dev/doc/modules/layout, https://pkg.go.dev/os/signal, https://pkg.go.dev/runtime/debug, https://pkg.go.dev/cmd/link, https://pkg.go.dev/flag, https://google.github.io/styleguide/go/decisions, https://google.github.io/styleguide/go/best-practices |
| `rules/design.md` | https://go.dev/doc/modules/layout, https://go.dev/ref/mod, https://go.dev/blog/module-compatibility, https://go.dev/blog/go1.13-errors, https://go.dev/doc/effective_go, https://pkg.go.dev/context, https://pkg.go.dev/os/exec, https://go.dev/ref/mem, https://pkg.go.dev/golang.org/x/sync/errgroup, https://pkg.go.dev/log/slog, https://go.dev/wiki/CodeReviewComments, https://go.dev/wiki/TestComments, https://google.github.io/styleguide/go/guide, https://google.github.io/styleguide/go/decisions, https://google.github.io/styleguide/go/best-practices, https://go.dev/doc/security/fuzz/, https://pkg.go.dev/testing/synctest, https://pkg.go.dev/flag, https://pkg.go.dev/os/signal, https://pkg.go.dev/cmd/link, https://go.dev/doc/security/best-practices, https://go.dev/blog/osroot, https://go.dev/blog/when-generics |
| `modules/cli.md` | https://pkg.go.dev/flag, https://google.github.io/styleguide/go/best-practices, https://google.github.io/styleguide/go/decisions |
| `modules/http-service.md` | https://pkg.go.dev/net/http, https://pkg.go.dev/os/signal, https://staticcheck.dev/docs/checks/ |
| `modules/library.md` | https://go.dev/blog/module-compatibility, https://go.dev/ref/mod, https://go.dev/wiki/CodeReviewComments, https://pkg.go.dev/testing |

## Sources per rule

Each rule id with its source and section, read 2026-12-11. `(policy)` rules name the closest source; they rest on a decision. Key:

| Short | Source |
|---|---|
| CRC | Go Code Review Comments, https://go.dev/wiki/CodeReviewComments |
| TC | Go Test Comments, https://go.dev/wiki/TestComments |
| GG, GD, GBP | Google Go Style Guide: guide, decisions, best practices, https://google.github.io/styleguide/go/guide, https://google.github.io/styleguide/go/decisions, https://google.github.io/styleguide/go/best-practices |
| EG | Effective Go, https://go.dev/doc/effective_go |
| GDC | Go Doc Comments, https://go.dev/doc/comment |
| MEM | The Go Memory Model, https://go.dev/ref/mem |
| MOD | Go Modules Reference, https://go.dev/ref/mod |
| LAY | Organizing a Go module, https://go.dev/doc/modules/layout |
| SEC | Security Best Practices for Go Developers, https://go.dev/doc/security/best-practices |
| SQL | Avoiding SQL injection risk, https://go.dev/doc/database/sql-injection |
| FUZZ | Go Fuzzing, https://go.dev/doc/security/fuzz/ |
| B-ERR | Working with Errors in Go 1.13, https://go.dev/blog/go1.13-errors |
| B-CTX | Contexts and structs, https://go.dev/blog/context-and-structs |
| B-PIPE | Pipelines and cancellation, https://go.dev/blog/pipelines |
| B-GEN | When To Use Generics, https://go.dev/blog/when-generics |
| B-COMPAT | Keeping Your Modules Compatible, https://go.dev/blog/module-compatibility |
| B-LOOP | Fixing For Loops in Go 1.22, https://go.dev/blog/loopvar-preview |
| B-ROOT | Traversal-resistant file APIs, https://go.dev/blog/osroot |
| VET `<name>` | the `go vet` analyzer, https://pkg.go.dev/cmd/vet |
| SC `<id>` | the staticcheck check, https://staticcheck.dev/docs/checks/ (anchor `#<id>`) |
| SC-CONF | staticcheck "Ignoring problems with linter directives", https://staticcheck.dev/docs/configuration/ |
| VULN | govulncheck, https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck |
| `pkg` `Symbol` | the package doc at https://pkg.go.dev/pkg, at that symbol; a rule's "Go 1.N" is that symbol's "added in go1.N" note there |

- `rules/code.md`: GO-01 GG "Formatting", CRC "Gofmt" · GO-02 CRC "Mixed Caps", GD "Underscores", SC ST1003 · GO-03 CRC "Initialisms", GD "Initialisms" · GO-04 CRC "Package Names", GD "Package names", GBP "Util packages" · GO-05 CRC "Receiver Names", SC ST1006 · GO-06 GD "Constant names" · GO-07 (policy) EG "Constants" · GO-08 GBP "Global state" · GO-09 GBP "Global state", EG "The init function" · GO-10 GG "Simplicity" (least mechanism) · GO-11 `sort` `Ints` ("as of Go 1.22 … calls slices.Sort"), GD "Use any" · GO-12 CRC "Imports", "Import Blank" · GO-13 EG "Switch" · GO-14 GBP "Shadowing" · GO-15 SC U1000 · GO-16 SC-CONF, VET (no per-site suppression), VULN ("Silencing findings is not supported") · GO-58 EG "Switch", GD "switch and break", SC S1023.
- `rules/api.md`: GO-17 EG "Package names", GD "Repetition" · GO-18 EG "Getters", GD "Getters" · GO-19 CRC "Receiver Names", SC ST1016 · GO-20 CRC "Receiver Type", GD "Receiver type" · GO-21 CRC "Interfaces", GD "Interfaces", GBP "Avoid unnecessary interfaces" · GO-22 B-GEN, GD "Generics" · GO-23 (policy) GG "Clarity" · GO-24 CRC "Declaring Empty Slices", GD "Nil slices" · GO-25 CRC "Named Result Parameters", "Naked Returns" · GO-26 GBP "Function argument lists" · GO-27 GBP "Package size" · GO-28 CRC "Import Dot", SC ST1001 · GO-29 VET composites · GO-30 CRC "Doc Comments", GD "Doc comments" · GO-31 GDC "Funcs", "Types", "Consts and Vars"; CRC "Comment Sentences"; SC ST1020, ST1021, ST1022 · GO-32 GDC "Packages", CRC "Package Comments", SC ST1000 · GO-59 GDC "Commands" · GO-33 GDC "Funcs and Methods", "Types"; GBP "Documentation" · GO-34 GDC "Funcs and Methods" (what doc comments should not describe) · GO-35 (policy) GDC (implementation details stay out of docs) · GO-36 GDC "Funcs and Methods" ("reports whether") · GO-37 GDC "Syntax" (deprecations) · GO-38 SC SA1019 · GO-39 GBP "String concatenation" · GO-40 CRC "Pass Values", GD "Pass values" · GO-41 SC SA6000, GD "Must functions" · GO-42 SC SA6002.
- `rules/errors.md`: GOERR-01 GD "Returning errors", SC ST1008 · GOERR-02 CRC "Don't Panic", GD "Don't panic", GBP "Program checks and panics" · GOERR-03 EG "Interface conversions and type assertions" · GOERR-04 CRC "Handle Errors", GD "Handle errors" · GOERR-05 CRC "Indent Error Flow", GD "Indent error flow" · GOERR-06 CRC "In-Band Errors", GD "In-band errors" · GOERR-07 GBP "Logging errors" · GOERR-08 GBP "Program initialization", "Program checks and panics"; `os` `Exit` ("deferred functions are not run") · GOERR-09 SC SA5001, VET httpresponse · GOERR-10 GBP "When to panic", EG "Recover" · GOERR-11 GD "Must functions" · GOERR-12 CRC "Error Strings", GD "Error strings", SC ST1005 · GOERR-13 (policy) GD "Logging" ("prefer the non-formatting version") · GOERR-14 VET printf · GOERR-15 GBP "Adding information to errors", "Placement of %w in errors" · GOERR-16 B-ERR "Whether to Wrap", GBP "Adding information to errors" (%v vs %w) · GOERR-17 GBP "Error structure", B-ERR, VET errorsas, SC SA1032.
- `rules/concurrency.md`: GOCONC-01 CRC "Contexts", GD "Contexts", `context` · GOCONC-02 `context`; `os/exec` `CommandContext`; `net/http` `NewRequestWithContext` · GOCONC-03 `context` `WithTimeout` (the bound travels in the ctx) · GOCONC-04 `context` `Background`, GD "Contexts" (tests prefer `T.Context`), `testing` `T.Context` · GOCONC-05 `context`, B-CTX · GOCONC-06 `context`, SC SA1012 · GOCONC-07 `context`, VET lostcancel · GOCONC-08 `context` `WithValue`, SC SA1029 · GOCONC-09 `context` (request-scoped values) · GOCONC-10 CRC "Goroutine Lifetimes", GD "Goroutine lifetimes", B-PIPE · GOCONC-11 CRC "Synchronous Functions", GD "Synchronous functions" · GOCONC-12 `golang.org/x/sync/errgroup` `WithContext`, `Group.SetLimit`; `sync` `WaitGroup`, `WaitGroup.Go`; `errors` `Join`; GODEP-07 · GOCONC-13 VET waitgroup, SC SA2000 · GOCONC-14 MEM "Advice", "Once"; SEC "Check for race conditions" · GOCONC-15 CRC "Copying", `sync`, VET copylocks · GOCONC-16 GBP "Channel direction" · GOCONC-17 B-PIPE (explicit cancellation) · GOCONC-18 `time` `Tick` ("As of Go 1.23 … no longer any reason to prefer NewTicker when Tick will do") · GOCONC-19 EG "Defer", SC SA9001 (a `range` over a channel only) · GOCONC-20 B-LOOP · GOCONC-21 `os/signal` `Notify`, VET sigchanyzer, SC SA1017.
- `rules/security.md`: GOSEC-01 CRC "Crypto Rand", `crypto/rand` `Text` · GOSEC-02 SQL · GOSEC-03 `html/template` (trusted-content types) · GOSEC-04 `os/exec` (no shell) · GOSEC-05 `os/exec` `Command`, SC SA1005 · GOSEC-06 B-ROOT, `os` `OpenInRoot`, `path/filepath` `IsLocal` ("does not account for the effect of any symbolic links"), `Rel` · GOSEC-07 `net/http` `MaxBytesReader`, `io` `LimitReader` · GOSEC-08 `log/slog` `LogValuer`.
- `rules/testing.md`: GOTEST-01 TC "Assert Libraries", GD "Assertion libraries" · GOTEST-02 TC "Identify the Function", "Identify the Input", "Got before Want" · GOTEST-03 TC "Keep Going", GBP "t.Error vs. t.Fatal" · GOTEST-04 `testing` `T.FailNow`, GBP "Don't call t.Fatal from separate goroutines", VET testinggoroutine, SC SA2002 · GOTEST-05 `testing` `T.Helper`, TC "Mark Test Helpers", GD "Test helpers" · GOTEST-06 TC "Compare Full Structures", "Equality Comparison and Diffs", "Print Diffs"; GD "Equality comparison and diffs" (`==`, `cmp`, "`reflect.DeepEqual` should not be used for checking equality"); `slices` `Equal`, `maps` `Equal` · GOTEST-07 TC "Test Error Semantics" · GOTEST-08 GD "Table-driven tests", "Subtest names"; TC "Choose Human-Readable Subtest Names" · GOTEST-09 `testing` `T.TempDir`, `T.Setenv`, `T.Chdir`, `T.Cleanup`, `T.Context` · GOTEST-10 `testing` `T.Setenv`, `T.Chdir` · GOTEST-11 GBP "Global state" (litmus tests) · GOTEST-12 GBP "Test double and helper packages" · GOTEST-13 GBP "Keep setup code scoped to specific tests" · GOTEST-14 GBP "Use real transports" · GOTEST-15 VET tests · GOTEST-16 FUZZ, SEC "Test with fuzzing" · GOTEST-17 `testing/synctest` `Test` · GOTEST-18 `testing` `B.Loop`.
- `rules/modules.md`: GODEP-01 SEC "Use Vet", "Check for race conditions", "Scan source code and binaries" · GODEP-02 MOD "go directive" · GODEP-03 VET stdversion · GODEP-04 MOD "toolchain directive" · GODEP-05 MOD "tool directive", `cmd/go` "Compile and run Go program" (`go run pkg@version`) · GODEP-06 MOD "go mod tidy" · GODEP-07 GG "Simplicity" (least mechanism) · GODEP-08 VULN, https://go.dev/doc/tutorial/govulncheck · GODEP-09 SEC "Keep your Go version and dependencies up to date" (the toolchain built with), MOD "go directive" · GODEP-10 MOD "Private modules", "Checksum database".
- `rules/commands.md`: GO-43 GD "Flags" ("only be defined in `package main` or equivalent") · GO-44 (policy) GBP "Program initialization" · GO-45 LAY "Basic command", "Multiple commands", "Packages and commands in the same repository" · GO-46 `cmd/link` (`-X`: "uninitialized or initialized to a constant string expression"), `runtime/debug` `ReadBuildInfo` · GO-47 `os/signal` `NotifyContext`.
- `rules/design.md`: GODESIGN-01 LAY (all sections; `cmd/` "isn't strictly necessary in a repository that consists only of commands") · GODESIGN-02 LAY, MOD "Major version suffixes" · GODESIGN-03 MOD "Major version suffixes", B-COMPAT · GODESIGN-04 B-COMPAT, GBP "Function argument lists" · GODESIGN-05 B-ERR "Whether to Wrap", GBP "Error structure", "Adding information to errors" · GODESIGN-06 GBP "Logging errors", "When to panic", EG "Recover" · GODESIGN-07 CRC "Contexts", `context` `Background`, `WithTimeout` · GODESIGN-08 `context`, `os/exec` `CommandContext` · GODESIGN-09 CRC "Goroutine Lifetimes", "Synchronous Functions" · GODESIGN-10 MEM "Advice", B-PIPE, `golang.org/x/sync/errgroup` `Group.SetLimit` · GODESIGN-11 GD "Flags", GBP "Option structure", "Global state", "Program initialization" · GODESIGN-12 `log/slog` (`LogValuer`, the context methods), GBP "Logging errors", "Global state" · GODESIGN-13 GBP "Global state" (litmus tests), "Test double and helper packages" · GODESIGN-14 FUZZ, `testing/synctest` `Test` · GODESIGN-15 (policy) TC "Compare Full Structures"; GOTEST-19 · GODESIGN-16 GBP "Complex command-line interfaces", `flag` `FlagSet` · GODESIGN-17 `os/signal` `NotifyContext`, `cmd/link` (`-X`), GBP "Program initialization" · GODESIGN-18 GG "Simplicity" (least mechanism), MOD "go directive", "tool directive" · GODESIGN-19 SEC, B-ROOT, SQL, `net/http` `MaxBytesReader` · GODESIGN-20 B-GEN, GD "Generics".
- `modules/cli.md`: GO-48 `flag` `FlagSet`, `ContinueOnError`; GBP "Complex command-line interfaces" · GO-49 (policy) GBP "Program initialization", GD "Contexts" · GO-50 (policy) `flag` (usage errors exit 2) · GO-51 `flag` `ErrHelp` · GOTEST-19 (policy) TC "Compare Full Structures".
- `modules/http-service.md`: GOSEC-09 `net/http` `Server` (timeout fields) · GOCONC-22 `net/http` `Server.Shutdown`, `ErrServerClosed`; `os/signal` `NotifyContext` · GOCONC-23 `net/http` `Client` (`Timeout`: "A Timeout of zero means no timeout") · GO-52 `net/http` `Client.Do` ("read to EOF and closed") · GO-53 SC ST1013.
- `modules/library.md`: GO-54, GO-55, GO-56 B-COMPAT · GO-57 CRC "Examples", `testing` (examples) · GODEP-11 MOD "replace directive", "exclude directive" · GODEP-12 MOD "Major version suffixes", B-COMPAT · GODEP-13 MOD "retract directive".

## Tools

The rules cite these tools' checks; a check counts only when the project runs the tool with that check enabled.

- `gofmt`: https://pkg.go.dev/cmd/gofmt
- `go vet` (its analyzers have no per-site suppression; `go test` runs only a high-confidence subset of them, so run `go vet ./...` itself): https://pkg.go.dev/cmd/vet
- staticcheck; a rule cites `*(check: staticcheck <id>)*` only for a check that is on by default: https://staticcheck.dev/docs/checks/
- `go test -race` (finds races only on executed paths): https://go.dev/doc/security/best-practices
- govulncheck (reports reachable vulnerabilities; findings cannot be silenced): https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck

Some staticcheck checks the rules name are off by default (package comments, identifier names, receiver names, doc comment form). A rule cites them as `*(planned check: staticcheck <id> via staticcheck.conf)*`; a project turns them on with a `staticcheck.conf` at the module root:

```toml
checks = ["inherit", "ST1000", "ST1003", "ST1016", "ST1020", "ST1021", "ST1022"]
initialisms = ["inherit"]   # add the project's own initialisms, for example "SHA", "OTP"
```

`ST1023` (redundant type in a variable declaration) and `SA9003` (empty branch) stay off.

## Exemptions

The tool's own suppression, always with a reason; no reason, no exemption.

| Tool | Form | Reason |
|---|---|---|
| staticcheck | `//lint:ignore <ID> <reason>` on the line above the statement; `//lint:file-ignore <ID> <reason>` for a whole file | required by the tool: it rejects a directive without one |
| `go vet` | none per site | fix the code |
| govulncheck | none ("Silencing findings is not supported") | upgrade the dependency or stop calling the symbol |

No `//nolint` (golangci-lint is not part of the stack), no `-ok:` comment markers, no blanket ids.

## Adopt

1. Pick the opt-in modules from [modules/README.md](modules/README.md). Write `buenzli.toml` at the project root (`repo`, `ref` = the pinned full SHA or a tag, `stacks = ["go"]`, `[modules] go = [...]`, optional `[overrides."go-<file>.md"] paths = [...]` where the layout differs from the globs above; the format is in [core/process/rule-delivery.md](../../core/process/rule-delivery.md), section 5), then run `buenzli fetch-rules --root <project>`. It writes `.claude/rules/go-<file>.md`, the `core-*` rules and `glob-table.json`; run it with `--check` (same `--root`) in CI. Fallback: the hand copy in [rules/README.md](rules/README.md).
2. Install the plugin `agent-buenzli` ([root README](../../README.md#install)) for the rule-delivery log and the digest injection.
3. Add the `staticcheck.conf` above, and run `gofmt -l`, `go vet ./...`, staticcheck, `go test -race ./...` and govulncheck in CI.
4. Verify: start a fresh session, edit one file per role (a root or `internal/` file, a test, `go.mod`), and check with the `instructions-log` hook that each role's rule file loaded ([core/process/rule-delivery.md](../../core/process/rule-delivery.md), section 3).

## Contributing

Propose a rule or report a problem in an issue, as the root [CONTRIBUTING.md](../../CONTRIBUTING.md) describes; pull requests are not accepted. Project detail stays in the project, never in `rules/`.
