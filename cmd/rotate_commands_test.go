package cmd_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd"
	signupcmd "github.com/launchdarkly/ldcli/cmd/signup"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/config"
	"github.com/launchdarkly/ldcli/internal/resources"
	"github.com/launchdarkly/ldcli/internal/signup"
)

// The rotate commands that a claim shows must parse with the real commands,
// so a change of the flag names of the generated commands fails this test.
func TestRotateCommandsParseWithTheRealCommands(t *testing.T) {
	cmds := signupcmd.RotateCommands(signup.Credential{
		ProjectKey: "default", EnvironmentKey: "test",
		HasSDKKey: true, HasMobileKey: true, CreatedWhilePending: true,
	})
	require.Len(t, cmds, 2)

	for _, line := range cmds {
		t.Run(line, func(t *testing.T) {
			rootCmd, err := cmd.NewRootCommand(
				config.NewService(&resources.MockClient{}),
				analytics.NoopClientFn{}.Tracker(),
				cmd.APIClients{ResourcesClient: &resources.MockClient{}},
				"test",
				false,
				func() bool { return false },
				func(string) string { return "" },
			)
			require.NoError(t, err)

			args := strings.Fields(line)
			require.Equal(t, "ldcli", args[0])
			found, rest, err := rootCmd.Cmd().Find(args[1:])
			require.NoError(t, err)
			assert.Equal(t, args[1:3], strings.Fields(strings.TrimPrefix(found.CommandPath(), "ldcli ")), "the command exists")

			// After a claim, the configuration file has the access token.
			require.NoError(t, found.ParseFlags(append(rest, "--access-token", "api-x")), "every flag exists")
			require.NoError(t, found.ValidateRequiredFlags(), "the command sets the required flags")
			assert.Equal(t, "default", found.Flags().Lookup("project").Value.String())
			assert.Equal(t, "test", found.Flags().Lookup("environment").Value.String())
		})
	}
}

// The check above fails for the flag names that ldcli printed before.
func TestRotateCommandsCheckFindsUnknownFlags(t *testing.T) {
	rootCmd, err := cmd.NewRootCommand(
		config.NewService(&resources.MockClient{}),
		analytics.NoopClientFn{}.Tracker(),
		cmd.APIClients{ResourcesClient: &resources.MockClient{}},
		"test",
		false,
		func() bool { return false },
		func(string) string { return "" },
	)
	require.NoError(t, err)

	found, rest, err := rootCmd.Cmd().Find([]string{"environments", "reset-sdk-key", "--project-key", "default", "--environment-key", "test"})
	require.NoError(t, err)

	assert.ErrorContains(t, found.ParseFlags(rest), "unknown flag: --project-key")
}
