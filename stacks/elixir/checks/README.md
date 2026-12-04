# phoenix_guardrails

A mix package (`:phoenix_guardrails`, modules `PhoenixGuardrails.*`) with the guardrail
Credo checks, the generators and the test helpers that keep a Phoenix LiveView codebase
inside its data-flow, error-handling and security rules. Project vocabulary (module
names, message keys, helper names, the clock) is a check param with `MyApp`/`MyAppWeb`
placeholder defaults; nothing in the package names a real project.

- `lib/phoenix_guardrails/credo/`: the checks, plus `common.ex` (AST helpers: aliases,
  function index, transitive local-call walk, branch-aware write counting, HEEx
  expression scan, the marker grammar) and `baseline.ex` (per-file issue ratchet).
- `lib/mix/tasks/`: the `guardrails.*` mix tasks (GENERATORS.md).
- `lib/phoenix_guardrails/`: `Ratchets`, `LiveAssert`, `QueryBudget`, `CredoConfig`
  (TEST_SUPPORT.md).
- `test/`: one `Credo.Test.Case` file per check with hit, non-hit and marker cases,
  and the tests of the tasks and helpers.

## Install

The package lives in `stacks/elixir/checks` of the playbook repository, so it is a git
dependency with `sparse:` (the stack folder) and `subdir:` (the package inside it). It is a dev/test tool and never part of a release:

```elixir
# mix.exs
{:phoenix_guardrails,
 git: "https://github.com/Che4ter/agent-buenzli.git", ref: "<sha>",
 sparse: "stacks/elixir", subdir: "checks", only: [:dev, :test], runtime: false},
{:credo, "~> 1.7", only: [:dev, :test], runtime: false}
```

The package requires `:credo` `~> 1.7` and Elixir `~> 1.18`; the project lists `:credo` itself, with the same `only:` and `runtime: false`.

Credo loads checks from compiled dependencies, so nothing is copied into the project.
Copy `config.credo.exs.example` to `config/.credo.exs` and replace `MyApp`/`my_app` (a check whose
app-specific param still holds the placeholder reports an issue that names the param, see
"Placeholder params"). Credo reads `./config/.credo.exs` after `./.credo.exs` and appends
`checks.extra`, so the main config stays untouched. Every check is scoped explicitly with `files:`.

Generate `.claude/rules/` with `mix guardrails.rules_sync`: copy the `rules:` config from
`rules.config.exs.example` (every rule file and module with its globs; replace `my_app`) into
the keyword list `project/0` returns in `mix.exs`, next to `deps:`. The default playbook is the
dependency's checkout, so no `playbook:` key is needed for the dependency above; commit the
output and run `mix guardrails.rules_sync --check` in CI.

**Trying a local checkout.** `rules_sync` stamps each generated file with the playbook's
commit, so a path dependency (`path: "../clone"`) does not work: it carries no commit. Use a git
dependency on the clone instead, with a ref that exists there:
`git: "file:///abs/path/to/clone", ref: "<sha>", sparse: "stacks/elixir", subdir: "checks"`,
then `mix deps.get`. Commit in the clone first; the dependency sees committed files only.

Work on the package itself: `cd stacks/elixir/checks && mix deps.get && mix test`.

### Using this package


- **`hex.audit` first in a mix alias.** Inside an alias, `hex.audit` must run before `format`
  or `compile`; otherwise Mix reports `task "hex.audit" could not be found` (seen with Mix 1.20 and Hex):

  ```elixir
  # mix.exs
  defp aliases do
    [
      gate: ["hex.audit", "format --check-formatted", "compile --warnings-as-errors", "credo --strict", "test"]
    ]
  end
  ```

- **`mix deps.get` in every checkout.** Run it once in each checkout (main, every worktree,
  every CI workspace) before the first `mix` command of any environment. Credo loads the checks
  from the compiled dependency, so until the dependency is fetched even `mix compile` in dev
  and test fails.
- **A merge that adds the dependency breaks every checkout that has not run `deps.get`:** dev,
  test, freshly created worktrees, and any tool (for example an MCP proxy) that boots the
  project. Run `mix deps.get` right after pulling such a merge, and put it in the worktree
  creation script.

