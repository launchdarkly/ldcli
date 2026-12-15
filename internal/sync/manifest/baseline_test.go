package manifest

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
)

const testSource = "git:example/repo"

func TestLockFormatIsStable(t *testing.T) {
	content, err := encodeLock(Manifest{Resources: []Resource{
		{ResourceKind: syncdomain.KindVariation, ProjectKey: "production", LookupKey: "support/default", Fingerprint: fingerprint("a"), Version: 6},
		{ResourceKind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "search", Fingerprint: fingerprint("b"), Version: 2},
	}})

	require.NoError(t, err)
	assert.Equal(t, `# Written by ldcli sync. Commit this file with the .launchdarkly files.
formatVersion: 1
resources:
  - kind: tool
    project: production
    key: search
    fingerprint: `+fingerprint("b")+`
  - kind: variation
    project: production
    key: support/default
    fingerprint: `+fingerprint("a")+`
`, string(content))

	decoded, err := decodeLock(content)
	require.NoError(t, err)
	assert.Len(t, decoded.Resources, 2)
}

func TestDecodeLockRejectsInvalidContent(t *testing.T) {
	for name, content := range map[string]string{
		"unknown field":   "formatVersion: 1\nresources: []\nextra: true\n",
		"unknown version": "formatVersion: 3\nresources: []\n",
		"bad fingerprint": "formatVersion: 1\nresources:\n  - kind: tool\n    project: p\n    key: k\n    fingerprint: x\n",
	} {
		_, err := decodeLock([]byte(content))
		assert.Error(t, err, name)
	}
}

func TestLockFormatOneContainsSourceMetadata(t *testing.T) {
	content, err := encodeLock(Manifest{Resources: []Resource{{
		ResourceKind:      syncdomain.KindSkill,
		ProjectKey:        "production",
		LookupKey:         "refunds",
		Fingerprint:       fingerprint("a"),
		FingerprintSchema: syncdomain.ProjectionFingerprintSchema,
		ReferenceDigest:   fingerprint("b"),
		AdapterBehavior:   "markdown/1",
		IndexedSelections: []syncdomain.IndexedSelection{{
			Path: "select#0", CollectionLength: 2, Fingerprint: fingerprint("c"),
		}},
	}}})

	require.NoError(t, err)
	assert.Contains(t, string(content), "formatVersion: 1")
	assert.Contains(t, string(content), "fingerprintSchema: launchdarkly.config.projection/1")
	assert.Contains(t, string(content), "indexedSelections:")
	assert.Contains(t, string(content), "collectionLength: 2")
	assert.NotContains(t, string(content), "file:")
	assert.NotContains(t, string(content), "direction:")
	decoded, err := decodeLock(content)
	require.NoError(t, err)
	require.Len(t, decoded.Resources[0].IndexedSelections, 1)
	assert.Equal(t, 2, decoded.Resources[0].IndexedSelections[0].CollectionLength)
}

// Other branches add entries to the shared remote manifest. A working copy
// without a sync.lock file must not track them.
func TestBaselineStoreWithoutLockFileTracksNothing(t *testing.T) {
	client := &manifestClient{
		manifests:      map[string]syncapi.SyncManifest{"production": remoteManifest(fingerprint("a"), 3)},
		patchResponses: []syncapi.SyncManifest{remoteManifest(fingerprint("b"), 4)},
	}
	lock := &memoryLock{}
	store := NewBaselineStore(NewStore(client, testSource), lock)

	baseline, err := store.Load([]string{"production"})

	require.NoError(t, err)
	assert.Empty(t, baseline.Lock.Resources)
	assert.False(t, baseline.Stale(variationID()))

	// A new entry for a resource that the remote manifest has must send the
	// remote version that sync read.
	next := baseline.Lock.Clone()
	next.SetFingerprint(variationID(), fingerprint("b"))
	_, err = store.Save(baseline, next)
	require.NoError(t, err)
	require.Len(t, client.patches, 1)
	assert.Equal(t, []syncapi.SyncManifestUpsert{
		{ResourceKind: syncdomain.KindVariation, ResourceLookupKey: "support/default", Fingerprint: fingerprint("b"), Version: 3},
	}, client.patches[0].upserts)
	assert.NotNil(t, lock.content)
}

