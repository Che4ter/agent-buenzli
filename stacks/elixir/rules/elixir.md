---
paths:
  - "lib/**"
  - "test/**"
  - "config/**"
  - "priv/repo/**"
  - "mix.exs"
---
<!-- stacks/elixir/rules/elixir.md · loads on all Elixir code, tests, config -->

# Elixir

- **ELX-01** A compiler or type warning is a bug: fix the code; never silence it with `_ =`, a guard or a pattern that only exists to please the checker. This includes a clause the Elixir 1.20 type checker reports as never matching (a defensive clause for a shape no caller passes): delete it once no caller passes that shape; a clause the checker flags wrongly is reported upstream, never kept with a workaround pattern: restructure the code so the checker sees the shape (a `case` on the value, a separate function clause) and link the upstream issue in a comment at the site; a guard that states a real precondition of the function is not a workaround. *(gate: `mix compile --warnings-as-errors` and `mix test --warnings-as-errors`)*
- **ELX-02** Application config is global state: read it at the boundary (`Application.compile_env/3` for compile-time values, `Application.get_env/3` or `fetch_env!/2` at runtime in `runtime.exs`-backed code) and pass values down as arguments; never `Application.put_env/3` at runtime.
- **ELX-03** Time that is domain logic (deadlines, expiry, windows) is a value the caller can supply in tests; how a project gets "now" is a house rule. Real-world time (token expiry, rate limits) reads the system clock with a reason instead (TIME-01; check: NoSystemClock, `# clock-ok: <reason>`).
- **ELX-04** A boundary enforced with Credo's `Warning.ForbiddenModule` is a cheap tripwire, not a guarantee; what it matches: [stacks/elixir/checks/README.md](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/elixir/checks/README.md), "Credo's ForbiddenModule". A guarantee is the boundary compiler (SEC-01). *(review: does a call reach the forbidden module through a parent alias?)*
- **ELX-05** A mix task or script parses its arguments with `OptionParser.parse/2` in `strict:` mode and stops (with `Mix.raise/1` in a mix task, elsewhere with an error on stderr and a non-zero exit) when the invalid list or the remaining arguments hold anything it does not expect; it never runs on with defaults. *prevents* a mistyped option that runs the task with defaults (the wrong target, the whole data set). *(planned check: OptionParserStrict)*
- **ELX-06** Keep Dialyzer in the gate while the code's `@spec`s carry contracts: the Elixir 1.20 type checker does not check calls against `@spec` and types a call to another module of the same project as `dynamic()` (source: https://raw.githubusercontent.com/elixir-lang/elixir/v1.20/lib/elixir/pages/references/gradual-set-theoretic-types.md). Remove Dialyzer only by a recorded decision once the type checker covers those contracts. *prevents* a call that breaks a spec between the project's own modules passing the gate unchecked. *(review: does the gate still run Dialyzer while the code has `@spec`s?)*
- **ELX-07** `(policy)` Each concern is its own Phoenix context (`Accounts`, `Billing`; https://hexdocs.pm/phoenix/contexts.html), one module whose name prefixes its schemas and helpers (`Accounts.User`); only that context calls `Repo` for its schemas or builds queries on them, and the web layer calls context functions, never `Repo` or a query on another context's schemas (STRUCT-01, STRUCT-03, SEC-01). *(review: does a module outside the context call `Repo` or build a query on its schemas?)*
- **ELX-08** Read a function that Credo's `Refactor.CyclomaticComplexity` reports (on in Credo's default config at `max_complexity: 9`) for a concern to move into its own function or context (STRUCT-02); never split it only to get under the number; when no concern can move, raise `max_complexity:` for that check in the project's Credo config or mark the function `# credo:disable-for-next-line Credo.Check.Refactor.CyclomaticComplexity` with a reason line above it. *(check: Credo `Refactor.CyclomaticComplexity`)*
