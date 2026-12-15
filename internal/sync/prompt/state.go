package prompt

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
	syncbootstrap "github.com/launchdarkly/ldcli/internal/sync/bootstrap"
	synclocal "github.com/launchdarkly/ldcli/internal/sync/local"
	syncmanifest "github.com/launchdarkly/ldcli/internal/sync/manifest"
)

// workspaceState is everything that one plan depends on. The plan compares
// canonical local variations. localFiles keeps each variation as its file
// stores it, so that a local write keeps the form of the file.
type workspaceState struct {
	projectKeys []string
	baseline    syncmanifest.Baseline
	plan        Plan
	localFiles  map[ResourceID]syncdomain.SyncedResource
}

// loadState reads the baseline, the local files, and LaunchDarkly, and builds
// the plan of the resources in the scope that the filter keeps.
func (workspace syncWorkspace) loadState(
	client syncapi.Client,
	scope syncdomain.Scope,
	filter syncdomain.Filter,
) (workspaceState, error) {
	return workspace.loadStateWithSource(client, scope, filter, nil)
}

// sourceLink is the resource that a link command rebinds. Before the
// descriptor is written, proposal is the compiled resource of the new
// descriptor. A stale baseline of the resource does not block the plan,
// because the user reviews the new mapping in the same command.
type sourceLink struct {
	id       ResourceID
	proposal *synclocal.SourceDefinition
	intent   linkIntent
}

// linkIntent is what a link asks for beyond the descriptor: the creation of
// a resource that LaunchDarkly does not have, with the model config and the
// mode of a new variation. The descriptor records none of it, so the intent
// applies to the compiled resource of the link on every load of a link run.
type linkIntent struct {
	upsert      bool
	modelConfig *syncapi.ModelConfig
	mode        syncdomain.VariationMode
}

// apply gives the compiled resource of the link the upsert and the model
// config of the intent.
func (intent linkIntent) apply(id ResourceID, variations []syncdomain.SyncedResource) {
	for index := range variations {
		if variations[index].ID() != id {
			continue
		}
		variations[index].Upsert = variations[index].Upsert || intent.upsert
		if intent.modelConfig != nil {
			variations[index].Variation.ModelConfigKey = intent.modelConfig.Key
			variations[index].Variation.ModelConfigVersion = intent.modelConfig.Version
			variations[index].Variation.Model = intent.modelConfig.VariationModel()
		}
	}
}

func (workspace syncWorkspace) loadStateWithSource(
	client syncapi.Client,
	scope syncdomain.Scope,
	filter syncdomain.Filter,
	link *sourceLink,
) (workspaceState, error) {
	synced, err := workspace.syncedResources()
	if err != nil {
		return workspaceState{}, err
	}
	if link != nil {
		synced = append(synced, link.id)
	}
	if err := checkFilter(scope, filter, synced); err != nil {
		return workspaceState{}, err
	}
	projectKeys := projectKeys(synced, filter)
	// The lock is the common ancestor in a three-way comparison of the local
	// files and LaunchDarkly.
	baseline, err := workspace.baselines.Load(projectKeys)
	if err != nil {
		return workspaceState{}, err
	}
	plan, localFiles, err := loadWorkspacePlan(workspace.root, baseline, client, scope, filter, link, workspace.force)
	if err != nil {
		return workspaceState{}, err
	}
	return workspaceState{projectKeys: projectKeys, baseline: baseline, plan: plan, localFiles: localFiles}, nil
}

// loadWorkspacePlan plans the variations, tools, and skills of the scope. It
// drops each resource that the filter does not keep before it reads
// LaunchDarkly. It also returns the local variations as their files store them.
// With force, a resource that the repository owns pushes even when
// LaunchDarkly changed after the last sync of this working copy.
func loadWorkspacePlan(
	repositoryRoot string,
	baseline syncmanifest.Baseline,
	client syncapi.Client,
	scope syncdomain.Scope,
	filter syncdomain.Filter,
	link *sourceLink,
	force bool,
) (Plan, map[ResourceID]syncdomain.SyncedResource, error) {
	var proposal *synclocal.SourceDefinition
	if link != nil {
		proposal = link.proposal
	}
	// A link replaces the descriptor of its resource, so the current
	// descriptor is not compiled: a relink is the recovery for a mapping
	// that no longer compiles.
	var exclude func(ResourceID) bool
	if proposal != nil && proposal.Variation != nil {
		id := proposal.Variation.ID()
		exclude = func(other ResourceID) bool { return other == id }
	}
	variations, err := compileWorkspace(repositoryRoot, exclude)
	if err != nil {
		return Plan{}, nil, err
	}
	if proposal != nil && proposal.Variation != nil {
		variations = append(variations, *proposal.Variation)
	}
	if link != nil {
		link.intent.apply(link.id, variations)
	}
	// A tool that a variation uses can also have a row of its own. The cache
	// reads it from LaunchDarkly once.
	attachments := newAttachmentCache(client)

	plan := Plan{Scope: scope}
	var localFiles map[ResourceID]syncdomain.SyncedResource
	if scope.Includes(syncdomain.KindVariation) {
		var rows Plan
		if rows, localFiles, err = planVariationRows(baseline, client, attachments, filter, variations, link); err != nil {
			return Plan{}, nil, err
		}
		plan.Resources = rows.Resources
	}
	if scope.Includes(syncdomain.KindTool) || scope.Includes(syncdomain.KindSkill) {
		include := func(id ResourceID) bool { return scope.Includes(id.Kind) && filter.Includes(id) }
		rows, err := planAttachmentRows(repositoryRoot, baseline.Lock, attachments, include, proposal, link)
		if err != nil {
			return Plan{}, nil, err
		}
		plan.Resources = append(plan.Resources, rows...)
	}
	// A relink restores the action of its row, the LaunchDarkly sync
	// settings turn pulls into pushes and back, and the baseline checks turn
	// a pull over a changed tool into a conflict, before anything looks at
	// the actions: the rows for the tools and skills that a push or a
	// conflict can publish, and the publication checks, all see the final
	// side. The stale check runs first, because a row that another working
	// copy synced keeps its pull or its conflict under code ownership.
	markSyncedElsewhere(plan.Resources, baseline)
	if link != nil {
		allowRelink(plan.Resources, link.id)
	}
	if err := applySourceDirections(client, plan.Resources, force); err != nil {
		return Plan{}, nil, err
	}
	if err := checkAttachmentBaselines(repositoryRoot, plan.Resources, baseline.Lock); err != nil {
		return Plan{}, nil, err
	}
	// The hold runs after the attachment check, so that a conflict over a
	// shared tool or skill stays a choice of sides.
	holdNewerPushes(plan.Resources, force)
	referenced, err := planReferencedAttachments(repositoryRoot, client, baseline, attachments, plan.Resources, proposal, force)
	if err != nil {
		return Plan{}, nil, err
	}
	plan.Resources = append(plan.Resources, referenced...)
	slices.SortFunc(plan.Resources, func(left, right PlannedResource) int {
		return syncdomain.CompareResourceIDs(left.ID, right.ID)
	})

	checkAttachmentDeletes(plan.Resources, variations)
	checkSourcePublications(repositoryRoot, plan.Resources, localFiles)
	for index := range plan.Resources {
		resource := &plan.Resources[index]
		if resource.ID.Kind != syncdomain.KindVariation {
			resource.usedBy = usersOf(variations, resource.ID)
		}
	}
	if scope.Includes(syncdomain.KindVariation) && !scope.Includes(syncdomain.KindTool) {
		if plan.standalone, err = countStandalone(repositoryRoot, variations, plan.Resources, filter.Project); err != nil {
			return Plan{}, nil, err
		}
	}
	return plan, localFiles, nil
}

