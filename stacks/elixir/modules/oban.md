---
paths:
  # workers elsewhere: `add_paths = [":oban_workers"]` in [overrides."oban.md"] of `buenzli.toml`
  # (every lib/**/*.ex and apps/*/lib/**/*.ex with `use Oban.Worker` or `use Oban.Pro.Worker`); a hand copy lists those files itself
  - "lib/**/workers/**"
  - "config/config.exs"
  # worker tests: the test files of the workers above
  - "test/**/workers/**"
  - "config/test.exs"
---
<!-- stacks/elixir/modules/oban.md · worker files and their tests (opt-in) · TEST-13 and TEST-14 moved here from rules/testing.md (ids unchanged) -->

# Oban

**Use when:** the project runs Oban for durable, retried or transactionally enqueued background work. Skip it when background work is only fire-and-forget tasks (see OTP-09).

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

- **OBAN-01** Insert follow-up work in the same transaction as its trigger: `Oban.insert/3,4` into the `Ecto.Multi`, or `Oban.insert/2` inside the `Repo.transact` fun, never after it returns. *prevents* a committed write without its job, or a job for a rolled-back write.
- **OBAN-02** Every worker is safe to run twice: `perform/1` re-reads its row and checks the current state before acting; a row that is gone is `{:cancel, reason}`. Oban retries on `{:error, _}`, raise, exit, throw and timeout. *(test: run the job twice, assert one effect)*
- **OBAN-03** Return `{:cancel, reason}` for what a retry cannot fix, `{:error, reason}` only for transient failures, `{:snooze, seconds}` for "not yet" (from Oban 2.24 a snooze uses no attempt: bound an endless "not yet" with `meta["snoozed"]`); never `:discard`. *(check: ObanDiscardReturn)*
- **OBAN-04** `unique:` is insert-time deduplication, not a guarantee and never a lock: always give `period:`, `keys:` and `states:` that include an insert state; where a duplicate harms, a database unique index or the worker enforces it too. *(runtime test over all workers)*
- **OBAN-05** Detect a deduplicated insert with `job.conflict?`, not by comparing ids.
- **OBAN-06** `(policy)` Every worker defines `timeout/1` (not `:infinity`) and a chosen `max_attempts` and queue; by default a job may run forever. *(runtime test over all workers)*
- **OBAN-07** Args are JSON: string keys, ids and scalars only; no structs, secrets or bearer tokens (SEC-09).
- **OBAN-08** A change to a worker's args shape still accepts the old shape while old jobs can be queued.
- **OBAN-09** A job that acts for a user re-checks that user's access when it runs.
- **OBAN-10** Recurring durable work uses `Oban.Cron` (before 2.24 `Oban.Plugins.Cron`); tests follow TEST-13 and TEST-14.
- **OBAN-11** A retryable job names its scratch files per run (`job.id`, `job.attempt` and `job.meta["snoozed"]` in the name: from Oban 2.24 a snooze rolls `attempt` back) or removes an earlier run's leftovers before it starts. *prevents* a retry after a crash that trips over its own half-written files. *(test: leave a partial file from attempt 1, run attempt 2; it succeeds)*

## Testing workers

- **TEST-13** Test a worker with `perform_job/3` (it validates args, options and the return value), enqueueing with `assert_enqueued`/`refute_enqueued`; never call `Worker.perform/1` directly. *(check: ForbiddenCall in `test/`)*
- **TEST-14** Keep `testing: :manual` in the test config; inline for one block with `Oban.Testing.with_testing_mode(:inline, fn -> … end)`.
