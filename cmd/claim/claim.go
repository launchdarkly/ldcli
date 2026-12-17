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
	linkFlag  = "link"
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

If the email address already has a LaunchDarkly account, step 1 sends a
sign-in email and no code. Then claim the account in your browser.

With --link, the command makes a new claim link for the pending account.
The old claim link stops working. A claim link expires after 24 hours, or
at the expiry of the pending account if that is sooner.

You can also claim the account in your browser with the claim link that
ldcli signup or ldcli claim --link showed. Then run ldcli login to get a new token. LaunchDarkly
rejects the old token after the claim, so ldcli login replaces it.`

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
  ldcli claim --email dev@example.com --code 123456
  ldcli claim --link`,
	}

	cmd.Flags().String(emailFlag, "", "Your email address. LaunchDarkly sends a six-digit code to it.")
	cmd.Flags().String(codeFlag, "", "The six-digit code from the email.")
	cmd.Flags().Bool(linkFlag, false, "Make a new claim link. The old claim link stops working.")

	return cmd
}

func run(d signupcmd.Deps) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		email, _ := cmd.Flags().GetString(emailFlag)
		code, _ := cmd.Flags().GetString(codeFlag)
		email = strings.TrimSpace(email)
		code = strings.TrimSpace(code)
		link, _ := cmd.Flags().GetBool(linkFlag)
		outputKind := cliflags.GetOutputKind(cmd)
		baseURI := viper.GetString(cliflags.BaseURIFlag)

		if link && (email != "" || code != "") {
			return errors.NewError("--link does not use --email or --code.")
		}
		if !link && email == "" {
			return errors.NewError("--email needs a value. To make a new claim link, run `ldcli claim --link`.")
		}
		token := viper.GetString(cliflags.AccessTokenFlag)
		if token == "" {
			return signupcmd.NewError(outputKind, "no_access_token",
				"No access token is set. Run `ldcli signup` to create a pending account, or open the claim link that `ldcli signup` showed.",
				nil)
		}
		if link {
			return newClaimLink(cmd, d, baseURI, token, outputKind)
		}

		if code == "" {
			if err := signupcmd.StartClaim(d, baseURI, token, email, outputKind); err != nil {
				return err
			}
			if !d.StdinIsTerminal() {
				return writeCodeSent(cmd, email, outputKind)
			}
			var err error
			code, err = signupcmd.PromptForCode(cmd, d.Stdin, email, signupcmd.NoCodeNote)
			if err != nil {
				return err
			}
		}

		if err := signupcmd.FinishClaim(cmd, d, baseURI, token, email, code, outputKind); err != nil {
			return err
		}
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
		signupcmd.WriteJSON(cmd, map[string]interface{}{"status": "code_sent", "email": email, "nextCommand": next, "note": signupcmd.NoCodeNote})
		return nil
	}

	fmt.Fprintf(cmd.OutOrStdout(), "Code sent. LaunchDarkly sent a six-digit code to %s.\n", email)
	fmt.Fprintf(cmd.OutOrStdout(), "To claim the account, run: %s\n", next)
	fmt.Fprintln(cmd.OutOrStdout(), signupcmd.NoCodeNote)

	return nil
}

// newClaimLink makes a new claim link and shows it with both expiries. It
// also keeps the new expiry for the reminder that other commands show.
func newClaimLink(cmd *cobra.Command, d signupcmd.Deps, baseURI, token, outputKind string) error {
	res, err := d.Client.NewClaimLink(baseURI, token)
	if err != nil {
		return claimLinkError(outputKind, err)
	}
	if d.SavePending != nil {
		// If the record is not written, only the reminder shows the old expiry.
		_ = d.SavePending(token, res.AccountExpiresAt, res.ClaimLinkExpiresAt)
	}

	if outputKind == "json" {
		signupcmd.WriteJSON(cmd, map[string]interface{}{
			"status":             "claim_link_created",
			"claimUrl":           res.ClaimURL,
			"claimLinkExpiresAt": res.ClaimLinkExpiresAt,
			"accountExpiresAt":   res.AccountExpiresAt,
			"nextCommand":        "ldcli claim --email <address>",
		})
		return nil
	}

	w := cmd.OutOrStdout()
	fmt.Fprintln(w, "LaunchDarkly made a new claim link. The old claim link does not work now.")
	fmt.Fprintf(w, "Claim link: %s\n", res.ClaimURL)
	if line := signupcmd.ClaimLinkExpiryLine(res.ClaimLinkExpiresAt); line != "" {
		fmt.Fprintln(w, line)
	}
	if res.AccountExpiresAt != "" {
		fmt.Fprintf(w, "Account expires: %s\n", signupcmd.FormatExpiry(res.AccountExpiresAt))
	}
	fmt.Fprintln(w, "To claim the account, open the claim link or run: ldcli claim --email <address>")

	return nil
}

// claimLinkError gives the next step for an error of the claim-link route.
// It has no email address, so its 429 and 404 messages differ from the claim messages.
func claimLinkError(outputKind string, err error) error {
	if stderrors.Is(err, signup.ErrNotAvailable) {
		return signupcmd.NewError(outputKind, "not_available",
			"This server cannot make a new claim link. Open the claim link that `ldcli signup` showed.",
			nil)
	}
	var apiErr *signup.APIError
	if stderrors.As(err, &apiErr) && apiErr.StatusCode == http.StatusTooManyRequests {
		message := "LaunchDarkly got too many requests for claim links for this account."
		extra := map[string]interface{}{"statusCode": apiErr.StatusCode}
		if apiErr.RetryAfter != "" {
			message += fmt.Sprintf(" Try again in %s seconds.", apiErr.RetryAfter)
			extra["retryAfter"] = apiErr.RetryAfter
		} else {
			message += " Try again later."
		}
		return signupcmd.NewError(outputKind, signup.CodeRateLimited, message, extra)
	}

	return signupcmd.ClaimError(outputKind, err, "")
}
