// Package refreshplan answers whether the pin of a project can be moved to a release, and if not, what
// is in the way: one Plan, which the setup check words for the agent and `buenzli refresh` carries
// out. It only reads.
package refreshplan

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/refreshbranch"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// State is what there is to do about a pin.
type State int

// The states of a Plan, with the fields each fills beside Pin and Branch.
const (
	Current     State = iota // the pin is at the target
	Newer                    // the pin is newer than the target
	Ready                    // the pin can be moved; Earlier
	Waiting                  // the refresh branch is there and HEAD lacks its commit; Into
	Merged                   // the default branch Into brings the pin, and there is no refresh branch; only from InDefaultBranch
	LeftOver                 // the refresh branch is there and HEAD holds its commit, but the pin is older
	Blocked                  // another ref keeps Git from making the refresh branch; Obstacle
	Uncommitted              // the working tree pins something else than HEAD, or HEAD has no pin; Change
	LockBehind               // the project's files are at the target, its lock file is not; Refused
	ByHand                   // the pin cannot be moved by the command; Refused, Twice
)

// Pin is how a project pins the playbook in one place.
type Pin struct {
	File    string // the file that holds it, slash-separated and relative to the project's folder
	Version string // as written; "" where it cannot be read, then Refused says why
	// Lock is what the lock file beside File holds; the zero value where there is none, or no version
	// in it.
	Lock Lock
	// Refused is why the command cannot move the pin, nil when it can. Its steps name the target.
	Refused *Refused
	// Slow is whether the move runs the project's own tools, which can take many minutes.
	Slow bool
}

// Lock is the version in a lock file.
type Lock struct {
	File, Version string
	Finish        []string // the steps that bring it to the version of Pin.File
}

// Refused is a refresh that the project's state does not allow, with the steps by hand.
type Refused struct {
	Reason string
	Steps  []string
}

func (r *Refused) Error() string { return r.Reason }

// A Source is a place other than the `ref` of buenzli.toml where a stack pins the playbook.
type Source interface {
	// Pin returns the pin in files, found false when the project has none of this kind. to is the
	// release tag it is to move to. It reads nothing but files.
	Pin(ctx context.Context, files Files, to string) (pin Pin, found bool, err error)
}

// Request is a project and the release its pin is to move to.
type Request struct {
	Top string // the Git top
	Rel string // the project's folder below Top, slash-separated; "" for Top itself
	To  string // the release tag
	// Commit is the commit to start from; "" for HEAD.
	Commit string
	// WorkTree is the project's folder in the working tree, looked at for a pin that is not
	// committed; "" to leave it out, as for a start from Commit whatever the user changed since.
	WorkTree string
	// Local keeps Git from fetching what a partial clone lacks; the look-up fails then.
	Local bool
	// Git reads the files of Commit unless Local is set; nil for a plain git in Top. In a partial
	// clone such a read can fetch, and a fetch starts the user's hooks unless Git switches them off.
	Git     Git
	Sources map[string]Source // by stack
}

// Change is a pin in a file of the working tree that HEAD does not hold.
type Change struct {
	File       string
	Here, Head string // the versions as written, "" for none that can be read
}

// Plan is the answer for a project; it is in exactly one State.
type Plan struct {
	State State
	To    string // the release tag the pin is to move to
	By    string // the stack whose Source holds the pin, "" for buenzli.toml
	// Pin is the pin in HEAD, the zero value where HEAD has none; where HEAD could not be read, that of
	// the working tree.
	Pin    Pin
	Branch string // the name of the refresh branch
	// Earlier is the refresh branch of another patch of the same minor version, "" for none.
	Earlier string
	// Into is the default branch that a waiting refresh branch is merged into, or that brings the pin
	// (Merged), "" for none.
	Into     string
	Obstacle refreshbranch.Obstacle
	Change   Change
	Refused  *Refused // the reason and the steps by hand
	// Twice is whether HEAD pins the playbook in two places.
	Twice bool
	// Err is a look-up that failed. State is then what holds if it had found nothing; for the merge
	// of a refresh branch that is there, Waiting.
	Err error
}

