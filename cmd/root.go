//go:generate go run resources/gen_resources.go

package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"

	cmdAnalytics "github.com/launchdarkly/ldcli/cmd/analytics"
	awsdevopsagentcmd "github.com/launchdarkly/ldcli/cmd/aws_devops_agent"
	claimcmd "github.com/launchdarkly/ldcli/cmd/claim"
	"github.com/launchdarkly/ldcli/cmd/cliflags"
	configcmd "github.com/launchdarkly/ldcli/cmd/config"
	devcmd "github.com/launchdarkly/ldcli/cmd/dev_server"
	flagscmd "github.com/launchdarkly/ldcli/cmd/flags"
	logincmd "github.com/launchdarkly/ldcli/cmd/login"
	memberscmd "github.com/launchdarkly/ldcli/cmd/members"
	observabilitycmd "github.com/launchdarkly/ldcli/cmd/observability"
	resourcecmd "github.com/launchdarkly/ldcli/cmd/resources"
	sdkactivecmd "github.com/launchdarkly/ldcli/cmd/sdk_active"
	setupcmd "github.com/launchdarkly/ldcli/cmd/setup"
	signupcmd "github.com/launchdarkly/ldcli/cmd/signup"
	sourcemapscmd "github.com/launchdarkly/ldcli/cmd/sourcemaps"
	symbolscmd "github.com/launchdarkly/ldcli/cmd/symbols"
	synccmd "github.com/launchdarkly/ldcli/cmd/sync"
	whoamicmd "github.com/launchdarkly/ldcli/cmd/whoami"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/config"
	"github.com/launchdarkly/ldcli/internal/dev_server"
	"github.com/launchdarkly/ldcli/internal/environments"
	errs "github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/flags"
	"github.com/launchdarkly/ldcli/internal/members"
	"github.com/launchdarkly/ldcli/internal/observability"
	"github.com/launchdarkly/ldcli/internal/pendingaccount"
	"github.com/launchdarkly/ldcli/internal/projects"
	"github.com/launchdarkly/ldcli/internal/resources"
	"github.com/launchdarkly/ldcli/internal/setup"
	"github.com/launchdarkly/ldcli/internal/signup"
	"github.com/launchdarkly/ldcli/internal/update"
)

type APIClients struct {
	DevClient          dev_server.Client
	EnvironmentsClient environments.Client
	FlagsClient        flags.Client
	MembersClient      members.Client
	// ObservabilityClient is optional. If it is nil, the observability commands use
	// an HTTP client.
	ObservabilityClient observability.Client
	ProjectsClient      projects.Client
	ResourcesClient     resources.Client
	Detector            setup.Detector
	Installer           setup.Installer
	// SignupClient is optional. If it is nil, the signup command uses ResourcesClient.
	SignupClient signup.Client
}

type Command interface {
	Cmd() *cobra.Command
	HelpCalled() bool
}

type RootCmd struct {
	Commands   []Command
	cmd        *cobra.Command
	helpCalled bool
	// isTerminal and stderrIsTerminal tell if stdout and stderr are
	// terminals. The pending-account reminder needs both.
	isTerminal       func() bool
	stderrIsTerminal func() bool
	// stdinIsTerminal tells if stdin is a terminal. The logged-out hint for agents needs it.
	stdinIsTerminal func() bool
}

func (cmd RootCmd) Cmd() *cobra.Command {
	return cmd.cmd
}

func (cmd RootCmd) HelpCalled() bool {
	for _, c := range cmd.Commands {
		if c.HelpCalled() {
			return true
		}
	}

	return cmd.helpCalled
}

func (cmd RootCmd) Execute() error {
	executed, err := cmd.cmd.ExecuteC()
	if executed != nil && isClaimedError(err) {
		// The server revoked the pending token, because somebody claimed the
		// account. The record and the reminder do not apply now.
		pendingaccount.ClearFor(tokenAfterCommand(executed))
		return err
	}
	cmd.remindToClaim(executed)

	return cmd.addLoggedOutHint(executed, err)
}

