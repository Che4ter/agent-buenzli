package golayout

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
)

// runInitGo runs `fetch-rules --init <args>` at a tree built from files, with the Go contributor
// and a mix.exs stand-in for the Elixir one only when the tree has a mix.exs.
func runInitGo(t *testing.T, files map[string]string, args ...string) (code int, stdout, stderr, cfg string) {
	t.Helper()
	return runInitGoWithin(t, MaxEntries, initDeadline, files, args...)
}

// runInitGoWithin is runInitGo with the Go walk bounded by maxEntries entries and deadline.
func runInitGoWithin(t *testing.T, maxEntries int, deadline time.Duration, files map[string]string, args ...string) (code int, stdout, stderr, cfg string) {
	t.Helper()
	root := build(t, files)
	var out, errb bytes.Buffer
	goInit := func(ctx context.Context, dir string, requested []string) (fetchrules.InitPart, bool, error) {
		return initPart(ctx, dir, requested, maxEntries, deadline)
	}
	inits := map[string]fetchrules.InitFunc{"go": goInit}
	if _, err := os.Stat(filepath.Join(root, "mix.exs")); err == nil {
		inits["elixir"] = func(context.Context, string, []string) (fetchrules.InitPart, bool, error) {
			return fetchrules.InitPart{Stack: "elixir", Top: []string{`otp_app = "demo"`}, Body: "[elixir]\n"}, true, nil
		}
	}
	code = fetchrules.Options{Inits: inits}.Main(t.Context(), append([]string{"--init", "--root", root}, args...), &out, &errb)
	b, _ := os.ReadFile(filepath.Join(root, "buenzli.toml"))
	if len(b) > 0 && !strings.HasSuffix(string(b), fetchrules.InitSpecComment) {
		t.Errorf("fetch-rules --init %v wrote %q, want it to end with the commented [spec] hint", args, b)
	}
	// the hint is checked above; the cases pin what comes before it
	return code, out.String(), errb.String(), strings.TrimSuffix(string(b), fetchrules.InitSpecComment)
}

// rc7Form is the config rc.7 wrote for these stacks: the ref line is the binary's own, taken as is.
func rc7Form(t *testing.T, cfg, stacks string) string {
	t.Helper()
	lines := strings.Split(cfg, "\n")
	if len(lines) < 3 || !strings.HasPrefix(lines[1], "ref    = ") {
		t.Fatalf("unexpected config %q", cfg)
	}
	return "repo   = \"" + fetchrules.DefaultRepo + "\"\n" + lines[1] + "\nstacks = " + stacks + "\n"
}

var libraryTree = map[string]string{
	"go.mod": "module x\n", "auth/a.go": pkg("auth"), "hash/h.go": pkg("hash"), "examples/e.go": pkg("main"),
}

func TestInitGoLibrary(t *testing.T) {
	code, stdout, stderr, cfg := runInitGo(t, libraryTree, "--stack", "go")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	want := rc7Form(t, cfg, `["go"]`) + "\n[code]\ngo = [\"auth/**/*.go\", \"hash/**/*.go\"]\n# not added (unclear): examples/\n"
	if cfg != want {
		t.Errorf("config:\n%s\nwant:\n%s", cfg, want)
	}
	note := `not added (unclear): examples/ — add "examples/**/*.go" to [code] go if it is project code`
	if !strings.Contains(stdout, note+"\n") {
		t.Errorf("stdout lacks the note: %q", stdout)
	}
}

func TestInitGoNothingToAdd(t *testing.T) {
	code, stdout, stderr, cfg := runInitGo(t, map[string]string{"go.mod": "module x\n", "main.go": pkg("main")}, "--stack", "go")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	if strings.Contains(cfg, "[code]") || strings.Contains(stdout, "not added") {
		t.Errorf("unexpected [code]: %q / %q", cfg, stdout)
	}
	if want := rc7Form(t, cfg, `["go"]`); cfg != want {
		t.Errorf("not the rc.7 form: %q", cfg)
	}
}

