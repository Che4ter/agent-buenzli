defmodule PhoenixGuardrails.CredoConfigTest do
  use ExUnit.Case, async: true

  alias PhoenixGuardrails.CredoConfig

  test "the example config lists every guardrail check of the package" do
    configured = for {check, _params} <- CredoConfig.checks("config.credo.exs.example"), do: check

    {:ok, modules} = :application.get_key(:phoenix_guardrails, :modules)

    shipped =
      for mod <- modules,
          match?(["PhoenixGuardrails", "Credo", _], Module.split(mod)),
          Code.ensure_loaded?(mod) and function_exported?(mod, :run, 2),
          do: mod

    assert Enum.sort(configured) == Enum.sort(shipped)
  end

  test "the example config sets every param whose default names the MyApp placeholder" do
    configured = Map.new(CredoConfig.checks("config.credo.exs.example"))

    missing =
      for {check, params} <- configured,
          {param, default} <- check.param_defaults(),
          PhoenixGuardrails.Credo.Common.placeholder?(default),
          not Keyword.has_key?(params, param),
          do: "#{inspect(check)} #{inspect(param)}"

    assert missing == [],
           "config.credo.exs.example must set these (with MyApp values the consumer replaces): " <>
             Enum.join(missing, "; ")
  end

  test "the example's ForbiddenCall rules and UnsafeApi categories carry the placeholder" do
    configured = Map.new(CredoConfig.checks("config.credo.exs.example"))

    for {check, param} <- [
          {PhoenixGuardrails.Credo.ForbiddenCall, :rules},
          {PhoenixGuardrails.Credo.UnsafeApi, :categories}
        ] do
      assert PhoenixGuardrails.Credo.Common.placeholder?(configured[check][param]),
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
