package prompt

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	lderrors "github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/resources"
	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
	syncbootstrap "github.com/launchdarkly/ldcli/internal/sync/bootstrap"
	syncdetach "github.com/launchdarkly/ldcli/internal/sync/detach"
	synclocal "github.com/launchdarkly/ldcli/internal/sync/local"
	syncsource "github.com/launchdarkly/ldcli/internal/sync/source"
)

func TestRunnerBootstrapsMissingWorkspaceAndAddsToExistingWorkspace(t *testing.T) {
	tests := map[string]struct {
		createDirectory bool
		action          CommandAction
		wantInitial     bool
		wantDryRun      bool
	}{
		"missing workspace": {
			action:      SyncAction{},
			wantInitial: true,
		},
		"missing workspace dry run": {
			action:      SyncAction{DryRun: true},
			wantInitial: true,
			wantDryRun:  true,
		},
		"add to existing workspace": {
			createDirectory: true,
			action:          AddAction{},
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			root := initGitRepository(t)
			if test.createDirectory {
				require.NoError(t, os.Mkdir(filepath.Join(root, syncdomain.RootDir), 0o755))
			}

			called := false
			runner := NewRunner(noopResourceClient{})
			runner.bootstrap = func(options syncbootstrap.Options) error {
				called = true
				assert.Equal(t, test.wantInitial, options.Initial)
				assert.Equal(t, test.wantDryRun, options.DryRun)
				assert.NotNil(t, options.Catalog)
				assert.NotNil(t, options.Input)
				assert.NotNil(t, options.Output)
				return nil
			}

			err := runner.Run(Options{
				WorkingDirectory: root,
				AccessToken:      "token",
				BaseURI:          "https://example.com",
				Action:           test.action,
				Input:            os.Stdin,
				Output:           io.Discard,
				ErrorOutput:      io.Discard,
			})

			require.NoError(t, err)
			assert.True(t, called)
		})
	}
}

func TestRunnerRequiresGit(t *testing.T) {
	runner := NewRunner(noopResourceClient{})
	called := false
	runner.bootstrap = func(syncbootstrap.Options) error {
		called = true
		return nil
	}

	err := runner.Run(Options{
		WorkingDirectory: t.TempDir(),
		Input:            os.Stdin,
		Output:           io.Discard,
		ErrorOutput:      io.Discard,
	})

	require.ErrorIs(t, err, syncsource.ErrGitRequired)
	assert.False(t, called)
}

func TestRunnerWatchDoesNotRunInitialSync(t *testing.T) {
	root := initGitRepository(t)
	require.NoError(t, os.Mkdir(filepath.Join(root, syncdomain.RootDir), 0o755))
	runner := NewRunner(noopResourceClient{})
	watchCalled := false
	runner.watch = func(
		_ context.Context,
		repositoryRoot string,
		_ time.Duration,
		_ func(*sourceWatcher) error,
		_ io.Writer,
	) error {
		watchCalled = true
		expectedRoot, err := filepath.EvalSymlinks(root)
		require.NoError(t, err)
		assert.Equal(t, expectedRoot, repositoryRoot)
		return nil
	}

	err := runner.Run(Options{
		WorkingDirectory: root,
		Action:           SyncAction{Watch: true},
		Input:            os.Stdin,
		Output:           io.Discard,
		ErrorOutput:      io.Discard,
	})

	require.NoError(t, err)
	assert.True(t, watchCalled)
}

func TestRunnerDetachesWithoutCallingTheAPI(t *testing.T) {
	root := initGitRepository(t)
	runner := NewRunner(noopResourceClient{})
	called := false
	selection := syncdomain.VariationID("project", "config", "default")
	runner.detach = func(options syncdetach.Options) error {
		called = true
		assert.NotZero(t, options.Store)
		assert.NotZero(t, options.Baselines)
		assert.Equal(t, os.Stdin, options.Input)
		assert.Equal(t, io.Discard, options.Output)
		assert.Equal(t, syncdomain.KindVariation, options.Kind)
		assert.Equal(t, []syncdomain.ResourceID{selection}, options.Selections)
		return nil
	}

	err := runner.Run(Options{
		WorkingDirectory: root,
		Action:           DetachAction{Resources: []syncdomain.ResourceID{selection}},
		Input:            os.Stdin,
		Output:           io.Discard,
		ErrorOutput:      io.Discard,
	})

	require.NoError(t, err)
	assert.True(t, called)
}

