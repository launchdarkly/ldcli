package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	"github.com/launchdarkly/ldcli/internal/pendingaccount"
)

func TestBaseURIToSave(t *testing.T) {
	tests := map[string]struct {
		saved, used, want string
	}{
		"default URI and nothing saved": {"", cliflags.BaseURIDefault, ""},
		"other URI and nothing saved":   {"", "https://app.eu.launchdarkly.com", "https://app.eu.launchdarkly.com"},
		"same URI as the saved one":     {"https://app.eu.launchdarkly.com", "https://app.eu.launchdarkly.com/", ""},
		"default URI over a saved one":  {"https://app.eu.launchdarkly.com", cliflags.BaseURIDefault, cliflags.BaseURIDefault},
		"other URI over a saved one":    {"https://app.eu.launchdarkly.com", "http://localhost:8090", "http://localhost:8090"},
		"trailing slash is removed":     {"", "http://localhost:8090/", "http://localhost:8090"},
		"no URI":                        {"https://app.eu.launchdarkly.com", "", ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, baseURIToSave(tt.saved, tt.used))
		})
	}
}

func TestWriteAccessToken(t *testing.T) {
	tests := map[string]struct {
		existing string
		baseURI  string
		want     string
	}{
		"default base URI writes only the token": {
			baseURI: cliflags.BaseURIDefault,
			want:    "access-token: api-new\n",
		},
		"other base URI also writes the base URI": {
			baseURI: "http://localhost:8090",
			want:    "access-token: api-new\nbase-uri: http://localhost:8090\n",
		},
		"saved base URI stays if the command used it": {
			existing: "base-uri: https://app.eu.launchdarkly.com\nproject: p\n",
			baseURI:  "https://app.eu.launchdarkly.com",
			want:     "access-token: api-new\nbase-uri: https://app.eu.launchdarkly.com\nproject: p\n",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			dir := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", dir)
			path := filepath.Join(dir, "ldcli", "config.yml")
			if tt.existing != "" {
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
				require.NoError(t, os.WriteFile(path, []byte(tt.existing), 0o600))
				viper.SetConfigFile(path)
				require.NoError(t, viper.ReadInConfig())
			}
			viper.Set(cliflags.BaseURIFlag, tt.baseURI)
			require.NoError(t, pendingaccount.Save("api-old", "2026-12-22T10:00:00Z", ""))

			require.NoError(t, WriteAccessToken("api-new"))

			_, stillPending := pendingaccount.For("api-old")
			assert.False(t, stillPending, "a new token removes the pending-account record")
			assert.NoFileExists(t, filepath.Join(dir, "ldcli", "pending-account.yml"))

			got, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(got))
		})
	}
}
