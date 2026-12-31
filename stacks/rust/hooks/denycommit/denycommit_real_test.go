package denycommit

import (
	"encoding/json"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/internal/rusttest"
)

// crate is a manifest with a license ("" for none) and dependencies in the folders beside it.
func crate(name, version, license string, dependencies ...string) string {
	text := "[package]\nname = \"" + name + "\"\nversion = \"" + version + "\"\nedition = \"2021\"\n"
	if license != "" {
		text += "license = \"" + license + "\"\n"
	}
	text += "\n[dependencies]\n"
	for _, d := range dependencies {
		text += d + " = { path = \"../" + d + "\", version = \"1\" }\n"
	}
	return text
}

// TestRealDeny runs the hook with the installed cargo-deny on crates of the test, without a network.
func TestRealDeny(t *testing.T) {
	rusttest.NeedTools(t, "cargo", "cargo-deny")
	root := repo(t, map[string]string{
		"Cargo.toml":      "[workspace]\nmembers = [\"app\", \"mid\"]\nexclude = [\"evil\", \"odd\"]\nresolver = \"2\"\n",
		"deny.toml":       "[bans]\ndeny = [{ crate = \"evil\", reason = \"not maintained\" }]\n[licenses]\nallow = [\"MIT\"]\n",
		"app/Cargo.toml":  crate("app", "1.0.0", "MIT", "mid"),
		"app/src/lib.rs":  "",
		"mid/Cargo.toml":  crate("mid", "1.0.0", "MIT"),
		"mid/src/lib.rs":  "",
		"evil/Cargo.toml": crate("evil", "1.0.0", "MIT"),
		"evil/src/lib.rs": "",
		"odd/Cargo.toml":  crate("odd", "1.0.0", "WTFPL"),
		"odd/src/lib.rs":  "",
	})
	env := model.HookEnv{DataDir: t.TempDir(), Options: model.NewOptions(map[string]any{"budget_ms": json.Number("60000")})}
	commit := func(t *testing.T) []string {
		t.Helper()
		ev := model.Event{Kind: model.PreShell, Cwd: root, Root: root, SessionID: "s", Command: "git commit -m x"}
		d, err := Handler()(t.Context(), ev, env)
		if err != nil {
			t.Fatal(err)
		}
		return d.Context
	}
	lock := func(t *testing.T) {
		t.Helper()
		out, err := cargoproj.Seams{}.Runner()(t.Context(), toolrun.Call{Dir: root, Name: "cargo", Args: []string{"generate-lockfile", "--offline"}})
		if err != nil || out.Code != 0 {
			t.Fatalf("cargo generate-lockfile: %v\n%s", err, out.Stderr)
		}
	}
	// The steps build on each other: one repository and one session.
	write(t, root, "mid/Cargo.toml", crate("mid", "1.0.0", "MIT", "evil", "odd"))
	want(t, commit(t), skipLine("Cargo.lock is missing", "Run cargo generate-lockfile"))

	lock(t)
	want(t, commit(t), header,
		"- banned: crate 'evil = 1.0.0' is explicitly banned (reason: not maintained), through app > mid",
		"- rejected: odd 1.0.0: failed to satisfy license requirements (WTFPL: license is not explicitly allowed), through app > mid")

	write(t, root, "mid/Cargo.toml", crate("mid", "1.0.0", "MIT", "odd"))
	lock(t)
	want(t, commit(t), "cargo deny: 1 error told before is still open in the workspace.")

	write(t, root, "mid/Cargo.toml", crate("mid", "1.0.0", "MIT", "evil", "odd"))
	want(t, commit(t), skipLine("Cargo.lock does not match the manifests", "Run cargo check and commit Cargo.lock"))
	lock(t)

	write(t, root, "deny.toml", "[licenses]\nallow = [\"MIT\", \"WTFPL\"]\n")
	want(t, commit(t))

	const see = "Run the command there to see the whole error"
	write(t, root, "deny.toml", "[licenses]\nallow = [\"MIIT\", \"MIT\"]\n")
	want(t, commit(t), skipLine("cargo deny: deny.toml:2: \"MIIT\": unknown term", see))
	write(t, root, "deny.toml", "[licenses]\nallow = [\"MIT\", \"APACHE2\"]\n")
	want(t, commit(t), skipLine("cargo deny: deny.toml:2: \"APACHE2\": unknown term", see))
	write(t, root, "deny.toml", "[licenses\n")
	if got := commit(t); len(got) != 1 {
		t.Errorf("a broken deny.toml: %q, want one line that says so", got)
	}

	rusttest.PathWithout(t)
	want(t, commit(t), skipLine("cargo-deny is not installed", "Run cargo install --locked cargo-deny, or put its release binary on PATH"))
}