## Checks

Defaults are placeholders; override them per check in `config/.credo.exs`. Markers are
listed in each check's explanation (`mix credo explain <Check>`).

| Check | Rule | Params |
|---|---|---|
| NoReadInBroadcastHandler | a PubSub `handle_info/2` (and page callbacks) reads no database; for projects on the payload module (PAY-04); keep it disabled with the ping-reread module (PING-01) | `messages` (required, default `[]`: an empty list reports an issue on every file; set your broadcast message atoms), `forbidden` (`MyApp.Repo.*`, `Ecto.Query.*`, `MyApp.*.get_*`, `MyApp.*.fetch_*`, `MyApp.*.list_*`), `page_behaviours`, `page_callbacks`, `derive_modules`, `depth` |
| NoWorkInRender | `render/1` and function components only format assigns | `allow`, `pure_names`, `context_prefix`, `forbidden` (clock calls) |
| NoContextCallInComponent | a components module composes no read model | `allow`, `pure_names`, `context_prefix`, `forbidden` |
| NoContextReadInUpdate | a LiveComponent's `update/2` reads no database on every parent render | `context_prefix`, `allow`, `guards`, `depth` |
| StreamRowsInAssigns | stream rows are not kept in assigns too | - |
| StreamResetPlacement | `reset: true` only where the list's filter changes | `allowed_functions`, `allowed_name_parts` |
| NoFunctionInAssigns | no closures in assigns | - |
| NoPollingTick | a LiveView does not poll | - |
| UnmarkedSelfTimer | a self-timer states why | `markers` |
| ForWithoutKey | `:for` over an assign carries `:key`; streams, slot entries (`slot :name` declared on the same function) and rows with an `id=` directly under a `phx-update="stream"` (or dynamic `phx-update={...}`) container, and `<.error :for={msg <- @errors}>` where the function declares `attr :errors, :list` (the `phx.new` `input/1`) pass; a list replaced as a whole takes `for-key-ok:` | - |
| ForBlockWithoutKey | no block `for` in HEEx (it cannot carry `:key`); a single-generator `for` over a declared `slot` (the `phx.new` table shape) passes; `for-ok:` | - |
| NoDynamicAttrSpread | no bare `{...}` part on a component tag (it turns change tracking off) | - |
| NoAssignsAsValue | the whole assigns is never one attribute value or an argument of a call in a HEEx expression (body `{...}`, EEx tag, attribute value; local or remote, piped or not; one-key reads allowed) | - |
| ComponentWithoutAttrs | a function component declares `attr`/`slot` | - |
| SizeGuard | template, LiveView, context and function size limits and an advisory 800-line cap for every file, with a shrinking allowlist | `allowlist`, `allowlist_file` (`config/size_allowlist.exs`; missing file: no entries), `excluded` (path prefixes skipped, data catalogs), `web_path`, `context_path`, `web_module`, `max_template`, `max_live_view`, `max_context`, `max_function`, `max_file` (800; `false` turns the cap off) |
| OneWritePerEvent | one user action is one context write | `context_prefix`, `write_prefixes`, `depth` |
| BangInEvent | an event handler does not crash on a race (bang getters, bare `{:ok, _} =` on writes) | `context_prefix`, `contexts` (empty: every module under the prefix), `bang_prefixes`, `write_prefixes`, `depth`, `helper_modules`, `wrapper_modules` |
| SwallowedChangesetError | a form submit hands the changeset error back to the form | `context_prefix`, `write_prefixes`, `submit_events`, `submit_patterns`, `depth`, `dynamic_receivers` |
| CatchAllElse | a `with` else does not end in a catch-all | - |
| NoCatchAllWithElse | every other catch-all `with` else clause; one exemption grammar with CatchAllElse | `disable_check` |
| CatchAllRescue | rescue named exceptions | - |
| NoRawErrorInLogger | no `Exception.message/1` or `inspect(reason)` inside a Logger call | - |
| NoRawErrorNearLogger | the forms NoRawErrorInLogger misses | `describe`, `describers` |
| NoSystemClock | wall-clock reads go through the injectable clock | `calls`, `clock` (`MyApp.TimeSource.utc_now/0`), `marker_aliases` (`[]`; legacy spellings of `clock-ok`) |
| ExitCatchAll | a `GenServer.call` wrapper does not turn every exit into one error | - |
| NoIoInInit | `init/1` does no database, file or network work | `forbidden`, `depth` |
| GenServerCallInOwner | `GenServer.call/cast` only in the server's module | - |
| LowTrustEventGate | low-trust `on_mount` paths attach the per-event re-check | `depth`, `optional_mounts` |
| HelperWriteRecheck | every write of a delegated-role LiveView re-checks the actor | `authorize` (`MyAppWeb.Actor.authorize`), `context_prefix`, `write_prefixes`, `depth` |
| ControllerParamGuards | controller params are guarded, with a fallback clause | `router` |
| UnboundedIdParse | ids from the page go through the bounded parser | `helper` (`MyAppWeb.Params.parse_positive/1`), `id_names` |
| NoTokenInLog | no tokens or secrets in logs | `patterns`, `except` |
| ForbiddenLocalHelper | a shared helper is not copied | `names` |
| NoProcessSleep | no `Process.sleep/1`, `:timer.sleep/1`; in tests TEST-01 | `allowed_files` (path suffixes, matched on whole path segments) |
| NoPrivateWaitHelper | tests use the shared wait helper | `names`, `helper` (`MyApp.TestWait.until/2`) |
| NoStatePeek | tests do not read private process state | `marker_aliases` (`[]`; legacy spellings of `state-peek-ok`) |
| NoBareGetStateSyncInTests | a LiveView test does not sync with a bare `:sys.get_state(view.pid)`, discarded (`_ =`, `_state =`, a statement of a block but its last, or a pipe; the last expression of a block is its value, except in a `test`/`setup` body) (TEST-02) | `barrier` (`MyApp.TestSync.settle/2`); `# one-hop-ok: <reason>` |
| NoApplicationPutEnvInTests | no `Application.put_env` in tests (TEST-06) | `exempt_moduletags` (`[]`; `[:integration]`; atom, keyword and list forms of `@moduletag`, which exempts its own module, `@describetag` its describe, `@tag` the next test); also `Application.delete_env`, `:application.set_env/unset_env` |
| RenderSubmitWithValues | forms are filled through `form/3`, `render_submit/1` carries no values (TEST-16); `render_submit(view, "event")` and the qualified `Phoenix.LiveViewTest` form are read | - |
| ForbiddenCall | a table of forbidden calls, keyword pairs and field reads per path scope: ECTO-11, ECTO-09, FP-12, OTP-09, OTP-14, OTP-15, OTP-16, OTP-19, OTP-20, TEST-13, UNSAFE-18, CFG-04, WEB-10, WEB-15, LV-08 | `rules` (default empty, the example config has the set; a table still holding `MyApp` reports once per file in scope, on line 1, `placeholders: :allow` skips that); per rule `id`, `message`, `calls` (default `[]`), `pairs`, `fields`, `locals`, `paths`, `except`, `marker`, `first_arg_var`, `skip_key_prefix`, `skip_pipe_from`, `skip_in`, `only_with_option` (absent `paths`: every file; an unknown rule key is reported once on line 1) |
| UnsafeApi | every call of an unsafe API carries `# unsafe-ok: <category>: <reason>`; a non-literal SQL string is never allowed; every `sobelow_skip` carries its marker (UNSAFE-01, -03, -04, -06, -07, -08, -09, -15, -19) | `categories` (default empty, the example config has the table; a table still holding `MyApp` reports once per file in scope, on line 1, `placeholders: :allow` skips that), `sobelow` |
| HandleInfoCatchAllViaHelper | a catch-all `handle_info/2` logs through one helper, directly or through a local function that does (OTP-17) | `helper` (`{MyApp.Messages, :ignore}`), `exempt_on_mount` |
| InfinityNeedsReason | a wait with `:infinity` in the timeout position carries `# infinity-ok: <reason>` (OTP-07) | `calls` (`GenServer.call`/`multi_call`, `Task.await`/`await_many`/`yield`/`yield_many`, `Agent.get`/`update`/`get_and_update`; or `{pattern, index}`) |
| PhxClickOnlyOnButtonOrLink | `phx-click` only on a native control (A11Y-03); `role="button"` with a key binding and a non-negative `tabindex` (a window binding needs none) also passes | `allowed_tags` |
| NoInlineStyle | no inline `style=` in HEEx, for a CSP without `style-src 'unsafe-inline'` (WEB-22) | - |

