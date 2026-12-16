package prompt

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncconsole "github.com/launchdarkly/ldcli/internal/sync/console"
	synclocal "github.com/launchdarkly/ldcli/internal/sync/local"
)

// The output kinds that the --output flag selects.
const (
	outputPlaintext = "plaintext"
	outputMarkdown  = "markdown"
	outputJSON      = "json"
)

// OutcomeStatus is the result of one planned action.
type OutcomeStatus string

const (
	OutcomeSucceeded OutcomeStatus = "succeeded"
	OutcomeFailed    OutcomeStatus = "failed"
	OutcomeSkipped   OutcomeStatus = "skipped"
)

// ResourceOutcome is the result of the action of one planned resource.
type ResourceOutcome struct {
	ID     ResourceID    `json:"-"`
	Action Action        `json:"action"`
	Status OutcomeStatus `json:"status"`
	Error  string        `json:"error,omitempty"`
	// Version is the version that LaunchDarkly has after a write to a tool or
	// a skill, or after a pull of one.
	Version int `json:"version,omitempty"`
	// pins are the tool and skill versions of a variation that sync wrote to
	// LaunchDarkly.
	pins []syncdomain.AttachmentRef
}

// resourceOutput is the identity of a resource in JSON output.
type resourceOutput struct {
	ResourceKind string `json:"resourceKind"`
	ProjectKey   string `json:"projectKey"`
	LookupKey    string `json:"lookupKey"`
}

func newResourceOutput(id ResourceID) resourceOutput {
	return resourceOutput{ResourceKind: string(id.Kind), ProjectKey: id.ProjectKey, LookupKey: id.LookupKey}
}

type sourceOutput struct {
	File         string                   `json:"file"`
	Format       string                   `json:"format"`
	Select       string                   `json:"select"`
	Map          map[string]string        `json:"map"`
	Direction    syncdomain.SyncDirection `json:"direction"`
	Dependencies []string                 `json:"dependencies,omitempty"`
}

func plannedSource(resource PlannedResource) *sourceOutput {
	if resource.Source == nil {
		return nil
	}
	return &sourceOutput{
		File: resource.Source.File, Format: resource.Source.Format,
		Select: resource.Source.Select, Map: resource.Source.Map,
		Direction: resource.Direction, Dependencies: resource.SourceDependencies,
	}
}

// writePlanOutput writes the plan in the selected output kind. Plain text and
// Markdown show a full diff for a conflict, and for every row when showDiffs
// is true.
func writePlanOutput(out io.Writer, outputKind string, plan Plan, showDiffs bool) error {
	outputKind, err := checkOutputKind(outputKind)
	if err != nil {
		return err
	}
	if outputKind != outputJSON {
		return writePlanReview(out, outputKind, plan, terminalWidth(out), showDiffs)
	}

	type planResourceOutput struct {
		resourceOutput
		Action          Action               `json:"action"`
		SyncedElsewhere bool                 `json:"syncedElsewhere,omitempty"`
		Suggestion      string               `json:"suggestion,omitempty"`
		Error           string               `json:"error,omitempty"`
		ErrorCode       syncdomain.ErrorCode `json:"errorCode,omitempty"`
		ErrorFile       string               `json:"errorFile,omitempty"`
		ErrorLine       int                  `json:"errorLine,omitempty"`
		ErrorColumn     int                  `json:"errorColumn,omitempty"`
		NextStep        string               `json:"nextStep,omitempty"`
		Diff            variationDiffFields  `json:"diff,omitempty"`
		Files           []fileDiffOutput     `json:"files,omitempty"`
		Source          *sourceOutput        `json:"source,omitempty"`
	}
	resources := make([]planResourceOutput, 0, len(plan.Resources))
	for _, resource := range plan.Resources {
		item := planResourceOutput{
			resourceOutput:  newResourceOutput(resource.ID),
			Action:          resource.Action,
			SyncedElsewhere: resource.SyncedElsewhere,
			Suggestion:      staleSuggestion(resource),
			Error:           resource.Error,
			Diff:            resource.Diff,
			Files:           fileDiffOutputs(resource.Files),
			Source:          plannedSource(resource),
		}
		if resource.Problem != nil {
			item.ErrorCode = resource.Problem.Code
			item.ErrorFile = resource.Problem.File
			item.ErrorLine = resource.Problem.Line
			item.ErrorColumn = resource.Problem.Column
			item.NextStep = resource.Problem.Suggestion
		}
		resources = append(resources, item)
	}
	return writeJSON(out, jsonDocument(resources, plan))
}

