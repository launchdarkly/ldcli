package local

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncadapter "github.com/launchdarkly/ldcli/internal/sync/adapter"
)

// SourceReplacement is one descriptor-backed resource update.
type SourceReplacement struct {
	ID         syncdomain.ResourceID
	Reference  Reference
	Projection syncdomain.Projection
	// ExpectedFingerprint is the mapped source state from the reviewed plan.
	ExpectedFingerprint string
	// ExpectedProjection supplies reviewed values for unreadable fields.
	ExpectedProjection syncdomain.Projection
	// ExpectedIndexedSelections identifies the indexed items from the reviewed plan.
	ExpectedIndexedSelections []syncdomain.IndexedSelection
	// RelationshipAttachments supplies content for a relationship that a pull
	// adds when the project has no local definition.
	RelationshipAttachments []syncdomain.Attachment
}

// ReplaceSources applies checked edits to each selected repository source.
// Every replacement in one call is one unit: one byte snapshot per file, one
// edit pass per file, and one atomic replacement of every changed file.
func (store Store) ReplaceSources(replacements []SourceReplacement) ([]string, error) {
	// The descriptors that the mapping check read are verified again at the
	// commit, so a descriptor that another process retargets after the
	// check does not reach a write of the file that it named before.
	guards := make(map[string]stagedFile)
	for _, replacement := range replacements {
		guard, err := store.checkDescriptorMapping(replacement)
		if err != nil {
			return nil, err
		}
		guards[guard.path] = guard
	}
	staged, err := store.prepareSourceReplacements(replacements)
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(staged))
	for index := range staged {
		paths[index] = staged[index].displayPath
		delete(guards, staged[index].path)
	}
	for _, path := range slices.Sorted(maps.Keys(guards)) {
		staged = append(staged, guards[path])
	}
	if err := replaceFiles(staged); err != nil {
		return nil, err
	}
	return paths, nil
}

// CheckSources verifies grouped source edits without writing files.
func (store Store) CheckSources(replacements []SourceReplacement) error {
	_, err := store.prepareSourceReplacements(replacements)
	return err
}

// prepareSourceReplacements plans, applies, and verifies every edit in
// memory, and then stages each changed file.
func (store Store) prepareSourceReplacements(replacements []SourceReplacement) ([]stagedFile, error) {
	// Two descriptors can name one file two ways, for example through a
	// link, so every map here is keyed by the resolved path of the file.
	before := newSourceSnapshot(store.repositoryRoot)
	edits := make(map[string][]syncadapter.TextEdit)
	// writers has the resources whose edits touch each file, in the order of
	// the replacements, so that the review can put the file on their rows.
	writers := make(map[string][]syncdomain.ResourceID)
	for _, replacement := range replacements {
		bundle, err := before.bundle(replacement.Reference)
		if err != nil {
			return nil, err
		}
		planned, err := planSourceEdits(bundle, replacement)
		if err != nil {
			return nil, err
		}
		for _, edit := range planned {
			key, err := before.key(edit.File)
			if err != nil {
				return nil, err
			}
			edits[key] = append(edits[key], edit)
			if !slices.Contains(writers[key], replacement.ID) {
				writers[key] = append(writers[key], replacement.ID)
			}
		}
	}

	updated := make(map[string]syncadapter.Document, len(edits))
	for key, fileEdits := range edits {
		document := before.documents[key]
		data, err := applySourceEdits(document.Path, document.Data, fileEdits)
		if err != nil {
			return nil, err
		}
		updated[key] = syncadapter.Document{Path: document.Path, Data: data}
	}
	after := before.withUpdates(updated)
	if err := verifyTargetProjections(after, replacements); err != nil {
		return nil, err
	}
	bindings, err := store.sourceBindings()
	if err != nil {
		return nil, err
	}
	if err := verifyOtherBindings(before, after, updated, replacements, bindings); err != nil {
		return nil, err
	}
	if err := verifyUnlinkedResources(before, after, updated, replacements, bindings); err != nil {
		return nil, err
	}

	var staged []stagedFile
	for _, key := range slices.Sorted(maps.Keys(updated)) {
		original := before.documents[key]
		next, err := store.stageSourceDocument(before.names[key], original.Data, updated[key].Data)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(next.original, next.replacement) {
			next.resources = writers[key]
			staged = append(staged, next)
		}
	}
	for _, replacement := range replacements {
		next, changed, err := store.prepareDescriptorRelationshipReplacement(replacement)
		if err != nil {
			return nil, err
		}
		if changed {
			next.resources = []syncdomain.ResourceID{replacement.ID}
			staged = append(staged, next)
		}
	}
	missingAttachments, err := store.prepareMissingRelationshipAttachments(replacements)
	if err != nil {
		return nil, err
	}
	return append(staged, missingAttachments...), nil
}

