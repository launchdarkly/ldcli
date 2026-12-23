package prompt_test

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd"
	"github.com/launchdarkly/ldcli/internal/analytics"
	lderrors "github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/resources"
	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
	synclocal "github.com/launchdarkly/ldcli/internal/sync/local"
	syncmanifest "github.com/launchdarkly/ldcli/internal/sync/manifest"
	syncprompt "github.com/launchdarkly/ldcli/internal/sync/prompt"
)

type directAPI struct {
	variation      *syncdomain.Variation
	variationState string
	// configMode is the mode of the config "support". The empty mode is agent.
	configMode syncdomain.VariationMode
	// configMissing makes every read of the config "support" a 404 until a
	// create of the config, as a project without the config does.
	configMissing bool
	modelConfigs  []syncapi.ModelConfig
	// modelConfigsErr fails the list of model configs.
	modelConfigsErr error
	// modelConfigVersions holds every version of a model config by key,
	// newest first, as LaunchDarkly lists them.
	modelConfigVersions map[string][]syncapi.ModelConfig
	tools               map[string]versionedTool
	skills              map[string]versionedSkill
	manifest            *syncapi.SyncManifest
	directions          map[string]syncdomain.SyncDirection
	// patterns is the matchedResourcePattern of each resource, such as
	// "variation:support/default". A resource without one matched no rule.
	patterns map[string]string
	// settingsReadErr fails each read of the sync settings.
	settingsReadErr error
	requests        []string
	// syncSources is the LD-Sync-Source header of each request, in order.
	syncSources []string
	// expandTools makes each read of the variation add the content of its
	// tools to model.parameters.tools, as LaunchDarkly does.
	expandTools bool
	// createErr fails each create of a tool, a skill, or a variation after
	// onCreate runs.
	// onCreate can add the resource, as another working copy does.
	createErr error
	onCreate  func()
	// onRequest runs before each request, so that it can change LaunchDarkly
	// between two reads, as another working copy does.
	onRequest func(method, path string)
	// manifestWriteErr fails each write of the remote manifest that has
	// changes. The empty patch of the access check passes.
	manifestWriteErr error
	// manifestPreflightErr fails the empty patch of the access check.
	manifestPreflightErr error
	// toolWriteErr fails each update of a tool.
	toolWriteErr error
	// variationWriteErr fails each update of a variation.
	variationWriteErr error
}

type notFoundAPI struct{}

func (notFoundAPI) MakeRequest(string, string, string, string, url.Values, []byte, bool) ([]byte, error) {
	return nil, lderrors.NewError(
		`{"code":"not_found","message":"AI config not found","statusCode":404,` +
			`"suggestion":"Resource not found. Verify the selected project."}`,
	)
}

func (notFoundAPI) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

type versionedTool struct {
	syncdomain.Tool
	Version int `json:"version"`
}

type versionedSkill struct {
	syncdomain.Skill
	Version int `json:"version"`
}

type directAPIVariation struct {
	syncdomain.Variation
	State string `json:"state,omitempty"`
}

var _ resources.Client = &directAPI{}

// MakeRequestWithHeaders records the sync source header of each request and
// answers as MakeRequest does.
func (api *directAPI) MakeRequestWithHeaders(
	accessToken string,
	method string,
	path string,
	contentType string,
	query url.Values,
	body []byte,
	isBeta bool,
	headers http.Header,
) ([]byte, error) {
	api.syncSources = append(api.syncSources, headers.Get(syncapi.SyncSourceHeader))
	return api.MakeRequest(accessToken, method, path, contentType, query, body, isBeta)
}

func (api *directAPI) MakeRequest(
	_ string,
	method string,
	path string,
	_ string,
	query url.Values,
	body []byte,
	_ bool,
) ([]byte, error) {
	api.requests = append(api.requests, method+" "+path)
	if api.onRequest != nil {
		api.onRequest(method, path)
	}
	if api.variationWriteErr != nil && method == http.MethodPatch && strings.Contains(path, "/ai-configs/support/variations/") {
		return nil, api.variationWriteErr
	}
	if strings.HasSuffix(path, "/configs/sync/manifests") {
		// An empty patch is the access check that runs before the first
		// write. A patch with changes is the write of the baseline.
		if method == http.MethodPatch && isEmptyManifestPatch(body) {
			if api.manifestPreflightErr != nil {
				return nil, api.manifestPreflightErr
			}
		} else if api.manifestWriteErr != nil && method != http.MethodGet {
			return nil, api.manifestWriteErr
		}
		return handleManifestRequest(api.manifest, method, query, body)
	}
	if strings.HasSuffix(path, "/configs/sync/settings") && method == http.MethodGet {
		if api.settingsReadErr != nil {
			return nil, api.settingsReadErr
		}
		items := make([]map[string]any, 0, len(query["resources"]))
		for _, resource := range query["resources"] {
			kind, lookupKey, _ := strings.Cut(resource, ":")
			direction := syncdomain.SyncDirectionBoth
			if configured := api.directions[resource]; configured != "" {
				direction = configured
			}
			item := map[string]any{
				"resourceKind": kind, "resourceLookupKey": lookupKey, "direction": direction,
			}
			if pattern := api.patterns[resource]; pattern != "" {
				item["matchedResourcePattern"] = pattern
			}
			items = append(items, item)
		}
		return json.Marshal(map[string]any{"items": items})
	}
	isCreate := method == http.MethodPost &&
		(strings.HasSuffix(path, "/ai-tools") || strings.HasSuffix(path, "/ai-configs/skills") || strings.HasSuffix(path, "/variations"))
	if isCreate && api.createErr != nil {
		if api.onCreate != nil {
			api.onCreate()
		}
		return nil, api.createErr
	}
	if strings.HasSuffix(path, "/ai-tools") && method == http.MethodGet {
		items := make([]versionedTool, 0, len(api.tools))
		for _, key := range slices.Sorted(maps.Keys(api.tools)) {
			items = append(items, api.tools[key])
		}
		return json.Marshal(map[string]any{"items": items, "totalCount": len(items)})
	}
	if strings.HasSuffix(path, "/ai-configs/skills") && method == http.MethodGet {
		items := make([]versionedSkill, 0, len(api.skills))
		for _, key := range slices.Sorted(maps.Keys(api.skills)) {
			items = append(items, api.skills[key])
		}
		return json.Marshal(map[string]any{"items": items, "totalCount": len(items)})
	}
	if strings.HasSuffix(path, "/ai-tools") && method == http.MethodPost {
		var tool versionedTool
		if err := json.Unmarshal(body, &tool.Tool); err != nil {
			return nil, err
		}
		tool.Version = 1
		if api.tools == nil {
			api.tools = make(map[string]versionedTool)
		}
		api.tools[tool.Key] = tool
		return json.Marshal(tool)
	}
	if strings.Contains(path, "/ai-tools/") {
		key := path[strings.LastIndex(path, "/")+1:]
		tool, ok := api.tools[key]
		if !ok {
			return nil, fmt.Errorf(`{"code":"not_found","message":"AI tool not found","statusCode":404}`)
		}
		if method == "PATCH" {
			if api.toolWriteErr != nil {
				return nil, api.toolWriteErr
			}
			if err := json.Unmarshal(body, &tool.Tool); err != nil {
				return nil, err
			}
			tool.Key = key
			tool.Version++
			api.tools[key] = tool
		}
		return json.Marshal(tool)
	}
	if strings.HasSuffix(path, "/ai-configs/skills") && method == http.MethodPost {
		var skill versionedSkill
		if err := json.Unmarshal(body, &skill.Skill); err != nil {
			return nil, err
		}
		skill.Version = 1
		if api.skills == nil {
			api.skills = make(map[string]versionedSkill)
		}
		api.skills[skill.Key] = skill
		return json.Marshal(skill)
	}
	if strings.Contains(path, "/ai-configs/skills/") {
		key := path[strings.LastIndex(path, "/")+1:]
		skill, ok := api.skills[key]
		if !ok {
			return nil, fmt.Errorf(`{"code":"not_found","message":"skill not found","statusCode":404}`)
		}
		if method == "PATCH" {
			if err := json.Unmarshal(body, &skill.Skill); err != nil {
				return nil, err
			}
			skill.Key = key
			skill.Version++
			api.skills[key] = skill
		}
		return json.Marshal(skill)
	}
	if method == "GET" && strings.HasSuffix(path, "/model-configs") {
		if api.modelConfigsErr != nil {
			return nil, api.modelConfigsErr
		}
		return json.Marshal(api.modelConfigs)
	}
	if method == "GET" && strings.Contains(path, "/model-configs/") && strings.HasSuffix(path, "/versions") {
		key := path[strings.LastIndex(path, "/model-configs/")+len("/model-configs/") : len(path)-len("/versions")]
		versions, ok := api.modelConfigVersions[key]
		if !ok {
			return nil, fmt.Errorf(`{"code":"not_found","message":"model config not found","statusCode":404}`)
		}
		limit, _ := strconv.Atoi(query.Get("limit"))
		offset, _ := strconv.Atoi(query.Get("offset"))
		page := versions[min(offset, len(versions)):]
		page = page[:min(limit, len(page))]
		return json.Marshal(syncapi.Page[syncapi.ModelConfig]{Items: page, TotalCount: len(versions)})
	}
	if method == "GET" && strings.Contains(path, "/model-configs/") {
		// LaunchDarkly refuses a key with a space, such as a model name
		// copied from the UI, with a 400 and not a 404.
		if strings.Contains(path, " ") || strings.Contains(path, "%20") {
			return nil, fmt.Errorf(`{"code":"invalid_request","message":"Invalid key","statusCode":400}`)
		}
		for _, modelConfig := range api.modelConfigs {
			if strings.HasSuffix(path, "/"+modelConfig.Key) {
				return json.Marshal(modelConfig)
			}
		}
		return nil, fmt.Errorf(`{"code":"not_found","message":"model config not found","statusCode":404}`)
	}
	if method == http.MethodPost && strings.HasSuffix(path, "/ai-configs") {
		var request struct {
			Key  string                   `json:"key"`
			Name string                   `json:"name"`
			Mode syncdomain.VariationMode `json:"mode"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			return nil, err
		}
		if !api.configMissing {
			return nil, fmt.Errorf(`{"code":"conflict","message":"AI config already exists","statusCode":409}`)
		}
		api.configMissing, api.configMode = false, request.Mode
		return json.Marshal(map[string]any{"key": request.Key, "name": request.Name, "mode": request.Mode, "variations": []any{}})
	}
	if api.configMissing {
		return nil, fmt.Errorf(`{"code":"not_found","message":"AI config not found","statusCode":404}`)
	}

	switch method {
	case "GET":
		variations := []directAPIVariation{}
		if api.variation != nil {
			served := *api.variation
			if api.expandTools && len(served.Tools) != 0 {
				served.Model = api.expandedModel(served)
			}
			variations = append(variations, directAPIVariation{
				Variation: served,
				State:     api.variationState,
			})
		}
		return json.Marshal(map[string]any{
			"key": "support", "name": "Support", "mode": cmp.Or(api.configMode, syncdomain.VariationModeAgent), "variations": variations,
		})
	case "POST":
		var variation syncdomain.Variation
		if err := json.Unmarshal(body, &variation); err != nil {
			return nil, err
		}
		variation.Mode = cmp.Or(api.configMode, syncdomain.VariationModeAgent)
		api.variation = &variation
		api.variationState = "published"
	case "PATCH":
		var state struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal(body, &state); err != nil {
			return nil, err
		}
		if state.State == "archived" {
			api.variationState = "archived"
			break
		}

		var update struct {
			Name               string                      `json:"name"`
			Instructions       string                      `json:"instructions"`
			ModelConfigKey     string                      `json:"modelConfigKey"`
			ModelConfigVersion int                         `json:"modelConfigVersion"`
			Model              map[string]any              `json:"model"`
			OutputFormat       map[string]any              `json:"outputFormat"`
			Messages           *[]syncdomain.Message       `json:"messages"`
			Tools              *[]syncdomain.AttachmentRef `json:"tools"`
			Skills             *[]syncdomain.AttachmentRef `json:"skills"`
		}
		if err := json.Unmarshal(body, &update); err != nil {
			return nil, err
		}
		key := "default"
		if api.variation != nil {
			key = api.variation.Key
		}
		tools, skills := []syncdomain.AttachmentRef(nil), []syncdomain.AttachmentRef(nil)
		if api.variation != nil {
			tools, skills = api.variation.Tools, api.variation.Skills
		}
		if update.Tools != nil {
			tools = *update.Tools
		}
		if update.Skills != nil {
			skills = *update.Skills
		}
		mode := cmp.Or(api.configMode, syncdomain.VariationModeAgent)
		api.variation = &syncdomain.Variation{
			Mode: mode, Key: key, Name: update.Name,
			Instructions: update.Instructions, ModelConfigKey: update.ModelConfigKey,
			ModelConfigVersion: update.ModelConfigVersion, Model: update.Model,
			OutputFormat: update.OutputFormat, Tools: tools, Skills: skills,
		}
		if update.Messages != nil {
			api.variation.Messages = *update.Messages
		}
		api.variationState = "published"
	}
	return []byte(`{}`), nil
}

func (*directAPI) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

// expandedModel returns the model of the variation with the content of each
// of its tools in model.parameters.tools.
func (api *directAPI) expandedModel(variation syncdomain.Variation) map[string]any {
	model := maps.Clone(variation.Model)
	if model == nil {
		model = map[string]any{}
	}
	parameters, _ := model["parameters"].(map[string]any)
	parameters = maps.Clone(parameters)
	if parameters == nil {
		parameters = map[string]any{}
	}
	expanded := make([]any, 0, len(variation.Tools))
	for _, ref := range variation.Tools {
		tool := api.tools[ref.Key]
		description := ""
		if tool.Description != nil {
			description = *tool.Description
		}
		expanded = append(expanded, map[string]any{
			"type": "function", "name": tool.Key, "description": description, "parameters": tool.Schema,
		})
	}
	parameters["tools"] = expanded
	model["parameters"] = parameters
	return model
}

func TestPromptDryRunUsesOnlyExistingReadAPI(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, variation("Local"), true)
	writeManifest(t, root, baseline)
	api := &directAPI{variation: pointer(baseline)}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")

	require.NoError(t, err)
	assert.Contains(t, stdout, `"action": "update_server"`)
	require.NotEmpty(t, api.requests)
	for _, request := range api.requests {
		assert.True(t, strings.HasPrefix(request, "GET "), request)
	}
}

func TestPromptAddReportsContextForNotFoundConfig(t *testing.T) {
	root := initRepository(t)

	_, _, err := runPrompt(
		t,
		root,
		notFoundAPI{},
		"add",
		"default/this-is-an-agent/this-variation",
		"--output=plaintext",
	)

	require.Error(t, err)
	assert.ErrorContains(t, err, `get config "this-is-an-agent" in project "default"`)
	assert.NotContains(t, err.Error(), "AI config")
	assert.ErrorContains(t, err, "(code: not_found)")
	assert.ErrorContains(t, err, `Suggestion: Verify the resource key and that it belongs to project "default".`)
	assert.NotContains(t, err.Error(), "unknown error occurred")
}

func TestPromptFirstSyncAdoptsMatchingStateWithoutMutation(t *testing.T) {
	root := initRepository(t)
	local := variation("Matching")
	writeVariation(t, root, local, false)
	api := &directAPI{variation: pointer(local)}

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assertManifestFingerprint(t, root, local)
	requireOnlyReads(t, api.requests)
}

func TestPromptDiffExcludesExpandedToolsFromModelParameters(t *testing.T) {
	root := initRepository(t)
	description := "Search the documentation"
	tool := syncdomain.Tool{
		Key:         "search",
		Description: &description,
		Schema:      map[string]any{"type": "object"},
	}
	local := variation("Support")
	local.Instructions = "Use the local instructions."
	local.ModelConfigKey = "claude"
	local.ModelConfigVersion = 2
	local.Model = map[string]any{
		"modelName": "claude-sonnet-4",
		"parameters": map[string]any{
			"temperature": 0.2,
		},
	}
	local.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 3}}
	local.Attachments = []syncdomain.Attachment{toolAttachment(tool, 3)}
	writeVariation(t, root, local, false)
	writeManifest(t, root, local)

	server := local
	server.Instructions = "Use the LaunchDarkly instructions."
	server.Attachments = nil
	server.Model = map[string]any{
		"modelName": "claude-sonnet-4",
		"parameters": map[string]any{
			"temperature": 0.2,
			"tools": []any{map[string]any{
				"type":        "function",
				"name":        "search",
				"description": description,
				"parameters":  map[string]any{"type": "object"},
			}},
		},
	}
	api := &directAPI{
		modelConfigs: []syncapi.ModelConfig{{Key: "claude", ID: "claude-sonnet-4", Version: 2}},
		variation:    &server,
		tools: map[string]versionedTool{
			"search": {Tool: tool, Version: 3},
		},
	}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--diff", "--output", "plaintext")

	require.NoError(t, err)
	assert.Contains(t, stdout, "instructions changed in LaunchDarkly")
	assert.NotContains(t, stdout, "model changed in LaunchDarkly")
	assert.NotContains(t, stdout, `"type": "function"`)
	assert.NotContains(t, stdout, `Tool "search"`)

	_, _, err = runPrompt(t, root, api, "--yes")
	require.NoError(t, err)
	resources, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, resources, 1)
	assert.Equal(t, map[string]any{
		"modelName": "claude-sonnet-4",
		"parameters": map[string]any{
			"temperature": 0.2,
		},
	}, resources[0].Variation.Model)
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search"}}, resources[0].Variation.Tools)
}

// A push of a local change also ignores the expanded tools that LaunchDarkly
// returns, sends only the local model, and leaves both sides in sync.
func TestPromptPushExcludesExpandedToolsFromModelParameters(t *testing.T) {
	root := initRepository(t)
	description := "Search the documentation"
	tool := syncdomain.Tool{Key: "search", Description: &description, Schema: map[string]any{"type": "object"}}
	base := variation("Support")
	base.Instructions = "Use the LaunchDarkly instructions."
	base.ModelConfigKey = "claude"
	base.ModelConfigVersion = 2
	base.Model = map[string]any{"modelName": "claude-sonnet-4", "parameters": map[string]any{"temperature": 0.2}}
	base.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 3}}
	base.Attachments = []syncdomain.Attachment{toolAttachment(tool, 3)}
	local := base
	local.Instructions = "Use the local instructions."
	writeVariation(t, root, local, false)
	writeManifest(t, root, base)

	server := base
	server.Attachments = nil
	api := &directAPI{variation: &server, tools: map[string]versionedTool{"search": {Tool: tool, Version: 3}}, expandTools: true, modelConfigs: []syncapi.ModelConfig{{Key: "claude", ID: "claude-sonnet-4", Version: 2}}}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--diff", "--output", "plaintext")

	require.NoError(t, err)
	assert.Contains(t, stdout, "instructions changed")
	assert.NotContains(t, stdout, "model changed")
	assert.NotContains(t, stdout, `"type": "function"`)

	_, _, err = runPrompt(t, root, api, "--yes")
	require.NoError(t, err)
	assert.Equal(t, local.Instructions, api.variation.Instructions)
	assert.Equal(t, base.Model, api.variation.Model, "the push sends the local model without expanded tools")

	stdout, _, err = runPrompt(t, root, api, "--dry-run", "--output", "plaintext")
	require.NoError(t, err)
	assert.Contains(t, stdout, "No changes.")
}

// LaunchDarkly keeps model parameters and custom values only as objects, and
// modelName only as text, so sync rejects any other value when the file is
// read, before a write. LaunchDarkly stores an empty modelName in YAML (null)
// as "". Without this check, sync pushes it again on every run.
func TestPromptRejectsModelValuesOfTheWrongType(t *testing.T) {
	const notText = "model.modelName must be text. Set it to the model config's name, or remove modelName."
	for name, test := range map[string]struct {
		model string
		want  string
	}{
		"parameters":       {"  modelName: gpt-5\n  parameters: temperature=0.2\n", "model.parameters must be an object"},
		"empty parameters": {"  modelName: gpt-5\n  parameters:\n", "model.parameters must be an object"},
		"custom":           {"  modelName: gpt-5\n  custom: [retries]\n", "model.custom must be an object"},
		"modelName null":   {"  modelName:\n", notText},
		"modelName number": {"  modelName: 42\n", notText},
	} {
		t.Run(name, func(t *testing.T) {
			root := initRepository(t)
			writeLocalFile(t, root, "configs/support/default.prompt.md", "---\nformatVersion: 1\nupsert: true\n"+
				"mode: agent\nkey: default\nname: Default\nmodel:\n"+test.model+"---\n\nHelp.\n")
			api := &directAPI{}

			_, _, err := runPrompt(t, root, api, "--yes")

			require.ErrorContains(t, err, test.want)
			assert.Contains(t, err.Error(), "default.prompt.md")
			requireOnlyReads(t, api.requests)
			assert.Nil(t, api.variation, "nothing is created")
			assert.NoFileExists(t, filepath.Join(root, ".launchdarkly", "sync.lock"))
		})
	}
}

// An empty modelName names no model, so a new variation with one is refused
// before anything is written, with or without a model config.
func TestPromptRejectsEmptyModelName(t *testing.T) {
	for name, configLine := range map[string]string{
		"no model config": "",
		"model config":    "modelConfigKey: Anthropic.claude-haiku-4-5\n",
	} {
		t.Run(name, func(t *testing.T) {
			root := initRepository(t)
			writeLocalFile(t, root, "configs/support/default.prompt.md", "---\nformatVersion: 1\nupsert: true\n"+
				"mode: agent\nkey: default\nname: Default\n"+configLine+"model:\n  modelName: \"\"\n---\n\nHelp.\n")
			api := &directAPI{modelConfigs: []syncapi.ModelConfig{haikuModelConfig()}}

			_, _, err := runPrompt(t, root, api, "--yes")

			require.Error(t, err)
			assert.Contains(t, err.Error(), "model.modelName is empty")
			assert.Contains(t, err.Error(), "Set it to the model config's name, or remove modelName.")
			requireOnlyReads(t, api.requests)
			assert.Nil(t, api.variation, "nothing is created")
		})
	}
}

// haikuModelConfig is a model config whose model (its id) is
// claude-haiku-4-5, as LaunchDarkly serves it.
func haikuModelConfig() syncapi.ModelConfig {
	return syncapi.ModelConfig{Key: "Anthropic.claude-haiku-4-5", ID: "claude-haiku-4-5", Version: 1}
}

// A modelName that differs from the model of the model config is refused at
// plan time, in a dry run and with --yes, and nothing is written.
//
// A new variation that pins the latest version is checked the same way.
func TestPromptRejectsModelNameThatDoesNotMatchTheModelConfig(t *testing.T) {
	for name, test := range map[string]struct {
		mode   string
		pinned int
	}{
		"dry run":                {mode: "--dry-run"},
		"--yes":                  {mode: "--yes"},
		"pinned latest, dry run": {mode: "--dry-run", pinned: haikuModelConfig().Version},
		"pinned latest, --yes":   {mode: "--yes", pinned: haikuModelConfig().Version},
	} {
		t.Run(name, func(t *testing.T) {
			mode := test.mode
			root := initRepository(t)
			local := variation("Default")
			local.ModelConfigKey = "Anthropic.claude-haiku-4-5"
			local.ModelConfigVersion = test.pinned
			local.Model = map[string]any{"modelName": "gpt-4o"}
			writeVariation(t, root, local, true)
			api := &directAPI{modelConfigs: []syncapi.ModelConfig{haikuModelConfig()}}

			stdout, _, err := runPrompt(t, root, api, mode)

			require.Error(t, err)
			assert.Contains(t, stdout+err.Error(), `model "gpt-4o" does not match model config "Anthropic.claude-haiku-4-5", whose model is "claude-haiku-4-5"`)
			assert.Contains(t, stdout+err.Error(), "Use that name, or remove modelName.")
			requireOnlyReads(t, api.requests)
			assert.Nil(t, api.variation, "nothing is created")
		})
	}
}

// A new variation can name the model of the model config (its id) or the
// model config key as its model. Both are accepted and pushed.
func TestPromptAcceptsNewModelNameThatNamesTheModelConfig(t *testing.T) {
	for name, modelName := range map[string]string{
		"model config id":  "claude-haiku-4-5",
		"model config key": "Anthropic.claude-haiku-4-5",
	} {
		t.Run(name, func(t *testing.T) {
			root := initRepository(t)
			local := variation("Default")
			local.ModelConfigKey = "Anthropic.claude-haiku-4-5"
			local.Model = map[string]any{"modelName": modelName}
			writeVariation(t, root, local, true)
			api := &directAPI{modelConfigs: []syncapi.ModelConfig{haikuModelConfig()}}

			_, _, err := runPrompt(t, root, api, "--yes")

			require.NoError(t, err)
			require.NotNil(t, api.variation)
			assert.Equal(t, modelName, api.variation.Model["modelName"])
		})
	}
}

// A model config key that LaunchDarkly does not have is refused at plan time
// even when the file pins modelConfigVersion. Before, the dry run was clean,
// and --yes created the config before the variation failed with a 404.
func TestPromptRejectsMissingModelConfigWithAPinnedVersion(t *testing.T) {
	newWorkspace := func(t *testing.T) (string, *directAPI) {
		root := initRepository(t)
		local := variation("Default")
		local.ModelConfigKey = "Anthropic.no-such-model"
		local.ModelConfigVersion = 1
		local.Model = map[string]any{"modelName": "no-such-model"}
		writeVariation(t, root, local, true)
		return root, &directAPI{configMissing: true}
	}

	t.Run("dry run", func(t *testing.T) {
		root, api := newWorkspace(t)

		stdout, _, err := runPrompt(t, root, api, "--dry-run")

		require.Error(t, err, "the plan is not clean")
		message := stdout + err.Error()
		assert.Contains(t, message, `model config "Anthropic.no-such-model" was not found in project "production"`)
		assert.Contains(t, message, "modelConfigKey in the prompt file takes a model config key, not a model name.")
		assert.Contains(t, message, "To list all model keys on a project, run ldcli agent-control list-model-configs --project production.")
		assert.Contains(t, message, "model_config_not_found")
		assert.Contains(t, message, "production/support/default", "the message names the variation")
	})

	t.Run("--yes", func(t *testing.T) {
		root, api := newWorkspace(t)

		_, _, err := runPrompt(t, root, api, "--yes")

		assert.Error(t, err)
		assert.Zero(t, countRequests(api.requests, "POST", "/ai-configs"), "the config is not created")
		assert.Zero(t, countRequests(api.requests, "POST", "/variations"), "the variation is not created")
		assert.True(t, api.configMissing)
	})
}

// A pinned variation that LaunchDarkly already holds with the same model
// config key and version is in sync. If the model config is gone from
// LaunchDarkly, the plan is still clean. A changed pin is still refused.
func TestPromptPinnedVariationWhoseModelConfigIsGone(t *testing.T) {
	t.Run("in sync", func(t *testing.T) {
		root, api := haikuSynced(t, "claude-haiku-4-5", "claude-haiku-4-5", "Anthropic.claude-haiku-4-5", 2, 2)
		api.modelConfigs, api.modelConfigVersions = nil, nil

		stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "plaintext")

		require.NoError(t, err)
		assert.Contains(t, stdout, "No changes.")
	})

	t.Run("changed version", func(t *testing.T) {
		root, api := haikuSynced(t, "claude-haiku-4-5", "claude-haiku-4-5", "Anthropic.claude-haiku-4-5", 1, 2)
		api.modelConfigs, api.modelConfigVersions = nil, nil

		stdout, _, err := runPrompt(t, root, api, "--yes")

		require.Error(t, err)
		assert.Contains(t, stdout+err.Error(), `model config "Anthropic.claude-haiku-4-5" was not found in project "production"`)
		requireOnlyReads(t, api.requests)
	})
}

// If LaunchDarkly finds the model config but not its versions, the version
// check refuses the variation as an invalid reference and names it. The
// message does not tell the user to fix modelConfigKey, because that key is
// correct.
func TestPromptRejectsPinnedVariationWhenModelConfigVersionsAreNotFound(t *testing.T) {
	root, api := haikuSynced(t, "claude-haiku-4-0", "legacy-haiku", "Anthropic.claude-haiku-4-5", 1, 1)
	api.modelConfigVersions = nil

	stdout, _, err := runPrompt(t, root, api, "--yes")

	require.Error(t, err)
	message := stdout + err.Error()
	assert.Contains(t, message, `LaunchDarkly did not return the versions of model config "Anthropic.claude-haiku-4-5" in project "production"`)
	assert.Contains(t, message, "Run the command again. If the error continues, examine the model config in LaunchDarkly.")
	assert.NotContains(t, message, "Fix modelConfigKey", "the model config key is correct")
	assert.Contains(t, message, "invalid_reference")
	assert.Contains(t, message, "production/support/default", "the message names the variation")
	requireOnlyReads(t, api.requests)
}

// haikuSynced writes a lock and a LaunchDarkly copy that hold serverName
// under the model config serverKey, as a pull writes them, and a file that
// holds localName under the haiku model config. With pinned 0, both model
// configs are unversioned, as LaunchDarkly can serve them, and nothing is
// pinned. Otherwise the file pins pinned, LaunchDarkly pins serverPinned, and
// each model config is at version 2. Version 1 of the haiku model config has
// the id claude-haiku-4-0.
func haikuSynced(t *testing.T, localName, serverName, serverKey string, pinned, serverPinned int) (string, *directAPI) {
	t.Helper()
	root := initRepository(t)
	withModel := func(key, name string, version int) syncdomain.Variation {
		v := variation("Baseline")
		v.ModelConfigKey = key
		v.ModelConfigVersion = version
		v.Model = map[string]any{"modelName": name, "parameters": map[string]any{}, "custom": map[string]any{}}
		return v
	}
	writeVariation(t, root, withModel("Anthropic.claude-haiku-4-5", localName, pinned), true)
	writeManifest(t, root, withModel(serverKey, serverName, serverPinned))
	latest := 0
	if pinned != 0 || serverPinned != 0 {
		latest = 2
	}
	haiku := syncapi.ModelConfig{Key: "Anthropic.claude-haiku-4-5", ID: "claude-haiku-4-5", Version: latest}
	gpt := syncapi.ModelConfig{Key: "OpenAI.gpt-4o", ID: "gpt-4o", Version: latest}
	return root, &directAPI{
		variation:    pointer(withModel(serverKey, serverName, serverPinned)),
		modelConfigs: []syncapi.ModelConfig{haiku, gpt},
		modelConfigVersions: map[string][]syncapi.ModelConfig{
			haiku.Key: {haiku, {Key: haiku.Key, ID: "claude-haiku-4-0", Version: 1}},
			gpt.Key:   {gpt},
		},
	}
}

// A synced variation's modelName is checked against its model config unless
// LaunchDarkly already holds that name under the same model config. A pinned
// variation is checked against the model of its pinned version. The versions
// are read only when a pinned name needs the check and the pinned version is
// not the latest.
func TestPromptChecksModelNameOfASyncedVariation(t *testing.T) {
	const gptRefused = `model "gpt-4o" does not match model config "Anthropic.claude-haiku-4-5", whose model is "claude-haiku-4-5"`
	for name, test := range map[string]struct {
		local, server, serverKey string
		// serverPinned is the version that LaunchDarkly pins. Zero means
		// the same version as pinned.
		pinned, serverPinned int
		// wantErr is the refusal. Empty means the plan is accepted.
		wantErr          string
		wantVersionsRead int
	}{
		// Several LaunchDarkly UI paths store the model config key as
		// modelName. A file that holds what LaunchDarkly holds is in sync.
		"in-sync model config key is accepted": {
			local: "Anthropic.claude-haiku-4-5", server: "Anthropic.claude-haiku-4-5", serverKey: "Anthropic.claude-haiku-4-5",
		},
		// A name that LaunchDarkly already holds is never refused, even when
		// it is neither the model config's id nor its key.
		"in-sync name LaunchDarkly holds is accepted": {
			local: "legacy-haiku", server: "legacy-haiku", serverKey: "Anthropic.claude-haiku-4-5",
		},
		// LaunchDarkly stores an empty modelName for some variations. A file
		// that holds the same empty name is in sync and is not refused.
		"in-sync empty name LaunchDarkly holds is accepted": {
			local: "", server: "", serverKey: "Anthropic.claude-haiku-4-5",
		},
		// Changing a real name to an empty one is refused.
		"name edited to empty is refused": {
			local: "", server: "Anthropic.claude-haiku-4-5", serverKey: "Anthropic.claude-haiku-4-5",
			wantErr: "model.modelName is empty",
		},
		// An in-sync file edited to a name that is neither the model config's
		// id nor its key is still refused.
		"edited name is refused": {
			local: "gpt-4o", server: "Anthropic.claude-haiku-4-5", serverKey: "Anthropic.claude-haiku-4-5", wantErr: gptRefused,
		},
		// Switching only modelConfigKey keeps the old model name in the file.
		// The name LaunchDarkly holds belongs to the old model config, so it
		// is checked against the new one.
		"name kept from the old model config is refused": {
			local: "gpt-4o", server: "gpt-4o", serverKey: "OpenAI.gpt-4o", wantErr: gptRefused,
		},
		// A pinned file in sync costs no extra request.
		"pinned in-sync name LaunchDarkly holds is accepted": {
			local: "legacy-haiku", server: "legacy-haiku", serverKey: "Anthropic.claude-haiku-4-5", pinned: 2,
		},
		// A pull pins the latest version. Editing the name is refused (MV-9).
		"pinned edited name is refused": {
			local: "gpt-4o", server: "Anthropic.claude-haiku-4-5", serverKey: "Anthropic.claude-haiku-4-5", pinned: 2, wantErr: gptRefused,
		},
		"pinned name kept from the old model config is refused": {
			local: "gpt-4o", server: "gpt-4o", serverKey: "OpenAI.gpt-4o", pinned: 2, wantErr: gptRefused,
		},
		// An older pinned version is checked against that version's model.
		// --yes plans again before it writes, and each plan reads once.
		"pinned older version's model is accepted": {
			local: "claude-haiku-4-0", server: "legacy-haiku", serverKey: "Anthropic.claude-haiku-4-5", pinned: 1, wantVersionsRead: 2,
		},
		"pinned older version with the latest model is refused": {
			local: "claude-haiku-4-5", server: "legacy-haiku", serverKey: "Anthropic.claude-haiku-4-5", pinned: 1, wantVersionsRead: 1,
			wantErr: `model "claude-haiku-4-5" does not match model config "Anthropic.claude-haiku-4-5", whose model is "claude-haiku-4-0"`,
		},
		// LaunchDarkly holds the name only for the version it pins. A file
		// that keeps the name and moves its pin to an older version is
		// checked against the model of that version.
		// An unpinned file uses the latest version. LaunchDarkly holds the
		// name under the latest version, so the file is in sync.
		"unpinned name LaunchDarkly holds under the latest pin is accepted": {
			local: "legacy-haiku", server: "legacy-haiku", serverKey: "Anthropic.claude-haiku-4-5", serverPinned: 2,
		},
		// LaunchDarkly holds the name under an older pin. An unpinned file
		// pushes the latest version, so the name is checked against it.
		"unpinned name LaunchDarkly holds under an older pin is refused": {
			local: "claude-haiku-4-0", server: "claude-haiku-4-0", serverKey: "Anthropic.claude-haiku-4-5", serverPinned: 1,
			wantErr: `model "claude-haiku-4-0" does not match model config "Anthropic.claude-haiku-4-5", whose model is "claude-haiku-4-5"`,
		},
		"pin moved to a version with another model is refused": {
			local: "claude-haiku-4-5", server: "claude-haiku-4-5", serverKey: "Anthropic.claude-haiku-4-5", pinned: 1, serverPinned: 2,
			wantVersionsRead: 1,
			wantErr:          `model "claude-haiku-4-5" does not match model config "Anthropic.claude-haiku-4-5", whose model is "claude-haiku-4-0"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, api := haikuSynced(t, test.local, test.server, test.serverKey, test.pinned, cmp.Or(test.serverPinned, test.pinned))

			stdout, _, err := runPrompt(t, root, api, "--yes")

			assert.Equal(t, test.wantVersionsRead, countRequests(api.requests, "GET", "/versions"), "versions requests")
			if test.wantErr == "" {
				require.NoError(t, err)
				assert.Equal(t, test.local, api.variation.Model["modelName"])
				assert.Equal(t, cmp.Or(test.pinned, test.serverPinned), api.variation.ModelConfigVersion, "the version does not change")
				return
			}
			require.Error(t, err)
			assert.Contains(t, stdout+err.Error(), test.wantErr)
			assert.Contains(t, stdout+err.Error(), "or remove modelName.")
			requireOnlyReads(t, api.requests)
			assert.Equal(t, test.serverKey, api.variation.ModelConfigKey, "nothing is pushed")
			assert.Equal(t, test.server, api.variation.Model["modelName"], "nothing is pushed")
		})
	}
}

