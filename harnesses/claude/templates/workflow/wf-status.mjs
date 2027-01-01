#!/usr/bin/env node
// Status ledger for an unattended plan-chain workflow (harnesses/claude/templates/workflow/plan-chain.js). Workflow
// scripts cannot touch files, so the script hands each batch of records to a tiny writer agent that runs this tool verbatim.
//
//   node wf-status.mjs append <status.json> <repo> '<json record>' ['<json record>' ...]
//     Appends the records to <status>.jsonl (append-only, the source of truth) and rewrites
//     <status.json> (the folded view, written to a temp file and renamed). A record field
//     "head": "@<branch>" is resolved to `git rev-parse <branch>` in <repo> at append time; that is later than the
//     step itself, so the script passes the head an agent returned wherever it has one and uses "@" only as a fallback,
//     and for "gate_start", which it waits for: the head before a gate must come from git (exit 2 when git cannot tell).
//     The shas of a field "commits" are written in full, so records compare whatever length an agent returned.
//   node wf-status.mjs resume <status.json> <plan id> <branch> <repo> [<slug> <integration branch>]
//     Prints one JSON line: what a fresh launch may skip, verified against git
//     (task commits whose subject starts "<plan id> Task <n>:" on <branch> or on the task's lane branch,
//     recorded heads still ancestors). The plan review counts as done only with verdict pass or owner.
//     "other_branch" names the branch of another plan that used this id before ("" = none): the ledger is then not this
//     plan's, and nothing in it may be skipped for it. "merged_before": the ledger has a merge, and <branch> has no task
//     commit that the integration branch lacks; when <branch> is not the merged one, it is a new one under a used id.
//     "unreviewed" lists the commits to review before the merge: those of an "unreviewed" record without a later
//     "reviewed" one, and, since an agent that died reported nothing, every commit on <branch> after the last reviewed
//     head that changes more than Markdown and belongs to no task (a task's own review reads those), and what
//     "unreviewed" below finds in git.
//   node wf-status.mjs unreviewed <status.json> <repo>
//     Prints the commits of an "unreviewed" record without a later "reviewed" one, and every commit of a gate, drift or
//     finish step that git shows between the recorded heads and no review record names, whoever made it: an agent can
//     fail to report one. One per line; the merge refuses on any.
//     Exit 2 with one line on stderr when it cannot check: no repo argument, a broken ledger line, no ledger records, git
//     cannot read <repo>, or <repo> holds none of the commits the ledger names (another repository).
//   node wf-status.mjs parked <runs folder>
//     Prints one JSON line per plan whose ledger in that folder is in the parked state (not retried, not merged since),
//     so a checkpoint lists the parked plans of earlier launches too. No folder or no such plan: no output.
//   node wf-status.mjs fold <status.json>
//     Prints the folded status (debugging).
import { appendFileSync, readFileSync, readdirSync, writeFileSync, renameSync, mkdirSync, existsSync } from 'node:fs'
import { basename, dirname, join } from 'node:path'
import { execFileSync } from 'node:child_process'

const [cmd, statusPath, ...rest] = process.argv.slice(2)
if (!cmd || !statusPath) {
  console.error('usage: wf-status.mjs append|resume|unreviewed|fold <status.json> ... | parked <runs folder>')
  process.exit(2)
}
const logPath = statusPath.replace(/\.json$/, '') + '.jsonl'
// Plan-level steps after the implement phase; any later task record invalidates them.
const POST = ['gate', 'parity', 'final_review', 'drift']
// Plan-level steps whose recorded head has passed a review.
const REVIEWED_AT = ['gate', 'final_review', 'drift', 'finish']
const TRAIL = ['plan', 'gate_start', ...REVIEWED_AT]

