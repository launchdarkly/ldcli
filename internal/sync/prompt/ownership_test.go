package prompt_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
	synclocal "github.com/launchdarkly/ldcli/internal/sync/local"
	syncprompt "github.com/launchdarkly/ldcli/internal/sync/prompt"
)

// requireNoSettingsWrite checks that sync never wrote the sync settings:
// LaunchDarkly records code as the owner from the synced manifest.
func requireNoSettingsWrite(t *testing.T, requests []string) {
	t.Helper()
	assert.Zero(t, countRequests(requests, http.MethodPatch, "/configs/sync/settings"), "no sync settings write")
}

// managedVariationWithLocalChange returns a working copy that tracks the
// managed variation support/default, with a local change to push.
func managedVariationWithLocalChange(t *testing.T) (string, *directAPI) {
	t.Helper()
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, variation("Local"), true)
	writeManifest(t, root, baseline)
	return root, &directAPI{variation: pointer(baseline)}
}

// linkPrompt links prompt.md to support/default and pushes the local copy.
func linkPrompt(t *testing.T, root string, api *directAPI) (string, error) {
	t.Helper()
	_, notes, err := runPrompt(t, root, api, "link", "--file", "prompt.md",
		"--project", "production", "--config-key", "support", "--key", "default",
		"--conflict", "local", "--yes", "--no-input")
	return notes, err
}

const (
	supportDefaultSetting = "variation:support/default"
	managedMessage        = "support/default is managed in LaunchDarkly; pulled, not pushed. " +
		"To manage it in code, switch it to Code in LaunchDarkly."
)

func managedInLaunchDarkly(api *directAPI) {
	api.directions = map[string]syncdomain.SyncDirection{supportDefaultSetting: syncdomain.SyncDirectionServerCanonical}
	api.patterns = map[string]string{supportDefaultSetting: "support/default"}
}

// A variation that no rule matches resolves to the server_canonical default,
// which does not make it pull: the push writes it, and writes no rule.
func TestPushOfAVariationWithoutARuleWritesNoSyncSettings(t *testing.T) {
	root, api := managedVariationWithLocalChange(t)

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	requireNoSettingsWrite(t, api.requests)
	assert.Equal(t, 1, countRequests(api.requests, http.MethodPatch, "/variations/default"))
	assert.Equal(t, "Local", api.variation.Name)
}

// A variation that code owns is pushed.
func TestPushOfACodeOwnedVariation(t *testing.T) {
	root, api := managedVariationWithLocalChange(t)
	api.directions = map[string]syncdomain.SyncDirection{supportDefaultSetting: syncdomain.SyncDirectionCodeCanonical}
	api.patterns = map[string]string{supportDefaultSetting: "support/default"}

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	requireNoSettingsWrite(t, api.requests)
	assert.Equal(t, 1, countRequests(api.requests, http.MethodPatch, "/variations/default"))
	assert.Equal(t, "Local", api.variation.Name)
}

// A variation with an explicit LaunchDarkly rule is never pushed,
// and the user learns why: on stderr, and as a notes entry in --output json.
func TestPushSkipsAVariationManagedInLaunchDarkly(t *testing.T) {
	for _, arguments := range [][]string{{"--yes"}, {"--yes", "--output", "json"}} {
		t.Run(strings.Join(arguments, " "), func(t *testing.T) {
			root, api := managedVariationWithLocalChange(t)
			managedInLaunchDarkly(api)

			stdout, stderr, err := runPrompt(t, root, api, arguments...)

			require.NoError(t, err)
			assert.Contains(t, stderr, managedMessage)
			if len(arguments) > 1 {
				assert.Contains(t, jsonNotes(t, stdout), managedMessage, "stdout: %s", stdout)
			}
			assert.Zero(t, countRequests(api.requests, http.MethodPatch, "/variations/default"), "no push")
			assert.Equal(t, "Baseline", api.variation.Name)
		})
	}
}