func TestBaselineStoreUsesLockFileAsBaselineAndReportsStaleness(t *testing.T) {
	client := &manifestClient{manifests: map[string]syncapi.SyncManifest{"production": remoteManifest(fingerprint("b"), 5)}}
	lock := lockWith(t, fingerprint("a"), 4)

	baseline, err := NewBaselineStore(NewStore(client, testSource), lock).Load([]string{"production"})

	require.NoError(t, err)
	assert.Equal(t, fingerprint("a"), baseline.Lock.Resources[0].Fingerprint)
	assert.True(t, baseline.Stale(variationID()))
}

func TestBaselineStaleComparesFingerprints(t *testing.T) {
	tests := map[string]struct {
		remote syncapi.SyncManifest
		stale  bool
	}{
		"newer version with a different fingerprint": {remote: remoteManifest(fingerprint("b"), 5), stale: true},
		"newer version with the same fingerprint":    {remote: remoteManifest(fingerprint("a"), 5)},
		"same version with a different fingerprint":  {remote: remoteManifest(fingerprint("b"), 4), stale: true},
		"remote entry removed":                       {remote: syncapi.SyncManifest{Source: testSource}},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			client := &manifestClient{manifests: map[string]syncapi.SyncManifest{"production": test.remote}}
			baseline, err := NewBaselineStore(NewStore(client, testSource), lockWith(t, fingerprint("a"), 4)).Load([]string{"production"})

			require.NoError(t, err)
			assert.Equal(t, test.stale, baseline.Stale(variationID()))
		})
	}
}

// The version in each request must be the version that sync read from
// LaunchDarkly, so that LaunchDarkly rejects a save that races another save.
func TestBaselineStoreSaveSendsRemoteVersionsAndWritesLockWithoutThem(t *testing.T) {
	client := &manifestClient{
		manifests: map[string]syncapi.SyncManifest{"production": remoteManifest(fingerprint("b"), 5)},
		patchResponses: []syncapi.SyncManifest{{
			Source: testSource,
			Items: []syncapi.SyncManifestResource{
				{ResourceKind: syncdomain.KindVariation, ResourceLookupKey: "support/default", Fingerprint: fingerprint("c"), Version: 6},
				{ResourceKind: syncdomain.KindTool, ResourceLookupKey: "search", Fingerprint: fingerprint("d"), Version: 1},
			},
		}},
	}
	lock := lockWith(t, fingerprint("a"), 4)
	store := NewBaselineStore(NewStore(client, testSource), lock)
	baseline, err := store.Load([]string{"production"})
	require.NoError(t, err)

	next := baseline.Lock.Clone()
	next.SetFingerprint(variationID(), fingerprint("c"))
	next.SetFingerprint(syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "search"}, fingerprint("d"))
	saved, err := store.Save(baseline, next)

	require.NoError(t, err)
	require.Len(t, client.patches, 1)
	assert.Equal(t, []syncapi.SyncManifestUpsert{
		{ResourceKind: syncdomain.KindTool, ResourceLookupKey: "search", Fingerprint: fingerprint("d"), Version: 0},
		{ResourceKind: syncdomain.KindVariation, ResourceLookupKey: "support/default", Fingerprint: fingerprint("c"), Version: 5},
	}, client.patches[0].upserts)
	written, err := ReadLock(lock)
	require.NoError(t, err)
	assert.Equal(t, saved.Lock, written)
	assert.NotContains(t, string(lock.content), "version:")
	assert.False(t, saved.Stale(variationID()))
}

func TestBaselineStoreSaveKeepsRemoteEntryThatThisCopyDidNotChange(t *testing.T) {
	client := &manifestClient{manifests: map[string]syncapi.SyncManifest{"production": remoteManifest(fingerprint("b"), 5)}}
	lock := lockWith(t, fingerprint("a"), 4)
	store := NewBaselineStore(NewStore(client, testSource), lock)
	baseline, err := store.Load([]string{"production"})
	require.NoError(t, err)

	_, err = store.Save(baseline, baseline.Lock)

	require.NoError(t, err)
	assert.Empty(t, client.patches)
}

func TestBaselineStoreSaveDoesNotWriteLockWhenRemoteSaveFails(t *testing.T) {
	client := &manifestClient{
		manifests: map[string]syncapi.SyncManifest{"production": remoteManifest(fingerprint("a"), 4)},
		patchErr:  uncertainPatchError(t),
	}
	lock := lockWith(t, fingerprint("a"), 4)
	before := string(lock.content)
	store := NewBaselineStore(NewStore(client, testSource), lock)
	baseline, err := store.Load([]string{"production"})
	require.NoError(t, err)

	next := baseline.Lock.Clone()
	next.SetFingerprint(variationID(), fingerprint("c"))
	_, err = store.Save(baseline, next)

	require.Error(t, err)
	assert.Equal(t, before, string(lock.content))
}