// checkDescriptorMapping proves that the descriptor still names the reviewed
// file, format, selection, and map, because the edits follow the reviewed
// reference. The tools and skills lists have their own check. Only a write
// runs it: CheckSources runs before a link writes its descriptor. It returns
// the descriptor as a verify-only file, so that the commit makes sure that
// the checked content is still there.
func (store Store) checkDescriptorMapping(replacement SourceReplacement) (stagedFile, error) {
	descriptorPath, err := ReferencePath(replacement.ID)
	if err != nil {
		return stagedFile{}, err
	}
	changed := syncdomain.NewProblem(
		syncdomain.ErrorStateChanged, "the source descriptor changed after review", "Run sync again.",
	).WithResource(replacement.ID).WithFile(descriptorPath, 0, 0)
	target := filepath.Join(store.repositoryRoot, filepath.FromSlash(descriptorPath))
	data, err := os.ReadFile(target)
	if err != nil {
		return stagedFile{}, syncdomain.WrapProblem(changed, err)
	}
	current, err := decodeDescriptor(data, replacement.ID)
	if err != nil {
		return stagedFile{}, syncdomain.WrapProblem(changed, err)
	}
	mappingChanged, err := store.descriptorMappingChanged(replacement, current)
	if err != nil {
		return stagedFile{}, err
	}
	if mappingChanged {
		return stagedFile{}, changed
	}
	return stagedFile{
		displayPath: descriptorPath, path: target, original: data, originalExists: true, verifyOnly: true,
	}, nil
}

// descriptorMappingChanged reports whether a descriptor read from disk names
// another file, format, selection, or map than the reviewed reference.
func (store Store) descriptorMappingChanged(replacement SourceReplacement, current Reference) (bool, error) {
	// A reviewed reference can carry the defaults of its format implicitly,
	// and the descriptor on disk always reads back normalized.
	reviewed, err := syncadapter.NormalizeReference(replacement.ID, replacement.Reference)
	if err != nil {
		return false, err
	}
	if len(current.Map) == 0 {
		// A descriptor of a code format can leave out the map. The review
		// resolved it from the source, so the check resolves it the same way.
		bundle, err := ReadSourceBundle(store.repositoryRoot, current)
		if err != nil {
			return false, err
		}
		if current, err = syncadapter.ResolveReference(bundle, replacement.ID, current); err != nil {
			return false, err
		}
	}
	reviewedDigest, err := syncdomain.ReferenceDigest(reviewed)
	if err != nil {
		return false, err
	}
	digest, err := syncdomain.ReferenceDigest(current)
	if err != nil {
		return false, err
	}
	return digest != reviewedDigest, nil
}

