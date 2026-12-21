package prompt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	synclocal "github.com/launchdarkly/ldcli/internal/sync/local"
	"github.com/pmezard/go-difflib/difflib"
	"golang.org/x/term"
)

// renderedDiffSection is one titled block of a rendered diff. The labels
// head the two sides of its unified diff.
type renderedDiffSection struct {
	title       string
	change      string
	before      string
	after       string
	beforeLabel string
	afterLabel  string
}

const (
	diffSectionIndent = 6
	diffBodyIndent    = 8
)

// A placeholder stands in for the side of a diff that does not exist. It is
// not content, so a diff size does not count it.
const (
	missingInLaunchDarkly = "(does not exist in LaunchDarkly)"
	missingLocally        = "(does not exist locally)"
	notAttached           = "(not attached)"
)

// diffBlock is the unified diff of one titled section, for example
// `Tool "search" (changed)`.
type diffBlock struct {
	title string
	lines []string
}

// diffBlocks builds the unified diff of each changed part, in the order that
// the review shows them. The text of each file that the sync writes comes
// first, and it replaces the JSON of the variation content.
func diffBlocks(fields variationDiffFields, files []synclocal.FilePreview, presentation variationDiffPresentation) ([]diffBlock, error) {
	blocks, err := fileDiffBlocks(files)
	if err != nil {
		return nil, err
	}
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		if len(files) != 0 && (key == "variation" || key == "projection") {
			continue
		}
		diff := fields[key]
		if presentation.reverse {
			diff.Before, diff.After = diff.After, diff.Before
		}
		sections, err := diffSections(key, diff, presentation)
		if err != nil {
			return nil, err
		}
		for _, section := range sections {
			diffLines, err := unifiedDiffLines(section.before, section.after, section.beforeLabel, section.afterLabel)
			if err != nil {
				return nil, err
			}
			if key == "tools" || key == "skills" {
				diffLines = slices.DeleteFunc(diffLines, func(line string) bool {
					return strings.HasPrefix(line, "@@")
				})
			}
			blocks = append(blocks, diffBlock{title: fmt.Sprintf("%s (%s)", section.title, section.change), lines: diffLines})
		}
	}
	return blocks, nil
}

// fileDiffBlocks builds the unified diff of each file that the sync writes.
// The title and the labels name the repository path of the file.
func fileDiffBlocks(files []synclocal.FilePreview) ([]diffBlock, error) {
	blocks := make([]diffBlock, 0, len(files))
	for _, file := range files {
		before, change := missingLocally, "added"
		if file.Exists {
			before, change = fileDiffText(file.Before), "changed"
		}
		diffLines, err := unifiedDiffLines(before, fileDiffText(file.After), file.Path+" (now)", file.Path+" (after sync)")
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, diffBlock{title: fmt.Sprintf("%s (%s)", file.Path, change), lines: diffLines})
	}
	return blocks, nil
}

// fileDiffText returns the text of a file without its final line break, so
// that the diff does not show an empty last line.
func fileDiffText(content []byte) string {
	return strings.TrimSuffix(string(content), "\n")
}

// diffSize counts the added and the removed lines of content that
// renderVariationDiff shows for the same diff.
func diffSize(fields variationDiffFields, files []synclocal.FilePreview, presentation variationDiffPresentation) (added, removed int, err error) {
	blocks, err := diffBlocks(fields, files, presentation)
	for _, block := range blocks {
		for _, line := range block.lines {
			switch {
			case isPlaceholderDiffLine(line):
			case isAddedDiffLine(line):
				added++
			case isRemovedDiffLine(line):
				removed++
			}
		}
	}
	return added, removed, err
}

// isPlaceholderDiffLine reports whether a changed line holds a placeholder
// instead of content.
func isPlaceholderDiffLine(line string) bool {
	switch strings.TrimLeft(line, "+-") {
	case missingInLaunchDarkly, missingLocally, notAttached:
		return true
	default:
		return false
	}
}

