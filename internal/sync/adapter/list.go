package adapter

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
)

// ListItem is one value of a source file that a link can select for a kind
// of resource.
type ListItem struct {
	// Kind names what the item is: agent, prompt, tool, constant, string
	// constant, or file.
	Kind string
	// ID is the id of the item, such as the variable name of a constant.
	ID string
	// Line is the first line of the item in the primary file, from 1. It is
	// 0 when the item is in another file.
	Line int
	// Select is the --select path of the item. It is "$" for a whole file.
	Select string
	// Map is the --map of the item, by field. A string constant maps the
	// text field of the kind to "$".
	Map map[string]string
	// Reason is empty when sync can write the item. Otherwise it says why
	// sync cannot, in the words of the adapter.
	Reason string
	// DefaultSelect reports that the format fills Select, so that the link
	// command can leave --select out.
	DefaultSelect bool
	// DefaultMap reports that the format fills Map, so that the link
	// command can leave --map out.
	DefaultMap bool
}

// CanSync reports whether sync can write the item.
func (item ListItem) CanSync() bool { return item.Reason == "" }

// Whole reports whether the item itself is the text, so that --map is
// optional.
func (item ListItem) Whole() bool {
	if len(item.Map) != 1 {
		return false
	}
	for _, path := range item.Map {
		return path == "$"
	}
	return false
}

// textCandidates are the fields that hold the text of a resource, by kind,
// in the order that List tries them.
var textCandidates = map[syncdomain.Kind][]string{
	syncdomain.KindVariation: {
		"instructions", "instruction", "prompt", "system_prompt", "system", "system_message", "messages", "template",
	},
	syncdomain.KindTool:  {"description"},
	syncdomain.KindSkill: {"markdown", "body", "instructions"},
}

// textCandidateNames names the text fields of a kind in a reason.
var textCandidateNames = map[syncdomain.Kind]string{
	syncdomain.KindVariation: "instructions, prompt, system, or messages",
	syncdomain.KindTool:      "description",
	syncdomain.KindSkill:     "markdown or body",
}

// listCollections are the collections of a code source that hold values of
// a kind, in the order that List shows them.
var listCollections = map[syncdomain.Kind][]string{
	syncdomain.KindVariation: {"agents", "prompts", "constants"},
	syncdomain.KindTool:      {"tools", "constants"},
	syncdomain.KindSkill:     {"constants"},
}

// List parses a source bundle and returns every value that a link of kind
// can select, with the --select and --map of each one. A code format lists
// the resources of its collections. A format with a default select lists the
// whole file as one item.
func List(bundle SourceBundle, format string, kind syncdomain.Kind) ([]ListItem, error) {
	registered, err := lookup(format)
	if err != nil {
		return nil, err
	}
	root, err := Parse(bundle, format)
	if err != nil {
		return nil, err
	}
	lister := lister{kind: kind, primary: bundle.Primary}
	defaultSelect, defaultMap := registered.Defaults(kind)
	if defaultSelect != "" {
		return []ListItem{lister.wholeFile(root, defaultSelect, defaultMap)}, nil
	}
	var items []ListItem
	for _, name := range listCollections[kind] {
		collection := root.Fields[name]
		if collection == nil {
			continue
		}
		for _, resource := range collection.Items {
			if item, ok := lister.resource(name, resource); ok {
				items = append(items, item)
			}
		}
	}
	return items, nil
}

type lister struct {
	kind    syncdomain.Kind
	primary Document
}

// wholeFile returns the item of a format whose select is the whole file. The
// id is the name in the front matter, or else the name of the file.
func (lister lister) wholeFile(root *Node, selectPath string, fieldMap map[string]string) ListItem {
	item := ListItem{
		Kind: "file", ID: filepath.Base(lister.primary.Path), Line: 1, Select: selectPath, Map: fieldMap,
		DefaultSelect: true, DefaultMap: len(fieldMap) != 0,
	}
	if frontMatter := root.Fields["frontmatter"]; frontMatter != nil {
		if name, ok := frontMatter.Fields["name"]; ok {
			if text, ok := name.Value.(string); ok && text != "" {
				item.ID = text
			}
		}
	}
	if len(fieldMap) != 0 {
		return item
	}
	if body := root.Fields["body"]; body != nil {
		// A Markdown file that is not a SKILL.md file holds its text in the
		// body.
		item.Map, item.Reason = lister.fieldMap("body", body)
		return item
	}
	return lister.object(item, root)
}

