defmodule Buenzli.Credo.BangInEventTest do
  use Credo.Test.Case

  alias Buenzli.Credo.BangInEvent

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

  # One `handle_event` with `body`, over a run with a token context.
  defp check_event(body, extra \\ "") do
    tokens = """
    defmodule MyApp.Tokens do
      def delete_token(id) do
        MyApp.Repo.delete_all(id)
        :ok
      end

      def revoke_token(id), do: MyApp.Repo.delete(id)
    end
    """

    live = """
    defmodule MyAppWeb.Live do
      alias MyApp.Tokens

      def handle_event("go", %{"id" => id}, socket) do
        #{body}
      end

      #{extra}
    end
    """

    [live, tokens]
    |> Enum.with_index(fn code, n -> to_source_file(code, "lib/file_#{n}.ex") end)
    |> run_check(BangInEvent, placeholders: :allow)
  end

  describe "a bang whose ids come from socket.assigns" do
    for {what, call} <- [
          {"a field", "Tokens.get_token!(socket.assigns.token_id)"},
          {"a chain", "Tokens.get_token!(socket.assigns.hub.id)"},
          {"a pipe", "socket.assigns.hub.id |> Tokens.get_token!()"},
          {"with literals", "Tokens.get_token!(socket.assigns.id, preload: [:a])"}
        ] do
      test "#{what} is not reported" do
        unquote(call) |> check_event() |> refute_issues()
      end
    end

    for {what, call} <- [
          {"the params", "Tokens.get_token!(id)"},
          {"assigns beside params", "Tokens.get_token!(socket.assigns.scope, id)"},
          {"no argument", "Tokens.get_token!()"},
          {"only literals", "Tokens.get_token!(:current)"},
          {"a value of the params", "Tokens.get_token!(params.id)"},
          {"another field of the socket", "Tokens.get_token!(socket.private.token_id)"}
        ] do
      test "#{what} is reported" do
        unquote(call) |> check_event() |> assert_issue()
      end
    end
  end

  describe "a surrounding rescue" do
    for {what, rescue_clause} <- [
          {"a catch-all", "_e -> {:noreply, socket}"},
          {"the no-results error", "Ecto.NoResultsError -> {:noreply, socket}"},
          {"the no-results error bound", "e in Ecto.NoResultsError -> {:noreply, e}"},
          {"a list", "_ in [ArgumentError, Ecto.NoResultsError] -> {:noreply, socket}"},
          {"the no-results error before a catch-all that raises",
           "Ecto.NoResultsError -> {:noreply, socket}\n _ -> raise \"boom\""}
        ] do
      test "#{what} handles a bang" do
        """
        try do
          {:noreply, Tokens.get_token!(id)}
        rescue
          #{unquote(rescue_clause)}
        end
        """
        |> check_event()
        |> refute_issues()
      end
    end

    for {what, rescue_clause} <- [
          {"another error", "ArgumentError -> {:noreply, socket}"},
          {"a match error only", "MatchError -> {:noreply, socket}"},
          {"one that reraises", "e -> reraise e, __STACKTRACE__"},
          {"one that raises", "_ -> raise \"boom\""},
          {"another error bound", "e in ArgumentError -> {:noreply, e}"},
          {"a list of other errors", "e in [ArgumentError, KeyError] -> {:noreply, e}"},
          {"a reraise of the error before a catch-all",
           "e in Ecto.NoResultsError -> reraise e, __STACKTRACE__\n _ -> {:noreply, socket}"}
        ] do
      test "#{what} does not" do
        """
        try do
          {:noreply, Tokens.get_token!(id)}
        rescue
          #{unquote(rescue_clause)}
        end
        """
        |> check_event()
        |> assert_issue()
      end
    end

    test "a handler and an `after` are not protected" do
      for part <- [
            "rescue\n _ -> {:noreply, Tokens.get_token!(id)}",
            "after\n Tokens.get_token!(id)"
          ] do
        "try do\n {:noreply, socket}\n #{part}\n end" |> check_event() |> assert_issue()
      end
    end

    test "a function body with rescue, and a local function it calls, are covered" do
      "{:noreply, load(socket, id)}"
      |> check_event("""
      defp load(socket, id) do
        get = &Tokens.get_token!/1
        assign(socket, :token, fetch(get, id))
      rescue
        _ -> socket
      end

      defp fetch(_get, id), do: Tokens.get_token!(id)
      """)
      |> refute_issues()
    end

    test "a function reached also outside the rescue is reported" do
      """
      try do
        fetch(id)
      rescue
        _ -> nil
      end

      {:noreply, fetch(id)}
      """
      |> check_event("defp fetch(id), do: Tokens.get_token!(id)")
      |> assert_issue()
    end

    test "a match error is handled for a bare match, not by the no-results error" do
      body = fn error ->
        """
        try do
          {:ok, _} = Tokens.revoke_token(id)
          {:noreply, socket}
        rescue
          #{error} -> {:noreply, socket}
        end
        """
      end

      "MatchError" |> body.() |> check_event() |> refute_issues()
      "Ecto.NoResultsError" |> body.() |> check_event() |> assert_issue()
    end

    test "the first clause that catches a match error decides, not a later catch-all" do
      """
      try do
        {:ok, _} = Tokens.revoke_token(id)
        {:noreply, socket}
      rescue
        MatchError -> raise "boom"
        _ -> {:noreply, socket}
      end
      """
      |> check_event()
      |> assert_issue()
    end
  end

  describe "a bare :ok match" do
    test "on a callee that returns :ok on every path is not reported" do
      ":ok = Tokens.delete_token(id)\n {:noreply, socket}" |> check_event() |> refute_issues()
    end

    test "on a callee that can return an error is reported, a `{:ok, _}` match always" do
      for match <- [":ok = Tokens.revoke_token(id)", "{:ok, _} = Tokens.delete_token(id)"] do
        "#{match}\n {:noreply, socket}" |> check_event() |> assert_issue()
      end
    end

    test "on a callee outside the run is reported" do
      ":ok = Tokens.delete_other(id)\n {:noreply, socket}" |> check_event() |> assert_issue()
    end
  end

  test "a line with a bare match and a bang is one issue, named by the match" do
    "{:ok, _} = Tokens.revoke_token(Tokens.get_token!(id))\n {:noreply, socket}"
    |> check_event()
    |> assert_issue(fn issue -> assert issue.trigger =~ "a bare match" end)
  end
end
