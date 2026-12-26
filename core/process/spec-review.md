# Spec-architecture review

The review stage between the spec and the owner's approval (`core/process/working-with-agents.md`, section 2). It applies when SPEC-01 applies, or SPEC-10 in a project without a UI (`[spec] ui = false`), and to every spec that gives a fact, a rule or a job one owner; a spec with the not-applicable line gets questions 0 and 8 only. The rules it checks are `core/rules/core-spec.md` (SPEC-01 to SPEC-10).

**Who:** a fresh agent on the strongest model, never the author. **Input:** the spec and the repository, not the author's reasoning. **Output:** a verdict and findings written to a file; a fresh agent applies the findings to the spec. Answer each question with file:line evidence.

## Questions

Without a UI, questions 1, 2, 3, 5 and 6 need a screen and are skipped, and question 0 asks instead: does the change add or change a unit (package, module, command, job)? If yes, the not-applicable line is a finding (SPEC-10). Questions 4, 7 and 8 apply.

0. Does the not-applicable line hold: does the change add or change a route, a screen, a role's access or data shown on two screens? If yes, the line is a finding (SPEC-01).
1. For each row, open the Reference module. Does the proposed boundary match it? If not, does the stated reason hold? (SPEC-02, SPEC-07)
2. Does an existing screen gain a second audience? Count the conditionals it would need; a low-trust second audience (an invited guest, an external reviewer) needs its own screen (SPEC-03).
3. For each "must not see": which one named engine or context function removes it, and which test of that function proves it? A filter in a view module (a screen, its template, a component or the data handed to the view) is a finding even when a test covers it; the fix names the engine or context function and its test. (SPEC-04)
4. Search for each mechanism. Does an existing one do a job that the spec does not name? (SPEC-05)
5. For each "Updated by": who broadcasts, which screens subscribe, and which open screen would go stale?
6. Is any read behind a broadcast handler, and what bounds it? (SPEC-06)
7. What is committed when step N fails, and what does a retry with the same request id do? (WRITE-01, WRITE-02)
8. Does the spec give a fact, a rule or a job one owner? Then what fails when somebody goes around the owner later, is it the first possible of the three in [checks](checks.md#4-keep-a-decided-structure), and which ways around does it not see? A search done once during the rebuild and a convention are findings. Is every old way deleted, also the one outside the files the spec names?

## Verdict

- `pass`: no finding that changes the spec.
- `fix-spec`: the rows and questions that fail are listed; the spec is corrected and reviewed again.
- `owner-decision`: the questions only the owner can settle are listed (for example a shared screen for a trusted second audience).

Record the verdict in the spec, in a line `Spec review: <verdict> (<date>, <findings file>)`: the second line of the spec, directly under its status line (spec format 1, `core/rules/core-spec.md`). While the review runs the status line says `current — in review`. "Approved" is written by the owner, never by the reviewer or the author (SPEC-09): the owner sets the status line to `current — approved (<who>, <date>)`.
