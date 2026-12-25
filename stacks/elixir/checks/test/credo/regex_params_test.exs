defmodule Buenzli.Credo.RegexParamsTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoSystemClock
  alias Buenzli.Credo.NoTokenInLog
  alias Buenzli.Credo.SwallowedChangesetError

  # Every param of the package that holds a regex: {check, param, whether it is a list}.
  @regex_params [
    {NoSystemClock, :test_scope, false},
    {NoTokenInLog, :patterns, true},
    {NoTokenInLog, :except, true},
    {SwallowedChangesetError, :submit_patterns, true}
  ]

  @code "defmodule Sample do\n  def a, do: :ok\nend\n"

  defp run(check, params, path \\ "lib/sample.ex"),
    do: @code |> to_source_file(path) |> run_check(check, [placeholders: :allow] ++ params)

  for {check, key, list?} <- @regex_params do
    name = "#{inspect(check)} #{inspect(key)}"

    test "#{name} takes a ~r value and a string" do
      for value <- [~r/abc/, "abc"] do
        value = if unquote(list?), do: [value], else: value
        assert [] = run(unquote(check), [{unquote(key), value}])
      end
    end

    test "#{name} gives one config notice for a value that is no regex" do
      bad =
        if unquote(list?),
          do: [["("], [:abc], "abc"],
          else: ["(", :abc]

      for value <- bad do
        assert [%{line_no: 1, message: message}] = run(unquote(check), [{unquote(key), value}])
        assert message =~ inspect(unquote(key))
      end
    end

    test "#{name} reports a bad value once per run" do
      value = if unquote(list?), do: ["("], else: "("

      ["lib/a.ex", "lib/b.ex"]
      |> Enum.map(&to_source_file(@code, &1))
      |> run_check(unquote(check), [{:placeholders, :allow}, {unquote(key), value}])
      |> assert_issue()
    end
  end
end
