package staticcheckcommit

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

const toolDirective = "module x\n\ngo 1.24\n\ntool honnef.co/go/tools/cmd/staticcheck\n"

// tooOldJSON is what a staticcheck built with an older Go prints on stdout (stderr stays empty).
const tooOldJSON = `echo '{"code":"compile","severity":"error","location":{"file":"","line":0,"column":0},"message":"internal error in importing \"internal/cpu\" (cannot decode \"internal/cpu\", export data version 5 is greater than maximum supported version 2)"}'
exit 1
`

func toolProbe(root string) setup.Probe {
	return setup.Probe{Harness: model.Claude, Start: root, Top: root, ItemID: "go.staticcheck_tool",
		Options: model.NewOptions(map[string]any{"version": "v0.8.2"})}
}

func TestDetectTool(t *testing.T) {
	unixOnly(t)
	for _, tc := range []struct {
		name   string
		tools  map[string]string
		tree   map[string]string
		module string // relative; "" = present
		reason string
	}{
		{"no tool", nil, map[string]string{"go.mod": "module x\n"}, ".", reasonNoTool},
		{"too old, JSON on stdout", map[string]string{"staticcheck": tooOldJSON}, map[string]string{"go.mod": "module x\n"}, ".", reasonTooOld},
		{"too old, stderr", map[string]string{"staticcheck": "echo 'unsupported version 3 for export data' >&2\nexit 1\n"}, map[string]string{"go.mod": "module x\n"}, ".", reasonTooOld},
		{"working staticcheck on PATH", map[string]string{"staticcheck": "exit 0\n"}, map[string]string{"go.mod": "module x\n"}, "", ""},
		{"findings still mean it works", map[string]string{"staticcheck": `echo '{"code":"SA4006","location":{"file":"/x.go","line":3},"message":"m"}'` + "\nexit 1\n"}, map[string]string{"go.mod": "module x\n"}, "", ""},
		{"tool directive", map[string]string{"go": "exit 0\n"}, map[string]string{"go.mod": toolDirective}, "", ""},
		{"nested module without the directive", map[string]string{"go": "exit 0\n"}, map[string]string{"go.mod": toolDirective, "svc/go.mod": "module y\n"}, "svc", reasonNoTool},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin(t, tc.tools)
			root := repo(t, tc.tree)
			res, err := detectTool(t.Context(), toolProbe(root))
			want := setup.Result{}
			if tc.module != "" {
				mod := filepath.Join(root, tc.module)
				rebuild := ""
				if tc.reason == reasonTooOld {
					rebuild = "; or, to leave go.mod as it is, rebuild the staticcheck on PATH with the installed Go: go install honnef.co/go/tools/cmd/staticcheck@v0.8.2"
				}
				want = setup.Result{Missing: true, Root: mod, Vars: map[string]string{"module": mod, "reason": tc.reason, "version": "v0.8.2", "rebuild": rebuild}}
			}
			if err != nil || !cmp.Equal(res, want) {
				t.Errorf("detectTool(%s) = %+v, %v; want %+v", tc.name, res, err, want)
			}
		})
	}
}

func TestDetectToolFailsOpen(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": "echo 'something else broke' >&2\nexit 3\n"})
	root := repo(t, map[string]string{"go.mod": "module x\n"})
	if res, err := detectTool(t.Context(), toolProbe(root)); err == nil {
		t.Errorf("detectTool(failing staticcheck) = %+v, nil; want an error (item skipped)", res)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if res, err := detectTool(ctx, toolProbe(root)); err == nil {
		t.Errorf("detectTool(cancelled) = %+v, nil; want an error", res)
	}
}

func TestDetectorsRegistered(t *testing.T) {
	if d := Detectors(); len(d) != 1 || d["go.staticcheck_tool"] == nil {
		t.Errorf("Detectors() = %v, want go.staticcheck_tool alone", d)
	}
}