// renderVariationDiff formats structured field changes as terminal or Markdown
// unified diffs, choosing side-by-side output when the terminal is wide enough.
func renderVariationDiff(
	fields variationDiffFields, files []synclocal.FilePreview, outputKind string, width int, presentation variationDiffPresentation,
) (string, error) {
	blocks, err := diffBlocks(fields, files, presentation)
	if err != nil {
		return "", err
	}

	var rendered strings.Builder
	for _, block := range blocks {
		if outputKind == "markdown" {
			_, _ = fmt.Fprintf(&rendered, "\n#### %s\n\n", block.title)
			content := strings.Join(block.lines, "\n")
			fence := markdownCodeFence(content)
			_, _ = fmt.Fprintf(&rendered, "%sdiff\n%s\n%s\n", fence, content, fence)
			continue
		}
		title := block.title
		if width > 0 {
			title = lipgloss.NewStyle().Foreground(lipgloss.Color("67")).Bold(true).Render(title)
		}
		_, _ = fmt.Fprintf(&rendered, "\n%s%s\n\n", strings.Repeat(" ", diffSectionIndent), title)
		if width >= 100 {
			rendered.WriteString(renderSideBySideUnifiedDiff(block.lines, width))
		} else {
			rendered.WriteString(renderUnifiedDiff(block.lines, width > 0))
		}
	}
	return rendered.String(), nil
}

// markdownCodeFence returns a fence that is longer than every run of
// backticks in content, so that the content cannot close the fence.
func markdownCodeFence(content string) string {
	longestRun, currentRun := 0, 0
	for _, character := range content {
		if character != '`' {
			currentRun = 0
			continue
		}
		currentRun++
		longestRun = max(longestRun, currentRun)
	}
	return strings.Repeat("`", max(3, longestRun+1))
}

func diffSections(field string, diff variationFieldDiff, presentation variationDiffPresentation) ([]renderedDiffSection, error) {
	switch field {
	case "tools":
		return attachmentDiffSections[syncdomain.Tool](
			"Tool", diff, func(tool syncdomain.Tool) string { return tool.Key }, formatToolDetails, presentation,
		)
	case "skills":
		return attachmentDiffSections[syncdomain.Skill](
			"Skill",
			diff,
			func(skill syncdomain.Skill) string { return skill.Key },
			formatSkillDetails,
			presentation,
		)
	case "projection":
		return projectionDiffSections(diff, presentation)
	}

	before, err := formatDiffValue(diff.Before, presentation.beforeLabel)
	if err != nil {
		return nil, err
	}
	after, err := formatDiffValue(diff.After, presentation.afterLabel)
	if err != nil {
		return nil, err
	}
	return []renderedDiffSection{{
		title: diffFieldTitle(field), change: diffChangeKind(diff.Before, diff.After),
		before: before, after: after,
		beforeLabel: presentation.beforeLabel, afterLabel: presentation.afterLabel,
	}}, nil
}

