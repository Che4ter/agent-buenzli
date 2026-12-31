defmodule Mix.Tasks.Buenzli.CredoBaseline do
  @shortdoc "Prints, checks, writes or gates on the guardrail Credo baseline"
  @moduledoc """
  The guardrail checks (`Buenzli.Credo.*`) are hard, and the sites that
  existed when a check was added are held by a per-file ratchet, the baseline file
  (`config/buenzli_baseline.exs`, or `BUENZLI_BASELINE_FILE`; see
  `Buenzli.Credo.Baseline`).

      mix buenzli.credo_baseline           # print the current counts per check
      mix buenzli.credo_baseline --check   # exit 1 when an entry can be lowered or removed
      mix buenzli.credo_baseline --write   # regenerate the file from the current code
      mix buenzli.credo_baseline --write --allow-rise   # the same, also when a count rose
      mix buenzli.credo_baseline --gate    # `mix credo --strict` and `--check` in one run

  Run `--write` once after a merge that fixed or added sites on purpose (for
  example after a clean-up pass), review the diff, and commit it. It runs Credo with
  `BUENZLI_BASELINE=off`, so the counts are the raw issue counts. When Credo fails, or leaves
  out a file it could not parse (a syntax error, or longer than `parse_timeout`), the task stops
  with exit 2, names the files and writes nothing: their counts would be missing. It stops the
  same way when no enabled check is a `Buenzli.*` check, since there is nothing to count.
  Any argument besides the flags is a usage error (exit 2).

  A count rises only through the flag `--allow-rise`, for a new or changed check, with the
  reason in the commit, never to get a change merged. Without it `--write` refuses a count
  above the committed one (a check or a file that the baseline does not hold counts as 0):
  it names check, file, old and new count, exits 1 and leaves the file as it was. Free are a
  first write (no file yet), a fall, and a rename: what a check's counts rose by, up to what
  its entries of files that no longer exist allowed. `--allow-rise` goes with `--write` alone.

  A baseline that does not evaluate (merge conflict markers, for example) stops `--write` and
  `--check` with an error that names it, and nothing is written. Resolve the file (either side
  will do, then `--write`); or delete it for a first write, or `--write --allow-rise`, both of
  which check no rise.

  All four count only the sites that the baseline holds: the ones a check hands to it, as Credo
  filters them (priority and its comments). The issues reported past the baseline (UnsafeApi's
  non-literal SQL, ForbiddenCall rows with `baseline: false`, SizeGuard's stale allowlist entries,
  config notices) are in no count;
  `mix credo --strict` reports them until they are fixed.

  A site that a `credo:disable` comment drops is in no count, neither here nor in a `mix credo`
  run. Prefer the check's own marker where it has one: it carries the reason.

  `--gate` is one full `mix credo --strict` run, with its output, in place of that command and
  `--check`. An unread file, a failed run or a config without a `Buenzli.*` check is exit 2,
  whatever Credo's status is; else it exits
  with Credo's status when that is not 0; else with 1 when a committed count rose or can be
  lowered, also one whose check is off or whose file is gone. It writes nothing, also beside
  `--write`.
  """
  use Mix.Task

  alias Buenzli.Credo.Baseline
  alias Buenzli.Credo.Common.UnreadFiles
  alias Credo.CLI.Filter
  alias Credo.CLI.Output.Shell
  alias Credo.Execution

  @usage "usage: mix buenzli.credo_baseline [--check | --write [--allow-rise] | --gate]"

  # As `mix credo` has it: Credo and the compiled checks are on the code path.
  @requirements ["loadpaths"]

  @impl Mix.Task
  def run(args) do
    switches = [write: :boolean, check: :boolean, gate: :boolean, allow_rise: :boolean]

    with {opts, [], []} <- OptionParser.parse(args, strict: switches),
         true <- !opts[:allow_rise] or (!!opts[:write] and !opts[:check] and !opts[:gate]) do
      if opts[:gate], do: gate(), else: report(opts, measure())
    else
      _ -> Mix.raise(@usage, exit_status: 2)
    end
  end

  defp report(opts, counts) do
    cond do
      opts[:write] -> write(counts, opts[:allow_rise])
      opts[:check] -> check(counts)
      true -> print(counts)
    end
  end

  @doc """
  The argv `measure/0` runs Credo with, after the task name: only the package checks
  (`Buenzli.Credo.*`, selected by the `Buenzli` name filter); issues are no failure.
  """
  @spec credo_args() :: [String.t()]
  def credo_args,
    do: ["credo", "--strict", "--format", "json", "--checks", "Buenzli", "--mute-exit-status"]

  @doc """
  The environment of the Credo run: the baseline off, so counts are raw. `measure/0` sets it in
  this process's environment and restores the old values after the run, also when it fails.
  """
  @spec credo_env() :: [{String.t(), String.t()}]
  def credo_env, do: [{"BUENZLI_BASELINE", "off"}]

  defp measure do
    run = fn -> without_stdout(fn -> Baseline.recording(&run_raw/0) end) end

    case with_env(credo_env(), run) do
      {{:ok, [], _reported, exec}, recorded} -> count(recorded, buenzli_run!(exec))
      {{:ok, unread, _reported, _exec}, _recorded} -> stop(unread_message(unread))
      {:failed, _recorded} -> stop(failed_message())
    end
  end

  defp run_raw do
    ["credo" | argv] = credo_args()
    run_credo(argv)
  end

  # One `mix credo --strict` with its own output; the baseline is judged from what it recorded.
  defp gate do
    _ = Credo.Application.start(nil, nil)

    case Baseline.recording(fn -> run_credo(["--strict"]) end) do
      {{:ok, [], _reported, exec}, recorded} ->
        case exec |> buenzli_run!() |> Execution.get_exit_status() do
          0 -> check(count(recorded, exec))
          status -> exit({:shutdown, status})
        end

      {{:ok, unread, _reported, _exec}, _recorded} ->
        stop(unread_message(unread))

      {:failed, _recorded} ->
        stop(failed_message())
    end
  end

  # A config without one of the package's checks counts nothing, which would read as clean.
  defp buenzli_run!(exec) do
    {checks, _only_matching, _ignored} = Execution.checks(exec)

    if Enum.any?(checks, &buenzli_check?/1),
      do: exec,
      else:
        stop("no enabled check is a Buenzli check (`Buenzli.*`), so there is nothing to count.")
  end

  # A run removes the checks that are switched off; `{check}` is Credo's deprecated form.
  defp buenzli_check?(tuple), do: tuple |> elem(0) |> inspect() |> String.starts_with?("Buenzli.")

  defp failed_message, do: "`mix credo` failed; run `mix credo --strict` to see why."

  # What the baseline holds: the issues the checks handed to `Baseline.apply/4`, as Credo
  # filters them (priority and its comments). What a run reports past it is in no count, since
  # no allowance covers it.
  defp count(recorded, exec) do
    recorded
    |> Filter.important(exec)
    |> Filter.valid_issues(exec)
    |> Enum.group_by(&Baseline.short_name(&1.check))
    |> Map.new(fn {check, issues} -> {check, Enum.frequencies_by(issues, & &1.filename)} end)
  end

  defp unread_message(files) do
    "Credo did not read #{length(files)} file(s) (a syntax error, or longer than " <>
      "`parse_timeout:` in the Credo config), so the counts would miss their issues: " <>
      Enum.join(files, ", ") <> "."
  end

  @spec stop(String.t()) :: no_return()
  defp stop(message),
    do: Mix.raise("buenzli.credo_baseline: #{message} Nothing was written.", exit_status: 2)

  # Neither this nor `without_stdout/1` needs a `try`: `run_credo/1` returns also when Credo raises.
  defp with_env(env, run) do
    previous = Map.new(env, fn {name, _value} -> {name, System.get_env(name)} end)
    System.put_env(env)
    result = run.()
    # A nil value deletes the variable.
    System.put_env(previous)
    result
  end

  # Drops the JSON report and keeps Credo's warnings, which its Shell server prints to stderr.
  defp without_stdout(run) do
    # Already started in a second run of the same VM.
    _ = Credo.Application.start(nil, nil)
    shell = Process.whereis(Shell)
    {:group_leader, leader} = Process.info(shell, :group_leader)
    {:ok, sink} = StringIO.open("")
    Process.group_leader(shell, sink)
    result = run.()
    Process.group_leader(shell, leader)
    {:ok, _output} = StringIO.close(sink)
    result
  end

  # `{:ok, unread files, issues, execution}` or `:failed`. In a process of its own: Credo reads
  # the files in linked tasks, so a file it cannot open would end the caller too. The execution's
  # issues and files live in servers linked to that process, so it reads them before it ends.
  defp run_credo(argv) do
    {pid, ref} = spawn_monitor(fn -> exit({:shutdown, argv |> Credo.run() |> result()}) end)

    receive do
      {:DOWN, ^ref, :process, ^pid, {:shutdown, result}} -> result
      {:DOWN, ^ref, :process, ^pid, _reason} -> :failed
    end
  end

  defp result(%Execution{halted: true}), do: :failed
  defp result(exec), do: {:ok, UnreadFiles.list(exec), Execution.get_issues(exec), exec}

  defp write(counts, allow_rise) do
    path = Baseline.path()
    # With the flag a file that does not evaluate is replaced too.
    if !allow_rise and File.exists?(path), do: refuse_rises(current(), counts, path)
    if allow_rise && File.exists?(path), do: tell_rises(counts)

    header = """
    # Guardrail Credo baseline: allowed issue count per check and file (a ratchet).
    # Generated by `mix buenzli.credo_baseline --write`; never edit a count upwards by hand.
    # A check reports nothing for a file at its count, every issue above it, and asks
    # to lower the count when it fell. Total: #{total(counts)} issues.
    """

    body =
      counts
      |> inspect(pretty: true, limit: :infinity, printable_limit: :infinity)
      |> Code.format_string!()

    File.mkdir_p!(Path.dirname(path))
    File.write!(path, header <> IO.iodata_to_binary(body) <> "\n")
    Mix.shell().info("wrote #{path} (#{total(counts)} issues)")
    print(counts)
  end

  defp tell_rises(counts) do
    committed = current()

    Enum.each(rises(committed, counts), &Mix.shell().info("rose: " <> &1))
  rescue
    ArgumentError -> Mix.shell().info("the old file could not be read, so no rise is named")
  end

  # The counts of a check that rose by more than its entries of files that are gone allowed, which
  # is the room a rename has.
  defp rises(committed, counts) do
    for {check, files} <- Enum.sort(counts),
        before <- [Map.get(committed, check, %{})],
        risen <- [risen(before, files)],
        Enum.sum(for {_file, had, now} <- risen, do: now - had) > freed(before),
        {file, had, now} <- risen,
        do: "#{check} #{file}: baseline #{had}, now #{now}"
  end

  defp refuse_rises(committed, counts, path) do
    rises = rises(committed, counts)

    if rises != [] do
      Enum.each(rises, &Mix.shell().error("rose: " <> &1))

      Mix.raise(
        "buenzli.credo_baseline: a count in #{path} rose, nothing was written. Fix the sites; " <>
          "for a new or changed check write with `--write --allow-rise` and give the reason " <>
          "in the commit."
      )
    end
  end

  defp risen(before, files) do
    for {file, now} <- Enum.sort(files), had <- [Map.get(before, file, 0)], now > had do
      {file, had, now}
    end
  end

  defp freed(before),
    do: Enum.sum(for {file, had} <- before, not File.exists?(file), do: had)

  defp check(counts) do
    stale =
      for {check, files} <- current(),
          {file, allowed} <- files,
          (actual = get_in(counts, [check, file]) || 0) < allowed do
        "#{check} #{file}: baseline #{allowed}, now #{actual}"
      end

    risen =
      for {check, files} <- counts,
          {file, actual} <- files,
          actual > (get_in(current(), [check, file]) || 0) do
        "#{check} #{file}: baseline #{get_in(current(), [check, file]) || 0}, now #{actual}"
      end

    Enum.each(stale, &Mix.shell().info("can be lowered: " <> &1))
    Enum.each(risen, &Mix.shell().error("rose: " <> &1))

    if stale != [] or risen != [],
      do:
        Mix.raise(
          "guardrail baseline is stale: fix the risen sites, then run `mix buenzli.credo_baseline --write`"
        ),
      else: Mix.shell().info("guardrail baseline is current (#{total(counts)} issues)")
  end

  defp current do
    path = Baseline.path()

    if File.exists?(path),
      do: Buenzli.Files.eval_counts!(path),
      else: %{}
  end

  defp print(counts) do
    for {check, files} <- Enum.sort(counts) do
      Mix.shell().info(
        "#{check}: #{files |> Map.values() |> Enum.sum()} in #{map_size(files)} files"
      )
    end
  end

  defp total(counts),
    do: counts |> Enum.flat_map(fn {_c, files} -> Map.values(files) end) |> Enum.sum()
end
