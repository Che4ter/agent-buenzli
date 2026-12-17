export const meta = {
  name: 'plan-chain',
  description: 'Run plans sequentially and unattended: plan, plan review, tasks (optionally in parallel lanes), gate, final review, drift audit, merge into the integration branch, checkpoint (publish open owner questions, apply answer files, stop on HOLD); a status ledger makes a fresh launch skip finished work',
  whenToUse: 'An unattended overnight chain of reviewed plans on one integration branch',
  phases: [
    { title: 'Setup' },
    { title: 'Plan' },
    { title: 'Implement' },
    { title: 'Gate' },
    { title: 'Final review' },
    { title: 'Merge' },
    { title: 'Checkpoint' },
    { title: 'Status', detail: 'status ledger writes and usage-limit waits', model: 'haiku' },
  ],
}

// Template (harnesses/claude/templates/workflow/plan-chain.js). Process: https://github.com/Che4ter/agent-buenzli/blob/main/core/process/overnight-workflow.md,
// which follows https://github.com/Che4ter/agent-buenzli/blob/main/core/process/working-with-agents.md; where they seem to differ, working-with-agents wins.
//
// Requirements:
// - Runs only in the Claude Code Workflow harness. The file is the body of an async function: `export const meta`
//   is read by the harness, and the top-level `return` ends the run (plain `node` rejects it as a module).
// - Harness globals: agent(prompt, { label, phase, model, effort, schema }) returns the schema-validated result,
//   or null when the call failed or was refused; args (the launch arguments); log(text); phase(title);
//   budget (optional: spent(), remaining(), total).
// - Model aliases haiku / sonnet / opus stand for the cheap / mid / strongest tier (working-with-agents section 8);
//   they and the per-step model choices are what to change for another harness.
// - The script cannot read or write files; the status ledger goes through wf-status.mjs, run by a writer agent.
// - The prompts assume git, node, bash (PIPESTATUS) and GNU cp (--reflink); adapt them on other systems.
// - Fill every <...> placeholder; the startup check refuses to run while one is left.
// Syntax and smoke test: scripts/test/workflow-template-test.sh.

// ---------- configuration (args override; placeholders in <...>) ----------
const A = args || {}
const REPO = A.repo || '<absolute path of the main checkout>'
const DEFAULT_BRANCH = A.default_branch || '<default branch, e.g. main>'
const INTEGRATION = A.integration || '<integration branch>'
const PLAN_PREFIX = A.plan_branch_prefix || 'feat/'
const LANE_PREFIX = A.lane_branch_prefix || 'lane/'
const WT_ROOT = A.worktree_root || `${REPO}/.worktrees` // outside .claude/: nested instruction files load from here
const INT_WT = A.int_wt || `${WT_ROOT}/${INTEGRATION}`
const RUN_DIR = A.run_dir || '<shared folder (its own git repo) for owner questions, answers, HOLD and the status ledger>'
const STATUS_DIR = `${RUN_DIR}/runs`
const STATUS_TOOL = A.status_tool || '<absolute path of wf-status.mjs>'
const PLANS = A.plans || [] // [{ id, slug, title, scope, review_passes?: [{ key, title, angle, model? }], review_dir? }]
const OWNER_QUESTIONS = A.owner_questions || '<repo path of the owner-questions ledger, e.g. docs/plans/OWNER-QUESTIONS.md>'
const BUGS = A.bugs || '<repo path of the bug ledger, e.g. docs/plans/BUGS.md>'
const FLAKES = A.flakes || '<repo path of the flake register, e.g. docs/plans/FLAKES.md>'
const PLANS_DIR = A.plans_dir || '<repo folder for plan files and handovers, e.g. docs/plans>'
const PLAN_FILE_OF = (plan) => `${PLANS_DIR}/${plan.slug}.md`
const HANDOVER_OF = (plan) => `${PLANS_DIR}/${plan.slug}-HANDOVER.md`
// Gate commands, each with the patterns of its verbatim summary and timing lines (see the doc, section 5, per stack).
const GATE_CMDS = A.gate_cmds || [{ cmd: '<full gate command, e.g. make precommit>', result_re: '<summary-line regex>', finished_re: '<timing-line regex>' }]
const STATIC_CHECK = A.static_check || '<static check on changed files, e.g. the linter in strict mode>'
const TEST_DB_SETUP = A.test_db_setup || '<command that creates and migrates the lane test DB (per-worktree name suffix, small pool)>'
const TEST_DB_DROP = A.test_db_drop || '<command that drops the lane test DB>'
const BUILD_CACHES = A.build_caches || ['<dependency dir>', '<build output dir>'] // copied into a lane for an incremental build
// One implementer lane by default (working-with-agents section 5); 2 only when nothing else shares the usage limit
// and the lanes share no files (the scheduler below only starts lanes with disjoint files).
const MAX_LANES = Math.max(1, Math.min(8, Math.floor(Number(A.max_lanes === undefined ? 1 : A.max_lanes)) || 1))
const LIMIT_RETRIES = A.limit_retries === undefined ? 8 : Number(A.limit_retries)
const NULL_RETRIES = A.null_retries === undefined ? 1 : Number(A.null_retries)
const LIMIT_WAIT_MIN = Number(A.limit_wait_min || 15)
const LIMIT_WAIT_MAX_MIN = Number(A.limit_wait_max_min || 60)
// Files whose concurrent edits do not merge cleanly: a task that lists one runs alone in the plan worktree.
const SHARED_PATHS = [
  ...(Array.isArray(A.shared_paths) ? A.shared_paths : ['<router or entry file>', '<dependency manifest>', '<lock file>', '<linter config>', '<config dir>/', '<migrations dir>/', '<check baseline file>', '<ratchet file>', '<translation catalogue dir>/']),
  OWNER_QUESTIONS, BUGS, FLAKES, 'CLAUDE.md', '.claude/',
]
// Product-owner overrides: one constant per ruling, applied by plan id in the prompts it changes. A ruling that
// arrives mid-run reaches a run only at a fresh launch.
const OVERRIDES = {
  // '<plan id>': 'PRODUCT OWNER OVERRIDE (<date>, <plan id> only; it overrides <which rule> in this prompt): ...\n',
}
const override = (plan) => OVERRIDES[plan.id] || ''

const TOOLCHAIN_RULE = A.toolchain_rule || '<toolchain line: how to run the project tools; the shared database and the ports this run may use; ports and processes it must never touch>'
const CONTENT_RULE = A.content_rule || '<content rule: what may never enter git (customer data, secrets); tests use synthetic fixtures>'
// Ledger conflicts (lane merge, plan merge) are resolved by one rule. Keeping both sides of the questions file would
// leave a second, unticked copy of an answered question, which the next checkpoint publishes as open again.
const LEDGER_RULE = `Conflicts only in append-only ledgers: keep both sides' lines, except in ${OWNER_QUESTIONS}, where an item is identified by its number AND its question text (an answered copy only appends the answer): the same item on both sides keeps one copy, the ticked one if one is ticked; the same item ticked on both sides with different answers is an owner conflict (abort and return blocked naming it); items with different text are different questions even with the same number (or both "pending"): keep both, and give the incoming side's duplicate the next free number, so numbers already on the receiving branch stay stable`
const NO_STASH = ' Never use git stash in any form (also not --autostash): the stash stack is shared by every worktree of the repo, so a pop can apply another lane\'s or plan\'s stash. To set work aside, make a WIP commit in your own worktree and amend or reset --soft it before your real commit.'
const RULES = `
Ground rules (binding):
- Work ONLY inside the worktree path given below; never touch ${REPO} itself or other worktrees.
- Commit with the project's commit flags; never push or pull; never merge into ${DEFAULT_BRANCH}.
- ${TOOLCHAIN_RULE}
- ${CONTENT_RULE}
- A cheap, reversible choice the spec and decisions leave open: do not stop; pick the option closest to them, append it to ${OWNER_QUESTIONS} as "- [ ] N. <question>: chose <x> because <y> (<plan id>, <short sha or 'pending'>)", commit, continue.
- An owner-only question (UI copy, policy, product behaviour, or any choice that is not cheap to reverse) is never decided by you: append "- [ ] N. OWNER-ONLY <question>: options <a>/<b>, recommend <x> because <y> (<plan id>)", build nothing that presumes an answer, commit; if the task cannot be finished without the answer, return blocked naming the question number.
- A bug outside your task's scope: append it to ${BUGS} as "- [ ] <plan id that found it> -> owner <plan id that should fix it>: <file:line> <what is wrong>", commit, continue.
- A failure in a test file this plan did not touch: rerun that file alone with its seed once. If it passes, add a sighting to ${FLAKES} (test, signature, seed, date) and continue; on its second sighting in this branch, quarantine it (the project's flaky tag plus the register entry). Never root-cause a flake in untouched code here; never retry a test green or raise a timeout.
- Before working, check what is already done (files, commits on the branch): you may be a resumed run. Continue half-done work, never redo finished work.
- Judge every command by its exit code, not by how its output reads.
`
const QUALITY = (A.quality || '<the project rubric: boundaries, reuse, size outliers, data flow, errors, tests; the same text for plan writer, plan reviewer, task reviewer and final review>') +
  "\nA finding names something to change. A note that ends in 'no issue' or 'no change needed' is not a finding; leave it out."
// Definition of done (working-with-agents section 4), for every implementer and fix agent.
const DOD = ` Definition of done: the touched area's tests green (for a bug fix, the test shown red first); ${STATIC_CHECK} run once after your last edit; both result lines (test summary and static check) quoted verbatim in your summary; every new test fails with the change reverted (a revert check), or one line why it cannot.`
// Rule delivery: never assume an instruction file reaches an agent; every prompt starts with explicit Reads.
const READS = (wt) => `Before anything else, Read with the Read tool: ${wt}/CLAUDE.md and every ${wt}/.claude/rules/*.md whose paths: frontmatter matches a file you will change, and the stack's review file (go-review.md, review.md), even if no path you change matches it. Skip a file that does not exist.`

