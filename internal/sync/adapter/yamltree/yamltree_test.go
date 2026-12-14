package yamltree

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/launchdarkly/ldcli/internal/sync/adapter"
)

func TestScalarSpanHelpers(t *testing.T) {
	_, _, _, _, err := ScalarSpan(Region{}, &yaml.Node{}, false, -1)
	require.Error(t, err)
	assert.Equal(t, `"line\nnext"`, quoteYAML("line\nnext", "'old'"))
	assert.Equal(t, "'it''s'", quoteYAML("it's", "'old'"))
	_, err = EncodeString("bad\x01", "old")
	require.Error(t, err)

	end, closed := yamlQuotedEnd([]byte(`"unterminated`))
	assert.Equal(t, len(`"unterminated`), end)
	assert.False(t, closed)
	end, closed = yamlQuotedEnd([]byte(`'it''s'`))
	assert.Equal(t, len(`'it''s'`), end)
	assert.True(t, closed)
	assert.Equal(t, "value, next", string(yamlPlainScalar([]byte("value, next # comment"), false)))
	assert.Equal(t, "value", string(yamlPlainScalar([]byte("value, next]"), true)))
}

func TestQuotedScalarsThatSpanLinesAreReadOnly(t *testing.T) {
	data := []byte("prompt: \"first line\n  second line\"\nnext: value\n")
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal(data, &document))
	root, err := Build(data, document.Content[0], 0, false)
	require.NoError(t, err)

	prompt := root.Fields["prompt"]
	assert.Equal(t, "first line second line", prompt.Value)
	assert.Equal(t, adapter.CapabilityReadOnly, prompt.Capability)
	assert.Equal(t, adapter.CapabilityDirect, root.Fields["next"].Capability)
}

func TestNumberSpellingsDecodeOrStayReadOnly(t *testing.T) {
	data := []byte("hex: 0x1A\noctal: 0o17\nseparated: 1_000\nflag: True\n")
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal(data, &document))
	root, err := Build(data, document.Content[0], 0, false)
	require.NoError(t, err)

	assert.Equal(t, 26.0, root.Fields["hex"].Value)
	assert.Equal(t, 15.0, root.Fields["octal"].Value)
	assert.Equal(t, 1000.0, root.Fields["separated"].Value)
	assert.Equal(t, true, root.Fields["flag"].Value)
	assert.Equal(t, adapter.CapabilityReadOnly, unreadableScalar(&yaml.Node{Value: "odd"}, 0, 3).Capability)
}

func TestValidYAMLNumbersDoNotFailTheDocument(t *testing.T) {
	for _, value := range []string{"0x10", "0o17", ".inf", "-.inf", ".nan"} {
		t.Run(value, func(t *testing.T) {
			source := "limit: " + value + "\nname: kept\n"
			var document yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(source), &document))
			root, err := Build([]byte(source), document.Content[0], 0, false)
			require.NoError(t, err)
			assert.Equal(t, "kept", root.Fields["name"].Value)
			limit := root.Fields["limit"]
			if _, finite := limit.Value.(float64); finite {
				assert.Equal(t, adapter.CapabilityDirect, limit.Capability)
				return
			}
			// Infinity and NaN have no JSON form, so they stay read-only text.
			assert.Equal(t, value, limit.Value)
			assert.Equal(t, adapter.CapabilityReadOnly, limit.Capability)
		})
	}
}

func TestCircularAliasIsRejected(t *testing.T) {
	data := []byte("self: &self\n  again: *self\n")
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal(data, &document))
	_, err := Build(data, document.Content[0], 0, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "*self refers to a node that contains it")

	data = []byte("base: &base\n  name: shared\ncopy: *base\nlist: [*base, *base]\n")
	document = yaml.Node{}
	require.NoError(t, yaml.Unmarshal(data, &document))
	root, err := Build(data, document.Content[0], 0, false)
	require.NoError(t, err)
	assert.Equal(t, "shared", root.Fields["copy"].Fields["name"].Value)
	assert.Len(t, root.Fields["list"].Items, 2)
}

