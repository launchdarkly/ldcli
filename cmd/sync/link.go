package sync

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	"github.com/launchdarkly/ldcli/internal/resources"
	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncprompt "github.com/launchdarkly/ldcli/internal/sync/prompt"
)

// linkExamples are the examples of the link command of each resource kind.
var linkExamples = map[syncdomain.Kind]string{
	syncdomain.KindVariation: `  # Link one Python agent to a prompt variation
  ldcli sync prompts link \
    --file app/agents.py \
    --select 'agents[id="support"]' \
    --map prompt=instructions \
    --project production --config-key support --key default \
    --yes --no-input

  # Create the config and the variation when LaunchDarkly has none
  ldcli sync prompts link \
    --file app/agents.py \
    --select 'agents[id="support"]' \
    --map prompt=instructions \
    --project production --config-key support --key default \
    --upsert --model-config-key OpenAI.gpt-5 \
    --yes --no-input

  # Link one Python string constant to a prompt variation
  ldcli sync prompts link \
    --file app/prompts.py \
    --select 'constants[id="BASE_PROMPT"]' \
    --project production --config-key support --key default \
    --yes --no-input

  # List the agents, prompts, and constants of a file, with the link command of each one
  ldcli sync prompts link --file app/agents.py --list`,
	syncdomain.KindTool: `  # Link one TypeScript MCP tool
  ldcli sync tools link \
    --file src/server.ts \
    --select 'tools[id="lookup_order"]' \
    --map description=description \
    --project production --key lookup_order \
    --yes --no-input

  # List the tools of a file, with the link command of each one
  ldcli sync tools link --file src/server.ts --list`,
	syncdomain.KindSkill: `  # Link one Agent Skill file
  ldcli sync skills link \
    --file .agents/skills/refunds/SKILL.md \
    --project production --key refunds \
    --yes --no-input

  # Show what the file holds, with the link command
  ldcli sync skills link --file .agents/skills/refunds/SKILL.md --list`,
}

// linkRuntimeHelp tells the user what the app needs after a link of a prompt
// variation.
var linkRuntimeHelp = map[syncdomain.Kind]string{
	syncdomain.KindVariation: " After a link, the output names the AI SDK call that your app must make at runtime for targeting, rollouts, and monitoring.",
}

