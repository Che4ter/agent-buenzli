---
paths:
  - "lib/my_app/**"
---
<!-- stacks/elixir/rules/security.md · loads on context code · Paths use `my_app` as a placeholder; rewrite it to the app name when copying (see `stacks/elixir/rules/README.md`). -->

# Security: contexts and data

## Authorization

- **SEC-01** Web code reaches data only through context functions that take the caller's scope (`current_scope`) first; never `Repo` in web code. Contexts own authorization, transactions, lock order and audit records; they are not thin wrappers around `Repo`. *(check: the `boundary` compiler for "never `Repo` in web code", where the project took step 10 of the adopt skill; review: does web code call `Repo`, or a context function without the scope?)*
- **SEC-02** Every load by id and every write is authorized in the context through the scope (`fetch_x(scope, id)`); "forbidden" and "not found" return the same result, so an id's existence is not confirmed. *prevents* IDOR.
- **SEC-03** A hidden or disabled control is not authorization: every write the UI can hide is refused by the context too.

## Secrets in memory

- **SEC-04** A struct holding key material or secret bytes gets `@derive {Inspect, only: [...]}` or a custom `Inspect`; a GenServer holding secrets implements `format_status/1`; pass secrets as zero-arity closures where you can.
- **SEC-05** A function that receives secrets and may raise prunes its arguments with `Plug.Crypto.prune_args_from_stacktrace/1` when re-raising.
- **SEC-06** A process that holds unwrapped key material sets `Process.flag(:sensitive, true)` and stays short-lived and minimal.

## Crypto and tokens

- **SEC-07** Generate secrets and tokens with `:crypto.strong_rand_bytes/1` (at least 32 bytes for a bearer token); `:rand` and `Enum.random` only for non-secret values.
- **SEC-08** Use high-level primitives: `Phoenix.Token`/`Plug.Crypto` with `max_age`, an AEAD with unique nonces, `:public_key.sign`/`verify`. Never hand-roll MAC-then-encrypt or reuse a nonce. On Ecto >= 3.15 a field encrypted at rest uses the built-in `Ecto.Encrypted` type (AEAD from `:crypto`) and, where the encrypted value must be looked up, `Ecto.HMAC`, before a library.
- **SEC-09** Store a lookup token as its hash when the row outlives the request; keep bearer tokens out of job args and other persisted payloads, or bound them by TTL and delete them on use.
- **SEC-12** A credential stored for a target (an API key for a base URL, a password for a host) is sent only to the target it was stored for; changing the target clears the credential or asks for it again. *prevents* a stored key sent to a host someone typed in later. *(test: change the base URL; the next request carries no key)*

## Inputs and exports

- **SEC-10** Bound every input before work: body length, frame and upload size, list and page sizes, id parsing, free-text search length (INPUT-01..04 assume this bound). *(review: which input on this path has no upper bound?)*
- **SEC-11** Neutralise spreadsheet formulas in CSV exports: a cell starting with `=`, `+`, `-`, `@`, tab or CR gets a leading `'`, through one export helper. *(test per export)*
