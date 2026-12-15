package all

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	"github.com/launchdarkly/ldcli/internal/sync/adapter"
	"github.com/launchdarkly/ldcli/internal/sync/adapter/adaptertest"
)

const listAgentsSource = `import textwrap
from agents import Agent

REGION = "EU"
MAX_RETRIES = 3
GREETING = f"Hello {REGION}"
TRIAGE_PROMPT = "Sort the request."

support = Agent(name="Support", instructions="Ask for an order ID.", model="gpt-5")
escalation = Agent(name="Escalation", instructions=f"You handle {REGION}.", model="gpt-5")
triage = Agent(name="Triage", instructions=TRIAGE_PROMPT)
policy = Agent(
    name="Policy",
    instructions=textwrap.dedent(
        """
        Answer policy questions.
        """
    ),
)
helper = Agent(name="Helper", model="gpt-5")
`

// A list of a Python file names each agent and each text constant, with the
// line of its definition, its select, its map, and the reason when sync
// cannot write it.
func TestListNamesTheAgentsAndConstantsOfAPythonFile(t *testing.T) {
	items, err := adapter.List(adaptertest.Bundle("app/agents.py", []byte(listAgentsSource)), "python", syncdomain.KindVariation)
	require.NoError(t, err)

	type summary struct {
		kind, id string
		line     int
		selects  string
		fieldMap map[string]string
		reason   string
	}
	var got []summary
	for _, item := range items {
		got = append(got, summary{item.Kind, item.ID, item.Line, item.Select, item.Map, item.Reason})
		assert.False(t, item.DefaultSelect, "%s needs --select", item.ID)
		assert.Equal(t, item.Whole(), item.DefaultMap, "%s needs --map unless it is a string", item.ID)
	}
	prompt := map[string]string{"prompt": "instructions"}
	whole := map[string]string{"prompt": "$"}
	fString := "an f-string is built at run time. Use a plain string literal, or a module constant that holds one."
	assert.Equal(t, []summary{
		{"agent", "support", 9, `agents[id="support"]`, prompt, ""},
		{"agent", "escalation", 10, `agents[id="escalation"]`, prompt, fString},
		{"agent", "triage", 11, `agents[id="triage"]`, prompt, ""},
		{"agent", "policy", 12, `agents[id="policy"]`, prompt, ""},
		{"agent", "helper", 20, `agents[id="helper"]`, nil,
			"it has no instructions, prompt, system, messages, instruction, system_prompt, system_message, " +
				"goal, or backstory field. Pass --map prompt=<path> to name the field that holds the text."},
		// A number and an f-string are not constants that sync can read, so
		// MAX_RETRIES and GREETING are not in the list.
		{"string constant", "REGION", 4, `constants[id="REGION"]`, whole, ""},
		{"string constant", "TRIAGE_PROMPT", 7, `constants[id="TRIAGE_PROMPT"]`, whole, ""},
	}, got)
	assert.True(t, items[5].Whole(), "a string constant is the text itself")
	assert.Equal(t, "REGION", items[5].ID)
	assert.False(t, items[0].Whole(), "an agent holds the text in a field")
}

// A list for tools shows the tools of the file and leaves the agents out.
func TestListNamesTheToolsOfAPythonFile(t *testing.T) {
	source := `from agents import Agent, function_tool

support = Agent(name="Support", instructions="Ask for an order ID.")

@function_tool
def lookup_order(order_id: str) -> dict:
    """Look up an order by its ID."""
    return {}

@function_tool
def cancel_order(order_id: str) -> bool:
    return True
`
	items, err := adapter.List(adaptertest.Bundle("tools.py", []byte(source)), "python", syncdomain.KindTool)
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, "tool", items[0].Kind)
	assert.Equal(t, "lookup_order", items[0].ID)
	assert.Equal(t, 5, items[0].Line, "the tool starts at its decorator")
	assert.Equal(t, `tools[id="lookup_order"]`, items[0].Select)
	assert.Equal(t, map[string]string{"description": "description"}, items[0].Map)
	assert.True(t, items[0].CanSync())
	assert.Equal(t, "cancel_order", items[1].ID)
	assert.Equal(t, "it has no description field. Pass --map description=<path> to name the field that holds the text.", items[1].Reason)
}

