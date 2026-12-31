---
paths:
  - "docs/**/specs/**"
  - "docs/**/plans/**"
  - "lib/my_app/application.ex"
  - "lib/my_app_web/application.ex"
  - "lib/**/*supervisor*.ex"
---
<!-- stacks/elixir/rules/choosing-the-tool.md · loads on specs, plans, the application modules and supervisors (design time; also a brief read for plan writers and reviewers) · Paths use `my_app` as a placeholder; rewrite it to the app name when copying (see `stacks/elixir/rules/README.md`). -->

# Choosing the tool

Guidance for specs, plans and reviews. The binding rules live in their files; the TOOL lines below are pointers only (topic, then the rule ids that decide it). On any difference the pointed-to rule wins.

## Default answers

- **TOOL-01** Whether to use a process: OTP-01.
- **TOOL-02** Where state lives (database, ETS, `:persistent_term`): OTP-02.
- **TOOL-03** Process dictionary: OTP-20.
- **TOOL-04** Durable or retried work: OBAN-01 (module `oban.md`); slow in-view loads: LV-01.
- **TOOL-05** Live updates: PUB-05 and the project's pubsub module (PAY-01 or PING-01).
- **TOOL-06** Mutual exclusion over rows: ECTO-16, ECTO-28.
- **TOOL-07** Per-entity processes: OTP-03, OTP-21.
- **TOOL-08** Timers: OTP-16; recurring durable work: OBAN-10; a new scheduler or cache dependency: CFG-15.
- **TOOL-09** Function component, LiveComponent or hook: LV-27.
- **TOOL-10** Multi-step changes in a plan: FP-10, FP-11.

## 1. State that outlives a request

| Option | Pick when | Don't pick when | Cost / risk |
|---|---|---|---|
| Database | Default: anything another user, node or restart must see | Derived data that is cheap to rebuild | One round trip; needs indexes |
| ETS owned by a supervised process | Many concurrent readers of shared, rebuildable data (counters, parsed datasets) | Must survive a restart; multi-key transactions | Dies with its owner; each read copies the object; only single-object updates are atomic |
| GenServer state | Updates must be serialised with logic (a lease, a slot pool, an open document) | Many readers, few writers (ETS); code organisation | One mailbox, one core; lost on crash |
| `:persistent_term` | Read on almost every request, written almost never | Written per request or per user; many small keys | Each `put`/`erase` runs a global GC pass |
| Agent | Trivial shared state without logic | Any logic in the update | Same bottleneck as a GenServer |
| Process dictionary | Only OTP and library conventions (`:"$callers"`, Logger metadata) | Implicit parameters, caching, test seams | Hidden input; lost across processes |

## 2. Background or slow work

| Option | Pick when | Don't pick when | Cost / risk |
|---|---|---|---|
| `assign_async/4` | A slow value for one LiveView | Work must finish after the user leaves | Stops on navigate-away; never capture `socket` |
| `stream_async/4` | Same, result is a stream | — | Starts empty; runs only when connected |
| `start_async/4` + `handle_async/3` | Custom result handling, cancel or replace | `assign_async` covers it | A linking call inside crashes the view |
| `Task.Supervisor.async_nolink` + `yield \|\| shutdown` | Caller waits with a deadline and must survive the task's crash | The work must outlive the caller | Keeps running if the caller dies, unless shut down |
| `Task.Supervisor.start_child` | Fire-and-forget; loss on restart acceptable | Must survive a deploy or be retried | No retry, no record |
| Oban job | Must happen eventually, be retried, or be enqueued atomically with a write | A sub-second result the user waits on | A row per job; `perform/1` must be idempotent |
| `handle_continue/2` | Expensive init without blocking the supervisor | Callers need the result before `start_link` returns | Early messages queue behind it |
| `Task.async`/`await` | Scripts, tests, fan-out in a process that may crash with its child | Inside a LiveView or an async callback | A child crash kills the caller |

## 3. Live updates between users

| Option | Pick when | Don't pick when | Cost / risk |
|---|---|---|---|
| `broadcast` after commit | Default | — | Never inside an open transaction |
| Payload of ids, subscriber re-reads | Data is scoped per viewer; payloads would be large | Every viewer may see the same data and it is small | One query per subscriber per burst |
| Payload with the changed data | Small data every subscriber of the topic may see | Per-viewer scoping applies | Copy per subscriber; payload must be authorized per topic |
| `broadcast_from` | Sender already applied the change | The sender's other tabs need it (they are other pids, so they still get it) | — |
| `local_broadcast` | Node-local caches | Cross-node updates | Misses other nodes |
| Presence | Who is viewing or editing; small metas | Locks, durable data, large metas | Eventually consistent; metas in every diff |
| Registry dispatch | Local per-key fan-out with custom dispatch | Cross-node | Node-local |
| Streams + PubSub | Large lists: insert or delete the changed row | Small lists | The client DOM is the state |