func TestBaselineStoreSaveRemovesEmptyLock(t *testing.T) {
	client := &manifestClient{
		manifests: map[string]syncapi.SyncManifest{"production": remoteManifest(fingerprint("a"), 4)},
		patchResponses: []syncapi.SyncManifest{{
			Source: testSource,
		}},
	}
	lock := lockWith(t, fingerprint("a"), 4)
	store := NewBaselineStore(NewStore(client, testSource), lock)
	baseline, err := store.Load([]string{"production"})
	require.NoError(t, err)

	_, err = store.Save(baseline, New())

	require.NoError(t, err)
	assert.Nil(t, lock.content)
	assert.Equal(t, []syncapi.SyncManifestDeletion{{
		ResourceKind: syncdomain.KindVariation, ResourceLookupKey: "support/default", Version: 4,
	}}, client.patches[0].deletions)
}

// A filtered sync loads only its own project. The lock entries of every other
// project must stay as they are, and their remote manifests are not read.
func TestBaselineStoreLoadsOnlyTheNamedProjects(t *testing.T) {
	client := &readRecordingClient{manifestClient: &manifestClient{
		manifests:      map[string]syncapi.SyncManifest{"production": remoteManifest(fingerprint("a"), 4)},
		patchResponses: []syncapi.SyncManifest{remoteManifest(fingerprint("c"), 5)},
	}}
	other := Resource{
		ResourceKind: syncdomain.KindVariation, ProjectKey: "other", LookupKey: "chat/default", Fingerprint: fingerprint("e"),
	}
	content, err := encodeLock(Manifest{Resources: []Resource{
		{ResourceKind: syncdomain.KindVariation, ProjectKey: "production", LookupKey: "support/default", Fingerprint: fingerprint("a")},
		other,
	}})
	require.NoError(t, err)
	lock := &memoryLock{content: content}
	store := NewBaselineStore(NewStore(client, testSource), lock)

	baseline, err := store.Load([]string{"production"})
	require.NoError(t, err)
	next := baseline.Lock.Clone()
	next.SetFingerprint(variationID(), fingerprint("c"))
	_, err = store.Save(baseline, next)

	require.NoError(t, err)
	assert.Equal(t, []string{"production"}, client.reads)
	require.Len(t, client.patches, 1)
	assert.Equal(t, "production", client.patches[0].projectKey)
	written, err := ReadLock(lock)
	require.NoError(t, err)
	assert.Contains(t, written.Resources, other)
}

type readRecordingClient struct {
	*manifestClient
	reads []string
}

func (client *readRecordingClient) GetSyncManifest(projectKey, source string) (syncapi.SyncManifest, error) {
	client.reads = append(client.reads, projectKey)
	return client.manifestClient.GetSyncManifest(projectKey, source)
}

func variationID() syncdomain.ResourceID {
	return syncdomain.VariationID("production", "support", "default")
}

func remoteManifest(fingerprint string, version int) syncapi.SyncManifest {
	return syncapi.SyncManifest{Source: testSource, Items: []syncapi.SyncManifestResource{{
		ResourceKind: syncdomain.KindVariation, ResourceLookupKey: "support/default", Fingerprint: fingerprint, Version: version,
	}}}
}

func lockWith(t *testing.T, fingerprint string, version int) *memoryLock {
	t.Helper()
	content, err := encodeLock(Manifest{Resources: []Resource{{
		ResourceKind: syncdomain.KindVariation, ProjectKey: "production", LookupKey: "support/default",
		Fingerprint: fingerprint, Version: version,
	}}})
	require.NoError(t, err)
	return &memoryLock{content: content}
}

type memoryLock struct {
	content []byte
}

func (lock *memoryLock) ReadLock() ([]byte, error) {
	if lock.content == nil {
		return nil, fs.ErrNotExist
	}
	return lock.content, nil
}

func (lock *memoryLock) WriteLock(content []byte) error {
	lock.content = content
	return nil
}

