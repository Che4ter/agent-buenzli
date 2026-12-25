package fetchrules

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/tomlfile"
)

func fakeElixir(present bool, err error) InitFunc {
	return func(_ context.Context, root string, _ []string) (InitPart, bool, error) {
		if err != nil {
			return InitPart{}, false, err
		}
		return InitPart{Stack: "elixir", Top: []string{`otp_app = "demo"`}, Body: "[elixir]\n\n[[elixir.files]]\nname    = \"digest.md\"\nsources = [\"stacks/elixir/rules/digest.md\"]\n"}, present, nil
	}
}

// initMain runs fetch-rules with the init contributors inits.
func initMain(t *testing.T, inits map[string]InitFunc, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Options{Inits: inits}.Main(t.Context(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestInitRefusesExisting(t *testing.T) {
	inits := map[string]InitFunc{"elixir": fakeElixir(true, nil)}
	root := t.TempDir()
	path := filepath.Join(root, "buenzli.toml")
	if err := os.WriteFile(path, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := initMain(t, inits, "--init", "--root", root)
	if code != 2 || !strings.Contains(stderr, path) {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	if b, _ := os.ReadFile(path); string(b) != "mine\n" {
		t.Errorf("file was changed: %q", b)
	}
}

func TestInitContributorError(t *testing.T) {
	inits := map[string]InitFunc{"elixir": fakeElixir(false, errors.New("umbrella boom"))}
	root := t.TempDir()
	code, _, stderr := initMain(t, inits, "--init", "--root", root)
	if code != 2 || !strings.Contains(stderr, "umbrella boom") {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(root, "buenzli.toml")); err == nil {
		t.Error("a file was written")
	}
}

func TestInitOtherFlagRefused(t *testing.T) {
	inits := map[string]InitFunc{"elixir": fakeElixir(true, nil)}
	for _, extra := range [][]string{{"--check"}, {"--sha", strings.Repeat("a", 40)}, {"--elixir-config"}, {"--checkout", "x"}} {
		t.Run(strings.Join(extra[:1], " "), func(t *testing.T) {
			root := t.TempDir()
			code, so, stderr := initMain(t, inits, append([]string{"--init", "--root", root}, extra...)...)
			stderr += so // --elixir-config answers on stdout (machine mode)
			if code != 2 || !strings.Contains(stderr, "--init takes no other option than --root and --stack") {
				t.Errorf("%v: code %d, stderr %q", extra, code, stderr)
			}
			if _, err := os.Stat(filepath.Join(root, "buenzli.toml")); err == nil {
				t.Errorf("%v: a file was written", extra)
			}
		})
	}
}

func TestInitOutputParses(t *testing.T) {
	inits := map[string]InitFunc{"elixir": fakeElixir(true, nil)}
	root := t.TempDir()
	code, stdout, stderr := initMain(t, inits, "--init", "--root", root)
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	if want := "wrote " + filepath.Join(root, "buenzli.toml") + " (stacks: elixir)\n"; stdout != want {
		t.Errorf("stdout %q, want %q", stdout, want)
	}
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Elixir == nil || cfg.OTPApp == nil || *cfg.OTPApp != "demo" || len(cfg.Elixir.Files) != 1 {
		t.Errorf("config %+v", cfg)
	}
	// the mode is exactly 0644 under the process umask (POSIX only: Windows has no such mode bits)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(root, "buenzli.toml"))
		if err != nil {
			t.Fatal(err)
		}
		if want := os.FileMode(0o644 &^ processUmask()); info.Mode().Perm() != want {
			t.Errorf("mode %v, want %v", info.Mode().Perm(), want)
		}
	}
	// a re-run refuses and leaves the file
	if code, _, stderr := initMain(t, inits, "--init", "--root", root); code != 2 || !strings.Contains(stderr, "buenzli.toml") {
		t.Errorf("re-run: %d %q", code, stderr)
	}
}

func TestInitInvalidComposedTextIsNotWritten(t *testing.T) {
	inits := map[string]InitFunc{"elixir": func(context.Context, string, []string) (InitPart, bool, error) {
		return InitPart{Stack: "elixir", Body: "[elixir\n"}, true, nil
	}}
	root := t.TempDir()
	code, _, _ := initMain(t, inits, "--init", "--root", root)
	if code != 2 {
		t.Fatalf("code %d", code)
	}
	if _, err := os.Stat(filepath.Join(root, "buenzli.toml")); err == nil {
		t.Error("an invalid file was written")
	}
}

func readToml(t *testing.T, root string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "buenzli.toml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInitCoreOnly(t *testing.T) {
	inits := map[string]InitFunc{"elixir": fakeElixir(false, nil)}
	root := t.TempDir()
	code, _, stderr := initMain(t, inits, "--init", "--root", root)
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	want := "repo   = \"https://github.com/Che4ter/agent-buenzli.git\"\nref    = \"v" + version.String() + "\"\nstacks = []\n" + InitSpecComment
	if got := readToml(t, root); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if _, err := Load(root); err != nil {
		t.Error(err)
	}
}

func TestInitStackFlag(t *testing.T) {
	inits := map[string]InitFunc{}
	root := t.TempDir()
	if code, _, stderr := initMain(t, inits, "--init", "--root", root, "--stack", "rust"); code != 0 {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	got := readToml(t, root)
	for _, w := range []string{"repo   = ", "ref    = ", `stacks = ["rust"]`} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in %q", w, got)
		}
	}
}

func TestInitStackFlagWithElixir(t *testing.T) {
	inits := map[string]InitFunc{"elixir": fakeElixir(true, nil)}
	root := t.TempDir()
	if code, _, stderr := initMain(t, inits, "--init", "--root", root, "--stack", "android", "--stack", "elixir"); code != 0 {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	got := readToml(t, root)
	if !strings.Contains(got, `stacks  = ["elixir", "android"]`) || strings.Contains(got, "repo") || strings.Contains(got, "ref ") {
		t.Errorf("got %q", got)
	}
	if _, err := Load(root); err != nil {
		t.Error(err)
	}
}

func TestInitBadStackName(t *testing.T) {
	inits := map[string]InitFunc{}
	root := t.TempDir()
	code, _, stderr := initMain(t, inits, "--init", "--root", root, "--stack", "Rust!")
	if code != 2 || !strings.Contains(stderr, "--stack") {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(root, "buenzli.toml")); err == nil {
		t.Error("a file was written")
	}
}

func TestInitNeverOverwrites(t *testing.T) {
	inits := map[string]InitFunc{}
	root := t.TempDir()
	path := filepath.Join(root, "buenzli.toml")
	os.WriteFile(path, []byte("keep\n"), 0o644)
	if code, _, _ := initMain(t, inits, "--init", "--root", root, "--stack", "rust"); code != 2 {
		t.Fatalf("code %d", code)
	}
	if b, _ := os.ReadFile(path); string(b) != "keep\n" {
		t.Errorf("changed: %q", b)
	}
}

func TestStackWithoutInitRefused(t *testing.T) {
	code, _, stderr := initMain(t, nil, "--stack", "rust", "--root", t.TempDir())
	if code != 2 || !strings.Contains(stderr, "--stack") {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
}

func TestInitRepeatedStackOnce(t *testing.T) {
	inits := map[string]InitFunc{}
	root := t.TempDir()
	if code, _, stderr := initMain(t, inits, "--init", "--root", root, "--stack", "rust", "--stack", "rust"); code != 0 {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	if got := readToml(t, root); !strings.Contains(got, `stacks = ["rust"]`+"\n") {
		t.Errorf("rust listed more than once: %q", got)
	}
}

func TestInitNotesPrintedAndEmptyBodySkipped(t *testing.T) {
	var got []string
	inits := map[string]InitFunc{"go": func(_ context.Context, _ string, requested []string) (InitPart, bool, error) {
		got = requested
		return InitPart{Stack: "go", Notes: []string{"first note", "second note"}}, true, nil
	}}
	root := t.TempDir()
	code, stdout, stderr := initMain(t, inits, "--init", "--root", root, "--stack", "go")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	if len(got) != 1 || got[0] != "go" {
		t.Errorf("requested %q", got)
	}
	if !strings.HasSuffix(stdout, "(stacks: go)\nfirst note\nsecond note\n") {
		t.Errorf("stdout %q", stdout)
	}
	if strings.HasSuffix(readToml(t, root), "\n\n") || strings.Contains(readToml(t, root), "\n\n\n") {
		t.Errorf("blank block for an empty body: %q", readToml(t, root))
	}
}

// TestInitSpecCommentTurnsTheUIOff: the commented [spec] lines, uncommented, are a config of a
// project without a UI, and the comment names the section that takes the flow table's place.
func TestInitSpecCommentTurnsTheUIOff(t *testing.T) {
	cfg := accepted(t, "repo = \"r\"\nref = \"v1\"\nstacks = []\n"+strings.ReplaceAll(InitSpecComment, "\n# ", "\n"))
	if cfg.Spec.HasUI() {
		t.Errorf("HasUI() = true after uncommenting %q, want false", InitSpecComment)
	}
	if !strings.Contains(InitSpecComment, "Structure and boundaries") {
		t.Errorf("InitSpecComment = %q, want it to name the section", InitSpecComment)
	}
}

// TestDeepKeyExitsTwo: fetch-rules refuses a config with a key of 33 parts before it decodes it,
// and the second decoding of a parsed text goes through the same limits.
func TestDeepKeyExitsTwo(t *testing.T) {
	deep := strings.Repeat("a.", 32) + "a = 1\n"
	root := t.TempDir()
	writeCfg(t, root, androidCfg+deep)
	code, _, stderr := initMain(t, nil, "--root", root)
	if code != 2 || !strings.Contains(stderr, "buenzli.toml: line 4: keys nested deeper than 32 levels; shorten the dotted key") {
		t.Errorf("Main(--root) = %d, %q; want 2 and the refusal", code, stderr)
	}
	var got *tomlfile.DepthError
	if _, err := (&ParsedConfig{text: deep}).decode(&configFile{}); !errors.As(err, &got) {
		t.Errorf("decode(a key of 33 parts) = %v, want a *tomlfile.DepthError", err)
	}
}
