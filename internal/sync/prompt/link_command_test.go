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

// After a link, the plain output names the AI SDK call that the app needs at
// runtime. JSON output stays machine readable and has no hint.
func TestCLILinkNamesTheRuntimeCallOnlyInPlainOutput(t *testing.T) {
	for name, test := range map[string]struct {
		arguments []string
		want      bool
	}{
		"plaintext": {[]string{"--output", "plaintext"}, true},
		"JSON":      {[]string{"--output", "json"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			root := initRepository(t)
			require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"),
				[]byte("from agents import Agent\nsupport = Agent(instructions=\"Local text\")\n"), 0o644))
			server := variation("Server")
			api := &directAPI{
				variation: &server,
				directions: map[string]syncdomain.SyncDirection{
					"variation:support/default": syncdomain.SyncDirectionCodeCanonical,
				},
			}
			arguments := append([]string{
				"link",
				"--file", "agents.py",
				"--select", `agents[id="support"]`,
				"--map", "prompt=instructions",
				"--project", "production",
				"--config-key", "support",
				"--key", "default",
				"--yes", "--no-input",
			}, test.arguments...)

			stdout, notes, err := runPrompt(t, root, api, arguments...)

			require.NoError(t, err)
			assert.Equal(t, "Local text", api.variation.Instructions)
			call := `await resolve_openai_agent(agent, key="support", context=context, linked_variation="default")`
			if !test.want {
				assert.NotContains(t, stdout+notes, "resolve_openai_agent")
				return
			}
			assert.Contains(t, notes, "Note: Your app must call the AI SDK at runtime")
			assert.Contains(t, notes, "\n  "+call+"\n")
			assert.Contains(t, notes, "That API is a draft")
			assert.NotContains(t, stdout, call)
		})
	}
}

// --dry-run shows the descriptor and the plan and writes nothing: no
// descriptor file, no lock, and no change in LaunchDarkly.
func TestCLILinkDryRunWritesNothing(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local CLI prompt.\n"), 0o644))
	server := variation("Server")
	server.Instructions = "Server prompt."
	api := &directAPI{
		variation: &server,
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionBoth,
		},
	}

	stdout, notes, err := runPrompt(
		t, root, api,
		"link",
		"--file", "prompt.md",
		"--project", "production",
		"--config-key", "support",
		"--key", "default",
		"--conflict", "local",
		"--dry-run", "--no-input",
	)

	// The first link of a file that differs from LaunchDarkly is a conflict,
	// and a dry run reports it instead of resolving it.
	require.Error(t, err)
	assert.Contains(t, err.Error(), "conflicted resource variation production/support/default")
	assert.Contains(t, notes, "Proposed descriptor", "the dry run shows the descriptor")
	assert.Contains(t, stdout, "production/support/default", "the dry run shows the plan")
	assert.Equal(t, "Server prompt.", api.variation.Instructions, "LaunchDarkly is unchanged")
	assert.NoFileExists(t, filepath.Join(root, ".launchdarkly", "production", "configs", "support", "default.ref.yaml"))
	assert.NoFileExists(t, filepath.Join(root, ".launchdarkly", "sync.lock"))
}

// Without a terminal, link names every missing target flag at once.
func TestCLILinkWithoutATargetNamesEveryMissingFlag(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local CLI prompt.\n"), 0o644))

	_, _, err := runPrompt(t, root, &directAPI{}, "link", "--file", "prompt.md", "--no-input")
	require.EqualError(t, err, "--project, --config-key, and --key are required with --no-input")

	_, _, err = runPrompt(t, root, &directAPI{}, "link", "--file", "prompt.md", "--project", "production", "--no-input")
	require.EqualError(t, err, "--config-key and --key are required with --no-input")

	_, _, err = runPrompt(
		t, root, &directAPI{}, "link", "--file", "prompt.md", "--project", "production", "--key", "a", "--key", "b", "--no-input",
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--key")
}