func TestNullScalarsHaveNoValue(t *testing.T) {
	data := []byte("tilde: ~\nword: null\nempty:\n")
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal(data, &document))
	root, err := Build(data, document.Content[0], 0, false)
	require.NoError(t, err)
	for _, key := range []string{"tilde", "word", "empty"} {
		assert.Nil(t, root.Fields[key].Value, key)
		assert.Equal(t, adapter.CapabilityReadOnly, root.Fields[key].Capability, key)
	}
}

func TestMergeKeysLetExplicitKeysWin(t *testing.T) {
	data := []byte("base: &base\n  name: shared\n  limit: 1\nother: &other\n  limit: 2\n  extra: true\nagent:\n  <<: *base\n  name: own\nlist:\n  limit: 9\n  <<: [*base, *other]\n")
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal(data, &document))
	root, err := Build(data, document.Content[0], 0, false)
	require.NoError(t, err)

	agent := root.Fields["agent"]
	assert.Equal(t, "own", agent.Fields["name"].Value)
	assert.Equal(t, 1.0, agent.Fields["limit"].Value)
	assert.NotContains(t, agent.Fields, "<<")
	assert.Equal(t, adapter.CapabilityReadOnly, agent.Capability)

	list := root.Fields["list"]
	assert.Equal(t, 9.0, list.Fields["limit"].Value)
	assert.Equal(t, "shared", list.Fields["name"].Value)
	assert.Equal(t, true, list.Fields["extra"].Value)
	assert.Equal(t, map[string]any{"limit": 9.0, "name": "shared", "extra": true}, list.Value)

	for name, source := range map[string]string{
		"duplicate key":   "a: 1\na: 2\n",
		"duplicate merge": "b: &b\n  x: 1\nc:\n  <<: *b\n  <<: *b\n",
		"scalar merge":    "c:\n  <<: text\n",
		"scalar in list":  "b: &b\n  x: 1\nc:\n  <<: [*b, text]\n",
	} {
		t.Run(name, func(t *testing.T) {
			var document yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(source), &document))
			_, err := Build([]byte(source), document.Content[0], 0, false)
			require.Error(t, err)
		})
	}
}

// A block scalar reads as its text and writes back as a literal block with
// the indent of the file. A folded scalar writes back as a literal block
// with the same value.
func TestBlockScalarsReadAndWriteBack(t *testing.T) {
	data := []byte("role: >\n  Senior Support\n  Researcher\nbackstory: | # notes\n  Line one.\n\n  Line two.\n\nnext: value\nshort: |-\n  no newline\n")
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal(data, &document))
	root, err := Build(data, document.Content[0], 0, false)
	require.NoError(t, err)

	role, backstory, short := root.Fields["role"], root.Fields["backstory"], root.Fields["short"]
	assert.Equal(t, "Senior Support Researcher\n", role.Value)
	assert.Equal(t, adapter.CapabilityDirect, role.Capability)
	assert.Equal(t, "Line one.\n\nLine two.\n", backstory.Value)
	assert.Equal(t, adapter.CapabilityDirect, backstory.Capability)
	assert.Equal(t, "| # notes\n  Line one.\n\n  Line two.", string(data[backstory.Start:backstory.End]), "the span runs to the last line with text")
	assert.Equal(t, "no newline", short.Value)

	encoded, err := backstory.Encode("New one.\nNew two.\n")
	require.NoError(t, err)
	assert.Equal(t, "| # notes\n  New one.\n  New two.", string(encoded))
	updated := string(data[:backstory.Start]) + string(encoded) + string(data[backstory.End:])
	assert.Contains(t, updated, "backstory: | # notes\n  New one.\n  New two.\n\nnext: value\n")

	encoded, err = role.Encode("Lead Researcher\n")
	require.NoError(t, err)
	assert.Equal(t, "|\n  Lead Researcher", string(encoded), "a folded scalar writes back as a literal block")

	encoded, err = short.Encode("still none")
	require.NoError(t, err)
	assert.Equal(t, "|-\n  still none", string(encoded))

	_, err = short.Encode("blank lines at the end\n\n")
	require.Error(t, err)
}

