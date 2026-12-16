package prompt

import (
	"bytes"
	"encoding/json"
	"io"
	"net/url"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	lderrors "github.com/launchdarkly/ldcli/internal/errors"
	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	synclocal "github.com/launchdarkly/ldcli/internal/sync/local"
	syncmanifest "github.com/launchdarkly/ldcli/internal/sync/manifest"
)

func TestResolvedConflictAction(t *testing.T) {
	local := testVariation("local")
	server := testVariation("server")

	tests := []struct {
		name       string
		resource   PlannedResource
		resolution ConflictResolution
		expected   Action
	}{
		{"LaunchDarkly updates an existing local resource", PlannedResource{Local: &local, Server: &server}, ConflictUseLaunchDarkly, ActionUpdateLocal},
		{"LaunchDarkly restores a missing local resource", PlannedResource{Server: &server}, ConflictUseLaunchDarkly, ActionUpdateLocal},
		{"LaunchDarkly deletion removes the local resource", PlannedResource{Local: &local}, ConflictUseLaunchDarkly, ActionDeleteLocal},
		{"local updates an existing server resource", PlannedResource{Local: &local, Server: &server}, ConflictUseLocal, ActionUpdateServer},
		{"local creates a missing server resource", PlannedResource{Local: &local}, ConflictUseLocal, ActionCreateServer},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.expected, resolvedConflictAction(test.resource, test.resolution))
		})
	}
}

func TestApplyConflictResolutionsDoesNotChangeReviewedPlan(t *testing.T) {
	id := testResourceID()
	sharedID := id
	sharedID.LookupKey = "config/shared"
	local, server := testVariation("local"), testVariation("server")
	reviewed := Plan{Resources: []PlannedResource{
		{ID: id, Action: ActionConflict, Local: &local, Server: &server},
		{ID: sharedID, Action: ActionUpdateServer, Local: &local, Server: &server},
	}}

	resolved := applyConflictResolutions(reviewed, map[ResourceID]ConflictResolution{id: ConflictUseLaunchDarkly, sharedID: ConflictUseLaunchDarkly})

	assert.Equal(t, ActionConflict, reviewed.Resources[0].Action)
	assert.Equal(t, ActionUpdateServer, reviewed.Resources[1].Action)
	assert.Equal(t, ActionUpdateLocal, resolved.Resources[0].Action)
	assert.Equal(t, ActionUpdateLocal, resolved.Resources[1].Action)
}

func TestApplyLocalChangeRestoresMissingConflictFile(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	oldDescription := "Old local content"
	existing := testVariation("Existing")
	existing.Key = "existing"
	existing.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	existing.Attachments = []syncdomain.Attachment{{
		Kind: syncdomain.AttachmentTool,
		Tool: &syncdomain.Tool{
			Key:         "search",
			Description: &oldDescription,
			Schema:      map[string]any{"type": "object"},
		},
	}}
	_, err := store.Add([]synclocal.VariationFile{{
		ProjectKey: "production",
		ConfigKey:  "support",
		Variation:  existing,
	}})
	require.NoError(t, err)

	serverDescription := "Current server content"
	server := testVariation("server")
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 2}}
	server.Attachments = []syncdomain.Attachment{{
		Kind:    syncdomain.AttachmentTool,
		Version: 2,
		Tool: &syncdomain.Tool{
			Key:         "search",
			Description: &serverDescription,
			Schema:      map[string]any{"type": "object"},
		},
	}}
	resource := PlannedResource{
		ID:     testResourceID(),
		Action: ActionUpdateLocal,
		Server: &server,
	}

	require.NoError(t, applyLocalChange(store, resource))

	resources, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, resources, 2)
	var restored syncdomain.SyncedResource
	for _, localResource := range resources {
		if localResource.LookupKey == resource.ID.LookupKey {
			restored = localResource
		}
	}
	assert.True(t, restored.Upsert)
	require.Len(t, restored.Variation.Attachments, 1)
	assert.Equal(t, serverDescription, *restored.Variation.Attachments[0].Tool.Description)
}

func TestWriteConflictChoice(t *testing.T) {
	var output bytes.Buffer
	writeConflictChoice(&output, conflictChoice{resolution: ConflictUseLocal})
	writeConflictChoice(&output, conflictChoice{aborted: true})
	assert.Equal(t, "Using local.\nSync canceled; conflict left unresolved.\n", output.String())
}