// A TypeScript list records the line of each resource too.
func TestListNamesTheLineOfATypeScriptAgent(t *testing.T) {
	source := `import { Agent } from "@openai/agents";

const INTRO = "Be brief.";

export const support = new Agent({
  name: "Support",
  instructions: INTRO,
});
`
	items, err := adapter.List(adaptertest.Bundle("src/agents.ts", []byte(source)), "typescript", syncdomain.KindVariation)
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, "support", items[0].ID)
	assert.Equal(t, 5, items[0].Line, "the agent is on its own line, not on the line of the constant")
	assert.Equal(t, map[string]string{"prompt": "instructions"}, items[0].Map)
	assert.Equal(t, "INTRO", items[1].ID)
	assert.Equal(t, 3, items[1].Line)
}

// A format whose select is the whole file lists one item. A SKILL.md file
// takes its id from the front matter, and its map from the format.
func TestListShowsAWholeFileAsOneItem(t *testing.T) {
	skill := "---\nname: refunds\ndescription: How to refund.\n---\n\nRefund within 30 days.\n"
	items, err := adapter.List(adaptertest.Bundle(".agents/skills/refunds/SKILL.md", []byte(skill)), "agent-skill", syncdomain.KindSkill)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, adapter.ListItem{
		Kind: "file", ID: "refunds", Line: 1, Select: "$",
		Map:           map[string]string{"description": "frontmatter.description", "markdown": "body"},
		DefaultSelect: true, DefaultMap: true,
	}, items[0])

	items, err = adapter.List(adaptertest.Bundle("prompt.md", []byte("Be brief.\n")), "markdown", syncdomain.KindVariation)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "prompt.md", items[0].ID)
	assert.Equal(t, map[string]string{"prompt": "body"}, items[0].Map)
	assert.True(t, items[0].DefaultMap)

	items, err = adapter.List(adaptertest.Bundle("tool.md", []byte("Look up an order.\n")), "markdown", syncdomain.KindTool)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, map[string]string{"description": "body"}, items[0].Map)
	assert.False(t, items[0].DefaultMap, "a Markdown tool needs --map")
}

// A JSON file maps the first text field of its root, or asks for --map when
// the root has none.
func TestListFindsTheTextFieldOfAStructuredFile(t *testing.T) {
	items, err := adapter.List(adaptertest.Bundle("prompt.json", []byte(`{"name": "support", "system": "Be brief."}`)), "json", syncdomain.KindVariation)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "prompt.json", items[0].ID)
	assert.Equal(t, map[string]string{"prompt": "system"}, items[0].Map)
	assert.True(t, items[0].DefaultSelect)
	assert.False(t, items[0].DefaultMap)
	assert.True(t, items[0].CanSync())

	items, err = adapter.List(adaptertest.Bundle("prompt.json", []byte(`{"name": "support"}`)), "json", syncdomain.KindVariation)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "it has no instructions, prompt, system, messages, template, description, expected_output, "+
		"instruction, system_prompt, system_message, goal, or backstory field. "+
		"Pass --map prompt=<path> to name the field that holds the text.", items[0].Reason)
}

// A file that does not parse is an error, not an empty list.
func TestListReportsAParseError(t *testing.T) {
	_, err := adapter.List(adaptertest.Bundle("prompt.json", []byte(`{"name": `)), "json", syncdomain.KindVariation)
	require.Error(t, err)
}

