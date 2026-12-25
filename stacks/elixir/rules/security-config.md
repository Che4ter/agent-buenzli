---
paths:
  - "config/**"
  - "rel/**"
  - "mix.exs"
  - "lib/my_app_web/endpoint.ex"
  - "lib/my_app_web/router.ex"
---
<!-- stacks/elixir/rules/security-config.md · loads on config, release, mix.exs, endpoint, router · Paths use `my_app` as a placeholder; rewrite it to the app name when copying (see `stacks/elixir/rules/README.md`). -->

# Security: config, release, supply chain

## HTTP and sessions

- **CFG-01** Session cookie: `same_site: "Lax"` set explicitly, `encryption_salt` set (the cookie is otherwise only signed), `http_only` left at its default; `secure` follows the scheme `force_ssl` sees. *(config test)*
- **CFG-02** A custom `content-security-policy` given to `put_secure_browser_headers/2` replaces Phoenix's default: re-add `base-uri 'self'` and `frame-ancestors`, and add `object-src 'none'` and `form-action 'self'`. Phoenix 1.8 sends no `x-frame-options`. *(config test)*
- **CFG-03** Prod sets `force_ssl` with HSTS; `rewrite_on: [:x_forwarded_proto]` only behind a proxy that overwrites the header, recorded in the operations doc.
- **CFG-04** Outbound TLS verifies peers: never `verify: :verify_none`; a raw `:ssl`/`:httpc` call sets `verify: :verify_peer`, `cacerts: :public_key.cacerts_get()` and a hostname check. *(check: ForbiddenCall)*
- **CFG-05** No CORS by default; if needed, exact origins, never `*` with credentials or a regex.
- **CFG-06** `:filter_parameters` matches every secret param name, and each new secret field is added to it. *(config test against `redact: true` fields and password inputs)*
- **CFG-07** Prod has `debug_errors: false`; `show_sensitive_data_on_connection_error` is dev-only; dashboards, mailbox previews, dev MCP servers and component galleries compile only under dev flags. *(config test)*
- **CFG-08** Set `Plug.Parsers` `:length` explicitly and, for multipart from Plug 1.21, also `:file_length` (`:length` then limits only the parts kept in memory and `:file_length` the uploaded files; `:length` alone warns, which fails a prod compile with `--warnings-as-errors`; before 1.21 `:length` limits both), and `max_frame_size` on every socket, `/live` included (the default is unlimited). *(config test)*

## Secrets and release

- **CFG-09** Secrets are read at runtime (`config/runtime.exs`, the environment, a secret store), never in compiled config or the repository; `SECRET_KEY_BASE` is at least 64 bytes.
- **CFG-10** A release runs with distribution off unless clustering is configured (`RELEASE_DISTRIBUTION=none`); when clustering, bind EPMD and the distribution listener to the cluster network and use TLS distribution.
- **CFG-11** Inject `RELEASE_COOKIE` at deploy time from the secret store, never the build-time cookie baked into an image.
- **CFG-12** Crash dumps go to a root-only path with a chosen `ERL_CRASH_DUMP_SECONDS`; OS core dumps are off in the service unit.
- **CFG-13** Run a maintained OTP, include only the needed OTP apps in the release, restrict remote console and `rpc` to operators, and expose no eval endpoint in prod.
- **CFG-14** When colocated hooks are used, the release build compiles before bundling assets (the hook files are written at compile time). *(test on the alias order)*

## Supply chain

- **CFG-15** `(policy)` No new dependency (cache, scheduler or otherwise) without a recorded decision; review every new or bumped dependency's diff with `mix hex.package diff <package> <old>..<new>`; keep `mix.lock` committed.
- **CFG-16** The static checks run `mix deps.audit`, `mix hex.audit`, Sobelow and an `npm audit --omit=dev` for the assets.
- **CFG-17** Pin downloaded tool binaries by checksum.
- **CFG-18** Expose `:erlang.system_info(:atom_count)` against `:atom_limit` as a telemetry metric.
