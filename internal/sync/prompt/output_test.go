package prompt

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	synclocal "github.com/launchdarkly/ldcli/internal/sync/local"
)

func TestWritePlanAndOutcomeJSON(t *testing.T) {
	id := testResourceID()
	plan := Plan{Resources: []PlannedResource{{ID: id, Action: ActionUpdateServer}}}

	var output bytes.Buffer
	require.NoError(t, writePlanOutput(&output, "json", plan, false))
	assert.JSONEq(t, `{"resources":[{"resourceKind":"variation","projectKey":"production","lookupKey":"support/default","action":"update_server"}]}`, output.String())

	output.Reset()
	require.NoError(t, writeOutcomeOutput(&output, "json", plan, []ResourceOutcome{{
		ID: id, Action: ActionUpdateServer, Status: OutcomeSucceeded,
	}}))
	assert.JSONEq(t, `{"resources":[{"resourceKind":"variation","projectKey":"production","lookupKey":"support/default","action":"update_server","status":"succeeded"}]}`, output.String())
}

// The JSON output is the stable format for scripts. The plain-text layout can
// change, but this output must not change by accident.
func TestPlanAndOutcomeJSONIsStable(t *testing.T) {
	server, local := testVariation("Support"), testVariation("Support")
	local.Instructions = "Help briefly"
	pushed, stale, broken := testResourceID(), testResourceID(), testResourceID()
	stale.LookupKey, broken.LookupKey = "support/stale", "support/broken"
	plan := Plan{Resources: []PlannedResource{
		{ID: pushed, Action: ActionUpdateServer, Diff: variationDiff(&server, &local)},
		// LaunchDarkly differs from the lock, so the note names the other copy's change.
		{ID: stale, Action: ActionUpdateLocal, SyncedElsewhere: true, BaselineFingerprint: "a", ServerFingerprint: "b"},
		{ID: broken, Action: ActionError, Error: "local mode \"agent\" does not match config mode \"completion\""},
	}}

	var output bytes.Buffer
	require.NoError(t, writePlanOutput(&output, "json", plan, true))
	assert.Equal(t, `{
  "resources": [
    {
      "resourceKind": "variation",
      "projectKey": "production",
      "lookupKey": "support/default",
      "action": "update_server",
      "diff": {
        "variation": {
          "before": {
            "mode": "agent",
            "key": "default",
            "name": "Support",
            "instructions": "Help"
          },
          "after": {
            "mode": "agent",
            "key": "default",
            "name": "Support",
            "instructions": "Help briefly"
          }
        }
      }
    },
    {
      "resourceKind": "variation",
      "projectKey": "production",
      "lookupKey": "support/stale",
      "action": "update_local",
      "syncedElsewhere": true,
      "suggestion": "LaunchDarkly holds that change, so this sync pulls it. Run git pull afterwards, so that your sync.lock and theirs agree."
    },
    {
      "resourceKind": "variation",
      "projectKey": "production",
      "lookupKey": "support/broken",
      "action": "error",
      "error": "local mode \"agent\" does not match config mode \"completion\""
    }
  ]
}
`, output.String())

	output.Reset()
	tool := ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "search"}
	require.NoError(t, writeOutcomeOutput(&output, "json", plan, []ResourceOutcome{
		{ID: tool, Action: ActionUpdateServer, Status: OutcomeSucceeded, Version: 4},
		{ID: pushed, Action: ActionUpdateServer, Status: OutcomeSucceeded, pins: []syncdomain.AttachmentRef{{Key: "search", Version: 4}}},
		{ID: stale, Action: ActionUpdateLocal, Status: OutcomeFailed, Error: "write failed"},
	}))
	assert.Equal(t, `{
  "resources": [
    {
      "resourceKind": "tool",
      "projectKey": "production",
      "lookupKey": "search",
      "action": "update_server",
      "status": "succeeded",
      "version": 4
    },
    {
      "resourceKind": "variation",
      "projectKey": "production",
      "lookupKey": "support/default",
      "action": "update_server",
      "status": "succeeded"
    },
    {
      "resourceKind": "variation",
      "projectKey": "production",
      "lookupKey": "support/stale",
      "action": "update_local",
      "status": "failed",
      "error": "write failed"
    }
  ]
}
`, output.String())
}

func TestWritePlanReviewShowsSummaryAndOneRowPerChange(t *testing.T) {
	var output bytes.Buffer
	require.NoError(t, writePlanReview(&output, "plaintext", reviewTestPlan(), 0, false))

	assert.Equal(t, `3 changes: 1 tool record, 1 prompt push, 1 prompt pull. 1 conflict. 1 in sync.

Tools
  record     production/lookup            same as LaunchDarkly
Prompts
  push       production/support/default   instructions changed                   +1 -1
  pull       production/support/second    instructions changed in LaunchDarkly   +1 -1
  conflict   production/support/third     changed on both sides                  +1 -1

      Variation content (changed)

        --- LaunchDarkly now
        +++ Local file now
        @@ -4,3 +4,3 @@
           "name": "Support",
        -  "instructions": "Help"
        +  "instructions": "Help briefly"
         }
`, output.String())
}

