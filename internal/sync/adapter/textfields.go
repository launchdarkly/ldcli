package adapter

import "slices"

// variationTextFields names every field that holds the prompt text of an
// agent or a prompt, in the order that List tries them. The order decides
// which field a list maps when a resource has more than one. The field that
// holds the whole prompt comes first (instructions, prompt), then the system
// text, then a message list, then a template, then the text of a task
// (description, expected_output). The variant names (instruction,
// system_prompt, system_message) come after the main names, so an object with
// instruction and prompt maps prompt. The fields that only an agent has (goal,
// backstory) come last. This is the one place that sets the order.
var variationTextFields = []string{
	"instructions", "prompt", "system", "messages", "template", "description", "expected_output",
	"instruction", "system_prompt", "system_message", "goal", "backstory",
}

// AgentTextFields names the fields of an agent that hold its prompt text, in
// list order. An agent holds its text in an instruction field, a system
// field, a message list, or the goal and backstory of a CrewAI agent. It has
// no template, and its description is not its prompt. The code adapters
// translate the placeholders of these fields, and List maps the first one
// that an agent has, so the list and the sync agree on what is prompt text.
var AgentTextFields = withoutFields(variationTextFields, "template", "description", "expected_output")

// PromptTextFields names the fields of a prompt that hold its text, in list
// order. A prompt has no field that only an agent has. The adapters and List
// use it as they use AgentTextFields.
var PromptTextFields = withoutFields(variationTextFields, "instruction", "goal", "backstory")

// withoutFields returns the names of a list that are not excluded, in order.
func withoutFields(names []string, excluded ...string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool {
		return slices.Contains(excluded, name)
	})
}