// planSourceEdits proves that the source still has the reviewed state, and
// returns the direct edits that give it the desired projection.
func planSourceEdits(bundle syncadapter.SourceBundle, replacement SourceReplacement) ([]syncadapter.TextEdit, error) {
	file := replacement.Reference.File
	current, indexedSelections, err := syncadapter.ParseSourceWithSelections(bundle, replacement.ID, replacement.Reference)
	if err != nil {
		return nil, publicationProblem(file, "source cannot be updated safely", "Change the source to a supported static form.", err)
	}
	if replacement.ExpectedIndexedSelections != nil &&
		!slices.Equal(replacement.ExpectedIndexedSelections, indexedSelections) {
		return nil, syncdomain.NewProblem(
			syncdomain.ErrorIndexedSelectionChanged,
			"an indexed source selection changed after review",
			"Run sync again. Use a keyed selector when the item has a stable key.",
		).WithResource(replacement.ID).WithFile(file, 0, 0)
	}
	if replacement.ExpectedProjection != nil {
		if current, err = alignProjection(current, replacement.ExpectedProjection); err != nil {
			return nil, err
		}
		if current, err = syncdomain.FillReadOnlyFields(current, replacement.ExpectedProjection); err != nil {
			return nil, err
		}
	}
	fingerprint, err := syncdomain.FingerprintProjection(replacement.ID, current)
	if err != nil {
		return nil, err
	}
	if replacement.ExpectedFingerprint != "" && fingerprint != replacement.ExpectedFingerprint {
		return nil, syncdomain.NewProblem(
			syncdomain.ErrorStateChanged, "mapped source fields changed after review", "Run sync again.",
		).WithResource(replacement.ID).WithFile(file, 0, 0)
	}
	result, err := syncadapter.UpdateSource(bundle, replacement.ID, replacement.Reference, replacement.Projection)
	if err != nil {
		return nil, err
	}
	var edits []syncadapter.TextEdit
	for _, field := range slices.Sorted(maps.Keys(result.Fields)) {
		update := result.Fields[field]
		if update.Capability != syncadapter.CapabilityDirect {
			return nil, syncdomain.NewProblem(
				syncdomain.ErrorFieldReadOnly,
				fmt.Sprintf("field %q is read-only: %s", field, update.Reason),
				"Change the field to a directly writable form.",
			).WithResource(replacement.ID).WithFile(file, 0, 0)
		}
		edits = append(edits, update.Edits...)
	}
	return edits, nil
}

// verifyTargetProjections reparses every updated source and proves that it
// has the desired values.
func verifyTargetProjections(after *sourceSnapshot, replacements []SourceReplacement) error {
	for _, replacement := range replacements {
		reference, err := referenceWithProjectedRelationships(replacement.Reference, replacement.Projection)
		if err != nil {
			return err
		}
		bundle, err := after.bundle(reference)
		if err != nil {
			return err
		}
		actual, err := syncadapter.ParseSource(bundle, replacement.ID, reference)
		if err != nil {
			return fmt.Errorf("verify updated %s: %w", replacement.ID.Label(), err)
		}
		if actual, err = alignProjection(actual, replacement.Projection); err != nil {
			return err
		}
		// A descriptor keeps its tools and skills sorted, and LaunchDarkly
		// lists them in its own order, so the lists compare as sets.
		if !syncdomain.ProjectionIncludes(withSortedRelationships(actual), withSortedRelationships(replacement.Projection)) {
			return fmt.Errorf("updated projection does not match %s", replacement.ID.Label())
		}
	}
	return nil
}

// withSortedRelationships returns a variation projection whose tools and
// skills lists are sorted. Another projection is returned as it is.
func withSortedRelationships(projection syncdomain.Projection) syncdomain.Projection {
	variation, ok := projection.(syncdomain.VariationProjection)
	if !ok {
		return projection
	}
	if variation.Tools != nil {
		tools := slices.Sorted(slices.Values(*variation.Tools))
		variation.Tools = &tools
	}
	if variation.Skills != nil {
		skills := slices.Sorted(slices.Values(*variation.Skills))
		variation.Skills = &skills
	}
	return variation
}

// verifyOtherBindings proves that no other descriptor that reads an edited
// file sees a different projection after the edits.
func verifyOtherBindings(
	before, after *sourceSnapshot,
	updated map[string]syncadapter.Document,
	replacements []SourceReplacement,
	bindings []sourceBinding,
) error {
	targets := make(map[syncdomain.ResourceID]struct{}, len(replacements))
	for _, replacement := range replacements {
		targets[replacement.ID] = struct{}{}
	}
	for _, binding := range bindings {
		if _, target := targets[binding.id]; target {
			continue
		}
		bundle, err := before.bundle(binding.reference)
		if err != nil {
			// A source that sync cannot read has no projection to keep.
			continue
		}
		shared, touches := before.touchedFile(bundle, updated)
		if !touches {
			continue
		}
		// A descriptor without a map gets its map from the source before the
		// edits, as a compile of it does.
		reference, err := syncadapter.ResolveReference(bundle, binding.id, binding.reference)
		if err != nil {
			continue
		}
		previous, err := syncadapter.ParseSource(bundle, binding.id, reference)
		if err != nil {
			continue
		}
		bundle, err = after.bundle(binding.reference)
		if err != nil {
			return sharedSourceProblem(binding, shared)
		}
		next, err := syncadapter.ParseSource(bundle, binding.id, reference)
		if err != nil || !sameProjection(binding.id, previous, next) {
			return sharedSourceProblem(binding, shared)
		}
	}
	return nil
}

