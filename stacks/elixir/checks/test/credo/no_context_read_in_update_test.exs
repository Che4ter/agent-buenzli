defmodule Buenzli.Credo.NoContextReadInUpdateTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoContextReadInUpdate

  defp check(code),
    do: code |> to_source_file() |> run_check(NoContextReadInUpdate, placeholders: :allow)

  test "flags a context read in update/2 of a live_component" do
    """
    defmodule SampleSection do
      use MyAppWeb, :live_component
      alias MyApp.Catalog

      def update(assigns, socket) do
        {:ok, socket |> assign(assigns) |> assign(:settings, Catalog.settings())}
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "accepts reads inside assign_new functions and non-component modules" do
    """
    defmodule SampleSection do
      use MyAppWeb, :live_component
      alias MyApp.Catalog

      def update(assigns, socket) do
        {:ok, socket |> assign(assigns) |> assign_new(:settings, fn -> Catalog.settings() end)}
      end
    end

    defmodule SampleLive do
      use MyAppWeb, :live_view
      alias MyApp.Catalog
      def update(assigns, socket), do: {:ok, assign(socket, :s, Catalog.settings())}
    end
    """
    |> check()
    |> refute_issues()
  end

  test "honours update-load-ok and the allow list" do
    """
    defmodule SampleSection do
      use MyAppWeb, :live_component
      alias MyApp.Catalog
      alias MyApp.Projects.PlannedTime

      def update(assigns, socket) do
        # update-load-ok: only when the item id changes, guarded above
        socket = assign(socket, :pages, Catalog.list_notes_pages(assigns.id))
        {:ok, assign(socket, :clock, PlannedTime.clock(assigns.at))}
      end
    end
    """
    |> to_source_file()
    |> run_check(NoContextReadInUpdate,
      placeholders: :allow,
      allow: ["MyApp.Projects.PlannedTime.*"]
    )
    |> refute_issues()
  end

  defp check_guarded(code) do
    code
    |> to_source_file()
    |> run_check(NoContextReadInUpdate,
      placeholders: :allow,
      guards: ["MyAppWeb.CatalogLive.RevReload.*"]
    )
  end

  test "one issue per call site, not per callee" do
    """
    defmodule SampleSection do
      use MyAppWeb, :live_component
      alias MyApp.Projects.ReviewThreads

      def update(assigns, socket), do: {:ok, socket |> assign(assigns) |> load()}

      defp load(socket) do
        assign(socket,
          threads: ReviewThreads.for_item(socket.assigns.item),
          name: ReviewThreads.kind_name(socket.assigns.kind)
        )
      end
    end
    """
    |> check()
    |> assert_issue(fn issue ->
      assert issue.line_no == 5
      assert issue.message =~ "for_item"
      assert issue.message =~ "kind_name"
    end)
  end

  test "a load-once helper's capture is not followed" do
    """
    defmodule SampleTab do
      use MyAppWeb, :live_component
      alias MyApp.Catalog
      alias MyAppWeb.CatalogLive.RevReload

      def update(assigns, socket) do
        {:ok, socket |> assign(Map.take(assigns, [:scope])) |> RevReload.refresh(assigns, &load/1)}
      end

      def update_summary(assigns, socket), do: reload_if_changed(socket, assigns)

      defp reload_if_changed(socket, assigns),
        do: RevReload.reload_if_changed(socket, assigns, & &1.assigns.editing, &load/1)

      defp load(socket), do: assign(socket, set: Catalog.standard_template_set())
    end
    """
    |> check_guarded()
    |> refute_issues()
  end

  test "a branch guarded by a key kept on the socket is not flagged; the unguarded one is" do
    """
    defmodule SampleEditor do
      use MyAppWeb, :live_component
      alias MyApp.Catalog
      alias MyApp.Projects

      def update(assigns, socket) do
        same_card? = socket.assigns[:loaded_card] == assigns.card

        socket =
          cond do
            not same_card? -> assign(socket, pages: Catalog.list_notes_pages())
            socket.assigns[:dirty] -> socket
            true -> assign(socket, pages: Catalog.list_notes_pages())
          end

        socket =
          if socket.assigns[:review_key] == assigns.key,
            do: socket,
            else: assign(socket, links: Projects.list_links(assigns.key))

        socket =
          if socket.assigns[:loaded],
            do: socket,
            else: assign(socket, points: Catalog.settings(), loaded: true)

        {:ok, assign(socket, files: Projects.list_item_files(assigns.card))}
      end
    end
    """
    |> check()
    |> assert_issues(fn issues ->
      assert Enum.map(issues, & &1.line_no) == [13, 26]
    end)
  end

  test "a local loader with an unchanged-socket clause is a guarded load" do
    """
    defmodule SampleNotes do
      use MyAppWeb, :live_component
      alias MyApp.Catalog

      def update(assigns, socket),
        do: {:ok, socket |> assign(card: assigns.card) |> load_pages(Map.get(assigns, :rev, 0))}

      defp load_pages(%{assigns: %{catalog_rev: rev}} = socket, rev), do: socket

      defp load_pages(socket, rev),
        do: assign(socket, catalog_rev: rev, pages: Catalog.list_notes_pages())
    end
    """
    |> check()
    |> refute_issues()
  end

  test "literal-key message clause is not reported" do
    """
    defmodule SampleSection do
      use MyAppWeb, :live_component
      alias MyApp.Catalog

      def update(%{refresh: true}, socket), do: {:ok, assign(socket, :s, Catalog.settings())}
      def update(%{event: {:added, id}}, socket), do: {:ok, assign(socket, :s, Catalog.get(id))}
      def update(assigns, socket), do: {:ok, assign(socket, assigns)}
    end
    """
    |> check()
    |> refute_issues()
  end

  test "catch-all update clause is reported" do
    """
    defmodule SampleSection do
      use MyAppWeb, :live_component
      alias MyApp.Catalog

      def update(%{refresh: true}, socket), do: {:ok, socket}

      def update(assigns, socket) do
        {:ok, socket |> assign(assigns) |> assign(:s, Catalog.settings())}
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "a clause that binds the whole assigns is still a parent-render clause" do
    """
    defmodule SampleSection do
      use MyAppWeb, :live_component
      alias MyApp.Catalog

      def update(%{case_id: id} = assigns, socket) do
        {:ok, socket |> assign(assigns) |> assign(:s, Catalog.get(id))}
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "a destructuring generic clause is reported" do
    """
    defmodule SampleSection do
      use MyAppWeb, :live_component
      alias MyApp.Catalog

      def update(%{id: id, user: user}, socket) do
        {:ok, assign(socket, :s, Catalog.list(id, user))}
      end
    end
    """
    |> check()
    |> assert_issue()
  end
end
