package signup

import (
	"github.com/launchdarkly/ldcli/internal/pendingaccount"
)

// SavePendingMarker records that token is the token of a pending account.
// claimLinkExpiresAt can be empty.
func SavePendingMarker(token, expiresAt, claimLinkExpiresAt string) error {
	return pendingaccount.Save(token, expiresAt, claimLinkExpiresAt)
}

// ClearPendingMarker removes the record of a pending account, if there is one.
func ClearPendingMarker() {
	pendingaccount.Clear()
}

// PendingNudge returns the line that a command shows at a terminal while the
// access token is the token of a pending account, or "" if it is not.
func PendingNudge(token string) string {
	marker, ok := pendingaccount.For(token)
	if !ok {
		return ""
	}
	line := "run ldcli claim to keep this account."
	if marker.ExpiresAt != "" {
		line += " LaunchDarkly deletes it on " + formatExpiry(marker.ExpiresAt) + "."
	}
	if marker.ClaimLinkExpiresAt != "" {
		line += " The claim link expires " + formatExpiry(marker.ClaimLinkExpiresAt) + " " + DoNotShareLink + "."
	}

	return line
}