// verifyUnlinkedResources proves that no agent, prompt, or tool that reads
// an edited code file changes with the edit unless a replacement targets it.
// A pull into a module constant that two agents share would change the agent
// that nobody linked, and no descriptor would catch that, so the write stops
// and names the agent. The check reads each edited file, and each file of a
// replacement or a descriptor that imports an edited file, with its imports,
// so that a constant in an edited module reaches the agents that import it.
func verifyUnlinkedResources(
	before, after *sourceSnapshot,
	updated map[string]syncadapter.Document,
	replacements []SourceReplacement,
	bindings []sourceBinding,
) error {
	checks := make(map[string]Reference, len(updated))
	for key, document := range updated {
		if reference, ok := codeReference(document.Path, ""); ok {
			checks[key] = reference
		}
	}
	importers := make([]Reference, 0, len(replacements)+len(bindings))
	for _, replacement := range replacements {
		importers = append(importers, replacement.Reference)
	}
	for _, binding := range bindings {
		importers = append(importers, binding.reference)
	}
	for _, importer := range importers {
		reference, ok := codeReference(importer.File, importer.Format)
		if !ok {
			continue
		}
		key, err := before.key(reference.File)
		if err != nil {
			continue
		}
		if _, checked := checks[key]; checked {
			continue
		}
		bundle, err := before.bundle(reference)
		if err != nil {
			continue
		}
		if _, touches := before.touchedFile(bundle, updated); touches {
			checks[key] = reference
		}
	}
	for _, key := range slices.Sorted(maps.Keys(checks)) {
		reference := checks[key]
		previous, err := viewSourceFile(before, reference)
		if err != nil {
			continue
		}
		next, err := viewSourceFile(after, reference)
		if err != nil {
			continue
		}
		// A resource that a replacement writes changes by design. A
		// resource that a descriptor links has verifyOtherBindings to
		// guard its mapped fields, and its owner can change the rest.
		linked := selectedResources(before, previous.root, key, linkedReferences(replacements, bindings))
		for _, collection := range slices.Sorted(maps.Keys(previous.root.Fields)) {
			if collection == "constants" || next.root.Fields[collection] == nil {
				continue
			}
			for index, item := range previous.root.Fields[collection].Items {
				id, ok := resourceIDOf(item)
				if !ok || linked[item] {
					continue
				}
				after := resourceAfter(next.root.Fields[collection], previous.root.Fields[collection], index, id)
				if after == nil || previous.snapshot(item) == next.snapshot(after) {
					continue
				}
				selector := fmt.Sprintf("%s[id=%q]", collection, id)
				return syncdomain.NewProblem(
					syncdomain.ErrorSourceShared,
					fmt.Sprintf("%s in %s also reads the edited value, so this change would change it too", selector, reference.File),
					fmt.Sprintf("Give the linked resource its own constant, or link %s too, so that both sync.", selector),
				).WithFile(reference.File, 0, 0)
			}
		}
	}
	return nil
}

// codeReference returns a reference to a file of a code format. An empty
// format comes from the extension of the file.
func codeReference(file, format string) (Reference, bool) {
	if format == "" {
		inferred, err := syncadapter.InferFormat(syncdomain.ResourceID{}, file)
		if err != nil {
			return Reference{}, false
		}
		format = inferred
	}
	if !codeResourceFormat(format) {
		return Reference{}, false
	}
	return Reference{File: file, Format: format}, true
}

// resourceView is one parse of a file with its imports, and what the
// snapshot of a resource in it needs: the bytes of each file that a node
// spans, and the value of each constant that a dynamic expression can read.
type resourceView struct {
	root   *syncadapter.Node
	source *sourceSnapshot
	// constants holds the snapshot of each constant of the file and of its
	// imports, by the file and the span of the literal of the constant,
	// which is how an expression refers to a constant.
	constants map[syncadapter.ConstantReference]string
}

