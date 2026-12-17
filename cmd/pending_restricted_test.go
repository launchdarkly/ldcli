package cmd_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/resources"
)

// A pending token gets 403 pending_account_restricted outside the default project.
func TestRestrictedPendingTokenThroughRoot(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"pending_account_restricted","message":"Claim this account to use this feature: run ` + "`ldcli claim`" + `."}`))
	}))
	t.Cleanup(server.Close)
	clients := cmd.APIClients{ResourcesClient: resources.NewClient("test")}

	for _, outputKind := range []string{"json", "plaintext"} {
		t.Run(outputKind, func(t *testing.T) {
			_, err := cmd.CallCmd(t, clients, analytics.NoopClientFn{}.Tracker(),
				[]string{"members", "list", "--access-token", "api-pending", "--base-uri", server.URL, "--output", outputKind})

			require.Error(t, err, "the command exits with a non-zero status")
			if outputKind == "json" {
				var out map[string]interface{}
				require.NoError(t, json.Unmarshal([]byte(err.Error()), &out))
				assert.Equal(t, "pending_account_restricted", out["code"])
				assert.Equal(t, "Claim this account to use this feature: run `ldcli claim`.", out["message"])
				assert.Equal(t, errors.PendingAccountRestrictedSuggestion, out["suggestion"])
				return
			}
			assert.Contains(t, err.Error(), "Claim this account to use this feature: run `ldcli claim`. (code: pending_account_restricted)")
			assert.Contains(t, err.Error(), "Suggestion: "+errors.PendingAccountRestrictedSuggestion)
		})
	}
}
