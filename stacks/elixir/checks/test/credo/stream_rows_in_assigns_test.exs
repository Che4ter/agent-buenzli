defmodule Buenzli.Credo.StreamRowsInAssignsTest do
  use Credo.Test.Case

  alias Buenzli.Credo.StreamRowsInAssigns

  defp check(code), do: code |> to_source_file() |> run_check(StreamRowsInAssigns)

  test "flags an assign named like a stream of the module" do
    """
    defmodule Sample do
      def mount(_, _, socket), do: {:ok, stream(socket, :items, [])}
      def handle_info({:items, rows}, socket), do: {:noreply, assign(socket, :items, rows)}
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 3 end)
  end

  test "flags the same rows streamed and assigned in one function (keyword and pipe forms)" do
    """
    defmodule Sample do
      def load(socket, rows) do
        socket
        |> stream(:messages, rows, reset: true)
        |> assign(last_rows: rows)
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "accepts counts and ids next to a stream, and a marker" do
    """
    defmodule Sample do
      def load(socket, rows) do
        socket
        |> stream(:messages, rows)
        |> assign(:message_count, length(rows))
        |> assign(:message_ids, Enum.map(rows, & &1.id))
      end

      def other(socket, rows) do
        # stream-rows-ok: a ten-row picker that is not a growing list
        socket |> stream(:picks, rows) |> assign(:picks, rows)
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  describe "track_sources (opt-in)" do
    @field_code """
    defmodule Sample do
      def load(socket, page) do
        socket
        |> stream(:rows, page.entries)
        |> assign(:last, page.entries)
      end
    end
    """

    @assign_code """
    defmodule Sample do
      def load(socket), do: stream(socket, :rows, socket.assigns.items)
      def put(socket, items), do: assign(socket, :items, items)
    end
    """

    defp check_tracked(code),
      do: code |> to_source_file() |> run_check(StreamRowsInAssigns, track_sources: true)

    test "default params: a field of the streamed variable is not reported" do
      @field_code |> check() |> refute_issues()
    end

    test "default params: an assign the rows are read from is not reported" do
      @assign_code |> check() |> refute_issues()
    end

    test "track_sources: field of a variable counts" do
      @field_code |> check_tracked() |> assert_issue(fn issue -> assert issue.line_no == 5 end)
    end

    test "track_sources: another assign counts" do
      @assign_code |> check_tracked() |> assert_issue(fn issue -> assert issue.line_no == 3 end)
    end

    test "track_sources: unrelated assign is not reported" do
      """
      defmodule Sample do
        def load(socket, page) do
          socket
          |> stream(:rows, page.entries)
          |> assign(:cursor, page.next)
          |> assign(:count, length(page.entries))
        end

        def put(socket), do: assign(socket, :filter, "x")
      end
      """
      |> check_tracked()
      |> refute_issues()
    end

    test "track_sources: a marker silences the field shape" do
      """
      defmodule Sample do
        def load(socket, page) do
          socket
          |> stream(:rows, page.entries)
          # stream-rows-ok: a ten-row picker
          |> assign(:last, page.entries)
        end
      end
      """
      |> check_tracked()
      |> refute_issues()
    end

    test "track_sources: a marker silences the assign shape" do
      """
      defmodule Sample do
        def load(socket), do: stream(socket, :rows, socket.assigns.items)

        def put(socket, items) do
          # stream-rows-ok: the assign is a small picker
          assign(socket, :items, items)
        end
      end
      """
      |> check_tracked()
      |> refute_issues()
    end
  end
end
