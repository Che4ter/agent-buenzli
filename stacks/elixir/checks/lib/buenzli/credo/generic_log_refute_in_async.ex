defmodule Buenzli.Credo.GenericLogRefuteInAsync do
  use Credo.Check,
    base_priority: :normal,
    category: :warning,
    explanations: [
      check: """
      In an `async: true` module, `capture_log/2` can also capture lines of tests that run at the
      same time, so a `refute` on the captured text names something unique to the test (TEST-27):
      an interpolated value, a module name, a test-specific marker, never a generic literal.

      Reports `refute log =~ "literal"` and `refute String.contains?(log, "literal")` with a
      literal without interpolation that is no module name, where `log` is a `capture_log` call
      or a variable the same body binds to one, or to the second element of `with_log`. A module
      is async when its `use` passes `async: true`. Log text from a helper is not read.

      Scope it to the test files with Credo's `files:`.
      Marker: `# log-refute-ok: <reason>` above the refute or at the end of its line. A marker
      trailing the line before does not count.
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  # `WriteInReadOnlyMode`, `Sample.Worker`
  @module_name ~r/^(([A-Z][a-z0-9]+){2,}|([A-Z]\w*\.)+[A-Z]\w*)$/

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    ast = source_file |> Credo.SourceFile.ast() |> Calls.unpipe()

    for line <- sites(ast, Aliases.aliases(ast)),
        not Common.marked?(lines, line, ["log-refute"], previous_line: false) do
      Common.issue(
        issue_meta,
        __MODULE__,
        "TEST-27: in an async module the captured log holds other tests' lines; refute " <>
          "something unique to this test (an interpolated value, a module name).",
        line,
        "refute"
      )
    end
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp sites(ast, aliases) do
    for module <- async_modules(ast),
        body <- bodies(module),
        names = log_names(body, aliases),
        {line, subject, literal} <- refutes(body, aliases),
        log?(subject, names, aliases),
        generic?(literal),
        do: line
  end

  defp async_modules(ast) do
    {_ast, modules} =
      Macro.prewalk(ast, [], fn
        {:defmodule, _, [_name, [do: body]]} = node, acc ->
          if async?(body), do: {node, [body | acc]}, else: {node, acc}

        node, acc ->
          {node, acc}
      end)

    modules
  end

  defp async?({:__block__, _, statements}) do
    Enum.any?(statements, fn
      {:use, _, [_case, opts]} when is_list(opts) -> Keyword.get(opts, :async) == true
      _ -> false
    end)
  end

  # A module of one statement holds no `use` beside a test.
  defp async?(_body), do: false

  # The sections (`do`, `rescue`, `catch`, `after`) of the `test`, `def` and `defp`
  # definitions, a nested module's left out: it is async by its own `use` only.
  defp bodies(ast) do
    {_ast, bodies} =
      ast
      |> Calls.own_body()
      |> Macro.prewalk([], fn
        {kind, _, [_ | _] = args} = node, acc when kind in [:test, :def, :defp] ->
          {node, [List.last(args) | acc]}

        node, acc ->
          {node, acc}
      end)

    bodies
  end

  # The names a body binds to captured log text: `log = capture_log(...)` and
  # `{result, log} = with_log(...)`.
  defp log_names(body, aliases) do
    {_ast, names} =
      Macro.prewalk(body, MapSet.new(), fn
        {:=, _, [{name, _, context}, value]} = node, acc when is_atom(context) ->
          if capture?(value, :capture_log, aliases),
            do: {node, MapSet.put(acc, name)},
            else: {node, acc}

        {:=, _, [{_result, {name, _, context}}, value]} = node, acc when is_atom(context) ->
          if capture?(value, :with_log, aliases),
            do: {node, MapSet.put(acc, name)},
            else: {node, acc}

        node, acc ->
          {node, acc}
      end)

    names
  end

  # `{line, subject, part}` of each `refute subject =~ part` and
  # `refute String.contains?(subject, part)`.
  defp refutes(body, aliases) do
    {_ast, found} =
      Macro.prewalk(body, [], fn
        {:refute, meta, [{:=~, _, [subject, part]} | _]} = node, acc ->
          {node, [{meta[:line], subject, part} | acc]}

        {:refute, meta, [{_, _, [subject, part]} = call | _]} = node, acc ->
          if Calls.target(call, aliases) == {"String", :contains?},
            do: {node, [{meta[:line], subject, part} | acc]},
            else: {node, acc}

        node, acc ->
          {node, acc}
      end)

    found
  end

  defp log?({name, _, context}, names, _aliases) when is_atom(context),
    do: MapSet.member?(names, name)

  defp log?(node, _names, aliases), do: capture?(node, :capture_log, aliases)

  # `name` imported from ExUnit.CaptureLog, or called on it.
  defp capture?(node, name, aliases) do
    case Calls.call_of(node, aliases) do
      {:local, ^name, _, _} -> true
      {:remote, "ExUnit.CaptureLog", ^name, _, _} -> true
      _ -> false
    end
  end

  # A literal without interpolation (a string or a `~s` sigil) that is no module name.
  defp generic?(text) when is_binary(text), do: not String.match?(text, @module_name)

  defp generic?({sigil, _, [{:<<>>, _, [text]}, _modifiers]}) when sigil in [:sigil_s, :sigil_S],
    do: generic?(text)

  defp generic?(_node), do: false
end
