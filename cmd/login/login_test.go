package login

import (
	"bytes"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
)

type mockClient struct {
	mock.Mock
}

func (c *mockClient) MakeUnauthenticatedRequest(method, path string, body []byte) ([]byte, error) {
	args := c.Called(method, path, body)
	return args.Get(0).([]byte), args.Error(1)
}

func (c *mockClient) MakeRequest(accessToken, method, path, contentType string, query url.Values, data []byte, isBeta bool) ([]byte, error) {
	args := c.Called(accessToken, method, path)
	return args.Get(0).([]byte), args.Error(1)
}

func TestLoginTokenRequest(t *testing.T) {
	tests := map[string]struct {
		args []string
		body string
	}{
		"with the flag": {
			args: []string{"--never-expires"},
			body: `{"deviceCode":"test-device-code","neverExpires":true}`,
		},
		"without the flag": {
			args: []string{},
			body: `{"deviceCode":"test-device-code"}`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			dir := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", dir)
			t.Setenv("LD_NEVER_EXPIRES", "true")
			viper.SetEnvPrefix("LD")
			viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
			viper.AutomaticEnv()
			configPath := filepath.Join(dir, "config.yml")
			require.NoError(t, os.WriteFile(configPath, []byte("never-expires: true\n"), 0600))
			viper.SetConfigFile(configPath)
			require.NoError(t, viper.ReadInConfig())
			viper.Set(cliflags.BaseURIFlag, "https://example.com")

			client := &mockClient{}
			client.Test(t)
			client.On("MakeUnauthenticatedRequest", "POST", "https://example.com/internal/device-authorization", mock.Anything).
				Return([]byte(`{"deviceCode":"test-device-code","userCode":"0001","verificationUri":"/confirm-auth/test-device-code"}`), nil).Once()
			client.On("MakeUnauthenticatedRequest", "POST", "https://example.com/internal/device-authorization/token", []byte(tt.body)).
				Return([]byte(`{"accessToken":"test-access-token"}`), nil).Once()

			cmd := newLoginCmd(client, func(string) error { return nil })
			cmd.SetArgs(tt.args)
			cmd.SetOut(io.Discard)
			require.NoError(t, cmd.Execute())
			client.AssertExpectations(t)
		})
	}
}

func TestLoginHelp(t *testing.T) {
	cmd := NewLoginCmd(nil)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--help"})

	require.NoError(t, cmd.Execute())
	assert.Contains(t, out.String(), "--never-expires")
	assert.Contains(t, out.String(), "Create a token that never expires.")
	assert.Contains(t, out.String(), "Without --never-expires, the token's expiration follows your organization's settings. If your organization has no expiration settings, the token does not expire.")
}

func TestLoginRefusalIsJSONForJSONOutput(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	configPath := filepath.Join(dir, "config.yml")
	require.NoError(t, os.WriteFile(configPath, []byte("access-token: api-old\n"), 0600))
	viper.SetConfigFile(configPath)
	require.NoError(t, viper.ReadInConfig())
	viper.Set(cliflags.BaseURIFlag, "https://example.com")
	viper.Set(cliflags.OutputFlag, "json")

	client := &mockClient{}
	client.Test(t)
	client.On("MakeRequest", "api-old", "GET", "https://example.com/api/v2/caller-identity").Return([]byte(`{}`), nil).Once()

	cmd := newLoginCmd(client, func(string) error { return nil })
	cmd.SetArgs([]string{})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	err := cmd.Execute()

	require.Error(t, err)
	assert.JSONEq(t, `{"code":"access_token_set","message":"Your access token is already set, and LaunchDarkly accepts it. `+
		"To replace it, run `ldcli config --unset access-token`, then run `ldcli login`."+`","nextCommand":"ldcli config --unset access-token"}`, err.Error())
	client.AssertExpectations(t)
}

func TestLoginWithStoredToken(t *testing.T) {
	const checkPath = "https://example.com/api/v2/caller-identity"
	tests := map[string]struct {
		checkErr  error
		wantErr   string
		wantLogin bool
	}{
		"LaunchDarkly accepts the token": {
			wantErr: "Your access token is already set, and LaunchDarkly accepts it. " +
				"To replace it, run `ldcli config --unset access-token`, then run `ldcli login`.",
		},
		"LaunchDarkly rejects the token": {
			checkErr:  errors.New(`{"code":"unauthorized","message":"Invalid key","statusCode":401}`),
			wantLogin: true,
		},
		"the token is the restricted token of a pending account": {
			checkErr: errors.New(`{"code":"pending_account_restricted","message":"Claim this account to use this feature: run ldcli claim.","statusCode":403}`),
			wantErr: "Your access token is the token of a pending account, and LaunchDarkly accepts it. " +
				"To claim the account, run `ldcli claim --email <address>`. " +
				"To use another account, run `ldcli config --unset access-token`, then run `ldcli login`.",
		},
		"LaunchDarkly forbids the check": {
			checkErr: errors.New(`{"code":"forbidden","message":"Forbidden","statusCode":403}`),
			wantErr: "Your access token is already set, and login cannot find if LaunchDarkly accepts it. " +
				"To replace it, run `ldcli config --unset access-token`, then run `ldcli login`.",
		},
		"the check fails for another reason": {
			checkErr: errors.New(`{"code":"internal_server_error","message":"Internal Server Error","statusCode":500}`),
			wantErr: "Your access token is already set, and login cannot find if LaunchDarkly accepts it. " +
				"To replace it, run `ldcli config --unset access-token`, then run `ldcli login`.",
		},
		"the check cannot reach LaunchDarkly": {
			checkErr: errors.New("dial tcp: connection refused"),
			wantErr: "Your access token is already set, and login cannot find if LaunchDarkly accepts it. " +
				"To replace it, run `ldcli config --unset access-token`, then run `ldcli login`.",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			dir := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", dir)
			configPath := filepath.Join(dir, "config.yml")
			require.NoError(t, os.WriteFile(configPath, []byte("access-token: api-old\n"), 0600))
			viper.SetConfigFile(configPath)
			require.NoError(t, viper.ReadInConfig())
			viper.Set(cliflags.BaseURIFlag, "https://example.com")

			client := &mockClient{}
			client.Test(t)
			client.On("MakeRequest", "api-old", "GET", checkPath).Return([]byte(`{}`), tt.checkErr).Once()
			if tt.wantLogin {
				client.On("MakeUnauthenticatedRequest", "POST", "https://example.com/internal/device-authorization", mock.Anything).
					Return([]byte(`{"deviceCode":"test-device-code","userCode":"0001","verificationUri":"/confirm-auth/test-device-code"}`), nil).Once()
				client.On("MakeUnauthenticatedRequest", "POST", "https://example.com/internal/device-authorization/token", mock.Anything).
					Return([]byte(`{"accessToken":"api-new"}`), nil).Once()
			}

			cmd := newLoginCmd(client, func(string) error { return nil })
			cmd.SetArgs([]string{})
			cmd.SetOut(io.Discard)
			var stderr bytes.Buffer
			cmd.SetErr(&stderr)
			err := cmd.Execute()
			client.AssertExpectations(t)

			got, readErr := os.ReadFile(configPath)
			require.NoError(t, readErr)
			if !tt.wantLogin {
				require.EqualError(t, err, tt.wantErr)
				assert.Contains(t, string(got), "api-old")
				return
			}
			require.NoError(t, err)
			assert.Contains(t, stderr.String(), "LaunchDarkly rejected the access token in the configuration file. Login will replace it.")
			assert.Contains(t, string(got), "access-token: api-new")
			assert.NotContains(t, string(got), "api-old")
		})
	}
}
