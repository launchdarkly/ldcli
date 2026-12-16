package prompt

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/huh"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
	synccreate "github.com/launchdarkly/ldcli/internal/sync/create"
	syncinteractive "github.com/launchdarkly/ldcli/internal/sync/interactive"
)

// linkCatalog finds the project, the config, and the resource of a link.
type linkCatalog interface {
	synccreate.Catalog
	syncinteractive.AttachmentSearcher
}

// linkTarget returns the resource that a link names. The target flags give
// the project, the config, and the key, and a question asks for each one
// that they do not give. Without questions, the error names every missing
// flag at once. The bool result is true when the user cancels.
func (runner Runner) linkTarget(options Options, client syncapi.Client, action SourceLinkAction) (ResourceID, bool, error) {
	kind := action.kind()
	missing := missingLinkFlags(kind, action.Target)
	if len(missing) == 0 {
		return linkID(kind, action.Target), false, nil
	}
	questions := runner.createQuestions(options, client)
	if !questions.Allowed {
		if options.NoInput {
			return ResourceID{}, false, fmt.Errorf("%s are required with --no-input", joinFlags(missing))
		}
		return ResourceID{}, false, fmt.Errorf(
			"interactive link target selection requires a terminal; use %s with --no-input", joinFlags(missing),
		)
	}
	return askLinkTarget(kind, action.Target, action.Upsert, client, questions)
}

// missingLinkFlags names the target flags that a link of kind still needs.
func missingLinkFlags(kind syncdomain.Kind, target syncdomain.Filter) []string {
	var missing []string
	if target.Project == "" {
		missing = append(missing, "--project")
	}
	if kind == syncdomain.KindVariation && target.ConfigKey == "" {
		missing = append(missing, "--config-key")
	}
	if len(target.Keys) == 0 {
		missing = append(missing, "--key")
	}
	return missing
}

// linkID returns the resource of a complete target.
func linkID(kind syncdomain.Kind, target syncdomain.Filter) ResourceID {
	if kind == syncdomain.KindVariation {
		return syncdomain.VariationID(target.Project, target.ConfigKey, target.Keys[0])
	}
	return ResourceID{Kind: kind, ProjectKey: target.Project, LookupKey: target.Keys[0]}
}

// askLinkTarget asks for the parts of the target that the flags do not give.
// With upsert, the key question takes a new key. Without it, the question
// lists the resources that LaunchDarkly has.
func askLinkTarget(
	kind syncdomain.Kind,
	target syncdomain.Filter,
	upsert bool,
	catalog linkCatalog,
	questions synccreate.Questions,
) (ResourceID, bool, error) {
	if kind != syncdomain.KindVariation {
		return askAttachmentTarget(kind, target, upsert, catalog, questions)
	}

	projectKey, configKey := target.Project, target.ConfigKey
	var config syncapi.Config
	if configKey == "" {
		project, chosen, canceled, err := synccreate.SelectConfig(questions, catalog, projectKey, nil)
		if err != nil || canceled {
			return ResourceID{}, canceled, err
		}
		projectKey, configKey, config = project.Key, chosen.Key, chosen
	}
	if len(target.Keys) == 1 {
		return syncdomain.VariationID(projectKey, configKey, target.Keys[0]), false, nil
	}
	if upsert {
		key, canceled, err := askKey(kind, questions)
		if err != nil || canceled {
			return ResourceID{}, canceled, err
		}
		return syncdomain.VariationID(projectKey, configKey, key), false, nil
	}
	if config.Key == "" {
		var err error
		if config, err = catalog.Config(projectKey, configKey); err != nil {
			return ResourceID{}, false, err
		}
	}
	if len(config.Variations) == 0 {
		return ResourceID{}, false, fmt.Errorf(
			"config %q in project %q has no variations. Pass --upsert to create one from the file.", configKey, projectKey,
		)
	}
	choices := make([]syncinteractive.Choice[string], 0, len(config.Variations))
	for _, variation := range config.Variations {
		choices = append(choices, syncinteractive.Choice[string]{
			Title: variation.Name, Description: "Key: " + variation.Key, Value: variation.Key,
		})
	}
	key, canceled, err := syncinteractive.Select(questions.Input, questions.Output, "Choose the variation to link", choices)
	if err != nil || canceled {
		return ResourceID{}, canceled, err
	}
	return syncdomain.VariationID(projectKey, configKey, key), false, nil
}

// askAttachmentTarget asks for the project and the tool or skill of a link.
func askAttachmentTarget(
	kind syncdomain.Kind,
	target syncdomain.Filter,
	upsert bool,
	catalog linkCatalog,
	questions synccreate.Questions,
) (ResourceID, bool, error) {
	projectKey := target.Project
	if projectKey == "" {
		project, canceled, err := syncinteractive.SelectProject(questions.Input, questions.Output, catalog)
		if err != nil || canceled {
			return ResourceID{}, canceled, err
		}
		projectKey = project.Key
	}
	id := ResourceID{Kind: kind, ProjectKey: projectKey}
	switch {
	case len(target.Keys) == 1:
		id.LookupKey = target.Keys[0]
	case upsert:
		key, canceled, err := askKey(kind, questions)
		if err != nil || canceled {
			return ResourceID{}, canceled, err
		}
		id.LookupKey = key
	default:
		attachment, canceled, err := syncinteractive.SelectAttachment(
			questions.Input, questions.Output, catalog, projectKey, syncdomain.AttachmentKind(kind),
		)
		if err != nil || canceled {
			return ResourceID{}, canceled, err
		}
		id.LookupKey = attachment.ID(projectKey).LookupKey
	}
	return id, false, nil
}

// askKey asks for the key of a resource that the link creates.
func askKey(kind syncdomain.Kind, questions synccreate.Questions) (string, bool, error) {
	var key string
	title := strings.ToUpper(string(kind[:1])) + string(kind[1:]) + " key"
	field := huh.NewInput().Title(title).Value(&key).Validate(func(value string) error {
		if err := syncdomain.ValidateKey(value); err != nil {
			return fmt.Errorf("%s key %w", kind, err)
		}
		return nil
	})
	canceled, err := syncinteractive.RunForm(questions.Input, questions.Output, field)
	if err != nil || canceled {
		return "", canceled, err
	}
	return key, false, nil
}

// joinFlags lists flags in a sentence: "--project, --config-key, and --key".
func joinFlags(flags []string) string {
	last := len(flags) - 1
	switch {
	case last < 0:
		return ""
	case last == 0:
		return flags[0]
	case last == 1:
		return flags[0] + " and " + flags[1]
	default:
		return strings.Join(flags[:last], ", ") + ", and " + flags[last]
	}
}