// jsonNotes returns the notes of every JSON document in stdout.
func jsonNotes(t *testing.T, stdout string) []string {
	t.Helper()
	var notes []string
	decoder := json.NewDecoder(strings.NewReader(stdout))
	for {
		var document struct {
			Notes []string `json:"notes"`
		}
		err := decoder.Decode(&document)
		if errors.Is(err, io.EOF) {
			return notes
		}
		require.NoError(t, err, "stdout is JSON: %s", stdout)
		notes = append(notes, document.Notes...)
	}
}

// A variation with an explicit LaunchDarkly rule still pulls the changes made
// in LaunchDarkly.
func TestPullOfAVariationManagedInLaunchDarkly(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, false)
	writeManifest(t, root, baseline)
	api := &directAPI{variation: pointer(variation("Server"))}
	managedInLaunchDarkly(api)

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	compiled, err := synclocal.Compile(os.DirFS(root))
	require.NoError(t, err)
	require.Len(t, compiled, 1)
	assert.Equal(t, "Server", compiled[0].Variation.Name)
	requireNoSettingsWrite(t, api.requests)
}

// D2: linked variations follow ownership too. A server_canonical direction
// that no rule produced is not a LaunchDarkly owner, so a linked variation is
// pushed.
func TestPushOfALinkedVariationWithoutARule(t *testing.T) {
	root, api := linkedVariationForPush(t)
	api.directions[supportDefaultSetting] = syncdomain.SyncDirectionServerCanonical

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	requireNoSettingsWrite(t, api.requests)
	assert.Equal(t, "Local text", api.variation.Instructions)
}

// A read of the sync settings that fails with an error other than 404 stops
// the push before any variation write.
func TestPushStopsWhenTheSyncSettingsReadFails(t *testing.T) {
	root, api := managedVariationWithLocalChange(t)
	api.settingsReadErr = errors.New(`{"code":"internal","statusCode":500}`)

	_, _, err := runPrompt(t, root, api, "--yes")

	require.Error(t, err)
	assert.Zero(t, countRequests(api.requests, http.MethodPatch, "/variations/default"), "no variation write")
	assert.Equal(t, "Baseline", api.variation.Name)
}

// A sync settings read that answers without an entry for a variation (here
// the 400 for an unsupported kind) fails closed: no push.
func TestPushFailsClosedWhenTheSyncSettingIsMissing(t *testing.T) {
	root, api := managedVariationWithLocalChange(t)
	api.settingsReadErr = errors.New(`{"code":"invalid_request","message":"unsupported resource kind","statusCode":400}`)

	_, _, err := runPrompt(t, root, api, "--yes")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "LaunchDarkly returned no sync setting")
	assert.Contains(t, err.Error(), string(syncdomain.ErrorSyncSettingUnavailable))
	assert.Zero(t, countRequests(api.requests, http.MethodPatch, "/variations/default"), "no push")
	assert.Equal(t, "Baseline", api.variation.Name)
}

// Without the sync settings API, there is no ownership to read, so the push
// goes ahead as before, with no warning.
func TestPushWithoutTheSettingsAPIPushes(t *testing.T) {
	root, api := managedVariationWithLocalChange(t)
	api.settingsReadErr = errors.New(`{"code":"not_found","message":"Not found","statusCode":404}`)

	_, notes, err := runScoped(t, root, api, syncprompt.Options{
		Scope: syncdomain.ScopePrompts, Action: syncprompt.SyncAction{}, Yes: true,
	})

	require.NoError(t, err)
	assert.NotContains(t, notes, "ownership")
	assert.Equal(t, 1, countRequests(api.requests, http.MethodPatch, "/variations/default"))
	assert.Equal(t, "Local", api.variation.Name)
}