// markSyncedElsewhere flags each row whose resource another working copy
// synced after this working copy wrote its lock.
func markSyncedElsewhere(resources []PlannedResource, baseline syncmanifest.Baseline) {
	for index := range resources {
		resources[index].SyncedElsewhere = baseline.Stale(resources[index].ID)
	}
}

// checkSourcePublications checks each pull into a local file before the
// review, and keeps the text of the files that the pull writes. localFiles
// has each local variation as its file stores it, or is nil when the plan
// has no variation rows.
func checkSourcePublications(
	repositoryRoot string, resources []PlannedResource, localFiles map[ResourceID]syncdomain.SyncedResource,
) {
	// A push merges onto the LaunchDarkly copy and cannot clear a field, so
	// the plan reports that before the review, as it does for a pull.
	for index := range resources {
		blockEmptyPrompt(&resources[index])
		if resources[index].Source == nil || !resources[index].Action.changesServer() {
			continue
		}
		if err := checkSourcePushClears(resources[index]); err != nil {
			if problem, ok := syncdomain.ProblemFrom(err); ok {
				setProblem(&resources[index], problem)
			}
		}
	}
	store := synclocal.NewStore(repositoryRoot)
	for _, indexes := range sourcePullGroups(repositoryRoot, resources) {
		// A conflict that LaunchDarkly wins becomes a pull, and the check
		// runs again on the resolved plan. Each row drops the previews of
		// the first pass, so that a row that fails now does not keep them.
		for _, index := range indexes {
			resources[index].Files = nil
		}
		replacements := make([]synclocal.SourceReplacement, 0, len(indexes))
		var groupErr error
		for _, index := range indexes {
			replacement, err := sourcePullReplacement(resources[index])
			if err != nil {
				groupErr = err
				break
			}
			replacements = append(replacements, replacement)
		}
		// The rows of a group edit one file together, so the check and the
		// preview run on them as one unit, as the apply writes them. A
		// preview of one row alone would see the edits of the other rows as
		// changes to an unrelated binding and refuse a valid group.
		var previews []synclocal.FilePreview
		if groupErr == nil {
			previews, groupErr = store.PreviewSources(replacements)
		}
		if groupErr != nil {
			for _, index := range indexes {
				failSourcePull(&resources[index], groupErr)
			}
			continue
		}
		// Each row keeps the text of the files that its own pull writes, so
		// that the review shows the file instead of the JSON of the fields. A
		// file that two rows edit together is on both rows.
		for _, index := range indexes {
			resources[index].Files = filesWrittenFor(resources[index].ID, previews)
		}
	}
	previewManagedPulls(store, resources, localFiles)
}

// filesWrittenFor returns the previews of the files that the pull of one
// resource writes, in the order of the previews.
func filesWrittenFor(id ResourceID, previews []synclocal.FilePreview) []synclocal.FilePreview {
	var files []synclocal.FilePreview
	for _, preview := range previews {
		if slices.Contains(preview.Resources, id) {
			files = append(files, preview)
		}
	}
	return files
}

// failSourcePull records the error of a pull into a source on its row. The
// row shows no file preview, because the pull writes no file.
func failSourcePull(resource *PlannedResource, err error) {
	resource.Files = nil
	if problem, ok := syncdomain.ProblemFrom(err); ok {
		setProblem(resource, problem)
		return
	}
	resource.Action, resource.Error = ActionError, err.Error()
}

// previewManagedPulls keeps the text of the managed file that each pull of a
// variation writes, so that the review shows the file instead of its JSON.
// The preview writes the variation in the form of the local file, as the
// apply does, so that a file that follows the latest model config keeps that
// form in the preview. The preview reads the repository only. If it fails,
// the row keeps its JSON diff, and the apply reports the error.
func previewManagedPulls(
	store synclocal.Store, resources []PlannedResource, localFiles map[ResourceID]syncdomain.SyncedResource,
) {
	for index := range resources {
		resource := &resources[index]
		if resource.Action != ActionUpdateLocal || resource.Source != nil ||
			resource.ID.Kind != syncdomain.KindVariation || resource.Server == nil {
			continue
		}
		configKey, _, err := resource.ID.VariationKeys()
		if err != nil {
			continue
		}
		var localFile *syncdomain.Variation
		if file, ok := localFiles[resource.ID]; ok {
			localFile = &file.Variation
		}
		// A second pass previews again, so the row keeps no preview of the
		// first pass if this one fails.
		resource.Files = nil
		files, err := store.PreviewVariations([]synclocal.VariationReplacement{{
			ProjectKey:      resource.ID.ProjectKey,
			ConfigKey:       configKey,
			CreateIfMissing: resource.Local == nil,
			Variation:       variationForLocalFile(*resource.Server, localFile, resource.Local),
		}})
		if err != nil {
			continue
		}
		resource.Files = files
	}
}

// allowRelink lifts a stale-binding block from the resource that a link
// command rebinds. The user reviews the new descriptor in that command.
func allowRelink(resources []PlannedResource, id ResourceID) {
	for index := range resources {
		resource := &resources[index]
		if resource.ID != id || resource.Source == nil || resource.Problem == nil {
			continue
		}
		if code := resource.Problem.Code; code == syncdomain.ErrorBindingStale || code == syncdomain.ErrorIndexedSelectionChanged {
			resource.Error, resource.Problem = "", nil
			resource.Action = chooseAction(resource.BaselineFingerprint != "", *resource)
			upgradeStalePins(resource)
		}
		return
	}
}

