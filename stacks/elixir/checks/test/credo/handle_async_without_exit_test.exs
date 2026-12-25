defmodule Buenzli.Credo.HandleAsyncWithoutExitTest do
  use Credo.Test.Case

  alias Buenzli.Credo.HandleAsyncWithoutExit

  defp check(code), do: code |> to_source_file() |> run_check(HandleAsyncWithoutExit)

  defp live(clauses, use_line \\ "use SampleWeb, :live_view") do
    "defmodule SampleLive do\n  #{use_line}\n\n#{clauses}\nend\n"
  end

  defp lines(issues), do: issues |> Enum.map(& &1.line_no) |> Enum.sort()

  defp assert_lines(code, expected), do: assert(code |> check() |> lines() == expected)

  test "flags a name with no exit clause once, on its first clause" do
    """
    def handle_async(:load, {:ok, {:ok, x}}, socket), do: {:noreply, assign(socket, x: x)}
    def handle_async(:load, {:ok, {:error, _}}, socket), do: {:noreply, socket}
    """
    |> live()
    |> check()
    |> then(fn issues ->
      assert lines(issues) == [4]
      assert [%{trigger: "handle_async", message: message}] = issues
      assert message =~ "LV-05"
      assert message =~ ":load"
    end)
  end

  test "accepts an exit clause, also a narrower one" do
    for exit <- ["{:exit, _reason}", "{:exit, {:shutdown, _}}", "{:exit, r} = result"] do
      """
      def handle_async(:load, {:ok, x}, socket), do: {:noreply, assign(socket, x: x)}
      def handle_async(:load, #{exit}, socket), do: {:noreply, socket}
      """
      |> live()
      |> check()
      |> refute_issues()
    end
  end

  test "accepts a result variable, also guarded or matched in the body" do
    for head <- [
          "def handle_async(:load, result, socket)",
          "def handle_async(:load, _, socket)",
          "def handle_async(:load, {kind, value}, socket)",
          "def handle_async(:load, {kind, value} = result, socket)",
          "def handle_async(:load, result, socket) when is_tuple(result)"
        ] do
      """
      #{head} do
        case result do
          {:ok, _} -> {:noreply, socket}
          {:exit, _reason} -> {:noreply, socket}
        end
      end
      """
      |> live()
      |> check()
      |> refute_issues()
    end
  end

  test "a match that narrows the result to :ok does not cover exit" do
    """
    def handle_async(:load, {:ok, _} = result, socket), do: {:noreply, socket}
    """
    |> live()
    |> check()
    |> assert_issue()
  end

  test "one of two names covered: only the other one is flagged" do
    """
    def handle_async(:load, {:ok, x}, socket), do: {:noreply, assign(socket, x: x)}
    def handle_async(:load, {:exit, _}, socket), do: {:noreply, socket}
    def handle_async(:save, {:ok, _}, socket), do: {:noreply, socket}
    """
    |> live()
    |> assert_lines([6])
  end

  test "a catch-all name clause that takes exit covers every name" do
    for catch_all <- [
          "def handle_async(_name, {:exit, _}, socket)",
          "def handle_async(_, _, socket)",
          "def handle_async(name, result, socket) when name in [:load, :save]"
        ] do
      """
      def handle_async(:load, {:ok, x}, socket), do: {:noreply, assign(socket, x: x)}
      def handle_async({:save, _id}, {:ok, _}, socket), do: {:noreply, socket}
      #{catch_all}, do: {:noreply, socket}
      """
      |> live()
      |> check()
      |> refute_issues()
    end
  end

  test "a catch-all name clause without exit covers nothing and is flagged" do
    """
    def handle_async(:load, {:ok, x}, socket), do: {:noreply, assign(socket, x: x)}
    def handle_async(_name, {:ok, _}, socket), do: {:noreply, socket}
    """
    |> live()
    |> assert_lines([4, 5])
  end

  test "tuple names are compared by their tag" do
    """
    def handle_async({:load, id}, {:ok, x}, socket), do: {:noreply, assign(socket, id, x)}
    def handle_async({:load, _}, {:exit, _}, socket), do: {:noreply, socket}
    def handle_async({:save, id, v}, {:ok, _}, socket), do: {:noreply, socket}
    def handle_async(:save, {:exit, _}, socket), do: {:noreply, socket}
    """
    |> live()
    |> assert_lines([6])
  end

  test "a tuple name with a variable tag covers every tuple name, not an atom name" do
    """
    def handle_async({:load, id}, {:ok, x}, socket), do: {:noreply, assign(socket, id, x)}
    def handle_async(:save, {:ok, _}, socket), do: {:noreply, socket}
    def handle_async({kind, id}, {:exit, _}, socket), do: {:noreply, socket}
    """
    |> live()
    |> assert_lines([5])
  end

  test "names that differ only in a variable or are literals group as written" do
    """
    def handle_async("load:" <> id, {:ok, x}, socket), do: {:noreply, assign(socket, id, x)}
    def handle_async("load:" <> other, {:exit, _}, socket), do: {:noreply, socket}
    def handle_async(@name, {:ok, _}, socket), do: {:noreply, socket}
    def handle_async(@name, {:exit, _}, socket), do: {:noreply, socket}
    def handle_async("save", {:ok, _}, socket), do: {:noreply, socket}
    """
    |> live()
    |> assert_lines([8])
  end

  test "reads a LiveComponent and the Phoenix modules by name, nested modules apart" do
    for use_line <- [
          "use SampleWeb, :live_component",
          "use Phoenix.LiveView",
          "use Phoenix.LiveComponent"
        ] do
      "def handle_async(:load, {:ok, _}, socket), do: {:noreply, socket}"
      |> live(use_line)
      |> check()
      |> assert_issue()
    end

    """
    defmodule Outer do
      use SampleWeb, :live_view

      def handle_async(:load, {:ok, _}, socket), do: {:noreply, socket}

      defmodule Inner do
        use SampleWeb, :live_view

        def handle_async(:load, {:exit, _}, socket), do: {:noreply, socket}
      end
    end
    """
    |> assert_lines([4])
  end

  test "ignores a module without LiveView, and clauses a macro quotes" do
    """
    defmodule Sample do
      use GenServer

      def handle_async(:load, {:ok, x}, state), do: {:noreply, x, state}
    end

    defmodule Parent do
      defmodule Child do
        use SampleWeb, :live_view
      end

      def handle_async(:load, {:ok, x}, state), do: {:noreply, x, state}
    end

    defmodule SampleWeb.Loader do
      use Phoenix.Component

      defmacro __using__(_) do
        quote do
          use Phoenix.LiveView
          def handle_async(:load, {:ok, _}, socket), do: {:noreply, socket}
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "ignores a handle_async of another arity" do
    """
    def handle_async(:load, {:ok, x}), do: x
    def handle_async(:save, {:ok, x}, socket, extra), do: {x, socket, extra}
    """
    |> live()
    |> check()
    |> refute_issues()
  end

  test "a name bound by a match is read as its literal side" do
    """
    def handle_async(:load = name, {:ok, _}, socket), do: {:noreply, assign(socket, n: name)}
    def handle_async(:load, {:exit, _}, socket), do: {:noreply, socket}
    def handle_async(name = :save, {:ok, _}, socket), do: {:noreply, assign(socket, n: name)}
    def handle_async(:save, {:exit, _}, socket), do: {:noreply, socket}
    """
    |> live()
    |> check()
    |> refute_issues()
  end

  test "a longer tuple name goes by its tag, attribute names by the attribute" do
    """
    def handle_async({:save, 1, v}, {:ok, _}, socket), do: {:noreply, assign(socket, v: v)}
    def handle_async({:save, _, _}, {:exit, _}, socket), do: {:noreply, socket}
    def handle_async(@first, {:ok, _}, socket), do: {:noreply, socket}
    def handle_async(@second, {:exit, _}, socket), do: {:noreply, socket}
    """
    |> live()
    |> assert_lines([6])
  end

  test "a map or a longer tuple as result does not take exit" do
    """
    def handle_async(:load, %{ok: x}, socket), do: {:noreply, assign(socket, x: x)}
    def handle_async(:save, {:ok, a, b}, socket), do: {:noreply, assign(socket, a: a, b: b)}
    """
    |> live()
    |> assert_lines([4, 5])
  end

  test "a clause head without a body covers nothing" do
    """
    def handle_async(name, result, socket)
    def handle_async(:load, {:ok, _}, socket), do: {:noreply, socket}
    """
    |> live()
    |> assert_lines([5])
  end

  test "__MODULE__ in a name is a literal, not a variable" do
    """
    def handle_async(__MODULE__, {:exit, _}, socket), do: {:noreply, socket}
    def handle_async({__MODULE__, :a}, {:exit, _}, socket), do: {:noreply, socket}
    def handle_async({__MODULE__, :b}, {:ok, _}, socket), do: {:noreply, socket}
    def handle_async([__MODULE__], {:exit, _}, socket), do: {:noreply, socket}
    def handle_async(:save, {:ok, _}, socket), do: {:noreply, socket}
    def handle_async({:save, 1}, {:ok, _}, socket), do: {:noreply, socket}
    def handle_async([id], {:ok, _}, socket), do: {:noreply, assign(socket, id: id)}
    """
    |> live()
    |> assert_lines([8, 9, 10])
  end

  test "a result tagged __MODULE__ does not take exit" do
    """
    def handle_async(:load, {__MODULE__, _}, socket), do: {:noreply, socket}
    def handle_async(:save, __MODULE__, socket), do: {:noreply, socket}
    """
    |> live()
    |> assert_lines([4, 5])
  end

  test "the async-exit-ok marker needs a reason" do
    """
    # async-exit-ok: the task only reads application env and cannot raise
    def handle_async(:load, {:ok, x}, socket), do: {:noreply, assign(socket, x: x)}

    # async-exit-ok:
    def handle_async(:save, {:ok, _}, socket), do: {:noreply, socket}
    """
    |> live()
    |> assert_lines([8])
  end
end