func TestRunnerChecksAttachmentTerminalOnOutput(t *testing.T) {
	root := initGitRepository(t)
	require.NoError(t, os.Mkdir(filepath.Join(root, syncdomain.RootDir), 0o755))
	input := strings.NewReader("")
	var output, errorOutput strings.Builder
	var checkedInput io.Reader
	var checkedOutput io.Writer
	runner := NewRunner(noopResourceClient{})
	runner.isTerminal = func(input io.Reader, output io.Writer) bool {
		checkedInput = input
		checkedOutput = output
		return false
	}

	err := runner.Run(Options{
		WorkingDirectory: root,
		Action:           AttachAction{Kind: syncdomain.AttachmentTool},
		Input:            input,
		Output:           &output,
		ErrorOutput:      &errorOutput,
	})

	require.ErrorContains(t, err, "no synchronized projects are available")
	assert.Same(t, input, checkedInput)
	assert.Same(t, &output, checkedOutput)
}

func TestValidateOptions(t *testing.T) {
	require.ErrorContains(t, validateOptions(Options{
		Scope: syncdomain.ScopePrompts,
		Action: SourceLinkAction{
			ID: syncdomain.VariationID("project", "config", "default"), File: "prompt.txt",
		},
	}), `cannot tell the format of "prompt.txt" from its extension`)
	require.ErrorContains(t, validateOptions(Options{
		Action: SyncAction{Watch: true, DryRun: true},
	}), "watch does not support --dry-run")
	require.ErrorContains(t, validateOptions(Options{Action: AttachAction{Kind: "invalid"}}), "attachment kind")
	require.NoError(t, validateOptions(Options{
		Action: AttachAction{Kind: syncdomain.AttachmentTool, Key: "search"},
		Yes:    true,
	}))
}

func TestSamePlannedResourceStateDetectsChangedAttachmentPins(t *testing.T) {
	reviewedVariation := testVariation("reviewed")
	reviewedVariation.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 1}}
	currentVariation := reviewedVariation
	currentVariation.Tools = []syncdomain.AttachmentRef{{Key: "search", Version: 2}}
	reviewed := PlannedResource{
		ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/default"},
		Action: ActionUpdateServer, Server: &reviewedVariation, ServerHasStaleAttachmentPins: true,
	}
	current := reviewed
	current.Server = &currentVariation

	assert.False(t, samePlannedResourceState(reviewed, current))
}

func TestSamePlannedResourceStateDetectsChangedIndexedSelection(t *testing.T) {
	reviewed := PlannedResource{
		ID:     ResourceID{Kind: syncdomain.KindVariation, ProjectKey: "project", LookupKey: "config/default"},
		Action: ActionUpdateServer,
		IndexedSelections: []syncdomain.IndexedSelection{{
			Path: "select#0", CollectionLength: 2, Fingerprint: "sha256:" + strings.Repeat("a", 64),
		}},
	}
	current := reviewed
	current.IndexedSelections = slices.Clone(reviewed.IndexedSelections)
	current.IndexedSelections[0].Fingerprint = "sha256:" + strings.Repeat("b", 64)

	assert.False(t, samePlannedResourceState(reviewed, current))
}

func TestAttachToVariationPreservesExistingSharedAttachmentEdits(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	localDescription, serverDescription := "Local edit", "Server content"
	tool := syncdomain.Tool{Key: "search", Description: &localDescription, Schema: map[string]any{"type": "object"}}
	first := testVariation("first")
	first.Key = "first"
	first.Tools = []syncdomain.AttachmentRef{{Key: "search"}}
	first.Attachments = []syncdomain.Attachment{{Kind: syncdomain.AttachmentTool, Tool: &tool}}
	second := testVariation("second")
	second.Key = "second"
	_, err := store.Add([]synclocal.VariationFile{
		{ProjectKey: "project", ConfigKey: "config", Variation: first},
		{ProjectKey: "project", ConfigKey: "config", Variation: second},
	})
	require.NoError(t, err)

	transport := &attachmentMutationAPI{
		current: syncdomain.Tool{Key: "search", Description: &serverDescription, Schema: map[string]any{"type": "object"}},
		version: 2,
	}
	client := syncapi.NewClient(transport, "token", "https://example.com")
	err = attachToVariation(store, client, attachOptions{
		RepositoryRoot: root,
		ProjectKey:     "project",
		VariationID:    "config/second",
		Kind:           syncdomain.AttachmentTool,
		Key:            "search",
	})

	require.NoError(t, err)
	resources, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	for _, resource := range resources {
		require.Len(t, resource.Variation.Attachments, 1)
		assert.Equal(t, localDescription, *resource.Variation.Attachments[0].Tool.Description)
	}
}