// A pinned modelConfigVersion above the latest version, or below 1, does not
// exist. LaunchDarkly numbers versions from 1 with no gaps. The pin is refused
// at plan time, naming the variation, the key and the version, and nothing is
// written.
func TestPromptRejectsPinnedModelConfigVersionThatDoesNotExist(t *testing.T) {
	for name, test := range map[string]struct {
		mode   string
		pinned int
	}{
		"above the latest, dry run": {mode: "--dry-run", pinned: 5},
		"above the latest, --yes":   {mode: "--yes", pinned: 5},
		"below 1, dry run":          {mode: "--dry-run", pinned: -1},
		"below 1, --yes":            {mode: "--yes", pinned: -1},
	} {
		t.Run(name, func(t *testing.T) {
			root := initRepository(t)
			local := variation("Default")
			local.ModelConfigKey = "Anthropic.claude-haiku-4-5"
			local.ModelConfigVersion = test.pinned
			writeVariation(t, root, local, true)
			latest := haikuModelConfig()
			latest.Version = 2
			api := &directAPI{configMissing: true, modelConfigs: []syncapi.ModelConfig{latest}}

			stdout, _, err := runPrompt(t, root, api, test.mode)

			require.Error(t, err, "the plan is not clean")
			message := stdout + err.Error()
			assert.Contains(t, message, "production/support/default", "the message names the variation")
			assert.Contains(t, message, fmt.Sprintf(`model config "Anthropic.claude-haiku-4-5" has no version %d`, test.pinned))
			assert.Contains(t, message, "invalid_reference")
			assert.Contains(t, message, "Its latest version is 2.")
			requireOnlyReads(t, api.requests)
			assert.True(t, api.configMissing, "the config is not created")
		})
	}
}

func TestPromptFirstSyncCreatesUpsertVariation(t *testing.T) {
	root := initRepository(t)
	local := variation("New")
	local.ModelConfigKey = "gemini"
	local.Model = map[string]any{"modelName": "gemini"}
	writeVariation(t, root, local, true)
	api := &directAPI{modelConfigs: []syncapi.ModelConfig{{Key: "gemini", ID: "gemini", Version: 4}}}

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	require.NotNil(t, api.variation)
	assert.Equal(t, local.Name, api.variation.Name)
	assert.Equal(t, 4, api.variation.ModelConfigVersion)

	local.ModelConfigVersion = 4
	assertManifestFingerprint(t, root, local)
	requireLocalModelConfigVersion(t, root, 0)

	api.requests = nil
	_, _, err = runPrompt(t, root, api, "--yes")
	require.NoError(t, err)
	requireOnlyReads(t, api.requests)
}

func TestPromptAttachesLatestToolToManagedVariation(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, true)
	writeManifest(t, root, baseline)
	tool := syncdomain.Tool{
		Key: "search", Description: pointer("Search documentation"),
		Schema: map[string]any{"type": "object"},
	}
	api := &directAPI{
		variation: pointer(baseline),
		tools: map[string]versionedTool{
			"search": {Tool: tool, Version: 4},
		},
	}

	_, _, err := runPrompt(
		t,
		root,
		api,
		"attach",
		"tool",
		"search",
		"--to=production/support/default",
		"--yes",
	)

	require.NoError(t, err)
	require.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 4}}, api.variation.Tools)

	resources, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, resources, 1)
	require.Len(t, resources[0].Variation.Attachments, 1)
	assert.Equal(t, "search", resources[0].Variation.Attachments[0].Key())
	_, err = os.Stat(filepath.Join(root, ".launchdarkly", "production", "tools", "search.json"))
	require.NoError(t, err)

	expected := baseline
	expected.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	expected.Attachments = []syncdomain.Attachment{toolAttachment(tool, 0)}
	assertManifestFingerprint(t, root, expected)
}

func TestPromptAttachesLatestSkillAsMarkdownFile(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, true)
	writeManifest(t, root, baseline)
	description := "Customer support guidance"
	markdown := "Follow the support process.\n"
	skill := syncdomain.Skill{Key: "support", Name: "Support", Description: description, Markdown: markdown}
	api := &directAPI{
		variation: pointer(baseline),
		skills: map[string]versionedSkill{
			"support": {Skill: skill, Version: 3},
		},
	}

	_, _, err := runPrompt(
		t,
		root,
		api,
		"attach",
		"skill",
		"support",
		"--to=production/support/default",
		"--yes",
	)

	require.NoError(t, err)
	require.Equal(t, []syncdomain.AttachmentRef{{Key: "support", Version: 3}}, api.variation.Skills)
	content, err := os.ReadFile(filepath.Join(
		root, ".launchdarkly", "production", "skills", "support.md",
	))
	require.NoError(t, err)
	assert.Equal(t, "---\nkey: support\ndescription: Customer support guidance\n---\n\nFollow the support process.\n", string(content))
}

// An attach stops before the variation step when the project has no tool,
// so the user does not answer every prompt only to find an empty list.
func TestPromptAttachToolStopsWhenTheProjectHasNoTools(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, true)
	writeManifest(t, root, baseline)
	api := &directAPI{variation: pointer(baseline), tools: map[string]versionedTool{}}

	_, _, err := runPrompt(t, root, api, "attach", "tool", "--yes", "--no-input")

	require.Error(t, err)
	assert.Contains(t, err.Error(), `project "production" has no tools to attach. Create one in LaunchDarkly first.`)
	assert.Equal(t, 1, countRequests(api.requests, http.MethodGet, "/ai-tools"), "one read of the tool list")
	assert.Empty(t, api.variation.Tools, "nothing was attached")
}

// The same stop applies to skills.
func TestPromptAttachSkillStopsWhenTheProjectHasNoSkills(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, true)
	writeManifest(t, root, baseline)
	api := &directAPI{variation: pointer(baseline), skills: map[string]versionedSkill{}}

	_, _, err := runPrompt(t, root, api, "attach", "skill", "--yes", "--no-input")

	require.Error(t, err)
	assert.Contains(t, err.Error(), `project "production" has no skills to attach. Create one in LaunchDarkly first.`)
	assert.Equal(t, 1, countRequests(api.requests, http.MethodGet, "/ai-configs/skills"), "one read of the skill list")
	assert.Empty(t, api.variation.Skills, "nothing was attached")
}

func TestPromptRejectsSkillAttachmentForCompletionVariation(t *testing.T) {
	root := initRepository(t)
	completion := variation("Completion")
	completion.Mode = syncdomain.VariationModeCompletion
	completion.Instructions = ""
	completion.Messages = []syncdomain.Message{{Role: "system", Content: "Help"}}
	writeVariation(t, root, completion, true)
	skill := syncdomain.Skill{Key: "support", Name: "Support", Markdown: "# Support\n"}
	api := &directAPI{
		skills: map[string]versionedSkill{
			"support": {Skill: skill, Version: 3},
		},
	}

	_, _, err := runPrompt(
		t,
		root,
		api,
		"attach",
		"skill",
		"support",
		"--to=production/support/default",
		"--yes",
	)

	require.ErrorContains(t, err, "skills can only be attached to agent-mode configs")
	assert.Empty(t, api.requests)
	resources, compileErr := synclocal.CompileWorkspace(root)
	require.NoError(t, compileErr)
	require.Len(t, resources, 1)
	assert.Empty(t, resources[0].Variation.Attachments)
}

func TestPromptCreatesMissingToolWhenUpsertIsEnabled(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, true)
	writeManifest(t, root, baseline)
	attachLocalTool(t, root, baseline, true)
	api := &directAPI{variation: pointer(baseline), tools: map[string]versionedTool{}}

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	require.Contains(t, api.tools, "my-second-tool")
	assert.Equal(t, 1, api.tools["my-second-tool"].Version)
	require.Equal(t, []syncdomain.AttachmentRef{{Key: "my-second-tool", Version: 1}}, api.variation.Tools)
}

func TestPromptCreatesMissingSkillWhenUpsertIsEnabled(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, true)
	writeManifest(t, root, baseline)
	withSkill := baseline
	withSkill.Skills = []syncdomain.AttachmentRef{{Key: "handoff"}}
	_, err := synclocal.NewStore(root).ReplaceVariations([]synclocal.VariationReplacement{{
		ProjectKey: "production", ConfigKey: "support", Variation: withSkill,
	}})
	require.NoError(t, err)
	skillFile := "---\nkey: handoff\ndescription: Hand off to a person\nname: Human handoff\nupsert: true\n---\n\n# Handoff\n"
	writeLocalFile(t, root, "skills/handoff.md", skillFile)
	api := &directAPI{variation: pointer(baseline)}

	_, _, err = runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.Equal(t, syncdomain.Skill{
		Key: "handoff", Name: "Human handoff", Description: "Hand off to a person", Markdown: "# Handoff\n",
	}, api.skills["handoff"].Skill)
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "handoff", Version: 1}}, api.variation.Skills)
	content, err := os.ReadFile(filepath.Join(root, syncdomain.RootDir, "production", "skills", "handoff.md"))
	require.NoError(t, err)
	assert.Equal(t, skillFile, string(content))
}

func TestPromptExplainsUpsertForMissingTool(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, true)
	writeManifest(t, root, baseline)
	attachLocalTool(t, root, baseline, false)
	api := &directAPI{variation: pointer(baseline), tools: map[string]versionedTool{}}

	output, _, err := runPrompt(t, root, api, "--yes")

	fix := `To create it, add "upsert": true to its file and run ldcli sync tools --project production --key my-second-tool.`
	require.ErrorContains(t, err, fix)
	assert.Contains(t, output, fix)
	assert.NotContains(t, err.Error(), "unknown error")
}

func TestPromptVersionsChangedToolBeforeUpdatingVariation(t *testing.T) {
	root := initRepository(t)
	originalDescription := "Search documentation"
	updatedDescription := "Search all documentation"
	tool := syncdomain.Tool{
		Key: "search", Description: &originalDescription,
		Schema: map[string]any{"type": "object"},
	}
	baseline := variation("Baseline")
	baseline.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 2}}
	baseline.Attachments = []syncdomain.Attachment{toolAttachment(tool, 2)}
	writeVariation(t, root, baseline, true)
	writeManifest(t, root, baseline)
	api := &directAPI{
		variation: pointer(baseline),
		tools: map[string]versionedTool{
			"search": {Tool: tool, Version: 2},
		},
	}
	toolPath := filepath.Join(root, ".launchdarkly", "production", "tools", "search.json")
	require.NoError(t, os.WriteFile(toolPath, []byte(`{
  "formatVersion": 1,
  "key": "search",
  "description": "Search all documentation",
  "schema": {"type": "object"}
}
`), 0o644))

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.Equal(t, 3, api.tools["search"].Version)
	assert.Equal(t, updatedDescription, *api.tools["search"].Description)
	require.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 3}}, api.variation.Tools)

	expected := baseline
	expected.Attachments[0].Tool.Description = &updatedDescription
	assertManifestFingerprint(t, root, expected)
}

func TestPromptPullsLatestToolAndAdvancesVariationPin(t *testing.T) {
	root := initRepository(t)
	oldDescription := "Search documentation"
	newDescription := "Search all documentation"
	oldTool := syncdomain.Tool{
		Key: "search", Description: &oldDescription,
		Schema: map[string]any{"type": "object"},
	}
	latestTool := oldTool
	latestTool.Description = &newDescription
	baseline := variation("Baseline")
	baseline.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 2}}
	baseline.Attachments = []syncdomain.Attachment{toolAttachment(oldTool, 2)}
	writeVariation(t, root, baseline, true)
	writeManifest(t, root, baseline)
	serverVariation := baseline
	serverVariation.Attachments = nil
	api := &directAPI{
		variation: &serverVariation,
		tools: map[string]versionedTool{
			"search": {Tool: latestTool, Version: 3},
		},
	}

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	require.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 3}}, api.variation.Tools)
	content, err := os.ReadFile(filepath.Join(root, ".launchdarkly", "production", "tools", "search.json"))
	require.NoError(t, err)
	assert.Contains(t, string(content), "Search all documentation")

	expected := baseline
	expected.Attachments[0] = toolAttachment(latestTool, 3)
	assertManifestFingerprint(t, root, expected)
}

// A tool file that no variation uses syncs on its own, so a sync keeps the
// file and both of its rows.
func TestPromptKeepsUnreferencedLocalToolWithYes(t *testing.T) {
	root := initRepository(t)
	tool := syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}}
	baseline := variation("Baseline")
	baseline.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 2}}
	baseline.Attachments = []syncdomain.Attachment{toolAttachment(tool, 2)}
	writeVariation(t, root, baseline, true)
	writeManifest(t, root, baseline)
	serverVariation := baseline
	serverVariation.Attachments = nil
	api := &directAPI{
		variation: &serverVariation,
		tools: map[string]versionedTool{
			"search": {Tool: tool, Version: 2},
		},
	}
	detached := variation("Baseline")
	_, err := synclocal.NewStore(root).ReplaceVariations([]synclocal.VariationReplacement{{
		ProjectKey: "production", ConfigKey: "support", Variation: detached,
	}})
	require.NoError(t, err)

	_, _, err = runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.Empty(t, api.variation.Tools)
	assert.Contains(t, api.tools, "search")
	_, err = os.Stat(filepath.Join(root, ".launchdarkly", "production", "tools", "search.json"))
	require.NoError(t, err, "the tool file stays")
	searchFingerprint, err := syncdomain.FingerprintAttachment("production", toolAttachment(tool, 2))
	require.NoError(t, err)
	assert.Equal(t, []syncmanifest.Resource{
		{ResourceKind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "search", Fingerprint: searchFingerprint},
		{ResourceKind: syncdomain.KindVariation, ProjectKey: "production", LookupKey: "support/default", Fingerprint: fingerprint(t, detached)},
	}, readLock(t, root).Resources)
	assert.Contains(t, manifestsByRoot[root].Items, syncapi.SyncManifestResource{
		ResourceKind: syncdomain.KindTool, ResourceLookupKey: "search", Fingerprint: searchFingerprint, Version: 1,
	})
}

// A detach of a variation keeps the tools that it used, with their files
// and rows. Without --yes and without a terminal, detach changes nothing.
func TestPromptDetachKeepsToolsOfTheVariation(t *testing.T) {
	root := initRepository(t)
	tool := syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}}
	baseline := variation("Baseline")
	baseline.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	baseline.Attachments = []syncdomain.Attachment{toolAttachment(tool, 1)}
	writeVariation(t, root, baseline, true)
	writeManifest(t, root, baseline)
	api := &directAPI{variation: pointer(baseline), tools: map[string]versionedTool{"search": {Tool: tool, Version: 1}}}
	detach := []string{"detach", "--project", "production", "--config-key", "support", "--key", "default", "--no-input"}
	toolFile := filepath.Join(root, syncdomain.RootDir, "production", "tools", "search.json")

	_, _, err := runPrompt(t, root, api, detach...)
	require.ErrorContains(t, err, "rerun with --yes")
	assert.Len(t, readLock(t, root).Resources, 2, "nothing changes")

	stdout, _, err := runPrompt(t, root, api, append(detach, "--yes")...)
	require.NoError(t, err)
	assert.Equal(t, "Detached resources:\n- variation production/support/default\n", stdout)
	_, err = os.Stat(toolFile)
	require.NoError(t, err, "the tool file stays")
	assert.Equal(t, []syncdomain.ResourceID{{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "search"}},
		lockResourceIDs(readLock(t, root)))
	assert.Len(t, manifestsByRoot[root].Items, 1)
}

func lockResourceIDs(lock syncmanifest.Manifest) []syncdomain.ResourceID {
	ids := make([]syncdomain.ResourceID, 0, len(lock.Resources))
	for _, resource := range lock.Resources {
		ids = append(ids, resource.ID())
	}
	return ids
}

func TestPromptUpdateResolvesOmittedModelConfigVersionToLatest(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Matching")
	baseline.ModelConfigKey = "gemini"
	baseline.ModelConfigVersion = 2
	baseline.Model = map[string]any{"modelName": "gemini"}

	local := baseline
	local.ModelConfigVersion = 0
	writeVariation(t, root, local, true)
	writeManifest(t, root, baseline)
	api := &directAPI{
		variation:    pointer(baseline),
		modelConfigs: []syncapi.ModelConfig{{Key: "gemini", ID: "gemini", Version: 4}},
	}

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	require.NotNil(t, api.variation)
	assert.Equal(t, 4, api.variation.ModelConfigVersion)

	local.ModelConfigVersion = 4
	assertManifestFingerprint(t, root, local)
	requireLocalModelConfigVersion(t, root, 0)

	api.requests = nil
	_, _, err = runPrompt(t, root, api, "--yes")
	require.NoError(t, err)
	requireOnlyReads(t, api.requests)
}

// A push of a variation that newly attaches a tracked tool must not publish
// the local copy over a change in LaunchDarkly. A dry run plans a pull of the
// tool and changes nothing. The sync then pulls the tool, and the variation
// pins the pulled version.
func TestPromptPushOfANewToolReferenceKeepsTheLaunchDarklyChange(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeManifest(t, root, baseline)
	trackTool(t, root, searchTool("old"))
	local := baseline
	local.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	local.Attachments = []syncdomain.Attachment{toolAttachment(searchTool("old"), 0)}
	writeVariation(t, root, local, true)
	api := &directAPI{variation: pointer(baseline), tools: map[string]versionedTool{"search": {Tool: searchTool("new"), Version: 2}}}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"tool search update_local", "variation support/default update_server"}, planRows(t, stdout))
	requireOnlyReads(t, api.requests)
	assert.Contains(t, readLocalFile(t, root, "tools/search.json"), `"description": "old"`)

	_, _, err = runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.Zero(t, countRequests(api.requests, "PATCH", "/ai-tools/search"), "the push must not publish the old local copy")
	assert.Equal(t, "new", *api.tools["search"].Description)
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 2}}, api.variation.Tools)
	assert.Contains(t, readLocalFile(t, root, "tools/search.json"), `"description": "new"`)
}

// A pull of a variation that newly references a tracked tool must not write
// the LaunchDarkly copy over a local edit. A dry run plans a push of the tool
// and changes nothing. The sync then pushes the tool, and the file keeps the
// edit. The next sync only repins the variation.
func TestPromptPullOfANewToolReferenceKeepsTheLocalEdit(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, true)
	writeManifest(t, root, baseline)
	trackTool(t, root, searchTool("old"))
	writeLocalFile(t, root, "tools/search.json",
		`{"formatVersion": 1, "key": "search", "description": "edited", "schema": {"type": "object"}}`)
	server := baseline
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	api := &directAPI{variation: &server, tools: map[string]versionedTool{"search": {Tool: searchTool("old"), Version: 1}}}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"tool search update_server", "variation support/default update_local"}, planRows(t, stdout))
	requireOnlyReads(t, api.requests)
	assert.Contains(t, readLocalFile(t, root, "tools/search.json"), `"description": "edited"`)

	_, _, err = runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.Contains(t, readLocalFile(t, root, "tools/search.json"), `"description": "edited"`, "the local edit stays")
	assert.Equal(t, "edited", *api.tools["search"].Description)
	assert.Equal(t, 2, api.tools["search"].Version)
	stdout, _, err = runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"variation support/default update_server"}, planRows(t, stdout))
	assert.Contains(t, stdout, `"attachment versions"`, "the variation only repins the tool")
}

// The same holds for a skill.
func TestPromptPullOfANewSkillReferenceKeepsTheLocalEdit(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, true)
	writeManifest(t, root, baseline)
	summarize := syncdomain.Skill{Key: "summarize", Name: "Summarize", Description: "Summarize", Markdown: "Old.\n"}
	trackAttachment(t, root, syncdomain.Attachment{Kind: syncdomain.AttachmentSkill, Version: 1, Skill: &summarize})
	writeLocalFile(t, root, "skills/summarize.md", "---\nkey: summarize\ndescription: Summarize\n---\n\nEdited.\n")
	server := baseline
	server.Skills = []syncdomain.AttachmentRef{{Key: "summarize", Version: 1}}
	api := &directAPI{variation: &server, skills: map[string]versionedSkill{"summarize": {Skill: summarize, Version: 1}}}

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.Contains(t, readLocalFile(t, root, "skills/summarize.md"), "Edited.", "the local edit stays")
	assert.Equal(t, "Edited.\n", api.skills["summarize"].Markdown)
}

// When both sides of a newly referenced tool changed, the tool row is a
// conflict, and one choice covers the tool and the variation.
func TestPromptNewToolReferenceWithTwoChangesIsAConflict(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeManifest(t, root, baseline)
	trackTool(t, root, searchTool("old"))
	local := baseline
	local.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	local.Attachments = []syncdomain.Attachment{toolAttachment(searchTool("edited"), 0)}
	writeVariation(t, root, local, true)
	api := &directAPI{variation: pointer(baseline), tools: map[string]versionedTool{"search": {Tool: searchTool("new"), Version: 2}}}

	_, stderr, err := runPrompt(t, root, api, "--yes", "--no-input")

	require.ErrorContains(t, err, "conflict resolution requires --conflict or --resolve without interactive input")
	assert.Contains(t, stderr, "Conflict: tool production/search changed on both sides. "+
		"It shares a changed tool or skill with variation production/support/default, so one choice covers them all.")
	requireOnlyReads(t, api.requests)
}

// A tool that only the local version of a conflicted variation newly uses
// keeps its own row and action. A choice of LaunchDarkly, which does not use
// the tool, drops that row, so the choice does not pull the tool over its
// local edit.
func TestPromptConflictChoiceDoesNotPullAToolThatOnlyTheLocalVersionUses(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeManifest(t, root, baseline)
	trackTool(t, root, searchTool("old"))
	local := variation("Local")
	local.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	local.Attachments = []syncdomain.Attachment{toolAttachment(searchTool("edited"), 0)}
	writeVariation(t, root, local, true)
	server := variation("LaunchDarkly")
	api := &directAPI{variation: &server, tools: map[string]versionedTool{"search": {Tool: searchTool("old"), Version: 1}}}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.ErrorContains(t, err, "cannot sync conflicted resource variation production/support/default")
	assert.Equal(t, []string{"tool search update_server", "variation support/default conflict"}, planRows(t, stdout))

	stdout, _, err = runPrompt(t, root, api, "--conflict", "launchdarkly", "--yes", "--no-input", "--output", "json")

	require.NoError(t, err)
	assert.Equal(t, []string{"variation support/default update_local"}, planRows(t, stdout), "the choice does not pull the tool")
	assert.Equal(t, "old", *api.tools["search"].Description)
	assert.Zero(t, countRequests(api.requests, "PATCH", "/ai-tools/search"))
}

// A choice of local for a conflicted variation that newly uses a tool must not
// publish the old local copy over a LaunchDarkly change of the tool. The tool
// row keeps its own pull, and the variation pins the pulled version.
func TestPromptConflictChoiceOfLocalKeepsTheLaunchDarklyChangeOfANewTool(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeManifest(t, root, baseline)
	trackTool(t, root, searchTool("old"))
	local := variation("Local")
	local.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	local.Attachments = []syncdomain.Attachment{toolAttachment(searchTool("old"), 0)}
	writeVariation(t, root, local, true)
	server := variation("LaunchDarkly")
	api := &directAPI{variation: &server, tools: map[string]versionedTool{"search": {Tool: searchTool("new"), Version: 2}}}

	_, _, err := runPrompt(t, root, api, "--conflict", "local", "--yes", "--no-input")

	require.NoError(t, err)
	assert.Zero(t, countRequests(api.requests, "PATCH", "/ai-tools/search"), "the push must not publish the old local copy")
	assert.Equal(t, "new", *api.tools["search"].Description)
	assert.Equal(t, "Local", api.variation.Name)
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 2}}, api.variation.Tools)
	assert.Contains(t, readLocalFile(t, root, "tools/search.json"), `"description": "new"`)
}

// When a tool that a conflicted variation newly uses changed on both sides,
// the tool and the variation form one conflict with one choice.
func TestPromptConflictWithANewToolThatChangedOnBothSidesIsOneChoice(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeManifest(t, root, baseline)
	trackTool(t, root, searchTool("old"))
	local := variation("Local")
	local.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	local.Attachments = []syncdomain.Attachment{toolAttachment(searchTool("edited"), 0)}
	writeVariation(t, root, local, true)
	server := variation("LaunchDarkly")
	api := &directAPI{variation: &server, tools: map[string]versionedTool{"search": {Tool: searchTool("new"), Version: 2}}}

	_, stderr, err := runPrompt(t, root, api, "--yes", "--no-input")
	require.ErrorContains(t, err, "conflict resolution requires --conflict or --resolve without interactive input")
	assert.Contains(t, stderr, "Conflict: tool production/search changed on both sides. "+
		"It shares a changed tool or skill with variation production/support/default, so one choice covers them all.")

	_, _, err = runPrompt(t, root, api, "--conflict", "local", "--yes", "--no-input")
	require.NoError(t, err)
	assert.Equal(t, "edited", *api.tools["search"].Description)
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 3}}, api.variation.Tools)
}

// A newly referenced tool whose two sides are equal cannot be overwritten, so
// the plan has no row for it.
func TestPromptNewToolReferenceWithEqualSidesPlansNoToolRow(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeManifest(t, root, baseline)
	trackTool(t, root, searchTool("same"))
	local := baseline
	local.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	local.Attachments = []syncdomain.Attachment{toolAttachment(searchTool("same"), 0)}
	writeVariation(t, root, local, true)
	api := &directAPI{variation: pointer(baseline), tools: map[string]versionedTool{"search": {Tool: searchTool("same"), Version: 1}}}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")

	require.NoError(t, err)
	assert.Equal(t, []string{"variation support/default update_server"}, planRows(t, stdout))
}

