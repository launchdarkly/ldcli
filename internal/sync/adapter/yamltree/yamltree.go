// Package yamltree builds logical nodes from a YAML document, with the exact
// byte span of each scalar. The YAML adapter and Markdown front matter use it.
package yamltree

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	"github.com/launchdarkly/ldcli/internal/sync/adapter"
)

// Region is a YAML document, or part of one, and the byte offset of its first
// byte in the file that contains it.
type Region struct {
	Data        []byte
	StartOffset int
}

// ScalarSpan returns the byte span and the raw text of one scalar. flow
// is true inside a flow sequence or a flow mapping, where a comma or a closing
// bracket ends a plain scalar. parent is the indent of the node that holds
// the scalar, which bounds the content of a block scalar, or -1 for the root
// of a document. A plain scalar that spans lines has no exact span, so the
// caller treats it as read-only.
func ScalarSpan(region Region, node *yaml.Node, flow bool, parent int) (start, end int, raw string, exact bool, err error) {
	lines := bytes.SplitAfter(region.Data, []byte("\n"))
	if node.Line < 1 || node.Line > len(lines) || node.Column < 1 {
		return 0, 0, "", false, fmt.Errorf("cannot locate YAML scalar")
	}
	start = region.StartOffset
	for index := 0; index < node.Line-1; index++ {
		start += len(lines[index])
	}
	line := bytes.TrimRight(lines[node.Line-1], "\r\n")
	localStart := byteOffsetForColumn(line, node.Column)
	if localStart > len(line) {
		return 0, 0, "", false, fmt.Errorf("cannot locate YAML scalar")
	}
	rest := line[localStart:]
	switch {
	case len(rest) != 0 && (rest[0] == '\'' || rest[0] == '"'):
		var closed bool
		end, closed := yamlQuotedEnd(rest)
		raw, exact = string(rest[:end]), closed
	case len(rest) != 0 && (rest[0] == '|' || rest[0] == '>'):
		raw, exact = yamlBlockScalar(lines, node.Line-1, localStart, parent)
	default:
		raw = string(yamlPlainScalar(rest, flow))
		exact = raw == node.Value
	}
	start += localStart
	return start, start + len(raw), raw, exact, nil
}

// yamlBlockScalar returns the raw text of a block scalar: its header, such
// as "|" or ">-", and every content line up to the last line that has text.
// The content lines are the lines after the header that are blank or that
// are indented at least as far as the first line with text, or as far as
// the indentation indicator of the header says. A line that is not deeper
// than the parent of the scalar, such as the next key, ends the content.
// The blank lines after the last text belong to the chomping, not to the
// span. A header with keep chomping (+) is not exact, because the value
// then holds those blank lines, so the scalar stays read-only.
func yamlBlockScalar(lines [][]byte, headerLine, headerStart, parent int) (raw string, exact bool) {
	header := bytes.TrimRight(lines[headerLine], "\r\n")[headerStart:]
	explicit, keep := yamlBlockHeader(string(header))
	exact = !keep
	var buffer bytes.Buffer
	buffer.Write(header)
	contentIndent, lastText := -1, headerLine
	if explicit > 0 {
		contentIndent = yamlBlockIndent(parent, explicit)
	}
	for index := headerLine + 1; index < len(lines); index++ {
		text := bytes.TrimRight(lines[index], "\r\n")
		trimmed := bytes.TrimLeft(text, " ")
		if len(trimmed) == 0 {
			continue
		}
		indent := len(text) - len(trimmed)
		// The yaml library reads a root block scalar with text at column
		// zero as empty, so a line at column zero is never content.
		if indent == 0 || indent <= parent {
			break
		}
		if contentIndent < 0 {
			contentIndent = indent
		}
		if indent < contentIndent {
			break
		}
		lastText = index
	}
	for index := headerLine + 1; index <= lastText; index++ {
		// The newline that ends the line before this one is part of the
		// span, so the raw text has the exact bytes of the file.
		previous := lines[index-1]
		buffer.Write(previous[len(bytes.TrimRight(previous, "\r\n")):])
		buffer.Write(bytes.TrimRight(lines[index], "\r\n"))
	}
	return buffer.String(), exact
}

// yamlBlockHeader reads the indicators of a block scalar header, such as
// "|2-" or ">+ # note": the indentation indicator, or zero without one, and
// whether the chomping indicator is keep (+).
func yamlBlockHeader(header string) (explicit int, keep bool) {
	if at := strings.IndexByte(header, '#'); at >= 0 {
		header = header[:at]
	}
	for _, character := range strings.TrimSpace(header) {
		switch {
		case character >= '1' && character <= '9':
			explicit = int(character - '0')
		case character == '+':
			keep = true
		}
	}
	return explicit, keep
}

