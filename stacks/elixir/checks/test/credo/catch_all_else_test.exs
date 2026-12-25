defmodule Buenzli.Credo.CatchAllElseTest do
  use Credo.Test.Case

  alias Buenzli.Credo.CatchAllElse
  alias Credo.Check.ConfigComment
  alias Credo.Check.ConfigCommentFinder
  alias Credo.Execution
  alias Credo.Execution.ExecutionIssues

  defp check(code), do: check(code, scope: :any)
  defp check(%Credo.SourceFile{} = file, params), do: run_check(file, CatchAllElse, params)
  defp check(code, params), do: code |> to_source_file() |> check(params)

  @writing [scope: :writing, context_prefix: "Demo.", write_prefixes: ["create", "update"]]

  test "flags a lone `_ ->` else" do
    """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- fetch(id) do
          row
        else
          _ -> :error
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "flags `{:error, _} ->` that discards the reason" do
    """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- fetch(id) do
          row
        else
          {:error, _} -> :error
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "flags `{:error, _reason} ->` with an underscore-prefixed name" do
    """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- fetch(id) do
          row
        else
          {:error, _reason} -> :error
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "flags a trailing `_ ->` in a multi-clause else" do
    """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- fetch(id) do
          row
        else
          {:error, :not_found} -> :gone
          _other -> :error
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "flags a trailing `{:error, _} ->` in a multi-clause else" do
    """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- fetch(id) do
          row
        else
          {:error, :not_found} -> :gone
          {:error, _} -> :error
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "accepts named reasons and a bound pass-through" do
    """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- fetch(id) do
          row
        else
          {:error, :not_found} -> :gone
          {:error, %Ecto.Changeset{} = changeset} -> {:invalid, changeset}
          {:error, reason} -> {:error, reason}
        end
      end

      def other(id) do
        with {:ok, row} <- fetch(id), do: row
      end

      def third(x) do
        case x do
          _ -> :ok
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "default scope: a read-only with is not reported" do
    """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- Demo.Accounts.get_user(id),
             {:ok, other} <- Demo.Accounts.list_users(row) do
          other
        else
          _ -> :error
        end
      end
    end
    """
    |> check(@writing)
    |> refute_issues()
  end

  test "default scope: a with whose head calls a write prefix is reported" do
    """
    defmodule Sample do
      def run(attrs) do
        with {:ok, user} <- Demo.Accounts.create_user(attrs) do
          user
        else
          _ -> :error
        end
      end
    end
    """
    |> check(@writing)
    |> assert_issue()
  end

  test "default scope: a write two local hops deep is reported" do
    """
    defmodule Sample do
      def run(attrs) do
        with {:ok, user} <- step_one(attrs) do
          user
        else
          {:error, _} -> :error
        end
      end

      defp step_one(attrs), do: step_two(attrs)
      defp step_two(attrs), do: Demo.Accounts.update_user(attrs)
    end
    """
    |> check(@writing)
    |> assert_issue()
  end

  test "write_calls entry counts as a write" do
    code = """
    defmodule Sample do
      def run(attrs) do
        with {:ok, row} <- Demo.Repo.insert(attrs) do
          row
        else
          _ -> :error
        end
      end
    end
    """

    code |> check(@writing) |> refute_issues()
    code |> check(@writing ++ [write_calls: [{Demo.Repo, :insert}]]) |> assert_issue()
  end

  test "scope: :any reports a read-only with" do
    """
    defmodule Sample do
      def run(id) do
        with {:ok, row} <- Demo.Accounts.get_user(id) do
          row
        else
          _ -> :error
        end
      end
    end
    """
    |> check(scope: :any)
    |> assert_issue()
  end

  test "marker still silences a writing with" do
    source_file =
      to_source_file("""
      defmodule Sample do
        def run(attrs) do
          with {:ok, user} <- Demo.Accounts.create_user(attrs) do
            user
          else
            # credo:disable-for-next-line Buenzli.Credo.CatchAllElse
            _ -> :error
          end
        end
      end
      """)

    [issue] = run_check(source_file, CatchAllElse, @writing)
    {_file, comments} = ConfigCommentFinder.find_and_set_in_source_file(source_file)

    assert Enum.any?(comments, &ConfigComment.ignores_issue?(&1, issue))
  end

  test "a malformed write_calls entry is one config issue" do
    code = """
    defmodule Sample do
      def run(attrs), do: attrs
    end
    """

    code
    |> check(@writing ++ [write_calls: [{Demo.Repo, :insert, 1}]])
    |> assert_issue(fn issue ->
      assert issue.line_no == 1
      assert issue.message =~ "write_calls"
    end)

    code |> check(@writing ++ [write_calls: [{"Demo.Repo", :insert}]]) |> refute_issues()
  end

  test "a string module in write_calls counts as a write" do
    """
    defmodule Sample do
      def run(attrs) do
        with {:ok, row} <- Demo.Repo.insert(attrs) do
          row
        else
          _ -> :error
        end
      end
    end
    """
    |> check(@writing ++ [write_calls: [{"Demo.Repo", :insert}]])
    |> assert_issue()
  end

  describe "captures" do
    test "a capture of a write function that is only returned is not a call" do
      """
      defmodule Sample do
        def run(attrs) do
          with {:ok, row} <- build(attrs) do
            row
          else
            _ -> :error
          end
        end

        defp build(_attrs), do: {:ok, &Demo.Fields.create_one/1}
      end
      """
      |> check(@writing)
      |> refute_issues()
    end

    test "decision: a capture handed to a call that runs it is not a call either (known limit)" do
      """
      defmodule Sample do
        def run(rows) do
          with :ok <- Enum.each(rows, &Demo.Ctx.create_row/1) do
            :ok
          else
            _ -> :error
          end
        end
      end
      """
      |> check(@writing)
      |> refute_issues()
    end

    test "a write called through a local helper is still a write" do
      """
      defmodule Sample do
        def run(attrs) do
          with {:ok, row} <- build(attrs) do
            row
          else
            _ -> :error
          end
        end

        defp build(attrs), do: Demo.Fields.create_one(attrs)
      end
      """
      |> check(@writing)
      |> assert_issue()
    end
  end

  describe "clauses that drop the reason, and the marker" do
    test "an unused variable or unused {:error, reason} drops the reason like `_`" do
      """
      defmodule Sample do
        def a(id) do
          with {:ok, row} <- fetch(id) do
            row
          else
            err -> :error
          end
        end

        def b(id) do
          with {:ok, row} <- fetch(id) do
            row
          else
            {:error, reason} -> :error
          end
        end

        def c(id) do
          with {:ok, row} <- fetch(id) do
            row
          else
            err -> {:failed, err}
          end
        end

        def d(id) do
          with {:ok, row} <- fetch(id) do
            row
          else
            err when is_atom(err) -> :error
          end
        end
      end
      """
      |> check()
      |> assert_issues(fn issues ->
        assert issues |> Enum.map(& &1.line_no) |> Enum.sort() == [6, 14]
      end)
    end

    test "a catch-all before the last clause is reported" do
      """
      defmodule Sample do
        def run(id) do
          with {:ok, row} <- fetch(id) do
            row
          else
            _ -> :error
            {:error, :not_found} -> :missing
          end
        end
      end
      """
      |> check()
      |> assert_issue(fn issue -> assert issue.line_no == 6 end)
    end

    test "`# else-ok: <reason>` above the clause exempts it" do
      """
      defmodule Sample do
        def run(id) do
          with {:ok, row} <- fetch(id) do
            row
          else
            # else-ok: the parser input is untrusted; every failure is the same 400
            _ -> :error
          end
        end
      end
      """
      |> check()
      |> refute_issues()
    end
  end

  describe "which of CatchAllElse and NoCatchAllWithElse reports a site (both on defaults)" do
    @writes "Demo.Accounts.create_user(attrs)"
    @reads "Demo.Accounts.get_user(attrs)"
    @both [:catch_all_else, :no_catch_all_with_else]

    # {else clauses, the site is the first one, reported in a writing with, in a read-only with}
    @sites [
      {["_ -> :error"], [:catch_all_else], []},
      {["_reason -> :error"], [:catch_all_else], []},
      {["{:error, _} -> :error"], [:catch_all_else], []},
      {["{:error, _why} -> :error"], [:catch_all_else], []},
      {["{:error, why} -> :error"], [:catch_all_else], []},
      {["other -> :error"], @both, [:no_catch_all_with_else]},
      {["_ -> :error", ":x -> :x"], @both, [:no_catch_all_with_else]},
      {["_reason -> :error", ":x -> :x"], @both, [:no_catch_all_with_else]},
      {["{:error, _} -> :error", ":x -> :x"], @both, [:no_catch_all_with_else]},
      {["{:error, why} -> :error", ":x -> :x"], [:catch_all_else], []},
      {["other -> other"], [], []}
    ]

    defp reporters(head, clauses) do
      source_file =
        to_source_file("""
        defmodule Sample do
          def run(attrs) do
            with {:ok, row} <- #{head} do
              row
            else
              #{Enum.join(clauses, "\n        ")}
            end
          end
        end
        """)

      for {name, check, params} <- [
            {:catch_all_else, CatchAllElse,
             [context_prefix: "Demo.", write_prefixes: ["create"]]},
            {:no_catch_all_with_else, Buenzli.Credo.NoCatchAllWithElse, []}
          ],
          Enum.any?(run_check(source_file, check, params), &(&1.line_no == 6)),
          do: name
    end

    test "the split the two explanations describe" do
      wrong =
        for {clauses, writing, read_only} <- @sites,
            got = {reporters(@writes, clauses), reporters(@reads, clauses)},
            got != {writing, read_only},
            do: {clauses, got}

      assert wrong == []
    end
  end

  describe "a head call named like a write whose callee writes nothing (the run's index)" do
    @requests [scope: :writing, context_prefix: "Demo.", write_prefixes: ["request"]]

    defp adapter(body) do
      """
      defmodule Demo.Adapter do
        def request_opts(ref), do: #{body}
      end
      """
      |> to_source_file("lib/demo/adapter.ex")
    end

    defp caller(comment \\ "") do
      """
      defmodule Demo.Caller do
        def run(ref) do
          with {:ok, opts} <- Demo.Adapter.request_opts(ref) do
            opts
          else
            #{comment}
            _ -> :error
          end
        end
      end
      """
      |> to_source_file("lib/demo/caller.ex")
    end

    defp run_all(files, file, extra \\ []) do
      exec = Execution.build() |> Execution.put_source_files(files)
      assert :ok = CatchAllElse.run_on_all_source_files(exec, [file], @requests ++ extra)
      exec |> ExecutionIssues.get(file) |> Enum.map(& &1.line_no)
    end

    test "a read-only callee puts the with out of scope, with and without a filtered file list" do
      file = caller()
      assert run_all([file, adapter("%{ref: ref}")], file) == []
      assert run_all([file, adapter("Application.get_env(:demo, ref)")], file) == []
    end

    test "a callee that writes is reported" do
      file = caller()
      assert run_all([file, adapter("GenServer.call(Demo.Server, ref)")], file) == [7]
    end

    test "a callee that is not in the run, or a one-file run, is decided by name" do
      file = caller()
      assert run_all([file], file) == [7]
      assert run_all([file, adapter("Unknown.thing(ref)")], file) == [7]
      file |> check(@requests) |> assert_issue()
    end

    test "a write_calls entry counts whatever the callee does" do
      file = caller()
      calls = [write_calls: [{Demo.Adapter, :request_opts}]]
      assert run_all([file, adapter("%{ref: ref}")], file, calls) == [7]
    end

    test "the marker exempts a writing callee" do
      file = caller("# else-ok: the caller only needs success or failure")
      assert run_all([file, adapter("GenServer.call(Demo.Server, ref)")], file) == []
    end
  end
end
