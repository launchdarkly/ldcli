package bootstrap

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
	synclocal "github.com/launchdarkly/ldcli/internal/sync/local"
	syncmanifest "github.com/launchdarkly/ldcli/internal/sync/manifest"
)

func TestVariationChoicesSortsAndOmitsExistingVariations(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	_, err := store.Bootstrap([]synclocal.VariationFile{{
		ProjectKey: "project",
		ConfigKey:  "config",
		Variation: syncdomain.Variation{
			Mode: syncdomain.VariationModeCompletion,
			Key:  "existing",
			Name: "Existing",
		},
	}})
	require.NoError(t, err)
	config := syncapi.Config{
		Key:  "config",
		Mode: syncdomain.VariationModeCompletion,
		Variations: []syncdomain.Variation{
			{Key: "z", Name: "Zulu"},
			{Key: "existing", Name: "Alpha"},
			{Key: "a", Name: "Alpha"},
		},
	}

	choices, existingCount, err := variationChoices(store, "project", config)
	require.NoError(t, err)
	assert.Equal(t, 1, existingCount)
	require.Len(t, choices, 2)
	assert.Equal(t, "a", choices[0].Value.Key)
	assert.Equal(t, "z", choices[1].Value.Key)
}

func TestVariationChoicesReturnsLocalInspectionError(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(
		filepath.Join(root, syncdomain.RootDir),
		0o755,
	))
	require.NoError(t, os.WriteFile(
		filepath.Join(root, syncdomain.RootDir, "project"),
		[]byte("not a directory"),
		0o644,
	))

	config := syncapi.Config{
		Key: "config",
		Variations: []syncdomain.Variation{{
			Key: "variation",
		}},
	}

	_, _, err := variationChoices(synclocal.NewStore(root), "project", config)
	require.ErrorContains(t, err, "inspect variation variation")
}

func TestRunRequiresTerminal(t *testing.T) {
	err := Run(Options{
		Catalog: &fakeCatalog{},
		Store:   synclocal.NewStore(t.TempDir()),
		Input:   bytes.NewBuffer(nil),
		Output:  bytes.NewBuffer(nil),
		Initial: true,
	})

	require.ErrorContains(
		t,
		err,
		"interactive prompt selection requires a terminal",
	)
}

func TestRunNamesTheMissingTargetFlagsWithoutInput(t *testing.T) {
	tests := map[string]struct {
		projectKey, configKey string
		want                  string
	}{
		"no flags":           {want: "--project, --config-key, and --key are required with --no-input"},
		"project":            {projectKey: "project", want: "--config-key and --key are required with --no-input"},
		"project and config": {projectKey: "project", configKey: "config", want: "--key values are required with --no-input"},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			err := Run(Options{
				Catalog: &fakeCatalog{}, Store: synclocal.NewStore(t.TempDir()),
				Input: bytes.NewBuffer(nil), Output: bytes.NewBuffer(nil),
				ProjectKey: test.projectKey, ConfigKey: test.configKey, NoInput: true,
			})

			require.EqualError(t, err, test.want)
		})
	}
}

func TestPromptForVariationsSkipsTheQuestionsThatFlagsAnswer(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	variation := syncdomain.Variation{Key: "variation", Name: "Variation", Mode: syncdomain.VariationModeAgent, Instructions: "Be helpful."}
	_, err := store.Add([]synclocal.VariationFile{{ProjectKey: "project", ConfigKey: "config", Variation: variation}})
	require.NoError(t, err)
	catalog := &noSearchCatalog{config: syncapi.Config{
		Key: "config", Mode: syncdomain.VariationModeAgent, Variations: []syncdomain.Variation{variation},
	}}

	files, canceled, err := promptForVariations(Options{
		Catalog: catalog, Store: store, Input: bytes.NewBuffer(nil), Output: bytes.NewBuffer(nil),
		ProjectKey: "project", ConfigKey: "config",
	})

	require.NoError(t, err)
	assert.False(t, canceled)
	assert.Empty(t, files, "every variation of the config is already synced")
}