// applySourceDirections applies the LaunchDarkly sync settings to the rows.
// A variation that an explicit LaunchDarkly rule owns pulls, and any other
// variation may push: LaunchDarkly records code as its owner once the
// variation is in a synced manifest. A linked tool or skill follows its
// direction. With force, a resource that the repository owns and that
// another working copy synced pushes instead of pulling.
func applySourceDirections(client syncapi.Client, resources []PlannedResource, force bool) error {
	if err := applySettings(client, resources); err != nil {
		return err
	}
	if force {
		forcePushes(resources)
	}
	return nil
}

// applySettings applies the LaunchDarkly sync setting of each row.
func applySettings(client syncapi.Client, resources []PlannedResource) error {
	if err := applyVariationOwnership(client, resources); err != nil {
		return err
	}
	byProject := make(map[string][]ResourceID)
	for _, resource := range resources {
		if resource.Source != nil && resource.ID.Kind != syncdomain.KindVariation {
			byProject[resource.ID.ProjectKey] = append(byProject[resource.ID.ProjectKey], resource.ID)
		}
	}
	for projectKey, ids := range byProject {
		for start := 0; start < len(ids); start += 100 {
			end := min(start+100, len(ids))
			ownership, err := client.ResolveOwnership(projectKey, ids[start:end])
			if err != nil {
				return err
			}
			for index := range resources {
				resource := &resources[index]
				if resource.ID.ProjectKey != projectKey ||
					!slices.Contains(ids[start:end], resource.ID) {
					continue
				}
				owner, ok := ownership[resource.ID]
				if resource.Action == ActionCreateServer && !resource.hasServer() && (!ok || !owner.HasRule()) {
					// Nothing exists in LaunchDarkly yet for a setting to
					// govern, so a create needs none. The server_canonical
					// default of a resource without a rule is not one either:
					// the create puts the resource in the synced manifest,
					// which makes it code-owned.
					continue
				}
				if !ok {
					return syncdomain.NewProblem(
						syncdomain.ErrorSyncSettingUnavailable,
						"LaunchDarkly returned no sync setting",
						fmt.Sprintf(
							"LaunchDarkly does not provide a %s sync setting. Configure one when support is available, or run detach.",
							resource.ID.Kind,
						),
					).WithResource(resource.ID)
				}
				// A tool or skill without a rule may move either way, as a
				// variation may: the server_canonical default of the settings
				// API does not make its first link pull over the file.
				enforceOwnership(resource, owner)
			}
		}
	}
	return nil
}

// applyVariationOwnership reads the ownership of every variation row and
// applies it. Without the sync settings API, the rows keep their actions. A
// variation that the API answers without an entry for fails closed, before
// anything is written, unless it is a create of a variation LaunchDarkly does
// not have yet.
func applyVariationOwnership(client syncapi.Client, resources []PlannedResource) error {
	byProject := make(map[string][]ResourceID)
	for _, resource := range resources {
		if resource.ID.Kind == syncdomain.KindVariation {
			byProject[resource.ID.ProjectKey] = append(byProject[resource.ID.ProjectKey], resource.ID)
		}
	}
	for projectKey, ids := range byProject {
		ownership, err := client.ResolveOwnership(projectKey, ids)
		unavailable := syncapi.IsNotFound(err)
		if err != nil && !unavailable {
			return err
		}
		for index := range resources {
			resource := &resources[index]
			if resource.ID.Kind != syncdomain.KindVariation || resource.ID.ProjectKey != projectKey {
				continue
			}
			if unavailable {
				enforceDirection(resource, syncdomain.SyncDirectionBoth)
				continue
			}
			owner, ok := ownership[resource.ID]
			// A create with nothing in LaunchDarkly yet has no rule to read.
			if !ok && !(resource.Action == ActionCreateServer && !resource.hasServer()) {
				return syncdomain.NewProblem(
					syncdomain.ErrorSyncSettingUnavailable,
					"LaunchDarkly returned no sync setting",
					"Configure the resource sync setting in LaunchDarkly, then run sync again.",
				).WithResource(resource.ID)
			}
			enforceOwnership(resource, owner)
		}
	}
	return nil
}

// enforceOwnership applies the ownership of one variation. An explicit
// LaunchDarkly rule makes it server-canonical, and code_canonical makes it
// code-canonical, whether a rule or a synced manifest produced it. A
// variation without a rule may move either way: the server_canonical default
// of the settings API does not make it pull.
func enforceOwnership(resource *PlannedResource, ownership syncdomain.Ownership) {
	switch {
	case ownership.ManagedInLaunchDarkly():
		resource.managedInLaunchDarkly = resource.Action.changesServer() || resource.Action == ActionConflict
		enforceDirection(resource, syncdomain.SyncDirectionServerCanonical)
	case ownership.Direction == syncdomain.SyncDirectionCodeCanonical:
		enforceDirection(resource, syncdomain.SyncDirectionCodeCanonical)
	default:
		enforceDirection(resource, syncdomain.SyncDirectionBoth)
	}
}