func TestResolveConflictsShowsDiffBeforePrompt(t *testing.T) {
	plan := divergentPlan(t)
	var output bytes.Buffer
	input := strings.NewReader("\x1b[B\x1b[B\r")
	options := Options{Input: input, ErrorOutput: &output}

	result, err := resolveConflicts(options, plan, input, true, nil)

	require.NoError(t, err)
	assert.False(t, result.aborted)
	assert.Equal(t, ConflictUseLocal, result.resolutions[testResourceID()])
	rendered := output.String()
	assert.Contains(t, rendered, "LaunchDarkly now")
	assert.Contains(t, rendered, "Local file now")
	assert.Less(t, strings.Index(rendered, "LaunchDarkly now"), strings.Index(rendered, "Using local."))
}

func TestWriteConflictNamesTheResourcesThatOneChoiceCovers(t *testing.T) {
	conflict := divergentPlan(t).Resources[0]
	shared := conflict
	shared.ID.LookupKey = "support/shared"
	shared.Action = ActionUpdateServer

	var single, group bytes.Buffer
	require.NoError(t, writeConflict(&single, conflictGroup{resources: []PlannedResource{conflict}}))
	require.NoError(t, writeConflict(&group, conflictGroup{resources: []PlannedResource{conflict, shared}}))

	assert.True(t, strings.HasPrefix(single.String(),
		"\nConflict: variation production/support/default changed on both sides.\n\n      Variation content (changed)\n"))
	assert.True(t, strings.HasPrefix(group.String(),
		"\nConflict: variation production/support/default changed on both sides. "+
			"It shares a changed tool or skill with variation production/support/shared, so one choice covers them all.\n"))
	assert.Contains(t, group.String(), "\n  variation production/support/shared\n")
	assert.Equal(t, 2, strings.Count(group.String(), "Variation content (changed)"))
}

func TestResolveConflictsRequiresTerminalEvenWithYes(t *testing.T) {
	plan := divergentPlan(t)
	input := strings.NewReader("")

	_, err := resolveConflicts(Options{Input: input, ErrorOutput: &bytes.Buffer{}, Yes: true}, plan, input, false, nil)

	require.ErrorContains(t, err, "requires --conflict or --resolve")
}

func TestResolveConflictsUsesNonInteractivePolicy(t *testing.T) {
	plan := divergentPlan(t)
	id := testResourceID()
	options := Options{
		ConflictPolicy: ConflictPolicy{
			Default:   ConflictUseLaunchDarkly,
			Overrides: map[ResourceID]ConflictResolution{id: ConflictUseLocal},
		},
		ErrorOutput: io.Discard,
	}

	result, err := resolveConflicts(options, plan, strings.NewReader(""), false, nil)

	require.NoError(t, err)
	assert.Equal(t, ConflictUseLocal, result.resolutions[id])
}

func TestResolveConflictsReturnsErrorForExplicitAbort(t *testing.T) {
	plan := divergentPlan(t)
	options := Options{
		ConflictPolicy: ConflictPolicy{Default: ConflictAbort},
		ErrorOutput:    io.Discard,
	}

	_, err := resolveConflicts(options, plan, strings.NewReader(""), false, nil)

	require.ErrorContains(t, err, "sync conflict left unresolved")
}

func TestConflictPolicyRejectsContradictorySharedAttachmentChoices(t *testing.T) {
	first, second := testResourceID(), testResourceID()
	second.LookupKey = "config/second"
	policy := ConflictPolicy{Overrides: map[ResourceID]ConflictResolution{
		first: ConflictUseLocal, second: ConflictUseLaunchDarkly,
	}}

	_, _, err := policy.resolve(conflictGroup{resources: []PlannedResource{{ID: first}, {ID: second}}})

	require.ErrorContains(t, err, "same shared attachment")
}

