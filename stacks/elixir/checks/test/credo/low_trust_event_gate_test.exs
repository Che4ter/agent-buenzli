defmodule Buenzli.Credo.LowTrustEventGateTest do
  use Credo.Test.Case

  alias Buenzli.Credo.LowTrustEventGate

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

  defp mount(body, helpers \\ "") do
    check("""
    defmodule SampleAuth do
      import Phoenix.LiveView

      def on_mount(:guest, p, s, socket) do
        #{body}
      end

      #{helpers}
    end
    """)
  end

  @attach "attach_hook(socket, :g, :handle_event, &gate/3)"

  for {name, body} <- [
        {"a return with options", "{:cont, socket, layout: {MyAppWeb.Layouts, :guest}}"},
        {"an attach in one branch of an if before the return",
         "socket = if s[:x], do: #{@attach}, else: socket\n{:cont, socket}"},
        {"an attach in an if without else before the return",
         "if s[:x], do: #{@attach}\n{:cont, socket}"},
        {"an attach in one clause of a case before the return",
         "socket =\ncase s do\n%{x: 1} -> #{@attach}\n_ -> assign(socket, :invalid, true)\nend\n{:cont, socket}"},
        {"an attach in one branch inside the returned tuple",
         "{:cont, if(s[:x], do: #{@attach}, else: socket)}"},
        {"an attach on a connected socket and another condition",
         "socket = if connected?(socket) and s[:x], do: #{@attach}, else: socket\n{:cont, socket}"},
        {"an attach on a socket that is not connected",
         "socket = if connected?(socket), do: socket, else: #{@attach}\n{:cont, socket}"},
        {"an attach for another event",
         "{:cont, attach_hook(socket, :g, :handle_params, &gate/3)}"}
      ] do
    test "flags #{name}" do
      unquote(body) |> mount() |> assert_issue()
    end
  end

  test "flags a helper that attaches in one clause only" do
    "{:cont, gated(socket, s)}"
    |> mount("""
    defp gated(socket, nil), do: socket
    defp gated(socket, _s), do: #{@attach}
    """)
    |> assert_issue()
  end

  for {name, body} <- [
        {"a return with options behind the hook",
         "socket = #{@attach}\n{:cont, socket, layout: {MyAppWeb.Layouts, :guest}}"},
        {"an attach in both branches",
         "socket = if s[:x], do: #{@attach}, else: #{@attach}\n{:cont, socket}"},
        {"an attach through then",
         "{:cont, socket |> assign(:x, 1) |> then(&attach_hook(&1, :g, :handle_event, fn _, _, s -> {:cont, s} end))}"},
        {"a hook whose own function continues",
         "{:cont, attach_hook(socket, :g, :handle_event, fn _, _, s -> {:cont, s} end)}"},
        {"a cont inside reduce_while behind the hook",
         "socket = #{@attach}\nEnum.reduce_while(s, 0, fn _, n -> {:cont, n} end)\n{:cont, socket}"},
        {"an attach on a connected socket only",
         "socket = if connected?(socket), do: #{@attach}, else: assign(socket, :x, 1)\n{:cont, socket}"},
        {"an attach on a connected socket only, by the module's name",
         "if Phoenix.LiveView.connected?(socket), do: {:cont, #{@attach}}, else: {:cont, socket}"},
        {"a halt with options", "{:halt, redirect(socket, to: \"/\")}"}
      ] do
    test "accepts #{name}" do
      unquote(body) |> mount() |> refute_issues()
    end
  end
end
