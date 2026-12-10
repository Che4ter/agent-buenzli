defmodule Mix.Tasks.Buenzli.Ratchets do
  @shortdoc "Prints or writes the source ratchet counts"
  @moduledoc """
      mix buenzli.ratchets           # print measured and committed counts
      mix buenzli.ratchets --write   # write the ratchet file from the code

  See `Buenzli.Ratchets` (paths and the ratchet file come from its options:
  `config :buenzli_elixir, :ratchets, ...`, defaults derived from the app name).
  Write after a change that lowered a count (the ratchet test asks for it) or once
  after a merge that reset the baseline.
  """
  use Mix.Task

  alias Buenzli.Ratchets

  @impl Mix.Task
  def run(args) do
    {opts, _rest} = OptionParser.parse!(args, strict: [write: :boolean])
    counts = Ratchets.measure()

    if opts[:write] do
      file = Ratchets.ratchet_file()
      File.mkdir_p!(Path.dirname(file))
      File.write!(file, Ratchets.render(counts))
      Mix.shell().info("wrote #{file}")
    end

    committed = Ratchets.committed()

    for {key, n} <- Enum.sort(counts) do
      Mix.shell().info("#{key}: #{n} (committed #{Map.get(committed, key, "-")})")
    end
  end
end
