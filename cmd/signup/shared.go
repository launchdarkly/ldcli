package signup

import (
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/pkg/browser"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	configcmd "github.com/launchdarkly/ldcli/cmd/config"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/login"
	"github.com/launchdarkly/ldcli/internal/pendingaccount"
	"github.com/launchdarkly/ldcli/internal/signup"
)

// This file has the parts that the signup and claim commands share.

// Deps are the parts of the signup and claim commands that tests replace.
type Deps struct {
	Client          signup.Client
	TrackerFn       analytics.TrackerFn
	OpenURL         func(string) error
	Stdin           io.Reader
	StdinIsTerminal func() bool
	// StdoutIsTerminal is optional. If it is nil, stdout is not a terminal.
	StdoutIsTerminal func() bool
	DeviceName       func() string
	WriteToken       func(string) error
	// SavePending and ClearPending are optional. They keep the record that
	// the stored token is the token of a pending account.
	SavePending  func(token, expiresAt, claimLinkExpiresAt string) error
	ClearPending func()
	// ClearPendingFor is optional. It removes the record only if it is the
	// record of the token, for example after the server rejects that token.
	ClearPendingFor func(token string)
	// PendingExpiresAt is optional. It returns the account expiry that the
	// record of the token has, or "".
	PendingExpiresAt func(token string) string
	// IsPending is optional. It tells if the record says that token is the
	// token of a pending account.
	IsPending func(token string) bool
}

func (d Deps) stdoutIsTerminal() bool {
	return d.StdoutIsTerminal != nil && d.StdoutIsTerminal()
}

func (d Deps) savePending(token, expiresAt, claimLinkExpiresAt string) {
	if d.SavePending != nil {
		// If the record is not written, only the reminder to claim is lost.
		_ = d.SavePending(token, expiresAt, claimLinkExpiresAt)
	}
}

func (d Deps) clearPending() {
	if d.ClearPending != nil {
		d.ClearPending()
	}
}

// DefaultDeps returns the Deps that the CLI uses.
func DefaultDeps(trackerFn analytics.TrackerFn, client signup.Client) Deps {
	return Deps{
		Client:           client,
		TrackerFn:        trackerFn,
		OpenURL:          browser.OpenURL,
		Stdin:            os.Stdin,
		StdinIsTerminal:  func() bool { return term.IsTerminal(int(os.Stdin.Fd())) },
		StdoutIsTerminal: func() bool { return term.IsTerminal(int(os.Stdout.Fd())) },
		DeviceName:       login.GetDeviceName,
		WriteToken:       configcmd.WriteAccessToken,
		SavePending:      SavePendingMarker,
		ClearPending:     ClearPendingMarker,
		ClearPendingFor:  pendingaccount.ClearFor,
		PendingExpiresAt: func(token string) string {
			marker, _ := pendingaccount.For(token)
			return marker.ExpiresAt
		},
		IsPending: func(token string) bool {
			_, ok := pendingaccount.For(token)
			return ok
		},
	}
}

// PromptForCode asks for the six-digit code on stderr and reads it from stdin.
// If note is not empty, the prompt shows it before it asks for the code.
func PromptForCode(cmd *cobra.Command, stdin io.Reader, email, note string) (string, error) {
	fmt.Fprintf(cmd.ErrOrStderr(), "LaunchDarkly sent a six-digit code to %s.\n", email)
	if note != "" {
		fmt.Fprintln(cmd.ErrOrStderr(), note)
	}
	fmt.Fprint(cmd.ErrOrStderr(), "Enter the code: ")
	line, err := ReadLine(stdin)
	if err != nil && line == "" {
		return "", errors.NewError("The command did not get a code.")
	}
	code := strings.TrimSpace(line)
	if code == "" {
		return "", errors.NewError("The command did not get a code.")
	}

	return code, nil
}

// ReadLine reads one line from r. It reads one byte at a time, so that it
// does not read past the line. Then a later prompt can read the next line.
func ReadLine(r io.Reader) (string, error) {
	var b strings.Builder
	buf := make([]byte, 1)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if buf[0] == '\n' {
				return b.String(), nil
			}
			b.WriteByte(buf[0])
		}
		if err != nil {
			return b.String(), err
		}
	}
}

// WriteAccount shows an account that has a new access token. The output never has the token.
func WriteAccount(cmd *cobra.Command, account signup.Account, outputKind, status, headline string) {
	if outputKind == "json" {
		out := map[string]interface{}{
			"status":       status,
			"accountId":    account.AccountID,
			"projectKey":   account.ProjectKey,
			"environments": account.Environments,
			"tokenWritten": true,
		}
		if account.PasswordResetURL != "" {
			out["passwordResetUrl"] = account.PasswordResetURL
		}
		addCredentialsJSON(out, account)
		WriteJSON(cmd, out)
		return
	}

	envKeys := make([]string, 0, len(account.Environments))
	for _, env := range account.Environments {
		envKeys = append(envKeys, env.Key)
	}
	w := cmd.OutOrStdout()
	fmt.Fprintln(w, headline)
	fmt.Fprintf(w, "Account ID: %s\n", account.AccountID)
	fmt.Fprintf(w, "Project: %s\n", account.ProjectKey)
	fmt.Fprintf(w, "Environments: %s\n", strings.Join(envKeys, ", "))
	if account.PasswordResetURL != "" {
		fmt.Fprintf(w, "To set a password for the LaunchDarkly web app, open %s\n", account.PasswordResetURL)
	}
	writeCredentials(w, account)
}