func TestWritePlanReviewDiffMatchesRowSize(t *testing.T) {
	var output bytes.Buffer
	require.NoError(t, writePlanReview(&output, "plaintext", reviewTestPlan(), 0, true))

	rendered := output.String()
	assert.Equal(t, 3, strings.Count(rendered, "Variation content (changed)"))
	var added, removed int
	for _, line := range strings.Split(rendered, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case isAddedDiffLine(line):
			added++
		case isRemovedDiffLine(line):
			removed++
		}
	}
	assert.Equal(t, 3, added)
	assert.Equal(t, 3, removed)
	assert.Equal(t, 3, strings.Count(rendered, "+1 -1"))
}

func TestWritePlanReviewMarkdownWritesOneTablePerKind(t *testing.T) {
	var output bytes.Buffer
	require.NoError(t, writePlanReview(&output, "markdown", reviewTestPlan(), 0, false))

	rendered := output.String()
	assert.Contains(t, rendered, "### Tools\n\n| Action | Resource | Reason | Size |\n| --- | --- | --- | --- |\n"+
		"| record | production/lookup | same as LaunchDarkly |  |\n")
	assert.Contains(t, rendered, "### Prompts\n\n| Action | Resource | Reason | Size |\n| --- | --- | --- | --- |\n"+
		"| push | production/support/default | instructions changed | +1 -1 |\n")
	assert.Contains(t, rendered, "\n#### `production/support/third`\n")
	assert.NotContains(t, rendered, "#### `production/support/default`")
}

func TestDiffSizeTextColorsEachPart(t *testing.T) {
	useColorTerminal(t, "")

	assert.Equal(t, "+3 -1", diffSizeText(3, 1, false))
	assert.Equal(t, "\x1b[92m+3\x1b[0m \x1b[91m-1\x1b[0m", diffSizeText(3, 1, true))
	assert.Equal(t, "\x1b[92m+2\x1b[0m", diffSizeText(2, 0, true))
	assert.Equal(t, "\x1b[91m-4\x1b[0m", diffSizeText(0, 4, true))
	assert.Empty(t, diffSizeText(0, 0, true))
}

func TestWritePlanReviewColorsSizesOnATerminal(t *testing.T) {
	var plain bytes.Buffer
	require.NoError(t, writePlanReview(&plain, "plaintext", reviewTestPlan(), 0, false))
	useColorTerminal(t, "")

	// The rows are 86 columns wide, so a terminal of 90 columns fits them.
	var output bytes.Buffer
	require.NoError(t, writePlanReview(&output, "plaintext", reviewTestPlan(), 90, false))

	rendered := output.String()
	assert.Contains(t, rendered, "  push       production/support/default   instructions changed                   "+
		"\x1b[92m+1\x1b[0m \x1b[91m-1\x1b[0m\n")
	assert.Equal(t, 3, strings.Count(rendered, "\x1b[92m+1\x1b[0m \x1b[91m-1\x1b[0m"))
	assert.Equal(t, plain.String(), ansi.Strip(rendered), "the colors must not change the column widths")
}

func TestWritePlanSizesHaveNoColorOffATerminal(t *testing.T) {
	tests := map[string]struct {
		noColor string
		write   func(io.Writer) error
	}{
		"piped plain text": {write: func(out io.Writer) error {
			return writePlanOutput(out, "plaintext", reviewTestPlan(), false)
		}},
		"Markdown on a terminal": {write: func(out io.Writer) error {
			return writePlanReview(out, "markdown", reviewTestPlan(), 80, false)
		}},
		"JSON": {write: func(out io.Writer) error {
			return writePlanOutput(out, "json", reviewTestPlan(), true)
		}},
		"NO_COLOR on a terminal": {noColor: "1", write: func(out io.Writer) error {
			return writePlanReview(out, "plaintext", reviewTestPlan(), 80, false)
		}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			useColorTerminal(t, test.noColor)

			var output bytes.Buffer
			require.NoError(t, test.write(&output))
			assert.NotContains(t, output.String(), "\x1b[")
		})
	}
}

func TestWritePlanReviewSummarizesPlansWithoutChanges(t *testing.T) {
	var output bytes.Buffer
	require.NoError(t, writePlanReview(&output, "plaintext", Plan{}, 0, false))
	assert.Equal(t, "No prompt variations are synced in this repository. To start, run ldcli sync prompts add.\n", output.String())

	output.Reset()
	inSync := Plan{Resources: []PlannedResource{
		{ID: testResourceID(), Action: ActionInSync},
		{ID: testResourceID(), Action: ActionInSync},
	}}
	require.NoError(t, writePlanReview(&output, "plaintext", inSync, 0, false))
	assert.Equal(t, "No changes. 2 in sync.\n", output.String())
}

