defmodule Buenzli.Credo.NoApplicationPutEnvInTestsTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoApplicationPutEnvInTests

  defp run(source, params \\ []) do
    source
    |> to_source_file("test/my_app/thing_test.exs")
    |> run_check(NoApplicationPutEnvInTests, params)
  end

  test "flags Application.put_env, citing TEST-06" do
    [issue] =
      run("""
      defmodule MyApp.ThingTest do
        use ExUnit.Case
        test "t", do: Application.put_env(:my_app, :key, 1)
      end
      """)

    assert issue.message =~ "TEST-06"
    assert issue.trigger == "put_env"
  end

  test "test/test_helper.exs is suite setup before any test runs and is not reported" do
    source = "Application.put_env(:my_app, :key, 1)\nExUnit.start()\n"

    for file <- ["test/test_helper.exs", "apps/x/test/test_helper.exs"] do
      assert [] == source |> to_source_file(file) |> run_check(NoApplicationPutEnvInTests)
    end

    assert [_] =
             source
             |> to_source_file("test/support/test_helper_extra.exs")
             |> run_check(NoApplicationPutEnvInTests)
  end

  test "flags put_all_env and the arity-4 put_env" do
    assert [_, _] =
             run("""
             defmodule MyApp.ThingTest do
               test "a", do: Application.put_all_env(my_app: [key: 1])
               test "b", do: Application.put_env(:my_app, :key, 1, persistent: true)
             end
             """)
  end

  test "flags put_env inside a setup or on_exit anonymous function" do
    assert [_] =
             run("""
             defmodule MyApp.ThingTest do
               setup do
                 on_exit(fn -> Application.put_env(:my_app, :key, 1) end)
               end
             end
             """)
  end

  test "an exempt moduletag in the param list exempts the file; the default list is empty" do
    source = """
    defmodule MyApp.ThingTest do
      @moduletag :integration
      test "t", do: Application.put_env(:my_app, :key, 1)
    end
    """

    assert [_] = run(source)
    assert [] == run(source, exempt_moduletags: [:integration])
  end

  test "the keyword and list forms of @moduletag exempt like the atom form" do
    for tag <- [
          "integration: true",
          "[:integration]",
          "[:slow, :integration]",
          "[integration: true]"
        ] do
      source = """
      defmodule MyApp.ThingTest do
        @moduletag #{tag}
        test "t", do: Application.put_env(:my_app, :key, 1)
      end
      """

      assert [] == run(source, exempt_moduletags: [:integration]), tag
      assert [_] = run(source), tag
    end
  end

  test "a tag switched off, or another tag in the list, does not exempt" do
    for tag <- ["integration: false", "[:slow]", "[slow: true]"] do
      source = """
      defmodule MyApp.ThingTest do
        @moduletag #{tag}
        test "t", do: Application.put_env(:my_app, :key, 1)
      end
      """

      assert [_] = run(source, exempt_moduletags: [:integration]), tag
    end
  end

  test "another moduletag does not exempt" do
    assert [_] =
             run(
               """
               defmodule MyApp.ThingTest do
                 @moduletag :slow
                 test "t", do: Application.put_env(:my_app, :key, 1)
               end
               """,
               exempt_moduletags: [:integration]
             )
  end

  test "get_env, comments and strings are not flagged" do
    assert [] ==
             run("""
             defmodule MyApp.ThingTest do
               # Application.put_env is not used here
               test "t" do
                 Application.get_env(:my_app, :key)
                 assert "Application.put_env" != ""
               end
             end
             """)
  end

  test "flags delete_env and the Erlang :application.set_env/unset_env" do
    assert [_, _, _] =
             run("""
             defmodule MyApp.ThingTest do
               test "a", do: Application.delete_env(:my_app, :key)
               test "b", do: :application.set_env(:my_app, :key, 1)
               test "c", do: :application.unset_env(:my_app, :key)
             end
             """)
  end

  describe "restores and markers" do
    test "restore in on_exit is not reported" do
      assert [%{line_no: 5}] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   old = Application.get_env(:my_app, :key)
                   on_exit(fn -> Application.put_env(:my_app, :key, old) end)
                   Application.put_env(:my_app, :key, 1)
                   :ok
                 end
               end
               """)
    end

    test "delete_env in an after block of a key put in the same test is not reported" do
      assert [%{line_no: 4}] =
               run("""
               defmodule MyApp.ThingTest do
                 test "t" do
                   try do
                     Application.put_env(:my_app, :key, 1)
                   after
                     Application.delete_env(:my_app, :key)
                   end
                 end
               end
               """)
    end

    test "delete_env of a key put in the same test, inside on_exit, is not reported" do
      assert [%{line_no: 3}] =
               run("""
               defmodule MyApp.ThingTest do
                 test "t" do
                   Application.put_env(:my_app, :key, 1)
                   on_exit(fn -> Application.delete_env(:my_app, :key) end)
                 end
               end
               """)
    end

    test "a put without a restore is reported" do
      assert [_, _] =
               run("""
               defmodule MyApp.ThingTest do
                 test "t" do
                   Application.put_env(:my_app, :key, 1)
                   on_exit(fn -> Application.put_env(:my_app, :key, :other) end)
                 end
               end
               """)
    end

    test "a delete_env in on_exit of a key never put in the test is reported" do
      assert [_] =
               run("""
               defmodule MyApp.ThingTest do
                 test "t" do
                   on_exit(fn -> Application.delete_env(:my_app, :key) end)
                 end
               end
               """)
    end

    test "a restore of another key or of a new value is reported" do
      assert [_, _, _, _] =
               run("""
               defmodule MyApp.ThingTest do
                 test "a" do
                   old = Application.get_env(:my_app, :key)
                   on_exit(fn -> Application.put_env(:my_app, :other, old) end)
                 end

                 test "b" do
                   new = Application.get_env(:my_app, :key) |> Keyword.put(:z, 1)
                   on_exit(fn -> Application.put_env(:my_app, :key, new) end)
                 end

                 test "c" do
                   on_exit(fn -> Application.put_env(:my_app, :key, unsaved) end)
                 end

                 test "d" do
                   on_exit(fn -> Application.put_env(@app, :k, new_value) end)
                 end
               end
               """)
    end

    test "a restore in on_exit with a ref and in a try after block is not reported" do
      assert [] ==
               run("""
               defmodule MyApp.ThingTest do
                 test "a" do
                   old = Application.get_env(:my_app, :key)
                   on_exit(:restore, fn -> Application.put_env(:my_app, :key, old) end)
                 end

                 test "b" do
                   {:ok, old} = Application.fetch_env(:my_app, :key)

                   try do
                     :ok
                   after
                     Application.put_env(:my_app, :key, old)
                   end
                 end
               end
               """)
    end

    test "marker silences" do
      source = """
      defmodule MyApp.ThingTest do
        use ExUnit.Case, async: false

        test "t" do
          # app-env-ok: async: false module, the value is read at boot only
          Application.put_env(:my_app, :key, 1)
        end

        test "u" do
          # app-env-ok:
          Application.put_env(:my_app, :key, 2)
        end
      end
      """

      assert [%{line_no: 11}] = run(source)
    end
  end

  describe "exempt tags" do
    @tags [exempt_moduletags: [:integration]]

    test "a moduletag exempts its own module only, not another module of the file" do
      source = """
      defmodule MyApp.OneTest do
        @moduletag :integration
        test "t", do: Application.put_env(:my_app, :key, 1)
      end

      defmodule MyApp.TwoTest do
        test "t", do: Application.put_env(:my_app, :key, 2)
      end
      """

      assert [%{line_no: 7}] = run(source, @tags)
    end

    test "a moduletag of the outer module does not exempt a nested module" do
      source = """
      defmodule MyApp.OuterTest do
        @moduletag :integration

        defmodule Inner do
          def f, do: Application.put_env(:my_app, :key, 1)
        end
      end
      """

      assert [%{line_no: 5}] = run(source, @tags)
    end

    test "a @describetag exempts its describe block only" do
      source = """
      defmodule MyApp.ThingTest do
        describe "a" do
          @describetag :integration
          test "t", do: Application.put_env(:my_app, :key, 1)
        end

        describe "b" do
          test "t", do: Application.put_env(:my_app, :key, 2)
        end
      end
      """

      assert [%{line_no: 8}] = run(source, @tags)
    end

    test "a @tag exempts the next test only" do
      source = """
      defmodule MyApp.ThingTest do
        @tag :integration
        test "a", do: Application.put_env(:my_app, :key, 1)

        test "b", do: Application.put_env(:my_app, :key, 2)
      end
      """

      assert [%{line_no: 5}] = run(source, @tags)
    end
  end

  describe "restore shapes" do
    test "an :application set_env in a helper restores a value read with :application.get_env" do
      assert [%{line_no: 8}, %{line_no: 12}] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   saved = :application.get_env(:my_app, :mode)
                   on_exit(fn -> set_mode(saved) end)
                 end

                 test "sets" do
                   :application.set_env(:my_app, :mode, :fast)
                 end

                 defp set_mode({:ok, v}), do: :application.set_env(:my_app, :mode, v)
                 defp set_mode(v), do: :application.set_env(:my_app, :other, v)
               end
               """)
    end

    test "an :application unset_env in a helper undoes a key the module puts, no other" do
      assert [%{line_no: 4}, %{line_no: 9}] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   on_exit(fn -> drop() end)
                   :application.set_env(:my_app, :mode, :fast)
                 end

                 defp drop do
                   :application.unset_env(:my_app, :mode)
                   :application.unset_env(:my_app, :other)
                 end
               end
               """)
               |> Enum.sort_by(& &1.line_no)
    end

    test "a restore in a local defp called from on_exit is not reported" do
      assert [%{line_no: 10}] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   previous = Application.fetch_env(:my_app, :key)
                   on_exit(fn -> restore_key(previous) end)
                 end

                 defp restore_key({:ok, old}), do: Application.put_env(:my_app, :key, old)
                 defp restore_key(:error), do: Application.delete_env(:my_app, :key)

                 test "t", do: Application.put_env(:my_app, :key, 100)
               end
               """)
    end

    test "a helper that puts a literal or an unrelated key is still reported" do
      assert [%{line_no: 6}] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   on_exit(fn -> reset(1) end)
                 end

                 defp reset(_n), do: Application.put_env(:my_app, :key, :default)
               end
               """)
    end

    test "a setter helper called with a literal in on_exit stays reported (R22)" do
      assert [%{line_no: 10}] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   on_exit(fn -> set_mode(:default) end)
                 end

                 test "reads", do: assert(Application.get_env(:my_app, :mode))
                 test "sets", do: set_mode(:fast)

                 defp set_mode(v),
                   do: Application.put_env(:my_app, :mode, v)
               end
               """)
    end

    test "a helper called from a test body and from on_exit stays reported" do
      assert [%{line_no: 12}] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   saved = Application.get_env(:my_app, :mode)
                   on_exit(fn -> set_mode(saved) end)
                 end

                 test "reads", do: assert(Application.get_env(:my_app, :mode))
                 test "sets", do: set_mode(:fast)

                 # the helper
                 defp set_mode(v),
                   do: Application.put_env(:my_app, :mode, v)
               end
               """)
    end

    test "a helper called only from on_exit with a saved variable is a restore" do
      assert [] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   saved = Application.get_env(:my_app, :mode)
                   on_exit(fn -> set_mode(saved) end)
                 end

                 test "reads", do: assert(Application.get_env(:my_app, :mode))

                 defp set_mode(v), do: Application.put_env(:my_app, :mode, v)
               end
               """)
    end

    test "a helper restore with a variable saved from another key stays reported" do
      assert [_] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   saved = Application.get_env(:my_app, :other)
                   on_exit(fn -> set_mode(saved) end)
                 end

                 test "reads", do: assert(Application.get_env(:my_app, :mode))

                 defp set_mode(v), do: Application.put_env(:my_app, :mode, v)
               end
               """)
    end

    test "a helper that takes the key restores what each call from an undo block names" do
      source = fn call ->
        """
        defmodule MyApp.ThingTest do
          setup do
            saved = Application.get_env(:my_app, :mode)
            Application.put_env(:my_app, :mode, :fast)
            on_exit(fn -> #{call} end)
          end

          test "more" do
            other = Application.get_env(:my_app, :other)
            try do
              go()
            after
              restore(:mode, nil)
            end
          end

          defp restore(key, nil), do: Application.delete_env(:my_app, key)
          defp restore(key, value), do: Application.put_env(:my_app, key, value)
        end
        """
      end

      lines = fn call -> source.(call) |> run() |> Enum.map(& &1.line_no) |> Enum.sort() end

      # `nil` in the other test is no saved value, so the put stays; the delete is an undo.
      assert lines.("restore(:mode, saved)") == [4, 18]
      # a key the module does not put, or one the call does not say
      assert lines.("restore(:unput, saved)") == [4, 17, 18]
      assert lines.("restore(key(), saved)") == [4, 17, 18]
    end

    test "a call in an after block inside on_exit counts once" do
      source = fn body_call ->
        """
        defmodule MyApp.ThingTest do
          test "a" do
            old = Application.get_env(:my_app, :k)
            Application.put_env(:my_app, :k, 1)
            #{body_call}
            on_exit(fn ->
              try do
                stop()
              after
                restore(:k, old)
              end
            end)
          end

          defp restore(key, old), do: Application.put_env(:my_app, key, old)
        end
        """
      end

      lines = fn call -> source.(call) |> run() |> Enum.map(& &1.line_no) |> Enum.sort() end

      assert lines.("go()") == [4]
      assert lines.("restore(:k, old)") == [4, 15]
    end

    test "a helper that binds its key or its value again is no restore" do
      lines = fn body ->
        """
        defmodule MyApp.ThingTest do
          test "a" do
            old = Application.get_env(:my_app, :k)
            Application.put_env(:my_app, :k, 1)
            on_exit(fn -> restore(:k, old) end)
          end

          defp restore(key, old) do
            #{body}
          end
        end
        """
        |> run()
        |> Enum.map(& &1.line_no)
        |> Enum.sort()
      end

      put = "Application.put_env(:my_app, key, old)"

      for body <- [
            "key = other(key); #{put}",
            "old = 1; #{put}",
            "for key <- keys(), do: #{put}",
            "Enum.each(keys(), fn key -> Application.delete_env(:my_app, key) end)",
            "case load() do {:ok, old} when is_map(old) -> #{put} end"
          ],
          do: assert(lines.(body) == [4, 9], body)

      # conditions and guards read the names, they do not bind them
      for body <- [
            "cond do is_nil(old) -> Application.delete_env(:my_app, key); true -> #{put} end",
            "case mode() do m when m != old -> #{put} end",
            "case mode() do ^old -> #{put} end",
            "case old do nil -> Application.delete_env(:my_app, key); old -> #{put} end"
          ],
          do: assert(lines.(body) == [4], body)
    end

    test "a helper that takes the key and a saved value of that key is a restore" do
      source = fn saved_from, extra ->
        """
        defmodule MyApp.ThingTest do
          setup do
            saved = Application.get_env(:my_app, #{saved_from})
            Application.put_env(:my_app, :mode, :fast)
            on_exit(fn -> restore(:mode, saved) end)
          end

          test "t", do: #{extra}

          defp restore(key, value), do: Application.put_env(:my_app, key, value)
        end
        """
      end

      lines = fn a, b -> source.(a, b) |> run() |> Enum.map(& &1.line_no) |> Enum.sort() end
      assert lines.(":mode", "go()") == [4]
      assert lines.(":other", "go()") == [4, 10]
      assert lines.(":mode", "restore(:mode, 1)") == [4, 10]
    end

    test "an unquoted key of one quote is a key like a literal one" do
      source = fn key ->
        """
        defmodule MyApp.EnvCase do
          defmacro patch_env(key, other, value) do
            quote do
              saved = Application.get_env(:my_app, unquote(key))
              Application.put_env(:my_app, unquote(key), unquote(value))
              on_exit(fn -> Application.put_env(:my_app, unquote(#{key}), saved) end)
            end
          end

          defmacro drop_env(key) do
            quote do
              on_exit(fn -> Application.delete_env(:my_app, unquote(key)) end)
            end
          end
        end
        """
      end

      lines = fn key -> source.(key) |> run() |> Enum.map(& &1.line_no) |> Enum.sort() end
      # the `key` of another macro is another key
      assert lines.("key") == [5, 12]
      assert lines.("other") == [5, 6, 12]
    end

    test "a helper restore of a key the module never reads is reported" do
      assert [_] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   on_exit(fn -> restore(:x) end)
                 end

                 defp restore(old), do: Application.put_env(:my_app, :key, old)
               end
               """)
    end

    test "a case unwrap of a saved fetch_env restores" do
      assert [%{line_no: 3}] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   Application.put_env(:my_app, :key, 1)
                   saved = Application.fetch_env(:my_app, :key)

                   on_exit(fn ->
                     case saved do
                       {:ok, value} -> Application.put_env(:my_app, :key, value)
                       :error -> Application.delete_env(:my_app, :key)
                     end
                   end)
                 end
               end
               """)
    end

    test "a case unwrap of a value saved from another key is reported" do
      assert [_, _] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   saved = Application.fetch_env(:my_app, :other)

                   on_exit(fn ->
                     case saved do
                       {:ok, value} -> Application.put_env(:my_app, :key, value)
                       :error -> :ok
                     end
                   end)

                   Application.put_env(:my_app, :key, 1)
                 end
               end
               """)
    end

    test "a module alias key restores like an atom key" do
      assert [%{line_no: 5}] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   config = Application.fetch_env!(:my_app, MyApp.Renderer)
                   on_exit(fn -> Application.put_env(:my_app, MyApp.Renderer, config) end)
                   Application.put_env(:my_app, MyApp.Renderer, a: 1)
                 end
               end
               """)
    end

    test "a put of a literal default in on_exit is still reported" do
      assert [_, _] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   on_exit(fn -> Application.put_env(:my_app, :key, true) end)
                   Application.put_env(:my_app, :key, false)
                 end
               end
               """)
    end

    test "a setup on_exit delete of a key the tests of the module put is not reported" do
      assert [%{line_no: 7}, %{line_no: 11}] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   on_exit(fn -> Application.delete_env(:my_app, :key) end)
                 end

                 test "a" do
                   Application.put_env(:my_app, :key, 1)
                 end

                 test "b" do
                   Application.put_env(:my_app, :key, 2)
                 end
               end
               """)
    end

    test "an on_exit delete of a key no test of the module puts is reported" do
      assert [_] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   on_exit(fn -> Application.delete_env(:my_app, :key) end)
                 end
               end
               """)
    end
  end

  describe "the Erlang :application calls as the undo of a write" do
    defp erlang_undo(save, undo) do
      run("""
      defmodule MyApp.ThingTest do
        setup do
          #{save}
          :application.set_env(:my_app, :key, 1)
          on_exit(fn -> #{undo} end)
        end
      end
      """)
    end

    test "a restore of the saved value is accepted, only the write is reported" do
      for {save, undo} <- [
            {"old = Application.get_env(:my_app, :key)",
             ":application.set_env(:my_app, :key, old)"},
            {"{:ok, old} = :application.get_env(:my_app, :key)",
             ":application.set_env(:my_app, :key, old)"},
            {"old = :application.get_env(:my_app, :key, nil)",
             "Application.put_env(:my_app, :key, old)"},
            {"", ":application.unset_env(:my_app, :key)"},
            {"", "Application.delete_env(:my_app, :key)"}
          ] do
        assert [%{line_no: 4}] = erlang_undo(save, undo), "#{save} / #{undo}"
      end
    end

    test "a restore of another key, or of a value not saved from a read, is reported" do
      for {save, undo} <- [
            {"old = Application.get_env(:my_app, :other)",
             ":application.set_env(:my_app, :key, old)"},
            {"old = Keyword.get([], :key)", ":application.set_env(:my_app, :key, old)"},
            {"", ":application.unset_env(:my_app, :other)"},
            {"", ":application.set_env(:my_app, :key, 2)"}
          ] do
        assert [_, _] = erlang_undo(save, undo), "#{save} / #{undo}"
      end
    end

    test "a piped read and a piped restore are read like the direct calls" do
      assert [%{line_no: 4}] =
               run("""
               defmodule MyApp.ThingTest do
                 setup do
                   old = :my_app |> Application.get_env(:key)
                   :my_app |> Application.put_env(:key, 1)
                   on_exit(fn -> :my_app |> Application.put_env(:key, old) end)
                 end
               end
               """)
    end
  end
end
