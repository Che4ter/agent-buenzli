defmodule Buenzli.Credo.ForbiddenCallTest do
  # Sets BUENZLI_BASELINE_FILE (a VM-wide env var read by Baseline.path/0) in one test, so
  # no other test module may run at the same time.
  use Credo.Test.Case, async: false

  alias Buenzli.Credo.Baseline
  alias Buenzli.Credo.ForbiddenCall

  @legacy %{
    id: "R-1",
    calls: ["MyApp.Legacy.open"],
    paths: ["lib/"],
    marker: "legacy-ok"
  }
  @bang %{id: "R-2", calls: ["Client.*!"], paths: ["lib/"], except: ["lib/cli/"]}
  @dict %{
    id: "R-3",
    calls: ["Cache.put", "Cache.get"],
    paths: ["lib/"],
    except: ["lib/boot.ex"],
    skip_key_prefix: "$"
  }
  @pair %{id: "R-4", pairs: [mode: :unsafe], calls: [], paths: ["lib/"]}
  @field %{id: "R-5", fields: [:kind], paths: ["lib/"]}
  @first_var %{id: "R-6", calls: ["Map.put", "Map.merge"], first_arg_var: :state, paths: ["lib/"]}
  @imported %{id: "R-7", calls: [], locals: [:ship], paths: ["lib/"]}
  @piped Map.put(@legacy, :skip_pipe_from, ["MyApp.Batch"])
  @spawn %{
    id: "R-8",
    calls: ["Job.run", "Job.run_link"],
    paths: ["lib/"],
    marker: "job-ok",
    skip_in: [{"Job.run_link", "start_link/1"}]
  }
  @table %{
    id: "R-9",
    calls: [":store.new"],
    only_with_option: :public,
    paths: ["lib/"],
    marker: "store-ok"
  }

  defp run(source, filename, rules) do
    source
    |> to_source_file(filename)
    |> run_check(ForbiddenCall, rules: rules, placeholders: :allow)
  end

  defp lib(source, rules \\ [@legacy]), do: run(source, "lib/x.ex", rules)

  defp one_call(call), do: "defmodule A do\n  def f(x), do: #{call}\nend\n"

  test "without a rule table nothing is reported" do
    one_call("MyApp.Legacy.open(x)")
    |> to_source_file("lib/x.ex")
    |> run_check(ForbiddenCall)
    |> refute_issues()
  end

  test "a call through an alias is reported with the rule id in the message" do
    [issue] =
      lib("""
      defmodule A do
        alias MyApp.Legacy
        def f(x), do: Legacy.open(x)
      end
      """)

    assert issue.message =~ "R-1"
    assert issue.line_no == 3 and issue.trigger == "MyApp.Legacy.open"
  end

  test "path scope: outside paths and inside except paths nothing is reported" do
    assert [] == run(one_call("MyApp.Legacy.open(x)"), "test/x_test.exs", [@legacy])
    assert [] == run(one_call("Client.get!(x)"), "lib/cli/task.ex", [@bang])
    assert [_] = run(one_call("Client.get!(x)"), "lib/web.ex", [@bang])
  end

  test "a row without paths applies to every file, one without id still reports" do
    row = %{calls: ["MyApp.Legacy.open"]}

    assert [%{message: message}] = run(one_call("MyApp.Legacy.open(x)"), "anywhere/x.ex", [row])
    assert message =~ "MyApp.Legacy.open"
  end

  test "the rule's own message replaces the default text" do
    rule = Map.put(@legacy, :message, "R-1: open through the new entry point")

    assert [%{message: "R-1: open through the new entry point"}] =
             lib(one_call("MyApp.Legacy.open(x)"), [rule])
  end

  test "a marker with a reason exempts, a marker without one does not" do
    assert [] ==
             lib("""
             defmodule A do
               def f(x) do
                 # legacy-ok: called from the old importer
                 MyApp.Legacy.open(x)
               end
             end
             """)

    assert [_] =
             lib("""
             defmodule A do
               def f(x) do
                 # legacy-ok:
                 MyApp.Legacy.open(x)
               end
             end
             """)
  end

  test "another marker kind, or a marker separated by a blank line, does not exempt" do
    assert [_] =
             lib("""
             defmodule A do
               def f(x) do
                 # other-ok: unrelated
                 MyApp.Legacy.open(x)
               end
             end
             """)

    assert [_] =
             lib("""
             defmodule A do
               def f(x) do
                 # legacy-ok: detached

                 MyApp.Legacy.open(x)
               end
             end
             """)
  end

  test "the first argument of a pipeline step is what is piped in" do
    found = fn code, rule ->
      "defmodule S do\n  def run(state, other), do: #{code}\nend\n"
      |> to_source_file("lib/s.ex")
      |> run_check(ForbiddenCall, rules: [rule], placeholders: :allow)
      |> length()
    end

    assert found.("state |> Map.put(:a, 1)", @first_var) == 1
    assert found.("state |> Map.put(:a, 1) |> Map.put(:b, 2)", @first_var) == 1
    assert found.("other |> Map.put(:state, state)", @first_var) == 0
    assert found.("other |> Map.merge(state)", @first_var) == 0
    assert found.(~s["$key" |> Cache.get()], @dict) == 0
    assert found.(~s["key" |> Cache.get()], @dict) == 1
    assert found.(~s[other |> Cache.put("$key")], @dict) == 1
  end

  describe "a row with `baseline: false`" do
    @owner %{
      id: "R-10",
      calls: ["Http.*"],
      paths: ["lib/"],
      except: ["lib/outbound.ex", "lib/outbound/"],
      baseline: false
    }

    test "is reported in a file whose other hits are baselined, and only it" do
      source =
        "defmodule A do\n  def f(x), do: MyApp.Legacy.open(x)\n  def g(x), do: Http.get(x)\nend\n"

      with_baseline(%{"ForbiddenCall" => %{"lib/x.ex" => 1}}, fn ->
        assert [issue] = lib(source, [@legacy, @owner])
        assert issue.message =~ "R-10"
        assert issue.line_no == 3
      end)
    end

    test "is reported when it takes the place of a removed baselined hit" do
      with_baseline(%{"ForbiddenCall" => %{"lib/x.ex" => 1}}, fn ->
        issues = one_call("Http.get(x)") |> lib([@legacy, @owner]) |> assert_issues()
        assert Enum.any?(issues, &(&1.message =~ "R-10"))
      end)
    end

    test "stays out of the counts `mix buenzli.credo_baseline` writes" do
      {issues, recorded} =
        Baseline.recording(fn ->
          lib(one_call("{Http.get(x), MyApp.Legacy.open(x)}"), [@legacy, @owner])
        end)

      assert length(issues) == 2
      assert [%{message: message}] = recorded
      assert message =~ "R-1:"
    end

    test "is silent in the owner's file and folder, and takes a marker when the row has one" do
      for file <- ["lib/outbound.ex", "lib/outbound/retry.ex"],
          do: one_call("Http.get(x)") |> run(file, [@owner]) |> refute_issues()

      "defmodule A do\n  # http-ok: the health probe has its own limits\n  def f(x), do: Http.get(x)\nend\n"
      |> lib([Map.put(@owner, :marker, "http-ok")])
      |> refute_issues()
    end

    test "with a value that is no boolean the table is reported, not ignored" do
      issues =
        one_call("Http.get(x)") |> lib([%{@owner | baseline: "false"}]) |> assert_issues()

      assert Enum.any?(
               issues,
               &(&1.message =~ ~s|:baseline must be true or false (rule "R-10": "false")|)
             )
    end
  end

  defp with_baseline(counts, run) do
    dir = Path.join(System.tmp_dir!(), "fc_owner_#{System.unique_integer([:positive])}")
    File.mkdir_p!(dir)
    path = Path.join(dir, "baseline.exs")
    File.write!(path, inspect(counts))
    System.put_env("BUENZLI_BASELINE_FILE", path)

    try do
      run.()
    after
      System.delete_env("BUENZLI_BASELINE_FILE")
      File.rm_rf!(dir)
    end
  end

  test "hits are counted against the per-file baseline" do
    dir = System.tmp_dir!() |> Path.join("fc_base_#{System.unique_integer([:positive])}")
    File.mkdir_p!(dir)
    path = Path.join(dir, "baseline.exs")
    File.write!(path, ~s|%{"ForbiddenCall" => %{"lib/x.ex" => 3}}|)
    System.put_env("BUENZLI_BASELINE_FILE", path)

    try do
      assert [issue] = lib(one_call("MyApp.Legacy.open(x)"))
      assert issue.message =~ "baseline"
    after
      System.delete_env("BUENZLI_BASELINE_FILE")
      File.rm_rf!(dir)
    end
  end

  test "a key starting with the skipped prefix is exempt, other keys are not" do
    assert [] == lib(one_call(~s|Cache.put(:"$ctx", x)|), [@dict])
    assert [] == lib(one_call(~s|Cache.get("$ctx")|), [@dict])
    assert [_] = lib(one_call("Cache.put(:plain, x)"), [@dict])
  end

  test "an except file is skipped for that rule" do
    assert [] == run(one_call("Cache.get(:plain)"), "lib/boot.ex", [@dict])
  end

  test "a glob call pattern matches the bang name only" do
    assert [_] = lib(one_call(~s|Client.fetch!(x)|), [@bang])
    assert [] == lib(one_call(~s|Client.fetch(x)|), [@bang])
  end

  test "a keyword pair is reported once on its call; another value is not" do
    assert [_] = lib(one_call("Store.write(x, mode: :unsafe)"), [@pair])
    assert [] == lib(one_call("Store.write(x, mode: :safe)"), [@pair])
  end

  describe "field reads" do
    test "a bare field read is reported with its name as the trigger" do
      assert [issue] = lib(one_call("x.kind"), [@field])
      assert issue.trigger == ".kind"
      assert [] == lib(one_call("x.size"), [@field])
    end

    test "a zero-arity call with parentheses is not a field read" do
      assert [] == lib(one_call("Entry.kind()"), [@field])
      assert [] == lib(one_call("x.kind()"), [@field])
    end
  end

  test "first_arg_var limits the rule to calls whose first argument is that variable" do
    assert [_] =
             lib("defmodule A do\n  def f(state), do: Map.put(state, :k, 1)\nend\n", [@first_var])

    assert [] ==
             lib("defmodule A do\n  def f(other), do: Map.put(other, :k, 1)\nend\n", [@first_var])
  end

  test "first_arg_var passes the key __changed__, which only a map function can set" do
    for call <- [
          "Map.put(state, :__changed__, nil)",
          "state |> Map.put(:__changed__, nil) |> render()",
          "Map.merge(state, %{__changed__: nil})"
        ] do
      assert [] == lib("defmodule A do\n  def f(state), do: #{call}\nend\n", [@first_var])
    end

    for call <- [
          "Map.put(state, key, nil)",
          "state |> Map.put(:k, 1) |> render()",
          "Map.merge(state, %{__changed__: nil, k: 1})",
          "Map.merge(state, %{})"
        ] do
      assert [_] = lib("defmodule A do\n  def f(state), do: #{call}\nend\n", [@first_var])
    end
  end

  test "an imported call is reported through locals" do
    assert [_] = lib(one_call("ship(x, 200)"), [@imported])
  end

  describe "skip_pipe_from" do
    test "a pipe from the named module is exempt, aliased or written out" do
      written = """
      defmodule A do
        alias MyApp.Legacy

        def f do
          MyApp.Batch.new()
          |> MyApp.Batch.add(:a)
          |> Legacy.open()
        end
      end
      """

      aliased = """
      defmodule A do
        alias MyApp.{Batch, Legacy}

        def f, do: Batch.new() |> Batch.add(:a) |> Legacy.open()
      end
      """

      assert [_] = lib(written)
      assert [_] = lib(aliased)
      assert [] == lib(written, [@piped])
      assert [] == lib(aliased, [@piped])
    end

    test "a pipe from another source and a plain call are reported" do
      from_other = """
      defmodule A do
        alias MyApp.Legacy
        def f(x), do: x |> Legacy.open()
      end
      """

      plain = """
      defmodule A do
        alias MyApp.Legacy
        def f(batch), do: Legacy.open(batch)
      end
      """

      assert [_] = lib(from_other, [@piped])
      assert [_] = lib(plain, [@piped])
    end

    test "only the pipe's own step is exempt" do
      source = """
      defmodule A do
        alias MyApp.Legacy

        def f do
          MyApp.Batch.new() |> Legacy.open()
          Legacy.open(1)
        end
      end
      """

      assert [%{line_no: 6}] = lib(source, [@piped])
    end
  end

  describe "skip_in" do
    test "the call inside its start function is exempt" do
      source = """
      defmodule MyApp.Child do
        def start_link(arg) do
          Job.run_link(fn -> arg end)
        end
      end
      """

      assert [] == lib(source, [@spawn])
      assert [_] = lib(source, [Map.delete(@spawn, :skip_in)])
    end

    test "other functions, other arities and other calls are still reported" do
      elsewhere = one_call("Job.run_link(x)")

      arity =
        "defmodule A do\n  def start_link(a, b), do: Job.run_link(fn -> {a, b} end)\nend\n"

      other = "defmodule A do\n  def start_link(a), do: Job.run(fn -> a end)\nend\n"

      assert [_] = lib(elsewhere, [@spawn])
      assert [_] = lib(arity, [@spawn])
      assert [_] = lib(other, [@spawn])
    end

    test "a later sibling is not covered; a marker still exempts it" do
      source = """
      defmodule A do
        def start_link(a), do: Job.run_link(fn -> a end)
        def other(f), do: Job.run_link(f)
      end
      """

      assert [%{line_no: 3}] = lib(source, [@spawn])

      marked = """
      defmodule A do
        def other(f) do
          # job-ok: losing it on restart is fine
          Job.run_link(f)
        end
      end
      """

      assert [] == lib(marked, [@spawn])
    end
  end

  describe "only_with_option" do
    test "a literal options list without the atom is not reported" do
      assert [] == lib(one_call(":store.new(:t, [:set, :protected])"), [@table])
      assert [] == lib(one_call(":store.new(:t, [:set])"), [@table])
    end

    test "a literal options list with the atom, or the atom as a pair, is reported" do
      assert [_] = lib(one_call(":store.new(:t, [:set, :public])"), [@table])
      assert [_] = lib(one_call(":store.new(:t, [:set, {:public, true}])"), [@table])
    end

    test "an options argument that is not a literal list is reported" do
      assert [_] = lib(one_call(":store.new(:t, opts)"), [@table])
      assert [_] = lib(one_call(":store.new(:t, @opts)"), [@table])
      assert [_] = lib(one_call(":store.new(:t, opts())"), [@table])
    end

    test "the piped form reads the same last argument" do
      assert [] == lib(one_call(":t |> :store.new([:set])"), [@table])
      assert [_] = lib(one_call(":t |> :store.new([:public])"), [@table])
    end

    test "the marker still exempts a public table" do
      source = """
      defmodule A do
        def f do
          # store-ok: the writers are the pool workers
          :store.new(:t, [:public])
        end
      end
      """

      assert [] == lib(source, [@table])
    end
  end

  test "alias __MODULE__.X and __MODULE__.{A, B} do not crash and resolve to the module" do
    rules = [%{id: "R-1", calls: ["Outer.State.new", "Outer.Opts.get"], paths: ["lib/"]}]

    assert [%{message: m1}, %{message: m2}, %{message: m3}] =
             lib(
               """
               defmodule Outer do
                 alias __MODULE__.State
                 alias __MODULE__.{Opts, Other}

                 def f(o), do: State.new(o)
                 def g(o), do: Opts.get(o)
                 def h(o), do: __MODULE__.State.new(o)
                 def i(o), do: Other.get(o)
               end
               """,
               rules
             )

    assert Enum.all?([m1, m2, m3], &(&1 =~ "R-1"))
  end

  describe "placeholder contract" do
    test "a rule table still at the MyApp placeholder reports one issue on line 1" do
      assert [%{line_no: 1, message: message}] =
               one_call("MyApp.Legacy.open(x)")
               |> to_source_file("lib/x.ex")
               |> run_check(ForbiddenCall, rules: [@legacy])

      assert message =~ "ForbiddenCall" and message =~ ":rules"
    end

    test "a configured table is read" do
      assert [_] =
               one_call("Acme.Legacy.open(x)")
               |> to_source_file("lib/x.ex")
               |> run_check(ForbiddenCall,
                 rules: [%{id: "R-1", calls: ["Acme.Legacy.open"], paths: ["lib/"]}]
               )
    end
  end

  describe "rule keys" do
    test "calls defaults to []: a locals-only rule works without it" do
      assert [_] =
               lib("defmodule A do\n  def f, do: ship(1)\nend\n", [%{id: "R-7", locals: [:ship]}])
    end

    test "an unknown key is reported once, on line 1, naming the rule and the key" do
      rules = [
        %{id: "R-1", calls: ["Acme.Legacy.open"], path: ["lib/"], markr: "x-ok"},
        %{id: "R-2", calls: ["Acme.Other.run"], pth: ["lib/"]}
      ]

      assert [%{message: message}] =
               one_call("Acme.Legacy.open(x)")
               |> lib(rules)
               |> Enum.filter(&(&1.line_no == 1))

      assert message =~ "R-1" and message =~ ":path" and message =~ ":markr"
      assert message =~ "R-2" and message =~ ":pth"
    end
  end

  describe "arity" do
    @perform %{
      id: "R-10",
      calls: ["Acme.*.perform"],
      arity: 1,
      paths: ["test/"],
      marker: "perform-ok"
    }

    defp perform_test(body),
      do:
        run(
          "defmodule A.WorkerTest do\n  test \"t\", %{job: job} do\n#{body}\n  end\nend\n",
          "test/a/worker_test.exs",
          [@perform]
        )

    test "a call with that many arguments is reported" do
      assert [%{trigger: "Acme.Mail.Worker.perform", line_no: 3}] =
               perform_test("    Acme.Mail.Worker.perform(job)")
    end

    test "a call with another number of arguments is not" do
      assert [] == perform_test("    Acme.Mail.Worker.perform(job, fn _ -> :ok end)")
      assert [] == perform_test("    Acme.Mail.Worker.perform()")
    end

    test "a pipe counts the piped argument" do
      assert [%{line_no: 3}] = perform_test("    job |> Acme.Mail.Worker.perform()")
      assert [] == perform_test("    job |> Acme.Mail.Worker.perform(fn _ -> :ok end)")

      assert [%{line_no: 3}] =
               perform_test("    job |> Map.put(:x, 1) |> Acme.Mail.Worker.perform()")
    end

    test "a capture counts its written arity" do
      assert [_] = perform_test("    Enum.map([job], &Acme.Mail.Worker.perform/1)")
      assert [] == perform_test("    Enum.map([job], &Acme.Mail.Worker.perform/2)")
    end

    test "a row without arity matches every arity" do
      row = Map.delete(@perform, :arity)

      assert [_] =
               run(
                 "defmodule A.WorkerTest do\n  test \"t\", do: Acme.W.perform(1, 2)\nend\n",
                 "test/a/worker_test.exs",
                 [row]
               )
    end

    test "arity applies to locals too" do
      row = %{id: "R-7", locals: [:ship], arity: 2}
      assert [_] = lib("defmodule A do\n  def f, do: ship(1, 2)\nend\n", [row])
      assert [] == lib("defmodule A do\n  def f, do: ship(1)\nend\n", [row])
    end

    test "the perform-ok marker exempts" do
      assert [] ==
               perform_test(
                 "    # perform-ok: perform/1 is the seam the job runner calls\n" <>
                   "    Acme.Mail.Worker.perform(job)"
               )
    end

    test "an arity that is not a non-negative integer is reported once, on line 1" do
      rules = [Map.put(@perform, :arity, "1"), %{id: "R-11", calls: ["Acme.X.run"], arity: -1}]

      assert [%{message: message}] =
               "defmodule A.WorkerTest do\n  test \"t\", do: :ok\nend\n"
               |> run("test/a/worker_test.exs", rules)
               |> Enum.filter(&(&1.line_no == 1))

      assert message =~ ":arity" and message =~ "R-10" and message =~ "R-11"
    end

    test "arity: 0 does not read the call inside a capture as arity 0" do
      row = %{id: "R-12", calls: ["Acme.W.f"], arity: 0, paths: ["lib/"]}
      assert [] == lib(one_call("Enum.map(x, &Acme.W.f/2)"), [row])
      assert [_] = lib(one_call("Enum.map(x, &Acme.W.f/0)"), [row])
      assert [_] = lib(one_call("Acme.W.f()"), [row])
    end

    test "arity is a known key" do
      assert [] ==
               perform_test("    Acme.Mail.Worker.perform(job, :runner)")
               |> Enum.filter(&(&1.line_no == 1))
    end
  end

  describe "an alias a `use` injects (bare last segment of the configured module)" do
    @repo %{
      id: "E-11",
      calls: ["Acme.Repo.transaction"],
      marker: "repo-transaction-ok",
      skip_pipe_from: ["Ecto.Multi"]
    }

    defp case_test(body, rows \\ [@repo]) do
      run(
        """
        defmodule Acme.ThingTest do
          use Acme.DataCase

          test "t" do
        #{body}
          end
        end
        """,
        "test/acme/thing_test.exs",
        rows
      )
    end

    test "`use Acme.DataCase` with no alias, then `Repo.transaction`: hit" do
      assert [issue] = case_test("    Repo.transaction(fn -> :ok end)")
      assert issue.line_no == 5 and issue.message =~ "E-11"
      assert issue.trigger == "Acme.Repo.transaction"
    end

    test "the same in `lib/` (a `use AcmeWeb, :live_view` injects aliases too): hit" do
      assert [_] =
               run(
                 "defmodule AcmeWeb.L do\n  use AcmeWeb, :live_view\n" <>
                   "  def f, do: Repo.transaction(fn -> :ok end)\nend\n",
                 "lib/acme_web/l.ex",
                 [@repo]
               )
    end

    test "a capture and a pipeline not rooted at the skipped module: hit" do
      assert [_] = case_test("    f = &Repo.transaction/1\n    f.(fn -> :ok end)")
      assert [_] = case_test("    fn -> :ok end |> Repo.transaction()")
      assert [] = case_test("    Ecto.Multi.new() |> Repo.transaction()")
    end

    test "a pipeline rooted at an injected `Multi` (the `use` aliases `Ecto.Multi`): no hit" do
      assert [] =
               case_test(
                 "    Multi.new() |> Multi.run(:a, fn _, _ -> {:ok, 1} end) |> Repo.transaction()"
               )
    end

    test "a pipeline rooted at a `Multi` the file aliases to another module: hit" do
      assert [_] =
               run(
                 """
                 defmodule Acme.ThingTest do
                   use Acme.DataCase
                   alias Other.Multi

                   test "t", do: Multi.new() |> Repo.transaction()
                 end
                 """,
                 "test/acme/thing_test.exs",
                 [@repo]
               )
    end

    test "`alias Other.Repo`, then `Repo.transaction`: no hit" do
      assert [] =
               run(
                 """
                 defmodule Acme.ThingTest do
                   use Acme.DataCase
                   alias Other.Repo

                   test "t", do: Repo.transaction(fn -> :ok end)
                 end
                 """,
                 "test/acme/thing_test.exs",
                 [@repo]
               )
    end

    test "an alias of `Repo` in a sibling module of the file: no hit" do
      assert [] =
               run(
                 """
                 defmodule Acme.Helper do
                   alias Other.Repo
                   def g, do: Repo.all(:x)
                 end

                 defmodule Acme.ThingTest do
                   use Acme.DataCase
                   test "t", do: Repo.transaction(fn -> :ok end)
                 end
                 """,
                 "test/acme/thing_test.exs",
                 [@repo]
               )
    end

    test "`defmodule Repo` in the file: no hit" do
      for name <- ["Repo", "Fake.Repo"] do
        assert [] =
                 run(
                   """
                   defmodule #{name} do
                     def transaction(fun), do: fun.()
                   end

                   defmodule Acme.ThingTest do
                     use Acme.DataCase
                     test "t", do: Repo.transaction(fn -> :ok end)
                   end
                   """,
                   "test/acme/thing_test.exs",
                   [@repo]
                 )
      end
    end

    test "a glob row with a bare alias: no change" do
      # the module part `Acme.*.Worker` ends in the written segment, so only the `*` exclusion
      # keeps the fallback off
      glob = %{id: "R-10", calls: ["Acme.*.Worker.execute"]}
      assert [] = run(one_call("Worker.execute(x)"), "test/x_test.exs", [glob])
      assert [_] = run(one_call("Acme.Jobs.Worker.execute(x)"), "test/x_test.exs", [glob])
    end

    test "a bare segment that names a loaded top-level module is not read as configured" do
      task = %{id: "R-11", calls: ["Task.Supervisor.start_child"], paths: ["lib/"]}
      assert [] = lib(one_call("Supervisor.start_child(A.Sup, x)"), [task])
      assert [_] = lib(one_call("Task.Supervisor.start_child(A.Sup, x)"), [task])

      log = %{id: "R-12", calls: ["Acme.Logger.info"]}
      assert [] = lib(one_call("Logger.info(x)"), [log])
    end

    test "a pipeline rooted at a loaded top-level module is not read as configured" do
      row = Map.put(@repo, :skip_pipe_from, ["Acme.Enum"])
      assert [_] = case_test("    [] |> Enum.map(& &1) |> Repo.transaction()", [row])

      assert [_] =
               run(one_call("Enum.map([], & &1) |> Acme.Repo.transaction()"), "lib/x.ex", [row])
    end

    test "a two-segment call or another last segment: no hit" do
      assert [] = case_test("    Other.Repo.transaction(fn -> :ok end)")
      assert [] = case_test("    Store.transaction(fn -> :ok end)")
      assert [] = case_test("    Repo.insert(fn -> :ok end)")
    end

    test "`alias Acme.Repo, as: R`, then `R.transaction`: hit, as before" do
      assert [issue] =
               run(
                 """
                 defmodule Acme.ThingTest do
                   alias Acme.Repo, as: R
                   test "t", do: R.transaction(fn -> :ok end)
                 end
                 """,
                 "test/acme/thing_test.exs",
                 [@repo]
               )

      assert issue.trigger == "Acme.Repo.transaction"
    end

    test "a marker: no hit" do
      assert [] =
               case_test(
                 "    # repo-transaction-ok: the test drives a rollback\n" <>
                   "    Repo.transaction(fn -> :ok end)"
               )
    end
  end

  describe "priv/repo with the example config" do
    @describetag :tmp_dir

    @seed """
    alias Shop.Repo
    Repo.transaction(fn -> :ok end)
    name = System.get_env("NAME")
    Repo.query!("select * from users where name = '\#{name}'")
    """

    setup %{tmp_dir: dir} do
      {:ok, _apps} = Application.ensure_all_started(:credo)
      shell = Process.whereis(Credo.CLI.Output.Shell)
      {:group_leader, leader} = Process.info(shell, :group_leader)
      {:ok, output} = StringIO.open("")
      Process.group_leader(shell, output)
      on_exit(fn -> Process.group_leader(shell, leader) end)

      example =
        "config.credo.exs.example"
        |> File.read!()
        |> String.replace("MyApp", "Shop")
        |> String.replace("my_app", "shop")

      File.mkdir_p!(Path.join(dir, "config"))
      File.mkdir_p!(Path.join(dir, "priv/repo"))
      File.write!(Path.join(dir, "config/.credo.exs"), example)
      File.write!(Path.join(dir, "priv/repo/seeds.exs"), @seed)
    end

    # The ids reported for the seed by the two checks, in a run over `args`.
    defp reported(dir, included, args \\ []) do
      project = %{configs: [%{name: "default", files: %{included: included, excluded: []}}]}
      File.write!(Path.join(dir, ".credo.exs"), inspect(project))

      File.cd!(dir, fn ->
        exec = Credo.run(["--strict", "--mute-exit-status"] ++ args)

        for issue <- Credo.Execution.get_issues(exec),
            issue.check in [ForbiddenCall, Buenzli.Credo.UnsafeApi],
            issue.filename == "priv/repo/seeds.exs",
            do: hd(Regex.run(~r/[A-Z]+-\d+/, issue.message))
      end)
      |> Enum.sort()
    end

    test "a run reads the seed only when the project's files include priv/repo/", %{tmp_dir: dir} do
      assert reported(dir, ["lib/"]) == []
      assert reported(dir, ["lib/", "priv/repo/"]) == ["ECTO-11", "UNSAFE-03"]
    end

    # The plugin's Credo hook names the edited file, which overrides the project's list.
    test "a run on the named file reads it without that entry", %{tmp_dir: dir} do
      assert reported(dir, ["lib/"], ["priv/repo/seeds.exs"]) == ["ECTO-11", "UNSAFE-03"]
    end
  end
end
