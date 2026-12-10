defmodule Buenzli.Credo.ControllerParamGuardsTest do
  use Credo.Test.Case

  alias Buenzli.Credo.ControllerParamGuards

  defp check(code), do: code |> to_source_file() |> run_check(ControllerParamGuards)

  test "flags an unguarded param, once" do
    [issue] =
      """
      defmodule SampleController do
        def show(conn, %{"id" => id}), do: render(conn, :show, id: id)
      end
      """
      |> check()

    assert issue.message =~ "`id`"
    refute issue.message =~ "fallback"
  end

  test "a guarded action needs no fallback clause (no match is a 400 ActionClauseError)" do
    """
    defmodule SampleController do
      def show(conn, %{"id" => id}) when is_binary(id), do: render(conn, :show, id: id)
    end
    """
    |> check()
    |> refute_issues()
  end

  test "accepts guards plus a bare fallback" do
    """
    defmodule SampleController do
      def show(conn, %{"id" => id, "page" => %{"n" => n}}) when is_binary(id) and is_binary(n),
        do: render(conn, :show, id: id)

      def show(conn, _params), do: send_resp(conn, 400, "")
    end
    """
    |> check()
    |> refute_issues()
  end

  test "ignores actions without string-keyed params and honours params-ok" do
    """
    defmodule SampleController do
      def index(conn, _params), do: conn
      def call(conn, opts), do: {conn, opts}

      # params-ok: the router constraint guarantees a binary token
      def create(conn, %{"token" => token}), do: {conn, token}
    end
    """
    |> check()
    |> refute_issues()
  end

  @tag :tmp_dir
  test "route path segments need no guard; a body param still does",
       %{tmp_dir: dir} do
    router = Path.join(dir, "router.ex")

    File.write!(router, """
      scope "/", MyAppWeb do
        get "/downloads/:token", DownloadController, :show
        post "/notes/:id/invites/guest", GuestInviteController, :create
      end
    """)

    """
    defmodule MyAppWeb.DownloadController do
      def show(conn, %{"token" => token}), do: send_file(conn, token)
    end
    """
    |> to_source_file()
    |> run_check(ControllerParamGuards, router: router)
    |> refute_issues()

    """
    defmodule MyAppWeb.GuestInviteController do
      def create(conn, %{"id" => id, "role" => role}), do: go(conn, id, role)
    end
    """
    |> to_source_file()
    |> run_check(ControllerParamGuards, router: router)
    |> assert_issue(fn issue ->
      assert issue.message =~ "`role`"
      refute issue.message =~ "`id`"
    end)
  end

  test "a sub-map bound by a map pattern needs no guard" do
    """
    defmodule SampleController do
      def create(conn, %{"join" => %{"code" => code} = params}) when is_binary(code),
        do: go(conn, code, params["role"])

      def create(conn, _params), do: redirect(conn, to: "/play")
    end
    """
    |> check()
    |> refute_issues()
  end
end
