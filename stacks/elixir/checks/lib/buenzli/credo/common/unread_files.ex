defmodule Buenzli.Credo.Common.UnreadFiles do
  @moduledoc false
  # Credo keeps a file it could not parse (a syntax error, or longer than `parse_timeout`) out
  # of the execution and only prints its name (`Credo.CLI.Task.LoadAndValidateSourceFiles`,
  # Credo 1.7.19). So the files of the run are found again, by the same search, and compared.

  alias Credo.Execution
  alias Credo.Sources

  @doc """
  The `.ex` and `.exs` files that the run `exec` was asked to read and did not, sorted, as
  paths relative to the working directory. `[]` for a run on stdin. A `.heex` file that
  `included:` names is left out: Credo parses every file as Elixir, so it never reads one.
  """
  @spec list(Execution.t()) :: [String.t()]
  def list(%Execution{read_from_stdin: true}), do: []

  # `Credo.Test.Case.run_check/3` (a project's test over its config, see `Buenzli.CredoConfig`)
  # hands the check an execution of no run.
  def list(%Execution{cli_options: nil}), do: []

  def list(%Execution{files: files} = exec) do
    read = MapSet.new(Execution.get_source_files(exec), & &1.filename)

    exec
    |> Execution.working_dir()
    |> Sources.find_in_dir(files.included, files.excluded)
    |> Enum.filter(&String.ends_with?(&1, [".ex", ".exs"]))
    |> Enum.map(&Path.relative_to_cwd/1)
    |> Enum.reject(&MapSet.member?(read, &1))
  end
end