func enforceDirection(resource *PlannedResource, direction syncdomain.SyncDirection) {
	resource.Direction = direction
	// A conflict over a shared tool or skill is about that attachment, not
	// about the direction of the variation, so the user resolves it.
	if resource.attachmentConflict && resource.Action == ActionConflict {
		return
	}
	if blockLinkedDelete(resource) {
		return
	}
	// LaunchDarkly deleted the linked resource and the source changed too.
	// A descriptor cannot create the resource, so the conflict does not
	// become a create under any setting. The recovery is detach.
	if resource.Source != nil && resource.Action == ActionConflict && !resource.hasServer() {
		setProblem(resource, linkedResourceDeleted(resource))
		return
	}
	switch direction {
	case syncdomain.SyncDirectionBoth:
		return
	case syncdomain.SyncDirectionCodeCanonical:
		switch resource.Action {
		case ActionUpdateLocal, ActionConflict:
			if resource.SyncedElsewhere && resource.hasLocal() && resource.hasServer() {
				// Another working copy synced the resource after this copy
				// wrote its lock, so LaunchDarkly holds that copy's change
				// and this copy's file is the older one. Code owns the
				// resource, but the newest code is in LaunchDarkly, so the
				// row pulls, or asks, instead of pushing the old file over it.
				// --force still pushes it.
				resource.staleUnderCode = true
				return
			}
			switch {
			case resource.hasLocal() && resource.hasServer() && launchDarklyChangedSinceSync(*resource):
				// LaunchDarkly has a newer version than the last sync of this
				// working copy, and no other working copy recorded it, for
				// example an edit in LaunchDarkly. The row pushes for now, so
				// that the attachment check sees the push, and then
				// holdNewerPushes keeps it a conflict until --force.
				resource.Action, resource.directionOverride, resource.pushOverNewer = ActionUpdateServer, true, true
			case resource.hasLocal() && resource.hasServer():
				resource.Action, resource.directionOverride = ActionUpdateServer, true
			case resource.Source != nil && !resource.hasServer():
				// LaunchDarkly deleted the linked resource, and the repository
				// still has its value, so the recovery is detach.
				setProblem(resource, linkedResourceDeleted(resource))
			case resource.Source == nil && !resource.hasLocal() && resource.ID.Kind == syncdomain.KindVariation:
				setProblem(resource, localFileMissing(resource.ID))
			default:
				resource.Action = ActionError
				resource.Error = "code-canonical resource has no repository value to publish"
			}
		}
	case syncdomain.SyncDirectionServerCanonical:
		switch resource.Action {
		case ActionUpdateServer, ActionConflict:
			switch {
			case resource.hasServer():
				resource.Action, resource.directionOverride = ActionUpdateLocal, true
			case resource.Source != nil:
				// LaunchDarkly deleted the linked resource, so the recovery is
				// detach, as it is under every other setting.
				setProblem(resource, linkedResourceDeleted(resource))
			default:
				resource.Action = ActionError
				resource.Error = "server-canonical resource does not exist in LaunchDarkly"
			}
		case ActionCreateServer:
			resource.Action = ActionError
			resource.Error = "server-canonical resource does not exist in LaunchDarkly"
		}
	}
}

// launchDarklyChangedSinceSync reports whether LaunchDarkly changed after the
// last sync of this working copy. Without a baseline, sync cannot tell, so
// the resource keeps the behavior of a first sync.
func launchDarklyChangedSinceSync(resource PlannedResource) bool {
	return resource.BaselineFingerprint != "" && resource.ServerFingerprint != resource.BaselineFingerprint
}

// launchDarklyNewer returns the problem of a resource that this repository
// owns and that LaunchDarkly changed after the last sync of this working copy.
func launchDarklyNewer(id ResourceID) *syncdomain.Problem {
	return syncdomain.NewProblem(
		syncdomain.ErrorLaunchDarklyNewer,
		"LaunchDarkly has a newer version of "+id.Label()+" than this working copy's last sync",
		"Pull the latest changes from Git and run sync again, or pass --force to overwrite it.",
	).WithResource(id)
}

// forcePushes turns the pull or the conflict of each row that the
// repository owns and that another working copy synced into a push, as
// --force asks. The push replaces the LaunchDarkly version.
func forcePushes(resources []PlannedResource) {
	for index := range resources {
		resource := &resources[index]
		if !resource.staleUnderCode ||
			(resource.Action != ActionUpdateLocal && resource.Action != ActionConflict) {
			continue
		}
		resource.Action, resource.directionOverride, resource.staleUnderCode = ActionUpdateServer, true, false
	}
}

// holdNewerPushes keeps each push over a newer LaunchDarkly version that
// enforceDirection found as a conflict that launchDarklyNewer reports. A row
// that the attachment check made a conflict keeps that conflict. With
// force, the push stays.
func holdNewerPushes(resources []PlannedResource, force bool) {
	for index := range resources {
		resource := &resources[index]
		if !resource.pushOverNewer {
			continue
		}
		resource.pushOverNewer = false
		if force || resource.Action != ActionUpdateServer {
			continue
		}
		resource.Action, resource.serverNewer, resource.directionOverride = ActionConflict, true, false
		resource.Problem = launchDarklyNewer(resource.ID)
		resource.Error = resource.Problem.Message
	}
}

// localFileMissing returns the problem of a variation that this repository
// owns and whose file is missing. Sync does not push a deletion, so the
// problem names the commands that restore the file or stop the sync.
func localFileMissing(id ResourceID) *syncdomain.Problem {
	configKey, variationKey, _ := id.VariationKeys()
	label := id.ProjectKey + "/" + configKey + "/" + variationKey
	return syncdomain.NewProblem(
		syncdomain.ErrorLocalFileMissing,
		"the file is missing, and this repository owns the variation",
		"To restore the file from LaunchDarkly, run ldcli sync prompts add "+label+". "+
			"To stop the sync of the variation, run ldcli sync prompts detach "+label+".",
	).WithResource(id)
}

// blockLinkedDelete turns the deletion of a linked resource into a problem
// that asks for detach, because a descriptor-backed resource has no managed
// file to delete and the source stays in the repository.
func blockLinkedDelete(resource *PlannedResource) bool {
	if resource.Source == nil || resource.Action != ActionDeleteLocal {
		return false
	}
	setProblem(resource, linkedResourceDeleted(resource))
	return true
}

// linkedResourceDeleted returns the problem of a linked resource that no
// longer exists in LaunchDarkly, which asks for detach.
func linkedResourceDeleted(resource *PlannedResource) *syncdomain.Problem {
	return syncdomain.NewProblem(
		syncdomain.ErrorResourceDeleted,
		"linked resource no longer exists in LaunchDarkly",
		"Run "+detachCommand(resource.ID)+".",
	).WithResource(resource.ID).WithFile(resource.Source.File, 0, 0)
}

func detachCommand(id ResourceID) string {
	if id.Kind == syncdomain.KindVariation {
		configKey, variationKey, _ := id.VariationKeys()
		return fmt.Sprintf(
			"ldcli sync prompts detach --project %s --config-key %s --key %s",
			id.ProjectKey, configKey, variationKey,
		)
	}
	return fmt.Sprintf(
		"ldcli sync %ss detach --project %s --key %s",
		id.Kind, id.ProjectKey, id.LookupKey,
	)
}

// usersOf returns the local variations that use a tool or a skill.
func usersOf(variations []syncdomain.SyncedResource, id ResourceID) []ResourceID {
	var users []ResourceID
	for _, variation := range variations {
		if uses(variation, id) {
			users = append(users, variation.ID())
		}
	}
	return users
}

