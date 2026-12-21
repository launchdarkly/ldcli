package manifest

import (
	"errors"
	"fmt"
	"slices"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
	syncapi "github.com/launchdarkly/ldcli/internal/sync/api"
)

// The API accepts at most this number of upserts and deletions in one patch.
const manifestBatchLimit = 100

type client interface {
	GetSyncManifest(projectKey, source string) (syncapi.SyncManifest, error)
	PatchSyncManifest(
		projectKey string,
		source string,
		upserts []syncapi.SyncManifestUpsert,
		deletions []syncapi.SyncManifestDeletion,
	) (syncapi.SyncManifest, error)
}

// Store keeps the manifest in LaunchDarkly. LaunchDarkly stores one remote
// manifest for each project and repository source.
type Store struct {
	client client
	source string
}

// NewStore creates a store for one repository source.
func NewStore(client client, source string) Store {
	return Store{client: client, source: source}
}

// Load reads the remote manifest of each project and combines them.
func (store Store) Load(projectKeys []string) (Manifest, error) {
	manifest := New()
	for _, projectKey := range uniqueSorted(projectKeys) {
		remote, err := store.client.GetSyncManifest(projectKey, store.source)
		if err != nil {
			return Manifest{}, err
		}
		resources, err := store.resourcesFromRemote(projectKey, remote)
		if err != nil {
			return Manifest{}, err
		}
		manifest.Resources = append(manifest.Resources, resources...)
	}
	manifest.Sort()
	if err := manifest.Validate(); err != nil {
		return Manifest{}, fmt.Errorf("validate sync manifest: %w", err)
	}
	return manifest, nil
}

// Update sends the difference between previous and next to LaunchDarkly. The
// previous manifest must come from Load, so that each entry has its remote
// version. Update returns the new remote state.
func (store Store) Update(previous, next Manifest) (Manifest, error) {
	if err := previous.Validate(); err != nil {
		return Manifest{}, fmt.Errorf("validate previous sync manifest: %w", err)
	}
	for _, resource := range previous.Resources {
		if resource.Version == 0 {
			return Manifest{}, fmt.Errorf("sync manifest resource %s is missing its remote version", resource.ID())
		}
	}
	if err := next.Validate(); err != nil {
		return Manifest{}, fmt.Errorf("validate updated sync manifest: %w", err)
	}

	result := New()
	// written lists the projects whose remote manifest is current, so that a
	// failure in a later project can report them.
	var written []string
	for _, projectKey := range projectKeys(previous, next) {
		before := previous.project(projectKey)
		after := next.project(projectKey)
		upserts, deletions := changes(before, after)
		if len(upserts) == 0 && len(deletions) == 0 {
			unchanged := Manifest{Resources: after}.WithVersionsFrom(Manifest{Resources: before})
			result.Resources = append(result.Resources, unchanged.Resources...)
			written = append(written, projectKey)
			continue
		}

		remote, err := store.patch(projectKey, upserts, deletions)
		if err != nil {
			return Manifest{}, &SaveError{Written: written, Err: err}
		}
		written = append(written, projectKey)
		resources, err := store.resourcesFromRemote(projectKey, remote)
		if err != nil {
			return Manifest{}, &SaveError{Written: written, Err: err}
		}
		result.Resources = append(result.Resources, resources...)
	}
	result.Sort()
	return result, nil
}

// patch sends the changes in batches and returns the remote manifest after
// the last batch. If a batch fails without a response, patch reads the
// manifest to find whether LaunchDarkly applied it.
func (store Store) patch(
	projectKey string,
	upserts []syncapi.SyncManifestUpsert,
	deletions []syncapi.SyncManifestDeletion,
) (syncapi.SyncManifest, error) {
	var latest syncapi.SyncManifest
	for len(upserts) != 0 || len(deletions) != 0 {
		batchUpserts := upserts[:min(len(upserts), manifestBatchLimit)]
		batchDeletions := deletions[:min(len(deletions), manifestBatchLimit)]
		upserts = upserts[len(batchUpserts):]
		deletions = deletions[len(batchDeletions):]

		remote, err := store.client.PatchSyncManifest(projectKey, store.source, batchUpserts, batchDeletions)
		switch {
		case err == nil:
		case syncapi.IsConflict(err):
			return syncapi.SyncManifest{}, fmt.Errorf(
				"sync manifest for project %q changed in LaunchDarkly; run sync again: %w", projectKey, err,
			)
		case syncapi.IsForbidden(err):
			// The manifest write comes after the writes that it records, so
			// the user must learn that those writes happened.
			return syncapi.SyncManifest{}, WriteForbidden(
				projectKey, err,
				"This run applied its changes, but the sync manifest in LaunchDarkly does not record them",
			)
		case !syncapi.MutationMayHaveSucceeded(err):
			return syncapi.SyncManifest{}, err
		default:
			var readErr error
			remote, readErr = store.client.GetSyncManifest(projectKey, store.source)
			if readErr != nil || !changesApplied(remote, batchUpserts, batchDeletions) {
				return syncapi.SyncManifest{}, errors.Join(err, readErr)
			}
		}
		latest = remote
	}
	return latest, nil
}

