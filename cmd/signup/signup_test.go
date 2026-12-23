package signup

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/signup"
)

const (
	baseURI = "https://app.example.com"
	email   = "dev@example.com"
)

type harness struct {
	client   *signup.MockClient
	tracker  *analytics.MockTracker
	opened   []string
	token    string
	stdin    string
	terminal bool
	output   string
	setToken string
	// stdoutTerminal is true if stdout is a terminal. The claim prompt needs it.
	stdoutTerminal bool
	saved          []string
	cleared        int
}

type result struct {
	stdout string
	stderr string
	err    error
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	client := &signup.MockClient{}
	client.Test(t)
	tracker := &analytics.MockTracker{}
	tracker.On("sendEvent", mock.Anything, mock.Anything)

	return &harness{client: client, tracker: tracker, output: "plaintext"}
}

func (h *harness) run(t *testing.T, args ...string) result {
	t.Helper()
	viper.Set(cliflags.BaseURIFlag, baseURI)
	viper.Set(cliflags.OutputFlag, h.output)
	if h.setToken != "" {
		viper.Set(cliflags.AccessTokenFlag, h.setToken)
	}

	cmd := newSignupCmd(Deps{
		Client:           h.client,
		TrackerFn:        func(string, string, bool) analytics.Tracker { return h.tracker },
		OpenURL:          func(u string) error { h.opened = append(h.opened, u); return nil },
		Stdin:            strings.NewReader(h.stdin),
		StdinIsTerminal:  func() bool { return h.terminal },
		StdoutIsTerminal: func() bool { return h.stdoutTerminal },
		DeviceName:       func() string { return "laptop" },
		WriteToken:       func(token string) error { h.token = token; return nil },
		SavePending: func(token, expiresAt, claimLinkExpiresAt string) error {
			h.saved = append(h.saved, strings.TrimSpace(token+" "+expiresAt+" "+claimLinkExpiresAt))
			return nil
		},
		ClearPending: func() { h.cleared++ },
	})
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	err := cmd.Execute()
	h.client.AssertExpectations(t)

	return result{stdout: stdout.String(), stderr: stderr.String(), err: err}
}

// events returns the names of the signup events that the command sent.
func (h *harness) events() []string {
	var names []string
	for _, c := range h.tracker.Calls {
		name := c.Arguments.String(0)
		if strings.HasPrefix(name, "CLI Signup") {
			names = append(names, name)
		}
	}
	return names
}

var createdAccount = signup.VerifyResult{Account: &signup.Account{
	AccessToken:      "api-secret",
	AccountID:        "acct-1",
	ProjectKey:       "default",
	Environments:     []signup.Environment{{Key: "test"}, {Key: "production"}},
	PasswordResetURL: "https://app.example.com/reset/abc",
}}

func startInput() signup.StartInput {
	return signup.StartInput{Email: email, DeviceName: "laptop"}
}

func verifyInput(code string, newAccount bool) signup.VerifyInput {
	return signup.VerifyInput{Email: email, Code: code, DeviceName: "laptop", NewAccount: newAccount}
}

func TestSignupHelp(t *testing.T) {
	cmd := NewSignupCmd(analytics.NoopClientFn{}.Tracker(), &signup.MockClient{})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--help"})

	require.NoError(t, cmd.Execute())
	assert.Equal(t, "signup", cmd.Use)
	assert.Equal(t, "Create a new LaunchDarkly account", cmd.Short)
	assert.Contains(t, out.String(), "--email")
	assert.Contains(t, out.String(), "--code")
	assert.Contains(t, out.String(), "--new-account")
	assert.Contains(t, out.String(), "ldcli signup --email <address> --code <code>")
	assert.Contains(t, out.String(), "ldcli claim --email <address>")
}

var pendingAccount = signup.PendingAccount{
	AccessToken:  "api-pending",
	SDKKey:       "sdk-123",
	ClaimURL:     "https://app.example.com/claim/tok",
	ExpiresAt:    "2026-12-22T10:00:00Z",
	AccountID:    "acct-9",
	ProjectKey:   "default",
	Environments: []signup.Environment{{Key: "test", Name: "Test", ClientSideID: "cs-test"}, {Key: "production", Name: "Production"}},
}

