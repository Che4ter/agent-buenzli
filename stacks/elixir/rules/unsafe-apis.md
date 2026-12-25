---
paths:
  - "lib/**"
  - "priv/repo/**"
  - "test/support/**"
---
<!-- stacks/elixir/rules/unsafe-apis.md · loads on lib/**, priv/repo/**, test/support/** -->

# Unsafe APIs and markers

`(policy)`: a project decision, not an official doc; a project overlay may differ. Every other rule follows from the cited official docs.

## The rule

- **UNSAFE-01** `(policy)` Do not use an unsafe pattern or function unless there is no other way. Every remaining site carries `# unsafe-ok: <category>: <reason>` naming why the safe API cannot do it. The check's baseline only falls. *(check: UnsafeApi)*
- **UNSAFE-19** Sobelow stays on; each `# sobelow_skip [...]` line also carries the matching `unsafe-ok` marker, because the skip says only *that* a site is exempt, the marker says *why*. *(check: UnsafeApi)*

## Markers

- **UNSAFE-02** One marker grammar, one shared parser:
  - security family: `# unsafe-ok: <category>: <reason>`, categories below;
  - code-quality family: `# <check>-ok: <reason>` (for example `nav-ok`, `init-io-ok`, `infinity-ok`, `ets-ok`, `pterm-ok`, `task-loss-ok`); each check names its kind and may accept aliases;
  - boundary family: `# rescue-ok: <boundary>: <reason>` (FP-05): two slots, the boundary (parser, NIF or job) and the reason.

  A marker sits at the end of the flagged line or anywhere in the contiguous comment block directly above it; inside a multi-line element that `mix format` keeps no comment in (a multi-line keyword value, an `and` chain), above that element, where the formatter moves it. For `unsafe-ok` (check `UnsafeApi`) a multi-line call of a configured table row also takes the marker above any of its own lines, from the call's line to its closing paren, and a binding whose pipeline starts on the next line (`x =` then `|>` stages) takes the marker above the binding line for a table or detector site on the pipeline's own stage lines (not one inside the body of an `fn` in a stage); the other families do not. A marker without a reason does not exempt. A baseline entry is keyed by file and function with a count per key; a stale entry fails like a new site. *(parser: shared checks library)*

## Categories (one name each)

| Category | Covers |
|---|---|
| `sql` | raw SQL: `Repo.query*`, `Ecto.Adapters.SQL.query*`/`stream`, `execute/1` outside migrations, `fragment/1`, `identifier/1`, `constant/1` |
| `atom` | an atom built at runtime: `String.to_atom`, `List.to_atom`, `String.to_unsafe_atom`, `List.to_unsafe_atom` (Elixir 1.21+), `:erlang.binary_to_atom`, `Module.concat` on data, interpolated atoms, an unguarded `String.to_existing_atom` |
| `term` | deserialising untrusted bytes: `:erlang.binary_to_term`, `:file.consult`, JSON decode with atom keys |
| `eval` | runtime code: `Code.eval_*`, `Code.compile_string`, `EEx.eval_*`, `:file.eval`/`script`, `apply/3` with a module or function from data |
| `cmd` | external programs: `System.cmd`, `MuonTrap.cmd`, `Port.open`, any `sh -c` |
| `html` | unescaped output: `raw/1`, `{:safe, _}`, `html/2` or `send_resp/3` with an interpolated HTML body |
| `path` | a file path built from data: `File.*`, `Path.join`, `send_file`, `send_download` with a non-constant path |
| `redirect` | `redirect(external: _)` or a stored return-to target |
| `ssrf` | an outbound request whose URL or host comes from data |
| `timing` | a secret, MAC or token compared with `==`, `!=` or a pattern match |
| `regex` | `Regex.compile` on data |
| `weak-hash` | MD5 or SHA-1 |
| `decompression` | unpacking an archive or compressed stream from data: `:zstd` (OTP 28+), `:zip`, `:zlib`, `:erl_tar` |

## Per category

- **UNSAFE-03** `sql` Ecto query syntax and changesets are the standard; raw SQL only with a strong reason in the marker, `$n` parameters passed as a list. A SQL string that is not a compile-time literal (interpolation, `<>`) is never allowed; no marker exempts it. *(check: UnsafeApi)*
- **UNSAFE-04** `sql` `fragment/1` only takes a literal (the compiler enforces it), so its marker records the reason. `identifier/1` and `constant/1` put the value into the SQL text: pass them only values from a compile-time allow-list, never params or stored data. `splice/1` binds each element as a query parameter and interpolated splices are not cached: bound the list's length (SEC-10). *(check: UnsafeApi)*
- **UNSAFE-05** Escape user text (`\`, `%`, `_`) through one helper before it goes into a `like`/`ilike` pattern; never `"%#{term}%"`.
- **UNSAFE-06** `atom` Never build an atom from data: map strings through a lookup map or function clauses (also for a dynamic `order_by` or field name); `String.to_existing_atom/1` only behind an allow-list guard (Elixir 1.21+: `String.to_existing_atom/2` and `List.to_existing_atom/2` take the allowed atoms); `Module.safe_concat/1,2`; no process names from ids. `String.to_unsafe_atom/1` and `List.to_unsafe_atom/1` (Elixir 1.21+; 1.21 soft-deprecates `String.to_atom/1` and `List.to_atom/1` in their favour, https://raw.githubusercontent.com/elixir-lang/elixir/v1.21/CHANGELOG.md) are the same risk under an explicit name. Compile-time conversion of static data needs no marker. Atoms are never freed. *(check: UnsafeApi)*
- **UNSAFE-07** `eval` No runtime code evaluation outside mix tasks; `apply/3` only with a module and function from compiled code, never from stored data or params. The BEAM cannot sandbox code. *(check: UnsafeApi)*
- **UNSAFE-08** `term` Decode untrusted bytes as JSON or another schema-checked format. Unavoidable ETF: `Plug.Crypto.non_executable_binary_to_term(bin, [:safe])`, then check the shape; `[:safe]` alone blocks new atoms, not funs. Never JSON-decode with atom keys. *(check: UnsafeApi)*
- **UNSAFE-09** `cmd` `System.cmd/3` or `MuonTrap.cmd/3` with an absolute executable and an argument list; never `:os.cmd`, `System.shell` or `Port.open({:spawn, cmd})`, never a `sh -c` script built from data. A literal `sh -c` script that takes data only as positional arguments (`"$@"`) carries the marker. *(check: UnsafeApi)*
- **UNSAFE-10** `html` HEEx escapes for you; never `raw/1`, `{:safe, iodata}` or an interpolated HTML body with user data. *(check: UnsafeApi)*
- **UNSAFE-11** `path` A path from data only through `Path.safe_relative/2` against a fixed root (Elixir 1.21+: also `Path.safe_join/2`), or a server-generated storage key; never `Path.join(root, params["x"])`. Sobelow `Traversal.*` detects; the marker sits beside each skip. *(check: UnsafeApi, `:path` detector opt-in)*
- **UNSAFE-12** `redirect` `redirect(to:)` takes app paths only; `redirect(external:)` only to allow-listed hosts, with the marker; a return-to target only from the request path, never a param. *(check: UnsafeApi)*
- **UNSAFE-13** `ssrf` A request whose URL or host comes from data goes through a guarded client: for untrusted targets one that resolves the host, refuses private, loopback and link-local ranges, pins the address and follows no redirects; for declared targets one with a host allow-list. `base_url:` is not a boundary (an absolute `url:` overrides it). *(check: UnsafeApi)*
- **UNSAFE-14** `timing` Compare secrets, MACs and tokens with `Plug.Crypto.secure_compare/2` or `:crypto.hash_equals/2`, never `==`, `!=` or a match; look tokens up by their hash. *(check: UnsafeApi, `:timing` detector opt-in)*
- **UNSAFE-15** `regex` Never `Regex.compile/2` user input; an unavoidable admin pattern is length-bound and runs under a timeout in a bounded process. *(check: UnsafeApi)*
- **UNSAFE-16** `weak-hash` MD5 and SHA-1 only for identification or interop, never integrity or authentication. *(check: UnsafeApi)*
- **UNSAFE-17** `decompression` Unpack only with caps on total bytes, entry count, ratio and depth, and no entry path outside the target root (UNSAFE-11). *(check: UnsafeApi)*
- **UNSAFE-18** Untrusted XML only through `:xmerl_sax_parser` after refusing `<!DOCTYPE`/`<!ENTITY`; never `:xmerl_scan` (it creates atoms). No marker exempts this. *(check: ForbiddenCall)*
