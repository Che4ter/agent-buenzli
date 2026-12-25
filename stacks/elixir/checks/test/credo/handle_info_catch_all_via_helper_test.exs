defmodule Buenzli.Credo.HandleInfoCatchAllViaHelperTest do
  # Sets BUENZLI_BASELINE_FILE (a VM-wide env var read by Baseline.path/0) in one test, so
  # no other test module may run at the same time.
  use Credo.Test.Case, async: false

  alias Buenzli.Credo.HandleInfoCatchAllViaHelper

  defp run(source, params \\ []) do
    source
    |> to_source_file()
    |> run_check(HandleInfoCatchAllViaHelper, Keyword.merge([placeholders: :allow], params))
  end

  test "a catch-all that returns noreply without the helper reports, citing OTP-17" do
    [issue] =
      run("""
      defmodule MyApp.Server do
        def handle_info(:ping, state), do: {:noreply, state}
        def handle_info(_msg, state), do: {:noreply, state}
      end
      """)

    assert issue.message =~ "OTP-17"
    assert issue.message =~ "MyApp.Messages.ignore"
    assert issue.line_no == 3
  end

  test "a named catch-all that only logs reports, a block body too" do
    assert [_, _] =
             run("""
             defmodule MyApp.Server do
               def handle_info(msg, state) do
                 Logger.debug(inspect(msg))
                 {:noreply, state}
               end

               defp handle_info(other, state) do
                 {:noreply, state}
               end
             end
             """)
  end

  test "a catch-all that calls the helper passes, also through an alias" do
    assert [] ==
             run("""
             defmodule MyApp.Server do
               def handle_info(msg, state), do: MyApp.Messages.ignore(msg, state)
             end
             """)

    assert [] ==
             run("""
             defmodule MyApp.Server do
               alias MyApp.Messages
               def handle_info(msg, state), do: Messages.ignore(msg, state)
             end
             """)
  end

  test "the helper is a param" do
    source = """
    defmodule MyApp.Server do
      def handle_info(msg, state), do: Other.Helper.drop(msg, state)
    end
    """

    assert [_] = run(source)
    assert [] == run(source, helper: {Other.Helper, :drop})
  end

  test "the helper may be a list of {module, function}" do
    source = """
    defmodule MyApp.Server do
      def handle_info(msg, state), do: Other.Helper.drop(msg, state)
    end
    """

    other = """
    defmodule MyApp.Server do
      def handle_info(msg, state), do: Third.Helper.skip(msg, state)
    end
    """

    list = [helper: [{MyApp.Messages, :ignore}, {Other.Helper, :drop}]]

    assert [] == run(source, list)
    assert [] == run(other, helper: [{Other.Helper, :drop}, {Third.Helper, :skip}])

    assert [issue] = run(other, list)
    assert issue.message =~ "MyApp.Messages.ignore"
    assert issue.message =~ "Other.Helper.drop"
  end

  test "a bad or empty helper: gives one issue on line 1 naming the param" do
    source = """
    defmodule MyApp.Server do
      def handle_info(msg, state), do: MyApp.Messages.ignore(msg, state)
    end
    """

    for bad <- [[], :ignore, "MyApp.Messages.ignore", [{MyApp.Messages, :ignore}, :x]] do
      assert [%{line_no: 1, message: message}] = run(source, helper: bad)
      assert message =~ ":helper"
    end
  end

  test "a single {module, function} keeps working and an empty list accepts no helper" do
    source = """
    defmodule MyApp.Server do
      def handle_info(msg, state), do: MyApp.Messages.ignore(msg, state)
    end
    """

    assert [] == run(source, helper: {MyApp.Messages, :ignore})
    assert [_] = run(source, helper: [])
  end

  test "storing or rescheduling the message through a remote call still reports" do
    assert [_] =
             run("""
             defmodule MyApp.Server do
               def handle_info(msg, state), do: {:noreply, Map.put(state, :last, msg)}
             end
             """)

    assert [_] =
             run("""
             defmodule MyApp.Server do
               def handle_info(msg, state) do
                 Process.send_after(self(), msg, 0)
                 {:noreply, state}
               end
             end
             """)
  end

  test "Kernel data and control forms with the message do not count as a dispatch" do
    assert [_] =
             run("""
             defmodule MyApp.Server do
               def handle_info(msg, state) do
                 send(self(), msg)
                 {:noreply, put_elem(state, 0, msg)}
               end
             end
             """)
  end

  test "handing the message to a local call or a local pipe is a delegation" do
    assert [] ==
             run("""
             defmodule MyApp.Server do
               def handle_info(msg, state), do: dispatch_info(msg, state)
             end
             """)

    assert [] ==
             run("""
             defmodule MyApp.Server do
               def handle_info(msg, state), do: msg |> dispatch_info(state)
             end
             """)
  end

  test "an unused underscored name is a drop even when its body calls something" do
    assert [_] =
             run("""
             defmodule MyApp.Server do
               def handle_info(_msg, state), do: {:noreply, refresh(state)}
             end
             """)
  end

  test "a pass-through on_mount hook is exempt, unless exempt_on_mount is false" do
    source = """
    defmodule MyAppWeb.Hooks do
      defp handle_info(_msg, socket), do: {:cont, socket}
    end
    """

    assert [] == run(source)
    assert [_] = run(source, exempt_on_mount: false)
  end

  test "a {:cont, _} in the middle of the body does not exempt a clause that ends in noreply" do
    assert [_] =
             run("""
             defmodule MyApp.Server do
               def handle_info(_msg, state) do
                 _ = {:cont, state}
                 {:noreply, state}
               end
             end
             """)
  end

  test "a guarded clause, a specific pattern and other functions are not catch-alls" do
    assert [] ==
             run("""
             defmodule MyApp.Server do
               def handle_info(:tick, state), do: {:noreply, state}
               def handle_info({:down, _} = m, state), do: {:noreply, {m, state}}
               def handle_call(_msg, _from, state), do: {:reply, :ok, state}
             end
             """)
  end

  test "a catch-all with only a type guard reports; a value guard or the helper does not" do
    assert [%{line_no: 2}] =
             run("""
             defmodule MyApp.Server do
               def handle_info(msg, state) when is_tuple(msg), do: {:noreply, state}
             end
             """)

    assert [_] =
             run("""
             defmodule MyApp.Server do
               defp handle_info(msg, state) when is_tuple(msg) or is_atom(msg) do
                 {:noreply, state}
               end
             end
             """)

    assert [] ==
             run("""
             defmodule MyApp.Server do
               def handle_info(msg, state) when is_tuple(msg), do: MyApp.Messages.ignore(msg, state)
               def handle_info(msg, state) when msg == :x, do: {:noreply, state}
             end
             """)
  end

  describe "a local callee is judged by its own clauses" do
    test "a callee whose catch-all clause only returns is a drop behind a name" do
      assert [%{line_no: 2}] =
               run("""
               defmodule MyApp.Server do
                 def handle_info(msg, state), do: noop(msg, state)
                 defp noop(_msg, state), do: {:noreply, state}
               end
               """)

      assert [_] =
               run("""
               defmodule MyApp.Server do
                 def handle_info(msg, state), do: msg |> noop(state)
                 defp noop(m, state), do: {:noreply, Map.put(state, :last, m)}
               end
               """)
    end

    test "a callee whose catch-all clause calls the helper delegates" do
      assert [] ==
               run("""
               defmodule MyApp.Server do
                 def handle_info(msg, state), do: dispatch(msg, state)
                 defp dispatch(:tick, state), do: {:noreply, state}
                 defp dispatch(msg, state), do: MyApp.Messages.ignore(msg, state)
               end
               """)
    end

    test "a callee with only specific clauses dispatches" do
      assert [] ==
               run("""
               defmodule MyApp.Server do
                 def handle_info(msg, state), do: dispatch(msg, state)
                 defp dispatch(:tick, state), do: {:noreply, state}
                 defp dispatch({:down, _}, state), do: {:noreply, state}
               end
               """)
    end

    test "a variable clause with only type guards is a catch-all, one with a value guard is not" do
      assert [_] =
               run("""
               defmodule MyApp.Server do
                 def handle_info(msg, state), do: dispatch(msg, state)
                 defp dispatch(msg, state) when is_tuple(msg), do: {:noreply, state}
               end
               """)

      assert [_] =
               run("""
               defmodule MyApp.Server do
                 def handle_info(msg, state), do: dispatch(msg, state)
                 defp dispatch(msg, state) when is_tuple(msg) or is_atom(msg), do: {:noreply, state}
               end
               """)

      assert [] ==
               run("""
               defmodule MyApp.Server do
                 def handle_info(msg, state), do: dispatch(msg, state)
                 defp dispatch(msg, state) when msg == :tick, do: {:noreply, state}
               end
               """)
    end

    test "a callee with default arguments is read at its definition" do
      assert [_] =
               run("""
               defmodule MyApp.Server do
                 def handle_info(msg, state), do: d(msg, state)
                 defp d(_m, s, _x \\\\ 1), do: {:noreply, s}
               end
               """)

      assert [] ==
               run("""
               defmodule MyApp.Server do
                 def handle_info(msg, state), do: d(msg, state)
                 defp d(m, s, _x \\\\ 1), do: MyApp.Messages.ignore(m, s)
               end
               """)
    end

    test "a default on the message position itself is stripped before the catch-all test" do
      assert [_] =
               run("""
               defmodule MyApp.Server do
                 def handle_info(msg, state), do: d(msg, state)
                 defp d(_m \\\\ nil, s), do: {:noreply, s}
               end
               """)

      assert [] ==
               run("""
               defmodule MyApp.Server do
                 def handle_info(msg, state), do: d(msg, state)
                 defp d(m \\\\ nil, s), do: MyApp.Messages.ignore(m, s)
               end
               """)
    end

    test "a name defined only at an arity the call cannot reach is a drop, not an import" do
      assert [_] =
               run("""
               defmodule MyApp.Server do
                 def handle_info(msg, state), do: d(msg, state)
                 defp d(_m, s, _x), do: {:noreply, s}
               end
               """)
    end

    test "the chain is followed, and a loop between callees does not delegate" do
      assert [] ==
               run("""
               defmodule MyApp.Server do
                 def handle_info(msg, state), do: first(msg, state)
                 defp first(msg, state), do: second(msg, state)
                 defp second(msg, state), do: MyApp.Messages.ignore(msg, state)
               end
               """)

      assert [_] =
               run("""
               defmodule MyApp.Server do
                 def handle_info(msg, state), do: first(msg, state)
                 defp first(msg, state), do: second(msg, state)
                 defp second(msg, state), do: first(msg, state)
               end
               """)
    end

    test "the message may sit at another position of the callee" do
      assert [_] =
               run("""
               defmodule MyApp.Server do
                 def handle_info(msg, state), do: noop(state, msg)
                 defp noop(state, _msg), do: {:noreply, state}
               end
               """)
    end
  end

  test "the baseline applies" do
    {file, dir} = baseline_file(%{"HandleInfoCatchAllViaHelper" => %{"lib/x.ex" => 3}})
    System.put_env("BUENZLI_BASELINE_FILE", file)

    try do
      source = "defmodule X do\n  def handle_info(_m, s), do: {:noreply, s}\nend\n"

      assert [issue] =
               source
               |> to_source_file("lib/x.ex")
               |> run_check(HandleInfoCatchAllViaHelper, placeholders: :allow)

      assert issue.message =~ "baseline"
    after
      System.delete_env("BUENZLI_BASELINE_FILE")
      File.rm_rf!(dir)
    end
  end

  defp baseline_file(map) do
    dir = Path.join(System.tmp_dir!(), "hi_baseline_#{System.unique_integer([:positive])}")
    File.mkdir_p!(dir)
    file = Path.join(dir, "baseline.exs")
    File.write!(file, inspect(map))
    {file, dir}
  end

  test "an Erlang module as helper works, and one that is not called is reported" do
    code = fn body ->
      "defmodule MyApp.Server do\n  def handle_info(msg, s), do: #{body}\nend\n"
    end

    assert [] = run(code.(":my_mod.ignore(msg, s)"), helper: {:my_mod, :ignore})

    assert [issue] = run(code.("{:noreply, s}"), helper: {:my_mod, :ignore})
    assert issue.message =~ ":my_mod.ignore(message, state)"
  end

  describe "a helper still at the MyApp placeholder" do
    @two_drops """
    defmodule Acme.Server do
      def handle_info(_msg, state), do: {:noreply, state}
      defp handle_info(_other, state), do: {:noreply, state}
    end
    """

    test "is one issue on line 1 instead of a hit per clause" do
      for params <- [[], [helper: [{Acme.Messages, :ignore}, {MyApp.Messages, :ignore}]]] do
        assert [%{line_no: 1, message: message}] =
                 @two_drops
                 |> to_source_file()
                 |> run_check(HandleInfoCatchAllViaHelper, params)

        assert message =~ ":helper"
        assert message =~ "placeholder"
      end
    end

    test "reports once per run, not once per file" do
      files = to_source_files([@two_drops, String.replace(@two_drops, "Server", "Other")])
      assert [_] = run_check(files, HandleInfoCatchAllViaHelper)
    end

    test "a named helper reports each clause, placeholders: :allow too" do
      assert [_, _] = run(@two_drops, helper: {Acme.Messages, :ignore})
      assert [_, _] = run(@two_drops)
    end

    test "a one-file run/2 (the hook) says the same" do
      file = to_source_file(@two_drops)
      assert [%{line_no: 1}] = HandleInfoCatchAllViaHelper.run(file, [])
    end
  end
end
