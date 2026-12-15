package setup

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// SDKKeyEnvVar is the variable that holds the server-side SDK key. The code
	// that setup writes reads it, and setup writes it to the .env file.
	SDKKeyEnvVar = "LAUNCHDARKLY_SDK_KEY"
	// EnvFileName is the file in the project directory that holds the SDK key.
	EnvFileName = ".env"
	gitignore   = ".gitignore"
)

// sdkKeyLine matches an assignment of LAUNCHDARKLY_SDK_KEY in a .env file, with
// an optional "export " in front of it.
var sdkKeyLine = regexp.MustCompile(`^(\s*(?:export\s+)?)` + SDKKeyEnvVar + `\s*=`)

// EnvFileResult tells what setup did with the SDK key. It never holds the
// key itself, only a masked form.
type EnvFileResult struct {
	Path     string `json:"path"`
	Variable string `json:"variable"`
	// SDKKey is the masked key, for example "sdk-****1234".
	SDKKey string `json:"sdk_key"`
	// Source is "env" when the key came from LAUNCHDARKLY_SDK_KEY, "api" when
	// setup read it from the environment in LaunchDarkly, or "flag" when it came
	// from the --sdk-key flag of setup init.
	Source string `json:"source"`
	// Gitignore is the .gitignore file that lists .env.
	Gitignore string `json:"gitignore"`
	// GitignoreUpdated is true when setup created .gitignore or added .env to it.
	GitignoreUpdated bool `json:"gitignore_updated"`
}

// MaskKey returns key with all but its last four characters hidden. It keeps a
// known prefix such as "sdk-" or "mob-", so the reader can tell the kind of key.
func MaskKey(key string) string {
	if len(key) <= 8 {
		return "****"
	}
	prefix := ""
	for _, p := range []string{"sdk-", "mob-"} {
		if strings.HasPrefix(key, p) {
			prefix = p
		}
	}
	return prefix + "****" + key[len(key)-4:]
}

// MaskSecrets replaces each non-empty secret in text with its masked form.
func MaskSecrets(text string, secrets ...string) string {
	for _, s := range secrets {
		if s != "" {
			text = strings.ReplaceAll(text, s, MaskKey(s))
		}
	}
	return text
}

// writeSDKKeyToEnvFile sets LAUNCHDARKLY_SDK_KEY in dir/.env. If the file does
// not exist, it creates it with mode 0600. In an existing file it changes only
// the lines that set the variable, or adds one line. Other lines stay as they are.
func writeSDKKeyToEnvFile(dir, key string) (string, error) {
	path := filepath.Join(dir, EnvFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return path, os.WriteFile(path, []byte(SDKKeyEnvVar+"="+key+"\n"), 0o600)
	}
	if err != nil {
		return path, err
	}

	newline := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		newline = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	found := false
	for i, line := range lines {
		if m := sdkKeyLine.FindStringSubmatch(line); m != nil {
			lines[i] = m[1] + SDKKeyEnvVar + "=" + key
			found = true
		}
	}
	if !found {
		// The last element is empty when the file ends with a newline.
		if n := len(lines); n > 0 && lines[n-1] == "" {
			lines = append(lines[:n-1], SDKKeyEnvVar+"="+key, "")
		} else {
			lines = append(lines, SDKKeyEnvVar+"="+key, "")
		}
	}
	// WriteFile keeps the mode of an existing file.
	return path, os.WriteFile(path, []byte(strings.Join(lines, newline)), 0o600)
}

// ensureEnvFileIgnored makes sure that dir/.gitignore lists .env. It creates the
// file if it does not exist. It does not add a second entry if a line already
// is ".env" or "/.env". It returns true when it changed the file.
func ensureEnvFileIgnored(dir string) (string, bool, error) {
	path := filepath.Join(dir, gitignore)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return path, true, os.WriteFile(path, []byte(EnvFileName+"\n"), 0o644)
	}
	if err != nil {
		return path, false, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		entry := strings.TrimSpace(line)
		if entry == EnvFileName || entry == "/"+EnvFileName {
			return path, false, nil
		}
	}
	text := string(data)
	newline := "\n"
	if strings.Contains(text, "\r\n") {
		newline = "\r\n"
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += newline
	}
	text += EnvFileName + newline
	return path, true, os.WriteFile(path, []byte(text), 0o644)
}

// SaveSDKKey writes the SDK key to dir/.env and makes sure that .gitignore lists
// .env. The result holds only the masked key. source says where the key came
// from: "env", "api", or "flag".
func SaveSDKKey(dir, key, source string) (*EnvFileResult, error) {
	envPath, err := writeSDKKeyToEnvFile(dir, key)
	if err != nil {
		return nil, fmt.Errorf("cannot write %s to %s: %w", SDKKeyEnvVar, envPath, err)
	}
	ignorePath, updated, err := ensureEnvFileIgnored(dir)
	if err != nil {
		return nil, fmt.Errorf("cannot add %s to %s: %w", EnvFileName, ignorePath, err)
	}
	return &EnvFileResult{
		Path:             envPath,
		Variable:         SDKKeyEnvVar,
		SDKKey:           MaskKey(key),
		Source:           source,
		Gitignore:        ignorePath,
		GitignoreUpdated: updated,
	}, nil
}

// hardcodedSDKKey matches a server-side SDK key in source code, as an earlier
// ldcli version wrote it into the entry file.
var hardcodedSDKKey = regexp.MustCompile(`\bsdk-[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`)

// hasHardcodedSDKKey reports whether content holds a server-side SDK key.
func hasHardcodedSDKKey(content string) bool {
	return hardcodedSDKKey.MatchString(content)
}
