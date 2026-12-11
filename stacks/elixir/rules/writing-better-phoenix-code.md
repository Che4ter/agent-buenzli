---
paths:
  - "lib/my_app_web/live/**"
---
<!-- stacks/elixir/rules/writing-better-phoenix-code.md · loads on LiveView modules · explanation, not rules: the binding text is the id'd rules each item cites; on any difference the id'd rule wins. Paths use `my_app` as a placeholder; rewrite it to the app name when copying (see `stacks/elixir/rules/README.md`). -->

# Writing better Phoenix/LiveView code: lessons from reviews of an agent-built app

Status: current, 2026-11-29. Distilled from these reviews of an agent-built Phoenix 1.8 / LiveView 1.2 / Ecto 3.14 app:
- a full review in ten passes;
- a guardrail review from six angles: check precision; a measured LiveView inventory; write paths; community rules; an independent review without this rubric; and a consolidation of all of them, which gave 70 unique findings (46 important, 0 critical).

This file explains why; it binds nothing. Each item cites the id'd rules that hold the binding text, and where an item and its rule differ, the rule wins. Each item names the defect it prevents and the check that enforces it, where one exists.

## What Elixir gives you, and what it doesn't

- **Given:** a crash stays local (one LiveView restarts, nothing else breaks), no shared mutable memory, and supervision. That is why nothing was critical.
- **Not given:**
  - correctness of database races between users;
  - retries after lost replies;
  - error values that nobody handles;
  - intent.

  Errors are values, and an ignored value is a silent bug. Elixir 1.20 types catch wrong shapes, not wrong logic.

## LiveView data flow

1. **Streams are the only copy of a list.** Never keep the rows in an assign as well. Never `reset: true` on an event or a tick; insert or delete the rows that changed. *(LV-11, LV-12; StreamRowsInAssigns, StreamResetPlacement)*
2. **No DB reads in `render/1` or `update/2`; a broadcast handler does bounded work per burst.** Load in `mount`/`handle_params`, or in the context, once, and derive the rest from socket data. Whether a broadcast handler may read follows the project's pubsub module: with `pubsub-payload` it does no read (PAY-04); with `pubsub-ping-reread` it re-reads the changed rows through the context (PING-01), coalesced per burst. A per-event read multiplies by the number of open views. *(LV-06, PUB-06, PAY-04, PING-01, PING-03; NoWorkInRender, NoContextReadInUpdate, NoContextCallInComponent, NoReadInBroadcastHandler with the payload module; runtime: query budget per event)*
3. **No polling.** Live data arrives by PubSub. A local tick may only re-derive display state from the socket. *(PUB-01; NoPollingTick, UnmarkedSelfTimer)*
4. **Assign what the template reads, nothing more.**
   - Don't keep the whole event log on a socket. We measured 500 KB per console at 500 events.
   - Don't keep closures in assigns, and don't pass `assigns` wholesale to components (that breaks change tracking).

   *(LV-07, LV-32; NoFunctionInAssigns; socket-size budgets)*
5. **`:key` on every `:for`,** including `<%= for %>` blocks; the key must be unique within the list (a duplicate raises at render): use a row id, never a label or content; when no unique id exists, mark the site (`for-key-ok`; a `<%= for %>` block: `for-ok`) instead of inventing a key. *(LV-18; ForWithoutKey, ForBlockWithoutKey, ratchet)*
6. **Components declare `attr`/`slot`.** Function components don't call contexts. *(LV-19, LV-06)*

## Forms and writes

7. **Every form is a changeset form:** `to_form` with `<.form>`/`<.input>`. Validation lives in the schema changeset, never in the view, so imports and other write paths get the same checks. Never hand-roll a `params`/"touched"/`errors` map. *(LV-20, ECTO-02; ratchet raw_form_tags, SwallowedChangesetError)*
8. **One user action is one context function.** If it needs several writes, they go in one transaction inside the context. The view never sequences writes; a partial failure in the view means a retry creates duplicates. *(FP-10, LV-31; OneWritePerEvent)*
9. **Return every `{:error, %Ecto.Changeset{}}` to the form.** Map every other `{:error, reason}` to its own, true message. "The session has changed meanwhile" is only for a real stale-version conflict. It must not stand in for a length limit, a closed edit window or an outage. *(LV-21; SwallowedChangesetError, planned error-path test coverage)*
10. **Changesets cast only user-editable fields.** Status and system fields change through their own functions with their checks. One example: `changeset` casting `:status` let `update/3` skip `mark_ready`. *(ECTO-01)*
11. **No bang functions and no bare `{:ok, _} =` in `handle_event`.** Another user may have deleted the row a moment ago. Handle `nil` and `{:error, :not_found}`. *(FP-08; BangInEvent)* This is **stricter than LiveView's own guidance**, which accepts crash-and-remount for unexpected races. We choose it because a crash loses unsaved input, on phones especially. Record it as a project decision, not as framework law.
12. **Guard double clicks on writes outside forms.** LiveView already disables a form's submit button until the server replies, and ignores clicks on elements still waiting for a reply. The gap is `phx-click` writes not in a form, and client-side retries: use `phx-disable-with` there, or a request id (item 13). *(LV-24, FP-11; planned check, narrowed)*

