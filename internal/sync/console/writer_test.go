package console

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriter(t *testing.T) {
	var output bytes.Buffer
	writer := New(&output)

	require.NoError(t, writer.Write("Loading"))
	require.NoError(t, writer.Printf(" %d", 2))
	require.NoError(t, writer.Line(" pages"))
	require.NoError(t, writer.WriteBytes([]byte("Done\n")))

	assert.Equal(t, "Loading 2 pages\nDone\n", output.String())
}

func TestWrappedBreaksLinesAtWidthWithHangingIndent(t *testing.T) {
	wrapped := Wrapped("Note: one two three four five", 16, 6)

	assert.Equal(t, "Note: one two\n      three four\n      five", wrapped)
	for _, line := range strings.Split(wrapped, "\n") {
		assert.LessOrEqual(t, len(line), 16, line)
	}
}

func TestWrappedKeepsTextThatFits(t *testing.T) {
	assert.Equal(t, "one two three", Wrapped("one two three", 0, 6), "a width of zero means no terminal")
	assert.Equal(t, "one two three", Wrapped("one two three", 13, 6))
	assert.Equal(t, "one two\nthree\n", Wrapped("one two\nthree\n", 7, 0), "each paragraph wraps on its own")
	assert.Equal(t, "a\nverylongword\n  here", Wrapped("a verylongword here", 8, 2), "a long word stays whole, with no indent")
}

func TestWrapfWritesWrappedText(t *testing.T) {
	var output bytes.Buffer
	require.NoError(t, New(&output).Wrapf(20, 6, "Note: %s\n", "alpha beta gamma delta"))

	assert.Equal(t, "Note: alpha beta\n      gamma delta\n", output.String())
}

func TestWrappedDropsTheIndentForAWordThatFitsOnlyAtTheFirstColumn(t *testing.T) {
	wrapped := Wrapped("Note: one twelveletters two", 14, 6)

	assert.Equal(t, "Note: one\ntwelveletters\n      two", wrapped)
	for _, line := range strings.Split(wrapped, "\n") {
		assert.LessOrEqual(t, len(line), 14, line)
	}
	assert.Equal(t, "a\nsixteen-letters!\n  b", Wrapped("a sixteen-letters! b", 10, 2), "a word wider than the width stays whole")
}
