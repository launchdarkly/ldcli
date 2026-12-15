package signup

import (
	"bufio"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/pkg/browser"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"

	cmdAnalytics "github.com/launchdarkly/ldcli/cmd/analytics"
	"github.com/launchdarkly/ldcli/cmd/cliflags"
	configcmd "github.com/launchdarkly/ldcli/cmd/config"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/login"
	"github.com/launchdarkly/ldcli/internal/signup"
)

const (
	emailFlag      = "email"
	codeFlag       = "code"
	newAccountFlag = "new-account"

	methodEmailCode = "email_code"
	methodBrowser   = "browser"
)

const long = `Create a new LaunchDarkly account.

With no flags, the command opens the signup page in your browser.

With --email, the command signs you up from the terminal in two steps:

  1. ldcli signup --email <address>
     LaunchDarkly sends a six-digit code to the email address.
  2. ldcli signup --email <address> --code <code>
     LaunchDarkly creates the account. The command writes an access token
     with the Owner role to the configuration file.

If stdin is a terminal, step 1 asks for the code and then does step 2.

If your email domain matches an existing account, step 2 creates nothing.
The command shows a link to join that account. To create a new account,
run step 2 again with --new-account.

If an access token is already set, the command does not sign you up.
Run ldcli login to use your existing account.`

// deps are the parts of the command that tests replace.
type deps struct {
	client          signup.Client
	trackerFn       analytics.TrackerFn
	openURL         func(string) error
	stdin           io.Reader
	stdinIsTerminal func() bool
	deviceName      func() string
	writeToken      func(string) error
}

func NewSignupCmd(analyticsTrackerFn analytics.TrackerFn, client signup.Client) *cobra.Command {
	return newSignupCmd(deps{
		client:          client,
		trackerFn:       analyticsTrackerFn,
		openURL:         browser.OpenURL,
		stdin:           os.Stdin,
		stdinIsTerminal: func() bool { return term.IsTerminal(int(os.Stdin.Fd())) },
		deviceName:      login.GetDeviceName,
		writeToken:      configcmd.WriteAccessToken,
	})
}

func newSignupCmd(d deps) *cobra.Command {
	cmd := &cobra.Command{
		Long: long,
		PreRun: func(cmd *cobra.Command, args []string) {
			d.trackerFn(
				viper.GetString(cliflags.AccessTokenFlag),
				viper.GetString(cliflags.BaseURIFlag),
				viper.GetBool(cliflags.AnalyticsOptOut),
			).SendCommandRunEvent(cmdAnalytics.CmdRunEventProperties(cmd, "signup", nil))
		},
		RunE:  run(d),
		Short: "Create a new LaunchDarkly account",
		Use:   "signup",
		Example: `  ldcli signup --email dev@example.com
  ldcli signup --email dev@example.com --code 123456
  ldcli signup --email dev@example.com --code 123456 --new-account`,
	}

	cmd.Flags().String(emailFlag, "", "Sign up from the terminal with this email address. LaunchDarkly sends a six-digit code to it.")
	cmd.Flags().String(codeFlag, "", "The six-digit code from the email. Use it with --email.")
	cmd.Flags().Bool(newAccountFlag, false, "Create a new account even if your email domain matches an existing account. Use it with --code.")

	return cmd
}

func run(d deps) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		email, _ := cmd.Flags().GetString(emailFlag)
		code, _ := cmd.Flags().GetString(codeFlag)
		newAccount, _ := cmd.Flags().GetBool(newAccountFlag)
		email = strings.TrimSpace(email)
		code = strings.TrimSpace(code)
		outputKind := cliflags.GetOutputKind(cmd)

		if email == "" {
			if code != "" || newAccount {
				return errors.NewError("--code and --new-account need --email.")
			}
			// Stage 1 keeps the browser signup when there is no email.
			return openSignupPage(cmd, d, "plaintext")
		}

		if viper.GetString(cliflags.AccessTokenFlag) != "" {
			return newSignupError(outputKind, "access_token_set",
				"An access token is already set, so the command did not sign you up. "+
					"Run `ldcli login` to use your existing account. "+
					"To sign up, remove the token from the configuration file, LD_ACCESS_TOKEN, and --access-token.",
				nil)
		}

		if code == "" {
			sent, err := start(cmd, d, email, outputKind)
			if err != nil || !sent {
				return err
			}
			if !d.stdinIsTerminal() {
				if newAccount {
					return errors.NewError("--new-account needs --code when stdin is not a terminal.")
				}
				return writeCodeSent(cmd, email, outputKind)
			}
			code, err = promptForCode(cmd, d.stdin, email)
			if err != nil {
				return err
			}
		}

		return verify(cmd, d, email, code, newAccount, outputKind)
	}
}