// yamlBlockIndent returns the content indent that an indentation indicator
// gives: the indent of the parent plus the indicator. The yaml library
// counts from zero for the root of a document.
func yamlBlockIndent(parent, explicit int) int {
	return max(parent, 0) + explicit
}

// yamlIndentStep returns the indent step of a document: the smallest indent
// of a line with text, or two for a document with no indented line.
func yamlIndentStep(data []byte) int {
	step := 0
	for _, line := range bytes.Split(data, []byte("\n")) {
		trimmed := bytes.TrimLeft(line, " ")
		if len(bytes.TrimSpace(trimmed)) == 0 || trimmed[0] == '#' {
			continue
		}
		indent := len(line) - len(trimmed)
		if indent > 0 && (step == 0 || indent < step) {
			step = indent
		}
	}
	if step == 0 {
		return 2
	}
	return step
}

// EncodeBlockScalar writes a value as a literal block scalar with the indent
// of the block scalar that it replaces: the indent that its indentation
// indicator gives, else the indent of its first line with text, else the
// indent of its parent plus the indent step of the document. parent is the
// indent of the node that holds the scalar. The chomping indicator follows
// the trailing newline of the value: none gives "-", one gives the default.
// A value with blank lines at its end, or with line breaks only, has no
// block form here. A value whose first line starts with spaces gets an
// indentation indicator, so that YAML keeps those spaces. A comment on the
// header stays, and the line ending of the document stays.
func EncodeBlockScalar(value, previous string, parent int, document []byte) ([]byte, error) {
	newline := "\n"
	if strings.Contains(previous, "\r\n") || !strings.Contains(previous, "\n") && bytes.Contains(document, []byte("\r\n")) {
		newline = "\r\n"
	}
	header, body, _ := strings.Cut(previous, "\n")
	comment := ""
	if at := strings.Index(header, "#"); at >= 0 {
		comment = " " + strings.TrimSpace(header[at:])
	}
	indent := strings.Repeat(" ", yamlBlockIndent(parent, yamlIndentStep(document)))
	if explicit, _ := yamlBlockHeader(header); explicit > 0 {
		indent = strings.Repeat(" ", yamlBlockIndent(parent, explicit))
	} else {
		for _, line := range strings.Split(body, "\n") {
			if strings.TrimSpace(line) != "" {
				indent = line[:len(line)-len(strings.TrimLeft(line, " "))]
				break
			}
		}
	}
	text := strings.TrimRight(value, "\n")
	chomp := ""
	switch {
	case text == "" && value != "":
		// An empty block reads as "", so the line breaks have no block
		// form that reads back.
		return nil, fmt.Errorf("a YAML block scalar cannot hold line breaks only")
	case len(value) == len(text):
		chomp = "-"
	case len(value) == len(text)+1:
	default:
		return nil, fmt.Errorf("a YAML block scalar cannot end with blank lines")
	}
	if strings.ContainsAny(text, "\r") {
		return nil, fmt.Errorf("a YAML block scalar cannot hold a carriage return")
	}
	if err := yamlTextError(text); err != nil {
		return nil, err
	}
	lines := strings.Split(text, "\n")
	indicator := ""
	for _, line := range lines {
		if line == "" {
			continue
		}
		if line[0] == ' ' {
			width := len(indent) - max(parent, 0)
			if width < 1 || width > 9 {
				return nil, fmt.Errorf("a YAML block scalar at this depth cannot start with spaces")
			}
			indicator = strconv.Itoa(width)
		}
		break
	}
	for index, line := range lines {
		if line != "" {
			lines[index] = indent + line
		}
	}
	return []byte("|" + indicator + chomp + comment + newline + strings.Join(lines, newline)), nil
}

func byteOffsetForColumn(line []byte, column int) int {
	offset := 0
	for current := 1; current < column && offset < len(line); current++ {
		_, width := utf8.DecodeRune(line[offset:])
		offset += width
	}
	return offset
}

// yamlQuotedEnd returns the length of the quoted scalar at the start of text,
// and whether its closing quote is on this line. A quoted scalar that
// continues on the next line has no exact span.
func yamlQuotedEnd(text []byte) (int, bool) {
	quote := text[0]
	for index := 1; index < len(text); index++ {
		switch {
		case quote == '"' && text[index] == '\\':
			index++
		case text[index] == quote && quote == '\'' && index+1 < len(text) && text[index+1] == '\'':
			index++
		case text[index] == quote:
			return index + 1, true
		}
	}
	return len(text), false
}

