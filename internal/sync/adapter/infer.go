package adapter

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
)

// extensionFormats maps a lowercase file extension to the format that a
// reference without a format gets.
var extensionFormats = map[string]string{
	".py":       "python",
	".ts":       "typescript",
	".tsx":      "typescript",
	".mts":      "typescript",
	".cts":      "typescript",
	".js":       "javascript",
	".jsx":      "javascript",
	".mjs":      "javascript",
	".cjs":      "javascript",
	".md":       "markdown",
	".markdown": "markdown",
	".json":     "json",
	".yaml":     "yaml",
	".yml":      "yaml",
	".toml":     "toml",
}

// inferFormat returns the registered format for the extension of file. The
// SKILL.md file of a skill is an Agent Skill file.
func inferFormat(id syncdomain.ResourceID, file string) (string, error) {
	name := filepath.Base(file)
	format := extensionFormats[strings.ToLower(filepath.Ext(name))]
	if id.Kind == syncdomain.KindSkill && strings.EqualFold(name, "SKILL.md") {
		format = "agent-skill"
	}
	if _, err := lookup(format); err != nil {
		suggestion := fmt.Sprintf("Use a file with one of these extensions: %s.", strings.Join(inferredExtensions(), ", "))
		if id.Kind == syncdomain.KindSkill {
			suggestion += " A skill can also use a SKILL.md file."
		}
		return "", syncdomain.NewProblem(
			syncdomain.ErrorUnsupportedFormat,
			fmt.Sprintf("cannot tell the format of %q from its extension", file),
			suggestion,
		).WithResource(id)
	}
	return format, nil
}

// inferredExtensions returns the file extensions that have a format, in order.
func inferredExtensions() []string {
	return slices.Sorted(maps.Keys(extensionFormats))
}
