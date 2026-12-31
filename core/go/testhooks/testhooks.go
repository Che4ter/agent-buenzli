//go:build goldentest

// Package testhooks holds the handlers of the golden cases (names `test.*`, built only with the
// goldentest tag; the shipped binary never carries them). They stand in for real hooks in the cases of
// harnesses/test/fixtures/golden.
package testhooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
)

// Handlers returns the test handlers by name; the goldentest build of main wires them.
func Handlers() map[string]model.Handler {
	return map[string]model.Handler{
		"test.record":  record,
		"test.lines":   lines,
		"test.raise":   raise,
		"test.block":   block,
		"test.context": text,
		"test.sleep":   sleep,
	}
}

// Detectors returns the test stack detectors by name (the golden build of main wires them).
func Detectors() map[string]stacks.Detector {
	return map[string]stacks.Detector{"test.marker_root": markerRoot}
}

// markerRoot is the detector of a second stack in the golden cases: the nearest folder from start
// up to top (start only without a top; top matched as the same folder, os.SameFile) holding a
// file named STACK_B.
func markerRoot(_ context.Context, start, top string) (string, error) {
	isTop := project.SameDir(top)
	for dir := start; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "STACK_B")); err == nil {
			return dir, nil
		}
		if top == "" || isTop(dir) || filepath.Dir(dir) == dir {
			return "", nil
		}
	}
}

type editJSON struct {
	Path     string    `json:"path"`
	NewTexts *[]string `json:"new_texts"`
}

type recordJSON struct {
	Kind       string         `json:"kind"`
	Harness    string         `json:"harness"`
	Cwd        string         `json:"cwd"`
	Start      string         `json:"start"`
	Root       *string        `json:"root"`
	SessionID  *string        `json:"session_id"`
	AgentID    *string        `json:"agent_id"`
	AgentType  *string        `json:"agent_type"`
	ToolUseID  *string        `json:"tool_use_id"`
	Source     *string        `json:"source"`
	Record     map[string]any `json:"record"`
	Edits      []editJSON     `json:"edits"`
	PluginRoot string         `json:"plugin_root"`
	DataDir    *string        `json:"data_dir"`
}

// nilIfEmpty maps the empty string to JSON null.
func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// record appends the neutral event as one JSON line to options.record; options.print also prints a
// string to stdout, options.print_child lets a child process print one (inheriting stdout).
func record(_ context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	edits := make([]editJSON, 0, len(ev.Edits))
	for _, e := range ev.Edits {
		item := editJSON{Path: e.Path}
		if !e.ByDiff {
			texts := append([]string{}, e.NewTexts...)
			item.NewTexts = &texts
		}
		edits = append(edits, item)
	}
	rec := ev.Record
	if rec == nil {
		rec = map[string]any{}
	}
	line, err := json.Marshal(recordJSON{Kind: string(ev.Kind), Harness: string(ev.Harness), Cwd: ev.Cwd, Start: ev.Start,
		Root: nilIfEmpty(ev.Root), SessionID: nilIfEmpty(ev.SessionID), AgentID: nilIfEmpty(ev.AgentID),
		AgentType: nilIfEmpty(ev.AgentType), ToolUseID: nilIfEmpty(ev.ToolUseID), Source: nilIfEmpty(ev.Source),
		Record: rec, Edits: edits, PluginRoot: env.PluginRoot, DataDir: nilIfEmpty(env.DataDir)})
	if err != nil {
		return model.Decision{}, err
	}
	opts := readOptions(env.Options)
	if path := opts.record; path != nil {
		f, err := os.OpenFile(*path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return model.Decision{}, err
		}
		_, err = f.Write(append(line, '\n'))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return model.Decision{}, err
		}
	}
	if s := opts.print; s != nil {
		fmt.Println(*s)
	}
	if s := opts.printChild; s != nil {
		cmd := exec.Command("sh", "-c", `printf '%s\n' "$1"`, "sh", *s)
		cmd.Stdout = os.Stdout
		_ = cmd.Run() // a child that cannot start prints nothing; the case would notice
	}
	return model.Decision{}, nil
}

// linesTimeout is the git timeout of the helper (unit: time.Duration).
const linesTimeout = 5 * time.Second