// A push that LaunchDarkly refuses with a 403 names the action that the
// variation write needs, updateAIConfigVariation, not a generic error and
// not an action that does not exist.
func TestPromptPushNamesUpdateAIConfigVariationWhenTheVariationWriteIsForbidden(t *testing.T) {
	root, api := managedVariationWithLocalChange(t)
	api.directions = map[string]syncdomain.SyncDirection{supportDefaultSetting: syncdomain.SyncDirectionCodeCanonical}
	api.patterns = map[string]string{supportDefaultSetting: "support/default"}
	api.variationWriteErr = errors.New(`{"code":"forbidden","statusCode":403}`)

	_, _, err := runPrompt(t, root, api, "--yes", "--output=plaintext")

	require.Error(t, err)
	assert.Equal(t, 1, countRequests(api.requests, http.MethodPatch, "/ai-configs/support/variations/default"), "the variation write is tried")
	requireNoSettingsWrite(t, api.requests)
	assert.Contains(t, err.Error(), "updateAIConfigVariation")
	assert.NotContains(t, err.Error(), "syncAIConfigVariation", "no role has an action of that name")
	assert.Contains(t, err.Error(), "proj/production:env/*:aiconfig/support", "names the AI Config resource as roles use it")
}

// A role without updateSyncManifest is refused before the first write. The
// check is an empty manifest patch, which LaunchDarkly refuses with a 403
// before it validates the body, so nothing changes in LaunchDarkly.
func TestPromptPushStopsBeforeAnyWriteWhenTheManifestCheckIsForbidden(t *testing.T) {
	root, api := managedVariationWithLocalChange(t)
	api.manifestPreflightErr = errors.New(`{"code":"forbidden","message":"Access to the requested resource was denied","statusCode":403}`)

	_, _, err := runPrompt(t, root, api, "--yes", "--output=plaintext")

	require.Error(t, err)
	assert.Equal(t, "Baseline", api.variation.Name, "the variation write did not happen")
	assert.Zero(t, countRequests(api.requests, http.MethodPatch, "/ai-configs/support/variations/default"))
	assert.Equal(t, 1, countRequests(api.requests, http.MethodPatch, "/configs/sync/manifests"), "one check, no write")
	assert.Contains(t, err.Error(), "production/support/default: your role cannot update the sync manifest")
	assert.Contains(t, err.Error(), "Nothing was applied")
	assert.Contains(t, err.Error(), "updateSyncManifest")
	assert.Contains(t, err.Error(), "proj/production:ai-code-sync/*")
	assert.Contains(t, err.Error(), "sync_manifest_forbidden")
}

// A pull writes no variation in LaunchDarkly, but the manifest records the
// pulled fingerprint, so a role without updateSyncManifest must stop before
// the pull changes the local file.
func TestPromptPullStopsBeforeAnyWriteWhenTheManifestCheckIsForbidden(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, false)
	writeManifest(t, root, baseline)
	api := &directAPI{variation: pointer(variation("Server"))}
	managedInLaunchDarkly(api)
	forbidden := errors.New(`{"code":"forbidden","message":"Access to the requested resource was denied","statusCode":403}`)
	api.manifestPreflightErr = forbidden
	api.manifestWriteErr = forbidden
	lockPath := filepath.Join(root, syncdomain.RootDir, "sync.lock")
	lockBefore, err := os.ReadFile(lockPath)
	require.NoError(t, err)

	_, _, err = runPrompt(t, root, api, "--yes", "--output=plaintext")

	require.Error(t, err)
	compiled, compileErr := synclocal.Compile(os.DirFS(root))
	require.NoError(t, compileErr)
	require.Len(t, compiled, 1)
	assert.Equal(t, "Baseline", compiled[0].Variation.Name, "the local file keeps its text")
	lockAfter, readErr := os.ReadFile(lockPath)
	require.NoError(t, readErr)
	assert.Equal(t, string(lockBefore), string(lockAfter), "sync.lock records nothing")
	assert.Equal(t, 1, countRequests(api.requests, http.MethodPatch, "/configs/sync/manifests"), "one check, no write")
	assert.Contains(t, err.Error(), "Nothing was applied")
}

