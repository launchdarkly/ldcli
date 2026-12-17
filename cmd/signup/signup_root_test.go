package signup_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/config"
	"github.com/launchdarkly/ldcli/internal/resources"
	"github.com/launchdarkly/ldcli/internal/signup"
)

// These tests run the command through the root command, as a user does.

func TestSignupThroughRoot_WritesTokenToConfigFile(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)

	client := &signup.MockClient{}
	client.On("Verify", "https://app.launchdarkly.com", mock.MatchedBy(func(in signup.VerifyInput) bool {
		return in.Email == "dev@example.com" && in.Code == "123456" && in.DeviceName != ""
	})).Return(signup.VerifyResult{Account: &signup.Account{
		AccessToken: "api-secret",
		AccountID:   "acct-1",
		ProjectKey:  "default",
	}}, nil).Once()

	out, err := cmd.CallCmd(
		t,
		cmd.APIClients{SignupClient: client},
		analytics.NoopClientFn{}.Tracker(),
		[]string{"signup", "--email", "dev@example.com", "--code", "123456"},
	)

	require.NoError(t, err)
	assert.Contains(t, string(out), "LaunchDarkly created your account.")
	conf, err := config.New(filepath.Join(dir, "ldcli", "config.yml"), os.ReadFile)
	require.NoError(t, err)
	assert.Equal(t, "api-secret", conf.AccessToken)
	assert.Empty(t, conf.BaseURI)
	client.AssertExpectations(t)
}

func TestSignupThroughRoot_WritesBaseURIToConfigFile(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)

	client := &signup.MockClient{}
	client.On("Verify", "http://localhost:8090", mock.Anything).Return(signup.VerifyResult{Account: &signup.Account{
		AccessToken: "api-secret",
		AccountID:   "acct-1",
		ProjectKey:  "default",
	}}, nil).Once()

	_, err := cmd.CallCmd(
		t,
		cmd.APIClients{SignupClient: client},
		analytics.NoopClientFn{}.Tracker(),
		[]string{"signup", "--email", "dev@example.com", "--code", "123456", "--base-uri", "http://localhost:8090"},
	)

	require.NoError(t, err)
	conf, err := config.New(filepath.Join(dir, "ldcli", "config.yml"), os.ReadFile)
	require.NoError(t, err)
	assert.Equal(t, "api-secret", conf.AccessToken)
	assert.Equal(t, "http://localhost:8090", conf.BaseURI)
	client.AssertExpectations(t)
}

func TestSignupThroughRoot_DefaultsToJSONWhenStdoutIsNotATerminal(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	client := &signup.MockClient{}
	client.On("Start", "https://app.launchdarkly.com", mock.Anything).Return(nil).Once()

	rootCmd, err := cmd.NewRootCommand(
		config.NewService(&resources.MockClient{}),
		analytics.NoopClientFn{}.Tracker(),
		cmd.APIClients{SignupClient: client},
		"test",
		false,
		func() bool { return false },
		nil,
	)
	require.NoError(t, err)
	c := rootCmd.Cmd()
	var out bytes.Buffer
	c.SetOut(&out)
	c.SetArgs([]string{"signup", "--email", "dev@example.com"})

	require.NoError(t, c.Execute())
	assert.JSONEq(t, `{"status":"code_sent","email":"dev@example.com","nextCommand":"ldcli signup --email dev@example.com --code <code>"}`, out.String())
	client.AssertExpectations(t)
}

func TestSignupThroughRoot_RefusesWithAccessTokenFlag(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	client := &signup.MockClient{}

	_, err := cmd.CallCmd(
		t,
		cmd.APIClients{SignupClient: client},
		analytics.NoopClientFn{}.Tracker(),
		[]string{"signup", "--email", "dev@example.com", "--access-token", "existing"},
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "ldcli login")
	client.AssertNotCalled(t, "Start", mock.Anything, mock.Anything)
}

func TestSignupThroughRoot_PendingWritesTokenToConfigFile(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)

	client := &signup.MockClient{}
	client.On("CreatePending", "https://app.launchdarkly.com", mock.Anything).Return(signup.PendingAccount{
		AccessToken: "api-pending",
		SDKKey:      "sdk-123",
		ClaimURL:    "https://app.launchdarkly.com/claim/tok",
		ExpiresAt:   "2026-12-22T10:00:00Z",
	}, nil).Once()

	out, err := cmd.CallCmd(
		t,
		cmd.APIClients{SignupClient: client},
		analytics.NoopClientFn{}.Tracker(),
		[]string{"signup"},
	)

	require.NoError(t, err)
	assert.Contains(t, string(out), "SDK key (test environment): sdk-123")
	conf, err := config.New(filepath.Join(dir, "ldcli", "config.yml"), os.ReadFile)
	require.NoError(t, err)
	assert.Equal(t, "api-pending", conf.AccessToken)
	client.AssertExpectations(t)
}
