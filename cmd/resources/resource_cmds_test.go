package resources_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/resources"
)

func TestKebabCaseQueryParamConversion(t *testing.T) {
	mockClient := &resources.MockClient{
		Response: []byte(`{"items": []}`),
	}

	t.Run("converts kebab-case flag --with-branches to camelCase query param withBranches", func(t *testing.T) {
		args := []string{
			"code-refs", "list-repositories",
			"--access-token", "abcd1234",
			"--with-branches", "true",
		}

		_, err := cmd.CallCmd(
			t,
			cmd.APIClients{
				ResourcesClient: mockClient,
			},
			analytics.NoopClientFn{}.Tracker(),
			args,
		)

		require.NoError(t, err)
		assert.Equal(t, "true", mockClient.Query.Get("withBranches"), "query param should be camelCase withBranches, not kebab-case with-branches")
		assert.Empty(t, mockClient.Query.Get("with-branches"), "kebab-case with-branches should not appear in query")
	})
}

func TestCreateTeam(t *testing.T) {
	t.Run("help shows postTeam description", func(t *testing.T) {
		args := []string{
			"teams",
			"create",
			"--help",
		}

		output, err := cmd.CallCmd(
			t,
			cmd.APIClients{},
			analytics.NoopClientFn{}.Tracker(),
			args,
		)

		require.NoError(t, err)
		assert.Contains(t, string(output), "Create a team.")
	})
	t.Run("with valid flags calls makeRequest function", func(t *testing.T) {
		t.Skip("TODO: add back when mock client is added")
		args := []string{
			"teams",
			"post-team", // temporary command name
			"--access-token",
			"abcd1234",
			"--data",
			`{"key": "team-key", "name": "Team Name"}`,
		}

		output, err := cmd.CallCmd(
			t,
			cmd.APIClients{},
			analytics.NoopClientFn{}.Tracker(),
			args,
		)

		require.NoError(t, err)
		s := string(output)
		assert.Contains(t, s, "would be making a post request to /api/v2/teams here, with args: map[data:map[key:team-key name:Team Name] expand:]\n")
	})
}

func TestPathParamsFillPlaceholdersByName(t *testing.T) {
	tests := map[string]struct {
		args     []string
		wantPath string
	}{
		"flag before environment in the path": {
			args: []string{
				"flags", "list-expiring-context-targets",
				"--project", "my-project",
				"--flag", "my-flag",
				"--environment", "production",
			},
			wantPath: "http://localhost/api/v2/flags/my-project/my-flag/expiring-targets/production",
		},
		"segment before environment in the path": {
			args: []string{
				"segments", "list-expiring-targets",
				"--project", "my-project",
				"--segment", "my-segment",
				"--environment", "production",
			},
			wantPath: "http://localhost/api/v2/segments/my-project/my-segment/expiring-targets/production",
		},
		"id param whose placeholder is capitalised differently": {
			args: []string{
				"flag-triggers", "delete",
				"--project", "my-project",
				"--flag", "my-flag",
				"--environment", "production",
				"--id", "my-trigger",
			},
			wantPath: "http://localhost/api/v2/flags/my-project/my-flag/triggers/production/my-trigger",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			mockClient := &resources.MockClient{Response: []byte(`{"items": []}`)}
			args := append(tt.args, "--access-token", "abcd1234", "--base-uri", "http://localhost")

			_, err := cmd.CallCmd(
				t,
				cmd.APIClients{ResourcesClient: mockClient},
				analytics.NoopClientFn{}.Tracker(),
				args,
			)

			require.NoError(t, err)
			assert.Equal(t, tt.wantPath, mockClient.Path)
		})
	}
}
