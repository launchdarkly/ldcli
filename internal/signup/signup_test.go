package signup_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/internal/resources"
	"github.com/launchdarkly/ldcli/internal/signup"
)

type request struct {
	path string
	body string
	auth string
}

func newServer(t *testing.T, status int, body string) (*httptest.Server, *request) {
	t.Helper()
	got := &request{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.path = r.URL.Path
		got.body = string(b)
		got.auth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)

	return server, got
}

func TestStart(t *testing.T) {
	t.Run("sends the email and the device name", func(t *testing.T) {
		server, got := newServer(t, http.StatusCreated, `{"email":"dev@example.com","outcome":"email_sent"}`)
		c := signup.NewClient(resources.NewClient("test"))

		err := c.Start(server.URL, signup.StartInput{Email: "dev@example.com", DeviceName: "laptop"})

		require.NoError(t, err)
		assert.Equal(t, "/internal/account/cli-signup", got.path)
		assert.JSONEq(t, `{"email":"dev@example.com","deviceName":"laptop"}`, got.body)
	})

	t.Run("returns ErrNotAvailable for a 404", func(t *testing.T) {
		server, _ := newServer(t, http.StatusNotFound, ``)
		c := signup.NewClient(resources.NewClient("test"))

		err := c.Start(server.URL, signup.StartInput{Email: "dev@example.com"})

		assert.ErrorIs(t, err, signup.ErrNotAvailable)
	})

	t.Run("returns an APIError with the code and message", func(t *testing.T) {
		server, _ := newServer(t, http.StatusTooManyRequests, `{"code":"rate_limited","message":"Too many requests"}`)
		c := signup.NewClient(resources.NewClient("test"))

		err := c.Start(server.URL, signup.StartInput{Email: "dev@example.com"})

		var apiErr *signup.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
		assert.Equal(t, "rate_limited", apiErr.Code)
		assert.Equal(t, "Too many requests", apiErr.Error())
	})
}