// viewSourceFile parses a file of a snapshot with the imports that its
// format reports, so that an imported constant has its value. The constants
// of the file and of each import are recorded by file and span.
func viewSourceFile(snapshot *sourceSnapshot, reference Reference) (resourceView, error) {
	bundle, err := snapshot.bundle(reference)
	if err != nil {
		return resourceView{}, err
	}
	root, err := syncadapter.Parse(bundle, reference.Format)
	if err != nil {
		return resourceView{}, err
	}
	view := resourceView{root: root, source: snapshot, constants: map[syncadapter.ConstantReference]string{}}
	view.recordConstants(root, reference.File)
	for _, path := range slices.Sorted(maps.Keys(bundle.Dependencies)) {
		dependency, ok := codeReference(path, "")
		if !ok {
			continue
		}
		parsed, err := syncadapter.ParseDocument(bundle.Dependencies[path], dependency.Format)
		if err != nil {
			continue
		}
		view.recordConstants(parsed, path)
	}
	return view, nil
}

// recordConstants records the snapshot of each constant of a parsed file by
// the file and the span of its literal. A constant whose node names no file
// is in file.
func (view resourceView) recordConstants(root *syncadapter.Node, file string) {
	constants := root.Fields["constants"]
	if constants == nil {
		return
	}
	plain := resourceView{source: view.source}
	for _, item := range constants.Items {
		reference, ok := syncadapter.ReferenceTo(item)
		if !ok {
			continue
		}
		if reference.File == "" {
			reference.File = file
		}
		if _, seen := view.constants[reference]; !seen {
			view.constants[reference] = plain.snapshot(item)
		}
	}
}

// linkedReferences returns the reference of each replacement and of each
// descriptor in the repository.
func linkedReferences(replacements []SourceReplacement, bindings []sourceBinding) []Reference {
	references := make([]Reference, 0, len(replacements)+len(bindings))
	for _, replacement := range replacements {
		references = append(references, replacement.Reference)
	}
	for _, binding := range bindings {
		references = append(references, binding.reference)
	}
	return references
}

// selectedResources returns the resources of a parsed file that the
// references select or map. A selector such as agents[0], agents[name="A"],
// or agents[id="a"].instructions resolves to a node of a resource, so the
// check resolves each selector against the tree instead of comparing its
// text. A selector above the resources, such as $, reaches a resource
// through a mapped path, so each mapped path resolves too.
func selectedResources(before *sourceSnapshot, root *syncadapter.Node, key string, references []Reference) map[*syncadapter.Node]bool {
	selected := make(map[*syncadapter.Node]bool)
	for _, reference := range references {
		fileKey, err := before.key(reference.File)
		if err != nil || fileKey != key {
			continue
		}
		node, err := root.Resolve(reference.Select)
		if err != nil {
			continue
		}
		nodes := []*syncadapter.Node{node}
		for _, path := range reference.Map {
			if mapped, err := node.Resolve(path); err == nil {
				nodes = append(nodes, mapped)
			}
		}
		for _, collection := range root.Fields {
			for _, item := range collection.Items {
				for _, node := range nodes {
					if containsNode(item, node) {
						selected[item] = true
					}
				}
			}
		}
	}
	return selected
}

// resourceAfter returns the resource of the edited file that was the
// resource at index of the collection before the edit. An edit to a
// constant moves no resource, so a collection of the same length pairs its
// resources by position, and a resource whose id came from the constant
// still has a partner. A collection of another length pairs by id.
func resourceAfter(next, previous *syncadapter.Node, index int, id string) *syncadapter.Node {
	if len(next.Items) == len(previous.Items) {
		return next.Items[index]
	}
	return itemWithID(next, id)
}

// containsNode reports whether node is root or a node below it.
func containsNode(root, node *syncadapter.Node) bool {
	return containsNodeFrom(root, node, map[*syncadapter.Node]bool{})
}

func containsNodeFrom(root, node *syncadapter.Node, visited map[*syncadapter.Node]bool) bool {
	if root == nil || visited[root] {
		return false
	}
	if root == node {
		return true
	}
	visited[root] = true
	for _, child := range root.Fields {
		if containsNodeFrom(child, node, visited) {
			return true
		}
	}
	for _, child := range root.Items {
		if containsNodeFrom(child, node, visited) {
			return true
		}
	}
	return false
}

// codeResourceFormat reports whether a format has agents, prompts, and tools
// that a shared constant can change.
func codeResourceFormat(format string) bool {
	return format == "python" || format == "typescript" || format == "javascript"
}

