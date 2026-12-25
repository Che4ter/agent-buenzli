defmodule Buenzli.Credo.UnmarkedSelfTimerTest do
  use Credo.Test.Case

  alias Buenzli.Credo.UnmarkedSelfTimer

  defp check(code), do: code |> to_source_file() |> run_check(UnmarkedSelfTimer)

  test "flags a self send_after in a helper even when the module has a tick-ok elsewhere" do
    """
    defmodule Sample do
      # tick-ok: countdown display
      def tick(socket), do: Process.send_after(self(), :tick, 1000) && socket

      def schedule_retry(socket) do
        Process.send_after(self(), :retry_after_outage, 2000)
        socket
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 6 end)
  end

  test "flags send_update_after, bare and qualified, and takes its marker" do
    """
    defmodule Sample do
      def a(socket), do: send_update_after(Panel, [id: "p"], 500) && socket
      def b(socket), do: Phoenix.LiveView.send_update_after(Panel, [id: "p"], 500) && socket

      def c(socket) do
        # expiry-ok: hides the notice after its display time
        send_update_after(Panel, [id: "p", hide: true], 5000)
        socket
      end
    end
    """
    |> check()
    |> assert_issues(fn issues ->
      assert Enum.map(issues, & &1.line_no) |> Enum.sort() == [2, 3]
    end)
  end

  test "flags :timer.send_interval and a piped self()" do
    """
    defmodule Sample do
      def a, do: :timer.send_interval(1000, :poll)
      def b, do: self() |> Process.send_after(:poll, 10)
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 2 end)
  end

  # one row per arming form, and one per side of the send_update_after arities
  for {call, flagged?} <- [
        {"Process.send_after(self(), :a, 1)", true},
        {":timer.send_interval(1, :a)", true},
        {":timer.send_after(1, :a)", true},
        {":timer.apply_interval(1, M, :f, [])", true},
        {":timer.apply_after(1, M, :f, [])", true},
        {"Phoenix.LiveView.send_update_after(Panel, [id: 1], 1)", true},
        {"send_update_after(Panel, [id: 1])", false},
        {"send_update_after(Panel, [id: 1], 1)", true},
        {"send_update_after(self(), Panel, [id: 1], 1)", true},
        {"send_update_after(self(), Panel, [id: 1], 1, :extra)", false}
      ] do
    test "#{call} flagged: #{flagged?}" do
      issues =
        "defmodule Sample do\n  def a, do: #{unquote(call)}\nend\n" |> check() |> List.wrap()

      assert length(issues) == if(unquote(flagged?), do: 1, else: 0)
    end
  end

  test "accepts debounce-ok and expiry-ok markers and sends to other pids" do
    """
    defmodule Sample do
      def a do
        # debounce-ok: coalesces a burst of roster changes
        Process.send_after(self(), :flush, 200)
      end

      def b, do: Process.send_after(self(), :expired, 5000) # expiry-ok: link lifetime
      def c(pid), do: Process.send_after(pid, :ping, 10)
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a reason above the function head covers the re-armed tick" do
    """
    defmodule SampleLive do
      @impl true
      # tick-ok: local clock display; re-derives from the socket's state
      def handle_info(:refresh_now, socket) do
        Process.send_after(self(), :refresh_now, 1_000)
        {:noreply, socket}
      end

      def handle_info(:other, socket) do
        Process.send_after(self(), :other, 1_000)
        {:noreply, socket}
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 10 end)
  end
end
