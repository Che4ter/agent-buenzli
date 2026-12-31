defmodule Mix.Tasks.Buenzli.RulesSyncTest do
  # Changes the working directory, the Mix project and the Mix shell: global state, never async.
  # What the files hold, what is refused and what goes stale is tested where it is decided, in
  # core/go/fetchrules (request_test.go, convert_test.go).
  use ExUnit.Case, async: false

  alias Buenzli.TomlFixture
  alias Mix.Tasks.Buenzli.RulesSync, as: Task

  defmodule Demo do
    @moduledoc false
    def project, do: [app: :demo_app, version: "0.1.0", deps: []]
  end

  defmodule Legacy do
    @moduledoc false
    def project, do: [app: :demo_legacy, version: "0.1.0", rules: [files: []]]
  end

  defmodule Nameless do
    @moduledoc false
    def project, do: [version: "0.1.0"]
  end

  defmodule Umbrella do
    @moduledoc false
    def project, do: [apps_path: "services", version: "0.1.0", deps: []]
  end

  defmodule PathDep do
    @moduledoc false
    def project,
      do: [
        app: :demo_app,
        version: "0.1.0",
        deps: [{:buenzli_elixir, path: "deps/buenzli_elixir"}]
      ]
  end

  # A consumer whose deps folder is `vendor/`: Mix reports the dependency at
  # `vendor/buenzli_elixir/stacks/elixir/checks` (the documented `subdir:`).
  defmodule Vendored do
    @moduledoc false
    def project do
      [
        app: :demo_app,
        version: "0.1.0",
        deps_path: "vendor",
        deps: [{:buenzli_elixir, git: "u", subdir: "stacks/elixir/checks"}]
      ]
    end
  end

  @moduletag :tmp_dir

  @playbook %{
    "core/rules/README.md" =>
      "## Globs per stack\n\n| Stack | `core-demo.md` |\n|---|---|\n| Elixir | `lib/my_app/**` |\n",
    "core/rules/core-demo.md" => "# Demo\n",
    "stacks/elixir/rules/testing.md" => "---\npaths:\n  - \"test/**\"\n---\n# Testing\n",
    "stacks/elixir/modules/oban.md" => "---\npaths:\n  - \"lib/**/workers/**\"\n---\n# Oban\n"
  }

  setup %{tmp_dir: root} do
    sha = TomlFixture.checkout!(Path.join(root, "deps/buenzli_elixir"), @playbook)
    TomlFixture.lock!(root, sha)
    TomlFixture.write_toml!(root, "stacks = [\"elixir\"]\n")
    # a repository of its own: the package's one ignores the test folders, which the task tells
    {_, 0} = System.cmd("git", ["init", "-q"], cd: root)
    Mix.shell(Mix.Shell.Process)
    on_exit(fn -> Mix.shell(Mix.Shell.IO) end)
    {:ok, sha: sha}
  end

  test "writes, then --check passes, then drift is exit 1", %{tmp_dir: root, sha: sha} do
    assert run(root, []) == ["rules: wrote 3 files"]
    testing = read(root, "testing.md")
    assert testing =~ "<!-- GENERATED v1 by mix buenzli.rules_sync;"
    assert testing =~ "\n  buenzli_elixir #{sha} stacks/elixir/rules/testing.md\n"
    assert read(root, "core-demo.md") =~ ~s("lib/demo_app/**")

    assert run(root, ["--check"]) == ["rules: generated files are up to date"]

    File.write!(Path.join(root, ".claude/rules/testing.md"), testing <> "changed\n")
    assert catch_exit(run(root, ["--check"])) == {:shutdown, 1}

    assert lines() == [
             "rules: .claude/rules/testing.md is changed",
             "Run `mix buenzli.rules_sync` to regenerate."
           ]

    assert Path.wildcard(Path.join(Mix.Project.build_path(), "buenzli/request-*")) == []
  end

  test "packages, edits, an overlay and workers reach the files", %{tmp_dir: root} do
    write!(root, "deps/phoenix/usage-rules/testing.md", "# Upstream\n\nold\n")

    lock =
      String.replace(
        File.read!(Path.join(root, "mix.lock")),
        "%{\n",
        "%{\n  \"phoenix\": {:hex, :phoenix, \"1.8.1\", \"x\"},\n"
      )

    write!(root, "mix.lock", lock)

    write!(
      root,
      "own/edits.exs",
      ~s([%{source: "phoenix:testing", action: :drop, match: "old\\n", reason: "r"}])
    )

    write!(root, "rules/house/testing.md", "# House\n")
    write!(root, "lib/demo_app/a.ex", "defmodule A do\n  use Oban.Worker\nend\n")
    write!(root, "lib/demo_app/b.ex", "defmodule B do\n  use Oban.Pro.Worker, queue: :b\nend\n")
    write!(root, "lib/demo_app/c.ex", "defmodule C do\n  use Oban.Pro.WorkerPool\nend\n")
    write!(root, "lib/demo_app/d.ex", "defmodule D do\n  use Oban.Other.Worker\nend\n")

    TomlFixture.write_toml!(root, """
    stacks = ["elixir"]
    [modules]
    elixir = ["oban"]
    [elixir]
    edits_file = "own/edits.exs"
    [overrides."testing.md"]
    upstream = ["phoenix:testing"]
    [overrides."oban.md"]
    add_paths = [":oban_workers"]
    """)

    run(root, [])
    testing = read(root, "testing.md")
    assert testing =~ "\n  phoenix 1.8.1 usage-rules/testing.md\n"
    assert String.ends_with?(testing, "-->\n\n# Upstream\n\n# Testing\n\n# House\n")

    assert table(root)["oban.md"] == [
             "lib/**/workers/**",
             "lib/demo_app/a.ex",
             "lib/demo_app/b.ex"
           ]
  end

  test "an umbrella: the globs and the workers per app, with the folder Mix names", %{
    tmp_dir: root
  } do
    for app <- ["shop", "shop_web"] do
      write!(root, "services/#{app}/mix.exs", """
      defmodule #{Macro.camelize(app)}.RulesSyncTestProject do
        use Mix.Project
        def project, do: [app: :#{app}, version: "0.1.0"]
      end
      """)
    end

    write!(root, "services/shop/lib/shop/a.ex", "defmodule ShopA do\n  use Oban.Worker\nend\n")

    TomlFixture.write_toml!(root, """
    stacks = ["elixir"]
    [modules]
    elixir = ["oban"]
    [overrides."oban.md"]
    paths = [":oban_workers"]
    """)

    run(root, [], Umbrella)

    assert table(root) == %{
             "core-demo.md" => ["services/shop/lib/shop/**"],
             "testing.md" => ["services/shop/test/**", "services/shop_web/test/**"],
             "oban.md" => ["services/shop/lib/shop/a.ex"]
           }
  end

  test "a relocated deps folder with the documented subdir", %{tmp_dir: root} do
    File.rename!(Path.join(root, "deps"), Path.join(root, "vendor"))
    File.mkdir_p!(Path.join(root, "vendor/buenzli_elixir/stacks/elixir/checks"))
    assert run(root, [], Vendored) == ["rules: wrote 3 files"]
  end

  test "--convert rewrites the old list; without it the list is refused by name", %{tmp_dir: root} do
    toml = """
    stacks = ["elixir"]
    otp_app = "demo_app"

    [[elixir.files]]
    name = "testing.md"
    sources = ["stacks/elixir/rules/testing.md"]
    paths = ["test/**", "config/test.exs"]
    """

    TomlFixture.write_toml!(root, toml)

    for argv <- [[], ["--check"]] do
      assert refused(root, argv) =~ "run `mix buenzli.rules_sync --convert`"
    end

    assert ["buenzli.toml: 1 entries of [[elixir.files]] became 0 modules and 0 overrides" | _] =
             run(root, ["--convert"])

    assert File.read!(Path.join(root, "buenzli.toml")) == "stacks = [\"elixir\"]\n"
    refute File.exists?(Path.join(root, ".claude"))
    assert run(root, []) == ["rules: wrote 3 files"]
  end

  describe "exit 2, nothing written" do
    test "usage", %{tmp_dir: root} do
      for argv <- [["--nope"], ["extra"], ["--check", "extra"], ["--check", "--convert"]] do
        assert refused(root, argv) == "usage: mix buenzli.rules_sync [--check | --convert]"
      end
    end

    test "a rules: key in mix.exs", %{tmp_dir: root} do
      assert refused(root, [], Legacy) =~ "`rules:` in mix.exs is no longer read"
    end

    test "a project without a name", %{tmp_dir: root} do
      assert refused(root, [], Nameless) =~ "mix.exs names no `app:`"
    end

    test "a dependency that is not fetched", %{tmp_dir: root} do
      File.rm_rf!(Path.join(root, "deps/buenzli_elixir"))
      message = refused(root, [])
      assert message =~ "the playbook checkout deps/buenzli_elixir has no core/ folder"
      assert message =~ "mix deps.get"
    end

    test "a dependency without a commit", %{tmp_dir: root} do
      write!(root, "mix.lock", "%{}\n")
      assert refused(root, []) =~ "is not in mix.lock"
      assert refused(root, [], PathDep) =~ "path dependencies carry no commit"
    end

    test "a dirty checkout, in the words of the binary", %{tmp_dir: root} do
      write!(root, "deps/buenzli_elixir/core/rules/core-stray.md", "# stray\n")
      assert refused(root, []) =~ ~r/\Afetch-rules: .*uncommitted changes/
    end

    test "an invalid buenzli.toml, in the words of the binary", %{tmp_dir: root} do
      TomlFixture.write_toml!(root, "stacks = [\"elixir\"]\nnope = 1\n")
      assert refused(root, []) =~ ~r/\Afetch-rules: buenzli.toml: .*nope/
    end

    test "the edits file", %{tmp_dir: root} do
      write!(root, "rules/upstream_edits.exs", ~s|raise "boom"|)
      assert refused(root, []) =~ "unexpected failure (RuntimeError): boom"

      for text <- ["%{}", "[1]"] do
        write!(root, "rules/upstream_edits.exs", text)
        assert refused(root, []) =~ "rules/upstream_edits.exs must evaluate to a list of maps"
      end

      write!(
        root,
        "rules/upstream_edits.exs",
        "[%{source: \"a:b\", action: :move, match: \"x\"}]"
      )

      assert refused(root, []) =~ "edit #1: needs an action, replace or drop"

      File.rm!(Path.join(root, "rules/upstream_edits.exs"))
      File.mkdir_p!(Path.join(root, "rules/upstream_edits.exs"))
      assert refused(root, []) =~ "does not exist or is not a file"

      TomlFixture.write_toml!(
        root,
        "stacks = [\"elixir\"]\n[elixir]\nedits_file = \"none.exs\"\n"
      )

      assert refused(root, []) =~ ~s(the edits_file "none.exs" does not exist)
    end

    test "a binary that fails otherwise, or is of another release", %{tmp_dir: root} do
      needs = ~s({"version":1,"packages":[],"edits_file":"e","edits_file_set":false,"lists":[]})

      for {stdout, stderr, status, want} <- [
            {"", "", 120, "fetch-rules exited with 120"},
            {"", "fetch-rules: warning: x\nfetch-rules: deleted y\n", 2,
             "fetch-rules exited with 2"},
            {"{}", "", 0, "does not answer as this version of :buenzli_elixir expects"},
            {"text", "", 0, "does not answer"},
            {String.replace(needs, "1", "2", global: false), "", 0, "does not answer"}
          ] do
        TomlFixture.put_bin!(
          TomlFixture.fake_bin!(Path.join(root, "fake/buenzli"), stdout, status, stderr)
        )

        assert refused(root, []) =~ want
      end
    end
  end

  test "the binary gets the request as a file, and its last failure is the message", %{
    tmp_dir: root
  } do
    needs = ~s({"version":1,"packages":[],"edits_file":"e","edits_file_set":false,"lists":[]})
    bin = Path.join(root, "fake/buenzli")

    write!(root, "fake/buenzli", """
    #!/bin/sh
    case "$*" in
      *--needs*) printf '%s' '#{needs}' ;;
      *) cp "$5" '#{bin}.request'; echo 'rules: a line'; echo 'fetch-rules: it is refused'; exit 2 ;;
    esac
    """)

    File.chmod!(bin, 0o755)
    TomlFixture.put_bin!(bin)
    assert refused(root, ["--check"]) == "fetch-rules: it is refused"
    assert lines() == ["rules: a line"]

    assert %{
             "version" => 1,
             "app" => "demo_app",
             "formerly" => [_],
             "edits" => [],
             "lists" => %{}
           } =
             JSON.decode!(File.read!(bin <> ".request"))
  end

  test "the unverified warning is printed once per run", %{tmp_dir: root} do
    run(root, [])

    assert errors() == [
             "buenzli.rules_sync: BUENZLI_BIN is used without a checksum check (BUENZLI_BIN_UNVERIFIED=1)"
           ]
  end

  test "no module of the package globs on its own" do
    lib = Path.expand("../../lib", __DIR__)

    offenders =
      for rel <- Buenzli.Files.list(lib, "**/*.ex"),
          rel != "buenzli/files.ex",
          File.read!(Path.join(lib, rel)) =~ ~r/Path\.wildcard\(|:filelib\./,
          do: rel

    assert offenders == []
  end

  # Runs the task in `root` as the only Mix project and returns the lines it printed. Mix resolves
  # the deps of a pushed project as a child of the bottom one, so the package's own project leaves
  # the stack and comes back afterwards.
  defp run(root, argv, project \\ Demo) do
    %{name: name, file: own_file} = Mix.Project.pop()
    Mix.Project.push(project, Path.join(root, "mix.exs"))

    try do
      File.cd!(root, fn -> Task.run(argv) end)
    after
      Mix.Project.pop()
      Mix.Project.push(name, own_file)
    end

    lines()
  end

  defp refused(root, argv, project \\ Demo) do
    before = tree(root)
    error = assert_raise Mix.Error, fn -> run(root, argv, project) end
    assert error.mix == 2
    assert tree(root) == before
    error.message
  end

  defp lines do
    receive do
      {:mix_shell, :info, [line]} -> [line | lines()]
    after
      0 -> []
    end
  end

  defp errors do
    receive do
      {:mix_shell, :error, [line]} -> [line | errors()]
    after
      0 -> []
    end
  end

  defp tree(root), do: root |> TomlFixture.tree() |> Map.reject(fn {rel, _} -> rel =~ "fake/" end)
  defp read(root, name), do: File.read!(Path.join([root, ".claude/rules", name]))
  defp table(root), do: JSON.decode!(read(root, "glob-table.json"))

  defp write!(root, rel, text) do
    path = Path.join(root, rel)
    File.mkdir_p!(Path.dirname(path))
    File.write!(path, text)
  end
end
