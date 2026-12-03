package prompt_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
)

func TestCLILinksAndDetachesRepositorySource(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local CLI prompt.\n"), 0o644))
	server := variation("Server")
	api := &directAPI{
		variation: &server,
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionBoth,
		},
	}

	_, _, err := runPrompt(
		t, root, api,
		"link",
		"--file", "prompt.md",
		"--project", "production",
		"--config-key", "support",
		"--key", "default",
		"--conflict", "local",
		"--yes", "--no-input",
	)
	require.NoError(t, err)
	assert.Equal(t, "Local CLI prompt.", api.variation.Instructions)
	descriptor := filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml")
	require.FileExists(t, descriptor)

	_, _, err = runPrompt(
		t, root, api,
		"detach",
		"--project", "production",
		"--config-key", "support",
		"--key", "default",
		"--yes", "--no-input",
	)
	require.NoError(t, err)
	require.NoFileExists(t, descriptor)
	require.FileExists(t, filepath.Join(root, "prompt.md"))
}

func TestCLILinkInfersTheFormatFromTheExtension(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local CLI prompt.\n"), 0o644))
	server := variation("Server")
	api := &directAPI{
		variation: &server,
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionBoth,
		},
	}

	_, notes, err := runPrompt(
		t, root, api,
		"link",
		"--file", "prompt.md",
		"--project", "production",
		"--config-key", "support",
		"--key", "default",
		"--conflict", "local",
		"--yes", "--no-input",
	)
	require.NoError(t, err)
	assert.Equal(t, "Local CLI prompt.", api.variation.Instructions)
	assert.Contains(t, notes, "format: markdown", "the proposed descriptor shows the inferred format")
	descriptor, err := os.ReadFile(filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(descriptor), "format: markdown", "the descriptor records the inferred format")
}

// A link of a Python file without --select names the paths in the file, and
// writes no descriptor.
func TestCLILinkWithoutSelectNamesThePathsInTheFile(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "eval.py"), []byte("BASE_PROMPT = \"Be brief.\"\n"), 0o644))
	api := &directAPI{}

	_, _, err := runPrompt(
		t, root, api,
		"link",
		"--file", "eval.py",
		"--project", "production",
		"--config-key", "support",
		"--key", "default",
		"--yes", "--no-input",
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), `select is required for format "python"`)
	assert.Contains(t, err.Error(), `Paths in the file: constants[id="BASE_PROMPT"].`)
	assert.NoFileExists(t, filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml"))
}

func TestCLILinkRefusesAnUnknownExtensionWithoutFormat(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.txt"), []byte("Local CLI prompt.\n"), 0o644))
	api := &directAPI{}

	_, _, err := runPrompt(
		t, root, api,
		"link",
		"--file", "prompt.txt",
		"--project", "production",
		"--config-key", "support",
		"--key", "default",
		"--yes", "--no-input",
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), `cannot tell the format of "prompt.txt" from its extension`)
	assert.Contains(t, err.Error(), "Use a file with one of these extensions: "+
		".cjs, .cts, .js, .json, .jsx, .markdown, .md, .mjs, .mts, .py, .toml, .ts, .tsx, .yaml, .yml.")
	assert.NotContains(t, err.Error(), "SKILL.md", "only a skill can use a SKILL.md file")
	assert.NoFileExists(t, filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml"))
}
