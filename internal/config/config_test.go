package config_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/launchdarkly/ldcli/internal/config"
	errs "github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/output"
	"github.com/launchdarkly/ldcli/internal/resources"
)

type mockReadFile struct {
	contents []byte
}

func (m mockReadFile) readFile(name string) ([]byte, error) {
	if m.contents != nil {
		return m.contents, nil
	}

	return yaml.Marshal(map[string]interface{}{
		"access-token": "test-access-token",
	})
}

func TestService_VerifyAccessToken(t *testing.T) {
	t.Run("is valid with a valid access token", func(t *testing.T) {
		service := config.NewService(&resources.MockClient{})

		isValid := service.VerifyAccessToken("valid-access-token", "http://test.com")

		assert.True(t, isValid)
	})

	t.Run("is invalid with an invalid access token", func(t *testing.T) {
		service := config.NewService(&resources.MockClient{
			StatusCode: http.StatusUnauthorized,
			Err:        errors.New("invalid access token"),
		})

		isValid := service.VerifyAccessToken("invalid-access-token", "http://test.com")

		assert.False(t, isValid)
	})
}

func TestService_IsAccessTokenRejected(t *testing.T) {
	tests := map[string]struct {
		client   *resources.MockClient
		expected bool
	}{
		"is false with a valid access token": {
			client:   &resources.MockClient{},
			expected: false,
		},
		"is true on a 401": {
			client: &resources.MockClient{
				StatusCode: http.StatusUnauthorized,
				Err:        errs.NewStatusError(http.StatusUnauthorized, `{"statusCode":401}`),
			},
			expected: true,
		},
		"is false on a 403": {
			client: &resources.MockClient{
				StatusCode: http.StatusForbidden,
				Err:        errs.NewStatusError(http.StatusForbidden, `{"statusCode":403}`),
			},
			expected: false,
		},
		"is false on a 429": {
			client: &resources.MockClient{
				StatusCode: http.StatusTooManyRequests,
				Err:        errs.NewStatusError(http.StatusTooManyRequests, `{"statusCode":429}`),
			},
			expected: false,
		},
		"is false on a 500": {
			client: &resources.MockClient{
				StatusCode: http.StatusInternalServerError,
				Err:        errs.NewStatusError(http.StatusInternalServerError, `{"statusCode":500}`),
			},
			expected: false,
		},
		"is false on a network error": {
			client: &resources.MockClient{
				StatusCode: http.StatusInternalServerError,
				Err:        errors.New("dial tcp: connection refused"),
			},
			expected: false,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			service := config.NewService(tt.client)

			assert.Equal(t, tt.expected, service.IsAccessTokenRejected("access-token", "http://test.com"))
		})
	}
}

func TestNew(t *testing.T) {
	mock := mockReadFile{
		contents: []byte(`
access-token: test-access-token
analytics-opt-out: true
`,
		),
	}

	c, err := config.New("test-config", mock.readFile)

	require.NoError(t, err)
	assert.Equal(t, "test-access-token", c.AccessToken)
	assert.True(t, *c.AnalyticsOptOut)
}

func TestUpdate(t *testing.T) {
	c, err := config.New("test", mockReadFile{}.readFile)
	require.NoError(t, err)

	t.Run("updates valid fields", func(t *testing.T) {
		result, updatedFields, err := c.Update(
			[]string{
				"access-token", "test-access-token",
				"analytics-opt-out", "true",
				"base-uri", "http://test.com",
				"dev-stream-uri", "http://relay.com",
				"environment", "test-environment",
				"flag", "test-flag",
				"host", "0.0.0.0",
				"output", "plaintext",
				"project", "test-project",
			},
		)

		require.NoError(t, err)
		assert.Equal(t, "test-access-token", result.AccessToken)
		assert.True(t, *result.AnalyticsOptOut)
		assert.Equal(t, "http://test.com", result.BaseURI)
		assert.Equal(t, "http://relay.com", result.DevStreamURI)
		assert.Equal(t, "test-environment", result.Environment)
		assert.Equal(t, "test-flag", result.Flag)
		assert.Equal(t, "0.0.0.0", result.Host)
		assert.Equal(t, "plaintext", result.Output)
		assert.Equal(t, "test-project", result.Project)
		assert.Equal(
			t,
			[]string{
				"access-token",
				"analytics-opt-out",
				"base-uri",
				"dev-stream-uri",
				"environment",
				"flag",
				"host",
				"output",
				"project",
			},
			updatedFields,
		)
	})

	t.Run("with an invalid output flag", func(t *testing.T) {
		_, _, err = c.Update([]string{"output", "invalid"})

		assert.EqualError(t, err, "output is invalid. Use 'json', 'plaintext', or 'markdown'")
	})

	t.Run("with an invalid analytics-opt-out flag", func(t *testing.T) {
		_, _, err = c.Update([]string{"analytics-opt-out", "invalid"})

		assert.EqualError(t, err, "analytics-opt-out must be true or false")
	})

	t.Run("with an invalid amount of flags", func(t *testing.T) {
		_, _, err = c.Update([]string{"access-token"})

		assert.EqualError(t, err, "flag needs an argument: --set")
	})

	t.Run("with an invalid flag", func(t *testing.T) {
		_, _, err = c.Update([]string{"invalid-flag", "val"})

		assert.EqualError(t, err, "invalid-flag is not a valid configuration option")
	})
}

