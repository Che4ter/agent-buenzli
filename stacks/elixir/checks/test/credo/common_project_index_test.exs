defmodule Buenzli.Credo.CommonProjectIndexTest do
  use Credo.Test.Case, async: true

  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.ProjectIndex

  defp file(name, code), do: to_source_file(code, "lib/#{name}.ex")

  defp index(files), do: ProjectIndex.build(files)

  # Reads reached from the body of `Handler.run/0` in the first file, as `{mod, fun, arity, line}`.
  defp reached(files, opts) do
    [handler | _] = files
    ast = Credo.SourceFile.ast(handler)
    funs = Calls.functions(ast)
    aliases = Aliases.aliases(ast)
    [clause | _] = Map.fetch!(funs, {:run, 0})
    opts = Keyword.merge([index: index(files), module: "MyApp.Handler"], opts)

    clause.body
    |> Calls.reached_calls(funs, aliases, 4, opts)
    |> Enum.flat_map(fn
      {:remote, mod, fun, arity, line} -> [{mod, fun, arity, line}]
      _local -> []
    end)
    |> Enum.sort()
  end

  test "build/1 indexes every module of every file, nested names joined" do
    idx =
      index([
        file("notes", """
        defmodule MyApp.Notes do
          def list, do: []

          defmodule Store do
            def get(id), do: id
          end
        end
        """),
        file("helpers", "defmodule MyAppWeb.Helpers do\n  def load(id), do: id\nend\n")
      ])

    assert idx |> Map.keys() |> Enum.sort() ==
             ["MyApp.Notes", "MyApp.Notes.Store", "MyAppWeb.Helpers"]
  end

  test "a nested module's functions are not in its parent's funs" do
    idx =
      index([
        file("notes", """
        defmodule MyApp.Notes do
          def list, do: []

          defmodule Store do
            def get(id), do: id
          end
        end
        """)
      ])

    assert Map.keys(idx["MyApp.Notes"].funs) == [{:list, 0}]
    assert Map.keys(idx["MyApp.Notes.Store"].funs) == [{:get, 1}]
  end

  test "a module defined in two files keeps the first file by filename" do
    a = file("a_first", "defmodule MyApp.Dup do\n  def one, do: 1\nend\n")
    b = file("b_second", "defmodule MyApp.Dup do\n  def two, do: 2\nend\n")

    assert Map.keys(index([a, b])["MyApp.Dup"].funs) == [{:one, 0}]
    assert index([b, a]) == index([a, b])
  end

  test "a file that does not parse is skipped" do
    bad = Credo.SourceFile.parse("defmodule MyApp.Bad do\n  def x(\nend\n", "lib/bad.ex")
    good = file("good", "defmodule MyApp.Good do\n  def x, do: 1\nend\n")

    assert index([bad, good]) |> Map.keys() == ["MyApp.Good"]
  end

  test "a call that leaves out a default argument is followed into another module, once" do
    files = [
      file("handler", """
      defmodule MyApp.Handler do
        def run, do: MyApp.Notes.load(1)
      end
      """),
      file("notes", """
      defmodule MyApp.Notes do
        def load(id, opts \\\\ []), do: load(Repo.get(id, opts))
      end
      """)
    ]

    assert reached(files, remote_depth: 1) == [
             {"MyApp.Notes", :load, 1, 2},
             {"Repo", :get, 2, 2}
           ]
  end

  test "public_function/3 is :error for a defp, an unknown module and a wrong arity" do
    idx =
      index([
        file("m", "defmodule MyApp.M do\n  def pub(a), do: a\n  defp priv(a), do: a\nend\n")
      ])

    assert {:ok, %{funs: _}} = ProjectIndex.public_function(idx, "MyApp.M", {:pub, 1})
    assert ProjectIndex.public_function(idx, "MyApp.M", {:priv, 1}) == :error
    assert ProjectIndex.public_function(idx, "MyApp.Other", {:pub, 1}) == :error
    assert ProjectIndex.public_function(idx, "MyApp.M", {:pub, 2}) == :error
    assert ProjectIndex.public_function(ProjectIndex.empty(), "MyApp.M", {:pub, 1}) == :error
  end

  test "with_table/2 answers like the map through a small handle and deletes the table" do
    idx =
      index([
        file("m", "defmodule MyApp.M do\n  def pub(a), do: a\n  defp priv(a), do: a\nend\n")
      ])

    {:ets, table} =
      ProjectIndex.with_table(idx, fn {:ets, table} = handle ->
        assert :ets.info(table, :owner) == self()
        assert :ets.info(table, :protection) == :protected

        for key <- [{"MyApp.M", {:pub, 1}}, {"MyApp.M", {:priv, 1}}, {"MyApp.Other", {:pub, 1}}] do
          {mod, fun} = key

          assert ProjectIndex.public_function(handle, mod, fun) ==
                   ProjectIndex.public_function(idx, mod, fun)
        end

        handle
      end)

    assert :ets.info(table) == :undefined
  end

  test "with_files/2 holds the index build/1 makes; a module defined twice keeps the first file" do
    files = [
      file("b", "defmodule MyApp.A do\n  def second(x), do: x\nend"),
      file("a", """
      defmodule MyApp.A do
        alias MyApp.Repo
        defdelegate get(id), to: Repo

        defmodule Inner do
          def first(x), do: x
        end
      end
      """),
      Credo.SourceFile.parse("defmodule MyApp.Broken do", "lib/c.ex")
    ]

    assert index = %{"MyApp.A" => a, "MyApp.A.Inner" => _} = index(files)
    assert map_size(index) == 2
    assert Map.has_key?(a.delegates, {:get, 1})

    ProjectIndex.with_files(files, fn {:ets, table} ->
      assert Map.new(:ets.tab2list(table)) == index
    end)
  end

  test "with_table/2 deletes the table when the function raises" do
    assert_raise RuntimeError, fn ->
      ProjectIndex.with_table(%{}, fn {:ets, table} ->
        send(self(), {:table, table})
        raise "boom"
      end)
    end

    assert_received {:table, table}
    assert :ets.info(table) == :undefined
  end

  defp handler(call),
    do:
      file("handler", """
      defmodule MyApp.Handler do
        def run do
          #{call}
        end
      end
      """)

  defp helpers(body),
    do: file("helpers", "defmodule MyAppWeb.Helpers do\n  alias MyApp.Repo\n#{body}\nend\n")

  test "with remote_depth 0 a remote call is emitted and not followed" do
    files = [
      handler("MyAppWeb.Helpers.load(1)"),
      helpers("  def load(id), do: Repo.get(Note, id)")
    ]

    assert reached(files, remote_depth: 0) == [{"MyAppWeb.Helpers", :load, 1, 3}]
    assert reached(files, remote_depth: 0) == reached(files, [])

    ast = Credo.SourceFile.ast(hd(files))
    funs = Calls.functions(ast)
    aliases = Aliases.aliases(ast)
    [clause] = funs[{:run, 0}]

    assert Calls.reached_calls(clause.body, funs, aliases, 4, []) ==
             Calls.reached_calls(clause.body, funs, aliases)
  end

  test "a followed call reports the callee's reads at the origin line" do
    files = [
      handler("MyAppWeb.Helpers.load(1)"),
      helpers("  def load(id), do: Repo.get(Note, id)")
    ]

    assert {"MyApp.Repo", :get, 2, 3} in reached(files, remote_depth: 1)
  end

  test "the callee's aliases resolve its calls, not the caller's" do
    other =
      file("other", "defmodule MyApp.Other do\n  def get(a, b), do: {a, b}\nend\n")

    handler =
      file("handler", """
      defmodule MyApp.Handler do
        alias MyApp.Other, as: Repo

        def run do
          MyAppWeb.Helpers.load(1)
        end
      end
      """)

    files = [handler, helpers("  def load(id), do: Repo.get(Note, id)"), other]
    got = reached(files, remote_depth: 1)

    assert {"MyApp.Repo", :get, 2, 5} in got
    refute {"MyApp.Other", :get, 2, 5} in got
  end

  test "remote_depth counts hops as defined above" do
    files = [
      handler("MyApp.M1.f(1)"),
      file("m1", "defmodule MyApp.M1 do\n  def f(a), do: MyApp.M2.g(a)\nend\n"),
      file("m2", "defmodule MyApp.M2 do\n  def g(a), do: MyApp.M3.h(a)\nend\n"),
      file(
        "m3",
        "defmodule MyApp.M3 do\n  alias MyApp.Repo\n  def h(a), do: Repo.get(N, a)\nend\n"
      )
    ]

    assert {"MyApp.Repo", :get, 2, 3} in reached(files, remote_depth: 3)
    refute {"MyApp.Repo", :get, 2, 3} in reached(files, remote_depth: 2)
    refute {"MyApp.M3", :h, 1, 3} in reached(files, remote_depth: 1)
    assert {"MyApp.M3", :h, 1, 3} in reached(files, remote_depth: 2)
  end

  test "a cycle between two modules terminates" do
    files = [
      handler("MyApp.A.f(1)"),
      file("a", "defmodule MyApp.A do\n  def f(x), do: MyApp.B.g(x)\nend\n"),
      file(
        "b",
        "defmodule MyApp.B do\n  alias MyApp.Repo\n  def g(x), do: {Repo.get(N, x), MyApp.A.f(x)}\nend\n"
      )
    ]

    got = reached(files, remote_depth: 50)
    assert Enum.count(got, &match?({"MyApp.Repo", :get, 2, 3}, &1)) == 1
  end

  test "a local helper/1 in the caller and in the callee are two functions" do
    handler =
      file("handler", """
      defmodule MyApp.Handler do
        def run, do: helper(1)
        defp helper(x), do: MyApp.B.f(x)
      end
      """)

    b =
      file("b", """
      defmodule MyApp.B do
        alias MyApp.Repo
        def f(x), do: helper(x)
        defp helper(x), do: Repo.get(N, x)
      end
      """)

    assert {"MyApp.Repo", :get, 2, 2} in reached([handler, b], remote_depth: 1)
  end

  test "the callee's clauses are filtered by remote_skip, not by the caller's skip_clause" do
    files = [
      handler("MyAppWeb.Helpers.load(1)"),
      helpers("  def load(id), do: Repo.get(Note, id)")
    ]

    # The callee's load/1 clause sits on line 3 of its file: the caller's key {:load, 3} must
    # not hide it.
    assert {"MyApp.Repo", :get, 2, 3} in reached(files,
             remote_depth: 1,
             skip_clause: fn clause -> {clause.name, clause.line} == {:load, 3} end
           )

    # remote_skip does hide it.
    skip = fn funs ->
      funs |> Map.values() |> List.flatten() |> MapSet.new(&{&1.name, &1.line})
    end

    refute {"MyApp.Repo", :get, 2, 3} in reached(files, remote_depth: 1, remote_skip: skip)
  end

  test "stop_remote: a matching call is emitted but not followed" do
    files = [
      handler("MyAppWeb.Helpers.load(1)"),
      helpers("  def load(id), do: Repo.get(Note, id)")
    ]

    got =
      reached(files, remote_depth: 1, stop_remote: fn mod, _fun -> mod == "MyAppWeb.Helpers" end)

    assert {"MyAppWeb.Helpers", :load, 1, 3} in got
    refute {"MyApp.Repo", :get, 2, 3} in got
  end

  describe "build_schemas/1" do
    test "indexes `use Ecto.Schema` modules, nested and through an aliased project macro" do
      idx =
        ProjectIndex.build_schemas([
          file("user", """
          defmodule MyApp.Accounts.User do
            use Ecto.Schema

            defmodule Settings do
              use Ecto.Schema
            end
          end
          """),
          file("schema", """
          defmodule MyApp.Schema do
            defmacro __using__(_opts) do
              quote do
                use Ecto.Schema
              end
            end
          end
          """),
          file("key", """
          defmodule MyApp.Keys.Key do
            alias MyApp.Schema, as: Base
            use Base
          end
          """),
          file("ctx", "defmodule MyApp.Accounts do\n  use MyApp.Context\nend\n")
        ])

      assert idx |> Map.keys() |> Enum.sort() ==
               ["MyApp.Accounts.User", "MyApp.Accounts.User.Settings", "MyApp.Keys.Key"]

      assert ProjectIndex.schema_module?(idx, "MyApp.Keys.Key")
      refute ProjectIndex.schema_module?(idx, "MyApp.Schema")

      ProjectIndex.with_table(idx, fn handle ->
        assert ProjectIndex.schema_module?(handle, "MyApp.Accounts.User")
        refute ProjectIndex.schema_module?(handle, "MyApp.Accounts")
      end)
    end

    test "a run without schema modules gives an empty index" do
      assert ProjectIndex.build_schemas([file("a", "defmodule A do\nend\n")]) == %{}
    end

    @root """
    defmodule MyApp do
      def schema do
        quote do
          use Ecto.Schema
        end
      end

      def context do
        quote do
          alias MyApp.Repo
        end
      end

      defmacro __using__(which) when is_atom(which) do
        apply(__MODULE__, which, [])
      end
    end
    """

    defp schemas_of(files), do: files |> ProjectIndex.build_schemas() |> Map.keys() |> Enum.sort()

    test "a root dispatcher: `use MyApp, :context` gives no schema, `use MyApp, :schema` does" do
      assert schemas_of([
               file("my_app", @root),
               file("accounts", "defmodule MyApp.Accounts do\n  use MyApp, :context\nend\n"),
               file("user", "defmodule MyApp.Accounts.User do\n  use MyApp, :schema\nend\n")
             ]) == ["MyApp.Accounts.User"]
    end

    test "a `case` on the __using__ argument selects only the branch that brings in the schema" do
      root = """
      defmodule MyApp do
        def schema, do: quote(do: use(Ecto.Schema))

        defmacro __using__(which) do
          case which do
            :schema -> schema()
            :context -> quote(do: alias(MyApp.Repo))
            :embedded -> quote(do: use(Ecto.Schema))
          end
        end
      end
      """

      assert schemas_of([
               file("my_app", root),
               file("accounts", "defmodule MyApp.Accounts do\n  use MyApp, :context\nend\n"),
               file("user", "defmodule MyApp.User do\n  use MyApp, :schema\nend\n"),
               file("emb", "defmodule MyApp.Emb do\n  use MyApp, :embedded\nend\n")
             ]) == ["MyApp.Emb", "MyApp.User"]
    end

    test "a plain __using__ quote counts for every `use`, with or without arguments" do
      macro = """
      defmodule MyApp.Schema do
        defmacro __using__(opts) do
          quote do
            use Ecto.Schema
            @opts unquote(opts)
          end
        end
      end
      """

      assert schemas_of([
               file("schema", macro),
               file("a", "defmodule MyApp.A do\n  use MyApp.Schema\nend\n"),
               file("b", "defmodule MyApp.B do\n  use MyApp.Schema, prefix: \"x\"\nend\n")
             ]) == ["MyApp.A", "MyApp.B"]
    end

    test "a quote outside __using__ gives no schema" do
      helper = """
      defmodule MyApp.Helpers do
        def schema_quote, do: quote(do: use(Ecto.Schema))

        defmacro __using__(_opts) do
          quote do
            import MyApp.Helpers
          end
        end
      end
      """

      assert schemas_of([
               file("helpers", helper),
               file("ctx", "defmodule MyApp.Ctx do\n  use MyApp.Helpers\nend\n")
             ]) == []
    end

    test "a quote chosen by the options under __using__(opts) gives no schema" do
      for body <- [
            "if opts[:schema], do: quote(do: use(Ecto.Schema))",
            """
            case opts[:kind] do
              :schema -> quote(do: use(Ecto.Schema))
              _ -> quote(do: import(Ecto.Query))
            end
            """,
            "opts[:schema] && quote(do: use(Ecto.Schema))",
            "opts[:plain] || quote(do: use(Ecto.Schema))",
            "opts[:schema] and quote(do: use(Ecto.Schema))",
            "opts[:plain] or quote(do: use(Ecto.Schema))",
            """
            pick = fn
              :schema -> quote(do: use(Ecto.Schema))
              _ -> quote(do: import(Ecto.Query))
            end

            pick.(opts[:kind])
            """,
            """
            try do
              Keyword.fetch!(opts, :schema)
              quote(do: use(Ecto.Schema))
            rescue
              _ -> quote(do: import(Ecto.Query))
            end
            """
          ] do
        macro = """
        defmodule MyApp.Base do
          defmacro __using__(opts) do
            #{body}
          end
        end
        """

        assert schemas_of([
                 file("base", macro),
                 file("ctx", "defmodule MyApp.Ctx do\n  use MyApp.Base\nend\n")
               ]) == [],
               body
      end
    end

    test "an unconditional quote under __using__(_opts) gives a schema" do
      macro = """
      defmodule MyApp.Base do
        defmacro __using__(_opts) do
          quote do
            use Ecto.Schema
            import Ecto.Changeset
          end
        end
      end
      """

      assert schemas_of([
               file("base", macro),
               file("user", "defmodule MyApp.User do\n  use MyApp.Base\nend\n")
             ]) == ["MyApp.User"]
    end
  end

  describe "build_specs/1 and defdelegate" do
    defp facade(line) do
      file("my_app/projects", """
      defmodule MyApp.Projects do
        alias MyApp.Projects.Links
        #{line}
      end
      """)
    end

    @links """
    defmodule MyApp.Projects.Links do
      @spec delete_link(map()) :: :ok | {:error, :not_found}
      def delete_link(_params), do: :ok
    end
    """

    test "a facade without a spec takes its target's entry" do
      specs =
        ProjectIndex.build_specs([
          facade("defdelegate delete_link(params), to: Links"),
          file("my_app/projects/links", @links)
        ])

      assert specs[{"MyApp.Projects", :delete_link, 1}] == false
      assert specs[{"MyApp.Projects.Links", :delete_link, 1}] == false
    end

    test "a facade's own spec keeps its entry" do
      own = "@spec delete_link(map()) :: :ok | {:error, Ecto.Changeset.t()}"

      specs =
        ProjectIndex.build_specs([
          facade(own <> "\n  defdelegate delete_link(params), to: Links"),
          file("my_app/projects/links", @links)
        ])

      assert specs[{"MyApp.Projects", :delete_link, 1}] == true
    end

    test "a facade defined in two files keeps the first file's target (filename order)" do
      target = fn name, ret ->
        file("my_app/#{String.downcase(name)}", """
        defmodule MyApp.#{name} do
          @spec delete_link(map()) :: :ok | {:error, #{ret}}
          def delete_link(_params), do: :ok
        end
        """)
      end

      dup = fn path, to ->
        file(path, """
        defmodule MyApp.Projects do
          defdelegate delete_link(params), to: MyApp.#{to}
        end
        """)
      end

      safe = target.("Safe", ":not_found")
      unsafe = target.("Unsafe", "Ecto.Changeset.t()")
      key = {"MyApp.Projects", :delete_link, 1}

      assert ProjectIndex.build_specs([dup.("b", "Unsafe"), dup.("a", "Safe"), safe, unsafe])[key] ==
               false

      assert ProjectIndex.build_specs([dup.("a", "Unsafe"), dup.("b", "Safe"), safe, unsafe])[key] ==
               true
    end

    # `MyApp.M0.f/1` delegates to `M1`, ..., `M<hops - 1>` to `MyApp.Target`, whose spec is safe.
    defp chain(hops) do
      target =
        file("my_app/target", """
        defmodule MyApp.Target do
          @spec f(map()) :: :ok | {:error, :not_found}
          def f(_), do: :ok
        end
        """)

      links =
        for i <- 0..(hops - 1) do
          to = if i == hops - 1, do: "MyApp.Target", else: "MyApp.M#{i + 1}"
          file("my_app/m#{i}", "defmodule MyApp.M#{i} do\n  defdelegate f(x), to: #{to}\nend\n")
        end

      ProjectIndex.build_specs([target | links])
    end

    test "a chain of up to 8 hops is followed, a longer one gives no entry" do
      assert chain(8)[{"MyApp.M0", :f, 1}] == false
      assert chain(9)[{"MyApp.M0", :f, 1}] == nil
      assert chain(9)[{"MyApp.M1", :f, 1}] == false
    end
  end
end