// A config without variations gives nothing to pull. The problem names the
// two commands that create the first variation.
func TestPromptForVariationsNamesTheCreateCommandsOfAConfigWithoutVariations(t *testing.T) {
	catalog := &noSearchCatalog{config: syncapi.Config{Key: "config", Mode: syncdomain.VariationModeAgent}}

	_, _, err := promptForVariations(Options{
		Catalog: catalog, Store: synclocal.NewStore(t.TempDir()), Input: bytes.NewBuffer(nil), Output: bytes.NewBuffer(nil),
		ProjectKey: "project", ConfigKey: "config",
	})

	problem, ok := syncdomain.ProblemFrom(err)
	require.True(t, ok, "error: %v", err)
	assert.Equal(t, syncdomain.ErrorNoVariations, problem.Code)
	assert.Equal(t, `config "config" in project "project" has no variations to pull`, problem.Message)
	assert.Equal(t, "To create a variation from a file in your code, run "+
		"ldcli sync prompts link --project project --config-key config --key <variation-key> "+
		"--file <file> --upsert. "+
		"A Markdown file needs no other flags. "+
		"A Python, TypeScript, or JavaScript file also needs --select <path>, "+
		"and --map prompt=<path> if the selected value is not a string. "+
		"A JSON, YAML, or TOML file also needs --map prompt=<path>. "+
		"For examples, run ldcli sync prompts link --help. "+
		"To create one in LaunchDarkly, run "+
		"ldcli sync prompts add --project project --config-key config --key <variation-key> with --model-config-key and --content.",
		problem.Suggestion)
}

// noSearchCatalog fails when a question searches projects or configs.
type noSearchCatalog struct {
	config syncapi.Config
}

func (*noSearchCatalog) SearchProjects(string, int, int) (syncapi.Page[syncapi.Project], error) {
	return syncapi.Page[syncapi.Project]{}, errors.New("asked for the project")
}

func (*noSearchCatalog) SearchConfigs(string, string, []syncdomain.VariationMode, int, int) (syncapi.Page[syncapi.Config], error) {
	return syncapi.Page[syncapi.Config]{}, errors.New("asked for the config")
}

func (catalog *noSearchCatalog) Config(projectKey, configKey string) (syncapi.Config, error) {
	if projectKey != "project" || configKey != catalog.config.Key {
		return syncapi.Config{}, errors.New("read the wrong config")
	}
	return catalog.config, nil
}

func TestRunUsesExplicitVariationSelectorsWithoutTerminal(t *testing.T) {
	root := t.TempDir()
	var output bytes.Buffer
	catalog := &fakeCatalog{config: syncapi.Config{
		Key:  "config",
		Mode: syncdomain.VariationModeAgent,
		Variations: []syncdomain.Variation{{
			Key: "variation", Name: "Variation", Mode: syncdomain.VariationModeAgent, Instructions: "Be helpful.",
		}},
	}}

	err := Run(Options{
		Catalog: catalog,
		Store:   synclocal.NewStore(root),
		Input:   bytes.NewBuffer(nil),
		Output:  &output,
		Initial: true,
		DryRun:  true,
		Selections: []syncdomain.ResourceID{{
			Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/variation",
		}},
	})

	require.NoError(t, err)
	assert.Contains(t, output.String(), "  .launchdarkly/project/configs/config/variation.prompt.md   +9")
}

func TestRunNamesTheCreateFlagsOfAMissingVariation(t *testing.T) {
	catalog := &fakeCatalog{config: syncapi.Config{Key: "support", Mode: syncdomain.VariationModeAgent}}

	err := Run(Options{
		Catalog: catalog, Store: synclocal.NewStore(t.TempDir()), Output: &bytes.Buffer{},
		Selections: []syncdomain.ResourceID{syncdomain.VariationID("demo", "support", "escalation")},
	})

	require.EqualError(t, err, `variation "escalation" does not exist in config "support" in project "demo". `+
		"To create it, run ldcli sync prompts add --project demo --config-key support --key escalation "+
		"with --model-config-key and --content.")
}

func TestRunExplainsThatASelectedVariationIsArchived(t *testing.T) {
	catalog := &fakeCatalog{config: syncapi.Config{
		Key: "support", Mode: syncdomain.VariationModeAgent, ArchivedVariationKeys: []string{"escalation"},
	}}

	err := Run(Options{
		Catalog: catalog, Store: synclocal.NewStore(t.TempDir()), Output: &bytes.Buffer{},
		Selections: []syncdomain.ResourceID{syncdomain.VariationID("demo", "support", "escalation")},
	})

	require.EqualError(t, err,
		`variation "escalation" in config "support" in project "demo" is archived in LaunchDarkly. `+
			"Restore it in LaunchDarkly, or pass another --key.")
}

