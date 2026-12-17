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
// The claim start stops the claim link that ldcli showed before, so the note
// does not send the person to that link.
const NoCodeNote = "If you do not get a code, this email address already has a LaunchDarkly account, " +
	"and LaunchDarkly sent a sign-in email instead. Then open the link in that email, " +
	"or run `ldcli claim --link` for a new claim link, and sign in to claim the account in your browser."

// AlreadyClaimedMessage is for the token of an account that somebody claimed.
// That token works, so there is nothing to do.
const AlreadyClaimedMessage = "This account is claimed already, and the access token belongs to the claimed account. You do not need to claim it again."

// UnsetTokenStep is the step before `ldcli signup` or `ldcli login`, which refuse while a token is set.
const UnsetTokenStep = "remove the old token with `ldcli config --unset access-token`"

// ClaimNewCodeCommand is the command that sends a new claim code.
func ClaimNewCodeCommand(email string) string {
	return fmt.Sprintf("ldcli claim --email %s", email)
}

// StartClaim asks LaunchDarkly to send a claim code to email. The claim start
// also makes a new claim link and stops the old one. StartClaim keeps the new
// claim link expiry, or forgets the old one if the server does not send it.
func StartClaim(d Deps, baseURI, token, email, outputKind string) (signup.ClaimStartResult, error) {
	res, err := d.Client.ClaimStart(baseURI, token, signup.ClaimStartInput{Email: email, DeviceName: d.DeviceName()})
	if err != nil {
		return res, ClaimError(outputKind, err, "")
	}
	expiresAt := res.AccountExpiresAt
	if expiresAt == "" && d.PendingExpiresAt != nil {
		expiresAt = d.PendingExpiresAt(token)
	}
	d.savePending(token, expiresAt, res.ClaimLinkExpiresAt)

	return res, nil
}

// NewClaimLinkLines tell that the claim start stopped the old claim link, and
// show the new claim link if the server sent it.
func NewClaimLinkLines(res signup.ClaimStartResult) []string {
	if res.ClaimURL == "" {
		return []string{"The claim link that ldcli showed before does not work now. To get a new one, run `" + NewClaimLinkCommand + "`."}
	}
	lines := []string{
		"LaunchDarkly made a new claim link. The claim link that ldcli showed before does not work now.",
		fmt.Sprintf("Claim link: %s %s", res.ClaimURL, DoNotShareLink),
	}
	if line := ClaimLinkExpiryLine(res.ClaimLinkExpiresAt); line != "" {
		lines = append(lines, line)
	}

	return lines
}

// AddNewClaimLink adds the new claim link of a claim start to JSON output.
func AddNewClaimLink(out map[string]interface{}, res signup.ClaimStartResult) {
	out["oldClaimLinkWorks"] = false
	if res.ClaimURL != "" {
		out["claimUrl"] = res.ClaimURL
		out["claimUrlWarning"] = DoNotShareLink
	}
	if res.ClaimLinkExpiresAt != "" {
		out["claimLinkExpiresAt"] = res.ClaimLinkExpiresAt
	}
	if res.AccountExpiresAt != "" {
		out["accountExpiresAt"] = res.AccountExpiresAt
	}
	out["newClaimLinkCommand"] = NewClaimLinkCommand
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
			// Only the token of the claimed account gets this code. A revoked
			// pending token gets 401 pending_account_claimed. So the token
			// works, and the message does not tell you to remove it.
			return NewError(outputKind, signup.CodeAlreadyClaimed,
				AlreadyClaimedMessage,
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
				"Your team uses single sign-on (SSO). Run `"+NewClaimLinkCommand+"` for a new claim link. Then open it, and sign in with SSO to claim the account.",
				extra)
		case apiErr.StatusCode == http.StatusForbidden:
			// Not a signup, so the signup message for a 403 does not apply.
			return NewError(outputKind, apiErr.Code, apiErr.Error(), extra)
		}
	}

	return ClientError(outputKind, err, newCodeCommand)
}