func TestGroupConflictsDeduplicatesSharedAttachment(t *testing.T) {
	server := testVariation("support")
	local := server
	server.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	local.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	server.Attachments = []syncdomain.Attachment{{
		Kind: syncdomain.AttachmentTool,
		Tool: &syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}},
	}}
	local.Attachments = []syncdomain.Attachment{{
		Kind: syncdomain.AttachmentTool,
		Tool: &syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "string"}},
	}}
	local.Name = "Locally renamed"
	first := PlannedResource{
		ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/first"},
		Action: ActionConflict, Local: &local, Server: &server, Diff: variationDiff(&server, &local),
	}
	first.changedAttachments = changedAttachmentIDs(first)
	second := first
	second.ID.LookupKey = "config/second"

	groups := groupConflicts(Plan{Resources: []PlannedResource{first, second}})

	require.Len(t, groups, 1)
	assert.Len(t, groups[0].resources, 2)
}

func TestGroupConflictsConnectsMixedChangesAcrossSharedAttachments(t *testing.T) {
	tool := ResourceID{Kind: syncdomain.KindTool, ProjectKey: "project", LookupKey: "search"}
	skill := ResourceID{Kind: syncdomain.KindSkill, ProjectKey: "project", LookupKey: "support"}
	resources := []PlannedResource{
		{
			ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/first"},
			Action: ActionConflict, changedAttachments: []ResourceID{tool},
		},
		{
			ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/second"},
			Action: ActionConflict, changedAttachments: []ResourceID{tool, skill},
		},
		{
			ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/third"},
			Action: ActionConflict, changedAttachments: []ResourceID{skill},
		},
		{
			ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/fourth"},
			Action: ActionUpdateServer, changedAttachments: []ResourceID{skill},
		},
		{
			ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/error"},
			Action: ActionError, changedAttachments: []ResourceID{skill},
		},
	}

	groups := groupConflicts(Plan{Resources: resources})

	require.Len(t, groups, 1)
	assert.Len(t, groups[0].resources, 4)
}

func TestGroupConflictsJoinsAToolRowAndTheVariationsThatUseIt(t *testing.T) {
	description := "Search the docs"
	local := syncdomain.Attachment{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{
		Key: "search", Description: &description, Schema: map[string]any{"type": "object"},
	}}
	server := syncdomain.Attachment{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}}}
	toolID := local.ID("project")
	tool := planAttachment(toolID, &local, &server, "sha256:baseline", true)
	require.Equal(t, ActionConflict, tool.Action)
	variation := func(lookupKey string) PlannedResource {
		return PlannedResource{
			ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: lookupKey},
			Action: ActionUpdateServer, changedAttachments: []ResourceID{toolID},
		}
	}

	groups := groupConflicts(Plan{Resources: []PlannedResource{tool, variation("config/first"), variation("config/second")}})

	require.Len(t, groups, 1)
	assert.Len(t, groups[0].resources, 3)
	assert.Equal(t, toolID, groups[0].resources[0].ID)
}

func TestRunWorkspaceSyncAppliesConflictChoiceAfterRevalidation(t *testing.T) {
	root := t.TempDir()
	baseline, local, server := testVariation("baseline"), testVariation("local"), testVariation("server")
	localStore, manifestStore := writeConflictWorkspace(t, root, baseline, local)
	api := &conflictAPI{variation: &server}
	runner := NewRunner(api)
	input := strings.NewReader("\x1b[B\x1b[B\r")
	runner.isTerminal = func(actual io.Reader, _ io.Writer) bool { return actual == input }
	var output bytes.Buffer

	err := runner.runWorkspaceSync(
		Options{
			AccessToken: "token", BaseURI: "https://example.test", Yes: true, Input: input,
			Output: &output, ErrorOutput: &output,
		},
		syncWorkspace{root: root, local: localStore, baselines: manifestStore},
		nil,
	)

	require.NoError(t, err)
	require.NotNil(t, api.variation)
	assert.Equal(t, local.Name, api.variation.Name)
	assert.Contains(t, api.requests, "PATCH")
}

func TestRunWorkspaceSyncAbortsConflictWithoutWriting(t *testing.T) {
	root := t.TempDir()
	baseline, local, server := testVariation("baseline"), testVariation("local"), testVariation("server")
	localStore, manifestStore := writeConflictWorkspace(t, root, baseline, local)
	api := &conflictAPI{variation: &server}
	runner := NewRunner(api)
	input := strings.NewReader("\x1b[B\x1b[B\x1b[B\r")
	runner.isTerminal = func(actual io.Reader, _ io.Writer) bool { return actual == input }
	var output bytes.Buffer

	err := runner.runWorkspaceSync(
		Options{
			AccessToken: "token", BaseURI: "https://example.test", Yes: true, Input: input,
			Output: &output, ErrorOutput: &output,
		},
		syncWorkspace{root: root, local: localStore, baselines: manifestStore},
		nil,
	)

	require.NoError(t, err)
	require.NotNil(t, api.variation)
	assert.Equal(t, server.Name, api.variation.Name)
	assert.NotContains(t, api.requests, "PATCH")
	assert.Contains(t, output.String(), "Sync canceled; conflict left unresolved.")
}

