package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
)

func TestCatalogClientSearchProjectsFiltersAndReturnsOnePage(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{
		mustCatalogJSON(t, Page[Project]{
			Items:      []Project{{Key: "support", Name: "Support"}},
			TotalCount: 1,
		}),
	}}

	page, err := NewClient(transport, "token", "https://example.com").SearchProjects("supp", 10, 20)

	require.NoError(t, err)
	require.Equal(t, []Project{{Key: "support", Name: "Support"}}, page.Items)
	assert.Equal(t, 1, page.TotalCount)
	require.Len(t, transport.Requests, 1)
	request := transport.Requests[0]
	assert.Equal(t, "query:supp", request.Query.Get("filter"))
	assert.Equal(t, "name", request.Query.Get("sort"))
	assert.Equal(t, "10", request.Query.Get("limit"))
	assert.Equal(t, "20", request.Query.Get("offset"))
}

func TestCatalogClientConfigKeepsTheKeysOfArchivedVariations(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{[]byte(`{"key": "support", "mode": "agent", "variations": [
		{"key": "helpful", "name": "Helpful", "instructions": "Help the user."},
		{"key": "escalation", "name": "Escalation", "state": "archived", "instructions": "Escalate."}
	]}`)}}

	config, err := NewClient(transport, "token", "https://example.com").Config("project", "support")

	require.NoError(t, err)
	require.Len(t, config.Variations, 1)
	assert.Equal(t, "helpful", config.Variations[0].Key)
	assert.Equal(t, []string{"escalation"}, config.ArchivedVariationKeys)
}

func TestCatalogClientSearchConfigsFiltersAndAppliesMode(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{
		mustCatalogJSON(t, Page[Config]{
			Items: []Config{{
				Key:  "support",
				Name: "Support agent",
				Mode: syncdomain.VariationModeAgent,
				Variations: []syncdomain.Variation{{
					Key:  "helpful",
					Name: "Helpful",
				}},
			}},
			TotalCount: 1,
		}),
	}}

	page, err := NewClient(
		transport,
		"token",
		"https://example.com",
	).SearchConfigs("project", "support", []syncdomain.VariationMode{syncdomain.VariationModeAgent}, 10, 20)

	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Len(t, page.Items[0].Variations, 1)
	assert.Equal(
		t,
		syncdomain.VariationModeAgent,
		page.Items[0].Variations[0].Mode,
	)
	assert.Equal(t, 1, page.TotalCount)

	request := transport.Requests[0]
	assert.Equal(
		t,
		"https://example.com/api/v2/projects/project/ai-configs",
		request.Path,
	)
	assert.Equal(t, "name", request.Query.Get("sort"))
	assert.Equal(
		t,
		`query equals "support", mode anyOf ["agent"]`,
		request.Query.Get("filter"),
	)
	assert.Equal(t, "10", request.Query.Get("limit"))
	assert.Equal(t, "20", request.Query.Get("offset"))
	assert.False(t, request.IsBeta)
}

func TestCatalogClientConfigsDefaultsCompletionMode(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{
		mustCatalogJSON(t, Page[Config]{
			Items: []Config{{
				Key:        "completion",
				Name:       "Completion",
				Variations: []syncdomain.Variation{{Key: "strict", Name: "Strict"}},
			}},
			TotalCount: 1,
		}),
	}}

	page, err := NewClient(
		transport,
		"token",
		"https://example.com",
	).SearchConfigs("project", "", nil, 25, 0)

	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Len(t, page.Items[0].Variations, 1)
	assert.Equal(
		t,
		syncdomain.VariationModeCompletion,
		page.Items[0].Variations[0].Mode,
	)
	assert.Equal(t, `mode anyOf ["agent","completion"]`, transport.Requests[0].Query.Get("filter"))
}

func TestCatalogClientConfigsRejectsJudgeMode(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{
		mustCatalogJSON(t, Page[Config]{
			Items: []Config{{
				Key:  "config",
				Name: "Config",
				Mode: "judge",
			}},
			TotalCount: 1,
		}),
	}}

	_, err := NewClient(
		transport,
		"token",
		"https://example.com",
	).SearchConfigs("project", "", nil, 25, 0)

	require.ErrorContains(t, err, `unsupported mode "judge"`)
}

