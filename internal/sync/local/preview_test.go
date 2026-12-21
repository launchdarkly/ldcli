package local

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
)

func TestPreviewSourcesReturnsTheFileTextWithoutAWrite(t *testing.T) {
	root := t.TempDir()
	original := "from agents import Agent\nsupport = Agent(instructions=\"Original prompt\", model=\"gpt-5\")\n"
	writeTestFile(t, root, "agents.py", original)
	id := syncdomain.VariationID("project", "support", "default")
	reference := Reference{
		File: "agents.py", Format: "python", Select: `agents[id="support"]`,
		Map: map[string]string{"prompt": "instructions"},
	}
	writeDescriptorForTest(t, root, id, reference)

	previews, err := NewStore(root).PreviewSources([]SourceReplacement{{
		ID: id, Reference: reference,
		Projection: syncdomain.VariationProjection{
			Mode: syncdomain.VariationModeAgent, Instructions: stringPointer("Updated prompt"),
		},
	}})

	require.NoError(t, err)
	require.Len(t, previews, 1)
	assert.Equal(t, "agents.py", previews[0].Path)
	assert.True(t, previews[0].Exists)
	assert.Equal(t, original, string(previews[0].Before))
	assert.Contains(t, string(previews[0].After), `instructions="Updated prompt"`)
	onDisk, err := os.ReadFile(filepath.Join(root, "agents.py"))
	require.NoError(t, err)
	assert.Equal(t, original, string(onDisk), "the preview writes nothing")
}

func TestPreviewVariationsRendersTheManagedFileWithoutAWrite(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	current := syncdomain.Variation{Mode: syncdomain.VariationModeAgent, Key: "default", Name: "Default", Instructions: "Help"}
	_, err := store.Add([]VariationFile{{ProjectKey: "project", ConfigKey: "support", Upsert: true, Variation: current}})
	require.NoError(t, err)
	managedPath := filepath.Join(root, ".launchdarkly", "project", "configs", "support", "default.prompt.md")
	original, err := os.ReadFile(managedPath)
	require.NoError(t, err)
	updated := current
	updated.Instructions = "Help briefly"

	previews, err := store.PreviewVariations([]VariationReplacement{{
		ProjectKey: "project", ConfigKey: "support", Variation: updated,
	}})

	require.NoError(t, err)
	require.Len(t, previews, 1)
	assert.Equal(t, ".launchdarkly/project/configs/support/default.prompt.md", previews[0].Path)
	assert.True(t, previews[0].Exists)
	assert.Equal(t, string(original), string(previews[0].Before))
	assert.Contains(t, string(previews[0].After), "\nHelp briefly\n")
	assert.Contains(t, string(previews[0].After), "upsert: true", "the file keeps its upsert")
	onDisk, err := os.ReadFile(managedPath)
	require.NoError(t, err)
	assert.Equal(t, string(original), string(onDisk), "the preview writes nothing")
}

func TestPreviewVariationsMarksAFileThatThePullCreates(t *testing.T) {
	root := t.TempDir()
	created := syncdomain.Variation{Mode: syncdomain.VariationModeAgent, Key: "default", Name: "Default", Instructions: "Help"}

	previews, err := NewStore(root).PreviewVariations([]VariationReplacement{{
		ProjectKey: "project", ConfigKey: "support", CreateIfMissing: true, Variation: created,
	}})

	require.NoError(t, err)
	require.Len(t, previews, 1)
	assert.Equal(t, ".launchdarkly/project/configs/support/default.prompt.md", previews[0].Path)
	assert.False(t, previews[0].Exists)
	assert.Empty(t, previews[0].Before)
	assert.Contains(t, string(previews[0].After), "\nHelp\n")
	require.NoFileExists(t, filepath.Join(root, ".launchdarkly", "project", "configs", "support", "default.prompt.md"))
}

// Two linked agents read one constant. A pull of the prompt into the first
// agent edits the constant, and a pull of a new name into the second agent
// edits its own literal. The group is valid, because the second agent is a
// target of the write. The preview runs the group as one unit, as the write
// does, and names the first agent on the shared file. A preview of the first
// agent alone would see the second agent as unlinked and refuse the edit.
func TestPreviewSourcesNamesEveryResourceThatWritesAFile(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "agents/triage.py",
		"from agents import Agent\n"+
			"TRIAGE_PROMPT = \"Sort the request.\"\n"+
			"triage_a = Agent(name=\"A\", instructions=TRIAGE_PROMPT)\n"+
			"triage_b = Agent(name=\"B\", instructions=TRIAGE_PROMPT)\n")
	first := syncdomain.VariationID("project", "triage", "a")
	firstReference := Reference{
		File: "agents/triage.py", Format: "python", Select: `agents[id="triage_a"]`,
		Map: map[string]string{"prompt": "instructions"},
	}
	second := syncdomain.VariationID("project", "triage", "b")
	secondReference := Reference{
		File: "agents/triage.py", Format: "python", Select: `agents[id="triage_b"]`,
		Map: map[string]string{"prompt": "instructions", "name": "name"},
	}
	writeDescriptorForTest(t, root, first, firstReference)
	writeDescriptorForTest(t, root, second, secondReference)
	replacements := []SourceReplacement{
		{
			ID: first, Reference: firstReference,
			Projection: syncdomain.VariationProjection{
				Mode: syncdomain.VariationModeAgent, Instructions: stringPointer("Sort the request into billing or returns."),
			},
		},
		{
			ID: second, Reference: secondReference,
			Projection: syncdomain.VariationProjection{Mode: syncdomain.VariationModeAgent, Name: stringPointer("Triage B")},
		},
	}

	_, err := NewStore(root).PreviewSources(replacements[:1])
	require.Error(t, err, "the first agent alone would change the second agent, which is not a target")

	previews, err := NewStore(root).PreviewSources(replacements)

	require.NoError(t, err)
	require.Len(t, previews, 1)
	assert.Equal(t, "agents/triage.py", previews[0].Path)
	assert.Equal(t, []syncdomain.ResourceID{first, second}, previews[0].Resources)
	assert.Contains(t, string(previews[0].After), "TRIAGE_PROMPT = \"Sort the request into billing or returns.\"\n")
	assert.Contains(t, string(previews[0].After), "triage_b = Agent(name=\"Triage B\", instructions=TRIAGE_PROMPT)\n")
}
