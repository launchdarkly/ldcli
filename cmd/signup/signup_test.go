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
		Client:          h.client,
		TrackerFn:       func(string, string, bool) analytics.Tracker { return h.tracker },
		OpenURL:         func(u string) error { h.opened = append(h.opened, u); return nil },
		Stdin:           strings.NewReader(h.stdin),
		StdinIsTerminal: func() bool { return h.terminal },
		DeviceName:      func() string { return "laptop" },
		WriteToken:      func(token string) error { h.token = token; return nil },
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
	AccessToken: "api-pending",
	SDKKey:      "sdk-123",
	ClaimURL:    "https://app.example.com/claim/tok",
	ExpiresAt:   "2026-12-22T10:00:00Z",
}

func TestSignupPending(t *testing.T) {
	t.Run("creates a pending account and writes the token", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("CreatePending", baseURI, signup.PendingInput{DeviceName: "laptop"}).Return(pendingAccount, nil).Once()

		r := h.run(t)

		require.NoError(t, r.err)
		assert.Equal(t, "api-pending", h.token)
		assert.Contains(t, r.stdout, "LaunchDarkly created a pending account.")
		assert.Contains(t, r.stdout, "SDK key: sdk-123")
		assert.Contains(t, r.stdout, "Claim link: https://app.example.com/claim/tok")
		assert.Contains(t, r.stdout, "Expires: 2026-12-22 10:00 UTC")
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
		assert.Equal(t, "https://app.example.com/claim/tok", out["claimUrl"])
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
		assert.Contains(t, r.stdout, "Expires: in 7 days")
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

	t.Run("shows the server error", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("CreatePending", baseURI, mock.Anything).
			Return(signup.PendingAccount{}, &signup.APIError{StatusCode: 429, Code: "rate_limited", Message: "Too many requests"}).Once()

		r := h.run(t)

		assert.EqualError(t, r.err, "Too many requests (code: rate_limited)")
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

	t.Run("shows the server error", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Start", baseURI, startInput()).
			Return(&signup.APIError{StatusCode: 429, Code: "rate_limited", Message: "Too many requests"}).Once()

		r := h.run(t, "--email", email)

		assert.EqualError(t, r.err, "Too many requests (code: rate_limited)")
		assert.Empty(t, h.events())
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

	t.Run("points to login for an existing account", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("Verify", baseURI, verifyInput("123456", false)).
			Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 409, Code: signup.CodeAccountExists}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "already has a LaunchDarkly account")
		assert.Contains(t, r.err.Error(), "ldcli login")
	})

	t.Run("shows the server error for a wrong code", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("Verify", baseURI, verifyInput("000000", false)).
			Return(signup.VerifyResult{}, &signup.APIError{StatusCode: 400, Code: "invalid_code", Message: "The code is not correct."}).Once()

		r := h.run(t, "--email", email, "--code", "000000")

		require.Error(t, r.err)
		assert.JSONEq(t, `{"code":"invalid_code","message":"The code is not correct.","statusCode":400}`, r.err.Error())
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