func searchTool(description string) syncdomain.Tool {
	return syncdomain.Tool{Key: "search", Description: pointer(description), Schema: map[string]any{"type": "object"}}
}

// trackTool records the tool in sync.lock and in the remote manifest, as a
// sync that synced it does.
func trackTool(t *testing.T, root string, tool syncdomain.Tool) {
	t.Helper()
	trackAttachment(t, root, toolAttachment(tool, 1))
}

func trackAttachment(t *testing.T, root string, attachment syncdomain.Attachment) {
	t.Helper()
	lock := readLock(t, root)
	require.NoError(t, lock.SetAttachments("production", []syncdomain.Attachment{attachment}))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
	fingerprint, err := syncdomain.FingerprintAttachment("production", attachment)
	require.NoError(t, err)
	manifestsByRoot[root].Items = append(manifestsByRoot[root].Items, syncapi.SyncManifestResource{
		ResourceKind: syncdomain.Kind(attachment.Kind), ResourceLookupKey: attachment.Key(), Fingerprint: fingerprint, Version: 1,
	})
}

func readLocalFile(t *testing.T, root, projectPath string) string {
	t.Helper()
	return string(must(os.ReadFile(filepath.Join(root, syncdomain.RootDir, "production", filepath.FromSlash(projectPath)))))
}

func TestPromptPushesLocalChangeAndAdvancesManifest(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	local := variation("Local")
	writeVariation(t, root, local, true)
	writeManifest(t, root, baseline)
	api := &directAPI{variation: pointer(baseline)}

	stdout, _, err := runPrompt(t, root, api, "--yes", "--output", "json")

	require.NoError(t, err)
	assert.Contains(t, stdout, `"status": "succeeded"`)
	require.NotNil(t, api.variation)
	assert.Equal(t, local.Name, api.variation.Name)
	assertManifestFingerprint(t, root, local)
}

func TestPromptPullsServerChangeAndAdvancesManifest(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	server := variation("Server")
	writeVariation(t, root, baseline, false)
	writeManifest(t, root, baseline)
	api := &directAPI{variation: pointer(server)}

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	resources, err := synclocal.Compile(os.DirFS(root))
	require.NoError(t, err)
	require.Len(t, resources, 1)
	actual := resources[0].Variation
	assert.Equal(t, server.Name, actual.Name)
	assertManifestFingerprint(t, root, server)
}

func TestPromptRoundTripsOutputFormat(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	server := variation("Server")
	server.OutputFormat = map[string]any{"type": "object"}
	writeVariation(t, root, baseline, false)
	writeManifest(t, root, baseline)
	api := &directAPI{variation: pointer(server)}

	_, _, err := runPrompt(t, root, api, "--yes")
	require.NoError(t, err)

	resources, err := synclocal.Compile(os.DirFS(root))
	require.NoError(t, err)
	require.Len(t, resources, 1)
	pulled := resources[0].Variation
	assert.Equal(t, server.OutputFormat, pulled.OutputFormat)

	local := server
	local.OutputFormat = map[string]any{"type": "array"}
	_, err = synclocal.NewStore(root).ReplaceVariations([]synclocal.VariationReplacement{{
		ProjectKey: "production", ConfigKey: "support", Variation: local,
	}})
	require.NoError(t, err)

	_, _, err = runPrompt(t, root, api, "--yes")
	require.NoError(t, err)
	assert.Equal(t, local.OutputFormat, api.variation.OutputFormat)

	local.OutputFormat = nil
	_, err = synclocal.NewStore(root).ReplaceVariations([]synclocal.VariationReplacement{{
		ProjectKey: "production", ConfigKey: "support", Variation: local,
	}})
	require.NoError(t, err)

	_, _, err = runPrompt(t, root, api, "--yes")
	require.NoError(t, err)
	assert.Empty(t, api.variation.OutputFormat)
}

func TestPromptPullPreservesLocalModelOverridesAcrossVersions(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	baseline.ModelConfigKey = "gemini"
	baseline.ModelConfigVersion = 4
	baseline.Model = map[string]any{
		"modelName":  "gemini-1",
		"parameters": map[string]any{"temperature": 0.2},
		"custom":     map[string]any{"tone": "friendly"},
	}

	local := baseline
	local.ModelConfigVersion = 0
	local.Model = map[string]any{"custom": map[string]any{"tone": "friendly"}}
	writeVariation(t, root, local, false)
	writeManifest(t, root, baseline)

	server := baseline
	server.Name = "Server"
	server.Model = map[string]any{
		"modelName":  "gemini-1",
		"parameters": map[string]any{"temperature": 0.2},
		"custom":     map[string]any{"tone": "formal"},
	}
	api := &directAPI{
		variation: pointer(server),
		modelConfigs: []syncapi.ModelConfig{{
			Key: "gemini", ID: "gemini-1", Version: 4,
			Params: map[string]any{"temperature": 0.2},
		}},
	}

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	requireLocalModelConfigVersion(t, root, 0)
	assertManifestFingerprint(t, root, server)

	api.modelConfigs[0] = syncapi.ModelConfig{
		Key: "gemini", ID: "gemini-2", Version: 5,
		Params: map[string]any{"temperature": 0.4},
	}
	_, _, err = runPrompt(t, root, api, "--yes")
	require.NoError(t, err)
	require.NotNil(t, api.variation)
	assert.Equal(t, 5, api.variation.ModelConfigVersion)
	assert.Equal(t, map[string]any{
		"modelName":  "gemini-2",
		"parameters": map[string]any{"temperature": 0.4},
		"custom":     map[string]any{"tone": "formal"},
	}, api.variation.Model)
	requireLocalModelConfigVersion(t, root, 0)

	api.requests = nil
	_, _, err = runPrompt(t, root, api, "--yes")
	require.NoError(t, err)
	requireOnlyReads(t, api.requests)
}

// A working copy that is behind another working copy must pull the newer
// LaunchDarkly state. It must not write its older file back to LaunchDarkly.
// A synced variation is code-owned, so LaunchDarkly reports code_canonical.
// When another working copy synced after this copy's lock, that ownership
// must not turn the pull into a push of the older file.
func TestPromptStaleWorkingCopyPullsInsteadOfReverting(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, false)
	writeManifest(t, root, baseline)
	api := &directAPI{
		variation:  pointer(baseline),
		directions: map[string]syncdomain.SyncDirection{"variation:support/default": syncdomain.SyncDirectionCodeCanonical},
	}
	_, _, err := runPrompt(t, root, api, "--yes")
	require.NoError(t, err)

	// Another working copy syncs a change. The shared remote manifest moves.
	other := variation("Other working copy")
	api.variation = pointer(other)
	writeRemoteManifest(t, root, other)
	manifestsByRoot[root].Items[0].Version = 2

	_, review, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.Equal(t, other.Name, api.variation.Name)
	assert.False(t, slices.ContainsFunc(api.requests, func(request string) bool {
		return strings.HasPrefix(request, "PATCH ") && strings.Contains(request, "/variations/")
	}), "sync wrote the older local file back to LaunchDarkly")
	assert.Contains(t, review, "Note: Another working copy synced variation production/support/default after your sync.lock. "+
		"LaunchDarkly holds that change, so this sync pulls it.")
	resources, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, resources, 1)
	assert.Equal(t, other.Name, resources[0].Variation.Name)

	// The lock and the remote manifest agree again, so the note is gone.
	_, review, err = runPrompt(t, root, api, "--dry-run")
	require.NoError(t, err)
	assert.NotContains(t, review, "Another working copy synced")
}

// A stale row whose file and LaunchDarkly still match sync.lock has nothing
// to pull or push, but the remote manifest holds the other copy's entry. The
// sync must write this copy's entry anyway, so that the note goes.
func TestPromptStaleInSyncRowClearsTheNoteOnTheNextRun(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, false)
	writeManifest(t, root, baseline)
	api := &directAPI{variation: pointer(baseline)}
	_, _, err := runPrompt(t, root, api, "--yes")
	require.NoError(t, err)

	// Another working copy recorded a different fingerprint, and LaunchDarkly
	// then went back to the text of this copy's file.
	writeRemoteManifest(t, root, variation("Other working copy"))
	manifestsByRoot[root].Items[0].Version = 2

	// The plan names the manifest write, so that it does not look like a
	// plan without changes.
	stdout, _, err := runPrompt(t, root, api, "--dry-run")
	require.NoError(t, err)
	assert.Equal(t, "1 manifest entry to record.\n", stdout)
	api.requests = nil

	stdout, review, err := runPrompt(t, root, api, "--yes")
	require.NoError(t, err)
	assert.Contains(t, review, "Note: Another working copy synced variation production/support/default after your sync.lock. "+
		"This sync records your entry in the remote manifest.")
	assert.Equal(t, "0 applied, 1 manifest entry recorded.\n", stdout)
	assert.Zero(t, countRequests(api.requests, "PATCH", "/ai-configs/support/variations/default"), "nothing was pushed")
	assert.Equal(t, 2, countRequests(api.requests, "PATCH", "/configs/sync/manifests"), "the access check and one write")
	assertManifestFingerprint(t, root, baseline)

	// The lock and the remote manifest agree again, so the note is gone.
	_, review, err = runPrompt(t, root, api, "--dry-run")
	require.NoError(t, err)
	assert.NotContains(t, review, "Another working copy synced")
}

// The manifest write is the only work of a stale row that is in sync. When
// that write fails after the apply, the result must not say that the entry
// was recorded, and the note stays for the next run.
func TestPromptStaleInSyncRowFailsWhenTheManifestWriteFails(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, false)
	writeManifest(t, root, baseline)
	api := &directAPI{variation: pointer(baseline)}
	_, _, err := runPrompt(t, root, api, "--yes")
	require.NoError(t, err)
	other := variation("Other working copy")
	writeRemoteManifest(t, root, other)
	manifestsByRoot[root].Items[0].Version = 2
	// The access check passes, and the write with the entry fails.
	api.manifestWriteErr = errors.New("manifest write failed")

	stdout, _, err := runPrompt(t, root, api, "--yes")

	require.ErrorContains(t, err, "manifest write failed")
	assert.Contains(t, stdout, "Failed: variation production/support/default: manifest entry not recorded: ")
	assert.Contains(t, stdout, "manifest write failed\n")
	assert.Contains(t, stdout, "0 applied, 1 failed.\n")
	assert.NotContains(t, stdout, "manifest entry recorded")
	assertManifestFingerprint(t, root, other)

	api.manifestWriteErr = nil
	_, review, err := runPrompt(t, root, api, "--dry-run")
	require.NoError(t, err)
	assert.Contains(t, review, "Another working copy synced variation production/support/default", "the row is still stale")
}

// When this copy edited the file too, the stale row is a conflict, and the
// user may choose either side, LaunchDarkly included, although code owns
// the variation.
func TestPromptStaleWorkingCopyWithALocalEditIsAConflict(t *testing.T) {
	for _, choice := range []string{"launchdarkly", "local"} {
		t.Run(choice, func(t *testing.T) {
			root := initRepository(t)
			baseline := variation("Baseline")
			writeVariation(t, root, baseline, false)
			writeManifest(t, root, baseline)
			api := &directAPI{
				variation:  pointer(baseline),
				directions: map[string]syncdomain.SyncDirection{"variation:support/default": syncdomain.SyncDirectionCodeCanonical},
			}
			_, _, err := runPrompt(t, root, api, "--yes")
			require.NoError(t, err)

			other := variation("Other working copy")
			api.variation = pointer(other)
			writeRemoteManifest(t, root, other)
			manifestsByRoot[root].Items[0].Version = 2
			edited := variation("Local edit")
			_, err = synclocal.NewStore(root).ReplaceVariations([]synclocal.VariationReplacement{{
				ProjectKey: "production", ConfigKey: "support", Variation: edited,
			}})
			require.NoError(t, err)

			_, review, err := runPrompt(t, root, api, "--dry-run")
			require.Error(t, err, "a dry run reports the conflict")
			assert.Contains(t, review, "Your file changed too. Choose a side with --conflict or --resolve")

			_, _, err = runPrompt(t, root, api, "--yes", "--no-input")
			require.ErrorContains(t, err, "conflict resolution requires --conflict or --resolve")
			assert.Equal(t, other.Name, api.variation.Name, "nothing was pushed")

			_, _, err = runPrompt(t, root, api, "--yes", "--no-input", "--conflict", choice)
			require.NoError(t, err)
			resources, err := synclocal.CompileWorkspace(root)
			require.NoError(t, err)
			require.Len(t, resources, 1)
			if choice == "launchdarkly" {
				assert.Equal(t, other.Name, resources[0].Variation.Name, "the LaunchDarkly side can win")
				assert.Equal(t, other.Name, api.variation.Name)
			} else {
				assert.Equal(t, edited.Name, api.variation.Name, "the local side can win")
			}
		})
	}
}

func TestPromptDetachArchive(t *testing.T) {
	tests := map[string]struct {
		arguments []string
		wantError string
	}{
		"archive with --yes": {
			arguments: []string{"--archive", "--yes", "--no-input"},
		},
		"archive without --yes": {
			arguments: []string{"--archive", "--no-input"},
			wantError: "rerun with --yes",
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			root := initRepository(t)
			baseline := variation("Baseline")
			writeVariation(t, root, baseline, false)
			writeManifest(t, root, baseline)
			api := &directAPI{variation: pointer(baseline)}
			_, _, err := runPrompt(t, root, api, "--yes")
			require.NoError(t, err)

			_, _, err = runPrompt(t, root, api, append([]string{"detach", "production/support/default"}, test.arguments...)...)

			variationFile := filepath.Join(root, syncdomain.RootDir, "production", "configs", "support", "default.prompt.md")
			_, statErr := os.Stat(variationFile)
			if test.wantError != "" {
				require.ErrorContains(t, err, test.wantError)
				assert.NotEqual(t, "archived", api.variationState)
				assert.NoError(t, statErr)
				assert.NotEmpty(t, manifestsByRoot[root].Items)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "archived", api.variationState)
			assert.ErrorIs(t, statErr, os.ErrNotExist)
			assert.Empty(t, manifestsByRoot[root].Items)
			// The lock had only this variation, so detach removes the file.
			_, statErr = os.Stat(filepath.Join(root, syncdomain.RootDir, "sync.lock"))
			assert.ErrorIs(t, statErr, os.ErrNotExist)
		})
	}
}

func TestPromptFilterSyncsOnlyTheNamedVariation(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, variation("Local"), true)
	writeManifest(t, root, baseline)
	other := addOtherProjectVariation(t, root)
	lockBefore := readLock(t, root)
	api := &directAPI{variation: pointer(baseline)}

	_, _, err := runPrompt(t, root, api, "--project", "production", "--config-key", "support", "--key", "default", "--yes")

	require.NoError(t, err)
	assert.Equal(t, "Local", api.variation.Name)
	for _, request := range api.requests {
		assert.NotContains(t, request, "/projects/other/")
	}
	lockAfter := readLock(t, root)
	assert.Contains(t, lockAfter.Resources, other)
	assert.Contains(t, lockBefore.Resources, other)
	assert.NotEqual(t, lockBefore, lockAfter)
}

func TestPromptTargetFlagErrorsComeBeforeAnyRequest(t *testing.T) {
	tests := map[string]struct {
		arguments []string
		want      string
	}{
		"key without project": {[]string{"--key", "default"}, "--key needs --project"},
		"key without config": {
			[]string{"--project", "production", "--key", "default"},
			"--key needs --config-key. In sync prompts, --key is a variation key.",
		},
		"config without project": {[]string{"--config-key", "support"}, "--config-key needs --project"},
		"blank project":          {[]string{"--project", " "}, "--project cannot be blank"},
		"repeated key": {
			[]string{"--project", "production", "--config-key", "support", "--key", "default", "--key", "default"},
			"variation production/support/default was selected more than once",
		},
		"key that is not synced": {
			[]string{"--project", "production", "--config-key", "support", "--key", "serch"},
			"variation production/support/serch is not synced in this repository. " +
				"To start syncing it, run ldcli sync prompts add --project production --config-key support --key serch.",
		},
		"project that is not synced": {
			[]string{"--project", "demo"},
			`project "demo" has no synced resources in this repository. To start, run ldcli sync prompts add --project demo.`,
		},
		"config that is not synced": {
			[]string{"--project", "production", "--config-key", "chat"},
			`config "chat" in project "production" has no synced variations in this repository. ` +
				"To start, run ldcli sync prompts add --project production --config-key chat.",
		},
		"selectors and target flags": {
			[]string{"add", "production/support/other", "--project", "production"},
			"pass variations as --project, --config-key, and --key, or as project-key/config-key/variation-key arguments, not both",
		},
		"project that --to does not name": {
			[]string{"attach", "tool", "search", "--project", "production", "--to", "other/support/default"},
			`--to "other/support/default" names project "other", but --project is "production"`,
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			root := initRepository(t)
			writeVariation(t, root, variation("Baseline"), true)
			writeManifest(t, root, variation("Baseline"))
			api := &directAPI{}

			_, _, err := runPrompt(t, root, api, append(test.arguments, "--no-input")...)

			require.ErrorContains(t, err, test.want)
			assert.Empty(t, api.requests)
		})
	}
}

func TestPromptAddsVariationsNamedByTargetFlags(t *testing.T) {
	root := initRepository(t)
	api := &directAPI{variation: pointer(variation("Remote"))}

	stdout, _, err := runPrompt(t, root, api, "add", "--project", "production", "--config-key", "support", "--key", "default", "--no-input")

	require.NoError(t, err)
	assert.Contains(t, stdout, "Added 1 variation file")
	assertManifestFingerprint(t, root, variation("Remote"))
}

// The project is the one target flag with a default: the project
// configuration, which LD_PROJECT or ldcli config --set project gives, as
// the other ldcli commands use it.
func TestPromptTakesTheProjectFromTheConfiguration(t *testing.T) {
	root := initRepository(t)
	api := &directAPI{variation: pointer(variation("Remote"))}
	t.Setenv("LD_PROJECT", "production")

	stdout, _, err := runPrompt(t, root, api, "add", "--config-key", "support", "--key", "default", "--no-input")

	require.NoError(t, err)
	assert.Contains(t, stdout, "Added 1 variation file")
	assertManifestFingerprint(t, root, variation("Remote"))
}

// A default project fills in --project on the commands that need a target,
// such as add and link. On a plain sync, --project is a filter, so the default
// must not narrow it: the plain sync still covers the whole workspace.
func TestPromptDefaultProjectDoesNotFilterAPlainSync(t *testing.T) {
	// The workspace syncs production/support/default and has a local edit to push.
	root := initRepository(t)
	writeVariation(t, root, variation("Edited"), true)
	writeManifest(t, root, variation("Baseline"))
	api := &directAPI{variation: pointer(variation("Baseline"))}

	// The user sets a default project that this workspace has never synced.
	t.Setenv("LD_PROJECT", "demo")

	// A plain sync: no --project, no selector, no --to.
	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err, "the default project must not turn a plain sync into a sync of demo only")
	assert.Equal(t, []string{"variation support/default update_server"}, planRows(t, stdout),
		"the plan still covers the production variation")

	_, _, err = runPrompt(t, root, api, "--yes")
	require.NoError(t, err)
	assert.Equal(t, "Edited", api.variation.Name, "the local edit reaches LaunchDarkly")
}

// A project-key/config-key/variation-key argument names its project, so the
// project configuration gives way to it, whether the two projects match or
// not. The same holds for --to of attach.
func TestPromptSelectorsWinOverTheConfiguredProject(t *testing.T) {
	for _, configured := range []string{"production", "other"} {
		t.Run("add with LD_PROJECT="+configured, func(t *testing.T) {
			root := initRepository(t)
			api := &directAPI{variation: pointer(variation("Remote"))}
			t.Setenv("LD_PROJECT", configured)

			stdout, _, err := runPrompt(t, root, api, "add", "production/support/default", "--no-input")

			require.NoError(t, err)
			assert.Contains(t, stdout, "Added 1 variation file")
		})
		t.Run("detach with LD_PROJECT="+configured, func(t *testing.T) {
			root := initRepository(t)
			baseline := variation("Baseline")
			writeVariation(t, root, baseline, true)
			writeManifest(t, root, baseline)
			api := &directAPI{variation: pointer(baseline)}
			t.Setenv("LD_PROJECT", configured)

			_, _, err := runPrompt(t, root, api, "detach", "production/support/default", "--yes", "--no-input")

			require.NoError(t, err)
			assert.NoFileExists(t, filepath.Join(root, syncdomain.RootDir, "production", "configs", "support", "default.prompt.md"))
		})
		t.Run("attach with LD_PROJECT="+configured, func(t *testing.T) {
			root := initRepository(t)
			baseline := variation("Baseline")
			writeVariation(t, root, baseline, true)
			writeManifest(t, root, baseline)
			api := &directAPI{
				variation: pointer(baseline),
				tools:     map[string]versionedTool{"search": {Tool: searchTool("Search"), Version: 1}},
			}
			t.Setenv("LD_PROJECT", configured)

			_, _, err := runPrompt(t, root, api, "attach", "tool", "search", "--to=production/support/default", "--yes", "--no-input")

			require.NoError(t, err)
			assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 1}}, api.variation.Tools)
		})
	}
}

// The other sync flags come only from the command line. A user's environment
// must not apply, filter, or resolve a sync.
func TestPromptIgnoresSyncFlagsFromTheEnvironment(t *testing.T) {
	root := initRepository(t)
	writeVariation(t, root, variation("Local"), true)
	writeManifest(t, root, variation("Baseline"))
	api := &directAPI{variation: pointer(variation("Baseline"))}
	t.Setenv("LD_YES", "true")
	t.Setenv("LD_CONFLICT", "bogus")
	t.Setenv("LD_KEY", "default")
	t.Setenv("LD_NO_INPUT", "true")

	_, _, err := runPrompt(t, root, api)
	require.ErrorContains(t, err, "interactive confirmation requires a terminal")
	requireOnlyReads(t, api.requests)

	_, _, err = runPrompt(t, root, api, "add")
	require.ErrorContains(t, err, "interactive prompt selection requires a terminal")
}

func TestPromptReadsTheAccessTokenFromTheEnvironment(t *testing.T) {
	root := initRepository(t)
	writeVariation(t, root, variation("Baseline"), true)
	writeManifest(t, root, variation("Baseline"))
	api := &directAPI{variation: pointer(variation("Baseline")), manifest: manifestsByRoot[root]}
	t.Chdir(root)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LD_ACCESS_TOKEN", "token")

	stdout, _, err := cmd.CallCmdCapturingStderr(t, cmd.APIClients{ResourcesClient: api}, analytics.NoopClientFn{}.Tracker(),
		[]string{"sync", "prompts", "--base-uri", "https://example.test", "--dry-run", "--output", "plaintext"})

	require.NoError(t, err)
	assert.Equal(t, "No changes. 1 in sync.\n", string(stdout))
}

// A filtered sync does not see the variations outside the filter. A missing
// file of such a variation must not make its tool look unused, because a full
// sync restores the file.
func TestPromptFilterKeepsToolsOfVariationsOutsideTheFilter(t *testing.T) {
	tests := map[string]struct {
		local string
	}{
		"with a change":    {local: "Local"},
		"without a change": {local: "Baseline"},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			root := initRepository(t)
			baseline := variation("Baseline")
			writeVariation(t, root, variation(test.local), true)
			writeManifest(t, root, baseline)
			toolID := addOtherProjectVariationWithTool(t, root)
			toolPath := filepath.Join(root, syncdomain.RootDir, "other", "tools", "search.json")
			api := &directAPI{variation: pointer(baseline)}

			_, _, err := runPrompt(t, root, api, "--project", "production", "--yes")

			require.NoError(t, err)
			assert.Equal(t, test.local, api.variation.Name)
			assert.FileExists(t, toolPath)
			assert.True(t, slices.ContainsFunc(readLock(t, root).Resources, func(resource syncmanifest.Resource) bool {
				return resource.ID() == toolID
			}), "the sync.lock file must keep the tool of the other project")
			for _, request := range api.requests {
				assert.NotContains(t, request, "/projects/other/")
			}
		})
	}
}

// addOtherProjectVariationWithTool tracks a variation that uses the tool
// "search" in a second project. The tool file exists, but the variation file
// is missing, as after a branch switch. It returns the ID of the tool.
func addOtherProjectVariationWithTool(t *testing.T, root string) syncdomain.ResourceID {
	t.Helper()
	store := synclocal.NewStore(root)
	value := variation("Other")
	value.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	value.Attachments = []syncdomain.Attachment{toolAttachment(syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}}, 1)}
	_, err := store.Add([]synclocal.VariationFile{{ProjectKey: "other", ConfigKey: "chat", Upsert: true, Variation: value}})
	require.NoError(t, err)

	lock := readLock(t, root)
	require.NoError(t, lock.SetAttachments("other", value.Attachments))
	id := syncdomain.VariationID("other", "chat", "default")
	fingerprint, err := syncdomain.FingerprintVariation(id.ProjectKey, id.LookupKey, value)
	require.NoError(t, err)
	lock.SetFingerprint(id, fingerprint)
	require.NoError(t, syncmanifest.WriteLock(store, lock))

	_, err = store.DeleteVariations([]synclocal.VariationDeletion{{ProjectKey: "other", ConfigKey: "chat", VariationKey: "default"}})
	require.NoError(t, err)
	require.FileExists(t, filepath.Join(root, syncdomain.RootDir, "other", "tools", "search.json"))
	return value.Attachments[0].ID("other")
}

// addOtherProjectVariation syncs a variation in a second project and returns
// its sync.lock entry.
func addOtherProjectVariation(t *testing.T, root string) syncmanifest.Resource {
	t.Helper()
	store := synclocal.NewStore(root)
	value := variation("Other")
	_, err := store.Add([]synclocal.VariationFile{{ProjectKey: "other", ConfigKey: "chat", Upsert: true, Variation: value}})
	require.NoError(t, err)
	id := syncdomain.VariationID("other", "chat", "default")
	fingerprint, err := syncdomain.FingerprintVariation(id.ProjectKey, id.LookupKey, value)
	require.NoError(t, err)

	lock := readLock(t, root)
	lock.SetFingerprint(id, fingerprint)
	require.NoError(t, syncmanifest.WriteLock(store, lock))
	return syncmanifest.Resource{ResourceKind: id.Kind, ProjectKey: id.ProjectKey, LookupKey: id.LookupKey, Fingerprint: fingerprint}
}

func readLock(t *testing.T, root string) syncmanifest.Manifest {
	t.Helper()
	lock, err := syncmanifest.ReadLock(synclocal.NewStore(root))
	require.NoError(t, err)
	return lock
}

func TestPromptPlansToolAndSkillRowsByScope(t *testing.T) {
	root, api := writeStandaloneAttachmentWorkspace(t)
	tools := []string{"tool lookup update_manifest", "tool refund create_server", "tool search in_sync"}
	skills := []string{"skill summarize in_sync", "skill triage update_manifest"}
	variations := []string{"variation support/default in_sync"}

	for scope, want := range map[syncdomain.Scope][]string{
		syncdomain.ScopePrompts: variations,
		syncdomain.ScopeTools:   tools,
		syncdomain.ScopeSkills:  skills,
		syncdomain.ScopeAll:     slices.Concat(skills, tools, variations),
	} {
		t.Run(string(scope), func(t *testing.T) {
			api.requests = nil

			stdout, err := runSyncAction(t, root, api, scope, syncprompt.SyncAction{DryRun: true}, false)

			require.NoError(t, err)
			assert.Equal(t, want, planRows(t, stdout))
			requireOnlyReads(t, api.requests)
			if scope == syncdomain.ScopeAll {
				assert.Equal(t, 1, countRequests(api.requests, "GET", "/ai-tools/search"),
					"the tool row and the variation share one read")
			}
		})
	}
}

func TestPromptFiltersToolRowsBeforeAnyRead(t *testing.T) {
	root, api := writeStandaloneAttachmentWorkspace(t)
	filter := syncdomain.Filter{Project: "production", Keys: []string{"lookup"}}

	stdout, err := runSyncAction(t, root, api, syncdomain.ScopeTools, syncprompt.SyncAction{DryRun: true, Filter: filter}, false)

	require.NoError(t, err)
	assert.Equal(t, []string{"tool lookup update_manifest"}, planRows(t, stdout))
	assert.Equal(t, []string{
		"GET https://example.test/api/v2/projects/production/configs/sync/manifests",
		"GET https://example.test/api/v2/projects/production/ai-tools/lookup",
	}, api.requests)

	for _, test := range []struct {
		filter syncdomain.Filter
		want   string
	}{
		{
			syncdomain.Filter{Project: "production", Keys: []string{"serch"}},
			"tool production/serch is not synced in this repository. " +
				"To start syncing it, run ldcli sync tools add --project production --key serch.",
		},
		{
			syncdomain.Filter{Project: "demo"},
			`project "demo" has no synced resources in this repository. To start, run ldcli sync tools add --project demo.`,
		},
	} {
		api.requests = nil
		_, err := runSyncAction(t, root, api, syncdomain.ScopeTools, syncprompt.SyncAction{DryRun: true, Filter: test.filter}, false)
		require.EqualError(t, err, test.want)
		assert.Empty(t, api.requests)
	}
}

