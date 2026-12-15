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
		server, got := newServer(t, http.StatusCreated, `{}`)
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
			"accessToken": "api-123",
			"accountId": "acct-1",
			"projectKey": "default",
			"environments": [{"key": "test", "name": "Test"}, {"key": "production", "name": "Production"}],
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
		assert.Equal(t, []signup.Environment{{Key: "test", Name: "Test"}, {Key: "production", Name: "Production"}}, res.Account.Environments)
		assert.Equal(t, "https://app.example.com/reset/abc", res.Account.PasswordResetURL)
		assert.Empty(t, res.JoinURL)
	})

	t.Run("returns the join URL for a domain match with status 200", func(t *testing.T) {
		server, _ := newServer(t, http.StatusOK, `{"code":"domain_match","joinUrl":"https://app.example.com/join/xyz"}`)
		c := signup.NewClient(resources.NewClient("test"))

		res, err := c.Verify(server.URL, input)

		require.NoError(t, err)
		assert.Nil(t, res.Account)
		assert.Equal(t, "https://app.example.com/join/xyz", res.JoinURL)
	})

	t.Run("returns the join URL for a domain match with status 409", func(t *testing.T) {
		server, _ := newServer(t, http.StatusConflict, `{"code":"domain_match","message":"An account exists for this domain","joinUrl":"https://app.example.com/join/xyz"}`)
		c := signup.NewClient(resources.NewClient("test"))

		res, err := c.Verify(server.URL, input)

		require.NoError(t, err)
		assert.Equal(t, "https://app.example.com/join/xyz", res.JoinURL)
	})

	t.Run("returns an APIError for the trial limit", func(t *testing.T) {
		server, _ := newServer(t, http.StatusForbidden, `{"code":"trial_limit_reached","message":"This email address has too many trial accounts"}`)
		c := signup.NewClient(resources.NewClient("test"))

		_, err := c.Verify(server.URL, input)

		var apiErr *signup.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, signup.CodeTrialLimit, apiErr.Code)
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
			"expiresAt": "2026-12-22T10:00:00Z"
		}`)
		c := signup.NewClient(resources.NewClient("test"))

		res, err := c.CreatePending(server.URL, signup.PendingInput{DeviceName: "laptop"})

		require.NoError(t, err)
		assert.Equal(t, "/internal/account/cli-pending", got.path)
		assert.JSONEq(t, `{"deviceName":"laptop"}`, got.body)
		assert.Empty(t, got.auth)
		assert.Equal(t, signup.PendingAccount{
			AccessToken: "api-pending",
			SDKKey:      "sdk-123",
			ClaimURL:    "https://app.example.com/claim/tok",
			ExpiresAt:   "2026-12-22T10:00:00Z",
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

		err := c.ClaimStart(server.URL, "api-pending", signup.ClaimStartInput{Email: "dev@example.com", DeviceName: "laptop"})

		require.NoError(t, err)
		assert.Equal(t, "/internal/account/cli-claim", got.path)
		assert.Equal(t, "api-pending", got.auth)
		assert.JSONEq(t, `{"email":"dev@example.com","deviceName":"laptop"}`, got.body)
	})

	t.Run("returns an APIError for a 401", func(t *testing.T) {
		server, _ := newServer(t, http.StatusUnauthorized, `{"code":"unauthorized","message":"Invalid token"}`)
		c := signup.NewClient(resources.NewClient("test"))

		err := c.ClaimStart(server.URL, "api-old", signup.ClaimStartInput{Email: "dev@example.com"})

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
