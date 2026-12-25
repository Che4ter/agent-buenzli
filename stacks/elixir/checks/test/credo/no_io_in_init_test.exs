defmodule Buenzli.Credo.NoIoInInitTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoIoInInit

  defp check(code),
    do:
      code
      |> to_source_file()
      |> run_check(NoIoInInit,
        placeholders: :allow,
        forbidden: ["MyApp.Repo.*", "File.*", "MyApp.Notes.*"]
      )

  test "flags a context read reached from init/1" do
    """
    defmodule Sample do
      use GenServer
      alias MyApp.Notes

      def init(code), do: {:ok, load(code)}
      defp load(code), do: Notes.get_note_by_share_code(code)
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 5 end)
  end

  test "accepts handle_continue and pure init" do
    """
    defmodule Sample do
      use GenServer
      alias MyApp.Repo

      def init(code), do: {:ok, %{code: code}, {:continue, :boot}}
      def handle_continue(:boot, state), do: {:noreply, Map.put(state, :row, Repo.get(X, 1))}
    end
    """
    |> check()
    |> refute_issues()
  end

  test "ignores non-GenServer modules and honours init-io-ok" do
    """
    defmodule Plain do
      def init(path), do: File.read!(path)
    end

    defmodule Sample do
      use GenServer
      # init-io-ok: reads one small config file that ships with the release
      def init(path), do: {:ok, File.read!(path)}
    end
    """
    |> check()
    |> refute_issues()
  end

  test "`use` is matched by the full module name: an alias of GenServer, not a namesake" do
    """
    defmodule Sample do
      alias GenServer, as: GS
      use GS

      def init(path), do: {:ok, File.read!(path)}
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 5 end)

    """
    defmodule Sample do
      alias MyApp.GenServer
      use GenServer

      def init(path), do: {:ok, File.read!(path)}
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a capture stored as data is not a call; an invoked one is" do
    """
    defmodule Sample do
      use GenServer
      alias MyApp.Notes

      def init(opts) do
        state = %{
          sweep_fun: Keyword.get(opts, :sweep_fun, &sweep/1),
          other: &sweep/1,
          task: nil
        }

        {:ok, state, {:continue, :boot}}
      end

      def init_eager(opts), do: Enum.each(opts, &sweep/1)

      defp sweep(_), do: Notes.delete_expired_invites()
    end
    """
    |> check()
    |> refute_issues()

    """
    defmodule Sample do
      use GenServer
      alias MyApp.Notes

      def init(opts) do
        Enum.each(opts, &sweep/1)
        {:ok, %{}}
      end

      defp sweep(_), do: Notes.delete_expired_invites()
    end
    """
    |> check()
    |> assert_issue()
  end

  test "alias __MODULE__.X does not crash the check and resolves to the module" do
    """
    defmodule Outer do
      use GenServer
      alias __MODULE__.State
      alias __MODULE__.{Store, Other}

      def init(opts), do: {:ok, State.new(opts), Store.load(), Other.load()}
    end
    """
    |> to_source_file()
    |> run_check(NoIoInInit, placeholders: :allow, forbidden: ["Outer.Store.*"])
    |> assert_issue(fn issue -> assert issue.line_no == 6 end)
  end

  test "a repo's config/0 reads the application env, it is no IO" do
    """
    defmodule Sample do
      use GenServer
      alias MyApp.Repo

      def init(opts) do
        connect = Keyword.get_lazy(opts, :connect, &Repo.config/0)
        {:ok, {connect, Repo.config()[:database]}}
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "another function of the repo, config/1 and a config/0 outside a repo are still reported" do
    """
    defmodule Sample do
      use GenServer
      alias MyApp.Repo
      alias MyApp.Notes

      def init(opts) do
        one = Keyword.get_lazy(opts, :one, &Repo.all_rows/0)
        {:ok, {one, Repo.config(:pool), Notes.config()}}
      end
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 3 end)
  end

  test "a marked repo call next to config/0 honours init-io-ok" do
    """
    defmodule Sample do
      use GenServer
      alias MyApp.Repo

      # init-io-ok: the server must not start without the row
      def init(_opts), do: {:ok, {Repo.config(), Repo.one(Row)}}
    end
    """
    |> check()
    |> refute_issues()
  end
end
