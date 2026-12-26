defmodule Buenzli.Package.OptionalDepsTest do
  # `:telemetry` and `phoenix_live_view` are optional dependencies. A consumer without them
  # must compile the package without an "undefined" warning, so each module that calls
  # `:telemetry` names it in `@compile {:no_warn_undefined, ...}`; this pins the declaration.
  use ExUnit.Case, async: true

  for file <- ["query_budget.ex", "live_assert.ex"] do
    test "#{file} declares :telemetry as an optional call" do
      source = File.read!(Path.join("lib/buenzli/test_support", unquote(file)))
      assert source =~ ~r/@compile \{:no_warn_undefined, \[?:telemetry\b/
    end
  end
end