func TestPromptSyncsStandaloneToolsAndSkills(t *testing.T) {
	root, api := writeStandaloneAttachmentWorkspace(t)
	writeLocalFile(t, root, "tools/search.json", `{"formatVersion": 1, "key": "search", "description": "Search", "schema": {"type": "object"}}`)
	all := syncprompt.SyncAction{}

	// One plan pushes the tool once, creates the new tool, records the rest,
	// and then pins the new tool version in the variation.
	stdout, err := runSyncAction(t, root, api, syncdomain.ScopeAll, all, true)
	require.NoError(t, err)
	assert.Contains(t, stdout, `"lookupKey": "search",
      "action": "update_server",
      "status": "succeeded",
      "version": 2`)
	assert.Equal(t, 1, countRequests(api.requests, "PATCH", "/ai-tools/search"))
	assert.Equal(t, 1, countRequests(api.requests, "POST", "/ai-tools"))
	assert.Equal(t, 2, countRequests(api.requests, "PATCH", "/configs/sync/manifests"), "the access check and one write")
	assert.Less(t, slices.Index(api.requests, "PATCH https://example.test/api/v2/projects/production/ai-tools/search"),
		slices.Index(api.requests, "PATCH https://example.test/api/v2/projects/production/ai-configs/support/variations/default"))
	assert.Equal(t, 1, api.tools["refund"].Version)
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 2}}, api.variation.Tools)
	assert.Len(t, readLock(t, root).Resources, 6, "the lock keeps every tool and skill, also the ones that no variation uses")

	api.requests = nil
	stdout, err = runSyncAction(t, root, api, syncdomain.ScopeAll, syncprompt.SyncAction{DryRun: true}, false)
	require.NoError(t, err)
	for _, row := range planRows(t, stdout) {
		assert.True(t, strings.HasSuffix(row, " in_sync"), row)
	}

	// A change in LaunchDarkly pulls into the standalone file.
	lookup := api.tools["lookup"]
	lookup.Description = pointer("Look up an order")
	lookup.Version++
	api.tools["lookup"] = lookup
	_, err = runSyncAction(t, root, api, syncdomain.ScopeTools, syncprompt.SyncAction{}, true)
	require.NoError(t, err)
	content, err := os.ReadFile(filepath.Join(root, syncdomain.RootDir, "production", "tools", "lookup.json"))
	require.NoError(t, err)
	assert.Contains(t, string(content), "Look up an order")

	// A hand-written skill file with upsert creates the skill.
	writeLocalFile(t, root, "skills/handoff.md", "---\nkey: handoff\ndescription: Hand off\nname: Human handoff\nupsert: true\n---\n\n# Handoff\n")
	_, err = runSyncAction(t, root, api, syncdomain.ScopeSkills, syncprompt.SyncAction{}, true)
	require.NoError(t, err)
	assert.Equal(t, "Human handoff", api.skills["handoff"].Name)

	// LaunchDarkly owns the skill name after the create. A rename there is not
	// a change, and a push of a local edit does not send the local name.
	handoff := api.skills["handoff"]
	handoff.Name = "Renamed in LaunchDarkly"
	api.skills["handoff"] = handoff
	stdout, err = runSyncAction(t, root, api, syncdomain.ScopeSkills, syncprompt.SyncAction{DryRun: true}, false)
	require.NoError(t, err)
	assert.Contains(t, planRows(t, stdout), "skill handoff in_sync", "a rename in LaunchDarkly is not a change")
	writeLocalFile(t, root, "skills/handoff.md",
		"---\nkey: handoff\ndescription: Hand off to a person\nname: Human handoff\nupsert: true\n---\n\n# Handoff\n")
	api.requests = nil
	_, err = runSyncAction(t, root, api, syncdomain.ScopeSkills, syncprompt.SyncAction{}, true)
	require.NoError(t, err)
	assert.Equal(t, 1, countRequests(api.requests, "PATCH", "/ai-configs/skills/handoff"))
	assert.Equal(t, "Hand off to a person", api.skills["handoff"].Description)
	assert.Equal(t, "Renamed in LaunchDarkly", api.skills["handoff"].Name, "the push must not send the local name")
	content, err = os.ReadFile(filepath.Join(root, syncdomain.RootDir, "production", "skills", "handoff.md"))
	require.NoError(t, err)
	assert.Contains(t, string(content), "name: Human handoff\n", "the file keeps its local name")
	assert.Contains(t, string(content), "upsert: true\n")

	// A deletion in LaunchDarkly deletes the standalone file and its baseline.
	delete(api.tools, "lookup")
	_, err = runSyncAction(t, root, api, syncdomain.ScopeTools, syncprompt.SyncAction{}, true)
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(root, syncdomain.RootDir, "production", "tools", "lookup.json"))
	assert.ErrorIs(t, err, os.ErrNotExist)
	assert.NotContains(t, string(must(os.ReadFile(filepath.Join(root, syncdomain.RootDir, "sync.lock")))), "key: lookup")
}

// A workspace with only a tool file, or only a skill file, syncs with its own
// scope and with the scope of every kind. A sync of prompts leaves it out and
// says so.
func TestScopesSyncAWorkspaceWithOnlyOneTool(t *testing.T) {
	for _, test := range []struct {
		scope syncdomain.Scope
		file  string
		row   string
		note  string
		api   *directAPI
	}{
		{
			scope: syncdomain.ScopeTools, file: "tools/lookup.json", row: "tool lookup",
			note: "Note: 1 standalone tool is not in this plan. Run ldcli sync all to include them.\n",
			api: &directAPI{tools: map[string]versionedTool{
				"lookup": {Tool: syncdomain.Tool{Key: "lookup", Schema: map[string]any{"type": "object"}}, Version: 2},
			}},
		},
		{
			scope: syncdomain.ScopeSkills, file: "skills/triage.md", row: "skill triage",
			note: "Note: 1 standalone skill is not in this plan. Run ldcli sync all to include them.\n",
			api: &directAPI{skills: map[string]versionedSkill{
				"triage": {Skill: syncdomain.Skill{Key: "triage", Description: "Triage", Markdown: "Pick a queue.\n"}, Version: 3},
			}},
		},
	} {
		t.Run(string(test.scope), func(t *testing.T) {
			root := initRepository(t)
			writeLocalFile(t, root, "tools/lookup.json", `{"formatVersion": 1, "key": "lookup", "schema": {"type": "object"}}`)
			writeLocalFile(t, root, "skills/triage.md", "---\nkey: triage\ndescription: Triage\n---\n\nPick a queue.\n")
			require.NoError(t, os.Remove(filepath.Join(root, syncdomain.RootDir, "production", otherFile(test.file))))

			stdout, err := runSyncAction(t, root, test.api, test.scope, syncprompt.SyncAction{}, true)
			require.NoError(t, err)
			assert.Contains(t, stdout, `"action": "update_manifest",
      "status": "succeeded"`)

			for _, scope := range []syncdomain.Scope{test.scope, syncdomain.ScopeAll} {
				stdout, err = runSyncAction(t, root, test.api, scope, syncprompt.SyncAction{DryRun: true}, false)
				require.NoError(t, err)
				assert.Equal(t, []string{test.row + " in_sync"}, planRows(t, stdout), "scope %s", scope)
			}

			stdout, notes, err := runScoped(t, root, test.api, syncprompt.Options{Action: syncprompt.SyncAction{DryRun: true}})
			require.NoError(t, err)
			assert.Empty(t, planRows(t, stdout))
			assert.Equal(t, test.note, notes)
		})
	}
}

// otherFile returns the standalone file of the other kind in
// TestScopesSyncAWorkspaceWithOnlyOneTool.
func otherFile(file string) string {
	if file == "tools/lookup.json" {
		return "skills/triage.md"
	}
	return "tools/lookup.json"
}

// The count of standalone files reads only their paths, so an invalid file
// does not break a sync of prompts.
func TestSyncPromptsCountsStandaloneFilesWithoutReadingThem(t *testing.T) {
	root, api := writeStandaloneAttachmentWorkspace(t)
	writeLocalFile(t, root, "tools/broken.json", "not JSON")

	_, notes, err := runScoped(t, root, api, syncprompt.Options{Action: syncprompt.SyncAction{DryRun: true}})

	require.NoError(t, err)
	assert.Equal(t, "Note: 1 standalone skill and 3 standalone tools are not in this plan. Run ldcli sync all to include them.\n", notes)
}

// A linked tool or skill has a descriptor instead of a managed file, and the
// count of standalone files includes it.
func TestSyncPromptsCountsLinkedStandaloneDescriptors(t *testing.T) {
	root, api := writeStandaloneAttachmentWorkspace(t)
	writeLocalFile(t, root, "../../tools/audit.json", `{"description": "Audit an order", "inputSchema": {"type": "object"}}`)
	_, err := synclocal.NewStore(root).WriteDescriptor(
		syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "audit"},
		syncdomain.Reference{
			File: "tools/audit.json", Format: "json", Select: "$",
			Map: map[string]string{"description": "description", "schema": "inputSchema"},
		},
	)
	require.NoError(t, err)

	_, notes, err := runScoped(t, root, api, syncprompt.Options{Action: syncprompt.SyncAction{DryRun: true}})

	require.NoError(t, err)
	assert.Equal(t, "Note: 1 standalone skill and 3 standalone tools are not in this plan. Run ldcli sync all to include them.\n", notes)
}

// --config-key and --key select variations, so a filtered sync of prompts
// counts the standalone files of its project.
func TestSyncPromptsWithAConfigFilterCountsStandaloneFiles(t *testing.T) {
	for _, filter := range []syncdomain.Filter{
		{Project: "production"},
		{Project: "production", ConfigKey: "support"},
		{Project: "production", ConfigKey: "support", Keys: []string{"default"}},
	} {
		root, api := writeStandaloneAttachmentWorkspace(t)

		stdout, notes, err := runScoped(t, root, api, syncprompt.Options{Action: syncprompt.SyncAction{Filter: filter, DryRun: true}})

		require.NoError(t, err)
		assert.Equal(t, []string{"variation support/default in_sync"}, planRows(t, stdout), "filter %+v", filter)
		assert.Equal(t, "Note: 1 standalone skill and 2 standalone tools are not in this plan. Run ldcli sync all to include them.\n",
			notes, "filter %+v", filter)
	}
}

// A tool that a variation pull newly references has a row in the plan, so
// the count of standalone files leaves it out.
func TestSyncPromptsDoesNotCountAToolThatHasARow(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, true)
	writeManifest(t, root, baseline)
	trackTool(t, root, searchTool("old"))
	writeLocalFile(t, root, "tools/search.json",
		`{"formatVersion": 1, "key": "search", "description": "edited", "schema": {"type": "object"}}`)
	server := baseline
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	api := &directAPI{variation: &server, tools: map[string]versionedTool{"search": {Tool: searchTool("old"), Version: 1}}}

	stdout, notes, err := runScoped(t, root, api, syncprompt.Options{Action: syncprompt.SyncAction{DryRun: true}})

	require.NoError(t, err)
	assert.Contains(t, planRows(t, stdout), "tool search update_server")
	assert.Empty(t, notes)
}

func TestScopesStartFromARepositoryWithoutSyncFiles(t *testing.T) {
	root := initRepository(t)
	api := &directAPI{tools: map[string]versionedTool{
		"lookup": {Tool: syncdomain.Tool{Key: "lookup", Schema: map[string]any{"type": "object"}}, Version: 2},
	}}

	_, err := runSyncAction(t, root, api, syncdomain.ScopeAll, syncprompt.SyncAction{}, true)
	require.EqualError(t, err, "Nothing to sync in this repository. "+
		"To start, run ldcli sync prompts add, ldcli sync tools add, or ldcli sync skills add.")

	_, err = runSyncAction(t, root, api, syncdomain.ScopeTools, syncprompt.SyncAction{}, true)
	require.EqualError(t, err, "--project and --key are required with --no-input", "a sync of tools starts the add of tools")

	filter := syncdomain.Filter{Project: "production", Keys: []string{"lookup"}}
	stdout, err := runSyncAction(t, root, api, syncdomain.ScopeTools, syncprompt.SyncAction{Filter: filter}, true)
	require.NoError(t, err)
	assert.Equal(t, "Added 1 tool file in .launchdarkly.\n", stdout)
	assert.Equal(t, []syncdomain.ResourceID{{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "lookup"}},
		lockResourceIDs(readLock(t, root)))
}

func TestScopesAddAndDetachTools(t *testing.T) {
	root, api := writeStandaloneAttachmentWorkspace(t)
	require.NoError(t, os.Remove(filepath.Join(root, syncdomain.RootDir, "production", "tools", "lookup.json")))
	lookup := syncdomain.Filter{Project: "production", Keys: []string{"lookup"}}
	lookupFile := filepath.Join(root, syncdomain.RootDir, "production", "tools", "lookup.json")

	stdout, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopeTools, Action: syncprompt.AddAction{Filter: lookup, DryRun: true},
	})
	require.NoError(t, err)
	assert.Equal(t, "1 file to create:\n  .launchdarkly/production/tools/lookup.json   +7\n", stdout)
	_, err = os.Stat(lookupFile)
	require.ErrorIs(t, err, os.ErrNotExist)

	_, _, err = runScoped(t, root, api, syncprompt.Options{Scope: syncdomain.ScopeTools, Action: syncprompt.AddAction{Filter: lookup}})
	require.NoError(t, err)
	require.FileExists(t, lookupFile)
	lookupID := syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "lookup"}
	assert.Contains(t, lockResourceIDs(readLock(t, root)), lookupID)

	search := syncdomain.Filter{Project: "production", Keys: []string{"search"}}
	_, _, err = runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopeTools, Action: syncprompt.DetachAction{Filter: search}, Yes: true,
	})
	require.EqualError(t, err,
		"tool production/search is used by variation production/support/default. Remove it from that variation first.")

	stdout, _, err = runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopeTools, Action: syncprompt.DetachAction{Filter: lookup}, Yes: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "Detached resources:\n- tool production/lookup\n", stdout)
	_, err = os.Stat(lookupFile)
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.NotContains(t, lockResourceIDs(readLock(t, root)), lookupID)
	assert.Contains(t, api.tools, "lookup", "LaunchDarkly keeps the tool")
}

// Only variations have positional selectors, so a tools or skills scope
// rejects them before any request, and the error names the kind of the scope.
func TestScopesOfToolsAndSkillsRejectPositionalSelectors(t *testing.T) {
	selector := []syncdomain.ResourceID{syncdomain.VariationID("production", "support", "default")}
	for _, scope := range []syncdomain.Scope{syncdomain.ScopeTools, syncdomain.ScopeSkills} {
		for _, filter := range []syncdomain.Filter{{}, {Project: "production"}} {
			for _, action := range []syncprompt.CommandAction{
				syncprompt.AddAction{Resources: selector, Filter: filter},
				syncprompt.DetachAction{Resources: selector, Filter: filter},
			} {
				root, api := writeStandaloneAttachmentWorkspace(t)
				api.requests = nil

				_, _, err := runScoped(t, root, api, syncprompt.Options{Scope: scope, Action: action, Yes: true})

				require.EqualError(t, err, "only variations have positional selectors. Pass "+string(scope)+" as --project and --key.",
					"%s %T %+v", scope, action, filter)
				assert.Empty(t, api.requests)
			}
		}
	}
}

// Only variations have config keys, so every tools or skills action rejects
// --config-key before any request.
func TestScopesOfToolsAndSkillsRejectConfigKeys(t *testing.T) {
	filter := syncdomain.Filter{Project: "production", ConfigKey: "support"}
	for _, scope := range []syncdomain.Scope{syncdomain.ScopeTools, syncdomain.ScopeSkills} {
		for _, action := range []syncprompt.CommandAction{
			syncprompt.SyncAction{Filter: filter},
			syncprompt.AddAction{Filter: filter},
			syncprompt.DetachAction{Filter: filter},
		} {
			root, api := writeStandaloneAttachmentWorkspace(t)
			api.requests = nil

			_, _, err := runScoped(t, root, api, syncprompt.Options{Scope: scope, Action: action, Yes: true})

			require.EqualError(t, err, "--config-key is only valid for variations", "%s %T", scope, action)
			assert.Empty(t, api.requests)
		}
	}
}

// A tool and the variation that uses it form one conflict in a sync of every
// kind. A sync of only that tool resolves it, and the next sync of every kind
// only repins the variation.
func TestScopesResolveASharedToolConflict(t *testing.T) {
	root, api := writeStandaloneAttachmentWorkspace(t)
	_, err := runSyncAction(t, root, api, syncdomain.ScopeAll, syncprompt.SyncAction{}, true)
	require.NoError(t, err)
	writeLocalFile(t, root, "tools/search.json", `{"formatVersion": 1, "key": "search", "description": "Local", "schema": {"type": "object"}}`)
	search := api.tools["search"]
	search.Description, search.Version = pointer("LaunchDarkly"), search.Version+1
	api.tools["search"] = search

	_, notes, err := runScoped(t, root, api, syncprompt.Options{Scope: syncdomain.ScopeAll, Action: syncprompt.SyncAction{}, Yes: true})
	require.EqualError(t, err, "conflict resolution requires --conflict without interactive input")
	assert.Contains(t, notes, "Conflict: tool production/search changed on both sides. "+
		"It shares a changed tool or skill with variation production/support/default, so one choice covers them all.")

	api.requests = nil
	_, notes, err = runScoped(t, root, api, syncprompt.Options{
		Scope:          syncdomain.ScopeTools,
		Action:         syncprompt.SyncAction{Filter: syncdomain.Filter{Project: "production", Keys: []string{"search"}}},
		ConflictPolicy: syncprompt.ConflictPolicy{Default: syncprompt.ConflictUseLocal},
		Yes:            true,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, countRequests(api.requests, "PATCH", "/ai-tools/search"))
	assert.Zero(t, countRequests(api.requests, "PATCH", "/variations/default"), "a sync of tools never writes a variation")
	assert.Contains(t, notes, "Note: Prompt production/support/default uses tool search. "+
		"It repins on the next ldcli sync prompts or ldcli sync all.\n")

	stdout, err := runSyncAction(t, root, api, syncdomain.ScopeAll, syncprompt.SyncAction{DryRun: true}, false)
	require.NoError(t, err)
	assert.Contains(t, planRows(t, stdout), "variation support/default update_server")
	assert.Contains(t, planRows(t, stdout), "tool search in_sync")
	assert.Contains(t, stdout, `"attachment versions"`, "the variation only repins the tool")
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

// writeStandaloneAttachmentWorkspace syncs a variation that uses the tool
// "search" and the skill "summarize". It also writes three tool and skill
// files that no variation uses: "lookup" and "triage", which LaunchDarkly
// has, and "refund", which LaunchDarkly does not have and which has upsert.
func writeStandaloneAttachmentWorkspace(t *testing.T) (string, *directAPI) {
	t.Helper()
	root := initRepository(t)
	search := syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}}
	summarize := syncdomain.Skill{Key: "summarize", Description: "Summarize a ticket", Markdown: "Write three bullet points.\n"}
	used := variation("Baseline")
	used.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	used.Skills = []syncdomain.AttachmentRef{{Key: "summarize"}}
	used.Attachments = []syncdomain.Attachment{
		toolAttachment(search, 0), {Kind: syncdomain.AttachmentSkill, Skill: &summarize},
	}
	writeVariation(t, root, used, true)
	writeManifest(t, root, used)

	lookup := syncdomain.Tool{Key: "lookup", Schema: map[string]any{"type": "object"}}
	triage := syncdomain.Skill{Key: "triage", Name: "Triage", Description: "Triage a ticket", Markdown: "Pick a queue.\n"}
	writeLocalFile(t, root, "tools/lookup.json", `{"formatVersion": 1, "key": "lookup", "schema": {"type": "object"}}`)
	writeLocalFile(t, root, "tools/refund.json", `{"formatVersion": 1, "upsert": true, "key": "refund", "schema": {"type": "object"}}`)
	writeLocalFile(t, root, "skills/triage.md", "---\nkey: triage\ndescription: Triage a ticket\n---\n\nPick a queue.\n")

	server := used
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	server.Skills = []syncdomain.AttachmentRef{{Key: "summarize", Version: 1}}
	server.Attachments = nil
	summarizeInLaunchDarkly := summarize
	summarizeInLaunchDarkly.Name = "Summarize"
	return root, &directAPI{
		variation: &server,
		tools:     map[string]versionedTool{"search": {Tool: search, Version: 1}, "lookup": {Tool: lookup, Version: 2}},
		skills: map[string]versionedSkill{
			"summarize": {Skill: summarizeInLaunchDarkly, Version: 1}, "triage": {Skill: triage, Version: 3},
		},
	}
}

// runSyncAction runs one sync through Runner.Run, because no command selects
// a scope yet. It returns the JSON output.
func runSyncAction(
	t *testing.T, root string, api *directAPI, scope syncdomain.Scope, action syncprompt.CommandAction, yes bool,
) (string, error) {
	t.Helper()
	stdout, _, err := runScoped(t, root, api, syncprompt.Options{Scope: scope, Action: action, Yes: yes})
	return stdout, err
}

func TestSourceLinkUsesDirectionAndKeepsSourceInPlace(t *testing.T) {
	root := initRepository(t)
	source := []byte(`from agents import Agent
support = Agent(instructions="Local instructions.")
`)
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), source, 0o644))
	server := variation("Server instructions.")
	api := &directAPI{
		variation: &server,
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionCodeCanonical,
		}, patterns: map[string]string{"variation:support/default": "support/default"},
	}
	id := syncdomain.VariationID("production", "support", "default")

	output, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "agents.py", Select: `agents[id="support"]`,
			Map: map[string]string{"prompt": "instructions"},
		},
		Yes: true, ConflictPolicy: syncprompt.ConflictPolicy{Default: syncprompt.ConflictUseLocal},
	})

	require.NoError(t, err)
	assert.Contains(t, output, `"action": "update_server"`)
	require.NotNil(t, api.variation)
	assert.Equal(t, "Local instructions.", api.variation.Instructions)
	descriptor := filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml")
	require.FileExists(t, descriptor)
	actual, err := os.ReadFile(filepath.Join(root, "agents.py"))
	require.NoError(t, err)
	assert.Equal(t, source, actual)
	lock, err := os.ReadFile(filepath.Join(root, ".launchdarkly", "sync.lock"))
	require.NoError(t, err)
	assert.Contains(t, string(lock), "formatVersion: 1")
	assert.NotContains(t, string(lock), "file: agents.py")

	api.directions["variation:support/default"] = syncdomain.SyncDirectionServerCanonical
	api.variation.Instructions = "Server instructions after link."
	output, _, err = runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SyncAction{Filter: syncdomain.Filter{
			Project: "production", ConfigKey: "support", Keys: []string{"default"},
		}},
		Yes: true,
	})
	require.NoError(t, err)
	assert.Contains(t, output, `"action": "update_local"`)
	actual, err = os.ReadFile(filepath.Join(root, "agents.py"))
	require.NoError(t, err)
	assert.Equal(t, `from agents import Agent
support = Agent(instructions="Server instructions after link.")
`, string(actual))
}

// A link of a string constant needs no map. The descriptor records the map
// that the link resolved, and a descriptor without a map syncs the same way.
func TestSourceLinkOfAStringConstantNeedsNoMap(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "eval.py"), []byte(`BASE_PROMPT = "Local instructions."
`), 0o644))
	server := variation("Server instructions.")
	api := &directAPI{
		variation: &server,
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionCodeCanonical,
		}, patterns: map[string]string{"variation:support/default": "support/default"},
	}
	id := syncdomain.VariationID("production", "support", "default")

	_, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "eval.py", Select: `constants[id="BASE_PROMPT"]`,
		},
		Yes: true,
	})

	require.NoError(t, err)
	assert.Equal(t, "Local instructions.", api.variation.Instructions)
	descriptor := filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml")
	content, err := os.ReadFile(descriptor)
	require.NoError(t, err)
	assert.Contains(t, string(content), "map:\n  prompt: $\n")

	require.NoError(t, os.WriteFile(descriptor, []byte(`formatVersion: 1
file: eval.py
format: python
select: 'constants[id="BASE_PROMPT"]'
`), 0o644))
	api.directions["variation:support/default"] = syncdomain.SyncDirectionServerCanonical
	api.variation.Instructions = "Server instructions after link."
	output, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SyncAction{Filter: syncdomain.Filter{
			Project: "production", ConfigKey: "support", Keys: []string{"default"},
		}},
		Yes: true,
	})
	require.NoError(t, err)
	assert.Contains(t, output, `"action": "update_local"`)
	actual, err := os.ReadFile(filepath.Join(root, "eval.py"))
	require.NoError(t, err)
	assert.Equal(t, "BASE_PROMPT = \"Server instructions after link.\"\n", string(actual))
}

// A link with --upsert creates the config and the variation that
// LaunchDarkly does not have, in one run, from the source alone. The config
// takes the mode that the source implies and the name of its key.
func TestLinkUpsertCreatesTheConfigAndTheVariation(t *testing.T) {
	root := initRepository(t)
	source := []byte("from agents import Agent\nsupport = Agent(instructions=\"Local instructions.\")\n")
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), source, 0o644))
	api := &directAPI{configMissing: true}
	id := syncdomain.VariationID("production", "support", "default")

	output, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "agents.py", Select: `agents[id="support"]`,
			Map: map[string]string{"prompt": "instructions"}, Upsert: true,
		},
		Yes: true,
	})

	require.NoError(t, err)
	assert.Contains(t, output, `"action": "create_server"`)
	assert.Equal(t, 1, countRequests(api.requests, "POST", "/ai-configs"), "the config is created once")
	assert.False(t, api.configMissing)
	assert.Equal(t, syncdomain.VariationModeAgent, api.configMode, "a text prompt makes an agent config")
	require.NotNil(t, api.variation)
	assert.Equal(t, "Local instructions.", api.variation.Instructions)
	assert.Equal(t, "Default", api.variation.Name, "the name comes from the key")
	require.FileExists(t, filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml"))
	lock, err := os.ReadFile(filepath.Join(root, ".launchdarkly", "sync.lock"))
	require.NoError(t, err)
	assert.Contains(t, string(lock), "key: support/default", "the lock records the created variation")
	actual, err := os.ReadFile(filepath.Join(root, "agents.py"))
	require.NoError(t, err)
	assert.Equal(t, source, actual, "the source is not changed")
}

// --model-config-key gives the created variation a model config at its
// latest version, as an add does. An existing config is not created again.
func TestLinkUpsertCreatesTheVariationWithAModelConfig(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local instructions.\n"), 0o644))
	api := &directAPI{modelConfigs: []syncapi.ModelConfig{{Key: "gpt-5", Name: "GPT-5", Version: 3}}}
	id := syncdomain.VariationID("production", "support", "default")

	output, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "prompt.md", Upsert: true, ModelConfigKey: "gpt-5",
		},
		Yes: true,
	})

	require.NoError(t, err)
	assert.Contains(t, output, `"action": "create_server"`)
	assert.Zero(t, countRequests(api.requests, "POST", "/ai-configs"), "the config exists")
	require.NotNil(t, api.variation)
	assert.Equal(t, "gpt-5", api.variation.ModelConfigKey)
	assert.Equal(t, 3, api.variation.ModelConfigVersion)
	assert.Equal(t, "Local instructions.", api.variation.Instructions)
}

// A model name in --model-config-key is a common mistake. The problem says
// that the flag takes a key, and it names the keys for that model.
func TestLinkUpsertWithAModelNameNamesTheModelConfigKeys(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local instructions.\n"), 0o644))
	api := &directAPI{modelConfigs: []syncapi.ModelConfig{
		{Key: "OpenAI.gpt-5.4", ID: "gpt-5.4", Name: "GPT-5.4", Version: 1},
		{Key: "Anthropic.claude-haiku-4-5", ID: "claude-haiku-4-5", Name: "Claude Haiku 4.5", Version: 1},
		{Key: "Bedrock.openai.gpt-5.4", ID: "openai.gpt-5.4", Name: "GPT-5.4 on Bedrock", Version: 1},
	}}
	id := syncdomain.VariationID("production", "support", "default")

	_, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "prompt.md", Upsert: true, ModelConfigKey: "gpt-5.4",
		},
		Yes: true,
	})

	problem, ok := syncdomain.ProblemFrom(err)
	require.True(t, ok, "error: %v", err)
	assert.Equal(t, syncdomain.ErrorModelConfigNotFound, problem.Code)
	assert.Equal(t, `model config "gpt-5.4" was not found in project "production"`, problem.Message)
	assert.Equal(t, "--model-config-key takes a model config key, not a model name. "+
		`Keys for "gpt-5.4": OpenAI.gpt-5.4, Bedrock.openai.gpt-5.4. `+
		"To list all model keys on a project, run ldcli agent-control list-model-configs --project production.", problem.Suggestion)
	assert.Nil(t, api.variation, "the link creates nothing")
}

// A model name from the UI, such as "Claude Haiku 4.5", has spaces.
// LaunchDarkly refuses it with a 400, and the problem still names the key.
func TestLinkUpsertWithAModelNameWithSpacesNamesTheModelConfigKey(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local instructions.\n"), 0o644))
	api := &directAPI{modelConfigs: []syncapi.ModelConfig{
		{Key: "Anthropic.claude-haiku-4-5", ID: "claude-haiku-4-5", Name: "Claude Haiku 4.5", Version: 1},
	}}
	id := syncdomain.VariationID("production", "support", "default")

	_, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "prompt.md", Upsert: true, ModelConfigKey: "Claude Haiku 4.5",
		},
		Yes: true,
	})

	problem, ok := syncdomain.ProblemFrom(err)
	require.True(t, ok, "error: %v", err)
	assert.Equal(t, syncdomain.ErrorModelConfigNotFound, problem.Code)
	assert.Contains(t, problem.Suggestion, `Keys for "Claude Haiku 4.5": Anthropic.claude-haiku-4-5.`)
	assert.Nil(t, api.variation, "the link creates nothing")
}

// If the list of model configs fails too, link still names the problem and
// the command that lists the keys. The user never sees the raw API error.
func TestLinkUpsertWithAMissingModelConfigWhenTheListFails(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local instructions.\n"), 0o644))
	api := &directAPI{modelConfigsErr: fmt.Errorf(`{"code":"internal","message":"unavailable","statusCode":503}`)}
	id := syncdomain.VariationID("production", "support", "default")

	_, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope:  syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{ID: id, File: "prompt.md", Upsert: true, ModelConfigKey: "gpt-5.4"},
		Yes:    true,
	})

	problem, ok := syncdomain.ProblemFrom(err)
	require.True(t, ok, "error: %v", err)
	assert.Equal(t, syncdomain.ErrorModelConfigNotFound, problem.Code)
	assert.Equal(t, "--model-config-key takes a model config key, not a model name. "+
		"To list all model keys on a project, run ldcli agent-control list-model-configs --project production.", problem.Suggestion)
	assert.NotContains(t, err.Error(), "statusCode", "the raw API error is not shown")
	assert.Nil(t, api.variation, "the link creates nothing")
}

// --mode decides the mode of a config that --upsert creates. A text prompt
// becomes the one system message of a completion variation.
func TestLinkUpsertModeOverridesTheSourceMode(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local instructions.\n"), 0o644))
	api := &directAPI{configMissing: true}
	id := syncdomain.VariationID("production", "support", "default")

	_, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "prompt.md", Upsert: true, Mode: syncdomain.VariationModeCompletion,
		},
		Yes: true,
	})

	require.NoError(t, err)
	assert.Equal(t, syncdomain.VariationModeCompletion, api.configMode)
	require.NotNil(t, api.variation)
	assert.Equal(t, []syncdomain.Message{{Role: syncdomain.RoleSystem, Content: "Local instructions."}}, api.variation.Messages)
}

// Without --upsert, a missing config is a row of the plan that names the
// config and the flag, and it blocks the apply without a write.
func TestLinkWithoutUpsertNamesTheMissingConfig(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local instructions.\n"), 0o644))
	api := &directAPI{configMissing: true}
	id := syncdomain.VariationID("production", "support", "default")

	_, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope:  syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{ID: id, File: "prompt.md"},
		Yes:    true,
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), `config "support" does not exist in LaunchDarkly`)
	assert.Contains(t, err.Error(), "--upsert")
	assert.Zero(t, countRequests(api.requests, "POST", "/ai-configs"))
	assert.True(t, api.configMissing)
	assert.NoFileExists(t, filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml"), "a blocked link writes no descriptor")
}

// A link of a tool with --upsert creates the tool that LaunchDarkly does not
// have, through the same publish as a managed tool file with upsert.
func TestLinkUpsertCreatesAMissingTool(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Local","schema":{"type":"object"}}`), 0o644))
	api := &directAPI{tools: map[string]versionedTool{}}
	id := syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "search"}

	output, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopeTools,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "tool.json", Select: "$",
			Map: map[string]string{"description": "description", "schema": "schema"}, Upsert: true,
		},
		Yes: true,
	})

	require.NoError(t, err)
	assert.Contains(t, output, `"action": "create_server"`)
	require.Contains(t, api.tools, "search")
	assert.Equal(t, "Local", *api.tools["search"].Description)
	require.FileExists(t, filepath.Join(root, ".launchdarkly", "production", "tools", "search.ref.yaml"))
}

