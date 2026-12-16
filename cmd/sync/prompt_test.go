package sync

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	lderrors "github.com/launchdarkly/ldcli/internal/errors"
	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncprompt "github.com/launchdarkly/ldcli/internal/sync/prompt"
)

func TestPromptCommandUsesActionSubcommands(t *testing.T) {
	command := NewPromptCmd(nil)

	assert.Equal(t, "prompts", command.Use)
	for _, name := range []string{"watch", "add", "attach", "detach", "link"} {
		child, _, err := command.Find([]string{name})
		require.NoError(t, err)
		assert.Equal(t, name, child.Name())
	}
	for _, name := range []string{"add", "attach-tool", "attach-skill", "detach", "link", "watch"} {
		assert.Nil(t, command.Flags().Lookup(name), "legacy --%s should not exist", name)
	}
	add, _, err := command.Find([]string{"add"})
	require.NoError(t, err)
	assert.Equal(t, "add [project-key/config-key/variation-key...]", add.Use)
	link, _, err := command.Find([]string{"link"})
	require.NoError(t, err)
	assert.Nil(t, link.Flags().Lookup(toFlag))
	assert.NotNil(t, link.Flags().Lookup(upsertFlag))
	assert.NotNil(t, link.Flags().Lookup(modelConfigKeyFlag), "a link with --upsert can name the model config of the new variation")
	assert.NotNil(t, link.Flags().Lookup(modeFlag))
	toolLink := newLinkCmd(nil, syncdomain.KindTool)
	assert.NotNil(t, toolLink.Flags().Lookup(upsertFlag))
	assert.Nil(t, toolLink.Flags().Lookup(modelConfigKeyFlag), "a tool has no model config")
	assert.Nil(t, toolLink.Flags().Lookup(modeFlag))
}

// The link help of a variation explains --select and --map: what each one
// does, which formats need them, and an example for a code constant.
func TestVariationLinkHelpExplainsSelectAndMap(t *testing.T) {
	command := newLinkCmd(nil, syncdomain.KindVariation)

	assert.Contains(t, command.Long, "--select picks one value in the file")
	assert.Contains(t, command.Long, "--map names the part of the selected value that becomes each field")
	assert.Contains(t, command.Long, "\n  Python, TypeScript, JavaScript: pass --select. "+
		"Pass --map too, unless the value is a string. For a string, --map is prompt=$.\n")
	assert.Contains(t, command.Long, "\n  JSON, YAML, TOML: --select is $ by default. Pass --map.\n")
	assert.Contains(t, command.Long, "\n  Markdown: --select is $ and --map is prompt=body by default.\n")
	assert.Contains(t, command.Long, "If a Python, TypeScript, or JavaScript file has no --select, the error lists the paths in the file.")
	assert.NotContains(t, command.Long, "--format")
	assert.Contains(t, command.Example, `--select 'constants[id="BASE_PROMPT"]'`)
	assert.NotContains(t, command.Example, `--map 'prompt=$'`, "a string constant needs no --map")
	assert.Contains(t, command.Flags().Lookup(selectFlag).Usage, "not a field=path mapping")
}

// The link help of a skill names the SKILL.md file, the only file that gets
// the agent-skill format.
func TestSkillLinkHelpNamesTheSkillFile(t *testing.T) {
	command := newLinkCmd(nil, syncdomain.KindSkill)

	assert.Contains(t, command.Long, "\n  SKILL.md: --select is $, and --map takes the description and the body of the file.\n")
	assert.Contains(t, command.Long, "\n  Python, TypeScript, JavaScript: pass --select. "+
		"Pass --map too, unless the value is a string. For a string, --map is markdown=$.\n")
	assert.Contains(t, command.Long, "\n  Other files: --select is $ by default. Pass --map.")
	assert.NotContains(t, command.Long, "agent-skill files")
}

