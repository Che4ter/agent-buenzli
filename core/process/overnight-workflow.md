> **Status (2026-12-22):** current — draft v0.2, distilled from one project's unattended plan chains (sequential, later with parallel task lanes).

# Overnight workflow: an unattended plan chain

How to run several reviewed plans one after another without a human watching, so
the owner steers by answering files instead of sitting next to the run. It puts the
**plan** (writing and review), **execution** and **merge** stages of
[working-with-agents](working-with-agents.md) into one script.
**working-with-agents is canonical**: task size, model routing, fix-round caps,
the definition of done, gates and flakes are defined there, and the template
follows them. Where this file seems to differ, working-with-agents wins.

Template: [`harnesses/claude/templates/workflow/plan-chain.js`](../../harnesses/claude/templates/workflow/plan-chain.js)
and its ledger tool [`wf-status.mjs`](../../harnesses/claude/templates/workflow/wf-status.mjs); test:
`scripts/test/workflow-template-test.sh`. Copy both files, fill every `<...>`
placeholder (the script refuses to start while one is left), keep the args file of
every launch.

Optional launch arguments beyond the placeholders:

- `max_lanes` (default 1): implementer lanes, section 2.
- `max_agents`: an agent-call budget per launch. Past it every call except the
  `checkpoint`, `status` and `park minors` ones returns `blocked` with `agent
  budget reached (<N> calls); relaunch to continue`, so the chain stops with a
  checkpoint and the next launch resumes from the status ledger. A review the
  budget stops never counts as a pass: it is never recorded, and a relaunch runs it
  again. Unset means no budget.
- `final_review_model` (per plan, default `opus`) and `final_review_focus` (per
  plan, default empty): the model of the whole-branch review, and a line put at
  the start of its prompt that names what this plan most needs checked.
- `needs` (per plan, a list of ids of earlier plans, default empty): the plans this
  one builds on; section 1, "A blocked plan is parked".
- `retry_parked` (a list of plan ids): plans parked in an earlier launch that this
  launch runs again. An unknown id in either list is refused at the start.
- `decisions_dir` (default `docs/decisions`): the folder of the decision records,
  one `<number>-<slug>.md` each; section 6 looks up the next free number there.

## Requirements and harness

- The template runs only in the **Claude Code Workflow** harness. The file is the
  body of an async function: the harness reads `export const meta`, provides the
  globals `agent(prompt, {label, phase, model, effort, schema})` (a
  schema-checked result, or `null` when the call failed or was refused), `args`,
  `log`, `phase` and an optional `budget`, and a top-level `return` ends the run.
  Plain `node` rejects the file as a module; the test parses it the way the
  harness does.
- The model aliases `haiku` / `sonnet` / `opus` stand for the cheap, mid and
  strongest tier (working-with-agents section 8).
- The prompts assume git, node, bash and GNU `cp --reflink`.
- Sections 3, 4 and 8 describe this harness: agent calls that return `null` when
  refused, no file writes from the script, a replay cache keyed on the args.
  With another orchestrator, for example a shell chain of headless sessions
  (working-with-agents section 5), the rules hold but the mechanics differ: the
  controller writes the ledger itself, and a limit shows up as an exit status,
  not a `null`.
- The controller here is a script, not a model, so controller rotation
  (working-with-agents section 5) does not apply: its context does not grow.

## 1. Shape of one run

```
checkpoint (answers, HOLD)
for each plan, in order:
  setup ─ plan ─ plan review (≤3) ─ tasks ─ gate ─ final review (≤3) ─ drift audit ─ finish ─ [pre-merge gate] ─ merge ─ checkpoint
                                     │                  └ fix wave per round
                                     └ per task: implement ─ review ─ fix rounds (≤3, delta re-reviews) ─ minor fixes [─ lane merge]
on a blocked plan: park it, a checkpoint, then the next plan
on a fatal stop, and at the end when plans are parked: a checkpoint that publishes the reasons
```

- **Plans run sequentially** on one integration branch; each plan has its own
  branch and worktree (outside `.claude/`, so nested instruction files load).
  The harness may still give an agent the main checkout's `CLAUDE.md`, which can
  be older; the prompts say that the worktree's one wins and is then read once,
  in full. A plan may start with whole-codebase review passes that only write
  findings into the bug ledger; its plan then fixes them.
