#!/bin/sh
# Tests harnesses/claude/templates/workflow/: plan-chain.js parsed and run the way the Claude Code Workflow harness runs it
# (an async function body with stub globals), and wf-status.mjs on a temporary git repository.
# Usage: sh scripts/test/workflow-template-test.sh   (exit 0 = all ok; needs node and git)
set -eu
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1  # a global commit.gpgsign would prompt for a passphrase
root=$(cd "$(dirname "$0")/../.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
# The questions rule of LEDGER_RULE (plan-chain.js), executable for the shell cases: an item is its number plus its
# question text (an answered copy only appends " -> <answer>"). The same item keeps one copy, the ticked one; the
# same item ticked on both sides with different answers is a conflict (exit 3); different text is a different
# question, even with the same number: both are kept. qrenumber.awk then gives the incoming side's duplicate the
# next free number (lane-merge step 4), so the receiving branch's numbers stay stable.
cat > "$tmp/qrule.awk" <<'AWK'
function num(l, x) { x = l; sub(/^- \[[ x]\] /, "", x); sub(/\. .*/, "", x); return x }
function q(l, x) { x = l; sub(/^- \[[ x]\] [^ ]+\. /, "", x); sub(/ -> .*/, "", x); return x }
{
  if ($0 ~ /^- \[[ x]\] ([0-9]+|pending)\. /) {
    n = num($0); t = q($0); tk = ($0 ~ /^- \[x\]/); found = 0
    for (i = 1; i <= c; i++) if (isq[i] && N[i] == n && T[i] == t) {
      found = 1
      if (tk && K[i] && L[i] != $0) { print "owner conflict: " $0 > "/dev/stderr"; bad = 1 }
      else if (tk && !K[i]) { L[i] = $0; K[i] = 1 }
      break
    }
    if (!found) { c++; isq[c] = 1; N[c] = n; T[c] = t; K[c] = tk; L[c] = $0 }
  } else { c++; L[c] = $0 }
}
END { if (bad) exit 3; for (i = 1; i <= c; i++) print L[i] }
AWK
cat > "$tmp/qrenumber.awk" <<'AWK'
# usage: awk -f qrenumber.awk <receiving side> <kept> <kept>
function num(l, x) { x = l; sub(/^- \[[ x]\] /, "", x); sub(/\. .*/, "", x); return x }
function q(l, x) { x = l; sub(/^- \[[ x]\] [^ ]+\. /, "", x); sub(/ -> .*/, "", x); return x }
function item(l) { return l ~ /^- \[[ x]\] ([0-9]+|pending)\. / }
FNR == 1 { f++ }
f == 1 { if (item($0)) { R[num($0) SUBSEP q($0)] = 1; RN[num($0)] = 1 }; next }
f == 2 { if ($0 ~ /^- \[[ x]\] [0-9]+\. /) { n = num($0) + 0; if (n > max) max = n }; next }
{
  if (item($0)) {
    n = num($0)
    if (n != "pending" && ((n SUBSEP q($0)) in R)) used[n] = 1
    else if (n == "pending" || (n in RN) || (n in used)) { m = ++max; sub(/\] [^ ]+\. /, "] " m ". "); used[m] = 1 }
    else used[n] = 1
  }
  print
}
AWK
node --check "$root/harnesses/claude/templates/workflow/wf-status.mjs"