// resourceIDOf returns the id of a resource node.
func resourceIDOf(item *syncadapter.Node) (string, bool) {
	if item == nil || item.Fields == nil || item.Fields["id"] == nil {
		return "", false
	}
	id, ok := item.Fields["id"].Value.(string)
	return id, ok
}

// itemWithID finds the resource with id in a collection.
func itemWithID(collection *syncadapter.Node, id string) *syncadapter.Node {
	for _, item := range collection.Items {
		if itemID, ok := resourceIDOf(item); ok && itemID == id {
			return item
		}
	}
	return nil
}

// snapshot renders the values of a resource, so that two parses of a file
// compare on content and not on byte positions. It records every readable
// value at any depth, so that a value below a field with no value of its
// own, such as a model_settings call or a list with a dynamic entry, still
// compares. A value that sync cannot read compares by its source text and
// by the values of the constants that it reads.
func (view resourceView) snapshot(item *syncadapter.Node) string {
	values := make(map[string]any)
	view.collect(item, "", values, map[*syncadapter.Node]bool{})
	encoded, err := json.Marshal(values)
	if err != nil {
		return fmt.Sprint(values)
	}
	return string(encoded)
}

// collect records the value of node at path, or the values below it when
// it has none.
func (view resourceView) collect(node *syncadapter.Node, path string, values map[string]any, visited map[*syncadapter.Node]bool) {
	if node == nil || visited[node] {
		return
	}
	visited[node] = true
	if node.Value != nil {
		values[path] = node.Value
		return
	}
	if len(node.Fields) == 0 && len(node.Items) == 0 {
		values[path] = view.expression(node)
		return
	}
	for _, name := range slices.Sorted(maps.Keys(node.Fields)) {
		view.collect(node.Fields[name], path+"."+name, values, visited)
	}
	for index, child := range node.Items {
		view.collect(child, fmt.Sprintf("%s[%d]", path, index), values, visited)
	}
}

// expression renders a value that sync cannot read, such as an f-string, a
// sum, or a call: the text of its span, its reason, and the value of each
// constant that the adapter resolved in it. The text of such an expression
// stays the same when a constant that it reads changes, so the values of
// the constants make the change visible. A reference that matches no
// constant is dropped.
func (view resourceView) expression(node *syncadapter.Node) map[string]any {
	rendered := map[string]any{"text": view.text(node), "reason": node.Reason}
	var uses []string
	for _, reference := range node.References {
		if reference.File == "" {
			reference.File = node.File
		}
		if value, ok := view.constants[reference]; ok {
			uses = append(uses, value)
		}
	}
	if len(uses) != 0 {
		rendered["uses"] = uses
	}
	return rendered
}

// text returns the source text that a node spans, or an empty string when
// the node has no span or the file is not in the snapshot.
func (view resourceView) text(node *syncadapter.Node) string {
	if view.source == nil || node.File == "" || node.End <= node.Start {
		return ""
	}
	document, err := view.source.document(node.File)
	if err != nil || node.End > len(document.Data) {
		return ""
	}
	return string(document.Data[node.Start:node.End])
}

// sharedSourceProblem explains that another variation reads the edited file
// named shared, directly or through an import, so the edit would change that
// variation too.
func sharedSourceProblem(binding sourceBinding, shared string) error {
	selected := binding.reference.File
	if binding.reference.Select != "" {
		selected = binding.reference.Select + " in " + selected
	}
	source := selected
	if shared != binding.reference.File {
		source = shared + " through " + selected
	}
	return syncdomain.NewProblem(
		syncdomain.ErrorSourceShared,
		fmt.Sprintf("%s also reads %s, so this change would change it too", binding.id.Label(), source),
		"Give each variation its own source, such as its own constant, or give both variations the same owner.",
	).WithFile(shared, 0, 0)
}

// touchedFile returns the first file, in read order, that a bundle reads and
// that is updated: the primary file, then each dependency in name order.
// updated is keyed by resolved path.
func (snapshot *sourceSnapshot) touchedFile(bundle syncadapter.SourceBundle, updated map[string]syncadapter.Document) (string, bool) {
	files := append([]string{bundle.Primary.Path}, slices.Sorted(maps.Keys(bundle.Dependencies))...)
	for _, file := range files {
		if key, err := snapshot.key(file); err == nil {
			if _, ok := updated[key]; ok {
				return file, true
			}
		}
	}
	return "", false
}

