defmodule Buenzli.Credo.FollowedNamesTest do
  # Every check that follows a value through a name gets the same questions: is the name bound
  # again, by a pattern too, and does it stand for something else in an `fn`.
  use Credo.Test.Case

  alias Buenzli.Credo

  @case_result "case result do\n{:ok, _} -> 1\n{:error, _} -> 2\nend"
  @reset "stream(socket, :items, [item | items], reset: true)"

  @raised "try do\nrun(x)\nrescue\ne ->\nlog(e)\n"
  @log_raised ~S|Logger.error("#{e}")|
  @atom "case run(x) do\n{:error, reason} when is_atom(reason) ->\n"
  @log "Logger.error(inspect(reason))"
  @flash ~S|put_flash(socket, :error, "Failed: #{inspect(reason)}")|

  @checks %{
    Credo.NoStatePeek => {"a(pid, other)", []},
    Credo.SwallowedChangesetError =>
      {~s|handle_event("save", params, socket)|, [placeholders: :allow]},
    Credo.StreamResetPlacement => {"add(socket, item)", []},
    Credo.UnboundedIdParse => {~s|a(%{"id" => raw_id}, limit)|, []},
    Credo.IndexFromParams => {~s|handle_event("pick", %{"index" => index}, socket)|, []},
    Credo.NoFunctionInAssigns => {"a(socket, id)", []},
    Credo.UnsafeApi => {"a(conn, url, other)", []},
    Credo.NoAliveAssert => {"a(pid, other)", []},
    Credo.NoRawErrorInLogger => {"a(x, other)", [error_reasons: true]},
    Credo.NoRawErrorNearLogger => {"a(x, other)", []},
    Credo.NoRawErrorInFlash => {"a(x, socket)", []}
  }

  @reported [
    {Credo.NoStatePeek, "state = :sys.get_state(pid)\nstate.x"},
    {Credo.NoStatePeek, "state = :sys.get_state(pid)\nkept = state\nkept.x"},
    {Credo.NoStatePeek, "state = load(other)\nstate = :sys.get_state(pid)\nstate.x"},
    {Credo.SwallowedChangesetError, "result = Projects.update_project(params)\n" <> @case_result},
    {Credo.SwallowedChangesetError,
     "result = Projects.update_project(params)\nresult = tap(result, &log/1)\n" <> @case_result},
    {Credo.SwallowedChangesetError,
     "result = Projects.update_project(params)\nkept = if params, do: result, else: :none\nresult = kept\n" <>
       @case_result},
    {Credo.SwallowedChangesetError,
     "result = Projects.update_project(params)\n" <>
       "result = case ping(socket) do\n{:ok, _} -> result\n{:error, _} -> {:error, :ping}\nend\n" <>
       @case_result},
    {Credo.StreamResetPlacement, "items = socket.assigns.items\n" <> @reset},
    {Credo.UnboundedIdParse, "id = String.to_integer(raw_id)\nget(id)"},
    {Credo.UnboundedIdParse,
     "id = String.to_integer(raw_id)\nget(id)\nid = limit\nif id < 10, do: 1"},
    {Credo.UnboundedIdParse,
     "id = String.to_integer(raw_id)\nEnum.filter(limit, fn id -> id < 10 end)\nget(id)"},
    {Credo.IndexFromParams, "i = String.to_integer(index)\nEnum.at(socket.assigns.items, i)"},
    {Credo.NoFunctionInAssigns, "assign(socket, :f, fn x -> x + id end)"},
    {Credo.NoFunctionInAssigns, "assign(socket, :f, fn x ->\ny = id + x\nid = 1\ny + id\nend)"},
    {Credo.UnsafeApi, "Req.get(url)"},
    {Credo.UnsafeApi, "url = \"https://example.com/a\"\nlog(url)\nurl = other\nReq.get(url)"},
    {Credo.NoAliveAssert, "up = Process.alive?(pid)\nassert up"},
    {Credo.NoAliveAssert, "up = Process.alive?(pid)\nlog(other)\nassert up"},
    {Credo.NoRawErrorInLogger, @atom <> "log(reason)\nreason = fetch(x)\n" <> @log <> "\nend"},
    {Credo.NoRawErrorInLogger,
     @atom <> "log(reason)\n{:ok, reason} = fetch(x)\n" <> @log <> "\nend"},
    {Credo.NoRawErrorInFlash, @atom <> "log(reason)\nreason = fetch(x)\n" <> @flash <> "\nend"},
    {Credo.NoRawErrorNearLogger, @raised <> @log_raised <> "\nend"},
    # what an `fn` gets may be the error
    {Credo.NoRawErrorNearLogger,
     @raised <> "Enum.each(wrap(e), fn e -> " <> @log_raised <> " end)\nend"}
  ]

  @silent [
    {Credo.NoStatePeek, "state = :sys.get_state(pid)\nstate = load(other)\nstate.x"},
    {Credo.NoStatePeek, "state = :sys.get_state(pid)\n{:ok, state} = load(other)\nstate.x"},
    {Credo.NoStatePeek, "state = load(other)\nstate.x\nstate = :sys.get_state(pid)\nstate"},
    {Credo.NoStatePeek,
     "state = :sys.get_state(pid)\nEnum.map(other, fn state -> state.x end)\nstate"},
    {Credo.SwallowedChangesetError,
     "result = Projects.update_project(params)\nlog(result)\nresult = check(params)\n" <>
       @case_result},
    {Credo.SwallowedChangesetError,
     "result = Projects.update_project(params)\nlog(result)\n{result, _n} = check(params)\n" <>
       @case_result},
    {Credo.SwallowedChangesetError,
     "result = check(params)\nx = " <>
       @case_result <> "\nresult = Projects.update_project(params)\n{x, result}"},
    {Credo.SwallowedChangesetError,
     "result = Projects.update_project(params)\nEnum.map(params, fn result ->\n" <>
       @case_result <> "\nend)\nresult"},
    {Credo.StreamResetPlacement,
     "items = socket.assigns.items\nlog(items)\nitems = fresh(item)\n" <> @reset},
    {Credo.StreamResetPlacement,
     "items = socket.assigns.items\nlog(items)\n{:ok, items} = fresh(item)\n" <> @reset},
    {Credo.StreamResetPlacement,
     "items = socket.assigns.items\nlog(items)\nwith_rows(fn items ->\n" <> @reset <> "\nend)"},
    {Credo.IndexFromParams,
     "i = String.to_integer(index)\nlog(i)\n{:ok, i} = first(socket)\nEnum.at(socket.assigns.items, i)"},
    {Credo.IndexFromParams,
     "i = String.to_integer(index)\nEnum.map([0], fn i -> Enum.at(socket.assigns.items, i) end)\ni"},
    {Credo.SwallowedChangesetError,
     "result = Projects.update_project(params)\nresult = check(result)\n" <> @case_result},
    {Credo.SwallowedChangesetError,
     "result = Projects.update_project(params)\nhandled = case result do\n" <>
       "{:error, %Ecto.Changeset{} = cs} -> {:error, translate(cs)}\n{:ok, _} -> result\nend\n" <>
       "case handled do\n{:ok, _} -> 1\n{:error, msg} -> put_flash(socket, :error, msg)\nend"},
    {Credo.SwallowedChangesetError,
     "result = Projects.update_project(params)\nkept = result\nhandled = case kept do\n" <>
       "{:error, %Ecto.Changeset{} = cs} -> {:error, translate(cs)}\n{:ok, _} -> result\nend\n" <>
       "case handled do\n{:ok, _} -> 1\n{:error, msg} -> put_flash(socket, :error, msg)\nend"},
    {Credo.NoFunctionInAssigns, "assign(socket, :f, fn x ->\nid = 1\nx + id\nend)"},
    {Credo.NoFunctionInAssigns, "assign(socket, :f, fn x -> to_string(x) end)"},
    {Credo.NoFunctionInAssigns,
     "assign(socket, :f, fn <<n::8, x::binary-size(n), _::bitstring>> -> x end)"},
    {Credo.UnboundedIdParse, "id = String.to_integer(raw_id)\nif id < 10, do: get(id)"},
    {Credo.UnsafeApi, "url = other\nlog(url)\nurl = \"https://example.com/a\"\nReq.get(url)"},
    {Credo.NoAliveAssert, "up = Process.alive?(pid)\nlog(up)\nup = ready?(other)\nassert up"},
    {Credo.NoRawErrorInLogger, @atom <> @log <> "\nreason = fetch(x)\nreason\nend"},
    {Credo.NoRawErrorInFlash, @atom <> @flash <> "\nend"},
    {Credo.NoRawErrorNearLogger, @raised <> "e = :known\n" <> @log_raised <> "\nend"},
    {Credo.NoRawErrorNearLogger, @raised <> "{:ok, e} = known(x)\n" <> @log_raised <> "\nend"}
  ]

  for {{check, body}, n} <- Enum.with_index(@reported) do
    test "#{n}: #{inspect(check)} reports #{inspect(body)}" do
      assert [_ | _] = issues(unquote(check), unquote(body))
      assert [_ | _] = quoted_issues(unquote(check), unquote(body))
    end
  end

  for {{check, body}, n} <- Enum.with_index(@silent) do
    test "#{n}: #{inspect(check)} accepts #{inspect(body)}" do
      assert issues(unquote(check), unquote(body)) == []
      assert quoted_issues(unquote(check), unquote(body)) == []
    end
  end

  @tag timeout: 10_000
  test "a name bound again many times is followed once each time" do
    step = "params = case other do\nnil -> params\n1 -> params\nv -> put(params, v)\nend\n"

    body =
      "other = params\n" <> String.duplicate(step, 40) <> "case params do\n{:error, _} -> 1\nend"

    assert issues(Credo.SwallowedChangesetError, body) == []
  end

  # Names in quoted code can go in a circle only where nothing tells their bindings apart.
  for body <- [
        "reason = reason",
        "reason = other\nother = reason",
        "reason = unquote(reason)\nother = reason\nreason = other"
      ],
      check <- [Credo.NoRawErrorInLogger, Credo.NoRawErrorNearLogger] do
    @tag timeout: 10_000
    test "#{inspect(check)} comes to an end on #{inspect(body)} in quoted code" do
      for params <- [[], [error_reasons: true]] do
        code = quoted_module("go(reason, other)", unquote(body) <> "\n" <> @log)
        params = if unquote(check) == Credo.NoRawErrorInLogger, do: params, else: []
        assert is_list(run(code, unquote(check), params))
      end
    end
  end

  # Code that builds code holds such lists.
  for {check, {_head, params}} <- @checks do
    test "#{inspect(check)} reads a list that only starts as options do" do
      code = """
      defmodule Sample do
        def form(cs), do: to_form(cs)
        defmacro wrap(block), do: {:if, [], [true, [{:do, block}, nil]]}
        def a(x), do: [{:do, x}, :other]
        def b(x), do: f([{:do, x}, {:a, :b, :c}, {"else", x}])
      end
      """

      assert run(code, unquote(check), unquote(params)) == []
    end
  end

  defp issues(check, body) do
    {head, params} = Map.fetch!(@checks, check)

    run(
      """
      defmodule Sample do
        alias MyApp.Projects
        def form(cs), do: to_form(cs)

        def #{head} do
          #{body}
        end
      end
      """,
      check,
      params
    )
  end

  defp quoted_issues(check, body) do
    {head, params} = Map.fetch!(@checks, check)
    run(quoted_module(head, body), check, params)
  end

  defp quoted_module(head, body) do
    """
    defmodule Sample do
      alias MyApp.Projects

      defmacro __using__(_opts) do
        quote do
          def form(cs), do: to_form(cs)

          def #{head} do
            #{body}
          end
        end
      end
    end
    """
  end

  defp run(code, check, params),
    do: code |> to_source_file() |> run_check(check, params) |> List.wrap()
end
