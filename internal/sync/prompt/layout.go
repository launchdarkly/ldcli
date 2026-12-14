package prompt

import (
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"

	syncconsole "github.com/launchdarkly/ldcli/internal/sync/console"
)

const (
	// noteIndent is the hanging indent of a wrapped note, under its label.
	noteIndent = len("Note: ")
	// failedIndent is the hanging indent of a wrapped failure line.
	failedIndent = len("Failed: ")
	// rowIndent starts each row under its heading.
	rowIndent = "  "
	// stackedIndent starts each cell after the first cell of a stacked row.
	stackedIndent = "    "
	// columnGap separates two columns of a row.
	columnGap = "   "
	// reasonColumn is the index of the reason cell in a row.
	reasonColumn = 2
	// minReasonWidth is the narrowest reason column that wraps. Below it,
	// each row stacks its cells one per line.
	minReasonWidth = 12
)

// fitColumns returns the column widths for a terminal that is width columns
// wide. When the table does not fit, it narrows the reason column so that the
// rows fit, and the reason cells wrap under the column. It returns false when
// the reason column gets narrower than minReasonWidth. A width of zero or less
// means no terminal, so the columns keep their widths.
func fitColumns(widths []int, width int) ([]int, bool) {
	total := len(rowIndent) + len(columnGap)*(len(widths)-1)
	for _, columnWidth := range widths {
		total += columnWidth
	}
	if width <= 0 || total <= width || len(widths) <= reasonColumn {
		return widths, true
	}
	reasonWidth := widths[reasonColumn] - (total - width)
	if reasonWidth < minReasonWidth {
		return widths, false
	}
	fitted := slices.Clone(widths)
	fitted[reasonColumn] = reasonWidth
	return fitted, true
}

// rowLines lays out the cells of one row. When fits is true, the cells line
// up in columns of the given widths, and a reason that is wider than its
// column wraps under the column. When fits is false, or when one word of
// the reason is wider than its column, each cell is on a line of its own,
// and a cell that is wider than the terminal wraps.
func rowLines(cells []string, widths []int, width int, fits bool) []string {
	if !fits {
		return stackedRowLines(cells, width)
	}
	var reasonLines []string
	if len(cells) > reasonColumn {
		reasonLines = strings.Split(syncconsole.Wrapped(cells[reasonColumn], widths[reasonColumn], 0), "\n")
		for _, reasonLine := range reasonLines {
			if lipgloss.Width(reasonLine) > widths[reasonColumn] {
				return stackedRowLines(cells, width)
			}
		}
	}
	var line strings.Builder
	line.WriteString(rowIndent)
	for column, cell := range cells {
		if column == reasonColumn {
			cell = reasonLines[0]
		}
		line.WriteString(cell)
		if column < len(cells)-1 {
			line.WriteString(strings.Repeat(" ", max(widths[column]-lipgloss.Width(cell), 0)))
			line.WriteString(columnGap)
		}
	}
	lines := []string{strings.TrimRight(line.String(), " ")}
	if len(reasonLines) > 1 {
		offset := len(rowIndent) + len(columnGap)*reasonColumn
		for _, columnWidth := range widths[:reasonColumn] {
			offset += columnWidth
		}
		for _, reasonLine := range reasonLines[1:] {
			lines = append(lines, strings.Repeat(" ", offset)+reasonLine)
		}
	}
	return lines
}

// stackedRowLines puts each cell of a row on a line of its own. The first
// cell keeps the row indent, and the other cells sit under it. A cell line
// that does not fit after the stacked indent starts at the first column.
func stackedRowLines(cells []string, width int) []string {
	lines := []string{rowIndent + cells[0]}
	for _, cell := range cells[1:] {
		if cell == "" {
			continue
		}
		wrapped := syncconsole.Wrapped(cell, width-len(stackedIndent), 0)
		for _, cellLine := range strings.Split(wrapped, "\n") {
			if len(stackedIndent)+lipgloss.Width(cellLine) > width {
				lines = append(lines, cellLine)
				continue
			}
			lines = append(lines, stackedIndent+cellLine)
		}
	}
	return lines
}
