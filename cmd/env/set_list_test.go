package env_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSet(t *testing.T) {
	t.Run("creates a variable from stdin and removes one trailing newline", func(t *testing.T) {
		f := newFakeServer(t)

		r := runEnv(t, "postgres://demo-prod\n", append([]string{"env", "set", "DATABASE_URL", "--kind", "secret"}, targetArgs(f, adminToken, "production")...)...)

		require.NoError(t, r.err)
		assert.Equal(t, "Created DATABASE_URL (secret) in production. Version 1.\n", r.stdout)
		v := f.get("demo", "production", "DATABASE_URL")
		require.NotNil(t, v)
		assert.Equal(t, "postgres://demo-prod", v.value)
		assert.Equal(t, "secret", v.kind)
		assert.NotContains(t, r.stdout+r.stderr, "postgres://demo-prod")
	})

	t.Run("updates a variable", func(t *testing.T) {
		f := newFakeServer(t)
		f.seed("demo", "production", "LOG_LEVEL", "plain", "info")

		r := runEnv(t, "debug", append([]string{"env", "set", "LOG_LEVEL", "--kind", "plain"}, targetArgs(f, adminToken, "production")...)...)

		require.NoError(t, r.err)
		assert.Equal(t, "Updated LOG_LEVEL (plain) in production. Version 2.\n", r.stdout)
		assert.Equal(t, "debug", f.get("demo", "production", "LOG_LEVEL").value)
	})

	t.Run("json output has no protected value", func(t *testing.T) {
		f := newFakeServer(t)

		r := runEnv(t, "s3cr3t", append([]string{"env", "set", "API_KEY", "--kind", "sensitive", "--output", "json"}, targetArgs(f, adminToken, "production")...)...)

		require.NoError(t, r.err)
		var got map[string]any
		require.NoError(t, json.Unmarshal([]byte(r.stdout), &got))
		assert.Equal(t, "API_KEY", got["key"])
		assert.NotContains(t, got, "value")
	})

	t.Run("a kind change shows the conflict", func(t *testing.T) {
		f := newFakeServer(t)
		f.seed("demo", "production", "DATABASE_URL", "secret", "x")

		r := runEnv(t, "y", append([]string{"env", "set", "DATABASE_URL", "--kind", "plain"}, targetArgs(f, adminToken, "production")...)...)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "HTTP 409")
		assert.Equal(t, "secret", f.get("demo", "production", "DATABASE_URL").kind)
	})

	t.Run("refuses keys that start with LD_", func(t *testing.T) {
		f := newFakeServer(t)

		r := runEnv(t, "x", append([]string{"env", "set", "ld_access_token", "--kind", "plain"}, targetArgs(f, adminToken, "production")...)...)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "reserved")
	})

	t.Run("refuses a value that is too large", func(t *testing.T) {
		f := newFakeServer(t)

		r := runEnv(t, strings.Repeat("a", 64*1024+1), append([]string{"env", "set", "BIG", "--kind", "plain"}, targetArgs(f, adminToken, "production")...)...)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "larger than 64 KiB")
		assert.Nil(t, f.get("demo", "production", "BIG"))
	})

	t.Run("refuses a value that contains NUL", func(t *testing.T) {
		f := newFakeServer(t)

		r := runEnv(t, "a\x00b", append([]string{"env", "set", "NUL", "--kind", "plain"}, targetArgs(f, adminToken, "production")...)...)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "NUL")
	})

	t.Run("does not take the value as an argument", func(t *testing.T) {
		f := newFakeServer(t)

		r := runEnv(t, "", append([]string{"env", "set", "KEY", "value", "--kind", "plain"}, targetArgs(f, adminToken, "production")...)...)

		require.Error(t, r.err)
		assert.Nil(t, f.get("demo", "production", "KEY"))
	})

	t.Run("needs --kind", func(t *testing.T) {
		f := newFakeServer(t)

		r := runEnv(t, "x", append([]string{"env", "set", "KEY"}, targetArgs(f, adminToken, "production")...)...)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "kind")
	})

	t.Run("needs --project and --environment", func(t *testing.T) {
		f := newFakeServer(t)

		r := runEnv(t, "x", "env", "set", "KEY", "--kind", "plain", "--base-uri", f.URL(), "--access-token", adminToken)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "--project and --environment are required")
	})

	t.Run("an error body with the value is not shown", func(t *testing.T) {
		f := newFakeServer(t)
		f.errorStatus = http.StatusBadRequest
		f.errorBody = `{"code":"invalid_request","message":"bad value hunter2"}`

		r := runEnv(t, "hunter2", append([]string{"env", "set", "KEY", "--kind", "secret"}, targetArgs(f, adminToken, "production")...)...)

		require.Error(t, r.err)
		assert.NotContains(t, r.err.Error()+r.stdout+r.stderr, "hunter2")
		assert.Contains(t, r.err.Error(), "HTTP 400 (invalid_request)")
	})
}

