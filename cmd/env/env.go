// Package env has the commands that manage environment variables and secrets
// that LaunchDarkly stores for one environment.
package env

import (
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	cmdAnalytics "github.com/launchdarkly/ldcli/cmd/analytics"
	"github.com/launchdarkly/ldcli/cmd/cliflags"
	resourcescmd "github.com/launchdarkly/ldcli/cmd/resources"
	"github.com/launchdarkly/ldcli/internal/analytics"
)

const (
	projectFlagDescription     = "Project key. This command does not read the project from the configuration file"
	environmentFlagDescription = "Environment key. This command does not read the environment from the configuration file"
)

// NewEnvCmd makes the parent command for environment variables.
func NewEnvCmd(analyticsTrackerFn analytics.TrackerFn, version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "env",
		Short: "Manage environment variables and secrets for an environment",
		Long: `Manage environment variables and secrets that LaunchDarkly stores for one environment.

Each variable has a kind:
  plain      LaunchDarkly shows the value to all users who can view the environment.
  sensitive  LaunchDarkly hides the value. A user with permission can reveal it.
  secret     LaunchDarkly never shows the value. Only "ldcli env run" gets it.

Every command needs --project and --environment. The commands do not read them
from the configuration file, so that you always name the environment.`,
		Args: cobra.NoArgs,
		// The group only shows help, so it does not need an access token.
		PreRun: func(cmd *cobra.Command, _ []string) {
			if f := cmd.Flags().Lookup(cliflags.AccessTokenFlag); f != nil {
				delete(f.Annotations, cobra.BashCompOneRequiredFlag)
			}
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			// The bare group shows help, and the help function sends its own event.
			if !cmd.HasParent() || cmd.Parent().Name() != "env" {
				return
			}
			tracker := analyticsTrackerFn(
				viper.GetString(cliflags.AccessTokenFlag),
				viper.GetString(cliflags.BaseURIFlag),
				viper.GetBool(cliflags.AnalyticsOptOut),
			)
			tracker.SendCommandRunEvent(cmdAnalytics.CmdRunEventProperties(
				cmd,
				"env",
				map[string]interface{}{"action": cmd.Name()},
			))
		},
	}

	cmd.AddCommand(
		newSetCmd(version),
		newListCmd(version),
		newRevealCmd(version),
		newRunCmd(version),
	)

	cmd.PersistentFlags().String(cliflags.ProjectFlag, "", projectFlagDescription)
	cmd.PersistentFlags().String(cliflags.EnvironmentFlag, "", environmentFlagDescription)
	cmd.SetUsageTemplate(resourcescmd.SubcommandUsageTemplate())

	return cmd
}
