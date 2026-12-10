package docs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestInventoryJSONShape(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Main([]string{"inventory", "--root", "testdata/own-register", "--json"}, &out, &errOut, 200, 1<<20); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &top); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range top {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	want := []string{"capabilities", "docs", "not_touched", "owner_list", "records", "root", "skipped", "spec_folders", "style"}
	if !slices.Equal(keys, want) {
		t.Errorf("keys %v, want %v", keys, want)
	}
	var rec []map[string]any
	if err := json.Unmarshal(top["records"], &rec); err != nil || len(rec) == 0 {
		t.Fatalf("records %s: %v", top["records"], err)
	}
	if _, ok := rec[0]["mapped_status"]; !ok {
		t.Errorf("record keys %v lack mapped_status", rec[0])
	}
	// Empty lists are [] not null, so the skill reads every key the same way.
	out.Reset()
	Main([]string{"inventory", "--root", "testdata/empty", "--json"}, &out, &errOut, 200, 1<<20)
	if strings.Contains(out.String(), "null") {
		t.Errorf("null in %s", out.String())
	}
}

func TestInventoryText(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Main([]string{"inventory", "--root=testdata/own-register"}, &out, &errOut, 200, 1<<20); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	for _, want := range []string{
		"style: own",
		"decision_log    equivalent",
		"docs/decisions/DR0001-queue-for-jobs.md [decided] -> docs/decisions/0001-queue-for-jobs.md",
		fmt.Sprintf("DR0006 -> ADR-%04d: parked -> proposed  (owner)", 6),
		"owner list (1):",
		"skipped (0):",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("text lacks %q:\n%s", want, out.String())
		}
	}
}

func TestInventoryUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"frobnicate"}, {"inventory", "--bogus"}, {"inventory", "--root"}, {"inventory", "--root", "testdata/no-such-folder"}} {
		var out, errOut bytes.Buffer
		if code := Main(args, &out, &errOut, 200, 1<<20); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	var out, errOut bytes.Buffer
	if code := Main([]string{"inventory", "--help"}, &out, &errOut, 200, 1<<20); code != 0 || !strings.Contains(out.String(), "usage: buenzli docs inventory") {
		t.Errorf("--help: exit %d, %q", code, out.String())
	}
}

func TestRecordDestinationPadsTo4Digits(t *testing.T) {
	cases := []struct{ in, dest, id string }{
		{"docs/adr/001-queue.md", "docs/decisions/0001-queue.md", adr(1)},
		{"adr/0042-x.md", "docs/decisions/0042-x.md", adr(42)},
		{"docs/decisions/DR0007-x.md", "docs/decisions/0007-x.md", adr(7)},
		{"docs/decisions/" + dr(112) + "-x.md", "docs/decisions/0112-x.md", adr(112)},
	}
	for _, c := range cases {
		if d, id := recordDestination(c.in); d != c.dest || id != c.id {
			t.Errorf("recordDestination(%q) = %q, %q; want %q, %q", c.in, d, id, c.dest, c.id)
		}
	}
}

func TestInventoryRecordsOutsideDocsAndShortNumbers(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/adr/001-queue.md", "# Queue\n\n- **Status:** accepted\n")
	put(t, root, "docs/adr/002-search.md", "# Search\n\n- **Status:** superseded by "+adr(1)+"\n")
	put(t, root, "docs/adr/003-region.md", "# Region\n\n- **Status:** superseded by "+adr(9)+"\n")
	inv, err := Scan(context.Background(), root, 200, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	dests := map[string]string{}
	for _, d := range inv.Docs {
		dests[d.Path] = d.Destination
	}
	if dests["docs/adr/001-queue.md"] != "docs/decisions/0001-queue.md" {
		t.Errorf("destinations %v", dests)
	}
	var st []string
	for _, r := range inv.Records {
		st = append(st, r.MappedStatus)
	}
	want := []string{"accepted", "superseded by " + adr(1), "proposed"}
	if !slices.Equal(st, want) {
		t.Errorf("mapped %v, want %v", st, want)
	}
	if len(inv.OwnerList) != 1 || !strings.Contains(inv.OwnerList[0], "003-region.md") {
		t.Errorf("owner list %v", inv.OwnerList)
	}
}

// A five-digit name is not a record name: Scan lists it as a doc and never maps it.
func TestScanRejectsFiveDigitRecordName(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/adr/0001-queue.md", "# Queue\n\n- **Status:** accepted\n")
	put(t, root, "docs/adr/12345-x.md", "# X\n\n- **Status:** accepted\n")
	inv, err := Scan(context.Background(), root, 200, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.Records) != 1 || inv.Records[0].Path != "docs/adr/0001-queue.md" {
		t.Errorf("records %+v, want only docs/adr/0001-queue.md", inv.Records)
	}
	for _, d := range inv.Docs {
		if d.Path == "docs/adr/12345-x.md" && d.Destination != d.Path {
			t.Errorf("five-digit name gets destination %q", d.Destination)
		}
	}
}

// TestInventoryDeadlineIsExitTwo: a scan that runs out of time prints the partial inventory and
// exits 2 with the cause on stderr (GO-17: it exited 0, and the docs-migrate skill planned from an
// inventory that looked complete).
func TestInventoryDeadlineIsExitTwo(t *testing.T) {
	old := scanTimeout
	// An expired deadline, not time.Nanosecond: a 1 ns timer can fire after a short scan on a coarse clock (Windows).
	scanTimeout = -time.Second
	defer func() { scanTimeout = old }()
	var out, errOut bytes.Buffer
	code := Main([]string{"inventory", "--root", "testdata/own-register", "--json"}, &out, &errOut, 200, 1<<20)
	if code != 2 || !strings.Contains(errOut.String(), "the inventory is incomplete: context deadline exceeded") {
		t.Fatalf("code %d, stderr %q", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"skipped"`) || !strings.Contains(out.String(), "the rest: context deadline exceeded") {
		t.Fatalf("the partial inventory is printed: %s", out.String())
	}
}
