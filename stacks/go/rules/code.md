---
paths:
  - "**/*.go"
---
<!-- stacks/go/rules/code.md · loads on every Go file (with the digest, inside the ~40-line budget; see ../README.md) · API, doc comments and performance: go-api.md -->

# Go code

- **GO-01** Keep every file in `gofmt` form; run `gofmt -w` on the files you touched. *(check: gofmt)*
- **GO-02** Name identifiers in MixedCaps (`maxIssues`, `MaxIssues`): no underscores and no ALL_CAPS; only test, benchmark and example function names may hold underscores (and generated code or low-level OS and cgo interop, GD "Underscores"). *(planned check: staticcheck ST1003 via staticcheck.conf)*
- **GO-03** Write an initialism in one case throughout (`ID`, `URL`, `userID`, `HTTPClient`; never `Id`, `Url`); use a name from generated code as generated, and write your own names by this rule even beside generated ones; add the project's own initialisms to `initialisms` in `staticcheck.conf`; to drop a default (`TS`, `ID`, …) list the whole set without `"inherit"`. *(planned check: staticcheck ST1003 via staticcheck.conf)*
- **GO-04** Name a package short, lowercase and one word for what it provides (`token`, `render`); never `util`, `common`, `helper`, `misc` or `types`. Applies to new packages and names; an existing one is renamed only with a deprecation path. *(review: does the name say what the package provides?)*
- **GO-05** Name a receiver with one or two letters of its type (`c` for `*Client`), never `this` or `self`. *(check: staticcheck ST1006)*
- **GO-06** Name a constant for its role (`MaxRetries`), not for its value.
- **GO-07** `(policy)` Give a closed set of values a named type with named constants (`type Kind string`, `const KindPush Kind = "push"`) and use the constants everywhere. *prevents* raw string literals that compile with a typo.
- **GO-08** Keep mutable package-level state out of library code: no exported writable variables, registries (except the extension-point registry of GO-09), service locators or singletons; pass dependencies as struct fields or parameters. A sentinel error (`var ErrX = errors.New(…)`), or another value that no code reassigns or writes into after initialisation, is not mutable state; nor is a memo of a pure function (a package-level cache whose values are computed from the key alone, never change once stored, are bounded in number (dropped whole or entry by entry at a size cap) and are never reset or written by tests; never a cache of connections, files, clients, or values built from configuration, time or the environment) or a lazily resolved handle (`sync.OnceValue` of a pure computation, `syscall.LazyDLL` or `windows.LazyDLL` and their `NewProc`). *(review: could two callers or two tests interfere through this variable?)*
- **GO-09** Wire dependencies and register handlers by explicit calls from `main`, never in `init()`; a package may register itself in `init()` into a registry that is the documented extension point (the `database/sql` driver pattern), with no I/O, no goroutine and no configuration read.
- **GO-10** Reach for a language construct first, then the standard library, then a dependency; hand-write what a standard package does only for a documented contract the package cannot express.
- **GO-11** Write the current standard-library form: `slices` and `maps` over `sort` and hand loops, `any` over `interface{}`, built-in `min` and `max`, `strings.Cut`; `go fix` rewrites many of these.
- **GO-12** Rename an import only to resolve a name collision; put blank imports (`_ "pkg"`) only in `main` or tests.
- **GO-13** Write an if-else chain on one value as a `switch`.
- **GO-58** End a `switch` case without a `break`; Go cases do not fall through. *(check: staticcheck S1023)*
- **GO-14** Never shadow a package the file imports (`strings`, `errors`, `context`) beyond a few lines; name the variable for what it holds.
- **GO-15** Delete unused code instead of keeping it for later. *(check: staticcheck U1000)*
- **GO-16** Exempt a staticcheck finding only with `//lint:ignore <ID> <reason>` on the line above (`//lint:file-ignore <ID> <reason>` for a file); `go vet` and govulncheck findings have no exemption, so fix the code; no `//nolint`, no `-ok:` markers.
- **GO-60** Give each concern its own package under `internal/` (commands as GO-45 places them), one whose short name prefixes everything in it (STRUCT-01: `internal/store`, `internal/render`), never one root package holding them all; only a package other modules must import sits outside `internal/`. *(review: could each package's name prefix everything in it?)*
- **GO-61** Read a function that `gocyclo -over 15` reports (cyclomatic complexity over 15, the Go Report Card threshold) for a concern to move into its own function or package (STRUCT-02); never split it only to get under the number. *(planned check: gocyclo -over 15)*