cat > "$tmp/run.mjs" <<'EOF'
import { readFileSync } from 'node:fs'
const [script] = process.argv.slice(2)
const src = readFileSync(script, 'utf8').replace(/^export const meta/m, 'const meta')
const body = new Function('args', 'agent', 'log', 'phase', 'budget', `return (async () => {${src}})()`)
let fails = 0
const ok = (cond, what) => { if (!cond) { fails++; console.log(`FAIL ${what}`) } else console.log(`ok   ${what}`) }
const filled = (over = {}) => ({
  repo: '/r', default_branch: 'main', integration: 'int', run_dir: '/run', status_tool: '/t/wf-status.mjs',
  owner_questions: 'q.md', bugs: 'b.md', flakes: 'f.md', plans_dir: 'plans', static_check: 'lint',
  test_db_setup: 'db up', test_db_drop: 'db down', build_caches: ['deps'], quality: 'rubric',
  toolchain_rule: 'tools', content_rule: 'no customer data', shared_paths: ['config/'],
  gate_cmds: [{ cmd: 'make gate', result_re: '^\\d+ tests, 0 failures', finished_re: '^Finished in ' }],
  limit_retries: 0, null_retries: 0,
  plans: [{ id: 'P1', slug: 'p1', title: 't', scope: 's' }], ...over,
})
const TASKS = [
  { n: 1, title: 'a', hard: false, kind: 'feature', files: ['src/a/**'], after: [] },
  { n: 2, title: 'b', hard: false, kind: 'mechanical', files: ['src/b.x'], after: [] },
  { n: 3, title: 'c', hard: true, kind: 'fix', files: ['src/a/x'], after: [1] },
  { n: 4, title: 'd', hard: false, kind: 'feature', files: ['config/x'], after: [] },
]
// Status records reach the shell as "$(printf %s <base64> | base64 -d)"; the cases read the decoded JSON.
const dec = t => typeof t === 'string' ? t.replace(/"\$\(printf %s ([A-Za-z0-9+\/=]+) \| base64 -d\)"/g, (_, b) => Buffer.from(b, 'base64').toString('utf8')) : t
const stub = (beh = {}) => {
  const calls = []
  const agent = async (p, o) => {
    calls.push({ label: o.label, model: o.model, prompt: dec(p), raw: p })
    if (/undefined|NaN|\[object Object\]/.test(p)) throw new Error(`bad prompt in ${o.label}`)
    const l = o.label
    if (beh[l.split(':')[0]]) { const r = beh[l.split(':')[0]](l, dec(p)); if (r !== undefined) return r }
    if (l.startsWith('checkpoint')) return { hold: false, summary: 'c' }
    if (l.startsWith('setup')) return { status: 'done', summary: 'ok', wt: '/w', resume_json: '', head: 'abc', merged: false }
    if (l.startsWith('plan-review')) return { verdict: 'pass', findings: [] }
    if (l.startsWith('plan') || /^fix: \S+ plan #/.test(l)) return { plan_file: 'p.md', plan_blob: 'b', tasks: TASKS }
    if (/^(review|re-review|final-review|drift)/.test(l)) return { verdict: 'pass', findings: [], head: 'h' }
    if (l.startsWith('gate')) return { status: 'done', summary: 'g', fix_commits: [], head: 'abcdef0', runs: [{ command: 'make gate', exit_code: 0, result_line: '10 tests, 0 failures', finished_line: 'Finished in 3.0 seconds' }] }
    if (/^fix: \S+ finish$/.test(l)) return { status: 'done', summary: 'ok', head: 'abcdef0', code_commits: [] }
    if (l.startsWith('merge')) return { status: 'done', summary: 'ok', head: 'm', tree_equal: true, branch_head: 'abcdef0' }
    return { status: 'done', summary: 'ok', head: 'h' }
  }
  return { agent, calls }
}
const run = async (a, beh) => { const s = stub(beh); const r = await body(a, s.agent, () => {}, () => {}, undefined); return { r: r.map(e => e && e.why ? { ...e, why: dec(e.why) } : e), calls: s.calls } }
const TAGS = /^(setup|plan|plan-review|implement|review|re-review|fix|final-review|drift|gate|merge|checkpoint|status|wait): /

// 1. unfilled placeholders are refused before any agent call
let x = await run({ plans: [{ id: 'P1', slug: 'p1', title: 't', scope: 's' }] })
ok(x.r[0].status === 'blocked' && /unfilled placeholders/.test(x.r[0].why) && x.calls.length === 0, 'unfilled placeholders refused')
// 2. unknown from
x = await run(filled({ from: 'nope' }))
ok(x.r[0].status === 'blocked' && x.calls.length === 0, 'unknown args.from refused')
// 3. happy path, serial default (max_lanes 1)
x = await run(filled())
ok(x.r[0].status === 'merged', 'serial path merges')
ok(x.calls.every(c => TAGS.test(c.label)), 'every label starts with a phase tag')
ok(!x.calls.some(c => c.label.startsWith('setup: P1 lane')), 'default is one lane (no lane setup)')
ok(x.calls.some(c => c.label.startsWith('drift:')), 'drift audit runs')
ok(x.calls.filter(c => c.label.startsWith('plan-review')).length > 0, 'plan review runs')
ok(x.calls.filter(c => c.label.startsWith('plan-review')).every(c => /When SPEC-01 applies/.test(c.prompt) && /without a recorded spec-review verdict \(https:\/\/github\.com\/Che4ter\/agent-buenzli\/blob\/main\/core\/process\/spec-review\.md\) is an important finding/.test(c.prompt)), 'plan review prompt carries the SPEC-01 spec-review sentence')
ok(x.calls.filter(c => c.label.startsWith('gate:')).length === 1, 'one full gate when nothing changed after it')
// 4. lanes
x = await run(filled({ max_lanes: 2 }))
ok(x.r[0].status === 'merged' && x.calls.some(c => c.label === 'merge: P1 lane T1'), 'two lanes merge')
// 5. plan review failing 3 rounds: hard stop before task 1, stop checkpoint publishes the findings
const failRev = { verdict: 'fail', findings: [{ severity: 'important', problem: 'wrong name' }] }
x = await run(filled(), { 'plan-review': () => failRev })
ok(x.r[0].status === 'blocked' && /plan review fail after 3 rounds/.test(x.r[0].why), 'failed plan review blocks')
ok(!x.calls.some(c => c.label.startsWith('implement')), 'no task starts after a failed plan review')
ok(x.calls.filter(c => c.label.startsWith('plan-review')).length === 3 && x.calls.filter(c => c.label.startsWith('fix: P1 plan')).length === 2, 'three reviews, two revisions, none unreviewed')
ok(/Run stopped/.test(x.calls[x.calls.length - 1].prompt) && /wrong name/.test(x.calls[x.calls.length - 1].prompt), 'stop checkpoint publishes the findings')
// 6. a dead plan reviewer is not a pass
x = await run(filled(), { 'plan-review': () => null })
ok(x.r[0].status === 'blocked' && /review died twice/.test(x.r[0].why), 'dead plan reviewer blocks')
// 7. resume skips the plan review only for a pass record of the same blob
const resumeFail = JSON.stringify({ found: true, plan_review: { verdict: 'fail', plan_blob: 'b' }, done: [], steps_done: [] })
x = await run(filled(), { setup: (l) => l === 'setup: P1' ? { status: 'done', summary: 'ok', wt: '/w', resume_json: resumeFail, head: 'a', merged: false } : undefined })
ok(x.calls.some(c => c.label.startsWith('plan-review')), 'a fail record does not skip the plan review')
const resumePass = JSON.stringify({ found: true, plan_review: { verdict: 'pass', plan_blob: 'b' }, done: [], steps_done: [] })
x = await run(filled(), { setup: (l) => l === 'setup: P1' ? { status: 'done', summary: 'ok', wt: '/w', resume_json: resumePass, head: 'a', merged: false } : undefined })
ok(!x.calls.some(c => c.label.startsWith('plan-review')), 'a pass record skips the plan review')
// 8. final review with an important finding in every round: BLOCKED, no merge
x = await run(filled(), { 'final-review': () => failRev })
ok(x.r[0].status === 'blocked' && /final review still failing after 3 rounds/.test(x.r[0].why), 'final review blocks after 3 rounds')
ok(!x.calls.some(c => c.label === 'merge: P1') && x.calls.filter(c => c.label.startsWith('final-review')).length === 3, 'no merge, max 3 final rounds')
// 9. gate evidence: a non-verbatim line is rejected twice, then blocked
x = await run(filled(), { gate: () => ({ status: 'done', summary: 'g', fix_commits: [], runs: [{ command: 'make gate', exit_code: 0, result_line: 'all green', finished_line: 'Finished in 1 s' }] }) })
ok(x.r[0].status === 'blocked' && /evidence rejected twice/.test(x.r[0].why), 'gate evidence enforced')
// 10. gate-fix commits get a review
x = await run(filled(), { gate: () => ({ status: 'done', summary: 'g', fix_commits: ['abc1234'], runs: [{ command: 'make gate', exit_code: 0, result_line: '10 tests, 0 failures', finished_line: 'Finished in 3.0 seconds' }] }) })
ok(x.calls.some(c => c.label.startsWith('re-review: gate: P1') && /abc1234/.test(c.prompt)), 'gate-fix commits are reviewed')
// 11. a domain limit in a blocked summary is not a usage-limit wait
x = await run(filled(), { implement: () => ({ status: 'blocked', summary: 'upload size limit exceeded in the parser' }) })
ok(x.r[0].status === 'blocked' && x.calls.filter(c => c.label.startsWith('implement')).length === 1, 'domain limit text is not retried')
// 12. HOLD before the first plan
x = await run(filled(), { checkpoint: () => ({ hold: true, hold_reason: 'owner', summary: 'c' }) })
ok(x.r[0].status === 'held' && !x.calls.some(c => c.label.startsWith('setup')), 'HOLD is checked before the first plan')
// 13. last plan: no deferral owner
x = await run(filled(), {})
ok(x.calls.filter(c => /^fix: /.test(c.label) || c.label === 'merge: P1').every(c => !/owner P\d|deferral rule/.test(c.prompt)) && x.calls.some(c => c.label === 'fix: P1 finish' && /Nothing is deferred to a later plan/.test(c.prompt)), 'no finding is deferred to a later plan')
x = await run(filled({ plans: [{ id: 'P1', slug: 'p1', title: 't', scope: 's' }, { id: 'P2', slug: 'p2', title: 't', scope: 's' }] }))
ok(x.r.filter(r => r.status === 'merged').length === 2 && !x.calls.some(c => /with owner P2/.test(c.prompt)), 'no deferral to the next plan either')
// 14. a relaunch with an owed gate (a fix after the last gate) gates again before the merge
const resumeAt = (extra) => ({ setup: (l) => l === 'setup: P1' ? { status: 'done', summary: 'ok', wt: '/w', head: 'abcdef0', merged: false, resume_json: JSON.stringify({ found: true, chain_valid: true, plan_review: { verdict: 'pass', plan_blob: 'b' }, done: ['1', '2', '3', '4'], steps_done: ['gate', 'final_review', 'drift'], ...extra }) } : undefined })
const labelsOf = x => x.calls.map(c => c.label)
const before = (x, a, b) => { const l = labelsOf(x); const i = l.findIndex(v => v.startsWith(a)), j = l.indexOf(b); return i >= 0 && j >= 0 && i < j }
x = await run(filled(), resumeAt({ gate_head: 'abcdef0', gate_owed: true }))
ok(x.r[0].status === 'merged' && before(x, 'gate: P1 pre-merge', 'merge: P1'), 'owed gate from the ledger runs before the merge')
ok(!x.calls.some(c => c.label.startsWith('implement') || c.label.startsWith('final-review')), 'resume skipped the done work')
x = await run(filled(), resumeAt({ gate_head: '1234567', gate_owed: false }))
ok(before(x, 'gate: P1 pre-merge', 'merge: P1'), 'a recorded gate head that differs from the branch head gates again')
x = await run(filled(), resumeAt({ gate_head: 'abcdef0', gate_owed: false }))
ok(!x.calls.some(c => c.label.startsWith('gate:')) && x.calls.some(c => c.label === 'merge: P1' && /must equal abcdef0/.test(c.prompt)), 'gated head merges without a new gate; the merge checks the gate head')
x = await run(filled(), { gate: () => null })
ok(x.r[0].status === 'blocked' && !x.calls.some(c => c.label === 'merge: P1'), 'no merge without a gate')
// 15. the drift record carries the head after the drift fixes
let driftCalls = 0
x = await run(filled(), { drift: () => (driftCalls++ === 0 ? { verdict: 'fail', head: 'd0d0d0d', findings: [{ severity: 'important', problem: 'dup' }] } : undefined), fix: (l) => l === 'fix: P1 drift' ? { status: 'done', summary: 'ok', head: 'f1f1f1f' } : undefined })
const driftRec = x.calls.find(c => c.label.startsWith('status:') && /"step":"drift"/.test(c.prompt))
ok(driftRec && /"step":"drift","fixed":true,"head":"f1f1f1f"/.test(driftRec.prompt), 'drift record has the post-fix head and fixed: true')
// 16. a code fix in the finish step is reviewed and gated before the merge
x = await run(filled(), { fix: (l) => l === 'fix: P1 finish' ? { status: 'done', summary: 'ok', head: 'c0de123', code_commits: ['c0de123'] } : undefined })
ok(before(x, 're-review: P1 finish-fix', 'merge: P1') && before(x, 'gate: P1 pre-merge', 'merge: P1'), 'finish code fix reviewed and gated before the merge')
ok(x.calls.some(c => c.label === 'merge: P1' && /Do not change code/.test(c.prompt)) && x.calls.some(c => c.label === 'fix: P1 finish' && /code change is allowed/.test(c.prompt)), 'finish and merge texts agree')
// 17. merged in git without a merge record (the merge agent died after git merge): recover, gate, record
const mergedSetup = (extra) => ({ setup: (l) => l === 'setup: P1' ? { status: 'done', summary: 'ok', wt: '/w', head: 'abcdef0', merged: true, resume_json: JSON.stringify({ found: true, done: ['1', '2', '3', '4'], steps_done: ['gate', 'final_review', 'drift', 'merge_started'], gate_head: 'abcdef0', gate_owed: false, ...extra }) } : undefined })
x = await run(filled(), { ...mergedSetup({}), merge: (l) => l === 'merge: P1 recover' ? { status: 'done', summary: 'ok', head: 'm', tree_equal: false, branch_head: 'abcdef0' } : undefined })
ok(x.r[0].status === 'merged' && before(x, 'merge: P1 recover', 'gate: P1 on int') && x.calls.some(c => c.label.startsWith('status:') && /"step":"merge"/.test(c.prompt) && /"int_gate":"green"/.test(c.prompt)), 'merged without a record: recovery gates the integration branch, then records the merge')
ok(x.calls.some(c => c.label === 'merge: P1 recover' && /HANDOVER/.test(c.prompt)) && !x.calls.some(c => c.label.startsWith('plan:')), 'recovery writes a missing handover and skips the plan work')
x = await run(filled(), { ...mergedSetup({}), merge: (l) => l === 'merge: P1 recover' ? { status: 'done', summary: 'ok', head: 'm', tree_equal: false, branch_head: 'abcdef0' } : undefined, gate: (l) => l.includes(' on int') ? { status: 'blocked', summary: 'red', fix_commits: [], head: 'x', runs: [] } : undefined })
ok(x.r[0].status === 'blocked' && !x.calls.some(c => c.label.startsWith('status:') && /"step":"merge"/.test(c.prompt)), 'a red integration gate writes no merge record')
x = await run(filled(), mergedSetup({ steps_done: ['gate', 'final_review', 'drift', 'merge_started', 'merge'] }))
ok(x.r[0].status === 'already merged' && !x.calls.some(c => c.label.startsWith('merge:') || c.label.startsWith('gate:')), 'a merge record skips the plan')
// 18. a mid-task relaunch with an owed gate runs one full gate on the head, not two
x = await run(filled(), { setup: (l) => l === 'setup: P1' ? { status: 'done', summary: 'ok', wt: '/w', head: 'a', merged: false, resume_json: JSON.stringify({ found: true, done: ['1', '2'], steps_done: [], plan_review: { verdict: 'pass', plan_blob: 'b' }, gate_head: '1111111', gate_owed: true }) } : undefined })
ok(x.r[0].status === 'merged' && x.calls.filter(c => c.label.startsWith('gate:')).length === 1, 'an owed gate is settled by this launch\'s gate on the same head')
// 19. the script checks the merged branch head against the gate head
x = await run(filled(), { merge: () => ({ status: 'done', summary: 'ok', head: 'm', tree_equal: true, branch_head: '9999999' }) })
ok(x.r[0].status === 'blocked' && /not the gated head/.test(x.r[0].why) && /reset --hard m\^1/.test(x.r[0].why) && /cherry-pick/.test(x.r[0].why), 'a merged branch head other than the gated head blocks, with the reset recovery line for that merge commit')
ok(x.calls.some(c => c.label === 'merge: P1' && /Gate check, BEFORE any merge/.test(c.prompt)), 'the merge step checks the head before merging')
// 20. minors found after the finish step: a second finish pass fixes them, still open after it -> BLOCKED
const withMinor = { verdict: 'pass', head: 'abcdef0', findings: [{ severity: 'minor', problem: 'late typo' }] }
const finCode = (l) => /^fix: P1 finish/.test(l) ? { status: 'done', summary: 'ok', head: 'abcdef0', code_commits: ['c0de123'] } : undefined
let lateCalls = 0
x = await run(filled(), { fix: finCode, 're-review': (l) => l.includes('finish-fix') && lateCalls++ === 0 ? withMinor : undefined })
ok(x.r[0].status === 'merged' && x.calls.some(c => c.label === 'fix: P1 finish #2' && /late typo/.test(c.prompt)), 'a minor from the finish-fix review gets a second finish pass')
x = await run(filled(), { fix: finCode, 're-review': (l) => l.includes('finish-fix') ? withMinor : undefined })
ok(x.r[0].status === 'merged' && x.calls.some(c => c.label === 'park minors: P1' && /late typo/.test(c.prompt)), 'minors still open after two finish passes are parked, the plan merges')
x = await run(filled(), { merge: () => ({ status: 'done', summary: 'ok', head: 'm', tree_equal: false, branch_head: 'abcdef0' }), gate: (l) => l.includes(' on int') ? { status: 'done', summary: 'g', fix_commits: ['1nt1234'], head: 'i', runs: [{ command: 'make gate', exit_code: 0, result_line: '10 tests, 0 failures', finished_line: 'Finished in 3.0 seconds' }] } : undefined, 're-review': (l) => l.includes('gate-fix') ? withMinor : undefined })
ok(x.r[0].status === 'merged' && x.calls.some(c => c.label === 'park minors: P1' && /late typo/.test(c.prompt) && /after the merge/.test(c.prompt)), 'a minor from the integration gate-fix review is parked; the merge is recorded')
// 21. minors of skipped post-implement steps come back from the ledger
x = await run(filled(), resumeAt({ gate_head: 'abcdef0', gate_owed: false, open_minors: [{ where: 'final review lib/x', problem: 'stale wording' }] }))
ok(x.calls.some(c => c.label === 'fix: P1 finish' && /stale wording/.test(c.prompt)) && !x.calls.some(c => c.label.startsWith('final-review')), 'persisted minors reach the finish step after a relaunch')
x = await run(filled())
ok(x.calls.some(c => c.label.startsWith('status:') && /"step":"minors"/.test(c.prompt)), 'open minors are written to the ledger')
// 22. the integration gate is its own record and does not replace the gate head
x = await run(filled(), { merge: () => ({ status: 'done', summary: 'ok', head: 'm', tree_equal: false, branch_head: 'abcdef0' }) })
ok(x.r[0].status === 'merged' && x.calls.some(c => c.label.startsWith('status:') && /"step":"int_gate"/.test(c.prompt)) && !x.calls.some(c => c.label.startsWith('status:') && /"step":"gate","label":"gate: P1 on int/.test(c.prompt)), 'integration gate recorded as int_gate')
// 23. recovery re-reviews commits on the integration branch after the merge commit
x = await run(filled(), { ...mergedSetup({}), merge: (l) => l === 'merge: P1 recover' ? { status: 'done', summary: 'ok', head: 'm', tree_equal: false, branch_head: 'abcdef0', post_merge_commits: ['dead123'] } : undefined, 're-review': (l) => l.includes('integration-fix') ? { verdict: 'fail', findings: [{ severity: 'important', problem: 'weakened test' }] } : undefined })
ok(x.r[0].status === 'blocked' && /integration-fix review failed/.test(x.r[0].why) && x.calls.some(c => c.label === 're-review: P1 integration-fix' && /dead123/.test(c.prompt)) && !x.calls.some(c => c.label.startsWith('status:') && /"step":"merge"/.test(c.prompt)), 'a rejected integration fix is reviewed again on recovery and blocks')

// 24. merge detection uses the ledger: merged in git without this run's merge_started record is not recovered
x = await run(filled(), mergedSetup({ steps_done: ['gate', 'final_review', 'drift'] }))
ok(x.r[0].status === 'blocked' && /no merge by this run/.test(x.r[0].why) && !x.calls.some(c => c.label.startsWith('merge:')), 'a merge the run did not start is not recovered')
x = await run(filled())
const msIdx = x.calls.findIndex(c => c.label.startsWith('status:') && /"step":"merge_started"/.test(c.prompt))
ok(msIdx >= 0 && msIdx < labelsOf(x).indexOf('merge: P1'), 'merge_started is written before the merge')
// 25. a reverted merge is reported with the reset line, not looped into the ungated check
x = await run(filled(), { ...mergedSetup({}), merge: (l) => l === 'merge: P1 recover' ? { status: 'done', summary: 'ok', head: 'm', tree_equal: false, branch_head: 'abcdef0', reverted: true } : undefined })
ok(x.r[0].status === 'blocked' && /a revert does not un-merge/.test(x.r[0].why) && /reset --hard/.test(x.r[0].why) && !x.calls.some(c => c.label.startsWith('gate:')), 'a reverted merge stops with the reset line')
// 26. open minors from the ledger block a recovery until a reviewed integration commit fixes them
x = await run(filled(), mergedSetup({ open_minors: [{ where: 'gate-fix review', problem: 'left typo' }] }))
ok(x.r[0].status === 'blocked' && /open minors from the ledger/.test(x.r[0].why) && /left typo/.test(x.r[0].why) && !x.calls.some(c => c.label.startsWith('status:') && /"step":"merge"/.test(c.prompt)), 'recovery with open minors and no fix commit blocks')
x = await run(filled(), { ...mergedSetup({ open_minors: [{ where: 'gate-fix review', problem: 'left typo' }] }), merge: (l) => l === 'merge: P1 recover' ? { status: 'done', summary: 'ok', head: 'm', tree_equal: true, branch_head: 'abcdef0', post_merge_commits: ['f1x0001'] } : undefined })
ok(x.r[0].status === 'merged' && x.calls.some(c => c.label === 're-review: P1 integration-fix' && /left typo/.test(c.prompt) && /f1x0001/.test(c.prompt)), 'a reviewed integration fix that addresses the open minors lets the recovery record the merge')
// 27. minors of a lane awaiting merge are reloaded
x = await run(filled({ max_lanes: 2 }), { setup: (l) => l === 'setup: P1' ? { status: 'done', summary: 'ok', wt: '/w', head: 'a', merged: false, resume_json: JSON.stringify({ found: true, done: ['2', '3', '4'], steps_done: [], plan_review: { verdict: 'pass', plan_blob: 'b' }, lane_ready: [{ n: '1', lane_branch: 'lane/p1-t1', lane_base: 'x', minors_left: [{ where: 'lib/a', problem: 'lane typo' }] }] }) } : undefined })
ok(x.calls.some(c => c.label === 'merge: P1 lane T1') && x.calls.some(c => /^(fix: P1 final|fix: P1 finish)/.test(c.label) && /lane typo/.test(c.prompt)), 'a lane-ready task\'s minors are fixed after the relaunch')
// 28. recovery skips the checkpoint's owner-answer commits, and the checkpoint marks them
x = await run(filled(), mergedSetup({}))
ok(x.calls.some(c => c.label === 'merge: P1 recover' && /does not start with "checkpoint: "/.test(c.prompt)) && x.calls.some(c => c.label.startsWith('checkpoint:') && /"checkpoint: apply <file name>"/.test(c.prompt)), 'checkpoint answer commits are marked and excluded from post-merge commits')

// 29. plan-review minors are persisted right after the review
x = await run(filled(), { 'plan-review': () => ({ verdict: 'pass', findings: [{ severity: 'minor', problem: 'plan wording' }] }), implement: () => ({ status: 'blocked', summary: 'stuck' }) })
const snapIdx = x.calls.findIndex(c => c.label.startsWith('status:') && /"step":"minors"/.test(c.prompt) && /plan wording/.test(c.prompt))
ok(x.r[0].status === 'blocked' && snapIdx >= 0, 'plan-review minors reach the ledger before a task blocks')
// 30. a reverted (pushed) merge leaves the run with a record command; a merge record then skips the plan
x = await run(filled(), { ...mergedSetup({}), merge: (l) => l === 'merge: P1 recover' ? { status: 'done', summary: 'ok', head: 'm', tree_equal: false, branch_head: 'abcdef0', reverted: true } : undefined })
ok(/the plan leaves this run/.test(x.r[0].why) && /"step":"merge","int_gate":"owner"/.test(x.r[0].why), 'pushed case: the stop names the merge record command')
// 31. drift re-review minors are routed to the finish step
let dc = 0
x = await run(filled(), { drift: () => (dc++ === 0 ? { verdict: 'fail', head: 'd0d0d0d', findings: [{ severity: 'important', problem: 'dup' }] } : undefined), 're-review': (l) => l === 're-review: P1 drift' ? { verdict: 'pass', findings: [{ severity: 'minor', problem: 'drift nit' }] } : undefined })
ok(x.calls.some(c => /^fix: P1 finish/.test(c.label) && /drift nit/.test(c.prompt)), 'a drift re-review minor reaches the finish step')
// 32. minors of a blocking final-review round are in that round's fix wave
let fc = 0
x = await run(filled(), { 'final-review': () => (fc++ === 0 ? { verdict: 'fail', head: 'abcdef0', findings: [{ severity: 'important', problem: 'real bug' }, { severity: 'minor', problem: 'side nit' }] } : undefined) })
ok(x.calls.some(c => c.label === 'fix: P1 final #1' && /real bug/.test(c.prompt) && /side nit/.test(c.prompt)), 'a blocking round\'s minor is in its fix wave')
// 33. a merge_started record that cannot be written refuses the merge
x = await run(filled(), { status: (l, p) => /"step":"merge_started"/.test(p) ? { status: 'blocked', summary: 'disk full' } : undefined })
ok(x.r[0].status === 'blocked' && /merge_started record could not be written/.test(x.r[0].why) && !x.calls.some(c => c.label === 'merge: P1'), 'no merge without a written merge_started record')
// 34. recovery gates post-merge code commits even when the merged tree equals the plan tree
x = await run(filled(), { ...mergedSetup({}), merge: (l) => l === 'merge: P1 recover' ? { status: 'done', summary: 'ok', head: 'm', tree_equal: true, branch_head: 'abcdef0', post_merge_commits: ['c0de999'] } : undefined })
ok(x.r[0].status === 'merged' && x.calls.some(c => c.label === 'gate: P1 on int') && x.calls.some(c => c.label.startsWith('status:') && /"int_gate":"green"/.test(c.prompt)), 'post-merge code commits are gated on recovery')
// 35. a merge the run did not start names how to record it and how to undo it
x = await run(filled(), mergedSetup({ steps_done: ['gate', 'final_review', 'drift'] }))
ok(/"step":"merge_started"/.test(x.r[0].why) && /reset --hard/.test(x.r[0].why) && /cherry-pick/.test(x.r[0].why), 'the foreign-merge stop names the record and the undo commands')

// 36. final-review minors are saved before a stop (blocking round 3, and a fix agent that dies)
x = await run(filled(), { 'final-review': () => ({ verdict: 'fail', head: 'abcdef0', findings: [{ severity: 'important', problem: 'still bad' }, { severity: 'minor', problem: 'r3 nit' }] }) })
ok(x.r[0].status === 'blocked' && x.calls.some(c => c.label.startsWith('status:') && /"step":"minors"/.test(c.prompt) && /r3 nit/.test(c.prompt)), 'round-3 minors are saved before the stop')
x = await run(filled(), { 'final-review': () => ({ verdict: 'fail', head: 'abcdef0', findings: [{ severity: 'important', problem: 'bad' }, { severity: 'minor', problem: 'wave nit' }] }), fix: (l) => l.startsWith('fix: P1 final') ? null : undefined })
ok(x.r[0].status === 'blocked' && /final fix/.test(x.r[0].why) && x.calls.some(c => c.label.startsWith('status:') && /"step":"minors"/.test(c.prompt) && /wave nit/.test(c.prompt)), 'wave minors are saved when the fix agent dies')
// 37. the foreign-merge stop does not overpromise, and its record command escapes quotes
x = await run(filled({ plans: [{ id: "Q'1", slug: 'q1', title: 't', scope: 's' }] }), { setup: (l) => l.startsWith('setup: Q') ? { status: 'done', summary: 'ok', wt: '/w', head: 'abcdef0', merged: true, resume_json: JSON.stringify({ found: true, steps_done: [], gate_head: 'abcdef0' }) } : undefined })
ok(/accepts it only if the merged head is the gated head/.test(x.r[0].why) && /"plan":"Q'1"/.test(x.r[0].why) && !/'\{"plan":"Q'1/.test(x.r[0].why), 'the record command escapes quotes; the advice does not overpromise')
ok(/\[ -z "\$c" \] \|\| git -C \S+ cherry-pick \$c/.test(x.r[0].why) && /cherry-pick --continue/.test(x.r[0].why), 'the un-merge line guards an empty cherry-pick and says how to resolve a conflict')
ok(/resolve every conflicted file the same way/.test(x.r[0].why) && /drop the lines the plan itself added/.test(x.r[0].why) && /tick the plan's questions by hand/.test(x.r[0].why) && /do not answer them again/.test(x.r[0].why), 'the un-merge line names the every-file resolution and the re-tick by hand')
x = await run(filled())
ok(x.calls.some(c => c.label === 'merge: P1' && /number AND its question text/.test(c.prompt) && /owner conflict/.test(c.prompt) && /different questions even with the same number/.test(c.prompt)), 'the merge step carries the questions-file rule')
x = await run(filled({ max_lanes: 2 }))
ok(x.calls.some(c => c.label === 'merge: P1 lane T1' && /number AND its question text/.test(c.prompt) && /owner conflict/.test(c.prompt) && /incoming side's duplicate the next free number/.test(c.prompt)), 'the lane merge carries the same questions-file rule')
ok(x.calls.some(c => c.label.startsWith('checkpoint:') && /leave the question line unchanged, tick it and append . -> <answer>./.test(c.prompt)), 'the checkpoint pins the tick format the merge rule relies on')

// 38. agent budget per launch
x = await run(filled({ max_agents: 1 }))
ok(x.r[0].status === 'blocked' && /agent budget reached \(1 calls\); relaunch to continue/.test(x.r[0].why) && !x.calls.some(c => c.label.startsWith('setup') || c.label.startsWith('implement')) && x.calls.some(c => c.label === 'checkpoint: stopped at P1'), 'budget stops calls; a checkpoint call still goes through')
// 39. a status record with quotes and a command substitution decodes to the same JSON
x = await run(filled())
const stRec = x.calls.find(c => c.label.startsWith('status:') && /printf %s /.test(c.raw))
ok(stRec && /base64 -d/.test(stRec.raw) && !/'\{/.test(stRec.raw), 'status records are passed base64-encoded')
x = await run(filled({ plans: [{ id: 'P1', slug: 'p1', title: 't', scope: 's' }] }), { 'plan-review': () => ({ verdict: 'pass', findings: [{ severity: 'minor', problem: `it's "q" $(x)` }] }) })
const mrec = x.calls.filter(c => c.label.startsWith('status:')).map(c => [...c.raw.matchAll(/printf %s ([A-Za-z0-9+\/=]+) \| base64 -d/g)].map(m => Buffer.from(m[1], 'base64').toString('utf8'))).flat().find(t => /"step":"minors"/.test(t) && /\$\(x\)/.test(t))
ok(mrec && JSON.parse(mrec).open[0].problem === `it's "q" $(x)` && !x.calls.some(c => c.label.startsWith('status:') && /\$\(x\)/.test(c.raw)), 'status record survives quotes: decodes to the same JSON')
// 40. leftover minors are parked, the plan is merged
x = await run(filled(), { fix: finCode, 're-review': (l) => l.includes('finish-fix') ? withMinor : undefined })
ok(x.r[0].status === 'merged' && x.calls.some(c => c.label === 'park minors: P1' && /late typo/.test(c.prompt) && /# Parked minors: owner triage/.test(c.prompt)), 'leftover minors are parked')
// 41. final review model and focus per plan
x = await run(filled({ plans: [{ id: 'P1', slug: 'p1', title: 't', scope: 's', final_review_model: 'sonnet', final_review_focus: 'Look hard at the export path.' }] }))
ok(x.calls.some(c => c.label.startsWith('final-review:') && c.model === 'sonnet' && /Look hard at the export path\./.test(c.prompt)), 'final review model and focus')
x = await run(filled())
ok(x.calls.some(c => c.label.startsWith('final-review:') && c.model === 'opus'), 'final review model defaults to opus')
// 42. the rubric says a no-issue note is not a finding
ok(x.calls.some(c => /^(review|plan-review|final-review)/.test(c.label) && /is not a finding/.test(c.prompt)), 'rubric says no-issue is not a finding')
// 41b. final_review_focus ends its own line
x = await run(filled({ plans: [{ id: 'P1', slug: 'p1', title: 't', scope: 's', final_review_focus: 'Check the export log merge' }] }))
ok(x.calls.some(c => c.label.startsWith('final-review:') && /Check the export log merge\nWhole-branch review:/.test(c.prompt)), 'final review focus is followed by a newline')
// 41c. a review the budget blocked is never judged or recorded as a pass
{
  const passRecs0 = (calls) => calls.filter(c => c.label.startsWith('status:')).map(c => c.prompt).filter(t => /"step":"(final_review|plan_review)"/.test(t) && /"verdict":"pass"/.test(t) || /"step":"task"/.test(t) && /"review":"pass"/.test(t))
  const base = await run(filled())
  ok(passRecs0(base.calls).length >= 3, 'the unbudgeted run records final_review, plan_review and task passes')
  const nth = (re) => base.calls.findIndex(c => re.test(c.label))
  const passRecs = (calls) => calls.filter(c => c.label.startsWith('status:')).map(c => c.prompt).filter(t => /"step":"(final_review|plan_review)"/.test(t) && /"verdict":"pass"/.test(t) || /"step":"task"/.test(t) && /"review":"pass"/.test(t))
  for (const [re, what] of [[/^final-review:/, 'final review'], [/^review: P1 T/, 'task review'], [/^plan-review:/, 'plan review'], [/^drift:/, 'drift audit']]) {
    const n = nth(re)
    x = await run(filled({ max_agents: n }))
    ok(x.r[0].status === 'blocked' && /budget/.test(x.r[0].why) && !x.calls.some(c => /^merge: P1$/.test(c.label)), `a budget-blocked ${what} stops the plan`)
    if (what === 'final review') ok(!passRecs(x.calls).some(t => /"step":"final_review"/.test(t)), 'no final_review pass is recorded when the budget blocked the review')
    if (what === 'task review') ok(!passRecs(x.calls).some(t => /"step":"task"/.test(t)), 'no task review pass is recorded when the budget blocked the review')
    if (what === 'plan review') ok(!passRecs(x.calls).some(t => /"step":"plan_review"/.test(t)), 'no plan_review pass is recorded when the budget blocked the review')
  }
}
// 41d. minors stay in the list until the park call reports done
x = await run(filled(), { fix: finCode, 're-review': (l) => l.includes('finish-fix') ? withMinor : undefined, 'park minors': () => null })
ok(x.r[0].status === 'blocked' && /late typo/.test(x.r[0].why) && !x.calls.some(c => /^merge: P1$/.test(c.label)), 'a failed park call stops the plan with the minors listed')
x = await run(filled(), { fix: finCode, 're-review': (l) => l.includes('finish-fix') ? withMinor : undefined, 'park minors': () => ({ status: 'blocked', summary: 'git problem' }) })
ok(x.r[0].status === 'blocked' && /late typo/.test(x.r[0].why), 'a blocked park call stops the plan with the minors listed')
x = await run(filled(), { merge: () => ({ status: 'done', summary: 'ok', head: 'm', tree_equal: false, branch_head: 'abcdef0' }), gate: (l) => l.includes(' on int') ? { status: 'done', summary: 'g', fix_commits: ['1nt1234'], head: 'i', runs: [{ command: 'make gate', exit_code: 0, result_line: '10 tests, 0 failures', finished_line: 'Finished in 3.0 seconds' }] } : undefined, 're-review': (l) => l.includes('gate-fix') ? withMinor : undefined, 'park minors': () => null })
ok(x.r[0].status === 'blocked' && /late typo/.test(x.r[0].why), 'a failed park call after the merge keeps the minors and blocks')
// 43. the template carries no one-off text
{
  const { readFileSync } = await import('node:fs')
  const t = readFileSync(script, 'utf8')
  ok(!/merge_to_default/.test(t) && !/night run/i.test(t) && !/0\.4\.0/.test(t), 'no one-night text')
}

// Gate-line patterns documented per stack in core/process/overnight-workflow.md section 5
const pats = {
  'ExUnit': ['^\\d+ tests?, 0 failures', '^Finished in ', '120 tests, 0 failures, 3 excluded', 'Finished in 3.1 seconds (1.0s async, 2.1s sync)'],
  'pytest': ['^=+ \\d+ passed', ' in \\d+(\\.\\d+)?s', '===== 120 passed in 3.10s =====', '===== 120 passed in 3.10s ====='],
  'Go': ['^ok\\s', '\\s\\d+(\\.\\d+)?s$', 'ok  \texample.com/pkg\t0.312s', 'ok  \texample.com/pkg\t0.312s'],
  'Gradle': ['^BUILD SUCCESSFUL', '^BUILD SUCCESSFUL in ', 'BUILD SUCCESSFUL in 1m 2s', 'BUILD SUCCESSFUL in 1m 2s'],
  'cargo': ['^test result: ok\\.', 'finished in \\d', 'test result: ok. 42 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.52s', 'test result: ok. 42 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.52s'],
}
for (const [k, [r, f, rl, fl]] of Object.entries(pats)) ok(new RegExp(r).test(rl) && new RegExp(f).test(fl), `gate patterns: ${k}`)
process.exit(fails ? 1 : 0)
EOF
node "$tmp/run.mjs" "$root/harnesses/claude/templates/workflow/plan-chain.js"

# wf-status.mjs on a temporary repository
repo="$tmp/repo"
git init -q "$repo"
git -C "$repo" -c user.name=t -c user.email=t@example.invalid commit -q --allow-empty -m "XP1 Task 1: other plan"
tool="$root/harnesses/claude/templates/workflow/wf-status.mjs"
st="$tmp/runs/P1-status.json"
node "$tool" append "$st" "$repo" '{"plan":"P1","step":"task","n":"1","state":"done","head":"@HEAD"}' '{"plan":"P1","step":"plan_review","verdict":"fail","plan_blob":"b"}' >/dev/null
out=$(node "$tool" resume "$st" P1 HEAD "$repo")
case "$out" in *'"done":[]'*) echo "ok   anchored grep: XP1 commit does not count for P1" ;; *) echo "FAIL anchored grep: $out"; exit 1 ;; esac
case "$out" in *'"verdict":"fail"'*) echo "ok   resume returns the plan-review verdict" ;; *) echo "FAIL verdict: $out"; exit 1 ;; esac
git -C "$repo" -c user.name=t -c user.email=t@example.invalid commit -q --allow-empty -m "P1 Task 1: this plan"
out=$(node "$tool" resume "$st" P1 HEAD "$repo")
case "$out" in *'"done":["1"]'*) echo "ok   own task commit counts" ;; *) echo "FAIL own commit: $out"; exit 1 ;; esac
git -C "$repo" branch -q lane/p1-t2
git -C "$repo" -c user.name=t -c user.email=t@example.invalid commit -q --allow-empty -m "unrelated"
git -C "$repo" checkout -q lane/p1-t2
git -C "$repo" -c user.name=t -c user.email=t@example.invalid commit -q --allow-empty -m "P1 Task 2: lane work"
node "$tool" append "$st" "$repo" '{"plan":"P1","step":"task","n":"2","state":"impl","lane_branch":"lane/p1-t2","lane_base":"x"}' >/dev/null
out=$(node "$tool" resume "$st" P1 HEAD "$repo")
case "$out" in *'"impl_in_lane":[{"n":"2"'*) echo "ok   implemented lane task resumes into review" ;; *) echo "FAIL lane resume: $out"; exit 1 ;; esac
node "$tool" append "$st" "$repo" '{"plan":"P1","step":"gate","head":"aaaaaaa"}' '{"plan":"P1","step":"final_review","fixed":true,"head":"bbbbbbb"}' >/dev/null
out=$(node "$tool" resume "$st" P1 HEAD "$repo")
case "$out" in *'"gate_head":"aaaaaaa","gate_owed":true'*) echo "ok   a fix after the gate makes the gate owed" ;; *) echo "FAIL gate owed: $out"; exit 1 ;; esac
node "$tool" append "$st" "$repo" '{"plan":"P1","step":"gate","head":"ccccccc"}' >/dev/null
out=$(node "$tool" resume "$st" P1 HEAD "$repo")
case "$out" in *'"gate_head":"ccccccc","gate_owed":false'*) echo "ok   a later gate settles it" ;; *) echo "FAIL gate settled: $out"; exit 1 ;; esac
node "$tool" append "$st" "$repo" '{"plan":"P1","step":"int_gate","head":"ddddddd"}' >/dev/null
out=$(node "$tool" resume "$st" P1 HEAD "$repo")
case "$out" in *'"gate_head":"ccccccc"'*) echo "ok   an integration gate keeps the plan gate head" ;; *) echo "FAIL int gate: $out"; exit 1 ;; esac
node "$tool" append "$st" "$repo" '{"plan":"P1","step":"task","n":"9","state":"done","minors_left":[{"where":"a","problem":"old"}]}' '{"plan":"P1","step":"minors","open":[{"where":"b","problem":"snap"}]}' >/dev/null
out=$(node "$tool" resume "$st" P1 HEAD "$repo")
case "$out" in *'"open_minors":[{"where":"b","problem":"snap"}]'*) echo "ok   resume returns the open-minors snapshot" ;; *) echo "FAIL minors snapshot: $out"; exit 1 ;; esac
# The documented un-merge: a reset to the merge's first parent un-merges, a revert does not.
u="$tmp/unmerge"; git init -q -b int "$u"; G() { git -C "$u" -c user.name=t -c user.email=t@example.invalid "$@"; }
G commit -q --allow-empty -m base; G checkout -q -b feat; echo x > "$u/x"; G add x; G commit -q -m feat; G checkout -q int
G merge -q --no-ff feat -m "merge feat"; m=$(G rev-parse HEAD)
G revert --no-edit -m 1 "$m" >/dev/null
case "$(G branch --merged int)" in *feat*) echo "ok   after git revert -m 1 the branch still counts as merged" ;; *) echo "FAIL revert"; exit 1 ;; esac
G revert --no-edit HEAD >/dev/null   # back to the merged state for the documented procedure
G checkout -q -b ans; echo a > "$u/answers.md"; G add answers.md; G commit -q -m "checkpoint: apply ANSWERS-1.md"; G checkout -q int; G merge -q --ff-only ans
old=$(G rev-parse HEAD); G reset -q --hard "$m^1"
# shellcheck disable=SC2046 # reason: the documented command; the list of commit shas is split on purpose
G cherry-pick $(G log --reverse --format=%H --grep '^checkpoint: apply' "$m..$old") >/dev/null
case "$(G branch --merged int)" in *feat*) echo "FAIL reset still merged"; exit 1 ;; *) echo "ok   the documented reset un-merges the branch" ;; esac
if [ -f "$u/answers.md" ] && [ ! -f "$u/x" ]; then echo "ok   the owner-answer commit is kept, the plan content is gone"; else echo "FAIL answers lost"; exit 1; fi
# Without answer commits the guarded cherry-pick is a no-op, not a usage error.
v="$tmp/noanswers"; git init -q -b int "$v"; V() { git -C "$v" -c user.name=t -c user.email=t@example.invalid "$@"; }
V commit -q --allow-empty -m base; V checkout -q -b feat; V commit -q --allow-empty -m feat; V checkout -q int; V merge -q --no-ff feat -m m; mv=$(V rev-parse HEAD)
old=$(V rev-parse HEAD); V reset -q --hard "$mv^1"; c=$(V log --reverse --format=%H --grep '^checkpoint: apply' "$mv..$old")
# shellcheck disable=SC2086 # reason: the list of commit shas is split on purpose (one argument per commit)
if [ -z "$c" ] || V cherry-pick $c; then echo "ok   no answer commits: the guarded cherry-pick does nothing"; else echo "FAIL empty cherry-pick"; exit 1; fi
# An answer that touches a question the plan itself added conflicts. The documented resolution (keep the pre-merge
# lines plus the answer's own changes, drop the plan's lines, re-tick the plan's questions by hand after the re-merge)
# logs every decision and bug entry exactly once. The re-merge keeps both sides of a ledger conflict, like the run.
w="$tmp/conflict"; git init -q -b int "$w"; W() { git -C "$w" -c user.name=t -c user.email=t@example.invalid "$@"; }
printf -- '- [ ] 1. old question\n' > "$w/Q.md"; printf -- '- [ ] bug: base\n' > "$w/B.md"; printf -- 'decision: base\n' > "$w/D.md"
W add -A; W commit -q -m base
W checkout -q -b feat
printf -- '- [ ] 1. old question\n- [ ] 2. plan question\n' > "$w/Q.md"; printf -- '- [ ] bug: base\n- [ ] bug: plan found\n' > "$w/B.md"
W commit -q -am "plan adds a question and a bug entry"; W checkout -q int
W merge -q --no-ff feat -m "merge feat"; mw=$(W rev-parse HEAD)
printf -- '- [x] 1. old question -> yes\n- [x] 2. plan question -> no\n' > "$w/Q.md"
printf -- '- [ ] bug: base\n- [ ] bug: plan found\n- [ ] owner: redo plan question\n' > "$w/B.md"
printf -- 'decision: base\ndecision: old question yes\ndecision: plan question no\n' > "$w/D.md"
W commit -q -am "checkpoint: apply ANSWERS-2.md"
old=$(W rev-parse HEAD); W reset -q --hard "$mw^1"; c=$(W log --reverse --format=%H --grep '^checkpoint: apply' "$mw..$old")
# shellcheck disable=SC2086 # reason: the list of commit shas is split on purpose (one argument per commit)
if [ -z "$c" ] || W cherry-pick $c >/dev/null 2>&1; then echo "FAIL expected a conflict"; exit 1; else echo "ok   an answer to a plan-added question conflicts on the cherry-pick"; fi
# resolve every conflicted file: pre-merge lines + the answer's own changes, without the plan's lines
u_files=$(W diff --name-only --diff-filter=U | tr '\n' ' ')
if [ "$u_files" = "B.md Q.md " ]; then echo "ok   the questions file and the bug ledger conflict, the decision log applies"; else echo "FAIL conflicted: $u_files"; exit 1; fi
for f in $u_files; do
  case "$f" in
    Q.md) printf -- '- [x] 1. old question -> yes\n' > "$w/Q.md" ;;
    B.md) printf -- '- [ ] bug: base\n- [ ] owner: redo plan question\n' > "$w/B.md" ;;
    D.md) printf -- 'decision: base\ndecision: old question yes\ndecision: plan question no\n' > "$w/D.md" ;;
  esac
  W add "$f"