// ---------- startup check: refuse unfilled placeholders ----------
const unfilled = Object.entries({
  REPO, DEFAULT_BRANCH, INTEGRATION, RUN_DIR, STATUS_TOOL, OWNER_QUESTIONS, BUGS, FLAKES, PLANS_DIR, STATIC_CHECK,
  TEST_DB_SETUP, TEST_DB_DROP, QUALITY, TOOLCHAIN_RULE, CONTENT_RULE, GATE_CMDS: JSON.stringify(GATE_CMDS), SHARED_PATHS: SHARED_PATHS.join(' '),
  BUILD_CACHES: MAX_LANES > 1 ? BUILD_CACHES.join(' ') : '',
}).filter(([, v]) => /<[^<>]+>/.test(String(v))).map(([k]) => k)
if (unfilled.length) return [{ plan: '(config)', status: 'blocked', why: `unfilled placeholders: ${unfilled.join(', ')}` }]
const FROM = A.from ? PLANS.findIndex(p => p.id === A.from) : 0
if (FROM < 0) return [{ plan: String(A.from), status: 'blocked', why: 'args.from names no plan' }]
let GATES
try { GATES = GATE_CMDS.map(g => ({ cmd: g.cmd, result: new RegExp(g.result_re), finished: new RegExp(g.finished_re) })) } catch (e) { return [{ plan: '(config)', status: 'blocked', why: `gate_cmds: ${String(e.message || e)}` }] }

// ---------- schemas ----------
const NUM_OR_STR = { type: ['integer', 'string'] }
const PLAN_TASKS = {
  type: 'object',
  properties: {
    plan_file: { type: 'string' },
    plan_blob: { type: 'string' },
    tasks: {
      type: 'array',
      items: {
        type: 'object',
        properties: {
          n: NUM_OR_STR, title: { type: 'string' }, hard: { type: 'boolean' },
          kind: { type: 'string', enum: ['feature', 'fix', 'mechanical'] },
          files: { type: 'array', items: { type: 'string' } }, after: { type: 'array', items: NUM_OR_STR },
        },
        required: ['n', 'title', 'hard', 'kind', 'files', 'after'],
      },
    },
  },
  required: ['plan_file', 'plan_blob', 'tasks'],
}
const FINDINGS = {
  type: 'object',
  properties: {
    verdict: { type: 'string', enum: ['pass', 'fail'] },
    head: { type: 'string' },
    findings: {
      type: 'array',
      items: {
        type: 'object',
        properties: { severity: { type: 'string', enum: ['critical', 'important', 'minor'] }, where: { type: 'string' }, problem: { type: 'string' }, fix: { type: 'string' } },
        required: ['severity', 'problem'],
      },
    },
  },
  required: ['verdict', 'findings'],
}
const STATUS = {
  type: 'object',
  properties: { status: { type: 'string', enum: ['done', 'blocked', 'skipped'] }, summary: { type: 'string' }, head: { type: 'string' } },
  required: ['status', 'summary'],
}
const SETUP = { type: 'object', properties: { ...STATUS.properties, wt: { type: 'string' }, resume_json: { type: 'string' }, merged: { type: 'boolean' } }, required: ['status', 'summary', 'wt', 'resume_json', 'merged'] }
const MERGE = { type: 'object', properties: { ...STATUS.properties, tree_equal: { type: 'boolean' }, branch_head: { type: 'string' }, post_merge_commits: { type: 'array', items: { type: 'string' } }, reverted: { type: 'boolean' } }, required: ['status', 'summary', 'tree_equal', 'branch_head'] }
const FINISH = { type: 'object', properties: { ...STATUS.properties, code_commits: { type: 'array', items: { type: 'string' } } }, required: ['status', 'summary', 'head', 'code_commits'] }
const GATE = {
  type: 'object',
  properties: {
    ...STATUS.properties,
    fix_commits: { type: 'array', items: { type: 'string' } },
    runs: {
      type: 'array',
      items: { type: 'object', properties: { command: { type: 'string' }, exit_code: { type: 'integer' }, result_line: { type: 'string' }, finished_line: { type: 'string' } }, required: ['command', 'exit_code', 'result_line', 'finished_line'] },
    },
  },
  required: ['status', 'summary', 'head', 'runs', 'fix_commits'],
}
const HOLD_STATUS = {
  type: 'object',
  properties: { hold: { type: 'boolean' }, hold_reason: { type: 'string' }, applied: { type: 'array', items: { type: 'string' } }, open_questions: { type: 'integer' }, summary: { type: 'string' } },
  required: ['hold', 'summary'],
}
const blocking = r => r && r.findings.some(f => f.severity !== 'minor')
const fmt = r => (r ? r.findings.map(f => `- [${f.severity}] ${f.where || ''}: ${f.problem}${f.fix ? ` FIX: ${f.fix}` : ''}`).join('\n') : '')

// ---------- usage-limit wait ----------
// A refused call surfaces as agent() returning null, agent() throwing, or a blocked result naming the harness limit.
// Only harness wording counts: a limit in the task's own domain ("upload size limit exceeded") is never retried.
const LIMIT_RE = /\b(usage|session|weekly|5-hour|daily) limit\b.*\b(reached|resets?)\b|\bresets? at \d|rate_limit_error|overloaded_error/i
const ERR_LIMIT_RE = /\b(usage|rate|session|weekly|daily) limit\b|\bquota\b|\b429\b|too many requests|overloaded_error|rate_limit_error/i
const HAS_TIMER = typeof setTimeout === 'function'
const pauses = []
const ledgerGaps = []
let statusSink = null
const spent = () => { try { return (typeof budget !== 'undefined' && budget && budget.spent) ? budget.spent() : 0 } catch (e) { return 0 } }
const budgetGone = () => { try { return !!(typeof budget !== 'undefined' && budget && budget.total && budget.remaining() <= 0) } catch (e) { return false } }
const sleepMin = async (min, why) => {
  if (HAS_TIMER) { await new Promise(res => setTimeout(res, min * 60000)); return }
  // The only sanctioned sleep (no timer in the sandbox). Weak: a waiting agent runs only once the limit has lifted,
  // so the retry count is the real bound.
  try { await agent(`Wait step (${why}). Run \`sleep 540\` with the Bash tool (timeout 600000) ${Math.max(1, Math.ceil(min / 9))} times and nothing else. Return the word done.`, { label: `wait: ${min} min`, phase: 'Status', model: 'haiku', effort: 'low' }) } catch (e) { /* refused: the retry comes sooner */ }
}
const limitReason = (r, err, zeroSpend) => {
  if (err) return ERR_LIMIT_RE.test(String((err && err.message) || err)) ? `error: ${String(err.message || err).slice(0, 160)}` : null
  if (r === null || r === undefined) return zeroSpend ? 'refused (null result, no tokens spent)' : 'null result'
  if (typeof r === 'object' && r.status === 'blocked' && LIMIT_RE.test(String(r.summary || ''))) return `blocked: ${String(r.summary).slice(0, 160)}`
  return null
}
// Every agent call goes through call(): same contract as agent() (null on failure), plus a bounded limit wait.
// Agent-call budget per launch (args.max_agents): past it every call returns blocked, so the plan stops with a
// checkpoint and a relaunch resumes from the status ledger.
const MAX_AGENTS = Number(A.max_agents) > 0 ? Number(A.max_agents) : Infinity
let agentCalls = 0
let budgetHit = false
const call = async (prompt, opts) => {
  if (agentCalls >= MAX_AGENTS && !/^(checkpoint|status|park minors)/.test(String(opts.label || ''))) {
    log(`${opts.label}: agent budget of ${MAX_AGENTS} calls reached, stopping`)
    budgetHit = true
    // A review that never ran must not look like a clean one: its consumers judge only the findings list, so a
    // blocked review returns null (every review site stops on null) instead of an empty findings object.
    if (opts.schema === FINDINGS) return null
    return { status: 'blocked', summary: `agent budget reached (${MAX_AGENTS} calls); relaunch to continue`, findings: [], verdict: 'fail' }
  }
  agentCalls++
  let nulls = 0
  for (let attempt = 0; ; attempt++) {
    let r = null
    let err = null
    const before = spent()
    try { r = await agent(prompt, opts) } catch (e) { err = e }
    if (err && budgetGone()) { log(`${opts.label}: token budget exhausted, not retrying`); return null }
    const why = limitReason(r, err, spent() === before)
    if (!why) { if (err) { log(`${opts.label}: agent error: ${String(err.message || err).slice(0, 200)}`); return null } return r }
    if (why === 'null result') nulls++
    if (attempt >= LIMIT_RETRIES || (why === 'null result' && nulls > NULL_RETRIES)) {
      log(`${opts.label}: giving up after ${attempt + 1} attempts (${why})`)
      return (r && typeof r === 'object' && r.status === 'blocked') ? r : null
    }
    const wait = Math.min(LIMIT_WAIT_MAX_MIN, LIMIT_WAIT_MIN * Math.pow(2, attempt))
    const p = { step: 'pause', label: opts.label, attempt: attempt + 1, reason: why, wait_min: wait }
    pauses.push(p)
    if (statusSink) statusSink(p)
    log(`USAGE-LIMIT WAIT: ${opts.label}: ${why}; waiting ${wait} min, then retry ${attempt + 1}/${LIMIT_RETRIES}`)
    await sleepMin(wait, why)
  }
}

