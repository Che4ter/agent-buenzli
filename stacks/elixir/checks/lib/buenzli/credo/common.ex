defmodule Buenzli.Credo.Common do
  @moduledoc false
  # Shared AST helpers for the guardrail checks (`Buenzli.Credo.*`). Pure
  # functions over quoted code; no project modules are loaded.

  alias Buenzli.Credo.Baseline
  alias Buenzli.Credo.Common.Calls
  alias Credo.Check.ConfigComment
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

  @doc "The `else` clauses of a `with`, from its last argument (the option list); `[]` without one."
  def else_clauses(opts) when is_list(opts) do
    case Keyword.fetch(opts, :else) do
      {:ok, clauses} when is_list(clauses) -> clauses
      _ -> []
    end
  end

  def else_clauses(_), do: []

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

  # Credo's config comment grammar (Credo 1.7.19 `Credo.Check.ConfigCommentFinder`), applied to the
  # comments of `Code.string_to_quoted_with_comments/1`: a trailing comment counts, a string or
  # heredoc line does not. Re-read that module on a Credo bump.
  defp config_comment_format, do: ~r/#\s*credo\:([\w\-\:]+)\s*(.*)/i

  @doc """
  The first of `source_files` whose Credo config comments keep an issue of `check` on line 1 (the
  line of a config notice), or `nil`. Read as Credo reads them: `credo:disable-for-this-file`
  without a check list, or with a list naming `check`, drops the issue; one naming only other
  checks does not. Credo hands checks only files that parse, so no file here is unparsable.
  """
  def first_reportable(source_files, check),
    do: Enum.find(source_files, &(not drops_notice?(&1, check)))

  defp drops_notice?(source_file, check) do
    source = Credo.SourceFile.source(source_file)
    issue = %Credo.Issue{check: check, line_no: 1}

    source =~ config_comment_format() and
      Enum.any?(config_comments(source), &ConfigComment.ignores_issue?(&1, issue))
  end

  defp config_comments(source) do
    case Code.string_to_quoted_with_comments(source) do
      {:ok, _ast, comments} -> Enum.flat_map(comments, &config_comment/1)
      {:error, _} -> []
    end
  end

  defp config_comment(%{text: text, line: line}) do
    case Regex.run(config_comment_format(), text) do
      [_, instruction, params] -> [ConfigComment.new(instruction, params, line)]
      nil -> []
    end
  end

  @doc """
  A configuration notice is one issue per run, not one per file. Runs `check` on the first
  reportable file only, so its per-file `run/2` returns the notice once; a run whose `files:`
  filter passes no file reports nothing. For a check whose config notice is the whole
  result (the file is not scanned until the config is fixed).
  """
  def report_once(exec, source_files, params, check) do
    source_files
    |> first_reportable(check)
    |> List.wrap()
    |> Enum.each(&check.run_on_source_file(exec, &1, params))

    :ok
  end

  @doc """
  Calls `fun.(params)` when `problem` is `nil` (no config notice); else reports the notice once
  (`report_once/4`). `problem` is a message or `nil`, as `unconfigured/3` returns.
  """
  def once_per_run(exec, source_files, params, check, problem, fun) do
    if problem, do: report_once(exec, source_files, params, check), else: fun.(params)
  end

  @doc """
  For a check whose config notice joins its normal findings (the rest of the file is still
  scanned). Without `notice?` it calls `fun.(source_files, params)`. With it the first reportable
  file runs with `params` (and so carries the notice), and `fun.(rest, rest_params)` runs on the
  other files, `rest_params` being the params with that notice off.
  """
  def notice_once(exec, source_files, params, check, notice?, rest_params, fun) do
    with true <- notice?,
         first when not is_nil(first) <- first_reportable(source_files, check) do
      check.run_on_source_file(exec, first, params)
      fun.(List.delete(source_files, first), rest_params)
    else
      _ -> fun.(source_files, if(notice?, do: rest_params, else: params))
    end
  end

  @doc """
  `value` of a regex param as a regex: a `~r` value, or a string that compiles to one; else
  `:error`.
  """
  def to_regex(%Regex{} = regex), do: {:ok, regex}

  def to_regex(source) when is_binary(source),
    do: with({:error, _} <- Regex.compile(source), do: :error)

  def to_regex(_value), do: :error

  @doc "The regexes of the list param `key` (see `to_regex/1`), or `:error`."
  def regex_list(params, check, key) do
    case Params.get(params, key, check) do
      values when is_list(values) ->
        results = Enum.map(values, &to_regex/1)

        if :error in results,
          do: :error,
          else: {:ok, Enum.map(results, fn {:ok, regex} -> regex end)}

      _other ->
        :error
    end
  end

  @doc "The config notice for a regex param that `to_regex/1` or `regex_list/3` cannot read."
  def bad_regex_message(check, key, kind) do
    what =
      case kind do
        :one -> "a regex (~r/.../) or a string that compiles to one"
        :list -> "a list of regexes (~r/.../) or strings that compile to them"
      end

    "#{inspect(check)}: param #{inspect(key)} must be #{what}; fix it in config/.credo.exs " <>
      "(see config.credo.exs.example)."
  end

  @doc "`bad_regex_message/3` for the first list param of `keys` that is no list of regexes, else `nil`."
  def regex_list_problem(params, check, keys) do
    Enum.find_value(keys, fn key ->
      if regex_list(params, check, key) == :error, do: bad_regex_message(check, key, :list)
    end)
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
  its colocated `.html.heex`. `aliases` is the alias table of the file that holds `ast`.
  """
  def external_templates?(ast, aliases) do
    colocated_template?(statements(ast), aliases) or
      elem(Macro.prewalk(ast, false, &external_template_node(&1, &2, aliases)), 1)
  end

  defp external_template_node(node, true, _aliases), do: {node, true}
  defp external_template_node({:embed_templates, _, _} = node, _, _), do: {node, true}
  defp external_template_node({:use, _, [_module, :view]} = node, _, _), do: {node, true}

  defp external_template_node({:use, _, [mod | _]} = node, _, aliases),
    do: {node, Calls.module_name(mod, aliases) == "Phoenix.View"}

  defp external_template_node({:defmodule, _, [_name, [do: body]]} = node, _, aliases),
    do: {node, colocated_template?(statements(body), aliases)}

  defp external_template_node(node, acc, _aliases), do: {node, acc}

  defp statements({:__block__, _, statements}), do: statements
  defp statements(statements) when is_list(statements), do: statements
  defp statements(statement), do: [statement]

  defp colocated_template?(statements, aliases),
    do:
      Enum.any?(statements, &live_use?(&1, aliases)) and
        not Enum.any?(statements, &render_def?/1)

  defp live_use?({:use, _, [_module, kind | _]}, _aliases)
       when kind in [:live_view, :live_component],
       do: true

  defp live_use?({:use, _, [mod | _]}, aliases),
    do: Calls.module_name(mod, aliases) in ["Phoenix.LiveView", "Phoenix.LiveComponent"]

  defp live_use?(_node, _aliases), do: false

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