// After a sync of a stale resource whose lock entry did not change, a plain
// save would send nothing and the remote manifest would keep the other
// copy's fingerprint. With the remote entry adopted into the lock, the save
// sends this copy's entry.
func TestAdoptRemoteMakesTheSaveWriteAnUnchangedLockEntry(t *testing.T) {
	id := syncdomain.ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "production", LookupKey: "support/default"}
	entry := Resource{ResourceKind: id.Kind, ProjectKey: id.ProjectKey, LookupKey: id.LookupKey}
	lock := Manifest{Resources: []Resource{entry}}
	lock.Resources[0].Fingerprint = fingerprint("a")
	remote := Manifest{Resources: []Resource{entry}}
	remote.Resources[0].Fingerprint, remote.Resources[0].Version = fingerprint("b"), 2
	baseline := Baseline{Lock: lock, remote: remote}
	require.True(t, baseline.Stale(id))

	unchanged := remote.WithChanges(baseline.Lock, lock)
	assert.Equal(t, fingerprint("b"), unchanged.Resources[0].Fingerprint, "a plain save keeps the other copy's entry")

	adopted := baseline.AdoptRemote([]syncdomain.ResourceID{id})
	sent := remote.WithChanges(adopted.Lock, lock)
	assert.Equal(t, fingerprint("a"), sent.Resources[0].Fingerprint, "the save sends this copy's entry")
	assert.Equal(t, 2, sent.Resources[0].Version, "with the version of the remote entry")
	assert.Equal(t, fingerprint("a"), baseline.Lock.Resources[0].Fingerprint, "the baseline itself does not change")
}

// A save writes the projects in order and stops at the first failure. Its
// error lists the projects that it wrote, so that the caller can tell which
// entries the remote manifest has. A failed sync.lock write lists them all.
func TestSaveReportsTheProjectsThatItWroteBeforeAFailure(t *testing.T) {
	entry := func(projectKey string) Resource {
		return Resource{
			ResourceKind: syncdomain.KindVariation, ProjectKey: projectKey, LookupKey: "support/default",
			Fingerprint: fingerprint("a"), Version: 1,
		}
	}
	content, err := encodeLock(Manifest{Resources: []Resource{entry("alpha"), entry("beta")}})
	require.NoError(t, err)
	newClient := func() *manifestClient {
		return &manifestClient{
			manifests:      map[string]syncapi.SyncManifest{"alpha": remoteManifest(fingerprint("a"), 1), "beta": remoteManifest(fingerprint("a"), 1)},
			patchResponses: []syncapi.SyncManifest{remoteManifest(fingerprint("b"), 2), remoteManifest(fingerprint("b"), 2)},
		}
	}
	changeBoth := func(baseline Baseline) Manifest {
		next := baseline.Lock.Clone()
		next.SetFingerprint(syncdomain.VariationID("alpha", "support", "default"), fingerprint("b"))
		next.SetFingerprint(syncdomain.VariationID("beta", "support", "default"), fingerprint("b"))
		return next
	}

	client := newClient()
	client.patchErr, client.patchErrProject = errors.New("beta write failed"), "beta"
	lock := &memoryLock{content: content}
	store := NewBaselineStore(NewStore(client, testSource), lock)
	baseline, err := store.Load([]string{"alpha", "beta"})
	require.NoError(t, err)
	_, err = store.Save(baseline, changeBoth(baseline))
	var saveErr *SaveError
	require.ErrorAs(t, err, &saveErr)
	assert.Equal(t, []string{"alpha"}, saveErr.Written, "alpha was written before beta failed")
	assert.EqualError(t, err, "beta write failed")
	assert.Equal(t, content, lock.content, "the lock file does not change")

	client = newClient()
	failing := &failingLock{memoryLock: memoryLock{content: content}, err: errors.New("disk full")}
	store = NewBaselineStore(NewStore(client, testSource), failing)
	baseline, err = store.Load([]string{"alpha", "beta"})
	require.NoError(t, err)
	_, err = store.Save(baseline, changeBoth(baseline))
	require.ErrorAs(t, err, &saveErr)
	assert.Equal(t, []string{"alpha", "beta"}, saveErr.Written, "every remote write succeeded")
	assert.EqualError(t, err, "write sync.lock: disk full")
	assert.Len(t, client.patches, 2)
}

// failingLock refuses each write of the lock file.
type failingLock struct {
	memoryLock
	err error
}

func (lock *failingLock) WriteLock([]byte) error {
	return lock.err
}
