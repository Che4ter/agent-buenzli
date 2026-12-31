defmodule Buenzli.FilesTest do
  use ExUnit.Case, async: true

  alias Buenzli.Files

  @moduletag :tmp_dir

  test "list/2 takes the root as it is written, also one that looks like a glob", %{tmp_dir: dir} do
    root = Path.join(dir, "odd [a]{b,c} x")

    for file <- [
          "lib/a.ex",
          "lib/deep/b.ex",
          "lib/.#a.ex",
          ".claude/rules/r.md",
          ".claude/rules/.hidden.md"
        ] do
      path = Path.join(root, file)
      File.mkdir_p!(Path.dirname(path))
      File.write!(path, "")
    end

    assert Files.list(root, "lib/**/*.ex") == ["lib/a.ex", "lib/deep/b.ex"]
    assert Files.list(root, ".claude/rules/*.md") == [".claude/rules/r.md"]
    assert Files.list(Path.join(dir, "missing"), "*.md") == []
  end
end