func TestFinishSelectionDryRunDoesNotCreateFiles(t *testing.T) {
	root := t.TempDir()
	var output bytes.Buffer

	err := finishSelection(Options{
		Store:   synclocal.NewStore(root),
		Output:  &output,
		Initial: true,
		DryRun:  true,
	}, []synclocal.VariationFile{{
		ProjectKey: "project",
		ConfigKey:  "config",
		Upsert:     true,
		Variation: syncdomain.Variation{
			Key:          "variation",
			Name:         "Variation",
			Mode:         syncdomain.VariationModeAgent,
			Instructions: "Be helpful.",
		},
	}})

	require.NoError(t, err)
	assert.Equal(
		t,
		`1 file to create:
  .launchdarkly/project/configs/config/variation.prompt.md   +9
`,
		output.String(),
	)
	_, err = os.Stat(filepath.Join(root, syncdomain.RootDir))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestFinishSelectionWritesInitialManifest(t *testing.T) {
	root := t.TempDir()
	var output bytes.Buffer
	manifestStore := &memoryManifestStore{manifest: syncmanifest.New()}
	variation := syncdomain.Variation{
		Mode: syncdomain.VariationModeAgent, Key: "variation", Name: "Variation", Instructions: "Be helpful.",
		Tools: []syncdomain.AttachmentRef{{Key: "search"}},
		Attachments: []syncdomain.Attachment{{
			Kind: syncdomain.AttachmentTool,
			Tool: &syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}},
		}},
	}
	secondVariation := variation
	secondVariation.Key = "variation-2"
	secondVariation.Name = "Variation 2"

	err := finishSelection(Options{
		Store:     synclocal.NewStore(root),
		Baselines: manifestStore,
		Output:    &output,
		Initial:   true,
	}, []synclocal.VariationFile{
		{ProjectKey: "project", ConfigKey: "config", Upsert: true, Variation: variation},
		{ProjectKey: "project", ConfigKey: "config", Upsert: true, Variation: secondVariation},
	})

	require.NoError(t, err)
	baseline, err := manifestStore.Load([]string{"project"})
	manifest := baseline.Lock
	require.NoError(t, err)
	require.Len(t, manifest.Resources, 3)
	attachmentFingerprint, err := syncdomain.FingerprintAttachment("project", variation.Attachments[0])
	require.NoError(t, err)
	assert.Equal(t, syncdomain.KindTool, manifest.Resources[0].ResourceKind)
	assert.Equal(t, "search", manifest.Resources[0].LookupKey)
	assert.Equal(t, attachmentFingerprint, manifest.Resources[0].Fingerprint)
	variationFingerprint, err := syncdomain.FingerprintVariation("project", "config/variation", variation)
	require.NoError(t, err)
	assert.Equal(t, syncdomain.KindVariation, manifest.Resources[1].ResourceKind)
	assert.Equal(t, variationFingerprint, manifest.Resources[1].Fingerprint)
	assert.Equal(t, syncdomain.KindVariation, manifest.Resources[2].ResourceKind)
	assert.Equal(t, "config/variation-2", manifest.Resources[2].LookupKey)
}

