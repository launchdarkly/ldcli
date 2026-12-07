package env

import (
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	"github.com/launchdarkly/ldcli/internal/envvars"
	"github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/output"
)

// target is the project and environment that a command uses.
type target struct {
	project     string
	environment string
}

// readTarget reads --project and --environment. Both must be set on the command line.
func readTarget(cmd *cobra.Command) (target, error) {
	project, _ := cmd.Flags().GetString(cliflags.ProjectFlag)
	environment, _ := cmd.Flags().GetString(cliflags.EnvironmentFlag)
	if project == "" || environment == "" {
		return target{}, errors.NewError("--project and --environment are required. See `" + cmd.CommandPath() + " --help`")
	}
	return target{project: project, environment: environment}, nil
}

// bindAccessToken sets --access-token from the environment or the configuration
// file, so that the required flag check of the root command passes.
func bindAccessToken(cmd *cobra.Command) {
	f := cmd.Flags().Lookup(cliflags.AccessTokenFlag)
	if f == nil || f.Changed {
		return
	}
	if token := viper.GetString(cliflags.AccessTokenFlag); token != "" {
		_ = cmd.Flags().Set(cliflags.AccessTokenFlag, token)
	}
}

// validateArgs returns a cobra.PositionalArgs that binds the access token,
// checks --output, and then runs the given check of the arguments.
func validateArgs(check cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		bindAccessToken(cmd)
		if _, err := output.NewOutputKind(cliflags.GetOutputKind(cmd)); err != nil {
			return err
		}
		return check(cmd, args)
	}
}

// newClient makes an API client from the access token and base URI.
func newClient(version string) (*envvars.Client, error) {
	c, err := envvars.NewClient(
		viper.GetString(cliflags.BaseURIFlag),
		viper.GetString(cliflags.AccessTokenFlag),
		version,
	)
	if err != nil {
		return nil, errors.NewError(err.Error())
	}
	return c, nil
}
