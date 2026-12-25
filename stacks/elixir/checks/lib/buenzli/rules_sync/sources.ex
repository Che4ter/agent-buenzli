defmodule Buenzli.RulesSync.Sources do
  @moduledoc """
  Reads the sources of a rule file (playbook files and dependency usage rules), strips preambles and applies the upstream edits.

  Internal to `Buenzli.RulesSync`; not a public API.
  """

  alias Buenzli.RulesSync.Options

  @doc false
  def read_sources(opts, lock, sources) do
    sources
    |> Enum.reduce_while({:ok, []}, fn source, {:ok, acc} ->
      case read_source(opts, lock, source) do
        {:ok, part} -> {:cont, {:ok, [part | acc]}}
        {:error, _} = error -> {:halt, error}
      end
    end)
    |> case do
      {:ok, acc} -> {:ok, Enum.reverse(acc)}
      error -> error
    end
  end

  defp read_source(opts, lock, source) do
    case String.split(source, ":", parts: 2) do
      [pkg, name] ->
        rel =
          Path.join([
            Options.dep_path(opts.root, opts.deps_paths, pkg),
            "usage-rules",
            name <> ".md"
          ])

        # the header path is relative to the dependency's own root, not to the project
        read_found(opts, source, rel, pkg, "usage-rules/#{name}.md", lock, false)

      [_] ->
        repo = opts.repo

        case find_in_playbook(opts, source) do
          {:ok, rel} ->
            read_found(opts, source, rel, repo, relative_to_playbook(opts, rel), lock, true)

          :error ->
            {:error, {:missing_source, Path.join(opts.playbook, source)}}
        end
    end
  end

  defp read_found(opts, source, rel, repo, shown_path, lock, strip?) do
    case File.read(Options.abs_path(opts, rel)) do
      {:ok, text} ->
        text = if strip?, do: strip_preamble(text), else: text

        with {:ok, text} <- apply_edits(text, source, opts.edits) do
          origin = "#{repo} #{lock_version(lock, repo)} #{shown_path}"
          {:ok, %{origin: origin, text: String.trim(text) <> "\n"}}
        end

      {:error, _} ->
        {:error, {:missing_source, rel}}
    end
  end

  # `<playbook>/<source>` first, then the short form below `stacks/elixir/`.
  defp find_in_playbook(opts, source) do
    [Path.join(opts.playbook, source), Path.join([opts.playbook, Options.stack_dir(), source])]
    |> Enum.find(&File.regular?(Options.abs_path(opts, &1)))
    |> case do
      nil -> :error
      rel -> {:ok, rel}
    end
  end

  defp relative_to_playbook(opts, rel), do: String.replace_prefix(rel, opts.playbook <> "/", "")

  @doc false
  # The overlay of output file `name`: `configured` is its `house` key, nil without one. Only
  # a missing file under the default name is no overlay; every other read error fails.
  def read_house(opts, name, configured) do
    rel = Path.join(opts.house_dir, configured || name)

    case File.read(Options.abs_path(opts, rel)) do
      {:ok, text} -> {:ok, [%{origin: "house - #{rel}", text: String.trim(text) <> "\n"}]}
      {:error, :enoent} when is_nil(configured) -> {:ok, []}
      {:error, reason} -> {:error, {:house_unreadable, rel, reason}}
    end
  end

  defp strip_preamble(text) do
    text = Regex.replace(~r/\A---\n(?:(?!---\n)[^\n]*\n)*?---\n/, text, "")
    Regex.replace(~r/\A\s*<!--.*?-->\n?/s, text, "")
  end

  defp apply_edits(text, source, edits) do
    edits
    |> Enum.filter(&(&1.source == source))
    |> Enum.reduce_while({:ok, text}, fn edit, {:ok, text} ->
      match = String.trim_trailing(edit.match)

      with 1 <- count(text, match),
           new when new != text <- apply_edit(text, edit.action, match, edit[:with]) do
        {:cont, {:ok, new}}
      else
        _ -> {:halt, {:error, {:stale_edit, Map.take(edit, [:source, :match, :action, :reason])}}}
      end
    end)
  end

  defp count(text, match), do: length(:binary.matches(text, match))

  defp apply_edit(text, :replace, match, replacement) do
    String.replace(text, match, String.trim_trailing(replacement), global: false)
  end

  # Removes the match and the line break after it (LF or CRLF, none at the end of the
  # file); the blank lines around the gap collapse to one, there and nowhere else.
  defp apply_edit(text, :drop, match, _) do
    {at, len} = :binary.match(text, match)
    before = binary_part(text, 0, at)
    rest = binary_part(text, at + len, byte_size(text) - at - len)
    rest = Regex.replace(~r/\A\r?\n/, rest, "", global: false)

    before_run = run(before, ~r/(?:\r?\n)+\z/)
    rest_run = run(rest, ~r/\A(?:\r?\n)+/)

    if rest_run != "" and breaks(before_run) + breaks(rest_run) >= 3 do
      eol = if String.contains?(before_run <> rest_run, "\r\n"), do: "\r\n", else: "\n"

      String.replace_suffix(before, before_run, "") <>
        eol <> eol <> String.replace_prefix(rest, rest_run, "")
    else
      before <> rest
    end
  end

  # The run of line breaks (LF or CRLF) matched by `re`, "" when there is none.
  defp run(text, re), do: List.first(Regex.run(re, text) || [""])
  defp breaks(run), do: length(Regex.scan(~r/\n/, run))

  # The git URL of a git dep in `mix.lock`, nil when the dep is not locked as a git dep.
  @doc false
  @spec lock_git_url(String.t(), String.t()) :: String.t() | nil
  def lock_git_url(lock, repo) do
    case Regex.run(~r/"#{Regex.escape(repo)}": \{:git, "([^"]*)"/, lock) do
      [_, url] -> url
      nil -> nil
    end
  end

  # The `tag:` option of a git dep in `mix.lock`, nil when the dep is not locked as a git dep or has no tag.
  @doc false
  @spec lock_tag(String.t(), String.t()) :: String.t() | nil
  def lock_tag(lock, repo) do
    with [_, opts] <-
           Regex.run(
             ~r/"#{Regex.escape(repo)}": \{:git, "[^"]*", "[0-9a-f]+", \[([^\]]*)\]/,
             lock
           ),
         [_, tag] <- Regex.run(~r/(?:\A|[\s,])tag: "([^"]*)"/, opts) do
      tag
    else
      _ -> nil
    end
  end

  # The commit of a git dep, the version of a hex dep, from `mix.lock`.
  @doc false
  def lock_version(lock, repo) do
    name = Regex.escape(repo)

    cond do
      m = Regex.run(~r/"#{name}": \{:git, "[^"]*", "([0-9a-f]+)"/, lock) -> Enum.at(m, 1)
      m = Regex.run(~r/"#{name}": \{:hex, :[a-z_]+, "([^"]+)"/, lock) -> Enum.at(m, 1)
      true -> "unlocked"
    end
  end
end