func TestSourceLinkFlagsBuildTargetAndMappings(t *testing.T) {
	command := newLinkCmd(nil, syncdomain.KindVariation)
	require.NoError(t, command.ParseFlags([]string{
		"--file", "agents.py",
		"--select", `agents[id="support"]`,
		"--map", "prompt=instructions",
		"--project", "production",
		"--config-key", "support",
		"--key", "default",
	}))

	id, err := sourceLinkID(command, syncdomain.KindVariation)
	require.NoError(t, err)
	assert.Equal(t, syncdomain.VariationID("production", "support", "default"), id)
	mappings, err := parseFieldMappings(mustStringArray(command, mapFlag))
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"prompt": "instructions"}, mappings)
}

func TestSourceLinkFlagsCarryTheUpsertIntent(t *testing.T) {
	command := newLinkCmd(nil, syncdomain.KindVariation)
	require.NoError(t, command.ParseFlags([]string{
		"--file", "agents.py", "--select", `agents[id="support"]`,
		"--project", "production", "--config-key", "support", "--key", "default",
		"--upsert", "--model-config-key", "gpt-5", "--mode", "completion",
	}))

	upsert, err := command.Flags().GetBool(upsertFlag)
	require.NoError(t, err)
	assert.True(t, upsert)
	assert.Equal(t, "gpt-5", mustString(command, modelConfigKeyFlag))
	assert.Equal(t, "completion", mustString(command, modeFlag))
}

func TestSyncProblemRendersStableFields(t *testing.T) {
	problem := syncdomain.NewProblem(
		syncdomain.ErrorPathNotFound,
		"mapped field was not found",
		"Update the map path.",
	).WithResource(syncdomain.VariationID("project", "config", "default")).
		WithFile("agents.py", 4, 12)

	jsonError := syncCommandOutputError(problem, "json")
	require.JSONEq(t, `{
		"code": "path_not_found",
		"message": "mapped field was not found",
		"resource": "variation project/config/default",
		"file": "agents.py",
		"line": 4,
		"column": 12,
		"suggestion": "Update the map path."
	}`, jsonError.Error())

	plainError := syncCommandOutputError(problem, "plaintext")
	assert.Contains(t, plainError.Error(),
		"variation project/config/default agents.py:4:12: mapped field was not found (code: path_not_found)",
		"plaintext names the resource and the source location")
	assert.Contains(t, plainError.Error(), "Suggestion: Update the map path.")

	bare := syncCommandOutputError(syncdomain.NewProblem(syncdomain.ErrorPathNotFound, "mapped field was not found", ""), "plaintext")
	assert.Contains(t, bare.Error(), "mapped field was not found (code: path_not_found)")
	assert.NotContains(t, bare.Error(), ": mapped field")
}

func TestSyncJoinedErrorKeepsEveryProblem(t *testing.T) {
	problem := syncdomain.NewProblem(syncdomain.ErrorPathNotFound, "mapped field was not found", "Update the map path.")
	joined := errors.Join(
		errors.New("cannot sync conflicted resource variation project/config/other"),
		fmt.Errorf("cannot sync variation project/config/default: %w", problem),
	)

	jsonError := syncCommandOutputError(joined, "json")

	var report struct {
		Code     string                `json:"code"`
		Message  string                `json:"message"`
		Problems []*syncdomain.Problem `json:"problems"`
	}
	require.NoError(t, json.Unmarshal([]byte(jsonError.Error()), &report))
	assert.Equal(t, "multiple_problems", report.Code)
	assert.Contains(t, report.Message, "conflicted resource variation project/config/other")
	assert.Contains(t, report.Message, "mapped field was not found")
	require.Len(t, report.Problems, 1)
	assert.Equal(t, syncdomain.ErrorPathNotFound, report.Problems[0].Code)

	single := syncCommandOutputError(fmt.Errorf("cannot sync: %w", problem), "json")
	assert.JSONEq(t, `{"code":"path_not_found","message":"mapped field was not found","suggestion":"Update the map path."}`, single.Error())

	// A plan joins its problems, so a join of one problem keeps its code.
	joinedSingle := syncCommandOutputError(errors.Join(fmt.Errorf("cannot sync variation x: %w", problem)), "json")
	assert.JSONEq(t, `{"code":"path_not_found","message":"mapped field was not found","suggestion":"Update the map path."}`, joinedSingle.Error())
}

