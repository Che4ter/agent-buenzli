---
paths:
  - "lib/my_app_web/**"
---
<!-- stacks/elixir/rules/liveview.md · loads on web code · Paths use `my_app` as a placeholder; rewrite it to the app name when copying (see `stacks/elixir/rules/README.md`). Merges the earlier forms.md and liveview-additions.md (former ids: `stacks/elixir/CHANGELOG.md`). Tests: testing.md. -->

# LiveView

`(policy)`: a project decision, not an official doc; a project overlay may differ.

## Mount and async

- **LV-01** `mount/3` runs twice (dead, then connected): keep its queries cheap and indexed, and the dead render must show the page. Slow or optional loads go to `assign_async`; URL-dependent loads to `handle_params/3`, which runs after mount and on every patch.
- **LV-02** Async tasks start only on the connected mount, so the dead render shows the loading state; data needed in the first paint (title, breadcrumb) is loaded synchronously and cheaply.
- **LV-03** An async function captures plain values, never `socket`, and never calls a linking `Task.async` inside. *(compiler and `enable_expensive_runtime_checks`)*
- **LV-04** An `assign_async` function returns `{:ok, %{key => value}}` with exactly the keys passed, or `{:error, reason}`; render each key through `<.async_result>` with both `:loading` and `:failed` slots. *(check: AsyncResultWithoutFailed, advisory)*
- **LV-05** `start_async/3` with a name in flight keeps only the later result; call `cancel_async/3` first to really replace work. Handle `handle_async(name, {:ok, r}, s)` and `{:exit, reason}`, and treat `{:ok, {:error, _}}` as its own branch that clears the loading state. *(check: HandleAsyncWithoutExit)*
- **LV-41** An async result (an upload, a `start_async`, a job's reply) carries the context it started for (the record or page id captured at the start) and is applied to that context; a result whose context is no longer the current one is applied to its own record or dropped, never to the one the view shows now. *prevents* an upload or a result landing on the page the user switched to. *(test: start, switch to another record, finish; the result lands on the first record)*

## Data flow and assigns

- **LV-06** `render/1` and function components only format assigns: no database or context calls, no clock reads; function components never call contexts. *(test-only Repo guard on the render span)*
- **LV-46** A LiveComponent's `update/2` reads no database on a parent render, which calls it again: load in `assign_new/3` or in the parent and pass the result as an attr. *(check: NoContextReadInUpdate, advisory; `# update-load-ok: <reason>`)*
- **LV-07** Assign what the template reads, nothing more: no closures, no event logs or payload copies; never pass `assigns` wholesale (`{assigns}`) or spread dynamic attrs, except `{@rest}` of a declared `:global` attr on an HTML element; on a component call it turns change tracking off for that call (mark a deliberate passthrough). *(check: NoDynamicAttrSpread, NoAssignsAsValue)*
- **LV-08** Never `Map.put`/`Map.merge` into `assigns`; use `assign/3`, `assign_new/3`, `update/3`, in function components too. *(check: ForbiddenCall)*
- **LV-09** Compute values in callbacks, not as locals bound in `render/1` or a template before the markup; only `case`, `for` and `if` bindings stay tracked. *(compiler warns)*
- **LV-10** Pass a component the fields it renders (`name={@user.name}`), not a whole struct, when it uses one or two fields.

## Streams

- **LV-11** A growing list is a stream and the stream is its only copy: keep ids, counts or a version in assigns, never the rows; never `Enum` or `length` over `@streams`. *(check: StreamRowsInAssigns, advisory)*
- **LV-12** On a broadcast or toggle, `stream_insert`/`stream_delete` the one changed row (insert it again when its rendering depends on a changed assign). `reset: true` only when the filter, screen or selection changes; then refetch and re-stream (`stream(socket, :posts, list_posts(scope), reset: true)`). *(check: StreamResetPlacement, advisory)*
- **LV-13** The container has `phx-update="stream"` and a unique id; each child `id={id}`; never rewrite the generated ids.
- **LV-33** A non-stream child inside a stream container needs an id and is never removed; an empty state is a sibling with `hidden only:block` (an empty or count assign only when the template needs it elsewhere).
- **LV-14** `stream_configure/3` runs once, before the first insert; in a LiveComponent in `mount/1`, never in `update/2`.
- **LV-15** A stream `:limit` is not remembered: pass `limit:` on every `stream_insert/4`, and load only `limit` items for the dead render.
- **LV-16** In `stream/4` and `stream_insert/4`, `at: -1` (the default) appends and `at: 0` prepends (the upstream usage-rules line "prepend … `at: -1`" is wrong). `stream_insert` of an existing item updates it in place and ignores `:at`; to move it, `stream_delete` then insert. Inserting a list at `at: 0` reverses it.
- **LV-17** Never `temporary_assigns` for data that is also streamed, and never for a form.

## Templates

- **LV-18** `:key` on every `:for` whose items change (plain lists included); the key must be unique within the list (a duplicate raises at render): use a row id, never a label or content; when no unique id exists, mark the site (`for-key-ok`) instead of inventing a key. It works on tags and components; on a slot it does not compile. An inner `:for` over the outer loop's variable is not checked (only a `:for` over an assign is), so a marked outer block hides it. A filtered `:for={x <- @list, cond}` may not format; filter in the assign instead. HEEx syntax: `{@x}` in text and attributes, `:for`/`:if` attributes, `<%!-- --%>` comments. *(check: ForWithoutKey, ratchet)*
- **LV-47** A block `for` in HEEx (`<%= for … %>`) cannot carry `:key`, so LiveView keys it by index: use `:for` with `:key` (LV-18), or mark the site (`<%!-- for-ok: <reason> --%>`); a `for` over a declared slot is exempt. *(check: ForBlockWithoutKey)*
- **LV-19** Function components declare attrs and slots, with `default:` on optional component attrs; never `Map.get(assigns, :x, default)` or `assigns[:x]`. *(check: ComponentWithoutAttrs, ratchet)*
- **LV-40** DOM ids are built from the row's unique key (`"entry-#{entry.id}"`), never from a hash of its content (`:erlang.phash2/1`) or another value that can collide. *prevents* two elements with one id, which breaks patches, streams and hooks. *(check: HashedDomId, advisory)*

## Forms and writes

- **LV-20** Every form is `to_form(changeset)` + `<.form for={@form} id=… phx-change phx-submit>` + `<.input field={@form[:x]}>`; templates never read a raw changeset or a string-keyed draft map; validate on change with `to_form(cs, action: :validate)`; the changeset is the only validator (ECTO-02; `maxlength` on an input is UX only). *(check: ratchet `raw_form_tags`)*
- **LV-34** A new form starts from the form generator (`mix buenzli.gen.form`: a LiveView whose form carries its version, LV-22, and skipped tests to fill), and a list whose rows are edited in place from `mix buenzli.gen.live_list ... --edit PATH` (one component per open row owns its text and version, the open rows stand in the URL). Neither writes a context; both print what the context needs to compare that version: `get_x!(scope, id)`, `change_x(scope, x, attrs)` and `update_x(scope, x, attrs)` must exist (`mix phx.gen.live` writes them); never add one without the scope to make the view compile (SEC-01, SEC-02).
- **LV-21** Match `{:error, %Ecto.Changeset{}}` explicitly and return it to the form (a bare `{:error, _}` hides form errors; assign `to_form(cs, action: :validate)`); map every other `{:error, reason}` to its own true message. A "changed meanwhile" message only for a real stale conflict. *(check: SwallowedChangesetError, advisory; `# changeset-ok: <reason>` when the write cannot return a changeset)*
- **LV-22** A form that edits a shared row carries the loaded `lock_version`, and the row's id where the same view can open another row (the handler loads that id through the scope, never "the open one"). Its hidden input takes the version from `@form.params`, else from the row, not from `@form[:lock_version].value`: Ecto up to 3.15.0 returns a refused changeset with the version already raised, so the second click would overwrite the other change. Another user's write never redraws an open form, not even an untouched one, unless each field also sends the text it was drawn with: the browser keeps the text of a focused field (https://hexdocs.pm/phoenix_live_view/form-bindings.html#javascript-client-specifics), and it would go out under the new version. On `:stale` keep the input, say the row changed (and by whom when known), offer a reload, never retry silently. Presence is only a hint. *(check: EditedRowOnlyInSocket, the id only)*
- **LV-36** After an action that bumps a row's `lock_version`, the view reopens or re-renders that row's edit form from the refreshed data, never from a variable bound before the refresh. *prevents* a false `:stale` on the next save (LV-22). *(test: run the action, reopen the form, the save succeeds)*
- **LV-23** Debounce text inputs (`phx-debounce` in ms, or `"blur"` for expensive validation) and throttle key, scroll and drag events; this is UX, not a security limit (WEB-16).
- **LV-24** A `phx-click` write outside a form uses `phx-disable-with`, or a request id (FP-11). LiveView already guards form submits.
- **LV-39** A `handle_event/3` for a control that exists only in one UI state (an open dialog or picker, an active mode) checks that state in the socket first and ignores the event (`{:noreply, socket}`) when the state is gone; it never crashes on a late or forged event. *(test: send the event with the state closed; the view stays up and nothing is written)*
- **LV-31** One submit is one context write: one call into one context function in one transaction (FP-10). *(check: OneWritePerEvent)*

## Navigation and URL state

- **LV-25** `(policy)` One `live_session` per auth level and `on_mount` set. Links within a `live_session` use `<.link navigate|patch>` (`push_navigate`/`push_patch`); crossing a `live_session` or leaving LiveView (controller routes: downloads, sign-out and OIDC, POST forms) uses `href`/`redirect` deliberately, with `# nav-ok: <reason>` where a check cannot tell. Layouts and shared components: LV-37. *(router test)*
- **LV-26** Shareable or reconnect-surviving state (tab, filter, sort, search, selection, the row open for editing) lives in the URL and is re-parsed in `handle_params/3`; change it with `patch`; `handle_params/3` runs on every patch, so it loads the row and builds its form only when the id in the URL is not the open one, else a filter throws the typed text away; typing in a search box patches with `replace: true`. URL parsers are total (malformed gives the empty value) and never create atoms.
- **LV-37** `(policy)` A layout or shared component rendered by views of more than one `live_session` builds its links through one helper that picks `patch`, `navigate` or `href` from the current `live_session` (assigned by an `on_mount` hook of each `live_session`, never read from private socket fields) and the target route (`Phoenix.Router.route_info/4`) (LV-25); it never hard-codes `navigate` or `push_navigate`. *prevents* cross-session `navigate`s in headers, footers, logo links and buttons (a failed live join plus a full page reload each), which a sweep of the views misses.

## Components and client code

- **LV-27** Function component first; a LiveComponent only for its own state and events; a nested LiveView only for failure isolation or a separate lifecycle. JS commands (`Phoenix.LiveView.JS`) before hooks.
- **LV-28** For client-owned attributes (`<dialog open>`, `<details open>`) use `JS.ignore_attributes/2` from `phx-mounted`, not a hook.
- **LV-29** A hook element has a stable, unique, server-rendered `id` (the compiler requires one). A colocated hook is `<script :type={Phoenix.LiveView.ColocatedHook} name=".Name">` with `phx-hook=".Name"`; a hook used by several components lives in the shared hooks directory. Release build order: CFG-14. The JS-* rules apply to a colocated hook's script too: Read `.claude/rules/assets-js.md` before writing or changing one (its `.ex` or `.heex` file does not load it).
- **LV-30** Namespace `push_event/3` names per element (`"thing:#{id}:scroll"`): every hook listening for a name receives it.
- **LV-35** `phx-remove` runs only on the element LiveView removes directly, never on a descendant of a removed ancestor (backdrop, wrapping form, LiveComponent root): put `phx-remove` on the outermost element the server removes when the component owns it; otherwise run close-time cleanup such as `JS.pop_focus()` on every cancel path (close button, Escape, click-away, Cancel buttons) through one shared helper, and run server-close cleanup exactly once. For the default after-patch pushed event, handle it on a parent or window listener that survives the removal. On LiveView versions that support it, use `push_event/4` with `dispatch: :before` when the modal itself owns the handler. *prevents* a focus stack that grows with every open. *(review: does every way out of the modal run the cleanup, or does it rely on `phx-remove` on a nested node?)*
- **LV-38** `(policy)` A component `attr` that enables an action (renders a control whose event only some views handle) defaults to `false`; each view that handles the event opts in. *prevents* a crash (`FunctionClauseError`, or `UndefinedFunctionError` when the view has no `handle_event/3`) in a view without the handler. *(review: does a capability attr default to `true`?)*
- **LV-32** The view keeps derived values, never the event log or a copy of a message: messages are copied into the process, so a retained payload grows the heap. *(test: a socket-size budget helper)*

## Changes across screens or roles

- **LV-42** A plan for a change across screens or roles names, in the affected task and after opening the closest project reference module, which LiveView owns the route and events for each role, where the actor check runs, which context owns the reads and writes, and which named inputs shared components receive; a boundary that differs from the reference states its reason. *prevents* runtime ownership and permission choices made mid-implementation. *(review: does the plan name these boundaries, and does the code the reviewer opens agree?)*
- **LV-43** A review of such a change traces one changed interaction from its event through the actor check and the write to the visible update, broadcast included; where the write can commit before an error reaches the caller, it traces what a retry with the same request id does (FP-11), and a path whose work may grow per row gets a query-count test (TEST-12). *prevents* pieces that each pass review while the path between them (a missing actor check, a lost broadcast, a duplicate write on retry) was never followed. *(review: which interaction was traced, and what does the retry do?)*
- **LV-44** A form's `id` stays the same while the user edits it: never build it from a count, a list length or another value that changes during editing. Where the view can open another row in the same form, the inputs' ids hold the row's id (`to_form(changeset, id: "note-#{id}")`, in every `to_form` of that form, the one with `action: :validate` too, else the first keystroke replaces the input): LiveView takes an input with the same id for the same input, and a focused one, a select too, keeps the value of the row before, which then goes out with the new row's id and version. *(test in a real browser: focus a field, open the next row, save)* *prevents* lost input after a reconnect: form recovery finds the form by its `id` and replays it through `phx-change`; a form that `mount/3` and `handle_params/3` do not draw again (LV-26) is lost with its text.
- **LV-45** A form or input the user may be typing in is never removed, moved to another branch of the template or re-keyed by a re-render that another user's event triggers: a screen mode that holds inputs changes only on this user's own actions. *prevents* lost focus and a dropped Enter: a focused input keeps its value only while the element survives the patch. *(test: suspend the view, queue another user's broadcast before this user's focus or change event, resume, and assert focus and draft stay, in a real browser; TEST-20, TEST-26)*

Self-review checklist: `review.md` (read it before claiming a LiveView change done) and the `phoenix-liveview-dataflow` skill.

## Attribution

Some wording is adapted from community rule sets under the MIT licence (full notices: [THIRD-PARTY-NOTICES.md](https://github.com/Che4ter/agent-buenzli/blob/main/THIRD-PARTY-NOTICES.md)): the `elixir-phoenix-guide` skills by j-morgan6 (Copyright (c) 2026 Joseph Morgan; function-component attrs, HEEx syntax, stream and changeset-normalisation rules) and `claude-elixir-phoenix` by oliver-kriska (Copyright (c) 2025-2026 Oliver Kriska; the explicit changeset-error match).
