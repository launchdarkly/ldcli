package signup

import (
	stderrors "errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	cmdAnalytics "github.com/launchdarkly/ldcli/cmd/analytics"
	"github.com/launchdarkly/ldcli/cmd/cliflags"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/signup"
)

const (
	emailFlag      = "email"
	codeFlag       = "code"
	newAccountFlag = "new-account"

	methodEmailCode = "email_code"
	methodBrowser   = "browser"
	methodPending   = "pending"
)

const long = `Create a new LaunchDarkly account.

With no flags, the command creates a pending account with no email address.
It writes an access token to the configuration file and shows an SDK key,
a claim link and an expiry date. If the server sends it, the command also
shows when the claim link expires, which is sooner. Run ldcli claim --link
for a new claim link. By default, a claim link expires after 1 hour, and
LaunchDarkly deletes a pending account 3 days after it creates it, unless
somebody claims it. Then the SDK key stops working and your app gets the
default values in your code. The command shows the times that the server
sends. To claim the account, open the claim link or run
ldcli claim --email <address>. Do not share the claim link. It gives the
account to the person who opens it. To see the state of the account, run
ldcli claim --status.

The access token of a pending account works only for the flags,
environments, segments and SDK keys of the default project. Other requests
get an error that tells you to claim the account. A pending account also
has volume limits, for example on the number of flags.

If stdin and stdout are terminals and the output is not JSON, the command
then asks for an email address to claim the account now. It asks for the
code from the email and claims the account, as ldcli claim does. To keep
the account pending, press Enter.

While the access token is the token of a pending account, other commands
show a reminder to run ldcli claim. They show it only at a terminal and
never for JSON output.

With --email, the command signs you up in two steps:

  1. ldcli signup --email <address>
     LaunchDarkly sends a six-digit code to the email address.
  2. ldcli signup --email <address> --code <code>
     LaunchDarkly creates the account. The command writes an access token
     with the Owner role to the configuration file.

If stdin is a terminal, step 1 asks for the code and then does step 2.

If your email domain matches an existing account, step 2 creates nothing.
The command shows a link to join that account. To create a new account,
run step 2 again with --new-account.

If the server does not support signup from the terminal, the command opens
the signup page in your browser.

If an access token is already set, the command does not sign you up.
Run ldcli login to use your existing account.`

func NewSignupCmd(analyticsTrackerFn analytics.TrackerFn, client signup.Client) *cobra.Command {
	return newSignupCmd(DefaultDeps(analyticsTrackerFn, client))
}

func newSignupCmd(d Deps) *cobra.Command {
	cmd := &cobra.Command{
		Long: long,
		PreRun: func(cmd *cobra.Command, args []string) {
			d.TrackerFn(
				viper.GetString(cliflags.AccessTokenFlag),
				viper.GetString(cliflags.BaseURIFlag),
				viper.GetBool(cliflags.AnalyticsOptOut),
			).SendCommandRunEvent(cmdAnalytics.CmdRunEventProperties(cmd, "signup", nil))
		},
		RunE:  run(d),
		Short: "Create a new LaunchDarkly account",
		Use:   "signup",
		Example: `  ldcli signup
  ldcli signup --email dev@example.com
  ldcli signup --email dev@example.com --code 123456
  ldcli signup --email dev@example.com --code 123456 --new-account`,
	}

	cmd.Flags().String(emailFlag, "", "Sign up with this email address. LaunchDarkly sends a six-digit code to it.")
	cmd.Flags().String(codeFlag, "", "The six-digit code from the email. Use it with --email.")
	cmd.Flags().Bool(newAccountFlag, false, "Create a new account even if your email domain matches an existing account. Use it with --code.")

	return cmd
}

func run(d Deps) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		email, _ := cmd.Flags().GetString(emailFlag)
		code, _ := cmd.Flags().GetString(codeFlag)
		newAccount, _ := cmd.Flags().GetBool(newAccountFlag)
		email = strings.TrimSpace(email)
		code = strings.TrimSpace(code)
		outputKind := cliflags.GetOutputKind(cmd)

		if email == "" && (code != "" || newAccount) {
			return errors.NewError("--code and --new-account need --email.")
		}

		if viper.GetString(cliflags.AccessTokenFlag) != "" {
			return NewError(outputKind, "access_token_set",
				"An access token is already set, so the command did not sign you up. "+
					"Run `ldcli login` to use your existing account. "+
					"To sign up, remove the token from the configuration file, LD_ACCESS_TOKEN, and --access-token.",
				nil)
		}

		if email == "" {
			return createPending(cmd, d, outputKind)
		}

		if code == "" {
			sent, err := start(cmd, d, email, outputKind)
			if err != nil || !sent {
				return err
			}
			if !d.StdinIsTerminal() {
				if newAccount {
					return errors.NewError("--new-account needs --code when stdin is not a terminal.")
				}
				return writeCodeSent(cmd, email, outputKind)
			}
			code, err = PromptForCode(cmd, d.Stdin, email, "")
			if err != nil {
				return err
			}
		}

		return verify(cmd, d, email, code, newAccount, outputKind)
	}
}

