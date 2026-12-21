package prompt

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
	synclocal "github.com/launchdarkly/ldcli/internal/sync/local"
	syncmanifest "github.com/launchdarkly/ldcli/internal/sync/manifest"
)

func TestExecutePlanDoesNotMutateReviewedManifest(t *testing.T) {
	id := ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/variation"}
	reviewedManifest := syncmanifest.Manifest{
		Resources: []syncmanifest.Resource{{
			ResourceKind: id.Kind,
			ProjectKey:   id.ProjectKey,
			LookupKey:    id.LookupKey,
			Fingerprint:  "reviewed",
		}},
	}
	plan := Plan{Resources: []PlannedResource{{
		ID:               id,
		Action:           ActionUpdateManifest,
		LocalFingerprint: "updated",
	}}}

	_, updatedManifest, err := executePlan("", synclocal.Store{}, syncapi.Client{}, reviewedManifest, plan, nil)

	require.NoError(t, err)
	assert.Equal(t, "reviewed", reviewedManifest.Resources[0].Fingerprint)
	assert.Equal(t, "updated", updatedManifest.Resources[0].Fingerprint)
}

func TestApplyServerChangeDoesNotRereadAfterDefinitiveAPIError(t *testing.T) {
	transport := &definitiveMutationAPI{}
	variation := testVariation("local")
	resource := PlannedResource{
		ID:     testResourceID(),
		Action: ActionUpdateServer,
		Local:  &variation,
	}

	client := syncapi.NewClient(transport, "token", "https://example.com")
	_, err := applyServerChange(client, newAttachmentResolver(client), resource)

	require.ErrorContains(t, err, `"statusCode":400`)
	assert.Zero(t, transport.reads)
}

func TestExecutePlanDoesNotMutateWhileConflictIsUnresolved(t *testing.T) {
	transport := &attachmentMutationAPI{
		current: syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}},
		version: 2,
	}
	client := syncapi.NewClient(transport, "token", "https://example.com")
	variation := testVariation("local")
	variation.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	variation.Attachments = []syncdomain.Attachment{{
		Kind: syncdomain.AttachmentTool,
		Tool: &syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "string"}},
	}}
	plan := Plan{Resources: []PlannedResource{
		{
			ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/first"},
			Action: ActionUpdateServer, Local: &variation,
		},
		{
			ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/second"},
			Action: ActionConflict, Local: &variation,
		},
	}}

	outcomes, _, err := executePlan("", synclocal.Store{}, client, syncmanifest.New(), plan, nil)

	require.ErrorContains(t, err, "cannot sync conflicted resource")
	assert.Empty(t, outcomes)
	assert.Zero(t, transport.reads)
	assert.Zero(t, transport.updates)
}

func TestExecutePlanSkipsEveryConsumerWhenSharedAttachmentFails(t *testing.T) {
	transport := &attachmentMutationAPI{
		current:   syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}},
		version:   2,
		updateErr: errors.New(`{"code":"invalid_request","statusCode":400}`),
	}
	client := syncapi.NewClient(transport, "token", "https://example.com")
	description := "Search all documentation"
	variation := syncdomain.Variation{
		Mode: syncdomain.VariationModeAgent, Key: "default", Name: "Support",
		Tools: []syncdomain.AttachmentRef{{Key: "search"}},
		Attachments: []syncdomain.Attachment{{
			Kind: syncdomain.AttachmentTool,
			Tool: &syncdomain.Tool{
				Key: "search", Description: &description, Schema: map[string]any{"type": "object"},
			},
		}},
	}
	plan := Plan{Resources: []PlannedResource{
		{
			ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/first"},
			Action: ActionUpdateServer, Local: &variation,
		},
		{
			ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/second"},
			Action: ActionUpdateServer, Local: &variation,
		},
	}}

	originalManifest := syncmanifest.New()
	originalManifest.SetFingerprint(
		syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "project", LookupKey: "search"},
		"sha256:reviewed",
	)
	outcomes, manifest, err := executePlan("", synclocal.Store{}, client, originalManifest, plan, nil)

	require.Error(t, err)
	require.Len(t, outcomes, 2)
	assert.Equal(t, OutcomeFailed, outcomes[0].Status)
	assert.Equal(t, OutcomeFailed, outcomes[1].Status)
	require.Len(t, manifest.Resources, 1)
	assert.Equal(t, "sha256:reviewed", manifest.Resources[0].Fingerprint)
	assert.Equal(t, 1, transport.updates)
	assert.Equal(t, 1, transport.reads)
}

func TestAttachmentVersioningDoesNotMutateReviewedVariation(t *testing.T) {
	transport := &attachmentMutationAPI{
		current: syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}},
		version: 2,
	}
	client := syncapi.NewClient(transport, "token", "https://example.com")
	variation := testVariation("local")
	variation.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	variation.Attachments = []syncdomain.Attachment{{
		Kind:    syncdomain.AttachmentTool,
		Version: 2,
		Tool:    &syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}},
	}}

	resolved, err := newAttachmentResolver(client).resolveVariation("project", variation)
	require.NoError(t, err)
	pinned, err := variation.PinnedToLatest()
	require.NoError(t, err)

	assert.Equal(t, 1, variation.Tools[0].Version)
	assert.Equal(t, 2, resolved.Tools[0].Version)
	assert.Equal(t, 2, pinned.Tools[0].Version)
}

