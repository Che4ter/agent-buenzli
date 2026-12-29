defmodule Buenzli.Credo.IndexFromParamsTest do
  use Credo.Test.Case

  alias Buenzli.Credo.IndexFromParams
  alias Credo.Execution
  alias Credo.Execution.ExecutionIssues

  defp lines(body, head \\ ~s|"pick", %{"index" => index}, socket|) do
    """
    defmodule MyAppWeb.PickLive do
      def handle_event(#{head}) do
        #{body}
      end
    end
    """
    |> to_source_file()
    |> run_check(IndexFromParams)
    |> Enum.map(& &1.line_no)
  end

  test "an index from the params reports, citing WEB-20 and the fix" do
    [issue] =
      """
      defmodule MyAppWeb.PickLive do
        def handle_event("pick", %{"index" => index}, socket) do
          item = Enum.at(socket.assigns.items, String.to_integer(index))
          {:noreply, assign(socket, item: item)}
        end
      end
      """
      |> to_source_file()
      |> run_check(IndexFromParams)

    assert issue.line_no == 3
    assert issue.trigger == "Enum.at"
    assert issue.message =~ "WEB-20"
    assert issue.message =~ "0 <= i < length(list)"
  end

  test "every function that counts a negative index from the end" do
    for call <- [
          "Enum.at(items, index)",
          "Enum.at(items, index, nil)",
          "Enum.fetch(items, index)",
          "Enum.fetch!(items, index)",
          "List.replace_at(items, index, 1)",
          "List.delete_at(items, index)",
          "List.update_at(items, index, &f/1)",
          "List.insert_at(items, index, 1)",
          "List.pop_at(items, index)",
          "items |> List.delete_at(index)"
        ] do
      assert lines(call) == [3], call
    end
  end

  test "the ways a param becomes an index" do
    head = ~s|"pick", params, socket|

    for body <- [
          ~s|Enum.at(items, params["index"])|,
          ~s|Enum.at(items, Map.get(params, "index"))|,
          ~s|Enum.at(items, Map.fetch!(params, "index") - 1)|,
          ~s|i = String.to_integer(params["index"]); Enum.at(items, i)|,
          ~s|%{"index" => i} = params; Enum.at(items, i)|,
          ~s|{i, ""} = Integer.parse(params["index"]); Enum.at(items, i)|,
          ~s|with {i, ""} <- Integer.parse(params["index"]), do: Enum.at(items, i)|,
          ~s|case Integer.parse(params["index"]) do {i, ""} -> Enum.at(items, i) end|,
          ~s|case Integer.parse(to_string(params["index"])) do {i, ""} -> Enum.at(items, i) end|,
          ~s|{i, ""} = params["index"] \|> to_string() \|> Integer.parse(); Enum.at(items, i)|,
          ~s|{i, ""} = Integer.parse(Kernel.to_string(params["index"])); Enum.at(items, i)|,
          ~s|if i = params["index"], do: Enum.at(items, i)|,
          ~s|fun = fn s -> Enum.at(s.items, params["index"]) end|
        ] do
      assert lines(body, head) == [3], body
    end
  end

  test "a range check in the function is enough" do
    for body <- [
          "if index >= 0 and index < length(items), do: Enum.at(items, index)",
          "if index in 0..9, do: Enum.at(items, index)",
          "i = String.to_integer(index); if i > -1, do: Enum.at(items, i)",
          "case Integer.parse(index) do {i, _} when i >= 0 -> Enum.at(items, i); _ -> nil end"
        ] do
      assert lines(body) == [], body
    end

    guarded = ~s|"pick", %{"index" => index}, socket) when index in 0..9 and is_map(socket|
    assert lines("Enum.at(items, index)", guarded) == []

    # An equality is no range check, and neither is a type check.
    assert lines("if index == length(items), do: 1, else: Enum.at(items, index)") == [3]
    typed = ~s|"pick", %{"index" => index}, socket) when is_integer(index|
    assert lines("Enum.at(items, index)", typed) == [3]
    # A bound on something else.
    assert lines("if length(items) > 0, do: Enum.at(items, index)") == [3]
  end

  test "an index that is not the browser's does not report" do
    for body <- [
          "Enum.at(items, 0)",
          "Enum.at(items, socket.assigns.active)",
          "Enum.at(index, 0)",
          "i = Enum.find_index(items, &(&1.id == index)); List.delete_at(items, i)",
          "with {:ok, i} <- parse_index(index, items), do: Enum.at(items, i)",
          "Enum.at(items, clamp(index))",
          "Map.get(items, index)"
        ] do
      assert lines(body) == [], body
    end

    source = """
    defmodule MyApp.Pick do
      def pick(items, %{"index" => index}), do: Enum.at(items, index)
    end
    """

    assert source |> to_source_file() |> run_check(IndexFromParams) == []
  end

  # `helper` stands beside the callback in the module.
  defp with_helper(body, helper) do
    """
    defmodule MyAppWeb.PickLive do
      def handle_event("pick", %{"index" => index}, socket) do
        #{body}
      end

      #{helper}
    end
    """
    |> to_source_file()
    |> run_check(IndexFromParams)
    |> Enum.map(& &1.line_no)
  end

  test "a function of the same file that only parses hands the param on" do
    int = "defp int(raw), do: String.to_integer(raw)"

    parse = """
    defp parse_id(raw) when is_binary(raw) do
      case Integer.parse(raw) do
        {i, ""} -> {:ok, i}
        _ -> :error
      end
    end

    defp parse_id(_raw), do: :error
    """

    for {body, helper} <- [
          {"Enum.at(items, int(index))", int},
          {"i = int(index); Enum.at(items, i)", int},
          {"Enum.at(items, int(index) \|\| -1)", int},
          {"index |> int() |> then(& &1); Enum.at(items, index |> int())", int},
          {"case parse_id(index) do {:ok, i} -> Enum.at(items, i); _ -> nil end", parse},
          {"with {:ok, i} <- parse_id(index), do: Enum.at(items, i)", parse},
          {"Enum.at(items, int(index, 0))",
           "defp int(raw, default), do: raw |> Integer.parse() |> elem(0) || default"}
        ] do
      assert with_helper(body, helper) == [3], body
    end
  end

  test "a function of the same file that knows a bound, or parses nothing, does not" do
    for {body, helper} <- [
          {"with {:ok, i} <- index(index, items), do: Enum.at(items, i)",
           "defp index(raw, list) do\n i = String.to_integer(raw)\n if i in 0..(length(list) - 1), do: {:ok, i}, else: :error\n end"},
          {"Enum.at(items, pick(index))",
           "defp pick(raw), do: raw |> String.to_integer() |> max(0)"},
          {"Enum.at(items, pick(index))",
           "defp pick(raw) do\n case Integer.parse(raw) do\n {i, _} when i >= 0 -> i\n _ -> 0\n end\n end"},
          {"Enum.at(items, pick(index))",
           "defp pick(raw) do\n i = String.to_integer(raw)\n if valid?(i), do: i, else: 0\n end"},
          {"Enum.at(items, place(index))",
           "defp place(id), do: Enum.find_index([], &(&1.id == id))"},
          {"Enum.at(items, int(index))", "defp int(raw, _), do: String.to_integer(raw)"},
          {"Enum.at(items, int(socket.assigns.x))", "defp int(raw), do: String.to_integer(raw)"},
          {"if int(index) in 0..3, do: Enum.at(items, int(index))",
           "defp int(raw), do: String.to_integer(raw)"}
        ] do
      assert with_helper(body, helper) == [], body
    end
  end

  test "a function of the same file that does more with the number than hand it on does not" do
    for helper <- [
          "defp pick(id) do\n id = String.to_integer(id)\n Enum.find_index([], &(&1.id == id))\n end",
          "defp pick(raw), do: raw |> String.to_integer() |> Integer.mod(4)",
          "defp pick(raw), do: raw |> String.to_integer() |> rem(4)",
          "defp pick(raw), do: raw |> String.to_integer() |> bounded(4)",
          "defp pick(raw), do: Map.fetch!(%{}, String.to_integer(raw))",
          "defp pick(raw) do\n case Integer.parse(raw) do\n {1, _} -> 1\n _ -> 0\n end\n end",
          "defp pick(raw), do: raw |> String.to_integer() |> MyApp.clamp_index()",
          "defp pick(raw) do\n i = String.to_integer(raw)\n if i == 0, do: 0, else: first()\n end"
        ] do
      assert with_helper("Enum.at(items, pick(index))", helper) == [], helper
    end
  end

  test "a function of the same file that hands the number on in some branch still counts" do
    for helper <- [
          "defp pick(raw) do\n case Integer.parse(raw) do\n {i, _} -> i\n :error -> 0\n end\n end",
          "defp pick(raw) do\n if raw == \"\", do: 0, else: String.to_integer(raw)\n end",
          "defp pick(raw) do\n i = String.to_integer(raw)\n i - 1\n end",
          "defp pick(\"\"), do: 0\n  defp pick(raw), do: raw |> String.trim() |> String.to_integer()"
        ] do
      assert with_helper("Enum.at(items, pick(index))", helper) == [3], helper
    end
  end

  test "an index a function of the same file takes is reported where it is used" do
    for {body, helper} <- [
          {"drop(socket, index)", "defp drop(s, i), do: List.delete_at(s.items, i)"},
          {"socket |> drop(String.to_integer(index))",
           "defp drop(s, i), do: s.items |> List.delete_at(i)"},
          {"drop(socket, index)",
           "defp drop(s, raw, by \\\\ 1), do: Enum.at(s.items, String.to_integer(raw) + by)"},
          {"drop(socket, index)",
           "defp drop(s, raw), do: with({i, _} <- Integer.parse(raw), do: Enum.at(s.items, i))"},
          {"drop(socket, index)",
           "defp drop(s, i), do: cut(s, i)\n  defp cut(s, i), do: Enum.at(s.items, i)"},
          # a head without a body declares the default, at the end or before the index
          {"drop(socket, index)",
           "defp drop(s, i, by \\\\ 1)\n  defp drop(s, i, by), do: Enum.at(s.items, i + by)"},
          {"drop(socket, index)",
           "defp drop(s, by \\\\ 1, i)\n  defp drop(s, by, i), do: Enum.at(s.items, i + by)"},
          {"drop(socket, index)",
           "defp drop(_s, 0), do: 0\n  defp drop(s, i), do: Enum.at(s.items, i)"}
        ] do
      line = if helper =~ "\n", do: 7, else: 6
      assert with_helper(body, helper) == [line], body <> helper
    end

    # the clause for the other event is not the one called
    helper = "defp on(:add, s, i), do: Enum.at(s.items, i)\n  defp on(:drop, s, _i), do: s"
    assert with_helper("on(:drop, socket, index)", helper) == []
    assert with_helper("on(:add, socket, index)", helper) == [6]
  end

  test "an index checked on the way, or no param there, is none" do
    use = "defp drop(s, i), do: Enum.at(s.items, i)"

    for {body, helper} <- [
          {"if index in 0..9, do: drop(socket, index)", use},
          {"drop(socket, clamp(index))", use},
          {"drop(socket, socket.assigns.index)", use},
          {"drop(index, socket)", "defp drop(name, s), do: Enum.at(s.items, s.active[name])"},
          {"drop(socket, index)", "defp drop(s, i) when i in 0..9, do: Enum.at(s.items, i)"},
          {"drop(socket, index)",
           "defp drop(s, i) when i < 0, do: s\n  defp drop(s, i), do: Enum.at(s.items, i)"},
          {"drop(socket, index)",
           "defp drop(s, i) do\n if Enum.any?(s.items, &(&1.no == i)), do: List.delete_at(s.items, i)\n end"},
          {"drop(socket, index)", "defp drop(s, i), do: drop(s, i)"},
          {"drop(socket, index)",
           "defp drop(s, i), do: Enum.at(s.items, i) # index-ok: the visitor's own draft"}
        ] do
      assert with_helper(body, helper) == [], body <> helper
    end
  end

  # The lines the check reports for a LiveView whose clause runs `body`, over a run that holds
  # `other` too, a file outside the check's `files:`.
  defp across(body, other, opts \\ []) do
    live =
      to_source_file(
        """
        defmodule MyAppWeb.RowsLive do
          alias MyAppWeb.RowsLive.Rows
          #{opts[:head]}
          def handle_event("drop", %{"index" => index} = params, socket) do
            #{body}
          end
        end
        """,
        "lib/my_app_web/rows_live.ex"
      )

    exec =
      Execution.build()
      |> Execution.put_source_files([live, to_source_file(other, "lib/my_app_web/rows.ex")])

    :ok = IndexFromParams.run_on_all_source_files(exec, [live], [])
    exec |> ExecutionIssues.get(live) |> Enum.sort_by(& &1.line_no)
  end

  defp rows(code), do: "defmodule MyAppWeb.RowsLive.Rows do\n#{code}\nend"

  @int """
    def int(raw) when is_binary(raw) do
      case Integer.parse(raw) do
        {n, ""} -> n
        _ -> nil
      end
    end

    def int(_raw), do: nil
  """

  test "a parser of another module hands the param on, called by its module, an import or a facade" do
    facade =
      "defmodule MyAppWeb.Parse do\n  defdelegate int(raw), to: MyAppWeb.RowsLive.Rows\nend\n"

    for {call, head} <- [
          {"Rows.int(index)", ""},
          {"int(index)", "import Rows, only: [int: 1]"},
          {"int(index)", "import MyAppWeb.RowsLive.Rows"},
          {"MyAppWeb.Parse.int(index)", ""}
        ] do
      body =
        "case #{call} do i when is_integer(i) -> List.delete_at(socket.items, i); _ -> nil end"

      assert [issue] = across(body, facade <> rows(@int), head: head), call
      assert issue.line_no == 5
      assert issue.message =~ "WEB-20: List.delete_at takes"

      checked = String.replace(body, "is_integer(i)", "is_integer(i) and i >= 0")
      assert across(checked, facade <> rows(@int), head: head) == [], call
    end
  end

  test "a parser that is not the one the import names, or checks a range, does not" do
    body = "Enum.at(socket.items, int(index))"
    assert across(body, rows(@int), head: "import Rows, only: [text: 1]") == []
    assert across(body, rows(@int), head: "import Rows, except: [int: 1]") == []
    assert across(body, rows(@int)) == []
    assert across("Enum.at(socket.items, Elsewhere.int(index))", rows(@int)) == []

    bounded = "  def int(raw), do: raw |> String.to_integer() |> max(0)"
    assert across("Enum.at(socket.items, Rows.int(index))", rows(bounded)) == []

    private = String.replace(@int, "def int", "defp int")
    assert across("Enum.at(socket.items, Rows.int(index))", rows(private)) == []
  end

  test "an index used in another module is reported at the call, naming its function" do
    for {body, code} <- [
          {"Rows.drop(socket, index)", "  def drop(s, i), do: List.delete_at(s.items, i)"},
          {"{:noreply, socket |> Rows.drop(index)}",
           "  def drop(s, i), do: s.items |> List.delete_at(String.to_integer(i))"},
          {"Rows.on(params, socket)",
           "  def on(%{\"index\" => i}, s), do: drop(s, i)\n  defp drop(s, i), do: List.delete_at(s.items, i)"}
        ] do
      assert [issue] = across(body, rows(code)), body
      assert issue.line_no == 5
      assert issue.trigger == "List.delete_at"
      assert issue.message =~ "List.delete_at in MyAppWeb.RowsLive.Rows.drop/2 takes an index"
    end
  end

  test "an index the other module checks, or the call marks, is none" do
    use = "  def drop(s, i), do: List.delete_at(s.items, i)"

    for {body, code} <- [
          {"Rows.drop(socket, index)",
           "  def drop(s, i), do: if(i in 0..(length(s.items) - 1)//1, do: List.delete_at(s.items, i))"},
          {"if index >= 0, do: Rows.drop(socket, index)", use},
          {"Rows.drop(socket, index) # index-ok: the visitor's own draft", use},
          {"Rows.drop(socket, socket.assigns.at)", use},
          {"Rows.drop(socket, %{at: index})", use},
          {"Rows.keep(socket, index)", use},
          {"apply(Rows, :drop, [socket, index])", use}
        ] do
      assert across(body, rows(code)) == [], body
    end
  end

  test "a handle_event of another module is read in its own file" do
    code =
      "  def handle_event(\"drop\", %{\"index\" => i}, s), do: {:noreply, Enum.at(s.items, i)}"

    assert across("Rows.handle_event(\"drop\", params, socket)", rows(code)) == []
  end

  test "calls are followed four deep, and a cycle ends" do
    chain = fn n ->
      steps = for i <- 1..n//1, do: "  def f#{i}(s, i), do: f#{i + 1}(s, i)\n"
      Enum.join(steps) <> "  def f#{n + 1}(s, i), do: Enum.at(s.items, i)"
    end

    assert [_] = across("Rows.f1(socket, index)", rows(chain.(3)))
    assert across("Rows.f1(socket, index)", rows(chain.(4))) == []

    cycle = "  def a(s, i), do: b(s, i)\n  def b(s, i), do: a(s, i)"
    assert across("Rows.a(socket, index)", rows(cycle)) == []
  end

  test "a one-file run/2 reads the file alone" do
    file =
      to_source_file("""
      defmodule MyAppWeb.RowsLive do
        alias MyAppWeb.RowsLive.Rows
        def handle_event("drop", %{"index" => i}, s), do: Rows.drop(s, i)
        def handle_event("show", %{"index" => i}, s), do: Enum.at(s.items, i)
      end
      """)

    assert [%{line_no: 4}] = IndexFromParams.run(file, [])
  end

  test "a name that is bound again is no param any more" do
    for body <- [
          "with {:ok, index} <- parse_index(index, items), do: Enum.at(items, index)",
          "index = index |> String.to_integer() |> max(0) |> min(3); Enum.at(items, index)",
          "index = Enum.find_index(items, &(&1.id == index)); List.delete_at(items, index)",
          "case parse_index(index) do {:ok, index} -> Enum.at(items, index); _ -> nil end",
          "Enum.map(items, fn {x, index} -> {x, Enum.at(ys, index)} end)",
          "for {_x, index} <- Enum.with_index(items), do: Enum.at(ys, index)",
          "{:noreply, update(socket, :xs, fn index -> List.delete_at(xs, index) end)}"
        ] do
      assert lines(body) == [], body
    end
  end

  test "a name bound again elsewhere is still the param here" do
    for body <- [
          "x = Enum.at(items, index); index = clamp(index); {x, index}",
          "f(fn index -> index end); Enum.at(items, index)",
          "with {:ok, index} <- parse_index(index) do\n index\n else\n _ -> Enum.at(items, index)\n end",
          "case parse(index) do\n {:ok, index} -> index\n :error -> Enum.at(items, index)\n end",
          "if a?, do: (index = clamp(index); index), else: Enum.at(items, index)",
          "cond do\n a? -> Enum.at(items, index)\n true -> nil\n end",
          "index = String.to_integer(index); Enum.at(items, index)",
          "try do\n Enum.at(items, index)\n rescue\n _ -> nil\n end",
          "x = Enum.at(items, y = index); x"
        ] do
      assert [_] = lines(body), body
    end
  end

  test "a predicate that gets the index counts as the range check" do
    for body <- [
          "if valid_index?(index, items), do: Enum.at(items, index)",
          "if Enum.member?(0..3, index), do: Enum.at(items, index)",
          "if __MODULE__.valid?(index), do: Enum.at(items, index)"
        ] do
      assert lines(body) == [], body
    end

    assert lines("if Enum.empty?(items), do: 1, else: Enum.at(items, index)") == [3]
  end

  test "a trailing marker exempts its own line only" do
    marked = "Enum.at(items, index) # index-ok: the list is the visitor's own draft\n"
    assert lines(marked <> "Enum.at(others, index)") == [4]
  end

  test "the marker" do
    assert lines("# index-ok: the list is the visitor's own draft\n Enum.at(items, index)") == []
    assert lines("# index-ok:\n Enum.at(items, index)") == [4]
  end
end
