package prompt

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncadapter "github.com/launchdarkly/ldcli/internal/sync/adapter"
	syncconsole "github.com/launchdarkly/ldcli/internal/sync/console"
	synclocal "github.com/launchdarkly/ldcli/internal/sync/local"
)

// The names in this file come from the code-defined prompts API of the AI
// SDK. That API is a draft, so keep every name here, in one place, and
// change them here when the SDK changes them.
const (
	pythonResolvePrompt          = "resolve_prompt"
	pythonResolveOpenAIAgent     = "resolve_openai_agent"
	pythonResolveClaudeOptions   = "resolve_claude_agent_options"
	pythonResolveLangChainPrompt = "resolve_langchain_prompt"
	pythonLinkedVariation        = "linked_variation"

	typeScriptResolvePrompt          = "resolvePrompt"
	typeScriptResolveOpenAIAgent     = "resolveOpenAIAgent"
	typeScriptResolveClaudeOptions   = "resolveClaudeAgentOptions"
	typeScriptResolveLangChainPrompt = "resolveLangChainPrompt"
	typeScriptLinkedVariation        = "linkedVariation"

	goResolvePrompt     = "aiserver.ResolvePrompt"
	goResolvePromptArgs = "aiserver.ResolvePromptArgs"
	goPrompt            = "aiserver.Prompt"
	goLinkedVariation   = "LinkedVariation"
)

// Framework calls that have a resolve call of their own in the AI SDK. They
// are the values of syncadapter.Node.Call. Sync does not read the options of
// the Claude Agent SDK yet, so no linked file has claude-agent-options, but
// the name is here for when it does.
const (
	callOpenAIAgent        = "openai-agent"
	callClaudeAgentOptions = "claude-agent-options"
	callLangChainPrompt    = "langchain-prompt"
)

const (
	runtimeHintIntro = "Note: Your app must call the AI SDK at runtime to use targeting, rollouts, and monitoring for this prompt:"
	runtimeHintDraft = "This call matches the code-defined prompts API of the AI SDK. That API is a draft, and the names can change."
)

// resolveCall is the resolve call of one framework, with the name of the
// value that the app passes to it.
type resolveCall struct {
	python, typeScript, argument string
}

// resolveCallFor returns the resolve call of a framework call. Every other
// value, such as a string constant or the agent of another framework, uses
// the prompt form.
func resolveCallFor(call string) resolveCall {
	switch call {
	case callOpenAIAgent:
		return resolveCall{pythonResolveOpenAIAgent, typeScriptResolveOpenAIAgent, "agent"}
	case callClaudeAgentOptions:
		return resolveCall{pythonResolveClaudeOptions, typeScriptResolveClaudeOptions, "options"}
	case callLangChainPrompt:
		return resolveCall{pythonResolveLangChainPrompt, typeScriptResolveLangChainPrompt, "prompt"}
	default:
		return resolveCall{pythonResolvePrompt, typeScriptResolvePrompt, "prompt"}
	}
}

// runtimeHint returns the lines that tell the user how the app uses a linked
// prompt variation at runtime. call is the framework call that defines the
// linked value, or empty. The language comes from the extension of the
// linked file. A file in another language gets the names in every language.
func runtimeHint(id ResourceID, reference syncdomain.Reference, call string) []string {
	configKey, variationKey, err := id.VariationKeys()
	if err != nil {
		return nil
	}
	resolve := resolveCallFor(call)
	var line string
	switch strings.ToLower(filepath.Ext(reference.File)) {
	case ".py":
		line = fmt.Sprintf("await %s(%s, key=%q, context=context, %s=%q)",
			resolve.python, resolve.argument, configKey, pythonLinkedVariation, variationKey)
	case ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs":
		line = fmt.Sprintf("await %s(%s, { key: '%s', context, %s: '%s' })",
			resolve.typeScript, resolve.argument, configKey, typeScriptLinkedVariation, variationKey)
	case ".go":
		line = fmt.Sprintf("%s(ctx, %s{Key: %q, Context: ldContext, %s: %q, Prompt: %s{Text: prompt}})",
			goResolvePrompt, goResolvePromptArgs, configKey, goLinkedVariation, variationKey, goPrompt)
	default:
		line = fmt.Sprintf("Call %s (Python), %s (TypeScript), or %s (Go) with key %q and linked variation %q.",
			pythonResolvePrompt, typeScriptResolvePrompt, goResolvePrompt, configKey, variationKey)
	}
	return []string{runtimeHintIntro, "  " + line, runtimeHintDraft}
}

// linkedCall returns the framework call that defines the value a reference
// selects, or an empty string when it cannot tell. The hint then names the
// prompt form.
func linkedCall(repositoryRoot string, id ResourceID, reference syncdomain.Reference) string {
	if reference.Format == "" {
		format, err := syncadapter.InferFormat(id, reference.File)
		if err != nil {
			return ""
		}
		reference.Format = format
	}
	bundle, err := synclocal.ReadSourceBundle(repositoryRoot, reference)
	if err != nil {
		return ""
	}
	root, err := syncadapter.Parse(bundle, reference.Format)
	if err != nil {
		return ""
	}
	return root.CallOf(reference.Select)
}

// writeRuntimeHint writes the runtime hint after a link of a prompt
// variation. JSON output gets no hint, so that the output stays machine
// readable.
func writeRuntimeHint(
	output io.Writer, outputKind, repositoryRoot string, id ResourceID, reference syncdomain.Reference,
) {
	if id.Kind != syncdomain.KindVariation || outputKind == outputJSON {
		return
	}
	console := syncconsole.New(output)
	for _, line := range runtimeHint(id, reference, linkedCall(repositoryRoot, id, reference)) {
		_ = console.Line(line)
	}
}
