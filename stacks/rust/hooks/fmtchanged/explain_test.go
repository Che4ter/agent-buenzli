package fmtchanged

import (
	"os"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
)

func TestFmtExplain(t *testing.T) {
	logs := logLines(t)
	root := tree(t, map[string]string{
		"Cargo.toml": manifest, "src/a.rs": source, "target/x.rs": source,
		"b/Cargo.toml": "[package]\nedition.workspace = true\n", "b/src/b.rs": source,
	})
	data := t.TempDir()
	rep := explain.New()
	f := &fake{}
	got := handle(t, f, edit(root, "let c=2;", "src/a.rs", "target/x.rs", "b/src/b.rs"), model.HookEnv{DataDir: data, Explain: rep})
	if len(got) != 0 || len(f.calls) != 0 {
		t.Errorf("explain handle = %q, calls %v; want an empty decision and no process", got, f.names())
	}
	text := rep.String()
	for _, want := range []string{"budget: 10s", "file: src/a.rs", "edition: 2021", "file: src/a.rs, 1 changed line",
		"would run: rustfmt --check --color never --edition 2021 --config print_misformatted_file_names=false, in ", "skipped, build folder", "file: b/src/b.rs",
		"edition: inherited from the workspace", "cargo metadata", "each once per agent of a session"} {
		if !strings.Contains(text, want) {
			t.Errorf("explain report lacks %q:\n%s", want, text)
		}
	}
	if entries, _ := os.ReadDir(data); len(entries) != 0 {
		t.Errorf("explain wrote %v into the data folder", entries)
	}
	if recs := logs(); len(recs) != 0 {
		t.Errorf("explain logged %v", recs)
	}
}

func TestFmtExplainNoChangedLine(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source})
	rep := explain.New()
	handle(t, &fake{}, edit(root, "", "src/a.rs"), model.HookEnv{Explain: rep})
	if text := rep.String(); !strings.Contains(text, "decision: skip, no changed lines") || strings.Contains(text, "would run") {
		t.Errorf("explain report = %s, want the skip alone", text)
	}
}
