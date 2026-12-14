package prompt

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
	synccreate "github.com/launchdarkly/ldcli/internal/sync/create"
)

// linkTestCatalog answers the catalog reads of a link target question.
type linkTestCatalog struct {
	config syncapi.Config
}

func (catalog linkTestCatalog) SearchProjects(string, int, int) (syncapi.Page[syncapi.Project], error) {
	return syncapi.Page[syncapi.Project]{Items: []syncapi.Project{{Key: "production", Name: "Production"}}, TotalCount: 1}, nil
}

func (catalog linkTestCatalog) SearchConfigs(string, string, []syncdomain.VariationMode, int, int) (syncapi.Page[syncapi.Config], error) {
	return syncapi.Page[syncapi.Config]{Items: []syncapi.Config{catalog.config}, TotalCount: 1}, nil
}

func (catalog linkTestCatalog) Config(string, string) (syncapi.Config, error) {
	return catalog.config, nil
}

func (catalog linkTestCatalog) ModelConfigs(string) ([]syncapi.ModelConfig, error) {
	return nil, nil
}

func (catalog linkTestCatalog) SearchAttachments(
	string, syncdomain.AttachmentKind, string, int, int,
) (syncapi.Page[syncdomain.Attachment], error) {
	return syncapi.Page[syncdomain.Attachment]{}, nil
}

func linkQuestions(input string) synccreate.Questions {
	return synccreate.Questions{Allowed: true, Input: strings.NewReader(input), Output: &bytes.Buffer{}}
}

func TestMissingLinkFlagsNamesEveryFlagAtOnce(t *testing.T) {
	assert.Equal(t, []string{"--project", "--config-key", "--key"}, missingLinkFlags(syncdomain.KindVariation, syncdomain.Filter{}))
	assert.Equal(t, []string{"--config-key", "--key"}, missingLinkFlags(syncdomain.KindVariation, syncdomain.Filter{Project: "p"}))
	assert.Equal(t, []string{"--key"}, missingLinkFlags(syncdomain.KindVariation, syncdomain.Filter{Project: "p", ConfigKey: "c"}))
	assert.Equal(t, []string{"--project", "--key"}, missingLinkFlags(syncdomain.KindTool, syncdomain.Filter{}))
	assert.Empty(t, missingLinkFlags(syncdomain.KindTool, syncdomain.Filter{Project: "p", Keys: []string{"k"}}))
}

// Without a terminal, link names every missing flag in one error instead of
// one flag at a time.
func TestLinkTargetWithoutQuestionsNamesTheMissingFlags(t *testing.T) {
	runner := Runner{isTerminal: func(io.Reader, io.Writer) bool { return false }}
	action := SourceLinkAction{Kind: syncdomain.KindVariation, Target: syncdomain.Filter{Project: "production"}}

	_, _, err := runner.linkTarget(Options{NoInput: true}, syncapi.Client{}, action)
	require.EqualError(t, err, "--config-key and --key are required with --no-input")

	_, _, err = runner.linkTarget(Options{}, syncapi.Client{}, action)
	require.EqualError(t, err, "interactive link target selection requires a terminal; use --config-key and --key with --no-input")

	tool := SourceLinkAction{Kind: syncdomain.KindTool}
	_, _, err = runner.linkTarget(Options{NoInput: true}, syncapi.Client{}, tool)
	require.EqualError(t, err, "--project and --key are required with --no-input")
}

func TestLinkTargetWithEveryFlagAsksNothing(t *testing.T) {
	runner := Runner{isTerminal: func(io.Reader, io.Writer) bool { return false }}
	action := SourceLinkAction{
		Kind: syncdomain.KindVariation, Target: syncdomain.Filter{Project: "production", ConfigKey: "support", Keys: []string{"default"}},
	}

	id, canceled, err := runner.linkTarget(Options{NoInput: true}, syncapi.Client{}, action)

	require.NoError(t, err)
	assert.False(t, canceled)
	assert.Equal(t, syncdomain.VariationID("production", "support", "default"), id)
}

// With the project and the config, the variation question lists the
// variations that LaunchDarkly has. Enter picks the first one.
func TestAskLinkTargetChoosesAVariation(t *testing.T) {
	catalog := linkTestCatalog{config: syncapi.Config{Key: "support", Variations: []syncdomain.Variation{
		{Key: "default", Name: "Default"}, {Key: "friendly", Name: "Friendly"},
	}}}
	target := syncdomain.Filter{Project: "production", ConfigKey: "support"}

	id, canceled, err := askLinkTarget(syncdomain.KindVariation, target, false, catalog, linkQuestions("\r"))

	require.NoError(t, err)
	assert.False(t, canceled)
	assert.Equal(t, syncdomain.VariationID("production", "support", "default"), id)
}

func TestAskLinkTargetRefusesAConfigWithoutVariations(t *testing.T) {
	catalog := linkTestCatalog{config: syncapi.Config{Key: "support"}}
	target := syncdomain.Filter{Project: "production", ConfigKey: "support"}

	_, _, err := askLinkTarget(syncdomain.KindVariation, target, false, catalog, linkQuestions(""))

	require.EqualError(t, err, `config "support" in project "production" has no variations. Pass --upsert to create one from the file.`)
}

// With --upsert, the key question takes a new key instead of listing the
// variations.
func TestAskLinkTargetTakesANewKeyWithUpsert(t *testing.T) {
	catalog := linkTestCatalog{config: syncapi.Config{Key: "support"}}
	target := syncdomain.Filter{Project: "production", ConfigKey: "support"}

	id, canceled, err := askLinkTarget(syncdomain.KindVariation, target, true, catalog, linkQuestions("billing\r"))

	require.NoError(t, err)
	assert.False(t, canceled)
	assert.Equal(t, syncdomain.VariationID("production", "support", "billing"), id)

	toolID, canceled, err := askLinkTarget(syncdomain.KindTool, syncdomain.Filter{Project: "production"}, true, catalog, linkQuestions("lookup\r"))
	require.NoError(t, err)
	assert.False(t, canceled)
	assert.Equal(t, syncdomain.ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "lookup"}, toolID)
}
