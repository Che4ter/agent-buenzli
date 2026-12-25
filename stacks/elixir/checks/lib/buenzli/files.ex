defmodule Buenzli.Files do
  @moduledoc """
  Lists the files below a folder whose path is data, not a pattern.

  Internal to the package; not a public API.
  """

  @doc false
  # The matches of `relative_glob` below `root`, relative to `root`, sorted. `[`, `{`, `*`, `?`
  # and `\` in `root` are read as written. As in `Path.wildcard/1`, a name with a leading dot is
  # listed only when the glob writes that name.
  @spec list(Path.t(), Path.t()) :: [Path.t()]
  def list(root, relative_glob) do
    named = relative_glob |> Path.split() |> Enum.filter(&hidden?/1)

    # :filelib takes its second argument as a folder, never as a part of the pattern.
    relative_glob
    |> String.to_charlist()
    |> :filelib.wildcard(String.to_charlist(root))
    |> Enum.map(&List.to_string/1)
    |> Enum.reject(fn rel ->
      rel |> Path.split() |> Enum.any?(&(hidden?(&1) and &1 not in named))
    end)
    |> Enum.sort()
  end

  @doc false
  # The value of a committed count file. One that does not evaluate (merge conflict markers, for
  # example) raises ArgumentError, which says how to get a readable file again.
  @spec eval_counts!(Path.t()) :: term()
  def eval_counts!(path) do
    path |> Code.eval_file() |> elem(0)
  rescue
    # rescue-ok: boundary: whatever evaluating the project's file raises becomes one message
    cause ->
      reraise ArgumentError,
              [
                message:
                  "#{path} does not evaluate, so nothing was written. Resolve the file (a " <>
                    "merge conflict, for example), or delete it for a first write, or write " <>
                    "with `--write --allow-rise`; the last two check no rise. " <>
                    Exception.message(cause)
              ],
              __STACKTRACE__
  end

  defp hidden?(segment), do: String.starts_with?(segment, ".")
end