// jsonDocument is the top-level JSON document: the resources, plus notes such
// as a push skipped because the variation is managed in LaunchDarkly.
func jsonDocument(resources any, plan Plan) map[string]any {
	document := map[string]any{"resources": resources}
	var notes []string
	for _, resource := range plan.Resources {
		if resource.showsManagedNote() {
			notes = append(notes, syncdomain.ManagedInLaunchDarklyMessage(resource.ID))
		}
	}
	notes = append(notes, plan.flagNotes...)
	if len(notes) > 0 {
		document["notes"] = notes
	}
	return document
}

// writeOutcomeOutput writes the result of each action, which includes
// failures. Plain text and Markdown take the reason of each result from the
// plan that produced the outcomes.
func writeOutcomeOutput(out io.Writer, outputKind string, plan Plan, outcomes []ResourceOutcome) error {
	outputKind, err := checkOutputKind(outputKind)
	if err != nil {
		return err
	}
	planned := make(map[ResourceID]PlannedResource, len(plan.Resources))
	for _, resource := range plan.Resources {
		planned[resource.ID] = resource
	}
	if outputKind == outputJSON {
		type outcomeOutput struct {
			resourceOutput
			ResourceOutcome
			Create *skillCreateOutput `json:"create,omitempty"`
			Source *sourceOutput      `json:"source,omitempty"`
		}
		resources := make([]outcomeOutput, 0, len(outcomes))
		for _, outcome := range outcomes {
			resources = append(resources, outcomeOutput{
				resourceOutput: newResourceOutput(outcome.ID), ResourceOutcome: outcome,
				Create: skillCreate(planned[outcome.ID]), Source: plannedSource(planned[outcome.ID]),
			})
		}
		return writeJSON(out, jsonDocument(resources, plan))
	}

	var rows []reviewRow
	var failures []ResourceOutcome
	recorded, inSync := 0, 0
	for _, outcome := range outcomes {
		resource := planned[outcome.ID]
		switch {
		case outcome.Status != OutcomeSucceeded:
			failures = append(failures, outcome)
		case outcome.Action == ActionInSync && resource.SyncedElsewhere:
			recorded++
		case outcome.Action == ActionInSync:
			inSync++
		default:
			rows = append(rows, reviewRow{
				kind:  outcome.ID.Kind,
				cells: []string{actionWordFor(resource).result, outcome.ID.String(), resultReason(resource, outcome)},
			})
		}
	}

	console := syncconsole.New(out)
	width := terminalWidth(out)
	if len(rows) != 0 {
		writeRows(console, outputKind, []string{"Result", "Resource", "Reason"}, rows, width)
		_ = console.Line("")
	}
	for _, failure := range failures {
		_ = console.Wrapf(width, failedIndent, "Failed: %s: %s\n", failure.ID.Label(), failure.Error)
	}
	_ = console.Line(resultTotals(len(rows), len(failures), recorded, inSync))
	return nil
}

// skillCreateOutput is the name that sync sends when it creates a skill, and
// where the name comes from.
type skillCreateOutput struct {
	Name       string `json:"name"`
	NameSource string `json:"nameSource"`
}

// skillCreate returns the name of the skill that a row creates, or nil for a
// row that creates no skill.
func skillCreate(resource PlannedResource) *skillCreateOutput {
	if resource.Action != ActionCreateServer || resource.LocalAttachment == nil || resource.LocalAttachment.Skill == nil {
		return nil
	}
	return &skillCreateOutput{Name: resource.LocalAttachment.Skill.CreateName(), NameSource: resource.nameSource}
}

