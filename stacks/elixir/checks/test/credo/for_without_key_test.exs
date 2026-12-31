defmodule Buenzli.Credo.ForWithoutKeyTest do
  use Credo.Test.Case

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.ForWithoutKey
  alias Credo.Execution.ExecutionIssues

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

  test "the message asks for a unique row id and warns that a duplicate raises" do
    check(~s|<li :for={item <- @items}>{item.name}</li>|)
    |> assert_issue(fn issue ->
      assert issue.message =~ "a unique row id, never a label or content"
      assert issue.message =~ "a duplicate raises at render"
      assert issue.message =~ "when no unique id exists"
      refute issue.message =~ "stable id"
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

    test "the errors of a form field are messages, whatever tag prints them" do
      for field <- ["@form[:name].errors", "@form[@field].errors ", ~s|@f["a b"].errors|] do
        component("", "<span :for={e <- #{field}}>{e}</span>") |> refute_issues()
      end

      for rows <- ["@form.errors", "@form[:name].rows", "@a[:b].errors.rows"] do
        component("", "<span :for={e <- #{rows}}>{e}</span>") |> assert_issue()
      end
    end

    test "the errors exemption is for a component call, not a data row" do
      component("  attr :errors, :list", "<li :for={e <- @errors}>{e.text}</li>")
      |> assert_issue()
    end
  end

  test "an attr fed a slot with blanks around = is slot-fed" do
    """
    defmodule Sample do
      use Phoenix.Component

      attr :x, :list
      defp helper(assigns), do: ~H"<li :for={e <- @x}>{render_slot(e)}</li>"

      slot :col
      def two(assigns), do: ~H"<.helper x = {@col} />"
    end
    """
    |> to_source_file()
    |> run_check(ForWithoutKey)
    |> refute_issues()
  end

  test "a one-line ~H on its def line reads that function's slots and attrs" do
    """
    defmodule Sample do
      use Phoenix.Component

      slot :col
      def t(assigns), do: ~H"<td :for={c <- @col}>x</td>"

      attr :errors, :list
      def e(assigns), do: ~H"<.error :for={msg <- @errors}>{msg}</.error>"
    end
    """
    |> to_source_file()
    |> run_check(ForWithoutKey)
    |> refute_issues()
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

      assert Common.marked?(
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

  describe "message_components" do
    defp messages(decls, heex, params \\ []) do
      """
      defmodule Sample do
        use Phoenix.Component

      #{decls}
        def input(assigns) do
          ~H\"\"\"
      #{heex}
          \"\"\"
        end
      end
      """
      |> to_source_file()
      |> run_check(ForWithoutKey, params)
    end

    test "the default lists error and errors: another message component is flagged" do
      messages("  attr :errors, :list", "<.error_line :for={msg <- @errors}>{msg}</.error_line>")
      |> assert_issue()
    end

    test "a listed component name is exempt like <.error>" do
      heex = "<.error_line :for={msg <- @errors}>{msg}</.error_line>"

      messages("  attr :errors, :list", heex, message_components: ["error", "error_line"])
      |> refute_issues()

      messages("  attr :errors, :list", heex, message_components: [:error_line])
      |> refute_issues()
    end

    test "the param replaces the default list" do
      messages("  attr :errors, :list", "<.error :for={msg <- @errors}>{msg}</.error>",
        message_components: ["error_line"]
      )
      |> assert_issue()
    end

    test "a listed name keeps the other conditions: attr :errors, :list and a :for over @errors" do
      opts = [message_components: ["error_line"]]

      messages("", "<.error_line :for={msg <- @errors}>{msg}</.error_line>", opts)
      |> assert_issue()

      messages(
        "  attr :errors, :list",
        "<.error_line :for={m <- @warnings}>{m}</.error_line>",
        opts
      )
      |> assert_issue()

      messages(
        "  attr :errors, :list",
        "<.error_lines :for={m <- @errors}>{m}</.error_lines>",
        opts
      )
      |> assert_issue()
    end

    test "a :for over @errors inside the body of a listed component is exempt" do
      source = fn decls ->
        """
        defmodule Sample do
          use Phoenix.Component

        #{decls}
          def errors(assigns) do
            ~H\"\"\"
            <p :for={msg <- @errors} class="error">{msg}</p>
            \"\"\"
          end
        end
        """
        |> to_source_file()
      end

      source.("  attr :errors, :list, default: []") |> run_check(ForWithoutKey) |> refute_issues()

      source.("  attr :errors, :list, default: []")
      |> run_check(ForWithoutKey, message_components: ["error"])
      |> assert_issue()

      source.("  attr :errors, :any") |> run_check(ForWithoutKey) |> assert_issue()

      source.("  attr :errors, :any")
      |> run_check(ForWithoutKey, message_components: ["errors"])
      |> assert_issue()
    end
  end

  describe "slot-fed list attrs" do
    defp table(caller_decls, call, helper \\ "defp", extra \\ "") do
      """
      defmodule Sample do
        use Phoenix.Component
      #{extra}
      #{caller_decls}
        def table(assigns) do
          ~H\"\"\"
          <table>#{call}</table>
          \"\"\"
        end

        attr :col, :list, required: true
        #{helper} header_row(assigns) do
          ~H\"\"\"
          <tr><th :for={col <- @col}>{col.label}</th></tr>
          \"\"\"
        end
      end
      """
      |> to_source_file()
      |> run_check(ForWithoutKey)
    end

    test "a private helper whose list attr every caller feeds from its own slot is exempt" do
      table("  slot :col do\n    attr :label, :string\n  end", "<.header_row col={@col} />")
      |> refute_issues()
    end

    test "a plain call name(assigns) from a function declaring the slot is exempt" do
      table("  slot :col", "{header_row(assigns)}")
      |> refute_issues()
    end

    test "a plain call outside a template from a function declaring the slot is exempt" do
      """
      defmodule Sample do
        use Phoenix.Component

        slot :col
        def table(assigns), do: header_row(assigns)

        attr :col, :list, required: true
        defp header_row(assigns) do
          ~H\"\"\"
          <tr><th :for={col <- @col}>{col.label}</th></tr>
          \"\"\"
        end
      end
      """
      |> to_source_file()
      |> run_check(ForWithoutKey)
      |> refute_issues()
    end

    test "a caller that passes a list attr, not a slot, keeps it flagged" do
      table("  attr :columns, :list", "<.header_row col={@columns} />")
      |> assert_issue()
    end

    test "a caller that passes an expression keeps it flagged" do
      table("  slot :col", "<.header_row col={Enum.reverse(@col)} />")
      |> assert_issue()
    end

    test "a tag call without the attr keeps it flagged" do
      table("  slot :col", "<.header_row />")
      |> assert_issue()
    end

    test "one caller with data among slot callers keeps it flagged" do
      table("  slot :col", "<.header_row col={@col} /><.header_row col={@rows} />")
      |> assert_issue()
    end

    test "a plain call from a function without the slot keeps it flagged" do
      table("  attr :col, :list", "{header_row(assigns)}")
      |> assert_issue()
    end

    test "a public helper may have callers in other files: flagged" do
      table("  slot :col", "<.header_row col={@col} />", "def")
      |> assert_issue()
    end

    test "a capture or a call with another argument keeps it flagged" do
      table("  slot :col", "<.header_row col={@col} />{Enum.map([1], &header_row/1)}")
      |> assert_issue()

      table("  slot :col", "<.header_row col={@col} />{header_row(%{col: [1]})}")
      |> assert_issue()
    end

    test "a block tag use does not cancel a data call next to it" do
      table("  slot :col", "<.header_row col={@col}>x</.header_row>{header_row(%{col: @rows})}")
      |> assert_issue()
    end

    test "a block tag use alone is slot-fed" do
      table("  slot :col", "<.header_row col={@col}>x</.header_row>")
      |> refute_issues()
    end

    test "a caller that rebinds assigns before a plain call keeps it flagged" do
      """
      defmodule Sample do
        use Phoenix.Component

        slot :col
        def table(assigns) do
          assigns = assign(assigns, :col, [%{label: "a"}])
          header_row(assigns)
        end

        attr :col, :list, required: true
        defp header_row(assigns) do
          ~H\"\"\"
          <tr><th :for={col <- @col}>{col.label}</th></tr>
          \"\"\"
        end
      end
      """
      |> to_source_file()
      |> run_check(ForWithoutKey)
      |> assert_issue()
    end

    test "a caller that rebinds assigns in a pattern, a with or a case head keeps it flagged" do
      for rebind <- [
            "{:ok, assigns} = {:ok, assign(assigns, :col, [%{label: \"a\"}])}\n    header_row(assigns)",
            "with {:ok, assigns} <- {:ok, assign(assigns, :col, [%{label: \"a\"}])} do\n      header_row(assigns)\n    end",
            "case assign(assigns, :col, [%{label: \"a\"}]) do\n      assigns -> header_row(assigns)\n    end"
          ] do
        """
        defmodule Sample do
          use Phoenix.Component

          slot :col
          def table(assigns) do
            #{rebind}
          end

          attr :col, :list, required: true
          defp header_row(assigns) do
            ~H\"\"\"
            <tr><th :for={col <- @col}>{col.label}</th></tr>
            \"\"\"
          end
        end
        """
        |> to_source_file()
        |> run_check(ForWithoutKey)
        |> assert_issue()
      end
    end

    test "a cond that reads assigns in its heads is no rebind: exempt" do
      """
      defmodule Sample do
        use Phoenix.Component

        slot :col
        def table(assigns) do
          cond do
            assigns.compact -> header_row(assigns)
            true -> header_row(assigns)
          end
        end

        attr :col, :list, required: true
        defp header_row(assigns) do
          ~H\"\"\"
          <tr><th :for={col <- @col}>{col.label}</th></tr>
          \"\"\"
        end
      end
      """
      |> to_source_file()
      |> run_check(ForWithoutKey)
      |> refute_issues()
    end

    test "a pinned ^assigns in a pattern is no rebind: exempt" do
      """
      defmodule Sample do
        use Phoenix.Component

        slot :col
        def table(assigns) do
          case assigns do
            ^assigns -> header_row(assigns)
          end
        end

        attr :col, :list, required: true
        defp header_row(assigns) do
          ~H\"\"\"
          <tr><th :for={col <- @col}>{col.label}</th></tr>
          \"\"\"
        end
      end
      """
      |> to_source_file()
      |> run_check(ForWithoutKey)
      |> refute_issues()
    end

    test "a helper nobody calls in the file keeps it flagged" do
      table("  slot :col", "<p>none</p>")
      |> assert_issue()
    end

    test "external templates may call the helper: flagged" do
      table("  slot :col", "<.header_row col={@col} />", "defp", "  embed_templates \"x/*\"")
      |> assert_issue()
    end

    test "a LiveView or LiveComponent without render/1 has a colocated template: flagged" do
      for extra <- [
            "  use MyAppWeb, :live_view",
            "  use MyAppWeb, :live_component",
            "  use Phoenix.LiveView",
            "  use Phoenix.LiveComponent"
          ] do
        table("  slot :col", "<.header_row col={@col} />", "defp", extra)
        |> assert_issue()
      end
    end

    test "a LiveView with its own render/1 has no colocated template: exempt" do
      table(
        "  slot :col",
        "<.header_row col={@col} />",
        "defp",
        "  use MyAppWeb, :live_view\n  def render(assigns), do: ~H\"<p/>\""
      )
      |> refute_issues()
    end

    test "a filtered comprehension over the slot-fed attr keeps it flagged" do
      """
      defmodule Sample do
        use Phoenix.Component

        slot :col
        def table(assigns) do
          ~H\"\"\"
          <.header_row col={@col} />
          \"\"\"
        end

        attr :col, :list, required: true
        defp header_row(assigns) do
          ~H\"\"\"
          <th :for={col <- @col, col.visible}>{col.label}</th>
          \"\"\"
        end
      end
      """
      |> to_source_file()
      |> run_check(ForWithoutKey)
      |> assert_issue()
    end
  end

  defp run_source(code, file),
    do: code |> Credo.SourceFile.parse(file) |> run_check(ForWithoutKey)

  test "a one-line ~H is reported on its own line, and the marker above it exempts" do
    code = fn marker ->
      """
      defmodule Sample do
      #{marker}  def list(assigns), do: ~H"<li :for={i <- @items}>x</li>"
      end
      """
    end

    run_source(code.(""), "lib/sample.ex")
    |> assert_issue(fn issue -> assert issue.line_no == 2 end)

    run_source(code.("  # for-key-ok: replaced as a whole\n"), "lib/sample.ex") |> refute_issues()
  end

  test "a .heex file is read, with its line and its markers" do
    run_source("<ul>\n  <li :for={i <- @items}>x</li>\n</ul>\n", "lib/sample.html.heex")
    |> assert_issue(fn issue -> assert issue.line_no == 2 end)

    run_source(
      "<%!-- for-key-ok: replaced as a whole --%>\n<li :for={i <- @items}>x</li>\n",
      "lib/sample.html.heex"
    )
    |> refute_issues()
  end

  test "a :for that is not rendered is not read" do
    check(~s|<!-- <li :for={i <- @items}>x</li> -->|) |> refute_issues()
    check(~s|<%!-- <li :for={i <- @items}>x</li> --%>|) |> refute_issues()

    run_source("<!-- <li :for={i <- @items}>x</li> -->\n", "lib/sample.html.heex")
    |> refute_issues()

    ~S'''
    defmodule Sample do
      @moduledoc """
      <li :for={i <- @items}>x</li>
      """
      # <li :for={i <- @items}>x</li>
    end
    '''
    |> run_source("lib/sample.ex")
    |> refute_issues()
  end

  test "blanks around = are read like the formatted form" do
    check(~s|<li :for = {i <- @items}>x</li>|) |> assert_issue()
    check(~s|<li :for= {i <- @items} :key = {i.id}>x</li>|) |> refute_issues()

    check(~s|<ul phx-update = "stream"><li :for={i <- @items} id = {i.id}>x</li></ul>|)
    |> refute_issues()
  end

  test "a template only a controller renders needs no key, one a live view renders does" do
    html = """
    defmodule MyAppWeb.PageHTML do
      use MyAppWeb, :html

      embed_templates "page_html/*"

      def rows(assigns), do: ~H|<li :for={x <- @xs}>{x}</li>|
    end
    """

    files = [
      to_source_file("defmodule MyAppWeb.PageController do\nend\n", "lib/page_controller.ex"),
      to_source_file(html, "lib/page_html.ex")
    ]

    live =
      to_source_file(
        "defmodule MyAppWeb.PageLive do\n  def render(a), do: MyAppWeb.PageHTML.rows(a)\nend\n",
        "lib/page_live.ex"
      )

    assert [] == run_check(files, ForWithoutKey)
    assert [_] = run_check([live | files], ForWithoutKey)
  end

  describe "what names a controller-only module" do
    @html """
    defmodule MyAppWeb.PageHTML do
      use MyAppWeb, :html

      embed_templates "page_html/*"

      def rows(assigns), do: ~H|<li :for={x <- @xs}>{x}</li>|
    end
    """

    defp page(extra, html_path \\ "lib/page_html.ex") do
      [
        to_source_file("defmodule MyAppWeb.PageController do\nend\n", "lib/page_controller.ex"),
        to_source_file(@html, html_path)
      ] ++ extra
    end

    defp live(heex) do
      to_source_file(
        "defmodule MyAppWeb.PageLive do\n  def render(assigns), do: ~H|#{heex}|\nend\n",
        "lib/page_live.ex"
      )
    end

    for {name, heex} <- [
          tag: "<MyAppWeb.PageHTML.rows xs={@xs} />",
          alias_tag: "<PageHTML.rows xs={@xs} />",
          expression: "{MyAppWeb.PageHTML.rows(assigns)}",
          spread: "<div {MyAppWeb.PageHTML.attrs()}></div>"
        ] do
      test "a ~H of another module: #{name}" do
        assert [_] = run_check(page([live(unquote(heex))]), ForWithoutKey)
      end
    end

    test "a namespace prefix in an expression names no module" do
      assert [] == run_check(page([live("{PageHTML.Rows.all()}")]), ForWithoutKey)
    end

    test "a tag in a comment or plain text names nothing" do
      heex = "<%!-- <PageHTML.rows /> --%><!-- <PageHTML.rows /> --><p>PageHTML</p>"
      assert [] == run_check(page([live(heex)]), ForWithoutKey)
    end

    test "a ~H of a controller names nothing that counts" do
      controller =
        to_source_file(
          "defmodule MyAppWeb.OtherController do\n  def x(assigns), do: ~H|<PageHTML.rows />|\nend\n",
          "lib/other_controller.ex"
        )

      assert [] == run_check(page([controller]), ForWithoutKey)
    end

    @tag :tmp_dir
    test "a .heex file the module does not embed keeps the hit", %{tmp_dir: dir} do
      File.mkdir_p!(Path.join(dir, "web/layouts"))
      File.mkdir_p!(Path.join(dir, "web/page_html"))
      root = to_source_file("defmodule MyAppWeb do\nend\n", Path.join(dir, "web.ex"))
      files = page([root], Path.join(dir, "web/page_html.ex"))

      # the module's own template may name it
      File.write!(Path.join(dir, "web/page_html/show.html.heex"), "<PageHTML.rows xs={@xs} />")
      assert [] == run_check(files, ForWithoutKey)

      layout = Path.join(dir, "web/layouts/app.html.heex")
      File.write!(layout, "<%!-- <PageHTML.rows /> --%>")
      assert [] == run_check(files, ForWithoutKey)

      File.write!(layout, "<MyAppWeb.PageHTML.rows xs={@xs} />")
      assert [_] = run_check(files, ForWithoutKey)

      File.write!(layout, "<%= PageHTML.rows(assigns) %>")
      assert [_] = run_check(files, ForWithoutKey)
    end

    @tag :tmp_dir
    test "glob characters in the project path are read as written", %{tmp_dir: dir} do
      web = Path.join(dir, "w[e]{b}*")
      File.mkdir_p!(Path.join(web, "layouts"))
      files = page([], Path.join(web, "page_html.ex"))
      assert [] == run_check(files, ForWithoutKey)

      File.write!(Path.join(web, "layouts/app.html.heex"), "<PageHTML.rows xs={@xs} />")
      assert [_] = run_check(files, ForWithoutKey)
    end

    test "a .heex file of the run is read from the run" do
      layout =
        Credo.SourceFile.parse("<PageHTML.rows xs={@xs} />", "lib/layouts/app.html.heex")

      assert [_] = run_check(page([layout]), ForWithoutKey)
    end

    test "a nested *HTML module is found beside its controller by full name" do
      html = """
      defmodule MyAppWeb.Admin do
        defmodule PageHTML do
          embed_templates "page_html/*"
        end
      end
      """

      template =
        Credo.SourceFile.parse("<li :for={x <- @xs}>{x}</li>", "lib/page_html/a.html.heex")

      controller = fn name ->
        to_source_file("defmodule #{name} do\nend\n", "lib/admin_controller.ex")
      end

      files = [to_source_file(html, "lib/admin_html.ex"), template]

      assert [] ==
               run_check([controller.("MyAppWeb.Admin.PageController") | files], ForWithoutKey)

      assert [_] = run_check([controller.("MyAppWeb.PageController") | files], ForWithoutKey)
    end

    test "an embed of a nested module is not the outer module's" do
      outer = """
      defmodule MyAppWeb.PageHTML do
        defmodule Mail do
          embed_templates "mail/*"
        end
      end
      """

      template = Credo.SourceFile.parse("<li :for={x <- @xs}>{x}</li>", "lib/mail/a.html.heex")

      files = [
        to_source_file("defmodule MyAppWeb.PageController do\nend\n", "lib/page_controller.ex"),
        to_source_file(outer, "lib/page_html.ex"),
        template
      ]

      assert [_] = run_check(files, ForWithoutKey)
    end

    test "a __MODULE__ alias in the run does not crash" do
      nested =
        to_source_file(
          "defmodule MyAppWeb.A do\n  defmodule __MODULE__.B do\n  end\n\n  alias __MODULE__.C\nend\n",
          "lib/a.ex"
        )

      assert [] == run_check(page([nested]), ForWithoutKey)
    end

    # Credo hands a check the files its `files:` filter passes and keeps the whole run in `exec`
    test "a caller outside the check's files: is seen" do
      caller = live("<PageHTML.rows />")
      [_, html] = passed = page([])
      exec = Credo.Execution.put_source_files(Credo.Execution.build(), [caller | passed])

      :ok = ForWithoutKey.run_on_all_source_files(exec, passed, [])

      assert [_] = ExecutionIssues.get(exec, html)
    end
  end

  describe "the end of a tag" do
    for tag <- [
          ~S|<li class="[&>svg]:size-4" :for={item <- @items} :key={item.id}>|,
          ~S|<li :for={item <- @items} class="[&>svg]:size-4" :key={item.id}>|,
          ~S|<li :for={item <- @items} title='a > b' :key={item.id}>|,
          ~S[<li :for={item <- Enum.map(@items, fn {_, i} -> "}>" <> i end)} :key={item}>],
          ~S|<li class={if @n < 3, do: "a"} :for={item <- @items} :key={item.id}>|
        ] do
      test "a `:key` is found in #{tag}" do
        check(unquote(tag) <> "x</li>") |> refute_issues()
      end
    end

    test "a `:key` of the next tag does not count" do
      check(~s|<li class="[&>svg]:p-1" :for={i <- @items}><.x :key={i.id} /></li>|)
      |> assert_issue()
    end

    test "a stream row below a container whose tag holds a `>` in a string" do
      check("""
      <div class="[&>li]:p-1" phx-update="stream" id="rows">
        <li :for={{id, row} <- @rows} id={id}>{row.name}</li>
      </div>
      """)
      |> refute_issues()
    end
  end
end

defmodule Buenzli.Credo.ForWithoutKeyProjectRootTest do
  # changes the working directory
  use Credo.Test.Case, async: false

  alias Buenzli.Credo.ForWithoutKey

  @tag :tmp_dir
  test "the project root is read flat, so deps/ is left alone", %{tmp_dir: dir} do
    html =
      "defmodule PageHTML do\n  embed_templates \"page_html/*\"\n  def r(assigns), do: ~H|<li :for={x <- @xs}>{x}</li>|\nend\n"

    File.cd!(dir, fn ->
      files = [
        to_source_file("defmodule PageController do\nend\n", "lib/page_controller.ex"),
        to_source_file(html, "lib/page_html.ex"),
        to_source_file("defmodule Sample.MixProject do\nend\n", "mix.exs")
      ]

      File.mkdir_p!("deps/other")
      File.write!("deps/other/a.html.heex", "<PageHTML.r />")
      assert [] == run_check(files, ForWithoutKey)

      File.write!("root.html.heex", "<PageHTML.r />")
      assert [_] = run_check(files, ForWithoutKey)

      # a link that leads nowhere is skipped
      File.rm!("root.html.heex")
      File.ln_s!("gone", "root.html.heex")
      assert [] == run_check(files, ForWithoutKey)
    end)
  end

  describe "a component module only controllers and their views render" do
    @web """
    defmodule AppWeb do
      def view do
        quote do
          use Phoenix.View, root: "lib/app_web/templates", namespace: AppWeb
          alias AppWeb.Router
        end
      end

      def live_view do
        quote do
          use Phoenix.LiveView, layout: {AppWeb.LayoutView, :app}
          unquote(helpers())
        end
      end

      def router do
        quote do
          use Phoenix.Router
        end
      end

      defp helpers do
        quote do
          import AppWeb.Components.Buttons
        end
      end

      defmacro __using__(which) when is_atom(which), do: apply(__MODULE__, which, [])
    end
    """

    @lookup """
    defmodule AppWeb.Components.Lookup do
      def list(assigns), do: ~H|<li :for={x <- @xs}>{x}</li>|
    end
    """

    defp controller_only(extra \\ [], override \\ %{}) do
      %{
        "web.ex" => @web,
        "components/lookup.ex" => @lookup,
        "controllers/admin_controller.ex" => "defmodule AppWeb.AdminController do\nend\n",
        "views/admin_view.ex" =>
          "defmodule AppWeb.AdminView do\n  use AppWeb, :view\n  import AppWeb.Components.Lookup\nend\n",
        "views/layout_view.ex" => "defmodule AppWeb.LayoutView do\n  use AppWeb, :view\nend\n",
        "live/home_live.ex" => home(""),
        "router.ex" =>
          "defmodule AppWeb.Router do\n  use AppWeb, :router\n  live \"/\", AppWeb.HomeLive\n  get \"/a\", AppWeb.AdminController, :index\n  def views, do: AppWeb.AdminView\nend\n"
      }
      |> Map.merge(override)
      |> Map.merge(Map.new(extra))
      |> Enum.reject(fn {_, code} -> is_nil(code) end)
      |> Enum.map(fn {name, code} ->
        path = "lib/app_web/" <> name

        if String.ends_with?(name, ".heex"),
          do: Credo.SourceFile.parse(code, path),
          else: to_source_file(code, path)
      end)
      |> run_check(ForWithoutKey)
    end

    defp home(body),
      do: "defmodule AppWeb.HomeLive do\n  use AppWeb, :live_view\n  #{body}\nend\n"

    test "is not diffed, so it needs no key" do
      assert [] == controller_only()
    end

    for {name, body} <- [
          import: "import AppWeb.Components.Lookup",
          multi_alias: "alias AppWeb.Components.{Lookup}",
          remote_tag: "def render(assigns), do: ~H|<AppWeb.Components.Lookup.list xs={@xs} />|",
          short_tag: "def render(assigns), do: ~H|<Lookup.list xs={@xs} />|",
          expression: "def render(assigns), do: ~H|{Lookup.list(assigns)}|",
          in_a_list: "def render(assigns), do: ~H|<div {[Lookup]}></div>|",
          renders_the_view: "def x(a), do: Phoenix.View.render(AppWeb.AdminView, \"x\", a)"
        ] do
      test "one a LiveView reaches stays reported: #{name}" do
        assert [_] = controller_only([], %{"live/home_live.ex" => home(unquote(body))})
      end
    end

    for {name, files} <- [
          through_another_module: [
            {"live/home_live.ex", "import AppWeb.Components.Wrapper"},
            {"components/wrapper.ex",
             "defmodule AppWeb.Components.Wrapper do\n  import AppWeb.Components.Lookup\nend\n"}
          ],
          quote_of_the_used_module: [
            {"components/buttons.ex",
             "defmodule AppWeb.Components.Buttons do\n  import AppWeb.Components.Lookup\nend\n"}
          ],
          use_without_a_selector: [
            {"live/home_live.ex", "use AppWeb.Shared"},
            {"shared.ex",
             "defmodule AppWeb.Shared do\n  defmacro __using__(_) do\n    quote do: import(AppWeb.Components.Lookup)\n  end\nend\n"}
          ],
          live_component: [
            {"live/x.ex",
             "defmodule AppWeb.X do\n  use Phoenix.LiveComponent\n  import AppWeb.Components.Lookup\nend\n"}
          ],
          live_layout: [
            {"views/layout_view.ex",
             "defmodule AppWeb.LayoutView do\n  use AppWeb, :view\n  import AppWeb.Components.Lookup\nend\n"}
          ],
          layout_of_a_live_session: [
            {"session.ex",
             "defmodule AppWeb.Session do\n  def opts, do: [layout: {AppWeb.BareView, :app}]\nend\n"},
            {"views/bare_view.ex",
             "defmodule AppWeb.BareView do\n  import AppWeb.Components.Lookup\nend\n"}
          ],
          template_of_the_live_layout: [
            {"templates/layout/app.html.heex", "<AppWeb.Components.Lookup.list xs={@xs} />"}
          ],
          colocated_template: [
            {"live/home_live.html.heex", "<AppWeb.Components.Lookup.list xs={@xs} />"}
          ],
          embedded_template: [
            {"live/home_live.ex", "embed_templates \"parts/*\""},
            {"live/parts/a.html.heex", "<AppWeb.Components.Lookup.list xs={@xs} />"}
          ],
          template_of_no_known_module: [
            {"other/a.html.heex", "<AppWeb.Components.Lookup.list xs={@xs} />"}
          ]
        ] do
      test "one a LiveView reaches stays reported: #{name}" do
        files =
          Enum.map(unquote(Macro.escape(files)), fn
            {"live/home_live.ex", body} -> {"live/home_live.ex", home(body)}
            file -> file
          end)

        assert [_] = controller_only(files)
      end
    end

    for {name, {head, use}} <- [
          default_argument: {"def live_view(opts \\\\ [])", "use AppWeb, :live_view"},
          keyword_form: {"def live_view(_opts)", "use AppWeb, live_view: :bare"}
        ] do
      test "a selector with options brings in its own quote only: #{name}" do
        {head, use} = unquote(Macro.escape({head, use}))
        web = String.replace(@web, "def live_view do", head <> " do")

        # no live layout: only a whole-module reading would bring in the view quote
        narrow =
          web
          |> String.replace(", layout: {AppWeb.LayoutView, :app}", "")
          |> String.replace("alias AppWeb.Router\n", "import AppWeb.Components.Lookup\n",
            global: false
          )

        live =
          "defmodule AppWeb.HomeLive do\n  #{use}\n  import AppWeb.Components.Wrapper\nend\n"

        wrapper =
          "defmodule AppWeb.Components.Wrapper do\n  import AppWeb.Components.Lookup\nend\n"

        assert [_] =
                 controller_only([{"components/wrapper.ex", wrapper}], %{
                   "web.ex" => web,
                   "live/home_live.ex" => live
                 })

        assert [] == controller_only([], %{"web.ex" => web, "live/home_live.ex" => live})
        assert [] == controller_only([], %{"web.ex" => narrow, "live/home_live.ex" => live})
      end
    end

    test "a template of a view without a namespace is that view's" do
      assert [] ==
               controller_only([
                 {"views/admin_view.ex", "defmodule AdminView do\n  use AppWeb, :view\nend\n"},
                 {"templates/admin/a.html.heex", "<AppWeb.Components.Lookup.list xs={@xs} />"}
               ])
    end

    test "a use of the whole web module does not make its user a router" do
      live = """
      defmodule AppWeb.HomeLive do
        use Phoenix.LiveView
        use AppWeb
        import AppWeb.Components.Wrapper
      end
      """

      wrapper =
        "defmodule AppWeb.Components.Wrapper do\n  import AppWeb.Components.Lookup\nend\n"

      assert [_] =
               controller_only([{"components/wrapper.ex", wrapper}], %{
                 "live/home_live.ex" => live
               })
    end

    test "a tag in a comment names nothing" do
      live =
        home("def render(a), do: ~H|<%!-- <Lookup.list /> --%><!-- <Lookup.list /> --><p></p>|")

      assert [] == controller_only([], %{"live/home_live.ex" => live})
    end

    for {name, files} <- [
          controller: [
            {"controllers/page_controller.ex",
             "defmodule AppWeb.PageController do\n  import AppWeb.Components.Lookup\nend\n"}
          ],
          html_module: [
            {"controllers/page_html.ex",
             "defmodule AppWeb.PageHTML do\n  import AppWeb.Components.Lookup\nend\n"}
          ],
          colocated_template_of_a_view: [
            {"views/admin_view.html.heex", "<AppWeb.Components.Lookup.list xs={@xs} />"}
          ],
          embedded_template_of_a_view: [
            {"views/admin_view.ex",
             "defmodule AppWeb.AdminView do\n  embed_templates \"parts/*\"\nend\n"},
            {"views/parts/a.html.heex", "<AppWeb.Components.Lookup.list xs={@xs} />"}
          ],
          view_folder_of_two_words: [
            {"views/user_admin_view.ex", "defmodule AppWeb.UserAdminView do\nend\n"},
            {"templates/user_admin/a.html.heex", "<AppWeb.Components.Lookup.list xs={@xs} />"}
          ]
        ] do
      test "dead through a #{name} alone" do
        view = "defmodule AppWeb.AdminView do\nend\n"

        assert [] ==
                 controller_only(
                   unquote(Macro.escape(files))
                   |> with_default("views/admin_view.ex", view)
                 )
      end
    end

    defp with_default(files, name, code),
      do: if(List.keymember?(files, name, 0), do: files, else: [{name, code} | files])

    test "a nested module does not lend the outer one what it is" do
      view = """
      defmodule AppWeb.AdminView do
        use AppWeb, :view
        import AppWeb.Components.Lookup

        defmodule Inner do
          use Phoenix.LiveView
        end
      end
      """

      assert [] == controller_only([], %{"views/admin_view.ex" => view})
    end

    test "a used module's own code counts, whatever its use quotes" do
      shared = """
      defmodule AppWeb.Shared do
        defmacro __using__(_), do: nil
        def x(a), do: AppWeb.Components.Lookup.list(a)
      end
      """

      assert [_] =
               controller_only([{"shared.ex", shared}], %{
                 "live/home_live.ex" => home("use AppWeb.Shared")
               })
    end

    test "a used module is reached itself, with its templates" do
      shared = "defmodule AppWeb.Shared do\n  defmacro __using__(_), do: nil\nend\n"
      template = "<AppWeb.Components.Lookup.list xs={@xs} />"

      assert [_] =
               controller_only([{"shared.ex", shared}, {"shared.html.heex", template}], %{
                 "live/home_live.ex" => home("use AppWeb.Shared")
               })
    end

    test "a quote after a use is no part of the module" do
      live = home("def q, do: quote(do: AppWeb.Components.Lookup)")
      assert [] == controller_only([], %{"live/home_live.ex" => live})
    end

    test "a use or a quoted helper that brings in itself ends" do
      shared = """
      defmodule AppWeb.Shared do
        defmacro __using__(_) do
          quote do: use(AppWeb.Shared)
        end
      end
      """

      web = String.replace(@web, "import AppWeb.Components.Buttons", "unquote(helpers())")

      assert [] ==
               controller_only([{"shared.ex", shared}], %{
                 "web.ex" => web,
                 "live/home_live.ex" => home("use AppWeb.Shared")
               })
    end

    test "a nested *HTML module owns the templates it embeds, under its full name" do
      html = """
      defmodule AppWeb.Admin do
        defmodule PageHTML do
          embed_templates "parts/*"
        end
      end
      """

      assert [] ==
               controller_only([
                 {"controllers/admin_page_controller.ex",
                  "defmodule AppWeb.Admin.PageController do\nend\n"},
                 {"views/page_html.ex", html},
                 {"views/parts/a.html.heex", "<AppWeb.Components.Lookup.list xs={@xs} />"}
               ])
    end

    test "a template of a controller view and a component it names are dead" do
      files = [
        {"views/admin_view.ex", "defmodule AppWeb.AdminView do\n  use AppWeb, :view\nend\n"},
        {"templates/admin/index.html.heex", "<AppWeb.Components.Lookup.list xs={@xs} />"}
      ]

      assert [] == controller_only(files)
    end

    for {name, body} <- [
          router: "alias AppWeb.Router",
          controller: "alias AppWeb.AdminController",
          namesake: "alias App.Accounts.Lookup\n  def x, do: Lookup.get()"
        ] do
      test "a LiveView reaches nothing through a #{name}" do
        controller =
          "defmodule AppWeb.AdminController do\n  def v, do: AppWeb.AdminView\nend\n"

        assert [] ==
                 controller_only([], %{
                   "live/home_live.ex" => home(unquote(body)),
                   "controllers/admin_controller.ex" => controller
                 })
      end
    end

    test "no controller, no LiveView or no renderer at all: nothing is known" do
      assert [_] = controller_only([], %{"controllers/admin_controller.ex" => nil})
      assert [_] = controller_only([], %{"live/home_live.ex" => nil})

      assert [_] =
               controller_only([], %{
                 "views/admin_view.ex" => "defmodule AppWeb.AdminView do\nend\n",
                 "router.ex" => nil
               })
    end

    test "a file that also holds a module no controller reaches stays reported" do
      both = @lookup <> "defmodule AppWeb.Components.Other do\nend\n"

      assert [_] = controller_only([], %{"components/lookup.ex" => both})
    end
  end
end
