package login

import (
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/pkg/browser"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	configcmd "github.com/launchdarkly/ldcli/cmd/config"
	"github.com/launchdarkly/ldcli/internal/config"
	"github.com/launchdarkly/ldcli/internal/login"
	"github.com/launchdarkly/ldcli/internal/resources"
)

const neverExpiresFlag = "never-expires"

func NewLoginCmd(client resources.Client) *cobra.Command {
	return newLoginCmd(client, browser.OpenURL)
}

func newLoginCmd(client resources.Client, openURL func(string) error) *cobra.Command {
	cmd := cobra.Command{
		Long: `Log in to your LaunchDarkly account to set up the CLI.

Without --never-expires, the token's expiration follows your organization's settings. If your organization has no expiration settings, the token does not expire.`,
		RunE:  run(client, openURL),
		Short: "Log in to your LaunchDarkly account to set up the CLI",
		Use:   "login",
	}
	cmd.Flags().Bool(neverExpiresFlag, false, "Create a token that never expires. Your organization may require tokens to expire; if so, login fails and you can run it again without this flag.")

	return &cmd
}

func run(client resources.Client, openURL func(string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		service := config.NewService(client)
		isRejected := func(accessToken string) bool {
			rejected := service.IsAccessTokenRejected(accessToken, viper.GetString(cliflags.BaseURIFlag))
			if rejected {
				fmt.Fprintln(cmd.OutOrStdout(), "Your saved access token no longer works. The new token will replace it.")
			}

			return rejected
		}
		if err := config.CheckNoValidTokenExists(viper.GetViper().ConfigFileUsed(), isRejected); err != nil {
			return err
		}

		neverExpires, err := cmd.Flags().GetBool(neverExpiresFlag)
		if err != nil {
			return err
		}

		deviceAuthorization, err := login.FetchDeviceAuthorization(
			client,
			login.ClientID,
			login.GetDeviceName(),
			viper.GetString(cliflags.BaseURIFlag),
		)
		if err != nil {
			return err
		}

		fullURL, _ := url.JoinPath(
			viper.GetString(cliflags.BaseURIFlag),
			deviceAuthorization.VerificationURI,
		)
		var b strings.Builder
		b.WriteString(fmt.Sprintf("Your code is %s\n", deviceAuthorization.UserCode))
		b.WriteString("This code verifies your authentication with LaunchDarkly.\n")
		b.WriteString(fmt.Sprintf("Opening your browser to %s to finish verifying your login.\n", fullURL))
		b.WriteString("If your browser does not open automatically, you can paste the above URL into your browser.")
		fmt.Fprintln(cmd.OutOrStdout(), b.String())

		_ = openURL(fullURL)

		deviceAuthorizationToken, err := login.FetchToken(
			client,
			deviceAuthorization.DeviceCode,
			viper.GetString(cliflags.BaseURIFlag),
			login.TokenInterval,
			login.MaxFetchTokenAttempts,
			neverExpires,
		)
		if err != nil {
			return err
		}

		conf, err := config.New(viper.ConfigFileUsed(), os.ReadFile)
		if err != nil {
			return err
		}
		conf, _, err = conf.Update([]string{cliflags.AccessTokenFlag, deviceAuthorizationToken})
		if err != nil {
			return err
		}

		err = configcmd.Write(conf, configcmd.SetKey)
		if err != nil {
			return err
		}

		fmt.Fprintln(cmd.OutOrStdout(), "Your token has been written to the configuration file")

		return nil
	}
}