// newLinkCmd creates the link command of one resource kind. Link records a
// .ref.yaml descriptor for a repository source and then syncs the resource.
func newLinkCmd(client resources.Client, kind syncdomain.Kind) *cobra.Command {
	scope, noun, asks := syncdomain.ScopePrompts, "prompt variation", "the project, the config, and the variation"
	if kind != syncdomain.KindVariation {
		scope = syncdomain.Scope(kind + "s")
		noun = string(kind)
		asks = fmt.Sprintf("the project and the %s", kind)
	}
	cmd := &cobra.Command{
		Use:   "link",
		Short: fmt.Sprintf("Link a repository source to one %s", noun),
		Long: fmt.Sprintf("Link a repository source to one %s. "+
			"Link reads only the named file, shows the descriptor and the sync plan, and writes the descriptor after you confirm. "+
			"It then syncs the %s. With --upsert, it creates the %s in LaunchDarkly when it does not exist, and the config of a variation too. "+
			"In a terminal, link asks for %s when the flags do not name them. With --dry-run, link shows the descriptor and the plan and writes nothing. "+
			"With --list, link reads the file and lists the values that --select can pick, with the link command of each one. It links nothing.",
			noun, noun, noun, asks) +
			linkRuntimeHelp[kind] +
			"\n\n" + selectAndMapHelp(kind),
		Example: linkExamples[kind],
		Args:    validatedArgs(cobra.NoArgs),
		RunE: runCommand(client, scope, func(cmd *cobra.Command, _ []string) (syncprompt.CommandAction, error) {
			if list, _ := cmd.Flags().GetBool(listFlag); list {
				return linkListAction(cmd, kind)
			}
			target, err := linkTargetFilter(cmd, kind)
			if err != nil {
				return nil, err
			}
			fieldMap, err := parseFieldMappings(mustStringArray(cmd, mapFlag))
			if err != nil {
				return nil, err
			}
			upsert, _ := cmd.Flags().GetBool(upsertFlag)
			dryRun, _ := cmd.Flags().GetBool(dryRunFlag)
			return syncprompt.SourceLinkAction{
				Kind:           kind,
				Target:         target,
				ID:             linkID(target, kind),
				DryRun:         dryRun,
				File:           mustString(cmd, fileFlag),
				Select:         mustString(cmd, selectFlag),
				Map:            fieldMap,
				Upsert:         upsert,
				ModelConfigKey: mustString(cmd, modelConfigKeyFlag),
				Mode:           syncdomain.VariationMode(mustString(cmd, modeFlag)),
			}, nil
		}),
	}
	addTargetFlags(cmd, linkFlagHelp(kind))
	cmd.Flags().String(fileFlag, "", "Repository source file")
	cmd.Flags().String(selectFlag, "", "Path of one value in the file, for example 'agents[id=\"support\"]'. This is a path, not a field=path mapping.")
	cmd.Flags().StringArray(mapFlag, nil, mapFlagHelp(kind))
	cmd.Flags().Bool(listFlag, false, "List the values of --file that --select can pick, with the link command of each one. Links nothing.")
	cmd.Flags().Bool(upsertFlag, false, fmt.Sprintf("Create the %s in LaunchDarkly when it does not exist", noun))
	if kind == syncdomain.KindVariation {
		cmd.Flags().String(modelConfigKeyFlag, "", "Model config of a variation that --upsert creates. The create uses its latest version.")
		cmd.Flags().String(modeFlag, "", "Mode of a config that --upsert creates: agent or completion. The default comes from the source.")
	}
	_ = cmd.MarkFlagRequired(fileFlag)
	addApplyFlags(cmd, scope, true)
	return cmd
}

// listConflictFlags are the flags that a link with --list does not take. The
// list names no target and selects nothing.
var listConflictFlags = []string{
	selectFlag, mapFlag, upsertFlag, dryRunFlag, modelConfigKeyFlag, modeFlag, cliflags.ProjectFlag, configKeyFlag, keyFlag,
}

// linkListAction reads the flags of a link with --list. The list takes only
// --file, so another selection or target flag is an error.
func linkListAction(cmd *cobra.Command, kind syncdomain.Kind) (syncprompt.CommandAction, error) {
	for _, name := range listConflictFlags {
		if flag := cmd.Flags().Lookup(name); flag != nil && flag.Changed {
			return nil, fmt.Errorf("--list does not take --%s. It lists the values of the file and links nothing.", name)
		}
	}
	return syncprompt.ListAction{Kind: kind, File: mustString(cmd, fileFlag)}, nil
}

// linkFlagHelp describes the target flags of a link. Each flag skips one
// question, and link takes exactly one key.
func linkFlagHelp(kind syncdomain.Kind) targetFlagHelp {
	if kind == syncdomain.KindVariation {
		return targetFlagHelp{
			project:        questionFlagHelp.project,
			configKey:      questionFlagHelp.configKey,
			key:            "Variation key. Skips the variation question. Needs --config-key.",
			projectDefault: true,
		}
	}
	name := strings.ToUpper(string(kind[:1])) + string(kind[1:])
	return targetFlagHelp{
		project:        questionFlagHelp.project,
		key:            fmt.Sprintf("%s key. Skips the %s question. Needs --project.", name, kind),
		projectDefault: true,
	}
}

// mapFlagHelp describes --map for one resource kind, and names the files
// that need no --map.
func mapFlagHelp(kind syncdomain.Kind) string {
	field, file := "description", ""
	switch kind {
	case syncdomain.KindVariation:
		field, file = "prompt", "a Markdown file, or for "
	case syncdomain.KindSkill:
		file = "a SKILL.md file, or for "
	}
	return "Field and its path in the selected value, in field=path form, for example " + field + "=instructions. " +
		"Repeat for more fields. Optional for " + file + "a Python, TypeScript, or JavaScript select that picks a string."
}

