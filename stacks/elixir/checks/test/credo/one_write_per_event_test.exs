defmodule Buenzli.Credo.OneWritePerEventTest do
  use Credo.Test.Case

  alias Buenzli.Credo.OneWritePerEvent

  defp check(code),
    do: code |> to_source_file() |> run_check(OneWritePerEvent, placeholders: :allow)

  test "flags two context writes on one path, also through a local helper" do
    """
    defmodule Sample do
      alias MyApp.Projects

      def handle_event("save", params, socket) do
        {:ok, item} = Projects.update_item(socket.assigns.item, params)
        {:noreply, link(socket, item)}
      end

      defp link(socket, item) do
        {:ok, _} = Projects.put_link(item, socket.assigns.target)
        socket
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.message =~ "2 context writes" end)
  end

  test "an upload's handle_progress/3 is one user action too" do
    """
    defmodule Sample do
      alias MyApp.Projects

      def handle_progress(:avatar, entry, socket) when entry.done? do
        {:ok, item} = Projects.update_item(socket.assigns.item, %{})
        {:ok, _} = Projects.put_link(item, entry.client_name)
        {:noreply, socket}
      end

      def handle_progress(:avatar, _entry, socket), do: {:noreply, socket}
    end
    """
    |> check()
    |> assert_issue(fn issue ->
      assert issue.line_no == 4
      assert issue.message =~ "handle_progress :avatar makes 2 context writes"
    end)
  end

  test "counts exclusive branches as their maximum" do
    """
    defmodule Sample do
      alias MyApp.Projects

      def handle_event("save", %{"new" => "true"} = params, socket) do
        case params do
          %{"id" => _} -> Projects.update_item(socket, params)
          _ -> Projects.create_item(socket, params)
        end

        if params["x"], do: Projects.delete_item(socket), else: Projects.save_item(socket)
        {:noreply, socket}
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.message =~ "2 context writes" end)
  end

  test "accepts one write, reads, web calls and a marked handler" do
    """
    defmodule Sample do
      alias MyApp.Projects

      def handle_event("save", params, socket) do
        _ = Projects.get_item!(params["id"])
        _ = MyAppWeb.Flash.put_saved(socket)

        case Projects.update_item(socket, params) do
          {:ok, _} -> {:noreply, socket}
          {:error, _} -> {:noreply, socket}
        end
      end

      # multi-write-ok: the second write is a fire-and-forget audit entry
      def handle_event("go", _, socket) do
        Projects.update_item(socket, %{})
        Projects.mark_seen(socket)
        {:noreply, socket}
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "two captures picked by an if and called once are one write" do
    """
    defmodule Sample do
      alias MyApp.Catalog

      def handle_event("confirm_copy", _params, socket) do
        copy =
          if socket.assigns.has?,
            do: &Catalog.replace_evaluation_set/3,
            else: &Catalog.copy_evaluation_set/3

        with {:ok, _} <- copy.(socket.assigns.scope, Catalog.get_evaluation_set!(1), nil) do
          {:noreply, socket}
        end
      end

      def handle_event("two", _params, socket) do
        {:ok, _} = Catalog.copy_evaluation_set(1, 2, 3)
        Enum.each([1], &Catalog.delete_set/1)
        {:noreply, socket}
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.message =~ "\"two\"" end)
  end

  test "apply_ then reply_ in one handle_event is two writes" do
    """
    defmodule Sample do
      alias MyApp.Projects

      def handle_event("go", params, socket) do
        Projects.Rename.apply(params)
        Projects.ReviewThreads.reply(params)
        {:noreply, socket}
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.message =~ "apply" end)
  end

  test "register_ then deliver_ is two writes" do
    """
    defmodule Sample do
      alias MyApp.Notes

      def handle_event("go", params, socket) do
        Notes.register_helper(params)
        Notes.deliver_message(params)
        {:noreply, socket}
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "the example config passes the same write prefixes as the defaults of all write checks" do
    {config, _} = Code.eval_file("config.credo.exs.example")

    for check <- [
          OneWritePerEvent,
          Buenzli.Credo.SwallowedChangesetError,
          Buenzli.Credo.BangInEvent,
          Buenzli.Credo.CatchAllElse
        ] do
      prefixes =
        for %{checks: %{extra: extra}} <- config.configs,
            {^check, params} <- extra,
            do: params[:write_prefixes]

      assert [list] = prefixes
      assert list == OneWritePerEvent.param_defaults()[:write_prefixes]
      assert list == check.param_defaults()[:write_prefixes]
    end
  end
end