func TestLinkedToolKeepsUnownedCustomParametersWhenPinned(t *testing.T) {
	oldDescription, newDescription := "Old", "New"
	transport := &attachmentMutationAPI{
		current: syncdomain.Tool{
			Key: "search", Description: &oldDescription,
			Schema:           map[string]any{"type": "object"},
			CustomParameters: map[string]any{"timeout": float64(5)},
		},
		version: 4,
	}
	client := syncapi.NewClient(transport, "token", "https://example.com")
	projection := syncdomain.ToolProjection{
		Description: &newDescription,
		FieldStates: map[syncdomain.Field]syncdomain.FieldState{
			syncdomain.FieldDescription: {Capability: syncdomain.CapabilityDirect, Known: true},
		},
	}
	variation := testVariation("local")
	variation.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	variation.Attachments = []syncdomain.Attachment{{
		Kind: syncdomain.AttachmentTool,
		Tool: &syncdomain.Tool{
			Key: "search", Description: &newDescription,
			Schema: map[string]any{"type": "object"},
		},
		Projection: projection,
	}}

	// The tool row reviewed the LaunchDarkly copy, so the push of the
	// variation can write the merge onto it.
	id := syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "project", LookupKey: "search"}
	source := syncdomain.Reference{File: "tool.json", Format: "json", Select: "$", Map: map[string]string{"description": "description"}}
	server := syncdomain.Attachment{Kind: syncdomain.AttachmentTool, Version: 4, Tool: &transport.current}
	reviewed, err := syncdomain.ProjectAttachment(server, source)
	require.NoError(t, err)
	fingerprint, err := syncdomain.FingerprintProjection(id, reviewed)
	require.NoError(t, err)
	resolver := newAttachmentResolver(client)
	resolver.review(PlannedResource{ID: id, Source: &source, ServerAttachment: &server, ServerFingerprint: fingerprint})

	resolved, err := resolver.resolveVariation("project", variation)
	require.NoError(t, err)
	require.Len(t, resolved.Tools, 1)
	assert.Equal(t, 5, resolved.Tools[0].Version)
	assert.Equal(t, map[string]any{"timeout": float64(5)}, transport.current.CustomParameters)
	assert.Equal(t, newDescription, *transport.current.Description)
}

func TestLinkedToolWithoutARowIsNotWrittenByAVariationPush(t *testing.T) {
	oldDescription, newDescription := "Old", "New"
	transport := &attachmentMutationAPI{
		current: syncdomain.Tool{Key: "search", Description: &oldDescription, Schema: map[string]any{"type": "object"}},
		version: 4,
	}
	client := syncapi.NewClient(transport, "token", "https://example.com")
	variation := testVariation("local")
	variation.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	variation.Attachments = []syncdomain.Attachment{{
		Kind: syncdomain.AttachmentTool,
		Tool: &syncdomain.Tool{Key: "search", Description: &newDescription, Schema: map[string]any{"type": "object"}},
		Projection: syncdomain.ToolProjection{
			Description: &newDescription,
			FieldStates: map[syncdomain.Field]syncdomain.FieldState{
				syncdomain.FieldDescription: {Capability: syncdomain.CapabilityDirect, Known: true},
			},
		},
	}}

	_, err := newAttachmentResolver(client).resolveVariation("project", variation)

	require.Error(t, err, "a linked tool without a row was in sync at the review, so the difference is a change after it")
	problem, ok := syncdomain.ProblemFrom(err)
	require.True(t, ok)
	assert.Equal(t, syncdomain.ErrorStateChanged, problem.Code)
	assert.Equal(t, oldDescription, *transport.current.Description, "LaunchDarkly is not written")
	assert.Equal(t, 4, transport.version)
}

func TestApplyResourceChangeRefreshesPinsWithCompleteServerModel(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	authored := testVariation("Local")
	authored.ModelConfigKey = "claude"
	authored.Model = map[string]any{"temperature": 0.2}
	authored.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	authored.Attachments = []syncdomain.Attachment{{
		Kind:    syncdomain.AttachmentTool,
		Version: 1,
		Tool:    &syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}},
	}}
	_, err := store.Add([]synclocal.VariationFile{{
		ProjectKey: "production",
		ConfigKey:  "support",
		Variation:  authored,
	}})
	require.NoError(t, err)

	canonicalLocal := authored
	canonicalLocal.ModelConfigVersion = 7
	canonicalLocal.Model = map[string]any{"modelName": "claude-sonnet", "temperature": 0.2}
	server := canonicalLocal
	server.Name = "Server"
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	server.Attachments[0].Version = 2
	resource := PlannedResource{
		ID:                           testResourceID(),
		Action:                       ActionUpdateLocal,
		Local:                        &canonicalLocal,
		Server:                       &server,
		ServerHasStaleAttachmentPins: true,
	}
	transport := &variationUpdateAPI{}
	client := syncapi.NewClient(transport, "token", "https://example.com")

	pins, err := applyResourceChange(
		root,
		store,
		client,
		newAttachmentResolver(client),
		resource,
		&authored,
	)

	require.NoError(t, err)
	var request struct {
		ModelConfigVersion int                        `json:"modelConfigVersion"`
		Model              map[string]any             `json:"model"`
		Tools              []syncdomain.AttachmentRef `json:"tools"`
	}
	require.NoError(t, json.Unmarshal(transport.body, &request))
	assert.Equal(t, 7, request.ModelConfigVersion)
	assert.Equal(t, map[string]any{"modelName": "claude-sonnet", "temperature": 0.2}, request.Model)
	require.Len(t, request.Tools, 1)
	assert.Equal(t, 2, request.Tools[0].Version)
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 2}}, pins)
}

type variationUpdateAPI struct {
	body []byte
}

func (api *variationUpdateAPI) MakeRequest(
	_ string,
	method string,
	_ string,
	_ string,
	_ url.Values,
	body []byte,
	_ bool,
) ([]byte, error) {
	if method == "PATCH" {
		api.body = body
	}
	return []byte(`{}`), nil
}

func (*variationUpdateAPI) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

type attachmentMutationAPI struct {
	current   syncdomain.Tool
	version   int
	reads     int
	updates   int
	updateErr error
}

func (api *attachmentMutationAPI) MakeRequest(
	_ string,
	method string,
	_ string,
	_ string,
	_ url.Values,
	body []byte,
	_ bool,
) ([]byte, error) {
	switch method {
	case "GET":
		api.reads++
	case "PATCH":
		api.updates++
		if api.updateErr != nil {
			return nil, api.updateErr
		}
		if err := json.Unmarshal(body, &api.current); err != nil {
			return nil, err
		}
		api.current.Key = "search"
		api.version++
	}
	return json.Marshal(struct {
		syncdomain.Tool
		Version int `json:"version"`
	}{Tool: api.current, Version: api.version})
}

func (*attachmentMutationAPI) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

type definitiveMutationAPI struct {
	reads int
}

func (api *definitiveMutationAPI) MakeRequest(
	_ string,
	method string,
	_ string,
	_ string,
	_ url.Values,
	_ []byte,
	_ bool,
) ([]byte, error) {
	if method == "GET" {
		api.reads++
		return []byte(`{"key":"support","mode":"agent","variations":[]}`), nil
	}
	return nil, errors.New(`{"code":"invalid_request","statusCode":400}`)
}

