package signup

import (
	stderrors "errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/signup"
)

// This file has the claim steps. The claim command uses them, and so does
// signup with no flags when it claims the new pending account at a terminal.

// NoCodeNote explains the email that a person with an existing account gets.
// The server answers the same for that person, but it sends no code.
const NoCodeNote = "If you do not get a code, this email address already has a LaunchDarkly account, " +
	"and LaunchDarkly sent a sign-in email instead. Then open the claim link that `ldcli signup` showed, " +
	"and sign in to claim the account in your browser."

// UnsetTokenStep is the step before `ldcli signup` or `ldcli login`, which refuse while a token is set.
const UnsetTokenStep = "remove the old token with `ldcli config --unset access-token`"

// ClaimNewCodeCommand is the command that sends a new claim code.
func ClaimNewCodeCommand(email string) string {
	return fmt.Sprintf("ldcli claim --email %s", email)
}

// StartClaim asks LaunchDarkly to send a claim code to email.
func StartClaim(d Deps, baseURI, token, email, outputKind string) error {
	err := d.Client.ClaimStart(baseURI, token, signup.ClaimStartInput{Email: email, DeviceName: d.DeviceName()})
	if err != nil {
		return ClaimError(outputKind, err, "")
	}

	return nil
}

// FinishClaim verifies the claim code. If the claim succeeds, it replaces the
// access token in the configuration file, sends CLI Claim Completed and shows
// the account. If the claim fails, it changes nothing.
func FinishClaim(cmd *cobra.Command, d Deps, baseURI, token, email, code, outputKind string) error {
	account, err := d.Client.ClaimVerify(baseURI, token, signup.ClaimVerifyInput{
		Email:      email,
		Code:       code,
		DeviceName: d.DeviceName(),
	})
	if err != nil {
		return ClaimError(outputKind, err, ClaimNewCodeCommand(email))
	}

	if err := d.WriteToken(account.AccessToken); err != nil {
		return WriteTokenError("You claimed the account", account, err)
	}
	d.clearPending()
	SendEvent(d, account.AccessToken, func(t analytics.Tracker) { t.SendClaimCompletedEvent() })

	WriteAccount(cmd, account, outputKind, "claimed",
		"You claimed the account, and your trial started. The command replaced the access token in the configuration file. The SDK keys did not change.")

	return nil
}

// ClaimError gives a next step for the claim errors that the commands know.
// newCodeCommand is the command that sends a new code, or "" for claim start.
func ClaimError(outputKind string, err error, newCodeCommand string) error {
	if stderrors.Is(err, signup.ErrNotAvailable) {
		return NewError(outputKind, "not_available",
			"Claim from the terminal is not available on this server. Open the claim link that `ldcli signup` showed.",
			nil)
	}

	var apiErr *signup.APIError
	if stderrors.As(err, &apiErr) {
		extra := map[string]interface{}{"statusCode": apiErr.StatusCode}
		switch {
		case apiErr.Code == signup.CodePendingClaimed:
			return ClientError(outputKind, err, "")
		case apiErr.Code == signup.CodeAlreadyClaimed || (apiErr.StatusCode == http.StatusConflict && apiErr.Code == ""):
			return NewError(outputKind, signup.CodeAlreadyClaimed,
				"Somebody claimed this account already. If it was you, "+UnsetTokenStep+", then run `ldcli login`.",
				extra)
		case apiErr.Code == signup.CodePendingExpired || apiErr.StatusCode == http.StatusGone:
			return NewError(outputKind, signup.CodePendingExpired,
				"The pending account expired. LaunchDarkly deletes expired accounts. To create an account, "+UnsetTokenStep+
					", then run `ldcli signup --email <address>`.",
				extra)
		case apiErr.StatusCode == http.StatusUnauthorized:
			return NewError(outputKind, signup.CodeUnauthorized,
				"LaunchDarkly did not accept the access token. The token is not for a pending account, "+
					"or the account was claimed in the browser. If you claimed it, run `ldcli login`. "+
					"Login replaces a token that LaunchDarkly rejects.",
				extra)
		case signup.IsTrialLimit(apiErr.Code):
			reason := apiErr.Message
			if reason == "" {
				reason = "This email address has too many trial accounts."
			}
			message := reason + " You did not claim the account."
			if !strings.Contains(reason, "ldcli login") {
				message += " Run `ldcli login` to use an existing account."
			}
			return NewError(outputKind, apiErr.Code, message, extra)
		case apiErr.Code == signup.CodeSSOEnforced:
			return NewError(outputKind, apiErr.Code,
				"Your team uses single sign-on (SSO). Open the claim link that `ldcli signup` showed, and sign in with SSO to claim the account.",
				extra)
		case apiErr.StatusCode == http.StatusForbidden:
			// Not a signup, so the signup message for a 403 does not apply.
			return NewError(outputKind, apiErr.Code, apiErr.Error(), extra)
		}
	}

	return ClientError(outputKind, err, newCodeCommand)
}
