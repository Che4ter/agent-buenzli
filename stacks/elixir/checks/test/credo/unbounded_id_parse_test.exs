defmodule PhoenixGuardrails.Credo.UnboundedIdParseTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.UnboundedIdParse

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
end
