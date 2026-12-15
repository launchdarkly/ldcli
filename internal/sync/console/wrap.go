package console

import (
	"fmt"
	"strings"

	"github.com/muesli/reflow/ansi"
)

// Wrapped word-wraps text to width columns. Each line after the first line
// of a paragraph starts with indent spaces, so a label on the first line
// hangs over the lines below it. A width of zero or less means that the
// output is not a terminal, so the text returns unchanged. A word that does
// not fit after the indent starts at the first column instead, so that no
// line is wider than width when each word fits in width. A word that is
// wider than width stays whole on a line of its own.
func Wrapped(text string, width, indent int) string {
	if width <= 0 {
		return text
	}
	paragraphs := strings.Split(text, "\n")
	for index, paragraph := range paragraphs {
		paragraphs[index] = wrapParagraph(paragraph, width, indent)
	}
	return strings.Join(paragraphs, "\n")
}

// wrapParagraph wraps one paragraph that has no newline.
func wrapParagraph(text string, width, indent int) string {
	if ansi.PrintableRuneWidth(text) <= width {
		return text
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return text
	}
	var lines []string
	line := words[0]
	for _, word := range words[1:] {
		if ansi.PrintableRuneWidth(line)+1+ansi.PrintableRuneWidth(word) <= width {
			line += " " + word
			continue
		}
		lines = append(lines, line)
		line = word
		if indent+ansi.PrintableRuneWidth(word) <= width {
			line = strings.Repeat(" ", indent) + word
		}
	}
	return strings.Join(append(lines, line), "\n")
}

// Wrapf writes formatted text that wraps at width columns. Each wrapped line
// starts with indent spaces. See Wrapped.
func (writer Writer) Wrapf(width, indent int, format string, values ...any) error {
	return writer.Write(Wrapped(fmt.Sprintf(format, values...), width, indent))
}
