defmodule Buenzli.Binary.RunTest do
  # Swaps the Mix shell: global state, never async.
  use ExUnit.Case, async: false

  alias Buenzli.Binary

  @moduletag :tmp_dir

  setup do
    Mix.shell(Mix.Shell.Process)
    on_exit(fn -> Mix.shell(Mix.Shell.IO) end)
    :ok
  end

  # A fake binary: prints its working folder and its arguments one per line, one line on
  # stderr, then exits with `code`. Returns the resolve env that names it.
  defp fake_binary!(dir, code) do
    path = Path.join(dir, "fake-buenzli")

    File.write!(
      path,
      ~s(#!/bin/sh\npwd\nfor a in "$@"; do printf '%s\\n' "$a"; done\n) <>
        "echo on-stderr >&2\nexit #{code}\n"
    )

    File.chmod!(path, 0o755)
    %{"BUENZLI_BIN" => path, "BUENZLI_BIN_UNVERIFIED" => "1"}
  end

  test "runs the binary in the root with the args and returns its output and exit 0", %{
    tmp_dir: dir
  } do
    env = fake_binary!(dir, 0)
    root = File.cd!(dir, &File.cwd!/0)

    assert {out, 0} = Binary.run(["docs", "check", "--root", "a b"], root: dir, env: env)
    assert String.split(out, "\n", trim: true) == [root, "docs", "check", "--root", "a b"]
    refute out =~ "on-stderr"
  end

  test "a non-zero exit is returned, not raised", %{tmp_dir: dir} do
    env = fake_binary!(dir, 3)
    assert {_out, 3} = Binary.run(["docs", "check"], root: dir, env: env)
  end

  test "stderr_to_stdout: true merges stderr into the output", %{tmp_dir: dir} do
    env = fake_binary!(dir, 1)

    assert {out, 1} =
             Binary.run(["docs", "check"], root: dir, env: env, stderr_to_stdout: true)

    assert out =~ "on-stderr"
  end

  test "the unverified warning names the task", %{tmp_dir: dir} do
    env = fake_binary!(dir, 0)
    Binary.run([], root: dir, env: env, task: "buenzli.docs_check")
    assert_received {:mix_shell, :error, [warning]}

    assert warning ==
             "buenzli.docs_check: BUENZLI_BIN is used without a checksum check (BUENZLI_BIN_UNVERIFIED=1)"

    refute_received {:mix_shell, :error, _}
  end

  test "no binary raises one exit-2 line that names BUENZLI_BIN", %{tmp_dir: dir} do
    error =
      assert_raise Mix.Error, fn ->
        Binary.run(["docs", "check"], root: dir, env: %{}, task: "buenzli.docs_check")
      end

    assert error.mix == 2
    assert String.starts_with?(error.message, "buenzli.docs_check: ")
    assert error.message =~ "BUENZLI_BIN"
  end

  test "ensure_apps!/0 loads the OTP applications of the download" do
    assert Binary.ensure_apps!() == :ok

    for app <- [:crypto, :public_key, :ssl, :inets] do
      assert :code.which(app) != :non_existing, inspect(app)
      assert List.keymember?(Application.loaded_applications(), app, 0), inspect(app)
    end
  end
end
