package prompt

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/stretchr/testify/assert"
)

// assertLinesFit checks that no line is wider than width.
func assertLinesFit(t *testing.T, lines []string, width int) {
	t.Helper()
	for _, line := range lines {
		assert.LessOrEqual(t, lipgloss.Width(line), width, "line %q is too wide", line)
	}
}

func TestStackedRowLinesDropTheIndentForACellThatFitsOnlyAtTheFirstColumn(t *testing.T) {
	key := "cliff-sot-playground/blitz-linked/python-agents"
	cells := []string{"push", key, "instructions changed", "+1 -1"}

	lines := stackedRowLines(cells, 50)

	assert.Equal(t, []string{"  push", key, "    instructions changed", "    +1 -1"}, lines)
	assertLinesFit(t, lines, 50)
	assert.Equal(t, 47, len(key), "the key fits the terminal but not the stacked indent")
}

func TestStackedRowLinesKeepTheIndentForACellThatFits(t *testing.T) {
	lines := stackedRowLines([]string{"push", "project/short", "", "+1 -1"}, 50)

	assert.Equal(t, []string{"  push", "    project/short", "    +1 -1"}, lines)
}

func TestRowLinesStackARowWhoseReasonWordIsWiderThanItsColumn(t *testing.T) {
	cells := []string{"push", "cliff-sot-playground/blitz-linked/python", `new, creates config "support-agent-config"`, "+1 -1"}
	widths := []int{4, 40, lipgloss.Width(cells[reasonColumn]), 5}

	// A terminal of 72 columns narrows the reason column to 12 columns.
	fitted, fits := fitColumns(widths, 72)
	assert.True(t, fits)
	assert.Equal(t, minReasonWidth, fitted[reasonColumn])

	lines := rowLines(cells, fitted, 72, fits)

	assert.Equal(t, []string{
		"  push",
		"    cliff-sot-playground/blitz-linked/python",
		`    new, creates config "support-agent-config"`,
		"    +1 -1",
	}, lines)
	assertLinesFit(t, lines, 72)
	assert.Contains(t, strings.Fields(strings.Join(lines, "\n")), `"support-agent-config"`, "the long word stays whole")
}

func TestRowLinesWrapAReasonWhoseWordsFitItsColumn(t *testing.T) {
	cells := []string{"push", "cliff-sot-playground/blitz-linked/python", "instructions changed", "+1 -1"}
	fitted, fits := fitColumns([]int{4, 40, 20, 5}, 72)

	lines := rowLines(cells, fitted, 72, fits)

	assert.Equal(t, []string{
		"  push   cliff-sot-playground/blitz-linked/python   instructions   +1 -1",
		"                                                    changed",
	}, lines)
	assertLinesFit(t, lines, 72)
}
