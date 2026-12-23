package sync

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	resourcescmd "github.com/launchdarkly/ldcli/cmd/resources"
	"github.com/launchdarkly/ldcli/cmd/validators"
	lderrors "github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/output"
	"github.com/launchdarkly/ldcli/internal/resources"
	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
	syncprompt "github.com/launchdarkly/ldcli/internal/sync/prompt"
)

const (
	archiveFlag        = "archive"
	configKeyFlag      = "config-key"
	conflictFlag       = "conflict"
	contentFlag        = "content"
	descriptionFlag    = "description"
	diffFlag           = "diff"
	dryRunFlag         = "dry-run"
	fileFlag           = "file"
	forceFlag          = "force"
	jsonSchemaFlag     = "json-schema"
	keyFlag            = "key"
	listFlag           = "list"
	modeFlag           = "mode"
	modelConfigKeyFlag = "model-config-key"
	nameFlag           = "name"
	noInputFlag        = "no-input"
	resolveFlag        = "resolve"
	selectFlag         = "select"
	mapFlag            = "map"
	toFlag             = "to"
	upsertFlag         = "upsert"
	yesFlag            = "yes"
)

// NewPromptCmd creates the prompt synchronization command.
func NewPromptCmd(client resources.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "prompts",
		Short: "Synchronize local prompt variations with LaunchDarkly",
		Long: "Bootstrap local prompt variations from LaunchDarkly, add more variations, or synchronize changes using the LaunchDarkly manifest. " +
			"Sync rechecks state before every write, rerun sync after a change. " +
			staleCheckoutHelp + " " +
			"Tool and skill files that no prompt variation uses are not in this plan. Use ldcli sync all, ldcli sync tools, or ldcli sync skills to sync them.",
		Example: `  # Preview synchronization changes
  ldcli sync prompts --dry-run

  # Add the first variation without prompting
  ldcli sync prompts add --project production --config-key support --key default --no-input

  # Apply changes in an existing workspace without prompting
  ldcli sync prompts --yes --no-input

  # Sync one config, and prefer local changes when conflicts occur
  ldcli sync prompts --project production --config-key support --yes --conflict=local

  # Replace a newer LaunchDarkly version of a variation that the repository owns
  ldcli sync prompts --project production --config-key support --key default --force`,
		Args: validatedArgs(cobra.NoArgs),
		RunE: runCommand(client, syncdomain.ScopePrompts, buildSyncAction),
	}

	addTargetFlags(cmd, filterFlagHelp)
	addApplyFlags(cmd, syncdomain.ScopePrompts, true)
	cmd.AddCommand(
		newWatchCmd(client, syncdomain.ScopePrompts, filterFlagHelp),
		newAddCmd(client),
		newAttachCmd(client),
		newDetachCmd(client),
		newLinkCmd(client, syncdomain.KindVariation),
	)
	cmd.SetUsageTemplate(resourcescmd.SubcommandUsageTemplate())

	return cmd
}

type actionBuilder func(*cobra.Command, []string) (syncprompt.CommandAction, error)

// buildSyncAction reads the flags of a root sync command.
func buildSyncAction(cmd *cobra.Command, _ []string) (syncprompt.CommandAction, error) {
	dryRun, _ := cmd.Flags().GetBool(dryRunFlag)
	return syncprompt.SyncAction{DryRun: dryRun, Filter: targetFilter(cmd)}, nil
}

// runCommand returns the RunE function of a sync command. It runs the action
// that buildAction reads from the flags, in the scope of the command.
func runCommand(client resources.Client, scope syncdomain.Scope, buildAction actionBuilder) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		workingDirectory, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("get working directory: %w", err)
		}
		action, err := buildAction(cmd, args)
		if err != nil {
			return err
		}
		policy, err := conflictPolicy(cmd)
		if err != nil {
			return err
		}
		yes, _ := cmd.Flags().GetBool(yesFlag)
		noInput, _ := cmd.Flags().GetBool(noInputFlag)
		diff, _ := cmd.Flags().GetBool(diffFlag)
		force, _ := cmd.Flags().GetBool(forceFlag)
		outputKind := cliflags.GetOutputKind(cmd)

		err = syncprompt.NewRunner(client).Run(syncprompt.Options{
			WorkingDirectory: workingDirectory,
			AccessToken:      viper.GetString(cliflags.AccessTokenFlag),
			BaseURI:          viper.GetString(cliflags.BaseURIFlag),
			OutputKind:       outputKind,
			Scope:            scope,
			Action:           action,
			ConflictPolicy:   policy,
			Force:            force,
			Yes:              yes,
			NoInput:          noInput,
			Diff:             diff,
			Context:          cmd.Context(),
			Input:            cmd.InOrStdin(),
			Output:           cmd.OutOrStdout(),
			ErrorOutput:      cmd.ErrOrStderr(),
		})
		if err != nil {
			return syncCommandOutputError(err, outputKind)
		}
		return nil
	}
}