// checkOutputKind returns the output kind. An empty kind is plain text.
func checkOutputKind(outputKind string) (string, error) {
	switch outputKind {
	case "":
		return outputPlaintext, nil
	case outputPlaintext, outputMarkdown, outputJSON:
		return outputKind, nil
	default:
		return "", fmt.Errorf("unsupported output kind %q", outputKind)
	}
}

// writePlanReview writes the plan for a person to read: a summary line, and
// then one row for each change under a heading for its resource kind. Rows
// that are in sync count only in the summary. Each row shows the size of its
// diff. The full diff follows a conflict, and every row when showDiffs is true.
func writePlanReview(out io.Writer, outputKind string, plan Plan, width int, showDiffs bool) error {
	console := syncconsole.New(out)
	if len(plan.Resources) == 0 {
		_ = console.Line(emptyPlanMessage(plan.Scope))
		return nil
	}
	_ = console.Line(planSummary(plan))

	color := outputKind != outputMarkdown && width > 0
	var rows []reviewRow
	for _, resource := range plan.Resources {
		if resource.Action == ActionInSync {
			continue
		}
		presentation := diffPresentation(resource)
		added, removed, err := diffSize(resource.Diff, resource.Files, presentation)
		if err != nil {
			return err
		}
		row := reviewRow{
			kind:  resource.ID.Kind,
			cells: []string{actionWordFor(resource).plan, resource.ID.String(), planReason(resource), diffSizeText(added, removed, color)},
		}
		if len(resource.Diff) != 0 && (showDiffs || resource.Action == ActionConflict) {
			if row.diff, err = renderVariationDiff(resource.Diff, resource.Files, outputKind, width, presentation); err != nil {
				return err
			}
		}
		rows = append(rows, row)
	}
	if len(rows) != 0 {
		_ = console.Line("")
		writeRows(console, outputKind, []string{"Action", "Resource", "Reason", "Size"}, rows, width)
	}
	return nil
}

// emptyPlanMessage tells the user how to start syncing the kinds of a scope.
func emptyPlanMessage(scope syncdomain.Scope) string {
	switch scope {
	case syncdomain.ScopeAll:
		return nothingToSync
	case syncdomain.ScopeTools, syncdomain.ScopeSkills:
		return fmt.Sprintf("No %s are synced in this repository. To start, run ldcli sync %s add.", scope, scope)
	default:
		return "No prompt variations are synced in this repository. To start, run ldcli sync prompts add."
	}
}

// writePlanNotes writes one line for each resource that another working copy
// synced after this working copy wrote its sync.lock file, and one line for
// the standalone tool and skill files that a prompts plan leaves out. The
// notes wrap at width columns, and a width of zero means no wrapping.
func writePlanNotes(out io.Writer, plan Plan, width int) {
	console := syncconsole.New(out)
	for _, resource := range plan.Resources {
		if resource.SyncedElsewhere {
			_ = console.Wrapf(width, noteIndent,
				"Note: Another working copy synced %s after your sync.lock. %s\n", resource.ID.Label(), staleSuggestion(resource),
			)
		}
		if resource.showsManagedNote() {
			_ = console.Wrapf(width, noteIndent, "Note: %s\n", syncdomain.ManagedInLaunchDarklyMessage(resource.ID))
		}
	}
	for _, note := range plan.flagNotes {
		_ = console.Wrapf(width, noteIndent, "Note: %s\n", note)
	}

	var counts []string
	total := 0
	for _, kind := range []syncdomain.Kind{syncdomain.KindSkill, syncdomain.KindTool} {
		if count := plan.standalone[kind]; count != 0 {
			counts = append(counts, countOf(count, "standalone "+kindNoun(kind)))
			total += count
		}
	}
	if total != 0 {
		verb := "are"
		if total == 1 {
			verb = "is"
		}
		_ = console.Wrapf(width, noteIndent,
			"Note: %s %s not in this plan. Run ldcli sync all to include them.\n", strings.Join(counts, " and "), verb)
	}
}

