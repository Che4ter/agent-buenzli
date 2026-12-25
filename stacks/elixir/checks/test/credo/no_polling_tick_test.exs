defmodule Buenzli.Credo.NoPollingTickTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoPollingTick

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

  describe "alias-tagged messages" do
    test "{Mod, {:refresh_at, _}} arming {Mod, :tick} is a different message" do
      """
      defmodule Sample.Live do
        def handle_info({Board, {:refresh_at, _at}}, socket) do
          Process.send_after(self(), {Board, :tick}, 1000)
          {:noreply, socket}
        end
      end
      """
      |> to_source_file()
      |> run_check(NoPollingTick)
      |> refute_issues()
    end

    test "{Mod, :tick} re-sent from its own clause is flagged" do
      """
      defmodule Sample.Live do
        def handle_info({Board, :tick}, socket) do
          Process.send_after(self(), {Board, :tick}, 1000)
          {:noreply, socket}
        end
      end
      """
      |> to_source_file()
      |> run_check(NoPollingTick)
      |> assert_issue()
    end

    test "{Mod, {:tick, n}} re-sent with another payload is flagged" do
      """
      defmodule Sample.Live do
        def handle_info({Board, {:tick, n}}, socket) do
          Process.send_after(self(), {Board, {:tick, n + 1}}, 1000)
          {:noreply, socket}
        end
      end
      """
      |> to_source_file()
      |> run_check(NoPollingTick)
      |> assert_issue()
    end

    test "{ModA, :tick} and {ModB, :tick} are different messages" do
      """
      defmodule Sample.Live do
        def handle_info({Board.Clock, :tick}, socket) do
          Process.send_after(self(), {Board.Timer, :tick}, 1000)
          {:noreply, socket}
        end
      end
      """
      |> to_source_file()
      |> run_check(NoPollingTick)
      |> refute_issues()
    end

    test "a helper that sends another alias-tagged message is not flagged" do
      """
      defmodule Sample.Live do
        def handle_info({Board, {:refresh_at, _at}}, socket) do
          arm_tick()
          {:noreply, socket}
        end

        defp arm_tick, do: Process.send_after(self(), {Board, :tick}, 1000)
      end
      """
      |> to_source_file()
      |> run_check(NoPollingTick)
      |> refute_issues()
    end

    test "an aliased tag re-sent under its full name is flagged (aliases resolved)" do
      """
      defmodule MyApp.Live do
        alias MyApp.Board

        def handle_info({Board, :tick}, socket) do
          Process.send_after(self(), {MyApp.Board, :tick}, 1000)
          {:noreply, socket}
        end
      end
      """
      |> to_source_file()
      |> run_check(NoPollingTick)
      |> assert_issue()
    end

    test "{__MODULE__, :tick} and {Own.Module, :tick} are one message" do
      """
      defmodule MyApp.Live do
        def handle_info({__MODULE__, :tick}, socket) do
          Process.send_after(self(), {MyApp.Live, :tick}, 1000)
          {:noreply, socket}
        end
      end
      """
      |> to_source_file()
      |> run_check(NoPollingTick)
      |> assert_issue()
    end

    test "a variable second element in the clause head matches every message of its tag" do
      """
      defmodule Sample.Live do
        def handle_info({Board, msg}, socket) do
          Process.send_after(self(), {Board, :tick}, 1000)
          {:noreply, assign(socket, :last, msg)}
        end
      end
      """
      |> to_source_file()
      |> run_check(NoPollingTick)
      |> assert_issue()
    end

    test "a variable second element in the sent message matches the clause's tag" do
      """
      defmodule Sample.Live do
        def handle_info({Board, :tick}, socket) do
          Process.send_after(self(), {Board, socket.assigns.next}, 1000)
          {:noreply, socket}
        end
      end
      """
      |> to_source_file()
      |> run_check(NoPollingTick)
      |> assert_issue()
    end

    test "a variable second element under another tag is another message" do
      """
      defmodule Sample.Live do
        def handle_info({Board, msg}, socket) do
          Process.send_after(self(), {Clock, :tick}, 1000)
          {:noreply, assign(socket, :last, msg)}
        end
      end
      """
      |> to_source_file()
      |> run_check(NoPollingTick)
      |> refute_issues()
    end

    test "nested module tags are keyed on the nested head too" do
      code = fn sent ->
        """
        defmodule Sample.Live do
          def handle_info({Board, {Sub, :x}}, socket) do
            Process.send_after(self(), #{sent}, 1000)
            {:noreply, socket}
          end
        end
        """
      end

      code.("{Board, {Other, :y}}")
      |> to_source_file()
      |> run_check(NoPollingTick)
      |> refute_issues()

      code.("{Board, {Sub, :y}}")
      |> to_source_file()
      |> run_check(NoPollingTick)
      |> refute_issues()

      code.("{Board, {Sub, :x}}")
      |> to_source_file()
      |> run_check(NoPollingTick)
      |> assert_issue()
    end
  end

  test "flags the piped form, in the clause and in a helper" do
    for body <- [
          "self() |> Process.send_after(:tick, 1000)",
          "arm(socket)\n      end\n\n      defp arm(socket) do\n        self() |> Process.send_after(:tick, 1000)"
        ] do
      """
      defmodule Sample.Live do
        def handle_info(:tick, socket) do
          #{body}
        end
      end
      """
      |> to_source_file()
      |> run_check(NoPollingTick)
      |> assert_issue()
    end
  end
end
