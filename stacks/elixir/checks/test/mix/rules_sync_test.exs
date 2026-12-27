defmodule Buenzli.RulesSyncTest do
  use ExUnit.Case, async: true

  alias Buenzli.RulesSync

  @moduletag :tmp_dir

  @sha "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

  @lock """
  %{
    "phoenix": {:hex, :phoenix, "1.8.1", "abc", [:mix], [], "hexpm", "def"},
    "buenzli_elixir": {:git, "git@example.org:play/book.git", "#{@sha}", [ref: "aaaaaaa", subdir: "stacks/elixir/checks"]},
  }
  """

  defp write!(root, rel, content) do
    path = Path.join(root, rel)
    File.mkdir_p!(Path.dirname(path))
    File.write!(path, content)
  end

  defp fixture(root) do
    write!(root, "mix.lock", @lock)

    write!(root, "deps/phoenix/usage-rules/liveview.md", """
    ## Phoenix LiveView guidelines

    - first item - `render(items, at: -1)`
    - other upstream line
    """)

    write!(root, "deps/buenzli_elixir/stacks/elixir/rules/liveview.md", """
    ---
    paths:
      - "lib/my_app_web/**"
    ---
    <!-- stacks/elixir/rules/liveview.md · placeholder header -->

    # LiveView

    - **Y-01** core rule
    """)

    write!(root, "deps/buenzli_elixir/stacks/elixir/rules/digest.md", """
    <!-- digest header -->

    # Rules digest

    1. digest line
    """)

    write!(
      root,
      "rules/house/liveview.md",
      "# Overlay\n\n- **X-01** overlay rule\n"
    )

    write!(root, "rules/house/digest.md", "House pointers:\n- see conventions\n")

    %{
      root: root,
      config: [
        files: [
          {"digest.md", sources: ["stacks/elixir/rules/digest.md"], paths: []},
          {"liveview.md",
           sources: ["phoenix:liveview", "stacks/elixir/rules/liveview.md"],
           paths: ["lib/app_web/**"]}
        ]
      ],
      edits: [],
      deps_paths: []
    }
  end

  defp at_edit(overrides \\ %{}) do
    Map.merge(
      %{
        source: "phoenix:liveview",
        action: :replace,
        match: "first item - `render(items, at: -1)`",
        with: "first item - `render(items, at: 0)`",
        reason: "upstream text is wrong"
      },
      overrides
    )
  end

  defp write_all!(root, files), do: for({rel, content} <- files, do: write!(root, rel, content))

  test "build/1 concatenates upstream, playbook and house under one versioned header",
       %{tmp_dir: root} do
    assert {:ok, files} = RulesSync.build(fixture(root))

    out = Map.fetch!(files, ".claude/rules/liveview.md")

    assert String.starts_with?(
             out,
             "---\npaths:\n  - \"lib/app_web/**\"\n---\n<!-- GENERATED v1 by mix buenzli.rules_sync; "
           )

    assert {:ok, header} = RulesSync.parse_header(out)
    assert header.version == 1
    assert header.generator == "mix buenzli.rules_sync"

    # the same file after a Windows checkout (autocrlf) reads the same
    assert RulesSync.parse_header(String.replace(out, "\n", "\r\n")) == {:ok, header}

    assert header.sources == [
             {"phoenix", "1.8.1", "usage-rules/liveview.md"},
             {"buenzli_elixir", @sha, "stacks/elixir/rules/liveview.md"},
             {"house", "-", "rules/house/liveview.md"}
           ]

    positions =
      for needle <- ["other upstream line", "Y-01", "X-01"] do
        {pos, _} = :binary.match(out, needle)
        pos
      end

    assert positions == Enum.sort(positions)
    refute out =~ "my_app_web"
    refute out =~ "placeholder header"

    digest = Map.fetch!(files, ".claude/rules/digest.md")
    assert String.starts_with?(digest, "<!-- GENERATED v1 by ")
    assert digest =~ "digest line"
    assert digest =~ "see conventions"

    assert JSON.decode!(Map.fetch!(files, ".claude/rules/glob-table.json")) ==
             %{"liveview.md" => ["lib/app_web/**"]}
  end

  test "the glob table is pretty JSON in config order and {} when no file has paths",
       %{tmp_dir: root} do
    opts = fixture(root)

    config =
      Keyword.update!(opts.config, :files, fn [digest, lv] ->
        [{"a-first.md", sources: ["phoenix:liveview"], paths: ["x/**", "y/**"]}, digest, lv]
      end)

    assert {:ok, files} = RulesSync.build(%{opts | config: config})

    assert Map.fetch!(files, ".claude/rules/glob-table.json") ==
             ~s({\n  "a-first.md": [\n    "x/**",\n    "y/**"\n  ],\n  "liveview.md": [\n    "lib/app_web/**"\n  ]\n}\n)

    only_digest = Keyword.update!(opts.config, :files, &Enum.take(&1, 1))
    assert {:ok, files} = RulesSync.build(%{opts | config: only_digest})
    assert Map.fetch!(files, ".claude/rules/glob-table.json") == "{}\n"
  end

  test "the short source form rules/x.md resolves below stacks/elixir and stamps the full path",
       %{tmp_dir: root} do
    opts = fixture(root)

    config =
      Keyword.put(opts.config, :files, [
        {"liveview.md", sources: ["rules/liveview.md"], paths: ["lib/**"]}
      ])

    assert {:ok, files} = RulesSync.build(%{opts | config: config})
    {:ok, header} = RulesSync.parse_header(Map.fetch!(files, ".claude/rules/liveview.md"))
    assert {"buenzli_elixir", @sha, "stacks/elixir/rules/liveview.md"} in header.sources
  end

  test "house_dir and edits_file are configurable, the playbook follows deps_paths", %{
    tmp_dir: root
  } do
    opts = fixture(root)
    File.rename!(Path.join(root, "rules/house"), Path.join(root, "overlays"))
    File.mkdir_p!(Path.join(root, "vendor"))
    File.rename!(Path.join(root, "deps/buenzli_elixir"), Path.join(root, "vendor/pb"))

    write!(root, "cfg/edits.exs", """
    [%{source: "phoenix:liveview", action: :drop, match: "- other upstream line"}]
    """)

    config =
      Keyword.merge(opts.config,
        house_dir: "overlays",
        edits_file: "cfg/edits.exs"
      )

    deps_paths = [buenzli_elixir: Path.join(root, "vendor/pb")]

    assert {:ok, files} =
             RulesSync.build(%{root: root, config: config, deps_paths: deps_paths})

    assert Enum.sort(Map.keys(files)) == [
             ".claude/rules/digest.md",
             ".claude/rules/glob-table.json",
             ".claude/rules/liveview.md"
           ]

    out = Map.fetch!(files, ".claude/rules/liveview.md")
    assert out =~ "X-01"
    refute out =~ "other upstream line"
    assert out =~ "Edit the playbook or overlays/."
    assert out =~ "  buenzli_elixir #{@sha} stacks/elixir/rules/liveview.md"
  end

  test "a configured edits_file that does not exist is a config error", %{tmp_dir: root} do
    opts = fixture(root)
    config = Keyword.put(opts.config, :edits_file, "rules/upstream_edit.exs")

    assert {:error, {:bad_config, message}} =
             RulesSync.build(Map.delete(%{opts | config: config}, :edits))

    assert message =~ ~s(:edits_file "rules/upstream_edit.exs" does not exist)
  end

  test "an edits_file that is a folder is the same config error", %{tmp_dir: root} do
    opts = fixture(root)
    File.mkdir_p!(Path.join(root, "rules/edits"))
    config = Keyword.put(opts.config, :edits_file, "rules/edits")

    assert {:error, {:bad_config, message}} =
             RulesSync.build(Map.delete(%{opts | config: config}, :edits))

    assert message =~ ~s(:edits_file "rules/edits" does not exist or is not a file)
  end

  test "a configured house_dir that does not exist is a config error", %{tmp_dir: root} do
    opts = fixture(root)
    config = Keyword.put(opts.config, :house_dir, "rules/hous")

    assert {:error, {:bad_config, message}} = RulesSync.build(%{opts | config: config})
    assert message =~ ~s(:house_dir "rules/hous" is not a folder)
  end

  test "the default house_dir may be missing", %{tmp_dir: root} do
    opts = fixture(root)
    File.rm_rf!(Path.join(root, "rules/house"))

    assert {:ok, _} = RulesSync.build(%{opts | config: Keyword.delete(opts.config, :house_dir)})
  end

  test "build/1 applies a replace entry and fails on a stale one", %{tmp_dir: root} do
    opts = fixture(root)

    assert {:ok, files} = RulesSync.build(%{opts | edits: [at_edit()]})
    out = Map.fetch!(files, ".claude/rules/liveview.md")
    assert out =~ "at: 0)`"
    refute out =~ "at: -1"

    stale = at_edit(%{match: "text upstream no longer has"})

    assert {:error,
            {:stale_edit, %{source: "phoenix:liveview", match: "text upstream no longer has"}}} =
             RulesSync.build(%{opts | edits: [stale]})

    drop = at_edit(%{action: :drop, with: nil, match: "- other upstream line"})
    assert {:ok, files} = RulesSync.build(%{opts | edits: [drop]})
    refute Map.fetch!(files, ".claude/rules/liveview.md") =~ "other upstream line"
  end

  test "build/1 rejects an edit whose source no file uses", %{tmp_dir: root} do
    opts = fixture(root)

    assert {:error, {:stale_edit, %{source: "phoenix:retired"}}} =
             RulesSync.build(%{opts | edits: [at_edit(%{source: "phoenix:retired"})]})
  end

  test "build/1 fails with :missing_source and a generic hint when the playbook is absent",
       %{tmp_dir: root} do
    opts = fixture(root)
    File.rm_rf!(Path.join(root, "deps/buenzli_elixir"))

    assert {:error, {:missing_source, "deps/buenzli_elixir" <> _} = reason} =
             RulesSync.build(opts)

    message = RulesSync.format_error(reason)
    assert message =~ "mix deps.get"
    assert message =~ "Nothing was written"
    refute message =~ "ssh" or message =~ "SSH" or message =~ "docs/"
  end

  test "a missing source file inside the playbook names the path", %{tmp_dir: root} do
    opts = fixture(root)
    File.rm!(Path.join(root, "deps/buenzli_elixir/stacks/elixir/rules/liveview.md"))

    assert {:error, {:missing_source, "deps/buenzli_elixir/stacks/elixir/rules/liveview.md"}} =
             RulesSync.build(opts)
  end

  test "build/1 and check/1 refuse a playbook dep that is not in mix.lock", %{tmp_dir: root} do
    opts = fixture(root)

    write!(
      root,
      "mix.lock",
      ~s(%{\n  "phoenix": {:hex, :phoenix, "1.8.1", "abc", [:mix], [], "hexpm", "def"},\n}\n)
    )

    assert {:error, {:unlocked, "buenzli_elixir"}} = RulesSync.build(opts)

    assert {:error, [%{kind: :build_error, reason: {:unlocked, "buenzli_elixir"}} = entry]} =
             RulesSync.check(opts)

    assert entry.message =~ "mix deps.get"
  end

  test "oban paths are every file with use Oban.Worker plus config/config.exs", %{tmp_dir: root} do
    opts = fixture(root)

    write!(
      root,
      "deps/buenzli_elixir/stacks/elixir/modules/oban.md",
      "---\npaths:\n  - x\n---\n# Oban\n"
    )

    write!(root, "lib/app/a_worker.ex", "defmodule A do\n  use Oban.Worker, queue: :a\nend\n")
    write!(root, "lib/app/deep/b_worker.ex", "defmodule B do\n  use Oban.Worker\nend\n")
    write!(root, "lib/app/other.ex", "defmodule C do\nend\n")

    config =
      Keyword.update!(opts.config, :files, fn files ->
        files ++
          [
            {"oban.md",
             sources: ["stacks/elixir/modules/oban.md"],
             paths: [:oban_workers, "config/config.exs"]}
          ]
      end)

    assert {:ok, files} = RulesSync.build(%{opts | config: config})

    assert JSON.decode!(Map.fetch!(files, ".claude/rules/glob-table.json"))["oban.md"] ==
             ["lib/app/a_worker.ex", "lib/app/deep/b_worker.ex", "config/config.exs"]

    assert Map.fetch!(files, ".claude/rules/oban.md") =~ "  - \"lib/app/deep/b_worker.ex\""
  end

  test "check/1 reports a changed, missing and extra generated file", %{tmp_dir: root} do
    opts = fixture(root)
    {:ok, files} = RulesSync.build(opts)
    write_all!(root, files)
    assert :ok = RulesSync.check(opts)

    path = Path.join(root, ".claude/rules/liveview.md")
    File.write!(path, File.read!(path) <> "\nhand edit\n")

    assert {:error, [%{path: ".claude/rules/liveview.md", kind: :changed}]} =
             RulesSync.check(opts)

    File.rm!(path)

    assert {:error, [%{path: ".claude/rules/liveview.md", kind: :missing}]} =
             RulesSync.check(opts)

    write_all!(root, files)

    write!(
      root,
      ".claude/rules/retired.md",
      "<!-- GENERATED v1 by mix buenzli.rules_sync; do not edit. Sources, in order:\n  x 1 y\n-->\n"
    )

    assert {:error, [%{path: ".claude/rules/retired.md", kind: :extra}]} = RulesSync.check(opts)
  end

  test "hand-written rule files without a header are left alone", %{tmp_dir: root} do
    opts = fixture(root)
    {:ok, files} = RulesSync.build(opts)
    write_all!(root, files)
    write!(root, ".claude/rules/project-own.md", "# my own rule\n")
    assert :ok = RulesSync.check(opts)
  end

  test "a hand-written file at a generated name is refused, never overwritten", %{tmp_dir: root} do
    opts = fixture(root)
    write!(root, ".claude/rules/liveview.md", "# team liveview rules\n")

    assert {:error, {:hand_written, ".claude/rules/liveview.md"} = reason} = RulesSync.build(opts)

    assert RulesSync.format_error(reason) =~
             ".claude/rules/liveview.md has no GENERATED header (a hand-written file); " <>
               "mix buenzli.rules_sync will not overwrite or check it: run the rules-migrate skill if it holds rule ids of the playbook (a new name does not change them), else rename it"

    assert {:error, [%{kind: :build_error, reason: ^reason}]} = RulesSync.check(opts)
    assert File.read!(Path.join(root, ".claude/rules/liveview.md")) == "# team liveview rules\n"
    refute File.exists?(Path.join(root, ".claude/rules/glob-table.json"))

    for content <- ["", "\uFEFF# mine\n", <<0xFF, 0xFE, "x">>] do
      write!(root, ".claude/rules/liveview.md", content)
      assert {:error, {:hand_written, _}} = RulesSync.build(opts)
    end
  end

  test "an older generator's file at a generated name is refused with the way forward",
       %{tmp_dir: root} do
    opts = fixture(root)

    old =
      "<!-- GENERATED by `mix demo.rules`; fixture\n-->\n# x\n"

    # a Windows checkout (CRLF) and trailing blanks on the delimiters read as the binary reads them
    crlf =
      "---\r\npaths:\r\n  - \"lib/**\"\r\n--- \t\r\n<!-- GENERATED by `mix demo.rules`; fixture\r\n-->\r\n"

    for content <- [old, "---\npaths:\n  - \"lib/**\"\n---\n" <> old, crlf] do
      write!(root, ".claude/rules/liveview.md", content)

      assert {:error, {:older_generator, ".claude/rules/liveview.md"} = reason} =
               RulesSync.build(opts)

      assert RulesSync.format_error(reason) ==
               "buenzli.rules_sync: .claude/rules/liveview.md carries the header of an older " <>
                 "generator without a version (<!-- GENERATED by ...): it is that generator's " <>
                 "output, not a hand copy. Remove that generator (its task, config and hook), " <>
                 "delete the files it wrote, then run mix buenzli.rules_sync again. Nothing was written."

      assert File.read!(Path.join(root, ".claude/rules/liveview.md")) == content
    end
  end

  # Parity with the Go generator (fetch-rules): a file at a generated name whose own header
  # parses is ours even when its body is not UTF-8; it is drift and is overwritten, never refused.
  test "a non-UTF-8 file with its own header at a generated name is ours", %{tmp_dir: root} do
    opts = fixture(root)
    {:ok, files} = RulesSync.build(opts)
    write_all!(root, files)
    path = Path.join(root, ".claude/rules/liveview.md")
    own = File.read!(path)
    # the header (after any frontmatter) up to its closing line, then a body that is not UTF-8
    [head, _body] = String.split(own, "\n-->\n", parts: 2)
    write!(root, ".claude/rules/liveview.md", head <> "\n-->\n" <> <<"caf", 0xE9, 0xFF, "\n">>)

    assert {:error, [%{path: ".claude/rules/liveview.md", kind: :changed}]} =
             RulesSync.check(opts)

    assert {:ok, rebuilt} = RulesSync.build(opts)
    write_all!(root, rebuilt)
    assert File.read!(path) == own
  end

  test "a pre-0.4.0 header at a generated name still counts as own", %{tmp_dir: root} do
    opts = fixture(root)
    legacy = "mix " <> "guard" <> "rails.rules_sync"
    write!(root, ".claude/rules/liveview.md", "<!-- GENERATED v1 by #{legacy}; x\n-->\nold\n")
    assert {:ok, _} = RulesSync.build(opts)
  end

  test "a file generated by another generator is kept, also in the glob table", %{tmp_dir: root} do
    opts = fixture(root)

    foreign =
      "---\npaths:\n  - \"app/**\"\n---\n<!-- GENERATED v1 by core/scripts/fetch-rules; do not edit. Sources, in order:\n  agent-buenzli abc stacks/android/rules/x.md\n-->\n\nbody\n"

    write!(root, ".claude/rules/android-x.md", foreign)

    write!(
      root,
      ".claude/rules/glob-table.json",
      ~s({\n  "android-x.md": [\n    "app/**"\n  ]\n}\n)
    )

    {:ok, files} = RulesSync.build(opts)

    assert JSON.decode!(Map.fetch!(files, ".claude/rules/glob-table.json")) ==
             %{"liveview.md" => ["lib/app_web/**"], "android-x.md" => ["app/**"]}

    write_all!(root, files)
    assert :ok = RulesSync.check(opts)
    assert File.read!(Path.join(root, ".claude/rules/android-x.md")) == foreign
  end

  test "a legacy-token file is never carried into the glob table as foreign", %{tmp_dir: root} do
    opts = fixture(root)
    legacy = "mix " <> "guard" <> "rails.rules_sync"

    header = fn globs ->
      "---\npaths:\n  - \"#{globs}\"\n---\n<!-- GENERATED v1 by #{legacy}; x. Sources, in order:\n  a b c\n-->\n"
    end

    write!(root, ".claude/rules/retired.md", header.("old/**"))
    write!(root, ".claude/rules/liveview.md", header.("stale/**"))

    write!(
      root,
      ".claude/rules/glob-table.json",
      ~s({"retired.md": ["old/**"], "liveview.md": ["stale/**"]}\n)
    )

    {:ok, files} = RulesSync.build(opts)

    assert JSON.decode!(Map.fetch!(files, ".claude/rules/glob-table.json")) ==
             %{"liveview.md" => ["lib/app_web/**"]}
  end

  test "check/1 reports a stale edit as a :build_error entry", %{tmp_dir: root} do
    opts = fixture(root)
    {:ok, files} = RulesSync.build(opts)
    write_all!(root, files)

    stale = at_edit(%{match: "text upstream no longer has"})

    assert {:error,
            [
              %{
                path: nil,
                kind: :build_error,
                reason: {:stale_edit, %{source: "phoenix:liveview"}},
                message: message
              }
            ]} =
             RulesSync.check(%{opts | edits: [stale]})

    assert message =~ "no longer matches its upstream text"
  end

  test "parse_header/1 reads the first HTML comment after optional frontmatter and refuses others" do
    text =
      "<!-- GENERATED v1 by mix buenzli.rules_sync; do not edit. Sources, in order:\n  a 1 b/c.md\n  house - rules/house/x.md\n-->\n\nbody <!-- GENERATED v1 by z; -->\n"

    assert {:ok,
            %{version: 1, sources: [{"a", "1", "b/c.md"}, {"house", "-", "rules/house/x.md"}]}} =
             RulesSync.parse_header(text)

    assert {:error, {:unknown_version, 2}} =
             RulesSync.parse_header("<!-- GENERATED v2 by x; -->\n")

    assert {:error, :no_header} = RulesSync.parse_header("# just a rule\n")
    assert {:error, :no_header} = RulesSync.parse_header("<!-- some other comment -->\n")
  end

  describe "stale generated files" do
    test "prune/2 deletes own generated files that are no longer produced, nothing else",
         %{tmp_dir: root} do
      opts = fixture(root)
      {:ok, files} = RulesSync.build(opts)
      write_all!(root, files)

      own_old =
        "<!-- GENERATED v1 by mix buenzli.rules_sync; do not edit. Sources, in order:\n  x 1 y\n-->\n"

      write!(root, ".claude/rules/retired.md", own_old)

      write!(
        root,
        ".claude/rules/theirs.md",
        "<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\n"
      )

      write!(root, ".claude/rules/mine.md", "# mine\n")

      assert {:ok, [".claude/rules/retired.md"]} = RulesSync.prune(opts, files)
      refute File.exists?(Path.join(root, ".claude/rules/retired.md"))
      assert File.exists?(Path.join(root, ".claude/rules/theirs.md"))
      assert File.exists?(Path.join(root, ".claude/rules/mine.md"))
      assert :ok = RulesSync.check(opts)
    end
  end

  describe "header robustness" do
    test "an unknown header version in the output folder fails build and check", %{tmp_dir: root} do
      opts = fixture(root)
      write!(root, ".claude/rules/future.md", "<!-- GENERATED v2 by something; x\n-->\n")

      assert {:error, {:unknown_version, ".claude/rules/future.md", 2} = reason} =
               RulesSync.build(opts)

      assert RulesSync.format_error(reason) =~ "unknown generated-header version v2"

      assert {:error, [%{kind: :build_error, message: message}]} = RulesSync.check(opts)
      assert message =~ "future.md"
      assert {:error, {:unknown_version, _, 2}} = RulesSync.prune(opts, %{})
    end

    test "an unknown version in a file this config would overwrite fails too", %{tmp_dir: root} do
      opts = fixture(root)

      write!(
        root,
        ".claude/rules/digest.md",
        "<!-- GENERATED v3 by mix buenzli.rules_sync; x\n-->\n"
      )

      assert {:error, {:unknown_version, ".claude/rules/digest.md", 3}} = RulesSync.build(opts)
    end

    test "a non-UTF-8 hand-written rule file is ignored", %{tmp_dir: root} do
      opts = fixture(root)
      {:ok, files} = RulesSync.build(opts)
      write_all!(root, files)
      write!(root, ".claude/rules/latin.md", <<"# caf", 0xE9, " ", 0xFF, 0xFE, "\n">>)
      assert :ok = RulesSync.check(opts)
      assert {:ok, []} = RulesSync.prune(opts, files)
      assert {:ok, _} = RulesSync.build(opts)
    end

    test "frontmatter ends at its first closing line; a later quoted header is not one",
         %{tmp_dir: root} do
      for v <- [1, 9] do
        text =
          "---\npaths:\n  - \"x/**\"\n---\n# Mine\n\n---\n<!-- GENERATED v#{v} by mix buenzli.rules_sync; q\n-->\n"

        assert {:error, :no_header} = RulesSync.parse_header(text)

        opts = fixture(root)
        write!(root, ".claude/rules/mine.md", text)
        {:ok, files} = RulesSync.build(opts)
        write_all!(root, files)
        assert :ok = RulesSync.check(opts)
        assert {:ok, []} = RulesSync.prune(opts, files)
        assert File.read!(Path.join(root, ".claude/rules/mine.md")) == text
      end
    end

    test "a header right after frontmatter still parses" do
      text = "---\npaths:\n  - \"x/**\"\n---\n<!-- GENERATED v1 by g; y\n  a b c\n-->\n"
      assert {:ok, %{generator: "g", sources: [{"a", "b", "c"}]}} = RulesSync.parse_header(text)
    end

    test "a header after a leading blank line is not a header" do
      assert {:error, :no_header} =
               RulesSync.parse_header("\n<!-- GENERATED v1 by x; y\n-->\n")
    end
  end

  describe "glob table" do
    test "check/1 compares the table as JSON, not as bytes", %{tmp_dir: root} do
      opts = fixture(root)

      config =
        Keyword.update!(opts.config, :files, fn files ->
          files ++ [{"b.md", sources: ["phoenix:liveview"], paths: ["b/**"]}]
        end)

      opts = %{opts | config: config}
      {:ok, files} = RulesSync.build(opts)
      write_all!(root, files)

      table = Path.join(root, ".claude/rules/glob-table.json")
      reversed = ~s({"liveview.md": ["lib/app_web/**"], "b.md": ["b/**"]})
      refute File.read!(table) == reversed
      File.write!(table, ~s({"b.md": ["b/**"], "liveview.md": ["lib/app_web/**"]}))
      assert :ok = RulesSync.check(opts)

      File.write!(table, ~s({"b.md": ["other/**"], "liveview.md": ["lib/app_web/**"]}))

      assert {:error, [%{path: ".claude/rules/glob-table.json", kind: :changed}]} =
               RulesSync.check(opts)
    end

    test "globs are written as YAML double-quoted JSON strings", %{tmp_dir: root} do
      opts = fixture(root)
      glob = ~S(lib/#{x}/"q"/\ü/**)

      config =
        Keyword.put(opts.config, :files, [{"a.md", sources: ["phoenix:liveview"], paths: [glob]}])

      {:ok, files} = RulesSync.build(%{opts | config: config})
      out = Map.fetch!(files, ".claude/rules/a.md")
      assert out =~ "---\npaths:\n  - #{JSON.encode!(glob)}\n---\n"
      assert out =~ ~S(  - "lib/#{x}/\"q\"/\\ü/**")
    end
  end

  describe "header grammar guards" do
    test "whitespace in a source path or house_dir is an error", %{tmp_dir: root} do
      opts = fixture(root)

      bad_source =
        Keyword.put(opts.config, :files, [{"a.md", sources: ["my rules/x.md"], paths: []}])

      assert {:error, {:whitespace, "my rules/x.md"} = reason} =
               RulesSync.build(%{opts | config: bad_source})

      assert RulesSync.format_error(reason) =~ "whitespace"

      File.mkdir_p!(Path.join(root, "my house"))
      bad_house = Keyword.put(opts.config, :house_dir, "my house")
      assert {:error, {:whitespace, "my house"}} = RulesSync.build(%{opts | config: bad_house})
    end
  end

  describe "dep_path/3" do
    test "uses the dependency path (relative below the root, else absolute), else deps/<name>", %{
      tmp_dir: root
    } do
      assert RulesSync.dep_path(
               root,
               [buenzli_elixir: Path.join(root, "vendor/pg")],
               "buenzli_elixir"
             ) ==
               "vendor/pg"

      assert RulesSync.dep_path(root, [buenzli_elixir: "/elsewhere/pg"], "buenzli_elixir") ==
               "/elsewhere/pg"

      assert RulesSync.dep_path(root, [], "phoenix") == "deps/phoenix"
    end

    test "build/1 defaults the playbook to the dependency directory", %{tmp_dir: root} do
      opts = fixture(root)
      assert {:ok, _} = RulesSync.build(opts)
    end
  end

  describe "config shape" do
    test "a malformed rules config is a :bad_config error, not a crash", %{tmp_dir: root} do
      opts = fixture(root)

      for config <- [
            [filez: []],
            [files: "x"],
            [files: [{"a.md", sources: "x"}]],
            [files: [{"a.md", paths: []}]],
            [files: [{"a.md", sources: [:x]}]],
            [files: [:nope]],
            [files: [], house_dir: 5],
            [files: [], sources: "x"],
            [files: [{"a.md", sources: ["rules/a.md"], path: ["lib/**"]}]],
            [files: [], house_dir: "../shared/house"],
            [files: [], house_dir: "/abs/house"],
            :not_a_keyword
          ] do
        assert {:error, {:bad_config, message}} = RulesSync.build(%{opts | config: config})
        assert is_binary(message)
        assert {:error, [%{kind: :build_error}]} = RulesSync.check(%{opts | config: config})
        assert {:error, {:bad_config, _}} = RulesSync.prune(%{opts | config: config}, %{})
        assert RulesSync.format_error({:bad_config, message}) =~ message
      end
    end

    test "the message names the offending key", %{tmp_dir: root} do
      opts = fixture(root)

      assert {:error, {:bad_config, message}} =
               RulesSync.build(%{opts | config: [house_dir: "x"]})

      assert message =~ ":files"

      assert {:error, {:bad_config, message}} =
               RulesSync.build(%{opts | config: [files: [{"a.md", paths: []}]]})

      assert message =~ ":sources"
    end

    test "a core- output name is refused: fetch-rules owns those files", %{tmp_dir: root} do
      opts = fixture(root)
      config = [files: [{"core-time.md", sources: ["rules/a.md"]}]]

      assert {:error, {:bad_config, message}} = RulesSync.build(%{opts | config: config})
      assert message =~ "core-time.md"
      assert message =~ "fetch-rules"
    end
  end

  describe "path spelling" do
    test "house_dir ./rules/house is normalised in the header", %{tmp_dir: root} do
      opts = fixture(root)
      config = Keyword.put(opts.config, :house_dir, "./rules/house/")
      assert {:ok, files} = RulesSync.build(%{opts | config: config})
      assert {:ok, base} = RulesSync.build(opts)
      assert files == base
    end
  end

  describe "repo name of a path dependency" do
    test "a dep directory outside the root is looked up by its app name", %{tmp_dir: root} do
      opts = fixture(root)
      outside = Path.join(root, "elsewhere/checks")
      File.mkdir_p!(Path.dirname(outside))
      File.rename!(Path.join(root, "deps/buenzli_elixir"), outside)
      opts = %{opts | deps_paths: [buenzli_elixir: outside]}

      assert {:ok, files} = RulesSync.build(opts)

      assert {:ok, header} =
               files |> Map.fetch!(".claude/rules/digest.md") |> RulesSync.parse_header()

      assert Enum.any?(header.sources, &match?({"buenzli_elixir", @sha, _}, &1))
    end
  end
end