done
GIT_EDITOR=true W cherry-pick --continue >/dev/null
# re-merge (the plan is gated again in the real run) with the run's ledger rule (LEDGER_RULE in plan-chain.js):
# keep both sides' lines, except in the questions file, where an item present on both sides (same number) keeps one
# copy, the ticked one if either is ticked. Then re-tick the plan's questions by hand.
W merge -q --no-ff feat -m "re-merge feat" >/dev/null 2>&1 && { echo "FAIL expected ledger conflicts on the re-merge"; exit 1; }
ledger_rule() { # <file> : union of both sides; the questions file goes through the questions rule
  W show ":2:$1" > "$tmp/ours"; W show ":1:$1" > "$tmp/base"; W show ":3:$1" > "$tmp/theirs"
  git merge-file -p --union "$tmp/ours" "$tmp/base" "$tmp/theirs" > "$tmp/union" || true
  if [ "$1" = Q.md ]; then awk -f "$tmp/qrule.awk" "$tmp/union" > "$w/$1"; else cp "$tmp/union" "$w/$1"; fi
  W add "$1"
}
for f in $(W diff --name-only --diff-filter=U); do ledger_rule "$f"; done
W commit -q --no-edit
if [ "$(grep -c -E '^- \[[ x]\] 1\.' "$w/Q.md")" = 1 ]; then echo "ok   the ledger rule keeps one ticked copy of a question present on both sides"; else echo "FAIL questions dedupe"; cat "$w/Q.md"; exit 1; fi
# Two lanes added different questions under the same number: both are kept, and the incoming side's duplicate gets
# the next free number, so the receiving branch's numbers stay stable (independent of line order in the file).
l="$tmp/lanes"; git init -q -b plan "$l"; L="git -C $l -c user.name=t -c user.email=t@example.invalid"
printf -- '- [ ] 1. base q (P1)\n' > "$l/Q.md"; $L add Q.md; $L commit -q -m base
$L checkout -q -b la; printf -- '- [ ] 1. base q (P1)\n- [ ] 2. lane a q (P1, pending)\n' > "$l/Q.md"; $L commit -q -am "P1 Task 1: a"
$L checkout -q plan; $L checkout -q -b lb; printf -- '- [ ] 1. base q (P1)\n- [ ] 2. lane b q (P1, pending)\n' > "$l/Q.md"; $L commit -q -am "P1 Task 2: b"
$L checkout -q plan; $L merge -q --ff-only la
$L merge -q --no-ff lb -m "lane b" >/dev/null 2>&1 && { echo "FAIL expected a conflict"; exit 1; }
$L show :2:Q.md > "$tmp/ours"; $L show :1:Q.md > "$tmp/base"; $L show :3:Q.md > "$tmp/theirs"
git merge-file -p --union "$tmp/ours" "$tmp/base" "$tmp/theirs" > "$tmp/union" || true
awk -f "$tmp/qrule.awk" "$tmp/union" > "$tmp/kept"
awk -f "$tmp/qrenumber.awk" "$tmp/ours" "$tmp/kept" "$tmp/kept" > "$tmp/renum"
if grep -q -x -F -- '- [ ] 2. lane a q (P1, pending)' "$tmp/renum" && grep -q -x -F -- '- [ ] 3. lane b q (P1, pending)' "$tmp/renum" && [ "$(wc -l < "$tmp/renum")" = 3 ]; then
  echo "ok   two lanes' different questions with the same number are both kept and renumbered"
