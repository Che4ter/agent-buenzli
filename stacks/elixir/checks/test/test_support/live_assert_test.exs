defmodule Buenzli.LiveAssertTest do
  @moduledoc """
  Pins what `Buenzli.LiveAssert` relies on: the
  private `Phoenix.LiveView.LiveStream` fields and the render telemetry event. A
  LiveView upgrade that changes them fails here, not silently in the budget tests.
  """
  use ExUnit.Case, async: true

  alias Buenzli.LiveAssert
  alias Phoenix.LiveView.LiveStream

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
end