func TestVerify(t *testing.T) {
	input := signup.VerifyInput{Email: "dev@example.com", Code: "123456", DeviceName: "laptop", NewAccount: true}

	t.Run("returns the account", func(t *testing.T) {
		server, got := newServer(t, http.StatusCreated, `{
			"outcome": "account_created",
			"accessToken": "api-123",
			"accountId": "acct-1",
			"projectKey": "default",
			"environments": [{"key": "test", "name": "Test", "clientSideId": "cs-test"}, {"key": "production", "name": "Production", "clientSideId": "cs-prod"}],
			"passwordResetUrl": "https://app.example.com/reset/abc"
		}`)
		c := signup.NewClient(resources.NewClient("test"))

		res, err := c.Verify(server.URL, input)

		require.NoError(t, err)
		assert.Equal(t, "/internal/account/cli-signup/verify", got.path)
		assert.JSONEq(t, `{"email":"dev@example.com","code":"123456","deviceName":"laptop","newAccount":true}`, got.body)
		require.NotNil(t, res.Account)
		assert.Equal(t, "api-123", res.Account.AccessToken)
		assert.Equal(t, "acct-1", res.Account.AccountID)
		assert.Equal(t, "default", res.Account.ProjectKey)
		assert.Equal(t, []signup.Environment{{Key: "test", Name: "Test", ClientSideID: "cs-test"}, {Key: "production", Name: "Production", ClientSideID: "cs-prod"}}, res.Account.Environments)
		assert.Equal(t, "https://app.example.com/reset/abc", res.Account.PasswordResetURL)
		assert.Empty(t, res.JoinURL)
	})

	t.Run("makes the join path of a domain match absolute", func(t *testing.T) {
		server, _ := newServer(t, http.StatusOK, `{"outcome":"domain_match","joinUrl":"/welcome/onboard-tok"}`)
		c := signup.NewClient(resources.NewClient("test"))

		res, err := c.Verify(server.URL, input)

		require.NoError(t, err)
		assert.Nil(t, res.Account)
		assert.Equal(t, server.URL+"/welcome/onboard-tok", res.JoinURL)
	})

	t.Run("keeps an absolute join URL", func(t *testing.T) {
		server, _ := newServer(t, http.StatusOK, `{"outcome":"domain_match","joinUrl":"https://app.example.com/welcome/xyz"}`)
		c := signup.NewClient(resources.NewClient("test"))

		res, err := c.Verify(server.URL, input)

		require.NoError(t, err)
		assert.Equal(t, "https://app.example.com/welcome/xyz", res.JoinURL)
	})

	t.Run("returns an error for a domain match with no join URL", func(t *testing.T) {
		server, _ := newServer(t, http.StatusOK, `{"outcome":"domain_match"}`)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.Verify(server.URL, input)

		assert.ErrorContains(t, err, "no join link")
	})

	t.Run("returns an APIError for the trial limit", func(t *testing.T) {
		server, _ := newServer(t, http.StatusForbidden, `{"code":"trial_limit_reached","message":"This email address is already in the most trial accounts allowed. Run ldcli login to use an existing account."}`)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.Verify(server.URL, input)

		var apiErr *signup.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, signup.CodeTrialLimit, apiErr.Code)
		assert.Equal(t, http.StatusForbidden, apiErr.StatusCode)
	})

	t.Run("returns an APIError for an existing account", func(t *testing.T) {
		server, _ := newServer(t, http.StatusConflict, `{"code":"account_exists","message":"This email address already has a LaunchDarkly account. Run ldcli login to use it."}`)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.Verify(server.URL, input)

		var apiErr *signup.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, signup.CodeAccountExists, apiErr.Code)
		assert.Equal(t, http.StatusConflict, apiErr.StatusCode)
	})

	t.Run("returns the attempts left for a wrong code", func(t *testing.T) {
		server, _ := newServer(t, http.StatusBadRequest, `{"message":"Invalid verification code.","attemptsRemaining":3}`)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.Verify(server.URL, input)

		var apiErr *signup.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
		assert.Empty(t, apiErr.Code)
		assert.Equal(t, "Invalid verification code.", apiErr.Message)
		require.NotNil(t, apiErr.AttemptsRemaining)
		assert.Equal(t, 3, *apiErr.AttemptsRemaining)
	})

	t.Run("returns no attempts for an expired code", func(t *testing.T) {
		server, _ := newServer(t, http.StatusBadRequest, `{"message":"Verification code has expired. Please request a new code."}`)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.Verify(server.URL, input)

		var apiErr *signup.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Nil(t, apiErr.AttemptsRemaining)
	})

	t.Run("returns Retry-After for the IP lockout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"code":"rate_limited","message":"Too many requests, please try again later"}`))
		}))
		t.Cleanup(server.Close)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.Verify(server.URL, input)

		var apiErr *signup.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, signup.CodeRateLimited, apiErr.Code)
		assert.Equal(t, "60", apiErr.RetryAfter)
	})

	t.Run("returns ErrNotAvailable for a 404", func(t *testing.T) {
		server, _ := newServer(t, http.StatusNotFound, `{"code":"not_found","message":"Not found"}`)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.Verify(server.URL, input)

		assert.ErrorIs(t, err, signup.ErrNotAvailable)
	})

	t.Run("returns an error for a response with no token and no join URL", func(t *testing.T) {
		server, _ := newServer(t, http.StatusOK, `{}`)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.Verify(server.URL, input)

		assert.ErrorContains(t, err, "no access token")
	})
}

