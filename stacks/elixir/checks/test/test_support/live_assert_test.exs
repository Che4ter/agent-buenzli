defmodule PhoenixGuardrails.LiveAssertTest do
  @moduledoc """
  Pins what `PhoenixGuardrails.LiveAssert` and `PhoenixGuardrails.QueryBudget` rely on: the
  private `Phoenix.LiveView.LiveStream` fields and the render telemetry event. A
  LiveView upgrade that changes them fails here, not silently in the budget tests.
  """
  use ExUnit.Case, async: true

  alias Phoenix.LiveView.LiveStream
  alias PhoenixGuardrails.LiveAssert
  alias PhoenixGuardrails.QueryBudget

  test "LiveStream still has the private fields LiveAssert reads" do
    fields = %LiveStream{} |> Map.from_struct() |> Map.keys()
    assert :inserts in fields and :deletes in fields and :reset? in fields
  end

  test "summarize reads changed keys and pending stream operations" do
    stream = %LiveStream{name: :rows, inserts: [:a, :b], deletes: [:c], reset?: true}

    socket = %{
      assigns: %{__changed__: %{now: true, count: true}, streams: %{rows: stream, __ref__: 1}}
    }

    assert LiveAssert.summarize(socket) == %{
             changed: [:count, :now],
             streams: %{rows: %{inserts: 2, deletes: 1, reset?: true}}
           }

    renders = [
      LiveAssert.summarize(socket),
      %{changed: [:x], streams: %{rows: %{inserts: 0, deletes: 0, reset?: false}}}
    ]

    assert LiveAssert.changed_keys(renders) == [:count, :now, :x]
    assert LiveAssert.stream_ops(renders) == %{rows: %{inserts: 2, deletes: 1, reset?: true}}
  end

  test "the render telemetry event is still emitted with the socket" do
    assert {:module, _} = Code.ensure_loaded(Phoenix.LiveView.Channel)

    source =
      File.read!(
        Path.join(
          Mix.Project.deps_paths()[:phoenix_live_view],
          "lib/phoenix_live_view/channel.ex"
        )
      )

    assert source =~ "[:phoenix, :live_view, :render]"
    assert source =~ "%{socket: socket, force?: force?, changed?: changed?}"
  end

  test "QueryBudget counts only the given process's queries" do
    event = [:sample_app, :repo, :query]
    {:ok, agent} = Agent.start_link(fn -> :ok end)
    query = fn -> :telemetry.execute(event, %{total_time: 1}, %{source: "notes"}) end

    in_agent = fn -> Agent.get(agent, fn _ -> query.() end) end

    assert QueryBudget.count(agent, fn -> Enum.each(1..2, fn _ -> in_agent.() end) end,
             event: event
           ) == 2

    assert QueryBudget.count(agent, query, event: event) == 0
    assert QueryBudget.count(agent, in_agent, event: event, sources: true) == {1, ["notes"]}
  end

  test "QueryBudget defaults to the Mix project's repo event" do
    assert QueryBudget.event() == [:phoenix_guardrails, :repo, :query]
  end
end
