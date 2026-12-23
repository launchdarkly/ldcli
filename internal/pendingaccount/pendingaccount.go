// Package pendingaccount keeps the record that the stored access token is
// the token of a pending account.
package pendingaccount

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"

	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"

	"github.com/launchdarkly/ldcli/internal/config"
)

// pendingMarkerFile is next to the configuration file. It records that the
// stored access token is the token of a pending account. It has a SHA-256
// fingerprint of the token and not the token. If the token changes, for
// example after a claim, a login or ldcli config --unset access-token, the
// fingerprint does not match, and the marker has no effect.
const pendingMarkerFile = "pending-account.yml"

// Marker is the content of the pending-account file.
type Marker struct {
	TokenSHA256 string `yaml:"token-sha256"`
	ExpiresAt   string `yaml:"expires-at,omitempty"`
	// ClaimLinkExpiresAt is the expiry of the newest claim link, if the server sent it.
	ClaimLinkExpiresAt string `yaml:"claim-link-expires-at,omitempty"`
}

func pendingMarkerPath() string {
	filename := viper.ConfigFileUsed()
	if filename == "" {
		filename = config.GetConfigFile()
	}

	return filepath.Join(filepath.Dir(filename), pendingMarkerFile)
}

func tokenFingerprint(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Save records that token is the token of a pending account.
// claimLinkExpiresAt can be empty.
func Save(token, expiresAt, claimLinkExpiresAt string) error {
	data, err := yaml.Marshal(Marker{
		TokenSHA256:        tokenFingerprint(token),
		ExpiresAt:          expiresAt,
		ClaimLinkExpiresAt: claimLinkExpiresAt,
	})
	if err != nil {
		return err
	}
	path := pendingMarkerPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	return os.WriteFile(path, data, 0o600)
}

// Clear removes the pending-account file, if there is one.
func Clear() {
	_ = os.Remove(pendingMarkerPath())
}

// ClearFor removes the pending-account file if it is the record of token.
// The record of another token stays.
func ClearFor(token string) {
	if _, ok := For(token); ok {
		Clear()
	}
}

// For returns the marker if token is the token of a pending account.
func For(token string) (Marker, bool) {
	if token == "" {
		return Marker{}, false
	}
	data, err := os.ReadFile(pendingMarkerPath())
	if err != nil {
		return Marker{}, false
	}
	var marker Marker
	if yaml.Unmarshal(data, &marker) != nil || marker.TokenSHA256 != tokenFingerprint(token) {
		return Marker{}, false
	}

	return marker, true
}