func (*definitiveMutationAPI) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

// Another working copy can create the same tool or skill first. A create that
// gets a 409 reads the attachment again, and succeeds when LaunchDarkly has
// the local content.
func TestPublishReadsAgainAfterACreateConflict(t *testing.T) {
	description := "Search the docs"
	local := syncdomain.Attachment{Kind: syncdomain.AttachmentTool, Upsert: true, Tool: &syncdomain.Tool{
		Key: "search", Description: &description, Schema: map[string]any{"type": "object"},
	}}

	tests := map[string]struct {
		remote    string
		wantError string
	}{
		"same content":      {remote: `{"key":"search","description":"Search the docs","schema":{"type":"object"},"version":1}`},
		"different content": {remote: `{"key":"search","schema":{"type":"string"},"version":1}`, wantError: `tool "search" changed concurrently`},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			transport := &createConflictAPI{remote: test.remote}
			client := syncapi.NewClient(transport, "token", "https://example.com")

			published, err := newAttachmentResolver(client).resolve("project", local, true)

			if test.wantError != "" {
				require.ErrorContains(t, err, test.wantError)
				require.ErrorContains(t, err, `"statusCode":409`)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 1, published.Version)
			assert.Equal(t, []string{"GET", "POST", "GET"}, transport.methods)
		})
	}
}

func TestPublishCreatesAnAttachmentOnlyWithUpsert(t *testing.T) {
	tests := map[string]struct {
		attachment syncdomain.Attachment
		want       string
	}{
		"tool": {
			attachment: syncdomain.Attachment{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{Key: "refund", Schema: map[string]any{}}},
			want: `tool "refund" does not exist in LaunchDarkly. ` +
				`To create it, add "upsert": true to its file and run ldcli sync tools --project project --key refund.`,
		},
		"skill": {
			attachment: syncdomain.Attachment{Kind: syncdomain.AttachmentSkill, Skill: &syncdomain.Skill{Key: "handoff", Markdown: "# Handoff\n"}},
			want: `skill "handoff" does not exist in LaunchDarkly. ` +
				"To create it, add upsert: true to its front matter and run ldcli sync skills --project project --key handoff.",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			client := syncapi.NewClient(&createConflictAPI{}, "token", "https://example.com")

			_, err := newAttachmentResolver(client).resolve("project", test.attachment, false)

			require.EqualError(t, err, test.want)
		})
	}
}

func TestApplyServerChangeReadsAgainAfterAVariationCreateConflict(t *testing.T) {
	local := testVariation("New")
	resource := PlannedResource{ID: testResourceID(), Action: ActionCreateServer, Local: &local}
	var err error
	resource.LocalFingerprint, err = syncdomain.FingerprintVariation(resource.ID.ProjectKey, resource.ID.LookupKey, local)
	require.NoError(t, err)

	tests := map[string]struct {
		remote    syncdomain.Variation
		wantError string
	}{
		"same content":      {remote: local},
		"different content": {remote: testVariation("Other"), wantError: "server variation changed concurrently"},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			remote, err := json.Marshal(map[string]any{"key": "support", "mode": "agent", "variations": []syncdomain.Variation{test.remote}})
			require.NoError(t, err)
			client := syncapi.NewClient(&createConflictAPI{remote: string(remote)}, "token", "https://example.com")

			_, err = applyServerChange(client, newAttachmentResolver(client), resource)

			if test.wantError != "" {
				require.ErrorContains(t, err, test.wantError)
				return
			}
			require.NoError(t, err)
		})
	}
}

// createConflictAPI answers each create with a 409. A read returns remote
// after the create, and a 404 before it.
type createConflictAPI struct {
	remote  string
	created bool
	methods []string
}

func (api *createConflictAPI) MakeRequest(_ string, method string, _ string, _ string, _ url.Values, _ []byte, _ bool) ([]byte, error) {
	api.methods = append(api.methods, method)
	switch {
	case method == "POST":
		api.created = true
		return nil, errors.New(`{"code":"conflict","statusCode":409}`)
	case api.created:
		return []byte(api.remote), nil
	default:
		return nil, errors.New(`{"code":"not_found","statusCode":404}`)
	}
}

func (*createConflictAPI) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

func TestExecutePlanAppliesToolRows(t *testing.T) {
	tool := func(description string, version int) *syncdomain.Attachment {
		return &syncdomain.Attachment{Kind: syncdomain.AttachmentTool, Version: version, Tool: &syncdomain.Tool{
			Key: "search", Description: &description, Schema: map[string]any{"type": "object"},
		}}
	}
	baseline := *tool("Old", 0)
	id := baseline.ID("production")

	tests := map[string]struct {
		local, server   *syncdomain.Attachment
		wantAction      Action
		wantVersion     int
		wantDescription string
	}{
		"push":   {local: tool("New", 0), server: tool("Old", 2), wantAction: ActionUpdateServer, wantVersion: 3, wantDescription: "New"},
		"pull":   {local: tool("Old", 0), server: tool("New", 5), wantAction: ActionUpdateLocal, wantVersion: 5, wantDescription: "New"},
		"delete": {local: tool("Old", 0), wantAction: ActionDeleteLocal},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			store := synclocal.NewStore(root)
			_, err := store.ReplaceAttachments([]syncdomain.SyncedAttachment{{ProjectKey: "production", Attachment: *test.local}})
			require.NoError(t, err)
			resource := planAttachment(id, test.local, test.server, attachmentFingerprint(t, baseline), true)
			require.Equal(t, test.wantAction, resource.Action)
			transport := &attachmentMutationAPI{current: *tool("Old", 0).Tool, version: 2}
			client := syncapi.NewClient(transport, "token", "https://example.com")
			manifest := syncmanifest.New()
			manifest.SetFingerprint(id, resource.BaselineFingerprint)

			outcomes, next, err := executePlan(root, store, client, manifest, Plan{Resources: []PlannedResource{resource}}, nil)

			require.NoError(t, err)
			require.Len(t, outcomes, 1)
			assert.Equal(t, OutcomeSucceeded, outcomes[0].Status)
			assert.Equal(t, test.wantVersion, outcomes[0].Version)
			local, err := synclocal.CompileAttachments(root, func(syncdomain.ResourceID) bool { return true })
			require.NoError(t, err)
			if test.wantDescription == "" {
				assert.Empty(t, local)
				assert.Empty(t, next.Resources, "a deletion removes the baseline")
				return
			}
			require.Len(t, local, 1)
			assert.Equal(t, test.wantDescription, *local[0].Attachment.Tool.Description)
			assert.Equal(t, attachmentFingerprint(t, *tool("New", 0)), next.Resources[0].Fingerprint)
		})
	}
}

