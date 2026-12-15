package adapter

import (
	"bytes"
	"fmt"
	"maps"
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
// in the order that List tries them. A variation takes the fields that the
// adapters treat as prompt text, so that the list and the sync agree.
var textCandidates = map[syncdomain.Kind][]string{
	syncdomain.KindVariation: variationTextFields,
	syncdomain.KindTool:      {"description"},
	syncdomain.KindSkill:     {"description", "markdown", "body", "instructions"},
}

// textCandidateNames names the text fields of a tool or a skill in a reason.
// A variation names the fields that the list checks for the item.
var textCandidateNames = map[syncdomain.Kind]string{
	syncdomain.KindTool:  "description",
	syncdomain.KindSkill: "description, markdown, or body",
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
// the resources of its collections, and fills the map of a string itself. A
// format with a default select lists the whole file as one item.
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
	if _, selectsStrings := registered.(stringSelector); selectsStrings {
		for index := range items {
			items[index].DefaultMap = items[index].Whole()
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
	if _, isText := root.Value.(string); isText {
		// A structured document whose root is a string is the text itself.
		item.Map, item.Reason = lister.fieldMapTo(textField(lister.kind), "$", root)
		return item
	}
	if body := root.Fields["body"]; body != nil && lister.kind != syncdomain.KindSkill {
		// A Markdown file that is not a SKILL.md file holds its text in the
		// body. A skill reads the body with its description.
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
		Select: keyedSelector(collection, id),
	}
	if collection != "constants" {
		return lister.object(item, resource), true
	}
	if _, isText := resource.Value.(string); !isText {
		// An object constant can hold a text field. A number, a list, or a
		// value that sync cannot read cannot. An object with a dynamic
		// entry has no value of its own, but its other fields stay
		// readable, so the list inspects them.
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

// keyedSelector returns the select path of a resource by id. The id is a
// JSON string, because the path parser reads a quoted key as JSON. A Go
// quote would write escapes, such as \x01, that the parser rejects.
func keyedSelector(collection, id string) string {
	// A string always encodes.
	encoded, _ := EncodeJSON(id, "", "")
	return fmt.Sprintf("%s[id=%s]", collection, encoded)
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

// candidates returns the text fields of an item, in the order that List
// tries them. An agent and a prompt have fields of their own. A constant or
// a whole file can hold either, so it takes every field.
func (lister lister) candidates(item ListItem) []string {
	if lister.kind != syncdomain.KindVariation {
		return textCandidates[lister.kind]
	}
	switch item.Kind {
	case "agent":
		return AgentTextFields
	case "prompt":
		return PromptTextFields
	default:
		return variationTextFields
	}
}

// object fills the map of an item from the first text field of an object
// that sync can write. A field that is present but that sync cannot write
// does not end the search, so a later field that holds a string wins. When
// no field can be synced, the first field gives the reason, because it is
// the field that the person most likely meant. A skill maps its description
// and its body.
func (lister lister) object(item ListItem, object *Node) ListItem {
	if lister.kind == syncdomain.KindSkill {
		return lister.skill(item, object)
	}
	var first *ListItem
	for _, name := range lister.candidates(item) {
		field := object.Fields[name]
		if field == nil {
			continue
		}
		candidate := item
		candidate.Map, candidate.Reason = lister.fieldMap(name, field)
		if candidate.CanSync() {
			return candidate
		}
		if first == nil {
			first = &candidate
		}
	}
	if first != nil {
		return *first
	}
	return lister.noTextField(item)
}

// skill fills the map of a skill from its description and from the first
// body field of the object that sync can write. A skill has both texts, so
// the command syncs both when the object has both. A link accepts a skill
// with one of them, so a field that sync cannot write stays out of the map
// when the other text can be synced, and a body field that sync cannot
// write does not end the search for a body. When no field can be synced,
// the first present field gives the reason.
func (lister lister) skill(item ListItem, object *Node) ListItem {
	item.Map = map[string]string{}
	var first *ListItem
	usable := func(target syncdomain.Field, name string, field *Node) bool {
		fieldMap, reason := lister.fieldMapTo(target, name, field)
		if reason == "" {
			maps.Copy(item.Map, fieldMap)
			return true
		}
		if first == nil {
			candidate := item
			candidate.Map, candidate.Reason = fieldMap, reason
			first = &candidate
		}
		return false
	}
	if description := object.Fields["description"]; description != nil {
		usable(syncdomain.FieldDescription, "description", description)
	}
	for _, name := range textCandidates[lister.kind][1:] {
		if field := object.Fields[name]; field != nil && usable(syncdomain.FieldMarkdown, name, field) {
			break
		}
	}
	if len(item.Map) != 0 {
		return item
	}
	if first != nil {
		return *first
	}
	item.Map = nil
	return lister.noTextField(item)
}

// noTextField gives an item the reason that its object has no text field.
// The reason names the fields that the list checked for the item.
func (lister lister) noTextField(item ListItem) ListItem {
	names, ok := textCandidateNames[lister.kind]
	if !ok {
		names = nameFields(lister.candidates(item))
	}
	item.Reason = fmt.Sprintf(
		"it has no %s field. Pass --map %s=<path> to name the field that holds the text.",
		names, textField(lister.kind),
	)
	return item
}

// nameFields joins field names for a reason, such as "prompt, system, or
// messages".
func nameFields(names []string) string {
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + ", or " + names[len(names)-1]
}

// fieldMap returns the map of one text field, and the reason when sync
// cannot write the field. The field fills the text field of the kind, or
// the messages of a variation.
func (lister lister) fieldMap(name string, field *Node) (map[string]string, string) {
	target := textField(lister.kind)
	if name == "messages" && lister.kind == syncdomain.KindVariation {
		target = syncdomain.FieldMessages
	}
	return lister.fieldMapTo(target, name, field)
}

// fieldMapTo returns the map of one field at name to target, and the reason
// when sync cannot write the field.
func (lister lister) fieldMapTo(target syncdomain.Field, name string, field *Node) (map[string]string, string) {
	fieldMap := map[string]string{string(target): name}
	switch {
	case field.Capability == CapabilityReadOnly && field.Reason != "":
		return fieldMap, field.Reason
	case target == syncdomain.FieldMessages:
		// ParseSource reads messages from a string or from the message list
		// that a framework call builds, and it accepts only the roles of a
		// completion. A JSON array or a dictionary list of role and content
		// pairs is a plain list, which it rejects.
		switch value := field.Value.(type) {
		case string:
			return fieldMap, ""
		case []syncdomain.Message:
			for _, message := range value {
				if !syncdomain.ValidMessageRole(message.Role) {
					return fieldMap, fmt.Sprintf(
						"its %s has the role %q, which sync does not accept. Use %s.",
						name, message.Role, nameFields(syncdomain.MessageRoles),
					)
				}
			}
			return fieldMap, ""
		}
		if field.Items == nil {
			return fieldMap, fmt.Sprintf("its %s are not a list of messages", name)
		}
		return fieldMap, fmt.Sprintf(
			"its %s are a plain list, and sync reads a message list only from a framework call. "+
				"Pass --map %s=<path> to name a field that holds a string.",
			name, syncdomain.FieldPrompt,
		)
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
