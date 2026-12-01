defmodule PhoenixGuardrails.Credo.StreamRowsInAssignsTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.StreamRowsInAssigns

  defp check(code), do: code |> to_source_file() |> run_check(StreamRowsInAssigns)

  test "flags an assign named like a stream of the module" do
    """
    defmodule Sample do
      def mount(_, _, socket), do: {:ok, stream(socket, :items, [])}
      def handle_info({:items, rows}, socket), do: {:noreply, assign(socket, :items, rows)}
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 3 end)
  end

  test "flags the same rows streamed and assigned in one function (keyword and pipe forms)" do
    """
    defmodule Sample do
      def load(socket, rows) do
        socket
        |> stream(:messages, rows, reset: true)
        |> assign(last_rows: rows)
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "accepts counts and ids next to a stream, and a marker" do
    """
    defmodule Sample do
      def load(socket, rows) do
        socket
        |> stream(:messages, rows)
        |> assign(:message_count, length(rows))
        |> assign(:message_ids, Enum.map(rows, & &1.id))
      end

      def other(socket, rows) do
        # stream-rows-ok: a ten-row picker that is not a growing list
        socket |> stream(:picks, rows) |> assign(:picks, rows)
      end
    end
    """
    |> check()
    |> refute_issues()
  end
end
