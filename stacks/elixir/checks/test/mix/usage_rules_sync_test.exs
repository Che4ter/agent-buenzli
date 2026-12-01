defmodule Mix.Tasks.Guardrails.SyncUsageRulesTest do
  @moduledoc """
  `mix guardrails.sync_usage_rules` vendors each Phoenix usage-rule file below a
  `paths:` frontmatter and an attribution line; `body/1` recovers the verbatim
  source, which a project test compares with `deps/phoenix/usage-rules/`.
  """
  # Changes the working directory: global state, so never async.
  use ExUnit.Case, async: false

  alias Mix.Tasks.Guardrails.SyncUsageRules

  @moduletag :tmp_dir

  setup %{tmp_dir: dir} do
    File.mkdir_p!(Path.join(dir, "deps/phoenix/usage-rules"))

    for name <- SyncUsageRules.names(),
        do:
          File.write!(
            Path.join(dir, "deps/phoenix/usage-rules/#{name}.md"),
            "# #{name}\n\nRule.\n"
          )

    File.write!(
      Path.join(dir, "mix.lock"),
      ~s(%{\n  "phoenix": {:hex, :phoenix, "1.8.1", "x"},\n}\n)
    )

    Mix.shell(Mix.Shell.Process)
    on_exit(fn -> Mix.shell(Mix.Shell.IO) end)
    :ok
  end

  test "every rule file is vendored with frontmatter and its body intact", %{tmp_dir: dir} do
    File.cd!(dir, fn ->
      SyncUsageRules.run([])

      for name <- SyncUsageRules.names() do
        vendored = File.read!(SyncUsageRules.target_path(name))
        assert vendored =~ ~r/\A---\npaths:\n/
        assert vendored =~ "From Phoenix 1.8.1 deps/phoenix/usage-rules/#{name}.md"
        assert SyncUsageRules.body(vendored) == File.read!(SyncUsageRules.source_path(name))
      end
    end)
  end

  test "the paths follow the app name" do
    assert SyncUsageRules.paths("liveview", :shop) == ["lib/shop_web/**", "test/shop_web/**"]
    assert SyncUsageRules.render("ecto", "x", "1.0", :shop) =~ ~s(  - "lib/shop/**")
  end
end
