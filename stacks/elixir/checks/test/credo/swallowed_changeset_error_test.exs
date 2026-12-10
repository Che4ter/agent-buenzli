defmodule Buenzli.Credo.SwallowedChangesetErrorTest do
  use Credo.Test.Case

  alias Buenzli.Credo.OneWritePerEvent
  alias Buenzli.Credo.SwallowedChangesetError

  defp check(code),
    do: code |> to_source_file() |> run_check(SwallowedChangesetError, placeholders: :allow)

  test "flags {:error, _} on a write in a module with a form" do
    """
    defmodule Sample do
      alias MyApp.Projects

      def mount(_, _, socket), do: {:ok, assign(socket, :form, to_form(%{}))}

      def handle_event("save", params, socket) do
        case Projects.update_project(socket.assigns.project, params) do
          {:ok, _} -> {:noreply, socket}
          {:error, _reason} -> {:noreply, put_flash(socket, :error, "Check the values.")}
        end
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 7 end)
  end

  test "flags a with step that writes and an else without a changeset clause" do
    """
    defmodule Sample do
      alias MyApp.Projects
      def form(cs), do: to_form(cs)

      def handle_event("save", params, socket) do
        with {:ok, s} <- Projects.create_project(params) do
          {:ok, s}
        else
          {:error, reason} -> {:error, reason}
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "accepts an explicit changeset clause, a module without a form, and a marker" do
    """
    defmodule Sample do
      alias MyApp.Projects
      alias Ecto.Changeset
      def form(cs), do: to_form(cs)

      def handle_event("save", params, _socket) do
        case Projects.update_project(params) do
          {:ok, s} -> s
          {:error, %Changeset{} = cs} -> form(cs)
          {:error, _other} -> :error
        end
      end

      def handle_event("submit", params, _socket) do
        # changeset-ok: delete_link returns :not_found only
        case Projects.delete_link(params) do
          {:ok, s} -> s
          {:error, _} -> :error
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "accepts a changeset variable handed to to_form, and writes outside handle_event" do
    """
    defmodule Sample do
      alias MyApp.Accounts

      def mount(%{"token" => token}, _session, socket) do
        case Accounts.update_email(token) do
          {:ok, _} -> {:ok, socket}
          {:error, _} -> {:ok, socket}
        end
      end

      def handle_event("save", params, socket) do
        case Accounts.update_profile(params) do
          {:ok, _} -> {:noreply, socket}
          {:error, changeset} -> {:noreply, assign(socket, :form, to_form(changeset))}
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a toggle or delete button is not a form submit; a phx-submit event is" do
    ~S'''
    defmodule Sample do
      alias MyApp.Projects
      def form(cs), do: to_form(cs)

      def render(assigns), do: ~H'<.form for={@form} phx-submit="rename"></.form>'

      def handle_event("toggle_starter", %{"key" => key}, socket) do
        with {:ok, _} <- Projects.update_item(key, %{starter: true}) do
          {:noreply, socket}
        else
          {:error, _reason} -> {:noreply, socket}
        end
      end

      def handle_event("rename", params, socket) do
        case Projects.update_item(params) do
          {:ok, _} -> {:noreply, socket}
          {:error, _reason} -> {:noreply, socket}
        end
      end
    end
    '''
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 16 end)
  end

  test "a write bound to a variable (result = case ... end; case result) is followed" do
    """
    defmodule Sample do
      alias MyApp.Catalog

      def render(assigns), do: ~H"<form phx-submit='save'></form>"

      def handle_event("save", params, socket) do
        result =
          case socket.assigns.page do
            nil -> Catalog.create_notes_page(socket.assigns.scope, params)
            page -> Catalog.update_notes_page(socket.assigns.scope, page, params)
          end

        case result do
          {:ok, _page} -> {:noreply, socket}
          {:error, _} -> {:noreply, put_flash(socket, :error, "No.")}
        end
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 13 end)
  end

  test "a variable bound to a non-write is not a write" do
    """
    defmodule Sample do
      def render(assigns), do: ~H"<form phx-submit='save'></form>"

      def handle_event("save", params, socket) do
        result = validate(params)

        case result do
          {:ok, _} -> {:noreply, socket}
          {:error, _} -> {:noreply, socket}
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a write through a pluggable store counts" do
    """
    defmodule Sample do
      def form(cs), do: to_form(cs)

      def handle_event("save", params, socket) do
        a = socket.assigns

        with {:ok, _slide} <- a.store.save(a.scope, a.slide, params, %{}) do
          {:noreply, socket}
        else
          {:error, _reason} -> {:noreply, socket}
        end
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.trigger == "store.save" end)
  end

  describe "helpers, depth and the widened gate" do
    test "a bare {:error, _} in a local helper two calls below the submit is flagged" do
      """
      defmodule Sample do
        alias MyApp.Catalog

        def handle_event("save", params, socket), do: {:noreply, write(socket, params)}

        defp write(socket, params), do: do_write(socket, params)

        defp do_write(socket, params) do
          case Catalog.update_x(socket.assigns.x, params) do
            {:ok, _} -> socket
            {:error, _} -> put_flash(socket, :error, "no")
          end
        end

        def form(cs), do: to_form(cs)
      end
      """
      |> check()
      |> assert_issue(fn issue -> assert issue.line_no == 9 end)
    end

    test "a helper that passes the changeset to to_form is clean" do
      """
      defmodule Sample do
        alias MyApp.Catalog

        def handle_event("save", params, socket), do: {:noreply, write(socket, params)}

        defp write(socket, params) do
          case Catalog.update_x(socket.assigns.x, params) do
            {:ok, _} -> socket
            {:error, cs} -> assign(socket, :form, to_form(cs, action: :validate))
          end
        end
      end
      """
      |> check()
      |> refute_issues()
    end

    test "depth: 1 does not follow the helper" do
      """
      defmodule Sample do
        alias MyApp.Catalog

        def handle_event("save", params, socket), do: {:noreply, write(socket, params)}

        defp write(socket, params), do: do_write(socket, params)

        defp do_write(socket, params) do
          case Catalog.update_x(socket.assigns.x, params) do
            {:ok, _} -> socket
            {:error, _} -> put_flash(socket, :error, "no")
          end
        end

        def form(cs), do: to_form(cs)
      end
      """
      |> to_source_file()
      |> run_check(SwallowedChangesetError, placeholders: :allow, depth: 1)
      |> refute_issues()
    end

    test "a module without to_form but with a phx-submit whose save helper has a bare {:error, _} is flagged" do
      ~S'''
      defmodule Sample do
        alias MyApp.Catalog

        def render(assigns), do: ~H"<form phx-submit='rename'></form>"

        def handle_event("rename", params, socket), do: {:noreply, save(socket, params)}

        defp save(socket, params) do
          case Catalog.update_x(socket.assigns.x, params) do
            {:ok, _} -> socket
            {:error, _} -> put_flash(socket, :error, "no")
          end
        end
      end
      '''
      |> check()
      |> assert_issue(fn issue -> assert issue.line_no == 9 end)
    end

    test "a module without to_form but with a raw <form> whose save helper has a bare {:error, _} is flagged" do
      ~S'''
      defmodule Sample do
        alias MyApp.Catalog

        def render(assigns), do: ~H"<form id='f'></form>"

        def handle_event("save", params, socket) do
          case Catalog.update_x(socket.assigns.x, params) do
            {:ok, _} -> {:noreply, socket}
            {:error, _} -> {:noreply, put_flash(socket, :error, "no")}
          end
        end
      end
      '''
      |> check()
      |> assert_issue(fn issue -> assert issue.line_no == 7 end)
    end

    test "an event named save_role with no phx-submit in the file is a submit" do
      ~S'''
      defmodule Sample do
        alias MyApp.Catalog

        def render(assigns), do: ~H"<form id='f'></form>"

        def handle_event("save_role", params, socket) do
          case Catalog.update_role(params) do
            {:ok, _} -> {:noreply, socket}
            {:error, _} -> {:noreply, socket}
          end
        end
      end
      '''
      |> check()
      |> assert_issue(fn issue -> assert issue.line_no == 7 end)
    end

    test "a module with none of to_form, phx-submit or <form is not checked" do
      """
      defmodule Sample do
        alias MyApp.Catalog

        def handle_event("save", params, socket) do
          case Catalog.update_x(params) do
            {:ok, _} -> {:noreply, socket}
            {:error, _} -> {:noreply, socket}
          end
        end
      end
      """
      |> check()
      |> refute_issues()
    end
  end

  test "the write prefix defaults of the checks agree" do
    assert SwallowedChangesetError.param_defaults()[:write_prefixes] ==
             OneWritePerEvent.param_defaults()[:write_prefixes]
  end

  describe "stale_calls (opt-in)" do
    @stale """
    defmodule Sample do
      alias MyApp.Projects

      def mount(_, _, socket), do: {:ok, assign(socket, :form, to_form(%{}))}

      def handle_event("save", params, socket) do
        case Projects.update_item(socket.assigns.item, params) do
          {:ok, _} -> {:noreply, socket}
          {:error, %Ecto.Changeset{} = cs} -> {:noreply, assign(socket, :form, to_form(cs))}
        end
      end

      def handle_event("save_wrapped", params, socket) do
        case Stale.to_not_found(Projects.update_item(socket.assigns.item, params)) do
          {:ok, _} -> {:noreply, socket}
          {:error, %Ecto.Changeset{} = cs} -> {:noreply, assign(socket, :form, to_form(cs))}
          {:error, :not_found} -> {:noreply, socket}
        end
      end

      def handle_event("save_marked", params, socket) do
        # stale-ok: an item is never deleted while its editor is open
        case Projects.update_item(socket.assigns.item, params) do
          {:ok, _} -> {:noreply, socket}
          {:error, %Ecto.Changeset{} = cs} -> {:noreply, assign(socket, :form, to_form(cs))}
        end
      end
    end
    """

    test "is off by default" do
      @stale |> check() |> refute_issues()
    end

    test "flags a changeset clause on a stale-prone write that is not wrapped" do
      @stale
      |> to_source_file()
      |> run_check(SwallowedChangesetError,
        placeholders: :allow,
        stale_calls: [{MyApp.Projects, :update_item}],
        stale_wrapper: "Stale.to_not_found/1"
      )
      |> assert_issue(fn issue ->
        assert issue.line_no == 7
        assert issue.message =~ "Stale.to_not_found/1"
      end)
    end
  end
end
