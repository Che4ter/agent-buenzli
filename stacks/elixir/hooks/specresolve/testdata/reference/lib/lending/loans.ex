defmodule Lending.Loans do
  @moduledoc false

  def available(_page), do: []
  def list_for_desk(_page), do: []
  def lend(_book, _reader), do: :ok

  # Removes what only the desk may see.
  def for_guest(_page), do: []
end
