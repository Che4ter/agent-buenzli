defmodule PhoenixGuardrails.Credo.ForbiddenCallTest do
  # Sets GUARDRAILS_BASELINE_FILE (a VM-wide env var read by Baseline.path/0) in one test, so
  # no other test module may run at the same time.
  use Credo.Test.Case, async: false

  alias PhoenixGuardrails.Credo.ForbiddenCall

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

  test "hits are counted against the per-file baseline" do
    dir = System.tmp_dir!() |> Path.join("fc_base_#{System.unique_integer([:positive])}")
    File.mkdir_p!(dir)
    path = Path.join(dir, "baseline.exs")
    File.write!(path, ~s|%{"ForbiddenCall" => %{"lib/x.ex" => 3}}|)
    System.put_env("GUARDRAILS_BASELINE_FILE", path)

    try do
      assert [issue] = lib(one_call("MyApp.Legacy.open(x)"))
      assert issue.message =~ "baseline"
    after
      System.delete_env("GUARDRAILS_BASELINE_FILE")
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
end