func TestRemove(t *testing.T) {
	c, err := config.New("test", mockReadFile{}.readFile)
	require.NoError(t, err)

	t.Run("with a valid flag is a no-op", func(t *testing.T) {
		c, err = c.Remove("access-token")

		require.NoError(t, err)
		assert.Equal(t, "test-access-token", c.AccessToken)
	})

	t.Run("with an invalid flag is an error", func(t *testing.T) {
		c, err = c.Remove("invalid")

		assert.EqualError(t, err, "invalid is not a valid configuration option")
	})
}

func TestRedacted(t *testing.T) {
	t.Run("replaces a set access token", func(t *testing.T) {
		c := config.Config{AccessToken: "test-access-token"}

		redacted := c.Redacted()

		assert.Equal(t, config.RedactedValue, redacted.AccessToken)
	})

	t.Run("leaves an unset access token empty so omitempty still elides it", func(t *testing.T) {
		c := config.Config{Project: "test-project"}

		redacted := c.Redacted()

		assert.Equal(t, "", redacted.AccessToken)

		configJSON, err := json.Marshal(redacted)
		require.NoError(t, err)
		assert.NotContains(t, string(configJSON), "access-token")
	})

	t.Run("leaves non-sensitive values alone", func(t *testing.T) {
		optOut := true
		c := config.Config{
			AccessToken:     "test-access-token",
			AnalyticsOptOut: &optOut,
			BaseURI:         "http://test.com",
			DevStreamURI:    "http://stream.test.com",
			Environment:     "test-environment",
			Flag:            "test-flag",
			Output:          "json",
			Project:         "test-project",
		}

		redacted := c.Redacted()

		expected := c
		expected.AccessToken = config.RedactedValue
		assert.Equal(t, expected, redacted)
	})

	t.Run("does not mutate the receiver", func(t *testing.T) {
		c := config.Config{AccessToken: "test-access-token"}

		_ = c.Redacted()

		assert.Equal(t, "test-access-token", c.AccessToken)
	})
}

// TestRedactedOutput covers the rendering paths that `config --list` feeds the redacted Config
// into, so that neither the plaintext nor the JSON representation can reveal the token.
func TestRedactedOutput(t *testing.T) {
	c := config.Config{
		AccessToken: "test-access-token",
		Project:     "test-project",
	}

	configJSON, err := json.Marshal(c.Redacted())
	require.NoError(t, err)

	for _, outputKind := range []string{"json", "plaintext"} {
		t.Run(outputKind, func(t *testing.T) {
			out, err := output.CmdOutputSingular(outputKind, configJSON, output.ConfigPlaintextOutputFn)

			require.NoError(t, err)
			assert.NotContains(t, out, "test-access-token")
			assert.Contains(t, out, config.RedactedValue)
			assert.Contains(t, out, "test-project")
		})
	}
}

// TestErrorDoesNotEchoNonKeyArguments covers the `--set`/`--unset` validation errors, which echo
// back the argument they rejected. A transposed `--set <token> access-token` puts a secret in the
// position a key was expected in, so only key-shaped arguments are echoed.
func TestErrorDoesNotEchoNonKeyArguments(t *testing.T) {
	const token = "api-2c2f9f1e-0b1a-4a3a-9d3f-000000000000"

	t.Run("a key-shaped typo is still echoed", func(t *testing.T) {
		_, _, err := config.Config{}.Update([]string{"projct", "test-project"})

		assert.EqualError(t, err, "projct is not a valid configuration option")
	})

	t.Run("a transposed --set does not echo the value", func(t *testing.T) {
		_, _, err := config.Config{}.Update([]string{token, "access-token"})

		assert.EqualError(t, err, config.RedactedValue+" is not a valid configuration option")
		assert.NotContains(t, err.Error(), token)
	})

	t.Run("--unset does not echo a non-key argument", func(t *testing.T) {
		_, err := config.Config{}.Remove(token)

		assert.EqualError(t, err, config.RedactedValue+" is not a valid configuration option")
		assert.NotContains(t, err.Error(), token)
	})
}

