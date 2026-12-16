package adapter

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
)

// Resolve returns the node at a select or map path below root.
func (root *Node) Resolve(text string) (*Node, error) {
	node, _, err := root.resolve(text, "")
	return node, err
}

// indexedResolution is one index step on a resolved path: where it is, how
// long the collection was, and which item it chose.
type indexedResolution struct {
	path             string
	collectionLength int
	item             *Node
	// identity replaces the identity of the item when it is set. A positional
	// id uses the count of the resources that share its name, so a resource
	// added beside it changes the selection and an edit to it does not.
	identity any
}

// resolve returns the node at a path and the index steps that it took. scope
// names the path in the identity of each index step.
func (root *Node) resolve(text, scope string) (*Node, []indexedResolution, error) {
	path, err := parsePath(text)
	if err != nil {
		return nil, nil, err
	}
	if path.root {
		return root, nil, nil
	}
	current := root
	var indexes []indexedResolution
	for _, step := range path.steps {
		if step.index != nil {
			if !current.IsCollection() {
				return nil, nil, syncdomain.NewProblem(
					syncdomain.ErrorPathTypeMismatch,
					fmt.Sprintf("index %d needs a collection", *step.index),
					"Select a collection before this index.",
				)
			}
			if *step.index >= len(current.Items) {
				return nil, nil, syncdomain.NewProblem(
					syncdomain.ErrorIndexOutOfRange,
					fmt.Sprintf("index %d is out of range for collection of length %d", *step.index, len(current.Items)),
					"Use an index within the collection.",
				)
			}
			collectionLength := len(current.Items)
			current = current.Items[*step.index]
			indexes = append(indexes, indexedResolution{
				path:             fmt.Sprintf("%s#%d", scope, len(indexes)),
				collectionLength: collectionLength,
				item:             current,
			})
			continue
		}
		if current.Fields == nil {
			return nil, nil, syncdomain.NewProblem(
				syncdomain.ErrorPathTypeMismatch,
				fmt.Sprintf("%q does not contain fields", step.key),
				"Select an object before this field.",
			)
		}
		next, ok := current.Fields[step.key]
		if !ok {
			return nil, nil, syncdomain.NewProblem(
				syncdomain.ErrorPathNotFound,
				fmt.Sprintf("field %q was not found", step.key),
				"Update the select or map path."+pathsAt(current),
			)
		}
		current = next
		if len(step.filters) == 0 {
			continue
		}
		collection := current
		var matches []*Node
		for _, item := range current.Items {
			matched := true
			for _, filter := range step.filters {
				identity, ok := item.Fields[filter.key]
				if !ok {
					matched = false
					break
				}
				text, ok := identity.Value.(string)
				if !ok {
					return nil, nil, syncdomain.NewProblem(
						syncdomain.ErrorFilterTypeMismatch,
						fmt.Sprintf("selector field %q is not a string", filter.key),
						"Select a direct string identity field.",
					)
				}
				if text != filter.value {
					matched = false
					break
				}
			}
			if matched {
				matches = append(matches, item)
			}
		}
		selector := formatFilters(step.filters)
		switch len(matches) {
		case 0:
			return nil, nil, syncdomain.NewProblem(
				syncdomain.ErrorPathNotFound,
				fmt.Sprintf("selector %s matched no values", selector),
				noMatchSuggestion(step.key, collection),
			)
		case 1:
			current = matches[0]
			// A positional id, such as Agent or Agent#2, is the position of a
			// resource that has no name of its own, so the selection is as
			// fragile as an index and is recorded like one.
			if IsPositionalID(current) {
				indexes = append(indexes, indexedResolution{
					path:             fmt.Sprintf("%s#%d", scope, len(indexes)),
					collectionLength: len(collection.Items),
					item:             current,
					identity:         positionalIdentity(collection, current),
				})
			}
		default:
			return nil, nil, syncdomain.NewProblem(
				syncdomain.ErrorPathAmbiguous,
				fmt.Sprintf("selector %s matched %d values", selector, len(matches)),
				"Use a selector that matches one resource.",
			)
		}
	}
	return current, indexes, nil
}

// maxListedPaths is the most paths that a path problem lists.
const maxListedPaths = 10

// noMatchSuggestion tells the user what to select when a selector matches
// nothing. An empty framework collection of a code adapter means that the
// file has no resource of that kind that sync recognizes, for example an
// agent from a framework that the adapter does not read. Every other target,
// such as an empty JSON array, a Markdown document without headings, or a
// value that is not a collection, gets the paths at that level.
func noMatchSuggestion(collection string, node *Node) string {
	if node.IsCollection() && node.Framework && len(node.Items) == 0 {
		return fmt.Sprintf("The file has no %s that sync recognizes. "+
			"Sync reads %s from the calls of the supported frameworks and skips other calls, so one from another framework is not in the list. "+
			"To sync its text anyway, put the text in a string constant and select constants[id=\"NAME\"].",
			collection, collection)
	}
	return "Update the selector or restore the source value." + pathsAt(&Node{Fields: map[string]*Node{collection: node}})
}

// pathsAt names the paths that start at node, for a path problem. A
// collection gives a selector for each item that has an id, and an empty
// collection gives no path.
func pathsAt(node *Node) string {
	paths := pathList(node)
	if paths == "" {
		return ""
	}
	return " Paths at this level: " + paths + "."
}

