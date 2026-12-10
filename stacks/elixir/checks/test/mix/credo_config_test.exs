defmodule Buenzli.CredoConfigTest do
  use ExUnit.Case, async: true

  alias Buenzli.Credo.Common
  alias Buenzli.CredoConfig

  # Checks the example config leaves out on purpose: unmeasured, or below the precision bar in a
  # consuming project. Every other check is hard in the example ("every check is hard"). A check
  # leaves this list by being measured and added to the example; it cannot be on both.
  @advisory_not_in_example [
    # new in 0.5.0, zero hits in both measured projects: no precision evidence yet
    Buenzli.Credo.NoRawErrorInFlash
  ]

  test "the example config lists every guardrail check of the package, except the advisory ones" do
    entries = CredoConfig.checks("config.credo.exs.example")

    # Credo's own checks the example also enables (C6) are not package checks
    configured =
      for {check, _params} <- entries,
          match?(["Buenzli", "Credo", _], Module.split(check)),
          do: check

    # Credo's LeakyEnvironment (unmeasured) and UnsafeToAtom (misreads compile-time atoms)
    # are recommended but advisory: the README names them, the example leaves them out.
    refute Credo.Check.Warning.LeakyEnvironment in Keyword.keys(entries)
    refute Credo.Check.Warning.UnsafeToAtom in Keyword.keys(entries)

    {:ok, modules} = :application.get_key(:buenzli_elixir, :modules)

    shipped =
      for mod <- modules,
          match?(["Buenzli", "Credo", _], Module.split(mod)),
          Code.ensure_loaded?(mod) and function_exported?(mod, :run, 2),
          do: mod

    assert Enum.sort(configured) == Enum.sort(shipped -- @advisory_not_in_example)
    assert @advisory_not_in_example -- shipped == [], "an advisory entry names no check"

    assert Enum.filter(@advisory_not_in_example, &(&1 in configured)) == [],
           "a check is either hard in the example or on the advisory list, not both"
  end

  test "the example config sets every param whose default names the MyApp placeholder" do
    configured = Map.new(CredoConfig.checks("config.credo.exs.example"))

    missing =
      for {check, params} <- configured,
          {param, default} <- check.param_defaults(),
          Common.placeholder?(default),
          not Keyword.has_key?(params, param),
          do: "#{inspect(check)} #{inspect(param)}"

    assert missing == [],
           "config.credo.exs.example must set these (with MyApp values the consumer replaces): " <>
             Enum.join(missing, "; ")
  end

  test "the example's ForbiddenCall rules and UnsafeApi categories carry the placeholder" do
    configured = Map.new(CredoConfig.checks("config.credo.exs.example"))

    for {check, param} <- [
          {Buenzli.Credo.ForbiddenCall, :rules},
          {Buenzli.Credo.UnsafeApi, :categories}
        ] do
      assert Common.placeholder?(configured[check][param]),
             "#{inspect(check)} #{inspect(param)} must be built from the ctx/web variables"
    end
  end

  test "the example names the web path once, in its variable" do
    text = File.read!("config.credo.exs.example")
    assert length(String.split(text, "lib/my_app_web/")) == 2
  end

  test "in_scope? follows included and excluded prefixes and regexes" do
    files = %{included: ["lib/", "test/"], excluded: ["lib/a/", ~r"^test/support/"]}

    assert CredoConfig.in_scope?("lib/b.ex", files)
    refute CredoConfig.in_scope?("lib/a/x.ex", files)
    refute CredoConfig.in_scope?("test/support/x.ex", files)
    refute CredoConfig.in_scope?("priv/x.exs", files)
    assert CredoConfig.in_scope?("anything.ex", nil)
  end
end
