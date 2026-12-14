package adapter

// AgentTextFields names the fields of an agent that hold its prompt text,
// with the main field first. PromptTextFields does the same for a prompt. A
// CrewAI agent holds its text in goal and backstory, and a CrewAI task in
// description and expected_output. The code adapters translate the
// placeholders of these fields, and List maps the first one that a resource
// has, so the list and the sync agree on what is prompt text.
var (
	AgentTextFields = []string{
		"instructions", "instruction", "prompt", "system_prompt", "system", "system_message", "goal", "backstory",
	}
	PromptTextFields = []string{
		"instructions", "prompt", "system", "system_prompt", "system_message", "messages", "template",
		"description", "expected_output",
	}
)

// variationTextFields is the union of the agent and prompt fields, in order.
// A constant or a whole file can hold an agent or a prompt, so List tries
// every field for them.
var variationTextFields = unionFields(AgentTextFields, PromptTextFields)

// unionFields returns the names of every list once, in order.
func unionFields(lists ...[]string) []string {
	var union []string
	seen := map[string]bool{}
	for _, list := range lists {
		for _, name := range list {
			if !seen[name] {
				seen[name] = true
				union = append(union, name)
			}
		}
	}
	return union
}
