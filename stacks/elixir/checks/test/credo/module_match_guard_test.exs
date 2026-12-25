defmodule Buenzli.Credo.ModuleMatchGuardTest do
  # A check source matches a module through `Calls.target/2`, `Calls.module_name/2` or
  # `Calls.named_call/2`, never as written: `alias` renames a module and shadows a name.
  use ExUnit.Case, async: true

  @root Path.expand("../../lib/buenzli/credo", __DIR__)

  # `{file, what is matched}` => why the literal form is right there.
  @allowed %{
    {"common/aliases.ex", "[name]"} => "reads the name an `as:` option gives",
    {"common/aliases.ex", "[node]"} => "wraps a bare `__MODULE__` to resolve it",
    {"forbidden_call.ex", "[segment]"} => "reads the segment as written, on purpose",
    {"no_state_peek.ex", ":sys"} => "builds a `:sys.get_state` node, under the real name"
  }

  test "no check matches a module as written" do
    found =
      for path <- Path.wildcard(Path.join(@root, "**/*.ex")),
          file = Path.relative_to(path, @root),
          what <- path |> File.read!() |> literal_matches(),
          uniq: true,
          do: {file, what}

    assert Enum.sort(found) == @allowed |> Map.keys() |> Enum.sort()
  end

  test "the guard sees each literal form" do
    source = ~S'''
    def a({:__aliases__, _, [:Logger]}), do: 1
    def b({{:., _, [{:__aliases__, _, [:Phoenix, mod]}, :x]}, _, _}), do: mod
    def c({:__aliases__, _, [mod]}), do: mod
    def d({{:., _, [:timer, :sleep]}, _, _}), do: 1
    def e({:., _, [:sys, :get_state]}), do: 1
    def f(parts), do: List.last(parts) == :Changeset
    def ok({:__aliases__, _, [{:__MODULE__, _, _} | tail]}), do: tail
    def ok({:__aliases__, _, [_ | tail] = parts}), do: {tail, parts}
    def ok({{:., _, [Access, :get]}, _, _}), do: 1
    '''

    assert literal_matches(source) == [
             "[:Logger]",
             "[:Phoenix, mod]",
             "[mod]",
             ":timer",
             ":sys",
             "List.last == :Changeset"
           ]
  end

  # What a source matches literally, in order of appearance.
  defp literal_matches(source) do
    {_ast, found} =
      source
      |> Code.string_to_quoted!()
      |> Macro.prewalk([], fn node, acc -> {node, Enum.reverse(literal(node)) ++ acc} end)

    Enum.reverse(found)
  end

  # `{:__aliases__, meta, [..]}` with a fixed list of names or variables.
  defp literal({:{}, _, [:__aliases__, _, [_ | _] = parts]}) do
    if Enum.all?(parts, &(is_atom(&1) or variable?(&1))),
      do: ["[" <> Enum.map_join(parts, ", ", &Macro.to_string/1) <> "]"],
      else: []
  end

  # `{:., meta, [:erlang_module, fun]}`.
  defp literal({:{}, _, [:., _, [module, _fun]]}) when is_atom(module), do: [inspect(module)]

  # `List.last(parts) == :Name`.
  defp literal({:==, _, [{{:., _, [{:__aliases__, _, [:List]}, :last]}, _, _}, name]})
       when is_atom(name),
       do: ["List.last == " <> inspect(name)]

  defp literal(_node), do: []

  defp variable?({name, _, context}), do: is_atom(name) and is_atom(context)
  defp variable?(_node), do: false
end
