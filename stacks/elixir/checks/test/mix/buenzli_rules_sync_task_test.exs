defmodule Mix.Tasks.Buenzli.RulesSyncTest do
  # Changes the working directory and swaps the Mix shell: global state, never async.
  use ExUnit.Case, async: false

  alias Buenzli.TomlFixture
  alias Mix.Tasks.Buenzli.RulesSync, as: Task

  defmodule LegacyProject do
    @moduledoc false
    def project, do: [app: :demo_legacy, version: "0.1.0", rules: [files: []]]
  end

  # A consumer whose deps folder is `vendor/`: Mix reports the dependency at
  # `vendor/buenzli_elixir/stacks/elixir/checks` (the documented `subdir:`).
  defmodule VendoredProject do
    @moduledoc false
    def project do
      [
        app: :demo_vendored,
        version: "0.1.0",
        deps_path: "vendor",
        deps: [{:buenzli_elixir, git: "u", subdir: "stacks/elixir/checks"}]
      ]
    end
  end

  @toml """
  stacks = ["elixir"]
  core = false

  [[elixir.files]]
  name = "testing.md"
  sources = ["stacks/elixir/rules/testing.md"]
  paths = ["test/**"]
  """

  @moduletag :tmp_dir

  @compare Path.expand("../fixtures/generators_compare", __DIR__)

  # The legacy generator token of the headers before 0.4.0, built from parts.
  @legacy_token "mix " <> "guard" <> "rails.rules_sync"

  @core_toml """
  stacks = ["elixir"]
  core = true
  otp_app = "demo_app"

  [[elixir.files]]
  name = "testing.md"
  sources = ["stacks/elixir/rules/testing.md"]
  paths = ["test/**"]
  """

  setup %{tmp_dir: dir} do
    # `deps/buenzli_elixir` is a git checkout (fetch-rules, the Elixir rule and the synthetic
    # core rule of the comparison fixture), locked in mix.lock at its HEAD.
    files =
      @compare
      |> Path.join("core")
      |> TomlFixture.tree()
      |> Map.new(fn {rel, text} -> {Path.join("core", rel), text} end)
      |> Map.put("stacks/elixir/rules/testing.md", "# Testing\n\n- **T-01** x\n")

    sha = TomlFixture.checkout!(Path.join(dir, "deps/buenzli_elixir"), files)
    TomlFixture.lock!(dir, sha)
    TomlFixture.write_toml!(dir, @toml)

    Mix.shell(Mix.Shell.Process)
    on_exit(fn -> Mix.shell(Mix.Shell.IO) end)

    config = [
      files: [{"testing.md", sources: ["stacks/elixir/rules/testing.md"], paths: ["test/**"]}]
    ]

    {:ok, config: config}
  end

  test "writes the files, then --check passes, then drift fails", %{tmp_dir: dir, config: config} do
    File.cd!(dir, fn ->
      Task.run([], config)
      assert_received {:mix_shell, :info, ["rules (elixir): wrote 2 files"]}

      assert File.read!(".claude/rules/testing.md") =~
               "<!-- GENERATED v1 by mix buenzli.rules_sync;"

      flush_shell()
      Task.run(["--check"], config)

      # One line per writer: the relayed fetch-rules line unchanged, then the task's own.
      assert Enum.filter(shell_lines(), &String.starts_with?(&1, "rules")) == [
               "rules (elixir): generated files are up to date",
               "rules: generated files are up to date"
             ]

      edit!(".claude/rules/testing.md")
      error = assert_raise Mix.Error, fn -> Task.run(["--check"], config) end
      assert error.message =~ "rules (elixir): .claude/rules/testing.md is changed"
      assert error.message =~ "mix buenzli.rules_sync"
    end)
  end

  describe "a token beside a glob" do
    @oban [
      files: [
        {"oban.md",
         sources: ["stacks/elixir/rules/testing.md"], paths: [:oban_workers, "config/config.exs"]}
      ]
    ]

    @told ~s|rules (elixir): .claude/rules/oban.md: ":oban_workers" finds no file with | <>
            "`use Oban.Worker` or `use Oban.Pro.Worker`; only its globs apply"

    test "a token without a match beside a glob prints one line", %{tmp_dir: dir} do
      File.cd!(dir, fn ->
        Task.run([], @oban)
        assert Enum.filter(shell_lines(), &(&1 =~ ":oban_workers")) == [@told]
      end)
    end

    test "--check prints the line too and still passes", %{tmp_dir: dir} do
      File.cd!(dir, fn ->
        Task.run([], @oban)
        flush_shell()
        Task.run(["--check"], @oban)
        assert Enum.filter(shell_lines(), &(&1 =~ ":oban_workers")) == [@told]
      end)
    end

    test "--check prints the line before it reports drift", %{tmp_dir: dir} do
      File.cd!(dir, fn ->
        Task.run([], @oban)
        flush_shell()
        edit!(".claude/rules/oban.md")
        error = assert_raise Mix.Error, fn -> Task.run(["--check"], @oban) end
        assert error.mix == 1
        assert Enum.filter(shell_lines(), &(&1 =~ ":oban_workers")) == [@told]
      end)
    end

    test "no line when a worker exists", %{tmp_dir: dir} do
      File.cd!(dir, fn ->
        File.mkdir_p!("lib/app")
        File.write!("lib/app/a_worker.ex", "defmodule A do\n  use Oban.Worker\nend\n")

        for argv <- [[], ["--check"]] do
          Task.run(argv, @oban)
          refute Enum.any?(shell_lines(), &(&1 =~ ":oban_workers"))
        end
      end)
    end

    test "no line without the token", %{tmp_dir: dir, config: config} do
      File.cd!(dir, fn ->
        Task.run([], config)
        refute Enum.any?(shell_lines(), &(&1 =~ ":oban_workers"))
      end)
    end
  end

  test "a hand-written file at a generated name exits 2 on a write and under --check", %{
    tmp_dir: dir,
    config: config
  } do
    File.cd!(dir, fn ->
      File.mkdir_p!(".claude/rules")
      File.write!(".claude/rules/testing.md", "# team testing rules\n")

      for argv <- [[], ["--check"]] do
        error = assert_raise Mix.Error, fn -> Task.run(argv, config) end
        assert error.mix == 2
        assert error.message =~ "testing.md has no GENERATED header (a hand-written file)"
        assert File.read!(".claude/rules/testing.md") == "# team testing rules\n"
        refute File.exists?(".claude/rules/glob-table.json")
      end
    end)
  end

  test "the unverified warning is printed once per run, not once per fetch-rules call", %{
    tmp_dir: dir,
    config: config
  } do
    File.cd!(dir, fn ->
      for argv <- [[], ["--check"]] do
        Task.run(argv, config)

        warnings = flush_errors()

        assert warnings ==
                 [
                   "buenzli.rules_sync: BUENZLI_BIN is used without a checksum check " <>
                     "(BUENZLI_BIN_UNVERIFIED=1)"
                 ]

        flush_shell()
      end
    end)
  end

  test "a missing source exits 2 with the deps.get hint and writes nothing", %{
    tmp_dir: dir,
    config: config
  } do
    File.rm_rf!(Path.join(dir, "deps/buenzli_elixir"))

    File.cd!(dir, fn ->
      error = assert_raise Mix.Error, fn -> Task.run([], config) end
      assert error.mix == 2
      assert error.message =~ "mix deps.get"
      refute File.exists?(".claude/rules")
    end)
  end

  test "--check: a setup error exits 2, drift exits 1", %{tmp_dir: dir, config: config} do
    File.cd!(dir, fn ->
      Task.run([], config)
      flush_shell()
      edit!(".claude/rules/testing.md")
      drift = assert_raise Mix.Error, fn -> Task.run(["--check"], config) end
      assert drift.mix == 1

      File.rm_rf!("deps/buenzli_elixir")
      error = assert_raise Mix.Error, fn -> Task.run(["--check"], config) end
      assert error.mix == 2
      assert error.message =~ "mix deps.get"
    end)
  end

  test "bad argv and a missing config exit 2", %{tmp_dir: dir, config: config} do
    File.cd!(dir, fn ->
      for argv <- [["--nope"], ["extra"], ["--check", "extra"]] do
        error = assert_raise Mix.Error, fn -> Task.run(argv, config) end
        assert error.mix == 2
        assert error.message =~ "usage: mix buenzli.rules_sync [--check]"
      end

      error = assert_raise Mix.Error, fn -> Task.run([], nil) end
      assert error.mix == 2
      assert error.message =~ "no config given"
    end)
  end

  test "a malformed rules config exits 2 with a message, for write and --check", %{tmp_dir: dir} do
    File.cd!(dir, fn ->
      for config <- [[filez: []], [files: [{"a.md", sources: "x"}]]], argv <- [[], ["--check"]] do
        error = assert_raise Mix.Error, fn -> Task.run(argv, config) end
        assert error.mix == 2
        assert error.message =~ "invalid rule config (buenzli.toml)"
      end
    end)
  end

  test "a write deletes and reports generated files that are no longer configured", %{
    tmp_dir: dir,
    config: config
  } do
    File.cd!(dir, fn ->
      File.mkdir_p!(".claude/rules")

      File.write!(
        ".claude/rules/retired.md",
        "<!-- GENERATED v1 by mix buenzli.rules_sync; x. Sources, in order:\n  a b c\n-->\n"
      )

      File.write!(".claude/rules/mine.md", "# mine\n")
      Task.run([], config)

      assert_received {:mix_shell, :info,
                       ["rules (elixir): deleted .claude/rules/retired.md" <> _]}

      refute File.exists?(".claude/rules/retired.md")
      assert File.exists?(".claude/rules/mine.md")
    end)
  end

  test "an unknown header version in the output folder raises and writes nothing", %{
    tmp_dir: dir,
    config: config
  } do
    File.cd!(dir, fn ->
      File.mkdir_p!(".claude/rules")
      File.write!(".claude/rules/future.md", "<!-- GENERATED v2 by x; y\n-->\n")
      error = assert_raise Mix.Error, fn -> Task.run([], config) end
      assert error.mix == 2
      assert error.message =~ "unknown generated-header version v2"
      refute File.exists?(".claude/rules/testing.md")
    end)
  end

  test "an unexpected raise exits 2 with a message, never 1 (drift)", %{
    tmp_dir: dir,
    config: config
  } do
    File.cd!(dir, fn ->
      File.mkdir_p!("rules")
      File.write!("rules/upstream_edits.exs", ~s|raise "boom"|)

      for argv <- [[], ["--check"]] do
        error = assert_raise Mix.Error, fn -> Task.run(argv, config) end
        assert error.mix == 2
        assert error.message =~ "boom"
      end
    end)
  end

  test "a raise while resolving the binary exits 2 with a message, never 1", %{
    tmp_dir: dir,
    config: config
  } do
    File.cd!(dir, fn ->
      for argv <- [[], ["--check"]] do
        error =
          assert_raise Mix.Error, fn ->
            Task.run(argv, config, fn _root, _playbook -> raise "boom" end)
          end

        assert error.mix == 2
        assert error.message =~ "unexpected failure resolving the binary (RuntimeError)"
        assert error.message =~ "Nothing was written."
      end

      refute File.exists?(".claude/rules/testing.md")
    end)
  end

  test "a symlinked target exits 2 and the link target stays untouched", %{
    tmp_dir: dir,
    config: config
  } do
    File.cd!(dir, fn ->
      File.write!("outside.txt", "precious")
      File.mkdir_p!(".claude/rules")
      File.ln_s!(Path.join(dir, "outside.txt"), ".claude/rules/testing.md")

      error = assert_raise Mix.Error, fn -> Task.run([], config) end
      assert error.mix == 2
      assert error.message =~ "symlink"
      assert File.read!("outside.txt") == "precious"
    end)
  end

  test "run/1 reads buenzli.toml: write, then --check passes", %{tmp_dir: dir} do
    TomlFixture.write_toml!(dir, @toml)
    TomlFixture.checkout!(Path.join(dir, "deps/buenzli_elixir"))

    File.cd!(dir, fn ->
      Task.run([])
      assert_received {:mix_shell, :info, ["rules (elixir): wrote 2 files"]}
      assert File.read!(".claude/rules/testing.md") =~ "T-01"
      assert File.read!(".claude/rules/glob-table.json") =~ "test/**"

      Task.run(["--check"])
      assert_received {:mix_shell, :info, ["rules (elixir): generated files are up to date"]}
    end)
  end

  test "run/1 resolves the checkout through deps_paths (a relocated deps folder)", %{
    tmp_dir: dir
  } do
    TomlFixture.write_toml!(dir, @toml)
    File.rename!(Path.join(dir, "deps"), Path.join(dir, "vendor"))
    checkout = Path.join(dir, "vendor/buenzli_elixir")
    TomlFixture.checkout!(checkout)
    File.mkdir_p!(Path.join(checkout, "stacks/elixir/checks"))

    as_only_project(VendoredProject, Path.join(dir, "mix.exs"), fn ->
      File.cd!(dir, fn ->
        Task.run([])
        assert_received {:mix_shell, :info, ["rules (elixir): wrote 2 files"]}
        assert File.read!(".claude/rules/testing.md") =~ "T-01"
      end)
    end)
  end

  test "missing deps/buenzli_elixir exits 2 naming the folder and mix deps.get", %{tmp_dir: dir} do
    TomlFixture.write_toml!(dir, @toml)
    File.rm_rf!(Path.join(dir, "deps/buenzli_elixir"))

    File.cd!(dir, fn ->
      for argv <- [[], ["--check"]] do
        error = assert_raise Mix.Error, fn -> Task.run(argv) end
        assert error.mix == 2
        assert error.message =~ "deps/buenzli_elixir"
        assert error.message =~ "mix deps.get"
      end

      refute File.exists?(".claude/rules")
    end)
  end

  test "a buenzli.toml error is reported as buenzli.toml, not rules:", %{tmp_dir: dir} do
    TomlFixture.write_toml!(dir, String.replace(@toml, ~s("test/**"), ~s(":foo")))
    TomlFixture.checkout!(Path.join(dir, "deps/buenzli_elixir"))

    File.cd!(dir, fn ->
      error = assert_raise Mix.Error, fn -> Task.run([]) end
      assert error.mix == 2
      assert error.message =~ "invalid rule config (buenzli.toml)"
      assert error.message =~ "':foo'"
      refute error.message =~ "`rules:`"
      refute File.exists?(".claude/rules")
    end)
  end

  test "a rules: key in mix.exs is refused with the migration pointer", %{tmp_dir: dir} do
    TomlFixture.write_toml!(dir, @toml)
    TomlFixture.checkout!(Path.join(dir, "deps/buenzli_elixir"))
    Mix.Project.push(LegacyProject, Path.join(dir, "mix.exs"))

    try do
      File.cd!(dir, fn ->
        error = assert_raise Mix.Error, fn -> Task.run([]) end
        assert error.mix == 2
        assert error.message =~ "`rules:` in mix.exs"
        assert error.message =~ "0.4.0 entry of the playbook's CHANGELOG.md"
        refute File.exists?(".claude/rules")
      end)
    after
      Mix.Project.pop()
    end
  end

  test "one run writes elixir and core files", %{tmp_dir: dir} do
    TomlFixture.write_toml!(dir, @core_toml)

    File.cd!(dir, fn ->
      Task.run([])
      assert File.read!(".claude/rules/testing.md") =~ "T-01"
      core = File.read!(".claude/rules/core-demo.md")
      assert core =~ "<!-- GENERATED v1 by core/scripts/fetch-rules;"
      assert core =~ ~s("lib/demo_app/**")
      refute core =~ "my_app"

      table = JSON.decode!(File.read!(".claude/rules/glob-table.json"))
      assert table["testing.md"] == ["test/**"]
      assert table["core-demo.md"] == ["lib/demo_app/**", "test/**"]

      flush_shell()
      Task.run(["--check"])
      assert_received {:mix_shell, :info, ["rules (elixir): generated files are up to date"]}
    end)
  end

  test "a symlinked core output exits 2 under --check and a write leaves no partial write", %{
    tmp_dir: dir
  } do
    TomlFixture.write_toml!(dir, @core_toml)

    File.cd!(dir, fn ->
      Task.run([])
      # Same content, not a GENERATED *.md: only the symlink differs.
      File.cp!(".claude/rules/core-demo.md", ".claude/rules/core-demo.keep")
      kept = File.read!(".claude/rules/core-demo.keep")
      File.rm!(".claude/rules/core-demo.md")
      File.ln_s!("core-demo.keep", ".claude/rules/core-demo.md")

      error = assert_raise Mix.Error, fn -> Task.run(["--check"]) end
      assert error.mix == 2
      assert error.message =~ "symlink"

      edit!(".claude/rules/testing.md")
      edited = File.read!(".claude/rules/testing.md")
      error = assert_raise Mix.Error, fn -> Task.run([]) end
      assert error.mix == 2
      assert File.read!(".claude/rules/testing.md") == edited
      assert File.read!(".claude/rules/core-demo.keep") == kept
    end)
  end

  test "core checkout error writes nothing", %{tmp_dir: dir} do
    TomlFixture.write_toml!(dir, @core_toml)
    File.write!(Path.join(dir, "deps/buenzli_elixir/core/rules/core-stray.md"), "# stray\n")

    File.cd!(dir, fn ->
      for argv <- [[], ["--check"]] do
        error = assert_raise Mix.Error, fn -> Task.run(argv) end
        assert error.mix == 2
        assert error.message =~ "fetch-rules: "
        assert error.message =~ "uncommitted changes"
      end

      refute File.exists?(".claude/rules")
    end)
  end

  test "check reports drift of both generators", %{tmp_dir: dir} do
    TomlFixture.write_toml!(dir, @core_toml)

    File.cd!(dir, fn ->
      Task.run([])
      flush_shell()
      edit!(".claude/rules/testing.md")
      edit!(".claude/rules/core-demo.md")

      error = assert_raise Mix.Error, fn -> Task.run(["--check"]) end
      assert error.mix == 1
      assert error.message =~ ".claude/rules/testing.md is changed"
      assert_received {:mix_shell, :info, ["rules: .claude/rules/core-demo.md is changed"]}
    end)
  end

  test "check reports core drift alone as exit 1", %{tmp_dir: dir} do
    TomlFixture.write_toml!(dir, @core_toml)

    File.cd!(dir, fn ->
      Task.run([])
      flush_shell()
      # Only the body changes: the header stays, so the Elixir glob table stays current.
      File.write!(".claude/rules/core-demo.md", "extra line\n", [:append])

      error = assert_raise Mix.Error, fn -> Task.run(["--check"]) end
      assert error.mix == 1
      assert error.message =~ "fetch-rules drifted (listed above)"
      assert String.starts_with?(error.message, "rules (elixir): ")
      assert error.message =~ "mix buenzli.rules_sync"
      refute error.message =~ "glob-table.json"
      assert_received {:mix_shell, :info, ["rules: .claude/rules/core-demo.md is changed"]}
      assert_received {:mix_shell, :info, ["rules (elixir): generated files are up to date"]}
    end)
  end

  test "a write with drifted core files prints no drift lines", %{tmp_dir: dir} do
    TomlFixture.write_toml!(dir, @core_toml)

    File.cd!(dir, fn ->
      Task.run([])
      edit!(".claude/rules/core-demo.md")
      flush_shell()

      Task.run([])
      lines = shell_lines()
      refute Enum.any?(lines, &(&1 =~ "to regenerate.")), inspect(lines)
      refute Enum.any?(lines, &(&1 =~ ~r/ is (changed|missing|extra)$/)), inspect(lines)
      assert File.read!(".claude/rules/core-demo.md") =~ "DEMO-01"
    end)
  end

  test "legacy token file is overwritten on write and reported by check", %{
    tmp_dir: dir,
    config: config
  } do
    File.cd!(dir, fn ->
      File.mkdir_p!(".claude/rules")

      File.write!(
        ".claude/rules/testing.md",
        "<!-- GENERATED v1 by #{@legacy_token}; x. Sources, in order:\n  a b c\n-->\n\nold\n"
      )

      error = assert_raise Mix.Error, fn -> Task.run(["--check"], config) end
      assert error.mix == 1
      assert error.message =~ ".claude/rules/testing.md is changed"

      Task.run([], config)
      assert File.read!(".claude/rules/testing.md") =~ "GENERATED v1 by mix buenzli.rules_sync;"

      flush_shell()
      Task.run(["--check"], config)
      assert_received {:mix_shell, :info, ["rules (elixir): generated files are up to date"]}
    end)
  end

  test "legacy token file no longer configured is pruned, and check exits 0 right after", %{
    tmp_dir: dir,
    config: config
  } do
    File.cd!(dir, fn ->
      File.mkdir_p!(".claude/rules")

      File.write!(
        ".claude/rules/retired.md",
        "---\npaths:\n  - \"old/**\"\n---\n" <>
          "<!-- GENERATED v1 by #{@legacy_token}; x. Sources, in order:\n  a b c\n-->\n"
      )

      File.write!(".claude/rules/glob-table.json", ~s({"retired.md": ["old/**"]}\n))

      error = assert_raise Mix.Error, fn -> Task.run(["--check"], config) end
      assert error.mix == 1
      assert error.message =~ ".claude/rules/retired.md is extra"

      Task.run([], config)

      assert_received {:mix_shell, :info,
                       ["rules (elixir): deleted .claude/rules/retired.md" <> _]}

      refute File.exists?(".claude/rules/retired.md")
      refute Map.has_key?(JSON.decode!(File.read!(".claude/rules/glob-table.json")), "retired.md")

      flush_shell()
      Task.run(["--check"], config)
      assert_received {:mix_shell, :info, ["rules (elixir): generated files are up to date"]}
    end)
  end

  test "a fetch-rules exit other than 0, 1, 2 is exit 2", %{tmp_dir: dir, config: config} do
    TomlFixture.put_bin!(TomlFixture.fake_bin!(Path.join(dir, "fake/buenzli"), "", 120))

    File.cd!(dir, fn ->
      for argv <- [[], ["--check"]] do
        error = assert_raise Mix.Error, fn -> Task.run(argv, config) end
        assert error.mix == 2
        assert error.message =~ "fetch-rules exited with 120"
      end

      refute File.exists?(".claude/rules/testing.md")
    end)
  end

  test "a fetch-rules failure without an error line reports the exit code, not a warning", %{
    tmp_dir: dir,
    config: config
  } do
    TomlFixture.put_bin!(
      TomlFixture.fake_bin!(
        Path.join(dir, "fake/buenzli"),
        "fetch-rules: warning: x\nfetch-rules: deleted y\n",
        2
      )
    )

    File.cd!(dir, fn ->
      for argv <- [[], ["--check"]] do
        error = assert_raise Mix.Error, fn -> Task.run(argv, config) end
        assert error.mix == 2
        assert error.message =~ "fetch-rules exited with 2"
        refute error.message =~ "warning: x"
        refute error.message =~ "deleted y"
        assert_received {:mix_shell, :info, ["fetch-rules: warning: x"]}
        flush_shell()
      end
    end)
  end

  # Mix resolves `deps_paths/0` of a pushed project as a child of the bottom project (this
  # package, which has no :buenzli_elixir dependency), so the fixture must be the only project
  # on the stack. The package's own project is pushed back afterwards (its post_config stays
  # in the Mix state).
  defp as_only_project(module, file, fun) do
    %{name: name, file: own_file} = Mix.Project.pop()
    Mix.Project.push(module, file)

    try do
      fun.()
    after
      Mix.Project.pop()
      Mix.Project.push(name, own_file)
    end
  end

  defp flush_errors(acc \\ []) do
    receive do
      {:mix_shell, :error, [line]} -> flush_errors([line | acc])
    after
      0 -> Enum.reverse(acc)
    end
  end

  defp shell_lines do
    receive do
      {:mix_shell, _, [line]} -> [line | shell_lines()]
    after
      0 -> []
    end
  end

  # Drift keeps the generated header (a header-less file at a generated name is refused instead).
  defp edit!(path), do: File.write!(path, File.read!(path) <> "changed\n")

  defp flush_shell do
    receive do
      {:mix_shell, _, _} -> flush_shell()
    after
      0 -> :ok
    end
  end
end
