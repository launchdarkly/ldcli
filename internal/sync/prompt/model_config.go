package prompt

import (
	"fmt"
	"maps"
	"reflect"
	"slices"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
	synccreate "github.com/launchdarkly/ldcli/internal/sync/create"
)

type modelConfigGetter func(projectKey, modelConfigKey string) (syncapi.ModelConfig, error)

// modelConfigVersionsGetter returns every version of one model config.
type modelConfigVersionsGetter func(projectKey, modelConfigKey string) ([]syncapi.ModelConfig, error)

// modelConfigsLister returns the model configs of a project.
type modelConfigsLister func(projectKey string) ([]syncapi.ModelConfig, error)

// canonicalizeLocalVariationModels returns a copy of the local variations in
// the form that LaunchDarkly stores. A variation that names a model config
// without a version uses the latest version, and its local model settings
// replace the settings of that model config. The input does not change.
//
// server is what LaunchDarkly holds for each variation. A local modelName
// that LaunchDarkly already holds for the variation is not checked. Any other
// modelName must name the model config: its key, or the id of the version
// that the variation uses. A variation that pins an older version reads the
// versions of its model config, only when its modelName needs the check.
func canonicalizeLocalVariationModels(
	localFiles []syncdomain.SyncedResource,
	getModelConfig modelConfigGetter,
	getModelConfigVersions modelConfigVersionsGetter,
	listModelConfigs modelConfigsLister,
	server map[ResourceID]ServerResource,
) ([]syncdomain.SyncedResource, error) {
	type modelConfigID struct{ projectKey, key string }
	modelConfigs := make(map[modelConfigID]syncapi.ModelConfig)
	modelConfigVersions := make(map[modelConfigID][]syncapi.ModelConfig)
	canonical := slices.Clone(localFiles)

	for index := range canonical {
		variation := &canonical[index].Variation
		if variation.ModelConfigKey == "" {
			if emptyModelNameRefused(*variation, server[canonical[index].ID()], "", 0) {
				return nil, emptyModelNameProblem(canonical[index].ID())
			}
			continue
		}

		resourceID := canonical[index].ID()
		pinned := variation.ModelConfigVersion
		modelName, named := variation.Model["modelName"].(string)
		// LaunchDarkly already holds this pin, and the name if the file sets
		// one. The file is in sync, so a model config that LaunchDarkly no
		// longer serves does not stop the plan.
		if pinned != 0 && serverPins(server[resourceID], variation.ModelConfigKey, pinned) &&
			(!named || serverHoldsModelName(server[resourceID], variation.ModelConfigKey, pinned, 0, modelName)) {
			continue
		}

		id := modelConfigID{projectKey: canonical[index].ProjectKey, key: variation.ModelConfigKey}
		modelConfig, ok := modelConfigs[id]
		if !ok {
			var err error
			if modelConfig, err = getModelConfig(id.projectKey, id.key); err != nil {
				return nil, modelConfigLookupError(id.projectKey, id.key, resourceID, err, listModelConfigs)
			}
			modelConfigs[id] = modelConfig
		}
		// LaunchDarkly numbers versions from 1 and does not skip a number.
		if pinned < 0 || (pinned != 0 && modelConfig.Version > 0 && pinned > modelConfig.Version) {
			return nil, noModelConfigVersionProblem(variation.ModelConfigKey, pinned, modelConfig.Version, resourceID)
		}

		if emptyModelNameRefused(*variation, server[resourceID], modelConfig.ID, modelConfig.Version) {
			return nil, emptyModelNameProblem(resourceID)
		}
		if modelName != "" && modelName != variation.ModelConfigKey &&
			!serverHoldsModelName(server[resourceID], variation.ModelConfigKey, pinned, modelConfig.Version, modelName) {
			// The version the variation uses names its model.
			used := modelConfig
			if pinned != 0 && modelConfig.Version > 0 && pinned != modelConfig.Version {
				versions, ok := modelConfigVersions[id]
				if !ok {
					var err error
					if versions, err = getModelConfigVersions(id.projectKey, id.key); err != nil {
						return nil, modelConfigVersionsLookupError(id.projectKey, id.key, resourceID, err)
					}
					modelConfigVersions[id] = versions
				}
				at := slices.IndexFunc(versions, func(version syncapi.ModelConfig) bool { return version.Version == pinned })
				if at < 0 {
					return nil, noModelConfigVersionProblem(variation.ModelConfigKey, pinned, modelConfig.Version, resourceID)
				}
				used = versions[at]
			}
			if modelName != used.ID {
				return nil, syncdomain.NewProblem(
					syncdomain.ErrorInvalidReference,
					fmt.Sprintf("model %q does not match model config %q, whose model is %q", modelName, variation.ModelConfigKey, used.ID),
					"Use that name, or remove modelName.",
				).WithResource(resourceID)
			}
		}
		if pinned != 0 || modelConfig.Version == 0 {
			continue
		}

		model := modelConfig.VariationModel()
		maps.Copy(model, variation.Model)
		variation.ModelConfigVersion = modelConfig.Version
		variation.Model = model
	}
	return canonical, nil
}

