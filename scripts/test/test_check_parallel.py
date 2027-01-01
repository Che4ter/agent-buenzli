"""scripts/check runs groups of suites beside each other: no exit code is lost, groups keep their order, a suite
without a group runs alone, and an interrupt leaves no process. The suites are stubs in a copy of the script."""

import contextlib
import os
import re
import signal
import subprocess
import time
from pathlib import Path

import pytest
from gate_copy import gate_copy, table
from test_check_suites import suite_command
from test_ci_covers_check import suite_names

ROOT = Path(__file__).resolve().parents[2]
WAIT = 60  # seconds until a test gives up on something that takes well under one


def run(tmp_path, suites, groups=(), *args):
    check = gate_copy(tmp_path, suites, groups)
    temp = tmp_path / "temp"
    temp.mkdir()
    env = {**os.environ, "TMPDIR": str(temp), "OUT": str(tmp_path)}
    return subprocess.run([str(check), *args], env=env, capture_output=True, text=True)


def meet(me, other):
    """A command that ends well only when the suite OTHER runs at the same time as ME."""
    return (
        f'touch "$OUT/{me}"; for _ in $(seq {WAIT * 10}); do [ -e "$OUT/{other}" ] && exit 0; sleep 0.1; done; exit 1'
    )


def span(name):
    """A command that writes its start and its end into one file, with time for another suite to come between."""
    return f'echo "start {name}" >>"$OUT/spans"; sleep 0.5; echo "end {name}" >>"$OUT/spans"'


def spans(tmp_path):
    return (tmp_path / "spans").read_text(encoding="utf-8").splitlines()


def most_at_once(lines):
    running = most = 0
    for line in lines:
        running += 1 if line.startswith("start ") else -1
        most = max(most, running)
    return most


def until(condition):
    end = time.monotonic() + WAIT
    while not condition():
        assert time.monotonic() < end, "gave up waiting"
        time.sleep(0.05)


def alive(pid):
    """Is PID running? A process that ended and was not collected yet (state Z) is not."""
    try:
        stat = Path(f"/proc/{pid}/stat").read_text(encoding="utf-8")
    except (FileNotFoundError, ProcessLookupError):
        return False
    return stat.rpartition(")")[2].split()[0] != "Z"


def untimed(line):
    """The line of a passed suite without its time."""
    return re.sub(r"^(ok   .+) \(\d+s\)$", r"\1", line)


def test_a_suite_says_how_long_it_took(tmp_path):
    r = run(tmp_path, ["slow|sleep 1.2", "quick|true"], ["slow|a", "quick|b"])
    took = dict(re.findall(r"^ok   (\w+) \((\d+)s\)$", r.stdout, re.M))
    assert int(took["slow"]) >= 1 and int(took["quick"]) <= int(took["slow"])


def test_groups_run_at_the_same_time(tmp_path):
    r = run(tmp_path, [f"a|{meet('a', 'b')}", f"b|{meet('b', 'a')}"], ["a|one", "b|two"])
    assert r.returncode == 0, r.stdout + r.stderr


def test_failing_suite_among_parallel_ones(tmp_path):
    suites = ["quick|true", "red|sleep 0.2; echo broken; exit 3", "slow|sleep 0.5", "last|true"]
    r = run(tmp_path, suites, ["quick|a", "red|b", "slow|c"])
    assert r.returncode == 1
    lines = r.stdout.splitlines()
    assert [untimed(ln) for ln in lines if ln.startswith("ok   ")] == ["ok   quick", "ok   slow", "ok   last"]
    assert re.search(r"^FAIL red \(\d+s, log: .+\)\n     broken$", r.stdout, re.M)
    assert lines[-3].startswith("CHECK logs kept in ")
    assert lines[-2] == "CHECK: 3 passed, 1 failed"
    assert re.fullmatch(r"CHECK finished in \d+s", lines[-1])


def test_killed_suite_counts_as_failed(tmp_path):
    r = run(tmp_path, ["killed|kill -KILL $$", "fine|sleep 0.3"], ["killed|a", "fine|b"])
    assert r.returncode == 1
    assert re.search(r"^FAIL killed \(\d+s, log: ", r.stdout, re.M)
    assert "CHECK: 1 passed, 1 failed" in r.stdout.splitlines()


