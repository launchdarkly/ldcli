package manifest

import (
	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
)

// Baseline is the sync baseline of one working copy.
//
// Lock is the state that this working copy last agreed on with LaunchDarkly.
// Sync compares the local files and LaunchDarkly with Lock to find which side
// changed. The remote manifest is shared by every working copy of the
// repository. It supplies the version of each entry, which LaunchDarkly uses
// to reject two saves of one entry at the same time.
type Baseline struct {
	Lock   Manifest
	remote Manifest
}

// Stale reports whether another working copy synced a different state of the
// resource after this working copy wrote its lock.
//
// The fingerprints decide, not the versions. A newer version with the same
// fingerprint means that LaunchDarkly came back to the state of the lock, so
// there is nothing to pull. A missing remote entry means that another working
// copy stopped syncing the resource, which does not change this working copy.
func (baseline Baseline) Stale(id syncdomain.ResourceID) bool {
	lockIndex, remoteIndex := baseline.Lock.index(id), baseline.remote.index(id)
	if lockIndex < 0 || remoteIndex < 0 {
		return false
	}
	return baseline.Lock.Resources[lockIndex].Fingerprint != baseline.remote.Resources[remoteIndex].Fingerprint
}

// AdoptRemote returns a baseline whose lock holds the remote entry of each
// resource in ids. A save compares the lock with the new manifest and sends
// only the entries that changed, so after a sync of a stale resource whose
// entry did not change, nothing would reach the remote manifest, and the
// resource would look stale forever. With the remote entry in the lock, the
// save sends this working copy's entry and the two agree again.
func (baseline Baseline) AdoptRemote(ids []syncdomain.ResourceID) Baseline {
	lock := baseline.Lock.Clone()
	for _, id := range ids {
		if index := baseline.remote.index(id); index >= 0 {
			lock.put(baseline.remote.Resources[index])
		}
	}
	return Baseline{Lock: lock, remote: baseline.remote}
}

// SaveError is the error of a save that stopped part way. Written lists the
// projects whose remote manifest holds the new entries: the save wrote them,
// or they had no change. The save writes the projects in order and stops at
// the first failure, so the remote manifest of every other project is as it
// was. When Written holds every project, the write of the sync.lock file
// failed.
type SaveError struct {
	Written []string
	Err     error
}

func (err *SaveError) Error() string { return err.Err.Error() }

func (err *SaveError) Unwrap() error { return err.Err }

// Baselines loads and saves the baseline of a working copy. BaselineStore
// implements it.
type Baselines interface {
	Load(projectKeys []string) (Baseline, error)
	Save(current Baseline, next Manifest) (Baseline, error)
}

// BaselineStore keeps the baseline in the sync.lock file and the entry
// versions in the remote manifest.
type BaselineStore struct {
	remote Store
	lock   LockFile
}

var _ Baselines = BaselineStore{}

// NewBaselineStore creates a store for one working copy.
func NewBaselineStore(remote Store, lock LockFile) BaselineStore {
	return BaselineStore{remote: remote, lock: lock}
}

// Load reads the sync.lock file and the remote manifest of each project in
// projectKeys. A working copy without a sync.lock file tracks nothing yet. The
// remote manifest is not its lock, because other branches add entries to it
// that this working copy never had.
//
// Save sends only the entries that changed, so a project that Load did not
// read keeps its remote manifest as long as its lock entries do not change.
func (store BaselineStore) Load(projectKeys []string) (Baseline, error) {
	lock, err := ReadLock(store.lock)
	if err != nil {
		return Baseline{}, err
	}
	remote, err := store.remote.Load(projectKeys)
	if err != nil {
		return Baseline{}, err
	}
	return Baseline{Lock: lock, remote: remote}, nil
}

// Save records next as the new baseline. It sends the entries that changed
// from current.Lock to next to the remote manifest, with the versions that
// sync read, and then writes next to the sync.lock file. If the remote save
// fails, the lock file does not change. A failure after the first write is a
// SaveError, which lists the projects that the save wrote.
func (store BaselineStore) Save(current Baseline, next Manifest) (Baseline, error) {
	changed := current.remote.WithChanges(current.Lock, next)
	remote, err := store.remote.Update(current.remote, changed)
	if err != nil {
		return Baseline{}, err
	}
	saved := Baseline{Lock: next.Clone(), remote: remote}
	saved.Lock.Sort()
	if err := WriteLock(store.lock, saved.Lock); err != nil {
		return Baseline{}, &SaveError{Written: projectKeys(current.remote, changed), Err: err}
	}
	return saved, nil
}
