package claim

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
	signupcmd "github.com/launchdarkly/ldcli/cmd/signup"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/signup"
)

const (
	baseURI      = "https://app.example.com"
	email        = "dev@example.com"
	pendingToken = "api-pending"
)

type harness struct {
	client   *signup.MockClient
	tracker  *analytics.MockTracker
	token    string
	stdin    string
	terminal bool
	output   string
	setToken string
	saved    []string
	cleared  int
	// pending is true if the record says that the token is a pending token.
	pending bool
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
	t.Setenv("LD_ACCESS_TOKEN", "")
	client := &signup.MockClient{}
	client.Test(t)
	tracker := &analytics.MockTracker{}
	tracker.On("sendEvent", mock.Anything, mock.Anything)

	return &harness{client: client, tracker: tracker, output: "plaintext", setToken: pendingToken}
}

func (h *harness) run(t *testing.T, args ...string) result {
	t.Helper()
	viper.Set(cliflags.BaseURIFlag, baseURI)
	viper.Set(cliflags.OutputFlag, h.output)
	if h.setToken != "" {
		viper.Set(cliflags.AccessTokenFlag, h.setToken)
	}

	cmd := newClaimCmd(signupcmd.Deps{
		Client:          h.client,
		TrackerFn:       func(string, string, bool) analytics.Tracker { return h.tracker },
		OpenURL:         func(string) error { t.Fatal("claim must not open the browser"); return nil },
		Stdin:           strings.NewReader(h.stdin),
		StdinIsTerminal: func() bool { return h.terminal },
		DeviceName:      func() string { return "laptop" },
		WriteToken:      func(token string) error { h.token = token; return nil },
		SavePending: func(token, expiresAt, claimLinkExpiresAt string) error {
			h.saved = append(h.saved, token+" "+expiresAt+" "+claimLinkExpiresAt)
			return nil
		},
		IsPending: func(token string) bool { return h.pending && token == pendingToken },
		ClearPendingFor: func(token string) {
			if token == pendingToken {
				h.cleared++
			}
		},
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

func (h *harness) events() []string {
	var names []string
	for _, c := range h.tracker.Calls {
		if name := c.Arguments.String(0); strings.HasPrefix(name, "CLI Claim") {
			names = append(names, name)
		}
	}
	return names
}

var claimedAccount = signup.Account{
	AccessToken:      "api-claimed",
	AccountID:        "acct-1",
	ProjectKey:       "default",
	Environments:     []signup.Environment{{Key: "test"}, {Key: "production"}},
	PasswordResetURL: "https://app.example.com/reset/abc",
}

func startInput() signup.ClaimStartInput {
	return signup.ClaimStartInput{Email: email, DeviceName: "laptop"}
}

func verifyInput(code string) signup.ClaimVerifyInput {
	return signup.ClaimVerifyInput{Email: email, Code: code, DeviceName: "laptop"}
}

func TestClaimHelp(t *testing.T) {
	cmd := NewClaimCmd(analytics.NoopClientFn{}.Tracker(), &signup.MockClient{})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--help"})

	require.NoError(t, cmd.Execute())
	assert.Equal(t, "claim", cmd.Use)
	assert.Equal(t, "Claim a pending LaunchDarkly account", cmd.Short)
	assert.Contains(t, out.String(), "--email")
	assert.Contains(t, out.String(), "--code")
	assert.Contains(t, out.String(), "ldcli claim --email <address> --code <code>")
	assert.Contains(t, out.String(), "claim link")
	assert.Contains(t, out.String(), "Then run ldcli login to get a new token.")
	assert.NotContains(t, out.String(), "unset access-token", "login replaces a rejected token, so the help does not name the unset step")
}

func TestClaimNeedsEmail(t *testing.T) {
	h := newHarness(t)

	r := h.run(t)

	assert.EqualError(t, r.err, "--email needs a value. To make a new claim link, run `ldcli claim --link`.")
}

func TestClaimNeedsToken(t *testing.T) {
	h := newHarness(t)
	h.setToken = ""

	r := h.run(t, "--email", email)

	require.Error(t, r.err)
	assert.Contains(t, r.err.Error(), "No access token is set")
	assert.Contains(t, r.err.Error(), "ldcli signup")
	h.client.AssertNotCalled(t, "ClaimStart", mock.Anything, mock.Anything, mock.Anything)
}

func TestClaimStart(t *testing.T) {
	t.Run("a claimed account gets the claimed message", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimStart", baseURI, pendingToken, startInput()).
			Return(&signup.APIError{StatusCode: 401, Code: signup.CodePendingClaimed, Message: "Unauthorized"}).Once()

		r := h.run(t, "--email", email)

		require.Error(t, r.err)
		assert.Equal(t, "This account was claimed. Run `ldcli login`.", r.err.Error())
	})

	t.Run("sends the code with the pending token and exits", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimStart", baseURI, pendingToken, startInput()).Return(nil).Once()

		r := h.run(t, "--email", email)

		require.NoError(t, r.err)
		assert.Contains(t, r.stdout, "Code sent.")
		assert.Contains(t, r.stdout, "ldcli claim --email dev@example.com --code <code>")
		assert.Contains(t, r.stdout, "If you do not get a code, this email address already has a LaunchDarkly account")
		assert.Contains(t, r.stdout, "The claim link that ldcli showed before does not work now. To get a new one, run `ldcli claim --link`.")
		assert.Contains(t, r.stdout, "sent a sign-in email with no claim link instead. To claim the account in your browser, run `ldcli claim --link` to get a claim link, open it, and sign in.")
		assert.NotContains(t, r.stdout, "that `ldcli signup` showed")
		assert.Empty(t, h.token)
		h.client.AssertNotCalled(t, "ClaimVerify", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("writes JSON when the output is json", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("ClaimStart", baseURI, pendingToken, startInput()).Return(nil).Once()

		r := h.run(t, "--email", email)

		require.NoError(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.stdout), &out))
		assert.Equal(t, "code_sent", out["status"])
		assert.Equal(t, "ldcli claim --email dev@example.com --code <code>", out["nextCommand"])
		assert.Contains(t, out["note"], "already has a LaunchDarkly account")
		assert.Contains(t, out["note"], "claim link")
	})

	t.Run("asks for the code when stdin is a terminal", func(t *testing.T) {
		h := newHarness(t)
		h.terminal = true
		h.stdin = "654321\n"
		h.client.On("ClaimStart", baseURI, pendingToken, startInput()).Return(nil).Once()
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("654321")).Return(claimedAccount, nil).Once()

		r := h.run(t, "--email", email)

		require.NoError(t, r.err)
		assert.Contains(t, r.stderr, "Enter the code:")
		assert.Contains(t, r.stderr, "If you do not get a code")
		assert.Equal(t, "api-claimed", h.token)
		assert.Equal(t, []string{"CLI Claim Completed"}, h.events())
	})

	t.Run("tells the user to open the claim link when the server returns 404", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimStart", baseURI, pendingToken, startInput()).Return(signup.ErrNotAvailable).Once()

		r := h.run(t, "--email", email)

		assert.ErrorContains(t, r.err, "Open the claim link")
	})

	t.Run("explains a token that the server does not accept", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimStart", baseURI, pendingToken, startInput()).
			Return(&signup.APIError{StatusCode: 401, Code: "unauthorized", Message: "Invalid token"}).Once()

		r := h.run(t, "--email", email)

		assert.ErrorContains(t, r.err, "LaunchDarkly did not accept the access token.")
		assert.ErrorContains(t, r.err, "If you claimed it, run `ldcli login`. Login replaces a token that LaunchDarkly rejects.")
		assert.NotContains(t, r.err.Error(), "ldcli config --unset access-token")
	})
}