// projectionDiffSections shows each mapped field of a linked source that
// differs, one section per field. A text field shows its text, not JSON.
// The labels name the source file, because the row has no managed file.
func projectionDiffSections(diff variationFieldDiff, presentation variationDiffPresentation) ([]renderedDiffSection, error) {
	before, err := decodeProjectionFields(diff.Before)
	if err != nil {
		return nil, err
	}
	after, err := decodeProjectionFields(diff.After)
	if err != nil {
		return nil, err
	}
	beforeLabel, afterLabel := presentation.sourceLabels()
	keys := slices.Collect(maps.Keys(before))
	for key := range after {
		if _, exists := before[key]; !exists {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)

	var sections []renderedDiffSection
	for _, key := range keys {
		if bytes.Equal(before[key], after[key]) {
			continue
		}
		beforeText, err := formatFieldText(before[key], beforeLabel)
		if err != nil {
			return nil, err
		}
		afterText, err := formatFieldText(after[key], afterLabel)
		if err != nil {
			return nil, err
		}
		sections = append(sections, renderedDiffSection{
			title: key, change: diffChangeKind(before[key], after[key]),
			before: beforeText, after: afterText,
			beforeLabel: beforeLabel, afterLabel: afterLabel,
		})
	}
	return sections, nil
}

// decodeProjectionFields returns the fields of one side of a projection
// diff by name. A side that does not exist has no fields.
func decodeProjectionFields(value json.RawMessage) (map[string]json.RawMessage, error) {
	if len(value) == 0 || bytes.Equal(value, []byte("null")) {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(value, &fields); err != nil {
		return nil, fmt.Errorf("format projection diff: %w", err)
	}
	return fields, nil
}

// formatFieldText returns a JSON string as its text. formatDiffValue formats
// any other value.
func formatFieldText(value json.RawMessage, label string) (string, error) {
	var text string
	if len(value) != 0 && json.Unmarshal(value, &text) == nil {
		return text, nil
	}
	return formatDiffValue(value, label)
}

// sourceLabels returns the labels of a mapped field of a linked source. The
// label of the local side names the source file. The label of a push names
// the source file as the origin of the LaunchDarkly change.
func (presentation variationDiffPresentation) sourceLabels() (before, after string) {
	if presentation.source == "" {
		return presentation.beforeLabel, presentation.afterLabel
	}
	return presentation.sourceLabel(presentation.beforeLabel), presentation.sourceLabel(presentation.afterLabel)
}

func (presentation variationDiffPresentation) sourceLabel(label string) string {
	switch label {
	case "Local file now":
		return presentation.source + " (now)"
	case "Local file after sync":
		return presentation.source + " (after sync)"
	case "LaunchDarkly after sync":
		return label + ", from " + presentation.source
	default:
		return label
	}
}

func attachmentDiffSections[T any](
	kind string,
	diff variationFieldDiff,
	key func(T) string,
	format func(T) string,
	presentation variationDiffPresentation,
) ([]renderedDiffSection, error) {
	before, err := decodeAttachmentDiffItems[T](diff.Before)
	if err != nil {
		return nil, fmt.Errorf("format %s diff: %w", strings.ToLower(kind), err)
	}
	after, err := decodeAttachmentDiffItems[T](diff.After)
	if err != nil {
		return nil, fmt.Errorf("format %s diff: %w", strings.ToLower(kind), err)
	}

	beforeByKey := make(map[string]T, len(before))
	afterByKey := make(map[string]T, len(after))
	keys := make([]string, 0, len(before)+len(after))
	for _, item := range before {
		beforeByKey[key(item)] = item
		keys = append(keys, key(item))
	}
	for _, item := range after {
		afterByKey[key(item)] = item
		if _, exists := beforeByKey[key(item)]; !exists {
			keys = append(keys, key(item))
		}
	}
	slices.Sort(keys)

	sections := make([]renderedDiffSection, 0, len(keys))
	for _, itemKey := range keys {
		beforeItem, beforeExists := beforeByKey[itemKey]
		afterItem, afterExists := afterByKey[itemKey]
		if beforeExists && afterExists && reflect.DeepEqual(beforeItem, afterItem) {
			continue
		}

		beforeValue, afterValue := notAttached, notAttached
		if beforeExists {
			beforeValue = format(beforeItem)
		}
		if afterExists {
			afterValue = format(afterItem)
		}
		sections = append(sections, renderedDiffSection{
			title:       fmt.Sprintf("%s %q", kind, itemKey),
			change:      attachmentChangeKind(beforeExists, afterExists),
			before:      beforeValue,
			after:       afterValue,
			beforeLabel: presentation.beforeLabel,
			afterLabel:  presentation.afterLabel,
		})
	}
	return sections, nil
}

func decodeAttachmentDiffItems[T any](value json.RawMessage) ([]T, error) {
	if len(value) == 0 || bytes.Equal(value, []byte("null")) {
		return nil, nil
	}
	var items []T
	if err := json.Unmarshal(value, &items); err != nil {
		return nil, err
	}
	return items, nil
}

func diffChangeKind(before, after json.RawMessage) string {
	switch {
	case len(before) == 0:
		return "added"
	case len(after) == 0:
		return "removed"
	default:
		return "changed"
	}
}

func attachmentChangeKind(before, after bool) string {
	switch {
	case !before:
		return "added"
	case !after:
		return "removed"
	default:
		return "changed"
	}
}

// unifiedDiffLines delegates line-level comparison to go-difflib while keeping
// labels and context consistent across output modes.
func unifiedDiffLines(before, after, beforeLabel, afterLabel string) ([]string, error) {
	diff, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A:        diffInputLines(before),
		B:        diffInputLines(after),
		FromFile: beforeLabel,
		ToFile:   afterLabel,
		Context:  1,
	})
	if err != nil {
		return nil, fmt.Errorf("build variation diff: %w", err)
	}
	return strings.Split(strings.TrimSuffix(diff, "\n"), "\n"), nil
}

