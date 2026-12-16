package create

import (
	"bytes"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
)

func TestFindModelConfigReturnsTheModelConfigWithTheKey(t *testing.T) {
	catalog := &fakeCatalog{modelConfigs: []syncapi.ModelConfig{{Key: "gpt", Version: 3}, {Key: "claude", Version: 2}}}

	modelConfig, err := FindModelConfig(catalog, "demo", "claude")
	require.NoError(t, err)
	assert.Equal(t, syncapi.ModelConfig{Key: "claude", Version: 2}, modelConfig)

	_, err = FindModelConfig(catalog, "demo", "llama")
	require.EqualError(t, err, `model config "llama" was not found in project "demo". `+
		"--model-config-key takes a model config key, not a model name. "+
		"To list all model keys on a project, run ldcli agent-control list-model-configs --project demo.")
}

// A model name or a model ID is not a key. The problem names the keys of the
// model configs for that model.
func TestFindModelConfigNamesTheKeysForAModelName(t *testing.T) {
	catalog := &fakeCatalog{modelConfigs: []syncapi.ModelConfig{
		{Key: "OpenAI.gpt-5.4", ID: "gpt-5.4", Name: "GPT-5.4"},
		{Key: "Perplexity.gpt-5.4", ID: "gpt-5.4", Name: "GPT-5.4"},
		{Key: "Anthropic.claude-haiku-4-5", ID: "claude-haiku-4-5", Name: "Claude Haiku 4.5"},
	}}

	_, err := FindModelConfig(catalog, "demo", "Claude Haiku 4.5")

	problem, ok := syncdomain.ProblemFrom(err)
	require.True(t, ok, "error: %v", err)
	assert.Equal(t, syncdomain.ErrorModelConfigNotFound, problem.Code)
	assert.Equal(t, "--model-config-key takes a model config key, not a model name. "+
		`Keys for "Claude Haiku 4.5": Anthropic.claude-haiku-4-5. `+
		"To list all model keys on a project, run ldcli agent-control list-model-configs --project demo.", problem.Suggestion)

	_, err = FindModelConfig(catalog, "demo", "gpt-5.4")
	assert.ErrorContains(t, err, `Keys for "gpt-5.4": OpenAI.gpt-5.4, Perplexity.gpt-5.4. `+
		"To list all model keys on a project, run ldcli agent-control list-model-configs --project demo.")
}

// A part of a name matches no model config exactly. The problem names the
// keys that contain it, then the command that lists every key.
func TestFindModelConfigNamesTheKeysThatContainAPartOfAName(t *testing.T) {
	catalog := &fakeCatalog{modelConfigs: []syncapi.ModelConfig{
		{Key: "OpenAI.gpt-5.4", ID: "gpt-5.4", Name: "GPT-5.4"},
		{Key: "Anthropic.claude-haiku-4-5", ID: "claude-haiku-4-5", Name: "Claude Haiku 4.5"},
		{Key: "Bedrock.anthropic.claude-haiku-4-5", ID: "anthropic.claude-haiku-4-5", Name: "Claude Haiku 4.5"},
	}}

	_, err := FindModelConfig(catalog, "demo", "Haiku")

	problem, ok := syncdomain.ProblemFrom(err)
	require.True(t, ok, "error: %v", err)
	assert.Equal(t, "--model-config-key takes a model config key, not a model name. "+
		`Keys that contain "Haiku": Anthropic.claude-haiku-4-5, Bedrock.anthropic.claude-haiku-4-5. `+
		"To list all model keys on a project, run ldcli agent-control list-model-configs --project demo.", problem.Suggestion)
}

// The list of keys that contain the value stops at 5.
func TestFindModelConfigListsAtMostFiveKeysThatContainTheValue(t *testing.T) {
	var modelConfigs []syncapi.ModelConfig
	for _, key := range []string{"A.gpt-1", "B.gpt-2", "C.gpt-3", "D.gpt-4", "E.gpt-5", "F.gpt-6", "G.gpt-7"} {
		modelConfigs = append(modelConfigs, syncapi.ModelConfig{Key: key})
	}

	_, err := FindModelConfig(&fakeCatalog{modelConfigs: modelConfigs}, "demo", "gpt")

	problem, ok := syncdomain.ProblemFrom(err)
	require.True(t, ok, "error: %v", err)
	assert.Equal(t, "--model-config-key takes a model config key, not a model name. "+
		`Keys that contain "gpt": A.gpt-1, B.gpt-2, C.gpt-3, D.gpt-4, E.gpt-5, and 2 more. `+
		"To list all model keys on a project, run ldcli agent-control list-model-configs --project demo.", problem.Suggestion)
}

// The list of model configs can hold one model config twice. The problem
// names each key once.
func TestFindModelConfigNamesEachKeyOnce(t *testing.T) {
	haiku := syncapi.ModelConfig{Key: "Anthropic.claude-haiku-4-5", ID: "claude-haiku-4-5", Name: "Claude Haiku 4.5"}
	catalog := &fakeCatalog{modelConfigs: []syncapi.ModelConfig{haiku, haiku}}

	_, err := FindModelConfig(catalog, "demo", "haiku")
	assert.ErrorContains(t, err, `Keys that contain "haiku": Anthropic.claude-haiku-4-5. `)

	_, err = FindModelConfig(catalog, "demo", "claude-haiku-4-5")
	assert.ErrorContains(t, err, `Keys for "claude-haiku-4-5": Anthropic.claude-haiku-4-5. `)
}