func TestSignupPending(t *testing.T) {
	t.Run("creates a pending account and writes the token", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("CreatePending", baseURI, signup.PendingInput{DeviceName: "laptop"}).Return(pendingAccount, nil).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		assert.Equal(t, "api-pending", h.token)
		assert.Contains(t, r.stdout, "LaunchDarkly created a pending account.")
		assert.Contains(t, r.stdout, "Account ID: acct-9")
		assert.Contains(t, r.stdout, "Project: default")
		assert.Contains(t, r.stdout, "Environments: test, production")
		assert.Contains(t, r.stdout, "SDK key (test environment): sdk-123")
		assert.Contains(t, r.stdout, "Claim link: https://app.example.com/claim/tok")
		assert.Contains(t, r.stdout, "Account expires: 2026-12-22 10:00 UTC")
		assert.Contains(t, r.stdout, "LaunchDarkly deletes this account on 2026-12-22 10:00 UTC unless somebody claims it.")
		assert.Contains(t, r.stdout, "default values in your code")
		assert.Contains(t, r.stdout, "ldcli claim --email <address>")
		assert.NotContains(t, r.stdout, "api-pending")
		assert.Empty(t, h.opened)
		assert.Equal(t, []string{"CLI Signup Started"}, h.events())
		started := h.tracker.Calls[len(h.tracker.Calls)-1]
		assert.Equal(t, "pending", started.Arguments.Get(1).(map[string]interface{})["method"])
	})

	t.Run("writes JSON with no token in it", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("CreatePending", baseURI, signup.PendingInput{DeviceName: "laptop"}).Return(pendingAccount, nil).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.stdout), &out))
		assert.Equal(t, "pending", out["status"])
		assert.Equal(t, "sdk-123", out["sdkKey"])
		assert.Equal(t, "acct-9", out["accountId"])
		assert.Equal(t, "default", out["projectKey"])
		assert.Len(t, out["environments"], 2)
		assert.Equal(t, "https://app.example.com/claim/tok", out["claimUrl"])
		assert.Equal(t, DoNotShareLink, out["claimUrlWarning"])
		assert.Equal(t, "2026-12-22T10:00:00Z", out["expiresAt"])
		assert.Equal(t, "ldcli claim --email <address>", out["nextCommand"])
		assert.Contains(t, out["warning"], "deletes this account")
		assert.NotContains(t, r.stdout, "api-pending")
	})

	t.Run("shows an expiry that is not RFC 3339 as it is", func(t *testing.T) {
		h := newHarness(t)
		odd := pendingAccount
		odd.ExpiresAt = "in 7 days"
		h.client.On("CreatePending", baseURI, mock.Anything).Return(odd, nil).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		assert.Contains(t, r.stdout, "Account expires: in 7 days")
	})

	t.Run("opens the browser when the server returns 404", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("CreatePending", baseURI, mock.Anything).Return(signup.PendingAccount{}, signup.ErrNotAvailable).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		assert.Equal(t, []string{baseURI + "/signup"}, h.opened)
		assert.Contains(t, r.stderr, "Pending accounts are not available on this server.")
		assert.Contains(t, r.stdout, "Opening your browser to https://app.example.com/signup")
		assert.Empty(t, h.token)
		assert.Equal(t, []string{"CLI Signup Started"}, h.events())
	})

	t.Run("refuses when an access token is set", func(t *testing.T) {
		h := newHarness(t)
		h.setToken = "existing-token"

		r := h.run(t)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "An access token is already set")
		assert.Contains(t, r.err.Error(), "ldcli login")
		h.client.AssertNotCalled(t, "CreatePending", mock.Anything, mock.Anything)
	})

	t.Run("explains the rate limit", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("CreatePending", baseURI, mock.Anything).
			Return(signup.PendingAccount{}, &signup.APIError{StatusCode: 429, Code: "rate_limited", Message: "Too many requests"}).Once()

		r := h.run(t)

		assert.EqualError(t, r.err, "LaunchDarkly got too many requests for pending accounts from this network. Try again later.")
		assert.NotContains(t, r.err.Error(), "email address")
		assert.Empty(t, h.token)
	})

	t.Run("gives the Retry-After time of the rate limit", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("CreatePending", baseURI, mock.Anything).
			Return(signup.PendingAccount{}, &signup.APIError{StatusCode: 429, Code: signup.CodeRateLimited, RetryAfter: "3600"}).Once()

		r := h.run(t)

		require.Error(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.err.Error()), &out))
		assert.Equal(t, "rate_limited", out["code"])
		assert.Equal(t, "3600", out["retryAfter"])
		assert.Contains(t, out["message"], "Try again in 3600 seconds.")
	})

	t.Run("explains a 503 service_unavailable", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("CreatePending", baseURI, mock.Anything).
			Return(signup.PendingAccount{}, &signup.APIError{StatusCode: 503, Code: signup.CodeServiceUnavailable,
				Message: "Pending accounts can't be created right now. Try again later."}).Once()

		r := h.run(t)

		assert.EqualError(t, r.err, "LaunchDarkly cannot create a pending account now. Try again later, or run `ldcli signup --email <address>`.")
		assert.Empty(t, h.token)
	})
}

