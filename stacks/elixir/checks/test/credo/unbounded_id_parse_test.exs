defmodule Buenzli.Credo.UnboundedIdParseTest do
  use Credo.Test.Case

  alias Buenzli.Credo.UnboundedIdParse

  defp check(code), do: code |> to_source_file() |> run_check(UnboundedIdParse)

  test "flags Integer.parse and String.to_integer, also piped" do
    """
    defmodule Sample do
      def a(%{"id" => id}), do: Integer.parse(id)
      def b(id), do: id |> String.to_integer()
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 2 end)
  end

  test "accepts the shared parser" do
    """
    defmodule Sample do
      alias MyAppWeb.Params
      def a(%{"id" => id}), do: Params.parse_positive(id)
    end
    """
    |> check()
    |> refute_issues()
  end

  test "honours id-parse-ok for a bounded non-id number" do
    """
    defmodule Sample do
      # id-parse-ok: minutes, clamped to 0..600 below
      def minutes(text), do: text |> Integer.parse() |> clamp()
    end
    """
    |> check()
    |> refute_issues()
  end

  test "numbers that are not ids are not flagged" do
    """
    defmodule Sample do
      defp minutes(%{"minutes" => value}) when is_binary(value) do
        case Integer.parse(String.trim(value)) do
          {n, ""} -> if n in 1..120, do: {:ok, n}, else: :error
          _ -> :error
        end
      end

      def render(template, _assigns) do
        status = template |> String.split(".") |> List.first() |> String.to_integer()
        status
      end

      defp modal_from(%{"n" => n}, slides) do
        case Integer.parse(n) do
          {int, ""} when int >= 1 and int <= length(slides) -> {:slide, int}
          _ -> nil
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "an id by argument, result, function name or a capture over ids is flagged" do
    """
    defmodule Sample do
      def mount(%{"id" => raw_id}, _session, socket) do
        with {id, ""} <- Integer.parse(raw_id), do: {:ok, assign(socket, id: id)}
      end

      defp preview(%{"project" => raw}) do
        with {id, ""} <- Integer.parse(raw), do: id
      end

      defp parse_id(text), do: Integer.parse(text)

      defp entries(rows), do: for(row <- rows, {n, ""} <- [Integer.parse(row.owner_id)], do: n)

      def handle_event("order", %{"ids" => ids}, socket), do: {:noreply, Enum.map(ids, &Integer.parse/1)}
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert Enum.map(issues, & &1.line_no) == [3, 7, 10, 12, 14] end)
  end

  defp handler(body) do
    """
    defmodule Sample do
      def handle_event("go", %{"id" => raw_id}, socket) do
        #{body}
      end
    end
    """
  end

  test "an id that is only compared with loaded rows or interpolated is not flagged" do
    for body <- [
          "{id, \"\"} = Integer.parse(raw_id)\n    Enum.find(socket.assigns.rows, &(&1.id == id))",
          "Enum.find(socket.assigns.rows, &(&1.id == String.to_integer(raw_id)))",
          "Enum.reject(socket.assigns.rows, &(String.to_integer(raw_id) != &1.id))",
          "id = String.to_integer(raw_id)\n    if id in socket.assigns.ids, do: socket",
          "id = String.to_integer(raw_id)\n    Enum.filter(socket.assigns.rows, &(&1.id !== id and &1.id === id))",
          "id = String.to_integer(raw_id)\n    Phoenix.PubSub.subscribe(MyApp.PubSub, \"case:\#{id}\")",
          "subscribe(\"case:\#{String.to_integer(raw_id)}\")",
          "case Integer.parse(raw_id) do\n      {id, \"\"} -> if id == socket.assigns.current, do: socket\n      _ -> socket\n    end",
          "with {id, \"\"} <- Integer.parse(raw_id), do: id == socket.assigns.current"
        ] do
      body |> handler() |> check() |> refute_issues()
    end
  end

  test "an id with an upper bound in the same function is not flagged" do
    for body <- [
          "case Integer.parse(raw_id) do\n      {id, \"\"} when id > 0 and id <= @max -> get(id)\n      _ -> nil\n    end",
          "with {id, \"\"} when id < @max <- Integer.parse(raw_id), do: get(id)",
          "{id, \"\"} = Integer.parse(raw_id)\n    if @max >= id, do: get(id)",
          "{id, \"\"} = Integer.parse(raw_id)\n    if @max > id, do: get(id)",
          "id = String.to_integer(raw_id)\n    if id in 1..1000, do: get(id)"
        ] do
      body |> handler() |> check() |> refute_issues()
    end
  end

  test "an id that is also passed on is flagged" do
    for body <- [
          "{id, \"\"} = Integer.parse(raw_id)\n    Enum.find(socket.assigns.rows, &(&1.id == id))\n    get(id)",
          "id = String.to_integer(raw_id)\n    subscribe(\"case:\#{id}\")\n    get(id)",
          "case Integer.parse(raw_id) do\n      {id, \"\"} when id > 0 -> get(id)\n      _ -> nil\n    end",
          "{id, \"\"} = Integer.parse(raw_id)\n    if id >= @min, do: get(id)",
          "{id, \"\"} = Integer.parse(raw_id)\n    if @min < id, do: get(id)",
          "id = String.to_integer(raw_id)\n    if id in socket.assigns.ids, do: get(id)",
          "raw_id = String.to_integer(raw_id)\n    get(raw_id)",
          "get(String.to_integer(raw_id))",
          "{id, rest} = Integer.parse(raw_id)\n    if rest == \"\", do: get(id)",
          "String.to_integer(raw_id) + 1"
        ] do
      body |> handler() |> check() |> assert_issue()
    end
  end

  test "a one-sided comparison that bounds nothing from above is still only a comparison" do
    for body <- [
          "id = String.to_integer(raw_id)\n    if id > @min, do: socket",
          "id = String.to_integer(raw_id)\n    if id >= @min, do: socket",
          "id = String.to_integer(raw_id)\n    if @min < id, do: socket",
          "id = String.to_integer(raw_id)\n    if @min <= id, do: socket"
        ] do
      body |> handler() |> check() |> refute_issues()
    end
  end

  test "the parse's own argument is no read of the result, whatever its name" do
    "raw_id = String.to_integer(raw_id)\n    if raw_id == 1, do: socket"
    |> handler()
    |> check()
    |> refute_issues()
  end

  test "an id that is only pinned in a pattern is still flagged" do
    "id = String.to_integer(raw_id)\n    case load() do\n      ^id -> socket\n    end"
    |> handler()
    |> check()
    |> assert_issue()
  end

  test "each parse is judged by what it is bound to itself" do
    "id = String.to_integer(raw_id)\n    other_id = String.to_integer(raw_id)\n    if id == 1, do: get(other_id)"
    |> handler()
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 4 end)
  end
end
