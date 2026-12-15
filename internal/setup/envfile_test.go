package setup

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMaskKey(t *testing.T) {
	assert.Equal(t, "sdk-****cdef", MaskKey("sdk-01234567-89ab-cdef"))
	assert.Equal(t, "mob-****cdef", MaskKey("mob-01234567-89ab-cdef"))
	assert.Equal(t, "****cdef", MaskKey("0123456789abcdef"))
	assert.Equal(t, "****", MaskKey("short"))
	assert.Equal(t, "a sdk-****cdef b", MaskSecrets("a sdk-01234567-89ab-cdef b", "sdk-01234567-89ab-cdef", ""))
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

func TestWriteSDKKeyToEnvFile(t *testing.T) {
	const key = "sdk-new-key-1234"
	tests := []struct {
		name   string
		before *string // nil means no .env file
		want   string
	}{
		{name: "creates the file", before: nil, want: "LAUNCHDARKLY_SDK_KEY=" + key + "\n"},
		{name: "empty file", before: ptr(""), want: "LAUNCHDARKLY_SDK_KEY=" + key + "\n"},
		{name: "adds a line", before: ptr("PORT=3000\n# comment\n"), want: "PORT=3000\n# comment\nLAUNCHDARKLY_SDK_KEY=" + key + "\n"},
		{name: "adds a line after no final newline", before: ptr("PORT=3000"), want: "PORT=3000\nLAUNCHDARKLY_SDK_KEY=" + key + "\n"},
		{name: "updates only the key line", before: ptr("A=1\nLAUNCHDARKLY_SDK_KEY=old\nB=2\n"), want: "A=1\nLAUNCHDARKLY_SDK_KEY=" + key + "\nB=2\n"},
		{name: "keeps export and spacing before the name", before: ptr("  export LAUNCHDARKLY_SDK_KEY = old\n"), want: "  export LAUNCHDARKLY_SDK_KEY=" + key + "\n"},
		{name: "does not touch a similar name", before: ptr("LAUNCHDARKLY_SDK_KEY_OLD=x\n"), want: "LAUNCHDARKLY_SDK_KEY_OLD=x\nLAUNCHDARKLY_SDK_KEY=" + key + "\n"},
		{name: "does not touch a comment", before: ptr("# LAUNCHDARKLY_SDK_KEY=x\n"), want: "# LAUNCHDARKLY_SDK_KEY=x\nLAUNCHDARKLY_SDK_KEY=" + key + "\n"},
		{name: "keeps CRLF", before: ptr("A=1\r\nLAUNCHDARKLY_SDK_KEY=old\r\n"), want: "A=1\r\nLAUNCHDARKLY_SDK_KEY=" + key + "\r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.before != nil {
				require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte(*tt.before), 0o600))
			}
			path, err := writeSDKKeyToEnvFile(dir, key)
			require.NoError(t, err)
			assert.Equal(t, filepath.Join(dir, ".env"), path)
			assert.Equal(t, tt.want, readFile(t, path))
		})
	}
}

func TestWriteSDKKeyToEnvFile_NewFileIsPrivate(t *testing.T) {
	dir := t.TempDir()
	path, err := writeSDKKeyToEnvFile(dir, "sdk-x-1234")
	require.NoError(t, err)
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestEnsureEnvFileIgnored(t *testing.T) {
	tests := []struct {
		name        string
		before      *string
		want        string
		wantUpdated bool
	}{
		{name: "creates the file", before: nil, want: ".env\n", wantUpdated: true},
		{name: "adds the entry", before: ptr("node_modules\n"), want: "node_modules\n.env\n", wantUpdated: true},
		{name: "adds a newline first", before: ptr("node_modules"), want: "node_modules\n.env\n", wantUpdated: true},
		{name: "already listed", before: ptr("node_modules\n.env\n"), want: "node_modules\n.env\n"},
		{name: "already listed from the root", before: ptr("/.env\n"), want: "/.env\n"},
		{name: "already listed with spaces", before: ptr("  .env  \n"), want: "  .env  \n"},
		{name: "a similar entry is not the same", before: ptr(".env.local\n"), want: ".env.local\n.env\n", wantUpdated: true},
		{name: "keeps CRLF", before: ptr("dist\r\n"), want: "dist\r\n.env\r\n", wantUpdated: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.before != nil {
				require.NoError(t, os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(*tt.before), 0o644))
			}
			path, updated, err := ensureEnvFileIgnored(dir)
			require.NoError(t, err)
			assert.Equal(t, tt.wantUpdated, updated)
			assert.Equal(t, tt.want, readFile(t, path))
		})
	}
}

func ptr(s string) *string { return &s }

func TestSaveSDKKey(t *testing.T) {
	dir := t.TempDir()
	res, err := SaveSDKKey(dir, "sdk-01234567-89ab-cdef-0123-456789abcdef", "env")
	require.NoError(t, err)
	assert.Equal(t, &EnvFileResult{
		Path:             filepath.Join(dir, ".env"),
		Variable:         "LAUNCHDARKLY_SDK_KEY",
		SDKKey:           "sdk-****cdef",
		Source:           "env",
		Gitignore:        filepath.Join(dir, ".gitignore"),
		GitignoreUpdated: true,
	}, res)
}

func TestHasHardcodedSDKKey(t *testing.T) {
	assert.True(t, hasHardcodedSDKKey("LaunchDarkly.init('sdk-01234567-89ab-cdef-0123-456789abcdef');"))
	assert.False(t, hasHardcodedSDKKey("LaunchDarkly.init(process.env.LAUNCHDARKLY_SDK_KEY);"))
	assert.False(t, hasHardcodedSDKKey("const key = 'sdk-demo';"))
}
