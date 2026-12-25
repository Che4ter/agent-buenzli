package staticcheckcommit

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/golayout"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
)

// The {reason} values of the item go.staticcheck_tool.
const (
	reasonNoTool = "no tool directive in go.mod and none on PATH"
	reasonTooOld = "the staticcheck on PATH is built with an older Go than the installed one"
)

// rebuildText is the var {rebuild} of the item go.staticcheck_tool for the reason reasonTooOld:
// the second fix, which rebuilds the PATH tool with the installed Go and leaves go.mod as it is.
// %s is the item's options.version.
const rebuildText = "; or, to leave go.mod as it is, rebuild the staticcheck on PATH with the installed Go: go install " + toolPath + "@%s"

// probeTimeout bounds the one probe run of a staticcheck on PATH (the setup check's detectors
// share a deadline of a few seconds).
const probeTimeout = 4 * time.Second

// probePattern is the package the probe checks: a small standard-library package, so the run
// reads the export data of the installed Go, where a staticcheck built with an older Go fails.
const probePattern = "errors"

// Detectors are the setup detectors of the hook's item, by `detect` name (setup.Options.Detectors).
func Detectors() map[string]setup.Detector {
	return map[string]setup.Detector{
		"go.staticcheck_tool": detectTool,
	}
}

// detectTool is the item go.staticcheck_tool: a module root for which the commit check finds no
// working staticcheck (ResolveTool finds none, or the staticcheck on PATH is built with an older
// Go: one probe run on probePattern, classified as the hook classifies its runs, shared by the
// run's detectors per binary). `go tool staticcheck` is never run: go builds it with the installed
// toolchain. The var version is the item's options.version; the var rebuild is the second fix for a
// too-old PATH tool (rebuildText), empty for the other reason. A probe that fails otherwise or runs
// out of time is an error (the item is skipped), never "missing".
func detectTool(ctx context.Context, p setup.Probe) (setup.Result, error) {
	version := p.Options.String("version", "")
	return golayout.EachModule(ctx, p, func(mod string) (map[string]string, bool, error) {
		argv, source, err := ResolveTool(ctx, mod)
		switch {
		case errors.Is(err, ErrNoTool):
			return map[string]string{"reason": reasonNoTool, "version": version, "rebuild": ""}, true, nil
		case err != nil:
			return nil, false, err
		case source == SourceGoTool:
			return nil, false, nil
		}
		_, err = p.Memo("go.staticcheck_probe\x00"+argv[0], func() (any, error) {
			pctx, cancel := context.WithTimeout(ctx, probeTimeout)
			defer cancel()
			_, err := runStaticcheck(pctx, mod, gotool.Env(), argv, []string{probePattern})
			return nil, err
		})
		switch {
		case errors.Is(err, ErrToolTooOld):
			return map[string]string{"reason": reasonTooOld, "version": version, "rebuild": fmt.Sprintf(rebuildText, version)}, true, nil
		case err != nil:
			return nil, false, err
		}
		return nil, false, nil
	})
}
