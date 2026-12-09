package env

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChildEnvRemovesAccessTokenInAnyCase(t *testing.T) {
	env, err := childEnv(
		[]string{"LD_ACCESS_TOKEN=a", "ld_access_token=b", "Ld_Access_Token=c", "HOME=/home"},
		map[string]string{"LOG_LEVEL": "debug"},
	)

	require.NoError(t, err)
	assert.Equal(t, []string{"HOME=/home", "LOG_LEVEL=debug"}, env)
}