// selectAndMapHelp explains --select and --map, with one line for each kind
// of file.
func selectAndMapHelp(kind syncdomain.Kind) string {
	code := "  Python, TypeScript, JavaScript: pass --select. " +
		"Pass --map too, unless the value is a string. For a string, --map is %s=$.\n"
	help := "--select picks one value in the file, for example one agent, one tool, or one string constant. " +
		"--map names the part of the selected value that becomes each field, in field=path form. " +
		"The path $ is the selected value itself.\n\n"
	switch kind {
	case syncdomain.KindVariation:
		help += fmt.Sprintf(code, "prompt") +
			"  JSON, YAML, TOML: --select is $ by default. Pass --map.\n" +
			"  Markdown: --select is $ and --map is prompt=body by default.\n"
	case syncdomain.KindSkill:
		help += "  SKILL.md: --select is $, and --map takes the description and the body of the file.\n" +
			fmt.Sprintf(code, "markdown") +
			"  Other files: --select is $ by default. Pass --map.\n"
	default:
		help += fmt.Sprintf(code, "description") +
			"  Other files: --select is $ by default. Pass --map.\n"
	}
	return help + "\nIf a Python, TypeScript, or JavaScript file has no --select, the error lists the paths in the file. " +
		"If --select or a --map path does not find a value, the error lists the paths that the file has at that level."
}

// linkTargetFilter reads the target flags of a link. The flags may leave
// parts of the target out, because the runner asks for them. Link takes one
// key at most.
func linkTargetFilter(cmd *cobra.Command, kind syncdomain.Kind) (syncdomain.Filter, error) {
	filter := targetFilter(cmd)
	if err := filter.Validate(kind); err != nil {
		return syncdomain.Filter{}, err
	}
	if len(filter.Keys) > 1 {
		return syncdomain.Filter{}, errors.New("link takes one --key")
	}
	return filter, nil
}

// linkID returns the resource that complete target flags name. When a flag
// is missing, it returns the zero value, and the runner asks for the part.
func linkID(filter syncdomain.Filter, kind syncdomain.Kind) syncdomain.ResourceID {
	switch {
	case filter.Project == "" || len(filter.Keys) != 1:
		return syncdomain.ResourceID{}
	case kind == syncdomain.KindVariation && filter.ConfigKey == "":
		return syncdomain.ResourceID{}
	case kind == syncdomain.KindVariation:
		return syncdomain.VariationID(filter.Project, filter.ConfigKey, filter.Keys[0])
	default:
		return syncdomain.ResourceID{Kind: kind, ProjectKey: filter.Project, LookupKey: filter.Keys[0]}
	}
}

// sourceLinkID reads the resource that the target flags name, or the zero
// value when a flag is missing.
func sourceLinkID(cmd *cobra.Command, kind syncdomain.Kind) (syncdomain.ResourceID, error) {
	filter, err := linkTargetFilter(cmd, kind)
	if err != nil {
		return syncdomain.ResourceID{}, err
	}
	return linkID(filter, kind), nil
}

// parseFieldMappings reads the --map values. Each value is field=path.
func parseFieldMappings(values []string) (map[string]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	fieldMap := make(map[string]string, len(values))
	for _, value := range values {
		field, path, ok := strings.Cut(value, "=")
		if !ok || field == "" || path == "" {
			return nil, fmt.Errorf("invalid --map %q; expected field=path", value)
		}
		if _, duplicate := fieldMap[field]; duplicate {
			return nil, fmt.Errorf("--map field %q was provided more than once", field)
		}
		fieldMap[field] = path
	}
	return fieldMap, nil
}

func mustString(cmd *cobra.Command, name string) string {
	value, _ := cmd.Flags().GetString(name)
	return value
}

func mustStringArray(cmd *cobra.Command, name string) []string {
	value, _ := cmd.Flags().GetStringArray(name)
	return value
}
