defmodule Buenzli.RulesSyncHardeningTest do
  use ExUnit.Case, async: true

  alias Buenzli.RulesSync

  @moduletag :tmp_dir

  @sha "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

  defp write!(root, rel, content) do
    path = Path.join(root, rel)
    File.mkdir_p!(Path.dirname(path))
    File.write!(path, content)
  end

  defp lock(root) do
    write!(
      root,
      "mix.lock",
      ~s(%{\n  "buenzli_elixir": {:git, "file:///x", "#{@sha}", [ref: "bbbbbbb", subdir: "stacks/elixir/checks"]},\n}\n)
    )
  end

  defp playbook!(root, dir, body \\ "# Testing\n\n- **T-01** x\n") do
    write!(root, "#{dir}/stacks/elixir/rules/testing.md", body)
  end

  defp opts(root, config \\ [], extra \\ %{}) do
    config = Keyword.merge([files: [{"testing.md", sources: ["rules/testing.md"]}]], config)
    Map.merge(%{root: root, config: config, edits: [], deps_paths: []}, extra)
  end

  describe "default playbook for the subdir dependency (row 02)" do
    test "the checkout root is derived from the dep path ending in stacks/elixir/checks",
         %{tmp_dir: root} do
      lock(root)
      playbook!(root, "deps/buenzli_elixir")
      File.mkdir_p!(Path.join(root, "deps/buenzli_elixir/stacks/elixir/checks"))

      deps_paths = [
        buenzli_elixir: Path.join(root, "deps/buenzli_elixir/stacks/elixir/checks")
      ]

      assert {:ok, files} = RulesSync.build(opts(root, [], %{deps_paths: deps_paths}))
      out = Map.fetch!(files, ".claude/rules/testing.md")
      assert {:ok, header} = RulesSync.parse_header(out)
      assert header.sources == [{"buenzli_elixir", @sha, "stacks/elixir/rules/testing.md"}]
      assert RulesSync.check(opts(root, [], %{deps_paths: deps_paths})) == {:error, drift(files)}
    end

    test "the full-repo checkout root is the playbook and holds core/", %{tmp_dir: root} do
      lock(root)
      playbook!(root, "deps/buenzli_elixir")
      File.mkdir_p!(Path.join(root, "deps/buenzli_elixir/core"))
      pkg = Path.join(root, "deps/buenzli_elixir/stacks/elixir/checks")
      File.mkdir_p!(pkg)

      assert {:ok, o} =
               RulesSync.Options.normalize(
                 root: root,
                 config: [files: [{"testing.md", sources: ["rules/testing.md"]}]],
                 edits: [],
                 deps_paths: [buenzli_elixir: pkg]
               )

      # the lock entry of the documented dependency is a full checkout: subdir, no sparse
      lock_text = File.read!(Path.join(root, "mix.lock"))
      assert lock_text =~ ~s(subdir: "stacks/elixir/checks")
      refute lock_text =~ "sparse:"

      # the playbook is the checkout root (above the package dir), which holds core/
      assert o.playbook == "deps/buenzli_elixir"
      assert o.playbook != Path.relative_to(pkg, root)
      assert File.dir?(Path.join([root, o.playbook, "core"]))
      assert File.dir?(Path.join([root, o.playbook, "stacks/elixir"]))
    end

    test "a deps_path: elsewhere still works", %{tmp_dir: root} do
      lock(root)
      playbook!(root, "vendor/buenzli_elixir")
      File.mkdir_p!(Path.join(root, "vendor/buenzli_elixir/stacks/elixir/checks"))

      deps_paths = [
        buenzli_elixir: Path.join(root, "vendor/buenzli_elixir/stacks/elixir/checks")
      ]

      assert {:ok, _} = RulesSync.build(opts(root, [], %{deps_paths: deps_paths}))
    end

    test "a missing deps/ folder never adopts a parent or the project root as the playbook",
         %{tmp_dir: tmp} do
      root = Path.join(tmp, "sub/proj")
      File.mkdir_p!(root)
      lock(root)
      # an unrelated tree above the project that happens to hold stacks/elixir
      playbook!(Path.join(tmp, "sub"), ".", "# Wrong ancestor\n\n- **T-01** x\n")
      playbook!(root, ".", "# Wrong root\n\n- **T-01** x\n")

      assert {:error, {:missing_source, path}} = RulesSync.build(opts(root))
      assert path =~ "deps/buenzli_elixir"
    end

    test "a dep path that already is the checkout root is kept", %{tmp_dir: root} do
      lock(root)
      playbook!(root, "deps/buenzli_elixir")
      deps_paths = [buenzli_elixir: Path.join(root, "deps/buenzli_elixir")]
      assert {:ok, _} = RulesSync.build(opts(root, [], %{deps_paths: deps_paths}))
    end
  end

  # every file missing = the expected result of `check/1` on an empty output folder
  defp drift(files),
    do:
      files
      |> Map.keys()
      |> Enum.sort()
      |> Enum.map(&%{path: &1, kind: :missing})

  describe "path dependency (row 27)" do
    test "an unlocked path dependency gets a clear error, not 'run mix deps.get'",
         %{tmp_dir: root} do
      write!(root, "mix.lock", "%{}\n")
      playbook!(root, "deps/buenzli_elixir")
      o = opts(root, [], %{path_deps: ["buenzli_elixir"]})

      assert {:error, {:path_dependency, "buenzli_elixir"}} = RulesSync.build(o)
      message = RulesSync.format_error({:path_dependency, "buenzli_elixir"})
      assert message =~ "path dependencies carry no commit"
      assert message =~ ~s(git: "file:///abs/path/to/clone", ref: "<sha>")
      refute message =~ "mix deps.get"
    end

    test "an unlocked git dependency keeps the deps.get hint", %{tmp_dir: root} do
      write!(root, "mix.lock", "%{}\n")
      playbook!(root, "deps/buenzli_elixir")
      assert {:error, {:unlocked, _}} = RulesSync.build(opts(root))
    end
  end

  describe "output names and folder (row 19)" do
    setup %{tmp_dir: root} do
      lock(root)
      playbook!(root, "deps/buenzli_elixir")
      :ok
    end

    for name <- [
          "../escaped.md",
          "a/b.md",
          "/abs.md",
          "UP.md",
          ".hidden.md",
          "glob-table.json",
          "x"
        ] do
      test "refuses the file name #{inspect(name)}", %{tmp_dir: root} do
        config = [files: [{unquote(name), sources: ["rules/testing.md"]}]]
        assert {:error, {:bad_config, message}} = RulesSync.build(opts(root, config))
        assert message =~ unquote(name)
      end
    end

    test "refuses duplicate names", %{tmp_dir: root} do
      config = [
        files: [
          {"testing.md", sources: ["rules/testing.md"]},
          {"testing.md", sources: ["rules/testing.md"]}
        ]
      ]

      assert {:error, {:bad_config, message}} = RulesSync.build(opts(root, config))
      assert message =~ "duplicate"
    end

    test "playbook: and out_dir: are refused as unknown keys", %{tmp_dir: root} do
      lock(root)
      playbook!(root, "deps/buenzli_elixir")

      for {key, value} <- [playbook: "vendor/pb", out_dir: ".claude/rules"] do
        assert {:error, {:bad_config, message}} = RulesSync.build(opts(root, [{key, value}]))
        assert message =~ "unknown key #{inspect(key)}"
      end
    end

    test "refuses a house folder that holds the output folder", %{tmp_dir: root} do
      for house <- [".claude", ".claude/rules"] do
        assert {:error, {:bad_config, message}} = RulesSync.build(opts(root, house_dir: house))
        assert message =~ "the output folder .claude/rules"
      end
    end
  end

  describe "write/2 (row 19)" do
    test "refuses a symlink at a target and writes nothing", %{tmp_dir: root} do
      outside = Path.join(root, "outside.txt")
      File.write!(outside, "precious")
      File.mkdir_p!(Path.join(root, ".claude/rules"))
      File.ln_s!(outside, Path.join(root, ".claude/rules/testing.md"))

      files = %{
        ".claude/rules/a.md" => "A\n",
        ".claude/rules/testing.md" => "new\n"
      }

      assert {:error, {:symlink, ".claude/rules/testing.md"}} = RulesSync.write(root, files)
      assert File.read!(outside) == "precious"
      refute File.exists?(Path.join(root, ".claude/rules/a.md"))
      assert RulesSync.format_error({:symlink, "x"}) =~ "symlink"
    end

    test "refuses a symlinked out_dir", %{tmp_dir: root} do
      real = Path.join(root, "real")
      File.mkdir_p!(real)
      File.mkdir_p!(Path.join(root, ".claude"))
      File.ln_s!(real, Path.join(root, ".claude/rules"))

      assert {:error, {:symlink, _}} = RulesSync.write(root, %{".claude/rules/a.md" => "A\n"})
      assert File.ls!(real) == []
    end

    test "writes through a temp file: no leftovers, content replaced", %{tmp_dir: root} do
      File.mkdir_p!(Path.join(root, ".claude/rules"))
      File.write!(Path.join(root, ".claude/rules/a.md"), "old")
      assert :ok = RulesSync.write(root, %{".claude/rules/a.md" => "new\n"})
      assert File.read!(Path.join(root, ".claude/rules/a.md")) == "new\n"
      assert File.ls!(Path.join(root, ".claude/rules")) == ["a.md"]
    end
  end

  describe ":drop edits (row 24)" do
    setup %{tmp_dir: root} do
      lock(root)
      :ok
    end

    defp drop(match), do: [%{source: "rules/testing.md", action: :drop, match: match}]

    test "dropping the last line of a file without a trailing newline works",
         %{tmp_dir: root} do
      playbook!(root, "deps/buenzli_elixir", "# T\n\n- keep\n- last line")
      o = opts(root, [], %{edits: drop("- last line")})
      assert {:ok, files} = RulesSync.build(o)
      out = Map.fetch!(files, ".claude/rules/testing.md")
      refute out =~ "last line"
      assert out =~ "- keep"
    end

    test "dropping a line followed by CRLF removes it", %{tmp_dir: root} do
      playbook!(root, "deps/buenzli_elixir", "# T\r\n\r\n- gone\r\n- keep\r\n")
      o = opts(root, [], %{edits: drop("- gone")})
      assert {:ok, files} = RulesSync.build(o)
      out = Map.fetch!(files, ".claude/rules/testing.md")
      refute out =~ "gone"
      assert out =~ "# T\r\n\r\n- keep\n"
    end

    test "CRLF blank lines collapse at the drop site like LF ones", %{tmp_dir: root} do
      playbook!(root, "deps/buenzli_elixir", "# T\r\n\r\n- a\r\n\r\n- gone\r\n\r\n- b\r\n")
      o = opts(root, [], %{edits: drop("- gone")})
      assert {:ok, files} = RulesSync.build(o)
      out = Map.fetch!(files, ".claude/rules/testing.md")
      assert out =~ "- a\r\n\r\n- b\n"
      refute out =~ "- a\r\n\r\n\r\n"
    end

    test "blank lines collapse only at the drop site", %{tmp_dir: root} do
      body = "# T\n\n- a\n\n- gone\n\n- b\n\n```\nx\n\n\n\ny\n```\n"
      playbook!(root, "deps/buenzli_elixir", body)
      o = opts(root, [], %{edits: drop("- gone")})
      assert {:ok, files} = RulesSync.build(o)
      out = Map.fetch!(files, ".claude/rules/testing.md")
      assert out =~ "- a\n\n- b\n"
      assert out =~ "x\n\n\n\ny"
    end

    test "an edit that changes nothing is a stale edit", %{tmp_dir: root} do
      playbook!(root, "deps/buenzli_elixir", "# T\n\n- same\n")

      same = [
        %{source: "rules/testing.md", action: :replace, match: "- same", with: "- same"}
      ]

      assert {:error, {:stale_edit, _}} = RulesSync.build(opts(root, [], %{edits: same}))
    end
  end

  describe "validation (row 26)" do
    setup %{tmp_dir: root} do
      lock(root)
      playbook!(root, "deps/buenzli_elixir")
      :ok
    end

    test "paths elements must be strings or :oban_workers", %{tmp_dir: root} do
      for bad <- [[:bogus], [1], ["ok", nil]] do
        config = [files: [{"testing.md", sources: ["rules/testing.md"], paths: bad}]]
        assert {:error, {:bad_config, message}} = RulesSync.build(opts(root, config))
        assert message =~ ":paths"
      end

      File.mkdir_p!(Path.join(root, "lib"))
      File.write!(Path.join(root, "lib/w.ex"), "defmodule W do\n  use Oban.Worker\nend\n")
      config = [files: [{"testing.md", sources: ["rules/testing.md"], paths: [:oban_workers]}]]
      assert {:ok, _} = RulesSync.build(opts(root, config))
    end

    test "edits are validated", %{tmp_dir: root} do
      good = %{source: "rules/testing.md", action: :drop, match: "x"}

      for bad <- [
            :not_a_list,
            [:not_a_map],
            [Map.delete(good, :action)],
            [Map.delete(good, :source)],
            [%{good | action: :explode}],
            [%{good | match: ""}],
            [%{good | action: :replace}],
            [Map.put(%{good | action: :replace}, :with, 5)]
          ] do
        assert {:error, {:bad_config, message}} = RulesSync.build(opts(root, [], %{edits: bad}))
        assert message =~ "edit"
      end
    end
  end
end