- **A blocked plan is parked.** When a plan stops on its own content (a task, a
  review, a gate or the finish step it cannot pass, an owner-only question), its
  branch and worktree stay, the ledger gets a `parked` record, a checkpoint
  publishes the reason, and the next plan starts from the integration branch,
  which does not hold the parked plan. "BLOCKED" below means this.
  - A plan whose `needs` names a parked plan is parked too, without an agent call,
    and so is a plan that needs that one. **A plan without `needs` runs**: the
    script cannot know that it builds on the parked one, so list every plan it
    depends on. `from` skips plans unchecked: a `needs` on a skipped plan counts
    as met.
  - **A dependency that appears during the run** (an applied answer or order can
    create one) comes from the checkpoint: it writes `<plan> needs <plan>: <why>`
    to `DEPENDENCIES.md` in the run folder and returns the lines where neither
    plan is merged, so a relaunch gets them too. It counts like `needs`, but
    may name a later plan: the plan is then held until that one has run. An
    unknown id, a plan that names itself and a line that would close a cycle are
    reported in the run result and ignored.
  - While plans are parked, the planner and the plan reviewer are told their ids;
    a plan that builds on one of them returns blocked.
  - Later plans leave the open bug-ledger entries of parked plans alone.
  - **A fatal stop ends the chain**, because its cause would hit the next plan too
    or the integration branch is in doubt: a dead agent, a usage limit after all
    retries, the agent budget, setup, the merge (from its `merge_started` record
    on), an integration gate, a failed checkpoint, or a run folder that cannot be
    written. The script sets that flag where the stop happens and never reads it
    from the reason's text. `HOLD` also stops the chain.
  - A relaunch keeps a parked plan parked. `retry_parked: ["<id>"]` runs it again:
    setup first merges the integration branch into its branch (a code conflict
    stops at setup), then the plan resumes from its ledger, and the plans parked
    only because they need it run after it. Once the retry has started, further
    relaunches resume it without the argument. In that merge the integration
    branch keeps its question numbers; a duplicate number of the plan moves.
  - With two or more lanes a blocked lane commits its owner question and bug
    entries on its lane branch, which stays unmerged. The `parked` record names
    the kept lanes (branch and worktree), the checkpoint reads the questions and
    bug ledgers on them too, and an answer is applied on the branch that holds
    the question.
  - Every checkpoint, also the first of a relaunch, rebuilds the section "Parked
    plans" of the published questions from the status ledgers
    (`wf-status.mjs parked <runs folder>`), so a relaunch never drops it.
- **A plan id is used once per run folder.** The status ledger is named by it, so a
  later plan with the id of an earlier one would inherit its finished tasks. The
  script sees that by the recorded branch, runs nothing for the plan and says so.
- **Setup** is one cheap agent per plan: it merges the default branch into the
  integration branch when that moved (a conflict blocks), creates the worktree,
  builds, and reads the status ledger (section 3), so resume costs no extra
  agent. It links a folder of installed packages from another checkout only when
  the two lock files are equal, else it installs (working-with-agents
  section 5).
- **Plan writer** follows working-with-agents section 3 and returns the task list
  with lane metadata: `kind` (`feature`/`fix`/`mechanical`), `files` (every path
  or glob the task touches) and `after` (real dependencies only). It always runs,
  also on resume, because the task list exists only in its return value; on
  resume it re-reads the committed plan.
- **Plan review** on the strongest model checks the plan and the lane metadata: a
  missed file or dependency, or `mechanical` on a task that needs judgement, is
  an important finding. Up to 3 review rounds with a revision between them; every
  revision is reviewed (from round 2 as a delta re-review). **If round 3 still
  has a critical or important finding, the plan stops before task 1** (BLOCKED:
  plan review). Its findings become numbered owner questions on the plan branch,
  which the checkpoint publishes with the parked plan; a
  reviewer that dies twice stops the chain. The owner resolves it, before a relaunch with `retry_parked`, by
  editing the plan and recording a `plan_review` record with verdict `owner` and
  a reason, or by answering the questions: the planner and the reviewer of the
  retry follow the answers. Once the review passes, or the recorded verdict is
  `owner`, the script has the questions that are still open ticked. A fresh launch skips the plan review
  when the recorded verdict is `pass` or `owner` and either the plan blob is the
  same or every task of the returned plan is done.
  Round 1 failed in every measured plan; it is the cheapest place to catch wrong
  names.
