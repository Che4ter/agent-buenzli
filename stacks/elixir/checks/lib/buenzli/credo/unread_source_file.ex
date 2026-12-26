defmodule Buenzli.Credo.UnreadSourceFile do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      Every Elixir file of the run was read. Credo leaves out a file that it cannot parse, or
      not within `parse_timeout` (default 5000 ms, easily passed on a loaded machine), prints
      its name and exits 0: no check saw the file, and the run looks clean.

      Reports each such `.ex` or `.exs` file once, without a line. Fix the syntax; for a timeout
      set `parse_timeout: 60_000` in the Credo config (beside `checks:`); list a file that is not
      meant to parse in `files: excluded:` of `.credo.exs`, beside the entries it has. A `.heex`
      file is not reported: Credo itself reads no template, the checks that need one read it
      themselves (package README, "Templates"). A run on stdin reports nothing.

      It says something about the run, not about the code, so there is no marker and the
      baseline does not hold it. It takes the files of the run; a `files:` param has no effect.
      """
    ]

  alias Buenzli.Credo.Common.UnreadFiles

  @message "Credo did not read this file (it does not parse, or not within `parse_timeout`), so " <>
             "no check saw it: fix the syntax, set `parse_timeout: 60_000` in the Credo config, " <>
             "or list a file that is not meant to parse in `files: excluded:` of `.credo.exs`."

  # Not `run/2`: Credo calls that per file it has read.
  @impl true
  def run_on_all_source_files(exec, _source_files, params) do
    exec
    |> UnreadFiles.list()
    |> Enum.map(&unread_issue(&1, params))
    |> append_issues_and_timings(exec)

    :ok
  end

  @impl true
  def run(%SourceFile{}, _params), do: []

  # Without a line: Credo's output looks up the source of an issue that has one.
  defp unread_issue(file, params) do
    file
    |> SourceFile.timed_out()
    |> IssueMeta.for(params)
    |> format_issue(message: @message)
  end
end
