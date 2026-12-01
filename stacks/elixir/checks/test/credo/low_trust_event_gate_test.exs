defmodule PhoenixGuardrails.Credo.LowTrustEventGateTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.LowTrustEventGate

  defp check(code), do: code |> to_source_file() |> run_check(LowTrustEventGate)

  test "flags an invalid-link branch that continues without the hook" do
    """
    defmodule SampleAuth do
      alias Phoenix.LiveView

      def on_mount(:mount_link, params, _session, socket) do
        with {:ok, link} <- lookup(params["token"]) do
          {:cont, mount_valid(socket, link)}
        else
          _invalid -> {:cont, invalid(socket)}
        end
      end

      defp mount_valid(socket, link), do: socket |> assign(link: link) |> recheck_on_events()
      defp recheck_on_events(socket), do: LiveView.attach_hook(socket, :recheck, :handle_event, &recheck/3)
      defp invalid(socket), do: assign(socket, invalid: true)
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 4 end)
  end

  test "accepts hooks on every branch, an attach before the branch, and halts" do
    """
    defmodule SampleAuth do
      alias Phoenix.LiveView

      def on_mount(:require_actor, _params, session, socket) do
        socket = LiveView.attach_hook(socket, :gate, :handle_event, &gate/3)

        case session["actor"] do
          nil -> {:halt, LiveView.redirect(socket, to: "/")}
          actor -> {:cont, assign(socket, :actor, actor)}
        end
      end

      def on_mount(:mount_link, params, _session, socket) do
        if params["ok"] do
          {:cont, socket |> assign(:ok, true) |> attach_hook(:g, :handle_event, &gate/3)}
        else
          {:halt, socket}
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "honours event-gate-ok on a mount that only assigns" do
    """
    defmodule SampleAuth do
      # event-gate-ok: assigns only; every live route also mounts :require_actor
      def on_mount(:assign_actor, _params, session, socket),
        do: {:cont, assign(socket, :actor, session["actor"])}
    end
    """
    |> check()
    |> refute_issues()
  end

  test "an optional-identity mount_current_* is not flagged; a required mount still is" do
    """
    defmodule SampleAuth do
      def on_mount(:mount_current_guest, _params, session, socket) do
        {:cont, mount_current_guest(socket, session)}
      end

      def on_mount(:require_guest, _params, session, socket) do
        {:cont, assign(socket, :p, session["p"])}
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 6 end)
  end
end
