defmodule Buenzli.Credo.ComponentWithoutAttrs do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A function component (`def name(assigns)` whose body renders `~H`) must declare
      its assigns with `attr` and `slot`, so callers are checked at compile time and
      change tracking works on named inputs. A static fragment that reads no assign is exempt, and so is a
      component whose every read key (`@key`, `assigns.key`) is set by the function itself with
      `assign(assigns, ...)` from a value that does not read `assigns` (nothing a caller could
      pass; `assign_new/3` keeps a passed value and does not count). A helper that only needs a few values is a
      plain function with arguments, not a component. `render/1` of a LiveView is exempt.
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Heex
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)

    source_file
    |> Credo.Code.prewalk(&walk(&1, &2, issue_meta))
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp walk({:defmodule, _, [_name, [do: body]]} = ast, issues, issue_meta) do
    {ast, check_body(body, issues, issue_meta)}
  end

  defp walk(ast, issues, _issue_meta), do: {ast, issues}

  defp check_body({:__block__, _, statements}, issues, issue_meta),
    do: scan(statements, false, MapSet.new(), issues, issue_meta)

  defp check_body(statement, issues, issue_meta),
    do: scan([statement], false, MapSet.new(), issues, issue_meta)

  defp scan([], _declared?, _seen, issues, _issue_meta), do: issues

  defp scan([{call, _, _} | rest], _declared?, seen, issues, issue_meta)
       when call in [:attr, :slot],
       do: scan(rest, true, seen, issues, issue_meta)

  defp scan([{kind, meta, [head | _]} = def_ast | rest], declared?, seen, issues, issue_meta)
       when kind in [:def, :defp] do
    case component_name(head) do
      nil ->
        # `attr`/`slot` belong to the next function only: a plain function ends them,
        # unless it is an early clause (a guard clause) of the component that follows.
        scan(rest, declared? and clause_of_component?(head, rest), seen, issues, issue_meta)

      name ->
        issues =
          if reads_assigns?(def_ast) and not self_assigned?(def_ast) and name != :render and
               not declared? and
               not MapSet.member?(seen, name) do
            [
              format_issue(issue_meta,
                message:
                  "Function component `#{name}/1` has no `attr`/`slot` declaration: declare its assigns, or make it a plain function with arguments.",
                trigger: Atom.to_string(name),
                line_no: meta[:line]
              )
              | issues
            ]
          else
            issues
          end

        # Declarations apply to the whole function, i.e. all of its clauses.
        scan(rest, false, MapSet.put(seen, name), issues, issue_meta)
    end
  end

  defp scan([_ | rest], declared?, seen, issues, issue_meta),
    do: scan(rest, declared?, seen, issues, issue_meta)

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
  # (no `@name`, no `assigns` in the template) has nothing to declare.
  defp reads_assigns?(ast) do
    {_, found} =
      Macro.prewalk(ast, false, fn
        {:sigil_H, _, [{:<<>>, _, [text]}, _]} = node, acc when is_binary(text) ->
          {node, acc or Regex.match?(~r/@[a-z_]|\bassigns\b/, Heex.blank_heex_comments(text))}

        node, acc ->
          {node, acc}
      end)

    found
  end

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

  defp template_reads(ast) do
    {_, reads} =
      Macro.prewalk(ast, MapSet.new(), fn
        {:sigil_H, _, [{:<<>>, _, [text]}, _]} = node, acc when is_binary(text) ->
          text = Heex.blank_heex_comments(text)

          if Regex.match?(~r/\bassigns\b/, text),
            do: {node, :all},
            else: {node, merge(acc, keys_in(text))}

        node, acc ->
          {node, acc}
      end)

    reads
  end

  defp merge(:all, _keys), do: :all
  defp merge(acc, keys), do: Enum.into(keys, acc)

  defp keys_in(text) do
    ~r/@([a-z_][A-Za-z0-9_]*)/
    |> Regex.scan(text, capture: :all_but_first)
    |> Enum.map(fn [key] -> String.to_atom(key) end)
  end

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