func diffFieldTitle(field string) string {
	switch field {
	case "variation":
		return "Variation content"
	case "attachment versions":
		return "Attachment versions for this variation"
	default:
		return field
	}
}

// diffInputLines gives every logical line the terminator expected by difflib.
func diffInputLines(value string) []string {
	lines := strings.Split(value, "\n")
	for index := range lines {
		lines[index] += "\n"
	}
	return lines
}

// renderUnifiedDiff renders a conventional single-column diff and highlights
// paired replacements more precisely than independent added/removed lines.
func renderUnifiedDiff(lines []string, color bool) string {
	var rendered strings.Builder
	for index := 0; index < len(lines); {
		change := scanDiffChange(lines, index)
		if len(change.removed) != 0 && len(change.added) != 0 {
			// Clone scanned lines before styling so later rendering still sees
			// the original diff text.
			styledRemoved := append([]string(nil), change.removed...)
			styledAdded := append([]string(nil), change.added...)
			pairs := min(len(change.removed), len(change.added))
			for pair := 0; pair < pairs; pair++ {
				if color {
					styledRemoved[pair], styledAdded[pair] = renderChangedLinePair(
						change.removed[pair],
						change.added[pair],
					)
				}
			}
			for index := pairs; index < len(styledRemoved); index++ {
				styledRemoved[index] = styleDiffLine(styledRemoved[index], color)
			}
			for index := pairs; index < len(styledAdded); index++ {
				styledAdded[index] = styleDiffLine(styledAdded[index], color)
			}
			for _, line := range append(styledRemoved, styledAdded...) {
				_, _ = fmt.Fprintf(&rendered, "%s%s\n", strings.Repeat(" ", diffBodyIndent), line)
			}
			index = change.next
			continue
		}
		_, _ = fmt.Fprintf(
			&rendered,
			"%s%s\n",
			strings.Repeat(" ", diffBodyIndent),
			styleDiffLine(lines[index], color),
		)
		index++
	}
	return rendered.String()
}

// renderSideBySideUnifiedDiff aligns removed and added lines into equal-width
// columns while retaining unified-diff headers and hunks.
func renderSideBySideUnifiedDiff(lines []string, width int) string {
	if len(lines) < 2 {
		return renderUnifiedDiff(lines, true)
	}

	const (
		columnGap = 2
	)
	columnWidth := (width - diffBodyIndent - columnGap) / 2
	cellStyle := lipgloss.NewStyle().Width(columnWidth)

	var rendered strings.Builder
	writeRow := func(before, after string) {
		before = ansi.Wordwrap(before, columnWidth, ",:")
		after = ansi.Wordwrap(after, columnWidth, ",:")
		row := lipgloss.JoinHorizontal(
			lipgloss.Top,
			cellStyle.Render(before),
			strings.Repeat(" ", columnGap),
			cellStyle.Render(after),
		)
		_, _ = fmt.Fprintf(
			&rendered,
			"%s\n",
			indentBlock(row, diffBodyIndent),
		)
	}

	writeRow(styleDiffLine(lines[0], true), styleDiffLine(lines[1], true))
	for index := 2; index < len(lines); {
		if strings.HasPrefix(lines[index], "@@") {
			_, _ = fmt.Fprintf(
				&rendered,
				"%s%s\n",
				strings.Repeat(" ", diffBodyIndent),
				styleDiffLine(lines[index], true),
			)
			index++
			continue
		}

		change := scanDiffChange(lines, index)
		if len(change.removed) != 0 || len(change.added) != 0 {
			for pair := 0; pair < max(len(change.removed), len(change.added)); pair++ {
				var beforeLine, afterLine string
				switch {
				case pair < len(change.removed) && pair < len(change.added):
					beforeLine, afterLine = renderChangedLinePair(
						change.removed[pair],
						change.added[pair],
					)
				case pair < len(change.removed):
					beforeLine = styleDiffLine(change.removed[pair], true)
				default:
					afterLine = styleDiffLine(change.added[pair], true)
				}
				writeRow(beforeLine, afterLine)
			}
			index = change.next
			continue
		}

		context := styleDiffLine(lines[index], true)
		writeRow(context, context)
		index++
	}
	return rendered.String()
}

