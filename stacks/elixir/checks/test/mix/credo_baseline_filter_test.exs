defmodule Mix.Tasks.Buenzli.CredoBaselineFilterTest do
  @moduledoc """
  `credo_args/0` is the argv `measure/0` runs Credo with. Its check filter must
  select the package checks (`Buenzli.Credo.*`) and leave stock Credo checks out;
  a filter that matches nothing makes `--write` write an empty baseline.
  """
  use ExUnit.Case, async: false

  alias Credo.CLI.Output.Shell
  alias Mix.Tasks.Buenzli.CredoBaseline

  @config """
  %{
    configs: [
      %{
        name: "default",
        files: %{included: ["__DIR__/"], excluded: []},
        checks: %{
          enabled: [
            {Buenzli.Credo.NoProcessSleep, []},
            {Credo.Check.Warning.IoInspect, []}
          ]
        }
      }
    ]
  }
  """

  @source """
  defmodule Fixture do
    def run(x) do
      Process.sleep(10)
      IO.inspect(x)
    end
  end
  """

  setup do
    dir = Path.join(System.tmp_dir!(), "credo_filter_#{System.unique_integer([:positive])}")
    File.mkdir_p!(Path.join(dir, "lib"))
    on_exit(fn -> File.rm_rf!(dir) end)
    File.write!(Path.join(dir, "lib/fixture.ex"), @source)
    config = Path.join(dir, "credo.exs")
    File.write!(config, String.replace(@config, "__DIR__", dir))
    %{config: config}
  end

  defp checks_reported(config) do
    ["credo" | argv] = CredoBaseline.credo_args()

    run_args = argv ++ ["--config-file", config, "--config-name", "default"]

    # Credo prints through its own Shell server, which only suppress_output/1 silences.
    Shell.suppress_output(fn -> send(self(), {:exec, Credo.run(run_args)}) end)
    assert_received {:exec, exec}

    exec |> Credo.Execution.get_issues() |> Enum.map(& &1.check)
  end

  test "selects a Buenzli.Credo issue and leaves a stock Credo issue out", %{config: config} do
    checks = checks_reported(config)

    assert Buenzli.Credo.NoProcessSleep in checks
    refute Credo.Check.Warning.IoInspect in checks
  end

  test "credo_env switches the baseline off with the BUENZLI_BASELINE variable" do
    assert CredoBaseline.credo_env() == [{"BUENZLI_BASELINE", "off"}]
  end

  test "the task has the code path of `mix credo`" do
    assert Mix.Task.requirements(CredoBaseline) == Mix.Task.requirements(Mix.Tasks.Credo)
  end

  describe "the environment is restored after the run" do
    setup %{config: config} do
      dir = Path.dirname(config)
      File.cp!(config, Path.join(dir, ".credo.exs"))
      previous = System.get_env("BUENZLI_BASELINE")
      shell = Mix.shell()
      Mix.shell(Mix.Shell.Process)

      on_exit(fn ->
        System.put_env(%{"BUENZLI_BASELINE" => previous})
        Mix.shell(shell)
      end)

      %{dir: dir}
    end

    for {name, before} <- [{"set before", "on"}, {"unset before", nil}] do
      test name, %{dir: dir} do
        System.put_env(%{"BUENZLI_BASELINE" => unquote(before)})
        File.cd!(dir, fn -> CredoBaseline.run([]) end)
        assert_received {:mix_shell, :info, ["NoProcessSleep: 1 in 1 files"]}
        assert System.get_env("BUENZLI_BASELINE") == unquote(before)
      end
    end

    test "a raising run", %{dir: dir} do
      System.put_env("BUENZLI_BASELINE", "on")
      # Credo raises on a file it cannot open.
      File.ln_s!("nowhere", Path.join(dir, "lib/link.ex"))

      ExUnit.CaptureLog.capture_log(fn ->
        assert_raise Mix.Error, fn -> File.cd!(dir, fn -> CredoBaseline.run([]) end) end
      end)

      assert System.get_env("BUENZLI_BASELINE") == "on"
    end
  end
end