- **Tasks** follow working-with-agents section 4: a fresh implementer with the
  definition of done in its brief, a task review (a report without both result
  lines or the revert check is an important finding), ≤3 fix rounds with delta
  re-reviews, then BLOCKED; minors are fixed right after the review. The review
  and each delta re-review get the implementer's summary (or the fixer's) as a
  claim to check, between markers. A green static check it quotes for the same
  commit, with a clean tree, is not repeated (working-with-agents section 4,
  also for where the mutation pass runs).
- **Full gates per plan:** one after the tasks (the plan gate), and the
  pre-merge gate (working-with-agents section 6) whenever the plan branch moved
  after the last full gate (fix waves, the drift report, ledger lines). A
  final-review or drift fix wave itself reruns only the tests of the files it
  touched plus the static checks. Task agents never run the full gate. The head
  the last full gate passed on is recorded in the status ledger; the merge
  refuses any other head.
  The gate agent runs each command once and reports. On red it may fix only a
  failure in this plan's own code: it reruns only the failing part, then the full
  command once, at most 2 fix rounds, then BLOCKED; a failing test the plan did
  not touch follows the flake rule. Its fix commits are listed in the result and
  get one review before the run goes on. A red gate on a busy machine: "Load or
  fault" in working-with-agents section 6.
- **Every fix commit is reviewed before the merge.** When the review of gate-fix,
  finish-fix or integration-fix commits fails, one agent fixes the findings, one
  re-review reads all commits with the open findings, and a new full gate runs;
  a second failure, or a failed review of that new gate's own fixes, is BLOCKED.
  A step that can commit (gate, drift fix, finish, these fixes) returns its
  commits also when it blocks; the ledger keeps those without a passed review,
  the next launch reviews them first, and the merge step refuses while one is
  open (section 3). **The report is not the proof:** an agent whose evidence was
  rejected, or that died after a commit, can leave commits nobody names. The head
  before each gate is recorded by git, and the ledger tool lists what the gate,
  drift and finish steps committed from the recorded heads. When the merge step
  gets such a commit back from it, the commit has the same review (one fix, one
  re-review, a new full gate), then the merge is tried again, at most twice; a
  minor of that review is parked. After an integration gate a small agent lists
  the commits since the merge for the same purpose.
- **Final review** of the whole branch on the strongest model, ≤3 rounds; a later
  whole-branch round checks the previous findings in depth and scans only for
  critical or important bugs. After a round with minors only, the next round is a
  **delta re-review** of that fix wave by the mid-tier model: the findings are
  fixed, nothing that worked before is lost (the two questions of
  working-with-agents section 4), no test or check is weaker. A critical or important
  finding of a delta is fixed inside the loop, and the round after it is a whole-
  branch one again, as after any such finding. A whole-branch round also lists
  the open bug-ledger entries this plan owns, so the fix waves fix them under
  review. A critical or important finding left after round 3 stops the plan
  before the merge (BLOCKED: final review).
- **Drift audit** (required, working-with-agents section 4) over the whole
  codebase: duplicates, new functions without callers, ratchet and baseline
  counts, patterns one task introduced that others copied. Its important
  findings get a fix wave and a delta review; still open, BLOCKED.
  For the drift audit and the final review, a point the owner-questions ledger
  lists as "chose ..." is no finding; a defect in what was built for it is.
- An optional acceptance step (for example mockup parity with a verdict file the
  script checks) sits after the plan gate.