func TestSignupCodeWithoutEmail(t *testing.T) {
	h := newHarness(t)

	r := h.run(t, "--code", "123456")

	assert.ErrorContains(t, r.err, "need --email")
	assert.Empty(t, h.opened)
}

func TestSignupStart(t *testing.T) {
	t.Run("sends the code and exits when stdin is not a terminal", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Start", baseURI, startInput()).Return(nil).Once()

		r := h.run(t, "--email", email)

		require.NoError(t, r.err)
		assert.Contains(t, r.stdout, "Code sent.")
		assert.Contains(t, r.stdout, "ldcli signup --email dev@example.com --code <code>")
		assert.Contains(t, r.stdout, "ldcli login")
		assert.Equal(t, []string{"CLI Signup Started"}, h.events())
		assert.Empty(t, h.token)
		h.client.AssertNotCalled(t, "Verify", mock.Anything, mock.Anything)
	})

	t.Run("writes JSON when the output is json", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("Start", baseURI, startInput()).Return(nil).Once()

		r := h.run(t, "--email", email)

		require.NoError(t, r.err)
		assert.JSONEq(t, `{"status":"code_sent","email":"dev@example.com","nextCommand":"ldcli signup --email dev@example.com --code <code>"}`, r.stdout)
	})

	t.Run("opens the browser when the server returns 404", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Start", baseURI, startInput()).Return(signup.ErrNotAvailable).Once()

		r := h.run(t, "--email", email)

		require.NoError(t, r.err)
		assert.Equal(t, []string{baseURI + "/signup"}, h.opened)
		assert.Contains(t, r.stderr, "not available on this server")
		assert.Contains(t, r.stdout, "Opening your browser")
		assert.Equal(t, []string{"CLI Signup Started"}, h.events())
		assert.Equal(t, "browser", h.tracker.Calls[len(h.tracker.Calls)-1].Arguments.Get(1).(map[string]interface{})["method"])
	})

	t.Run("refuses when an access token is set", func(t *testing.T) {
		h := newHarness(t)
		h.setToken = "existing-token"

		r := h.run(t, "--email", email)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "An access token is already set")
		assert.Contains(t, r.err.Error(), "ldcli login")
		h.client.AssertNotCalled(t, "Start", mock.Anything, mock.Anything)
	})

	t.Run("refuses with --code when an access token is set", func(t *testing.T) {
		h := newHarness(t)
		h.setToken = "existing-token"

		r := h.run(t, "--email", email, "--code", "123456")

		assert.ErrorContains(t, r.err, "ldcli login")
		h.client.AssertNotCalled(t, "Verify", mock.Anything, mock.Anything)
	})

	t.Run("explains the rate limit", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Start", baseURI, startInput()).
			Return(&signup.APIError{StatusCode: 429, Code: signup.CodeRateLimited, Message: "Too many requests"}).Once()

		r := h.run(t, "--email", email)

		assert.EqualError(t, r.err, "LaunchDarkly got too many signup requests from this network or for this email address. Try again later.")
		assert.Empty(t, h.events())
	})

	t.Run("gives the Retry-After time of the rate limit in JSON", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("Start", baseURI, startInput()).
			Return(&signup.APIError{StatusCode: 429, Code: signup.CodeRateLimited, RetryAfter: "120"}).Once()

		r := h.run(t, "--email", email)

		require.Error(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.err.Error()), &out))
		assert.Equal(t, "rate_limited", out["code"])
		assert.Equal(t, "120", out["retryAfter"])
		assert.Contains(t, out["message"], "Try again in 120 seconds.")
	})

	t.Run("explains an SSO domain", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Start", baseURI, startInput()).
			Return(&signup.APIError{StatusCode: 409, Code: signup.CodeSSOEnforced, Message: "Your team uses single sign-on (SSO)."}).Once()

		r := h.run(t, "--email", email)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "Your team uses single sign-on (SSO)")
		assert.Contains(t, r.err.Error(), "ldcli login")
		assert.Empty(t, h.events())
	})

	t.Run("explains that signups are turned off", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Start", baseURI, startInput()).
			Return(&signup.APIError{StatusCode: 403, Code: "forbidden", Message: "You do not have permission to perform this operation"}).Once()

		r := h.run(t, "--email", email)

		assert.EqualError(t, r.err, "LaunchDarkly does not accept new signups now, so the command did not sign you up.")
	})

	t.Run("shows the server error for an invalid email address", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Start", baseURI, signup.StartInput{Email: "not-an-email", DeviceName: "laptop"}).
			Return(&signup.APIError{StatusCode: 400, Code: "invalid_request", Message: "Invalid email address"}).Once()

		r := h.run(t, "--email", "not-an-email")

		assert.EqualError(t, r.err, "Invalid email address (code: invalid_request)")
	})

	t.Run("asks for the code when stdin is a terminal", func(t *testing.T) {
		h := newHarness(t)
		h.terminal = true
		h.stdin = " 654321 \n"
		h.client.On("Start", baseURI, startInput()).Return(nil).Once()
		h.client.On("Verify", baseURI, verifyInput("654321", false)).Return(createdAccount, nil).Once()

		r := h.run(t, "--email", email)

		require.NoError(t, r.err)
		assert.Contains(t, r.stderr, "Enter the code:")
		assert.Equal(t, "api-secret", h.token)
		assert.Equal(t, []string{"CLI Signup Started", "CLI Signup Completed"}, h.events())
	})

	t.Run("fails when the terminal gives no code", func(t *testing.T) {
		h := newHarness(t)
		h.terminal = true
		h.stdin = "\n"
		h.client.On("Start", baseURI, startInput()).Return(nil).Once()

		r := h.run(t, "--email", email)

		assert.ErrorContains(t, r.err, "did not get a code")
		h.client.AssertNotCalled(t, "Verify", mock.Anything, mock.Anything)
	})

	t.Run("needs --code for --new-account when stdin is not a terminal", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Start", baseURI, startInput()).Return(nil).Once()

		r := h.run(t, "--email", email, "--new-account")

		assert.ErrorContains(t, r.err, "--new-account needs --code")
	})
}

