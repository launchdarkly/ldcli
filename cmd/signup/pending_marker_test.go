package signup

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPendingMarker(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)

	assert.Empty(t, PendingNudge("api-pending"))

	require.NoError(t, SavePendingMarker("api-pending", "2026-12-22T10:00:00Z", ""))

	data, err := os.ReadFile(filepath.Join(dir, "ldcli", "pending-account.yml"))
	require.NoError(t, err)
	assert.NotContains(t, string(data), "api-pending", "the file must not have the token")
	info, err := os.Stat(filepath.Join(dir, "ldcli", "pending-account.yml"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	assert.Equal(t, "run ldcli claim to keep this account. LaunchDarkly deletes it on 2026-12-22 10:00 UTC.", PendingNudge("api-pending"))
	assert.Empty(t, PendingNudge("api-claimed"), "a different token is not a pending token")
	assert.Empty(t, PendingNudge(""))

	ClearPendingMarker()
	assert.Empty(t, PendingNudge("api-pending"))
}

func TestPendingNudgeShowsTheClaimLinkExpiry(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	require.NoError(t, SavePendingMarker("api-pending", "2026-12-22T10:00:00Z", "2026-12-18T10:00:00Z"))

	assert.Equal(t,
		"run ldcli claim to keep this account. LaunchDarkly deletes it on 2026-12-22 10:00 UTC. The claim link expires 2026-12-18 10:00 UTC (do not share this link).",
		PendingNudge("api-pending"))
}
