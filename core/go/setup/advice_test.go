package setup

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
)

const examplePath = "stacks/elixir/checks/buenzli.toml.example"

var (
	adviceAddLine   = regexp.MustCompile("add `([^`]+)`")
	adviceAddStacks = regexp.MustCompile("add ((?:\"[a-z]+\"(?:, )?)+) to `stacks`")
	adviceRemove    = regexp.MustCompile("(?i)remove `(repo|ref|otp_app)`(?: and `(ref)`)?")
	adviceStacks    = regexp.MustCompile(`(?m)^stacks *= *\[(.*)\]$`)
	adviceSetRef    = regexp.MustCompile("set `ref` to (\"[^\"]+\")")
)

// applyAdvice does to config what the fix text says: it adds the named top-level lines above the
// file, extends `stacks`, removes keys and the [elixir] tables and appends the rule entries of the
// linked example.
func applyAdvice(t *testing.T, config, fix string) string {
	t.Helper()
	for _, m := range adviceRemove.FindAllStringSubmatch(fix, -1) {
		for _, key := range m[1:] {
			if key != "" {
				config = regexp.MustCompile(`(?m)^`+key+` *=.*\n`).ReplaceAllString(config, "")
			}
		}
	}
	if strings.Contains(fix, "remove the [elixir] tables") {
		var kept []string
		inElixir := false
		for _, line := range strings.SplitAfter(config, "\n") {
			if strings.HasPrefix(line, "[") {
				inElixir = strings.HasPrefix(strings.TrimLeft(line, "["), "elixir")
			}
			if !inElixir {
				kept = append(kept, line)
			}
		}
		config = strings.Join(kept, "")
	}
	if m := adviceSetRef.FindStringSubmatch(fix); m != nil {
		config = regexp.MustCompile(`(?m)^ref *=.*$`).ReplaceAllLiteralString(config, "ref = "+m[1])
	}
	if m := adviceAddStacks.FindStringSubmatch(fix); m != nil {
		old := adviceStacks.FindStringSubmatch(config)
		if old == nil {
			t.Fatalf("advice extends `stacks`, the file has none: %q", config)
		}
		names := strings.Trim(old[1]+", "+m[1], ", ")
		config = adviceStacks.ReplaceAllLiteralString(config, "stacks = ["+names+"]")
	}
	var top strings.Builder
	for _, m := range adviceAddLine.FindAllStringSubmatch(fix, -1) {
		line := strings.NewReplacer("<app>", "demo", "<tag>", "v0.14.0").Replace(m[1])
		top.WriteString(line + "\n")
	}
	config = top.String() + config
	if strings.Contains(fix, examplePath) {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", filepath.FromSlash(examplePath)))
		if err != nil {
			t.Fatal(err)
		}
		_, rules, found := strings.Cut(string(data), "# --- rules ---\n")
		rules, _, more := strings.Cut(rules, "# --- modules")
		if !found || !more {
			t.Fatalf("%s: the markers of the rule entries are gone", examplePath)
		}
		config += "\n" + strings.ReplaceAll(rules, "demo_app", "demo")
	}
	return config
}