func TestFinishSelectionFingerprintsExistingAttachmentContent(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	manifestStore := &memoryManifestStore{manifest: syncmanifest.New()}
	localAttachment := syncdomain.Attachment{
		Kind: syncdomain.AttachmentTool,
		Tool: &syncdomain.Tool{
			Key: "search",
			Schema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"local": map[string]any{"type": "string"}},
			},
		},
	}
	first := syncdomain.Variation{
		Mode: syncdomain.VariationModeAgent, Key: "first", Name: "First",
		Tools: []syncdomain.AttachmentRef{{Key: "search"}}, Attachments: []syncdomain.Attachment{localAttachment},
	}
	require.NoError(t, finishSelection(Options{
		Store: store, Baselines: manifestStore, Output: io.Discard, Initial: true,
	}, []synclocal.VariationFile{{
		ProjectKey: "project", ConfigKey: "config", Variation: first,
	}}))

	serverAttachment := syncdomain.Attachment{
		Kind: syncdomain.AttachmentTool,
		Tool: &syncdomain.Tool{
			Key: "search",
			Schema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"server": map[string]any{"type": "string"}},
			},
		},
	}
	second := syncdomain.Variation{
		Mode: syncdomain.VariationModeAgent, Key: "second", Name: "Second",
		Tools: []syncdomain.AttachmentRef{{Key: "search"}}, Attachments: []syncdomain.Attachment{serverAttachment},
	}
	require.NoError(t, finishSelection(Options{
		Store: store, Baselines: manifestStore, Output: io.Discard,
	}, []synclocal.VariationFile{{
		ProjectKey: "project", ConfigKey: "config", Variation: second,
	}}))

	resources, err := store.Compile()
	require.NoError(t, err)
	var expectedFingerprint string
	for _, resource := range resources {
		if resource.LookupKey != "config/second" {
			continue
		}
		expectedFingerprint, err = syncdomain.FingerprintVariation(resource.ProjectKey, resource.LookupKey, resource.Variation)
		require.NoError(t, err)
	}
	require.NotEmpty(t, expectedFingerprint)

	baseline, err := manifestStore.Load([]string{"project"})
	manifest := baseline.Lock
	require.NoError(t, err)
	for _, resource := range manifest.Resources {
		if resource.ResourceKind == syncdomain.KindVariation && resource.LookupKey == "config/second" {
			assert.Equal(t, expectedFingerprint, resource.Fingerprint)
			return
		}
	}
	t.Fatal("second variation was not recorded in the manifest")
}

func TestFinishSelectionAddsMultipleVersionedVariationsToExistingManifest(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	manifestStore := &memoryManifestStore{manifest: syncmanifest.New()}
	first := syncdomain.Variation{
		Mode: syncdomain.VariationModeAgent, Key: "first", Name: "First", Instructions: "First.",
	}
	second := syncdomain.Variation{
		Mode: syncdomain.VariationModeAgent, Key: "second", Name: "Second", Instructions: "Second.",
		ModelConfigKey: "model", ModelConfigVersion: 2,
	}
	third := syncdomain.Variation{
		Mode: syncdomain.VariationModeAgent, Key: "third", Name: "Third", Instructions: "Third.",
		ModelConfigKey: "model", ModelConfigVersion: 3,
	}
	require.NoError(t, finishSelection(Options{
		Store: store, Baselines: manifestStore, Output: io.Discard, Initial: true,
	}, []synclocal.VariationFile{{
		ProjectKey: "project", ConfigKey: "config", Variation: first,
	}}))

	require.NoError(t, finishSelection(Options{
		Store: store, Baselines: manifestStore, Output: io.Discard,
	}, []synclocal.VariationFile{
		{ProjectKey: "project", ConfigKey: "config", Variation: second},
		{ProjectKey: "project", ConfigKey: "config", Variation: third},
	}))

	baseline, err := manifestStore.Load([]string{"project"})
	manifest := baseline.Lock
	require.NoError(t, err)
	require.Len(t, manifest.Resources, 3)
	assert.Equal(t, "config/first", manifest.Resources[0].LookupKey)
	assert.Equal(t, "config/second", manifest.Resources[1].LookupKey)
	assert.Equal(t, "config/third", manifest.Resources[2].LookupKey)
}