def test_group_goes_on_after_a_failed_suite(tmp_path):
    r = run(tmp_path, ["first|exit 1", "second|true"], ["first|g", "second|g"])
    assert "CHECK: 1 passed, 1 failed" in r.stdout.splitlines()


def test_a_started_group_goes_on_before_the_next_one_starts(tmp_path):
    suites = [f"g1|{span('g1')}", f"g2|{span('g2')}", "long|sleep 2", f"next|{span('next')}"]
    r = run(tmp_path, suites, ["g1|g", "g2|g", "long|long", "next|next"], "--jobs", "2")
    assert r.returncode == 0, r.stdout + r.stderr
    assert [ln for ln in spans(tmp_path) if ln.startswith("start")] == ["start g1", "start g2", "start next"]


def test_a_group_whose_suites_are_all_left_out_is_skipped(tmp_path):
    """The public copy has no private suites, and the table still names them."""
    r = run(tmp_path, ["a|true"], ["private|p", "a|a"])
    assert (r.returncode, r.stderr) == (0, "")
    assert "CHECK: 1 passed, 0 failed" in r.stdout.splitlines()


def test_a_failed_build_is_one_failed_suite(tmp_path):
    check = gate_copy(tmp_path, ["a|true"], build="#!/bin/sh\necho no compiler; exit 1\n")
    r = subprocess.run([str(check)], env={**os.environ, "TMPDIR": str(tmp_path)}, capture_output=True, text=True)
    assert r.returncode == 1
    assert re.search(r"^FAIL go: build \(\d+s, log: .+\)\n     no compiler$", r.stdout, re.M)
    assert "CHECK: 1 passed, 1 failed" in r.stdout.splitlines()


def test_suites_do_not_read_the_input_of_the_gate(tmp_path):
    """They run in the background: at a terminal a suite that reads would stop, and the gate with it."""
    check = gate_copy(tmp_path, ['a|[ -z "$(cat)" ]'])
    r = subprocess.run([str(check)], input="typed\n", capture_output=True, text=True)
    assert r.returncode == 0, r.stdout + r.stderr


STUBBORN = "trap '' TERM INT HUP; echo $BASHPID >>\"$OUT/pids\"; while :; do sleep 0.2; done"
OWN_GROUP = 'setsid bash -c "echo \\$\\$ >>\\"\\$OUT/pids\\"; exec sleep 600" & wait'
# removes what it made when it is told to stop, which takes it a moment
POLITE = 'trap "sleep 0.3; rm \\"$OUT/held\\"; exit 1" TERM; touch "$OUT/held"; echo $BASHPID >>"$OUT/pids"; sleep 600 & wait'


# at idle priority on a CPU that another process keeps busy: it is killed at once and gone about 0.1 s to 1 s later
LATE = f'taskset -cp "$BUSY_CPU" $BASHPID; chrt -i -p 0 $BASHPID; {STUBBORN}'


@pytest.fixture
def busy_cpu():
    """The number of a CPU that a process of normal priority keeps busy."""
    cpu = str(max(os.sched_getaffinity(0)))
    with subprocess.Popen(["taskset", "-c", cpu, "sh", "-c", "while :; do :; done"]) as spinner:
        yield cpu
        spinner.kill()


@contextlib.contextmanager
def started_gate(tmp_path, check, started, **env):
    """The gate CHECK, once STARTED processes of its stubs wrote their pid. At the end nothing of it runs any more,
    also when the test fails half way."""
    temp = tmp_path / "temp"
    temp.mkdir()
    pids = tmp_path / "pids"
    pids.touch()
    gate = subprocess.Popen(
        [str(check)],
        env={**os.environ, "TMPDIR": str(temp), "OUT": str(tmp_path), **env},
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        start_new_session=True,  # a gate that signals its own group must not reach pytest
        # a shell that starts pytest in the background makes it ignore INT, and bash cannot trap an ignored signal
        preexec_fn=lambda: [signal.signal(s, signal.SIG_DFL) for s in (signal.SIGINT, signal.SIGHUP)],
    )
    try:
        until(lambda: len(running_stubs(tmp_path)) == started)
        yield gate
    finally:
        gate.kill()
        for pid in running_stubs(tmp_path):
            with contextlib.suppress(ProcessLookupError):
                os.killpg(os.getpgid(pid), signal.SIGKILL)
        gate.communicate()