// start asks the server to send the code. It returns false if the server does
// not have the route and the command opened the browser instead.
func start(cmd *cobra.Command, d deps, email, outputKind string) (bool, error) {
	baseURI := viper.GetString(cliflags.BaseURIFlag)
	err := d.client.Start(baseURI, signup.StartInput{Email: email, DeviceName: d.deviceName()})
	if stderrors.Is(err, signup.ErrNotAvailable) {
		fmt.Fprintln(cmd.ErrOrStderr(), "Signup from the terminal is not available on this server. The command opens the signup page in your browser.")
		return false, openSignupPage(cmd, d, outputKind)
	}
	if err != nil {
		return false, apiError(outputKind, err, "")
	}

	sendTrackerEvent(d, "", func(t analytics.Tracker) { t.SendSignupStartedEvent(methodEmailCode) })

	return true, nil
}

func verify(cmd *cobra.Command, d deps, email, code string, newAccount bool, outputKind string) error {
	baseURI := viper.GetString(cliflags.BaseURIFlag)
	res, err := d.client.Verify(baseURI, signup.VerifyInput{
		Email:      email,
		Code:       code,
		DeviceName: d.deviceName(),
		NewAccount: newAccount,
	})
	if stderrors.Is(err, signup.ErrNotAvailable) {
		return newSignupError(outputKind, "not_available",
			"Signup from the terminal is not available on this server. Run `ldcli signup` with no flags to sign up in your browser.",
			nil)
	}
	if err != nil {
		return apiError(outputKind, err, fmt.Sprintf("ldcli signup --email %s", email))
	}

	if res.Account == nil {
		rerun := fmt.Sprintf("ldcli signup --email %s --code %s --new-account", email, code)
		return newSignupError(outputKind, signup.OutcomeDomainMatch,
			fmt.Sprintf("An account for your email domain already exists, so LaunchDarkly did not create an account.\n"+
				"To join the existing account, open %s\n"+
				"To create a new account, run: %s", res.JoinURL, rerun),
			map[string]interface{}{"joinUrl": res.JoinURL, "nextCommand": rerun})
	}

	if err := d.writeToken(res.Account.AccessToken); err != nil {
		msg := fmt.Sprintf("LaunchDarkly created your account, but the command could not write the access token: %v.", err)
		if res.Account.PasswordResetURL != "" {
			msg += fmt.Sprintf(" To set a password, open %s. Then run `ldcli login`.", res.Account.PasswordResetURL)
		}
		return errors.NewError(msg)
	}
	sendTrackerEvent(d, res.Account.AccessToken, func(t analytics.Tracker) { t.SendSignupCompletedEvent(newAccount) })

	return writeCreated(cmd, *res.Account, outputKind)
}

func promptForCode(cmd *cobra.Command, stdin io.Reader, email string) (string, error) {
	fmt.Fprintf(cmd.ErrOrStderr(), "LaunchDarkly sent a six-digit code to %s.\nEnter the code: ", email)
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", errors.NewError("The command did not get a code.")
	}
	code := strings.TrimSpace(line)
	if code == "" {
		return "", errors.NewError("The command did not get a code.")
	}

	return code, nil
}

func openSignupPage(cmd *cobra.Command, d deps, outputKind string) error {
	signupURL, err := url.JoinPath(
		viper.GetString(cliflags.BaseURIFlag),
		"/signup",
	)
	if err != nil {
		return fmt.Errorf("failed to construct signup URL: %w", err)
	}

	if outputKind == "json" {
		writeJSON(cmd, map[string]interface{}{"status": "browser_opened", "url": signupURL})
	} else {
		fmt.Fprintf(cmd.OutOrStdout(), "Opening your browser to %s to create a new LaunchDarkly account.\n", signupURL)
		fmt.Fprintln(cmd.OutOrStdout(), "If your browser does not open automatically, you can paste the above URL into your browser.")
	}

	err = d.openURL(signupURL)
	if err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: failed to open browser automatically: %v\n", err)
	}
	sendTrackerEvent(d, "", func(t analytics.Tracker) { t.SendSignupStartedEvent(methodBrowser) })

	return nil
}

