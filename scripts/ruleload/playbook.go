package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/tomlfile"
)

// playbookDirs are the folders of a playbook tree that fetch-rules reads, per stack.
func playbookDirs(stack string) []string {
	return []string{"core/rules", "stacks/" + stack + "/rules", "stacks/" + stack + "/modules"}
}

// runPlaybook builds temporary projects from the playbook tree and prints their measurements.
func runPlaybook(ctx context.Context, stdout io.Writer, stack, tree string, paths []string) error {
	sets := []ruleSet{setAll, setRules}
	switch stack {
	case "go":
		sets = sets[:1]
	case "elixir", "rust":
	default:
		return fmt.Errorf("%w: -playbook takes go, elixir or rust, got %q", errUsage, stack)
	}
	root, err := repoRoot()
	if err != nil {
		return err
	}
	if tree == "" {
		tree = root
	}
	tmp, err := os.MkdirTemp("", "ruleload-")
	if err != nil {
		return fmt.Errorf("make temp folder: %w", err)
	}
	defer os.RemoveAll(tmp)

	repo := filepath.Join(tmp, "playbook")
	for _, d := range playbookDirs(stack) {
		if err := copyTree(filepath.Join(tree, d), filepath.Join(repo, d)); err != nil {
			return err
		}
	}
	sha, err := commitAll(ctx, repo)
	if err != nil {
		return err
	}
	bin, err := buenzliBinary(ctx, root, tmp)
	if err != nil {
		return err
	}
	var example []byte
	if stack == "elixir" {
		example, err = os.ReadFile(filepath.Join(tree, "stacks/elixir/checks/buenzli.toml.example"))
		if err != nil {
			return fmt.Errorf("read buenzli.toml.example: %w", err)
		}
	}
	for _, v := range sets {
		proj := filepath.Join(tmp, "project-"+strconv.Itoa(int(v)))
		if stack == "elixir" {
			err = writeElixirProject(ctx, bin, repo, sha, string(example), proj, v)
		} else {
			err = writeModuleProject(ctx, bin, repo, sha, proj, stack, v)
		}
		if err != nil {
			return err
		}
		suffix := [...]string{"", "#rules"}[v]
		if err := measureAndPrint(stdout, filepath.Join(proj, ".claude", "rules"), suffix, paths); err != nil {
			return err
		}
	}
	return nil
}

// repoRoot is the nearest folder, from the working folder up, holding scripts/ruleload.
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("get working folder: %w", err)
	}
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "scripts", "ruleload", "main.go")); err == nil {
			return d, nil
		}
		if d == filepath.Dir(d) {
			return "", fmt.Errorf("%w: run ruleload inside the repository", errUsage)
		}
	}
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("copy %s: %w", src, err)
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("copy %s: %w", p, err)
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
}

// gitIn runs git in dir, a repository of ruleload's own: gitrun.ForeignEnv keeps it out of the
// user's when ruleload runs in a git hook.
func gitIn(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "user.name=ruleload", "-c", "user.email=ruleload@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = gitrun.ForeignEnv(cmd.Environ()) // Environ, after Dir: it sets PWD to dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// commitAll makes dir a git repository with one commit and returns its sha.
func commitAll(ctx context.Context, dir string) (string, error) {
	for _, a := range [][]string{{"init", "-q"}, {"add", "-A"}, {"commit", "-q", "-m", "playbook"}} {
		if _, err := gitIn(ctx, dir, a...); err != nil {
			return "", err
		}
	}
	return gitIn(ctx, dir, "rev-parse", "HEAD")
}

// buenzliBinary is $BUENZLI_BIN, else a build of the repository's command into tmp.
func buenzliBinary(ctx context.Context, root, tmp string) (string, error) {
	if b := os.Getenv("BUENZLI_BIN"); b != "" {
		return b, nil
	}
	out := filepath.Join(tmp, "buenzli")
	if runtime.GOOS == "windows" {
		out += ".exe" // exec finds no program without an extension there
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-o", out, "./core/go/cmd/buenzli")
	cmd.Dir = root
	if b, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("build buenzli: %v: %s", err, strings.TrimSpace(string(b)))
	}
	return out, nil
}

func fetchRules(ctx context.Context, bin, repo, proj string, extra ...string) error {
	cmd := exec.CommandContext(ctx, bin, append([]string{"fetch-rules", "--root", proj}, extra...)...)
	cmd.Env = append(gitrun.ForeignEnv(os.Environ()), "BUENZLI_CHECKOUT="+repo)
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("fetch-rules: %v: %s", err, strings.TrimSpace(string(b)))
	}
	return nil
}

