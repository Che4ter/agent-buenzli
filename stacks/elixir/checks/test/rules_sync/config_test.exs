defmodule Buenzli.RulesSync.ConfigTest do
  # BUENZLI_BIN is process-global and some tests point it at a fake: never async.
  use ExUnit.Case, async: false

  alias Buenzli.RulesSync
  alias Buenzli.RulesSync.Config
  alias Buenzli.TomlFixture

  @moduletag :tmp_dir

  # The path of the binary under test: the suite's `BUENZLI_BIN`, or the fake a test installed.
  defp bin, do: System.get_env("BUENZLI_BIN")

  @two_files """
  stacks = ["elixir"]
  otp_app = "demo_app"

  [[elixir.files]]
  name = "zeta.md"
  sources = ["stacks/elixir/rules/testing.md"]
  paths = ["test/**", ":oban_workers"]
  house = "shared.md"

  [[elixir.files]]
  name = "alpha.md"
  sources = ["phoenix:liveview"]
  """

  # A playbook checkout (`core/` present) and a fake BUENZLI_BIN that prints `stdout` and exits
  # `status`. With `stderr`, it first writes that text to stderr.
  defp fake_fetch_rules!(root, stdout, status, stderr \\ "") do
    TomlFixture.checkout!(Path.join(root, "deps/buenzli_elixir"))

    TomlFixture.put_bin!(
      TomlFixture.fake_bin!(Path.join(root, "fake/buenzli"), stdout, status, stderr)
    )

    "deps/buenzli_elixir"
  end

  @valid_json ~s({"version": 1, "otp_app": null, "house_dir": "rules/house", "edits_file": "e.exs", ) <>
                ~s("files": [{"name": "a.md", "sources": ["x"], "paths": [], "house": null}]})

  defp real!(root, toml) do
    TomlFixture.write_toml!(root, toml)
    TomlFixture.checkout!(Path.join(root, "deps/buenzli_elixir"))
    "deps/buenzli_elixir"
  end

  test "loads files in table order", %{tmp_dir: root} do
    playbook = real!(root, @two_files)
    assert {:ok, config} = Config.load(bin(), root, playbook)
    assert Enum.map(Keyword.fetch!(config, :files), &elem(&1, 0)) == ["zeta.md", "alpha.md"]

    assert {"zeta.md", spec} = hd(Keyword.fetch!(config, :files))
    assert Keyword.fetch!(spec, :sources) == ["stacks/elixir/rules/testing.md"]
    assert Keyword.fetch!(spec, :house) == "shared.md"
  end

  test "maps the oban_workers shorthand", %{tmp_dir: root} do
    playbook = real!(root, @two_files)
    assert {:ok, config} = Config.load(bin(), root, playbook)
    [{"zeta.md", spec} | _] = Keyword.fetch!(config, :files)
    assert Keyword.fetch!(spec, :paths) == ["test/**", :oban_workers]
  end

  test "unknown shorthand is bad_config", %{tmp_dir: root} do
    json =
      ~s({"version": 1, "otp_app": null, "house_dir": "rules/house", "edits_file": "e.exs", ) <>
        ~s("files": [{"name": "a.md", "sources": ["x"], "paths": [":foo"], "house": null}]})

    playbook = fake_fetch_rules!(root, json, 0)
    assert {:error, {:bad_config, message}} = Config.load(bin(), root, playbook)
    assert message =~ "unknown paths shorthand :foo"
  end

  test "null house is omitted, version and otp_app are dropped", %{tmp_dir: root} do
    playbook = real!(root, @two_files)
    assert {:ok, config} = Config.load(bin(), root, playbook)
    assert Keyword.keys(config) == [:files]
    assert {"alpha.md", spec} = List.last(Keyword.fetch!(config, :files))
    assert spec == [sources: ["phoenix:liveview"], paths: []]
  end

  test "unknown version is bad_config", %{tmp_dir: root} do
    json =
      ~s({"version": 2, "otp_app": null, "house_dir": "rules/house", "edits_file": "e.exs", "files": []})

    playbook = fake_fetch_rules!(root, json, 0)
    assert {:error, {:bad_config, message}} = Config.load(bin(), root, playbook)
    assert message =~ "version 2"
  end

  test "fetch-rules exit 2 becomes bad_config with its error line", %{tmp_dir: root} do
    playbook = real!(root, String.replace(@two_files, ~s(":oban_workers"), ~s(":foo")))
    assert {:error, {:bad_config, message}} = Config.load(bin(), root, playbook)
    assert message =~ "fetch-rules: buenzli.toml:"
    assert message =~ "unknown `paths` shorthand ':foo'"
  end

  test "stderr text is kept out of the JSON decode", %{tmp_dir: root} do
    playbook =
      fake_fetch_rules!(root, @valid_json, 0, "fetch-rules fixture: an expected stderr line\n")

    assert {:ok, config} = Config.load(bin(), root, playbook)
    assert Keyword.fetch!(config, :files) == [{"a.md", [sources: ["x"], paths: []]}]
  end

  test "a house that is neither null nor a string is bad_config", %{tmp_dir: root} do
    json = String.replace(@valid_json, ~s("house": null), ~s("house": 1))
    playbook = fake_fetch_rules!(root, json, 0)
    assert {:error, {:bad_config, message}} = Config.load(bin(), root, playbook)
    assert message =~ "unexpected output"
    assert message =~ "house"
  end

  test "non-JSON stdout is bad_config", %{tmp_dir: root} do
    playbook = fake_fetch_rules!(root, "Traceback (most recent call last)\n", 1)
    assert {:error, {:bad_config, message}} = Config.load(bin(), root, playbook)
    assert message =~ "exit 1"
  end

  test "defaults: neither house_dir nor edits_file is passed on", %{tmp_dir: root} do
    playbook = real!(root, @two_files)
    assert {:ok, config} = Config.load(bin(), root, playbook)
    refute Keyword.has_key?(config, :house_dir)
    refute Keyword.has_key?(config, :edits_file)
  end

  test "an edits_file the project wrote is passed on", %{tmp_dir: root} do
    json = String.replace(@valid_json, ~s("files":), ~s("edits_file_set": true, "files":))
    playbook = fake_fetch_rules!(root, json, 0)
    assert {:ok, config} = Config.load(bin(), root, playbook)
    assert Keyword.fetch!(config, :edits_file) == "e.exs"
  end

  test "a house_dir the project wrote is passed on, also the default", %{tmp_dir: root} do
    json = String.replace(@valid_json, ~s("files":), ~s("house_dir_set": true, "files":))
    playbook = fake_fetch_rules!(root, json, 0)
    assert {:ok, config} = Config.load(bin(), root, playbook)
    assert Keyword.fetch!(config, :house_dir) == "rules/house"
  end

  # An older binary marks nothing; a value other than the default was written by the project.
  test "an unmarked value other than the default is passed on", %{tmp_dir: root} do
    json =
      @valid_json
      |> String.replace("rules/house", "priv/house")
      |> String.replace("e.exs", "priv/edits.exs")

    playbook = fake_fetch_rules!(root, json, 0)
    assert {:ok, config} = Config.load(bin(), root, playbook)
    assert Keyword.fetch!(config, :house_dir) == "priv/house"
    assert Keyword.fetch!(config, :edits_file) == "priv/edits.exs"
  end

  test "unmarked default values are not passed on", %{tmp_dir: root} do
    json = String.replace(@valid_json, "e.exs", "rules/upstream_edits.exs")
    playbook = fake_fetch_rules!(root, json, 0)
    assert {:ok, config} = Config.load(bin(), root, playbook)
    assert Keyword.keys(config) == [:files]
  end

  test "missing checkout names the folder and mix deps.get", %{tmp_dir: root} do
    TomlFixture.write_toml!(root, @two_files)
    File.mkdir_p!(Path.join(root, "deps/buenzli_elixir/stacks/elixir"))
    TomlFixture.put_bin!(TomlFixture.fake_bin!(Path.join(root, "fake/buenzli"), "", 0))

    assert {:error, {:missing_checkout, "deps/buenzli_elixir"} = reason} =
             Config.load(bin(), root, "deps/buenzli_elixir")

    message = RulesSync.format_error(reason)
    assert message =~ "deps/buenzli_elixir"
    assert message =~ "mix deps.get"
  end

  test "the binary is called with fetch-rules first, then --root and the arguments", %{
    tmp_dir: root
  } do
    playbook = fake_fetch_rules!(root, @valid_json, 0)
    assert {:ok, _} = Config.load(bin(), root, playbook)
    args = File.read!(Path.join(root, "fake/buenzli.args"))
    assert args == "fetch-rules\n--root\n#{Path.expand(root)}\n--elixir-config\n"
  end

  test "the removed kind python answer is not special: it is unexpected output", %{tmp_dir: root} do
    json = ~s({"error": "fetch-rules: Python >= 3.11.4 is required", "kind": "python"})
    playbook = fake_fetch_rules!(root, json, 2)
    assert {:error, {:bad_config, message}} = Config.load(bin(), root, playbook)
    assert message =~ "unexpected output"
  end

  test "format_error names buenzli.toml for bad_config and the binary for no_binary" do
    bad = RulesSync.format_error({:bad_config, "boom"})
    assert bad =~ "buenzli.toml"
    assert bad =~ "boom"
    refute bad =~ "rules:"

    message = "buenzli.rules_sync: BUENZLI_BIN must name the buenzli binary. Nothing was written."
    assert RulesSync.format_error({:no_binary, message}) == message
  end

  test "legacy_rules? is true only for a rules: key in the mix config" do
    assert Config.legacy_rules?(app: :demo_app, rules: [files: []])
    refute Config.legacy_rules?(app: :demo_app)
  end