// countStandalone counts the tool and skill files, by kind, in project (or in
// every project when it is empty), that no local variation uses, and that have
// no row in the plan. --config-key and --key select only variations, so they
// do not change the count. It reads only paths, so an invalid file does not
// stop the count.
func countStandalone(
	repositoryRoot string,
	variations []syncdomain.SyncedResource,
	planned []PlannedResource,
	project string,
) (map[syncdomain.Kind]int, error) {
	files, err := synclocal.SourceFiles(repositoryRoot)
	if err != nil {
		return nil, err
	}
	counts := make(map[syncdomain.Kind]int)
	for _, file := range files {
		id, ok := synclocal.ParseManagedPath(file)
		if !ok {
			id, ok = synclocal.ParseReferencePath(file)
		}
		standalone := ok && id.Kind != syncdomain.KindVariation && (project == "" || id.ProjectKey == project) &&
			len(usersOf(variations, id)) == 0 &&
			!slices.ContainsFunc(planned, func(resource PlannedResource) bool { return resource.ID == id })
		if standalone {
			counts[id.Kind]++
		}
	}
	return counts, nil
}

// planVariationRows reads the variations that the filter keeps from
// LaunchDarkly, and compares both sides with the lock.
func planVariationRows(
	baseline syncmanifest.Baseline,
	client syncapi.Client,
	attachments *attachmentCache,
	filter syncdomain.Filter,
	variations []syncdomain.SyncedResource,
	link *sourceLink,
) (Plan, map[ResourceID]syncdomain.SyncedResource, error) {
	localFiles := slices.DeleteFunc(slices.Clone(variations), func(resource syncdomain.SyncedResource) bool {
		return !filter.Includes(resource.ID())
	})
	tracked := syncmanifest.New()
	for _, resource := range baseline.Lock.Resources {
		if resource.ResourceKind == syncdomain.KindVariation && filter.Includes(resource.ID()) {
			tracked.Resources = append(tracked.Resources, resource)
		}
	}
	localFilesByID := make(map[ResourceID]syncdomain.SyncedResource, len(localFiles))
	ids := make(map[ResourceID]struct{}, len(localFiles)+len(tracked.Resources))
	for _, resource := range localFiles {
		localFilesByID[resource.ID()] = resource
		ids[resource.ID()] = struct{}{}
	}
	trackedIDs := make(map[ResourceID]struct{}, len(tracked.Resources))
	for _, resource := range tracked.Resources {
		ids[resource.ID()] = struct{}{}
		trackedIDs[resource.ID()] = struct{}{}
	}

	server := make(map[ResourceID]ServerResource, len(ids))
	for id := range ids {
		_, isTracked := trackedIDs[id]
		resource, err := readServerResource(client, attachments, id, isTracked)
		if err != nil {
			return Plan{}, nil, err
		}
		if resource.ConfigMissing {
			// A config that a create makes takes the mode that the link
			// asks for, else the mode that the local variation implies.
			resource.ConfigMode = newConfigMode(id, localFilesByID[id], link)
		}
		server[id] = resource
	}
	local, err := canonicalizeLocalVariationModels(localFiles, client.ModelConfig, client.ModelConfigVersions, client.ModelConfigs, server)
	if err != nil {
		return Plan{}, nil, err
	}
	plan := BuildPlan(tracked, local, server)
	return plan, localFilesByID, nil
}

// planAttachmentRows reads each tool and skill that include accepts and that
// has a local file or a lock entry, and compares both sides with the lock.
func planAttachmentRows(
	repositoryRoot string,
	lock syncmanifest.Manifest,
	attachments *attachmentCache,
	include func(ResourceID) bool,
	proposal *synclocal.SourceDefinition,
	link *sourceLink,
) ([]PlannedResource, error) {
	compiled := include
	if proposal != nil && proposal.Attachment != nil {
		// The link replaces the descriptor of its tool or skill, so the
		// current descriptor is not compiled.
		id := proposal.Attachment.ID()
		compiled = func(other ResourceID) bool { return other != id && include(other) }
	}
	local, err := synclocal.CompileAttachments(repositoryRoot, compiled)
	if err != nil {
		return nil, err
	}
	if proposal != nil && proposal.Attachment != nil && include(proposal.Attachment.ID()) {
		local = append(local, *proposal.Attachment)
	}
	// A link with --upsert creates the tool or skill that LaunchDarkly does
	// not have. The descriptor has no upsert, so the intent applies here.
	for index := range local {
		if link != nil && link.intent.upsert && local[index].ID() == link.id {
			local[index].Attachment.Upsert = true
		}
	}
	tracked := syncmanifest.New()
	for _, resource := range lock.Resources {
		if resource.ResourceKind != syncdomain.KindVariation && include(resource.ID()) {
			tracked.Resources = append(tracked.Resources, resource)
		}
	}

	ids := make([]ResourceID, 0, len(local)+len(tracked.Resources))
	for _, attachment := range local {
		ids = append(ids, attachment.ID())
	}
	for _, resource := range tracked.Resources {
		ids = append(ids, resource.ID())
	}
	server := make(map[ResourceID]*syncdomain.Attachment, len(ids))
	for _, id := range ids {
		if server[id], err = attachments.read(id); err != nil {
			return nil, err
		}
	}
	return planAttachments(tracked, local, server), nil
}