// The advice of core.stacks and core.rules_ref, applied to the file it speaks of, gives a file
// that fetch-rules' own config reader accepts.
func TestAdviceEndsInAValidConfig(t *testing.T) {
	const (
		pin   = "repo = \"https://example.invalid/r.git\"\nref = \"v0.14.0\"\n"
		old   = "repo = \"https://example.invalid/r.git\"\nref = \"v0.3.0\"\n"
		docs  = "[docs]\nchoice = \"own\"\nformat = 1\n"
		spec  = "[spec]\nui = false\n"
		entry = "[[elixir.files]]\nname = \"digest.md\"\nsources = [\"stacks/elixir/rules/digest.md\"]\n"
	)
	link := "https://github.com/Che4ter/agent-buenzli/blob/main/" + examplePath
	tests := []struct {
		name   string
		config string
		stacks []string // detected at the Git root
		detect Detector // nil = detectStacks
		stack  []string // the `stacks` of the resulting file
		nested bool     // the config and the Elixir code are in a folder below the Git root
		ref    string   // the `ref` of the resulting file, "" = not looked at
	}{
		{name: "go, older pin without stacks", config: "repo = \"r\"\nref = \"v0.13.0\"\n", stacks: []string{"go"}, stack: []string{"go"}, ref: "v0.14.0"},
		{name: "go, refused pre-release pin", config: "repo = \"r\"\nref = \"v0.13.0-rc.8\"\nstacks = []\n", stacks: []string{"go"}, stack: []string{"go"}, ref: "v0.14.0"},
		{name: "old ref, elixir listed", config: old + "stacks = [\"elixir\"]\notp_app = \"demo\"\n" + entry, detect: detectRulesRef, stack: []string{"elixir"}},
		{name: "newer ref, elixir listed", config: "ref = \"v99.0.0\"\nstacks = [\"elixir\"]\notp_app = \"demo\"\n" + entry, detect: detectRulesRef, stack: []string{"elixir"}},
		{name: "go alone, only docs", config: docs, stacks: []string{"go"}, stack: []string{"go"}},
		{name: "go alone, stacks without repo", config: "stacks = []\n", stacks: []string{"go"}, stack: []string{"go"}},
		{name: "go alone, repo only", config: "repo = \"r\"\n", stacks: []string{"go"}, stack: []string{"go"}},
		{name: "elixir alone, repo and ref", config: pin, stacks: []string{"elixir"}, stack: []string{"elixir"}},
		{name: "elixir alone, repo only", config: "repo = \"r\"\n", stacks: []string{"elixir"}, stack: []string{"elixir"}},
		{name: "elixir alone, ref only", config: "ref = \"v0.14.0\"\n", stacks: []string{"elixir"}, stack: []string{"elixir"}},
		{name: "elixir listed, go missing", config: "stacks = [\"elixir\"]\notp_app = \"demo\"\n", stacks: []string{"elixir", "go"}, stack: []string{"elixir", "go"}},
		{name: "both, only docs", config: docs, stacks: []string{"elixir", "go"}, stack: []string{"elixir", "go"}},
		{name: "both, only spec", config: spec, stacks: []string{"elixir", "go"}, stack: []string{"elixir", "go"}},
		{name: "both, otp_app and elixir table", config: "otp_app = \"demo\"\n\n[elixir]\n", stacks: []string{"elixir", "go"}, stack: []string{"elixir", "go"}},
		{name: "both, rule entries present", config: "[elixir]\n\n" + entry, stacks: []string{"elixir", "go"}, stack: []string{"elixir", "go"}},
		{name: "both, repo and ref", config: pin, stacks: []string{"elixir", "go"}, stack: []string{"elixir", "go"}},
		{name: "both, core off", config: "core = false\n", stacks: []string{"elixir", "go"}, stack: []string{"elixir", "go"}},
		{name: "repo and ref, nothing detected", config: pin, stack: []string{}},
		{name: "go alone, otp_app", config: "otp_app = \"demo\"\n", stacks: []string{"go"}, stack: []string{"go"}},
		{name: "go alone, elixir table", config: "[elixir]\n\n" + docs, stacks: []string{"go"}, stack: []string{"go"}},
		{name: "go alone, elixir rule entries", config: entry + spec, stacks: []string{"go"}, stack: []string{"go"}},
		{name: "go alone, stacks, otp_app and table", config: "stacks = []\notp_app = \"demo\"\n[elixir]\n", stacks: []string{"go"}, stack: []string{"go"}},
		{name: "repo, ref and otp_app, nothing detected", config: pin + "otp_app = \"demo\"\n", stack: []string{}},
		{name: "repo, ref and elixir table, nothing detected", config: pin + "[elixir]\n", stack: []string{}},
		{name: "old ref, no stacks, Mix root below the Git root", config: "ref = \"v0.3.0\"\notp_app = \"demo\"\n", stacks: []string{"elixir"}, detect: detectRulesRef, stack: []string{"elixir"}, nested: true},
		{name: "old repo and ref, no stacks or otp_app, nested", config: old, stacks: []string{"elixir"}, detect: detectRulesRef, stack: []string{"elixir"}, nested: true},
		{name: "newer ref, no stacks, nested, core off", config: "core = false\nref = \"v99.0.0\"\n", stacks: []string{"elixir"}, detect: detectRulesRef, stack: []string{"elixir"}, nested: true},
		{name: "old ref, elixir listed, nested", config: old + "stacks = [\"elixir\"]\notp_app = \"demo\"\n" + entry, stacks: []string{"elixir"}, detect: detectRulesRef, stack: []string{"elixir"}, nested: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			top := t.TempDir()
			root := top
			if tt.nested {
				root = filepath.Join(top, "svc")
				put(t, filepath.Join(root, "mix.exs"), "")
			}
			put(t, filepath.Join(root, configName), tt.config)
			p := probe(top, map[string]any{"update_claude": "Update the plugin."})
			p.binary = "0.14.0"
			p.Stacks = tt.stacks
			p.StackRoots = map[string]string{}
			for _, name := range tt.stacks {
				p.StackRoots[name] = root
			}
			detect := tt.detect
			if detect == nil {
				detect = detectStacks
			}
			res := run(t, detect, p)
			if !res.Missing {
				t.Fatalf("reports nothing for %q", tt.config)
			}
			fix := res.Vars["fix"]
			result := applyAdvice(t, tt.config, fix)
			pc, err := projconfig.Parse([]byte(result))
			if err != nil {
				t.Fatalf("advice %q gives a file that does not parse: %v\n%s", fix, err, result)
			}
			cfg, err := pc.Validate()
			if err != nil {
				t.Fatalf("advice %q gives an invalid file: %v\n%s", fix, err, result)
			}
			if tt.ref != "" && cfg.Ref != tt.ref {
				t.Errorf("advice %q gives ref %q, want %q", fix, cfg.Ref, tt.ref)
			}
			if !slices.Equal(cfg.Stacks, tt.stack) {
				t.Errorf("advice %q gives stacks %v, want %v", fix, cfg.Stacks, tt.stack)
			}
			if cfg.Elixir != nil && len(cfg.Elixir.Files) == 0 {
				t.Errorf("advice %q gives a file that delivers no Elixir rule file", fix)
			}
			// a file without rule entries is told where they come from, one with them is not
			wantLink := slices.Contains(tt.stack, "elixir") && (tt.detect == nil || tt.nested && !strings.Contains(tt.config, "stacks")) && !strings.Contains(tt.config, "[[elixir.files]]")
			if got := strings.Contains(fix, link); got != wantLink {
				t.Errorf("fix %q names the example = %v, want %v", fix, got, wantLink)
			}
		})
	}
}

