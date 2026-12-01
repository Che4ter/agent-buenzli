defmodule PhoenixGuardrails.Credo.Baseline do
  @moduledoc false
  # Per-file issue baseline for the guardrail checks (a ratchet).
  #
  # The baseline file (default `config/guardrails_baseline.exs`, or the path in
  # GUARDRAILS_BASELINE_FILE, relative to the project root) maps a check's short name to
  # `%{"path/to/file.ex" => allowed_count}`. A check reports nothing for a file
  # while its issue count equals the allowance, every issue when the count rose
  # above it, and one "lower the baseline" issue when it fell below it, so a gain
  # is locked in (`mix guardrails.credo_baseline --write` regenerates the file).
  # GUARDRAILS_BASELINE=off ignores the file (used by the task itself).

  @default_path "config/guardrails_baseline.exs"

  @doc "The baseline file: GUARDRAILS_BASELINE_FILE or `config/guardrails_baseline.exs`."
  def path, do: System.get_env("GUARDRAILS_BASELINE_FILE") || @default_path

  @doc "Filters `issues` of `check` for `source_file` against the baseline."
  def apply(issues, check, %Credo.SourceFile{filename: filename}, stale_issue) do
    allowed = allowed(check, filename)
    count = length(issues)

    cond do
      allowed == 0 -> issues
      count > allowed -> issues
      count == allowed -> []
      true -> [stale_issue.(stale_message(check, allowed, count))]
    end
  end

  defp stale_message(check, allowed, count),
    do:
      "the guardrail baseline allows #{allowed} #{short_name(check)} issue(s) here, now #{count}: " <>
        "run `mix guardrails.credo_baseline --write` to lower it."

  @doc "The allowance for `check` in `filename` (0 when none)."
  def allowed(check, filename) do
    if System.get_env("GUARDRAILS_BASELINE") == "off" do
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