func TestDevServerConfigurationRoundTrip(t *testing.T) {
	for _, enabled := range []string{"true", "false"} {
		t.Run(enabled, func(t *testing.T) {
			values := map[string]string{
				"port":         "9876",
				"cors-enabled": enabled,
				"cors-origin":  "http://localhost:3000",
				"sync-once":    enabled,
			}
			c := config.Config{}
			for key, value := range values {
				var err error
				var fields []string
				c, fields, err = c.Update([]string{key, value})
				require.NoError(t, err)
				assert.Equal(t, []string{key}, fields)
			}
			data, err := yaml.Marshal(c)
			require.NoError(t, err)
			c, err = config.New("test", mockReadFile{contents: data}.readFile)
			require.NoError(t, err)
			c, _, err = c.Update([]string{"project", "test-project"})
			require.NoError(t, err)
			for _, marshal := range []func(interface{}) ([]byte, error){yaml.Marshal, json.Marshal} {
				data, err := marshal(c)
				require.NoError(t, err)
				actual := map[string]interface{}{}
				require.NoError(t, yaml.Unmarshal(data, &actual))
				assert.Equal(t, "9876", actual["port"])
				assert.Equal(t, enabled == "true", actual["cors-enabled"])
				assert.Equal(t, "http://localhost:3000", actual["cors-origin"])
				assert.Equal(t, enabled == "true", actual["sync-once"])
			}
		})
	}
}

func TestDevServerConfigurationRejectsInvalidBooleans(t *testing.T) {
	for _, key := range []string{"cors-enabled", "sync-once"} {
		t.Run(key, func(t *testing.T) {
			_, _, err := config.Config{}.Update([]string{key, "invalid"})
			assert.EqualError(t, err, key+" must be true or false")
		})
	}
}

func TestCheckNoValidTokenExists(t *testing.T) {
	writeConfig := func(t *testing.T, contents string) string {
		t.Helper()

		path := filepath.Join(t.TempDir(), "config.yml")
		require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))

		return path
	}

	neverRejected := func(string) bool { return false }

	t.Run("returns no error when the file has no access token", func(t *testing.T) {
		path := writeConfig(t, "project: test-project\n")

		err := config.CheckNoValidTokenExists(path, neverRejected)

		assert.NoError(t, err)
	})

	t.Run("returns no error when the access token is empty", func(t *testing.T) {
		path := writeConfig(t, "access-token: \"\"\n")

		err := config.CheckNoValidTokenExists(path, neverRejected)

		assert.NoError(t, err)
	})

	t.Run("returns no error when the file is empty", func(t *testing.T) {
		path := writeConfig(t, "")

		err := config.CheckNoValidTokenExists(path, neverRejected)

		assert.NoError(t, err)
	})

	t.Run("returns an error when the file has an access token", func(t *testing.T) {
		path := writeConfig(t, "access-token: test-access-token\n")

		err := config.CheckNoValidTokenExists(path, neverRejected)

		assert.EqualError(
			t,
			err,
			"Your access token is already set. Remove it from the config if you wish to reset it.",
		)
	})

	t.Run("returns no error when the access token is rejected", func(t *testing.T) {
		path := writeConfig(t, "access-token: dead-token\n")
		var checked string

		err := config.CheckNoValidTokenExists(path, func(accessToken string) bool {
			checked = accessToken

			return true
		})

		assert.NoError(t, err)
		assert.Equal(t, "dead-token", checked)
	})

	t.Run("does not check the token when the file has none", func(t *testing.T) {
		path := writeConfig(t, "project: test-project\n")

		err := config.CheckNoValidTokenExists(path, func(string) bool {
			t.Fatal("isRejected must not run without a token")

			return false
		})

		assert.NoError(t, err)
	})

	t.Run("does not echo the access token in the error", func(t *testing.T) {
		path := writeConfig(t, "access-token: secret-token-value\n")

		err := config.CheckNoValidTokenExists(path, neverRejected)

		require.Error(t, err)
		assert.NotContains(t, err.Error(), "secret-token-value")
	})

	t.Run("returns an error when the file does not exist", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "missing.yml")

		err := config.CheckNoValidTokenExists(path, neverRejected)

		assert.ErrorContains(t, err, "unable to open config file")
	})

	t.Run("returns an error when the file is not valid yaml", func(t *testing.T) {
		path := writeConfig(t, "access-token: [unclosed\n")

		err := config.CheckNoValidTokenExists(path, neverRejected)

		assert.EqualError(t, err, "config file is invalid yaml")
	})
}
