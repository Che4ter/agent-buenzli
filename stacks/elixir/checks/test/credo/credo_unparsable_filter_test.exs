defmodule Buenzli.Credo.CredoUnparsableFilterTest do
  @moduledoc """
  `Buenzli.Credo.Common.first_reportable/2` never meets a file that does not parse, because
  Credo keeps such a file out of the checks. This pins the filter itself in a real
  `Credo.run/1`, not only the `:invalid` status of `Credo.SourceFile.parse/2`.

  The filter is in Credo 1.7.19 `Credo.CLI.Task.LoadAndValidateSourceFiles.call/2`: it groups
  `Credo.Sources.find(exec)` by `status` and puts only the `:valid` ones into the execution.
  Re-read it on a Credo bump.
  """
  use ExUnit.Case, async: false

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.NoProcessSleep
  alias Credo.CLI.Output.Shell
  alias Mix.Tasks.Buenzli.CredoBaseline

  @config """
  %{
    configs: [
      %{
        name: "default",
        files: %{included: ["__DIR__/"], excluded: []},
        checks: %{enabled: [{Buenzli.Credo.NoProcessSleep, []}]}
      }
    ]
  }
  """

  @good "defmodule Good do\n  def run, do: Process.sleep(10)\nend\n"
  @broken "defmodule Broken do\n  def run, do: Process.sleep(10)\n"

  setup do
    dir = Path.join(System.tmp_dir!(), "credo_unparsable_#{System.unique_integer([:positive])}")
    File.mkdir_p!(Path.join(dir, "lib"))
    on_exit(fn -> File.rm_rf!(dir) end)
    File.write!(Path.join(dir, "lib/good.ex"), @good)
    File.write!(Path.join(dir, "lib/broken.ex"), @broken)
    config = Path.join(dir, "credo.exs")
    File.write!(config, String.replace(@config, "__DIR__", dir))
    %{config: config}
  end

  test "Credo runs checks only on parsable files (first_reportable relies on it)", %{
    config: config
  } do
    ["credo" | argv] = CredoBaseline.credo_args()
    run_args = argv ++ ["--config-file", config, "--config-name", "default"]

    # Credo prints through its own Shell server, which only suppress_output/1 silences.
    Shell.suppress_output(fn -> send(self(), {:exec, Credo.run(run_args)}) end)
    assert_received {:exec, exec}

    issue_files = exec |> Credo.Execution.get_issues() |> Enum.map(& &1.filename)
    source_files = exec |> Credo.Execution.get_source_files() |> Enum.map(& &1.filename)

    assert Enum.any?(issue_files, &String.ends_with?(&1, "lib/good.ex"))
    refute Enum.any?(issue_files, &String.ends_with?(&1, "lib/broken.ex"))
    assert Enum.any?(source_files, &String.ends_with?(&1, "lib/good.ex"))
    refute Enum.any?(source_files, &String.ends_with?(&1, "lib/broken.ex"))
  end

  test "without the filter, first_reportable picks an unparsable file" do
    good = Credo.SourceFile.parse(@good, "lib/good.ex")
    broken = Credo.SourceFile.parse(@broken, "lib/broken.ex")
    assert broken.status == :invalid

    # This is the case the Credo filter keeps out of real runs: a check that reports once per
    # run (`report_once`, `notice_once`) would put its notice on a file that does not parse.
    assert Common.first_reportable([broken, good], NoProcessSleep) == broken
  end
end
