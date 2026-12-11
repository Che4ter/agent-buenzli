defmodule Buenzli.Credo.Common.Slots do
  @moduledoc false
  # The slot and attr declarations of a source file's function components.

  @doc """
  The `slot` and `attr` declarations attached to each function of a source file, as a list
  of `%{line:, name:, kind:, slots:, attrs:}` (one per function, at its first clause: the declarations
  written between the previous function and that clause belong to it, and its later
  clauses share them). `slots` is a `MapSet` of names, `attrs` a `MapSet` of
  `{name, type}`, `kind` is `:def` or `:defp`. Look one up with `declarations_at/2`.
  """
  def declared_slots(source_file) do
    {_, events} =
      source_file
      |> Credo.Code.ast()
      |> Macro.prewalk([], fn
        # a slot's own `do` block declares its entry attrs: not the function's
        {:slot, meta, [name | _]}, acc when is_atom(name) ->
          {nil, [{:slot, name, meta[:line] || 0} | acc]}

        {:attr, meta, [name, type | _]} = node, acc when is_atom(name) ->
          {node, [{:attr, {name, attr_type(type)}, meta[:line] || 0} | acc]}

        {kind, meta, [head | _]} = node, acc when kind in [:def, :defp] ->
          case fun_head(head) do
            nil -> {node, acc}
            key -> {node, [{:def, {kind, key}, meta[:line] || 0} | acc]}
          end

        node, acc ->
          {node, acc}
      end)

    events
    |> Enum.reverse()
    |> Enum.reduce({[], %{}, %{slots: MapSet.new(), attrs: MapSet.new()}}, fn
      {:slot, name, _}, {out, seen, pending} ->
        {out, seen, %{pending | slots: MapSet.put(pending.slots, name)}}

      {:attr, decl, _}, {out, seen, pending} ->
        {out, seen, %{pending | attrs: MapSet.put(pending.attrs, decl)}}

      {:def, {kind, {name, _} = key}, line}, {out, seen, pending} ->
        if Map.has_key?(seen, key) do
          {out, seen, pending}
        else
          entry = Map.merge(pending, %{line: line, name: name, kind: kind})
          {[entry | out], Map.put(seen, key, true), %{slots: MapSet.new(), attrs: MapSet.new()}}
        end
    end)
    |> elem(0)
    |> Enum.reverse()
  end

  defp attr_type(type) when is_atom(type), do: type
  defp attr_type(_), do: :other

  defp fun_head({:when, _, [head | _]}), do: fun_head(head)
  defp fun_head({name, _, args}) when is_atom(name) and is_list(args), do: {name, length(args)}
  defp fun_head({name, _, nil}) when is_atom(name), do: {name, 0}
  defp fun_head(_), do: nil

  @doc """
  The declarations (`%{slots:, attrs:}`) of the function holding `line`: the last entry of
  `declared_slots/1` that starts at or before it. Empty when no function precedes (a
  `.heex` file).
  """
  def declarations_at(entries, line) do
    Enum.reduce_while(entries, %{slots: MapSet.new(), attrs: MapSet.new()}, fn entry, acc ->
      if entry.line <= line, do: {:cont, entry}, else: {:halt, acc}
    end)
  end

  @doc """
  True for a comprehension expression with exactly one generator over `@name` where
  `slot :name` is declared (`entry <- @name`): slot entries are fixed by the caller's markup,
  not rows of data, so they need no `:key`.
  """
  def slot_source?(expr, %{slots: slots}), do: slot_source?(expr, slots)

  def slot_source?(expr, slots) do
    with 1 <- length(Regex.scan(~r/<-/, expr)),
         [_, name] <- Regex.run(~r/<-\s*@([a-z_][a-zA-Z0-9_]*)\s*$/, expr) do
      Enum.any?(slots, &(Atom.to_string(&1) == name))
    else
      _ -> false
    end
  end
end