else echo "FAIL lanes:"; cat "$tmp/renum"; exit 1; fi
# the incoming line first in the file: the receiving branch's number still stays, the incoming one moves
{ grep -F 'lane b q' "$tmp/kept"; grep -v -F 'lane b q' "$tmp/kept"; } > "$tmp/kept2"
awk -f "$tmp/qrenumber.awk" "$tmp/ours" "$tmp/kept2" "$tmp/kept2" > "$tmp/renum2"
if grep -q -x -F -- '- [ ] 2. lane a q (P1, pending)' "$tmp/renum2" && grep -q -x -F -- '- [ ] 3. lane b q (P1, pending)' "$tmp/renum2"; then
  echo "ok   the incoming side's duplicate gets the next free number; the receiving branch's numbers stay"
else echo "FAIL incoming renumber:"; cat "$tmp/renum2"; exit 1; fi
# The same question ticked on both sides with different answers is an owner conflict.
printf -- '- [x] 1. q (P1) -> yes\n- [x] 1. q (P1) -> no\n' > "$tmp/both"
rc=0; awk -f "$tmp/qrule.awk" "$tmp/both" > /dev/null 2>&1 || rc=$?
if [ "$rc" = 3 ]; then echo "ok   the same question answered differently on both sides is an owner conflict"; else echo "FAIL expected an owner conflict (exit 3), got exit $rc"; exit 1; fi
printf -- '- [ ] 1. q (P1)\n- [x] 1. q (P1) -> yes\n- [x] 1. q (P1) -> yes\n' > "$tmp/same"
if [ "$(awk -f "$tmp/qrule.awk" "$tmp/same")" = '- [x] 1. q (P1) -> yes' ]; then echo "ok   the same question keeps one ticked copy"; else echo "FAIL same"; exit 1; fi
sed -i 's/^- \[ \] 2\. plan question$/- [x] 2. plan question -> no/' "$w/Q.md"; W commit -q -am "tick the plan's question by hand"
n() { grep -c -F -x -- "$2" "$w/$1"; }
if [ "$(n D.md 'decision: old question yes')" = 1 ] && [ "$(n D.md 'decision: plan question no')" = 1 ] && [ "$(n B.md '- [ ] owner: redo plan question')" = 1 ] && [ "$(n B.md '- [ ] bug: plan found')" = 1 ] && [ "$(n Q.md '- [x] 2. plan question -> no')" = 1 ] && [ "$(n Q.md '- [x] 1. old question -> yes')" = 1 ] && [ "$(wc -l < "$w/Q.md")" = 2 ]; then
  echo "ok   after the resolution and the re-merge every decision, bug entry and tick exists exactly once"
