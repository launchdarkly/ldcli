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
//
// existing loads the attachments of the same kind that the variation has
// in LaunchDarkly. A descriptor without the list does not project that
// list, so the new list starts from them, and each of them gets its local
// file too. The push then keeps the attachments that the variation already
// had. A descriptor with the list does not call existing.
func (store Store) AttachToDescriptor(
	id syncdomain.ResourceID,
	attachment syncdomain.Attachment,
	existing func() ([]syncdomain.Attachment, error),
) ([]string, error) {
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
	files := []syncdomain.Attachment{attachment}
	if refs != nil {
		list = slices.Clone(*refs)
	} else {
		seed, err := existing()
		if err != nil {
			return nil, err
		}
		for _, item := range seed {
			if item.Kind == attachment.Kind && item.Key() != attachment.Key() {
				list = append(list, syncdomain.AttachmentRef{Key: item.Key()})
				files = append(files, item)
			}
		}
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
	// variation gives it, unless a descriptor of its own defines it. An
	// attachment that seeds the list gets its file the same way.
	rendered, err := renderAttachmentFiles([]VariationFile{{
		ProjectKey: id.ProjectKey, Variation: syncdomain.Variation{Attachments: files},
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