func TestWritePlanReviewNamesTheAddOfAnEmptyScope(t *testing.T) {
	for scope, want := range map[syncdomain.Scope]string{
		syncdomain.ScopePrompts: "No prompt variations are synced in this repository. To start, run ldcli sync prompts add.\n",
		syncdomain.ScopeTools:   "No tools are synced in this repository. To start, run ldcli sync tools add.\n",
		syncdomain.ScopeSkills:  "No skills are synced in this repository. To start, run ldcli sync skills add.\n",
		syncdomain.ScopeAll: "Nothing to sync in this repository. " +
			"To start, run ldcli sync prompts add, ldcli sync tools add, or ldcli sync skills add.\n",
	} {
		var output bytes.Buffer
		require.NoError(t, writePlanReview(&output, "plaintext", Plan{Scope: scope}, 0, false))
		assert.Equal(t, want, output.String(), "scope %s", scope)
	}
}

func TestPlanReasonNamesTheChange(t *testing.T) {
	variation := testVariation("Support")
	tests := map[string]struct {
		resource PlannedResource
		want     string
	}{
		"create": {PlannedResource{Action: ActionCreateServer}, "new"},
		"create a skill with a name": {
			PlannedResource{Action: ActionCreateServer, LocalAttachment: &syncdomain.Attachment{
				Kind: syncdomain.AttachmentSkill, Skill: &syncdomain.Skill{Key: "handoff", Name: "Human handoff"},
			}},
			`new, name "Human handoff"`,
		},
		"create a skill without a name": {
			PlannedResource{Action: ActionCreateServer, LocalAttachment: &syncdomain.Attachment{
				Kind: syncdomain.AttachmentSkill, Skill: &syncdomain.Skill{Key: "incident-summary"},
			}},
			`new, name "Incident summary"`,
		},
		"restore": {PlannedResource{Action: ActionUpdateLocal}, "local file missing"},
		"delete":  {PlannedResource{Action: ActionDeleteLocal}, "deleted in LaunchDarkly"},
		"forget":  {PlannedResource{Action: ActionRemoveManifest}, "gone on both sides"},
		"error": {
			PlannedResource{Action: ActionError, Error: "variation does not exist in LaunchDarkly; set upsert: true to create it"},
			"variation does not exist in LaunchDarkly",
		},
		"tools": {
			PlannedResource{ID: testResourceID(), Action: ActionUpdateLocal, Local: &variation, Diff: variationDiffFields{"tools": {}}},
			"tools changed in LaunchDarkly",
		},
		"tool fields": {
			PlannedResource{
				ID: ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "search"}, Action: ActionUpdateServer,
				Diff: attachmentDiff(
					&syncdomain.Attachment{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{Key: "search", Schema: map[string]any{}}},
					&syncdomain.Attachment{Kind: syncdomain.AttachmentTool, Tool: &syncdomain.Tool{
						Key: "search", Description: pointerTo("Search"), Schema: map[string]any{"type": "object"},
					}},
				),
			},
			"description, schema changed",
		},
		"repin": {
			PlannedResource{
				Action: ActionUpdateServer, ServerHasStaleAttachmentPins: true,
				Diff: variationDiffFields{"attachment versions": {
					After: json.RawMessage(`{"skills":{"summarize":2},"tools":{"search":4}}`),
				}},
			},
			"search to v4, summarize to v2",
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, test.want, planReason(test.resource))
		})
	}
}

func TestPlanSummaryCountsRepinsSeparately(t *testing.T) {
	plan := Plan{Resources: []PlannedResource{
		{ID: testResourceID(), Action: ActionUpdateServer},
		{ID: testResourceID(), Action: ActionUpdateServer, ServerHasStaleAttachmentPins: true},
		{ID: testResourceID(), Action: ActionError},
	}}

	assert.Equal(t, "2 changes: 1 prompt push, 1 prompt repin. 1 error.", planSummary(plan))
}

func TestWriteOutcomeOutputMirrorsThePlan(t *testing.T) {
	plan := reviewTestPlan()
	plan.Resources[1].Diff["tools"] = variationFieldDiff{}
	outcomes := []ResourceOutcome{
		{ID: plan.Resources[0].ID, Action: ActionUpdateManifest, Status: OutcomeSucceeded},
		{
			ID: plan.Resources[1].ID, Action: ActionUpdateServer, Status: OutcomeSucceeded,
			pins: []syncdomain.AttachmentRef{{Key: "search", Version: 4}, {Key: "summarize", Version: 2}},
		},
		{ID: plan.Resources[2].ID, Action: ActionUpdateLocal, Status: OutcomeFailed, Error: "write failed"},
		{ID: plan.Resources[4].ID, Action: ActionInSync, Status: OutcomeSucceeded},
	}

	var output bytes.Buffer
	require.NoError(t, writeOutcomeOutput(&output, "plaintext", plan, outcomes))

	assert.Equal(t, `Tools
  recorded   production/lookup            same as LaunchDarkly
Prompts
  pushed     production/support/default   pins search v4, summarize v2

Failed: variation production/support/second: write failed
2 applied, 1 failed. 1 in sync.
`, output.String())
	assert.Equal(t, "version 4", resultReason(PlannedResource{Action: ActionUpdateServer}, ResourceOutcome{Version: 4}))
}