// The advice adds and removes only what the file lacks or holds, in one order of actions.
func TestStacksAdviceAsksOnlyForWhatIsMissing(t *testing.T) {
	tests := []struct {
		name, config string
		stacks       []string
		want, not    []string
	}{
		{"go, repo and ref present", "repo = \"r\"\nref = \"v0.14.0\"\nstacks = []\n", []string{"go"},
			[]string{`add "go" to ` + "`stacks`", "Then run {buenzli} fetch-rules --root {root}"}, []string{"`repo", "`ref", "otp_app", "elixir"}},
		{"go, neither", "stacks = []\n", []string{"go"},
			[]string{"add `repo = \"" + fetchrules.DefaultRepo + "\"`", "add `ref = \"<tag>\"`", "newest release tag", "-rc"}, []string{"otp_app"}},
		{"both, ref only", "ref = \"v0.14.0\"\n", []string{"elixir", "go"},
			[]string{"remove `ref`", "add `otp_app = \"<app>\"`", "`app:` of mix.exs", "add `stacks = [\"elixir\", \"go\"]`", "Then run mix buenzli.rules_sync in {root}"}, []string{"`repo", "fetch-rules"}},
		{"both, repo only", "repo = \"r\"\n", []string{"elixir", "go"},
			[]string{"remove `repo`;"}, []string{"`ref`"}},
		{"both, neither", "[docs]\nchoice = \"own\"\n", []string{"elixir", "go"}, nil, []string{"remove"}},
		{"both, core off", "core = false\n", []string{"elixir", "go"}, nil, []string{"otp_app"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			put(t, filepath.Join(root, configName), tt.config)
			p := probe(root, nil)
			p.binary = "0.14.0"
			p.Stacks = tt.stacks
			p.StackRoots = map[string]string{}
			for _, name := range tt.stacks {
				p.StackRoots[name] = root
			}
			fix := run(t, detectStacks, p).Vars["fix"]
			for _, s := range tt.want {
				if !strings.Contains(fix, s) {
					t.Errorf("fix = %q, want %s in it", fix, strconv.Quote(s))
				}
			}
			for _, s := range tt.not {
				if strings.Contains(fix, s) {
					t.Errorf("fix = %q, want no %s", fix, strconv.Quote(s))
				}
			}
		})
	}
}

