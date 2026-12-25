defmodule Buenzli.Ratchets.Source do
  @moduledoc false
  # A source file as the ratchets read it.

  # `[{line_no, text}]`, the form `Common.marked?/4` reads.
  @spec numbered(String.t()) :: [{pos_integer(), String.t()}]
  def numbered(source),
    do: source |> String.split("\n") |> Enum.with_index(1) |> Enum.map(fn {t, n} -> {n, t} end)

  # `{:ok, ast, numbered_lines}`, or `:error` for text that is not UTF-8 or does not parse.
  @spec parse(String.t()) :: {:ok, Macro.t(), [{pos_integer(), String.t()}]} | :error
  def parse(source) do
    # `string_to_quoted` raises on text that is not UTF-8.
    with true <- String.valid?(source),
         {:ok, ast} <- Code.string_to_quoted(source, token_metadata: true) do
      {:ok, ast, numbered(source)}
    else
      _ -> :error
    end
  end
end