// A tool deletion runs after every variation row, so that the pull of a
// variation that drops the tool runs first. Without that pull, the variation
// still uses the file, and the deletion keeps it.
func TestExecutePlanDeletesAToolOnlyAfterNoVariationUsesIt(t *testing.T) {
	tool := testAttachment(syncdomain.AttachmentTool, "local")
	withTool := testVariation("support")
	withTool.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	withTool.Attachments = []syncdomain.Attachment{tool}
	withoutTool := testVariation("support")
	deletion := planAttachment(tool.ID("production"), &tool, nil, attachmentFingerprint(t, tool), true)
	require.Equal(t, ActionDeleteLocal, deletion.Action)
	pull := PlannedResource{ID: testResourceID(), Action: ActionUpdateLocal, Local: &withTool, Server: &withoutTool}
	variationDeletion := PlannedResource{ID: testResourceID(), Action: ActionDeleteLocal, Local: &withTool}

	for name, test := range map[string]struct {
		resources []PlannedResource
		wantError string
	}{
		"the variation pull drops the tool": {resources: []PlannedResource{deletion, pull}},
		"the variation is deleted":          {resources: []PlannedResource{deletion, variationDeletion}},
		"no pull":                           {resources: []PlannedResource{deletion}, wantError: "variation production/support/default still uses it"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			store := synclocal.NewStore(root)
			_, err := store.Add([]synclocal.VariationFile{{ProjectKey: "production", ConfigKey: "support", Variation: withTool}})
			require.NoError(t, err)

			outcomes, _, err := executePlan(root, store, syncapi.Client{}, syncmanifest.New(), Plan{Resources: test.resources}, nil)

			toolFile := filepath.Join(root, syncdomain.RootDir, "production", "tools", "search.json")
			_, statErr := os.Stat(toolFile)
			if test.wantError != "" {
				require.ErrorContains(t, err, test.wantError)
				assert.Equal(t, OutcomeFailed, outcomes[0].Status)
				assert.NoError(t, statErr)
				return
			}
			require.NoError(t, err)
			assert.ErrorIs(t, statErr, os.ErrNotExist)
			assert.Equal(t, []ResourceID{deletion.ID, pull.ID}, []ResourceID{outcomes[0].ID, outcomes[1].ID}, "outcomes stay in plan order")
		})
	}
}

// A tool row runs before the variations that use the tool. A variation push
// that newly attaches the tool must pin the content that the tool row pulled,
// and must not publish its older local copy.
func TestExecutePlanPushPinsAToolThatTheSamePlanPulled(t *testing.T) {
	old, pulled := testAttachment(syncdomain.AttachmentTool, "old"), testAttachment(syncdomain.AttachmentTool, "new")
	pulled.Version = 5
	withTool := testVariation("support")
	withTool.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	withTool.Attachments = []syncdomain.Attachment{old}
	withoutTool := testVariation("support")
	root := t.TempDir()
	store := synclocal.NewStore(root)
	_, err := store.Add([]synclocal.VariationFile{{ProjectKey: "production", ConfigKey: "support", Variation: withTool}})
	require.NoError(t, err)

	toolRow := planAttachment(old.ID("production"), &old, &pulled, attachmentFingerprint(t, old), true)
	require.Equal(t, ActionUpdateLocal, toolRow.Action)
	push := PlannedResource{
		ID: testResourceID(), Action: ActionUpdateServer, Local: &withTool, Server: &withoutTool,
		LocalFingerprint: fingerprintOf(t, withTool),
	}
	current := testAttachment(syncdomain.AttachmentTool, "new")
	api := &settleAPI{tool: attachmentMutationAPI{current: *current.Tool, version: 5}}
	manifest := syncmanifest.New()
	manifest.SetFingerprint(toolRow.ID, toolRow.BaselineFingerprint)

	outcomes, next, err := executePlan(root, store, syncapi.NewClient(api, "token", "https://example.com"),
		manifest, Plan{Resources: []PlannedResource{toolRow, push}}, nil)

	require.NoError(t, err)
	assert.Equal(t, 0, api.tool.updates, "the push must not publish the old local copy")
	require.Len(t, api.variations, 1)
	assert.JSONEq(t, `[{"key":"search","version":5}]`, string(api.variations[0]["tools"]))
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 5}}, outcomes[1].pins)
	assert.Equal(t, attachmentFingerprint(t, pulled), fingerprintIn(next, toolRow.ID), "sync.lock records the pulled tool")
	withPulled := withTool
	withPulled.Attachments = []syncdomain.Attachment{pulled}
	assert.Equal(t, fingerprintOf(t, withPulled), fingerprintIn(next, push.ID))
	assert.Equal(t, "new", *readLocalTool(t, root).Description)
}