// Nothing to say: an answers-only file beside Elixir alone, and a config that is not at fault
// although no stack is found.
func TestStacksAdviceSilent(t *testing.T) {
	tests := []struct {
		name, config string
		stacks       []string
		nested       bool
	}{
		{"elixir alone, only docs", "[docs]\nchoice = \"own\"\nformat = 1\n", []string{"elixir"}, false},
		{"nothing detected, only repo", "repo = \"r\"\n", nil, false},
		{"nothing detected, only ref", "ref = \"v0.14.0\"\n", nil, false},
		{"nothing detected, empty stacks", "repo = \"r\"\nref = \"v0.14.0\"\nstacks = []\n", nil, false},
		{"elixir below the root, only docs", "[docs]\nchoice = \"own\"\nformat = 1\n", []string{"elixir"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			put(t, filepath.Join(root, configName), tt.config)
			p := probe(root, nil)
			p.Stacks = tt.stacks
			p.StackRoots = map[string]string{}
			for _, name := range tt.stacks {
				p.StackRoots[name] = root
				if tt.nested {
					p.StackRoots[name] = filepath.Join(root, "svc")
					put(t, filepath.Join(root, "svc", "mix.exs"), "")
				}
			}
			if res := run(t, detectStacks, p); res.Missing {
				t.Errorf("detectStacks(%q) = %+v, want nothing", tt.config, res)
			}
		})
	}
}

// A `ref` outside the range in a file without `stacks` beside Elixir code: the key goes, there is
// nothing to bump, and no run is named (fetch-rules still refuses the file without `stacks`).
func TestRulesRefRemovesRefBesideElixirWithoutStacks(t *testing.T) {
	for _, tt := range []struct {
		name, config string
		nested       bool
		wantRemove   bool
	}{
		{"elixir at the root", "ref = \"v0.3.0\"\n", false, true},
		{"elixir listed", "ref = \"v0.3.0\"\nstacks = [\"elixir\"]\n", false, true},
		{"elixir below the root", "ref = \"v0.3.0\"\n", true, false},
		{"stacks without elixir", "ref = \"v0.3.0\"\nstacks = []\n", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			put(t, filepath.Join(root, configName), tt.config)
			p := probe(root, nil)
			at := root
			if tt.nested {
				at = filepath.Join(root, "svc")
				put(t, filepath.Join(at, "mix.exs"), "")
			}
			p.Stacks, p.StackRoots = []string{"elixir"}, map[string]string{"elixir": at}
			fix := run(t, detectRulesRef, p).Vars["fix"]
			if got := strings.HasPrefix(fix, "Remove `ref` "); got != tt.wantRemove {
				t.Errorf("fix = %q, removes ref = %v, want %v", fix, got, tt.wantRemove)
			}
			// fetch-rules refuses a file without `stacks`, so the run is named only where it is written
			wantRun := tt.wantRemove && strings.Contains(tt.config, "stacks")
			if got := strings.Contains(fix, "rules_sync"); got != wantRun {
				t.Errorf("fix = %q names the run = %v, want %v", fix, got, wantRun)
			}
		})
	}
}

