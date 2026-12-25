package sentstate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestTwoWritersInterleavedKeepAValidState(t *testing.T) {
	root := t.TempDir()
	data := t.TempDir()
	first, second := Open(data, PathRules, "path_rules", root, "s1"), Open(data, PathRules, "path_rules", root, "s1")
	if len(first.Sent()) != 0 || len(second.Sent()) != 0 {
		t.Fatal("fresh state is not empty")
	}
	first.Add(context.Background(), map[string]string{"a.md": strings.Repeat("1", 64)})
	second.Add(context.Background(), map[string]string{"b.md": strings.Repeat("2", 64)})
	want := map[string]string{"a.md": strings.Repeat("1", 64), "b.md": strings.Repeat("2", 64)}
	got := first.Sent()
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("sent() after two writers mismatch (-want +got):\n%s", diff)
	}
}

func TestStateNameIsTheHashOfTheJSONArray(t *testing.T) {
	// the file name of 0.4.0 (sha256 of the JSON array [root, session_id])
	for _, c := range []struct{ root, session, want string }{
		{"/tmp/demo_app", "abc123", "81b0c4fcdb22ea16f6ee159f72bc0d447ce1fbaf6a9915550227f0727683dcb1"},
		{"/tmp/démo ä/ö app", "s\"1\\x\n", "a6c64a1462b326e228b7255c53f545db0b645610082d86aad7626f3f7a13bdc3"},
		{"/tmp/\U0001F600/x", "thr_123", "88e2632577f5128d472f1625112cad48068e18878bc3b2dbc7bf9135744a51ca"},
		{"/tmp/a\x7fb\x01", "é", "c5c390c0619f5fe7714c6a46941e3ec26f84789524a08ca8da13ecb5d92e3c70"},
		{"/tmp//demo_app/", "abc123", "81b0c4fcdb22ea16f6ee159f72bc0d447ce1fbaf6a9915550227f0727683dcb1"}, // str(Path) normalises
	} {
		t.Run(c.root+" "+c.session, func(t *testing.T) {
			if got := StateName(c.root, c.session); got != c.want+".json" {
				t.Errorf("StateName(%q, %q) = %s, want %s.json", c.root, c.session, got, c.want)
			}
		})
	}
}

// The folder names are those of the state files already on users' machines: a renamed one would send
// every open session its texts again.
func TestKindFolderNames(t *testing.T) {
	for _, c := range []struct {
		kind   Kind
		folder string
	}{
		{PathRules, "path-rules"},
		{SpecPhase, "spec-phase"},
		{FlowReminder, "flow-reminder"},
	} {
		t.Run(c.folder, func(t *testing.T) {
			root, data := t.TempDir(), t.TempDir()
			Open(data, c.kind, "test", root, "s1").Add(t.Context(), map[string]string{"a.md": strings.Repeat("1", 64)})
			path := filepath.Join(data, c.folder, StateName(root, "s1"))
			if _, err := os.Stat(path); err != nil {
				t.Errorf("Open(%q).Add wrote no state file in %q: %v", c.kind, c.folder, err)
			}
		})
	}
}

// sentNow is what each (root, session) of kind was sent, "root/session" -> names.
func sentNow(data string, kind Kind, roots map[string]string) map[string][]string {
	out := map[string][]string{}
	for name, root := range roots {
		for _, session := range []string{"s1", "s2"} {
			for rule := range Open(data, kind, "test", root, session).Sent() {
				out[name+"/"+session] = append(out[name+"/"+session], rule)
			}
		}
	}
	return out
}