// writeRepinNotes writes one line for each local variation that uses a tool or
// a skill that a sync of tools or skills pushed. That sync does not write
// variations, so the variation repins on the next sync of prompts. The notes
// wrap at width columns.
func writeRepinNotes(out io.Writer, plan Plan, outcomes []ResourceOutcome, width int) {
	if plan.Scope.Includes(syncdomain.KindVariation) {
		return
	}
	console := syncconsole.New(out)
	for index, outcome := range outcomes {
		if outcome.Status != OutcomeSucceeded || !outcome.Action.changesServer() {
			continue
		}
		for _, variation := range plan.Resources[index].usedBy {
			_ = console.Wrapf(width, noteIndent,
				"Note: Prompt %s uses %s %s. It repins on the next ldcli sync prompts or ldcli sync all.\n",
				variation, outcome.ID.Kind, outcome.ID.LookupKey)
		}
	}
}

// planSummary describes the plan in one line, for example
// "3 changes: 1 prompt push, 2 prompt pull. 1 conflict. 4 in sync."
func planSummary(plan Plan) string {
	type change struct {
		kind syncdomain.Kind
		word int
	}
	counts := make(map[change]int)
	var changes, conflicts, failures, records, inSync int
	for _, resource := range plan.Resources {
		switch {
		case resource.Action == ActionInSync && resource.SyncedElsewhere:
			// The row has nothing to pull or push, but the apply writes this
			// copy's entry to the remote manifest over the other copy's entry.
			records++
		case resource.Action == ActionInSync:
			inSync++
		case resource.Action == ActionConflict:
			conflicts++
		case resource.Action == ActionError:
			failures++
		default:
			changes++
			counts[change{kind: resource.ID.Kind, word: actionWordIndex(resource)}]++
		}
	}

	var clauses []string
	if changes != 0 {
		var phrases []string
		for _, key := range slices.SortedFunc(maps.Keys(counts), func(left, right change) int {
			return cmp.Or(strings.Compare(string(left.kind), string(right.kind)), cmp.Compare(left.word, right.word))
		}) {
			phrases = append(phrases, fmt.Sprintf("%d %s %s", counts[key], kindNoun(key.kind), actionWords[key.word].plan))
		}
		clauses = append(clauses, fmt.Sprintf("%s: %s.", countOf(changes, "change"), strings.Join(phrases, ", ")))
	}
	if conflicts != 0 {
		clauses = append(clauses, countOf(conflicts, "conflict")+".")
	}
	if failures != 0 {
		clauses = append(clauses, countOf(failures, "error")+".")
	}
	if records != 0 {
		clauses = append(clauses, manifestEntries(records)+" to record.")
	}
	if len(clauses) == 0 {
		clauses = append(clauses, "No changes.")
	}
	if inSync != 0 {
		clauses = append(clauses, fmt.Sprintf("%d in sync.", inSync))
	}
	return strings.Join(clauses, " ")
}

// resultTotals describes the results in one line, for example
// "3 applied, 1 failed. 4 in sync." A row that another working copy synced
// and that is in sync counts as a recorded manifest entry.
func resultTotals(applied, failed, recorded, inSync int) string {
	totals := fmt.Sprintf("%d applied", applied)
	if failed != 0 {
		totals += fmt.Sprintf(", %d failed", failed)
	}
	if recorded != 0 {
		totals += ", " + manifestEntries(recorded) + " recorded"
	}
	totals += "."
	if inSync != 0 {
		totals += fmt.Sprintf(" %d in sync.", inSync)
	}
	return totals
}

// actionWord is how a plan row and a result row name one action. A push that
// changes only attachment pins is a repin.
type actionWord struct {
	action Action
	repin  bool
	plan   string
	result string
}

// actionWords lists the word of each action. A plan summary counts the
// changes in this order.
var actionWords = []actionWord{
	{action: ActionCreateServer, plan: "create", result: "created"},
	{action: ActionUpdateServer, plan: "push", result: "pushed"},
	{action: ActionUpdateServer, repin: true, plan: "repin", result: "repinned"},
	{action: ActionUpdateLocal, plan: "pull", result: "pulled"},
	{action: ActionDeleteLocal, plan: "delete", result: "deleted"},
	{action: ActionUpdateManifest, plan: "record", result: "recorded"},
	{action: ActionRemoveManifest, plan: "forget", result: "forgot"},
	{action: ActionConflict, plan: "conflict", result: "not applied"},
	{action: ActionError, plan: "error", result: "not applied"},
}