func TestCreatePending(t *testing.T) {
	t.Run("returns the pending account", func(t *testing.T) {
		server, got := newServer(t, http.StatusCreated, `{
			"accessToken": "api-pending",
			"sdkKey": "sdk-123",
			"claimUrl": "https://app.example.com/claim/tok",
			"expiresAt": "2026-12-22T10:00:00Z",
			"accountId": "acct-9",
			"projectKey": "default",
			"environments": [{"key": "test", "name": "Test", "clientSideId": "cs-test"}]
		}`)
		c := signup.NewClient(resources.NewClient("test"))

		res, err := c.CreatePending(server.URL, signup.PendingInput{DeviceName: "laptop"})

		require.NoError(t, err)
		assert.Equal(t, "/internal/account/cli-pending", got.path)
		assert.JSONEq(t, `{"deviceName":"laptop"}`, got.body)
		assert.Empty(t, got.auth)
		assert.Equal(t, signup.PendingAccount{
			AccessToken:  "api-pending",
			SDKKey:       "sdk-123",
			ClaimURL:     "https://app.example.com/claim/tok",
			ExpiresAt:    "2026-12-22T10:00:00Z",
			AccountID:    "acct-9",
			ProjectKey:   "default",
			Environments: []signup.Environment{{Key: "test", Name: "Test", ClientSideID: "cs-test"}},
		}, res)
	})

	t.Run("returns ErrNotAvailable for a 404", func(t *testing.T) {
		server, _ := newServer(t, http.StatusNotFound, ``)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.CreatePending(server.URL, signup.PendingInput{DeviceName: "laptop"})

		assert.ErrorIs(t, err, signup.ErrNotAvailable)
	})

	t.Run("returns an error for a response with no token", func(t *testing.T) {
		server, _ := newServer(t, http.StatusCreated, `{"sdkKey":"sdk-123"}`)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.CreatePending(server.URL, signup.PendingInput{DeviceName: "laptop"})

		assert.ErrorContains(t, err, "no access token")
	})
}

func TestClaimStart(t *testing.T) {
	t.Run("sends the pending token and the email", func(t *testing.T) {
		server, got := newServer(t, http.StatusCreated, `{}`)
		c := signup.NewClient(resources.NewClient("test"))

		res, err := c.ClaimStart(server.URL, "api-pending", signup.ClaimStartInput{Email: "dev@example.com", DeviceName: "laptop"})

		require.NoError(t, err)
		assert.Equal(t, signup.ClaimStartResult{}, res, "an older server sends no claim link")
		assert.Equal(t, "/internal/account/cli-claim", got.path)
		assert.Equal(t, "api-pending", got.auth)
		assert.JSONEq(t, `{"email":"dev@example.com","deviceName":"laptop"}`, got.body)
	})

	t.Run("returns an APIError for a 401", func(t *testing.T) {
		server, _ := newServer(t, http.StatusUnauthorized, `{"code":"unauthorized","message":"Invalid token"}`)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.ClaimStart(server.URL, "api-old", signup.ClaimStartInput{Email: "dev@example.com"})

		var apiErr *signup.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)
	})
}

