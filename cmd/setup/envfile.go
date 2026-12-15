package setup

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// sdkKeyEnvVar is the variable that holds the server-side SDK key. setup --yes
	// reads it from the environment and writes it to the .env file.
	sdkKeyEnvVar = "LAUNCHDARKLY_SDK_KEY"
	envFileName  = ".env"
	gitignore    = ".gitignore"
)

// sdkKeyLine matches an assignment of LAUNCHDARKLY_SDK_KEY in a .env file, with
// an optional "export " in front of it.
var sdkKeyLine = regexp.MustCompile(`^(\s*(?:export\s+)?)` + sdkKeyEnvVar + `\s*=`)

// EnvFileResult tells what setup --yes did with the SDK key. It never holds the
// key itself, only a masked form.
type EnvFileResult struct {
	Path     string `json:"path"`
	Variable string `json:"variable"`
	// SDKKey is the masked key, for example "sdk-****1234".
	SDKKey string `json:"sdk_key"`
	// Source is "env" when the key came from LAUNCHDARKLY_SDK_KEY, or "api" when
	// setup read it from the environment in LaunchDarkly.
	Source string `json:"source"`
	// Gitignore is the .gitignore file that lists .env.
	Gitignore string `json:"gitignore"`
	// GitignoreUpdated is true when setup created .gitignore or added .env to it.
	GitignoreUpdated bool `json:"gitignore_updated"`
}

// maskKey returns key with all but its last four characters hidden. It keeps a
// known prefix such as "sdk-" or "mob-", so the reader can tell the kind of key.
func maskKey(key string) string {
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

// maskSecrets replaces each non-empty secret in text with its masked form.
func maskSecrets(text string, secrets ...string) string {
	for _, s := range secrets {
		if s != "" {
			text = strings.ReplaceAll(text, s, maskKey(s))
		}
	}
	return text
}

// writeSDKKeyToEnvFile sets LAUNCHDARKLY_SDK_KEY in dir/.env. If the file does
// not exist, it creates it with mode 0600. In an existing file it changes only
// the lines that set the variable, or adds one line. Other lines stay as they are.
func writeSDKKeyToEnvFile(dir, key string) (string, error) {
	path := filepath.Join(dir, envFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return path, os.WriteFile(path, []byte(sdkKeyEnvVar+"="+key+"\n"), 0o600)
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
			lines[i] = m[1] + sdkKeyEnvVar + "=" + key
			found = true
		}
	}
	if !found {
		// The last element is empty when the file ends with a newline.
		if n := len(lines); n > 0 && lines[n-1] == "" {
			lines = append(lines[:n-1], sdkKeyEnvVar+"="+key, "")
		} else {
			lines = append(lines, sdkKeyEnvVar+"="+key, "")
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
		return path, true, os.WriteFile(path, []byte(envFileName+"\n"), 0o644)
	}
	if err != nil {
		return path, false, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		entry := strings.TrimSpace(line)
		if entry == envFileName || entry == "/"+envFileName {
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
	text += envFileName + newline
	return path, true, os.WriteFile(path, []byte(text), 0o644)
}
