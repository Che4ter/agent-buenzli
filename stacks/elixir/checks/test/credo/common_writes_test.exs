defmodule Buenzli.Credo.CommonWritesTest do
  use Credo.Test.Case

  alias Buenzli.Credo.{BangInEvent, CatchAllElse, OneWritePerEvent, SwallowedChangesetError}
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.ProjectIndex
  alias Buenzli.Credo.Common.Writes

  test "the default write prefixes leave out the verbs that name lookups as often as writes" do
    prefixes = Writes.default_write_prefixes()

    for ambiguous <- ~w(resolve open pick), do: refute(ambiguous in prefixes)

    for clear <- ~w(create update delete insert accept dismiss find_or_create get_or_create),
        do: assert(clear in prefixes)
  end

  test "the four checks that share the default use it" do
    for check <- [OneWritePerEvent, SwallowedChangesetError, BangInEvent, CatchAllElse] do
      assert check.param_defaults()[:write_prefixes] == Writes.default_write_prefixes()
    end
  end

  test "a resolve_ call in a `with` head is no write for CatchAllElse and a project can add it" do
    code = """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- Demo.Lookup.resolve_row(id) do
          row
        else
          _ -> :error
        end
      end
    end
    """

    base = [scope: :writing, context_prefix: "Demo."]

    code |> to_source_file() |> run_check(CatchAllElse, base) |> refute_issues()

    code
    |> to_source_file()
    |> run_check(CatchAllElse, base ++ [write_prefixes: ["resolve"]])
    |> assert_issue()
  end

  test "accept_, dismiss_, find_or_create_ and get_or_create_ calls in a `with` head are writes for CatchAllElse" do
    for fun <- ~w(accept_item dismiss_item find_or_create_item get_or_create_item) do
      """
      defmodule Sample do
        def run(scope, item) do
          with {:ok, row} <- Demo.Review.#{fun}(scope, item) do
            row
          else
            _ -> :error
          end
        end
      end
      """
      |> to_source_file()
      |> run_check(CatchAllElse, scope: :writing, context_prefix: "Demo.")
      |> assert_issue()
    end
  end

  test "a resolve_ read and a write in one handler count one write for OneWritePerEvent" do
    """
    defmodule Sample do
      alias MyApp.Projects

      def handle_event("save", params, socket) do
        mode = Projects.resolve_mode(params)
        {:ok, _} = Projects.update_item(socket.assigns.item, mode)
        {:noreply, socket}
      end
    end
    """
    |> to_source_file()
    |> run_check(OneWritePerEvent, placeholders: :allow)
    |> refute_issues()
  end

  describe "changeset builders and schema modules are no writes" do
    defp file(code, name), do: to_source_file(code, "lib/#{name}.ex")

    defp owpe(files, params \\ []),
      do: run_check(files, OneWritePerEvent, [placeholders: :allow] ++ params)

    @live """
    defmodule MyAppWeb.FieldLive do
      alias MyApp.Forms
      alias MyApp.Forms.FieldDefinition

      def handle_event("save", params, socket) do
        changeset = FieldDefinition.create_changeset(%FieldDefinition{}, params)
        {:ok, _} = Forms.create_field(changeset)
        {:noreply, socket}
      end
    end
    """

    @schema """
    defmodule MyApp.Forms.FieldDefinition do
      use Ecto.Schema

      schema "fields" do
        field :name, :string
      end

      def create_changeset(field, attrs), do: Ecto.Changeset.change(field, attrs)
      def set_label(field, label), do: Ecto.Changeset.change(field, label: label)
    end
    """

    test "a *_changeset builder is no write: FieldDefinition.create_changeset/2 gives no hit" do
      @live |> file("field_live") |> owpe() |> refute_issues()
    end

    test "copy stays a default prefix: copy_targets/1 plus a write is two writes (ruling: keep)" do
      code = """
      defmodule MyAppWeb.CopyLive do
        alias MyApp.Projects

        def handle_event("save", params, socket) do
          targets = Projects.copy_targets(params)
          {:ok, _} = Projects.create_item(targets)
          {:noreply, socket}
        end
      end
      """

      assert "copy" in Writes.default_write_prefixes()
      code |> file("copy_live") |> owpe() |> assert_issue()

      code
      |> file("copy_live")
      |> owpe(write_prefixes: Writes.default_write_prefixes() -- ["copy"])
      |> refute_issues()
    end

    test "a real create_contact/1 plus send_mail/1 still hits" do
      """
      defmodule MyAppWeb.ContactLive do
        alias MyApp.Contacts

        def handle_event("save", params, socket) do
          {:ok, contact} = Contacts.create_contact(params)
          :ok = Contacts.send_mail(contact)
          {:noreply, socket}
        end
      end
      """
      |> file("contact_live")
      |> owpe()
      |> assert_issue(fn issue -> assert issue.message =~ "2 context writes" end)
    end

    @set_label_live """
    defmodule MyAppWeb.LabelLive do
      alias MyApp.Forms
      alias MyApp.Forms.FieldDefinition

      def handle_event("save", %{"label" => label}, socket) do
        changeset = FieldDefinition.set_label(socket.assigns.field, label)
        {:ok, _} = Forms.update_field(changeset)
        {:noreply, socket}
      end
    end
    """

    test "a call into a `use Ecto.Schema` module of the run is no write" do
      [file(@set_label_live, "label_live"), file(@schema, "field_definition")]
      |> owpe()
      |> refute_issues()
    end

    test "a one-file run (the hook) does not see the schema module and still counts it" do
      @set_label_live |> file("label_live") |> owpe() |> assert_issue()
    end

    test "a module that uses a project macro which uses Ecto.Schema counts as a schema" do
      macro = """
      defmodule MyApp.Schema do
        defmacro __using__(_opts) do
          quote do
            use Ecto.Schema
            import Ecto.Changeset
          end
        end
      end
      """

      schema = """
      defmodule MyApp.Forms.FieldDefinition do
        use MyApp.Schema

        def set_label(field, label), do: change(field, label: label)
      end
      """

      [
        file(@set_label_live, "label_live"),
        file(macro, "schema"),
        file(schema, "field_definition")
      ]
      |> owpe()
      |> refute_issues()
    end

    test "the macro module itself is no schema: a write named in it still counts" do
      macro = """
      defmodule MyApp.Forms.FieldDefinition do
        defmacro __using__(_opts) do
          quote do
            use Ecto.Schema
          end
        end
      end
      """

      [file(@set_label_live, "label_live"), file(macro, "field_definition")]
      |> owpe()
      |> assert_issue()
    end

    test "BangInEvent: a bare match on a schema call or a *_changeset builder is no write match" do
      live = """
      defmodule MyAppWeb.LabelLive do
        alias MyApp.Forms.FieldDefinition

        def handle_event("save", %{"label" => label}, socket) do
          %{} = FieldDefinition.set_label(socket.assigns.field, label)
          %{} = MyApp.Forms.create_changeset(socket.assigns.field, label)
          {:noreply, socket}
        end
      end
      """

      params = [placeholders: :allow]

      [file(live, "label_live"), file(@schema, "fd")]
      |> run_check(BangInEvent, params)
      |> refute_issues()

      live
      |> file("label_live")
      |> run_check(BangInEvent, params)
      |> assert_issue(fn issue -> assert issue.message =~ "FieldDefinition.set_label" end)
    end

    test "SwallowedChangesetError: a case on a schema call is no write" do
      live = """
      defmodule MyAppWeb.LabelLive do
        alias MyApp.Forms.FieldDefinition

        def render(assigns), do: ~H"<form phx-submit=\\"save\\"></form>"

        def handle_event("save", %{"label" => label}, socket) do
          case FieldDefinition.set_label(socket.assigns.field, label) do
            {:ok, _} -> {:noreply, socket}
            {:error, _} -> {:noreply, socket}
          end
        end
      end
      """

      params = [placeholders: :allow]

      [file(live, "label_live"), file(@schema, "fd")]
      |> run_check(SwallowedChangesetError, params)
      |> refute_issues()

      live |> file("label_live") |> run_check(SwallowedChangesetError, params) |> assert_issue()
    end

    test "SwallowedChangesetError: the schema index and the spec index work together" do
      live = """
      defmodule MyAppWeb.LabelLive do
        alias MyApp.Forms.FieldDefinition

        def render(assigns), do: ~H"<form phx-submit=\\"save\\"></form>"

        def handle_event("save", %{"label" => label}, socket) do
          case FieldDefinition.set_label(socket.assigns.field, label) do
            {:ok, _} -> {:noreply, socket}
            {:error, _} -> {:noreply, socket}
          end
        end

        def handle_event("submit", params, socket) do
          case MyApp.Forms.delete_link(params) do
            :ok -> {:noreply, socket}
            {:error, _} -> {:noreply, socket}
          end
        end
      end
      """

      ctx = """
      defmodule MyApp.Forms do
        @spec delete_link(map()) :: :ok | {:error, :not_found}
        def delete_link(_params), do: :ok
      end
      """

      [file(live, "label_live"), file(@schema, "fd"), file(ctx, "forms")]
      |> run_check(SwallowedChangesetError, placeholders: :allow, trust_specs: true)
      |> refute_issues()
    end

    test "CatchAllElse: a `with` whose head only calls a schema module is not in the writing scope" do
      code = """
      defmodule MyApp.Labels do
        alias MyApp.Forms.FieldDefinition

        def run(field, label) do
          with %{} = cs <- FieldDefinition.set_label(field, label) do
            cs
          else
            _ -> :error
          end
        end
      end
      """

      params = [scope: :writing, placeholders: :allow]

      [file(code, "labels"), file(@schema, "fd")]
      |> run_check(CatchAllElse, params)
      |> refute_issues()

      code |> file("labels") |> run_check(CatchAllElse, params) |> assert_issue()
    end

    test "CatchAllElse: a *_changeset builder in a `with` head is no write" do
      """
      defmodule MyApp.Labels do
        def run(field, label) do
          with %{} = cs <- MyApp.Forms.create_changeset(field, label) do
            cs
          else
            _ -> :error
          end
        end
      end
      """
      |> file("labels")
      |> run_check(CatchAllElse, scope: :writing, placeholders: :allow)
      |> refute_issues()
    end

    test "the explain text states the schema rule and the hook limit" do
      text = OneWritePerEvent.explanations()[:check] |> String.split() |> Enum.join(" ")

      assert text =~
               "Not a write: a callee that, over the files of the run, reaches no repo write"

      assert text =~ "a name ending in `_changeset`"
      assert text =~ "whose `defmacro __using__` brings it in"
      assert text =~ "A quote outside `__using__` does not count."

      assert text =~
               "Hook limit: a one-file run (the Credo hook after an edit) sees no schema module or callee of another file"
    end
  end

  describe "max_writes/4 through OneWritePerEvent" do
    # The writes on the worst path of a handler with `body`; `helpers` follow it in the module.
    defp writes(body, helpers \\ "") do
      code = """
      defmodule MyAppWeb.Page do
        alias MyApp.Ctx

        def handle_event("save", p, s) do
          #{body}
        end

        #{helpers}
      end
      """

      ctx = %{
        aliases: %{Ctx: [:MyApp, :Ctx], __MODULE__: [:MyAppWeb, :Page]},
        funs: code |> Code.string_to_quoted!() |> Calls.functions(),
        prefix: "MyApp.",
        writes: Writes.default_write_prefixes()
      }

      [clause] = ctx.funs[{:handle_event, 3}]
      {count, names} = Writes.max_writes(clause.body, ctx, 4, MapSet.new())
      assert length(names) == count
      count
    end

    test "three spellings of one write in an `Enum.each` count the same" do
      for fun <- [
            "&Ctx.delete_x/1",
            "&Ctx.delete_x(&1)",
            "fn x -> Ctx.delete_x(x) end",
            "&drop/1",
            "&drop(&1)"
          ] do
        helper = "defp drop(x), do: Ctx.delete_x(x)"

        assert writes("Enum.each(p, #{fun})", helper) == 1
        assert writes("Ctx.update_y(p)\nEnum.each(p, #{fun})", helper) == 2
      end
    end

    test "a capture without a write counts nothing" do
      for fun <- ["& &1.id", "&(&1 / 2)", "&Ctx.get_x/1", "&{&1, Ctx.get_x(&1)}"],
          do: assert(writes("Enum.map(p, #{fun})") == 0)
    end

    test "one clause of `receive` runs, or its `after`" do
      assert writes("""
             receive do
               :a -> Ctx.update_a(p)
               :b -> Ctx.update_b(p)
             after
               10 -> Ctx.update_c(p)
             end
             """) == 1

      assert writes("""
             receive do
               :a -> Ctx.update_a(p)
             end

             Ctx.update_b(p)
             """) == 2
    end

    test "one of the `rescue`, `catch` and `else` clauses of a `try` runs" do
      assert writes("""
             try do
               Ctx.get_a(p)
             rescue
               ArgumentError -> Ctx.update_a(p)
               KeyError -> Ctx.update_b(p)
             catch
               :exit, _ -> Ctx.update_c(p)
             else
               :a -> Ctx.update_d(p)
               :b -> Ctx.update_e(p)
             end
             """) == 1
    end

    test "the `do` part of a `try` adds to its `rescue` and its `after`" do
      assert writes("""
             try do
               Ctx.update_a(p)
             rescue
               _ -> Ctx.update_b(p)
             end
             """) == 2

      assert writes("""
             try do
               Ctx.update_a(p)
             after
               Ctx.update_b(p)
             end
             """) == 2
    end

    test "the `rescue` clauses of a function are exclusive too, in the handler and in a helper" do
      rescues = """
      Ctx.get_a(p)
      rescue
        ArgumentError -> Ctx.update_a(p)
        KeyError -> Ctx.update_b(p)
      """

      assert writes(rescues) == 1
      assert writes("save(p)", "defp save(p) do\n#{rescues}\nend") == 1
      assert writes("Ctx.update_c(p)\nsave(p)", "defp save(p) do\n#{rescues}\nend") == 2
    end

    test "an own function by its full name counts what it does, else its name" do
      helper = "def save(p, _o \\\\ []), do: Ctx.update_a(Ctx.update_b(p))"

      for call <- ["save(p)", "__MODULE__.save(p)", "MyAppWeb.Page.save(p)"],
          do: assert(writes(call, helper) == 2)

      assert writes("Ctx.save(p)", helper) == 1
    end

    test "a function whose body a macro fills in counts nothing" do
      assert writes("save(p)", "def save(p), unquote(body)") == 0
    end

    test "a recursion ends" do
      helper = "defp save(p, n \\\\ 0), do: save(Ctx.update_a(p))"
      assert writes("save(p)", helper) == 1
    end
  end

  describe "write_call/2 with an index of the run" do
    @builders """
    defmodule MyApp.Ctx do
      def update_c(x), do: Ecto.Changeset.change(x)
      def save_c(x), do: MyApp.Repo.insert(x)
    end
    """

    test "a callee that writes nothing is no write; without the index the name decides" do
      index =
        @builders
        |> to_source_file("lib/ctx.ex")
        |> List.wrap()
        |> ProjectIndex.build(fn _funs -> MapSet.new() end)

      ctx = %{aliases: %{}, prefix: "MyApp.", writes: ~w(update save)}
      call = fn code -> Code.string_to_quoted!(code) end

      assert Writes.write_call(call.("MyApp.Ctx.update_c(x)"), Map.put(ctx, :index, index)) == nil

      assert Writes.write_call(call.("MyApp.Ctx.save_c(x)"), Map.put(ctx, :index, index)) ==
               "MyApp.Ctx.save_c"

      assert Writes.write_call(call.("MyApp.Ctx.update_c(x)"), ctx) == "MyApp.Ctx.update_c"
    end
  end
end
