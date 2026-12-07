package env_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReveal(t *testing.T) {
	t.Run("shows a sensitive value", func(t *testing.T) {
		f := newFakeServer(t)
		f.seed("demo", "production", "API_KEY", "sensitive", "sk-demo-123")

		r := runEnv(t, "", append([]string{"env", "reveal", "API_KEY"}, targetArgs(f, adminToken, "production")...)...)

		require.NoError(t, r.err)
		assert.Equal(t, "sk-demo-123\n", r.stdout)
	})

	t.Run("json output", func(t *testing.T) {
		f := newFakeServer(t)
		f.seed("demo", "production", "API_KEY", "sensitive", "sk-demo-123")

		r := runEnv(t, "", append([]string{"env", "reveal", "API_KEY", "--output", "json"}, targetArgs(f, adminToken, "production")...)...)

		require.NoError(t, r.err)
		var got map[string]string
		require.NoError(t, json.Unmarshal([]byte(r.stdout), &got))
		assert.Equal(t, map[string]string{"key": "API_KEY", "value": "sk-demo-123"}, got)
	})

	t.Run("refuses a secret", func(t *testing.T) {
		f := newFakeServer(t)
		f.seed("demo", "production", "DATABASE_URL", "secret", "postgres://demo-prod")

		r := runEnv(t, "", append([]string{"env", "reveal", "DATABASE_URL"}, targetArgs(f, adminToken, "production")...)...)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "only sensitive variables can be revealed")
		assert.NotContains(t, r.stdout+r.err.Error(), "postgres://demo-prod")
	})

	t.Run("a token without permission gets 403", func(t *testing.T) {
		f := newFakeServer(t)
		f.seed("demo", "production", "API_KEY", "sensitive", "sk-demo-123")

		r := runEnv(t, "", append([]string{"env", "reveal", "API_KEY"}, targetArgs(f, resolveToken, "production")...)...)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "HTTP 403")
		assert.NotContains(t, r.stdout, "sk-demo-123")
	})

	t.Run("a missing variable gets 404", func(t *testing.T) {
		f := newFakeServer(t)

		r := runEnv(t, "", append([]string{"env", "reveal", "NOPE"}, targetArgs(f, adminToken, "production")...)...)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "HTTP 404")
	})
}
