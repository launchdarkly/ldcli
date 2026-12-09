package env_test

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	envcmd "github.com/launchdarkly/ldcli/cmd/env"
)

func runArgs(f *fakeServer, token, environment string, command ...string) []string {
	args := append([]string{"env", "run"}, targetArgs(f, token, environment)...)
	return append(append(args, "--"), command...)
}

func skipOnWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test uses sh")
	}
}

func TestRun(t *testing.T) {
	skipOnWindows(t)

	t.Run("the child gets all values", func(t *testing.T) {
		f := newFakeServer(t)
		f.seed("demo", "production", "DATABASE_URL", "secret", "postgres://demo-prod")
		f.seed("demo", "production", "API_KEY", "sensitive", "sk-demo-123")
		f.seed("demo", "production", "LOG_LEVEL", "plain", "info")

		r := runEnv(t, "", runArgs(f, resolveToken, "production",
			"sh", "-c", `printf '%s|%s|%s' "$DATABASE_URL" "$API_KEY" "$LOG_LEVEL"`)...)

		require.NoError(t, r.err)
		assert.Equal(t, "postgres://demo-prod|sk-demo-123|info", r.stdout)
	})

	t.Run("the values replace the same names in the parent environment", func(t *testing.T) {
		t.Setenv("LOG_LEVEL", "debug")
		f := newFakeServer(t)
		f.seed("demo", "production", "LOG_LEVEL", "plain", "info")

		r := runEnv(t, "", runArgs(f, resolveToken, "production", "sh", "-c", `printf '%s' "$LOG_LEVEL"`)...)

		require.NoError(t, r.err)
		assert.Equal(t, "info", r.stdout)
	})

	t.Run("the child does not get LD_ACCESS_TOKEN", func(t *testing.T) {
		t.Setenv("LD_ACCESS_TOKEN", resolveToken)
		f := newFakeServer(t)
		f.seed("demo", "production", "LOG_LEVEL", "plain", "info")

		r := runEnv(t, "", "env", "run", "--base-uri", f.URL(), "--project", "demo", "--environment", "production",
			"--", "sh", "-c", `printf '%s:%s' "${LD_ACCESS_TOKEN-unset}" "$LOG_LEVEL"`)

		require.NoError(t, r.err)
		assert.Equal(t, "unset:info", r.stdout)
	})

	t.Run("the exit code of the child passes through", func(t *testing.T) {
		f := newFakeServer(t)

		r := runEnv(t, "", runArgs(f, resolveToken, "production", "sh", "-c", "exit 7")...)

		var exitErr *envcmd.ExitError
		require.ErrorAs(t, r.err, &exitErr)
		assert.Equal(t, 7, exitErr.Code)
	})

	t.Run("the child gets stdin and its arguments without a shell", func(t *testing.T) {
		f := newFakeServer(t)

		r := runEnv(t, "from stdin", runArgs(f, resolveToken, "production",
			"sh", "-c", `cat; printf ' %s' "$1"`, "sh", "a b; echo injected")...)

		require.NoError(t, r.err)
		assert.Equal(t, "from stdin a b; echo injected", r.stdout)
	})

	t.Run("flags after the command go to the command", func(t *testing.T) {
		f := newFakeServer(t)

		r := runEnv(t, "", "env", "run", "--base-uri", f.URL(), "--access-token", resolveToken,
			"--project", "demo", "--environment", "production", "sh", "-c", `printf '%s' "$1"`, "sh", "--project")

		require.NoError(t, r.err)
		assert.Equal(t, "--project", r.stdout)
	})

	t.Run("refuses LD_ names from the server", func(t *testing.T) {
		f := newFakeServer(t)
		f.seed("demo", "production", "LD_SDK_KEY", "secret", "sdk-should-not-pass")

		r := runEnv(t, "", runArgs(f, resolveToken, "production", "sh", "-c", "echo ran")...)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "LD_")
		assert.NotContains(t, r.err.Error(), "sdk-should-not-pass")
		assert.NotContains(t, r.stdout, "ran")
	})

	t.Run("does not run the command if resolve fails", func(t *testing.T) {
		f := newFakeServer(t)
		f.errorStatus = 500
		f.errorBody = `{"code":"internal","message":"failed for postgres://demo-prod"}`

		r := runEnv(t, "", runArgs(f, resolveToken, "production", "sh", "-c", "echo ran")...)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), "HTTP 500")
		assert.NotContains(t, r.err.Error()+r.stdout+r.stderr, "postgres://demo-prod")
		assert.NotContains(t, r.stdout, "ran")
	})

	t.Run("a missing command fails before resolve", func(t *testing.T) {
		f := newFakeServer(t)
		f.errorStatus = 500

		r := runEnv(t, "", runArgs(f, resolveToken, "production", "ldcli-no-such-command")...)

		require.Error(t, r.err)
		assert.Contains(t, r.err.Error(), `cannot find the command "ldcli-no-such-command"`)
	})

	t.Run("needs a command", func(t *testing.T) {
		f := newFakeServer(t)

		r := runEnv(t, "", runArgs(f, resolveToken, "production")...)

		require.Error(t, r.err)
	})

	t.Run("the demo script passes", func(t *testing.T) {
		f := newFakeServer(t)
		f.seed("demo", "production", "DATABASE_URL", "secret", "postgres://demo-prod")
		f.seed("demo", "production", "API_KEY", "sensitive", "sk-demo-123")
		f.seed("demo", "production", "LOG_LEVEL", "plain", "info")
		t.Setenv("LD_ACCESS_TOKEN", "not-for-the-child")
		script, err := filepath.Abs("../../examples/env/check-env.sh")
		require.NoError(t, err)

		r := runEnv(t, "", runArgs(f, resolveToken, "production", script)...)

		require.NoError(t, r.err)
		assert.Equal(t, "OK: 3 values loaded\n", r.stdout)
	})
}
