package prompt

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
)

func TestRuntimeHintNamesTheResolveCallOfTheLanguage(t *testing.T) {
	id := syncdomain.VariationID("production", "support", "default")
	for name, test := range map[string]struct {
		reference syncdomain.Reference
		call      string
		want      string
	}{
		"Python OpenAI agent": {
			syncdomain.Reference{File: "app/agents.py"}, callOpenAIAgent,
			`await resolve_openai_agent(agent, key="support", context=context, linked_variation="default")`,
		},
		"Python Claude agent options": {
			syncdomain.Reference{File: "app/agents.py"}, callClaudeAgentOptions,
			`await resolve_claude_agent_options(options, key="support", context=context, linked_variation="default")`,
		},
		"Python LangChain prompt": {
			syncdomain.Reference{File: "app/prompts.py"}, callLangChainPrompt,
			`await resolve_langchain_prompt(prompt, key="support", context=context, linked_variation="default")`,
		},
		"Python string": {
			syncdomain.Reference{File: "app/prompts.py"}, "",
			`await resolve_prompt(prompt, key="support", context=context, linked_variation="default")`,
		},
		"Python agent of another framework": {
			syncdomain.Reference{File: "app/crew.py"}, "crewai-agent",
			`await resolve_prompt(prompt, key="support", context=context, linked_variation="default")`,
		},
		"TypeScript OpenAI agent": {
			syncdomain.Reference{File: "src/agents.ts"}, callOpenAIAgent,
			`await resolveOpenAIAgent(agent, { key: 'support', context, linkedVariation: 'default' })`,
		},
		"TypeScript Claude agent options": {
			syncdomain.Reference{File: "src/agents.ts"}, callClaudeAgentOptions,
			`await resolveClaudeAgentOptions(options, { key: 'support', context, linkedVariation: 'default' })`,
		},
		"TypeScript LangChain prompt": {
			syncdomain.Reference{File: "src/prompts.ts"}, callLangChainPrompt,
			`await resolveLangChainPrompt(prompt, { key: 'support', context, linkedVariation: 'default' })`,
		},
		"JavaScript string": {
			syncdomain.Reference{File: "src/prompts.mjs"}, "",
			`await resolvePrompt(prompt, { key: 'support', context, linkedVariation: 'default' })`,
		},
		"Go": {
			syncdomain.Reference{File: "internal/prompts.go"}, "",
			`aiserver.ResolvePrompt(ctx, aiserver.ResolvePromptArgs{Key: "support", Context: ldContext, LinkedVariation: "default", Prompt: aiserver.Prompt{Text: prompt}})`,
		},
		"other file": {
			syncdomain.Reference{File: "prompts/support.md"}, "",
			`Call resolve_prompt (Python), resolvePrompt (TypeScript), or aiserver.ResolvePrompt (Go) with key "support" and linked variation "default".`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, []string{
				"Note: Your app must call the AI SDK at runtime to use targeting, rollouts, and monitoring for this prompt:",
				"  " + test.want,
				"This call matches the code-defined prompts API of the AI SDK. That API is a draft, and the names can change.",
			}, runtimeHint(id, test.reference, test.call))
		})
	}
}

// The hint reads the linked file to find the framework of the selected value,
// also when the selector picks a field inside it.
func TestLinkedCallNamesTheFrameworkOfTheSelectedValue(t *testing.T) {
	id := syncdomain.VariationID("production", "support", "default")
	for name, test := range map[string]struct {
		file, source, selector, want string
	}{
		"Python OpenAI agent": {
			"agents.py", "from agents import Agent\nsupport = Agent(name=\"support\", instructions=\"Help.\")\n",
			`agents[id="support"]`, callOpenAIAgent,
		},
		"Python field of an OpenAI agent": {
			"agents.py", "from agents import Agent\nsupport = Agent(name=\"support\", instructions=\"Help.\")\n",
			`agents[id="support"].instructions`, callOpenAIAgent,
		},
		"Python CrewAI agent": {
			"crew.py", "from crewai import Agent\nsupport = Agent(role=\"support\", goal=\"Help.\", backstory=\"B\")\n",
			`agents[id="support"]`, "crewai-agent",
		},
		"Python LangChain prompt": {
			"prompts.py", "from langchain_core.prompts import ChatPromptTemplate\n" +
				"support = ChatPromptTemplate.from_messages([(\"system\", \"Help.\")])\n",
			`prompts[id="support"]`, callLangChainPrompt,
		},
		"Python LlamaIndex prompt": {
			"prompts.py", "from llama_index.core import PromptTemplate\nsupport = PromptTemplate(\"Help.\")\n",
			`prompts[id="support"]`, "llama-prompt",
		},
		"Python constant": {
			"prompts.py", "SUPPORT = \"Help.\"\n", `constants[id="SUPPORT"]`, "",
		},
		"TypeScript OpenAI agent": {
			"agents.ts", "import { Agent } from '@openai/agents';\n" +
				"export const support = new Agent({ name: 'support', instructions: 'Help.' });\n",
			`agents[id="support"]`, callOpenAIAgent,
		},
		"TypeScript LangChain prompt": {
			"prompts.ts", "import { ChatPromptTemplate } from '@langchain/core/prompts';\n" +
				"export const support = ChatPromptTemplate.fromMessages([['system', 'Help.']]);\n",
			`prompts[id="support"]`, callLangChainPrompt,
		},
		"missing file": {"", "", `agents[0]`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			file := test.file
			if file == "" {
				file = "missing.py"
			} else {
				require.NoError(t, os.WriteFile(filepath.Join(root, file), []byte(test.source), 0o644))
			}
			reference := syncdomain.Reference{File: file, Select: test.selector}
			assert.Equal(t, test.want, linkedCall(root, id, reference))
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
			writeRuntimeHint(&output, test.outputKind, t.TempDir(), test.id, reference)
			assert.Equal(t, test.want, output.Len() != 0)
		})
	}
}
