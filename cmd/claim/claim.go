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
	emailFlag  = "email"
	codeFlag   = "code"
	linkFlag   = "link"
	statusFlag = "status"
)

const long = `Claim the pending account that ldcli signup created.

A pending account has no email address. LaunchDarkly deletes it at the
expiry date unless somebody claims it. A claim gives the account to you and
starts the trial. The SDK keys do not change.

The command uses the access token of the pending account. It claims the
account in two steps:

  1. ldcli claim --email <address>
     LaunchDarkly sends a six-digit code to the email address. This step
     makes a new claim link, and the old claim link stops working.
  2. ldcli claim --email <address> --code <code>
     You become the Owner of the account. The command replaces the access
     token in the configuration file with a new token. It shows the keys
     that LaunchDarkly made while the account was pending, and the commands
     that rotate them.

If stdin is a terminal, step 1 asks for the code and then does step 2.

If the email address already has a LaunchDarkly account, step 1 sends a
sign-in email with no code and no claim link. Then run ldcli claim --link
to get a claim link, open it, and sign in to claim the account.

With --link, the command makes a new claim link for the pending account.
The old claim link stops working. By default, a claim link expires after
1 hour, and a pending account expires 3 days after LaunchDarkly creates it.
The server sets these times, and ldcli shows the times that it gets.
A claim link gives the account to the person who opens it, so do not share it.

With --status, the command shows the state of the pending account:
pending (with both expiry times), claimed, expired, or none. None means
that the access token is not the token of a pending account. The command
exits with 0 for pending, claimed, and none, and with 1 for expired. After a claim from
the terminal, the access token belongs to the claimed account, and the
state is claimed.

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
  ldcli claim --link
  ldcli claim --status`,
	}

	cmd.Flags().String(emailFlag, "", "Your email address. LaunchDarkly sends a six-digit code to it.")
	cmd.Flags().String(codeFlag, "", "The six-digit code from the email.")
	cmd.Flags().Bool(linkFlag, false, "Make a new claim link. The old claim link stops working.")
	cmd.Flags().Bool(statusFlag, false, "Show the state of the pending account: pending, claimed, or expired.")

	return cmd
}

func run(d signupcmd.Deps) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		email, _ := cmd.Flags().GetString(emailFlag)
		code, _ := cmd.Flags().GetString(codeFlag)
		email = strings.TrimSpace(email)
		code = strings.TrimSpace(code)
		link, _ := cmd.Flags().GetBool(linkFlag)
		status, _ := cmd.Flags().GetBool(statusFlag)
		outputKind := cliflags.GetOutputKind(cmd)
		baseURI := viper.GetString(cliflags.BaseURIFlag)

		if status && (link || email != "" || code != "") {
			return errors.NewError("--status does not use --link, --email, or --code.")
		}
		if link && (email != "" || code != "") {
			return errors.NewError("--link does not use --email or --code.")
		}
		if !link && !status && email == "" {
			return errors.NewError("--email needs a value. To make a new claim link, run `ldcli claim --link`.")
		}
		token := viper.GetString(cliflags.AccessTokenFlag)
		if token == "" {
			return signupcmd.NewError(outputKind, "no_access_token",
				"No access token is set. Run `ldcli signup` to create a pending account, or open the claim link that `ldcli signup` showed.",
				nil)
		}
		if status {
			return claimStatus(cmd, d, baseURI, token, outputKind)
		}
		if link {
			return newClaimLink(cmd, d, baseURI, token, outputKind)
		}

		if code == "" {
			res, err := signupcmd.StartClaim(d, baseURI, token, email, outputKind)
			if err != nil {
				return err
			}
			if !d.StdinIsTerminal() {
				return writeCodeSent(cmd, email, outputKind, res)
			}
			for _, line := range signupcmd.NewClaimLinkLines(res) {
				fmt.Fprintln(cmd.ErrOrStderr(), line)
			}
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

func writeCodeSent(cmd *cobra.Command, email, outputKind string, res signup.ClaimStartResult) error {
	next := fmt.Sprintf("ldcli claim --email %s --code <code>", email)
	if outputKind == "json" {
		out := map[string]interface{}{"status": "code_sent", "email": email, "nextCommand": next, "note": signupcmd.NoCodeNote}
		signupcmd.AddNewClaimLink(out, res)
		signupcmd.WriteJSON(cmd, out)
		return nil
	}

	fmt.Fprintf(cmd.OutOrStdout(), "Code sent. LaunchDarkly sent a six-digit code to %s.\n", email)
	for _, line := range signupcmd.NewClaimLinkLines(res) {
		fmt.Fprintln(cmd.OutOrStdout(), line)
	}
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
			"claimUrlWarning":    signupcmd.DoNotShareLink,
			"claimLinkExpiresAt": res.ClaimLinkExpiresAt,
			"accountExpiresAt":   res.AccountExpiresAt,
			"nextCommand":        "ldcli claim --email <address>",
		})
		return nil
	}

	w := cmd.OutOrStdout()
	fmt.Fprintln(w, "LaunchDarkly made a new claim link. The old claim link does not work now.")
	fmt.Fprintf(w, "Claim link: %s %s\n", res.ClaimURL, signupcmd.DoNotShareLink)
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

