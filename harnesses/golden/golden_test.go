// Package golden runs the golden cases of harnesses/test/fixtures/golden against a hook
// implementation: it builds the binary with -tags goldentest and runs `buenzli hook <harness> <event>`.
package golden

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/buildinputs"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun/gitruntest"
)

var (
	repoRoot string
	tmpDir   string
	h        harness

	buildOnce sync.Once
	builtPath string
	buildErr  error

	goEnvOnce sync.Once
	goEnvRoot string // the runner's GOROOT, @GOROOT@
	goEnvDir  string // the runner's GOCACHE, @GOCACHE@
	goEnvErr  error
)

func TestMain(m *testing.M) {
	gitruntest.LeaveHookRepository()
	os.Exit(run(m))
}

func run(m *testing.M) int {
	var err error
	repoRoot, err = findRepo()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	tmpDir, err = os.MkdirTemp("", "golden-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(tmpDir)
	h = harness{repo: repoRoot, binary: builtBinary}
	h.git, _ = exec.LookPath("git")
	return m.Run()
}

func findRepo() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found above the test directory")
		}
		dir = parent
	}
}

// builtBinary builds the binary once, with the global build flags and the goldentest tag.
func builtBinary(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		if buildErr = buildinputs.Read(repoRoot); buildErr != nil {
			return
		}
		builtPath = filepath.Join(tmpDir, "buenzli")
		// The release flags live in scripts/build-binary only; the tag is an extra argument.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute) // a build that hangs fails, never stalls
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(repoRoot, "scripts", "build-binary"), builtPath, "--", "-tags", "goldentest",
			"-ldflags", "-X github.com/Che4ter/agent-buenzli/core/go/internal/version.binary="+finalVersion(t))
		cmd.Dir = repoRoot
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("go build: %v\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return builtPath
}

// finalVersion is VERSION without its pre-release part: at a -rc stamp the binary under test would
// refuse and offer no refresh, and the cases would turn red without a code change. Of two -ldflags
// go build takes the last, so this one replaces the release build's.
func finalVersion(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot, "VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	final, _, _ := strings.Cut(strings.TrimSpace(string(data)), "-")
	return final
}

// goToolchain is the GOROOT and GOCACHE of the go that runs the tests (`go env`, once): the Go
// hook cases link its go into @BIN@ and share its build cache, so a case compiles no standard
// library of its own.
func goToolchain(t *testing.T) (root, cache string) {
	t.Helper()
	goEnvOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute) // a go env that hangs fails, never stalls
		defer cancel()
		cmd := exec.CommandContext(ctx, "go", "env", "GOROOT", "GOCACHE")
		cmd.Dir = repoRoot
		out, err := cmd.Output()
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if err != nil || len(lines) != 2 {
			goEnvErr = fmt.Errorf("go env GOROOT GOCACHE: %v\n%s", err, out)
			return
		}
		goEnvRoot, goEnvDir = strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1])
	})
	if goEnvErr != nil {
		t.Fatal(goEnvErr)
	}
	return goEnvRoot, goEnvDir
}

func goldenDir() string {
	return filepath.Join(repoRoot, "harnesses", "test", "fixtures", "golden")
}

// areas are the case folders of the golden directory (everything but the support folders).
func areas(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(goldenDir())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && e.Name() != "dispatch-files" {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out
}

// minCases is a floor under the number of case files (320 when it was set): a listing that finds
// far fewer is a broken listing, never a pass.
const minCases = 300

// caseFiles are the case files of one area, listed with os.ReadDir (a glob over the checkout
// path matches nothing under a folder such as `app[1]`);
// an area without a case fails the test.
func caseFiles(t *testing.T, area string) []string {
	t.Helper()
	files, err := fileio.List(filepath.Join(goldenDir(), area), ".json")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("golden area %s has no case file", area)
	}
	return files
}

// allCaseFiles are the case files of every area; fewer than minCases fails the test.
func allCaseFiles(t *testing.T) map[string][]string {
	t.Helper()
	out, n := map[string][]string{}, 0
	for _, area := range areas(t) {
		out[area] = caseFiles(t, area)
		n += len(out[area])
	}
	if n < minCases {
		t.Fatalf("%d golden case files, fewer than the floor %d", n, minCases)
	}
	return out
}

func TestGolden(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("golden cases need a POSIX environment (git, sh, symlinks)")
	}
	if h.git == "" {
		t.Fatal("git not on PATH")
	}
	all := allCaseFiles(t)
	for _, area := range areas(t) {
		files := all[area]
		t.Run(area, func(t *testing.T) {
			for _, file := range files {
				c, err := loadCase(file)
				if err != nil {
					t.Errorf("%s: %v", filepath.Base(file), err)
					continue
				}
				t.Run(c.Name, func(t *testing.T) {
					t.Parallel()
					tr := newTree(t, &h, c)
					for i := range c.Calls {
						call := &c.Calls[i]
						tr.check(call, tr.run(call))
					}
				})
			}
		})
	}
}

// TestREADMEDocumentsEveryKey: a case key is added only with its README line.
func TestREADMEDocumentsEveryKey(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(goldenDir(), "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	readme := string(raw)
	for _, typ := range []reflect.Type{reflect.TypeOf(Case{}), reflect.TypeOf(Step{}), reflect.TypeOf(Call{}),
		reflect.TypeOf(Expect{}), reflect.TypeOf(ContextExpect{}), reflect.TypeOf(StderrExpect{}), reflect.TypeOf(StdoutTextExpect{})} {
		for i := 0; i < typ.NumField(); i++ {
			key := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
			if !strings.Contains(readme, "`"+key+"`") {
				t.Errorf("%s key %q has no README line", typ.Name(), key)
			}
		}
	}
}

// TestCaseFilesAreLoadable: every case file decodes (unknown keys refused) and names its file, in
// every area.
func TestCaseFilesAreLoadable(t *testing.T) {
	all := allCaseFiles(t)
	for _, area := range areas(t) {
		for _, file := range all[area] {
			if _, err := loadCase(file); err != nil {
				t.Errorf("%s/%s: %v", area, filepath.Base(file), err)
			}
		}
	}
}