func actionWordIndex(resource PlannedResource) int {
	repin := repinsOnly(resource)
	return slices.IndexFunc(actionWords, func(word actionWord) bool {
		return word.action == resource.Action && word.repin == repin
	})
}

func actionWordFor(resource PlannedResource) actionWord {
	if index := actionWordIndex(resource); index >= 0 {
		return actionWords[index]
	}
	return actionWord{}
}

// repinsOnly reports whether a push changes only the tool and skill versions
// that LaunchDarkly pins, and no content.
func repinsOnly(resource PlannedResource) bool {
	return resource.Action == ActionUpdateServer &&
		resource.ServerHasStaleAttachmentPins &&
		resource.LocalFingerprint == resource.ServerFingerprint
}

// planReason gives the short reason of a plan row, for example
// "instructions changed in LaunchDarkly".
func planReason(resource PlannedResource) string {
	switch {
	case resource.Action == ActionCreateServer && resource.LocalAttachment != nil && resource.LocalAttachment.Skill != nil:
		return fmt.Sprintf("new, name %q", resource.LocalAttachment.Skill.CreateName())
	case resource.Action == ActionCreateServer && resource.createsConfig:
		configKey, _, _ := resource.ID.VariationKeys()
		return fmt.Sprintf("new, creates config %q", configKey)
	case resource.Action == ActionCreateServer:
		return "new"
	case repinsOnly(resource):
		return repinReason(resource.Diff["attachment versions"])
	case resource.directionOverride && resource.Action == ActionUpdateServer:
		return "the repository owns it, the LaunchDarkly change is replaced"
	case resource.directionOverride && resource.Action == ActionUpdateLocal:
		return "LaunchDarkly owns it, the local change is replaced"
	case resource.Action == ActionUpdateServer:
		return changedFieldsReason(resource, "changed")
	case resource.Action == ActionUpdateLocal && !resource.hasLocal():
		return "local file missing"
	case resource.Action == ActionUpdateLocal:
		return changedFieldsReason(resource, "changed in LaunchDarkly")
	case resource.Action == ActionDeleteLocal:
		return "deleted in LaunchDarkly"
	case resource.Action == ActionUpdateManifest:
		return "same as LaunchDarkly"
	case resource.Action == ActionRemoveManifest:
		return "gone on both sides"
	case resource.serverNewer:
		return "LaunchDarkly has a newer version"
	case resource.Action == ActionConflict:
		return "changed on both sides"
	case resource.Action == ActionError:
		return shortCause(resource.Error)
	default:
		return ""
	}
}

// resultReason gives the short reason of a result row. A write names the new
// version of a tool or a skill. A variation write names the versions that it
// pins when the plan moved the pins. Otherwise the result has the reason of
// its plan row, for example "messages changed".
func resultReason(resource PlannedResource, outcome ResourceOutcome) string {
	if outcome.Version != 0 {
		return fmt.Sprintf("version %d", outcome.Version)
	}
	if len(outcome.pins) == 0 || !movesPins(resource) {
		return planReason(resource)
	}
	pins := make([]string, 0, len(outcome.pins))
	for _, pin := range outcome.pins {
		pins = append(pins, fmt.Sprintf("%s v%d", pin.Key, pin.Version))
	}
	return "pins " + strings.Join(pins, ", ")
}

// movesPins reports whether the plan row moves the tool or skill pins of a
// variation: LaunchDarkly pinned stale versions, or the attachments changed.
// A linked variation keeps its tools and skills inside the "projection" part,
// so a change to those keys counts too. A linked create has no server
// projection, so every key of its projection counts as changed.
func movesPins(resource PlannedResource) bool {
	if resource.ServerHasStaleAttachmentPins {
		return true
	}
	for _, field := range []string{"attachment versions", "tools", "skills"} {
		if _, ok := resource.Diff[field]; ok {
			return true
		}
	}
	if part, ok := resource.Diff["projection"]; ok {
		for _, field := range changedKeys(part.Before, part.After) {
			if field == "tools" || field == "skills" {
				return true
			}
		}
	}
	return false
}