// SetStderrIsTerminal replaces the check that tells if stderr is a terminal. Tests use it.
func (cmd *RootCmd) SetStderrIsTerminal(fn func() bool) {
	cmd.stderrIsTerminal = fn
}

// SetStdinIsTerminal replaces the check that tells if stdin is a terminal. Tests use it.
func (cmd *RootCmd) SetStdinIsTerminal(fn func() bool) {
	cmd.stdinIsTerminal = fn
}

// isClaimedError tells if err is the 401 pending_account_claimed of the
// server, in any output format.
func isClaimedError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()

	return strings.Contains(msg, errs.CodePendingAccountClaimed) || strings.Contains(msg, errs.PendingAccountClaimedMessage)
}

// LoggedOutHint is the next step for an agent that runs a command with no access token.
const LoggedOutHint = "Not logged in. Run `ldcli signup` to create a pending account an agent can use, or `ldcli login`."

// addLoggedOutHint adds LoggedOutHint to an error that comes from a missing
// access token, if stdin or stdout is not a terminal. Then an agent or a CI
// job learns that it can create a pending account. A person at a terminal
// gets the error as before.
func (cmd RootCmd) addLoggedOutHint(executed *cobra.Command, err error) error {
	if err == nil || executed == nil || !isNoTokenError(err) {
		return err
	}
	stdinTTY := cmd.stdinIsTerminal != nil && cmd.stdinIsTerminal()
	stdoutTTY := cmd.isTerminal != nil && cmd.isTerminal()
	if stdinTTY && stdoutTTY {
		return err
	}

	message := strings.TrimSpace(err.Error())
	var out string
	if cliflags.GetOutputKind(executed) == "json" {
		body := map[string]interface{}{}
		if json.Unmarshal([]byte(message), &body) != nil || body["message"] == nil {
			body = map[string]interface{}{"code": "no_access_token", "message": message}
		}
		body["suggestion"] = LoggedOutHint
		data, _ := json.Marshal(body)
		out = string(data)
	} else {
		out = message + "\n" + LoggedOutHint
	}

	if errors.Is(err, errs.Error{}) {
		return errs.NewError(out)
	}
	return errors.New(out)
}

// isNoTokenError tells if err comes from a missing access token.
func isNoTokenError(err error) bool {
	msg := err.Error()

	return strings.Contains(msg, `required flag(s) "`+cliflags.AccessTokenFlag+`" not set`) ||
		strings.Contains(msg, "no access token configured")
}

// noClaimReminder are the commands that do not show the reminder to claim a
// pending account. signup and claim show their own text. The others make
// shell completion scripts.
var noClaimReminder = map[string]bool{
	"signup":                        true,
	"claim":                         true,
	"login":                         true,
	"completion":                    true,
	cobra.ShellCompRequestCmd:       true,
	cobra.ShellCompNoDescRequestCmd: true,
}

// remindToClaim shows one line on stderr if the access token is the token of
// a pending account. It shows the line only at a terminal and never for JSON output.
func (cmd RootCmd) remindToClaim(executed *cobra.Command) {
	if executed == nil || cmd.isTerminal == nil || cmd.stderrIsTerminal == nil {
		return
	}
	for c := executed; c != nil; c = c.Parent() {
		if noClaimReminder[c.Name()] {
			return
		}
	}
	if !cmd.isTerminal() || !cmd.stderrIsTerminal() || cliflags.GetOutputKind(executed) == "json" {
		return
	}
	if line := signupcmd.PendingNudge(tokenAfterCommand(executed)); line != "" {
		fmt.Fprintln(executed.ErrOrStderr(), line)
	}
}