func TestInitGoOnlyUnclear(t *testing.T) {
	code, stdout, stderr, cfg := runInitGo(t, map[string]string{
		"go.mod": "module x\n", "cmd/a/main.go": pkg("main"), "tools/gen/main.go": pkg("main"), "hack/main.go": pkg("main"),
	}, "--stack", "go")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	if want := rc7Form(t, cfg, `["go"]`); cfg != want {
		t.Errorf("not the rc.7 form: %q", cfg)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	wantLines := []string{
		`not added (unclear): hack/ — add "hack/**/*.go" to [code] go if it is project code`,
		`not added (unclear): tools/gen/ — add "tools/gen/**/*.go" to [code] go if it is project code`,
	}
	if len(lines) != 1+len(wantLines) || !reflect.DeepEqual(lines[1:], wantLines) {
		t.Errorf("stdout %q", stdout)
	}
}

func TestInitGoTruncated(t *testing.T) {
	files := map[string]string{"go.mod": "module x\n"}
	for _, d := range []string{"a", "b", "c", "d"} {
		files[d+"/x.go"] = pkg(d)
	}
	code, stdout, stderr, cfg := runInitGoWithin(t, 3, initDeadline, files, "--stack", "go")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	if strings.Contains(cfg, "[code]") {
		t.Errorf("[code] written: %q", cfg)
	}
	if !strings.Contains(stdout, "go: more than 3 entries; [code] not written, add the package folders by hand\n") {
		t.Errorf("stdout %q", stdout)
	}
}

func TestInitGoElixirRoot(t *testing.T) {
	files := map[string]string{"mix.exs": "x", "go.mod": "module x\n", "auth/a.go": pkg("auth")}
	code, _, stderr, cfg := runInitGo(t, files, "--stack", "go")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	if want := "stacks  = [\"elixir\", \"go\"]\notp_app = \"demo\"\n\n[elixir]\n\n[code]\ngo = [\"auth/**/*.go\"]\n"; cfg != want {
		t.Errorf("config %q, want %q", cfg, want)
	}
}

func TestInitGoWithoutStackFlag(t *testing.T) {
	code, _, stderr, cfg := runInitGo(t, libraryTree)
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	if strings.Contains(cfg, "[code]") || strings.Contains(cfg, `"go"`) {
		t.Errorf("config %q", cfg)
	}
}

func TestInitWithoutGoUnchanged(t *testing.T) {
	withMod := map[string]string{}
	withoutMod := map[string]string{}
	for k, v := range libraryTree {
		withMod[k] = v
		if k != "go.mod" {
			withoutMod[k] = v
		}
	}
	codeA, outA, errA, cfgA := runInitGo(t, withMod)
	codeB, outB, errB, cfgB := runInitGo(t, withoutMod)
	if codeA != 0 || codeB != 0 {
		t.Fatalf("codes %d, %d: %s / %s", codeA, codeB, errA, errB)
	}
	// stdout names the temp root, which differs per run; compare it with the root cut out.
	ia, ib := strings.Index(outA, "buenzli.toml"), strings.Index(outB, "buenzli.toml")
	if ia < 0 || ib < 0 {
		t.Fatalf("stdout names no buenzli.toml: %q / %q", outA, outB)
	}
	outA, outB = outA[ia:], outB[ib:]
	if cfgA != cfgB || outA != outB || errA != errB {
		t.Errorf("go.mod changed the result:\n%q\n%q\nstdout %q / %q\nstderr %q / %q", cfgA, cfgB, outA, outB, errA, errB)
	}
	if strings.Contains(cfgA, "[code]") {
		t.Errorf("config %q", cfgA)
	}
}

func TestInitGoNoModule(t *testing.T) {
	_, _, _, cfg := runInitGo(t, map[string]string{"auth/a.go": pkg("auth")}, "--stack", "go")
	if strings.Contains(cfg, "[code]") {
		t.Errorf("config %q", cfg)
	}
}

func TestWalkSeesModule(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"root": {"go.mod": "m"}, "nested": {"sub/go.mod": "m"},
	} {
		l, err := Walk(context.Background(), build(t, files), MaxEntries)
		if err != nil || !l.HasModule {
			t.Errorf("%s: HasModule false, err %v", name, err)
		}
	}
	if l, _ := Walk(context.Background(), build(t, map[string]string{"a/x.go": pkg("a")}), MaxEntries); l.HasModule {
		t.Error("HasModule without a go.mod")
	}
}

