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
- `lib/buenzli/`: `Ratchets`, `LiveAssert`, `QueryBudget`, `SchemaAssert`, `CredoConfig`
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

The package requires `:credo` `~> 1.7`, at least 1.7.16, and Elixir `~> 1.20`; the project lists `:credo` itself, with the same `only:` and `runtime: false`.

Credo loads checks from compiled dependencies, so nothing is copied into the project.
Copy `config.credo.exs.example` to `config/.credo.exs` and replace `MyApp`/`my_app` (a check whose
app-specific param still holds the placeholder reports an issue that names the param, see
"Placeholder params"), then run `mix format`. Credo reads `./config/.credo.exs` after `./.credo.exs` and appends
`checks.extra`, so the main config stays untouched. Every check is scoped explicitly with `files:`
(UnreadSourceFile, which looks at the whole run, is the exception).

**Seeds and migrations.** In the example, ForbiddenCall (its ECTO-11 row only) and UnsafeApi also cover
`priv/repo/`. A check's `files:` only filters what the run has read, and Credo's default run does not read
`priv/`, so add `"priv/repo/"` to `files: %{included: [...]}` in the project's own `.credo.exs` (create it
with `mix credo.gen.config` if there is none). Not in `config/.credo.exs`: a `files:` there replaces the
project's list. Credo's built-in checks then read these files too, and the baseline holds none of their
findings (one public app: 168, nearly all in migrations). A second repo (`priv/<name>/`) or an
umbrella app (`apps/<app>/priv/repo/`) needs its own entry here and in the two checks' `files:` (and in
the ECTO-11 row's `paths`). The plugin's Credo hook names the edited file, so it reports on a
`priv/repo/` edit without the entry.

Generate `.claude/rules/` with `mix buenzli.rules_sync`: `buenzli fetch-rules --init` writes the
`buenzli.toml` at the project root, or copy `buenzli.toml.example`, which shows every key. The playbook is the
dependency's checkout, so there is no `repo`, `ref` or `playbook:` key. The task runs `buenzli fetch-rules`
and needs the binary. The package downloads the one of the pinned version, checks it against the `SHA256SUMS` of the pinned commit and caches it in `_build/<env>/buenzli/<version>/`. On an air-gapped machine, or with a binary you built (`go build -o <path> ./core/go/cmd/buenzli`), set `BUENZLI_BIN` to its absolute path; it must match `SHA256SUMS` unless `BUENZLI_BIN_UNVERIFIED=1` (one warning per run). No Python is needed; commit the
output and run `mix buenzli.rules_sync --check` in CI (CRLF line ends of a Windows checkout are not drift). Each generated header names the pinned
commit, so a change of the dependency's `ref` or version runs `mix buenzli.rules_sync` and commits its
output in the same commit (otherwise `--check` fails on the next run). A `rules:` key left in `mix.exs` is refused
(exit 2); the 0.4.0 entry of the root `CHANGELOG.md` describes the conversion.

