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

  # {controller, action, param, exempt?}: a path segment of the action needs no guard.
  @routes [
    {"Paren", "show", "id", true},
    {"Multi", "show", "id", true},
    {"Match", "show", "id", true},
    {"Note", "show", "id", true},
    {"Note", "edit", "id", true},
    {"Note", "update", "id", true},
    {"Note", "delete", "id", true},
    {"Note", "index", "id", false},
    {"Note", "new", "id", false},
    {"Note", "create", "id", false},
    {"Tag", "show", "slug", true},
    {"Tag", "show", "id", false},
    {"Tag", "edit", "slug", false},
    {"Except", "edit", "id", true},
    {"Except", "show", "id", false},
    {"Account", "show", "id", false},
    {"User", "show", "id", true},
    {"Post", "index", "user_id", true},
    {"Post", "show", "user_id", true},
    {"Post", "show", "id", true},
    {"Sub", "index", "thing_id", true},
    {"Member", "index", "org_id", true},
    {"Tenants.Tenant", "index", "tenant", true},
    {"Admin.Deep.Aliased", "show", "id", true},
    {"Member", "index", "id", false},
    {"Splat", "show", "path", true},
    {"Interp", "show", "id", true},
    {"Prefix", "index", "org_id", true},
    {"Prefix", "show", "repo", true},
    {"Prefix", "show", "id", true},
    {"Prefix", "show", "org", false},
    {"PrefixWord", "index", "team", true},
    {"PrefixData", "index", "org_id", false},
    {"PrefixAgain", "index", "org_id", true},
    {"PrefixAgain", "show", "org_id", false},
    {"PrefixFn", "show", "org_id", false},
    {"Renamed", "show", "user_id", true},
    {"Renamed", "show", "users_id", false},
    {"InterpScope", "index", "org", true},
    {"InterpMember", "show", "id", true},
    {"InterpMember", "show", "kind", true},
    {"Key", "show", "id", true},
    {"Key", "index", "profile_id", false},
    {"Setting", "show", "site", true},
    {"Setting", "index", "site", false},
    {"Verb", "get", "get_id", true},
    {"Verb", "post", "post_id", true},
    {"Verb", "put", "put_id", true},
    {"Verb", "patch", "patch_id", true},
    {"Verb", "delete", "delete_id", true},
    {"Verb", "options", "options_id", true},
    {"Verb", "connect", "connect_id", true},
    {"Verb", "trace", "trace_id", true},
    {"Verb", "head", "head_id", true}
  ]

  @router ~S"""
  defmodule MyAppWeb.Router do
    use MyAppWeb, :router

    alias MyAppWeb.UserController, as: Users

    scope "/", MyAppWeb do
      get("/paren/:id", ParenController, :show)

      get "/multi/:id",
          MultiController,
          :show

      match :get, "/match/:id", MatchController, :show
      resources "/notes", NoteController
      resources("/tags", TagController, only: [:show], param: "slug")
      resources "/except", ExceptController, except: [:show]
      resources "/account", AccountController, singleton: true

      resources "/users", UserController do
        resources "/posts", PostController
      end

      resources "/things", XController, name: "thing" do
        get "/sub", SubController, :index
      end

      scope "/orgs/:org_id" do
        get "/members", MemberController, :index
      end

      scope path: "/t/:tenant", alias: Tenants do
        get "/", TenantController, :index
      end

      scope "/a", Admin do
        get "/:id", Deep.AliasedController, :show
      end

      get "/splat/*path", SplatController, :show
      get "#{@api}/x/:id", InterpController, :show

      for prefix <- ["/", "/orgs/:org_id", "/repos/:repo"] do
        scope prefix do
          get "/", PrefixController, :index
          get "/prefixed/:id", PrefixController, :show
        end

        for prefix <- prefixes() do
          scope prefix, do: get("/", PrefixDataController, :index)
        end
      end

      for prefix <- ~w(/ /teams/:team), do: get(prefix, PrefixWordController, :index)

      for prefix <- ["/orgs/:org_id"] do
        get prefix, PrefixAgainController, :index
        prefix = path(prefix)
        get prefix, PrefixAgainController, :show
        Enum.each(paths(), fn prefix -> get prefix, PrefixFnController, :index end)
      end

      for prefix <- ["/orgs/:org_id"] do
        Enum.each(paths(), fn prefix -> get prefix, PrefixFnController, :show end)
      end

      resources "/renamed", Users, only: [] do
        resources "/posts", RenamedController
      end

      scope "#{@api}/:org" do
        get "/", InterpScopeController, :index
      end

      resources "#{@api}/:kind/items", InterpMemberController, only: [:show]

      resources "/profile", ProfileController, singleton: true do
        resources "/keys", KeyController
      end

      scope "/sites/:site" do
        resources "/settings", SettingController, singleton: true
      end

      get "/v/:get_id", VerbController, :get
      post "/v/:post_id", VerbController, :post
      put "/v/:put_id", VerbController, :put
      patch "/v/:patch_id", VerbController, :patch
      delete "/v/:delete_id", VerbController, :delete
      options "/v/:options_id", VerbController, :options
      connect "/v/:connect_id", VerbController, :connect
      trace "/v/:trace_id", VerbController, :trace
      head "/v/:head_id", VerbController, :head
    end
  end
  """

  defp action(controller, action, param) do
    """
    defmodule MyAppWeb.#{controller}Controller do
      def #{action}(conn, %{"#{param}" => value}), do: go(conn, value)
    end
    """
    |> to_source_file()
  end

  @tag :tmp_dir
  test "every route form of the router exempts its path segments, and only those",
       %{tmp_dir: dir} do
    router = Path.join(dir, "router.ex")
    File.write!(router, @router)

    wrong =
      for {controller, action, param, exempt?} <- @routes,
          issues =
            run_check(action(controller, action, param), ControllerParamGuards, router: router),
          issues == [] != exempt?,
          do: {controller, action, param}

    assert wrong == []
  end

  @names_router ~S"""
  defmodule MyAppWeb.Router do
    use MyAppWeb, :router

    alias MyAppWeb.Api
    alias MyAppWeb.Full.ImportedController

    scope "/", MyAppWeb do
      get "/members/:id", UserController, :show

      scope "/admin", Admin do
        get "/members/:uid", UserController, :show

        scope "/deep", Deep do
          get "/:id", NestedController, :show
        end

        scope "/plain" do
          get "/:id", PlainController, :show
        end

        scope "/nil", nil do
          get "/:id", NilController, :show
        end

        get "/flat/:id", MyAppWeb.FlatController, :show, alias: false
        match :get, "/flat2/:id", MyAppWeb.FlatMatchController, :show, alias: false

        scope "/reset", alias: false do
          get "/:id", MyAppWeb.ResetController, :show
        end

        scope "/reset2", false do
          get "/:id", MyAppWeb.ResetPositionalController, :show
        end
      end

      scope "/kw", alias: Kw, as: :kw do
        get "/:id", KwController, :show
      end

      scope "/four", Four, as: :four do
        get "/:id", FourController, :show
      end

      scope "/as", as: :x do
        get "/:id", AsController, :show
      end

      scope path: "/opts/:id", alias: Opts do
        get "/", OptsController, :show
      end

      resources "/parents", ParentController, alias: Sub do
        get "/child", ChildController, :show
      end

      resources "/roots", RootController, alias: false do
        get "/child", MyAppWeb.RootChildController, :show
      end

      live_session :default do
        get "/live/:id", SessionController, :show
      end

      if Mix.env() == :dev do
        get "/dev/:id", DevController, :show
      end

      unless Mix.env() == :prod do
        get "/unless/:id", UnlessController, :show
      end

      for _ <- [1] do
        get "/for/:id", ForController, :show
      end

      case Mix.env() do
        _ -> get "/case/:id", CaseController, :show
      end

      cond do
        true -> get "/cond/:id", CondController, :show
      end

      with :dev <- Mix.env() do
        get "/with/:id", WithController, :show
      end

      scope "/empty", [] do
        get "/:id", EmptyOptsController, :show
      end

      get "/nilalias/:id", MyAppWeb.NilAliasController, :show, alias: nil
      get "/exroute/:id", Elixir.ExRouteController, :show
    end

    scope "/a" do
      alias MyAppWeb.A.PageController
      get "/x/:aid", PageController, :show
    end

    scope "/b", MyAppWeb do
      get "/y/:id", PageController, :show
    end

    scope "/exscope", Elixir.MyAppWeb do
      get "/:id", ExScopeController, :show
    end

    scope "/api", Api do
      get "/:id", ApiController, :show
    end

    scope "/imported" do
      get "/:id", ImportedController, :show
    end
  end
  """

  # {module, param, exempt?}: the router's full name of the controller decides.
  @names [
    {"MyAppWeb.UserController", "id", true},
    {"MyAppWeb.UserController", "uid", false},
    {"MyAppWeb.Admin.UserController", "uid", true},
    {"MyAppWeb.Admin.UserController", "id", false},
    {"Other.UserController", "id", false},
    {"MyAppWeb.Admin.Deep.NestedController", "id", true},
    {"MyAppWeb.Admin.NestedController", "id", false},
    {"MyAppWeb.Admin.PlainController", "id", true},
    {"MyAppWeb.Admin.NilController", "id", true},
    {"MyAppWeb.FlatController", "id", true},
    {"MyAppWeb.Admin.FlatController", "id", false},
    {"MyAppWeb.FlatMatchController", "id", true},
    {"MyAppWeb.ResetController", "id", true},
    {"MyAppWeb.Admin.ResetController", "id", false},
    {"MyAppWeb.ResetPositionalController", "id", true},
    {"MyAppWeb.Admin.ResetPositionalController", "id", false},
    {"MyAppWeb.Kw.KwController", "id", true},
    {"MyAppWeb.KwController", "id", false},
    {"MyAppWeb.Four.FourController", "id", true},
    {"MyAppWeb.FourController", "id", false},
    {"MyAppWeb.AsController", "id", true},
    {"MyAppWeb.Opts.OptsController", "id", true},
    {"MyAppWeb.OptsController", "id", false},
    {"MyAppWeb.ParentController", "id", true},
    {"MyAppWeb.Sub.ChildController", "parent_id", true},
    {"MyAppWeb.ChildController", "parent_id", false},
    {"MyAppWeb.RootController", "id", true},
    {"MyAppWeb.RootChildController", "root_id", true},
    {"MyAppWeb.SessionController", "id", true},
    {"Other.SessionController", "id", false},
    {"MyAppWeb.DevController", "id", true},
    {"Other.DevController", "id", false},
    {"MyAppWeb.Api.ApiController", "id", true},
    {"Api.ApiController", "id", false},
    {"MyAppWeb.Full.ImportedController", "id", true},
    {"MyAppWeb.ImportedController", "id", false},
    {"Other.ParentController", "id", false},
    {"Other.UnlessController", "id", false},
    {"Other.ForController", "id", false},
    {"Other.CaseController", "id", false},
    {"Other.CondController", "id", false},
    {"Other.WithController", "id", false},
    {"MyAppWeb.EmptyOptsController", "id", true},
    {"Other.EmptyOptsController", "id", false},
    {"MyAppWeb.NilAliasController", "id", true},
    {"MyAppWeb.A.PageController", "aid", true},
    {"MyAppWeb.PageController", "id", true},
    {"MyAppWeb.ExScopeController", "id", true},
    {"Elixir.MyAppWeb.ExScopeController", "id", true},
    {"MyAppWeb.ExRouteController", "id", true}
  ]

  # Routes whose full name the router file does not say: matched by the last name.
  @macro_router ~S"""
  defmodule MyAppWeb.Router do
    use MyAppWeb, :router

    scope "/", MyAppWeb do
      localized do
        get "/local/:id", LocalController, :show
      end

      MyMacros.tenant "x" do
        get "/remote/:id", RemoteController, :show
      end

      scope "/attr", @web do
        get "/:id", AttrController, :show

        scope "/inner", Inner do
          get "/:id", InnerController, :show
        end
      end

      scope "/var", opts do
        get "/:id", VarController, :show
      end

      scope @opts do
        get "/only/:id", OnlyOptsController, :show
      end

      scope "/kwattr", alias: @web do
        get "/:id", KwAttrController, :show
      end

      scope @path, as: :x do
        get "/:id", PathAttrController, :show
      end

      get "/flag/:id", FlagController, :show, alias: @flag
      get "/dyn/:id", unquote(ns).DynController, :show

      scope "/dynscope", unquote(ns).Web do
        get "/:id", DynScopeController, :show
      end

      resources "/opaque", @ctrl do
        get "/child/:id", OpaqueChildController, :show
      end
    end

    defmacro shared_routes do
      quote do
        get "/shared/:id", SharedController, :show
      end
    end
  end
  """

  @macro_names [
    {"Any.LocalController", "id", true},
    {"Any.RemoteController", "id", true},
    {"Any.AttrController", "id", true},
    {"Any.InnerController", "id", true},
    {"Any.VarController", "id", true},
    {"Any.OnlyOptsController", "id", true},
    {"Any.KwAttrController", "id", true},
    {"MyAppWeb.PathAttrController", "id", true},
    {"Any.PathAttrController", "id", false},
    {"Any.FlagController", "id", true},
    {"Any.SharedController", "id", true},
    {"Any.DynController", "id", true},
    {"Any.DynScopeController", "id", true},
    {"Any.OpaqueChildController", "id", true},
    {"Any.OtherController", "id", false}
  ]

  defp wrong_names(dir, router_source, table) do
    router = Path.join(dir, "router.ex")
    File.write!(router, router_source)

    for {module, param, exempt?} <- table,
        source =
          to_source_file("""
          defmodule #{module} do
            def show(conn, %{"#{param}" => value}), do: go(conn, value)
          end
          """),
        issues = run_check(source, ControllerParamGuards, router: router),
        issues == [] != exempt?,
        do: {module, param}
  end

  @tag :tmp_dir
  test "a route exempts the controller of its full module name only", %{tmp_dir: dir} do
    assert wrong_names(dir, @names_router, @names) == []
  end

  @tag :tmp_dir
  test "a route whose full name the file does not say matches by the last name",
       %{tmp_dir: dir} do
    assert wrong_names(dir, @macro_router, @macro_names) == []
  end

  @tag :tmp_dir
  test "a module inside an `if` has no route exemption", %{tmp_dir: dir} do
    router = Path.join(dir, "router.ex")
    File.write!(router, ~s|get "/x/:id", MyAppWeb.PairController, :show\n|)

    """
    if Code.ensure_loaded?(Gone) do
      defmodule MyAppWeb.PairController do
        def show(conn, %{"id" => id}), do: go(conn, id)
      end
    end
    """
    |> to_source_file()
    |> run_check(ControllerParamGuards, router: router)
    |> assert_issue()
  end

  @tag :tmp_dir
  test "a router edited in the same VM is read again", %{tmp_dir: dir} do
    router = Path.join(dir, "router.ex")
    source = action("Edited", "show", "id")
    File.write!(router, ~s|get "/x", MyAppWeb.EditedController, :show\n|)
    assert [_] = run_check(source, ControllerParamGuards, router: router)

    File.write!(router, ~s|get "/x/:id", MyAppWeb.EditedController, :show\n|)
    assert run_check(source, ControllerParamGuards, router: router) == []
  end

  @tag :tmp_dir
  test "a router that cannot be read or parsed exempts nothing and is named once a run",
       %{tmp_dir: dir} do
    broken = Path.join(dir, "broken.ex")
    File.write!(broken, ~s|get "/x/:id", GoneController, :show\nscope do\n|)
    latin1 = Path.join(dir, "latin1.ex")
    File.write!(latin1, ~s|get "/x/:id", GoneController, :show\n# | <> <<0xE9, ?\n>>)

    for {router, what} <- [
          {Path.join(dir, "missing.ex"), "cannot be read"},
          {broken, "does not parse"},
          {latin1, "does not parse"}
        ] do
      files = [action("Gone", "show", "id"), action("Other", "show", "id")]
      issues = run_check(files, ControllerParamGuards, router: router)

      assert [notice] = Enum.filter(issues, &(&1.message =~ "router"))
      assert notice.message =~ router
      assert notice.message =~ what
      assert length(issues) == 3
    end
  end

  for pattern <- [
        ~S|%{"file" => %Plug.Upload{} = f}|,
        ~S|%{"file" => %Plug.Upload{filename: f}}|,
        ~S|%{"code" => "abc-" <> f}|,
        ~S|%{"code" => <<_::binary-size(3), f::binary>>}|,
        ~S/%{"ids" => [_ | _] = f}/,
        ~S|%{"code" => "x" = f}|
      ] do
    test "a value whose type the pattern fixes needs no guard: #{pattern}" do
      "defmodule SampleController do\n  def create(conn, #{unquote(pattern)}), do: {conn, f}\nend\n"
      |> check()
      |> refute_issues()
    end
  end

  test "what lies inside a list or a map still needs one" do
    for pattern <- [~S|%{"ids" => [f]}|, ~S|%{"a" => %{"b" => f} = _a}|, ~S|%{"a" => f = _g}|] do
      "defmodule SampleController do\n  def create(conn, #{pattern}), do: {conn, f}\nend\n"
      |> check()
      |> assert_issue()
    end
  end

  @tag :tmp_dir
  test "each module of a file has its own routes", %{tmp_dir: dir} do
    router = Path.join(dir, "router.ex")

    File.write!(
      router,
      ~s|get "/a/:id", AController, :show\nget "/b/:slug", BController, :show\n|
    )

    module = fn name, key ->
      "defmodule #{name}Controller do\n  def show(conn, %{\"#{key}\" => v}), do: {conn, v}\nend\n"
    end

    issues = fn code ->
      code |> to_source_file() |> run_check(ControllerParamGuards, router: router)
    end

    assert issues.(module.("A", "id") <> module.("B", "slug")) == []

    assert issues.(
             module.("Helper", "x")
             |> String.replace("show(conn", "h(c")
             |> Kernel.<>(module.("A", "id"))
           )
           |> length() == 1

    assert [_, _] = issues.(module.("A", "slug") <> module.("B", "id"))
  end
end
