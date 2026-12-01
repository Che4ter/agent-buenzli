defmodule PhoenixGuardrails.Credo.NoRawErrorInLoggerTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.NoRawErrorInLogger

  test "flags Exception.message inside a Logger call" do
    """
    defmodule Sample do
      require Logger
      def run(error), do: Logger.error("failed: \#{Exception.message(error)}")
    end
    """
    |> to_source_file()
    |> run_check(NoRawErrorInLogger)
    |> assert_issue()
  end

  test "flags inspect(reason) inside a Logger call" do
    """
    defmodule Sample do
      require Logger
      def run(reason), do: Logger.warning("failed: \#{inspect(reason)}")
    end
    """
    |> to_source_file()
    |> run_check(NoRawErrorInLogger)
    |> assert_issue()
  end

  for name <- ~w(error e exception changeset) do
    test "flags inspect(#{name}) inside a Logger call" do
      """
      defmodule Sample do
        require Logger
        def run(#{unquote(name)}), do: Logger.error("failed", detail: inspect(#{unquote(name)}))
      end
      """
      |> to_source_file()
      |> run_check(NoRawErrorInLogger)
      |> assert_issue(fn issue -> assert issue.trigger == "inspect(#{unquote(name)})" end)
    end
  end

  test "ignores inspect of another variable or of a field inside a Logger call" do
    """
    defmodule Sample do
      require Logger
      def run(key, error), do: Logger.info("seen \#{inspect(key)} \#{inspect(error.kind)}")
    end
    """
    |> to_source_file()
    |> run_check(NoRawErrorInLogger)
    |> refute_issues()
  end

  test "ignores describe_error and Exception.message outside Logger" do
    """
    defmodule Sample do
      require Logger
      def run(error), do: Logger.error("failed: \#{ErrorText.describe_error(error)}")
      def text(error), do: Exception.message(error)
    end
    """
    |> to_source_file()
    |> run_check(NoRawErrorInLogger)
    |> refute_issues()
  end
end