type diffChange struct {
	removed []string
	added   []string
	next    int
}

// scanDiffChange groups adjacent removed and added lines into one replacement block.
func scanDiffChange(lines []string, start int) diffChange {
	removedEnd := start
	for removedEnd < len(lines) && isRemovedDiffLine(lines[removedEnd]) {
		removedEnd++
	}

	addedEnd := removedEnd
	for addedEnd < len(lines) && isAddedDiffLine(lines[addedEnd]) {
		addedEnd++
	}

	return diffChange{
		removed: lines[start:removedEnd],
		added:   lines[removedEnd:addedEnd],
		next:    addedEnd,
	}
}

// indentBlock applies the same left margin to every rendered line.
func indentBlock(value string, spaces int) string {
	prefix := strings.Repeat(" ", spaces)
	return prefix + strings.ReplaceAll(value, "\n", "\n"+prefix)
}

// isRemovedDiffLine distinguishes content removals from the --- file header.
func isRemovedDiffLine(line string) bool {
	return strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---")
}

// isAddedDiffLine distinguishes content additions from the +++ file header.
func isAddedDiffLine(line string) bool {
	return strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++")
}

// styleDiffLine applies semantic colors to headers, hunks, context, and changes.
func styleDiffLine(line string, color bool) string {
	if !color {
		return line
	}
	switch {
	case strings.HasPrefix(line, "---"), isRemovedDiffLine(line):
		return lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Render(line)
	case strings.HasPrefix(line, "+++"), isAddedDiffLine(line):
		return lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Render(line)
	case strings.HasPrefix(line, "@@"):
		return lipgloss.NewStyle().Foreground(lipgloss.Color("14")).Render(line)
	default:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render(line)
	}
}

// renderChangedLinePair highlights only the changed span within paired lines.
func renderChangedLinePair(before, after string) (string, string) {
	if !isRemovedDiffLine(before) || !isAddedDiffLine(after) {
		return styleDiffLine(before, true), styleDiffLine(after, true)
	}

	prefix, removed, added, suffix := changedParts(before[1:], after[1:])
	removedStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	addedStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	removedHighlight := removedStyle.
		Background(lipgloss.Color("52")).
		Bold(true)
	addedHighlight := addedStyle.
		Background(lipgloss.Color("22")).
		Bold(true)

	return removedStyle.Render("-"+prefix) +
			removedHighlight.Render(removed) +
			removedStyle.Render(suffix),
		addedStyle.Render("+"+prefix) +
			addedHighlight.Render(added) +
			addedStyle.Render(suffix)
}

// changedParts separates two lines into their shared prefix, changed middle,
// and shared suffix using runes rather than bytes.
func changedParts(before, after string) (prefix, removed, added, suffix string) {
	beforeRunes := []rune(before)
	afterRunes := []rune(after)
	prefixLength := 0
	for prefixLength < min(len(beforeRunes), len(afterRunes)) &&
		beforeRunes[prefixLength] == afterRunes[prefixLength] {
		prefixLength++
	}

	suffixLength := 0
	for suffixLength < len(beforeRunes)-prefixLength &&
		suffixLength < len(afterRunes)-prefixLength &&
		beforeRunes[len(beforeRunes)-1-suffixLength] ==
			afterRunes[len(afterRunes)-1-suffixLength] {
		suffixLength++
	}

	beforeChangeEnd := len(beforeRunes) - suffixLength
	afterChangeEnd := len(afterRunes) - suffixLength
	return string(beforeRunes[:prefixLength]),
		string(beforeRunes[prefixLength:beforeChangeEnd]),
		string(afterRunes[prefixLength:afterChangeEnd]),
		string(beforeRunes[beforeChangeEnd:])
}

// formatDiffValue pretty-prints JSON and substitutes readable absence markers
// for missing local or LaunchDarkly resources.
func formatDiffValue(value json.RawMessage, label string) (string, error) {
	if len(value) == 0 || bytes.Equal(value, []byte("null")) {
		if strings.HasPrefix(label, "LaunchDarkly") {
			return missingInLaunchDarkly, nil
		}
		return missingLocally, nil
	}
	var formatted bytes.Buffer
	if err := json.Indent(&formatted, value, "", "  "); err != nil {
		return "", fmt.Errorf("format variation diff: %w", err)
	}
	return formatted.String(), nil
}

