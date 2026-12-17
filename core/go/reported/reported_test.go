package reported

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"
)

// tell is a hook's report of keys that shows every unseen key: Unseen, then Record of the result.
func tell(t *testing.T, s *Set, keys []Key) []Key {
	t.Helper()
	fresh := s.Unseen(t.Context(), keys)
	s.Record(t.Context(), fresh)
	return fresh
}

var (
	ka = Key{"a.go", 1, "x"}
	kb = Key{"b.go", 2, "y"}
	kc = Key{"c.go", 3, "z"}
)

func TestTellFiltersRepeats(t *testing.T) {
	data := t.TempDir()
	s := Open(data, "s1", "")
	if got, want := tell(t, s, []Key{ka, kb, ka}), []Key{ka, kb}; !slices.Equal(got, want) {
		t.Errorf("tell([a b a]) = %v, want %v", got, want)
	}
	if got, want := tell(t, s, []Key{kb, kc}), []Key{kc}; !slices.Equal(got, want) {
		t.Errorf("tell([b c]) = %v, want %v", got, want)
	}
	// a new Set over the same state remembers
	if got := tell(t, Open(data, "s1", ""), []Key{ka}); len(got) != 0 {
		t.Errorf("reopened tell([a]) = %v, want none", got)
	}
}

func TestNoDataDirReportsAll(t *testing.T) {
	for name, s := range map[string]*Set{"no dir": Open("", "s", ""), "no session": Open(t.TempDir(), "", ""), "nil": nil} {
		t.Run(name, func(t *testing.T) {
			for range 2 {
				if got, want := tell(t, s, []Key{ka, ka}), []Key{ka}; !slices.Equal(got, want) {
					t.Errorf("tell = %v, want %v", got, want)
				}
			}
		})
	}
}

// TestSetPerAgent pins that the main agent and each subagent of one session have their own set:
// a finding told to one agent is still told to another, and the main agent's file name is the
// session's alone.
func TestSetPerAgent(t *testing.T) {
	dir := t.TempDir()
	tell(t, Open(dir, "s1", ""), []Key{ka})
	for _, agent := range []string{"sub-1", "sub-2"} {
		if got, want := tell(t, Open(dir, "s1", agent), []Key{ka}), []Key{ka}; !slices.Equal(got, want) {
			t.Errorf("agent %s: tell([a]) = %v, want %v", agent, got, want)
		}
	}
	if got := tell(t, Open(dir, "s1", "sub-1"), []Key{ka}); len(got) != 0 {
		t.Errorf("agent sub-1 again: tell([a]) = %v, want none", got)
	}
	if got := tell(t, Open(dir, "s1", ""), []Key{ka}); len(got) != 0 {
		t.Errorf("main agent again: tell([a]) = %v, want none", got)
	}
	if got, want := fileName("s1", ""), "e8bc163c82eee187.json"; got != want { // sha256("s1"): the name before per-agent sets
		t.Errorf("fileName(s1, main) = %s, want %s", got, want)
	}
	if err := Reset(dir, "s1", "sub-1"); err != nil {
		t.Fatalf("Reset(sub-1) = %v", err)
	}
	if got := tell(t, Open(dir, "s1", "sub-1"), []Key{ka}); len(got) != 1 {
		t.Errorf("sub-1 after its Reset: tell([a]) = %v, want [a]", got)
	}
	if got := tell(t, Open(dir, "s1", "sub-2"), []Key{ka}); len(got) != 0 {
		t.Errorf("sub-2 after sub-1's Reset: tell([a]) = %v, want none", got)
	}
}

func TestResetClears(t *testing.T) {
	dir := t.TempDir()
	tell(t, Open(dir, "s1", ""), []Key{ka})
	tell(t, Open(dir, "s2", ""), []Key{ka})
	if err := Reset(dir, "s1", ""); err != nil {
		t.Fatalf("Reset = %v", err)
	}
	if got := tell(t, Open(dir, "s1", ""), []Key{ka}); len(got) != 1 {
		t.Errorf("after Reset tell([a]) = %v, want [a]", got)
	}
	if got := tell(t, Open(dir, "s2", ""), []Key{ka}); len(got) != 0 {
		t.Errorf("other session after Reset tell([a]) = %v, want none", got)
	}
	if err := Reset(dir, "never", ""); err != nil {
		t.Errorf("Reset of an unknown session = %v, want nil", err)
	}
}

func TestPruneOldFiles(t *testing.T) {
	dir := t.TempDir()
	folderPath := filepath.Join(dir, folder)
	if err := os.MkdirAll(folderPath, 0o700); err != nil {
		t.Fatal(err)
	}
	old, recent := filepath.Join(folderPath, "old.json"), filepath.Join(folderPath, "recent.json")
	for path, age := range map[string]time.Duration{old: 8 * 24 * time.Hour, recent: 6 * 24 * time.Hour} {
		if err := os.WriteFile(path, []byte("[]"), 0o600); err != nil {
			t.Fatal(err)
		}
		mt := time.Now().Add(-age)
		if err := os.Chtimes(path, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	tell(t, Open(dir, "s1", ""), []Key{ka})
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("8-day-old state file: Stat err = %v, want removed", err)
	}
	if _, err := os.Stat(recent); err != nil {
		t.Errorf("6-day-old state file: Stat err = %v, want kept", err)
	}
}

func TestCorruptStateIsEmpty(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir, "s1", "")
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.path, []byte("not json{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := tell(t, s, []Key{ka}), []Key{ka}; !slices.Equal(got, want) {
		t.Errorf("tell over garbage = %v, want %v", got, want)
	}
	if got := tell(t, s, []Key{ka}); len(got) != 0 {
		t.Errorf("second tell = %v, want none (state rewritten)", got)
	}
}

