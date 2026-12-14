package prompt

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