func TestClaimVerify(t *testing.T) {
	t.Run("returns the claimed account", func(t *testing.T) {
		server, got := newServer(t, http.StatusOK, `{
			"accessToken": "api-claimed",
			"accountId": "acct-1",
			"projectKey": "default",
			"environments": [{"key": "test"}],
			"passwordResetUrl": "https://app.example.com/reset/abc"
		}`)
		c := signup.NewClient(resources.NewClient("test"))

		res, err := c.ClaimVerify(server.URL, "api-pending", signup.ClaimVerifyInput{Email: "dev@example.com", Code: "123456", DeviceName: "laptop"})

		require.NoError(t, err)
		assert.Equal(t, "/internal/account/cli-claim/verify", got.path)
		assert.Equal(t, "api-pending", got.auth)
		assert.JSONEq(t, `{"email":"dev@example.com","code":"123456","deviceName":"laptop"}`, got.body)
		assert.Equal(t, "api-claimed", res.AccessToken)
		assert.Equal(t, "https://app.example.com/reset/abc", res.PasswordResetURL)
	})

	t.Run("reads the outcome claimed", func(t *testing.T) {
		server, _ := newServer(t, http.StatusCreated, `{"outcome":"claimed","accessToken":"api-claimed","accountId":"acct-1",
			"projectKey":"default","environments":[{"key":"test","name":"Test","clientSideId":"cs-test"}],
			"passwordResetUrl":"https://app.example.com/forgot"}`)
		c := signup.NewClient(resources.NewClient("test"))

		res, err := c.ClaimVerify(server.URL, "api-pending", signup.ClaimVerifyInput{Email: "dev@example.com", Code: "123456"})

		require.NoError(t, err)
		assert.Equal(t, "api-claimed", res.AccessToken)
		assert.Equal(t, "https://app.example.com/forgot", res.PasswordResetURL)
	})

	t.Run("reads the outcome field of the signup verify shape", func(t *testing.T) {
		server, _ := newServer(t, http.StatusCreated, `{"outcome":"account_created","accessToken":"api-claimed","accountId":"acct-1",
			"projectKey":"default","environments":[{"key":"test","name":"Test","clientSideId":"cs-test"}]}`)
		c := signup.NewClient(resources.NewClient("test"))

		res, err := c.ClaimVerify(server.URL, "api-pending", signup.ClaimVerifyInput{Email: "dev@example.com", Code: "123456"})

		require.NoError(t, err)
		assert.Equal(t, "api-claimed", res.AccessToken)
		assert.Equal(t, []signup.Environment{{Key: "test", Name: "Test", ClientSideID: "cs-test"}}, res.Environments)
	})

	t.Run("returns an error for a domain match", func(t *testing.T) {
		server, _ := newServer(t, http.StatusOK, `{"outcome":"domain_match","joinUrl":"/welcome/xyz"}`)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.ClaimVerify(server.URL, "api-pending", signup.ClaimVerifyInput{Email: "dev@example.com", Code: "123456"})

		assert.ErrorContains(t, err, "no access token")
	})

	t.Run("returns the attempts left for a wrong code", func(t *testing.T) {
		server, _ := newServer(t, http.StatusBadRequest, `{"message":"Invalid verification code.","attemptsRemaining":2}`)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.ClaimVerify(server.URL, "api-pending", signup.ClaimVerifyInput{Email: "dev@example.com", Code: "000000"})

		var apiErr *signup.APIError
		require.ErrorAs(t, err, &apiErr)
		require.NotNil(t, apiErr.AttemptsRemaining)
		assert.Equal(t, 2, *apiErr.AttemptsRemaining)
	})

	t.Run("returns an APIError with the code", func(t *testing.T) {
		server, _ := newServer(t, http.StatusConflict, `{"code":"already_claimed","message":"Somebody claimed this account"}`)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.ClaimVerify(server.URL, "api-pending", signup.ClaimVerifyInput{Email: "dev@example.com", Code: "123456"})

		var apiErr *signup.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, signup.CodeAlreadyClaimed, apiErr.Code)
	})

	t.Run("returns ErrNotAvailable for a 404", func(t *testing.T) {
		server, _ := newServer(t, http.StatusNotFound, ``)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.ClaimVerify(server.URL, "api-pending", signup.ClaimVerifyInput{Email: "dev@example.com", Code: "123456"})

		assert.ErrorIs(t, err, signup.ErrNotAvailable)
	})
}

func TestIsCodeError(t *testing.T) {
	for _, code := range []string{"invalid_code", "code_expired", "max_attempts"} {
		assert.True(t, signup.IsCodeError(code), code)
	}
	for _, code := range []string{"", "invalid_request", "rate_limited"} {
		assert.False(t, signup.IsCodeError(code), code)
	}
}

func TestIsTrialLimit(t *testing.T) {
	assert.True(t, signup.IsTrialLimit("trial_limit_reached"))
	assert.True(t, signup.IsTrialLimit("trial_account_limit"))
	assert.False(t, signup.IsTrialLimit("forbidden"))
	assert.False(t, signup.IsTrialLimit(""))
}