// resource returns the item of one resource of a collection. A constant
// that is not text and has no text field is not an item. The adapters list
// only the constants that they can read, so a computed constant, such as an
// f-string, is not in the tree.
func (lister lister) resource(collection string, resource *Node) (ListItem, bool) {
	id, _ := resource.Fields["id"].Value.(string)
	if id == "" {
		return ListItem{}, false
	}
	item := ListItem{
		Kind:   strings.TrimSuffix(collection, "s"),
		ID:     id,
		Line:   lister.line(resource),
		Select: fmt.Sprintf("%s[id=%q]", collection, id),
	}
	if collection != "constants" {
		return lister.object(item, resource), true
	}
	if resource.Value == nil {
		return ListItem{}, false
	}
	if _, isText := resource.Value.(string); !isText {
		// An object constant can hold a text field. A number or a list
		// cannot.
		if len(resource.Fields) <= 1 {
			return ListItem{}, false
		}
		return lister.object(item, resource), lister.hasCandidate(resource)
	}
	item.Kind, item.Map = "string constant", map[string]string{string(textField(lister.kind)): "$"}
	if resource.Capability == CapabilityReadOnly {
		item.Reason = resource.Reason
	}
	return item, true
}

// hasCandidate reports whether an object has a field that holds text.
func (lister lister) hasCandidate(object *Node) bool {
	for _, name := range textCandidates[lister.kind] {
		if object.Fields[name] != nil {
			return true
		}
	}
	return false
}

// object fills the map of an item from the first text field of an object.
func (lister lister) object(item ListItem, object *Node) ListItem {
	for _, name := range textCandidates[lister.kind] {
		field := object.Fields[name]
		if field == nil {
			continue
		}
		item.Map, item.Reason = lister.fieldMap(name, field)
		return item
	}
	item.Reason = fmt.Sprintf(
		"it has no %s field. Pass --map %s=<path> to name the field that holds the text.",
		textCandidateNames[lister.kind], textField(lister.kind),
	)
	return item
}

// fieldMap returns the map of one text field, and the reason when sync
// cannot write the field.
func (lister lister) fieldMap(name string, field *Node) (map[string]string, string) {
	target := textField(lister.kind)
	if name == "messages" && lister.kind == syncdomain.KindVariation {
		target = syncdomain.FieldMessages
	}
	fieldMap := map[string]string{string(target): name}
	switch {
	case field.Capability == CapabilityReadOnly && field.Reason != "":
		return fieldMap, field.Reason
	case target == syncdomain.FieldMessages:
		if field.Items == nil {
			return fieldMap, fmt.Sprintf("its %s are not a list of messages", name)
		}
		return fieldMap, ""
	case field.Value == nil:
		if field.Reason != "" {
			return fieldMap, field.Reason
		}
		return fieldMap, fmt.Sprintf("sync cannot read its %s statically", name)
	}
	if _, isText := field.Value.(string); !isText {
		return fieldMap, fmt.Sprintf("its %s is not a string", name)
	}
	return fieldMap, ""
}

// line returns the first line of a resource in the primary file, from 1, or
// 0 when the resource is in another file or has no span. A constant records
// the span of its declaration on its id field, because the resource itself
// spans the value, and the value of an alias is the literal of its origin.
func (lister lister) line(resource *Node) int {
	node := resource
	if id := resource.Fields["id"]; id != nil && (id.Start > 0 || id.End > 0) {
		node = id
	}
	if node.File != "" && node.File != lister.primary.Path {
		return 0
	}
	if node.Start <= 0 && node.End <= 0 {
		return 0
	}
	start := min(node.Start, len(lister.primary.Data))
	return bytes.Count(lister.primary.Data[:start], []byte("\n")) + 1
}
