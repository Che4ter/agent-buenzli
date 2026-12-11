defmodule Buenzli.Credo.Common do
  @moduledoc false
  # Shared AST helpers for the guardrail checks (`Buenzli.Credo.*`). Pure
  # functions over quoted code; no project modules are loaded.

  alias Buenzli.Credo.Baseline
  alias Credo.Check.Params

  @doc "Builds one issue for `check`."
  def issue(issue_meta, check, message, line, trigger \\ nil) do
    opts = [message: message, line_no: line]
    opts = if trigger, do: Keyword.put(opts, :trigger, trigger), else: opts
    Credo.Check.format_issue(issue_meta, opts, check)
  end

  @doc "Sorts the issues by line and applies the per-file baseline."
  def finish(issues, check, source_file, issue_meta) do
    issues
    |> Enum.uniq_by(&{&1.line_no, &1.message})
    |> Enum.sort_by(& &1.line_no)
    |> Baseline.apply(check, source_file, &issue(issue_meta, check, &1, 1))
  end

  # Word-bounded, so an app named `MyAppointments` or `my_application` is not a placeholder.
  @placeholder ~r/\bMyApp(Web)?\b|\bmy_app(_web)?\b/

  @doc "True when `value` (a string, atom, tuple, list or map) names the `MyApp`/`my_app` placeholder."
  def placeholder?(value), do: Regex.match?(@placeholder, inspect(value))

  @doc """
  The message for the first param of `keys` that is still at its `MyApp` placeholder (the
  default, or the example config's value the consumer forgot to replace), else `nil`. The
  check would match nothing in a real app (or, for a `forbidden:` list, nothing of the
  app's own reads) and report a clean run. `placeholders: :allow` (a per-check param,
  declared in each affected check's `param_defaults`) skips it, for an app genuinely named
  `MyApp`.
  """
  def unconfigured(params, check, keys) do
    if Params.get(params, :placeholders, check) == :allow do
      nil
    else
      Enum.find_value(keys, &placeholder_message(params, check, &1))
    end
  end

  defp placeholder_message(params, check, key) do
    value = Params.get(params, key, check)

    if placeholder?(value) do
      "#{inspect(check)}: param #{inspect(key)} is still the placeholder #{inspect(value)}; " <>
        "this check reports nothing until you set it to your app's value in " <>
        "config/.credo.exs (see config.credo.exs.example)."
    end
  end

  @doc """
  Runs `fun.(source_file, params)` when the app-specific `keys` are configured. Otherwise
  returns one issue on line 1 of the file, so the run fails with a readable message
  instead of a crash per file (a raise inside a check prints "Error while running ..."
  for every file in scope).
  """
  def when_configured(source_file, params, check, keys, fun) do
    case unconfigured(params, check, keys) do
      nil ->
        fun.(source_file, params)

      message ->
        [issue(Credo.IssueMeta.for(source_file, params), check, message, 1)]
    end
  end

  @doc """
  True when the module(s) in `ast` (a file's AST, a module body or its statement list) may render
  templates this one-file check cannot see: `embed_templates`, `use Phoenix.View`, `use X, :view`,
  or a LiveView or LiveComponent (`use X, :live_view` or `:live_component`, `use Phoenix.LiveView`
  or `Phoenix.LiveComponent`) without a `render/1` definition in the same module, which renders
  its colocated `.html.heex`.
  """
  def external_templates?(ast) do
    colocated_template?(statements(ast)) or
      elem(Macro.prewalk(ast, false, &external_template_node/2), 1)
  end

  defp external_template_node(node, true), do: {node, true}
  defp external_template_node({:embed_templates, _, _} = node, _), do: {node, true}

  defp external_template_node({:use, _, [{:__aliases__, _, [:Phoenix, :View]} | _]} = node, _),
    do: {node, true}

  defp external_template_node({:use, _, [_module, :view]} = node, _), do: {node, true}

  defp external_template_node({:defmodule, _, [_name, [do: body]]} = node, _),
    do: {node, colocated_template?(statements(body))}

  defp external_template_node(node, acc), do: {node, acc}

  defp statements({:__block__, _, statements}), do: statements
  defp statements(statements) when is_list(statements), do: statements
  defp statements(statement), do: [statement]

  defp colocated_template?(statements),
    do: Enum.any?(statements, &live_use?/1) and not Enum.any?(statements, &render_def?/1)

  defp live_use?({:use, _, [_module, kind | _]}) when kind in [:live_view, :live_component],
    do: true

  defp live_use?({:use, _, [{:__aliases__, _, [:Phoenix, kind]} | _]})
       when kind in [:LiveView, :LiveComponent],
       do: true

  defp live_use?(_), do: false

  defp render_def?({:def, _, [{:when, _, [{:render, _, [_]} | _]} | _]}), do: true
  defp render_def?({:def, _, [{:render, _, [_]} | _]}), do: true
  defp render_def?(_), do: false

  # The marker reader and the HEEx text reader live in `Common.Markers` and `Common.Heex`;
  # these names stay here because the marker contract (CLAUDE.md) and the README name them.
  alias Buenzli.Credo.Common.Heex
  alias Buenzli.Credo.Common.Markers

  defdelegate marker_aliases, to: Markers
  defdelegate marked?(lines, line, markers, opts \\ []), to: Markers
  defdelegate marked_between?(lines, from, to, markers), to: Markers
  defdelegate heex_texts(source_file), to: Heex
  defdelegate heex_texts(filename, source), to: Heex
end
