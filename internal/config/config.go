package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/mitchellh/go-homedir"
	"gopkg.in/yaml.v3"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	"github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/output"
)

const Filename = ".ldcli-config.yml"

// RedactedValue is rendered in place of a sensitive configuration value. It is only ever
// substituted into command output; the value stored in the config file is left untouched.
const RedactedValue = "[REDACTED]"

type ReadFile func(name string) ([]byte, error)

// Config represents the data stored in the config file.
type Config struct {
	AccessToken       string `json:"access-token,omitempty" yaml:"access-token,omitempty"`
	AnalyticsOptOut   *bool  `json:"analytics-opt-out,omitempty" yaml:"analytics-opt-out,omitempty"`
	BaseURI           string `json:"base-uri,omitempty" yaml:"base-uri,omitempty"`
	CorsEnabled       *bool  `json:"cors-enabled,omitempty" yaml:"cors-enabled,omitempty"`
	CorsOrigin        string `json:"cors-origin,omitempty" yaml:"cors-origin,omitempty"`
	DevStreamURI      string `json:"dev-stream-uri,omitempty" yaml:"dev-stream-uri,omitempty"`
	Environment       string `json:"environment,omitempty" yaml:"environment,omitempty"`
	Flag              string `json:"flag,omitempty" yaml:"flag,omitempty"`
	Host              string `json:"host,omitempty" yaml:"host,omitempty"`
	Output            string `json:"output,omitempty" yaml:"output,omitempty"`
	Port              string `json:"port,omitempty" yaml:"port,omitempty"`
	Project           string `json:"project,omitempty" yaml:"project,omitempty"`
	SyncOnce          *bool  `json:"sync-once,omitempty" yaml:"sync-once,omitempty"`
	UpdateCheckOptOut *bool  `json:"update-check-opt-out,omitempty" yaml:"update-check-opt-out,omitempty"`
}

func New(filename string, readFile ReadFile) (Config, error) {
	data, err := readFile(filename)
	if err != nil {
		return Config{}, errors.NewError(
			fmt.Sprintf("unable to open config file. The file or directory may not exist: %s", filename),
		)
	}

	var c Config
	err = yaml.Unmarshal([]byte(data), &c)
	if err != nil {
		return Config{}, errors.NewError("config file is invalid yaml")
	}

	return c, nil
}

// Redacted returns a copy of the Config with sensitive values replaced by RedactedValue, for use
// anywhere a Config is rendered to output. An unset sensitive value is left empty so that it stays
// elided by omitempty rather than being reported as a value that is present but hidden.
func (c Config) Redacted() Config {
	if c.AccessToken != "" {
		c.AccessToken = RedactedValue
	}

	return c
}

// configKeyPattern describes the shape of every supported configuration key: lowercase words
// joined by single hyphens.
var configKeyPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// maxConfigKeyLength bounds what is treated as key-shaped. The longest supported key is well
// under this, while an access token is well over it.
const maxConfigKeyLength = 32

// safeKeyForError returns key when it has the shape of a configuration key, and RedactedValue
// otherwise. An unrecognized key is echoed back to help the user spot a typo, but the argument in
// that position is not always a key: transposing `--set <key> <value>` puts the value there, and
// for access-token that value is a secret. Anything that is not key-shaped is therefore elided.
func safeKeyForError(key string) string {
	if len(key) <= maxConfigKeyLength && configKeyPattern.MatchString(key) {
		return key
	}

	return RedactedValue
}

// Update validates the updating fields and sets them on the Config. It returns the updated fields
// in addition to the Config.
func (c Config) Update(kvs []string) (Config, []string, error) {
	updatedFields := make([]string, 0, len(kvs))

	if len(kvs)%2 != 0 {
		return Config{}, updatedFields, errors.NewError("flag needs an argument: --set")
	}
	for i := 0; i < len(kvs)-1; i += 2 {
		// TODO: move this list to this package?
		_, ok := cliflags.AllFlagsHelp()[kvs[i]]
		if !ok {
			return Config{}, updatedFields, errors.NewError(fmt.Sprintf("%s is not a valid configuration option", safeKeyForError(kvs[i])))
		}
	}

	var currField string
	for i, v := range kvs {
		if i%2 == 0 {
			currField = v
			updatedFields = append(updatedFields, v)
		} else {
			switch currField {
			case cliflags.AccessTokenFlag:
				c.AccessToken = v
			case cliflags.AnalyticsOptOut:
				val, err := strconv.ParseBool(v)
				if err != nil {
					return Config{}, nil, errors.NewError("analytics-opt-out must be true or false")
				}

				c.AnalyticsOptOut = &val
			case cliflags.BaseURIFlag:
				c.BaseURI = v
			case cliflags.CorsEnabledFlag:
				val, err := strconv.ParseBool(v)
				if err != nil {
					return Config{}, nil, errors.NewError("cors-enabled must be true or false")
				}
				c.CorsEnabled = &val
			case cliflags.CorsOriginFlag:
				c.CorsOrigin = v
			case cliflags.PortFlag:
				c.Port = v
			case cliflags.SyncOnceFlag:
				val, err := strconv.ParseBool(v)
				if err != nil {
					return Config{}, nil, errors.NewError("sync-once must be true or false")
				}
				c.SyncOnce = &val
			case cliflags.DevStreamURIFlag:
				c.DevStreamURI = v
			case cliflags.EnvironmentFlag:
				c.Environment = v
			case cliflags.FlagFlag:
				c.Flag = v
			case cliflags.HostFlag:
				c.Host = v
			case cliflags.OutputFlag:
				val, err := output.NewOutputKind(v)
				if err != nil {
					return Config{}, nil, err
				}
				c.Output = val.String()
			case cliflags.ProjectFlag:
				c.Project = v
			case cliflags.UpdateCheckOptOut:
				val, err := strconv.ParseBool(v)
				if err != nil {
					return Config{}, nil, errors.NewError("update-check-opt-out must be true or false")
				}

				c.UpdateCheckOptOut = &val
			}
		}
	}

	return c, updatedFields, nil
}

// Remove validates the key exists but doesn't do anything else since we unset the value when
// writing to disk.
func (c Config) Remove(key string) (Config, error) {
	_, ok := cliflags.AllFlagsHelp()[key]
	if !ok {
		return Config{}, errors.NewError(fmt.Sprintf("%s is not a valid configuration option", safeKeyForError(key)))
	}

	return c, nil
}

// GetConfigFile gets the full path to the config file.
func GetConfigFile() string {
	configPath := os.Getenv("XDG_CONFIG_HOME")
	if configPath == "" {
		home, err := homedir.Dir()
		if err != nil {
			return ""
		}
		configPath = filepath.Join(home, ".config")
	}
	configFilePath := filepath.Join(configPath, "ldcli")

	return filepath.Join(configFilePath, "config.yml")
}

// CheckNoValidTokenExists checks if the config file already contains an access token that still works.
// It returns an error if the token is set and isRejected is false for it.
func CheckNoValidTokenExists(filename string, isRejected func(accessToken string) bool) error {
	config, err := New(filename, os.ReadFile)
	if err != nil {
		return err
	}
	if config.AccessToken != "" && !isRejected(config.AccessToken) {
		return errors.NewError("Your access token is already set. Remove it from the config if you wish to reset it.")
	}

	return nil
}