// Make returns the plan for r.
func Make(ctx context.Context, r Request) Plan {
	p := Plan{To: r.To, Branch: refreshbranch.Name(r.To, r.Rel)}
	to, err := versions.Parse(r.To)
	if err != nil {
		return p.failed("read the target", err)
	}
	var here []sourced
	hereFiles := Dir(r.WorkTree)
	if r.WorkTree != "" {
		if here, err = r.pins(ctx, hereFiles); err != nil {
			return p.failed("read the pin", err)
		}
		if len(here) == 1 {
			p.By, p.Pin = here[0].by, here[0].Pin
		}
	}
	commit := r.Commit
	if commit == "" {
		if commit, err = head(ctx, r.Top); err != nil {
			return p.failed("find the commit to start from", err)
		}
	}
	read := r.Git
	if r.Local || read == nil {
		read = func(ctx context.Context, args ...string) (string, error) { return git(ctx, r.Top, r.Local, args...) }
	}
	files := commitFiles(commit, r.Rel, read)
	var pins []sourced
	if commit != "" {
		pins, err = r.pins(ctx, files)
	}
	var refused *projconfig.Error
	if errors.As(err, &refused) && r.WorkTree != "" { // the working tree has a valid file, so it is not the committed one
		p.State, p.Change = Uncommitted, Change{File: projconfig.Name}
		p.By, p.Pin = "", Pin{}
		if len(here) > 0 && here[0].by == "" {
			p.Change.Here = here[0].Version
		}
		return p
	}
	if err != nil {
		return p.failed("read the pin", err)
	}
	p.By, p.Pin = "", Pin{}
	if len(pins) == 1 {
		p.By, p.Pin = pins[0].by, pins[0].Pin
	}
	var changed Change
	if r.WorkTree != "" && commit != "" {
		if changed, err = difference(ctx, files, pins, hereFiles, here); err != nil {
			return p.failed("compare the pin", err)
		}
	} else if len(here) > 0 {
		changed = Change{File: here[0].File, Here: here[0].Version}
	}
	var late *sourced // whose lock file is behind
	for _, at := range slices.Concat(pins, here) {
		if len(pins) < 2 && behind(at.Pin, to) {
			late = &at
			break
		}
	}
	if len(pins) == 0 && late == nil {
		if p.State, p.Change = Uncommitted, changed; changed.File == "" {
			p.State, p.Refused = ByHand, noPin
		}
		return p
	}
	atTarget := false
	if v, err := versions.Parse(p.Pin.Version); len(pins) == 1 && err == nil {
		atTarget = v.Compare(to) >= 0
		if p.State = Current; v.Compare(to) > 0 {
			p.State = Newer
		}
	} else if len(pins) == 1 && p.Pin.Refused == nil {
		return p.failed("read the pin", err)
	}
	if !atTarget || late != nil {
		p = p.Look(ctx, r.Top, r.Rel)
		if p.State == Waiting {
			return p
		}
	}
	unread := slices.IndexFunc(pins, func(s sourced) bool { return s.Refused != nil && s.Version == "" })
	switch {
	case late != nil:
		p.State, p.By, p.Pin = LockBehind, late.by, late.Pin
		p.Refused = &Refused{
			Reason: fmt.Sprintf("%s pins %s already, %s does not", late.File, late.Version, late.Lock.File),
			Steps:  late.Lock.Finish,
		}
	case changed.File != "":
		p.State, p.Change = Uncommitted, changed
	case atTarget:
	case unread >= 0: // before two pins: this one may be none
		p.State, p.Refused = ByHand, pins[unread].Refused
	case len(pins) > 1:
		p.State, p.Twice = ByHand, true
		p.Refused = &Refused{
			Reason: fmt.Sprintf("HEAD pins agent-buenzli twice in this folder (%q and %q)", pins[0].Version, pins[1].Version),
			Steps:  []string{"move both pins to " + r.To + " and write the rules by hand, as the upgrading section of its CHANGELOG says"},
		}
	case p.Pin.Refused != nil:
		p.State, p.Refused = ByHand, p.Pin.Refused
	}
	return p
}