// claimStatus shows the state of the pending account. A claimed account is
// not an error, because the next step is clear: ldcli login. An expired
// account is an error, so a script can stop.
func claimStatus(cmd *cobra.Command, d signupcmd.Deps, baseURI, token, outputKind string) error {
	res, err := d.Client.ClaimStatus(baseURI, token)
	// tokenWorks is false only for the old pending token of a claimed account.
	tokenWorks := true
	var apiErr *signup.APIError
	switch {
	case stderrors.As(err, &apiErr) && apiErr.Code == signup.CodePendingClaimed:
		res = signup.ClaimStatus{State: signup.StateClaimed}
		tokenWorks = false
	case stderrors.As(err, &apiErr) && (apiErr.Code == signup.CodeAlreadyClaimed || apiErr.StatusCode == http.StatusConflict):
		// An older server gives 409 to the token of a claimed account. The token works.
		res = signup.ClaimStatus{State: signup.StateClaimed}
	case stderrors.As(err, &apiErr) && apiErr.StatusCode == http.StatusGone:
		res = signup.ClaimStatus{State: signup.StateExpired}
	case stderrors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnauthorized &&
		(d.IsPending == nil || !d.IsPending(token)):
		// The status route gives 401 to every token that is not a pending
		// token. With no record of a pending account, the token can be a
		// working token that was never pending, so find if it works.
		return statusForOtherToken(cmd, d, baseURI, token, outputKind)
	case stderrors.Is(err, signup.ErrNotAvailable):
		return signupcmd.NewError(outputKind, "not_available",
			"This server cannot show the state of a pending account. Run `ldcli claim --link` to see the expiry times.",
			nil)
	case err != nil:
		return signupcmd.ClaimError(outputKind, err, "")
	}

	switch res.State {
	case signup.StateClaimed:
		if d.ClearPendingFor != nil {
			d.ClearPendingFor(token)
		}
		return writeClaimed(cmd, res, tokenWorks, outputKind)

	case signup.StateExpired:
		if d.ClearPendingFor != nil {
			d.ClearPendingFor(token)
		}
		return signupcmd.NewError(outputKind, signup.StateExpired,
			"The pending account expired, and LaunchDarkly deleted it. Run `ldcli signup` to create an account.",
			map[string]interface{}{"state": signup.StateExpired, "nextCommand": "ldcli signup"})
	}

	if d.SavePending != nil {
		// If the record is not written, only the reminder shows the old expiry.
		_ = d.SavePending(token, res.AccountExpiresAt, res.ClaimLinkExpiresAt)
	}
	if outputKind == "json" {
		out := map[string]interface{}{
			"state":       res.State,
			"nextCommand": "ldcli claim --email <address>",
		}
		if res.AccountExpiresAt != "" {
			out["accountExpiresAt"] = res.AccountExpiresAt
		}
		if res.ClaimLinkExpiresAt != "" {
			out["claimLinkExpiresAt"] = res.ClaimLinkExpiresAt
		}
		signupcmd.WriteJSON(cmd, out)
		return nil
	}

	w := cmd.OutOrStdout()
	fmt.Fprintf(w, "State: %s\n", res.State)
	if res.AccountExpiresAt != "" {
		fmt.Fprintf(w, "Account expires: %s\n", signupcmd.FormatExpiry(res.AccountExpiresAt))
	}
	if res.ClaimLinkExpiresAt != "" {
		fmt.Fprintf(w, "Claim link expires: %s\n", signupcmd.FormatExpiry(res.ClaimLinkExpiresAt))
	}
	fmt.Fprintln(w, "To claim the account, run: ldcli claim --email <address>")

	return nil
}