func TestBlockScalarsWithIndicatorsStayReadOnly(t *testing.T) {
	data := []byte("keep: |+\n  text\n\nnext: value\n")
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal(data, &document))
	root, err := Build(data, document.Content[0], 0, false)
	require.NoError(t, err)

	assert.Equal(t, adapter.CapabilityReadOnly, root.Fields["keep"].Capability)
	assert.Equal(t, "YAML anchors, tags, block scalars with keep chomping, and multi-line plain scalars are read-only", root.Fields["keep"].Reason)
}

// buildYAML builds the tree of a document and resolves one path.
func buildYAML(t *testing.T, data []byte, path string) *adapter.Node {
	t.Helper()
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal(data, &document))
	root, err := Build(data, document.Content[0], 0, false)
	require.NoError(t, err)
	node, err := root.Resolve(path)
	require.NoError(t, err)
	return node
}

// writeYAML writes value into the node at path and returns the document.
// The written document parses, and the value reads back unchanged.
func writeYAML(t *testing.T, data []byte, path, value string) []byte {
	t.Helper()
	node := buildYAML(t, data, path)
	require.Equal(t, adapter.CapabilityDirect, node.Capability, node.Reason)
	encoded, err := node.Encode(value)
	require.NoError(t, err)
	updated := append(append(append([]byte{}, data[:node.Start]...), encoded...), data[node.End:]...)
	reread := buildYAML(t, updated, path)
	assert.Equal(t, value, reread.Value, "the written value reads back from %q", updated)
	return updated
}

// A header alone on the line after its key takes the parent indent from the
// key, so a value that starts with spaces gets the right indentation
// indicator.
func TestBlockScalarHeaderAloneOnItsLineUsesTheKeyIndent(t *testing.T) {
	updated := writeYAML(t, []byte("key:\n  |\n    text\nnext: x\n"), "key", "  indented\nplain\n")
	assert.Equal(t, "key:\n  |4\n      indented\n    plain\nnext: x\n", string(updated))

	updated = writeYAML(t, []byte("outer:\n  key:\n    |\n      text\n  next: x\n"), "outer.key", "  indented\nplain\n")
	assert.Equal(t, "outer:\n  key:\n    |4\n        indented\n      plain\n  next: x\n", string(updated))
}

// A block scalar with a tag in the source, such as "!!str |", starts at the
// tag, so it is read-only and never written.
func TestTaggedBlockScalarsAreReadOnly(t *testing.T) {
	for _, test := range []struct{ source, path string }{
		{source: "items:\n  - !!str |\n    text\n  - next\n", path: "items[0]"},
		{source: "a: !!str |\n  text\nb: x\n", path: "a"},
	} {
		node := buildYAML(t, []byte(test.source), test.path)
		assert.Equal(t, "text\n", node.Value)
		assert.Equal(t, adapter.CapabilityReadOnly, node.Capability, test.source)
		assert.Contains(t, node.Reason, "tags")
		assert.Nil(t, node.Encode, test.source)
	}
}

// A written indentation indicator stays writable: the next read takes the
// content indent from the indicator, and a second write replaces the block.
func TestBlockScalarWithAnIndicatorStaysWritable(t *testing.T) {
	first := writeYAML(t, []byte("agent:\n  prompt: |\n    text\n  next: x\n"), "agent.prompt", "  indented\nplain\n")
	assert.Equal(t, "agent:\n  prompt: |2\n      indented\n    plain\n  next: x\n", string(first))

	second := writeYAML(t, first, "agent.prompt", "plain\n  indented\n")
	assert.Equal(t, "agent:\n  prompt: |\n    plain\n      indented\n  next: x\n", string(second))

	// An indicator from the file, with content deeper than the indicator.
	updated := writeYAML(t, []byte("a: |2\n    indented\n  plain\nb: x\n"), "a", "other\n")
	assert.Equal(t, "a: |\n  other\nb: x\n", string(updated))
	updated = writeYAML(t, []byte("a: |2-\n    only\nb: x\n"), "a", "  still")
	assert.Equal(t, "a: |2-\n    still\nb: x\n", string(updated))
}

