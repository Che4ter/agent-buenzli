defmodule Lending.Access do
  @moduledoc false

  def staff?(_user), do: false
  def guest?(_user), do: false
end
