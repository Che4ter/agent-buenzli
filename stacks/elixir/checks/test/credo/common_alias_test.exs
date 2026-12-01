defmodule PhoenixGuardrails.Credo.CommonAliasTest do
  use ExUnit.Case, async: true

  alias PhoenixGuardrails.Credo.Common.Aliases
  alias PhoenixGuardrails.Credo.Common.Calls

  defp ast(code), do: Code.string_to_quoted!(code)

  test "`alias __MODULE__.X` resolves to the enclosing module" do
    table =
      Aliases.aliases(
        ast("""
        defmodule MyApp.Server do
          alias __MODULE__.State
          alias __MODULE__.Deep.Thing, as: T
        end
        """)
      )

    assert table[:State] == [:MyApp, :Server, :State]
    assert table[:T] == [:MyApp, :Server, :Deep, :Thing]
  end

  test "`alias __MODULE__.{A, B}` resolves every child" do
    table =
      Aliases.aliases(
        ast("""
        defmodule MyApp.Server do
          alias __MODULE__.{State, Opts.Cfg}
        end
        """)
      )

    assert table[:State] == [:MyApp, :Server, :State]
    assert table[:Cfg] == [:MyApp, :Server, :Opts, :Cfg]
  end

  test "a nested module resolves __MODULE__ to its own full name and the stack unwinds" do
    table =
      Aliases.aliases(
        ast("""
        defmodule Outer do
          defmodule Inner do
            alias __MODULE__.A
          end

          alias __MODULE__.B
        end
        """)
      )

    assert table[:A] == [:Outer, :Inner, :A]
    assert table[:B] == [:Outer, :B]
  end

  test "a bare `alias __MODULE__` names the module by its last segment" do
    table = Aliases.aliases(ast("defmodule MyApp.Server do\n  alias __MODULE__\nend\n"))
    assert table[:Server] == [:MyApp, :Server]
  end

  test "full_name never raises on a non-atom part" do
    assert Aliases.full_name([{:__MODULE__, [], nil}, :State], %{}) == nil
    assert Aliases.full_name([:A, {:x, [], nil}], %{}) == nil
    assert Aliases.full_name([], %{}) == nil
  end

  test "a `__MODULE__.State.x()` call is matched as the enclosing module's State" do
    code = """
    defmodule Outer do
      def f, do: __MODULE__.State.x()
    end
    """

    tree = ast(code)
    aliases = Aliases.aliases(tree)

    {_, calls} =
      Macro.prewalk(tree, [], fn node, acc ->
        case Calls.call_of(node, aliases) do
          {:remote, _, _, _, _} = c -> {node, [c | acc]}
          _ -> {node, acc}
        end
      end)

    assert [{:remote, "Outer.State", :x, 0, _}] = calls
    assert Calls.call_matches?("Outer.State", :x, ["Outer.State.x"])
  end

  defp remote_calls(code) do
    tree = ast(code)
    aliases = Aliases.aliases(tree)

    {_, calls} =
      Macro.prewalk(tree, [], fn node, acc ->
        case Calls.call_of(node, aliases) do
          {:remote, mod, fun, _, _} -> {node, [{mod, fun} | acc]}
          _ -> {node, acc}
        end
      end)

    calls
  end

  describe "aliases are scoped to the enclosing module" do
    @scoped """
    defmodule A.One do
      alias __MODULE__.State
      def f, do: State.new()
      def g, do: __MODULE__.State.x()

      defmodule Inner do
        def h, do: __MODULE__.Deep.x()
      end
    end

    defmodule B.Two do
      def i, do: State.new()
      def j, do: __MODULE__.Repo.transaction(fn -> :ok end)
    end
    """

    test "__MODULE__ is the module around the call, not the first of the file" do
      calls = remote_calls(@scoped)
      assert {"B.Two.Repo", :transaction} in calls
      assert {"A.One.Inner.Deep", :x} in calls
      assert {"A.One.State", :x} in calls
    end

    test "an alias applies in its module and nested ones, not in a later sibling" do
      calls = remote_calls(@scoped)
      assert {"A.One.State", :new} in calls
      assert {"State", :new} in calls
    end
  end

  describe "a nested defmodule creates its implicit alias" do
    test "a nested `Repo` resolves to the enclosing module's `Demo.Repo`" do
      calls =
        remote_calls("""
        defmodule Demo do
          defmodule Repo do
            def transaction(fun), do: fun.()
          end

          def f, do: Repo.transaction(fn -> :ok end)
        end
        """)

      assert {"Demo.Repo", :transaction} in calls
      refute {"Repo", :transaction} in calls
    end

    test "a nested `A.B` aliases its first segment, and a top-level module aliases nothing" do
      calls =
        remote_calls("""
        defmodule Demo do
          defmodule Inner.Deep do
          end

          def f, do: Inner.Deep.x()
        end

        defmodule Other do
          def g, do: Deep.y()
        end
        """)

      assert {"Demo.Inner.Deep", :x} in calls
      assert {"Deep", :y} in calls
    end
  end
end