// An empty block scalar in a CRLF document has no line break in its span,
// so the line ending comes from the document.
func TestEmptyBlockScalarKeepsCRLFLineEndings(t *testing.T) {
	data := []byte("a: |\r\nb: x\r\n")
	node := buildYAML(t, data, "a")
	assert.Equal(t, "", node.Value)
	assert.Equal(t, "|", string(data[node.Start:node.End]))

	updated := writeYAML(t, data, "a", "one\ntwo\n")
	assert.Equal(t, "a: |\r\n  one\r\n  two\r\nb: x\r\n", string(updated))
}

// A value of line breaks only has no block form that reads back, because
// an empty block reads as "", so the write is refused.
func TestBlockScalarRefusesLineBreaksOnly(t *testing.T) {
	node := buildYAML(t, []byte("a: |\n  text\nb: x\n"), "a")
	for _, value := range []string{"\n", "\n\n"} {
		_, err := node.Encode(value)
		require.EqualError(t, err, "a YAML block scalar cannot hold line breaks only", "%q", value)
	}
	_, err := node.Encode("")
	require.NoError(t, err, "an empty value reads back as an empty block")
	writeYAML(t, []byte("a: |\n  text\nb: x\n"), "a", "")
}

// An empty block scalar under an indented key has no content line to copy
// the indent from, so a write indents the text past the key. The next key
// at the indent of the empty scalar is not its content.
func TestEmptyNestedBlockScalarWritesPastItsKey(t *testing.T) {
	for _, test := range []struct {
		name, source, want string
	}{
		{
			name:   "two-space document",
			source: "researcher:\n  backstory: |\n  role: Senior\n",
			want:   "researcher:\n  backstory: |\n    Ten years.\n  role: Senior\n",
		},
		{
			name:   "four-space document",
			source: "researcher:\n    backstory: |\n    role: Senior\n",
			want:   "researcher:\n    backstory: |\n        Ten years.\n    role: Senior\n",
		},
		{
			name:   "item in a list",
			source: "steps:\n  - |\n  - next\n",
			want:   "steps:\n  - |\n    Ten years.\n  - next\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := []byte(test.source)
			var document yaml.Node
			require.NoError(t, yaml.Unmarshal(data, &document))
			root, err := Build(data, document.Content[0], 0, false)
			require.NoError(t, err)

			node, err := root.Resolve(strings.TrimSuffix(strings.Split(test.source, "\n")[0], ":"))
			require.NoError(t, err)
			if node.Fields != nil {
				node = node.Fields["backstory"]
			} else {
				node = node.Items[0]
			}
			assert.Equal(t, "", node.Value)
			assert.Equal(t, adapter.CapabilityDirect, node.Capability)
			assert.Equal(t, "|", string(data[node.Start:node.End]), "the span is the header only")

			encoded, err := node.Encode("Ten years.\n")
			require.NoError(t, err)
			updated := string(data[:node.Start]) + string(encoded) + string(data[node.End:])
			assert.Equal(t, test.want, updated)
			var parsed any
			require.NoError(t, yaml.Unmarshal([]byte(updated), &parsed))
			assert.Contains(t, fmt.Sprint(parsed), "Ten years.\n")
		})
	}
}