func TestLinkValidatesTheTargetFlags(t *testing.T) {
	command := NewSyncCmd(nil, nil)
	link, _, err := command.Find([]string{"prompts", "link"})
	require.NoError(t, err)
	require.NoError(t, link.Flags().Set("project", "p"))
	require.NoError(t, link.Flags().Set("config-key", "c"))
	require.NoError(t, link.Flags().Set("key", ".."))

	_, err = sourceLinkID(link, syncdomain.KindVariation)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "--key")
}

func TestLinkMapFlagNamesTheStringDefault(t *testing.T) {
	command := NewSyncCmd(nil, nil)
	usage := map[string]string{
		"prompts": "Field and its path in the selected value, in field=path form, for example prompt=instructions. " +
			"Repeat for more fields. Optional for a Markdown file, " +
			"or for a Python, TypeScript, or JavaScript select that picks a string.",
		"tools": "Field and its path in the selected value, in field=path form, for example description=instructions. " +
			"Repeat for more fields. Optional for a Python, TypeScript, or JavaScript select that picks a string.",
		"skills": "Field and its path in the selected value, in field=path form, for example description=instructions. " +
			"Repeat for more fields. Optional for a SKILL.md file, " +
			"or for a Python, TypeScript, or JavaScript select that picks a string.",
	}
	for name, want := range usage {
		link, _, err := command.Find([]string{name, "link"})
		require.NoError(t, err)
		assert.Equal(t, want, link.Flags().Lookup("map").Usage, "%s link", name)
	}
}

func TestSyncCommandIncludesExamples(t *testing.T) {
	command := NewSyncCmd(nil, nil)

	assert.Contains(t, command.Example, "ldcli sync all\n")
	assert.Contains(t, command.Example, "ldcli sync all --dry-run")
	assert.Contains(t, command.Example, "ldcli sync tools")
	for _, name := range []string{"all", "prompts", "tools", "skills"} {
		child, _, err := command.Find([]string{name})
		require.NoError(t, err)
		assert.Equal(t, name, child.Name())
	}
}

func TestPromptCommandHelpIncludesExamples(t *testing.T) {
	command := NewPromptCmd(nil)
	tests := map[string][]string{
		"prompts":      {},
		"watch":        {"watch"},
		"add":          {"add"},
		"attach":       {"attach"},
		"attach tool":  {"attach", "tool"},
		"attach skill": {"attach", "skill"},
		"detach":       {"detach"},
		"link":         {"link"},
	}

	for name, path := range tests {
		t.Run(name, func(t *testing.T) {
			target := command
			if len(path) != 0 {
				var err error
				target, _, err = command.Find(path)
				require.NoError(t, err)
			}

			assert.Contains(t, target.Example, "ldcli sync prompts")
		})
	}
}

// A model config key has a provider prefix. The example shows one, because
// users copy the example.
func TestLinkExampleUsesAModelConfigKey(t *testing.T) {
	link, _, err := NewPromptCmd(nil).Find([]string{"link"})
	require.NoError(t, err)

	assert.Contains(t, link.Example, "--model-config-key OpenAI.gpt-5 ")
}

func TestPromptCommandsRegisterDiffFlag(t *testing.T) {
	command := NewPromptCmd(nil)
	tests := map[string]struct {
		path []string
		help string
	}{
		"prompts": {help: "Show full diffs in the plan"},
		"watch":   {path: []string{"watch"}, help: "Show full diffs in the plan"},
		"add":     {path: []string{"add"}, help: "Show full diffs and file content in the plan"},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			target := command
			if len(test.path) != 0 {
				var err error
				target, _, err = command.Find(test.path)
				require.NoError(t, err)
			}

			flag := target.Flags().Lookup(diffFlag)
			require.NotNil(t, flag)
			assert.Equal(t, test.help, flag.Usage)
		})
	}
}

