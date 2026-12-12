---
paths:
  - "lib/my_app/**"
code: true
---
<!-- core/rules/core-time.md · loads on domain code -->

# Domain time and real-world time

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

Domain time is time that belongs to what the product models: instants stored in its records, compared with them, shown to users, or used as a domain deadline, expiry or cutoff. Real-world time is time outside the model: credential and token validity, rate-limit windows, file ages, log stamps, account confirmation. That domain time is a value tests can supply is a stack rule (Elixir: ELX-03; Android: KT-15); where a project has one domain time source, the rules below draw the line between the two.

- **TIME-01** `(policy)` Real-world time reads the system clock directly and carries a marker with its reason at the read; it does not go through the domain time source. *prevents* a frozen test clock that silently breaks token expiry or rate limits, and a blanket ban that buries the domain sites under markers. *(check: NoSystemClock with a reasoned marker, where the stack has it (Elixir: NoSystemClock with `# clock-ok: <reason>`); review elsewhere)*
- **TIME-02** `(policy)` Never compare a domain-time instant with a column the persistence layer stamped from the system clock (automatic created/updated stamps); a column that domain logic compares is stamped from the domain time source. *prevents* comparisons that drift as soon as a test or a replay moves the domain clock. *(review: where does each side of this time comparison come from?)*
