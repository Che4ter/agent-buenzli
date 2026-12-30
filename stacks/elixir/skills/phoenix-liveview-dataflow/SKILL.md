---
name: phoenix-liveview-dataflow
description: >-
  Use when writing or reviewing Phoenix LiveView modules, LiveComponents, function components or forms.
  Covers broadcast data flow, bounded handlers, render purity, streams, event writes, changeset forms,
  and the self-review checklist.
---

# Phoenix LiveView data flow

Each rule names the check that enforces it, where one exists in the `:buenzli_elixir` package ([stacks/elixir/checks/](https://github.com/Che4ter/agent-buenzli/tree/main/stacks/elixir/checks) of agent-buenzli); a check is only active when the project enabled it in its Credo config. The checks are the contract; this text is the why. Rule ids (`LV-`, `PUB-`, ...) point into the project's `.claude/rules/` copies of the stack rules.

- Views get data by broadcast, never by polling; a timer only re-derives display (PUB-01; NoPollingTick, UnmarkedSelfTimer: `# tick-ok:`/`# debounce-ok:`/`# expiry-ok: <reason>` on the line).
- A broadcast handler does bounded work per burst and coalesces bursts (PUB-06); whether it may read follows the project's pubsub module: with `pubsub-payload` it does no read and applies the payload (PAY-04; NoReadInBroadcastHandler (advisory)), with `pubsub-ping-reread` it re-reads the changed rows through the context with its own scope (PING-01; a query-count test per ping).
- `render/1` and function components only format assigns: no context calls, folds or clock reads (LV-06; NoWorkInRender (advisory), NoContextCallInComponent (advisory)).
- Growing lists are streams. Keep ids/counts/versions, never the rows (LV-11; StreamRowsInAssigns, advisory). Re-insert the one changed row; `reset: true` only when filter, screen or selection changes (LV-12; StreamResetPlacement (advisory), `Buenzli.LiveAssert` stream-diff test).
- Changing tag and component comprehensions get `:key`; the key must be unique within the list (a duplicate raises at render): use a row id, never a label or content; when no unique id exists, mark the site (`for-key-ok`) instead of inventing a key (LV-18; ForWithoutKey, ratchet `for_without_key`). Slot comprehensions have no `:key` support. Components declare attrs and slots, with defaults on optional component attrs (LV-19; ComponentWithoutAttrs, ratchet); pass named attrs, never `{assigns}`, `@streams`, closures or template locals (LV-07; NoFunctionInAssigns, NoAssignsAsValue).
- Forms: `to_form(changeset)` + `<.form id phx-change>` + `<.input field>`; the changeset is the only validator; on `{:error, %Ecto.Changeset{}}` assign `to_form(cs, action: :validate)` (LV-20, LV-21; SwallowedChangesetError (advisory), ratchet `raw_form_tags`). Details: `.claude/rules/liveview.md`, "Forms and writes".
- One user action = one context write in one `Repo.transact/2` (LV-31, FP-10; OneWritePerEvent). `with`: happy path only, no catch-all else on a write (FP-03; CatchAllElse, NoCatchAllWithElse (advisory)).
- Normalise (trim, blank -> nil) in the changeset, never in a view (ECTO-02; ForbiddenLocalHelper, ratchet `blank_to_nil_defs`).
- Time that is domain logic is a value the caller can supply in tests; how the project gets "now" is a house rule (ELX-03). Where the project enabled NoSystemClock, read "now" through its clock module and mark a real-time read with `# clock-ok: <reason>`.
- GenServer: `init/1` does no slow IO (OTP-08; NoIoInInit); call wrappers on user paths turn every exit into a tagged error (OTP-22; ExitCatchAll). A LiveComponent's `update/2` does not read (LV-46; NoContextReadInUpdate (advisory)). When you guard `update/2`, re-derive the clock values on every update, or give them their own tick: a guard on a key change also freezes the `now`/`today` the component derived in the same load.
- Low-trust surfaces: every `on_mount` branch attaches the fail-closed event hook (LowTrustEventGate); helper writes re-check the actor (HelperWriteRecheck); controller params are guarded with `is_binary` (ControllerParamGuards); ids parse through one bounded helper (SEC-10, WEB-23; UnboundedIdParse, advisory); no `Exception.message`/`inspect` of DB errors or tokens in logs (FP-15; NoRawErrorInLogger, NoRawErrorNearLogger, NoTokenInLog (advisory)).
- Tests: no `Process.sleep` (TEST-01; NoProcessSleep), no private wait helpers (TEST-02; NoPrivateWaitHelper), no `:sys.get_state` field peeks (TEST-03; NoStatePeek).
- Messages are copied: a view keeps derived values, never the event log (LV-32; `Buenzli.LiveAssert.socket_size/1` budget).
- Type warnings are bugs: fix the code; never silence them with `_ =` or a guard (ELX-01; `mix compile --warnings-as-errors`).
- Failure paths: for each multi-step change ask what is committed when step N fails, and what a retry after `{:error, :timeout}` does (FP-10, FP-11). Review-only.
- Start from the generator and the reference modules your plan names (`mix buenzli.gen.live_list`, with `--edit PATH` for rows edited in place, `mix buenzli.gen.form`, `mix buenzli.gen.context_write`; LV-34). The views call the context with the scope first: the form the functions LV-34 lists, the list `list_<name>(scope)` and `subscribe_<name>(scope)`. When one is missing, add it with the scope first, never without (SEC-01, SEC-02). Copy the shape of the reference module, not of nearby code.
- Before commit: `mix credo --strict <changed files>` is clean, and for every changed LiveView or component the checklist below (and in `.claude/rules/review.md`) holds.
- A marker (`# <kind>-ok: <reason>`) needs a real reason; a bare marker does not exempt. Existing sites sit in the baseline `config/buenzli_baseline.exs`; a count there only falls (`mix buenzli.credo_baseline`).

## Plan pre-flight for changes across screens or roles

Open the closest project reference module before writing the plan. In the affected task, record which LiveView owns the route and events for each role, where actor checks happen, which context owns reads and writes, and which named inputs shared components receive (LV-42). Follow the reference for the same responsibility and give a reason for any different boundary. The plan reviewer verifies those choices against the code before implementation.

At review, trace one changed interaction from its event through authorization and persistence to the visible update, including any broadcast (LV-43). If persistence can succeed before an error reaches the caller, trace what the retry does with the same request ID (FP-11). A path whose work may grow per row gets a query-count test with the project's query-counter helper (TEST-12).

## LiveView self-review checklist

Walk it before every commit for each changed LiveView, LiveComponent or component module, and as the reviewer's worksheet. Adapted from the j-morgan6 LiveView checklist (MIT; attribution: <https://github.com/Che4ter/agent-buenzli/blob/main/THIRD-PARTY-NOTICES.md>). A line with a check is enforced where the project enabled it; the others are review-only.

Mount and params
- [ ] Every assign the template reads is set in `mount/3` or `handle_params/3`; URL state lives in `handle_params/3`.
- [ ] Subscriptions and timers run only when connected. Subscribe once per topic in mount or behind a guard in `handle_params/3` when the topic depends on the URL (PUB-02).
- [ ] Slow or optional data uses `assign_async`/`start_async`/`stream_async`, capturing plain values, never the socket.
- [ ] A LiveComponent's `update/2` only assigns; loads go to `assign_new` or the parent (NoContextReadInUpdate (advisory)).

Data flow
- [ ] Live data arrives by broadcast; no timer re-reads the server or the database (NoPollingTick, UnmarkedSelfTimer).
- [ ] Every self-timer line says why: `# tick-ok:`, `# debounce-ok:` or `# expiry-ok: <reason>`.
- [ ] A broadcast handler does bounded work per burst and coalesces bursts (PUB-06); it reads only if the project's pubsub module says so: payload module no read (PAY-04, NoReadInBroadcastHandler (advisory)), ping-reread module re-read through the context (PING-01, query-count test).
- [ ] The view keeps derived values, never the event log or a payload copy (socket_size budget).

Streams
- [ ] Growing lists are streams; the container has `phx-update="stream"` and an id; each child `id={id}` (stream_templates_test).
- [ ] No rows (or a copy of them) in another assign; keep ids, counts or a version (StreamRowsInAssigns, advisory).
- [ ] A broadcast or toggle re-inserts or deletes the one changed row; `reset: true` only on filter, screen or selection change (StreamResetPlacement (advisory), LiveAssert stream-diff test).
- [ ] A row whose rendering depends on a changed assign is `stream_insert`ed again.
- [ ] Never `Enum`/`length` over `@streams`.

Templates
- [ ] `render/1` and function components only format assigns: no context calls, folds or clock reads (NoWorkInRender (advisory), NoContextCallInComponent (advisory)).
- [ ] Function components declare attrs and slots. Optional component attrs declare their defaults (LV-19; ComponentWithoutAttrs).
- [ ] Changing tag and component comprehensions have `:key`: unique row id, never a label or content; mark when none exists. Slot comprehensions have no `:key` support (LV-18; ForWithoutKey). A block `for` cannot carry `:key`: use `:for` or mark `for-ok` (LV-47; ForBlockWithoutKey).
- [ ] Named attrs only: no `{assigns}`, `streams={@streams}`, closures or template locals (template_assigns_test, NoFunctionInAssigns).
- [ ] The project's shared components are reused, no copied markup.
- [ ] Browser-owned open state stays with the browser across patches (LV-28). Modal cleanup restores focus for every close path (LV-35).
- [ ] Real browser input covers behavior that depends on timing, click count, focus or selection (TEST-26, JS-14).

Events and writes
- [ ] One write call per user action, into one context function in one `Repo.transact/2` (OneWritePerEvent).
- [ ] Forms use `to_form` + `<.form id phx-change phx-submit>` + `<.input field>`; changeset errors go back to the form (SwallowedChangesetError (advisory); LV-20, LV-21 in `.claude/rules/liveview.md`).
- [ ] Every context call and `subscribe_*` passes `current_scope` first; no variant without the scope exists beside it (SEC-01, SEC-02, PUB-03).
- [ ] `with` covers the happy path only; each step returns a named reason; no catch-all else (CatchAllElse, NoCatchAllWithElse (advisory)).
- [ ] Expected failures (invalid, not allowed, stale, outage: FP-19, timeout) get a message, never a crash, and the input stays (FP-08).
- [ ] Low-trust views re-check the actor on every write; ids parse through one bounded helper (LowTrustEventGate, HelperWriteRecheck, UnboundedIdParse (advisory), fuzz tests).

Failure paths
- [ ] For each multi-step change: what is committed when step N fails, which side effect already ran, and what a retry after `{:error, :timeout}` does.