// sourceSnapshot is one read of each repository file that a publication
// touches. Every replacement reads the same bytes of a file, so two
// replacements cannot stage two versions of one file. The documents are
// keyed by resolved path, so two names of one file share one read.
type sourceSnapshot struct {
	root      string
	documents map[string]syncadapter.Document
	// names holds each name that a descriptor gave a file, by resolved
	// path, so the commit can check every name of a shared file.
	names map[string][]string
	// keys holds the resolved path of each name at the time of its first
	// read, so that a link retargeted after the snapshot cannot move the
	// edits of one file onto another before the commit checks the names.
	keys map[string]string
}

func newSourceSnapshot(root string) *sourceSnapshot {
	return &sourceSnapshot{
		root:      root,
		documents: make(map[string]syncadapter.Document),
		names:     make(map[string][]string),
		keys:      make(map[string]string),
	}
}

// key returns the resolved path of a repository file, which identifies the
// file however a descriptor names it. A name resolves once per snapshot.
func (snapshot *sourceSnapshot) key(file string) (string, error) {
	if key, ok := snapshot.keys[file]; ok {
		return key, nil
	}
	key, err := resolveSourcePath(snapshot.root, file)
	if err != nil {
		return "", err
	}
	snapshot.keys[file] = key
	return key, nil
}

func (snapshot *sourceSnapshot) document(file string) (syncadapter.Document, error) {
	key, err := snapshot.key(file)
	if err != nil {
		return syncadapter.Document{}, err
	}
	if document, ok := snapshot.documents[key]; ok {
		if !slices.Contains(snapshot.names[key], file) {
			snapshot.names[key] = append(snapshot.names[key], file)
		}
		return syncadapter.Document{Path: file, Data: document.Data}, nil
	}
	data, err := os.ReadFile(key)
	if err != nil {
		return syncadapter.Document{}, fmt.Errorf("read referenced file %q: %w", file, err)
	}
	generated, err := generatedTarget(snapshot.root, file, key, data)
	if err != nil {
		return syncadapter.Document{}, err
	}
	document := syncadapter.Document{Path: file, Data: data, ReadOnly: generated}
	snapshot.documents[key] = document
	snapshot.names[key] = []string{file}
	return document, nil
}

// read returns the bytes of a file that sync writes, so a generated file is
// a problem here and read-only as a dependency.
func (snapshot *sourceSnapshot) read(file string) ([]byte, error) {
	document, err := snapshot.document(file)
	if err != nil {
		return nil, err
	}
	if document.ReadOnly {
		return nil, generatedProblem(file)
	}
	return document.Data, nil
}

// bundle reads a primary source and its static dependencies from the snapshot.
func (snapshot *sourceSnapshot) bundle(reference Reference) (syncadapter.SourceBundle, error) {
	content, err := snapshot.read(reference.File)
	if err != nil {
		return syncadapter.SourceBundle{}, err
	}
	return sourceBundle(reference, content, snapshot.document)
}

// withUpdates returns a snapshot that serves the updated bytes of each edited
// file and the original bytes of every other file.
func (snapshot *sourceSnapshot) withUpdates(updated map[string]syncadapter.Document) *sourceSnapshot {
	documents := maps.Clone(snapshot.documents)
	maps.Copy(documents, updated)
	return &sourceSnapshot{root: snapshot.root, documents: documents, names: snapshot.names, keys: snapshot.keys}
}

// sourceBinding is one descriptor and the resource that it defines.
type sourceBinding struct {
	id        syncdomain.ResourceID
	reference Reference
}

// alignProjection converts a parsed variation projection to the mode of the
// projection that it is compared with.
func alignProjection(parsed, like syncdomain.Projection) (syncdomain.Projection, error) {
	variation, ok := parsed.(syncdomain.VariationProjection)
	expected, likeOK := like.(syncdomain.VariationProjection)
	if !ok || !likeOK {
		return parsed, nil
	}
	return variation.ForMode(expected.Mode)
}