// writeModuleProject writes the rule files of a stack whose modules are listed in buenzli.toml:
// every module for setAll, none for setRules.
func writeModuleProject(ctx context.Context, bin, repo, sha, proj, stack string, set ruleSet) error {
	if err := os.MkdirAll(proj, 0o755); err != nil {
		return fmt.Errorf("make project: %w", err)
	}
	mods, err := os.ReadDir(filepath.Join(repo, "stacks", stack, "modules"))
	if err != nil {
		return fmt.Errorf("read %s modules: %w", stack, err)
	}
	var names []string
	for _, m := range mods {
		if n, ok := strings.CutSuffix(m.Name(), ".md"); ok && n != "README" && set == setAll {
			names = append(names, strconv.Quote(n))
		}
	}
	slices.Sort(names)
	cfg := fmt.Sprintf("repo = %q\nref = %q\nstacks = [%q]\n\n[modules]\n%s = [%s]\n", repo, sha, stack, stack, strings.Join(names, ", "))
	if err := os.WriteFile(filepath.Join(proj, "buenzli.toml"), []byte(cfg), 0o644); err != nil {
		return fmt.Errorf("write buenzli.toml: %w", err)
	}
	return fetchRules(ctx, bin, repo, proj)
}

// ruleSet is the part of a stack's rule files a measurement takes.
type ruleSet int

const (
	setAll   ruleSet = iota // every entry: rules and opt-in modules
	setRules                // the rule files, no modules: what `fetch-rules --init` lists
)

func (s ruleSet) includes(f elixirFile) bool {
	if s == setRules {
		return len(f.Sources) > 0 && strings.HasPrefix(f.Sources[0], "stacks/elixir/rules/")
	}
	return true
}

type elixirConfig struct {
	Elixir struct {
		Files []elixirFile `toml:"files"`
	} `toml:"elixir"`
}

type elixirFile struct {
	Name    string   `toml:"name"`
	Sources []string `toml:"sources"`
	Paths   []string `toml:"paths"`
}

// writeElixirProject writes the rule files of the example config as `mix buenzli.rules_sync`
// would (playbook sources only), the core files through fetch-rules in Elixir mode, and the
// merged glob table; set picks which entries of the example are written.
func writeElixirProject(ctx context.Context, bin, repo, sha, example, proj string, set ruleSet) error {
	example = strings.ReplaceAll(example, "demo_app", "my_app")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		return fmt.Errorf("make project: %w", err)
	}
	if err := os.WriteFile(filepath.Join(proj, "buenzli.toml"), []byte(example), 0o644); err != nil {
		return fmt.Errorf("write buenzli.toml: %w", err)
	}
	var cfg elixirConfig
	if _, err := tomlfile.Decode(example, &cfg); err != nil {
		return fmt.Errorf("parse buenzli.toml.example: %w", err)
	}
	if err := fetchRules(ctx, bin, repo, proj, "--checkout", repo, "--sha", sha); err != nil {
		return err
	}
	rules := filepath.Join(proj, ".claude", "rules")
	tablePath := filepath.Join(rules, "glob-table.json")
	table := map[string][]string{}
	if b, err := os.ReadFile(tablePath); err == nil {
		if err := json.Unmarshal(b, &table); err != nil {
			return fmt.Errorf("parse glob table: %w", err)
		}
	}
	for _, f := range cfg.Elixir.Files {
		if !set.includes(f) {
			continue
		}
		var parts []string
		var origins []string
		for _, s := range f.Sources {
			b, err := os.ReadFile(filepath.Join(repo, s))
			if err != nil {
				return fmt.Errorf("read source %s: %w", s, err)
			}
			parts = append(parts, strings.TrimSpace(stripPreamble(string(b)))+"\n")
			origins = append(origins, "  buenzli_elixir "+sha+" "+s)
		}
		text := renderElixir(f.Paths, origins, strings.Join(parts, "\n"))
		if err := os.WriteFile(filepath.Join(rules, f.Name), []byte(text), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", f.Name, err)
		}
		if len(f.Paths) > 0 {
			table[f.Name] = f.Paths
		}
	}
	b, err := json.Marshal(table)
	if err != nil {
		return fmt.Errorf("encode glob table: %w", err)
	}
	return os.WriteFile(tablePath, b, 0o644)
}

var (
	frontmatterRe = regexp.MustCompile(`\A---\n(?:(?:[^\n]*\n)*?)---\n`)
	leadCommentRe = regexp.MustCompile(`(?s)\A\s*<!--.*?-->\n?`)
)

// stripPreamble drops a source's frontmatter and leading HTML comment, as rules_sync does.
func stripPreamble(s string) string {
	s = frontmatterRe.ReplaceAllString(s, "")
	return leadCommentRe.ReplaceAllString(s, "")
}

// renderElixir is the output of `mix buenzli.rules_sync` for one file: frontmatter (when it has
// paths), the GENERATED header, a blank line and the body.
func renderElixir(paths, origins []string, body string) string {
	var b strings.Builder
	if len(paths) > 0 {
		b.WriteString("---\npaths:\n")
		for _, p := range paths {
			j, _ := json.Marshal(p)
			b.WriteString("  - " + string(j) + "\n")
		}
		b.WriteString("---\n")
	}
	b.WriteString("<!-- GENERATED v1 by mix buenzli.rules_sync; do not edit. Edit the playbook or rules/house/. Sources, in order:\n")
	b.WriteString(strings.Join(origins, "\n"))
	b.WriteString("\n-->\n\n")
	b.WriteString(body)
	return b.String()
}