// syncCommandOutputError renders a sync error with its stable fields. A plan
// error can join several problems, so the output then lists every one of them.
func syncCommandOutputError(err error, outputKind string) error {
	problems := syncdomain.ProblemsFrom(err)
	var report any
	switch {
	case len(problems) == 0:
		report = apiErrorReport(err)
	case len(problems) == 1 && len(leafErrors(err)) == 1:
		report = problems[0]
		if outputKind != "json" {
			report = plaintextProblem(problems[0])
		}
	default:
		message := err.Error()
		if outputKind != "json" {
			message = plaintextMessage(err)
		}
		report = struct {
			*syncdomain.Problem
			Problems []*syncdomain.Problem `json:"problems"`
		}{
			Problem:  syncdomain.NewProblem(syncdomain.ErrorMultipleProblems, message, ""),
			Problems: problems,
		}
	}
	if report != nil {
		if data, marshalErr := json.Marshal(report); marshalErr == nil {
			err = lderrors.NewError(string(data))
		}
	}
	return output.NewCmdOutputError(err, outputKind)
}

// apiErrorReport builds the report of a sync error that holds a LaunchDarkly
// API response and no problem, so that the output shows the code, the
// message, and the suggestion of the response instead of "unknown error
// occurred". A failure names its resource before the response, and that
// name stays in front of the message. Every other leaf of the error keeps
// its text, in order, so that the report names every failure. It returns nil
// when no leaf holds an API response.
func apiErrorReport(err error) any {
	var messages []string
	code, suggestion := "", ""
	hasResponse := false
	for _, leaf := range leafErrors(err) {
		leafCode, message, leafSuggestion, ok := syncapi.ResponseDetails(leaf)
		if !ok {
			messages = append(messages, leaf.Error())
			continue
		}
		hasResponse = true
		if prefix, _, found := strings.Cut(leaf.Error(), "{"); found && strings.TrimSpace(prefix) != "" {
			message = strings.TrimSuffix(strings.TrimSpace(prefix), ":") + ": " + message
		}
		messages = append(messages, message)
		if code == "" {
			code, suggestion = leafCode, leafSuggestion
		}
	}
	if !hasResponse {
		return nil
	}
	return syncdomain.NewProblem(syncdomain.ErrorCode(code), strings.Join(messages, "; "), suggestion)
}

// plaintextProblem puts the resource and the source location of a problem
// in its message, because plaintext output prints only the message, the
// code, and the suggestion.
func plaintextProblem(problem *syncdomain.Problem) *syncdomain.Problem {
	located := *problem
	var context []string
	if problem.Resource != "" {
		context = append(context, problem.Resource)
	}
	if problem.File != "" {
		location := problem.File
		if problem.Line > 0 {
			location += fmt.Sprintf(":%d", problem.Line)
			if problem.Column > 0 {
				location += fmt.Sprintf(":%d", problem.Column)
			}
		}
		context = append(context, location)
	}
	if len(context) != 0 {
		located.Message = strings.Join(context, " ") + ": " + problem.Message
	}
	return &located
}

// plaintextMessage lists the leaf errors of a joined error, one per line,
// with the resource and the source location of each problem.
func plaintextMessage(err error) string {
	var lines []string
	for _, leaf := range leafErrors(err) {
		if problem, ok := syncdomain.ProblemFrom(leaf); ok {
			lines = append(lines, plaintextProblem(problem).Error())
			continue
		}
		lines = append(lines, leaf.Error())
	}
	return strings.Join(lines, "\n")
}