// LaunchDarkly answers server_canonical for a resource that no rule matches
// and no manifest syncs yet. That default does not block the create of a
// missing tool, because the create puts the tool in the synced manifest.
func TestLinkUpsertCreatesAMissingToolUnderTheDefaultSetting(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Local","schema":{"type":"object"}}`), 0o644))
	api := &directAPI{
		tools:      map[string]versionedTool{},
		directions: map[string]syncdomain.SyncDirection{"tool:search": syncdomain.SyncDirectionServerCanonical},
	}
	id := syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "search"}

	output, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopeTools,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "tool.json", Select: "$",
			Map: map[string]string{"description": "description", "schema": "schema"}, Upsert: true,
		},
		Yes: true,
	})

	require.NoError(t, err)
	assert.Contains(t, output, `"action": "create_server"`)
	require.Contains(t, api.tools, "search")
	assert.Equal(t, "Local", *api.tools["search"].Description)
	require.FileExists(t, filepath.Join(root, ".launchdarkly", "production", "tools", "search.ref.yaml"))
}

// The same default does not block the create of a missing skill.
func TestLinkUpsertCreatesAMissingSkillUnderTheDefaultSetting(t *testing.T) {
	root := initRepository(t)
	sourcePath := filepath.Join(root, ".agents", "skills", "refunds", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(sourcePath), 0o755))
	require.NoError(t, os.WriteFile(sourcePath, []byte("---\ndescription: Local refund guidance.\n---\n# Refunds\n\nUse the local policy.\n"), 0o644))
	api := &directAPI{
		skills:     map[string]versionedSkill{},
		directions: map[string]syncdomain.SyncDirection{"skill:refunds": syncdomain.SyncDirectionServerCanonical},
	}
	id := syncdomain.ResourceID{Kind: syncdomain.KindSkill, ProjectKey: "production", LookupKey: "refunds"}

	output, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopeSkills,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: ".agents/skills/refunds/SKILL.md", Upsert: true,
		},
		Yes: true,
	})

	require.NoError(t, err)
	assert.Contains(t, output, `"action": "create_server"`)
	require.Contains(t, api.skills, "refunds")
	assert.Equal(t, "Local refund guidance.", api.skills["refunds"].Description)
	require.FileExists(t, filepath.Join(root, ".launchdarkly", "production", "skills", "refunds.ref.yaml"))
}

// An explicit LaunchDarkly rule still blocks the create of a missing tool.
func TestLinkUpsertDoesNotCreateAToolThatALaunchDarklyRuleOwns(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Local","schema":{"type":"object"}}`), 0o644))
	api := &directAPI{
		tools:      map[string]versionedTool{},
		directions: map[string]syncdomain.SyncDirection{"tool:search": syncdomain.SyncDirectionServerCanonical},
		patterns:   map[string]string{"tool:search": "search"},
	}
	id := syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "search"}

	_, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopeTools,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "tool.json", Select: "$",
			Map: map[string]string{"description": "description", "schema": "schema"}, Upsert: true,
		},
		Yes: true,
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "server-canonical resource does not exist in LaunchDarkly")
	assert.Empty(t, api.tools, "the link does not create the tool")
	assert.NoFileExists(t, filepath.Join(root, ".launchdarkly", "production", "tools", "search.ref.yaml"))
}

func TestPromptDescriptorTopLevelToolSyncsEndToEnd(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local instructions.\n"), 0o644))
	writeLocalFile(t, root, "configs/support/default.ref.yaml",
		"# keep\nformatVersion: 1\nfile: prompt.md\nformat: markdown\n"+
			"tools:\n  - key: search\n")
	writeLocalFile(t, root, "tools/search.json",
		`{"formatVersion":1,"key":"search","schema":{"type":"object"},`+
			`"customParameters":{"timeout":5}}`+"\n")
	server := variation("Server name")
	server.Instructions = "Local instructions."
	api := &directAPI{
		variation: &server,
		tools: map[string]versionedTool{
			"search": {
				Tool: syncdomain.Tool{
					Key: "search", Schema: map[string]any{"type": "object"},
					CustomParameters: map[string]any{"timeout": float64(5)},
				},
				Version: 3,
			},
		},
	}

	_, _, err := runPrompt(t, root, api, "--yes", "--conflict", "local")

	require.NoError(t, err)
	require.NotNil(t, api.variation)
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 3}}, api.variation.Tools)
	descriptor, err := os.ReadFile(filepath.Join(
		root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml",
	))
	require.NoError(t, err)
	assert.Contains(t, string(descriptor), "# keep\n")
	assert.NotContains(t, string(descriptor), "version:")
}

// A variation that was a managed file has a lock entry with the fingerprint
// of that file. A link of the same variation to a source plans a first sync,
// because that fingerprint says nothing about the source projection.
func TestLinkOverAManagedBaselinePlansAFirstSync(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeManifest(t, root, baseline)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Help"), 0o644))
	server := baseline
	api := &directAPI{variation: &server}
	id := syncdomain.VariationID("production", "support", "default")

	stdout, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope:  syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{ID: id, File: "prompt.md"},
		Yes:    true,
	})

	require.NoError(t, err, "equal sides are adopted instead of reported as a conflict")
	for _, row := range planRows(t, stdout) {
		assert.NotContains(t, row, "conflict", "the managed-file fingerprint is not a baseline for the source")
	}
	assert.Equal(t, "Help", api.variation.Instructions)
}

// The link note goes to the error output, so the JSON result stays one
// document.
func TestSourceLinkKeepsJSONOutputValid(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local prompt.\n"), 0o644))
	server := variation("Server")
	server.Instructions = "Local prompt."
	api := &directAPI{variation: &server}
	id := syncdomain.VariationID("production", "support", "default")

	stdout, notes, err := runScoped(t, root, api, syncprompt.Options{
		Scope:  syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{ID: id, File: "prompt.md"},
		Yes:    true,
	})

	require.NoError(t, err)
	assert.True(t, json.Valid([]byte(stdout)), "the standard output is one JSON document: %q", stdout)
	assert.Contains(t, notes, "Linked ")
}

func TestCompletionSourcePullsOneSystemMessage(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local prompt.\n"), 0o644))
	server := syncdomain.Variation{
		Mode: syncdomain.VariationModeCompletion, Key: "default", Name: "Default",
		Messages: []syncdomain.Message{{Role: syncdomain.RoleSystem, Content: "Server prompt."}},
	}
	api := &directAPI{
		variation: pointer(server), configMode: syncdomain.VariationModeCompletion,
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionServerCanonical,
		},
		patterns: map[string]string{"variation:support/default": "support/default"},
	}
	id := syncdomain.VariationID("production", "support", "default")

	_, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "prompt.md",
		},
		Yes: true,
	})

	require.NoError(t, err)
	content, err := os.ReadFile(filepath.Join(root, "prompt.md"))
	require.NoError(t, err)
	assert.Equal(t, "Server prompt.\n", string(content))
}

func TestCompletionMessageListPullsAndPushesLiteralContent(t *testing.T) {
	root := initRepository(t)
	source := `from agents import Agent
completion = Agent(
    name="Completion",
    messages=[
        {"role": "system", "content": "Local system."},
        {"role": "user", "content": "Local user."},
    ],
    model="gpt-5",
)
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "messages.py"), []byte(source), 0o644))
	server := syncdomain.Variation{
		Mode: syncdomain.VariationModeCompletion, Key: "default", Name: "Default",
		Messages: []syncdomain.Message{
			{Role: syncdomain.RoleSystem, Content: "Server system."},
			{Role: syncdomain.RoleUser, Content: "Server user."},
		},
	}
	api := &directAPI{
		variation: pointer(server), configMode: syncdomain.VariationModeCompletion,
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionServerCanonical,
		},
		patterns: map[string]string{"variation:support/default": "support/default"},
	}
	id := syncdomain.VariationID("production", "support", "default")
	action := syncprompt.SourceLinkAction{
		ID: id, File: "messages.py", Select: `agents[id="completion"]`,
		Map: map[string]string{"messages": "messages"},
	}

	_, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts, Action: action, Yes: true,
	})
	require.NoError(t, err)
	content, err := os.ReadFile(filepath.Join(root, "messages.py"))
	require.NoError(t, err)
	assert.Contains(t, string(content), `"content": "Server system."`)
	assert.Contains(t, string(content), `"content": "Server user."`)

	updated := strings.Replace(string(content), "Server user.", "Repository user.", 1)
	require.NoError(t, os.WriteFile(filepath.Join(root, "messages.py"), []byte(updated), 0o644))
	api.directions["variation:support/default"] = syncdomain.SyncDirectionCodeCanonical
	_, _, err = runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SyncAction{
			Filter: syncdomain.Filter{Project: "production", ConfigKey: "support", Keys: []string{"default"}},
		},
		Yes: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "Repository user.", api.variation.Messages[1].Content)
}

func TestStandaloneSkillSourceLinkPullsLaunchDarklyContent(t *testing.T) {
	root := initRepository(t)
	sourcePath := filepath.Join(root, ".agents", "skills", "refunds", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(sourcePath), 0o755))
	require.NoError(t, os.WriteFile(sourcePath, []byte(`---
name: refunds
description: Local refund guidance.
license: Apache-2.0
---

# Refunds

Use the local policy.
`), 0o644))
	api := &directAPI{
		skills: map[string]versionedSkill{"refunds": {
			Skill: syncdomain.Skill{
				Key: "refunds", Name: "Refunds", Description: "Server refund guidance.",
				Markdown: "# Refunds\n\nUse the server policy.\n",
			},
			Version: 2,
		}},
		directions: map[string]syncdomain.SyncDirection{
			"skill:refunds": syncdomain.SyncDirectionServerCanonical,
		},
	}
	id := syncdomain.ResourceID{Kind: syncdomain.KindSkill, ProjectKey: "production", LookupKey: "refunds"}

	output, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopeSkills,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: ".agents/skills/refunds/SKILL.md",
		},
		Yes: true, ConflictPolicy: syncprompt.ConflictPolicy{Default: syncprompt.ConflictUseLaunchDarkly},
	})

	require.NoError(t, err)
	assert.Contains(t, output, `"action": "update_local"`)
	content, err := os.ReadFile(sourcePath)
	require.NoError(t, err)
	assert.Contains(t, string(content), "description: Server refund guidance.")
	assert.Contains(t, string(content), "Use the server policy.")
	assert.Contains(t, string(content), "license: Apache-2.0")
	require.FileExists(t, filepath.Join(root, ".launchdarkly", "production", "skills", "refunds.ref.yaml"))
}

func TestStandaloneToolSourceLinkPushesMappedFields(t *testing.T) {
	root := initRepository(t)
	source := []byte(`import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
const server = new McpServer({ name: "orders", version: "1" });
server.registerTool("lookup", {
  description: "Look up an order.",
  inputSchema: { type: "object" },
}, handler);
`)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tools.ts"), source, 0o644))
	api := &directAPI{
		tools: map[string]versionedTool{"lookup": {
			Tool:    syncdomain.Tool{Key: "lookup", Description: pointer("Old description."), Schema: map[string]any{"type": "string"}},
			Version: 1,
		}},
		directions: map[string]syncdomain.SyncDirection{
			"tool:lookup": syncdomain.SyncDirectionCodeCanonical,
		},
	}
	id := syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "lookup"}

	output, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopeTools,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "tools.ts", Select: `tools[id="lookup"]`,
			Map: map[string]string{"description": "description", "schema": "inputSchema"},
		},
		Yes: true, ConflictPolicy: syncprompt.ConflictPolicy{Default: syncprompt.ConflictUseLocal},
	})

	require.NoError(t, err)
	assert.Contains(t, output, `"action": "update_server"`)
	assert.Equal(t, "Look up an order.", *api.tools["lookup"].Description)
	assert.Equal(t, "object", api.tools["lookup"].Schema["type"])
	actual, err := os.ReadFile(filepath.Join(root, "tools.ts"))
	require.NoError(t, err)
	assert.Equal(t, source, actual)
	require.FileExists(t, filepath.Join(root, ".launchdarkly", "production", "tools", "lookup.ref.yaml"))
}

func TestSourceLinkWithoutConfirmationWritesNothing(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Server instructions.\n"), 0o644))
	server := variation("Default")
	server.Instructions = "Server instructions."
	api := &directAPI{
		variation: &server,
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionBoth,
		},
	}
	id := syncdomain.VariationID("production", "support", "default")

	_, notes, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "prompt.md",
		},
	})

	require.ErrorContains(t, err, "rerun with --yes")
	assert.Contains(t, notes, "Proposed descriptor .launchdarkly/production/configs/support/default.ref.yaml:")
	assert.Contains(t, notes, "format: markdown")
	require.NoFileExists(t, filepath.Join(
		root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml",
	))
}

func TestStructuredSourceLinksPushAndPull(t *testing.T) {
	tests := []struct {
		name         string
		scope        syncdomain.Scope
		id           syncdomain.ResourceID
		file         string
		selectPath   string
		fieldMap     map[string]string
		source       string
		api          *directAPI
		changeServer func(*directAPI)
		wantPush     func(*testing.T, *directAPI)
		wantPull     string
	}{
		{
			name: "JSON tool", scope: syncdomain.ScopeTools,
			id:   syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "lookup"},
			file: "tools.json", selectPath: `tools[1]`,
			fieldMap: map[string]string{"description": "description", "schema": "inputSchema"},
			source:   `{"tools":[{"name":"keep","description":"Keep","inputSchema":{"type":"null"}},{"name":"lookup","description":"Local lookup","inputSchema":{"type":"object"}}]}` + "\n",
			api: &directAPI{
				tools: map[string]versionedTool{"lookup": {
					Tool:    syncdomain.Tool{Key: "lookup", Description: pointer("Server lookup"), Schema: map[string]any{"type": "string"}},
					Version: 1,
				}},
				directions: map[string]syncdomain.SyncDirection{"tool:lookup": syncdomain.SyncDirectionCodeCanonical},
			},
			changeServer: func(api *directAPI) {
				tool := api.tools["lookup"]
				tool.Description = pointer("Pulled lookup")
				api.tools["lookup"] = tool
				api.directions["tool:lookup"] = syncdomain.SyncDirectionServerCanonical
			},
			wantPush: func(t *testing.T, api *directAPI) {
				assert.Equal(t, "Local lookup", *api.tools["lookup"].Description)
				assert.Equal(t, "object", api.tools["lookup"].Schema["type"])
			},
			wantPull: `"description":"Pulled lookup"`,
		},
		{
			name: "YAML variation", scope: syncdomain.ScopePrompts,
			id:   syncdomain.VariationID("production", "support", "default"),
			file: "agents.yaml", selectPath: `agents[1]`,
			fieldMap: map[string]string{"prompt": "prompt", "model": "model"},
			source:   "agents:\n  - {name: keep, prompt: Keep, model: old}\n  - name: support\n    prompt: Local YAML prompt\n    model: gpt-5\n",
			api: &directAPI{
				variation: pointer(variation("Server")),
				directions: map[string]syncdomain.SyncDirection{
					"variation:support/default": syncdomain.SyncDirectionCodeCanonical,
				},
			},
			changeServer: func(api *directAPI) {
				api.variation.Instructions = "Pulled YAML prompt"
				api.directions["variation:support/default"] = syncdomain.SyncDirectionServerCanonical
				api.patterns = map[string]string{"variation:support/default": "support/default"}
			},
			wantPush: func(t *testing.T, api *directAPI) {
				assert.Equal(t, "Local YAML prompt", api.variation.Instructions)
				assert.Equal(t, "gpt-5", api.variation.Model["modelName"])
			},
			wantPull: "prompt: Pulled YAML prompt",
		},
		{
			name: "TOML variation", scope: syncdomain.ScopePrompts,
			id:   syncdomain.VariationID("production", "support", "default"),
			file: "agents.toml", selectPath: "agents[1]",
			fieldMap: map[string]string{"prompt": "prompt", "model": "model"},
			source:   "agents = [{ name = \"keep\", prompt = \"Keep\", model = \"old\" }, { name = \"support\", prompt = \"Local TOML prompt\", model = \"gpt-5\" }]\n",
			api: &directAPI{
				variation: pointer(variation("Server")),
				directions: map[string]syncdomain.SyncDirection{
					"variation:support/default": syncdomain.SyncDirectionCodeCanonical,
				},
			},
			changeServer: func(api *directAPI) {
				api.variation.Instructions = "Pulled TOML prompt"
				api.directions["variation:support/default"] = syncdomain.SyncDirectionServerCanonical
				api.patterns = map[string]string{"variation:support/default": "support/default"}
			},
			wantPush: func(t *testing.T, api *directAPI) {
				assert.Equal(t, "Local TOML prompt", api.variation.Instructions)
				assert.Equal(t, "gpt-5", api.variation.Model["modelName"])
			},
			wantPull: `prompt = "Pulled TOML prompt"`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := initRepository(t)
			require.NoError(t, os.WriteFile(filepath.Join(root, test.file), []byte(test.source), 0o644))
			_, _, err := runScoped(t, root, test.api, syncprompt.Options{
				Scope: test.scope,
				Action: syncprompt.SourceLinkAction{
					ID: test.id, File: test.file,
					Select: test.selectPath, Map: test.fieldMap,
				},
				Yes: true,
			})
			require.NoError(t, err)
			test.wantPush(t, test.api)
			lock, err := os.ReadFile(filepath.Join(root, ".launchdarkly", "sync.lock"))
			require.NoError(t, err)
			assert.Contains(t, string(lock), "formatVersion: 1")
			assert.Contains(t, string(lock), "indexedSelections:")

			test.changeServer(test.api)
			filter := syncdomain.Filter{Project: "production", Keys: []string{test.id.LookupKey}}
			if test.id.Kind == syncdomain.KindVariation {
				filter.ConfigKey, filter.Keys[0], _ = test.id.VariationKeys()
			}
			_, _, err = runScoped(t, root, test.api, syncprompt.Options{
				Scope: test.scope, Action: syncprompt.SyncAction{Filter: filter}, Yes: true,
			})
			require.NoError(t, err)
			content, err := os.ReadFile(filepath.Join(root, test.file))
			require.NoError(t, err)
			assert.Contains(t, string(content), test.wantPull)
			assert.Contains(t, string(content), "Keep")

			_, _, err = runScoped(t, root, test.api, syncprompt.Options{
				Scope: test.scope, Action: syncprompt.SyncAction{Filter: filter}, Yes: true,
			})
			require.NoError(t, err)
		})
	}
}

func TestIndexedSourceReorderBlocksSyncWithoutWrites(t *testing.T) {
	root := initRepository(t)
	sourcePath := filepath.Join(root, "tools.json")
	original := `{"tools":[{"name":"keep","description":"Keep","inputSchema":{"type":"null"}},{"name":"lookup","description":"Local lookup","inputSchema":{"type":"object"}}]}` + "\n"
	require.NoError(t, os.WriteFile(sourcePath, []byte(original), 0o644))
	api := &directAPI{
		tools: map[string]versionedTool{"lookup": {
			Tool: syncdomain.Tool{
				Key: "lookup", Description: pointer("Server lookup"), Schema: map[string]any{"type": "string"},
			},
			Version: 1,
		}},
		directions: map[string]syncdomain.SyncDirection{
			"tool:lookup": syncdomain.SyncDirectionCodeCanonical,
		},
	}
	id := syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "lookup"}
	_, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopeTools,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "tools.json", Select: "tools[1]",
			Map: map[string]string{"description": "description", "schema": "inputSchema"},
		},
		Yes: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "Local lookup", *api.tools["lookup"].Description)

	reordered := `{"tools":[{"name":"lookup","description":"Different item","inputSchema":{"type":"boolean"}},{"name":"keep","description":"Keep","inputSchema":{"type":"null"}}]}` + "\n"
	require.NoError(t, os.WriteFile(sourcePath, []byte(reordered), 0o644))
	_, _, err = runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopeTools,
		Action: syncprompt.SyncAction{Filter: syncdomain.Filter{
			Project: "production", Keys: []string{"lookup"},
		}},
		Yes: true,
	})

	problem, ok := syncdomain.ProblemFrom(err)
	require.True(t, ok)
	assert.Equal(t, syncdomain.ErrorIndexedSelectionChanged, problem.Code)
	assert.Equal(t, "Local lookup", *api.tools["lookup"].Description)
	content, readErr := os.ReadFile(sourcePath)
	require.NoError(t, readErr)
	assert.Equal(t, reordered, string(content))
}

func TestReadOnlyMappedFieldBlocksCompleteLink(t *testing.T) {
	root := initRepository(t)
	source := `import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
const server = new McpServer({ name: "orders", version: "1" });
server.registerTool("lookup", {
  description: "Local description",
  inputSchema: makeSchema(),
}, handler);
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "tools.ts"), []byte(source), 0o644))
	api := &directAPI{
		tools: map[string]versionedTool{"lookup": {
			Tool: syncdomain.Tool{
				Key: "lookup", Description: pointer("Server description"),
				Schema: map[string]any{"type": "object"},
			},
			Version: 1,
		}},
		directions: map[string]syncdomain.SyncDirection{
			"tool:lookup": syncdomain.SyncDirectionCodeCanonical,
		},
	}
	id := syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "lookup"}
	action := syncprompt.SourceLinkAction{
		ID: id, File: "tools.ts", Select: `tools[id="lookup"]`,
		Map: map[string]string{"description": "description", "schema": "inputSchema"},
	}

	_, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopeTools, Action: action, Yes: true,
	})
	problem, ok := syncdomain.ProblemFrom(err)
	require.True(t, ok)
	assert.Equal(t, syncdomain.ErrorFieldReadOnly, problem.Code)
	assert.Contains(t, problem.Message, `field "schema"`)
	assert.Equal(t, "Server description", *api.tools["lookup"].Description)
	assert.Equal(t, "object", api.tools["lookup"].Schema["type"])
	content, err := os.ReadFile(filepath.Join(root, "tools.ts"))
	require.NoError(t, err)
	assert.Contains(t, string(content), `description: "Local description"`)
	assert.Contains(t, string(content), "inputSchema: makeSchema()")
	require.NoFileExists(t, filepath.Join(root, ".launchdarkly", "production", "tools", "lookup.ref.yaml"))
}

func TestMarkdownProviderProfilesPullAndPreserveMetadata(t *testing.T) {
	tests := []struct {
		name, source, metadata string
	}{
		{name: "Cursor", source: "---\nglobs: \"src/**/*.ts\"\nalwaysApply: false\n---\n\nLocal\n", metadata: "alwaysApply: false"},
		{name: "Copilot", source: "---\napplyTo: \"src/**/*.ts\"\n---\n\nLocal\n", metadata: "applyTo: \"src/**/*.ts\""},
		{name: "Claude", source: "---\nname: support\nmodel: sonnet\n---\n\nLocal\n", metadata: "model: sonnet"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := initRepository(t)
			require.NoError(t, os.WriteFile(filepath.Join(root, "instructions.md"), []byte(test.source), 0o644))
			server := variation("Server")
			server.Instructions = "Pulled profile instructions."
			api := &directAPI{
				variation: &server,
				directions: map[string]syncdomain.SyncDirection{
					"variation:support/default": syncdomain.SyncDirectionServerCanonical,
				},
				patterns: map[string]string{"variation:support/default": "support/default"},
			}
			id := syncdomain.VariationID("production", "support", "default")

			_, _, err := runScoped(t, root, api, syncprompt.Options{
				Scope: syncdomain.ScopePrompts,
				Action: syncprompt.SourceLinkAction{
					ID: id, File: "instructions.md",
				},
				Yes: true,
			})

			require.NoError(t, err)
			content, err := os.ReadFile(filepath.Join(root, "instructions.md"))
			require.NoError(t, err)
			assert.Contains(t, string(content), test.metadata)
			assert.Contains(t, string(content), "Pulled profile instructions.")
		})
	}
}

// runScoped runs options through Runner.Run without a terminal, and returns
// the JSON output and the notes. A question fails the run.
func runScoped(t *testing.T, root string, api *directAPI, options syncprompt.Options) (string, string, error) {
	t.Helper()
	options.NoInput, options.Input = true, failingReader{}
	return runWith(t, root, api, syncprompt.NewRunner(api), options)
}

// runWith runs options through runner with JSON output, and returns the
// output and the notes.
func runWith(t *testing.T, root string, api *directAPI, runner syncprompt.Runner, options syncprompt.Options) (string, string, error) {
	t.Helper()
	if manifestsByRoot[root] == nil {
		manifestsByRoot[root] = &syncapi.SyncManifest{Source: "git:example/repo", Items: []syncapi.SyncManifestResource{}}
	}
	api.manifest = manifestsByRoot[root]
	var output, notes bytes.Buffer
	options.WorkingDirectory, options.AccessToken, options.BaseURI = root, "token", "https://example.test"
	options.OutputKind, options.Output, options.ErrorOutput = "json", &output, &notes
	err := runner.Run(options)
	return output.String(), notes.String(), err
}

// failingReader fails every read, so a test fails if the runner asks a
// question.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("unexpected read of input") }

// planRows returns "kind lookup-key action" for each row of a JSON plan.
func planRows(t *testing.T, plan string) []string {
	t.Helper()
	var output struct {
		Resources []struct {
			ResourceKind string `json:"resourceKind"`
			LookupKey    string `json:"lookupKey"`
			Action       string `json:"action"`
		} `json:"resources"`
	}
	require.NoError(t, json.Unmarshal([]byte(plan), &output))
	rows := make([]string, 0, len(output.Resources))
	for _, resource := range output.Resources {
		rows = append(rows, resource.ResourceKind+" "+resource.LookupKey+" "+resource.Action)
	}
	return rows
}

func countRequests(requests []string, method, pathSuffix string) int {
	count := 0
	for _, request := range requests {
		if strings.HasPrefix(request, method+" ") && strings.HasSuffix(request, pathSuffix) {
			count++
		}
	}
	return count
}

func writeLocalFile(t *testing.T, root, projectPath, content string) {
	t.Helper()
	path := filepath.Join(root, syncdomain.RootDir, "production", filepath.FromSlash(projectPath))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func TestPromptRestoresTrackedMissingFileInsteadOfArchiving(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, false)
	api := &directAPI{variation: pointer(baseline)}

	// The first sync adopts the file that matches LaunchDarkly and writes the lock.
	_, _, err := runPrompt(t, root, api, "--yes")
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(root, syncdomain.RootDir, "sync.lock"))
	require.NoError(t, err)

	_, err = synclocal.NewStore(root).DeleteVariations([]synclocal.VariationDeletion{{
		ProjectKey: "production", ConfigKey: "support", VariationKey: "default",
	}})
	require.NoError(t, err)

	_, _, err = runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.NotEqual(t, "archived", api.variationState)
	resources, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, resources, 1)
	assert.Equal(t, baseline.Name, resources[0].Variation.Name)
	assert.NotEmpty(t, manifestsByRoot[root].Items)
}

// The remote manifest is shared by every branch. A working copy without a
// sync.lock file must not restore, archive, or record a variation that only
// another branch syncs.
func TestPromptWithoutSyncLockIgnoresVariationsOfOtherBranches(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, false)
	writeRemoteManifest(t, root, baseline)
	remote := manifestsByRoot[root]
	remote.Items = append(remote.Items, syncapi.SyncManifestResource{
		ResourceKind:      syncdomain.KindVariation,
		ResourceLookupKey: "billing/default",
		Fingerprint:       remote.Items[0].Fingerprint,
		Version:           1,
	})
	api := &directAPI{variation: pointer(baseline)}

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.False(t, slices.ContainsFunc(api.requests, func(request string) bool {
		return strings.Contains(request, "/billing")
	}), "sync read a variation that this working copy never synced")
	_, statErr := os.Stat(filepath.Join(root, syncdomain.RootDir, "production", "configs", "billing"))
	assert.ErrorIs(t, statErr, os.ErrNotExist)
	assert.Len(t, manifestsByRoot[root].Items, 2)
	lock, err := os.ReadFile(filepath.Join(root, syncdomain.RootDir, "sync.lock"))
	require.NoError(t, err)
	assert.Contains(t, string(lock), "key: support/default")
	assert.NotContains(t, string(lock), "billing")
}

func TestPromptPropagatesTrackedServerDeletion(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, false)
	writeManifest(t, root, baseline)
	api := &directAPI{}

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	resources, err := synclocal.Compile(os.DirFS(root))
	if errors.Is(err, synclocal.ErrNoDirectory) {
		resources = nil
		err = nil
	}
	require.NoError(t, err)
	assert.Empty(t, resources)
	assert.Empty(t, manifestsByRoot[root].Items)
}

func TestPromptRejectsDivergentChangesWithoutMutation(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, variation("Local"), true)
	writeManifest(t, root, baseline)
	api := &directAPI{variation: pointer(variation("Server"))}

	_, _, err := runPrompt(t, root, api, "--yes")

	require.ErrorContains(t, err, "requires --conflict or --resolve")
	requireOnlyReads(t, api.requests)
}

func TestPromptRevalidatesBeforeWriting(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, variation("Local"), true)
	writeManifest(t, root, baseline)
	api := &changingReadAPI{directAPI: directAPI{variation: pointer(baseline)}}

	_, _, err := runPrompt(t, root, api, "--yes")

	require.ErrorContains(t, err, "sync state changed after review")
	requireOnlyReads(t, api.requests)
}

func TestPromptAcceptsConfirmedWriteAfterAmbiguousError(t *testing.T) {
	root := initRepository(t)
	baseline, local := variation("Baseline"), variation("Local")
	writeVariation(t, root, local, true)
	writeManifest(t, root, baseline)
	api := &ambiguousWriteAPI{directAPI: directAPI{variation: pointer(baseline)}}

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.Equal(t, local.Name, api.variation.Name)
	assertManifestFingerprint(t, root, local)
}

type ambiguousWriteAPI struct {
	directAPI
}

// MakeRequestWithHeaders answers as the MakeRequest of this fake does, not
// as the embedded one does.
func (api *ambiguousWriteAPI) MakeRequestWithHeaders(
	accessToken string,
	method string,
	path string,
	contentType string,
	query url.Values,
	body []byte,
	isBeta bool,
	headers http.Header,
) ([]byte, error) {
	api.syncSources = append(api.syncSources, headers.Get(syncapi.SyncSourceHeader))
	return api.MakeRequest(accessToken, method, path, contentType, query, body, isBeta)
}

func (api *ambiguousWriteAPI) MakeRequest(
	accessToken string,
	method string,
	path string,
	contentType string,
	query url.Values,
	body []byte,
	beta bool,
) ([]byte, error) {
	response, err := api.directAPI.MakeRequest(accessToken, method, path, contentType, query, body, beta)
	// The ambiguity is about the write of the variation, not about the claim
	// of its ownership.
	if err == nil && (method == "POST" || method == "PATCH") && !strings.HasSuffix(path, "/configs/sync/settings") {
		return nil, fmt.Errorf("connection closed after write")
	}
	return response, err
}

type changingReadAPI struct {
	directAPI
	reads int
}