const git = (repo, ...a) => {
  try {
    return execFileSync('git', ['-C', repo, ...a], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim()
  } catch {
    return null
  }
}
const cut = (text, max) => (text.length > max ? `${text.slice(0, max)} (cut, ${text.length - max} more characters)` : text)
const isAncestor = (repo, a, b) => git(repo, 'merge-base', '--is-ancestor', a, b) !== null
// Anchored subject match, so plan "P1" never matches commits of a plan "XP1" (basic regexp, id escaped).
const escapeBre = (x) => String(x).replace(/[.[\]*^$\\]/g, '\\$&')
const taskCommit = (repo, ref, plan, k) =>
  git(repo, 'log', ref, '--basic-regexp', `--grep=^${escapeBre(plan)} Task ${escapeBre(k)}:`, '--format=%H', '-n', '1')

// The shas a ledger names, its recorded heads and commits; a head can be any string an agent returned.
const namedShas = (recs) => recs.flatMap((r) => [r?.head, ...(Array.isArray(r?.commits) ? r.commits : [])]).filter((c) => /^[0-9a-f]{4,64}$/.test(c))

// A commit on no branch (reset or amended away) can reach no merge and needs no review.
const onBranch = (repo, commits) => commits.filter((c) => git(repo, 'for-each-ref', '--count=1', '--contains', c, 'refs/heads'))
const openCommits = (repo, s, branch) => [...new Set([...onBranch(repo, s.unreviewed), ...stepCommits(repo, s, branch)])]
const sinceReviewed = (repo, s, plan, branch) => {
  if (!s.reviewed_head) return []
  const range = `${s.reviewed_head}..${branch}`
  const out = git(repo, 'log', '--reverse', '--first-parent', '--no-merges', '--basic-regexp', '--invert-grep', `--grep=^${escapeBre(plan)} Task `, '--format=%H', range, '--', '.', ':(exclude)*.md')
  return (out || '').split('\n').filter((c) => c && !s.reviewed.includes(c))
}

// The commits of the steps whose fixes only a review record covers, read from git and not from what an agent reported.
// A gate: all since the head recorded before it (a second gate_start without a gate record between them continues the
// same step). Drift and finish: those since the head recorded before the step that change more than Markdown (their
// reports and ledger lines), without merges: a retry merges the integration branch there. A head git does not know is skipped, which makes the range after it wider. branch, for a
// relaunch: a gate that never got its record is read up to the branch head.
const stepCommits = (repo, s, branch) => {
  const out = []
  const add = (from, to, ...more) => {
    const l = git(repo, 'log', '--reverse', '--first-parent', '--basic-regexp', '--invert-grep', '--grep=^checkpoint: apply ', '--format=%H', `${from}..${to}`, ...more)
    out.push(...(l || '').split('\n').filter(Boolean))
  }
  let last = ''
  let gateStart = ''
  for (const { step, head } of s.trail) {
    // The script plans only after a relaunch has reviewed what a dead gate left.
    if (step === 'plan') gateStart = ''
    const h = head && git(repo, 'rev-parse', '--verify', '--quiet', `${head}^{commit}`)
    if (!h) continue
    if (step === 'gate_start' || step === 'gate') {
      if (gateStart) add(gateStart, h)
      gateStart = step === 'gate' ? '' : h
    } else if ((step === 'drift' || step === 'finish') && last) add(last, h, '--no-merges', '--', '.', ':(exclude)*.md')
    last = h
  }
  if (branch && gateStart) add(gateStart, branch)
  return onBranch(repo, [...new Set(out)].filter((c) => !s.reviewed.includes(c)))
}

const readLog = (path = logPath) => {
  if (!existsSync(path)) return { recs: [], invalid: 0 }
  let invalid = 0
  const recs = []
  for (const line of readFileSync(path, 'utf8').split('\n')) {
    if (!line.trim()) continue
    try {
      recs.push(JSON.parse(line))
    } catch {
      invalid++
    }
  }
  return { recs, invalid }
}

const fold = (recs) => {
  // gate_head: head of the latest gate record; gate_owed: a fix (a record with fixed: true) came after it.
  // open_minors: the latest "minors" snapshot; task minors_left recorded before it are already in it.
  // trail: the steps that move the plan branch, in order, each with its recorded head.
  const s = { records: recs.length, trail: [], steps: {}, tasks: {}, pauses: [], post: [], last_head: null, gate_head: null, gate_owed: false, open_minors: [], minors_seq: -1, unreviewed: [], reviewed: [], reviewed_head: '' }
  for (const [seq, r] of recs.entries()) {
    if (!r || typeof r !== 'object' || typeof r.step !== 'string') continue
    if (TRAIL.includes(r.step) || (r.step === 'task' && r.state === 'done')) s.trail.push({ step: r.step, head: r.head })
    if (r.step === 'task') {
      const k = String(r.n)
      if (r.state === 'done' && r.head) s.reviewed_head = r.head
      s.tasks[k] = { ...(s.tasks[k] || {}), ...r, _seq: seq }
      s.post = []
      s.last_head = null
      s.gate_head = null
      s.gate_owed = true
      continue
    }
    if (r.step === 'pause') {
      s.pauses.push(r)
      continue
    }
    if (r.step === 'minors') {
      s.open_minors = Array.isArray(r.open) ? r.open : []
      s.minors_seq = seq
      continue
    }
    if (r.step === 'unreviewed' || r.step === 'reviewed') {
      const cs = Array.isArray(r.commits) ? r.commits.map(String) : []
      const other = r.step === 'reviewed' ? 'unreviewed' : 'reviewed'
      s[r.step] = [...new Set([...s[r.step], ...cs])]
      s[other] = s[other].filter((c) => !cs.includes(c))
      continue
    }
    if (REVIEWED_AT.includes(r.step) && r.head) s.reviewed_head = r.head
    s.steps[r.step] = r
    // A plan is set up again only when it is retried, which ends its parked state.
    if (r.step === 'setup') delete s.steps.parked
    if (r.step === 'gate') {
      s.gate_head = r.head || null
      s.gate_owed = false
    } else if (r.fixed === true) s.gate_owed = true
    if (POST.includes(r.step)) {
      s.post = s.post.filter((p) => p !== r.step).concat(r.step)
      s.last_head = r.head || null
    }
  }
  return s
}

if (cmd === 'append') {
  const [repo, ...lines] = rest
  const out = []
  for (const l of lines) {
    let r
    try {
      r = JSON.parse(l)
    } catch (e) {
      console.error(`invalid record: ${e.message}: ${l.slice(0, 200)}`)
      process.exit(2)
    }
    if (typeof r.head === 'string' && r.head.startsWith('@')) r.head = git(repo, 'rev-parse', r.head.slice(1))
    if (r.step === 'gate_start' && !r.head) {
      console.error('git cannot tell the head before the gate')
      process.exit(2)
    }
    if (Array.isArray(r.commits)) r.commits = r.commits.map((c) => git(repo, 'rev-parse', '--verify', '--quiet', `${c}^{commit}`) || c)
    out.push(JSON.stringify(r))
  }
  mkdirSync(dirname(logPath), { recursive: true })
  if (out.length) appendFileSync(logPath, out.join('\n') + '\n')
  const { recs, invalid } = readLog()
  const tmp = `${statusPath}.tmp-${process.pid}`
  writeFileSync(tmp, JSON.stringify({ ...fold(recs), invalid_lines: invalid }, null, 2) + '\n')
  renameSync(tmp, statusPath)
  console.log(`ok ${out.length} appended, ${recs.length} records`)
} else if (cmd === 'parked') {
  const suffix = '-status.jsonl'
  const files = existsSync(statusPath) ? readdirSync(statusPath).filter((f) => f.endsWith(suffix)).sort() : []
  for (const f of files) {
    const { recs } = readLog(join(statusPath, f))
    const s = fold(recs)
    const p = s.steps.parked
    if (!p || s.steps.merge) continue
    // Every parked record counts: a retry that was parked again may not have met an earlier launch's lanes.
    const lanes = new Map(recs.flatMap((r) => (r?.step === 'parked' && Array.isArray(r.lanes) ? r.lanes : [])).map((l) => [l.branch, l]))
    console.log(JSON.stringify({ plan: p.plan || f.slice(0, -suffix.length), branch: p.branch || '', wt: p.wt || '', lanes: [...lanes.values()], why: p.why || '', status_file: join(statusPath, f.replace(/l$/, '')), open_minors: s.open_minors }))
  }
} else if (cmd === 'unreviewed') {
  // "Nothing open" is no output and exit 0, so a call that cannot check must fail.
  const [repo] = rest
  const { recs, invalid } = readLog()
  const shas = namedShas(recs)
  let problem = ''
  if (!repo) problem = 'usage: wf-status.mjs unreviewed <status.json> <repo>'
  // A broken line may be an "unreviewed" record.
  else if (invalid) problem = `cannot check: ${invalid} broken line(s) in ${logPath}`
  else if (!recs.length) problem = `cannot check: no records in ${logPath}`
  else if (git(repo, 'rev-parse', '--git-dir') === null) problem = `cannot check: git cannot read ${repo}`
  else if (shas.length && !shas.some((c) => git(repo, 'cat-file', '-e', `${c}^{commit}`) !== null)) problem = `cannot check: ${repo} holds no commit that ${logPath} names`
  if (problem) {
    console.error(problem)
    process.exit(2)
  }
  for (const c of openCommits(repo, fold(recs))) console.log(c)
} else if (cmd === 'fold') {
  console.log(JSON.stringify(fold(readLog().recs), null, 2))
} else if (cmd === 'resume') {
  const [plan, branch, repo, own_slug, integration] = rest
  const { recs, invalid } = readLog()
  if (!recs.length) {
    console.log(JSON.stringify({ found: false, invalid }))
    process.exit(0)
  }
  const s = fold(recs)
  const head = git(repo, 'rev-parse', branch)
  // A setup or parked record names the branch; one of before 0.17 may hold only the worktree, a folder named by the slug.
  const named = recs.findLast((r) => (r?.step === 'setup' || r?.step === 'parked') && (r.branch || r.wt))
  const slug = named && !named.branch ? basename(String(named.wt)) : ''
  const other_branch = !named || named.branch === branch || (slug && slug === basename(own_slug || branch)) ? '' : named.branch || slug
  const merged_before = !!(s.steps.merge && integration) &&
    git(repo, 'log', `${integration}..${branch}`, '--basic-regexp', `--grep=^${escapeBre(plan)} Task `, '--format=%H', '-n', '1') === ''
  const done = []
  const impl_on_branch = []
  const impl_in_lane = []
  const lane_ready = []
  const minors_left = {}
  for (const [k, t] of Object.entries(s.tasks)) {
    const grep = head && taskCommit(repo, branch, plan, k)
    if (t.state === 'done') {
      if (grep && (!t.head || isAncestor(repo, t.head, branch))) {
        done.push(k)
        if (Array.isArray(t.minors_left) && t.minors_left.length && t._seq > s.minors_seq) minors_left[k] = t.minors_left
      }
      continue
    }
    if (t.state === 'lane_ready' && t.lane_branch && git(repo, 'rev-parse', '--verify', '--quiet', `refs/heads/${t.lane_branch}`)) {
      lane_ready.push({ n: k, lane_branch: t.lane_branch, lane_base: t.lane_base || '', minors_left: t.minors_left || [] })
      continue
    }
    if (grep && t.impl_sha && !t.lane_branch && isAncestor(repo, t.impl_sha, branch)) {
      impl_on_branch.push(k)
      continue
    }
    // Implemented in a lane but not yet reviewed: the lane branch exists and carries the task commit.
    if (t.state === 'impl' && t.lane_branch && git(repo, 'rev-parse', '--verify', '--quiet', `refs/heads/${t.lane_branch}`) && taskCommit(repo, t.lane_branch, plan, k)) {
      impl_in_lane.push({ n: k, lane_branch: t.lane_branch, lane_base: t.lane_base || '' })
    }
  }
  const pre = Object.keys(s.steps).filter((k) => !POST.includes(k))
  const pr = s.steps.plan_review
  console.log(
    JSON.stringify({
      found: true,
      invalid,
      head,
      other_branch,
      merged_before,
      chain_valid: !!(head && s.last_head && s.last_head === head && s.post.length),
      gate_head: s.gate_head,
      gate_owed: s.gate_owed,
      open_minors: s.open_minors,
      unreviewed: [...new Set([...openCommits(repo, s, branch), ...sinceReviewed(repo, s, plan, branch)])],
      reviewed: s.reviewed,
      steps_done: [...pre, ...s.post],
      // A small agent copies this line; the whole reason is in the ledger, and `parked` prints it.
      parked_why: s.steps.parked ? cut(s.steps.parked.why || '', 300) : '',
      plan_review: pr ? { verdict: pr.verdict || '', plan_blob: pr.plan_blob || '' } : null,
      done,
      impl_on_branch,
      impl_in_lane,
      lane_ready,
      minors_left,
      pauses: s.pauses.length,
    }),
  )
} else {
  console.error(`unknown command ${cmd}`)
  process.exit(2)
}