// leafErrors returns the errors of a tree that wrap nothing else. A plan
// error joins its problems, so a join of one problem has one leaf.
func leafErrors(err error) []error {
	if err == nil {
		return nil
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var leaves []error
		for _, child := range joined.Unwrap() {
			leaves = append(leaves, leafErrors(child)...)
		}
		return leaves
	}
	return []error{err}
}

// newWatchCmd creates the watch command of a scope. help is the help text of
// the target flags of the root sync of the scope.
func newWatchCmd(client resources.Client, scope syncdomain.Scope, help targetFlagHelp) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Synchronize when managed files change",
		Long: "Synchronize each time a managed file changes. " +
			"Watch applies each save without a question. " +
			"A change that deletes a local file asks first, and a conflict asks for a side. " +
			"Watch creates a resource from a file with upsert when the file is saved.",
		Example: fmt.Sprintf(`  # Watch files and apply each save
  ldcli sync %s watch

  # Watch without a terminal: apply every change and report unresolved conflicts
  ldcli sync %s watch --yes --no-input`, scope, scope),
		Args: validatedArgs(cobra.NoArgs),
		RunE: runCommand(client, scope, func(cmd *cobra.Command, _ []string) (syncprompt.CommandAction, error) {
			return syncprompt.SyncAction{Watch: true, Filter: targetFilter(cmd)}, nil
		}),
	}
	addTargetFlags(cmd, help)
	addApplyFlags(cmd, scope, false)
	return cmd
}

func newAddCmd(client resources.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add [project-key/config-key/variation-key...]",
		Short: "Add prompt variations from LaunchDarkly, or create a variation",
		Long: "Add prompt variations from LaunchDarkly, or create a variation. " +
			"Without --content, add starts syncing variations that exist in LaunchDarkly. " +
			"With --content, add creates the variation in an existing config. For an agent config, the content is the instructions. " +
			"For a completion config, the content is role blocks such as <system>...</system>, or plain text for one system message. " +
			"The project-key/config-key/variation-key form still works.",
		Example: `  # Choose variations interactively
  ldcli sync prompts add

  # Add variations by key without prompting
  ldcli sync prompts add --project production --config-key support --key default --key concise --no-input

  # Create an agent variation without prompting
  ldcli sync prompts add --project production --config-key support --key escalation \
    --model-config-key claude \
    --content "Hand the conversation to a person when the customer asks for one." \
    --yes --no-input`,
		Args: validatedArgs(cobra.MinimumNArgs(0)),
		RunE: runCommand(client, syncdomain.ScopePrompts, func(cmd *cobra.Command, args []string) (syncprompt.CommandAction, error) {
			variations, err := parseVariationSelectors(args)
			if err != nil {
				return nil, err
			}
			dryRun, _ := cmd.Flags().GetBool(dryRunFlag)
			return syncprompt.AddAction{Resources: variations, Filter: targetFilter(cmd), DryRun: dryRun, Create: createInput(cmd)}, nil
		}),
	}
	addTargetFlags(cmd, questionFlagHelp)
	cmd.Flags().String(contentFlag, "", "Prompt of a variation that add creates")
	cmd.Flags().String(modelConfigKeyFlag, "", "Model config of a variation that add creates")
	cmd.Flags().String(nameFlag, "", "Name of a variation that add creates. The default comes from the key.")
	cmd.Flags().Bool(dryRunFlag, false, "Preview local files without creating them")
	cmd.Flags().Bool(diffFlag, false, "Show full diffs and file content in the plan")
	cmd.Flags().Bool(yesFlag, false, "Create without confirmation")
	cmd.Flags().Bool(noInputFlag, false, "Fail instead of prompting for missing input")
	return cmd
}

func newAttachCmd(client resources.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "attach",
		Short: "Attach a tool or skill to a synced variation",
		Example: `  # Attach a tool
  ldcli sync prompts attach tool search --to production/support/default --yes

  # Attach a skill
  ldcli sync prompts attach skill summarize --to production/support/default --yes`,
	}
	cmd.AddCommand(
		newAttachKindCmd(client, syncdomain.AttachmentTool),
		newAttachKindCmd(client, syncdomain.AttachmentSkill),
	)
	return cmd
}

