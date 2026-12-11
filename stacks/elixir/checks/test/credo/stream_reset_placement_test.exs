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

  test "a marked reset reached from another callback: the way out with reach_exempt_reasons: []" do
    """
    defmodule Sample do
      def handle_event("toggle", _, socket), do: {:noreply, reload(socket)}

      defp reload(socket) do
        # stream-reset-ok: the list is short
        stream(socket, :items, rows(), reset: true)
      end
    end
    """
    |> to_source_file()
    |> run_check(StreamResetPlacement, reach_from: [:handle_event])
    |> assert_issue(fn issue ->
      assert issue.message =~ "in reload is reached from handle_event: a ping must not drop"

      assert issue.message =~
               "(or set reach_exempt_reasons: and mark it with one of those reasons, or narrow reach_from:)."

      refute issue.message =~ "PUB-06"
    end)
  end

  describe "reach_from with handle_info names PUB-06" do
    @pub06 "a reset on a broadcast path re-sends the window on every message; coalesce first (PUB-06)"

    test "a marked reset reached from handle_info names PUB-06" do
      @reached
      |> to_source_file()
      |> run_check(StreamResetPlacement,
        reach_from: [:handle_info],
        reach_exempt_reasons: ["position unknown:"]
      )
      |> assert_issue(fn issue ->
        assert issue.message =~ "in reload is reached from handle_info"
        assert issue.message =~ @pub06
        assert issue.message =~ "give the marker a reason from reach_exempt_reasons"
      end)
    end

    test "with reach_exempt_reasons: [] the way out names the params, not a marker" do
      unmarked = """
      defmodule Sample do
        def handle_info(:tick, socket), do: {:noreply, stream(socket, :rows, rows(), reset: true)}
      end
      """

      for code <- [@reached, unmarked] do
        code
        |> to_source_file()
        |> run_check(StreamResetPlacement, reach_from: [:handle_info])
        |> assert_issue(fn issue ->
          assert issue.message =~ @pub06

          assert issue.message =~
                   "set reach_exempt_reasons: and mark it with one of those reasons, or narrow reach_from:"

          refute issue.message =~ "a reason from reach_exempt_reasons"
        end)
      end

      unmarked
      |> to_source_file()
      |> run_check(StreamResetPlacement, reach_from: [:handle_info], reach_exempt_reasons: ["x:"])
      |> assert_issue(fn issue ->
        assert issue.message =~
                 "`# stream-reset-ok: <reason>` with a reason from reach_exempt_reasons"
      end)
    end

    test "a reset reached from both handle_info and handle_cast names PUB-06" do
      """
      defmodule Sample do
        def handle_info({:row, _}, socket), do: {:noreply, reload(socket)}
        def handle_cast({:row, _}, socket), do: {:noreply, reload(socket)}

        defp reload(socket) do
          # stream-reset-ok: the list is short
          stream(socket, :items, rows(), reset: true)
        end
      end
      """
      |> to_source_file()
      |> run_check(StreamResetPlacement, reach_from: [:handle_info, :handle_cast])
      |> assert_issue(fn issue ->
        assert issue.message =~ "in reload is reached from handle_info"
        assert issue.message =~ @pub06
      end)
    end

    test "an unmarked reset in or below handle_info names PUB-06 with reach on" do
      """
      defmodule Sample do
        def handle_info(:tick, socket), do: {:noreply, stream(socket, :rows, rows(), reset: true)}
        def handle_info({:row, _}, socket), do: {:noreply, reload(socket)}
        defp reload(socket), do: stream(socket, :items, rows(), reset: true)
      end
      """
      |> to_source_file()
      |> run_check(StreamResetPlacement, reach_from: [:handle_info])
      |> assert_issues(fn issues ->
        assert length(issues) == 2
        assert Enum.all?(issues, &(&1.message =~ @pub06))
      end)
    end

    test "default params: an unmarked reset in handle_info keeps the plain message" do
      """
      defmodule Sample do
        def handle_info(:tick, socket), do: {:noreply, stream(socket, :rows, rows(), reset: true)}
      end
      """
      |> check()
      |> assert_issue(fn issue ->
        refute issue.message =~ "PUB-06"
        assert issue.message =~ "re-insert or delete the changed row"
      end)
    end

    test "a reset reached only from another reach_from function does not name PUB-06" do
      code = """
      defmodule Sample do
        def handle_info({:row, _}, socket), do: {:noreply, socket}
        def handle_cast({:row, _}, socket), do: {:noreply, reload(socket)}

        defp reload(socket) do
          # stream-reset-ok: the list is short
          stream(socket, :items, rows(), reset: true)
        end
      end
      """

      for from <- [[:handle_cast], [:handle_info, :handle_cast]] do
        code
        |> to_source_file()
        |> run_check(StreamResetPlacement, reach_from: from)
        |> assert_issue(fn issue ->
          refute issue.message =~ "PUB-06"
          assert issue.message =~ "is reached from"
        end)
      end
    end

    test "an unmarked reset in an allowed function stays silent with reach on" do
      """
      defmodule Sample do
        def handle_info({:filter, f}, socket), do: {:noreply, apply_filter(socket, f)}
        defp apply_filter(socket, f), do: stream(socket, :items, rows(f), reset: true)
      end
      """
      |> to_source_file()
      |> run_check(StreamResetPlacement, reach_from: [:handle_info])
      |> refute_issues()
    end
  end
end
