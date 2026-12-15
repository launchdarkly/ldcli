package prompt_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
)

const (
	launchDarklyNewerMessage = "LaunchDarkly has a newer version of variation production/support/default " +
		"than this working copy's last sync"
	launchDarklyNewerNextStep = "Pull the latest changes from Git and run sync again, or pass --force to overwrite it."
)

// writeCodeOwnedVariation writes a local variation and a code-canonical
// LaunchDarkly variation. If base is not nil, the lock and the remote manifest
// record it as the last sync of this working copy.
func writeCodeOwnedVariation(t *testing.T, base *syncdomain.Variation, local, server syncdomain.Variation) (string, *directAPI) {
	t.Helper()
	root := initRepository(t)
	if base != nil {
		writeManifestResources(t, root, *base)
	}
	writeVariation(t, root, local, false)
	return root, &directAPI{
		variation: &server,
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionCodeCanonical,
		},
	}
}

func variationPatches(api *directAPI) int {
	return countRequests(api.requests, http.MethodPatch, "/variations/default")
}

func TestCodeOwnedVariationPushesWhenOnlyTheLocalFileChanged(t *testing.T) {
	base := variation("Base")
	root, api := writeCodeOwnedVariation(t, &base, variation("Local"), base)

	_, _, err := runPrompt(t, root, api, "--yes", "--no-input")

	require.NoError(t, err)
	assert.Equal(t, "Local", api.variation.Name, "LaunchDarkly still has the last sync, so the push is safe")
	assert.Equal(t, 1, variationPatches(api))
}

func TestCodeOwnedVariationRefusesAPushOverANewerLaunchDarklyVersion(t *testing.T) {
	base := variation("Base")
	for name, local := range map[string]syncdomain.Variation{
		"local unchanged":   base,
		"both sides change": variation("Local"),
	} {
		t.Run(name, func(t *testing.T) {
			// LaunchDarkly changed after the last sync, and no other working
			// copy recorded the change in the remote manifest.
			root, api := writeCodeOwnedVariation(t, &base, local, variation("Newer"))

			stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
			require.Error(t, err)
			assert.Equal(t, []string{"variation support/default conflict"}, planRows(t, stdout))
			var plan struct {
				Resources []struct {
					ErrorCode string `json:"errorCode"`
					NextStep  string `json:"nextStep"`
				} `json:"resources"`
			}
			require.NoError(t, json.Unmarshal([]byte(stdout), &plan))
			require.Len(t, plan.Resources, 1)
			assert.Equal(t, string(syncdomain.ErrorLaunchDarklyNewer), plan.Resources[0].ErrorCode)
			assert.Equal(t, launchDarklyNewerNextStep, plan.Resources[0].NextStep)

			_, stderr, err := runPrompt(t, root, api, "--yes", "--no-input", "--conflict", "local")

			require.Error(t, err, "--conflict does not choose a side for a resource that the repository owns")
			assert.Contains(t, err.Error(), launchDarklyNewerMessage+" (code: launchdarkly_newer)")
			assert.Contains(t, err.Error(), "Suggestion: "+launchDarklyNewerNextStep)
			assert.Contains(t, stderr, "1 conflict.")
			assert.Contains(t, stderr, "LaunchDarkly has a newer version")
			assert.NotContains(t, stderr, "choose a side with --conflict")
			assert.Equal(t, "Newer", api.variation.Name, "LaunchDarkly keeps the newer version")
			assert.Zero(t, variationPatches(api))
		})
	}
}

func TestCodeOwnedVariationForcePushesOverANewerLaunchDarklyVersion(t *testing.T) {
	base := variation("Base")
	root, api := writeCodeOwnedVariation(t, &base, base, variation("Newer"))

	stdout, _, err := runPrompt(t, root, api, "--yes", "--no-input", "--force", "--output", "json")

	require.NoError(t, err)
	assert.Contains(t, stdout, `"action": "update_server"`)
	assert.Equal(t, "Base", api.variation.Name, "--force replaces the LaunchDarkly version")
	assert.Equal(t, 1, variationPatches(api))
}

// When another working copy synced the newer version, the row pulls it, or
// asks when the file changed too. --force pushes over it.
func TestCodeOwnedVariationSyncedElsewhere(t *testing.T) {
	base := variation("Base")
	for name, test := range map[string]struct {
		local     syncdomain.Variation
		arguments []string
		action    string
		want      string
	}{
		"local unchanged pulls": {base, nil, "update_local", "Newer"},
		"force pushes":          {variation("Local"), []string{"--force"}, "update_server", "Local"},
	} {
		t.Run(name, func(t *testing.T) {
			root, api := writeCodeOwnedVariation(t, &base, test.local, variation("Newer"))
			writeRemoteManifest(t, root, variation("Newer"))

			arguments := append([]string{"--yes", "--no-input", "--output", "json"}, test.arguments...)
			stdout, _, err := runPrompt(t, root, api, arguments...)

			require.NoError(t, err)
			assert.Contains(t, stdout, `"action": "`+test.action+`"`)
			assert.Equal(t, test.want, api.variation.Name)
		})
	}

	root, api := writeCodeOwnedVariation(t, &base, variation("Local"), variation("Newer"))
	writeRemoteManifest(t, root, variation("Newer"))
	stdout, _, err := runPrompt(t, root, api, "--dry-run", "--output", "json")
	require.Error(t, err)
	assert.Equal(t, []string{"variation support/default conflict"}, planRows(t, stdout))
	assert.NotContains(t, stdout, string(syncdomain.ErrorLaunchDarklyNewer), "a change of another copy is a choice of sides")
	assert.Zero(t, variationPatches(api))
}

// Without a baseline, sync cannot tell which side changed. A first sync of a
// code-owned variation keeps its behavior and pushes.
func TestCodeOwnedVariationWithoutABaselinePushes(t *testing.T) {
	root, api := writeCodeOwnedVariation(t, nil, variation("Local"), variation("Server"))

	_, _, err := runPrompt(t, root, api, "--yes", "--no-input")

	require.NoError(t, err)
	assert.Equal(t, "Local", api.variation.Name)
	assert.Equal(t, 1, variationPatches(api))
}

// The check applies only to a resource that the repository owns. A
// LaunchDarkly-owned variation still pulls the newer version.
func TestServerOwnedVariationStillPullsANewerLaunchDarklyVersion(t *testing.T) {
	base := variation("Base")
	root, api := writeCodeOwnedVariation(t, &base, variation("Local"), variation("Newer"))
	api.directions["variation:support/default"] = syncdomain.SyncDirectionServerCanonical
	api.patterns = map[string]string{"variation:support/default": "support/default"}

	stdout, _, err := runPrompt(t, root, api, "--yes", "--no-input", "--output", "json")

	require.NoError(t, err)
	assert.Contains(t, stdout, `"action": "update_local"`)
	assert.Zero(t, variationPatches(api))
}