func TestClaimVerify(t *testing.T) {
	t.Run("replaces the token and shows the account", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("123456")).Return(claimedAccount, nil).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.NoError(t, r.err)
		assert.Equal(t, "api-claimed", h.token)
		assert.Contains(t, r.stdout, "You claimed the account")
		assert.Contains(t, r.stdout, "replaced the access token")
		assert.Contains(t, r.stdout, "Account ID: acct-1")
		assert.Contains(t, r.stdout, "https://app.example.com/reset/abc")
		assert.NotContains(t, r.stdout, "api-claimed")
		assert.Empty(t, r.stderr)
		assert.Equal(t, []string{"CLI Claim Completed"}, h.events())
		h.client.AssertNotCalled(t, "ClaimStart", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("writes JSON with no token in it", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("123456")).Return(claimedAccount, nil).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.NoError(t, r.err)
		assert.JSONEq(t, `{
			"status": "claimed",
			"accountId": "acct-1",
			"projectKey": "default",
			"environments": [{"key": "test"}, {"key": "production"}],
			"passwordResetUrl": "https://app.example.com/reset/abc",
			"tokenWritten": true
		}`, r.stdout)
	})

	t.Run("warns when LD_ACCESS_TOKEN hides the new token", func(t *testing.T) {
		h := newHarness(t)
		t.Setenv("LD_ACCESS_TOKEN", pendingToken)
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("123456")).Return(claimedAccount, nil).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.NoError(t, r.err)
		assert.Contains(t, r.stderr, "Warning: LD_ACCESS_TOKEN sets the old access token")
	})

	t.Run("a 409 tells you that the token works, and never to remove it", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("123456")).
			Return(signup.Account{}, &signup.APIError{StatusCode: 409, Code: signup.CodeAlreadyClaimed}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.Error(t, r.err)
		assert.Equal(t, signupcmd.AlreadyClaimedMessage, r.err.Error())
		assert.NotContains(t, r.err.Error(), "unset")
		assert.Empty(t, h.token)
	})

	t.Run("explains an expired pending account", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("123456")).
			Return(signup.Account{}, &signup.APIError{StatusCode: 410, Code: signup.CodePendingExpired}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.Error(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.err.Error()), &out))
		assert.Equal(t, "pending_account_expired", out["code"])
		assert.Contains(t, out["message"], "expired")
	})

	t.Run("shows the attempts left for a wrong code", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("000000")).
			Return(signup.Account{}, &signup.APIError{StatusCode: 400, Message: "Invalid verification code.", AttemptsRemaining: intPtr(2)}).Once()

		r := h.run(t, "--email", email, "--code", "000000")

		assert.EqualError(t, r.err, "Invalid verification code. Attempts left: 2.")
		assert.Empty(t, h.events())
	})

	t.Run("tells the user to get a new claim code for an expired code", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("123456")).
			Return(signup.Account{}, &signup.APIError{StatusCode: 400, Message: "Verification code has expired. Please request a new code."}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		assert.EqualError(t, r.err, "Verification code has expired. To get a new code, run: ldcli claim --email dev@example.com")
	})

	t.Run("shows the server message for a 403", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimStart", baseURI, pendingToken, startInput()).
			Return(&signup.APIError{StatusCode: 403, Code: "forbidden", Message: "You do not have permission to perform this operation"}).Once()

		r := h.run(t, "--email", email)

		assert.EqualError(t, r.err, "You do not have permission to perform this operation")
	})
}

