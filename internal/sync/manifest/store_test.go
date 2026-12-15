package manifest

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
)

type patchCall struct {
	projectKey string
	upserts    []syncapi.SyncManifestUpsert
	deletions  []syncapi.SyncManifestDeletion
}

type manifestClient struct {
	manifests      map[string]syncapi.SyncManifest
	patchResponses []syncapi.SyncManifest
	patchErr       error
	// patchErrProject limits patchErr to one project. Empty fails every patch.
	patchErrProject string
	patches         []patchCall
}

func (client *manifestClient) GetSyncManifest(projectKey, _ string) (syncapi.SyncManifest, error) {
	return client.manifests[projectKey], nil
}

func (client *manifestClient) PatchSyncManifest(
	projectKey string,
	_ string,
	upserts []syncapi.SyncManifestUpsert,
	deletions []syncapi.SyncManifestDeletion,
) (syncapi.SyncManifest, error) {
	client.patches = append(client.patches, patchCall{
		projectKey: projectKey,
		upserts:    append([]syncapi.SyncManifestUpsert(nil), upserts...),
		deletions:  append([]syncapi.SyncManifestDeletion(nil), deletions...),
	})
	if client.patchErr != nil && (client.patchErrProject == "" || client.patchErrProject == projectKey) {
		return syncapi.SyncManifest{}, client.patchErr
	}
	response := client.patchResponses[0]
	client.patchResponses = client.patchResponses[1:]
	return response, nil
}

// A project that no sync wrote yet has a manifest with no entries, which
// loads as no entries beside the projects that have some.
func TestStoreLoadsAnEmptyManifest(t *testing.T) {
	client := &manifestClient{manifests: map[string]syncapi.SyncManifest{
		"fresh": {Source: "git:example/repo"},
		"written": {
			Source: "git:example/repo",
			Items: []syncapi.SyncManifestResource{{
				ResourceKind: syncdomain.KindVariation, ResourceLookupKey: "config/a",
				Fingerprint: fingerprint("a"), Version: 2,
			}},
		},
	}}

	loaded, err := NewStore(client, "git:example/repo").Load([]string{"fresh", "written"})

	require.NoError(t, err)
	require.Len(t, loaded.Resources, 1)
	assert.Equal(t, "written", loaded.Resources[0].ProjectKey)
}

func TestStoreLoadsProjectManifests(t *testing.T) {
	client := &manifestClient{manifests: map[string]syncapi.SyncManifest{
		"zeta": {
			Source: "git:example/repo",
			Items: []syncapi.SyncManifestResource{{
				ResourceKind: syncdomain.KindVariation, ResourceLookupKey: "config/b",
				Fingerprint: fingerprint("b"), Version: 4,
			}},
		},
		"alpha": {
			Source: "git:example/repo",
			Items: []syncapi.SyncManifestResource{{
				ResourceKind: syncdomain.KindVariation, ResourceLookupKey: "config/a",
				Fingerprint: fingerprint("a"), Version: 2,
			}},
		},
	}}

	loaded, err := NewStore(client, "git:example/repo").Load([]string{"zeta", "alpha", "alpha"})

	require.NoError(t, err)
	require.Equal(t, []Resource{
		{ResourceKind: syncdomain.KindVariation, ProjectKey: "alpha", LookupKey: "config/a", Fingerprint: fingerprint("a"), Version: 2},
		{ResourceKind: syncdomain.KindVariation, ProjectKey: "zeta", LookupKey: "config/b", Fingerprint: fingerprint("b"), Version: 4},
	}, loaded.Resources)
}

