---
paths:
  - "lib/my_app/**"
  - "lib/my_app_web/live/**"
  - "lib/my_app_web/controllers/**"
code: true
---
<!-- core/rules/core-fs.md · loads on the write layer and the code that shows write results -->

# Files and their replacement

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. These rules name no language; a stack's rules hold the API-level form where one exists.

## Atomic replacement

- **FS-01** `(policy)` When an atomic rename replaces a create that refused an existing target, the code re-checks the target (absent, or the exact value read earlier) immediately before the rename on every path, keeps the refusing create for the absent path, and creates the temp file in the destination directory. *prevents* a file that appeared during a slow step being overwritten silently, and a rename that fails across file systems. *(test: during the slow step the test creates a file at the destination; expect a refusal and the file intact)*