// changedFieldsReason names the fields that the diff of a row changes, for
// example "instructions, tools changed". A tool or skill row names the fields
// of the tool or the skill, for example "description changed".
func changedFieldsReason(resource PlannedResource, verb string) string {
	var fields []string
	if part, ok := resource.Diff["variation"]; ok {
		fields = append(fields, changedKeys(part.Before, part.After)...)
	}
	if part, ok := resource.Diff["projection"]; ok {
		fields = append(fields, changedKeys(part.Before, part.After)...)
	}
	for _, name := range []string{"tools", "skills"} {
		part, ok := resource.Diff[name]
		switch {
		case !ok:
		case resource.ID.Kind == syncdomain.KindVariation:
			fields = append(fields, name)
		default:
			fields = append(fields, changedKeys(onlyItem(part.Before), onlyItem(part.After))...)
		}
	}
	if len(fields) == 0 {
		return verb
	}
	return strings.Join(fields, ", ") + " " + verb
}

// changedKeys returns the top-level keys of two JSON objects whose values differ.
func changedKeys(before, after json.RawMessage) []string {
	var beforeFields, afterFields map[string]json.RawMessage
	_ = json.Unmarshal(before, &beforeFields)
	_ = json.Unmarshal(after, &afterFields)
	keys := slices.Collect(maps.Keys(beforeFields))
	for key := range afterFields {
		if _, ok := beforeFields[key]; !ok {
			keys = append(keys, key)
		}
	}
	keys = slices.DeleteFunc(keys, func(key string) bool { return bytes.Equal(beforeFields[key], afterFields[key]) })
	slices.Sort(keys)
	return keys
}

// onlyItem returns the one item of a JSON list, or nil.
func onlyItem(list json.RawMessage) json.RawMessage {
	var items []json.RawMessage
	if json.Unmarshal(list, &items) != nil || len(items) != 1 {
		return nil
	}
	return items[0]
}

// repinReason names each tool and skill that a repin moves, for example
// "search to v4".
func repinReason(versions variationFieldDiff) string {
	var latest map[string]map[string]int
	_ = json.Unmarshal(versions.After, &latest)
	var pins []string
	for _, group := range []string{"tools", "skills"} {
		for _, key := range slices.Sorted(maps.Keys(latest[group])) {
			pins = append(pins, fmt.Sprintf("%s to v%d", key, latest[group][key]))
		}
	}
	return strings.Join(pins, ", ")
}

// shortCause returns the first clause of an error message, so that a plan
// row stays short. Plan.BlockingError, which follows the plan, has the full
// error of every row.
func shortCause(message string) string {
	for _, separator := range []string{"; ", ". "} {
		message, _, _ = strings.Cut(message, separator)
	}
	return message
}

// diffSizeText formats a diff size, for example "+3 -1". A zero part is left
// out. When color is true, each part has the color of its diff lines.
func diffSizeText(added, removed int, color bool) string {
	var parts []string
	if added != 0 {
		parts = append(parts, styleDiffLine(fmt.Sprintf("+%d", added), color))
	}
	if removed != 0 {
		parts = append(parts, styleDiffLine(fmt.Sprintf("-%d", removed), color))
	}
	return strings.Join(parts, " ")
}

// reviewRow is one row of a plan or of its results. The cells are the action
// word, the resource, the reason, and for a plan the diff size. diff is the
// rendered diff that follows the row, or empty.
type reviewRow struct {
	kind  syncdomain.Kind
	cells []string
	diff  string
}

// writeRows writes the rows under one heading for each resource kind. The rows
// must be in plan order, which keeps each kind together.
func writeRows(console syncconsole.Writer, outputKind string, headers []string, rows []reviewRow, width int) {
	var groups [][]reviewRow
	for start := 0; start < len(rows); {
		end := start + 1
		for end < len(rows) && rows[end].kind == rows[start].kind {
			end++
		}
		groups = append(groups, rows[start:end])
		start = end
	}
	if outputKind == outputMarkdown {
		writeMarkdownRows(console, headers, groups)
	} else {
		writeTextRows(console, len(headers), groups, width)
	}
}

