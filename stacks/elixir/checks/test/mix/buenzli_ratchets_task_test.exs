defmodule Mix.Tasks.Buenzli.RatchetsTaskTest do
  # Changes the working directory and the Mix shell: global state, never async.
  use ExUnit.Case, async: false

  alias Mix.Tasks.Buenzli.Ratchets

  @moduletag :tmp_dir
  @file_path "config/buenzli_ratchets.exs"

  setup %{tmp_dir: dir} do
    shell = Mix.shell()
    Mix.shell(Mix.Shell.Process)
    on_exit(fn -> Mix.shell(shell) end)

    # The default web folder of this Mix project, which the task reads.
    File.mkdir_p!(Path.join(dir, "lib/#{Mix.Project.config()[:app]}_web"))
    :ok
  end

  defp run(dir, args), do: File.cd!(dir, fn -> Ratchets.run(args) end)

  test "--write writes the ratchet file", %{tmp_dir: dir} do
    run(dir, ["--write"])
    assert File.exists?(Path.join(dir, @file_path))
  end

  defp form!(dir) do
    web = "lib/#{Mix.Project.config()[:app]}_web"
    File.write!(Path.join(dir, "#{web}/page.html.heex"), "<form></form>\n")
  end

  defp commit!(dir, counts) do
    File.mkdir_p!(Path.join(dir, Path.dirname(@file_path)))
    File.write!(Path.join(dir, @file_path), Buenzli.Ratchets.render(counts))
  end

  defp committed(dir), do: dir |> Path.join(@file_path) |> Code.eval_file() |> elem(0)

  test "a rise is refused and the file keeps its bytes", %{tmp_dir: dir} do
    form!(dir)
    commit!(dir, %{raw_form_tags: 0, for_without_key: 2})
    before = File.read!(Path.join(dir, @file_path))

    error = assert_raise Mix.Error, fn -> run(dir, ["--write"]) end
    assert error.mix == 1
    assert error.message =~ "--allow-rise"
    assert error.message =~ @file_path
    assert File.read!(Path.join(dir, @file_path)) == before
    assert_received {:mix_shell, :error, [line]}
    assert line == "rose: raw_form_tags #{@file_path}: committed 0, now 1"
    refute_received {:mix_shell, _, _}
  end

  test "--allow-rise writes it", %{tmp_dir: dir} do
    form!(dir)
    commit!(dir, %{raw_form_tags: 0})

    run(dir, ["--write", "--allow-rise"])
    assert committed(dir).raw_form_tags == 1
    line = "rose: raw_form_tags #{@file_path}: committed 0, now 1"
    assert_received {:mix_shell, :info, [^line]}
  end

  test "--write on a ratchet file that does not evaluate is refused and keeps its bytes",
       %{tmp_dir: dir} do
    text = "%{\n<<<<<<< ours\n"
    File.mkdir_p!(Path.join(dir, Path.dirname(@file_path)))
    File.write!(Path.join(dir, @file_path), text)

    error = assert_raise ArgumentError, fn -> run(dir, ["--write"]) end
    assert error.message =~ "#{@file_path} does not evaluate, so nothing was written."
    assert error.message =~ "delete it for a first write"
    assert error.message =~ "--write --allow-rise"
    assert error.message =~ "version control marker"
    assert File.read!(Path.join(dir, @file_path)) == text
  end

  test "a new ratchet key needs no flag", %{tmp_dir: dir} do
    form!(dir)
    commit!(dir, %{for_without_key: 0})

    run(dir, ["--write"])
    assert committed(dir).raw_form_tags == 1
  end

  test "a fall needs no flag", %{tmp_dir: dir} do
    commit!(dir, %{raw_form_tags: 3})

    run(dir, ["--write"])
    assert committed(dir).raw_form_tags == 0
  end

  test "--allow-rise without --write is a usage error", %{tmp_dir: dir} do
    error = assert_raise Mix.Error, fn -> run(dir, ["--allow-rise"]) end
    assert error.mix == 2
    assert error.message =~ "usage: mix buenzli.ratchets"
    refute_received {:mix_shell, _, _}
  end

  for args <- [["write"], ["--write", "x"]] do
    test "a stray word is a usage error and writes nothing: #{inspect(args)}", %{tmp_dir: dir} do
      error = assert_raise Mix.Error, fn -> run(dir, unquote(args)) end
      assert error.mix == 2
      assert error.message =~ "usage: mix buenzli.ratchets"
      refute File.exists?(Path.join(dir, @file_path))
      refute_received {:mix_shell, _, _}
    end
  end

  test "a mistyped flag is a usage error with exit 2" do
    for args <- [["--wriet"], ["--write", "--alow-rise"], ["--write=maybe"]] do
      error = assert_raise Mix.Error, fn -> Mix.Tasks.Buenzli.Ratchets.run(args) end
      assert error.mix == 2
      assert error.message =~ "usage: mix buenzli."
    end
  end
end
