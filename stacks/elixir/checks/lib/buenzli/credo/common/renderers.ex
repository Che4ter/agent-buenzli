defmodule Buenzli.Credo.Common.Renderers do
  @moduledoc false
  # The modules only controllers and their views render. LiveView diffs what it renders, so a
  # module is dead when a controller or view reaches it and no LiveView, LiveComponent, live
  # layout or template of unknown owner does. A module reaches the modules it names: in code,
  # in `~H` and the `.heex` files it owns, and in what its `use` quotes. A name matches every
  # module it ends, so a doubt keeps a module live. Controllers and routers render nothing a
  # LiveView diffs, so a LiveView reaches nothing through them. A run without a LiveView and a
  # controller (the one-file hook) knows too little and finds nothing.

  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.ControllerTemplates
  alias Buenzli.Credo.Common.Heex

  @live ["Phoenix.LiveView", "Phoenix.LiveComponent"]

  @doc """
  The files that hold dead modules only. `asts` are the run's Elixir files as
  `{filename, ast}`, `heex` its templates as `%{expanded path => module names}`, `globs`
  the `.heex` patterns a file's module embeds.
  """
  def dead_files(asts, heex, globs) do
    modules = Enum.flat_map(asts, &modules/1)
    index = index(modules)
    infos = Map.new(modules, &{&1.name, info(&1, index)})
    {owned, unowned} = own(heex, modules, globs)

    live_names = for {name, %{live: true}} <- infos, do: name
    controller? = Enum.any?(Map.keys(infos), &String.ends_with?(&1, "Controller"))

    if live_names == [] or not controller? do
      MapSet.new()
    else
      layouts = Enum.flat_map(asts, fn {_file, ast} -> layouts(ast) end)
      live = reach(live_names ++ layouts ++ unowned, index, infos, owned, &dispatches?/2)

      dead =
        infos
        |> Map.keys()
        |> Enum.filter(&String.ends_with?(&1, ["Controller", "View", "HTML"]))
        |> reach(index, infos, owned, fn _name, _info -> false end)

      only = MapSet.difference(dead, live)

      for {file, held} <- Enum.group_by(modules, & &1.file, & &1.name),
          Enum.all?(held, &MapSet.member?(only, &1)),
          into: MapSet.new(),
          do: file
    end
  end

  defp dispatches?(name, info), do: info.router or String.ends_with?(name, "Controller")

  # `%{name, file, body, aliases}` per `defmodule`, its nested modules left out of its body.
  defp modules({file, ast}) do
    aliases = Aliases.aliases(ast)

    for %{name: name, body: body} <- Calls.modules(ast, aliases),
        do: %{name: name, file: file, body: Calls.own_body(body), aliases: aliases}
  end

  # Every dotted suffix of a module name, so that a short name finds it.
  defp index(modules) do
    for %{name: name} = module <- modules,
        parts = String.split(name, "."),
        from <- 0..(length(parts) - 1),
        reduce: %{} do
      acc ->
        suffix = parts |> Enum.drop(from) |> Enum.join(".")
        Map.update(acc, suffix, [module], &[module | &1])
    end
  end

  # What a module names and whether it is a LiveView, a LiveComponent or a router.
  defp info(module, index) do
    state = %{
      refs: MapSet.new(),
      live: false,
      router: false,
      seen: MapSet.new(),
      quoted: false,
      funs: %{}
    }

    state = walk(module.body, module.aliases, index, state)

    templates =
      for {_line, text} <- Heex.sigil_texts(module.body),
          name <- names_in(Heex.blank_comments(text)),
          into: state.refs,
          do: name

    %{state | refs: templates}
  end

  defp walk(ast, aliases, index, state) do
    {_ast, state} =
      Macro.prewalk(ast, state, fn node, acc -> visit(node, acc, aliases, index) end)

    state
  end

  # A quote counts only where a `use` brings it in.
  defp visit({:quote, _, _}, %{quoted: false} = acc, _aliases, _index), do: {nil, acc}

  defp visit({:use, _, [target | opts]} = node, acc, aliases, index) do
    case Calls.module_name(target, aliases) do
      nil ->
        {node, acc}

      name ->
        acc = %{
          acc
          | live: acc.live or name in @live,
            router: acc.router or name == "Phoenix.Router"
        }

        {nil, used(Map.get(index, name, []), name, opts, acc, index)}
    end
  end

  defp visit({{:., _, [base, :{}]}, _, children}, acc, aliases, _index) do
    prefix = Calls.module_name(base, aliases)

    names =
      for {:__aliases__, _, parts} <- children,
          prefix != nil,
          do: Enum.join([prefix | parts], ".")

    {nil, %{acc | refs: Enum.into(names, acc.refs)}}
  end

  defp visit({:__aliases__, meta, parts} = node, acc, aliases, _index) do
    case Aliases.full_name(parts, aliases, meta[:line]) do
      nil -> {node, acc}
      name -> {node, %{acc | refs: MapSet.put(acc.refs, name)}}
    end
  end

  # inside a quote, a call of a local function of the used module (`unquote(helpers())`)
  defp visit({name, _, args} = node, %{quoted: true} = acc, aliases, index)
       when is_atom(name) and is_list(args) do
    key = {name, length(args)}

    case acc.funs do
      %{^key => clauses} -> {node, follow(clauses, key, acc, aliases, index)}
      _ -> {node, acc}
    end
  end

  defp visit(node, acc, _aliases, _index), do: {node, acc}

  # `use Web, :view` (or `use Web, view: opts`) brings in what `Web.view/0` or `/1` quotes,
  # not the whole of `Web`; any other `use` names the module and brings in all its quotes,
  # where a `use Phoenix.Router` among them does not make the user a router.
  defp used(webs, name, opts, acc, index) do
    which = selector(opts)
    Enum.reduce(webs, acc, &brought_in(&1, name, which, &2, index))
  end

  defp brought_in(web, name, which, acc, index) do
    funs = Calls.functions(web.body)

    case for({{^which, _}, clauses} <- funs, clause <- clauses, do: clause.body) do
      [] ->
        acc = %{acc | refs: MapSet.put(acc.refs, name)}
        %{quoted(web.body, web.name, funs, web.aliases, acc, index) | router: acc.router}

      bodies ->
        quoted(bodies, {web.name, which}, funs, web.aliases, acc, index)
    end
  end

  defp selector([which]) when is_atom(which), do: which
  defp selector([[{which, _}]]), do: which
  defp selector(_opts), do: nil

  defp quoted(ast, key, funs, aliases, acc, index) do
    if MapSet.member?(acc.seen, key) do
      acc
    else
      inner = %{acc | seen: MapSet.put(acc.seen, key), quoted: true, funs: funs}
      inner = walk(ast, aliases, index, inner)
      %{inner | quoted: acc.quoted, funs: acc.funs}
    end
  end

  defp follow(clauses, key, acc, aliases, index) do
    if MapSet.member?(acc.seen, {aliases, key}) do
      acc
    else
      acc = %{acc | seen: MapSet.put(acc.seen, {aliases, key})}
      walk(Enum.map(clauses, & &1.body), aliases, index, acc)
    end
  end

  @doc "The module names a HEEx text writes: a remote tag and any capitalized word of code."
  def names_in(text) do
    tags = Regex.scan(~r/<((?:[A-Z]\w*\.)*[A-Z]\w*)\.[a-z_]/, text, capture: :all_but_first)

    words =
      for {_offset, _kind, code} <- Heex.heex_expressions(text, spreads: true),
          word <- Regex.scan(~r/\b[A-Z]\w*(?:\.[A-Z]\w*)*/, code),
          do: word

    List.flatten(tags ++ words)
  end

  # The modules named in a `layout:` option: a live layout is diffed.
  defp layouts(ast) do
    aliases = Aliases.aliases(ast)

    {_ast, found} =
      Macro.prewalk(ast, [], fn
        {:layout, {module, _}} = node, acc ->
          {node, List.wrap(Calls.module_name(module, aliases)) ++ acc}

        node, acc ->
          {node, acc}
      end)

    found
  end

  # `{%{module name => [name]}, [name]}`: the names each module's templates write, and those
  # of a template no module is found for. A template belongs to the `.ex` file beside it, to
  # the module that embeds it, or (`templates/a/b/x.html.heex`) to the view `A.BView`.
  defp own(heex, modules, globs) do
    Enum.reduce(heex, {%{}, []}, fn {path, names}, {owned, unowned} ->
      case Enum.filter(modules, &owner?(&1, path, globs)) do
        [] ->
          {owned, names ++ unowned}

        owners ->
          {Enum.reduce(owners, owned, fn m, acc ->
             Map.update(acc, m.name, names, &(names ++ &1))
           end), unowned}
      end
    end)
  end

  defp owner?(%{file: file, name: name}, path, globs) do
    Path.expand(file) == String.replace(path, ~r/(\.\w+)*\.heex\z/, ".ex") or
      ControllerTemplates.embeds?(Map.get(globs, name, []), path) or
      view_of?(name, path)
  end

  @doc """
  True when the template at `path` is one of the `Phoenix.View` module `name`:
  `templates/a/b/x.html.heex` belongs to `A.BView`.
  """
  def view_of?(name, path) do
    case Regex.run(~r{/templates/(.+)/[^/]+\z}, path) do
      [_, folder] ->
        view = folder |> String.split("/") |> Enum.map_join(".", &Macro.camelize/1)
        name == view <> "View" or String.ends_with?(name, "." <> view <> "View")

      nil ->
        false
    end
  end

  # The module names reached from `refs`; `stop?` ends the walk at a module without leaving
  # it out.
  defp reach(refs, index, infos, owned, stop?),
    do: step(refs, MapSet.new(), %{index: index, infos: infos, owned: owned, stop?: stop?})

  defp step([], seen, _ctx), do: seen

  defp step([ref | rest], seen, ctx) do
    new =
      for %{name: name} <- Map.get(ctx.index, ref, []), not MapSet.member?(seen, name), do: name

    queue = Enum.flat_map(new, &named_by(&1, ctx)) ++ rest
    step(queue, Enum.into(new, seen), ctx)
  end

  defp named_by(name, ctx) do
    info = ctx.infos[name]

    if ctx.stop?.(name, info),
      do: [],
      else: MapSet.to_list(info.refs) ++ Map.get(ctx.owned, name, [])
  end
end
