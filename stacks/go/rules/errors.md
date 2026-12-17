---
paths:
  - "/*.go"
  - "**/internal/**/*.go"
  - "**/cmd/**/*.go"
  - "**/pkg/**/*.go"
code: true
---
<!-- stacks/go/rules/errors.md · loads on the code paths (root package, internal/, cmd/, pkg/) · test assertions on errors: go-testing.md -->

# Errors and panics

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

## Returning and handling

- **GOERR-01** Return `error` as the last result of a function that can fail. *(check: staticcheck ST1008)*
- **GOERR-02** Return an error for ordinary failures (I/O, decoding, bad input), never `panic`. *(review: can this panic be reached with bad input or a failed call?)*
- **GOERR-03** Assert a type on data from outside the program with the two-result form (`s, ok := v.(string)`) and return an error when `ok` is false.
- **GOERR-04** Handle every returned error: return it, act on it or log it; assign it to `_` only rarely, with a comment that says why that is safe (for example, a call documented never to fail). Only these need no comment: a write to an `http.ResponseWriter` after the headers are sent; a `Write*` call on, or `fmt.Fprint*` into, a value whose static type is `*strings.Builder`, `*bytes.Buffer`, `hash.Hash` or an interface that embeds it (documented never to return an error; not an `io.Writer` that may hold one); `fmt.Fprint*` to `os.Stdout` or `os.Stderr`, or to the stdout or stderr writer a command's entry function receives in their place, there or in a helper it passes that writer to (their testable form; never a file or network writer); and `Close` of a file opened read-only. *(review: is any error dropped? staticcheck SA4006 catches only an `err` overwritten unread)*
- **GOERR-05** Handle the error first and return early; keep the normal path unindented, with no `else` after a `return`.
- **GOERR-06** Signal "no result" with an extra `ok bool` or `error` result, not an in-band value (`-1`, `""`, `nil` meaning not found).
- **GOERR-07** Either return an error or write it to the operational log, never both; a message on the user's own output channel, or an audit or security record at a trust boundary, is not logging the error.
- **GOERR-08** Let start-up failures return to `main`, which reports them and exits; library code never calls `os.Exit` or `log.Fatal` (deferred calls would not run).
- **GOERR-09** Call `defer x.Close()` only after checking the error of the call that returned `x`. *(check: staticcheck SA5001)*

## Panics

- **GOERR-10** Keep a panic inside the package that raised it: a package that panics internally recovers in its exported entry and returns an error; otherwise `recover` only at a process or goroutine boundary, as a crash guard (one per boundary, or a documented fail-open isolation) that turns the panic into an error or a log line; or around a call into a third-party dependency known to panic on bad input, turning that panic into an error that keeps the panic value. *(review: is this recover control flow, or an API or boundary guard?)*
- **GOERR-11** Call `Must…` helpers (`regexp.MustCompile`, `template.Must`) only at program start-up: package-level initialisers, `main` and tests.

## Messages and wrapping

- **GOERR-12** Write error strings lowercase and without trailing punctuation (`"open config: not found"`). *(check: staticcheck ST1005)*
- **GOERR-13** `(policy)` Build a constant error message with `errors.New`; use `fmt.Errorf` only with a format verb.
- **GOERR-14** Pass `fmt.Errorf` (and every printf-style call) a constant format string; format a variable message with `"%s", msg`. *(check: go vet printf)*
- **GOERR-15** Add context that names the operation that failed and not what the cause already says, without "failed to", with the error verb at the end (`"read config: %v"`, or `%w` per GOERR-16) and a wrapped sentinel first (`"%w: %s", ErrNotFound, name`).
- **GOERR-16** Wrap with `%w` only when callers may depend on the cause, since the wrapped error becomes part of your API; callers in the same module count (a sentinel that crosses internal layers is a cause callers depend on); otherwise add context with `%v`. *(review: should callers be able to `errors.Is` this cause?)*
- **GOERR-17** Let callers identify an error by a sentinel (`errors.Is(err, ErrX)`) or a type (`errors.As(err, &target)`), never by its text or its dynamic type name (`%T`); compare with `errors.Is`, and with `==` only for `io.EOF` from a `Read` and other sentinels the called function is documented to return itself, not wrapped (its doc says "returns `ErrX`"). *(review: does any code compare `err.Error()` or `%T`, or a sentinel with `==` that may arrive wrapped? go vet errorsas and staticcheck SA1032 catch misuse of the calls)*
