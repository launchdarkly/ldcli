package prompt

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncconsole "github.com/launchdarkly/ldcli/internal/sync/console"
)

// The names in this file come from the code-defined prompts API of the AI
// SDK. That API is a draft, so keep every name here, in one place, and
// change them here when the SDK changes them.
const (
	pythonResolveAgent      = "resolve_openai_agent"
	pythonResolvePrompt     = "resolve_prompt"
	pythonLinkedVariation   = "linked_variation"
	typeScriptResolveAgent  = "resolveOpenAIAgent"
	typeScriptResolvePrompt = "resolvePrompt"
	typeScriptLinkedVariant = "linkedVariation"
	goResolvePrompt         = "aiserver.ResolvePrompt"
	goResolvePromptArgs     = "aiserver.ResolvePromptArgs"
	goLinkedVariation       = "LinkedVariation"
)

const (
	runtimeHintIntro = "Note: Your app must call the AI SDK at runtime to use targeting, rollouts, and monitoring for this prompt:"
	runtimeHintDraft = "This call matches the code-defined prompts API of the AI SDK. That API is a draft, and the names can change."
)

// runtimeHint returns the lines that tell the user how the app uses a linked
// prompt variation at runtime. The language comes from the extension of the
// linked file. A file in another language gets the names in every language.
func runtimeHint(id ResourceID, reference syncdomain.Reference) []string {
	configKey, variationKey, err := id.VariationKeys()
	if err != nil {
		return nil
	}
	agent := strings.HasPrefix(strings.TrimSpace(reference.Select), "agents[")
	var call string
	switch strings.ToLower(filepath.Ext(reference.File)) {
	case ".py":
		call = fmt.Sprintf("await %s(prompt, key=%q, context=context, %s=%q)",
			pythonResolvePrompt, configKey, pythonLinkedVariation, variationKey)
		if agent {
			call = fmt.Sprintf("await %s(agent, key=%q, context=context, %s=%q)",
				pythonResolveAgent, configKey, pythonLinkedVariation, variationKey)
		}
	case ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs":
		call = fmt.Sprintf("await %s(prompt, { key: '%s', context, %s: '%s' })",
			typeScriptResolvePrompt, configKey, typeScriptLinkedVariant, variationKey)
		if agent {
			call = fmt.Sprintf("await %s(agent, { key: '%s', context, %s: '%s' })",
				typeScriptResolveAgent, configKey, typeScriptLinkedVariant, variationKey)
		}
	case ".go":
		call = fmt.Sprintf("%s(ctx, %s{Key: %q, Context: ldContext, %s: %q, ...})",
			goResolvePrompt, goResolvePromptArgs, configKey, goLinkedVariation, variationKey)
	default:
		call = fmt.Sprintf("Call %s (Python), %s (TypeScript), or %s (Go) with key %q and linked variation %q.",
			pythonResolvePrompt, typeScriptResolvePrompt, goResolvePrompt, configKey, variationKey)
	}
	return []string{runtimeHintIntro, "  " + call, runtimeHintDraft}
}

// writeRuntimeHint writes the runtime hint after a link of a prompt
// variation. JSON output gets no hint, so that the output stays machine
// readable.
func writeRuntimeHint(output io.Writer, outputKind string, id ResourceID, reference syncdomain.Reference) {
	if id.Kind != syncdomain.KindVariation || outputKind == outputJSON {
		return
	}
	console := syncconsole.New(output)
	for _, line := range runtimeHint(id, reference) {
		_ = console.Line(line)
	}
}
