package fetchrules

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/elixirlist"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/rulerequest"
)

// convert is --convert: it brings a buenzli.toml written before version 0.15, with the list of the
// Elixir files or without it, to the form of this one and prints what it kept. It writes no rule
// file.
func convert(ctx context.Context, root, request string, stdout, stderr io.Writer) error {
	cfg, err := elixirlist.Load(root)
	if err != nil {
		return err
	}
	req, err := rulerequest.Read(request)
	if err != nil {
		return err
	}
	file := filepath.Join(root, projconfig.Name)
	info, err := os.Lstat(file)
	if err != nil {
		return osCallFailed(file, "", err)
	}
	if !info.Mode().IsRegular() {
		return errf("%s is not a regular file; convert the file it stands for", projconfig.Name)
	}
	before, err := fileio.Read(file, projconfig.MaxBytes)
	if err != nil {
		return osCallFailed(file, "", err)
	}
	playbook, sha, err := locate(ctx, root, cfg.Config, req, stderr)
	if err != nil {
		return err
	}
	after, report, err := elixirlist.Convert(string(before), cfg, elixirlist.Project{
		Root: root, Rules: outDir, Files: projectFiles(ctx, root), Request: req,
		HandWritten: func(name string) bool { return handWritten(filepath.Join(root, outDir, name)) },
		Plan: func(cfg *projconfig.Config) ([]elixirlist.Planned, error) {
			return job{root: root, cfg: cfg, req: req, playbook: playbook, sha: sha}.sources()
		},
	})
	if err != nil {
		return err
	}
	if now, err := fileio.Read(file, projconfig.MaxBytes); err != nil || !bytes.Equal(now, before) {
		return errf("%s changed while it was converted, nothing is written; run it again", projconfig.Name)
	}
	if after != string(before) {
		if err := writeFile(file, after); err != nil {
			return err
		}
	}
	for _, line := range report {
		fmt.Fprintln(stdout, line)
	}
	return nil
}

// handWritten reports whether the generator would refuse to write over path as over a file of the
// project's own. A file it cannot read is left to the generator, which tells why.
func handWritten(path string) bool {
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
		return false
	}
	gen, err := generatorOf(path)
	if err != nil || gen != "" {
		return false
	}
	lossy, err := lossyHeaderOf(path)
	return err == nil && lossy == "" && !olderGenerator(path)
}

// sources is the plan of j without the texts.
func (j job) sources() ([]elixirlist.Planned, error) {
	files, _, err := j.plan()
	if err != nil {
		return nil, err
	}
	texts, err := j.newTexts()
	if err != nil {
		return nil, err
	}
	planned := make([]elixirlist.Planned, 0, len(files))
	for _, f := range files {
		p := elixirlist.Planned{Name: f.name, Globs: f.paths, Playbook: f.playbook}
		if f.isElixir() {
			p.Sources = append(p.Sources, j.cfg.Overrides[f.name].Upstream...)
			p.Overlay = texts.overlay(f.name)
		}
		if f.rel != "" {
			p.Sources = append(p.Sources, f.rel)
		}
		planned = append(planned, p)
	}
	return planned, nil
}

// projectFiles are the files of the project that are tracked, or new and not ignored; nil outside
// Git and on any git failure.
func projectFiles(ctx context.Context, root string) []string {
	out, _, code, err := gitrun.Run(ctx, root, []string{"ls-files", "-z", "--cached", "--others", "--exclude-standard"}, projectFilesTimeout, false)
	if err != nil || code != 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}