func TestPromptCommandsRegisterTargetFlags(t *testing.T) {
	command := NewPromptCmd(nil)
	tests := map[string]struct {
		path []string
		help targetFlagHelp
	}{
		"prompts":     {help: filterFlagHelp},
		"watch":       {path: []string{"watch"}, help: filterFlagHelp},
		"add":         {path: []string{"add"}, help: questionFlagHelp},
		"detach":      {path: []string{"detach"}, help: questionFlagHelp},
		"attach tool": {path: []string{"attach", "tool"}, help: targetFlagHelp{project: questionFlagHelp.project, projectDefault: true}},
		"link":        {path: []string{"link"}, help: linkFlagHelp(syncdomain.KindVariation)},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			target := command
			if len(test.path) != 0 {
				var err error
				target, _, err = command.Find(test.path)
				require.NoError(t, err)
			}

			usage := func(name string) string {
				if flag := target.Flags().Lookup(name); flag != nil {
					return flag.Usage
				}
				return ""
			}
			project := target.Flags().Lookup(cliflags.ProjectFlag)
			assert.Equal(t, test.help, targetFlagHelp{
				project: usage(cliflags.ProjectFlag), configKey: usage(configKeyFlag), key: usage(keyFlag),
				projectDefault: project != nil && project.Annotations[projectDefaultAnnotation] != nil,
			})
			assert.NotContains(t, target.Example, "production/support/default --", "examples use target flags")
		})
	}
}

// Sync flags come only from the command line. The shared ldcli validation
// copies environment variables and configuration values into every flag, so
// validatedArgs must undo that for the sync flags. The project is the
// exception: it keeps the project configuration, as other commands do.
func TestValidatedArgsKeepsSyncFlagsFromTheCommandLineOnly(t *testing.T) {
	t.Cleanup(viper.Reset)
	viper.Reset()
	viper.SetEnvPrefix("LD")
	viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	viper.AutomaticEnv()
	viper.SetConfigType("yaml")
	require.NoError(t, viper.ReadConfig(strings.NewReader("project: from-config\nyes: true\noutput: json\n")))
	t.Setenv("LD_BASE_URI", "https://example.test")
	t.Setenv("LD_CONFLICT", "bogus")
	t.Setenv("LD_KEY", "from-environment")
	t.Setenv("LD_NO_INPUT", "true")
	t.Setenv("LD_RESOLVE", "demo/support/default=local")

	command := NewPromptCmd(nil)
	require.NoError(t, command.ParseFlags([]string{"--dry-run", "--config-key", "support"}))
	require.NoError(t, command.Args(command, nil))

	for name, want := range map[string]string{
		cliflags.ProjectFlag: "", yesFlag: "false", conflictFlag: "", keyFlag: "[]", noInputFlag: "false",
		resolveFlag: "[]", dryRunFlag: "true", configKeyFlag: "support",
	} {
		flag := command.Flags().Lookup(name)
		assert.Equal(t, want, flag.Value.String(), name)
		assert.Equal(t, want != flag.DefValue, flag.Changed, name)
	}
	assert.Equal(t, "https://example.test", viper.GetString(cliflags.BaseURIFlag), "global flags keep environment values")
}

