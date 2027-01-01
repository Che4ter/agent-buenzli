---
paths:
  - "docs/**/specs/*.md"
  - "docs/**/plans/*.md"
---
<!-- stacks/elixir/rules/review.md · loads on specs and plans; read it before a review (digest, "For X read Y") · the review entry point, where to look for finding candidates and the LiveView self-review checklist; no rule lines: the Credo checks of `:buenzli_elixir` are chosen per project, so every rule stays on the files it governs -->

# Review

At a review, read the digest, then the rule files that the paths of the diff load (`liveview.md` for `lib/*_web/**`, `otp.md` and `ecto.md` for contexts, and so on). A rule line that names a check *(check: …)* is reported only where the project turned that check on in its Credo config; the review reads the rest, and the reason of each marker (`# <kind>-ok: <reason>`) a check accepted.

## Finding candidates

Where to look; the core rule decides.

- STRUCT-05: run the unused-code check in `MIX_ENV=dev`; in `test`, a caller in `test/support` counts as a use. A `defdelegate` makes its target look used: check who calls the delegate.
- STRUCT-06: look at every numeric module attribute, not only at names that sound like a cap.
- SUPPLY-01: `mix tailwind.install`, with or without `--if-missing`, runs the binary that is there before it installs and checks no hash of its download (tailwind 0.5.2). `mix esbuild.install` checks its download (registry signature and SHA-512); with `--if-missing` it runs the binary that is there and keeps it unchecked when the version matches (esbuild 0.10.1). A CI job that restores a cached binary checks its hash before the task.

## Self-review checklist

Walk it before every commit for each changed LiveView, LiveComponent or component module, and as the reviewer's worksheet. A line with a check is enforced where the project enabled it; the others are review-only.

Mount and params
- [ ] Every assign the template reads is set in `mount/3` or `handle_params/3`; URL state lives in `handle_params/3` (LV-01, LV-26).
- [ ] Subscriptions and timers run only when connected. Subscribe once per topic in mount or behind a guard in `handle_params/3` when the topic depends on the URL (PUB-02).
- [ ] Slow or optional data uses `assign_async`/`start_async`/`stream_async`, capturing plain values, never the socket (LV-03).
- [ ] A LiveComponent's `update/2` only assigns; loads go to `assign_new` or the parent (LV-46). *(check: NoContextReadInUpdate (advisory))*
- [ ] Every `start_async` name has a `handle_async` clause for `{:exit, reason}` (LV-05). *(check: HandleAsyncWithoutExit)*

Data flow
- [ ] Live data arrives by broadcast; no timer re-reads the server or the database (PUB-01). *(checks: NoPollingTick, UnmarkedSelfTimer)*
- [ ] Every self-timer line says why: `# tick-ok:`, `# debounce-ok:` or `# expiry-ok: <reason>`.
- [ ] A broadcast handler does bounded work per burst and coalesces bursts (PUB-06); whether it may read follows the project's pubsub module: `pubsub-payload` = no read (PAY-04), `pubsub-ping-reread` = re-read through the context (PING-01). *(a query-count test)*
- [ ] The view keeps derived values, never the event log or a payload copy (LV-32).

Streams
- [ ] Growing lists are streams; the container has `phx-update="stream"` and an id; each child `id={id}` (LV-13, LV-33).
- [ ] No rows, or a copy of them, in another assign (LV-11). *(check: StreamRowsInAssigns, advisory)*
- [ ] A broadcast or toggle re-inserts or deletes the one changed row; `reset: true` only on filter, screen or selection change (LV-12). *(check: StreamResetPlacement, advisory)*
- [ ] Never `Enum`/`length` over `@streams`.

Templates
- [ ] `render/1` and function components only format assigns: no context calls, folds or clock reads (LV-06). *(checks: NoWorkInRender (advisory), NoContextCallInComponent (advisory))*
- [ ] Function components declare attrs and slots, with defaults on optional component attrs (LV-19). Changing tag and component comprehensions have `:key`; the key must be unique within the list (a duplicate raises at render): use a row id, never a label or content; when no unique id exists, mark the site (`for-key-ok`) instead of inventing a key. Slot comprehensions have no `:key` support (LV-18). A block `for` cannot carry `:key`: use `:for` or mark `for-ok` (LV-47).
- [ ] Named attrs only: no `{assigns}`, `streams={@streams}`, closures or template locals (LV-07, LV-09). *(check: NoFunctionInAssigns)*
- [ ] Shared house components are reused; no copied markup.

Events and writes
- [ ] One write call per user action, in one transaction (LV-31, FP-10). *(check: OneWritePerEvent)*
- [ ] Forms follow LV-20 (new ones from the generator, LV-34); changeset errors go back to the form (LV-21); a pick is in an input before the server answers (LV-48).
- [ ] Every context call and `subscribe_*` passes `current_scope` first; no variant without the scope exists beside it (SEC-01, SEC-02, PUB-03).
- [ ] `with` covers the happy path only; each step returns a named reason; no catch-all `else` on a write (FP-03). *(checks: NoCatchAllWithElse (advisory), CatchAllElse)*
- [ ] Expected failures (invalid, not allowed, stale, outage: FP-19, timeout) get a message, never a crash, and the input stays (FP-08).
- [ ] Low-trust views re-check the actor on every write; ids parse through one bounded helper (WEB-01, SEC-10, WEB-23). *(checks: LowTrustEventGate, HelperWriteRecheck, UnboundedIdParse (advisory))*

Failure paths
- [ ] For each multi-step change: what is committed when step N fails, which side effect already ran, and what a retry after `{:error, :timeout}` does (TOOL-10, FP-10, FP-11).

Tests
- [ ] A test waits and proves with messages, monitors and calls, never `Process.alive?/1` (TEST-01). *(check: NoAliveAssert)*
- [ ] In an `async: true` module, a `refute` on captured log text names something unique to the test, not a generic word (TEST-27). *(check: GenericLogRefuteInAsync (advisory))*

Some wording of the checklist is adapted from the `elixir-phoenix-guide` skills by j-morgan6 under the MIT licence (Copyright (c) 2026 Joseph Morgan; the LiveView checklist; full notice: [THIRD-PARTY-NOTICES.md](https://github.com/Che4ter/agent-buenzli/blob/main/THIRD-PARTY-NOTICES.md)).