// A prompt that an assignment names records the line of the assignment, as
// an agent and an unassigned prompt do.
func TestListNamesTheLineOfAnAssignedPythonPrompt(t *testing.T) {
	source := `from langchain_core.prompts import PromptTemplate

INTRO = "Be brief."

greeting = PromptTemplate.from_template("Say hello to {name}.")
`
	items, err := adapter.List(adaptertest.Bundle("app/prompts.py", []byte(source)), "python", syncdomain.KindVariation)
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, "prompt", items[0].Kind)
	assert.Equal(t, "greeting", items[0].ID)
	assert.Equal(t, 5, items[0].Line, "the prompt is on the line of its assignment")
	assert.Equal(t, map[string]string{"prompt": "template"}, items[0].Map)
	assert.True(t, items[0].CanSync())
	assert.Equal(t, "INTRO", items[1].ID)
	assert.Equal(t, 3, items[1].Line)
}

// An alias of a constant is listed on the line that binds the alias, not on
// the line of the literal that it binds. An alias of an imported string is a
// constant of the listed file, so it has a line too.
func TestListNamesTheLineOfAnAliasedConstant(t *testing.T) {
	tests := map[string]struct {
		format, primary, dependency, source, imported string
	}{
		"python": {
			format: "python", primary: "app/agents.py", dependency: "app/texts.py",
			source: `from .texts import REMOTE

BASE = "Be brief."
COPY = BASE
ALSO = REMOTE
`,
			imported: "REMOTE = \"Say hello.\"\n",
		},
		"typescript": {
			format: "typescript", primary: "src/agents.ts", dependency: "src/texts.ts",
			source: `import { REMOTE } from "./texts";

const BASE = "Be brief.";
const COPY = BASE;
export const ALSO = REMOTE;
`,
			imported: "export const REMOTE = \"Say hello.\";\n",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			bundle := adapter.SourceBundle{
				Primary: adapter.Document{Path: test.primary, Data: []byte(test.source)},
				Dependencies: map[string]adapter.Document{
					test.dependency: {Path: test.dependency, Data: []byte(test.imported)},
				},
			}
			items, err := adapter.List(bundle, test.format, syncdomain.KindVariation)
			require.NoError(t, err)
			lines := map[string]int{}
			for _, item := range items {
				assert.Equal(t, "string constant", item.Kind, item.ID)
				assert.True(t, item.CanSync(), item.ID)
				lines[item.ID] = item.Line
			}
			assert.Equal(t, map[string]int{"BASE": 3, "COPY": 4, "ALSO": 5}, lines)
		})
	}
}

// A structured document whose root is a string is the text itself. The list
// maps the text field of the kind to the whole document, and the command
// must say so, because a structured format has no default map for a string.
// A block scalar root keeps the reason of the YAML adapter.
func TestListShowsAStructuredStringRootAsTheWholeText(t *testing.T) {
	items, err := adapter.List(adaptertest.Bundle("prompt.yaml", []byte("Be brief. Answer in one line.\n")), "yaml", syncdomain.KindVariation)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, adapter.ListItem{
		Kind: "file", ID: "prompt.yaml", Line: 1, Select: "$",
		Map: map[string]string{"prompt": "$"}, DefaultSelect: true,
	}, items[0])
	assert.True(t, items[0].Whole())
	assert.True(t, items[0].CanSync())

	items, err = adapter.List(adaptertest.Bundle("prompt.yaml", []byte("|\n  Be brief.\n  Answer in one line.\n")), "yaml", syncdomain.KindVariation)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, map[string]string{"prompt": "$"}, items[0].Map)
	assert.Equal(t, "a YAML document that is one block scalar is read-only", items[0].Reason)

	items, err = adapter.List(adaptertest.Bundle("skill.json", []byte(`"Refund within 30 days."`)), "json", syncdomain.KindSkill)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, map[string]string{"markdown": "$"}, items[0].Map)
	assert.False(t, items[0].DefaultMap, "a JSON string needs --map")
	assert.True(t, items[0].CanSync())
}