// writeTextRows lines up the columns of every row. Each diff follows its row,
// with a blank line before the next row. When the rows are wider than the
// terminal, the reason cells wrap under their column, or the cells of each
// row stack one per line. See fitColumns.
func writeTextRows(console syncconsole.Writer, columns int, groups [][]reviewRow, width int) {
	widths := make([]int, columns)
	for _, group := range groups {
		for _, row := range group {
			for column, cell := range row.cells {
				widths[column] = max(widths[column], lipgloss.Width(cell))
			}
		}
	}
	widths, fits := fitColumns(widths, width)

	afterDiff := false
	for _, group := range groups {
		if afterDiff {
			_ = console.Line("")
		}
		_ = console.Line(reviewHeading(kindHeading(group[0].kind), width))
		for index, row := range group {
			if index > 0 && group[index-1].diff != "" {
				_ = console.Line("")
			}
			for _, line := range rowLines(row.cells, widths, width, fits) {
				_ = console.Line(line)
			}
			_ = console.Write(row.diff)
		}
		afterDiff = group[len(group)-1].diff != ""
	}
}

// writeMarkdownRows writes one table for each kind. The diffs follow the table.
func writeMarkdownRows(console syncconsole.Writer, headers []string, groups [][]reviewRow) {
	for index, group := range groups {
		if index > 0 {
			_ = console.Line("")
		}
		_ = console.Printf("### %s\n\n| %s |\n|%s\n",
			kindHeading(group[0].kind), strings.Join(headers, " | "), strings.Repeat(" --- |", len(headers)))
		for _, row := range group {
			cells := make([]string, len(row.cells))
			for column, cell := range row.cells {
				cells[column] = strings.ReplaceAll(cell, "|", `\|`)
			}
			_ = console.Printf("| %s |\n", strings.Join(cells, " | "))
		}
		for _, row := range group {
			if row.diff != "" {
				_ = console.Printf("\n#### `%s`\n", row.cells[1])
				_ = console.Write(row.diff)
			}
		}
	}
}

// kindNoun names one resource of a kind in plain text.
func kindNoun(kind syncdomain.Kind) string {
	if kind == syncdomain.KindVariation {
		return "prompt"
	}
	return string(kind)
}

// kindHeading is the heading above the rows of one kind, for example "Prompts".
func kindHeading(kind syncdomain.Kind) string {
	noun := kindNoun(kind)
	return strings.ToUpper(noun[:1]) + noun[1:] + "s"
}

// countOf formats a count with its noun, for example "1 change" or "2 changes".
func countOf(count int, noun string) string {
	if count != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", count, noun)
}

// manifestEntries counts manifest entries, for example "1 manifest entry"
// or "2 manifest entries".
func manifestEntries(count int) string {
	if count == 1 {
		return "1 manifest entry"
	}
	return fmt.Sprintf("%d manifest entries", count)
}

// staleSuggestion tells the user what to do when another working copy synced
// the resource. It returns an empty string for a resource that is not stale.
func staleSuggestion(resource PlannedResource) string {
	if !resource.SyncedElsewhere {
		return ""
	}
	switch resource.Action {
	case ActionUpdateLocal:
		return stalePullSentence(resource) + " Run git pull afterwards, so that your sync.lock and theirs agree."
	case ActionConflict:
		return staleConflictSentence(resource) + " Choose a side with --conflict or --resolve, " +
			"or run git pull to get the other change first and then run sync again."
	}
	return staleActionSentence(resource) + " Run git pull afterwards, so that both sync.lock files agree."
}