- **Finish** (before the pre-merge gate decision): fixes the minors left after
  the final review (section 7; one it cannot fix makes the plan BLOCKED) and checks that the bug-ledger entries
  this plan owns are ticked. A minor that can be done only after the owner
  answers a "chose ..." question is not fixed: the step returns it in
  `waits_for_owner` with the question number, and the script records it in
  `PARKED-MINORS.md` and goes on. An entry without a whole question number, or
  without saying whether the question is OWNER-ONLY, stays open like any minor.
  A minor that waits for an OWNER-ONLY item stops the plan. A bug, a missing
  test or a rubric breach never waits. A code change here is reviewed, and the moved
  head triggers the pre-merge gate. Minors that the reviews after it find
  (finish-fix, gate-fix) get one more finish pass; minors still open after the
  second pass are parked (section 7) and the plan continues to the merge.
- **Merge** changes no code: the script first writes a `merge_started` record,
  then the merge step checks, before any merge, that the plan branch head
  (`git rev-parse`) is the recorded gate head and that `wf-status.mjs unreviewed`
  exits 0 and prints nothing (it exits 2 when it cannot read the ledger or the
  repository, a ledger line is broken, or the repository holds none of the
  commits the ledger names), merges into the integration branch with `--no-ff`, reports whether
  the merged tree equals the gated tree (if not, after a resolved ledger
  conflict, the full gate runs on the integration branch with evidence), and
  writes the plan's HANDOVER as a docs-only commit on the integration branch.
  The script checks the merged branch head against the gate head itself, and
  writes the `merge` record only after the integration branch passed its gate
  (or needed none). If a merged head ever differs from the gate head, the run
  stops and names the recovery for that merge commit. A revert does not
  un-merge (the branch head is still the second parent of the merge commit), and
  the run never pushes the integration branch, so the recovery is a reset that keeps the
  owner-answer commits the checkpoint made after the merge (they are already
  listed in `APPLIED-ANSWERS.txt` and would not be applied again):
  `old=$(git rev-parse HEAD); git reset --hard <merge commit>^1;
  c=$(git log --reverse --format=%H --grep '^checkpoint: apply' <merge commit>..$old);
  [ -z "$c" ] || git cherry-pick $c`, then relaunch. If the cherry-pick stops with
  a conflict (an answer touches a question the un-merged plan itself added),
  resolve every conflicted file the same way: keep the lines from before the
  merge plus the answer's own changes (its ticks and its new decision-log and
  bug-ledger entries), drop the lines the plan itself added (they come back with
  the re-merge), `git add`, `git cherry-pick --continue`. After the re-merge, tick
  the plan's questions by hand with the answers already logged. Do not answer
  them again in a new answer file, and never remove the old file from
  `APPLIED-ANSWERS.txt`: either would log the same decisions and bug entries
  twice. (Re-ticking by hand is simpler than dropping the answer's entries and
  re-answering: every entry stays logged exactly once, and nothing is applied a
  second time.) If the owner pushed the integration branch, the plan leaves
  this run: the owner reverts or keeps the merge, gates and re-merges by hand,
  and appends a `merge` record (`node wf-status.mjs append <status.json> <repo>
  '{"plan":"<id>","step":"merge","int_gate":"owner"}'`), so the relaunch skips
  the plan. A minor found after the merge
  (integration gate-fix review) is parked (section 7).
- **A plan counts as merged only with that `merge` record.** Git shows a plan
  merged when its branch head is the second parent of a merge commit on the
  first-parent history of the integration branch (`git branch --merged` would also
  list a branch without commits); so setup merges the default branch into it with
  `--no-ff`, as a fast-forward would drop earlier plan merges from that history.
  If git shows the plan
  merged but the record is missing, a relaunch recovers only when the ledger
  has this run's `merge_started` record (the merge agent died after `git merge`,
  or the integration gate went red; the record is written before the merge, and
  the merge is refused if that write fails). A merge the run did not start stops
  for the owner with both options named: append a `merge_started` record (the
  relaunch then accepts the merge only if the merged head is the gated head), or
  undo it with the reset above. A merge that
  was reverted stops with the same recovery. Recovery
  checks the merged tree, reviews every commit on the integration branch after
  the merge commit except the HANDOVER and the checkpoint's `checkpoint: apply`
  answer commits (an earlier launch's gate fixes, so a rejected fix is never
  accepted by a later green gate) and every commit the ledger holds as
  unreviewed, gates the integration branch if the tree
  changed or such a commit exists, writes a missing HANDOVER, and only then records the merge. Open
  minors from the ledger are loaded first: a recovery records the merge only when
  a reviewed integration commit fixes them.
