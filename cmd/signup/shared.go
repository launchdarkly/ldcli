package signup

import (
	"bufio"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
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
	DeviceName      func() string
	WriteToken      func(string) error
}

// DefaultDeps returns the Deps that the CLI uses.
func DefaultDeps(trackerFn analytics.TrackerFn, client signup.Client) Deps {
	return Deps{
		Client:          client,
		TrackerFn:       trackerFn,
		OpenURL:         browser.OpenURL,
		Stdin:           os.Stdin,
		StdinIsTerminal: func() bool { return term.IsTerminal(int(os.Stdin.Fd())) },
		DeviceName:      login.GetDeviceName,
		WriteToken:      configcmd.WriteAccessToken,
	}
}

// PromptForCode asks for the six-digit code on stderr and reads it from stdin.
func PromptForCode(cmd *cobra.Command, stdin io.Reader, email string) (string, error) {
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
// gives a next step for the errors that the commands know.
func ClientError(outputKind string, err error) error {
	var apiErr *signup.APIError
	if !stderrors.As(err, &apiErr) {
		return NewError(outputKind, "", err.Error(), nil)
	}

	switch apiErr.Code {
	case signup.CodeTrialLimit:
		reason := apiErr.Message
		if reason == "" {
			reason = "This email address has too many trial accounts."
		}
		return NewError(outputKind, apiErr.Code,
			reason+" LaunchDarkly did not create an account. Run `ldcli login` to use an existing account.",
			nil)
	case signup.CodeAccountExists:
		return NewError(outputKind, apiErr.Code,
			"This email address already has a LaunchDarkly account. Run `ldcli login` to use it.",
			nil)
	}

	message := apiErr.Error()
	if outputKind != "json" && apiErr.Code != "" {
		message = fmt.Sprintf("%s (code: %s)", message, apiErr.Code)
	}
	return NewError(outputKind, apiErr.Code, message, map[string]interface{}{"statusCode": apiErr.StatusCode})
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
