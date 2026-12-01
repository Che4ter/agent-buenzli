defmodule PhoenixGuardrails.Credo.UnsafeApiTest do
  # Sets GUARDRAILS_BASELINE_FILE (a VM-wide env var read by Baseline.path/0) in one test, so
  # no other test module may run at the same time.
  use Credo.Test.Case, async: false

  alias PhoenixGuardrails.Credo.UnsafeApi

  @table [
    %{
      name: "sql",
      id: "UNSAFE-03",
      calls: [{"MyApp.Db.raw*", 0}, {"MyApp.Adapter.exec*", 1}],
      hard_when: :interpolated,
      hard_except: ["lib/maintenance.ex"],
      receivers: ["conn"],
      receiver_calls: ["raw", "raw!"]
    },
    %{name: "sql", id: "UNSAFE-04", locals: ["frag"]},
    %{name: "sql", id: "UNSAFE-04", locals: ["ident"], inside: ["frag"]},
    %{
      name: "sql",
      id: "UNSAFE-03",
      locals: ["run_sql"],
      uses: "MyApp.Schema.Change",
      except: ["priv/changes/"]
    },
    %{name: "atom", id: "UNSAFE-06", calls: ["Module.concat", "String.to_atom"]},
    %{name: "regex", id: "UNSAFE-15", non_literal_arg: 0, calls: ["Regex.compile"]}
  ]
  @classes %{"Traversal" => "path", "SQL" => "sql"}

  defp scan(source, filename \\ "lib/x.ex") do
    source
    |> to_source_file(filename)
    |> run_check(UnsafeApi, categories: @table, sobelow: @classes, placeholders: :allow)
  end

  # A function body around `code` with the Db alias in place.
  defp in_fun(code),
    do: "defmodule A do\n  alias MyApp.Db\n\n  def f(x) do\n#{code}\n  end\nend\n"

  defp raw(sql), do: "    Db.raw!(#{sql})"

  test "with the default table nothing but Sobelow skips is read" do
    "defmodule A do\n  def f(x), do: String.to_atom(x)\nend\n"
    |> to_source_file("lib/x.ex")
    |> run_check(UnsafeApi)
    |> refute_issues()
  end

  describe "SQL built at runtime" do
    test "an interpolated string is reported although a marker is present" do
      [issue] =
        scan(
          in_fun("""
              # unsafe-ok: sql: the name is checked upstream
              Db.raw!("DELETE FROM \#{x}")
          """)
        )

      assert issue.message =~ "UNSAFE-03"
      assert issue.message =~ "no marker exempts"
    end

    test "a concatenation with a variable is reported too" do
      assert [_] = scan(in_fun(raw(~s|"DELETE FROM " <> x|)))
    end

    test "in a hard_except path the same string is an ordinary marked site" do
      source =
        in_fun("""
            # unsafe-ok: sql: quoted identifiers from a closed list
            Db.raw!("DELETE FROM \#{x}")
        """)

      assert [] == scan(source, "lib/maintenance.ex")
    end

    test "a variable or a call as the statement is hard as well" do
      for arg <- ["sql", "build(x)"] do
        source = in_fun("    # unsafe-ok: sql: made elsewhere\n" <> raw(arg))
        assert [issue] = scan(source), arg
        assert issue.message =~ "no marker exempts it"
      end
    end

    test "an attribute and a chain of constants count as literals" do
      source = """
      defmodule A do
        alias MyApp.Adapter
        @stmt "SELECT 1"
        def f(c, sql) do
          Adapter.exec!(c, "SELECT " <> @stmt <> " one", [])
          Adapter.exec!(c, @stmt, [])
          Adapter.exec!(c, sql, [])
        end
      end
      """

      issues = scan(source)
      assert length(issues) == 3
      assert [%{line_no: 7}] = Enum.filter(issues, &(&1.message =~ "no marker exempts"))
    end

    test "a hard hit stays reported next to a marked ordinary hit on its line" do
      source =
        in_fun("""
            # unsafe-ok: sql: inner statement is a literal
            Db.raw!("SELECT \#{x}", [Db.raw!("SELECT 1")])
        """)

      assert [issue] = scan(source)
      assert issue.message =~ "no marker exempts it"
    end
  end

  describe "marked literal SQL" do
    test "an unmarked literal call asks for the sql marker" do
      [issue] = scan(in_fun(raw(~s|"VACUUM"|)))
      assert issue.message =~ "unsafe-ok: sql:"
      refute issue.message =~ "no marker exempts"
    end

    test "the marker above exempts" do
      assert [] ==
               scan(
                 in_fun("""
                     # unsafe-ok: sql: maintenance statement without a query API
                     Db.raw!("VACUUM")
                 """)
               )
    end

    test "a trailing marker exempts" do
      assert [] == scan(in_fun(raw(~s|"VACUUM"|) <> " # unsafe-ok: sql: maintenance"))
    end

    test "another category or another kind does not exempt" do
      for marker <- ["unsafe-ok: atom: other category", "rescue-ok: other kind"] do
        assert [_] = scan(in_fun("    # #{marker}\n" <> raw(~s|"VACUUM"|))), marker
      end
    end

    test "no reason, a code line in between, or a blank line in between does not exempt" do
      for gap <- [
            "    # unsafe-ok: sql:   \n",
            "    # unsafe-ok: sql: why\n    other = 1\n",
            "    # unsafe-ok: sql: why\n\n"
          ] do
        assert [_] = scan(in_fun(gap <> raw(~s|"VACUUM"|))), inspect(gap)
      end
    end

    test "a marker above a multi-line match covers the call that opens its right side" do
      direct =
        in_fun("""
            # unsafe-ok: sql: maintenance statement without a query API
            {:ok, res} =
              Db.raw!("VACUUM")
        """)

      nested =
        in_fun("""
            # unsafe-ok: sql: maintenance statement without a query API
            {:ok, res} =
              Enum.each(x, fn item ->
                Db.raw!("VACUUM")
              end)
        """)

      assert [] == scan(direct)
      assert [_] = scan(nested)
    end
  end

  test "a literal frag call is never hard and takes the sql marker" do
    source = """
    defmodule A do
      def f(q) do
        # unsafe-ok: sql: containment operator has no query-builder form
        where(q, [e], frag("? @> ?", e.data, ^%{}))
      end
    end
    """

    assert [] == scan(source)

    [issue] = scan(String.replace(source, ~r/    # unsafe-ok:[^\n]*\n/, ""))
    refute issue.message =~ "no marker exempts"
  end

  test "ident counts only inside frag" do
    source = """
    defmodule A do
      def f(q, name) do
        ident(name)
        where(q, [e], frag("? = 1", ident("col")))
      end
    end
    """

    issues = scan(source)
    assert issues |> Enum.map(& &1.trigger) |> Enum.sort() == ["frag", "ident"]
    assert Enum.all?(issues, &(&1.line_no == 4))
  end

  describe "variable receivers" do
    test "conn.raw! is seen like the module call, in a plain function and in a callback" do
      assert [issue] = scan(in_fun(~s|    conn.raw!("VACUUM")|))
      assert issue.trigger == "conn.raw!"

      assert [] ==
               scan(
                 in_fun("    # unsafe-ok: sql: maintenance statement\n    conn.raw(\"VACUUM\")")
               )

      callback = """
      defmodule A do
        def f(m, x) do
          Pipeline.step(m, :a, fn conn, _ -> conn.raw("DELETE FROM " <> x) end)
        end
      end
      """

      assert [hard] = scan(callback)
      assert hard.message =~ "no marker exempts it"
    end

    test "another variable name is not a receiver" do
      assert [] == scan(in_fun("    other.raw!(x)"))
    end
  end

  test "an atom conversion reports in its category and takes the atom marker" do
    [issue] = scan(in_fun("    String.to_atom(x)"))
    assert issue.message =~ "UNSAFE-06"
    assert issue.message =~ "(atom)"

    assert [] ==
             scan(
               in_fun("    # unsafe-ok: atom: closed set read from config\n    String.to_atom(x)")
             )
  end

  test "a call inside a module attribute is compile-time work and skipped" do
    assert [] ==
             scan("defmodule A do\n  @names Map.new([\"a\"], &{String.to_atom(&1), 1})\nend\n")
  end

  test "non_literal_arg reports only when that argument is not a literal" do
    assert [] == scan(in_fun(~s|    Regex.compile("^[a-z]+$")|))
    assert [_] = scan(in_fun("    Regex.compile(x)"))
  end

  test "uses: a local is reported only in modules that use the named module" do
    source = """
    defmodule C do
      use MyApp.Schema.Change
      def up, do: run_sql("CREATE EXTENSION ext")
    end
    """

    assert [] == scan(source, "priv/changes/1_c.exs")
    assert [issue] = scan(source)
    assert issue.message =~ "run_sql"
    assert [] == scan("defmodule A do\n  def f(x), do: run_sql(x)\nend\n")
  end

  describe "sobelow skips (UNSAFE-19)" do
    test "a skip comment without a marker is reported at its line" do
      source = """
      defmodule A do
        # sobelow_skip ["Traversal.FileModule"]
        def f(p), do: File.read(p)
      end
      """

      [issue] = scan(source)
      assert issue.message =~ "unsafe-ok: path:"
      assert issue.line_no == 2 and issue.trigger == "sobelow_skip"
    end

    test "a skip written as prose or as a trailing comment is not a skip" do
      source = """
      defmodule A do
        @moduledoc "Never write # sobelow_skip [\\"SQL.Query\\"] without a reason."
        def f(x), do: x # sobelow_skip ["SQL.Query"]
      end
      """

      assert [] == scan(source)
    end

    test "the marker may sit above or below the skip; another category or no reason fails" do
      below = """
      defmodule A do
        # sobelow_skip ["Traversal.FileModule"]
        # unsafe-ok: path: key generated by the server under a fixed root
        def f(p), do: File.read(p)
      end
      """

      above = """
      defmodule A do
        # unsafe-ok: path: key generated by the server under a fixed root
        # sobelow_skip ["Traversal.FileModule"]
        def f(p), do: File.read(p)
      end
      """

      assert [] == scan(below)
      assert [] == scan(above)
      assert [_] = scan(String.replace(below, "unsafe-ok: path:", "unsafe-ok: sql:"))

      assert [_] =
               scan(String.replace(below, "key generated by the server under a fixed root", ""))
    end

    test "a class missing from the map accepts a reasoned marker of any category" do
      source = """
      defmodule A do
        # sobelow_skip ["DOS.Other"]
        # unsafe-ok: bounded-input: the size is capped before the call
        def f(v), do: v
      end
      """

      assert [] == scan(source)

      assert [_] =
               scan(
                 String.replace(
                   source,
                   "  # unsafe-ok: bounded-input: the size is capped before the call\n",
                   ""
                 )
               )

      assert [_] = scan(String.replace(source, " the size is capped before the call", ""))
    end

    test "a @sobelow_skip attribute is read like the comment form" do
      bare = """
      defmodule A do
        @sobelow_skip ["SQL.Query"]
        def f(q), do: q
      end
      """

      [issue] = scan(bare)
      assert issue.message =~ "UNSAFE-19"
      assert issue.message =~ "unsafe-ok: sql:"
      assert issue.line_no == 2 and issue.trigger == "sobelow_skip"

      marked =
        String.replace(bare, "  @sobelow", "  # unsafe-ok: sql: closed table list\n  @sobelow")

      assert [] == scan(marked)
      assert [_] = scan(String.replace(marked, "unsafe-ok: sql:", "unsafe-ok: path:"))
      assert [_] = scan(String.replace(marked, "unsafe-ok: sql:", "rescue-ok:"))
    end

    test "every class of one attribute needs its own category" do
      source = """
      defmodule A do
        # unsafe-ok: sql: closed table list
        @sobelow_skip ["SQL.Query", "Traversal.FileModule"]
        def f(q), do: q
      end
      """

      assert [issue] = scan(source)
      assert issue.message =~ "sql, path"
    end
  end

  test "the per-file count holds hits, asks to lower when it is too high, never covers a hard site" do
    dir = System.tmp_dir!() |> Path.join("ua_count_#{System.unique_integer([:positive])}")
    File.mkdir_p!(dir)
    path = Path.join(dir, "baseline.exs")
    File.write!(path, ~s|%{"UnsafeApi" => %{"lib/x.ex" => 1}}|)
    System.put_env("GUARDRAILS_BASELINE_FILE", path)

    try do
      assert [] == scan(in_fun("    String.to_atom(x)"))
      assert [issue] = scan("defmodule A do\nend\n")
      assert issue.message =~ "baseline"

      issues = scan(in_fun(~s|    Db.raw!("SELECT \#{x}")|))
      assert Enum.any?(issues, &(&1.message =~ "no marker exempts"))
    after
      System.delete_env("GUARDRAILS_BASELINE_FILE")
      File.rm_rf!(dir)
    end
  end

  test "alias __MODULE__.X does not crash the check and resolves to the module" do
    source = """
    defmodule Acme.Repo2 do
      alias __MODULE__.Db
      alias __MODULE__.{Other}

      def f(x), do: Db.raw!("DELETE FROM \#{x}")
      def g(x), do: Other.run(x)
    end
    """

    table = [%{name: "sql", id: "UNSAFE-03", calls: [{"Acme.Repo2.Db.raw*", 0}]}]

    assert [%{line_no: 5}] =
             source
             |> to_source_file("lib/x.ex")
             |> run_check(UnsafeApi, categories: table, sobelow: @classes)
  end

  test "a category table still at the MyApp placeholder reports once on line 1" do
    assert [%{line_no: 1, message: message}] =
             "defmodule A do\n  def f(x), do: String.to_atom(x)\nend\n"
             |> to_source_file("lib/x.ex")
             |> run_check(UnsafeApi, categories: @table, sobelow: @classes)

    assert message =~ "UnsafeApi" and message =~ ":categories"
  end
end
