---
paths:
  - "lib/my_app/**"
  - "lib/mix/tasks/**"
  - "lib/my_app_web/channels/**"
  - "lib/my_app_web/{presence,telemetry,endpoint}.ex"
---
<!-- stacks/elixir/rules/otp.md · loads on context code, mix tasks, channels, presence/telemetry/endpoint · Paths use `my_app` as a placeholder; rewrite it to the app name when copying (see `stacks/elixir/rules/README.md`). -->

# OTP

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

## When a process

- **OTP-01** A process only for runtime needs: mutable state shared between callers, concurrency, failure isolation, or a resource owner. Never to organise code; pure logic lives in plain modules the process calls.
- **OTP-02** `(policy)` State lives in the database by default; in ETS only when rebuildable and read-hot; in `:persistent_term` only when near-constant.
- **OTP-03** `(policy)` No long-lived process per row unless it owns live state the database cannot hold (an open document, an upload stream).
- **OTP-21** `(policy)` A per-row process (OTP-03) has a `Registry` name, lives under a `DynamicSupervisor` (with `max_children` when load creates children), stops itself when idle, restarts `:temporary` or `:transient`, and its registry and supervisor sit in one restart group (`:one_for_all` or `:rest_for_one`).
- **OTP-04** `GenServer.call`/`cast` to a process only inside its own module's public API.
- **OTP-05** `call` when the caller needs the result or back-pressure; `cast` only for fire-and-forget (it returns `:ok` even when the server does not exist).

## Calls, exits, init

- **OTP-06** `(policy)` A public wrapper around `GenServer.call` documents what a dead or slow server means, and never `catch :exit, _ -> :ok`.
- **OTP-22** `(policy)` A wrapper that a LiveView or a user action calls catches `:exit` and returns a tagged error covering `:noproc`, `:timeout` and `{:shutdown, _}`/`:normal`; a boot-critical server's wrapper may instead let the exit crash the caller. *(check: ExitCatchAll)*
- **OTP-07** `(policy)` Every blocking wait has a chosen bound (`GenServer.call/3` default 5000 ms, `Task.await/2`, `Task.yield/2`). A `GenServer.call`, `Task.await` or `Task.yield` with `:infinity` carries `# infinity-ok: <reason>`; `Task.async_stream` with `timeout: :infinity` is fine when each item is bounded. A caller that catches a call timeout ignores the late `{ref, reply}`. *(check: InfinityNeedsReason)*
- **OTP-08** `(policy)` `init/1` blocks `start_link` and the supervisor. Slow I/O goes to `handle_continue/2`. I/O in `init/1` only when the app must not start without the resource, with `# init-io-ok: <reason>`. A resource that may be absent is retried with a timer, not by crashing. `handle_continue` does not prevent a crash loop: its crash counts against the same restart budget. *(advisory check: NoIoInInit)*

## Tasks

- **OTP-09** Background work runs under a `Task.Supervisor`: `start_child` for fire-and-forget, with `# task-loss-ok: <reason>` saying why loss on restart is acceptable; `async_nolink` + `Task.yield(t, ms) || Task.shutdown(t)` when you need the result but must survive the task's failure. A bare `Task.async` links and must be awaited. Durable work is an Oban job (`modules/oban.md`). *(check: ForbiddenCall on `Task.start`, `spawn*`, `start_child` without marker)*
- **OTP-10** A process that runs `async_nolink` handles both `{ref, result}` (then `Process.demonitor(ref, [:flush])`) and `{:DOWN, ref, :process, _, reason}`.
- **OTP-11** A task or spawned function captures only the fields it needs, never `socket`, `conn` or big structs.

## Naming and supervision

- **OTP-12** Name singletons by module and per-entity processes with `{:via, Registry, {Reg, key}}`; never atoms from ids (UNSAFE-06).
- **OTP-13** Each process sits under the supervisor whose lifetime it shares, after the processes it depends on (Repo, PubSub, Registry); shutdown runs in reverse.
- **OTP-23** A one-off mix task or release script that needs the application starts it in a role that skips the main node's boot recovery, job queues and sweepers (a config value set before the start), or starts only what it needs (`Mix.Task.run("app.config")`, then the repo). *prevents* a maintenance task that resets the running node's in-flight jobs or sweeps its data. *(planned check: TaskStartsFullApp)*
- **OTP-24** A self-scheduled message (`Process.send_after/3`: tick, deadline, idle timer) carries a token (`make_ref/0`) that the process stores per timer key; the handler drops a message whose token is not the stored one. *prevents* acting on a stale timer: `Process.cancel_timer/1` does not remove a message that was already sent. *(review: can a cancelled or replaced timer's message still arrive and act?)*

## ETS and persistent_term

- **OTP-14** An ETS table dies with its owner: create a shared table in a supervised process that lives as long as the data (or set `heir`), never in a LiveView, request or task. Make it `:protected` unless others must write; a `:public` table carries `# ets-ok: <who writes>`. Tables holding secrets are `:private`. *(check: ForbiddenCall; flags `:public` tables only)*
- **OTP-15** `:persistent_term` only for data written at boot or rarely; each `put` site carries `# pterm-ok: <update frequency>` (every update runs a VM-wide GC pass). *(check: ForbiddenCall)*

## Timers and mailboxes

- **OTP-16** Schedule a process's own messages with `Process.send_after/3` (keep the ref, cancel on reschedule), not `:timer.send_*`/`apply_*`; for a repeating tick schedule the next one while handling the current one, so slow handling cannot pile up ticks. *(check: ForbiddenCall)*
- **OTP-17** `(policy)` Handle every expected message shape explicitly. A catch-all `handle_info` logs the message at debug through one shared helper; `on_mount` hooks that pass through with `{:cont, socket}` are exempt. *prevents* swallowed late replies, `:DOWN` messages and mistyped broadcasts. *(check: HandleInfoCatchAllViaHelper)*
- **OTP-18** `(policy)` A process that can receive faster than it handles applies back-pressure: `call`, coalescing, or shedding on `message_queue_len`. *(review: what happens to this mailbox at ten times the expected message rate?)*
- **OTP-19** `:sys.get_state/1` and `:sys.replace_state/2` never in runtime code. *(check: ForbiddenCall)*
- **OTP-20** `(policy)` No process dictionary in runtime code outside OTP and library conventions (`"$"` keys such as `:"$callers"`, Logger metadata); pass values as arguments. A value put there is lost in every task the call starts. *(check: ForbiddenCall)*

PubSub: `pubsub.md`.