// A string constant of a code format needs no --map, because the format maps
// the text field of the kind to the string itself.
func TestListMarksTheDefaultMapOfAStringConstant(t *testing.T) {
	items, err := adapter.List(adaptertest.Bundle("texts.py", []byte("INTRO = \"Be brief.\"\n")), "python", syncdomain.KindVariation)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "INTRO", items[0].ID)
	assert.True(t, items[0].Whole())
	assert.True(t, items[0].DefaultMap, "a Python string needs no --map")
}

// A skill has two text fields. The list maps both when the object has both,
// and maps the description alone when the object has no body.
func TestListMapsEveryTextFieldOfASkill(t *testing.T) {
	items, err := adapter.List(adaptertest.Bundle("skill.json", []byte(`{"description": "How to refund.", "markdown": "Refund within 30 days."}`)), "json", syncdomain.KindSkill)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, map[string]string{"description": "description", "markdown": "markdown"}, items[0].Map)
	assert.True(t, items[0].CanSync())

	items, err = adapter.List(adaptertest.Bundle("skill.json", []byte(`{"description": "How to refund."}`)), "json", syncdomain.KindSkill)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, map[string]string{"description": "description"}, items[0].Map)
	assert.True(t, items[0].CanSync())

	items, err = adapter.List(adaptertest.Bundle("skill.json", []byte(`{"name": "refunds"}`)), "json", syncdomain.KindSkill)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "it has no description, markdown, or body field. "+
		"Pass --map markdown=<path> to name the field that holds the text.", items[0].Reason)

	source := `REFUNDS = {"description": "How to refund.", "body": "Refund within 30 days."}
RETURNS = {"description": "How to return."}
LIMITS = {"days": 30}
`
	items, err = adapter.List(adaptertest.Bundle("skills.py", []byte(source)), "python", syncdomain.KindSkill)
	require.NoError(t, err)
	require.Len(t, items, 2, "an object constant without text is not a skill")
	assert.Equal(t, "REFUNDS", items[0].ID)
	assert.Equal(t, map[string]string{"description": "description", "markdown": "body"}, items[0].Map)
	assert.True(t, items[0].CanSync())
	assert.Equal(t, "RETURNS", items[1].ID)
	assert.Equal(t, map[string]string{"description": "description"}, items[1].Map)
	assert.True(t, items[1].CanSync())
}

// A messages field can be synced only when ParseSource reads it: a message
// list that a framework call builds. A JSON array of role and content
// objects, or of strings, is a plain list, so the list says what to map.
func TestListMarksAPlainMessageListAsNotSyncable(t *testing.T) {
	plain := "its messages are a plain list, and sync reads a message list only from a framework call. " +
		"Pass --map prompt=<path> to name a field that holds a string."
	for name, source := range map[string]string{
		"role and content objects": `{"messages": [{"role": "system", "content": "Be brief."}]}`,
		"strings":                  `{"messages": ["Be brief."]}`,
	} {
		t.Run(name, func(t *testing.T) {
			items, err := adapter.List(adaptertest.Bundle("prompt.json", []byte(source)), "json", syncdomain.KindVariation)
			require.NoError(t, err)
			require.Len(t, items, 1)
			assert.Equal(t, map[string]string{"messages": "messages"}, items[0].Map)
			assert.Equal(t, plain, items[0].Reason)
			reference := syncdomain.Reference{File: "prompt.json", Format: "json", Select: "$", Map: items[0].Map}
			_, err = adapter.ParseSource(adaptertest.Bundle("prompt.json", []byte(source)), syncdomain.VariationID("p", "c", "v"), reference)
			require.Error(t, err, "the list agrees with ParseSource")
		})
	}

	source := `from langchain_core.prompts import ChatPromptTemplate

chat = ChatPromptTemplate.from_messages([("system", "Be brief."), ("user", "{question}")])
`
	items, err := adapter.List(adaptertest.Bundle("app/prompts.py", []byte(source)), "python", syncdomain.KindVariation)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "chat", items[0].ID)
	assert.Equal(t, map[string]string{"messages": "messages"}, items[0].Map)
	assert.True(t, items[0].CanSync(), "a framework call builds a message list")
	reference := syncdomain.Reference{File: "app/prompts.py", Format: "python", Select: items[0].Select, Map: items[0].Map}
	_, err = adapter.ParseSource(adaptertest.Bundle("app/prompts.py", []byte(source)), syncdomain.VariationID("p", "c", "v"), reference)
	require.NoError(t, err, "the list agrees with ParseSource")
}

