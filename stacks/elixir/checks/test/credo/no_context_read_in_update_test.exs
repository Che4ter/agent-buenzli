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

  describe "a callee that only computes" do
    @catalog """
    defmodule MyApp.Catalog do
      use Ecto.Schema
      import Ecto.Changeset

      def form_changeset(item), do: item |> cast(%{}, [:name]) |> validate_required([:name])
      def label(item), do: String.upcase(item.name)
      def load(id), do: MyApp.Repo.get(__MODULE__, id)
      def checked(item), do: unsafe_validate_unique(item, :name, MyApp.Repo)
    end
    """

    defp check_run(body) do
      component = """
      defmodule SampleSection do
        use MyAppWeb, :live_component
        alias MyApp.Catalog

        def update(assigns, socket) do
          {:ok, assign(socket, :value, #{body})}
        end
      end
      """

      [component, @catalog]
      |> to_source_files()
      |> run_check(NoContextReadInUpdate, placeholders: :allow)
    end

    test "a changeset builder and a pure helper are not flagged" do
      "{Catalog.form_changeset(assigns.item), Catalog.label(assigns.item)}"
      |> check_run()
      |> refute_issues()
    end

    test "a read and a changeset builder that asks the repo are flagged" do
      for body <- ["Catalog.load(assigns.id)", "Catalog.checked(assigns.item)"] do
        body |> check_run() |> assert_issue()
      end
    end
  end

  # `body` of an `update/2` in which `load(socket)` reads.
  defp check_branch(body) do
    """
    defmodule SampleSection do
      use MyAppWeb, :live_component
      alias MyApp.Catalog

      def update(assigns, socket) do
        #{body}
      end

      defp load(socket), do: assign(socket, :pages, Catalog.list_notes_pages())
    end
    """
    |> check()
  end

  describe "a read behind a condition on what changed" do
    for {what, body} <- [
          {"changed?/2",
           "if changed?(socket, :id), do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"Phoenix.Component.changed?/2",
           "if Phoenix.Component.changed?(socket, :id), do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"the new assign against the socket",
           "if socket.assigns[:id] != assigns.id, do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"the socket against a bound new assign",
           "id = assigns.id\n    if id == socket.assigns[:id], do: {:ok, socket}, else: {:ok, load(socket)}"},
          {"a value not yet on the socket",
           "if socket.assigns[:pages] == nil, do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"is_map_key/2 on the assigns",
           "if is_map_key(socket.assigns, :pages), do: {:ok, socket}, else: {:ok, load(socket)}"},
          {"not Map.has_key?/2 on the assigns",
           "if not Map.has_key?(socket.assigns, :pages), do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"a cond that leaves the socket when the key is there",
           "cond do\n      is_map_key(socket.assigns, :pages) -> {:ok, socket}\n      assigns.show? -> {:ok, load(socket)}\n      true -> {:ok, load(socket)}\n    end"},
          {"a change and something else",
           "if changed?(socket, :id) and assigns.show?, do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"something else and a change",
           "if assigns.show? && changed?(socket, :id), do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"changed?/2 of the socket's assigns",
           "if changed?(socket.assigns, :id), do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"a call that only looks like a sigil",
           "if socket.assigns[:key] == derive(<<\"v\">>, []), do: {:ok, socket}, else: {:ok, load(socket)}"},
          {"a remote call with the arguments of a sigil",
           "if socket.assigns[:key] == Keys.derive(<<\"v\">>, []), do: {:ok, socket}, else: {:ok, load(socket)}"},
          {"a list built with a new assign",
           "if socket.assigns[:ids] == [assigns.id], do: {:ok, socket}, else: {:ok, load(socket)}"},
          {"a negated new assign",
           "if socket.assigns[:offset] == -assigns.offset, do: {:ok, socket}, else: {:ok, load(socket)}"},
          {"a sigil built with a new assign",
           "if socket.assigns[:tabs] == ~w(\#{assigns.tab}), do: {:ok, socket}, else: {:ok, load(socket)}"},
          {"either of two changes",
           "if changed?(socket, :id) or changed?(socket, :rev), do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"assign_new/3 with a capture",
           "{:ok, assign_new(socket, :pages, &Catalog.list_notes_pages/0)}"}
        ] do
      test what do
        unquote(body) |> check_branch() |> refute_issues()
      end
    end
  end

  describe "a condition about anything else" do
    for {what, body} <- [
          {"a new assign", "if assigns.show?, do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"a mode on the socket",
           "if socket.assigns[:mode] == :edit, do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"a flag on the socket compared with a literal",
           "if true != socket.assigns[:dirty], do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"a cond that leaves the socket on another condition",
           "cond do\n      assigns.skip? -> {:ok, socket}\n      true -> {:ok, load(socket)}\n    end"},
          {"a cond clause before the one that leaves the socket",
           "cond do\n      assigns.show? -> {:ok, load(socket)}\n      is_map_key(socket.assigns, :pages) -> {:ok, socket}\n      true -> {:ok, socket}\n    end"},
          {"a number on the socket",
           "if socket.assigns[:page] == 1, do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"a text on the socket",
           "if socket.assigns[:tab] != \"all\", do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"Map.has_key?/2 on the new assigns",
           "if Map.has_key?(assigns, :show), do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"a cond whose guard clause gives something else back",
           "cond do\n      is_map_key(socket.assigns, :pages) -> :noop\n      true -> {:ok, load(socket)}\n    end"},
          {"a change or anything else",
           "if changed?(socket, :id) or assigns.show?, do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"is_map_key/2 on the new assigns",
           "if is_map_key(assigns, :show), do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"changed?/2 of something else",
           "if changed?(assigns.form, :id), do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"Phoenix.Component.changed?/2 of something else",
           "if Phoenix.Component.changed?(assigns.form, :id), do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"an empty list",
           "if socket.assigns.rows == [], do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"an empty map",
           "if socket.assigns.filter == %{}, do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"a tuple",
           "if socket.assigns.state == {:a, 1}, do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"a longer tuple",
           "if {:a, 1, nil} != socket.assigns.state, do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"a negative number",
           "if socket.assigns.offset == -1, do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"a word list",
           "if socket.assigns.tabs == ~w(a b), do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"a struct",
           "if socket.assigns.range == %Range{first: 1, last: 2, step: 1}, do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"a module name",
           "if socket.assigns.adapter == Catalog.Local, do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"the own module",
           "if socket.assigns.owner == __MODULE__, do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"a module attribute",
           "if socket.assigns[:mode] == @edit, do: {:ok, load(socket)}, else: {:ok, socket}"},
          {"a list of a module attribute",
           "if socket.assigns.modes == [@edit, :new], do: {:ok, load(socket)}, else: {:ok, socket}"}
        ] do
      test what do
        unquote(body) |> check_branch() |> assert_issue()
      end
    end

    test "takes the marker" do
      """
      # update-load-ok: the parent renders this once
          if assigns.show?, do: {:ok, load(socket)}, else: {:ok, socket}
      """
      |> check_branch()
      |> refute_issues()
    end
  end
end