// tokenAfterCommand returns the access token as it is after the command ran.
// viper keeps the token from when the command started. A command can write a
// new token to the configuration file, so the file has the current token. A
// token from --access-token or LD_ACCESS_TOKEN takes precedence over the file.
func tokenAfterCommand(executed *cobra.Command) string {
	if f := executed.Flags().Lookup(cliflags.AccessTokenFlag); f != nil && f.Changed {
		return viper.GetString(cliflags.AccessTokenFlag)
	}
	if os.Getenv("LD_ACCESS_TOKEN") != "" {
		return viper.GetString(cliflags.AccessTokenFlag)
	}
	filename := viper.ConfigFileUsed()
	if filename == "" {
		filename = config.GetConfigFile()
	}
	stored, err := config.StoredAccessToken(filename)
	if err != nil {
		return viper.GetString(cliflags.AccessTokenFlag)
	}

	return stored
}

func init() {
	//we use these template functions in the usage templates we set later. It's
	//important that they're always available, so package init is used.
	cobra.AddTemplateFunc("WrappedRequiredFlagUsages", WrappedRequiredFlagUsages)
	cobra.AddTemplateFunc("WrappedOptionalFlagUsages", WrappedOptionalFlagUsages)
	cobra.AddTemplateFunc("HasRequiredFlags", HasRequiredFlags)
	cobra.AddTemplateFunc("HasOptionalFlags", HasOptionalFlags)
}

// forceTTYDefaultOutput is true when FORCE_TTY or LD_FORCE_TTY is non-empty, so the default
// --output is plaintext even if stdout is not a TTY (similar to NO_COLOR). Explicit --output,
// --json, LD_OUTPUT, and config file values still take precedence via Viper/Cobra after parse.
//
// getenv, if non-nil, is used only for those two keys (tests can inject without mutating
// process environment). If nil, os.Getenv is used.
func forceTTYDefaultOutput(getenv func(string) string) bool {
	lookup := getenv
	if lookup == nil {
		lookup = os.Getenv
	}
	return lookup("FORCE_TTY") != "" || lookup("LD_FORCE_TTY") != ""
}

// authExemptCommands are commands (and their subcommands) that don't call the
// LaunchDarkly API and so don't require --access-token.
var authExemptCommands = map[string]bool{
	"aws-devops-agent": true,
	"claim":            true,
	"completion":       true,
	"config":           true,
	"help":             true,
	"login":            true,
	"setup":            true,
	"signup":           true,
	"whoami":           true,
}

// clearAccessTokenRequirement drops the "required" annotation on --access-token
// for auth-exempt commands, so cobra's required-flag check doesn't reject them.
// We clear the annotation rather than setting DisableFlagParsing, which would
// also suppress validation of the subcommand's own required flags.
func clearAccessTokenRequirement(cmd *cobra.Command) {
	for c := cmd; c != nil; c = c.Parent() {
		if authExemptCommands[c.Name()] {
			if f := cmd.Flags().Lookup(cliflags.AccessTokenFlag); f != nil {
				delete(f.Annotations, cobra.BashCompOneRequiredFlag)
			}
			return
		}
	}
}

