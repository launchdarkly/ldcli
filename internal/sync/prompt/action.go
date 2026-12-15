package prompt

import (
	"context"
	"errors"
	"fmt"
	"io"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncadapter "github.com/launchdarkly/ldcli/internal/sync/adapter"
	synccreate "github.com/launchdarkly/ldcli/internal/sync/create"
)

// CommandAction is one sync operation. scope is the scope of the command.
type CommandAction interface {
	validate(scope syncdomain.Scope) error
}

// SyncAction reconciles the workspace once, or each time a watched file
// changes. Filter limits the sync to the resources that it names.
type SyncAction struct {
	Watch  bool
	DryRun bool
	Filter syncdomain.Filter
}

// AddAction writes selected LaunchDarkly resources of the kind of the scope
// as local files. The resources come from positional selectors or from the
// target flags in Filter, which also skip the project and config questions.
type AddAction struct {
	Resources []syncdomain.ResourceID
	Filter    syncdomain.Filter
	DryRun    bool
	// Create is the content of one tool or skill that add creates when
	// LaunchDarkly does not have it. A nil Create adds only resources that
	// LaunchDarkly has.
	Create *synccreate.Input
}

// AttachAction adds a tool or a skill to a local variation, and then syncs.
// ProjectKey skips the project question.
type AttachAction struct {
	Kind       syncdomain.AttachmentKind
	Key        string
	ProjectKey string
	Target     *syncdomain.ResourceID
}

// DetachAction stops syncing selected local resources. With Archive, it
// also archives the variations in LaunchDarkly. The resources come from
// positional selectors or from the target flags in Filter.
type DetachAction struct {
	Resources []syncdomain.ResourceID
	Filter    syncdomain.Filter
	Archive   bool
}

// SourceLinkAction creates a .ref.yaml descriptor and then syncs its resource.
type SourceLinkAction struct {
	// Kind is the kind of resource that the link names.
	Kind syncdomain.Kind
	// Target holds the target flags. When they name the resource in full, ID
	// is set too. Otherwise the runner asks for the missing parts.
	Target syncdomain.Filter
	ID     syncdomain.ResourceID
	File   string
	Select string
	Map    map[string]string
	// Upsert creates the resource in LaunchDarkly when it does not exist,
	// and the config of a variation when LaunchDarkly has none.
	Upsert bool
	// ModelConfigKey is the model config of a variation that Upsert
	// creates. The create uses its latest version.
	ModelConfigKey string
	// Mode is the mode of a config that Upsert creates. Without it, the
	// source decides: messages make a completion config, text an agent one.
	Mode syncdomain.VariationMode
	// DryRun shows the descriptor and the plan and writes nothing.
	DryRun bool
}

// ListAction lists the values of a source file that a link of Kind can
// select, with the link command of each one. It calls LaunchDarkly for
// nothing.
type ListAction struct {
	Kind syncdomain.Kind
	File string
}

// kind returns the kind of resource that the link names.
func (action SourceLinkAction) kind() syncdomain.Kind {
	if action.ID.Kind != "" {
		return action.ID.Kind
	}
	return action.Kind
}

func (action SyncAction) validate(scope syncdomain.Scope) error {
	if action.Watch && action.DryRun {
		return errors.New("watch does not support --dry-run")
	}
	return action.Filter.Validate(scope.KeyKind())
}

func (action AddAction) validate(scope syncdomain.Scope) error {
	kind := scope.KeyKind()
	if err := validateSelections(action.Resources, action.Filter, kind); err != nil {
		return err
	}
	if action.Create == nil {
		return nil
	}
	if len(action.Resources) != 0 {
		return errors.New("a variation that add creates comes from --project, --config-key, and --key, " +
			"not from project-key/config-key/variation-key arguments")
	}
	if len(action.Filter.Keys) > 1 {
		return fmt.Errorf("add creates one %s at a time. Pass at most one --key.", kind)
	}
	return action.Create.Check(kind)
}

func (action DetachAction) validate(scope syncdomain.Scope) error {
	return validateSelections(action.Resources, action.Filter, scope.KeyKind())
}

func (action AttachAction) validate(syncdomain.Scope) error {
	if !action.Kind.Valid() {
		return errors.New("attachment kind must be tool or skill")
	}
	if action.Target != nil && action.Target.Kind != syncdomain.KindVariation {
		return errors.New("attachment target must be a variation")
	}
	return validateProjectFlag(action.ProjectKey, action.Target)
}

func (action ListAction) validate(scope syncdomain.Scope) error {
	switch {
	case !scope.Includes(action.Kind):
		return fmt.Errorf("%s cannot list %ss", scope, action.Kind)
	case action.File == "":
		return errors.New("--file is required")
	}
	return nil
}

