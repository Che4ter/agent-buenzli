---
paths:
  - "test/**"
---
<!-- core/rules/core-time-tests.md · loads on tests -->

# Domain time in tests

`(policy)` marks a rule that rests on a project decision, not on an official doc. Domain and real-world time: core/rules/core-time.md.

- **TIME-03** `(policy)` A test that freezes the domain clock reads time only from the domain time source; a test that does not freeze it may read the wall clock. *prevents* frozen-clock tests that pass by accident on the wall clock, without marker noise in tests that do not depend on time. *(planned check: the no-system-clock lint scoped to test files that freeze the domain clock)*
