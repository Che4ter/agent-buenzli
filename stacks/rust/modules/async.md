---
paths:
  - "**/src/**/*.rs"
---
<!-- stacks/rust/modules/async.md · loads on every Rust file below src/ (opt-in) · results and error types: rust-errors.md -->

# Async code

**Use when:** the project has async code. The rules hold for any runtime; the names are those of tokio. A path cannot tell whether a crate is async, so the file loads on every source file.

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

- **RSASYNC-01** Async code calls no blocking API (`std::fs`, `std::thread::sleep`, a std channel's `recv`): it uses the async form or the runtime's blocking pool; long computation leaves the task, or yields about every 10 to 100 µs. The same holds for a GUI's event handler (iced `update`, a GTK signal), which is not async code.
- **RSASYNC-18** `(policy)` Apply an answer only while its request is still the latest for the same target (one request number per target, never reused while an old answer can arrive, so the counter outlives the state it fills; a key alone misses two requests for the same thing): it can arrive after a newer one, after the user has left, even after `abort()`. A failed write is reported all the same. *(test: two answers in the wrong order)*
- **RSASYNC-02** Await every `JoinHandle` whose result matters and turn its `JoinError` (panic or cancellation) into the caller's error; never `.await.unwrap()`. *(check: clippy unwrap_used, second half)*
- **RSASYNC-03** Every await on an outside party, the user aside, has a deadline (`tokio::time::timeout`, or the client's own `.timeout(…)` or `.read_timeout(…)`); a timeout cannot stop a future that never yields.
- **RSASYNC-04** Every spawned task has an owner that awaits or aborts it at shutdown (a kept `JoinHandle`, a `JoinSet`, a `TaskTracker`); a detached task has a comment that says what ends it. Every way out of the program is a shutdown, a GUI's exit call too: a started series of writes is finished or reported first.
- **RSASYNC-05** After writing to a `tokio::fs::File` call `flush().await` and handle its error before the file is dropped, synced or renamed: `write_all` returns before the data is written.
- **RSASYNC-06** Treat every `.await` as a point where the future may be dropped (a `select!`, a timeout, an abort): steps that belong together are not split by one, or run in a spawned task the caller awaits.
- **RSASYNC-07** Every future in a looping `tokio::select!` branch is documented as cancellation-safe (tokio's `select!` list or the method's own "Cancel safety" section), or a comment says why dropping it loses nothing.
- **RSASYNC-08** Bound the number of tasks or operations in flight that an unbounded input starts (a `Semaphore`, a capped `JoinSet`, a buffered stream).
- **RSASYNC-09** Never call `block_on` inside async code: it panics within a task. A plain thread or a `spawn_blocking` closure may call `Handle::block_on`.
- **RSASYNC-10** `spawn_blocking` (also under `tokio::fs` and `tokio::io::stdin`) is for blocking work that ends: a started call cannot be aborted, and shutdown waits for it without a limit. A loop that lives as long as the program, or a call that may never return (a dead network drive, an open prompt), runs on its own `std::thread`, or the program ends with `Runtime::shutdown_timeout`.
- **RSASYNC-11** Guard plain data with `std::sync::Mutex` and short sections; take `tokio::sync::Mutex` only when the guard must live across an `.await`.
- **RSASYNC-12** A thread sends to async code over a tokio channel (`send` on an unbounded one, `blocking_send` on a bounded one); async code never polls a std channel with `try_recv` and a sleep.
- **RSASYNC-13** A library enables only the tokio features it uses; `features = ["full"]` stands only in a binary crate.
- **RSASYNC-14** Test timers with paused time (`#[tokio::test(start_paused = true)]`; tokio's `test-util` only under `[dev-dependencies]`), never with `std::thread::sleep`; not where a test waits for a real socket or thread: the clock jumps to the next deadline at once.
- **RSASYNC-15** Channels have a capacity; an unbounded one stands only where the sender cannot wait, with a comment, or the reason of its `#[expect]`, that says what bounds the producer. *(planned check: clippy disallowed_methods with `tokio::sync::mpsc::unbounded_channel`)*
- **RSASYNC-16** Hold no `tracing` span guard (`enter`, `entered`) across an `.await`; use `#[tracing::instrument]` or `.instrument(span)`. *(planned check: clippy await_holding_invalid_type, with both guards in `clippy.toml`)*
- **RSASYNC-17** The future of a public `async fn` is `Send`, and one with large state is boxed or keeps large values out of the part that spans an `.await`. *(check: clippy large_futures; RS-38 for `Send`)*
