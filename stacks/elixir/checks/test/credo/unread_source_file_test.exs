defmodule Buenzli.Credo.UnreadSourceFileTest do
  # Real Credo runs over fixture folders: the check reads the execution of a run, which
  # `Credo.Test.Case` does not build. Sets MAX_FILES: global state, never async.
  use Credo.Test.Case, async: false

  alias Buenzli.Credo.Common.UnreadFiles
  alias Buenzli.Credo.NoInlineStyle
  alias Buenzli.Credo.NoProcessSleep
  alias Buenzli.Credo.UnreadSourceFile
  alias Credo.CLI.Output.Shell
  alias Credo.Execution

  @moduletag :tmp_dir

  @good "defmodule Good do\n  def run, do: Process.sleep(10)\nend\n"
  @broken "defmodule Broken do\n  def run, do: Process.sleep(10)\n"

  # Parses in milliseconds, never within the timeout 0.
  @large "defmodule Large do\n" <>
           Enum.map_join(1..2000, "", &"  def f#{&1}, do: Process.sleep(#{&1})\n") <> "end\n"

  defp write!(dir, files) do
    for {name, text} <- files do
      path = Path.join(dir, name)
      File.mkdir_p!(Path.dirname(path))
      File.write!(path, text)
    end
  end

  # Runs Credo over `dir`; `opts` are `included:`, `excluded:` (relative to `dir`),
  # `parse_timeout:`, `checks:`, `params:` (of UnreadSourceFile) and `argv:`.
  defp credo(dir, opts \\ []) do
    expand = fn paths -> Enum.map(paths, &(Path.join(dir, &1) <> trailing_slash(&1))) end

    config = %{
      name: "default",
      parse_timeout: Keyword.get(opts, :parse_timeout, 60_000),
      files: %{
        included: expand.(Keyword.get(opts, :included, ["lib/"])),
        excluded: expand.(Keyword.get(opts, :excluded, []))
      },
      checks: %{
        enabled:
          [{UnreadSourceFile, opts[:params] || []}] ++
            for(check <- [NoProcessSleep | opts[:checks] || []], do: {check, []})
      }
    }

    file = Path.join(dir, "credo_config.exs")
    File.write!(file, inspect(%{configs: [config]}, limit: :infinity))
    argv = ["--config-file", file | Keyword.get(opts, :argv, [])]

    # Credo prints through its own Shell server, which only suppress_output/1 silences.
    Shell.suppress_output(fn -> send(self(), {:exec, Credo.run(argv)}) end)
    assert_received {:exec, exec}
    exec
  end

  defp trailing_slash(path), do: if(String.ends_with?(path, "/"), do: "/", else: "")

  defp files_of(exec, check) do
    for issue <- Execution.get_issues(exec), issue.check == check, do: issue.filename
  end

  defp relative(dir, names), do: Enum.map(names, &Path.relative_to_cwd(Path.join(dir, &1)))

  test "a timed-out file is an issue", %{tmp_dir: dir} do
    write!(dir, %{"lib/large.ex" => @large})
    exec = credo(dir, parse_timeout: 0)

    assert [issue] = Execution.get_issues(exec)
    assert issue.check == UnreadSourceFile
    assert issue.filename == hd(relative(dir, ["lib/large.ex"]))
    assert issue.line_no == nil
    assert issue.message =~ "`parse_timeout: 60_000`"
    assert issue.message =~ "`files: excluded:` of `.credo.exs`"
    assert Execution.get_exit_status(exec) == 16
  end

  test "an unparsable file is an issue, a parsed one is not", %{tmp_dir: dir} do
    write!(dir, %{"lib/broken.ex" => @broken, "lib/good.ex" => @good, "lib/run.exs" => @broken})
    exec = credo(dir)

    assert UnreadFiles.list(exec) == relative(dir, ["lib/broken.ex", "lib/run.exs"])
    assert files_of(exec, UnreadSourceFile) == UnreadFiles.list(exec)
    assert files_of(exec, NoProcessSleep) == relative(dir, ["lib/good.ex"])
  end

  test "all files unread", %{tmp_dir: dir} do
    write!(dir, %{"lib/a.ex" => @broken, "lib/b.ex" => @broken})
    exec = credo(dir)

    assert Execution.get_source_files(exec) == []
    assert files_of(exec, UnreadSourceFile) == relative(dir, ["lib/a.ex", "lib/b.ex"])
  end

  test "files that all parse give none", %{tmp_dir: dir} do
    write!(dir, %{"lib/good.ex" => @good})
    assert dir |> credo() |> files_of(UnreadSourceFile) == []
  end

  test "a named path", %{tmp_dir: dir} do
    write!(dir, %{"lib/a.ex" => @broken, "lib/b.ex" => @broken, "lib/good.ex" => @good})

    assert dir |> credo(argv: [Path.join(dir, "lib/a.ex")]) |> files_of(UnreadSourceFile) ==
             relative(dir, ["lib/a.ex"])

    assert dir |> credo(argv: [Path.join(dir, "lib/good.ex")]) |> files_of(UnreadSourceFile) == []
  end

  test "stdin gives none", %{tmp_dir: dir} do
    write!(dir, %{"lib/a.ex" => @broken})

    ExUnit.CaptureIO.capture_io(@broken, fn ->
      exec = credo(dir, argv: ["--read-from-stdin"])
      send(self(), {:stdin, exec.read_from_stdin, UnreadFiles.list(exec)})
    end)

    assert_received {:stdin, true, []}
  end

  test "excluded files give none", %{tmp_dir: dir} do
    write!(dir, %{"lib/skip/a.ex" => @broken, "lib/good.ex" => @good, "other/b.ex" => @broken})
    assert dir |> credo(excluded: ["lib/skip/"]) |> files_of(UnreadSourceFile) == []
  end

  test "a .heex file named in included", %{tmp_dir: dir} do
    write!(dir, %{
      "lib/page.html.heex" => ~s(<div style="a: b">x</div>\n),
      "lib/page.ex" => ~s[defmodule Page do\n  def a(assigns), do: ~H(<p style="a: b" />)\nend\n]
    })

    exec = credo(dir, included: ["lib/", "lib/**/*.heex"], checks: [NoInlineStyle])

    assert files_of(exec, UnreadSourceFile) == []
    # The check reads the template itself, once, though two patterns name it.
    assert files_of(exec, NoInlineStyle) == relative(dir, ["lib/page.ex", "lib/page.html.heex"])
  end

  test "a linked project folder", %{tmp_dir: dir} do
    write!(dir, %{"real/lib/a.ex" => @broken, "real/lib/good.ex" => @good})
    File.ln_s!(Path.join(dir, "real"), Path.join(dir, "link"))

    assert dir |> credo(included: ["link/lib/"]) |> files_of(UnreadSourceFile) ==
             relative(dir, ["link/lib/a.ex"])
  end

  test "a run on another folder finds the paths of its config below that folder", %{tmp_dir: dir} do
    write!(dir, %{"lib/a.ex" => @broken, "lib/good.ex" => @good})

    config = %{
      name: "default",
      files: %{included: ["lib/"], excluded: []},
      checks: %{enabled: [{UnreadSourceFile, []}]}
    }

    File.write!(Path.join(dir, ".credo.exs"), inspect(%{configs: [config]}))
    Shell.suppress_output(fn -> send(self(), {:exec, Credo.run([dir])}) end)
    assert_received {:exec, exec}
    assert files_of(exec, UnreadSourceFile) == relative(dir, ["lib/a.ex"])
  end

  test "Credo's general params hold", %{tmp_dir: dir} do
    write!(dir, %{"lib/a.ex" => @broken})
    exec = credo(dir, params: [exit_status: 3])
    assert Execution.get_exit_status(exec) == 3
  end

  test "an umbrella's glob", %{tmp_dir: dir} do
    write!(dir, %{"apps/one/lib/a.ex" => @broken, "apps/two/lib/good.ex" => @good})

    assert dir |> credo(included: ["apps/*/lib/"]) |> files_of(UnreadSourceFile) ==
             relative(dir, ["apps/one/lib/a.ex"])
  end

  test "MAX_FILES cuts both lists alike", %{tmp_dir: dir} do
    write!(dir, %{"lib/a.ex" => @good, "lib/b.ex" => @broken})
    previous = System.get_env("MAX_FILES")
    System.put_env("MAX_FILES", "1")

    on_exit(fn ->
      if previous,
        do: System.put_env("MAX_FILES", previous),
        else: System.delete_env("MAX_FILES")
    end)

    assert dir |> credo() |> files_of(UnreadSourceFile) == []
  end

  test "run_check/3 in a project's test gives none" do
    @good |> to_source_file("lib/good.ex") |> run_check(UnreadSourceFile) |> refute_issues()
  end

  test "run/2 reports nothing for a file that was read" do
    assert UnreadSourceFile.run(Credo.SourceFile.parse(@good, "lib/good.ex"), []) == []
  end
end
