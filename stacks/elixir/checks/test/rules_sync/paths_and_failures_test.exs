defmodule Buenzli.RulesSync.PathsAndFailuresTest do
  use ExUnit.Case, async: true

  alias Buenzli.Files
  alias Buenzli.RulesSync

  @moduletag :tmp_dir

  @lock ~s|%{"buenzli_elixir": {:git, "git@example.org:play/book.git", "#{String.duplicate("a", 40)}", []}}\n|

  # The characters a glob reads as a pattern, in the name of the project folder.
  @odd "a[b]c {x,y} q?* b\\z"

  defp write!(root, rel, content) do
    path = Path.join(root, rel)
    File.mkdir_p!(Path.dirname(path))
    File.write!(path, content)
  end

  defp fixture(dir, paths, spec_extra \\ []) do
    root = Path.join(dir, @odd)
    write!(root, "mix.lock", @lock)
    write!(root, "deps/buenzli_elixir/stacks/elixir/modules/oban.md", "# Oban\n\n- line\n")
    spec = [sources: ["stacks/elixir/modules/oban.md"], paths: paths] ++ spec_extra

    %{root: root, config: [files: [{"oban.md", spec}]], edits: [], deps_paths: []}
  end

  defp worker!(root, rel),
    do: write!(root, rel, "defmodule W do\n  use Oban.Worker\nend\n")

  defp write_all!(root, files), do: for({rel, content} <- files, do: write!(root, rel, content))

  defp table_entry(files),
    do: JSON.decode!(files[".claude/rules/glob-table.json"])["oban.md"]

  defp header(version),
    do: "<!-- GENERATED v#{version} by mix buenzli.rules_sync; do not edit. x\n-->\n"

  describe "a project root that looks like a glob" do
    test "Files.list takes the root as it is written", %{tmp_dir: dir} do
      root = Path.join(dir, @odd)
      write!(root, "lib/a.ex", "")
      write!(root, "lib/deep/b.ex", "")
      write!(root, "lib/.#a.ex", "")
      write!(root, ".claude/rules/r.md", "")
      write!(root, ".claude/rules/.hidden.md", "")

      assert Files.list(root, "lib/**/*.ex") == ["lib/a.ex", "lib/deep/b.ex"]
      assert Files.list(root, ".claude/rules/*.md") == [".claude/rules/r.md"]
      assert Files.list(Path.join(dir, "missing"), "*.md") == []
    end

    test "the oban workers are found", %{tmp_dir: dir} do
      opts = fixture(dir, [:oban_workers])
      worker!(opts.root, "lib/app/a_worker.ex")

      assert {:ok, files} = RulesSync.build(opts)
      assert table_entry(files) == ["lib/app/a_worker.ex"]
    end

    test "a stale generated file is pruned and reported", %{tmp_dir: dir} do
      opts = fixture(dir, ["lib/**"])
      assert {:ok, files} = RulesSync.build(opts)
      write_all!(opts.root, files)
      write!(opts.root, ".claude/rules/old.md", header(1))

      assert {:error, [%{kind: :extra, path: ".claude/rules/old.md"}]} = RulesSync.check(opts)
      assert RulesSync.prune(opts, files) == {:ok, [".claude/rules/old.md"]}
    end

    test "an unknown header version is refused", %{tmp_dir: dir} do
      opts = fixture(dir, ["lib/**"])
      write!(opts.root, ".claude/rules/future.md", header(9))

      assert RulesSync.build(opts) ==
               {:error, {:unknown_version, ".claude/rules/future.md", 9}}
    end

    test "no module of the package globs on its own" do
      lib = Path.expand("../../lib", __DIR__)

      offenders =
        for rel <- Files.list(lib, "**/*.ex"),
            rel != "buenzli/files.ex",
            File.read!(Path.join(lib, rel)) =~ ~r/Path\.wildcard\(|:filelib\./,
            do: rel

      assert offenders == []
    end
  end

  describe "paths that expand to nothing" do
    test "are a config error that names the file and the token", %{tmp_dir: dir} do
      opts = fixture(dir, [:oban_workers])

      assert {:error, {:bad_config, message}} = RulesSync.build(opts)
      assert message =~ "oban.md"
      assert message =~ ":oban_workers"
      assert {:error, [%{kind: :build_error}]} = RulesSync.check(opts)
    end

    test "a glob beside the token keeps the file scoped", %{tmp_dir: dir} do
      opts = fixture(dir, [:oban_workers, "config/config.exs"])

      assert {:ok, files} = RulesSync.build(opts)
      assert table_entry(files) == ["config/config.exs"]
    end

    test "configured without paths is still an always-loaded file", %{tmp_dir: dir} do
      opts = fixture(dir, [])

      assert {:ok, files} = RulesSync.build(opts)
      assert String.starts_with?(files[".claude/rules/oban.md"], "<!-- GENERATED")
    end

    test "an umbrella's workers are found below apps/*/lib", %{tmp_dir: dir} do
      opts = fixture(dir, [:oban_workers])
      worker!(opts.root, "apps/shop/lib/shop/a_worker.ex")

      assert {:ok, files} = RulesSync.build(opts)
      assert table_entry(files) == ["apps/shop/lib/shop/a_worker.ex"]
    end

    test "an Oban Pro worker counts, a look-alike does not", %{tmp_dir: dir} do
      opts = fixture(dir, [:oban_workers])
      write!(opts.root, "lib/app/a.ex", "defmodule A do\n  use Oban.Pro.Worker, queue: :a\nend\n")
      write!(opts.root, "lib/app/b.ex", "defmodule B do\n  use Oban.Pro.WorkerPool\nend\n")
      write!(opts.root, "lib/app/c.ex", "defmodule C do\n  use Oban.Other.Worker\nend\n")

      assert {:ok, files} = RulesSync.build(opts)
      assert table_entry(files) == ["lib/app/a.ex"]
    end
  end

  test "check/1 accepts a CRLF checkout of the generated files", %{tmp_dir: dir} do
    opts = fixture(dir, ["lib/**"])
    assert {:ok, files} = RulesSync.build(opts)

    write_all!(
      opts.root,
      Map.new(files, fn {rel, text} -> {rel, String.replace(text, "\n", "\r\n")} end)
    )

    assert RulesSync.check(opts) == :ok
  end

  describe "the house file" do
    test "a missing file under the default name is silent", %{tmp_dir: dir} do
      assert {:ok, _} = RulesSync.build(fixture(dir, []))
    end

    test "a configured name that does not exist fails", %{tmp_dir: dir} do
      opts = fixture(dir, [], house: "livview.md")

      assert RulesSync.build(opts) ==
               {:error, {:house_unreadable, "rules/house/livview.md", :enoent}}

      assert {:error, [%{message: message}]} = RulesSync.check(opts)
      assert message =~ "cannot read the house file rules/house/livview.md"
      assert message =~ "`house` in buenzli.toml"
    end

    test "a default file that cannot be read fails", %{tmp_dir: dir} do
      opts = fixture(dir, [])
      # a folder in the file's place is unreadable for every user, root included
      File.mkdir_p!(Path.join(opts.root, "rules/house/oban.md"))

      assert {:error, {:house_unreadable, "rules/house/oban.md", :eisdir}} = RulesSync.build(opts)
    end
  end
end
