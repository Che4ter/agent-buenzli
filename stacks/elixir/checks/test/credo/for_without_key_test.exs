defmodule PhoenixGuardrails.Credo.ForWithoutKeyTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.ForWithoutKey

  defp check(heex) do
    """
    defmodule Sample do
      use Phoenix.Component

      def list(assigns) do
        ~H\"\"\"
    #{heex}
        \"\"\"
      end
    end
    """
    |> to_source_file()
    |> run_check(ForWithoutKey)
  end

  test "flags a :for over an assign without :key" do
    check(~s|<li :for={item <- @items}>{item.name}</li>|) |> assert_issue()
  end

  test "flags a multi-line tag without :key" do
    check("""
    <.row
      :for={item <- @items}
      item={item}
    />
    """)
    |> assert_issue()
  end

  test "ignores a :for with :key" do
    check(~s|<li :for={item <- @items} :key={item.id}>{item.name}</li>|) |> refute_issues()
  end

  test "ignores streams" do
    check(~s|<li :for={{id, item} <- @streams.items} id={id}>{item.name}</li>|) |> refute_issues()
  end

  test "ignores a literal list" do
    check(~s|<li :for={n <- [1, 2, 3]}>{n}</li>|) |> refute_issues()
  end

  test "ignores a :for marked static-for on the line above" do
    check("""
    <%!-- static-for: declaration: tabs --%>
    <li :for={tab <- @tabs}>{tab}</li>
    """)
    |> refute_issues()
  end

  test "ignores a comprehension over a stream passed as an attr" do
    check(~s|<.row :for={{dom_id, item} <- @rows} id={dom_id} item={item} />|) |> refute_issues()
  end

  test "ignores slot entries" do
    check(~s|<:lead :for={s <- @lead}>{render_slot(s)}</:lead>|) |> refute_issues()
  end

  test "honours static-for above the first line of a multi-line tag" do
    check("""
    <%!-- static-for: declaration: columns --%>
    <.cell
      :for={col <- @cols}
      col={col}
    />
    """)
    |> refute_issues()
  end

  test "documented limit: a local variable or a call as the source is not checked" do
    check(~s|<li :for={item <- items}>{item}</li>|) |> refute_issues()
    check(~s|<li :for={item <- Enum.sort(@items)}>{item}</li>|) |> refute_issues()
  end

  test "a :for inside a HEEx comment is not scanned" do
    check("<%!-- <li :for={x <- @xs}>{x}</li> --%>") |> refute_issues()

    check("""
    <%!-- <li :for={x <- @xs}>{x}</li> --%>
    <li :for={y <- @ys}>{y}</li>
    """)
    |> assert_issue(fn issue -> assert issue.line_no == 7 end)
  end

  test "rejects a static-for reason outside the closed set" do
    check("""
    <%!-- static-for: replies of one thread --%>
    <p :for={reply <- @replies}>{reply}</p>
    """)
    |> assert_issue()
  end

  test "the message names a way out and no helper that does not exist" do
    check(~s|<li :for={item <- @items}>{item.name}</li>|)
    |> assert_issue(fn issue ->
      refute issue.message =~ "with_keys"
      assert issue.message =~ ":key={"
      assert issue.message =~ "<%!-- for-key-ok: <reason> --%>"
      refute issue.message =~ "# for-key-ok"
    end)
  end

  describe "for-key-ok marker" do
    test "exempts a :for with a reasoned HEEx comment above" do
      check("""
      <%!-- for-key-ok: the list is replaced as a whole, never patched --%>
      <li :for={item <- @items}>{item.name}</li>
      """)
      |> refute_issues()
    end

    test "exempts a multi-line tag from the comment above its first line" do
      check("""
      <%!-- for-key-ok: rows have no identity --%>
      <.row
        :for={item <- @items}
        item={item}
      />
      """)
      |> refute_issues()
    end

    test "a bare marker does not exempt" do
      check("""
      <%!-- for-key-ok: --%>
      <li :for={item <- @items}>{item.name}</li>
      """)
      |> assert_issue()
    end

    test "a marker above another site does not exempt this one" do
      check("""
      <%!-- for-key-ok: first list is replaced as a whole --%>
      <li :for={a <- @first}>{a}</li>
      <li :for={b <- @second}>{b}</li>
      """)
      |> assert_issue(fn issue -> assert issue.line_no == 8 end)
    end
  end

  describe "scoping of the exemptions" do
    defp component(decls, heex) do
      """
      defmodule Sample do
        use Phoenix.Component

      #{decls}
        def list(assigns) do
          ~H\"\"\"
      #{heex}
          \"\"\"
        end
      end
      """
      |> to_source_file()
      |> run_check(ForWithoutKey)
    end

    test "a row with an id under phx-update=\"ignore\" is flagged" do
      component("", """
      <div phx-update="ignore" id="chart">chart</div>
      <ul phx-update="ignore" id="rows">
        <li :for={row <- @rows} id={"row-" <> row.id}>{row.name}</li>
      </ul>
      """)
      |> assert_issue()
    end

    test "an unrelated phx-update elsewhere in the sigil does not exempt an id row" do
      component("", """
      <div phx-update="ignore" id="chart">chart</div>
      <ul>
        <li :for={row <- @rows} id={"row-" <> row.id}>{row.name}</li>
      </ul>
      """)
      |> assert_issue()
    end

    test "an id row directly under phx-update=\"stream\" is a stream row" do
      component("", """
      <ul id="rows" phx-update="stream">
        <li :for={row <- @rows} id={"row-" <> row.id}>{row.name}</li>
      </ul>
      """)
      |> refute_issues()
    end

    test "an id row directly under a dynamic phx-update is a stream row" do
      component("", """
      <ul id="rows" phx-update={@mode}>
        <li :for={row <- @rows} id={"row-" <> row.id}>{row.name}</li>
      </ul>
      """)
      |> refute_issues()
    end

    test "a commented-out stream container does not exempt the row" do
      component("", """
      <!-- <ul id="rows" phx-update="stream"> -->
      <ul id="rows">
        <li :for={row <- @rows} id={"row-" <> row.id}>{row.name}</li>
      </ul>
      """)
      |> assert_issue()
    end

    test "an HTML comment holding a stream container opening does not make the real container one" do
      component("", """
      <ul id="rows">
        <!-- <ul phx-update="stream"> -->
        <li :for={row <- @rows} id={"row-" <> row.id}>{row.name}</li>
      </ul>
      """)
      |> assert_issue()
    end

    test "an HTML comment holding a closing tag does not close a stream container" do
      component("", """
      <ul id="rows" phx-update="stream">
        <!-- </ul> -->
        <li :for={row <- @rows} id={"row-" <> row.id}>{row.name}</li>
      </ul>
      """)
      |> refute_issues()
    end

    test "a script body with a less-than sign does not break the container" do
      component("", """
      <ul id="rows" phx-update="stream">
        <script>if (a<b) { go() }</script>
        <li :for={row <- @rows} id={"row-" <> row.id}>{row.name}</li>
      </ul>
      """)
      |> refute_issues()
    end

    test "a stream container that is closed before the row does not exempt it" do
      component("", """
      <ul id="a" phx-update="stream"><li id="x">x</li></ul>
      <ul id="b">
        <li :for={row <- @rows} id={"row-" <> row.id}>{row.name}</li>
      </ul>
      """)
      |> assert_issue()
    end

    test "a slot declared on another component does not exempt this data loop" do
      """
      defmodule Sample do
        use Phoenix.Component

        slot :rows
        def one(assigns), do: ~H"<p>{render_slot(@rows)}</p>"

        attr :rows, :list, required: true
        def two(assigns) do
          ~H\"\"\"
          <li :for={row <- @rows}>{row.name}</li>
          \"\"\"
        end
      end
      """
      |> to_source_file()
      |> run_check(ForWithoutKey)
      |> assert_issue()
    end

    test "a slot declared on the same component (several clauses) still exempts" do
      """
      defmodule Sample do
        use Phoenix.Component

        slot :col
        def two(%{a: 1} = assigns), do: ~H"<p>a</p>"

        def two(assigns) do
          ~H\"\"\"
          <th :for={c <- @col}>{c}</th>
          \"\"\"
        end
      end
      """
      |> to_source_file()
      |> run_check(ForWithoutKey)
      |> refute_issues()
    end

    test "<.error :for over @errors needs attr :errors, :list on the function" do
      heex = "<.error :for={msg <- @errors}>{msg}</.error>"
      component("  attr :errors, :list, default: []", heex) |> refute_issues()
      component("", heex) |> assert_issue()
      component("  attr :errors, :any", heex) |> assert_issue()
    end

    test "the errors exemption is for <.error>, not any component" do
      component("  attr :errors, :list", "<.row :for={msg <- @errors}>{msg}</.row>")
      |> assert_issue()
    end

    test "the errors exemption is for a component call, not a data row" do
      component("  attr :errors, :list", "<li :for={e <- @errors}>{e.text}</li>")
      |> assert_issue()
    end
  end

  describe "marker placement" do
    test "a trailing marker on one :for line does not exempt the next sibling" do
      check("""
      <li :for={a <- @first}>{a}</li> <%!-- for-key-ok: replaced as a whole --%>
      <li :for={b <- @second}>{b}</li>
      """)
      |> assert_issue(fn issue -> assert issue.line_no == 7 end)
    end

    test "a marker on the same line still exempts" do
      check("""
      <li :for={a <- @first}>{a}</li> <%!-- for-key-ok: replaced as a whole --%>
      """)
      |> refute_issues()
    end

    test "static-for is an alias of for-key, with its closed set of reasons" do
      check("""
      <%!-- static-for: slot entries: header cells --%>
      <li :for={a <- @first}>{a}</li>
      """)
      |> refute_issues()

      check("""
      <%!-- static-for: whatever --%>
      <li :for={a <- @first}>{a}</li>
      """)
      |> assert_issue()

      assert PhoenixGuardrails.Credo.Common.marked?(
               [{1, "# static-for: stream: rows"}, {2, "x"}],
               2,
               ["for-key"]
             )
    end
  end

  describe "markup generated by phx.new (core_components table/1 and list/1)" do
    @tag :phx_new
    test "the generated table is accepted without a marker" do
      """
      defmodule Sample.CoreComponents do
        use Phoenix.Component

        attr :id, :string, required: true
        attr :rows, :list, required: true
        attr :row_id, :any, default: nil
        attr :row_click, :any, default: nil
        attr :row_item, :any, default: &Function.identity/1
        slot :col, required: true
        slot :action

        def table(assigns) do
          ~H\"\"\"
          <table class="table table-zebra">
            <thead>
              <tr>
                <th :for={col <- @col}>{col[:label]}</th>
                <th :if={@action != []}>
                  <span class="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody id={@id} phx-update={is_struct(@rows, Phoenix.LiveView.LiveStream) && "stream"}>
              <tr :for={row <- @rows} id={@row_id && @row_id.(row)}>
                <td
                  :for={col <- @col}
                  phx-click={@row_click && @row_click.(row)}
                  class={@row_click && "hover:cursor-pointer"}
                >
                  {render_slot(col, @row_item.(row))}
                </td>
                <td :if={@action != []} class="w-0 font-semibold">
                  <div class="flex gap-4">
                    <%= for action <- @action do %>
                      {render_slot(action, @row_item.(row))}
                    <% end %>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
          \"\"\"
        end
      end
      """
      |> to_source_file()
      |> run_check(ForWithoutKey)
      |> refute_issues()
    end

    test "the generated list is accepted without a marker" do
      """
      defmodule Sample.CoreComponents do
        use Phoenix.Component

        slot :item, required: true

        def list(assigns) do
          ~H\"\"\"
          <ul class="list">
            <li :for={item <- @item} class="list-row">
              <div class="list-col-grow">
                <div class="font-bold">{item.title}</div>
                <div>{render_slot(item)}</div>
              </div>
            </li>
          </ul>
          \"\"\"
        end
      end
      """
      |> to_source_file()
      |> run_check(ForWithoutKey)
      |> refute_issues()
    end

    test "a slot assign is exempt, an undeclared assign of the same shape is not" do
      check(~s|<li :for={item <- @item} class="list-row">{item}</li>|) |> assert_issue()
    end

    test "a row with a DOM id inside a phx-update container is a stream row" do
      check("""
      <tbody id="rows" phx-update="stream">
        <tr :for={row <- @rows} id={"row-" <> row.id}>{row.name}</tr>
      </tbody>
      """)
      |> refute_issues()
    end

    test "a row with a DOM id but no phx-update container is still flagged" do
      check("""
      <tbody id="rows">
        <tr :for={row <- @rows} id={"row-" <> row.id}>{row.name}</tr>
      </tbody>
      """)
      |> assert_issue()
    end
  end
end