func TestFinishSelectionRollsBackFilesWhenManifestWriteFails(t *testing.T) {
	root := t.TempDir()
	variation := syncdomain.Variation{
		Mode: syncdomain.VariationModeAgent, Key: "variation", Name: "Variation", Instructions: "Be helpful.",
		Tools: []syncdomain.AttachmentRef{{Key: "search"}},
		Attachments: []syncdomain.Attachment{{
			Kind: syncdomain.AttachmentTool,
			Tool: &syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}},
		}},
	}

	err := finishSelection(Options{
		Store:     synclocal.NewStore(root),
		Baselines: failingManifestStore{},
		Output:    io.Discard,
		Initial:   true,
	}, []synclocal.VariationFile{{
		ProjectKey: "project", ConfigKey: "config", Variation: variation,
	}})

	require.ErrorContains(t, err, "write manifest")
	_, statErr := os.Stat(filepath.Join(root, syncdomain.RootDir))
	require.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestFinishSelectionRollsBackNewAttachmentWithoutRemovingExistingWorkspace(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	_, err := store.Bootstrap([]synclocal.VariationFile{{
		ProjectKey: "project", ConfigKey: "config",
		Variation: syncdomain.Variation{
			Mode: syncdomain.VariationModeAgent, Key: "existing", Name: "Existing",
		},
	}})
	require.NoError(t, err)
	variation := syncdomain.Variation{
		Mode: syncdomain.VariationModeAgent, Key: "new", Name: "New",
		Tools: []syncdomain.AttachmentRef{{Key: "search"}},
		Attachments: []syncdomain.Attachment{{
			Kind: syncdomain.AttachmentTool,
			Tool: &syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}},
		}},
	}

	err = finishSelection(Options{
		Store: store, Baselines: failingManifestStore{}, Output: io.Discard,
	}, []synclocal.VariationFile{{
		ProjectKey: "project", ConfigKey: "config", Variation: variation,
	}})

	require.ErrorContains(t, err, "write manifest")
	_, err = os.Stat(filepath.Join(root, ".launchdarkly", "project", "configs", "config", "existing.prompt.md"))
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(root, ".launchdarkly", "project", "tools", "search.json"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestWriteSummary(t *testing.T) {
	var output bytes.Buffer

	writeSummary(
		&output,
		true,
		2,
		"variation",
	)
	assert.Equal(
		t,
		"Bootstrapped 2 variation files in .launchdarkly.\n",
		output.String(),
	)

	output.Reset()
	writeNoChangeSummary(&output, false)
	assert.Contains(t, output.String(), "No variations added")
}

func TestWritePreviewsListsEveryFileWithItsSize(t *testing.T) {
	previews := []synclocal.RenderedFile{
		{Path: "project/tools/search.json", Content: []byte("{\n}")},
		{Path: "project/configs/config/first.prompt.md", Content: []byte("---\nkey: first\n---\n\nfirst\n")},
	}

	var list, content bytes.Buffer
	writePreviews(&list, previews, false)
	writePreviews(&content, previews, true)

	assert.Equal(t, `2 files to create:
  .launchdarkly/project/tools/search.json                +2
  .launchdarkly/project/configs/config/first.prompt.md   +5
`, list.String())
	assert.Equal(t, list.String()+`
.launchdarkly/project/tools/search.json
    {
    }

.launchdarkly/project/configs/config/first.prompt.md
    ---
    key: first
    ---

    first
`, content.String())
}

type fakeCatalog struct {
	config syncapi.Config
}

var _ Catalog = &fakeCatalog{}

func (*fakeCatalog) SearchProjects(string, int, int) (syncapi.Page[syncapi.Project], error) {
	return syncapi.Page[syncapi.Project]{}, nil
}

func (*fakeCatalog) SearchConfigs(string, string, []syncdomain.VariationMode, int, int) (syncapi.Page[syncapi.Config], error) {
	return syncapi.Page[syncapi.Config]{}, nil
}

func (catalog *fakeCatalog) Config(string, string) (syncapi.Config, error) {
	return catalog.config, nil
}

type failingManifestStore struct{}

func (failingManifestStore) Load([]string) (syncmanifest.Baseline, error) {
	return syncmanifest.Baseline{Lock: syncmanifest.New()}, nil
}

func (failingManifestStore) Save(syncmanifest.Baseline, syncmanifest.Manifest) (syncmanifest.Baseline, error) {
	return syncmanifest.Baseline{}, errors.New("write manifest")
}

type memoryManifestStore struct {
	manifest syncmanifest.Manifest
}

func (store *memoryManifestStore) Load([]string) (syncmanifest.Baseline, error) {
	return syncmanifest.Baseline{Lock: store.manifest}, nil
}

func (store *memoryManifestStore) Save(_ syncmanifest.Baseline, next syncmanifest.Manifest) (syncmanifest.Baseline, error) {
	next.Sort()
	store.manifest = next
	return syncmanifest.Baseline{Lock: next}, nil
}
