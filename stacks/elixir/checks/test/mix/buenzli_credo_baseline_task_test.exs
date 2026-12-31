defmodule Mix.Tasks.Buenzli.CredoBaselineTaskTest do
  # Changes the working directory, the environment and the Mix shell: global state, never async.
  use ExUnit.Case, async: false

  import ExUnit.CaptureIO

  alias Credo.CLI.Output.Shell
  alias Mix.Tasks.Buenzli.CredoBaseline

  # A project's Credo plugin that stops the run after the config was read.
  defmodule HaltingPlugin do
    def init(exec), do: Credo.Execution.halt(exec, "stopped")
  end

  @moduletag :tmp_dir
  @baseline "config/buenzli_baseline.exs"
  @large "defmodule Large do\n" <>
           Enum.map_join(1..2000, "", &"  def f#{&1}, do: Process.sleep(#{&1})\n") <> "end\n"

  setup %{tmp_dir: dir} do
    shell = Mix.shell()
    Mix.shell(Mix.Shell.Process)
    on_exit(fn -> Mix.shell(shell) end)

    File.mkdir_p!(Path.join(dir, "lib"))
    File.mkdir_p!(Path.join(dir, "config"))
    write!(dir, ".credo.exs", config())

    write!(dir, "lib/sleeps.ex", "defmodule Sleeps do\n  def run, do: Process.sleep(1)\nend\n")

    :ok
  end

  defp write!(dir, name, text), do: File.write!(Path.join(dir, name), text)

  # A complete config: Credo also merges the `.credo.exs` files of the folders above.
  defp config(opts \\ []) do
    inspect(%{
      configs: [
        %{
          name: "default",
          parse_timeout: opts[:parse_timeout] || 60_000,
          plugins: opts[:plugins] || [],
          files: %{included: opts[:included] || ["lib/"], excluded: []},
          checks: %{enabled: opts[:checks] || [{Buenzli.Credo.NoProcessSleep, []}]}
        }
      ]
    })
  end

  # Credo's warnings on stderr.
  defp run(dir, args) do
    {_result, warnings} =
      with_io(:stderr, fn -> File.cd!(dir, fn -> CredoBaseline.run(args) end) end)

    warnings
  end

  defp failure(dir, args), do: assert_raise(Mix.Error, fn -> run(dir, args) end)

  # The issue counts the task prints, checks and writes.
  defp assert_counts(dir) do
    run(dir, ["--write"])
    assert_received {:mix_shell, :info, ["wrote " <> _]}
    {counts, _} = Code.eval_file(Path.join(dir, @baseline))
    assert counts == %{"NoProcessSleep" => %{"lib/sleeps.ex" => 1}}

    # The committed count holds the issue: the check counts it raw.
    run(dir, ["--check"])
    assert_received {:mix_shell, :info, ["guardrail baseline is current (1 issues)"]}

    run(dir, [])
    assert_received {:mix_shell, :info, ["NoProcessSleep: 1 in 1 files"]}
  end

  test "counts the raw issues and prints no report", %{tmp_dir: dir} do
    # Credo prints through its Shell server, so to that process's group leader.
    shell = Process.whereis(Shell)
    {:group_leader, leader} = Process.info(shell, :group_leader)
    {:ok, output} = StringIO.open("")
    Process.group_leader(shell, output)
    on_exit(fn -> Process.group_leader(shell, leader) end)

    assert_counts(dir)
    assert StringIO.contents(output) == {"", ""}
    assert Process.info(shell, :group_leader) == {:group_leader, output}
  end

  test "a hard site is in no count and leaves no stale entry", %{tmp_dir: dir} do
    sql = %{name: "sql", id: "UNSAFE-03", calls: [{"Repo.query!", 0}], hard_when: :interpolated}
    checks = [{Buenzli.Credo.UnsafeApi, categories: [sql]}]
    write!(dir, ".credo.exs", config(checks: checks))

    write!(dir, "lib/sql.ex", ~S"""
    defmodule Sql do
      def fixed, do: Repo.query!("select 1")
      def built(table), do: Repo.query!("select * from #{table}")
    end
    """)

    run(dir, ["--write"])
    {counts, _} = Code.eval_file(Path.join(dir, @baseline))
    assert counts == %{"UnsafeApi" => %{"lib/sql.ex" => 1}}

    run(dir, ["--check"])

    Shell.suppress_output(fn ->
      send(self(), {:exec, File.cd!(dir, fn -> Credo.run(["--strict"]) end)})
    end)

    assert_received {:exec, exec}
    assert [%{line_no: 3}] = Credo.Execution.get_issues(exec)
  end

  test "a site that a Credo comment disables is in no written count", %{tmp_dir: dir} do
    write!(dir, "lib/sleeps.ex", """
    defmodule Sleeps do
      def a, do: Process.sleep(1)
      # credo:disable-for-next-line Buenzli.Credo.NoProcessSleep
      def b, do: Process.sleep(2)
    end
    """)

    assert_counts(dir)
  end

  test "a run of mix credo counts a disabled site as --write does", %{tmp_dir: dir} do
    held = "  def a, do: Process.sleep(1)\n"

    for {name, disabled} <- [
          {"next line",
           "  # credo:disable-for-next-line Buenzli.Credo.NoProcessSleep\n  def b, do: Process.sleep(2)\n"},
          {"previous line",
           "  def b, do: Process.sleep(2)\n  # credo:disable-for-previous-line\n"},
          {"lines",
           "  # credo:disable-for-lines:2 Buenzli.Credo.NoProcessSleep\n  def b, do: Process.sleep(2)\n  def c, do: Process.sleep(2)\n"}
        ] do
      write!(dir, "lib/sleeps.ex", "defmodule Sleeps do\n#{held}#{disabled}end\n")
      run(dir, ["--write", "--allow-rise"])
      {counts, _} = Code.eval_file(Path.join(dir, @baseline))
      assert counts == %{"NoProcessSleep" => %{"lib/sleeps.ex" => 1}}, name

      Shell.suppress_output(fn ->
        send(self(), {:exec, File.cd!(dir, fn -> Credo.run(["--strict"]) end)})
      end)

      assert_received {:exec, exec}
      assert Credo.Execution.get_issues(exec) == [], name
    end
  end

  test "a .heex file named in included runs as without it", %{tmp_dir: dir} do
    write!(dir, "lib/page.html.heex", "<p :for={x <- @xs}>{x}</p>\n")
    write!(dir, ".credo.exs", config(included: ["lib/", "lib/**/*.heex"]))
    assert_counts(dir)
    # Credo's own warnings are not swallowed with its report.
    assert run(dir, []) =~ "lib/page.html.heex"
  end

  test "a template's sites are counted, held and told when they rise", %{tmp_dir: dir} do
    template = "<p style=\"color: red\">a</p>\n<p style=\"color: red\">b</p>\n"
    write!(dir, "lib/page.html.heex", template)
    write!(dir, ".credo.exs", config(checks: [{Buenzli.Credo.NoInlineStyle, []}]))

    run(dir, ["--write"])
    {counts, _} = Code.eval_file(Path.join(dir, @baseline))
    assert counts == %{"NoInlineStyle" => %{"lib/page.html.heex" => 2}}
    run(dir, ["--check"])

    write!(dir, "lib/page.html.heex", template <> "<p style=\"color: red\">c</p>\n")
    assert failure(dir, ["--check"]).message =~ "stale"
    assert_received {:mix_shell, :error, ["rose: NoInlineStyle lib/page.html.heex" <> _]}
  end

  for {name, text, timeout} <- [
        {"an unparsable file", "defmodule Unread do\n", 60_000},
        {"a timed-out file", @large, 0}
      ],
      args <- [[], ["--check"], ["--write"]] do
    test "#{name}: #{inspect(args)} exits 2, names it and writes nothing", %{tmp_dir: dir} do
      write!(dir, @baseline, "%{}\n")
      write!(dir, "lib/unread.ex", unquote(text))
      write!(dir, ".credo.exs", config(parse_timeout: unquote(timeout)))

      error = failure(dir, unquote(args))
      assert error.mix == 2
      assert error.message =~ "did not read"
      assert error.message =~ "lib/unread.ex"
      assert File.read!(Path.join(dir, @baseline)) == "%{}\n"
      refute_received {:mix_shell, _, _}
    end
  end

  for args <- [["gate"], ["write"], ["--write", "x"]] do
    test "a stray word is a usage error and writes nothing: #{inspect(args)}", %{tmp_dir: dir} do
      error = failure(dir, unquote(args))
      assert error.mix == 2
      assert error.message =~ "usage: mix buenzli.credo_baseline"
      refute File.exists?(Path.join(dir, @baseline))
      refute_received {:mix_shell, _, _}
    end
  end

  for {name, check} <- [
        {"only another check", {Credo.Check.Warning.IoInspect, []}},
        {"its one Buenzli check off", {Buenzli.Credo.NoProcessSleep, false}}
      ],
      args <- [[], ["--check"], ["--write"], ["--gate"]] do
    test "a config without a Buenzli check is exit 2: #{name}, #{inspect(args)}",
         %{tmp_dir: dir} do
      write!(dir, @baseline, "%{}\n")
      write!(dir, ".credo.exs", config(checks: [unquote(Macro.escape(check))]))

      capture_io(fn ->
        error = failure(dir, unquote(args))
        assert error.mix == 2
        assert error.message =~ "no enabled check is a Buenzli check"
      end)

      assert File.read!(Path.join(dir, @baseline)) == "%{}\n"
      refute_received {:mix_shell, _, _}
    end
  end

  defp sleeps_file(dir, name, sites) do
    body = Enum.map_join(1..sites//1, "", &"  def f#{&1}, do: Process.sleep(#{&1})\n")
    write!(dir, name, "defmodule #{Macro.camelize(Path.basename(name, ".ex"))} do\n#{body}end\n")
  end

  defp committed!(dir, counts), do: write!(dir, @baseline, inspect(counts))

  defp written(dir), do: dir |> Path.join(@baseline) |> Code.eval_file() |> elem(0)

  # `--write` exits 1, names each risen file and leaves the baseline byte for byte.
  defp assert_refused(dir, lines) do
    path = Path.join(dir, @baseline)
    before = File.read!(path)

    error = failure(dir, ["--write"])
    assert error.mix == 1
    assert error.message =~ "--allow-rise"
    assert error.message =~ @baseline
    assert File.read!(path) == before

    for line <- lines, do: assert_received({:mix_shell, :error, [^line]})
    refute_received {:mix_shell, _, _}
  end

  test "a rise is refused and the file keeps its bytes", %{tmp_dir: dir} do
    sleeps_file(dir, "lib/sleeps.ex", 2)
    committed!(dir, %{"NoProcessSleep" => %{"lib/sleeps.ex" => 1}})

    assert_refused(dir, ["rose: NoProcessSleep lib/sleeps.ex: baseline 1, now 2"])
  end

  test "a check that the file does not hold yet is a rise", %{tmp_dir: dir} do
    committed!(dir, %{})

    assert_refused(dir, ["rose: NoProcessSleep lib/sleeps.ex: baseline 0, now 1"])
  end

  test "a fall in one file does not pay for a rise in another", %{tmp_dir: dir} do
    sleeps_file(dir, "lib/sleeps.ex", 2)
    sleeps_file(dir, "lib/falls.ex", 1)
    counts = %{"lib/falls.ex" => 3, "lib/sleeps.ex" => 1}
    committed!(dir, %{"NoProcessSleep" => counts})

    assert_refused(dir, ["rose: NoProcessSleep lib/sleeps.ex: baseline 1, now 2"])
  end

  test "--allow-rise writes it", %{tmp_dir: dir} do
    sleeps_file(dir, "lib/sleeps.ex", 2)
    committed!(dir, %{"NoProcessSleep" => %{"lib/sleeps.ex" => 1}})

    run(dir, ["--write", "--allow-rise"])
    assert written(dir) == %{"NoProcessSleep" => %{"lib/sleeps.ex" => 2}}
    assert_received {:mix_shell, :info, ["rose: NoProcessSleep lib/sleeps.ex: baseline 1, now 2"]}
  end

  test "--allow-rise names no rise on a first write and for a renamed file", %{tmp_dir: dir} do
    run(dir, ["--write", "--allow-rise"])
    refute_received {:mix_shell, :info, ["rose: " <> _]}

    committed!(dir, %{"NoProcessSleep" => %{"lib/gone.ex" => 1}})
    run(dir, ["--write", "--allow-rise"])
    assert written(dir) == %{"NoProcessSleep" => %{"lib/sleeps.ex" => 1}}
    refute_received {:mix_shell, :info, ["rose: " <> _]}
  end

  test "--allow-rise writes over a baseline that does not evaluate", %{tmp_dir: dir} do
    write!(dir, @baseline, "%{\n<<<<<<< ours\n")

    run(dir, ["--write", "--allow-rise"])
    assert written(dir) == %{"NoProcessSleep" => %{"lib/sleeps.ex" => 1}}
    assert_received {:mix_shell, :info, ["the old file could not be read, so no rise is named"]}
  end

  for args <- [["--write"], ["--check"]] do
    name = "#{hd(args)} on a baseline that does not evaluate is refused and keeps its bytes"

    test name, %{tmp_dir: dir} do
      text = "%{\n<<<<<<< ours\n"
      write!(dir, @baseline, text)

      error = assert_raise ArgumentError, fn -> run(dir, unquote(args)) end
      assert error.message =~ "#{@baseline} does not evaluate, so nothing was written."
      assert error.message =~ "delete it for a first write"
      assert error.message =~ "--write --allow-rise"
      assert error.message =~ "version control marker"
      assert File.read!(Path.join(dir, @baseline)) == text
    end
  end

  test "a first write needs no flag", %{tmp_dir: dir} do
    run(dir, ["--write"])
    assert written(dir) == %{"NoProcessSleep" => %{"lib/sleeps.ex" => 1}}
  end

  test "a fall needs no flag", %{tmp_dir: dir} do
    committed!(dir, %{"NoProcessSleep" => %{"lib/sleeps.ex" => 2}})

    run(dir, ["--write"])
    assert written(dir) == %{"NoProcessSleep" => %{"lib/sleeps.ex" => 1}}
  end

  test "a rename is free up to the old allowance and refused above it", %{tmp_dir: dir} do
    File.rm!(Path.join(dir, "lib/sleeps.ex"))
    sleeps_file(dir, "lib/one.ex", 1)
    sleeps_file(dir, "lib/two.ex", 1)
    gone = %{"lib/old.ex" => 1, "lib/older.ex" => 1}
    committed!(dir, %{"NoProcessSleep" => gone})

    run(dir, ["--write"])
    counts = %{"NoProcessSleep" => %{"lib/one.ex" => 1, "lib/two.ex" => 1}}
    assert written(dir) == counts

    committed!(dir, %{"NoProcessSleep" => gone})
    sleeps_file(dir, "lib/two.ex", 2)
    flush()

    assert_refused(dir, [
      "rose: NoProcessSleep lib/one.ex: baseline 0, now 1",
      "rose: NoProcessSleep lib/two.ex: baseline 0, now 2"
    ])
  end

  test "a file that still exists, or an entry of another check, frees nothing",
       %{tmp_dir: dir} do
    sleeps_file(dir, "lib/sleeps.ex", 2)
    write!(dir, "lib/still.ex", "defmodule Still do\nend\n")

    committed!(dir, %{
      "NoProcessSleep" => %{"lib/sleeps.ex" => 1, "lib/still.ex" => 3},
      "NoAliveAssert" => %{"lib/gone.ex" => 3}
    })

    assert_refused(dir, ["rose: NoProcessSleep lib/sleeps.ex: baseline 1, now 2"])
  end

  for args <- [
        ["--allow-rise"],
        ["--check", "--allow-rise"],
        ["--gate", "--allow-rise"],
        ["--write", "--check", "--allow-rise"],
        ["--write", "--gate", "--allow-rise"]
      ] do
    test "--allow-rise goes with --write alone: #{inspect(args)}", %{tmp_dir: dir} do
      error = failure(dir, unquote(args))
      assert error.mix == 2
      assert error.message =~ "usage: mix buenzli.credo_baseline"
      refute File.exists?(Path.join(dir, @baseline))
      refute_received {:mix_shell, _, _}
    end
  end

  defp flush do
    receive do
      {:mix_shell, _, _} -> flush()
    after
      0 -> :ok
    end
  end

  test "a config that does not parse stops with exit 2", %{tmp_dir: dir} do
    write!(dir, ".credo.exs", "%{")

    error = failure(dir, ["--check"])
    assert error.mix == 2
    assert error.message =~ "`mix credo` failed"
  end

  test "a halted run stops with exit 2 and writes nothing", %{tmp_dir: dir} do
    write!(dir, ".credo.exs", config(plugins: [{HaltingPlugin, []}]))

    error = failure(dir, ["--write"])
    assert error.mix == 2
    assert error.message =~ "`mix credo` failed"
    refute File.exists?(Path.join(dir, @baseline))
  end

  test "a file that Credo cannot open stops with exit 2", %{tmp_dir: dir} do
    File.ln_s!("nowhere", Path.join(dir, "lib/link.ex"))
    leader = Process.info(Process.whereis(Shell), :group_leader)

    ExUnit.CaptureLog.capture_log(fn ->
      error = failure(dir, ["--write"])
      assert error.mix == 2
      assert error.message =~ "`mix credo` failed"
    end)

    refute File.exists?(Path.join(dir, @baseline))
    assert Process.info(Process.whereis(Shell), :group_leader) == leader
  end

  test "--gate starts Credo in a VM that has not started it", %{tmp_dir: dir} do
    baseline(dir, sleeps(1))
    :ok = Application.stop(:credo)
    on_exit(fn -> {:ok, _apps} = Application.ensure_all_started(:credo) end)

    capture_io(fn ->
      # The task is the parent of what it starts; wait until that is gone.
      task = Task.async(fn -> {status(dir, ["--gate"]), Process.whereis(Shell)} end)
      assert {0, shell} = Task.await(task, 60_000)
      ref = Process.monitor(shell)
      assert_receive {:DOWN, ^ref, :process, ^shell, _reason}
    end)
  end

  describe "--gate gives the verdict of `mix credo --strict` and then `--check`" do
    # Credo prints through its Shell server, so to that process's group leader.
    setup do
      {:ok, _apps} = Application.ensure_all_started(:credo)
      shell = Process.whereis(Shell)
      {:group_leader, leader} = Process.info(shell, :group_leader)
      {:ok, output} = StringIO.open("")
      Process.group_leader(shell, output)
      on_exit(fn -> Process.group_leader(shell, leader) end)
      %{output: output}
    end

    @sleep {Buenzli.Credo.NoProcessSleep, []}
    @two "defmodule Sleeps do\n  def a, do: Process.sleep(1)\n  def b, do: Process.sleep(2)\nend\n"
    @disabled "defmodule Sleeps do\n" <>
                "  # credo:disable-for-next-line Buenzli.Credo.NoProcessSleep\n" <>
                "  def run, do: Process.sleep(1)\nend\n"

    defp baseline(dir, counts), do: write!(dir, @baseline, inspect(counts))
    defp sleeps(count), do: %{"NoProcessSleep" => %{"lib/sleeps.ex" => count}}

    # The status of `mix credo --strict`, and when that passes of `--check`.
    defp two_runs(dir) do
      {status, _warnings} =
        with_io(:stderr, fn ->
          File.cd!(dir, fn -> Credo.Execution.get_exit_status(Credo.run(["--strict"])) end)
        end)

      if status == 0, do: status(dir, ["--check"]), else: status
    end

    defp status(dir, args) do
      run(dir, args)
      0
    catch
      :exit, {:shutdown, status} -> status
      :error, %Mix.Error{mix: status} -> status
    end

    # The gate runs first: it must not depend on a run before it. It leaves the baseline alone.
    defp verdict(dir) do
      before = File.read(Path.join(dir, @baseline))
      gate = status(dir, ["--gate"])
      lines = shell_lines()
      assert File.read(Path.join(dir, @baseline)) == before
      assert gate == two_runs(dir)
      shell_lines()
      {gate, lines}
    end

    defp shell_lines do
      receive do
        {:mix_shell, _kind, [line]} -> [line | shell_lines()]
      after
        0 -> []
      end
    end

    test "a count at its allowance passes, with Credo's report", %{tmp_dir: dir, output: output} do
      baseline(dir, sleeps(1))

      assert verdict(dir) == {0, ["guardrail baseline is current (1 issues)"]}
      assert elem(StringIO.contents(output), 1) =~ "Analysis took"
    end

    test "every issue of a file is counted", %{tmp_dir: dir} do
      write!(dir, "lib/sleeps.ex", @two)
      baseline(dir, sleeps(2))

      assert verdict(dir) == {0, ["guardrail baseline is current (2 issues)"]}
    end

    test "a count above the allowance fails with Credo's status", %{tmp_dir: dir, output: output} do
      baseline(dir, sleeps(1))
      write!(dir, "lib/sleeps.ex", @two)

      assert {status, []} = verdict(dir)
      assert status > 1
      assert elem(StringIO.contents(output), 1) =~ "lib/sleeps.ex"
    end

    test "a lowered count fails with Credo's status", %{tmp_dir: dir} do
      baseline(dir, sleeps(2))

      assert {status, []} = verdict(dir)
      assert status > 1
    end

    test "a lowered count fails also where Credo passes", %{tmp_dir: dir} do
      write!(dir, ".credo.exs", config(checks: [{Buenzli.Credo.NoProcessSleep, exit_status: 0}]))
      baseline(dir, sleeps(2))

      assert verdict(dir) ==
               {1, ["can be lowered: NoProcessSleep lib/sleeps.ex: baseline 2, now 1"]}
    end

    for {name, entry} <- [
          {"of a check that is off", %{"NoAliveAssert" => %{"lib/sleeps.ex" => 1}}},
          {"of a file that is gone", %{"NoProcessSleep" => %{"lib/gone.ex" => 1}}}
        ] do
      test "an entry #{name} fails", %{tmp_dir: dir} do
        [{check, files}] = Map.to_list(unquote(Macro.escape(entry)))
        [{file, 1}] = Map.to_list(files)
        baseline(dir, Map.merge(sleeps(1), %{check => files}, fn _, a, b -> Map.merge(a, b) end))

        assert verdict(dir) == {1, ["can be lowered: #{check} #{file}: baseline 1, now 0"]}
      end
    end

    test "an issue of a Credo check fails", %{tmp_dir: dir} do
      checks = [@sleep, {Credo.Check.Warning.IoInspect, []}]
      write!(dir, ".credo.exs", config(checks: checks))
      write!(dir, "lib/shows.ex", "defmodule Shows do\n  def run(x), do: IO.inspect(x)\nend\n")
      baseline(dir, sleeps(1))

      assert {status, []} = verdict(dir)
      assert status > 1
    end

    test "an issue of a check of another package is not counted", %{tmp_dir: dir} do
      checks = [@sleep, {Credo.Check.Warning.IoInspect, exit_status: 0}]
      write!(dir, ".credo.exs", config(checks: checks))
      write!(dir, "lib/shows.ex", "defmodule Shows do\n  def run(x), do: IO.inspect(x)\nend\n")
      baseline(dir, sleeps(1))

      assert verdict(dir) == {0, ["guardrail baseline is current (1 issues)"]}
    end

    test "an unread file exits 2", %{tmp_dir: dir} do
      baseline(dir, sleeps(1))
      write!(dir, "lib/unread.ex", "defmodule Unread do\n")

      error = assert_raise Mix.Error, fn -> run(dir, ["--gate"]) end
      assert error.mix == 2
      assert error.message =~ "lib/unread.ex"
      assert verdict(dir) == {2, []}
    end

    test "an issue that only --strict shows is counted", %{tmp_dir: dir} do
      params = [priority: :low, exit_status: 0]
      write!(dir, ".credo.exs", config(checks: [{Buenzli.Credo.NoProcessSleep, params}]))

      assert verdict(dir) == {1, ["rose: NoProcessSleep lib/sleeps.ex: baseline 0, now 1"]}
    end

    test "an unread file exits 2 also when Credo's own status is not 0", %{tmp_dir: dir} do
      write!(dir, ".credo.exs", config(checks: [@sleep, {Buenzli.Credo.UnreadSourceFile, []}]))
      baseline(dir, sleeps(1))
      write!(dir, "lib/unread.ex", "defmodule Unread do\n")

      assert status(dir, ["--gate"]) == 2
      assert two_runs(dir) > 2
    end

    test "a site that a Credo comment disables is not counted", %{tmp_dir: dir} do
      write!(dir, "lib/sleeps.ex", @disabled)
      assert verdict(dir) == {0, ["guardrail baseline is current (0 issues)"]}
      # Credo itself reports the allowance that is too high, as for a site that was fixed.
      baseline(dir, sleeps(1))
      assert {status, []} = verdict(dir)
      assert status > 0
    end

    test "an issue below the run's priority is not counted", %{tmp_dir: dir} do
      write!(dir, ".credo.exs", config(checks: [{Buenzli.Credo.NoProcessSleep, priority: -105}]))

      assert verdict(dir) == {0, ["guardrail baseline is current (0 issues)"]}
    end

    test "an issue that no baseline holds is not counted", %{tmp_dir: dir} do
      # SizeGuard reports a stale allowlist entry itself, past `Baseline.apply/4`.
      params = [placeholders: :allow, allowlist: [{"lib/sleeps.ex", :gone}], exit_status: 0]
      write!(dir, ".credo.exs", config(checks: [@sleep, {Buenzli.Credo.SizeGuard, params}]))
      baseline(dir, sleeps(1))

      assert verdict(dir) == {0, ["guardrail baseline is current (1 issues)"]}
    end

    test "an issue that the run reports and the baseline saw counts once", %{tmp_dir: dir} do
      write!(dir, ".credo.exs", config(checks: [{Buenzli.Credo.NoProcessSleep, exit_status: 0}]))

      assert verdict(dir) == {1, ["rose: NoProcessSleep lib/sleeps.ex: baseline 0, now 1"]}
    end

    test "a second run in the same VM starts from nothing", %{tmp_dir: dir} do
      baseline(dir, sleeps(1))

      assert verdict(dir) == verdict(dir)
      assert :ets.whereis(Buenzli.Credo.Baseline) == :undefined
    end

    test "a halted run exits 2", %{tmp_dir: dir} do
      write!(dir, ".credo.exs", config(plugins: [{HaltingPlugin, []}]))

      error = assert_raise Mix.Error, fn -> run(dir, ["--gate"]) end
      assert error.mix == 2
      assert :ets.whereis(Buenzli.Credo.Baseline) == :undefined
    end

    test "--gate writes nothing, also beside --write", %{tmp_dir: dir} do
      assert status(dir, ["--gate", "--write"]) > 1
      refute File.exists?(Path.join(dir, @baseline))
    end
  end

  test "a mistyped flag is a usage error with exit 2" do
    for args <- [["--wriet"], ["--write", "--alow-rise"], ["--write=maybe"]] do
      error = assert_raise Mix.Error, fn -> CredoBaseline.run(args) end
      assert error.mix == 2
      assert error.message =~ "usage: mix buenzli."
    end
  end
end
