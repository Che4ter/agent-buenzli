---
paths:
  - "/*.go"
  - "**/internal/**/*.go"
  - "**/cmd/**/*.go"
  - "**/pkg/**/*.go"
code: true
---
<!-- stacks/go/rules/concurrency.md · loads on the code paths (root package, internal/, cmd/, pkg/) · timing in tests: go-testing.md -->

# Context and concurrency

## Context

- **GOCONC-01** Take `ctx context.Context` as the first parameter of every function that waits on something outside it (a child process, the network, a lock or channel others hold) or starts work; a function that only reads local files may omit it (`os` takes no ctx). *(review: does this function wait on anything without a ctx?)*
- **GOCONC-02** Pass the received ctx to every blocking call, child process (`exec.CommandContext`) and request (`http.NewRequestWithContext`); a function that blocks never drops it as `_` (an implementation of a shared signature that does not block may).
- **GOCONC-03** Bound a call with `context.WithTimeout(ctx, d)`, so the bound reaches every call below through the ctx; a duration parameter beside the ctx is applied only that way, never as a clock of its own.
- **GOCONC-04** Call `context.Background()` only in `main`, initialisation and at the top of an incoming request, and use `t.Context()` in tests (Go 1.24); everywhere else use the ctx you received. Work that must outlive the caller's cancellation (processing after a disconnect, cleanup after shutdown) uses `context.WithoutCancel(ctx)` with its own timeout, never `Background()`; an implementation of an interface with no ctx (`io.Reader`) uses `context.TODO()` with a comment naming the interface.
- **GOCONC-05** Never store a caller's ctx in a struct field; pass it to each method that needs it. An object that starts goroutines may keep the ctx and cancel it derives with `context.WithCancel` from the ctx its constructor or `Start` received, only to stop those goroutines; its other methods use the ctx they receive.
- **GOCONC-06** Never pass a nil ctx; pass `context.TODO()` while the right one is not yet plumbed through. *(check: staticcheck SA1012)*
- **GOCONC-07** Call the cancel function of `WithCancel`, `WithTimeout` and `WithDeadline` on every path, usually `defer cancel()` right after the call. *(check: go vet lostcancel)*
- **GOCONC-08** Key context values with an unexported key type of your package (`type ctxKey struct{}`), never a built-in type. *(check: staticcheck SA1029)*
- **GOCONC-09** Put only request-scoped data in context values, never optional parameters or dependencies. *(review: would this value be clearer as a parameter?)*

## Goroutines

- **GOCONC-10** Give every goroutine an owner that knows when and how it exits and waits for it; no goroutine stays blocked forever. A goroutine that lives as long as the process is started from `main` (never from `init` or a library call) and stops with the process ctx. *(review: who waits for this goroutine, and what makes it return?)*
- **GOCONC-11** Write synchronous APIs and let the caller add concurrency; an implementation of an interface declared elsewhere (a framework's or another package's) that prescribes a channel or a callback follows the interface.
- **GOCONC-12** Fan out work that can fail with `errgroup.WithContext` (`golang.org/x/sync`; `SetLimit` for a bound), or, in a module that takes no dependency, `sync.WaitGroup` with a ctx cancelled on the first error and `errors.Join`; other fan-out with `sync.WaitGroup.Go` from Go 1.25 (before: `wg.Add` and `go`).
- **GOCONC-13** Call `wg.Add` before the `go` statement, never inside the goroutine. *(check: go vet waitgroup, staticcheck SA2000)*
- **GOCONC-14** Guard data shared between goroutines with a mutex, a channel or `sync/atomic`; one-time initialisation uses `sync.Once` (or `sync.OnceValue`), never a checked flag. *(check: go test -race)*
- **GOCONC-15** Never copy a value that contains a `sync` type after first use; use pointer receivers and hold it by pointer. *(check: go vet copylocks)*
- **GOCONC-16** Declare the direction of channel parameters and results (`<-chan T`, `chan<- T`).
- **GOCONC-17** Close an outbound channel in its producer when done; a stage that stops early unblocks its senders through a done channel or the ctx.
- **GOCONC-18** Use `time.NewTicker` with `defer t.Stop()` when the ticker must stop or be reset; otherwise `time.Tick` is fine in a module with `go 1.23` or later (the collector reclaims unreferenced tickers).
- **GOCONC-19** Move a loop body that needs `defer` per iteration into its own function (a `defer` in a loop runs only when the function returns). *(review: does a loop defer a close or unlock per iteration? staticcheck SA9001 reports only a `range` over a channel)*
- **GOCONC-20** In a module with `go 1.22` or later, use the loop variable directly in closures; never copy it (`v := v`).
- **GOCONC-21** Give `signal.Notify` a buffered channel (size at least 1). *(check: go vet sigchanyzer, staticcheck SA1017)*
