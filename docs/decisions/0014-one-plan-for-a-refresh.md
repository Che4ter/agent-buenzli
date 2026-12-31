---
status: accepted
date: 2026-12-31
decision-makers: owner
category: architecture
accepted-risk: false
---

# The setup check and `buenzli refresh` share one plan for a pin

## Context and Problem Statement

`buenzli refresh` moves the pin of a project, and the setup check says when to run it. Both answer the same question: can this pin be moved, and if not, what is in the way? Each answers it with its own code. The check reads the working tree and guesses what the command will do; the command reads the commit `HEAD`. The answer of the check is a finished sentence, which other items cut, extend and join with their own. How does the check know what the command knows?

Three cases where the two answers of 0.14.0 differ:

* A branch named `buenzli` keeps Git from making `buenzli/refresh-v0.14.0`. The check tells the user to run the command, and the command refuses.
* `ref` is rewritten in the working tree, not committed, in a form the command cannot edit. The check says that the command cannot do it here and gives steps by hand, and the command, started all the same, makes the branch.
* `buenzli.toml` is not committed yet. The check offers the command, and the command refuses, since `HEAD` holds no pin.

## Decision Drivers

* An item never names a command that is sure to refuse, and never calls one impossible that works.
* A state that is found later is added in one place, with its reason and its steps.
* The check starts at a moment the user did not choose: it only reads, runs no code of the project and stays within its deadline.
* The user's state stays as [ADR-0011](0011-rule-refresh-on-a-branch.md) has it: a branch of its own, no merge, no push.

## Considered Options

* One plan as a value, computed by one package, which the check shows and the command carries out
* The check runs the command with a `--dry-run`
* Keep both and compare them in tests

## Decision Outcome

Chosen option: "one plan as a value", because the faults came from two answers and from sentences used as data; a dry run ends only the first, and a comparison in tests holds only the cases someone thought of.

| Part | What it does | What it does not do |
|---|---|---|
| The plan (new package `core/go/refreshplan/`) | reads the pin in `HEAD`, the refresh branches and what is in their way, and gives one state with its facts | write, fetch, run Mix, decide whether to speak |
| A stack | finds and checks its pin in the files it is given; one entry in the wiring instead of three | look at Git or word a refresh |
| The setup check | decides whether to speak and whether to ask (range, `[refresh] auto`, an earlier no, a linked worktree), and words the plan for the agent | look at branches or pins itself |
| `buenzli refresh` | computes the plan again when it starts, carries it out in the temporary worktree, and words a refusal for a person | keep a second list of reasons for what the plan knows |

A plan is in exactly one state:

| State | What there is to do |
|---|---|
| current, or newer than the plugin | nothing, or update the plugin |
| ready | run the command |
| waiting | merge the refresh branch, or take in the branch it is merged into |
| left over | the refresh branch is merged here, but the pin is still older: delete it after another look, then run the command |
| blocked | another ref is in the way: rename or delete it |
| uncommitted | the working tree pins another version than `HEAD`, or `HEAD` has no pin yet: commit or undo that first |
| lock behind | the project's files are moved, its lock file is not: finish that by hand |
| by hand | the command cannot move this pin: the reason and the steps |

* The state and its facts (branch, other ref, both versions) are values. Each state has its wording once for the agent and once for the command line. No code reads or cuts a finished sentence. The steps of a move by hand stay text, written by who refuses it, and both sides print them unchanged.
* The plan reads `HEAD` through a small file reader, and so does a stack. The working tree is asked for one thing only, whether it pins something else.
* A look-up that fails is part of the plan. The check logs it and speaks only where the pin is outside the supported range, as today; the command stops and says why.
* The command trusts no plan of an earlier moment. It looks for the branch once more when it makes it, as today. It can still refuse for what only the new rules or the project's own tools show, such as a new rule file that Git ignores.
* The old answers go in the commit that moves their last reader: the reading of pins in `Probe.Refresh`, `olderPinFix`, `RefreshRefusal` and `PinRefreshes`.

**One thing at a time, for a stack that `stacks` does not list.** Today the item explains the refresh, the merge and the edit of `buenzli.toml` in one text, and does so for every older pin, because the pinned playbook "may be older than the stack". Each stack now says since which version it exists. Where the pinned playbook has it, the item only asks to add it, and says which comes first where the pin is to move too: both change the same files. Where it does not, the item says that the pin moves first, and the edit follows in a session after the merge.

### Consequences

* Good, because a new state is one entry with one test, and the check and the command both know it.
* Good, because the texts for the agent get shorter, most of all for a missing stack.
* Good, because a stack hands in one value for its pin; the later question how Elixir delivers its rules has one place to change.
* Bad, because the check reads files from `HEAD`, which starts Git a few more times at a session start; only for a pin that is older than the plugin. The files are read in one go, so the number does not grow with the apps of an umbrella, and nothing is fetched for a partial clone.
* Bad, because a stack that needs a newer pin is added one session later than today.
* Bad, because the wording of several items changes with this version. Item ids, declines, the branch name, the `Branch:` line and the exit codes stay.

### Confirmation

A table of all states in `core/go/refreshplan/`; one test that runs the check and the command on a repository of each state and compares what the item says with what the command does; the setup check golden cases `refresh-*`, `stack-*`, `stacks-*`, `version-*` and `rules-ref-*`; the tests of `core/go/refresh/` on the user's state, unchanged but for the names of the steps they stop at.

The cut is wrong, and is made anew, if a case of today is lost without a word here.

A second bar was missed: the code for the question was to get clearly smaller. The old places did shrink, but with the new package there are 263 lines more (2789 instead of 2526, without comments and tests). The owner kept the cut all the same (2026-12-31), because the check and the command can no longer give two answers from two readings, and a new state is added in one place.

## Pros and Cons of the Options

### The check runs the command with a `--dry-run`

* Good, because there is one answer with little new code.
* Bad, because the command answers after it made a temporary worktree, which takes longer than a session start allows in a large repository.
* Bad, because the answer is text again, which the items would have to read.

### Keep both and compare them in tests

* Good, because no structure changes.
* Bad, because it holds only the cases that someone thought of. The third case above even has a test on each side, and each test holds the answer of its side.

### An own command `buenzli setup apply <item>` that carries out every fix

Not taken now. It would write into the user's working tree, which ADR-0011 avoids. The states as values leave the way open.

## More Information

Revisit if: the check has to know something that only a run of the project's own tools can tell.
Builds on [ADR-0009](0009-supported-version-range.md) and [ADR-0011](0011-rule-refresh-on-a-branch.md) and changes neither.
Sources: two independent architecture reviews of the project's own code, 2026-12-30; the first two cases reproduced with 0.14.0 on 2026-12-31, the third read in its tests.
