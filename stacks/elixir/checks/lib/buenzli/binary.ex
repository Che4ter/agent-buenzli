defmodule Buenzli.Binary do
  @moduledoc """
  Finds the `buenzli` binary `mix buenzli.rules_sync` runs: `BUENZLI_BIN`, a verified cache, or
  a verified download of the release asset.

  The trust anchor is the commit the project pinned: its `SHA256SUMS` (at the repo root of the
  `:buenzli_elixir` checkout) names the sum of every release asset. `resolve/3` goes through
  these steps in order, each only when the earlier ones passed:

    1. `BUENZLI_BIN` set and non-empty: it must be an absolute path to an executable regular
       file. With `BUENZLI_BIN_UNVERIFIED` exactly `1` that is the end (`:env_unverified`; no
       `SHA256SUMS`, no lock, no network).
    2. The asset name of this host (`Buenzli.Binary.Platform`).
    3. `<checkout>/SHA256SUMS`, parsed strictly (`Buenzli.Binary.Sums`), with a line for the asset.
    4. With `BUENZLI_BIN`: its sha256 must equal that line (`:env`).
    5. `<cache_dir>/<asset>`: the sum matches (`:cache`), or the file is deleted and the
       download goes on.
    6. The release base from `mix.lock`, then `<base>/v<version>/<asset>` through
       `Buenzli.Binary.Download`; the sum is checked in memory, the bytes are written to a temp
       name, made executable and renamed into place (`:download`). The temp file is deleted on
       every failure path; a rename that fails while the target already holds the right bytes
       (a racing resolver) counts as success.

  The cache is `<build path>/buenzli/<version>/`, where the version is the one of this package
  (read while the dependency compiles in its own project, never from `Application.spec`, which
  is nil in a Mix task that did not load the app). No path to a binary is ever read from a file
  in the project.

  Accepted residual (TOCTOU): the verified path is opened again by `System.cmd/3` afterwards,
  and the cache lives in `_build` next to the code that verifies it, so whoever can write there
  can already change the build. The case that remains is one `MIX_BUILD_PATH` shared by
  projects whose `SHA256SUMS` differ; each run re-checks the cache against its own sums, but
  another run may replace the file between the check and the start.

  Every error is `{:error, {:no_binary, line}}`: one line that starts with the caller's label
  (the `:task` option, default `buenzli.rules_sync: `; `resolve_for_task!/3` passes the calling
  task, such as `buenzli.spec_check: `; `run/2` uses `Buenzli.Binary.run: `), says what happened and names
  `BUENZLI_BIN` as the way out.

  ## From a project test or CI

  `run/2` is the public way to run the binary from a project's own ExUnit test or CI step: it
  loads the OTP applications (`ensure_apps!/0`), resolves the binary as the Mix tasks do and
  returns its output and exit code. `mix buenzli.docs_check` is built on it.

      test "the docs guard is green" do
        assert {out, 0} = Buenzli.Binary.run(["docs", "check"], stderr_to_stdout: true), out
      end
  """

  require Logger

  alias Buenzli.Binary.Download
  alias Buenzli.Binary.Platform
  alias Buenzli.Binary.Sums
  alias Buenzli.RulesSync.Options
  alias Buenzli.RulesSync.Sources

  @version Mix.Project.config()[:version]
  @task "buenzli.rules_sync"
  @prefix @task <> ": "
  @hint " (set BUENZLI_BIN to a buenzli binary that matches SHA256SUMS to skip the download)"
  @unverified_hint " (to run a binary you built, set BUENZLI_BIN and BUENZLI_BIN_UNVERIFIED=1)"
  @stale_tmp_seconds 3600
  @run_task "Buenzli.Binary.run"
  # The OTP applications of the download (`Buenzli.Binary.Download`): TLS, the OS CA store and
  # :httpc. Mix >= 1.15 prunes the code path of every OTP application no project application
  # lists, and a `runtime: false` dependency's extra_applications do not count.
  @apps [:crypto, :public_key, :ssl, :inets]

  @type source :: :env | :env_unverified | :cache | :download
  @type result :: {:ok, %{path: Path.t(), source: source()}} | {:error, {:no_binary, String.t()}}

  @doc """
  Puts the OTP applications the download needs (`:crypto`, `:public_key`, `:ssl`, `:inets`) on
  the code path and loads them (`Mix.ensure_application!/1`). Every Mix task of this package
  that resolves the binary calls it first: in a consumer with the dependency `runtime: false`
  Mix has pruned them, and `:public_key.cacerts_get/0` would be undefined. Raises `Mix.Error`
  when the Erlang install lacks one of them.
  """
  @spec ensure_apps!() :: :ok
  def ensure_apps!, do: Enum.each(@apps, &Mix.ensure_application!/1)

  @doc """
  Runs the `buenzli` binary with `args` and returns `{output, exit_status}`; a non-zero exit is
  returned, not raised. Calls `ensure_apps!/0`, then resolves the binary the way the Mix tasks
  do: the `:buenzli_elixir` checkout from the project's deps (the lookup of
  `mix buenzli.rules_sync`), then `resolve/3`, with the same warnings on stderr. The binary
  runs in the root; its stderr is inherited unless `stderr_to_stdout: true`.

  Options: `:root` (the Mix project root, default the working folder), `:task` (the name that
  starts every message, default `Buenzli.Binary.run`), `:stderr_to_stdout` (default `false`);
  the others go to `resolve/3` (tests: `:env` and the like).

  Without a usable binary it raises `Mix.Error` (exit status 2) with the one line of
  `resolve/3`, and runs nothing.
  """
  @spec run([String.t()], keyword()) :: {String.t(), non_neg_integer()}
  def run(args, opts \\ []) when is_list(args) do
    ensure_apps!()
    root = Keyword.get_lazy(opts, :root, &File.cwd!/0)
    task = Keyword.get(opts, :task, @run_task)
    resolve_opts = Keyword.drop(opts, [:root, :task, :stderr_to_stdout])
    bin = resolve_for_task!(root, task, resolve_opts)

    # unsafe-ok: cmd: the binary is the verified (or explicitly unverified) buenzli binary,
    # the args are the caller's own argv, no shell
    System.cmd(bin, args,
      cd: root,
      stderr_to_stdout: Keyword.get(opts, :stderr_to_stdout, false)
    )
  end

  # The resolve of a task that runs the binary: the checkout from the project's deps, the
  # unverified and the pin warning, a failure as one exit-2 line.
  @doc false
  @spec resolve_for_task!(Path.t(), String.t(), keyword()) :: Path.t()
  def resolve_for_task!(root, task, opts \\ []) do
    playbook = Options.playbook(root, Options.mix_deps_paths())

    case resolve(root, Path.expand(playbook, root), Keyword.put(opts, :task, task)) do
      {:ok, %{path: path, source: source}} ->
        if source == :env_unverified, do: warn_unverified(task)
        if source in [:download, :cache], do: warn_unpinned(root, @version, task)
        path

      {:error, {:no_binary, message}} ->
        Mix.raise(message, exit_status: 2)
    end
  end

  @doc "The version of this package (the release the binary is downloaded from)."
  @spec default_version() :: String.t()
  def default_version, do: @version

  @doc "The default cache folder: `<build path>/buenzli/<version>`, inside the build path."
  @spec default_cache_dir(String.t()) :: Path.t()
  def default_cache_dir(version \\ @version),
    do: Path.join([Mix.Project.build_path(), "buenzli", version])

  @doc """
  The release download base of a git URL: `{:ok, "https://github.com/<o>/<r>/releases/download"}`
  for `https://github.com/o/r(.git)`, the scp-style and ssh URL forms of the same
  host and path; `:error` for any other host or form.
  """
  @spec release_base(String.t()) :: {:ok, String.t()} | :error
  def release_base(git_url) when is_binary(git_url) do
    Enum.find_value(github_forms(), :error, fn form ->
      case Regex.run(form, git_url) do
        [_, owner, repo] when owner not in [".", ".."] and repo not in [".", ".."] ->
          {:ok, "https://github.com/#{owner}/#{repo}/releases/download"}

        _ ->
          nil
      end
    end)
  end

  defp github_forms do
    [
      ~r/\Ahttps:\/\/github\.com\/([A-Za-z0-9_.-]+)\/([A-Za-z0-9_.-]+?)(?:\.git)?\z/,
      ~r/\Agit\x40github\.com:([A-Za-z0-9_.-]+)\/([A-Za-z0-9_.-]+?)(?:\.git)?\z/,
      ~r/\Assh:\/\/git\x40github\.com\/([A-Za-z0-9_.-]+)\/([A-Za-z0-9_.-]+?)(?:\.git)?\z/
    ]
  end

  @doc """
  Prints the one warning of an unverified `BUENZLI_BIN` run to stderr (`Mix.shell().error/1`).
  `task` names the Mix task in the message prefix (default `buenzli.rules_sync`).
  """
  @spec warn_unverified(String.t()) :: :ok
  def warn_unverified(task \\ @task),
    do:
      Mix.shell().error(
        prefix(task) <> "BUENZLI_BIN is used without a checksum check (BUENZLI_BIN_UNVERIFIED=1)"
      )

  @doc """
  Prints one warning line to stderr when `<root>/mix.lock` does not pin `:buenzli_elixir` to the
  tag `v<version>`: the downloaded or cached binary is the release `v<version>`, which may lag a
  branch or sha checkout. Silent for a tag pin of that release. `version` is this package's
  version unless a test passes another.
  """
  @spec warn_unpinned(Path.t(), String.t(), String.t()) :: :ok
  def warn_unpinned(root, version \\ @version, task \\ @task) do
    lock = root |> Path.join("mix.lock") |> File.read() |> Options.lock_text()

    if Sources.lock_tag(lock, Options.playbook_repo()) == "v" <> version do
      :ok
    else
      Mix.shell().error(
        prefix(task) <>
          "buenzli_elixir is not pinned to the release tag v#{version}; " <>
          "running the v#{version} release binary"
      )
    end
  end

  @doc """
  Resolves the binary. `root` is the project root (for `mix.lock`), `checkout` the folder of the
  `:buenzli_elixir` checkout (for `SHA256SUMS`).

  Options (tests only): `:env` (default `System.get_env()`, also given to `Platform`), `:os_type`
  and `:system_arch` (the host by default), `:task` (the Mix task named in messages, default
  `buenzli.rules_sync`), `:version`, `:cache_dir`, `:release_base` (default
  from `<root>/mix.lock`) and `:download_opts` (for `Buenzli.Binary.Download.get/2`).
  """
  @spec resolve(Path.t(), Path.t(), keyword()) :: result()
  def resolve(root, checkout, opts \\ []) do
    env = Keyword.get_lazy(opts, :env, &System.get_env/0)

    result =
      with {:ok, bin} <- env_binary(env) do
        if bin && env["BUENZLI_BIN_UNVERIFIED"] == "1" do
          {:ok, %{path: bin, source: :env_unverified}}
        else
          verified(bin, root, checkout, env, opts)
        end
      end

    case {result, Keyword.get(opts, :task, @task)} do
      {{:error, {:no_binary, @prefix <> line}}, task} when task != @task ->
        {:error, {:no_binary, prefix(task) <> line}}

      {result, _} ->
        result
    end
  end

  @doc "The version of this package, which names the release asset."
  @spec version() :: String.t()
  def version, do: @version

  defp prefix(task), do: task <> ": "

  defp verified(bin, root, checkout, env, opts) do
    with {:ok, asset} <- asset(env, opts),
         {:ok, want} <- expected_sum(checkout, asset) do
      if bin do
        from_env(bin, asset, want)
      else
        from_cache_or_download(root, asset, want, opts)
      end
    end
  end

  # ---- step 1: BUENZLI_BIN

  defp env_binary(env) do
    case env["BUENZLI_BIN"] do
      value when value in [nil, ""] ->
        {:ok, nil}

      value ->
        with :absolute <- Path.type(value),
             {:ok, %File.Stat{type: :regular, mode: mode}} <- File.stat(value),
             true <- Bitwise.band(mode, 0o111) != 0 do
          {:ok, value}
        else
          _ ->
            error(
              "BUENZLI_BIN must name the buenzli binary (an absolute path to an executable file)"
            )
        end
    end
  end

  # ---- steps 2 and 3: asset name and SHA256SUMS

  defp asset(env, opts) do
    result =
      Platform.asset_name(
        opts[:os_type] || :os.type(),
        opts[:system_arch] || List.to_string(:erlang.system_info(:system_architecture)),
        env
      )

    with {:error, message} <- result, do: error(message, @unverified_hint)
  end

  defp expected_sum(checkout, asset) do
    with {:ok, text} <- read_sums(checkout),
         {:ok, sums} <- parse_sums(text) do
      case Map.fetch(sums, asset) do
        {:ok, sum} -> {:ok, sum}
        :error -> error("SHA256SUMS has no line for #{asset}", @unverified_hint)
      end
    end
  end

  defp read_sums(checkout) do
    case File.read(Path.join(checkout, "SHA256SUMS")) do
      {:ok, text} ->
        {:ok, text}

      {:error, _} ->
        error(
          "no SHA256SUMS in the buenzli_elixir checkout (a release tag carries it; for a path " <>
            "dependency set BUENZLI_BIN and BUENZLI_BIN_UNVERIFIED=1)"
        )
    end
  end

  defp parse_sums(text) do
    case Sums.parse(text) do
      {:ok, sums} -> {:ok, sums}
      {:error, {:file, reason}} -> error("SHA256SUMS: #{reason}", @unverified_hint)
      {:error, {line, reason}} -> error("SHA256SUMS line #{line}: #{reason}", @unverified_hint)
    end
  end

  # ---- step 4: BUENZLI_BIN against the sum

  defp from_env(bin, asset, want) do
    case File.read(bin) do
      {:ok, bytes} ->
        if same?(bytes, want),
          do: {:ok, %{path: bin, source: :env}},
          else:
            error(
              "#{asset} from BUENZLI_BIN does not match SHA256SUMS; use the buenzli binary of " <>
                "this release, unset BUENZLI_BIN to download it, or set BUENZLI_BIN_UNVERIFIED=1"
            )

      {:error, reason} ->
        error("cannot read BUENZLI_BIN (#{:file.format_error(reason)})")
    end
  end

  # ---- step 5: the cache

  defp from_cache_or_download(root, asset, want, opts) do
    version = Keyword.get(opts, :version, @version)
    cache_dir = Keyword.get_lazy(opts, :cache_dir, fn -> default_cache_dir(version) end)
    # unsafe-ok: path: the cache folder is the build path plus the package version, the file name
    # is an asset name from Platform's closed grammar; nothing comes from request or project input
    path = Path.join(cache_dir, asset)

    case check_cache(path, asset, want, Keyword.get(opts, :task, @task)) do
      :hit -> {:ok, %{path: path, source: :cache}}
      :miss -> download(root, asset, want, version, path, opts)
      {:error, _} = error -> error
    end
  end

  # :hit when the one read matches, :miss when absent (a wrong file is deleted first).
  defp check_cache(path, asset, want, task) do
    case File.read(path) do
      {:ok, bytes} ->
        if same?(bytes, want),
          do: restore_exec(path, asset),
          else: drop_cached(path, asset, task)

      {:error, :enoent} ->
        :miss

      {:error, _} ->
        drop_cached(path, asset, task)
    end
  end

  # A restored CI cache or artifact can lose the execute bit; `System.cmd/3` would then raise.
  defp restore_exec(path, asset) do
    with {:ok, %File.Stat{mode: mode}} <- File.stat(path),
         0 <- Bitwise.band(mode, 0o100),
         {:error, reason} <- File.chmod(path, 0o755) do
      error("cannot make the cached #{asset} executable (#{:file.format_error(reason)}): #{path}")
    else
      _ -> :hit
    end
  end

  defp drop_cached(path, asset, task) do
    case File.rm(path) do
      :ok ->
        Logger.warning(
          prefix(task) <> "the cached #{asset} does not match SHA256SUMS; downloading it again"
        )

        :miss

      {:error, reason} ->
        error(
          "cannot remove the cached #{asset} that does not match SHA256SUMS " <>
            "(#{:file.format_error(reason)}): #{path}"
        )
    end
  end

  # ---- step 6: lock, download, verify, install

  defp download(root, asset, want, version, path, opts) do
    with {:ok, base} <- base(root, opts),
         {:ok, bytes} <- fetch("#{base}/v#{version}/#{asset}", asset, version, opts),
         :ok <- verify_download(bytes, asset, want) do
      install(bytes, path, want, asset)
    end
  end

  defp base(root, opts) do
    case Keyword.fetch(opts, :release_base) do
      {:ok, base} ->
        {:ok, base}

      :error ->
        url =
          root
          |> Path.join("mix.lock")
          |> File.read()
          |> Options.lock_text()
          |> Sources.lock_git_url(Options.playbook_repo())

        with url when is_binary(url) <- url,
             {:ok, base} <- release_base(url) do
          {:ok, base}
        else
          _ ->
            error(
              "cannot tell the release from mix.lock (buenzli_elixir is not a github.com git dependency)"
            )
        end
    end
  end

  # `Download.get/2` runs in its own process: a cancelled request can still deliver late
  # messages, and they must die with that process, not reach the Mix task.
  defp fetch(url, asset, version, opts) do
    download_opts = opts |> Keyword.get(:download_opts, []) |> Keyword.put_new(:env, env(opts))
    wait = Keyword.get(download_opts, :timeout, 60_000) + 5_000
    get = Keyword.get(opts, :download_fun, &Download.get/2)
    result = run_unlinked(fn -> get.(url, download_opts) end, wait)

    with {:error, reason} <- result do
      error("cannot download #{asset} v#{version}: " <> download_text(reason, asset, version))
    end
  end

  # Unlinked and monitored: a crash in the download (or a late message it receives) never
  # reaches the caller; it becomes an error value.
  defp run_unlinked(fun, wait) do
    parent = self()
    ref = make_ref()
    {pid, monitor} = spawn_monitor(fn -> send(parent, {ref, fun.()}) end)

    receive do
      {^ref, result} ->
        Process.demonitor(monitor, [:flush])
        result

      {:DOWN, ^monitor, :process, ^pid, _reason} ->
        {:error, {:network, "the download process stopped"}}
    after
      wait ->
        Process.exit(pid, :kill)
        Process.demonitor(monitor, [:flush])
        {:error, {:network, "no answer in #{div(wait, 1000)} s"}}
    end
  end

  defp env(opts), do: Keyword.get_lazy(opts, :env, &System.get_env/0)

  defp download_text({:http_status, 404}, asset, version),
    do: "release v#{version} not published, or it has no #{asset}"

  defp download_text({:tls, _} = reason, _asset, _version),
    do: Download.error_text(reason) <> "; a TLS-intercepting proxy needs its CA in the OS store"

  defp download_text(reason, _asset, _version), do: Download.error_text(reason)

  defp verify_download(bytes, asset, want) do
    if same?(bytes, want),
      do: :ok,
      else: error("#{asset} from the download does not match SHA256SUMS")
  end

  # WRITE-01: temp name, chmod, rename; the temp file never survives a failure.
  defp install(bytes, path, want, asset) do
    sweep_stale_tmp(path)
    tmp = path <> ".tmp-" <> Base.url_encode64(:crypto.strong_rand_bytes(9), padding: false)

    result =
      with :ok <- File.mkdir_p(Path.dirname(path)),
           :ok <- File.write(tmp, bytes),
           :ok <- File.chmod(tmp, 0o755) do
        File.rename(tmp, path)
      end

    case result do
      :ok ->
        {:ok, %{path: path, source: :download}}

      {:error, reason} ->
        _ = File.rm(tmp)
        raced(path, want, asset, reason)
    end
  end

  # Temp files of a killed run. Only files older than an hour go: a concurrent resolver's
  # live temp file is seconds old.
  defp sweep_stale_tmp(path) do
    limit = System.os_time(:second) - @stale_tmp_seconds

    # No Path.wildcard: the cache path is a literal, `[`, `{` and `*` in it are not patterns.
    dir = Path.dirname(path)
    prefix = Path.basename(path) <> ".tmp-"

    with {:ok, names} <- File.ls(dir) do
      for name <- names,
          String.starts_with?(name, prefix),
          tmp <- [Path.join(dir, name)],
          {:ok, %File.Stat{type: :regular, mtime: mtime}} <- [File.stat(tmp, time: :posix)],
          mtime < limit do
        File.rm(tmp)
      end
    end

    :ok
  end

  # A racing resolver may have put the same verified file there first.
  defp raced(path, want, asset, reason) do
    case File.read(path) do
      {:ok, bytes} ->
        if same?(bytes, want),
          do: {:ok, %{path: path, source: :download}},
          else: write_failed(asset, reason)

      _ ->
        write_failed(asset, reason)
    end
  end

  defp write_failed(asset, reason),
    do: error("cannot write #{asset} to the cache (#{:file.format_error(reason)})")

  defp same?(bytes, want_hex) do
    {:ok, want} = Base.decode16(want_hex, case: :lower)
    :crypto.hash_equals(:crypto.hash(:sha256, bytes), want)
  end

  defp error(text, hint \\ @hint) do
    line = if String.contains?(text, "BUENZLI_BIN"), do: text, else: text <> hint
    {:error, {:no_binary, @prefix <> line}}
  end
end
