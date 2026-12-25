# modules

Opt-in rule files. A project lists the modules it takes and copies those into `.claude/rules/` like the stack's `rules/` files, with `mix buenzli.rules_sync` (the `[[elixir.files]]` entries of `buenzli.toml` list them; hand copy: `../rules/README.md`). Each file opens with a **Use when** paragraph: read it to decide. House overlays live in the project.

| File | Loads on (`paths:`) | Take when |
|---|---|---|
| `oban.md` | `lib/**/workers/**` (add `:oban_workers` to its `paths` in `buenzli.toml` for worker files elsewhere: `rules_sync` finds them by `use Oban.Worker` or `use Oban.Pro.Worker`, also in an umbrella's `apps/*/lib/`; a list with only `:oban_workers` stops the task while there is no worker), `config/config.exs`, `test/**/workers/**`, `config/test.exs` | the project runs Oban |
| `pubsub-ping-reread.md` | `lib/**` | PubSub data is scoped per viewer; take exactly one pubsub payload module |
| `pubsub-payload.md` | `lib/**` | every subscriber of a topic may see the same small payload; alternative to the previous one; broadcast handlers do no read here (PAY-04), while ping-reread requires the re-read (PING-01) |
| `i18n.md` | `lib/my_app_web/**`, `lib/my_app/**`, `priv/gettext/**` | Gettext in use |
| `gen-auth-exceptions.md` | `lib/my_app_web/user_auth.ex`, `lib/my_app_web/live/user_live/**`, `lib/my_app_web/controllers/user_*`, `lib/my_app_web/controllers/user_*/**`, `lib/my_app/accounts/**`, `lib/my_app/accounts.ex` (generator-default auth paths) | the project kept `mix phx.gen.auth` code |
| `accessibility.md` | `lib/my_app_web/**`, `assets/css/**`, `assets/js/**` | a browser UI for real users |