func writeCodeSent(cmd *cobra.Command, email, outputKind string) error {
	next := fmt.Sprintf("ldcli signup --email %s --code <code>", email)
	if outputKind == "json" {
		writeJSON(cmd, map[string]interface{}{"status": "code_sent", "email": email, "nextCommand": next})
		return nil
	}

	fmt.Fprintf(cmd.OutOrStdout(), "Code sent. LaunchDarkly sent a six-digit code to %s.\n", email)
	fmt.Fprintf(cmd.OutOrStdout(), "To finish signup, run: %s\n", next)
	fmt.Fprintln(cmd.OutOrStdout(), "If this email address already has an account, the email tells you to run `ldcli login`.")

	return nil
}

func writeCreated(cmd *cobra.Command, account signup.Account, outputKind string) error {
	envKeys := make([]string, 0, len(account.Environments))
	for _, env := range account.Environments {
		envKeys = append(envKeys, env.Key)
	}

	if outputKind == "json" {
		out := map[string]interface{}{
			"status":       "created",
			"accountId":    account.AccountID,
			"projectKey":   account.ProjectKey,
			"environments": account.Environments,
			"tokenWritten": true,
		}
		if account.PasswordResetURL != "" {
			out["passwordResetUrl"] = account.PasswordResetURL
		}
		writeJSON(cmd, out)
		return nil
	}

	w := cmd.OutOrStdout()
	fmt.Fprintln(w, "LaunchDarkly created your account. The command wrote your access token to the configuration file.")
	fmt.Fprintf(w, "Account ID: %s\n", account.AccountID)
	fmt.Fprintf(w, "Project: %s\n", account.ProjectKey)
	fmt.Fprintf(w, "Environments: %s\n", strings.Join(envKeys, ", "))
	if account.PasswordResetURL != "" {
		fmt.Fprintf(w, "To set a password for the LaunchDarkly web app, open %s\n", account.PasswordResetURL)
	}
	fmt.Fprintln(w, "Next step: run `ldcli setup` to add LaunchDarkly to your app.")

	return nil
}

