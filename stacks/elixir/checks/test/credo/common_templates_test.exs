defmodule Buenzli.Credo.Common.TemplatesTest do
  # Which `.heex` files a check reads, in real Credo runs over fixture folders: the scope comes
  # from the execution of a run. Changes the working directory: global state, never async.
  use Credo.Test.Case, async: false

  alias Buenzli.Credo.NoAssignsAsValue
  alias Buenzli.Credo.NoInlineStyle
  alias Buenzli.Credo.PhxClickOnlyOnButtonOrLink
  alias Buenzli.Credo.UnsafeApi
  alias Credo.CLI.Output.Shell
  alias Credo.Execution

  @moduletag :tmp_dir

  @click ~s(<p>\n  <span phx-click="go">x</span>\n</p>\n)
  @module ~s[defmodule Page do\n  def a(assigns), do: ~H(<b phx-click="go" />)\nend\n]
  @check PhxClickOnlyOnButtonOrLink

  defp write!(dir, files) do
    for {name, text} <- files do
      path = Path.join(dir, name)
      File.mkdir_p!(Path.dirname(path))
      File.write!(path, text)
    end
  end

  # Runs Credo in `dir`; `opts`: `included:`, `excluded:`, `checks:`, `argv:`, `in:` (the folder).
  defp credo(dir, opts) do
    config = %{
      name: "default",
      files: %{
        included: Keyword.get(opts, :included, ["lib/"]),
        excluded: Keyword.get(opts, :excluded, [])
      },
      checks: %{enabled: Keyword.get(opts, :checks, [{@check, []}])}
    }

    write!(dir, %{".credo.exs" => inspect(%{configs: [config]}, limit: :infinity)})

    Shell.suppress_output(fn ->
      File.cd!(Path.join(dir, opts[:in] || "."), fn ->
        send(self(), {:exec, Credo.run(["--strict" | Keyword.get(opts, :argv, [])])})
      end)
    end)

    assert_received {:exec, exec}
    exec
  end

  defp issues(dir, opts), do: dir |> credo(opts) |> Execution.get_issues()

  defp hits(dir, opts \\ []),
    do: dir |> issues(opts) |> Enum.map(&{&1.filename, &1.line_no}) |> Enum.sort()

  describe "a full run" do
    test "a template is read, with its own path and line", %{tmp_dir: dir} do
      write!(dir, %{"lib/web/a.html.heex" => @click, "lib/web/page.ex" => @module})
      assert hits(dir) == [{"lib/web/a.html.heex", 2}, {"lib/web/page.ex", 2}]
    end

    test "a folder without an Elixir file, and one that no module names", %{tmp_dir: dir} do
      write!(dir, %{"lib/web/mail/layout.html.heex" => @click})
      assert hits(dir) == [{"lib/web/mail/layout.html.heex", 2}]
    end

    test "a template that two patterns find is read once", %{tmp_dir: dir} do
      write!(dir, %{"lib/web/a.html.heex" => @click})
      assert [_] = hits(dir, included: ["lib/", "lib/web/", "lib/**/*.heex"])
    end

    test "a template that is valid Elixir is read once", %{tmp_dir: dir} do
      # Credo itself loads such a file when a pattern names it.
      write!(dir, %{"lib/a.html.heex" => "{raw(@x)}\n"})
      checks = [{UnsafeApi, [categories: []]}]
      assert [_] = hits(dir, checks: checks, included: ["lib/", "lib/*.heex"])
      assert [_] = hits(dir, checks: checks, argv: ["lib/a.html.heex"])
    end

    test "the files: of a check bound its templates", %{tmp_dir: dir} do
      write!(dir, %{"lib/web/a.html.heex" => @click, "lib/other/b.html.heex" => @click})
      web = [{"lib/web/a.html.heex", 2}]

      for files <- [
            %{included: ["lib/web/"]},
            %{included: ["lib/web/**/*.{ex,exs}"]},
            %{included: ["lib/web"], excluded: []},
            %{excluded: ["lib/other/"]},
            %{excluded: [~r"/other/"]},
            %{included: ["lib/"], excluded: ["lib/other/**/*.ex"]}
          ] do
        assert hits(dir, checks: [{@check, files: files}]) == web, inspect(files)
      end

      assert hits(dir, checks: [{@check, files: %{included: ["test/"]}}]) == []
    end

    test "the excluded: of the run holds for templates", %{tmp_dir: dir} do
      write!(dir, %{"lib/web/a.html.heex" => @click, "lib/other/b.html.heex" => @click})

      for excluded <- [["lib/other/"], [~r"/other/"], ["lib/other/b.html.heex"]] do
        assert hits(dir, excluded: excluded) == [{"lib/web/a.html.heex", 2}], inspect(excluded)
      end
    end

    test "glob characters in the project's path", %{tmp_dir: dir} do
      root = Path.join(dir, "a[b]{c}*")
      write!(root, %{"lib/web/a.html.heex" => @click})
      expected = [{"lib/web/a.html.heex", 2}]
      assert hits(root) == expected
      assert hits(root, included: ["lib/**/*.heex"]) == expected
      assert hits(root, included: [Path.join(root, "lib/")]) != []
      assert hits(root, checks: [{@check, files: %{included: ["lib/*/"]}}]) == expected
    end

    test "a glob with a name finds the templates of that name", %{tmp_dir: dir} do
      write!(dir, %{"lib/a_live.html.heex" => @click, "lib/b.html.heex" => @click})
      assert hits(dir, included: ["lib/**/*_live.ex"]) == [{"lib/a_live.html.heex", 2}]
    end

    test "an umbrella's paths carry the app", %{tmp_dir: dir} do
      write!(dir, %{"apps/web/lib/a.html.heex" => @click})
      assert hits(dir, included: ["apps/*/lib/"]) == [{"apps/web/lib/a.html.heex", 2}]
    end

    test "a run on another folder reads the templates of that folder", %{tmp_dir: dir} do
      write!(dir, %{"old/lib/a.html.heex" => @click, "lib/b.html.heex" => @click})

      config = %{
        name: "default",
        files: %{included: ["lib/"]},
        checks: %{enabled: [{@check, []}]}
      }

      write!(dir, %{"old/.credo.exs" => inspect(%{configs: [config]})})
      assert hits(dir, argv: ["old"]) == [{"old/lib/a.html.heex", 2}]
    end

    test "a template that cannot be read is skipped, the others are read", %{tmp_dir: dir} do
      write!(dir, %{"lib/a.html.heex" => @click, "lib/bad.html.heex" => <<"<b>", 0xFF, "</b>">>})
      File.ln_s!("gone", Path.join(dir, "lib/broken.html.heex"))
      File.mkdir_p!(Path.join(dir, "lib/folder.html.heex"))
      assert hits(dir) == [{"lib/a.html.heex", 2}]
    end
  end

  describe "a run on named files" do
    setup %{tmp_dir: dir} do
      write!(dir, %{
        "lib/web/a.html.heex" => @click,
        "lib/web/b.html.heex" => @click,
        "lib/web/page.ex" => @module
      })

      :ok
    end

    test "an .ex file brings no template with it", %{tmp_dir: dir} do
      assert hits(dir, argv: ["lib/web/page.ex"]) == [{"lib/web/page.ex", 2}]
    end

    test "a template is read alone, also below the files: of the check", %{tmp_dir: dir} do
      for params <- [[], [files: %{included: ["lib/web/"]}]] do
        assert hits(dir, argv: ["lib/web/a.html.heex"], checks: [{@check, params}]) ==
                 [{"lib/web/a.html.heex", 2}]
      end
    end

    test "a template outside the files: of the check is not read", %{tmp_dir: dir} do
      checks = [{@check, files: %{included: ["lib/other/"]}}]
      assert hits(dir, argv: ["lib/web/a.html.heex"], checks: checks) == []
    end
  end

  describe "the output" do
    test "--verbose prints the hit: its line is in the message, not in the issue", %{tmp_dir: dir} do
      write!(dir, %{"lib/a.html.heex" => @click, "lib/page.ex" => @module})
      issues = issues(dir, argv: ["--verbose"])

      assert %{line_no: nil, message: message} =
               Enum.find(issues, &(&1.filename == "lib/a.html.heex"))

      assert message =~ "(line 2)"
      assert %{line_no: 2} = Enum.find(issues, &(&1.filename == "lib/page.ex"))
    end

    test "--verbose with another format keeps the line", %{tmp_dir: dir} do
      write!(dir, %{"lib/a.html.heex" => @click})

      for format <- ~w(json oneline) do
        assert hits(dir, argv: ["--verbose", "--format", format]) == [{"lib/a.html.heex", 2}]
      end
    end
  end

  describe "which templates each check reads" do
    # One site per check in a template that LiveView renders, one that nobody is known to render
    # and one of a mail.
    @sites """
    <p :for={x <- @xs}>{x}</p>
    <%= for x <- @xs do %><p>{x}</p><% end %>
    <p>{f(assigns)}</p>
    <.row {@opts} />
    <p style="color: red">x</p>
    <p phx-click="go">{raw(@x)}</p>
    <p id={:erlang.phash2(@x)}>x</p>
    <.async_result assign={@x}>x</.async_result>
    """
    @live ~w(ForWithoutKey ForBlockWithoutKey NoAssignsAsValue NoDynamicAttrSpread)
    @all ~w(AsyncResultWithoutFailed HashedDomId PhxClickOnlyOnButtonOrLink UnsafeApi)

    defp files_by_check(dir, opts \\ []) do
      names = @live ++ @all ++ ["NoInlineStyle"]
      checks = for name <- names, do: {Module.concat(Buenzli.Credo, name), []}

      dir
      |> issues([checks: checks] ++ opts)
      |> Enum.filter(&String.ends_with?(&1.filename, ".heex"))
      |> Enum.group_by(&(&1.check |> Module.split() |> List.last()), &Path.basename(&1.filename))
      |> Map.new(fn {check, files} -> {check, files |> Enum.uniq() |> Enum.sort()} end)
    end

    @project %{
      "lib/web/a_live.ex" => "defmodule Web.ALive do\n  use Web, :live_view\nend\n",
      "lib/web/a_live.html.heex" => @sites,
      "lib/web/dead.html.heex" => @sites,
      "lib/web/templates/email/mail.html.heex" => @sites,
      "lib/mail.ex" => "defmodule Mail do\n  use Phoenix.Swoosh, view: Web.EmailView\nend\n"
    }

    test "all, those LiveView renders, those that are no mail", %{tmp_dir: dir} do
      write!(dir, @project)
      found = files_by_check(dir)

      for name <- @live, do: assert(found[name] == ["a_live.html.heex"], name)

      for name <- @all,
          do:
            assert(found[name] == ["a_live.html.heex", "dead.html.heex", "mail.html.heex"], name)

      assert found["NoInlineStyle"] == ["a_live.html.heex", "dead.html.heex"]
    end

    test "the same in a run on the templates alone", %{tmp_dir: dir} do
      write!(dir, @project)

      for {name, checks} <- [
            {"lib/web/a_live.html.heex", @live ++ @all ++ ["NoInlineStyle"]},
            {"lib/web/dead.html.heex", @all ++ ["NoInlineStyle"]},
            {"lib/web/templates/email/mail.html.heex", @all}
          ] do
        found = files_by_check(dir, argv: [name])
        assert Enum.sort(Map.keys(found)) == Enum.sort(checks), name
      end
    end

    test "a proof in a folder of the run outside lib/", %{tmp_dir: dir} do
      write!(dir, %{
        "extra/web.ex" =>
          "defmodule Web do\n  def a, do: quote(do: use(Phoenix.LiveView, layout: {Web.LayoutView, :app}))\nend\n",
        "extra/mail.ex" => "defmodule Mail do\n  use Phoenix.Swoosh, view: Web.EmailView\nend\n",
        "lib/web/templates/layout/app.html.heex" => @sites,
        "lib/web/templates/email/mail.html.heex" => @sites
      })

      found = files_by_check(dir, included: ["lib/", "extra/"])
      for name <- ["NoInlineStyle" | @live], do: assert(found[name] == ["app.html.heex"], name)
      assert files_by_check(dir)["ForWithoutKey"] == nil
    end

    test "a second run sees what changed since the first", %{tmp_dir: dir} do
      write!(dir, @project)
      assert files_by_check(dir)["ForWithoutKey"] == ["a_live.html.heex"]
      write!(dir, %{"lib/web/a_live.ex" => "defmodule Web.ALive do\nend\n"})
      assert files_by_check(dir)["ForWithoutKey"] == nil
    end
  end

  test "a template that is valid Elixir is read as a template", %{tmp_dir: dir} do
    # As Elixir the first is a call and a comment, and the second a keyword call.
    write!(dir, %{
      "lib/a.html.heex" => "{raw(@x)} # unsafe-ok: html: text on the page\n",
      "lib/b.html.heex" => "# unsafe-ok: html: text\n{raw(@x)}\n",
      "lib/c.html.heex" => "{redirect(@conn, external: @url)}\n"
    })

    checks = [{UnsafeApi, [categories: []]}]

    assert hits(dir, checks: checks) ==
             [{"lib/a.html.heex", 1}, {"lib/b.html.heex", 2}, {"lib/c.html.heex", 1}]

    # A `categories:` row reads Elixir code, so it reports in no template, not in this one only.
    row = %{id: "UNSAFE-06", name: "atom", calls: ["String.to_atom"]}
    write!(dir, %{"lib/d.html.heex" => "{String.to_atom(@x)}\n"})

    refute Enum.any?(
             hits(dir, checks: [{UnsafeApi, [categories: [row]]}]),
             &(elem(&1, 0) =~ "d.")
           )
  end

  describe "a check's own rules hold in a template" do
    test "the marker", %{tmp_dir: dir} do
      write!(dir, %{
        "lib/a.html.heex" => """
        <%!-- inline-style-ok: a mail client reads it --%>
        <p style="a: b">x</p>
        <p>y</p>
        <p style="a: b">z</p>
        """
      })

      assert hits(dir, checks: [{NoInlineStyle, []}]) == [{"lib/a.html.heex", 4}]
    end

    test "the baseline, by the path of the template", %{tmp_dir: dir} do
      baseline = fn count ->
        %{
          "config/buenzli_baseline.exs" =>
            inspect(%{"NoInlineStyle" => %{"lib/a.html.heex" => count}})
        }
      end

      checks = [{NoInlineStyle, []}]
      write!(dir, %{"lib/a.html.heex" => ~s(<p style="a: b">x</p>\n)})
      write!(dir, baseline.(1))
      assert hits(dir, checks: checks) == []

      write!(dir, baseline.(12))
      assert [%{message: message}] = issues(dir, checks: checks)
      assert message =~ "allows 12 NoInlineStyle issue(s) here, now 1"
    end

    test "a config notice stays one per run", %{tmp_dir: dir} do
      write!(dir, %{
        "lib/a.html.heex" => "<p>x</p>\n",
        "lib/b.html.heex" => "<p>x</p>\n",
        "lib/page.ex" => "defmodule Page do\nend\n"
      })

      for check <- [
            {NoInlineStyle, csp_allows_inline_style: "no"},
            {UnsafeApi, categories: [], detectors: [:nope]}
          ] do
        assert [{"lib/page.ex", 1}] == hits(dir, checks: [check]), inspect(check)
      end
    end

    test "UnsafeApi names the marker that is a comment where the hit is", %{tmp_dir: dir} do
      write!(dir, %{
        "lib/a.html.heex" => "<p>\n  {raw(@x)}\n</p>\n",
        "lib/b.ex" => """
        defmodule B do
          def a(x), do: Phoenix.HTML.raw(x)
          def b(assigns), do: ~H"{raw(@x)}"
          def c(assigns) do
            ~H\"\"\"
            {raw(@x)}
            \"\"\"
          end
        end
        """
      })

      issues = issues(dir, checks: [{UnsafeApi, categories: []}])

      assert issues
             |> Enum.map(&{&1.filename, &1.line_no, &1.message =~ "`<%!-- unsafe-ok: html: "})
             |> Enum.sort() == [
               {"lib/a.html.heex", 2, true},
               {"lib/b.ex", 2, false},
               {"lib/b.ex", 3, false},
               {"lib/b.ex", 6, true}
             ]

      assert Enum.count(issues, &(&1.message =~ "`# unsafe-ok: html: <reason>`")) == 2
    end

    test "an expression that does not parse alone prints no warning", %{tmp_dir: dir} do
      write!(dir, %{
        "lib/web/a_live.ex" => "defmodule Web.ALive do\n  use Phoenix.LiveView\nend\n",
        "lib/web/a_live.html.heex" => "<%= f fn x -> %>\n  {x}\n<% end %>\n"
      })

      for check <- [{NoAssignsAsValue, []}, {UnsafeApi, categories: []}] do
        warnings =
          ExUnit.CaptureIO.capture_io(:stderr, fn -> assert hits(dir, checks: [check]) == [] end)

        refute warnings =~ "an expression is always required", inspect(check)
      end
    end
  end

  test "run_check/3 still reads the .heex file it is given" do
    @click |> Credo.SourceFile.parse("lib/a.html.heex") |> run_check(@check) |> assert_issue()
  end
end