func intPtr(n int) *int { return &n }

func TestClaimServerShapes(t *testing.T) {
	t.Run("explains a 410 for an expired pending account at claim start", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimStart", baseURI, pendingToken, startInput()).
			Return(&signup.APIError{StatusCode: 410, Code: signup.CodePendingExpired, Message: "This pending account has expired. Run ldcli signup to start again."}).Once()

		r := h.run(t, "--email", email)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "The pending account expired. LaunchDarkly deletes expired accounts. To create an account, ")
		assert.NotContains(t, r.err.Error(), "deleted it")
		assert.Contains(t, r.err.Error(), "ldcli config --unset access-token")
		assert.Contains(t, r.err.Error(), "ldcli signup --email <address>")
	})

	t.Run("explains the IP lockout at claim verify", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("123456")).
			Return(signup.Account{}, &signup.APIError{StatusCode: 429, Code: signup.CodeRateLimited}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		assert.EqualError(t, r.err, "LaunchDarkly got too many verify requests from this network. "+
			"Too many wrong codes from one network cause a short lockout. Wait one minute, then try again.")
	})

	t.Run("reads a 410 with no code as expired", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("123456")).
			Return(signup.Account{}, &signup.APIError{StatusCode: 410}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		assert.ErrorContains(t, r.err, "The pending account expired")
	})

	t.Run("gives the trial-limit reason for a claim", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("123456")).
			Return(signup.Account{}, &signup.APIError{StatusCode: 403, Code: signup.CodeTrialLimit,
				Message: "This email address is already in the most trial accounts allowed. Run ldcli login to use an existing account."}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "You did not claim the account.")
		assert.Equal(t, 1, strings.Count(r.err.Error(), "ldcli login"))
		assert.Empty(t, h.token)
	})

	t.Run("sends an SSO domain to the claim link", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimStart", baseURI, pendingToken, signup.ClaimStartInput{Email: "dev@ssoco.com", DeviceName: "laptop"}).
			Return(&signup.APIError{StatusCode: 409, Code: signup.CodeSSOEnforced, Message: "Your team uses single sign-on (SSO)."}).Once()

		r := h.run(t, "--email", "dev@ssoco.com")

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "sign in with SSO to claim the account")
		assert.NotContains(t, r.err.Error(), "did not create an account")
	})

	t.Run("a 409 in JSON does not tell you to remove the token", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("123456")).
			Return(signup.Account{}, &signup.APIError{StatusCode: 409, Code: signup.CodeAlreadyClaimed, Message: "This account has already been claimed."}).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.Error(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.err.Error()), &out))
		assert.Equal(t, "already_claimed", out["code"])
		assert.Equal(t, signupcmd.AlreadyClaimedMessage, out["message"])
	})
}

