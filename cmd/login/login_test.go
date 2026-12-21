package login

import (
	"bytes"
	"io"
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
