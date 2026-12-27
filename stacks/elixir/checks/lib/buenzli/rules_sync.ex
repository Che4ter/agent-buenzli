defmodule Buenzli.RulesSync do
  @moduledoc """
  Builds `.claude/rules/*.md` from the playbook (this package's git dependency),
  the upstream usage rules of other packages and the project's house overlays.
  Pure functions; `mix buenzli.rules_sync` is the thin wrapper that writes
  the result. Dev and test use only.

  Options (keyword list or map):

    * `:root` - project root, default the current directory
    * `:config` - the decoded rule config (required; `mix buenzli.rules_sync` reads it from
      `buenzli.toml` through `Buenzli.RulesSync.Config.load/2`)
    * `:deps_paths` - `Mix.Project.deps_paths/0`-style keyword list, default the running
      project's (tests pass `[]`)
    * `:edits` - the drop/replace list for upstream text, default the file named by
      the config's `:edits_file`

  The config lives in `buenzli.toml` at the project root (`[elixir]` table; the consumer
  contract is section 5 of `core/process/rule-delivery.md` in the playbook):

      stacks  = ["elixir"]
      otp_app = "my_app"

      [elixir]                                  # optional; write a key only when its target exists
      house_dir  = "rules/house"                # default; overlays, one file per output file
      edits_file = "rules/upstream_edits.exs"   # default; see "Upstream edits"

      [[elixir.files]]
      name    = "liveview.md"
      sources = ["phoenix:liveview", "stacks/elixir/rules/liveview.md"]
      paths   = ["lib/my_app_web/**"]

      [[elixir.files]]
      name    = "oban.md"
      sources = ["stacks/elixir/modules/oban.md"]
      paths   = [":oban_workers"]

  It decodes to the keyword list `build/1` takes:
  `[house_dir:, edits_file:, files: [{name, [sources:, paths:] ++ [house:]}]]` (`house_dir:`
  and `edits_file:` only when the project wrote them). The `rules:`
  key of `mix.exs` (before 0.4.0) is refused; the 0.4.0 entry of the playbook's
  `CHANGELOG.md` describes the conversion.

  ## Sources

  A source is `"<package>:<name>"` (upstream `deps/<package>/usage-rules/<name>.md`,
  version from `mix.lock`) or a path inside the playbook. The playbook is the full
  git checkout of the `:buenzli_elixir` dependency (wherever `deps_path:` or
  `MIX_DEPS_PATH` puts it); its root holds `core/` and `stacks/elixir/`, so sources are
  written as in the playbook repository: `stacks/elixir/rules/x.md`,
  `stacks/elixir/modules/x.md`. The short forms `rules/x.md` and `modules/x.md` are
  accepted too: when `<playbook>/<source>` does not exist,
  `<playbook>/stacks/elixir/<source>` is tried. Either way the header names the resolved
  path. A playbook source loses its own frontmatter and leading HTML comment (the `paths:`
  come from the config, so the playbook's `my_app` placeholders never reach the output).

  A file's output is its sources in that order, then `<house_dir>/<file>` when it
  exists. `house:` names another overlay file, which must exist; a house file that
  cannot be read is `{:house_unreadable, path, reason}`. `paths` may hold
  `:oban_workers`, which expands to every `lib/**/*.ex` and `apps/*/lib/**/*.ex`
  containing `use Oban.Worker` or `use Oban.Pro.Worker`; `paths` that expand to nothing are
  a config error.
  `check/1` ignores CRLF line ends. The header names
  the playbook as `buenzli_elixir`, which must be a git dependency in `mix.lock` (the
  header carries its commit). The output folder is always `.claude/rules`. `:house_dir`
  is normalised (`./x/` becomes `x`); a folder that `buenzli.toml` names must exist, the
  default one may be missing (no overlays). A malformed config (unknown key, unknown per-file
  key, missing `:files` or `:sources`, wrong type, a `:house_dir` outside the project or
  holding `.claude/rules`, an invalid or duplicate output name, a bad `:paths` element or
  upstream edit) returns `{:error, {:bad_config, message}}`.

  Paths in sources, `:house_dir` and the playbook name must not contain whitespace (the
  header lines are space-separated); the build fails with `{:whitespace, value}`.

  ## Generated header (contract, version 1)

  Every output file has, after its optional YAML frontmatter (`paths:`, each glob a JSON
  string, which is a valid YAML double-quoted scalar; none for an always-loaded file),
  this comment as the first HTML comment. It starts at byte 0 or on the line right after
  the frontmatter's closing `---` line, and the file uses LF line endings; a comment
  anywhere else is not a header:

      <!-- GENERATED v1 by mix buenzli.rules_sync; do not edit. Edit the playbook or rules/house/. Sources, in order:
        <repo> <version> <path>
      -->

  The first line starts `<!-- GENERATED v<N> by <generator>;`. One source line per
  source follows, two spaces then three fields separated by single spaces: `repo`
  (a dependency name or `house`), `version` (commit or hex version; `-` when none)
  and `path` (relative to that repo's root, or to the project for `house`). The
  header ends at the first line that is exactly `-->`. `parse_header/1` reads it
  and refuses a version other than 1: `build/1`, `check/1` and `prune/2` fail with
  `{:unknown_version, path, n}` when any `.md` file in the output folder carries one (they
  never guess at it and never overwrite or delete it).

  ## `glob-table.json`

  `.claude/rules/glob-table.json`: a JSON object, file name to list of globs, in config
  order, only for files that have `paths`. Entries of files generated by another
  generator (another header `by` value, for example `core/scripts/fetch-rules`, the token
  `buenzli fetch-rules` writes, in a multi-stack project) are kept, after the own entries, sorted by name. Hand-written
  rule files without a header (or that are not UTF-8) at another name are not touched and not
  checked; one at a name this config would write fails the build with `{:hand_written, path}`
  (never overwritten), or with `{:older_generator, path}` when it carries the unversioned
  header of an older generator (`<!-- GENERATED by `).
  `write/2` followed by `prune/2` also removes the files this generator wrote earlier
  that the config no longer produces. A header carrying the generator token used before
  0.4.0 counts as this generator's own: such a file is overwritten, pruned and reported by
  `check/1` like an own file, and its table entry is not kept as foreign.

  ## Upstream edits

  `edits_file` evaluates to a list of `%{source:, action: :replace | :drop, match:, with:,
  reason:}`; each match must occur exactly once in its source, else the build fails
  with `{:stale_edit, ...}`, as does an edit whose source no file uses. A file that `buenzli.toml`
  names must exist; the default one may be missing (no edits).
  """

  alias Buenzli.RulesSync.Options
  alias Buenzli.RulesSync.Output
  alias Buenzli.RulesSync.Render

  @generator "mix buenzli.rules_sync"
  @version 1

  @type diff_entry :: %{path: Path.t() | nil, kind: :missing | :changed | :extra | :build_error}

  @type header :: %{
          version: pos_integer(),
          generator: String.t(),
          sources: [{repo :: String.t(), version :: String.t(), path :: String.t()}]
        }

  @spec build(keyword() | map()) ::
          {:ok, %{Path.t() => String.t()}}
          | {:error,
             {:missing_source, Path.t()}
             | {:stale_edit, map()}
             | {:unlocked, String.t()}
             | {:path_dependency, String.t()}
             | {:whitespace, String.t()}
             | {:bad_config, String.t()}
             | {:unknown_version, Path.t(), integer()}
             | {:house_unreadable, Path.t(), File.posix()}
             | {:hand_written, Path.t()}
             | {:older_generator, Path.t()}}
  def build(opts) do
    with {:ok, opts} <- Options.normalize(opts) do
      do_build(opts)
    end
  end

  defp do_build(opts) do
    lock = File.read(Path.join(opts.root, "mix.lock")) |> Options.lock_text()

    with :ok <- Options.require_no_whitespace(opts),
         :ok <- Options.require_dir(opts),
         :ok <- Options.require_locked(lock, opts),
         {:ok, _} <- Output.generated_files(opts),
         :ok <- Options.check_edit_sources(opts),
         {:ok, rendered} <- Render.render_files(opts, lock),
         :ok <- Output.refuse_hand_written(opts, for({name, _, _} <- rendered, do: name)) do
      files =
        Map.new(rendered, fn {name, text, _paths} -> {Path.join(opts.out_dir, name), text} end)

      own = for {name, _text, paths} <- rendered, paths != [], do: {name, paths}

      table =
        own ++ Render.foreign_table(opts, MapSet.new(for {name, _, _} <- rendered, do: name))

      {:ok,
       Map.put(files, Path.join(opts.out_dir, "glob-table.json"), Render.glob_table_json(table))}
    end
  end

  @spec check(keyword() | map()) :: :ok | {:error, [diff_entry]}
  def check(opts) do
    with {:ok, opts} <- Options.normalize(opts),
         {:ok, files} <- do_build(opts) do
      case Output.diffs(opts, files) do
        [] -> :ok
        entries -> {:error, entries}
      end
    else
      {:error, reason} ->
        {:error,
         [%{path: nil, kind: :build_error, reason: reason, message: format_error(reason)}]}
    end
  end

  @doc false
  # One text per configured file whose `:oban_workers` token finds nothing beside its globs.
  # Call it only with options that `build/1` or `check/1` has accepted.
  @spec empty_tokens(keyword() | map()) :: [String.t()]
  def empty_tokens(opts) do
    {:ok, opts} = Options.normalize(opts)

    for name <- Render.empty_tokens(opts) do
      "#{Path.join(opts.out_dir, name)}: \":oban_workers\" #{Render.no_worker()}; " <>
        "only its globs apply"
    end
  end

  @doc """
  Parses the generated header of a rule file's text (see the moduledoc grammar).
  `{:error, :no_header}` when the first HTML comment after the optional frontmatter is
  not a `GENERATED` header; `{:error, {:unknown_version, n}}` for a version other than 1.
  """
  @spec parse_header(String.t()) ::
          {:ok, Render.header()} | {:error, :no_header | {:unknown_version, integer()}}
  def parse_header(text) do
    # a Windows checkout (autocrlf) turns the written LF into CRLF; the header reads the same
    text = String.replace(text, "\r\n", "\n")

    case Regex.run(
           ~r/\A(?:---\n(?:(?!---\n)[^\n]*\n)*?---\n)?<!-- GENERATED v(\d+) by ([^;\n]+);([^\n]*)\n?/,
           text,
           return: :index
         ) do
      nil ->
        {:error, :no_header}

      [{start, len}, {vs, vl}, {gs, gl}, _] ->
        version = text |> binary_part(vs, vl) |> String.to_integer()

        if version == @version do
          rest = binary_part(text, start + len, byte_size(text) - start - len)
          {:ok, %{version: version, generator: binary_part(text, gs, gl), sources: sources(rest)}}
        else
          {:error, {:unknown_version, version}}
        end
    end
  end

  @doc false
  # True for a text whose first line after the optional frontmatter opens the unversioned header
  # of an older generator (`<!-- GENERATED by `); the Go side reads it as mdscan.OlderGeneratorHeader.
  @spec older_generator?(String.t()) :: boolean()
  def older_generator?(text),
    do:
      Regex.match?(
        # a front matter delimiter is `---` followed by blanks and a CR, as the binary reads it
        ~r/\A(?:---[ \t\r]*\n(?:(?!---[ \t\r]*\n)[^\n]*\n)*?---[ \t\r]*\n)?<!-- GENERATED by /,
        text
      )

  defp sources(rest) do
    rest
    |> String.split("\n")
    |> Enum.take_while(&(&1 != "-->"))
    |> Enum.flat_map(fn line ->
      case Regex.run(~r/\A  (\S+) (\S+) (\S+)\z/, line) do
        [_, repo, version, path] -> [{repo, version, path}]
        _ -> []
      end
    end)
  end

  @spec format_error(term()) :: String.t()
  def format_error({:missing_source, path}) do
    "buenzli.rules_sync: missing source #{path}. The playbook is the :buenzli_elixir git " <>
      "dependency and the upstream usage rules live in the dependency they are named after: " <>
      "run `mix deps.get` to fetch them (see the package README, \"Install\"). Nothing was written."
  end

  def format_error({:house_unreadable, path, reason}) do
    "buenzli.rules_sync: cannot read the house file #{path} " <>
      "(#{:file.format_error(reason)}). Fix the file or `house` in buenzli.toml. " <>
      "Nothing was written."
  end

  def format_error({:stale_edit, %{source: source, match: match} = edit}) do
    "buenzli.rules_sync: the #{edit[:action]} entry for #{source} no longer matches its " <>
      "upstream text (#{edit[:reason]}). Remove or update it in your upstream edits file. " <>
      "Match: #{inspect(String.slice(match, 0, 80))}"
  end

  def format_error({:unlocked, repo}) do
    "buenzli.rules_sync: #{repo} is not in mix.lock, so the generated headers would carry " <>
      "no commit. Run `mix deps.get` to lock it. Nothing was written."
  end

  def format_error({:path_dependency, repo}) do
    "buenzli.rules_sync: #{repo} is a path dependency and path dependencies carry no commit, " <>
      "so the generated headers cannot name one. Use a git dependency, for example " <>
      "`git: \"file:///abs/path/to/clone\", ref: \"<sha>\"` (with `subdir: \"stacks/elixir/checks\"`). Nothing was written."
  end

  def format_error({:symlink, path}) do
    "buenzli.rules_sync: #{path} (or its folder) is a symlink; the task never writes through " <>
      "one. Remove the link. Nothing was written."
  end

  def format_error({:whitespace, value}) do
    "buenzli.rules_sync: #{inspect(value)} contains whitespace, which the generated header " <>
      "(one space-separated line per source) cannot carry. Rename the path. Nothing was written."
  end

  def format_error({:unknown_version, path, version}) do
    "buenzli.rules_sync: unknown generated-header version v#{version} in #{path}; this " <>
      "version of :buenzli_elixir writes and reads v#{@version} only. Update " <>
      ":buenzli_elixir (or remove the file). Nothing was written."
  end

  def format_error({:hand_written, path}) do
    "buenzli.rules_sync: #{path} has no GENERATED header (a hand-written file); " <>
      "#{@generator} will not overwrite or check it: run the rules-migrate skill if it holds " <>
      "rule ids of the playbook (a new name does not change them), else rename it. " <>
      "Nothing was written."
  end

  def format_error({:older_generator, path}) do
    "buenzli.rules_sync: #{path} carries the header of an older generator without a version " <>
      "(<!-- GENERATED by ...): it is that generator's output, not a hand copy. Remove that " <>
      "generator (its task, config and hook), delete the files it wrote, then run " <>
      "mix buenzli.rules_sync again. Nothing was written."
  end

  def format_error({:bad_config, message}) do
    "buenzli.rules_sync: invalid rule config (buenzli.toml): #{message}. Nothing was written."
  end

  def format_error({:no_binary, message}), do: message

  def format_error({:missing_checkout, dir}) do
    "buenzli.rules_sync: the playbook checkout #{dir} has no core/ folder, which " <>
      "`buenzli fetch-rules` reads. The :buenzli_elixir git dependency is not fetched: run " <>
      "`mix deps.get`. Nothing was written."
  end

  def format_error(other), do: "buenzli.rules_sync: #{inspect(other)}"

  @doc false
  # The generator name the header carries.
  def generator, do: @generator

  # The token of the headers written before 0.4.0, built from parts (never one literal).
  @legacy_generator "mix " <> "guard" <> "rails.rules_sync"

  @doc false
  # True for a header token this generator owns: its own and the pre-0.4.0 one. `Output`
  # (prune, the extra-file list) and `Render` (the foreign glob-table entries) decide
  # ownership only through this predicate.
  @spec own_generator?(String.t()) :: boolean()
  def own_generator?(token), do: token in [@generator, @legacy_generator]

  @doc false
  # The header grammar version this generator writes and reads.
  def version, do: @version

  @doc """
  Writes a built file map under `root`: every target is checked first (a symlink at a
  target or in the folders below `root` is `{:error, {:symlink, path}}` and nothing is
  written), then each file goes to a temp file in its folder and is renamed into place, so
  a link is never followed and a reader never sees half a file. The symlink check is not
  race-proof against an attacker who writes into these folders concurrently (the temp file
  is created exclusively, the folders are not locked); it guards against a stray link.
  """
  @spec write(Path.t(), %{Path.t() => String.t()}) :: :ok | {:error, {:symlink, Path.t()}}
  defdelegate write(root, files), to: Output

  @doc """
  Deletes the files in the output folder whose header names this generator (or its
  pre-0.4.0 token, `own_generator?/1`) and that
  `files` (the result of `build/1`) does not contain. Returns the deleted paths, relative
  to the root, so the caller can log them. Hand-written files and files of another
  generator stay.
  """
  @spec prune(keyword() | map(), %{Path.t() => String.t()}) ::
          {:ok, [Path.t()]} | {:error, term()}
  defdelegate prune(opts, files), to: Output

  @doc false
  defdelegate dep_path(root, deps_paths, name), to: Options
end