## 4. Serialising access

| Option | Pick when | Don't pick when | Cost / risk |
|---|---|---|---|
| Transaction + row lock | Default for read-decide-write on a row; works across nodes | Rows do not exist yet | Lock order; hold briefly |
| `pg_advisory_xact_lock` | A key with no row (creation, singletons) | A row lock would do | Global key space; released at commit |
| Unique index + upsert | "Only one may exist" | Ordering of side effects matters | Map the constraint error |
| GenServer as single writer | Live in-memory state with serialised updates | The database already serialises; slow work inside the call | Bottleneck when calls/s × time per call nears 1 s/s |
| `:global` | A real multi-node cluster needs one process cluster-wide | Single node; data correctness | Partition handling |
| Oban `unique` | Avoid duplicate enqueues | As a lock | Insert-time only, race-prone |
| Presence | A UX hint ("someone is editing") | Preventing a lost update | Eventually consistent |

## 5. Per-entity processes

| Option | Pick when | Don't pick when | Cost / risk |
|---|---|---|---|
| None (context + database) | Default | — | — |
| `DynamicSupervisor` + `Registry` | Live state the database cannot hold between events | Caching rows; organising code | Registry and supervisor must restart together |
| Idle stop | Always on per-entity processes | — | Any message resets a GenServer timeout; use an explicit timer when other messages arrive |
| `hibernate_after:` | Long-lived, mostly idle, big heap | Hot processes | A full GC per wake |
| `:transient`/`:temporary` | Per-entity children | — | `:permanent` restarts an idle-stopped child |
| `max_children` | Bound by an external resource | — | Handle `{:error, :max_children}` |

## 6. Caching

| Option | Pick when | Don't pick when | Cost / risk |
|---|---|---|---|
| No cache | Default; measure first | A measured hot path | — |
| ETS `read_concurrency: true` | Bursty concurrent reads, rare writes | Reads and writes interleave closely | Supervised owner; `:public` needs a write protocol |
| `:persistent_term` | A few values read on every request | Per-user or per-row keys | Global GC per change |
| A cache library | Only with a recorded decision (CFG-15) | — | New dependency |
| Invalidation | After commit; bump a generation then erase; broadcast to other nodes | Before commit | Per-node caches need cross-node invalidation |

## 7. Scheduling and timers

| Option | Pick when | Don't pick when | Cost / risk |
|---|---|---|---|
| `Process.send_after/3` | Ticks, debounces, idle timeouts in the owner | Once per cluster; must survive a restart | Lost on crash; keep the ref |
| `:timer` | Unit helpers (`:timer.minutes/1`) | `send_interval`/`apply_*` in new code | Ticks can pile up |
| GenServer `timeout` return | Idle detection | Periodic work | Any message resets it |
| Oban `schedule_in`/`scheduled_at` | One-off delayed durable work | Sub-minute UI timing | A row |
| `Oban.Cron` (before 2.24 `Oban.Plugins.Cron`) | Recurring durable work at minute granularity, once per cluster | Second-level ticks | Static crontab |

## 8. UI building blocks

| Option | Pick when | Don't pick when | Cost / risk |
|---|---|---|---|
| Function component | Default | Needs its own events and state | — |
| LiveComponent | Own events and state together (a dialog with its own form) | Code organisation; DOM widgets | Assigns kept in memory |
| Nested LiveView | Isolation from a crashy or heavy part; separate lifecycle | Sharing parent state | Extra process |
| JS commands | Declarative show, hide, classes, transitions | Needs JS state or a library | Patch-aware |
| Hook | Imperative DOM: keyboard models, drag, editors, charts | A JS command can do it | Client tests; cleanup in `destroyed` |

## 9. Supervision design

| Choice | Pick when | Cost / risk |
|---|---|---|
| `:one_for_one` | Independent children (default at the top) | — |
| `:rest_for_one` | Later children depend on earlier ones | Restarts everything after the crashed child |
| `:one_for_all` | A tight group consistent only together | Restarts the group |
| Restart intensity (3 in 5 s) | Keep defaults; give flappy subsystems their own supervisor | Exceeding it takes the parent down |
| Sub-supervisor | A subsystem with two or more coupled children | Flat trees couple unrelated restarts |
| Start order | Repo, PubSub, registries, table owners, Task.Supervisor, Oban, Presence (after PubSub), Endpoint last | Reverse on shutdown |
| One-off boot work | `Supervisor.child_spec({Task, fun}, id: …)` after its dependencies | A crash is logged, not retried |