func TestStoreUpdatesWithRemoteVersions(t *testing.T) {
	client := &manifestClient{patchResponses: []syncapi.SyncManifest{{
		Source: "git:example/repo",
		Items: []syncapi.SyncManifestResource{
			{ResourceKind: syncdomain.KindVariation, ResourceLookupKey: "config/existing", Fingerprint: fingerprint("c"), Version: 4},
			{ResourceKind: syncdomain.KindTool, ResourceLookupKey: "search", Fingerprint: fingerprint("d"), Version: 1},
		},
	}}}
	store := NewStore(client, "git:example/repo")
	previous := Manifest{Resources: []Resource{
		{ResourceKind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/existing", Fingerprint: fingerprint("a"), Version: 3},
		{ResourceKind: syncdomain.KindSkill, ProjectKey: "project", LookupKey: "old", Fingerprint: fingerprint("b"), Version: 2},
	}}
	next := Manifest{Resources: []Resource{
		{
			ResourceKind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/existing",
			Fingerprint: fingerprint("c"), Version: 3,
			FingerprintSchema: syncdomain.ProjectionFingerprintSchema, ReferenceDigest: fingerprint("e"),
			AdapterBehavior: "markdown/1",
		},
		{ResourceKind: syncdomain.KindTool, ProjectKey: "project", LookupKey: "search", Fingerprint: fingerprint("d")},
	}}

	updated, err := store.Update(previous, next)

	require.NoError(t, err)
	require.Len(t, client.patches, 1)
	assert.Equal(t, []syncapi.SyncManifestUpsert{
		{ResourceKind: syncdomain.KindTool, ResourceLookupKey: "search", Fingerprint: fingerprint("d"), Version: 0},
		{ResourceKind: syncdomain.KindVariation, ResourceLookupKey: "config/existing", Fingerprint: fingerprint("c"), Version: 3},
	}, client.patches[0].upserts, "the upsert carries the fingerprint and the version, and no descriptor metadata")
	assert.Equal(t, []syncapi.SyncManifestDeletion{{
		ResourceKind: syncdomain.KindSkill, ResourceLookupKey: "old", Version: 2,
	}}, client.patches[0].deletions)
	assert.Equal(t, 4, updated.Resources[1].Version)
	assert.Empty(t, updated.Resources[1].FingerprintSchema, "the remote state has no descriptor metadata")
}

// The remote manifest records only the fingerprint, so a change to the
// descriptor metadata of a linked resource with the same fingerprint sends
// nothing. The sync.lock file keeps that metadata.
func TestStoreSendsNothingForADescriptorMetadataChange(t *testing.T) {
	client := &manifestClient{patchResponses: []syncapi.SyncManifest{{Source: "git:example/repo"}}}
	store := NewStore(client, "git:example/repo")
	previous := Manifest{Resources: []Resource{{
		ResourceKind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/linked",
		Fingerprint: fingerprint("a"), Version: 3,
	}}}
	next := Manifest{Resources: []Resource{{
		ResourceKind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/linked",
		Fingerprint: fingerprint("a"), Version: 3,
		FingerprintSchema: syncdomain.ProjectionFingerprintSchema, ReferenceDigest: fingerprint("e"),
		AdapterBehavior: "markdown/1",
	}}}

	_, err := store.Update(previous, next)

	require.NoError(t, err)
	assert.Empty(t, client.patches, "no patch for a change that the remote manifest cannot record")
}

func TestStoreReportsOptimisticConflict(t *testing.T) {
	client := &manifestClient{patchErr: errors.New(`{"code":"conflict","statusCode":409}`)}
	store := NewStore(client, "git:example/repo")
	previous := Manifest{Resources: []Resource{{
		ResourceKind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/variation",
		Fingerprint: fingerprint("a"), Version: 1,
	}}}
	next := previous
	next.Resources = append([]Resource(nil), previous.Resources...)
	next.Resources[0].Fingerprint = fingerprint("b")

	_, err := store.Update(previous, next)

	require.ErrorContains(t, err, `sync manifest for project "project" changed in LaunchDarkly`)
}

// A patch that LaunchDarkly refuses with a 403 names the action that the
// manifest write needs, so that the user knows which permission to ask for.
func TestStoreNamesTheMissingActionWhenThePatchIsForbidden(t *testing.T) {
	client := &manifestClient{
		manifests: map[string]syncapi.SyncManifest{"production": {Source: "git:example/repo"}},
		patchErr:  errors.New(`{"code":"forbidden","message":"Access to the requested resource was denied","statusCode":403}`),
	}
	store := NewStore(client, "git:example/repo")
	previous, err := store.Load([]string{"production"})
	require.NoError(t, err)
	next := previous.Clone()
	next.SetFingerprint(syncdomain.VariationID("production", "support", "default"), fingerprint("a"))

	_, err = store.Update(previous, next)

	problem, ok := syncdomain.ProblemFrom(err)
	require.True(t, ok, "a forbidden patch is a sync problem: %v", err)
	assert.Equal(t, syncdomain.ErrorSyncManifestForbidden, problem.Code)
	assert.Contains(t, problem.Message, `project "production"`)
	assert.Contains(t, problem.Suggestion, "updateSyncManifest")
	assert.Contains(t, problem.Suggestion, "proj/production:ai-code-sync/*")
	assert.True(t, syncapi.IsForbidden(err), "the cause stays in the chain")
}

func TestStoreReadsBackAnUncertainPatchThatSucceeded(t *testing.T) {
	applied := syncapi.SyncManifest{
		Source: "git:example/repo",
		Items: []syncapi.SyncManifestResource{{
			ResourceKind: syncdomain.KindVariation, ResourceLookupKey: "config/variation",
			Fingerprint: fingerprint("b"), Version: 2,
		}},
	}
	client := &manifestClient{
		manifests: map[string]syncapi.SyncManifest{"project": applied},
		patchErr:  uncertainPatchError(t),
	}
	previous := Manifest{Resources: []Resource{{
		ResourceKind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/variation",
		Fingerprint: fingerprint("a"), Version: 1,
	}}}
	next := previous.Clone()
	next.Resources[0].Fingerprint = fingerprint("b")

	updated, err := NewStore(client, "git:example/repo").Update(previous, next)

	require.NoError(t, err)
	require.Equal(t, []Resource{{
		ResourceKind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/variation",
		Fingerprint: fingerprint("b"), Version: 2,
	}}, updated.Resources)
}

// uncertainPatchError returns the error that the API client reports when a
// patch fails before LaunchDarkly sends a response.
func uncertainPatchError(t *testing.T) error {
	t.Helper()
	transport := &failingTransport{err: errors.New("connection reset")}
	_, err := syncapi.NewClient(transport, "token", "https://example.com").PatchSyncManifest("project", "source", nil, nil)
	require.True(t, syncapi.MutationMayHaveSucceeded(err))
	return err
}

type failingTransport struct {
	err error
}

func (transport *failingTransport) MakeRequest(string, string, string, string, url.Values, []byte, bool) ([]byte, error) {
	return nil, transport.err
}

func (transport *failingTransport) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, transport.err
}