// A push returns the pins of the variation, but the result names them only
// when the plan moved them. A message edit says what changed.
func TestResultReasonNamesTheChangeWhenThePinsDidNotMove(t *testing.T) {
	pins := []syncdomain.AttachmentRef{{Key: "search", Version: 4}}
	edited := reviewTestPlan().Resources[1]

	assert.Equal(t, "instructions changed", resultReason(edited, ResourceOutcome{pins: pins}))

	edited.ServerHasStaleAttachmentPins = true
	assert.Equal(t, "pins search v4", resultReason(edited, ResourceOutcome{pins: pins}))

	attached := reviewTestPlan().Resources[1]
	attached.Diff["tools"] = variationFieldDiff{}
	assert.Equal(t, "pins search v4", resultReason(attached, ResourceOutcome{pins: pins}))
}

// A linked variation keeps its tools and skills inside the projection part of
// the diff. A push that changes them names the pins, a push that changes
// only a mapped field says what changed, and a linked create that writes
// tools names the pins.
func TestResultReasonReadsThePinsOfALinkedVariation(t *testing.T) {
	pins := []syncdomain.AttachmentRef{{Key: "search", Version: 4}}
	before := syncdomain.VariationProjection{Instructions: pointerTo("Help"), Tools: pointerTo([]string{"summarize"})}
	linked := func(after syncdomain.VariationProjection) PlannedResource {
		resource := reviewTestPlan().Resources[1]
		resource.Source = &syncdomain.Reference{}
		resource.Diff = projectionDiff(before, after)
		return resource
	}

	retooled := linked(syncdomain.VariationProjection{Instructions: pointerTo("Help"), Tools: pointerTo([]string{"search"})})
	assert.Equal(t, "pins search v4", resultReason(retooled, ResourceOutcome{pins: pins}))

	edited := linked(syncdomain.VariationProjection{Instructions: pointerTo("Help briefly"), Tools: pointerTo([]string{"summarize"})})
	assert.Equal(t, "instructions changed", resultReason(edited, ResourceOutcome{pins: pins}))

	created := linked(syncdomain.VariationProjection{})
	created.Action, created.Server = ActionCreateServer, nil
	created.Diff = projectionDiff(nil, syncdomain.VariationProjection{Instructions: pointerTo("Help"), Tools: pointerTo([]string{"search"})})
	assert.Equal(t, "pins search v4", resultReason(created, ResourceOutcome{pins: pins}))
}

func TestWritePlanDescribesMissingLaunchDarklyVariation(t *testing.T) {
	variation := syncdomain.Variation{Mode: syncdomain.VariationModeCompletion, Key: "default", Name: "Default"}
	plan := Plan{Resources: []PlannedResource{{
		ID:     testResourceID(),
		Action: ActionCreateServer,
		Diff:   variationDiff(nil, &variation),
	}}}

	var output bytes.Buffer
	require.NoError(t, writePlanOutput(&output, "plaintext", plan, true))

	assert.Contains(t, output.String(), "  create   production/support/default   new   +5\n")
	assert.Contains(t, output.String(), "(does not exist in LaunchDarkly)")
	assert.NotContains(t, output.String(), `"variation": {`)
	assert.NotContains(t, output.String(), "-null")
}

func TestWritePlanNotesResourceSyncedByAnotherWorkingCopy(t *testing.T) {
	// LaunchDarkly differs from the lock, so the note names the other copy's change.
	plan := Plan{Resources: []PlannedResource{{
		ID: testResourceID(), Action: ActionUpdateLocal, SyncedElsewhere: true, BaselineFingerprint: "a", ServerFingerprint: "b",
	}}}

	var notes, data bytes.Buffer
	writePlanNotes(&notes, plan, 0)
	require.NoError(t, writePlanOutput(&data, "json", plan, false))

	assert.Equal(t, "Note: Another working copy synced variation production/support/default after your sync.lock. "+
		"LaunchDarkly holds that change, so this sync pulls it. "+
		"Run git pull afterwards, so that your sync.lock and theirs agree.\n", notes.String())
	assert.Contains(t, data.String(), `"syncedElsewhere": true`)
	assert.Contains(t, data.String(), `"suggestion": "LaunchDarkly holds that change, so this sync pulls it.`)
}

