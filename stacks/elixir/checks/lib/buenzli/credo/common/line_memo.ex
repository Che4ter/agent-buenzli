defmodule Buenzli.Credo.Common.LineMemo do
  @moduledoc false

  # What the marker reader derives from a whole file (blanked source, anchors), computed once
  # per file and check run although a check asks once per site.

  @doc """
  `fun.(lines)`, kept under `key` in the calling process until it is asked with other `lines`.
  Credo runs checks concurrently, so each process computes its own. The lines themselves are
  compared, so two files never share a value; for the list a check run holds that is one
  pointer comparison.
  """
  @spec fetch(lines, atom(), (lines -> value)) :: value
        when lines: [{pos_integer(), String.t()}], value: term()
  def fetch(lines, key, fun) do
    case Process.get({__MODULE__, key}) do
      {^lines, value} ->
        value

      _other ->
        value = fun.(lines)
        Process.put({__MODULE__, key}, {lines, value})
        value
    end
  end
end
