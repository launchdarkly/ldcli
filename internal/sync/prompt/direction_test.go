package prompt

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/internal/resources"
	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
	synclocal "github.com/launchdarkly/ldcli/internal/sync/local"
	syncmanifest "github.com/launchdarkly/ldcli/internal/sync/manifest"
)

type emptySettingsTransport struct{}

var _ resources.Client = emptySettingsTransport{}

func (emptySettingsTransport) MakeRequest(
	string, string, string, string, url.Values, []byte, bool,
) ([]byte, error) {
	return []byte(`{"items":[]}`), nil
}

func (emptySettingsTransport) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

func TestEnforceDirectionUsesLaunchDarklySetting(t *testing.T) {
	local := testVariation("local")
	server := testVariation("server")
	source := &syncdomain.Reference{File: "agents.py", Format: "python"}

	codeCanonical := PlannedResource{
		ID: testResourceID(), Action: ActionUpdateLocal, Local: &local, Server: &server, Source: source,
	}
	enforceDirection(&codeCanonical, syncdomain.SyncDirectionCodeCanonical)
	assert.Equal(t, ActionUpdateServer, codeCanonical.Action)

	serverCanonical := PlannedResource{
		ID: testResourceID(), Action: ActionUpdateServer, Local: &local, Server: &server, Source: source,
	}
	enforceDirection(&serverCanonical, syncdomain.SyncDirectionServerCanonical)
	assert.Equal(t, ActionUpdateLocal, serverCanonical.Action)
}

func TestDeletedLinkedResourceRequiresDetach(t *testing.T) {
	resource := PlannedResource{
		ID: testResourceID(), Action: ActionDeleteLocal,
		Source: &syncdomain.Reference{File: "agents.py", Format: "python"},
	}

	enforceDirection(&resource, syncdomain.SyncDirectionBoth)

	assert.Equal(t, ActionError, resource.Action)
	require.NotNil(t, resource.Problem)
	assert.Equal(t, syncdomain.ErrorResourceDeleted, resource.Problem.Code)
	assert.Equal(t,
		"Run ldcli sync prompts detach --project production --config-key support --key default.",
		resource.Problem.Suggestion,
	)

	resource.Action, resource.Error, resource.Problem = ActionDeleteLocal, "", nil
	enforceDirection(&resource, syncdomain.SyncDirectionCodeCanonical)
	assert.Equal(t, ActionError, resource.Action)
	assert.Equal(t, syncdomain.ErrorResourceDeleted, resource.Problem.Code)

	toolID := ResourceID{Kind: syncdomain.KindTool, ProjectKey: "acme", LookupKey: "refund"}
	tool := PlannedResource{
		ID: toolID, Action: ActionDeleteLocal,
		Source: &syncdomain.Reference{File: "tools.json", Format: "json"},
	}
	enforceDirection(&tool, syncdomain.SyncDirectionCodeCanonical)
	assert.Equal(t,
		"Run ldcli sync tools detach --project acme --key refund.",
		tool.Problem.Suggestion,
	)
}

// A create of a linked resource has nothing in LaunchDarkly for a setting
// to govern yet, so a missing setting does not block it.
func TestCreateOfALinkedResourceNeedsNoSetting(t *testing.T) {
	local := testVariation("local")
	resources := []PlannedResource{{
		ID: testResourceID(), Action: ActionCreateServer, Upsert: true, Local: &local,
		Source: &syncdomain.Reference{File: "agents.py", Format: "python"},
	}}
	client := syncapi.NewClient(emptySettingsTransport{}, "token", "https://example.com")

	err := applySourceDirections(client, resources, false)

	require.NoError(t, err)
	assert.Equal(t, ActionCreateServer, resources[0].Action)
}