// A variation pull that newly references a tool must keep the edit that a
// tool row before it pushed. If that push fails, the pull fails too, so that
// it cannot write the old LaunchDarkly copy over the edit.
func TestExecutePlanPullKeepsAToolThatTheSamePlanPushed(t *testing.T) {
	for name, test := range map[string]struct {
		updateErr error
		wantError string
	}{
		"the tool push succeeds": {},
		"the tool push fails":    {updateErr: errors.New(`{"code":"forbidden","statusCode":403}`), wantError: "forbidden"},
	} {
		t.Run(name, func(t *testing.T) {
			edited, remote := testAttachment(syncdomain.AttachmentTool, "new"), testAttachment(syncdomain.AttachmentTool, "old")
			remote.Version = 2
			withTool := testVariation("support")
			withTool.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 2}}
			withTool.Attachments = []syncdomain.Attachment{remote}
			withoutTool := testVariation("support")
			root := t.TempDir()
			store := synclocal.NewStore(root)
			_, err := store.Add([]synclocal.VariationFile{{ProjectKey: "production", ConfigKey: "support", Variation: withoutTool}})
			require.NoError(t, err)
			_, err = store.ReplaceAttachments([]syncdomain.SyncedAttachment{{ProjectKey: "production", Attachment: edited}})
			require.NoError(t, err)

			toolRow := planAttachment(edited.ID("production"), &edited, &remote, attachmentFingerprint(t, remote), true)
			require.Equal(t, ActionUpdateServer, toolRow.Action)
			pull := PlannedResource{
				ID: testResourceID(), Action: ActionUpdateLocal, Local: &withoutTool, Server: &withTool,
				ServerFingerprint: fingerprintOf(t, withTool),
			}
			current := testAttachment(syncdomain.AttachmentTool, "old")
			api := &settleAPI{tool: attachmentMutationAPI{current: *current.Tool, version: 2, updateErr: test.updateErr}}

			outcomes, next, err := executePlan(root, store, syncapi.NewClient(api, "token", "https://example.com"),
				syncmanifest.New(), Plan{Resources: []PlannedResource{toolRow, pull}}, nil)

			assert.Equal(t, "new", *readLocalTool(t, root).Description, "the local edit stays")
			if test.wantError != "" {
				require.ErrorContains(t, err, test.wantError)
				assert.Equal(t, OutcomeFailed, outcomes[1].Status, "the pull must not run")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "new", *api.tool.current.Description)
			assert.Equal(t, attachmentFingerprint(t, edited), fingerprintIn(next, toolRow.ID))
			withEdit := withTool
			withEdit.Attachments = []syncdomain.Attachment{edited}
			assert.Equal(t, fingerprintOf(t, withEdit), fingerprintIn(next, pull.ID))
		})
	}
}

func TestExecutePlanDefersLinkedPromptPullUntilSharedAttachmentSucceeds(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local prompt.\n"), 0o644))
	empty := []syncdomain.AttachmentRef{}
	id := testResourceID()
	reference := syncdomain.Reference{File: "prompt.md", Format: "markdown", Tools: &empty}
	_, err := store.WriteDescriptor(id, reference)
	require.NoError(t, err)
	compiled, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, compiled, 1)

	edited := testAttachment(syncdomain.AttachmentTool, "new")
	remote := testAttachment(syncdomain.AttachmentTool, "old")
	remote.Version = 2
	_, err = store.ReplaceAttachments([]syncdomain.SyncedAttachment{{
		ProjectKey: "production", Attachment: edited,
	}})
	require.NoError(t, err)
	toolRow := planAttachment(edited.ID("production"), &edited, &remote, attachmentFingerprint(t, remote), true)
	require.Equal(t, ActionUpdateServer, toolRow.Action)

	server := compiled[0].Variation
	server.Instructions = "Server prompt."
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 2}}
	server.Attachments = []syncdomain.Attachment{remote}
	serverProjection, err := syncdomain.ProjectVariation(server, reference)
	require.NoError(t, err)
	localFingerprint, err := syncdomain.FingerprintProjection(id, compiled[0].Projection)
	require.NoError(t, err)
	serverFingerprint, err := syncdomain.FingerprintProjection(id, serverProjection)
	require.NoError(t, err)
	pull := PlannedResource{
		ID: id, Action: ActionUpdateLocal, Source: &reference,
		Local: &compiled[0].Variation, Server: &server, ServerMode: syncdomain.VariationModeAgent,
		LocalProjection: compiled[0].Projection, ServerProjection: serverProjection,
		LocalFingerprint: localFingerprint, ServerFingerprint: serverFingerprint,
	}
	current := testAttachment(syncdomain.AttachmentTool, "old")
	api := &settleAPI{tool: attachmentMutationAPI{
		current: *current.Tool, version: 2,
		updateErr: errors.New(`{"code":"forbidden","statusCode":403}`),
	}}

	outcomes, _, err := executePlan(
		root, store, syncapi.NewClient(api, "token", "https://example.com"),
		syncmanifest.New(), Plan{Resources: []PlannedResource{toolRow, pull}}, nil,
	)

	require.ErrorContains(t, err, "forbidden")
	assert.Equal(t, OutcomeFailed, outcomes[0].Status)
	assert.Equal(t, OutcomeFailed, outcomes[1].Status)
	content, readErr := os.ReadFile(filepath.Join(root, "prompt.md"))
	require.NoError(t, readErr)
	assert.Equal(t, "Local prompt.\n", string(content))
	descriptor, readErr := os.ReadFile(filepath.Join(
		root, syncdomain.RootDir, "production", "configs", "support", "default.ref.yaml",
	))
	require.NoError(t, readErr)
	assert.Contains(t, string(descriptor), "tools: []")
	assert.NotContains(t, string(descriptor), "key: search")
}

func TestExecutePlanAppliesIndependentSourceGroups(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	ids := []syncdomain.ResourceID{
		syncdomain.VariationID("production", "first", "default"),
		syncdomain.VariationID("production", "second", "default"),
	}
	references := []syncdomain.Reference{
		{File: "first.md", Format: "markdown"},
		{File: "second.md", Format: "markdown"},
	}
	for index, reference := range references {
		require.NoError(t, os.WriteFile(
			filepath.Join(root, reference.File),
			[]byte("Local "+ids[index].LookupKey+".\n"),
			0o644,
		))
		_, err := store.WriteDescriptor(ids[index], reference)
		require.NoError(t, err)
	}
	compiled, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, compiled, 2)

	var resources []PlannedResource
	for index := range compiled {
		local := compiled[index]
		server := local.Variation
		server.Instructions = "Server " + local.LookupKey + "."
		serverProjection, projectionErr := syncdomain.ProjectVariation(server, *local.Source)
		require.NoError(t, projectionErr)
		localFingerprint, fingerprintErr := syncdomain.FingerprintProjection(local.ID(), local.Projection)
		require.NoError(t, fingerprintErr)
		serverFingerprint, fingerprintErr := syncdomain.FingerprintProjection(local.ID(), serverProjection)
		require.NoError(t, fingerprintErr)
		resources = append(resources, PlannedResource{
			ID: local.ID(), Action: ActionUpdateLocal, Source: local.Source,
			Local: &local.Variation, Server: &server, ServerMode: syncdomain.VariationModeAgent,
			LocalProjection: local.Projection, ServerProjection: serverProjection,
			LocalFingerprint: localFingerprint, ServerFingerprint: serverFingerprint,
		})
	}
	resources[0].LocalFingerprint = "sha256:stale"

	reviewed := append([]PlannedResource(nil), resources...)
	checkSourcePublications(root, reviewed, nil)
	assert.Equal(t, ActionError, reviewed[0].Action)
	assert.Equal(t, ActionUpdateLocal, reviewed[1].Action)

	outcomes, _, err := executePlan(
		root, store, syncapi.Client{}, syncmanifest.New(), Plan{Resources: resources}, nil,
	)

	require.Error(t, err)
	assert.Equal(t, OutcomeFailed, outcomes[0].Status)
	assert.Equal(t, OutcomeSucceeded, outcomes[1].Status)
	first, readErr := os.ReadFile(filepath.Join(root, "first.md"))
	require.NoError(t, readErr)
	assert.Equal(t, "Local first/default.\n", string(first))
	second, readErr := os.ReadFile(filepath.Join(root, "second.md"))
	require.NoError(t, readErr)
	assert.Equal(t, "Server second/default.\n", string(second))
}

