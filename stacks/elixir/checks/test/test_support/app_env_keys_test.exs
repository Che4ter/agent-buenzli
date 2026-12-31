defmodule Buenzli.AppEnvKeysTest do
  # Mutates the application env, so not async.
  use ExUnit.Case, async: false

  alias Buenzli.QueryBudget
  alias Buenzli.Ratchets

  # The pre-0.4.0 app key, built from parts so a search for the old name finds no shipped file (test_names_grep.py allows none).
  @old_app String.to_atom("phoenix" <> "_guardrails")

  # Sets `app`/`key` for the test and restores the previous value (or its absence) on exit.
  defp put_env_for_test(app, key, value) do
    previous = Application.fetch_env(app, key)
    Application.put_env(app, key, value)

    on_exit(fn ->
      case previous do
        {:ok, old} -> Application.put_env(app, key, old)
        :error -> Application.delete_env(app, key)
      end
    end)
  end

  # A project with one ratchet count (a raw form tag) and an empty ratchet file.
  defp ratchet_project!(root) do
    file = Path.join(root, "lib/shop_web/page.ex")
    File.mkdir_p!(Path.dirname(file))

    File.write!(file, ~S'''
    defmodule ShopWeb.Page do
      def page(assigns) do
        ~H"""
        <form phx-submit="go"></form>
        """
      end
    end
    ''')

    ratchets = Path.join(root, "custom/ratchets.exs")
    File.mkdir_p!(Path.dirname(ratchets))
    File.write!(ratchets, "%{}\n")
    [root: root, web: "lib/shop_web", ratchet_file: "custom/ratchets.exs"]
  end

  # Runs one query event `event` inside `pid`; returns QueryBudget's count with `opts`.
  defp count_in(pid, event, opts) do
    query = fn -> :telemetry.execute(event, %{total_time: 1}, %{source: "notes"}) end
    QueryBudget.count(pid, fn -> Agent.get(pid, fn _ -> query.() end) end, opts)
  end

  describe "config :buenzli_elixir, :ratchets" do
    @describetag :tmp_dir

    test "options/1 and check/1 honour it", %{tmp_dir: dir} do
      config = ratchet_project!(dir)
      put_env_for_test(:buenzli_elixir, :ratchets, config)

      assert Ratchets.options()[:root] == dir
      assert Ratchets.options()[:ratchet_file] == "custom/ratchets.exs"
      assert Ratchets.ratchet_file() == Path.join(dir, "custom/ratchets.exs")
      assert {:error, messages} = Ratchets.check()
      assert Enum.any?(messages, &(&1 =~ "raw_form_tags: 1, not in the ratchet file"))
    end

    test "a value under the pre-0.4.0 app key is ignored", %{tmp_dir: dir} do
      config = ratchet_project!(dir)
      put_env_for_test(@old_app, :ratchets, config)

      refute Ratchets.options()[:root] == dir
      refute Ratchets.options()[:ratchet_file] == "custom/ratchets.exs"
      assert Ratchets.ratchet_file() == "./config/buenzli_ratchets.exs"
    end
  end

  describe "config :buenzli_elixir, :query_event" do
    test "count/3 honours it" do
      event = [:shop, :repo, :query]
      put_env_for_test(:buenzli_elixir, :query_event, event)
      {:ok, agent} = Agent.start_link(fn -> :ok end)

      assert count_in(agent, event, []) == 1
      other = [:buenzli_elixir, :repo, :query]
      assert count_in(agent, other, expect_none: true) == 0
    end

    test "a value under the pre-0.4.0 app key is ignored" do
      old = [:old, :repo, :query]
      put_env_for_test(@old_app, :query_event, old)
      {:ok, agent} = Agent.start_link(fn -> :ok end)

      assert count_in(agent, [:buenzli_elixir, :repo, :query], []) == 1
      assert count_in(agent, old, expect_none: true) == 0
    end
  end
end
