defmodule Mix.Tasks.Buenzli.DocsCheckTest do
  # Changes the working directory, the environment and the Mix shell: global state, never async.
  use ExUnit.Case, async: false

  import ExUnit.CaptureIO

  alias Mix.Tasks.Buenzli.DocsCheck, as: Task

  @moduletag :tmp_dir

  @env ["BUENZLI_BIN", "BUENZLI_BIN_UNVERIFIED", "PATH"]

  setup do
    saved = for name <- @env, do: {name, System.get_env(name)}

    on_exit(fn ->
      for {name, value} <- saved do
        if value, do: System.put_env(name, value), else: System.delete_env(name)
      end
    end)

    Mix.shell(Mix.Shell.Process)
    on_exit(fn -> Mix.shell(Mix.Shell.IO) end)
    :ok
  end

  # A fake binary: prints its arguments one per line, then exits with `code`.
  defp fake_binary!(dir, code) do
    path = Path.join(dir, "fake-buenzli")

    File.write!(
      path,
      "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done\nexit #{code}\n"
    )

    File.chmod!(path, 0o755)
    System.put_env("BUENZLI_BIN", path)
    System.put_env("BUENZLI_BIN_UNVERIFIED", "1")
    path
  end

  # A Git repository at `dir/repo` with a Mix project folder `app` below it.
  defp repo!(dir) do
    repo = Path.join(dir, "repo")
    app = Path.join(repo, "app")
    File.mkdir_p!(app)
    # unsafe-ok: cmd: fixed `git init` in a temp folder; no shell, no data in the argv
    {_, 0} = System.cmd("git", ["init", "-q", repo])
    {File.cd!(repo, &File.cwd!/0), app}
  end

  defp args(out), do: String.split(out, "\n", trim: true)

  test "runs docs check with the Git root from a Mix project below it", %{tmp_dir: dir} do
    fake_binary!(dir, 0)
    {root, app} = repo!(dir)

    out = File.cd!(app, fn -> capture_io(fn -> assert Task.run([]) == :ok end) end)
    assert args(out) == ["docs", "check", "--root", root]
  end

  test "--root is passed instead of the Git root", %{tmp_dir: dir} do
    fake_binary!(dir, 0)
    {_root, app} = repo!(dir)

    out = File.cd!(app, fn -> capture_io(fn -> Task.run(["--root", "/else where"]) end) end)
    assert args(out) == ["docs", "check", "--root", "/else where"]
  end

  test "a non-zero exit of the binary is the task's exit", %{tmp_dir: dir} do
    fake_binary!(dir, 1)
    {_root, app} = repo!(dir)

    assert {:shutdown, 1} ==
             catch_exit(File.cd!(app, fn -> capture_io(fn -> Task.run([]) end) end))
  end

  test "an unknown argument exits 2 with the usage", %{tmp_dir: dir} do
    fake_binary!(dir, 0)

    for argv <- [["--json"], ["extra"], ["--root"]] do
      error = File.cd!(dir, fn -> assert_raise Mix.Error, fn -> Task.run(argv) end end)
      assert error.mix == 2
      assert error.message == "usage: mix buenzli.docs_check [--root PATH]", inspect(argv)
    end
  end

  test "outside a Git repository without --root exits 2", %{tmp_dir: dir} do
    fake_binary!(dir, 0)
    outside = Path.join(dir, "plain")
    File.mkdir_p!(outside)

    error =
      File.cd!(outside, fn ->
        assert_raise Mix.Error, fn ->
          with_env(%{"GIT_CEILING_DIRECTORIES" => dir}, fn -> Task.run([]) end)
        end
      end)

    assert error.mix == 2
    assert error.message =~ "buenzli.docs_check: "
    assert error.message =~ "--root"
  end

  test "no binary exits 2 with the resolve message and runs nothing", %{tmp_dir: dir} do
    System.delete_env("BUENZLI_BIN")
    System.delete_env("BUENZLI_BIN_UNVERIFIED")
    {_root, app} = repo!(dir)

    error = File.cd!(app, fn -> assert_raise Mix.Error, fn -> Task.run([]) end end)
    assert error.mix == 2
    assert String.starts_with?(error.message, "buenzli.docs_check: ")
    assert error.message =~ "BUENZLI_BIN"
  end

  defp with_env(vars, fun) do
    saved = for {k, _} <- vars, do: {k, System.get_env(k)}
    Enum.each(vars, fn {k, v} -> System.put_env(k, v) end)

    try do
      fun.()
    after
      for {k, v} <- saved, do: if(v, do: System.put_env(k, v), else: System.delete_env(k))
    end
  end

  test "without git on the PATH the task stops with one line, exit 2", %{tmp_dir: dir} do
    fake_binary!(dir, 0)
    System.put_env("PATH", Path.join(dir, "empty"))

    error = assert_raise Mix.Error, fn -> Task.run([]) end
    assert error.message =~ "git is not on the PATH"
    assert error.mix == 2
  end
end