func TestCatalogClientConfigGetsExactConfigAndAppliesMode(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{
		mustCatalogJSON(t, Config{
			Key:  "support",
			Name: "Support agent",
			Mode: syncdomain.VariationModeAgent,
			Variations: []syncdomain.Variation{{
				Key:          "helpful",
				Name:         "Helpful",
				Instructions: "Help the user.",
			}},
		}),
	}}

	config, err := NewClient(
		transport,
		"token",
		"https://example.com",
	).Config("project", "support")

	require.NoError(t, err)
	require.Len(t, config.Variations, 1)
	assert.Equal(t, syncdomain.VariationModeAgent, config.Variations[0].Mode)

	require.Len(t, transport.Requests, 1)
	request := transport.Requests[0]
	assert.Equal(t, "GET", request.Method)
	assert.Equal(
		t,
		"https://example.com/api/v2/projects/project/ai-configs/support",
		request.Path,
	)
	assert.Empty(t, request.Query)
	assert.False(t, request.IsBeta)
}

func TestCatalogClientConfigRemovesExpandedToolsFromModelParameters(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{[]byte(`{
		"key": "support",
		"mode": "agent",
		"variations": [{
			"key": "helpful",
			"name": "Helpful",
			"model": {
				"modelName": "claude",
				"parameters": {
					"temperature": 0.2,
					"tools": [{"type": "function", "name": "search"}],
					"skills": [{"key": "support"}]
				}
			},
			"tools": [{"key": "search", "version": 3}],
			"skills": [{"key": "support", "version": 2}]
		}]
	}`)}}

	config, err := NewClient(transport, "token", "https://example.com").Config("project", "support")

	require.NoError(t, err)
	require.Len(t, config.Variations, 1)
	assert.Equal(t, map[string]any{
		"modelName": "claude",
		"parameters": map[string]any{
			"temperature": 0.2,
			"skills":      []any{map[string]any{"key": "support"}},
		},
	}, config.Variations[0].Model)
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 3}}, config.Variations[0].Tools)
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "support", Version: 2}}, config.Variations[0].Skills)
}

func TestCatalogClientConfigRejectsInvalidResponse(t *testing.T) {
	client := NewClient(
		&recordingClient{Responses: [][]byte{[]byte(`not json`)}},
		"token",
		"https://example.com",
	)

	_, err := client.Config("project", "support")

	require.ErrorContains(t, err, "decode config response")
}

func TestCatalogClientSearchProjectsRejectsInvalidResponse(t *testing.T) {
	client := NewClient(
		&recordingClient{Responses: [][]byte{[]byte(`not json`)}},
		"token",
		"https://example.com",
	)

	_, err := client.SearchProjects("", 25, 0)

	require.ErrorContains(t, err, "decode projects response")
}

func TestCatalogClientModelConfigsGetsBareArray(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{[]byte(`[
		{
			"key":"claude-sonnet",
			"id":"claude-3-5-sonnet-20241022",
			"name":"Claude Sonnet",
			"version":4,
			"provider":"anthropic",
			"params":{"temperature":0.2},
			"customParams":{"region":"us-east"}
		},
		{"key":"gpt-5","id":"gpt-5-2025-08-07","name":"GPT-5","provider":"openai"}
	]`)}}

	modelConfigs, err := NewClient(
		transport,
		"token",
		"https://example.com",
	).ModelConfigs("project")

	require.NoError(t, err)
	assert.Equal(t, []ModelConfig{
		{
			Key: "claude-sonnet", ID: "claude-3-5-sonnet-20241022", Name: "Claude Sonnet", Version: 4,
			Params: map[string]any{"temperature": 0.2}, CustomParams: map[string]any{"region": "us-east"},
		},
		{Key: "gpt-5", ID: "gpt-5-2025-08-07", Name: "GPT-5"},
	}, modelConfigs)
	assert.Equal(t, map[string]any{
		"modelName":  "claude-3-5-sonnet-20241022",
		"parameters": map[string]any{"temperature": 0.2},
		"custom":     map[string]any{"region": "us-east"},
	}, modelConfigs[0].VariationModel())
	assert.Equal(t, map[string]any{
		"modelName": "gpt-5-2025-08-07", "parameters": map[string]any{}, "custom": map[string]any{},
	}, modelConfigs[1].VariationModel())

	require.Len(t, transport.Requests, 1)
	request := transport.Requests[0]
	assert.Equal(t, "GET", request.Method)
	assert.Equal(t, "token", request.AccessToken)
	assert.Equal(
		t,
		"https://example.com/api/v2/projects/project/ai-configs/model-configs",
		request.Path,
	)
	assert.Empty(t, request.Query)
	assert.False(t, request.IsBeta)
}

