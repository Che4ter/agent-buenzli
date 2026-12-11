defmodule Buenzli.Credo.ForWithoutKeyTest do
  use Credo.Test.Case

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.ForWithoutKey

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
end
