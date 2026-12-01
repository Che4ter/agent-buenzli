defmodule PhoenixGuardrails.Credo.NoBareGetStateSyncInTestsTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.NoBareGetStateSyncInTests

  defp run(code, params \\ []) do
    """
    defmodule MyAppWeb.ThingLiveTest do
      use MyAppWeb.ConnCase

      test "t", %{view: view} do
    #{code}
      end
    end
    """
    |> to_source_file("test/my_app_web/thing_live_test.exs")
    |> run_check(NoBareGetStateSyncInTests, params)
  end

  test "flags a discarded :sys.get_state on a view pid, naming the default barrier" do
    [issue] = run("    _ = :sys.get_state(view.pid)")
    assert issue.message =~ "TEST-02"
    assert issue.message =~ "MyApp.TestSync.settle/2"
  end

  test "the barrier named in the message is a param" do
    [issue] = run("    _ = :sys.get_state(view.pid)", barrier: "MyApp.Sync.wait/1")
    assert issue.message =~ "MyApp.Sync.wait/1"
  end

  test "the barrier helper and reading the state are not flagged" do
    assert [] ==
             run("""
                 MyApp.TestSync.settle(view.pid)
                 state = :sys.get_state(view.pid)
                 assert :sys.get_state(view.pid).count == 1
             """)
  end

  test "a discarded get_state on something other than a .pid field is not flagged" do
    assert [] == run("    _ = :sys.get_state(server)")
  end

  test "a one-hop-ok marker with a reason exempts, one without does not" do
    assert [] ==
             run("""
                 # one-hop-ok: the view only handles the one message sent above
                 _ = :sys.get_state(view.pid)
             """)

    assert [_] = run("    # one-hop-ok:\n    _ = :sys.get_state(view.pid)")
    assert [_] = run("    # other-ok: reason\n    _ = :sys.get_state(view.pid)")
  end

  test "flags the bare statement, the piped form and an underscore-prefixed binding" do
    assert [%{line_no: 5}] = run("    :sys.get_state(view.pid)\n    :ok")
    assert [%{line_no: 5}] = run("    view.pid |> :sys.get_state()\n    :ok")
    assert [_] = run("    _state = :sys.get_state(view.pid)\n    :ok")
    assert [_] = run("    _ = view.pid |> :sys.get_state()")
  end

  test "a used result is not flagged" do
    assert [] ==
             run("""
                 state = :sys.get_state(view.pid)
                 assert state.count == 1
                 assert view.pid |> :sys.get_state() |> Map.get(:count) == 1
             """)
  end

  test "a one-hop-ok marker exempts the bare and piped forms" do
    assert [] ==
             run("""
                 # one-hop-ok: one message to the view itself
                 :sys.get_state(view.pid)
                 :ok
             """)
  end

  describe "a value that is returned, not discarded" do
    defp run_module(body) do
      "defmodule MyAppWeb.ThingLiveTest do\n  use MyAppWeb.ConnCase\n#{body}\nend\n"
      |> to_source_file("test/my_app_web/thing_live_test.exs")
      |> run_check(NoBareGetStateSyncInTests)
    end

    test "the last expression of a helper is its value" do
      run_module("""
        defp state(view) do
          render(view)
          :sys.get_state(view.pid)
        end
      """)
      |> refute_issues()
    end

    test "the last expression of an fn body is its value" do
      run_module("""
        test "t", %{view: view} do
          assert eventually(fn ->
                   send(view.pid, :x)
                   :sys.get_state(view.pid)
                 end)
        end
      """)
      |> refute_issues()
    end

    test "a statement before the last one of a helper is still discarded" do
      run_module("""
        defp state(view) do
          :sys.get_state(view.pid)
          render(view)
        end
      """)
      |> assert_issue()
    end

    test "the last expression of a test body is discarded" do
      run_module("""
        test "t", %{view: view} do
          send(view.pid, :x)
          :sys.get_state(view.pid)
        end
      """)
      |> assert_issue()
    end
  end
end