// yamlPlainScalar returns the plain scalar at the start of text. A space and
// a hash start a comment. In a flow collection, a comma or a closing bracket
// ends the scalar.
func yamlPlainScalar(text []byte, flow bool) []byte {
	end := len(text)
	if comment := bytes.Index(text, []byte(" #")); comment >= 0 {
		end = comment
	}
	if flow {
		if index := bytes.IndexAny(text[:end], ",]}"); index >= 0 {
			end = index
		}
	}
	return bytes.TrimRight(text[:end], " \t")
}

func quoteYAML(value, previous string) string {
	if strings.HasPrefix(previous, "'") {
		if strings.ContainsAny(value, "\r\n") {
			return quotedYAML(value)
		}
		return "'" + strings.ReplaceAll(value, "'", "''") + "'"
	}
	if strings.HasPrefix(previous, `"`) {
		return quotedYAML(value)
	}
	if value != "" && !strings.ContainsAny(value, ":\n\r#{}[],&*!|>'\"%@`") &&
		value == strings.TrimSpace(value) {
		var decoded any
		if yaml.Unmarshal([]byte(value), &decoded) == nil {
			if _, isString := decoded.(string); isString {
				return value
			}
		}
	}
	return quotedYAML(value)
}

// quotedYAML writes a double-quoted YAML string. JSON quoting is valid YAML,
// and the encoder keeps <, >, and & as they are.
func quotedYAML(value string) string {
	encoded, err := adapter.EncodeJSON(value, "", "")
	if err != nil {
		fallback, _ := json.Marshal(value)
		return string(fallback)
	}
	return string(encoded)
}

// EncodeString writes a string in the quoting style of the scalar that it
// replaces. It rejects characters that YAML cannot hold.
func EncodeString(value, previous string) ([]byte, error) {
	if err := yamlTextError(value); err != nil {
		return nil, err
	}
	return []byte(quoteYAML(value, previous)), nil
}

// yamlTextError reports the first character of value that YAML cannot hold.
// A line break and a tab are text.
func yamlTextError(value string) error {
	for _, character := range value {
		valid := character == '\n' || character == '\r' || character == '\t' ||
			character >= 0x20 && character <= 0xd7ff ||
			character >= 0xe000 && character <= 0xfffd ||
			character >= 0x10000 && character <= utf8.MaxRune
		if !valid || unicode.IsControl(character) && character != '\n' && character != '\r' && character != '\t' {
			return fmt.Errorf("YAML string contains unsupported character U+%04X", character)
		}
	}
	return nil
}

// Build builds the logical node of one YAML node. flow is true
// inside a flow sequence or a flow mapping.
func Build(data []byte, node *yaml.Node, offset int, flow bool) (*adapter.Node, error) {
	result, err := build(data, node, offset, flow, -1, map[*yaml.Node]bool{})
	// A document that is one block scalar has no key to indent from, and
	// its text can start at column zero, so it has no exact span.
	if err == nil && node.Kind == yaml.ScalarNode && yamlBlockStyle(node) {
		result.MarkReadOnly("a YAML document that is one block scalar is read-only")
	}
	return result, err
}

// yamlBlockStyle reports whether a scalar is a literal (|) or a folded (>)
// block scalar.
func yamlBlockStyle(node *yaml.Node) bool {
	return node.Style == yaml.LiteralStyle || node.Style == yaml.FoldedStyle
}

// build is Build with the indent of the node that holds node, or -1 for the
// root, and the set of anchored nodes that are still being built. An alias
// to one of those nodes is a cycle, which has no finite value.
func build(data []byte, node *yaml.Node, offset int, flow bool, parent int, open map[*yaml.Node]bool) (*adapter.Node, error) {
	if node.Anchor != "" {
		if open[node] {
			return nil, syncdomain.NewProblem(
				syncdomain.ErrorInvalidSource,
				fmt.Sprintf("YAML alias *%s refers to a node that contains it", node.Anchor),
				"Remove the circular alias.",
			)
		}
		open[node] = true
		defer delete(open, node)
	}
	flow = flow || node.Style&yaml.FlowStyle != 0
	switch node.Kind {
	case yaml.MappingNode:
		return yamlMappingNode(data, node, offset, flow, open)
	case yaml.SequenceNode:
		return yamlSequenceNode(data, node, offset, flow, open)
	case yaml.ScalarNode:
		return yamlValueNode(data, node, offset, flow, parent)
	case yaml.AliasNode:
		value, err := build(data, node.Alias, offset, flow, parent, open)
		if value != nil {
			value.MarkReadOnly("YAML aliases are read-only")
		}
		return value, err
	default:
		return nil, syncdomain.NewProblem(
			syncdomain.ErrorInvalidSource, "YAML node is not supported", "Use mappings, lists, or scalar values.",
		)
	}
}

