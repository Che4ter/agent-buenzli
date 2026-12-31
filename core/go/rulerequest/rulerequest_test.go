package rulerequest

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func valid(t *testing.T) *Request {
	with := "x"
	return &Request{
		Version: 1, By: "mix buenzli.rules_sync", Formerly: []string{"mix old.sync"},
		Playbook: Package{Name: "buenzli_elixir", Path: t.TempDir(), Version: strings.Repeat("a", 40)},
		App:      "shop",
		Packages: []Package{{Name: "phoenix", Path: t.TempDir(), Version: "1.8.1"}},
		Edits:    []Edit{{Source: "phoenix:liveview", Action: Replace, Match: "m", With: &with, Reason: "r"}},
		Lists:    map[string][]string{":oban_workers": {"lib/shop/mail.ex"}},
	}
}

func encode(t *testing.T, r *Request) []byte {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestRead(t *testing.T) {
	want := valid(t)
	path := filepath.Join(t.TempDir(), "request.json")
	if err := os.WriteFile(path, encode(t, want), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Read() mismatch (-want +got):\n%s", diff)
	}
	if p, ok := got.Package("phoenix"); !ok || p.Version != "1.8.1" {
		t.Errorf("Package(phoenix) = %v, %v", p, ok)
	}
	if _, ok := got.Package("other"); ok {
		t.Error("Package(other) = true, want false")
	}
	for name, want := range map[string]bool{"mix buenzli.rules_sync": true, "mix old.sync": true, "core/scripts/fetch-rules": false, "": false} {
		if got := got.Wrote(name); got != want {
			t.Errorf("Wrote(%q) = %v, want %v", name, got, want)
		}
	}
	if _, err := Read(filepath.Join(t.TempDir(), "none")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Read(no file) = %v, want not exist", err)
	}
}

func TestRefusedRequests(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*Request)
		want   string
	}{
		"other version":        {func(r *Request) { r.Version = 2 }, "version 2; this binary reads version 1"},
		"command":              {func(r *Request) { r.By = "a;b" }, `the command "a;b"`},
		"no command":           {func(r *Request) { r.By = "" }, `the command ""`},
		"former command":       {func(r *Request) { r.Formerly = []string{"a\nb"} }, `the command "a\nb"`},
		"playbook not locked":  {func(r *Request) { r.Playbook.Version = "unlocked" }, `full 40-character sha of a commit, got "unlocked"`},
		"relative folder":      {func(r *Request) { r.Packages[0].Path = "deps/phoenix" }, "an absolute folder"},
		"blank in a version":   {func(r *Request) { r.Packages[0].Version = "1 2" }, "an absolute folder"},
		"neither app nor apps": {func(r *Request) { r.App = "" }, "either `app` or `apps`"},
		"app and apps":         {func(r *Request) { r.Apps = []App{{"a", "apps/a"}} }, "either `app` or `apps`"},
		"app name":             {func(r *Request) { r.App = "../x" }, `the app name "../x"`},
		"app outside":          {func(r *Request) { r.App, r.Apps = "", []App{{"a", "../a"}} }, `in the folder "../a"`},
		"edit without match":   {func(r *Request) { r.Edits[0].Match = " \n" }, "edit #1: needs a non-empty match"},
		"edit without source":  {func(r *Request) { r.Edits = append(r.Edits, Edit{}) }, "edit #2: needs a source"},
		"edit action":          {func(r *Request) { r.Edits[0].Action = "move" }, "edit #1: needs an action, replace or drop"},
		"replace without with": {func(r *Request) { r.Edits[0].With = nil }, "edit #1: a replace needs a with"},
	} {
		t.Run(name, func(t *testing.T) {
			r := valid(t)
			c.change(r)
			_, err := parse(encode(t, r))
			var refusal *Error
			if !errors.As(err, &refusal) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("parse() = %v, want an *Error with %q", err, c.want)
			}
		})
	}
	for _, text := range []string{"", "[]", `{"version": 1, "more": 2}`, string(encode(t, valid(t))) + "{}"} {
		t.Run(text[:min(30, len(text))], func(t *testing.T) {
			var refusal *Error
			if _, err := parse([]byte(text)); !errors.As(err, &refusal) {
				t.Errorf("parse(%q) = %v, want an *Error", text, err)
			}
		})
	}
}