// A stale row whose file and LaunchDarkly still match sync.lock changes only
// the remote manifest, so the access check must cover its project before
// the first write, as it does for a push or a pull.
func TestPromptStaleInSyncRowStopsWhenTheManifestCheckIsForbidden(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeVariation(t, root, baseline, false)
	writeManifest(t, root, baseline)
	api := &directAPI{variation: pointer(baseline)}
	_, _, err := runPrompt(t, root, api, "--yes")
	require.NoError(t, err)
	other := variation("Other working copy")
	writeRemoteManifest(t, root, other)
	manifestsByRoot[root].Items[0].Version = 2
	forbidden := errors.New(`{"code":"forbidden","message":"Access to the requested resource was denied","statusCode":403}`)
	api.manifestPreflightErr = forbidden
	api.manifestWriteErr = forbidden
	api.requests = nil
	lockPath := filepath.Join(root, syncdomain.RootDir, "sync.lock")
	lockBefore, err := os.ReadFile(lockPath)
	require.NoError(t, err)

	_, _, err = runPrompt(t, root, api, "--yes", "--output=plaintext")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "production/support/default: your role cannot update the sync manifest")
	assert.Contains(t, err.Error(), "Nothing was applied")
	assert.Equal(t, 1, countRequests(api.requests, http.MethodPatch, "/configs/sync/manifests"), "one check, no write")
	lockAfter, readErr := os.ReadFile(lockPath)
	require.NoError(t, readErr)
	assert.Equal(t, string(lockBefore), string(lockAfter), "sync.lock records nothing")
	assertManifestFingerprint(t, root, other)
}

// A variation that LaunchDarkly manages pulls over a local edit while
// LaunchDarkly still matches sync.lock. When another working copy synced it
// too, the note must not say that LaunchDarkly holds the other copy's change.
func TestPromptStaleManagedPullNamesTheRuleAndNotTheOtherCopy(t *testing.T) {
	root, api := managedVariationWithLocalChange(t)
	managedInLaunchDarkly(api)
	writeRemoteManifest(t, root, variation("Other working copy"))
	manifestsByRoot[root].Items[0].Version = 2

	_, review, err := runPrompt(t, root, api, "--dry-run")

	require.NoError(t, err)
	assert.Contains(t, review, "Note: Another working copy synced variation production/support/default after your sync.lock. "+
		"A LaunchDarkly sync rule or the managed setting owns the resource, so this sync pulls LaunchDarkly over your local edit. "+
		"Run git pull afterwards, so that your sync.lock and theirs agree.\n")
	assert.NotContains(t, review, "LaunchDarkly holds that change")
}

// A pull that repins stale tool pins writes the variation in LaunchDarkly, so
// a role without updateSyncManifest must stop before the pull changes anything.
func TestPromptPullWithStalePinsStopsBeforeAnyWriteWhenTheManifestCheckIsForbidden(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Help\n"), 0o644))
	writeLocalFile(t, root, "configs/support/default.ref.yaml",
		"formatVersion: 1\nfile: prompt.md\nformat: markdown\ntools:\n  - key: search\n")
	writeLocalFile(t, root, "tools/search.json",
		`{"formatVersion":1,"key":"search","schema":{"type":"object"}}`+"\n")
	server := variation("Server")
	server.Instructions = "Help from LaunchDarkly"
	server.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	api := &directAPI{
		variation: &server,
		tools: map[string]versionedTool{"search": {
			Tool: syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}}, Version: 2,
		}},
		directions: map[string]syncdomain.SyncDirection{
			"variation:support/default": syncdomain.SyncDirectionServerCanonical,
		},
		patterns: map[string]string{"variation:support/default": "support/default"},
	}
	forbidden := errors.New(`{"code":"forbidden","message":"Access to the requested resource was denied","statusCode":403}`)
	api.manifestPreflightErr = forbidden
	api.manifestWriteErr = forbidden
	lockPath := filepath.Join(root, syncdomain.RootDir, "sync.lock")
	lockBefore, _ := os.ReadFile(lockPath)

	_, _, err := runPrompt(t, root, api, "--yes", "--output=plaintext")

	require.Error(t, err)
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search", Version: 1}}, api.variation.Tools,
		"the variation in LaunchDarkly keeps its pins")
	prompt, readErr := os.ReadFile(filepath.Join(root, "prompt.md"))
	require.NoError(t, readErr)
	assert.Equal(t, "Help\n", string(prompt), "the local file keeps its text")
	lockAfter, _ := os.ReadFile(lockPath)
	assert.Equal(t, string(lockBefore), string(lockAfter), "sync.lock records nothing, with or without the early stop")
	assert.Contains(t, err.Error(), "Nothing was applied")
}

