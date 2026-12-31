package credochanged

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/proctree/proctreetest"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixrun"
)

// plainMix is the Mix of the sandbox's path.
var plainMix = mixrun.Command{Runner: "mix", Args: []string{"mix"}}

// depsFailure is a mix script body that stops as Mix 1.20.5 does in a worktree without fetched
// dependencies.
const depsFailure = `echo "Unchecked dependencies for environment dev:
* credo (Hex package)
  the dependency is not available, run \"mix deps.get\"
** (Mix) Can't continue due to errors on dependencies" >&2
exit 1`

// TestRunWithoutAnAnswer: each way a run ends without one has its reason, and the report of a failed
// run is not used.
func TestRunWithoutAnAnswer(t *testing.T) {
	for _, tc := range []struct {
		name, mix string
		budget    time.Duration
		reason    string
		code      int
	}{
		{"a crash", "echo boom >&2\nexit 1", 20 * time.Second, whyFailed, 1},
		{"a report of a failed run", report(found("Other", 1, "m")) + "\nexit 1", 20 * time.Second, whyFailed, 1},
		{"a failure near the budget", "sleep 1.6\nexit 3", 2 * time.Second, whyFailed, 3},
		{"no report", "echo hello", 20 * time.Second, whyNoReport, 0},
		{"no dependencies", depsFailure, 20 * time.Second, whyDeps, 1},
		{"dependencies not compiled", `echo "** (Mix) Can't continue due to errors on dependencies" >&2
echo '  the dependency build is outdated, please run "mix deps.compile"' >&2
exit 1`, 20 * time.Second, whyFailed, 1},
		{"the text without the Mix stop", `echo 'run "mix deps.get"' >&2
exit 1`, 20 * time.Second, whyFailed, 1},
		{"the text of a run that exits 0", strings.Replace(depsFailure, "exit 1", "exit 0", 1), 20 * time.Second, whyNoReport, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			s.mix(tc.mix)
			issues, err := runCredo(t.Context(), s.root, "lib/a.ex", tc.budget, plainMix)
			var failed *failedRun
			if issues != nil || !errors.As(err, &failed) || failed.reason != tc.reason || failed.code != tc.code {
				t.Errorf("runCredo(lib/a.ex) = %v, %v (%+v), want the reason %q and exit %d", issues, err, failed, tc.reason, tc.code)
			}
		})
	}
}

// TestFailedRunRecord: what the compiler printed is in the log only when asked for, its size always.
func TestFailedRunRecord(t *testing.T) {
	run := &failedRun{reason: whyFailed, code: 1, stderr: strings.Repeat("é", stderrTail) + "x", stderrBytes: 2*stderrTail + 1}
	want := map[string]any{"reason": whyFailed, "exit": 1, "stderr_bytes": 2*stderrTail + 1}
	t.Setenv("BUENZLI_CREDO_LOG_STDERR", "")
	if diff := cmp.Diff(want, run.record()); diff != "" {
		t.Errorf("record() (-want +got):\n%s", diff)
	}
	t.Setenv("BUENZLI_CREDO_LOG_STDERR", "1")
	want["stderr"] = strings.Repeat("é", stderrTail-1) + "x"
	if diff := cmp.Diff(want, run.record()); diff != "" {
		t.Errorf("record() with the opt-in (-want +got):\n%s", diff)
	}
}

// TestOutputOverTheCap: the report of a run that printed more than the cap is not used.
func TestOutputOverTheCap(t *testing.T) {
	s := newSandbox(t)
	s.mix(`echo '{"issues":[]} padding padding padding padding padding padding padding padding'`)
	issues, err := runCredoCapped(t.Context(), s.root, "lib/a.ex", 10*time.Second, plainMix, 64)
	var failed *failedRun
	if issues != nil || !errors.As(err, &failed) || failed.reason != whyOverCap {
		t.Errorf("runCredoCapped(64 bytes) = %v, %v, want the reason %q", issues, err, whyOverCap)
	}
}

func TestTailBufferKeepsTheEnd(t *testing.T) {
	for _, tc := range []struct {
		name   string
		writes []string
		want   string
		total  int
	}{
		{"more than it keeps", []string{"abc", "defgh", "ij"}, "ghij", 10},
		{"less", []string{"ab"}, "ab", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &tailBuffer{keep: 4}
			for _, p := range tc.writes {
				_, _ = b.Write([]byte(p)) // never fails
			}
			if got := string(b.tail()); got != tc.want || b.total != tc.total {
				t.Errorf("tail() after %v = %q of %d, want %q of %d", tc.writes, got, b.total, tc.want, tc.total)
			}
		})
	}
}

func TestErlFlagsKeepTheCallersAndAddNoBusyWait(t *testing.T) {
	s := newSandbox(t)
	t.Setenv("ERL_FLAGS", "+K true")
	out := filepath.Join(s.root, "flags")
	s.mix("echo \"$ERL_FLAGS\" > '" + out + "'\necho '{\"issues\":[]}'")
	if _, err := runCredo(t.Context(), s.root, "lib/a.ex", 20*time.Second, plainMix); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(out)
	if strings.TrimSpace(string(raw)) != "+K true +sbwt none +sbwtdcpu none +sbwtdio none" {
		t.Fatalf("ERL_FLAGS = %q", raw)
	}
}

// TestCredoFailedExitWaitsForCancel: a Credo run that exits with a code before the caller's cancel
// arrives (a child that handles the interrupt itself) is the cancel: errTimeout.
func TestCredoFailedExitWaitsForCancel(t *testing.T) {
	s := newSandbox(t)
	s.mix("exit 3")
	_, err := runCredo(proctreetest.CancelAfter(t), s.root, "lib/a.ex", 20*time.Second, plainMix)
	if !errors.Is(err, errTimeout) {
		t.Fatalf("runCredo(lib/a.ex) err = %v, want errTimeout", err)
	}
}

// The hook writes nothing into the user's project beside what Mix does: `mise exec` installs no
// tool, which can rewrite mise.lock, and a BEAM that outlives a killed hook leaves no crash dump.
func TestCredoRunWritesNothingOfItsOwn(t *testing.T) {
	s := newSandbox(t)
	seen := filepath.Join(s.root, "env")
	s.mix(`echo "auto=$MISE_EXEC_AUTO_INSTALL dump=$ERL_CRASH_DUMP_BYTES" > '` + seen + `'; echo '{"issues":[]}'`)
	t.Setenv("MISE_EXEC_AUTO_INSTALL", "true")
	t.Setenv("ERL_CRASH_DUMP_BYTES", "-1")
	if _, err := runCredo(t.Context(), s.root, "lib/a.ex", 20*time.Second, plainMix); err != nil {
		t.Fatalf("runCredo(lib/a.ex) error = %v", err)
	}
	got, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	if want := "auto=false dump=0\n"; string(got) != want {
		t.Errorf("mix saw %q, want %q", got, want)
	}
}
