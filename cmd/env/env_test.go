package env_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd"
	"github.com/launchdarkly/ldcli/internal/analytics"
)

func TestEnvCmdIsRegistered(t *testing.T) {
	out, err := cmd.CallCmd(t, cmd.APIClients{}, analytics.NoopClientFn{}.Tracker(), []string{"env", "--help"})

	require.NoError(t, err)
	assert.Contains(t, string(out), "Manage environment variables and secrets")
	assert.Contains(t, string(out), "--project")
	assert.Contains(t, string(out), "--environment")
}

func TestEnvCmdShowsHelpWithoutAccessToken(t *testing.T) {
	out, err := cmd.CallCmd(t, cmd.APIClients{}, analytics.NoopClientFn{}.Tracker(), []string{"env"})

	require.NoError(t, err)
	assert.Contains(t, string(out), "Manage environment variables and secrets")
}
