// Package prompt runs the "ldcli sync prompts" commands. A sync compares the
// local files and LaunchDarkly with the manifest, shows the plan, and applies
// it after the user agrees.
package prompt

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/launchdarkly/ldcli/internal/resources"
	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
	syncbootstrap "github.com/launchdarkly/ldcli/internal/sync/bootstrap"
	synccreate "github.com/launchdarkly/ldcli/internal/sync/create"
	syncdetach "github.com/launchdarkly/ldcli/internal/sync/detach"
	syncinteractive "github.com/launchdarkly/ldcli/internal/sync/interactive"
	synclink "github.com/launchdarkly/ldcli/internal/sync/link"
	synclocal "github.com/launchdarkly/ldcli/internal/sync/local"
	syncmanifest "github.com/launchdarkly/ldcli/internal/sync/manifest"
	syncsource "github.com/launchdarkly/ldcli/internal/sync/source"
)

// syncWorkspace is the Git repository that one command syncs.
type syncWorkspace struct {
	root  string
	local synclocal.Store
	// baselines keeps the sync.lock file and the remote manifest.
	baselines syncmanifest.Baselines
	// force pushes a resource that the repository owns even when
	// LaunchDarkly changed after the last sync of this working copy.
	force bool
}

// Runner runs the prompt sync commands. Tests replace its function fields.
type Runner struct {
	client resources.Client
	// source is the sync source of the repository that Run found. Every
	// request sends it, so LaunchDarkly knows which repository writes.
	source     string
	bootstrap  func(syncbootstrap.Options) error
	detach     func(syncdetach.Options) error
	watch      watchRunner
	isTerminal func(io.Reader, io.Writer) bool
}

// NewRunner creates a runner that calls LaunchDarkly through client.
func NewRunner(client resources.Client) Runner {
	return Runner{
		client:     client,
		bootstrap:  syncbootstrap.Run,
		detach:     syncdetach.Run,
		watch:      watchWorkspace,
		isTerminal: syncinteractive.StreamsAreTerminal,
	}
}

// Run finds the Git repository of the working directory and runs the action.
func (runner Runner) Run(options Options) error {
	if err := validateOptions(options); err != nil {
		return err
	}
	options = options.withDefaults()

	// Every path in a variation file or in the manifest is relative to the
	// repository root, so find the root first.
	resolved, err := syncsource.NewResolver().Resolve(options.WorkingDirectory)
	if err != nil {
		return err
	}
	runner.source = resolved.Source
	local := synclocal.NewStore(resolved.Root)
	workspace := syncWorkspace{
		root:      resolved.Root,
		local:     local,
		baselines: runner.baselines(options, local),
		force:     options.Force,
	}

	switch action := options.Action.(type) {
	case SyncAction:
		return runner.runSync(options, workspace, action)
	case AddAction:
		return runner.runAdd(options, workspace, action)
	case DetachAction:
		return runner.runDetach(options, workspace, action)
	case SourceLinkAction:
		return runner.runSourceLink(options, workspace, action)
	case ListAction:
		return runner.runList(options, workspace, action)
	case AttachAction:
		attached, err := runner.runAttach(options, workspace, action)
		if err != nil || !attached {
			return err
		}
	default:
		return fmt.Errorf("unsupported prompt sync action %T", action)
	}

	// Link and attach change only local files. One sync applies the change.
	return runner.runWorkspaceSync(options, workspace, nil)
}

func (runner Runner) runSourceLink(options Options, workspace syncWorkspace, action SourceLinkAction) error {
	if action.ID == (syncdomain.ResourceID{}) {
		// The flags left out a part of the target, so ask for it, or name
		// every missing flag at once.
		id, canceled, err := runner.linkTarget(options, runner.api(options), action)
		if err != nil || canceled {
			return err
		}
		action.ID = id
		options.Action = action
	}
	prepared, err := synclink.Prepare(synclink.Options{
		Store:            workspace.local,
		RepositoryRoot:   workspace.root,
		WorkingDirectory: options.WorkingDirectory,
		ID:               action.ID,
		File:             action.File,
		Select:           action.Select,
		Map:              action.Map,
	})
	if err != nil {
		return err
	}
	intent := linkIntent{upsert: action.Upsert, mode: action.Mode}
	if action.ModelConfigKey != "" {
		// The create uses the latest version of the model config, as an add
		// does. The read happens before the plan, so the plan shows it.
		client := runner.api(options)
		modelConfig, err := client.ModelConfig(action.ID.ProjectKey, action.ModelConfigKey)
		// LaunchDarkly refuses a key with a space, such as a model name from
		// the UI, with invalid_request. Treat it as a key that is not found.
		if syncapi.IsNotFound(err) || syncapi.ResponseCode(err) == "invalid_request" {
			// The list names the keys for a model name, which users often give.
			// A failed list leaves the keys out, but the problem still shows.
			modelConfigs, _ := client.ModelConfigs(action.ID.ProjectKey)
			return synccreate.ModelConfigNotFound(action.ID.ProjectKey, action.ModelConfigKey, modelConfigs)
		}
		if err != nil {
			return err
		}
		intent.modelConfig = &modelConfig
	}
	return runner.runWorkspaceSyncWithSource(options, workspace, nil, &prepared, intent)
}

// nothingToSync tells the user how to start a sync of every kind.
const nothingToSync = "Nothing to sync in this repository. " +
	"To start, run ldcli sync prompts add, ldcli sync tools add, or ldcli sync skills add."