// planReferencedAttachments plans a row for each tool and skill that a
// variation row writes to a side that does not use it yet, when the tool or
// skill exists on both sides with different content. Without the row, the
// variation row would write its own copy over the other side. The row decides
// the content, and executePlan applies it before the variation rows.
// checkAttachmentBaselines covers the tools and skills that both sides use.
//
// A row that its sync setting or a check blocks also stays, so that the
// variation row does not recreate a linked tool that LaunchDarkly deleted,
// create a server-canonical one, or publish a linked tool whose mapped field
// is read-only.
//
// A conflicted variation writes the side that the user chooses, so each side
// of it counts. A row that only conflicts need records them in conflictUses,
// and applyConflictResolutions keeps it only for the chosen side.
func planReferencedAttachments(
	repositoryRoot string,
	client syncapi.Client,
	baseline syncmanifest.Baseline,
	attachments *attachmentCache,
	resources []PlannedResource,
	proposal *synclocal.SourceDefinition,
	force bool,
) ([]PlannedResource, error) {
	linked, err := linkedAttachments(repositoryRoot, resources)
	if err != nil {
		return nil, err
	}
	written := make(map[ResourceID]bool)
	conflictUses := make(map[ResourceID][]conflictUse)
	for _, resource := range resources {
		if resource.ID.Kind == syncdomain.KindVariation && resource.Source != nil &&
			(resource.Source.Tools != nil || resource.Source.Skills != nil) {
			for _, variation := range []*syncdomain.Variation{resource.Local, resource.Server} {
				if variation == nil {
					continue
				}
				for _, attachment := range variation.Attachments {
					written[attachment.ID(resource.ID.ProjectKey)] = true
				}
			}
		}
		for _, id := range newReferences(resource) {
			written[id] = true
		}
		// A variation push publishes each tool and skill whose content
		// differs between the sides, and a variation pull writes them. A
		// linked one lives in a repository source that the variation write
		// does not touch, and follows its own sync setting, so it needs a
		// row that applySourceDirections can enforce and that executePlan
		// applies before the variation. A conflict can become a push or a
		// pull when the user chooses a side.
		if resource.ID.Kind == syncdomain.KindVariation &&
			(resource.Action.changesServer() || resource.Action.changesLocal() || resource.Action == ActionConflict) {
			for _, id := range resource.changedAttachments {
				if linked[id] {
					written[id] = true
				}
			}
		}
		if resource.ID.Kind == syncdomain.KindVariation && resource.Action == ActionConflict {
			for _, id := range newAttachments(resource.ID.ProjectKey, resource.Local, resource.Server) {
				conflictUses[id] = append(conflictUses[id], conflictUse{variation: resource.ID, local: true})
			}
			for _, id := range newAttachments(resource.ID.ProjectKey, resource.Server, resource.Local) {
				conflictUses[id] = append(conflictUses[id], conflictUse{variation: resource.ID})
			}
		}
	}
	referenced := func(id ResourceID) bool {
		return (written[id] || len(conflictUses[id]) != 0) &&
			!slices.ContainsFunc(resources, func(resource PlannedResource) bool { return resource.ID == id })
	}

	rows, err := planAttachmentRows(repositoryRoot, baseline.Lock, attachments, referenced, proposal, nil)
	if err != nil {
		return nil, err
	}
	// The sync settings decide the side of each row before the unchanged
	// rows go, so that a row that a setting blocks stays.
	markSyncedElsewhere(rows, baseline)
	if err := applySourceDirections(client, rows, force); err != nil {
		return nil, err
	}
	holdNewerPushes(rows, force)
	rows = slices.DeleteFunc(rows, func(row PlannedResource) bool {
		// A problem of a check, or an error that the sync setting of a linked
		// row gives, blocks the plan, so the row stays.
		blocked := row.Problem != nil || row.Source != nil && row.Action == ActionError
		return !blocked && (!row.hasLocal() || !row.hasServer() || row.LocalFingerprint == row.ServerFingerprint)
	})
	for index := range rows {
		if !written[rows[index].ID] {
			rows[index].conflictUses = conflictUses[rows[index].ID]
		}
	}
	return rows, nil
}

// linkedAttachments reports which of the tools and skills that the variation
// rows change are descriptor-backed in the repository.
func linkedAttachments(repositoryRoot string, resources []PlannedResource) (map[ResourceID]bool, error) {
	changed := make(map[ResourceID]bool)
	for _, resource := range resources {
		if resource.ID.Kind == syncdomain.KindVariation &&
			(resource.Action.changesServer() || resource.Action.changesLocal() || resource.Action == ActionConflict) {
			for _, id := range resource.changedAttachments {
				changed[id] = true
			}
		}
	}
	linked := make(map[ResourceID]bool)
	if len(changed) == 0 {
		return linked, nil
	}
	local, err := synclocal.CompileAttachments(repositoryRoot, func(id ResourceID) bool { return changed[id] })
	if err != nil && !errors.Is(err, synclocal.ErrNoDirectory) {
		return nil, err
	}
	for _, attachment := range local {
		if attachment.Source != nil {
			linked[attachment.ID()] = true
		}
	}
	return linked, nil
}

// newReferences returns each tool and skill that a push or a pull writes to a
// side that does not use it yet.
func newReferences(resource PlannedResource) []ResourceID {
	source, target := resource.writtenSides()
	return newAttachments(resource.ID.ProjectKey, source, target)
}

// newAttachments returns each tool and skill that source uses and target does
// not.
func newAttachments(projectKey string, source, target *syncdomain.Variation) []ResourceID {
	if source == nil {
		return nil
	}
	var ids []ResourceID
	for _, attachment := range source.Attachments {
		if target == nil || !hasAttachment(*target, attachment) {
			ids = append(ids, attachment.ID(projectKey))
		}
	}
	return ids
}

// hasAttachment reports whether a variation uses the tool or skill of attachment.
func hasAttachment(variation syncdomain.Variation, attachment syncdomain.Attachment) bool {
	_, ok := variation.Attachment(attachment.Kind, attachment.Key())
	return ok
}

// checkAttachmentBaselines makes sure that a variation row does not move a
// tool or a skill past a change on the other side. sync.lock records the
// state of each tool and skill on its own. A row becomes a conflict when the
// side that it overwrites changed since that state, or when the attachment has
// no state and both sides have different content. A linked tool or skill is
// not checked, because the variation row never writes its repository source.
func checkAttachmentBaselines(repositoryRoot string, resources []PlannedResource, lock syncmanifest.Manifest) error {
	baselines := make(map[ResourceID]string, len(lock.Resources))
	for _, resource := range lock.Resources {
		baselines[resource.ID()] = resource.Fingerprint
	}
	checked := make(map[ResourceID]bool)
	for _, resource := range resources {
		if source, target := resource.writtenSides(); source != nil && target != nil {
			for _, id := range resource.changedAttachments {
				checked[id] = true
			}
		}
	}
	if len(checked) == 0 {
		return nil
	}
	local, err := synclocal.CompileAttachments(repositoryRoot, func(id ResourceID) bool { return checked[id] })
	if err != nil && !errors.Is(err, synclocal.ErrNoDirectory) {
		return err
	}
	sources := make(map[ResourceID]*syncdomain.Reference, len(local))
	for _, attachment := range local {
		sources[attachment.ID()] = attachment.Source
	}

	for index := range resources {
		resource := &resources[index]
		source, target := resource.writtenSides()
		if source == nil || target == nil {
			continue
		}
		for _, id := range resource.changedAttachments {
			// A linked tool or skill lives in a repository source that the
			// variation write does not touch. It gets a row of its own, which
			// executePlan applies before the variation, and a push merges its
			// mapped fields onto the latest LaunchDarkly copy, so the
			// variation row does not move it past a change.
			if sources[id] != nil {
				continue
			}
			kind := syncdomain.AttachmentKind(id.Kind)
			overwritten, ok := target.Attachment(kind, id.LookupKey)
			if !ok {
				continue
			}
			// Without a baseline, sync cannot tell which side changed, so two
			// different versions conflict. A new attachment on one side does not.
			_, unsynced := source.Attachment(kind, id.LookupKey)
			if baseline, tracked := baselines[id]; tracked {
				fingerprint, err := syncdomain.SyncedAttachment{
					ProjectKey: id.ProjectKey, Attachment: overwritten, Source: sources[id],
				}.Fingerprint()
				unsynced = err != nil || fingerprint != baseline
			}
			if unsynced {
				resource.Action, resource.attachmentConflict = ActionConflict, true
				break
			}
		}
	}
	return nil
}

