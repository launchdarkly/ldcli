package prompt

import (
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncadapter "github.com/launchdarkly/ldcli/internal/sync/adapter"
	synclocal "github.com/launchdarkly/ldcli/internal/sync/local"
)

// The status words of a listed item.
const (
	listStatusCanSync    = "can be synced"
	listStatusCannotSync = "cannot be synced"
)

// linkListItem is one value of a file in the output of link --list.
type linkListItem struct {
	Kind   string   `json:"kind"`
	ID     string   `json:"id"`
	Line   int      `json:"line"`
	Select string   `json:"select"`
	Map    []string `json:"map"`
	Status string   `json:"status"`
	Reason string   `json:"reason"`
	// Command links the item. It names no target, so the link asks for it.
	Command string `json:"command"`
	// subject names the part of the item that sync writes, for example
	// "Its instructions" or "The whole string".
	subject string
	// target names what the part becomes, for example "the prompt".
	target string
}

// runList reads the file of a link and lists the values that --select can
// pick, with the link command of each one. It calls LaunchDarkly for nothing.
func (runner Runner) runList(options Options, workspace syncWorkspace, action ListAction) error {
	outputKind, err := checkOutputKind(options.OutputKind)
	if err != nil {
		return err
	}
	reference, err := synclocal.NewSourceReference(workspace.root, options.WorkingDirectory, action.File, "", nil)
	if err != nil {
		return err
	}
	id := syncdomain.ResourceID{Kind: action.Kind}
	format, err := syncadapter.InferFormat(id, reference.File)
	if err != nil {
		return err
	}
	reference.Format = format
	bundle, err := synclocal.ReadSourceBundle(workspace.root, reference)
	if err != nil {
		return err
	}
	found, err := syncadapter.List(bundle, format, action.Kind)
	if err != nil {
		return err
	}
	items := make([]linkListItem, 0, len(found))
	for _, item := range found {
		items = append(items, newLinkListItem(action.Kind, action.File, item))
	}
	if outputKind == outputJSON {
		return writeJSON(options.Output, items)
	}
	writeLinkList(options.Output, action.Kind, action.File, items)
	return nil
}

// newLinkListItem builds the output of one listed value.
func newLinkListItem(kind syncdomain.Kind, file string, item syncadapter.ListItem) linkListItem {
	fields := slices.Sorted(maps.Keys(item.Map))
	output := linkListItem{
		Kind:    item.Kind,
		ID:      item.ID,
		Line:    item.Line,
		Select:  item.Select,
		Map:     make([]string, 0, len(fields)),
		Status:  listStatusCanSync,
		Reason:  item.Reason,
		Command: linkListCommand(kind, file, item, fields),
		subject: listSubject(item, fields),
		target:  listTarget(kind, fields),
	}
	for _, field := range fields {
		output.Map = append(output.Map, field+"="+item.Map[field])
	}
	if !item.CanSync() {
		output.Status = listStatusCannotSync
	}
	return output
}

// linkListCommand builds the link command of one value. The command leaves
// out a select or a map that the format fills.
func linkListCommand(kind syncdomain.Kind, file string, item syncadapter.ListItem, fields []string) string {
	command := fmt.Sprintf("ldcli sync %s link --file %s", kindScope(kind), shellWord(file))
	if !item.DefaultSelect {
		command += " --select " + shellWord(item.Select)
	}
	if !item.DefaultMap {
		for _, field := range fields {
			command += " --map " + shellWord(field+"="+item.Map[field])
		}
	}
	return command
}

// kindScope is the sync command of a kind: prompts, tools, or skills.
func kindScope(kind syncdomain.Kind) syncdomain.Scope {
	if kind == syncdomain.KindVariation {
		return syncdomain.ScopePrompts
	}
	return syncdomain.Scope(kind + "s")
}

// listSubject names the part of an item that sync writes.
func listSubject(item syncadapter.ListItem, fields []string) string {
	if item.Whole() {
		return "The whole string"
	}
	names := make([]string, 0, len(fields))
	for _, field := range fields {
		path := item.Map[field]
		if at := strings.LastIndex(path, "."); at >= 0 {
			path = path[at+1:]
		}
		names = append(names, path)
	}
	if len(names) == 0 {
		return "Its text"
	}
	return "Its " + strings.Join(names, " and ")
}

// listTarget names what the mapped part of an item becomes in LaunchDarkly.
func listTarget(kind syncdomain.Kind, fields []string) string {
	switch kind {
	case syncdomain.KindTool:
		return "the description of the tool"
	case syncdomain.KindSkill:
		if len(fields) == 1 && fields[0] == string(syncdomain.FieldMarkdown) {
			return "the body of the skill"
		}
		if len(fields) == 1 && fields[0] == string(syncdomain.FieldDescription) {
			return "the description of the skill"
		}
		return "the skill"
	default:
		return "the prompt"
	}
}

// writeLinkList writes the listed values for a person to read: one numbered
// block for each value, with its status and its link command.
func writeLinkList(out io.Writer, kind syncdomain.Kind, file string, items []linkListItem) {
	noun := kindNoun(kind)
	if len(items) == 0 {
		fmt.Fprintf(out, "Found no %ss in %s.\n", noun, file)
		return
	}
	fmt.Fprintf(out, "Found %s in %s.\n", countOf(len(items), noun), file)
	width := len(fmt.Sprint(len(items)))
	indent := strings.Repeat(" ", width+2)
	canSync := false
	for index, item := range items {
		fmt.Fprintf(out, "\n%*d. %s (%s)\n", width, index+1, item.ID, listPlace(item))
		if item.Status == listStatusCanSync {
			canSync = true
			fmt.Fprintf(out, "%s%s can be synced as %s.\n", indent, item.subject, item.target)
			fmt.Fprintf(out, "%s%s\n", indent, item.Command)
			continue
		}
		problem, fix := splitFix(item.Reason)
		fmt.Fprintf(out, "%sCannot be synced: %s\n", indent, problem)
		if fix != "" {
			fmt.Fprintf(out, "%s%s\n", indent, fix)
		}
	}
	if canSync {
		target := noun
		if kind == syncdomain.KindVariation {
			target = "variation"
		}
		fmt.Fprintf(out, "\nRun a command to link it. Add %s to name the %s, or answer the questions.\n",
			targetFlagNames(kind), target)
	}
}

// listPlace names the kind of an item and its line, for example "agent,
// line 12".
func listPlace(item linkListItem) string {
	if item.Line == 0 {
		return item.Kind
	}
	return fmt.Sprintf("%s, line %d", item.Kind, item.Line)
}

// targetFlagNames names the flags that skip the questions of a link.
func targetFlagNames(kind syncdomain.Kind) string {
	if kind == syncdomain.KindVariation {
		return "--project, --config-key, and --key"
	}
	return "--project and --key"
}

// splitFix splits a reason into its problem and its last sentence, which
// tells the fix. A reason of one sentence has no fix.
func splitFix(reason string) (problem, fix string) {
	at := strings.LastIndex(reason, ". ")
	if at < 0 {
		return reason, ""
	}
	return reason[:at+1], reason[at+2:]
}

// plainShellWord matches a command line word that needs no quotes.
var plainShellWord = regexp.MustCompile(`^[A-Za-z0-9_./=@%+:,-]+$`)

// shellWord quotes a word for a POSIX shell when it needs quotes.
func shellWord(word string) string {
	if word != "" && plainShellWord.MatchString(word) {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}
