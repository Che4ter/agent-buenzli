defmodule Buenzli.Credo.NoReadInBroadcastHandler do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      placeholders: :error,
      messages: [],
      forbidden: [
        "MyApp.Repo.*",
        "Ecto.Query.*",
        "MyApp.*.get_*",
        "MyApp.*.fetch_*",
        "MyApp.*.list_*"
      ],
      allow: [],
      page_behaviours: [],
      page_callbacks: [derive: 1, tick: 1],
      derive_modules: [],
      depth: 4,
      remote_depth: 0
    ],
    explanations: [
      check: """
      A broadcast handler does bounded work and no database read: every event of a
      busy topic reaches every subscribed view, so a re-read per event multiplies load
      and latency. Keep content and membership from mount; derive from the event
      payload or the cached server state; coalesce bursts.

      Flags a `handle_info/2` clause (def or defp, so `attach_hook` handlers count)
      whose message is one of `messages:` (its atom or the tuple's first element) and
      whose body reaches a `forbidden:` call, following local functions up to `depth:`
      levels. A call in `allow:` (the grammar of `forbidden:`) is no read: a read of cached
      server state that a broad `forbidden:` pattern also matches. Calls into other modules are
      not followed by default (`remote_depth: 0`); a reviewer follows them (PAY-04). With `remote_depth:` above 0 it also follows calls
      into modules defined in any file of the same Credo run (also files outside its own
      `files:` scope), up to that many hops, with each module's recovery paths pruned, never
      into a call that is already a forbidden read; set it only after measuring its precision
      on your project. A `# broadcast-read-ok:` marker inside a followed module is not
      honoured at the caller, and `defdelegate`d and imported functions are not followed. Modules outside the run (dependencies, files left out of a partial
      run such as the one-file hook) are never followed; the runtime query budgets,
      `Buenzli.QueryBudget`, cover those.
      See "Credo on changed files only" in the package README.
      The page callbacks `derive/1` and `tick/1` of a module that declares
      `@behaviour` one of `page_behaviours:` (a shared page module that calls them
      after every relevant refresh and every tick) are handlers
      too; so are the public `derive/1,2` clauses of a module in `derive_modules:`.
      A tag of `messages:` that the file sends to its own process (`send(self(), …)`,
      `Process.send/3` or `send_after` with `self()`, also in a `~H` template) is no
      broadcast and its handler is not watched, unless a call named `*broadcast*` carries the
      same tag in any file of the run (the one-file hook sees only that file). A tag that
      reaches the process another way only (a broadcast wrapper with another name, a message
      held in a variable) is missed when the file also sends it to itself.
      Recovery paths are not per-event work and are not followed: a `case` clause
      for an error or absence (`{:error, _}`, `:error`, `:not_found`, `nil`), and a
      clause of a local function whose head matches a `nil` field
      (`defp read_state(%{assigns: %{content: nil}} = socket)`, the view mounted
      while the database was unavailable), and a bare-variable clause after one that only tests a key's
      presence (`def refresh(%{assigns: %{content: _}} = s)` then `def refresh(s)`:
      the key is absent, the same degraded mount).
      Marker: `# broadcast-read-ok: <reason>` on the handler line or the call line.
      Advisory: not in the example config (below 80%: a re-read of process or cache state that a
      `forbidden:` pattern matches is reported; `allow:` takes such a call).

      `messages:` defaults to `[]`, which watches no handler and reports one issue per run
      (on the first file whose Credo config comments do not drop it (for example a
      `credo:disable-for-this-file` with no check list, or with a list
      naming this check, also as a trailing comment); nothing when the check's `files:`
      passes no file) until it is set;
      list only messages that carry data; never list `{event, ids}` pings
      (PING-01: the re-read there is required, so the check stays off for ping topics). A project
      whose broadcasts are all pings does not add the check; where a copied config still has it,
      `{Buenzli.Credo.NoReadInBroadcastHandler, false}` switches it off.
      """,
      params: [
        messages:
          "Message keys (atoms) whose handlers must not read; list only messages that carry data, never `{event, ids}` pings. Defaults to `[]`, which watches no handler and reports one issue per run until set.",
        forbidden:
          "Calls treated as reads (\"Mod.fun\", \"Mod.prefix*\", \"Mod.*\"; `*` matches any part).",
        allow:
          "Calls that forbidden: matches but that read no database (a read of cached GenServer state); never reported.",
        page_behaviours: "Behaviours whose page callbacks run per broadcast and tick.",
        page_callbacks: "Callbacks (name: arity) treated as handlers in such a page.",
        derive_modules:
          "Modules (full names, a nested one too) whose public derive/1,2 run per broadcast.",
        depth: "How many local call levels to follow.",
        remote_depth:
          "How many module hops to follow into the project's own modules; 0 (the default) follows none."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Heex
  alias Buenzli.Credo.Common.ProjectIndex
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    # `messages:` has no neutral default: an empty list watches no handler, so it is reported
    # whatever `placeholders:` says (that param only opts a real `MyApp` out).
    if Params.get(params, :messages, __MODULE__) == [] do
      [
        Common.issue(
          IssueMeta.for(source_file, params),
          __MODULE__,
          "#{inspect(__MODULE__)}: param :messages is empty; this check reports nothing " <>
            "until you set it to your app's broadcast message atoms in config/.credo.exs " <>
            "(see config.credo.exs.example). A project whose broadcasts are all `{event, ids}` " <>
            "pings switches the check off (PING-01: it stays off for ping topics): " <>
            "`{Buenzli.Credo.NoReadInBroadcastHandler, false}`.",
          1
        )
      ]
    else
      Common.when_configured(source_file, params, __MODULE__, [:forbidden], &configured_run/2)
    end
  end

  @typedoc "Runs the check on the files with the given params."
  @type per_file_run(result) :: (keyword() -> result)

  # An empty `messages:` or a placeholder `forbidden:` is one configuration error, reported
  # once per run, not once per file (`Common.report_once/4`).
  @impl true
  def run_on_all_source_files(exec, source_files, params) do
    problem =
      Params.get(params, :messages, __MODULE__) == [] or
        Common.unconfigured(params, __MODULE__, [:forbidden])

    Common.once_per_run(exec, source_files, params, __MODULE__, problem || nil, fn run_params ->
      run_params = [{:broadcast_tags, broadcast_tags(exec, source_files)} | run_params]
      with_project_index(exec, source_files, run_params, &super(exec, source_files, &1))
    end)
  end

  @doc false
  # Calls `fun` with the params for the per-file runs. At `remote_depth: 0` nothing is
  # followed, so no index is built. Above 0 the index spans every file of the run, not only
  # the ones this check's `files:` filter passes (the contexts are outside the web scope),
  # and the params carry only a handle to it (`ProjectIndex.with_table/2`): Credo copies the
  # params into every per-file task. Handlers are still scanned in `source_files` only.
  @spec with_project_index(
          Credo.Execution.t(),
          [Credo.SourceFile.t()],
          keyword(),
          per_file_run(result)
        ) :: result
        when result: var
  def with_project_index(exec, source_files, params, fun) do
    depth = Params.get(params, :remote_depth, __MODULE__)

    # A non-integer `remote_depth:` counts as 0 (never a crash in every per-file task), and
    # with no source files (Credo's `:skip_run`) there is nothing to index.
    if is_integer(depth) and depth > 0 and source_files != [] do
      exec
      |> Credo.Execution.get_source_files()
      |> Kernel.++(source_files)
      |> ProjectIndex.build(&recovery_clauses/1)
      |> ProjectIndex.with_table(&fun.([{:project_index, &1} | params]))
    else
      fun.(params)
    end
  end

  defp configured_run(%Credo.SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    forbidden = Params.get(params, :forbidden, __MODULE__)
    allow = Params.get(params, :allow, __MODULE__)
    depth = Params.get(params, :depth, __MODULE__)
    remote_depth = Params.get(params, :remote_depth, __MODULE__)
    remote_depth = if is_integer(remote_depth), do: remote_depth, else: 0
    index = Keyword.get_lazy(params, :project_index, &ProjectIndex.empty/0)
    page_behaviours = Params.get(params, :page_behaviours, __MODULE__)
    page_callbacks = Params.get(params, :page_callbacks, __MODULE__)
    derive_modules = Params.get(params, :derive_modules, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)

    broadcast =
      Keyword.get_lazy(params, :broadcast_tags, fn -> broadcast_tags([source_file]) end)

    own = MapSet.difference(self_sent(source_file, ast, aliases), broadcast)
    messages = Enum.reject(Params.get(params, :messages, __MODULE__), &(&1 in own))
    funs = Calls.functions(ast)
    recovery = recovery_clauses(funs)

    walk = [
      prune: &prune_recovery/1,
      skip_clause: &MapSet.member?(recovery, {&1.name, &1.line}),
      # the first module of the file: the name a fully qualified self-call resolves to
      module: Aliases.full_name([{:__MODULE__, [], nil}], aliases),
      index: index,
      remote_depth: remote_depth,
      stop_remote: &read?(&1, &2, forbidden, allow)
    ]

    page_keys = page_keys(ast, aliases, page_behaviours, page_callbacks, derive_modules)

    handlers =
      for {{name, arity} = key, clauses} <- funs,
          clause <- clauses,
          label = handler_label(key, clause, messages, page_keys),
          do: {label, clause, name, arity}

    # One issue per call site in the handler, naming every read reached from it.
    issues =
      for {label, clause, name, _arity} <- handlers,
          not MapSet.member?(recovery, {name, clause.line}),
          not Common.marked?(lines, clause.line, ["broadcast-read"]),
          {line, reads} <- reads(clause.body, funs, aliases, depth, walk, {forbidden, allow}),
          not Common.marked?(lines, line, ["broadcast-read"]) do
        Common.issue(
          issue_meta,
          __MODULE__,
          "#{label} reaches #{Enum.join(reads, ", ")}, configured as forbidden (`forbidden:`): " <>
            "a broadcast handler does no database read; derive from the event or keep the data " <>
            "from mount. A call that reads no database (cached server state) goes into `allow:`.",
          line,
          reads |> hd() |> String.split(".") |> List.last()
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  # The message keys of every run file's `*broadcast*` calls. The publisher is usually a
  # context, outside the check's `files:`.
  defp broadcast_tags(exec, source_files),
    do: broadcast_tags(Enum.uniq(Credo.Execution.get_source_files(exec) ++ source_files))

  defp broadcast_tags(source_files) do
    for source_file <- source_files, reduce: MapSet.new() do
      tags ->
        source_file
        |> Credo.SourceFile.ast()
        |> Calls.unpipe()
        |> collect(tags, fn
          {{:., _, [_, fun]}, _, args} -> broadcast_args(fun, args)
          {fun, _, args} -> broadcast_args(fun, args)
          _node -> []
        end)
    end
  end

  defp broadcast_args(fun, args) when is_atom(fun) and is_list(args) do
    if Atom.to_string(fun) =~ "broadcast", do: Enum.map(args, &Calls.message_key/1), else: []
  end

  defp broadcast_args(_fun, _args), do: []

  # The message keys the file sends to its own process, `~H` expressions included.
  defp self_sent(source_file, ast, aliases) do
    templates =
      for {first, text} <- Heex.heex_texts(source_file),
          {offset, kind, code} <- Heex.heex_expressions(text),
          do: Heex.expression_ast(kind, code, Heex.heex_line_at(first, text, offset))

    collect(Calls.unpipe([ast | templates]), MapSet.new(), fn node ->
      case self_message(node, aliases) do
        nil -> []
        message -> [Calls.message_key(message)]
      end
    end)
  end

  defp self_message({:send, _, [{:self, _, []}, message]}, _aliases), do: message

  defp self_message({_, _, [{:self, _, []}, message | _]} = node, aliases) do
    if Calls.target(node, aliases) in [
         {"Kernel", :send},
         {"Process", :send},
         {"Process", :send_after}
       ],
       do: message
  end

  defp self_message(_node, _aliases), do: nil

  # `acc` plus the keys `keys_of` reads at each node of `ast`.
  defp collect(ast, acc, keys_of) do
    {_ast, acc} =
      Macro.prewalk(ast, acc, fn node, acc ->
        {node, node |> keys_of.() |> Enum.into(acc)}
      end)

    acc
  end

  defp handler_label({:handle_info, 2}, clause, messages, _page_keys) do
    key = Calls.message_key(hd(clause.args))
    if key in messages, do: "handle_info(#{inspect(key)})"
  end

  defp handler_label({name, arity}, _clause, _messages, page_keys) do
    if {name, arity} in page_keys, do: "#{name}/#{arity} (runs per broadcast)"
  end

  # The {name, arity} callbacks that run per broadcast in this module: the page
  # callbacks when it declares a page behaviour, derive/1,2 when it is a derive module.
  defp page_keys(ast, aliases, page_behaviours, page_callbacks, derive_modules) do
    {_ast, {behaviours, modules}} =
      Macro.prewalk(ast, {[], []}, fn
        {:@, _, [{:behaviour, _, [{:__aliases__, ameta, parts}]}]} = node, {b, m} ->
          {node, {[Aliases.full_name(parts, aliases, ameta[:line]) | b], m}}

        {:defmodule, meta, [_ | _]} = node, {b, m} ->
          {node, {b, [Aliases.full_name([{:__MODULE__, meta, nil}], aliases) | m]}}

        node, acc ->
          {node, acc}
      end)

    pages = if Enum.any?(behaviours, &(&1 in page_behaviours)), do: page_callbacks, else: []

    derive =
      if Enum.any?(modules, &(&1 in derive_modules)), do: [derive: 1, derive: 2], else: []

    pages ++ derive
  end

  # A call is a read when a `forbidden:` pattern matches it and no `allow:` pattern does.
  defp read?(mod, fun, forbidden, allow),
    do: Calls.call_matches?(mod, fun, forbidden) and not Calls.call_matches?(mod, fun, allow)

  defp reads(body, funs, aliases, depth, walk, {forbidden, allow}) do
    body
    |> Calls.reached_calls(funs, aliases, depth, walk)
    |> Enum.flat_map(fn
      {:remote, mod, fun, _arity, line} ->
        if read?(mod, fun, forbidden, allow), do: [{line, "#{mod}.#{fun}"}], else: []

      _local ->
        []
    end)
    |> Enum.reverse()
    |> Enum.group_by(&elem(&1, 0), &elem(&1, 1))
    |> Enum.map(fn {line, names} -> {line, Enum.uniq(names)} end)
    |> Enum.sort()
  end

  defp prune_recovery({:case, meta, [subject, [do: clauses]]}) when is_list(clauses) do
    clauses =
      Enum.map(clauses, fn
        {:->, m, [[pattern], body]} ->
          if recovery?(pattern), do: {:->, m, [[pattern], nil]}, else: {:->, m, [[pattern], body]}

        other ->
          other
      end)

    {:case, meta, [subject, [do: clauses]]}
  end

  defp prune_recovery(node), do: node

  defp recovery?({:error, _}), do: true
  defp recovery?(atom) when atom in [:error, :not_found, nil], do: true
  defp recovery?({:when, _, [pattern | _]}), do: recovery?(pattern)
  defp recovery?(_), do: false

  # {name, line} of the recovery clauses of every function.
  defp recovery_clauses(funs) do
    for {_key, clauses} <- funs,
        {clause, index} <- Enum.with_index(clauses),
        head_has?(clause, &match?({_, nil}, &1)) or
          (bare_head?(clause) and
             Enum.any?(Enum.take(clauses, index), &head_has?(&1, fn pair -> presence?(pair) end))),
        into: MapSet.new(),
        do: {clause.name, clause.line}
  end

  # A head with a map pattern holding a `key: value` pair for which `pred` holds.
  defp head_has?(%{args: args}, pred) do
    {_ast, found} =
      Macro.prewalk(args, false, fn
        {:%{}, _, pairs} = node, acc -> {node, acc or Enum.any?(pairs, pred)}
        node, acc -> {node, acc}
      end)

    found
  end

  defp presence?({key, {:_, _, ctx}}) when is_atom(key) and is_atom(ctx), do: true
  defp presence?(_pair), do: false

  defp bare_head?(%{args: [{name, _, ctx} | _]}) when is_atom(name) and is_atom(ctx), do: true
  defp bare_head?(_clause), do: false
end