func TestRunWorkspaceSyncAbortsAttachmentConflictWithoutWriting(t *testing.T) {
	root := t.TempDir()
	baseline, local, server := attachmentConflictVariations()
	localStore, manifestStore := writeConflictWorkspace(t, root, baseline, local)
	api := &conflictAPI{variation: &server, tool: server.Attachments[0]}
	runner := NewRunner(api)
	input := strings.NewReader("\x1b[B\x1b[B\x1b[B\r")
	runner.isTerminal = func(actual io.Reader, _ io.Writer) bool { return actual == input }
	var output bytes.Buffer

	err := runner.runWorkspaceSync(
		Options{
			AccessToken: "token", BaseURI: "https://example.test", Yes: true, Input: input,
			Output: &output, ErrorOutput: &output,
		},
		syncWorkspace{root: root, local: localStore, baselines: manifestStore},
		nil,
	)

	require.NoError(t, err)
	assert.NotContains(t, api.requests, "PATCH")
	assert.Equal(t, "Changed in LaunchDarkly", *api.tool.Tool.Description)

	resources, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, resources, 1)
	require.Len(t, resources[0].Variation.Attachments, 1)
	assert.Equal(t, "Changed locally", *resources[0].Variation.Attachments[0].Tool.Description)
	assert.Contains(t, output.String(), "Sync canceled; conflict left unresolved.")
}

func TestRunWorkspaceSyncUsesLaunchDarklyForAttachmentConflict(t *testing.T) {
	root := t.TempDir()
	baseline, local, server := attachmentConflictVariations()
	localStore, manifestStore := writeConflictWorkspace(t, root, baseline, local)
	api := &conflictAPI{variation: &server, tool: server.Attachments[0]}
	runner := NewRunner(api)
	input := strings.NewReader("\x1b[B\r")
	runner.isTerminal = func(actual io.Reader, _ io.Writer) bool { return actual == input }
	var output bytes.Buffer

	err := runner.runWorkspaceSync(
		Options{
			AccessToken: "token", BaseURI: "https://example.test", Yes: true, Input: input,
			Output: &output, ErrorOutput: &output,
		},
		syncWorkspace{root: root, local: localStore, baselines: manifestStore},
		nil,
	)

	require.NoError(t, err)
	assert.NotContains(t, api.requests, "PATCH", "a pull writes nothing in LaunchDarkly")
	assert.Equal(t, 1, api.manifestChecks, "a pull changes the manifest, so the access check runs")
	assert.Equal(t, "Changed in LaunchDarkly", *api.tool.Tool.Description)

	resources, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, resources, 1)
	require.Len(t, resources[0].Variation.Attachments, 1)
	assert.Equal(t, "Changed in LaunchDarkly", *resources[0].Variation.Attachments[0].Tool.Description)
	assert.Contains(t, output.String(), "Using LaunchDarkly.")
}

// A shared tool that changed on both sides is a conflict over the tool, also
// when the repository owns the variation. The tool changes the version of the
// variation in LaunchDarkly, but that is not a newer version that only
// --force replaces, so the row stays a conflict that --conflict can resolve.
func TestCodeOwnedAttachmentConflictIsAChoiceOfSides(t *testing.T) {
	root := t.TempDir()
	baseline, local, server := attachmentConflictVariations()
	localStore, manifestStore := writeConflictWorkspace(t, root, baseline, local)
	api := &conflictAPI{variation: &server, tool: server.Attachments[0], direction: "code_canonical"}
	var output bytes.Buffer

	err := NewRunner(api).runWorkspaceSync(
		Options{
			AccessToken: "token", BaseURI: "https://example.test", Yes: true, NoInput: true,
			Output: &output, ErrorOutput: &output,
		},
		syncWorkspace{root: root, local: localStore, baselines: manifestStore},
		nil,
	)

	require.Error(t, err)
	assert.EqualError(t, err, "conflict resolution requires --conflict or --resolve without interactive input")
	assert.NotContains(t, err.Error()+output.String(), string(syncdomain.ErrorLaunchDarklyNewer))
	assert.NotContains(t, api.requests, "PATCH")
}

