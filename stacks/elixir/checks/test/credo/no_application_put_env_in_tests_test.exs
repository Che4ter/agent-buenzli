defmodule PhoenixGuardrails.Credo.NoApplicationPutEnvInTestsTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.NoApplicationPutEnvInTests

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
end
