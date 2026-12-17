package login

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/pkg/browser"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	configcmd "github.com/launchdarkly/ldcli/cmd/config"
	"github.com/launchdarkly/ldcli/internal/config"
	"github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/login"
	"github.com/launchdarkly/ldcli/internal/resources"
)

const neverExpiresFlag = "never-expires"

// tokenCheckPath is the endpoint that login uses to find if LaunchDarkly
// still accepts the access token in the configuration file.
const tokenCheckPath = "api/v2/caller-identity"

func NewLoginCmd(client resources.Client) *cobra.Command {
	return newLoginCmd(client, browser.OpenURL)
}

func newLoginCmd(client resources.Client, openURL func(string) error) *cobra.Command {
	cmd := cobra.Command{
		Long: `Log in to your LaunchDarkly account to set up the CLI.

Without --never-expires, the token's expiration follows your organization's settings. If your organization has no expiration settings, the token does not expire.

If the configuration file has an access token, login asks LaunchDarkly if the token is valid. If LaunchDarkly rejects the token (HTTP 401), login replaces it. If the token is valid, login does not change it.`,
		RunE:  run(client, openURL),
		Short: "Log in to your LaunchDarkly account to set up the CLI",
		Use:   "login",
	}
	cmd.Flags().Bool(neverExpiresFlag, false, "Create a token that never expires. Your organization may require tokens to expire; if so, login fails and you can run it again without this flag.")

	return &cmd
}

func run(client resources.Client, openURL func(string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		if err := checkStoredToken(cmd, client); err != nil {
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

		if err := configcmd.WriteAccessToken(deviceAuthorizationToken); err != nil {
			return err
		}

		fmt.Fprintln(cmd.OutOrStdout(), "Your token has been written to the configuration file")

		return nil
	}
}

// checkStoredToken returns an error if the configuration file has an access
// token that LaunchDarkly accepts. A token that LaunchDarkly rejects with HTTP
// 401, for example after a revoke, an expiry or a claim in the browser, does
// not stop the login. Then login replaces the token.
func checkStoredToken(cmd *cobra.Command, client resources.Client) error {
	filename := viper.GetViper().ConfigFileUsed()
	if filename == "" {
		return nil
	}
	token, err := config.StoredAccessToken(filename)
	if err != nil || token == "" {
		// The earlier check returned no error for a missing file. Keep that.
		return config.CheckNoTokenExists(filename)
	}

	path, _ := url.JoinPath(viper.GetString(cliflags.BaseURIFlag), tokenCheckPath)
	_, err = client.MakeRequest(token, "GET", path, "application/json", nil, nil, false)
	if err == nil {
		return tokenSetError(cmd, "Your access token is already set, and LaunchDarkly accepts it. "+
			"To replace it, run `ldcli config --unset access-token`, then run `ldcli login`.")
	}
	if errorCode(err) == errors.CodePendingAccountRestricted {
		// The restricted token of a pending account still works.
		return tokenSetError(cmd, "Your access token is the token of a pending account, and LaunchDarkly accepts it. "+
			"To claim the account, run `ldcli claim --email <address>`. "+
			"To use another account, run `ldcli config --unset access-token`, then run `ldcli login`.")
	}
	if statusCode(err) != http.StatusUnauthorized {
		return tokenSetError(cmd, "Your access token is already set, and login cannot find if LaunchDarkly accepts it. "+
			"To replace it, run `ldcli config --unset access-token`, then run `ldcli login`.")
	}

	fmt.Fprintln(cmd.ErrOrStderr(), "LaunchDarkly rejected the access token in the configuration file. Login will replace it.")

	return nil
}

// tokenSetError is the error when login does not replace the stored token.
// For JSON output the error is a JSON object, as for other commands.
func tokenSetError(cmd *cobra.Command, message string) error {
	if cliflags.GetOutputKind(cmd) != "json" {
		return errors.NewError(message)
	}
	out, _ := json.Marshal(map[string]string{
		"code":        "access_token_set",
		"message":     message,
		"nextCommand": "ldcli config --unset access-token",
	})

	return errors.NewError(string(out))
}

// errorCode returns the code of an error from resources.Client, or "".
func errorCode(err error) string {
	var body struct {
		Code string `json:"code"`
	}
	if json.Unmarshal([]byte(err.Error()), &body) != nil {
		return ""
	}

	return body.Code
}

// statusCode returns the HTTP status of an error from resources.Client, or 0.
func statusCode(err error) int {
	var body struct {
		StatusCode int `json:"statusCode"`
	}
	if json.Unmarshal([]byte(err.Error()), &body) != nil {
		return 0
	}

	return body.StatusCode
}