func formatToolDetails(tool syncdomain.Tool) string {
	var rendered strings.Builder
	if tool.Description != nil && *tool.Description != "" {
		_, _ = fmt.Fprintf(&rendered, "Description: %s", *tool.Description)
	}
	writeDiffValue(&rendered, "Schema", tool.Schema, 0)
	if len(tool.CustomParameters) != 0 {
		writeDiffValue(&rendered, "Custom parameters", tool.CustomParameters, 0)
	}
	if len(tool.Tags) != 0 {
		writeDiffValue(&rendered, "Tags", tool.Tags, 0)
	}
	return strings.TrimPrefix(rendered.String(), "\n")
}

func formatSkillDetails(skill syncdomain.Skill) string {
	var rendered strings.Builder
	if skill.Description != "" {
		_, _ = fmt.Fprintf(&rendered, "Description: %s", skill.Description)
	}
	if skill.Markdown != "" {
		if rendered.Len() > 0 {
			rendered.WriteString("\n")
		}
		rendered.WriteString("Markdown:\n")
		rendered.WriteString(indentBlock(strings.TrimSpace(skill.Markdown), 2))
	}
	if rendered.Len() == 0 {
		return "(attached)"
	}
	return rendered.String()
}

// writeDiffValue writes one labeled value as an indented YAML-like block.
func writeDiffValue(rendered *strings.Builder, label string, value any, indent int) {
	padding := strings.Repeat(" ", indent)
	switch value := value.(type) {
	case map[string]any:
		if len(value) == 0 {
			_, _ = fmt.Fprintf(rendered, "\n%s%s: {}", padding, label)
			return
		}
		_, _ = fmt.Fprintf(rendered, "\n%s%s:", padding, label)
		writeDiffMap(rendered, value, indent+2)
	case []string:
		_, _ = fmt.Fprintf(rendered, "\n%s%s:", padding, label)
		for _, item := range value {
			_, _ = fmt.Fprintf(rendered, "\n%s- %s", strings.Repeat(" ", indent+2), item)
		}
	case []any:
		if len(value) == 0 {
			_, _ = fmt.Fprintf(rendered, "\n%s%s: []", padding, label)
			return
		}
		_, _ = fmt.Fprintf(rendered, "\n%s%s:", padding, label)
		writeDiffList(rendered, value, indent+2)
	case nil:
		_, _ = fmt.Fprintf(rendered, "\n%s%s: null", padding, label)
	default:
		_, _ = fmt.Fprintf(rendered, "\n%s%s: %v", padding, label, value)
	}
}

// writeDiffMap writes each entry of a map in key order.
func writeDiffMap(rendered *strings.Builder, values map[string]any, indent int) {
	for _, key := range slices.Sorted(maps.Keys(values)) {
		writeDiffValue(rendered, key, values[key], indent)
	}
}

// writeDiffList writes each item of a list. A map or a list in the list
// starts on the line after its dash.
func writeDiffList(rendered *strings.Builder, values []any, indent int) {
	padding := strings.Repeat(" ", indent)
	for _, value := range values {
		switch nested := value.(type) {
		case map[string]any:
			if len(nested) == 0 {
				_, _ = fmt.Fprintf(rendered, "\n%s- {}", padding)
				continue
			}
			_, _ = fmt.Fprintf(rendered, "\n%s-", padding)
			writeDiffMap(rendered, nested, indent+2)
		case []any:
			if len(nested) == 0 {
				_, _ = fmt.Fprintf(rendered, "\n%s- []", padding)
				continue
			}
			_, _ = fmt.Fprintf(rendered, "\n%s-", padding)
			writeDiffList(rendered, nested, indent+2)
		case nil:
			_, _ = fmt.Fprintf(rendered, "\n%s- null", padding)
		default:
			_, _ = fmt.Fprintf(rendered, "\n%s- %v", padding, value)
		}
	}
}

// terminalWidth returns zero for redirected output or unavailable terminal metadata.
func terminalWidth(out io.Writer) int {
	file, ok := out.(*os.File)
	if !ok || !term.IsTerminal(int(file.Fd())) {
		return 0
	}
	width, _, err := term.GetSize(int(file.Fd()))
	if err != nil {
		return 0
	}
	return width
}
