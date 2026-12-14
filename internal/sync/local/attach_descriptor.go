package local

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
)

// AttachToDescriptor adds a tool or a skill to the descriptor of a linked
// variation, and writes the file of the attachment. The descriptor keeps
// its comments when the list can be edited in place. It returns the paths
// that changed. The next sync pushes the new list to LaunchDarkly.
func (store Store) AttachToDescriptor(id syncdomain.ResourceID, attachment syncdomain.Attachment) ([]string, error) {
	descriptorPath, err := ReferencePath(id)
	if err != nil {
		return nil, err
	}
	target := filepath.Join(store.repositoryRoot, filepath.FromSlash(descriptorPath))
	if err := rejectSymlinkedPath(store.root, target); err != nil {
		return nil, err
	}
	original, err := os.ReadFile(target)
	if err != nil {
		return nil, fmt.Errorf("read descriptor %q: %w", descriptorPath, err)
	}
	current, err := decodeDescriptor(original, id)
	if err != nil {
		return nil, err
	}

	refs := current.Tools
	if attachment.Kind == syncdomain.AttachmentSkill {
		refs = current.Skills
	}
	var list []syncdomain.AttachmentRef
	if refs != nil {
		list = slices.Clone(*refs)
	}
	if !slices.ContainsFunc(list, func(ref syncdomain.AttachmentRef) bool { return ref.Key == attachment.Key() }) {
		list = append(list, syncdomain.AttachmentRef{Key: attachment.Key()})
	}
	toolsChanged, skillsChanged := attachment.Kind == syncdomain.AttachmentTool, attachment.Kind == syncdomain.AttachmentSkill
	tools, skills := list, list
	next := referenceWithRelationships(current, tools, toolsChanged, skills, skillsChanged)
	updated, err := updateDescriptorRelationships(original, tools, toolsChanged, skills, skillsChanged)
	if err == nil && !descriptorReadsBack(updated, id, next) {
		err = errRelationshipsShareLine
	}
	if errors.Is(err, errRelationshipsShareLine) {
		updated, err = RenderDescriptor(id, next)
	}
	if err != nil {
		return nil, fmt.Errorf("update descriptor %q: %w", descriptorPath, err)
	}

	var staged []stagedFile
	if !bytes.Equal(original, updated) {
		info, err := os.Stat(target)
		if err != nil {
			return nil, fmt.Errorf("inspect descriptor %q: %w", descriptorPath, err)
		}
		staged = append(staged, stagedFile{
			displayPath: descriptorPath, path: target, original: original, originalExists: true,
			replacement: updated, mode: info.Mode().Perm(),
		})
	}
	// The attachment gets its local file, as an attach to a managed
	// variation gives it, unless a descriptor of its own defines it.
	rendered, err := renderAttachmentFiles([]VariationFile{{
		ProjectKey: id.ProjectKey, Variation: syncdomain.Variation{Attachments: []syncdomain.Attachment{attachment}},
	}})
	if err != nil {
		return nil, err
	}
	attachmentFiles, err := store.prepareAttachmentFiles(rendered)
	if err != nil {
		return nil, err
	}
	staged = append(staged, attachmentFiles...)
	if err := replaceFiles(staged); err != nil {
		return nil, err
	}
	paths := make([]string, len(staged))
	for index := range staged {
		paths[index] = staged[index].displayPath
	}
	return paths, nil
}