// checkAttachmentDeletes keeps a tool or a skill that LaunchDarkly deleted
// while a local variation still uses it. The deletion becomes an error, unless
// the variation row stops using it. A conflict can stop using it if
// LaunchDarkly wins, so checkResolvedAttachmentDeletes checks the choice.
func checkAttachmentDeletes(resources []PlannedResource, variations []syncdomain.SyncedResource) {
	variationRows := make(map[ResourceID]PlannedResource)
	for _, resource := range resources {
		if resource.ID.Kind == syncdomain.KindVariation {
			variationRows[resource.ID] = resource
		}
	}

	for index := range resources {
		resource := &resources[index]
		if resource.ID.Kind == syncdomain.KindVariation || resource.Action != ActionDeleteLocal {
			continue
		}
		for _, variation := range variations {
			if !uses(variation, resource.ID) {
				continue
			}
			row, planned := variationRows[variation.ID()]
			if planned && dropsReference(row, resource.ID) {
				continue
			}
			fix := "Run ldcli sync all to pull the variation first."
			if planned {
				fix = "Remove it from the variation first."
			}
			resource.Action = ActionError
			resource.Error = fmt.Sprintf("%s was deleted in LaunchDarkly, but %s still uses it. %s",
				resource.ID.Label(), variation.ID().Label(), fix)
			break
		}
	}
}

// checkResolvedAttachmentDeletes checks the deletions again after the conflict
// choices. A variation whose local version wins still uses its tools and
// skills. The plan has a row for each variation that a conflict choice
// changes, so the check needs no other variations.
func checkResolvedAttachmentDeletes(resources []PlannedResource) {
	var variations []syncdomain.SyncedResource
	for _, resource := range resources {
		if resource.ID.Kind == syncdomain.KindVariation && resource.Local != nil {
			variations = append(variations, syncdomain.SyncedResource{
				Kind: resource.ID.Kind, ProjectKey: resource.ID.ProjectKey, LookupKey: resource.ID.LookupKey, Variation: *resource.Local,
			})
		}
	}
	checkAttachmentDeletes(resources, variations)
}

// dropsReference reports whether a variation row stops using a tool or a
// skill. A deletion does, and so does a pull of a version without the
// reference. A conflict does if LaunchDarkly wins, and the conflict blocks
// the plan until the user chooses.
func dropsReference(row PlannedResource, id ResourceID) bool {
	switch row.Action {
	case ActionDeleteLocal:
		return true
	case ActionUpdateLocal, ActionConflict:
		return !references(row.Server, id)
	default:
		return false
	}
}

// uses reports whether a local variation uses a tool or a skill.
func uses(variation syncdomain.SyncedResource, id ResourceID) bool {
	_, ok := variation.Variation.Attachment(syncdomain.AttachmentKind(id.Kind), id.LookupKey)
	return ok && variation.ProjectKey == id.ProjectKey
}

// references reports whether a server variation references a tool or a skill.
func references(variation *syncdomain.Variation, id ResourceID) bool {
	return variation != nil && slices.ContainsFunc(variation.Refs(syncdomain.AttachmentKind(id.Kind)), func(ref syncdomain.AttachmentRef) bool {
		return ref.Key == id.LookupKey
	})
}

// newConfigMode returns the mode of a config that a create makes: the mode
// that the link asks for, else the mode of the local variation, which a
// source implies and a managed file states. Without a local variation the
// mode does not matter, because nothing is created.
func newConfigMode(id ResourceID, local syncdomain.SyncedResource, link *sourceLink) syncdomain.VariationMode {
	if link != nil && link.id == id && link.intent.mode != "" {
		return link.intent.mode
	}
	if local.Variation.Mode.Valid() {
		return local.Variation.Mode
	}
	return syncdomain.VariationModeAgent
}

// readServerResource reads one variation from LaunchDarkly with the content
// of its tools and skills. A 404 of the config is an error for a tracked
// variation, because the config was there at the last sync, and a wrong
// --project gives the same answer. Reading it as a deleted variation would
// delete the local file. For an untracked variation the row reports the
// missing config, so that a create can make it and one such variation does
// not stop the plan of every other.
func readServerResource(client syncapi.Client, attachments *attachmentCache, id syncdomain.ResourceID, tracked bool) (ServerResource, error) {
	configKey, variationKey, err := id.VariationKeys()
	if err != nil {
		return ServerResource{}, err
	}
	state, err := client.ReadVariation(id.ProjectKey, configKey, variationKey)
	if syncapi.IsNotFound(err) && !tracked {
		return ServerResource{ConfigMissing: true}, nil
	}
	if err != nil {
		return ServerResource{}, err
	}

	resource := ServerResource{ConfigMode: state.ConfigMode}
	if state.Exists {
		if err := attachments.hydrate(id.ProjectKey, &state.Variation); err != nil {
			return ServerResource{}, err
		}
		resource.Variation = &state.Variation
	}
	return resource, nil
}

// syncedResources returns the identity of each resource that has a local sync
// file or an entry in the sync.lock file. It reads only local files, so that a
// filter that names a resource that is not synced fails before any
// LaunchDarkly read.
func (workspace syncWorkspace) syncedResources() ([]ResourceID, error) {
	files, err := synclocal.SourceFiles(workspace.root)
	if err != nil {
		return nil, err
	}
	lock, err := syncmanifest.ReadLock(workspace.local)
	if err != nil {
		return nil, err
	}

	var synced []ResourceID
	for _, resource := range lock.Resources {
		synced = append(synced, resource.ID())
	}
	for _, file := range files {
		id, ok := synclocal.ParseManagedPath(file)
		if !ok {
			id, ok = synclocal.ParseReferencePath(file)
		}
		if ok {
			synced = append(synced, id)
		}
	}
	return synced, nil
}

