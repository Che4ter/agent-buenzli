package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/rulerequest"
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
	for _, v := range sets {
		proj := filepath.Join(tmp, "project-"+strconv.Itoa(int(v)))
		if err := writeProject(ctx, bin, repo, sha, proj, stack, v); err != nil {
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

// writeProject writes the rule files of a project of stack: with every module for setAll, with none
// for setRules. In an Elixir project the app is my_app, the name the playbook's globs have for it.
func writeProject(ctx context.Context, bin, repo, sha, proj, stack string, set ruleSet) error {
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
	cfg := fmt.Sprintf("stacks = [%q]\n\n[modules]\n%s = [%s]\n", stack, stack, strings.Join(names, ", "))
	var args []string
	if stack == "elixir" {
		request, err := json.Marshal(rulerequest.Request{Version: rulerequest.Version, By: "mix buenzli.rules_sync", App: "my_app",
			Playbook: rulerequest.Package{Name: "buenzli_elixir", Path: repo, Version: sha}})
		if err != nil {
			return fmt.Errorf("encode the request: %w", err)
		}
		file := filepath.Join(proj, "request.json")
		if err := os.WriteFile(file, request, 0o644); err != nil {
			return fmt.Errorf("write the request: %w", err)
		}
		args = []string{"--request", file}
	} else {
		cfg = fmt.Sprintf("repo = %q\nref = %q\n", repo, sha) + cfg
	}
	if err := os.WriteFile(filepath.Join(proj, "buenzli.toml"), []byte(cfg), 0o644); err != nil {
		return fmt.Errorf("write buenzli.toml: %w", err)
	}
	return fetchRules(ctx, bin, repo, proj, args...)
}

// ruleSet is the part of a stack's rule files a measurement takes.
type ruleSet int

const (
	setAll   ruleSet = iota // every entry: rules and opt-in modules
	setRules                // the rule files, no modules: what `fetch-rules --init` gives
)