func TestSignupVerify(t *testing.T) {
	t.Run("writes the token and shows the account", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Verify", baseURI, verifyInput("123456", false)).Return(createdAccount, nil).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.NoError(t, r.err)
		assert.Equal(t, "api-secret", h.token)
		assert.Contains(t, r.stdout, "LaunchDarkly created your account.")
		assert.Contains(t, r.stdout, "Account ID: acct-1")
		assert.Contains(t, r.stdout, "Environments: test, production")
		assert.Contains(t, r.stdout, "https://app.example.com/reset/abc")
		assert.Contains(t, r.stdout, "ldcli setup")
		assert.NotContains(t, r.stdout, "api-secret")
		assert.Equal(t, []string{"CLI Signup Completed"}, h.events())
		h.client.AssertNotCalled(t, "Start", mock.Anything, mock.Anything)
	})

	t.Run("writes JSON with no token in it", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("Verify", baseURI, verifyInput("123456", true)).Return(createdAccount, nil).Once()

		r := h.run(t, "--email", email, "--code", "123456", "--new-account")

		require.NoError(t, r.err)
		assert.JSONEq(t, `{
			"status": "created",
			"accountId": "acct-1",
			"projectKey": "default",
			"environments": [{"key": "test"}, {"key": "production"}],
			"passwordResetUrl": "https://app.example.com/reset/abc",
			"tokenWritten": true
		}`, r.stdout)
		completed := h.tracker.Calls[len(h.tracker.Calls)-1]
		assert.Equal(t, "CLI Signup Completed", completed.Arguments.String(0))
		assert.Equal(t, true, completed.Arguments.Get(1).(map[string]interface{})["newAccount"])
	})

	t.Run("shows the join link and the rerun on a domain match", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Verify", baseURI, verifyInput("123456", false)).
			Return(signup.VerifyResult{JoinURL: "https://app.example.com/join/xyz"}, nil).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "https://app.example.com/join/xyz")
		assert.Contains(t, r.err.Error(), "ldcli signup --email dev@example.com --code 123456 --new-account")
		assert.Empty(t, h.token)
		assert.Empty(t, h.events())
	})

	t.Run("writes a JSON error on a domain match", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("Verify", baseURI, verifyInput("123456", false)).
			Return(signup.VerifyResult{JoinURL: "https://app.example.com/join/xyz"}, nil).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.Error(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.err.Error()), &out))
		assert.Equal(t, "domain_match", out["code"])
		assert.Equal(t, "https://app.example.com/join/xyz", out["joinUrl"])
		assert.Equal(t, "ldcli signup --email dev@example.com --code 123456 --new-account", out["nextCommand"])
	})

	t.Run("gives the reason and points to login on the trial limit", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Verify", baseURI, verifyInput("123456", false)).
			Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 403, Code: signup.CodeTrialLimit, Message: "You have reached the trial account limit."}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "You have reached the trial account limit.")
		assert.Contains(t, r.err.Error(), "ldcli login")
		assert.Empty(t, h.token)
	})

	t.Run("accepts the old trial-limit code", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Verify", baseURI, verifyInput("123456", false)).
			Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 403, Code: signup.CodeTrialLimitOld, Message: "You have reached the trial account limit."}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "LaunchDarkly did not create an account.")
		assert.Contains(t, r.err.Error(), "ldcli login")
		assert.NotContains(t, r.err.Error(), "does not accept new signups")
	})

	t.Run("points to login for account_exists", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("Verify", baseURI, verifyInput("123456", false)).
			Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 409, Code: signup.CodeAccountExists,
				Message: "This email address already has a LaunchDarkly account. Run ldcli login to use it."}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.Error(t, r.err)
		assert.JSONEq(t, `{"code":"account_exists","message":"This email address already has a LaunchDarkly account, so LaunchDarkly did not create an account. Run `+"`ldcli login`"+` to use it."}`, r.err.Error())
		assert.Empty(t, h.token)
	})

	t.Run("does not repeat ldcli login when the trial-limit reason has it", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Verify", baseURI, verifyInput("123456", false)).
			Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 403, Code: signup.CodeTrialLimit,
				Message: "This email address is already in the most trial accounts allowed. Run ldcli login to use an existing account."}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.Error(t, r.err)
		assert.Equal(t, 1, strings.Count(r.err.Error(), "ldcli login"))
		assert.Contains(t, r.err.Error(), "LaunchDarkly did not create an account.")
	})

	t.Run("points to login for an existing account", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Verify", baseURI, verifyInput("123456", false)).
			Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 409, Code: "conflict", Message: "An account already exists with this email"}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.Error(t, r.err)
		assert.EqualError(t, r.err, "An account already exists with this email. LaunchDarkly did not create an account. Run `ldcli login` to use an existing account.")
	})

	t.Run("shows the attempts left for a wrong code", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Verify", baseURI, verifyInput("000000", false)).
			Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 400, Message: "Invalid verification code.", AttemptsRemaining: intPtr(3)}).Once()

		r := h.run(t, "--email", email, "--code", "000000")

		assert.EqualError(t, r.err, "Invalid verification code. Attempts left: 3.")
	})

	t.Run("writes the attempts left in JSON", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("Verify", baseURI, verifyInput("000000", false)).
			Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 400, Message: "Invalid verification code.", AttemptsRemaining: intPtr(3)}).Once()

		r := h.run(t, "--email", email, "--code", "000000")

		require.Error(t, r.err)
		assert.JSONEq(t, `{"code":"invalid_code","message":"Invalid verification code. Attempts left: 3.","statusCode":400,"attemptsRemaining":3}`, r.err.Error())
	})

	t.Run("tells the user to get a new code after too many attempts", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Verify", baseURI, verifyInput("000000", false)).
			Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 400,
				Message: "Maximum verification attempts exceeded. Please request a new code.", AttemptsRemaining: intPtr(0)}).Once()

		r := h.run(t, "--email", email, "--code", "000000")

		assert.EqualError(t, r.err, "Maximum verification attempts exceeded. To get a new code, run: ldcli signup --email dev@example.com")
	})

	t.Run("tells the user to get a new code for an expired code", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("Verify", baseURI, verifyInput("123456", false)).
			Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 400, Message: "Verification code has expired. Please request a new code."}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.Error(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.err.Error()), &out))
		assert.Equal(t, "ldcli signup --email dev@example.com", out["nextCommand"])
		assert.Equal(t, "Verification code has expired. To get a new code, run: ldcli signup --email dev@example.com", out["message"])
		assert.NotContains(t, out, "attemptsRemaining")
	})

	t.Run("reads the code of a verify-code error", func(t *testing.T) {
		tests := map[string]struct {
			code     string
			attempts *int
			wantNext bool
		}{
			"invalid_code with attempts left": {code: signup.CodeInvalidCode, attempts: intPtr(2)},
			"invalid_code with no attempts":   {code: signup.CodeInvalidCode, attempts: intPtr(0), wantNext: true},
			"code_expired":                    {code: signup.CodeCodeExpired, wantNext: true},
			"max_attempts with attempts left": {code: signup.CodeMaxAttempts, attempts: intPtr(1), wantNext: true},
		}
		for name, tt := range tests {
			t.Run(name, func(t *testing.T) {
				h := newHarness(t)
				h.output = "json"
				h.client.On("Verify", baseURI, verifyInput("000000", false)).
					Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 400, Code: tt.code, Message: "Server message.", AttemptsRemaining: tt.attempts}).Once()

				r := h.run(t, "--email", email, "--code", "000000")

				require.Error(t, r.err)
				var out map[string]interface{}
				require.NoError(t, json.Unmarshal([]byte(r.err.Error()), &out))
				assert.Equal(t, tt.code, out["code"])
				if tt.wantNext {
					assert.Equal(t, "ldcli signup --email dev@example.com", out["nextCommand"])
					assert.NotContains(t, out["message"], "Attempts left")
				} else {
					assert.NotContains(t, out, "nextCommand")
					assert.Contains(t, out["message"], "Attempts left: 2.")
				}
			})
		}
	})

	t.Run("does not treat another 400 code as a code error", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Verify", baseURI, verifyInput("abc", false)).
			Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 400, Code: "invalid_request", Message: "Code must be a 6-digit number"}).Once()

		r := h.run(t, "--email", email, "--code", "abc")

		assert.EqualError(t, r.err, "Code must be a 6-digit number (code: invalid_request)")
	})

	t.Run("explains the IP lockout", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Verify", baseURI, verifyInput("123456", false)).
			Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 429, Code: signup.CodeRateLimited, Message: "Too many requests, please try again later"}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		assert.EqualError(t, r.err, "LaunchDarkly got too many verify requests from this network. "+
			"Too many wrong codes from one network cause a short lockout. Wait one minute, then try again.")
	})

	t.Run("gives the Retry-After seconds for the IP lockout", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("Verify", baseURI, verifyInput("123456", false)).
			Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 429, Code: signup.CodeRateLimited, RetryAfter: "42"}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.Error(t, r.err)
		assert.JSONEq(t, `{"code":"rate_limited","message":"LaunchDarkly got too many verify requests from this network. `+
			`Too many wrong codes from one network cause a short lockout. Try again in 42 seconds.","retryAfter":"42","statusCode":429}`, r.err.Error())
	})

	t.Run("shows the server message when the token could not be made", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Verify", baseURI, verifyInput("123456", false)).
			Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 500, Code: "internal_error",
				Message: "Your account was created, but the CLI token was not. Reset your password at /forgot, then run ldcli login."}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		assert.ErrorContains(t, r.err, "Reset your password at /forgot, then run ldcli login.")
		assert.Empty(t, h.token)
	})

	t.Run("tells the user to use the browser when the server returns 404", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Verify", baseURI, verifyInput("123456", false)).
			Return(signup.VerifyResult{}, signup.ErrNotAvailable).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		assert.ErrorContains(t, r.err, "Open the signup page in your browser")
		assert.Empty(t, h.opened)
	})
}

