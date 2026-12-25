defmodule Buenzli.Ratchets.Timestamps do
  @moduledoc false
  # The `second_precision_timestamps` count of `Buenzli.Ratchets` (ECTO-27): `timestamps()`
  # calls of a schema that resolve to second precision. The options of the call merge over
  # `@timestamps_opts`, a plain attribute that its last write before the call sets, in the
  # module or in the quoted code of the project's `use` wrappers
  # (`Ecto.Schema.timestamps/1`; the type defaults to `:naive_datetime`). A schema that
  # reaches `use Ecto.Schema` only through a wrapper outside these sources is not counted.

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Ratchets.Source

  @second [:naive_datetime, :utc_datetime]

  # `{path, line}` of each call that counts.
  @spec sites([{Path.t(), String.t()}]) :: [{Path.t(), pos_integer()}]
  def sites(sources) do
    modules =
      for {path, source} <- sources,
          {:ok, ast, lines} <- [Source.parse(source)],
          module <- modules(ast),
          do: Map.merge(module, %{path: path, lines: lines})

    by_name = Map.new(modules, &{&1.name, &1})

    for module <- modules, site <- module_sites(module, by_name), do: {module.path, site}
  end

  defp modules(ast) do
    aliases = Aliases.aliases(ast)

    {_ast, modules} =
      Macro.prewalk(ast, [], fn
        {:defmodule, meta, [_name, [do: body]]} = node, acc ->
          name = Aliases.full_name([{:__MODULE__, meta, nil}], aliases)
          {node, [read(name, body, aliases) | acc]}

        node, acc ->
          {node, acc}
      end)

    modules
  end

  # What a module states outside its functions and nested modules, and the quoted code of each
  # function (for `use`).
  defp read(name, body, aliases) do
    scan(body, Map.put(empty(), :name, name), aliases, nil)
  end

  # `events` are the `use` calls and `@timestamps_opts` writes, in source order.
  defp empty, do: %{events: [], calls: [], quotes: %{}}

  defp scan({kind, _, [head, [{:do, body} | _]]}, found, aliases, _schema)
       when kind in [:def, :defmacro] do
    case function(head) do
      nil -> found
      name -> keep_quote(found, name, quoted(body, aliases))
    end
  end

  defp scan({kind, _, _}, found, _aliases, _schema)
       when kind in [:defmodule, :defp, :defmacrop, :quote],
       do: found

  defp scan({:use, _, [target | args]}, found, aliases, _schema),
    do: %{found | events: found.events ++ [{:use, use_of(target, args, aliases)}]}

  defp scan({:@, _, [{:timestamps_opts, _, [value]}]}, found, _aliases, _schema),
    do: %{found | events: found.events ++ [{:opts, merge([], value)}]}

  defp scan({:timestamps, meta, args}, found, _aliases, schema) when is_list(args) do
    call = %{
      line: meta[:line],
      schema: schema,
      events: found.events,
      opts: List.first(args, [])
    }

    %{found | calls: found.calls ++ [call]}
  end

  defp scan({kind, meta, args}, found, aliases, _schema)
       when kind in [:schema, :embedded_schema],
       do: scan(args, found, aliases, meta[:line])

  defp scan({form, _, args}, found, aliases, schema),
    do: scan(args, scan(form, found, aliases, schema), aliases, schema)

  defp scan({left, right}, found, aliases, schema),
    do: scan(right, scan(left, found, aliases, schema), aliases, schema)

  defp scan(list, found, aliases, schema) when is_list(list),
    do: Enum.reduce(list, found, &scan(&1, &2, aliases, schema))

  defp scan(_other, found, _aliases, _schema), do: found

  # The first clause that quotes something holds a function's `use`.
  defp keep_quote(found, _name, nil), do: found

  defp keep_quote(found, name, quoted),
    do: update_in(found.quotes, &Map.put_new(&1, name, quoted))

  defp function({:when, _, [head | _]}), do: function(head)
  defp function({name, _, _}) when is_atom(name), do: name
  defp function(_head), do: nil

  # What the quotes in a function body state.
  defp quoted(body, aliases) do
    {_body, found} =
      Macro.prewalk(body, nil, fn
        {:quote, _, [_ | _] = args} = node, found ->
          {node, scan(block(List.last(args)), found || empty(), aliases, nil)}

        node, found ->
          {node, found}
      end)

    found
  end

  # The `do:` of a `quote`; a call that only shares the name has none.
  defp block(opts), do: if(Keyword.keyword?(opts), do: opts[:do])

  defp use_of({:__aliases__, meta, parts}, args, aliases) do
    kind =
      case args do
        [kind] when is_atom(kind) -> kind
        _ -> nil
      end

    {Aliases.full_name(parts, aliases, meta[:line]), kind}
  end

  defp use_of(_target, _args, _aliases), do: {nil, nil}

  # Options that are no literal keyword list make the whole set unknown.
  defp merge(:unknown, _value), do: :unknown

  defp merge(opts, value) do
    if Keyword.keyword?(value), do: Keyword.merge(opts, value), else: :unknown
  end

  # `{schema?, opts}` after `events`; `seen` stops a wrapper that uses itself.
  defp state(events, modules, seen, acc) do
    Enum.reduce(events, acc, fn
      {:opts, opts}, {schema?, _} ->
        {schema?, opts}

      {:use, {"Ecto.Schema", _}}, {_, opts} ->
        {true, opts}

      {:use, use}, acc ->
        with false <- use in seen,
             %{} = quoted <- wrapper(use, modules) do
          state(quoted.events, modules, [use | seen], acc)
        else
          _ -> acc
        end
    end)
  end

  defp wrapper({name, kind}, modules) do
    with %{quotes: quotes} <- modules[name],
         do: quotes[:__using__] || (kind && quotes[kind])
  end

  defp module_sites(module, modules) do
    for call <- module.calls,
        second_call?(call, modules),
        not marked?(module.lines, call),
        do: call.line
  end

  defp second_call?(call, modules) do
    case state(call.events, modules, [], {false, []}) do
      {true, opts} -> second?(merge(opts, call.opts))
      {false, _} -> false
    end
  end

  defp second?(:unknown), do: false
  defp second?(opts), do: Keyword.get(opts, :type, :naive_datetime) in @second

  defp marked?(lines, call) do
    # `schema` is nil for a call outside a schema block, which `marked?` answers with false
    Enum.any?(
      [call.line, call.schema],
      &Common.marked?(lines, &1, ["timestamps"], previous_line: false)
    )
  end
end
