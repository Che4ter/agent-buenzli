defmodule Buenzli.Credo.Common.TemplateUseTest do
  use ExUnit.Case, async: true

  alias Buenzli.Credo.Common.TemplateUse

  @moduletag :tmp_dir

  @live "defmodule AppWeb.PageLive do\n  use AppWeb, :live_view\nend\n"

  # Writes `files` (name => text; a name alone is an empty template) and returns the names of the
  # templates `fun` answers for.
  defp asked(dir, files, fun) do
    for file <- files do
      {name, text} = if is_tuple(file), do: file, else: {file, ""}
      path = Path.join(dir, name)
      File.mkdir_p!(Path.dirname(path))
      File.write!(path, text)
    end

    dir
    |> Path.join("**/*.heex")
    |> Path.wildcard()
    |> fun.(dir)
    |> Enum.map(&Path.relative_to(&1, dir))
  end

  defp live(dir, files), do: asked(dir, files, &TemplateUse.live/2)
  defp not_mail(dir, files), do: asked(dir, files, &TemplateUse.not_mail/2)

  describe "live/2, colocated" do
    test "beside its LiveView or LiveComponent, by the name of the module", %{tmp_dir: dir} do
      files = [
        {"lib/web/live/page_live.ex", @live},
        {"lib/web/live/any_name.ex",
         "defmodule AppWeb.RowComponent do\n  use Phoenix.LiveComponent\nend\n"},
        {"lib/web/live/ctx.ex",
         "defmodule AppWeb.CtxLive do\n  use AppWeb, live_view: :no_context\nend\n"},
        "lib/web/live/page_live.html.heex",
        "lib/web/live/row_component.html.heex",
        "lib/web/live/ctx_live.html.heex",
        "lib/web/live/any_name.html.heex",
        "lib/web/other/page_live.html.heex"
      ]

      assert live(dir, files) == [
               "lib/web/live/ctx_live.html.heex",
               "lib/web/live/page_live.html.heex",
               "lib/web/live/row_component.html.heex"
             ]
    end

    test "beside a module that is no LiveView", %{tmp_dir: dir} do
      files = [
        {"lib/web/page.ex", "defmodule AppWeb.Page do\n  use AppWeb, :html\nend\n"},
        "lib/web/page.html.heex"
      ]

      assert live(dir, files) == []
    end
  end

  describe "live/2, live layout" do
    @layouts ~s|defmodule AppWeb.Layouts do\n  use AppWeb, :html\n  embed_templates "layouts/*"\nend\n|
    @templates ["lib/web/layouts/app.html.heex", "lib/web/layouts/root.html.heex"]
    @app ["lib/web/layouts/app.html.heex"]

    for {name, code} <- [
          {"use Phoenix.LiveView in a quote",
           """
           defmodule AppWeb do
             def live_view do
               quote do
                 use Phoenix.LiveView, layout: {AppWeb.Layouts, :app}
               end
             end
           end
           """},
          {"use Phoenix.LiveView of one module",
           "defmodule AppWeb.ALive do\n  alias AppWeb.Layouts\n  use Phoenix.LiveView, layout: {Layouts, :app}\nend\n"},
          {"live_session",
           """
           defmodule AppWeb.Router do
             scope "/" do
               live_session :admin, root_layout: {AppWeb.Layouts, :root}, layout: {AppWeb.Layouts, :app} do
                 live "/", PageLive
               end
             end
           end
           """},
          {"on_mount",
           "defmodule AppWeb.Hook do\n  def on_mount(_, _, _, socket), do: {:cont, socket, layout: {AppWeb.Layouts, :app}}\nend\n"},
          {"mount",
           ~s|defmodule AppWeb.BLive do\n  def mount(_, _, s) do\n    {:ok, s, temporary_assigns: [], layout: {AppWeb.Layouts, "app.html"}}\n  end\nend\n|}
        ] do
      test "named by #{name}", %{tmp_dir: dir} do
        files = [{"lib/web/layouts.ex", @layouts}, {"lib/web/caller.ex", unquote(code)}]
        assert live(dir, files ++ @templates) == @app
      end
    end

    for {name, code} <- [
          {"a controller",
           "defmodule AppWeb.PageController do\n  def show(conn, _), do: render(conn, :show, layout: {AppWeb.Layouts, :app})\nend\n"},
          {"a plug",
           "defmodule AppWeb.Plug do\n  def call(conn, _), do: render(conn, :x, layout: {AppWeb.Layouts, :app})\nend\n"},
          {"a mail module",
           "defmodule App.Mail do\n  use Phoenix.Swoosh, view: AppWeb.MailView, layout: {AppWeb.Layouts, :app}\nend\n"},
          {"a router's plug",
           "defmodule AppWeb.Router do\n  plug :put_root_layout, html: {AppWeb.Layouts, :app}\nend\n"},
          {"layout: false",
           "defmodule AppWeb.CLive do\n  use Phoenix.LiveView, layout: false\nend\n"},
          {"root_layout: only",
           "defmodule AppWeb.Router do\n  live_session :a, root_layout: {AppWeb.Layouts, :app} do\n  end\nend\n"}
        ] do
      test "not by #{name}", %{tmp_dir: dir} do
        files = [{"lib/web/layouts.ex", @layouts}, {"lib/web/caller.ex", unquote(code)}]
        assert live(dir, files ++ @templates) == []
      end
    end

    test "of a Phoenix.View, by its folder", %{tmp_dir: dir} do
      files = [
        {"lib/web.ex",
         "defmodule AppWeb do\n  def live_view do\n    quote do\n      use Phoenix.LiveView, layout: {AppWeb.LayoutView, :app}\n    end\n  end\nend\n"},
        {"lib/web/views/layout_view.ex",
         "defmodule AppWeb.LayoutView do\n  use AppWeb, :view\nend\n"},
        "lib/web/templates/layout/app.html.heex",
        "lib/web/templates/layout/root.html.heex",
        "lib/web/templates/page/app.html.heex"
      ]

      assert live(dir, files) == ["lib/web/templates/layout/app.html.heex"]
    end
  end

  describe "live/2, embedded" do
    test "by a LiveView, not by a component module", %{tmp_dir: dir} do
      files = [
        {"lib/web/page_live.ex",
         ~s|defmodule AppWeb.PageLive do\n  use AppWeb, :live_view\n  embed_templates "parts/*"\nend\n|},
        {"lib/web/kit.ex",
         ~s|defmodule AppWeb.Kit do\n  use AppWeb, :html\n  embed_templates "kit/*"\nend\n|},
        "lib/web/parts/row.html.heex",
        "lib/web/kit/row.html.heex"
      ]

      assert live(dir, files) == ["lib/web/parts/row.html.heex"]
    end
  end

  describe "not_mail/2" do
    test "leaves out the templates of the view a mail module names", %{tmp_dir: dir} do
      for {mail, n} <-
            Enum.with_index([
              "use Phoenix.Swoosh, view: AppWeb.EmailView",
              "use Phoenix.Swoosh\n  def a(e), do: put_view(e, AppWeb.EmailView)",
              ~s|import Bamboo.Email\n  def a(x), do: Phoenix.View.render_to_string(AppWeb.EmailView, "a.html", x)|,
              "import Swoosh.Email\n  def a(x), do: Phoenix.Template.render_to_string(AppWeb.EmailView, \"a\", \"html\", x)"
            ]) do
        root = Path.join(dir, "#{n}")

        files = [
          {"lib/mail.ex", "defmodule App.Mail do\n  #{mail}\nend\n"},
          {"lib/web/c.ex",
           "defmodule AppWeb.C do\n  def a(c), do: put_view(c, AppWeb.EmailView)\nend\n"},
          "lib/web/templates/email/a.html.heex",
          "lib/web/templates/settings/email/a.html.heex",
          "lib/web/templates/page/email.html.heex"
        ]

        assert not_mail(root, files) ==
                 [
                   "lib/web/templates/page/email.html.heex",
                   "lib/web/templates/settings/email/a.html.heex"
                 ],
               mail
      end
    end

    test "leaves out the layout a mail module names, not the others of its view", %{tmp_dir: dir} do
      for {mail, n} <-
            Enum.with_index([
              "use Phoenix.Swoosh, view: AppWeb.MailView, layout: {AppWeb.LayoutView, :email}",
              "use Phoenix.Swoosh\n  def a(e), do: put_layout(e, {AppWeb.LayoutView, :email})",
              ~s|use Bamboo.Phoenix, view: AppWeb.MailView\n  def a(e), do: put_html_layout(e, {AppWeb.LayoutView, "email.html"})|
            ]) do
        files = [
          {"lib/mail.ex", "defmodule App.Mail do\n  #{mail}\nend\n"},
          "lib/web/templates/layout/email.html.heex",
          "lib/web/templates/layout/app.html.heex"
        ]

        assert not_mail(Path.join(dir, "#{n}"), files) ==
                 ["lib/web/templates/layout/app.html.heex"],
               mail
      end
    end

    test "leaves out what a mail module embeds or keeps in its template folder", %{tmp_dir: dir} do
      files = [
        {"lib/app/embeds.ex",
         ~s|defmodule App.Embeds do\n  import Swoosh.Email\n  embed_templates "mails/*"\nend\n|},
        {"lib/app/rooted.ex",
         ~s|defmodule App.Rooted do\n  use Phoenix.Swoosh, template_root: "lib/app/templates", template_path: "welcome"\nend\n|},
        "lib/app/mails/a.html.heex",
        "lib/app/templates/welcome/a.html.heex",
        "lib/app/templates/page/a.html.heex"
      ]

      assert not_mail(dir, files) == ["lib/app/templates/page/a.html.heex"]
    end

    test "a template_root without a path is the folder of the module's name", %{tmp_dir: dir} do
      files = [
        {"lib/app/user_notifier.ex",
         ~s|defmodule App.UserNotifier do\n  use Phoenix.Swoosh, template_root: "lib/web/templates"\nend\n|},
        {"lib/app/deep.ex",
         ~s|defmodule App.Mail.OrderView do\n  use Phoenix.Swoosh, template_root: "lib/web/templates"\nend\n|},
        "lib/web/templates/user_notifier/welcome.html.heex",
        "lib/web/templates/mail/order/sent.html.heex",
        "lib/web/templates/page/index.html.heex"
      ]

      assert not_mail(dir, files) == ["lib/web/templates/page/index.html.heex"]

      named =
        ~s|defmodule App.Mail.Note do\n  use Phoenix.Swoosh, template_root: "lib/web/templates", template_namespace: App.Mail\nend\n|

      assert not_mail(Path.join(dir, "named"), [
               {"lib/note.ex", named},
               "lib/web/templates/note/a.html.heex",
               "lib/web/templates/mail/note/a.html.heex"
             ]) == ["lib/web/templates/mail/note/a.html.heex"]
    end

    test "leaves out a template whose function a mail module calls", %{tmp_dir: dir} do
      html = fn name, folder ->
        {"lib/web/#{folder}.ex",
         ~s|defmodule AppWeb.#{name} do\n  use AppWeb, :html\n  embed_templates "#{folder}/*"\nend\n|}
      end

      mail = """
      defmodule App.Notifier do
        import Swoosh.Email
        alias AppWeb.Layouts

        def welcome(user) do
          new() |> html_body(AppWeb.EmailHTML.welcome(%{user: user}) |> Phoenix.HTML.Safe.to_iodata())
        end

        def wrap(assigns), do: ~H"<Layouts.email>x</Layouts.email>"
      end
      """

      files = [
        {"lib/notifier.ex", mail},
        html.("EmailHTML", "emails"),
        html.("Layouts", "layouts"),
        "lib/web/emails/welcome.html.heex",
        "lib/web/layouts/app.html.heex",
        "lib/web/layouts/email.html.heex"
      ]

      assert not_mail(dir, files) == ["lib/web/layouts/app.html.heex"]
    end

    test "leaves out a template whose function a mail module pipes into, imports or names", %{
      tmp_dir: dir
    } do
      html =
        ~s|defmodule AppWeb.EmailHTML do\n  use AppWeb, :html\n  embed_templates "emails/*"\nend\n|

      for {mail, n} <-
            Enum.with_index([
              "def a(u), do: %{user: u} |> AppWeb.EmailHTML.welcome() |> render()",
              "import AppWeb.EmailHTML\n  def a(u), do: render(welcome(%{user: u}))",
              "import AppWeb.EmailHTML\n  def a(u), do: %{user: u} |> welcome() |> render()",
              ~s|import AppWeb.EmailHTML\n  def a(assigns), do: ~H"<.welcome user={@user} />"|,
              "def a(u), do: render(&AppWeb.EmailHTML.welcome/1, u)"
            ]) do
        files = [
          {"lib/notifier.ex",
           "defmodule App.Notifier do\n  import Swoosh.Email\n  #{mail}\nend\n"},
          {"lib/web/email_html.ex", html},
          "lib/web/emails/other.html.heex",
          "lib/web/emails/welcome.html.heex"
        ]

        assert not_mail(Path.join(dir, "#{n}"), files) == ["lib/web/emails/other.html.heex"], mail
      end
    end

    test "a quote that imports a mail library makes no mail module of the module around it", %{
      tmp_dir: dir
    } do
      web = """
      defmodule AppWeb do
        def live_view do
          quote do
            use Phoenix.LiveView, layout: {AppWeb.Layouts, :app}
          end
        end

        def email do
          quote do
            use Phoenix.Swoosh, view: AppWeb.EmailView, layout: {AppWeb.Layouts, :email}
          end
        end

        def text, do: quote(do: import(Swoosh.Email))
      end
      """

      files = [
        {"lib/web.ex", web},
        {"lib/web/layouts.ex",
         ~s|defmodule AppWeb.Layouts do\n  use AppWeb, :html\n  embed_templates "layouts/*"\nend\n|},
        "lib/web/layouts/app.html.heex",
        "lib/web/layouts/email.html.heex",
        "lib/web/templates/email/a.html.heex"
      ]

      assert not_mail(dir, files) == ["lib/web/layouts/app.html.heex"]
      assert live(dir, []) == ["lib/web/layouts/app.html.heex"]
    end

    test "a module that only names a mail library is no mail module", %{tmp_dir: dir} do
      files = [
        {"lib/web/router.ex",
         "defmodule AppWeb.Router do\n  forward \"/sent\", Bamboo.SentEmailViewerPlug\n  plug :put_root_layout, {AppWeb.LayoutView, :app}\nend\n"},
        "lib/web/templates/layout/app.html.heex"
      ]

      assert not_mail(dir, files) == ["lib/web/templates/layout/app.html.heex"]
    end
  end

  describe "embed_templates" do
    test "** reaches every level, also none", %{tmp_dir: dir} do
      files = [
        {"lib/app/mail.ex",
         ~s|defmodule App.Mail do\n  import Swoosh.Email\n  embed_templates "{mails,note[a-s]}/**/*"\nend\n|},
        "lib/app/mails/a.html.heex",
        "lib/app/mails/b/a.html.heex",
        "lib/app/notes/b/c/a.html.heex",
        "lib/app/other/a.html.heex"
      ]

      assert not_mail(dir, files) == ["lib/app/other/a.html.heex"]
    end

    test "with options that are no literal list proves nothing and raises nothing", %{
      tmp_dir: dir
    } do
      for {opts, n} <- Enum.with_index(["@opts", "opts()", "unquote(o)", "[:a | @opts]", "[:a]"]) do
        files = [
          {"lib/a_live.ex",
           ~s|defmodule App.ALive do\n  use App, :live_view\n  import Swoosh.Email\n  embed_templates "x/*", #{opts}\nend\n|},
          "lib/x/a.html.heex"
        ]

        root = Path.join(dir, "#{n}")
        assert live(root, files) == [], opts
        assert not_mail(root, []) == ["lib/x/a.html.heex"], opts
      end
    end
  end

  describe "where it looks" do
    test "an umbrella's apps, from its root and from one app", %{tmp_dir: dir} do
      files = [
        {"apps/core/lib/mail.ex",
         "defmodule Core.Mail do\n  use Phoenix.Swoosh, view: Web.EmailView\nend\n"},
        {"apps/web/lib/a_live.ex", "defmodule Web.ALive do\n  use Web, :live_view\nend\n"},
        "apps/web/lib/a_live.html.heex",
        "apps/web/lib/templates/email/a.html.heex"
      ]

      assert not_mail(dir, files) == ["apps/web/lib/a_live.html.heex"]
      assert live(dir, files) == ["apps/web/lib/a_live.html.heex"]

      app = Path.join(dir, "apps/web")
      assert not_mail(app, []) == ["lib/a_live.html.heex"]
    end

    test "a file it cannot read, parse or decode proves nothing and raises nothing", %{
      tmp_dir: dir
    } do
      files = [
        {"lib/page_live.ex", @live},
        {"lib/broken.ex", "defmodule Swoosh do\n  layout: {"},
        {"lib/bytes.ex", <<"# Swoosh live_view ", 0xFF>>},
        "lib/page_live.html.heex"
      ]

      File.mkdir_p!(Path.join(dir, "lib/folder.ex"))
      File.ln_s!("gone", Path.join(dir, "lib/link.ex"))
      assert live(dir, files) == ["lib/page_live.html.heex"]
      assert not_mail(dir, []) == ["lib/page_live.html.heex"]
    end

    test "glob characters in the project's path", %{tmp_dir: dir} do
      root = Path.join(dir, "a[b]{c}")

      File.mkdir_p!(Path.join(root, "lib"))
      File.write!(Path.join(root, "lib/page_live.ex"), @live)
      path = Path.join(root, "lib/page_live.html.heex")
      assert TemplateUse.live([path], root) == [path]
    end
  end
end
