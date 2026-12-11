---
paths:
  - "**/cmd/**/*.go"
  - "**/main.go"
  - "**/cli/**/*.go"
---
<!-- stacks/go/modules/cli.md · command code and a cli/ package (opt-in) · flags in main, thin main, version and signals: go-commands.md -->

# Command-line tools

**Use when:** the module ships a command-line tool with subcommands. Skip it for a single-purpose command with a few flags; `go-commands.md` covers that.

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

- **GO-48** Parse each subcommand with its own `flag.FlagSet` (`flag.ContinueOnError`, output set to the injected stderr); hand-write a parser only for a documented argument contract `flag` cannot express. *(review: what does this hand-written parser do that a FlagSet cannot?)*
- **GO-49** `(policy)` Give the tool a testable entry that takes the ctx, the arguments and the streams it uses (`Main(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int`); `main` builds the signal ctx (GO-47), calls it and exits with its result.
- **GO-50** `(policy)` Write results to stdout and diagnostics to stderr; exit 0 on success, 1 on failure and 2 on a usage error, and document the contract.
- **GO-51** Treat `flag.ErrHelp` from `Parse` as a request, not a failure: the flag set has already printed the usage, so exit 0.
- **GOTEST-19** `(policy)` Pin the tool's output bytes and exit codes with tests that call `Main` with buffers, the expected output in `testdata/` files.