- **Merge authority.** The chain merges plans only into its integration branch;
  that needs no merge authority. Merging the integration branch into the default
  branch needs the owner's merge authority (working-with-agents section 4): the
  chain never does it, and its last checkpoint reports AWAITING-MERGE.

## 2. Task lanes (parallel worktrees)

- **Default one lane** (`max_lanes: 1`, working-with-agents section 5): tasks run
  one after another in the plan worktree. Two lanes are an option only when
  nothing else shares the usage limit and the lanes share no files (the scheduler
  below enforces the second condition); watch load and database timeouts.
- With more lanes, a task starts in its own lane when its `after` tasks are
  merged, its files are disjoint from every running lane and every earlier
  unmerged task, and no earlier serialised task is pending. Overlap is judged by
  static glob prefix (conservative).
- **Shared files serialise.** A task touching the router or entry file, the
  dependency manifest or lock, linter config, config, migrations, check baseline
  and ratchet files, translation catalogues, the ledgers or instruction files, or
  with an empty `files` list, runs alone in the plan worktree once everything
  before it has merged.
- Each lane: its own worktree and branch from the plan branch head, build caches
  copied in, **its own small test database** (per-worktree name suffix and a
  small connection pool; check the database's connection limit against lanes ×
  pool size), its own ports and its own temp folder (`TMPDIR` set per run before
  the suite starts and removed after it): a test that looks at a shared resource
  sees the other lanes' files, and `async: false` isolates only inside one run.
  Lanes run only targeted tests.
- **Lane merge strictly in task order**, by one mid-tier agent: rebase the lane
  onto the plan branch, then fast-forward. Append-only ledgers: keep both sides,
  except in the owner-questions ledger, where an item is identified by its number
  and its question text (an answered copy only appends the answer). The same item
  on both sides keeps one copy, the ticked one if one is ticked (both sides would
  leave a second, unticked copy that the next checkpoint publishes as open again);
  the same item ticked on both sides with different answers is an owner conflict
  and stops the plan. Items with different text are different questions, even
  with the same number or both `pending`: keep both and give the incoming side's
  duplicate the next free number, so numbers already on the receiving branch stay
  stable.
  The plan merge uses the same rule.
  Generated files (translations, baselines, ratchets): take the plan side and
  regenerate; a ratchet count may only fall. Any code conflict: abort, keep the
  lane branch, block. Then build, run the static checks and the task's tests on
  the merged code. Branches are deleted with `-d`, never `-D`.
- If one lane blocks, the run waits for the running lanes to finish (their work
  stays resumable) and then stops the plan; a lane that dies meanwhile makes the
  stop fatal.

## 3. Status ledger and resume

- The **status ledger** is this script's form of the controller ledger in
  working-with-agents section 5. It lives in the shared run folder, not in the
  worktree, and records steps, task states, review verdicts and rounds, heads,
  minors left, gates (with the head each gate passed on; an integration-branch
  gate is a separate `int_gate` record and never replaces the plan gate head)
  and pauses. Open minors of the post-implement steps (final review, drift,
  gate-fix reviews) are saved as a `minors` snapshot record and reloaded on a
  relaunch, together with the minors left by tasks and by lanes awaiting their
  merge and the plan review's minors (saved right after the review),
  so skipping the step that found them never drops them.
  Out-of-scope findings stay in the bug ledger. (The
  *bug ledger* and the *owner-questions ledger* are repo files; section 6.)
- After each step the script queues a record; one cheap writer agent at a time
  runs the ledger tool verbatim (the script cannot write files). Records go to
  `<plan>-status.jsonl`, **append-only and the source of truth**; the tool
  rewrites the folded `<plan>-status.json` next to it. A record carries the head
  an agent returned; `@<branch>` (resolved when the writer runs, so possibly
  later) is only a fallback. Records dropped after three failed writes are
  reported as a ledger gap in the run's result.
