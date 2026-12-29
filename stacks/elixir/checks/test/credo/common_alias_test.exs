defmodule Buenzli.Credo.CommonAliasTest do
  use ExUnit.Case, async: true

  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls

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
        case Calls.named_call(node, aliases) do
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

  describe "an alias built on an earlier alias" do
    test "its first segment is expanded, in the single, `as:` and `{...}` forms" do
      table =
        Aliases.aliases(
          ast("""
          defmodule Sample do
            alias MyApp.Accounts
            alias Accounts.User
            alias Accounts.Role, as: R
            alias Accounts.{Token, Deep.Key}
            alias User.Email
          end
          """)
        )

      assert table[:User] == [:MyApp, :Accounts, :User]
      assert table[:R] == [:MyApp, :Accounts, :Role]
      assert table[:Token] == [:MyApp, :Accounts, :Token]
      assert table[:Key] == [:MyApp, :Accounts, :Deep, :Key]
      assert table[:Email] == [:MyApp, :Accounts, :User, :Email]
    end

    test "an alias of the module around it is expanded, one of an earlier sibling is not" do
      calls =
        remote_calls("""
        defmodule Outer do
          alias MyApp.Accounts

          defmodule Inner do
            alias Accounts.User
            def a, do: User.x()
          end
        end

        defmodule Sibling do
          alias Accounts.User
          def b, do: User.y()
        end
        """)

      assert {"MyApp.Accounts.User", :x} in calls
      assert {"Accounts.User", :y} in calls
    end
  end

  describe "an alias inside a `do` block" do
    test "a later function neither sees it nor builds on it" do
      calls =
        remote_calls("""
        defmodule Sample do
          def a do
            alias MyApp.Accounts
            Accounts.a()
          end

          def b do
            alias Accounts.User
            User.b()
          end

          defp c, do: Accounts.c()
        end
        """)

      assert {"MyApp.Accounts", :a} in calls
      assert {"Accounts.User", :b} in calls
      assert {"Accounts", :c} in calls
    end

    test "the same alias in two bodies is not expanded through itself" do
      calls =
        remote_calls("""
        defmodule SampleTest do
          test "a" do
            alias Foo.Foo
            Foo.a()
          end

          test "b" do
            alias Foo.Foo
            Foo.b()
          end
        end
        """)

      assert {"Foo.Foo", :a} in calls
      assert {"Foo.Foo", :b} in calls
    end

    test "it builds on the aliases around it and knows `__MODULE__`" do
      calls =
        remote_calls("""
        defmodule Sample do
          alias MyApp.Accounts

          def a(x) do
            alias __MODULE__.State

            if x do
              alias Accounts.User
              User.a()
              State.a()
              __MODULE__.Store.a()
            end
          end
        end
        """)

      assert {"MyApp.Accounts.User", :a} in calls
      assert {"Sample.State", :a} in calls
      assert {"Sample.Store", :a} in calls
    end
  end

  describe "an alias in one branch, clause or block part" do
    for {name, body, seen} <- [
          {"if/else",
           """
           if x do
             alias Foo.Foo
             Foo.a()
           else
             alias Foo.Foo
             Foo.b()
           end
           """, [a: "Foo.Foo", b: "Foo.Foo"]},
          {"two case clauses",
           """
           case x do
             1 ->
               alias Foo.Foo
               Foo.a()

             2 ->
               alias Foo.Foo
               Foo.b()

             _ ->
               Foo.c()
           end
           """, [a: "Foo.Foo", b: "Foo.Foo", c: "Foo"]},
          {"cond and fn clauses",
           """
           cond do
             x ->
               alias Foo.Bar
               Bar.a()

             true ->
               Bar.b()
           end

           fn
             1 ->
               alias Baz.Bar
               Bar.c()

             _ ->
               Bar.d()
           end
           """, [a: "Foo.Bar", b: "Bar", c: "Baz.Bar", d: "Bar"]},
          {"do, rescue, catch, else and after",
           """
           try do
             alias Foo.Bar
             Bar.a()
           rescue
             _ -> Bar.b()
           catch
             _ -> Bar.c()
           else
             _ -> Bar.d()
           after
             Bar.e()
           end
           """, [a: "Foo.Bar", b: "Bar", c: "Bar", d: "Bar", e: "Bar"]}
        ] do
      test "#{name}" do
        code = "defmodule Sample do\n  def f(x) do\n#{unquote(body)}  end\nend\n"
        calls = remote_calls(code)

        for {fun, module} <- unquote(seen), do: assert({module, fun} in calls)
      end
    end
  end

  describe "`as:` beside another option" do
    for {form, module} <- [
          {"alias MyApp.Clock, as: C, warn: false", "MyApp.Clock"},
          {"alias MyApp.Clock, warn: false, as: C", "MyApp.Clock"},
          {"alias __MODULE__, as: C", "Sample"},
          {"alias __MODULE__.Clock, warn: false, as: C", "Sample.Clock"},
          {"alias MyApp.{C, D}, warn: false", "MyApp.C"}
        ] do
      test "`#{form}`" do
        calls =
          remote_calls("defmodule Sample do\n  #{unquote(form)}\n  def f, do: C.now()\nend\n")

        assert {unquote(module), :now} in calls
      end
    end

    test "`warn: false` alone keeps the last segment, and an unreadable `as:` names nothing" do
      code =
        "defmodule Sample do\n  alias MyApp.Clock, warn: false\n  def f, do: Clock.now()\nend\n"

      assert {"MyApp.Clock", :now} in remote_calls(code)

      table = Aliases.aliases(ast("defmodule S do\n  alias MyApp.Clock, as: unquote(n)\nend\n"))
      refute Map.has_key?(table, :Clock)
    end
  end

  describe "the name of the module a `defmodule` declares" do
    # `__MODULE__` at the line of the `defmodule` is the module it declares.
    defp declared(code) do
      tree = ast(code)
      aliases = Aliases.aliases(tree)

      {_, names} =
        Macro.prewalk(tree, [], fn
          {:defmodule, meta, _} = node, acc ->
            {node, [Aliases.full_name([{:__MODULE__, meta, nil}], aliases) | acc]}

          node, acc ->
            {node, acc}
        end)

      Enum.reverse(names)
    end

    test "nested and `__MODULE__`-led names are full names, also on one line" do
      code =
        "defmodule A do\n  defmodule B do\n  end\n\n  defmodule __MODULE__.C do\n  end\nend\n"

      assert declared(code) == ["A", "A.B", "A.C"]
      assert [_, "A.B"] = declared("defmodule A do defmodule B do end end")
    end

    test "a `defmodule` in a `do` block keeps its full name" do
      block = "if Code.ensure_loaded?(X) do\n  alias X.Y\n  defmodule B do\n  end\nend\n"

      assert declared(block) == ["B"]
      assert declared("defmodule A do\n#{block}end\n") == ["A", "A.B"]
      assert declared("defmodule unquote(n) do\n#{block}end\n") == [nil, nil]

      one_line = "defmodule A do def f(), do: (alias X.Y; Y.z()); defmodule B do end end"
      assert declared(one_line) == ["A.B", "A.B"]
    end

    test "a name that cannot be known is nil, and so is every module in it" do
      assert declared("defmodule unquote(n) do\n  defmodule B do\n  end\nend\n") == [nil, nil]
      assert declared("defmodule A do\n  defmodule :erl do\n  end\nend\n") == ["A", nil]
      assert declared("defmodule __MODULE__.C do\nend\n") == [nil]
    end

    test "a `defmodule` that is no call leaves the scopes as they are" do
      calls =
        remote_calls("""
        defmodule A do
          def f, do: &defmodule/2
          alias B.C
          def g, do: C.x()
        end

        defmodule D do
          def h, do: C.y()
        end
        """)

      assert {"B.C", :x} in calls
      assert {"C", :y} in calls
    end
  end

  test "`uses?/3` matches a plain, an aliased and a `__MODULE__`-led name, never an unknown one" do
    uses? = fn lines, kinds ->
      tree = ast("defmodule Sample do\n  #{lines}\nend\n")
      Calls.uses?(tree, kinds, Aliases.aliases(tree))
    end

    assert uses?.("use GenServer", [:GenServer])
    assert uses?.("use GenServer, restart: :transient", ["GenServer"])
    assert uses?.("use MyAppWeb, :live_view", [:live_view])
    assert uses?.("alias MyApp.Base\n  use Base", ["MyApp.Base"])
    assert uses?.("use __MODULE__.Base", ["Sample.Base"])
    refute uses?.("use __MODULE__.GenServer", [:GenServer])
    refute uses?.("use unquote(mod).GenServer", [:GenServer, nil])
  end

  test "a call on a module that cannot be known is no call" do
    assert remote_calls("def f, do: unquote(mod).Store.get(1)") == []
    assert remote_calls("def f, do: &@mod.Store.get/1") == []
  end

  test "`as:` of an Erlang module and of `require` are aliases" do
    code = """
    defmodule MyApp.Server do
      alias :timer, as: T
      require Logger, as: L
      require Integer

      def a, do: {T.sleep(1), L.info("x"), Integer.is_odd(1)}
    end
    """

    aliases = code |> ast() |> Aliases.aliases()

    assert Aliases.full_name([:T], aliases, 6) == ":timer"
    assert Aliases.full_name([:L], aliases, 6) == "Logger"
    assert Aliases.full_name([:Integer], aliases, 6) == "Integer"
  end

  # Every check reads the table of every file. The lines a block covers were read when it opened,
  # so each block read all blocks inside it again.
  test "the cost of the table grows with the file, not with the depth of its blocks" do
    nested = fn depth ->
      ast(String.duplicate("if a do\n", depth) <> "b\n" <> String.duplicate("end\n", depth))
    end

    reductions = fn ast ->
      {:reductions, before} = Process.info(self(), :reductions)
      Aliases.aliases(ast)
      {:reductions, later} = Process.info(self(), :reductions)
      later - before
    end

    # ten times the blocks: about ten times the work, a hundred times when each block reads
    # what it holds
    assert reductions.(nested.(1000)) < 20 * reductions.(nested.(100))
  end

  test "a block with an alias covers the lines of its body, its template's too" do
    code = """
    defmodule MyApp.Server do
      def a(x) do
        case x do
          1 ->
            alias MyApp.One, as: M
            if x do
              M.a()
            end

          2 ->
            M.b()
        end
      end
    end
    """

    aliases = code |> ast() |> Aliases.aliases()

    assert [%{from: 4, to: 7, table: %{M: [:MyApp, :One]}}] =
             Enum.filter(aliases.__scopes__, &(&1.kind == :block))

    assert Aliases.full_name([:M], aliases, 7) == "MyApp.One"
    assert Aliases.full_name([:M], aliases, 11) == "M"
  end
end
