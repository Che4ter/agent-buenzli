---
paths:
  - "docs/**/specs/*.md"
  - "docs/**/plans/*.md"
---
<!-- stacks/go/rules/review.md · loads on specs and plans; read it before a review (digest line 15) · rules moved off the per-edit load because a tool in the gate or the hooks fails on them, or reviews show agents keep them; ids and text unchanged -->

# Review: rules the tools check or agents keep

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

Each section names the file a rule came from; its neighbours there still load on the code. A rule marked *(check: …)* is reported by `go vet`, staticcheck or `go test -race`; the review reads the others.

## From `go-api.md`

- **GO-17** Leave the package name out of exported names: `bufio.Reader`, not `bufio.BufReader`; `widget.New`, not `widget.NewWidget` when the package has one main type. Applies to new names; an existing one is renamed only with a deprecation path.
- **GO-18** Name a getter for its field (`Owner()`), never `GetOwner()`; a setter is `SetOwner`; a lookup by key or an RPC method is not a getter. Applies to new names; an existing one is renamed only with a deprecation path.
- **GO-28** Import packages by name, never with a dot import. *(check: staticcheck ST1001)*
- **GO-29** Write a struct literal of another package's type with field names (`pkg.Opts{Limit: 5}`). *(check: go vet composites)*
- **GO-30** Give every exported top-level name a doc comment. Applies to new exported names and to an existing one whose signature or behaviour changes; the rest are not swept for it. *(review: no checker reports a missing doc comment; is every new exported name documented?)*
- **GO-38** Call no deprecated API in new code; move to the replacement its doc comment names. *(check: staticcheck SA1019)*
- **GO-42** Store pointers in a `sync.Pool`, not values. *(check: staticcheck SA6002)*

## From `go-errors.md`

- **GOERR-01** Return `error` as the last result of a function that can fail. *(check: staticcheck ST1008)*
- **GOERR-05** Handle the error first and return early; keep the normal path unindented, with no `else` after a `return`.
- **GOERR-09** Call `defer x.Close()` only after checking the error of the call that returned `x`. *(check: staticcheck SA5001)*
- **GOERR-12** Write error strings lowercase and without trailing punctuation (`"open config: not found"`). *(check: staticcheck ST1005)*
- **GOERR-14** Pass `fmt.Errorf` (and every printf-style call) a constant format string; format a variable message with `"%s", msg`. *(check: go vet printf)*

## From `go-concurrency.md`

- **GOCONC-06** Never pass a nil ctx; pass `context.TODO()` while the right one is not yet plumbed through. *(check: staticcheck SA1012)*
- **GOCONC-07** Call the cancel function of `WithCancel`, `WithTimeout` and `WithDeadline` on every path, usually `defer cancel()` right after the call. *(check: go vet lostcancel)*
- **GOCONC-08** Key context values with an unexported key type of your package (`type ctxKey struct{}`), never a built-in type. *(check: staticcheck SA1029)*
- **GOCONC-13** Call `wg.Add` before the `go` statement, never inside the goroutine. *(check: go vet waitgroup, staticcheck SA2000)*
- **GOCONC-15** Never copy a value that contains a `sync` type after first use; use pointer receivers and hold it by pointer. *(check: go vet copylocks)*
- **GOCONC-21** Give `signal.Notify` a buffered channel (size at least 1). *(check: go vet sigchanyzer, staticcheck SA1017)*

## From `go-security.md`

- **GOSEC-05** Give `exec.Command` the program name alone and each argument separately (`exec.Command("git", "log")`), never one string with spaces. *(check: staticcheck SA1005)*