// createPending creates a pending account. If the server does not have the
// route, it opens the signup page in the browser.
func createPending(cmd *cobra.Command, d Deps, outputKind string) error {
	baseURI := viper.GetString(cliflags.BaseURIFlag)
	pending, err := d.Client.CreatePending(baseURI, signup.PendingInput{DeviceName: d.DeviceName()})
	if stderrors.Is(err, signup.ErrNotAvailable) {
		fmt.Fprintln(cmd.ErrOrStderr(), "Pending accounts are not available on this server. The command opens the signup page in your browser.")
		return openSignupPage(cmd, d, outputKind)
	}
	if err != nil {
		return pendingError(outputKind, err)
	}

	if err := d.WriteToken(pending.AccessToken); err != nil {
		return errors.NewError(fmt.Sprintf(
			"LaunchDarkly created a pending account, but the command could not write the access token: %v. To claim the account, open %s %s",
			err, pending.ClaimURL, DoNotShareLink))
	}
	d.savePending(pending.AccessToken, pending.ExpiresAt, pending.ClaimLinkExpiresAt)
	SendEvent(d, pending.AccessToken, func(t analytics.Tracker) { t.SendSignupStartedEvent(methodPending) })

	writePending(cmd, pending, outputKind)

	// Only a person at a terminal gets the claim prompt. An agent, a CI job
	// and JSON output get the same result as before.
	if outputKind == "json" || !d.StdinIsTerminal() || !d.stdoutIsTerminal() {
		return nil
	}

	return offerClaim(cmd, d, pending)
}

// offerClaim asks for an email address to claim the new pending account. If
// the person presses Enter, the account stays pending. If the claim fails, the
// account also stays pending, and its token stays in the configuration file.
func offerClaim(cmd *cobra.Command, d Deps, pending signup.PendingAccount) error {
	errOut := cmd.ErrOrStderr()
	expires := formatExpiry(pending.ExpiresAt)
	fmt.Fprintln(errOut)
	fmt.Fprintln(errOut, "To skip the claim, press Enter.")
	fmt.Fprint(errOut, "Claim this account now? Email: ")
	line, _ := ReadLine(d.Stdin)
	email := strings.TrimSpace(line)
	if email == "" {
		fmt.Fprintf(cmd.OutOrStdout(),
			"You did not claim the account, so it stays pending until %s.\nTo claim it, open %s %s or run: %s\n",
			expires, pending.ClaimURL, DoNotShareLink, claimCommand)
		if line := ClaimLinkExpiryLine(pending.ClaimLinkExpiresAt); line != "" {
			fmt.Fprintln(cmd.OutOrStdout(), line)
		}
		return nil
	}

	err := claimInline(cmd, d, pending.AccessToken, email)
	if err != nil {
		fmt.Fprintf(errOut, "You did not claim the account. %s\n", strings.TrimSpace(err.Error()))
		fmt.Fprintf(errOut,
			"The account stays pending until %s, and its access token stays in the configuration file. "+
				"To try again, run: %s\n",
			expires, ClaimNewCodeCommand(email))
	}

	return nil
}

// claimInline claims the pending account with the claim steps of ldcli claim.
func claimInline(cmd *cobra.Command, d Deps, token, email string) error {
	baseURI := viper.GetString(cliflags.BaseURIFlag)
	res, err := StartClaim(d, baseURI, token, email, "plaintext")
	if err != nil {
		return err
	}
	for _, line := range NewClaimLinkLines(res) {
		fmt.Fprintln(cmd.ErrOrStderr(), line)
	}
	code, err := PromptForCode(cmd, d.Stdin, email, NoCodeNote)
	if err != nil {
		return err
	}

	return FinishClaim(cmd, d, baseURI, token, email, code, "plaintext")
}

