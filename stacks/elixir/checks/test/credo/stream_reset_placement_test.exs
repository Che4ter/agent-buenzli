defmodule Buenzli.Credo.StreamResetPlacementTest do
  use Credo.Test.Case

  alias Buenzli.Credo.StreamResetPlacement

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

  test "reset with a literal [] is not reported" do
    """
    defmodule Sample do
      def handle_info(:closed, socket), do: {:noreply, stream(socket, :items, [], reset: true)}

      def handle_event("clear", _, socket) do
        {:noreply, socket |> stream(:items, [], reset: true)}
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "reset with a non-empty list outside a filter change is reported" do
    """
    defmodule Sample do
      def handle_info(:tick, socket), do: {:noreply, stream(socket, :items, [row()], reset: true)}
      def handle_event("a", _, socket), do: {:noreply, stream(socket, :items, rows, reset: true)}
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 2 end)
  end

  describe "reach_from (opt-in)" do
    @reached """
    defmodule Sample do
      def handle_info({:row, _}, socket), do: {:noreply, refresh(socket)}

      defp refresh(socket), do: reload(socket)

      defp reload(socket) do
        # stream-reset-ok: the list is short
        stream(socket, :items, rows(), reset: true)
      end
    end
    """

    test "default params: a marked reset reached from handle_info is not reported" do
      @reached |> check() |> refute_issues()
    end

    test "reach_from: [:handle_info] reports a marked reset reached in 2 hops" do
      @reached
      |> to_source_file()
      |> run_check(StreamResetPlacement, reach_from: [:handle_info])
      |> assert_issue(fn issue -> assert issue.line_no == 8 end)
    end

    test "a reset reached in 4 hops with reach_depth 3 is not reported" do
      """
      defmodule Sample do
        def handle_info({:row, _}, socket), do: {:noreply, a(socket)}
        defp a(socket), do: b(socket)
        defp b(socket), do: c(socket)
        defp c(socket), do: d(socket)

        defp d(socket) do
          # stream-reset-ok: the list is short
          stream(socket, :items, rows(), reset: true)
        end
      end
      """
      |> to_source_file()
      |> run_check(StreamResetPlacement, reach_from: [:handle_info], reach_depth: 3)
      |> refute_issues()
    end

    test "a reset reached in 3 hops with reach_depth 3 is reported" do
      """
      defmodule Sample do
        def handle_info({:row, _}, socket), do: {:noreply, a(socket)}
        defp a(socket), do: b(socket)
        defp b(socket), do: c(socket)

        defp c(socket) do
          # stream-reset-ok: the list is short
          stream(socket, :items, rows(), reset: true)
        end
      end
      """
      |> to_source_file()
      |> run_check(StreamResetPlacement, reach_from: [:handle_info], reach_depth: 3)
      |> assert_issue()
    end

    test "reach_exempt_reasons keeps the marked reset exempt" do
      """
      defmodule Sample do
        def handle_info({:row, _}, socket), do: {:noreply, reload(socket)}

        defp reload(socket) do
          # stream-reset-ok: position unknown: only the sort decides
          stream(socket, :items, rows(), reset: true)
        end
      end
      """
      |> to_source_file()
      |> run_check(StreamResetPlacement,
        reach_from: [:handle_info],
        reach_exempt_reasons: ["position unknown:"]
      )
      |> refute_issues()
    end

    test "reach_exempt_reasons matches a plain prefix of the reason, also mid-phrase" do
      code = """
      defmodule Sample do
        def handle_info({:row, _}, socket), do: {:noreply, reload(socket)}

        defp reload(socket) do
          # stream-reset-ok: position unknown: only the sort decides
          stream(socket, :items, rows(), reset: true)
        end
      end
      """

      code
      |> to_source_file()
      |> run_check(StreamResetPlacement,
        reach_from: [:handle_info],
        reach_exempt_reasons: ["position"]
      )
      |> refute_issues()

      code
      |> to_source_file()
      |> run_check(StreamResetPlacement,
        reach_from: [:handle_info],
        reach_exempt_reasons: ["unknown"]
      )
      |> assert_issue()
    end

    test "a marked reset not reached from handle_info stays silent with reach on" do
      """
      defmodule Sample do
        def handle_info({:row, _}, socket), do: {:noreply, socket}
        def handle_event("toggle", _, socket), do: {:noreply, reload(socket)}

        defp reload(socket) do
          # stream-reset-ok: the list is short
          stream(socket, :items, rows(), reset: true)
        end
      end
      """
      |> to_source_file()
      |> run_check(StreamResetPlacement, reach_from: [:handle_info])
      |> refute_issues()
    end
  end
end
