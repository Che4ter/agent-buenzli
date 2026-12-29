defmodule Buenzli.Credo.CommonReadsTest do
  use Credo.Test.Case, async: true

  alias Buenzli.Credo.Common.ProjectIndex
  alias Buenzli.Credo.Common.Reads

  @repo "defmodule MyApp.Repo do\n  use Ecto.Repo, otp_app: :my_app\nend"

  defp index(sources) do
    sources
    |> Enum.with_index(fn code, n -> to_source_file(code, "lib/file_#{n}.ex") end)
    |> ProjectIndex.build()
  end

  # The effect of `MyApp.Notes.run/1`, whose body is `body`; `extra` is more code of the module,
  # `others` more files of the run.
  defp effect_of(body, extra \\ "", others \\ []) do
    notes = """
    defmodule MyApp.Notes do
      #{extra}
      def run(x) do
        #{body}
      end
    end
    """

    [notes, @repo | others] |> index() |> Reads.effect("MyApp.Notes", :run, 1)
  end

  describe "effect/4 is :reads" do
    for {what, body} <- [
          {"a repo function `use Ecto.Repo` brings in", "MyApp.Repo.get(Note, x)"},
          {"a query", "Ecto.Query.where(x, id: 1)"},
          {"a call to a process", "GenServer.call(x, :state)"},
          {"a message to a process", "send(x, :ping)"},
          {"a receive", "receive do\n m -> {x, m}\n end"},
          {"a clock", "DateTime.diff(DateTime.utc_now(), x)"},
          {"a file", "File.read!(x)"},
          {"the working directory", "Path.expand(x)"},
          {"an ETS table", ":ets.lookup(:notes, x)"},
          {"the network", ":gen_tcp.connect(x, 80, [])"},
          {"the application environment", "Application.get_env(:my_app, x)"},
          {"a capture of a read", "Enum.map(x, &File.read!/1)"},
          {"a read in a pipe", "x |> String.trim() |> File.read!()"},
          {"a read in a branch", "if x, do: File.cwd!(), else: nil"},
          {"a read beside an unknown call", "{x.mod.run(x), File.cwd!()}"}
        ] do
      test what do
        assert effect_of(unquote(body)) == :reads
      end
    end
  end

  test "every standard library call that leaves its arguments is :reads" do
    calls =
      ~w(Agent.get Application.fetch_env! Code.ensure_loaded? Config.config_env
         DynamicSupervisor.which_children File.Stream.read GenEvent.call GenServer.cast IO.puts
         Kernel.CLI.main Kernel.ParallelCompiler.compile Node.list PartitionSupervisor.partitions
         Port.info Process.get Registry.lookup StringIO.contents Supervisor.which_children
         System.version Task.await Calendar.get_time_zone_database Calendar.put_time_zone_database
         Date.utc_today DateTime.now DateTime.now! DateTime.utc_now NaiveDateTime.local_now
         NaiveDateTime.utc_now Time.utc_now Path.absname Path.expand Path.relative_to_cwd
         Path.safe_relative Path.safe_relative_to Path.wildcard Record.extract Record.extract_all
         Enum.random Enum.shuffle Enum.take_random Exception.format_stacktrace
         Inspect.Opts.default_inspect_fun Stream.interval Stream.timer URI.default_port Kernel.dbg
         Kernel.make_ref Kernel.node Kernel.self Kernel.send Kernel.spawn
         Kernel.spawn_link Kernel.spawn_monitor :dets.lookup :ets.lookup :file.read_file
         :gen_server.call :gen_tcp.recv :gen_udp.recv :httpc.request :mnesia.read :os.getenv
         :persistent_term.get :ssl.recv :erlang.monotonic_time :erlang.system_time
         Ecto.Query.from Ecto.Repo.all_running Ecto.Adapters.SQL.query!)

    assert for(call <- calls, effect_of("#{call}(x)") != :reads, do: call) == []
  end

  test "the calls beside them are :pure" do
    calls =
      ~w(IO.chardata_to_string IO.iodata_empty? IO.iodata_length IO.iodata_to_binary Path.join
         Date.compare DateTime.to_date Stream.map :crypto.hash :erlang.md5 :erlang.phash2
         :erlang.term_to_binary :array.new :base64.encode :binary.split :gb_sets.new :gb_trees.empty
         :lists.sort :maps.get :math.log :orddict.new :ordsets.new :proplists.get_value :queue.new
         :sets.new :string.trim :unicode.characters_to_binary :uri_string.parse)

    assert for(call <- calls, effect_of("#{call}(x)") != :pure, do: call) == []
  end

  describe "effect/4 is :pure" do
    for {what, body} <- [
          {"a constant", "\"x\""},
          {"a field read", "x.name"},
          {"a predicate", "is_nil(x.closed_at) and x.size > 0"},
          {"a formatter", "x |> to_string() |> String.capitalize()"},
          {"a fold with a literal function", "Enum.sum_by(x, fn row -> row.size end)"},
          {"a capture of a pure function", "Enum.map(x, &String.trim/1)"},
          {"an Erlang function of the list", ":lists.reverse(x)"},
          {"iodata", "IO.iodata_to_binary([x])"},
          {"a size in a bitstring", "<<n::binary-size(3), _::binary>> = x\n n"}
        ] do
      test what do
        assert effect_of(unquote(body)) == :pure
      end
    end
  end

  describe "effect/4 is :unknown" do
    for {what, body} <- [
          {"a dynamic receiver", "x.mod.run(x)"},
          {"a captured dynamic receiver", "Enum.map(x.rows, &x.mod.run/1)"},
          {"an anonymous call", "x.()"},
          {"apply/3", "apply(MyApp.Notes, :other, [x])"},
          {"Kernel.apply/3", "Kernel.apply(MyApp.Notes, :other, [x])"},
          {"Function.capture/3", "Enum.map(x, Function.capture(MyApp.Notes, :other, 1))"},
          {"a function an import or a macro brings in", "injected(x)"},
          {"a module outside the run", "MyApp.Elsewhere.run(x)"},
          {"a dependency", "Money.to_string(x)"},
          {"an Erlang function off the list", ":rand.uniform(x)"},
          {"a template", "~H\"<p>{File.cwd!()}</p>\""},
          {"generated code", "unquote(x)"},
          {"a call of a generated name", "unquote(x)(1)"},
          {"spliced code", "[unquote_splicing(x)]"},
          {"a quote", "quote(do: x)"},
          {"a use", "use(MyApp.Base)"},
          {"a verified route", "~p\"/notes/\#{x}\""},
          {"super", "super(x)"}
        ] do
      test what do
        assert effect_of(unquote(body)) == :unknown
      end
    end

    test "a macro of the project" do
      status = """
      defmodule MyApp.Status do
        defmacro open, do: quote(do: MyApp.Repo.one("status"))
      end
      """

      assert effect_of("MyApp.Status.open() == x", "", [status]) == :unknown
    end

    test "a protocol function: its implementations are not followed" do
      protocol = """
      defprotocol MyApp.Store do
        def rows(store)
      end
      """

      assert effect_of("MyApp.Store.rows(x)", "", [protocol]) == :unknown
    end

    test "a function `use` injects, which only the using module's callers name" do
      page = "defmodule MyApp.Page do\n  use MyApp.Base\n  def title, do: \"t\"\nend"
      assert effect_of("MyApp.Page.rows(x)", "", [page]) == :unknown
      assert effect_of("{x, MyApp.Page.title()}", "", [page]) == :pure
    end

    test "a Kernel name where the module changes the Kernel import" do
      assert effect_of("max(x, 1)", "import Kernel, except: [max: 2]") == :unknown
      assert effect_of("max(x, 1)", "import Kernel, except: [max: 2]\n  import Enum") == :unknown
      assert effect_of("max(x, 1)", "import Enum") == :pure
      assert effect_of("max(x, 1)") == :pure
    end
  end

  describe "effect/4 knows Ecto.Changeset" do
    @imports "import Ecto.Changeset"

    test "a builder the module imports or names in full is :pure" do
      assert effect_of("x |> cast(%{}, [:a]) |> validate_required([:a])", @imports) == :pure
      assert effect_of("Ecto.Changeset.change(x, %{})") == :pure
    end

    test "the call that asks the repo is :reads" do
      assert effect_of("unsafe_validate_unique(x, :a, Repo)", @imports) == :reads
      assert effect_of("Ecto.Changeset.unsafe_validate_unique(x, :a, Repo)") == :reads
    end

    test "a repo that imports it keeps reading through a name `use Ecto.Repo` brings in" do
      repo = """
      defmodule MyApp.Other do
        use Ecto.Repo, otp_app: :my_app
        import Ecto.Changeset
        def first(x), do: one(x)
      end
      """

      assert effect_of("MyApp.Other.first(x)", "", [repo]) == :reads
    end

    test "a name the list does not hold, or a module without the import, stays :unknown" do
      assert effect_of("injected(x)", @imports) == :unknown
      assert effect_of("Ecto.Changeset.injected(x)") == :unknown
      assert effect_of("cast(x, %{}, [:a])") == :unknown
    end
  end

  describe "effect/4 follows" do
    test "a private function that reads" do
      assert effect_of("load(x)", "defp load(id), do: MyApp.Repo.get(Note, id)") == :reads
      assert effect_of("label(x)", "defp label(x), do: x.name") == :pure
    end

    test "the module's own function before Kernel's of that name" do
      assert effect_of("tap(x, 1)", "defp tap(x, _), do: File.read!(x)") == :reads

      # `use MyApp.Base` can bring in the `import Kernel, except: ...`.
      extra = "use MyApp.Base\n  defdelegate tap(x, y), to: File, as: :write"
      assert effect_of("tap(x, 1)", extra) == :reads
    end

    test "every clause" do
      extra = "defp load(nil), do: nil\n  defp load(id), do: MyApp.Repo.get(Note, id)"
      assert effect_of("load(x)", extra) == :reads
    end

    test "a chain of delegates into another module" do
      facade = """
      defmodule MyApp.Facade do
        defdelegate load(id), to: MyApp.Inner
        defdelegate label(id), to: MyApp.Inner, as: :name
      end
      """

      inner = """
      defmodule MyApp.Inner do
        defdelegate load(id), to: MyApp.Store, as: :get
        def name(id), do: to_string(id)
      end
      """

      store = "defmodule MyApp.Store do\n  def get(id), do: MyApp.Repo.get(Note, id)\nend"
      others = [facade, inner, store]

      assert effect_of("MyApp.Facade.load(x)", "", others) == :reads
      assert effect_of("MyApp.Facade.label(x)", "", others) == :pure
      assert effect_of("load(x)", "defdelegate load(id), to: MyApp.Facade", others) == :reads
    end

    test "the default of an argument the call leaves out, and only that one" do
      extra = "defp age(at, unit \\\\ :day, now \\\\ DateTime.utc_now()), do: {at, unit, now}"

      assert effect_of("age(x)", extra) == :reads
      assert effect_of("age(x, :hour)", extra) == :reads
      assert effect_of("age(x, :hour, x)", extra) == :pure

      first = "defp age(at, now \\\\ DateTime.utc_now(), unit \\\\ :day), do: {at, unit, now}"
      assert effect_of("age(x, x)", first) == :pure
      assert effect_of("age(x)", first) == :reads
    end

    test "the default a `defdelegate` fills in, and only the one the call leaves out" do
      facade = """
      defmodule MyApp.Facade do
        alias MyApp.Clock
        defdelegate age(at, now \\\\ DateTime.utc_now()), to: MyApp.Impl
        defdelegate aged(at, now \\\\ Clock.now()), to: MyApp.Impl, as: :age
        defdelegate unit(at, unit \\\\ :day), to: MyApp.Impl, as: :age
        defdelegate span(at, now \\\\ DateTime.utc_now(), unit \\\\ :day), to: MyApp.Impl
        defdelegate later(at, fun \\\\ & &1.mod.run/1), to: MyApp.Impl, as: :age
      end
      """

      impl = """
      defmodule MyApp.Impl do
        def age(at, now), do: {at, now}
        def span(at, now, unit), do: {at, now, unit}
      end
      """

      clock = "defmodule MyApp.Clock do\n  def now, do: DateTime.utc_now()\nend"
      effect = &effect_of("MyApp.Facade.#{&1}", "", [facade, impl, clock])

      assert effect.("age(x)") == :reads
      assert effect.("age(x, x)") == :pure
      assert effect.("aged(x)") == :reads
      assert effect.("aged(x, x)") == :pure
      assert effect.("unit(x)") == :pure
      assert effect.("span(x)") == :reads
      assert effect.("span(x, x)") == :pure
      assert effect.("later(x)") == :unknown

      idx = index([facade, impl, clock])
      assert Reads.effect(idx, "MyApp.Facade", :age) == :reads
      assert Reads.effect(idx, "MyApp.Facade", :unit) == :pure
    end

    test "a default declared in a head without a body" do
      extra = """
      def age(at, now \\\\ DateTime.utc_now())
      def age(nil, _now), do: nil
      def age(at, now), do: {at, now}
      """

      assert effect_of("age(x)", extra) == :reads
      assert effect_of("age(x, x)", extra) == :pure
    end

    test "mutual recursion to its end" do
      even = "defp even?(0), do: true\n  defp even?(n), do: odd?(n - 1)\n"

      assert effect_of("even?(x)", even <> "defp odd?(n), do: n != 0 and even?(n - 1)") == :pure

      assert effect_of("even?(x)", even <> "defp odd?(n), do: File.exists?(n) or even?(n)") ==
               :reads
    end

    test "calls up to the depth bound; a longer chain is :unknown" do
      chain = fn length ->
        steps = for n <- 1..length//1, do: "defp step_#{n}(x), do: step_#{n + 1}(x)"
        Enum.join(steps ++ ["defp step_#{length + 1}(x), do: x"], "\n")
      end

      assert effect_of("step_1(x)", chain.(6)) == :pure
      assert effect_of("step_1(x)", chain.(7)) == :unknown
    end
  end

  test "a read beside a chain longer than the depth bound is :reads" do
    steps = for n <- 1..9, do: "defp step_#{n}(x), do: step_#{n + 1}(x)"
    extra = Enum.join(steps ++ ["defp step_10(x), do: x"], "\n")
    assert effect_of("{File.cwd!(), step_1(x)}", extra) == :reads
  end

  test "a delegate belongs to its own module, not to another one of the file" do
    file = """
    defmodule MyApp.First do
      def name(x), do: x
    end

    defmodule MyApp.Second do
      defdelegate title(x), to: MyApp.First, as: :name
    end
    """

    assert effect_of("MyApp.Second.title(x)", "", [file]) == :pure
    assert effect_of("MyApp.First.title(x)", "", [file]) == :unknown
  end

  test "effect/3 takes the worst arity, each with its defaults left out" do
    idx =
      index([
        """
        defmodule MyApp.Notes do
          def age(at, now \\\\ DateTime.utc_now()), do: {at, now}
          def label(x), do: x
          def label(x, y), do: {x, y}
          def rows(x), do: x
          def rows(x, y), do: File.read!(x <> y)
          defdelegate title(x), to: MyApp.Notes, as: :label
        end
        """
      ])

    assert Reads.effect(idx, "MyApp.Notes", :age) == :reads
    assert Reads.effect(idx, "MyApp.Notes", :label) == :pure
    assert Reads.effect(idx, "MyApp.Notes", :rows) == :reads
    assert Reads.effect(idx, "MyApp.Notes", :title) == :pure
    assert Reads.effect(idx, "MyApp.Notes", :missing) == :unknown
    assert Reads.effect(idx, "MyApp.Elsewhere", :label) == :unknown
  end

  test "with_index/4 gives the per-file runs a handle; without files nothing is indexed" do
    exec = Credo.Execution.build()
    file = to_source_file("defmodule MyApp.Notes do\n  def label(x), do: x\nend")

    Reads.with_index(exec, [file], [allow: []], fn params ->
      assert [{:project_index, {:ets, _}}, {:allow, []}] = params
      assert Reads.effect(Reads.index(params), "MyApp.Notes", :label, 1) == :pure
    end)

    other = to_source_file("defmodule MyApp.Other do\n  def label(x), do: x\nend", "lib/other.ex")

    exec
    |> Credo.Execution.put_source_files([file, other])
    |> Reads.with_index([file], [], fn params ->
      assert Reads.effect(Reads.index(params), "MyApp.Other", :label, 1) == :pure
    end)

    assert Reads.with_index(exec, [], [allow: []], & &1) == [allow: []]
    assert Reads.index([]) == ProjectIndex.empty()
  end

  # Credo copies the params into every per-file task.
  test "with_index/4 puts a small handle into the params, to a table that ends with the call" do
    file = to_source_file("defmodule MyApp.Notes do\n  def label(x), do: x\nend")

    {:ets, table} =
      Reads.with_index(Credo.Execution.build(), [file], [], fn params ->
        handle = Reads.index(params)
        assert :erts_debug.flat_size(handle) < 10
        handle
      end)

    assert :ets.info(table) == :undefined
  end

  describe "write_effect/4" do
    # The write effect of `MyApp.Notes.run/1`, as `effect_of/3`.
    defp write_effect_of(body, extra \\ "", others \\ []) do
      notes = """
      defmodule MyApp.Notes do
        #{extra}
        def run(x) do
          #{body}
        end
      end
      """

      [notes, @repo | others] |> index() |> Reads.write_effect("MyApp.Notes", :run, 1)
    end

    test "a repo write two calls deep is :writes" do
      extra = "defp a(x), do: b(x)\n defp b(x), do: MyApp.Repo.insert(x)"
      assert write_effect_of("a(x)", extra) == :writes
    end

    for {what, body} <- [
          {"a transaction", "MyApp.Repo.transact(fn -> {:ok, x} end)"},
          {"a call to a process", "GenServer.call(x, :state)"},
          {"a message to a process", "send(x, :ping)"},
          {"a broadcast", "Phoenix.PubSub.broadcast(MyApp.PubSub, \"notes\", x)"},
          {"a local broadcast", "Phoenix.PubSub.local_broadcast(MyApp.PubSub, \"notes\", x)"},
          {"an ETS write", ":ets.insert(:notes, x)"},
          {"a file write", "File.write!(\"notes\", x)"},
          {"a network write", ":gen_tcp.send(x, \"ping\")"},
          {"a raw query", "Ecto.Adapters.SQL.query!(MyApp.Repo, x)"},
          {"a repo function that is not known as a read", "MyApp.Repo.checkout(x)"}
        ] do
      test "#{what} is :writes" do
        assert write_effect_of(unquote(body)) == :writes
      end
    end

    test "a changeset builder is :none" do
      note = """
      defmodule MyApp.Note do
        use Ecto.Schema
        import Ecto.Changeset

        def changeset(note, attrs), do: note |> cast(attrs, [:name]) |> validate_required([:name])
      end
      """

      assert write_effect_of("MyApp.Note.changeset(x, %{})", "", [note]) == :none
    end

    test "a function that only reads is :none" do
      reads =
        ~w(Application.get_env Application.fetch_env Application.fetch_env!
           Application.get_all_env System.get_env System.fetch_env System.fetch_env!
           DateTime.utc_now NaiveDateTime.utc_now Date.utc_today Time.utc_now DateTime.now!
           Enum.random Enum.shuffle Enum.take_random Kernel.make_ref Kernel.self Kernel.node
           Process.get Path.expand Path.wildcard File.read File.read! File.exists? File.stat
           File.stat! File.dir? File.regular? File.ls File.ls! File.cwd File.cwd! :ets.lookup
           :ets.lookup_element :ets.member :persistent_term.get Ecto.Query.where Registry.lookup
           :erlang.monotonic_time :erlang.system_time MyApp.Repo.all MyApp.Repo.all_by
           MyApp.Repo.get MyApp.Repo.get! MyApp.Repo.get_by MyApp.Repo.get_by! MyApp.Repo.one
           MyApp.Repo.one! MyApp.Repo.exists? MyApp.Repo.aggregate MyApp.Repo.preload
           MyApp.Repo.reload MyApp.Repo.reload! MyApp.Repo.load MyApp.Repo.stream
           MyApp.Repo.in_transaction? MyApp.Repo.checked_out? MyApp.Repo.config
           MyApp.Repo.default_options MyApp.Repo.get_dynamic_repo)

      assert for(call <- reads, write_effect_of("#{call}(x)") != :none, do: call) == []

      assert write_effect_of("Ecto.Changeset.unsafe_validate_unique(x, :name, MyApp.Repo)") ==
               :none
    end

    test "a dynamic receiver and a module outside the run are :unknown" do
      assert write_effect_of("x.store.save(x)") == :unknown
      assert write_effect_of("MyApp.Other.save(x)") == :unknown
      assert write_effect_of("MyApp.Notes.other(x)") == :unknown
      assert index([@repo]) |> Reads.write_effect("MyApp.Nope", :run, 1) == :unknown
    end
  end

  describe "database?/4" do
    defp database?(body, extra \\ "", others \\ []) do
      notes = """
      defmodule MyApp.Notes do
        #{extra}
        def run(x) do
          #{body}
        end
      end
      """

      [notes, @repo | others] |> index() |> Reads.database?("MyApp.Notes", :run, 1)
    end

    test "a repo call, own or not in the run, raw SQL and a check that asks the repo" do
      for body <- [
            "MyApp.Repo.get(Note, x)",
            "MyApp.Repo.insert(x)",
            "x |> List.wrap() |> Enum.map(&MyApp.Repo.preload/1)",
            "MyApp.ReadRepo.all(x)",
            "Ecto.Adapters.SQL.query!(x, [])",
            "Ecto.Changeset.unsafe_validate_unique(x, :name, MyApp.Repo)",
            "{x.store.get(x), MyApp.Repo.get(Note, x)}"
          ] do
        assert database?(body), body
      end
    end

    test "through private functions, delegates and other modules" do
      store = """
      defmodule MyApp.Notes.Store do
        alias MyApp.Repo
        def rows(x), do: list(x)
        defp list(x), do: Repo.all(x)
      end
      """

      facade = "defmodule MyApp.Facade do\n  defdelegate rows(x), to: MyApp.Notes.Store\nend"
      assert database?("load(x)", "defp load(x), do: MyApp.Facade.rows(x)", [store, facade])
    end

    test "not process, cache or storage state, nor a query that is only built" do
      for body <- [
            "GenServer.call(x, :state)",
            "Agent.get(x, & &1)",
            "receive do\n m -> {x, m}\n end",
            ":ets.lookup(:notes, x)",
            ":persistent_term.get(x)",
            "Application.get_env(:my_app, x)",
            "File.read!(x)",
            "Registry.lookup(MyApp.Registry, x)",
            "Ecto.Query.where(x, id: 1)",
            "MyApp.Repo.config()[x]",
            "MyApp.Repo.in_transaction?() and x",
            "x.store.get(x)",
            "Money.to_string(x)",
            "elsewhere(x)"
          ] do
        refute database?(body), body
      end
    end

    test "not a function outside the run" do
      refute index([@repo]) |> Reads.database?("MyApp.Nope", :run, 1)
    end
  end

  describe "always_ok?/4" do
    defp ok?(source, arity \\ 1),
      do:
        ["defmodule MyApp.Tokens do\n #{source}\nend"]
        |> index()
        |> Reads.always_ok?("MyApp.Tokens", :delete, arity)

    test "a literal :ok at the end of every clause" do
      assert ok?("def delete(x) do\n MyApp.Repo.delete_all(x)\n :ok\n end")
      assert ok?("def delete(nil), do: :ok\n def delete(x), do: (send(x, :bye); :ok)")
      assert ok?("def delete(x, y \\\\ 1), do: :ok", 1)
    end

    test "a clause that ends in a call of the same function" do
      assert ok?(
               "def delete(%{id: id}), do: delete(id)\n def delete(x), do: (send(x, :bye); :ok)"
             )

      assert ok?("def delete(%{id: id}), do: id |> delete()\n def delete(_), do: :ok")
      assert ok?("def delete([]), do: :ok\n def delete([_ | xs]) do\n f(xs)\n delete(xs)\n end")
    end

    test "not a call that leads to another tail, another function or never to an end" do
      refute ok?(
               "def delete(%{id: id}), do: delete(id)\n def delete(x), do: MyApp.Repo.delete(x)"
             )

      refute ok?("def delete(x), do: delete(x)")

      refute ok?(
               "def delete(nil), do: :ok\n def delete(x), do: delete(x, 1)\n def delete(x, _), do: x"
             )

      refute ok?("def delete(nil), do: :ok\n def delete(x), do: MyApp.Other.delete(x)")
      refute ok?("def delete(nil), do: :ok\n def delete(x), do: &delete/1")
    end

    test "not another tail, another clause, a handler part or an unknown function" do
      refute ok?("def delete(x), do: MyApp.Repo.delete(x)")
      refute ok?("def delete(x) do\n send(x, :bye)\n MyApp.Repo.delete(x)\n end")
      refute ok?("def delete(nil), do: :ok\n def delete(x), do: MyApp.Repo.delete(x)")
      refute ok?("def delete(x) do\n :ok\n rescue\n _ -> {:error, x}\n end")
      refute ok?("def other(x), do: :ok")
      refute ["defmodule MyApp.A do\n end"] |> index() |> Reads.always_ok?("MyApp.B", :delete, 1)
    end
  end
end