// WriteTokenError is the error when the server returned a token but the command could not write it.
func WriteTokenError(what string, account signup.Account, err error) error {
	msg := fmt.Sprintf("%s, but the command could not write the access token: %v.", what, err)
	if account.PasswordResetURL != "" {
		msg += fmt.Sprintf(" To set a password, open %s. Then run `ldcli login`.", account.PasswordResetURL)
	}

	return errors.NewError(msg)
}

// ClientError turns an error from the signup client into the command error. It
// gives a next step for the errors that the commands know. newCodeCommand is
// the command that sends a new code. It is empty for a request that sends no code.
func ClientError(outputKind string, err error, newCodeCommand string) error {
	var apiErr *signup.APIError
	if !stderrors.As(err, &apiErr) {
		return NewError(outputKind, "", err.Error(), nil)
	}
	code := apiErr.Code

	switch {
	case code == signup.CodePendingClaimed:
		return NewError(outputKind, code, errors.PendingAccountClaimedMessage,
			map[string]interface{}{"statusCode": apiErr.StatusCode, "nextCommand": "ldcli login"})

	case signup.IsTrialLimit(code):
		reason := apiErr.Message
		if reason == "" {
			reason = "This email address has too many trial accounts."
		}
		message := reason + " LaunchDarkly did not create an account."
		if !strings.Contains(reason, "ldcli login") {
			message += " Run `ldcli login` to use an existing account."
		}
		return NewError(outputKind, code, message, nil)

	case code == signup.CodeSSOEnforced:
		return NewError(outputKind, code,
			"Your team uses single sign-on (SSO), so LaunchDarkly did not create an account. "+
				"Sign in to your team's account with SSO in the browser, then run `ldcli login`.",
			nil)

	case apiErr.StatusCode == http.StatusTooManyRequests:
		if code == "" {
			code = signup.CodeRateLimited
		}
		message := "LaunchDarkly got too many signup requests from this network or for this email address."
		if newCodeCommand != "" {
			// A verify route locks out a network for a short time after too many wrong codes.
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
		return NewError(outputKind, code, message, extra)

	case apiErr.StatusCode == http.StatusForbidden:
		return NewError(outputKind, code,
			"LaunchDarkly does not accept new signups now, so the command did not sign you up.",
			map[string]interface{}{"statusCode": apiErr.StatusCode})

	case code == signup.CodeAccountExists:
		return NewError(outputKind, code,
			"This email address already has a LaunchDarkly account, so LaunchDarkly did not create an account. Run `ldcli login` to use it.",
			nil)

	case apiErr.StatusCode == http.StatusConflict:
		return NewError(outputKind, code,
			strings.TrimSuffix(apiErr.Error(), ".")+". LaunchDarkly did not create an account. Run `ldcli login` to use an existing account.",
			map[string]interface{}{"statusCode": apiErr.StatusCode})

	case apiErr.StatusCode == http.StatusBadRequest && (code == "" || signup.IsCodeError(code)) && newCodeCommand != "":
		// A code error from a verify route: wrong, expired, or too many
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
		return NewError(outputKind, code, message, extra)
	}

	message := apiErr.Error()
	if outputKind != "json" && code != "" {
		message = fmt.Sprintf("%s (code: %s)", message, code)
	}
	return NewError(outputKind, code, message, map[string]interface{}{"statusCode": apiErr.StatusCode})
}

// NewError makes an error that the root command prints. For JSON output
// the error is a JSON object, so an agent can read the code and the next step.
func NewError(outputKind, code, message string, extra map[string]interface{}) error {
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

// WriteJSON writes v to stdout as one line of JSON.
func WriteJSON(cmd *cobra.Command, v interface{}) {
	fmt.Fprint(cmd.OutOrStdout(), marshalJSON(v))
}

// marshalJSON does not escape "<" and ">", because a next command can have "<code>" in it.
func marshalJSON(v interface{}) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)

	return b.String()
}

// SendEvent sends one analytics event and waits for it. The root command
// waits only for its own tracker, so the event would be lost without the wait.
// If accessToken is empty, the event uses the token of the command.
func SendEvent(d Deps, accessToken string, send func(analytics.Tracker)) {
	if accessToken == "" {
		accessToken = viper.GetString(cliflags.AccessTokenFlag)
	}
	tracker := d.TrackerFn(
		accessToken,
		viper.GetString(cliflags.BaseURIFlag),
		viper.GetBool(cliflags.AnalyticsOptOut),
	)
	send(tracker)
	tracker.Wait()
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