func TestStaleSuggestionMatchesTheAction(t *testing.T) {
	assert.Empty(t, staleSuggestion(PlannedResource{Action: ActionUpdateLocal}))
	assert.Contains(t, staleSuggestion(PlannedResource{Action: ActionConflict, SyncedElsewhere: true}), "--conflict or --resolve")

	// A stale pull names the other copy's change only when LaunchDarkly
	// differs from the lock. Otherwise a rule or the managed setting pulls
	// LaunchDarkly over a local edit, or the pull restores a missing file.
	pull := PlannedResource{Action: ActionUpdateLocal, SyncedElsewhere: true, BaselineFingerprint: "a", Local: &syncdomain.Variation{}}
	gitPull := " Run git pull afterwards, so that your sync.lock and theirs agree."
	pull.ServerFingerprint = "b"
	assert.Equal(t, "LaunchDarkly holds that change, so this sync pulls it."+gitPull, staleSuggestion(pull))
	pull.ServerFingerprint = "a"
	assert.Equal(t, "A LaunchDarkly sync rule or the managed setting owns the resource, "+
		"so this sync pulls LaunchDarkly over your local edit."+gitPull, staleSuggestion(pull))
	pull.Local = nil
	assert.Equal(t, "Your file is missing, so this sync restores it from LaunchDarkly."+gitPull, staleSuggestion(pull))

	// A stale conflict names the local change that blocks the pull: the file,
	// or a tool or skill that the file uses.
	conflict := PlannedResource{Action: ActionConflict, SyncedElsewhere: true, BaselineFingerprint: "a", ServerFingerprint: "b"}
	choose := " Choose a side with --conflict or --resolve, or run git pull to get the other change first and then run sync again."
	conflict.LocalFingerprint = "c"
	assert.Equal(t, "Your file changed too."+choose, staleSuggestion(conflict))
	conflict.LocalFingerprint, conflict.attachmentConflict = "a", true
	assert.Equal(t, "A tool or skill that your file uses changed locally too."+choose, staleSuggestion(conflict))
	conflict.attachmentConflict = false
	assert.Equal(t, "A local change blocks the pull."+choose, staleSuggestion(conflict))
	assert.Contains(t, staleSuggestion(PlannedResource{Action: ActionInSync, SyncedElsewhere: true}), "records your entry in the remote manifest")

	// Each other stale action names what the sync does, and then asks for
	// the git pull.
	for _, test := range []struct {
		resource PlannedResource
		want     string
	}{
		{PlannedResource{Action: ActionUpdateManifest}, "This sync records your entry in the remote manifest."},
		{PlannedResource{Action: ActionCreateServer}, "This sync creates your file in LaunchDarkly."},
		{PlannedResource{Action: ActionUpdateServer}, "This sync pushes your file to LaunchDarkly."},
		{
			PlannedResource{Action: ActionUpdateServer, ServerHasStaleAttachmentPins: true, LocalFingerprint: "a", ServerFingerprint: "a"},
			"This sync repins the tools and skills of your file in LaunchDarkly.",
		},
		{PlannedResource{Action: ActionDeleteLocal}, "This sync removes your file, because LaunchDarkly no longer has the resource."},
		{PlannedResource{Action: ActionRemoveManifest}, "This sync forgets the resource in the remote manifest."},
		{PlannedResource{Action: ActionError}, "This sync applies nothing to it until you fix the error."},
	} {
		test.resource.SyncedElsewhere = true
		assert.Equal(t, test.want+" Run git pull afterwards, so that both sync.lock files agree.",
			staleSuggestion(test.resource), string(test.resource.Action))
	}
}

// A stale row that is in sync has no file or LaunchDarkly change, but the
// apply writes its entry to the remote manifest. The plan and the result
// count it, so that the manifest write does not look like a no-op.
func TestPlanAndResultCountAStaleInSyncRowAsAManifestEntry(t *testing.T) {
	stale := PlannedResource{ID: testResourceID(), Action: ActionInSync, SyncedElsewhere: true}
	other := PlannedResource{
		ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "production", LookupKey: "support/other"},
		Action: ActionInSync,
	}
	plan := Plan{Resources: []PlannedResource{stale, other}}

	var output bytes.Buffer
	require.NoError(t, writePlanReview(&output, "plaintext", plan, 0, false))
	assert.Equal(t, "1 manifest entry to record. 1 in sync.\n", output.String())
	assert.Equal(t, "2 manifest entries to record.", planSummary(Plan{Resources: []PlannedResource{stale, stale}}))

	output.Reset()
	outcomes := []ResourceOutcome{
		{ID: stale.ID, Action: ActionInSync, Status: OutcomeSucceeded},
		{ID: other.ID, Action: ActionInSync, Status: OutcomeSucceeded},
	}
	require.NoError(t, writeOutcomeOutput(&output, "plaintext", plan, outcomes))
	assert.Equal(t, "0 applied, 1 manifest entry recorded. 1 in sync.\n", output.String())
}