func TestExecutePlanFailsEveryRowOfAGroupWhenOneMemberDoesNotVerify(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "lib"), 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(root, "lib", "prompts.py"), []byte("A = \"Local a\"\nB = \"Local b\"\n"), 0o644,
	))
	for _, name := range []string{"A", "B"} {
		_, err := store.WriteDescriptor(
			syncdomain.VariationID("production", "support", strings.ToLower(name)),
			syncdomain.Reference{
				File: "lib/prompts.py", Format: "python", Select: `constants[id="` + name + `"]`,
				Map: map[string]string{"prompt": "$"},
			},
		)
		require.NoError(t, err)
	}
	compiled, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, compiled, 2)

	var resources []PlannedResource
	for index := range compiled {
		local := compiled[index]
		server := local.Variation
		server.Instructions = "Server " + local.LookupKey + "."
		serverProjection, projectionErr := syncdomain.ProjectVariation(server, *local.Source)
		require.NoError(t, projectionErr)
		localFingerprint, fingerprintErr := syncdomain.FingerprintProjection(local.ID(), local.Projection)
		require.NoError(t, fingerprintErr)
		serverFingerprint, fingerprintErr := syncdomain.FingerprintProjection(local.ID(), serverProjection)
		require.NoError(t, fingerprintErr)
		resources = append(resources, PlannedResource{
			ID: local.ID(), Action: ActionUpdateLocal, Source: local.Source,
			Local: &local.Variation, Server: &server, ServerMode: syncdomain.VariationModeAgent,
			LocalProjection: local.Projection, ServerProjection: serverProjection,
			LocalFingerprint: localFingerprint, ServerFingerprint: serverFingerprint,
		})
	}
	// The second member does not compile to the reviewed server state.
	resources[1].ServerFingerprint = "sha256:other"

	outcomes, next, err := executePlan(
		root, store, syncapi.Client{}, syncmanifest.New(), Plan{Resources: resources}, nil,
	)

	require.Error(t, err)
	assert.Equal(t, OutcomeFailed, outcomes[0].Status, "the member that verified fails with its group")
	assert.Equal(t, OutcomeFailed, outcomes[1].Status)
	assert.Contains(t, outcomes[0].Error, resources[1].ID.String())
	assert.False(t, next.Has(resources[0].ID), "no member of the group is recorded against the rewritten file")
	assert.False(t, next.Has(resources[1].ID))
}

// A pull of one variation and a push of another, both reading one constant,
// is refused at plan time. The refusal of the pull names the shared source,
// the other variation, and how to split them, though the push is in the run.
func TestPlanRefusesAPullThatSharesASourceWithAPushAndSaysHowToSplitThem(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "agents"), 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(root, "agents", "support_agent.py"), []byte("AGENT = \"Local\"\n"), 0o644,
	))
	reference := syncdomain.Reference{
		File: "agents/support_agent.py", Format: "python", Select: `constants[id="AGENT"]`,
		Map: map[string]string{"prompt": "$"},
	}
	for _, key := range []string{"ld-owned", "code-owned"} {
		_, err := store.WriteDescriptor(syncdomain.VariationID("production", key, "default"), reference)
		require.NoError(t, err)
	}
	compiled, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, compiled, 2)

	var resources []PlannedResource
	var pull, push int
	for index := range compiled {
		local := compiled[index]
		server := local.Variation
		action := ActionUpdateServer
		if local.ID() == syncdomain.VariationID("production", "ld-owned", "default") {
			server.Instructions = "From LaunchDarkly."
			action = ActionUpdateLocal
			pull = len(resources)
		} else {
			push = len(resources)
		}
		serverProjection, projectionErr := syncdomain.ProjectVariation(server, *local.Source)
		require.NoError(t, projectionErr)
		localFingerprint, fingerprintErr := syncdomain.FingerprintProjection(local.ID(), local.Projection)
		require.NoError(t, fingerprintErr)
		serverFingerprint, fingerprintErr := syncdomain.FingerprintProjection(local.ID(), serverProjection)
		require.NoError(t, fingerprintErr)
		resources = append(resources, PlannedResource{
			ID: local.ID(), Action: action, Source: local.Source,
			Local: &local.Variation, Server: &server, ServerMode: syncdomain.VariationModeAgent,
			LocalProjection: local.Projection, ServerProjection: serverProjection,
			LocalFingerprint: localFingerprint, ServerFingerprint: serverFingerprint,
		})
	}

	checkSourcePublications(root, resources, nil)

	require.Equal(t, ActionError, resources[pull].Action, "refusing the pull is correct")
	require.NotNil(t, resources[pull].Problem)
	err = Plan{Resources: resources}.BlockingError()
	require.Error(t, err)
	message := err.Error()
	assert.Contains(t, message, "cannot sync "+resources[pull].ID.Label())
	assert.NotContains(t, message, "non-target projection")
	assert.Contains(t, message, "agents/support_agent.py")
	assert.Contains(t, message, `constants[id="AGENT"]`)
	assert.Contains(t, message, resources[push].ID.Label())
	assert.Contains(t, message, "own constant")
	assert.Contains(t, message, "same owner")
}

