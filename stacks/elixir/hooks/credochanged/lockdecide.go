package credochanged

import (
	"errors"
	"io/fs"
	"time"
)

// lockOps are the three file operations of the Windows lock file, so the takeover decision is a
// plain function that a test on any OS drives with scripted results.
type lockOps struct {
	create func() (release func(), err error) // OpenFile with O_CREATE|O_EXCL
	age    func() (time.Duration, error)      // Stat: time since the lock file was written
	remove func() error                       // Remove
}

// takeLock takes the lock once, or takes over a lock file older than budget (a hook killed while
// holding it). got false with err nil means busy: another hook holds it, or lost-race: two hooks
// saw the same stale file and the other one won (any failure of the Remove once the file read as
// stale, or the second create failing with not-exist or exist). Only an error before that point, or
// another error of the second create, is returned as err.
func takeLock(ops lockOps, budget time.Duration) (release func(), got bool, err error) {
	for attempt := 0; attempt < 2; attempt++ {
		rel, err := ops.create()
		if err == nil {
			return rel, true, nil
		}
		if errors.Is(err, fs.ErrNotExist) && attempt > 0 {
			return nil, false, nil // the other hook removed it again: lost the race
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, false, err
		}
		if attempt > 0 {
			return nil, false, nil // the other hook created it first: lost the race
		}
		age, statErr := ops.age()
		if statErr != nil || age <= budget {
			return nil, false, nil
		}
		if ops.remove() != nil {
			// The lock file read as stale, so any failure to remove it means someone else owns it: not-exist
			// or exist (another hook took it over), or access denied / a sharing violation (Go opens files
			// without FILE_SHARE_DELETE, so a hook that still holds it open blocks the removal). That is
			// busy, never an error (two hooks racing for a stale lock).
			return nil, false, nil
		}
	}
	return nil, false, nil
}
