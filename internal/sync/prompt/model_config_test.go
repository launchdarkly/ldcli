package prompt

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
)

func TestCanonicalizeLocalVariationModels(t *testing.T) {
	versioned := testVariation("versioned")
	versioned.ModelConfigKey = "custom-model"
	versioned.Model = map[string]any{
		"parameters": map[string]any{"temperature": 0.8},
		"custom":     map[string]any{"region": "us-east"},
	}
	unversioned := testVariation("unversioned")
	unversioned.Key = "global"
	unversioned.ModelConfigKey = "global-model"
	unversioned.Model = map[string]any{"modelName": "global", "custom": map[string]any{"region": "us-east"}}
	pinned := testVariation("pinned")
	pinned.ModelConfigKey = "custom-model"
	pinned.ModelConfigVersion = 2
	pinned.Model = map[string]any{"modelName": "claude-2", "parameters": map[string]any{"temperature": 0.4}}

	localFileResources := []syncdomain.SyncedResource{
		syncedVariation(t, "production", "support/versioned", versioned),
		syncedVariation(t, "production", "support/global", unversioned),
		syncedVariation(t, "production", "support/pinned", pinned),
	}
	var requested []string

	canonicalLocalResources, err := canonicalizeLocalVariationModels(
		localFileResources,
		func(projectKey, modelConfigKey string) (syncapi.ModelConfig, error) {
			assert.Equal(t, "production", projectKey)
			requested = append(requested, modelConfigKey)
			return map[string]syncapi.ModelConfig{
				"custom-model": {Key: "custom-model", ID: "claude-4", Version: 4, Params: map[string]any{"temperature": 0.2}},
				"global-model": {Key: "global-model", ID: "global"},
			}[modelConfigKey], nil
		},
		func(projectKey, modelConfigKey string) ([]syncapi.ModelConfig, error) {
			assert.Equal(t, "custom-model", modelConfigKey)
			return []syncapi.ModelConfig{
				{Key: "custom-model", ID: "claude-4", Version: 4},
				{Key: "custom-model", ID: "claude-2", Version: 2},
			}, nil
		},
		nil,
		nil,
	)

	require.NoError(t, err)
	require.Equal(t, []string{"custom-model", "global-model"}, requested)

	canonicalVersioned := canonicalLocalResources[0].Variation
	assert.Equal(t, 4, canonicalVersioned.ModelConfigVersion)
	assert.Equal(t, map[string]any{
		"modelName":  "claude-4",
		"parameters": map[string]any{"temperature": 0.8},
		"custom":     map[string]any{"region": "us-east"},
	}, canonicalVersioned.Model)

	canonicalUnversioned := canonicalLocalResources[1].Variation
	assert.Equal(t, unversioned, canonicalUnversioned)

	canonicalPinned := canonicalLocalResources[2].Variation
	assert.Equal(t, pinned, canonicalPinned)

	localFileVersioned := localFileResources[0].Variation
	assert.Equal(t, versioned, localFileVersioned)
}

func TestCanonicalizeLocalVariationModelsRejectsUnknownConfig(t *testing.T) {
	variation := testVariation("local")
	variation.ModelConfigKey = "missing"

	_, err := canonicalizeLocalVariationModels(
		[]syncdomain.SyncedResource{syncedVariation(t, "production", "support/default", variation)},
		func(string, string) (syncapi.ModelConfig, error) {
			return syncapi.ModelConfig{}, errors.New("model config not found")
		},
		nil,
		nil,
		nil,
	)

	require.ErrorContains(t, err, "model config not found")
}

// A model config key that LaunchDarkly does not have gets the same problem as
// link and add, with the keys for the value. LaunchDarkly refuses a key with a
// space, such as a model name from the UI, with a 400 and not a 404. If the
// list of model configs fails too, the problem still names the command that
// lists the keys. The user never sees the raw API error.
func TestCanonicalizeLocalVariationModelsReportsMissingConfigAsModelConfigNotFound(t *testing.T) {
	gpt := []syncapi.ModelConfig{{Key: "OpenAI.gpt-5.4", ID: "gpt-5.4", Name: "GPT-5.4"}}
	listing := "To list all model keys on a project, run ldcli agent-control list-model-configs --project production."
	tests := map[string]struct {
		key       string
		lookupErr string
		list      modelConfigsLister
		want      string
	}{
		"404": {
			key: "gpt-5.4", lookupErr: `{"code":"not_found","message":"model config not found","statusCode":404}`,
			list: func(string) ([]syncapi.ModelConfig, error) { return gpt, nil },
			want: "modelConfigKey in the prompt file takes a model config key, not a model name. " +
				`Keys for "gpt-5.4": OpenAI.gpt-5.4. ` + listing,
		},
		"400 for a key with a space": {
			key: "GPT 5.4", lookupErr: `{"code":"invalid_request","message":"Invalid key","statusCode":400}`,
			list: func(string) ([]syncapi.ModelConfig, error) {
				return []syncapi.ModelConfig{{Key: "OpenAI.gpt-5.4", ID: "gpt-5.4", Name: "GPT 5.4"}}, nil
			},
			want: "modelConfigKey in the prompt file takes a model config key, not a model name. " +
				`Keys for "GPT 5.4": OpenAI.gpt-5.4. ` + listing,
		},
		"the list fails too": {
			key: "gpt-5.4", lookupErr: `{"code":"not_found","message":"model config not found","statusCode":404}`,
			list: func(string) ([]syncapi.ModelConfig, error) { return nil, errors.New("unavailable") },
			want: "modelConfigKey in the prompt file takes a model config key, not a model name. " + listing,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			variation := testVariation("local")
			variation.ModelConfigKey = test.key

			_, err := canonicalizeLocalVariationModels(
				[]syncdomain.SyncedResource{syncedVariation(t, "production", "support/default", variation)},
				func(string, string) (syncapi.ModelConfig, error) {
					return syncapi.ModelConfig{}, errors.New(test.lookupErr)
				},
				nil,
				test.list,
				nil,
			)

			problem, ok := syncdomain.ProblemFrom(err)
			require.True(t, ok, "the error is a sync problem: %v", err)
			assert.Equal(t, syncdomain.ErrorModelConfigNotFound, problem.Code)
			assert.Equal(t, fmt.Sprintf("model config %q was not found in project %q", test.key, "production"), problem.Message)
			assert.Equal(t, test.want, problem.Suggestion)
			assert.Equal(t, "variation production/support/default", problem.Resource)
			assert.NotContains(t, err.Error(), "statusCode", "the raw API error is not shown")
		})
	}
}

func syncedVariation(t *testing.T, projectKey, lookupKey string, variation syncdomain.Variation) syncdomain.SyncedResource {
	t.Helper()
	return syncdomain.SyncedResource{
		Kind: syncdomain.KindVariation, ProjectKey: projectKey, LookupKey: lookupKey, Variation: variation,
	}
}
