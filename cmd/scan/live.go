package scan

import (
	"errors"
	"fmt"
	"slices"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	"github.com/launchdarkly/ldcli/internal/scan/api"
	"github.com/launchdarkly/ldcli/internal/scan/output"
)

const (
	liveFlag = "live"
	envFlag  = "env"
)

func addLive(cmd *cobra.Command, rep *output.ScanReport) error {
	token := viper.GetString(cliflags.AccessTokenFlag)
	if token == "" {
		return fmt.Errorf("--%s needs an access token. Run `ldcli login`, or pass --%s", liveFlag, cliflags.AccessTokenFlag)
	}
	if slices.ContainsFunc(rep.Flags, func(f output.Flag) bool { return f.ProjectKey == "" }) {
		return fmt.Errorf("--%s needs a project. Pass --%s <key>, or set a project in the ldcli configuration", liveFlag, cliflags.ProjectFlag)
	}
	client := api.Client{
		BaseURI:   viper.GetString(cliflags.BaseURIFlag),
		Token:     token,
		UserAgent: "launchdarkly-cli/v" + cmd.Root().Version,
	}
	envs, _ := cmd.Flags().GetStringSlice(envFlag)
	err := rep.AddLive(cmd.Context(), client, envs)
	if errors.Is(err, api.ErrNoCriticalEnvironments) {
		return fmt.Errorf("%w. Pass --%s <key> to name the environments", err, envFlag)
	}
	return err
}
