package env

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	"github.com/launchdarkly/ldcli/internal/envvars"
	errs "github.com/launchdarkly/ldcli/internal/errors"
)

func newRevealCmd(version string) *cobra.Command {
	return &cobra.Command{
		Use:   "reveal KEY",
		Short: "Show the value of a sensitive variable",
		Long: `Show the value of a sensitive variable.

The command works only for sensitive variables. LaunchDarkly shows plain values
in "ldcli env list", and it never shows secret values. Your access token must
have the revealEnvironmentVariable permission for the environment.`,
		Example: `  ldcli env reveal API_KEY --project demo --environment production`,
		Args:    validateArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runReveal(cmd, args[0], version)
		},
	}
}

func runReveal(cmd *cobra.Command, key, version string) error {
	t, err := readTarget(cmd)
	if err != nil {
		return err
	}
	if err := envvars.ValidateKey(key); err != nil {
		return errs.NewError(err.Error())
	}
	client, err := newClient(version)
	if err != nil {
		return err
	}
	v, err := client.Reveal(cmd.Context(), t.project, t.environment, key)
	if err != nil {
		var apiErr *envvars.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusBadRequest {
			return errs.NewError(err.Error() + ": only sensitive variables can be revealed")
		}
		return errs.NewError(err.Error())
	}

	if cliflags.GetOutputKind(cmd) == "json" {
		return writeJSON(cmd.OutOrStdout(), v)
	}
	fmt.Fprintln(cmd.OutOrStdout(), v.Value)
	return nil
}
