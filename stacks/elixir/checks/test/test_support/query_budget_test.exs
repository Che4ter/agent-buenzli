# The package does not depend on Ecto: these two answer as Ecto 3.15.0 does, for the repos that
# the calling test names.
defmodule Ecto.Repo do
  def all_running, do: :running |> Process.get(%{}) |> Map.keys()
end

defmodule Ecto.Adapter do
  def lookup_meta(repo) do
    case Process.get(:running)[repo] do
      :stopped -> raise "could not lookup Ecto repo #{inspect(repo)} because it was not started"
      meta -> meta
    end
  end
end

# As `maybe_pmap/2` of Ecto 3.15.0: each preloader in a task, the caller waits.
defmodule Ecto.Repo.Preloader do
  def run(preloaders) do
    results = preloaders |> Task.async_stream(& &1.()) |> Enum.map(fn {:ok, result} -> result end)
    {:ok, results}
  end
end

defmodule Buenzli.QueryBudgetTest do
  use ExUnit.Case, async: true

  alias Buenzli.QueryBudget
  alias Ecto.Repo.Preloader

  @event [:sample_app, :repo, :query]

  setup do
    %{agent: start_supervised!({Agent, fn -> :ok end})}
  end

  # `names` of repos => the event of each; an adapter without telemetry has none.
  defp running(events) do
    Process.put(
      :running,
      Map.new(events, fn
        {repo, nil} -> {repo, %{pid: self()}}
        {repo, :stopped} -> {repo, :stopped}
        {repo, event} -> {repo, %{pid: self(), telemetry: {SampleApp.Repo, :debug, event}}}
      end)
    )
  end

  defp query(event, source \\ "notes"),
    do: :telemetry.execute(event, %{total_time: 1}, %{source: source})

  defp in_agent(agent, fun), do: fn -> Agent.get(agent, fn _ -> fun.() end) end

  test "counts only the given process's queries", %{agent: agent} do
    event = @event
    query = fn -> query(event) end

    in_agent = in_agent(agent, query)

    assert QueryBudget.count(agent, fn -> Enum.each(1..2, fn _ -> in_agent.() end) end,
             event: event
           ) == 2

    assert QueryBudget.count(agent, query, event: event, expect_none: true) == 0
    assert QueryBudget.count(agent, in_agent, event: event, sources: true) == {1, ["notes"]}
  end

  test "counts the preloads that Ecto runs in tasks, also those in a preload", %{agent: agent} do
    query = fn -> query(@event) end
    nested = fn -> Preloader.run([query, query]) end

    assert QueryBudget.count(
             agent,
             in_agent(agent, fn -> Preloader.run([query, nested]) end),
             event: @event
           ) == 3
  end

  test "leaves out a task that the process starts itself", %{agent: agent} do
    own = in_agent(agent, fn -> Task.await(Task.async(fn -> query(@event) end)) end)

    assert QueryBudget.count(agent, own, event: @event, expect_none: true) == 0

    assert QueryBudget.count(agent, fn -> Preloader.run([own]) end,
             event: @event,
             expect_none: true
           ) == 0
  end

  test "without an event it counts the queries of every running repo", %{agent: agent} do
    running(%{SampleApp.Repo => @event, :tenant => [:sample_app, :other, :query]})

    fun =
      in_agent(agent, fn ->
        query(@event)
        query([:sample_app, :other, :query], "orders")
        query([:not, :a, :repo], "x")
      end)

    assert QueryBudget.count(agent, fun, sources: true) == {2, ["notes", "orders"]}
    assert QueryBudget.count(agent, fun, event: @event) == 1
  end

  test "a repo that another test stops in this moment is left out", %{agent: agent} do
    running(%{SampleApp.Repo => @event, :tenant => :stopped})
    assert QueryBudget.count(agent, in_agent(agent, fn -> query(@event) end)) == 1
  end

  test "two repos that share an event count a query once", %{agent: agent} do
    running(%{:a => @event, :b => @event})
    assert QueryBudget.count(agent, in_agent(agent, fn -> query(@event) end)) == 1
  end

  test "no query is an answer when a running repo sends the event", %{agent: agent} do
    running(%{SampleApp.Repo => @event})
    assert QueryBudget.count(agent, fn -> :ok end) == 0
    assert QueryBudget.count(agent, fn -> :ok end, event: @event, sources: true) == {0, []}
  end

  test "no query fails when no running repo sends the event", %{agent: agent} do
    none = fn -> :ok end
    running(%{SampleApp.Repo => @event})
    wrong = [:sample, :repo, :query]

    error = assert_raise ArgumentError, fn -> QueryBudget.count(agent, none, event: wrong) end
    assert error.message =~ inspect(wrong)
    assert error.message =~ inspect(@event)
    assert error.message =~ "expect_none: true"

    # No repo runs, or one whose adapter names no event.
    for repos <- [%{}, %{SampleApp.Repo => nil}] do
      running(repos)
      assert_raise ArgumentError, fn -> QueryBudget.count(agent, none) end
      assert QueryBudget.count(agent, none, expect_none: true) == 0
    end
  end

  test "a counted query proves an event that no running repo names", %{agent: agent} do
    fun = in_agent(agent, fn -> query([:buenzli_elixir, :repo, :query]) end)
    assert QueryBudget.count(agent, fun) == 1
  end
end