func (store Store) resourcesFromRemote(projectKey string, remote syncapi.SyncManifest) ([]Resource, error) {
	if remote.Source != "" && remote.Source != store.source {
		return nil, fmt.Errorf(
			"sync manifest for project %q returned source %q instead of %q", projectKey, remote.Source, store.source,
		)
	}

	resources := make([]Resource, 0, len(remote.Items))
	for _, item := range remote.Items {
		if item.Version < 1 {
			return nil, fmt.Errorf(
				"sync manifest resource %s/%s returned invalid version %d", projectKey, item.ResourceLookupKey, item.Version,
			)
		}
		resources = append(resources, Resource{
			ResourceKind: item.ResourceKind,
			ProjectKey:   projectKey,
			LookupKey:    item.ResourceLookupKey,
			Fingerprint:  item.Fingerprint,
			Version:      item.Version,
		})
	}
	return resources, nil
}

// changes compares two states of one project. The results are in identity order.
func changes(before, after []Resource) ([]syncapi.SyncManifestUpsert, []syncapi.SyncManifestDeletion) {
	before, after = sorted(before), sorted(after)
	remaining := make(map[syncdomain.ResourceID]Resource, len(before))
	for _, resource := range before {
		remaining[resource.ID()] = resource
	}

	var upserts []syncapi.SyncManifestUpsert
	for _, resource := range after {
		current, exists := remaining[resource.ID()]
		delete(remaining, resource.ID())
		if exists && sameManifestContent(current, resource) {
			continue
		}
		upserts = append(upserts, syncapi.SyncManifestUpsert{
			ResourceKind:      resource.ResourceKind,
			ResourceLookupKey: resource.LookupKey,
			Fingerprint:       resource.Fingerprint,
			Version:           current.Version,
		})
	}

	var deletions []syncapi.SyncManifestDeletion
	for _, resource := range before {
		if _, removed := remaining[resource.ID()]; removed {
			deletions = append(deletions, syncapi.SyncManifestDeletion{
				ResourceKind:      resource.ResourceKind,
				ResourceLookupKey: resource.LookupKey,
				Version:           resource.Version,
			})
		}
	}
	return upserts, deletions
}

// sameManifestContent reports whether two entries are the same to the remote
// manifest, which records only the fingerprint. The descriptor metadata of a
// linked resource stays in the sync.lock file, so a change to it alone sends
// nothing.
func sameManifestContent(left, right Resource) bool {
	return left.Fingerprint == right.Fingerprint
}

// changesApplied reports whether the remote manifest contains every change.
func changesApplied(
	remote syncapi.SyncManifest,
	upserts []syncapi.SyncManifestUpsert,
	deletions []syncapi.SyncManifestDeletion,
) bool {
	type key struct {
		kind      syncdomain.Kind
		lookupKey string
	}
	current := make(map[key]syncapi.SyncManifestResource, len(remote.Items))
	for _, item := range remote.Items {
		current[key{item.ResourceKind, item.ResourceLookupKey}] = item
	}
	for _, upsert := range upserts {
		item, ok := current[key{upsert.ResourceKind, upsert.ResourceLookupKey}]
		if !ok || item.Fingerprint != upsert.Fingerprint || item.Version <= upsert.Version {
			return false
		}
	}
	for _, deletion := range deletions {
		if _, ok := current[key{deletion.ResourceKind, deletion.ResourceLookupKey}]; ok {
			return false
		}
	}
	return true
}

// project returns the entries of one project.
func (manifest Manifest) project(projectKey string) []Resource {
	var resources []Resource
	for _, resource := range manifest.Resources {
		if resource.ProjectKey == projectKey {
			resources = append(resources, resource)
		}
	}
	return resources
}

func sorted(resources []Resource) []Resource {
	manifest := Manifest{Resources: slices.Clone(resources)}
	manifest.Sort()
	return manifest.Resources
}

func projectKeys(previous, next Manifest) []string {
	return uniqueSorted(append(previous.ProjectKeys(), next.ProjectKeys()...))
}

func uniqueSorted(values []string) []string {
	values = slices.Clone(values)
	slices.Sort(values)
	return slices.Compact(values)
}

// WriteForbidden returns the problem of a manifest write that LaunchDarkly
// refused with a 403. consequence says what the run did before the refusal,
// because a refusal after the writes that the manifest records differs from
// one before any write.
func WriteForbidden(projectKey string, cause error, consequence string) *syncdomain.Problem {
	problem := syncdomain.NewProblem(
		syncdomain.ErrorSyncManifestForbidden,
		fmt.Sprintf("your role cannot update the sync manifest for project %q. %s", projectKey, consequence),
		fmt.Sprintf(
			"Ask a LaunchDarkly admin to grant your role the updateSyncManifest action on proj/%s:ai-code-sync/*, then run sync again.",
			projectKey,
		),
	)
	problem.Cause = cause
	return problem
}