var newLink = signup.ClaimLink{
	ClaimURL:           "https://app.example.com/claim/new",
	ClaimLinkExpiresAt: "2026-12-18T10:00:00Z",
	AccountExpiresAt:   "2026-12-22T10:00:00Z",
}

func TestClaimLink(t *testing.T) {
	t.Run("shows the new claim link and both expiries", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("NewClaimLink", baseURI, pendingToken).Return(newLink, nil).Once()

		r := h.run(t, "--link")

		require.NoError(t, r.err)
		assert.Contains(t, r.stdout, "LaunchDarkly made a new claim link. The old claim link does not work now.")
		assert.Contains(t, r.stdout, "Claim link: https://app.example.com/claim/new")
		assert.Contains(t, r.stdout, "The claim link expires 2026-12-18 10:00 UTC. Run `ldcli claim --link` for a new one.")
		assert.Contains(t, r.stdout, "Account expires: 2026-12-22 10:00 UTC")
		assert.Equal(t, []string{"api-pending 2026-12-22T10:00:00Z 2026-12-18T10:00:00Z"}, h.saved)
		h.client.AssertNotCalled(t, "ClaimStart", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("writes JSON", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("NewClaimLink", baseURI, pendingToken).Return(newLink, nil).Once()

		r := h.run(t, "--link")

		require.NoError(t, r.err)
		assert.JSONEq(t, `{"status":"claim_link_created","claimUrl":"https://app.example.com/claim/new","claimUrlWarning":"(do not share this link)",
			"claimLinkExpiresAt":"2026-12-18T10:00:00Z","accountExpiresAt":"2026-12-22T10:00:00Z",
			"nextCommand":"ldcli claim --email <address>"}`, r.stdout)
	})

	t.Run("does not take --email or --code", func(t *testing.T) {
		h := newHarness(t)

		r := h.run(t, "--link", "--email", email)

		assert.EqualError(t, r.err, "--link does not use --email or --code.")
	})

	t.Run("needs a token", func(t *testing.T) {
		h := newHarness(t)
		h.setToken = ""

		r := h.run(t, "--link")

		assert.ErrorContains(t, r.err, "No access token is set.")
	})

	errorTests := map[string]struct {
		err      error
		code     string
		contains string
	}{
		"401": {
			err:  &signup.APIError{StatusCode: 401, Code: "unauthorized", Message: "Invalid token"},
			code: signup.CodeUnauthorized, contains: "LaunchDarkly did not accept the access token.",
		},
		"409 already_claimed": {
			err:  &signup.APIError{StatusCode: 409, Code: signup.CodeAlreadyClaimed, Message: "Already claimed"},
			code: signup.CodeAlreadyClaimed, contains: "This account is claimed already",
		},
		"410 expired": {
			err:  &signup.APIError{StatusCode: 410, Code: signup.CodeExpired, Message: "Expired"},
			code: signup.CodePendingExpired, contains: "The pending account expired.",
		},
		"429 with Retry-After": {
			err:  &signup.APIError{StatusCode: 429, Code: signup.CodeRateLimited, RetryAfter: "30"},
			code: signup.CodeRateLimited, contains: "LaunchDarkly got too many requests for claim links for this account. Try again in 30 seconds.",
		},
		"404 from an older server": {
			err:  signup.ErrNotAvailable,
			code: "not_available", contains: "This server cannot make a new claim link.",
		},
	}
	for name, tt := range errorTests {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.output = "json"
			h.client.On("NewClaimLink", baseURI, pendingToken).Return(signup.ClaimLink{}, tt.err).Once()

			r := h.run(t, "--link")

			require.Error(t, r.err)
			var out map[string]interface{}
			require.NoError(t, json.Unmarshal([]byte(r.err.Error()), &out))
			assert.Equal(t, tt.code, out["code"])
			assert.Contains(t, out["message"], tt.contains)
			assert.Empty(t, h.saved)
		})
	}
}