func newAttachKindCmd(client resources.Client, kind syncdomain.AttachmentKind) *cobra.Command {
	cmd := &cobra.Command{
		Use:   string(kind) + " [key]",
		Short: "Attach a " + string(kind) + " to a synced variation",
		Example: fmt.Sprintf(`  # Choose a %s and synced variation interactively
  ldcli sync prompts attach %s

  # Attach a %s by key to a synced variation
  ldcli sync prompts attach %s example-key \
    --to production/support/default \
    --yes --no-input`, kind, kind, kind, kind),
		Args: validatedArgs(cobra.MaximumNArgs(1)),
		RunE: runCommand(client, syncdomain.ScopePrompts, func(cmd *cobra.Command, args []string) (syncprompt.CommandAction, error) {
			target, err := optionalVariationFlag(cmd, toFlag)
			if err != nil {
				return nil, err
			}
			key := ""
			if len(args) == 1 {
				key = args[0]
			}
			return syncprompt.AttachAction{Kind: kind, Key: key, ProjectKey: targetFilter(cmd).Project, Target: target}, nil
		}),
	}
	addTargetFlags(cmd, targetFlagHelp{project: questionFlagHelp.project, projectDefault: true})
	cmd.Flags().String(toFlag, "", "Target variation (project-key/config-key/variation-key)")
	addApplyFlags(cmd, syncdomain.ScopePrompts, false)
	return cmd
}

func newDetachCmd(client resources.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "detach [project-key/config-key/variation-key...]",
		Short: "Stop syncing local prompt variations",
		Long: "Stop syncing local prompt variations. Detach deletes their local files and their sync.lock entries. " +
			"LaunchDarkly keeps them, unless you pass --archive. Detach lists the variations and asks before it deletes files. " +
			"Without a terminal, pass --yes. Tools and skills that the variation used keep syncing on their own.",
		Example: `  # Choose variations interactively
  ldcli sync prompts detach

  # Stop syncing one variation without prompting
  ldcli sync prompts detach --project production --config-key support --key default --yes --no-input

  # Stop syncing one variation and archive it in LaunchDarkly
  ldcli sync prompts detach --project production --config-key support --key default --archive --yes --no-input`,
		Args: validatedArgs(cobra.MinimumNArgs(0)),
		RunE: runCommand(client, syncdomain.ScopePrompts, func(cmd *cobra.Command, args []string) (syncprompt.CommandAction, error) {
			variations, err := parseVariationSelectors(args)
			if err != nil {
				return nil, err
			}
			archive, _ := cmd.Flags().GetBool(archiveFlag)
			return syncprompt.DetachAction{Resources: variations, Filter: targetFilter(cmd), Archive: archive}, nil
		}),
	}
	addTargetFlags(cmd, questionFlagHelp)
	cmd.Flags().Bool(archiveFlag, false, "Also archive the variations in LaunchDarkly")
	cmd.Flags().Bool(yesFlag, false, "Detach, and archive, without confirmation")
	cmd.Flags().Bool(noInputFlag, false, "Fail instead of prompting for missing input")
	return cmd
}

// addApplyFlags registers the flags of a command that applies a plan. Only
// the prompts scope has --resolve, which names variations.
func addApplyFlags(cmd *cobra.Command, scope syncdomain.Scope, dryRun bool) {
	if dryRun {
		cmd.Flags().Bool(dryRunFlag, false, "Preview synchronization changes without applying them")
	}
	cmd.Flags().Bool(diffFlag, false, "Show full diffs in the plan")
	cmd.Flags().String(conflictFlag, "", "Default conflict resolution: launchdarkly, local, or abort")
	if scope == syncdomain.ScopePrompts {
		cmd.Flags().StringArray(resolveFlag, nil, "Resolve one variation conflict (project-key/config-key/variation-key=choice)")
	}
	cmd.Flags().Bool(forceFlag, false, forceFlagHelp)
	cmd.Flags().Bool(yesFlag, false, "Apply changes without confirmation")
	cmd.Flags().Bool(noInputFlag, false, "Fail instead of prompting for missing input")
}

// staleCheckoutHelp explains the stale checkout check of a sync.
const staleCheckoutHelp = "A resource that the repository owns pushes only if LaunchDarkly has not changed it since the last sync of this working copy. " +
	"If LaunchDarkly has a newer version, for example from a sync on another branch, sync reports a conflict and writes nothing. " +
	"Pull the latest changes from Git and run sync again, or pass --force to replace the LaunchDarkly version."