// Two linked agents read one constant, and both pull: the first pulls its
// prompt, which edits the constant, and the second pulls a new name. The
// group passes the check as one unit, because the second agent is a target of
// the write. The plan previews the group the same way, so the valid group
// does not fail a row, and each row shows the shared file.
func TestPlanPreviewsAGroupThatSharesAnEditAsOneUnit(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "agents"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents", "triage.py"), []byte(
		"from agents import Agent\n"+
			"TRIAGE_PROMPT = \"Sort the request.\"\n"+
			"triage_a = Agent(name=\"A\", instructions=TRIAGE_PROMPT)\n"+
			"triage_b = Agent(name=\"B\", instructions=TRIAGE_PROMPT)\n",
	), 0o644))
	_, err := store.WriteDescriptor(syncdomain.VariationID("production", "triage", "a"), syncdomain.Reference{
		File: "agents/triage.py", Format: "python", Select: `agents[id="triage_a"]`,
		Map: map[string]string{"prompt": "instructions"},
	})
	require.NoError(t, err)
	_, err = store.WriteDescriptor(syncdomain.VariationID("production", "triage", "b"), syncdomain.Reference{
		File: "agents/triage.py", Format: "python", Select: `agents[id="triage_b"]`,
		Map: map[string]string{"prompt": "instructions", "name": "name"},
	})
	require.NoError(t, err)
	compiled, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, compiled, 2)

	var resources []PlannedResource
	for index := range compiled {
		local := compiled[index]
		server := local.Variation
		if local.LookupKey == "triage/a" {
			server.Instructions = "Sort the request into billing or returns."
		} else {
			server.Name = "Triage B"
		}
		serverProjection, projectionErr := syncdomain.ProjectVariation(server, *local.Source)
		require.NoError(t, projectionErr)
		localFingerprint, fingerprintErr := syncdomain.FingerprintProjection(local.ID(), local.Projection)
		require.NoError(t, fingerprintErr)
		serverFingerprint, fingerprintErr := syncdomain.FingerprintProjection(local.ID(), serverProjection)
		require.NoError(t, fingerprintErr)
		resources = append(resources, PlannedResource{
			ID: local.ID(), Action: ActionUpdateLocal, Source: local.Source,
			Local: &local.Variation, Server: &server, ServerMode: syncdomain.VariationModeAgent,
			LocalProjection: local.Projection, ServerProjection: serverProjection,
			LocalFingerprint: localFingerprint, ServerFingerprint: serverFingerprint,
		})
	}

	checkSourcePublications(root, resources, nil)

	for _, resource := range resources {
		assert.Equal(t, ActionUpdateLocal, resource.Action, resource.ID.Label())
		assert.Nil(t, resource.Problem, resource.ID.Label())
		require.Len(t, resource.Files, 1, resource.ID.Label())
		assert.Equal(t, "agents/triage.py", resource.Files[0].Path)
		assert.Contains(t, string(resource.Files[0].After), "TRIAGE_PROMPT = \"Sort the request into billing or returns.\"\n")
		assert.Contains(t, string(resource.Files[0].After), "triage_b = Agent(name=\"Triage B\", instructions=TRIAGE_PROMPT)\n")
	}
}

// The source check runs again after a conflict resolution. A pull that was
// valid alone can then join a group that fails. The row drops the file
// previews of the first pass, so the review and the JSON output show no
// file for the failed pull.
func TestSecondSourceCheckDropsTheFilesOfAPullThatNowFails(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "agents"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents", "triage.py"), []byte(
		"from agents import Agent\n"+
			"triage_a = Agent(name=\"A\", instructions=\"Sort A.\")\n"+
			"triage_b = Agent(name=\"B\", instructions=\"Sort B.\")\n",
	), 0o644))
	for _, key := range []string{"a", "b"} {
		_, err := store.WriteDescriptor(syncdomain.VariationID("production", "triage", key), syncdomain.Reference{
			File: "agents/triage.py", Format: "python", Select: `agents[id="triage_` + key + `"]`,
			Map: map[string]string{"prompt": "instructions"},
		})
		require.NoError(t, err)
	}
	compiled, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, compiled, 2)

	var resources []PlannedResource
	for index := range compiled {
		local := compiled[index]
		server := local.Variation
		server.Instructions = "Sort again."
		serverProjection, projectionErr := syncdomain.ProjectVariation(server, *local.Source)
		require.NoError(t, projectionErr)
		localFingerprint, fingerprintErr := syncdomain.FingerprintProjection(local.ID(), local.Projection)
		require.NoError(t, fingerprintErr)
		serverFingerprint, fingerprintErr := syncdomain.FingerprintProjection(local.ID(), serverProjection)
		require.NoError(t, fingerprintErr)
		// The second row is a conflict in the first pass, so only the first
		// row pulls, and its preview is valid alone. The source of the
		// second row changed after the plan, so its pull cannot verify.
		action := ActionUpdateLocal
		if local.LookupKey == "triage/b" {
			action, localFingerprint = ActionConflict, "sha256:stale"
		}
		resources = append(resources, PlannedResource{
			ID: local.ID(), Action: action, Source: local.Source,
			Local: &local.Variation, Server: &server, ServerMode: syncdomain.VariationModeAgent,
			LocalProjection: local.Projection, ServerProjection: serverProjection,
			LocalFingerprint: localFingerprint, ServerFingerprint: serverFingerprint,
		})
	}

	checkSourcePublications(root, resources, nil)
	require.Equal(t, ActionUpdateLocal, resources[0].Action)
	require.Len(t, resources[0].Files, 1, "the first pass previews the valid pull")

	// LaunchDarkly wins the conflict, so both rows pull into one file as
	// one group, and the stale row fails the group.
	resources[1].Action = ActionUpdateLocal
	checkSourcePublications(root, resources, nil)

	for _, resource := range resources {
		assert.Equal(t, ActionError, resource.Action, resource.ID.Label())
		assert.Empty(t, resource.Files, "a failed pull shows no file")
	}
	var output bytes.Buffer
	require.NoError(t, writePlanOutput(&output, outputJSON, Plan{Resources: resources}, true))
	assert.NotContains(t, output.String(), `"files"`)
}

// notFoundAPI answers every read with a 404.
type notFoundAPI struct{}

func (notFoundAPI) MakeRequest(string, string, string, string, url.Values, []byte, bool) ([]byte, error) {
	return nil, errors.New(`{"code":"not_found","statusCode":404}`)
}

func (notFoundAPI) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