func TestClaimStatus(t *testing.T) {
	pending := signup.ClaimStatus{
		State:              signup.StatePending,
		AccountExpiresAt:   "2026-12-20T10:00:00Z",
		ClaimLinkExpiresAt: "2026-12-17T11:00:00Z",
	}
	claimedErr := &signup.APIError{StatusCode: 401, Code: signup.CodePendingClaimed, Message: "This account was claimed. Run `ldcli login`."}
	expiredErr := &signup.APIError{StatusCode: 410, Code: signup.CodePendingExpired, Message: "The pending account expired."}

	t.Run("shows a pending account with both expiry times and keeps them", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimStatus", baseURI, pendingToken).Return(pending, nil).Once()

		r := h.run(t, "--status")

		require.NoError(t, r.err)
		assert.Equal(t, "State: pending\n"+
			"Account expires: 2026-12-20 10:00 UTC\n"+
			"Claim link expires: 2026-12-17 11:00 UTC\n"+
			"To claim the account, run: ldcli claim --email <address>\n", r.stdout)
		assert.Equal(t, []string{pendingToken + " 2026-12-20T10:00:00Z 2026-12-17T11:00:00Z"}, h.saved)
	})

	t.Run("writes JSON for a pending account", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("ClaimStatus", baseURI, pendingToken).Return(pending, nil).Once()

		r := h.run(t, "--status")

		require.NoError(t, r.err)
		assert.JSONEq(t, `{"state":"pending","accountExpiresAt":"2026-12-20T10:00:00Z",
			"claimLinkExpiresAt":"2026-12-17T11:00:00Z","nextCommand":"ldcli claim --email <address>"}`, r.stdout)
	})

	t.Run("the old pending token of a claimed account exits 0, names ldcli login, and clears the record", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimStatus", baseURI, pendingToken).Return(signup.ClaimStatus{}, claimedErr).Once()

		r := h.run(t, "--status")

		require.NoError(t, r.err)
		assert.Equal(t, "This account was claimed. Run `ldcli login`.\n", r.stdout)
		assert.Equal(t, 1, h.cleared)
	})

	t.Run("the token of a claimed account gets 200 claimed and exits 0", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("ClaimStatus", baseURI, pendingToken).
			Return(signup.ClaimStatus{State: signup.StateClaimed, ClaimedAt: "2026-12-17T09:30:00Z"}, nil).Once()

		r := h.run(t, "--status")

		require.NoError(t, r.err)
		assert.JSONEq(t, `{"state":"claimed","tokenWorks":true,"claimedAt":"2026-12-17T09:30:00Z"}`, r.stdout)
		assert.Equal(t, 1, h.cleared)
	})

	t.Run("plaintext for the token of a claimed account says that nothing is to do", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimStatus", baseURI, pendingToken).
			Return(signup.ClaimStatus{State: signup.StateClaimed, ClaimedAt: "2026-12-17T09:30:00Z"}, nil).Once()

		r := h.run(t, "--status")

		require.NoError(t, r.err)
		assert.Equal(t, "State: claimed\nClaimed: 2026-12-17 09:30 UTC\n"+
			"The access token belongs to the claimed account. You do not need to do anything.\n", r.stdout)
	})

	t.Run("an older server's 409 already_claimed is the claimed state, and the token is not removed", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimStatus", baseURI, pendingToken).
			Return(signup.ClaimStatus{}, &signup.APIError{StatusCode: 409, Code: signup.CodeAlreadyClaimed, Message: "This account has already been claimed."}).Once()

		r := h.run(t, "--status")

		require.NoError(t, r.err)
		assert.Contains(t, r.stdout, "State: claimed")
		assert.NotContains(t, r.stdout, "unset")
		assert.NotContains(t, r.stdout, "ldcli login")
	})

	t.Run("an expired account is an error and clears the record", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("ClaimStatus", baseURI, pendingToken).Return(signup.ClaimStatus{}, expiredErr).Once()

		r := h.run(t, "--status")

		require.Error(t, r.err)
		assert.JSONEq(t, `{"code":"expired","state":"expired","nextCommand":"ldcli signup",
			"message":"The pending account expired, and LaunchDarkly deleted it. Run `+"`ldcli signup`"+` to create an account."}`, r.err.Error())
		assert.Equal(t, 1, h.cleared)
	})

	t.Run("does not use --link, --email, or --code", func(t *testing.T) {
		h := newHarness(t)

		r := h.run(t, "--status", "--link")

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "--status does not use")
		h.client.AssertNotCalled(t, "ClaimStatus", mock.Anything, mock.Anything)
	})
}

