package local

import (
	"bytes"
	"path"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
)

// FilePreview is the content of one repository file before and after a
// write. Path is relative to the repository root. Exists is false when the
// write creates the file, and Before is then empty.
type FilePreview struct {
	Path   string
	Before []byte
	After  []byte
	Exists bool
}

// PreviewSources returns the content of each file that ReplaceSources would
// write for the replacements. It writes nothing, and it runs the same checks
// as CheckSources.
func (store Store) PreviewSources(replacements []SourceReplacement) ([]FilePreview, error) {
	staged, err := store.prepareSourceReplacements(replacements)
	if err != nil {
		return nil, err
	}
	return filePreviews(staged, func(stagedFile) bool { return true }), nil
}

// PreviewVariations returns the content of each variation file that
// ReplaceVariations would write for the replacements. It writes nothing. The
// tool and skill files that the variations use are not in the result,
// because the review shows them as the tools and skills of the variation.
func (store Store) PreviewVariations(replacements []VariationReplacement) ([]FilePreview, error) {
	staged, err := store.prepareReplacements(replacements)
	if err != nil {
		return nil, err
	}
	previews := filePreviews(staged, func(file stagedFile) bool { return file.isVariationFile })
	for index := range previews {
		// The stage names a managed file from the .launchdarkly directory.
		// The preview names it from the repository root, as a source file.
		previews[index].Path = path.Join(syncdomain.RootDir, previews[index].Path)
	}
	return previews, nil
}

// filePreviews returns the staged files that the write changes, in the
// order of the stage. A file that keeps its content is left out.
func filePreviews(staged []stagedFile, include func(stagedFile) bool) []FilePreview {
	var previews []FilePreview
	for _, file := range staged {
		if file.verifyOnly || !include(file) {
			continue
		}
		if file.originalExists && bytes.Equal(file.original, file.replacement) {
			continue
		}
		previews = append(previews, FilePreview{
			Path: file.displayPath, Before: file.original, After: file.replacement, Exists: file.originalExists,
		})
	}
	return previews
}
