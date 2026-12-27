---
paths:
  - "lib/**"
---
<!-- stacks/elixir/rules/failure-paths.md · loads on lib/** -->

# Failure paths

`(policy)`: a project decision, not an official doc; a project overlay may differ. Oban: `modules/oban.md`. Timeouts of calls and tasks: OTP-07.

## Return contracts

- **FP-01** A context function that can fail returns `{:ok, value}` / `:ok` or `{:error, reason}`, and its `@spec` lists every error. Raise only for programmer errors (bad arguments, broken invariants). *prevents* callers that cannot tell a refusal from a bug.
- **FP-02** Offer a bang variant (`get_x!/2`) only where absence is a bug or a 404 is the right answer; a bang raises, it never returns a tuple. `{:ok, _} = fun()` is forbidden on user-input paths (FP-08) and a ratchet elsewhere; in a job a `MatchError` means retry. *(check: BangInEvent scope, ratchet)*

## `with`

- **FP-03** `(policy)` A `with` whose head performs a write has no catch-all `else` (`_ ->`): drop `else` so errors pass through, or match each error shape. *prevents* a swallowed `{:error, %Ecto.Changeset{}}`. *(checks: NoCatchAllWithElse (advisory), CatchAllElse; generated auth code allow-listed, `modules/gen-auth-exceptions.md`)*
- **FP-04** Do not wrap step results in tagged tuples (`{:step, …}`) only to tell them apart in `else`; give each step a helper that returns its own error. *(check: Credo `Readability.WithCustomTaggedTuple`)*

## Rescue, catch, let it crash

- **FP-05** `(policy)` Rescue named exceptions only (`rescue e in [JSON.DecodeError, File.Error]`); a bare `rescue _ ->` or `catch kind, reason` only at a parser, NIF or job boundary, with `# rescue-ok: <boundary>: <reason>`; a catch-all that ends by re-raising its exception (`reraise e, __STACKTRACE__`) hides nothing and needs no marker. *prevents* swallowed `FunctionClauseError`/`MatchError` bugs. *(check: CatchAllRescue)*
- **FP-18** `(policy)` A boundary rescue (FP-05) logs and re-raises or returns a tagged error; it never returns a default value.
- **FP-06** Prefer the non-raising API to a rescue (`File.read/1`, `Integer.parse/1`, `JSON.decode/1`).
- **FP-07** `after` does not run when a linked process kills you; clean up across links with a monitor, `trap_exit` + `terminate/2`, or a supervised owner.

## LiveView events

- **FP-08** `(policy)` In `handle_event`, no bang call and no `{:ok, _} =` on user input or on data another user can change: call the tuple-returning function, handle every branch, show a clear message and keep the user's input. Bangs stay for invariants. *prevents* lost input when another user deleted the row a moment ago. *(check: BangInEvent)*
- **FP-09** A refusal that retrying cannot fix does not say "try again".
- **FP-19** `(policy)` On a path that must survive a database outage, a write turns an unreachable database into a tagged error through the project's one outage wrapper, and the view keeps the user's input. *prevents* a crash that loses what the user typed.

## Multi-step writes

- **FP-10** One user action is one context call that does all its database writes in one transaction; the view never sequences writes. Side effects that cannot roll back (broadcasts, files, HTTP, mail, timers) run after commit, or are compensated on every failure path, a raise inside the transaction included. *prevents* half-written state and broadcasts for rolled-back writes.

## Idempotency

- **FP-11** `(policy)` A create carries a client request id with a unique index where a duplicate harms and no natural unique key exists, and on every low-trust create. Every other write with an unknown outcome: WRITE-01, WRITE-02, WRITE-06. Form recovery replays `phx-change`, not the submit; an id kept only on the socket is lost on reconnect.

## Outbound HTTP (Req)

- **FP-12** Handle all three Req outcomes: a 2xx response, a 4xx/5xx response (not an error by default) and `{:error, exception}`. No `Req.*!` in runtime code. *(check: ForbiddenCall)*
- **FP-13** Req's default retry is `:safe_transient` (GET/HEAD only). Set another retry for a POST only when the endpoint is idempotent or a duplicate is accepted, and say so.
- **FP-14** Every outbound call has a response size cap and a total deadline: `receive_timeout` bounds each read, `request_timeout` defaults to `:infinity`.

## Logging and telemetry

- **FP-15** `(policy)` Log ids and error kinds, not values: never `inspect` a changeset, params, a request or response body, `conn`, `socket`, a database error (its detail carries row values) or a token or capability URL in a `Logger` call, and never `Exception.message/1`, `Exception.format/3`, `Exception.format_stacktrace/1` or `inspect` of a caught exception or its stacktrace (a `MatchError`'s message carries the term, a stacktrace the call's arguments); use the project's error-kind helper. Routes with a token in the path turn request logging off. *(check: NoRawErrorInLogger, NoRawErrorNearLogger)*
- **FP-16** Wrap your own slow operations (LLM and HTTP calls, parsers, renders) in `:telemetry.span/3` named `[:my_app, :area, :op]`; metadata is ids and kinds (FP-15).
- **FP-17** Attach telemetry handlers once at boot with a remote function capture (`&Mod.fun/4`), never an anonymous function, and make them unable to raise (a raising handler is detached).
