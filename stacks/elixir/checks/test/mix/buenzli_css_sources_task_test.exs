defmodule Mix.Tasks.Buenzli.CssSourcesTest do
  # Prints through the Mix shell and reads relative paths: global state, never async.
  use ExUnit.Case, async: false

  import ExUnit.CaptureIO

  alias Mix.Tasks.Buenzli.CssSources, as: Task

  @moduletag :tmp_dir

  setup do
    Mix.shell(Mix.Shell.Process)
    on_exit(fn -> Mix.shell(Mix.Shell.IO) end)
    :ok
  end

  defp css!(dir, body) do
    File.mkdir_p!(Path.join(dir, "assets/css"))
    path = Path.join(dir, "assets/css/app.css")
    File.write!(path, body)
    path
  end

  defp run(dir, argv), do: File.cd!(dir, fn -> catch_exit(Task.run(argv)) end)

  defp messages do
    receive do
      {:mix_shell, :info, [m]} -> [m | messages()]
      {:mix_shell, :error, [m]} -> [m | messages()]
    after
      0 -> []
    end
  end

  test "all sources exist", %{tmp_dir: dir} do
    File.mkdir_p!(Path.join(dir, "lib"))
    css!(dir, ~s|@import "tailwindcss";\n@source "../../lib";\n|)

    assert File.cd!(dir, fn -> Task.run([]) end) == :ok
    assert messages() == []
  end

  test "a missing folder is reported with file and line", %{tmp_dir: dir} do
    css!(dir, ~s|@import "tailwindcss";\n@source "../../nope";\n|)

    assert run(dir, []) == {:shutdown, 1}
    assert messages() == ["assets/css/app.css:2: @source path does not exist: ../../nope"]
  end

  test "a glob is checked by its literal prefix", %{tmp_dir: dir} do
    File.mkdir_p!(Path.join(dir, "lib"))
    css!(dir, ~s|@source "../../lib/**/*.ex";\n@source "../../gone/**/*.heex";\n|)

    assert run(dir, []) == {:shutdown, 1}
    assert [msg] = messages()
    assert msg =~ ~r/:2: @source path does not exist: \.\.\/\.\.\/gone\/\*\*\/\*\.heex$/
  end

  test "@source not with a missing path is reported", %{tmp_dir: dir} do
    css!(dir, ~s|@source not "../../vendor";\n|)

    assert run(dir, []) == {:shutdown, 1}
    assert [msg] = messages()
    assert msg =~ ":1: @source path does not exist: ../../vendor"
  end

  test "@source inline is ignored", %{tmp_dir: dir} do
    css!(dir, ~s|@source inline("underline");\n|)

    assert File.cd!(dir, fn -> Task.run([]) end) == :ok
    assert messages() == []
  end

  test "a @source inside a multi-line comment is not reported", %{tmp_dir: dir} do
    css!(dir, "/* old:\n@source \"../../gone\";\n*/\n@source \"../../nope\";\n")

    assert run(dir, []) == {:shutdown, 1}
    assert messages() == ["assets/css/app.css:4: @source path does not exist: ../../nope"]
  end

  test "a @source mentioned mid-line is not a directive", %{tmp_dir: dir} do
    css!(
      dir,
      ~s|a { color: red; } // @source "../../gone"\n.b { content: "@source '../../gone2'"; }\n|
    )

    assert File.cd!(dir, fn -> Task.run([]) end) == :ok
    assert messages() == []
  end

  test "two @source directives on one line are both checked", %{tmp_dir: dir} do
    css!(dir, ~s|@source "../../a"; @source "../../b";\n|)

    assert run(dir, []) == {:shutdown, 1}

    assert messages() == [
             "assets/css/app.css:1: @source path does not exist: ../../a",
             "assets/css/app.css:1: @source path does not exist: ../../b"
           ]
  end

  test "a missing stylesheet exits 2", %{tmp_dir: dir} do
    assert run(dir, ["--file", "nope.css"]) == {:shutdown, 2}
    assert [msg] = messages()
    assert msg =~ "nope.css"
  end

  test "output goes through the shell, not stdout", %{tmp_dir: dir} do
    css!(dir, ~s|@source "../../nope";\n|)
    assert capture_io(fn -> run(dir, []) end) == ""
  end
end