// An add that creates a variation writes its file before the apply. A
// refusal of the manifest check happens before the first write, so the file
// goes, as it does when LaunchDarkly rejects the create.
func TestPromptAddRemovesTheNewFileWhenTheManifestCheckIsForbidden(t *testing.T) {
	root := initRepository(t)
	api := &directAPI{modelConfigs: []syncapi.ModelConfig{claude}}
	api.manifestPreflightErr = errors.New(`{"code":"forbidden","statusCode":403}`)

	_, stderr, err := runPrompt(t, root, api, "add", "--project", "production", "--config-key", "support", "--key", "escalation",
		"--model-config-key", "claude", "--content", "Escalate.", "--yes", "--no-input")

	require.ErrorContains(t, err, "Nothing was applied")
	assert.Contains(t, stderr, "Note: Removed .launchdarkly/production/"+escalationFile+".\n")
	assert.NoFileExists(t, filepath.Join(root, syncdomain.RootDir, "production", escalationFile))
	assert.Zero(t, countRequests(api.requests, http.MethodPost, "/ai-configs/support/variations"), "no create request")
}

// A role with updateSyncManifest gets a 400 for the empty patch, because the
// body has no changes. The push proceeds, and the manifest write after it
// records the change.
func TestPromptPushProceedsWhenTheManifestCheckGetsA400(t *testing.T) {
	root, api := managedVariationWithLocalChange(t)
	api.manifestPreflightErr = errors.New(`{"code":"invalid_request","message":"upserts or deletions required","statusCode":400}`)

	stdout, _, err := runPrompt(t, root, api, "--yes", "--output", "json")

	require.NoError(t, err)
	assert.Contains(t, stdout, `"status": "succeeded"`)
	assert.Equal(t, "Local", api.variation.Name, "the push happened")
	assert.Equal(t, 2, countRequests(api.requests, http.MethodPatch, "/configs/sync/manifests"), "the check and the write")
	assertManifestFingerprint(t, root, variation("Local"))
}

// The check runs only before a write. A dry run and a plan that is in sync
// send no manifest patch.
func TestPromptMakesNoManifestCheckWithoutAWrite(t *testing.T) {
	root, api := managedVariationWithLocalChange(t)
	api.manifestPreflightErr = errors.New(`{"code":"forbidden","statusCode":403}`)

	_, _, err := runPrompt(t, root, api, "--dry-run")
	require.NoError(t, err)
	assert.Zero(t, countRequests(api.requests, http.MethodPatch, "/configs/sync/manifests"), "a dry run makes no check")

	inSync := initRepository(t)
	writeVariation(t, inSync, variation("Baseline"), true)
	writeManifest(t, inSync, variation("Baseline"))
	api = &directAPI{variation: pointer(variation("Baseline"))}
	api.manifestPreflightErr = errors.New(`{"code":"forbidden","statusCode":403}`)

	_, _, err = runPrompt(t, inSync, api, "--yes")
	require.NoError(t, err)
	assert.Zero(t, countRequests(api.requests, http.MethodPatch, "/configs/sync/manifests"), "an in-sync plan makes no check")
}