func intPtr(n int) *int { return &n }

func claimEvents(h *harness) []string {
	var names []string
	for _, c := range h.tracker.Calls {
		if name := c.Arguments.String(0); name == "CLI Claim Completed" {
			names = append(names, name)
		}
	}
	return names
}

var claimedAccount = signup.Account{
	AccessToken:  "api-claimed",
	AccountID:    "acct-9",
	ProjectKey:   "default",
	Environments: []signup.Environment{{Key: "test"}, {Key: "production"}},
}

func claimStartInput() signup.ClaimStartInput {
	return signup.ClaimStartInput{Email: email, DeviceName: "laptop"}
}

func claimVerifyInput(code string) signup.ClaimVerifyInput {
	return signup.ClaimVerifyInput{Email: email, Code: code, DeviceName: "laptop"}
}

func newTTYHarness(t *testing.T, stdin string) *harness {
	h := newHarness(t)
	h.terminal = true
	h.stdoutTerminal = true
	h.stdin = stdin
	h.client.On("CreatePending", baseURI, signup.PendingInput{DeviceName: "laptop"}).Return(pendingAccount, nil).Once()
	return h
}

func TestSignupPendingClaimPrompt(t *testing.T) {
	t.Run("at a terminal, claims the account with the email and the code", func(t *testing.T) {
		h := newTTYHarness(t, email+"\n123456\n")
		h.client.On("ClaimStart", baseURI, "api-pending", claimStartInput()).Return(nil).Once()
		h.client.On("ClaimVerify", baseURI, "api-pending", claimVerifyInput("123456")).Return(claimedAccount, nil).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		assert.Contains(t, r.stdout, "LaunchDarkly created a pending account.")
		assert.Contains(t, r.stderr, "To skip the claim, press Enter.")
		assert.Contains(t, r.stderr, "Claim this account now? Email: ")
		assert.Contains(t, r.stderr, "LaunchDarkly sent a six-digit code to dev@example.com.")
		assert.Contains(t, r.stderr, "Enter the code: ")
		assert.Contains(t, r.stdout, "You claimed the account, and your trial started.")
		assert.Equal(t, "api-claimed", h.token)
		assert.Equal(t, []string{"api-pending 2026-12-22T10:00:00Z", "api-pending"}, h.saved, "the claim start forgets the claim link expiry of the old link")
		assert.Equal(t, 1, h.cleared)
		assert.Equal(t, []string{"CLI Claim Completed"}, claimEvents(h))
		assert.NotContains(t, r.stdout+r.stderr, "api-claimed")
	})

	t.Run("at a terminal, Enter skips the claim and the account stays pending", func(t *testing.T) {
		h := newTTYHarness(t, "\n")

		r := h.run(t)

		require.NoError(t, r.err)
		assert.Contains(t, r.stderr, "Claim this account now? Email: ")
		assert.Contains(t, r.stdout, "You did not claim the account, so it stays pending until 2026-12-22 10:00 UTC.")
		assert.Contains(t, r.stdout, "To claim it, open https://app.example.com/claim/tok (do not share this link) or run: ldcli claim --email <address>")
		assert.Equal(t, "api-pending", h.token)
		assert.Equal(t, 0, h.cleared)
		assert.Empty(t, claimEvents(h))
		h.client.AssertNotCalled(t, "ClaimStart", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("at a terminal, end of input skips the claim", func(t *testing.T) {
		h := newTTYHarness(t, "")

		r := h.run(t)

		require.NoError(t, r.err)
		assert.Contains(t, r.stdout, "You did not claim the account")
		assert.Equal(t, "api-pending", h.token)
	})

	t.Run("a wrong code keeps the pending account", func(t *testing.T) {
		h := newTTYHarness(t, email+"\n000000\n")
		h.client.On("ClaimStart", baseURI, "api-pending", claimStartInput()).Return(nil).Once()
		h.client.On("ClaimVerify", baseURI, "api-pending", claimVerifyInput("000000")).
			Return(signup.Account{}, &signup.APIError{StatusCode: 400, Code: signup.CodeInvalidCode, Message: "Invalid verification code.", AttemptsRemaining: intPtr(4)}).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		assert.Contains(t, r.stderr, "You did not claim the account. Invalid verification code. Attempts left: 4.")
		assert.Contains(t, r.stderr, "The account stays pending until 2026-12-22 10:00 UTC, and its access token stays in the configuration file. To try again, run: ldcli claim --email dev@example.com")
		assert.Equal(t, "api-pending", h.token)
		assert.Equal(t, 0, h.cleared)
		assert.Empty(t, claimEvents(h))
	})

	t.Run("a 429 at claim start keeps the pending account", func(t *testing.T) {
		h := newTTYHarness(t, email+"\n")
		h.client.On("ClaimStart", baseURI, "api-pending", claimStartInput()).
			Return(&signup.APIError{StatusCode: 429, Code: signup.CodeRateLimited, RetryAfter: "60"}).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		assert.Contains(t, r.stderr, "You did not claim the account. LaunchDarkly got too many signup requests from this network or for this email address. Try again in 60 seconds.")
		assert.Contains(t, r.stderr, "The account stays pending")
		assert.Equal(t, "api-pending", h.token)
		h.client.AssertNotCalled(t, "ClaimVerify", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("an address with an account gets no code, and Enter keeps the pending account", func(t *testing.T) {
		h := newTTYHarness(t, email+"\n\n")
		h.client.On("ClaimStart", baseURI, "api-pending", claimStartInput()).Return(nil).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		assert.Contains(t, r.stderr, "If you do not get a code, this email address already has a LaunchDarkly account")
		assert.Contains(t, r.stderr, "You did not claim the account. The command did not get a code.")
		assert.Equal(t, "api-pending", h.token)
	})

	t.Run("no prompt if stdin is not a terminal", func(t *testing.T) {
		h := newHarness(t)
		h.stdoutTerminal = true
		h.stdin = email + "\n"
		h.client.On("CreatePending", baseURI, mock.Anything).Return(pendingAccount, nil).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		assert.NotContains(t, r.stderr, "Claim this account now?")
		assert.Contains(t, r.stdout, "To claim the account, open the claim link or run: ldcli claim --email <address>")
		assert.Equal(t, "api-pending", h.token)
		assert.Equal(t, []string{"api-pending 2026-12-22T10:00:00Z"}, h.saved)
		h.client.AssertNotCalled(t, "ClaimStart", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("no prompt if stdout is not a terminal", func(t *testing.T) {
		h := newHarness(t)
		h.terminal = true
		h.stdin = email + "\n"
		h.client.On("CreatePending", baseURI, mock.Anything).Return(pendingAccount, nil).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		assert.NotContains(t, r.stderr, "Claim this account now?")
		h.client.AssertNotCalled(t, "ClaimStart", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("no prompt for JSON output at a terminal", func(t *testing.T) {
		h := newTTYHarness(t, email+"\n")
		h.output = "json"

		r := h.run(t)

		require.NoError(t, r.err)
		assert.Empty(t, r.stderr)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.stdout), &out))
		assert.Equal(t, "pending", out["status"])
		h.client.AssertNotCalled(t, "ClaimStart", mock.Anything, mock.Anything, mock.Anything)
	})
}

func TestReadLineDoesNotReadPastTheLine(t *testing.T) {
	r := strings.NewReader("first\nsecond\n")

	first, err := ReadLine(r)
	require.NoError(t, err)
	second, err := ReadLine(r)
	require.NoError(t, err)

	assert.Equal(t, "first", first)
	assert.Equal(t, "second", second)
}

func TestSignupPendingClaimLinkExpiry(t *testing.T) {
	withLink := pendingAccount
	withLink.ClaimLinkExpiresAt = "2026-12-18T10:00:00Z"

	t.Run("shows both expiries if the server sends the claim link expiry", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("CreatePending", baseURI, mock.Anything).Return(withLink, nil).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		assert.Contains(t, r.stdout, "The claim link expires 2026-12-18 10:00 UTC. Run `ldcli claim --link` for a new one.")
		assert.Contains(t, r.stdout, "Account expires: 2026-12-22 10:00 UTC")
		assert.Equal(t, []string{"api-pending 2026-12-22T10:00:00Z 2026-12-18T10:00:00Z"}, h.saved)
	})

	t.Run("writes the claim link expiry in JSON", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("CreatePending", baseURI, mock.Anything).Return(withLink, nil).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.stdout), &out))
		assert.Equal(t, "2026-12-18T10:00:00Z", out["claimLinkExpiresAt"])
		assert.Equal(t, "2026-12-22T10:00:00Z", out["expiresAt"])
		assert.Equal(t, "ldcli claim --link", out["newClaimLinkCommand"])
	})

	t.Run("an older server sends no claim link expiry", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("CreatePending", baseURI, mock.Anything).Return(pendingAccount, nil).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.stdout), &out))
		assert.NotContains(t, out, "claimLinkExpiresAt")
		assert.NotContains(t, out, "newClaimLinkCommand")
	})

	t.Run("an older server: no claim link line in plaintext", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("CreatePending", baseURI, mock.Anything).Return(pendingAccount, nil).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		assert.NotContains(t, r.stdout, "The claim link expires")
		assert.Contains(t, r.stdout, "Account expires: 2026-12-22 10:00 UTC")
	})

	t.Run("Enter at the prompt shows the claim link expiry again", func(t *testing.T) {
		h := newHarness(t)
		h.terminal = true
		h.stdoutTerminal = true
		h.stdin = "\n"
		h.client.On("CreatePending", baseURI, mock.Anything).Return(withLink, nil).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		assert.Equal(t, 2, strings.Count(r.stdout, "The claim link expires 2026-12-18 10:00 UTC."))
	})
}

func TestSignupInlineClaimShowsTheNewClaimLink(t *testing.T) {
	h := newTTYHarness(t, email+"\n123456\n")
	h.client.On("ClaimStart", baseURI, "api-pending", claimStartInput()).
		Return(signup.ClaimStartResult{ClaimURL: "https://app.example.com/claim/from-email"}, nil).Once()
	h.client.On("ClaimVerify", baseURI, "api-pending", claimVerifyInput("123456")).Return(claimedAccount, nil).Once()

	r := h.run(t)

	require.NoError(t, r.err)
	assert.Contains(t, r.stderr, "LaunchDarkly made a new claim link. The claim link that ldcli showed before does not work now.\n"+
		"Claim link: https://app.example.com/claim/from-email (do not share this link)\n")
	assert.Contains(t, r.stderr, "sent a sign-in email with no claim link instead. To claim the account in your browser, run `ldcli claim --link`")
}
