defmodule Buenzli.Credo.Common.ControllerTemplates do
  @moduledoc false
  # The templates only a controller renders. LiveView never diffs them, so a `:key` there
  # changes nothing. Such a module is named `*HTML`, calls `embed_templates`, has its
  # `*Controller` in the run, and nothing but a controller names it: no other module in code or
  # HEEx, and no `.heex` file it does not embed itself. A component module that only
  # controllers and their views render is dead too (`Renderers`).

  alias Buenzli.Credo.Baseline
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Heex
  alias Buenzli.Credo.Common.Renderers
  alias Buenzli.Files
  alias Credo.SourceFile

  @param :controller_templates

  @doc """
  Calls `fun` with `params` plus the controller-only templates of the run, read from every
  file of it, not only those the check's `files:` filter passes (a LiveView that renders a
  template may lie outside). A run without the controller or the module exempts nothing.
  """
  def with_templates(exec, source_files, params, fun) do
    files =
      exec
      |> Credo.Execution.get_source_files()
      |> Kernel.++(source_files)
      |> Enum.uniq_by(& &1.filename)

    fun.([{@param, scan(files)} | Baseline.named_files(params, exec)])
  end

  @doc """
  The per-file run of a check behind `with_templates/4`: `scan.(source_file, params)`, or no
  issues for a `.heex` file a controller-only module embeds and for an `.ex` file that holds
  only such modules or modules only controllers and their views render.
  """
  def run_unless_only(params, source_file, scan),
    do: if(only?(params, source_file), do: [], else: scan.(source_file, params))

  defp only?(params, %SourceFile{filename: filename}) do
    %{files: files, globs: globs} =
      Keyword.get(params, @param, %{files: MapSet.new(), globs: []})

    MapSet.member?(files, filename) or
      embeds?(globs, Path.expand(filename))
  end

  defp scan(files) do
    {heex, elixir} = Enum.split_with(files, &heex?(&1.filename))
    asts = Enum.map(elixir, &{&1.filename, SourceFile.ast(&1)})

    modules = Enum.flat_map(asts, &modules/1)
    names = MapSet.new(modules, & &1.name)
    templates = templates(heex, elixir)
    mentions = MapSet.new(Enum.flat_map(asts, &mentions/1) ++ heex_mentions(templates))

    only =
      Enum.filter(modules, fn %{name: name, embeds: embeds} = module ->
        embeds != [] and String.ends_with?(name, "HTML") and
          MapSet.member?(names, String.replace_suffix(name, "HTML", "Controller")) and
          not mentioned?(mentions, name, globs(module))
      end)

    only_names = MapSet.new(only, & &1.name)

    files =
      for {file, held} <- Enum.group_by(modules, & &1.file, & &1.name),
          Enum.all?(held, &MapSet.member?(only_names, &1)),
          into: MapSet.new(),
          do: file

    embedded = Map.new(Enum.filter(modules, &(&1.embeds != [])), &{&1.name, globs(&1)})

    names =
      Map.new(templates, fn {path, texts} ->
        {path, Enum.flat_map(texts, &Renderers.names_in/1)}
      end)

    dead = Renderers.dead_files(asts, names, embedded)

    %{files: MapSet.union(files, dead), globs: Enum.flat_map(only, &globs/1)}
  end

  defp heex?(filename), do: String.ends_with?(filename, ".heex")

  # `%{path => [HEEx text]}` of the `.heex` files. Credo reads only Elixir files, so the
  # templates are also looked up on disk, below the folder of every source file (colocated,
  # layouts, embedded subfolders). The project root itself is not walked down, which would
  # reach `deps/`.
  defp templates(heex, elixir) do
    root = File.cwd!()

    on_disk =
      elixir
      |> Enum.map(&(&1.filename |> Path.expand() |> Path.dirname()))
      |> Enum.uniq()
      |> Enum.flat_map(fn dir ->
        dir
        |> Files.list(if(dir == root, do: "*.heex", else: "**/*.heex"))
        |> Enum.map(&Path.join(dir, &1))
      end)

    in_run = Map.new(heex, &{Path.expand(&1.filename), SourceFile.source(&1)})

    on_disk
    |> Enum.uniq()
    |> Enum.flat_map(fn path ->
      case File.read(path) do
        {:ok, source} -> [{path, source}]
        {:error, _} -> []
      end
    end)
    |> Map.new()
    |> Map.merge(in_run)
    |> Map.new(fn {path, source} ->
      {path, for({_line, text} <- Heex.heex_texts(path, source), do: text)}
    end)
  end

  # The mentions of the `.heex` files, each named by its own path.
  defp heex_mentions(templates) do
    for {path, texts} <- templates,
        text <- texts,
        segment <- segments(text),
        do: {segment, {:heex, path}}
  end

  # The last segment of each module name a HEEx text writes, as a mention in code counts.
  defp segments(text),
    do: text |> Renderers.names_in() |> Enum.map(&(&1 |> String.split(".") |> List.last()))

  # `%{name:, file:, embeds: [{pattern, opts}]}` per `defmodule` of a file.
  defp modules({file, ast}) do
    for %{name: name, body: body} <- Calls.modules(ast, Aliases.aliases(ast)),
        do: %{name: name, file: file, embeds: embeds(Calls.own_body(body))}
  end

  defp embeds(body) do
    {_ast, found} =
      Macro.prewalk(body, [], fn
        {:embed_templates, _, [pattern | opts]} = node, acc when is_binary(pattern) ->
          {node, [{pattern, List.first(opts, [])} | acc]}

        node, acc ->
          {node, acc}
      end)

    found
  end

  # `{last segment, naming module}` per alias in a file, outside the module's own name. The
  # last segment alone also finds `alias A.{B}` and `as:`; a namesake only keeps a hit.
  defp mentions({_file, ast}) do
    aliases = Aliases.aliases(ast)

    {_ast, {_stack, found}} =
      Macro.traverse(ast, {[nil], []}, &mention_pre(&1, &2, aliases), &mention_post/2)

    found
  end

  defp mention_pre({:defmodule, meta, [{:__aliases__, _, _}, body]}, {stack, found}, aliases) do
    name = Calls.module_name({:__MODULE__, meta, nil}, aliases)
    {{:defmodule, meta, [nil, body]}, {[name | stack], found}}
  end

  defp mention_pre(
         {:sigil_H, _, [{:<<>>, _, parts}, _]} = node,
         {[module | _] = stack, found},
         _aliases
       ) do
    segments = parts |> Heex.sigil_text() |> Heex.blank_comments() |> segments()
    {node, {stack, Enum.map(segments, &{&1, module}) ++ found}}
  end

  defp mention_pre({:__aliases__, _, parts} = node, {[module | _] = stack, found}, _aliases),
    do: {node, {stack, [{part(List.last(parts)), module} | found]}}

  defp mention_pre(node, acc, _aliases), do: {node, acc}

  defp mention_post({:defmodule, _, [nil, _]} = node, {[_ | stack], found}),
    do: {node, {stack, found}}

  defp mention_post(node, acc), do: {node, acc}

  # A part is an atom, or `__MODULE__`.
  defp part(atom) when is_atom(atom), do: Atom.to_string(atom)
  defp part(_), do: "__MODULE__"

  # Named by a module that is neither itself nor a controller, or by a template the module
  # does not embed itself.
  defp mentioned?(mentions, name, own) do
    last = name |> String.split(".") |> List.last()

    Enum.any?(mentions, fn {segment, by} -> segment == last and not own?(by, name, own) end)
  end

  defp own?({:heex, path}, _name, own), do: embeds?(own, path)

  defp own?(by, name, _own),
    do: by == name or (is_binary(by) and String.ends_with?(by, "Controller"))

  @doc """
  The `.heex` files that the module with this own body (`Calls.own_body/1`) in `file` embeds,
  for `embeds?/2`.
  """
  def globs(file, own_body), do: globs(%{file: file, embeds: embeds(own_body)})

  # As `Phoenix.Template.embed_templates/2` finds them: the pattern under `root:` (relative to
  # the module's folder, which is the default).
  defp globs(%{file: file, embeds: embeds}) do
    dir = file |> Path.expand() |> Path.dirname()

    # Options that are no literal keyword list (`@opts`) can name any root.
    for {pattern, opts} <- embeds,
        Keyword.keyword?(opts),
        root = Keyword.get(opts, :root, dir),
        is_binary(root) do
      # Folders named before the first wildcard can be `.` and `..`.
      {named, wild} =
        (pattern <> ".heex")
        |> String.split("/", trim: true)
        |> Enum.split_while(&(not wild?(&1)))

      {last, folders} = List.pop_at(wild, -1)
      folder = Enum.join([root | named], "/") |> Path.expand(dir) |> Regex.escape()

      source =
        if last, do: ["/", Enum.map(folders, &folder_source/1), part_source(last)], else: []

      Regex.compile!(IO.iodata_to_binary(["\\A", folder, source, "\\z"]), "u")
    end
  end

  @doc "True when one of `globs` (`globs/2`) names the file `path`, an expanded path."
  # A regex for Unicode raises on a name that is no UTF-8.
  def embeds?(globs, path),
    do: String.valid?(path) and Enum.any?(globs, &Regex.match?(&1, path))

  # The grammar of `Path.wildcard/1`, which is that of Erlang's `filelib:wildcard/1`: sets and
  # alternatives end within one part of the path, and a `[` or `{` that does not is a character.
  defp wild?(part), do: String.contains?(part, ["*", "?", "[", "{", "\\"])

  # `**` is any number of folders, also none.
  defp folder_source("**"), do: "(?:[^/]+/)*"
  defp folder_source(part), do: [part_source(part), "/"]

  defp part_source(part), do: part |> String.to_charlist() |> chars()

  defp chars([]), do: []
  defp chars([?* | rest]), do: ["[^/]*" | chars(rest)]
  defp chars([?? | rest]), do: ["[^/]" | chars(rest)]

  defp chars([?[ | rest]) do
    case set(rest) do
      {:ok, source, rest} -> [source | chars(rest)]
      :error -> ["\\[" | chars(rest)]
    end
  end

  defp chars([?{ | rest]) do
    case alternatives(rest, [], []) do
      {:ok, source, rest} -> [source | chars(rest)]
      :error -> ["\\{" | chars(rest)]
    end
  end

  defp chars([?\\, char | rest]), do: [literal(char) | chars(rest)]
  defp chars([?\\]), do: []
  defp chars([char | rest]), do: [literal(char) | chars(rest)]

  defp literal(char), do: Regex.escape(<<char::utf8>>)

  # `{:ok, source, what follows}` of a set after its `[`; a `]` that comes first is a member.
  defp set([?] | rest]), do: members(rest, [code(?])])
  defp set(rest), do: members(rest, [])

  defp members([low, ?-, high | rest], found) when low <= high,
    do: members(rest, [[code(low), "-", code(high)] | found])

  defp members([?] | rest], found), do: {:ok, ["[", found, "]"], rest}
  defp members([?\\, char | rest], found), do: members(rest, [code(char) | found])
  defp members([char | rest], found), do: members(rest, [code(char) | found])
  defp members([], _found), do: :error

  defp code(char), do: "\\x{#{Integer.to_string(char, 16)}}"

  # `{:ok, source, what follows}` of `a,b}` after its `{`; `current` and `done` are reversed.
  # Alternatives do not nest.
  defp alternatives([], _current, _done), do: :error
  defp alternatives([?{ | _], _current, _done), do: :error

  defp alternatives([end_char | rest], current, done) when end_char in [?,, ?}] do
    done = [Enum.reverse(current) | done]

    if end_char == ?},
      do: {:ok, ["(?:", done |> Enum.reverse() |> Enum.intersperse("|"), ")"], rest},
      else: alternatives(rest, [], done)
  end

  defp alternatives([?* | rest], current, done),
    do: alternatives(rest, ["[^/]*" | current], done)

  defp alternatives([?? | rest], current, done),
    do: alternatives(rest, ["[^/]" | current], done)

  defp alternatives([?[ | rest], current, done) do
    case set(rest) do
      {:ok, source, rest} -> alternatives(rest, [source | current], done)
      :error -> alternatives(rest, ["\\[" | current], done)
    end
  end

  defp alternatives([?\\, char | rest], current, done),
    do: alternatives(rest, [literal(char) | current], done)

  defp alternatives([char | rest], current, done),
    do: alternatives(rest, [literal(char) | current], done)
end
