package local

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
)

// An attach to a descriptor without a tools list starts the list from the
// tools that the variation has in LaunchDarkly, so the push keeps them. A
// descriptor with a list keeps its own list.
func TestAttachToDescriptorSeedsTheListFromLaunchDarkly(t *testing.T) {
	root := t.TempDir()
	id := syncdomain.VariationID("project", "support", "default")
	descriptorPath, err := ReferencePath(id)
	require.NoError(t, err)
	writeTestFile(t, root, descriptorPath, "formatVersion: 1\nfile: prompt.md\nformat: markdown\n")
	tool := syncdomain.Tool{Key: "search", Description: stringPointer("Search"), Schema: map[string]any{"type": "object"}}
	attachment := syncdomain.Attachment{Kind: syncdomain.AttachmentTool, Version: 4, Tool: &tool}
	kept := syncdomain.Tool{Key: "existing", Description: stringPointer("Existing"), Schema: map[string]any{"type": "object"}}
	loads := 0
	existing := func() ([]syncdomain.Attachment, error) {
		loads++
		return []syncdomain.Attachment{{Kind: syncdomain.AttachmentTool, Version: 2, Tool: &kept}}, nil
	}

	paths, err := NewStore(root).AttachToDescriptor(id, attachment, existing)

	require.NoError(t, err)
	assert.Len(t, paths, 3, "the descriptor and both tool files change")
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(descriptorPath)))
	require.NoError(t, err)
	assert.Contains(t, string(content), "tools:\n  - key: existing\n  - key: search\n", "the list keeps the LaunchDarkly tool")
	assert.FileExists(t, filepath.Join(root, ".launchdarkly", "project", "tools", "existing.json"), "the kept tool gets its local file")
	assert.FileExists(t, filepath.Join(root, ".launchdarkly", "project", "tools", "search.json"))

	assert.Equal(t, 1, loads, "the store loads the LaunchDarkly list once")

	// A descriptor with a list does not need the LaunchDarkly list, so a
	// failed load does not stop the attach.
	writeTestFile(t, root, descriptorPath, "formatVersion: 1\nfile: prompt.md\nformat: markdown\ntools:\n  - key: other\n")
	failing := func() ([]syncdomain.Attachment, error) { return nil, errors.New("LaunchDarkly is down") }
	paths, err = NewStore(root).AttachToDescriptor(id, attachment, failing)
	require.NoError(t, err)
	content, err = os.ReadFile(filepath.Join(root, filepath.FromSlash(descriptorPath)))
	require.NoError(t, err)
	assert.Contains(t, string(content), "tools:\n  - key: other\n  - key: search\n", "a list in the descriptor wins")
	assert.NotContains(t, string(content), "existing")
	assert.Equal(t, []string{descriptorPath}, paths, "only the descriptor changes")
}
