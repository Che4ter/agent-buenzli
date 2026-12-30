> **Status (2026-12-22):** current — draft v0.1, distilled from unattended plan runs on two web apps.

# Working with agents

The flow: **brainstorm → spec → plan → execution → merge**. The owner (the person who owns the project and its decisions) decides;
agents build, review and gate. Every stage has a written output that the next
stage reads, so any stage can run in a fresh session.

**The size of the change decides whether it takes this flow.** It does when the
order leaves open what the user should see, or when the work stores data in a
new form, changes who may see or do what, changes a public interface, or spans
several areas. Everything else goes the direct way: a failing test, the change,
one review by a fresh agent. That covers a small new function whose result the
order already says, a fault with a known right result, a text, a dependency and
a refactoring in one area. The agent says in one sentence which way it takes;
if a direct change turns out bigger, it stops and switches. The superpowers
skills open a brainstorm for nearly every change in behaviour, and their own
text gives the project's instructions precedence, so the project's `CLAUDE.md`
or `AGENTS.md` carries this paragraph ([template](../templates/agent-file.md),
"How we work").

## Checklists

Tick lists for the three moments that go wrong most; each item links to its
reasoning below.

**Plan, before task 1** (§3):

- [ ] every task states its estimated changed lines; none over ~600
- [ ] at least 6 tasks, or the plan says why it is urgent
- [ ] a model per task; every strongest-model task names its §8 row
- [ ] an interfaces block with the shared signatures
- [ ] a review focus per task
- [ ] anchors are names, not line numbers
- [ ] a batch table (gate, model, lane)
- [ ] the mockup-changes table is signed off; the rubric and one reference module per pattern exist
- [ ] every acceptance signal has a mechanical code-quality counterpart
- [ ] the last task updates the docs; the plan was reviewed on the strongest model

**Controller, per task** (§4, §5):

