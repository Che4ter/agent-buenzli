defmodule PhoenixGuardrails.Credo.NoRawErrorNearLoggerTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.NoRawErrorNearLogger

  defp check(code), do: code |> to_source_file() |> run_check(NoRawErrorNearLogger)

  test "flags a message bound to a variable before the Logger call" do
    """
    defmodule Sample do
      require Logger

      def run do
        work()
      rescue
        e in Postgrex.Error ->
          msg = Exception.message(e)
          Logger.error(msg)
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 8 end)
  end

  test "flags a rescued exception interpolated into a Logger call" do
    ~S'''
    defmodule Sample do
      require Logger

      def run do
        work()
      rescue
        err -> Logger.warning("failed: #{inspect(err)}")
      end
    end
    '''
    |> check()
    |> assert_issue()
  end

  test "accepts the describer, the struct name, functions without Logger, and Exception.message inside Logger (NoRawErrorInLogger's)" do
    ~S'''
    defmodule Sample do
      require Logger
      alias MyApp.ErrorText

      def a do
        work()
      rescue
        e -> Logger.error("failed: #{ErrorText.describe_error(e)} #{inspect(e.__struct__)}")
      end

      def b(e), do: Exception.message(e)

      def c do
        work()
      rescue
        e -> Logger.error(Exception.message(e))
      end
    end
    '''
    |> check()
    |> refute_issues()
  end

  test "a configured describer delegate is safe" do
    code = ~S'''
    defmodule Sample do
      require Logger
      alias MyApp.Notes.NoteServer.Util

      def touch(state) do
        write(state)
      rescue
        exception ->
          Logger.warning("heartbeat write failed: " <> Util.describe_error(exception))
          :ok
      end
    end
    '''

    code |> check() |> assert_issue()

    code
    |> to_source_file()
    |> run_check(NoRawErrorNearLogger,
      describers: [
        "MyApp.ErrorText.*",
        "MyApp.Notes.NoteServer.Util.describe_error"
      ]
    )
    |> refute_issues()
  end
end