// apiError turns an error from the signup client into the command error. It
// gives a next step for the errors that the command knows. newCodeCommand is
// the command that sends a new code. It is empty for the start request.
func apiError(outputKind string, err error, newCodeCommand string) error {
	var apiErr *signup.APIError
	if !stderrors.As(err, &apiErr) {
		return newSignupError(outputKind, "", err.Error(), nil)
	}
	code := apiErr.Code

	switch {
	case signup.IsTrialLimit(code):
		reason := apiErr.Message
		if reason == "" {
			reason = "This email address has too many trial accounts."
		}
		message := reason + " LaunchDarkly did not create an account."
		if !strings.Contains(reason, "ldcli login") {
			message += " Run `ldcli login` to use an existing account."
		}
		return newSignupError(outputKind, code, message, nil)

	case code == signup.CodeSSOEnforced:
		return newSignupError(outputKind, code,
			"Your team uses single sign-on (SSO), so LaunchDarkly did not create an account. "+
				"Sign in to your team's account with SSO in the browser, then run `ldcli login`.",
			nil)

	case apiErr.StatusCode == http.StatusTooManyRequests:
		if code == "" {
			code = signup.CodeRateLimited
		}
		message := "LaunchDarkly got too many signup requests from this network or for this email address."
		if newCodeCommand != "" {
			// The verify route locks out a network for a short time after too many wrong codes.
			message = "LaunchDarkly got too many verify requests from this network. " +
				"Too many wrong codes from one network cause a short lockout."
		}
		extra := map[string]interface{}{"statusCode": apiErr.StatusCode}
		switch {
		case apiErr.RetryAfter != "":
			message += fmt.Sprintf(" Try again in %s seconds.", apiErr.RetryAfter)
			extra["retryAfter"] = apiErr.RetryAfter
		case newCodeCommand != "":
			message += " Wait one minute, then try again."
		default:
			message += " Try again later."
		}
		return newSignupError(outputKind, code, message, extra)

	case apiErr.StatusCode == http.StatusForbidden:
		return newSignupError(outputKind, code,
			"LaunchDarkly does not accept new signups now, so the command did not sign you up.",
			map[string]interface{}{"statusCode": apiErr.StatusCode})

	case code == signup.CodeAccountExists:
		return newSignupError(outputKind, code,
			"This email address already has a LaunchDarkly account, so LaunchDarkly did not create an account. Run `ldcli login` to use it.",
			nil)

	case apiErr.StatusCode == http.StatusConflict:
		return newSignupError(outputKind, code,
			strings.TrimSuffix(apiErr.Error(), ".")+". LaunchDarkly did not create an account. Run `ldcli login` to use an existing account.",
			map[string]interface{}{"statusCode": apiErr.StatusCode})

	case apiErr.StatusCode == http.StatusBadRequest && (code == "" || signup.IsCodeError(code)) && newCodeCommand != "":
		// A code error from the verify route: wrong, expired, or too many
		// attempts. If the server sends no code, the attempts tell them apart.
		message := apiErr.Error()
		extra := map[string]interface{}{"statusCode": apiErr.StatusCode}
		if apiErr.AttemptsRemaining != nil {
			extra["attemptsRemaining"] = *apiErr.AttemptsRemaining
		}
		canRetry := code == "" || code == signup.CodeInvalidCode
		if canRetry && apiErr.AttemptsRemaining != nil && *apiErr.AttemptsRemaining > 0 {
			message += fmt.Sprintf(" Attempts left: %d.", *apiErr.AttemptsRemaining)
		} else {
			message = withoutNewCodeRequest(message) + " To get a new code, run: " + newCodeCommand
			extra["nextCommand"] = newCodeCommand
		}
		if code == "" {
			code = signup.CodeInvalidCode
		}
		return newSignupError(outputKind, code, message, extra)
	}

	message := apiErr.Error()
	if outputKind != "json" && code != "" {
		message = fmt.Sprintf("%s (code: %s)", message, code)
	}
	return newSignupError(outputKind, code, message, map[string]interface{}{"statusCode": apiErr.StatusCode})
}

// withoutNewCodeRequest removes the server sentence "Please request a new
// code." because the command adds its own sentence with the command to run.
func withoutNewCodeRequest(message string) string {
	trimmed := strings.TrimSpace(message)
	for _, sentence := range []string{"Please request a new code.", "Request a new code."} {
		if strings.HasSuffix(strings.ToLower(trimmed), strings.ToLower(sentence)) {
			return strings.TrimSpace(trimmed[:len(trimmed)-len(sentence)])
		}
	}

	return trimmed
}

// newSignupError makes an error that the root command prints. For JSON output
// the error is a JSON object, so an agent can read the code and the next step.
func newSignupError(outputKind, code, message string, extra map[string]interface{}) error {
	if outputKind == "json" {
		out := map[string]interface{}{"message": message}
		if code != "" {
			out["code"] = code
		}
		for k, v := range extra {
			out[k] = v
		}
		return errors.NewError(strings.TrimSpace(marshalJSON(out)))
	}

	return errors.NewError(message)
}

func writeJSON(cmd *cobra.Command, v interface{}) {
	fmt.Fprint(cmd.OutOrStdout(), marshalJSON(v))
}

// marshalJSON does not escape "<" and ">", because the next command has "<code>" in it.
func marshalJSON(v interface{}) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)

	return b.String()
}

// sendTrackerEvent sends one signup event and waits for it. The root command
// waits only for its own tracker, so the event would be lost without the wait.
func sendTrackerEvent(d deps, accessToken string, send func(analytics.Tracker)) {
	if accessToken == "" {
		accessToken = viper.GetString(cliflags.AccessTokenFlag)
	}
	tracker := d.trackerFn(
		accessToken,
		viper.GetString(cliflags.BaseURIFlag),
		viper.GetBool(cliflags.AnalyticsOptOut),
	)
	send(tracker)
	tracker.Wait()
}
