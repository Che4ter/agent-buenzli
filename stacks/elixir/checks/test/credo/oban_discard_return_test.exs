defmodule Buenzli.Credo.ObanDiscardReturnTest do
  use Credo.Test.Case

  alias Buenzli.Credo.ObanDiscardReturn

  defp lines(body, opts \\ []) do
    use_line = Keyword.get(opts, :use, "use Oban.Worker, queue: :mail")

    """
    defmodule MyApp.Mailer do
      #{use_line}
    #{body}
    end
    """
    |> to_source_file()
    |> run_check(ObanDiscardReturn, Keyword.get(opts, :params, []))
    |> Enum.map(& &1.line_no)
  end

  test "perform/1 that returns :discard or {:discard, reason} reports, citing OBAN-03" do
    [atom, tuple] =
      """
      defmodule MyApp.Mailer do
        use Oban.Worker

        def perform(%{args: %{"id" => nil}}), do: :discard
        def perform(_job), do: {:discard, :gone}
      end
      """
      |> to_source_file()
      |> run_check(ObanDiscardReturn)

    assert {atom.line_no, atom.trigger} == {4, ":discard"}
    assert {tuple.line_no, tuple.trigger} == {5, "{:discard, _}"}
    assert atom.message =~ "OBAN-03"
    assert atom.message =~ "{:cancel, reason}"
  end

  test "the tuple reports wherever the worker builds it" do
    body = """
      def perform(job) do
        Repo.transaction(fn ->
          case load(job) do
            nil -> {:discard, :gone}
            row -> send_mail(row)
          end
        end)
        |> case do
          {:ok, result} -> result
        end
      end

      defp load(id), do: if(id, do: id, else: {:discard, "no id"})
    """

    assert lines(body) == [6, 15]
  end

  test "the atom reports as the value of perform/1, through branches and local functions" do
    for value <- [
          "if job, do: :ok, else: :discard",
          "unless job, do: :discard",
          "case job do\n nil -> :discard\n _ -> :ok\n end",
          "job |> case do\n nil -> :discard\n _ -> :ok\n end",
          "cond do\n job -> :discard\n true -> :ok\n end",
          "with {:ok, x} <- job, do: x, else: (_ -> :discard)",
          "try do\n job\n rescue\n _ -> :discard\n end",
          "try do\n job\n else\n _ -> :discard\n end",
          "receive do\n x -> x\n after\n 10 -> :discard\n end",
          "x = 1\n _ = x\n :discard"
        ] do
      assert [_] = lines("  def perform(job) do\n    #{value}\n  end"), value
    end

    assert lines("""
             def perform(job), do: job |> load() |> finish()
             defp finish(nil), do: :discard
             defp finish(row), do: other(row)
             defp other(_row), do: :discard
           """) == [4, 6]

    assert lines("  def perform(_job) do\n    run()\n  rescue\n    _ -> :discard\n  end") == [6]
  end

  test "a local function whose result a with passes on is followed" do
    assert lines("""
             def perform(job) do
               with {:ok, row} <- load(job), do: row
             end
             defp load(_job), do: :discard
           """) == [6]

    # With an else the value ends there.
    assert lines("""
             def perform(job) do
               with {:ok, row} <- load(job) do
                 row
               else
                 :discard -> {:cancel, :gone}
               end
             end
             defp load(_job), do: :discard
           """) == []
  end

  test "functions that call each other end" do
    assert lines("""
             def perform(job), do: a(job)
             defp a(job), do: b(job)
             defp b(nil), do: :discard
             defp b(job), do: a(job)
           """) == [5]
  end

  test "a pattern, a comparison, a key and an atom that is no result do not report" do
    for body <- [
          "def perform(job) do\n case run(job) do\n {:discard, reason} -> {:cancel, reason}\n :discard -> :ok\n end\n end",
          "def perform(job) do\n {:discard, _} = run(job)\n :ok\n end",
          "def perform(job) do\n with {:discard, r} <- run(job), do: {:cancel, r}\n end",
          "def perform(job), do: if(run(job) == {:discard, :x}, do: :ok, else: {:error, :x})",
          "def perform(job), do: if(match?({:discard, _}, job), do: :ok, else: {:error, :x})",
          "def perform(job) do\n log(tag(job))\n :ok\n end\n defp tag({:discard, _}), do: :discard",
          "def perform(job) do\n Enum.chunk_every(job, 2, 2, :discard)\n :ok\n end",
          "def perform(_job), do: {:ok, [discard: 1]}",
          "def perform(_job), do: {:ok, %{discard: 1}}",
          "def perform(_job), do: {:cancel, %{state: :discard}}",
          "def handle_event(_e, _m, %{state: :discard}, _c), do: :ok",
          "@type result :: :ok | {:discard, term()}\n def perform(_job), do: :ok",
          "@spec perform(term()) :: {:discard, term()}\n def perform(_job), do: :ok",
          "def perform(_job), do: {:cancel, :gone}",
          "def perform(_job, _seam), do: :discard"
        ] do
      assert lines(body) == [], body
    end
  end

  test "the module's own functions, also through __MODULE__ and both sides of an operator" do
    assert lines("  def perform(j), do: __MODULE__.go(j)\n  def go(_j), do: :discard") == [4]

    for value <- ["run(job) || :discard", "ok?(job) && :discard", "ok?(job) and :discard"] do
      assert [_] = lines("  def perform(job), do: #{value}"), value
    end
  end

  test "a :discard that the caller's pattern takes is no result" do
    for body <- [
          "with :discard <- check(job), do: {:cancel, :x}",
          "with :ok <- a(job), :discard = check(job), do: {:cancel, :x}",
          "if(check(job) != :discard, do: :ok, else: {:cancel, :x})",
          "if(check(job) in [:discard, :gone], do: {:cancel, :x}, else: :ok)"
        ] do
      code = "  def perform(job), do: #{body}\n  defp check(_job), do: :discard"
      assert lines(code) == [], body
    end
  end

  test "process/1 is an entry of Oban Pro's worker only" do
    body = "  def perform(j), do: if(process(j) == :discard, do: :ok, else: :x)\n"
    assert lines(body <> "  def process(_j), do: :discard") == []
    assert lines(body <> "  def process(_j), do: :discard", use: "use Oban.Pro.Worker") == [4]
  end

  test "workers: takes a module or its name, in a list or alone" do
    body = "  def perform(_job), do: :discard"

    for workers <- [MyApp.Worker, [MyApp.Worker], "MyApp.Worker"] do
      assert lines(body, use: "use MyApp.Worker", params: [workers: workers]) == [3],
             inspect(workers)
    end
  end

  test "a trailing marker exempts its own line only" do
    assert lines("""
             def perform(%{id: 1}), do: :discard # discard-ok: a dashboard counts them
             def perform(_job), do: :discard
           """) == [4]
  end

  test "only a module that uses a worker, under any spelling" do
    body = "  def perform(_job), do: :discard"

    assert lines(body, use: "use GenServer") == []
    assert lines(body, use: "use MyApp.Worker") == []
    assert lines(body, use: "use MyApp.Worker", params: [workers: ["MyApp.Worker"]]) == [3]
    assert lines("  def process(_job), do: :discard", use: "use Oban.Pro.Worker") == [3]
    assert lines(body, use: "alias Oban.Worker\n  use Worker") == [4]

    source = """
    defmodule MyApp.Outer do
      def perform(_job), do: :discard

      defmodule Job do
        use Oban.Worker
        def perform(_job), do: :discard
      end
    end
    """

    assert [%{line_no: 6}] = source |> to_source_file() |> run_check(ObanDiscardReturn)
  end

  test "the marker with a reason" do
    assert lines("""
             # discard-ok: a dashboard counts discarded jobs
             def perform(_job), do: :discard
           """) == []

    assert lines("  def perform(_job), do: {:discard, :x} # discard-ok: an old dashboard") == []
    assert lines("  def perform(_job), do: :discard # discard-ok:") == [3]
  end
end
