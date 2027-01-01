defmodule Buenzli.Credo.NoRawErrorInFlash do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A flash is shown to a person, and a `gettext` binding is text that reaches a page (a
      flash, an assign, a template). A database exception or error term can carry the offending
      row (a constraint `detail`, changeset values), so neither may be built from `inspect(...)`
      of anything or from `Exception.message/1`: map the reason to a short localised message per
      known reason (WRITE-05: one place turns a reason into a message).

      Reports `inspect(...)` and `Exception.message(...)` in the message argument (the last one)
      of a flash call (`flash_calls:`) and in an argument of a gettext call (`gettext_calls:`).
      A call is `:name` (a bare call) or `{Module, :name}` (a remote call; an alias that ends in
      the module's last segment matches, so `LiveView.put_flash/3` counts).

      A variable proven to be an atom by its clause passes (`when is_atom(reason)`,
      `reason in [:enoent, :eacces]`, `reason = :timeout`, a `case reason do :enoent ->` clause):
      an atom carries no row data. So does a reason bound as `{:error, reason}` by a clause that
      matches only calls of a module in `safe_reason_calls:` (as in NoRawErrorInLogger).
      A deliberate one (a developer-only page) carries `# raw-error-ok: <reason>` on the line or
      in the comment block above it (the call's first line or the flagged line).

      Scans Elixir code only: a `~H` sigil or `.heex` template is not scanned. Scope the check
      with Credo's `files:` (the web layer). Advisory until measured, not in the example config.
      """,
      params: [
        describe:
          "What the message tells the author to use instead (default: the project's error-kind helper); name your own describer, such as `MyApp.ErrorText.describe_error/1`.",
        flash_calls:
          "Flash calls: `:name` or `{Module, :name}`; the last argument is the message.",
        gettext_calls: "Gettext calls: `:name` or `{Module, :name}`; every argument is checked.",
        safe_reason_calls:
          "Modules whose `{:error, reason}` carries no row data (full names, aliases expanded; " <>
            "an entry covers the modules under it) or `{Module, :fun}` for one function. " <>
            "A module entry covers every function of the module, so a context module that " <>
            "can return a changeset or a database error is rarely a valid entry."
      ]
    ],
    param_defaults: [
      flash_calls: [{Phoenix.LiveView, :put_flash}, {Phoenix.Controller, :put_flash}, :put_flash],
      gettext_calls: [:gettext, :dgettext, :ngettext, :dngettext, :pgettext],
      safe_reason_calls: ["File"],
      describe: "the project's error-kind helper"
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Bindings
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.ErrorReason
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    flash = Params.get(params, :flash_calls, __MODULE__)
    gettext = Params.get(params, :gettext_calls, __MODULE__)

    {ast, _bindings} =
      source_file |> Credo.SourceFile.ast() |> Calls.unpipe() |> Bindings.resolve()

    describe = Params.get(params, :describe, __MODULE__)
    modules = params |> Params.get(:safe_reason_calls, __MODULE__) |> ErrorReason.safe_modules!()
    safe = {modules, Aliases.aliases(ast)}

    ast
    |> ErrorReason.reduce([], &walk(&1, &2, &3, flash, gettext, safe))
    |> Enum.reverse()
    # a gettext inside a flash call is one site; the outer (flash) report comes first
    |> Enum.uniq_by(fn {trigger, line, _call_line, _kind} -> {trigger, line} end)
    |> Enum.reject(fn {_trigger, line, call_line, _kind} ->
      Common.marked?(lines, line, ["raw-error"]) or
        Common.marked?(lines, call_line, ["raw-error"])
    end)
    |> Enum.map(fn {trigger, line, _call_line, kind} ->
      Common.issue(issue_meta, __MODULE__, message(trigger, kind, describe), line, trigger)
    end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp message(trigger, :flash, describe),
    do:
      "#{trigger} in a flash message: use #{describe} or show a short message per known reason, " <>
        "or add `# raw-error-ok: <reason>`."

  defp message(trigger, :gettext, describe),
    do:
      "#{trigger} in a gettext binding: use #{describe} or show a short message per known reason, " <>
        "or add `# raw-error-ok: <reason>`."

  defp walk({_, meta, args} = node, binders, acc, flash, gettext, safe) when is_list(args) do
    cond do
      call?(node, flash, elem(safe, 1)) ->
        scan([List.last(args)], :flash, meta[:line], {binders, safe}, acc)

      call?(node, gettext, elem(safe, 1)) ->
        scan(args, :gettext, meta[:line], {binders, safe}, acc)

      true ->
        acc
    end
  end

  defp walk(_node, _binders, acc, _flash, _gettext, _safe), do: acc

  defp scan(args, kind, call_line, ctx, acc) do
    {_args, found} = Macro.prewalk(args, [], &raw(&1, &2, ctx))

    Enum.reduce(Enum.reverse(found), acc, fn {trigger, line}, a ->
      [{trigger, line, call_line, kind} | a]
    end)
  end

  defp call?({name, _, args}, specs, _aliases) when is_atom(name) and is_list(args),
    do: name in specs

  # An Erlang module (`:my_flash.put(...)`) is written as the atom the param holds.
  defp call?({{:., _, [module, name]}, _, args}, specs, _aliases)
       when is_atom(module) and is_list(args),
       do: {module, name} in specs

  defp call?({{:., _, [{:__aliases__, _, parts} = module, name]}, _, args}, specs, aliases)
       when is_atom(name) and is_list(args) do
    # a module without a knowable name (`unquote(web).Gettext`) is read as written
    last = last_segment(Calls.module_name(module, aliases)) || to_string(List.last(parts))
    Enum.any?(specs, &remote_match?(&1, last, name))
  end

  defp call?(_node, _specs, _aliases), do: false

  defp last_segment(nil), do: nil
  defp last_segment(module), do: module |> String.split(".") |> List.last()

  defp remote_match?({module, name}, last, name) when is_atom(module),
    do: remote_match?({inspect(module), name}, last, name)

  defp remote_match?({module, name}, last, name) when is_binary(module),
    do: last == last_segment(module)

  # a gettext macro called on a backend (`MyAppWeb.Gettext.gettext/2`)
  defp remote_match?(name, last, name) when is_atom(name), do: last == "Gettext"

  defp remote_match?(_spec, _last, _name), do: false

  defp raw({_, meta, args} = ast, acc, {_binders, {_modules, aliases}} = ctx)
       when elem(ast, 0) != :inspect do
    with {"Exception", :message} <- Calls.target(ast, aliases),
         false <- atom_arg?(args, ctx) do
      {ast, [{"Exception.message", meta[:line]} | acc]}
    else
      _ -> {ast, acc}
    end
  end

  defp raw({:inspect, meta, [_ | _] = args} = ast, acc, ctx),
    do: if(atom_arg?(args, ctx), do: {ast, acc}, else: {ast, [{"inspect", meta[:line]} | acc]})

  defp raw(ast, acc, _ctx), do: {ast, acc}

  # The first argument is a variable the clause proves an atom or a safe call's reason.
  defp atom_arg?([{name, _, vctx} = var | _], {binders, {modules, aliases}})
       when is_atom(name) and is_atom(vctx),
       do:
         ErrorReason.atom_bound?(binders, var) or
           ErrorReason.safe_bound?(binders, var, modules, aliases)

  defp atom_arg?(_args, _ctx), do: false
end