// start asks the server to send the code. It returns false if the server does
// not have the route and the command opened the browser instead.
func start(cmd *cobra.Command, d Deps, email, outputKind string) (bool, error) {
	baseURI := viper.GetString(cliflags.BaseURIFlag)
	err := d.Client.Start(baseURI, signup.StartInput{Email: email, DeviceName: d.DeviceName()})
	if stderrors.Is(err, signup.ErrNotAvailable) {
		fmt.Fprintln(cmd.ErrOrStderr(), "Signup from the terminal is not available on this server. The command opens the signup page in your browser.")
		return false, openSignupPage(cmd, d, outputKind)
	}
	if err != nil {
		return false, ClientError(outputKind, err, "")
	}

	SendEvent(d, "", func(t analytics.Tracker) { t.SendSignupStartedEvent(methodEmailCode) })

	return true, nil
}

func verify(cmd *cobra.Command, d Deps, email, code string, newAccount bool, outputKind string) error {
	baseURI := viper.GetString(cliflags.BaseURIFlag)
	res, err := d.Client.Verify(baseURI, signup.VerifyInput{
		Email:      email,
		Code:       code,
		DeviceName: d.DeviceName(),
		NewAccount: newAccount,
	})
	if stderrors.Is(err, signup.ErrNotAvailable) {
		return NewError(outputKind, "not_available",
			"Signup from the terminal is not available on this server. Open the signup page in your browser.",
			nil)
	}
	if err != nil {
		return ClientError(outputKind, err, fmt.Sprintf("ldcli signup --email %s", email))
	}

	if res.Account == nil {
		rerun := fmt.Sprintf("ldcli signup --email %s --code %s --new-account", email, code)
		return NewError(outputKind, signup.OutcomeDomainMatch,
			fmt.Sprintf("An account for your email domain already exists, so LaunchDarkly did not create an account.\n"+
				"To join the existing account, open %s\n"+
				"To create a new account, run: %s", res.JoinURL, rerun),
			map[string]interface{}{"joinUrl": res.JoinURL, "nextCommand": rerun})
	}

	if err := d.WriteToken(res.Account.AccessToken); err != nil {
		return WriteTokenError("LaunchDarkly created your account", *res.Account, err)
	}
	SendEvent(d, res.Account.AccessToken, func(t analytics.Tracker) { t.SendSignupCompletedEvent(newAccount) })

	WriteAccount(cmd, *res.Account, outputKind, "created",
		"LaunchDarkly created your account. The command wrote your access token to the configuration file.")
	if outputKind != "json" {
		fmt.Fprintln(cmd.OutOrStdout(), "Next step: run `ldcli setup` to add LaunchDarkly to your app.")
	}

	return nil
}

func openSignupPage(cmd *cobra.Command, d Deps, outputKind string) error {
	signupURL, err := url.JoinPath(
		viper.GetString(cliflags.BaseURIFlag),
		"/signup",
	)
	if err != nil {
		return fmt.Errorf("failed to construct signup URL: %w", err)
	}

	if outputKind == "json" {
		WriteJSON(cmd, map[string]interface{}{"status": "browser_opened", "url": signupURL})
	} else {
		fmt.Fprintf(cmd.OutOrStdout(), "Opening your browser to %s to create a new LaunchDarkly account.\n", signupURL)
		fmt.Fprintln(cmd.OutOrStdout(), "If your browser does not open automatically, you can paste the above URL into your browser.")
	}

	err = d.OpenURL(signupURL)
	if err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: failed to open browser automatically: %v\n", err)
	}
	SendEvent(d, "", func(t analytics.Tracker) { t.SendSignupStartedEvent(methodBrowser) })

	return nil
}

func writeCodeSent(cmd *cobra.Command, email, outputKind string) error {
	next := fmt.Sprintf("ldcli signup --email %s --code <code>", email)
	if outputKind == "json" {
		WriteJSON(cmd, map[string]interface{}{"status": "code_sent", "email": email, "nextCommand": next})
		return nil
	}

	fmt.Fprintf(cmd.OutOrStdout(), "Code sent. LaunchDarkly sent a six-digit code to %s.\n", email)
	fmt.Fprintf(cmd.OutOrStdout(), "To finish signup, run: %s\n", next)
	fmt.Fprintln(cmd.OutOrStdout(), "If this email address already has an account, the email tells you to run `ldcli login`.")

	return nil
}

const claimCommand = "ldcli claim --email <address>"

// NewClaimLinkCommand makes a new claim link for the pending account.
const NewClaimLinkCommand = "ldcli claim --link"

// DoNotShareLink follows each claim link that ldcli shows. A claim link gives
// the account to the person who opens it.
const DoNotShareLink = "(do not share this link)"

// ClaimLinkExpiryLine tells when the claim link expires, and how to get a new
// one. It returns "" if the server did not send the expiry.

