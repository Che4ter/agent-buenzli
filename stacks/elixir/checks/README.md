# buenzli_elixir

A mix package (`:buenzli_elixir`, modules `Buenzli.*`) with the guardrail
Credo checks, the generators and the test helpers that keep a Phoenix LiveView codebase
inside its data-flow, error-handling and security rules. Project vocabulary (module
names, message keys, helper names, the clock) is a check param with `MyApp`/`MyAppWeb`
placeholder defaults; nothing in the package names a real project.

Not every check weighs the same. Checks backed by an official deprecation or doc
(ECTO-11's `Repo.transaction` row, `RenderSubmitWithValues`) are worth enforcing hard; the
size and house-style checks (`SizeGuard` among them) are tools to use with judgment, and a
project may keep them advisory or allowlist a site with a reason.

- `lib/buenzli/credo/`: the checks, plus `common.ex` (AST helpers: aliases,
  function index, transitive local-call walk, branch-aware write counting, HEEx
  expression scan, the marker grammar) and `baseline.ex` (per-file issue ratchet).
- `lib/mix/tasks/`: the `buenzli.*` mix tasks (GENERATORS.md).
- `lib/buenzli/`: `Ratchets`, `LiveAssert`, `QueryBudget`, `CredoConfig`
  (TEST_SUPPORT.md).
- `test/`: one `Credo.Test.Case` file per check with hit, non-hit and marker cases,
  and the tests of the tasks and helpers.

## Install

The package lives in `stacks/elixir/checks` of the playbook repository, so it is a git
dependency with `subdir:` (the package inside the checkout; no `sparse:`, so the dependency holds the whole repository including `core/`). It is a dev/test tool and never part of a release:

```elixir
# mix.exs
{:buenzli_elixir,
 git: "https://github.com/Che4ter/agent-buenzli.git", tag: "v<version>", depth: 1,
 subdir: "stacks/elixir/checks", only: [:dev, :test], runtime: false},
{:credo, "~> 1.7", only: [:dev, :test], runtime: false}
```

The install pin is the release tag: the binary is downloaded from the release of the same version. A branch or sha pin works for the package, but the download is still the release of the package's `VERSION`, which may lag the checkout; `mix buenzli.rules_sync` prints one warning line per run then. Use a tag pin, or `BUENZLI_BIN` for a dev build.

The package requires `:credo` `~> 1.7` and Elixir `~> 1.20`; the project lists `:credo` itself, with the same `only:` and `runtime: false`.

Credo loads checks from compiled dependencies, so nothing is copied into the project.
Copy `config.credo.exs.example` to `config/.credo.exs` and replace `MyApp`/`my_app` (a check whose
app-specific param still holds the placeholder reports an issue that names the param, see
"Placeholder params"). Credo reads `./config/.credo.exs` after `./.credo.exs` and appends
`checks.extra`, so the main config stays untouched. Every check is scoped explicitly with `files:`.

Generate `.claude/rules/` with `mix buenzli.rules_sync`: copy `buenzli.toml.example` (every rule
file and module with its globs; set `otp_app`, replace `demo_app`) to `buenzli.toml` at the
project root. The playbook is the dependency's checkout, so there is no `repo`, `ref` or
`playbook:` key. The task runs `buenzli fetch-rules` (it reads `buenzli.toml` and writes the core rules from the same
checkout) and needs the binary. The package downloads the one of the pinned version, checks it against the `SHA256SUMS` of the pinned commit and caches it in `_build/<env>/buenzli/<version>/`. On an air-gapped machine, or with a binary you built (`go build -o <path> ./core/go/cmd/buenzli`), set `BUENZLI_BIN` to its absolute path; it must match `SHA256SUMS` unless `BUENZLI_BIN_UNVERIFIED=1` (one warning per run). No Python is needed; commit the
output and run `mix buenzli.rules_sync --check` in CI. Each generated header names the pinned
commit, so a change of the dependency's `ref` or version runs `mix buenzli.rules_sync` and commits its
output in the same commit (otherwise `--check` fails on the next run). A `rules:` key left in `mix.exs` is refused
(exit 2); the 0.4.0 entry of the root `CHANGELOG.md` describes the conversion.

**Spec check.** `mix buenzli.spec_check <args>` is the pre-commit front end of the spec phase: it resolves the
`buenzli` binary exactly as `mix buenzli.rules_sync` does (same warnings, same one-line failure naming
`BUENZLI_BIN`, exit 2 and nothing run), then runs `buenzli spec-check --root <Mix project root> <args>` and forwards
stdout, stderr and the exit code (0 no findings, 1 findings, 2 usage or config error). The arguments go to the binary
verbatim and it parses them strictly (ELX-05); `--root` is added unless you pass your own. A gate alias:
`gate: [..., "buenzli.spec_check --staged"]`.

**Docs check.** `mix buenzli.docs_check [--root PATH]` is the docs guard of an Elixir project: it resolves the binary
like `mix buenzli.spec_check`, runs `buenzli docs check --root <Git root>` (or the given `--root`) and exits with the
binary's code (0 no findings, 1 findings, 2 usage or config error); outside a Git repository without `--root` it
exits 2. A gate alias: `gate: [..., "buenzli.docs_check"]`. From a project's own ExUnit test,
`Buenzli.Binary.run(args, opts)` runs the binary and returns `{output, exit_status}`.

**OTP applications.** With the dependency `runtime: false`, Mix prunes `:crypto`, `:public_key`, `:ssl` and `:inets`
from the code path. Every task that resolves the binary, and `Buenzli.Binary.run/2`, loads them first through
`Buenzli.Binary.ensure_apps!/0`; code of your own that calls `Buenzli.Binary.resolve/3` calls it first too. A missing
`:public_key` is reported as a missing OTP application, not as a CA store problem.

**CSS sources.** `mix buenzli.css_sources [--file PATH]...` backs JS-15: it reads every `@source "<path>";` and
`@source not "<path>";` line of the stylesheet (default `assets/css/app.css`; `@source inline(...)` is ignored),
resolves the path against the stylesheet's folder, cuts a glob at its first glob segment and checks that the literal
prefix exists. Tailwind itself skips a missing path with exit 0. Exit 0 all exist; 1 one line per missing path,
`<file>:<line>: @source path does not exist: <path>`; 2 a given file is missing. No binary and no Tailwind needed;
a gate alias: `gate: [..., "buenzli.css_sources"]`.

**Trying a local checkout.** `rules_sync` stamps each generated file with the playbook's
commit, so a path dependency (`path: "../clone"`) does not work: it carries no commit. Use a git
dependency on the clone instead, with a ref that exists there:
`git: "file:///abs/path/to/clone", ref: "<sha>", subdir: "stacks/elixir/checks"`,
then `mix deps.get`. Commit in the clone first; the dependency sees committed files only.

Work on the package itself: `cd stacks/elixir/checks && mix deps.get && mix test --warnings-as-errors`; the gate also
runs `mix format --check-formatted`, `mix compile --warnings-as-errors` and `mix credo --strict`
(no findings, no relaxed stock check).

### Using this package


- **`hex.audit` first in a mix alias.** Inside an alias, `hex.audit` must run before `format`
  or `compile`; otherwise Mix reports `task "hex.audit" could not be found` (seen with Mix 1.20 and Hex):

  ```elixir
  # mix.exs
  defp aliases do
    [
      gate: ["hex.audit", "format --check-formatted", "compile --warnings-as-errors", "credo --strict", "test --warnings-as-errors"]
    ]
  end
  ```

  The ELX-01 gate is both `mix compile --warnings-as-errors` and `mix test --warnings-as-errors`: test files are compiled by `mix test`, so only the second catches a warning there.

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
| NoReadInBroadcastHandler | a PubSub `handle_info/2` (and page callbacks) reads no database; for projects on the payload module (PAY-04); off for ping topics (PING-01), on in a hybrid project with `messages:` naming only the payload messages | `messages` (required, default `[]`: an empty list reports one issue per run, naming the switch-off `{Buenzli.Credo.NoReadInBroadcastHandler, false}` for a pure-ping project (PING-01); list only messages that carry data, never `{event, ids}` pings), `forbidden` (`MyApp.Repo.*`, `Ecto.Query.*`, `MyApp.*.get_*`, `MyApp.*.fetch_*`, `MyApp.*.list_*`), `allow` (calls a `forbidden` pattern matches that read no database, default `[]`), `page_behaviours`, `page_callbacks`, `derive_modules`, `depth`, `remote_depth` (hops into the project's other modules, default 0 = off; raise it only after measuring your project, see Precision) |
| NoWorkInRender | `render/1` and function components only format assigns | `allow`, `pure_names`, `context_prefix`, `forbidden` (clock calls) |
| NoContextCallInComponent | a components module composes no read model | `allow`, `pure_names`, `context_prefix`, `forbidden` |
| NoContextReadInUpdate | a LiveComponent's `update/2` reads no database on every parent render; a message clause (first argument a map pattern that does not bind the whole map and holds a value that is not a bare variable, `update(%{refresh: true}, socket)`; `update(%{id: id}, socket)` stays checked) is not reported | `context_prefix`, `allow`, `guards`, `depth` |
| StreamRowsInAssigns | stream rows are not kept in assigns too | `track_sources` (default `false`; also a field of the streamed variable and the assign the rows are read from, LV-11; advisory until measured) |
| StreamResetPlacement | an unmarked `reset: true` outside an allowed function, only when a `handle_info` clause reaches it (PUB-06, LV-12) or the rows are the append shape (`[item \| rest]` or `rest ++ [item]`, also inside `Enum.take/2`, `rest` read from the socket's assigns: add the one row with `stream_insert(socket, :name, item, at: 0, limit: n)`); a whole re-read of the list elsewhere is not reported; `stream(socket, :name, [], reset: true)` (a literal `[]`: clear, first paint) is never reported | `allowed_functions`, `allowed_name_parts`, `reach_from` (default `[]` = off; `[:handle_info]` also reports a marked reset a `handle_info` clause reaches, LV-12; with it set, a reset another listed function reaches is reported too), `reach_depth` (3), `reach_exempt_reasons` (`[]`, unchanged; only the opt-in reach mode reads it: a marker whose reason starts with one of these strings, such as `"position unknown:"`, stays exempt; with `[]` no marker silences a reached reset, so the opt-in message names the params). A marker silences the default report |
| NoFunctionInAssigns | no closures in assigns; a literal `fn` that captures no variable (equal on every render) is not reported; neither is the argument `&1` of a captured assign call | - |
| NoPollingTick | a LiveView does not poll | - |
| UnmarkedSelfTimer | a self-timer states why | `markers` |
| ForWithoutKey | `:for` over an assign carries `:key`; streams, slot entries (`slot :name` declared on the same function) and rows with an `id=` directly under a `phx-update="stream"` (or dynamic `phx-update={...}`) container, and `<.error :for={msg <- @errors}>` where the function declares `attr :errors, :list` (the `phx.new` `input/1`) pass; `message_components:` (default `["error", "errors"]`) names more such components (`<.name :for={msg <- @errors}>`, or a `:for` over `@errors` in a listed component's body); a `defp` helper's `attr :name, :list` that every use in the file feeds with slot entries (`<.helper name={@slot}>` from a function declaring `slot :slot`, or `helper(assigns)` from one declaring `slot :name` that does not rebind `assigns`) passes; a list replaced as a whole takes `for-key-ok:` | `message_components` (default `["error", "errors"]`; a project whose message component has another name, such as `error_line`, lists it) |
| ForBlockWithoutKey | no block `for` in HEEx (it cannot carry `:key`); a single-generator `for` over a declared `slot` (the `phx.new` table shape) passes; `for-ok:` | - |
| NoDynamicAttrSpread | no bare `{...}` part on a component tag (it turns change tracking off); `{@rest}` on a component call is reported too (marker `spread-ok: passthrough of declared globals`) | - |
| NoAssignsAsValue | the whole assigns is never one attribute value or an argument of a call in a HEEx expression (body `{...}`, EEx tag, attribute value; local or remote, piped or not; one-key reads allowed) | - |
| ComponentWithoutAttrs | a function component declares `attr`/`slot`; one whose head is the bare `assigns` and whose every read key is set by its own `assign(assigns, ...)` of a value that does not use `assigns` is not reported (`assign_new/3`, a pattern head such as `%{part: p} = assigns` and a bare `assigns` in the template do not count); only template code counts as a read (`{…}`, EEx tags, attribute values and spreads, read from their AST): an `@` in text, in a quoted attribute value or in a string literal, such as an email address, is no read | `follow_plain_calls` (default true: a private clause the module only calls as `name(assigns)` or `name(%{...})`, piped too, from callers that declare `attr`/`slot`, from `render/1` or from another such clause is not reported; a `<.name>` use, a capture, another argument, a caller without attrs, a public clause or a module with `embed_templates`/a `:view` module keeps it reported) |
| SizeGuard | template, LiveView, context and function size limits and an advisory 800-line cap for every file, with a shrinking allowlist | `allowlist`, `allowlist_file` (`config/size_allowlist.exs`; missing file: no entries), `excluded` (path prefixes skipped, data catalogs), `web_path`, `context_path`, `web_module`, `max_template`, `max_live_view`, `max_context`, `max_function`, `max_file` (800; `false` turns the cap off). To shrink an outlier, split only where a sub-module has its own coherent API and give it `@moduledoc false`; for a cohesive large context prefer an allowlist entry with a reason; never replace pattern-matched `handle_event/3` clauses with a runtime dispatcher (split through function components first, LiveComponents only where a part needs its own state and events) |
| OneWritePerEvent | one user action is one context write | `context_prefix`, `write_prefixes`, `depth` |
| BangInEvent | an event handler does not crash on a race (bang getters, bare `{:ok, _} =` on writes) | `context_prefix`, `contexts` (empty: every module under the prefix), `bang_prefixes`, `write_prefixes`, `depth`, `helper_modules`, `wrapper_modules` |
| SwallowedChangesetError | a form submit hands the changeset error back to the form | `context_prefix`, `write_prefixes`, `submit_events`, `submit_patterns`, `depth`, `dynamic_receivers`, `trust_specs` (default false: skip a write whose callee's `@spec`, in any file of the run, cannot return a changeset; the one-file hook sees only the edited file's specs, so it can report a site a full run skips) |
| CatchAllElse | a `with` whose head writes (FP-03) has no catch-all `else`; `scope: :any` reports every `with` | `scope` (`:writing` default, `:any`), `context_prefix`, `write_prefixes`, `write_calls` (`{Module, :fun}` extra writes), `depth` |
| NoCatchAllWithElse | every other catch-all `with` else clause; one exemption grammar with CatchAllElse | `disable_check` |
| CatchAllRescue | rescue named exceptions; a catch-all clause that ends by re-raising its exception (`reraise e, __STACKTRACE__`, `raise e`) is not reported | - |
| NoRawErrorInLogger | no `Exception.message/1` or `inspect(reason)` inside a Logger call; only the five conventional names are checked (a `cs` is NoRawErrorNearLogger's or review's); a reason proven an atom by the innermost clause that binds it (`when is_atom(reason)`, `reason in [:a, :b]`, `reason = :a`, a `case reason do :enoent ->` clause) passes; so does a reason bound as `{:error, reason}` by a clause matching only calls of a `safe_reason_calls` module (a `case` subject, a `<-` generator, or every `<-` of a `with` for its `else`) | `describe` (the helper the message names; default "the project's error-kind helper"), `safe_reason_calls` (`["File"]`; full module names as strings or module atoms, aliases expanded, an entry covers every function of the module and the modules under it, `File` never `FileStore`, so a context module is rarely valid; `{Module, :fun}` covers one function) |
| NoRawErrorInFlash | no `inspect(...)` or `Exception.message/1` in the message of a flash call or in a gettext binding (the rule NoRawErrorInLogger names, plus WRITE-05's one reason-to-message place); the same atom-proof and `safe_reason_calls` proof as NoRawErrorInLogger pass; marker `# raw-error-ok: <reason>` (on the flagged line or the call's first line); scope it with `files:` (the web layer); Elixir code only, `~H` templates are not scanned; advisory, not in the example config | `flash_calls` (`[{Phoenix.LiveView, :put_flash}, {Phoenix.Controller, :put_flash}, :put_flash]`; `:name` is a bare call, `{Module, :name}` a remote one, matched on the module's last segment), `gettext_calls` (`[:gettext, :dgettext, :ngettext, :dngettext, :pgettext]`), `describe` (as NoRawErrorInLogger), `safe_reason_calls` (`["File"]`, `{Module, :fun}` entries as in NoRawErrorInLogger) |
| NoRawErrorNearLogger | the forms NoRawErrorInLogger misses | `describe` (default "the project's error-kind helper"), `describers` |
| NoSystemClock | wall-clock reads go through the injectable clock | `calls`, `clock` (`MyApp.TimeSource.utc_now/0`), `marker_aliases` (`[]`; legacy spellings of `clock-ok`) |
| ExitCatchAll | a `GenServer.call` wrapper does not turn every exit into one error | - |
| NoIoInInit | `init/1` does no database, file or network work | `forbidden`, `depth` |
| GenServerCallInOwner | `GenServer.call/cast` only in the server's module | `server_uses` (`[GenServer, Phoenix.Channel]`; the modules whose `use` makes a module a server, a wrapper that itself does `use GenServer` written with its full name) |
| LowTrustEventGate | low-trust `on_mount` paths attach the per-event re-check | `depth`, `optional_mounts` |
| HelperWriteRecheck | every write of a delegated-role LiveView re-checks the actor | `authorize` (`MyAppWeb.Actor.authorize`), `context_prefix`, `write_prefixes`, `depth` |
| ControllerParamGuards | controller params bound from a string-keyed map carry an `is_*` guard; no fallback clause is asked for (no matching clause raises `Phoenix.ActionClauseError`, a 400) | `router` |
| UnboundedIdParse | ids from the page go through the bounded parser (advisory: below 80% in project B; see Precision) | `helper` (`MyAppWeb.Params.parse_positive/1`), `id_names` |
| NoTokenInLog | no tokens or secrets in logs | `patterns`, `except` |
| ForbiddenLocalHelper | a shared helper is not copied | `names`, `web_path` (default `lib/my_app_web/`, as SizeGuard; with `shapes` on and the placeholder left, one issue on line 1; `placeholders: :allow` skips it; where the shapes are read), `shapes` (default `[]`; `:blank_to_nil` and `:trim_params` in the web layer whatever the name, ECTO-02; advisory until measured) |
| NoProcessSleep | no `Process.sleep/1`, `:timer.sleep/1`; in tests TEST-01; `sleep(:infinity)` parks a process and is not reported | `allowed_files` (path suffixes, matched on whole path segments) |
| NoPrivateWaitHelper | tests use the shared wait helper | `names`, `helper` (`MyApp.TestWait.until/2`) |
| NoStatePeek | tests do not read private process state | `marker_aliases` (`[]`; legacy spellings of `state-peek-ok`), `follow_helpers` (default `true`; a call of a local `:sys.get_state` helper is a peek; `false` turns it off) |
| NoBareGetStateSyncInTests | a LiveView test does not sync with a bare `:sys.get_state(view.pid)`, discarded (`_ =`, `_state =`, a statement of a block but its last, or a pipe; the last expression of a block is its value, except in a `test`/`setup` body) (TEST-02) | `barrier` (`MyApp.TestSync.settle/2`); `# one-hop-ok: <reason>` |
| NoApplicationPutEnvInTests | no `Application.put_env` in tests (TEST-06); `test/test_helper.exs` (suite setup) is not reported | `exempt_moduletags` (`[]`; `[:integration]`; atom, keyword and list forms of `@moduletag`, which exempts its own module, `@describetag` its describe, `@tag` the next test); also `Application.delete_env`, `:application.set_env/unset_env`; the undo of a write (a `put_env` of a variable saved from `get_env`/`fetch_env`, or a `delete_env` of a key the same test put, inside `on_exit` or an `after` block; also one call into a local `def`/`defp` from there, a `case` unwrap `{:ok, old}` of a saved `fetch_env`, a literal module-alias key, and a delete of a key a test of the same module puts) is not reported; a put of a literal default in `on_exit` is not proven a restore and takes the marker; marker `# app-env-ok: <reason>` for a deliberate put in an `async: false` module |
| RenderSubmitWithValues | forms are filled through `form/3`, `render_submit/1` carries no values (TEST-16); `render_submit(view, "event")` and the qualified `Phoenix.LiveViewTest` form are read; the message names `put_submitter/2` as the way to set the clicked button's name and value; `# raw-event-ok: <reason>` exempts a test `form/3` cannot express (a hostile payload, a form not in the markup, a hidden input) | - |
| ForbiddenCall | a table of forbidden calls, keyword pairs and field reads per path scope: ECTO-11, ECTO-09, FP-12, OTP-09, OTP-14, OTP-15, OTP-16, OTP-19, OTP-20, TEST-13, UNSAFE-18, CFG-04, WEB-10, WEB-15, LV-08 | `rules` (default empty, the example config has the set; a table still holding `MyApp` reports once per file in scope, on line 1, `placeholders: :allow` skips that); per rule `id`, `message`, `calls` (default `[]`), `pairs`, `fields`, `locals`, `paths`, `except`, `marker`, `first_arg_var`, `skip_key_prefix`, `skip_pipe_from`, `skip_in`, `only_with_option`, `arity` (a non-negative integer, any other value reported on line 1; only calls with that many arguments, a pipeline step's piped argument counted, a capture by its written arity; TEST-13's row: `arity: 1`, marker `# perform-ok: <reason>`) (absent `paths`: every file; an unknown rule key is reported once on line 1) |
| UnsafeApi | every call of an unsafe API carries `# unsafe-ok: <category>: <reason>`; a non-literal SQL string is never allowed; every `sobelow_skip` carries its marker (UNSAFE-01, -03, -04, -06 to -17, -19; -11 and -14 through the opt-in `:path` and `:timing` detectors) | `categories` (default empty, the example config has the table; a row's `except_calls:` drops calls its `calls:` would match, so the example's decompression row skips compression and zlib cleanup calls; an `atom` row skips compile-time conversions (a macro body outside `quote`, function heads, module-body code; the `def`s inside a module-level `if`/`for` stay runtime; inside `quote` only a conversion of a literal) and a variable bounded by `in` a literal list until it is rebound; a table still holding `MyApp` reports once per file in scope, on line 1, `placeholders: :allow` skips that), `sobelow`, `detectors` (default `[:weak_hash, :ssrf, :redirect, :html]`, opt-in `:timing` and `:path`, `[]` turns all off; each reported in the UNSAFE-02 category of its name, `weak-hash` for `:weak_hash`; `:path` reports a `File` call only when a path argument traces to outside data in its function clause (web handler params, `params`/`*_params`, `conn.params` and siblings, a variable bound from them), never a server-built path; `:timing` skips a comparison of a side named like an identifier (`*_name`, `*_slug`, `*_id`, `.name`, `.slug`) with a side not named like a secret; `:ssrf` and `:redirect` take a URL with a literal scheme and host (or a leading module attribute) as fixed, also through a variable its function clause binds only to such a URL, and `:ssrf` reports a request on a client variable (`Req.get(client, url: "/x")`) because its base is unknown; sites a detector reports take `# unsafe-ok: <category>: <reason>` or a baseline refresh) |
| HandleInfoCatchAllViaHelper | a catch-all `handle_info/2` logs through one helper, directly or through a local function that does (OTP-17) | `helper` (`{MyApp.Messages, :ignore}`, or a list of such tuples), `exempt_on_mount` |
| InfinityNeedsReason | a wait with `:infinity` in the timeout position carries `# infinity-ok: <reason>` (OTP-07) | `calls` (`GenServer.call`/`multi_call`, `Task.await`/`await_many`/`yield`/`yield_many`, `Agent.get`/`update`/`get_and_update`; or `{pattern, index}`) |
| PhxClickOnlyOnButtonOrLink | `phx-click` only on a native control (A11Y-03); `role="button"` with a key binding and a non-negative `tabindex` (a window binding needs none) also passes | `allowed_tags` |
| NoInlineStyle | no inline `style=` in HEEx, for a CSP without `style-src 'unsafe-inline'` (WEB-22); a deliberate site takes `inline-style-ok:` | `csp_allows_inline_style` (default `true`: the message says the style will break when the CSP drops `'unsafe-inline'`; `false`: the CSP blocks it now) |

### Placeholder params

The defaults name `MyApp`/`MyAppWeb`/`my_app`. `config.credo.exs.example` sets every param whose
default names the placeholder (a test pins it), so the consumer replaces the `MyApp` values in one
file. Two kinds of param:

- **App-specific, required**: `context_prefix` (OneWritePerEvent, BangInEvent,
  SwallowedChangesetError, HelperWriteRecheck, CatchAllElse (default `scope: :writing`; `scope: :any`
  needs none), NoWorkInRender, NoContextCallInComponent,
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
it equals the defaults. In all four (CatchAllElse too) a name ending in `_changeset` is no
write, nor is a call into a schema module of the run: a module with `use Ecto.Schema`, or with
`use` of a project module whose `defmacro __using__` brings it in (quotes it outside any
branch, or, for `use Mod, :which`, selects a function `which` that quotes it; a quote outside
`__using__` does not count). The one-file hook sees only the edited file's schemas, so it can report a call that
a full run skips. A `forbidden:`/`allow:` pattern is `"Mod.fun"`,
`"Mod.prefix*"`, `"Mod.*"` or a glob with `*` inside (`"MyApp.*.get_*"`).

## Markers

One grammar, `# <name>-ok: <reason>` (HEEx `<%!-- <name>-ok: <reason> --%>`); the reason names the checkable fact it relies on (the markup, the type, the call a reviewer can look up), not a bare "does not apply"; a marker is a precision workaround, and a fix pass with more than about 20% of a check's sites marked gets an adversarial marker review first (`core/process/checks.md`, "Marker review"). The marker sits on the
flagged line, the line above, or anywhere in the comment block directly above it; a
bare marker does not exempt. A flagged line inside a multi-line element that `mix format`
keeps no comment in (a keyword value such as a multi-line `where:`, an `and` or `==`
chain, the right side of `=`) also takes the marker above that element, where the
formatter moves it (`Common.Anchors`). `UnsafeApi` also reads the span of the flagged call: for a site of a `categories:` row (not a detector site), a marker above any line from the call's line to its closing paren counts; where several calls with one trigger start on one line (one issue), the narrowest call's span counts. For a table or a detector site, a binding whose pipeline starts on the next line (`x =` then `|>` stages) takes the marker above the binding line, for the sites on the pipeline's own stage lines; a site inside the body of an `fn` in a stage needs its own marker. `Common.marked?/3` implements it once (and
`Common.marked_between?/4` for multi-line tags). NoPollingTick, the `raw_form_tags` ratchet,
ForWithoutKey (with the `for_without_key` ratchet), NoInlineStyle and the span and binding reads of UnsafeApi pass `previous_line: false`
(`Common.marked?/4`): their sites can follow each other, so a marker trailing one site must
not also exempt the next; there the marker sits on the flagged line or in the comment block
above. A marker counts only in a real comment: the same text inside a string, a charlist or
a heredoc does not (a HEEx `<%!-- --%>` marker counts in a `~H` sigil or a `.heex` file, not in an
Elixir string). A project's legacy spellings are a per-check `marker_aliases:` param (empty by default;
`config.credo.exs.example` shows `["system-clock"]` for NoSystemClock and `["internal"]` for
NoStatePeek, each still needs its reason); `app-env-ok:` exempts a deliberate `Application.put_env` in an `async: false` module (NoApplicationPutEnvInTests); `# one-hop-ok:` exempts a one-message
`_ = :sys.get_state(view.pid)` sync (NoBareGetStateSyncInTests); `inline-style-ok:` exempts a deliberate `style=` (NoInlineStyle, HEEx form, reason required); `for-key-ok:` exempts a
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

### Measured precision (0.5.0)

Precision = (TRUE + MARKER) / classified hits, per project: A and B are the two consuming
projects, C, D and F public Phoenix codebases, E a generated Phoenix 1.8 app, G two public
Phoenix libraries (general checks only). `–` no hits (or not run), `n/a` a
helper- or project-specific check without a counterpart, `s` a sanity sample of 10 or fewer
hits. A value is the measurement before the 0.5.0 fixes the note names. A default is on when
every project with hits clears 80% and at least 5 hits are classified in total. `hard` checks
are in `config.credo.exs.example`; `advisory` ones are not, except UnboundedIdParse, which the
example carries with its advisory note.

| Check | A | B | C | D | E | F | G | Status | Note |
|---|---|---|---|---|---|---|---|---|---|
| BangInEvent | – | – | 25% s | – | 100% s | 67% s | – | hard | rework planned (0.5.x) |
| CatchAllElse | – | 50% | 100% s | 50% s | 100% s | – | 100% | hard | default writing scope; B measured before the 0.5.0 verb list |
| CatchAllRescue | – | – | 100% s | 100% s | – | 100% s | 76% | hard | G's FP group (a clause that re-raises) removed in 0.5.0 |
| ComponentWithoutAttrs | 96% | 86% | 82% | 100% | 100% s | 97% | – | hard | an `@` in text or a string is no assign read (0.5.0-rc.3): 1 site removed in C, 1 in D, both static fragments the check exempts, so false positives (the 0.5.0 classification had counted them true); A: field report (rc.2), 28 sites, 1 FP of this kind, now not reported (as reported, not measured); a private clause called only as `name(assigns)` from `render/1` or a declared component is not reported (0.5.0-rc.3, `follow_plain_calls`): 2 sites removed in C, 1 in D, all false positives, no true site lost (C before 79%, D 88%); C's remaining false positives are 5 public clauses of the same shape, still reported; a LiveView or LiveComponent without `render/1` counts as having external templates (its colocated `.html.heex`), which changes no site in C or D |
| ControllerParamGuards | – | – | 50% s | 33% | 50% s | 38% s | – | hard | every FP was the fallback-clause half, dropped in 0.5.0 |
| ExitCatchAll | – | – | 100% s | 100% s | – | 100% s | 100% | hard |  |
| ForBlockWithoutKey | – | 93% | 100% s | 70% s | – | 100% s | – | hard | rework planned (0.5.x) |
| ForWithoutKey | ≥75% | 93% | 94% | 100% | – | 100% s | – | hard | every site of C and D read (0.5.0-rc.3): `message_components:` with its default `["error", "errors"]` removes D's one false positive, an `errors/1` component (D 98% → 100%, no true site lost); C's one false positive, upload error strings in a private clause without attrs, stays (a marker is the path); a slot-fed private helper, the wider rebind reading (`with`, `case` and pattern heads) and the colocated-template rule for LiveViews without `render/1` change no site in C or D; A: field report (rc.2), at least 184 of 245 sites needed a key (as reported, not measured) |
| ForbiddenCall | n/a | 93% | 100% | 100% | – | 80% s | – | hard | ECTO-11 through an alias a `use` injects (0.5.0-rc.3): 12 new sites in C, 110 in D, all true; every non-exempt `Repo.transaction(` site of C and D now reported; A measured 36% recall in its tests before; TEST-13 with `arity: 1` (0.5.0-rc.3): C 65% → 100% from the scope decision (the row matches TEST-13's `perform/1` wording; 56 `perform/2` and `perform/3` test seams are out of scope by design, not false alarms; 105 `perform/1` calls kept), D 100% (15 of 15, unchanged), no `perform/1` site lost in either; A had renamed a `perform/2` seam to get past the row |
| ForbiddenLocalHelper | 0% s | 46% | 100% s | 0% s | – | 100% s | – | hard (`names:`); `shapes:` opt-in | `shapes:` below the bar in A and B |
| GenServerCallInOwner | – | 100% s | – | – | – | 100% s | 44% s | hard | G's FP group (`use Phoenix.Channel`) removed in 0.5.0 |
| HandleInfoCatchAllViaHelper | – | 100% s | n/a | n/a | – | n/a | n/a | hard | helper-specific; rework planned (0.5.x) |
| HelperWriteRecheck | 100% s | – | n/a | n/a | n/a | n/a | – | hard | helper-specific |
| InfinityNeedsReason | – | – | 100% s | – | – | 100% s | 100% s | hard |  |
| LowTrustEventGate | – | – | 0% s | – | 0% s | 0% s | – | hard | rework planned (0.5.x) |
| NoApplicationPutEnvInTests | 57% | 100% s | 93% | 83% | – | 60% | 84% | hard | F's and G's FP group (`test/test_helper.exs`) removed in 0.5.0 |
| NoAssignsAsValue | 100% | 100% | 100% s | 100% s | – | 100% s | – | hard |  |
| NoBareGetStateSyncInTests | n/a | – | n/a | n/a | n/a | n/a | n/a | hard | helper-specific |
| NoCatchAllWithElse | – | – | – | – | – | – | – | hard | folded with CatchAllElse |
| NoContextCallInComponent | – | 17% | 30% s | 0% s | – | 33% s | – | hard | rework planned (0.5.x) |
| NoContextReadInUpdate | – | 87% | 42% | – | – | 40% | – | hard | rework planned (0.5.x) |
| NoDynamicAttrSpread | – | 100% | 30% s | 100% s | 0% s | 50% s | – | hard | rework planned (0.5.x) |
| NoFunctionInAssigns | – | 67% s | – | – | – | – | – | hard |  |
| NoInlineStyle | – | 100% | 0% s | 0% s | – | 0% s | – | hard (CSP projects) | C, F send no style CSP (premise absent); D's group (a component's `style={@style}`) removed in 0.5.0 |
| NoIoInInit | – | 0% s | 100% s | – | – | 100% s | 100% s | hard |  |
| NoPollingTick | 100% s | 80% s | – | 100% s | – | 100% s | – | hard | a tuple tagged with a module is keyed by the module plus the atom after it (0.5.0-rc.3): C has no hit, D's 2 sites are atom-tagged (unchanged); A: field report (rc.2), 5 sites, 1 FP (two messages of one module tag merged), now not reported (as reported, not measured) |
| NoPrivateWaitHelper | – | n/a | n/a | n/a | – | n/a | n/a | hard | helper-specific |
| NoProcessSleep | – | 100% s | 90% s | 100% s | – | 80% s | 62% | hard | C's, F's and G's FP group (`sleep(:infinity)`) removed in 0.5.0 |
| NoRawErrorInFlash | – | – | – | 100% s | – | – | – | advisory | unmeasured (2 hits); not in the example |
| NoRawErrorInLogger | – | 64% | 100% s | 100% s | – | 100% s | n/a | hard | B's FPs (posix reason, document-edit errors): `safe_reason_calls` (0.5.0-rc.2); re-measure on B's next pin |
| NoRawErrorNearLogger | – | 100% s | – | n/a | – | 100% s | – | hard |  |
| NoReadInBroadcastHandler | 20% s | 100% | 0% s | n/a | – | 100% s | – | hard |  |
| NoStatePeek | 100% | 97% | – | 100% s | – | – | – | hard | `follow_helpers:` on by default |
| NoSystemClock | n/a | n/a | n/a | n/a | n/a | n/a | n/a | hard | clock-specific |
| NoTokenInLog | – | – | 0% s | 0% s | – | – | – | hard |  |
| NoWorkInRender | – | 20% | 50% s | 10% s | – | 0% s | – | hard | rework planned (0.5.x) |
| OneWritePerEvent | 83% s | 17% | 100% s | – | 100% s | 60% s | – | hard | B measured before the 0.5.0 verb list; `*_changeset` names and calls into schema modules are no writes (0.5.0-rc.3): C keeps its 2 sites (one names a schema call fewer), D has no hit; A: field report (rc.2), 7 sites, 2 FP, the `*_changeset` one now not reported, `copy_*` kept (as reported, not measured); rework planned (0.5.x) |
| PhxClickOnlyOnButtonOrLink | – | – | 33% s | 100% s | 100% s | 90% s | – | hard |  |
| RenderSubmitWithValues | 73% | 100% | 100% s | 100% s | 100% s | 100% s | – | hard |  |
| SizeGuard | 93% | 100% | 100% s | 100% s | 100% s | 100% s | – | hard |  |
| StreamResetPlacement | – | 100% | – | – | 100% s | – | – | hard | A: field report (rc.2, as reported, not measured), not in the A cell because its basis differs. The generic default of rc.2 and rc.3 reported mostly whole re-reads: rc.2 counted 15 sites, 2 true and 13 marked full re-reads after a filter change, a cursor jump or a page load (13% if the marked re-reads count as false alarms); rc.3 counted 2 true of 14 (14%), the others whole re-reads after those causes or a coalesced ping. Owner decision, 0.5.0-rc.4: the default is narrowed to the `handle_info` path and the append shape. The narrowed default is unmeasured (A: both known true sites would be reported). The opt-in `reach_from: [:handle_info]` path reports a marked reset a `handle_info` clause reaches, with a PUB-06 message since 0.5.0-rc.3; on A: 2 marked hits, 0 of 2 true, under the 5-hit minimum. C, D and F have no reported site (F's one `reset: true` is in `update/2`), so the `reach_from` default (`[]`) is unmeasured and unchanged. Re-measure on A's next pin and on any public app with a reset site; below 80% with at least 5 hits it becomes `advisory` by the bar above |
| StreamRowsInAssigns | – | 100% s | – | – | – | – | – | hard; `track_sources:` opt-in | `track_sources:` unmeasured (4 hits) |
| SwallowedChangesetError | 25% s | 33% s | 0% s | – | – | 33% s | – | hard | A: field report (rc.2), 4 sites, 3 FP (calls whose spec returns only atom codes). Opt-in `trust_specs:` (the callee's `@spec` from any file of the run, 0.5.0-rc.3): C's 3 sites call functions without a spec (unchanged), D has no hits, so C and D cannot measure it; A reports 3 of 4 sites skipped, not measured; calls into schema modules are no writes (0.5.0-rc.3): C's site count is unchanged (one site now names `Repo.update` instead of a schema's changeset builder); rework planned (0.5.x); rc.7: `trust_specs:` follows `defdelegate` facades; C and D: 0 sites fewer with `trust_specs: true` (no `defdelegate` facade on a write path of a submit handler), default counts unchanged |
| UnboundedIdParse | – | 37% | n/a | – | – | – | – | advisory | no single pattern lifts it (ids matched against loaded rows, topic names, bounded inputs) |
| UnmarkedSelfTimer | – | 100% | 100% s | 100% s | – | 100% s | – | hard |  |
| UnsafeApi (table, Sobelow) | 100% | 93% | 93% | 77% | – | 75% | 53% | hard | D's, F's and G's FP groups (compression calls, compile-time and bounded atoms) removed in 0.5.0; the marker span and binding-line reads (0.5.0-rc.3) change no site in C or D, which hold no `unsafe-ok` marker |
| UnsafeApi `:weak_hash`, `:ssrf`, `:redirect`, `:html` | – | 100% | 100% | 100% | – | 100% | 96% | hard (default) | 117 sites classified in C-G, 1 FP |
| UnsafeApi `:timing` | 0% s | 0% s | 50% s | – | – | 0% s | – | opt-in | 14% in C-G; A's `digest` group removed in 0.5.0 |
| UnsafeApi `:path` | – | – | – | 100% s | – | 100% s | – | opt-in | unmeasured (2 hits) |
| Credo LeakyEnvironment | – | – | – | – | – | – | 100% s | advisory, recommended | unmeasured (3 hits); not in the example |
| Credo UnsafeToAtom | – | 57% s | 50% s | 100% | – | 83% | 34% | advisory, recommended | misreads compile-time atoms (a Credo built-in); not in the example |

Legend: `hard` means on in `config.credo.exs.example`. A hard row below 80% was hard before
0.5.0; the precision bar decides a flip of a default, not a removal (owner decision). The
rows marked "rework planned (0.5.x)" stay hard in 0.5.0 and are reworked in 0.5.x; the other
rows below 80% are candidates for the same review. `s` = sanity sample of 10 or fewer hits,
`n/a` = helper- or project-specific check without a counterpart in that project, `–` = no
hits or not run.

### Known limits (0.5.0)

- UnsafeApi `atom` rows: a variable bounded by `in` a literal list stays bounded when a
  `fn`, `for`, `case` or `with` clause binds the same name again; only `=` ends the bound.
  Shadowing a guarded name this way passes a conversion of data unreported (planned fix 0.5.x).
- UnsafeApi `:html`: a literal keyword-shaped list `[{:safe, v}]` is not reported; in the AST
  it cannot be told from the keyword pair `f(safe: v)`, which is not HTML.
- UnsafeApi `atom` rows: a rebinding `v = expr` ends a bound only as a direct statement of a
  block; a rebinding nested in another expression (`log(v = g())`) does not, so a later
  conversion of `v` stays unreported. Accepted: telling the two apart needs real data flow, and
  the shape is rare.
- ForbiddenLocalHelper and SizeGuard: `web_path:` is a plain path prefix. Written without the
  trailing slash (`lib/my_app_web`) it also matches a sibling folder that starts with the same
  text (`lib/my_app_web_extras/`). Write the slash.
- UnsafeApi `:path` detector: a variable tainted by `conn` is followed by name, not by data flow.
  A `case` clause that binds the variable, an anonymous function over the params and a
  `%Plug.Conn{} = conn` function head are not understood as new bindings, and any two-argument
  function whose first argument is `conn` taints its second argument. Unmeasured (2 hits); read
  the hits before trusting a miss.

### How the checks were tightened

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
  `derive_modules:` count as handlers. `remote_depth:` (default 0) follows calls into other
  modules of the project through one index per run; measured on two projects at depth 3 it had
  33% precision on project A and, on project B (a ping-reread project, where the check is off and
  these re-reads are required), 42 new hits, all real reads; project A is below the 80% bar for a default, so the check stays local and PAY-04
  asks for the cross-module review.
- UnboundedIdParse: `id_names:` globs; only parses of ids (argument, result binding,
  function name) fire.
- ControllerParamGuards: `router:` (path segments of the action are exempt); sub-maps
  bound by a map pattern need no guard.
- NoTokenInLog: share codes are not in the default `patterns:`.
- LowTrustEventGate: `optional_mounts:` (`mount_current_*`).
- ForbiddenLocalHelper: per-name `body:` and `except_paths:`.
- SwallowedChangesetError: only submit handlers (`phx-submit` events of the module,
  `submit_events:`, `submit_patterns:`); `dynamic_receivers:` (`a.store.save`);
  write-name prefixes and local calls followed to `depth:` 4; `trust_specs:` (opt-in) reads the
  callee's `@spec` from every file of the run (a spec index built once per run, like
  NoReadInBroadcastHandler's `remote_depth:`); a callee without a spec is checked.
  A callee that is a `defdelegate` without its own `@spec` takes the spec of its target
  (through further `defdelegate`s, up to 8 hops), when the target's file is in the run.
- OneWritePerEvent: a capture is one write; the shared `write_prefixes:` list.
  The shared default leaves out `resolve`, `open` and `pick` (lookups as often as writes) and holds `accept`, `dismiss`, `find_or_create` and `get_or_create`; a project
  whose own verbs write adds them through `write_prefixes:`. CatchAllElse: a capture `&Mod.fun/1`
  returned or passed is a value, not a call of `Mod.fun`.
- NoStatePeek: a variable bound to the state is tracked within one body.
- NoIoInInit: captures stored as data are not followed. NoRawErrorNearLogger:
  `describers:`. NoPrivateWaitHelper: wrappers of the shared helper are fine.
  StreamResetPlacement: `open`/`show` names. UnmarkedSelfTimer: a reason above the
  function head counts. StreamResetPlacement: only a literal `[]` is exempt; a variable that may
  be empty is still reported. A clear with `[]` followed by a refill outside a filter change is
  no longer reported either.
- NoApplicationPutEnvInTests: the undo of a write in the same test or setup (restore of a value bound
  directly from a `get_env`/`fetch_env` of the same app and key, delete of a key the test put, in `on_exit` or `after`) is not a second finding; the put
  itself is. Also followed: one local helper called from `on_exit`/`after` (a `delete_env` of a key the
  module puts; a `put_env` of a parameter under a key the module reads, when every call of that
  helper sits in an undo block and passes a variable saved from a read of the same app and key), the `case` unwrap
  `{:ok, old}` of a saved `fetch_env`, a literal module-alias key, and a setup `on_exit` delete of a key
  a test of the module puts. A put of a literal default in `on_exit` is not proven a restore: the
  site takes `# app-env-ok: <default>`.
- ComponentWithoutAttrs: a component that assigns every key it reads itself has no input to
  declare. NoFunctionInAssigns: a literal `fn` without a captured variable is the same value on
  every render. The ComponentWithoutAttrs test is on the definition, not on the call sites
  (`<.x />`): a key the function assigns itself overwrites a passed one, so the effect is the
  same; assigns inside an `if`/`case` branch count for every branch (cost if wrong: one branch
  that leaves a key to the caller is not seen).
- GenServerCallInOwner: a server written through a wrapper (`use MyApp.Server`) is an owner once
  the wrapper is in `server_uses:`; the default also holds `Phoenix.Channel` (a channel is a GenServer).
- NoContextReadInUpdate: a message clause of `update/2` (a map pattern as the first argument,
  not bound as a whole, with a literal, tuple or map value) is reached by `send_update/3`, not by a
  parent render. Cost if wrong: a parent-render clause that matches a literal value is not seen.
- NoCatchAllWithElse: folded with CatchAllElse (`disable_check:`); see its explanation.

Checks added later (measured on project A, then tightened; every row was read hit by hit):

- ForbiddenCall: a table, so each rule is measured on its own. ECTO-11 (`Repo.transaction`)
  skips a pipeline that starts at `Ecto.Multi` (`skip_pipe_from:`): those were the legitimate
  sites of the first measurement. A call written with a bare segment (`Repo.transaction`) that
  is the last segment of a row's module counts as that module when the file neither aliases nor
  defines the segment: a `use` (a case template, `use MyAppWeb, :live_view`) injects the alias,
  which the file does not show; the same holds for the root of a `skip_pipe_from` pipeline
  (`Multi.new()`). Glob rows such as `MyApp.*.perform` keep the written name, and so does a
  segment that is a loadable top-level module (`Supervisor.start_child` is not
  `Task.Supervisor.start_child`). Cost if wrong: a bare segment that a `use` aliases to a module
  other than the configured one is reported, or exempted at a pipeline root; FP-12 (`Req.*!`) is scoped to runtime code minus mix tasks, where a raised
  error is the CLI's failure report (cost if wrong: a bang in a mix task goes unflagged);
  OTP-09 skips `Task.start_link` inside `def start_link/1` (`skip_in:`), the start function of
  a supervised child; OTP-14 flags a `:public` `:ets.new` (`only_with_option:`; an options list that is not a
  literal counts as public) and takes `# ets-ok:`; OTP-20 exempts `"$"`-prefixed keys; TEST-13 matches only `perform/1` (`arity: 1`, the `Oban.Worker` callback, piped argument counted), so a `perform/2` that takes a runner as a test seam is not reported, and takes `# perform-ok: <reason>` (cost if wrong: a `perform/N` seam (N≠1) bypasses `perform_job/3`'s checks unflagged). Rules that guard a shape that does not occur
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
- NoInlineStyle: a `style=` string on a component call counts like one on an HTML tag (a
  component's `style={@style}` or other non-string expression is its own attribute and passes); `<style>`
  elements are out of scope.
- NoProcessSleep absorbed a near-duplicate check (`allowed_files:`) and SizeGuard another
  (`excluded:`, and `max_file:`, the advisory 800-line cap for every file in scope that a
  separate module-size check used to carry; a module already over a module limit is
  reported once, for that limit), so one rule has one reporter.

`Buenzli.Ratchets`: raw forms and inline `to_form` forms counted in HEEx only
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
per-file ratchet, `config/buenzli_baseline.exs` (or the path in
`BUENZLI_BASELINE_FILE`). `BUENZLI_BASELINE=off mix credo --format json` gives the
raw counts; `mix buenzli.credo_baseline --write` writes the file, `--check` fails
when an entry can be lowered or rose.

Every check reaches the baseline through `Common.finish/4` (a package test runs each check on a
fixture with a baseline allowance and fails for a check that ignores it). Two exceptions to
read: UnsafeApi's non-literal SQL hits are hard on purpose and never baselined; SizeGuard's
`size_allowlist.exs` entries are its own shrinking list, and its remaining outliers go through the
baseline as well.

Licence: MIT, see the root [LICENSE](../../../LICENSE); adapted third-party wording:
[THIRD-PARTY-NOTICES.md](../../../THIRD-PARTY-NOTICES.md).
