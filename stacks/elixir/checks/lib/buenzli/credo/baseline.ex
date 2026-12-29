defmodule Buenzli.Credo.Baseline do
  @moduledoc false
  # Per-file issue baseline for the guardrail checks (a ratchet).
  #
  # The baseline file (default `config/buenzli_baseline.exs`, or the path in
  # BUENZLI_BASELINE_FILE, relative to the project root) maps a check's short name to
  # `%{"path/to/file.ex" => allowed_count}`. A check reports nothing for a file
  # while its issue count equals the allowance, every issue when the count rose
  # above it, and one "lower the baseline" issue when it fell below it, so a gain
  # is locked in (`mix buenzli.credo_baseline --write` regenerates the file).
  # BUENZLI_BASELINE=off ignores the file (used by the task itself).

  alias Buenzli.Credo.Common.ConfigComments

  @default_path "config/buenzli_baseline.exs"
  @recorder __MODULE__
  @named_files :buenzli_named_files

  @doc "The baseline file: BUENZLI_BASELINE_FILE or `config/buenzli_baseline.exs`."
  def path, do: System.get_env("BUENZLI_BASELINE_FILE") || @default_path

  @doc """
  Runs `run` and returns `{its result, the issues every check handed to `apply/4` meanwhile}`.
  For `mix buenzli.credo_baseline`, whose counts are these issues; no other run records.
  """
  def recording(run) do
    # ets-ok: checks run in parallel processes; the table lives for one task run
    :ets.new(@recorder, [:named_table, :public, :duplicate_bag])
    result = run.()
    issues = for {_file, issue} <- :ets.tab2list(@recorder), do: issue
    :ets.delete(@recorder)
    {result, issues}
  end

  defp record(issues) do
    if :ets.whereis(@recorder) != :undefined,
      do: :ets.insert(@recorder, Enum.map(issues, &{&1.filename, &1}))
  end

  @doc """
  Filters `issues` of `check` for `source_file` against the baseline. A site that a Credo comment
  (`credo:disable-for-…`) drops is in no count, here as in the file that `--write` writes.
  """
  def apply(
        issues,
        check,
        %Credo.SourceFile{filename: filename} = source_file,
        stale_issue,
        params \\ []
      ) do
    issues = ConfigComments.keep(issues, source_file)
    record(issues)
    allowed = allowed(check, filename)
    count = length(issues)

    cond do
      allowed == 0 -> issues
      count > allowed -> issues
      count == allowed -> []
      params[@named_files] -> []
      true -> [stale_issue.(stale_message(check, allowed, count))]
    end
  end

  @doc """
  `params` with the mark that the run of `exec` names its files, for a check that reads other
  files too. Such a run can miss what lies in the files it leaves out, so a count below the
  allowance is no reason to lower it: `apply/5` says nothing then.
  """
  def named_files(params, %{cli_options: %{switches: %{files_included: [_ | _]}}}),
    do: [{@named_files, true} | params]

  def named_files(params, _exec), do: params

  defp stale_message(check, allowed, count),
    do:
      "the guardrail baseline allows #{allowed} #{short_name(check)} issue(s) here, now #{count}: " <>
        "run `mix buenzli.credo_baseline --write` to lower it."

  @doc "The allowance for `check` in `filename` (0 when none)."
  def allowed(check, filename) do
    if System.get_env("BUENZLI_BASELINE") == "off" do
      0
    else
      load() |> Map.get(short_name(check), %{}) |> Map.get(relative(filename), 0)
    end
  end

  def short_name(check), do: check |> Module.split() |> List.last()

  def relative(filename), do: filename |> Path.expand() |> Path.relative_to_cwd()

  @doc """
  The baseline file's freshness stamp (nil when there is none): `{mtime, size, inode}`. The
  mtime has one-second resolution, so a rewrite within the same second is seen by its size
  (or inode, when an editor replaces the file).
  """
  def stamp, do: file_stamp(path())

  @doc "The `{mtime, size, inode}` stamp of `file`, nil when it cannot be read."
  def file_stamp(file) do
    case File.stat(file, time: :posix) do
      {:ok, %File.Stat{mtime: mtime, size: size, inode: inode}} -> {mtime, size, inode}
      {:error, _reason} -> nil
    end
  end

  # Cached per project and path as `{stamp, data}`; a changed file (a `--write` in a long-lived
  # VM, an editor session) is read again, as the SizeGuard allowlist is.
  defp load do
    key = {__MODULE__, File.cwd!(), path()}
    stamp = stamp()

    case :persistent_term.get(key, nil) do
      {^stamp, data} ->
        data

      _stale ->
        data = read()
        :persistent_term.put(key, {stamp, data})
        data
    end
  end

  defp read do
    if File.exists?(path()) do
      {data, _binding} = Code.eval_file(path())
      data
    else
      %{}
    end
  end
end
