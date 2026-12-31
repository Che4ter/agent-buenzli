package refresh

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// rulesMover moves the `ref` of a buenzli.toml.
type rulesMover struct {
	rules fetchrules.Options
}

// Pin implements Mover. A project whose config has no `ref` is one whose stack pins the playbook
// elsewhere.
func (r rulesMover) Pin(root, to string) (string, bool, error) {
	path := filepath.Join(root, projconfig.Name)
	info, err := os.Lstat(path)
	if fileio.IsNotExist(err, path) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read the pin: %w", err)
	}
	if !info.Mode().IsRegular() { // a link could lead to the user's working tree
		return "", false, &Refused{Reason: projconfig.Name + " is not a regular file in HEAD", Steps: refSteps(to)}
	}
	cfg, err := projconfig.Load(root)
	if err != nil {
		return "", false, fmt.Errorf("read the pin: %w", err)
	}
	if cfg.Ref == "" {
		return "", false, nil
	}
	if _, err := versions.Parse(cfg.Ref); err != nil {
		return "", false, &Refused{
			Reason: fmt.Sprintf("%s pins the commit or branch %q, not a release", projconfig.Name, cfg.Ref),
			Steps:  refSteps(to),
		}
	}
	if cfg.Ref != to { // a `ref` that Move could not edit is refused before anything is made
		data, err := fileio.Read(path, fetchrules.MaxReadBytes)
		if err != nil {
			return "", false, fmt.Errorf("read the pin: %w", err)
		}
		if _, err := replaceRef(data, to); err != nil {
			return "", false, err
		}
	}
	return cfg.Ref, true, nil
}

// Move implements Mover.
func (r rulesMover) Move(ctx context.Context, m Move, stderr io.Writer) (Moved, error) {
	var out Moved
	req := fetchrules.WriteRequest{Root: m.Root, RepoBase: m.UserRoot}
	switch changed, err := r.rules.Drift(ctx, req, io.Discard); { // Write says the same warnings again
	case err != nil:
		out.Notes = append(out.Notes, Note{Text: "Whether rules were changed by hand is not known", Err: err})
	case len(changed) > 0:
		out.Notes = append(out.Notes, Note{Text: "Changed by hand, now rewritten (read them in the diff): " + strings.Join(changed, ", ")})
	}
	config := filepath.Join(m.Root, projconfig.Name)
	data, err := fileio.Read(config, fetchrules.MaxReadBytes)
	if err != nil {
		return Moved{}, fmt.Errorf("move the pin: %w", err)
	}
	if data, err = replaceRef(data, m.New); err != nil {
		return Moved{}, err
	}
	if err := os.WriteFile(config, data, 0o600); err != nil { // the file exists, so it keeps its mode
		return Moved{}, fmt.Errorf("move the pin: %w", err)
	}
	written, err := r.rules.Write(ctx, req, stderr)
	if err != nil {
		return Moved{}, fmt.Errorf("write the rules of %s: %w", m.New, err)
	}
	if link := linkedFolder(m.Root, written); link != "" {
		return Moved{}, &Refused{
			Reason: link + " is a link in HEAD, and Git commits no file through a link",
			Steps:  append(refSteps(m.New)[:2], fmt.Sprintf("commit %s and the folder that %s links to", projconfig.Name, link)),
		}
	}
	out.Paths = append(written, projconfig.Name)
	cfg, err := projconfig.Load(m.Root)
	if err != nil {
		return Moved{}, fmt.Errorf("read the moved pin: %w", err)
	}
	out.Changelog, err = fetchrules.Changelog(ctx, fetchrules.SourceRequest{Root: m.UserRoot, Repo: cfg.Repo, Ref: m.New}, stderr)
	if err != nil {
		out.Notes = append(out.Notes, Note{Text: "The upgrading sections could not be read", Err: err})
	}
	return out, nil
}

// linkedFolder returns the folder of one of files that is a link, "" when there is none; both are
// slash-separated and relative to root.
func linkedFolder(root string, files []string) string {
	for _, file := range files {
		for dir := path.Dir(file); dir != "."; dir = path.Dir(dir) {
			info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(dir)))
			if err == nil && info.Mode()&os.ModeSymlink != 0 {
				return dir
			}
		}
	}
	return ""
}