func TestResetClearsEveryKind(t *testing.T) {
	data := t.TempDir()
	roots := map[string]string{"git": t.TempDir(), "mix": t.TempDir()}
	for _, kind := range kinds {
		for _, root := range roots {
			for _, session := range []string{"s1", "s2"} {
				Open(data, kind, "test", root, session).Add(t.Context(), map[string]string{"a.md": "1"})
			}
		}
	}
	if err := Reset(data, "s1"); err != nil {
		t.Fatalf("Reset(s1) = %v", err)
	}
	want := map[string][]string{"git/s2": {"a.md"}, "mix/s2": {"a.md"}}
	for _, kind := range kinds {
		t.Run(string(kind), func(t *testing.T) {
			if diff := cmp.Diff(want, sentNow(data, kind, roots)); diff != "" {
				t.Errorf("sent after Reset(s1) mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestKindsListsEveryConstant: a Kind constant missing in kinds would keep its state after a reset.
func TestKindsListsEveryConstant(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "sentstate.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var declared []Kind
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			if typ, ok := vs.Type.(*ast.Ident); !ok || typ.Name != "Kind" {
				continue
			}
			for _, v := range vs.Values {
				lit, ok := v.(*ast.BasicLit)
				if !ok {
					t.Fatalf("the Kind constant %s is not a string literal", vs.Names[0].Name)
				}
				text, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				declared = append(declared, Kind(text))
			}
		}
	}
	slices.Sort(declared)
	listed := slices.Sorted(slices.Values(kinds[:]))
	if diff := cmp.Diff(declared, listed); diff != "" {
		t.Errorf("kinds against the Kind constants mismatch (-constants +kinds):\n%s", diff)
	}
}

func TestResetWithoutStateFolder(t *testing.T) {
	if err := Reset(t.TempDir(), "s1"); err != nil {
		t.Errorf("Reset(empty folder, s1) = %v, want nil", err)
	}
}

// TestResetWithoutDataDirOrSession: without a data dir the kind folders of the working directory are
// not the hook's, and without a session id a file that cannot be read is not the session's.
func TestResetWithoutDataDirOrSession(t *testing.T) {
	for _, c := range []struct {
		name, session string
		withData      bool
	}{
		{"no data dir", "s1", false},
		{"no session id", "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			folder, root := t.TempDir(), t.TempDir()
			dir := filepath.Join(folder, string(PathRules))
			Open(folder, PathRules, "test", root, "s1").Add(t.Context(), map[string]string{"a.md": "1"})
			if err := os.WriteFile(filepath.Join(dir, StateName("/broken", "s1")), []byte("{broken"), 0o600); err != nil {
				t.Fatal(err)
			}
			want := names(t, dir)
			t.Chdir(folder)
			data := ""
			if c.withData {
				data = folder
			}
			if err := Reset(data, c.session); err != nil {
				t.Errorf("Reset(%q, %q) = %v, want nil", data, c.session, err)
			}
			if diff := cmp.Diff(want, names(t, dir)); diff != "" {
				t.Errorf("files after Reset(%q, %q) mismatch (-want +got):\n%s", data, c.session, diff)
			}
		})
	}
}

// TestResetSkipsWhatIsNotItsState: a file that cannot be read as a state file, or is not named like
// one, stays, and does not keep the reset from the session's own file.
func TestResetSkipsWhatIsNotItsState(t *testing.T) {
	data, root := t.TempDir(), t.TempDir()
	dir := filepath.Join(data, string(PathRules))
	own := Open(data, PathRules, "test", root, "s1")
	own.Add(t.Context(), map[string]string{"a.md": "1"})
	mine, err := json.Marshal(map[string]any{"root": root, "session_id": "s1", "sent": map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	others := map[string][]byte{
		"notes.json": mine,
		"abcd.json":  mine, // hex, but no SHA-256
		strings.TrimSuffix(StateName(root, "s1"), ".json"): mine,
		StateName(root, "s1") + ".bak":                     mine,
		StateName("/broken", "s1"):                         []byte("{broken"),
		StateName("/list", "s1"):                           []byte(`["s1"]`),
		StateName("/number", "s1"):                         []byte(`{"session_id": 1}`),
		StateName("/over-the-cap", "s1"):                   append(slices.Clone(mine), bytes.Repeat([]byte(" "), maxStateBytes)...),
		StateName("/another-session", "s2"):                []byte(`{"session_id": "s2"}`),
	}
	want := []string{StateName("/folder", "s1")}
	if err := os.Mkdir(filepath.Join(dir, want[0]), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range others {
		want = append(want, name)
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Reset(data, "s1"); err != nil {
		t.Errorf("Reset(s1) = %v, want nil", err)
	}
	slices.Sort(want)
	if diff := cmp.Diff(want, names(t, dir)); diff != "" {
		t.Errorf("files after Reset(s1) mismatch (-want +got):\n%s", diff)
	}
}

// TestResetGoesOnAfterAFailedKind: a folder that cannot be read is an error, and the others are cleared.
func TestResetGoesOnAfterAFailedKind(t *testing.T) {
	for _, broken := range kinds {
		t.Run(string(broken), func(t *testing.T) {
			data, root := t.TempDir(), t.TempDir()
			for _, kind := range kinds {
				if kind != broken {
					Open(data, kind, "test", root, "s1").Add(t.Context(), map[string]string{"a.md": "1"})
				}
			}
			if err := os.WriteFile(filepath.Join(data, string(broken)), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := Reset(data, "s1"); err == nil {
				t.Error("Reset(s1) = nil, want the error of the folder that is a file")
			}
			for _, kind := range kinds {
				if got := Open(data, kind, "test", root, "s1").Sent(); len(got) != 0 {
					t.Errorf("%s after Reset(s1): Sent() = %v, want none", kind, got)
				}
			}
		})
	}
}

// TestResetReportsAFailedRemove: a state file that cannot be removed is an error, not a silent rest.
func TestResetReportsAFailedRemove(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only folder stops a remove only on POSIX, and not for root")
	}
	data := t.TempDir()
	dir := filepath.Join(data, string(PathRules))
	Open(data, PathRules, "test", t.TempDir(), "s1").Add(t.Context(), map[string]string{"a.md": "1"})
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) // so that TempDir can remove it; it reports a failure itself
	if err := Reset(data, "s1"); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Reset(s1) in a read-only folder = %v, want %v", err, fs.ErrPermission)
	}
}

func TestResetPrunesOldSessions(t *testing.T) {
	for _, kind := range kinds {
		t.Run(string(kind), func(t *testing.T) {
			data, root := t.TempDir(), t.TempDir()
			dir := filepath.Join(data, string(kind))
			ages := map[string]time.Duration{"old": 8 * 24 * time.Hour, "recent": 6 * 24 * time.Hour}
			for session := range ages {
				Open(data, kind, "test", root, session).Add(t.Context(), map[string]string{"a.md": "1"})
			}
			for session, age := range ages { // after every Add, which prunes too
				setAge(t, filepath.Join(dir, StateName(root, session)), age)
			}
			if err := Reset(data, "s1"); err != nil {
				t.Errorf("Reset(s1) = %v, want nil", err)
			}
			if diff := cmp.Diff([]string{StateName(root, "recent")}, names(t, dir)); diff != "" {
				t.Errorf("files after Reset(s1) mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestAddPrunesOldSessions(t *testing.T) {
	for _, kind := range kinds {
		t.Run(string(kind), func(t *testing.T) {
			data, root := t.TempDir(), t.TempDir()
			dir := filepath.Join(data, string(kind))
			ages := map[string]time.Duration{"old": 8 * 24 * time.Hour, "recent": 6 * 24 * time.Hour, "own": 8 * 24 * time.Hour}
			for session := range ages {
				Open(data, kind, "test", root, session).Add(t.Context(), map[string]string{"a.md": "1"})
			}
			for session, age := range ages {
				setAge(t, filepath.Join(dir, StateName(root, session)), age)
			}
			own := Open(data, kind, "test", root, "own")
			own.Add(t.Context(), map[string]string{"b.md": "2"})
			want := []string{StateName(root, "own"), StateName(root, "recent")}
			slices.Sort(want)
			if diff := cmp.Diff(want, names(t, dir)); diff != "" {
				t.Errorf("files after Add mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(map[string]string{"a.md": "1", "b.md": "2"}, own.Sent()); diff != "" {
				t.Errorf("own Sent() after Add mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// setAge makes the file at path look last written age ago.
func setAge(t *testing.T, path string, age time.Duration) {
	t.Helper()
	at := time.Now().Add(-age) // TIME-01: a file's age is real-world time
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// names is the entries of dir, sorted.
func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}