// sourceBindings reads every descriptor in the repository.
func (store Store) sourceBindings() ([]sourceBinding, error) {
	files, err := SourceFiles(store.repositoryRoot)
	if err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(store.repositoryRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve repository root: %w", err)
	}
	fsys := workspaceFS{root: root}
	var bindings []sourceBinding
	for _, file := range files {
		id, ok := ParseReferencePath(file)
		if !ok {
			continue
		}
		reference, err := ReadDescriptor(fsys, file, id)
		if err != nil {
			// A descriptor that sync cannot read has no projection to keep,
			// as a source that it cannot read has none. A compile reports
			// the descriptor when it matters.
			continue
		}
		bindings = append(bindings, sourceBinding{id: id, reference: reference})
	}
	return bindings, nil
}

// stageSourceDocument stages one checked replacement of a repository file,
// which the descriptors name by each of names. It writes the regular file
// that the source path resolves to, which is the file that compile read, so a
// link inside the repository works on both paths.
func (store Store) stageSourceDocument(names []string, original, updated []byte) (stagedFile, error) {
	file := names[0]
	path, err := resolveSourcePath(store.repositoryRoot, file)
	if err != nil {
		return stagedFile{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return stagedFile{}, fmt.Errorf("inspect source file %q: %w", file, err)
	}
	multipleLinks, err := hasMultipleHardLinks(path, info)
	if err != nil {
		return stagedFile{}, fmt.Errorf("inspect source file links %q: %w", file, err)
	}
	if multipleLinks {
		return stagedFile{}, publicationProblem(file, "source has multiple hard links", "Use a file with one link.", nil)
	}
	// A link can point into a vendored or minified tree, so the resolved
	// path counts as well as the name in the descriptor.
	root, err := filepath.EvalSymlinks(store.repositoryRoot)
	if err != nil {
		return stagedFile{}, fmt.Errorf("resolve repository root: %w", err)
	}
	resolved, err := filepath.Rel(root, path)
	if err != nil {
		return stagedFile{}, fmt.Errorf("resolve source file %q: %w", file, err)
	}
	if generatedSource(file, original) || generatedSource(filepath.ToSlash(resolved), original) {
		return stagedFile{}, publicationProblem(file, "source is generated, vendored, or minified", "Link the authored source file.", nil)
	}
	return stagedFile{
		displayPath: file, path: path, original: original, originalExists: true,
		replacement: updated, mode: info.Mode().Perm(), sources: names, root: store.repositoryRoot,
	}, nil
}

// applySourceEdits applies the edits of one file from the highest offset to
// the lowest. It rejects an edit whose expected bytes changed, and edits that
// overlap.
func applySourceEdits(file string, original []byte, edits []syncadapter.TextEdit) ([]byte, error) {
	for _, edit := range edits {
		if edit.Start < 0 || edit.End < edit.Start || edit.End > len(original) {
			return nil, fmt.Errorf("invalid edit for %q", file)
		}
		if !bytes.Equal(original[edit.Start:edit.End], edit.Expected) {
			return nil, syncdomain.NewProblem(
				syncdomain.ErrorStateChanged, "source bytes changed after review", "Run sync again.",
			).WithFile(file, 0, 0)
		}
	}
	slices.SortStableFunc(edits, func(left, right syncadapter.TextEdit) int {
		if left.Start != right.Start {
			return right.Start - left.Start
		}
		return right.End - left.End
	})
	// Two edits that start at one offset, such as two inserts, have no
	// order, so they overlap as a shared range does.
	for index := 1; index < len(edits); index++ {
		if edits[index-1].Start < edits[index].End || edits[index-1].Start == edits[index].Start {
			return nil, syncdomain.NewProblem(
				syncdomain.ErrorOverlappingEdits, "source updates overlap", "Use mappings that own separate source values.",
			).WithFile(file, 0, 0)
		}
	}
	updated := bytes.Clone(original)
	for _, edit := range edits {
		updated = slices.Concat(updated[:edit.Start], edit.Replacement, updated[edit.End:])
	}
	return updated, nil
}

func sameProjection(id syncdomain.ResourceID, left, right syncdomain.Projection) bool {
	leftFingerprint, leftErr := syncdomain.FingerprintProjection(id, left)
	rightFingerprint, rightErr := syncdomain.FingerprintProjection(id, right)
	return leftErr == nil && rightErr == nil && leftFingerprint == rightFingerprint
}