func yamlMappingNode(data []byte, node *yaml.Node, offset int, flow bool, open map[*yaml.Node]bool) (*adapter.Node, error) {
	fields := make(map[string]*adapter.Node, len(node.Content)/2)
	value := make(map[string]any, len(node.Content)/2)
	unsafe := node.Anchor != "" || customYAMLTag(node.Tag)
	reason := "YAML anchors and tags are read-only"
	var merges []*adapter.Node
	merged := false
	indent := yamlCollectionIndent(data, node)
	for index := 0; index+1 < len(node.Content); index += 2 {
		keyNode, valueNode := node.Content[index], node.Content[index+1]
		if keyNode.Kind != yaml.ScalarNode || keyNode.Tag != "!!str" && keyNode.Tag != "!!merge" {
			return nil, syncdomain.NewProblem(
				syncdomain.ErrorInvalidSource,
				"YAML mapping key is not a string",
				"Use direct string keys.",
			)
		}
		key := keyNode.Value
		if _, duplicate := fields[key]; duplicate || key == "<<" && merged {
			return nil, syncdomain.NewProblem(
				syncdomain.ErrorDuplicateKey,
				fmt.Sprintf("YAML mapping contains duplicate key %q", key),
				"Remove the duplicate key.",
			)
		}
		// The mapping holds the value, so its indent is the indent that
		// the content of a block scalar value must exceed.
		child, err := build(data, valueNode, offset, flow, indent, open)
		if err != nil {
			return nil, err
		}
		if key == "<<" {
			unsafe, reason, merged = true, "YAML merge keys are read-only", true
			switch {
			case child.Fields != nil:
				merges = []*adapter.Node{child}
			case child.Collection:
				merges = child.Items
			default:
				return nil, invalidMerge()
			}
			continue
		}
		fields[key], value[key] = child, child.Value
	}
	// Merged keys come last: an explicit key wins over a merged key, and an
	// earlier mapping in a merge list wins over a later one.
	for _, merged := range merges {
		if merged.Fields == nil {
			return nil, invalidMerge()
		}
		for mergedKey, mergedValue := range merged.Fields {
			if _, exists := fields[mergedKey]; !exists {
				fields[mergedKey] = mergedValue
				value[mergedKey] = mergedValue.Value
			}
		}
	}
	result := &adapter.Node{
		Value: value, Fields: fields, Capability: adapter.CapabilityReadOnly,
		Reason: "YAML structural changes are read-only",
	}
	if unsafe {
		result.MarkReadOnly(reason)
	}
	return result, nil
}

func invalidMerge() error {
	return syncdomain.NewProblem(
		syncdomain.ErrorInvalidSource,
		"YAML merge key value is not a mapping or a list of mappings",
		"Merge one mapping or a list of mappings.",
	)
}

func yamlSequenceNode(data []byte, node *yaml.Node, offset int, flow bool, open map[*yaml.Node]bool) (*adapter.Node, error) {
	items := make([]*adapter.Node, 0, len(node.Content))
	values := make([]any, 0, len(node.Content))
	indent := yamlCollectionIndent(data, node)
	for _, childNode := range node.Content {
		child, err := build(data, childNode, offset, flow, indent, open)
		if err != nil {
			return nil, err
		}
		items, values = append(items, child), append(values, child.Value)
	}
	result := &adapter.Node{
		Value: values, Items: items, Collection: true, Capability: adapter.CapabilityReadOnly,
		Reason: "YAML structural changes are read-only",
	}
	if node.Anchor != "" || customYAMLTag(node.Tag) {
		result.MarkReadOnly("YAML anchors and tags are read-only")
	}
	return result, nil
}

