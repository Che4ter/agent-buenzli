<!-- stacks/go/rules/digest.md · always loaded (no paths:) · the rules that matter most; each line cites the ids that hold the detail; lines naming a module rule apply when the project takes that module. With go-code.md inside the ~40-line budget. -->

# Rules digest

1. Before "done", `gofmt -l`, `go vet ./...`, staticcheck, `go test -race ./...` and govulncheck are clean; exempt only staticcheck, with `//lint:ignore <ID> <reason>`. (GODEP-01, GO-16)
2. Ordinary failures return `error` as the last result, never `panic`; `recover` only to turn a package's own panic into an error at its API, or as a crash guard at a process or goroutine boundary. (GOERR-01, GOERR-02, GOERR-10)
3. Callers branch on `errors.Is` or `errors.As`, never on text or `%T`; wrap with `%w` only where the cause is API, else `%v`; context names the step: `"read config: %v"`. (GOERR-17, GOERR-16, GOERR-15)
4. `ctx` is the first parameter, comes from the caller, is never stored and reaches every blocking call and child process; `Background()` only in `main`, init and at the top of an incoming request, `t.Context()` in tests (Go 1.24); every `cancel` is called. (GOCONC-01, GOCONC-02, GOCONC-04, GOCONC-05, GOCONC-07)
5. Every goroutine has an owner that knows how it exits and waits for it; APIs are synchronous. (GOCONC-10, GOCONC-11)
6. No mutable package-level state in library code and no `init()` wiring; dependencies and test seams are fields or parameters. (GO-08, GO-09, GOTEST-11)
7. Names: MixedCaps, initialisms in one case, no `Get`, no stutter, no `util` or `common` packages; closed value sets are named types. (GO-02, GO-03, GO-18, GO-17, GO-04, GO-07)
8. Interfaces are small and declared by their consumer; return concrete types; type parameters only for code otherwise written per type. (GO-21, GO-22)
9. Every exported name has a doc comment starting with its name; one package comment (`Package x`; a command: the program name); docs say what callers need, not how or history. (GO-30, GO-31, GO-32, GO-59, GO-33, GO-34)
10. Tests: `t.Run` per table row, `Func(in) = got, want want`, `t.Error` to keep going, `t.Helper`, whole-value diffs, errors by `Is`/`As`, no assertion libraries. (GOTEST-08, GOTEST-02, GOTEST-03, GOTEST-05, GOTEST-06, GOTEST-07, GOTEST-01)
11. Standard library first and in its current form where the module's `go` line allows it (`slices`, `maps`, `flag`, `slog`, `os.Root`); a new dependency needs a reason. (GO-10, GO-11, GODEP-03, GODEP-07)
12. Untrusted input: SQL placeholders, `html/template`, exec without a shell, `os.Root` for names (Go 1.24), bounded reads, `crypto/rand` for secrets. (GOSEC-02, GOSEC-03, GOSEC-04, GOSEC-06, GOSEC-07, GOSEC-01)
13. Commands: flags only in `main` or a command's entry function, a thin `main`, one flag set per subcommand. (GO-43, GO-44, GO-48)
14. A spec or plan records the Go design decisions (packages, API, errors, ctx, goroutines, config, test seams, CLI) of `go-design.md` before code. (GODESIGN-01 to GODESIGN-20)