// lines is the handler of the golden cases that answers one context line per edited file with the changed lines the
// shared helper finds. It fails (an error, logged by dispatch) when it has no project root, an edit
// outside it or a lookup error (a git timeout, an unreadable file).
func lines(ctx context.Context, ev model.Event, _ model.HookEnv) (model.Decision, error) {
	if ev.Root == "" {
		return model.Decision{}, errors.New("test.lines called without a usable project root")
	}
	var found []string
	for _, edit := range ev.Edits {
		set, all, err := new(changes.Lookup).ChangedLines(ctx, ev.Root, edit, linesTimeout)
		if err != nil {
			return model.Decision{}, err
		}
		rel, err := filepath.Rel(ev.Root, edit.Path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return model.Decision{}, fmt.Errorf("test.lines: %s is not under the project root", edit.Path)
		}
		desc := "whole file"
		if !all {
			nums := make([]int, 0, len(set))
			for n := range set {
				nums = append(nums, n)
			}
			slices.Sort(nums)
			parts := make([]string, len(nums))
			for i, n := range nums {
				parts[i] = strconv.Itoa(n)
			}
			desc = strings.Join(parts, ",")
		}
		found = append(found, filepath.ToSlash(rel)+": "+desc)
	}
	return model.Decision{Context: found}, nil
}

// sleepFor is how long test.sleep sleeps (unit: time.Duration).
const sleepFor = 30 * time.Second

// sleep ignores ctx on purpose: it writes the file named by the option "mark", then sleeps
// sleepFor. A test signals the binary while it sleeps: the first signal cancels the run's context
// and leaves this handler running, the second ends the binary (cli's signal tests).
func sleep(_ context.Context, _ model.Event, env model.HookEnv) (model.Decision, error) {
	if mark := readOptions(env.Options).mark; mark != nil {
		if err := os.WriteFile(*mark, nil, 0o644); err != nil {
			return model.Decision{}, err
		}
	}
	time.Sleep(sleepFor)
	return model.Decision{}, nil
}

// raise panics on purpose: the golden cases prove the dispatch's per-handler recover fails open.
func raise(_ context.Context, _ model.Event, _ model.HookEnv) (model.Decision, error) {
	panic("test.raise asked to fail")
}

// options are the entry options of the test handlers. A string option is nil unless it is a JSON
// string ("" included).
type options struct {
	record     *string // test.record: append the event to this file
	print      *string // test.record: print this line
	printChild *string // test.record: let a child print this line
	mark       *string // test.sleep: write this file first
	text       *string // test.block, test.context: the text
	repeat     int     // test.block, test.context: the text's count, a JSON integer; else 1
}

func readOptions(o model.Options) options {
	str := func(name string) *string {
		if s, ok := o.StringOK(name); ok {
			return &s
		}
		return nil
	}
	return options{record: str("record"), print: str("print"), printChild: str("print_child"), mark: str("mark"),
		text: str("text"), repeat: o.Int("repeat", 1)}
}

// repeated is options.text repeated options.repeat times (default once); "" when text is not a string.
func repeated(env model.HookEnv) (string, bool) {
	opts := readOptions(env.Options)
	if opts.text == nil {
		return "", false
	}
	return strings.Repeat(*opts.text, opts.repeat), true
}

func block(_ context.Context, _ model.Event, env model.HookEnv) (model.Decision, error) {
	if s, ok := repeated(env); ok {
		return model.Decision{Block: []string{s}}, nil
	}
	return model.Decision{}, nil
}

func text(_ context.Context, _ model.Event, env model.HookEnv) (model.Decision, error) {
	if s, ok := repeated(env); ok {
		return model.Decision{Context: []string{s}}, nil
	}
	return model.Decision{}, nil
}

// SetupDetectors returns the setup detectors of the golden cases (the goldentest build of main
// registers them): test.missing (missing; options.root sets Result.Root, options.v the var "v"),
// test.present (not missing), test.error (fails) and test.slow (blocks past any deadline).
// test.a, test.b and test.opt are test.missing under the ids of the cases' items, since `buenzli setup
// decline` takes only an id that a detector is called like.
func SetupDetectors() map[string]setup.Detector {
	vars := func(p setup.Probe) map[string]string {
		if v, ok := p.Options.StringOK("v"); ok {
			return map[string]string{"v": v}
		}
		return nil
	}
	root := func(p setup.Probe) string {
		return p.Options.String("root", "")
	}
	missing := func(_ context.Context, p setup.Probe) (setup.Result, error) {
		return setup.Result{Missing: true, Root: root(p), Vars: vars(p)}, nil
	}
	return map[string]setup.Detector{
		"test.missing": missing, "test.a": missing, "test.b": missing, "test.opt": missing,
		"test.present": func(_ context.Context, p setup.Probe) (setup.Result, error) {
			return setup.Result{Root: root(p), Vars: vars(p)}, nil
		},
		"test.error": func(context.Context, setup.Probe) (setup.Result, error) {
			return setup.Result{}, errors.New("test.error asked to fail")
		},
		"test.slow": func(context.Context, setup.Probe) (setup.Result, error) {
			time.Sleep(time.Minute) // ignores the deadline on purpose: the hook must abandon it
			return setup.Result{Missing: true}, nil
		},
	}
}
