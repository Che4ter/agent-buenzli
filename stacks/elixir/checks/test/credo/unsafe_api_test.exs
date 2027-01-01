defmodule Buenzli.Credo.UnsafeApiTest do
  # Sets BUENZLI_BASELINE_FILE (a VM-wide env var read by Baseline.path/0) in one test, so
  # no other test module may run at the same time.
  use Credo.Test.Case, async: false

  alias Buenzli.Credo.UnsafeApi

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
  # The shipped `sobelow:` map of config.credo.exs.example, read here so that a drift between
  # the example and these tests fails.
  {example, _} = Code.eval_file("config.credo.exs.example")

  @example_params hd(
                    for %{checks: %{extra: extra}} <- example.configs,
                        {Buenzli.Credo.UnsafeApi, params} <- extra,
                        do: params
                  )
  @classes @example_params[:sobelow]

  # Every class of Sobelow 0.19.0 (`lib/sobelow.ex` `get_mod/1`), written from the Hex tarball.
  @sobelow_classes "../fixtures/sobelow_classes_0.19.0.txt"
                   |> Path.expand(__DIR__)
                   |> File.read!()
                   |> String.split("\n", trim: true)
                   |> Enum.reject(&String.starts_with?(&1, "#"))

  test "sobelow map names only real classes" do
    assert length(@sobelow_classes) == 59
    assert "DOS.Tar" in @sobelow_classes and "Crypto.WeakHash" in @sobelow_classes

    for key <- Map.keys(@classes) do
      assert key in @sobelow_classes or
               Enum.any?(@sobelow_classes, &String.starts_with?(&1, key <> ".")),
             "sobelow: #{inspect(key)} is no Sobelow 0.19.0 class or class prefix"
    end

    for {class, category} <- [
          {"Crypto.WeakHash", "weak-hash"},
          {"DOS.ModuleConcat", "atom"},
          {"DOS.Regex", "regex"},
          {"DOS.Tar", "decompression"},
          {"DOS.Zip", "decompression"},
          {"DOS.Decompression", "decompression"},
          {"DOS.CompressedFile", "decompression"}
        ] do
      assert @classes[class] == category, "#{class} must map to #{category}"
    end
  end

  test "the tests read the shipped sobelow map" do
    assert @classes["SQL"] == "sql" and @classes["Traversal"] == "path"
    assert @classes["Misc.FilePath"] == "path"
    refute Map.has_key?(@classes, "Config.CSRF")
  end

  defp scan(source, filename \\ "lib/x.ex") do
    source
    |> to_source_file(filename)
    |> run_check(UnsafeApi, categories: @table, sobelow: @classes, placeholders: :allow)
  end

  # A function body around `code` with the Db alias in place.
  defp in_fun(code),
    do: "defmodule A do\n  alias MyApp.Db\n\n  def f(x) do\n#{code}\n  end\nend\n"

  defp raw(sql), do: "    Db.raw!(#{sql})"

  test "the shipped table reports identifier and constant inside a fragment, not splice" do
    source = """
    defmodule A do
      def f(q, ids, name) do
        where(q, [p], fragment(
          "? in (?)",
          identifier(^name),
          splice(^ids)
        ))

        where(q, [p], fragment("? in (?)", p.id, splice([constant(^name), p.id])))
      end
    end
    """

    triggers =
      source
      |> to_source_file("lib/x.ex")
      |> run_check(UnsafeApi, Keyword.put(@example_params, :placeholders, :allow))
      |> Enum.map(& &1.trigger)
      |> Enum.sort()

    assert triggers == ["constant", "fragment", "fragment", "identifier"]
  end

  test "with the default table nothing but Sobelow skips is read" do
    "defmodule A do\n  def f(x), do: String.to_atom(x)\nend\n"
    |> to_source_file("lib/x.ex")
    |> run_check(UnsafeApi)
    |> refute_issues()
  end

  describe "explain text" do
    test "explanation describes the config comments as Credo reads them" do
      text = UnsafeApi.explanations()[:check]
      assert text =~ "naming this check"
      refute text =~ "without a `credo:disable-for-this-file` comment"
    end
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

  describe "atom rows: compile-time and bounded conversions (UNSAFE-06)" do
    test "a macro body outside quote and a quoted conversion of a literal are skipped" do
      source = """
      defmodule A do
        defmacro field(name) do
          key = String.to_atom(name)
          quote do: unquote(key)
        end

        def build do
          quote do
            String.to_atom("fixed")
          end
        end
      end
      """

      assert [] == scan(source)
    end

    test "a quoted conversion of unquote(<non-literal>) or an outside variable is reported" do
      assert [_] =
               scan(
                 "defmodule A do\n  defmacro m(x), do: quote(do: String.to_atom(unquote(x)))\nend\n"
               )

      source = """
      defmodule A do
        def build(n) do
          quote do
            String.to_atom(unquote(n))
          end
        end

        defmacro v(_x) do
          quote do
            String.to_atom(var)
          end
        end
      end
      """

      assert [_, _] = scan(source)
    end

    test "a def inside a module-level if, unless, case or for keeps a runtime conversion" do
      source = """
      defmodule A do
        if Code.ensure_loaded?(Other) do
          def f(x), do: String.to_atom(x)
        end

        for name <- [:a, :b] do
          def unquote(name)(arg), do: String.to_atom(arg)
        end

        unless false do
          defp g(y), do: String.to_atom(y)
        end
      end
      """

      assert [_, _, _] = scan(source)
    end

    test "a bounded variable rebound after the guard is no longer bounded" do
      source = """
      defmodule A do
        def f(x) when x in ["a"] do
          x = g()
          String.to_atom(x)
        end
      end
      """

      assert [_] = scan(source)
    end

    test "a rebinding nested in a call argument ends the bound" do
      source = """
      defmodule A do
        def f(x) when x in ["a"] do
          log(x = g())
          String.to_atom(x)
        end
      end
      """

      assert [_] = scan(source)
    end

    test "a clause that binds the bounded name again ends the bound inside it" do
      for body <- [
            "for x <- g(), do: String.to_atom(x)",
            "for {x, 1} when x != 2 <- g(), do: String.to_atom(x)",
            "for <<x::binary-size(2) <- g()>>, do: String.to_atom(x)",
            "for y <- g(), x = h(y), do: String.to_atom(x)",
            "for y <- g(), reduce: 0 do x -> String.to_atom(x) end",
            "with {:ok, x} <- g(), do: String.to_atom(x)",
            "with x = g(), do: String.to_atom(x)",
            "with :ok <- g() do 1 else x -> String.to_atom(x) end",
            "Enum.map(g(), fn x -> String.to_atom(x) end)",
            "Enum.reduce(g(), 0, fn x, _ -> String.to_atom(x) end)",
            "Enum.reduce(g(), 0, fn x, y when y > 1 -> String.to_atom(x) end)",
            "case g() do %{a: x} -> String.to_atom(x) end",
            "case g() do x when x != 1 -> String.to_atom(x) end",
            "receive do {:go, x} -> String.to_atom(x) end",
            "if x = g(), do: String.to_atom(x)"
          ] do
        assert [_] =
                 scan(
                   "defmodule A do\n  def f(x) when x in [\"a\"] do\n    #{body}\n  end\nend\n"
                 ),
               body
      end
    end

    test "a clause that does not bind the name again, and what follows one that does, stay bounded" do
      for body <- [
            "for y <- g(x), do: {y, String.to_atom(x)}",
            "for x <- String.to_atom(x), do: x",
            "with {:ok, y} <- g(), do: {y, String.to_atom(x)}",
            "with {:ok, x} <- g(), do: x, else: (_ -> String.to_atom(x))",
            "Enum.map(g(), fn y -> {y, String.to_atom(x)} end)",
            "case g() do ^x -> String.to_atom(x) end",
            "cond do h(x) -> String.to_atom(x) end",
            "(Enum.each(g(), fn x -> h(x) end); String.to_atom(x))"
          ] do
        assert [] ==
                 scan(
                   "defmodule A do\n  def f(x) when x in [\"a\"] do\n    #{body}\n  end\nend\n"
                 ),
               body
      end
    end

    test "a variable bound to a literal list bounds like the list, until it is bound again" do
      function = fn body -> "defmodule A do\n  def f(x) do\n    #{body}\n  end\nend\n" end

      for body <- [
            "levels = ~w(a b); if x in levels, do: String.to_atom(x)",
            "levels = [\"a\"]; if y = g(x) do if y in levels do String.to_atom(y) end end",
            "levels = [\"a\"]; case x do y when y in levels -> String.to_atom(y) end"
          ],
          do: assert([] == scan(function.(body)), body)

      for body <- [
            "levels = g(); if x in levels, do: String.to_atom(x)",
            "levels = [\"a\"]; levels = g(levels); if x in levels, do: String.to_atom(x)",
            "levels = [\"a\"]; for levels <- g(), do: if(x in levels, do: String.to_atom(x))",
            "if x in levels, do: String.to_atom(x)"
          ],
          do: assert([_] = scan(function.(body)), body)
    end

    test "a bound ends wherever the code before a conversion binds its name or its list again" do
      function = fn body -> "defmodule A do\n  def f(x) do\n    #{body}\n  end\nend\n" end
      use_it = "if x in levels, do: String.to_atom(x)"

      for body <- [
            "prev = levels = g(); #{use_it}",
            "assert({:ok, levels} = g()); #{use_it}",
            "if levels = g(), do: log(levels); #{use_it}",
            "case (levels = g()) do _ -> :ok end; #{use_it}",
            "{a, b} = {1, levels = g()}; #{use_it}",
            "if is_nil(levels = g()), do: 1, else: (#{use_it})",
            "case levels = g() do _ -> #{use_it} end",
            "with {:ok, _} <- h(levels = g()), do: (#{use_it})",
            "(levels = g()) && (#{use_it})"
          ],
          do: assert([_] = scan(function.("levels = ~w(a b); " <> body)), body)

      for body <- [
            "run(fn -> levels = g() end); #{use_it}",
            "if x, do: (levels = g()); #{use_it}",
            "for y <- (levels = g()), do: y; #{use_it}"
          ],
          do: assert([] == scan(function.("levels = ~w(a b); " <> body)), body)
    end

    test "the bound of a converted name ends in the same places" do
      function = fn body ->
        "defmodule A do\n  def f(x) when x in [\"a\"] do\n    #{body}\n  end\nend\n"
      end

      for body <- [
            "y = x = g(); String.to_atom(x)",
            "case x = g() do _ -> String.to_atom(x) end",
            "log(x = g()); String.to_atom(x)",
            "for <<x::binary-size(4), _::8 <- g()>>, do: String.to_atom(x)",
            "with [a: 1], x <- g(), do: String.to_atom(x)",
            "with [], x <- g(), do: String.to_atom(x)"
          ],
          do: assert([_] = scan(function.(body)), body)

      for body <- [
            "receive do :go -> 1 after x -> String.to_atom(x) end",
            "case g() do <<_::size(x), _::bits>> -> String.to_atom(x) end"
          ],
          do: assert([] == scan(function.(body)), body)
    end

    test "a conversion at module-body level or in a module-level for over literals is skipped" do
      source = """
      defmodule A do
        Module.concat(A, "Static")

        for name <- ["open", "closed"] do
          def unquote(String.to_atom(name <> "?"))(s), do: s == unquote(name)
        end
      end
      """

      assert [] == scan(source)
    end

    test "a conversion of a variable guarded by `in` a literal list is bounded and skipped" do
      source = """
      defmodule A do
        def by_guard(s) when s in ["open", "closed"], do: String.to_atom(s)

        def by_if(s) do
          if s in ~w[open closed] do
            String.to_atom(s)
          end
        end

        def by_case(s) do
          case s do
            v when is_binary(v) and v in ["open", "closed"] -> String.to_atom(v)
            _ -> nil
          end
        end
      end
      """

      assert [] == scan(source)
    end

    test "runtime conversions are still reported" do
      source = """
      defmodule A do
        def plain(s) when is_binary(s), do: String.to_atom(s)

        def other_list(s, allowed) do
          if s in allowed do
            String.to_atom(s)
          else
            String.to_atom(s)
          end
        end

        def other_var(s, t) when s in ["a"], do: String.to_atom(t)
      end
      """

      assert [_, _, _, _] = scan(source)
    end

    test "a test body is runtime code, not module-body level" do
      source = """
      defmodule ATest do
        use ExUnit.Case

        describe "d" do
          test "t", %{x: x} do
            String.to_atom(x)
          end
        end
      end
      """

      assert [_] = scan(source, "test/support/a_test.ex")
    end

    test "other rows still report in a macro body" do
      source = "defmodule A do\n  alias MyApp.Db\n\n  defmacro m(q), do: Db.raw!(q)\nend\n"
      assert [_] = scan(source)
    end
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

  test "uses: an aliased `use` counts by its full name, a namesake does not" do
    body = "  use Change\n  def up, do: run_sql(\"CREATE EXTENSION ext\")\nend\n"

    assert [issue] = scan("defmodule C do\n  alias MyApp.Schema.Change\n" <> body)
    assert issue.message =~ "run_sql"
    assert [] == scan("defmodule C do\n  alias MyApp.Other.Change\n" <> body)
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
      assert issue.message =~ "`# unsafe-ok: sql: <reason>`"
      assert issue.message =~ "`# unsafe-ok: path: <reason>`"
      refute issue.message =~ "sql, path"
    end

    test "two marker lines in one comment block cover a skip with two classes" do
      source = """
      defmodule A do
        # unsafe-ok: sql: closed table list
        # unsafe-ok: path: key generated by the server under a fixed root
        @sobelow_skip ["SQL.Query", "Traversal.FileModule"]
        def f(q), do: q
      end
      """

      assert [] == scan(source)
      assert [_] = scan(String.replace(source, "  # unsafe-ok: path:", "  # note: path:"))
    end

    test "a Misc.FilePath skip wants a path marker" do
      source = """
      defmodule A do
        # sobelow_skip ["Misc.FilePath"]
        # unsafe-ok: path: joined under a fixed root
        def f(p), do: p
      end
      """

      assert [] == scan(source)
      assert [issue] = scan(String.replace(source, "unsafe-ok: path:", "unsafe-ok: sql:"))
      assert issue.message =~ "`# unsafe-ok: path: <reason>`"
    end

    test "an unmapped class names the sobelow param in the message" do
      source = """
      defmodule A do
        # sobelow_skip ["DOS.Other"]
        def f(v), do: v
      end
      """

      assert [issue] = scan(source)
      assert issue.message =~ "`sobelow:`"
      assert issue.message =~ "# unsafe-ok: <category>: <reason>"
    end
  end

  test "the per-file count holds hits, asks to lower when it is too high, never covers a hard site" do
    dir = System.tmp_dir!() |> Path.join("ua_count_#{System.unique_integer([:positive])}")
    File.mkdir_p!(dir)
    path = Path.join(dir, "baseline.exs")
    File.write!(path, ~s|%{"UnsafeApi" => %{"lib/x.ex" => 1}}|)
    System.put_env("BUENZLI_BASELINE_FILE", path)

    try do
      assert [] == scan(in_fun("    String.to_atom(x)"))
      assert [issue] = scan("defmodule A do\nend\n")
      assert issue.message =~ "baseline"

      issues = scan(in_fun(~s|    Db.raw!("SELECT \#{x}")|))
      assert Enum.any?(issues, &(&1.message =~ "no marker exempts"))
    after
      System.delete_env("BUENZLI_BASELINE_FILE")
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

  describe "the example table" do
    defp example_categories do
      {config, _} = Code.eval_file("config.credo.exs.example")

      [categories] =
        for %{checks: %{extra: extra}} <- config.configs,
            {UnsafeApi, params} <- extra,
            do: params[:categories]

      categories
    end

    defp scan_example(source) do
      source
      |> to_source_file("lib/x.ex")
      |> run_check(UnsafeApi, categories: example_categories(), placeholders: :allow)
    end

    for call <- ~w[:zstd.decompress(b) :zip.unzip(b) :zlib.gunzip(b) :erl_tar.extract(b)] do
      test "#{call} reports in decompression and takes its marker" do
        [issue] = scan_example(in_fun("    #{unquote(call)}"))
        assert issue.message =~ "UNSAFE-17" and issue.message =~ "(decompression)"

        assert [] ==
                 scan_example(
                   in_fun(
                     "    # unsafe-ok: decompression: size-capped stream\n    #{unquote(call)}"
                   )
                 )
      end
    end

    for call <-
          ~w[:zlib.gzip(b) :zlib.compress(b) :zlib.zip(b) :zlib.deflate(z,b) :zlib.deflateEnd(z) :zlib.inflateEnd(z) :zlib.close(z) :zip.create(n,fs) :zip.zip(n,fs) :erl_tar.create(n,fs) :erl_tar.add(t,f,n) :zstd.compress(b)] do
      test "#{call} is compression or cleanup, not decompression: not reported" do
        assert [] == scan_example(in_fun("    #{unquote(call)}"))
      end
    end

    for call <- ~w[String.to_unsafe_atom(x) List.to_unsafe_atom(x)] do
      test "#{call} reports in atom" do
        [issue] = scan_example(in_fun("    #{unquote(call)}"))
        assert issue.message =~ "UNSAFE-06" and issue.message =~ "(atom)"
      end
    end

    # The example table without its `fragment` row: a policy that allows compile-time literal
    # fragments without a marker.
    defp scan_policy(source) do
      source
      |> to_source_file("lib/x.ex")
      |> run_check(UnsafeApi,
        categories: Enum.reject(example_categories(), &(&1[:locals] == ["fragment"])),
        placeholders: :allow
      )
    end

    test "the comment above the fragment row explains the literal-fragment policy" do
      assert File.read!("config.credo.exs.example") =~
               "A project whose policy allows compile-time literal fragments without a marker drops the next"
    end

    test "a literal fragment: one UNSAFE-04 issue with the table, none under the policy" do
      source = in_fun(~S|    from(r in "rows", where: fragment("lower(?)", r.name) == ^x)|)
      assert [issue] = scan_example(source)
      assert issue.message =~ "UNSAFE-04"
      assert [] == scan_policy(source)
    end

    test "an identifier inside a fragment is still reported under the policy" do
      source =
        in_fun(~S|    from(r in "rows", where: fragment("? = ?", identifier(^x), ^x))|)

      assert [issue] = scan_policy(source)
      assert issue.message =~ "UNSAFE-04"
    end

    # A second repo, and a repo named by its last segment: a `use` may inject that alias.
    for call <- ~w[MyApp.Repo MyApp.ReadRepo MyApp.Repo.Replica.Repo Repo IngestRepo] do
      test "raw SQL through #{call} reports, and takes its marker as a literal" do
        source = in_fun(~s|    #{unquote(call)}.query!("SELECT 1")|)
        assert [issue] = scan_example(source)
        assert issue.message =~ "UNSAFE-03"

        marker = "    # unsafe-ok: sql: the planner needs it\n"
        assert [] == scan_example(in_fun(marker <> ~s|    #{unquote(call)}.query!("SELECT 1")|))

        assert [hard] =
                 scan_example(in_fun(marker <> ~s|    #{unquote(call)}.query!("SELECT \#{x}")|))

        assert hard.message =~ "no marker exempts it"
      end
    end

    for call <- [
          "MyApp.Repo.all(q)",
          "MyApp.Reports.query(q)",
          "Repository.query(q)",
          "MyApp.UserRepo.query_active(q)"
        ] do
      test "#{call} is no raw SQL" do
        assert [] == scan_example(in_fun("    #{unquote(call)}"))
      end
    end

    test "dynamic SQL is still reported under the policy" do
      source = in_fun(~S|    MyApp.Repo.query!("SELECT * FROM t WHERE id = #{x}")|)
      assert [issue] = scan_policy(source)
      assert issue.message =~ "UNSAFE-03"
    end
  end

  describe "detectors" do
    @all_detectors [:redirect, :ssrf, :timing, :path, :html, :weak_hash]

    defp detect(source, detectors \\ @all_detectors, filename \\ "lib/x.ex") do
      source
      |> to_source_file(filename)
      |> run_check(UnsafeApi,
        categories: @table,
        sobelow: Map.put(@classes, "XSS", "html"),
        placeholders: :allow,
        detectors: detectors
      )
    end

    # One site per detector, each in its own function of one module.
    @every_shape """
    defmodule MyAppWeb.Sample do
      import Phoenix.Controller
      import Phoenix.HTML

      def a(conn, params), do: redirect(conn, external: params["to"])
      def b(url), do: Req.get!(url)
      def c(token, given), do: token == given
      def d(params), do: File.read!(Path.join("/srv", params["name"]))
      def e(body), do: raw(body)
      def f(data), do: :crypto.hash(:md5, data)
      def g(x), do: {:safe, x}
    end
    """

    test "default params: weak_hash, ssrf, redirect and html are reported; timing and path are not" do
      expected = [
        {5, "redirect"},
        {6, "ssrf"},
        {9, "html"},
        {10, "weak-hash"},
        {11, "html"}
      ]

      issues =
        @every_shape
        |> to_source_file("lib/x.ex")
        |> run_check(UnsafeApi, categories: @table, sobelow: @classes, placeholders: :allow)

      assert Enum.map(issues, &{&1.line_no, category(&1)}) == expected

      issues = @every_shape |> to_source_file("lib/x.ex") |> run_check(UnsafeApi)
      assert Enum.map(issues, &{&1.line_no, category(&1)}) == expected
    end

    test "detectors: [] turns every detector off" do
      assert [] == detect(@every_shape, [])
    end

    test "all detectors on: one issue per shape, each in its UNSAFE-02 category" do
      issues = detect(@every_shape)

      assert Enum.map(issues, &{&1.line_no, category(&1)}) == [
               {5, "redirect"},
               {6, "ssrf"},
               {7, "timing"},
               {8, "path"},
               {9, "html"},
               {10, "weak-hash"},
               {11, "html"}
             ]
    end

    test "an unknown detector reports once on line 1" do
      assert [%{line_no: 1, message: message}] = detect(@every_shape, [:redirect, :xss])
      assert message =~ ":xss" and message =~ "detectors"
    end

    defp category(issue), do: Regex.run(~r/\(([a-z-]+)\)/, issue.message) |> Enum.at(1)

    # `{detector, category, hit code, non-hit code (literal argument)}`
    @shapes [
      {:redirect, "redirect", ~S|redirect(conn, external: params["to"])|,
       ~S|redirect(conn, external: "https://example.com/help")|},
      {:redirect, "redirect", ~S|Phoenix.LiveView.push_navigate(socket, external: x)|,
       ~S|Phoenix.LiveView.push_navigate(socket, to: x)|},
      {:redirect, "redirect", ~S|Phoenix.LiveView.redirect(socket, external: url)|,
       ~S|Phoenix.LiveView.redirect(socket, external: @help_url)|},
      {:ssrf, "ssrf", ~S|Req.get(url)|, ~S|Req.get("https://example.com/feed")|},
      {:ssrf, "ssrf", ~S|Req.post!(url: x, json: body)|,
       ~S|Req.post!(url: "https://example.com/hook", json: body)|},
      {:ssrf, "ssrf", ~S|Req.request(method: :get, url: "https://" <> host)|,
       ~S|Req.request(method: :get, url: "https://example.com")|},
      {:ssrf, "ssrf", ~S|:httpc.request(url)|, ~S|:httpc.request(~c"https://example.com")|},
      {:ssrf, "ssrf", ~S|:httpc.request(:get, {url, []}, [], [])|,
       ~S|:httpc.request(:get, {~c"https://example.com", []}, [], [])|},
      {:ssrf, "ssrf", ~S|Finch.build(:get, url)|, ~S|Finch.build(:get, "https://example.com")|},
      {:timing, "timing", ~S|token == given|, ~S|token == nil|},
      {:timing, "timing", ~S|x.api_secret != expected|, ~S|x.api_secret != ""|},
      {:timing, "timing", ~S|hmac === computed|, ~S|hmac === @empty_hmac|},
      {:timing, "timing", ~S|given !== signature|, ~S|:none !== signature|},
      {:path, "path", ~S|File.read!(Path.join(root, params["name"]))|,
       ~S|File.read!(Path.join([:code.priv_dir(:my_app), "static", "x.txt"]))|},
      {:path, "path", ~S|File.write(params["path"], data)|, ~S|File.write("tmp/out.txt", data)|},
      {:path, "path", ~S|File.rm(Path.join(dir, conn.params["name"]))|,
       ~S|File.rm(Path.join(__DIR__, "x"))|},
      {:path, "path", ~S|File.cp!(@source, upload_params["dest"])|, ~S|File.cp!(@source, @dest)|},
      {:html, "html", ~S|raw(body)|, ~S|raw("&nbsp;")|},
      {:html, "html", ~S|Phoenix.HTML.raw(x.body)|, ~S|Phoenix.HTML.raw(@trusted_snippet)|},
      {:html, "html", ~S|{:safe, html}|, ~S|{:safe, "<br>"}|},
      {:weak_hash, "weak-hash", ~S|:crypto.hash(:md5, data)|, ~S|:crypto.hash(:sha256, data)|},
      {:weak_hash, "weak-hash", ~S[:sha |> :crypto.hash(data)],
       ~S[:sha256 |> :crypto.hash(data)]},
      {:weak_hash, "weak-hash", ~S|:crypto.mac(:hmac, :sha, key, data)|,
       ~S|:crypto.mac(:hmac, :sha256, key, data)|},
      {:weak_hash, "weak-hash", ~S|:erlang.md5(data)|, ~S|:crypto.hash(:sha3_256, data)|}
    ]

    for {{detector, cat, hit, miss}, i} <- Enum.with_index(@shapes) do
      test "#{detector} #{i}: hit `#{hit}`" do
        assert [issue] = detect(in_fun("    #{unquote(hit)}"), [unquote(detector)])
        assert issue.line_no == 5
        assert category(issue) == unquote(cat)
        assert issue.message =~ "# unsafe-ok: #{unquote(cat)}: <reason>"
      end

      test "#{detector} #{i}: non-hit `#{miss}` (a literal argument)" do
        assert [] == detect(in_fun("    #{unquote(miss)}"), [unquote(detector)])
      end

      test "#{detector} #{i}: marker `# unsafe-ok: #{cat}:` silences" do
        source = in_fun("    # unsafe-ok: #{unquote(cat)}: checked upstream\n    #{unquote(hit)}")
        assert [] == detect(source, [unquote(detector)])
      end

      test "#{detector} #{i}: a marker of another category does not silence" do
        source = in_fun("    # unsafe-ok: cmd: checked upstream\n    #{unquote(hit)}")
        assert [_] = detect(source, [unquote(detector)])
      end
    end

    test "server-built tmp path is not reported" do
      source = in_fun("    p = Path.join(System.tmp_dir!(), \"x\")\n    File.write!(p, x)")
      assert [] == detect(source, [:path])
    end

    test "priv_dir join is not reported" do
      source = """
      defmodule MyAppWeb.SampleController do
        def show(conn, %{"name" => name}) do
          key = Ecto.UUID.generate()
          File.read!(Path.join([:code.priv_dir(:my_app), "static", key]))
          File.read!(Path.join(Application.app_dir(:my_app, "priv"), @name))
          send_resp(conn, 200, name)
        end
      end
      """

      assert [] == detect(source, [:path])
    end

    test "param segment in File.read is reported" do
      source = """
      defmodule MyAppWeb.SampleLive do
        def handle_event("open", %{"name" => name}, socket) do
          File.read(Path.join(@root, name))
          {:noreply, socket}
        end
      end
      """

      assert [%{line_no: 3} = issue] = detect(source, [:path])
      assert category(issue) == "path"
    end

    test "param bound to a variable, then joined, is reported" do
      source = """
      defmodule MyAppWeb.SampleController do
        def show(conn, params) do
          name = Map.get(params, "name")
          path = Path.join(@root, name)
          send_file(conn, 200, path)
          File.read!(path)
        end
      end
      """

      assert [%{line_no: 6}] = detect(source, [:path])
    end

    test "conn.params segment is reported" do
      source = """
      defmodule MyAppWeb.SamplePlug do
        def call(conn, _opts) do
          File.read!(Path.join(@root, conn.params["file"]))
          File.stat!(conn.path_params["file"])
          conn
        end
      end
      """

      assert [%{line_no: 3}, %{line_no: 4}] = detect(source, [:path])
    end

    test "path: an argument of a function that is no web handler is not outside data" do
      assert [] == detect(in_fun("    File.read!(Path.join(dir, x))"), [:path])
    end

    test "path: what a `case` takes out of an answer is not followed, a match is" do
      function = fn body ->
        "defmodule A do\n  def show(conn, params) do\n    #{body}\n  end\nend\n"
      end

      by_case = "case call(params) do\n{:ok, path} -> File.read!(path)\nend"
      by_match = "{:ok, path} = call(params)\nFile.read!(path)"

      assert [] == detect(function.(by_case), [:path])
      assert [%{line_no: 4}] = detect(function.(by_match), [:path])
    end

    test "path: Path.safe_relative ends the trace" do
      source = """
      defmodule MyAppWeb.SampleLive do
        def mount(params, _session, socket) do
          {:ok, rel} = Path.safe_relative(params["file"], @root)
          File.read!(Path.join(@root, rel))
          {:ok, socket}
        end
      end
      """

      assert [] == detect(source, [:path])
    end

    test "path: Path.safe_join ends the trace of the joined path, Path.join does not" do
      source = """
      defmodule MyAppWeb.SampleLive do
        def mount(params, _session, socket) do
          {:ok, path} = Path.safe_join(@root, params["file"])
          File.read!(path)
          File.read!(Path.join(@root, params["file"]))
          {:ok, socket}
        end

        def handle_event("open", %{"name" => name}, socket) do
          with {:ok, path} <- @root |> Path.safe_join(name), do: File.read(path)

          case Path.safe_join(@root, name) do
            {:ok, path} -> File.read(path)
            :error -> File.read(Path.join(@root, name))
          end

          {:noreply, socket}
        end
      end
      """

      assert [%{line_no: 5}, %{line_no: 14}] = detect(source, [:path])
    end

    test "path: Path.safe_join does not check its root, so data there is reported" do
      source = """
      defmodule MyAppWeb.SampleLive do
        def mount(params, _session, socket) do
          {:ok, path} = Path.safe_join(params["dir"], "index.html")
          File.read!(path)
          {:ok, socket}
        end
      end
      """

      assert [%{line_no: 4}] = detect(source, [:path])
    end

    test "a sobelow_skip comment above a function covers the sites in it" do
      source = """
      defmodule A do
        # sobelow_skip ["XSS.Raw"]
        def f(body) do
          x = 1
          raw(body)
        end
      end
      """

      assert [%{line_no: 2, trigger: "sobelow_skip"}] = detect(source, [:html])
    end

    test "a non-list detectors value reports once on line 1" do
      assert [%{line_no: 1, message: message}] = detect(@every_shape, :html)
      assert message =~ "detectors" and message =~ "list"
    end

    test "html: a local raw/1 shadows Phoenix.HTML.raw/1" do
      source = """
      defmodule A do
        def f(x), do: raw(x)

        defp raw(text), do: String.upcase(text)
      end
      """

      assert [] == detect(source, [:html])

      public_raw = "defmodule A do\n  def f(x), do: raw(x)\n  def raw(a), do: a\nend\n"
      assert [] == detect(public_raw, [:html])
    end

    test "html: a raw/1 of one module does not shadow the raw/1 call of another module" do
      source = """
      defmodule A do
        import Phoenix.HTML

        def f(x), do: raw(x)
      end

      defmodule B do
        defp raw(text), do: String.upcase(text)

        def g(x), do: raw(x)
      end
      """

      assert [%{trigger: "raw/1", line_no: 4}] = detect(source, [:html])
    end

    test "html: a local raw of another arity, or no local raw, still reports" do
      other = """
      defmodule A do
        def f(x), do: raw(x)

        defp raw(a, b), do: a <> b
      end
      """

      assert [%{trigger: "raw/1"}] = detect(other, [:html])
      assert [%{trigger: "raw/1"}] = detect(in_fun("    raw(body)"), [:html])
    end

    test "html: Phoenix.HTML.raw/1 stays reported next to a local raw/1" do
      source = """
      defmodule A do
        def f(x), do: Phoenix.HTML.raw(x)

        defp raw(text), do: text
      end
      """

      assert [%{trigger: "Phoenix.HTML.raw/1"}] = detect(source, [:html])
    end

    test "html: a keyword pair `safe:` is no {:safe, _} tuple" do
      source = in_fun("    foo(x, safe: x)\n    Keyword.merge(x, safe: x[:y])")
      assert [] == detect(source, [:html])
    end

    test "timing: a digest is a content hash, not a secret word" do
      source = in_fun("    digest == other\n    x.content_digest != given\n    digests === list")
      assert [] == detect(source, [:timing])
      assert [_] = detect(in_fun("    signature == other"), [:timing])
    end

    test "timing: a comparison with a name, slug or id side compares identifiers" do
      for code <- [
            "token_slug == slug",
            "token.name != expected",
            "secret_name === given",
            "token[:slug] == x"
          ] do
        assert [] == detect(in_fun("    #{code}"), [:timing]), code
      end

      assert [_] = detect(in_fun("    token == given_value"), [:timing])
      assert [_] = detect(in_fun("    token == session_id"), [:timing])
      assert [_] = detect(in_fun("    token == page.slug"), [:timing])
      assert [_] = detect(in_fun("    signature == other_id"), [:timing])
      assert [_] = detect(in_fun("    session.token == cookie_token"), [:timing])
    end

    test "html: {:safe, x} as a pattern is not a built value" do
      source = """
      defmodule A do
        def head({:safe, x}, y) when is_list(x), do: y
        def body(v) do
          {:safe, x} = v
          case v do
            {:safe, inner} -> inner
          end
          fn {:safe, z} -> z end
          with {:safe, w} <- v, do: w
        end
      end
      """

      assert [] == detect(source, [:html])
      assert [_] = detect(in_fun("    {:safe, x}"), [:html])
    end

    test "timing: mac is no secret word (mac_address)" do
      assert [] == detect(in_fun("    a.mac_address == b or mac == other"), [:timing])
      assert [_] = detect(in_fun("    hmac == other"), [:timing])
    end

    test "ssrf and redirect: an interpolated URL with a literal scheme and host is not reported" do
      source =
        in_fun(~S"""
            Req.get!("https://api.example.com/items/#{x}")
            Req.get!("#{@base}/items/#{x}")
            Req.get!(@base <> "/items/" <> x)
            redirect(conn, external: "https://example.com/#{x}")
        """)

      assert [] == detect(source, [:ssrf, :redirect])

      for url <- [~S|"https://#{x}/items"|, ~S|"https://example.com#{x}"|, ~S|"#{x}/items"|] do
        assert [_] = detect(in_fun("    Req.get!(#{url})"), [:ssrf])
      end
    end

    test "ssrf and redirect: a variable bound once in its clause to a fixed URL is fixed" do
      source = ~S"""
      defmodule A do
        @base "https://files.example.com/pub"

        def fetch(name) do
          url = "#{@base}/archive-#{name}.gz"
          Req.get(url, receive_timeout: 1_000)
        end

        def go(conn, id) do
          to = "https://example.com/items/#{id}"
          redirect(conn, external: to)
        end
      end
      """

      assert [] == detect(source, [:ssrf, :redirect])
    end

    test "ssrf: a variable that is an argument, rebound, or bound to a non-fixed URL is reported" do
      source = ~S"""
      defmodule A do
        @base "https://files.example.com/pub"

        def a(url), do: Req.get(url)

        def b(host) do
          url = "https://#{host}/x"
          Req.get(url)
        end

        def c(other) do
          url = "#{@base}/x"
          url = other
          Req.get(url)
        end

        def d(x) do
          {:ok, url} = x
          Req.get(url)
        end
      end
      """

      assert [_, _, _, _] = detect(source, [:ssrf])
    end

    test "ssrf: a request on a client variable is reported (its base is unknown)" do
      assert [_] = detect(in_fun(~S|    Req.get(client, url: "/items")|), [:ssrf])
    end

    test "A's marker spellings `compare` and `hash` are not accepted" do
      assert [_] = detect(in_fun("    # unsafe-ok: compare: checked\n    token == given"))
      assert [_] = detect(in_fun("    # unsafe-ok: hash: interop\n    :erlang.md5(data)"))
    end

    test "a site also matched by a categories row is reported once" do
      table = [%{name: "ssrf", id: "UNSAFE-13", calls: ["Req.get"]}]

      issues =
        in_fun("    Req.get(url)")
        |> to_source_file("lib/x.ex")
        |> run_check(UnsafeApi,
          categories: table,
          placeholders: :allow,
          detectors: [:ssrf]
        )

      assert [%{line_no: 5, message: message}] = issues
      assert message =~ "UNSAFE-13"
    end

    test "a site under a sobelow_skip is reported once, by the skip" do
      source = in_fun("    # sobelow_skip [\"XSS.Raw\"]\n    raw(body)")
      assert [%{line_no: 5, trigger: "sobelow_skip"}] = detect(source, [:html])

      marked =
        in_fun(
          "    # sobelow_skip [\"XSS.Raw\"]\n    # unsafe-ok: html: sanitised\n    raw(body)"
        )

      assert [] == detect(marked, [:html])
    end

    test "a site in a function under @sobelow_skip is reported once, by the skip" do
      source = """
      defmodule A do
        @sobelow_skip ["XSS.Raw"]
        def f(body) do
          raw(body)
        end
      end
      """

      assert [%{line_no: 2, trigger: "sobelow_skip"}] = detect(source, [:html])
    end

    test "timing: inside an Ecto query the comparison runs in the database" do
      source = in_fun("    from(t in Token, where: t.token == ^given)")
      assert [] == detect(source, [:timing])
      source = in_fun("    where(query, [t], t.token_hash == ^hash)")
      assert [] == detect(source, [:timing])
    end

    test "timing: a name without a credential word is not reported" do
      assert [] == detect(in_fun("    tokenizer_count == n or name == other"), [:timing])
    end

    test "timing: an empty map is a literal; an id, count, kind or type of a token is no secret" do
      assert [] ==
               detect(in_fun("    secrets == %{} or token_id == id or token_count != n"), [
                 :timing
               ])

      assert [_] = detect(in_fun("    secrets == %{a: x}"), [:timing])
    end

    test "patterns are not sites: a match, a case clause and a function head" do
      source = """
      defmodule A do
        def f({:safe, html}), do: html
        def g(x) do
          {:safe, body} = x
          case x do
            {:safe, inner} -> inner
          end
        end
      end
      """

      assert [] == detect(source, [:html])
    end

    test "a module attribute body is compile time and not a site" do
      source = "defmodule A do\n  @digest :crypto.hash(:md5, \"seed\")\nend\n"
      assert [] == detect(source, [:weak_hash])
    end

    test "weak-hash: a module attribute digest is judged by its value" do
      source = """
      defmodule A do
        @weak :md5
        @strong :sha256
        def f(data), do: :crypto.hash(@weak, data)
        def g(data), do: :crypto.hash(@strong, data)
      end
      """

      assert [%{line_no: 4}] = detect(source, [:weak_hash])
    end

    test "html and redirect in a ~H template, with the HEEx marker" do
      source = """
      defmodule MyAppWeb.Sample do
        use Phoenix.Component

        def card(assigns) do
          ~H\"\"\"
          <div>{raw(@body)}</div>
          <p>{raw("&nbsp;")}</p>
          <%!-- unsafe-ok: html: sanitised on save --%>
          <section>{raw(@note)}</section>
          \"\"\"
        end
      end
      """

      assert [%{line_no: 6} = issue] = detect(source, [:html])
      assert category(issue) == "html"
      assert [] == detect(source, [:redirect])
    end

    test "a call in a ~H template is resolved through the aliases in force at its line" do
      source = """
      defmodule MyAppWeb.Other do
        alias MyApp.Text, as: H
        def note(assigns), do: ~H"{H.raw(@note)}"
      end

      defmodule MyAppWeb.Sample do
        alias Phoenix.HTML, as: H

        def card(assigns) do
          ~H\"\"\"
          <div>{H.raw(@body)}</div>
          <p>
            {
              H.raw(@note)
            }
          </p>
          \"\"\"
        end
      end
      """

      assert [%{line_no: 11}, %{line_no: 14}] = detect(source, [:html])
    end

    test "a module's own raw/1 shadows Phoenix's in a ~H template that ends the module" do
      source = """
      defmodule MyAppWeb.Sample do
        defp raw(text), do: text

        def card(assigns) do
          ~H\"\"\"
          <p>a</p>
          <div>{raw(@body)}</div>
          \"\"\"
        end
      end
      """

      assert [] == detect(source, [:html])
    end

    test "an attribute value of a multi-line tag takes the HEEx marker above the tag" do
      source = """
      defmodule MyAppWeb.Sample do
        use Phoenix.Component

        def card(assigns) do
          ~H\"\"\"
          <%!-- unsafe-ok: html: sanitised on save --%>
          <.tip
            id="t"
            text={raw(@note)}
          >
            {raw(@body)}
          </.tip>
          \"\"\"
        end
      end
      """

      assert [%{line_no: 11}] = detect(source, [:html])
    end

    test "an aliased call is resolved" do
      source = """
      defmodule A do
        alias Phoenix.HTML, as: H
        def f(x), do: H.raw(x)
      end
      """

      assert [%{line_no: 3}] = detect(source, [:html])
    end

    test "a detector hit counts against the baseline like a table hit" do
      dir = Path.join(System.tmp_dir!(), "unsafe_detector_#{System.unique_integer([:positive])}")
      File.mkdir_p!(dir)
      path = Path.join(dir, "baseline.exs")
      File.write!(path, ~s|%{"UnsafeApi" => %{"lib/x.ex" => 1}}|)
      System.put_env("BUENZLI_BASELINE_FILE", path)

      try do
        assert [] == detect(in_fun("    raw(x)"), [:html])
      after
        System.delete_env("BUENZLI_BASELINE_FILE")
        File.rm_rf!(dir)
      end
    end
  end

  describe "final review fixes" do
    defp review(source, params \\ []) do
      source
      |> to_source_file("lib/x.ex")
      |> run_check(
        UnsafeApi,
        Keyword.merge(
          [
            categories: @table,
            sobelow: @classes,
            placeholders: :allow,
            detectors: [:ssrf, :redirect]
          ],
          params
        )
      )
    end

    test "a module attribute before a data host does not fix the URL (ssrf)" do
      assert [%{trigger: "Req.get!"}] =
               review(~S"""
               defmodule A do
                 @scheme "https"
                 def f(host), do: Req.get!("#{@scheme}://#{host}/api")
               end
               """)

      assert [%{trigger: "Req.get!"}] =
               review(~S"""
               defmodule A do
                 @sub "api"
                 def f(tenant), do: Req.get!("https://#{@sub}#{tenant}/x")
               end
               """)
    end

    test "a leading full base or a fixed host attribute still fixes the URL" do
      assert [] ==
               review(~S"""
               defmodule A do
                 @base "https://api.example.com"
                 @host "api.example.com"
                 def f(id), do: Req.get!("#{@base}/items/#{id}")
                 def g(id), do: Req.get!("https://#{@host}/items/#{id}")
                 def h, do: Req.get!(@base)
               end
               """)
    end

    test "an unmapped sobelow class does not cover a detector site" do
      assert [%{trigger: "redirect(external:)"}] =
               review(~S"""
               defmodule A do
                 # unsafe-ok: csrf: form posts from the partner site
                 # sobelow_skip ["Config.CSRF"]
                 def f(conn, params), do: redirect(conn, external: params["next"])
               end
               """)
    end

    test "an atom conversion nested in a literal-first call inside quote is reported" do
      assert [%{trigger: "String.to_atom"}] =
               review(~S"""
               defmodule A do
                 defmacro __using__(_opts) do
                   quote do
                     def key(name), do: Application.get_env(:my_app, String.to_atom(name))
                   end
                 end
               end
               """)
    end

    test "a literal conversion inside quote stays compile time" do
      assert [] ==
               review(~S"""
               defmodule A do
                 defmacro __using__(_opts) do
                   quote do
                     def key, do: Application.get_env(:my_app, String.to_atom("k"))
                   end
                 end
               end
               """)
    end

    test "a variable named quote is an ordinary variable, not a quote block" do
      assert [%{trigger: "String.to_atom"}] =
               review(~S"""
               defmodule A do
                 def f(text), do: Regex.replace(~r/x/, text, fn _all, quote -> quote <> String.to_atom(quote) end)
               end
               """)
    end

    test "a variable named quote in a macro body is not a quote block" do
      assert [] ==
               review(~S"""
               defmodule A do
                 defmacro m(text) do
                   quote = String.trim(text)
                   quote do: unquote(quote)
                 end
               end
               """)
    end

    test "an unbounded conversion nested in a call on a bounded variable is reported" do
      assert [%{trigger: "String.to_atom"}] =
               review(~S"""
               defmodule A do
                 def f(kind, user) when kind in ~w(a b),
                   do: String.replace(kind, "a", Atom.to_string(String.to_atom(user)))
               end
               """)

      assert [] ==
               review(~S"""
               defmodule A do
                 def f(kind) when kind in ~w(a b), do: String.to_atom(kind)
               end
               """)
    end
  end

  describe "a sigil as a row's local" do
    test "~r with interpolation is a site of a `locals: [\"sigil_r\"]` row; a literal ~r is not" do
      ~S"""
      defmodule Sample do
        def a(x), do: Regex.match?(~r/#{x}/, "y")
        def b, do: Regex.match?(~r/abc/, "y")

        def c(x) do
          # unsafe-ok: regex: x is one of three fixed words
          Regex.match?(~r/#{x}/, "y")
        end
      end
      """
      |> to_source_file()
      |> run_check(UnsafeApi,
        categories: [%{name: "regex", id: "UNSAFE-15", locals: ["sigil_r"], non_literal_arg: 0}]
      )
      |> assert_issue(fn issue -> assert issue.line_no == 2 end)
    end
  end

  describe "a marker inside the flagged call's own span (UNSAFE-02)" do
    test "a marker above any line of a multi-line call counts" do
      source =
        in_fun("""
            frag(
              # unsafe-ok: sql: the fragment is a closed literal
              "a = " <> x,
              1
            )
        """)

      assert [] == scan(source)
      assert [_] = scan(String.replace(source, "unsafe-ok: sql:", "unsafe-ok: path:"))
    end

    test "a marker above an unrelated next statement does not count" do
      source =
        in_fun("""
            frag(
              "a = " <> x,
              1
            )
            # unsafe-ok: sql: this belongs to the next statement
            other(x)
        """)

      assert [_] = scan(source)
    end

    test "a marker in one call's span does not cover another call of the line" do
      source =
        in_fun("""
            frag("a = " <> x) <> frag(
              # unsafe-ok: sql: the second fragment is a closed literal
              "b = " <> x
            )
        """)

      assert [%{line_no: 5}] = scan(source)
    end

    test "a marker inside a nested call of the span counts for the outer call too" do
      source =
        in_fun("""
            frag(
              build(
                # unsafe-ok: sql: closed literal
                x
              )
            )
        """)

      assert [] == scan(source)
    end
  end

  describe "a pipeline that starts on the line after its binding (UNSAFE-02)" do
    test "a marker above the binding line counts" do
      source =
        in_fun("""
            # unsafe-ok: sql: closed table list
            rows =
              x
              |> prepare()
              |> frag()
            rows
        """)

      assert [] == scan(source)
      assert [_] = scan(String.replace(source, "unsafe-ok: sql:", "unsafe-ok: path:"))
    end

    test "the binding marker covers the stages, not the body of an fn in a stage" do
      source =
        in_fun("""
            # unsafe-ok: sql: closed table list
            rows =
              x
              |> frag()
              |> Enum.map(fn y ->
                a = frag(y)
                frag(a)
              end)
            rows
        """)

      assert [%{line_no: 10}, %{line_no: 11}] = scan(source)
    end

    test "the binding marker does not reach a pipeline of another statement" do
      source =
        in_fun("""
            # unsafe-ok: sql: closed table list
            rows = prepare(x)

            x
            |> prepare()
            |> frag()
            rows
        """)

      assert [_] = scan(source)
    end
  end
end
