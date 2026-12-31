defmodule Buenzli.Credo.SizeGuardTest do
  use Credo.Test.Case

  alias Buenzli.Credo.SizeGuard

  defp check(source, filename, allowlist \\ []) do
    source
    |> to_source_file(filename)
    |> run_check(SizeGuard, placeholders: :allow, allowlist: allowlist)
  end

  defp template(lines) do
    body = Enum.map_join(1..lines, "\n", &"<p>row #{&1}</p>")

    """
    defmodule Sample do
      use Phoenix.Component

      def big(assigns) do
        ~H\"\"\"
    #{body}
        \"\"\"
      end
    end
    """
  end

  defp function(lines) do
    body = Enum.map_join(1..lines, "\n", &"    x#{&1} = #{&1}")

    """
    defmodule Sample do
      def long do
    #{body}
        :ok
      end
    end
    """
  end

  test "flags a 151-line template" do
    [issue] = template(151) |> check("lib/my_app_web/a.ex") |> List.wrap()
    assert issue.message =~ "big"
    assert issue.message =~ "150"
  end

  test "accepts a 150-line template" do
    template(150) |> check("lib/my_app_web/a.ex") |> refute_issues()
  end

  test "an allowlisted template is not flagged" do
    template(151)
    |> check("lib/my_app_web/a.ex", [{"lib/my_app_web/a.ex", :big}])
    |> refute_issues()
  end

  test "a module cap entry holds the module up to the cap, and above it the module is flagged" do
    pad = fn n -> String.duplicate("  @a 1\n", n) end
    entry = {"lib/my_app/a.ex", {:module, 1150}}

    "defmodule Sample do\n#{pad.(1100)}end\n"
    |> check("lib/my_app/a.ex", [entry])
    |> refute_issues()

    "defmodule Sample do\n#{pad.(1200)}end\n"
    |> check("lib/my_app/a.ex", [entry])
    |> assert_issue(fn issue ->
      assert issue.message =~ "context module"
      assert issue.message =~ "allowlisted up to 1150 lines"
    end)
  end

  test "a module cap entry whose module is no longer an outlier is stale" do
    pad = String.duplicate("  @a 1\n", 10)

    "defmodule Sample do\n#{pad}end\n"
    |> check("lib/my_app/a.ex", [{"lib/my_app/a.ex", {:module, 1150}}])
    |> assert_issue(fn issue ->
      assert issue.message =~ "{:module, 1150}"
      assert issue.message =~ "no longer"
    end)
  end

  test "a stale allowlist entry is flagged, naming the configured allowlist file" do
    template(10)
    |> check("lib/my_app_web/a.ex", [{"lib/my_app_web/a.ex", :big}])
    |> assert_issue(fn issue ->
      assert issue.message =~ "no longer"
      assert issue.message =~ "config/size_allowlist.exs"
      refute issue.message =~ "credo/size_allowlist.exs"
    end)

    template(10)
    |> to_source_file("lib/my_app_web/a.ex")
    |> run_check(SizeGuard,
      placeholders: :allow,
      allowlist: [{"lib/my_app_web/a.ex", :big}],
      allowlist_file: "config/other_list.exs"
    )
    |> assert_issue(fn issue -> assert issue.message =~ "config/other_list.exs" end)
  end

  @tag :tmp_dir
  test "the allowlist file is read again after a same-second rewrite of another size", %{
    tmp_dir: dir
  } do
    file = Path.join(dir, "allowlist.exs")
    same = {{2030, 1, 1}, {0, 0, 0}}
    File.write!(file, ~s([{"lib/my_app_web/a.ex", :big, "legacy"}]))
    File.touch!(file, same)

    run = fn ->
      template(10)
      |> to_source_file("lib/my_app_web/a.ex")
      |> run_check(SizeGuard, placeholders: :allow, allowlist_file: file)
    end

    run.() |> assert_issue(fn issue -> assert issue.message =~ "no longer" end)

    File.write!(file, "[]\n")
    File.touch!(file, same)

    run.() |> refute_issues()
  end

  test "an excluded prefix matches whole path segments" do
    source = template(151)

    for {prefix, file, flagged?} <- [
          {"lib/data", "lib/data/a.ex", false},
          {"data", "lib/data/a.ex", false},
          {"data", "lib/database.ex", true},
          {"lib/app/data", "lib/app/database.ex", true},
          {"lib/data/a.ex", "lib/data/a.ex", false}
        ] do
      issues =
        source
        |> to_source_file(file)
        |> run_check(SizeGuard, placeholders: :allow, allowlist: [], excluded: [prefix])
        |> List.wrap()

      assert issues != [] == flagged?, "#{prefix} vs #{file}"
    end
  end

  test "flags a plain function above 50 lines, not one at 50" do
    # `def long do` + n statements + `:ok` + `end` spans n + 3 lines (so 47 is the 50-line limit).
    function(47) |> check("lib/my_app/a.ex") |> refute_issues()
    function(48) |> check("lib/my_app/a.ex") |> assert_issue(&assert(&1.message =~ "long"))
  end

  test "templates rank above the other outliers" do
    template_issue = template(151) |> check("lib/my_app_web/a.ex") |> List.wrap() |> hd()
    function_issue = function(60) |> check("lib/my_app/a.ex") |> List.wrap() |> hd()
    assert template_issue.priority == :higher
    assert function_issue.priority == :normal
  end

  test "one allowlist entry covers one outlier, not a second one of the same name" do
    source = """
    defmodule Sample do
    #{function_body("render")}
    #{function_body("render")}
    end
    """

    entry = {"lib/my_app/a.ex", :render}
    source |> check("lib/my_app/a.ex", [entry, entry]) |> refute_issues()
    source |> check("lib/my_app/a.ex", [entry]) |> assert_issue()
  end

  defp function_body(name) do
    body = Enum.map_join(1..60, "\n", &"    x#{&1} = #{&1}")
    "  def #{name}(a) do\n#{body}\n  end"
  end

  test "flags a LiveView above 800 lines" do
    pad = String.duplicate("  @a 1\n", 801)

    """
    defmodule Sample do
      use MyAppWeb, :live_view
    #{pad}end
    """
    |> check("lib/my_app_web/live/a.ex")
    |> assert_issue(&assert(&1.message =~ "web module"))
  end

  for kind <- [:live_component, :html] do
    test "flags a #{kind} module above 800 lines" do
      pad = String.duplicate("  @a 1\n", 801)

      """
      defmodule Sample do
        use MyAppWeb, #{inspect(unquote(kind))}
      #{pad}end
      """
      |> check("lib/my_app_web/live/a.ex")
      |> assert_issue(&assert(&1.message =~ "web module"))
    end
  end

  test "web_modules: :all holds every module under web_path to the web module limit" do
    pad = String.duplicate("  @a 1\n", 801)
    source = "defmodule Sample do\n  use Phoenix.Component\n#{pad}end\n"

    run = fn params ->
      source
      |> to_source_file("lib/my_app_web/components/a.ex")
      |> run_check(SizeGuard, [placeholders: :allow, allowlist: [], max_file: false] ++ params)
    end

    run.([]) |> refute_issues()
    run.(web_modules: :all) |> assert_issue(&assert(&1.message =~ "web module"))
  end

  test "flags a context module above 1000 lines" do
    pad = String.duplicate("  @a 1\n", 1001)

    "defmodule Sample do\n#{pad}end\n"
    |> check("lib/my_app/a.ex")
    |> assert_issue(&assert(&1.message =~ "context"))
  end

  # A module of exactly `lines` lines: `defmodule`, `use`, the padding and `end`.
  defp module_of(lines, use_line),
    do: "defmodule Sample do\n  #{use_line}\n#{String.duplicate("  @a 1\n", lines - 3)}end"

  defp file_of(lines), do: Enum.map_join(1..lines, "\n", &"# line #{&1}")

  # one row per side of each limit of the defaults
  for {name, path, params, lines, message} <- [
        {"max_live_view", "lib/my_app_web/live/a.ex", [max_file: false], 800, nil},
        {"max_live_view", "lib/my_app_web/live/a.ex", [max_file: false], 801, "web module"},
        {"max_context", "lib/my_app/a.ex", [max_file: false], 1000, nil},
        {"max_context", "lib/my_app/a.ex", [max_file: false], 1001, "context module"},
        {"max_file", "lib/other/a.ex", [], 800, nil},
        {"max_file", "lib/other/a.ex", [], 801, "file has 801 lines"}
      ] do
    test "#{name}: #{lines} lines in #{path} reported: #{message != nil}" do
      lines = unquote(lines)

      source =
        if unquote(name) == "max_file",
          do: file_of(lines),
          else: module_of(lines, "use MyAppWeb, :live_view")

      issues =
        source
        |> to_source_file(unquote(path))
        |> run_check(SizeGuard, [placeholders: :allow, allowlist: []] ++ unquote(params))
        |> List.wrap()

      case unquote(message) do
        nil ->
          assert issues == []

        message ->
          assert [%{message: found}] = issues
          assert found =~ message
      end
    end
  end

  test "an unmatched duplicate entry is flagged as stale" do
    entry = {"lib/my_app/a.ex", :long}

    function(60)
    |> check("lib/my_app/a.ex", [entry, entry])
    |> assert_issue(&assert(&1.message =~ "no longer"))
  end

  test "an excluded path prefix is skipped, whatever the directory the run starts from" do
    source = template(151)

    assert [_] =
             source
             |> to_source_file("lib/my_app_web/a.ex")
             |> run_check(SizeGuard, placeholders: :allow, allowlist: [])

    for excluded <- [["lib/my_app_web/"], ["my_app_web/"]] do
      source
      |> to_source_file("lib/my_app_web/a.ex")
      |> run_check(SizeGuard, placeholders: :allow, allowlist: [], excluded: excluded)
      |> refute_issues()
    end

    assert [_] =
             source
             |> to_source_file("lib/my_app_web/a.ex")
             |> run_check(SizeGuard,
               placeholders: :allow,
               allowlist: [],
               excluded: ["lib/other/"]
             )
  end

  describe "file cap (max_file)" do
    defp flat_file(lines),
      do: Enum.map_join(1..lines, "\n", &"# line #{&1}") <> "\ndefmodule Flat do\nend\n"

    test "a file above 800 lines is an advisory issue named :file, in any directory" do
      [issue] = flat_file(850) |> check("lib/other/flat.ex") |> List.wrap()
      assert issue.trigger == "file"
      assert issue.message =~ "800"
      assert issue.priority < 0
    end

    test "800 lines or fewer pass, the cap is a param, false turns it off" do
      flat_file(790) |> check("lib/other/flat.ex") |> refute_issues()

      assert [_] =
               flat_file(100)
               |> to_source_file("lib/other/flat.ex")
               |> run_check(SizeGuard, placeholders: :allow, allowlist: [], max_file: 50)

      flat_file(850)
      |> to_source_file("lib/other/flat.ex")
      |> run_check(SizeGuard, placeholders: :allow, allowlist: [], max_file: false)
      |> refute_issues()
    end

    test "an allowlist entry for :file holds it, and goes stale once the file shrinks" do
      flat_file(850)
      |> check("lib/other/flat.ex", [{"lib/other/flat.ex", :file}])
      |> refute_issues()

      flat_file(10)
      |> check("lib/other/flat.ex", [{"lib/other/flat.ex", :file}])
      |> assert_issue(&assert(&1.message =~ "no longer"))
    end

    test "excluded paths are skipped" do
      flat_file(850)
      |> to_source_file("lib/data/catalog.ex")
      |> run_check(SizeGuard, placeholders: :allow, allowlist: [], excluded: ["lib/data/"])
      |> refute_issues()
    end

    test "a module already over its module limit is reported once" do
      body = Enum.map_join(1..10, "\n", &"  def f#{&1}, do: #{&1}")
      pad = String.duplicate("\n", 850)
      source = "defmodule MyAppWeb.BigLive do\n  use Phoenix.LiveView\n#{body}#{pad}end\n"

      assert [issue] = source |> check("lib/my_app_web/big_live.ex") |> List.wrap()
      assert issue.trigger == "module"
    end
  end

  test "the web module is read through the file's aliases, and a `__MODULE__`-led `use` is another module" do
    # Above both limits: the module limit reports a screen, the file limit anything else.
    trigger = fn lines ->
      source = "defmodule MyAppWeb.Page do\n  #{lines}\n#{String.duplicate("  @a 1\n", 900)}end\n"
      [issue] = check(source, "lib/my_app_web/a.ex")
      issue.trigger
    end

    assert trigger.("use MyAppWeb, :html") == "module"
    assert trigger.("alias MyAppWeb, as: Web\n  use Web, :html") == "module"
    assert trigger.("use __MODULE__.Base, :html") == "file"
  end

  @tag :tmp_dir
  test "an entry whose file is gone is reported once a run", %{tmp_dir: dir} do
    kept = Path.join(dir, "kept.ex")
    File.write!(kept, "defmodule Kept do\nend\n")

    files =
      for name <- ["A", "B"],
          do: to_source_file("defmodule #{name} do\nend\n", "lib/my_app/#{name}.ex")

    allowlist = [{"lib/my_app/gone.ex", :module, "large"}, {kept, :module, "not in this run"}]

    assert [issue] = run_check(files, SizeGuard, placeholders: :allow, allowlist: allowlist)
    assert issue.message =~ "lib/my_app/gone.ex"
    assert issue.message =~ "remove the entry"
  end
end