func ClaimLinkExpiryLine(claimLinkExpiresAt string) string {
	if claimLinkExpiresAt == "" {
		return ""
	}

	return fmt.Sprintf("The claim link expires %s. Run `%s` for a new one.", formatExpiry(claimLinkExpiresAt), NewClaimLinkCommand)
}

func writePending(cmd *cobra.Command, pending signup.PendingAccount, outputKind string) {
	expires := formatExpiry(pending.ExpiresAt)
	warning := fmt.Sprintf(
		"LaunchDarkly deletes this account on %s unless somebody claims it. "+
			"Then the SDK key stops working and your app gets the default values in your code.",
		expires)

	if outputKind == "json" {
		out := map[string]interface{}{
			"status":          "pending",
			"accountId":       pending.AccountID,
			"projectKey":      pending.ProjectKey,
			"environments":    pending.Environments,
			"sdkKey":          pending.SDKKey,
			"claimUrl":        pending.ClaimURL,
			"claimUrlWarning": DoNotShareLink,
			"expiresAt":       pending.ExpiresAt,
			"tokenWritten":    true,
			"warning":         warning,
			"nextCommand":     claimCommand,
		}
		if pending.ClaimLinkExpiresAt != "" {
			out["claimLinkExpiresAt"] = pending.ClaimLinkExpiresAt
			out["newClaimLinkCommand"] = NewClaimLinkCommand
		}
		WriteJSON(cmd, out)
		return
	}

	w := cmd.OutOrStdout()
	fmt.Fprintln(w, "LaunchDarkly created a pending account. The command wrote its access token to the configuration file.")
	envKeys := make([]string, 0, len(pending.Environments))
	for _, env := range pending.Environments {
		envKeys = append(envKeys, env.Key)
	}
	fmt.Fprintf(w, "Account ID: %s\n", pending.AccountID)
	fmt.Fprintf(w, "Project: %s\n", pending.ProjectKey)
	fmt.Fprintf(w, "Environments: %s\n", strings.Join(envKeys, ", "))
	fmt.Fprintf(w, "SDK key (test environment): %s\n", pending.SDKKey)
	fmt.Fprintf(w, "Claim link: %s %s\n", pending.ClaimURL, DoNotShareLink)
	if line := ClaimLinkExpiryLine(pending.ClaimLinkExpiresAt); line != "" {
		fmt.Fprintln(w, line)
	}
	fmt.Fprintf(w, "Account expires: %s\n", expires)
	fmt.Fprintln(w)
	fmt.Fprintf(w, "Warning: %s\n", warning)
	fmt.Fprintf(w, "To claim the account, open the claim link or run: %s\n", claimCommand)
	fmt.Fprintln(w, "Next step: run `ldcli setup` to add LaunchDarkly to your app.")
}

// pendingError gives the error for a failed pending-account request. The
// request has no email address, so the rate-limit message names only the network.
func pendingError(outputKind string, err error) error {
	var apiErr *signup.APIError
	if stderrors.As(err, &apiErr) {
		switch {
		case apiErr.StatusCode == http.StatusTooManyRequests:
			message := "LaunchDarkly got too many requests for pending accounts from this network. Try again later."
			extra := map[string]interface{}{"statusCode": apiErr.StatusCode}
			if apiErr.RetryAfter != "" {
				message = fmt.Sprintf("LaunchDarkly got too many requests for pending accounts from this network. Try again in %s seconds.", apiErr.RetryAfter)
				extra["retryAfter"] = apiErr.RetryAfter
			}
			return NewError(outputKind, signup.CodeRateLimited, message, extra)
		case apiErr.Code == signup.CodeServiceUnavailable || apiErr.StatusCode == http.StatusServiceUnavailable:
			return NewError(outputKind, signup.CodeServiceUnavailable,
				"LaunchDarkly cannot create a pending account now. Try again later, or run `ldcli signup --email <address>`.",
				map[string]interface{}{"statusCode": apiErr.StatusCode})
		}
	}

	return ClientError(outputKind, err, "")
}

// FormatExpiry shows an RFC 3339 time in UTC, as the signup output does.
func FormatExpiry(expiresAt string) string {
	return formatExpiry(expiresAt)
}

// formatExpiry shows an RFC 3339 time in UTC. If the time is not RFC 3339, it shows the value as it is.
func formatExpiry(expiresAt string) string {
	t, err := time.Parse(time.RFC3339, expiresAt)
	if err != nil {
		return expiresAt
	}

	return t.UTC().Format("2006-01-02 15:04 UTC")
}
