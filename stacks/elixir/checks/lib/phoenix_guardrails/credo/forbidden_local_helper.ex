defmodule PhoenixGuardrails.Credo.ForbiddenLocalHelper do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      names: [
        blank_to_nil:
          {"MyApp.EctoHelpers",
           "cast/4 empty_values or EctoHelpers.blank_to_nil/2 in the changeset"},
        time_text:
          {nil, "the shared HH:MM formatter (MyAppWeb.TimeFormat)",
           body: ["Calendar.strftime"], except_paths: ["lib/my_app/core/"]},
        schedule_reload: {"MyAppWeb.PubSubTopic", "MyAppWeb.PubSubTopic.schedule_reload/1"},
        trim_blank: {nil, "update_change/3 in the changeset"}
      ]
    ],
    explanations: [
      check: """
      A helper that exists once must not be copied into views. `names:` maps a function
      name to `{owning_module_or_nil, hint}` or `{owner, hint, opts}`; a `def`/`defp` of
      that name in any other module is flagged. `opts`: `body:` (call patterns, the
      clause must make one of them: a different function that only shares the name,
      e.g. a `time_text/4` that picks a label, is not a copy) and `except_paths:` (path
      prefixes where the copy is required, e.g. a pure domain core, which may not call
      the web formatter). Normalising input (trim, blank to nil) belongs in the
      changeset (`cast/4` `empty_values:`, `update_change/3`), never in a view.
      Marker: `# local-helper-ok: <reason>`.
      """,
      params: [names: "Function name => {owner module (string) or nil, hint[, opts]}."]
    ]

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Aliases
  alias PhoenixGuardrails.Credo.Common.Calls
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)

    names =
      for {name, spec} <- Params.get(params, :names, __MODULE__),
          {owner, hint, opts} = normalize(spec),
          not excluded?(source_file.filename, opts),
          do: {name, {owner, hint, opts}}

    c = %{names: names, lines: lines, issue_meta: issue_meta, aliases: Aliases.aliases(ast)}

    {_ast, {_stack, issues}} = Macro.traverse(ast, {[], []}, &pre(&1, &2, c), &post/2)

    # one issue per copied function, not per clause
    issues
    |> Enum.reverse()
    |> Enum.uniq_by(& &1.message)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp normalize({owner, hint}), do: {owner, hint, []}
  defp normalize({owner, hint, opts}) when is_list(opts), do: {owner, hint, opts}

  defp excluded?(filename, opts) do
    file = filename |> to_string() |> Path.relative_to_cwd()
    Enum.any?(Keyword.get(opts, :except_paths, []), &String.starts_with?(file, &1))
  end

  defp pre({:defmodule, _, [{:__aliases__, _, parts}, _]} = node, {stack, issues}, _c) do
    outer = List.first(stack)
    own = Enum.join(parts, ".")
    name = if outer, do: outer <> "." <> own, else: own
    {node, {[name | stack], issues}}
  end

  defp pre({kind, meta, [head | rest]} = node, {stack, issues}, c)
       when kind in [:def, :defp] do
    fname = fun_name(head)

    with true <- is_atom(fname),
         {owner, hint, opts} <- Keyword.get(c.names, fname),
         false <- owner != nil and List.first(stack) == owner,
         true <- body_matches?(rest, Keyword.get(opts, :body), c.aliases),
         false <- Common.marked?(c.lines, meta[:line], ["local-helper"]) do
      issue =
        Common.issue(
          c.issue_meta,
          __MODULE__,
          "local copy of #{fname}: use #{hint}.",
          meta[:line],
          to_string(fname)
        )

      {node, {stack, [issue | issues]}}
    else
      _ -> {node, {stack, issues}}
    end
  end

  defp pre(node, acc, _c), do: {node, acc}

  defp body_matches?(_body, nil, _aliases), do: true

  defp body_matches?(body, patterns, aliases) do
    {_ast, found} =
      Macro.prewalk(body, false, fn node, acc ->
        case Calls.call_of(node, aliases) do
          {:remote, mod, fun, _arity, _line} ->
            {node, acc or Calls.call_matches?(mod, fun, patterns)}

          _ ->
            {node, acc}
        end
      end)

    found
  end

  defp post({:defmodule, _, _} = node, {[_ | stack], issues}), do: {node, {stack, issues}}
  defp post(node, acc), do: {node, acc}

  defp fun_name({:when, _, [head | _]}), do: fun_name(head)
  defp fun_name({name, _, _}) when is_atom(name), do: name
  defp fun_name(_), do: nil
end
