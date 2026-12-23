package claim_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd"
	signupcmd "github.com/launchdarkly/ldcli/cmd/signup"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/config"
	"github.com/launchdarkly/ldcli/internal/signup"
)

// This test runs the command through the root command with a real configuration file.
func TestClaimThroughRoot_ReplacesTokenInConfigFile(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("LD_ACCESS_TOKEN", "")
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	configPath := filepath.Join(dir, "ldcli", "config.yml")
	require.NoError(t, os.MkdirAll(filepath.Dir(configPath), 0o700))
	require.NoError(t, os.WriteFile(configPath, []byte("access-token: api-pending\nproject: default\n"), 0o600))
	viper.SetConfigFile(configPath)
	require.NoError(t, viper.ReadInConfig())

	require.NoError(t, signupcmd.SavePendingMarker("api-pending", "2026-12-22T10:00:00Z", ""))
	require.NotEmpty(t, signupcmd.PendingNudge("api-pending"))

	client := &signup.MockClient{}
	client.On("ClaimVerify", "https://app.launchdarkly.com", "api-pending", mock.MatchedBy(func(in signup.ClaimVerifyInput) bool {
		return in.Email == "dev@example.com" && in.Code == "123456"
	})).Return(signup.Account{AccessToken: "api-claimed", AccountID: "acct-1", ProjectKey: "default"}, nil).Once()

	out, err := cmd.CallCmd(
		t,
		cmd.APIClients{SignupClient: client},
		analytics.NoopClientFn{}.Tracker(),
		[]string{"claim", "--email", "dev@example.com", "--code", "123456"},
	)

	require.NoError(t, err)
	assert.Contains(t, string(out), "You claimed the account")
	conf, err := config.New(configPath, os.ReadFile)
	require.NoError(t, err)
	assert.Equal(t, "api-claimed", conf.AccessToken)
	assert.Equal(t, "default", conf.Project)
	assert.NoFileExists(t, filepath.Join(dir, "ldcli", "pending-account.yml"), "a claim removes the pending-account record")
	client.AssertExpectations(t)
}

func TestClaimThroughRoot_WritesBaseURIToConfigFile(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("LD_ACCESS_TOKEN", "")
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	configPath := filepath.Join(dir, "ldcli", "config.yml")
	require.NoError(t, os.MkdirAll(filepath.Dir(configPath), 0o700))
	require.NoError(t, os.WriteFile(configPath, []byte("access-token: api-pending\n"), 0o600))
	viper.SetConfigFile(configPath)
	require.NoError(t, viper.ReadInConfig())

	client := &signup.MockClient{}
	client.On("ClaimVerify", "http://localhost:8090", "api-pending", mock.Anything).
		Return(signup.Account{AccessToken: "api-claimed", AccountID: "acct-1", ProjectKey: "default"}, nil).Once()

	_, err := cmd.CallCmd(
		t,
		cmd.APIClients{SignupClient: client},
		analytics.NoopClientFn{}.Tracker(),
		[]string{"claim", "--email", "dev@example.com", "--code", "123456", "--base-uri", "http://localhost:8090"},
	)

	require.NoError(t, err)
	conf, err := config.New(configPath, os.ReadFile)
	require.NoError(t, err)
	assert.Equal(t, "api-claimed", conf.AccessToken)
	assert.Equal(t, "http://localhost:8090", conf.BaseURI)
	client.AssertExpectations(t)
}