// projectKeys returns each project of a synced resource that the filter keeps.
// A project whose files are all missing is still in the lock, so sync can
// restore its files.
func projectKeys(synced []ResourceID, filter syncdomain.Filter) []string {
	var keys []string
	for _, id := range synced {
		if filter.Includes(id) {
			keys = append(keys, id.ProjectKey)
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// checkFilter returns an error when the filter names a project, a config, or
// a resource of the scope that has no local file and no sync.lock entry, so
// that a typo never gives an empty plan that looks like success.
func checkFilter(scope syncdomain.Scope, filter syncdomain.Filter, synced []ResourceID) error {
	if filter.IsZero() {
		return nil
	}
	synced = slices.DeleteFunc(slices.Clone(synced), func(id ResourceID) bool { return !scope.Includes(id.Kind) })
	if !slices.ContainsFunc(synced, func(id ResourceID) bool { return id.ProjectKey == filter.Project }) {
		var commands []string
		for _, kind := range []syncdomain.Kind{syncdomain.KindVariation, syncdomain.KindTool, syncdomain.KindSkill} {
			if scope.Includes(kind) {
				commands = append(commands, fmt.Sprintf("ldcli sync %ss add --project %s", kindNoun(kind), filter.Project))
			}
		}
		return fmt.Errorf("project %q has no synced resources in this repository. To start, run %s.",
			filter.Project, strings.Join(commands, " or "))
	}
	for _, id := range filter.IDs(scope.KeyKind()) {
		if !slices.Contains(synced, id) {
			return fmt.Errorf("%s is not synced in this repository. To start syncing it, run %s.", id.Label(), syncbootstrap.AddCommand(id))
		}
	}
	if !slices.ContainsFunc(synced, filter.Includes) {
		return fmt.Errorf("config %q in project %q has no synced variations in this repository. "+
			"To start, run ldcli sync prompts add --project %s --config-key %s.",
			filter.ConfigKey, filter.Project, filter.Project, filter.ConfigKey)
	}
	return nil
}

// compileWorkspace reads the local variations. A workspace without a managed
// directory has no variations.
func compileWorkspace(repositoryRoot string, exclude func(ResourceID) bool) ([]syncdomain.SyncedResource, error) {
	resources, err := synclocal.CompileWorkspaceExcept(repositoryRoot, exclude)
	if errors.Is(err, synclocal.ErrNoDirectory) {
		return nil, nil
	}
	return resources, err
}

// attachmentCache reads each tool and skill from LaunchDarkly once while it
// builds a plan, because many variations can share one attachment, and a tool
// or a skill can also have a row of its own.
type attachmentCache struct {
	client  syncapi.Client
	results map[syncdomain.ResourceID]attachmentRead
}

type attachmentRead struct {
	attachment syncdomain.Attachment
	err        error
}

func newAttachmentCache(client syncapi.Client) *attachmentCache {
	return &attachmentCache{client: client, results: make(map[syncdomain.ResourceID]attachmentRead)}
}

// get reads the latest version of an attachment. It keeps each result and
// each 404.
func (cache *attachmentCache) get(id ResourceID) (syncdomain.Attachment, error) {
	if result, ok := cache.results[id]; ok {
		return result.attachment, result.err
	}
	attachment, err := cache.client.ReadAttachment(id.ProjectKey, syncdomain.AttachmentKind(id.Kind), id.LookupKey)
	if err == nil || syncapi.IsNotFound(err) {
		cache.results[id] = attachmentRead{attachment: attachment, err: err}
	}
	return attachment, err
}

// read returns the latest version of an attachment, or nil when LaunchDarkly
// does not have it.
func (cache *attachmentCache) read(id ResourceID) (*syncdomain.Attachment, error) {
	attachment, err := cache.get(id)
	switch {
	case syncapi.IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, err
	default:
		return &attachment, nil
	}
}

// hydrate reads every attachment that a server variation references. A
// missing attachment is an error.
func (cache *attachmentCache) hydrate(projectKey string, variation *syncdomain.Variation) error {
	return variation.HydrateAttachments(func(kind syncdomain.AttachmentKind, key string) (syncdomain.Attachment, error) {
		return cache.get(syncdomain.ResourceID{Kind: syncdomain.Kind(kind), ProjectKey: projectKey, LookupKey: key})
	})
}

// samePlanState reports whether each reviewed decision still has the same input.
func samePlanState(reviewed, current Plan) bool {
	return slices.EqualFunc(reviewed.Resources, current.Resources, samePlannedResourceState)
}

// samePlannedResourceState compares every input that can change the action of
// a reviewed resource. The diff and the decoded variations derive from them.
func samePlannedResourceState(reviewed, current PlannedResource) bool {
	return reviewed.ID == current.ID &&
		reviewed.Action == current.Action &&
		reviewed.BaselineFingerprint == current.BaselineFingerprint &&
		reviewed.LocalFingerprint == current.LocalFingerprint &&
		reviewed.ServerFingerprint == current.ServerFingerprint &&
		reviewed.ServerMode == current.ServerMode &&
		reviewed.Direction == current.Direction &&
		reviewed.Upsert == current.Upsert &&
		reviewed.ServerHasStaleAttachmentPins == current.ServerHasStaleAttachmentPins &&
		sameSourceReference(reviewed.Source, current.Source) &&
		slices.Equal(reviewed.IndexedSelections, current.IndexedSelections) &&
		sameAttachmentPins(reviewed.Server, current.Server)
}

func sameSourceReference(left, right *syncdomain.Reference) bool {
	if left == nil || right == nil {
		return left == right
	}
	return left.File == right.File && left.Format == right.Format && left.Select == right.Select &&
		maps.Equal(left.Map, right.Map) &&
		sameOptionalRefs(left.Tools, right.Tools) &&
		sameOptionalRefs(left.Skills, right.Skills)
}

func sameOptionalRefs(left, right *[]syncdomain.AttachmentRef) bool {
	if left == nil || right == nil {
		return left == right
	}
	return slices.Equal(*left, *right)
}

// sameAttachmentPins compares the exact versions that LaunchDarkly pins. The
// fingerprints do not include versions.
func sameAttachmentPins(reviewed, current *syncdomain.Variation) bool {
	if reviewed == nil || current == nil {
		return reviewed == current
	}
	return slices.Equal(reviewed.Tools, current.Tools) && slices.Equal(reviewed.Skills, current.Skills)
}
