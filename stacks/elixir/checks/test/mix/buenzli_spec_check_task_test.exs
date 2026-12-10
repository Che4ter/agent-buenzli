defmodule Mix.Tasks.Buenzli.SpecCheckTest do
  # Changes the working directory, the environment and the Mix shell: global state, never async.
  use ExUnit.Case, async: false

  import ExUnit.CaptureIO

  alias Mix.Tasks.Buenzli.SpecCheck, as: Task

  @moduletag :tmp_dir

  @env ["BUENZLI_BIN", "BUENZLI_BIN_UNVERIFIED"]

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

  test "args passed verbatim after spec-check and the project root", %{tmp_dir: dir} do
    fake_binary!(dir, 0)

    out =
      File.cd!(dir, fn ->
        capture_io(fn -> Task.run(["--staged", "docs/a b.md"]) end)
      end)

    root = File.cd!(dir, &File.cwd!/0)

    assert String.split(out, "\n", trim: true) == [
             "spec-check",
             "--root",
             root,
             "--staged",
             "docs/a b.md"
           ]
  end

  test "a --root of the user is not doubled", %{tmp_dir: dir} do
    fake_binary!(dir, 0)

    out =
      File.cd!(dir, fn -> capture_io(fn -> Task.run(["--root", "/elsewhere", "x.md"]) end) end)

    assert String.split(out, "\n", trim: true) == ["spec-check", "--root", "/elsewhere", "x.md"]
  end

  test "exit code forwarded", %{tmp_dir: dir} do
    fake_binary!(dir, 1)

    assert {:shutdown, 1} ==
             catch_exit(File.cd!(dir, fn -> capture_io(fn -> Task.run(["x.md"]) end) end))
  end

  test "exit 0 returns", %{tmp_dir: dir} do
    fake_binary!(dir, 0)
    File.cd!(dir, fn -> capture_io(fn -> assert Task.run(["x.md"]) == :ok end) end)
  end

  test "the unverified warning is printed once", %{tmp_dir: dir} do
    fake_binary!(dir, 0)
    File.cd!(dir, fn -> capture_io(fn -> Task.run([]) end) end)
    assert_received {:mix_shell, :error, [warning]}
    assert warning =~ "buenzli.spec_check: BUENZLI_BIN is used without a checksum check"
    refute warning =~ "rules_sync"
    refute_received {:mix_shell, :error, _}
  end

  test "no binary -> exit 2 with the resolve message", %{tmp_dir: dir} do
    System.delete_env("BUENZLI_BIN")
    System.delete_env("BUENZLI_BIN_UNVERIFIED")

    error =
      File.cd!(dir, fn -> assert_raise Mix.Error, fn -> Task.run(["x.md"]) end end)

    assert error.mix == 2
    assert error.message =~ "BUENZLI_BIN"
    assert String.starts_with?(error.message, "buenzli.spec_check: ")
  end

  @tag timeout: 120_000
  test "stderr and the exit status of the binary reach a child process unchanged", %{tmp_dir: dir} do
    path = Path.join(dir, "noisy-buenzli")
    File.write!(path, "#!/bin/sh\necho out-text\necho boom-on-stderr >&2\nexit 1\n")
    File.chmod!(path, 0o755)

    # The task runs in a child `mix`; only its stderr is kept (stdout goes to /dev/null).
    {err, status} =
      System.cmd("sh", ["-c", "mix buenzli.spec_check x.md 2>&1 >/dev/null"],
        env: [
          {"BUENZLI_BIN", path},
          {"BUENZLI_BIN_UNVERIFIED", "1"},
          {"MIX_ENV", "test"}
        ]
      )

    # `sh -c` reports the exit status of the pipeline's last command, here `mix`.
    assert status == 1
    assert err =~ "boom-on-stderr"
    refute err =~ "out-text"
  end
end