### Placeholder params

The defaults name `MyApp`/`MyAppWeb`/`my_app`. `config.credo.exs.example` sets every param whose
default names the placeholder (a test pins it), so the consumer replaces the `MyApp` values in one
file. Two kinds of param:

- **App-specific, required**: `context_prefix` (OneWritePerEvent, BangInEvent,
  SwallowedChangesetError, HelperWriteRecheck, NoWorkInRender, NoContextCallInComponent,
  NoContextReadInUpdate), `web_path`, `context_path`, `web_module` (SizeGuard) and the
  `forbidden:` list of NoReadInBroadcastHandler and NoIoInInit (any entry that still names
  `MyApp` counts: the defaults hold `MyApp.Repo.*` and, for NoReadInBroadcastHandler,
  `MyApp.*.get_*`, so left at the placeholder the check would flag nothing of the app's own
  reads). `messages:` of NoReadInBroadcastHandler is required too, without a placeholder: its
  default is `[]`, which watches no handler, so the check reports the same one issue until it is
  set; `placeholders: :allow` does not opt out of that one. Left at the placeholder, a check
  would match nothing in a real app and report a clean run, so it reports **one issue on line 1 of every file in its scope** that names the
  check and the param and says where to set it (`Common.when_configured/5`). It does not
  raise: a raise inside a check makes Credo print "Error while running <Check> on <file>"
  and a stack trace per file. The run fails with the message instead; fix the param in
  `config/.credo.exs` (the example sets every one). A word-bounded match (`MyApp`,
  `MyAppWeb`, `my_app`, `my_app_web`): an app named `MyAppointments` is not a placeholder.
  An app that is really named `MyApp` sets the per-check param `placeholders: :allow` (declared
  in each of these checks' `param_defaults`); there is no global switch.
- **Names that merely extend or label**: `forbidden:`/`allow:`/`describers:` lists, `helper:`,
  `authorize:`, `barrier:`, `clock:` and the like. Left at the placeholder they stay loud (a
  false positive on the real helper) or only name the wrong helper in a message, so they are not
  reported as unconfigured; the example still sets them.

The write checks (OneWritePerEvent, BangInEvent, SwallowedChangesetError) share one
`write_prefixes` list; `config.credo.exs.example` passes it once and a test pins that
it equals the defaults. A `forbidden:`/`allow:` pattern is `"Mod.fun"`,
`"Mod.prefix*"`, `"Mod.*"` or a glob with `*` inside (`"MyApp.*.get_*"`).

## Markers

One grammar, `# <name>-ok: <reason>` (HEEx `<%!-- <name>-ok: <reason> --%>`) on the
flagged line, the line above, or anywhere in the comment block directly above it; a
bare marker does not exempt. `Common.marked?/3` implements it once (and
`Common.marked_between?/4` for multi-line tags). NoPollingTick, the `raw_form_tags` ratchet
and ForWithoutKey (with the `for_without_key` ratchet) pass `previous_line: false`
(`Common.marked?/4`): their sites can follow each other, so a marker trailing one site must
not also exempt the next; there the marker sits on the flagged line or in the comment block
above. A marker counts only in a real comment: the same text inside a string, a charlist or
a heredoc does not (a HEEx `<%!-- --%>` marker counts in a `~H` sigil or a `.heex` file, not in an
Elixir string). A project's legacy spellings are a per-check `marker_aliases:` param (empty by default;
`config.credo.exs.example` shows `["system-clock"]` for NoSystemClock and `["internal"]` for
NoStatePeek, each still needs its reason); `# one-hop-ok:` exempts a one-message
`_ = :sys.get_state(view.pid)` sync (NoBareGetStateSyncInTests); `for-key-ok:` exempts a
`:for` over an assign that is replaced as a whole (ForWithoutKey), `for-ok:` a block `for`
(ForBlockWithoutKey), and `static-for: <declaration|slot entries|fixed options|stream>` an
older closed-set form, an alias of `for-key-ok` read through `Common.marked?/4`; ForWithoutKey
and the `for_without_key` ratchet honour it alike (a reason outside the closed set does not
exempt). NoCatchAllWithElse also accepts a
`# credo:disable-for-next-line <disable_check>` with a reason line in the same comment
block. Add a project's own legacy spellings there rather than mass-editing sites.