func TestApply(t *testing.T) {
	with := func(s string) *string { return &s }
	for name, c := range map[string]struct {
		edit       Edit
		text, want string
	}{
		"replace":                        {Edit{Action: Replace, Match: "old\n", With: with("new\n\n")}, "a\nold\nb\n", "a\nnew\nb\n"},
		"replace with CRLF":              {Edit{Action: Replace, Match: "x\r\ny\r\n", With: with("n\r\nm")}, "a\nx\ny\nb\n", "a\nn\nm\nb\n"},
		"drop a line":                    {Edit{Action: Drop, Match: "old"}, "a\nold\nb\n", "a\nb\n"},
		"drop a paragraph":               {Edit{Action: Drop, Match: "old\n"}, "a\n\nold\n\nb\n\n\nc\n", "a\n\nb\n\n\nc\n"},
		"drop between uneven gaps":       {Edit{Action: Drop, Match: "old"}, "a\n\n\nold\n\n\n\nb\n", "a\n\nb\n"},
		"drop at the end":                {Edit{Action: Drop, Match: "old"}, "a\n\nold", "a\n\n"},
		"drop at the end with line end":  {Edit{Action: Drop, Match: "old"}, "a\n\nold\n", "a\n\n"},
		"drop at the start":              {Edit{Action: Drop, Match: "old"}, "old\n\nb\n", "\nb\n"},
		"drop inside a line":             {Edit{Action: Drop, Match: " old"}, "a old b\n", "a b\n"},
		"a match of several paragraphs":  {Edit{Action: Drop, Match: "x\n\ny"}, "a\n\nx\n\ny\n\nb\n", "a\n\nb\n"},
		"the replacement holds the text": {Edit{Action: Replace, Match: "x", With: with("xx")}, "a x\n", "a xx\n"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := c.edit.Apply(c.text)
			if err != nil || got != c.want {
				t.Errorf("Apply(%q) = %q, %v; want %q", c.text, got, err, c.want)
			}
		})
	}
	stale := Edit{Source: "phoenix:liveview", Action: Drop, Match: "old", Reason: "we stream"}
	for name, text := range map[string]string{"gone": "a\n", "twice": "old old\n"} {
		t.Run(name, func(t *testing.T) {
			_, err := stale.Apply(text)
			want := `the drop entry for phoenix:liveview no longer matches its upstream text (we stream). Remove or update it in your upstream edits file. Match: "old"`
			if err == nil || err.Error() != want {
				t.Errorf("Apply(%q) = %v\nwant %s", text, err, want)
			}
		})
	}
	if got, err := (Edit{Action: Replace, Match: "a", With: with("a \n")}).Apply("a\n"); err == nil {
		t.Errorf("a replace that changes nothing = %q, want a refusal", got)
	}
}

func TestFit(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "services", "admin", "lib", "admin_web"), 0o755); err != nil {
		t.Fatal(err)
	}
	umbrella := (&Request{Apps: []App{{"shop", "apps/shop"}, {"shop_web", "apps/shop_web"}, {"admin", "services/admin"}}}).Layout(root, "")
	domainOnly := (&Request{Apps: []App{{"shop", "apps/shop"}}}).Layout(root, "")
	for name, c := range map[string]struct {
		layout      Layout
		globs, want []string
	}{
		"another stack":           {Layout{}, []string{"**/internal/**", "x/my_app/**"}, []string{"**/internal/**", "x/my_app/**"}},
		"one app":                 {(&Request{App: "shop"}).Layout(root, ""), []string{"lib/my_app/**", "lib/my_app_web/{a,b}.ex", "lib/**"}, []string{"lib/shop/**", "lib/shop_web/{a,b}.ex", "lib/**"}},
		"another folder name":     {(&Request{App: "shop"}).Layout(root, "store"), []string{"lib/my_app/**"}, []string{"lib/store/**"}},
		"umbrella, domain":        {umbrella, []string{"lib/my_app/**"}, []string{"apps/shop/lib/shop/**", "services/admin/lib/admin/**"}},
		"umbrella, web":           {umbrella, []string{"lib/my_app_web/live/**"}, []string{"apps/shop_web/lib/shop_web/live/**", "services/admin/lib/admin_web/live/**"}},
		"umbrella, every app":     {umbrella, []string{"test/**"}, []string{"apps/shop/test/**", "apps/shop_web/test/**", "services/admin/test/**"}},
		"umbrella, at the root":   {umbrella, []string{"config/**", "docs/**/specs/*.md", "mix.exs", "apps/*/lib/**"}, []string{"config/**", "docs/**/specs/*.md", "mix.exs", "apps/*/lib/**"}},
		"umbrella without web":    {domainOnly, []string{"lib/my_app_web/**"}, nil},
		"the same glob only once": {domainOnly, []string{"lib/**", "lib/**"}, []string{"apps/shop/lib/**"}},
	} {
		t.Run(name, func(t *testing.T) {
			if diff := cmp.Diff(c.want, c.layout.Fit(c.globs)); diff != "" {
				t.Errorf("Fit(%q) mismatch (-want +got):\n%s", c.globs, diff)
			}
		})
	}
}

// FuzzParse: any bytes give a request or one refusal.
func FuzzParse(f *testing.F) {
	f.Add([]byte(`{"version":1,"by":"mix x","playbook":{"name":"p","path":"/p","version":"` + strings.Repeat("a", 40) + `"},"app":"shop"}`))
	f.Add([]byte(`{"version":1,"edits":[{"source":"a:b","action":"drop","match":"x"}]}`))
	f.Add([]byte(`{`))
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := parse(data)
		var refusal *Error
		if (r == nil) == (err == nil) || err != nil && !errors.As(err, &refusal) {
			t.Errorf("parse(%q) = %v, %v; want a request or an *Error", data, r, err)
		}
	})
}
