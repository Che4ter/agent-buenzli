defmodule Buenzli.Credo.NoRawErrorInLoggerTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoRawErrorInLogger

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

  defp check(code), do: code |> to_source_file() |> run_check(NoRawErrorInLogger)

  test "atom-guarded reason passes" do
    """
    defmodule Sample do
      require Logger

      def run(result) do
        case result do
          {:error, reason} when is_atom(reason) -> Logger.error("failed: \#{inspect(reason)}")
          {:error, reason} when reason in [:enoent, :eacces] -> Logger.warning(inspect(reason))
          _ -> :ok
        end
      end

      def head(reason) when is_atom(reason), do: Logger.error("x \#{inspect(reason)}")
    end
    """
    |> check()
    |> refute_issues()
  end

  test "literal atom clause passes" do
    """
    defmodule Sample do
      require Logger

      def run(result) do
        case result do
          {:error, reason = :enoent} -> Logger.error("failed: \#{inspect(reason)}")
          {:error, :timeout = reason} -> Logger.error("failed: \#{inspect(reason)}")
          _ -> :ok
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "unguarded reason is reported" do
    """
    defmodule Sample do
      require Logger

      def run(result) do
        case result do
          {:error, reason} -> Logger.error("failed: \#{inspect(reason)}")
          _ -> :ok
        end
      end

      def other(reason) when is_binary(reason), do: Logger.error(inspect(reason))
      def third(reason) when is_atom(reason) or is_map(reason), do: Logger.error(inspect(reason))
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 3 end)
  end

  test "struct reason is reported" do
    """
    defmodule Sample do
      require Logger

      def run(result) do
        case result do
          {:error, %Ecto.Changeset{} = reason} -> Logger.error(inspect(reason))
          {:error, reason} when is_atom(reason) -> :ok
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "case clause on an atom literal passes" do
    """
    defmodule Sample do
      require Logger

      def run(reason) do
        case reason do
          :enoent -> Logger.error("failed: \#{inspect(reason)}")
          other when is_atom(other) -> Logger.error(inspect(reason))
          _ -> :ok
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a case clause on a variable that is not proven is reported" do
    """
    defmodule Sample do
      require Logger

      def run(reason) do
        case reason do
          {:error, _} -> Logger.error("failed: \#{inspect(reason)}")
          _ -> :ok
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "an inner clause that rebinds an atom-proven reason is reported" do
    """
    defmodule Sample do
      require Logger

      def a(reason) when is_atom(reason) do
        case fetch() do
          {:error, reason} -> Logger.error(inspect(reason))
          :ok -> Logger.error(inspect(reason))
        end
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 6 end)
  end

  test "is_atom or is_nil, and a ~w atom list, prove an atom" do
    """
    defmodule Sample do
      require Logger

      def a(reason) when is_atom(reason) or is_nil(reason), do: Logger.error(inspect(reason))
      def b(reason) when reason in ~w(a b)a, do: Logger.error(inspect(reason))
      def c(reason) when is_boolean(reason), do: Logger.error(inspect(reason))
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a `<-` rebinding in with or for shadows an atom-proven reason" do
    """
    defmodule Sample do
      require Logger

      def a(reason) when is_atom(reason) do
        with {:error, reason} <- fetch() do
          Logger.error(inspect(reason))
        end
      end

      def b(reason) when is_atom(reason) do
        for {:error, reason} <- fetch() do
          Logger.error(inspect(reason))
        end
      end
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert Enum.map(issues, & &1.line_no) == [6, 12] end)
  end

  test "a `<-` that does not bind the reason keeps the proof" do
    """
    defmodule Sample do
      require Logger

      def a(reason) when is_atom(reason) do
        with {:ok, row} <- fetch() do
          Logger.error(inspect(reason))
          row
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  describe "safe_reason_calls" do
    defp logger(code, params \\ []),
      do: code |> to_source_file() |> run_check(NoRawErrorInLogger, params)

    test "a File call's error reason passes by default (case and with else)" do
      """
      defmodule Sample do
        require Logger

        def a(path) do
          case File.read(path) do
            {:ok, body} -> body
            {:error, reason} -> Logger.warning("read: \#{inspect(reason)}")
          end
        end

        def b(path) do
          with {:ok, body} <- File.read(path), {:ok, _} <- File.stat(path) do
            body
          else
            {:error, reason} -> Logger.error("read: \#{inspect(reason)}")
          end
        end

        def c(path) do
          case path |> File.read() do
            {:error, reason} -> Logger.error(inspect(reason))
            _ -> :ok
          end
        end
      end
      """
      |> logger()
      |> refute_issues()
    end

    test "a `<-` generator on a File call binding {:error, reason} passes" do
      """
      defmodule Sample do
        require Logger

        def a(path) do
            with {:error, reason} <- File.rm(path), do: Logger.error(inspect(reason))
        end
      end
      """
      |> logger()
      |> refute_issues()
    end

    test "a with else is not covered when one generator calls an unlisted module" do
      """
      defmodule Sample do
        require Logger

        def a(path, cs) do
          with {:ok, body} <- File.read(path), {:ok, row} <- Repo.insert(cs) do
            {body, row}
          else
            {:error, reason} -> Logger.error(inspect(reason))
          end
        end
      end
      """
      |> logger()
      |> assert_issue()
    end

    test "a listed module's reason passes, an unlisted one is reported" do
      code = """
      defmodule Sample do
        require Logger

        def a(doc, op) do
          case Doc.Editor.apply(doc, op) do
            {:error, reason} -> Logger.error(inspect(reason))
            other -> other
          end
        end
      end
      """

      code |> logger(safe_reason_calls: ["Doc.Editor"]) |> refute_issues()
      code |> logger() |> assert_issue()
    end

    test "a longer module name is not covered, a submodule is" do
      """
      defmodule Sample do
        require Logger

        def a(x) do
          case FileStore.put(x) do
            {:error, reason} -> Logger.error(inspect(reason))
          end
        end

        def b(x) do
          case MyApp.File.read(x) do
            {:error, reason} -> Logger.error(inspect(reason))
          end
        end
      end
      """
      |> logger()
      |> assert_issues(fn issues -> assert length(issues) == 2 end)

      """
      defmodule Sample do
        require Logger

        def c(x) do
          case File.Stream.read(x) do
            {:error, reason} -> Logger.error(inspect(reason))
          end
        end
      end
      """
      |> logger()
      |> refute_issues()
    end

    test "a rebinding after the safe call is reported again" do
      """
      defmodule Sample do
        require Logger

        def a(path, cs) do
          with {:ok, _body} <- File.read(path) do
            :ok
          else
            {:error, reason} ->
              case Repo.insert(cs) do
                {:error, reason} -> Logger.error(inspect(reason))
                ok -> ok
              end
          end
        end
      end
      """
      |> logger()
      |> assert_issue()
    end

    test "an aliased call matches the full module name" do
      """
      defmodule Sample do
        require Logger
        alias MyApp.Docs.Editor

        def a(doc, op) do
          case Editor.apply(doc, op) do
            {:error, reason} -> Logger.error(inspect(reason))
            other -> other
          end
        end
      end
      """
      |> logger(safe_reason_calls: ["MyApp.Docs.Editor"])
      |> refute_issues()
    end

    test "a Repo call's reason is still reported" do
      """
      defmodule Sample do
        require Logger

        def a(cs) do
          case Repo.insert(cs) do
            {:error, reason} -> Logger.error(inspect(reason))
            ok -> ok
          end
        end
      end
      """
      |> logger()
      |> assert_issue()
    end

    test "a reason bound outside {:error, _} is not covered" do
      """
      defmodule Sample do
        require Logger

        def a(path) do
          case File.read(path) do
            reason -> Logger.error(inspect(reason))
          end
        end
      end
      """
      |> logger()
      |> assert_issue()
    end

    test "a rebinding by `=` in the clause body is reported again" do
      """
      defmodule Sample do
        require Logger

        def a(p, cs) do
          with {:error, reason} <- File.read(p) do
            reason = Repo.insert(cs)
            Logger.error(inspect(reason))
          end
        end

        def b(p, cs) do
          case File.read(p) do
            {:error, reason} ->
              {:error, reason} = Repo.insert(cs)
              Logger.error(inspect(reason))
          end
        end
      end
      """
      |> logger()
      |> assert_issues(fn issues -> assert length(issues) == 2 end)
    end

    test "a module atom entry works like its name" do
      """
      defmodule Sample do
        require Logger

        def a(doc, op) do
          case Doc.Editor.apply(doc, op) do
            {:error, reason} -> Logger.error(inspect(reason))
            other -> other
          end
        end
      end
      """
      |> logger(safe_reason_calls: [Doc.Editor])
      |> refute_issues()
    end

    test "an entry that is neither a module nor a string is a config error naming the param" do
      assert_raise ArgumentError, ~r/safe_reason_calls/, fn ->
        """
        defmodule Sample do
          require Logger
          def a(r), do: Logger.error(inspect(r))
        end
        """
        |> to_source_file()
        |> NoRawErrorInLogger.run(safe_reason_calls: [42])
      end
    end

    test "a `for` generator is not covered (its elements are no error return)" do
      """
      defmodule Sample do
        require Logger

        def a(d) do
          for {:error, reason} <- Doc.Editor.results(d), do: Logger.error(inspect(reason))
        end
      end
      """
      |> logger(safe_reason_calls: ["Doc.Editor"])
      |> assert_issue()
    end
  end

  describe "describe: and safe_reason_calls: {Module, :fun}" do
    @code """
    defmodule Sample do
      require Logger
      def run(reason), do: Logger.warning("failed: \#{inspect(reason)}")
    end
    """

    test "the default message is neutral, with no MyApp placeholder" do
      [issue] = run_check(to_source_file(@code), NoRawErrorInLogger)

      assert issue.message ==
               "inspect(reason) in a Logger call: use the project's error-kind helper."

      refute issue.message =~ "MyApp"
    end

    test "the describe param is the message's helper" do
      [issue] =
        run_check(to_source_file(@code), NoRawErrorInLogger,
          describe: "MyApp.ErrorText.describe_error/1"
        )

      assert issue.message =~ "use MyApp.ErrorText.describe_error/1."
    end

    @tuple_code """
    defmodule Sample do
      require Logger

      def a(doc, op) do
        case Doc.Editor.apply(doc, op) do
          {:error, reason} -> Logger.error(inspect(reason))
          other -> other
        end
      end

      def b(doc, op) do
        case Doc.Editor.save(doc, op) do
          {:error, reason} -> Logger.error(inspect(reason))
          other -> other
        end
      end
    end
    """

    test "a {Module, :fun} entry covers that function only, in atom and string form" do
      for entry <- [{Doc.Editor, :apply}, {"Doc.Editor", :apply}] do
        [issue] =
          run_check(to_source_file(@tuple_code), NoRawErrorInLogger, safe_reason_calls: [entry])

        assert issue.line_no == 13
      end

      assert [] ==
               run_check(to_source_file(@tuple_code), NoRawErrorInLogger,
                 safe_reason_calls: [Doc.Editor]
               )
    end

    test "a malformed tuple entry is a config error" do
      assert_raise ArgumentError, ~r/safe_reason_calls/, fn ->
        NoRawErrorInLogger.run(to_source_file(@code), safe_reason_calls: [{Doc.Editor, "apply"}])
      end
    end
  end

  test "piped calls are read like the direct ones" do
    for body <- [
          "\"failed: \#{inspect(error)}\" |> Logger.error()",
          "Logger.error(\"failed: \#{error |> inspect()}\")"
        ] do
      "defmodule Sample do\n  require Logger\n  def run(error), do: #{body}\nend\n"
      |> to_source_file()
      |> run_check(NoRawErrorInLogger)
      |> assert_issue()
    end
  end

  test "a piped Exception.message of an atom-bound variable is accepted" do
    """
    defmodule Sample do
      require Logger

      def run(x) do
        case x do
          {:error, reason} when is_atom(reason) ->
            Logger.error("failed: \#{reason |> Exception.message()}")
        end
      end
    end
    """
    |> to_source_file()
    |> run_check(NoRawErrorInLogger)
    |> refute_issues()
  end
end