func TestCatalogClientModelConfigsReturnsRequestError(t *testing.T) {
	client := NewClient(
		&recordingClient{Err: errors.New("unavailable")},
		"token",
		"https://example.com",
	)

	_, err := client.ModelConfigs("project")

	require.ErrorContains(t, err, `list model configs in project "project": unavailable`)
}

func TestCatalogClientModelConfigsRejectsInvalidResponse(t *testing.T) {
	client := NewClient(
		&recordingClient{Responses: [][]byte{[]byte(`{"items":[]}`)}},
		"token",
		"https://example.com",
	)

	_, err := client.ModelConfigs("project")

	require.ErrorContains(t, err, "decode model configs response")
}

// modelConfigVersionPage returns count versions, newest first, from the
// version first down.
func modelConfigVersionPage(first, count int) []ModelConfig {
	versions := make([]ModelConfig, count)
	for index := range versions {
		version := first - index
		versions[index] = ModelConfig{Key: "claude", ID: fmt.Sprintf("claude-%d", version), Version: version}
	}
	return versions
}

// The versions of a model config come in pages of at most 100. The client
// reads pages until it has every version.
func TestCatalogClientModelConfigVersionsReadsEveryPage(t *testing.T) {
	full, last := modelConfigVersionPage(101, 100), modelConfigVersionPage(1, 1)
	transport := &recordingClient{Responses: [][]byte{
		mustCatalogJSON(t, Page[ModelConfig]{Items: full, TotalCount: 101}),
		mustCatalogJSON(t, Page[ModelConfig]{Items: last, TotalCount: 101}),
	}}

	versions, err := NewClient(transport, "token", "https://example.com").ModelConfigVersions("project", "claude")

	require.NoError(t, err)
	assert.Equal(t, append(full, last...), versions)
	require.Len(t, transport.Requests, 2)
	for index, offset := range []string{"0", "100"} {
		request := transport.Requests[index]
		assert.Equal(t, "GET", request.Method)
		assert.Equal(t, "https://example.com/api/v2/projects/project/ai-configs/model-configs/claude/versions", request.Path)
		assert.Equal(t, "100", request.Query.Get("limit"))
		assert.Equal(t, offset, request.Query.Get("offset"))
	}
}

// A response without totalCount still reads every page. A page shorter than
// the limit is the last one.
func TestCatalogClientModelConfigVersionsReadsEveryPageWithoutATotalCount(t *testing.T) {
	full, last := modelConfigVersionPage(150, 100), modelConfigVersionPage(50, 50)
	transport := &recordingClient{Responses: [][]byte{
		mustCatalogJSON(t, Page[ModelConfig]{Items: full}),
		mustCatalogJSON(t, Page[ModelConfig]{Items: last}),
	}}

	versions, err := NewClient(transport, "token", "https://example.com").ModelConfigVersions("project", "claude")

	require.NoError(t, err)
	assert.Len(t, versions, 150)
	assert.Equal(t, 1, versions[len(versions)-1].Version, "the oldest version is on the second page")
	require.Len(t, transport.Requests, 2)
}

func TestCatalogClientModelConfigVersionsReturnsRequestError(t *testing.T) {
	client := NewClient(&recordingClient{Err: errors.New("unavailable")}, "token", "https://example.com")

	_, err := client.ModelConfigVersions("project", "claude")

	require.ErrorContains(t, err, `list versions of model config "claude" in project "project": unavailable`)
}

func mustCatalogJSON(t *testing.T, value any) []byte {
	t.Helper()

	data, err := json.Marshal(value)
	require.NoError(t, err)

	return data
}

func TestClientCreatesConfig(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{[]byte(`{"key":"support","name":"Support","mode":"agent","variations":[]}`)}}
	client := NewClient(transport, "token", "https://example.com")

	err := client.CreateConfig("project", Config{Key: "support", Name: "Support", Mode: syncdomain.VariationModeAgent})

	require.NoError(t, err)
	require.Len(t, transport.Requests, 1)
	request := transport.Requests[0]
	assert.Equal(t, http.MethodPost, request.Method)
	assert.Equal(t, "https://example.com/api/v2/projects/project/ai-configs", request.Path)
	assert.JSONEq(t, `{"key":"support","name":"Support","mode":"agent"}`, string(request.Body))
}