func TestWritePlanRendersHumanFriendlyAttachmentDiff(t *testing.T) {
	server := testVariation("Support")
	local := server
	description := "This is a test"
	local.Tools = []syncdomain.AttachmentRef{{Key: "my-first-tool"}}
	local.Attachments = []syncdomain.Attachment{{
		Kind: syncdomain.AttachmentTool,
		Tool: &syncdomain.Tool{
			Key: "my-first-tool", Description: &description,
			Schema: map[string]any{"type": "object", "additionalProperties": false},
		},
	}}
	plan := Plan{Resources: []PlannedResource{{
		ID: testResourceID(), Action: ActionUpdateServer, Diff: variationDiff(&server, &local),
	}}}

	var output bytes.Buffer
	require.NoError(t, writePlanReview(&output, "plaintext", plan, 0, true))

	rendered := output.String()
	assert.Contains(t, rendered, "  push   production/support/default   tools changed   +4\n")
	assert.Contains(t, rendered, `      Tool "my-first-tool" (added)`)
	assert.Contains(t, rendered, "(not attached)")
	assert.Contains(t, rendered, "Description: This is a test")
	assert.Contains(t, rendered, "additionalProperties: false")
	assert.NotContains(t, rendered, "@@")
	assert.NotContains(t, rendered, "Variation content")
	assert.NotContains(t, rendered, `"key": "my-first-tool"`)
}

func TestFormatToolDetailsRendersNestedSchemaValues(t *testing.T) {
	rendered := formatToolDetails(syncdomain.Tool{
		Key: "search",
		Schema: map[string]any{
			"anyOf": []any{
				map[string]any{"type": "string"},
				nil,
			},
		},
	})

	assert.Contains(t, rendered, "anyOf:\n    -\n      type: string\n    - null")
	assert.NotContains(t, rendered, "map[")
	assert.NotContains(t, rendered, "<nil>")
}

func TestWritePlanRendersEachSkillInItsOwnDiff(t *testing.T) {
	server := testVariation("Support")
	local := server
	local.Skills = []syncdomain.AttachmentRef{{Key: "first"}, {Key: "second"}}
	local.Attachments = []syncdomain.Attachment{
		{
			Kind:  syncdomain.AttachmentSkill,
			Skill: &syncdomain.Skill{Key: "first", Description: "First description", Markdown: "First skill"},
		},
		{
			Kind:  syncdomain.AttachmentSkill,
			Skill: &syncdomain.Skill{Key: "second", Markdown: "Second skill"},
		},
	}
	plan := Plan{Resources: []PlannedResource{{
		ID: testResourceID(), Action: ActionUpdateServer, Diff: variationDiff(&server, &local),
	}}}

	var output bytes.Buffer
	require.NoError(t, writePlanReview(&output, "plaintext", plan, 140, true))

	rendered := output.String()
	assert.Equal(t, 1, strings.Count(rendered, `Skill "first"`))
	assert.Equal(t, 1, strings.Count(rendered, `Skill "second"`))
	assert.Equal(t, 2, strings.Count(rendered, "(not attached)"))
	assert.Contains(t, rendered, "Description: First description")
	assert.NotContains(t, rendered, "Skills attached to this variation")
}

func TestWritePlanMarkdownProtectsSkillCodeFences(t *testing.T) {
	server := testVariation("Support")
	server.Skills = []syncdomain.AttachmentRef{{Key: "example"}}
	server.Attachments = []syncdomain.Attachment{{
		Kind: syncdomain.AttachmentSkill,
		Skill: &syncdomain.Skill{
			Key:      "example",
			Markdown: "Example:\n```go\nsame\n```\nOld ending",
		},
	}}
	local := server
	localSkill := *server.Attachments[0].Skill
	localSkill.Markdown = "Example:\n```go\nsame\n```\nNew ending"
	local.Attachments = []syncdomain.Attachment{{
		Kind:  syncdomain.AttachmentSkill,
		Skill: &localSkill,
	}}
	plan := Plan{Resources: []PlannedResource{{
		ID: testResourceID(), Action: ActionUpdateServer, Diff: variationDiff(&server, &local),
	}}}

	var output bytes.Buffer
	require.NoError(t, writePlanReview(&output, "markdown", plan, 0, true))

	rendered := output.String()
	assert.Contains(t, rendered, "````diff\n")
	assert.Equal(t, 2, strings.Count(rendered, "````"))
}

func TestUnifiedDiffKeepsOneUnchangedLineAroundChanges(t *testing.T) {
	lines, err := unifiedDiffLines(
		"first\nbefore\nold\nafter\nlast",
		"first\nbefore\nnew\nafter\nlast",
		"before",
		"after",
	)

	require.NoError(t, err)
	rendered := strings.Join(lines, "\n")
	assert.Contains(t, rendered, " before")
	assert.Contains(t, rendered, " after")
	assert.NotContains(t, rendered, " first")
	assert.NotContains(t, rendered, " last")
}

// useColorTerminal makes lipgloss render as it does for a color terminal with
// the given NO_COLOR value, until the test ends.
func useColorTerminal(t *testing.T, noColor string) {
	t.Helper()
	t.Setenv("NO_COLOR", noColor)
	t.Setenv("CLICOLOR_FORCE", "1")
	previous := lipgloss.DefaultRenderer()
	lipgloss.SetDefaultRenderer(lipgloss.NewRenderer(os.Stdout))
	t.Cleanup(func() { lipgloss.SetDefaultRenderer(previous) })
}