// MakeRequestWithHeaders answers as the MakeRequest of this fake does, not
// as the embedded one does.
func (api *changingReadAPI) MakeRequestWithHeaders(
	accessToken string,
	method string,
	path string,
	contentType string,
	query url.Values,
	body []byte,
	isBeta bool,
	headers http.Header,
) ([]byte, error) {
	api.syncSources = append(api.syncSources, headers.Get(syncapi.SyncSourceHeader))
	return api.MakeRequest(accessToken, method, path, contentType, query, body, isBeta)
}

func (api *changingReadAPI) MakeRequest(
	accessToken string,
	method string,
	path string,
	contentType string,
	query url.Values,
	body []byte,
	beta bool,
) ([]byte, error) {
	if method == "GET" && !strings.Contains(path, "/configs/sync/manifests") &&
		!strings.Contains(path, "/configs/sync/settings") {
		api.reads++
		if api.reads == 2 {
			api.variation = pointer(variation("Concurrent"))
		}
	}
	return api.directAPI.MakeRequest(accessToken, method, path, contentType, query, body, beta)
}

func TestPromptRecordsPartialSuccessAndConvergesOnNextRun(t *testing.T) {
	root := initRepository(t)
	firstBaseline, secondBaseline := variationWithKey("first", "First baseline"), variationWithKey("second", "Second baseline")
	firstLocal, secondLocal := variationWithKey("first", "First local"), variationWithKey("second", "Second local")
	_, err := synclocal.NewStore(root).Add([]synclocal.VariationFile{
		{ProjectKey: "production", ConfigKey: "support", Upsert: true, Variation: firstLocal},
		{ProjectKey: "production", ConfigKey: "support", Upsert: true, Variation: secondLocal},
	})
	require.NoError(t, err)
	writeManifestResources(t, root, firstBaseline, secondBaseline)
	api := &multiDirectAPI{
		variations: map[string]syncdomain.Variation{"first": firstBaseline, "second": secondBaseline},
		failKey:    "second",
	}

	stdout, _, err := runPrompt(t, root, api, "--yes", "--output", "json")

	require.ErrorContains(t, err, "second")
	assert.Contains(t, stdout, `"status": "succeeded"`)
	assert.Contains(t, stdout, `"status": "failed"`)
	manifest := manifestsByRoot[root]
	require.Len(t, manifest.Items, 2)
	assert.Equal(t, fingerprint(t, firstLocal), manifest.Items[0].Fingerprint)
	assert.Equal(t, fingerprint(t, secondBaseline), manifest.Items[1].Fingerprint)

	api.failKey = ""
	_, _, err = runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assertManifestFingerprints(t, root, firstLocal, secondLocal)
}

type multiDirectAPI struct {
	variations map[string]syncdomain.Variation
	failKey    string
	manifest   *syncapi.SyncManifest
	requests   []string
}

func (api *multiDirectAPI) MakeRequest(
	_ string,
	method string,
	path string,
	_ string,
	query url.Values,
	body []byte,
	_ bool,
) ([]byte, error) {
	api.requests = append(api.requests, method+" "+path)
	if strings.HasSuffix(path, "/configs/sync/manifests") {
		return handleManifestRequest(api.manifest, method, query, body)
	}
	if strings.HasSuffix(path, "/configs/sync/settings") {
		// No resource matches a rule, and a claim succeeds.
		if method != http.MethodGet {
			return nil, nil
		}
		items := make([]map[string]any, 0, len(query["resources"]))
		for _, resource := range query["resources"] {
			kind, lookupKey, _ := strings.Cut(resource, ":")
			items = append(items, map[string]any{
				"resourceKind": kind, "resourceLookupKey": lookupKey, "direction": syncdomain.SyncDirectionBoth,
			})
		}
		return json.Marshal(map[string]any{"items": items})
	}
	if method == "GET" {
		variations := make([]syncdomain.Variation, 0, len(api.variations))
		for _, variation := range api.variations {
			variations = append(variations, variation)
		}
		return json.Marshal(map[string]any{
			"key": "support", "name": "Support", "mode": "agent", "variations": variations,
		})
	}

	key := path[strings.LastIndex(path, "/")+1:]
	if key == api.failKey {
		return nil, fmt.Errorf("write failed for %s", key)
	}
	switch method {
	case "PATCH":
		var update struct {
			Name               string         `json:"name"`
			Instructions       string         `json:"instructions"`
			ModelConfigKey     string         `json:"modelConfigKey"`
			ModelConfigVersion int            `json:"modelConfigVersion"`
			Model              map[string]any `json:"model"`
		}
		if err := json.Unmarshal(body, &update); err != nil {
			return nil, err
		}
		api.variations[key] = syncdomain.Variation{
			Mode: syncdomain.VariationModeAgent, Key: key, Name: update.Name,
			Instructions: update.Instructions, ModelConfigKey: update.ModelConfigKey,
			ModelConfigVersion: update.ModelConfigVersion, Model: update.Model,
		}
	}
	return []byte(`{}`), nil
}

func (*multiDirectAPI) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

var manifestsByRoot = map[string]*syncapi.SyncManifest{}

func runPrompt(t *testing.T, root string, client resources.Client, arguments ...string) (string, string, error) {
	t.Helper()
	t.Chdir(root)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	manifest := manifestsByRoot[root]
	if manifest == nil {
		manifest = &syncapi.SyncManifest{Source: "git:example/repo", Items: []syncapi.SyncManifestResource{}}
		manifestsByRoot[root] = manifest
	}
	switch api := client.(type) {
	case *directAPI:
		api.manifest = manifest
	case *multiDirectAPI:
		api.manifest = manifest
	case *ambiguousWriteAPI:
		api.manifest = manifest
	case *changingReadAPI:
		api.manifest = manifest
	}
	args := []string{
		"sync", "prompts",
		"--access-token", "token",
		"--base-uri", "https://example.test",
	}
	args = append(args, arguments...)
	stdout, stderr, err := cmd.CallCmdCapturingStderr(
		t,
		cmd.APIClients{ResourcesClient: client},
		analytics.NoopClientFn{}.Tracker(),
		args,
	)
	return string(stdout), string(stderr), err
}

// isEmptyManifestPatch reports whether a manifest patch has no upserts and
// no deletions, as the access check before the first write sends it.
func isEmptyManifestPatch(body []byte) bool {
	var request struct {
		Upserts   []json.RawMessage `json:"upserts"`
		Deletions []json.RawMessage `json:"deletions"`
	}
	return json.Unmarshal(body, &request) == nil && len(request.Upserts) == 0 && len(request.Deletions) == 0
}

func handleManifestRequest(
	manifest *syncapi.SyncManifest,
	method string,
	query url.Values,
	body []byte,
) ([]byte, error) {
	if method == http.MethodGet {
		if manifest.Source == "" {
			manifest.Source = query.Get("source")
		}
		return json.Marshal(manifest)
	}

	var request struct {
		Source    string                         `json:"source"`
		Upserts   []syncapi.SyncManifestUpsert   `json:"upserts"`
		Deletions []syncapi.SyncManifestDeletion `json:"deletions"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		return nil, err
	}
	items := make(map[syncdomain.ResourceID]syncapi.SyncManifestResource, len(manifest.Items))
	for _, item := range manifest.Items {
		items[syncdomain.ResourceID{Kind: item.ResourceKind, LookupKey: item.ResourceLookupKey}] = item
	}
	for _, upsert := range request.Upserts {
		id := syncdomain.ResourceID{Kind: upsert.ResourceKind, LookupKey: upsert.ResourceLookupKey}
		version := 1
		if current, ok := items[id]; ok {
			if current.Version != upsert.Version {
				return nil, fmt.Errorf(`{"code":"conflict","statusCode":409}`)
			}
			version = current.Version + 1
		} else if upsert.Version != 0 {
			return nil, fmt.Errorf(`{"code":"conflict","statusCode":409}`)
		}
		items[id] = syncapi.SyncManifestResource{
			ResourceKind:      upsert.ResourceKind,
			ResourceLookupKey: upsert.ResourceLookupKey,
			Fingerprint:       upsert.Fingerprint,
			Version:           version,
		}
	}
	for _, deletion := range request.Deletions {
		id := syncdomain.ResourceID{Kind: deletion.ResourceKind, LookupKey: deletion.ResourceLookupKey}
		current, ok := items[id]
		if !ok || current.Version != deletion.Version {
			return nil, fmt.Errorf(`{"code":"conflict","statusCode":409}`)
		}
		delete(items, id)
	}

	manifest.Source = request.Source
	manifest.Items = manifest.Items[:0]
	for _, item := range items {
		manifest.Items = append(manifest.Items, item)
	}
	slices.SortFunc(manifest.Items, func(left, right syncapi.SyncManifestResource) int {
		return syncdomain.CompareResourceIDs(
			syncdomain.ResourceID{Kind: left.ResourceKind, LookupKey: left.ResourceLookupKey},
			syncdomain.ResourceID{Kind: right.ResourceKind, LookupKey: right.ResourceLookupKey},
		)
	})
	return json.Marshal(manifest)
}

// configGoneAPI answers each read of the config "support" with a 404, as
// LaunchDarkly does after the config is deleted, or when --project names a
// project that does not have it.
type configGoneAPI struct{ *directAPI }

func (api configGoneAPI) MakeRequest(
	token, method, path, contentType string, query url.Values, body []byte, isBeta bool,
) ([]byte, error) {
	if method == http.MethodGet && strings.HasSuffix(path, "/ai-configs/support") {
		return nil, lderrors.NewError(`{"code":"not_found","message":"AI config not found","statusCode":404}`)
	}
	return api.directAPI.MakeRequest(token, method, path, contentType, query, body, isBeta)
}

// MakeRequestWithHeaders answers as the MakeRequest of this fake does, not
// as the embedded one does.
func (api configGoneAPI) MakeRequestWithHeaders(
	token, method, path, contentType string, query url.Values, body []byte, isBeta bool, headers http.Header,
) ([]byte, error) {
	api.syncSources = append(api.syncSources, headers.Get(syncapi.SyncSourceHeader))
	return api.MakeRequest(token, method, path, contentType, query, body, isBeta)
}

// A tracked variation whose config answers 404 stops the sync, as a wrong
// --project does. The plan must not read the 404 as a variation that
// LaunchDarkly archived and delete the local file.
func TestPromptSyncWithYesDoesNotDeleteTrackedVariationWhenConfigIs404(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, false)
	writeManifest(t, root, baseline)
	api := configGoneAPI{&directAPI{variation: pointer(baseline), manifest: manifestsByRoot[root]}}

	stdout, _, err := runPrompt(t, root, api, "--yes")

	resources, compileErr := synclocal.Compile(os.DirFS(root))
	assert.NoError(t, compileErr, "the local variation file of a tracked, unchanged variation was deleted; stdout: %s", stdout)
	assert.Len(t, resources, 1)
	assert.Error(t, err, "a 404 for the config stops the sync")
	assert.NotEmpty(t, manifestsByRoot[root].Items, "the lock and the remote manifest keep the tracked variation")
}

func initRepository(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"remote", "add", "origin", "git@example:repo.git"},
	} {
		command := exec.Command("git", args...)
		command.Dir = root
		output, err := command.CombinedOutput()
		require.NoError(t, err, "%s", output)
	}
	return root
}

func writeVariation(t *testing.T, root string, value syncdomain.Variation, upsert bool) {
	t.Helper()
	_, err := synclocal.NewStore(root).Add([]synclocal.VariationFile{{
		ProjectKey: "production", ConfigKey: "support", Upsert: upsert, Variation: value,
	}})
	require.NoError(t, err)
}

func attachLocalTool(t *testing.T, root string, variation syncdomain.Variation, upsert bool) {
	t.Helper()
	variation.Tools = []syncdomain.AttachmentRef{{Key: "my-second-tool"}}
	_, err := synclocal.NewStore(root).ReplaceVariations([]synclocal.VariationReplacement{{
		ProjectKey: "production", ConfigKey: "support", Variation: variation,
	}})
	require.NoError(t, err)

	toolPath := filepath.Join(root, ".launchdarkly", "production", "tools", "my-second-tool.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(toolPath), 0o755))
	content := fmt.Sprintf(`{
  "formatVersion": 1,
  "upsert": %t,
  "key": "my-second-tool",
  "description": "This is a test",
  "schema": {"type": "object"}
}
`, upsert)
	require.NoError(t, os.WriteFile(toolPath, []byte(content), 0o644))
}

func writeManifest(t *testing.T, root string, value syncdomain.Variation) {
	t.Helper()
	writeManifestResources(t, root, value)
}

// writeManifestResources records values as the baseline of a working copy
// that synced them. It writes the sync.lock file and the remote manifest.
func writeManifestResources(t *testing.T, root string, values ...syncdomain.Variation) {
	t.Helper()
	manifest := writeRemoteManifest(t, root, values...)
	require.NoError(t, os.MkdirAll(filepath.Join(root, syncdomain.RootDir), 0o755))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), manifest))
}

// writeRemoteManifest writes only the remote manifest, as another working
// copy does when it syncs.
func writeRemoteManifest(t *testing.T, root string, values ...syncdomain.Variation) syncmanifest.Manifest {
	t.Helper()
	manifest := syncmanifest.New()
	for _, value := range values {
		require.NoError(t, manifest.SetAttachments("production", value.Attachments))
		manifest.SetFingerprint(syncdomain.ResourceID{
			Kind: syncdomain.KindVariation, ProjectKey: "production", LookupKey: "support/" + value.Key,
		}, fingerprint(t, value))
	}
	remote := &syncapi.SyncManifest{Source: "git:example/repo"}
	for _, resource := range manifest.Resources {
		remote.Items = append(remote.Items, syncapi.SyncManifestResource{
			ResourceKind:      resource.ResourceKind,
			ResourceLookupKey: resource.LookupKey,
			Fingerprint:       resource.Fingerprint,
			Version:           1,
		})
	}
	manifestsByRoot[root] = remote
	return manifest
}

func assertManifestFingerprint(t *testing.T, root string, value syncdomain.Variation) {
	assertManifestFingerprints(t, root, value)
}

func assertManifestFingerprints(t *testing.T, root string, values ...syncdomain.Variation) {
	t.Helper()
	manifest := manifestsByRoot[root]
	require.NotNil(t, manifest)
	variations := make(map[string]string)
	attachments := make(map[syncdomain.ResourceID]string)
	for _, resource := range manifest.Items {
		if resource.ResourceKind == syncdomain.KindVariation {
			variations[resource.ResourceLookupKey] = resource.Fingerprint
		} else {
			attachments[syncdomain.ResourceID{
				Kind:       resource.ResourceKind,
				ProjectKey: "production",
				LookupKey:  resource.ResourceLookupKey,
			}] = resource.Fingerprint
		}
	}
	require.Len(t, variations, len(values))
	expectedAttachments := make(map[syncdomain.ResourceID]string)
	var err error
	for _, value := range values {
		assert.Equal(t, fingerprint(t, value), variations["support/"+value.Key])
		for _, attachment := range value.Attachments {
			id := syncdomain.ResourceID{
				Kind: syncdomain.Kind(attachment.Kind), ProjectKey: "production", LookupKey: attachment.Key(),
			}
			expectedAttachments[id], err = syncdomain.FingerprintAttachment("production", attachment)
			require.NoError(t, err)
		}
	}
	assert.Equal(t, expectedAttachments, attachments)
}

func requireLocalModelConfigVersion(t *testing.T, root string, expected int) {
	t.Helper()
	resources, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, resources, 1)

	persisted := resources[0].Variation
	require.Equal(t, expected, persisted.ModelConfigVersion)
}

func requireOnlyReads(t *testing.T, requests []string) {
	t.Helper()
	require.NotEmpty(t, requests)
	for _, request := range requests {
		require.True(
			t,
			strings.HasPrefix(request, "GET ") ||
				(strings.HasPrefix(request, "PATCH ") && strings.HasSuffix(request, "/configs/sync/manifests")),
			request,
		)
	}
}

func fingerprint(t *testing.T, value syncdomain.Variation) string {
	t.Helper()
	result, err := syncdomain.FingerprintVariation("production", "support/"+value.Key, value)
	require.NoError(t, err)
	return result
}

func variation(name string) syncdomain.Variation {
	return variationWithKey("default", name)
}

func variationWithKey(key, name string) syncdomain.Variation {
	return syncdomain.Variation{
		Mode: syncdomain.VariationModeAgent, Key: key, Name: name, Instructions: "Help",
	}
}

func toolAttachment(tool syncdomain.Tool, version int) syncdomain.Attachment {
	return syncdomain.Attachment{Kind: syncdomain.AttachmentTool, Version: version, Tool: &tool}
}

func pointer[T any](value T) *T {
	return &value
}

// A server-canonical linked variation whose only difference is an older tool
// pin must repin LaunchDarkly once. Without the repin, every sync plans the
// same pull again.
func TestServerCanonicalSourcePullRepinsStaleToolVersions(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Help\n"), 0o644))
	writeLocalFile(t, root, "configs/support/default.ref.yaml",
		"formatVersion: 1\nfile: prompt.md\nformat: markdown\ntools:\n  - key: search\n")
	writeLocalFile(t, root, "tools/search.json",
		`{"formatVersion":1,"key":"search","schema":{"type":"object"}}`+"\n")
	server := variation("Server")
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	api := &directAPI{
		variation: &server,
		tools: map[string]versionedTool{"search": {
			Tool: syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}}, Version: 2,
		}},
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionServerCanonical,
		},
		patterns: map[string]string{"variation:support/default": "support/default"},
	}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"variation support/default update_local"}, planRows(t, stdout))

	_, _, err = runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 2}}, api.variation.Tools)
	stdout, _, err = runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"variation support/default in_sync"}, planRows(t, stdout), "the pins are current")
}

// A linked pull that repins its tools writes the pins onto the latest
// LaunchDarkly copy, so an edit to an unowned field after the review survives.
func TestLinkedPullRepinsOnTheLatestLaunchDarklyCopy(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Help\n"), 0o644))
	writeLocalFile(t, root, "configs/support/default.ref.yaml",
		"formatVersion: 1\nfile: prompt.md\nformat: markdown\ntools:\n  - key: search\n")
	writeLocalFile(t, root, "tools/search.json",
		`{"formatVersion":1,"key":"search","schema":{"type":"object"}}`+"\n")
	server := variation("Server")
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	api := &directAPI{
		variation: &server,
		tools: map[string]versionedTool{"search": {
			Tool: syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}}, Version: 2,
		}},
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionServerCanonical,
		},
		patterns: map[string]string{"variation:support/default": "support/default"},
	}
	onNthRead(api, "/ai-configs/support", 3, func() { api.variation.Name = "Renamed after review" })

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 2}}, api.variation.Tools, "the pins move")
	assert.Equal(t, "Renamed after review", api.variation.Name, "the unowned field keeps the LaunchDarkly edit")
}

// A linked pull records the pulled content in sync.lock before it moves the
// pins, so a pin update that fails leaves the lock and the files in step, and
// the next run sees a LaunchDarkly change, not a local edit.
func TestLinkedPullRecordsTheLockBeforeAFailedPinRefresh(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Help\n"), 0o644))
	writeLocalFile(t, root, "configs/support/default.ref.yaml",
		"formatVersion: 1\nfile: prompt.md\nformat: markdown\ntools:\n  - key: search\n")
	writeLocalFile(t, root, "tools/search.json",
		`{"formatVersion":1,"key":"search","schema":{"type":"object"}}`+"\n")
	server := variation("Server")
	server.Instructions = "Server text"
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	api := &directAPI{
		variation: &server,
		tools: map[string]versionedTool{"search": {
			Tool: syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}}, Version: 2,
		}},
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionServerCanonical,
		},
		patterns: map[string]string{"variation:support/default": "support/default"},
	}
	pulled := server.Instructions
	// The mapped field changes after the review, so the pin update stops.
	onNthRead(api, "/ai-configs/support", 3, func() { api.variation.Instructions = "Changed after review" })

	_, _, err := runPrompt(t, root, api, "--yes")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "changed in LaunchDarkly after review")
	content, err := os.ReadFile(filepath.Join(root, "prompt.md"))
	require.NoError(t, err)
	assert.Equal(t, pulled+"\n", string(content), "the pull wrote the file")
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 1}}, api.variation.Tools, "the pins stay")
	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"variation support/default update_local"}, planRows(t, stdout), "the lock holds the pull, so the later LaunchDarkly change is a pull, not a conflict")
}

// A link that only rebinds a resource that is in sync must still write the
// descriptor and record the new mapping in sync.lock. Otherwise the next sync
// raises the same stale-binding error that the link was meant to fix.
func TestRelinkOfAnInSyncResourceRecordsTheNewBinding(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), []byte(`from agents import Agent
support = Agent(name="support", instructions="Help")
`), 0o644))
	server := variation("Server")
	api := &directAPI{
		variation: &server,
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionBoth,
		},
	}
	id := syncdomain.VariationID("production", "support", "default")
	link := func(selectPath string) (string, error) {
		output, _, err := runScoped(t, root, api, syncprompt.Options{
			Scope: syncdomain.ScopePrompts,
			Action: syncprompt.SourceLinkAction{
				ID: id, File: "agents.py", Select: selectPath,
				Map: map[string]string{"prompt": "instructions"},
			},
			Yes: true,
		})
		return output, err
	}
	_, err := link(`agents[id="support"]`)
	require.NoError(t, err)

	// The second link changes only the selector, and the content stays in sync.
	_, err = link(`agents[0]`)
	require.NoError(t, err)

	descriptor, err := os.ReadFile(filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(descriptor), "select: agents[0]")
	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"variation support/default in_sync"}, planRows(t, stdout), "the lock has the new binding")
}

// A relink is the recovery for a descriptor whose mapping no longer compiles,
// so the current descriptor is not compiled before the proposal replaces it.
func TestRelinkReplacesADescriptorThatDoesNotCompile(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), []byte(`from agents import Agent
support = Agent(name="support", instructions="Help")
`), 0o644))
	server := variation("Server")
	api := &directAPI{
		variation: &server,
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionBoth,
		},
	}
	id := syncdomain.VariationID("production", "support", "default")
	link := func(selectPath string) error {
		_, _, err := runScoped(t, root, api, syncprompt.Options{
			Scope: syncdomain.ScopePrompts,
			Action: syncprompt.SourceLinkAction{
				ID: id, File: "agents.py", Select: selectPath,
				Map: map[string]string{"prompt": "instructions"},
			},
			Yes: true,
		})
		return err
	}
	require.NoError(t, link(`agents[id="support"]`))
	// The selector of the descriptor stops matching the source.
	writeLocalFile(t, root, "configs/support/default.ref.yaml",
		"formatVersion: 1\nfile: agents.py\nformat: python\nselect: 'agents[id=\"missing\"]'\nmap:\n  prompt: instructions\n")
	_, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.Error(t, err, "the broken descriptor fails a sync")

	require.NoError(t, link(`agents[0]`), "the relink does not compile the descriptor that it replaces")

	descriptor, err := os.ReadFile(filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(descriptor), "select: agents[0]")
	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"variation support/default in_sync"}, planRows(t, stdout))
}

// A variation push must not publish a linked tool against its LaunchDarkly
// sync setting. The tool gets a row of its own, so the setting decides.
func TestVariationPushRespectsTheSettingOfALinkedTool(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Local","schema":{"type":"object"}}`), 0o644))
	writeLocalFile(t, root, "tools/search.ref.yaml",
		"formatVersion: 1\nfile: tool.json\nformat: json\nselect: $\nmap:\n  description: description\n  schema: schema\n")
	local := variation("Local name")
	local.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	local.Attachments = []syncdomain.Attachment{{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{
		Key: "search", Description: pointer("Local"), Schema: map[string]any{"type": "object"},
	}}}
	writeVariation(t, root, local, true)
	serverTool := syncdomain.Tool{Key: "search", Description: pointer("Server"), Schema: map[string]any{"type": "object"}}
	server := variation("Server name")
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	server.Attachments = []syncdomain.Attachment{toolAttachment(serverTool, 1)}
	// The last sync left LaunchDarkly as it is now, so only the local side changed.
	writeManifest(t, root, server)
	linked, err := synclocal.CompileAttachments(root, func(syncdomain.ResourceID) bool { return true })
	require.NoError(t, err)
	require.Len(t, linked, 1)
	recorded, err := syncdomain.SyncedAttachment{
		ProjectKey: "production", Attachment: toolAttachment(serverTool, 1), Source: linked[0].Source,
	}.Fingerprint()
	require.NoError(t, err)
	lock := readLock(t, root)
	lock.SetFingerprint(linked[0].ID(), recorded)
	require.NoError(t, lock.SetSource(linked[0].ID(), linked[0].Source, "json/1", linked[0].IndexedSelections))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
	api := &directAPI{
		variation:  &server,
		tools:      map[string]versionedTool{"search": {Tool: serverTool, Version: 1}},
		directions: map[string]syncdomain.SyncDirection{"tool:search": syncdomain.SyncDirectionServerCanonical},
		patterns:   map[string]string{"tool:search": "search"},
	}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"tool search update_local", "variation support/default update_server"}, planRows(t, stdout))

	_, _, err = runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.Equal(t, "Server", *api.tools["search"].Description, "the server-canonical tool is not overwritten")
	assert.Equal(t, 1, api.tools["search"].Version)
	assert.Equal(t, "Local name", api.variation.Name, "the variation is pushed")
	data, err := os.ReadFile(filepath.Join(root, "tool.json"))
	require.NoError(t, err)
	assert.Contains(t, string(data), `"Server"`, "the linked source follows LaunchDarkly")
}

// A variation push publishes the tools that it uses. A linked tool that
// LaunchDarkly deleted gets its row with the detach problem, so the push does
// not recreate the tool from the repository copy.
func TestVariationPushDoesNotRecreateADeletedLinkedTool(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Local","schema":{"type":"object"}}`), 0o644))
	writeLocalFile(t, root, "tools/search.ref.yaml",
		"formatVersion: 1\nfile: tool.json\nformat: json\nselect: $\nmap:\n  description: description\n  schema: schema\n")
	local := variation("Local name")
	local.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	local.Attachments = []syncdomain.Attachment{{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{
		Key: "search", Description: pointer("Local"), Schema: map[string]any{"type": "object"},
	}}}
	writeVariation(t, root, local, true)
	// The last sync tracked the tool on its own, and the variation did not
	// use it yet. Since then, the repository added the tool to the variation
	// and LaunchDarkly deleted the tool.
	syncedTool := syncdomain.Tool{Key: "search", Description: pointer("Local"), Schema: map[string]any{"type": "object"}}
	server := variation("Server name")
	writeManifest(t, root, server)
	linked, err := synclocal.CompileAttachments(root, func(syncdomain.ResourceID) bool { return true })
	require.NoError(t, err)
	require.Len(t, linked, 1)
	recorded, err := syncdomain.SyncedAttachment{
		ProjectKey: "production", Attachment: toolAttachment(syncedTool, 1), Source: linked[0].Source,
	}.Fingerprint()
	require.NoError(t, err)
	lock := readLock(t, root)
	lock.SetFingerprint(linked[0].ID(), recorded)
	require.NoError(t, lock.SetSource(linked[0].ID(), linked[0].Source, "json/1", linked[0].IndexedSelections))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
	api := &directAPI{
		variation:  &server,
		tools:      map[string]versionedTool{},
		directions: map[string]syncdomain.SyncDirection{"tool:search": syncdomain.SyncDirectionBoth},
	}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")

	require.Error(t, err, "the deleted linked tool blocks the plan")
	assert.Equal(t, []string{"tool search error", "variation support/default update_server"}, planRows(t, stdout))
	assert.Contains(t, stdout, "linked resource no longer exists in LaunchDarkly")
	_, _, err = runPrompt(t, root, api, "--yes")
	require.Error(t, err)
	assert.Empty(t, api.tools, "the push does not recreate the tool")
	assert.Equal(t, "Server name", api.variation.Name, "the variation is not pushed")
}

// A variation push publishes the tools that it uses. A linked tool that
// LaunchDarkly does not have yet keeps its error row, which a descriptor
// cannot clear with upsert, so the push does not create the tool against its
// server-canonical setting.
func TestVariationPushDoesNotCreateAServerCanonicalLinkedTool(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Local","schema":{"type":"object"}}`), 0o644))
	writeLocalFile(t, root, "tools/search.ref.yaml",
		"formatVersion: 1\nfile: tool.json\nformat: json\nselect: $\nmap:\n  description: description\n  schema: schema\n")
	local := variation("Local name")
	local.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	local.Attachments = []syncdomain.Attachment{{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{
		Key: "search", Description: pointer("Local"), Schema: map[string]any{"type": "object"},
	}}}
	writeVariation(t, root, local, true)
	server := variation("Server name")
	writeManifest(t, root, server)
	api := &directAPI{
		variation:  &server,
		tools:      map[string]versionedTool{},
		directions: map[string]syncdomain.SyncDirection{"tool:search": syncdomain.SyncDirectionServerCanonical},
		patterns:   map[string]string{"tool:search": "search"},
	}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")

	require.Error(t, err, "the missing linked tool blocks the plan")
	assert.Equal(t, []string{"tool search error", "variation support/default update_server"}, planRows(t, stdout))
	assert.Contains(t, stdout, `tool \"search\" does not exist in LaunchDarkly. Run link again with --upsert to create it, or create it in LaunchDarkly and run sync again.`)
	_, _, err = runPrompt(t, root, api, "--yes")
	require.Error(t, err)
	assert.Empty(t, api.tools, "the push does not create the tool")
	assert.Equal(t, "Server name", api.variation.Name, "the variation is not pushed")
}

// A link whose apply synced the resource keeps its descriptor, even when a
// later step fails, because LaunchDarkly has the new content.
func TestLinkKeepsTheDescriptorWhenAStepAfterTheSyncFails(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), []byte("from agents import Agent\nsupport = Agent(instructions=\"Local text\")\n"), 0o644))
	server := variation("Server")
	api := &directAPI{
		variation:  &server,
		directions: map[string]syncdomain.SyncDirection{"variation:support/default": syncdomain.SyncDirectionBoth},
	}
	// The push of the variation succeeds, and the manifest write after it fails.
	api.onRequest = func(method, path string) {
		if method == http.MethodPatch && strings.Contains(path, "/variations/") {
			api.manifestWriteErr = errors.New("manifest write failed")
		}
	}
	id := syncdomain.VariationID("production", "support", "default")
	// Both sides have text, so the first sync is a conflict that the local
	// side wins, which pushes the linked text.
	resolution, err := syncprompt.ParseConflictResolution("local")
	require.NoError(t, err)

	_, _, err = runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "agents.py", Select: `agents[id="support"]`,
			Map: map[string]string{"prompt": "instructions"},
		},
		Yes: true, NoInput: true, ConflictPolicy: syncprompt.ConflictPolicy{Default: resolution},
	})

	require.Error(t, err, "the manifest write failed")
	assert.Equal(t, "Local text", api.variation.Instructions, "the push happened")
	descriptorPath := filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml")
	require.FileExists(t, descriptorPath, "the descriptor stays, because LaunchDarkly has the linked content")
}

