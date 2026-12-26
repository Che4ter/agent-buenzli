defmodule Buenzli.Credo.IndexFromParamsTest do
  use Credo.Test.Case

  alias Buenzli.Credo.IndexFromParams

  defp lines(body, head \\ ~s|"pick", %{"index" => index}, socket|) do
    """
    defmodule MyAppWeb.PickLive do
      def handle_event(#{head}) do
        #{body}
      end
    end
    """
    |> to_source_file()
    |> run_check(IndexFromParams)
    |> Enum.map(& &1.line_no)
  end

  test "an index from the params reports, citing WEB-20 and the fix" do
    [issue] =
      """
      defmodule MyAppWeb.PickLive do
        def handle_event("pick", %{"index" => index}, socket) do
          item = Enum.at(socket.assigns.items, String.to_integer(index))
          {:noreply, assign(socket, item: item)}
        end
      end
      """
      |> to_source_file()
      |> run_check(IndexFromParams)

    assert issue.line_no == 3
    assert issue.trigger == "Enum.at"
    assert issue.message =~ "WEB-20"
    assert issue.message =~ "0 <= i < length(list)"
  end

  test "every function that counts a negative index from the end" do
    for call <- [
          "Enum.at(items, index)",
          "Enum.at(items, index, nil)",
          "Enum.fetch(items, index)",
          "Enum.fetch!(items, index)",
          "List.replace_at(items, index, 1)",
          "List.delete_at(items, index)",
          "List.update_at(items, index, &f/1)",
          "List.insert_at(items, index, 1)",
          "List.pop_at(items, index)",
          "items |> List.delete_at(index)"
        ] do
      assert lines(call) == [3], call
    end
  end

  test "the ways a param becomes an index" do
    head = ~s|"pick", params, socket|

    for body <- [
          ~s|Enum.at(items, params["index"])|,
          ~s|Enum.at(items, Map.get(params, "index"))|,
          ~s|Enum.at(items, Map.fetch!(params, "index") - 1)|,
          ~s|i = String.to_integer(params["index"]); Enum.at(items, i)|,
          ~s|%{"index" => i} = params; Enum.at(items, i)|,
          ~s|{i, ""} = Integer.parse(params["index"]); Enum.at(items, i)|,
          ~s|with {i, ""} <- Integer.parse(params["index"]), do: Enum.at(items, i)|,
          ~s|case Integer.parse(params["index"]) do {i, ""} -> Enum.at(items, i) end|,
          ~s|case Integer.parse(to_string(params["index"])) do {i, ""} -> Enum.at(items, i) end|,
          ~s|{i, ""} = params["index"] \|> to_string() \|> Integer.parse(); Enum.at(items, i)|,
          ~s|{i, ""} = Integer.parse(Kernel.to_string(params["index"])); Enum.at(items, i)|,
          ~s|if i = params["index"], do: Enum.at(items, i)|,
          ~s|fun = fn s -> Enum.at(s.items, params["index"]) end|
        ] do
      assert lines(body, head) == [3], body
    end
  end

  test "a range check in the function is enough" do
    for body <- [
          "if index >= 0 and index < length(items), do: Enum.at(items, index)",
          "if index in 0..9, do: Enum.at(items, index)",
          "i = String.to_integer(index); if i > -1, do: Enum.at(items, i)",
          "case Integer.parse(index) do {i, _} when i >= 0 -> Enum.at(items, i); _ -> nil end"
        ] do
      assert lines(body) == [], body
    end

    guarded = ~s|"pick", %{"index" => index}, socket) when index in 0..9 and is_map(socket|
    assert lines("Enum.at(items, index)", guarded) == []

    # An equality is no range check, and neither is a type check.
    assert lines("if index == length(items), do: 1, else: Enum.at(items, index)") == [3]
    typed = ~s|"pick", %{"index" => index}, socket) when is_integer(index|
    assert lines("Enum.at(items, index)", typed) == [3]
    # A bound on something else.
    assert lines("if length(items) > 0, do: Enum.at(items, index)") == [3]
  end

  test "an index that is not the browser's does not report" do
    for body <- [
          "Enum.at(items, 0)",
          "Enum.at(items, socket.assigns.active)",
          "Enum.at(index, 0)",
          "i = Enum.find_index(items, &(&1.id == index)); List.delete_at(items, i)",
          "with {:ok, i} <- parse_index(index, items), do: Enum.at(items, i)",
          "Enum.at(items, clamp(index))",
          "Map.get(items, index)"
        ] do
      assert lines(body) == [], body
    end

    source = """
    defmodule MyApp.Pick do
      def pick(items, %{"index" => index}), do: Enum.at(items, index)
    end
    """

    assert source |> to_source_file() |> run_check(IndexFromParams) == []
  end

  test "a name that is bound again is no param any more" do
    for body <- [
          "with {:ok, index} <- parse_index(index, items), do: Enum.at(items, index)",
          "index = index |> String.to_integer() |> max(0) |> min(3); Enum.at(items, index)",
          "index = Enum.find_index(items, &(&1.id == index)); List.delete_at(items, index)",
          "case parse_index(index) do {:ok, index} -> Enum.at(items, index); _ -> nil end",
          "Enum.map(items, fn {x, index} -> {x, Enum.at(ys, index)} end)",
          "for {_x, index} <- Enum.with_index(items), do: Enum.at(ys, index)",
          "{:noreply, update(socket, :xs, fn index -> List.delete_at(xs, index) end)}"
        ] do
      assert lines(body) == [], body
    end
  end

  test "a name bound again elsewhere is still the param here" do
    for body <- [
          "x = Enum.at(items, index); index = clamp(index); {x, index}",
          "f(fn index -> index end); Enum.at(items, index)",
          "with {:ok, index} <- parse_index(index) do\n index\n else\n _ -> Enum.at(items, index)\n end",
          "case parse(index) do\n {:ok, index} -> index\n :error -> Enum.at(items, index)\n end",
          "if a?, do: (index = clamp(index); index), else: Enum.at(items, index)",
          "cond do\n a? -> Enum.at(items, index)\n true -> nil\n end",
          "index = String.to_integer(index); Enum.at(items, index)",
          "try do\n Enum.at(items, index)\n rescue\n _ -> nil\n end",
          "x = Enum.at(items, y = index); x"
        ] do
      assert [_] = lines(body), body
    end
  end

  test "a predicate that gets the index counts as the range check" do
    for body <- [
          "if valid_index?(index, items), do: Enum.at(items, index)",
          "if Enum.member?(0..3, index), do: Enum.at(items, index)",
          "if __MODULE__.valid?(index), do: Enum.at(items, index)"
        ] do
      assert lines(body) == [], body
    end

    assert lines("if Enum.empty?(items), do: 1, else: Enum.at(items, index)") == [3]
  end

  test "a trailing marker exempts its own line only" do
    marked = "Enum.at(items, index) # index-ok: the list is the visitor's own draft\n"
    assert lines(marked <> "Enum.at(others, index)") == [4]
  end

  test "the marker" do
    assert lines("# index-ok: the list is the visitor's own draft\n Enum.at(items, index)") == []
    assert lines("# index-ok:\n Enum.at(items, index)") == [4]
  end
end