// A value whose first line starts with spaces gets an indentation indicator,
// which counts from the indent of the parent, so YAML keeps the spaces.
func TestBlockScalarKeepsLeadingSpacesWithAnIndicator(t *testing.T) {
	for _, test := range []struct {
		name, source, path, value, want string
	}{
		{
			name: "root key", source: "prompt: |\n  text\n", path: "prompt",
			value: "  indented\nplain\n", want: "|2\n    indented\n  plain",
		},
		{
			name: "nested key without a trailing newline", source: "agent:\n  prompt: |\n    text\n", path: "agent.prompt",
			value: "  indented\n  more", want: "|2-\n      indented\n      more",
		},
		{
			name: "list item", source: "steps:\n  - |\n    text\n", path: "steps[0]",
			value: "  indented\n", want: "|2\n      indented",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := []byte(test.source)
			var document yaml.Node
			require.NoError(t, yaml.Unmarshal(data, &document))
			root, err := Build(data, document.Content[0], 0, false)
			require.NoError(t, err)
			node, err := root.Resolve(test.path)
			require.NoError(t, err)

			encoded, err := node.Encode(test.value)
			require.NoError(t, err)
			assert.Equal(t, test.want, string(encoded))

			updated := []byte(string(data[:node.Start]) + string(encoded) + string(data[node.End:]))
			var parsed yaml.Node
			require.NoError(t, yaml.Unmarshal(updated, &parsed))
			reread, err := Build(updated, parsed.Content[0], 0, false)
			require.NoError(t, err)
			node, err = reread.Resolve(test.path)
			require.NoError(t, err)
			assert.Equal(t, test.value, node.Value, "the written value reads back")
		})
	}
}

// A document that is one block scalar is read-only: its text can start at
// column zero, where the span cannot follow it.
func TestRootBlockScalarIsReadOnly(t *testing.T) {
	for _, source := range []string{"|\ntext at column zero\nmore\n", "|\n  indented text\n", ">\n  folded\n"} {
		data := []byte(source)
		var document yaml.Node
		require.NoError(t, yaml.Unmarshal(data, &document))
		root, err := Build(data, document.Content[0], 0, false)
		require.NoError(t, err)
		assert.Equal(t, adapter.CapabilityReadOnly, root.Capability, source)
		assert.Equal(t, "a YAML document that is one block scalar is read-only", root.Reason, source)
		assert.Nil(t, root.Encode, source)
	}
}

// A block scalar refuses the control characters that a quoted scalar
// refuses. A tab and a line break are text.
func TestBlockScalarRefusesControlCharacters(t *testing.T) {
	_, err := EncodeBlockScalar("bad\x01", "|\n  old", 0, nil)
	require.EqualError(t, err, "YAML string contains unsupported character U+0001")
	_, err = EncodeBlockScalar("bad\x7f", "|\n  old", 0, nil)
	require.EqualError(t, err, "YAML string contains unsupported character U+007F")
	_, err = EncodeBlockScalar("one\r\ntwo", "|\n  old", 0, nil)
	require.EqualError(t, err, "a YAML block scalar cannot hold a carriage return")

	encoded, err := EncodeBlockScalar("tab\there\nnext\n", "|\n  old", 0, nil)
	require.NoError(t, err)
	assert.Equal(t, "|\n  tab\there\n  next", string(encoded))
}

// A block scalar in a file with CRLF line endings writes back with CRLF
// line endings, so the file keeps one line ending.
func TestBlockScalarKeepsCRLFLineEndings(t *testing.T) {
	data := []byte("prompt: | # notes\r\n  one\r\n  two\r\nnext: value\r\n")
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal(data, &document))
	root, err := Build(data, document.Content[0], 0, false)
	require.NoError(t, err)
	prompt := root.Fields["prompt"]
	assert.Equal(t, "one\ntwo\n", prompt.Value)
	assert.Equal(t, "| # notes\r\n  one\r\n  two", string(data[prompt.Start:prompt.End]))

	encoded, err := prompt.Encode("first\nsecond\n")
	require.NoError(t, err)
	assert.Equal(t, "| # notes\r\n  first\r\n  second", string(encoded))
	updated := string(data[:prompt.Start]) + string(encoded) + string(data[prompt.End:])
	assert.Equal(t, "prompt: | # notes\r\n  first\r\n  second\r\nnext: value\r\n", updated)
	var parsed map[string]string
	require.NoError(t, yaml.Unmarshal([]byte(updated), &parsed))
	assert.Equal(t, "first\nsecond\n", parsed["prompt"])
}

