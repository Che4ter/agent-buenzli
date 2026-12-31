defmodule Mix.Tasks.Buenzli.Ratchets do
  @shortdoc "Prints or writes the source ratchet counts"
  @moduledoc """
      mix buenzli.ratchets           # print measured and committed counts
      mix buenzli.ratchets --write   # write the ratchet file from the code
      mix buenzli.ratchets --write --allow-rise   # the same, also when a count rose

  See `Buenzli.Ratchets` (paths and the ratchet file come from its options:
  `config :buenzli_elixir, :ratchets, ...`, defaults derived from the app name).
  Write after a change that lowered a count (the ratchet test asks for it) or once
  after a merge that reset the baseline. Any argument besides `--write` is a usage error
  (exit 2), and a missing `lib` or `web` folder raises (`Buenzli.Ratchets.measure/1`).

  `--write` refuses a count above the committed one: it names count, file, old and new number,
  exits 1 and leaves the file as it was. `--allow-rise`, which goes with `--write` alone,
  writes it (`Buenzli.Ratchets.write/1`).

  A ratchet file that does not evaluate (merge conflict markers, for example) stops the task with
  an error that names it, and `--write` leaves it. Resolve the file (either side will do, then
  `--write`); or delete it for a first write, or `--write --allow-rise`, both of which check no rise.
  """
  use Mix.Task

  alias Buenzli.Ratchets

  @usage "usage: mix buenzli.ratchets [--write [--allow-rise]]"

  @impl Mix.Task
  def run(args) do
    with {opts, [], []} <-
           OptionParser.parse(args, strict: [write: :boolean, allow_rise: :boolean]),
         true <- !opts[:allow_rise] or !!opts[:write] do
      report(opts)
    else
      _ -> Mix.raise(@usage, exit_status: 2)
    end
  end

  defp report(opts) do
    counts = if opts[:write], do: write(opts[:allow_rise]), else: Ratchets.measure()

    committed = Ratchets.committed()

    for {key, n} <- Enum.sort(counts) do
      Mix.shell().info("#{key}: #{n} (committed #{Map.get(committed, key, "-")})")
    end
  end

  defp write(allow_rise) do
    committed = if allow_rise, do: committed_or_nil()

    case Ratchets.write(allow_rise: allow_rise) do
      {:ok, counts} ->
        for line <- Ratchets.rises(counts, committed || %{}),
            do: Mix.shell().info("rose: " <> line)

        Mix.shell().info("wrote #{Ratchets.ratchet_file()}")
        counts

      {:error, rises} ->
        Enum.each(rises, &Mix.shell().error("rose: " <> &1))

        Mix.raise(
          "buenzli.ratchets: a count in #{Ratchets.ratchet_file()} rose, nothing was written. " <>
            "Fix the new sites; for a new or changed check write with `--write --allow-rise` " <>
            "and give the reason in the commit."
        )
    end
  end

  defp committed_or_nil do
    Ratchets.committed()
  rescue
    ArgumentError ->
      Mix.shell().info("the old file could not be read, so no rise is named")
      nil
  end
end
