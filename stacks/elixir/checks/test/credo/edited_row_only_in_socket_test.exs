defmodule Buenzli.Credo.EditedRowOnlyInSocketTest do
  use Credo.Test.Case

  alias Buenzli.Credo.EditedRowOnlyInSocket

  @edit """
    def handle_event("edit", %{"id" => id}, socket) do
      {:noreply, assign(socket, editing: Notes.get!(id))}
    end
  """

  defp issues(events, edit \\ @edit) do
    """
    defmodule MyAppWeb.NotesLive do
    #{edit}
    #{events}
    end
    """
    |> to_source_file()
    |> run_check(EditedRowOnlyInSocket)
  end

  defp triggers(events, edit \\ @edit), do: events |> issues(edit) |> Enum.map(& &1.trigger)

  test "form text saved into the row that another event put into the socket" do
    [issue] =
      issues("""
        def handle_event("save", %{"note" => params}, socket) do
          case Notes.update_note(socket.assigns.scope, socket.assigns.editing, params) do
            {:ok, _} -> {:noreply, assign(socket, editing: nil)}
          end
        end
      """)

    assert issue.trigger == "Notes.update_note"
    assert issue.message =~ "LV-22"
    assert issue.message =~ "`editing`"
    assert issue.line_no == 7
  end

  test "the ways the row reaches the call" do
    for save <- [
          ~S'def handle_event("save", %{"note" => p}, %{assigns: %{editing: note}} = socket), do: {Notes.update_note(note, p), socket}',
          ~S'def handle_event("save", params, socket) do
               %{editing: note} = socket.assigns
               Notes.save_note(note, params["note"])
             end',
          ~S'def handle_event("save", %{"note" => p}, socket) do
               note = socket.assigns.editing
               note |> Note.changeset(p) |> Repo.update()
             end',
          # only the id is kept, the row is read again
          ~S'def handle_event("save", %{"note" => p}, socket) do
               case Notes.fetch(socket.assigns.editing) do
                 nil -> socket
                 note -> Notes.rename_note(note, p)
               end
             end',
          ~S'def handle_event("save", %{"note" => p}, socket) do
               with {:ok, note} <- Notes.fetch(socket.assigns.editing), do: Notes.update_note(note, p)
             end',
          # through functions of the module
          ~S'def handle_event("save", %{"note" => p}, socket), do: save(socket, p)
             defp save(socket, attrs), do: write(socket.assigns.editing, attrs)
             defp write(row, attrs), do: Notes.update_note(row, attrs)',
          ~S'def handle_event("save", %{"note" => p}, socket), do: socket.assigns.editing |> then(&Notes.update_note(&1, p))',
          ~S'def handle_event("save", %{"note" => p}, socket), do: socket.assigns.editing |> then(&fresh(&1)) |> then(&Notes.update_note(&1, p))',
          # an event handler that the view calls
          ~S'def handle("save", %{"note" => p}, socket), do: Notes.update_note(socket.assigns.editing, p)'
        ] do
      assert [_] = triggers(save), save
    end
  end

  test "the ways an event puts the row into the socket" do
    save =
      ~S'def handle_event("save", %{"note" => p}, socket), do: Notes.update_note(socket.assigns.editing, p)'

    for edit <- [
          ~S'def handle_event("edit", %{"id" => id}, socket), do: {:noreply, assign(socket, :editing, id)}',
          ~S'def handle_event("edit", %{"key" => k}, socket), do: {:noreply, socket |> assign(editing: k)}',
          ~S'def handle_event("edit", %{"id" => id}, socket), do: {:noreply, assign(socket, %{editing: id})}',
          ~S'def handle_event("edit", %{"note-id" => id}, socket), do: {:noreply, open(socket, id)}
             defp open(socket, id), do: socket |> close() |> assign(editing: Notes.get!(id))
             defp close(socket), do: socket',
          # `key` is the row that was open in another function, not here
          ~S'def handle_event("edit", %{"key" => key}, socket), do: {:noreply, socket |> assign(editing: key) |> draw()}
             defp draw(socket) do
               case socket.assigns.editing do
                 nil -> socket
                 key -> assign(socket, form: form(key))
               end
             end',
          # the id is read in the body
          ~S'def handle_event("edit", params, socket), do: {:noreply, assign(socket, editing: Notes.get!(params["id"]))}',
          ~S'def handle_event("edit", params, socket), do: {:noreply, open(socket, params)}
             defp open(socket, %{"id" => id}), do: assign(socket, editing: Notes.get!(id))',
          # through the address
          ~S'def handle_event("edit", %{"id" => id}, socket), do: {:noreply, push_patch(socket, to: ~p"/notes?#{%{edit: id}}")}
             def handle_params(params, _uri, socket) do
               case find(socket.assigns.notes, params["edit"]) do
                 nil -> {:noreply, assign(socket, editing: nil)}
                 note -> {:noreply, assign(socket, editing: note)}
               end
             end'
        ] do
      assert [_] = triggers(save, edit), edit
    end
  end

  test "a form that names its row is fine" do
    for save <- [
          ~S'def handle_event("save", %{"note_id" => id, "note" => p}, socket), do: Notes.update_note(find(socket.assigns.editing, id), p)',
          ~S'def handle_event("save", %{"note" => p}, socket), do: save(socket, p)
             defp save(socket, p), do: if(same?(socket, p["id"]), do: Notes.update_note(socket.assigns.editing, p))',
          # a hidden field `row`, compared with the open row before the write
          ~S'def handle_event("save", %{"note" => p}, socket) do
               case form_row(socket, p) do
                 :open -> save(socket, p)
                 :other -> {:noreply, not_open(socket)}
               end
             end
             defp form_row(socket, p), do: Shared.form_row(socket.assigns.editing_id, p["row"])
             defp save(socket, p), do: Notes.update_note(socket.assigns.editing, p)',
          ~S'def handle_event("save", %{"note_row" => row, "note" => p}, socket), do: Notes.update_note(find(socket.assigns.editing, row), p)'
        ] do
      assert triggers(save) == [], save
    end
  end

  # Two rows can stand at the same version, so the text of one passes the comparison of the other.
  test "a version alone names no row, nor does the name of the event" do
    for save <- [
          ~S'def handle_event("save", %{"note" => p}, socket), do: Notes.update_note(socket.assigns.editing, p, p["version"])',
          ~S'def handle_event("save", %{"lock_version" => v, "note" => p}, socket), do: Notes.update_note(socket.assigns.editing, p, v)',
          ~S'def handle_event("save_slug", %{"note" => p}, socket), do: Notes.update_note(socket.assigns.editing, p)',
          ~S'def handle_event("save-key", %{"note" => p}, socket), do: Notes.update_note(socket.assigns.editing, p)'
        ] do
      assert [_] = triggers(save), save
    end
  end

  test "a row that a param chooses, whatever the param is called" do
    for save <- [
          ~S'def handle_event("set", %{"name" => raw, "value" => value}, socket) do
               case Enum.find(socket.assigns.editing, &(&1.no == raw)) do
                 nil -> socket
                 row -> Notes.update_note(row, %{holders: value})
               end
             end',
          ~S'def handle_event("change", params, %{assigns: %{editing: rows, car: car}} = socket) do
               Settings.update_car(List.keyfind(rows, car, 0), params["car_#{car}"])
             end'
        ] do
      assert triggers(save) == [], save
    end
  end

  test "no form text, no row, or a row that no event changes" do
    for save <- [
          # a button on the open row
          ~S'def handle_event("pause", _params, socket), do: Notes.update_note(socket.assigns.editing, %{on: false})',
          # the text goes into something else
          ~S'def handle_event("save", %{"note" => p}, socket), do: Notes.update_note(socket.assigns.note, p)',
          # the row is only an option beside the one that is written
          ~S'def handle_event("save", %{"note" => p}, socket), do: Notes.update_note(socket.assigns.note, p, near: socket.assigns.editing)',
          # nothing is written
          ~S'def handle_event("validate", %{"note" => p}, socket), do: Notes.change_note(socket.assigns.editing, p)',
          ~S'def handle_event("save", %{"note" => p}, socket), do: Map.put(socket.assigns.editing, :note, p)',
          # state of the page
          ~S'def handle_event("typed", %{"note" => p}, socket), do: Form.put_draft(socket, socket.assigns.editing, p)',
          ~S'def handle_event("typed", %{"note" => p}, socket), do: Errors.put_errors(p, socket.assigns.editing)',
          # a delete has no text to lose
          ~S'def handle_event("delete", %{"why" => p}, socket), do: Notes.delete_note(socket.assigns.editing, p)'
        ] do
      assert triggers(save) == [], save
    end
  end

  test "a key that events only clear or switch holds no row" do
    save =
      ~S'def handle_event("save", %{"note" => p}, socket), do: Notes.update_note(socket.assigns.editing, p)'

    for edit <- [
          ~S'def handle_event("close", %{"id" => _}, socket), do: {:noreply, assign(socket, editing: nil)}',
          ~S'def handle_event("open", %{"id" => _}, socket), do: {:noreply, assign(socket, :editing, true)}',
          ~S'def handle_event("load", _params, socket), do: {:noreply, assign(socket, editing: Notes.first())}'
        ] do
      assert triggers(save, edit) == [], edit
    end
  end

  test "an event with an id that puts no other row there" do
    save =
      ~S'def handle_event("save", %{"post" => p}, socket), do: Blog.update_post(socket.assigns.post, p)'

    for event <- [
          # the page's one row, read again after a change to something below it
          ~S'def handle_event("delete_comment", %{"id" => id}, socket) do
               Blog.delete_comment!(id)
               {:noreply, assign(socket, post: Blog.get_post!(socket.assigns.post.id))}
             end',
          ~S'def handle_event("add_tag", %{"tag_id" => id}, socket) do
               {:ok, post} = Blog.add_tag(socket.assigns.post, id)
               {:noreply, assign(socket, :post, post)}
             end',
          # the page of one row: no event goes from one to the next
          ~S'def handle_params(%{"id" => id}, _uri, socket), do: {:noreply, assign(socket, post: Blog.get_post!(id))}
             def handle_event("open", %{"id" => id}, socket), do: {:noreply, push_navigate(socket, to: ~p"/tags/#{id}")}
             def handle_event("tab", %{"index" => _}, socket), do: {:noreply, push_patch(socket, to: "/posts")}'
        ] do
      assert triggers(save, event) == [], event
    end
  end

  test "one report per call, and the marker" do
    save = """
      def handle_event("save", %{"note" => p}, socket), do: save(socket, p)
      def handle_event("save_and_close", %{"note" => p}, socket), do: save(socket, p)
      defp save(socket, p) do
        MARK
        Notes.update_note(socket.assigns.editing, p)
      end
    """

    assert [_] = save |> String.replace("MARK", "") |> triggers()
    assert [] = save |> String.replace("MARK", "# edited-row-ok: one row per page") |> triggers()
    assert [_ | _] = save |> String.replace("MARK", "# edited-row-ok:") |> triggers()
  end

  test "two modules in one file do not share their events" do
    assert [] =
             """
             defmodule MyAppWeb.A do
               def handle_event("edit", %{"id" => id}, socket), do: {:noreply, assign(socket, editing: id)}
             end

             defmodule MyAppWeb.B do
               def handle_event("save", %{"note" => p}, socket), do: Notes.update_note(socket.assigns.editing, p)
             end
             """
             |> to_source_file()
             |> run_check(EditedRowOnlyInSocket)
  end
end