func TestNewClaimLink(t *testing.T) {
	t.Run("returns the new claim link and both expiries", func(t *testing.T) {
		server, got := newServer(t, http.StatusOK, `{"claimUrl":"https://app.example.com/claim/new","claimLinkExpiresAt":"2026-12-18T10:00:00Z","accountExpiresAt":"2026-12-22T10:00:00Z"}`)
		c := signup.NewClient(resources.NewClient("test"))

		res, err := c.NewClaimLink(server.URL, "api-pending")

		require.NoError(t, err)
		assert.Equal(t, "/internal/account/cli-pending/claim-link", got.path)
		assert.Equal(t, "api-pending", got.auth)
		assert.Equal(t, signup.ClaimLink{ClaimURL: "https://app.example.com/claim/new", ClaimLinkExpiresAt: "2026-12-18T10:00:00Z", AccountExpiresAt: "2026-12-22T10:00:00Z"}, res)
	})

	t.Run("returns the APIError of the server", func(t *testing.T) {
		tests := map[string]struct {
			status int
			body   string
			code   string
		}{
			"401":            {http.StatusUnauthorized, `{"code":"unauthorized","message":"Invalid token"}`, "unauthorized"},
			"409 claimed":    {http.StatusConflict, `{"code":"already_claimed","message":"Already claimed"}`, signup.CodeAlreadyClaimed},
			"410 expired":    {http.StatusGone, `{"code":"expired","message":"Expired"}`, signup.CodeExpired},
			"429 rate limit": {http.StatusTooManyRequests, `{"code":"rate_limited","message":"Too many requests"}`, signup.CodeRateLimited},
		}
		for name, tt := range tests {
			t.Run(name, func(t *testing.T) {
				server, _ := newServer(t, tt.status, tt.body)
				c := signup.NewClient(resources.NewClient("test"))

				_, err := c.NewClaimLink(server.URL, "api-pending")

				var apiErr *signup.APIError
				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, tt.status, apiErr.StatusCode)
				assert.Equal(t, tt.code, apiErr.Code)
			})
		}
	})

	t.Run("returns ErrNotAvailable for a 404 from an older server", func(t *testing.T) {
		server, _ := newServer(t, http.StatusNotFound, ``)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.NewClaimLink(server.URL, "api-pending")

		assert.ErrorIs(t, err, signup.ErrNotAvailable)
	})
}

func TestCreatePendingReadsTheClaimLinkExpiry(t *testing.T) {
	server, _ := newServer(t, http.StatusCreated, `{"accessToken":"api-pending","claimUrl":"https://app.example.com/claim/tok","expiresAt":"2026-12-22T10:00:00Z","claimLinkExpiresAt":"2026-12-18T10:00:00Z"}`)
	c := signup.NewClient(resources.NewClient("test"))

	res, err := c.CreatePending(server.URL, signup.PendingInput{DeviceName: "laptop"})

	require.NoError(t, err)
	assert.Equal(t, "2026-12-18T10:00:00Z", res.ClaimLinkExpiresAt)
	assert.Equal(t, "2026-12-22T10:00:00Z", res.ExpiresAt)
}

func TestClaimStatus(t *testing.T) {
	t.Run("returns the pending state and both expiries", func(t *testing.T) {
		server, got := newServer(t, http.StatusOK, `{"state":"pending","accountExpiresAt":"2026-12-20T10:00:00Z","claimLinkExpiresAt":"2026-12-17T11:00:00Z"}`)
		c := signup.NewClient(resources.NewClient("test"))

		res, err := c.ClaimStatus(server.URL, "api-pending")

		require.NoError(t, err)
		assert.Equal(t, "/internal/account/cli-pending/status", got.path)
		assert.Equal(t, "api-pending", got.auth)
		assert.Equal(t, signup.ClaimStatus{State: "pending", AccountExpiresAt: "2026-12-20T10:00:00Z", ClaimLinkExpiresAt: "2026-12-17T11:00:00Z"}, res)
	})

	t.Run("returns an APIError for a claimed account", func(t *testing.T) {
		server, _ := newServer(t, http.StatusUnauthorized, `{"code":"pending_account_claimed","message":"This account was claimed. Run `+"`ldcli login`"+`."}`)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.ClaimStatus(server.URL, "api-pending")

		var apiErr *signup.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, 401, apiErr.StatusCode)
		assert.Equal(t, signup.CodePendingClaimed, apiErr.Code)
	})

	t.Run("returns an APIError for an expired account", func(t *testing.T) {
		server, _ := newServer(t, http.StatusGone, `{"code":"pending_account_expired","message":"Expired"}`)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.ClaimStatus(server.URL, "api-pending")

		var apiErr *signup.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, 410, apiErr.StatusCode)
	})
}

