defmodule Buenzli.Credo.Common.TemplateUse do
  @moduledoc false
  # Who renders a `.heex` file, answered only by a positive proof: a template without one is not
  # known to be live, and not known to be a mail. The proofs are read from the disk, so that a
  # run on one template (the hook after an edit) finds them too. A file that cannot be read,
  # decoded or parsed proves nothing and raises nothing: a raise would end the consumer's run.

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.ControllerTemplates
  alias Buenzli.Credo.Common.Heex
  alias Buenzli.Credo.Common.Renderers
  alias Buenzli.Files

  @mail ["Swoosh.", "Phoenix.Swoosh", "Bamboo."]
  @renders [:put_view, :render_to_string, :render_to_iodata]

  @doc """
  Those of the template `paths` (absolute) that LiveView diffs:

    * a LiveView or LiveComponent in the same folder has the template's name (`FooLive` renders
      `foo_live.html.heex`, `Phoenix.LiveView.Renderer`, phoenix_live_view 1.2.18; the name of
      its `.ex` file is free);
    * it is a live layout: `layout: {View, name}` in the options of `use Phoenix.LiveView` or
      `live_session`, or in a returned `{:ok, socket, opts}` or `{:cont, socket, opts}`. A
      controller, a plug and a mail module write `layout:` too, and that proves nothing; a
      `root_layout:` is rendered once and never diffed;
    * a LiveView or LiveComponent embeds it (`embed_templates`).

  `root` is the working directory. `opts`: `files:`, Elixir files to read besides those below
  `lib/`; `run:`, a term that names the Credo run: what is read is kept for the other checks of
  the same run.
  """
  @spec live([Path.t()], Path.t(), keyword()) :: [Path.t()]
  def live(paths, root, opts \\ []) do
    modules = modules(root, opts)
    live = Enum.filter(modules, & &1.live)
    layouts = Enum.flat_map(modules, &live_layouts/1)
    beside = beside(paths, opts[:run])

    Enum.filter(paths, fn path ->
      MapSet.member?(beside, {Path.dirname(path), base(path)}) or
        Enum.any?(live, &embeds?(&1, path)) or
        Enum.any?(layouts, &layout?(&1, path, modules))
    end)
  end

  @doc """
  The template `paths` without those of a mail. A mail module (it uses or imports `Swoosh.*`,
  `Phoenix.Swoosh` or `Bamboo.*`) names the template's view (`view:`, `put_view/2`,
  `render_to_string`), names the template itself as `{View, name}` (a layout), calls its function
  (`EmailHTML.welcome(assigns)`, `<EmailHTML.layout>`), embeds it, or keeps it below its
  `template_root:`. `root` and `opts` as for `live/3`.
  """
  @spec not_mail([Path.t()], Path.t(), keyword()) :: [Path.t()]
  def not_mail(paths, root, opts \\ []) do
    modules = modules(root, opts)
    mails = modules |> Enum.flat_map(&units/1) |> Enum.filter(&mail?/1)
    named = Enum.flat_map(mails, &(pairs(&1) ++ called(&1)))
    views = Enum.flat_map(mails, &views/1)

    Enum.reject(paths, fn path ->
      Enum.any?(mails, &(embeds?(&1, path) or below_root?(&1, path))) or
        Enum.any?(views, &view_owns?(&1, path, modules)) or
        Enum.any?(named, &layout?(&1, path, modules))
    end)
  end

  ## The modules that can carry a proof

  # Only a file whose text holds one of these is parsed.
  @words ["layout:", "embed_templates", "Swoosh", "Bamboo"]

  defp modules(root, opts) do
    files = Keyword.get(opts, :files, [])

    once(opts[:run], :modules, {root, files}, fn ->
      root
      |> lib_folders()
      |> Enum.flat_map(fn lib ->
        lib |> Files.list("**/*.ex") |> Enum.map(&Path.join(lib, &1))
      end)
      |> Kernel.++(files)
      |> Enum.uniq()
      |> Enum.flat_map(&modules_of(&1, @words))
    end)
  end

  # `fun.()`, computed once per `run`: Credo runs its checks at the same time, and five ask for
  # the same. Only the last run is kept.
  defp once(nil, _slot, _key, fun), do: fun.()

  defp once(run, slot, key, fun) do
    :global.trans(
      {{__MODULE__, slot}, self()},
      fn ->
        case :persistent_term.get({__MODULE__, slot}, nil) do
          {^run, ^key, value} ->
            value

          _other ->
            value = fun.()
            :persistent_term.put({__MODULE__, slot}, {run, key, value})
            value
        end
      end,
      [node()]
    )
  end

  # The project's `lib`, those of an umbrella's apps, and of the sibling apps when the run is
  # inside one of them.
  defp lib_folders(root) do
    umbrella = Path.dirname(root)

    apps =
      if Path.basename(umbrella) == "apps",
        do: umbrella |> Files.list("*/lib") |> Enum.map(&Path.join(umbrella, &1)),
        else: root |> Files.list("apps/*/lib") |> Enum.map(&Path.join(root, &1))

    Enum.uniq([Path.join(root, "lib") | apps])
  end

  defp modules_of(file, words) do
    with {:ok, source} <- File.read(file),
         true <- String.contains?(source, words) and String.valid?(source),
         {:ok, ast} <- Code.string_to_quoted(source, columns: false, emit_warnings: false) do
      aliases = Aliases.aliases(ast)

      for %{name: name, body: body} <- Calls.modules(ast, aliases) do
        own = Calls.own_body(body)

        %{
          name: name,
          file: file,
          body: own,
          aliases: aliases,
          live: Common.live_module?(own, aliases),
          globs: ControllerTemplates.globs(file, own)
        }
      end
    else
      _ -> []
    end
  end

  ## Proofs

  # `{folder, template name}` of the LiveViews and LiveComponents beside the templates.
  defp beside(paths, run) do
    dirs = paths |> Enum.map(&Path.dirname/1) |> Enum.uniq()

    once(run, :beside, dirs, fn ->
      for dir <- dirs,
          file <- Files.list(dir, "*.ex"),
          %{live: true, name: name} <- modules_of(Path.join(dir, file), ["live", "Live"]),
          into: MapSet.new(),
          do: {dir, name |> String.split(".") |> List.last() |> Macro.underscore()}
    end)
  end

  defp live_layouts(%{body: body, aliases: aliases}) do
    collect(body, fn
      {:use, _, [module, opts]} ->
        if Calls.module_name(module, aliases) == "Phoenix.LiveView", do: layout(opts, aliases)

      {:live_session, _, [_name | rest]} ->
        rest |> Enum.filter(&is_list/1) |> Enum.concat() |> layout(aliases)

      {:{}, _, [result, _socket, opts]} when result in [:ok, :cont] ->
        layout(opts, aliases)

      _node ->
        nil
    end)
  end

  defp layout(opts, aliases) when is_list(opts) do
    Enum.find_value(opts, fn
      {:layout, value} -> pair(value, aliases)
      _other -> nil
    end)
  end

  defp layout(_opts, _aliases), do: nil

  # A module without its quotes, and each quote for itself: a web module quotes `use
  # Phoenix.Swoosh` for the modules that use it, and is no mail module by that.
  defp units(%{body: body} = module) do
    quotes = collect(body, fn node -> if match?({:quote, _, [_ | _]}, node), do: node end)

    [
      %{module | body: Calls.own_body(body, [:quote])}
      | for({:quote, _, args} <- quotes, do: %{module | body: List.last(args), globs: []})
    ]
  end

  defp mail?(%{body: body, aliases: aliases}) do
    [] !=
      collect(body, fn
        {form, _, [module | _]} when form in [:use, :import] ->
          name = Calls.module_name(module, aliases)
          name && String.starts_with?(name <> ".", @mail)

        _node ->
          nil
      end)
  end

  defp pairs(%{body: body, aliases: aliases}), do: collect(body, &pair(&1, aliases))

  # The components a mail module calls, as the templates that would define them: by their module,
  # or by the bare name, which any module it imports may define.
  defp called(%{body: body, aliases: aliases}) do
    imported =
      collect(body, fn
        {:import, _, [module | _]} -> Calls.module_name(module, aliases)
        _node -> nil
      end)

    calls =
      body
      |> Calls.unpipe()
      |> collect(fn
        {{:., _, [module, name]}, _, args} when is_atom(name) and length(args) < 2 ->
          named([Calls.module_name(module, aliases)], name)

        {name, _, [_assigns]} when is_atom(name) ->
          named(imported, name)

        _node ->
          nil
      end)

    tags =
      for {_line, text} <- Heex.sigil_texts(body),
          [_, module, name] <- Regex.scan(~r/<((?:[A-Z][\w.]*)?)\.([a-z_]\w*)/, text) do
        named(tag_modules(module, imported, aliases), name)
      end

    Enum.concat(calls ++ tags)
  end

  defp tag_modules("", imported, _aliases), do: imported

  defp tag_modules(module, _imported, aliases) do
    parts = module |> String.split(".") |> Enum.map(&String.to_atom/1)
    [Calls.module_name({:__aliases__, [], parts}, aliases)]
  end

  defp named(modules, name), do: for(module <- modules, module, do: {module, to_string(name)})

  # The views a mail module renders through.
  defp views(%{body: body, aliases: aliases}) do
    body
    |> collect(fn
      {:view, view} -> [view]
      {name, _, args} when name in @renders and is_list(args) -> args
      {{:., _, [_module, name]}, _, args} when name in @renders and is_list(args) -> args
      _node -> nil
    end)
    |> Enum.concat()
    |> Enum.filter(&match?({:__aliases__, _, _}, &1))
    |> Enum.flat_map(&List.wrap(Calls.module_name(&1, aliases)))
    |> Enum.uniq()
  end

  # `use Phoenix.Swoosh, template_root: …, template_path: …`: the module is its own view. A
  # relative root starts at the folder of its app.
  defp below_root?(%{name: name, body: body, aliases: aliases, file: file}, path) do
    body
    |> collect(fn
      {:use, _, [_module, opts]} -> if Keyword.keyword?(opts), do: folder(opts, name, aliases)
      _node -> nil
    end)
    |> Enum.any?(&String.starts_with?(path, Path.expand(&1, app_folder(file)) <> "/"))
  end

  # Without a path the folder is the module's name below its namespace, the first part of the
  # name by default (`Phoenix.View.__setup__/2`, phoenix_view 2.0.4).
  defp folder(opts, name, aliases) do
    case {opts[:template_root], opts[:template_path]} do
      {root, path} when is_binary(root) and is_binary(path) ->
        Path.join(root, path)

      {root, nil} when is_binary(root) ->
        given = opts[:template_namespace]
        namespace = (given && Calls.module_name(given, aliases)) || hd(String.split(name, "."))

        below = String.replace_prefix(name, namespace, "") |> String.replace_suffix("View", "")

        Path.join([
          root | below |> String.split(".", trim: true) |> Enum.map(&Macro.underscore/1)
        ])

      _other ->
        nil
    end
  end

  defp app_folder(file) do
    case Regex.run(~r{\A(.*)/lib/}s, file) do
      [_, folder] -> folder
      nil -> Path.dirname(file)
    end
  end

  ## Names and paths

  # `{View, name}` with a literal name, as `{view, template name}`.
  defp pair({{:__aliases__, _, _} = view, name}, aliases)
       when (is_atom(name) and name not in [nil, true, false]) or is_binary(name) do
    case Calls.module_name(view, aliases) do
      nil -> nil
      view -> {view, name |> to_string() |> base()}
    end
  end

  defp pair(_node, _aliases), do: nil

  defp layout?({view, name}, path, modules),
    do: base(path) == name and view_owns?(view, path, modules)

  defp view_owns?(view, path, modules) do
    Renderers.view_of?(view, path) or Enum.any?(modules, &(&1.name == view and embeds?(&1, path)))
  end

  defp embeds?(%{globs: globs}, path), do: ControllerTemplates.embeds?(globs, path)

  # `app` of `app.html.heex`
  defp base(path), do: path |> Path.basename() |> String.split(".") |> hd()

  # What `fun` returns for the nodes of `ast`, without nil and false.
  defp collect(ast, fun) do
    {_ast, found} =
      Macro.prewalk(ast, [], fn node, acc ->
        case fun.(node) do
          nil -> {node, acc}
          false -> {node, acc}
          value -> {node, [value | acc]}
        end
      end)

    found
  end
end