**Moving to a new release.** With a tag pin, `buenzli refresh` (the binary of the new release) moves
the `tag:` in `mix.exs`, runs `mix deps.update buenzli_elixir`, `mix deps.get` and `mix buenzli.rules_sync`
in a temporary worktree and commits `mix.exs`, `mix.lock` and `.claude/rules/` on a branch of its own. A
`buenzli.toml` from before 0.15 is rewritten there too (`mix buenzli.rules_sync --convert`), and the report says what
was kept.
The first run compiles all dependencies there. Read the diff, merge, then run `mix deps.get` in each
checkout. It refuses, with the steps by hand, what it cannot move safely, a sha or branch pin included
([how it works](../../../core/process/rule-delivery.md#using-the-generators)).

**Spec check.** `mix buenzli.spec_check <args>` is the pre-commit front end of the spec phase: it resolves the
`buenzli` binary exactly as `mix buenzli.rules_sync` does (same warnings, same one-line failure naming
`BUENZLI_BIN`, exit 2 and nothing run), then runs `buenzli spec-check --root <Mix project root> <args>` and forwards
stdout, stderr and the exit code (0 no findings, 1 findings, 2 usage or config error, 3 no findings and a file that could
not be checked). The arguments go to the binary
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
The HEEx checks read the `~H` sigils of `.ex` files only. Credo does not read templates: it parses
every file as Elixir and leaves out one that is not, so a glob for `.heex` files in `included:` has
no effect but a warning. The `for_without_key` and `raw_form_tags` ratchets do read `.heex` files.

| Check | Rule | Params |
|---|---|---|
| UnreadSourceFile | every `.ex` and `.exs` file of the run was read. Credo leaves out a file that does not parse, or not within `parse_timeout`, prints its name and exits 0; this check reports it, so the run fails. No marker and no baseline entry (see [Baseline](#baseline)). For a timeout on a loaded machine set `parse_timeout: 60_000` (Credo's default: 5000 ms) in the Credo config, beside `checks:`, as the example config does; a `config/.credo.exs` value overrides the one in `.credo.exs`. A file that is not meant to parse goes in `files: excluded:` of `.credo.exs`. The issue has no line, so the SARIF output (`--format sarif`) of a run with an unread file has `startLine` null | - |
| NoReadInBroadcastHandler | a PubSub `handle_info/2` (and page callbacks) reads no database; for projects on the payload module (PAY-04); off for ping topics (PING-01), for a hybrid project with `messages:` naming only the payload messages (advisory: no hit to judge it by; see Precision) | `messages` (required, default `[]`: an empty list reports one issue per run, naming the switch-off `{Buenzli.Credo.NoReadInBroadcastHandler, false}` for a pure-ping project (PING-01); list only messages that carry data, never `{event, ids}` pings; a tag the file only sends to itself with `self()` is no broadcast), `forbidden` (`MyApp.Repo.*`, `Ecto.Query.*`, `MyApp.*.get_*`, `MyApp.*.fetch_*`, `MyApp.*.list_*`; names the candidates, and only a call seen to reach the database is reported), `allow` (calls a `forbidden` pattern matches that read no database per event, default `[]`), `page_behaviours`, `page_callbacks`, `derive_modules`, `depth`, `remote_depth` (hops into the project's other modules, default 0 = off; raise it only after measuring your project, see Precision) |
| NoWorkInRender | `render/1` and function components only format assigns; a call into the domain is reported unless its function, followed through the files of the run, only computes from its arguments (advisory: below 80% on public apps; see Precision) | `allow`, `pure_names`, `context_prefix`, `forbidden` (clock calls) |
| NoContextCallInComponent | a components module composes no read model; reads the callee as NoWorkInRender does and skips a function that takes the socket and gives it back (advisory: below 80% on a public app; see Precision) | `allow`, `pure_names`, `context_prefix`, `forbidden` |
| NoContextReadInUpdate | a LiveComponent's `update/2` reads no database on every parent render (LV-46); a call whose function only computes from its arguments, a read behind a condition on what changed and a message clause (first argument a map pattern that does not bind the whole map and holds a value that is not a bare variable, `update(%{refresh: true}, socket)`; `update(%{id: id}, socket)` stays checked) are not reported (advisory: below 80% on public apps; see Precision) | `context_prefix`, `allow`, `guards`, `depth` |
| StreamRowsInAssigns | stream rows are not kept in assigns too | `track_sources` (default `false`; also a field of the streamed variable and the assign the rows are read from, LV-11; advisory until measured). Advisory, not in the example |
| StreamResetPlacement | an unmarked `reset: true` outside an allowed function, only when a `handle_info` clause reaches it (PUB-06, LV-12) or the rows are the append shape (`[item \| rest]` or `rest ++ [item]`, also inside `Enum.take/2`, `rest` read from the socket's assigns: add the one row with `stream_insert(socket, :name, item, at: 0, limit: n)`); a whole re-read of the list elsewhere is not reported; `stream(socket, :name, [], reset: true)` (a literal `[]`: clear, first paint) is never reported | `allowed_functions`, `allowed_name_parts`, `reach_from` (default `[]` = off; `[:handle_info]` also reports a marked reset a `handle_info` clause reaches, LV-12; with it set, a reset another listed function reaches is reported too), `reach_depth` (3), `reach_exempt_reasons` (`[]`, unchanged; only the opt-in reach mode reads it: a marker whose reason starts with one of these strings, such as `"position unknown:"`, stays exempt; with `[]` no marker silences a reached reset, so the opt-in message names the params). A marker silences the default report. Advisory, not in the example |
| NoFunctionInAssigns | no closures in assigns; a literal `fn` that captures no variable (equal on every render) is not reported, nor one that captures only locals bound to a literal or a module attribute; neither is the argument `&1` of a captured assign call | - |
| NoPollingTick | a LiveView does not poll | - |
| UnmarkedSelfTimer | a self-timer states why | `markers` |
| ForWithoutKey | `:for` over an assign carries `:key`, in `~H` (comments are not read); streams, slot entries (`slot :name` declared on the same function) and rows with an `id=` directly under a `phx-update="stream"` (or dynamic `phx-update={...}`) container, and `<.error :for={msg <- @errors}>` where the function declares `attr :errors, :list` (the `phx.new` `input/1`) pass; `message_components:` (default `["error", "errors"]`) names more such components (`<.name :for={msg <- @errors}>`, or a `:for` over `@errors` in a listed component's body); a `defp` helper's `attr :name, :list` that every use in the file feeds with slot entries (`<.helper name={@slot}>` from a function declaring `slot :slot`, or `helper(assigns)` from one declaring `slot :name` that does not rebind `assigns`) passes; a list replaced as a whole takes `for-key-ok:`; a template or component module only controllers render passes (see Limits) | `message_components` (default `["error", "errors"]`; a project whose message component has another name, such as `error_line`, lists it) |
| ForBlockWithoutKey | no block `for` in HEEx (it cannot carry `:key`; LV-47); a single-generator `for` over a declared `slot` (the `phx.new` table shape) passes; so does a template or component module only controllers render (see Limits); `for-ok:` | - |
| NoDynamicAttrSpread | no bare `{...}` part on a component tag (it turns change tracking off); `{@rest}` on a component call is reported too (marker `spread-ok: passthrough of declared globals`) | - |
| NoAssignsAsValue | the whole assigns is never one attribute value or an argument of a call in a HEEx expression (body `{...}`, EEx tag, attribute value; local or remote, piped or not; one-key reads allowed) | - |
| ComponentWithoutAttrs | a function component declares `attr`/`slot`; one whose head is the bare `assigns` and whose every read key is set by its own `assign(assigns, ...)` of a value that does not use `assigns` is not reported (`assign_new/3`, a pattern head such as `%{part: p} = assigns` and a bare `assigns` in the template do not count); only template code counts as a read (`{…}`, EEx tags, attribute values and spreads, read from their AST): an `@` in text, in a quoted attribute value or in a string literal, such as an email address, is no read | `follow_plain_calls` (default true: a private clause the module only calls as `name(assigns)` or `name(%{...})`, piped too, from callers that declare `attr`/`slot`, from `render/1` or from another such clause is not reported; a `<.name>` use, a capture, another argument, a caller without attrs, a public clause or a module with `embed_templates`/a `:view` module keeps it reported) |
| SizeGuard | template, LiveView, context and function size limits and an advisory 800-line cap for every file, with a shrinking allowlist | `allowlist`, `allowlist_file` (`config/size_allowlist.exs`; missing file: no entries), `excluded` (path prefixes skipped, data catalogs), `web_path`, `context_path`, `web_module`, `max_template`, `max_live_view`, `max_context`, `max_function`, `max_file` (800; `false` turns the cap off). To shrink an outlier, split only where a sub-module has its own coherent API and give it `@moduledoc false`; for a cohesive large context prefer an allowlist entry with a reason; never replace pattern-matched `handle_event/3` clauses with a runtime dispatcher (split through function components first, LiveComponents only where a part needs its own state and events) |
| OneWritePerEvent | one user action is one context write; a callee that, followed through the files of the run, writes nothing (a changeset or struct builder) is none | `context_prefix`, `write_prefixes`, `depth` |
| BangInEvent | an event handler does not crash on a race (bang getters, bare `{:ok, _} =` on writes); not a bang whose ids come from `socket.assigns`, code a `rescue` handles, or `:ok =` on a callee that only returns `:ok` | `context_prefix`, `contexts` (empty: every module under the prefix), `bang_prefixes`, `write_prefixes`, `depth`, `helper_modules`, `wrapper_modules` |
| SwallowedChangesetError | a form submit hands the changeset error back to the form; passing it to `to_form`, a `form` or `changeset` assign, `Repo.rollback/1` (in a transaction whose result a `case` or `with` reads) or a local function that does one of these is no swallow, and that `case` on a transaction that rolls back the changeset of a write is judged like one on the write (advisory: below 80% in a consuming project; see Precision) | `context_prefix`, `write_prefixes`, `submit_events`, `submit_patterns`, `depth`, `dynamic_receivers`, `trust_specs` (default true: skip a write whose callee's `@spec`, in any file of the run, cannot return a changeset; the one-file hook sees only the edited file's specs, so it can report a site a full run skips) |
| CatchAllElse | a `with` whose head writes (FP-03; a callee that the files of the run show to write nothing is no write) has no catch-all `else`: every unguarded `else` clause that drops the reason (`_`, `_name`, a variable the body does not use, `{:error, <such a variable>}`); `scope: :any` reports every `with` | `scope` (`:writing` default, `:any`), `context_prefix`, `write_prefixes`, `write_calls` (`{Module, :fun}` extra writes), `depth` |
| NoCatchAllWithElse | in every `with`, read-only ones too: an unguarded `_`, `_name`, unused variable or `{:error, _}` `else` clause, except a trailing `_`, `_name` or `{:error, _name}`, which is left to CatchAllElse (so in a read-only `with` neither reports it, by default); in a writing `with` an unused variable, and a `_`, `_name` or `{:error, _name}` clause before the last, are reported by both; an unused variable inside `{:error, ...}` without `_` is CatchAllElse's alone; one exemption grammar with CatchAllElse. Advisory, not in the example and not blocking in the hook: with it off, CatchAllElse (in the example and blocking) still reports the catch-alls of a writing `with`; one in a read-only `with` is left to review | `disable_check` |
| CatchAllRescue | rescue named exceptions; a catch-all clause that ends by re-raising its exception (`reraise e, __STACKTRACE__`, `raise e`) is not reported | - |
| NoRawErrorInLogger | no `Exception.message/1` inside a Logger call, and no `inspect` of what a `rescue` or `catch` clause binds, of an exit reason (`{:exit, reason}`, an `:EXIT` or `:DOWN` message) or of a changeset; with `error_reasons: true` no `inspect(reason)` of any other call either; only the five conventional names are checked (a `cs` is NoRawErrorNearLogger's or review's); a reason proven an atom by the innermost clause that binds it (`when is_atom(reason)`, `reason in [:a, :b]`, `reason = :a`, a `case reason do :enoent ->` clause) passes; so does a reason bound as `{:error, reason}` by a clause matching only calls of a `safe_reason_calls` module (a `case` subject, a `<-` generator, or every `<-` of a `with` for its `else`) | `error_reasons` (default `false`), `describe` (the helper the message names; default "the project's error-kind helper"), `safe_reason_calls` (`["File"]`; full module names as strings or module atoms, aliases expanded, an entry covers every function of the module and the modules under it, `File` never `FileStore`, so a context module is rarely valid; `{Module, :fun}` covers one function) |
| NoRawErrorInFlash | no `inspect(...)` or `Exception.message/1` in the message of a flash call or in a gettext binding (the rule NoRawErrorInLogger names, plus WRITE-05's one reason-to-message place); the same atom-proof and `safe_reason_calls` proof as NoRawErrorInLogger pass; marker `# raw-error-ok: <reason>` (on the flagged line or the call's first line); scope it with `files:` (the web layer); Elixir code only, `~H` templates are not scanned; advisory, not in the example config | `flash_calls` (`[{Phoenix.LiveView, :put_flash}, {Phoenix.Controller, :put_flash}, :put_flash]`; `:name` is a bare call, `{Module, :name}` a remote one, matched on the module's last segment), `gettext_calls` (`[:gettext, :dgettext, :ngettext, :dngettext, :pgettext]`), `describe` (as NoRawErrorInLogger), `safe_reason_calls` (`["File"]`, `{Module, :fun}` entries as in NoRawErrorInLogger) |
| NoRawErrorNearLogger | the forms NoRawErrorInLogger misses: what a `rescue` or `catch` clause binds, under any name and in any form (`Exception.format/3`, interpolated, `inspect` with options), and `Exception.message/1` in a function that also logs | `describe` (default "the project's error-kind helper"), `describers` |
| NoSystemClock | wall-clock reads go through the injectable clock; a read the caller can replace passes (a default argument, the fallback of a parameter or option, the default of a `Keyword` or `Map` `get` or `pop` on a parameter) | `calls`, `clock` (`MyApp.TimeSource.utc_now/0`), `marker_aliases` (`[]`; legacy spellings of `clock-ok`), `test_scope` (none; a regex or a string that compiles to one: a file under `test/` is checked only when its source matches) |
| ExitCatchAll | a `GenServer.call` wrapper does not turn every exit into one error | - |
| HandleAsyncWithoutExit | each task name of a LiveView's or LiveComponent's `handle_async/3` clauses has a clause for `{:exit, reason}` (LV-05): that pattern (a narrower one counts, a guard is not read), a variable or `_` as result, or such a clause for any name; tuple names by their first element; one issue per name, on its first clause; a module counts by `use ..., :live_view`/`:live_component` or `use Phoenix.LiveView`/`LiveComponent` (another wrapper without the atom is not read), and clauses a `use` injects or a `quote` builds are not seen; marker `# async-exit-ok: <reason>` | - |
| NoIoInInit | `init/1` does no database, file or network work; `config/0` of a module whose name ends in `Repo` reads the application env and passes | `forbidden`, `depth` |
| GenServerCallInOwner | `GenServer.call/cast` only in the server's module | `server_uses` (`[GenServer, Phoenix.Channel]`; the modules whose `use` makes a module a server, a wrapper that itself does `use GenServer` written with its full name) |
| LowTrustEventGate | every low-trust `on_mount` path that continues attaches the per-event re-check (`if connected?(socket)` around it is fine); point `files:` only at mounts of visitors without an account (guest, invite or share link, app password), never at regular mounts (session auth, a registration toggle, the main auth hook) | `depth`, `optional_mounts` |
| HelperWriteRecheck | every write of a delegated-role LiveView has the actor re-check before it, on every path (a re-check in another branch or after the write does not count) | `authorize` (`MyAppWeb.Actor.authorize`), `context_prefix`, `write_prefixes`, `depth` |
| ControllerParamGuards | controller params bound from a string-keyed map carry an `is_*` guard; no fallback clause is asked for (no matching clause raises `Phoenix.ActionClauseError`, a 400); a path segment of a route to the action of that module (full name, through the `scope` aliases; verb macros, `match`, `resources`, `scope`, paths written as literal or interpolated strings, or as the variable of a `for` over literal paths) needs no guard; a `router:` file that cannot be read or parsed exempts nothing and is reported once per run | `router` |
| IndexFromParams | in `handle_event/3`, an index of `Enum.at`, `fetch`, `fetch!` or `List.replace_at`, `delete_at`, `update_at`, `insert_at`, `pop_at` that comes from the params, also through a function of the project that only parses it, or used in a function of the project that gets it from there, has a range check in the clause or in that function (WEB-20); `==` and `is_integer/1` are none; `List.delete_at` reports with a range check too, since the row at that position may have changed (send the row's key, or mark the line where the server compares the list's version), except in a list that the same event brings; marker `# index-ok: <reason>` | - |
| EditedRowOnlyInSocket | a form that edits a row names it (LV-22): no call that writes text of the form to a row from `socket.assigns.<key>` when another event puts the row its params name under `<key>`, itself or through `push_patch` and `handle_params/3`; a string that names a row (`"id"`, `"note_id"`, `"row"`) in the code the event reaches silences it, a version alone does not; marker `# edited-row-ok: <reason>` | `writes` (names of functions that write a row, `update*`, `save*`, `edit_*`, `rename_*`, `set_*`, `patch_*`) |
| UploadWithoutLimits | `allow_upload/3` states `accept:`, `max_entries:` and `max_file_size:` (WEB-14); `accept: :any` takes `# upload-any-ok: <reason>` above or inside the call; options that are not a literal list are not judged | - |
| ObanDiscardReturn | a worker does not return `:discard` or `{:discard, reason}`, both deprecated, but `{:cancel, reason}` (OBAN-03); marker `# discard-ok: <reason>` | `workers` (`["Oban.Worker", "Oban.Pro.Worker"]`; add your own wrapper) |
| HashedDomId | no `id={...}` from `:erlang.phash2`, `phash`, `md5` or `:crypto.hash`, in `~H` and `.heex` (LV-40; advisory, not in the example); marker `dom-id-ok` | - |
| AsyncResultWithoutFailed | every `<.async_result>` has a `:failed` slot, in `~H` and `.heex` (LV-04; advisory, not in the example); marker `async-failed-ok` | - |
| UnboundedIdParse | ids from the page go through the bounded parser (WEB-23; advisory, not in the example; an id that is only compared or interpolated, or bounded from above in the function, passes) | `helper` (`MyAppWeb.Params.parse_positive/1`), `id_names` |
| NoTokenInLog | no tokens or secrets in logs; in `x.field` the last field decides, and a module attribute set to a literal string is a name (advisory: no evidence; see Precision) | `patterns`, `except` |
| ForbiddenLocalHelper | a shared helper is not copied | `names`, `web_path` (default `lib/my_app_web/`, as SizeGuard; with `shapes` on and the placeholder left, one issue on line 1; `placeholders: :allow` skips it; where the shapes are read), `shapes` (default `[]`; `:blank_to_nil` and `:trim_params` in the web layer whatever the name, ECTO-02, in a module with a write path only; advisory, below the bar), `write_prefixes` (the verbs that make that write path: the list of OneWritePerEvent plus `invite`) |
| NoProcessSleep | no `Process.sleep/1`, `:timer.sleep/1`; in tests TEST-01; `sleep(:infinity)` parks a process and is not reported | `allowed_files` (path suffixes, matched on whole path segments) |
| NoAliveAssert | tests do not `assert` or `refute` `Process.alive?/1` (TEST-01), also negated, compared or matched with `true` or `false`, or through a variable bound in the line before; another condition (an `if`, a wait helper, a capture) is not read; marker `# alive-ok: <reason>` | - |
| GenericLogRefuteInAsync | in an `async: true` module, no `refute log =~ "literal"` or `refute String.contains?(log, "literal")` on captured log text with a literal that is no module name and has no interpolation (TEST-27); `log` is a `capture_log` call or a variable the same body binds to one, or to the second element of `with_log`; log text from a helper is not read; marker `# log-refute-ok: <reason>`; advisory, not in the example config | - |
| NoPrivateWaitHelper | tests use the shared wait helper; a wait-named helper that polls (sleeps, or loops without waiting on a message) is reported | `names`, `helper` (`MyApp.TestWait.until/2`) |
| NoStatePeek | tests do not read private process state | `marker_aliases` (`[]`; legacy spellings of `state-peek-ok`), `follow_helpers` (default `true`; a call of a local `:sys.get_state` helper is a peek; `false` turns it off) |
| NoBareGetStateSyncInTests | a LiveView test does not sync with a bare `:sys.get_state(view.pid)`, discarded (`_ =`, `_state =`, a statement of a block but its last, or a pipe; the last expression of a block is its value, except in a `test`/`setup` body) (TEST-02) | `barrier` (`MyApp.TestSync.settle/2`); `# one-hop-ok: <reason>` |
| NoApplicationPutEnvInTests | no `Application.put_env` in tests (TEST-06); `test/test_helper.exs` (suite setup) is not reported | `exempt_moduletags` (`[]`; `[:integration]`; atom, keyword and list forms of `@moduletag`, which exempts its own module, `@describetag` its describe, `@tag` the next test); also `Application.delete_env`, `:application.set_env/unset_env` (which undo a write like their `Application` twins); the undo of a write (a `put_env` of a variable saved from `get_env`/`fetch_env`, or a `delete_env` of a key the same test put, inside `on_exit` or an `after` block; also one call into a local `def`/`defp` from there, a `case` unwrap `{:ok, old}` of a saved `fetch_env`, a literal module-alias key, an `unquote(key)` within one macro, a helper that takes the key when every call of it is such an undo, and a delete of a key a test of the same module puts) is not reported; a put of a literal default in `on_exit` is not proven a restore and takes the marker; marker `# app-env-ok: <reason>` for a deliberate put in an `async: false` module |
| RenderSubmitWithValues | forms are filled through `form/3`, `render_submit/1` carries no values (TEST-16); `render_submit(view, "event")` and the qualified `Phoenix.LiveViewTest` form are read; the message names `put_submitter/2` as the way to set the clicked button's name and value; `# raw-event-ok: <reason>` exempts a test `form/3` cannot express (a hostile payload, a form not in the markup, a hidden input) | - |
| ForbiddenCall | a table of forbidden calls, keyword pairs and field reads per path scope: ECTO-11, ECTO-09, FP-12, OTP-09, OTP-14, OTP-15, OTP-16, OTP-19, OTP-20, TEST-13, UNSAFE-18, CFG-04, WEB-10, WEB-15, LV-08 | `rules` (default empty, the example config has the set; a table still holding `MyApp` reports once per run, on line 1, `placeholders: :allow` skips that); per rule `id`, `message`, `calls` (default `[]`), `pairs`, `fields`, `locals`, `paths`, `except`, `marker`, `first_arg_var`, `skip_key_prefix`, `skip_pipe_from`, `skip_in`, `only_with_option`, `arity` (a non-negative integer, any other value reported on line 1; only calls with that many arguments, a pipeline step's piped argument counted, a capture by its written arity; TEST-13's row: `arity: 1`, marker `# perform-ok: <reason>`), `baseline` (`false`: no baseline entry covers the row, any value but `true` and `false` reported on line 1, see [Holding an owner](#holding-an-owner)) (absent `paths`: every file; an unknown rule key is reported once on line 1) |
| UnsafeApi | every call of an unsafe API carries `# unsafe-ok: <category>: <reason>`; a non-literal SQL string is never allowed; every `sobelow_skip` carries its marker (UNSAFE-01, -03, -04, -06 to -17, -19; -11 and -14 through the opt-in `:path` and `:timing` detectors) | `categories` (default empty, the example config has the table; a row's `except_calls:` drops calls its `calls:` would match, so the example's decompression row skips compression and zlib cleanup calls; an `atom` row skips compile-time conversions (a macro body outside `quote`, function heads, module-body code; the `def`s inside a module-level `if`/`for` stay runtime; inside `quote` only a conversion of a literal) and a variable bounded by `in` a literal list, or by `in` a variable the code before binds to one, until its name is bound again (`=`, a generator, a clause's pattern); a table still holding `MyApp` reports once per run, on line 1, `placeholders: :allow` skips that), `sobelow`, `detectors` (default `[:weak_hash, :ssrf, :redirect, :html]`, opt-in `:timing` and `:path`, `[]` turns all off; each reported in the UNSAFE-02 category of its name, `weak-hash` for `:weak_hash`; `:path` reports a `File` call only when a path argument traces to outside data in its function clause (web handler params, `params`/`*_params`, `conn.params` and siblings, a variable bound from them), never a server-built path; `:timing` skips a comparison of a side named like an identifier (`*_name`, `*_slug`, `*_id`, `.name`, `.slug`) with a side not named like a secret; `:ssrf` and `:redirect` take a URL with a literal scheme and host (or a leading module attribute) as fixed, also through a variable its function clause binds only to such a URL, and `:ssrf` reports a request on a client variable (`Req.get(client, url: "/x")`) because its base is unknown; sites a detector reports take `# unsafe-ok: <category>: <reason>` or a baseline refresh) |
| HandleInfoCatchAllViaHelper | a catch-all `handle_info/2` logs through one helper, directly or through a local function that does (OTP-17); project-specific: with `helper:` at the placeholder one issue per run | `helper` (`{MyApp.Messages, :ignore}`, or a list of such tuples; set it or remove the check), `exempt_on_mount` |
| InfinityNeedsReason | a wait with `:infinity` in the timeout position carries `# infinity-ok: <reason>` (OTP-07) | `calls` (`GenServer.call`/`multi_call`, `Task.await`/`await_many`/`yield`/`yield_many`, `Agent.get`/`update`/`get_and_update`; or `{pattern, index}`) |
| PhxClickOnlyOnButtonOrLink | `phx-click` only on a native control (A11Y-03); `role="button"` with a key binding and a non-negative `tabindex` (a window binding needs none) also passes, as does a wrapper of a `<button>`, and a `<label>` of a radio or checkbox, that has no `phx-click` of its own | `allowed_tags` |
| NoInlineStyle | no inline `style=` in HEEx, with or without a CSP (WEB-22: a CSP without `style-src 'unsafe-inline'` blocks it); a deliberate site takes `inline-style-ok:` | `csp_allows_inline_style` (default `true`: the message says the style will break when the CSP drops `'unsafe-inline'`; `false`: the CSP blocks it now) |

### Placeholder params

The defaults name `MyApp`/`MyAppWeb`/`my_app`. For every check it lists,
`config.credo.exs.example` sets every param whose default names the placeholder (a test pins it),
so the consumer replaces the `MyApp` values in one file; for an advisory check you add yourself, set them there. Two kinds of param:

- **App-specific, required**: `helper:` of HandleInfoCatchAllViaHelper, `context_prefix` (OneWritePerEvent, BangInEvent,
  SwallowedChangesetError, HelperWriteRecheck, CatchAllElse (default `scope: :writing`; `scope: :any`
  needs none), NoWorkInRender, NoContextCallInComponent,
  NoContextReadInUpdate), `web_path`, `context_path`, `web_module` (SizeGuard) and the
  `forbidden:` list of NoReadInBroadcastHandler and NoIoInInit (any entry that still names
  `MyApp` counts: the defaults hold `MyApp.Repo.*` and, for NoReadInBroadcastHandler,
  `MyApp.*.get_*`, so left at the placeholder the check would flag nothing of the app's own
  reads). `messages:` of NoReadInBroadcastHandler is required too, without a placeholder: its
  default is `[]`, which watches no handler, so the check reports the same one issue until it is
  set; `placeholders: :allow` does not opt out of that one. Left at the placeholder, a check
  would match nothing in a real app and report a clean run, so it reports **one issue per run**, on line 1 of one file in its
  scope, that names the check and the param and says where to set it (`Common.once_per_run/6`;
  a one-file run reports it for that file, `Common.when_configured/5`). It does not
  raise: a raise inside a check makes Credo print "Error while running <Check> on <file>"
  and a stack trace per file. The run fails with the message instead; fix the param in
  `config/.credo.exs` (the example sets them for every check it lists). A word-bounded match (`MyApp`,
  `MyAppWeb`, `my_app`, `my_app_web`): an app named `MyAppointments` is not a placeholder.
  An app that is really named `MyApp` sets the per-check param `placeholders: :allow` (declared
  in each of these checks' `param_defaults`); there is no global switch.
- **Names that merely extend or label**: `forbidden:`/`allow:`/`describers:` lists, `helper:` of NoPrivateWaitHelper,
  `authorize:`, `barrier:`, `clock:` and the like. Left at the placeholder they stay loud (a
  false positive on the real helper) or only name the wrong helper in a message, so they are not
  reported as unconfigured; the example still sets them for the checks it lists.

The write checks (OneWritePerEvent, BangInEvent, SwallowedChangesetError) share one
`write_prefixes` list; `config.credo.exs.example` passes it once and a test pins that
it equals the defaults. In all four (CatchAllElse too) a name ending in `_changeset` is no
write, nor is a call into a schema module of the run: a module with `use Ecto.Schema`, or with
`use` of a project module whose `defmacro __using__` brings it in (quotes it outside any
branch, or, for `use Mod, :which`, selects a function `which` that quotes it; a quote outside
`__using__` does not count). The one-file hook sees only the edited file's schemas, so it can report a call that
a full run skips. For the same reason it reports every domain call for NoWorkInRender and
NoContextCallInComponent: whether the callee only computes from its arguments is known only when its
file is in the run. So it also is for OneWritePerEvent (does the callee write) and BangInEvent
(does it only return `:ok`). A `forbidden:`/`allow:` pattern is `"Mod.fun"`,
`"Mod.prefix*"`, `"Mod.*"` or a glob with `*` inside (`"MyApp.*.get_*"`).

## Markers

One grammar, `# <name>-ok: <reason>` (HEEx `<%!-- <name>-ok: <reason> --%>`); the reason names the checkable fact it relies on (the markup, the type, the call a reviewer can look up), not a bare "does not apply"; a marker is a precision workaround, and a fix pass with more than about 20% of a check's sites marked gets an adversarial marker review first (`core/process/checks.md`, "Marker review"). The marker sits on the
flagged line, the line above, or anywhere in the comment block directly above it; a
bare marker does not exempt. A flagged line inside a multi-line element that `mix format`
keeps no comment in (a keyword value such as a multi-line `where:`, an `and` or `==`
chain, the right side of `=`) also takes the marker above that element, where the
formatter moves it (`Common.Anchors`). `UnsafeApi` also reads the span of the flagged call: for a site of a `categories:` row (not a detector site), a marker above any line from the call's line to its closing paren counts; where several calls with one trigger start on one line (one issue), the narrowest call's span counts. For a table or a detector site, a binding whose pipeline starts on the next line (`x =` then `|>` stages) takes the marker above the binding line, for the sites on the pipeline's own stage lines; a site inside the body of an `fn` in a stage needs its own marker. `Common.marked?/3` implements it once (and
`Common.marked_between?/4` for multi-line tags). NoPollingTick, the `raw_form_tags` ratchet,
ForWithoutKey (with the `for_without_key` ratchet), NoInlineStyle, NoAliveAssert, IndexFromParams, ObanDiscardReturn, UploadWithoutLimits, GenericLogRefuteInAsync, RenderSubmitWithValues, the `order_by_without_unique_last` and `second_precision_timestamps` ratchets and the span and binding reads of UnsafeApi pass `previous_line: false`
(`Common.marked?/4`): their sites can follow each other, so a marker trailing one site must
not also exempt the next; there the marker sits on the flagged line or in the comment block
above. A marker counts only in a real comment: the same text inside a string, a charlist or
a heredoc does not (a HEEx `<%!-- --%>` marker counts in a `~H` sigil, for the ratchets also in a
`.heex` file, not in an Elixir string). A HEEx comment over several lines is one comment: the marker can open any of
its lines, its reason can start on the next one, and it counts as a comment block only when its
lines hold nothing else. A project's legacy spellings are a per-check `marker_aliases:` param (empty by default;
`config.credo.exs.example` shows `["system-clock"]` for NoSystemClock and `["internal"]` for
NoStatePeek, each still needs its reason); `alive-ok:` exempts an assertion on `Process.alive?/1` of a process that takes no call (NoAliveAssert); `async-exit-ok:` exempts a task name whose `{:exit, _}` cannot happen or is handled elsewhere, above the name's first clause (HandleAsyncWithoutExit); `log-refute-ok:` exempts a refute whose literal only this test can log (GenericLogRefuteInAsync); `order-ok:` exempts a query whose order needs no unique last key (ratchet `order_by_without_unique_last`) and `timestamps-ok:` a `timestamps()` that stays in second precision (ratchet `second_precision_timestamps`); `app-env-ok:` exempts a deliberate `Application.put_env` in an `async: false` module (NoApplicationPutEnvInTests); `# one-hop-ok:` exempts a one-message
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

## Templates

Credo 1.7.19 parses every file as Elixir and leaves a `.heex` file out. From 0.9.0 nine checks read the
`.heex` files themselves: those below the folders that `files:` of the run and of the check name, or the
one file a run names (`mix credo --strict lib/my_app_web/page.html.heex`).

| Check | Templates it reads |
|---|---|
| `PhxClickOnlyOnButtonOrLink`, `UnsafeApi` (its `:html` and `:redirect` detectors), `HashedDomId`, `AsyncResultWithoutFailed` | all |
| `NoInlineStyle` | all but those of a mail: a module that uses or imports `Swoosh.*`, `Phoenix.Swoosh` or `Bamboo.*` names the view or the layout, calls the template's function by name (`EmailHTML.welcome(assigns)`, or `welcome(assigns)` after an import), embeds it, or keeps it below its `template_root:` (mail clients need inline styles). A layout that only another mail template calls (`<.layout>`) has no such proof: mark it |
| `ForWithoutKey`, `ForBlockWithoutKey`, `NoAssignsAsValue`, `NoDynamicAttrSpread` | those that LiveView provably renders: a LiveView or LiveComponent in the same folder has the template's name, it is the `layout:` of a LiveView, a `live_session` or an `{:ok, socket, layout: ...}`, or a LiveView or LiveComponent embeds it. In every other template nothing is diffed, or the check cannot know |

The proofs are read from `lib/` (in an umbrella, `lib/` of each app) and from the files of the run. A
template that only a function component's module embeds, or that a LiveView renders by a string name, has
no proof and is not read by the last four.

- The marker is a HEEx comment, `<%!-- <kind>-ok: <reason> --%>`. A `#` outside an EEx tag is text on the
  page and exempts nothing; `credo:disable` comments have no effect in a template.
- Credo still says on stderr that a `.heex` file named on the command line "could not be parsed", and
  when no Elixir file is named beside it "No files found!" and "0 files". That is its own parser; the
  nine checks have read the file. `mix credo explain <file>.heex:<line>` therefore answers "Could not
  find source file"; `mix credo explain <Check>` works.
- `mix buenzli.credo_baseline` counts the sites of a template like those of a module.

## Credo on changed files only

`mix credo --strict <file> ...` reads those files and no others (Credo 1.7.19). A check that looks into
other files of the run can then answer differently from a full run.

| Check | A run on a few files |
|---|---|
| `BangInEvent` | can report more: no schema module and no callee of another file |
| `CatchAllElse`, `OneWritePerEvent` | can report more: the same (CatchAllElse with `scope: :any` looks at neither) |
| `SwallowedChangesetError` | can report more: no schema module and no `@spec` of another file |
| `NoContextReadInUpdate`, `NoWorkInRender`, `NoContextCallInComponent` | can report more: a callee it cannot follow is reported |
| `NoReadInBroadcastHandler` | can report fewer: of a callee outside the run only a repo is known (by its name), and no tag that only another file broadcasts |
| `IndexFromParams` | can report fewer: an index parsed or used in a file outside the run |
| `ForWithoutKey`, `ForBlockWithoutKey` | can report more without the controller or the `*HTML` module, fewer without the module that also renders its template |
| the nine checks of "Templates" | the same for a named `.heex` file: what renders it is read from disk, not from the run |

`StreamRowsInAssigns`, `StreamResetPlacement`, `ForbiddenLocalHelper` and `HelperWriteRecheck` use the
same helpers but follow calls only inside one file. `SizeGuard` judges each file on its own; a run on a
few files says nothing about the allowlist entries of the other files. Credo's consistency checks take
the most frequent style of the files in the run. `mix buenzli.credo_baseline` (`--check`, `--write`,
`--gate`) takes no file list: it is always a full run. A run on few files still applies the baseline per
file. A check that reads other files too does not ask there to lower an entry, because the missing hits may
come from the files left out. For the same reason an entry can hide a new hit there (`IndexFromParams`,
`NoReadInBroadcastHandler`): a file with an entry for such a check is judged only by the full run.

Run the whole project instead when the change touches `.credo.exs` or `config/`, your own checks,
`mix.lock` or the tool versions, and when there is no merge base. The script does that. Run it from the
folder of the Mix project (in an umbrella, its root); `credo_checks` stands for the folder of your own
checks, so name yours there:

```sh
base=$(git merge-base origin/main HEAD) || exec mix credo --strict
git diff --quiet "$base" -- .credo.exs config credo_checks mix.lock \
  .tool-versions mise.toml ':/.tool-versions' ':/mise.toml' || exec mix credo --strict
files=$(git diff --relative --name-only --diff-filter=d "$base" -- 'lib/*.ex' 'lib/*.exs' 'lib/*.heex' \
  'test/*.ex' 'test/*.exs' 'apps/*/lib/*.ex' 'apps/*/lib/*.exs' 'apps/*/lib/*.heex' \
  'apps/*/test/*.ex' 'apps/*/test/*.exs')
if [ -n "$files" ]; then mix credo --strict $files; fi
```

- `--relative` gives paths from the current folder, not from the repository root: a Mix project in a
  subfolder of the repository needs it. `:/` names a file at the repository root.
- `--diff-filter=d` leaves deleted files out. Credo 1.7.19 fails on a file that is not there (`File.Error`,
  exit 1).
- Never pass an empty list: `mix credo --strict` without a file is a full run, and so is `xargs` without
  `-r` on empty input. `--files-included` without a file argument has no effect.
- The files replace `files: %{included: [...]}` of the config, so name only the folders it includes. A file
  Git does not track is not in the diff, and a path with a space needs other quoting.

## Precision

### Measured precision

Precision = (TRUE + MARKER) / classified hits, per project: A and B are the two consuming
projects, C, D and F public Phoenix codebases, E a generated Phoenix 1.8 app, G two public
Phoenix libraries (general checks only).
The numbers in the table were counted by the older formula, over all classified
hits; a new measurement follows section 1 of
[`core/process/checks.md`](https://github.com/Che4ter/agent-buenzli/blob/main/core/process/checks.md),
which leaves STATED and UNCLEAR out.
`–` no hits (or not run), `n/a` a
helper- or project-specific check without a counterpart, `s` a sanity sample of 10 or fewer
hits. A value is the measurement before the 0.5.0 fixes the note names, except where the note
says "C, D, F: 0.8.0": those three cells were measured again for 0.8.0, with the parameters of
`config.credo.exs.example`. Those cells were measured on 2026-12-23 and 2026-12-24, at the same
commits of the three apps as the 0.5.0 cells. The C cells of BangInEvent and of the two `ratchet`
rows also read the `extra/lib` folder that the app's own Credo config lists; the other C cells were
measured without it, and a run with it on 2026-12-24 found no hard check below the bar. The
HEEx cells cover `~H`, not `.heex` files, which the checks read from 0.9.0 on. A `ratchet` row is a count of
`Buenzli.Ratchets`. The rule that sets a status is under the table.

| Check | A | B | C | D | E | F | G | Status | Note |
|---|---|---|---|---|---|---|---|---|---|
| AsyncResultWithoutFailed | – | – | 100% s | – | – | – | – | advisory | new in 0.9.0; 1 site in C, D and F have none: fewer than 5, so no evidence; not in the example |
| BangInEvent | – | – | 80% s | – | 100% s | 100% s | – | hard | C, E, F: 0.8.0, C with the `extra/lib` folder its own Credo config lists: C 4 of 5 (the false positive is a clause that only delegates to a sibling clause returning `:ok`, which the check does not follow), E 5 of 5, F 2 of 2 |
| CatchAllElse | – | 50% | 100% s | 100% s | 100% s | – | 100% | hard | default writing scope; C, D, F: 0.8.0; B measured before the 0.5.0 verb list; a head call whose callee writes nothing over the files of the run is no write (0.8.0): 1 site removed in D, a false positive (a `request_*` function that builds a map), no true site lost; B's group (reads named like writes) is met by the shorter verb list, the capture reading and this, not measured again |
| CatchAllRescue | – | – | 100% s | 100% | – | 100% | 76% | hard | G's FP group (a clause that re-raises) removed in 0.5.0; C, D, F: 0.8.0 |
| ComponentWithoutAttrs | 96% | 86% | 82% | 100% | 100% s | 97% | – | hard | an `@` in text or a string is no assign read (0.5.0-rc.3): 1 site removed in C, 1 in D, both static fragments the check exempts, so false positives (the 0.5.0 classification had counted them true); A: field report (rc.2), 28 sites, 1 FP of this kind, now not reported (as reported, not measured); a private clause called only as `name(assigns)` from `render/1` or a declared component is not reported (0.5.0-rc.3, `follow_plain_calls`): 2 sites removed in C, 1 in D, all false positives, no true site lost (C before 79%, D 88%); C's remaining false positives are 5 public clauses of the same shape, still reported; a LiveView or LiveComponent without `render/1` counts as having external templates (its colocated `.html.heex`), which changes no site in C or D |
| ControllerParamGuards | – | – | 100% | 93% | 50% s | 100% s | – | hard | every FP was the fallback-clause half, dropped in 0.5.0; C, D, F: 0.8.0 (D's 2 false positives, a route segment from a scope prefix built in a `for`, are gone in 0.10.0; 1 new hit there, true) |
| ExitCatchAll | – | – | 100% s | 100% s | – | 100% s | 100% | hard |  |
| ForBlockWithoutKey | – | 93% | 100% s | 88% | – | 100% s | – | hard | C, D, F: 0.8.0; component modules only controllers render pass since 0.8.0: 18 false positives removed in D, 2 left (14 of 16 true or marked) |
| ForWithoutKey | ≥75% | 93% | 93% | 90% s | – | 97% | – | hard | a hit in a template that only controllers render is a false positive (never diffed, `:key` has no effect); such component modules pass since 0.8.0: 1 site removed in C, 30 in D, all false positives; one in D stays, its module imported by the view quote the live layout uses; every site of C and D read (0.5.0-rc.3): `message_components:` with its default `["error", "errors"]` removes D's one false positive, an `errors/1` component (D 98% → 100%, no true site lost); C's one false positive, upload error strings in a private clause without attrs, stays (a marker is the path); a slot-fed private helper, the wider rebind reading (`with`, `case` and pattern heads) and the colocated-template rule for LiveViews without `render/1` change no site in C or D; A: field report (rc.2), at least 184 of 245 sites needed a key (as reported, not measured); C, D, F: 0.8.0 |
| ForbiddenCall | n/a | 93% | 100% | 97% | – | 97% | – | hard | ECTO-11 through an alias a `use` injects (0.5.0-rc.3): 12 new sites in C, 110 in D, all true; every non-exempt `Repo.transaction(` site of C and D now reported; A measured 36% recall in its tests before; TEST-13 with `arity: 1` (0.5.0-rc.3): C 65% → 100% from the scope decision (the row matches TEST-13's `perform/1` wording; 56 `perform/2` and `perform/3` test seams are out of scope by design, not false alarms; 105 `perform/1` calls kept), D 100% (15 of 15, unchanged), no `perform/1` site lost in either; A had renamed a `perform/2` seam to get past the row; C, D, F: 0.8.0 (D's one false positive: LV-08 in a template only a controller renders); with `priv/repo/` read (0.8.0): 1 new hit in D's seeds, true |
| ForbiddenLocalHelper `names:` | 0% s | 50% s | – | – | – | – | – | hard (project-specific) | judges only the names the project lists; the hits of A and B below 80% are against the example's names, which neither app had set as its own (a name-only match, a shared helper the example does not know); no hit on C, D or F |
| ForbiddenLocalHelper `shapes:` | 0% s | 45% | 100% s | 0% s | – | 100% s | – | opt-in | below the bar; C, D, F: 0.8.0; since 0.8.0 read only in a module with a write path, and a parser or formatter is no blank-to-nil copy (A and B are from before, not measured again); D's false positive stays: its module calls `attach_latest_releases`, a read named like a write |
| GenServerCallInOwner | – | 100% s | – | – | – | 100% s | 44% s | hard | G's FP group (`use Phoenix.Channel`) removed in 0.5.0; C, D, F: 0.8.0 |
| GenericLogRefuteInAsync | – | – | 100% s | 100% s | – | – | – | advisory | new in 0.8.0; 3 hits, fewer than 5 (generic words and a key every test of the app shares); F has none; A, B, E, G not measured; not in the example |
| HandleAsyncWithoutExit | – | – | – | – | – | 100% | – | hard | new in 0.8.0; C and D have no `handle_async/3`; every hit of F is a clause of a LiveComponent that takes `{:ok, _}` only; A, B, E, G not measured |
| EditedRowOnlyInSocket | 100% | 100% s | – | – | – | – | – | hard | new in 0.13.0; 17 sites, 16 true: A 11, B 5; the false one is the only site in four more public apps (a save refused once another row is open), so no public app has shown a true one yet; a second reader read 14 of the 17; E and G not measured; `"row"` names a row since 0.14.0: after A repaired its forms with a hidden field `row`, 6 sites were left and all 6 false, now 2 (the field is read in another module, marker); the sites before the repair (9 in A, 5 in B) are all still reported |
| HandleInfoCatchAllViaHelper | – | 100% s | 100% s | 100% s | – | 100% | n/a | hard (project-specific) | project-specific; C, D, F: 0.8.0 with a helper named for the run, so every catch-all the apps have: all drop the message silently, D's one logs it itself, not through a shared helper; with `helper:` at the placeholder the check reports one issue per run (0.8.0) |
| HelperWriteRecheck | 100% s | – | n/a | n/a | n/a | n/a | – | hard (project-specific) | helper-specific |
| HashedDomId | – | – | 100% s | – | – | – | – | advisory | new in 0.9.0; 4 sites in C, all a hash of an email: fewer than 5, so no evidence; not in the example |
| IndexFromParams | 100% s | 100% s | 100% s | – | – | 100% s | – | hard | new in 0.9.0; 9 sites (C 1, F 8), none checks the range; D has none; E, G not measured. 0.11: parsers of the same file are followed. 0.12.0: calls are followed into other files; C, D and F have the same 9 sites, A 3 new ones before it fixed them by hand and none after, all true; every site read again. 0.16: a range check no longer excuses `List.delete_at`: 7 new sites (A 5, B 2), all true, none new on C, D and F |
| InfinityNeedsReason | – | – | 100% s | – | – | 100% s | 100% s | hard |  |
| LowTrustEventGate | – | – | unmeasured | unmeasured | unmeasured | – | – | hard (project-specific) | `files:` names the project's own modules, so hard although unmeasured; point it only at mounts of visitors without an account, never at regular mounts: every hit counted false before (C, E, F) was in a regular mount (session auth, a registration toggle, a super-admin gate, the main auth hook); C, D and E have no such mount, F's one (apps behind an app password) has no hit; E's cell is void for the same reason (its hits were in the generated session mounts, unmeasured); C, D, F: 0.8.0 |
| NoAliveAssert | – | – | 100% s | 100% s | – | 100% | – | hard | new in 0.8.0; 16 hits, all assertions TEST-01 forbids (several stand after a synchronous call, where the line adds nothing); A, B, E, G not measured |
| NoApplicationPutEnvInTests | 57% | 100% s | 93% | 97% | – | 100% s | 84% | hard | F's and G's FP group (`test/test_helper.exs`) removed in 0.5.0; A measured before the restore forms (named helper, `case` unwrap of `fetch_env`, module-alias key, delete of a key another test puts), which pass since 0.5.0; what is left of A's group is a put of a literal default, a site for the marker and no false positive; C, D, F: 0.8.0 (0.10.0: C's false positive and 3 of D's are gone, an `unquote`d key and a restore helper that takes the key) |
| NoAssignsAsValue | 100% | 100% | 100% s | 100% s | – | 100% s | – | hard |  |
| NoBareGetStateSyncInTests | n/a | – | n/a | n/a | n/a | n/a | n/a | hard (project-specific) | helper-specific |
| NoCatchAllWithElse | – | – | – | – | – | – | – | advisory | no classified hit, so no evidence; folded with CatchAllElse; not in the example |
| NoContextCallInComponent | – | 17% | 64% | 100% s | – | 100% s | – | advisory | C, D, F: 0.8.0; the callee is followed since 0.8.0: what is left are macros, dependencies, protocols and settings read from the environment; a read in `update/2` is reported only by NoContextReadInUpdate (C: 2 sites); not in the example |
| NoContextReadInUpdate | – | 87% | 56% | – | – | 64% | – | advisory | C, F: 0.8.0; what is left are macros, dependencies, protocols, settings, id generators and reads behind a flag passed to a helper; B is from before 0.8.0; not in the example |
| NoDynamicAttrSpread | – | 100% | 100% | 100% s | 0% s | 100% s | – | hard | C, D, F: 0.8.0, classified again: a spread on a component call is TRUE, or MARKER for a deliberate forward (`{@rest}` of declared globals into a wrapped component), as for B; E's one hit is such a forward (counted false in 0.5.0, not measured again) |
| NoFunctionInAssigns | – | 67% s | – | – | – | – | – | hard | B measured before the capture of the assign call (`&assign(socket, :k, &1)`) passed (0.5.0): without that hit 4 of 5, 80%; a capture of constant locals passes since 0.8.0, not measured again |
| NoInlineStyle | – | 100% | 100% s | – | – | 100% | – | hard | C, D, F: 0.8.0, classified again against WEB-22, which forbids the attribute with or without a CSP (C and F send no style CSP, counted false in 0.5.0); D has no hit, its group (a component's `style={@style}`) was removed in 0.5.0 |
| NoIoInInit | – | 0% s | 100% s | – | – | 100% s | 100% s | hard | B's one hit was `Repo.config/0`, which passes since 0.8.0 |
| NoPollingTick | 100% s | 80% s | – | 100% s | – | 100% s | – | hard | a tuple tagged with a module is keyed by the module plus the atom after it (0.5.0-rc.3): C has no hit, D's 2 sites are atom-tagged (unchanged); A: field report (rc.2), 5 sites, 1 FP (two messages of one module tag merged), now not reported (as reported, not measured) |
| NoPrivateWaitHelper | – | n/a | n/a | n/a | – | n/a | n/a | hard | helper-specific; premise measured for 0.8.0: C (2 hits) and D (4) 100% s, F has no hit; only helpers that poll are reported since 0.8.0 (F's two hits before did not: 0% s) |
| NoProcessSleep | – | 100% s | 100% | 100% | – | 100% s | 62% | hard | C's, F's and G's FP group (`sleep(:infinity)`) removed in 0.5.0; C, D, F: 0.8.0 |
| NoRawErrorInFlash | – | – | – | 100% s | – | – | – | advisory | unmeasured (2 hits); not in the example |
| NoRawErrorInLogger | – | – | – | 86% s | – | 100% s | n/a | hard | A, B, C, D, F: 0.10.0, all hits read: 10 of 11 true, 1 more unclear (C), A and B have none. `error_reasons: true` is below the bar, so it is off by default: it adds 36 hits, 16 true (all hits together C 71%, D 45%, F 55%), since the reason of a call can be a response body as well as a transport error |
| NoRawErrorNearLogger | – | 100% s | 100% s | 100% s | – | 100% s | – | hard | C, D, F: 0.8.0; 7 classified hits (B 1, C 3, D 1, F 2; one of C from a `catch`, 0.10.0), all true; in the example since 0.10.0; D's 2 false positives are gone since 0.8.0: a rescued name counts only inside its `rescue` clause |
| NoReadInBroadcastHandler | – | 100% | – | – | – | – | – | advisory | 0.12.0: a call that `forbidden:` names is reported only when it is seen to reach the database. That removes every false positive known: F's 3 hits (it has no database; they read process, cache and app storage state) and the group of A's four (in-memory server state). No payload handler of A, C, D or F has a hit left, so nothing shows 80% and the check stays advisory. B's cell is from 0.5.0 and from pings, whose re-read PING-01 asks for. The filter itself, tried on every `handle_info` whatever its message: 37 sites of A and C stay, all reach the database, and 15 of A and F go, none does; not in the example |
| NoStatePeek | 100% | 97% | – | 100% s | – | – | – | hard | `follow_helpers:` on by default |
| NoSystemClock | n/a | n/a | n/a | n/a | n/a | n/a | n/a | hard | clock-specific; public apps have no clock module, the premise measured for 0.8.0 is a clock read the code cannot replace: C, D, F 100%; since 0.8.0 a clock that is already injectable passes (C 87% and D 93% before; 55 reads removed in C, 53 in D, all of that kind) |
| NoTokenInLog | – | – | – | – | – | – | – | advisory | C, D, F: 0.8.0; the three hits measured before were all false (`api_key.id`, `@bucket_key`) and are gone, so there is no evidence; not in the example |
| NoWorkInRender | – | 20% | 30% | 90% s | – | 8% | – | advisory | C, D, F: 0.8.0; the callee is followed since 0.8.0: what is left are macros, dependencies, protocols and settings read from the environment; not in the example |
| ObanDiscardReturn | – | – | 100% s | 100% s | – | – | – | hard | new in 0.9.0; 12 sites (C 3, D 9), all returned to Oban; F has no worker; A, B, E, G not measured |
| OneWritePerEvent | 83% s | 17% | 100% s | – | 100% s | 88% s | – | hard | C, F: 0.8.0; a callee that writes nothing is no write, which fixes B's group (read helpers and builders named with a write verb; B not measured again); F's one false positive is an access question to an API, which the walk cannot tell from a write; A: field report (rc.2), 7 sites, 2 FP, the `*_changeset` one now not reported, `copy_*` kept (as reported, not measured) |
| PhxClickOnlyOnButtonOrLink | – | – | 100% s | 100% s | 100% s | 91% | – | hard | C, D, F: 0.8.0; a wrapper of a button, radio or checkbox passes since 0.8.0 (2 sites removed in C, 1 in F, all false positives); the one false positive left (F) is a wrapper of a button component, which the check cannot see through |
| RenderSubmitWithValues | 73% | 100% | 100% s | 100% s | 100% s | 100% s | – | hard | A's group (values that only name the clicked button) has a `form/3` path, `put_submitter/2`, so those sites are true findings (30 of 30) |
| SizeGuard | 93% | 100% | 100% s | 100% s | 100% s | 100% s | – | hard |  |
| StreamResetPlacement | – | 100% | – | – | 100% s | – | – | advisory | no classified hit of today's default (C, D, F have none), so no evidence; not in the example; A: field report (rc.2, as reported, not measured), not in the A cell because its basis differs. The generic default of rc.2 and rc.3 reported mostly whole re-reads: rc.2 counted 15 sites, 2 true and 13 marked full re-reads after a filter change, a cursor jump or a page load (13% if the marked re-reads count as false alarms); rc.3 counted 2 true of 14 (14%), the others whole re-reads after those causes or a coalesced ping. Owner decision, 0.5.0-rc.4: the default is narrowed to the `handle_info` path and the append shape. The narrowed default is unmeasured (A: both known true sites would be reported). The opt-in `reach_from: [:handle_info]` path reports a marked reset a `handle_info` clause reaches, with a PUB-06 message since 0.5.0-rc.3; on A: 2 marked hits, 0 of 2 true, under the 5-hit minimum. C, D and F have no reported site (F's one `reset: true` is in `update/2`), so the `reach_from` default (`[]`) is unmeasured and unchanged. Re-measure on A's next pin and on any public app with a reset site; below 80% with at least 5 hits it becomes `advisory` by the bar above |
| StreamRowsInAssigns | – | 100% s | – | – | – | – | – | advisory; `track_sources:` opt-in | 4 classified hits, fewer than 5, so no evidence; not in the example; `track_sources:` unmeasured (4 hits) |
| SwallowedChangesetError | 25% s | 33% s | – | – | – | 100% s | – | advisory | A: field report (rc.2), 4 sites, 3 FP (calls whose spec returns only atom codes). Opt-in `trust_specs:` (the callee's `@spec` from any file of the run, 0.5.0-rc.3): C's 3 sites call functions without a spec (unchanged), D has no hits, so C and D cannot measure it; A reports 3 of 4 sites skipped, not measured; calls into schema modules are no writes (0.5.0-rc.3): C's site count is unchanged (one site now names `Repo.update` instead of a schema's changeset builder); rc.7: `trust_specs:` follows `defdelegate` facades; C and D: 0 sites fewer with `trust_specs: true` (no `defdelegate` facade on a write path of a submit handler), default counts unchanged; 0.8.0 (C, D, F measured again): a changeset passed on through `Repo.rollback/1`, to the form, to a `form` or `changeset` assign or to a local function that does so is no swallow (6 false sites removed, 3 in C and 3 in F, no true site lost; the one left in F is true), and `trust_specs:` is on by default (no site of C, D or F changes with it, so no true site is lost); A's and B's group (the callee cannot return a changeset) is met where the callee has a `@spec`, not measured again; advisory: B's cell is below the bar and its group is fixed only where the callee has a `@spec`; hard again only after A and B are measured with `trust_specs:` on; not in the example |
| UnboundedIdParse | – | 37% | 100% s | – | – | – | – | advisory | C, D, F: 0.8.0, 2 hits, both true, in C: fewer than 5, so no evidence; not in the example; B's groups (ids only compared with loaded rows, topic names, bounded inputs) pass since 0.8.0, B not measured again |
| UnmarkedSelfTimer | – | 100% | 100% s | 100% s | – | 100% s | – | hard |  |
| UploadWithoutLimits | – | – | – | – | – | 100% s | – | hard | new in 0.9.0; 6 sites in F (2 without `max_file_size:`, 4 `accept: :any` without the marker, one of them with the reason in a plain comment); C builds its options in a variable, D has no upload; A, B, E, G not measured |
| UnsafeApi (table, Sobelow) | 100% | 93% | 100% | 100% | – | 82% | 53% | hard | D's, F's and G's FP groups (compression calls, compile-time and bounded atoms) removed in 0.5.0; the marker span and binding-line reads (0.5.0-rc.3) change no site in C or D, which hold no `unsafe-ok` marker; C, D, F: 0.8.0; with `priv/repo/` read (0.8.0): 11 new hits in C and D, all sites that take their marker (`fragment` column defaults, literal SQL in a backfill, seeds); F has no such folder; with `*Repo.query*` for `<App>.Repo.query*` (0.10.0): 16 new sites in C, which has five repos, all raw SQL, none in D and F; bounds through a named list and in a clause with several patterns (0.10.0): 7 false positives less in F, nothing new in C, D and F |
| UnsafeApi `:weak_hash`, `:ssrf`, `:redirect`, `:html` | – | 100% | 100% | 100% | – | 100% | 96% | hard (default) | 117 sites classified in C-G, 1 FP |
| UnsafeApi `:timing` | 0% s | 0% s | 50% s | – | – | 0% s | – | opt-in | 14% in C-G; A's `digest` group removed in 0.5.0 |
| UnsafeApi `:path` | – | – | – | 100% s | – | 100% s | – | opt-in | unmeasured (2 hits) |
| Credo LeakyEnvironment | – | – | – | – | – | – | 100% s | advisory, recommended | unmeasured (3 hits); not in the example |
| Credo UnsafeToAtom | – | 57% s | 50% s | 100% | – | 83% | 34% | advisory, recommended | misreads compile-time atoms (a Credo built-in); not in the example |
| ratchet `order_by_without_unique_last` | – | – | 80% s | 100% s | – | – | – | ratchet | new in 0.8.0; C 5 hits (with its unique fields `domain`, `domain_changed_from`, `team_id` named), D 5, F none; without the names C is 4 of 8; C's false positive is a query over a subquery that already returns one row per key; A, B, E, G not measured |
| ratchet `second_precision_timestamps` | – | – | 100% | – | – | – | – | ratchet | new in 0.8.0; C 46 hits, all read: each schema uses `Ecto.Schema` with no type set; D's wrapper sets microseconds (none counted), F has no `timestamps()`; A, B, E, G not measured |

Legend: `hard` means on in `config.credo.exs.example`, `advisory` not. `s` = sanity sample of
10 or fewer hits, `n/a` = helper- or project-specific check without a counterpart in that
project, `–` = no hits or not run. A status follows this rule (0.8.0):

- **Decide:** hard when every measured project with hits reaches 80 % and at least 5 hits are
  judged in total (TRUE, MARKER or FP; STATED and UNCLEAR do not count; dated private cells
  do). Otherwise advisory, also where section 1 of `core/process/checks.md` lets a check with few
  hits keep the level of its group. More hits never make a check worse; fewer than 5 are no evidence.
- **The one exception, project-specific checks:** a check that judges only against a helper, a
  table or a module the project names itself has no meaningful public hit, so it may stay hard
  with fewer than 5 judged hits. It never stays hard with a rate below 80 % on hits whose
  premise holds. Its README row says "project-specific". The list is closed:
  HandleInfoCatchAllViaHelper, HelperWriteRecheck, LowTrustEventGate,
  NoBareGetStateSyncInTests and the `names:` part of ForbiddenLocalHelper.
- **No row: UnreadSourceFile.** It is hard and has no precision to measure: it reports on the run
  (a file no check saw), not on code.
- **Private cells** (A, B, E, G) are not re-measured. They stay as dated; the Note cell says
  whether the group behind them is fixed. A private cell below the bar whose group is not fixed
  makes the check advisory.

### Known limits

- UnsafeApi `:html`: a literal keyword-shaped list `[{:safe, v}]` is not reported; in the AST
  it cannot be told from the keyword pair `f(safe: v)`, which is not HTML.
- UnsafeApi `atom` rows: a rebinding ends a bound for the code after it, not for the other
  arguments of the same call (`f(v = g(), String.to_atom(v))`, where Elixir passes the old `v`).
- NoApplicationPutEnvInTests: an `unquote(key)` is one key within a macro, by its name. A macro
  that gives the name another value between two `quote` blocks is not followed.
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
- NoWorkInRender, NoContextCallInComponent: a domain call is followed through the files of the run
  (`defdelegate`, private functions and left-out default arguments included, up to 8 calls deep). It passes only
  when every call on the way is known to compute from its arguments; a repo, query, process, clock,
  random, file, network, ETS or application environment call is work. What cannot be followed is reported as
  before: a macro, a function `use` or `import` brings in, a protocol, a dependency, `apply/3`,
  a dynamic module or function, a template. Of the dependencies only `Ecto.Changeset` is known:
  its functions compute, `unsafe_validate_unique` reads. Cost if wrong: a function value taken from a struct,
  a map or a module attribute and passed on (`Enum.map(rows, spec.loader)`, `Enum.map(ids, @loader)`),
  and a protocol called by the standard library (`to_string(struct)`), are not seen.
  NoContextCallInComponent skips a function that ends in the `socket` it takes, or in a call that
  can give it back (`assign(socket, ...)`, a function of the file that does); a domain call, a
  predicate, an operator and a standard library call do not.
- NoContextReadInUpdate: one issue per call site; a call whose function only computes (the
  walk of NoWorkInRender, which knows `Ecto.Changeset`) is not reported; `guards:` (load-once
  helpers whose capture arguments are not followed). Guarded: `assign_new`; `if`/`unless`/`cond`
  on `changed?/2`, a value kept on the socket compared with a new one or with `nil` (not
  with another literal or a module attribute),
  `is_map_key(socket.assigns, :key)`/`Map.has_key?/2` or a `loaded*` flag; the clauses of a
  `cond` after a guard clause that gives the socket back; loaders with an unchanged-socket
  clause. With `or`, both sides must be such a condition. Cost if wrong: both branches of a
  guarded `if` pass, so a load in the branch for "nothing changed" is not seen. Give `allow:`
  the calls that read no database but cannot be followed.
- NoReadInBroadcastHandler: one issue per call site; recovery paths
  (`{:error, _}`/`:not_found`/`nil` case clauses, `nil`-field or absent-key clauses)
  are not followed; page callbacks (`page_behaviours:`, `page_callbacks:`) and
  `derive_modules:` count as handlers. A tag the file sends to `self()` and no `*broadcast*`
  call of the run carries is not watched: a message that also arrives through a wrapper with
  another name is then missed, and the one-file hook sees only the file's own broadcasts. A call that
  `forbidden:` names is followed through the run (up to 8 calls deep) and reported only when it is
  seen to reach a repo or raw SQL (0.12.0). A getter through a dynamic module, a protocol, a macro or an
  `import` with `except:` or `only: :functions`, and a read inside another process (`GenServer.call`), are not seen. `remote_depth:` (default 0)
  finds a read behind a call that no pattern names; without the database filter it had 33%
  precision on project A at depth 3, and with it nothing false is left there, but no payload
  handler of a measured app has a true hit either, so the default stays and PAY-04 asks for the
  cross-module review.
- IndexFromParams: a param that a call hands to a function of the project is followed, up to four calls
  deep, through module names, a `defdelegate` and an `import` written in the file; an index used in
  another file is reported at the call, where the marker stands too (0.12.0). Not seen: a param inside a
  map, list or tuple argument or put into the socket first, a function that a `use` brings in or a
  dynamic module holds, and a parser that parses with another function of its own. A range-checked
  position in any function but `List.delete_at` stays silent too: most such sites of project A are drags,
  several with the version of the list, and the check cannot tell those from a wrong row. A drag written
  with `List.delete_at` and `List.insert_at` is reported; where the event brings the version of the list
  and the server compares it, mark the line.
- EditedRowOnlyInSocket reads one module: a row that a link (`<.link patch>`), `mount/3`, `update/2` or another module
  puts into the socket, a write in another module, and a row that shares a struct in the socket with the typed text
  (`draft.id`, `draft.params`) are not seen. Nor are an id under another name (`%{"note" => id}`), a row put there with
  `update(socket, :editing, ...)`, and a write through an imported function or through `cast/3` straight into the Repo.
  A form that is itself called `row`, `key` or `slot` looks as if it named its row and is passed.
  It does not read the page: a form in a dialog that covers the other rows,
  and an id and version that only the context compares, need the marker.
- UnboundedIdParse: an id that is only compared or interpolated, or bounded from above in
  the same function, passes (0.8.0).
- ForbiddenLocalHelper `shapes:`: only in a module with a write path; the other branch of a
  blank-to-nil shape must give the text back; a trim that only feeds a date, time or decimal
  parser passes (0.8.0).
- UnboundedIdParse: `id_names:` globs; only parses of ids (argument, result binding,
  function name) fire.
- ControllerParamGuards: `router:` (path segments of the action are exempt, matched by the
  controller's full module name; where the router file does not say it, as for a route inside a
  macro or a scope alias that is no literal module, by the last name, so controllers of one name
  share those segments); sub-maps bound by a map pattern need no guard.
- NoTokenInLog: share codes are not in the default `patterns:`. A module attribute that the
  file sets to a literal string only is not reported, whatever it holds; a secret written into
  the source is a finding of its own.
- LowTrustEventGate: `optional_mounts:` (`mount_current_*`).
- ForbiddenLocalHelper: per-name `body:` and `except_paths:`.
- SwallowedChangesetError: only submit handlers (`phx-submit` events of the module,
  `submit_events:`, `submit_patterns:`); `dynamic_receivers:` (`a.store.save`);
  write-name prefixes and local calls followed to `depth:` 4; `trust_specs:` (on by default) reads the
  callee's `@spec` from every file of the run (a spec index built once per run, like
  NoReadInBroadcastHandler's `remote_depth:`); a callee without a spec is checked.
  A callee that is a `defdelegate` without its own `@spec` takes the spec of its target
  (through further `defdelegate`s, up to 8 hops), when the target's file is in the run.
- Checks that follow local functions (`depth:`) follow a call that leaves out default arguments,
  a capture, and a call of the own module by name (`__MODULE__.load(s)`, `MyAppWeb.Page.load(s)`).
- OneWritePerEvent and CatchAllElse: a domain call named like a write is none when its function, followed through
  the files of the run, reaches no repo write or transaction, no message to a process, no
  broadcast and no ETS, file or network write; a call into a dependency or a protocol cannot be
  followed and counts by its name. For OneWritePerEvent a capture counts like the `fn` it stands for; of the `receive` clauses, and
  of the `rescue`, `catch` and `else` clauses of a `try` or function, the one with the most
  writes counts; the shared `write_prefixes:` list.
  The shared default leaves out `resolve`, `open` and `pick` (lookups as often as writes) and holds `accept`, `dismiss`, `find_or_create` and `get_or_create`; a project
  whose own verbs write adds them through `write_prefixes:`. CatchAllElse: a capture `&Mod.fun/1`
  returned or passed is a value, not a call of `Mod.fun`.
- NoStatePeek: a variable bound to the state is tracked within one body.
- NoIoInInit: captures stored as data are not followed. A repo's `config/0` is no IO also when
  the repo's `init/2` callback does some. NoRawErrorNearLogger:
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
  `{:ok, old}` of a saved `fetch_env`, a literal module-alias key, an `unquote(key)` within one macro, a helper that takes the key as a
  parameter when every call of it is such an undo and names the key, and a setup `on_exit` delete of a key
  a test of the module puts. A put of a literal default in `on_exit` is not proven a restore: the
  site takes `# app-env-ok: <default>`.
- ComponentWithoutAttrs: a component that assigns every key it reads itself has no input to
  declare. NoFunctionInAssigns: a literal `fn` without a captured variable is the same value on
  every render; a local counts as constant only when every binding of its name in the function is
  `name = <literal>` or `name = @attribute`. The ComponentWithoutAttrs test is on the definition, not on the call sites
  (`<.x />`): a key the function assigns itself overwrites a passed one, so the effect is the
  same; assigns inside an `if`/`case` branch count for every branch (cost if wrong: one branch
  that leaves a key to the caller is not seen).
- GenServerCallInOwner: a server written through a wrapper (`use MyApp.Server`) is an owner once
  the wrapper is in `server_uses:`; the default also holds `Phoenix.Channel` (a channel is a GenServer).
- NoContextReadInUpdate: a message clause of `update/2` (a map pattern as the first argument,
  not bound as a whole, with a literal, tuple or map value) is reached by `send_update/3`, not by a
  parent render. Cost if wrong: a parent-render clause that matches a literal value is not seen.
- NoCatchAllWithElse: shares the exemption with CatchAllElse (`disable_check:`); which clause
  each of the two reports is in its explanation and its row above.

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
- ForWithoutKey, ForBlockWithoutKey: a template is controller-only when its module is named
  `*HTML`, calls `embed_templates`, its `*Controller` is in the run and nothing but a controller
  names it, in code or in HEEx, in no other module and no `.heex` file the module does not embed
  (the module's `~H` passes). For the names, the `.heex` files beside and below the folders of the
  run's source files are read from disk. A `.heex` file itself is judged by "Templates" above. A run without the controller, the hook after an edit included,
  reports them; a run without the other caller (a one-file run on the module and its controller)
  accepts them. The `for_without_key` ratchet counts them.
  A component module passes too when a controller or view reaches it by name (in code, `~H`,
  its `.heex` files and what its `use` quotes) and no LiveView, LiveComponent, `layout:` module
  or template of no known module does; controllers and routers pass nothing on. It takes a run
  with a LiveView and a controller. A module named only dynamically (`apply/3`, a module in an
  assign) is not seen, and a run without the LiveView that uses it accepts it.
- PhxClickOnlyOnButtonOrLink: a wrapper passes for a literal `<button>` or radio or checkbox
  inside it, not for a component (`<.button>`, `<.input>`); a control the keyboard skips by
  CSS other than the class `hidden` is not seen.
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
components without attr/slot as ComponentWithoutAttrs reports them; the context-alias
ratchet was dropped (a `boundary` `exports:` list enforces it at compile time).
Over the lib directory:

- `order_by_without_unique_last` (ECTO-24): paged queries (`offset`, or a call named in
  `pagination_calls:`, default `paginate`) and "latest" queries (a descending key with a
  `limit`, or `last/2`) whose last order key is not unique and whose order does not hold every
  `group_by` key. `:id` is unique; name other unique fields in `unique_keys:`. The names hold
  for every table, so name a field only when it is unique wherever a query ends in it, and mark
  the single query otherwise (`# order-ok: <reason>`, on or above a line of the query up to
  its last order, limit, offset or pagination call). Not counted: an ascending list with a
  `limit` alone (a batch of work, but also a keyset page), a last key it cannot read (`^sort`,
  `fragment`, `count/1`) and a query built in steps (`order_by` in one binding or function,
  the limit in another).
- `second_precision_timestamps` (ECTO-27): `timestamps()` that resolve to `:naive_datetime`
  (Ecto's default) or `:utc_datetime`, from the call and the last `@timestamps_opts` written
  before it, in the schema or in the project's `use` wrappers (`__using__`, or the function of `use MyAppWeb, :schema`). Not counted: a
  schema that reaches `use Ecto.Schema` only through a wrapper outside the lib directory, and
  options that are no literal. Marker `# timestamps-ok: <reason>` above the call or `schema`.

### Closed candidates

Planned checks that were measured and not built:

- A `string_keyed_forms` ratchet (LV-20, a form over a string-keyed map): on C, D and F every
  `to_form(` takes a changeset and `for={%{...}}` is counted by `inline_to_form`. What no count
  holds is `for={@conn}` or `for={@conn.params}`, 17 tags on C and none on D or F: 14 of them
  post to a controller with no record a changeset could come from (login, two-factor codes,
  password reset, consent, a hidden-field confirmation, a navigation select), 3 create a
  record.

- Keyset pages in `order_by_without_unique_last` (an ascending query with a `limit` whose
  `where` asks for more than a pinned value of its last order key, `m.position > ^after`): 2 on A,
  none on C, D and F, and both are right as they are (0.12.0). Their key is unique among the
  rows the `where` keeps, by an index over two columns, and the query does not show that. The
  count goes on reading an ascending list with a `limit` alone as neither paged nor latest.
- SpecReturnShape (a public context function whose `@spec` returns `term()`, `any()` or a
  bare `map()` and so hides an error return, FP-01): 36 such functions on C, D and F, at most
  2 hide one, so at most 6% (0.8.0). The others are generic wrappers that hand back what a
  passed function or a cache gives (one already lists its own error), builders of plain maps,
  lookups that give a value or `nil`, and values that cannot fail. No narrowing that keeps 5
  hits can reach 80%. FP-01 stays a review rule.
- RefuteRawHtmlLiteral (a refuted literal with `'`, `"` or `&` on rendered HTML, TEST-17):
  4 hits on C and D (F none), at most 1 true, so at most 25% (0.8.0). All 4 refute a raw
  controller response (`html_response`). There, as in a `~H` template rendered to a string,
  these characters are escaped only in interpolated values; static template text keeps them,
  so a refute of such text does fail when the text is on the page. 3 hits refute static
  template text; the 4th refutes a text no source of its app holds. The check cannot see where
  a page's text comes from. `Phoenix.LiveViewTest.render/1` (and the `render_*` events on a
  view) is different: it writes the page anew and escapes all text outside `script`, `style` and
  similar raw-text elements, so a literal with `'` or `"` never matches that escaped text and a
  refute of text there always passes.

## Credo's ForbiddenModule (ELX-04)

`Credo.Check.Warning.ForbiddenModule` matches the forbidden module's name only where it is
written out in full: a call, an `alias` line (`alias X, as: Y` is flagged on that line), a
multi-alias (`alias A.{B}` is expanded). It compares the literal alias text and does not
resolve aliases, so `alias MyApp.Teams` followed by `Teams.Memberships.f()` passes. Use it as a
cheap tripwire; a guarantee is the `boundary` compiler (SEC-01; adopt skill, step 10). Source:
https://github.com/rrrene/credo/blob/master/lib/credo/check/warning/forbidden_module.ex

## Holding an owner

When a rebuild gives a job one owner (one module that makes the outgoing requests, one that reads the
clock, one that announces a change), a row in the `rules:` table of ForbiddenCall reports everybody
else who does that job:

```elixir
%{
  id: "OWNER-HTTP",
  message: "outgoing requests go through MyApp.OutboundHttp (timeouts, no redirects)",
  calls: ["Req.request*", "Req.run*", "Req.get*", "Req.head*", "Req.post*", "Req.put*", "Req.patch*", "Req.delete*"],
  paths: ["lib/"],
  except: ["lib/my_app/outbound_http.ex", "lib/my_app/outbound_http/"],
  baseline: false
}
```

- `calls` names the functions that do the job. `Req.*` would also report `Req.Response.get_header/2`, which only reads an answer: a pattern on a module covers the modules below it.
- The row is the only list of owners. The message names the owner and why it owns the job.
- `except` compares the start of the path. The owner's file and its folder are two entries:
  `lib/my_app/outbound_http` alone also exempts `lib/my_app/outbound_http_old.ex`.
- `baseline: false` because the rebuild deletes the old way, so the row starts at zero. Without it
  a new hit can take the place of an old one in the same file: the baseline counts per file, all
  rows together. While old calls remain, leave the key out and add it with the last of them.
- **What it sees:** a call of a named function through an alias, a pipe or a capture. **What it does
  not see:** a bare call after `import`, `defdelegate`, `apply/3`, a module held in a variable or
  attribute, a second implementation of the same job, and data: `%Row{}`, `from r in Row`,
  `Repo.get(Row, id)`. `locals: [:announce]` (atoms) adds the bare call, but by its name alone: a
  function of that name in any other module is a hit too, so use it only for a name nobody else has.
- A `# credo:disable-for-next-line` comment silences the row and needs no reason. A project that
  holds owners this way searches for it in its gate: `git grep -n 'credo:disable' -- lib`.
- So a row cannot hold "only this module writes this table". For data use what makes the wrong way
  impossible: a database constraint, a private function, a schema that `boundary` does not export.

## Baseline

The checks are hard; the sites that existed when a check was added are held by a
per-file ratchet, `config/buenzli_baseline.exs` (or the path in
`BUENZLI_BASELINE_FILE`). `BUENZLI_BASELINE=off mix credo --format json` gives the
raw counts; `mix buenzli.credo_baseline --write` writes the file, `--check` fails
when an entry can be lowered or rose. `--write` refuses a count that rose (it names check, file,
old and new count, exits 1 and leaves the file as it was); `--write --allow-rise` writes it, for a
new or changed check, with the reason in the commit. A first write, a fall and a rename (up to what
the check's entries of files that no longer exist allowed) need no flag. A baseline that does not
evaluate (merge conflict markers, for example) stops `--write` and `--check` with an error that names
it: resolve the file (either side will do, then `--write`), or delete it for a first write, or use
`--write --allow-rise`; the last two check no rise. When Credo left out a file (a syntax error, or longer than
`parse_timeout`), the task names it, writes nothing and exits 2, whether or not the config holds
UnreadSourceFile: the counts of that file would be missing. It exits 2 the same way when no enabled
check is a `Buenzli.*` check, and for any argument besides its flags.

A site that a `credo:disable` comment drops is in no count, neither in the baseline file nor in a `mix credo` run. Prefer the check's own marker where it has one: it carries the reason.

A gate runs `mix buenzli.credo_baseline --gate` in place of `mix credo --strict` followed by
`--check`: one Credo run with the output of `mix credo --strict`, the project's own checks and
Credo's included. It exits with 2 for an unread file or a failed run, whatever Credo's status is;
else with Credo's status when that is not 0; else with 1 when a committed count rose or can be
lowered (an entry whose check is off or whose file is gone counts as 0). It takes no Credo options.
On a public app (D: 846 files, 48 to 119 checks, 20 cores under other load, 2026-12-24) `--gate`
took 56 to 63 s, `mix credo --strict` 61 to 95 s and the `--check` after it 42 to 49 s.

Every check reaches the baseline through `Common.finish/4` (a package test runs each check on a
fixture with a baseline allowance and fails for a check that ignores it). Four exceptions to
read: UnreadSourceFile reports on the run, not on code, and an entry for it would hide unread files,
so it ignores the baseline; UnsafeApi's non-literal SQL hits are hard on purpose and never baselined; so are the hits of a
ForbiddenCall row with `baseline: false`; SizeGuard's
`size_allowlist.exs` entries are its own shrinking list, and its remaining outliers go through the
baseline as well. What is reported past the baseline (those hits, a stale allowlist entry, a config
notice) is in none of the task's counts.

Licence: MIT, see the root [LICENSE](../../../LICENSE); adapted third-party wording:
[THIRD-PARTY-NOTICES.md](../../../THIRD-PARTY-NOTICES.md).
