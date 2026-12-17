package cmd_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd"
	signupcmd "github.com/launchdarkly/ldcli/cmd/signup"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/config"
	"github.com/launchdarkly/ldcli/internal/resources"
)

const claimReminder = "run ldcli claim to keep this account. LaunchDarkly deletes it on 2026-12-22 10:00 UTC.\n"

// runForReminder runs args through RootCmd.Execute, which shows the reminder.
func runForReminder(t *testing.T, stdoutTTY, stderrTTY bool, args ...string) string {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("LD_ACCESS_TOKEN", "")
	t.Setenv("LD_OUTPUT", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	require.NoError(t, signupcmd.SavePendingMarker("api-pending", "2026-12-22T10:00:00Z", ""))

	rootCmd, err := cmd.NewRootCommand(
		config.NewService(&resources.MockClient{}),
		analytics.NoopClientFn{}.Tracker(),
		cmd.APIClients{},
		"test",
		false,
		func() bool { return stdoutTTY },
		func(string) string { return "" },
	)
	require.NoError(t, err)
	rootCmd.SetStderrIsTerminal(func() bool { return stderrTTY })
	var stdout, stderr bytes.Buffer
	rootCmd.Cmd().SetOut(&stdout)
	rootCmd.Cmd().SetErr(&stderr)
	rootCmd.Cmd().SetArgs(args)
	_ = rootCmd.Execute()

	return stderr.String()
}

func TestClaimReminder(t *testing.T) {
	t.Run("shows one line at a terminal while the token is a pending token", func(t *testing.T) {
		stderr := runForReminder(t, true, true, "config", "--list", "--access-token", "api-pending")

		assert.Equal(t, claimReminder, stderr)
	})

	t.Run("shows nothing for another token", func(t *testing.T) {
		stderr := runForReminder(t, true, true, "config", "--list", "--access-token", "api-claimed")

		assert.NotContains(t, stderr, "ldcli claim")
	})

	t.Run("shows nothing if stdout is not a terminal", func(t *testing.T) {
		stderr := runForReminder(t, false, true, "config", "--list", "--access-token", "api-pending", "-o", "plaintext")

		assert.NotContains(t, stderr, "ldcli claim")
	})

	t.Run("shows nothing if stderr is not a terminal", func(t *testing.T) {
		stderr := runForReminder(t, true, false, "config", "--list", "--access-token", "api-pending")

		assert.NotContains(t, stderr, "ldcli claim")
	})

	t.Run("shows nothing for --json", func(t *testing.T) {
		stderr := runForReminder(t, true, true, "config", "--list", "--access-token", "api-pending", "--json")

		assert.NotContains(t, stderr, "ldcli claim")
	})

	t.Run("shows nothing for --output json", func(t *testing.T) {
		stderr := runForReminder(t, true, true, "config", "--list", "--access-token", "api-pending", "--output", "json")

		assert.NotContains(t, stderr, "ldcli claim")
	})

	for _, name := range []string{"signup", "claim"} {
		t.Run("shows nothing in "+name, func(t *testing.T) {
			stderr := runForReminder(t, true, true, name, "--help", "--access-token", "api-pending")

			assert.NotContains(t, stderr, "keep this account")
		})
	}
}

// runWithConfigFile runs args with a real configuration file that has the
// pending token, as the CLI does.
func runWithConfigFile(t *testing.T, args ...string) (stderr string, dir string) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("LD_ACCESS_TOKEN", "")
	t.Setenv("LD_OUTPUT", "")
	dir = t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "ldcli"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ldcli", "config.yml"), []byte("access-token: api-pending\n"), 0o600))
	require.NoError(t, signupcmd.SavePendingMarker("api-pending", "2026-12-22T10:00:00Z", ""))

	rootCmd, err := cmd.NewRootCommand(
		config.NewService(&resources.MockClient{}),
		analytics.NoopClientFn{}.Tracker(),
		cmd.APIClients{},
		"test",
		true,
		func() bool { return true },
		func(string) string { return "" },
	)
	require.NoError(t, err)
	rootCmd.SetStderrIsTerminal(func() bool { return true })
	var stdout, errOut bytes.Buffer
	rootCmd.Cmd().SetOut(&stdout)
	rootCmd.Cmd().SetErr(&errOut)
	rootCmd.Cmd().SetArgs(args)
	_ = rootCmd.Execute()

	return errOut.String(), dir
}

func TestClaimReminderUsesTheTokenAfterTheCommand(t *testing.T) {
	t.Run("shows the line for the pending token in the configuration file", func(t *testing.T) {
		stderr, _ := runWithConfigFile(t, "config", "--list")

		assert.Equal(t, claimReminder, stderr)
	})

	t.Run("shows nothing after config --unset access-token, and removes the record", func(t *testing.T) {
		stderr, dir := runWithConfigFile(t, "config", "--unset", "access-token")

		assert.NotContains(t, stderr, "keep this account")
		assert.NoFileExists(t, filepath.Join(dir, "ldcli", "pending-account.yml"))
	})

	t.Run("shows nothing in login", func(t *testing.T) {
		stderr, _ := runWithConfigFile(t, "login", "--help")

		assert.NotContains(t, stderr, "keep this account")
	})
}