// A dictionary constant with a dynamic entry has no value of its own, but
// its literal fields can still be synced, so the list keeps it. A dynamic
// text field gives its reason.
func TestListKeepsAnObjectConstantWithADynamicEntry(t *testing.T) {
	source := `SUPPORT = {"prompt": "Ask for an order ID.", "model": pick_model()}
DYNAMIC = {"prompt": build_prompt(), "model": "gpt-5"}
NUMBERS = {"retries": 3, "model": pick_model()}
`
	items, err := adapter.List(adaptertest.Bundle("app/config.py", []byte(source)), "python", syncdomain.KindVariation)
	require.NoError(t, err)
	require.Len(t, items, 2, "an object without a text field is not listed")
	assert.Equal(t, "SUPPORT", items[0].ID)
	assert.Equal(t, "constant", items[0].Kind)
	assert.Equal(t, 1, items[0].Line)
	assert.Equal(t, map[string]string{"prompt": "prompt"}, items[0].Map)
	assert.True(t, items[0].CanSync(), "the literal prompt beside a computed sibling can be synced")
	reference := syncdomain.Reference{File: "app/config.py", Format: "python", Select: items[0].Select, Map: items[0].Map}
	_, err = adapter.ParseSource(adaptertest.Bundle("app/config.py", []byte(source)), syncdomain.VariationID("p", "c", "v"), reference)
	require.NoError(t, err, "the list agrees with ParseSource")
	assert.Equal(t, "DYNAMIC", items[1].ID)
	assert.Equal(t, map[string]string{"prompt": "prompt"}, items[1].Map)
	assert.Contains(t, items[1].Reason, "the result of build_prompt() is computed at run time")
}

// The list maps the fields that the adapters treat as prompt text. A CrewAI
// agent holds its text in goal and backstory, and a CrewAI task in
// description and expected_output, so each is listed with a map that
// ParseSource accepts. A YAML agent with the same fields at its root is one
// whole-file item with the same map.
func TestListMapsTheTextFieldsThatTheAdaptersTranslate(t *testing.T) {
	id := syncdomain.VariationID("project", "config", "default")
	accepted := func(t *testing.T, bundle adapter.SourceBundle, format string, item adapter.ListItem) string {
		t.Helper()
		reference := syncdomain.Reference{File: bundle.Primary.Path, Format: format, Select: item.Select, Map: item.Map}
		projection, err := adapter.ParseSource(bundle, id, reference)
		require.NoError(t, err, "ParseSource accepts the listed map of %s", item.ID)
		return *projection.(syncdomain.VariationProjection).Instructions
	}

	agent := adaptertest.Bundle("agents.yaml", []byte("role: Researcher\ngoal: Find the relevant support policy.\nbackstory: You know every policy.\n"))
	items, err := adapter.List(agent, "yaml", syncdomain.KindVariation)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, map[string]string{"prompt": "goal"}, items[0].Map)
	assert.True(t, items[0].CanSync(), "the goal of a CrewAI agent is its prompt text")
	assert.Equal(t, "Find the relevant support policy.", accepted(t, agent, "yaml", items[0]))

	source := `from crewai import Agent, Task

researcher = Agent(role="Researcher", goal="Find the relevant support policy.", backstory="You know every policy.")
research = Task(description="Research the refund request.", expected_output="A short summary.", agent=researcher)
`
	crew := adaptertest.Bundle("app/crew.py", []byte(source))
	items, err = adapter.List(crew, "python", syncdomain.KindVariation)
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, "agent", items[0].Kind)
	assert.Equal(t, "researcher", items[0].ID)
	assert.Equal(t, map[string]string{"prompt": "goal"}, items[0].Map)
	assert.True(t, items[0].CanSync())
	assert.Equal(t, "Find the relevant support policy.", accepted(t, crew, "python", items[0]))
	assert.Equal(t, "prompt", items[1].Kind)
	assert.Equal(t, "research", items[1].ID)
	assert.Equal(t, map[string]string{"prompt": "description"}, items[1].Map)
	assert.True(t, items[1].CanSync())
	assert.Equal(t, "Research the refund request.", accepted(t, crew, "python", items[1]))
}

