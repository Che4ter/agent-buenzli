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

  # Each body stands in a `handle_event/3`; the write is `Notes.create_note`.
  defp event(body, helpers \\ "") do
    check("""
    defmodule SampleDelegateLive do
      alias MyApp.Notes
      alias MyAppWeb.Actor

      def handle_event("save", p, socket) do
        #{body}
      end

      #{helpers}
    end
    """)
  end

  describe "a write that a path reaches before the re-check" do
    for {name, body} <- [
          {"in the other branch of an if",
           ~s|if p["preview"], do: Actor.authorize(socket), else: Notes.create_note(p)|},
          {"before the re-check", "Notes.create_note(p)\nActor.authorize(socket)"},
          {"after a re-check that one branch leaves out",
           ~s|if p["x"], do: Actor.authorize(socket)\nNotes.create_note(p)|},
          {"after a case with one branch that re-checks",
           "case p do\n%{a: 1} -> Actor.authorize(socket)\n_ -> :ok\nend\nNotes.create_note(p)"},
          {"in the else of a with whose first step is another one",
           "with {:ok, a} <- Notes.fetch(p), :ok <- Actor.authorize(socket) do\na\nelse\n_ -> Notes.create_note(p)\nend"},
          {"behind the right side of an and",
           ~s|p["x"] && Actor.authorize(socket)\nNotes.create_note(p)|},
          {"in a function given to a call before the re-check",
           "Enum.each(p, fn n -> Notes.create_note(n) end)\nActor.authorize(socket)"},
          {"after a re-check inside a loop that may run zero times",
           "for _ <- p, do: Actor.authorize(socket)\nNotes.create_note(p)"}
        ] do
      test "is flagged: #{name}" do
        unquote(body) |> event() |> assert_issue()
      end
    end

    test "is flagged when the local helper runs the function before it re-checks" do
      "with_actor(socket, fn -> Notes.create_note(p) end)"
      |> event("""
      defp with_actor(socket, fun) do
        fun.()
        Actor.authorize(socket)
      end
      """)
      |> assert_issue()
    end

    test "is flagged when only one clause of the local helper re-checks" do
      "gate(socket, p)\nNotes.create_note(p)"
      |> event("""
      defp gate(socket, %{admin: true}), do: socket
      defp gate(socket, _p), do: Actor.authorize(socket)
      """)
      |> assert_issue()
    end
  end

  describe "a write behind the re-check on every path" do
    for {name, body} <- [
          {"the condition of an if",
           "if Actor.authorize(socket) == :ok, do: Notes.create_note(p), else: socket"},
          {"the first step of a with",
           "with :ok <- Actor.authorize(socket), {:ok, n} <- Notes.create_note(p) do\nn\nend"},
          {"the else after a first step that re-checked",
           "with :ok <- Actor.authorize(socket), {:ok, n} <- Notes.fetch(p) do\nn\nelse\n_ -> Notes.create_note(p)\nend"},
          {"both branches",
           ~s|if p["x"], do: Actor.authorize(socket), else: Actor.authorize(p)\nNotes.create_note(p)|},
          {"the other branch raises",
           ~s|if p["x"], do: Actor.authorize(socket), else: raise("no")\nNotes.create_note(p)|},
          {"the left side of an and", "Actor.authorize(socket) == :ok && Notes.create_note(p)"},
          {"a function given to a call after it",
           "Actor.authorize(socket)\nEnum.each(p, fn n -> Notes.create_note(n) end)"},
          {"the re-check in then",
           "socket |> then(fn s -> Actor.authorize(s) end)\nNotes.create_note(p)"},
          {"a cond after it",
           "cond do\nActor.authorize(socket) != :ok -> socket\ntrue -> Notes.create_note(p)\nend"}
        ] do
      test "is accepted: #{name}" do
        unquote(body) |> event() |> refute_issues()
      end
    end

    test "is accepted when the local helper re-checks and calls the function in one branch" do
      "with_actor(socket, fn -> Notes.create_note(p) end)"
      |> event("""
      defp with_actor(socket, fun) do
        if connected?(socket) do
          Actor.authorize(socket)
          fun.()
        else
          socket
        end
      end
      """)
      |> refute_issues()
    end

    test "is accepted in the clause of a helper that the call names" do
      "store(:checked, socket, p)"
      |> event("""
      defp store(:checked, socket, p) do
        Actor.authorize(socket)
        Notes.create_note(p)
      end

      defp store(:seed, _socket, p), do: Notes.create_note(p)
      """)
      |> refute_issues()
    end

    test "is accepted in a helper that calls itself" do
      "store(socket, p)"
      |> event("""
      defp store(socket, [n | rest]) do
        store(socket, rest)
        Notes.create_note(n)
      end

      defp store(socket, []), do: Actor.authorize(socket)
      """)
      |> refute_issues()
    end
  end
end
