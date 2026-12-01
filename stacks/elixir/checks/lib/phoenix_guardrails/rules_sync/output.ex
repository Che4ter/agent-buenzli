defmodule PhoenixGuardrails.RulesSync.Output do
  @moduledoc """
  The output folder: writing a built file map, pruning stale generated files and the `--check` diff.

  Internal to `PhoenixGuardrails.RulesSync`; not a public API.
  """

  alias PhoenixGuardrails.RulesSync
  alias PhoenixGuardrails.RulesSync.Options

  @doc false
  @spec write(Path.t(), %{Path.t() => String.t()}) :: :ok | {:error, {:symlink, Path.t()}}
  def write(root, files) do
    root = Path.expand(root)

    case Enum.find(Map.keys(files), &symlinked?(root, &1)) do
      nil ->
        Enum.each(files, fn {rel, content} -> write_file(Path.expand(rel, root), content) end)

      rel ->
        {:error, {:symlink, rel}}
    end
  end

  # A link at the target or at any existing folder between `root` and it.
  defp symlinked?(root, rel) do
    path = Path.expand(rel, root)

    path
    |> Path.relative_to(root)
    |> Path.split()
    |> Enum.scan(root, &Path.join(&2, &1))
    |> Enum.any?(&match?({:ok, %File.Stat{type: :symlink}}, File.lstat(&1)))
  end

  defp write_file(path, content) do
    File.mkdir_p!(Path.dirname(path))
    tmp = "#{path}.tmp-#{System.unique_integer([:positive])}"

    try do
      File.write!(tmp, content, [:exclusive])
      File.rename!(tmp, path)
    after
      File.rm(tmp)
    end
  end

  @doc false
  @spec prune(keyword() | map(), %{Path.t() => String.t()}) ::
          {:ok, [Path.t()]} | {:error, term()}
  def prune(opts, files) do
    with {:ok, opts} <- Options.normalize(opts),
         {:ok, generated} <- generated_files(opts) do
      generator = RulesSync.generator()

      stale =
        for {rel, ^generator} <- generated, not Map.has_key?(files, rel), do: rel

      Enum.each(stale, &File.rm!(Options.abs_path(opts, &1)))
      {:ok, stale}
    end
  end

  @doc false
  def diffs(opts, files) do
    expected = for {rel, content} <- files, diff = diff(opts, rel, content), do: diff

    generator = RulesSync.generator()

    extra =
      for {rel, ^generator} <- elem(generated_files(opts), 1),
          not Map.has_key?(files, rel),
          do: %{path: rel, kind: :extra}

    Enum.sort_by(expected ++ extra, & &1.path)
  end

  # `{relative path, generator}` for every `.md` in the output folder that has a header;
  # hand-written (and non-UTF-8) files have none. An unknown header version is an error.
  @doc false
  def generated_files(opts) do
    opts
    |> Options.abs_path(Path.join(opts.out_dir, "*.md"))
    |> Path.wildcard()
    |> Enum.sort()
    |> Enum.map(&Options.relative_or_absolute(&1, opts.root))
    |> Enum.reduce_while({:ok, []}, fn rel, {:ok, acc} ->
      with {:ok, text} <- File.read(Options.abs_path(opts, rel)),
           {:error, {:unknown_version, version}} <- RulesSync.parse_header(text) do
        {:halt, {:error, {:unknown_version, rel, version}}}
      else
        {:ok, %{generator: generator}} -> {:cont, {:ok, [{rel, generator} | acc]}}
        _ -> {:cont, {:ok, acc}}
      end
    end)
    |> case do
      {:ok, acc} -> {:ok, Enum.reverse(acc)}
      error -> error
    end
  end

  defp diff(opts, rel, content) do
    case File.read(Options.abs_path(opts, rel)) do
      {:ok, ^content} ->
        nil

      {:ok, found} ->
        if same_table?(rel, found, content), do: nil, else: %{path: rel, kind: :changed}

      {:error, _} ->
        %{path: rel, kind: :missing}
    end
  end

  # Two generators in one project write the table in different orders: compare its content.
  defp same_table?(rel, found, content) do
    Path.basename(rel) == "glob-table.json" and
      match?({:ok, _}, JSON.decode(found)) and JSON.decode(found) == JSON.decode(content)
  end
end