end

defmodule Buenzli.RulesSync.ConfigCheckoutTest do
  # Changes BUENZLI_BIN for the whole VM: never async.
  use ExUnit.Case, async: false

  alias Buenzli.RulesSync.Config
  alias Buenzli.TomlFixture

  @moduletag :tmp_dir

  defp bin, do: System.get_env("BUENZLI_BIN")

  setup %{tmp_dir: root} do
    TomlFixture.write_toml!(root, ~s(stacks = ["elixir"]\notp_app = "demo_app"\n))
    TomlFixture.checkout!(Path.join(root, "deps/buenzli_elixir"))
    :ok
  end

  test "a missing checkout is named and nothing is run", %{tmp_dir: root} do
    TomlFixture.put_bin!(TomlFixture.fake_bin!(Path.join(root, "fake/buenzli"), "", 0))
    File.mkdir_p!(Path.join(root, "bare"))
    assert {:error, {:missing_checkout, "bare"}} = Config.load(bin(), root, "bare")
    refute File.exists?(Path.join(root, "fake/buenzli.args"))
  end

  test "core as a file is a missing checkout", %{tmp_dir: root} do
    File.mkdir_p!(Path.join(root, "odd"))
    File.write!(Path.join(root, "odd/core"), "x")
    TomlFixture.put_bin!(TomlFixture.fake_bin!(Path.join(root, "fake/buenzli"), "", 0))
    assert {:error, {:missing_checkout, "odd"}} = Config.load(bin(), root, "odd")
    refute File.exists?(Path.join(root, "fake/buenzli.args"))
  end
end
