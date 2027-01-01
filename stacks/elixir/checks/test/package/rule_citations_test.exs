defmodule Buenzli.Package.RuleCitationsTest do
  # Keeps the check names cited by the rules honest (stacks/elixir/rules/README.md,
  # "Checks named in the rules"). Every `(check: X ...)`, `(checks: X, Y)` and
  # `(advisory check: X)` in rules/ and modules/
  # must name a module of this package's `Buenzli.Credo.*`, a Credo
  # built-in (`Credo \`Readability.X\``) or a ratchet of `Buenzli.Ratchets`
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

  # README, "Credo on changed files only": which checks a run on a few files can answer
  # differently for. The same grep finds the checks that use the run's index or the shared
  # read and write helpers; each is named there, whether it reads beyond its file or not.
  @section "Credo on changed files only"

  test "the changed-files section names every check that uses the run-wide helpers" do
    using =
      for file <- Path.wildcard(Path.join(@stack, "checks/lib/buenzli/credo/*.ex")),
          File.read!(file) =~ ~r/ProjectIndex|Reads\.|Writes\./,
          do: file |> Path.basename(".ex") |> Macro.camelize()

    named = for [_, name] <- Regex.scan(~r/`([A-Z]\w+)`/, section()), do: name

    assert using != []
    assert using -- named == []
    assert Enum.reject(named, &known?/1) == []
  end

  test "a check the section says answers differently points to it" do
    [table] = Regex.run(~r/^\|.*(?:\n\|.*)*/m, section())
    checks = for [_, name] <- Regex.scan(~r/`([A-Z]\w+)`/, table), do: name

    silent =
      for name <- checks,
          module = Module.concat(Buenzli.Credo, name),
          not (module.explanations()[:check] =~ @section),
          do: name

    assert checks != []
    assert silent == []
  end

  defp section do
    readme = File.read!(Path.join(@stack, "checks/README.md"))
    [_, rest] = String.split(readme, "\n## #{@section}\n", parts: 2)
    rest |> String.split("\n## ", parts: 2) |> hd()
  end

  # Mix tasks of Elixir, Hex and the dependencies the rules may cite; the package's own come
  # from its modules. `mix help` and the task's docs are the source of a new entry.
  @mix_tasks ~w(compile credo deps.audit format gettext.extract hex.audit hex.package
                phx.gen.auth phx.gen.live phx.new test tailwind.install esbuild.install)

  test "every cited mix task exists" do
    cited =
      for file <- Path.wildcard(Path.join(@stack, "{rules,modules}/*.md")),
          [_, task] <- Regex.scan(~r/(?:`|checks?: )mix ([a-z][a-z0-9_.]*)/, File.read!(file)),
          uniq: true,
          do: {Path.relative_to(file, @stack), task}

    unknown = Enum.reject(cited, fn {_, task} -> task in @mix_tasks or package_task?(task) end)

    assert length(cited) >= length(@mix_tasks)
    assert unknown == [], "cited mix tasks that do not exist: " <> inspect(unknown)
  end

  defp package_task?("buenzli." <> _ = task), do: Mix.Task.get(task) != nil
  defp package_task?(_), do: false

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
    do: name(item) in Enum.map(Buenzli.Ratchets.counts(), &Atom.to_string/1)

  defp known?(item) do
    module = Module.concat(Buenzli.Credo, name(item))
    Code.ensure_loaded?(module) and function_exported?(module, :run, 2)
  end
end
