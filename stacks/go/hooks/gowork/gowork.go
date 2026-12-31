// Package gowork tells the Go hooks whether the go.work in effect lists the module they check. The
// go command refuses to load a package of a module that the workspace does not list, so a hook runs
// its tools in such a module with Off.
package gowork

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
)

// Off is the environment entry that makes the go command ignore every go.work.
const Off = "GOWORK=off"

const (
	// askLimit bounds one `go env GOWORK` (unit: time.Duration).
	askLimit = 5 * time.Second
	// outputCap bounds what is kept of the child's stdout and stderr each (unit: bytes).
	outputCap = 64 << 10
	// workCap bounds the read of go.work (unit: bytes).
	workCap = 1 << 20
)

// errSyntax is a go.work whose use directives cannot be read.
var errSyntax = errors.New("go.work: syntax error")

// Excludes reports whether the go.work in effect in modRoot does not list that module: the caller
// then adds Off to the environment of its tools. env is the full environment of those tools. It
// runs `go env GOWORK` in modRoot, for at most 5 s and never longer than ctx. No go.work and
// GOWORK=off are false, nil; an error means that the answer is not known (it wraps
// exec.ErrNotFound without a go binary and the context error when the time ran out).
func Excludes(ctx context.Context, modRoot string, env []string) (bool, error) {
	return excludes(ctx, modRoot, env, askLimit)
}

func excludes(ctx context.Context, modRoot string, env []string, limit time.Duration) (bool, error) {
	work, err := workFile(ctx, modRoot, env, limit)
	if err != nil || work == "" {
		return false, err
	}
	text, err := fileio.Read(work, workCap)
	if err != nil {
		return false, fmt.Errorf("read go.work: %w", err)
	}
	dirs, err := uses(string(text))
	if err != nil {
		return false, err
	}
	in, err := listed(filepath.Dir(work), dirs, modRoot)
	return err == nil && !in, err
}

// workFile is the path of the go.work in effect in modRoot, "" when there is none.
func workFile(ctx context.Context, modRoot string, env []string, limit time.Duration) (string, error) {
	res, err := gotool.Run(ctx, toolrun.Call{Dir: modRoot, Env: env, Name: "go", Args: []string{"env", "GOWORK"}, MaxOut: outputCap, Limit: limit})
	if err == nil && res.Code != 0 {
		err = errors.New(res.Status)
	}
	if err != nil {
		return "", fmt.Errorf("go env GOWORK: %w: %s", err, gotool.FirstLine(res.Stderr))
	}
	path := strings.TrimRight(res.Stdout, "\r\n")
	if path == "off" {
		return "", nil
	}
	return path, nil
}

// listed reports whether one of the use paths dirs of the go.work in workDir names the module at
// modRoot. It compares as the go command does: the path as written below the go.work against the
// module's real folder, so a use of a symbolic link to the module does not list it, nor does an
// absolute path that is not clean (on Windows also one with "/").
func listed(workDir string, dirs []string, modRoot string) (bool, error) {
	mod, err := filepath.EvalSymlinks(modRoot)
	if err != nil {
		return false, fmt.Errorf("resolve the module folder: %w", err)
	}
	base, err := filepath.EvalSymlinks(workDir)
	if err != nil {
		return false, fmt.Errorf("resolve the go.work folder: %w", err)
	}
	return slices.ContainsFunc(dirs, func(d string) bool {
		if !filepath.IsAbs(d) {
			d = filepath.Join(base, d)
		}
		return d == mod
	}), nil
}

// uses is the paths of the use directives of a go.work, single lines and blocks
// (https://go.dev/ref/mod#go-work-file). Other directives are skipped unread; a use directive or a
// block that the go command would refuse is an error.
func uses(text string) ([]string, error) {
	var out []string
	block := "" // the keyword of the block the line is in
	for i, line := range strings.Split(text, "\n") {
		toks, err := tokens(line)
		if err != nil {
			return nil, fmt.Errorf("%w in line %d: %v", errSyntax, i+1, err)
		}
		var args []token
		switch {
		case len(toks) == 0:
			continue
		case block != "" && toks[0].is(")"):
			block = ""
			continue
		case block != "":
			args = toks
		case len(toks) > 1 && toks[len(toks)-1].is("("):
			block = toks[0].text
			continue
		default:
			args = toks[1:]
		}
		if block != "use" && (block != "" || !toks[0].is("use")) {
			continue
		}
		if len(args) != 1 || args[0].punct {
			return nil, fmt.Errorf("%w in line %d: want use <folder>", errSyntax, i+1)
		}
		out = append(out, args[0].text)
	}
	if block != "" {
		return nil, fmt.Errorf("%w: a block is not closed", errSyntax)
	}
	return out, nil
}

// token is a word, a quoted string (text without its quotes) or a parenthesis of a go.work line.
type token struct {
	text          string
	quoted, punct bool
}

// is reports whether t is the unquoted text s.
func (t token) is(s string) bool { return !t.quoted && t.text == s }

// tokens is the tokens of one line, without its comment.
func tokens(line string) ([]token, error) {
	var out []token
	for {
		line = strings.TrimLeftFunc(line, unicode.IsSpace)
		switch {
		case line == "" || strings.HasPrefix(line, "//"):
			return out, nil
		case line[0] == '(' || line[0] == ')':
			out = append(out, token{text: line[:1], punct: true})
			line = line[1:]
		case line[0] == '"':
			q, err := strconv.QuotedPrefix(line)
			if err != nil {
				return nil, errors.New("a quoted string is not valid")
			}
			s, err := strconv.Unquote(q)
			if err != nil {
				return nil, errors.New("a quoted string is not valid")
			}
			out = append(out, token{text: s, quoted: true})
			line = line[len(q):]
		default:
			end := strings.IndexFunc(line, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("()[]{},", r) })
			if end < 0 {
				end = len(line)
			}
			if c := strings.Index(line[:end], "//"); c >= 0 {
				end = c
			}
			word := line[:end]
			if word == "" || strings.ContainsAny(word, "\"'`") {
				return nil, errors.New("a character needs a quoted string")
			}
			out = append(out, token{text: word})
			line = line[end:]
		}
	}
}