// An agent whose only prompt text is a messages list is listed with the
// messages map, which ParseSource accepts.
func TestListMapsTheMessagesOfAnAgent(t *testing.T) {
	source := `from agents import Agent

support = Agent(name="Support", messages=[("system", "Be brief."), ("user", "Answer {question}.")])
`
	bundle := adaptertest.Bundle("app/agents.py", []byte(source))
	items, err := adapter.List(bundle, "python", syncdomain.KindVariation)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "agent", items[0].Kind)
	assert.Equal(t, map[string]string{"messages": "messages"}, items[0].Map)
	assert.True(t, items[0].CanSync(), "a message list is the prompt text of the agent")
	reference := syncdomain.Reference{File: "app/agents.py", Format: "python", Select: items[0].Select, Map: items[0].Map}
	projection, err := adapter.ParseSource(bundle, syncdomain.VariationID("p", "c", "v"), reference)
	require.NoError(t, err, "ParseSource accepts the listed map")
	messages := projection.(syncdomain.VariationProjection).Messages
	require.NotNil(t, messages)
	assert.Len(t, *messages, 2)
}

// The list maps the main prompt field before a variant name, and it passes a
// field that is not text to reach a later field that holds a string. When no
// field holds text, the first field gives the reason.
func TestListPrefersTheMainPromptFieldAndPassesAFieldThatIsNotText(t *testing.T) {
	list := func(t *testing.T, path, format, source string) adapter.ListItem {
		t.Helper()
		items, err := adapter.List(adaptertest.Bundle(path, []byte(source)), format, syncdomain.KindVariation)
		require.NoError(t, err)
		require.Len(t, items, 1)
		return items[0]
	}

	item := list(t, "prompt.json", "json", `{"instruction": "Old.", "prompt": "Be brief."}`)
	assert.Equal(t, map[string]string{"prompt": "prompt"}, item.Map, "prompt comes before the variant name instruction")
	assert.True(t, item.CanSync())

	item = list(t, "prompts.py", "python", "SUPPORT = {\"instruction\": \"Old.\", \"prompt\": \"Be brief.\"}\n")
	assert.Equal(t, "SUPPORT", item.ID)
	assert.Equal(t, map[string]string{"prompt": "prompt"}, item.Map, "a constant uses the same order")

	item = list(t, "prompt.json", "json", `{"instructions": 3, "prompt": "Be brief."}`)
	assert.Equal(t, map[string]string{"prompt": "prompt"}, item.Map, "a field that is not text does not end the search")
	assert.True(t, item.CanSync())

	item = list(t, "prompt.json", "json", `{"instructions": 3, "prompt": 4}`)
	assert.Equal(t, map[string]string{"prompt": "instructions"}, item.Map, "the first field gives the reason")
	assert.Equal(t, "its instructions is not a string", item.Reason)

	item = list(t, "agents.py", "python", "from agents import Agent\n\nsupport = Agent(goal=\"Help.\", instructions=\"Be brief.\")\n")
	assert.Equal(t, map[string]string{"prompt": "instructions"}, item.Map, "instructions comes before goal")
}