func TestLinkedPublishOfAMissingToolAsksToCreateOrDetach(t *testing.T) {
	client := syncapi.NewClient(notFoundAPI{}, "token", "https://example.com")
	description := "Linked"
	linked := syncdomain.Attachment{
		Kind: syncdomain.AttachmentTool,
		Tool: &syncdomain.Tool{Key: "search", Description: &description, Schema: map[string]any{"type": "object"}},
		Projection: syncdomain.ToolProjection{
			Description: &description,
			FieldStates: map[syncdomain.Field]syncdomain.FieldState{
				syncdomain.FieldDescription: {Capability: syncdomain.CapabilityDirect, Known: true},
			},
		},
	}
	managed := syncdomain.Attachment{
		Kind: syncdomain.AttachmentTool,
		Tool: &syncdomain.Tool{Key: "lookup", Description: &description, Schema: map[string]any{"type": "object"}},
	}

	_, linkedErr := newAttachmentResolver(client).publish("project", linked, false)
	_, managedErr := newAttachmentResolver(client).publish("project", managed, false)

	require.EqualError(t, linkedErr, `tool "search" does not exist in LaunchDarkly. Run link again with --upsert to create it, or create it in LaunchDarkly and run sync again. `+
		"To stop syncing it, run ldcli sync tools detach --project project --key search.")
	require.EqualError(t, managedErr, `tool "lookup" does not exist in LaunchDarkly. `+
		`To create it, add "upsert": true to its file and run ldcli sync tools --project project --key lookup.`)
}

// settleAPI serves the tool "search" like attachmentMutationAPI, and records
// the body of each variation update.
type settleAPI struct {
	tool       attachmentMutationAPI
	variations []map[string]json.RawMessage
}

func (api *settleAPI) MakeRequest(
	accessToken, method, path, contentType string, query url.Values, body []byte, isBeta bool,
) ([]byte, error) {
	if strings.Contains(path, "/ai-tools/") {
		return api.tool.MakeRequest(accessToken, method, path, contentType, query, body, isBeta)
	}
	var request map[string]json.RawMessage
	if err := json.Unmarshal(body, &request); err != nil {
		return nil, err
	}
	api.variations = append(api.variations, request)
	return []byte(`{}`), nil
}

func (*settleAPI) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

func fingerprintOf(t *testing.T, variation syncdomain.Variation) string {
	t.Helper()
	value, err := syncdomain.FingerprintVariation("production", "support/default", variation)
	require.NoError(t, err)
	return value
}

func fingerprintIn(manifest syncmanifest.Manifest, id ResourceID) string {
	for _, resource := range manifest.Resources {
		if resource.ID() == id {
			return resource.Fingerprint
		}
	}
	return ""
}

func readLocalTool(t *testing.T, root string) syncdomain.Tool {
	t.Helper()
	local, err := synclocal.CompileAttachments(root, func(syncdomain.ResourceID) bool { return true })
	require.NoError(t, err)
	require.Len(t, local, 1)
	return *local[0].Attachment.Tool
}

// A settled row of a managed variation is aligned on the mapped fields of
// its linked tools. The aligned linked tool keeps its projection on the local
// side, because a publish merges the mapped fields onto the LaunchDarkly copy
// through it, and a copy without one is written whole.
func TestSettledRowKeepsTheProjectionOfALinkedTool(t *testing.T) {
	direct := syncdomain.FieldState{Capability: syncdomain.CapabilityDirect, Known: true}
	description := "Shared"
	linked := syncdomain.Attachment{
		Kind: syncdomain.AttachmentTool,
		Tool: &syncdomain.Tool{Key: "search", Description: &description, Schema: map[string]any{"type": "object"}},
		Projection: syncdomain.ToolProjection{
			Description: &description, Schema: &map[string]any{"type": "object"},
			FieldStates: map[syncdomain.Field]syncdomain.FieldState{syncdomain.FieldDescription: direct, syncdomain.FieldSchema: direct},
		},
	}
	oldLookup := "Old lookup"
	newLookup := "New lookup"
	managed := syncdomain.Attachment{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{Key: "lookup", Description: &oldLookup}}
	settled := syncdomain.Attachment{Kind: syncdomain.AttachmentTool, Version: 2, Tool: &syncdomain.Tool{Key: "lookup", Description: &newLookup}}
	local := testVariation("local")
	local.Tools = []syncdomain.AttachmentRef{{Key: "lookup"}, {Key: "search"}}
	local.Attachments = []syncdomain.Attachment{managed, linked}
	resolver := newAttachmentResolver(syncapi.Client{})
	resolver.settle(syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "lookup"}, settled, nil)
	resource := PlannedResource{ID: testResourceID(), Action: ActionUpdateServer, Local: &local}

	result, err := resolver.settledRow(resource)

	require.NoError(t, err)
	require.Len(t, result.Local.Attachments, 2)
	assert.Equal(t, "New lookup", *result.Local.Attachments[0].Tool.Description, "the pulled managed tool is settled")
	assert.NotNil(t, result.Local.Attachments[1].Projection, "the linked tool keeps its projection for the publish")
	assert.Nil(t, result.Local.Attachments[1].Tool.CustomParameters)
}

// lockedMutationAPI answers every write with the 403 that the sync lock sends
// for a variation that code owns, with the given message.
type lockedMutationAPI struct{ message string }

func (api lockedMutationAPI) MakeRequest(_ string, method string, _ string, _ string, _ url.Values, _ []byte, _ bool) ([]byte, error) {
	if method == "PATCH" {
		body, _ := json.Marshal(map[string]any{"code": "managed_in_code", "message": api.message, "statusCode": 403})
		return nil, errors.New(string(body))
	}
	return []byte(`{}`), nil
}

func (lockedMutationAPI) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

// A write that the sync lock rejects is a variation_managed_in_code problem
// about that variation, not a missing permission.
func TestApplyServerChangeReportsALockRejectionForTheVariation(t *testing.T) {
	variation := testVariation("local")
	resource := PlannedResource{ID: testResourceID(), Action: ActionUpdateServer, Local: &variation}
	client := syncapi.NewClient(lockedMutationAPI{message: "X is managed in code."}, "token", "https://example.com")

	_, err := applyServerChange(client, newAttachmentResolver(client), resource)

	problem, ok := syncdomain.ProblemFrom(err)
	require.True(t, ok, "err: %v", err)
	assert.Equal(t, syncdomain.ErrorVariationManagedInCode, problem.Code)
	assert.Contains(t, problem.Message, "because it is managed in code")
	assert.Equal(t, resource.ID.Label(), problem.Resource)
}
