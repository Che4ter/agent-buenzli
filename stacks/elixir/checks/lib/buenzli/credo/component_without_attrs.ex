defmodule Buenzli.Credo.ComponentWithoutAttrs do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [follow_plain_calls: true],
    explanations: [
      check: """
      A function component (`def name(assigns)` whose body renders `~H`) must declare
      its assigns with `attr` and `slot`, so callers are checked at compile time and
      change tracking works on named inputs. A static fragment that reads no assign is exempt, and so is a
      component whose every read key (`@key`, `assigns.key`) is set by the function itself with
      `assign(assigns, ...)` from a value that does not read `assigns` (nothing a caller could
      pass; `assign_new/3` keeps a passed value and does not count). A helper that only needs a few values is a
      plain function with arguments, not a component. `render/1` of a LiveView is exempt.

      A private clause (`defp name(assigns)`) that the module only calls as a plain function,
      `name(assigns)` or `name(%{...})` (piped too), takes its assigns from its callers. With
      `follow_plain_calls: true` (the default) it is not reported when every such caller declares
      `attr`/`slot`, is `render/1`, or is itself such a clause: the inputs are declared where
      they enter. One use as `<.name>`, a capture `&name/1`, another argument, a caller without
      attrs, or a module with external templates (`embed_templates`, a `:view` module, or a
      LiveView or LiveComponent without `render/1`, whose colocated `.html.heex` this check
      cannot see) keeps it reported; there the attrs belong on the private clause too. The keys
      of a `name(%{...})` map are not checked against the caller's `attr`s: the caller's
      declarations count, not what the map passes on.
      """,
      params: [
        follow_plain_calls:
          "Skip a private clause that is only called as `name(assigns)`/`name(%{...})` from callers whose inputs are declared (attrs, render/1)."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Heex
  alias Credo.Check.Params
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)

    source_file
    |> Credo.SourceFile.ast()
    |> undeclared(Params.get(params, :follow_plain_calls, __MODULE__))
    |> Enum.map(fn {name, line} ->
      format_issue(issue_meta,
        message:
          "Function component `#{name}/1` has no `attr`/`slot` declaration: declare its assigns, or make it a plain function with arguments.",
        trigger: Atom.to_string(name),
        line_no: line
      )
    end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  # The function components of every module in `ast` that lack `attr`/`slot`, as `{name, line}`:
  # the one list of this check and of the `components_without_attrs` count of `Buenzli.Ratchets`.
  @doc false
  def undeclared(ast, follow_plain_calls?) do
    follow = {follow_plain_calls?, Aliases.aliases(ast)}

    {_ast, found} =
      Macro.prewalk(ast, [], fn
        {:defmodule, _, [_name, [do: body]]} = node, acc ->
          {node, undeclared_in(body, follow) ++ acc}

        node, acc ->
          {node, acc}
      end)

    found
  end

  defp undeclared_in(body, {follow?, aliases}) do
    statements = statements(body)
    {candidates, declared} = scan(statements, false, MapSet.new(), [], MapSet.new())

    covered =
      if follow?, do: plain_helpers(statements, candidates, declared, aliases), else: MapSet.new()

    for {name, kind, line} <- candidates,
        not (kind == :defp and MapSet.member?(covered, name)),
        do: {name, line}
  end

  defp statements({:__block__, _, statements}), do: statements
  defp statements(statement), do: [statement]

  # Returns `{candidates, declared}`: the components that lack `attr`/`slot` (first clause:
  # name, kind, line) and the names of the components that declare them.
  defp scan([], _declared?, _seen, candidates, declared),
    do: {Enum.reverse(candidates), declared}

  defp scan([{call, _, _} | rest], _declared?, seen, candidates, declared)
       when call in [:attr, :slot],
       do: scan(rest, true, seen, candidates, declared)

  defp scan([{kind, meta, [head | _]} = def_ast | rest], declared?, seen, candidates, declared)
       when kind in [:def, :defp] do
    case component_name(head) do
      nil ->
        # `attr`/`slot` belong to the next function only: a plain function ends them,
        # unless it is an early clause (a guard clause) of the component that follows.
        scan(rest, declared? and clause_of_component?(head, rest), seen, candidates, declared)

      name ->
        candidates =
          if not declared? and not MapSet.member?(seen, name) and reported?(name, def_ast),
            do: [{name, kind, meta[:line]} | candidates],
            else: candidates

        declared = if declared?, do: MapSet.put(declared, name), else: declared

        # Declarations apply to the whole function, i.e. all of its clauses.
        scan(rest, false, MapSet.put(seen, name), candidates, declared)
    end
  end

  defp scan([_ | rest], declared?, seen, candidates, declared),
    do: scan(rest, declared?, seen, candidates, declared)

  defp reported?(name, def_ast),
    do: name != :render and reads_assigns?(def_ast) and not self_assigned?(def_ast)

  # The private candidates whose every use in the module is a plain call (`name(assigns)`,
  # `name(%{...})`) from a covered function: one that declares attrs, `render/1`, or a
  # covered private candidate (least fixpoint, so clauses that only call each other stay
  # uncovered). A module with external templates may use any of them as `<.name>`: none.
  defp plain_helpers(statements, candidates, declared, aliases) do
    private = for {name, :defp, _line} <- candidates, into: MapSet.new(), do: name

    if MapSet.size(private) == 0 or Common.external_templates?(statements, aliases) do
      MapSet.new()
    else
      uses = uses(statements, private)
      fixpoint(private, uses, declared, MapSet.new())
    end
  end

  defp fixpoint(private, uses, declared, covered) do
    next =
      Enum.reduce(private, covered, fn name, acc ->
        if covered_by_callers?(name, Map.get(uses, name, []), declared, acc),
          do: MapSet.put(acc, name),
          else: acc
      end)

    if MapSet.equal?(next, covered), do: covered, else: fixpoint(private, uses, declared, next)
  end

  defp covered_by_callers?(name, uses, declared, covered) do
    uses = Enum.reject(uses, &match?({{^name, 1}, :plain}, &1))

    uses != [] and
      Enum.all?(uses, fn
        {{:render, 1}, :plain} ->
          true

        {{caller, 1}, :plain} ->
          MapSet.member?(declared, caller) or MapSet.member?(covered, caller)

        _use ->
          false
      end)
  end

  # Every use of a name in `names` per caller (`{name, arity}` of the enclosing function, `nil`
  # outside one): `:plain` for a call with `assigns` or a map literal, `:other` for anything
  # else (another argument, a capture, a `<.name>` tag in a template). Nested modules are
  # their own scope.
  defp uses(statements, names) do
    Enum.reduce(statements, %{}, fn
      {:defmodule, _, _}, acc ->
        acc

      {kind, _, [head, body]}, acc when kind in [:def, :defp] ->
        record(acc, caller(head), refs(body, names))

      {kind, _, [_head]}, acc when kind in [:def, :defp] ->
        acc

      other, acc ->
        record(acc, nil, refs(other, names))
    end)
  end

  defp record(acc, caller, refs) do
    Enum.reduce(refs, acc, fn {name, how}, acc ->
      Map.update(acc, name, [{caller, how}], &[{caller, how} | &1])
    end)
  end

  defp caller({:when, _, [head | _]}), do: caller(head)
  defp caller({name, _, args}) when is_atom(name) and is_list(args), do: {name, length(args)}
  defp caller({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: {name, 0}
  defp caller(_head), do: nil

  defp refs(ast, names) do
    {_, refs} =
      ast
      |> Calls.unpipe()
      |> Macro.prewalk([], fn
        {:sigil_H, _, [{:<<>>, _, [text]}, _]} = node, acc when is_binary(text) ->
          {node, heex_refs(text, names) ++ acc}

        {:&, _, [{:/, _, [{name, _, ctx}, _arity]}]}, acc when is_atom(name) and is_atom(ctx) ->
          {nil, add_ref(acc, names, name, :other)}

        {{:., _, [{:__MODULE__, _, _}, name]}, _, _} = node, acc when is_atom(name) ->
          {node, add_ref(acc, names, name, :other)}

        {name, _, [arg]} = node, acc when is_atom(name) ->
          {node, add_ref(acc, names, name, plain_arg(arg))}

        {name, _, args} = node, acc when is_atom(name) and is_list(args) ->
          {node, add_ref(acc, names, name, :other)}

        node, acc ->
          {node, acc}
      end)

    refs
  end

  defp add_ref(acc, names, name, how),
    do: if(MapSet.member?(names, name), do: [{name, how} | acc], else: acc)

  defp plain_arg({:assigns, _, ctx}) when is_atom(ctx), do: :plain
  defp plain_arg({:%{}, _, _}), do: :plain
  defp plain_arg(_arg), do: :other

  # Uses inside a `~H` template: a `<.name` tag anywhere outside comments, and the calls in
  # its code. Code that does not parse counts as a use of every name it mentions.
  defp heex_refs(text, names) do
    text = Heex.blank_heex_comments(text)

    by_text = Map.new(names, &{Atom.to_string(&1), &1})

    tags =
      for [name] <- Regex.scan(~r/<\.([a-z_][A-Za-z0-9_]*[?!]?)/, text, capture: :all_but_first),
          Map.has_key?(by_text, name),
          do: {Map.fetch!(by_text, name), :other}

    calls =
      text
      |> Heex.heex_expressions(spreads: true)
      |> Enum.flat_map(fn {_offset, kind, code} -> expression_refs(kind, code, names) end)

    tags ++ calls
  end

  defp expression_refs(kind, code, names) do
    case Heex.expression_ast(kind, code) do
      nil -> for name <- names, String.contains?(code, Atom.to_string(name)), do: {name, :other}
      ast -> refs(ast, names)
    end
  end

  defp clause_of_component?(head, rest) do
    name = head |> unwrap_when() |> elem(0)

    Enum.any?(rest, fn
      {kind, _, [next | _]} when kind in [:def, :defp] -> component_name(next) == name
      _ -> false
    end)
  end

  defp unwrap_when({:when, _, [head | _]}), do: head
  defp unwrap_when(head), do: head

  defp component_name({:when, _, [head | _]}), do: component_name(head)

  defp component_name({name, _, [{:assigns, _, ctx}]}) when is_atom(name) and is_atom(ctx),
    do: name

  defp component_name({name, _, [{:=, _, [_, {:assigns, _, _}]}]}) when is_atom(name), do: name
  defp component_name({name, _, [{:=, _, [{:assigns, _, _}, _]}]}) when is_atom(name), do: name
  defp component_name(_), do: nil

  # A component that renders `~H` and reads at least one assign. A static fragment
  # (no `@name`, no `assigns` in the template's code) has nothing to declare.
  defp reads_assigns?(ast), do: template_reads(ast) != MapSet.new()

  # Every key the function reads is set by an `assign(assigns, ...)` of a value that does not
  # read `assigns` itself, so a caller has nothing to pass. The head is the bare `assigns`
  # variable (a pattern such as `%{part: p} = assigns` takes its input from the caller), and the
  # function does not use `assigns` anywhere but as the target of `assign/2,3` and of `assigns =`;
  # a bare `assigns` in the template (a spread, a helper call) reads everything.
  defp self_assigned?({_kind, _, [head, _body]} = def_ast) do
    ast = Calls.unpipe(def_ast)
    reads = template_reads(ast)

    bare_head?(head) and reads != :all and MapSet.size(reads) > 0 and
      not other_assigns_use?(ast) and MapSet.subset?(reads, assigned_keys(ast))
  end

  defp self_assigned?(_def_ast), do: false

  defp bare_head?({:when, _, [head | _]}), do: bare_head?(head)
  defp bare_head?({_name, _, [{:assigns, _, ctx}]}) when is_atom(ctx), do: true
  defp bare_head?(_head), do: false

  # `assigns` used for anything but the target of `assign/2,3` or of `assigns = ...`.
  defp other_assigns_use?({_kind, _, [_head, body]}) do
    {_, found} =
      Macro.prewalk(body, false, fn
        {:assign, m, [{:assigns, _, ctx} | rest]}, acc when is_atom(ctx) ->
          {{:assign, m, [nil | rest]}, acc}

        {:=, m, [{:assigns, _, ctx}, rhs]}, acc when is_atom(ctx) ->
          {{:=, m, [nil, rhs]}, acc}

        {:assigns, _, ctx} = node, _acc when is_atom(ctx) ->
          {node, true}

        node, acc ->
          {node, acc}
      end)

    found
  end

  # The assigns the `~H` templates of `ast` read: `:all` when their code uses `assigns`
  # itself, else the set of `@key` names. Only code counts (`Heex.heex_expressions/2`, bare
  # spreads included), read from its AST: an `@` in text, in a quoted attribute value or in
  # a string literal (`a@example.org`) is no read.
  defp template_reads(ast) do
    {_, reads} =
      Macro.prewalk(ast, MapSet.new(), fn
        {:sigil_H, _, [{:<<>>, _, [text]}, _]} = node, acc when is_binary(text) ->
          {node, merge(acc, heex_reads(text))}

        node, acc ->
          {node, acc}
      end)

    reads
  end

  defp heex_reads(text) do
    text
    |> Heex.blank_heex_comments()
    |> Heex.heex_expressions(spreads: true)
    |> Enum.reduce(MapSet.new(), fn {_offset, kind, code}, acc ->
      merge(acc, expression_reads(kind, code))
    end)
  end

  # Code that does not parse (an EEx middle such as `<% {:ok, v} -> %>`) is read by name,
  # still only inside the expression.
  defp expression_reads(kind, code) do
    case Heex.expression_ast(kind, code) do
      nil -> code_reads(code)
      ast -> ast_reads(ast)
    end
  end

  defp ast_reads(ast) do
    {_, reads} =
      Macro.prewalk(ast, MapSet.new(), fn
        {:@, _, [{key, _, ctx}]} = node, acc when is_atom(key) and is_atom(ctx) ->
          {node, merge(acc, [key])}

        {:assigns, _, ctx} = node, _acc when is_atom(ctx) ->
          {node, :all}

        node, acc ->
          {node, acc}
      end)

    reads
  end

  defp code_reads(code) do
    if Regex.match?(~r/\bassigns\b/, code) do
      :all
    else
      ~r/@([a-z_][A-Za-z0-9_]*)/
      |> Regex.scan(code, capture: :all_but_first)
      |> Enum.map(fn [key] -> String.to_atom(key) end)
    end
  end

  defp merge(:all, _reads), do: :all
  defp merge(_acc, :all), do: :all
  defp merge(acc, keys), do: Enum.into(keys, acc)

  defp assigned_keys(ast) do
    {_, keys} =
      Macro.prewalk(ast, MapSet.new(), fn
        {:assign, _, [{:assigns, _, ctx} | rest]} = node, acc when is_atom(ctx) ->
          {node, Enum.into(literal_assigns(rest), acc)}

        node, acc ->
          {node, acc}
      end)

    keys
  end

  defp literal_assigns([key, value]) when is_atom(key), do: independent([{key, value}])
  defp literal_assigns([kw]) when is_list(kw), do: independent(kw)
  defp literal_assigns([{:%{}, _, kw}]), do: independent(kw)
  defp literal_assigns(_rest), do: []

  defp independent(pairs) do
    for {key, _value} <- pairs, is_atom(key), do: key
  end
end
