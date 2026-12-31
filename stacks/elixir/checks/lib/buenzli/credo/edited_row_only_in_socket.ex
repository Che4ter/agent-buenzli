defmodule Buenzli.Credo.EditedRowOnlyInSocket do
  @writes ~w(update update! save save! update_* save_* edit_* rename_* set_* patch_*)

  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [writes: @writes],
    explanations: [
      check: """
      A form that edits one of several rows says itself which row it means (LV-22). When only the
      socket knows it (`assigns.editing`), an "Edit" on another row that arrives before the "Save"
      puts the text of the first row into the second, and without a version a colleague's change is
      overwritten without a word.

      Send the row's id and the version it was drawn from as hidden inputs, load that row through
      the scope and compare the version. A version from the socket does not help: it belongs to the
      row that is open now. When the form's row is not the open one, save it and leave the open
      editor alone.

      Reports a call in `handle_event/3` (or another function that takes the event's name, the
      params and the socket) that writes text of the form to a row from `socket.assigns.<key>`,
      when another event puts the row that its params name there, itself or through `push_patch`
      and `handle_params/3`. Local functions are followed, a row that is read again by the id from
      the socket too.

      Silent when a string in the code the event reaches names a row (`"id"`, `"note_id"`, `"row"`,
      `"key"`, `"slug"`, `"index"` and the like), whatever the code does with it. A version alone
      names no row: two rows can stand at the same one.

      Not seen: a row that a link (`<.link patch>`), `mount/3` or `update/2` puts there, a row that
      another module puts there or writes, one that lies inside a struct in the socket, an id under
      another name (`%{"note" => id}`), one put there with `update(socket, :editing, ...)`, and a
      write through an imported function or through `cast/3` straight into the Repo. A form that is
      itself called `row`, `key` or `slot` looks as if it named its row and is passed.

      Marker, for a form in a dialog that covers the other rows, a save that is refused once another
      row is open, or an id and a version that only the context reads: `# edited-row-ok: <reason>`.
      """,
      params: [
        writes: "Names of functions that write a row, a `*` at the end stands for any rest."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls

  # A string that names a row among the params. A version is none: two rows can stand at the same one.
  @names_row ~r/^([a-z0-9]+[_-])*(id|ids|key|slug|uuid|ref|row|index|idx|slot)$/
  # Modules whose functions write no row, whatever their name.
  @no_row ~w(Map Keyword List Enum MapSet Process Agent Access Phoenix.* :ets :maps)

  # How many calls deep the functions of the module are followed from an event.
  @max_depth 3

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = SourceFile.lines(source_file)
    writes = Params.get(params, :writes, __MODULE__)
    ast = source_file |> SourceFile.ast() |> Calls.unpipe() |> Macro.postwalk(&unthen/1)
    aliases = Aliases.aliases(ast)

    for %{body: body} <- Calls.modules(ast, aliases),
        {line, trigger, key} <- sites(Calls.own_body(body), aliases, writes),
        not Common.marked?(lines, line, ["edited-row"]) do
      message =
        "LV-22: #{trigger} saves the form's text into the row that `#{key}` in the socket names, " <>
          "and another event can put another row there before this one arrives; send the row's id " <>
          "and version with the form, load that row and compare the version"

      Common.issue(issue_meta, __MODULE__, message, line, trigger)
    end
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  # `{line, call, key}` of the writes in one module, each call once.
  defp sites(body, aliases, writes) do
    funs = Calls.functions(body)

    # without the event's own name, which can be "save_slug"
    events =
      for {{_name, 3}, clauses} <- funs, clause <- clauses, event?(clause) do
        %{clause | args: [nil | tl(clause.args)]}
      end

    read = Enum.map(events, &{&1, reached([&1], funs, @max_depth)})

    named =
      for {%{args: [_event, params, _socket]}, code} <- read,
          names_row?([params, code]),
          do: {params, code}

    rows = (named ++ opened(named, funs)) |> Enum.flat_map(&opens/1) |> MapSet.new()

    for {%{args: [_event, params, _socket]}, code} <- read,
        MapSet.size(rows) > 0,
        not names_row?([params, code]),
        origins = origins(params, code),
        site <- written(code, origins, rows, aliases, writes),
        uniq: true,
        do: site
  end

  defp event?(%{args: [event, _params, socket]}),
    do: (is_binary(event) or match?({:<>, _, _}, event)) and :socket in Calls.pattern_vars(socket)

  # `then(row, &update(&1, params))` is `update(row, params)`. From the inside out, so that the value
  # put in place of `&1` holds no `&1` of its own.
  defp unthen({:then, _, [value, {:&, _, [body]}]}) do
    Macro.postwalk(body, fn
      {:&, _, [1]} -> value
      node -> node
    end)
  end

  defp unthen(node), do: node

  # The code an event reaches in its module: its own clause, and for each local call the clauses
  # it can reach, with a match per argument, so that a name in the callee holds what it was given.
  defp reached(clauses, funs, depth) do
    code = Enum.map(clauses, &[&1.args, &1.guard, &1.body])
    [code | follow(code, funs, depth, MapSet.new())]
  end

  defp follow(_code, _funs, 0, _seen), do: []

  defp follow(code, funs, depth, seen) do
    calls =
      collect(code, fn
        {name, _, args} = node when is_atom(name) and is_list(args) ->
          if Map.has_key?(funs, {name, length(args)}) and {name, length(args)} not in seen,
            do: node

        _node ->
          nil
      end)

    found =
      for {name, _, args} <- calls, clause <- Map.fetch!(funs, {name, length(args)}) do
        matches = for {pattern, arg} <- Enum.zip(clause.args, args), do: {:=, [], [pattern, arg]}
        [matches, clause.guard, clause.body]
      end

    seen =
      Enum.reduce(calls, seen, fn {name, _, args}, seen ->
        MapSet.put(seen, {name, length(args)})
      end)

    if found == [], do: [], else: [found | follow(found, funs, depth - 1, seen)]
  end

  # `handle_params/3`, when an event with an id among its params patches the address with it.
  defp opened(named, funs) do
    clauses = Map.get(funs, {:handle_params, 3}, [])

    if clauses != [] and Enum.any?(named, &patches?/1),
      do:
        for(
          %{args: [params | _]} = clause <- clauses,
          do: {params, reached([clause], funs, @max_depth)}
        ),
      else: []
  end

  defp patches?({params, code}) do
    origins = origins(params, code)

    code
    |> collect(fn
      {:push_patch, _, [_socket, to]} -> if :text in held(to, origins), do: true
      _node -> nil
    end)
    |> Enum.any?()
  end

  # The assigns that get a row the params name. One made from what the key already holds is the
  # same row, read again or changed; that is judged inside one function, where a name is one variable.
  defp opens({params, code}) do
    origins = origins(params, code)

    for function <- Enum.concat(code),
        own = origins([], function),
        {key, value} <- put(function),
        :text in held(value, origins) and {:row, key} not in held(value, own),
        do: key
  end

  defp put(code) do
    code
    |> collect(fn
      {:assign, _, [_socket, key, value]} when is_atom(key) -> [{key, value}]
      {:assign, _, [_socket, {:%{}, _, pairs}]} -> pairs
      {:assign, _, [_socket, pairs]} when is_list(pairs) -> pairs
      _node -> nil
    end)
    |> Enum.concat()
    |> Enum.filter(&match?({key, _value} when is_atom(key), &1))
  end

  # `params["car_\#{id}"]`: the form's own name holds the row
  defp names_row?(ast), do: collect(ast, &if(names_row(&1), do: true)) != []

  defp names_row(text) when is_binary(text), do: text =~ @names_row
  defp names_row({{:., _, [Access, :get]}, _, [_params, {:<<>>, _, _} | _]}), do: true
  defp names_row(_node), do: false

  # What each variable holds: `:text` for what comes from the params, `{:row, key}` for what comes
  # from an assign. One name is one variable in all the code of an event.
  defp origins(params, code) do
    text = Map.new(Calls.pattern_vars(params), &{&1, MapSet.new([:text])})
    matches = collect(code, &match/1)
    settle(from_assigns(code, text), matches)
  end

  defp match({:=, _, [pattern, value]}), do: [{pattern, value}]
  defp match({:<-, _, [pattern, value]}), do: [{pattern, value}]

  defp match({:case, _, [value, [{:do, clauses} | _]]}) when is_list(clauses),
    do: for({:->, _, [[pattern], _body]} <- clauses, do: {pattern, value})

  defp match(_node), do: nil

  defp from_assigns(code, origins) do
    code
    |> collect(fn
      {:assigns, {:%{}, _, pairs}} -> pairs
      {:=, _, [{:%{}, _, pairs}, {{:., _, [_socket, :assigns]}, _, _}]} -> pairs
      _node -> nil
    end)
    |> Enum.concat()
    |> Enum.reduce(origins, fn
      {key, pattern}, origins when is_atom(key) ->
        add(pattern, MapSet.new([{:row, key}]), origins)

      _other, origins ->
        origins
    end)
  end

  defp settle(origins, matches) do
    next =
      for found <- matches, {pattern, value} <- found, reduce: origins do
        origins -> add(pattern, held(value, origins), origins)
      end

    if next == origins, do: origins, else: settle(next, matches)
  end

  defp add(pattern, held, origins) do
    for name <- Calls.pattern_vars(pattern), name != :socket, reduce: origins do
      origins -> Map.update(origins, name, held, &MapSet.union(&1, held))
    end
  end

  # What the values in `ast` hold.
  defp held(ast, origins) do
    ast
    |> collect(fn
      {{:., _, [{{:., _, [_socket, :assigns]}, _, []}, key]}, _, []} when is_atom(key) ->
        MapSet.new([{:row, key}])

      {name, _, ctx} when is_atom(name) and is_atom(ctx) ->
        origins[name]

      {_call, _, [_, _ | _] = args} = node ->
        if changeset?(node),
          do: args |> Enum.map(&held(&1, origins)) |> changed() |> MapSet.new(&{:changed, &1})

      _node ->
        nil
    end)
    |> Enum.reduce(MapSet.new(), &MapSet.union/2)
  end

  # The rows that get text: a value that holds the row and no text stands beside one that holds
  # text, or a changeset was made of such two. A row that was looked up with a param holds both.
  defp changed(held) do
    if Enum.any?(held, &(:text in &1)) do
      for value <- held,
          {tag, key} <- Enum.reject(value, &is_atom/1),
          tag == :changed or :text not in value,
          do: key
    else
      []
    end
  end

  # `Note.changeset(note, params)`, `change_note(note, params)`
  defp changeset?({{:., _, [_module, name]}, _, _}) when is_atom(name), do: changes?(name)
  defp changeset?({name, _, _}) when is_atom(name), do: changes?(name)
  defp changeset?(_node), do: false

  defp changes?(name), do: name |> Atom.to_string() |> String.contains?("change")

  defp written(code, origins, rows, aliases, writes) do
    code
    |> collect(fn node ->
      with {:remote, module, fun, _arity, line} <- Calls.named_call(node, aliases),
           {_call, _, [_ | _] = args} <- node,
           true <- writes?(fun, writes) and not Calls.call_matches?(module, fun, @no_row),
           false <- Enum.any?(args, &match?({:socket, _, ctx} when is_atom(ctx), &1)),
           held = Enum.map(without_options(args), &held(&1, origins)),
           key when key != nil <- Enum.find(rows, &(&1 in changed(held))) do
        {line, "#{module}.#{fun}", key}
      else
        _ -> nil
      end
    end)
    |> Enum.sort()
  end

  # An option beside the row (`near: other`) is not the row.
  defp without_options(args) do
    if match?([_, _ | _], args) and match?([_ | _], List.last(args)) and
         Keyword.keyword?(List.last(args)),
       do: Enum.drop(args, -1),
       else: args
  end

  defp writes?(fun, writes) do
    name = Atom.to_string(fun)

    Enum.any?(writes, fn write ->
      if String.ends_with?(write, "*"),
        do: String.starts_with?(name, String.trim_trailing(write, "*")),
        else: name == write
    end)
  end

  # What `fun` returns for the nodes of `ast`, without nil.
  defp collect(ast, fun) do
    {_ast, found} =
      Macro.prewalk(ast, [], fn node, acc ->
        case fun.(node) do
          nil -> {node, acc}
          value -> {node, [value | acc]}
        end
      end)

    found
  end
end
