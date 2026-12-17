package errors

import "strings"

var suggestions = map[int]string{
	401: "Your access token may be invalid or expired. Run `ldcli login` to replace the token in the configuration file, " +
		"or set LD_ACCESS_TOKEN to a new token. Create a new token at {baseURI}/settings/authorization.",
	403: "You don't have permission for this action. Check your access token's role " +
		"and custom role policies in LaunchDarkly settings.",
	404: "Resource not found. Verify the project key, flag key, or environment key. " +
		"Use `ldcli projects list` or `ldcli flags list` to see available resources.",
	409: "Conflict: the resource may have been modified since you last read it. " +
		"Fetch the latest version and retry.",
	429: "Rate limited. Wait a moment and retry. If this persists, check your account's " +
		"rate limit allocation.",
}

// CodePendingAccountRestricted is the 403 code for a request that the access
// token of a pending account cannot make. The token works only for the
// default project until somebody claims the account.
const CodePendingAccountRestricted = "pending_account_restricted"

// PendingAccountRestrictedSuggestion is the next step for CodePendingAccountRestricted.
const PendingAccountRestrictedSuggestion = "This is the access token of a pending account. " +
	"It works only for the flags, environments, segments and SDK keys of the default project. " +
	"To use this feature, claim the account: run `ldcli claim --email <address>`. " +
	"For a new claim link, run `ldcli claim --link`."

// CodePendingAccountQuotaExceeded is the 403 code for a request that goes over
// a limit of a pending account. The body also has limit and max.
const CodePendingAccountQuotaExceeded = "pending_account_quota_exceeded"

// PendingAccountQuotaSuggestion is the next step for CodePendingAccountQuotaExceeded.
const PendingAccountQuotaSuggestion = "This is a pending account, and pending accounts have limits. " +
	"To remove the limit, claim the account: run `ldcli claim --email <address>`."

// CodePendingAccountClaimed is the 401 code for the token of a pending account
// that somebody claimed. The server revoked the token.
const CodePendingAccountClaimed = "pending_account_claimed"

// PendingAccountClaimedMessage is the message for CodePendingAccountClaimed.
const PendingAccountClaimedMessage = "This account was claimed. Run `ldcli login`."

// SuggestionForError returns the next step for an error response. A known
// error code has its own next step. Other errors get the next step for the status.
// A claimed pending account gets no suggestion, because its message is the next step.
func SuggestionForError(statusCode int, code, baseURI string) string {
	switch code {
	case CodePendingAccountRestricted:
		return PendingAccountRestrictedSuggestion
	case CodePendingAccountQuotaExceeded:
		return PendingAccountQuotaSuggestion
	case CodePendingAccountClaimed:
		return ""
	}

	return SuggestionForStatus(statusCode, baseURI)
}

func SuggestionForStatus(statusCode int, baseURI string) string {
	s, ok := suggestions[statusCode]
	if !ok {
		return ""
	}
	return strings.ReplaceAll(s, "{baseURI}", baseURI)
}