else echo "FAIL duplicates or losses:"; cat "$w/Q.md" "$w/B.md" "$w/D.md"; exit 1; fi
doc="$root/core/process/overnight-workflow.md"
for phrase in "resolve every conflicted file the same way" "drop the lines the plan itself added" "tick" "identified by its number" "owner conflict" "different questions" "leave the" "incoming side's" "Do not answer"; do
  grep -q -F "$phrase" "$doc" || { echo "FAIL doc lacks: $phrase"; exit 1; }
done
tr '\n' ' ' < "$doc" | grep -q "the plan's questions by hand" || { echo "FAIL doc lacks the re-tick by hand"; exit 1; }
echo "ok   the doc states the un-merge resolution and the questions-file rule"
# The template is stack-neutral: it names no stack skill; the process doc names the
# Elixir skill only as an example of a stack's pre-flight.
template="$root/harnesses/claude/templates/workflow/plan-chain.js"
grep -q "phoenix-\|liveview" "$template" && { echo "FAIL the template names a stack skill"; exit 1; }
grep -q "the stack skill's plan pre-flight" "$template" || { echo "FAIL the template lacks the stack pre-flight step"; exit 1; }
grep -q "the stack skill's plan pre-flight where the stack has one (Elixir:" "$root/core/process/working-with-agents.md" \
  || { echo "FAIL working-with-agents.md names the pre-flight stack-neutrally"; exit 1; }
echo "ok   the plan pre-flight is stack-neutral"
grep -q -F "regenerate line-referencing artifacts (generated maps, gettext references) with each batch" "$template" \
  || { echo "FAIL the fix prompts lack the line-referencing artifacts hint"; exit 1; }
grep -q -F "adversarial marker review before the batch lands (https://github.com/Che4ter/agent-buenzli/blob/main/core/process/checks.md" "$template" \
  || { echo "FAIL the fix prompts lack the marker review pointer"; exit 1; }
echo "ok   the fix prompts carry the regenerate and marker review hints"
echo "all ok"
