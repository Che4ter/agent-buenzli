defmodule Buenzli.DepsTest do
  use ExUnit.Case, async: true

  alias Buenzli.Deps

  @moduletag :tmp_dir

  describe "playbook/2" do
    test "is the checkout's root for the documented subdir, wherever the deps folder is", %{
      tmp_dir: root
    } do
      for deps <- ["deps", "vendor"] do
        checkout = Path.join([root, deps, "buenzli_elixir"])
        package = Path.join(checkout, "stacks/elixir/checks")
        File.mkdir_p!(package)
        assert Deps.playbook(root, %{"buenzli_elixir" => package}) == checkout
        assert Deps.playbook(root, %{"buenzli_elixir" => checkout}) == checkout
      end
    end

    test "never adopts a folder above a dependency that is not there", %{tmp_dir: tmp} do
      root = Path.join(tmp, "sub/project")

      for above <- [tmp, Path.join(tmp, "sub"), root],
          do: File.mkdir_p!(Path.join(above, "stacks/elixir/checks"))

      assert Deps.playbook(root, %{}) == Path.join(root, "deps/buenzli_elixir")
      missing = Path.join(root, "vendor/buenzli_elixir/stacks/elixir/checks")
      assert Deps.playbook(root, %{"buenzli_elixir" => missing}) == missing
    end
  end

  test "path/3 is the folder Mix knows, else the one below deps/", %{tmp_dir: root} do
    assert Deps.path(root, %{"phoenix" => "/elsewhere/px"}, "phoenix") == "/elsewhere/px"
    assert Deps.path(root, %{}, "phoenix") == Path.join(root, "deps/phoenix")
  end

  test "version/2 is the commit of a git dep, the version of a hex dep" do
    lock =
      ~s(%{\n  "a": {:git, "u", "abc123", []},\n  "b": {:hex, :b_name, "1.8.1", "x"},\n}\n)

    assert Deps.version(lock, "a") == "abc123"
    assert Deps.version(lock, "b") == "1.8.1"
    assert Deps.version(lock, "c") == "unlocked"
  end
end
