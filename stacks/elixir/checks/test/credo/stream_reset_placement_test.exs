defmodule PhoenixGuardrails.Credo.StreamResetPlacementTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.StreamResetPlacement

  defp check(code), do: code |> to_source_file() |> run_check(StreamResetPlacement)

  test "flags reset: true in a broadcast handler and in a toggle" do
    """
    defmodule Sample do
      def handle_info({:entry_events, _}, socket), do: {:noreply, stream(socket, :items, rows(), reset: true)}

      def handle_event("toggle", _, socket) do
        socket |> stream(:items, rows(), reset: true) |> then(&{:noreply, &1})
      end
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 2 end)
  end

  test "accepts reset in mount, handle_params and filter/select/screen functions" do
    """
    defmodule Sample do
      def mount(_, _, socket), do: {:ok, stream(socket, :items, [], reset: true)}
      def handle_params(_, _, socket), do: {:noreply, stream(socket, :items, [], reset: true)}
      defp apply_filter(socket, rows), do: stream(socket, :items, rows, reset: true)
      defp select_item(socket, rows), do: stream(socket, :messages, rows, reset: true)
    end
    """
    |> check()
    |> refute_issues()
  end

  test "accepts a marked reset and a stream without reset" do
    """
    defmodule Sample do
      def handle_info(:loaded, socket) do
        # stream-reset-ok: first load after the async read
        socket = stream(socket, :items, rows(), reset: true)
        {:noreply, stream_insert(socket, :items, %{id: 1})}
      end

      def handle_info({:item, row}, socket), do: {:noreply, stream(socket, :items, [row])}
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a panel that opens or shows its list may reset it" do
    """
    defmodule Sample do
      defp open(socket), do: stream(socket, :change_batches, rows(), reset: true)
      defp show_activity(socket, id), do: stream(socket, :audit_entries, rows(id), reset: true)
      def handle_info(:tick, socket), do: {:noreply, stream(socket, :rows, rows(), reset: true)}
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 4 end)
  end
end