- A **fresh launch** reads the ledger in setup and verifies it against git: a
  task counts as done only if a commit whose subject starts `<plan> Task N:` is
  on the branch (an anchored match: plan `P1` never counts commits of plan `XP1`)
  and its recorded head is still an ancestor. Done tasks get **no agent call**;
  an implemented but unreviewed task (on the plan branch, or on its lane branch)
  goes straight to review; a finished but unmerged lane goes straight to the lane
  merge. Gate, final review and later steps are skipped only when no task ran in
  this launch and the ledger's last post-implement head equals the branch head.
  A record with `fixed: true` after the last gate record marks a gate as owed: the
  relaunch runs the pre-merge gate even if everything else is skipped, so a
  pre-merge gate that stopped never turns into a merge without one.
- **Unreviewed commits.** A step that blocks, or whose commits fail their review,
  leaves one record `{"step":"unreviewed","commits":[...],"what":"finish-fix"}`;
  a passed review writes `"step":"reviewed"` with the same fields. A relaunch
  reviews every commit without a later `reviewed` record before it plans or
  gates. An agent that died returned nothing, so `resume` also lists the commits
  after the last reviewed head that change more than Markdown and carry no task
  subject (a task's own review reads those), and every commit since the
  `gate_start` record of a gate that never ended, whatever its subject. `resume`
  and `unreviewed` also list the commits of finished gate, drift and finish steps
  that git shows and no review record names; for drift and finish, commits that
  change only Markdown are left out. A commit that is on no branch any
  more is dropped. An owner who has read such a commit closes it by appending a
  `reviewed` record (`node wf-status.mjs append`, before the relaunch). A
  broken ledger line (an interrupted write) is repaired or removed by hand,
  after checking which record it was.
- **After a blocked lane, prefer a fresh launch from the ledger** (the same
  args plus `retry_parked`) over replaying the harness journal. A journal replay re-dispatched a lane
  task into a lane worktree that the coordinator had already removed; the fresh
  launch rebuilt state from the ledger and git. The replay cache
  (working-with-agents section 5) stays an optimisation, never the resume
  mechanism.
- **Coordinator plan edits.** Editing tasks that have not started is fine between
  launches; append a `plan_review` record with verdict `owner`, the new plan blob
  and the reason, so the next launch does not rerun the plan review for it.
- **Metrics.** Each checkpoint writes `<plan>-metrics.json` from the ledger
  (tasks, fix rounds, gates, review rounds, pauses); token and cost fields are
  added from the transcripts afterwards (working-with-agents section 9): the
  workflow script records no tokens.

## 4. Usage limits and refused calls

- Every agent call goes through one wrapper. It waits and retries with bounded
  backoff (15, 30, 60, 60 … minutes; about 8 retries, longer than the usage
  window) on an error that names a limit, a `blocked` result whose summary uses
  the harness's limit wording (a usage limit with a reset time), or a `null`
  result. A `null` with no tokens spent is a refusal and gets the full retries;
  any other `null` gets one. An agent that ends without its structured result makes
  the harness throw; that call is repeated once too, without a wait. An exhausted
  token budget is never retried.
- **A limit in the task's own domain is never retried** ("upload size limit
  exceeded" in a summary is a real block): the patterns match harness wording
  only, and the test pins that.
- Each pause is logged and recorded in the ledger. Without a timer in the
  sandbox, the wrapper falls back to an agent that runs `sleep` in Bash: the only
  sanctioned sleep, a deliberate exception to "never sleep-poll"
  (working-with-agents section 4), in calls of 110 seconds. Check on the first launch that a timer exists:
  a wait line followed by an immediate retry means it does not, and only the
  retry count protects the run.

## 5. Gates are judged by exit codes

- The gate result schema requires, per gate command, the **exit code** and the
  verbatim summary and timing lines copied from the log. The script rejects
  `done` without them (or with a nonzero exit or a failure count), retries once
  with the reason, and blocks on the second rejection. A gate that silently did
  not run looks exactly like a green one. Every prompt says: judge a command by
  its exit code, not by how its output reads.
- **No single wait above 110 seconds.** Claude Code's Bash tool moves a call to
  the background after 120 seconds unless the call names a longer timeout; an
  agent that then ends its turn reports without the result. A wait of several
  minutes can also outlive the agent's prompt cache. A command that can take
  longer, usually the gate, runs in the background with its output in a log file
  and its exit code in a second file; the agent waits for the process in calls of
  at most 110 seconds and reports only when the exit code is there, also when a
  call was moved to the background all the same. The ground
  rules of every prompt say so, and the gate prompt shows the form.
- Each gate command carries its own patterns for the two lines. Tested examples
  (`scripts/test/workflow-template-test.sh`):

  | Runner | Summary line | Timing line |
  |---|---|---|
  | ExUnit | `^Result: [1-9]\d* passed\|^(\d+ \w+, )*\d+ \w+, 0 failures` | `^Finished in ` |
  | pytest | `^(=+ )?\d+ passed` | ` in \d+(\.\d+)?s` |
  | go test | `^ok\s` | `\s\d+(\.\d+)?s$` |
  | Gradle | `^BUILD SUCCESSFUL` | `^BUILD SUCCESSFUL in ` |
  | cargo test | `^test result: ok\.` | `finished in \d` |

  A `\|` in this table is a plain `|` in the pattern. ExUnit prints the `Result:` line since
  Elixir 1.20, the other form before. For Go the gate command needs `-count=1`
  (`go test -count=1 ./...`): without it a second gate is answered from the test
  cache, shows `(cached)` in place of a time, and the script refuses it.

## 6. Owner questions, checkpoints, HOLD

- **Cheap, reversible choices are decided, not asked.** The agent picks the
  option closest to the spec and decisions, appends it to the owner-questions
  ledger with the reason, commits and continues.
- **Owner-only questions are never decided by an agent** (UI copy, policy,
  product behaviour, and any choice that is not cheap to reverse;
  working-with-agents section 5). The agent appends the question with its options
  and a recommendation, marked `OWNER-ONLY`, and builds nothing that presumes an
  answer. If the task cannot finish without the answer, it returns blocked; the
  plan stops at that task (running lanes finish) and is parked, and the checkpoint
  publishes the question.
- An out-of-scope bug goes to the bug ledger with an owner plan.
- **Checkpoints** (one mid-tier agent each) run before the first plan (this one
  also creates the integration branch and its worktree when they are missing), after
  every merge, after a parked plan, and once when the run stops or ends with
  parked plans, which it lists with branch and reason. Each one works in a shared folder
  that is its own git repo: it commits the status ledger, pulls (never with
  autostash; it pulls and pushes only when the folder has a remote; a step that fails
  is returned with `done: false`, tried once more and then ends the chain, since a
  `HOLD` or an answer may be unread; only the metrics may fail without that), applies every
  new answer file (tick each answered item: leave the question line unchanged, tick it and append ` -> <answer>`; record new decisions,
  turn rejections into bug entries with an owner), applies its orders (below), publishes the still open
  questions with the integration head (OWNER-ONLY first, and the stop reason when
  the run stopped), commits (and pushes) the shared repo, and stops cleanly if a
  `HOLD` file exists. The owner answers from anywhere, in a new answer file.
- **A new decision record takes the next free number over the integration branch
  and every plan and kept lane branch** (the checkpoint's prompt holds the
  command). An unmerged branch may hold the highest number.
- **Orders add work during a run.** An answer file may also hold a line
  `ORDER <plan id>: <text>`, with or without answers beside it. The checkpoint
  writes it to the bug ledger as an entry owned by that plan (on the plan's
  branch when it has one, else on the integration branch), so the plan fixes it
  like any open entry, and marks it as applied in `APPLIED-ANSWERS.txt`, so it
  is written once. An order without a plan id, for an unknown plan or for a
  merged one is reported with the answers that were not applied, and not marked.
  The text is data for the ledger; the checkpoint never runs it.
- **Question numbers of parked plans are qualified.** A parked branch and the
  integration branch number on independently, so two questions can both be 12.
  The parked one is published, and answered, as `P1/12`; an integration question
  that shares its number as `<integration branch>/12`. The answer to `P1/12` is
  applied on P1's own branch or the kept lane branch that holds it (after the
  merge, on the integration branch), to the
  question with the text published as `P1/12`, never by the number: a retry or
  the merge may renumber it. A plain 12 that fits several questions is applied to
  none: they stay open and the checkpoint reports it. Lanes number on
  independently too: a "pending" or repeated number of one plan is published
  under the next unused one. An answer that
  matches no question is reported too and not marked as applied, so a later
  checkpoint tries it again; `APPLIED-ANSWERS.txt` lists a file alone on its line only when all its
  answers are settled, else file and number per applied answer.
