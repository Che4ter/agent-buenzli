---
paths:
  - "lib/**"
  - "apps/*/lib/**"
code: true
---
<!-- core/rules/core-structure.md · loads on the code of a stack, where packages and modules grow · the stack's code-layer file holds its form (folders, names, the complexity tool and threshold) -->

# Structure while code is written

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. These rules name no language; "package" stands for the stack's unit of code (package, module, context, crate).

## Boundaries

- **STRUCT-01** A package has one responsibility you can name; when no name is a meaningful prefix for everything in it, split it where the responsibilities part. *prevents* one package that mixes intake, storage, rendering and a remote client and grows with every feature. *(review: does the package name read as a prefix for each thing it exports?)*
- **STRUCT-02** A new concern (a transport client, storage, rendering, backup, an import) gets its own package, never a branch inside an existing package or function. *prevents* functions that serve two modes through a nil-able parameter or switch on the same kind in several places. *(planned check: a complexity signal per stack, threshold in the stack line; a function over it is read for a boundary to move, never cut to fit a number)*
- **STRUCT-03** `(policy)` A view, UI or web layer never owns another feature's queries or writes; it calls the package that owns that data. *prevents* domain rules that live in a screen and are missed when the data changes. *(review: does a view build a query for data another package owns?)*
- **STRUCT-04** `(policy)` Dependencies point one way, from the entry layer (command, UI, web, transport) to the domain code to storage and outside services, and the domain code imports no entry layer. *prevents* a domain package that cannot be tested or reused without the screen or the server that calls it. *(review: does a domain package import a view, command or transport package?)*

## Code that earns its place

- **STRUCT-05** `(policy)` Code that only tests reach is wired into a production path or not merged. *prevents* a feature that looks done in review and tests but that no user path can run. *(review: which production call reaches this code?)*
- **STRUCT-06** `(policy)` A cap (a list size, a batch length, a retry count, a cut-off) states the measurement it rests on, or is marked unmeasured in a comment. *prevents* a guessed limit that silently loses data once real input grows past it. *(review: where does this number come from?)*