- [ ] a fresh implementer; the brief names paths, symbols, the rule files to Read (the stack's review file among them) and the 8-line report
- [ ] the ledger has the task, BASE sha and agent before dispatch
- [ ] the report has both result lines quoted and the revert check, and the review ran a mutation pass per fix hunk
- [ ] (once per restart) after a context clear: running agents found in the session's agent list before any restart
- [ ] a task review ran, even for a small diff, ending in the fixed VERDICT line
- [ ] every finding on the change is fixed (≤3 fix rounds, fresh agent each, delta re-review from round 2); one outside it is in the bug ledger with an owner, or with the reason why it stays (§11)
- [ ] a count that fell without the pattern changing is a finding
- [ ] one wait per agent or check; no sleep-polling
- [ ] the ledger has the verdict, open findings and rulings; rotate after ~15 dispatched agents

**Merge** (§4, §6):

- [ ] the final whole-branch review passed (≤3 rounds) and the drift audit ran
- [ ] main was merged into the branch before the last batch gate
- [ ] the pre-merge gate ran, and its result lines are quoted from its output
- [ ] the docs task is done (decision records, roadmap status, status lines)
- [ ] every decision record or spec this plan adds or marks built that states a measurable requirement or a data guarantee names its test, and that test fails on the reverted code (§7)
- [ ] the owner granted merge authority for this plan, and it is not yet spent
- [ ] after the merge and a green gate on the integration branch: the plan's worktree and branch are removed (§4 "Branch cleanup after a merge"), or the handover names each one kept and why

## 1. Brainstorm

- **User stories first.** Who does what, and why. Solutions come after the
  stories are agreed.
- **Why before how.** Each requirement carries its reason; a requirement
  without one is a question for the owner.
- **One question at a time**, each with a recommendation. Batch only when the
  owner asks for it.
- Check the roadmap, the ideas file and the decision logs first. Do not
  re-open what a record settles unless you give a "revisit if" reason.
- Output: goals, non-goals, anti-goals (failures even if the result looks
  fine), two or three approaches with the owner's pick.

## 2. Spec

- One file per feature, `docs/specs/YYYY-MM-DD-<topic>-design.md`, with a
  status line.
- A spec for a change across screens or roles carries the flow table of
  SPEC-01 (`core/rules/core-spec.md`) and is committed without code. In a
  project without a UI (`[spec] ui = false`) it carries the "Structure and
  boundaries" table of SPEC-10 instead.
- **Spec review** once the spec is committed and before the owner's approval:
  a fresh agent on the strongest model answers the rubric of
  [spec-review](spec-review.md) and records a verdict (`pass`, `fix-spec`,
  `owner-decision`) in the spec. It applies when SPEC-01 applies, or SPEC-10
  in a project without a UI, and to every spec that gives a fact, a rule or a
  job one owner (question 8).
- **Approved by the owner** before a plan is written; "Approved" is written
  by the owner, never by the authoring or the reviewing agent. Builder's
  calls inside the spec are marked as such.
- Cites published practice (official docs, RFCs, standards) where a choice
  rests on it.
- New owner rulings go straight into a decision record or the product log
  ([docs-approach](../docs-approach/README.md)), not only into the spec.

## 3. Plan

| Rule | Why |
|---|---|
| **Each task states its estimated changed lines** (code + tests); over ~600 is split at a natural seam | measured: implementers with 1,200–2,500-line tasks passed 200k context; tasks under 600 stayed far below |
| **At least 6 tasks per plan**, unless urgent | fixed costs per plan (worktree, gates, final review) amortise |
| **Model per task** (§8); a task on the strongest model says which row justifies it | the strongest model on routine work was the largest avoidable cost |
| **Interfaces block**: the functions, types and messages tasks share, with signatures | parallel or later tasks build against the same contract |
| **Review focus per task**: what the reviewer must check (locking, failure paths, a named rule); a task that makes a view or consumer react to fewer messages asks "which data on this screen comes from the messages now ignored?" and names the per-source live test (TEST-30) | reviewers otherwise check what is easy to see; in one project a relevance filter judged by event names stopped a screen's live updates and passed task and final review |
| **Anchor on names**, not line numbers | lines move between tasks |
| **An audit task** (its output is a hit list) states the exact scan command, and every hit gets a row or a rejection reason | a hit without either is dropped without anyone seeing it |
| **Ratchets by direction**: a plan states which way each ratchet count moves (falls, stays), not its end value | tasks move sites between related ratchets: converting a site in one task moved it from one counted pattern to another and broke a plan's expected end count |
| **Counts a plan cites are re-measured at task start** (sites, findings, signatures), and the task records the measured number next to the planned one | plans written from earlier measurements drift: in one run four of four cited counts were off at task start (13 vs 11, 29 vs 17, 4 vs 2, 153 vs 154), and a tool that counts one finding per group, not per site, halved another |
| **Each test the plan writes says what it fails on** with the change reverted; plan review and task review apply the revert rule to plan-written tests too | in one run four plan-written tests passed before the change (an attribute-presence check, refutes of text that never existed) |
| **Batch table**: which tasks share a gate, model, lane (one lane by default) | |
| **Changes from the mockups** table, signed off before task 1 ([mockups-and-parity](mockups-and-parity.md)) | open design questions go to the owner in one batch before the run, not mid-run |
| **Rubric and one reference module per pattern exist before task 1** | retrofitting the quality rules after most of the code was written cost a whole hardening plan |
| **Every acceptance signal has a code-quality counterpart** checked as mechanically (parity or a visual match alone rewards the look, not the code behind it) | see [checks](checks.md) |
| **Estimate from the latest measured gate and run**, not from a guess; a plan's first estimate ran about 2x short on review-heavy work (on the order of ten minutes per web task, a few per mechanical task, plus an hour or two for gate, parity and final review) and a gate estimate ran several times long | estimates drive scheduling and limit spacing |
| **Last task updates the docs**: decision records, roadmap status, ideas, status lines of plan and spec. Status lines are written as they are true after the merge | docs drift otherwise; the text reaches the integration branch only by the merge, so "not merged" is stale at once |
| **A run that the script does itself (gate, acceptance, final review) is never planned as a task** | the script runs it anyway; a task for it runs it twice |
| **A statement about a dependency's behaviour names the file and the locked version it was read in**; the plan reviewer checks it there, and a missing source is an important finding | a statement from memory or from another version sends the implementer the wrong way |
| **Cross-screen or cross-role changes name their boundaries and reference module** | check runtime ownership, permissions and shared inputs before implementation; use the stack skill's plan pre-flight where the stack has one (Elixir: `phoenix-liveview-dataflow`, LV-42) |
| **Plan review** on the strongest model before execution; findings go to a file, a fresh agent applies them | plan review fails round 1 almost every time; it is cheap compared with a wrong task |

The writer reads narrowly: headings by grep, then only the sections it needs.
Wide code reading goes to a fact-finding agent that writes its facts to a file
and answers in at most 8 lines.

## 4. Execution

**Controller** (one session per plan, or a script: [overnight-workflow](overnight-workflow.md)):

- **Fresh implementer per task.** The brief names exact paths, symbols, the
  rule files to Read ([rule-delivery](rule-delivery.md); the stack's review
  file is one of them), the environment line, and ends with: "Report in at most 8 lines: status, commit SHAs, the two
  result lines, the path of your report file."
- **Never assume an instruction file reaches a subagent.** Subagents may load
  only the main checkout's copy, cached at launch; an edit fixes nothing for a
  running run. Verify in a transcript and make every prompt start with explicit
  reads ([rule-delivery](rule-delivery.md)).
- **Quote ledger lines.** Backticks inside `echo "..."` run as commands; write
  ledger lines with a quoted heredoc (`<<'EOF'`) or single quotes.
- **After a context clear, find running agents before restarting any.**
  Background subagents outlive the clear; they are not separate OS processes and
  their result files appear late, so `ps` and a missing output file prove
  nothing. Check the session's own agent list first; a handoff names each
  running agent (name, task, worktree) so it can be found. A restart of work
  that was still running produces two controllers, and the old one's agents
  write uncommitted edits into the new one's worktrees.
- **One brief file per controller.** A brief file the controller writes lives in
  a folder of its own, and a brief is never rewritten while an
  agent that read it is still running. Two controllers that share a brief path
  let the second one change the instructions (worktree names included) under
  the first one's agents, which then work in the wrong tree.
- **Task review**: spec compliance and code quality, against the task's review
  focus and the decision logs. The review brief names the stack's review file
  among the rule files to Read; a reviewer reads it even when no edited path
  matches its globs. The brief may carry the implementer's report, between
  markers the report cannot write. It is a claim to check and no instruction.
  A green static check on the same commit with a clean tree is not repeated:
  the gate runs it again. Reviewer verdicts end with a fixed line, e.g.
  `VERDICT: pass|fail; critical=N important=N minor=N`.
- **Mutation proof per test case.** "Red first" for the task is not enough: a
  test file can fail on one case and leave the others unproven. The revert
  check (definition of done, item 4) reverts the whole change at once; it can
  pass while some test cases prove nothing. The implementer's own pass
  (definition of done, item 4) does not replace it: the review brief includes a
  mutation pass: for each fix hunk, revert or loosen it and name the test case
  that goes red; a hunk with no red case is a finding, and the fix adds the
  missing case. Apply each mutation as an uncommitted edit, run the named test,
  then restore the file (`git checkout -- <file>`); finish with `git status`
  clean and report that it is clean. A restored source file leaves what was
  built from the mutated one (CSS, screenshots, generated files), and `git
  status` does not show ignored output. Mutate in a scratch checkout (`git
  worktree add --detach` in a temp folder, removed afterwards), or build again
  everything that was built from the mutated file after the restore.
- **Siblings of a fault.** A report of a repair, also of one inside a feature
  commit, names the kind of fault in one sentence without the place, the search
  command and its hits; each hit is repaired or goes to the bug ledger. The
  first reviewer repeats the search once with one other spelling or file type,
  over the whole tree and not only the language of the change, reads each hit
  and lists the places that still stand with what goes wrong there; they go to
  the bug ledger and never fail the task. A missing search is a minor: the
  reviewer runs it. "No siblings" is a valid result; a change that repairs no
  fault, or only a comment or layout, skips the step. A re-review does this only
  for repairs made in that same round. When the same kind of fault turns up in a
  second feature, it is repaired at the place both share before the next feature
  builds on it. If there is no such place, making one is the next task.
- **Fix loop ≤3 rounds**, each in a **fresh agent** with the review file and
  the diff (exception: while the task's implementer is still running in the
  files the fix touches, the fix round goes to it, so two agents never edit the
  same files). From round 2 the re-review is a **delta re-review** of the
  listed findings and the fix commits. It asks two questions. Is each finding
  fixed? And, the main part: **what worked before and no longer does, or works
  worse, because of these commits?** Read with the whole code, not only the
  diff: follow every changed function to its callers and to everything that
  reads what it returns or stores, and compare before and after with concrete
  inputs, also after a failure, on a repeat and in another order. New findings in untouched code go to the
  bug ledger (a tracked repo file, [overnight-workflow](overnight-workflow.md)
  §3), they do not fail the task. After round 3: BLOCKED.
- **Blocked means that the approach is in question,** not that a fourth round is
  needed. Say in two sentences which one cause the findings of the three rounds
  share and what would make them impossible: something left out, or one owner for
  the fact. If there is no such answer, the owner decides. Run the main way once
  in the real application before the second round; findings on paper about
  something that never ran are the most expensive ones.
- **Every finding is fixed; none is parked.** A run under "parked minors need
  an owner" left dozens of minors. The rule: fix it in the task's fix round or
  the final fix wave; an out-of-scope finding goes to the bug ledger, a tracked repo
  file. The last fix pass works through those that section 11 does not let stay
  open, each with a named owner; each of the others gets `stays: <why>` in place
  of the owner; a plan not yet
  written, the controller ledger or a gitignored report is no register, so such
  a finding is fixed in the current round. One exception, for minors only: an
  overnight workflow parks a minor still open after its second finish pass
  instead of stopping the chain ([overnight-workflow](overnight-workflow.md),
  "Parked minors"); the coordinator moves every parked line into the bug ledger
  with an owner before the plan's handover, so none is dropped.
- **A choice already made is not a finding.** A point the owner questions file
  lists as "chose ..." is no finding for the drift audit and the final review:
  the owner overturns it, not a reviewer. A defect in what was built for it
  still is one. A minor that can be done only after the owner answers such a
  question is returned by the finish step as `waits_for_owner` with the question
  number, recorded and left open. A question marked OWNER-ONLY still stops the
  plan.
- **A controller never skips a task review because the diff is small.** A
  10-line task covered only by the final review was the miss in a probe run.
- **A task that blocks after the fix cap is often coordinator-sized** (for
  example dead clauses plus a fixture broken by an earlier task): fix it by hand
  instead of another agent round.
- **Ratchet gaming.** An implementer can make a count fall without the pattern
  changing (converting only a wrapper, keeping the hand-built parts). The review
  brief says "a count that falls without the pattern changing is a finding";
  where possible add a second ratchet on the pattern's substance.
- **Validate a rule's scope before a sweep, not after.** A rule that is too
  strict makes agents write copied markers with shared reasons, and some of
  those hide real bugs; an independent review that narrows the rule afterwards
  makes the sweep's markers unnecessary.
- **A strong reviewer on a web layer finds real defects but roughly halves the
  pace** compared with a mid-tier one; keep it for forms, read paths and
  security, and route mechanical sweeps to a cheaper reviewer.
- **Pipeline reviews**: the next implementer runs while the previous task is
  reviewed from a static diff package.
- **Path-scoped snapshots** keep a fix round reviewable when two implementers
  share a checkout (an exception to one lane): build a tree from a temporary
  index that holds only the files the fix touched (`GIT_INDEX_FILE=<tmp> git
  read-tree HEAD`, `git add <files>`, `git write-tree`, `git commit-tree`). The
  result is an unreferenced commit, so keep its SHA, or a ref, for the reviewer.
- **Stack branches that share files.** Tasks or themes that all edit the same
  shared files (a lint config, a suppression budget, a decision log) go on one
  linear stack of branches, each cut from the previous one, not on parallel
  branches off the integration branch; parallel branches conflicted on exactly
  those files. A commit cannot name its own SHA, so the next task backfills it
  where a log cites commits.
- **Formatters run on the touched files only** in a brief for parallel agents;
  a project-wide format by one agent rewrites files another agent is editing.
- **Final whole-branch review on the strongest model** (≤3 rounds), then a
  drift audit of the whole codebase (duplicates, new dead code, ratchet counts).
  On a large branch diff (around a megabyte) split it by layer (domain and
  config, web) between reviewers; cross-task defects such as a lock-order
  inversion between two tasks or a bulk write that skips the optimistic-lock
  version survive every per-task review and surface only here.
- **Merge authority** is granted by the owner per plan and is **spent once
  used**. No authority, no merge: the run stops at AWAITING-MERGE.

**Branch cleanup after a merge.** A merged plan leaves a worktree and a branch
behind; left alone they pile up and a later session mistakes them for live work.
Once the plan's branch is merged and the gate on the integration branch is green:

1. remove its worktree: `git worktree remove <path>`;
2. delete the branch with `git branch -d <branch>`, never `-D`: `-d` refuses a
   branch that is not merged, and that refusal is the check. Run it in the
   integration branch's checkout: `-d` compares with the current HEAD, so in a
   checkout of the default branch it refuses a branch merged only into the
   integration branch;
3. run `git worktree prune`.

A branch kept unmerged on purpose is named in the handover with the reason. The
plan's last task lists the branches and worktrees it leaves.

**Definition of done** for an implementer or fix agent (the reviewer rejects a
report without it):

1. the touched area's tests green; for a bug fix, the test shown red first;
2. the static checks run once after the last edit;
3. both result lines quoted verbatim;
4. every new test fails with the change reverted (a revert check), or a
   one-line reason why it cannot; after the commit, each guard, condition and
   argument it added is loosened or removed once, as an uncommitted edit, and the
   report names the test that goes red; what has none gets a test before the
   report (commit first: restoring a file drops uncommitted work);
5. every non-obvious API choice checked against the official docs for the
   locked dependency version, with the doc URL cited in the report.

**Waiting.** Every wake-up re-sends the agent's whole context.

- Under ~3 minutes: one foreground call.
- Longer: run in the background to your own output file, then **one** wait on
  that file (an until-loop monitor). Never sleep-poll, never several short
  waits, never a machine-wide process match (it sees other worktrees' runs).
  An unattended workflow splits that wait into calls of at most 110 seconds
  ([overnight-workflow](overnight-workflow.md) section 5).
- Wait for an agent's hand-back, never for a file it may write.
- Stay quiet while agents run: no narration turns.

## 5. Session scheduling

| Session | Does | Model |
|---|---|---|
| **Light interactive** | decisions, brainstorms, spec approval, rulings, merges the owner wants to watch | strongest, short |
| **Heavy unattended** | one fresh headless session per plan (`claude -p`, see https://code.claude.com/docs/en/headless) | mid-tier controller, strongest as advisor for rulings |

- **Unattended plan chains** as one script (lanes, status ledger, checkpoints,
  limit waits): [overnight-workflow](overnight-workflow.md).
- **Ledger for resume.** The controller appends every step (task, BASE sha,
  agent, verdict, open findings, rulings) to a ledger file in the worktree. The
  ledger plus `git log` is the canonical resume path: any fresh session can
  resume from it. A replay cache (below) is only an optimisation on top.
- **Controller rotation.** After ~15 dispatched agents, finish the batch and
  its gate, write the handoff into the ledger, end the session; the chain
  starts a fresh controller on the same plan. Context grows with every
  hand-back; only a restart resets it.
- **Watchdog.** The chain script relaunches on API errors (bounded) and
  **waits out a usage limit** until the reset time in the error, without
  counting it as a relaunch.
- **HOLD stop file.** The chain checks for a `HOLD` file before each plan and
  stops cleanly. The owner can stop a night chain from anywhere.
- **Spacing.** Projects that share one usage limit space their heavy runs; one
  implementer lane by default (a second lane spends the same tokens in fewer
  hours and hits the limit sooner). Two lanes only when nothing else shares the
  usage limit and the lanes share no files.
- **Heads-up messages** between sessions that share a machine or limit: a short
  file or message before a heavy run (ports, databases, expected burn).
- **Shared infrastructure**: per-worktree database suffixes, a port range per
  project, check port and database before each gate.
- **Linked packages.** A worktree links the folder of installed packages of
  another checkout only when the two lock files are equal; else it installs its
  own. The link serves the packages of the other checkout's lock file, also after
  this branch changed its own.
- A decision that is not cheap to reverse stops the run for the owner; a cheap
  one becomes a ledgered ruling. "Rulings, not stalls" lets a controller decide
  cheap process questions itself, but **owner-only questions** (UI copy, policy,
  product behaviour) need an explicit stop or an owner list, never a controller
  ruling.
- **Replay cache (optimisation).** Some orchestrators can replay finished steps
  from a cache instead of resuming from the ledger. A cached replay is keyed on
  byte-identical arguments; changing one placeholder reruns the whole plan. Save the args file at
  launch, resume only with it unchanged, and for a change launch fresh from a
  named plan. To rerun only a blocked step, add a coordinator note to that
  step's prompt: that step misses the cache and everything before it replays free.
- **Owner questions need recommendations and a short list.** Hundreds of
  open items get bulk answers, which are weak decisions (see
  [docs-approach](../docs-approach/README.md)); surface the few with real
  user-visible trade-offs and let the rest default as weak.

## 6. Gates

- **Gates are scripts**, not agents running "until green". The controller
  quotes the result lines; no quoted line, no green. A gate that silently did
  not run looks exactly like a green one.
- Gates per batch (static checks + full suite), once before merge (the full
  pre-merge gate). Merge main into the branch before the last batch gate; in a
  plan chain, each plan's setup step merges main into the integration branch
  before the plan branch is cut ([overnight-workflow](overnight-workflow.md)).
- **A red gate is never rerun unchanged.** Fix, then rerun only the failing part.
- **Flakes.** A failure in a file the branch did not touch is rerun alone with
  its seed, once. If it passes, add a sighting to the **flake register** (one
  current file: test, signature, seed, last seen). On the **second sighting**
  in a branch: quarantine (a mark the gates really skip, plus its register
  entry). A plan run never root-causes a flake in untouched code; that is a
  test-health plan's job, where the coordinator collects the evidence (seeded
  runs, log counts) and one agent finds the cause. The same test with the same
  message a second time is a fault with a cause, not chance: look for the cause
  before the next rerun.
- Flaky tests are fixed or quarantined, never retried green; never raise a
  timeout to make a test pass.
- **A mark the gates really skip.** A tag that the gates exclude may not be
  enough: a runner can let an included tag win over an excluded one.

  | Runner (example) | Quarantine mark |
  |---|---|
  | ExUnit | `@tag skip: "flaky: <register entry>"`. With `mix test --only <tag>`, a test that is excluded by a `flaky` tag and also carries `<tag>` still runs (`ExUnit.Filters.eval/4`, Elixir 1.20.5) |

- **Load or fault.** Other work on the machine can turn a gate red through
  timeouts. A gate records the load average of the machine before it runs. The
  file of a failed test is run alone once more, with its seed. That is the rerun
  of the flake rule, not a second one. The report gives both: the load and the
  result of the file alone. A test that fails in that run is a fault. One that
  passes there after a start on a loaded machine failed from load, and the flake
  rules above decide what follows: a sighting for a file the branch did not
  touch; in a file it touched, the test is still fixed. No test is skipped to turn a run green: a
  skip is only the quarantine above, with its register entry (policy).
- **The plan's own base.** A step that compares with the default branch (a
  ratchet count, a list of changed files) reads on a long integration branch the
  files of every earlier plan too. It compares with the plan's own base instead:
  `git merge-base <integration branch> HEAD` on the plan branch.
- **Verify the gate ran from its output**, not from the controller's word: one
  gate silently did not run, and the manual gate then caught real failures.
- **Measure the gate's phases before tuning it.** In one measured full gate of
  about ten minutes, writing the coverage report as thousands of HTML files, one
  after another, took over a minute although only a summary threshold was
  enforced; coverage cost a few minutes in total (in-test instrumentation plus
  the export), and the "tests wall clock" line hid the export half. Print a timestamp per step.
- **Size checks** (ABC size, module lines) are review input and advisory, not
  hard gates: a limit drives splits at arbitrary seams.
- Move-only refactors: a light gate (one review + the pre-merge gate).

## 7. Test strategy (stack-neutral core)

- **One rule, one home**: business rules at the domain/service level; UI tests
  check wiring only (renders, event reaches the domain, key element by id).
- **A test must fail when its change is reverted.** Tests that cannot fail are
  deleted.
- **A documented guarantee names its test.** A decision record, spec or doc
  that states a measurable requirement (a timeout, an idle limit, a size limit,
  a retention period) or a guarantee about data ("an import can only add")
  names the test that fails when the code does not meet it, and that test
  feeds the case that breaks it (for "can only add": replace a non-empty list
  with another non-empty one). A record without its test is not built,
  whatever its status says; a review checks that the named test exists and
  fails on the reverted code, and reports a record marked built that the code
  does not meet.
- **An order for tests of existing code names what goes wrong over time.**
  Where several people, processes or devices change the same thing, add this
  sentence to the order: "Think of actions that come twice, late, in another
  order, fail, or come from a second person."
- **No real-time waits**: synchronise on messages, barriers or by moving the
  persisted deadline.
- **Explicit inputs over global state**, so tests run in parallel.
- **Fixtures never serialise or wait** (no global locks, no clocks).
- **Expensive inputs are tagged slow**; the inner loop skips them, gates run them.
- A single test over ~1 s needs a reason. Coverage is a floor, not a target.

## 8. Model routing

| Tier | Example | Work |
|---|---|---|
| **Cheap** | Haiku | fixes whose change the review states, lint/format fixes, mechanical renames, ledger and roadmap updates, mechanical implementer tasks (≤~4 files, ≤~300 lines, brief does the exploring) |
| **Mid** | Sonnet | implementers of new logic and screens, first task reviews of all other tasks and their re-reviews, fixes that need judgment, visual comparison, unattended controllers |
| **Strongest** | Opus or the strongest available | hard multi-file work (locking, concurrency, parsers, hard UI idiom), task reviews where a mistake in thinking is expensive (concurrency, saving, merging, file formats, access), plan review, final whole-branch reviews, security reviews, critical/important fixes in security, authorisation, concurrency |

- Pick by **how hard the idiom is**, not by task size: a small task in a layer
  with subtle rules (reactive UI state, forms, concurrency) is hard.
- Name the model on every dispatch; start each dispatch description with a
  phase tag (`implement:`, `review:`, `re-review:`, `fix:`, `final-review:`,
  `gate-fix:`, `explore:`, `plan-review:`) so audits can count phases.
- **Do not under-model the hardest layer.** Most tasks are "not hard", which tempts
  routing UI work to the mid tier; the best-scored areas of one project were the
  simplest to get right, and the weakest layer was the one with subtle idioms.
- A cheap model's cost goes to turns above ~100k context and to waiting; keep
  its tasks small and its waits single.

## 9. Metrics per run

Write one `docs/runs/<YYYY-MM-DD>-<plan>.json` at the end of each plan (or
next to the ledger when the project keeps run data out of `docs/`), from the
logs. Fields (JSON keys in brackets):

| Field | Alarm when |
|---|---|
| tasks, wall time per task (`tasks`, `wall_s_per_task`) | |
| tokens (or cost) per task, by phase (`tokens_by_phase`: phase tag → tokens) | rising across plans |
| first-pass rate, tasks approved without a fix round (`first_pass_rate`) | below ~70% |
| fix rounds per task, histogram (`fix_rounds`: rounds → task count) | any task at the cap |
| **review yield**, findings per review by severity (`review_yield`: severity → findings per review) | **0.00 for a plan: spot-check the reviewers** |
| gate runs, red gates by cause (`gates`, `red_gates`: cause → count) | the same cause twice |
| controller share of tokens (`controller_token_share`) | rising |
| rule delivery, editors that loaded the rule files (`rule_delivery`: loaded / editors) | below 100% of editors ([rule-delivery](rule-delivery.md)) |

A review that finds nothing is an alarm, not a pass.

## 10. Review of the architecture, on request

Ask a fresh session with nothing added, neither criteria nor a form for the answer:

> Please review the architecture of this application and tell me what the fundamental structural problems are, not the symptoms, and what you recommend.

This was tried on four old states of two applications against what was rebuilt in them later. The sentence named 4.3 of the later rebuilds per run on three states of 22,000 to 48,000 lines; a skill with a fixed report form and two readers 2.5; a page of instructions 2.2. No problem named was found wrong by reading. So there is no skill for it.

- **Run it twice**, in two fresh sessions, and compare: what both name comes first.
- **It does not see everything.** On an application of 250,000 lines it named two to three of fifteen; cutting it into parts hardly helped.
- **You decide** which problems are wanted as they are; record the reason where the project keeps its decisions.
- **A rebuild is complete with three things:** one owner for the fact, the rule or the job; the old way removed, because agents copy the code they find; and a check that fails when somebody goes around the owner ([checks](checks.md#4-keep-a-decided-structure)).

For an area that keeps producing small bugs, the skill `find-faults` starts from the faults instead.

**For one kind of structural fault there is a question that finds it without a known bug:** a rule of the domain that is decided in several places. Ask a fresh session about one area:

> Which limit, deadline or condition of the domain is written in more than one place, and do the places still agree? Search for them; give file and line, the difference, and what a user would see.

Tried on two applications beside the brief of `find-faults` on the same area: of 18 places it named as drifted apart, 16 were confirmed in the code; twelve of them the other brief had not named. Many are small, so you decide which are worth one owner (STRUCT-07).

## 11. When an area is done

A review always finds something, so "until nothing is open" never ends. An area is done when two fresh readers with the brief of `find-faults`, who do not know of each other, name no fault that loses, falsifies or hides a user's data, opens it to somebody without the right, or keeps the user from their work.

A smaller or rare fault may stay open only after four questions with a clear no:

1. Does it cross a border: rights, another customer, case or person, secrets, the activity log?
2. Does it let input from outside through unchecked?
3. Does it make a check useless that another place relies on?
4. Does somebody lose data without a message?

A yes or a "not sure" to one of the first three is repaired now, because that is how several rare faults become one hole. A yes to the fourth is not left open either, but it is solved in the shared rule or by a simpler flow, not by a special case; if that does not work, the owner decides. Each fault that stays has one line in the bug ledger with the four answers. Before a release a fresh reader reads the whole list at once and asks which of them add up.

- **After two rounds of repair and reading without that result, stop.** The faults then have a cause that single repairs do not reach: go to section 10 or to the causes of `find-faults`, and let the owner decide.
- **Ask an area this when a feature is to touch it or when it keeps producing bugs,** not all areas at once.
- **Do not read a whole code base against rules to find faults.** In one application that gave about a thousand findings, of which roughly one in eight could reach a user; the question above gave 28 that mattered in two areas, for a small part of the cost.
- **An order "no feature until everything open is done" needs this end beside it,** or every reading extends it.

Not proven yet: no project has reached this end so far. Two readers of the same area shared only 10 of 28 faults, so two silent readers do not mean that nothing is left.

## 12. Before a rebuild

A better structure on paper is no reason to rebuild. Code that has been repaired many times knows things that stand in small rules and numbers, and a new design loses some of them without saying so.

- **Write down situations first:** what the user does, what happens around it, and what they must then see. The faults that were repaired before belong to them, and new ones from a normal day, written by a fresh agent that does not know the design.
- **Play the same situations through today's code and through the design,** step by step, by a fresh agent. Where the design is silent, that counts as open, not as good.
- **Rebuild only if the design wins** and what it breaks is acceptable to the owner. Say before the comparison what winning means.

Tried once (2026-12-30), on a part that had been repaired six times. The design decided everything in one place, which the code did not, and was still worse: the code held 12 of 18 situations, the new design no more than that even in the kindest reading, and at least three that work today would have broken. Four agent sessions showed that before anybody wrote code. Two more designs were compared with the code from before the six repairs: they held 6 and 6 of 12 new situations, that code 5 or 6, the repaired code 6 as well. The repairs had solved the situations that were known, and neither they nor a new design solved the others by the way. So the effort goes into finding situations, in the running application and not ahead of it: nine lists of 15 situations that fresh agents wrote from the order alone, before anything was built, named at most one of 15 faults that came later. They had the subject and missed the moment.

## Sources

The lessons above were distilled from real runs; the run reports are project-specific and stay private.
