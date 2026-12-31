defmodule Buenzli.Credo.SizeGuard do
  use Credo.Check,
    base_priority: :normal,
    category: :warning,
    param_defaults: [
      placeholders: :error,
      allowlist: nil,
      allowlist_file: "config/size_allowlist.exs",
      web_path: "lib/my_app_web/",
      context_path: "lib/my_app/",
      web_module: "MyAppWeb",
      web_modules: :screens,
      excluded: [],
      max_template: 150,
      max_live_view: 800,
      max_context: 1000,
      max_function: 50,
      max_file: 800
    ],
    explanations: [
      check: """
      Size outliers: a `~H` template above 150 lines is split into function components;
      a LiveView above 800 lines or a context module above 1000 lines is split into
      component modules or sub-contexts (`web_modules: :all` holds every module under
      `web_path` to the LiveView limit, not only the screens); a plain function above 50 lines needs a reason.
      Any file in scope above 800 lines (`max_file:`, a low-priority advisory issue named
      `:file`; `max_file: false` turns it off) is reported too, whatever it holds: a module that
      already breaks a module limit is reported once, for that limit.

      Today's outliers are listed in the allowlist file (`allowlist_file:`) as
      `{path, function_name | :module, reason}`; `{path, {:module, cap}, reason}` holds a
      module of at most `cap` lines (a ceiling that leaves room to edit it). An entry that
      is no longer an outlier, or whose file is gone, is itself an issue, so the list can only
      shrink.

      How to shrink an outlier: Elixir has no function visible only inside a package, and `@doc false` /
      `@moduledoc false` hide a function or module from the docs but "do not make a function
      private" (Elixir, "Writing documentation"). So split only where a sub-module has its own
      coherent API, and give such sub-modules `@moduledoc false`; do not move `defp` helpers
      into public `def`s just to get under the limit (they can then be called around the
      checks the parent does first). A cohesive large context is better held by an allowlist
      entry with a reason than opened up. The check counts module lines, not event clauses: a
      LiveView's pattern-matched `handle_event/3` clauses are the idiomatic form (Phoenix
      LiveView, "Bindings"), so never trade them for a runtime dispatcher
      (`cond event in Mod.events() -> ...`). Split a LiveView through function components, or
      through LiveComponents where a part needs its own state and events.
      """,
      params: [
        allowlist:
          "Entries `{path, name | :module | {:module, cap}, why}`; default: read from `allowlist_file`.",
        allowlist_file: "Path of the allowlist file, relative to the project root.",
        excluded:
          "Path prefixes the check skips entirely (data catalogs, generated code). A path " <>
            "matches when it starts with a prefix or contains `/<prefix>`.",
        max_file:
          "Line cap for every file in scope, advisory (low priority); false disables it. " <>
            "An allowlist entry `{path, :file, why}` holds an existing outlier.",
        web_path: "Path prefix of the web layer (LiveView module limit).",
        context_path: "Path prefix of the domain layer (context module limit).",
        web_module:
          "The web module whose `use <web_module>, :live_view` (or `:html`) marks a screen.",
        web_modules:
          "`:screens` (default): only a screen gets the web module limit; `:all`: every " <>
            "module under `web_path` (plain `use Phoenix.Component` modules too)."
      ]
    ]

  alias Buenzli.Credo.Baseline
  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.Check.Params
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []),
    do:
      Common.when_configured(
        source_file,
        params,
        __MODULE__,
        [:web_path, :context_path, :web_module],
        &configured_run/2
      )

  @impl true
  def run_on_all_source_files(exec, source_files, params),
    do:
      Common.once_per_run(
        exec,
        source_files,
        params,
        __MODULE__,
        Common.unconfigured(params, __MODULE__, [:web_path, :context_path, :web_module]),
        &run_all(exec, source_files, &1, fn files, params -> super(exec, files, params) end)
      )

  # An entry of a file that is gone meets no source file, so the first one carries its issue.
  defp run_all(exec, source_files, params, run) do
    gone = gone_paths(params, MapSet.new(source_files, & &1.filename))

    Common.notice_once(
      exec,
      source_files,
      Keyword.put(params, :gone, gone),
      __MODULE__,
      gone != [],
      params,
      run
    )
  end

  defp gone_paths(params, analysed) do
    for entry <- allowlist(params),
        path = elem(entry, 0),
        path not in analysed and not File.exists?(path),
        uniq: true,
        do: path
  end

  defp gone_issues(issue_meta, params) do
    for path <- Keyword.get(params, :gone, []) do
      Common.issue(
        issue_meta,
        __MODULE__,
        "#{Params.get(params, :allowlist_file, __MODULE__)} has an entry for #{path}, " <>
          "which no longer exists: remove the entry.",
        1,
        path
      )
    end
  end

  defp configured_run(%Credo.SourceFile{} = source_file, params) do
    issues =
      if excluded?(source_file.filename, Params.get(params, :excluded, __MODULE__)),
        do: [],
        else: check(source_file, params)

    issues ++ gone_issues(IssueMeta.for(source_file, params), params)
  end

  defp excluded?(path, excluded) do
    expanded = Path.expand(path)

    Enum.any?(excluded, fn prefix ->
      prefix = String.trim_trailing(prefix, "/")

      segment_prefix?(path, prefix) or segment_prefix?(expanded, prefix) or
        String.contains?(expanded <> "/", "/" <> prefix <> "/")
    end)
  end

  # A prefix names whole path segments: `data` covers `data/a.ex`, not `database.ex`.
  defp segment_prefix?(path, prefix),
    do: path == prefix or String.starts_with?(path, prefix <> "/")

  defp check(source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    path = source_file.filename
    limits = limits(params)

    allowed =
      params
      |> allowlist()
      |> Enum.filter(&(elem(&1, 0) == path))
      |> Enum.map(&elem(&1, 1))

    outliers = outliers(source_file, path, limits, params)
    outliers = outliers ++ file_outlier(source_file, outliers, limits)

    # One entry covers one outlier: a second function or clause of the same
    # name that grows past the limit needs its own entry.
    {flagged, unused} =
      Enum.reduce(outliers, {[], allowed}, fn outlier, {flagged, remaining} ->
        case entry_for(outlier, remaining) do
          {:held, entry} ->
            {flagged, List.delete(remaining, entry)}

          {:over_cap, {:module, cap} = entry} ->
            message = "#{outlier.message} (allowlisted up to #{cap} lines)"

            {[outlier_issue(issue_meta, %{outlier | message: message}) | flagged],
             List.delete(remaining, entry)}

          nil ->
            {[outlier_issue(issue_meta, outlier) | flagged], remaining}
        end
      end)

    allowlist_file = Params.get(params, :allowlist_file, __MODULE__)

    stale =
      for name <- unused do
        format_issue(issue_meta,
          message:
            "`#{inspect(name)}` is in #{allowlist_file} but is no longer a size outlier: remove the entry.",
          trigger: inspect(name),
          line_no: 1
        )
      end

    Common.finish(flagged, __MODULE__, source_file, issue_meta) ++ stale
  end

  # An entry holds an outlier of its name; `{:module, cap}` holds a module of at most `cap`
  # lines (a ceiling that leaves room to edit it). A module above its cap is reported, and
  # its cap entry is used up: it still names an outlier, so it is not stale.
  defp entry_for(outlier, remaining) do
    cap_entry =
      outlier.name == :module &&
        Enum.find(remaining, &match?({:module, cap} when is_integer(cap), &1))

    cond do
      outlier.name in remaining -> {:held, outlier.name}
      cap_entry && outlier.lines <= elem(cap_entry, 1) -> {:held, cap_entry}
      cap_entry -> {:over_cap, cap_entry}
      true -> nil
    end
  end

  defp outlier_issue(issue_meta, outlier) do
    format_issue(issue_meta,
      message: outlier.message,
      trigger: to_string(outlier.name),
      line_no: outlier.line,
      priority: outlier.priority
    )
  end

  defp limits(params) do
    for key <- [:max_template, :max_live_view, :max_context, :max_function, :max_file],
        into: %{} do
      {key, Params.get(params, key, __MODULE__)}
    end
  end

  defp allowlist(params) do
    case Params.get(params, :allowlist, __MODULE__) do
      nil ->
        params |> Params.get(:allowlist_file, __MODULE__) |> read_allowlist()

      entries ->
        entries
    end
  end

  # Read once per file version, not once per analysed source file. No file: no entries.
  defp read_allowlist(file) do
    case Baseline.file_stamp(file) do
      nil -> []
      stamp -> cached_allowlist(file, stamp)
    end
  end

  defp cached_allowlist(file, stamp) do
    key = {__MODULE__, file, stamp}

    case :persistent_term.get(key, nil) do
      nil ->
        {entries, _binding} = Code.eval_file(file)
        :persistent_term.put(key, entries)
        entries

      entries ->
        entries
    end
  end

  # The whole-file cap: advisory, and silent when a module limit already reported the file.
  defp file_outlier(source_file, outliers, %{max_file: max}) when is_integer(max) do
    count = length(Credo.SourceFile.lines(source_file))

    if count > max and not Enum.any?(outliers, &(&1.name == :module)) do
      [
        %{
          name: :file,
          line: 1,
          priority: Credo.Priority.to_integer(:low),
          message:
            "file has #{count} lines (limit #{max}): split it, or allowlist it with a reason."
        }
      ]
    else
      []
    end
  end

  defp file_outlier(_source_file, _outliers, _limits), do: []

  defp outliers(source_file, path, limits, params) do
    ast = Credo.Code.ast(source_file)
    web_path = Params.get(params, :web_path, __MODULE__)
    web_module = Params.get(params, :web_module, __MODULE__)

    live_view? =
      String.starts_with?(path, web_path) and
        (Params.get(params, :web_modules, __MODULE__) == :all or live_view?(ast, web_module))

    context? =
      String.starts_with?(path, Params.get(params, :context_path, __MODULE__))

    {_, acc} =
      Macro.prewalk(ast, [], fn
        {:defmodule, meta, [_name, [do: body]]} = node, acc ->
          acc =
            acc
            |> module_outlier(meta, live_view?, context?, limits)
            |> then(&(function_outliers(body, limits) ++ &1))

          {node, acc}

        node, acc ->
          {node, acc}
      end)

    Enum.reverse(acc)
  end

  # A LiveView, a LiveComponent or a component module (`use <web_module>, :html`)
  # that renders a screen: all three are held to the same module limit.
  @web_kinds [:live_view, :live_component, :html]

  defp live_view?(ast, web_module) do
    aliases = Aliases.aliases(ast)

    {_, found} =
      Macro.prewalk(ast, false, fn
        {:use, _, [{:__aliases__, meta, parts}, kind]} = node, acc when kind in @web_kinds ->
          {node, acc or Aliases.full_name(parts, aliases, meta[:line]) == web_module}

        {:use, _, [mod | _]} = node, acc ->
          phoenix? =
            Calls.module_name(mod, aliases) in ["Phoenix.LiveView", "Phoenix.LiveComponent"]

          {node, acc or phoenix?}

        node, acc ->
          {node, acc}
      end)

    found
  end

  defp module_outlier(acc, meta, live_view?, context?, limits) do
    lines = span(meta)

    cond do
      live_view? and lines > limits.max_live_view ->
        [
          module_size_outlier(
            meta,
            lines,
            "web module has #{lines} lines (limit #{limits.max_live_view}): split it into component modules."
          )
          | acc
        ]

      context? and lines > limits.max_context ->
        [
          module_size_outlier(
            meta,
            lines,
            "context module has #{lines} lines (limit #{limits.max_context}): split it into sub-contexts."
          )
          | acc
        ]

      true ->
        acc
    end
  end

  defp function_outliers(body, limits) do
    body
    |> statements()
    |> Enum.flat_map(fn
      {kind, meta, [_head | _]} = def_ast when kind in [:def, :defp] ->
        function_outlier(def_ast, meta, limits)

      _ ->
        []
    end)
  end

  defp function_outlier({_kind, meta, [head | _]} = def_ast, _meta, limits) do
    name = function_name(head)
    template = max_template_lines(def_ast)

    cond do
      template > limits.max_template ->
        [
          outlier(
            name,
            meta,
            "template of `#{name}` has #{template} lines (limit #{limits.max_template}): split it into function components.",
            :higher
          )
        ]

      template == 0 and span(meta) > limits.max_function ->
        [
          outlier(
            name,
            meta,
            "function `#{name}` has #{span(meta)} lines (limit #{limits.max_function}): split it or allowlist it with a reason."
          )
        ]

      true ->
        []
    end
  end

  defp statements({:__block__, _, list}), do: list
  defp statements(nil), do: []
  defp statements(single), do: [single]

  defp function_name({:when, _, [head | _]}), do: function_name(head)
  defp function_name({name, _, _}) when is_atom(name), do: name
  defp function_name(_), do: :unknown

  defp max_template_lines(ast) do
    {_, max} =
      Macro.prewalk(ast, 0, fn
        {:sigil_H, _, [{:<<>>, _, [text]}, _]} = node, acc when is_binary(text) ->
          {node, max(acc, length(String.split(String.trim_trailing(text), "\n")))}

        node, acc ->
          {node, acc}
      end)

    max
  end

  defp span(meta) do
    case get_in(meta, [:end, :line]) do
      nil -> 1
      last -> last - meta[:line] + 1
    end
  end

  # Templates are the hard limit (error-level priority), the other outliers warn.
  defp outlier(name, meta, message, priority \\ :normal),
    do: %{name: name, line: meta[:line], lines: nil, message: message, priority: priority}

  defp module_size_outlier(meta, lines, message),
    do: %{name: :module, line: meta[:line], lines: lines, message: message, priority: :normal}
end
