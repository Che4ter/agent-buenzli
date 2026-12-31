package rulerequest

import (
	"cmp"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
)

// The placeholders of the playbook's globs: the folder of the app's domain code below lib/, and
// that of its web code.
const (
	domainFolder = "my_app"
	webFolder    = "my_app_web"
)

// codeFolders are the folders that each app of an umbrella has for itself; every other one is at
// the root.
var codeFolders = []string{"lib/", "test/", "priv/", "assets/"}

// Layout is where the code of a project lies. The zero Layout leaves every glob as it is.
type Layout struct {
	folder string // of the one app below lib/
	apps   []umbrellaApp
}

type umbrellaApp struct {
	App
	domain, web string // its folders below lib/, "" for one it does not have
}

// Layout returns the layout of the project at root; folder is the name of its one app's folder
// below lib/ where that is not the app's name, else "".
func (r *Request) Layout(root, folder string) Layout {
	if len(r.Apps) == 0 {
		return OneApp(cmp.Or(folder, r.App))
	}
	var l Layout
	for _, a := range r.Apps {
		app := umbrellaApp{App: a, domain: a.Name}
		switch web := a.Name + "_web"; {
		case strings.HasSuffix(a.Name, "_web"):
			app.domain, app.web = "", a.Name
		case fileio.IsDir(filepath.Join(root, filepath.FromSlash(a.Path), "lib", web)):
			app.web = web
		}
		l.apps = append(l.apps, app)
	}
	return l
}

// A MissingFolder is an app without the folder below lib/ that the playbook's globs name.
type MissingFolder struct {
	Lib         string // the app's lib folder, relative to the root
	Want, Other string // the folder that is missing, and the first one there instead
}

// MissingFolders returns the apps of the project at root whose lib/ has folders, but not the one of
// the app; folder is as for Layout.
func (r *Request) MissingFolders(root, folder string) []MissingFolder {
	apps := r.Apps
	if len(apps) == 0 {
		apps = []App{{Name: cmp.Or(folder, r.App)}}
	}
	var out []MissingFolder
	for _, a := range apps {
		lib := path.Join(a.Path, "lib")
		entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(lib)))
		if err != nil {
			continue // an app without code
		}
		other := ""
		found := slices.ContainsFunc(entries, func(e os.DirEntry) bool {
			if e.IsDir() && e.Name() != "mix" && e.Name() != a.Name+"_web" {
				other = cmp.Or(other, e.Name())
			}
			return e.Name() == a.Name
		})
		if !found && other != "" {
			out = append(out, MissingFolder{Lib: lib, Want: a.Name, Other: other})
		}
	}
	return out
}

// OneApp is the layout of a project with one app, whose folder below lib/ is folder.
func OneApp(folder string) Layout { return Layout{folder: folder} }

// Fit returns the playbook's globs as they hold in the project, each once. A glob of an umbrella
// that no app has a folder for is left out.
func (l Layout) Fit(globs []string) []string {
	var out []string
	for _, glob := range globs {
		for _, fitted := range l.fit(glob) {
			if !slices.Contains(out, fitted) {
				out = append(out, fitted)
			}
		}
	}
	return out
}

func (l Layout) fit(glob string) []string {
	if len(l.apps) == 0 {
		if l.folder == "" {
			return []string{glob}
		}
		return []string{strings.ReplaceAll(glob, domainFolder, l.folder)}
	}
	if !slices.ContainsFunc(codeFolders, func(f string) bool { return strings.HasPrefix(glob, f) }) {
		return []string{glob}
	}
	var out []string
	for _, a := range l.apps {
		placeholder, folder := domainFolder, a.domain
		if strings.Contains(glob, webFolder) {
			placeholder, folder = webFolder, a.web
		}
		if strings.Contains(glob, placeholder) && folder == "" {
			continue
		}
		out = append(out, a.Path+"/"+strings.ReplaceAll(glob, placeholder, folder))
	}
	return out
}
