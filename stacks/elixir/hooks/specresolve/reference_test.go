package specresolve_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/setupcheck"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/specresolve"
)

// TestReferenceSpecPasses: core/templates/reference-spec.md passes `spec-check` and `--plan` with
// the Elixir resolver against testdata/reference/, the Elixir code tree it names, and equals its
// testdata copy byte for byte. It lives with the resolver: core never imports a stack, not even in a
// test (core/go/guards).
func TestReferenceSpecPasses(t *testing.T) {
	stacks.Register(specresolve.Detector, setupcheck.MixRoot)
	speccheck.RegisterResolver("elixir", specresolve.Detector, specresolve.New())
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "core", "templates", "reference-spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	copyOf, err := os.ReadFile(filepath.Join("testdata", "reference", "docs", "specs", "reference-spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(src, copyOf) {
		t.Fatal("core/templates/reference-spec.md differs from its testdata copy")
	}
	root, _ := filepath.Abs(filepath.Join("testdata", "reference"))
	var out, errb bytes.Buffer
	if code := speccheck.Main([]string{"--root", root, "docs/specs/reference-spec.md"}, &out, &errb); code != 0 || out.String() != "" {
		t.Fatalf("spec: exit %d\n%s%s", code, out.String(), errb.String())
	}
	out.Reset()
	if code := speccheck.Main([]string{"--root", root, "--plan", "docs/specs/reference-spec.md"}, &out, &errb); code != 0 || out.String() != "" {
		t.Fatalf("plan: exit %d\n%s%s", code, out.String(), errb.String())
	}
}