// NewRootCommand constructs the ldcli root command tree.
//
// isTerminal must be non-nil; it should reflect whether stdout is a TTY (see Execute). When it
// returns false, the default --output is json unless forceTTYDefaultOutput applies.
//
// getenv is optional: when non-nil, it is used to read FORCE_TTY and LD_FORCE_TTY only; when
// nil, os.Getenv is used. Viper still reads LD_OUTPUT and other LD_ vars from the real
// environment.
func NewRootCommand(
	configService config.Service,
	analyticsTrackerFn analytics.TrackerFn,
	clients APIClients,
	version string,
	useConfigFile bool,
	isTerminal func() bool,
	getenv func(string) string,
) (*RootCmd, error) {
	if isTerminal == nil {
		return nil, errors.New("NewRootCommand: isTerminal must not be nil")
	}
	cmd := &cobra.Command{
		Use:     "ldcli",
		Short:   "LaunchDarkly CLI",
		Long:    "LaunchDarkly CLI to control your feature flags",
		Version: version,
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			clearAccessTokenRequirement(cmd)
		},
		Annotations: make(map[string]string),
		// Handle errors differently based on type.
		// We don't want to show the usage if the user has the right structure but invalid data such as
		// the wrong key.
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	rootCmd := &RootCmd{
		cmd:              cmd,
		isTerminal:       isTerminal,
		stderrIsTerminal: func() bool { return term.IsTerminal(int(os.Stderr.Fd())) },
		stdinIsTerminal:  func() bool { return term.IsTerminal(int(os.Stdin.Fd())) },
	}

	hf := cmd.HelpFunc()
	cmd.SetHelpFunc(func(c *cobra.Command, args []string) {
		rootCmd.helpCalled = true

		// get the resource for the tracking event, not the action
		resourceCommand := getResourceCommand(c)
		analyticsTrackerFn(
			viper.GetString(cliflags.AccessTokenFlag),
			viper.GetString(cliflags.BaseURIFlag),
			viper.GetBool(cliflags.AnalyticsOptOut),
		).SendCommandRunEvent(
			cmdAnalytics.CmdRunEventProperties(c,
				resourceCommand.Name(),
				map[string]interface{}{
					"action": "help",
				},
			),
		)
		hf(c, args)
	})

	if useConfigFile {
		err := setFlagsFromConfig()
		if err != nil {
			return nil, err
		}
	}

	viper.SetEnvPrefix("LD")
	replacer := strings.NewReplacer("-", "_")
	viper.SetEnvKeyReplacer(replacer)
	viper.AutomaticEnv()

	cmd.PersistentFlags().String(
		cliflags.AccessTokenFlag,
		"",
		cliflags.AccessTokenFlagDescription,
	)
	err := cmd.MarkPersistentFlagRequired(cliflags.AccessTokenFlag)
	if err != nil {
		return nil, err
	}
	err = viper.BindPFlag(cliflags.AccessTokenFlag, cmd.PersistentFlags().Lookup(cliflags.AccessTokenFlag))
	if err != nil {
		return nil, err
	}

	cmd.PersistentFlags().String(
		cliflags.BaseURIFlag,
		cliflags.BaseURIDefault,
		cliflags.BaseURIFlagDescription,
	)
	err = viper.BindPFlag(cliflags.BaseURIFlag, cmd.PersistentFlags().Lookup(cliflags.BaseURIFlag))
	if err != nil {
		return nil, err
	}

	cmd.PersistentFlags().Bool(
		cliflags.AnalyticsOptOut,
		false,
		cliflags.AnalyticsOptOutDescription,
	)
	err = viper.BindPFlag(cliflags.AnalyticsOptOut, cmd.PersistentFlags().Lookup(cliflags.AnalyticsOptOut))
	if err != nil {
		return nil, err
	}

	// When stdout is not a TTY (e.g. piped, CI, agent), default to JSON unless FORCE_TTY or
	// LD_FORCE_TTY is set (any non-empty value), like NO_COLOR.
	defaultOutput := "plaintext"
	if !forceTTYDefaultOutput(getenv) && !isTerminal() {
		defaultOutput = "json"
	}

	cmd.PersistentFlags().StringP(
		cliflags.OutputFlag,
		"o",
		defaultOutput,
		cliflags.OutputFlagHelp,
	)
	err = viper.BindPFlag(cliflags.OutputFlag, cmd.PersistentFlags().Lookup(cliflags.OutputFlag))
	if err != nil {
		return nil, err
	}

	cmd.PersistentFlags().Bool(
		cliflags.JSONFlag,
		false,
		cliflags.JSONFlagDescription,
	)

	cmd.PersistentFlags().StringSlice(
		cliflags.FieldsFlag,
		nil,
		cliflags.FieldsFlagDescription,
	)

	configCmd := configcmd.NewConfigCmd(configService, analyticsTrackerFn)
	cmd.AddCommand(configCmd.Cmd())
	detector := clients.Detector
	if detector == nil {
		detector = setup.FileDetector{}
	}
	installer := clients.Installer
	if installer == nil {
		installer = setup.PackageInstaller{}
	}
	cmd.AddCommand(setupcmd.NewSetupCmd(
		analyticsTrackerFn,
		setup.Clients{
			Projects:     clients.ProjectsClient,
			Environments: clients.EnvironmentsClient,
			Flags:        clients.FlagsClient,
			Resources:    clients.ResourcesClient,
		},
		detector,
		installer,
	))
	quickStartCmd := NewQuickStartCmd(analyticsTrackerFn, clients.EnvironmentsClient, clients.FlagsClient)
	quickStartCmd.Use = "quickstart"
	quickStartCmd.Hidden = true
	quickStartCmd.Deprecated = "use 'ldcli setup' for the new guided setup experience"
	cmd.AddCommand(quickStartCmd)
	cmd.AddCommand(logincmd.NewLoginCmd(clients.ResourcesClient))
	signupClient := clients.SignupClient
	if signupClient == nil {
		signupClient = signup.NewClient(clients.ResourcesClient)
	}
	cmd.AddCommand(signupcmd.NewSignupCmd(analyticsTrackerFn, signupClient))
	cmd.AddCommand(claimcmd.NewClaimCmd(analyticsTrackerFn, signupClient))
	cmd.AddCommand(resourcecmd.NewResourcesCmd())
	cmd.AddCommand(devcmd.NewDevServerCmd(clients.ResourcesClient, analyticsTrackerFn, clients.DevClient))
	cmd.AddCommand(awsdevopsagentcmd.NewAWSDevOpsAgentCmd(analyticsTrackerFn))
	cmd.AddCommand(sourcemapscmd.NewSourcemapsCmd(clients.ResourcesClient, analyticsTrackerFn))
	cmd.AddCommand(symbolscmd.NewSymbolsCmd(clients.ResourcesClient, analyticsTrackerFn))
	observabilityClient := clients.ObservabilityClient
	if observabilityClient == nil {
		observabilityClient = observability.NewClient(version)
	}
	cmd.AddCommand(observabilitycmd.NewObservabilityCmd(
		observabilitycmd.Clients{Resources: clients.ResourcesClient, Observability: observabilityClient},
		analyticsTrackerFn,
	))
	cmd.AddCommand(synccmd.NewSyncCmd(clients.ResourcesClient, analyticsTrackerFn))
	cmd.AddCommand(whoamicmd.NewWhoAmICmd(clients.ResourcesClient))
	resourcecmd.AddAllResourceCmds(cmd, clients.ResourcesClient, analyticsTrackerFn)

	// add non-generated commands
	for _, c := range cmd.Commands() {
		if c.Name() == "flags" {
			c.AddCommand(flagscmd.NewToggleOnCmd(clients.ResourcesClient))
			c.AddCommand(flagscmd.NewToggleOffCmd(clients.ResourcesClient))
			c.AddCommand(flagscmd.NewArchiveCmd(clients.ResourcesClient))
		}
		if c.Name() == "members" {
			c.AddCommand(memberscmd.NewMembersInviteCmd(clients.ResourcesClient))
		}
		if c.Name() == "environments" {
			c.AddCommand(sdkactivecmd.NewSdkActiveCmd(clients.ResourcesClient))
		}
	}

	rootCmd.Commands = append(rootCmd.Commands, configCmd)

	return rootCmd, nil
}

