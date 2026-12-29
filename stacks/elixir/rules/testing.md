---
paths:
  - "test/**"
  - "config/test.exs"
---
<!-- stacks/elixir/rules/testing.md · loads on test/**, config/test.exs -->

# Testing

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

## Processes and waiting

- **TEST-01** No `Process.sleep/1` (except `sleep(:infinity)`, which parks a process and waits for nothing), no `Process.alive?/1`, no real-time wait or TTL wait. Wait for a process to finish with `Process.monitor/1` and `assert_receive {:DOWN, ^ref, :process, ^pid, _}`. Never raise a timeout to make a test pass. *(checks: NoProcessSleep, NoAliveAssert)*
- **TEST-02** Sync on the outcome, not on time. A bare `_ = :sys.get_state(pid)` is a barrier for one message hop only. A flow relayed through PubSub, `send_update`, a second process or coalescing waits on the result: `assert_receive`, the project's barrier helper, or `render_async/2` for `assign_async`/`start_async`/`stream_async`. *(checks: NoPrivateWaitHelper, NoBareGetStateSyncInTests)*
- **TEST-03** Never read fields of another process's state (`:sys.get_state(pid).field`, a match or `Map.get` on it); assert observable behaviour. *(check: NoStatePeek)*
- **TEST-04** Start processes with `start_supervised!/1`. `on_exit/2` runs in a separate process after the test process exited: do not use its sandbox connection, `self()` or mailbox there; wait for supervised children there with a monitor and `assert_receive` inside the `on_exit` function.
- **TEST-05** Use `assert_received`/`refute_received` when the message must already be in the mailbox; `refute_receive` (which waits) only for "nothing arrives later" and only on a topic the test owns. On a shared topic, filter received messages by the ids the test created.
- **TEST-25** A test that asserts something did not happen (`refute_receive`, `refute_received`, no row, no call) first proves that its observation works: it subscribes or attaches before acting, and the same test, or one next to it, asserts the positive case through the same channel. *prevents* a test that passes because it observes nothing. *(review: would this refute fail if the code did the forbidden thing?)*
- **TEST-20** A test of coalescing or batching suspends the receiver with `:sys.suspend(pid)` (for a LiveView `view.pid`), sends the burst, calls `:sys.resume(pid)`, then asserts (`render(view)`). Nothing calls the suspended process synchronously before `:sys.resume/1` (TEST-02). *prevents* a test that races the scheduler: the receiver can drain an empty mailbox between two sends. *(test: passes `--repeat-until-failure 100` and fails with the coalescing reverted)*
- **TEST-31** A test that a process dies with its owner monitors the dependent process, then stops the owner with `GenServer.stop(owner, {:shutdown, reason})` and waits with `assert_receive {:DOWN, ^ref, :process, ^pid, {:shutdown, ^reason}}` (TEST-01); an owner under `start_supervised!/2` gets `restart: :temporary`, and the test traps exits only when it is linked to the owner itself. Never stop the owner with `:normal` (a linked process that does not trap exits ignores it), and never with `Process.exit(owner, :kill)` or `stop_supervised!/1` while an owner that does not trap exits may be in a database call (it dies mid-query and the sandbox ends the test's connection: "client … exited"). The `{:shutdown, ^reason}` pattern holds only for a dependent that does not trap exits (one that traps and stops itself picks its own reason: match `_`), and `GenServer.stop/3` waits for the owner's current callback (default timeout `:infinity`). *prevents* a test that passes without the behaviour, and later queries failing because a killed client took the sandbox connection with it. *(review: is the dependent process monitored before the stop, and can the owner be in a query when it is stopped?)*

## Browser behaviour

- **TEST-26** Behaviour that depends on event timing, `UIEvent.detail` (click count), focus movement or the text selection is tested in a real browser with real input events (Playwright's `mouse.down`/`mouse.up` with `clickCount`, `dblclick`, keyboard), not with synthetic or mocked events; synthetic events in a JS unit-test DOM or in LiveViewTest (which runs no JS) do not reproduce selection, focus order or click timing. *prevents* a fix proven against assumptions about the browser that the browser does not keep (the word already selected when the second click arrives, `detail` of the second click, a selection that survives a focus move). *(review: is each timing or selection assumption exercised with real mouse events?)*
- **TEST-27** In an `async: true` module, a `refute` on captured log text names something unique to the test (an interpolated value, a module name, a test-specific marker), never a generic literal such as "error". *prevents* refutes that pass or fail by accident: with `async: true`, `capture_log/2` can also capture lines of tests running at the same time. *(check: GenericLogRefuteInAsync, advisory)*
- **TEST-28** The test run's `max_cases` never exceeds the Repo pool size of the test configuration. *prevents* tests waiting out the checkout queue under load and failing at random.

## Config and logs

- **TEST-06** No `Application.put_env` in tests; pass roots, settings and collaborators as arguments. *(check: NoApplicationPutEnvInTests; exempt: a module tagged with a configured `@moduletag` such as `:integration`, `test/test_helper.exs`, the undo of a put inside `on_exit` or `after`, and a site marked `# app-env-ok: <reason>`)*
- **TEST-07** `(policy)` Capture expected error logs with `capture_log/2` (or `@tag :capture_log`) and assert on them; a run prints no expected errors.
- **TEST-08** `(policy)` `parameterize:` may be used when a whole module repeats over configurations; a `for` loop stays the default for variants.
- **TEST-22** A test or helper that traces calls uses its own trace session (`:trace.session_create/3`, `:trace.function/4` with `call_count`, OTP 27+) and stays async, counting only calls its own processes make (a `call_count` counts every process's calls, so trace a function only this test calls, or trace with a process filter); one that changes state no session isolates (the legacy `:erlang.trace_pattern/3`, which acts on the node's single static session) runs in an `async: false` module tagged as an integration test, with a comment naming the global resource. *prevents* concurrent tests switching each other's trace patterns off. *(review: does an async module touch VM-wide state?)*
- **TEST-23** `(policy)` Fixtures take "today" from one helper in the app's time zone (ELX-03), never `Date.utc_today/0` where the code under test computes dates in a local zone. *prevents* failures in the hours when the UTC date and the local date differ (on New Year's Eve the local "this year" is not the UTC one). *(review: does a fixture or test call `Date.utc_today/0`?)*
- **TEST-24** Every `.ex` or `.exs` file under `test/` that is not a test, not a `*_helper.exs` and not under `elixirc_paths` (data files, ratchet baselines) matches `test_ignore_filters` in `mix.exs`. *prevents* the `mix test` warning for files that match neither `test_load_filters` nor `test_ignore_filters`, which a warning-free gate treats as a failure. *(review: does a new `.ex` or `.exs` under `test/` need an ignore entry?)*

## Ecto sandbox

- **TEST-09** `Sandbox.allow/3` a process that is not in the test's `$callers` (a named server, a supervisor's child) before it queries; tasks are found through `$callers`, but a `start_supervised!` child needs `Sandbox.allow/3` too unless its `start_link` forwards `$callers`.
- **TEST-10** Deferred constraints are not checked in a sandbox test (it rolls back); a test of one runs `SET CONSTRAINTS ALL IMMEDIATE` at its end.
- **TEST-11** `Repo.in_transaction?/0` ignores the sandbox's own transaction; do not use it to prove "this runs in a transaction" unless the code opened one.
- **TEST-12** Count queries with the project's query-counter helper, never a bare telemetry handler; an N+1 test asserts the count does not grow with N.
- **TEST-32** `(policy)` Test modules are `async: true` unless they change global state or use a database that cannot run concurrent sandbox tests (only PostgreSQL can). Avoid DDL in tests: a schema change locks its table until the sandbox transaction ends, so such a module runs `async: false`.
- **TEST-33** Invented structs beside rows of the test database carry ids that no sequence reaches, or the test inserts them. *prevents* a new row in a fresh database that gets the id of an invented one.

## Oban

TEST-13 and TEST-14 (Oban worker tests) live in the opt-in module `oban.md`.

## LiveViewTest

- **TEST-15** `(policy)` `config :phoenix_live_view, :test_warnings, missing_form_id: :raise`. Duplicate ids and duplicate LiveComponents already raise by default. *(config line + guard test)*
- **TEST-16** Fill forms through `form(view, selector, data)` with `render_change/1`/`render_submit/1`; `form/3` raises on a field the markup lacks. A test `form/3` cannot express (a hostile payload, a form not in the markup, a hidden input it refuses) carries `# raw-event-ok: <reason>`. *(check: RenderSubmitWithValues, ratchet)*
- **TEST-17** Assert on elements by DOM id with `has_element?/2,3` and `element/2,3`, not on raw HTML text; LiveView tests check wiring only (it renders, the event reaches the context, the key element appears).
- **TEST-18** The mapping from an error to its message is tested once where it lives; a view test checks that one error reaches the form or the flash.
- **TEST-19** Every LiveView that subscribes has a test that it ignores another scope's events: send the foreign event, wait on the barrier, assert the DOM is unchanged.
- **TEST-30** Before a change makes a LiveView react to fewer messages (a relevance filter, a subscription split, a memoised derive), every data source the view renders has a test that writes it through another screen or context and asserts this view re-renders it, red against a deliberately wrong routing; a routing table is tested against the views' reads, never derived from event names. *prevents* live updates that stop silently because the broad re-render had covered them by accident.
- **TEST-21** A fix for a read-then-write race is pinned by a context-level test; a LiveView test whose broadcast is delivered before `render_submit/2` never sees stale assigns, so it passes with the fix reverted. *(review: would this test fail with the fix reverted?)*