The reader has two slots for the family with a category: `Common.marked?(lines, line,
["unsafe:sql"])` reads `# unsafe-ok: sql: <reason>` (the category must match and a reason must
follow it), `["unsafe:*"]` accepts any category and still needs the reason, and the plain
`["unsafe"]` means the same as `"unsafe:*"`: `# unsafe-ok: sql:` with nothing after the
category never passes as a one-slot marker. A HEEx comment (`<%!-- … --%>`) is not scanned by
the HEEx checks (`Common.heex_texts/1` blanks it); markers are read from the source lines.

## Precision

Measured on the first consuming project (2026-11-29):
the first version had 519 hits at 36% TRUE; the tightened version has 255 at 80-100%
"correct" per check (TRUE plus legitimate exceptions that need a marker). The
tightening added these knobs:

- `pure_names:` (NoWorkInRender, NoContextCallInComponent): function-name globs of
  formatters and constants (`*_label`, `*_param`, `*_title`, `*_variant`, `max_*`,
  `*_options`); NoContextCallInComponent skips function components (NoWorkInRender's),
  so a site is reported once.
- NoContextReadInUpdate: one issue per call site; `guards:` (load-once helpers whose
  capture arguments are not followed); `if`/`cond` on a key kept on the socket, a
  `loaded*` flag, and loaders with an unchanged-socket clause count as guarded. Give it
  a wider `allow:` than the render checks (anything that reads no database).
- NoReadInBroadcastHandler: one issue per call site; recovery paths
  (`{:error, _}`/`:not_found`/`nil` case clauses, `nil`-field or absent-key clauses)
  are not followed; page callbacks (`page_behaviours:`, `page_callbacks:`) and
  `derive_modules:` count as handlers.
- UnboundedIdParse: `id_names:` globs; only parses of ids (argument, result binding,
  function name) fire.
- ControllerParamGuards: `router:` (path segments of the action are exempt); sub-maps
  bound by a map pattern need no guard.
- NoTokenInLog: share codes are not in the default `patterns:`.
- LowTrustEventGate: `optional_mounts:` (`mount_current_*`).
- ForbiddenLocalHelper: per-name `body:` and `except_paths:`.
- SwallowedChangesetError: only submit handlers (`phx-submit` events of the module,
  `submit_events:`, `submit_patterns:`); `dynamic_receivers:` (`a.store.save`);
  write-name prefixes and local calls followed to `depth:` 4.
- OneWritePerEvent: a capture is one write; the shared `write_prefixes:` list.
- NoStatePeek: a variable bound to the state is tracked within one body.
- NoIoInInit: captures stored as data are not followed. NoRawErrorNearLogger:
  `describers:`. NoPrivateWaitHelper: wrappers of the shared helper are fine.
  StreamResetPlacement: `open`/`show` names. UnmarkedSelfTimer: a reason above the
  function head counts.
- NoCatchAllWithElse: folded with CatchAllElse (`disable_check:`); see its explanation.

Checks added later (measured on project A, then tightened; every row was read hit by hit):

- ForbiddenCall: a table, so each rule is measured on its own. ECTO-11 (`Repo.transaction`)
  skips a pipeline that starts at `Ecto.Multi` (`skip_pipe_from:`): those were the legitimate
  sites of the first measurement; FP-12 (`Req.*!`) is scoped to runtime code minus mix tasks, where a raised
  error is the CLI's failure report (cost if wrong: a bang in a mix task goes unflagged);
  OTP-09 skips `Task.start_link` inside `def start_link/1` (`skip_in:`), the start function of
  a supervised child; OTP-14 flags a `:public` `:ets.new` (`only_with_option:`; an options list that is not a
  literal counts as public) and takes `# ets-ok:`; OTP-20 exempts `"$"`-prefixed keys. Rules that guard a shape that does not occur
  (`:xmerl_scan`, `verify: :verify_none`, `on_conflict: :replace_all`) are hard from the start.
- UnsafeApi: precise once a non-literal SQL argument is hard (a variable or a call counts like an
  interpolation; a helper that takes SQL as a parameter must take a literal at each call). Every
  sampled site was a real finding or a legitimate site that takes its marker (`fragment/1`
  uses with no Ecto operator, locks, fixture atoms). `@sobelow_skip` attributes are read like the comment form.
- HandleInfoCatchAllViaHelper: a catch-all that hands the message to a local call is a delegation
  only when that function has no catch-all at that argument or each of its catch-all clauses
  calls the helper or hands on again (`defp noop(_m, s), do: {:noreply, s}` is a drop; a
  function not defined in the module is trusted); a remote call, a Kernel function, `send`,
  `inspect` or `Logger` does not count; `exempt_on_mount` keys on the last expression being
  `{:cont, _}`.
- InfinityNeedsReason: `Task.async_stream` is out of scope (its `timeout: :infinity` is the
  documented back-pressure idiom); a variable holding `:infinity` is not tracked.
- RenderSubmitWithValues: any second argument reports, a variable included (cost if wrong: a
  `render_submit(form_el, attrs)` whose `attrs` equal the `form/3` data is a baselined site
  until moved into `form/3`); `render_change` is out of scope.
- PhxClickOnlyOnButtonOrLink: the native controls `input select textarea summary` may carry
  `phx-click`; a component call is not reported (the component decides the tag); `role="button"`
  with a key binding and a non-negative literal `tabindex` on the same tag passes (a window
  binding needs no `tabindex`; `phx-key` alone and `tabindex="-1"` do not count; cost if wrong:
  a tag whose key handler ignores Enter and Space is a false negative). A tag inside a HEEx
  comment is not scanned.
- NoInlineStyle: a `style=` on a component call counts like one on an HTML tag; `<style>`
  elements are out of scope.
- NoProcessSleep absorbed a near-duplicate check (`allowed_files:`) and SizeGuard another
  (`excluded:`, and `max_file:`, the advisory 800-line cap for every file in scope that a
  separate module-size check used to carry; a module already over a module limit is
  reported once, for that limit), so one rule has one reporter.

`PhoenixGuardrails.Ratchets`: raw forms and inline `to_form` forms counted in HEEx only
(with `raw-form-ok:`), `:for` without `:key` only over lists that can change,
components without attr/slot by the ComponentWithoutAttrs rule; the context-alias
ratchet was dropped (a `boundary` `exports:` list enforces it at compile time).

## Credo's ForbiddenModule (ELX-04)

`Credo.Check.Warning.ForbiddenModule` matches the forbidden module's name only where it is
written out in full: a call, an `alias` line (`alias X, as: Y` is flagged on that line), a
multi-alias (`alias A.{B}` is expanded). It compares the literal alias text and does not
resolve aliases, so `alias MyApp.Teams` followed by `Teams.Memberships.f()` passes. Use it as a
cheap tripwire; a guarantee is the boundary compiler (SEC-01). Source:
https://github.com/rrrene/credo/blob/master/lib/credo/check/warning/forbidden_module.ex

## Baseline

The checks are hard; the sites that existed when a check was added are held by a
per-file ratchet, `config/guardrails_baseline.exs` (or the path in
`GUARDRAILS_BASELINE_FILE`). `GUARDRAILS_BASELINE=off mix credo --format json` gives the
raw counts; `mix guardrails.credo_baseline --write` writes the file, `--check` fails
when an entry can be lowered or rose.

Every check reaches the baseline through `Common.finish/4` (a package test runs each check on a
fixture with a baseline allowance and fails for a check that ignores it). Two exceptions to
read: UnsafeApi's non-literal SQL hits are hard on purpose and never baselined; SizeGuard's
`size_allowlist.exs` entries are its own shrinking list, and its remaining outliers go through the
baseline as well.

Licence: MIT, see the root [LICENSE](../../../LICENSE); adapted third-party wording:
[THIRD-PARTY-NOTICES.md](../../../THIRD-PARTY-NOTICES.md).