// writeClaimed shows a claimed account. If the token works, it is the token
// of the claimed account, and there is nothing to do. Otherwise it is the old
// pending token, and ldcli login replaces it.
func writeClaimed(cmd *cobra.Command, res signup.ClaimStatus, tokenWorks bool, outputKind string) error {
	if outputKind == "json" {
		out := map[string]interface{}{"state": signup.StateClaimed, "tokenWorks": tokenWorks}
		if res.ClaimedAt != "" {
			out["claimedAt"] = res.ClaimedAt
		}
		if !tokenWorks {
			out["nextCommand"] = "ldcli login"
		}
		signupcmd.WriteJSON(cmd, out)
		return nil
	}

	w := cmd.OutOrStdout()
	if !tokenWorks {
		fmt.Fprintln(w, errors.PendingAccountClaimedMessage)
		return nil
	}
	fmt.Fprintln(w, "State: claimed")
	if res.ClaimedAt != "" {
		fmt.Fprintf(w, "Claimed: %s\n", signupcmd.FormatExpiry(res.ClaimedAt))
	}
	fmt.Fprintln(w, "The access token belongs to the claimed account. You do not need to do anything.")

	return nil
}

// StateNone is the state of a token that has no pending account.
const StateNone = "none"

// statusForOtherToken asks caller-identity if the token works. A working
// token has no pending account, which is not an error. Only a rejected token
// gets the next step ldcli login.
func statusForOtherToken(cmd *cobra.Command, d signupcmd.Deps, baseURI, token, outputKind string) error {
	err := d.Client.CheckToken(baseURI, token)
	var apiErr *signup.APIError
	switch {
	case stderrors.As(err, &apiErr) && apiErr.Code == signup.CodePendingClaimed:
		if d.ClearPendingFor != nil {
			d.ClearPendingFor(token)
		}
		return writeClaimed(cmd, signup.ClaimStatus{State: signup.StateClaimed}, false, outputKind)
	case stderrors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnauthorized:
		return signupcmd.NewError(outputKind, signup.CodeUnauthorized,
			"LaunchDarkly rejected the access token. Run `ldcli login`. Login replaces a token that LaunchDarkly rejects.",
			map[string]interface{}{"statusCode": apiErr.StatusCode, "nextCommand": "ldcli login"})
	}

	// The token works, or the check did not get an answer. In both cases,
	// the token is not a pending token, and nothing tells to log in.
	if outputKind == "json" {
		out := map[string]interface{}{"state": StateNone}
		if err == nil {
			out["tokenWorks"] = true
		}
		signupcmd.WriteJSON(cmd, out)
		return nil
	}
	fmt.Fprintln(cmd.OutOrStdout(), "State: none")
	fmt.Fprintln(cmd.OutOrStdout(), "The access token is not the token of a pending account, so there is no pending account to show.")

	return nil
}
