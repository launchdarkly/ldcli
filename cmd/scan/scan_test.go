package scan_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/scan/code"
)

// wrapperConfig describes the wrappers of the test repositories.
const wrapperConfig = `goWrapperFactories:
  NewBool: bool
  NewInt: int
  NewFloat64: float64
  NewString: string
  NewJson: json
  NewJSON: json
goVariationMethods:
  BoolVariationX: {flagKeyArg: 1, defaultArg: 3}
  IntVariationX: {flagKeyArg: 1, defaultArg: 3}
  Float64VariationX: {flagKeyArg: 1, defaultArg: 3}
  StringVariationX: {flagKeyArg: 1, defaultArg: 3}
  JsonVariationX: {flagKeyArg: 1, defaultArg: 3}
  JSONVariationX: {flagKeyArg: 1, defaultArg: 3}
tsWrapperFactories: [makeFlag]
definitionPatterns:
  - {lang: go, contains: flagkit.New}
  - {lang: typescript, contains: makeFlag}
  - {lang: tsx, contains: makeFlag}
`

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
}

func tsFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{code.ConfigFileName: wrapperConfig})
	writeFiles(t, dir, map[string]string{
		"flags.ts": "export const enableFoo = makeFlag('enable-foo', false);\n",
		"app.tsx": `import { enableFoo } from './flags';
export function Guard() {
  if (!enableFoo()) {
    return null;
  }
  return <A />;
}
`,
	})
	return dir
}

func call(t *testing.T, args ...string) ([]byte, error) {
	t.Helper()
	return cmd.CallCmd(t, cmd.APIClients{}, analytics.NoopClientFn{}.Tracker(), args)
}

func TestScan_NoAccessToken(t *testing.T) {
	dir := tsFixture(t)

	output, err := call(t, "scan", dir, "--project", "test-proj", "--output", "json")
	require.NoError(t, err)

	var rep struct {
		Flags []struct {
			ProjectKey string   `json:"projectKey"`
			FlagKey    string   `json:"flagKey"`
			Accessors  []string `json:"accessors"`
			CallSites  []any    `json:"callSites"`
		} `json:"flags"`
	}
	require.NoError(t, json.Unmarshal(output, &rep))
	require.Len(t, rep.Flags, 1)
	assert.Equal(t, "test-proj", rep.Flags[0].ProjectKey)
	assert.Equal(t, "enable-foo", rep.Flags[0].FlagKey)
	assert.Equal(t, []string{"enableFoo"}, rep.Flags[0].Accessors)
	assert.Len(t, rep.Flags[0].CallSites, 1)
}

func TestScan_ListedInRootHelp(t *testing.T) {
	output, err := call(t, "--help")
	require.NoError(t, err)
	assert.Contains(t, string(output), "Find feature flag evaluations in source code")
}

func TestAPICommandsStillRequireAccessToken(t *testing.T) {
	_, err := call(t, "flags", "archive", "--flag", "f", "--project", "p")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "access-token")
}

func fakeLaunchDarkly(t *testing.T) (string, *[]string) {
	t.Helper()
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.Header.Get("Authorization") != "live-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v2/projects/test-proj/environments":
			_, _ = w.Write([]byte(`{"items":[{"key":"production","critical":true},{"key":"dev","critical":false}]}`))
		case "/api/v2/flags/test-proj":
			_, _ = w.Write([]byte(`{"items":[{"key":"enable-foo","name":"Enable foo","temporary":true,"variations":[{"value":true},{"value":false}],
				"stale":{"readyForCodeRemoval":true,"readyToArchive":false},
				"environments":{"production":{"on":true,"fallthrough":{"variation":0},"offVariation":1}}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL, &paths
}

func TestScan_Live(t *testing.T) {
	dir := tsFixture(t)
	baseURI, paths := fakeLaunchDarkly(t)

	output, err := call(t, "scan", dir, "--project", "test-proj", "--live",
		"--access-token", "live-token", "--base-uri", baseURI, "--output", "json")
	require.NoError(t, err)

	assert.Contains(t, string(output), `"status": "removable"`)
	assert.Equal(t, []string{"/api/v2/projects/test-proj/environments", "/api/v2/flags/test-proj"}, *paths)
}

func TestScan_LiveOffCallsNoAPI(t *testing.T) {
	dir := tsFixture(t)
	baseURI, paths := fakeLaunchDarkly(t)

	output, err := call(t, "scan", dir, "--project", "test-proj", "--access-token", "live-token", "--base-uri", baseURI, "--output", "json")
	require.NoError(t, err)
	assert.NotContains(t, string(output), `"live"`)
	assert.Empty(t, *paths)
}

func TestScan_WritesThePage(t *testing.T) {
	dir := tsFixture(t)
	page := filepath.Join(t.TempDir(), "flags.html")

	out, err := call(t, "scan", dir, "--project", "test-proj", "--html", page)
	require.NoError(t, err)
	assert.Empty(t, out)
	html, err := os.ReadFile(page)
	require.NoError(t, err)
	assert.Contains(t, string(html), "<!doctype html>")
	assert.Contains(t, string(html), `"flagKey":"enable-foo"`)
}

func TestScan_LiveNeedsProject(t *testing.T) {
	dir := tsFixture(t)
	_, err := call(t, "scan", dir, "--live", "--access-token", "live-token")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--live needs a project")
}
