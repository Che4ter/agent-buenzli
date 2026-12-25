package mixrun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"

	"github.com/Che4ter/agent-buenzli/core/go/proctree/proctreetest"
)

// sandbox is a project folder, a bin folder for fake tools and a PATH of only sh and sleep (a host
// Mise must not be found).
type sandbox struct{ root, bin string }

func newSandbox(t *testing.T) *sandbox {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake mix and mise are sh scripts")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &sandbox{root: filepath.Join(base, "p"), bin: filepath.Join(base, "p", "bin")}
	sys := filepath.Join(base, "sysbin")
	for _, d := range []string{s.bin, sys} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"sh", "sleep"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(p, filepath.Join(sys, tool)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", s.bin+string(os.PathListSeparator)+sys)
	return s
}

func script(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

const managed = "[ \"$1\" = ls ] && echo '[{\"version\":\"1.19\"}]' && exit 0\n"

func (s *sandbox) runnerWith(t *testing.T, mise string) (string, []string, error) {
	t.Helper()
	if mise != "" {
		script(t, filepath.Join(s.bin, "mise"), mise)
	}
	mix, err := Resolve(t.Context(), s.root, nil, 2*time.Second)
	return mix.Runner, mix.Args, err
}

func TestWithoutMisePlainMixRuns(t *testing.T) {
	name, prefix, err := newSandbox(t).runnerWith(t, "")
	if err != nil || name != "mix" || len(prefix) != 1 || prefix[0] != "mix" {
		t.Fatalf("%v %v %v", name, prefix, err)
	}
}

func TestMiseThatCannotResolveMixSkips(t *testing.T) {
	_, _, err := newSandbox(t).runnerWith(t, managed+"[ \"$1\" = which ] && exit 1\nexec \"$@\"")
	var nr *noRunner
	if !errors.As(err, &nr) || nr.msg != "exit 1" {
		t.Fatalf("%v", err)
	}
}

func TestMiseThatResolvesMixRunsThroughMise(t *testing.T) {
	s := newSandbox(t)
	name, prefix, err := s.runnerWith(t, managed+"[ \"$1\" = which ] && exit 0\nshift 2\nexec \"$@\"")
	if err != nil || name != "mise" || len(prefix) != 4 || filepath.Base(prefix[0]) != "mise" || strings.Join(prefix[1:], " ") != "exec -- mix" {
		t.Fatalf("%v %v %v", name, prefix, err)
	}
}

func TestMiseWithoutElixirOrErlangRunsPlainMix(t *testing.T) {
	for _, listing := range []string{"[]", "{}", "{\"elixir\":[],\"erlang\":[]}", "null"} {
		t.Run(fmt.Sprintf("%q", listing), func(t *testing.T) {
			name, _, err := newSandbox(t).runnerWith(t, "[ \"$1\" = ls ] && echo '"+listing+"' && exit 0\nexit 1")
			if err != nil || name != "mix" {
				t.Errorf("%q: %v %v", listing, name, err)
			}
		})
	}
}

func TestMiseWithNoListingAtAllRunsPlainMix(t *testing.T) {
	name, _, err := newSandbox(t).runnerWith(t, "[ \"$1\" = ls ] && exit 0\nexit 1")
	if err != nil || name != "mix" {
		t.Fatalf("%v %v", name, err)
	}
}

func TestMiseObjectListingWithAToolRunsThroughMise(t *testing.T) {
	name, _, err := newSandbox(t).runnerWith(t, "[ \"$1\" = ls ] && echo '{\"elixir\":[{\"version\":\"1\"}]}' && exit 0\n[ \"$1\" = which ] && exit 0\nexit 1")
	if err != nil || name != "mise" {
		t.Fatalf("%v %v", name, err)
	}
}

func TestUntrustedOrBrokenMiseConfigSkips(t *testing.T) {
	for _, body := range []string{
		"[ \"$1\" = ls ] && echo \"not trusted\" >&2 && exit 1\nexit 0",
		"[ \"$1\" = ls ] && echo \"not json\" && exit 0\nexit 0",
		"[ \"$1\" = ls ] && echo '[] x' && exit 0\nexit 0"} {
		t.Run(fmt.Sprintf("%q", body), func(t *testing.T) {
			_, _, err := newSandbox(t).runnerWith(t, body)
			var nr *noRunner
			if !errors.As(err, &nr) || !strings.HasPrefix(nr.msg, "mise ls: ") {
				t.Errorf("%q: %v", body, err)
			}
		})
	}
}

func TestSlowMiseSkips(t *testing.T) {
	s := newSandbox(t)
	script(t, filepath.Join(s.bin, "mise"), "exec sleep 5")
	t0 := time.Now()
	_, err := Resolve(t.Context(), s.root, nil, 300*time.Millisecond)
	var nr *noRunner
	if !errors.As(err, &nr) || nr.msg != "mise ls: timeout" {
		t.Fatalf("%v", err)
	}
	if time.Since(t0) > 3*time.Second {
		t.Fatalf("the probe ran %v", time.Since(t0))
	}
}

// TestProbeFailedExitWaitsForCancel: a Mise probe that exits with a code before the caller's
// cancel arrives is the cancel: context.Canceled.
func TestProbeFailedExitWaitsForCancel(t *testing.T) {
	s := newSandbox(t)
	mise := filepath.Join(s.bin, "fake-mise")
	script(t, mise, "exit 3")
	_, _, err := probe(proctreetest.CancelAfter(t), s.root, nil, 20*time.Second, mise, "ls")
	if !errors.Is(err, context.Canceled) || errkind.Of(err) != errkind.Timeout {
		t.Fatalf("probe(ls) err = %v (kind %s), want Canceled of kind timeout", err, errkind.Of(err))
	}
}

// TestProbeFailedExitNearItsTimeoutIsAFailure: a probe that exits with a code on its own, with less
// than the grace left on its timeout and no cancel coming, reports its exit code, not a timeout.
func TestProbeFailedExitNearItsTimeoutIsAFailure(t *testing.T) {
	s := newSandbox(t)
	mise := filepath.Join(s.bin, "fake-mise")
	script(t, mise, "exit 3")
	_, code, err := probe(t.Context(), s.root, nil, 400*time.Millisecond, mise, "ls")
	if code != 3 || err != nil {
		t.Fatalf("probe(ls) = code %d, err %v; want 3, nil", code, err)
	}
}

// TestSlowMiseWhichSkips: a `mise which` that runs out of time is not a reason to run plain mix.
func TestSlowMiseWhichSkips(t *testing.T) {
	s := newSandbox(t)
	script(t, filepath.Join(s.bin, "mise"), managed+"exec sleep 5")
	_, err := Resolve(t.Context(), s.root, nil, time.Second)
	var nr *noRunner
	if !errors.As(err, &nr) || nr.msg != "timeout" {
		t.Fatalf("Resolve(%q) err = %v, want the noRunner \"timeout\"", s.root, err)
	}
}

// TestMiseIsAskedInTheRoot: both lookups run in the project folder, whose config Mise reads.
func TestMiseIsAskedInTheRoot(t *testing.T) {
	s := newSandbox(t)
	if err := os.WriteFile(filepath.Join(s.root, "marker"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	script(t, filepath.Join(s.bin, "mise"), "[ -f marker ] || exit 9\n"+managed+"exit 0")
	got, err := Resolve(t.Context(), s.root, nil, 2*time.Second)
	if err != nil || got.Runner != "mise" {
		t.Errorf("Resolve(%q) = %v, %v; want the runner mise", s.root, got, err)
	}
}

// TestMiseGetsTheEnvironment: both lookups get env, with PWD as the project folder; nil is the
// process's own.
func TestMiseGetsTheEnvironment(t *testing.T) {
	s := newSandbox(t)
	t.Setenv("PROBE", "own")
	link := filepath.Join(t.TempDir(), "link") // sh keeps a PWD that leads to its folder, and else prints the real path
	if err := os.Symlink(s.root, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WANT_PWD", link)
	for _, tc := range []struct {
		name, want string
		env        []string
	}{
		{"nil", "own", nil},
		{"given", "given", append(os.Environ(), "PROBE=given")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script(t, filepath.Join(s.bin, "mise"), "[ \"$PWD\" = \"$WANT_PWD\" ] || exit 8\n[ \"$PROBE\" = '"+tc.want+"' ] || exit 9\n"+managed+"exit 0")
			got, err := Resolve(t.Context(), link, tc.env, 2*time.Second)
			if err != nil || got.Runner != "mise" {
				t.Errorf("Resolve(env %s) = %v, %v; want the runner mise", tc.name, got, err)
			}
		})
	}
}

// TestProbeCapsStdout: a probe that prints more than maxProbeBytes keeps at most maxProbeBytes of
// it, and its exit status still counts.
func TestProbeCapsStdout(t *testing.T) {
	s := newSandbox(t)
	mise := filepath.Join(s.bin, "fake-mise")
	script(t, mise, "chunk=$(printf '%01024d' 0)\ni=0\nwhile [ $i -lt 2048 ]; do printf '%s' \"$chunk\"; i=$((i+1)); done")
	out, code, err := probe(t.Context(), s.root, nil, 20*time.Second, mise, "ls")
	if code != 0 || err != nil {
		t.Fatalf("probe(ls) = code %d, err %v; want 0, nil", code, err)
	}
	if len(out) > maxProbeBytes {
		t.Errorf("probe(ls) kept %d bytes of output, want at most %d", len(out), maxProbeBytes)
	}
}
