defmodule Buenzli.Credo.SwallowedChangesetErrorTest do
  use Credo.Test.Case

  alias Buenzli.Credo.Common.ProjectIndex
  alias Buenzli.Credo.OneWritePerEvent
  alias Buenzli.Credo.SwallowedChangesetError
  alias Credo.Execution
  alias Credo.Execution.ExecutionIssues

  defp check(code),
    do: code |> to_source_file() |> run_check(SwallowedChangesetError, placeholders: :allow)

  test "flags {:error, _} on a write in a module with a form" do
    """
    defmodule Sample do
      alias MyApp.Projects

      def mount(_, _, socket), do: {:ok, assign(socket, :form, to_form(%{}))}

      def handle_event("save", params, socket) do
        case Projects.update_project(socket.assigns.project, params) do
          {:ok, _} -> {:noreply, socket}
          {:error, _reason} -> {:noreply, put_flash(socket, :error, "Check the values.")}
        end
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 7 end)
  end

  test "flags a with step that writes and an else without a changeset clause" do
    """
    defmodule Sample do
      alias MyApp.Projects
      def form(cs), do: to_form(cs)

      def handle_event("save", params, socket) do
        with {:ok, s} <- Projects.create_project(params) do
          {:ok, s}
        else
          {:error, reason} -> {:error, reason}
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "accepts an explicit changeset clause, a module without a form, and a marker" do
    """
    defmodule Sample do
      alias MyApp.Projects
      alias Ecto.Changeset
      def form(cs), do: to_form(cs)

      def handle_event("save", params, _socket) do
        case Projects.update_project(params) do
          {:ok, s} -> s
          {:error, %Changeset{} = cs} -> form(cs)
          {:error, _other} -> :error
        end
      end

      def handle_event("submit", params, _socket) do
        # changeset-ok: delete_link returns :not_found only
        case Projects.delete_link(params) do
          {:ok, s} -> s
          {:error, _} -> :error
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "accepts a changeset variable handed to to_form, and writes outside handle_event" do
    """
    defmodule Sample do
      alias MyApp.Accounts

      def mount(%{"token" => token}, _session, socket) do
        case Accounts.update_email(token) do
          {:ok, _} -> {:ok, socket}
          {:error, _} -> {:ok, socket}
        end
      end

      def handle_event("save", params, socket) do
        case Accounts.update_profile(params) do
          {:ok, _} -> {:noreply, socket}
          {:error, changeset} -> {:noreply, assign(socket, :form, to_form(changeset))}
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a toggle or delete button is not a form submit; a phx-submit event is" do
    ~S'''
    defmodule Sample do
      alias MyApp.Projects
      def form(cs), do: to_form(cs)

      def render(assigns), do: ~H'<.form for={@form} phx-submit="rename"></.form>'

      def handle_event("toggle_starter", %{"key" => key}, socket) do
        with {:ok, _} <- Projects.update_item(key, %{starter: true}) do
          {:noreply, socket}
        else
          {:error, _reason} -> {:noreply, socket}
        end
      end

      def handle_event("rename", params, socket) do
        case Projects.update_item(params) do
          {:ok, _} -> {:noreply, socket}
          {:error, _reason} -> {:noreply, socket}
        end
      end
    end
    '''
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 16 end)
  end

  test "a write bound to a variable (result = case ... end; case result) is followed" do
    """
    defmodule Sample do
      alias MyApp.Catalog

      def render(assigns), do: ~H"<form phx-submit='save'></form>"

      def handle_event("save", params, socket) do
        result =
          case socket.assigns.page do
            nil -> Catalog.create_notes_page(socket.assigns.scope, params)
            page -> Catalog.update_notes_page(socket.assigns.scope, page, params)
          end

        case result do
          {:ok, _page} -> {:noreply, socket}
          {:error, _} -> {:noreply, put_flash(socket, :error, "No.")}
        end
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 13 end)
  end

  test "a variable bound to a non-write is not a write" do
    """
    defmodule Sample do
      def render(assigns), do: ~H"<form phx-submit='save'></form>"

      def handle_event("save", params, socket) do
        result = validate(params)

        case result do
          {:ok, _} -> {:noreply, socket}
          {:error, _} -> {:noreply, socket}
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a write through a pluggable store counts" do
    """
    defmodule Sample do
      def form(cs), do: to_form(cs)

      def handle_event("save", params, socket) do
        a = socket.assigns

        with {:ok, _slide} <- a.store.save(a.scope, a.slide, params, %{}) do
          {:noreply, socket}
        else
          {:error, _reason} -> {:noreply, socket}
        end
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.trigger == "store.save" end)
  end

  describe "helpers, depth and the widened gate" do
    test "a bare {:error, _} in a local helper two calls below the submit is flagged" do
      """
      defmodule Sample do
        alias MyApp.Catalog

        def handle_event("save", params, socket), do: {:noreply, write(socket, params)}

        defp write(socket, params), do: do_write(socket, params)

        defp do_write(socket, params) do
          case Catalog.update_x(socket.assigns.x, params) do
            {:ok, _} -> socket
            {:error, _} -> put_flash(socket, :error, "no")
          end
        end

        def form(cs), do: to_form(cs)
      end
      """
      |> check()
      |> assert_issue(fn issue -> assert issue.line_no == 9 end)
    end

    test "a helper that passes the changeset to to_form is clean" do
      """
      defmodule Sample do
        alias MyApp.Catalog

        def handle_event("save", params, socket), do: {:noreply, write(socket, params)}

        defp write(socket, params) do
          case Catalog.update_x(socket.assigns.x, params) do
            {:ok, _} -> socket
            {:error, cs} -> assign(socket, :form, to_form(cs, action: :validate))
          end
        end
      end
      """
      |> check()
      |> refute_issues()
    end

    test "depth: 1 does not follow the helper" do
      """
      defmodule Sample do
        alias MyApp.Catalog

        def handle_event("save", params, socket), do: {:noreply, write(socket, params)}

        defp write(socket, params), do: do_write(socket, params)

        defp do_write(socket, params) do
          case Catalog.update_x(socket.assigns.x, params) do
            {:ok, _} -> socket
            {:error, _} -> put_flash(socket, :error, "no")
          end
        end

        def form(cs), do: to_form(cs)
      end
      """
      |> to_source_file()
      |> run_check(SwallowedChangesetError, placeholders: :allow, depth: 1)
      |> refute_issues()
    end

    test "a module without to_form but with a phx-submit whose save helper has a bare {:error, _} is flagged" do
      ~S'''
      defmodule Sample do
        alias MyApp.Catalog

        def render(assigns), do: ~H"<form phx-submit='rename'></form>"

        def handle_event("rename", params, socket), do: {:noreply, save(socket, params)}

        defp save(socket, params) do
          case Catalog.update_x(socket.assigns.x, params) do
            {:ok, _} -> socket
            {:error, _} -> put_flash(socket, :error, "no")
          end
        end
      end
      '''
      |> check()
      |> assert_issue(fn issue -> assert issue.line_no == 9 end)
    end

    test "a module without to_form but with a raw <form> whose save helper has a bare {:error, _} is flagged" do
      ~S'''
      defmodule Sample do
        alias MyApp.Catalog

        def render(assigns), do: ~H"<form id='f'></form>"

        def handle_event("save", params, socket) do
          case Catalog.update_x(socket.assigns.x, params) do
            {:ok, _} -> {:noreply, socket}
            {:error, _} -> {:noreply, put_flash(socket, :error, "no")}
          end
        end
      end
      '''
      |> check()
      |> assert_issue(fn issue -> assert issue.line_no == 7 end)
    end

    test "an event named save_role with no phx-submit in the file is a submit" do
      ~S'''
      defmodule Sample do
        alias MyApp.Catalog

        def render(assigns), do: ~H"<form id='f'></form>"

        def handle_event("save_role", params, socket) do
          case Catalog.update_role(params) do
            {:ok, _} -> {:noreply, socket}
            {:error, _} -> {:noreply, socket}
          end
        end
      end
      '''
      |> check()
      |> assert_issue(fn issue -> assert issue.line_no == 7 end)
    end

    test "a module with none of to_form, phx-submit or <form is not checked" do
      """
      defmodule Sample do
        alias MyApp.Catalog

        def handle_event("save", params, socket) do
          case Catalog.update_x(params) do
            {:ok, _} -> {:noreply, socket}
            {:error, _} -> {:noreply, socket}
          end
        end
      end
      """
      |> check()
      |> refute_issues()
    end
  end

  test "the write prefix defaults of the checks agree" do
    assert SwallowedChangesetError.param_defaults()[:write_prefixes] ==
             OneWritePerEvent.param_defaults()[:write_prefixes]
  end

  describe "stale_calls (opt-in)" do
    test "is not judged on the caller of a transaction: a wrapper sits inside it" do
      """
      defmodule Sample do
        alias MyApp.Projects
        alias MyApp.Repo

        def form(cs), do: to_form(cs)

        def handle_event("save", params, socket) do
          case Repo.transaction(fn ->
                 case Stale.to_not_found(Projects.update_item(params)) do
                   {:ok, item} -> item
                   {:error, cs} -> Repo.rollback(cs)
                 end
               end) do
            {:ok, _} -> {:noreply, socket}
            {:error, %Ecto.Changeset{} = cs} -> {:noreply, assign(socket, :form, to_form(cs))}
          end
        end
      end
      """
      |> to_source_file()
      |> run_check(SwallowedChangesetError,
        placeholders: :allow,
        stale_calls: [{MyApp.Projects, :update_item}]
      )
      |> refute_issues()
    end

    @stale """
    defmodule Sample do
      alias MyApp.Projects

      def mount(_, _, socket), do: {:ok, assign(socket, :form, to_form(%{}))}

      def handle_event("save", params, socket) do
        case Projects.update_item(socket.assigns.item, params) do
          {:ok, _} -> {:noreply, socket}
          {:error, %Ecto.Changeset{} = cs} -> {:noreply, assign(socket, :form, to_form(cs))}
        end
      end

      def handle_event("save_wrapped", params, socket) do
        case Stale.to_not_found(Projects.update_item(socket.assigns.item, params)) do
          {:ok, _} -> {:noreply, socket}
          {:error, %Ecto.Changeset{} = cs} -> {:noreply, assign(socket, :form, to_form(cs))}
          {:error, :not_found} -> {:noreply, socket}
        end
      end

      def handle_event("save_marked", params, socket) do
        # stale-ok: an item is never deleted while its editor is open
        case Projects.update_item(socket.assigns.item, params) do
          {:ok, _} -> {:noreply, socket}
          {:error, %Ecto.Changeset{} = cs} -> {:noreply, assign(socket, :form, to_form(cs))}
        end
      end
    end
    """

    test "is off by default" do
      @stale |> check() |> refute_issues()
    end

    test "flags a changeset clause on a stale-prone write that is not wrapped" do
      @stale
      |> to_source_file()
      |> run_check(SwallowedChangesetError,
        placeholders: :allow,
        stale_calls: [{MyApp.Projects, :update_item}],
        stale_wrapper: "Stale.to_not_found/1"
      )
      |> assert_issue(fn issue ->
        assert issue.line_no == 7
        assert issue.message =~ "Stale.to_not_found/1"
      end)
    end
  end

  describe "trust_specs: a same-file @spec of the callee" do
    defp spec_source(spec, call \\ "Projects.delete_link(params)") do
      """
      defmodule MyApp.Projects do
        @type reason :: :not_found | :forbidden
        #{spec}
        def delete_link(_params), do: :ok
      end

      defmodule Sample do
        alias MyApp.Projects
        def form(cs), do: to_form(cs)

        def handle_event("save", params, socket) do
          case #{call} do
            {:ok, _} -> {:noreply, socket}
            {:error, _} -> {:noreply, put_flash(socket, :error, "no")}
          end
        end
      end
      """
    end

    defp trusted(code),
      do:
        code
        |> to_source_file()
        |> run_check(SwallowedChangesetError, placeholders: :allow, trust_specs: true)

    test "a spec without Ecto.Changeset, term() or any() is not flagged" do
      "@spec delete_link(map()) :: {:ok, integer()} | {:error, :not_found | :forbidden}"
      |> spec_source()
      |> trusted()
      |> refute_issues()
    end

    test "a local type of the same module is expanded" do
      "@spec delete_link(map()) :: :ok | {:error, reason()}"
      |> spec_source()
      |> trusted()
      |> refute_issues()
    end

    test "a spec naming {:error, Ecto.Changeset.t()} is flagged" do
      "@spec delete_link(map()) :: {:ok, map()} | {:error, Ecto.Changeset.t()}"
      |> spec_source()
      |> trusted()
      |> assert_issue(fn issue -> assert issue.line_no == 12 end)
    end

    test "no spec is flagged" do
      "@doc false"
      |> spec_source()
      |> trusted()
      |> assert_issue(fn issue -> assert issue.line_no == 12 end)
    end

    test "term(), any(), a free type variable and an unknown local type are flagged" do
      for ret <- [
            "{:error, term()}",
            "{:error, any()}",
            "{:error, reason} when reason: var",
            "{:error, unknown_type()}"
          ] do
        "@spec delete_link(map()) :: :ok | #{ret}"
        |> spec_source()
        |> trusted()
        |> assert_issue(fn issue -> assert issue.line_no == 12 end)
      end
    end

    test "map(), struct(), an open map type and %_{} are flagged" do
      for ret <- [
            "{:error, map()}",
            "{:error, struct()}",
            "{:error, %{optional(any()) => any()}}",
            "{:error, %_{}}"
          ] do
        "@spec delete_link(map()) :: :ok | #{ret}"
        |> spec_source()
        |> trusted()
        |> assert_issue(fn issue -> assert issue.line_no == 12 end)
      end
    end

    test "an unresolved remote type is flagged; a known safe one is not" do
      "@spec delete_link(map()) :: MyApp.Result.t()"
      |> spec_source()
      |> trusted()
      |> assert_issue()

      "@spec delete_link(map()) :: {:ok, String.t()} | {:error, :not_found}"
      |> spec_source()
      |> trusted()
      |> refute_issues()
    end

    test "a remote type through an alias is resolved (alias Ecto.Changeset, as: CS)" do
      """
      defmodule MyApp.Projects do
        alias Ecto.Changeset, as: CS
        @spec delete_link(map()) :: :ok | {:error, CS.t()}
        def delete_link(_params), do: :ok
      end

      defmodule Sample do
        alias MyApp.Projects
        def form(cs), do: to_form(cs)

        def handle_event("save", params, socket) do
          case Projects.delete_link(params) do
            {:ok, _} -> {:noreply, socket}
            {:error, _} -> {:noreply, put_flash(socket, :error, "no")}
          end
        end
      end
      """
      |> trusted()
      |> assert_issue(fn issue -> assert issue.line_no == 12 end)
    end

    test "{:error, :x | Ecto.Changeset.t()} is flagged" do
      "@spec delete_link(map()) :: :ok | {:error, :x | Ecto.Changeset.t()}"
      |> spec_source()
      |> trusted()
      |> assert_issue()
    end

    test "a when clause with a safe constraint is not flagged" do
      "@spec delete_link(map()) :: :ok | {:error, reason} when reason: :not_found | :forbidden"
      |> spec_source()
      |> trusted()
      |> refute_issues()
    end

    test "a named return type counts by its type only" do
      "@spec delete_link(map()) :: result :: :ok | {:error, :not_found}"
      |> spec_source()
      |> trusted()
      |> refute_issues()
    end

    test "several @spec clauses: one that returns a changeset is enough" do
      """
      @spec delete_link(map()) :: :ok | {:error, :not_found}
        @spec delete_link(list()) :: {:error, Ecto.Changeset.t()}
      """
      |> spec_source()
      |> trusted()
      |> assert_issue()
    end

    test "a recursive @type terminates and is read" do
      for {type, result} <- [
            {":leaf | {:node, tree()}", :safe},
            {":leaf | {:node, tree()} | Ecto.Changeset.t()", :hit}
          ] do
        """
        defmodule MyApp.Projects do
          @type tree :: #{type}
          @spec delete_link(map()) :: :ok | {:error, tree()}
          def delete_link(_params), do: :ok
        end

        defmodule Sample do
          alias MyApp.Projects
          def form(cs), do: to_form(cs)

          def handle_event("save", params, socket) do
            case Projects.delete_link(params) do
              {:ok, _} -> {:noreply, socket}
              {:error, _} -> {:noreply, put_flash(socket, :error, "no")}
            end
          end
        end
        """
        |> trusted()
        |> then(fn issues ->
          if result == :safe, do: refute_issues(issues), else: assert_issue(issues)
        end)
      end
    end

    test "defmodule __MODULE__.X nested in a module is resolved" do
      """
      defmodule MyApp do
        defmodule __MODULE__.Projects do
          @spec delete_link(map()) :: :ok | {:error, :not_found}
          def delete_link(_params), do: :ok
        end
      end

      defmodule Sample do
        alias MyApp.Projects
        def form(cs), do: to_form(cs)

        def handle_event("save", params, socket) do
          case Projects.delete_link(params) do
            {:ok, _} -> {:noreply, socket}
            {:error, _} -> {:noreply, put_flash(socket, :error, "no")}
          end
        end
      end
      """
      |> trusted()
      |> refute_issues()
    end

    test "a spec of another arity does not count" do
      "@spec delete_link(map(), keyword()) :: :ok | {:error, :not_found}"
      |> spec_source()
      |> trusted()
      |> assert_issue()
    end

    test "a remote call to a module of another file is flagged, unchanged" do
      "@spec delete_link(map()) :: :ok | {:error, :not_found}"
      |> spec_source("MyApp.Accounts.delete_link(params)")
      |> trusted()
      |> assert_issue(fn issue -> assert issue.line_no == 12 end)
    end

    test "with steps: a spec-safe step is skipped, a later unsafe write is checked" do
      """
      defmodule MyApp.Projects do
        @spec delete_link(map()) :: :ok | {:error, :not_found}
        def delete_link(_params), do: :ok
      end

      defmodule Sample do
        alias MyApp.Projects
        def form(cs), do: to_form(cs)

        def handle_event("save", params, _socket) do
          with :ok <- Projects.delete_link(params) do
            :ok
          else
            {:error, reason} -> {:error, reason}
          end
        end

        def handle_event("submit", params, _socket) do
          with :ok <- Projects.delete_link(params),
               {:ok, p} <- Projects.update_project(params) do
            {:ok, p}
          else
            {:error, reason} -> {:error, reason}
          end
        end
      end
      """
      |> trusted()
      |> assert_issue(fn issue -> assert issue.line_no == 19 end)
    end

    test "is on by default" do
      "@spec delete_link(map()) :: {:ok, integer()} | {:error, :not_found | :forbidden}"
      |> spec_source()
      |> check()
      |> refute_issues()
    end

    test "trust_specs: false ignores the spec" do
      "@spec delete_link(map()) :: {:ok, integer()} | {:error, :not_found | :forbidden}"
      |> spec_source()
      |> to_source_file()
      |> run_check(SwallowedChangesetError, placeholders: :allow, trust_specs: false)
      |> assert_issue()
    end
  end

  describe "trust_specs across files (the run's spec index)" do
    defp context_file(spec) do
      """
      defmodule MyApp.Projects do
        alias MyApp.Errors
        #{spec}
        def delete_link(_params), do: :ok
      end
      """
      |> to_source_file("lib/my_app/projects.ex")
    end

    @errors """
    defmodule MyApp.Errors do
      @type t :: :not_found | :forbidden
      @type cs :: Ecto.Changeset.t()
    end
    """

    defp live_file(call \\ "Projects.delete_link(params)", alias_line \\ "alias MyApp.Projects") do
      """
      defmodule MyAppWeb.Live do
        #{alias_line}
        def form(cs), do: to_form(cs)

        def handle_event("save", params, socket) do
          case #{call} do
            {:ok, _} -> {:noreply, socket}
            {:error, _} -> {:noreply, put_flash(socket, :error, "no")}
          end
        end
      end
      """
      |> to_source_file("lib/my_app_web/live.ex")
    end

    defp run_all(files, live, extra \\ [trust_specs: true]) do
      exec = Execution.build() |> Execution.put_source_files(files)
      params = [placeholders: :allow] ++ extra
      assert :ok = SwallowedChangesetError.run_on_all_source_files(exec, [live], params)
      exec |> ExecutionIssues.get(live) |> Enum.map(& &1.line_no)
    end

    test "a callee in another file whose spec has atom codes only is not flagged" do
      live = live_file()
      ctx = context_file("@spec delete_link(map()) :: :ok | {:error, :not_found | :forbidden}")
      assert run_all([live, ctx], live) == []
    end

    test "a callee in another file whose spec names Ecto.Changeset.t() is flagged" do
      live = live_file()
      ctx = context_file("@spec delete_link(map()) :: :ok | {:error, Ecto.Changeset.t()}")
      assert run_all([live, ctx], live) == [6]
    end

    test "a callee in another file without a spec is flagged" do
      live = live_file()
      assert run_all([live, context_file("@doc false")], live) == [6]
    end

    test "a callee through an `as:` alias is resolved" do
      live = live_file("P.delete_link(params)", "alias MyApp.Projects, as: P")
      ctx = context_file("@spec delete_link(map()) :: :ok | {:error, :not_found}")
      assert run_all([live, ctx], live) == []
    end

    test "a remote type is resolved through a third file of the run" do
      live = live_file()
      errors = to_source_file(@errors, "lib/my_app/errors.ex")
      safe = context_file("@spec delete_link(map()) :: :ok | {:error, Errors.t()}")
      unsafe = context_file("@spec delete_link(map()) :: :ok | {:error, Errors.cs()}")

      assert run_all([live, safe, errors], live) == []
      assert run_all([live, unsafe, errors], live) == [6]
      assert run_all([live, safe], live) == [6]
    end

    test "a one-file run (the hook) does not see the other file's spec and flags the call" do
      live = live_file()
      assert run_all([live], live) == [6]

      live
      |> run_check(SwallowedChangesetError, placeholders: :allow, trust_specs: true)
      |> assert_issue()
    end

    test "a callee whose spec has a map in {:ok, _} and atoms in {:error, _} is not flagged" do
      live = live_file()
      ctx = context_file("@spec delete_link(map()) :: {:ok, map()} | {:error, :forbidden}")
      assert run_all([live, ctx], live) == []
    end

    test "no index is built while context_prefix is the placeholder" do
      live = live_file()
      exec = Execution.build() |> Execution.put_source_files([live])
      params = [trust_specs: true]
      assert SwallowedChangesetError.with_spec_index(exec, [live], params, & &1) == params
    end

    test "trust_specs off: unchanged, and no index is built" do
      live = live_file()
      ctx = context_file("@spec delete_link(map()) :: :ok | {:error, :not_found}")
      assert run_all([live, ctx], live, trust_specs: false) == [6]
      assert run_all([live, ctx], live, trust_specs: false) == [6]

      exec = Execution.build() |> Execution.put_source_files([live, ctx])
      params = [placeholders: :allow, trust_specs: false]
      assert SwallowedChangesetError.with_spec_index(exec, [live], params, & &1) == params
    end

    defp facade_file(line) do
      """
      defmodule MyApp.Projects do
        alias MyApp.Projects.Links
        #{line}
      end
      """
      |> to_source_file("lib/my_app/projects.ex")
    end

    defp links_file(spec, name \\ "delete_link", args \\ "_params") do
      """
      defmodule MyApp.Projects.Links do
        #{spec}
        def #{name}(#{args}), do: :ok
      end
      """
      |> to_source_file("lib/my_app/projects/links.ex")
    end

    defp mid_file(line) do
      """
      defmodule MyApp.Projects.Mid do
        #{line}
      end
      """
      |> to_source_file("lib/my_app/projects/mid.ex")
    end

    @safe "@spec delete_link(map()) :: :ok | {:error, :not_found}"
    @unsafe "@spec delete_link(map()) :: :ok | {:error, Ecto.Changeset.t()}"

    test "a defdelegate facade takes the safe spec of its target" do
      live = live_file()
      facade = facade_file("defdelegate delete_link(params), to: Links")
      assert run_all([live, facade, links_file(@safe)], live) == []
    end

    test "a defdelegate facade takes the changeset spec of its target" do
      live = live_file()
      facade = facade_file("defdelegate delete_link(params), to: Links")
      assert run_all([live, facade, links_file(@unsafe)], live) == [6]
    end

    test "a defdelegate facade whose target has no spec is flagged" do
      live = live_file()
      facade = facade_file("defdelegate delete_link(params), to: Links")
      assert run_all([live, facade, links_file("@doc false")], live) == [6]
    end

    test "a facade's own spec wins over its target's" do
      live = live_file()
      facade = facade_file(@unsafe <> "\n  defdelegate delete_link(params), to: Links")
      assert run_all([live, facade, links_file(@safe)], live) == [6]
    end

    test "a defdelegate with `as:` takes the spec of the renamed target" do
      live = live_file()
      facade = facade_file("defdelegate delete_link(params), to: Links, as: :remove")
      links = links_file("@spec remove(map()) :: :ok | {:error, :not_found}", "remove")
      assert run_all([live, facade, links], live) == []
    end

    test "a chain of defdelegates is followed to the spec" do
      live = live_file()
      facade = facade_file("defdelegate delete_link(params), to: MyApp.Projects.Mid")
      mid = mid_file("defdelegate delete_link(params), to: MyApp.Projects.Links")
      assert run_all([live, facade, mid, links_file(@safe)], live) == []
    end

    test "a cycle of defdelegates gives no spec and is flagged" do
      live = live_file()
      facade = facade_file("defdelegate delete_link(params), to: MyApp.Projects.Mid")
      mid = mid_file("defdelegate delete_link(params), to: MyApp.Projects")
      assert run_all([live, facade, mid, links_file(@safe)], live) == [6]
    end

    test "a facade arity made by a default takes the target's spec at the full arity" do
      live = live_file()
      facade = facade_file("defdelegate delete_link(params, opts \\\\ []), to: Links")
      spec = "@spec delete_link(map(), keyword()) :: :ok | {:error, :not_found}"
      links = links_file(spec, "delete_link", "_params, _opts")
      assert run_all([live, facade, links], live) == []
    end

    test "trust_specs off: a defdelegate facade is flagged" do
      live = live_file()
      facade = facade_file("defdelegate delete_link(params), to: Links")
      assert run_all([live, facade, links_file(@safe)], live, trust_specs: false) == [6]
    end

    test "a defdelegate facade whose target file is not in the run is flagged" do
      live = live_file()
      facade = facade_file("defdelegate delete_link(params), to: Links")
      assert run_all([live, facade], live) == [6]
    end

    test "with trust_specs the per-file params carry only a handle to the index" do
      live = live_file()
      ctx = context_file("@spec delete_link(map()) :: :ok | {:error, :not_found}")
      exec = Execution.build() |> Execution.put_source_files([live, ctx])
      params = [placeholders: :allow, trust_specs: true]

      {:ets, table} =
        SwallowedChangesetError.with_spec_index(exec, [live], params, fn run_params ->
          assert {{:ets, _} = handle, ^params} = Keyword.pop!(run_params, :spec_index)

          assert ProjectIndex.spec_changeset(handle, {"MyApp.Projects", :delete_link, 1}) ==
                   {:ok, false}

          handle
        end)

      assert :ets.info(table) == :undefined
    end
  end

  test "the explain text places the changeset-ok marker above the case/with line" do
    [check: text] = Keyword.take(SwallowedChangesetError.explanations(), [:check])
    assert text =~ "directly above the `case`/`with` line that calls the function"
  end

  describe "forms of the handling clauses" do
    defp form_case(clauses, head \\ "") do
      """
      defmodule Sample do
        alias MyApp.Projects
        alias Phoenix.Component
        #{head}
        def form(cs), do: to_form(cs)

        def handle_event("save", params, socket) do
          case Projects.update_project(params) do
            {:ok, s} -> s
      #{clauses}
          end
        end
      end
      """
    end

    test "a qualified to_form of Phoenix.Component hands the changeset back" do
      for call <- [
            "Phoenix.Component.to_form(c)",
            "Component.to_form(c, action: :validate)",
            "c |> Component.to_form()"
          ] do
        "      {:error, c} -> #{call}"
        |> form_case()
        |> check()
        |> refute_issues()
      end
    end

    test "a to_form of another module does not count" do
      "      {:error, c} -> MyApp.Other.to_form(c)"
      |> form_case()
      |> check()
      |> assert_issue()
    end

    test "a module whose only to_form is qualified is a form module" do
      """
      defmodule Sample do
        alias MyApp.Projects
        def mount(_, _, s), do: {:ok, assign(s, :form, Phoenix.Component.to_form(%{}))}

        def handle_event("save", params, _socket) do
          case Projects.update_project(params) do
            {:ok, s} -> s
            {:error, _} -> :error
          end
        end
      end
      """
      |> check()
      |> assert_issue()
    end

    test "a guarded changeset clause handles the changeset" do
      for clause <- [
            "{:error, %Ecto.Changeset{} = c} when is_map(c) -> form(c)",
            "{:error, c} when is_struct(c, Ecto.Changeset) -> form(c)"
          ] do
        "      #{clause}\n      {:error, _} -> :error"
        |> form_case()
        |> check()
        |> refute_issues()
      end
    end

    test "a guarded generic clause that can match a changeset is reported" do
      for guard <- [
            "is_map(r)",
            "is_struct(r)",
            "r != :stale",
            "is_atom(r) or is_map(r)",
            "r == other",
            "r in [a, b]",
            "r in known_reasons()",
            "is_struct(r, Ecto.Changeset) or is_atom(r)",
            "is_struct(r, mod)",
            "not is_atom(r)",
            "not is_struct(r, DBConnection.ConnectionError)",
            "is_map_key(r, :errors)",
            "is_map_key(r, key)"
          ] do
        report =
          "      {:error, r} when #{guard} -> :error"
          |> form_case()
          |> check()

        assert [_] = report, "not reported behind `#{guard}`"
      end
    end

    test "a guard on a struct that is no changeset leaves a bare clause to be reported" do
      "      {:error, c} when is_struct(c, MyApp.Other) -> form(c)\n      {:error, _} -> :error"
      |> form_case()
      |> check()
      |> assert_issue()
    end

    test "is_struct with Ecto.Changeset inside an `and` handles the changeset" do
      for op <- ["and", "&&"] do
        clause =
          "{:error, c} when is_struct(c, Ecto.Changeset) #{op} c.valid? == false -> form(c)"

        "      #{clause}\n      {:error, _} -> :error"
        |> form_case()
        |> check()
        |> refute_issues()
      end
    end

    test "a guard that no changeset passes leaves the changeset to the other clauses" do
      for guard <- [
            "is_atom(r)",
            "is_binary(r)",
            "is_atom(r) or is_binary(r)",
            "r in [:stale, :gone]",
            "is_atom(r) and r != :stale",
            "is_atom(r) && r != :stale",
            "is_atom(r) || is_binary(r)",
            "is_atom(r) when is_binary(r)",
            "r == :stale",
            ":stale === r",
            "is_function(r, 1)",
            "is_exception(r)",
            "is_exception(r, DBConnection.ConnectionError)",
            "is_struct(r, DBConnection.ConnectionError)",
            "is_struct(r, Mint.HTTPError)",
            "not is_map(r)",
            "not is_struct(r)",
            "not is_struct(r, Ecto.Changeset)",
            "not is_struct(r, CS)",
            "r in ~w(stale gone)a",
            "r in @known",
            "r in 400..499",
            "is_map_key(r, :reason)"
          ] do
        report =
          "      {:error, r} when #{guard} -> :error\n      {:error, cs} -> to_form(cs)"
          |> form_case("alias Ecto.Changeset, as: CS")
          |> check()

        assert [] = report, "reported behind `#{guard}`"
      end
    end
  end

  for {name, attribute} <- [
        blanks: "phx-submit = \"send\"",
        "a line break": "phx-submit=\n      \"send\""
      ] do
    test "reads phx-submit with #{name} around =" do
      """
      defmodule Sample do
        alias MyApp.Projects

        def render(assigns) do
          ~H'''
          <div
            #{unquote(attribute)}
          />
          '''
        end

        def handle_event("send", params, socket) do
          case Projects.update_project(socket.assigns.project, params) do
            {:ok, _} -> {:noreply, socket}
            {:error, _reason} -> {:noreply, socket}
          end
        end
      end
      """
      |> check()
      |> assert_issue()
    end
  end

  describe "a changeset that is passed on is not swallowed" do
    # A submit handler that runs `body`; `helpers` are local functions of the module.
    defp submit(body, helpers \\ "") do
      """
      defmodule Sample do
        alias MyApp.Projects
        alias MyApp.Repo

        def form(cs), do: to_form(cs)

        def handle_event("save", params, socket) do
          #{body}
        end

        #{helpers}
      end
      """
    end

    defp error_case(subject, clause) do
      """
      case #{subject} do
        {:ok, _} -> {:noreply, socket}
        #{clause}
      end
      """
    end

    defp clean(code), do: assert(check(code) == [], "reported:\n#{code}")
    defp flagged(code), do: assert(length(check(code)) == 1, "not reported once:\n#{code}")

    # Reported once, on the `case` of the write inside the transaction.
    defp inner(code) do
      assert [%{trigger: "MyApp.Projects.update_project", line_no: line}] = check(code)
      assert Enum.at(String.split(code, "\n"), line - 1) =~ "case Projects.update_project"
    end

    @update "Projects.update_project(params)"

    test "through Repo.rollback/1; a bare atom or a logged changeset is still swallowed" do
      for {ok?, clause} <- [
            {true, "{:error, cs} -> Repo.rollback(cs)"},
            {true, "{:error, cs} -> Repo.rollback(Map.put(cs, :action, :update))"},
            {true, "{:error, cs} -> MyApp.ReadRepo.rollback(cs)"},
            {false, "{:error, _} -> Repo.rollback(:failed)"},
            {false, "{:error, cs} -> Repo.rollback({:failed, inspect(cs)})"},
            {false, "{:error, cs} -> Projects.rollback(cs)"},
            {false, "{:error, cs} -> Logger.error(inspect(cs))"}
          ] do
        transaction = "Repo.transaction(fn ->\n" <> error_case(@update, clause) <> "end)"

        code =
          submit(error_case(transaction, "{:error, cs} -> assign(socket, form: to_form(cs))"))

        if ok?, do: clean(code), else: flagged(code)
      end
    end

    test "the caller of the rolled back transaction is judged instead" do
      rollback = error_case(@update, "{:error, cs} -> Repo.rollback(cs)")
      transaction = "Repo.transaction(fn ->\n#{rollback}end)"
      piped = "fn ->\n#{rollback}end |> Repo.transact()"
      swallow = "{:error, _reason} -> {:noreply, socket}"
      form = "{:error, cs} -> {:noreply, assign(socket, form: to_form(cs))}"

      for subject <- [transaction, piped] do
        flagged(submit(error_case(subject, swallow)))
        clean(submit(error_case(subject, form)))
        flagged(submit("result = #{subject}\n" <> error_case("result", swallow)))
      end

      helper = "defp persist(params) do\n#{transaction}\nend"
      flagged(submit(error_case("persist(params)", swallow), helper))

      steps = "defp persist(params) do\n#{rollback}end"
      flagged(submit(error_case("Repo.transaction(fn -> persist(params) end)", swallow), steps))
      bound = "result = Repo.transaction(fn -> persist(params) end)\n"
      flagged(submit(bound <> error_case("result", swallow), steps))

      flagged(
        submit("""
        with {:ok, project} <- #{transaction} do
          {:noreply, assign(socket, project: project)}
        else
          #{swallow}
        end
        """)
      )
    end

    test "a transaction that rolls back no changeset, or writes nothing, is none" do
      swallow = "{:error, _reason} -> {:noreply, socket}"

      for body <- [
            "Projects.get_project(params) || Repo.rollback(params)",
            error_case(@update, "{:error, %Ecto.Changeset{} = cs} -> Repo.rollback(inspect(cs))"),
            error_case(@update, "{:error, %Ecto.Changeset{}} -> Repo.rollback(:invalid)")
          ] do
        clean(submit(error_case("Repo.transaction(fn ->\n#{body}\nend)", swallow)))
      end

      rollback = error_case(@update, "{:error, cs} -> Repo.rollback(cs)")
      transaction = "Repo.transaction(fn ->\n#{rollback}end)"

      # the helper does not end in its transaction; `Cache` is no repo: the outer `case` is
      # not judged, the clause that rolls back is
      helper = "defp persist(params) do\n#{transaction}\n:error\nend"
      inner(submit(error_case("persist(params)", swallow), helper))
      cache = "Cache.transaction(fn ->\n#{rollback}end)"
      inner(submit(error_case(cache, swallow)))
    end

    test "only a write's changeset makes a rolled back transaction one to judge" do
      swallow = "{:error, _reason} -> {:noreply, socket}"
      transaction = &error_case("Repo.transaction(fn ->\n#{&1}\nend)", swallow)

      # the rollback carries what the limit check said; the only write raises
      limit = """
      case Projects.check_limit(params) do
        :ok -> Projects.create_item!(params)
        {:error, reason} -> Repo.rollback(reason)
      end
      """

      clean(submit(transaction.(limit)))

      bang = error_case("Projects.create_item!(params)", "{:error, cs} -> Repo.rollback(cs)")
      clean(submit(transaction.(bang)))

      flagged(
        submit(
          transaction.("""
          with :ok <- Projects.check_limit(params),
               {:ok, item} <- Projects.create_item(params) do
            item
          else
            {:error, reason} -> Repo.rollback(reason)
          end
          """)
        )
      )

      for body <- [
            "result = Projects.update_project(params)\n" <>
              error_case("result", "{:error, cs} -> Repo.rollback(cs)"),
            error_case("update(params)", "{:error, cs} -> Repo.rollback(cs)"),
            error_case(@update, "{:error, %Ecto.Changeset{} = cs} -> abort(cs)")
          ] do
        helpers =
          "defp update(params), do: Projects.update_project(params)\n" <>
            "defp abort(cs), do: Repo.rollback(cs)"

        flagged(submit(transaction.(body), helpers))
      end
    end

    test "a rollback counts only when a case or with reads the transaction's result" do
      rollback = error_case(@update, "{:error, cs} -> Repo.rollback(cs)")
      run = "Repo.transaction(fn ->\n#{rollback}end)"
      swallow = "{:error, _} -> {:noreply, socket}"

      for {subject, helper} <- [
            {"persist(params)", "defp persist(params) do\nresult = #{run}\nresult\nend"},
            {"persist(params)", "defp persist(params), do: #{run} |> after_commit()"},
            {"#{run} |> after_commit()", ""}
          ] do
        inner(submit(error_case(subject, swallow), helper))
      end

      # ignored, only matched on success, or read without an `{:error, _}` clause
      flagged(submit("#{run}\n{:noreply, socket}"))
      flagged(submit("with {:ok, _} <- #{run} do\n{:noreply, socket}\nend"))
      flagged(submit("case #{run} do\n{:ok, _} -> socket\nother -> other\nend"))

      with_else =
        "with {:ok, _} <- #{run} do\nsocket\nelse\n{:error, cs} -> assign(socket, form: to_form(cs))\nend"

      clean(submit(with_else))
    end

    test "only the transaction a reader reads is judged by its caller" do
      rollback = error_case(@update, "{:error, cs} -> Repo.rollback(cs)")
      run = "Repo.transaction(fn ->\n#{rollback}end)"
      swallow = "{:error, _} -> {:noreply, socket}"

      # another variable holds the transaction: the one the `case` reads does not
      body = "_done = #{run}\nresult = Projects.fetch(params)\n" <> error_case("result", swallow)
      inner(submit(body))

      # two helpers of the same shape: one result is read, the other ignored
      helpers =
        "defp persist(params) do\n#{run}\nend\n" <>
          "defp fire(params) do\nRepo.transaction(fn ->\n" <>
          error_case("Projects.delete_project(params)", "{:error, cs} -> Repo.rollback(cs)") <>
          "end)\nend"

      form = "{:error, cs} -> assign(socket, form: to_form(cs))"
      code = submit("fire(params)\n" <> error_case("persist(params)", form), helpers)
      assert [%{trigger: "MyApp.Projects.delete_project"}] = check(code)
    end

    test "only an error clause makes the rolled back value the write's changeset" do
      body = """
      case Projects.update_project(params) do
        {:ok, project} -> Repo.rollback(project)
        {:error, %Ecto.Changeset{}} -> :error
      end
      """

      transaction = "Repo.transaction(fn ->\n#{body}end)"
      clean(submit(error_case(transaction, "{:error, _} -> {:noreply, socket}")))
    end

    test "a helper that calls itself is read once" do
      helper = "defp persist(params), do: persist(params)"
      clean(submit(error_case("persist(params)", "{:error, _} -> socket"), helper))
    end

    test "an assign that only ends like a form, or a later argument of to_form, is none" do
      for value <- ["assign(socket, platform: cs)", "assign(socket, form: to_form(params, cs))"] do
        flagged(submit(error_case(@update, "{:error, cs} -> {:noreply, #{value}}")))
      end
    end

    test "a changeset changed by Map.replace or put_change is still the changeset" do
      for value <- ["Map.replace(cs, :action, :insert)", "Ecto.Changeset.put_change(cs, :a, 1)"] do
        clause = "{:error, cs} -> {:noreply, assign(socket, form: to_form(#{value}))}"
        clean(submit(error_case(@update, clause)))
      end
    end

    test "a helper of several expressions that ends in the transaction is followed" do
      rollback = error_case(@update, "{:error, cs} -> Repo.rollback(cs)")
      helper = "defp persist(params) do\nflush()\nRepo.transaction(fn ->\n#{rollback}end)\nend"

      flagged(submit(error_case("persist(params)", "{:error, _reason} -> socket"), helper))
    end

    test "to the form or an assign of the same case" do
      for value <- [
            "assign(socket, form: to_form(Map.put(cs, :action, :validate)))",
            "assign(socket, form: to_form(%{cs | action: :validate}))",
            "assign(socket, form: to_form(Ecto.Changeset.add_error(cs, :name, \"taken\")))",
            "assign(socket, changeset: cs)",
            "assign(socket, :user_changeset, Map.replace!(cs, :action, :insert))",
            "socket |> assign(:form, cs)"
          ] do
        clean(submit(error_case(@update, "{:error, cs} -> {:noreply, #{value}}")))
      end

      for value <- [
            "assign(socket, error: cs)",
            "assign(socket, changeset: Projects.change_project(params))",
            "assign(socket, form: to_form(cs.params))",
            "assign(socket, form: to_form(Map.get(cs, :changes)))",
            "assign(socket, form: to_form(inspect(cs)))"
          ] do
        flagged(submit(error_case(@update, "{:error, cs} -> {:noreply, #{value}}")))
      end
    end

    test "through a local helper that hands it to the form" do
      clause = "{:error, cs} -> {:noreply, assign_form(socket, cs)}"

      for helper <- [
            "defp assign_form(socket, %Ecto.Changeset{} = cs), do: assign(socket, form: to_form(cs))",
            "defp assign_form(socket, cs), do: put_form(socket, cs)\n" <>
              "defp put_form(socket, changeset), do: assign(socket, :changeset, changeset)"
          ] do
        clean(submit(error_case(@update, clause), helper))
      end

      for helper <- [
            "defp assign_form(socket, _cs), do: socket",
            "defp assign_form(socket, cs), do: put_flash(socket, :error, inspect(cs))",
            "defp assign_form(cs, socket), do: assign(socket, form: to_form(cs))",
            "defp assign_form(socket, cs), do: assign_form(socket, cs)"
          ] do
        flagged(submit(error_case(@update, clause), helper))
      end
    end

    test "the marker still exempts the caller of a transaction" do
      rollback = error_case(@update, "{:error, cs} -> Repo.rollback(cs)")

      outer =
        error_case("Repo.transaction(fn ->\n#{rollback}end)", "{:error, _} -> {:noreply, socket}")

      clean(submit("# changeset-ok: the form shows no field errors\n" <> outer))
    end
  end
end