// reviewTestPlan has one row of each common kind of change, in plan order.
func reviewTestPlan() Plan {
	server, local := testVariation("Support"), testVariation("Support")
	local.Instructions = "Help briefly"
	diff := variationDiff(&server, &local)
	variationID := func(lookupKey string) ResourceID {
		return ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "production", LookupKey: lookupKey}
	}
	return Plan{Resources: []PlannedResource{
		{ID: ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "lookup"}, Action: ActionUpdateManifest},
		{ID: variationID("support/default"), Action: ActionUpdateServer, Local: &local, Server: &server, Diff: diff},
		{ID: variationID("support/second"), Action: ActionUpdateLocal, Local: &local, Server: &server, Diff: diff},
		{ID: variationID("support/third"), Action: ActionConflict, Local: &local, Server: &server, Diff: diff},
		{ID: variationID("support/fourth"), Action: ActionInSync},
	}}
}

func pointerTo[T any](value T) *T {
	return &value
}

// linkedReviewRow is a plan row for a variation that agents.py defines. The
// row has the projection diff of the mapped field, as a linked row has.
func linkedReviewRow(action Action, serverText, localText string) PlannedResource {
	server := syncdomain.VariationProjection{Mode: syncdomain.VariationModeAgent, Instructions: pointerTo(serverText)}
	local := syncdomain.VariationProjection{Mode: syncdomain.VariationModeAgent, Instructions: pointerTo(localText)}
	variation := testVariation("Support")
	variation.Instructions = localText
	return PlannedResource{
		ID:     testResourceID(),
		Action: action,
		Local:  &variation,
		Source: &syncdomain.Reference{File: "agents.py", Format: "python", Map: map[string]string{"prompt": "instructions"}},
		Diff:   projectionDiff(server, local),
	}
}

func TestWritePlanReviewShowsTheSourceFileTextOfALinkedPull(t *testing.T) {
	row := linkedReviewRow(ActionUpdateLocal, "Help briefly", "Help")
	row.Files = []synclocal.FilePreview{{
		Path:   "agents.py",
		Before: []byte("from agents import Agent\nsupport = Agent(instructions=\"Help\")\n"),
		After:  []byte("from agents import Agent\nsupport = Agent(instructions=\"Help briefly\")\n"),
		Exists: true,
	}}

	var output bytes.Buffer
	require.NoError(t, writePlanReview(&output, "plaintext", Plan{Resources: []PlannedResource{row}}, 0, true))

	assert.Equal(t, `1 change: 1 prompt pull.

Prompts
  pull   production/support/default   instructions changed in LaunchDarkly   +1 -1

      agents.py (changed)

        --- agents.py (now)
        +++ agents.py (after sync)
        @@ -1,2 +1,2 @@
         from agents import Agent
        -support = Agent(instructions="Help")
        +support = Agent(instructions="Help briefly")
`, output.String())
}

func TestWritePlanReviewShowsTheMappedFieldOfALinkedPushAsText(t *testing.T) {
	row := linkedReviewRow(ActionUpdateServer, "Help", "Help briefly")

	var output bytes.Buffer
	require.NoError(t, writePlanReview(&output, "plaintext", Plan{Resources: []PlannedResource{row}}, 0, true))

	rendered := output.String()
	assert.Contains(t, rendered, "  push   production/support/default   instructions changed   +1 -1\n")
	assert.Contains(t, rendered, "\n      instructions (changed)\n")
	assert.Contains(t, rendered, "        --- LaunchDarkly now\n        +++ LaunchDarkly after sync, from agents.py\n")
	assert.Contains(t, rendered, "        -Help\n        +Help briefly\n")
	assert.NotContains(t, rendered, `"instructions"`)
	assert.NotContains(t, rendered, "projection")
}

func TestWritePlanReviewMarksAFileThatAPullCreates(t *testing.T) {
	row := PlannedResource{ID: testResourceID(), Action: ActionUpdateLocal, Diff: variationDiff(nil, pointerTo(testVariation("Support")))}
	row.Files = []synclocal.FilePreview{{
		Path: ".launchdarkly/production/configs/support/default.prompt.md", After: []byte("---\nkey: default\n---\n\nHelp\n"),
	}}

	var output bytes.Buffer
	require.NoError(t, writePlanReview(&output, "plaintext", Plan{Resources: []PlannedResource{row}}, 0, true))

	rendered := output.String()
	assert.Contains(t, rendered, "local file missing   +5\n", "the placeholder line does not count")
	assert.Contains(t, rendered, "\n      .launchdarkly/production/configs/support/default.prompt.md (added)\n")
	assert.Contains(t, rendered, "        -(does not exist locally)\n        +---\n")
	assert.NotContains(t, rendered, "Variation content")
}