// A message list with a role that ParseSource does not accept is listed as
// unable to sync, with a reason that names the role. The list applies the
// same role check as ParseSource, for a literal list and for a constant.
func TestListRejectsAMessageRoleThatSyncDoesNotAccept(t *testing.T) {
	source := `from langchain_core.prompts import ChatPromptTemplate

MESSAGES = [("system", "Be brief."), ("tool", "The order is late.")]

inline = ChatPromptTemplate.from_messages([("system", "Be brief."), ("tool", "The order is late.")])
constant = ChatPromptTemplate.from_messages(MESSAGES)
`
	bundle := adaptertest.Bundle("app/prompts.py", []byte(source))
	items, err := adapter.List(bundle, "python", syncdomain.KindVariation)
	require.NoError(t, err)
	require.Len(t, items, 2, "the list constant itself is not text")
	for _, item := range items {
		assert.Equal(t, map[string]string{"messages": "messages"}, item.Map, item.ID)
		assert.Equal(t, `its messages has the role "tool", which sync does not accept. Use system, user, or assistant.`, item.Reason, item.ID)
		reference := syncdomain.Reference{File: "app/prompts.py", Format: "python", Select: item.Select, Map: item.Map}
		_, err := adapter.ParseSource(bundle, syncdomain.VariationID("p", "c", "v"), reference)
		require.Error(t, err, "the list agrees with ParseSource for %s", item.ID)
	}
}

// A skill maps the text that sync can write. A body field that sync cannot
// write gives way to a later body field, and a description that sync cannot
// write stays out of the map when the body can be synced, because a link
// accepts a skill with a body only. When nothing can be synced, the first
// present field gives the reason.
func TestListMapsTheUsableTextOfASkill(t *testing.T) {
	id := syncdomain.ResourceID{Kind: syncdomain.KindSkill, ProjectKey: "p", LookupKey: "refunds"}
	tests := map[string]struct {
		path, format, source string
		fieldMap             map[string]string
		reason               string
	}{
		"json body after an unusable markdown": {
			path: "skill.json", format: "json", source: `{"markdown": 3, "body": "Refund within 30 days."}`,
			fieldMap: map[string]string{"markdown": "body"},
		},
		"json body beside an unusable description": {
			path: "skill.json", format: "json", source: `{"description": 3, "body": "Refund within 30 days."}`,
			fieldMap: map[string]string{"markdown": "body"},
		},
		"json description beside an unusable body": {
			path: "skill.json", format: "json", source: `{"description": "How to refund.", "markdown": 3}`,
			fieldMap: map[string]string{"description": "description"},
		},
		"json nothing usable": {
			path: "skill.json", format: "json", source: `{"description": 3, "markdown": 4}`,
			fieldMap: map[string]string{"description": "description"}, reason: "its description is not a string",
		},
		"python body after a computed markdown": {
			path: "skills.py", format: "python", source: "REFUNDS = {\"markdown\": build(), \"body\": \"Refund within 30 days.\"}\n",
			fieldMap: map[string]string{"markdown": "body"},
		},
		"python body beside a computed description": {
			path: "skills.py", format: "python", source: "REFUNDS = {\"description\": describe(), \"body\": \"Refund within 30 days.\"}\n",
			fieldMap: map[string]string{"markdown": "body"},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			bundle := adaptertest.Bundle(test.path, []byte(test.source))
			items, err := adapter.List(bundle, test.format, syncdomain.KindSkill)
			require.NoError(t, err)
			require.Len(t, items, 1)
			assert.Equal(t, test.fieldMap, items[0].Map)
			assert.Equal(t, test.reason, items[0].Reason)
			reference := syncdomain.Reference{File: test.path, Format: test.format, Select: items[0].Select, Map: items[0].Map}
			_, err = adapter.ParseSource(bundle, id, reference)
			if test.reason == "" {
				require.NoError(t, err, "ParseSource accepts the listed map")
			} else {
				require.Error(t, err, "the list agrees with ParseSource")
			}
		})
	}
}