// The project configuration gives way to an argument that names a project
// itself. An explicit --project stays, and the command then rejects the clash.
func TestValidatedArgsDropsTheConfiguredProjectForASelectorOrTarget(t *testing.T) {
	tests := map[string]struct {
		path  []string
		flags []string
		args  []string
		want  string
	}{
		"add with a selector":               {path: []string{"add"}, args: []string{"demo/support/default"}, want: ""},
		"add with a selector and --project": {path: []string{"add"}, flags: []string{"--project", "from-flag"}, args: []string{"demo/support/default"}, want: "from-flag"},
		"add without a selector":            {path: []string{"add"}, want: "from-environment"},
		"detach with a selector":            {path: []string{"detach"}, args: []string{"demo/support/default"}, want: ""},
		"attach with --to":                  {path: []string{"attach", "tool"}, flags: []string{"--to", "demo/support/default"}, args: []string{"search"}, want: ""},
		"attach without --to":               {path: []string{"attach", "tool"}, args: []string{"search"}, want: "from-environment"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(viper.Reset)
			viper.Reset()
			viper.SetEnvPrefix("LD")
			viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
			viper.AutomaticEnv()
			t.Setenv("LD_BASE_URI", "https://example.test")
			t.Setenv("LD_OUTPUT", "json")
			t.Setenv("LD_PROJECT", "from-environment")

			command, _, err := NewPromptCmd(nil).Find(test.path)
			require.NoError(t, err)
			require.NoError(t, command.ParseFlags(test.flags))
			require.NoError(t, command.Args(command, test.args))

			assert.Equal(t, test.want, targetFilter(command).Project)
		})
	}
}

// The project configuration fills --project only on a command that uses the
// project as a target. On a sync, --project is a filter, and an empty value
// means the whole workspace.
func TestValidatedArgsKeepsTheConfiguredProjectOnlyOnTargetCommands(t *testing.T) {
	tests := map[string]struct {
		path  []string
		flags []string
		want  string
	}{
		"prompts":      {path: nil, want: ""},
		"watch":        {path: []string{"watch"}, want: ""},
		"add":          {path: []string{"add"}, want: "from-environment"},
		"link":         {path: []string{"link"}, flags: []string{"--file", "prompt.md"}, want: "from-environment"},
		"detach":       {path: []string{"detach"}, want: "from-environment"},
		"attach tool":  {path: []string{"attach", "tool"}, want: "from-environment"},
		"attach skill": {path: []string{"attach", "skill"}, want: "from-environment"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(viper.Reset)
			viper.Reset()
			viper.SetEnvPrefix("LD")
			viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
			viper.AutomaticEnv()
			t.Setenv("LD_BASE_URI", "https://example.test")
			t.Setenv("LD_OUTPUT", "json")
			t.Setenv("LD_PROJECT", "from-environment")

			command, _, err := NewPromptCmd(nil).Find(test.path)
			require.NoError(t, err)
			require.NoError(t, command.ParseFlags(test.flags))
			require.NoError(t, command.Args(command, nil))

			assert.Equal(t, test.want, targetFilter(command).Project)
		})
	}
}

// --project on the command line wins over the project configuration.
func TestValidatedArgsPrefersTheProjectFlagToTheConfiguration(t *testing.T) {
	t.Cleanup(viper.Reset)
	viper.Reset()
	viper.SetEnvPrefix("LD")
	viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	viper.AutomaticEnv()
	t.Setenv("LD_BASE_URI", "https://example.test")
	t.Setenv("LD_OUTPUT", "json")
	t.Setenv("LD_PROJECT", "from-environment")

	command := NewPromptCmd(nil)
	require.NoError(t, command.ParseFlags([]string{"--project", "from-flag"}))
	require.NoError(t, command.Args(command, nil))

	assert.Equal(t, "from-flag", targetFilter(command).Project)
}

func TestAttachSubcommandsAcceptOptionalKeyAndTarget(t *testing.T) {
	command := NewPromptCmd(nil)
	tool, _, err := command.Find([]string{"attach", "tool"})
	require.NoError(t, err)
	require.NoError(t, tool.ParseFlags([]string{"--to", "project/config/variation"}))

	target, err := optionalVariationFlag(tool, toFlag)
	require.NoError(t, err)
	require.NotNil(t, target)
	assert.Equal(t, syncdomain.ResourceID{
		Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/variation",
	}, *target)
}