// errNothingToSync is the error of a sync of every kind in a repository
// without sync files. A sync of one kind starts its add instead.
var errNothingToSync = errors.New(nothingToSync)

// runSync syncs once, or watches the workspace. A workspace without any sync
// files starts with an add of the scope's kind in the filter project, so that
// the user can choose the first resources.
func (runner Runner) runSync(options Options, workspace syncWorkspace, action SyncAction) error {
	exists, err := workspace.local.Exists()
	if err != nil {
		return err
	}
	synced, err := workspace.syncedResources()
	if err != nil {
		return err
	}
	if !exists && len(synced) == 0 {
		if options.Scope == syncdomain.ScopeAll {
			return errNothingToSync
		}
		if err := runner.runAdd(options, workspace, AddAction{Filter: action.Filter, DryRun: action.DryRun}); err != nil {
			return err
		}
		if !action.Watch {
			return nil
		}
		if exists, err = workspace.local.Exists(); err != nil || !exists {
			return err
		}
	}

	if !action.Watch {
		return runner.runWorkspaceSync(options, workspace, nil)
	}
	ctx, stop := signal.NotifyContext(options.Context, os.Interrupt, syscall.SIGTERM)
	defer stop()
	options.Context = ctx
	// The baseline store was built before the signal context existed. Build
	// it again, so that a retry wait of a manifest read or write ends when
	// the user stops the watch.
	workspace.baselines = runner.baselines(options, workspace.local)
	return runner.watch(ctx, workspace.root, watchDebounce, func(watcher *sourceWatcher) error {
		return runner.runWorkspaceSync(options, workspace, watcher)
	}, options.ErrorOutput)
}

func (runner Runner) runAdd(options Options, workspace syncWorkspace, action AddAction) error {
	if action.Create != nil {
		return runner.runCreate(options, workspace, action)
	}
	exists, err := workspace.local.Exists()
	if err != nil {
		return err
	}
	return runner.bootstrap(runner.bootstrapOptions(options, workspace, !exists, action))
}

func (runner Runner) runDetach(options Options, workspace syncWorkspace, action DetachAction) error {
	synced, err := workspace.syncedResources()
	if err != nil {
		return err
	}
	return runner.detach(syncdetach.Options{
		RepositoryRoot: workspace.root,
		Store:          workspace.local,
		Baselines:      workspace.baselines,
		ProjectKeys:    projectKeys(synced, syncdomain.Filter{}),
		Input:          options.Input,
		Output:         options.Output,
		Kind:           options.Scope.KeyKind(),
		Filter:         action.Filter,
		Selections:     selections(action.Resources, action.Filter, options.Scope.KeyKind()),
		NoInput:        options.NoInput,
		Archive:        action.Archive,
		Archiver:       runner.api(options),
		Yes:            options.Yes,
		Context:        options.Context,
	})
}

// runAttach adds the attachment to a local variation. It reports false when
// the user cancels.
func (runner Runner) runAttach(options Options, workspace syncWorkspace, action AttachAction) (bool, error) {
	exists, err := workspace.local.Exists()
	if err != nil {
		return false, err
	}
	if !exists {
		return false, errors.New("attach a tool or skill after synchronizing at least one variation")
	}

	attach := attachOptions{
		RepositoryRoot: workspace.root,
		ProjectKey:     action.ProjectKey,
		Kind:           action.Kind,
		Key:            action.Key,
		// The attach forms write to the output stream, so check that stream.
		Interactive: !options.NoInput && runner.isTerminal(options.Input, options.Output),
		Input:       options.Input,
		Output:      options.Output,
	}
	if action.Target != nil {
		attach.ProjectKey, attach.VariationID = action.Target.ProjectKey, action.Target.LookupKey
	}
	err = attachToVariation(workspace.local, runner.api(options), attach)
	if errors.Is(err, errAttachmentCanceled) {
		return false, nil
	}
	return err == nil, err
}

func (runner Runner) bootstrapOptions(options Options, workspace syncWorkspace, initial bool, action AddAction) syncbootstrap.Options {
	api := runner.api(options)
	kind := options.Scope.KeyKind()
	return syncbootstrap.Options{
		Kind:        kind,
		Catalog:     api,
		Attachments: api,
		Store:       workspace.local,
		Baselines:   workspace.baselines,
		Input:       options.Input,
		Output:      options.Output,
		Initial:     initial,
		DryRun:      action.DryRun,
		ProjectKey:  action.Filter.Project,
		ConfigKey:   action.Filter.ConfigKey,
		Selections:  selections(action.Resources, action.Filter, kind),
		NoInput:     options.NoInput,
		Diff:        options.Diff,
	}
}

// baselines returns the baseline store of a workspace. Its API client
// carries the context of the options, so that a retry wait of a manifest
// read or write ends when the command stops.
func (runner Runner) baselines(options Options, local synclocal.Store) syncmanifest.Baselines {
	return syncmanifest.NewBaselineStore(syncmanifest.NewStore(runner.api(options), runner.source), local)
}

// api returns the LaunchDarkly client for the command. The client stops a
// retry wait when the context of the command ends.
func (runner Runner) api(options Options) syncapi.Client {
	return syncapi.NewClient(runner.client, options.AccessToken, options.BaseURI).
		WithSource(runner.source).
		WithContext(options.Context)
}

// interactive reports whether the command can ask the user for input.
func (runner Runner) interactive(options Options) bool {
	return !options.NoInput && runner.isTerminal(options.Input, options.ErrorOutput)
}
