defmodule Buenzli.Credo.NoContextCallInComponent do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      placeholders: :error,
      allow: [
        "MyApp.Accounts.User.role_label"
      ],
      pure_names: ["*_label", "*_param", "*_title", "*_variant", "max_*", "*_options"],
      context_prefix: "MyApp.",
      forbidden: ["MyApp.TimeSource.utc_now", "DateTime.utc_now"]
    ],
    explanations: [
      check: """
      A components module renders; it composes no read model. A call into the domain
      layer (`context_prefix:`) from a helper function of a file in scope (configure it
      to `lib/my_app_web/components/`) is flagged unless it is a pure formatter in
      `allow:` or named like one (`pure_names:`), or only computes from its arguments (the
      callee is followed as in NoWorkInRender). Build the read model in a context (a
      struct) and pass it as an attr. Function components and `render/1` are
      NoWorkInRender's (same allow lists), so a site is reported once. A function that takes
      the `socket` and gives it back (`update/2`, a hook) is no render path and is skipped.
      See "Credo on changed files only" in the package README.
      Marker: `# render-ok: <reason>`.
      """,
      params: [
        allow: "Pure formatter calls that are fine in a component.",
        pure_names: "Function-name globs of formatters and constants (any domain module).",
        context_prefix: "Module prefix of the domain layer.",
        forbidden: "Other calls never allowed."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Reads
  alias Buenzli.Credo.Common.Render
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []),
    do:
      Common.when_configured(
        source_file,
        params,
        __MODULE__,
        [:context_prefix],
        &configured_run/2
      )

  @impl true
  def run_on_all_source_files(exec, source_files, params),
    do:
      Reads.run_indexed(
        exec,
        source_files,
        params,
        __MODULE__,
        &super(exec, source_files, &1)
      )

  defp configured_run(%Credo.SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)

    opts =
      params
      |> Params.get(__MODULE__)
      |> Map.new()
      |> Map.take([:allow, :pure_names, :context_prefix, :forbidden])
      |> Map.put(:index, Reads.index(params))

    opts = Map.put(opts, :events, false)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)

    funs = Calls.functions(ast)
    ctx = %{funs: funs, aliases: aliases, context_prefix: opts.context_prefix, seen: []}

    issues =
      for {_key, clauses} <- funs,
          clause <- clauses,
          not Calls.renders?(clause),
          not socket_helper?(clause, ctx),
          {trigger, line} <- Render.render_work(clause.body, aliases, opts),
          not Common.marked?(lines, line, ["render"]) do
        Common.issue(
          issue_meta,
          __MODULE__,
          "#{trigger} in a components module: components render only; build the read model in a context and pass it as an attr.",
          line,
          trigger
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  # A function that takes the socket and gives it back (`update/2`, a hook, a helper that puts a
  # callback into it) runs for an event, never while a template renders.
  defp socket_helper?(%{args: args, body: body}, ctx),
    do: Enum.any?(args, &socket_arg?/1) and body_returns?(body, ctx)

  defp socket_arg?({:=, _, [left, right]}), do: socket_arg?(left) or socket_arg?(right)
  defp socket_arg?({:socket, _, ctx}), do: is_atom(ctx)
  defp socket_arg?(_arg), do: false

  # `ast` ends in the socket, a tuple with it, or a call that takes it first and can give it back
  # (`assign(socket, …)`, `call_returns?/3`); of a branch, one clause is enough.
  defp returns_socket?({:socket, _, name_ctx}, _ctx) when is_atom(name_ctx), do: true

  defp returns_socket?({:__block__, _, [_ | _] = body}, ctx),
    do: body |> List.last() |> returns_socket?(ctx)

  defp returns_socket?({_tag, value}, ctx), do: returns_socket?(value, ctx)
  defp returns_socket?({:{}, _, values}, ctx), do: Enum.any?(values, &returns_socket?(&1, ctx))
  defp returns_socket?({:=, _, [_left, right]}, ctx), do: returns_socket?(right, ctx)
  defp returns_socket?({:%{}, _, [{:|, _, [map, _]}]}, ctx), do: returns_socket?(map, ctx)

  defp returns_socket?({kind, _, args}, ctx) when kind in [:case, :cond, :if, :unless, :with] do
    case List.last(args) do
      parts when is_list(parts) ->
        parts |> Keyword.values() |> Enum.any?(&branch_returns?(&1, ctx))

      _ ->
        false
    end
  end

  defp returns_socket?({:then, _, [value, fun]}, ctx),
    do: returns_socket?(value, ctx) and then_returns?(fun, ctx)

  defp returns_socket?({_call, _, [first | _]} = node, ctx),
    do: node |> Calls.call_of(ctx.aliases) |> call_returns?(first, ctx)

  defp returns_socket?(_ast, _ctx), do: false

  # The function of `then/2`, whose argument is the socket.
  defp then_returns?({:fn, _, clauses}, ctx), do: branch_returns?(clauses, ctx)

  defp then_returns?({:&, _, [body]}, ctx) do
    body
    |> Macro.prewalk(fn
      {:&, meta, [1]} -> {:socket, meta, nil}
      node -> node
    end)
    |> returns_socket?(ctx)
  end

  defp then_returns?(_fun, _ctx), do: false

  # Functions of Kernel that give their first argument back, and of LiveView that take the socket
  # and do not.
  @passes_on [:tap, :put_in, :update_in]
  @takes_only ~w(consume_uploaded_entries consume_uploaded_entry get_connect_info
                 get_connect_params transport_pid uploaded_entries)a

  # Whether a call with `first` as its first argument can give the socket back. A function of the
  # file is read; of another, a predicate, a domain call and the standard library give a value of
  # their own. An operator is no call (`Calls.call_of/2`).
  defp call_returns?({:local, name, arity, _line}, first, ctx) do
    case Calls.reachable(ctx.funs, name, arity) do
      [] ->
        (name in @passes_on or not Reads.kernel?(name, arity)) and
          passes_on?(name, first, ctx)

      keys ->
        seen = Enum.reject(keys, &(&1 in ctx.seen))
        ctx = %{ctx | seen: keys ++ ctx.seen}

        for(key <- seen, clause <- ctx.funs[key], do: clause.body)
        |> Enum.any?(&body_returns?(&1, ctx))
    end
  end

  defp call_returns?({:remote, mod, name, _arity, _line}, first, ctx) do
    not String.starts_with?(mod <> ".", ctx.context_prefix) and not Reads.library?(mod) and
      passes_on?(name, first, ctx)
  end

  defp call_returns?(nil, _first, _ctx), do: false

  defp passes_on?(name, first, ctx) do
    name not in @takes_only and not String.ends_with?(Atom.to_string(name), "?") and
      returns_socket?(first, ctx)
  end

  defp body_returns?([{:do, body} | _], ctx), do: body |> Calls.unpipe() |> returns_socket?(ctx)
  defp body_returns?(_body, _ctx), do: false

  defp branch_returns?([{:->, _, _} | _] = clauses, ctx),
    do: Enum.any?(clauses, fn {:->, _, [_head, body]} -> returns_socket?(body, ctx) end)

  defp branch_returns?(body, ctx), do: returns_socket?(body, ctx)
end
