defmodule Mix.Tasks.Guardrails.RulesSyncTest do
  # Changes the working directory and swaps the Mix shell: global state, never async.
  use ExUnit.Case, async: false

  alias Mix.Tasks.Guardrails.RulesSync, as: Task

  @moduletag :tmp_dir

  setup %{tmp_dir: dir} do
    File.mkdir_p!(Path.join(dir, "deps/phoenix_guardrails/stacks/elixir/rules"))

    File.write!(
      Path.join(dir, "deps/phoenix_guardrails/stacks/elixir/rules/testing.md"),
      "# Testing\n\n- **T-01** x\n"
    )

    File.write!(
      Path.join(dir, "mix.lock"),
      ~s(%{\n  "phoenix_guardrails": {:git, "u", "0123456789abcdef0123456789abcdef01234567", []},\n}\n)
    )

    Mix.shell(Mix.Shell.Process)
    on_exit(fn -> Mix.shell(Mix.Shell.IO) end)

    config = [
      playbook: "deps/phoenix_guardrails",
      files: [{"testing.md", sources: ["stacks/elixir/rules/testing.md"], paths: ["test/**"]}]
    ]

    {:ok, config: config}
  end

  test "writes the files, then --check passes, then drift fails", %{tmp_dir: dir, config: config} do
    File.cd!(dir, fn ->
      Task.run([], config)
      assert_received {:mix_shell, :info, ["rules: wrote 2 files"]}

      assert File.read!(".claude/rules/testing.md") =~
               "<!-- GENERATED v1 by mix guardrails.rules_sync;"

      Task.run(["--check"], config)
      assert_received {:mix_shell, :info, ["rules: generated files are up to date"]}

      File.write!(".claude/rules/testing.md", "changed\n")
      error = assert_raise Mix.Error, fn -> Task.run(["--check"], config) end
      assert error.message =~ ".claude/rules/testing.md is changed"
      assert error.message =~ "mix guardrails.rules_sync"
    end)
  end

  test "a missing source exits 2 with the deps.get hint and writes nothing", %{
    tmp_dir: dir,
    config: config
  } do
    File.rm_rf!(Path.join(dir, "deps/phoenix_guardrails"))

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
      File.write!(".claude/rules/testing.md", "changed\n")
      drift = assert_raise Mix.Error, fn -> Task.run(["--check"], config) end
      assert drift.mix == 1

      File.rm_rf!("deps/phoenix_guardrails")
      error = assert_raise Mix.Error, fn -> Task.run(["--check"], config) end
      assert error.mix == 2
      assert error.message =~ "mix deps.get"
    end)
  end

  test "bad argv and a missing rules config exit 2", %{tmp_dir: dir, config: config} do
    File.cd!(dir, fn ->
      for argv <- [["--nope"], ["extra"], ["--check", "extra"]] do
        error = assert_raise Mix.Error, fn -> Task.run(argv, config) end
        assert error.mix == 2
        assert error.message =~ "usage: mix guardrails.rules_sync [--check]"
      end

      error = assert_raise Mix.Error, fn -> Task.run([], nil) end
      assert error.mix == 2
      assert error.message =~ "rules:"
    end)
  end

  test "a malformed rules config exits 2 with a message, for write and --check", %{tmp_dir: dir} do
    File.cd!(dir, fn ->
      for config <- [[filez: []], [files: [{"a.md", sources: "x"}]]], argv <- [[], ["--check"]] do
        error = assert_raise Mix.Error, fn -> Task.run(argv, config) end
        assert error.mix == 2
        assert error.message =~ "invalid `rules:` config"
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
        "<!-- GENERATED v1 by mix guardrails.rules_sync; x. Sources, in order:\n  a b c\n-->\n"
      )

      File.write!(".claude/rules/mine.md", "# mine\n")
      Task.run([], config)
      assert_received {:mix_shell, :info, ["rules: deleted .claude/rules/retired.md" <> _]}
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

  defp flush_shell do
    receive do
      {:mix_shell, _, _} -> flush_shell()
    after
      0 -> :ok
    end
  end
end
