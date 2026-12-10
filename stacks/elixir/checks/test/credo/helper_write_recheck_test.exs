defmodule Buenzli.Credo.HelperWriteRecheckTest do
  use Credo.Test.Case

  alias Buenzli.Credo.HelperWriteRecheck

  defp check(code),
    do: code |> to_source_file() |> run_check(HelperWriteRecheck, placeholders: :allow)

  test "flags a helper write without Actor.authorize" do
    """
    defmodule SampleDelegateLive do
      alias MyApp.Notes

      def handle_event("reply", %{"text" => text}, socket) do
        Notes.save_note(socket.assigns.note_id, text)
        {:noreply, socket}
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "accepts a write behind authorize, also through a local helper, and read-only events" do
    """
    defmodule SampleDelegateLive do
      alias MyApp.Notes
      alias MyAppWeb.Actor

      def handle_event("reply", params, socket), do: with_actor(socket, fn -> Notes.save_note(params) end)
      def handle_event("filter", params, socket), do: {:noreply, assign(socket, :filter, params)}

      defp with_actor(socket, fun) do
        case Actor.authorize(socket, :reply) do
          :ok -> fun.()
          error -> error
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "honours recheck-ok" do
    """
    defmodule SampleDelegateLive do
      alias MyApp.Notes
      # recheck-ok: the server re-checks the helper in this command
      def handle_event("close", _, socket), do: {:noreply, Notes.close_note(socket)}
    end
    """
    |> check()
    |> refute_issues()
  end

  test "keeps its own write_prefixes default, with claim and release" do
    prefixes = HelperWriteRecheck.param_defaults()[:write_prefixes]

    assert ~w(claim release) -- prefixes == []

    assert prefixes ==
             ~w(create update delete put set insert save reorder pick leave mark copy duplicate move add remove replace attach fire send reply close claim release)
  end
end
