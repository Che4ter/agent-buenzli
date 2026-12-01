defmodule PhoenixGuardrails.Credo.HandleInfoCatchAllViaHelper do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [helper: {MyApp.Messages, :ignore}, exempt_on_mount: true],
    explanations: [
      check: """
      A catch-all `handle_info/2` clause drops a message nobody handles (OTP-17): its body is
      `MyApp.Messages.ignore(message, state)` (the `helper:` param), which logs at debug and returns
      `{:noreply, state}`. A bare `{:noreply, socket}` hides stray messages without a trace.

      A clause is a catch-all when its first argument is a plain variable (`_`, `_msg`, `msg`)
      and it has no guard. It is not reported when

        * it calls the helper,
        * it hands the message on: the message variable is an argument of a local call
          (`dispatch_info(message, state)`) and that local function delegates in turn: it has
          no catch-all clause at that argument (it dispatches on specific shapes), or every
          catch-all clause of it calls the helper or hands on again. A local function whose
          catch-all clause only returns (`defp noop(_m, s), do: {:noreply, s}`) is a drop
          behind a name and is reported at the `handle_info` clause. A local function not
          defined in the module (imported) is trusted. A remote call (`Map.put(state, :m,
          message)`, `Process.send_after(self(), message, 0)`), `send`, `inspect` and
          `Logger.*` store or log the message and do not count, or
        * `exempt_on_mount: true` and its value is `{:cont, _}`: an `attach_hook(:handle_info)`
          hook passes unknown messages on, which is the required behaviour there.

      There is no marker kind: a site either calls the helper or is not a drop.

      Params: `helper` (`{module, function}` of the catch-all body), `exempt_on_mount`.
      """,
      params: [
        helper: "The `{module, function}` a catch-all clause must call.",
        exempt_on_mount: "A catch-all whose value is `{:cont, _}` is a hook pass-through."
      ]
    ]

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Aliases
  alias PhoenixGuardrails.Credo.Common.Calls

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    {mod, fun} = Params.get(params, :helper, __MODULE__)
    exempt_on_mount = Params.get(params, :exempt_on_mount, __MODULE__)
    issue_meta = IssueMeta.for(source_file, params)
    ast = SourceFile.ast(source_file)
    aliases = Aliases.aliases(ast)
    helper = Enum.join(Module.split(mod), ".") <> "." <> Atom.to_string(fun)

    ctx = %{
      helper: helper,
      aliases: aliases,
      exempt_on_mount: exempt_on_mount,
      funs: Calls.functions(ast)
    }

    {_ast, issues} =
      Macro.prewalk(ast, [], fn
        {kind, meta, [head, body]} = node, acc
        when kind in [:def, :defp] ->
          if (msg = catch_all_msg(head)) && not allowed?(msg, body, ctx, MapSet.new()) do
            issue =
              Common.issue(
                issue_meta,
                __MODULE__,
                "OTP-17: a catch-all handle_info drops messages silently; " <>
                  "end it with #{inspect(mod)}.#{fun}(message, state)",
                meta[:line],
                "handle_info"
              )

            {node, [issue | acc]}
          else
            {node, acc}
          end

        node, acc ->
          {node, acc}
      end)

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  # The message argument of a catch-all `handle_info/2` head, or nil. A guard that only checks
  # types (`when is_tuple(msg)`) keeps the clause a catch-all for its type.
  defp catch_all_msg({:when, _, [head, guard]}) do
    if type_guard_only?(guard), do: catch_all_msg(head)
  end

  defp catch_all_msg({:handle_info, _, [{name, _, ctx} = msg, _state]})
       when is_atom(name) and is_atom(ctx),
       do: msg

  defp catch_all_msg(_), do: nil

  # A clause body is fine when it calls the helper, hands the message to a local function that
  # delegates, or (an `on_mount` hook) ends in `{:cont, _}`.
  defp allowed?({name, _, _}, body, ctx, seen) do
    forms = body |> body_forms() |> Calls.unpipe()

    calls_helper?(forms, ctx) or hands_on?(forms, name, ctx, seen) or
      (ctx.exempt_on_mount and cont?(forms))
  end

  defp body_forms(body) do
    case Keyword.get(body, :do) do
      {:__block__, _, exprs} -> exprs
      nil -> []
      expr -> [expr]
    end
  end

  defp calls_helper?(forms, ctx) do
    {_, found} =
      Macro.prewalk(forms, false, fn node, acc ->
        case Calls.call_of(node, ctx.aliases) do
          {:remote, mod, fun, _, _} when is_binary(mod) ->
            {node, acc or mod <> "." <> Atom.to_string(fun) == ctx.helper}

          _ ->
            {node, acc}
        end
      end)

    found
  end

  # The message variable is an argument of a local call and that function delegates. A remote
  # call (`Map.put`, `Process.send_after`) is data handling, not a dispatch, and the configured
  # helper is handled by `calls_helper?/2`.
  defp hands_on?(forms, name, ctx, seen) do
    if match?("_" <> _, Atom.to_string(name)) do
      false
    else
      {_, found} =
        Macro.prewalk(forms, false, fn
          {fun, _, args} = node, acc when is_atom(fun) and is_list(args) ->
            {node, acc or handed_to?(fun, args, name, ctx, seen)}

          node, acc ->
            {node, acc}
        end)

      found
    end
  end

  defp handed_to?(fun, args, name, ctx, seen) do
    pos = Enum.find_index(args, &var?(&1, name))
    pos != nil and local_call?(fun, args) and delegates?({fun, length(args)}, pos, ctx, seen)
  end

  # The callee's clauses at the message position: no catch-all there (it dispatches on specific
  # shapes), or every catch-all clause is itself allowed. A catch-all is a bare variable with no
  # guard or only type guards (`when is_tuple(m)`). A callee called with fewer arguments than a
  # definition has (default arguments) is read at that definition. A name that is not defined in
  # the module at all is trusted (an import); a name defined only at arities the call cannot
  # reach is not. A cycle does not delegate.
  defp delegates?({name, arity}, pos, ctx, seen) do
    case callee_keys(ctx.funs, name, arity) do
      :undefined ->
        true

      [] ->
        false

      keys ->
        Enum.all?(keys, fn key ->
          not MapSet.member?(seen, key) and
            Enum.all?(Map.fetch!(ctx.funs, key), fn clause ->
              case clause.args |> Enum.at(pos) |> strip_default() do
                {_, _, c} = var when is_atom(c) ->
                  not type_guard_only?(clause.guard) or
                    allowed?(var, clause.body, ctx, MapSet.put(seen, key))

                _ ->
                  true
              end
            end)
        end)
    end
  end

  # The definitions a call `name/arity` can reach: the same arity, or a larger one whose
  # trailing parameters have defaults.
  defp callee_keys(funs, name, arity) do
    named = for {{^name, a} = key, [first | _]} <- funs, do: {key, a, first}

    if named == [] do
      :undefined
    else
      for {key, a, first} <- named,
          a == arity or (a > arity and defaults(first.args) >= a - arity),
          do: key
    end
  end

  defp defaults(args), do: Enum.count(args, &match?({:\\, _, _}, &1))

  defp strip_default({:\\, _, [arg, _default]}), do: arg
  defp strip_default(arg), do: arg

  @type_guards ~w(is_atom is_binary is_bitstring is_boolean is_float is_function is_integer
                  is_list is_map is_number is_pid is_port is_reference is_tuple is_struct)a

  # No guard, or one made only of type checks joined by `and`/`or`/`not`.
  defp type_guard_only?(nil), do: true

  defp type_guard_only?({op, _, [a, b]}) when op in [:and, :or, :&&, :||],
    do: type_guard_only?(a) and type_guard_only?(b)

  defp type_guard_only?({op, _, [a]}) when op in [:not, :!], do: type_guard_only?(a)

  defp type_guard_only?({name, _, [_ | _]}) when name in @type_guards, do: true
  defp type_guard_only?(_), do: false

  # Kernel functions and macros (`put_elem`, `hd`, `raise`, `case`, `if`, `send` ...) are data or
  # control forms, never a dispatcher; so are the special forms and operators.
  @kernel_names for {name, _arity} <- Kernel.__info__(:functions) ++ Kernel.__info__(:macros),
                    into: MapSet.new(),
                    do: name

  defp local_call?(fun, args) do
    not MapSet.member?(@kernel_names, fun) and not Macro.special_form?(fun, length(args)) and
      not Macro.operator?(fun, length(args))
  end

  defp var?(node, name), do: match?({^name, _, ctx} when is_atom(ctx), node)

  defp cont?(forms) do
    match?({:cont, _}, List.last(forms))
  end
end
