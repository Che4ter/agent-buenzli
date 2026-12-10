#!/usr/bin/env node
// Status ledger for an unattended plan-chain workflow (harnesses/claude/templates/workflow/plan-chain.js). Workflow
// scripts cannot touch files, so the script hands each batch of records to a tiny writer agent that runs this tool verbatim.
//
//   node wf-status.mjs append <status.json> <repo> '<json record>' ['<json record>' ...]
//     Appends the records to <status>.jsonl (append-only, the source of truth) and rewrites
//     <status.json> (the folded view, written to a temp file and renamed). A record field
//     "head": "@<branch>" is resolved to `git rev-parse <branch>` in <repo> at append time; that is later than the
//     step itself, so the script passes the head an agent returned wherever it has one and uses "@" only as a fallback.
//   node wf-status.mjs resume <status.json> <plan id> <branch> <repo>
//     Prints one JSON line: what a fresh launch may skip, verified against git
//     (task commits whose subject starts "<plan id> Task <n>:" on <branch> or on the task's lane branch,
//     recorded heads still ancestors). The plan review counts as done only with verdict pass or owner.
//   node wf-status.mjs fold <status.json>
//     Prints the folded status (debugging).
import { appendFileSync, readFileSync, writeFileSync, renameSync, mkdirSync, existsSync } from 'node:fs'
import { dirname } from 'node:path'
import { execFileSync } from 'node:child_process'

const [cmd, statusPath, ...rest] = process.argv.slice(2)
if (!cmd || !statusPath) {
  console.error('usage: wf-status.mjs append|resume|fold <status.json> ...')
  process.exit(2)
}
const logPath = statusPath.replace(/\.json$/, '') + '.jsonl'
// Plan-level steps after the implement phase; any later task record invalidates them.
const POST = ['gate', 'parity', 'final_review', 'drift']

const git = (repo, ...a) => {
  try {
    return execFileSync('git', ['-C', repo, ...a], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim()
  } catch {
    return null
  }
}
const isAncestor = (repo, a, b) => git(repo, 'merge-base', '--is-ancestor', a, b) !== null
// Anchored subject match, so plan "P1" never matches commits of a plan "XP1" (basic regexp, id escaped).
const escapeBre = (x) => String(x).replace(/[.[\]*^$\\]/g, '\\$&')
const taskCommit = (repo, ref, plan, k) =>
  git(repo, 'log', ref, '--basic-regexp', `--grep=^${escapeBre(plan)} Task ${escapeBre(k)}:`, '--format=%H', '-n', '1')

const readLog = () => {
  if (!existsSync(logPath)) return { recs: [], invalid: 0 }
  let invalid = 0
  const recs = []
  for (const line of readFileSync(logPath, 'utf8').split('\n')) {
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
  const s = { records: recs.length, steps: {}, tasks: {}, pauses: [], post: [], last_head: null, gate_head: null, gate_owed: false, open_minors: [], minors_seq: -1 }
  for (const [seq, r] of recs.entries()) {
    if (!r || typeof r !== 'object' || typeof r.step !== 'string') continue
    if (r.step === 'task') {
      const k = String(r.n)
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
    s.steps[r.step] = r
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
    out.push(JSON.stringify(r))
  }
  mkdirSync(dirname(logPath), { recursive: true })
  if (out.length) appendFileSync(logPath, out.join('\n') + '\n')
  const { recs, invalid } = readLog()
  const tmp = `${statusPath}.tmp-${process.pid}`
  writeFileSync(tmp, JSON.stringify({ ...fold(recs), invalid_lines: invalid }, null, 2) + '\n')
  renameSync(tmp, statusPath)
  console.log(`ok ${out.length} appended, ${recs.length} records`)
} else if (cmd === 'fold') {
  console.log(JSON.stringify(fold(readLog().recs), null, 2))
} else if (cmd === 'resume') {
  const [plan, branch, repo] = rest
  const { recs, invalid } = readLog()
  if (!recs.length) {
    console.log(JSON.stringify({ found: false, invalid }))
    process.exit(0)
  }
  const s = fold(recs)
  const head = git(repo, 'rev-parse', branch)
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
      chain_valid: !!(head && s.last_head && s.last_head === head && s.post.length),
      gate_head: s.gate_head,
      gate_owed: s.gate_owed,
      open_minors: s.open_minors,
      steps_done: [...pre, ...s.post],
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
