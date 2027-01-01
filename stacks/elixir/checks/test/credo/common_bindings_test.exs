defmodule Buenzli.Credo.CommonBindingsTest do
  use ExUnit.Case, async: true

  alias Buenzli.Credo.Common.Bindings

  # `{line of the use, line of its binding}` for each use of `x`, nil where nothing binds it.
  defp uses(code) do
    {ast, bindings} = resolve(code)

    {_ast, found} =
      Macro.prewalk(ast, [], fn
        {:x, meta, ctx} = node, acc when is_atom(ctx) ->
          at = if id = Bindings.id(node), do: bindings[id].at
          here? = at != nil and {at[:line], at[:column]} == {meta[:line], meta[:column]}
          {node, if(here?, do: acc, else: [{meta[:line], at[:line]} | acc])}

        node, acc ->
          {node, acc}
      end)

    Enum.sort(found)
  end

  defp resolve(code), do: code |> Code.string_to_quoted!(columns: true) |> Bindings.resolve()

  test "a use belongs to the last match before it" do
    assert uses("x = a()\nf(x)\nx = b()\nf(x)") == [{2, 1}, {4, 3}]
  end

  test "the right side of a match still reads the name from before" do
    assert uses("x = a()\nx = f(x)\nx") == [{2, 1}, {3, 2}]
  end

  test "a pattern binds as a plain name does" do
    assert uses("x = a()\n{:ok, %{k: [x | _]}} = b()\nx") == [{3, 2}]
  end

  test "a pinned name, a size and the key of a map read, they do not bind" do
    assert uses("x = a()\n^x = b()\n<<_::size(x)>> = c()\n%{^x => 1} = d()\nx") ==
             [{2, 1}, {3, 1}, {4, 1}, {5, 1}]
  end

  test "what a block binds ends with the block" do
    for block <- [
          "if c do\nx = b()\nend",
          "case c do\n_ -> x = b()\nend",
          "fn ->\nx = b()\nend",
          "cond do\nx = b() -> 1\nend",
          "for _ <- c do\nx = b()\nend",
          "try do\nx = b()\nafter 1 end",
          "receive do\nx -> 1\nend"
        ] do
      assert uses("x = a()\n" <> block <> "\nx") == [{5, 1}], block
    end
  end

  test "a match in the condition or the subject holds after the block too" do
    assert uses("if x = a() do\nx\nend\nx") == [{2, 1}, {4, 1}]
    assert uses("case x = a() do\n_ -> x\nend\nx") == [{2, 1}, {4, 1}]
  end

  test "a clause binds for its guard and its body only" do
    assert uses("x = a()\ncase b() do\nx when x > 1 -> x\n_ -> x\nend\nx") ==
             [{3, 3}, {3, 3}, {4, 1}, {6, 1}]

    assert uses("x = a()\nEnum.map(c, fn x -> x end)\nx") == [{2, 2}, {3, 1}]
  end

  test "`with` and `for` bind from step to step, and not in `else`" do
    assert uses("x = a()\nwith x <- f(x),\nx <- g(x) do\nx\nelse\n_ -> x\nend\nx") ==
             [{2, 1}, {3, 2}, {4, 3}, {6, 1}, {8, 1}]

    assert uses("x = a()\nfor x <- f(x), x > 1, into: x do\nx\nend\nx") ==
             [{2, 1}, {2, 1}, {2, 2}, {3, 2}, {5, 1}]
  end

  test "the arguments of one call do not see each other's matches, the code after it does" do
    assert uses("x = a()\nf(x = b(),\nx)\nx") == [{3, 1}, {4, 2}]
  end

  test "a function sees its arguments, and nothing of its neighbours" do
    assert uses("def a(x) when x > 1,\ndo: x\ndef b, do: x\ndef c(%{k: x} \\\\ 1) do\nx\nend") ==
             [{1, 1}, {2, 1}, {3, nil}, {5, 4}]
  end

  test "the context of a test and of a setup binds" do
    assert uses("test \"a\", %{k: x} do\nx\nend\nsetup %{k: x} do\nx\nend") == [{2, 1}, {5, 4}]
  end

  test "an assertion on a message binds what its pattern names, `match?` does not" do
    assert uses("x = a()\nassert_receive {:k, x}\nx") == [{3, 2}]
    assert uses("x = a()\nassert_receive {:k, x}, x\nx") == [{2, 1}, {3, 2}]
    assert uses("x = a()\nassert match?({x, ^x}, b())\nx") == [{2, 1}, {3, 1}]
  end

  test "a match inside an assertion or a pipe holds after it" do
    assert uses("assert x = a()\nx") == [{2, 1}]
    assert uses("(x = a()) |> f()\nx") == [{2, 1}]
  end

  test "the time limit of a `receive` reads, its messages bind" do
    assert uses("x = a()\nreceive do\nx -> x\nafter\nx -> x\nend") ==
             [{3, 3}, {5, 1}, {5, 1}]
  end

  test "a size may read a name that the same pattern binds" do
    assert uses("x = a()\n<<x, _::binary-size(x)>> = b()\nx") == [{2, 2}, {3, 2}]
    assert uses("for <<x <- a()>> do\nx\nend") == [{2, 1}]
  end

  test "`rescue` and `catch` bind for their clause" do
    assert uses("x = a()\ntry do\nb()\nrescue\nx in [E] -> x\ncatch\n:exit, x -> x\nend\nx") ==
             [{5, 5}, {7, 7}, {9, 1}]
  end

  test "code of a module sees the names of the module, a function does not" do
    assert uses("x = 1\ndef a, do: x\n@b x") == [{2, nil}, {3, 1}]
  end

  test "quoted code has a scope of its own, and `unquote` in it reads the code around" do
    assert uses("x = a()\nquote do\nf(x)\nx = 1\nx\nend\nx") == [{3, nil}, {5, 4}, {7, 1}]
    assert uses("x = a()\nquote do\nx = unquote(x)\nx\nend") == [{3, 1}, {4, 3}]
    assert uses("x = a()\nquote do\ndef f(x),\ndo: x + unquote(x)\nend") == [{4, 1}, {4, 3}]
    assert uses("x = a()\nquote do\ndef unquote(x)(y), do: y\nend") == [{3, 1}]
    assert uses("x = a()\nquote do\ndef f(unquote(x)), do: 1\nend") == [{3, 1}]
    assert uses("x = a()\nquote do\ndef unquote(x), do: 1\nend") == [{3, 1}]
    assert uses("x = a()\nquote bind_quoted: [y: x] do\nx\nend") == [{2, 1}, {3, nil}]
    assert uses("x = a()\nquote do\nx = 1\nquote do\nunquote(x)\nend\nend") == [{5, 3}]
  end

  test "names with a meaning of their own and `_` are no bindings" do
    {_ast, bindings} = resolve("_ = a(__MODULE__)\n_y = 1")
    assert [%{name: :_y}] = Map.values(bindings)
  end

  test "a binding knows the value its pattern takes, and whether the name is the whole of it" do
    code = "x = a()\n{:ok, y} = b()\ncase c() do\nz -> z\nend\nfn v -> v end\nfor w <- d(), do: w"
    {_ast, bindings} = resolve(code)

    got =
      for {_id, b} <- bindings,
          into: %{},
          do: {b.name, {b.value && Macro.to_string(b.value), b.whole?}}

    assert got == %{
             x: {"a()", true},
             y: {"b()", false},
             z: {"c()", true},
             v: {nil, true},
             w: {"d()", false}
           }
  end

  test "a pair as the subject of a `case` is the value, whatever stands in it" do
    {_ast, bindings} = resolve("case {a, true} do\nx -> x\nend")
    assert [%{name: :x, whole?: true, value: {{:a, _, nil}, true}}] = Map.values(bindings)
  end

  test "held/2 follows a value from name to name, and ends where a name is bound again" do
    {_ast, bindings} = resolve("a = secret()\nb = a\na = 1\nc = a\nd = b")

    secret? = fn binding, held ->
      match?({:secret, _, _}, binding.value) or Bindings.id(binding.value) in held
    end

    names =
      for id <- Bindings.held(bindings, secret?), do: {bindings[id].name, bindings[id].at[:line]}

    assert Enum.sort(names) == [a: 1, b: 2, d: 5]
  end

  test "free/1 leaves out the type of a segment and keeps its size" do
    {ast, _} = resolve("fn <<y::binary-size(x), z::bitstring>> -> {y, z} end")
    assert [{:x, _, _}] = Bindings.free(ast)
  end

  test "free/1 names the variables that come from outside the code" do
    {{:__block__, _, [_, fun]}, _bindings} =
      resolve("x = 1\nfn a ->\ny = x\nx = a\n{x, y, z, @w, __MODULE__}\nend")

    assert for({name, meta, _} <- Bindings.free(fun), do: {name, meta[:line]}) == [x: 3, z: 5]
  end

  test "a list as a step of a `with` is a step" do
    assert uses("with [a: 1], x <- g() do\nx\nend") == [{2, 1}]
    assert uses("with [], x <- g(),\ndo: x") == [{2, 1}]
  end

  test "the right side of `&&` and the like runs after the left one" do
    for op <- ~w(&& || and or),
        do: assert(uses("(x = a()) #{op}\nx\nx") == [{2, 1}, {3, 1}], op)
  end

  test "a binding says what binds it" do
    {_ast, bindings} =
      resolve("def f(a) do\nb = 1\nfor c <- a, do: c\ncase b do\nd -> d\nend\nend")

    assert for({_id, b} <- bindings, into: %{}, do: {b.name, b.by}) ==
             %{a: :head, b: :match, c: :arrow, d: :clause}
  end

  test "bound/1 names what a pattern binds, not what it reads" do
    {{:__block__, _, [_, {:=, _, [pattern, _]}]}, bindings} =
      resolve("x = 1\n{^x, [y, %{k: z}]} = f()")

    assert for(id <- Bindings.bound(pattern), do: bindings[id].name) == [:y, :z]
  end
end
