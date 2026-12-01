defmodule PhoenixGuardrails.Credo.NoPollingTickTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.NoPollingTick

  test "flags a self-rescheduling handle_info" do
    """
    defmodule Sample.Live do
      def handle_info(:tick, socket) do
        Process.send_after(self(), :tick, 1000)
        {:noreply, socket}
      end
    end
    """
    |> to_source_file()
    |> run_check(NoPollingTick)
    |> assert_issue()
  end

  test "flags a self-rescheduling tuple message and a private attach_hook handler" do
    """
    defmodule Sample.Hook do
      defp handle_info({:tick, _n}, socket) do
        Process.send_after(self(), {:tick, 2}, 1000)
        {:halt, socket}
      end
    end
    """
    |> to_source_file()
    |> run_check(NoPollingTick)
    |> assert_issue()
  end

  test "flags send_interval" do
    """
    defmodule Sample.Live do
      def mount(_p, _s, socket) do
        :timer.send_interval(1000, :tick)
        {:ok, socket}
      end
    end
    """
    |> to_source_file()
    |> run_check(NoPollingTick)
    |> assert_issue()
  end

  test "ignores a one-shot timer to another message" do
    """
    defmodule Sample.Live do
      def handle_info(:first, socket) do
        Process.send_after(self(), :second, 1000)
        {:noreply, socket}
      end
    end
    """
    |> to_source_file()
    |> run_check(NoPollingTick)
    |> refute_issues()
  end

  test "accepts a tick-ok comment" do
    """
    defmodule Sample.Live do
      # tick-ok: local clock display, re-derives from the socket
      def handle_info(:tick, socket) do
        Process.send_after(self(), :tick, 1000)
        {:noreply, socket}
      end
    end
    """
    |> to_source_file()
    |> run_check(NoPollingTick)
    |> refute_issues()
  end

  test "a tick-ok comment without a reason does not count" do
    """
    defmodule Sample.Live do
      # tick-ok:
      def handle_info(:tick, socket) do
        Process.send_after(self(), :tick, 1000)
        {:noreply, socket}
      end
    end
    """
    |> to_source_file()
    |> run_check(NoPollingTick)
    |> assert_issue()
  end

  test "accepts a tick-ok marker on the flagged line" do
    """
    defmodule Sample.Live do
      def mount(_p, _s, socket) do
        :timer.send_interval(1000, :tick) # tick-ok: local clock display
        {:ok, socket}
      end
    end
    """
    |> to_source_file()
    |> run_check(NoPollingTick)
    |> refute_issues()
  end

  test "accepts a tick-ok marker anywhere in the comment block above" do
    """
    defmodule Sample.Live do
      def mount(_p, _s, socket) do
        # tick-ok: local clock display
        # (re-derives the shown time from the socket)
        :timer.send_interval(1000, :tick)
        {:ok, socket}
      end
    end
    """
    |> to_source_file()
    |> run_check(NoPollingTick)
    |> refute_issues()
  end

  test "a tick-ok marker trailing the previous code line does not exempt the next timer" do
    """
    defmodule Sample.Live do
      def mount(_p, _s, socket) do
        :timer.send_interval(1000, :tick) # tick-ok: local clock display
        :timer.send_interval(5000, :poll)
        {:ok, socket}
      end
    end
    """
    |> to_source_file()
    |> run_check(NoPollingTick)
    |> assert_issue(fn issue -> assert issue.line_no == 4 end)
  end

  test "a second tick in a file with one exemption is flagged" do
    """
    defmodule Sample.Live do
      # tick-ok: local clock display
      def handle_info(:tick, socket) do
        Process.send_after(self(), :tick, 1000)
        {:noreply, socket}
      end

      def handle_info(:poll, socket) do
        Process.send_after(self(), :poll, 5000)
        {:noreply, socket}
      end
    end
    """
    |> to_source_file()
    |> run_check(NoPollingTick)
    |> assert_issue(fn issue -> assert issue.line_no == 8 end)
  end

  test "a resend through a helper is flagged" do
    """
    defmodule Sample.Live do
      def handle_info(:tick, socket) do
        schedule_tick()
        {:noreply, socket}
      end

      defp schedule_tick, do: Process.send_after(self(), :tick, 1000)
    end
    """
    |> to_source_file()
    |> run_check(NoPollingTick)
    |> assert_issue()
  end

  test "a helper that sends another message is not flagged" do
    """
    defmodule Sample.Live do
      def handle_info(:first, socket) do
        schedule_second()
        {:noreply, socket}
      end

      defp schedule_second, do: Process.send_after(self(), :second, 1000)
    end
    """
    |> to_source_file()
    |> run_check(NoPollingTick)
    |> refute_issues()
  end
end