// A link that writes its descriptor and then cannot finish puts the previous
// descriptor back, so the next sync does not see a binding that the lock
// never recorded.
func TestFailedLinkRestoresThePreviousDescriptor(t *testing.T) {
	root := initRepository(t)
	source := []byte("from agents import Agent\nsupport = Agent(instructions=\"Help\")\n")
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), source, 0o644))
	server := variation("Server")
	api := &directAPI{
		variation:  &server,
		directions: map[string]syncdomain.SyncDirection{"variation:support/default": syncdomain.SyncDirectionBoth},
	}
	id := syncdomain.VariationID("production", "support", "default")
	link := func() error {
		_, _, err := runScoped(t, root, api, syncprompt.Options{
			Scope: syncdomain.ScopePrompts,
			Action: syncprompt.SourceLinkAction{
				ID: id, File: "agents.py", Select: `agents[id="support"]`,
				Map: map[string]string{"prompt": "instructions"},
			},
			Yes: true,
		})
		return err
	}
	require.NoError(t, link())
	descriptorPath := filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml")
	previous, err := os.ReadFile(descriptorPath)
	require.NoError(t, err)

	// LaunchDarkly changes between the review and the apply, so the second
	// link cannot finish.
	api.onRequest = func(method, path string) {
		if method == http.MethodGet && strings.HasSuffix(path, "/ai-configs/support") && len(api.requests) > 8 {
			api.variation.Instructions = "Changed after review"
		}
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), []byte("from agents import Agent\nsupport = Agent(instructions=\"Help again\")\n"), 0o644))
	_, _, err = runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "agents.py", Select: `agents[0]`,
			Map: map[string]string{"prompt": "instructions"},
		},
		Yes: true,
	})
	require.Error(t, err)
	current, err := os.ReadFile(descriptorPath)
	require.NoError(t, err)
	assert.Equal(t, string(previous), string(current), "the previous descriptor is back")
}

// linkedVariationForPush links the variation to agents.py with a prompt map,
// records a baseline that matches LaunchDarkly, and changes the local text,
// so that the plan is a push of the mapped field.
func linkedVariationForPush(t *testing.T) (string, *directAPI) {
	t.Helper()
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), []byte("from agents import Agent\nsupport = Agent(instructions=\"Local text\")\n"), 0o644))
	writeLocalFile(t, root, "configs/support/default.ref.yaml",
		"formatVersion: 1\nfile: agents.py\nformat: python\nselect: 'agents[id=\"support\"]'\nmap:\n  prompt: instructions\n")
	compiled, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, compiled, 1)
	server := variation("Server name")
	server.Instructions = "Old text"
	writeManifestResources(t, root)
	lock := readLock(t, root)
	projection, err := syncdomain.ProjectVariation(server, *compiled[0].Source)
	require.NoError(t, err)
	recorded, err := syncdomain.FingerprintProjection(compiled[0].ID(), projection)
	require.NoError(t, err)
	lock.SetFingerprint(compiled[0].ID(), recorded)
	require.NoError(t, lock.SetSource(compiled[0].ID(), compiled[0].Source, "python/1", compiled[0].IndexedSelections))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
	api := &directAPI{
		variation:  &server,
		directions: map[string]syncdomain.SyncDirection{"variation:support/default": syncdomain.SyncDirectionBoth},
	}
	return root, api
}

// onNthRead runs change before the nth read of the path with the suffix. A
// push reads a resource for the plan, for the reload after the review, and
// for the merge in the apply, so the third read is the one after the review.
func onNthRead(api *directAPI, suffix string, n int, change func()) {
	reads := 0
	api.onRequest = func(method, path string) {
		if method == http.MethodGet && strings.HasSuffix(path, suffix) {
			reads++
			if reads == n {
				change()
			}
		}
	}
}

// A linked variation push merges its mapped fields onto the latest
// LaunchDarkly copy, so an edit to an unowned field after the review survives.
func TestLinkedVariationPushKeepsUnownedFieldsChangedAfterReview(t *testing.T) {
	root, api := linkedVariationForPush(t)
	onNthRead(api, "/ai-configs/support", 3, func() { api.variation.Name = "Renamed after review" })

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.Equal(t, "Local text", api.variation.Instructions, "the mapped field is pushed")
	assert.Equal(t, "Renamed after review", api.variation.Name, "the unowned field keeps the LaunchDarkly edit")
}

// A change to a mapped field after the review is not pushed over, because the
// plan never compared it.
func TestLinkedVariationPushStopsWhenMappedFieldsChangeAfterReview(t *testing.T) {
	root, api := linkedVariationForPush(t)
	onNthRead(api, "/ai-configs/support", 3, func() { api.variation.Instructions = "Changed after review" })

	_, _, err := runPrompt(t, root, api, "--yes")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "changed in LaunchDarkly after review")
	assert.Equal(t, "Changed after review", api.variation.Instructions, "the push does not write over the change")
}

// A linked tool push merges its mapped fields onto the latest LaunchDarkly
// copy. A change to a mapped field after the review is not pushed over,
// because the plan never compared it.
func TestLinkedToolPushStopsWhenMappedFieldsChangeAfterReview(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Local text","schema":{"type":"object"}}`), 0o644))
	writeLocalFile(t, root, "tools/search.ref.yaml",
		"formatVersion: 1\nfile: tool.json\nformat: json\nselect: $\nmap:\n  description: description\n  schema: schema\n")
	baseline := toolAttachment(syncdomain.Tool{Key: "search", Description: pointer("Old text"), Schema: map[string]any{"type": "object"}}, 1)
	writeManifestResources(t, root)
	trackAttachment(t, root, baseline)
	linked, err := synclocal.CompileAttachments(root, func(syncdomain.ResourceID) bool { return true })
	require.NoError(t, err)
	recorded, err := syncdomain.SyncedAttachment{ProjectKey: "production", Attachment: baseline, Source: linked[0].Source}.Fingerprint()
	require.NoError(t, err)
	lock := readLock(t, root)
	lock.SetFingerprint(linked[0].ID(), recorded)
	require.NoError(t, lock.SetSource(linked[0].ID(), linked[0].Source, "json/1", linked[0].IndexedSelections))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
	serverTool := syncdomain.Tool{Key: "search", Description: pointer("Old text"), Schema: map[string]any{"type": "object"}}
	api := &directAPI{
		tools:      map[string]versionedTool{"search": {Tool: serverTool, Version: 1}},
		directions: map[string]syncdomain.SyncDirection{"tool:search": syncdomain.SyncDirectionBoth},
	}
	onNthRead(api, "/ai-tools/search", 3, func() {
		tool := api.tools["search"]
		tool.Description = pointer("Changed after review")
		api.tools["search"] = tool
	})

	_, _, err = runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopeTools, Action: syncprompt.SyncAction{Filter: syncdomain.Filter{Project: "production"}},
		Yes: true, NoInput: true,
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "changed in LaunchDarkly after review")
	assert.Equal(t, "Changed after review", *api.tools["search"].Description, "the push does not write over the change")
}

// A prompts run with an in-sync variation does not rewrite the baseline of a
// linked tool that it did not sync, so a local edit to the tool stays a local
// change for the next tools run.
func TestInSyncPromptRunKeepsTheBaselineOfAnUnsyncedLinkedTool(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), []byte("from agents import Agent\nsupport = Agent(instructions=\"Same text\")\n"), 0o644))
	writeLocalFile(t, root, "configs/support/default.ref.yaml",
		"formatVersion: 1\nfile: agents.py\nformat: python\nselect: 'agents[id=\"support\"]'\nmap:\n  prompt: instructions\ntools:\n  - key: search\n")
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Local edit","schema":{"type":"object"}}`), 0o644))
	writeLocalFile(t, root, "tools/search.ref.yaml",
		"formatVersion: 1\nfile: tool.json\nformat: json\nselect: $\nmap:\n  description: description\n  schema: schema\n")
	serverTool := syncdomain.Tool{Key: "search", Description: pointer("Server"), Schema: map[string]any{"type": "object"}}
	server := variation("Server")
	server.Instructions = "Same text"
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	server.Attachments = []syncdomain.Attachment{toolAttachment(serverTool, 1)}
	compiled, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, compiled, 1)
	linked, err := synclocal.CompileAttachments(root, func(syncdomain.ResourceID) bool { return true })
	require.NoError(t, err)
	require.Len(t, linked, 1)
	// The last sync left the variation and the tool at the LaunchDarkly content.
	writeManifestResources(t, root)
	lock := readLock(t, root)
	projection, err := syncdomain.ProjectVariation(server, *compiled[0].Source)
	require.NoError(t, err)
	variationFingerprint, err := syncdomain.FingerprintProjection(compiled[0].ID(), projection)
	require.NoError(t, err)
	lock.SetFingerprint(compiled[0].ID(), variationFingerprint)
	require.NoError(t, lock.SetSource(compiled[0].ID(), compiled[0].Source, "python/1", compiled[0].IndexedSelections))
	recorded, err := syncdomain.SyncedAttachment{
		ProjectKey: "production", Attachment: toolAttachment(serverTool, 1), Source: linked[0].Source,
	}.Fingerprint()
	require.NoError(t, err)
	lock.SetFingerprint(linked[0].ID(), recorded)
	require.NoError(t, lock.SetSource(linked[0].ID(), linked[0].Source, "json/1", linked[0].IndexedSelections))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
	// The push of the edited tool fails, so the tool stays unsynced while
	// the in-sync variation row completes.
	api := &directAPI{
		variation:    &server,
		tools:        map[string]versionedTool{"search": {Tool: serverTool, Version: 1}},
		toolWriteErr: errors.New("tool write failed"),
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionBoth, "tool:search": syncdomain.SyncDirectionBoth,
		},
	}

	stdout, _, err := runPrompt(t, root, api, "--yes", "--output", "json")

	require.Error(t, err, "the tool push failed")
	assert.Contains(t, stdout, `"action": "in_sync"`, "the linked variation is in sync on its mapped fields")
	assert.Equal(t, "Server", *api.tools["search"].Description, "LaunchDarkly keeps its copy")
	after := readLock(t, root)
	index := slices.IndexFunc(after.Resources, func(resource syncmanifest.Resource) bool { return resource.ID() == linked[0].ID() })
	require.NotEqual(t, -1, index)
	assert.Equal(t, recorded, after.Resources[index].Fingerprint, "the baseline of the unsynced tool stays the LaunchDarkly copy, so the local edit stays a local change")
}

// A linked variation push does not write the repository source of a linked
// tool that it uses, so a change to that tool in LaunchDarkly is not a conflict
// of the variation. The tool gets a row of its own, which pulls the change
// before the variation pushes.
func TestLinkedVariationPushIsNotAConflictWhenALinkedToolChangedInLaunchDarkly(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), []byte("from agents import Agent\nsupport = Agent(instructions=\"Local text\")\n"), 0o644))
	writeLocalFile(t, root, "configs/support/default.ref.yaml",
		"formatVersion: 1\nfile: agents.py\nformat: python\nselect: 'agents[id=\"support\"]'\nmap:\n  prompt: instructions\ntools:\n  - key: search\n")
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Old","schema":{"type":"object"}}`), 0o644))
	writeLocalFile(t, root, "tools/search.ref.yaml",
		"formatVersion: 1\nfile: tool.json\nformat: json\nselect: $\nmap:\n  description: description\n  schema: schema\n")
	oldTool := syncdomain.Tool{Key: "search", Description: pointer("Old"), Schema: map[string]any{"type": "object"}}
	newTool := syncdomain.Tool{Key: "search", Description: pointer("New"), Schema: map[string]any{"type": "object"}}
	server := variation("Server")
	server.Instructions = "Same text"
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 2}}
	server.Attachments = []syncdomain.Attachment{toolAttachment(newTool, 2)}
	compiled, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, compiled, 1)
	linked, err := synclocal.CompileAttachments(root, func(syncdomain.ResourceID) bool { return true })
	require.NoError(t, err)
	require.Len(t, linked, 1)
	// The last sync left the variation at the LaunchDarkly prompt and the
	// tool at its old content. The repository then edited the prompt, and
	// LaunchDarkly edited the tool.
	writeManifestResources(t, root)
	lock := readLock(t, root)
	projection, err := syncdomain.ProjectVariation(server, *compiled[0].Source)
	require.NoError(t, err)
	variationFingerprint, err := syncdomain.FingerprintProjection(compiled[0].ID(), projection)
	require.NoError(t, err)
	lock.SetFingerprint(compiled[0].ID(), variationFingerprint)
	require.NoError(t, lock.SetSource(compiled[0].ID(), compiled[0].Source, "python/1", compiled[0].IndexedSelections))
	recorded, err := syncdomain.SyncedAttachment{
		ProjectKey: "production", Attachment: toolAttachment(oldTool, 1), Source: linked[0].Source,
	}.Fingerprint()
	require.NoError(t, err)
	lock.SetFingerprint(linked[0].ID(), recorded)
	require.NoError(t, lock.SetSource(linked[0].ID(), linked[0].Source, "json/1", linked[0].IndexedSelections))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
	api := &directAPI{
		variation: &server,
		tools:     map[string]versionedTool{"search": {Tool: newTool, Version: 2}},
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionBoth, "tool:search": syncdomain.SyncDirectionBoth,
		},
	}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"tool search update_local", "variation support/default update_server"}, planRows(t, stdout), "the tool pulls on its own row and the variation pushes")

	_, _, err = runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.Equal(t, "Local text", api.variation.Instructions, "the variation pushes its prompt")
	assert.Zero(t, countRequests(api.requests, "PATCH", "/ai-tools/search"), "the tool is not written")
	content, err := os.ReadFile(filepath.Join(root, "tool.json"))
	require.NoError(t, err)
	assert.Contains(t, string(content), `"New"`, "the tool pull reaches the repository source")
}

// A variation push must not write a linked tool whose owned fields match,
// even when LaunchDarkly holds extra fields that the link does not own.
func TestVariationPushKeepsUnownedFieldsOfALinkedTool(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Shared","schema":{"type":"object"}}`), 0o644))
	writeLocalFile(t, root, "tools/search.ref.yaml",
		"formatVersion: 1\nfile: tool.json\nformat: json\nselect: $\nmap:\n  description: description\n  schema: schema\n")
	local := variation("Local name")
	local.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	local.Attachments = []syncdomain.Attachment{{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{
		Key: "search", Description: pointer("Shared"), Schema: map[string]any{"type": "object"},
	}}}
	writeVariation(t, root, local, true)
	serverTool := syncdomain.Tool{
		Key: "search", Description: pointer("Shared"), Schema: map[string]any{"type": "object"},
		CustomParameters: map[string]any{"timeout": float64(5)},
	}
	server := variation("Server name")
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	server.Attachments = []syncdomain.Attachment{toolAttachment(serverTool, 1)}
	// The last sync recorded the variation with the linked tool on its
	// mapped fields, as the plan compares it.
	baseline := server
	baseline.Attachments = local.Attachments
	writeManifest(t, root, baseline)
	api := &directAPI{
		variation:  &server,
		tools:      map[string]versionedTool{"search": {Tool: serverTool, Version: 1}},
		directions: map[string]syncdomain.SyncDirection{"tool:search": syncdomain.SyncDirectionServerCanonical},
		patterns:   map[string]string{"tool:search": "search"},
	}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"variation support/default update_server"}, planRows(t, stdout), "the tool has no owned change")

	_, _, err = runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.Zero(t, countRequests(api.requests, "PATCH", "/ai-tools/search"), "the linked tool is not written")
	assert.Equal(t, map[string]any{"timeout": float64(5)}, api.tools["search"].CustomParameters, "LaunchDarkly keeps its own fields")
	assert.Equal(t, "Local name", api.variation.Name)
}

// A push of a managed variation that newly attaches a tracked tool pulls
// that tool first and settles the row with the pulled copy. The settled row
// is aligned on the mapped fields of its linked tools, and the aligned linked
// tool keeps its projection, so the push still merges its mapped fields onto
// the LaunchDarkly copy and a field that LaunchDarkly alone holds survives.
func TestVariationPushKeepsUnownedFieldsOfALinkedToolBesideAPulledManagedTool(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Shared","schema":{"type":"object"}}`), 0o644))
	writeLocalFile(t, root, "tools/search.ref.yaml",
		"formatVersion: 1\nfile: tool.json\nformat: json\nselect: $\nmap:\n  description: description\n  schema: schema\n")
	linkedLocal := syncdomain.Attachment{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{
		Key: "search", Description: pointer("Shared"), Schema: map[string]any{"type": "object"},
	}}
	oldLookup := syncdomain.Tool{Key: "lookup", Description: pointer("Old lookup"), Schema: map[string]any{"type": "object"}}
	newLookup := syncdomain.Tool{Key: "lookup", Description: pointer("New lookup"), Schema: map[string]any{"type": "object"}}
	serverSearch := syncdomain.Tool{
		Key: "search", Description: pointer("Shared"), Schema: map[string]any{"type": "object"},
		CustomParameters: map[string]any{"timeout": float64(5)},
	}
	// The last sync recorded the variation with its linked tool on the
	// mapped fields, and the managed tool on its own.
	baseline := variation("Same name")
	baseline.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	baseline.Attachments = []syncdomain.Attachment{linkedLocal}
	writeManifest(t, root, baseline)
	trackTool(t, root, oldLookup)
	local := baseline
	local.Tools = []syncdomain.AttachmentRef{{Key: "lookup"}, {Key: "search"}}
	local.Attachments = []syncdomain.Attachment{toolAttachment(oldLookup, 0), linkedLocal}
	writeVariation(t, root, local, true)
	server := baseline
	server.Attachments = []syncdomain.Attachment{toolAttachment(serverSearch, 1)}
	api := &directAPI{
		variation: &server,
		tools: map[string]versionedTool{
			"lookup": {Tool: newLookup, Version: 2},
			"search": {Tool: serverSearch, Version: 1},
		},
		directions: map[string]syncdomain.SyncDirection{"tool:search": syncdomain.SyncDirectionBoth},
	}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"tool lookup update_local", "variation support/default update_server"}, planRows(t, stdout))

	_, _, err = runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	assert.Zero(t, countRequests(api.requests, "PATCH", "/ai-tools/search"), "the in-sync linked tool is not written")
	assert.Equal(t, map[string]any{"timeout": float64(5)}, api.tools["search"].CustomParameters, "LaunchDarkly keeps its own field")
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "lookup", Version: 2}, {Key: "search", Version: 1}}, api.variation.Tools, "the variation pins the pulled tool")
	assert.Contains(t, readLocalFile(t, root, "tools/lookup.json"), "New lookup", "the managed tool pulls")
}

// A managed variation that uses a linked tool compares the tool on the fields
// that the link maps, so a field that LaunchDarkly alone holds does not keep
// the variation out of sync, and a pull of the variation settles.
func TestManagedVariationWithALinkedToolIgnoresUnownedToolFields(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Shared","schema":{"type":"object"}}`), 0o644))
	writeLocalFile(t, root, "tools/search.ref.yaml",
		"formatVersion: 1\nfile: tool.json\nformat: json\nselect: $\nmap:\n  description: description\n  schema: schema\n")
	local := variation("Same name")
	local.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	local.Attachments = []syncdomain.Attachment{{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{
		Key: "search", Description: pointer("Shared"), Schema: map[string]any{"type": "object"},
	}}}
	writeVariation(t, root, local, true)
	writeManifest(t, root, local)
	serverTool := syncdomain.Tool{
		Key: "search", Description: pointer("Shared"), Schema: map[string]any{"type": "object"},
		CustomParameters: map[string]any{"timeout": float64(5)},
	}
	server := variation("Same name")
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	server.Attachments = []syncdomain.Attachment{toolAttachment(serverTool, 1)}
	api := &directAPI{
		variation:  &server,
		tools:      map[string]versionedTool{"search": {Tool: serverTool, Version: 1}},
		directions: map[string]syncdomain.SyncDirection{"tool:search": syncdomain.SyncDirectionBoth},
	}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"variation support/default in_sync"}, planRows(t, stdout), "a field that only LaunchDarkly holds is not a change of the variation")

	// A change in LaunchDarkly pulls, and the pull settles although the
	// local tool never holds the unowned field.
	server.Name = "Server name"
	stdout, _, err = runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"variation support/default update_local"}, planRows(t, stdout))
	_, _, err = runPrompt(t, root, api, "--yes")
	require.NoError(t, err)
	stdout, _, err = runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"variation support/default in_sync"}, planRows(t, stdout), "the pull reaches in sync")
	assert.Equal(t, map[string]any{"timeout": float64(5)}, api.tools["search"].CustomParameters, "LaunchDarkly keeps its own field")
}

// A pull of a variation that uses a linked tool gives the tool a row of its
// own, because the variation write does not touch the repository source of
// the tool, so a prompts-only pull still brings the tool to the repository.
func TestManagedVariationPullPlansARowForItsLinkedTool(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Old","schema":{"type":"object"}}`), 0o644))
	writeLocalFile(t, root, "tools/search.ref.yaml",
		"formatVersion: 1\nfile: tool.json\nformat: json\nselect: $\nmap:\n  description: description\n  schema: schema\n")
	local := variation("Same name")
	local.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	local.Attachments = []syncdomain.Attachment{{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{
		Key: "search", Description: pointer("Old"), Schema: map[string]any{"type": "object"},
	}}}
	writeVariation(t, root, local, true)
	writeManifest(t, root, local)
	// The lock records a linked tool by the fingerprint of its projection.
	linked, err := synclocal.CompileAttachments(root, func(syncdomain.ResourceID) bool { return true })
	require.NoError(t, err)
	require.Len(t, linked, 1)
	recorded, err := syncdomain.SyncedAttachment{
		ProjectKey: "production", Attachment: toolAttachment(*local.Attachments[0].Tool, 1), Source: linked[0].Source,
	}.Fingerprint()
	require.NoError(t, err)
	lock := readLock(t, root)
	lock.SetFingerprint(linked[0].ID(), recorded)
	require.NoError(t, lock.SetSource(linked[0].ID(), linked[0].Source, "json/1", linked[0].IndexedSelections))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
	serverTool := syncdomain.Tool{Key: "search", Description: pointer("New"), Schema: map[string]any{"type": "object"}}
	server := variation("Server name")
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 2}}
	server.Attachments = []syncdomain.Attachment{toolAttachment(serverTool, 2)}
	api := &directAPI{
		variation:  &server,
		tools:      map[string]versionedTool{"search": {Tool: serverTool, Version: 2}},
		directions: map[string]syncdomain.SyncDirection{"tool:search": syncdomain.SyncDirectionBoth},
	}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"variation support/default update_local", "tool search update_local"}, planRows(t, stdout), "the linked tool of a pull gets a row")

	_, _, err = runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	content, err := os.ReadFile(filepath.Join(root, "tool.json"))
	require.NoError(t, err)
	assert.Contains(t, string(content), `"New"`, "the pull brings the tool edit to the repository source")
	stdout, _, err = runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.NoError(t, err)
	assert.Equal(t, []string{"variation support/default in_sync"}, planRows(t, stdout))
}

// A variation push publishes the linked tools that it uses through the latest
// LaunchDarkly copy. A linked tool that was in sync at the review has no row,
// so a change to its mapped fields after the review stops the push instead of
// being written over.
func TestVariationPushStopsWhenAnInSyncLinkedToolChangesAfterReview(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Shared","schema":{"type":"object"}}`), 0o644))
	writeLocalFile(t, root, "tools/search.ref.yaml",
		"formatVersion: 1\nfile: tool.json\nformat: json\nselect: $\nmap:\n  description: description\n  schema: schema\n")
	local := variation("Local name")
	local.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	local.Attachments = []syncdomain.Attachment{{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{
		Key: "search", Description: pointer("Shared"), Schema: map[string]any{"type": "object"},
	}}}
	writeVariation(t, root, local, true)
	serverTool := syncdomain.Tool{Key: "search", Description: pointer("Shared"), Schema: map[string]any{"type": "object"}}
	server := variation("Server name")
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	server.Attachments = []syncdomain.Attachment{toolAttachment(serverTool, 1)}
	writeManifest(t, root, server)
	api := &directAPI{
		variation:  &server,
		tools:      map[string]versionedTool{"search": {Tool: serverTool, Version: 1}},
		directions: map[string]syncdomain.SyncDirection{"tool:search": syncdomain.SyncDirectionServerCanonical},
		patterns:   map[string]string{"tool:search": "search"},
	}
	onNthRead(api, "/ai-tools/search", 3, func() {
		tool := api.tools["search"]
		tool.Description = pointer("Changed after review")
		api.tools["search"] = tool
	})

	_, _, err := runPrompt(t, root, api, "--yes")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "changed in LaunchDarkly after review")
	assert.Zero(t, countRequests(api.requests, "PATCH", "/ai-tools/search"), "the linked tool is not written")
	assert.Equal(t, "Changed after review", *api.tools["search"].Description)
	assert.Equal(t, "Server name", api.variation.Name, "the variation is not pushed")
}

// A conflict that LaunchDarkly wins becomes a pull. The pull checks run on it
// before the review, so a pull that cannot clear a mapped field is a problem
// in the plan, not a failure after the confirmation.
func TestResolvedConflictPullIsCheckedBeforeTheReview(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Local text","schema":{"type":"object"}}`), 0o644))
	writeLocalFile(t, root, "tools/search.ref.yaml",
		"formatVersion: 1\nfile: tool.json\nformat: json\nselect: $\nmap:\n  description: description\n  schema: schema\n")
	baseline := toolAttachment(syncdomain.Tool{Key: "search", Description: pointer("Old text"), Schema: map[string]any{"type": "object"}}, 1)
	writeManifestResources(t, root)
	trackAttachment(t, root, baseline)
	linked, err := synclocal.CompileAttachments(root, func(syncdomain.ResourceID) bool { return true })
	require.NoError(t, err)
	recorded, err := syncdomain.SyncedAttachment{ProjectKey: "production", Attachment: baseline, Source: linked[0].Source}.Fingerprint()
	require.NoError(t, err)
	lock := readLock(t, root)
	lock.SetFingerprint(linked[0].ID(), recorded)
	require.NoError(t, lock.SetSource(linked[0].ID(), linked[0].Source, "json/1", linked[0].IndexedSelections))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
	// LaunchDarkly dropped the description, so both sides changed.
	api := &directAPI{tools: map[string]versionedTool{"search": {
		Tool: syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}}, Version: 2,
	}}}

	resolution, err := syncprompt.ParseConflictResolution("launchdarkly")
	require.NoError(t, err)
	stdout, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopeTools, Action: syncprompt.SyncAction{Filter: syncdomain.Filter{Project: "production"}},
		Yes: true, NoInput: true, ConflictPolicy: syncprompt.ConflictPolicy{Default: resolution}, OutputKind: "json",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), `mapped field "description"`, "the review reports the pull that cannot clear the field")
	assert.NotContains(t, stdout, `"status": "failed"`, "nothing was applied")
	data, readErr := os.ReadFile(filepath.Join(root, "tool.json"))
	require.NoError(t, readErr)
	assert.Contains(t, string(data), "Local text", "the source is unchanged")
}

// A variation conflict that the user resolves to the local side becomes a
// push. A linked tool that the push would publish still follows its own sync
// setting, so it gets a row of its own in the conflicted plan.
func TestConflictResolvedToLocalRespectsTheSettingOfALinkedTool(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Local","schema":{"type":"object"}}`), 0o644))
	writeLocalFile(t, root, "tools/search.ref.yaml",
		"formatVersion: 1\nfile: tool.json\nformat: json\nselect: $\nmap:\n  description: description\n  schema: schema\n")
	local := variation("Local name")
	local.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	local.Attachments = []syncdomain.Attachment{{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{
		Key: "search", Description: pointer("Local"), Schema: map[string]any{"type": "object"},
	}}}
	writeVariation(t, root, local, true)
	baselineTool := syncdomain.Tool{Key: "search", Description: pointer("Baseline"), Schema: map[string]any{"type": "object"}}
	baseline := variation("Baseline name")
	baseline.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	baseline.Attachments = []syncdomain.Attachment{toolAttachment(baselineTool, 1)}
	writeManifest(t, root, baseline)
	linked, err := synclocal.CompileAttachments(root, func(syncdomain.ResourceID) bool { return true })
	require.NoError(t, err)
	recorded, err := syncdomain.SyncedAttachment{ProjectKey: "production", Attachment: toolAttachment(baselineTool, 1), Source: linked[0].Source}.Fingerprint()
	require.NoError(t, err)
	lock := readLock(t, root)
	lock.SetFingerprint(linked[0].ID(), recorded)
	require.NoError(t, lock.SetSource(linked[0].ID(), linked[0].Source, "json/1", linked[0].IndexedSelections))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
	// Both sides changed the variation name, and the tool changed only locally.
	serverTool := baselineTool
	server := variation("Server name")
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	server.Attachments = []syncdomain.Attachment{toolAttachment(serverTool, 1)}
	api := &directAPI{
		variation:  &server,
		tools:      map[string]versionedTool{"search": {Tool: serverTool, Version: 1}},
		directions: map[string]syncdomain.SyncDirection{"tool:search": syncdomain.SyncDirectionServerCanonical},
		patterns:   map[string]string{"tool:search": "search"},
	}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.Error(t, err, "a dry run reports the conflict as blocking")
	assert.Equal(t, []string{"tool search update_local", "variation support/default conflict"}, planRows(t, stdout), "the linked tool has a row in the conflicted plan")

	_, _, err = runPrompt(t, root, api, "--conflict", "local", "--yes", "--no-input")

	require.NoError(t, err)
	assert.Equal(t, "Baseline", *api.tools["search"].Description, "the server-canonical tool is not published by the push")
	assert.Equal(t, "Local name", api.variation.Name, "the variation push wins the conflict")
}

// A pull over a linked tool that changed locally becomes a conflict in the
// baseline checks. The linked tool still gets its row, so that a choice of
// the local side cannot publish a server-canonical tool.
func TestConflictFromABaselineCheckStillPlansTheLinkedToolRow(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Local","schema":{"type":"object"}}`), 0o644))
	writeLocalFile(t, root, "tools/search.ref.yaml",
		"formatVersion: 1\nfile: tool.json\nformat: json\nselect: $\nmap:\n  description: description\n  schema: schema\n")
	local := variation("Baseline name")
	local.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	local.Attachments = []syncdomain.Attachment{{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{
		Key: "search", Description: pointer("Local"), Schema: map[string]any{"type": "object"},
	}}}
	writeVariation(t, root, local, true)
	baselineTool := syncdomain.Tool{Key: "search", Description: pointer("Baseline"), Schema: map[string]any{"type": "object"}}
	baseline := variation("Baseline name")
	baseline.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	baseline.Attachments = []syncdomain.Attachment{toolAttachment(baselineTool, 1)}
	writeManifest(t, root, baseline)
	linked, err := synclocal.CompileAttachments(root, func(syncdomain.ResourceID) bool { return true })
	require.NoError(t, err)
	recorded, err := syncdomain.SyncedAttachment{ProjectKey: "production", Attachment: toolAttachment(baselineTool, 1), Source: linked[0].Source}.Fingerprint()
	require.NoError(t, err)
	lock := readLock(t, root)
	lock.SetFingerprint(linked[0].ID(), recorded)
	require.NoError(t, lock.SetSource(linked[0].ID(), linked[0].Source, "json/1", linked[0].IndexedSelections))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
	// Only LaunchDarkly changed the variation, so the row is a pull until
	// the baseline check sees the local change to the tool.
	server := variation("Server name")
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	server.Attachments = []syncdomain.Attachment{toolAttachment(baselineTool, 1)}
	api := &directAPI{
		variation:  &server,
		tools:      map[string]versionedTool{"search": {Tool: baselineTool, Version: 1}},
		directions: map[string]syncdomain.SyncDirection{"tool:search": syncdomain.SyncDirectionServerCanonical},
		patterns:   map[string]string{"tool:search": "search"},
	}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.Error(t, err, "a dry run reports the conflict as blocking")
	assert.Equal(t, []string{"tool search update_local", "variation support/default conflict"}, planRows(t, stdout), "the linked tool has a row in the conflicted plan")

	_, _, err = runPrompt(t, root, api, "--conflict", "local", "--yes", "--no-input")

	require.NoError(t, err)
	assert.Equal(t, "Baseline", *api.tools["search"].Description, "the server-canonical tool is not published by the push")
	assert.Equal(t, "Baseline name", api.variation.Name, "the variation push wins the conflict")
}