def running_stubs(tmp_path):
    return [int(pid) for pid in (tmp_path / "pids").read_text(encoding="utf-8").split() if alive(pid)]


def group_exists(group):
    try:
        os.killpg(group, 0)
    except ProcessLookupError:
        return False
    return True


def interrupt(tmp_path, gate, sig, code):
    """Sends SIG to GATE, which has to end with CODE and leave nothing."""
    gate.send_signal(sig)
    time.sleep(0.2)
    gate.send_signal(signal.SIGTERM)  # a second signal does not cut the first one's work short
    out, err = gate.communicate(timeout=WAIT)
    assert running_stubs(tmp_path) == []
    assert not (tmp_path / "held").exists()
    assert gate.returncode == code, out + err
    assert list((tmp_path / "temp").iterdir()) == []
    assert "CHECK: " not in out
    assert err == "check: interrupted\n"


@pytest.mark.parametrize(
    ("sig", "code"),
    [(signal.SIGINT, 130), (signal.SIGTERM, 143), (signal.SIGHUP, 129)],
    ids=["INT", "TERM", "HUP"],
)
def test_interrupt_leaves_no_process(tmp_path, sig, code):
    """A grandchild that ignores the signal, one in a process group of its own, and one that cleans up."""
    suites = [f"a|( {STUBBORN} ) & wait", f"b|{OWN_GROUP}", "red|exit 1", f"c|{POLITE}"]
    check = gate_copy(tmp_path, suites, ["a|a", "b|b", "red|c", "c|c"])
    with started_gate(tmp_path, check, 3) as gate:
        interrupt(tmp_path, gate, sig, code)


def test_interrupt_in_the_build_leaves_no_process(tmp_path):
    check = gate_copy(tmp_path, ["a|true"], build=f"#!/bin/bash\n( {STUBBORN} ) & wait\n")
    with started_gate(tmp_path, check, 1) as gate:
        interrupt(tmp_path, gate, signal.SIGTERM, 143)


def test_interrupt_waits_until_a_killed_process_is_gone(tmp_path, busy_cpu):
    """Beside a suite that started before it and ends at once."""
    quick = 'echo $BASHPID >>"$OUT/pids"; exec sleep 600'
    check = gate_copy(tmp_path, [f"quick|{quick}", f"late|( {LATE} ) & wait"], ["quick|a", "late|b"])
    with started_gate(tmp_path, check, 2, BUSY_CPU=busy_cpu) as gate:
        interrupt(tmp_path, gate, signal.SIGTERM, 143)


def test_a_failed_interrupt_test_leaves_no_process(tmp_path):
    suites = [f"a|( {STUBBORN} ) & wait", f"b|{OWN_GROUP}", f"c|{POLITE}"]
    check = gate_copy(tmp_path, suites, ["a|a", "b|b", "c|c"])
    with pytest.raises(AssertionError, match="half way"), started_gate(tmp_path, check, 3) as gate:
        groups = {os.getpgid(pid) for pid in running_stubs(tmp_path)}
        raise AssertionError("half way")
    assert gate.returncode == -signal.SIGKILL
    assert len(groups) == 3
    until(lambda: not any(group_exists(g) for g in groups))


@pytest.mark.parametrize(("args", "want"), [((), 4), (("--jobs", "2"), 2), (("--jobs", "1"), 1)])
def test_jobs_bounds_running_suites(tmp_path, args, want):
    names = [f"s{i}" for i in range(8)]
    r = run(tmp_path, [f"{n}|{span(n)}" for n in names], [f"{n}|{n}" for n in names], *args)
    assert r.returncode == 0, r.stdout + r.stderr
    assert most_at_once(spans(tmp_path)) == want


def test_one_job_keeps_the_order_of_the_table(tmp_path):
    names = ["a", "alone", "b", "c"]
    r = run(tmp_path, [f"{n}|true" for n in names], ["c|x", "b|y", "a|x"], "--jobs", "1")
    assert [untimed(ln) for ln in r.stdout.splitlines()[:4]] == [f"ok   {n}" for n in names]