func TestHandleReset(t *testing.T) {
	for _, c := range []struct {
		source string
		reset  bool
	}{{"clear", true}, {"compact", true}, {"startup", false}, {"resume", false}} {
		t.Run(c.source, func(t *testing.T) {
			dir := t.TempDir()
			tell(t, Open(dir, "s1", ""), []Key{ka})
			d, err := HandleReset(t.Context(), model.Event{SessionID: "s1", Source: c.source}, model.HookEnv{DataDir: dir})
			if err != nil || len(d.Context)+len(d.Block) != 0 {
				t.Fatalf("HandleReset = %v, %v, want an empty decision", d, err)
			}
			got := tell(t, Open(dir, "s1", ""), []Key{ka})
			if (len(got) == 1) != c.reset {
				t.Errorf("after source %q tell([a]) = %v, reset want %v", c.source, got, c.reset)
			}
		})
	}
}

// TestRecordWaitsForTheStateLock: two hooks of one session (the vet and the Credo hook) update
// the state file one after the other, so neither loses the other's entry.
func TestRecordWaitsForTheStateLock(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir, "s1", "")
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	release, got, err := projlock.Acquire(t.Context(), s.path+".lock")
	if err != nil || !got {
		t.Fatalf("Acquire(state lock) = %v, %v; want it held", got, err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Record(t.Context(), []Key{ka})
	}()
	time.Sleep(300 * time.Millisecond)
	if _, err := os.Stat(s.path); !os.IsNotExist(err) {
		t.Errorf("state file while the lock is held: Stat err = %v, want Record still waiting", err)
	}
	release()
	<-done
	if got := Open(dir, "s1", "").Unseen(t.Context(), []Key{ka}); len(got) != 0 {
		t.Errorf("Unseen([a]) after Record = %v, want none (written)", got)
	}
}

// TestUnseenRecordsNothing: only the keys given to Record count as told; a key Unseen returned
// and the hook did not show is returned again.
func TestUnseenRecordsNothing(t *testing.T) {
	s := Open(t.TempDir(), "s1", "")
	if got, want := s.Unseen(t.Context(), []Key{ka, kb}), []Key{ka, kb}; !slices.Equal(got, want) {
		t.Fatalf("Unseen([a b]) = %v, want %v", got, want)
	}
	s.Record(t.Context(), []Key{ka})
	if got, want := s.Unseen(t.Context(), []Key{ka, kb}), []Key{kb}; !slices.Equal(got, want) {
		t.Errorf("Unseen([a b]) after Record([a]) = %v, want %v", got, want)
	}
}

// TestPruneKeepsLockFiles: an old lock file whose state file is still there may be held and
// stays; an old lock file without a state file is removed; Record refreshes the lock it holds.
func TestPruneKeepsLockFiles(t *testing.T) {
	dir := t.TempDir()
	folderPath := filepath.Join(dir, folder)
	if err := os.MkdirAll(folderPath, 0o700); err != nil {
		t.Fatal(err)
	}
	live, liveLock := filepath.Join(folderPath, "live.json"), filepath.Join(folderPath, "live.json.lock")
	orphan := filepath.Join(folderPath, "gone.json.lock")
	for path, age := range map[string]time.Duration{live: time.Hour, liveLock: 8 * 24 * time.Hour, orphan: 8 * 24 * time.Hour} {
		if err := os.WriteFile(path, []byte("[]"), 0o600); err != nil {
			t.Fatal(err)
		}
		mt := time.Now().Add(-age)
		if err := os.Chtimes(path, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	s := Open(dir, "s1", "")
	tell(t, s, []Key{ka})
	if _, err := os.Stat(liveLock); err != nil {
		t.Errorf("old lock file of a kept state file: Stat err = %v, want kept", err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Errorf("old lock file without a state file: Stat err = %v, want removed", err)
	}
	info, err := os.Stat(s.path + ".lock")
	if runtime.GOOS == "windows" {
		// the Windows lock is the file itself, removed on release
		if !os.IsNotExist(err) {
			t.Errorf("own lock file after Record: Stat err = %v, want removed on release", err)
		}
		return
	}
	if err != nil || time.Since(info.ModTime()) > time.Hour {
		t.Errorf("own lock file after Record: %v, %v; want it refreshed", info, err)
	}
}

// TestUnseenKeepsAnActiveSessionFresh: an Unseen that finds nothing new still marks the session's state
// file as used, so another session's prune does not remove it.
func TestUnseenKeepsAnActiveSessionFresh(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir, "s1", "")
	tell(t, s, []Key{ka})
	old := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(s.path, old, old); err != nil {
		t.Fatal(err)
	}
	if got := tell(t, s, []Key{ka}); len(got) != 0 {
		t.Fatalf("tell([a]) again = %v, want none", got)
	}
	tell(t, Open(dir, "s2", ""), []Key{kb}) // prunes files older than seven days
	if got := tell(t, Open(dir, "s1", ""), []Key{ka}); len(got) != 0 {
		t.Errorf("session s1 after s2's prune: tell([a]) = %v, want none (state kept)", got)
	}
}