- Keep the question list short and with recommendations (working-with-agents
  section 5): bulk answers are weak decisions.

## 7. Findings are never dropped

- Severities: a bug or a rubric breach is important, never minor. A missing test
  alone is minor: one fix, no second review. A test that cannot fail is important
  when it stands for a promise about data or rights. Minor is also wording, naming,
  comments, docs, formatting.
- **Every finding is fixed; none is parked** (working-with-agents section 4), except minors parked as below
  and a minor that waits for the owner's answer (section 1, Finish).
  Minors are fixed by a fix pass right after the task review, in the final fix
  wave, or in the finish step (whose code changes are reviewed and gated). A
  finding the finish step cannot fix is never dropped: a critical or important
  one makes the plan BLOCKED with the finding listed, a minor is parked (below);
  nothing is deferred to a later plan. Only out-of-scope findings (bugs
  outside the plan, and what a delta re-review notices in unchanged code) go to
  the bug ledger with an owner plan.
- **Parked minors** (besides a waiting minor, the one exception to "none is parked" above). Minors still open after the second finish pass, or found by
  the reviews after the merge, do not stop the chain: the script appends them to
  `PARKED-MINORS.md` in the run folder (outside the repo, so no head moves; heading
  `# Parked minors: owner triage`, one `- [ ]` line per minor with the plan, the
  step and the fix hint) and the plan goes on. The owner triages the file after the
  run; a stop on a wording nit would cost a whole relaunch. The minors stay in the
  `minors` snapshot until the park call reports done, and its status record
  (`parked_minors`) carries the lines. If the park call fails, the chain stops
  with the minors listed, so nothing is lost.
