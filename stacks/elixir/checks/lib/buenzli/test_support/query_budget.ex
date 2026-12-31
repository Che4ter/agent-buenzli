defmodule Buenzli.QueryBudget do
  @moduledoc """
  Counts the Ecto queries a given process (a LiveView, a server) issues while a
  function runs, from the repo's query telemetry event (`[:my_app, :repo, :query]` for
  `MyApp.Repo`), which Ecto emits in the process that runs the query. Ecto loads two or more
  preloads in tasks of its own while the process waits; these count for the process too. Queries
  of a task that the code starts itself (`start_async`, `Task.async`) do not: count them with
  the pid of the task.

      n = QueryBudget.count(view.pid, fn -> send(view.pid, {:item_changed, item}) end)
      assert n == 0, "a broadcast handler must not read the database"

  It listens to the `:event` option, else to `config :buenzli_elixir, :query_event`, else to the
  event of every running repo (`Ecto.Repo.all_running/0`).

  A 0 is only an answer when a query would have been counted. So `count/3` raises when it counted
  none and no running repo sends the event it listened to: a mistyped event, or a repo that is not
  started. For an event that no repo sends (the per-query `:telemetry_event` of Ecto), say
  `expect_none: true`.

  After `fun` it waits for `pid` with a `:sys.get_state/1` barrier (see
  `Buenzli.LiveAssert` for the ordering caveat).

  Needs the `:telemetry` application (every Phoenix/Ecto project has it). Compiling the
  package without it is warning-free; calling `count/3` then fails with `UndefinedFunctionError`.
  """

  # `:telemetry` and Ecto are optional: the package does not depend on them.
  @compile {:no_warn_undefined, [:telemetry, Ecto.Adapter, Ecto.Repo]}

  @doc """
  Number of queries `pid` ran while `fun` ran; `{n, sources}` with `sources: true`.
  Options: `:event`, `:sources`, `:expect_none` (see above).
  """
  @spec count(pid(), (-> any()), keyword()) ::
          non_neg_integer() | {non_neg_integer(), [String.t() | nil]}
  def count(pid, fun, opts \\ []) when is_pid(pid) and is_function(fun, 0) do
    ref = make_ref()
    id = {__MODULE__, ref}

    known = repo_events()
    events = events(opts, known)

    :ok =
      :telemetry.attach_many(id, events, &__MODULE__.handle_query/4, %{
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

    if sources == [] and not Enum.any?(events, &(&1 in known)) and !opts[:expect_none],
      do: raise(ArgumentError, unproven(events, known))

    if opts[:sources], do: {length(sources), sources}, else: length(sources)
  end

  defp events(opts, known) do
    case {opts[:event] || Application.get_env(:buenzli_elixir, :query_event), known} do
      {nil, []} -> [default_event()]
      {nil, known} -> known
      {event, _known} -> [event]
    end
  end

  # For a run without Ecto, or an adapter that does not say its event.
  defp default_event do
    app = if Code.ensure_loaded?(Mix.Project), do: Mix.Project.config()[:app]
    [app || :my_app, :repo, :query]
  end

  # The query event of every running repo, as the SQL adapters keep it (`telemetry:` of
  # `Ecto.Adapter.lookup_meta/1`, ecto_sql 3.15.0 `Ecto.Adapters.SQL.init/3`). It holds also for a
  # repo started with its own `telemetry_prefix:` or name, which the repo's config does not show.
  defp repo_events do
    if Code.ensure_loaded?(Ecto.Repo) do
      for repo <- Ecto.Repo.all_running(),
          %{telemetry: {_repo, _log, [_ | _] = event}} <- [meta(repo)],
          uniq: true,
          do: event
    else
      []
    end
  end

  # Another async test can stop its repo between the list and this lookup, which then raises.
  defp meta(repo) do
    Ecto.Adapter.lookup_meta(repo)
  rescue
    RuntimeError -> nil
  end

  defp unproven(events, known) do
    running =
      if known == [],
        do: "no running repo names its event (is the repo started in this test?)",
        else: "the running repos send #{Enum.map_join(known, ", ", &inspect/1)}"

    "Buenzli.QueryBudget counted no query and cannot tell whether it would have seen one: it " <>
      "listened to #{Enum.map_join(events, ", ", &inspect/1)}, and #{running}. Correct `event:` " <>
      "or `config :buenzli_elixir, :query_event` (without both it listens to every running " <>
      "repo), or say `expect_none: true` when the event is right."
  end

  @doc false
  def handle_query(_event, _measurements, metadata, %{pid: pid, test: test, ref: ref}) do
    if issued_by?(self(), Process.get(:"$callers", []), pid),
      do: send(test, {ref, Map.get(metadata, :source)})
  end

  # `pid` itself, or a preload task of it: its caller is in `Ecto.Repo.Preloader` and waits there
  # (ecto 3.15.0, `maybe_pmap/2`). A preload in a preload has such a task as its caller.
  defp issued_by?(pid, _callers, pid), do: true

  defp issued_by?(_process, [caller | _], pid) do
    with [current_stacktrace: stack, dictionary: dictionary] <-
           Process.info(caller, [:current_stacktrace, :dictionary]),
         true <- Enum.any?(stack, &(elem(&1, 0) == Ecto.Repo.Preloader)) do
      issued_by?(caller, Keyword.get(dictionary, :"$callers", []), pid)
    else
      _ -> false
    end
  end

  defp issued_by?(_process, _callers, _pid), do: false

  defp collect(ref, acc) do
    receive do
      {^ref, source} -> collect(ref, [source | acc])
    after
      0 -> Enum.reverse(acc)
    end
  end
end
