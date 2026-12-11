package prompt

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
)

func TestRuntimeHintNamesTheResolveCallOfTheLanguage(t *testing.T) {
	id := syncdomain.VariationID("production", "support", "default")
	for name, test := range map[string]struct {
		reference syncdomain.Reference
		call      string
	}{
		"Python agent": {
			syncdomain.Reference{File: "app/agents.py", Select: `agents[id="support"]`},
			`await resolve_openai_agent(agent, key="support", context=context, linked_variation="default")`,
		},
		"Python string": {
			syncdomain.Reference{File: "app/prompts.py", Select: `constants[id="BASE_PROMPT"]`},
			`await resolve_prompt(prompt, key="support", context=context, linked_variation="default")`,
		},
		"TypeScript agent": {
			syncdomain.Reference{File: "src/agents.ts", Select: `agents[id="support"]`},
			`await resolveOpenAIAgent(agent, { key: 'support', context, linkedVariation: 'default' })`,
		},
		"JavaScript string": {
			syncdomain.Reference{File: "src/prompts.mjs", Select: `constants[id="BASE_PROMPT"]`},
			`await resolvePrompt(prompt, { key: 'support', context, linkedVariation: 'default' })`,
		},
		"Go": {
			syncdomain.Reference{File: "internal/prompts.go"},
			`aiserver.ResolvePrompt(ctx, aiserver.ResolvePromptArgs{Key: "support", Context: ldContext, LinkedVariation: "default", ...})`,
		},
		"other file": {
			syncdomain.Reference{File: "prompts/support.md"},
			`Call resolve_prompt (Python), resolvePrompt (TypeScript), or aiserver.ResolvePrompt (Go) with key "support" and linked variation "default".`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, []string{
				"Note: Your app must call the AI SDK at runtime to use targeting, rollouts, and monitoring for this prompt:",
				"  " + test.call,
				"This call matches the code-defined prompts API of the AI SDK. That API is a draft, and the names can change.",
			}, runtimeHint(id, test.reference))
		})
	}
}

func TestRuntimeHintIsOnlyForPlainOutputOfAVariation(t *testing.T) {
	variation := syncdomain.VariationID("production", "support", "default")
	tool := ResourceID{Kind: syncdomain.KindTool, ProjectKey: "production", LookupKey: "lookup"}
	reference := syncdomain.Reference{File: "agents.py"}
	for name, test := range map[string]struct {
		id         ResourceID
		outputKind string
		want       bool
	}{
		"plaintext": {variation, outputPlaintext, true},
		"default":   {variation, "", true},
		"markdown":  {variation, outputMarkdown, true},
		"JSON":      {variation, outputJSON, false},
		"tool link": {tool, outputPlaintext, false},
	} {
		t.Run(name, func(t *testing.T) {
			var output bytes.Buffer
			writeRuntimeHint(&output, test.outputKind, test.id, reference)
			assert.Equal(t, test.want, output.Len() != 0)
		})
	}
}