// noPin is the refusal of a commit without a pin.
var noPin = &Refused{Reason: "HEAD holds no agent-buenzli pin in this folder", Steps: []string{
	"commit the file that holds the pin, if it is not committed yet",
	"or name the folder that holds it: `buenzli refresh --root <folder>`",
}}

// Look returns p with the state of its refresh branch as it is now: Ready, Waiting, LeftOver or
// Blocked. rel is the project's folder below the Git top.
func (p Plan) Look(ctx context.Context, top, rel string) Plan {
	p.State = Ready
	there, err := refreshbranch.OfMinor(ctx, top, p.To, rel)
	if err != nil {
		return p.failed("look for the branch "+p.Branch, err)
	}
	if !slices.Contains(there, p.Branch) {
		if len(there) > 0 {
			p.Earlier = there[0]
		}
		p.Obstacle, err = refreshbranch.InTheWay(ctx, top, p.Branch)
		switch {
		case err != nil:
			return p.failed("look for refs in the way of the branch "+p.Branch, err)
		case p.Obstacle.Ref == "":
			return p
		case p.Obstacle.File != "" || p.Obstacle.Ref != "refs/heads/"+p.Branch:
			p.State = Blocked
			return p
		}
		p.Obstacle = refreshbranch.Obstacle{} // the branch itself, made since the first look
	}
	merge, err := refreshbranch.Merged(ctx, top, p.Branch)
	if err != nil {
		p = p.failed("look for the merge of the branch "+p.Branch, err)
	}
	if p.State, p.Into = Waiting, merge.Into; merge.Here {
		p.State = LeftOver
	}
	return p
}

// InDefaultBranch returns p, the plan of r, as Merged where the pin is to be moved and a default branch
// did that already: it pins r.To or newer, and the commit it shares with HEAD does not. Without the
// second a merge would not bring the pin, as where HEAD moved it back. The command does not ask this: a
// user who runs it on a branch that is to stay apart gets the refresh there.
func (p Plan) InDefaultBranch(ctx context.Context, r Request) Plan {
	switch p.State {
	case Ready, ByHand, Blocked: // not Uncommitted: Git would not merge over that change
	default:
		return p
	}
	to, err := versions.Parse(r.To)
	if p.Err != nil || err != nil {
		return p
	}
	branches, err := refreshbranch.Defaults(ctx, r.Top)
	if err != nil {
		return p.failed("look for the default branch", err)
	}
	moved := func(commit string) bool { // a commit without one readable pin has not moved it
		pins, err := r.pins(ctx, commitFiles(commit, r.Rel, func(ctx context.Context, args ...string) (string, error) {
			return git(ctx, r.Top, r.Local, args...)
		}))
		if err != nil || len(pins) != 1 {
			return false
		}
		v, err := versions.Parse(pins[0].Version)
		return err == nil && v.Compare(to) >= 0
	}
	looked := map[string]bool{} // the commits, since branches often stand on the same one
	for _, branch := range branches {
		if looked[branch.Commit] {
			continue
		}
		looked[branch.Commit] = true
		shared, err := git(ctx, r.Top, true, "merge-base", "HEAD", branch.Commit)
		shared = strings.TrimSpace(shared)
		if err == nil && shared != branch.Commit && moved(branch.Commit) && !moved(shared) {
			p.State, p.Into = Merged, branch.Name
			return p
		}
	}
	if err := ctx.Err(); err != nil { // the calls above then say nothing
		return p.failed("look at the default branch", err)
	}
	return p
}

// failed is p, Ready but for the look-up what, which failed with err.
func (p Plan) failed(what string, err error) Plan {
	p.State, p.Err = Ready, fmt.Errorf("%s: %w", what, err)
	return p
}

