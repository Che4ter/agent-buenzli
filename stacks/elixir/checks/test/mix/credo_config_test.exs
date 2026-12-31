defmodule Buenzli.CredoConfigTest do
  use ExUnit.Case, async: true

  alias Buenzli.Credo.Common
  alias Buenzli.CredoConfig

  # Checks the example config leaves out on purpose: unmeasured, or below the precision bar in a
  # consuming project. Every other check is hard in the example ("every check is hard"). A check
  # leaves this list by being measured and added to the example; it cannot be on both.
  @advisory_not_in_example [
    # new in 0.5.0, zero hits in both measured projects: no precision evidence yet
    Buenzli.Credo.NoRawErrorInFlash,
    # below 80% on public apps (0.8.0): macros, dependencies and settings read from the environment
    Buenzli.Credo.NoContextCallInComponent,
    Buenzli.Credo.NoWorkInRender,
    # below 80% on public apps (0.8.0): dependencies, settings and reads behind a passed flag
    Buenzli.Credo.NoContextReadInUpdate,
    # below 80% in a consuming project: callees that cannot return a changeset
    Buenzli.Credo.SwallowedChangesetError,
    # below 80% (0.8.0): re-reads of process or cache state read no database
    Buenzli.Credo.NoReadInBroadcastHandler,
    # no evidence on public apps (0.8.0): every hit measured was a false one, none is left
    Buenzli.Credo.NoTokenInLog,
    # no evidence on public apps (0.8.0): fewer than 5 classified hits
    Buenzli.Credo.UnboundedIdParse,
    Buenzli.Credo.StreamResetPlacement,
    Buenzli.Credo.StreamRowsInAssigns,
    Buenzli.Credo.NoCatchAllWithElse,
    # new in 0.8.0: fewer than 5 classified hits on public apps
    Buenzli.Credo.GenericLogRefuteInAsync,
    # new in 0.9.0: fewer than 5 classified hits on public apps
    Buenzli.Credo.HashedDomId,
    Buenzli.Credo.AsyncResultWithoutFailed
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

  test "the README's precision table gives each check the status the example config gives it" do
    advisory = MapSet.new(@advisory_not_in_example, &(&1 |> Module.split() |> List.last()))

    rows =
      for "| " <> row <- File.read!("README.md") |> String.split("\n"),
          cells = String.split(row, " | "),
          length(cells) == 10,
          [name, status] = [Enum.at(cells, 0), Enum.at(cells, 8)],
          Code.ensure_loaded?(Module.concat(Buenzli.Credo, name)),
          do: {name, String.starts_with?(status, "advisory")}

    assert length(rows) >= 40
    assert Enum.filter(rows, fn {name, said} -> said != MapSet.member?(advisory, name) end) == []
  end

  test "the README's What it checks table calls a check advisory if and only if it is" do
    advisory = MapSet.new(@advisory_not_in_example, &(&1 |> Module.split() |> List.last()))

    [_, table] =
      String.split(File.read!("README.md"), "| Check | Rule | Params |\n|---|---|---|\n")

    [table, _] = String.split(table, "\n\n", parts: 2)

    rows =
      for "| " <> row <- String.split(table, "\n"),
          [name, rest] = String.split(row, " | ", parts: 2),
          into: %{},
          # The check's status, not an advisory param or cap of a hard check.
          do: {name, rest =~ ~r/\(advisory[:,)]|[Aa]dvisory, not in the example/}

    assert MapSet.subset?(advisory, MapSet.new(Map.keys(rows)))
    assert Enum.filter(rows, fn {name, said} -> said != MapSet.member?(advisory, name) end) == []
  end

  test "rule, module and skill texts give each check the status the example config gives it" do
    {:ok, modules} = :application.get_key(:buenzli_elixir, :modules)
    advisory = MapSet.new(@advisory_not_in_example, &(&1 |> Module.split() |> List.last()))

    names =
      for mod <- modules,
          match?(["Buenzli", "Credo", _], Module.split(mod)),
          do: mod |> Module.split() |> List.last()

    files = Path.wildcard("../{rules,modules,skills}/**/*.md")

    assert length(files) > 20

    wrong =
      for file <- files,
          line <- file |> File.read!() |> String.split("\n"),
          name <- names,
          status_wrong?(line, name, MapSet.member?(advisory, name)),
          do: {file, name}

    assert wrong == []
  end

  # A hard check is never called advisory; a line that names an advisory check says it is.
  defp status_wrong?(line, name, advisory?) do
    marked? = Regex.match?(~r/\b#{name}`?(, advisory| \(advisory\)| is advisory)/, line)

    if advisory?, do: Regex.match?(~r/\b#{name}\b/, line) and not marked?, else: marked?
  end

  test "the package's own run adds UnreadSourceFile to Credo's defaults and nothing else" do
    assert {%{configs: [config]}, _} = Code.eval_file(".credo.exs")

    assert config == %{
             name: "default",
             parse_timeout: 60_000,
             checks: %{extra: [{Buenzli.Credo.UnreadSourceFile, []}]}
           }
  end

  test "the example config sets parse_timeout to 60_000" do
    assert {%{configs: [config]}, _} = Code.eval_file("config.credo.exs.example")
    assert config.parse_timeout == 60_000
  end

  # One value: what a reader is told to set is what the example config sets.
  test "the texts about an unread file name the example's parse_timeout and .credo.exs" do
    for {path, start} <- [
          {"lib/buenzli/credo/unread_source_file.ex", "Reports each such"},
          {"README.md", "| UnreadSourceFile |"},
          {"../skills/adopt/SKILL.md", "- Keep `UnreadSourceFile`"},
          {"../../../CHANGELOG.md", "- **Elixir, new check UnreadSourceFile:**"}
        ] do
      [_, rest] = path |> File.read!() |> String.split(start, parts: 2)
      # The line, or for the explanation the paragraph, that starts there.
      text = rest |> String.split(if(path =~ ".ex", do: "\n\n", else: "\n"), parts: 2) |> hd()

      assert text =~ "`parse_timeout: 60_000`", path
      assert text =~ "`files: excluded:` of `.credo.exs`", path
    end
  end

  test "the adopt skill says to add parse_timeout to a config copied before" do
    assert File.read!("../skills/adopt/SKILL.md") =~
             "add it to a config copied before (beside `checks:` in `config/.credo.exs`"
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

  test "the example's ForbiddenCall rules carry the placeholder" do
    configured = Map.new(CredoConfig.checks("config.credo.exs.example"))

    assert Common.placeholder?(configured[Buenzli.Credo.ForbiddenCall][:rules]),
           "the rules must be built from the ctx/web variables"
  end

  test "the example names the web path once, in its variable" do
    text = File.read!("config.credo.exs.example")
    assert length(String.split(text, "lib/my_app_web/")) == 2
  end

  test "the example scopes LowTrustEventGate to named auth files, not to the web folder" do
    configured = Map.new(CredoConfig.checks("config.credo.exs.example"))
    files = configured[Buenzli.Credo.LowTrustEventGate][:files]

    assert [_ | _] = files.included
    assert Enum.all?(files.included, &(is_binary(&1) and String.ends_with?(&1, "_auth.ex")))
    refute CredoConfig.in_scope?("lib/my_app_web/live/page_live.ex", files)
  end

  # Seeds and migrations are read by the two call tables, nothing else.
  test "the example's ForbiddenCall and UnsafeApi read priv/repo, of the rows only ECTO-11" do
    configured = Map.new(CredoConfig.checks("config.credo.exs.example"))

    scoped =
      for {check, params} <- configured,
          Enum.any?(params[:files][:included] || [], &(&1 =~ "priv")),
          do: {check, params[:files][:included]}

    assert Enum.sort(scoped) == [
             {Buenzli.Credo.ForbiddenCall, ["lib/", "test/", "priv/repo/"]},
             {Buenzli.Credo.UnsafeApi, ["lib/", "test/support/", "priv/repo/"]}
           ]

    rows =
      for row <- configured[Buenzli.Credo.ForbiddenCall][:rules],
          Enum.any?(row.paths, &(&1 =~ "priv")),
          do: {row.id, row.paths}

    assert rows == [{"ECTO-11", ["lib/", "test/", "priv/repo/"]}]

    # A `files:` of the config itself would replace the project's list.
    {%{configs: [config]}, _} = Code.eval_file("config.credo.exs.example")
    refute Map.has_key?(config, :files)
  end

  test "in_scope? follows included and excluded prefixes and regexes" do
    files = %{included: ["lib/", "test/"], excluded: ["lib/a/", ~r"^test/support/"]}

    assert CredoConfig.in_scope?("lib/b.ex", files)
    refute CredoConfig.in_scope?("lib/a/x.ex", files)
    refute CredoConfig.in_scope?("test/support/x.ex", files)
    refute CredoConfig.in_scope?("priv/x.exs", files)
    assert CredoConfig.in_scope?("anything.ex", nil)
  end

  @tag :tmp_dir
  test "checks/1 reads what Credo accepts and leaves out a check that is switched off", %{
    tmp_dir: dir
  } do
    file = Path.join(dir, ".credo.exs")

    for {checks, want} <- [
          {"%{extra: [{A, [x: 1]}, {B, false}, {C, []}]}", [{A, [x: 1]}, {C, []}]},
          {"%{extra: [{A}]}", [{A, []}]},
          {"[{A, []}, {B, false}]", [{A, []}]},
          {"%{enabled: [{A, []}]}", []}
        ] do
      File.write!(file, "%{configs: [%{name: \"default\", checks: #{checks}}]}")
      assert CredoConfig.checks(file) == want
    end
  end
end