func TestClaimStartNewClaimLink(t *testing.T) {
	newStart := signup.ClaimStartResult{
		ClaimURL:           "https://app.example.com/claim/from-email",
		ClaimLinkExpiresAt: "2026-12-17T11:00:00Z",
		AccountExpiresAt:   "2026-12-20T10:00:00Z",
	}

	t.Run("shows the new claim link and keeps its expiry", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimStart", baseURI, pendingToken, startInput()).Return(newStart, nil).Once()

		r := h.run(t, "--email", email)

		require.NoError(t, r.err)
		assert.Contains(t, r.stdout, "LaunchDarkly made a new claim link. The claim link that ldcli showed before does not work now.\n"+
			"Claim link: https://app.example.com/claim/from-email (do not share this link)\n"+
			"The claim link expires 2026-12-17 11:00 UTC. Run `ldcli claim --link` for a new one.\n")
		assert.Equal(t, []string{pendingToken + " 2026-12-20T10:00:00Z 2026-12-17T11:00:00Z"}, h.saved)
	})

	t.Run("JSON has the new claim link", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("ClaimStart", baseURI, pendingToken, startInput()).Return(newStart, nil).Once()

		r := h.run(t, "--email", email)

		require.NoError(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.stdout), &out))
		assert.Equal(t, "https://app.example.com/claim/from-email", out["claimUrl"])
		assert.Equal(t, signupcmd.DoNotShareLink, out["claimUrlWarning"])
		assert.Equal(t, "2026-12-17T11:00:00Z", out["claimLinkExpiresAt"])
		assert.Equal(t, false, out["oldClaimLinkWorks"])
	})

	t.Run("at a terminal, shows the new claim link before the code prompt", func(t *testing.T) {
		h := newHarness(t)
		h.terminal = true
		h.stdin = "123456\n"
		h.client.On("ClaimStart", baseURI, pendingToken, startInput()).Return(newStart, nil).Once()
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("123456")).Return(claimedAccount, nil).Once()

		r := h.run(t, "--email", email)

		require.NoError(t, r.err)
		assert.Contains(t, r.stderr, "Claim link: https://app.example.com/claim/from-email (do not share this link)")
	})
}

var claimedWithCredentials = signup.Account{
	AccessToken:  "api-claimed",
	AccountID:    "acct-1",
	ProjectKey:   "default",
	Environments: []signup.Environment{{Key: "test"}, {Key: "production"}},
	Credentials: []signup.Credential{
		{ProjectKey: "default", EnvironmentKey: "test", EnvironmentName: "Test", ClientSideID: "cs-test",
			HasSDKKey: true, HasMobileKey: true, CreatedWhilePending: true},
		{ProjectKey: "default", EnvironmentKey: "staging", EnvironmentName: "Staging", ClientSideID: "cs-staging",
			HasSDKKey: true, HasMobileKey: false},
	},
	Cleanup: &signup.Cleanup{AccessTokensRevoked: 1, WebhooksRemoved: 2},
}

