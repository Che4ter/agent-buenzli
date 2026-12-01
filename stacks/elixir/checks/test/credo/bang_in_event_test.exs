defmodule PhoenixGuardrails.Credo.BangInEventTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.BangInEvent

  defp check(code, params \\ []),
    do: code |> to_source_file() |> run_check(BangInEvent, [placeholders: :allow] ++ params)

  test "Catalog.get_template_set! in handle_event is flagged" do
    """
    defmodule Sample do
      alias MyApp.Catalog

      def handle_event("open", %{"id" => id}, socket) do
        set = Catalog.get_template_set!(id)
        {:noreply, assign(socket, :set, set)}
      end
    end
    """
    |> check()
    |> assert_issue(fn issue ->
      assert issue.message =~ "MyApp.Catalog.get_template_set!"
      assert issue.line_no == 5
    end)
  end

  test "Actor.get_note! (web wrapper) in handle_event is flagged" do
    """
    defmodule Sample do
      alias MyAppWeb.Actor

      def handle_event("open", %{"id" => id}, socket) do
        {:noreply, assign(socket, :s, Actor.get_note!(socket.assigns.actor, id))}
      end
    end
    """
    |> check(wrapper_modules: ["MyAppWeb.Actor"])
    |> assert_issue(fn issue -> assert issue.message =~ "Actor.get_note!" end)
  end

  test "a bang reached through a private helper is flagged" do
    """
    defmodule Sample do
      alias MyApp.Projects

      def handle_event("open", %{"id" => id}, socket), do: {:noreply, load(socket, id)}

      defp load(socket, id), do: assign(socket, :s, Projects.fetch_project!(id))
    end
    """
    |> check()
    |> assert_issue()
  end

  test "{:ok, _} = Projects.delete_attachment(a) is flagged" do
    """
    defmodule Sample do
      alias MyApp.Projects

      def handle_event("drop", _params, socket) do
        {:ok, _} = Projects.delete_attachment(socket.assigns.attachment)
        {:noreply, socket}
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.message =~ "delete_attachment" end)
  end

  test ":ok = Notes.something_write(...) is flagged" do
    """
    defmodule Sample do
      alias MyApp.Notes

      def handle_event("go", _params, socket) do
        :ok = Notes.start_thing(socket.assigns.note)
        {:noreply, socket}
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "a bare {:ok, _} = write in a public function of a helper module is flagged" do
    """
    defmodule Helper.Crud do
      alias MyApp.Projects

      def delete_attachment(socket, attachment) do
        {:ok, _} = Projects.delete_attachment(attachment)
        socket
      end
    end
    """
    |> check(helper_modules: ["Helper.Crud"])
    |> assert_issue()
  end

  test "the same function in a module not in helper_modules is not flagged" do
    """
    defmodule Other.Crud do
      alias MyApp.Projects

      def delete_attachment(socket, attachment) do
        {:ok, _} = Projects.delete_attachment(attachment)
        socket
      end
    end
    """
    |> check(helper_modules: ["Helper.Crud"])
    |> refute_issues()
  end

  test "get_project! in mount or handle_params is not flagged" do
    """
    defmodule Sample do
      alias MyApp.Projects

      def mount(%{"id" => id}, _session, socket),
        do: {:ok, assign(socket, :s, Projects.get_project!(id))}

      def handle_params(%{"id" => id}, _uri, socket),
        do: {:noreply, assign(socket, :s, Projects.get_project!(id))}
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a non-context bang and a matched error tuple are not flagged" do
    """
    defmodule Sample do
      alias MyApp.Projects

      def handle_event("go", %{"m" => m}, socket) do
        key = Map.fetch!(m, "k")

        case Projects.update_thing(key) do
          {:ok, _} -> {:noreply, socket}
          {:error, _} -> {:noreply, socket}
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "bang-ok with a reason exempts, a bare bang-ok does not" do
    """
    defmodule Sample do
      alias MyApp.Catalog

      def handle_event("open", %{"id" => id}, socket) do
        # bang-ok: the id comes from a stream row this view just rendered
        set = Catalog.get_template_set!(id)
        {:noreply, assign(socket, :set, set)}
      end
    end
    """
    |> check()
    |> refute_issues()

    """
    defmodule Sample do
      alias MyApp.Catalog

      def handle_event("open", %{"id" => id}, socket) do
        # bang-ok:
        set = Catalog.get_template_set!(id)
        {:noreply, assign(socket, :set, set)}
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "{:ok, %Project{}} = Projects.update_x(...) is flagged" do
    """
    defmodule Sample do
      alias MyApp.Projects

      def handle_event("save", _params, socket) do
        {:ok, %MyApp.Projects.Project{}} = Projects.update_project(socket.assigns.s, %{})
        {:noreply, socket}
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "%{} = Notes.update_x(...) is flagged" do
    """
    defmodule Sample do
      alias MyApp.Notes

      def handle_event("save", _params, socket) do
        %{} = Notes.update_note(socket.assigns.s, %{})
        {:noreply, socket}
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "%Struct{} = Notes.update_x(...) is flagged" do
    """
    defmodule Sample do
      alias MyApp.Notes

      def handle_event("save", _params, socket) do
        %MyApp.Notes.Note{} = Notes.update_note(socket.assigns.s, %{})
        {:noreply, socket}
      end
    end
    """
    |> check()
    |> assert_issue()
  end
end