// stalePullSentence says why a stale row pulls. LaunchDarkly holds the other
// copy's change only when it differs from this copy's lock. When it still
// matches the lock, a LaunchDarkly rule or the managed setting turned a push
// of a local edit into the pull, or the file is missing.
func stalePullSentence(resource PlannedResource) string {
	switch {
	case resource.ServerFingerprint != resource.BaselineFingerprint:
		return "LaunchDarkly holds that change, so this sync pulls it."
	case !resource.hasLocal():
		return "Your file is missing, so this sync restores it from LaunchDarkly."
	default:
		return "A LaunchDarkly sync rule or the managed setting owns the resource, " +
			"so this sync pulls LaunchDarkly over your local edit."
	}
}

// staleConflictSentence says which local change blocks the pull of a stale
// row. The file itself changed, or a tool or skill that it uses changed.
func staleConflictSentence(resource PlannedResource) string {
	switch {
	case resource.attachmentConflict:
		return "A tool or skill that your file uses changed locally too."
	case resource.LocalFingerprint != resource.BaselineFingerprint:
		return "Your file changed too."
	default:
		return "A local change blocks the pull."
	}
}

// staleActionSentence names what the sync does for a stale row that neither
// pulls nor has a conflict. Each such row also writes this copy's entry to
// the remote manifest over the other copy's entry.
func staleActionSentence(resource PlannedResource) string {
	switch resource.Action {
	case ActionInSync, ActionUpdateManifest:
		return "This sync records your entry in the remote manifest."
	case ActionCreateServer:
		return "This sync creates your file in LaunchDarkly."
	case ActionUpdateServer:
		if repinsOnly(resource) {
			return "This sync repins the tools and skills of your file in LaunchDarkly."
		}
		return "This sync pushes your file to LaunchDarkly."
	case ActionDeleteLocal:
		return "This sync removes your file, because LaunchDarkly no longer has the resource."
	case ActionRemoveManifest:
		return "This sync forgets the resource in the remote manifest."
	case ActionError:
		return "This sync applies nothing to it until you fix the error."
	default:
		return "This sync writes your entry to the remote manifest."
	}
}

// reviewHeading colors a heading when the output is a terminal.
func reviewHeading(value string, width int) string {
	if width <= 0 {
		return value
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color("67")).Bold(true).Render(value)
}

// fileDiffOutput is the content of one repository file before and after the
// sync, in the JSON output. Before is null when the sync creates the file.
type fileDiffOutput struct {
	Path   string  `json:"path"`
	Before *string `json:"before"`
	After  string  `json:"after"`
}

// fileDiffOutputs converts the file previews of a row for the JSON output.
func fileDiffOutputs(files []synclocal.FilePreview) []fileDiffOutput {
	outputs := make([]fileDiffOutput, 0, len(files))
	for _, file := range files {
		output := fileDiffOutput{Path: file.Path, After: string(file.After)}
		if file.Exists {
			before := string(file.Before)
			output.Before = &before
		}
		outputs = append(outputs, output)
	}
	return outputs
}

// variationDiffPresentation is the labels and the direction of a diff.
type variationDiffPresentation struct {
	beforeLabel string
	afterLabel  string
	// reverse shows the local file as "before", because the local file changes.
	reverse bool
	// source is the repository path of the linked source file of the row,
	// or empty for a managed file. The labels of a mapped field name it.
	source string
}

// diffPresentation returns the labels that describe the change of a row.
func diffPresentation(resource PlannedResource) variationDiffPresentation {
	presentation := actionDiffPresentation(resource.Action)
	if resource.Source != nil {
		presentation.source = resource.Source.File
	}
	return presentation
}

// actionDiffPresentation returns the labels that describe the change of an action.
func actionDiffPresentation(action Action) variationDiffPresentation {
	switch action {
	case ActionUpdateLocal, ActionDeleteLocal:
		return variationDiffPresentation{beforeLabel: "Local file now", afterLabel: "Local file after sync", reverse: true}
	case ActionCreateServer, ActionUpdateServer:
		return variationDiffPresentation{beforeLabel: "LaunchDarkly now", afterLabel: "LaunchDarkly after sync"}
	default:
		return variationDiffPresentation{beforeLabel: "LaunchDarkly now", afterLabel: "Local file now"}
	}
}

// writeJSON writes indented JSON with a final newline.
func writeJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return fmt.Errorf("write sync output: %w", err)
	}
	return nil
}
