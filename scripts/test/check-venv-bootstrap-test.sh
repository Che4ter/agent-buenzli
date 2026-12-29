#!/bin/sh
# Tests the venv bootstrap branch of scripts/check: a broken pytest pin must count as a failed suite
# (exit 1, "FAIL python: venv bootstrap" and "FAIL python: pytest"), never only a message; a failed install
# fails the next run too (the venv folder it leaves is no proof of an install); a changed requirements-dev.txt
# re-runs pip in an existing venv (the stamp .venv/.requirements.sha256 holds the hash of the installed file).
# Runs a scratch copy of scripts/check offline. Usage: scripts/test/check-venv-bootstrap-test.sh
set -u
# shellcheck source=scripts/test/leave_hook_repository.sh
. "$(dirname "$0")/leave_hook_repository.sh"
here=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fail=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fail=1; }
mkdir -p "$tmp/scripts"
cp "$here/check" "$tmp/scripts/check"
run_check() {
  PIP_NO_INDEX=1 PIP_DISABLE_PIP_VERSION_CHECK=1 timeout 300 bash "$tmp/scripts/check" >"$tmp/out" 2>&1
  rc=$?
}

echo 'pytest==0.0.0.invalid' >"$tmp/requirements-dev.txt"
run_check
if [ "$rc" -eq 1 ]; then ok "broken pin: scripts/check exits 1"; else bad "broken pin: scripts/check exits 1 (got $rc)"; fi
if grep -q '^FAIL python: venv bootstrap' "$tmp/out"; then ok "venv bootstrap counted as failed suite"; else bad "venv bootstrap counted as failed suite"; fi
if grep -q '^FAIL python: pytest' "$tmp/out"; then ok "pytest suite still added without a venv"; else bad "pytest suite still added without a venv"; fi

# the failed install left .venv/bin/python behind: the next run installs again and fails again
run_check
if grep -q '^FAIL python: venv bootstrap' "$tmp/out"; then ok "a failed install fails the next run too"; else bad "a failed install fails the next run too"; fi

# an install that succeeds (nothing to install offline) writes the stamp and counts no failed bootstrap
echo '# no pins' >"$tmp/requirements-dev.txt"
run_check
if grep -q '^FAIL python: venv bootstrap' "$tmp/out"; then bad "a good install: bootstrap failed: $(grep -m 1 'check:' "$tmp/out")"; else ok "a good install passes the bootstrap"; fi
want=$(sha256sum <"$tmp/requirements-dev.txt")
want=${want%% *}
if [ "$(cat "$tmp/.venv/.requirements.sha256" 2>/dev/null)" = "$want" ]; then ok "the stamp holds the hash of requirements-dev.txt"; else bad "stamp missing or wrong"; fi

# a changed requirements file re-runs pip in the existing venv (here it fails: the bad pin is back)
echo 'pytest==0.0.0.invalid' >"$tmp/requirements-dev.txt"
run_check
if grep -q '^FAIL python: venv bootstrap' "$tmp/out"; then ok "a changed requirements file re-runs pip"; else bad "a changed requirements file re-runs pip"; fi
if [ -e "$tmp/.venv/.requirements.sha256" ]; then bad "the stamp stays after a failed install"; else ok "a failed install removes the stamp"; fi
exit "$fail"