func TestSelectConfigSkipsTheProjectQuestionAndNamesAMissingProject(t *testing.T) {
	catalog := &fakeCatalog{}
	questions := Questions{Allowed: true, Input: &bytes.Buffer{}, Output: &bytes.Buffer{}}

	_, _, _, err := SelectConfig(questions, catalog, "demo", nil)

	require.EqualError(t, err, `project "demo" was not found in LaunchDarkly, or the access token cannot read it`)
	assert.Equal(t, []string{"demo"}, catalog.configSearches)
}

func TestVariationTargetWithoutQuestionsNamesEveryMissingFlag(t *testing.T) {
	_, _, err := Input{Content: pointer("Escalate.")}.VariationTarget(&fakeCatalog{}, syncdomain.Filter{}, Questions{})
	require.EqualError(t, err,
		"variation creation requires --project, --config-key, --key, and --model-config-key without interactive input")

	input := Input{Content: pointer("Escalate."), ModelConfigKey: pointer("claude")}
	filter := syncdomain.Filter{Project: "demo", ConfigKey: "support", Keys: []string{"escalation"}}
	id, canceled, err := input.VariationTarget(&fakeCatalog{}, filter, Questions{})
	require.NoError(t, err)
	assert.False(t, canceled)
	assert.Equal(t, syncdomain.VariationID("demo", "support", "escalation"), id)
}

func TestVariationReadsTheContentWithTheRulesOfAVariationFile(t *testing.T) {
	catalog := &fakeCatalog{modelConfigs: []syncapi.ModelConfig{{Key: "claude", ID: "claude-sonnet", Version: 3}}}
	id := syncdomain.VariationID("demo", "support", "incident-escalation")
	tests := map[string]struct {
		mode    syncdomain.VariationMode
		content string
		want    syncdomain.Variation
	}{
		"agent instructions": {
			mode: syncdomain.VariationModeAgent, content: "<user>Escalate.</user>\n",
			want: syncdomain.Variation{Instructions: "<user>Escalate.</user>"},
		},
		"completion role blocks": {
			mode: syncdomain.VariationModeCompletion, content: "<system>Be brief.</system><user>Escalate.</user>",
			want: syncdomain.Variation{Messages: []syncdomain.Message{
				{Role: syncdomain.RoleSystem, Content: "Be brief."}, {Role: "user", Content: "Escalate."},
			}},
		},
		"completion plain text": {
			mode: syncdomain.VariationModeCompletion, content: "Escalate.",
			want: syncdomain.Variation{Messages: []syncdomain.Message{{Role: syncdomain.RoleSystem, Content: "Escalate."}}},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			input := Input{Content: &test.content, ModelConfigKey: pointer("claude")}

			variation, canceled, err := input.Variation(catalog, id, syncapi.Config{Key: "support", Mode: test.mode}, Questions{})

			require.NoError(t, err)
			assert.False(t, canceled)
			want := test.want
			want.Mode, want.Key, want.Name = test.mode, "incident-escalation", "Incident escalation"
			want.ModelConfigKey, want.ModelConfigVersion = "claude", 3
			want.Model = catalog.modelConfigs[0].VariationModel()
			assert.Equal(t, want, variation)
		})
	}
}

func TestMatchesVariationComparesOnlyThePassedFields(t *testing.T) {
	id := syncdomain.VariationID("demo", "support", "escalation")
	existing := syncdomain.Variation{
		Mode: syncdomain.VariationModeAgent, Key: "escalation", Name: "Escalation", Instructions: "Escalate.",
		ModelConfigKey: "claude", ModelConfigVersion: 2, Model: map[string]any{"modelName": "claude-sonnet"},
		Tools: []syncdomain.AttachmentRef{{Key: "search", Version: 4}},
	}
	tests := map[string]struct {
		input Input
		want  bool
	}{
		"prompt only":            {input: Input{Content: pointer("Escalate.\n")}, want: true},
		"same name and model":    {input: Input{Content: pointer("Escalate."), Name: pointer("Escalation"), ModelConfigKey: pointer("claude")}, want: true},
		"other prompt":           {input: Input{Content: pointer("Escalate now.")}},
		"other name":             {input: Input{Content: pointer("Escalate."), Name: pointer("Escalate")}},
		"other model config key": {input: Input{Content: pointer("Escalate."), ModelConfigKey: pointer("gpt")}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			matches, err := test.input.MatchesVariation(id, existing)

			require.NoError(t, err)
			assert.Equal(t, test.want, matches)
		})
	}
}

// fakeCatalog has model configs. It fails a project search, and answers a
// config search with a 404, as LaunchDarkly does for a missing project.
type fakeCatalog struct {
	modelConfigs   []syncapi.ModelConfig
	configSearches []string
}

func (*fakeCatalog) SearchProjects(string, int, int) (syncapi.Page[syncapi.Project], error) {
	return syncapi.Page[syncapi.Project]{}, errors.New("asked for the project")
}

func (catalog *fakeCatalog) SearchConfigs(
	projectKey, _ string, _ []syncdomain.VariationMode, _, _ int,
) (syncapi.Page[syncapi.Config], error) {
	catalog.configSearches = append(catalog.configSearches, projectKey)
	return syncapi.Page[syncapi.Config]{}, errors.New(`{"code":"not_found","statusCode":404}`)
}

func (*fakeCatalog) Config(string, string) (syncapi.Config, error) {
	return syncapi.Config{}, errors.New("read the config")
}

func (catalog *fakeCatalog) ModelConfigs(string) ([]syncapi.ModelConfig, error) {
	return catalog.modelConfigs, nil
}
