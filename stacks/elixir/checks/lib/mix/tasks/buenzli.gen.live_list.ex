defmodule Mix.Tasks.Buenzli.Gen.LiveList do
  @shortdoc "Generates a LiveView list shaped by the guardrail rules"
  @moduledoc """
  Generates a LiveView that shows a growing list as a stream, the shape the
  guardrail checks require:

    * rows only in the stream; the socket keeps the ids and their count (StreamRowsInAssigns)
    * `reset: true` only in `handle_params/3` (StreamResetPlacement)
    * subscribe in `mount/3` when connected; a broadcast re-inserts or deletes
      the one row from its payload, with no database read (NoReadInBroadcastHandler)
    * `render/1` only formats assigns (NoWorkInRender); a catch-all `handle_info/2` that ends
      in the project's shared helper (HandleInfoCatchAllViaHelper, OTP-17)

      mix buenzli.gen.live_list MyAppWeb.NoteLive.Index MyApp.Notes notes [--edit PATH] [--path DIR] [--singular NAME] [--helper Mod.fun]

  Arguments: the LiveView module, the context module and the plural list name. Writes
  `lib/my_app_web/live/note_live/index.ex` and
  `test/my_app_web/live/note_live/index_test.exs` below `--path` (default `.`). The singular
  name is the list name without its last `s`; `--singular` sets it (`access`, `entries`).

  The app is a Phoenix 1.8 app with a configured scope (`mix phx.gen.auth` writes one), and
  the route sits in a `live_session` that sets `current_scope` and requires the login. Both
  context calls take the scope (SEC-01, PUB-03), so the context must offer
  `list_<name>(scope)` and `subscribe_<name>(scope)`. The latter subscribes to a topic of that
  scope, on which the context's create, update and delete functions broadcast
  `{:created, row}`, `{:updated, row}` and `{:deleted, row}`: the functions and messages
  `mix phx.gen.live` writes. Never add a variant without the scope to make the view compile.
  For a filter from the URL, give `list_<name>` a second argument and pass the params.
  With a filtered `list_<name>` the view still inserts every broadcast row: filter in `handle_info/2`.
  The view trusts the payload: a project on the ping-reread module (PING-01) re-reads the row instead.

  `--edit PATH` (the list's own route, `/notes`) makes the rows editable in place, several at once.
  It writes a second module, `<LiveView>.Editor` in `index/editor.ex`: a LiveComponent per open
  row, the one owner of that row, the typed text and the version it was typed on. So opening a second
  row, a colleague's save or a deleted row never takes a typed text away or writes it into
  another row, and the first save after somebody else's is refused and says so (LV-22, LV-44). The
  open rows stand in the URL (LV-26): after a lost connection their editors are drawn again and the
  browser fills in the text. The text of a row that was deleted while the connection was down is lost,
  and the page says so. PATH has no parameter: for `/orgs/:org_id/notes` generate with `/notes` and
  write the real path into `patch_open/2`. `title` stands for the fields of your schema, in the list,
  the editor and the tests. The context then also needs `get_<singular>!(scope, id)`,
  `change_<singular>(scope, row, attrs)` and `update_<singular>(scope, row, attrs)`, and the version
  the task prints, as for `mix buenzli.gen.form`.

  `--helper` names the shared function `fun(message, socket)` that logs an unhandled message
  and returns `{:noreply, socket}` (default `<App>.Messages.ignore`, the app being the first
  segment of the context module; the same module and function as the `helper:` param of
  HandleInfoCatchAllViaHelper). The generator writes no private copy of it.

  The web namespace (`MyAppWeb`) is the first segment of the LiveView module (`use <Web>,
  :live_view`, `<Web>.ConnCase`). Bad arguments print the usage and exit 2.
  """
  use Mix.Task

  import Mix.Generator

  @usage "mix buenzli.gen.live_list AppWeb.SomeLive.Index App.Context names [--edit PATH] [--path DIR] [--singular NAME] [--helper Mod.fun]"

  alias Mix.Tasks.Buenzli.Gen.Common

  @impl Mix.Task
  def run(args) do
    {opts, [module, context, name]} =
      Common.parse(
        args,
        [edit: :string, path: :string, singular: :string, helper: :string],
        [:view, :module, :name],
        @usage
      )

    singular = opts[:singular] || String.replace_suffix(name, "s", "")

    binding = [
      module: module,
      context: context,
      alias: Common.last(context),
      name: name,
      singular: singular,
      helper: opts[:helper] || Common.prefix(context) <> ".Messages.ignore",
      web: Common.prefix(module),
      edit: opts[:edit]
    ]

    root = opts[:path] || "."

    Common.create(Common.live_path(root, module), live_list_template(binding))
    Common.create(Common.live_test_path(root, module), live_list_test_template(binding))

    if opts[:edit] do
      Common.create(Common.live_path(root, module <> ".Editor"), editor_template(binding))
      Mix.shell().info(Common.version_steps(context, singular))
    end

    Mix.shell().info(Common.helper_steps(binding[:helper]))
  end

  embed_template(:live_list, """
  defmodule <%= @module %> do
    @moduledoc "Lists <%= @name %> as a stream (generated by `mix buenzli.gen.live_list`)."
    use <%= @web %>, :live_view

  <%= Common.aliases([@context | List.wrap(@edit && "__MODULE__.Editor")]) %>

    @impl true
    def mount(_params, _session, socket) do
      if connected?(socket), do: <%= @alias %>.subscribe_<%= @name %>(socket.assigns.current_scope)

      {:ok, socket |> assign_ids(MapSet.new()) |> <%= if @edit do %>assign(:open, MapSet.new()) |> <% end %>stream(:<%= @name %>, [])}
    end
  <%= if @edit do %>
    # The open rows stand in the URL: after a reconnect their editors are drawn again and the browser
    # fills in the text. No `reset: true`: a row that was deleted stays until its editor is closed.
    # With a filter: its own patch carries the open rows (`Map.put(socket.assigns.params, "q", q)`), and
    # `rows` is what it finds and each row that `edit` names, else the editors go and the text with them.
    @impl true
    def handle_params(params, _uri, socket) do
      rows = <%= @alias %>.list_<%= @name %>(socket.assigns.current_scope)
      ids = MapSet.new(rows, & &1.id)
      asked = List.wrap(params["edit"])
      open = ids |> MapSet.union(socket.assigns.open) |> MapSet.filter(&(to_string(&1) in asked))
      lost? = asked -- Enum.map(open, &to_string/1) != []

      {:noreply,
       socket
       |> assign_ids(ids)
       |> assign(open: open, params: Map.put(params, "edit", MapSet.to_list(open)))
       |> tell_lost(lost?)
       |> stream(:<%= @name %>, rows)}
    end

    # Deleted while the connection was down: no row is left to draw the editor in.
    defp tell_lost(socket, false), do: socket

    defp tell_lost(socket, true) do
      put_flash(
        socket,
        :error,
        gettext("An entry you had open is not here any more. What you typed there is not saved.")
      )
    end

    @impl true
    def handle_event("edit", %{"id" => id}, socket) do
      {:noreply, patch_open(socket, MapSet.put(socket.assigns.open, id))}
    end

    @impl true
    def handle_info({Editor, :closed, row, gone?}, socket) do
      socket = if gone?, do: drop(socket, row), else: socket

      {:noreply, patch_open(socket, MapSet.delete(socket.assigns.open, row.id))}
    end
  <% else %>
    @impl true
    def handle_params(_params, _uri, socket) do
      rows = <%= @alias %>.list_<%= @name %>(socket.assigns.current_scope)

      {:noreply,
       socket
       |> assign_ids(MapSet.new(rows, & &1.id))
       |> stream(:<%= @name %>, rows, reset: true)}
    end

    @impl true<% end %>
    def handle_info({type, row}, socket) when type in [:created, :updated] do
      {:noreply,
       socket
       |> assign_ids(MapSet.put(socket.assigns.<%= @singular %>_ids, row.id))
       |> stream_insert(:<%= @name %>, row)}
    end

    def handle_info({:deleted, row}, socket) do
  <%= if @edit do %>    socket = assign_ids(socket, MapSet.delete(socket.assigns.<%= @singular %>_ids, row.id))

      if row.id in socket.assigns.open do
        send_update(Editor, id: "<%= @singular %>-editor-\#{row.id}", gone: true)
        {:noreply, socket}
      else
        {:noreply, stream_delete(socket, :<%= @name %>, row)}
      end
  <% else %>    {:noreply,
       socket
       |> assign_ids(MapSet.delete(socket.assigns.<%= @singular %>_ids, row.id))
       |> stream_delete(:<%= @name %>, row)}
  <% end %>  end

    # OTP-17: a message nobody handles goes through the shared helper, never dropped silently.
    def handle_info(message, socket), do: <%= @helper %>(message, socket)

  <%= if @edit do %>  # `replace: true`: "Back" leaves the page and does not open and close editors.
    defp patch_open(socket, open) do
      params = Map.put(socket.assigns.params, "edit", MapSet.to_list(open))
      push_patch(socket, to: ~p"<%= @edit %>?\#{params}", replace: true)
    end

    defp drop(socket, row) do
      socket
      |> assign_ids(MapSet.delete(socket.assigns.<%= @singular %>_ids, row.id))
      |> stream_delete(:<%= @name %>, row)
    end

  <% end %>  # The ids keep the count right when a row arrives twice (from the read and by broadcast).
    defp assign_ids(socket, ids) do
      socket |> assign(:<%= @singular %>_ids, ids) |> assign(:<%= @singular %>_count, MapSet.size(ids))
    end

    @impl true
    def render(assigns) do
      ~H\"\"\"
      <Layouts.app flash={@flash} current_scope={@current_scope}>
        <p id="<%= @singular %>-count">{@<%= @singular %>_count}</p>
        <ul id="<%= @name %>" phx-update="stream">
          <li id="<%= @name %>-empty" class="hidden only:block">{gettext("Nothing yet.")}</li>
  <%= if @edit do %>        <li :for={{id, row} <- @streams.<%= @name %>} id={id}>
            <span>{row.title}</span>
            <button
              :if={row.id not in @open}
              type="button"
              id={"edit-\#{row.id}"}
              phx-click={JS.push("edit", value: %{id: row.id})}
            >
              {gettext("Edit")}
            </button>
            <.live_component
              :if={row.id in @open}
              module={Editor}
              id={"<%= @singular %>-editor-\#{row.id}"}
              row={row}
              current_scope={@current_scope}
            />
          </li>
  <% else %>        <li :for={{id, row} <- @streams.<%= @name %>} id={id}>{row.id}</li>
  <% end %>      </ul>
      </Layouts.app>
      \"\"\"
    end
  end
  """)

  embed_template(:editor, """
  defmodule <%= @module %>.Editor do
    @moduledoc \"\"\"
    One open row of `<%= @module %>` (generated by `mix buenzli.gen.live_list --edit`).

    The row, the typed text and the version it was typed on live here and nowhere else. The list
    hands in each newer row; that never redraws the form, it only says that the text is older.
    \"\"\"
    use <%= @web %>, :live_component

  <%= Common.aliases([@context, "Ecto.Changeset"]) %>

    @impl true
    def update(%{gone: true}, socket), do: {:ok, assign(socket, :gone, true)}

    def update(assigns, socket) do
      socket = assign(socket, assigns)

      if socket.assigns[:form],
        do: {:ok, compare(socket)},
        else: {:ok, socket |> assign(:gone, false) |> draw()}
    end

    @impl true
    def handle_event("validate", %{"<%= @singular %>" => params}, socket) do
      changeset =
        <%= @alias %>.change_<%= @singular %>(socket.assigns.current_scope, socket.assigns.row, params)

      {:noreply, socket |> put_form(changeset, action: :validate) |> compare()}
    end

    # Enter sends the form also without the button. A row that is gone is not written again.
    def handle_event("save", _params, %{assigns: %{gone: true}} = socket), do: {:noreply, socket}

    def handle_event("save", %{"<%= @singular %>" => params}, socket) do
      case <%= @alias %>.update_<%= @singular %>(socket.assigns.current_scope, socket.assigns.row, params) do
        {:ok, row} ->
          {:noreply, socket |> assign(:row, row) |> draw() |> close()}

        {:error, %Changeset{} = changeset} ->
          refused = Keyword.has_key?(changeset.errors, :lock_version)
          socket = socket |> put_form(changeset, action: :validate) |> compare()

          {:noreply, update(socket, :stale, &(&1 or refused))}
      end
    end

    # The user gives up the typed text for the current values.
    def handle_event("reload", _params, socket) do
      row = <%= @alias %>.get_<%= @singular %>!(socket.assigns.current_scope, socket.assigns.row.id)

      {:noreply, socket |> assign(:row, row) |> draw()}
    rescue
      Ecto.NoResultsError -> {:noreply, assign(socket, :gone, true)}
    end

    # Drawn anew before it closes: opened again at once, the browser may still hold this component.
    def handle_event("cancel", _params, socket), do: {:noreply, socket |> draw() |> close()}

    defp close(socket) do
      send(self(), {__MODULE__, :closed, socket.assigns.row, socket.assigns.gone})
      socket
    end

    defp draw(socket) do
      row = socket.assigns.row
      changeset = <%= @alias %>.change_<%= @singular %>(socket.assigns.current_scope, row, %{})

      socket
      |> assign(:version, to_string(row.lock_version))
      |> put_form(changeset, [])
      |> compare()
    end

    # The ids of the inputs hold the row's id in every `to_form` (LV-44). The version is the one the browser
    # sent with the text, never the changeset's: after a refused save that is already the raised one.
    defp put_form(socket, changeset, opts) do
      form = to_form(changeset, [id: socket.assigns.id] ++ opts)

      assign(socket, form: form, version: form.params["lock_version"] || socket.assigns.version)
    end

    defp compare(socket) do
      current = to_string(socket.assigns.row.lock_version)

      assign(socket, :stale, socket.assigns.version != current)
    end

    @impl true
    def render(assigns) do
      ~H\"\"\"
      <div id={@id}>
        <.form
          for={@form}
          id={"\#{@id}-form"}
          phx-change="validate"
          phx-submit="save"
          phx-target={@myself}
        >
          <input type="hidden" name={@form[:lock_version].name} value={@version} />
          <p :if={@gone} id={"\#{@id}-gone"} role="alert">
            {gettext("This was deleted in the meantime. Your text is not saved.")}
          </p>
          <div :if={@stale and not @gone} id={"\#{@id}-stale"} role="alert">
            <p>{gettext("This was changed in the meantime. Your text is not saved.")}</p>
            <button type="button" phx-click="reload" phx-target={@myself}>
              {gettext("Discard my text and reload")}
            </button>
          </div>
          <.input field={@form[:title]} type="text" label={gettext("Title")} />
          <.button :if={not @gone} id={"\#{@id}-save"}>{gettext("Save")}</.button>
          <button type="button" id={"\#{@id}-cancel"} phx-click="cancel" phx-target={@myself}>
            {gettext("Cancel")}
          </button>
        </.form>
      </div>
      \"\"\"
    end
  end
  """)

  embed_template(:live_list_test, """
  defmodule <%= @module %>Test do
    use <%= @web %>.ConnCase, async: true

    import Phoenix.LiveViewTest

  <%= Common.aliases(["Buenzli.LiveAssert" | List.wrap(@edit && @context)]) %>

    setup :register_and_log_in_user

    @tag :skip
    test "a created row is inserted once and nothing else is re-streamed", %{conn: conn} do
      {:ok, view, _html} = live(conn, "/replace-with-the-route")
      row = %{id: 1<%= if @edit do %>, title: "new"<% end %>}

      renders = LiveAssert.capture_renders(view, fn -> send(view.pid, {:created, row}) end)

      assert LiveAssert.stream_ops(renders) == %{<%= @name %>: %{inserts: 1, deletes: 0, reset?: false}}
    end<%= if @edit do %>

    @tag :skip
    test "a second open row keeps the text of the first", %{conn: conn} do
      {:ok, view, _html} = live(conn, "<%= @edit %>")
      {one, two} = {"replace-with-an-id", "replace-with-another-id"}

      view |> element("#edit-\#{one}") |> render_click()
      view |> form("#<%= @singular %>-editor-\#{one}-form", <%= @singular %>: %{title: "mine"}) |> render_change()
      view |> element("#edit-\#{two}") |> render_click()

      assert has_element?(view, "#<%= @singular %>-editor-\#{one}_title[value=mine]")
      assert has_element?(view, "#<%= @singular %>-editor-\#{two}-form")
    end

    @tag :skip
    test "another user's change is told at once and not overwritten", %{conn: conn, scope: scope} do
      <%= @singular %> = <%= @alias %>.get_<%= @singular %>!(scope, "replace-with-the-id")
      id = "<%= @singular %>-editor-\#{<%= @singular %>.id}"
      {:ok, view, _html} = live(conn, "<%= @edit %>")
      view |> element("#edit-\#{<%= @singular %>.id}") |> render_click()

      {:ok, _} = <%= @alias %>.update_<%= @singular %>(scope, <%= @singular %>, %{title: "theirs"})
      assert has_element?(view, "#\#{id}-stale")

      html = view |> form("#\#{id}-form", <%= @singular %>: %{title: "mine"}) |> render_submit()

      assert html =~ "mine"
      assert has_element?(view, "#\#{id}-stale")
      assert <%= @alias %>.get_<%= @singular %>!(scope, <%= @singular %>.id).title == "theirs"
    end<% end %>
  end
  """)
end