// A tool file that no variation uses yet also keeps its local edit.
func TestAttachToVariationPreservesStandaloneAttachmentEdits(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	localDescription, serverDescription := "Local edit", "Server content"
	tool := syncdomain.Tool{Key: "search", Description: &localDescription, Schema: map[string]any{"type": "object"}}
	_, err := store.Add([]synclocal.VariationFile{{ProjectKey: "project", ConfigKey: "config", Variation: testVariation("default")}})
	require.NoError(t, err)
	_, err = store.ReplaceAttachments([]syncdomain.SyncedAttachment{{
		ProjectKey: "project", Attachment: syncdomain.Attachment{Kind: syncdomain.AttachmentTool, Tool: &tool},
	}})
	require.NoError(t, err)
	transport := &attachmentMutationAPI{
		current: syncdomain.Tool{Key: "search", Description: &serverDescription, Schema: map[string]any{"type": "object"}},
		version: 2,
	}

	err = attachToVariation(store, syncapi.NewClient(transport, "token", "https://example.com"), attachOptions{
		RepositoryRoot: root, ProjectKey: "project", VariationID: "config/default",
		Kind: syncdomain.AttachmentTool, Key: "search",
	})

	require.NoError(t, err)
	resources, err := synclocal.CompileWorkspace(root)
	require.NoError(t, err)
	require.Len(t, resources[0].Variation.Attachments, 1)
	assert.Equal(t, localDescription, *resources[0].Variation.Attachments[0].Tool.Description)
}

func TestEmptyAttachmentSearchReturnsNoResults(t *testing.T) {
	client := syncapi.NewClient(emptyAttachmentClient{}, "token", "https://example.com")

	page, err := client.SearchAttachments("project", syncdomain.AttachmentTool, "missing", 25, 0)

	require.NoError(t, err)
	assert.Empty(t, page.Items)
	assert.Zero(t, page.TotalCount)
}

func TestToolSearchPageReturnsTrueLatestVersion(t *testing.T) {
	transport := &toolSearchClient{}
	client := syncapi.NewClient(transport, "token", "https://example.com")

	page, err := client.SearchAttachments("project", syncdomain.AttachmentTool, "old description", 25, 0)

	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, 3, page.Items[0].Version)
	assert.Equal(t, 1, page.TotalCount)
	assert.Equal(t, 2, transport.requests)
}

func TestAttachPreservesOtherKinds(t *testing.T) {
	skill := syncdomain.Skill{Key: "support", Markdown: "# Support"}
	variation := syncdomain.Variation{
		Skills:      []syncdomain.AttachmentRef{{Key: "support"}},
		Attachments: []syncdomain.Attachment{{Kind: syncdomain.AttachmentSkill, Skill: &skill}},
	}
	tool := syncdomain.Tool{Key: "search", Schema: map[string]any{"type": "object"}}

	variation.Attach(syncdomain.Attachment{Kind: syncdomain.AttachmentTool, Version: 3, Tool: &tool})

	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "support"}}, variation.Skills)
	assert.Equal(t, []syncdomain.AttachmentRef{{Key: "search"}}, variation.Tools)
	assert.Len(t, variation.Attachments, 2)
}

// A watch gets its stop signal after the workspace exists. The manifest
// client of the workspace must still see the stop, so that a rate limit wait
// on a manifest read ends and no retry follows.
func TestRunnerWatchManifestClientStopsWithTheSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test sends an interrupt signal to its own process")
	}
	root := initGitRepository(t)
	store := synclocal.NewStore(root)
	_, err := store.Add([]synclocal.VariationFile{{ProjectKey: "project", ConfigKey: "config", Variation: testVariation("default")}})
	require.NoError(t, err)
	transport := &rateLimitedClient{}
	runner := NewRunner(transport)
	runner.watch = func(
		ctx context.Context,
		_ string,
		_ time.Duration,
		syncWorkspace func(*sourceWatcher) error,
		_ io.Writer,
	) error {
		process, err := os.FindProcess(os.Getpid())
		require.NoError(t, err)
		require.NoError(t, process.Signal(os.Interrupt))
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("the watch context did not end after the interrupt")
		}
		return syncWorkspace(nil)
	}

	err = runner.Run(Options{
		WorkingDirectory: root,
		Action:           SyncAction{Watch: true},
		Input:            os.Stdin,
		Output:           io.Discard,
		ErrorOutput:      io.Discard,
	})

	require.ErrorIs(t, err, context.Canceled)
	assert.True(t, syncapi.IsRateLimited(err))
	assert.Equal(t, 1, transport.requests, "no retry after the stop")
}

// rateLimitedClient answers every request with a 429 that asks for a short
// wait before a retry.
type rateLimitedClient struct {
	requests int
}

func (client *rateLimitedClient) MakeRequest(string, string, string, string, url.Values, []byte, bool) ([]byte, error) {
	client.requests++
	return nil, lderrors.NewError(`{"code":"rate_limited","message":"You've exceeded the API rate limit.","statusCode":429,"retryAfter":"1"}`)
}

func (*rateLimitedClient) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

type noopResourceClient struct{}

var _ resources.Client = noopResourceClient{}

func (noopResourceClient) MakeRequest(string, string, string, string, url.Values, []byte, bool) ([]byte, error) {
	return nil, nil
}