// A push whose check passed, whose variation write succeeded, and whose
// manifest write then gets a 403 names the missing action, updateSyncManifest
// on the ai-code-sync resource, and says that LaunchDarkly has the change.
func TestPromptPushNamesUpdateSyncManifestWhenTheManifestWriteIsForbidden(t *testing.T) {
	root, api := managedVariationWithLocalChange(t)
	api.manifestWriteErr = errors.New(`{"code":"forbidden","message":"Access to the requested resource was denied","statusCode":403}`)

	stdout, _, err := runPrompt(t, root, api, "--yes", "--output=json")

	require.Error(t, err)
	assert.Equal(t, "Local", api.variation.Name, "the variation write happened")
	assert.Contains(t, stdout, `"status": "succeeded"`, "the row reports the write")
	assert.Contains(t, err.Error(), `"code":"sync_manifest_forbidden"`)
	assert.Contains(t, err.Error(), "updateSyncManifest")
	assert.Contains(t, err.Error(), "proj/production:ai-code-sync/*", "names the sync resource as roles use it")
	assert.Contains(t, err.Error(), "applied its changes", "the user learns that the change is in LaunchDarkly")
}

// A link of a LaunchDarkly variation that no rule matches pushes it and
// writes no rule.
func TestLinkOfAVariationWithoutARule(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local prompt.\n"), 0o644))
	api := &directAPI{variation: pointer(variation("Server"))}

	_, err := linkPrompt(t, root, api)

	require.NoError(t, err)
	requireNoSettingsWrite(t, api.requests)
	assert.Equal(t, "Local prompt.", api.variation.Instructions)
}

// A link of a variation with an explicit LaunchDarkly rule does not push it,
// and the user learns why.
func TestLinkLeavesAVariationManagedInLaunchDarkly(t *testing.T) {
	root := initRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "prompt.md"), []byte("Local prompt.\n"), 0o644))
	api := &directAPI{variation: pointer(variation("Server"))}
	managedInLaunchDarkly(api)

	notes, err := linkPrompt(t, root, api)

	require.NoError(t, err)
	assert.Contains(t, notes, "support/default is managed in LaunchDarkly")
	assert.Zero(t, countRequests(api.requests, http.MethodPatch, "/variations/default"), "no push")
	assert.Equal(t, "Help", api.variation.Instructions)
}

// A 403 that the server lock sends because code owns the variation is not a
// missing permission: the error passes on what LaunchDarkly said instead of
// asking for updateAIConfigVariation.
func TestPromptPushDoesNotBlameTheRoleWhenTheLockRejectsTheWrite(t *testing.T) {
	root, api := managedVariationWithLocalChange(t)
	api.directions = map[string]syncdomain.SyncDirection{supportDefaultSetting: syncdomain.SyncDirectionCodeCanonical}
	api.patterns = map[string]string{supportDefaultSetting: "support/default"}
	api.variationWriteErr = errors.New(`{"code":"managed_in_code","message":"Variation default in AI Config support is managed in code, so LaunchDarkly rejected this change.","statusCode":403}`)

	_, _, err := runPrompt(t, root, api, "--yes", "--output=plaintext")

	require.Error(t, err)
	assert.NotContains(t, err.Error(), "updateAIConfigVariation", "the caller holds the permission; the lock is the cause")
	assert.Contains(t, err.Error(), "is managed in code")
}

