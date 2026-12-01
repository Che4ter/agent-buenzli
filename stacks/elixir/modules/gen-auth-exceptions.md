---
paths:
  - "lib/my_app_web/user_auth.ex"
  - "lib/my_app_web/live/user_live/**"
  # Phoenix 1.8 phx.gen.auth: user_session_controller.ex (sign-in POST, sign-out; LV-25 redirects),
  # plus the registration/settings controllers and their html modules without --live
  - "lib/my_app_web/controllers/user_*"
  - "lib/my_app_web/controllers/user_*/**"
  - "lib/my_app/accounts/**"
  - "lib/my_app/accounts.ex"
---
<!-- stacks/elixir/modules/gen-auth-exceptions.md · generated auth code (opt-in) · Paths use `my_app` as a placeholder; rewrite it to the app name when copying (see `stacks/elixir/rules/README.md`). -->

# Generated authentication code

**Use when:** the project kept the code that `mix phx.gen.auth` generated (session, tokens, sign-in LiveViews) and wants to merge upstream generator changes. Skip it when the auth code was rewritten, or when the project has no generated auth.

Code that `mix phx.gen.auth` generated stays close to the generator, so upstream fixes can be merged. These exceptions apply to generated code only.

- **AUTHGEN-01** The checks' allow-lists name generated files per rule (FP-03 catch-all `else`, LV-17 `temporary_assigns` on a generated form, LV-25 `redirect` between the sign-in session and the app), with the generator version; nothing else is allow-listed.
- **AUTHGEN-02** An edit that moves generated code away from the generator's shape loses the exception: the edited function then follows the core rules.
- **AUTHGEN-03** Keep the generator's safety mechanics on every edit: session renewal and CSRF token deletion at sign-in (WEB-07), `:live_socket_id` and the disconnect broadcast (WEB-09), hashed email tokens and `redact` on token fields (SEC-09, ECTO-05), return-to stored from the request path only (UNSAFE-12).
- **AUTHGEN-04** Re-run the generator's diff (`mix phx.gen.auth` into a scratch app of the locked Phoenix version) when bumping Phoenix, and port the security-relevant changes.