func TestMissingToolSettingIsActionable(t *testing.T) {
	id := ResourceID{Kind: syncdomain.KindTool, ProjectKey: "project", LookupKey: "lookup"}
	resources := []PlannedResource{{
		ID: id, Source: &syncdomain.Reference{File: "tools.json", Format: "json"},
	}}
	client := syncapi.NewClient(emptySettingsTransport{}, "token", "https://example.com")

	err := applySourceDirections(client, resources, false)

	problem, ok := syncdomain.ProblemFrom(err)
	require.True(t, ok)
	assert.Equal(t, syncdomain.ErrorSyncSettingUnavailable, problem.Code)
	assert.Equal(t, id.Label(), problem.Resource)
	assert.Contains(t, problem.Suggestion, "does not provide a tool sync setting")
}

func TestFormatOneBaselineWithoutOptionalMetadataRemainsReadable(t *testing.T) {
	resource := PlannedResource{
		ID:     testResourceID(),
		Action: ActionInSync,
		Source: &syncdomain.Reference{
			File: "agents.py", Format: "python", Select: `agents[id="support"]`,
			Map: map[string]string{"prompt": "instructions"},
		},
	}
	baseline := syncmanifest.Resource{
		ResourceKind: resource.ID.Kind,
		ProjectKey:   resource.ID.ProjectKey,
		LookupKey:    resource.ID.LookupKey,
		Fingerprint:  "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}

	checkSourceBaseline(&resource, baseline, true)

	assert.Equal(t, ActionInSync, resource.Action)
	assert.Nil(t, resource.Problem)
}

func TestRecordAttachmentStateKeepsProjectionFingerprint(t *testing.T) {
	root := t.TempDir()
	source := `import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
const server = new McpServer({ name: "orders", version: "1" });
server.registerTool("lookup", {
  description: "Look up an order.",
  inputSchema: { type: "object" },
}, handler);
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "tools.ts"), []byte(source), 0o644))
	id := syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "project", LookupKey: "lookup"}
	reference := syncdomain.Reference{
		File: "tools.ts", Format: "typescript", Select: `tools[id="lookup"]`,
		Map: map[string]string{"description": "description"},
	}
	content, err := synclocal.RenderDescriptor(id, reference)
	require.NoError(t, err)
	descriptor, err := synclocal.ReferencePath(id)
	require.NoError(t, err)
	descriptor = filepath.Join(root, filepath.FromSlash(descriptor))
	require.NoError(t, os.MkdirAll(filepath.Dir(descriptor), 0o755))
	require.NoError(t, os.WriteFile(descriptor, content, 0o644))
	description := "Look up an order."
	attachment := syncdomain.Attachment{
		Kind: syncdomain.AttachmentTool,
		Tool: &syncdomain.Tool{
			Key: "lookup", Description: &description, Schema: map[string]any{"type": "object"},
		},
	}
	manifest := syncmanifest.New()

	err = recordAttachmentState(&manifest, root, "project", []syncdomain.Attachment{attachment}, func(ResourceID) bool { return true })

	require.NoError(t, err)
	require.Len(t, manifest.Resources, 1)
	assert.Equal(t, syncdomain.ProjectionFingerprintSchema, manifest.Resources[0].FingerprintSchema)
	full, err := syncdomain.FingerprintAttachment("project", attachment)
	require.NoError(t, err)
	assert.NotEqual(t, full, manifest.Resources[0].Fingerprint)
}

// A code-canonical resource pushes only if LaunchDarkly still has the last
// sync of this working copy. Without a baseline, it pushes as before.
func TestCodeCanonicalPushChecksTheBaseline(t *testing.T) {
	local, server := testVariation("local"), testVariation("server")
	for name, test := range map[string]struct {
		action      Action
		baseline    string
		localFP     string
		serverFP    string
		want        Action
		serverNewer bool
	}{
		"local changed":        {ActionUpdateServer, "base", "local", "base", ActionUpdateServer, false},
		"LaunchDarkly changed": {ActionUpdateLocal, "base", "base", "server", ActionConflict, true},
		"both changed":         {ActionConflict, "base", "local", "server", ActionConflict, true},
		"no baseline":          {ActionConflict, "", "local", "server", ActionUpdateServer, false},
	} {
		t.Run(name, func(t *testing.T) {
			resource := PlannedResource{
				ID: testResourceID(), Action: test.action, Local: &local, Server: &server,
				BaselineFingerprint: test.baseline, LocalFingerprint: test.localFP, ServerFingerprint: test.serverFP,
			}

			enforceDirection(&resource, syncdomain.SyncDirectionCodeCanonical)
			forced := []PlannedResource{resource}
			holdNewerPushes(forced, true)
			resources := []PlannedResource{resource}
			holdNewerPushes(resources, false)
			resource = resources[0]

			assert.Equal(t, test.want, resource.Action)
			assert.Equal(t, test.serverNewer, resource.serverNewer)
			if !test.serverNewer {
				assert.Nil(t, resource.Problem)
				return
			}
			require.NotNil(t, resource.Problem)
			assert.Equal(t, syncdomain.ErrorLaunchDarklyNewer, resource.Problem.Code)
			assert.Equal(t,
				"LaunchDarkly has a newer version of variation production/support/default than this working copy's last sync. "+
					"Pull the latest changes from Git and run sync again, or pass --force to overwrite it.",
				resource.Problem.Error(),
			)

			assert.Equal(t, ActionUpdateServer, forced[0].Action, "--force pushes as before")
			assert.True(t, forced[0].directionOverride)
			assert.False(t, forced[0].serverNewer)
			assert.Nil(t, forced[0].Problem)
			assert.Empty(t, forced[0].Error)
		})
	}
}

// The baseline check does not change the other cases: a server-canonical
// resource still pulls, and a conflict over a shared attachment still asks.
func TestBaselineCheckKeepsOtherDirectionsAndAttachmentConflicts(t *testing.T) {
	local, server := testVariation("local"), testVariation("server")
	pull := PlannedResource{
		ID: testResourceID(), Action: ActionConflict, Local: &local, Server: &server,
		BaselineFingerprint: "base", LocalFingerprint: "local", ServerFingerprint: "server",
	}
	enforceDirection(&pull, syncdomain.SyncDirectionServerCanonical)
	assert.Equal(t, ActionUpdateLocal, pull.Action)
	assert.False(t, pull.serverNewer)

	attachment := PlannedResource{
		ID: testResourceID(), Action: ActionConflict, Local: &local, Server: &server, attachmentConflict: true,
		BaselineFingerprint: "base", LocalFingerprint: "local", ServerFingerprint: "server",
	}
	enforceDirection(&attachment, syncdomain.SyncDirectionCodeCanonical)
	assert.Equal(t, ActionConflict, attachment.Action)
	assert.False(t, attachment.serverNewer, "the user still chooses a side for the attachment")
	assert.Nil(t, attachment.Problem)

	// A shared tool that changed in LaunchDarkly also changes the
	// fingerprint of the variation, so the direction pushes over a newer
	// version first. The attachment check then makes the row a conflict over
	// the tool, and the hold keeps that conflict a choice of sides.
	shared := PlannedResource{
		ID: testResourceID(), Action: ActionUpdateLocal, Local: &local, Server: &server,
		BaselineFingerprint: "base", LocalFingerprint: "base", ServerFingerprint: "server",
	}
	enforceDirection(&shared, syncdomain.SyncDirectionCodeCanonical)
	require.Equal(t, ActionUpdateServer, shared.Action)
	shared.Action, shared.attachmentConflict = ActionConflict, true
	rows := []PlannedResource{shared}
	holdNewerPushes(rows, false)
	assert.Equal(t, ActionConflict, rows[0].Action)
	assert.False(t, rows[0].serverNewer, "the attachment conflict is not a newer LaunchDarkly version")
	assert.Nil(t, rows[0].Problem)
}