// A block scalar under an explicit key ("? key" then ": |") bounds its
// content by the column of the "?" indicator, where the mapping starts, not
// by the column of the key text, so content indented less than the key text
// is inside the span and a write replaces all of it.
func TestBlockScalarUnderAnExplicitKeyUsesTheMappingIndent(t *testing.T) {
	data := []byte("? key\n: |\n  text\nnext: x\n")
	node := buildYAML(t, data, "key")
	assert.Equal(t, "text\n", node.Value)
	assert.Equal(t, "|\n  text", string(data[node.Start:node.End]), "the span holds the content")

	updated := writeYAML(t, data, "key", "new\n")
	assert.Equal(t, "? key\n: |\n  new\nnext: x\n", string(updated))
	updated = writeYAML(t, data, "key", "  indented\nplain\n")
	assert.Equal(t, "? key\n: |2\n    indented\n  plain\nnext: x\n", string(updated))

	updated = writeYAML(t, []byte("? key\n: |\n text\nnext: x\n"), "key", "new\n")
	assert.Equal(t, "? key\n: |\n new\nnext: x\n", string(updated), "content one space past the indicator")

	updated = writeYAML(t, []byte("outer:\n  ? key\n  : |\n    text\n  next: x\n"), "outer.key", "new\n")
	assert.Equal(t, "outer:\n  ? key\n  : |\n    new\n  next: x\n", string(updated), "nested explicit key")
}

// A tagged mapping or sequence, such as "!!map" or "!!seq", has its column
// on the tag, which can sit to the right of its entries. The indent of the
// collection comes from its first entry line instead, so content indented
// just past the key or the "-" marker is inside the span and a write
// replaces all of it.
func TestBlockScalarUnderATaggedCollectionUsesTheEntryIndent(t *testing.T) {
	data := []byte("!!map\nkey: |\n  text\nnext: x\n")
	node := buildYAML(t, data, "key")
	assert.Equal(t, "|\n  text", string(data[node.Start:node.End]))
	updated := writeYAML(t, data, "key", "new\n")
	assert.Equal(t, "!!map\nkey: |\n  new\nnext: x\n", string(updated), "tagged root mapping")

	data = []byte("a: !!map\n  key: |\n   text\n  next: x\n")
	node = buildYAML(t, data, "a.key")
	assert.Equal(t, "|\n   text", string(data[node.Start:node.End]), "content one space past the key")
	updated = writeYAML(t, data, "a.key", "new\n")
	assert.Equal(t, "a: !!map\n  key: |\n   new\n  next: x\n", string(updated), "tagged nested mapping")
	updated = writeYAML(t, data, "a.key", "  indented\nplain\n")
	assert.Equal(t, "a: !!map\n  key: |1\n     indented\n   plain\n  next: x\n", string(updated), "indicator from the key indent")

	updated = writeYAML(t, []byte("a: !!map # note\n\n  # comment\n  key: |\n   text\n  next: x\n"), "a.key", "new\n")
	assert.Equal(t, "a: !!map # note\n\n  # comment\n  key: |\n   new\n  next: x\n", string(updated), "comment lines under the tag")

	updated = writeYAML(t, []byte("items:\n  - !!map\n    key: |\n      text\n  - next\n"), "items[0].key", "new\n")
	assert.Equal(t, "items:\n  - !!map\n    key: |\n      new\n  - next\n", string(updated), "tagged mapping in a list")

	data = []byte("a: !!seq\n  - |\n   text\n  - next\n")
	node = buildYAML(t, data, "a[0]")
	assert.Equal(t, "|\n   text", string(data[node.Start:node.End]), "content one space past the marker")
	updated = writeYAML(t, data, "a[0]", "new\n")
	assert.Equal(t, "a: !!seq\n  - |\n   new\n  - next\n", string(updated), "tagged sequence")
}