// pathList joins the paths that start at node, at most maxListedPaths of them.
func pathList(node *Node) string {
	var paths []string
	for _, key := range slices.Sorted(maps.Keys(node.Fields)) {
		name := key
		if !isBareKey(key) {
			name = fmt.Sprintf("[%q]", key)
		}
		field := node.Fields[key]
		if !field.IsCollection() {
			paths = append(paths, name)
			continue
		}
		for _, item := range field.Items {
			if id, ok := item.Fields["id"]; ok {
				if text, ok := id.Value.(string); ok {
					paths = append(paths, fmt.Sprintf("%s[id=%q]", name, text))
				}
			}
		}
	}
	if len(paths) == 0 {
		return ""
	}
	more := ""
	if len(paths) > maxListedPaths {
		more = fmt.Sprintf(", and %d more", len(paths)-maxListedPaths)
		paths = paths[:maxListedPaths]
	}
	return strings.Join(paths, ", ") + more
}

// indexedSelections records the identity of each indexed item, so that a
// later sync can tell when the item at that position changed.
func indexedSelections(indexes []indexedResolution, selectedRoot *Node) ([]syncdomain.IndexedSelection, error) {
	selections := make([]syncdomain.IndexedSelection, 0, len(indexes))
	var ancestors []string
	for _, index := range indexes {
		identity := index.identity
		if identity == nil {
			identity = directSelectionIdentity(index.item)
		}
		if identity == nil {
			// Without scalar identity, bind the nearest selected resource root and prior indexed ancestors.
			identity = struct {
				Root      any      `json:"root"`
				Ancestors []string `json:"ancestors,omitempty"`
				Item      any      `json:"item"`
			}{
				Root:      stableNodeValue(selectedRoot, map[*Node]bool{}),
				Ancestors: slices.Clone(ancestors),
				Item:      stableNodeValue(index.item, map[*Node]bool{}),
			}
		}
		fingerprint, err := selectionFingerprint(identity)
		if err != nil {
			return nil, err
		}
		selections = append(selections, syncdomain.IndexedSelection{
			Path: index.path, CollectionLength: index.collectionLength, Fingerprint: fingerprint,
		})
		ancestors = append(ancestors, fingerprint)
	}
	return selections, nil
}

// positionalIdentity identifies a resource with a positional id by the name
// that it fell back to and the count of the resources in its collection that
// fell back to the same name.
func positionalIdentity(collection, item *Node) any {
	id, _ := item.Fields["id"].Value.(string)
	base, _, _ := strings.Cut(id, "#")
	siblings := 0
	for _, candidate := range collection.Items {
		if !IsPositionalID(candidate) {
			continue
		}
		if text, _ := candidate.Fields["id"].Value.(string); strings.HasPrefix(text, base) &&
			(len(text) == len(base) || text[len(base)] == '#') {
			siblings++
		}
	}
	return struct {
		Positional string `json:"positional"`
		Siblings   int    `json:"siblings"`
	}{Positional: base, Siblings: siblings}
}

func directSelectionIdentity(node *Node) any {
	if node == nil || node.Fields == nil {
		return nil
	}
	identity := map[string]any{}
	for _, key := range []string{"id", "name", "role", "type"} {
		field, ok := node.Fields[key]
		if !ok || !scalarValue(field.Value) {
			continue
		}
		// A positional id is a position, not an identity.
		if key == "id" && IsPositionalID(node) {
			continue
		}
		identity[key] = field.Value
	}
	if len(identity) == 0 {
		return nil
	}
	return identity
}

func scalarValue(value any) bool {
	switch value.(type) {
	case string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return true
	default:
		return false
	}
}

func stableNodeValue(node *Node, visited map[*Node]bool) any {
	if node == nil {
		return nil
	}
	if node.Value != nil {
		return node.Value
	}
	if visited[node] {
		return "<cycle>"
	}
	visited[node] = true
	defer delete(visited, node)
	if node.Fields != nil {
		value := make(map[string]any, len(node.Fields))
		for key, field := range node.Fields {
			value[key] = stableNodeValue(field, visited)
		}
		return value
	}
	if node.IsCollection() {
		value := make([]any, len(node.Items))
		for index, item := range node.Items {
			value[index] = stableNodeValue(item, visited)
		}
		return value
	}
	return nil
}

func selectionFingerprint(value any) (string, error) {
	canonical, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode indexed selection fingerprint: %w", err)
	}
	sum := sha256.Sum256(canonical)
	return fmt.Sprintf("sha256:%x", sum), nil
}

func formatFilters(filters []pathFilter) string {
	parts := make([]string, len(filters))
	for index, filter := range filters {
		parts[index] = fmt.Sprintf("%s=%q", filter.key, filter.value)
	}
	return strings.Join(parts, ",")
}

// CallOf returns the framework call that defines the resource a selector
// picks, such as openai-agent. A selector can pick a field inside the
// resource, so CallOf also looks for the resource that holds the node. It
// returns an empty string when no framework call defines the resource.
func (root *Node) CallOf(selector string) string {
	selected, err := root.Resolve(selector)
	if err != nil || selected == nil {
		return ""
	}
	if selected.Call != "" {
		return selected.Call
	}
	for _, collection := range root.Fields {
		for _, item := range collection.Items {
			if item.Call != "" && item.holds(selected, map[*Node]bool{}) {
				return item.Call
			}
		}
	}
	return ""
}

// holds reports whether node is the target or one of its descendants.
func (node *Node) holds(target *Node, visited map[*Node]bool) bool {
	if node == nil || visited[node] {
		return false
	}
	if node == target {
		return true
	}
	visited[node] = true
	for _, child := range node.Fields {
		if child.holds(target, visited) {
			return true
		}
	}
	for _, child := range node.Items {
		if child.holds(target, visited) {
			return true
		}
	}
	return false
}
