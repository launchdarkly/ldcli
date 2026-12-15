package signup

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

// PendingMarker is the content of the pending-account file.
type PendingMarker struct {
	TokenSHA256 string `yaml:"token-sha256"`
	ExpiresAt   string `yaml:"expires-at,omitempty"`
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

// SavePendingMarker records that token is the token of a pending account.
func SavePendingMarker(token, expiresAt string) error {
	data, err := yaml.Marshal(PendingMarker{TokenSHA256: tokenFingerprint(token), ExpiresAt: expiresAt})
	if err != nil {
		return err
	}
	path := pendingMarkerPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	return os.WriteFile(path, data, 0o600)
}

// ClearPendingMarker removes the pending-account file, if there is one.
func ClearPendingMarker() {
	_ = os.Remove(pendingMarkerPath())
}

// PendingMarkerFor returns the marker if token is the token of a pending account.
func PendingMarkerFor(token string) (PendingMarker, bool) {
	if token == "" {
		return PendingMarker{}, false
	}
	data, err := os.ReadFile(pendingMarkerPath())
	if err != nil {
		return PendingMarker{}, false
	}
	var marker PendingMarker
	if yaml.Unmarshal(data, &marker) != nil || marker.TokenSHA256 != tokenFingerprint(token) {
		return PendingMarker{}, false
	}

	return marker, true
}

// PendingNudge returns the line that a command shows at a terminal while the
// access token is the token of a pending account, or "" if it is not.
func PendingNudge(token string) string {
	marker, ok := PendingMarkerFor(token)
	if !ok {
		return ""
	}
	line := "run ldcli claim to keep this account"
	if marker.ExpiresAt != "" {
		line += " (LaunchDarkly deletes it on " + formatExpiry(marker.ExpiresAt) + ")"
	}

	return line
}