// ---------- status ledger (append-only jsonl + folded json, written by one writer agent at a time) ----------
const sq = []
let sqBusy = null
// Base64 per record: long finding texts with quotes broke the agents' shell copies.
const b64 = str => {
  const B = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/'
  const bytes = unescape(encodeURIComponent(str))
  let o = ''
  for (let i = 0; i < bytes.length; i += 3) {
    const a = bytes.charCodeAt(i), b = bytes.charCodeAt(i + 1), c = bytes.charCodeAt(i + 2)
    const n = (a << 16) | ((b || 0) << 8) | (c || 0)
    o += B[(n >> 18) & 63] + B[(n >> 12) & 63] + (i + 1 < bytes.length ? B[(n >> 6) & 63] : '=') + (i + 2 < bytes.length ? B[n & 63] : '=')
  }
  return o
}
const jsonArg = o => `"$(printf %s ${b64(JSON.stringify(o))} | base64 -d)"`
const record = (file, rec) => { sq.push({ file, rec }); if (!sqBusy) sqBusy = drainStatus() }
const drainStatus = async () => {
  let fails = 0
  while (sq.length) {
    const file = sq[0].file
    let k = 0
    while (k < sq.length && k < 12 && sq[k].file === file) k++
    const batch = sq.splice(0, k)
    const r = await call(`Status writer of an unattended run. Run exactly this one command with the Bash tool, verbatim, and nothing else:
node '${STATUS_TOOL}' append '${file}' '${REPO}' ${batch.map(b => jsonArg(b.rec)).join(' ')}
Return status done with the command's output as summary, or blocked with its error output.`,
      { label: `status: ${batch.map(b => b.rec.step === 'task' ? `T${b.rec.n}` : b.rec.step).join(',')}`.slice(0, 80), phase: 'Status', model: 'haiku', effort: 'low', schema: STATUS })
    if (r && r.status === 'done') { fails = 0; continue }
    if (++fails <= 2) { sq.unshift(...batch); continue }
    const gap = `${batch.length} records (${batch.map(b => b.rec.step).join(',')}) dropped after 3 failed writes`
    ledgerGaps.push(gap)
    log(`status ledger: ${gap}; resume falls back to the agents' own done-checks`)
    fails = 0
  }
  sqBusy = null
}
const flushStatus = async () => { while (sqBusy) await sqBusy }
const parseResume = (s) => {
  const empty = { found: false, done: new Set(), impl: new Set(), implLane: new Map(), laneReady: new Map(), minorsLeft: {}, openMinors: [], stepsDone: new Set(), chainValid: false, planReview: null, gateHead: null, gateOwed: false }
  if (!s || typeof s !== 'string') return empty
  try {
    const j = JSON.parse(s.trim())
    if (!j || !j.found) return empty
    return {
      found: true,
      done: new Set((j.done || []).map(String)),
      impl: new Set((j.impl_on_branch || []).map(String)),
      implLane: new Map((j.impl_in_lane || []).map(l => [String(l.n), l])),
      laneReady: new Map((j.lane_ready || []).map(l => [String(l.n), l])),
      minorsLeft: j.minors_left || {},
      openMinors: Array.isArray(j.open_minors) ? j.open_minors : [],
      stepsDone: new Set(j.steps_done || []),
      chainValid: !!j.chain_valid,
      planReview: j.plan_review || null,
      gateHead: j.gate_head || null,
      gateOwed: !!j.gate_owed,
    }
  } catch (e) { log('status ledger: resume_json unparsable; nothing is skipped'); return empty }
}

