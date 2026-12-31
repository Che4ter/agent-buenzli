defmodule Buenzli.Credo.Common.Paths do
  @moduledoc false
  # What a function reaches before a required call, path by path, in the order the code runs.
  #
  # A path has the required call behind it only when every branch that leads there made it: the
  # subject of a `case` counts for all its clauses, a call in one clause counts for that clause.
  # Local functions are followed, each clause as a branch.

  alias Buenzli.Credo.Common.Calls

  @type opts :: %{
          required(:funs) => map(),
          required(:aliases) => term(),
          required(:depth) => non_neg_integer(),
          required(:required?) => (Macro.t() -> boolean()),
          required(:wanted) => (Macro.t() -> term() | nil),
          required(:closures) => boolean(),
          optional(:only_when) => (Macro.t() -> boolean())
        }

  @inline_calls [:then, :tap]
  @leaving [:raise, :reraise, :throw, :exit]

  @doc """
  The values `wanted` gives for the nodes of `body` that a path reaches without the required
  call before them, in running order. `required?` says whether a node is that call.

  A function that is given to a call (`fn`, a capture) is not run by the code that writes it.
  With `closures: true` its body is read too: after the re-check that a followed local function
  makes on its way to `fun.()`, else with what is done before the call. It proves nothing for the
  code after it (it may run zero times), except in `then` and `tap`.

  `only_when` says of the condition of an `if`, `unless`, `and` or `&&` that the call is needed
  only where it holds (an event reaches a view only when `connected?(socket)`): the other branch
  counts as done.
  """
  @spec before(Macro.t(), opts()) :: [term()]
  def before(body, opts) do
    ctx = Map.merge(%{seen: MapSet.new(), only_when: fn _condition -> false end}, opts)
    st = body |> Calls.unpipe() |> walk(%{done: false, hits: [], sites: []}, ctx)
    Enum.reverse(st.hits)
  end

  # The body of a function: `[do: ..., rescue: ..., after: ...]`.
  defp walk([{:do, _} | _] = blocks, st, ctx), do: walk_try(blocks, st, ctx)
  defp walk(list, st, ctx) when is_list(list), do: Enum.reduce(list, st, &walk(&1, &2, ctx))
  defp walk({:__block__, _, stmts}, st, ctx), do: walk(stmts, st, ctx)
  defp walk({:quote, _, _}, st, _ctx), do: st
  defp walk({:=, _, [_pattern, value]}, st, ctx), do: walk(value, st, ctx)
  defp walk({:<-, _, [_pattern, value]}, st, ctx), do: walk(value, st, ctx)

  defp walk({:case, _, [subject, [do: clauses]]}, st, ctx),
    do: branches(bodies(clauses), walk(subject, st, ctx), ctx)

  defp walk({:if, _, [condition, blocks]}, st, ctx) when is_list(blocks),
    do: walk_if(condition, blocks[:do], blocks[:else], st, ctx)

  defp walk({:unless, _, [condition, blocks]}, st, ctx) when is_list(blocks),
    do: walk_if(condition, blocks[:else], blocks[:do], st, ctx)

  defp walk({:cond, _, [[do: clauses]]}, st, ctx) do
    {ends, st} =
      Enum.map_reduce(clauses, st, fn {:->, _, [condition, body]}, st ->
        st = walk(condition, st, ctx)
        ended = walk(body, st, ctx)
        {ended, %{ended | done: st.done}}
      end)

    %{st | done: Enum.all?(ends, & &1.done)}
  end

  defp walk({:with, _, [_ | _] = args}, st, ctx) do
    {steps, blocks} = split_blocks(args)
    [first | rest] = if steps == [], do: [nil], else: steps

    # The first step runs on every path, so an `else` clause has it behind it, and nothing more.
    after_first = walk(first, st, ctx)
    after_do = walk(blocks[:do], walk(rest, after_first, ctx), ctx)
    failed = %{after_do | done: after_first.done}

    case blocks[:else] do
      nil -> %{after_do | done: after_do.done and failed.done}
      clauses -> clauses |> bodies() |> branches(failed, ctx) |> both(after_do)
    end
  end

  defp walk({:for, _, [_ | _] = args}, st, ctx) do
    {[first | rest], blocks} = split_blocks(args)
    after_first = walk(first, st, ctx)
    ended = walk(blocks[:do], walk(rest, after_first, ctx), ctx)
    %{ended | done: after_first.done}
  end

  defp walk({:try, _, [blocks]}, st, ctx) when is_list(blocks), do: walk_try(blocks, st, ctx)

  defp walk({:receive, _, [blocks]}, st, ctx) when is_list(blocks) do
    [:do, :after] |> Enum.flat_map(&bodies(blocks[&1])) |> branches(st, ctx)
  end

  defp walk({kind, _, [left, right]}, st, ctx) when kind in [:and, :&&],
    do: walk_if(left, right, nil, st, ctx)

  defp walk({kind, _, [left, right]}, st, ctx) when kind in [:or, :||],
    do: walk_if(left, nil, right, st, ctx)

  defp walk({kind, _, args}, st, ctx) when kind in @leaving and is_list(args),
    do: %{walk(args, st, ctx) | done: true}

  defp walk({kind, _, args} = closure, st, ctx) when kind in [:fn, :&] and is_list(args),
    do: walk_closure(closure, st, st.done, ctx)

  # `fun.(...)`: here a followed function runs what its caller gave it.
  defp walk({{:., _, [fun]}, _, args}, st, ctx) when is_list(args) do
    st = walk(args, walk(fun, st, ctx), ctx)
    %{st | sites: [st.done | st.sites]}
  end

  defp walk({{:., _, [mod, _fun]}, _, args} = node, st, ctx) when is_list(args),
    do: walk_call(node, args, walk(mod, st, ctx), ctx)

  defp walk({name, _, args} = node, st, ctx) when is_list(args) do
    if name in @inline_calls,
      do: walk_inline(args, st, ctx),
      else: walk_call(node, args, st, ctx)
  end

  defp walk({a, b} = pair, st, ctx), do: pair |> reach(walk([a, b], st, ctx), ctx)
  defp walk(_leaf, st, _ctx), do: st

  defp walk_if(condition, holds, fails, st, ctx) do
    st = walk(condition, st, ctx)
    held = walk(holds, st, ctx)
    failed = walk(fails, %{held | done: st.done or ctx.only_when.(condition)}, ctx)
    both(failed, held)
  end

  defp walk_call(node, args, st, ctx) do
    {closures, plain} = Enum.split_with(args, &closure?/1)
    st = plain |> walk(st, ctx) |> then(&reach(node, &1, ctx))
    {st, sites} = follow(node, args, st, ctx)
    at_run = if sites == [], do: st.done, else: Enum.all?(sites)
    Enum.reduce(closures, st, &walk_closure(&1, &2, at_run, ctx))
  end

  # `then` and `tap` run their function once, here.
  defp walk_inline(args, st, ctx) do
    {closures, plain} = Enum.split_with(args, &closure?/1)
    st = walk(plain, st, ctx)
    Enum.reduce(closures, st, &branches(closure_bodies(&1), &2, ctx))
  end

  defp reach(node, st, ctx) do
    hit = if st.done, do: nil, else: ctx.wanted.(node)
    hits = if hit == nil, do: st.hits, else: [hit | st.hits]
    %{st | hits: hits, done: st.done or ctx.required?.(node)}
  end

  defp closure?({kind, _, args}) when kind in [:fn, :&] and is_list(args), do: true
  defp closure?(_node), do: false

  defp walk_closure(_closure, st, _at_run, %{closures: false}), do: st

  defp walk_closure(closure, st, at_run, ctx),
    do: %{branches(closure_bodies(closure), %{st | done: at_run}, ctx) | done: st.done}

  defp closure_bodies({:fn, _, clauses}), do: bodies(clauses)
  # A capture of a named function (`&gate/3`) is read as the call it names.
  defp closure_bodies({:&, _, [{:/, _, [{name, meta, ctx}, arity]}]})
       when is_atom(name) and is_atom(ctx) and is_integer(arity),
       do: [{name, meta, List.duplicate(nil, arity)}]

  defp closure_bodies({:&, _, [{:/, _, [{{:., _, _} = name, meta, []}, arity]}]})
       when is_integer(arity),
       do: [{name, meta, List.duplicate(nil, arity)}]

  defp closure_bodies({:&, _, [body]}), do: [body]
  defp closure_bodies(_placeholder), do: []

  defp follow(node, args, st, %{depth: depth} = ctx) when depth > 0 do
    case Calls.call_of(node, ctx.aliases) do
      {:local, name, arity, _line} ->
        follow_keys(Calls.reachable(ctx.funs, name, arity), args, st, ctx)

      _ ->
        {st, []}
    end
  end

  defp follow(_node, _args, st, _ctx), do: {st, []}

  defp follow_keys([], _args, st, _ctx), do: {st, []}

  defp follow_keys(keys, args, st, ctx) do
    if Enum.any?(keys, &MapSet.member?(ctx.seen, &1)) do
      # A path that calls itself again ends in one of the other clauses, which are read.
      {%{st | done: true}, []}
    else
      inner = %{ctx | depth: ctx.depth - 1, seen: MapSet.union(ctx.seen, MapSet.new(keys))}

      ended =
        for(
          key <- keys,
          clause <- Map.fetch!(ctx.funs, key),
          takes?(clause, args),
          do: clause.body
        )
        |> Calls.unpipe()
        |> branches(%{st | sites: []}, inner)

      {%{ended | sites: st.sites}, ended.sites}
    end
  end

  # A clause is left out when it names another literal than the call does (`gate(:open, s)`).
  defp takes?(clause, args) do
    length(clause.args) != length(args) or
      clause.args
      |> Enum.zip(args)
      |> Enum.all?(fn {a, b} -> not literal?(a) or not literal?(b) or a == b end)
  end

  defp literal?(term), do: is_atom(term) or is_binary(term) or is_number(term)

  # Each body from the same state; done afterwards only when every one of them is.
  defp branches([], st, _ctx), do: st

  defp branches(bodies, st, ctx) do
    {ends, st} =
      Enum.map_reduce(bodies, st, fn body, acc ->
        ended = walk(body, acc, ctx)
        {ended.done, %{ended | done: st.done}}
      end)

    %{st | done: Enum.all?(ends)}
  end

  defp both(st, other), do: %{st | done: st.done and other.done}

  # A `rescue` or `catch` can start after any part of the body, so it has only what was done before.
  defp walk_try(blocks, st, ctx) do
    body = walk(blocks[:do], st, ctx)
    body = if blocks[:else], do: branches(bodies(blocks[:else]), body, ctx), else: body

    handlers = Enum.flat_map([:rescue, :catch], &bodies(blocks[&1]))

    ended =
      if handlers == [],
        do: body,
        else: handlers |> branches(%{body | done: st.done}, ctx) |> both(body)

    walk(blocks[:after], ended, ctx)
  end

  defp bodies(nil), do: []
  defp bodies(clauses) when is_list(clauses), do: Enum.map(clauses, &clause_body/1)
  defp bodies(_other), do: []

  defp clause_body({:->, _, [_head, body]}), do: body
  defp clause_body(other), do: other

  defp split_blocks(args) do
    case List.last(args) do
      [{key, _} | _] = blocks when is_atom(key) -> {Enum.drop(args, -1), blocks}
      _ -> {args, []}
    end
  end
end
