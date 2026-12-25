defmodule Buenzli.Credo.OneWritePerEventTest do
  use Credo.Test.Case

  alias Buenzli.Credo.BangInEvent
  alias Buenzli.Credo.OneWritePerEvent
  alias Buenzli.Credo.SwallowedChangesetError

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
          BangInEvent,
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

    # advisory, so not in the example; its default is the same list
    assert SwallowedChangesetError.param_defaults()[:write_prefixes] ==
             OneWritePerEvent.param_defaults()[:write_prefixes]
  end

  for alias_lines <- [
        "alias MyApp.Projects\n  alias Projects.Tasks",
        "alias MyApp.Projects\n  alias Projects.{Tasks, Notes}",
        "alias MyApp.Projects.Tasks, as: Tasks, warn: false",
        "alias MyApp.Projects.Other, warn: false, as: Tasks"
      ] do
    test "two writes through #{inspect(alias_lines)} are reported" do
      """
      defmodule Sample do
        #{unquote(alias_lines)}

        def handle_event("go", params, socket) do
          Tasks.create_task(params)
          Tasks.update_task(params)
          {:noreply, socket}
        end
      end
      """
      |> check()
      |> assert_issue()
    end
  end

  describe "a callee that writes nothing, over the run" do
    @secrets """
    defmodule MyApp.Secrets do
      import Ecto.Changeset

      def update_secret(secret, attrs), do: secret |> cast(attrs, [:name]) |> apply_action(:update)
      def put_errors(changeset, message), do: add_error(changeset, :name, message)
      def save_secret(secret), do: MyApp.Repo.insert(secret)
    end
    """

    defp check_run(body, extra \\ @secrets) do
      live = """
      defmodule MyAppWeb.Live do
        alias MyApp.Hubs
        alias MyApp.Secrets

        def handle_event("go", params, socket) do
          #{body}
          {:noreply, socket}
        end
      end
      """

      [live, extra]
      |> Enum.with_index(fn code, n -> to_source_file(code, "lib/file_#{n}.ex") end)
      |> run_check(OneWritePerEvent, placeholders: :allow)
    end

    test "a builder of a changeset or struct is no write" do
      """
      {:ok, secret} = Secrets.update_secret(%MyApp.Secret{}, params)
      changeset = Secrets.put_errors(secret, "taken")
      Hubs.delete_secret(socket.assigns.hub, changeset)
      """
      |> check_run()
      |> refute_issues()
    end

    test "a callee that writes and one outside the run count" do
      """
      {:ok, secret} = Secrets.save_secret(params)
      Hubs.delete_secret(socket.assigns.hub, secret)
      """
      |> check_run()
      |> assert_issue(fn issue -> assert issue.message =~ "2 context writes" end)
    end

    test "two writes in exclusive branches stay one" do
      """
      if params["new"], do: Secrets.save_secret(params), else: Hubs.update_secret(params)
      """
      |> check_run()
      |> refute_issues()
    end
  end
end
