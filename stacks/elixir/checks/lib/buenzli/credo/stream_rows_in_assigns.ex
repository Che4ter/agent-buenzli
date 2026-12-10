defmodule Buenzli.Credo.StreamRowsInAssigns do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [track_sources: false],
    explanations: [
      check: """
      Stream rows are freed after render. Keeping the same rows (or a copy for change
      detection) in an assign defeats the stream: the socket holds the list again and
      every change re-sends it. Keep ids, counts or a version instead
      (`assign(socket, :item_count, length(rows))`).

      Flags (1) an assign whose key is also the name of a stream of the module
      (`stream(_, :items, _)` and `assign(_, :items, _)`), and (2) within one function,
      a variable passed as the rows of `stream/3,4` that is also an assign value.
      Marker: `# stream-rows-ok: <reason>`.

      Opt-in (`track_sources: true`, off by default; advisory until measured, LV-11): the
      rows also count when an assign keeps a field of the streamed variable
      (`stream(_, :rows, page.entries)` and `assign(_, :last, page.entries)`; also
      `page[:entries]` and `Map.get(page, :entries)`), and an assign whose key is the assign
      the rows are read from (`stream(_, :rows, socket.assigns.items)` and
      `assign(_, :items, _)` anywhere in the module).
      """,
      params: [
        track_sources:
          "Also count a field of the streamed variable and the assign the rows are read from."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Writes
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    ast = Credo.SourceFile.ast(source_file)
    track? = Params.get(params, :track_sources, __MODULE__) == true
    stream_names = ast |> Writes.stream_calls() |> MapSet.new(&elem(&1, 0))

    same_name =
      for {key, _value, line} <- Writes.assign_writes(ast),
          MapSet.member?(stream_names, key),
          do: {line, "assign :#{key} has the name of a stream: keep ids/counts, never the rows"}

    same_var =
      for {_key, clauses} <- Calls.functions(ast),
          clause <- clauses,
          streamed = streamed_sources(clause.body, track?),
          streamed != [],
          {key, value, line} <- Writes.assign_writes(clause.body),
          name = kept_variable(value, streamed, track?),
          do:
            {line,
             "assign :#{key} keeps the rows `#{name}` that are also streamed: keep ids/counts, never the rows"}

    same_source =
      for true <- [track?],
          {:assign, source_key} <- streamed_sources(ast, true),
          {key, _value, line} <- Writes.assign_writes(ast),
          key == source_key,
          do:
            {line,
             "assign :#{key} is where the streamed rows are read from: keep ids/counts, never the rows"}

    issues =
      for {line, message} <- same_name ++ same_var ++ same_source,
          not Common.marked?(lines, line, ["stream-rows"]),
          do: Common.issue(issue_meta, __MODULE__, message <> ".", line)

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  # A stream's row source is described by a "path": the variable and the fields read off it,
  # as a list of atoms (`page.entries`, `page[:entries]` and `Map.get(page, :entries)` are all
  # `[:page, :entries]`). `nil` when the expression is not such a read.
  defp path_of({name, _, ctx}) when is_atom(name) and is_atom(ctx), do: [name]

  defp path_of({{:., _, [base, field]}, _, []}) when is_atom(field), do: extend(base, field)
  defp path_of({{:., _, [Access, :get]}, _, [base, field]}), do: extend(base, field)

  defp path_of({{:., _, [{:__aliases__, _, [:Map]}, fun]}, _, [base, field | _]})
       when fun in [:get, :fetch, :fetch!],
       do: extend(base, field)

  defp path_of(_other), do: nil

  defp extend(base, field) when is_atom(field) do
    case path_of(base) do
      nil -> nil
      path -> path ++ [field]
    end
  end

  defp extend(_base, _field), do: nil

  # What the rows of each `stream` call in `ast` are taken from: `{:assign, key}` for an
  # assign read back (`socket.assigns.items`, `assigns.items`), `{:var, path}` for a variable
  # (the path cut to the variable and its first field when tracking, else the bare variable).
  defp streamed_sources(ast, track?) do
    for {_name, rows, _opts, _line} <- Writes.stream_calls(ast),
        path = path_of(rows),
        source = classify(path, track?),
        do: source
  end

  defp classify([:socket, :assigns, key | _], true), do: {:assign, key}
  defp classify([:assigns, key | _], true), do: {:assign, key}
  defp classify([name], _track?) when name not in [:socket, :assigns], do: {:var, [name]}

  defp classify([name, field | _], true) when name not in [:socket, :assigns],
    do: {:var, [name, field]}

  defp classify(_path, _track?), do: nil

  # The variable name when an assign value hands the streamed rows on: the variable itself, or
  # (tracking) its field that is streamed, or any field when the whole variable is streamed.
  defp kept_variable(value, streamed, track?) do
    case path_of(value) do
      [name] -> if {:var, [name]} in streamed or any_field_of?(streamed, name), do: name
      [name, field] when track? -> if field_streamed?(streamed, name, field), do: name
      _ -> nil
    end
  end

  defp any_field_of?(streamed, name), do: Enum.any?(streamed, &match?({:var, [^name, _]}, &1))

  defp field_streamed?(streamed, name, field) do
    {:var, [name]} in streamed or {:var, [name, field]} in streamed
  end
end