func TestList(t *testing.T) {
	t.Run("shows plain values and hides protected values", func(t *testing.T) {
		f := newFakeServer(t)
		f.seed("demo", "production", "LOG_LEVEL", "plain", "info")
		f.seed("demo", "production", "API_KEY", "sensitive", "sensitive-value")
		f.seed("demo", "production", "DATABASE_URL", "secret", "secret-value")

		r := runEnv(t, "", append([]string{"env", "list"}, targetArgs(f, adminToken, "production")...)...)

		require.NoError(t, r.err)
		assert.Contains(t, r.stdout, "KEY")
		assert.Regexp(t, `LOG_LEVEL\s+plain\s+info\s`, r.stdout)
		assert.Regexp(t, `API_KEY\s+sensitive\s+\*\*\*\*\*\*\*\*\s`, r.stdout)
		assert.Regexp(t, `DATABASE_URL\s+secret\s+\(hidden\)\s`, r.stdout)
		assert.NotContains(t, r.stdout, "sensitive-value")
		assert.NotContains(t, r.stdout, "secret-value")
	})

	t.Run("escapes control characters in plain values", func(t *testing.T) {
		f := newFakeServer(t)
		f.seed("demo", "production", "BANNER", "plain", "a\x1b[2Jb\nc")

		r := runEnv(t, "", append([]string{"env", "list"}, targetArgs(f, adminToken, "production")...)...)

		require.NoError(t, r.err)
		assert.NotContains(t, r.stdout, "\x1b")
		assert.Contains(t, r.stdout, `"a\x1b[2Jb\nc"`)
	})

	t.Run("environments are separate", func(t *testing.T) {
		f := newFakeServer(t)
		f.seed("demo", "production", "LOG_LEVEL", "plain", "info")
		f.seed("demo", "staging", "LOG_LEVEL", "plain", "debug")

		r := runEnv(t, "", append([]string{"env", "list"}, targetArgs(f, adminToken, "staging")...)...)

		require.NoError(t, r.err)
		assert.Contains(t, r.stdout, "debug")
		assert.NotContains(t, r.stdout, "info")
	})

	t.Run("json output", func(t *testing.T) {
		f := newFakeServer(t)
		f.seed("demo", "production", "LOG_LEVEL", "plain", "info")

		r := runEnv(t, "", append([]string{"env", "list", "--output", "json"}, targetArgs(f, adminToken, "production")...)...)

		require.NoError(t, r.err)
		var got struct {
			Items []map[string]any `json:"items"`
		}
		require.NoError(t, json.Unmarshal([]byte(r.stdout), &got))
		require.Len(t, got.Items, 1)
		assert.Equal(t, "info", got.Items[0]["value"])
	})

	t.Run("json output keeps only --fields", func(t *testing.T) {
		f := newFakeServer(t)
		f.seed("demo", "production", "LOG_LEVEL", "plain", "info")

		r := runEnv(t, "", append([]string{"env", "list", "--output", "json", "--fields", "key,kind"}, targetArgs(f, adminToken, "production")...)...)

		require.NoError(t, r.err)
		var got struct {
			Items []map[string]any `json:"items"`
		}
		require.NoError(t, json.Unmarshal([]byte(r.stdout), &got))
		assert.Equal(t, []map[string]any{{"key": "LOG_LEVEL", "kind": "plain"}}, got.Items)
	})

	t.Run("plaintext output warns that --fields is ignored", func(t *testing.T) {
		f := newFakeServer(t)
		f.seed("demo", "production", "LOG_LEVEL", "plain", "info")

		r := runEnv(t, "", append([]string{"env", "list", "--fields", "key"}, targetArgs(f, adminToken, "production")...)...)

		require.NoError(t, r.err)
		assert.Contains(t, r.stdout, "LOG_LEVEL")
		assert.Contains(t, r.stderr, "--fields is only supported with JSON output")
	})

	t.Run("empty environment shows how to add a variable", func(t *testing.T) {
		f := newFakeServer(t)

		r := runEnv(t, "", append([]string{"env", "list"}, targetArgs(f, adminToken, "production")...)...)

		require.NoError(t, r.err)
		assert.Contains(t, r.stdout, "No variables in production")
		assert.Contains(t, r.stdout, "ldcli env set")
	})

	t.Run("a token without permission gets 403", func(t *testing.T) {
		f := newFakeServer(t)

		r := runEnv(t, "", append([]string{"env", "list"}, targetArgs(f, resolveToken, "production")...)...)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "HTTP 403")
	})

	t.Run("reads the access token from LD_ACCESS_TOKEN", func(t *testing.T) {
		f := newFakeServer(t)
		t.Setenv("LD_ACCESS_TOKEN", adminToken)

		r := runEnv(t, "", "env", "list", "--base-uri", f.URL(), "--project", "demo", "--environment", "production")

		require.NoError(t, r.err)
	})
}
