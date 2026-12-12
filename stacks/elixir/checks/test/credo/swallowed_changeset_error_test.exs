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

    test "is off by default" do
      "@spec delete_link(map()) :: {:ok, integer()} | {:error, :not_found | :forbidden}"
      |> spec_source()
      |> check()
      |> assert_issue()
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
      assert run_all([live, ctx], live, []) == [6]
      assert run_all([live, ctx], live, trust_specs: false) == [6]

      exec = Execution.build() |> Execution.put_source_files([live, ctx])
      params = [placeholders: :allow]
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
      assert run_all([live, facade, links_file(@safe)], live, []) == [6]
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
end