func TestManifestValidation(t *testing.T) {
	valid := Resource{
		ResourceKind: syncdomain.KindVariation,
		ProjectKey:   "project",
		LookupKey:    "config/variation",
		Fingerprint:  fingerprint("a"),
	}

	tests := map[string]struct {
		mutate func(*Manifest)
		error  string
	}{
		"kind": {
			mutate: func(manifest *Manifest) { manifest.Resources[0].ResourceKind = "" },
			error:  "invalid resource kind",
		},
		"project traversal": {
			mutate: func(manifest *Manifest) { manifest.Resources[0].ProjectKey = ".." },
			error:  "invalid project key",
		},
		"lookup traversal": {
			mutate: func(manifest *Manifest) { manifest.Resources[0].LookupKey = "../variation" },
			error:  "invalid lookup key",
		},
		"empty lookup segment": {
			mutate: func(manifest *Manifest) { manifest.Resources[0].LookupKey = "config//variation" },
			error:  "invalid lookup key",
		},
		"fingerprint": {
			mutate: func(manifest *Manifest) { manifest.Resources[0].Fingerprint = "not-a-hash" },
			error:  "invalid fingerprint",
		},
		"duplicate": {
			mutate: func(manifest *Manifest) { manifest.Resources = append(manifest.Resources, manifest.Resources[0]) },
			error:  "duplicate manifest resource",
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			manifest := Manifest{Resources: []Resource{valid}}
			test.mutate(&manifest)
			require.ErrorContains(t, manifest.Validate(), test.error)
		})
	}
}

func TestManifestSupportsDifferentResourceIdentities(t *testing.T) {
	manifest := Manifest{
		Resources: []Resource{
			{ResourceKind: "tool", ProjectKey: "project", LookupKey: "weather", Fingerprint: fingerprint("a")},
			{ResourceKind: "skill", ProjectKey: "project", LookupKey: "support/summarize/v2", Fingerprint: fingerprint("b")},
		},
	}

	require.NoError(t, manifest.Validate())
}

func fingerprint(value string) string {
	return "sha256:" + strings.Repeat(value, 64)
}