func TestParseVariationSelectorsRejectsAmbiguousValues(t *testing.T) {
	for _, selector := range []string{
		"project/config",
		"project/../variation",
		"project/con\\fig/variation",
		"project/config/vari\x00ation",
	} {
		_, err := parseVariationSelectors([]string{selector})
		require.ErrorContains(t, err, "expected project-key/config-key/variation-key")
	}

	variations, err := parseVariationSelectors([]string{"project/config/first", "project/config/second"})
	require.NoError(t, err)
	require.Len(t, variations, 2)
}

func TestConflictPolicyParsesDefaultAndOverrides(t *testing.T) {
	command := NewPromptCmd(nil)
	require.NoError(t, command.ParseFlags([]string{
		"--conflict=launchdarkly",
		"--resolve=project/config/variation=local",
	}))

	policy, err := conflictPolicy(command)

	require.NoError(t, err)
	assert.Equal(t, syncprompt.ConflictUseLaunchDarkly, policy.Default)
	assert.Equal(t, syncprompt.ConflictUseLocal, policy.Overrides[syncdomain.ResourceID{
		Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/variation",
	}])
}

func TestSyncJoinedPlaintextNamesEachLocation(t *testing.T) {
	problem := syncdomain.NewProblem(syncdomain.ErrorPathNotFound, "mapped field was not found", "Update the map path.").
		WithResource(syncdomain.VariationID("project", "config", "default")).
		WithFile("agents.py", 4, 12)
	joined := errors.Join(
		errors.New("cannot sync conflicted resource variation project/config/other"),
		fmt.Errorf("cannot sync variation project/config/default: %w", problem),
	)

	plainError := syncCommandOutputError(joined, "plaintext")

	assert.Contains(t, plainError.Error(), "cannot sync conflicted resource variation project/config/other")
	assert.Contains(t, plainError.Error(),
		"variation project/config/default agents.py:4:12: mapped field was not found. Update the map path.")
	assert.Contains(t, plainError.Error(), "(code: multiple_problems)")

	jsonError := syncCommandOutputError(joined, "json")
	var report struct {
		Message  string                `json:"message"`
		Problems []*syncdomain.Problem `json:"problems"`
	}
	require.NoError(t, json.Unmarshal([]byte(jsonError.Error()), &report))
	assert.NotContains(t, report.Message, "agents.py:4:12", "JSON keeps the location in its own fields")
	require.Len(t, report.Problems, 1)
	assert.Equal(t, 4, report.Problems[0].Line)
}

// Link takes the format from the file extension, so it has no --format flag.
func TestLinkHasNoFormatFlag(t *testing.T) {
	for _, kind := range []syncdomain.Kind{syncdomain.KindVariation, syncdomain.KindTool, syncdomain.KindSkill} {
		command := newLinkCmd(nil, kind)
		assert.Nil(t, command.Flags().Lookup("format"), "%s link has no --format", kind)
		assert.NotContains(t, command.Example, "--format", "%s link examples", kind)
	}
}

// A failure that holds a LaunchDarkly API response and no problem shows the
// code, the message, and the suggestion of the response, with the resource
// in front, instead of "unknown error occurred".
func TestSyncCommandOutputErrorReportsTheAPIResponse(t *testing.T) {
	response := lderrors.NewError(`{"code":"invalid_request","message":"create tool \"cancel\": /properties/schema/type got null, want object.","statusCode":400}`)
	err := errors.Join(fmt.Errorf("tool production/cancel: %w", response))

	plaintext := syncCommandOutputError(err, "plaintext")
	assert.Equal(t, `tool production/cancel: create tool "cancel": /properties/schema/type got null, want object. (code: invalid_request)`, plaintext.Error())

	asJSON := syncCommandOutputError(err, "json")
	assert.JSONEq(t, `{"code":"invalid_request","message":"tool production/cancel: create tool \"cancel\": /properties/schema/type got null, want object."}`, asJSON.Error())

	plain := syncCommandOutputError(errors.New("plain failure"), "plaintext")
	assert.Equal(t, "plain failure", plain.Error())
}

