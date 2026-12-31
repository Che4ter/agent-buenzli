defmodule Buenzli.Credo.NoSystemClock do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      calls: [
        "DateTime.utc_now",
        "NaiveDateTime.utc_now",
        "NaiveDateTime.local_now",
        "Date.utc_today",
        "Time.utc_now",
        "System.os_time",
        "System.system_time",
        ":os.system_time",
        ":erlang.system_time",
        ":calendar.universal_time",
        ":calendar.local_time",
        "DateTime.now",
        "DateTime.now!",
        ":os.timestamp",
        ":erlang.timestamp",
        ":erlang.universaltime",
        ":erlang.localtime"
      ],
      clock: "MyApp.TimeSource.utc_now/0",
      marker_aliases: [],
      test_scope: nil
    ],
    explanations: [
      check: """
      Wall-clock time comes from the injectable clock (`MyApp.TimeSource.utc_now/0`),
      so tests and demo runs control it. A direct `DateTime.utc_now/0`,
      `Date.utc_today/0`, `System.os_time/0` (and the other wall-clock reads) bypasses it.

      `System.monotonic_time/0,1` (durations) is fine. A justified read (an audit
      timestamp that must be real time) carries `# clock-ok: <reason>` on the line or
      in the comment block above; a project's older spelling (say `# system-clock: <reason>`) is
      accepted when listed in `marker_aliases:` (empty by default). The TimeSource implementations are excluded by scope in the config.

      A read the caller can replace is injected already and not reported: a default
      argument (`now \\\\ DateTime.utc_now()`), the fallback of a parameter or of one of its
      options (`now || …`, `opts[:now] || …`, `Keyword.get(opts, :now) || …`), and the
      default of `Keyword` or `Map` `get`, `get_lazy`, `pop` or `pop_lazy` on a parameter.

      With `test_scope:` (a regex; default none) a file under `test/` is checked only when
      its source matches it: a project that checks just the tests that freeze the clock.
      A string is compiled to a regex; any other value gives one issue on line 1.
      """,
      params: [
        calls: "Wall-clock calls to flag, as \"Mod.fun\".",
        clock: "The function the message points to.",
        marker_aliases: "Legacy marker names read like `clock-ok` (default none).",
        test_scope:
          "Regex (or a string that compiles to one): a file under test/ is checked only when its source matches (default none)."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    case test_scope(params) do
      {:ok, scope} ->
        if out_of_test_scope?(source_file, scope), do: [], else: check(source_file, params)

      :error ->
        [bad_scope_issue(IssueMeta.for(source_file, params))]
    end
  end

  @impl true
  def run_on_all_source_files(exec, source_files, params) do
    problem = if test_scope(params) == :error, do: "bad test_scope"

    Common.once_per_run(
      exec,
      source_files,
      params,
      __MODULE__,
      problem,
      &super(exec, source_files, &1)
    )
  end

  # `test_scope:` as a regex or nil.
  defp test_scope(params) do
    case Params.get(params, :test_scope, __MODULE__) do
      nil -> {:ok, nil}
      value -> Common.to_regex(value)
    end
  end

  defp bad_scope_issue(issue_meta) do
    Common.issue(
      issue_meta,
      __MODULE__,
      Common.bad_regex_message(__MODULE__, :test_scope, :one),
      1
    )
  end

  # A test file outside `test_scope` is not checked; without `test_scope` every file in scope is.
  defp out_of_test_scope?(_source_file, nil), do: false

  defp out_of_test_scope?(source_file, %Regex{} = scope) do
    test_file?(source_file.filename) and
      not Regex.match?(scope, Credo.SourceFile.source(source_file))
  end

  defp test_file?(path),
    do: String.starts_with?(path, "test/") or String.contains?(path, "/test/")

  defp check(source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    calls = Params.get(params, :calls, __MODULE__)
    clock = Params.get(params, :clock, __MODULE__)
    marker_aliases = Params.get(params, :marker_aliases, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)

    {_ast, issues} =
      Macro.prewalk(without_injectable(ast, aliases), [], fn node, acc ->
        with {:remote, mod, fun, _arity, line} <- Calls.named_call(node, aliases),
             true <- Calls.call_matches?(mod, fun, calls),
             false <- Common.marked?(lines, line, ["clock"], aliases: marker_aliases) do
          message =
            "#{mod}.#{fun} reads the wall clock: use #{clock}, or add `# clock-ok: <reason>`."

          {node, [Common.issue(issue_meta, __MODULE__, message, line, "#{mod}.#{fun}") | acc]}
        else
          _ -> {node, acc}
        end
      end)

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  # `ast` without the reads the caller can replace (the moduledoc's "injected already").
  defp without_injectable(ast, aliases) do
    Macro.prewalk(ast, fn
      {:\\, meta, [pattern, _default]} ->
        {:\\, meta, [pattern, nil]}

      {kind, meta, [head, body]} when kind in [:def, :defp] ->
        {kind, meta, [head, without_fallbacks(Calls.unpipe(body), variables(head), aliases)]}

      node ->
        node
    end)
  end

  defp without_fallbacks(body, params, aliases) do
    Macro.prewalk(body, fn
      {:||, meta, [left, right]} ->
        {:||, meta, [left, if(!supplied?(left, params, aliases), do: right)]}

      node ->
        without_get_default(node, params, aliases)
    end)
  end

  # `Keyword.get(param, key, default)` and its `get_lazy`, `pop`, `pop_lazy` and `Map` twins.
  defp without_get_default({dot, meta, [source, key, _default]} = node, params, aliases) do
    case Calls.named_call(node, aliases) do
      {:remote, mod, fun, _arity, _line}
      when mod in ["Keyword", "Map"] and fun in [:get, :get_lazy, :pop, :pop_lazy] ->
        if parameter?(source, params), do: {dot, meta, [source, key, nil]}, else: node

      _ ->
        node
    end
  end

  defp without_get_default(node, _params, _aliases), do: node

  # `param`, `param[:key]`, `Keyword.get(param, key)` or `Map.get(param, key)`.
  defp supplied?({{:., _, [Access, :get]}, _, [source, _key]}, params, _aliases),
    do: parameter?(source, params)

  defp supplied?({_, _, [source, _key]} = node, params, aliases) do
    match?(
      {:remote, mod, :get, _, _} when mod in ["Keyword", "Map"],
      Calls.named_call(node, aliases)
    ) and parameter?(source, params)
  end

  defp supplied?(node, params, _aliases), do: parameter?(node, params)

  defp parameter?({name, _, context}, params) when is_atom(context),
    do: MapSet.member?(params, name)

  defp parameter?(_node, _params), do: false

  # The variables the arguments of a function head bind; the function's name is none.
  defp variables({:when, _, [call, _guard]}), do: variables(call)

  defp variables({_name, _, args}) do
    {_ast, names} =
      Macro.prewalk(args, MapSet.new(), fn
        {name, _, context} = node, acc when is_atom(name) and is_atom(context) ->
          {node, MapSet.put(acc, name)}

        node, acc ->
          {node, acc}
      end)

    names
  end
end
