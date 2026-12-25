package refresh

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

func TestUpgradingSections(t *testing.T) {
	parse := func(s string) versions.V {
		t.Helper()
		v, err := versions.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	const log = "# Changelog\r\n\r\n" +
		"## v0.9.0\n\n### Upgrading from 0.8.0\nnewer than the target\n\n" +
		"## v0.8.0 (unreleased)\n\n### Upgrading from 0.7.0\n\n```\n## v0.7.5\n### core\n```\nstill 0.8.0\x1b[31m\ta\r\n\n### core\n- not this\n\n" +
		"## v0.8.0-rc.1\n\n### Upgrading from 0.7.0\npre-release\n\n" +
		"## v0.7.1\n\n### core\n- no upgrading section\n\n" +
		"## v0.7.0 (2026-01-01)\n\n### Upgrading from 0.6.0\nthe old pin\n\n" +
		"## v0.6.5\n\n### Upgrading from 0.6.0\nolder\n\n" +
		"## not a version\n### Upgrading from x\nnone\n"
	got := upgrading([]byte(log), parse("v0.6.5"), parse("v0.8.0"))
	want := []string{
		"## v0.7.0 (2026-01-01)\n### Upgrading from 0.6.0\nthe old pin",
		"## v0.8.0 (unreleased)\n### Upgrading from 0.7.0\n\n```\n## v0.7.5\n### core\n```\nstill 0.8.0[31m\ta",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("upgrading (-want +got):\n%s", diff)
	}
	if got := upgrading([]byte(log), parse("v0.8.0"), parse("v0.8.0")); len(got) != 0 {
		t.Errorf("upgrading from the target = %q, want none", got)
	}
	// two sections of one release are one entry
	two := "## v0.8.0\n### Upgrading from 0.7.0\na\n### Upgrading from 0.6.0\nb\n"
	if diff := cmp.Diff([]string{"## v0.8.0\n### Upgrading from 0.7.0\na\n### Upgrading from 0.6.0\nb"}, upgrading([]byte(two), parse("v0.7.0"), parse("v0.8.0"))); diff != "" {
		t.Errorf("two sections (-want +got):\n%s", diff)
	}
}
