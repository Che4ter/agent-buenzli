defmodule Buenzli.Binary.Sums do
  @moduledoc """
  Strict parser for the `SHA256SUMS` file of a release.

  The line format is the input format of GNU coreutils `sha256sum(1)` `--check`: 64 lowercase
  hex digits, then two spaces or a space and `*`, then the file name. Here the name must be a
  release asset name: `buenzli-(linux|darwin)-(amd64|arm64)` or
  `buenzli-windows-(amd64|arm64).exe`. The grammar is defined once in
  `core/process/public-release.md` ("Release assets and SHA256SUMS"); every reader is tested
  against `scripts/test/fixtures/sha256sums/cases.json`.

  One trailing `\\r` per line is stripped and the final newline is optional. An empty line, a
  duplicate name, a name outside the grammar or any other line is an error naming its line
  number (INPUT-02); no line is skipped. Completeness (which assets must be present) is the
  caller's rule, not the grammar's: an empty file is valid.
  """

  @line ~r/\A([0-9a-f]{64})( \*|  )(buenzli-(?:(?:linux|darwin)-(?:amd64|arm64)|windows-(?:amd64|arm64)\.exe))\z/

  @doc """
  Parses the text into a map of asset name to digest, or `{:error, {line, reason}}`. A NUL byte
  anywhere refuses the whole file: `{:error, {:file, "contains a NUL byte"}}`.
  """
  @spec parse(binary()) ::
          {:ok, %{String.t() => String.t()}}
          | {:error, {pos_integer() | :file, String.t()}}
  def parse(text) when is_binary(text) do
    cond do
      String.contains?(text, <<0>>) ->
        {:error, {:file, "contains a NUL byte"}}

      String.valid?(text) ->
        text |> split_lines() |> Enum.with_index(1) |> Enum.reduce_while({:ok, %{}}, &line/2)

      true ->
        {:error, {1, "not UTF-8"}}
    end
  end

  defp split_lines(text) do
    lines = String.split(text, "\n")
    if List.last(lines) == "", do: Enum.drop(lines, -1), else: lines
  end

  defp line({raw, n}, {:ok, acc}) do
    case Regex.run(@line, String.replace_suffix(raw, "\r", "")) do
      [_, digest, _marker, name] ->
        if Map.has_key?(acc, name) do
          {:halt, {:error, {n, "repeats #{name}"}}}
        else
          {:cont, {:ok, Map.put(acc, name, digest)}}
        end

      nil ->
        {:halt, {:error, {n, "not '<64 lowercase hex digits>  <release asset name>'"}}}
    end
  end
end
