defmodule Buenzli.Credo.CommonWritesTest do
  use Credo.Test.Case

  alias Buenzli.Credo.{BangInEvent, CatchAllElse, OneWritePerEvent, SwallowedChangesetError}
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
end
