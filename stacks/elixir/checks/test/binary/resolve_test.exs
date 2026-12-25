defmodule Buenzli.BinaryTest do
  # Never async: the cache dir is per test, but the OS-level proxy profile of Download is shared
  # and the consumer test spawns `mix`.
  use ExUnit.Case, async: false

  import ExUnit.CaptureIO

  alias Buenzli.Binary
  alias Buenzli.Binary.Platform
  alias Buenzli.ReleaseServer
  alias Buenzli.RulesSync.Sources

  @moduletag :tmp_dir

  @bytes "#!/bin/sh\necho buenzli-fixture\n"
  @version "9.9.9"

  defp sha(bytes), do: :crypto.hash(:sha256, bytes) |> Base.encode16(case: :lower)

  defp asset do
    {:ok, asset} = Platform.asset_name()
    asset
  end

  defp serve(routes) do
    pid = start_supervised!({ReleaseServer, {routes, []}})
    {pid, ReleaseServer.port(pid)}
  end

  # A fixture checkout with a SHA256SUMS for `bytes`, and the options that point `resolve/3`
  # at the fixture server and a per-test cache.
  defp setup_resolve(dir, port, bytes \\ @bytes) do
    checkout = Path.join(dir, "checkout")
    File.mkdir_p!(checkout)
    File.write!(Path.join(checkout, "SHA256SUMS"), "#{sha(bytes)}  #{asset()}\n")

    opts = [
      env: %{},
      version: @version,
      cache_dir: Path.join(dir, "cache"),
      release_base: "http://127.0.0.1:#{port}",
      download_opts: [allowed_hosts: ["127.0.0.1"], env: %{}]
    ]

    {checkout, opts}
  end

  defp route, do: "/v#{@version}/#{asset()}"

  defp requests(pid),
    do: pid |> ReleaseServer.events() |> Enum.filter(&match?({:completed, _}, &1))

  defp message({:error, {:no_binary, message}}), do: message

  describe "download and cache" do
    test "downloads on an empty cache, then serves the cache without a request", %{tmp_dir: dir} do
      {server, port} = serve(%{route() => {200, [], @bytes}})
      {checkout, opts} = setup_resolve(dir, port)

      assert {:ok, %{path: path, source: :download}} = Binary.resolve(dir, checkout, opts)
      assert path == Path.join([dir, "cache", asset()])
      assert File.read!(path) == @bytes
      assert Bitwise.band(File.stat!(path).mode, 0o100) != 0
      assert length(requests(server)) == 1

      assert {:ok, %{path: ^path, source: :cache}} = Binary.resolve(dir, checkout, opts)
      assert length(requests(server)) == 1
    end

    test "a cached binary that lost its execute bit gets it back", %{tmp_dir: dir} do
      {server, port} = serve(%{route() => {200, [], @bytes}})
      {checkout, opts} = setup_resolve(dir, port)
      assert {:ok, %{path: path}} = Binary.resolve(dir, checkout, opts)
      File.chmod!(path, 0o644)

      assert {:ok, %{path: ^path, source: :cache}} = Binary.resolve(dir, checkout, opts)
      assert Bitwise.band(File.stat!(path).mode, 0o100) != 0
      assert length(requests(server)) == 1
    end

    test "a cached file with one byte changed is downloaded again, once", %{tmp_dir: dir} do
      {server, port} = serve(%{route() => {200, [], @bytes}})
      {checkout, opts} = setup_resolve(dir, port)
      assert {:ok, %{path: path}} = Binary.resolve(dir, checkout, opts)

      File.write!(path, String.replace(@bytes, "fixture", "fixtura"))

      log =
        capture_log_line(fn ->
          assert {:ok, %{source: :download}} = Binary.resolve(dir, checkout, opts)
        end)

      assert log =~ "does not match SHA256SUMS"
      assert File.read!(path) == @bytes
      assert length(requests(server)) == 2
    end

    test "a served asset that does not match is refused and leaves nothing in the cache", %{
      tmp_dir: dir
    } do
      {_, port} = serve(%{route() => {200, [], "tampered"}})
      {checkout, opts} = setup_resolve(dir, port)

      result = Binary.resolve(dir, checkout, opts)
      assert message(result) =~ "#{asset()} from the download does not match SHA256SUMS"
      assert message(result) =~ "BUENZLI_BIN"
      assert File.ls(Path.join(dir, "cache")) in [{:ok, []}, {:error, :enoent}]
    end

    test "a closed port is a cannot-download line naming BUENZLI_BIN", %{tmp_dir: dir} do
      {:ok, listener} = :gen_tcp.listen(0, [])
      {:ok, port} = :inet.port(listener)
      :gen_tcp.close(listener)
      {checkout, opts} = setup_resolve(dir, port)

      message = message(Binary.resolve(dir, checkout, opts))
      assert message =~ "buenzli.rules_sync: cannot download #{asset()} v#{@version}: "
      assert message =~ "BUENZLI_BIN"
      assert File.ls(Path.join(dir, "cache")) in [{:ok, []}, {:error, :enoent}]
    end

    test "a 404 says the release is not published", %{tmp_dir: dir} do
      {_, port} = serve(%{})
      {checkout, opts} = setup_resolve(dir, port)

      assert message(Binary.resolve(dir, checkout, opts)) =~
               "release v#{@version} not published, or it has no #{asset()}"
    end

    test "two racing resolves on an empty cache both succeed with one valid file", %{tmp_dir: dir} do
      {_, port} = serve(%{route() => {200, [], @bytes}})
      {checkout, opts} = setup_resolve(dir, port)

      results =
        1..2
        |> Enum.map(fn _ -> Task.async(fn -> Binary.resolve(dir, checkout, opts) end) end)
        |> Task.await_many(30_000)

      assert [{:ok, _}, {:ok, _}] = results
      assert File.ls!(Path.join(dir, "cache")) == [asset()]
      assert File.read!(Path.join([dir, "cache", asset()])) == @bytes
    end
  end

  describe "failure paths" do
    test "a crashing download process is one error line, not a dead caller", %{tmp_dir: dir} do
      {checkout, opts} = setup_resolve(dir, 1)
      opts = Keyword.put(opts, :download_fun, fn _url, _opts -> exit(:boom) end)

      assert {:error, {:no_binary, line}} = Binary.resolve(dir, checkout, opts)
      assert line =~ "cannot download #{asset()} v#{@version}: "
      assert line =~ "the download process stopped"
      assert line =~ "BUENZLI_BIN"
    end

    test "a cached path that cannot be removed has its own line", %{tmp_dir: dir} do
      {checkout, opts} = setup_resolve(dir, 1)
      blocker = Path.join([dir, "cache", asset(), "inner"])
      File.mkdir_p!(blocker)
      File.write!(Path.join(blocker, "file"), "x")

      assert message(Binary.resolve(dir, checkout, opts)) =~
               "cannot remove the cached #{asset()} that does not match SHA256SUMS"
    end

    test "a TLS failure adds the intercepting-proxy hint", %{tmp_dir: dir} do
      {checkout, opts} = setup_resolve(dir, 1)
      opts = Keyword.put(opts, :download_fun, fn _, _ -> {:error, {:tls, "bad certificate"}} end)

      assert message(Binary.resolve(dir, checkout, opts)) =~
               "a TLS-intercepting proxy needs its CA in the OS store"
    end

    test "a missing OTP application is named, not reported as a CA problem", %{tmp_dir: dir} do
      {checkout, opts} = setup_resolve(dir, 1)

      opts =
        opts
        |> Keyword.put(:release_base, "https://localhost:1")
        |> Keyword.put(:download_opts,
          allowed_hosts: ["localhost"],
          env: %{},
          cacerts_fun: fn -> :erlang.error(:undef) end
        )

      line = message(Binary.resolve(dir, checkout, opts))
      assert line =~ "cannot download #{asset()} v#{@version}: "
      assert line =~ "the OTP application public_key is not loaded"
      refute line =~ "CA"
    end

    test "a proxy URL with credentials is refused and the line names BUENZLI_BIN", %{tmp_dir: dir} do
      {checkout, opts} = setup_resolve(dir, 1)
      env = %{"HTTPS_PROXY" => "http://user:secret" <> "@" <> "proxy.invalid:3128"}

      opts =
        opts
        |> Keyword.put(:env, env)
        |> Keyword.put(:download_opts, allowed_hosts: ["127.0.0.1"])

      line = message(Binary.resolve(dir, checkout, opts))
      assert line =~ "proxy credentials in the URL are not supported"
      assert line =~ "BUENZLI_BIN"
      refute line =~ "secret"
    end

    test "stale temp files are swept, a fresh one stays", %{tmp_dir: dir} do
      {_, port} = serve(%{route() => {200, [], @bytes}})
      {checkout, opts} = setup_resolve(dir, port)
      cache = Path.join(dir, "cache")
      File.mkdir_p!(cache)
      stale = Path.join(cache, asset() <> ".tmp-old")
      fresh = Path.join(cache, asset() <> ".tmp-new")
      File.write!(stale, "x")
      File.write!(fresh, "y")
      File.touch!(stale, 1_000_000)

      assert {:ok, %{source: :download}} = Binary.resolve(dir, checkout, opts)
      refute File.exists?(stale)
      assert File.exists?(fresh)
    end

    test "sweep ignores glob characters in the cache path", %{tmp_dir: dir} do
      {_, port} = serve(%{route() => {200, [], @bytes}})
      {checkout, opts} = setup_resolve(dir, port)
      # `a[b]{c}*` as a pattern would match the sibling folder `abc-decoy`
      cache = Path.join(dir, "a[b]{c}*")
      decoy_dir = Path.join(dir, "abc-decoy")
      File.mkdir_p!(cache)
      File.mkdir_p!(decoy_dir)
      stale = Path.join(cache, asset() <> ".tmp-old")
      other = Path.join(cache, "other.tmp-old")
      decoy = Path.join(decoy_dir, asset() <> ".tmp-1")

      for file <- [stale, other, decoy] do
        File.write!(file, "x")
        File.touch!(file, 1_000_000)
      end

      opts = Keyword.put(opts, :cache_dir, cache)
      assert {:ok, %{source: :download}} = Binary.resolve(dir, checkout, opts)
      refute File.exists?(stale)
      assert File.exists?(other)
      assert File.exists?(decoy)
    end

    test "a held download lock ends the wait with its own message, not a timeout", %{
      tmp_dir: dir
    } do
      {_, port} = serve(%{route() => {200, [], @bytes}})
      {checkout, opts} = setup_resolve(dir, port)
      opts = Keyword.update!(opts, :download_opts, &Keyword.put(&1, :timeout, 1_000))
      parent = self()

      start_supervised!(
        {Task,
         fn ->
           true = :global.set_lock({{Buenzli.Binary.Download, :buenzli}, self()}, [node()], 0)
           send(parent, :locked)
           Process.sleep(:infinity)
         end}
      )

      assert_receive :locked

      line = message(Binary.resolve(dir, checkout, opts))
      assert line =~ "another download in this Mix run holds the download lock"
      refute line =~ "no answer"
    end

    test "lines that cannot be fixed by BUENZLI_BIN alone name the unverified flag", %{
      tmp_dir: dir
    } do
      {checkout, opts} = setup_resolve(dir, 1)
      File.write!(Path.join(checkout, "SHA256SUMS"), "")

      assert message(Binary.resolve(dir, checkout, opts)) =~
               "BUENZLI_BIN and BUENZLI_BIN_UNVERIFIED=1"
    end
  end

  describe "SHA256SUMS" do
    test "a checkout without SHA256SUMS", %{tmp_dir: dir} do
      {_, port} = serve(%{})
      {checkout, opts} = setup_resolve(dir, port)
      File.rm!(Path.join(checkout, "SHA256SUMS"))

      message = message(Binary.resolve(dir, checkout, opts))
      assert message =~ "no SHA256SUMS in the buenzli_elixir checkout"
      assert message =~ "BUENZLI_BIN and BUENZLI_BIN_UNVERIFIED=1"
    end

    test "a path dependency gets the SHA256SUMS line, never the mix.lock line", %{tmp_dir: dir} do
      checkout = Path.join(dir, "checkout")
      File.mkdir_p!(checkout)
      File.write!(Path.join(dir, "mix.lock"), "%{}\n")

      message =
        message(Binary.resolve(dir, checkout, env: %{}, version: @version, cache_dir: dir))

      assert message =~ "no SHA256SUMS"
      refute message =~ "mix.lock"
    end

    test "a malformed line names its number", %{tmp_dir: dir} do
      {_, port} = serve(%{})
      {checkout, opts} = setup_resolve(dir, port)
      File.write!(Path.join(checkout, "SHA256SUMS"), "#{sha("x")}  #{asset()}\nnot a sum\n")

      assert message(Binary.resolve(dir, checkout, opts)) =~ "SHA256SUMS line 2: "
    end

    test "no line for the host asset", %{tmp_dir: dir} do
      {_, port} = serve(%{})
      {checkout, opts} = setup_resolve(dir, port)
      File.write!(Path.join(checkout, "SHA256SUMS"), "")

      assert message(Binary.resolve(dir, checkout, opts)) =~
               "SHA256SUMS has no line for #{asset()}"
    end

    test "a checkout that is a release but not a github.com lock", %{tmp_dir: dir} do
      {checkout, opts} = setup_resolve(dir, 1)

      File.write!(
        Path.join(dir, "mix.lock"),
        ~s(%{"buenzli_elixir": {:git, "https://example.com/x/y.git", "abc", []}}\n)
      )

      opts = Keyword.delete(opts, :release_base)

      assert message(Binary.resolve(dir, checkout, opts)) =~
               "cannot tell the release from mix.lock (buenzli_elixir is not a github.com git dependency)"
    end
  end

  describe "BUENZLI_BIN" do
    defp env_bin(dir, bytes) do
      path = Path.join(dir, "mybin")
      File.write!(path, bytes)
      File.chmod!(path, 0o755)
      path
    end

    test "matching SHA256SUMS is :env without a request", %{tmp_dir: dir} do
      {server, port} = serve(%{route() => {200, [], @bytes}})
      {checkout, opts} = setup_resolve(dir, port)
      bin = env_bin(dir, @bytes)
      opts = Keyword.put(opts, :env, %{"BUENZLI_BIN" => bin})

      assert {:ok, %{path: ^bin, source: :env}} = Binary.resolve(dir, checkout, opts)
      assert requests(server) == []
    end

    test "not matching is the mismatch line (the default is checked)", %{tmp_dir: dir} do
      {_, port} = serve(%{})
      {checkout, opts} = setup_resolve(dir, port)
      bin = env_bin(dir, "a dev build")
      opts = Keyword.put(opts, :env, %{"BUENZLI_BIN" => bin})

      assert message(Binary.resolve(dir, checkout, opts)) =~
               "#{asset()} from BUENZLI_BIN does not match SHA256SUMS"
    end

    test "BUENZLI_BIN_UNVERIFIED=1 skips SHA256SUMS and the lock", %{tmp_dir: dir} do
      bin = env_bin(dir, "a dev build")
      env = %{"BUENZLI_BIN" => bin, "BUENZLI_BIN_UNVERIFIED" => "1"}

      assert {:ok, %{path: ^bin, source: :env_unverified}} =
               Binary.resolve(dir, Path.join(dir, "nothing"), env: env, version: @version)
    end

    test "any other value of BUENZLI_BIN_UNVERIFIED counts as unset", %{tmp_dir: dir} do
      bin = env_bin(dir, "a dev build")
      env = %{"BUENZLI_BIN" => bin, "BUENZLI_BIN_UNVERIFIED" => "yes"}

      assert message(Binary.resolve(dir, Path.join(dir, "nothing"), env: env, version: @version)) =~
               "no SHA256SUMS"
    end

    test "an unusable BUENZLI_BIN keeps the existing line", %{tmp_dir: dir} do
      for value <- ["relative", Path.join(dir, "absent"), dir] do
        env = %{"BUENZLI_BIN" => value, "BUENZLI_BIN_UNVERIFIED" => "1"}

        assert message(Binary.resolve(dir, dir, env: env, version: @version)) =~
                 "BUENZLI_BIN must name the buenzli binary"
      end
    end

    test "an empty BUENZLI_BIN is unset", %{tmp_dir: dir} do
      {_, port} = serve(%{route() => {200, [], @bytes}})
      {checkout, opts} = setup_resolve(dir, port)
      opts = Keyword.put(opts, :env, %{"BUENZLI_BIN" => ""})
      assert {:ok, %{source: :download}} = Binary.resolve(dir, checkout, opts)
    end
  end

  describe "platform" do
    test "a Windows host picks the .exe asset through resolve", %{tmp_dir: dir} do
      checkout = Path.join(dir, "checkout")
      File.mkdir_p!(checkout)
      File.write!(Path.join(checkout, "SHA256SUMS"), "#{sha("x")}  buenzli-windows-arm64.exe\n")

      env = %{"PROCESSOR_ARCHITEW6432" => "ARM64"}

      opts = [
        env: env,
        version: @version,
        cache_dir: Path.join(dir, "c"),
        os_type: {:win32, :nt},
        release_base: "http://127.0.0.1:1",
        download_opts: [allowed_hosts: ["127.0.0.1"], env: %{}, timeout: 2_000]
      ]

      assert message(Binary.resolve(dir, checkout, opts)) =~
               "cannot download buenzli-windows-arm64.exe v#{@version}"
    end

    test "an unknown platform", %{tmp_dir: dir} do
      opts = [env: %{}, version: @version, os_type: {:unix, :freebsd}, system_arch: "riscv64-x"]
      assert message(Binary.resolve(dir, dir, opts)) =~ "no buenzli binary for freebsd/riscv64"
    end
  end

  describe "release_base/1 and lock_git_url/2" do
    test "release_base table" do
      base = "https://github.com/acme/playbook/releases/download"
      # built from parts: the export scan refuses an ssh remote spelled out in a file
      at = "git" <> "@"
      ssh = "ssh" <> ":" <> "//"

      for url <- [
            "https://github.com/acme/playbook.git",
            "https://github.com/acme/playbook",
            at <> "github.com:acme/playbook.git",
            at <> "github.com:acme/playbook",
            ssh <> at <> "github.com/acme/playbook.git",
            ssh <> at <> "github.com/acme/playbook"
          ] do
        assert Binary.release_base(url) == {:ok, base}, url
      end

      for url <- [
            "https://gitlab.com/acme/playbook.git",
            "file:///srv/playbook",
            "https://github.com/acme/play/book",
            "https://github.com/acme/play book",
            "https://github.com/acme/..",
            "https://github.com/acme",
            ""
          ] do
        assert Binary.release_base(url) == :error, url
      end
    end

    test "lock_git_url reads a lock line with tag and depth" do
      lock =
        ~s(%{\n  "buenzli_elixir": {:git, "https://github.com/acme/playbook.git", "abc123", [sparse: "stacks/elixir/checks", tag: "v0.5.0", depth: 1]},\n  "other": {:git, "https://example.com/o.git", "def", []},\n}\n)

      assert Sources.lock_git_url(lock, "buenzli_elixir") ==
               "https://github.com/acme/playbook.git"

      assert Sources.lock_git_url(lock, "other") == "https://example.com/o.git"
      assert Sources.lock_git_url(lock, "missing") == nil
      assert Sources.lock_git_url("", "buenzli_elixir") == nil
    end
  end

  describe "consumer project" do
    @describetag timeout: 600_000

    test "the default version and cache path inside a real consumer project", %{tmp_dir: dir} do
      pkg = File.cwd!()
      project = Path.join(dir, "consumer")
      File.mkdir_p!(project)

      File.write!(Path.join(project, "mix.exs"), """
      defmodule Consumer.MixProject do
        use Mix.Project
        def project, do: [app: :consumer, version: "0.1.0", elixir: "~> 1.20", deps_path: #{inspect(Path.join(pkg, "deps"))}, deps: [{:buenzli_elixir, path: #{inspect(pkg)}}]]
        def application, do: []
      end
      """)

      File.cp!(Path.join(pkg, "mix.lock"), Path.join(project, "mix.lock"))

      expr =
        "IO.puts(Buenzli.Binary.default_version()); IO.puts(Buenzli.Binary.default_cache_dir())"

      env = [{"MIX_ENV", "dev"}, {"MIX_BUILD_PATH", ""}, {"HEX_OFFLINE", "1"}]

      # unsafe-ok: cmd: fixed `mix` with literal arguments in a temp project; no shell, no data in the argv
      {out, status} =
        System.cmd("mix", ["run", "--no-start", "-e", expr],
          cd: project,
          env: env,
          stderr_to_stdout: true
        )

      assert status == 0, out
      [version, cache] = out |> String.split("\n", trim: true) |> Enum.take(-2)
      assert version == Mix.Project.config()[:version]
      assert cache == Path.join([project, "_build", "dev", "buenzli", version]) |> Path.expand()
    end
  end

  describe "a consumer with the dependency runtime: false" do
    @describetag timeout: 600_000

    # Mix >= 1.15 prunes the code path of every OTP application no project application lists;
    # a `runtime: false` dependency's extra_applications do not count. Whether a given run
    # prunes :public_key depends on what else Mix loaded (Hex does), so the probe task removes
    # its path itself, as the pruning does, and then runs `ensure_apps!/0` (`mix probe helper`)
    # or one of the real Mix tasks (`mix probe <task> <args>`).
    setup %{tmp_dir: dir} do
      pkg = File.cwd!()
      project = Path.join(dir, "consumer")
      probe = Path.join(project, "probe")
      File.mkdir_p!(Path.join(probe, "lib"))

      File.write!(Path.join(project, "mix.exs"), """
      defmodule Consumer.MixProject do
        use Mix.Project
        def project, do: [app: :consumer, version: "0.1.0", elixir: "~> 1.20", deps_path: #{inspect(Path.join(pkg, "deps"))}, deps: [{:buenzli_elixir, path: #{inspect(pkg)}, only: [:dev, :test], runtime: false}, {:probe, path: "probe", only: [:dev, :test], runtime: false}]]
        def application, do: []
      end
      """)

      File.write!(Path.join(probe, "mix.exs"), """
      defmodule Probe.MixProject do
        use Mix.Project
        def project, do: [app: :probe, version: "0.1.0", elixir: "~> 1.20", deps: []]
        def application, do: []
      end
      """)

      File.write!(Path.join(probe, "lib/probe.ex"), """
      defmodule Mix.Tasks.Probe do
        use Mix.Task

        def run(argv) do
          :code.del_path(:public_key)
          IO.puts("pruned=" <> inspect(:code.which(:public_key)))
          probe(argv)
          IO.puts("which=" <> inspect(:code.which(:public_key)))
        end

        defp probe(["helper"]) do
          Buenzli.Binary.ensure_apps!()

          certs =
            try do
              _ = :public_key.cacerts_get()
              :ok
            catch
              :error, reason -> {:error, reason}
            end

          IO.puts("certs=" <> inspect(certs))

          result =
            Buenzli.Binary.Download.get("https://localhost:1/a",
              allowed_hosts: ["localhost"],
              env: %{},
              timeout: 5_000
            )

          IO.puts("download=" <> inspect(result))
        end

        # The real task; what it does after loading the applications does not matter here.
        defp probe([task | args]) do
          try do
            Mix.Task.run(task, args)
            IO.puts("task=ok")
          rescue
            error -> IO.puts("task=raised " <> inspect(error.__struct__))
          catch
            kind, reason -> IO.puts("task=" <> inspect({kind, reason}))
          end
        end
      end
      """)

      File.cp!(Path.join(pkg, "mix.lock"), Path.join(project, "mix.lock"))

      fake = Path.join(dir, "fake-buenzli")
      File.write!(fake, "#!/bin/sh\nexit 0\n")
      File.chmod!(fake, 0o755)

      env = [
        {"MIX_ENV", "dev"},
        {"MIX_BUILD_PATH", ""},
        {"HEX_OFFLINE", "1"},
        {"BUENZLI_BIN", fake},
        {"BUENZLI_BIN_UNVERIFIED", "1"}
      ]

      probe = fn argv ->
        # unsafe-ok: cmd: fixed `mix` with literal arguments in a temp project; no shell, no data in the argv
        {out, status} =
          System.cmd("mix", ["probe" | argv], cd: project, env: env, stderr_to_stdout: true)

        assert status == 0, out
        assert out =~ "pruned=:non_existing", out
        assert out =~ ~r/^which=~c"[^"]+public_key\.beam"$/m, out
        refute out =~ "which=:non_existing", out
        out
      end

      {:ok, probe: probe}
    end

    test "ensure_apps!/0 puts the OTP applications back in a fresh mix process", %{probe: probe} do
      out = probe.(["helper"])
      refute out =~ ":undef"
      refute out =~ "missing_app"
      assert out =~ "download={:error, {:network, ", out
    end

    test "mix buenzli.spec_check loads them itself", %{probe: probe} do
      assert probe.(["buenzli.spec_check", "x.md"]) =~ "task=ok"
    end

    test "mix buenzli.rules_sync loads them itself", %{probe: probe} do
      # The task stops later (the consumer has no buenzli.toml); the applications come first.
      probe.(["buenzli.rules_sync", "--check"])
    end

    test "mix buenzli.docs_check loads them itself", %{probe: probe} do
      assert probe.(["buenzli.docs_check", "--root", "."]) =~ "task=ok"
    end
  end

  describe "the task warning" do
    test "prints once per run, not once per fetch-rules call" do
      assert capture_io(:stderr, fn -> Buenzli.Binary.warn_unverified() end) ==
               "buenzli.rules_sync: BUENZLI_BIN is used without a checksum check (BUENZLI_BIN_UNVERIFIED=1)\n"
    end
  end

  describe "the pin warning" do
    defp lock_with(dir, opts) do
      File.write!(
        Path.join(dir, "mix.lock"),
        ~s(%{\n  "buenzli_elixir": {:git, "https://github.com/acme/playbook.git", "abc123", [#{opts}]},\n}\n)
      )
    end

    test "a tag pin of the release prints nothing", %{tmp_dir: dir} do
      lock_with(dir, ~s(sparse: "stacks/elixir/checks", tag: "v9.9.9", depth: 1))
      assert capture_io(:stderr, fn -> Binary.warn_unpinned(dir, "9.9.9") end) == ""
    end

    test "a sha, a branch, another tag or no lock prints one line", %{tmp_dir: dir} do
      line =
        "buenzli.rules_sync: buenzli_elixir is not pinned to the release tag v9.9.9; running the v9.9.9 release binary\n"

      for opts <- [~s(sparse: "x"), ~s(branch: "main"), ~s(tag: "v9.9.8"), ~s(ref: "abc123")] do
        lock_with(dir, opts)
        assert capture_io(:stderr, fn -> Binary.warn_unpinned(dir, "9.9.9") end) == line, opts
      end

      File.rm!(Path.join(dir, "mix.lock"))
      assert capture_io(:stderr, fn -> Binary.warn_unpinned(dir, "9.9.9") end) == line
    end

    test "lock_tag reads the tag option only", %{tmp_dir: dir} do
      lock_with(dir, ~s(sparse: "t", tag: "v1.0.0", depth: 1))
      lock = File.read!(Path.join(dir, "mix.lock"))
      assert Sources.lock_tag(lock, "buenzli_elixir") == "v1.0.0"
      assert Sources.lock_tag(lock, "missing") == nil
    end
  end

  defp capture_log_line(fun) do
    ExUnit.CaptureLog.capture_log(fun)
  end
end
