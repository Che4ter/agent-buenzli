if Code.ensure_loaded?(Phoenix.LiveView.LiveStream) do
  defmodule Buenzli.LiveAssert do
    @moduledoc """
    Runtime checks of LiveView change tracking and streams, for regression tests of
    the LiveView data-flow rules.

    `capture_renders/2` attaches to `[:phoenix, :live_view, :render, :start]` (emitted
    in the LiveView process with `%{socket: socket, force?: _, changed?: _}`,
    `deps/phoenix_live_view/lib/phoenix_live_view/channel.ex`) and records, per render
    of the given LiveView or of a LiveComponent in it, the changed assign keys and the pending
    stream operations:

        renders = LiveAssert.capture_renders(view, fn -> send(view.pid, {:clock_tick, clock}) end)
        assert LiveAssert.stream_ops(renders) == %{}          # a tick inserts no rows
        assert LiveAssert.changed_keys(renders) -- [:now] == []

    A LiveComponent that its parent draws has no render event. Its stream operations are read
    from `[:phoenix, :live_component, :update, :stop]`, as an entry without changed keys.

    It reads `Phoenix.LiveView.LiveStream`'s `inserts`, `deletes` and `reset?` fields,
    which are private (`@moduledoc false`); this package's own test
    (`test/test_support/live_assert_test.exs`) pins them so a LiveView upgrade fails
    loudly.

    `fun` must make the LiveView handle its message before it returns, or be a plain
    `send/2` from the test process: after `fun` the helper waits for the view with a
    `:sys.get_state/1` barrier (messages from one sender arrive in order). For a
    message sent by another process (a PubSub broadcast from a server) call `render(view)`
    inside `fun` after triggering it.
    """

    # `:telemetry` is an optional dependency of the package (LiveView brings it).
    @compile {:no_warn_undefined, :telemetry}

    @events [
      [:phoenix, :live_view, :render, :start],
      [:phoenix, :live_component, :update, :stop]
    ]

    @type render :: %{
            changed: [atom()],
            streams: %{
              atom() => %{
                inserts: non_neg_integer(),
                deletes: non_neg_integer(),
                reset?: boolean()
              }
            }
          }

    @doc "Runs `fun` and returns the renders of `view` (a `Phoenix.LiveViewTest.View` or pid) it caused."
    @spec capture_renders(%{pid: pid()} | pid(), (-> any())) :: [render()]
    def capture_renders(%{pid: pid}, fun), do: capture_renders(pid, fun)

    def capture_renders(pid, fun) when is_pid(pid) and is_function(fun, 0) do
      ref = make_ref()
      id = {__MODULE__, ref}

      :ok =
        :telemetry.attach_many(id, @events, &__MODULE__.handle_render/4, %{
          pid: pid,
          test: self(),
          ref: ref
        })

      try do
        fun.()
        # state-peek-ok: a sync barrier, no field is read
        _ = :sys.get_state(pid)
      after
        :telemetry.detach(id)
      end

      collect(ref, [])
    end

    # `sockets` are the components as `update/2` left them (`Phoenix.LiveView.Diff`, 1.2.18). Only
    # an update by the parent names them; any other one is followed by a render event of its own.
    @doc false
    def handle_render([_, :live_component | _], _measurements, metadata, config) do
      if self() == config.pid do
        for socket <- Map.get(metadata, :sockets, []),
            do: send(config.test, {config.ref, %{summarize(socket) | changed: []}})
      end
    end

    def handle_render(_event, _measurements, %{socket: socket}, %{pid: pid, test: test, ref: ref}) do
      if self() == pid, do: send(test, {ref, summarize(socket)})
    end

    defp collect(ref, acc) do
      receive do
        {^ref, render} -> collect(ref, [render | acc])
      after
        0 -> Enum.reverse(acc)
      end
    end

    @doc false
    def summarize(%{assigns: assigns}) do
      changed =
        case Map.get(assigns, :__changed__) do
          %{} = changed -> changed |> Map.keys() |> Enum.sort()
          _ -> []
        end

      streams =
        case Map.get(assigns, :streams) do
          %{} = streams ->
            for {name, %Phoenix.LiveView.LiveStream{} = s} <- streams,
                into: %{},
                do:
                  {name,
                   %{inserts: length(s.inserts), deletes: length(s.deletes), reset?: s.reset?}}

          _ ->
            %{}
        end

      %{changed: changed, streams: streams}
    end

    @doc "Union of the changed assign keys over all renders."
    @spec changed_keys([render()]) :: [atom()]
    def changed_keys(renders),
      do: renders |> Enum.flat_map(& &1.changed) |> Enum.uniq() |> Enum.sort()

    @doc """
    Summed stream operations over all renders, only for streams with any operation:
    `%{name => %{inserts: n, deletes: n, reset?: bool}}`.
    """
    @spec stream_ops([render()]) :: map()
    def stream_ops(renders) do
      renders
      |> Enum.flat_map(&Map.to_list(&1.streams))
      |> Enum.reduce(%{}, fn {name, op}, acc ->
        Map.update(acc, name, op, fn prev ->
          %{
            inserts: prev.inserts + op.inserts,
            deletes: prev.deletes + op.deletes,
            reset?: prev.reset? or op.reset?
          }
        end)
      end)
      |> Map.reject(fn {_name, op} -> op.inserts == 0 and op.deletes == 0 and not op.reset? end)
    end

    @doc """
    The external size in bytes of a LiveView's assigns (for a budget test: a view keeps
    derived values, never a whole log or history).
    """
    @spec socket_size(%{pid: pid()} | pid()) :: non_neg_integer()
    def socket_size(%{pid: pid}), do: socket_size(pid)

    def socket_size(pid) when is_pid(pid) do
      # state-peek-ok: the size budget has no public API; only the byte size is used
      %{socket: socket} = :sys.get_state(pid)
      :erlang.external_size(socket.assigns)
    end
  end
end
