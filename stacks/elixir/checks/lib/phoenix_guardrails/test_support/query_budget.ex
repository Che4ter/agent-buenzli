defmodule PhoenixGuardrails.QueryBudget do
  @moduledoc """
  Counts the Ecto queries a given process (a LiveView, a server) issues while a
  function runs, from the repo's query telemetry event (`[:my_app, :repo, :query]` by
  default), which Ecto emits in the process that runs the query.

      n = QueryBudget.count(view.pid, fn -> send(view.pid, {:item_changed, item}) end)
      assert n == 0, "a broadcast handler must not read the database"

  The event is, in order: the `:event` option, `config :phoenix_guardrails,
  :query_event`, or `[app, :repo, :query]` for the Mix project's `:app` (Ecto's
  default `telemetry_prefix` for `MyApp.Repo`).

  After `fun` it waits for `pid` with a `:sys.get_state/1` barrier (see
  `PhoenixGuardrails.LiveAssert` for the ordering caveat).

  Needs the `:telemetry` application (every Phoenix/Ecto project has it). Compiling the
  package without it is warning-free; calling `count/3` then fails with `UndefinedFunctionError`.
  """

  # `:telemetry` is an optional dependency of the package.
  @compile {:no_warn_undefined, :telemetry}

  @doc """
  Number of queries `pid` ran while `fun` ran; `{n, sources}` with `sources: true`.
  Options: `:event`, `:sources`.
  """
  @spec count(pid(), (-> any()), keyword()) ::
          non_neg_integer() | {non_neg_integer(), [String.t() | nil]}
  def count(pid, fun, opts \\ []) when is_pid(pid) and is_function(fun, 0) do
    ref = make_ref()
    id = {__MODULE__, ref}

    :ok =
      :telemetry.attach(id, event(opts), &__MODULE__.handle_query/4, %{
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

    sources = collect(ref, [])
    if opts[:sources], do: {length(sources), sources}, else: length(sources)
  end

  @doc "The telemetry event `count/3` listens to."
  @spec event(keyword()) :: [atom()]
  def event(opts \\ []) do
    opts[:event] || Application.get_env(:phoenix_guardrails, :query_event) || default_event()
  end

  defp default_event do
    app = if Code.ensure_loaded?(Mix.Project), do: Mix.Project.config()[:app]
    [app || :my_app, :repo, :query]
  end

  @doc false
  def handle_query(_event, _measurements, metadata, %{pid: pid, test: test, ref: ref}) do
    if self() == pid, do: send(test, {ref, Map.get(metadata, :source)})
  end

  defp collect(ref, acc) do
    receive do
      {^ref, source} -> collect(ref, [source | acc])
    after
      0 -> Enum.reverse(acc)
    end
  end
end