## Failure paths: design them, don't discover them

13. **Every low-trust create carries a client request id,** so the same id twice creates one row. Form recovery after a reconnect resends the form, and an id kept only on the socket is lost. *(FP-11)*
14. **Every write from a page that must survive an outage goes through the outage wrapper,** and keeps the user's input on failure.
15. **Side effects come after the commit.** That covers broadcasts, file deletes and timers. Clean up copied files on *every* failure path, including a raise inside the transaction, not only on a returned `{:error, _}`. *(FP-10, PUB-05)*
16. **Refusals that retrying can't fix should not say "try again".**
17. **For every multi-step write, the plan states:** what stays committed if step N fails, which side effect already ran, and what a retry does. A reviewer checks that list. *(TOOL-10, FP-10, FP-11)*

## OTP

18. **Wrappers around `GenServer.call` that a LiveView or a user action calls turn every exit into a tagged error,** not just `:noproc`/`:timeout`. A boot-critical server's wrapper may let the exit crash the caller instead. *(OTP-06, OTP-22; ExitCatchAll)*
19. **`init/1` keeps I/O off the caller's critical path.** Load in `handle_continue`, so `start_link` returns fast and a slow load doesn't block the supervisor. This is not a crash-loop guard: a crash in `handle_continue` restarts just the same. A server that must refuse to boot without its data, where the supervisor should fail, may do the check in `init/1` deliberately, with a marker and a reason. *(OTP-08; NoIoInInit)*
20. **Tests never read fields of a process's private state** (`:sys.get_state(pid).field`, a pattern match on it, `Map.get` on it). Assert observable behaviour instead. The bare `_ = :sys.get_state(pid)` used as a **sync barrier** is fine: the Phoenix usage rules recommend it. It covers one message hop only, so a flow relayed through PubSub, `send_update` or coalescing needs a proper barrier helper that waits on the rendered result or a received message. *(TEST-02, TEST-03; NoStatePeek flags field reads only.)*
21. **No `Process.sleep` in tests.** Wait on a condition or a message. *(TEST-01, TEST-02; NoProcessSleep, NoPrivateWaitHelper)*

## Time, ids, logs

22. **Time that is domain logic is a value the caller can supply in tests.** How a project gets "now" is a house rule; one common choice is one `TimeSource` module for "now" outside pure folds, enforced by NoSystemClock with `# clock-ok: <reason>` for real-time reads. *(ELX-03)*
23. **Parse ids from params with one bounded helper.** An unbounded `Integer.parse` reaches Postgres and returns a 500. *(SEC-10; UnboundedIdParse, advisory)*
24. **Never log tokens, capability URLs or a DB error's `detail`,** which can carry row content. *(FP-15; NoTokenInLog, NoRawErrorInLogger)*

## Tests

0. **Make the one LiveView test warning that only warns fail:** in LiveView 1.2.x, `duplicate_id` and `duplicate_live_component` already raise by default. Only `missing_form_id` defaults to `:warn`, and a warning fails the run only under `--warnings-as-errors`. Set `config :phoenix_live_view, test_warnings: [missing_form_id: :raise]` (a plain `:raise` has the same effect). A form without an id breaks form recovery after a reconnect. (Verified in `phoenix_live_view/test/client_proxy.ex` `default_test_error/1`.) *(TEST-15)*

25. **Test the error paths, not only the happy path:** the mapping from each `{:error, reason}` a context can return to its message is tested once where it lives, and a view test checks that one error reaches the form or the flash. *(TEST-18)*
26. **Assert on behaviour and on elements, not on raw HTML text.** Prefer async tests. Avoid DDL in tests: it forces serial runs. *(TEST-17)*
27. **Every LiveView that subscribes has a test that it ignores another session's events.** *(TEST-19)*

## How to make an agent follow these

Stack-neutral; moved to [core/process/rule-delivery.md](https://github.com/Che4ter/agent-buenzli/blob/main/core/process/rule-delivery.md) (section 3, "Making agents follow the rules").