- Each plan's first tasks are the open ledger entries it owns that section 11 of
  working-with-agents does not let stay open; the planner writes `stays: <why>` in
  place of the owner of the others, so no later step counts them. An entry that
  starts with `owner ->` is the owner's own order and always a task. The final review
  lists the rest, so they are fixed under review before the merge. An old fault that
  the run itself finds is judged in the same way: the final review leaves out what
  may stay, and the finish step writes `stays: <why>`.
- For each important finding whose class no check catches, the final fix wave
  adds a "check spec" ledger item or records "review-only: why".

## 8. Product-owner overrides

- An owner ruling that changes how a plan treats findings, scope or models is a
  **named prompt constant** (date, plan id, what it overrides), applied by plan
  id to exactly the prompts it changes. It never edits shared prompt text, so
  other plans and the replay cache keep their meaning. It reaches a run only at a
  fresh launch.

## 9. Lessons from the runs

Only the lessons that are new here; the rest are in working-with-agents.

- **Never `git stash` in lanes, also not `--autostash`.** The stash stack is
  shared by every worktree of a repository. An agent's `stash` plus `pop` in one
  lane broke that lane (an untracked file was not stashed, the pop applied other
  changes), and the automatic permission check blocked the repair, so the plan
  stopped for the human. Every implementer and fix prompt forbids stash; to set
  work aside, a WIP commit in the agent's own worktree.
- **A new check added by one task can flag code of an earlier task at lane
  merge.** The merged code then fails the new check although each lane was green
  alone. The merge agent blocks with the details; the coordinator fixes the
  earlier code by hand (a coordinator-sized fix), then relaunches. The plan
  writer now puts a check task before the code it guards, or makes it fix the
  existing hits.
- **Do not change a running run mid-task.** No edits to the script, the args or
  the instruction files the agents already loaded; wait for a boundary (a merge, a
  checkpoint, a block) or ask the owner. Plan edits for tasks that have not
  started are fine between launches, with a ledger record (section 3).
- **A review cap that does not stop is a silent pass.** An earlier version went
  on after a failing third plan review; the template now blocks (sections 1
  and 7).