func TestClaimStartReadsTheNewClaimLink(t *testing.T) {
	server, _ := newServer(t, http.StatusCreated, `{"email":"dev@example.com","outcome":"email_sent",
		"claimUrl":"/claim/new","claimLinkExpiresAt":"2026-12-17T11:00:00Z","accountExpiresAt":"2026-12-20T10:00:00Z"}`)
	c := signup.NewClient(resources.NewClient("test"))

	res, err := c.ClaimStart(server.URL, "api-pending", signup.ClaimStartInput{Email: "dev@example.com"})

	require.NoError(t, err)
	assert.Equal(t, signup.ClaimStartResult{
		ClaimURL:           server.URL + "/claim/new",
		ClaimLinkExpiresAt: "2026-12-17T11:00:00Z",
		AccountExpiresAt:   "2026-12-20T10:00:00Z",
	}, res)
}

func TestClaimVerifyReadsCredentialsAndCleanup(t *testing.T) {
	server, _ := newServer(t, http.StatusCreated, `{"outcome":"claimed","accessToken":"api-claimed","accountId":"acct-1",
		"projectKey":"default","environments":[{"key":"test"}],
		"credentials":[{"projectKey":"default","environmentKey":"test","environmentName":"Test","clientSideId":"cs-test",
			"hasSdkKey":true,"hasMobileKey":false,"rotateSdkKeyPath":"/api/v2/projects/default/environments/test/apiKey",
			"createdWhilePending":true}],
		"cleanup":{"accessTokensRevoked":1,"membersRemoved":0,"webhooksRemoved":2}}`)
	c := signup.NewClient(resources.NewClient("test"))

	res, err := c.ClaimVerify(server.URL, "api-pending", signup.ClaimVerifyInput{Email: "dev@example.com", Code: "123456"})

	require.NoError(t, err)
	assert.Equal(t, []signup.Credential{{
		ProjectKey: "default", EnvironmentKey: "test", EnvironmentName: "Test", ClientSideID: "cs-test",
		HasSDKKey: true, RotateSDKKeyPath: "/api/v2/projects/default/environments/test/apiKey", CreatedWhilePending: true,
	}}, res.Credentials)
	assert.Equal(t, &signup.Cleanup{AccessTokensRevoked: 1, WebhooksRemoved: 2}, res.Cleanup)
}

func TestClaimStatusReadsClaimedAt(t *testing.T) {
	server, _ := newServer(t, http.StatusOK, `{"state":"claimed","claimedAt":"2026-12-17T09:30:00Z"}`)
	c := signup.NewClient(resources.NewClient("test"))

	res, err := c.ClaimStatus(server.URL, "api-claimed")

	require.NoError(t, err)
	assert.Equal(t, signup.ClaimStatus{State: signup.StateClaimed, ClaimedAt: "2026-12-17T09:30:00Z"}, res)
}

func TestCheckToken(t *testing.T) {
	t.Run("a working token gives nil", func(t *testing.T) {
		server, got := newServer(t, http.StatusOK, `{"accountId":"acct-1"}`)
		c := signup.NewClient(resources.NewClient("test"))

		require.NoError(t, c.CheckToken(server.URL, "api-x"))
		assert.Equal(t, "/api/v2/caller-identity", got.path)
		assert.Equal(t, "api-x", got.auth)
	})

	t.Run("a rejected token gives the API error", func(t *testing.T) {
		server, _ := newServer(t, http.StatusUnauthorized, `{"code":"unauthorized","message":"invalid access token"}`)
		c := signup.NewClient(resources.NewClient("test"))

		err := c.CheckToken(server.URL, "api-x")

		var apiErr *signup.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, 401, apiErr.StatusCode)
		assert.Equal(t, "unauthorized", apiErr.Code)
	})
}