// modelConfigLookupError refuses a variation whose model config LaunchDarkly
// does not have, with the problem that link and add give: the keys for the
// value, then the command that lists them. LaunchDarkly refuses a key with a
// space, such as a model name from the UI, with invalid_request and not a 404.
// It returns any other error unchanged.
func modelConfigLookupError(
	projectKey, modelConfigKey string, resource ResourceID, err error, listModelConfigs modelConfigsLister,
) error {
	if !syncapi.IsNotFound(err) && syncapi.ResponseCode(err) != "invalid_request" {
		return err
	}
	// A failed list leaves the keys out, but the problem still shows.
	var modelConfigs []syncapi.ModelConfig
	if listModelConfigs != nil {
		modelConfigs, _ = listModelConfigs(projectKey)
	}
	return synccreate.ModelConfigKeyNotFound(
		projectKey, modelConfigKey, "modelConfigKey in the prompt file", modelConfigs,
	).WithResource(resource)
}

// modelConfigVersionsLookupError refuses a variation if LaunchDarkly finds its
// model config but not the versions of that model config. It returns any other
// error unchanged.
func modelConfigVersionsLookupError(projectKey, modelConfigKey string, resource ResourceID, err error) error {
	if !syncapi.IsNotFound(err) {
		return err
	}
	return syncdomain.WrapProblem(syncdomain.NewProblem(
		syncdomain.ErrorInvalidReference,
		fmt.Sprintf("LaunchDarkly did not return the versions of model config %q in project %q", modelConfigKey, projectKey),
		"Run the command again. If the error continues, examine the model config in LaunchDarkly.",
	), err).WithResource(resource)
}

// noModelConfigVersionProblem refuses a variation that pins a version that
// its model config does not have.
func noModelConfigVersionProblem(modelConfigKey string, pinned, latest int, resource ResourceID) error {
	return syncdomain.NewProblem(
		syncdomain.ErrorInvalidReference,
		fmt.Sprintf("model config %q has no version %d", modelConfigKey, pinned),
		fmt.Sprintf("Its latest version is %d. Pin that version, or remove modelConfigVersion.", latest),
	).WithResource(resource)
}

// serverHoldsModelName reports whether LaunchDarkly already holds modelName
// for the variation under the same model config. Some LaunchDarkly UI paths
// store a name that is not the model config's id, and an unchanged name is not
// refused. A name held under another model config is checked, because the file
// switched model configs and kept the old name. Each version names its own
// model, so LaunchDarkly must hold the name under the version that the file
// uses. If the file pins a version, LaunchDarkly must pin the same version.
// If the file pins no version, it uses latest, the latest version, and
// LaunchDarkly must pin latest or no version.
func serverHoldsModelName(server ServerResource, modelConfigKey string, pinned, latest int, modelName string) bool {
	if server.Variation == nil || server.Variation.ModelConfigKey != modelConfigKey {
		return false
	}
	if pinned != 0 && !serverPins(server, modelConfigKey, pinned) {
		return false
	}
	if pinned == 0 && server.Variation.ModelConfigVersion != 0 && server.Variation.ModelConfigVersion != latest {
		return false
	}
	held, _ := server.Variation.Model["modelName"].(string)
	return held == modelName
}

// serverPins reports whether LaunchDarkly holds the variation under the model
// config modelConfigKey at version pinned.
func serverPins(server ServerResource, modelConfigKey string, pinned int) bool {
	return server.Variation != nil && server.Variation.ModelConfigKey == modelConfigKey &&
		server.Variation.ModelConfigVersion == pinned
}

// variationForLocalFile converts a LaunchDarkly variation to the form of the
// local file. If the local file names a model config without a version, the
// result keeps that form. It removes each model value that the model config
// supplies and that the local file does not set. A new server value stays as
// a local override.
//
// localFile is the variation as the file stores it. canonicalLocal is the same
// variation after canonicalizeLocalVariationModels. Both are nil when the
// variation has no local file.
func variationForLocalFile(server syncdomain.Variation, localFile, canonicalLocal *syncdomain.Variation) syncdomain.Variation {
	if localFile == nil || canonicalLocal == nil {
		return server
	}
	if localFile.ModelConfigKey == "" || localFile.ModelConfigVersion != 0 {
		return server
	}
	// A server variation that names a different model config, or a different
	// version, is an explicit change. Keep it as LaunchDarkly stores it.
	if server.ModelConfigKey != canonicalLocal.ModelConfigKey ||
		server.ModelConfigVersion != canonicalLocal.ModelConfigVersion {
		return server
	}

	server.ModelConfigVersion = 0
	server.Model = maps.Clone(server.Model)
	for key, value := range server.Model {
		_, setInFile := localFile.Model[key]
		inherited, fromModelConfig := canonicalLocal.Model[key]
		if !setInFile && fromModelConfig && reflect.DeepEqual(value, inherited) {
			delete(server.Model, key)
		}
	}
	if len(server.Model) == 0 {
		server.Model = nil
	}
	return server
}

// emptyModelNameRefused reports whether the file sets modelName to an empty
// string that names no model. A name LaunchDarkly already holds for the
// variation under the same model config is in sync and is not refused, and
// neither is the empty id of a model config that has none. latest is the
// latest version of the model config.
func emptyModelNameRefused(variation syncdomain.Variation, server ServerResource, modelConfigID string, latest int) bool {
	name, set := variation.Model["modelName"]
	if !set || name != "" || (variation.ModelConfigKey != "" && modelConfigID == "") {
		return false
	}
	return !serverHoldsModelName(server, variation.ModelConfigKey, variation.ModelConfigVersion, latest, "")
}

func emptyModelNameProblem(id ResourceID) error {
	return syncdomain.NewProblem(
		syncdomain.ErrorInvalidSource,
		"model.modelName is empty",
		"Set it to the model config's name, or remove modelName.",
	).WithResource(id)
}