// A code-canonical setting turns a planned pull of a linked variation into a
// push. The linked tool that the push would publish still gets its row, so
// its own setting decides.
func TestSettingFlipToPushStillPlansTheLinkedToolRow(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), []byte("from agents import Agent\nsupport = Agent(instructions=\"Local text\")\n"), 0o644))
	writeLocalFile(t, root, "configs/support/default.ref.yaml",
		"formatVersion: 1\nfile: agents.py\nformat: python\nselect: 'agents[id=\"support\"]'\nmap:\n  prompt: instructions\ntools:\n  - key: search\n")
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.json"), []byte(`{"description":"Local tool","schema":{"type":"object"}}`), 0o644))
	writeLocalFile(t, root, "tools/search.ref.yaml",
		"formatVersion: 1\nfile: tool.json\nformat: json\nselect: $\nmap:\n  description: description\n  schema: schema\n")
	baselineTool := syncdomain.Tool{Key: "search", Description: pointer("Baseline tool"), Schema: map[string]any{"type": "object"}}
	compiled, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, compiled, 1)
	linked, err := synclocal.CompileAttachments(root, func(syncdomain.ResourceID) bool { return true })
	require.NoError(t, err)
	// The last sync left the variation at "Local text" and the tool at its baseline.
	server := variation("Server")
	server.Instructions = "Local text"
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	server.Attachments = []syncdomain.Attachment{toolAttachment(baselineTool, 1)}
	writeManifestResources(t, root)
	lock := readLock(t, root)
	projection, err := syncdomain.ProjectVariation(server, *compiled[0].Source)
	require.NoError(t, err)
	variationFingerprint, err := syncdomain.FingerprintProjection(compiled[0].ID(), projection)
	require.NoError(t, err)
	lock.SetFingerprint(compiled[0].ID(), variationFingerprint)
	require.NoError(t, lock.SetSource(compiled[0].ID(), compiled[0].Source, "python/1", compiled[0].IndexedSelections))
	toolFingerprint, err := syncdomain.SyncedAttachment{ProjectKey: "production", Attachment: toolAttachment(baselineTool, 1), Source: linked[0].Source}.Fingerprint()
	require.NoError(t, err)
	lock.SetFingerprint(linked[0].ID(), toolFingerprint)
	require.NoError(t, lock.SetSource(linked[0].ID(), linked[0].Source, "json/1", linked[0].IndexedSelections))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
	// LaunchDarkly changed the instructions, so the plan is a pull until the
	// code-canonical setting turns it into a push.
	server.Instructions = "Server text"
	api := &directAPI{
		variation: &server,
		tools:     map[string]versionedTool{"search": {Tool: baselineTool, Version: 1}},
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionCodeCanonical,
			"tool:search":               syncdomain.SyncDirectionServerCanonical,
		},
		patterns: map[string]string{
			"tool:search": "search",
		},
	}

	// LaunchDarkly changed after the last sync, so only --force pushes.
	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json", "--force")
	require.NoError(t, err)
	assert.Equal(t, []string{"tool search update_local", "variation support/default update_server"}, planRows(t, stdout),
		"the flipped push plans a row for its linked tool")

	_, _, err = runPrompt(t, root, api, "--yes", "--force")

	require.NoError(t, err)
	assert.Equal(t, "Baseline tool", *api.tools["search"].Description, "the server-canonical tool is not published")
	assert.Equal(t, "Local text", api.variation.Instructions, "the code-canonical variation is pushed")
}

// A linked variation whose selected prompt is empty, or only whitespace, is
// refused, and the refusal stops the whole run: nothing is written for it,
// and the other linked variation in the same run is not pushed either.
func TestLinkedVariationWithAnEmptyPromptStopsTheRun(t *testing.T) {
	for name, emptyText := range map[string]string{
		"empty":           "",
		"whitespace only": "  \n\t\n",
	} {
		t.Run(name, func(t *testing.T) {
			root := initRepository(t)
			require.NoError(t, os.WriteFile(filepath.Join(root, "full.md"), []byte("Local text\n"), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(root, "blank.md"), []byte(emptyText), 0o644))
			writeLocalFile(t, root, "configs/support/full.ref.yaml", "formatVersion: 1\nfile: full.md\nformat: markdown\n")
			writeLocalFile(t, root, "configs/support/blank.ref.yaml", "formatVersion: 1\nfile: blank.md\nformat: markdown\n")
			compiled, err := synclocal.CompileWorkspace(root)
			require.NoError(t, err)
			require.Len(t, compiled, 2)

			servers := map[string]syncdomain.Variation{}
			for _, key := range []string{"full", "blank"} {
				server := variationWithKey(key, "Server "+key)
				server.Instructions = "Old text"
				servers[key] = server
			}
			writeManifestResources(t, root, servers["full"], servers["blank"])
			lock := readLock(t, root)
			for _, resource := range compiled {
				key := resource.ID().LookupKey[strings.LastIndex(resource.ID().LookupKey, "/")+1:]
				projection, err := syncdomain.ProjectVariation(servers[key], *resource.Source)
				require.NoError(t, err)
				recorded, err := syncdomain.FingerprintProjection(resource.ID(), projection)
				require.NoError(t, err)
				lock.SetFingerprint(resource.ID(), recorded)
				require.NoError(t, lock.SetSource(resource.ID(), resource.Source, "markdown/1", resource.IndexedSelections))
				for index, item := range manifestsByRoot[root].Items {
					if item.ResourceLookupKey == resource.ID().LookupKey {
						manifestsByRoot[root].Items[index].Fingerprint = recorded
					}
				}
			}
			require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
			api := &multiDirectAPI{variations: servers}

			stdout, stderr, err := runPrompt(t, root, api, "--yes")

			output := stdout + stderr
			if err != nil {
				output += err.Error()
			}
			assert.Zero(t, countRequests(api.requests, http.MethodPatch, "/variations/blank"), "no PATCH for the empty prompt: %v", api.requests)
			assert.Zero(t, countRequests(api.requests, http.MethodPost, "/variations"), "no POST for the empty prompt: %v", api.requests)
			assert.Equal(t, "Old text", api.variations["blank"].Instructions, "LaunchDarkly keeps its prompt")
			require.Error(t, err, "an empty prompt stops the run")
			assert.Zero(t, countRequests(api.requests, http.MethodPatch, "/variations/full"), "nothing is pushed: %v", api.requests)
			assert.Equal(t, "Old text", api.variations["full"].Instructions, "the other variation is not pushed either")
			assert.Contains(t, output, "blank.md", "the refusal names the file")
			assert.Contains(t, output, "support/blank", "the refusal names the variation")
			assert.Contains(t, output, "is empty", "the refusal says the prompt is empty")
		})
	}
}

// A linked variation whose source file is gone stops the whole run before
// anything is written (D3). The error names the variation, its descriptor and
// the missing file, and says how to get out of it.
func TestMissingLinkedSourceStopsTheRunAndNamesTheVariationDescriptorAndFile(t *testing.T) {
	for name, arguments := range map[string][]string{
		"dry run": {"--dry-run", "--output", "plaintext"},
		"yes":     {"--yes", "--output", "plaintext"},
	} {
		t.Run(name, func(t *testing.T) {
			root, api := linkedVariationForPush(t)
			require.NoError(t, os.Remove(filepath.Join(root, "agents.py")))
			descriptor := filepath.Join(root, syncdomain.RootDir, "production", "configs", "support", "default.ref.yaml")
			lockPath := filepath.Join(root, syncdomain.RootDir, "sync.lock")
			descriptorBefore, err := os.ReadFile(descriptor)
			require.NoError(t, err)
			lockBefore, err := os.ReadFile(lockPath)
			require.NoError(t, err)

			stdout, stderr, err := runPrompt(t, root, api, arguments...)

			require.Error(t, err, "the run fails, so the command exits non-zero")
			shown := err.Error() + "\n" + stdout + "\n" + stderr
			assert.Contains(t, shown, "production/support/default", "the error names the variation")
			assert.Contains(t, shown, ".launchdarkly/production/configs/support/default.ref.yaml", "the error names the descriptor")
			assert.Contains(t, shown, "agents.py", "the error names the missing source file")
			assert.Contains(t, shown,
				"ldcli sync prompts detach --project production --config-key support --key default",
				"the hint gives the full detach command, which works with --no-input")
			assert.NotContains(t, shown, `agents.py: source file "agents.py"`, "the file is not repeated")
			for _, request := range api.requests {
				assert.True(t, strings.HasPrefix(request, "GET "), "nothing is written to LaunchDarkly: %s", request)
			}
			descriptorAfter, err := os.ReadFile(descriptor)
			require.NoError(t, err)
			assert.Equal(t, string(descriptorBefore), string(descriptorAfter), "the descriptor is unchanged")
			lockAfter, err := os.ReadFile(lockPath)
			require.NoError(t, err)
			assert.Equal(t, string(lockBefore), string(lockAfter), "the lock is unchanged")
		})
	}
}

// writeEmptyLinkedPrompt links agents.py, whose agent has empty instructions,
// to support/default. The lock records baseline as the last synced prompt,
// and LaunchDarkly now has "Help".
func writeEmptyLinkedPrompt(t *testing.T, baseline string) (string, *directAPI) {
	t.Helper()
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), []byte("from agents import Agent\nsupport = Agent(instructions=\"\")\n"), 0o644))
	writeLocalFile(t, root, "configs/support/default.ref.yaml",
		"formatVersion: 1\nfile: agents.py\nformat: python\nselect: 'agents[id=\"support\"]'\nmap:\n  prompt: instructions\n")
	compiled, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, compiled, 1)
	server := variation("Server")
	server.Instructions = baseline
	writeManifestResources(t, root)
	lock := readLock(t, root)
	projection, err := syncdomain.ProjectVariation(server, *compiled[0].Source)
	require.NoError(t, err)
	fingerprint, err := syncdomain.FingerprintProjection(compiled[0].ID(), projection)
	require.NoError(t, err)
	lock.SetFingerprint(compiled[0].ID(), fingerprint)
	require.NoError(t, lock.SetSource(compiled[0].ID(), compiled[0].Source, "python/1", compiled[0].IndexedSelections))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
	server.Instructions = "Help"
	return root, &directAPI{variation: &server}
}

func assertEmptyPromptStoppedTheRun(t *testing.T, api *directAPI, stdout, stderr string, err error) {
	t.Helper()
	assert.Zero(t, countRequests(api.requests, http.MethodPatch, "/variations/default"), "no PATCH for the empty prompt: %v", api.requests)
	assert.Equal(t, "Help", api.variation.Instructions, "LaunchDarkly keeps its prompt")
	require.Error(t, err, "an empty prompt stops the run")
	output := stdout + stderr + err.Error()
	assert.Contains(t, output, "the prompt selected from agents.py is empty")
}

// A code-canonical setting with --force turns a pull into a push after the
// plan checked the push. The empty prompt is still refused.
func TestCodeCanonicalPushOfAnEmptyLinkedPromptStopsTheRun(t *testing.T) {
	root, api := writeEmptyLinkedPrompt(t, "")
	api.directions = map[string]syncdomain.SyncDirection{
		"variation:support/default": syncdomain.SyncDirectionCodeCanonical,
	}

	stdout, stderr, err := runPrompt(t, root, api, "--yes", "--force")

	assertEmptyPromptStoppedTheRun(t, api, stdout, stderr, err)
}

// A conflict resolved to the local side becomes a push after the plan
// checked the pushes. The empty prompt is still refused.
func TestConflictResolvedToAnEmptyLinkedPromptStopsTheRun(t *testing.T) {
	root, api := writeEmptyLinkedPrompt(t, "Base")

	stdout, stderr, err := runPrompt(t, root, api, "--conflict", "local", "--yes", "--no-input")

	assertEmptyPromptStoppedTheRun(t, api, stdout, stderr, err)
}

// A push that only renames a linked variation is not refused when the prompt
// is empty both locally and in LaunchDarkly: the push doesn't empty a prompt.
func TestRenameOfALinkedVariationWithAnEmptyPromptOnBothSidesIsPushed(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), []byte("from agents import Agent\nsupport = Agent(name=\"Renamed\", instructions=\"\")\n"), 0o644))
	writeLocalFile(t, root, "configs/support/default.ref.yaml",
		"formatVersion: 1\nfile: agents.py\nformat: python\nselect: 'agents[id=\"support\"]'\nmap:\n  prompt: instructions\n  name: name\n")
	compiled, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, compiled, 1)
	server := variation("Server")
	server.Instructions = ""
	writeManifestResources(t, root)
	lock := readLock(t, root)
	projection, err := syncdomain.ProjectVariation(server, *compiled[0].Source)
	require.NoError(t, err)
	fingerprint, err := syncdomain.FingerprintProjection(compiled[0].ID(), projection)
	require.NoError(t, err)
	lock.SetFingerprint(compiled[0].ID(), fingerprint)
	require.NoError(t, lock.SetSource(compiled[0].ID(), compiled[0].Source, "python/1", compiled[0].IndexedSelections))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
	api := &directAPI{variation: &server}

	stdout, stderr, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err, "stdout: %s\nstderr: %s", stdout, stderr)
	assert.Equal(t, 1, countRequests(api.requests, http.MethodPatch, "/variations/default"), "the rename is pushed: %v", api.requests)
	assert.Equal(t, "Renamed", api.variation.Name)
	assert.NotContains(t, stdout+stderr, "is empty", "no refusal is shown")
}

// JSON output keeps the missing file in its own field.
func TestMissingLinkedSourceJSONNamesTheFile(t *testing.T) {
	root, api := linkedVariationForPush(t)
	require.NoError(t, os.Remove(filepath.Join(root, "agents.py")))

	stdout, stderr, err := runPrompt(t, root, api, "--dry-run", "--output", "json")

	require.Error(t, err)
	shown := err.Error() + "\n" + stdout + "\n" + stderr
	assert.Contains(t, shown, `"code":"linked_source_missing"`)
	assert.Contains(t, shown, `"file":"agents.py"`, "the JSON problem names the file")
	assert.Contains(t, shown, `"resource":"variation production/support/default"`)
}

// An attach to a variation that a descriptor links adds the tool to the
// tools list of the descriptor, writes the tool file, and pushes the list.
// It used to look for a .prompt.md that a linked variation does not have.
func TestPromptAttachesToolToLinkedVariation(t *testing.T) {
	root := initRepository(t)
	source := []byte(`from agents import Agent
support = Agent(instructions="Local instructions.")
`)
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), source, 0o644))
	server := variation("Server")
	server.Instructions = "Local instructions."
	tool := syncdomain.Tool{
		Key: "search", Description: pointer("Search documentation"),
		Schema: map[string]any{"type": "object"},
	}
	api := &directAPI{
		variation: &server,
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionBoth,
		},
		tools: map[string]versionedTool{"search": {Tool: tool, Version: 4}},
	}
	id := syncdomain.VariationID("production", "support", "default")
	_, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "agents.py", Select: `agents[id="support"]`,
			Map: map[string]string{"prompt": "instructions"},
		},
		Yes: true,
	})
	require.NoError(t, err)
	descriptor := filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml")
	require.FileExists(t, descriptor)

	_, _, err = runPrompt(t, root, api, "attach", "tool", "search", "--to=production/support/default", "--yes")

	require.NoError(t, err)
	content, err := os.ReadFile(descriptor)
	require.NoError(t, err)
	assert.Contains(t, string(content), "tools:\n  - key: search\n", "the descriptor lists the tool")
	require.FileExists(t, filepath.Join(root, ".launchdarkly", "production", "tools", "search.json"))
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 4}}, api.variation.Tools, "the sync after the attach pushes the list")
	actual, err := os.ReadFile(filepath.Join(root, "agents.py"))
	require.NoError(t, err)
	assert.Equal(t, source, actual, "the source file does not change")
}

// An attach to a linked variation whose descriptor has no tools list starts
// the list from the tools that the variation has in LaunchDarkly. The sync
// after the attach pushes both tools and keeps the one that LaunchDarkly had.
func TestPromptAttachToLinkedVariationKeepsLaunchDarklyTools(t *testing.T) {
	root := initRepository(t)
	source := []byte("from agents import Agent\nsupport = Agent(instructions=\"Local instructions.\")\n")
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), source, 0o644))
	server := variation("Server")
	server.Instructions = "Local instructions."
	server.Tools = []syncdomain.AttachmentRef{{Key: "existing", Version: 2}}
	existing := syncdomain.Tool{Key: "existing", Description: pointer("Existing"), Schema: map[string]any{"type": "object"}}
	tool := syncdomain.Tool{Key: "search", Description: pointer("Search documentation"), Schema: map[string]any{"type": "object"}}
	api := &directAPI{
		variation:  &server,
		directions: map[string]syncdomain.SyncDirection{"variation:support/default": syncdomain.SyncDirectionBoth},
		tools:      map[string]versionedTool{"search": {Tool: tool, Version: 4}, "existing": {Tool: existing, Version: 2}},
	}
	id := syncdomain.VariationID("production", "support", "default")
	_, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "agents.py", Select: `agents[id="support"]`,
			Map: map[string]string{"prompt": "instructions"},
		},
		Yes: true,
	})
	require.NoError(t, err)

	_, _, err = runPrompt(t, root, api, "attach", "tool", "search", "--to=production/support/default", "--yes")

	require.NoError(t, err)
	descriptor := filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml")
	content, err := os.ReadFile(descriptor)
	require.NoError(t, err)
	assert.Contains(t, string(content), "tools:\n  - key: existing\n  - key: search\n", "the descriptor lists both tools")
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "existing", Version: 2}, {Key: "search", Version: 4}},
		api.variation.Tools, "the push keeps the tool that LaunchDarkly had")
}

// A linked variation that already lists a skill keeps that list when an
// attach adds a tools list. The baseline includes the skill, so the plan
// pushes the new tools list instead of a conflict, and both lists reach
// LaunchDarkly.
func TestPromptAttachToLinkedVariationWithASkillListPushesTheToolList(t *testing.T) {
	root := initRepository(t)
	source := []byte("from agents import Agent\nsupport = Agent(instructions=\"Local instructions.\")\n")
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), source, 0o644))
	server := variation("Server")
	server.Instructions = "Local instructions."
	tool := syncdomain.Tool{Key: "search", Description: pointer("Search documentation"), Schema: map[string]any{"type": "object"}}
	skill := syncdomain.Skill{Key: "review", Name: "Review", Markdown: "# Review\n"}
	api := &directAPI{
		variation:  &server,
		directions: map[string]syncdomain.SyncDirection{"variation:support/default": syncdomain.SyncDirectionBoth},
		tools:      map[string]versionedTool{"search": {Tool: tool, Version: 4}},
		skills:     map[string]versionedSkill{"review": {Skill: skill, Version: 1}},
	}
	id := syncdomain.VariationID("production", "support", "default")
	_, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts,
		Action: syncprompt.SourceLinkAction{
			ID: id, File: "agents.py", Select: `agents[id="support"]`,
			Map: map[string]string{"prompt": "instructions"},
		},
		Yes: true,
	})
	require.NoError(t, err)
	_, _, err = runPrompt(t, root, api, "attach", "skill", "review", "--to=production/support/default", "--yes")
	require.NoError(t, err)
	require.Equal(t, []syncdomain.AttachmentRef{{Key: "review", Version: 1}}, api.variation.Skills, "the first attach pushes the skill")

	_, _, err = runPrompt(t, root, api, "attach", "tool", "search", "--to=production/support/default", "--yes")

	require.NoError(t, err, "the second attach is a push, not a conflict")
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 4}}, api.variation.Tools)
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "review", Version: 1}}, api.variation.Skills, "the skill list stays")
	descriptor := filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml")
	content, err := os.ReadFile(descriptor)
	require.NoError(t, err)
	assert.Contains(t, string(content), "tools:\n  - key: search\n")
	assert.Contains(t, string(content), "skills:\n  - key: review\n")
}

// A first link of a tool whose docstring differs from LaunchDarkly is a
// conflict, as a variation link is, instead of a silent pull. Without a
// terminal it needs --conflict.
func TestStandaloneToolSourceLinkAsksWhenTheDescriptionDiffers(t *testing.T) {
	root := initRepository(t)
	source := []byte(`import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
const server = new McpServer({ name: "orders", version: "1" });
server.registerTool("lookup", {
  description: "Look up an order.",
  inputSchema: { type: "object" },
}, handler);
`)
	require.NoError(t, os.WriteFile(filepath.Join(root, "tools.ts"), source, 0o644))
	api := &directAPI{
		tools: map[string]versionedTool{"lookup": {
			Tool:    syncdomain.Tool{Key: "lookup", Description: pointer("LaunchDarkly wording."), Schema: map[string]any{"type": "object"}},
			Version: 1,
		}},
		directions: map[string]syncdomain.SyncDirection{"tool:lookup": syncdomain.SyncDirectionServerCanonical},
	}
	id := syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "lookup"}
	action := syncprompt.SourceLinkAction{
		ID: id, File: "tools.ts", Select: `tools[id="lookup"]`, Map: map[string]string{"description": "description"},
	}

	_, _, err := runScoped(t, root, api, syncprompt.Options{Scope: syncdomain.ScopeTools, Action: action, Yes: true, NoInput: true})

	require.ErrorContains(t, err, "conflict resolution requires --conflict")
	actual, readErr := os.ReadFile(filepath.Join(root, "tools.ts"))
	require.NoError(t, readErr)
	assert.Equal(t, source, actual, "the docstring is not replaced")
	assert.Equal(t, "LaunchDarkly wording.", *api.tools["lookup"].Description)

	output, _, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopeTools, Action: action, Yes: true, NoInput: true,
		ConflictPolicy: syncprompt.ConflictPolicy{Default: syncprompt.ConflictUseLocal},
	})
	require.NoError(t, err)
	assert.Contains(t, output, `"action": "update_server"`)
	assert.Equal(t, "Look up an order.", *api.tools["lookup"].Description, "the code side can win")
}

// When a LaunchDarkly rule owns a variation, --conflict and --resolve have
// no effect on it, and the plan says so instead of staying silent.
func TestPlanNamesTheConflictFlagsThatARuleOverrides(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, false)
	writeManifest(t, root, baseline)
	server := variation("Server edit")
	api := &directAPI{
		variation:  pointer(server),
		directions: map[string]syncdomain.SyncDirection{"variation:support/default": syncdomain.SyncDirectionServerCanonical},
		patterns:   map[string]string{"variation:support/default": "support/default"},
	}
	_, err := synclocal.NewStore(root).ReplaceVariations([]synclocal.VariationReplacement{{
		ProjectKey: "production", ConfigKey: "support", Variation: variation("Local edit"),
	}})
	require.NoError(t, err)

	stdout, notes, err := runPrompt(t, root, api, "--dry-run", "--conflict", "local", "--output", "json")

	require.NoError(t, err)
	assert.Contains(t, notes, "Note: --conflict=local has no effect on variation production/support/default: a LaunchDarkly rule owns it, so sync pulls.")
	assert.Contains(t, stdout, `"--conflict=local has no effect on variation production/support/default: a LaunchDarkly rule owns it, so sync pulls."`)

	_, notes, err = runPrompt(t, root, api, "--dry-run", "--resolve", "production/support/default=local")
	require.NoError(t, err)
	assert.Contains(t, notes, "Note: --resolve support/default=local has no effect on variation production/support/default: a LaunchDarkly rule owns it, so sync pulls.")

	// The applied run reports a plan that sync reads again after the review,
	// and that plan carries the same note as the dry run.
	stdout, notes, err = runPrompt(t, root, api, "--yes", "--conflict", "local", "--output", "json")
	require.NoError(t, err)
	assert.Contains(t, notes, "Note: --conflict=local has no effect on variation production/support/default: a LaunchDarkly rule owns it, so sync pulls.")
	assert.Contains(t, stdout, `"--conflict=local has no effect on variation production/support/default: a LaunchDarkly rule owns it, so sync pulls."`)
	assert.Contains(t, stdout, `"action": "update_local"`)
}

// Blitz II row 20: the diff of a linked variation names the source file and
// shows text. A push shows the mapped field as text, with the source file in
// the header, because the push writes no file.
func TestLinkedPushDiffShowsTheMappedFieldAsText(t *testing.T) {
	root, api := linkedVariationForPush(t)

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--diff", "--output", "plaintext")

	require.NoError(t, err)
	assert.Contains(t, stdout, "instructions changed   +1 -1")
	assert.Contains(t, stdout, "\n      instructions (changed)\n")
	assert.Contains(t, stdout, "--- LaunchDarkly now\n")
	assert.Contains(t, stdout, "+++ LaunchDarkly after sync, from agents.py\n")
	assert.Contains(t, stdout, "-Old text\n")
	assert.Contains(t, stdout, "+Local text\n")
	assert.NotContains(t, stdout, "projection")
	assert.NotContains(t, stdout, `"instructions"`)
}

// A pull into a linked source shows the text of the source file before and
// after the sync, under the repository path of the file.
func TestLinkedPullDiffShowsTheSourceFileText(t *testing.T) {
	root := initRepository(t)
	source := "from agents import Agent\nsupport = Agent(instructions=\"Local text\")\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), []byte(source), 0o644))
	writeLocalFile(t, root, "configs/support/default.ref.yaml",
		"formatVersion: 1\nfile: agents.py\nformat: python\nselect: 'agents[id=\"support\"]'\nmap:\n  prompt: instructions\n")
	compiled, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, compiled, 1)
	server := variation("Server name")
	server.Instructions = "Local text"
	writeManifestResources(t, root)
	lock := readLock(t, root)
	projection, err := syncdomain.ProjectVariation(server, *compiled[0].Source)
	require.NoError(t, err)
	recorded, err := syncdomain.FingerprintProjection(compiled[0].ID(), projection)
	require.NoError(t, err)
	lock.SetFingerprint(compiled[0].ID(), recorded)
	require.NoError(t, lock.SetSource(compiled[0].ID(), compiled[0].Source, "python/1", compiled[0].IndexedSelections))
	require.NoError(t, syncmanifest.WriteLock(synclocal.NewStore(root), lock))
	server.Instructions = "Server text"
	api := &directAPI{
		variation:  &server,
		directions: map[string]syncdomain.SyncDirection{"variation:support/default": syncdomain.SyncDirectionBoth},
	}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--diff", "--output", "plaintext")

	require.NoError(t, err)
	assert.Contains(t, stdout, "instructions changed in LaunchDarkly   +1 -1")
	assert.Contains(t, stdout, "\n      agents.py (changed)\n")
	assert.Contains(t, stdout, "--- agents.py (now)\n")
	assert.Contains(t, stdout, "+++ agents.py (after sync)\n")
	assert.Contains(t, stdout, "-support = Agent(instructions=\"Local text\")\n")
	assert.Contains(t, stdout, "+support = Agent(instructions=\"Server text\")\n")
	assert.NotContains(t, stdout, "Local file now")
	assert.NotContains(t, stdout, `"instructions"`)
	onDisk, err := os.ReadFile(filepath.Join(root, "agents.py"))
	require.NoError(t, err)
	assert.Equal(t, source, string(onDisk), "a dry run writes nothing")
}

// A pull into a managed file shows the rendered file text, not the JSON of
// the variation.
func TestManagedPullDiffShowsTheRenderedFileText(t *testing.T) {
	root := initRepository(t)
	local := variation("Support")
	writeVariation(t, root, local, false)
	writeManifest(t, root, local)
	server := local
	server.Instructions = "Help briefly"
	api := &directAPI{variation: &server}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--diff", "--output", "plaintext")

	require.NoError(t, err)
	assert.Contains(t, stdout, "instructions changed in LaunchDarkly   +1 -1")
	assert.Contains(t, stdout, "\n      .launchdarkly/production/configs/support/default.prompt.md (changed)\n")
	assert.Contains(t, stdout, "--- .launchdarkly/production/configs/support/default.prompt.md (now)\n")
	assert.Contains(t, stdout, "+++ .launchdarkly/production/configs/support/default.prompt.md (after sync)\n")
	assert.Contains(t, stdout, "-Help\n")
	assert.Contains(t, stdout, "+Help briefly\n")
	assert.NotContains(t, stdout, "Variation content")
	assert.NotContains(t, stdout, `"instructions"`)
}

// A pull into a managed file that follows the latest model config shows the
// file as the apply writes it: without modelConfigVersion, and without the
// model values that the model config supplies.
func TestManagedPullDiffKeepsTheFormOfTheLocalFile(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	baseline.ModelConfigKey = "gemini"
	baseline.ModelConfigVersion = 4
	baseline.Model = map[string]any{
		"modelName":  "gemini-1",
		"parameters": map[string]any{"temperature": 0.2},
		"custom":     map[string]any{"tone": "friendly"},
	}
	local := baseline
	local.ModelConfigVersion = 0
	local.Model = map[string]any{"custom": map[string]any{"tone": "friendly"}}
	writeVariation(t, root, local, false)
	writeManifest(t, root, baseline)
	server := baseline
	server.Model = map[string]any{
		"modelName":  "gemini-1",
		"parameters": map[string]any{"temperature": 0.2},
		"custom":     map[string]any{"tone": "formal"},
	}
	api := &directAPI{
		variation: pointer(server),
		modelConfigs: []syncapi.ModelConfig{{
			Key: "gemini", ID: "gemini-1", Version: 4, Params: map[string]any{"temperature": 0.2},
		}},
	}

	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--diff", "--output", "json")

	require.NoError(t, err)
	var output struct {
		Resources []struct {
			Action string `json:"action"`
			Files  []struct {
				Path  string `json:"path"`
				After string `json:"after"`
			} `json:"files"`
		} `json:"resources"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &output))
	require.Len(t, output.Resources, 1)
	assert.Equal(t, "update_local", output.Resources[0].Action)
	require.Len(t, output.Resources[0].Files, 1)
	after := output.Resources[0].Files[0].After
	assert.Equal(t, ".launchdarkly/production/configs/support/default.prompt.md", output.Resources[0].Files[0].Path)
	assert.Contains(t, after, "modelConfigKey: gemini\n")
	assert.Contains(t, after, "tone: formal\n")
	assert.NotContains(t, after, "modelConfigVersion", "the file follows the latest version")
	assert.NotContains(t, after, "temperature", "the model config supplies the parameter")
	assert.NotContains(t, after, "modelName", "the model config supplies the name")
}