func attachmentConflictVariations() (syncdomain.Variation, syncdomain.Variation, syncdomain.Variation) {
	description := "Baseline"
	tool := syncdomain.Tool{
		Key: "search", Description: &description, Schema: map[string]any{"type": "object"},
	}
	baseline := testVariation("support")
	baseline.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	baseline.Attachments = []syncdomain.Attachment{{
		Kind: syncdomain.AttachmentTool, Version: 1, Tool: &tool,
	}}

	local := baseline
	localTool := tool
	localDescription := "Changed locally"
	localTool.Description = &localDescription
	local.Attachments = []syncdomain.Attachment{{
		Kind: syncdomain.AttachmentTool, Tool: &localTool,
	}}

	server := baseline
	serverTool := tool
	serverDescription := "Changed in LaunchDarkly"
	serverTool.Description = &serverDescription
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 2}}
	server.Attachments = []syncdomain.Attachment{{
		Kind: syncdomain.AttachmentTool, Version: 2, Tool: &serverTool,
	}}
	return baseline, local, server
}

func divergentPlan(t *testing.T) Plan {
	t.Helper()

	id := testResourceID()
	baseline, local, server := testVariation("baseline"), testVariation("local"), testVariation("server")
	baselineFingerprint, err := syncdomain.FingerprintVariation(id.ProjectKey, id.LookupKey, baseline)
	require.NoError(t, err)

	manifest := syncmanifest.Manifest{
		Resources: []syncmanifest.Resource{{
			ResourceKind: id.Kind,
			ProjectKey:   id.ProjectKey,
			LookupKey:    id.LookupKey,
			Fingerprint:  baselineFingerprint,
		}},
	}
	return BuildPlan(manifest, localResources(&local, true), map[ResourceID]ServerResource{
		id: {Variation: &server, ConfigMode: syncdomain.VariationModeAgent},
	})
}

func writeConflictWorkspace(t *testing.T, root string, baseline, local syncdomain.Variation) (synclocal.Store, syncmanifest.Baselines) {
	t.Helper()

	command := exec.Command("git", "init", "--quiet")
	command.Dir = root
	output, err := command.CombinedOutput()
	require.NoError(t, err, "%s", output)

	localStore := synclocal.NewStore(root)
	_, err = localStore.Add([]synclocal.VariationFile{{
		ProjectKey: "production", ConfigKey: "support", Upsert: true, Variation: local,
	}})
	require.NoError(t, err)

	id := testResourceID()
	fingerprint, err := syncdomain.FingerprintVariation(id.ProjectKey, id.LookupKey, baseline)
	require.NoError(t, err)
	manifestStore := &memoryManifestStore{manifest: syncmanifest.Manifest{
		Resources: []syncmanifest.Resource{{
			ResourceKind: id.Kind, ProjectKey: id.ProjectKey, LookupKey: id.LookupKey, Fingerprint: fingerprint,
		}},
	}}
	return localStore, manifestStore
}

type memoryManifestStore struct {
	manifest syncmanifest.Manifest
}

func (store *memoryManifestStore) Load([]string) (syncmanifest.Baseline, error) {
	return syncmanifest.Baseline{Lock: store.manifest}, nil
}

func (store *memoryManifestStore) Save(_ syncmanifest.Baseline, next syncmanifest.Manifest) (syncmanifest.Baseline, error) {
	store.manifest = next
	return syncmanifest.Baseline{Lock: next}, nil
}

type conflictAPI struct {
	variation *syncdomain.Variation
	tool      syncdomain.Attachment
	// requests is the method of each request, except the manifest access
	// checks, which manifestChecks counts.
	requests       []string
	manifestChecks int
	// direction is the sync setting of every resource. Empty is both.
	direction string
}