func TestInitGoDeadline(t *testing.T) {
	// An expired deadline, not time.Nanosecond: a 1 ns timer can fire after a short walk on a coarse clock (Windows).
	code, stdout, stderr, cfg := runInitGoWithin(t, MaxEntries, -time.Second, libraryTree, "--stack", "go")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	if strings.Contains(cfg, "[code]") || !strings.Contains(stdout, "go: the folder walk took more than -1s; [code] not written") {
		t.Errorf("cfg %q stdout %q", cfg, stdout)
	}
}

func TestInitGoOddFolderNameIsOnlyNoted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("control bytes are not allowed in Windows file names")
	}
	files := map[string]string{"go.mod": "module x\n", "auth/a.go": pkg("auth"), "we\x07ird/w.go": pkg("w")}
	code, stdout, stderr, cfg := runInitGo(t, files, "--stack", "go")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	if want := rc7Form(t, cfg, `["go"]`) + "\n[code]\ngo = [\"auth/**/*.go\"]\n"; cfg != want {
		t.Errorf("config %q, want %q", cfg, want)
	}
	if !strings.Contains(stdout, `not added (unusual folder name): "we\aird/"`) {
		t.Errorf("stdout %q", stdout)
	}
}

func TestInitGoOddFolderWithUnclearSibling(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("control bytes are not allowed in Windows file names")
	}
	files := map[string]string{"go.mod": "module x\n", "x/ab\x07/a.go": pkg("a"), "x/tools/main.go": pkg("main")}
	code, stdout, stderr, cfg := runInitGo(t, files, "--stack", "go")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	if strings.Contains(cfg, "\x07") || !strings.Contains(stdout, `not added (unusual folder name): "x/ab\a/"`) {
		t.Errorf("cfg %q stdout %q", cfg, stdout)
	}
}

func TestInitGoNonASCIIFolderIsWritten(t *testing.T) {
	files := map[string]string{"go.mod": "module x\n", "café/a.go": pkg("cafe")}
	code, _, stderr, cfg := runInitGo(t, files, "--stack", "go")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	if want := rc7Form(t, cfg, `["go"]`) + "\n[code]\ngo = [\"café/**/*.go\"]\n"; cfg != want {
		t.Errorf("config %q, want %q", cfg, want)
	}
}

func TestInitGoListedBeforeOtherRequestedStacks(t *testing.T) {
	code, _, stderr, cfg := runInitGo(t, libraryTree, "--stack", "android", "--stack", "go")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	// a found stack comes first, then the other --stack names in the order given
	if !strings.Contains(cfg, "stacks = [\"go\", \"android\"]\n") {
		t.Errorf("config %q", cfg)
	}
}

func TestInitGoModuleRootIsCode(t *testing.T) {
	tree := map[string]string{"svc/go.mod": "module y\n", "svc/main.go": pkg("main"), "svc/main_test.go": pkg("main")}
	code, stdout, stderr, cfg := runInitGo(t, tree, "--stack", "go")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	if want := rc7Form(t, cfg, `["go"]`) + "\n[code]\ngo = [\"svc/**/*.go\"]\n"; cfg != want {
		t.Errorf("config:\n%s\nwant:\n%s", cfg, want)
	}
	if strings.Contains(stdout, "not added (unclear)") {
		t.Errorf("stdout names the module root as unclear: %q", stdout)
	}
}
