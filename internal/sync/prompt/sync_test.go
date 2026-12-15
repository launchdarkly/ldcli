package prompt

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
	syncmanifest "github.com/launchdarkly/ldcli/internal/sync/manifest"
)

// forbiddenProjectClient refuses each manifest write of one project with a
// 403 and records the project of each manifest patch.
type forbiddenProjectClient struct {
	forbidden string
	patched   []string
}

func (client *forbiddenProjectClient) MakeRequest(
	_ string, method string, path string, _ string, _ url.Values, _ []byte, _ bool,
) ([]byte, error) {
	if method != "PATCH" || !strings.HasSuffix(path, "/configs/sync/manifests") {
		return nil, nil
	}
	_, after, _ := strings.Cut(path, "/projects/")
	project, _, _ := strings.Cut(after, "/")
	client.patched = append(client.patched, project)
	if project == client.forbidden {
		return nil, errors.New(`{"code":"forbidden","statusCode":403}`)
	}
	return nil, errors.New(`{"code":"invalid_request","statusCode":400}`)
}

func (*forbiddenProjectClient) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

// A stale row that is in sync writes the manifest of its project when the
// save adopts the remote entry. In a sync of two projects, the check must
// find a denied write in that project before the other project applies.
func TestCheckManifestWriteAccessCoversTheProjectOfAStaleInSyncRow(t *testing.T) {
	push := PlannedResource{
		ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "production", LookupKey: "support/default"},
		Action: ActionUpdateServer,
	}
	stale := PlannedResource{
		ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "staging", LookupKey: "support/default"},
		Action: ActionInSync,
	}

	transport := &forbiddenProjectClient{forbidden: "staging"}
	client := syncapi.NewClient(transport, "token", "https://example.test")
	err := checkManifestWriteAccess(client, "git:example/repo", Plan{Resources: []PlannedResource{push, stale}})
	require.NoError(t, err, "an in-sync row that no other copy synced writes no manifest")
	assert.Equal(t, []string{"production"}, transport.patched)

	stale.SyncedElsewhere = true
	transport.patched = nil
	err = checkManifestWriteAccess(client, "git:example/repo", Plan{Resources: []PlannedResource{push, stale}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `your role cannot update the sync manifest for project "staging"`)
	assert.Contains(t, err.Error(), "Nothing was applied")
	assert.Equal(t, []string{"production", "staging"}, transport.patched, "the check covers both projects before any write")
}

// The manifest write is the only work of a stale row that is in sync. When
// the save fails, that row fails, and a row whose push happened keeps its
// success.
func TestFailUnrecordedRowsFailsOnlyTheStaleInSyncRows(t *testing.T) {
	stale := PlannedResource{
		ID:              ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "production", LookupKey: "support/default"},
		Action:          ActionInSync,
		SyncedElsewhere: true,
	}
	push := PlannedResource{
		ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "production", LookupKey: "support/other"},
		Action: ActionUpdateServer,
	}
	settled := PlannedResource{
		ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "production", LookupKey: "support/third"},
		Action: ActionInSync,
	}
	outcomes := []ResourceOutcome{
		{ID: stale.ID, Action: ActionInSync, Status: OutcomeSucceeded},
		{ID: push.ID, Action: ActionUpdateServer, Status: OutcomeSucceeded},
		{ID: settled.ID, Action: ActionInSync, Status: OutcomeSucceeded},
	}

	failUnrecordedRows(Plan{Resources: []PlannedResource{stale, push, settled}}, outcomes, errors.New("manifest write failed"))

	assert.Equal(t, OutcomeFailed, outcomes[0].Status)
	assert.Equal(t, "manifest entry not recorded: manifest write failed", outcomes[0].Error)
	assert.Equal(t, OutcomeSucceeded, outcomes[1].Status, "the push happened")
	assert.Equal(t, OutcomeSucceeded, outcomes[2].Status, "a row that no other copy synced has no manifest write")
}

// The save writes the projects in order and stops at the first failure. Only
// the stale row of a project that the save did not write fails. When every
// remote write succeeded and the sync.lock write failed, no stale row fails,
// because the remote manifest has each entry.
func TestFailUnrecordedRowsKeepsTheRowsOfTheWrittenProjects(t *testing.T) {
	first := PlannedResource{
		ID:              ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "production", LookupKey: "support/default"},
		Action:          ActionInSync,
		SyncedElsewhere: true,
	}
	second := PlannedResource{
		ID:              ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "staging", LookupKey: "support/default"},
		Action:          ActionInSync,
		SyncedElsewhere: true,
	}
	plan := Plan{Resources: []PlannedResource{first, second}}
	outcomes := func() []ResourceOutcome {
		return []ResourceOutcome{
			{ID: first.ID, Action: ActionInSync, Status: OutcomeSucceeded},
			{ID: second.ID, Action: ActionInSync, Status: OutcomeSucceeded},
		}
	}

	partial := outcomes()
	failUnrecordedRows(plan, partial, fmt.Errorf("save: %w", &syncmanifest.SaveError{
		Written: []string{"production"}, Err: errors.New("staging manifest write failed"),
	}))
	assert.Equal(t, OutcomeSucceeded, partial[0].Status, "the first project was written")
	assert.Equal(t, OutcomeFailed, partial[1].Status, "the second project was not written")
	assert.Equal(t, "manifest entry not recorded: save: staging manifest write failed", partial[1].Error)

	lockOnly := outcomes()
	failUnrecordedRows(plan, lockOnly, &syncmanifest.SaveError{
		Written: []string{"production", "staging"}, Err: errors.New("write sync.lock: disk full"),
	})
	assert.Equal(t, OutcomeSucceeded, lockOnly[0].Status, "the remote manifest has the entry")
	assert.Equal(t, OutcomeSucceeded, lockOnly[1].Status, "the remote manifest has the entry")
}
