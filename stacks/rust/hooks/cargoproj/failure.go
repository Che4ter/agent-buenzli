package cargoproj

import (
	"errors"
	"os/exec"

	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
)

// Failure is why a cargo call gave no answer, as the reason and the detail of NoticeKey and Notice,
// from what Run or ReadMetadata returned: err, or with a nil err or ErrMetadata the stderr of out.
// The errors of a ctx that ended are for the caller to tell apart first. root is the workspace
// folder and manifest the Cargo.toml of the package the call was about.
func Failure(out toolrun.Output, err error, root, manifest string) (r Reason, detail string) {
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return CargoMissing, ""
	case err != nil && !errors.Is(err, ErrMetadata):
		return Unknown, err.Error()
	}
	r, line := Classify(string(out.Stderr))
	switch r {
	case Unknown:
		return r, line
	case NotAMember:
		return r, RelativeTo(root, manifest)
	}
	return r, ""
}

// RelativeTo is path seen from the folder root, with "/"; path itself when it is not below root.
func RelativeTo(root, path string) string {
	if rel, ok := project.Rel(root, path); ok {
		return rel
	}
	return path
}