func (noopResourceClient) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

type emptyAttachmentClient struct{}

func (emptyAttachmentClient) MakeRequest(string, string, string, string, url.Values, []byte, bool) ([]byte, error) {
	return []byte(`{"items":[],"totalCount":0}`), nil
}

func (emptyAttachmentClient) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

type toolSearchClient struct {
	requests int
}

func (client *toolSearchClient) MakeRequest(_ string, _ string, path string, _ string, _ url.Values, _ []byte, _ bool) ([]byte, error) {
	client.requests++
	if strings.HasSuffix(path, "/ai-tools") {
		return []byte(`{
			"items":[{"key":"search","description":"old description","schema":{},"version":2}],
			"totalCount":1
		}`), nil
	}
	return []byte(`{"key":"search","description":"new description","schema":{},"version":3}`), nil
}

func (*toolSearchClient) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

func initGitRepository(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"remote", "add", "origin", "git@github.com:launchdarkly/example.git"},
	} {
		command := exec.Command("git", args...)
		command.Dir = root
		output, err := command.CombinedOutput()
		require.NoError(t, err, "%s", output)
	}
	return root
}

// An attach to a linked variation whose descriptor already lists its tools
// does not read the tools of the variation from LaunchDarkly. The descriptor
// list wins, so a tool that LaunchDarkly cannot serve does not stop the
// attach. A descriptor without the list reads them.
func TestAttachToLinkedVariationReadsLaunchDarklyToolsOnlyWithoutAList(t *testing.T) {
	root := t.TempDir()
	store := synclocal.NewStore(root)
	id := syncdomain.VariationID("project", "config", "default")
	descriptorPath, err := synclocal.ReferencePath(id)
	require.NoError(t, err)
	writeFile := func(name, content string) {
		path := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	writeFile("prompt.md", "Help\n")
	writeFile(".launchdarkly/project/tools/existing.json", `{"formatVersion":1,"key":"existing","schema":{"type":"object"}}`)
	writeFile(descriptorPath, "formatVersion: 1\nfile: prompt.md\nformat: markdown\nmap:\n  prompt: $\ntools:\n  - key: existing\n")
	transport := &linkedAttachAPI{t: t}
	client := syncapi.NewClient(transport, "token", "https://example.com")
	options := attachOptions{
		RepositoryRoot: root, ProjectKey: "project", VariationID: "config/default",
		Kind: syncdomain.AttachmentTool, Key: "search",
	}

	err = attachToVariation(store, client, options)

	require.NoError(t, err)
	assert.Zero(t, transport.existingReads, "the descriptor list wins, so the existing tool is not read")
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(descriptorPath)))
	require.NoError(t, err)
	assert.Contains(t, string(content), "tools:\n  - key: existing\n  - key: search\n")

	// Without the list, the attach needs the LaunchDarkly tools, and a tool
	// that LaunchDarkly cannot serve stops it.
	writeFile(descriptorPath, "formatVersion: 1\nfile: prompt.md\nformat: markdown\nmap:\n  prompt: $\n")
	require.NoError(t, os.Remove(filepath.Join(root, ".launchdarkly", "project", "tools", "existing.json")))
	require.NoError(t, os.Remove(filepath.Join(root, ".launchdarkly", "project", "tools", "search.json")))
	err = attachToVariation(store, client, options)
	require.ErrorContains(t, err, "existing")
	assert.Equal(t, 1, transport.existingReads)
}

// linkedAttachAPI serves the config of a linked variation that has the tool
// "existing", serves the tool "search", and fails each read of "existing".
type linkedAttachAPI struct {
	t             *testing.T
	existingReads int
}

func (api *linkedAttachAPI) MakeRequest(
	_ string,
	method string,
	path string,
	_ string,
	_ url.Values,
	_ []byte,
	_ bool,
) ([]byte, error) {
	switch {
	case method == http.MethodGet && strings.HasSuffix(path, "/ai-configs/config"):
		return json.Marshal(map[string]any{
			"key": "config", "name": "Config", "mode": "agent",
			"variations": []map[string]any{{
				"key": "default", "name": "Default", "instructions": "Help",
				"tools": []map[string]any{{"key": "existing", "version": 2}},
			}},
		})
	case method == http.MethodGet && strings.HasSuffix(path, "/ai-tools/search"):
		return json.Marshal(map[string]any{"key": "search", "schema": map[string]any{"type": "object"}, "version": 4})
	case method == http.MethodGet && strings.HasSuffix(path, "/ai-tools/existing"):
		api.existingReads++
		return nil, errors.New(`tool "existing" is not available`)
	default:
		api.t.Fatalf("unexpected request %s %s", method, path)
		return nil, nil
	}
}

func (*linkedAttachAPI) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}