// forceFlagHelp describes --force. --conflict and --resolve do not apply to
// a resource that the repository owns, because its side is always local.
const forceFlagHelp = "Push a resource that the repository owns, even if LaunchDarkly changed it after the last sync of this working copy. " +
	"The push replaces the LaunchDarkly version."

// targetFlagHelp is the help text of the target flags of one command. An
// empty text leaves out its flag.
type targetFlagHelp struct {
	project   string
	configKey string
	key       string
	// projectDefault is true when --project names a target, so that the
	// project configuration fills it. On a sync, --project is a filter, and
	// an empty value means the whole workspace, so the configuration must
	// not fill it.
	projectDefault bool
}

// projectDefaultHelp names the default of --project on a command that needs
// a target. Other ldcli commands take the project from the same setting.
const projectDefaultHelp = "The default is the project configuration: LD_PROJECT or ldcli config --set project. " +
	"An argument or --to that names a project wins over the default."

// projectDefaultAnnotation marks a --project flag that the project
// configuration fills. Only a command that uses the project as a target
// sets it.
const projectDefaultAnnotation = "ldcli_sync_project_default"

var (
	// filterFlagHelp describes target flags that limit a sync.
	filterFlagHelp = targetFlagHelp{
		project:   "Sync only this project",
		configKey: "Sync only this config. Needs --project.",
		key:       "Sync only this variation. Repeat for more variations. Needs --config-key.",
	}
	// questionFlagHelp describes target flags that answer the questions of a command.
	questionFlagHelp = targetFlagHelp{
		project:        "Project key. Skips the project question. " + projectDefaultHelp,
		configKey:      "Config key. Skips the config question. Needs --project.",
		key:            "Variation key. Repeat for more variations. Needs --config-key.",
		projectDefault: true,
	}
)

// attachmentFlagHelp describes the target flags of a tool or skill command.
// With filter, the flags limit a sync. Otherwise they answer questions.
func attachmentFlagHelp(kind syncdomain.AttachmentKind, filter bool) targetFlagHelp {
	if filter {
		return targetFlagHelp{
			project: filterFlagHelp.project,
			key:     fmt.Sprintf("Sync only this %s. Repeat for more %ss. Needs --project.", kind, kind),
		}
	}
	return targetFlagHelp{
		project:        questionFlagHelp.project,
		key:            fmt.Sprintf("%s key. Repeat for more %ss. Needs --project.", strings.ToUpper(string(kind[:1]))+string(kind[1:]), kind),
		projectDefault: true,
	}
}

// addTargetFlags registers --project, --config-key, and --key. On a command
// that needs a target, the project configuration fills --project, and the
// flag carries projectDefaultAnnotation so that validatedArgs keeps it.
func addTargetFlags(cmd *cobra.Command, help targetFlagHelp) {
	cmd.Flags().String(cliflags.ProjectFlag, "", help.project)
	if help.projectDefault {
		_ = cmd.Flags().SetAnnotation(cliflags.ProjectFlag, projectDefaultAnnotation, []string{"true"})
	}
	if help.configKey != "" {
		cmd.Flags().String(configKeyFlag, "", help.configKey)
	}
	if help.key != "" {
		cmd.Flags().StringArray(keyFlag, nil, help.key)
	}
}

// targetFilter reads the target flags of a command. A flag that the command
// does not have is empty.
func targetFilter(cmd *cobra.Command) syncdomain.Filter {
	project, _ := cmd.Flags().GetString(cliflags.ProjectFlag)
	configKey, _ := cmd.Flags().GetString(configKeyFlag)
	keys, _ := cmd.Flags().GetStringArray(keyFlag)
	return syncdomain.Filter{Project: project, ConfigKey: configKey, Keys: keys}
}

