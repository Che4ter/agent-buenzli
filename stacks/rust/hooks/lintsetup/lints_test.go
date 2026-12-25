package lintsetup

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

const (
	inherit = pkgManifest + "[lints]\nworkspace = true\n"
	own     = pkgManifest + "[lints.rust]\nunsafe_code = \"warn\"\n"
	wsTable = wsManifest + "[workspace.lints.rust]\nunsafe_code = \"forbid\"\n"
)

func TestLintsTable(t *testing.T) {
	lib := [][]string{libTarget}
	ms := func(names ...string) []member {
		var out []member
		for _, n := range names {
			out = append(out, member{name: n, dir: n, tgts: lib})
		}
		return out
	}
	vars := func(table, libraries, members string) map[string]string {
		return map[string]string{"state": "missing", "table": table, "libraries": libraries, "members": members}
	}
	notInherited := func(members string) map[string]string {
		return map[string]string{"state": "not_inherited", "table": "none", "libraries": "none", "members": members}
	}
	for _, tc := range []struct {
		name    string
		files   map[string]string
		members []member
		want    map[string]string // nil: present
	}{
		{"no table", map[string]string{"Cargo.toml": wsManifest, "a/Cargo.toml": pkgManifest, "b/Cargo.toml": pkgManifest}, ms("b", "a"), vars("library", "none", "a, b")},
		{"one member does not inherit", map[string]string{"Cargo.toml": wsTable, "a/Cargo.toml": inherit, "b/Cargo.toml": pkgManifest, "c/Cargo.toml": own}, ms("a", "b", "c"), notInherited("b")},
		{"all inherit", map[string]string{"Cargo.toml": wsTable, "a/Cargo.toml": inherit, "b/Cargo.toml": inherit}, ms("a", "b"), nil},
		{"own table beside a workspace table", map[string]string{"Cargo.toml": wsTable, "a/Cargo.toml": own}, ms("a"), nil},
		{"own tables only, one member without", map[string]string{"Cargo.toml": wsManifest, "a/Cargo.toml": own, "b/Cargo.toml": pkgManifest}, ms("a", "b"), nil},
		{"single package with a table", map[string]string{"Cargo.toml": own}, []member{{name: "p", tgts: lib}}, nil},
		{"single package with an empty table", map[string]string{"Cargo.toml": pkgManifest + "[lints]\n"}, []member{{name: "p", tgts: lib}}, nil},
		{"single package without", map[string]string{"Cargo.toml": pkgManifest}, []member{{name: "p", tgts: lib}}, vars("library", "none", "p")},
		{"root package outside its own workspace table", map[string]string{"Cargo.toml": pkgManifest + "[workspace.lints.clippy]\ntodo = \"warn\"\n"}, []member{{name: "p", tgts: lib}}, notInherited("p")},
		{"a virtual workspace without members", map[string]string{"Cargo.toml": wsManifest}, nil, nil},
		{"binary beside libraries", map[string]string{"Cargo.toml": wsManifest, "a/Cargo.toml": pkgManifest, "b/Cargo.toml": pkgManifest, "c/Cargo.toml": pkgManifest},
			[]member{
				{name: "c", dir: "c", tgts: [][]string{{"proc-macro", "src/lib.rs"}, {"test", "tests/t.rs"}, {"example", "examples/e.rs"}}},
				{name: "a", dir: "a", tgts: [][]string{binTarget, {"custom-build", "build.rs"}}},
				{name: "b", dir: "b", tgts: [][]string{{"rlib", "src/lib.rs"}, binTarget}},
			}, vars("binary", "b, c", "a, b, c")},
		{"a binary that is not the last package", map[string]string{"Cargo.toml": wsManifest, "a/Cargo.toml": pkgManifest, "b/Cargo.toml": pkgManifest},
			[]member{{name: "a", dir: "a", tgts: [][]string{binTarget}}, {name: "b", dir: "b", tgts: lib}}, vars("binary", "b", "a, b")},
		{"a binary that does not inherit", map[string]string{"Cargo.toml": wsTable, "a/Cargo.toml": pkgManifest},
			[]member{{name: "a", dir: "a", tgts: [][]string{binTarget, libTarget}}}, notInherited("a")},
		{"braces in names are doubled", map[string]string{"Cargo.toml": wsManifest, "a/Cargo.toml": pkgManifest},
			[]member{{name: "{a}", dir: "a", tgts: [][]string{binTarget, libTarget}}}, vars("binary", "{{a}}", "{{a}}")},
		{"a manifest over the size cap", map[string]string{"Cargo.toml": wsManifest, "a/Cargo.toml": pkgManifest + "#" + strings.Repeat("x", setup.MaxFileBytes)},
			ms("a"), nil},
		{"binary without a library", map[string]string{"Cargo.toml": pkgManifest}, []member{{name: "p", tgts: [][]string{binTarget}}}, vars("binary", "none", "p")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := gitRepo(t, tc.files)
			d := detectors{run: (&fakeCargo{version: "1.100.0", members: map[string][]member{root: tc.members}}).run}
			res, err := d.lintsTable(t.Context(), probe(root))
			want := setup.Result{}
			if tc.want != nil {
				tc.want["workspace"] = root
				want = setup.Result{Missing: true, Root: root, Vars: tc.want}
			}
			if err != nil || !cmp.Equal(res, want) {
				t.Errorf("lintsTable(%v) = %+v, %v; want %+v", tc.files, res, err, want)
			}
		})
	}
	for _, tc := range []struct {
		n    int
		want string
	}{{5, "m0, m1, m2, m3, m4"}, {7, "m0, m1, m2, m3, m4 and 2 more"}} {
		t.Run(fmt.Sprintf("%d members", tc.n), func(t *testing.T) {
			files := map[string]string{"Cargo.toml": wsManifest}
			var names []string
			for i := range tc.n {
				n := fmt.Sprintf("m%d", i)
				files[n+"/Cargo.toml"] = pkgManifest
				names = append(names, n)
			}
			slices.Reverse(names)
			root := gitRepo(t, files)
			d := detectors{run: (&fakeCargo{version: "1.100.0", members: map[string][]member{root: ms(names...)}}).run}
			res, err := d.lintsTable(t.Context(), probe(root))
			if err != nil || res.Vars["members"] != tc.want {
				t.Errorf("members = %q, %v; want %q", res.Vars["members"], err, tc.want)
			}
		})
	}
	t.Run("braces in a path are doubled", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"{x}/Cargo.toml": pkgManifest, "{x}/src/lib.rs": ""})
		ws := filepath.Join(root, "{x}")
		d := detectors{run: (&fakeCargo{version: "1.100.0", members: map[string][]member{ws: {{name: "p", tgts: [][]string{libTarget, binTarget}}}}}).run}
		res, err := d.lintsTable(t.Context(), probe(root))
		if err != nil || res.Root != ws || res.Vars["workspace"] != filepath.Join(root, "{{x}}") {
			t.Errorf("lintsTable = %+v, %v; want Root %s and doubled braces in the var", res, err, ws)
		}
	})
	for _, tc := range []struct{ name, version string }{{"no cargo", ""}, {"a workspace cargo cannot read", "1.100.0"}} {
		t.Run(tc.name+" is silent", func(t *testing.T) {
			root := gitRepo(t, map[string]string{"Cargo.toml": pkgManifest})
			d := detectors{run: (&fakeCargo{version: tc.version}).run}
			res, err := d.lintsTable(t.Context(), probe(root))
			if err != nil || res.Missing {
				t.Errorf("lintsTable = %+v, %v; want present", res, err)
			}
		})
	}
	t.Run("another workspace in cargo's answer is not judged", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"Cargo.toml": wsManifest, "a/Cargo.toml": pkgManifest})
		d := detectors{run: (&fakeCargo{version: "1.100.0", root: filepath.Dir(root), members: map[string][]member{root: ms("a")}}).run}
		res, err := d.lintsTable(t.Context(), probe(root))
		if err != nil || res.Missing {
			t.Errorf("lintsTable = %+v, %v; want present", res, err)
		}
	})
	t.Run("a workspace that fails does not hide the next", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"a/Cargo.toml": pkgManifest, "b/Cargo.toml": pkgManifest})
		b := filepath.Join(root, "b")
		d := detectors{run: (&fakeCargo{version: "1.100.0", members: map[string][]member{b: {{name: "b", tgts: lib}}}}).run}
		res, err := d.lintsTable(t.Context(), probe(root))
		if err != nil || !res.Missing || res.Root != b {
			t.Errorf("lintsTable = %+v, %v; want missing at %s", res, err, b)
		}
	})
}