// ---------- gate evidence: no quoted line, no green ----------
const FAILS_RE = /\b[1-9]\d* (failures?|failed|errors?|invalid)\b/
const gateProblems = g => {
  const p = []
  for (const gc of GATES) {
    const e = (g.runs || []).find(x => String(x.command || '').trim() === gc.cmd)
    if (!e) { p.push(`${gc.cmd}: no evidence`); continue }
    if (e.exit_code !== 0) p.push(`${gc.cmd}: exit code ${e.exit_code}, not 0`)
    const rl = String(e.result_line || '')
    if (!gc.result.test(rl) || FAILS_RE.test(rl)) p.push(`${gc.cmd}: result_line is not a verbatim summary line (got "${rl.slice(0, 80)}")`)
    if (!gc.finished.test(String(e.finished_line || ''))) p.push(`${gc.cmd}: finished_line is not a verbatim timing line`)
  }
  return p
}
const EVIDENCE_TEXT = `
Evidence (required; the script rejects a result without it): for the LAST full run of each of ${GATES.map(g => `\`${g.cmd}\``).join(', ')} return a runs entry with command (exactly as written here), exit_code (the exit status of exactly that command, e.g. \`log=$(mktemp); <cmd> 2>&1 | tee "$log"; echo EXIT=\${PIPESTATUS[0]}\`), result_line (the verbatim summary line) and finished_line (the verbatim timing line), copied from the log with grep, never from memory. Return fix_commits: the sha of every commit you made ([] if none), and head: the full sha of \`git rev-parse HEAD\` after the last full run.`

// ---------- lanes ----------
const prefixOf = s => { const m = String(s).search(/[*?[{]/); return (m < 0 ? String(s) : String(s).slice(0, m)).replace(/^\.\//, '') }
const pathsOverlap = (a, b) => { const pa = prefixOf(a), pb = prefixOf(b); return pa === pb || pa.startsWith(pb) || pb.startsWith(pa) }
const touchesShared = t => t.files.some(f => SHARED_PATHS.some(s => pathsOverlap(f, s)))
const serialTask = t => MAX_LANES === 1 || !t.files.length || touchesShared(t)
const tasksOverlap = (a, b) => a.files.some(f => b.files.some(g => pathsOverlap(f, g)))

// ---------- checkpoint: the owner steers by files, asynchronously ----------
// Runs before the first plan (answers and HOLD), after every merge, and once when the run stops.
const checkpoint = (label, nextPlan, stopReason) => call(`${READS(INT_WT)}
${RULES}
Exception: ${RUN_DIR} is its own git repo; commit and pull and push it here. Never push ${REPO}.
You are the checkpoint of an unattended run. Integration worktree: ${INT_WT} (branch ${INTEGRATION}). Next plan: ${nextPlan || '(none)'}.
1. In ${RUN_DIR}: commit any uncommitted files under runs/ ("status ledger"), then git pull --rebase (never --autostash).
2. Apply answers: every ${RUN_DIR}/ANSWERS-*.md not listed in ${RUN_DIR}/APPLIED-ANSWERS.txt. In ${INT_WT}: tick each answered item in ${OWNER_QUESTIONS}: leave the question line unchanged, tick it and append \` -> <answer>\` (the merge rule identifies an item by its number and the text before \` -> \`), record any new owner decision in the decision log, and turn every rejected item into a ${BUGS} entry "- [ ] owner -> owner <the plan the answer names${nextPlan ? `, else ${nextPlan}` : ''}>: <what to change>". Docs only, no code. Commit with the subject "checkpoint: apply <file name>" (recovery skips commits with this subject), then append the file name to APPLIED-ANSWERS.txt.
3. Publish: write ${RUN_DIR}/OPEN-QUESTIONS.md with every unticked item of ${OWNER_QUESTIONS} verbatim (OWNER-ONLY items first), a header with date, the ${INTEGRATION} head and "${label}"${stopReason ? `, then a section "Run stopped" with this reason verbatim:\n${stopReason}\n` : ''}, and the note "Answer in a new ANSWERS-<range>.md; it is applied at the next checkpoint. To stop the run before the next plan, create HOLD here (one line why)."${nextPlan ? '' : ` The run ends here: add "AWAITING-MERGE: ${INTEGRATION} into ${DEFAULT_BRANCH} needs the owner's merge authority" unless the run stopped.`}
4. Metrics: for each plan this run touched, write runs/<plan id>-metrics.json from its status ledger (runs/<plan id>-status.jsonl): tasks, fix_rounds (rounds -> task count), gates and red gates, plan and final review rounds, pauses. Token and cost fields come later from the transcripts; leave them out.
5. Commit everything changed in ${RUN_DIR} ("checkpoint: ${label}") and push it.
6. If ${RUN_DIR}/HOLD exists: return hold true with its content (do not delete it). Else hold false.`,
  { label: `checkpoint: ${label}`, phase: 'Checkpoint', model: 'sonnet', schema: HOLD_STATUS })

const results = []
const lastStop = () => [...results].reverse().find(r => r.status === 'blocked')

// HOLD and answers are checked before the first plan too.
const cp0 = await checkpoint(`before ${PLANS[FROM] ? PLANS[FROM].id : '(no plan)'}`, PLANS[FROM] && PLANS[FROM].id, null)
if (!cp0) return [{ plan: '(checkpoint)', status: 'blocked', why: 'first checkpoint: agent died' }]
if (cp0.hold) return [{ plan: PLANS[FROM] ? PLANS[FROM].id : '(none)', status: 'held', why: cp0.hold_reason || 'HOLD' }]

for (const [pi, plan] of PLANS.entries()) {
  if (pi < FROM) continue
  const next = PLANS[pi + 1]
  const BR = `${PLAN_PREFIX}${plan.slug}`
  const WT = `${WT_ROOT}/${plan.slug}`
  const PLAN_FILE = PLAN_FILE_OF(plan)
  const STATUS_FILE = `${STATUS_DIR}/${plan.id}-status.json`
  const rec = r => record(STATUS_FILE, { plan: plan.id, ...r })
  statusSink = rec
  const minors = []
  // Open minors are persisted as a snapshot record, so a relaunch that skips the step that found them still fixes them.
  const saveMinors = () => rec({ step: 'minors', open: minors.map(m => ({ where: String(m.where || '').slice(0, 120), problem: String(m.problem || '').slice(0, 300), fix: m.fix ? String(m.fix).slice(0, 200) : undefined })) })
  // Minors left after the second finish pass or found after a merge are parked in RUN_DIR/PARKED-MINORS.md (outside
  // the repo, so no head moves) instead of stopping the chain: a stop on a minor costs a whole relaunch, and a review
  // sometimes files a "minor" that refutes itself. Never dropped: the owner triages the file.
  // Returns true once the park call reports done; the caller keeps the minors until then, so a failed park stops
  // the plan with them listed instead of dropping them.
  const parkMinors = async (list, where) => {
    if (!list.length) return true
    const text = list.map(m => `- [ ] ${plan.id} (${where}) ${String(m.where || '').slice(0, 160)}: ${String(m.problem || '').slice(0, 600)}${m.fix ? ` FIX: ${String(m.fix).slice(0, 300)}` : ''}`).join('\n')
    const r = await call(`In ${RUN_DIR} (its own git repo; never touch ${REPO}): append these lines verbatim to PARKED-MINORS.md (create it with the heading "# Parked minors: owner triage" if missing), then git add and commit ("parked minors: ${plan.id} ${where}") with --no-gpg-sign. Do nothing else. Return done.\n${text}`,
      { label: `park minors: ${plan.id}`, phase: 'Status', model: 'haiku', effort: 'low', schema: STATUS })
    if (!r || r.status === 'blocked') { log(`${plan.id}: parking ${list.length} minor(s) (${where}) failed: ${r ? r.summary : 'agent died'}`); return false }
    rec({ step: 'parked_minors', where, count: list.length, lines: text.slice(0, 4000) })
    log(`${plan.id}: parked ${list.length} minor(s) (${where}) in PARKED-MINORS.md`)
    return true
  }
  const keepMinors = (r, where) => { const k = []; if (r) r.findings.filter(f => f.severity === 'minor').forEach(f => { const m = { ...f, where: `${where} ${f.where || ''}` }; minors.push(m); k.push(m) }); return k }
  const stop = (why0) => {
    const why = budgetHit ? `${why0} (agent budget of ${MAX_AGENTS} calls reached; relaunch to continue)` : why0
    results.push({ plan: plan.id, status: 'blocked', why }); rec({ step: 'blocked', why: String(why).slice(0, 400) }); log(`STOP at ${plan.id}: ${why}`)
  }
  // Every finding is fixed; none is parked (working-with-agents section 4). Only out-of-scope findings go to the bug ledger.
  const DEFER = 'Fix every finding listed here now; if one cannot be fixed, return blocked naming it. Nothing is deferred to a later plan and nothing is dropped. In a fix pass, regenerate line-referencing artifacts (generated maps, gettext references) with each batch. When more than about 20% of a check\'s sites in a fix pass are marked as exempt, run an adversarial marker review before the batch lands (https://github.com/Che4ter/agent-buenzli/blob/main/core/process/checks.md, "Marker review").'

  // ---- Setup: one agent per plan; it also reads the status ledger ----
  phase('Setup')
  const setup = await call(`${READS(INT_WT)}
${RULES}
Plan ${plan.id} "${plan.title}". Branch ${BR} from ${INTEGRATION}.
1. merged: true if ${BR} exists and is already merged into ${INTEGRATION} (git -C ${INT_WT} branch --merged ${INTEGRATION} lists it). If merged, skip steps 2 to 4 (wt = ${WT}).
2. If ${DEFAULT_BRANCH} has commits that ${INTEGRATION} lacks, merge ${DEFAULT_BRANCH} into ${INTEGRATION} in ${INT_WT}; on any conflict, abort and return blocked naming the files.
3. If ${WT} does not exist: make sure ".worktrees/" is in ${REPO}/.git/info/exclude, then git -C ${INT_WT} worktree add ${WT} -b ${BR} ${INTEGRATION} (reuse ${BR} if it exists).
4. In ${WT} and in ${INT_WT}: install dependencies and build; if requirements-dev.txt exists and .venv does not, run python3 -m venv .venv && .venv/bin/pip install -q -r requirements-dev.txt in each; make sure the test database can be created.
5. Run exactly \`node '${STATUS_TOOL}' resume '${STATUS_FILE}' '${plan.id}' '${BR}' '${REPO}'\` and copy its one-line stdout verbatim into resume_json ("" if it fails; not a reason to block).
Return done with head (git rev-parse ${BR}), wt, merged and resume_json; or blocked with the exact error.`,
    { label: `setup: ${plan.id}`, phase: 'Setup', model: 'haiku', schema: SETUP })
  if (!setup || setup.status === 'blocked') { stop(`setup: ${setup ? setup.summary : 'agent died'}`); break }
  const resume = parseResume(setup.resume_json)
  // A plan counts as merged only with a merge record, written after the integration branch was gated (or needed no gate).
  if (setup.merged && resume.stepsDone.has('merge')) { results.push({ plan: plan.id, status: 'already merged' }); continue }
  // ---- Gate: the agent runs each command once and reports; at most 2 fix rounds on this plan's own code ----
  const gateRun = (label, wt, note) => call(`${READS(wt)}
${RULES}
Gate in ${wt}. Run ${GATES.map(g => `\`${g.cmd}\``).join(' then ')} once each and report. On red: fix only a failure in code this plan changed (git diff ${INTEGRATION}...HEAD); a failing test this plan did not touch follows the flake rule above. Never weaken a check, skip a test or add an ignore. After a fix, rerun only the failing part, then the full command once. At most 2 fix rounds; after that return blocked with the remaining failures. Commit fixes ("${plan.id}: gate-fix"). Return done only when the last full run of each command was green.${EVIDENCE_TEXT}${note || ''}`,
    { label, phase: 'Gate', model: 'sonnet', schema: GATE })
  // Commits no task review saw (gate fixes, finish fixes): one delta review; still blocking -> BLOCKED.
  const reviewCommits = async (commits, wt, label, what, verify) => {
    if (!commits || !commits.length) return null
    const v = verify && verify.length ? `\nAlso verify that these open findings are fixed by these commits; one that is not is an important finding:\n${fmt({ findings: verify })}` : ''
    const r = await call(`${READS(wt)}\nReview only these ${what} commits in ${wt}: ${commits.join(' ')} (git show each). Is each fix correct, minimal, and does it keep every check and test meaningful (no weakened assertion, no skip, no ignore)?${v}\n${QUALITY}\nverdict fail on any critical or important finding.`,
      { label: `re-review: ${label} ${what}`, phase: 'Gate', model: 'sonnet', schema: FINDINGS })
    if (!r) return `${what} review: reviewer died`
    if (blocking(r)) return `${what} review failed: ${fmt(r).slice(0, 400)}`
    keepMinors(r, `${what} review`)
    return null
  }
  // The head the last full gate passed on; the merge refuses any other head (persisted, so a relaunch knows it).
  let gateHead = resume.gateHead
  let gateOwed = resume.gateOwed // cleared when a gate on the plan worktree passes in this launch
  const sameHead = (a, b) => !!(a && b && (String(a).startsWith(String(b)) || String(b).startsWith(String(a))) && String(a).length >= 7 && String(b).length >= 7)
  const gate = async (label, wt = WT) => {
    phase('Gate')
    let g = await gateRun(label, wt)
    if (g && g.status === 'done' && gateProblems(g).length) {
      const pr = gateProblems(g)
      rec({ step: 'gate_rejected', label, problems: pr.join('; ').slice(0, 400) })
      g = await gateRun(`${label} (evidence retry)`, wt, `\nTHE SCRIPT REJECTED YOUR PREVIOUS RESULT: ${pr.join('; ')}. Run the commands again and copy the lines from their output.`)
      if (g && g.status === 'done' && gateProblems(g).length) return { status: 'blocked', summary: `gate evidence rejected twice: ${gateProblems(g).join('; ')}` }
    }
    if (!g || g.status !== 'done') return g
    const fr = await reviewCommits(g.fix_commits, wt, label, 'gate-fix')
    if (fr) return { status: 'blocked', summary: fr }
    if (wt === WT) { gateHead = g.head; gateOwed = false }
    // Plan-worktree gates set the gate head; an integration gate is its own step, so it never replaces the gate head.
    rec({ step: wt === WT ? 'gate' : 'int_gate', label, head: wt === WT ? g.head : `@${INTEGRATION}`, runs: (g.runs || []).map(x => `${x.result_line} | ${x.finished_line}`) })
    if (minors.length) saveMinors()
    return g
  }
  // After the integration branch holds the plan: the merged branch head must be the gated head, a changed tree is
  // gated on the integration branch, and only then the merge record is written (a relaunch without it recovers).
  // Un-merging needs a reset: after \`git revert -m 1\` the branch tip is still an ancestor, so it still counts as merged.
  // The reset also drops the checkpoint's owner-answer commits made after the merge, which APPLIED-ANSWERS.txt still
  // lists, so they are cherry-picked back. A pushed integration branch is never reset: the plan leaves this run.
  const RECORD = (rec) => `node '${STATUS_TOOL}' append '${STATUS_FILE}' '${REPO}' ${jsonArg({ plan: plan.id, ...rec })}`
  const UNMERGE = (mc) => `the run never pushes ${INTEGRATION}, so un-merge it by a reset (a revert does not un-merge) and keep the owner-answer commits: old=$(git -C ${INT_WT} rev-parse HEAD); git -C ${INT_WT} reset --hard ${mc || '<merge commit>'}^1; c=$(git -C ${INT_WT} log --reverse --format=%H --grep '^checkpoint: apply' ${mc || '<merge commit>'}..$old); [ -z "$c" ] || git -C ${INT_WT} cherry-pick $c ; then relaunch. If the cherry-pick stops with a conflict (an answer touches a question the un-merged plan added), resolve every conflicted file the same way: keep the lines from before the merge plus the answer's own changes (its ticks and its new decision-log and bug-ledger entries), drop the lines the plan itself added (they come back with the re-merge), git add, git cherry-pick --continue. After the re-merge, tick the plan's questions by hand with the answers already logged; do not answer them again in a new ANSWERS file and never remove the old file from APPLIED-ANSWERS.txt, because either would log the same decisions and bug entries twice. If the owner pushed ${INTEGRATION}, the plan leaves this run: the owner reverts or keeps the merge, gates and re-merges by hand, and records it with ${RECORD({ step: 'merge', int_gate: 'owner' })}`
  const UNGATED = (h, mc) => `merged branch head ${h || '(none)'} is not the gated head ${gateHead || '(none)'}: ${UNMERGE(mc)}`
  const afterMerge = async (m) => {
    if (!sameHead(m.branch_head, gateHead)) return UNGATED(m.branch_head, m.head)
    // Minors still open from the ledger (one that blocked after an earlier merge) must be fixed by a reviewed commit on
    // the integration branch; without one the plan stays blocked, it is never recorded as merged around them.
    const carried = minors.splice(0)
    if (carried.length && !(m.post_merge_commits && m.post_merge_commits.length)) {
      minors.push(...carried); saveMinors()
      return `open minors from the ledger, fix them on ${INTEGRATION} (subject "${plan.id}: gate-fix") and relaunch:\n${fmt({ findings: carried }).slice(0, 800)}`
    }
    const before = minors.length
    // Commits on the integration branch after the merge commit (gate fixes of an earlier launch) are reviewed again,
    // so a fix a review rejected is never accepted by a later green gate.
    const pr = await reviewCommits(m.post_merge_commits, INT_WT, `${plan.id}`, 'integration-fix', carried)
    if (pr) { minors.unshift(...carried); saveMinors(); return pr }
    const postCode = !!(m.post_merge_commits && m.post_merge_commits.length)
    if (!m.tree_equal || postCode) {
      // The merge changed the tree (resolved ledger conflicts, a moved integration branch) or code was committed after
      // it (reviewed above): gate the integration branch with evidence.
      const g = await gate(`gate: ${plan.id} on ${INTEGRATION}`, INT_WT)
      if (!g || g.status !== 'done') return `gate on ${INTEGRATION}: ${g ? g.summary : 'agent died'}`
    }
    // After the merge no finish pass runs: a minor found now is parked, not fixed (parkMinors).
    if (minors.length > before) {
      const late = minors.splice(before)
      if (!(await parkMinors(late, 'after the merge'))) { minors.push(...late); saveMinors(); return `parking the minors failed; fix or park them by hand and relaunch:\n${fmt({ findings: late }).slice(0, 800)}` }
      saveMinors()
    }
    if (carried.length) saveMinors() // the review confirmed them fixed
    rec({ step: 'merge', sha: m.head || '', int_gate: m.tree_equal && !postCode ? 'not needed' : 'green' })
    results.push({ plan: plan.id, status: 'merged', head: m.head })
    return null
  }
  const HANDOVER_TEXT = `${HANDOVER_OF(plan)} (under 80 lines: shipped, decisions with question numbers, open items, what the next plan must know)`

  // Open minors from the ledger: task leftovers, lanes awaiting merge, and the post-implement snapshot. Loaded before
  // any merge recovery, so a minor that blocked after a merge is never merged around on a relaunch.
  const addMinor = (m, where) => { const x = { severity: 'minor', where: where || m.where || '', problem: m.problem || String(m), fix: m.fix }; if (!minors.some(y => y.problem === x.problem && y.where === x.where)) minors.push(x) }
  for (const [k, ms] of Object.entries(resume.minorsLeft)) (ms || []).forEach(m => addMinor(m, `Task ${k} ${m.where || ''}`))
  for (const [k, l] of resume.laneReady) (l.minors_left || []).forEach(m => addMinor(m, `Task ${k} ${m.where || ''}`))
  for (const m of resume.openMinors) addMinor(m)

  if (setup.merged) {
    // Merged in git but no merge record. Recovery only when the ledger shows this run started the merge; a merge it did
    // not start is the owner's to explain.
    if (!resume.stepsDone.has('merge_started')) { stop(`${BR} is merged into ${INTEGRATION}, but the status ledger has no merge by this run. Check it, then either let this run recover it (record the start: ${RECORD({ step: 'merge_started' })}; the relaunch accepts it only if the merged head is the gated head) or undo it: ${UNMERGE(null)}`); break }
    phase('Merge')
    const rm = await call(`${READS(INT_WT)}
${RULES}
Recover the merge of plan ${plan.id}: ${BR} is merged into ${INTEGRATION}, but the run did not record the merge. Do not change code.${NO_STASH}
1. In ${INT_WT}: find the merge commit of ${BR} on the first-parent history of ${INTEGRATION} (its second parent is \`git rev-parse ${BR}\`).
2. tree_equal: true if \`git -C ${INT_WT} diff --quiet ${BR} <that merge commit>\` exits 0, else false.
3. post_merge_commits: every commit in \`git log <that merge commit>..${INTEGRATION}\` that changes a file other than ${HANDOVER_OF(plan)} and whose subject does not start with "checkpoint: " (gate fixes of an earlier launch). reverted: true if one of those commits reverts the merge commit (\`git log <that merge commit>..${INTEGRATION} --grep "This reverts commit <that merge commit>"\`).
4. If ${HANDOVER_TEXT} is missing in ${INT_WT}, write it and commit it ("${plan.id}: handover"; docs only).
5. Remove leftover lane worktrees of this plan (drop their test DBs first) and delete their branches with git branch -d.
Return done with head (the merge commit sha), tree_equal, post_merge_commits, reverted and branch_head (the full sha of git rev-parse ${BR}).`,
      { label: `merge: ${plan.id} recover`, phase: 'Merge', model: 'sonnet', schema: MERGE })
    if (!rm || rm.status !== 'done') { stop(`merge recovery: ${rm ? rm.summary : 'agent died'}`); break }
    if (rm.reverted) { stop(`the merge of ${BR} was reverted on ${INTEGRATION}; a revert does not un-merge: ${UNMERGE(rm.head)}`); break }
    const am = await afterMerge(rm)
    if (am) { stop(am); break }
    await flushStatus()
    const cpr = await checkpoint(`after ${plan.id}`, next && next.id, null)
    if (!cpr) { stop('checkpoint: agent died'); break }
    if (cpr.hold && next) { results.push({ plan: next.id, status: 'held', why: cpr.hold_reason || 'HOLD' }); break }
    continue
  }
  if (resume.found) log(`${plan.id} status ledger: ${resume.done.size} tasks done, ${resume.laneReady.size} lanes awaiting merge, ${resume.impl.size + resume.implLane.size} implemented but unreviewed`)
  rec({ step: 'setup', wt: WT, head: setup.head || '' })
  const CTX = `${READS(WT)}
${RULES}
Plan ${plan.id} "${plan.title}". Worktree ${WT} (branch ${BR} from ${INTEGRATION}). Scope: ${plan.scope}
Plan file: ${PLAN_FILE}.`

  // ---- Optional whole-codebase review passes before planning (a review-and-fix plan) ----
  let passBlocked = false
  for (const rp of (plan.review_passes || [])) {
    if (resume.stepsDone.has(`review_pass_${rp.key}`)) continue
    const r = await call(`${CTX}
Review pass "${rp.title}" of the whole codebase in ${WT}. Angle: ${rp.angle}. Earlier passes' reports: ${plan.review_dir}/.
${QUALITY}
Check the decision records first; a finding a record covers is reported only if its "Revisit if" holds. Verify every finding in the code (file:line, a concrete failure scenario). Write ${plan.review_dir}/${rp.key}.md and put every finding into ${BUGS} with owner ${plan.id}. Do not fix code. Commit.`,
      { label: `review: ${plan.id} pass ${rp.key}`, phase: 'Plan', model: rp.model || 'opus', effort: 'high', schema: STATUS })
    if (!r || r.status === 'blocked') { stop(`review pass ${rp.key}: ${r ? r.summary : 'agent died'}`); passBlocked = true; break }
    rec({ step: `review_pass_${rp.key}` })
  }
  if (passBlocked) break

  // ---- Plan (always runs: the task list exists only in its return value; on resume it re-reads the committed plan) ----
  phase('Plan')
  const LANES_TEXT = `For every task return kind ("feature", "fix" or "mechanical": one stated pattern, no judgement), files (every path or glob it creates or changes, tests and docs included; a shared file makes it run alone; [] only if unbounded) and after (the task numbers whose commits it really needs).`
  let planned = await call(`${CTX}
${override(plan)}Write (or, if ${PLAN_FILE} is committed, re-read and return) the implementation plan for this plan only, following https://github.com/Che4ter/agent-buenzli/blob/main/core/process/working-with-agents.md section 3: each task with its estimated changed lines (split above ~600), model, review focus, exact files, interfaces and test names; anchors are names, not line numbers. When the change crosses screens or roles, name its boundaries and reference module (section 3) and apply the stack skill's plan pre-flight where the stack has one.
First tasks: every open ${BUGS} entry owned by ${plan.id} or an earlier plan. Last task: the docs this plan changes.
Mark hard=true only for deep-reasoning tasks (migrations, concurrency, payload contracts, security surfaces). A task that adds a check also fixes the existing code that check flags, or comes before the code it guards.
${LANES_TEXT}
${QUALITY}
Commit the plan file ("${plan.id}: plan"). Return plan_file, plan_blob (git -C ${WT} rev-parse HEAD:${PLAN_FILE}) and the tasks.`,
    { label: `plan: ${plan.id}`, phase: 'Plan', model: 'opus', effort: 'high', schema: PLAN_TASKS })
  if (!planned || !planned.tasks || !planned.tasks.length) { stop('plan writer returned nothing'); break }
  rec({ step: 'plan', plan_file: planned.plan_file, plan_blob: planned.plan_blob, tasks: planned.tasks.length })

  // ---- Plan review: ≤3 rounds, every revision reviewed; not passing is a hard stop before task 1 ----
  // A relaunch skips it only when the recorded verdict for this plan blob is pass, or "owner" (an owner-approved
  // plan edit recorded by the coordinator with a reason).
  const taskTable = p => p.tasks.map(t => `T${t.n} ${t.title} | kind=${t.kind} hard=${t.hard} | files: ${(t.files || []).join(', ') || '(none)'} | after: ${(t.after || []).join(', ') || '-'}`).join('\n')
  const planBlob = String(planned.plan_blob || '').trim()
  const reviewed = resume.planReview && planBlob && resume.planReview.plan_blob === planBlob && ['pass', 'owner'].includes(resume.planReview.verdict)
  if (!reviewed) {
    let last = null
    let rounds = 0
    let verdict = 'fail'
    for (let round = 1; round <= 3; round++) {
      rounds = round
      const reviewPrompt = `${CTX}
${last ? `DELTA re-review: check only that each finding below is fixed and the revision broke nothing.\n${fmt(last)}\n` : ''}Independently review ${PLAN_FILE} (do not edit it) against the spec, the decisions and the current code: missing items, wrong names or signatures, wrong order, steps that decide nothing, tasks over ~600 changed lines, anything that fails the gate at merge, and the rubric. Verify the cross-screen or cross-role boundary decision when the pre-flight applies. When SPEC-01 applies (the spec adds or changes a route, a screen, a role's access or data shown on two screens), a spec without a recorded spec-review verdict (https://github.com/Che4ter/agent-buenzli/blob/main/core/process/spec-review.md) is an important finding. A files list that misses a file, an after list that misses a dependency, and kind=mechanical on a task that needs judgement are important findings.
${taskTable(planned)}
${QUALITY}
verdict fail on any critical or important finding.`
      let rev = await call(reviewPrompt, { label: `plan-review: ${plan.id} #${round}`, phase: 'Plan', model: 'opus', schema: FINDINGS })
      if (!rev) rev = await call(reviewPrompt, { label: `plan-review: ${plan.id} #${round} retry`, phase: 'Plan', model: 'opus', schema: FINDINGS })
      if (!rev) { verdict = 'review died twice'; break }
      if (!blocking(rev)) { verdict = 'pass'; keepMinors(rev, 'plan review'); break }
      last = rev
      if (round === 3) break // no unreviewed revision after the last round
      planned = await call(`${CTX}
Revise ${PLAN_FILE} to fix these findings, commit ("${plan.id}: plan review fixes"), return the updated tasks with lane metadata and plan_blob.
${fmt(rev)}`, { label: `fix: ${plan.id} plan #${round}`, phase: 'Plan', model: 'opus', schema: PLAN_TASKS })
      if (!planned || !planned.tasks || !planned.tasks.length) { verdict = 'plan fix died'; break }
    }
    rec({ step: 'plan_review', verdict, rounds, plan_blob: String((planned && planned.plan_blob) || '').trim() })
    if (verdict === 'pass' && minors.length) saveMinors() // a relaunch skips the passed review, not its minors
    if (verdict !== 'pass') {
      // The open findings reach the owner through the stop checkpoint (Run stopped section).
      stop(`plan review ${verdict} after ${rounds} rounds; owner questions:\n${last ? fmt(last).slice(0, 1200) : '(no findings returned)'}`)
      break
    }
  }
  // Plan-review minors join the minors list; the final fix wave fixes them at the latest.
  for (const t of planned.tasks) {
    t.key = String(t.n)
    t.files = Array.isArray(t.files) ? t.files.map(String).filter(Boolean) : []
    t.after = Array.isArray(t.after) ? t.after.map(String) : []
    if (!['feature', 'fix', 'mechanical'].includes(t.kind)) t.kind = 'feature'
  }

  // ---- Implement: implementer, review, fix rounds (≤3, delta re-reviews from round 2), minor fixes ----
  phase('Implement')
  let blocked = null
  const taskCtx = (t, base) => `${base}\nTask ${t.n}: ${t.title} (section "Task ${t.n}" of ${PLAN_FILE}). Commit messages start with "${plan.id} Task ${t.n}:".`
  const implPrompt = (t, tctx) => `${tctx}
${override(plan)}Implement this task exactly as the plan says, test first. Self-review the diff against the rubric before committing.
${QUALITY}
If commits "${plan.id} Task ${t.n}:" exist, finish what is missing. Run only this task's tests and the tests of the modules you changed; never the full gate (the gate step runs it once per plan). Commit. Return done with HEAD, or blocked with the reason.${DOD}${NO_STASH}`
  const implOpts = t => ({ label: `implement: ${plan.id} T${t.n}`, phase: 'Implement', model: t.hard ? 'opus' : 'sonnet', schema: STATUS })
  const revOpts = (t, label) => ({ label, phase: 'Implement', model: t.hard ? 'opus' : 'sonnet', schema: FINDINGS })
  const deltaOpts = (t, label) => (t.kind === 'mechanical' ? { label, phase: 'Implement', model: 'haiku', schema: FINDINGS } : revOpts(t, label))
  const reviewText = (t, wt) => `Review the commits of this task (git log --grep "^${plan.id} Task ${t.n}:" in ${wt}) against the task text, its review focus and the spec: correctness, missing parts, tests that do not test, the rubric. A bug, a missing test or a rubric breach is important, never minor; minor is only naming, wording, comments, docs, formatting. An implementer report without both result lines quoted or without the revert check is an important finding. Mutation pass: for each fix hunk, revert or loosen it and name the test case that goes red; a hunk with no red case is an important finding. Apply each mutation as an uncommitted edit, run the named test, then restore the file (git checkout -- <file>); finish with git status clean and report that it is clean. A finding on lines the task did not change goes to ${BUGS}, not into this verdict. Do not fix anything. Judge by the task's code and its own tests; the full gate is not the task's job.
${QUALITY}
verdict fail on any critical or important finding.`
  const deltaText = (prev, t, wt) => `DELTA re-review of this task's commits (git log --grep "^${plan.id} Task ${t.n}:" in ${wt}): check only that each finding below is fixed and the fix commits broke nothing. Anything else you notice in unchanged parts goes to ${BUGS} (owner ${plan.id}); never drop it.\n${fmt(prev)}\nverdict fail only if a finding is not fixed or a fix broke something.`
  // Fix rounds ≤3 (working-with-agents section 4): review, then up to 3 fix agents, each followed by a delta re-review; then BLOCKED.
  const settle = async (p) => {
    let rev = await p.promise
    if (!rev) rev = await call(`${p.tctx}\n${reviewText(p.t, p.wt)}`, revOpts(p.t, `review: ${plan.id} T${p.t.n} retry`))
    if (!rev) return `Task ${p.t.n}: reviewer died twice`
    for (let fixRound = 0; ; fixRound++) {
      if (!blocking(rev)) {
        let minorsDone = true
        let left = []
        if (rev.findings.length) {
          const mf = await call(`${p.tctx}
${override(plan)}Fix these minor findings now, while the context is fresh. ${DEFER} Run only the touched modules' tests, commit ("${plan.id} Task ${p.t.n}: minor fixes").${DOD}${NO_STASH}
${fmt(rev)}`, { label: `fix: ${plan.id} T${p.t.n} minors`, phase: 'Implement', model: p.t.kind === 'mechanical' ? 'haiku' : 'sonnet', schema: STATUS })
          if (mf && mf.head) p.head = mf.head
          if (!mf || mf.status === 'blocked') { minorsDone = false; left = keepMinors(rev, `Task ${p.t.n}`).map(m => ({ where: String(m.where || '').slice(0, 120), problem: String(m.problem).slice(0, 300) })) }
        }
        if (p.lane) rec({ step: 'task', n: p.t.key, state: 'lane_ready', review: 'pass', rounds: fixRound + 1, minors_done: minorsDone, minors_left: left, lane_branch: p.lane.lb, lane_base: p.lane.base })
        else rec({ step: 'task', n: p.t.key, state: 'done', review: 'pass', rounds: fixRound + 1, minors_done: minorsDone, minors_left: left, head: p.head || `@${BR}` })
        return null
      }
      if (fixRound === 3) break
      rec({ step: 'task', n: p.t.key, review: 'fail', rounds: fixRound + 1 })
      const fx = await call(`${p.tctx}
Fix these review findings (a fresh agent: read the review below and the diff), test first for bugs; run only the touched modules' tests; commit ("${plan.id} Task ${p.t.n}: review fixes").${DOD}${NO_STASH}
${fmt(rev)}`, { label: `fix: ${plan.id} T${p.t.n} #${fixRound + 1}`, phase: 'Implement', model: fixRound >= 1 || p.t.hard ? 'opus' : 'sonnet', schema: STATUS })
      if (!fx || fx.status === 'blocked') return `Task ${p.t.n} fix: ${fx ? fx.summary : 'agent died'}`
      if (fx.head) p.head = fx.head
      const prev = rev
      rev = await call(`${p.tctx}\n${deltaText(prev, p.t, p.wt)}`, deltaOpts(p.t, `re-review: ${plan.id} T${p.t.n} #${fixRound + 2}`))
      if (!rev) return `Task ${p.t.n}: re-reviewer died`
    }
    return `Task ${p.t.n} "${p.t.title}": review still failing after 3 fix rounds: ${fmt(rev).slice(0, 400)}`
  }

  const order = planned.tasks
  const anyTaskWork = order.some(t => !resume.done.has(t.key))
  const st = new Map(order.map(t => [t.key, resume.done.has(t.key) ? 'merged' : 'todo']))
  const laneInfo = new Map()
  const laneOf = t => ({ lwt: `${WT_ROOT}/${plan.slug}-t${t.key}`, lb: `${LANE_PREFIX}${plan.slug}-t${t.key}` })
  for (const [k, l] of resume.laneReady) if (st.get(k) === 'todo') { st.set(k, 'ready'); laneInfo.set(k, { ...laneOf({ key: k }), base: l.lane_base || '' }) }
  const running = new Map()
  const canStart = (t, i) => {
    if (st.get(t.key) !== 'todo') return false
    if (t.after.some(d => st.has(d) && st.get(d) !== 'merged')) return false
    for (let j = 0; j < i; j++) {
      const u = order[j]
      if (st.get(u.key) === 'merged') continue
      if (serialTask(u) || tasksOverlap(t, u)) return false
    }
    if (serialTask(t)) return running.size === 0 && order.slice(0, i).every(u => st.get(u.key) === 'merged')
    for (const [k] of running) { const u = order.find(x => x.key === k); if (serialTask(u) || tasksOverlap(t, u)) return false }
    return true
  }
  const runSerial = async (t) => {
    const tctx = taskCtx(t, CTX)
    const p = { t, tctx, wt: WT, lane: null, head: null }
    if (!resume.impl.has(t.key)) {
      const impl = await call(implPrompt(t, tctx), implOpts(t))
      if (!impl || impl.status === 'blocked') return `Task ${t.n}: ${impl ? impl.summary : 'agent died'}`
      p.head = impl.head || null
      rec({ step: 'task', n: t.key, state: 'impl', impl_sha: impl.head || `@${BR}` })
    }
    p.promise = call(`${tctx}\n${reviewText(t, WT)}`, revOpts(t, `review: ${plan.id} T${t.n} #1`))
    return settle(p)
  }
  const runLane = async (t) => {
    const { lwt, lb } = laneOf(t)
    const ls = await call(`${RULES}
Create the lane worktree for Task ${t.n} of ${plan.id}. Do not change ${WT}.
1. If ${lwt} exists on branch ${lb}, reuse it. Else git -C ${WT} worktree add ${lwt} -b ${lb} ${BR} (or without -b if ${lb} exists).
2. Copy missing build caches for an incremental build: ${BUILD_CACHES.map(d => `cp -a --reflink=auto ${WT}/${d} ${lwt}/${d}`).join('; ')}.
3. In ${lwt}: build, then ${TEST_DB_SETUP} (this lane's own small test database).
Return done with head = the lane base, or blocked with the exact error.`,
      { label: `setup: ${plan.id} lane T${t.n}`, phase: 'Implement', model: 'haiku', schema: STATUS })
    if (!ls || ls.status === 'blocked') return `Task ${t.n} lane setup: ${ls ? ls.summary : 'agent died'}`
    const known = resume.implLane.get(t.key)
    const lane = { lwt, lb, base: (known && known.lane_base) || ls.head || '' }
    laneInfo.set(t.key, lane)
    const lctx = `${READS(lwt)}
${RULES}
Plan ${plan.id}. Worktree ${lwt} (lane branch ${lb} from ${BR}; the plan worktree and other lanes are off limits). Scope: ${plan.scope}. Plan file: ${PLAN_FILE}.
Parallel lane: other tasks run at the same time in their own worktrees and databases; this lane is rebased onto ${BR} after review, in task order. This task's files: ${t.files.join(', ')}. Change only these; name any other file in your summary ("outside files: ..."): a conflict at the merge stops the plan. Do not edit baseline or ratchet files (the merge regenerates them). Ledger lines are appended at the end; use "pending" for a question number you cannot know.`
    const tctx = taskCtx(t, lctx)
    if (!known) {
      const impl = await call(implPrompt(t, tctx), implOpts(t))
      if (!impl || impl.status === 'blocked') return `Task ${t.n}: ${impl ? impl.summary : 'agent died'} (lane ${lb} kept)`
      rec({ step: 'task', n: t.key, state: 'impl', impl_sha: impl.head || '', lane_branch: lb, lane_base: lane.base })
    }
    const b = await settle({ t, tctx, wt: lwt, lane, head: null, promise: call(`${tctx}\n${reviewText(t, lwt)}`, revOpts(t, `review: ${plan.id} T${t.n} #1`)) })
    return b ? `${b} (lane ${lb} kept)` : null
  }
  const mergeLane = async (t) => {
    const { lwt, lb, base } = laneInfo.get(t.key) || { ...laneOf(t), base: '' }
    const m = await call(`${CTX}
Merge the finished lane of Task ${t.n} onto the plan branch. Lane ${lwt} (branch ${lb}${base ? `, base ${base}` : ''}); plan worktree ${WT} (branch ${BR}). Never resolve a code conflict yourself.${NO_STASH}
1. ${WT} must be clean, else return blocked.
2. In ${lwt} (recreate it from ${lb} if missing): git rebase ${BR}. ${LEDGER_RULE}; continue. Conflicts only in generated files (translations, baseline, ratchets): take the plan side and regenerate in step 4. Any other conflict: git rebase --abort and return blocked naming the files (the lane branch stays for the coordinator).
3. In ${WT}: git merge --ff-only ${lb}.
4. Regenerate shared files; renumber duplicate or "pending" question numbers; a count that fell is lowered, a count that rose blocks (never raise one). Commit as "${plan.id} Task ${t.n}: merge regen".
5. In ${WT}: build with warnings as errors, ${STATIC_CHECK} on the files this task changed, then the test files this task changed; they must pass. A failure from the combination with earlier tasks, or a new check of this task flagging code of an earlier task: return blocked with the details (the coordinator fixes it).
6. Clean up: ${TEST_DB_DROP} in ${lwt}; git -C ${WT} worktree remove --force ${lwt} (the lane is merged, its build caches are disposable); git -C ${WT} branch -d ${lb} (-d, so git refuses an unmerged lane).
Return done with head (git -C ${WT} rev-parse HEAD), or blocked.`,
      { label: `merge: ${plan.id} lane T${t.n}`, phase: 'Implement', model: 'sonnet', schema: STATUS })
    if (!m || m.status !== 'done') return `Task ${t.n} lane merge: ${m ? m.summary : 'agent died'}`
    rec({ step: 'task', n: t.key, state: 'done', head: m.head || `@${BR}`, merged: true })
    return null
  }
  while (!blocked) {
    for (;;) { // merge finished lanes strictly in task order
      const first = order.find(t => st.get(t.key) !== 'merged')
      if (!first || st.get(first.key) !== 'ready') break
      const mb = await mergeLane(first)
      if (mb) { blocked = mb; st.set(first.key, 'failed'); break }
      st.set(first.key, 'merged')
    }
    if (blocked || order.every(t => st.get(t.key) === 'merged')) break
    for (const [i, t] of order.entries()) { // start what may run now
      if (running.size >= MAX_LANES) break
      if (!canStart(t, i)) continue
      const serial = serialTask(t)
      st.set(t.key, 'running')
      running.set(t.key, (serial ? runSerial(t) : runLane(t)).then(b => ({ key: t.key, serial, b }), e => ({ key: t.key, serial, b: `Task ${t.n}: ${String((e && e.message) || e).slice(0, 200)}` })))
      if (serial) break
    }
    if (!running.size) { blocked = 'lane scheduler: no task can start (dependency cycle or unknown dependency)'; break }
    const done = await Promise.race([...running.values()])
    running.delete(done.key)
    if (done.b) { blocked = done.b; st.set(done.key, 'failed') } else st.set(done.key, done.serial ? 'merged' : 'ready')
  }
  if (running.size) { log(`${plan.id}: waiting for ${running.size} running lanes before stopping (their work stays resumable)`); await Promise.all([...running.values()]) }
  if (blocked) { stop(blocked); break }

  // Post-implement steps are skipped on a relaunch only when no task ran now and the ledger's chain matches the head.
  let chainOk = resume.chainValid && !anyTaskWork && resume.laneReady.size === 0
  const skipStep = name => { if (chainOk && resume.stepsDone.has(name)) return true; chainOk = false; return false }

  if (!skipStep('gate')) {
    const g = await gate(`gate: ${plan.id}`)
    if (!g || g.status !== 'done') { stop(`gate: ${g ? g.summary : 'agent died'}`); break }
  }
  // <optional acceptance step here, e.g. mockup parity with a verdict file the script checks; record it as step "parity">

  // ---- Final whole-branch review: ≤3 rounds; a critical or important finding left after round 3 is BLOCKED ----
  const openLedger = `every open ${BUGS} entry whose owner is ${plan.id} or an earlier plan`
  if (!skipStep('final_review')) {
    phase('Final review')
    let last = null
    let rounds = 0
    let waves = 0
    for (let round = 1; round <= 3; round++) {
      rounds = round
      const fr = await call(`${CTX}
${last ? `Round ${round}: FIRST check in depth that each finding below was fixed without regressions; THEN scan the whole diff for critical or important bugs only.\n${fmt(last)}\n` : ''}${plan.final_review_focus ? `Focus first: ${plan.final_review_focus}\n` : ''}Whole-branch review: git diff ${INTEGRATION}...${BR} in ${WT}, independent of the task reviews: correctness, security, scope, dead code, reuse across tasks, docs still matching, the rubric. Also list ${openLedger} as findings (important unless pure wording).
${QUALITY}
Out-of-scope bugs go to ${BUGS}. Return head (git rev-parse HEAD). verdict fail on any critical or important finding.`,
        { label: `final-review: ${plan.id} #${round}`, phase: 'Final review', model: plan.final_review_model || 'opus', schema: FINDINGS })
      if (!fr) { blocked = 'final review agent died'; break }
      last = fr
      keepMinors(fr, 'final review') // also from a blocking round, so its fix wave fixes them
      if (!blocking(fr) && !minors.length) break
      if (round === 3) {
        if (blocking(fr)) { saveMinors(); blocked = `final review still failing after 3 rounds: ${fmt({ findings: fr.findings.filter(f => f.severity !== 'minor') }).slice(0, 600)}` }
        break // minors left after round 3 go to the finish step, which fixes them or blocks
      }
      const wave = { findings: [...(blocking(fr) ? fr.findings.filter(f => f.severity !== 'minor') : []), ...minors] }
      minors.length = 0
      const fx = await call(`${CTX}
${override(plan)}Fix these findings (test first for bugs), commit ("${plan.id}: final review fixes"). Run the tests of the files you touched and ${STATIC_CHECK} on them; not the full gate. Every bug, missing test or rubric breach is fixed now. ${DEFER} For each important finding whose class no check catches, add a ledger item "check spec -> owner <guardrails owner>: <pattern, scope, marker>" or say "review-only: <why>" in the commit.${DOD}${NO_STASH}
${fmt(wave)}`, { label: `fix: ${plan.id} final #${round}`, phase: 'Final review', model: wave.findings.some(f => f.severity === 'critical') ? 'opus' : 'sonnet', schema: STATUS })
      if (!fx || fx.status === 'blocked') { minors.push(...wave.findings.filter(f => f.severity === 'minor')); saveMinors(); blocked = `final fix: ${fx ? fx.summary : 'agent died'}`; break }
      waves++
    }
    if (blocked) { stop(blocked); break }
    rec({ step: 'final_review', verdict: 'pass', rounds, fixed: waves > 0, head: (last && last.head) || `@${BR}` })
    saveMinors()
  }

  // ---- Drift audit (required): duplicates, uncalled new functions, ratchet and baseline counts vs the integration branch ----
  if (!skipStep('drift')) {
    const d = await call(`${CTX}
Drift audit of ${WT} against ${INTEGRATION} (the whole codebase, not only the diff): duplicated code involving files this branch changed, new public functions without a caller outside their module and tests, ratchet and baseline counts (a count that rose is important; one that fell must be lowered in its file), patterns one task introduced that others copied. Do not fix anything. Write the report to ${PLANS_DIR}/${plan.slug}-drift.md, commit it, and return the findings and head.
verdict fail on any critical or important finding.`,
      { label: `drift: ${plan.id}`, phase: 'Final review', model: 'sonnet', schema: FINDINGS })
    if (!d) { stop('drift audit: agent died'); break }
    let driftHead = d.head
    if (blocking(d)) {
      const fx = await call(`${CTX}\nFix these drift-audit findings (test first for bugs); run the touched tests and ${STATIC_CHECK}; commit ("${plan.id}: drift fixes").${DOD}${NO_STASH}\n${fmt(d)}`,
        { label: `fix: ${plan.id} drift`, phase: 'Final review', model: 'sonnet', schema: STATUS })
      if (!fx || fx.status === 'blocked') { stop(`drift fix: ${fx ? fx.summary : 'agent died'}`); break }
      const rr = await call(`${CTX}\nDELTA re-review of the drift fixes (git log --grep "^${plan.id}: drift fixes" in ${WT}): check only that each finding below is fixed and the fixes broke nothing.\n${fmt(d)}\nverdict fail only if a finding is not fixed or a fix broke something.`,
        { label: `re-review: ${plan.id} drift`, phase: 'Final review', model: 'sonnet', schema: FINDINGS })
      if (!rr || blocking(rr)) { stop(`drift findings still open: ${rr ? fmt(rr).slice(0, 400) : 'reviewer died'}`); break }
      keepMinors(rr, 'drift re-review')
      driftHead = fx.head || `@${BR}` // the head after the fixes, so a relaunch sees a consistent chain
    }
    keepMinors(d, 'drift')
    rec({ step: 'drift', fixed: driftHead !== d.head, head: driftHead || `@${BR}` })
    saveMinors()
  }

  // ---- Finish: leftover minors and the ledger check, then the pre-merge gate ----
  // Reviews after a finish pass (finish-fix, gate-fix) can find new minors: one more pass fixes them (reviewed, and
  // gated again since the head moves); minors still open after the second pass make the plan BLOCKED.
  phase('Merge')
  let finishBlock = null
  for (let pass = 1; ; pass++) {
    const batch = minors.splice(0)
    const fin = await call(`${CTX}
Finish this plan before its merge${pass > 1 ? ` (pass ${pass}: findings of the reviews after the previous pass)` : ''}.${NO_STASH}
1. Minor findings left (pure wording, naming or docs): fix each now (a code change is allowed; it goes through a review and the pre-merge gate). ${DEFER}
${batch.length ? fmt({ findings: batch }) : '(none)'}
2. Ledger check: ${openLedger} must be ticked. If one is still open, return blocked naming it (it needed a fix wave).
Commit ("${plan.id}: finish"). Return done with head (the full sha of git rev-parse ${BR}) and code_commits: the sha of every commit of yours that changed a file other than Markdown docs ([] if none).`,
      { label: `fix: ${plan.id} finish${pass > 1 ? ` #${pass}` : ''}`, phase: 'Merge', model: 'sonnet', schema: FINISH })
    if (!fin || fin.status !== 'done') { minors.unshift(...batch); saveMinors(); finishBlock = `finish: ${fin ? fin.summary : 'agent died'}`; break }
    const finReview = await reviewCommits(fin.code_commits, WT, `${plan.id}`, 'finish-fix')
    if (finReview) { finishBlock = finReview; break }
    rec({ step: 'finish', fixed: !!(fin.code_commits && fin.code_commits.length), head: fin.head })
    saveMinors()
    // ---- Pre-merge gate (working-with-agents section 6): whenever the branch moved after the last full gate ----
    // The recorded gate head persists in the status ledger, so a relaunch after a failed pre-merge gate gates again.
    if (gateOwed || !sameHead(gateHead, fin.head)) {
      const g = await gate(`gate: ${plan.id} pre-merge${pass > 1 ? ` #${pass}` : ''}`)
      if (!g || g.status !== 'done') { finishBlock = `pre-merge gate: ${g ? g.summary : 'agent died'}`; break }
    }
    if (!minors.length) break
    if (pass === 2) {
      const left = minors.splice(0)
      if (await parkMinors(left, 'after two finish passes')) { saveMinors(); break }
      minors.push(...left); saveMinors()
      finishBlock = `parking the minors failed; fix or park them by hand and relaunch:\n${fmt({ findings: left }).slice(0, 800)}`
      break
    }
  }
  if (finishBlock) { stop(finishBlock); break }
  // The head is checked against the gate head by the merge step itself (git rev-parse, before git merge) and by the
  // script on the returned branch head; the script has no git access of its own, so it adds no check here.
  if (!gateHead) { stop('merge refused: no recorded gate head'); break }

  // ---- Merge into the integration branch (no code changes; the owner merges the integration branch) ----
  const gapsBefore = ledgerGaps.length
  rec({ step: 'merge_started', gate_head: gateHead })
  await flushStatus() // the record must exist before git merge, so a relaunch can tell this run's merge from another
  if (ledgerGaps.length > gapsBefore) {
    const lost = ledgerGaps.slice(gapsBefore).join('; ')
    stop(/merge_started/.test(lost) ? `merge refused: the merge_started record could not be written to the status ledger (${lost})` : `merge refused: the status ledger is incomplete, earlier records were dropped (${lost})`)
    break
  }
  const merged = await call(`${CTX}
Merge this plan. Do not change code in this step.${NO_STASH}
1. Gate check, BEFORE any merge: \`git rev-parse ${BR}\` must equal ${gateHead} (the head the last full gate passed on). If not, return blocked "ungated head" with branch_head and change nothing.
2. In ${INT_WT}: git merge --no-ff ${BR}. ${LEDGER_RULE}. Any other conflict: abort and return blocked.
3. tree_equal: true if \`git -C ${INT_WT} diff --quiet ${BR} HEAD\` exits 0 (the merged tree is the gated tree), else false.
4. In ${INT_WT}, after the merge commit: write ${HANDOVER_TEXT} and commit it ("${plan.id}: handover"; docs only).
5. Remove leftover lane worktrees of this plan (drop their test DBs first) and delete their branches with git branch -d.
Return done with head (the merge commit sha), tree_equal and branch_head (the full sha of git rev-parse ${BR} from step 1).`,
    { label: `merge: ${plan.id}`, phase: 'Merge', model: 'sonnet', schema: MERGE })
  if (!merged || merged.status !== 'done') { stop(`merge: ${merged ? merged.summary : 'agent died'}`); break }
  const am = await afterMerge(merged)
  if (am) { stop(am); break }

  // ---- Checkpoint: publish open questions, apply answers, honour HOLD before the next plan ----
  await flushStatus()
  const cp = await checkpoint(`after ${plan.id}`, next && next.id, null)
  if (!cp) { stop('checkpoint: agent died'); break }
  if (cp.hold && next) { results.push({ plan: next.id, status: 'held', why: cp.hold_reason || 'HOLD' }); break }
}

await flushStatus()
// A stopped run still publishes: the block reason and the open owner questions reach RUN_DIR.
const stopped = lastStop()
if (stopped) await checkpoint(`stopped at ${stopped.plan}`, null, `${stopped.plan}: ${String(stopped.why).slice(0, 1500)}`)
if (pauses.length) results.push({ plan: '(usage-limit pauses)', status: 'info', pauses: pauses.map(p => `${p.label}: ${p.reason}, waited ${p.wait_min} min`) })
if (ledgerGaps.length) results.push({ plan: '(status ledger)', status: 'ledger gap', gaps: ledgerGaps })
return results