// validatedArgs checks the positional arguments and runs the shared ldcli
// validation. That validation also copies each LD_* environment variable and
// ldcli configuration value into the flag with the same name. Sync flags come
// only from the command line, so validatedArgs then resets each sync flag that
// the command line did not set. Two kinds of flag keep their environment and
// configuration values: global flags, such as --access-token, and --project
// on a command that uses it as a target, because the other ldcli commands
// take the project from the configuration too, and there the project only
// names the target. On a sync, --project is a filter: an empty value means
// the whole workspace, so a configured project would narrow the sync by
// accident, and validatedArgs resets it like the other sync flags.
func validatedArgs(validate cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := validate(cmd, args); err != nil {
			return err
		}
		syncFlags := cmd.LocalNonPersistentFlags()
		fromCommandLine := make(map[string]bool)
		syncFlags.VisitAll(func(flag *pflag.Flag) { fromCommandLine[flag.Name] = flag.Changed })
		if err := validators.Validate()(cmd, args); err != nil {
			return err
		}
		yields := configuredProjectYields(cmd, args, fromCommandLine)
		syncFlags.VisitAll(func(flag *pflag.Flag) {
			if !flag.Changed || fromCommandLine[flag.Name] {
				return
			}
			if flag.Annotations[projectDefaultAnnotation] != nil && !yields {
				return
			}
			resetFlag(flag)
		})
		return nil
	}
}

// configuredProjectYields reports whether the project configuration gives way
// to an argument that names a project itself: --to on a command that has it,
// or a positional project-key/config-key/variation-key selector. An explicit
// --project still clashes with them, as before.
func configuredProjectYields(cmd *cobra.Command, args []string, fromCommandLine map[string]bool) bool {
	if cmd.Flags().Lookup(toFlag) != nil {
		return fromCommandLine[toFlag]
	}
	// A link with --list names no target, so the configuration does not
	// fill --project. The flag must be true on the command line: a link with
	// --list=false links as usual.
	if list, _ := cmd.Flags().GetBool(listFlag); list && fromCommandLine[listFlag] {
		return true
	}
	return len(args) != 0
}

// resetFlag gives a flag its default value and marks it as not set.
func resetFlag(flag *pflag.Flag) {
	if values, ok := flag.Value.(pflag.SliceValue); ok {
		_ = values.Replace(nil)
	} else {
		_ = flag.Value.Set(flag.DefValue)
	}
	flag.Changed = false
}

func parseVariationSelectors(values []string) ([]syncdomain.ResourceID, error) {
	variations := make([]syncdomain.ResourceID, 0, len(values))
	for _, value := range values {
		variation, err := syncdomain.ParseVariationSelector(value)
		if err != nil {
			return nil, err
		}
		variations = append(variations, variation)
	}
	return variations, nil
}

func optionalVariationFlag(cmd *cobra.Command, name string) (*syncdomain.ResourceID, error) {
	value, _ := cmd.Flags().GetString(name)
	if value == "" {
		return nil, nil
	}
	variation, err := syncdomain.ParseVariationSelector(value)
	if err != nil {
		return nil, err
	}
	return &variation, nil
}

func conflictPolicy(cmd *cobra.Command) (syncprompt.ConflictPolicy, error) {
	var policy syncprompt.ConflictPolicy
	if cmd.Flags().Lookup(conflictFlag) == nil {
		return policy, nil
	}
	defaultValue, _ := cmd.Flags().GetString(conflictFlag)
	if defaultValue != "" {
		resolution, err := syncprompt.ParseConflictResolution(defaultValue)
		if err != nil {
			return policy, err
		}
		policy.Default = resolution
	}

	values, _ := cmd.Flags().GetStringArray(resolveFlag)
	if len(values) == 0 {
		return policy, nil
	}
	policy.Overrides = make(map[syncdomain.ResourceID]syncprompt.ConflictResolution, len(values))
	for _, value := range values {
		selector, choice, ok := strings.Cut(value, "=")
		if !ok {
			return policy, fmt.Errorf(
				"invalid --resolve %q; expected project-key/config-key/variation-key=choice",
				value,
			)
		}
		variation, err := syncdomain.ParseVariationSelector(selector)
		if err != nil {
			return policy, err
		}
		if _, duplicate := policy.Overrides[variation]; duplicate {
			return policy, fmt.Errorf("conflict resolution for %q was provided more than once", selector)
		}
		resolution, err := syncprompt.ParseConflictResolution(choice)
		if err != nil {
			return policy, err
		}
		policy.Overrides[variation] = resolution
	}
	return policy, nil
}