// A deleted file of a variation that code owns gives the repository no value
// to push. Sync still refuses, and the problem names the variation and the
// commands that restore the file or stop the sync.
func TestDeletedFileOfACodeOwnedVariationNamesTheRecoveryCommands(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeManifest(t, root, baseline)
	api := &directAPI{variation: pointer(baseline)}
	api.directions = map[string]syncdomain.SyncDirection{supportDefaultSetting: syncdomain.SyncDirectionCodeCanonical}
	api.patterns = map[string]string{supportDefaultSetting: "support/default"}

	_, _, err := runPrompt(t, root, api, "--yes", "--output=plaintext")

	require.EqualError(t, err, "variation production/support/default: "+
		"the file is missing, and this repository owns the variation (code: local_file_missing)\n"+
		"Suggestion: To restore the file from LaunchDarkly, run ldcli sync prompts add production/support/default. "+
		"To stop the sync of the variation, run ldcli sync prompts detach production/support/default.")
	assert.Zero(t, countRequests(api.requests, http.MethodPatch, "/variations/default"), "sync writes nothing")

	// Both commands in the suggestion work on this repository.
	detachRoot := initRepository(t)
	writeManifest(t, detachRoot, baseline)
	_, _, err = runPrompt(t, detachRoot, api, "detach", "production/support/default", "--yes", "--no-input")
	require.NoError(t, err)
	_, _, err = runPrompt(t, detachRoot, api, "--yes")
	require.NoError(t, err, "a detached variation does not sync")

	_, _, err = runPrompt(t, root, api, "add", "production/support/default", "--yes", "--no-input")
	require.NoError(t, err)
	_, _, err = runPrompt(t, root, api, "--yes")
	require.NoError(t, err, "a restored file syncs")
	assert.Zero(t, countRequests(api.requests, http.MethodPatch, "/variations/default"), "the restore writes nothing")
}

// A create that an explicit LaunchDarkly rule blocks is an error, not a pull,
// so it gets no "pulled, not pushed" note.
func TestCreateBlockedByALaunchDarklyRuleHasNoManagedNote(t *testing.T) {
	root := initRepository(t)
	writeVariation(t, root, variation("New"), true)
	api := &directAPI{}
	api.directions = map[string]syncdomain.SyncDirection{supportDefaultSetting: syncdomain.SyncDirectionServerCanonical}
	api.patterns = map[string]string{supportDefaultSetting: "support/*"}

	_, stderr, err := runPrompt(t, root, api, "--yes")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "server-canonical resource does not exist in LaunchDarkly")
	assert.NotContains(t, stderr, "pulled, not pushed")
}

// A pull of a variation that LaunchDarkly owns, which a changed tool then
// turns into a conflict, is not pulled, so it gets no "pulled, not pushed"
// note.
func TestManagedVariationTurnedIntoAConflictHasNoManagedNote(t *testing.T) {
	root := initRepository(t)
	baseline := variation("Baseline")
	writeManifest(t, root, baseline)
	trackTool(t, root, searchTool("old"))
	local := baseline
	local.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	local.Attachments = []syncdomain.Attachment{toolAttachment(searchTool("edited"), 0)}
	writeVariation(t, root, local, true)
	api := &directAPI{variation: pointer(baseline), tools: map[string]versionedTool{"search": {Tool: searchTool("new"), Version: 2}}}
	managedInLaunchDarkly(api)

	stdout, stderr, _ := runPrompt(t, root, api, "--dry-run", "--output", "json")

	assert.Contains(t, planRows(t, stdout), "variation support/default conflict")
	assert.NotContains(t, stdout, "pulled, not pushed")
	assert.NotContains(t, stderr, "pulled, not pushed")
}

// Every request of a sync carries the sync source of the repository in
// LD-Sync-Source, so LaunchDarkly can tell a sync write from a UI write and
// check it against the sources that sync the resource. The User-Agent stays.
func TestSyncSendsTheRepositorySourceWithEveryRequest(t *testing.T) {
	root, api := managedVariationWithLocalChange(t)

	_, _, err := runPrompt(t, root, api, "--yes")

	require.NoError(t, err)
	require.NotEmpty(t, api.requests)
	assert.Equal(t, 1, countRequests(api.requests, http.MethodPatch, "/variations/default"), "the push happened")
	require.Len(t, api.syncSources, len(api.requests), "every request sent the header")
	for _, source := range api.syncSources {
		assert.Equal(t, "git:example/repo", source)
	}
}
