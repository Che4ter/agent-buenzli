defmodule Buenzli.Package.ChangedFilesScriptTest do
  # Runs the sh script of the README section "Credo on changed files only" in a temp
  # repository, with a stand-in for `mix` that records its arguments.
  use ExUnit.Case, async: true

  @moduletag :tmp_dir
  @full "credo --strict"

  setup %{tmp_dir: tmp} do
    readme = File.read!(Path.expand("../../README.md", __DIR__))
    [_, section] = String.split(readme, "\n## Credo on changed files only\n", parts: 2)
    [_, script] = Regex.run(~r/^```sh\n(.*?)^```$/ms, section)

    bin = Path.join(tmp, "bin")
    repo = Path.join(tmp, "repo")
    Enum.each([bin, repo], &File.mkdir_p!/1)
    File.write!(Path.join(tmp, "gate.sh"), script)
    File.write!(Path.join(bin, "mix"), ~s(#!/bin/sh\necho "$*" >>"$MIX_LOG"\n))
    File.chmod!(Path.join(bin, "mix"), 0o755)
    git(repo, ["init", "-q"])

    %{tmp: tmp, repo: repo}
  end

  test "a change to sources only checks those files", c do
    base(c, ["lib/a.ex", "lib/deep/b.ex", "test/a_test.exs", "lib/gone.ex", "mix.lock"])
    change(c, ["lib/a.ex", "lib/deep/b.ex", "test/a_test.exs"])
    File.rm!(Path.join(c.repo, "lib/gone.ex"))

    assert runs(c) == ["#{@full} lib/a.ex lib/deep/b.ex test/a_test.exs"]
  end

  test "a change with no file to check does not run Credo", c do
    base(c, ["lib/gone.ex", "notes.txt"])
    change(c, ["notes.txt"])
    File.rm!(Path.join(c.repo, "lib/gone.ex"))

    assert runs(c) == []
  end

  for path <- [
        ".credo.exs",
        "config/test.exs",
        "mix.lock",
        ".tool-versions",
        "mise.toml",
        "credo_checks/own.ex"
      ] do
    test "a change to #{path} runs the whole project, with and without a source file", c do
      base(c, [unquote(path), "lib/a.ex"])
      change(c, [unquote(path)])
      assert runs(c) == [@full]

      change(c, ["lib/a.ex"])
      assert runs(c) == [@full]
    end
  end

  test "no merge base runs the whole project", c do
    write(c.repo, "lib/a.ex", "1")
    commit(c.repo)

    assert runs(c) == [@full]
  end

  test "unrelated histories run the whole project without a git error", c do
    base(c, ["lib/a.ex"])
    git(c.repo, ["checkout", "-q", "--orphan", "other"])
    commit(c.repo, "unrelated")

    assert output(c, ".") == ""
    assert runs(c) == [@full]
  end

  test "a project in a subfolder gets paths relative to it", c do
    base(c, ["app/lib/a.ex", "app/mix.lock", "lib/other.ex", ".tool-versions", "mise.toml"])
    change(c, ["app/lib/a.ex", "lib/other.ex"])

    assert runs(c, "app") == ["#{@full} lib/a.ex"]
  end

  for path <- [
        "app/mix.lock",
        "app/.tool-versions",
        ".tool-versions",
        "app/mise.toml",
        "mise.toml"
      ] do
    test "a project in a subfolder runs everything for a change to #{path}", c do
      base(c, ["app/lib/a.ex", unquote(path)])
      change(c, ["app/lib/a.ex", unquote(path)])

      assert runs(c, "app") == [@full]
    end
  end

  test "a changed template is checked, a text template is not", c do
    files = ["lib/a.html.heex", "lib/a.text.eex"]
    base(c, files)
    change(c, files)

    assert runs(c) == ["#{@full} lib/a.html.heex"]
  end

  test "an umbrella root checks the files under apps/", c do
    files = ["apps/a/lib/a.ex", "apps/a/lib/a.exs", "apps/a/lib/a.html.heex", "apps/b/test/b.ex"]
    files = files ++ ["apps/b/test/b.exs"]
    base(c, files)
    change(c, files)

    assert runs(c) == [Enum.join([@full | files], " ")]
  end

  defp base(c, files) do
    Enum.each(files, &write(c.repo, &1, "1"))
    commit(c.repo)
    git(c.repo, ["update-ref", "refs/remotes/origin/main", "HEAD"])
  end

  defp change(c, files), do: Enum.each(files, &write(c.repo, &1, "2"))

  defp write(repo, path, content) do
    file = Path.join(repo, path)
    File.mkdir_p!(Path.dirname(file))
    File.write!(file, content)
  end

  defp commit(repo, message \\ "x") do
    git(repo, ["add", "-A"])

    git(repo, [
      "-c",
      "user.name=t",
      "-c",
      "user.email=t@example.invalid",
      "-c",
      "commit.gpgsign=false",
      "commit",
      "-q",
      "-m",
      message
    ])
  end

  defp git(repo, args) do
    {_, 0} = System.cmd("git", args, cd: repo, env: env(), stderr_to_stdout: true)
  end

  # the variables a git hook sets would point git at the repository that runs the tests
  defp env do
    [{"GIT_CONFIG_GLOBAL", "/dev/null"}, {"GIT_CONFIG_NOSYSTEM", "1"}] ++
      for name <- ~w(GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR), do: {name, nil}
  end

  defp runs(c, dir \\ ".") do
    log = Path.join(c.tmp, "mix.log")
    File.rm(log)
    output(c, dir)

    case File.read(log) do
      {:ok, text} -> String.split(text, "\n", trim: true)
      {:error, :enoent} -> []
    end
  end

  # what the script and git print; the stand-in for `mix` prints nothing
  defp output(c, dir) do
    path = Path.join(c.tmp, "bin") <> ":" <> System.get_env("PATH")

    {out, status} =
      System.cmd("sh", [Path.join(c.tmp, "gate.sh")],
        cd: Path.join(c.repo, dir),
        env: [{"PATH", path}, {"MIX_LOG", Path.join(c.tmp, "mix.log")} | env()],
        stderr_to_stdout: true
      )

    assert status == 0, out
    out
  end
end