// head is the commit HEAD, "" on a branch without a commit.
func head(ctx context.Context, top string) (string, error) {
	out, err := git(ctx, top, true, "rev-parse", "HEAD")
	if err == nil {
		return strings.TrimSpace(out), nil
	}
	// Such a branch has a name and nothing else: no ref that Git lists, no file of one it cannot read.
	name, nerr := git(ctx, top, true, "symbolic-ref", "HEAD")
	if nerr != nil {
		return "", err
	}
	name = strings.TrimSpace(name)
	refs, rerr := git(ctx, top, true, "for-each-ref", name)
	file, ferr := git(ctx, top, true, "rev-parse", "--git-path", name)
	if rerr != nil || ferr != nil || refs != "" {
		return "", err
	}
	if file = strings.TrimSuffix(file, "\n"); !filepath.IsAbs(file) {
		file = filepath.Join(top, file)
	}
	if info, serr := os.Lstat(file); serr == nil && !info.IsDir() {
		return "", err
	}
	return "", nil
}

// sourced is a pin and the stack whose Source found it, "" for buenzli.toml.
type sourced struct {
	by string
	Pin
}

// pins are the pins in files, the one of buenzli.toml first, then by the stack's name.
func (r Request) pins(ctx context.Context, files Files) ([]sourced, error) {
	var found []sourced
	pin, ok, err := refPin(ctx, files, r.To)
	if err != nil {
		return nil, err
	}
	if ok {
		found = append(found, sourced{"", pin})
	}
	for _, stack := range slices.Sorted(maps.Keys(r.Sources)) {
		pin, ok, err := r.Sources[stack].Pin(ctx, files, r.To)
		if err != nil {
			return nil, err
		}
		if ok {
			found = append(found, sourced{stack, pin})
		}
	}
	return found, nil
}

// difference is the first pin of the working tree, here, that HEAD does not hold in the same place and
// version, the zero value for none. A pin that cannot be read there is one only where its file differs:
// else what keeps it from being read is something else, such as a link beside it.
func difference(ctx context.Context, headFiles Files, head []sourced, hereFiles Files, here []sourced) (Change, error) {
	for _, h := range here {
		var old Pin
		i := slices.IndexFunc(head, func(p sourced) bool { return p.by == h.by })
		if i >= 0 {
			old = head[i].Pin
		}
		if h.Version == "" {
			file := cmp.Or(old.File, h.File)
			same, err := sameFile(ctx, headFiles, hereFiles, file)
			if err != nil {
				return Change{}, err
			}
			if !same {
				return Change{File: file, Head: old.Version}, nil
			}
			continue
		}
		if i < 0 || !sameVersion(old.Version, h.Version) {
			return Change{File: h.File, Here: h.Version, Head: old.Version}, nil
		}
		if !sameVersion(old.Lock.Version, h.Lock.Version) {
			return Change{File: h.Lock.File, Here: h.Lock.Version, Head: old.Lock.Version}, nil
		}
	}
	return Change{}, nil
}

// maxPinFile bounds a file that is compared (policy); no reader of a pin takes a larger one.
const maxPinFile = 1 << 20

// sameFile reports whether a and b hold the file name alike, but for the line ends that Git may turn
// on a checkout. What is no regular file is another one than a file.
func sameFile(ctx context.Context, a, b Files, name string) (bool, error) {
	var texts [2][]byte
	var there [2]bool
	for i, files := range []Files{a, b} {
		data, found, err := files.Read(ctx, name, maxPinFile)
		var other *NotFileError
		if err != nil && !errors.As(err, &other) {
			return false, err
		}
		texts[i], there[i] = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), found
	}
	return there[0] == there[1] && bytes.Equal(texts[0], texts[1]), nil
}

// sameVersion reports whether a and b are one version, however each is written.
func sameVersion(a, b string) bool {
	v, err := versions.Parse(a)
	w, werr := versions.Parse(b)
	return a == b || err == nil && werr == nil && v.Compare(w) == 0
}

// behind reports whether pin is at to or newer and its lock file is not.
func behind(pin Pin, to versions.V) bool {
	v, err := versions.Parse(pin.Version)
	lock, lerr := versions.Parse(pin.Lock.Version)
	return cmp.Or(err, lerr) == nil && v.Compare(to) >= 0 && lock.Compare(to) < 0
}