// A joined failure that mixes an API response and a plain error reports
// both, in order, so that no failure is hidden.
func TestSyncCommandOutputErrorKeepsEveryLeafOfAJoinedError(t *testing.T) {
	response := lderrors.NewError(`{"code":"invalid_request","message":"create tool \"cancel\": /properties/schema/type got null, want object.","statusCode":400}`)
	err := errors.Join(
		errors.New("write .launchdarkly/tools.yaml: disk full"),
		fmt.Errorf("tool production/cancel: %w", response),
	)

	plaintext := syncCommandOutputError(err, "plaintext")
	assert.Equal(t, `write .launchdarkly/tools.yaml: disk full; tool production/cancel: create tool "cancel": /properties/schema/type got null, want object. (code: invalid_request)`, plaintext.Error())

	asJSON := syncCommandOutputError(err, "json")
	assert.JSONEq(t, `{"code":"invalid_request","message":"write .launchdarkly/tools.yaml: disk full; tool production/cancel: create tool \"cancel\": /properties/schema/type got null, want object."}`, asJSON.Error())
}

// --list takes only --file. A selection flag or a target flag with it is an
// error, and the action names the kind and the file.
func TestLinkListTakesOnlyTheFile(t *testing.T) {
	command := newLinkCmd(nil, syncdomain.KindTool)
	require.NoError(t, command.ParseFlags([]string{"--file", "tools.py", "--list"}))
	action, err := linkListAction(command, syncdomain.KindTool)
	require.NoError(t, err)
	assert.Equal(t, syncprompt.ListAction{Kind: syncdomain.KindTool, File: "tools.py"}, action)

	for _, flags := range [][]string{
		{"--select", `tools[id="lookup_order"]`},
		{"--map", "description=description"},
		{"--upsert"},
		{"--dry-run"},
		{"--project", "production"},
		{"--key", "lookup_order"},
	} {
		command := newLinkCmd(nil, syncdomain.KindTool)
		require.NoError(t, command.ParseFlags(append([]string{"--file", "tools.py", "--list"}, flags...)))
		_, err := linkListAction(command, syncdomain.KindTool)
		require.Error(t, err, flags)
		assert.Contains(t, err.Error(), "--list does not take "+flags[0]+".", flags)
	}
}

// A link with --list names no target, so the project configuration does not
// fill --project, and the list does not see it as a target flag.
func TestLinkListIgnoresTheConfiguredProject(t *testing.T) {
	t.Cleanup(viper.Reset)
	viper.Reset()
	viper.SetEnvPrefix("LD")
	viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	viper.AutomaticEnv()
	viper.SetConfigType("yaml")
	require.NoError(t, viper.ReadConfig(strings.NewReader("project: from-config\noutput: json\n")))
	t.Setenv("LD_BASE_URI", "https://example.test")

	link, _, err := NewSyncCmd(nil, nil).Find([]string{"prompts", "link"})
	require.NoError(t, err)
	require.NoError(t, link.ParseFlags([]string{"--file", "agents.py", "--list"}))
	require.NoError(t, link.Args(link, nil))
	assert.False(t, link.Flags().Lookup("project").Changed, "the list does not take the configured project")
	_, err = linkListAction(link, syncdomain.KindVariation)
	require.NoError(t, err)

	link, _, err = NewSyncCmd(nil, nil).Find([]string{"prompts", "link"})
	require.NoError(t, err)
	require.NoError(t, link.ParseFlags([]string{"--file", "agents.py"}))
	require.NoError(t, link.Args(link, nil))
	assert.Equal(t, "from-config", mustString(link, "project"), "a link without --list takes the configured project")

	link, _, err = NewSyncCmd(nil, nil).Find([]string{"prompts", "link"})
	require.NoError(t, err)
	require.NoError(t, link.ParseFlags([]string{"--file", "agents.py", "--list=false"}))
	require.NoError(t, link.Args(link, nil))
	assert.Equal(t, "from-config", mustString(link, "project"), "a link with --list=false takes the configured project")
}