// yamlCollectionIndent returns the indent of a block mapping or sequence:
// the column of its first key, "?" indicator, or "-" marker. The column of
// a plain collection is that column. A tag or an anchor, such as "!!map" or
// "&shared", takes the column of the node, and the entries start on a later
// line, so the indent is then the indent of the first line with text after
// the line of the tag.
func yamlCollectionIndent(data []byte, node *yaml.Node) int {
	if node.Style&yaml.TaggedStyle == 0 && node.Anchor == "" {
		return node.Column - 1
	}
	lines := bytes.Split(data, []byte("\n"))
	for index := node.Line; index < len(lines); index++ {
		trimmed := bytes.TrimLeft(lines[index], " ")
		if len(bytes.TrimSpace(trimmed)) == 0 || trimmed[0] == '#' {
			continue
		}
		return len(lines[index]) - len(trimmed)
	}
	return node.Column - 1
}

func yamlValueNode(data []byte, node *yaml.Node, offset int, flow bool, parent int) (*adapter.Node, error) {
	region := Region{Data: data, StartOffset: offset}
	start, end, raw, exact, err := ScalarSpan(region, node, flow, parent)
	if err != nil {
		return nil, err
	}
	// A block scalar (| or >) reads and writes back as a literal block. Its
	// header can still make it read-only, through exact. A scalar with a
	// tag in the source, such as "!!str |", starts at the tag, so its span
	// is not the scalar and it stays read-only.
	block := yamlBlockStyle(node)
	readOnly := !exact || node.Anchor != "" || node.Style&yaml.TaggedStyle != 0 || customYAMLTag(node.Tag)
	reason := "YAML anchors, tags, block scalars with keep chomping, and multi-line plain scalars are read-only"
	var result *adapter.Node
	switch node.Tag {
	case "!!str":
		encode := EncodeString
		if block {
			encode = func(text, previous string) ([]byte, error) {
				return EncodeBlockScalar(text, previous, parent, data)
			}
		}
		result = adapter.String(node.Value, start, end, func(text string) ([]byte, error) {
			return encode(text, raw)
		})
	case "!!bool":
		var value bool
		if err := node.Decode(&value); err != nil {
			result = unreadableScalar(node, start, end)
			break
		}
		result = adapter.Bool(value, start, end, nil)
	case "!!int":
		// An integer beyond 53 bits has no exact float64, so it stays
		// read-only text instead of a rounded number.
		var integer int64
		if err := node.Decode(&integer); err != nil || !adapter.ExactInteger(integer) {
			result = adapter.ReadOnly(start, end, "YAML integer is too large to represent exactly")
			result.Value = node.Value
			break
		}
		// An integer slot takes a whole number only, written as an integer,
		// so that a write does not change the type of the value.
		result = adapter.Number(float64(integer), start, end, func(next float64) ([]byte, error) {
			if next != math.Trunc(next) || next > float64(adapter.MaxExactInteger) || next < -float64(adapter.MaxExactInteger) {
				return nil, fmt.Errorf("YAML integer cannot hold %v", next)
			}
			return []byte(strconv.FormatInt(int64(next), 10)), nil
		})
	case "!!float":
		// YAML tags an integer beyond int64 as a float, so an integer
		// literal here is too large as well.
		if !strings.ContainsAny(node.Value, ".eE") && !strings.HasPrefix(node.Value, "0x") && !strings.HasPrefix(node.Value, "0o") {
			result = adapter.ReadOnly(start, end, "YAML integer is too large to represent exactly")
			result.Value = node.Value
			break
		}
		var number float64
		if err := node.Decode(&number); err != nil || math.IsInf(number, 0) || math.IsNaN(number) {
			result = unreadableScalar(node, start, end)
			break
		}
		// A float slot keeps a fraction or an exponent, so that a whole
		// number does not turn the slot into an integer.
		result = adapter.Number(number, start, end, func(next float64) ([]byte, error) {
			text := strconv.FormatFloat(next, 'g', -1, 64)
			if !strings.ContainsAny(text, ".eE") {
				text += ".0"
			}
			return []byte(text), nil
		})
	case "!!null":
		result = adapter.ReadOnly(start, end, "YAML null values are read-only")
	default:
		result = adapter.ReadOnly(start, end, "YAML scalar type is read-only")
		result.Value = node.Value
	}
	if readOnly {
		result.Capability, result.Reason, result.Encode = adapter.CapabilityReadOnly, reason, nil
	}
	return result, nil
}

// unreadableScalar keeps a scalar that the YAML library cannot decode, or
// that has no JSON form such as infinity, as a read-only value, so that one
// odd spelling does not reject the document.
func unreadableScalar(node *yaml.Node, start, end int) *adapter.Node {
	result := adapter.ReadOnly(start, end, "YAML scalar spelling is read-only")
	result.Value = node.Value
	return result
}

func customYAMLTag(tag string) bool {
	return tag != "" && !strings.HasPrefix(tag, "!!")
}
