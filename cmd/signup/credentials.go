package signup

import (
	"fmt"
	"io"
	"strings"

	"github.com/launchdarkly/ldcli/cmd/resources"
	"github.com/launchdarkly/ldcli/internal/signup"
)

// This file shows the credentials and the cleanup that claim verify returns.
// The agent that created a pending account can have the keys that it made
// while the account was pending. The person who claims the account can rotate them.

// RotateCommands returns the ldcli commands that rotate the keys of cred.
// It returns nil if the keys did not exist while the account was pending.
func RotateCommands(cred signup.Credential) []string {
	if !cred.CreatedWhilePending {
		return nil
	}
	// The generated commands take the flag names that FlagName gives for
	// the path parameters of the API, so the commands stay correct.
	args := fmt.Sprintf("--%s %s --%s %s",
		resources.FlagName("project-key"), cred.ProjectKey,
		resources.FlagName("environment-key"), cred.EnvironmentKey)
	var cmds []string
	if cred.HasSDKKey {
		cmds = append(cmds, "ldcli environments reset-sdk-key "+args)
	}
	if cred.HasMobileKey {
		cmds = append(cmds, "ldcli environments reset-mobile-key "+args)
	}

	return cmds
}

// RotateNote tells why to rotate the keys that were made while the account was pending.
const RotateNote = "The agent that created this account still has the keys that it made while the account was pending. " +
	"If you did not run that agent, rotate these keys. The old key stops working at once, so put the new key in your app."

func addCredentialsJSON(out map[string]interface{}, account signup.Account) {
	if len(account.Credentials) > 0 {
		creds := make([]map[string]interface{}, 0, len(account.Credentials))
		var all []string
		for _, cred := range account.Credentials {
			item := map[string]interface{}{
				"projectKey":          cred.ProjectKey,
				"environmentKey":      cred.EnvironmentKey,
				"environmentName":     cred.EnvironmentName,
				"clientSideId":        cred.ClientSideID,
				"hasSdkKey":           cred.HasSDKKey,
				"hasMobileKey":        cred.HasMobileKey,
				"createdWhilePending": cred.CreatedWhilePending,
			}
			if cmds := RotateCommands(cred); len(cmds) > 0 {
				item["rotateCommands"] = cmds
				all = append(all, cmds...)
			}
			creds = append(creds, item)
		}
		out["credentials"] = creds
		if len(all) > 0 {
			out["rotateCommands"] = all
			out["rotateNote"] = RotateNote
		}
	}
	if account.Cleanup != nil {
		out["cleanup"] = account.Cleanup
	}
}

func writeCredentials(w io.Writer, account signup.Account) {
	var rotate []string
	if len(account.Credentials) > 0 {
		fmt.Fprintln(w, "Keys:")
		for _, cred := range account.Credentials {
			fmt.Fprintf(w, "  %s\n", credentialLine(cred))
			rotate = append(rotate, RotateCommands(cred)...)
		}
	}
	if len(rotate) > 0 {
		fmt.Fprintln(w, RotateNote, "To rotate them, run:")
		for _, c := range rotate {
			fmt.Fprintf(w, "  %s\n", c)
		}
	}
	if line := cleanupLine(account.Cleanup); line != "" {
		fmt.Fprintln(w, line)
	}
}

func credentialLine(cred signup.Credential) string {
	name := cred.EnvironmentKey
	if cred.EnvironmentName != "" && cred.EnvironmentName != cred.EnvironmentKey {
		name = fmt.Sprintf("%s (%s)", cred.EnvironmentKey, cred.EnvironmentName)
	}
	parts := []string{}
	if cred.ClientSideID != "" {
		parts = append(parts, "client-side ID "+cred.ClientSideID)
	}
	parts = append(parts, "SDK key: "+yesNo(cred.HasSDKKey), "mobile key: "+yesNo(cred.HasMobileKey))
	line := fmt.Sprintf("%s: %s", name, strings.Join(parts, ", "))
	if cred.CreatedWhilePending {
		line += ". Created while pending."
	}

	return line
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// cleanupLine shows the counts that are not zero, or "" if all are zero.
func cleanupLine(c *signup.Cleanup) string {
	if c == nil {
		return ""
	}
	var parts []string
	add := func(n int, one, many string) {
		switch {
		case n == 1:
			parts = append(parts, "1 "+one)
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	add(c.AccessTokensRevoked, "access token", "access tokens")
	add(c.MembersRemoved, "member", "members")
	add(c.WebhooksRemoved, "webhook", "webhooks")
	if len(parts) == 0 {
		return ""
	}

	return "The claim removed: " + strings.Join(parts, ", ") + "."
}
