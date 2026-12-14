package prompt_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncprompt "github.com/launchdarkly/ldcli/internal/sync/prompt"
)

const listTestAgents = `from agents import Agent

REGION = "EU"

support = Agent(name="Support", instructions="Ask for an order ID.", model="gpt-5")

escalation = Agent(name="Escalation", instructions=f"You handle {REGION}.", model="gpt-5")
`

// link --list prints one numbered block for each value of the file, with
// the link command of each value that sync can write, and the reason for
// each value that it cannot. It needs no target and calls LaunchDarkly for
// nothing.
func TestCLILinkListShowsTheValuesOfTheFile(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), []byte(listTestAgents), 0o644))

	stdout, _, err := runPrompt(t, root, &directAPI{}, "link", "--file", "agents.py", "--list")

	require.NoError(t, err)
	assert.Equal(t, `Found 3 prompts in agents.py.

1. support (agent, line 5)
   Its instructions can be synced as the prompt.
   ldcli sync prompts link --file agents.py --select 'agents[id="support"]' --map prompt=instructions

2. escalation (agent, line 7)
   Cannot be synced: an f-string is built at run time.
   Use a plain string literal, or a module constant that holds one.

3. REGION (string constant, line 3)
   The whole string can be synced as the prompt.
   ldcli sync prompts link --file agents.py --select 'constants[id="REGION"]'

Run a command to link it. Add --project, --config-key, and --key to name the variation, or answer the questions.
`, stdout)
	assert.NoDirExists(t, filepath.Join(root, ".launchdarkly"), "the list writes nothing")
}

// With --output json, the list is an array of objects with the fields of
// each value.
func TestCLILinkListWritesJSON(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents.py"), []byte(listTestAgents), 0o644))

	stdout, _, err := runPrompt(t, root, &directAPI{}, "link", "--file", "agents.py", "--list", "--output", "json")

	require.NoError(t, err)
	var items []map[string]any
	require.NoError(t, json.Unmarshal([]byte(stdout), &items))
	require.Len(t, items, 3)
	assert.Equal(t, map[string]any{
		"kind":    "agent",
		"id":      "support",
		"line":    float64(5),
		"select":  `agents[id="support"]`,
		"map":     []any{"prompt=instructions"},
		"status":  "can be synced",
		"reason":  "",
		"command": `ldcli sync prompts link --file agents.py --select 'agents[id="support"]' --map prompt=instructions`,
	}, items[0])
	assert.Equal(t, "cannot be synced", items[1]["status"])
	assert.Equal(t, "an f-string is built at run time. Use a plain string literal, or a module constant that holds one.", items[1]["reason"])
	assert.Equal(t, "string constant", items[2]["kind"])
	assert.Equal(t, []any{"prompt=$"}, items[2]["map"])
	assert.Equal(t, `ldcli sync prompts link --file agents.py --select 'constants[id="REGION"]'`, items[2]["command"])
}

// A file with no value of the kind says so.
func TestCLILinkListSaysWhenTheFileHasNoValues(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "empty.py"), []byte("import os\n"), 0o644))

	stdout, _, err := runPrompt(t, root, &directAPI{}, "link", "--file", "empty.py", "--list")

	require.NoError(t, err)
	assert.Equal(t, "Found no prompts in empty.py.\n", stdout)
}

// A list of a file that does not exist, or whose format is unknown, is an
// error.
func TestCLILinkListReportsAMissingOrUnknownFile(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.txt"), []byte("Be brief.\n"), 0o644))

	_, _, err := runPrompt(t, root, &directAPI{}, "link", "--file", "missing.py", "--list")
	require.Error(t, err)

	_, _, err = runPrompt(t, root, &directAPI{}, "link", "--file", "prompt.txt", "--list")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `cannot tell the format of "prompt.txt" from its extension`)
}

// The tools and skills scopes list their own kinds, with their own commands
// and target flags.
func TestLinkListOfToolsAndSkills(t *testing.T) {
	root := initRepository(t)
	tools := "from agents import function_tool\n\n@function_tool\ndef lookup_order(order_id: str) -> dict:\n    \"\"\"Look up an order.\"\"\"\n    return {}\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "tools.py"), []byte(tools), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "skills", "refunds"), 0o755))
	skill := "---\nname: refunds\ndescription: How to refund.\n---\n\nRefund within 30 days.\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "skills", "refunds", "SKILL.md"), []byte(skill), 0o644))

	output, _, err := runScoped(t, root, &directAPI{}, syncprompt.Options{
		Scope:  syncdomain.ScopeTools,
		Action: syncprompt.ListAction{Kind: syncdomain.KindTool, File: "tools.py"},
	})
	require.NoError(t, err)
	var items []map[string]any
	require.NoError(t, json.Unmarshal([]byte(output), &items))
	require.Len(t, items, 1)
	assert.Equal(t, "lookup_order", items[0]["id"])
	assert.Equal(t, `ldcli sync tools link --file tools.py --select 'tools[id="lookup_order"]' --map description=description`, items[0]["command"])

	output, _, err = runScoped(t, root, &directAPI{}, syncprompt.Options{
		Scope:  syncdomain.ScopeSkills,
		Action: syncprompt.ListAction{Kind: syncdomain.KindSkill, File: "skills/refunds/SKILL.md"},
	})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(output), &items))
	require.Len(t, items, 1)
	assert.Equal(t, "refunds", items[0]["id"])
	assert.Equal(t, "file", items[0]["kind"])
	assert.Equal(t, []any{"description=frontmatter.description", "markdown=body"}, items[0]["map"])
	assert.Equal(t, "ldcli sync skills link --file skills/refunds/SKILL.md", items[0]["command"])

	_, _, err = runScoped(t, root, &directAPI{}, syncprompt.Options{
		Scope:  syncdomain.ScopeTools,
		Action: syncprompt.ListAction{Kind: syncdomain.KindVariation, File: "tools.py"},
	})
	require.Error(t, err, "a tools command cannot list prompts")
}

// The command of a structured string root carries its map, because the
// format has no default map for a string. The command of a skill with a
// description and a body maps both.
func TestLinkListCommandsCarryTheMapsThatAFormatDoesNotFill(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.yaml"), []byte("Be brief.\n"), 0o644))
	skill := `{"description": "How to refund.", "markdown": "Refund within 30 days."}`
	require.NoError(t, os.WriteFile(filepath.Join(root, "refunds.json"), []byte(skill), 0o644))

	stdout, _, err := runPrompt(t, root, &directAPI{}, "link", "--file", "prompt.yaml", "--list")
	require.NoError(t, err)
	assert.Contains(t, stdout, "1. prompt.yaml (file, line 1)\n")
	assert.Contains(t, stdout, "   The whole string can be synced as the prompt.\n")
	assert.Contains(t, stdout, "   ldcli sync prompts link --file prompt.yaml --map 'prompt=$'\n", "the shell must not expand the $")

	output, _, err := runScoped(t, root, &directAPI{}, syncprompt.Options{
		Scope:  syncdomain.ScopeSkills,
		Action: syncprompt.ListAction{Kind: syncdomain.KindSkill, File: "refunds.json"},
	})
	require.NoError(t, err)
	var items []map[string]any
	require.NoError(t, json.Unmarshal([]byte(output), &items))
	require.Len(t, items, 1)
	assert.Equal(t, []any{"description=description", "markdown=markdown"}, items[0]["map"])
	assert.Equal(t, "ldcli sync skills link --file refunds.json --map description=description --map markdown=markdown", items[0]["command"])
}