func (action SourceLinkAction) validate(scope syncdomain.Scope) error {
	kind := action.kind()
	switch {
	case !scope.Includes(kind):
		return fmt.Errorf("%s cannot link a %s", scope, kind)
	case action.File == "":
		return errors.New("--file is required")
	}
	if action.ID == (syncdomain.ResourceID{}) {
		// The runner asks for the parts of the target that the flags leave
		// out, so only the flags that are set get checked here.
		if err := action.Target.Validate(kind); err != nil {
			return err
		}
	} else {
		switch {
		case syncdomain.ValidateKey(action.ID.ProjectKey) != nil:
			return fmt.Errorf("invalid project key %q", action.ID.ProjectKey)
		case syncdomain.ValidateKey(action.ID.LookupKey) != nil && kind != syncdomain.KindVariation:
			return fmt.Errorf("invalid resource key %q", action.ID.LookupKey)
		}
		if kind == syncdomain.KindVariation {
			if _, _, err := action.ID.VariationKeys(); err != nil {
				return err
			}
		}
	}
	switch {
	case action.ModelConfigKey != "" && kind != syncdomain.KindVariation:
		return errors.New("--model-config-key applies to a prompt variation")
	case action.Mode != "" && kind != syncdomain.KindVariation:
		return errors.New("--mode applies to a prompt variation")
	case action.Mode != "" && !action.Mode.Valid():
		return fmt.Errorf("--mode must be agent or completion, not %q", action.Mode)
	case (action.ModelConfigKey != "" || action.Mode != "") && !action.Upsert:
		return errors.New("--model-config-key and --mode need --upsert")
	case action.ModelConfigKey != "" && syncdomain.ValidateKey(action.ModelConfigKey) != nil:
		return fmt.Errorf("invalid --model-config-key %q", action.ModelConfigKey)
	}
	id := action.ID
	if id == (syncdomain.ResourceID{}) {
		id = syncdomain.ResourceID{Kind: kind}
	}
	_, err := syncadapter.NormalizeReference(id, syncdomain.Reference{
		File: action.File, Select: action.Select, Map: action.Map,
	})
	if problem, ok := syncdomain.ProblemFrom(err); ok && problem.Code == syncdomain.ErrorSelectRequired {
		// Link reads the file and names its paths in this problem.
		return nil
	}
	return err
}

// validateSelections rejects positional selectors outside the prompts scope,
// and resources that come both from positional selectors and from target
// flags. kind is the kind that --key names.
func validateSelections(selectors []syncdomain.ResourceID, filter syncdomain.Filter, kind syncdomain.Kind) error {
	if err := filter.Validate(kind); err != nil {
		return err
	}
	switch {
	case len(selectors) == 0:
		return nil
	case kind != syncdomain.KindVariation:
		return fmt.Errorf("only variations have positional selectors. Pass %ss as --project and --key.", kindNoun(kind))
	case !filter.IsZero():
		return errors.New("pass variations as --project, --config-key, and --key, " +
			"or as project-key/config-key/variation-key arguments, not both")
	}
	return nil
}

// validateProjectFlag rejects an unsafe --project, or one that names another
// project than --to.
func validateProjectFlag(projectKey string, target *syncdomain.ResourceID) error {
	if err := (syncdomain.Filter{Project: projectKey}).Validate(syncdomain.KindVariation); err != nil {
		return err
	}
	if projectKey != "" && target != nil && target.ProjectKey != projectKey {
		return fmt.Errorf("--to %q names project %q, but --project is %q", target.String(), target.ProjectKey, projectKey)
	}
	return nil
}

// selections returns the resources that positional selectors or --key name.
// kind is the kind that --key names.
func selections(selectors []syncdomain.ResourceID, filter syncdomain.Filter, kind syncdomain.Kind) []syncdomain.ResourceID {
	if len(selectors) != 0 {
		return selectors
	}
	return filter.IDs(kind)
}

// Options are the command input and the streams of one prompt sync command.
type Options struct {
	WorkingDirectory string
	AccessToken      string
	BaseURI          string
	OutputKind       string
	// Scope is the resource kinds that the command syncs, adds, or detaches.
	// The empty scope is prompt variations.
	Scope syncdomain.Scope
	// Action is the operation to run. A nil action is a SyncAction.
	Action         CommandAction
	ConflictPolicy ConflictPolicy
	// Force pushes a resource that the repository owns even when
	// LaunchDarkly changed after the last sync of this working copy. Without
	// it, sync reports a conflict for that resource and writes nothing.
	Force bool
	// Yes applies the plan without a confirmation prompt.
	Yes bool
	// NoInput makes each prompt for missing input an error.
	NoInput bool
	// Diff shows the full diff of each planned change, and the content of
	// each file that add creates.
	Diff        bool
	Context     context.Context
	Input       io.Reader
	Output      io.Writer
	ErrorOutput io.Writer
}

// validateOptions rejects an action whose flags conflict.
func validateOptions(options Options) error {
	if options.Action == nil {
		return nil
	}
	return options.Action.validate(options.Scope)
}

// withDefaults returns the options with a context and an action.
func (options Options) withDefaults() Options {
	if options.Context == nil {
		options.Context = context.Background()
	}
	if options.Action == nil {
		options.Action = SyncAction{}
	}
	return options
}

// dryRun reports whether the action previews changes without writing them.
func (options Options) dryRun() bool {
	switch action := options.Action.(type) {
	case SyncAction:
		return action.DryRun
	case AddAction:
		return action.DryRun
	case SourceLinkAction:
		return action.DryRun
	default:
		return false
	}
}

// watching reports whether the action is a watch.
func (options Options) watching() bool {
	action, ok := options.Action.(SyncAction)
	return ok && action.Watch
}

// syncAction returns the sync that the command runs. After an attach or a
// link, it is a sync of every resource.
func (options Options) syncAction() SyncAction {
	switch action := options.Action.(type) {
	case SyncAction:
		return action
	case SourceLinkAction:
		configKey := ""
		keys := []string{action.ID.LookupKey}
		if action.ID.Kind == syncdomain.KindVariation {
			configKey, keys[0], _ = action.ID.VariationKeys()
		}
		return SyncAction{Filter: syncdomain.Filter{
			Project: action.ID.ProjectKey, ConfigKey: configKey, Keys: keys,
		}}
	default:
		return SyncAction{}
	}
}
