defmodule Buenzli.Ratchets.OrderBy do
  @moduledoc false
  # The `order_by_without_unique_last` count of `Buenzli.Ratchets` (ECTO-24): a paged query
  # (`offset`, a pagination call) or a "latest" one (a descending key with a `limit`, or
  # `last/2`) whose last order key is not unique. An ascending list with a `limit` alone is
  # neither (a batch of work). A query is read as one expression (a `from`, a pipe, nested
  # calls); one built in steps across bindings or functions is not.

  alias Buenzli.Credo.Common
  alias Buenzli.Ratchets.Source

  @descending ~w(desc desc_nulls_first desc_nulls_last)a
  @directions ~w(asc asc_nulls_first asc_nulls_last)a ++ @descending

  # The lines of the `order_by` calls that count in `source`.
  @spec sites(String.t(), [atom()], [atom()]) :: [pos_integer()]
  def sites(source, unique_keys, pagination_calls) do
    case Source.parse(source) do
      {:ok, ast, lines} ->
        rules = %{unique: [:id | unique_keys], pagination: pagination_calls}

        for query <- queries(Macro.prewalk(ast, &unpipe/1), rules),
            tied?(query, rules.unique),
            not marked?(lines, query),
            do: query.line

      :error ->
        []
    end
  end

  # `a |> f(b)` as `f(a, b)`, so a pipe and nested calls read alike.
  defp unpipe({:|>, _, [left, right]} = node) do
    Macro.pipe(left, right, 0)
  rescue
    ArgumentError -> node
  end

  defp unpipe(node), do: node

  # Every query expression of the tree: a chain of calls, each holding the one before as its
  # first argument, plus the queries of every other argument.
  defp queries({_, _, _} = node, rules) do
    {query, rest} = chain(node, rules)
    [query | Enum.flat_map(rest, &queries(&1, rules))]
  end

  defp queries({left, right}, rules), do: queries(left, rules) ++ queries(right, rules)
  defp queries(list, rules) when is_list(list), do: Enum.flat_map(list, &queries(&1, rules))
  defp queries(_other, _rules), do: []

  # `{what the chain says, subtrees outside it}`, walked from the last call to the first, so
  # the keys come out in the order they apply.
  defp chain(node, rules) do
    empty = %{
      keys: [],
      first_keys: [],
      group: [],
      limit: false,
      paged: false,
      latest: false,
      line: nil,
      node: nil
    }

    walk(node, empty, [], rules)
  end

  defp walk({call, meta, [first | args]} = node, query, rest, rules) do
    query = name(call) |> step(args, meta, query, rules) |> spanning(query, node)

    case {name(call), first} do
      {:from, {:in, _, [_binding, source]}} -> descend(source, query, args ++ rest, rules)
      # a subquery is a query of its own
      {:subquery, _} -> {query, [first | args] ++ rest}
      _ -> descend(first, query, [dot(node) | args] ++ rest, rules)
    end
  end

  defp walk({call, _, args}, query, rest, _rules), do: {query, [call, args | rest]}

  # The outermost call that says something about the query spans it: itself, the chain below
  # it and its arguments, not the block, `case` or pipe around it.
  defp spanning(query, query, _node), do: query
  defp spanning(%{node: nil} = query, _before, node), do: %{query | node: node}
  defp spanning(query, _before, _node), do: query

  defp descend({_, _, [_ | _]} = node, query, rest, rules), do: walk(node, query, rest, rules)
  defp descend(other, query, rest, _rules), do: {query, [other | rest]}

  defp dot({{:., _, _} = call, _, _}), do: call
  defp dot(_node), do: []

  # `List.first/2` shares its name with `Ecto.Query.first/2`: of the qualified `first` and
  # `last` only the query module's count.
  defp name({:., _, [{:__aliases__, _, parts}, fun]}) when fun in [:first, :last],
    do: if(List.last(parts) == :Query, do: fun)

  defp name({:., _, [_module, fun]}), do: fun
  defp name(fun) when is_atom(fun), do: fun
  defp name(_call), do: nil

  defp step(:from, args, meta, query, _rules) do
    opts = List.last(args)

    if Keyword.keyword?(opts) do
      keys = for {:order_by, expr} <- opts, key <- keys(expr), do: key
      group = for {:group_by, expr} <- opts, key <- keys(expr), do: key
      query = if keys == [], do: query, else: ordered(query, keys, meta)
      query = direction(query, Keyword.get_values(opts, :order_by))

      %{
        query
        | group: group ++ query.group,
          limit: query.limit or Keyword.has_key?(opts, :limit),
          paged: query.paged or Keyword.has_key?(opts, :offset)
      }
    else
      query
    end
  end

  defp step(:order_by, [_ | _] = args, meta, query, _rules),
    do: query |> ordered(keys(List.last(args)), meta) |> direction(List.last(args))

  defp step(:prepend_order_by, [_ | _] = args, meta, query, _rules) do
    query = direction(query, List.last(args))

    %{
      query
      | first_keys: keys(List.last(args)) ++ query.first_keys,
        line: query.line || meta[:line]
    }
  end

  defp step(:group_by, [_ | _] = args, _meta, query, _rules),
    do: %{query | group: keys(List.last(args)) ++ query.group}

  defp step(:limit, [_ | _], _meta, query, _rules), do: %{query | limit: true}
  defp step(:offset, [_ | _], _meta, query, _rules), do: %{query | paged: true}

  # `first/2` and `last/2` with a key order by it and take one row. A boolean is no key: an
  # unqualified `last/2` of a project is not the query function.
  defp step(call, [key], meta, query, _rules)
       when call in [:first, :last] and not is_boolean(key) do
    query = query |> ordered(keys(key), meta) |> direction(key)
    %{query | limit: true, latest: query.latest or call == :last}
  end

  defp step(call, _args, _meta, query, rules),
    do: %{query | paged: query.paged or call in rules.pagination}

  # A step met later is applied earlier: its keys go in front, its line yields to the one held.
  defp ordered(query, keys, meta),
    do: %{query | keys: keys ++ query.keys, line: query.line || meta[:line]}

  # A descending key makes a limited query a "latest" one.
  defp direction(query, expr),
    do: %{query | latest: query.latest or descending?(expr)}

  defp descending?(list) when is_list(list), do: Enum.any?(list, &descending?/1)
  defp descending?({direction, _field}), do: direction in @descending
  defp descending?(_expr), do: false

  # The field names an order or group expression reads, `:unreadable` for what it cannot.
  defp keys(list) when is_list(list), do: Enum.flat_map(list, &keys/1)
  defp keys({direction, field}) when direction in @directions, do: keys(field)
  defp keys(field) when is_atom(field), do: [field]

  defp keys({{:., _, [{binding, _, context}, field]}, _, []})
       when is_atom(context) or binding in [:as, :parent_as],
       do: [field]

  defp keys({:field, _, [_binding, field]}) when is_atom(field), do: [field]
  defp keys(_expr), do: [:unreadable]

  defp tied?(%{paged: false, limit: limit, latest: latest}, _unique)
       when not (limit and latest),
       do: false

  defp tied?(query, unique) do
    keys = query.first_keys ++ query.keys

    case List.last(keys) do
      nil -> false
      :unreadable -> false
      last -> last not in unique and not grouped_unique?(query.group, keys)
    end
  end

  # One row per group: an order that holds every group key is total. A group key that cannot
  # be read leaves it open, and the query is not counted.
  defp grouped_unique?([], _keys), do: false
  defp grouped_unique?(group, keys), do: :unreadable in group or group -- keys == []

  defp span(node) do
    {_node, lines} =
      Macro.prewalk(node, [], fn
        {_, meta, _} = node, acc ->
          {node, [meta[:line], meta[:closing][:line] | acc]}

        node, acc ->
          {node, acc}
      end)

    lines |> Enum.reject(&is_nil/1) |> Enum.min_max()
  end

  defp marked?(lines, query) do
    {from, to} = span(query.node)
    Enum.any?(from..to, &Common.marked?(lines, &1, ["order"], previous_line: false))
  end
end