func Execute(version string) {
	clients := APIClients{
		DevClient:          dev_server.NewClient(version),
		EnvironmentsClient: environments.NewClient(version),
		FlagsClient:        flags.NewClient(version),
		MembersClient:      members.NewClient(version),
		ProjectsClient:     projects.NewClient(version),
		ResourcesClient:    resources.NewClient(version),
	}
	configService := config.NewService(resources.NewClient(version))
	trackerFn := analytics.ClientFn{
		ID:           uuid.New().String(),
		Version:      version,
		AgentContext: cmdAnalytics.DetectAgentContext(),
	}
	rootCmd, err := NewRootCommand(
		configService,
		trackerFn.Tracker,
		clients,
		version,
		true,
		func() bool { return term.IsTerminal(int(os.Stdout.Fd())) },
		nil,
	)
	if err != nil {
		log.Fatal(err)
	}

	// change the completion command help
	rootCmd.Cmd().InitDefaultCompletionCmd()
	completionCmd, _, err := rootCmd.Cmd().Find([]string{"completion"})
	if err == nil {
		completionCmd.Long = fmt.Sprintf(`Generate the autocompletion script for %[1]s for the specified shell.
See each command's help for details on how to use the generated script.`, rootCmd.Cmd().Name())
		completionCmd.SetUsageTemplate(resourcecmd.SubcommandUsageTemplate())
		rootCmd.Cmd().AddCommand(completionCmd)
	}

	rootCmd.cmd.SetUsageTemplate(getUsageTemplate())

	// Start update check in the background so it runs in parallel with command execution.
	type updateResult struct {
		info *update.UpdateInfo
	}
	updateCh := make(chan updateResult, 1)
	skipUpdateCheck := viper.GetBool(cliflags.UpdateCheckOptOut) ||
		!term.IsTerminal(int(os.Stderr.Fd()))
	if !skipUpdateCheck {
		go func() {
			updateCh <- updateResult{info: update.CheckForUpdate(version)}
		}()
	}

	err = rootCmd.Execute()

	const updateCheckTimeout = time.Second
	waitForUpdateNotice := func() {
		if skipUpdateCheck {
			return
		}
		// Already know there's a newer version? Just say so.
		if info := update.CachedUpdate(version); info != nil {
			fmt.Fprint(os.Stderr, update.NotificationMessage(info))
			return
		}
		// Otherwise give this check a second. The cache is already on
		// disk, so the next command can still show it if we time out.
		select {
		case result := <-updateCh:
			if result.info != nil && result.info.IsNewer {
				fmt.Fprint(os.Stderr, update.NotificationMessage(result.info))
			}
		case <-time.After(updateCheckTimeout):
		}
	}

	var outcome string
	switch {
	case rootCmd.HelpCalled():
		outcome = analytics.HELP
	case err != nil:
		outcome = analytics.ERROR
		fmt.Fprintln(os.Stderr, err.Error())
	default:
		outcome = analytics.SUCCESS
	}

	analyticsClient := trackerFn.Tracker(
		viper.GetString(cliflags.AccessTokenFlag),
		viper.GetString(cliflags.BaseURIFlag),
		viper.GetBool(cliflags.AnalyticsOptOut),
	)
	if err != nil {
		// If there's an error, it could be because of a missing flag. In that case, don't send
		// analytics.
		if errors.Is(err, errs.Error{}) {
			analyticsClient.SendCommandCompletedEvent(outcome)
		}
	} else {
		analyticsClient.SendCommandCompletedEvent(outcome)
	}

	analyticsClient.Wait()

	waitForUpdateNotice()

	// Exit after the completed event is sent. os.Exit stops the process
	// immediately, so an earlier exit lost the error event.
	if outcome == analytics.ERROR {
		os.Exit(1)
	}
}

// setFlagsFromConfig reads in the config file if it exists and uses any flag values for commands.
func setFlagsFromConfig() error {
	configFile := config.GetConfigFile()
	viper.SetConfigType("yml")
	viper.SetConfigFile(configFile)

	err := makePath(configFile)
	if err != nil {
		return err
	}

	err = viper.ReadInConfig()
	if err != nil {
		// attempt to write config file if it does not exist
		_ = viper.SafeWriteConfigAs(configFile)
	}

	return nil
}

func makePath(path string) error {
	dir := filepath.Dir(path)

	if _, err := os.Stat(dir); os.IsNotExist(err) {
		err = os.MkdirAll(dir, os.ModePerm)
		if err != nil {
			return err
		}
	}

	return nil
}

// getResourceCommand returns the command for a resource or an action's parent resource.
// ldcli projects // returns projects command
// ldcli projects list // returns projects command
func getResourceCommand(c *cobra.Command) *cobra.Command {
	if !c.HasParent() || c.Parent() == c.Root() {
		return c
	}

	return getResourceCommand(c.Parent())
}
