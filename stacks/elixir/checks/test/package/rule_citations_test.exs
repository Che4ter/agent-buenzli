defmodule PhoenixGuardrails.Package.RuleCitationsTest do
  # Keeps the check names cited by the rules honest (stacks/elixir/rules/README.md,
  # "Checks named in the rules"). Every `(check: X ...)`, `(checks: X, Y)` and
  # `(advisory check: X)` in rules/ and modules/
  # must name a module of this package's `PhoenixGuardrails.Credo.*`, a Credo
  # built-in (`Credo \`Readability.X\``) or a ratchet of `PhoenixGuardrails.Ratchets`
  # (`ratchet \`name\``). A check that does not exist yet is cited as
  # `(planned check: X, ...)`, which this test leaves alone.
  use ExUnit.Case, async: true

  @stack Path.expand("../../..", __DIR__)
  @citation ~r/\((?:(\w+) )?checks?: ([^)]*)\)/

  test "every cited check exists, or is marked planned" do
    unknown =
      for {where, item} <- citations(), not known?(item), uniq: true do
        {where, item}
      end

    assert unknown == [],
           "cited checks that do not exist (rename, or cite as `(planned check: X)`): " <>
             inspect(unknown)
  end

  defp citations do
    for file <- Path.wildcard(Path.join(@stack, "{rules,modules}/*.md")),
        {line, no} <- file |> File.read!() |> String.split("\n") |> Enum.with_index(1),
        [_, qualifier, inner] <- Regex.scan(@citation, line),
        qualifier != "planned",
        item <- String.split(inner, [",", ";"]),
        item = String.trim(item),
        name(item) != nil,
        do: {"#{Path.relative_to(file, @stack)}:#{no}", item}
  end

  # The cited name of one item, or nil for prose ("advisory", "a query-count test").
  defp name(item) do
    case Regex.run(~r/^(?:Credo|ratchet) `([\w.]+)`|^([A-Z][A-Za-z0-9]+)\b/, item) do
      [_, builtin_or_ratchet] -> builtin_or_ratchet
      [_, "", check] -> check
      nil -> nil
    end
  end

  defp known?("Credo `" <> _ = item),
    do: Code.ensure_loaded?(Module.concat(Credo.Check, name(item)))

  defp known?("ratchet `" <> _ = item),
    do: name(item) in Enum.map(PhoenixGuardrails.Ratchets.counts(), &Atom.to_string/1)

  defp known?(item) do
    module = Module.concat(PhoenixGuardrails.Credo, name(item))
    Code.ensure_loaded?(module) and function_exported?(module, :run, 2)
  end
end
