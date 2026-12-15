package setup

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	cmdAnalytics "github.com/launchdarkly/ldcli/cmd/analytics"
	"github.com/launchdarkly/ldcli/cmd/cliflags"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/setup"
)

// NewSetupCmd creates the top-level setup command and registers its hidden subcommands.
func NewSetupCmd(
	analyticsTrackerFn analytics.TrackerFn,
	clients setup.Clients,
	detector setup.Detector,
	installer setup.Installer,
) *cobra.Command {
	svc := setup.Service{
		Clients:     clients,
		Detector:    detector,
		Installer:   installer,
		Initializer: setup.Initializer{},
	}
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Set up LaunchDarkly in your project",
		Long: `Guided setup to integrate LaunchDarkly into your codebase.

Detects your project's language and framework, installs the correct SDK,
initializes it with your environment's SDK key, creates a feature flag,
and verifies the connection.

With --yes, setup runs every step with no prompts and exits. Use it in a
script, in CI, or from a coding agent. It does these steps in order:

  1. Detect the language, the SDK, and the package manager of the project.
  2. Choose the project and the environment.
  3. Write the SDK key to .env as LAUNCHDARKLY_SDK_KEY, and add .env to
     .gitignore.
  4. Install the SDK package and the library that reads .env.
  5. Create the flag "my-new-flag". If the flag exists, setup uses it.
  6. Write the SDK initialization code into the entry file. The code reads
     the SDK key from LAUNCHDARKLY_SDK_KEY and never holds the key itself.

If you do not give --project, setup uses the only project, or the project
"default". If you do not give --environment, setup uses the only environment,
or the environment "test". If the project does not show which package manager
it uses, setup stops and lists the values for --package-manager.

If the environment variable LAUNCHDARKLY_SDK_KEY is set, setup uses its value
as the SDK key. The output never shows the key, only a masked form.

When stdout is not a terminal, the output is JSON. You can run setup --yes
again. It skips the steps that are complete.

Examples:
  # Set up the project in the current directory with no prompts
  ldcli setup --yes

  # Choose the project, the environment, and the package manager
  ldcli setup --yes --project my-project --environment production --package-manager pnpm`,
		PreRunE: func(cmd *cobra.Command, args []string) error {
			yes, _ := cmd.Flags().GetBool(yesFlag)
			if names := pinsWithoutYes(cmd); !yes && len(names) > 0 {
				return errors.NewError(fmt.Sprintf("%s only works with --yes", strings.Join(names, ", ")))
			}
			// The notice is about the wizard, so --yes does not show it.
			if !yes {
				// Dim the notice and set it off with a blank line so it reads as a
				// transitional notice, visually distinct from command output.
				notice := mutedStyle.Render(
					"Notice: 'ldcli setup' now runs the new guided setup wizard (project detection, SDK installation, and initialization).\n" +
						"The previous quickstart wizard is still available via 'ldcli quickstart' during the transition period.")
				fmt.Fprintf(cmd.ErrOrStderr(), "%s\n\n", notice)
			}
			analyticsTrackerFn(
				viper.GetString(cliflags.AccessTokenFlag),
				viper.GetString(cliflags.BaseURIFlag),
				viper.GetBool(cliflags.AnalyticsOptOut),
			).SendCommandRunEvent(cmdAnalytics.CmdRunEventProperties(cmd, "setup", nil))
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if yes, _ := cmd.Flags().GetBool(yesFlag); yes {
				if viper.GetString(cliflags.AccessTokenFlag) == "" {
					return errors.NewError("setup --yes needs an access token. Run `ldcli login`, pass --access-token, or set LD_ACCESS_TOKEN.")
				}
				return runSetupYes(cmd, svc)
			}
			return runSetupWizard(analyticsTrackerFn, svc)(cmd, args)
		},
	}
	addYesFlags(cmd)

	cmd.AddCommand(newDetectCmd(svc))
	cmd.AddCommand(newInstallCmd(svc))
	cmd.AddCommand(newInitCmd(svc))

	return cmd
}
