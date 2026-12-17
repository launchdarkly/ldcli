package cmd_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd"
	signupcmd "github.com/launchdarkly/ldcli/cmd/signup"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/config"
	"github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/resources"
)

type rootRun struct {
	stdout, stderr string
	err            error
}

// executeRoot runs args through RootCmd.Execute, as main does. Every
// stream is a terminal if tty is true.
func executeRoot(t *testing.T, tty bool, clients cmd.APIClients, args ...string) rootRun {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("LD_ACCESS_TOKEN", "")
	t.Setenv("LD_OUTPUT", "")

	rootCmd, err := cmd.NewRootCommand(
		config.NewService(&resources.MockClient{}),
		analytics.NoopClientFn{}.Tracker(),
		clients,
		"test",
		false,
		func() bool { return tty },
		func(string) string { return "" },
	)
	require.NoError(t, err)
	rootCmd.SetStderrIsTerminal(func() bool { return tty })
	rootCmd.SetStdinIsTerminal(func() bool { return tty })
	var stdout, stderr bytes.Buffer
	rootCmd.Cmd().SetOut(&stdout)
	rootCmd.Cmd().SetErr(&stderr)
	rootCmd.Cmd().SetArgs(args)
	err = rootCmd.Execute()

	return rootRun{stdout: stdout.String(), stderr: stderr.String(), err: err}
}

func serverWith(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)

	return server
}

// After a claim, the server revokes the pending token with 401 pending_account_claimed on every route.
func TestClaimedPendingTokenThroughRoot(t *testing.T) {
	server := serverWith(t, http.StatusUnauthorized,
		`{"code":"pending_account_claimed","message":"This account was claimed. Run `+"`ldcli login`"+`."}`)
	clients := cmd.APIClients{ResourcesClient: resources.NewClient("test")}

	t.Run("plaintext has only the claimed message, and no reminder", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		require.NoError(t, signupcmd.SavePendingMarker("api-pending", "2026-12-20T10:00:00Z", ""))

		r := executeRoot(t, true, clients, "members", "list", "--access-token", "api-pending", "--base-uri", server.URL, "--output", "plaintext")

		require.Error(t, r.err, "the command exits with a non-zero status")
		assert.Equal(t, errors.PendingAccountClaimedMessage, r.err.Error())
		assert.Empty(t, r.stderr, "no reminder to claim")
		assert.Empty(t, signupcmd.PendingNudge("api-pending"), "the record of the pending account is gone")
	})

	t.Run("the record of another token stays", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		require.NoError(t, signupcmd.SavePendingMarker("api-other", "2026-12-20T10:00:00Z", ""))

		r := executeRoot(t, false, clients, "members", "list", "--access-token", "api-pending", "--base-uri", server.URL, "--output", "plaintext")

		require.Error(t, r.err)
		assert.NotEmpty(t, signupcmd.PendingNudge("api-other"))
	})

	t.Run("JSON has the code and the claimed message", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())

		r := executeRoot(t, false, clients, "members", "list", "--access-token", "api-pending", "--base-uri", server.URL, "--output", "json")

		require.Error(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.err.Error()), &out))
		assert.Equal(t, "pending_account_claimed", out["code"])
		assert.Equal(t, errors.PendingAccountClaimedMessage, out["message"])
		assert.NotContains(t, out, "suggestion")
	})
}

// A pending account that goes over a volume limit gets 403 pending_account_quota_exceeded.
func TestQuotaExceededThroughRoot(t *testing.T) {
	message := "Pending accounts are limited to 50 flags. Claim this account to remove the limit: run `ldcli claim`."
	server := serverWith(t, http.StatusForbidden,
		`{"code":"pending_account_quota_exceeded","message":"`+message+`","limit":"maxFlags","max":50}`)
	clients := cmd.APIClients{ResourcesClient: resources.NewClient("test")}

	t.Run("JSON has the server message, limit, max, and the claim suggestion", func(t *testing.T) {
		r := executeRoot(t, false, clients, "members", "list", "--access-token", "api-pending", "--base-uri", server.URL, "--output", "json")

		require.Error(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.err.Error()), &out))
		assert.Equal(t, "pending_account_quota_exceeded", out["code"])
		assert.Equal(t, message, out["message"])
		assert.Equal(t, "maxFlags", out["limit"])
		assert.Equal(t, float64(50), out["max"])
		assert.Equal(t, errors.PendingAccountQuotaSuggestion, out["suggestion"])
	})

	t.Run("plaintext has the server message and the claim suggestion", func(t *testing.T) {
		r := executeRoot(t, false, clients, "members", "list", "--access-token", "api-pending", "--base-uri", server.URL, "--output", "plaintext")

		require.Error(t, r.err)
		assert.Equal(t, message+" (code: pending_account_quota_exceeded)\nSuggestion: "+errors.PendingAccountQuotaSuggestion, r.err.Error())
	})
}

func TestLoggedOutHint(t *testing.T) {
	clients := cmd.APIClients{ResourcesClient: &resources.MockClient{}}

	t.Run("plaintext with no terminal adds one line", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())

		r := executeRoot(t, false, clients, "members", "list", "--output", "plaintext")

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), `required flag(s) "access-token" not set`)
		assert.True(t, len(r.err.Error()) > len(cmd.LoggedOutHint))
		assert.Equal(t, cmd.LoggedOutHint, r.err.Error()[len(r.err.Error())-len(cmd.LoggedOutHint):], "the hint is the last line")
	})

	t.Run("JSON with no terminal has the hint as the suggestion", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())

		r := executeRoot(t, false, clients, "members", "list", "--output", "json")

		require.Error(t, r.err)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(r.err.Error()), &out))
		assert.Equal(t, "no_access_token", out["code"])
		assert.Contains(t, out["message"], `required flag(s) "access-token" not set`)
		assert.Equal(t, cmd.LoggedOutHint, out["suggestion"])
	})

	t.Run("a terminal gets the error as before", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())

		r := executeRoot(t, true, clients, "members", "list", "--output", "plaintext")

		require.Error(t, r.err)
		assert.NotContains(t, r.err.Error(), cmd.LoggedOutHint)
	})

	t.Run("an error with a token gets no hint", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		server := serverWith(t, http.StatusNotFound, `{"code":"not_found","message":"Not Found"}`)

		r := executeRoot(t, false, cmd.APIClients{ResourcesClient: resources.NewClient("test")},
			"members", "list", "--access-token", "api-x", "--base-uri", server.URL, "--output", "plaintext")

		require.Error(t, r.err)
		assert.NotContains(t, r.err.Error(), cmd.LoggedOutHint)
	})
}