func (api *conflictAPI) MakeRequest(
	_ string,
	method string,
	path string,
	_ string,
	query url.Values,
	body []byte,
	_ bool,
) ([]byte, error) {
	if strings.HasSuffix(path, "/configs/sync/manifests") && method == "PATCH" {
		// The access check sends an empty patch. A role that has the
		// permission gets a 400 for the empty body, and the sync goes on.
		api.manifestChecks++
		return nil, lderrors.NewError(`{"code":"invalid_request","message":"upserts or deletions required","statusCode":400}`)
	}
	api.requests = append(api.requests, method)
	if strings.HasSuffix(path, "/configs/sync/settings") && method == "GET" {
		// Every resource resolves to the default setting, with no rule.
		direction := api.direction
		if direction == "" {
			direction = "both"
		}
		items := make([]map[string]any, 0, len(query["resources"]))
		for _, resource := range query["resources"] {
			kind, lookupKey, _ := strings.Cut(resource, ":")
			items = append(items, map[string]any{"resourceKind": kind, "resourceLookupKey": lookupKey, "direction": direction})
		}
		return json.Marshal(map[string]any{"items": items})
	}
	if strings.Contains(path, "/ai-tools/") {
		if method == "PATCH" {
			var tool syncdomain.Tool
			if err := json.Unmarshal(body, &tool); err != nil {
				return nil, err
			}
			api.tool.Tool = &tool
			api.tool.Version++
		}
		return json.Marshal(struct {
			syncdomain.Tool
			Version int `json:"version"`
		}{Tool: *api.tool.Tool, Version: api.tool.Version})
	}
	if method == "GET" {
		return json.Marshal(map[string]any{
			"key": "support", "name": "Support", "mode": "agent", "variations": []syncdomain.Variation{*api.variation},
		})
	}
	if method == "PATCH" {
		var update syncdomain.Variation
		if err := json.Unmarshal(body, &update); err != nil {
			return nil, err
		}
		update.Mode = syncdomain.VariationModeAgent
		update.Key = api.variation.Key
		api.variation = &update
	}
	return []byte(`{}`), nil
}

func (*conflictAPI) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

func TestIgnoredConflictChoicesNameTheFlagAndTheReason(t *testing.T) {
	id := testResourceID()
	pulled := PlannedResource{ID: id, Action: ActionUpdateLocal, Direction: syncdomain.SyncDirectionServerCanonical, directionOverride: true}
	pushed := PlannedResource{ID: id, Action: ActionUpdateServer, Direction: syncdomain.SyncDirectionCodeCanonical, directionOverride: true}
	free := PlannedResource{ID: id, Action: ActionConflict, Direction: syncdomain.SyncDirectionBoth}

	assert.Empty(t, ignoredConflictChoices(ConflictPolicy{}, Plan{Resources: []PlannedResource{pulled}}), "no flag, no note")
	assert.Empty(t, ignoredConflictChoices(ConflictPolicy{Default: ConflictUseLocal}, Plan{Resources: []PlannedResource{free}}), "a conflict that the user resolves gets no note")
	assert.Equal(t, []string{
		"--conflict=local has no effect on variation production/support/default: a LaunchDarkly rule owns it, so sync pulls.",
	}, ignoredConflictChoices(ConflictPolicy{Default: ConflictUseLocal}, Plan{Resources: []PlannedResource{pulled}}))
	assert.Equal(t, []string{
		"--resolve support/default=launchdarkly has no effect on variation production/support/default: the repository owns it, so sync pushes.",
	}, ignoredConflictChoices(ConflictPolicy{Overrides: map[ResourceID]ConflictResolution{id: ConflictUseLaunchDarkly}}, Plan{Resources: []PlannedResource{pushed}}))
}

func TestWriteConflictNamesTheSourceFileOfALinkedVariation(t *testing.T) {
	conflict := linkedReviewRow(ActionConflict, "Server text", "Local text")

	var output bytes.Buffer
	require.NoError(t, writeConflict(&output, conflictGroup{resources: []PlannedResource{conflict}}))

	rendered := output.String()
	assert.Contains(t, rendered, "\n      instructions (changed)\n")
	assert.Contains(t, rendered, "        --- LaunchDarkly now\n        +++ agents.py (now)\n")
	assert.Contains(t, rendered, "        -Server text\n        +Local text\n")
	assert.NotContains(t, rendered, `"instructions"`)
}
