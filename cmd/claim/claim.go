// Package claim has the command that claims a pending account. The signup
// command creates a pending account when it has no email address.
package claim

import (
	stderrors "errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	cmdAnalytics "github.com/launchdarkly/ldcli/cmd/analytics"
	"github.com/launchdarkly/ldcli/cmd/cliflags"
	signupcmd "github.com/launchdarkly/ldcli/cmd/signup"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/signup"
)

const (
	emailFlag = "email"
	codeFlag  = "code"
)

const long = `Claim the pending account that ldcli signup created.

A pending account has no email address. LaunchDarkly deletes it at the
expiry date unless somebody claims it. A claim gives the account to you and
starts the trial. The SDK keys do not change.

The command uses the access token of the pending account. It claims the
account in two steps:

  1. ldcli claim --email <address>
     LaunchDarkly sends a six-digit code to the email address.
  2. ldcli claim --email <address> --code <code>
     You become the Owner of the account. The command replaces the access
     token in the configuration file with a new token.

If stdin is a terminal, step 1 asks for the code and then does step 2.

You can also claim the account in your browser with the claim link that
ldcli signup showed. Then run ldcli login to get a new access token.`

func NewClaimCmd(analyticsTrackerFn analytics.TrackerFn, client signup.Client) *cobra.Command {
	return newClaimCmd(signupcmd.DefaultDeps(analyticsTrackerFn, client))
}

func newClaimCmd(d signupcmd.Deps) *cobra.Command {
	cmd := &cobra.Command{
		Long: long,
		PreRun: func(cmd *cobra.Command, args []string) {
			d.TrackerFn(
				viper.GetString(cliflags.AccessTokenFlag),
				viper.GetString(cliflags.BaseURIFlag),
				viper.GetBool(cliflags.AnalyticsOptOut),
			).SendCommandRunEvent(cmdAnalytics.CmdRunEventProperties(cmd, "claim", nil))
		},
		RunE:  run(d),
		Short: "Claim a pending LaunchDarkly account",
		Use:   "claim",
		Example: `  ldcli claim --email dev@example.com
  ldcli claim --email dev@example.com --code 123456`,
	}

	cmd.Flags().String(emailFlag, "", "Your email address. LaunchDarkly sends a six-digit code to it.")
	cmd.Flags().String(codeFlag, "", "The six-digit code from the email.")
	_ = cmd.MarkFlagRequired(emailFlag)

	return cmd
}

func run(d signupcmd.Deps) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		email, _ := cmd.Flags().GetString(emailFlag)
		code, _ := cmd.Flags().GetString(codeFlag)
		email = strings.TrimSpace(email)
		code = strings.TrimSpace(code)
		outputKind := cliflags.GetOutputKind(cmd)
		baseURI := viper.GetString(cliflags.BaseURIFlag)

		if email == "" {
			return errors.NewError("--email needs a value.")
		}
		token := viper.GetString(cliflags.AccessTokenFlag)
		if token == "" {
			return signupcmd.NewError(outputKind, "no_access_token",
				"No access token is set. Run `ldcli signup` to create a pending account, or open the claim link that `ldcli signup` showed.",
				nil)
		}

		if code == "" {
			err := d.Client.ClaimStart(baseURI, token, signup.ClaimStartInput{Email: email, DeviceName: d.DeviceName()})
			if err != nil {
				return claimError(outputKind, err, "")
			}
			if !d.StdinIsTerminal() {
				return writeCodeSent(cmd, email, outputKind)
			}
			code, err = signupcmd.PromptForCode(cmd, d.Stdin, email)
			if err != nil {
				return err
			}
		}

		account, err := d.Client.ClaimVerify(baseURI, token, signup.ClaimVerifyInput{
			Email:      email,
			Code:       code,
			DeviceName: d.DeviceName(),
		})
		if err != nil {
			return claimError(outputKind, err, fmt.Sprintf("ldcli claim --email %s", email))
		}

		if err := d.WriteToken(account.AccessToken); err != nil {
			return signupcmd.WriteTokenError("You claimed the account", account, err)
		}
		signupcmd.SendEvent(d, account.AccessToken, func(t analytics.Tracker) { t.SendClaimCompletedEvent() })

		signupcmd.WriteAccount(cmd, account, outputKind, "claimed",
			"You claimed the account, and your trial started. The command replaced the access token in the configuration file. The SDK keys did not change.")
		if overridden := tokenOverride(cmd); overridden != "" {
			fmt.Fprintf(cmd.ErrOrStderr(),
				"Warning: %s sets the old access token, and it takes precedence over the configuration file. Remove it to use the new token.\n",
				overridden)
		}

		return nil
	}
}

// tokenOverride names the setting that takes precedence over the token in the
// configuration file, or returns "" if there is none.
func tokenOverride(cmd *cobra.Command) string {
	if f := cmd.Flags().Lookup(cliflags.AccessTokenFlag); f != nil && f.Changed {
		return "--access-token"
	}
	if os.Getenv("LD_ACCESS_TOKEN") != "" {
		return "LD_ACCESS_TOKEN"
	}

	return ""
}

func writeCodeSent(cmd *cobra.Command, email, outputKind string) error {
	next := fmt.Sprintf("ldcli claim --email %s --code <code>", email)
	if outputKind == "json" {
		signupcmd.WriteJSON(cmd, map[string]interface{}{"status": "code_sent", "email": email, "nextCommand": next})
		return nil
	}

	fmt.Fprintf(cmd.OutOrStdout(), "Code sent. LaunchDarkly sent a six-digit code to %s.\n", email)
	fmt.Fprintf(cmd.OutOrStdout(), "To claim the account, run: %s\n", next)

	return nil
}

// claimError gives a next step for the claim errors that the command knows.
// newCodeCommand is the command that sends a new code, or "" for claim start.
func claimError(outputKind string, err error, newCodeCommand string) error {
	if stderrors.Is(err, signup.ErrNotAvailable) {
		return signupcmd.NewError(outputKind, "not_available",
			"Claim from the terminal is not available on this server. Open the claim link that `ldcli signup` showed.",
			nil)
	}

	var apiErr *signup.APIError
	if stderrors.As(err, &apiErr) {
		switch {
		case apiErr.Code == signup.CodeAlreadyClaimed:
			return signupcmd.NewError(outputKind, apiErr.Code,
				"Somebody claimed this account already. If it was you, run `ldcli login`.",
				nil)
		case apiErr.Code == signup.CodePendingExpired:
			return signupcmd.NewError(outputKind, apiErr.Code,
				"The pending account expired, and LaunchDarkly deleted it. Run `ldcli signup --email <address>` to create an account.",
				nil)
		case apiErr.StatusCode == http.StatusUnauthorized:
			return signupcmd.NewError(outputKind, "unauthorized",
				"LaunchDarkly did not accept the access token. The token is not for a pending account, or somebody claimed the account, or it expired.",
				map[string]interface{}{"statusCode": apiErr.StatusCode})
		case apiErr.StatusCode == http.StatusForbidden && apiErr.Code != signup.CodeTrialLimit:
			// Not a signup, so the signup message for a 403 does not apply.
			return signupcmd.NewError(outputKind, apiErr.Code, apiErr.Error(),
				map[string]interface{}{"statusCode": apiErr.StatusCode})
		}
	}

	return signupcmd.ClientError(outputKind, err, newCodeCommand)
}