func TestClaimVerifyCredentials(t *testing.T) {
	t.Run("shows the keys, the rotate commands and the cleanup", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("123456")).Return(claimedWithCredentials, nil).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.NoError(t, r.err)
		assert.Contains(t, r.stdout, "Keys:\n"+
			"  test (Test): client-side ID cs-test, SDK key: yes, mobile key: yes. Created while pending.\n"+
			"  staging (Staging): client-side ID cs-staging, SDK key: yes, mobile key: no\n"+
			signupcmd.RotateNote+" To rotate them, run:\n"+
			"  ldcli environments reset-sdk-key --project default --environment test\n"+
			"  ldcli environments reset-mobile-key --project default --environment test\n"+
			"The claim removed: 1 access token, 2 webhooks.\n")
		assert.NotContains(t, r.stdout, "--environment staging", "keys made after the claim do not need a rotation")
	})

	t.Run("JSON has the credentials, the rotate commands and the cleanup", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("123456")).Return(claimedWithCredentials, nil).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.NoError(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.stdout), &out))
		creds := out["credentials"].([]interface{})
		require.Len(t, creds, 2)
		first := creds[0].(map[string]interface{})
		assert.Equal(t, true, first["createdWhilePending"])
		assert.Equal(t, "cs-test", first["clientSideId"])
		assert.Len(t, first["rotateCommands"], 2)
		assert.NotContains(t, creds[1], "rotateCommands")
		assert.Len(t, out["rotateCommands"], 2)
		assert.Equal(t, signupcmd.RotateNote, out["rotateNote"])
		assert.Equal(t, map[string]interface{}{"accessTokensRevoked": float64(1), "membersRemoved": float64(0), "webhooksRemoved": float64(2)}, out["cleanup"])
		assert.NotContains(t, r.stdout, "api-claimed")
	})

	t.Run("an older server sends no credentials, and the output does not change", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimVerify", baseURI, pendingToken, verifyInput("123456")).Return(claimedAccount, nil).Once()

		r := h.run(t, "--email", email, "--code", "123456")

		require.NoError(t, r.err)
		assert.NotContains(t, r.stdout, "Keys:")
		assert.NotContains(t, r.stdout, "The claim removed")
	})
}

func TestClaimStatusForATokenThatWasNeverPending(t *testing.T) {
	notPending := &signup.APIError{StatusCode: 401, Code: "unauthorized", Message: "The access token is not a pending account's token."}

	t.Run("a working token has no pending account, and the command exits 0", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimStatus", baseURI, pendingToken).Return(signup.ClaimStatus{}, notPending).Once()
		h.client.On("CheckToken", baseURI, pendingToken).Return(nil).Once()

		r := h.run(t, "--status")

		require.NoError(t, r.err)
		assert.Equal(t, "State: none\nThe access token is not the token of a pending account, so there is no pending account to show.\n", r.stdout)
		assert.NotContains(t, r.stdout, "ldcli login")
	})

	t.Run("JSON has the state none", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("ClaimStatus", baseURI, pendingToken).Return(signup.ClaimStatus{}, notPending).Once()
		h.client.On("CheckToken", baseURI, pendingToken).Return(nil).Once()

		r := h.run(t, "--status")

		require.NoError(t, r.err)
		assert.JSONEq(t, `{"state":"none","tokenWorks":true}`, r.stdout)
	})

	t.Run("a rejected token gets ldcli login", func(t *testing.T) {
		h := newHarness(t)
		h.output = "json"
		h.client.On("ClaimStatus", baseURI, pendingToken).Return(signup.ClaimStatus{}, notPending).Once()
		h.client.On("CheckToken", baseURI, pendingToken).
			Return(&signup.APIError{StatusCode: 401, Code: "unauthorized", Message: "invalid access token"}).Once()

		r := h.run(t, "--status")

		require.Error(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.err.Error()), &out))
		assert.Equal(t, "unauthorized", out["code"])
		assert.Equal(t, "ldcli login", out["nextCommand"])
	})

	t.Run("a claimed code from caller-identity is the claimed state", func(t *testing.T) {
		h := newHarness(t)
		h.client.On("ClaimStatus", baseURI, pendingToken).Return(signup.ClaimStatus{}, notPending).Once()
		h.client.On("CheckToken", baseURI, pendingToken).
			Return(&signup.APIError{StatusCode: 401, Code: signup.CodePendingClaimed}).Once()

		r := h.run(t, "--status")

		require.NoError(t, r.err)
		assert.Equal(t, "This account was claimed. Run `ldcli login`.\n", r.stdout)
	})

	t.Run("with a pending record, a 401 keeps the claim advice and does not check the token", func(t *testing.T) {
		h := newHarness(t)
		h.pending = true
		h.client.On("ClaimStatus", baseURI, pendingToken).Return(signup.ClaimStatus{}, notPending).Once()

		r := h.run(t, "--status")

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "If you claimed it, run `ldcli login`.")
		h.client.AssertNotCalled(t, "CheckToken", mock.Anything, mock.Anything)
	})
}