func TestWritePlanOutputJSONCarriesTheFilesOfAPull(t *testing.T) {
	row := linkedReviewRow(ActionUpdateLocal, "Help briefly", "Help")
	row.Files = []synclocal.FilePreview{
		{Path: "agents.py", Before: []byte("old\n"), After: []byte("new\n"), Exists: true},
		{Path: ".launchdarkly/production/tools/search.json", After: []byte("{}\n")},
	}

	var output bytes.Buffer
	require.NoError(t, writePlanOutput(&output, outputJSON, Plan{Resources: []PlannedResource{row}}, false))

	var document struct {
		Resources []struct {
			Diff  map[string]any `json:"diff"`
			Files []struct {
				Path   string  `json:"path"`
				Before *string `json:"before"`
				After  string  `json:"after"`
			} `json:"files"`
		} `json:"resources"`
	}
	require.NoError(t, json.Unmarshal(output.Bytes(), &document))
	require.Len(t, document.Resources, 1)
	assert.Contains(t, document.Resources[0].Diff, "projection", "the diff field stays")
	files := document.Resources[0].Files
	require.Len(t, files, 2)
	assert.Equal(t, "agents.py", files[0].Path)
	require.NotNil(t, files[0].Before)
	assert.Equal(t, "old\n", *files[0].Before)
	assert.Equal(t, "new\n", files[0].After)
	assert.Nil(t, files[1].Before, "a created file has no content before the sync")
	assert.Equal(t, "{}\n", files[1].After)
}

// narrowTestPlan is a plan with one long resource name, as in a repository
// that keeps its prompts under a long project key.
func narrowTestPlan() Plan {
	server, local := testVariation("Support"), testVariation("Support")
	local.Instructions = "Help briefly"
	id := ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "cliff-sot-playground", LookupKey: "blitz-linked/python"}
	return Plan{
		Resources:  []PlannedResource{{ID: id, Action: ActionUpdateServer, Local: &local, Server: &server, Diff: variationDiff(&server, &local)}},
		standalone: map[syncdomain.Kind]int{syncdomain.KindTool: 1},
	}
}

// assertFitsWidth checks that no line of output is wider than width and that
// each of the words is still whole.
func assertFitsWidth(t *testing.T, output string, width int, words ...string) {
	t.Helper()
	plain := ansi.Strip(output)
	for _, line := range strings.Split(plain, "\n") {
		assert.LessOrEqual(t, lipgloss.Width(line), width, "line %q is too wide", line)
	}
	fields := strings.Fields(plain)
	for _, word := range words {
		assert.Contains(t, fields, word, "the word %q is broken in %q", word, plain)
	}
}

func TestWritePlanNotesWrapAtTerminalWidth(t *testing.T) {
	var notes bytes.Buffer
	writePlanNotes(&notes, narrowTestPlan(), 50)

	assert.Equal(t, "Note: 1 standalone tool is not in this plan. Run\n      ldcli sync all to include them.\n", notes.String())
	assertFitsWidth(t, notes.String(), 50, "standalone", "include", "them.")
}

func TestWritePlanReviewStacksRowCellsInNarrowTerminal(t *testing.T) {
	var output bytes.Buffer
	require.NoError(t, writePlanReview(&output, "plaintext", narrowTestPlan(), 50, false))

	assert.Equal(t, `1 change: 1 prompt push.

Prompts
  push
    cliff-sot-playground/blitz-linked/python
    instructions changed
    +1 -1
`, ansi.Strip(output.String()))
	assertFitsWidth(t, output.String(), 50, "cliff-sot-playground/blitz-linked/python", "instructions", "changed")
}

func TestWritePlanReviewWrapsReasonUnderItsColumn(t *testing.T) {
	var output bytes.Buffer
	require.NoError(t, writePlanReview(&output, "plaintext", narrowTestPlan(), 72, false))

	assert.Equal(t, `1 change: 1 prompt push.

Prompts
  push   cliff-sot-playground/blitz-linked/python   instructions   +1 -1
                                                    changed
`, ansi.Strip(output.String()))
	assertFitsWidth(t, output.String(), 72, "instructions", "changed")
}

func TestWritePlanReviewKeepsRowsThatFit(t *testing.T) {
	var wide, unlimited bytes.Buffer
	require.NoError(t, writePlanReview(&wide, "plaintext", narrowTestPlan(), 120, false))
	require.NoError(t, writePlanReview(&unlimited, "plaintext", narrowTestPlan(), 0, false))

	assert.Equal(t, ansi.Strip(unlimited.String()), ansi.Strip(wide.String()))
	assert.Contains(t, unlimited.String(), "  push   cliff-sot-playground/blitz-linked/python   instructions changed   +1 -1\n")
}

func TestWritePlanNotesWrapConflictFlagNotesAtTerminalWidth(t *testing.T) {
	plan := Plan{flagNotes: []string{
		"--conflict=push has no effect on variation cliff-sot-playground/blitz-linked/python: the repository owns it, so sync pushes.",
	}}

	var notes bytes.Buffer
	writePlanNotes(&notes, plan, 50)

	assert.Equal(t, "Note: --conflict=push has no effect on variation\n"+
		"      cliff-sot-playground/blitz-linked/python:\n"+
		"      the repository owns it, so sync pushes.\n", notes.String())
	assertFitsWidth(t, notes.String(), 50, "--conflict=push", "cliff-sot-playground/blitz-linked/python:", "pushes.")
}
