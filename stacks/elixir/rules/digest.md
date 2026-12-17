<!-- stacks/elixir/rules/digest.md · always loaded (no paths:) · the short list of the rules that matter most; each line cites the rule ids that hold the detail. Lines naming a module rule apply when the project takes that module. -->

# Rules digest

1. Web code reaches data only through context functions that take `current_scope` first; never `Repo` in web; contexts own authorization, transactions and lock order. (SEC-01)
2. Every load by id and every write is authorized in the context; a hidden control is not authorization; forbidden looks like not found. (SEC-02, SEC-03)
3. No unsafe API unless there is no other way, then `# unsafe-ok: <category>: <reason>`; raw SQL only with a strong reason; a SQL string that is not a literal, never. (UNSAFE-01, UNSAFE-03)
4. Never build an atom, file path, redirect target or outbound URL from input; map through an allow-list or a guarded helper. (UNSAFE-06, UNSAFE-11, UNSAFE-12, UNSAFE-13)
5. A context function that can fail returns `{:ok, value}`, `:ok` or `{:error, reason}`, and its `@spec` lists every error; raise only for bugs. (FP-01)
6. One user action = one context call = one transaction: `Repo.transact/2`, never a new `Repo.transaction/2`, never nested. (FP-10, ECTO-11, ECTO-13)
7. Broadcasts, files, HTTP and mail happen after commit; an Oban job is inserted inside the transaction. (FP-10, OBAN-01)
8. Uniqueness, FK and value rules are database constraints mapped in the changeset; no read-then-write pre-check; cast only user-editable fields. (ECTO-06, ECTO-01)
9. Mutual exclusion over rows is a database lock, inside a transaction, in the project's documented lock order, preconditions re-checked; Oban `unique` and Presence are never locks; people's edits use `lock_version` and `:stale` is a result. (ECTO-16, ECTO-28, ECTO-17)
10. No query per row; every list query is bounded and ends its order with a unique key. (ECTO-18, ECTO-25, ECTO-24)
11. In `handle_event`: no bang and no `{:ok, _} =` on user input or data another user can change; show a message and keep the input. (FP-08)
12. Every `{:error, %Ecto.Changeset{}}` goes back to the form; every other error gets its own true message. (LV-21)
13. No catch-all `else` on a `with` that writes; rescue named exceptions only, a bare rescue only at a parser, NIF or job boundary with `# rescue-ok:`. (FP-03, FP-05, FP-18)
14. Log ids and error kinds through the project's error-kind helper, never changesets, params, bodies, DB errors or tokens; secret fields are `redact: true`. (FP-15, ECTO-05)
15. A process only for runtime state, concurrency or isolation; state lives in the database by default; no process dictionary. (OTP-01, OTP-02, OTP-20)
16. Every wait has a chosen bound: `timeout/1` on every worker, `# infinity-ok:` on every `:infinity` call, call wrappers on user paths return a tagged error. (OTP-07, OBAN-06, OTP-22)
17. Every Oban worker is safe to run twice; `{:cancel, _}` for what a retry cannot fix; `unique` always with `period`. (OBAN-02, OBAN-03, OBAN-04)
18. Live data arrives by PubSub, never by polling; subscribe once, when connected; the payload style, and whether a broadcast handler may read, follow the project's pubsub module. (PUB-01, PUB-02, PING-01 or PAY-01/PAY-04)
19. Growing lists are streams with no second copy in assigns; `:key` on changing tag and component comprehensions, and the key must be unique within the list (a duplicate raises at render): use a row id, never a label or content; when no unique id exists, mark the site (`for-key-ok`) instead of inventing a key. No database work in `render/1` or a function component. (LV-11, LV-18, LV-06)
20. Forms are `to_form` + `<.form id phx-change phx-submit>` + `<.input field>`; the changeset is the only validator. (LV-20, ECTO-02)
21. `patch` within a LiveView, `navigate` within a `live_session`, `href`/`redirect` only across sessions or to controllers; shareable state lives in the URL; layouts and shared components pick the link kind through one session-aware helper. (LV-25, LV-26, LV-37)
22. Function component first; a LiveComponent only for its own state and events; JS commands before hooks; slow loads through `assign_async`, never capturing `socket`. (LV-27, LV-01, LV-03)
23. Every user-facing string goes through Gettext; dates are stored in UTC and shown through one formatting module. (I18N-01, I18N-07)
24. Tests: no sleeps or real-time waits; sync with the barrier helper, `assert_receive` or `render_async` (a bare `:sys.get_state` only for one hop); forms through `form/3`; workers through `perform_job/3`. Test browser timing, focus and selection with real browser input. (TEST-01, TEST-02, TEST-16, TEST-13, TEST-26)
25. Time that is domain logic is a value the caller can supply in tests; new schemas use `:utc_datetime_usec`. (ELX-03, ECTO-27)
26. No new dependency, cache or scheduler without a recorded decision; a compiler or type warning is a bug; Dialyzer stays in the gate while `@spec`s carry contracts the type checker does not check. (CFG-15, ELX-01, ELX-06)
27. Markers: `# unsafe-ok: <category>: <reason>` (categories `sql atom term eval cmd html path redirect ssrf timing regex weak-hash decompression`), `# rescue-ok: <boundary>: <reason>` (two slots, FP-05) and `# <kind>-ok: <reason>` (kinds include `nav init-io infinity ets pterm task-loss tick debounce expiry changeset raw-form clock`; some checks accept aliases; the authoritative list for a check is `mix credo explain <Check>`); no reason, no exemption; baselines only fall. (UNSAFE-02)

For X read Y:
- Designing a process, cache, job, supervisor or UI building block: `choosing-the-tool.md`; migrations: `migrations.md`; Oban: `oban.md` (module)
- Project conventions, test strategy and recorded decisions: the project's own docs and rule overlays
- Before a review: `review.md`, the review entry point and the LiveView self-review checklist
- LiveView data flow and the self-review checklist: the `phoenix-liveview-dataflow` skill (plugin `agent-buenzli`), and the project's own LiveView skill if it has one