def test_group_runs_in_order(tmp_path):
    suites = [f"g1|{span('g1')}", f"other|{span('other')}", f"g2|{span('g2')}", f"g3|{span('g3')}"]
    r = run(tmp_path, suites, ["g3|g", "g1|g", "g2|g", "other|o"])
    assert r.returncode == 0, r.stdout + r.stderr
    of_group = [ln for ln in spans(tmp_path) if "other" not in ln]
    assert of_group == ["start g1", "end g1", "start g2", "end g2", "start g3", "end g3"]


def test_unlisted_suite_runs_alone(tmp_path):
    names = ["new1", "a", "b", "new2"]
    r = run(tmp_path, [f"{n}|{span(n)}" for n in names], ["a|a", "b|b"])
    assert r.returncode == 0, r.stdout + r.stderr
    lines = spans(tmp_path)
    for name in ("new1", "new2"):
        assert lines[lines.index(f"start {name}") + 1] == f"end {name}"
    assert most_at_once(lines) == 2


def test_output_of_a_suite_is_one_block(tmp_path):
    def talk(n):
        return f"for i in 1 2 3; do echo NOTE {n} $i; sleep 0.1; done"

    r = run(tmp_path, [f"{n}|{talk(n)}" for n in "abc"], [f"{n}|{n}" for n in "abc"])
    lines = [untimed(ln) for ln in r.stdout.splitlines()[:-2]]
    blocks = [lines[i : i + 4] for i in range(0, len(lines), 4)]
    assert sorted(blocks) == [[f"ok   {n}", *(f"     NOTE {n} {i}" for i in (1, 2, 3))] for n in "abc"]


@pytest.mark.parametrize("args", [("--jobs",), ("--jobs", "0"), ("--jobs", "x"), ("--jobs", "2", "3"), ("--job", "2")])
def test_wrong_arguments_are_refused(tmp_path, args):
    r = run(tmp_path, ["a|true"], (), *args)
    assert (r.returncode, r.stdout) == (2, "")
    assert r.stderr == "usage: check [--jobs N] (N from 1 to 99)\n"


def group_entries():
    lines = table("SUITE_GROUPS", (ROOT / "scripts/check").read_text(encoding="utf-8")).splitlines()[1:-1]
    entries = [ln.strip() for ln in lines if not ln.strip().startswith("#")]
    assert entries and all(re.fullmatch(r'"[^"|]+\|[a-z-]+"', e) for e in entries)
    return [tuple(e.strip('"').split("|")) for e in entries]


def test_every_group_entry_names_a_suite():
    names = [name for name, _ in group_entries()]
    assert [n for n in names if n not in suite_names()] == []
    assert len(names) == len(set(names))


def test_suites_on_the_elixir_package_share_one_group():
    """They write its `_build`, `deps` and `tmp`, or the go command walks these for `./...`."""
    groups = dict(group_entries())
    users = [n for n in suite_names() if re.search(r"stacks/elixir/(checks|test/hooks)|\./\.\.\.", suite_command(n))]
    assert len(users) == 10
    assert {n: groups[n] for n in users if groups.get(n, "elixir") != "elixir"} == {}
    assert sorted(n for n in users if n not in groups) == ["go: test"]


@pytest.mark.parametrize(
    ("command", "users"),
    [(r"\bpodman run\b", 2), (r"\bpwsh -", 2), (r" -m pytest\b", 4)],
    ids=["the container storage of podman", "~/.cache/powershell", ".pytest_cache"],
)
def test_suites_that_write_the_same_folder_share_one_group(command, users):
    groups = dict(group_entries())
    of_users = {n: groups.get(n) for n in suite_names() if re.search(command, suite_command(n))}
    assert len(of_users) == users, of_users
    assert None not in of_users.values() and len(set(of_users.values())) == 1, of_users


def test_suites_that_measure_time_run_alone():
    groups = dict(group_entries())
    assert [n for n in ("go: test", "export: public tests", "rust: hooks on the real tools") if n in groups] == []