// A written `stacks` without elixir at a Mix root below the Git root is the project's choice: the
// ref is bumped, and elixir is not added.
func TestRulesRefKeepsStacksWithoutElixirBelowTheRoot(t *testing.T) {
	top := t.TempDir()
	root := filepath.Join(top, "svc")
	put(t, filepath.Join(root, "mix.exs"), "")
	put(t, filepath.Join(root, configName), "ref = \"v0.3.0\"\nstacks = []\n")
	p := probe(top, nil)
	p.Stacks, p.StackRoots = []string{"elixir"}, map[string]string{"elixir": root}
	if fix := run(t, detectRulesRef, p).Vars["fix"]; !strings.HasPrefix(fix, "Bump ref ") {
		t.Errorf("fix = %q, want a ref bump", fix)
	}
}

// An old `ref` in a file without `stacks` that core.stacks does not speak of: the fix of
// core.rules_ref alone gives a valid file. Where core.stacks speaks, or `stacks` is written, only
// the bump is asked for.
func TestRulesRefSaysTheWholeWayWhereStacksIsSilent(t *testing.T) {
	const repo = "repo = \"https://example.invalid/r.git\"\n"
	tests := []struct {
		name, config   string
		stack, stackAt string // the detected stack and its folder below the Git root
		configAt       string
		want           []string // the `stacks` of the resulting file; nil = only the bump
	}{
		{name: "ref only, elixir below", config: "ref = \"v0.3.0\"\n", stack: "elixir", stackAt: "svc", want: []string{}},
		{name: "otp_app and elixir table, nothing detected", config: "ref = \"v0.3.0\"\notp_app = \"demo\"\n[elixir]\n", want: []string{}},
		{name: "module below, ref only", config: "ref = \"v0.3.0\"\n", stack: "go", stackAt: "svc", configAt: "svc", want: []string{"go"}},
		{name: "module below, repo and ref", config: repo + "ref = \"v0.3.0\"\n", stack: "go", stackAt: "svc", configAt: "svc", want: []string{"go"}},
		{name: "go at the root", config: "ref = \"v0.3.0\"\n", stack: "go"},
		{name: "repo and ref at the root", config: repo + "ref = \"v0.3.0\"\n"},
		{name: "stacks written", config: repo + "ref = \"v0.3.0\"\nstacks = []\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			top := t.TempDir()
			root := filepath.Join(top, tt.configAt)
			put(t, filepath.Join(root, configName), tt.config)
			p := probe(top, nil)
			if tt.stack != "" {
				at := filepath.Join(top, tt.stackAt)
				p.Stacks, p.StackRoots = []string{tt.stack}, map[string]string{tt.stack: at}
			}
			fix := run(t, detectRulesRef, p).Vars["fix"]
			if tt.want == nil {
				if !strings.HasPrefix(fix, "Bump ref ") {
					t.Errorf("fix = %q, want only a ref bump", fix)
				}
				return
			}
			if !strings.Contains(fix, "set `ref` to the newest release tag") || !strings.Contains(fix, "fetch-rules --root") {
				t.Errorf("fix = %q, want the new ref and the run", fix)
			}
			if got := strings.Contains(fix, "(the core rules)"); got != (len(tt.want) == 0) {
				t.Errorf("fix = %q names the core rules = %v", fix, got)
			}
			result := applyAdvice(t, tt.config, fix)
			pc, err := projconfig.Parse([]byte(result))
			if err != nil {
				t.Fatalf("advice %q gives a file that does not parse: %v\n%s", fix, err, result)
			}
			cfg, err := pc.Validate()
			if err != nil {
				t.Fatalf("advice %q gives an invalid file: %v\n%s", fix, err, result)
			}
			if !slices.Equal(cfg.Stacks, tt.want) {
				t.Errorf("advice %q gives stacks %v, want %v", fix, cfg.Stacks, tt.want)
			}
		})
	}
}
