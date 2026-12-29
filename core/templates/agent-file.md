# <MyApp>

<Two or three sentences: what the app is for, who uses it, what must never go wrong for them.>

## Where things are

| Area | Code | Tests |
|---|---|---|
| <area> | `<path>` | `<path>` |

Rules load by path from `.claude/rules/`. Decisions: `docs/decisions/`. Open work: `<file>`.

## Limits

What must hold in every change, whatever the task says:
- <data that never leaves the device, never stands in a log, is never deleted>
- <a service that is asked at most every n minutes>
- <who may see or change what>

## Traps

What looks right here and is wrong. One line each; add one when a fault taught it, remove it when the code makes it impossible.
- <"The server answers a missing route with HTTP 200 and a field `error`.">
- <"y grows upwards on the plan and downwards on the screen; only `MapCamera` converts.">

## How we work

- **Look it up, do not guess.** When you are not sure how a library, framework or tool behaves, read its official documentation or source for the version in the lock file before you decide. If you cannot check it, say so.
- **Current versions.** Something new comes in at its latest stable version that fits the project, looked up in the registry, not from memory, and at least 3 days old unless it fixes a security hole. Use the way of doing things that the docs of that version recommend. What is there already is updated in a change of its own, never in passing.
- **The size of the change decides the process.** Full way (brainstorming, spec, plan, reviews per task): the order leaves open what the user should see, or the work stores data in a new form, changes who may see or do what, changes a public interface, or spans several areas. Direct way (failing test, change, one review by a fresh agent): everything else, also a small new function whose result the order already says, a fault with a known right result, a text, a dependency or a refactoring in one area; here you may skip the brainstorming and planning skills. Say in one sentence which way you take. If a direct change turns out bigger, stop and switch.
- **Done means checked.** Run the tests of what you touched and the static checks after the last edit, and quote both result lines.
- Never `git stash`. Commit and push only when asked.

## Commands

| When | Command |
|---|---|
| after an edit | `<one test file>` |
| before "done" | `<tests of the area>` and `<static checks>` |
| before a merge | `<full gate>` |

## Read first

| When you … | Read |
|---|---|
| write or run a plan | `<file>` |
| touch the UI | `<file>` |
| need a worktree or an own database | `<file>` |
