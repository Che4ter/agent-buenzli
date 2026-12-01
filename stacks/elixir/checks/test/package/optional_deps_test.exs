defmodule PhoenixGuardrails.Package.OptionalDepsTest do
  # `:telemetry` and `phoenix_live_view` are optional dependencies. A consumer without them
  # must compile the package without an "undefined" warning, so each module that calls
  # `:telemetry` declares `@compile {:no_warn_undefined, :telemetry}`; this pins the declaration.
  use ExUnit.Case, async: true

  for file <- ["query_budget.ex", "live_assert.ex"] do
    test "#{file} declares :telemetry as an optional call" do
      source = File.read!(Path.join("lib/phoenix_guardrails/test_support", unquote(file)))
      assert source =~ "@compile {:no_warn_undefined, :telemetry}"
    end
  end
end
