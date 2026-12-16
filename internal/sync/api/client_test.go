package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	lderrors "github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/resources"
	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
)

type recordedRequest struct {
	AccessToken string
	Method      string
	Path        string
	ContentType string
	Query       url.Values
	Body        []byte
	IsBeta      bool
	// Headers holds the extra headers of a request sent with headers. It is
	// nil for a request sent without them.
	Headers http.Header
}

type recordingClient struct {
	Requests  []recordedRequest
	Responses [][]byte
	Err       error
	// Errors fails one request by its index. A nil entry lets the request
	// answer from Responses.
	Errors []error
}

var _ resources.HeaderClient = &recordingClient{}

// MakeRequestWithHeaders records the extra headers and answers as
// MakeRequest does.
func (client *recordingClient) MakeRequestWithHeaders(
	accessToken string,
	method string,
	path string,
	contentType string,
	query url.Values,
	body []byte,
	isBeta bool,
	headers http.Header,
) ([]byte, error) {
	response, err := client.MakeRequest(accessToken, method, path, contentType, query, body, isBeta)
	client.Requests[len(client.Requests)-1].Headers = headers
	return response, err
}

func (client *recordingClient) MakeRequest(
	accessToken string,
	method string,
	path string,
	contentType string,
	query url.Values,
	body []byte,
	isBeta bool,
) ([]byte, error) {
	client.Requests = append(client.Requests, recordedRequest{
		AccessToken: accessToken,
		Method:      method,
		Path:        path,
		ContentType: contentType,
		Query:       query,
		Body:        append([]byte(nil), body...),
		IsBeta:      isBeta,
	})
	if client.Err != nil {
		return nil, client.Err
	}
	if index := len(client.Requests) - 1; index < len(client.Errors) && client.Errors[index] != nil {
		return nil, client.Errors[index]
	}
	if len(client.Responses) < len(client.Requests) {
		return nil, nil
	}

	return client.Responses[len(client.Requests)-1], nil
}

func (*recordingClient) MakeUnauthenticatedRequest(string, string, []byte) ([]byte, error) {
	return nil, nil
}

func TestClientVariationReadsParentConfig(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{[]byte(`{
		"key": "support",
		"name": "Support agent",
		"mode": "agent",
		"variations": [
			{
				"mode": "completion",
				"key": "other",
				"name": "Other"
			},
			{
				"mode": "completion",
				"key": "helpful",
				"name": "Helpful",
				"instructions": "Help the user.",
				"model": {"modelName": "claude"}
			}
		]
	}`)}}
	client := NewClient(transport, "token", "https://example.com")

	state, err := client.ReadVariation("project", "support", "helpful")

	require.NoError(t, err)
	assert.True(t, state.Exists)
	assert.Equal(t, syncdomain.VariationModeAgent, state.ConfigMode)
	assert.Equal(t, syncdomain.VariationModeAgent, state.Variation.Mode)
	assert.Equal(t, "helpful", state.Variation.Key)
	assert.Equal(t, "Help the user.", state.Variation.Instructions)
	assert.Equal(t, "claude", state.Variation.Model["modelName"])

	require.Len(t, transport.Requests, 1)
	request := transport.Requests[0]
	assert.Equal(t, "token", request.AccessToken)
	assert.Equal(t, "GET", request.Method)
	assert.Equal(
		t,
		"https://example.com/api/v2/projects/project/ai-configs/support",
		request.Path,
	)
	assert.Empty(t, request.ContentType)
	assert.Empty(t, request.Query)
	assert.Empty(t, request.Body)
	assert.False(t, request.IsBeta)
}

func TestClientVariationReturnsFalseWhenMissing(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{[]byte(`{
		"key": "support",
		"mode": "agent",
		"variations": [{"key": "other", "name": "Other"}]
	}`)}}
	client := NewClient(transport, "token", "https://example.com")

	state, err := client.ReadVariation("project", "support", "missing")

	require.NoError(t, err)
	assert.False(t, state.Exists)
	assert.Equal(t, syncdomain.VariationModeAgent, state.ConfigMode)
	assert.Equal(t, syncdomain.Variation{}, state.Variation)
}

func TestClientVariationTreatsArchivedVariationAsMissing(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{[]byte(`{
		"key": "support",
		"mode": "agent",
		"variations": [{
			"key": "helpful",
			"name": "Helpful",
			"state": "archived",
			"instructions": "Help the user."
		}]
	}`)}}
	client := NewClient(transport, "token", "https://example.com")

	state, err := client.ReadVariation("project", "support", "helpful")

	require.NoError(t, err)
	assert.False(t, state.Exists)
	assert.Equal(t, syncdomain.VariationModeAgent, state.ConfigMode)
	assert.Equal(t, syncdomain.Variation{}, state.Variation)
}

func TestClientVariationReturnsTransportError(t *testing.T) {
	client := NewClient(
		&recordingClient{Err: errors.New("unavailable")},
		"token",
		"https://example.com",
	)

	_, err := client.ReadVariation("project", "support", "helpful")

	require.ErrorContains(t, err, `get config "support" in project "project": unavailable`)
}

func TestClientVariationRejectsInvalidResponse(t *testing.T) {
	client := NewClient(
		&recordingClient{Responses: [][]byte{[]byte(`not json`)}},
		"token",
		"https://example.com",
	)

	_, err := client.ReadVariation("project", "support", "helpful")

	require.ErrorContains(t, err, "decode config response")
}

func TestClientVariationReadsModelConfigVersion(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{[]byte(`{
		"key": "support",
		"mode": "agent",
		"variations": [{
			"key": "helpful",
			"name": "Helpful",
			"modelConfigVersion": 2
		}]
	}`)}}
	client := NewClient(transport, "token", "https://example.com")

	state, err := client.ReadVariation("project", "support", "helpful")

	require.NoError(t, err)
	assert.Equal(t, 2, state.Variation.ModelConfigVersion)
}

func TestClientCreateVariation(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{[]byte(`{
		"key": "concise",
		"name": "Concise"
	}`)}}
	client := NewClient(transport, "token", "https://example.com")
	variation := syncdomain.Variation{
		Mode:               syncdomain.VariationModeCompletion,
		Key:                "concise",
		Name:               "Concise",
		ModelConfigKey:     "claude",
		ModelConfigVersion: 2,
		Model: map[string]any{
			"modelName": "claude-3-5-sonnet",
			"parameters": map[string]any{
				"temperature": 0.2,
			},
		},
		Messages: []syncdomain.Message{{
			Role:    "system",
			Content: "Be concise.",
		}},
		Instructions: "stale agent instructions",
		OutputFormat: map[string]any{
			"type": "object",
		},
	}

	err := client.CreateVariation("project", "support", variation)

	require.NoError(t, err)
	require.Len(t, transport.Requests, 1)
	request := transport.Requests[0]
	assert.Equal(t, "token", request.AccessToken)
	assert.Equal(t, "POST", request.Method)
	assert.Equal(
		t,
		"https://example.com/api/v2/projects/project/ai-configs/support/variations",
		request.Path,
	)
	assert.Equal(t, "application/json", request.ContentType)
	assert.Empty(t, request.Query)
	assert.False(t, request.IsBeta)
	assert.JSONEq(t, `{
		"key": "concise",
		"name": "Concise",
		"modelConfigKey": "claude",
		"modelConfigVersion": 2,
		"model": {
			"modelName": "claude-3-5-sonnet",
			"parameters": {"temperature": 0.2}
		},
		"outputFormat": {"type": "object"},
		"messages": [{"role": "system", "content": "Be concise."}]
	}`, string(request.Body))
	assert.NotContains(t, string(request.Body), `"mode"`)
	assert.NotContains(t, string(request.Body), `"instructions"`)
}

func TestClientCreateAgentVariationOmitsCompletionFields(t *testing.T) {
	transport := &recordingClient{}
	client := NewClient(transport, "token", "https://example.com")
	variation := testVariation(syncdomain.VariationModeAgent)
	variation.Messages = []syncdomain.Message{{Role: "user", Content: "stale completion message"}}

	require.NoError(t, client.CreateVariation("project", "support", variation))

	require.Len(t, transport.Requests, 1)
	assert.Contains(t, string(transport.Requests[0].Body), `"instructions":"Help the user."`)
	assert.NotContains(t, string(transport.Requests[0].Body), `"messages"`)
}

func TestClientCreateVariationReturnsTransportError(t *testing.T) {
	client := NewClient(
		&recordingClient{Err: errors.New("forbidden")},
		"token",
		"https://example.com",
	)

	err := client.CreateVariation(
		"project",
		"support",
		testVariation(syncdomain.VariationModeAgent),
	)

	require.ErrorContains(t, err, `create config variation "helpful": forbidden`)
	assert.True(t, MutationMayHaveSucceeded(err))
}

func TestClientMutationRecognizesDefinitiveAPIError(t *testing.T) {
	client := NewClient(
		&recordingClient{Err: errors.New(`{"code":"invalid_request","statusCode":400}`)},
		"token",
		"https://example.com",
	)

	err := client.CreateVariation(
		"project",
		"support",
		testVariation(syncdomain.VariationModeAgent),
	)

	require.ErrorContains(t, err, `"statusCode":400`)
	assert.False(t, MutationMayHaveSucceeded(err))
}

func TestClientCreateVariationReturnsEncodeError(t *testing.T) {
	transport := &recordingClient{}
	client := NewClient(transport, "token", "https://example.com")
	variation := testVariation(syncdomain.VariationModeAgent)
	variation.Model = map[string]any{"invalid": make(chan int)}

	err := client.CreateVariation("project", "support", variation)

	require.ErrorContains(t, err, `encode config variation "helpful"`)
	assert.Empty(t, transport.Requests)
}

func TestClientUpdateVariation(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{[]byte(`{
		"key": "helpful",
		"name": "Very helpful"
	}`)}}
	client := NewClient(transport, "token", "https://example.com")
	variation := testVariation(syncdomain.VariationModeAgent)
	variation.Name = "Very helpful"
	variation.ModelConfigVersion = 3
	variation.OutputFormat = map[string]any{"type": "object"}

	err := client.UpdateVariation("project", "support", variation)

	require.NoError(t, err)
	require.Len(t, transport.Requests, 1)
	request := transport.Requests[0]
	assert.Equal(t, "token", request.AccessToken)
	assert.Equal(t, "PATCH", request.Method)
	assert.Equal(
		t,
		"https://example.com/api/v2/projects/project/ai-configs/support/variations/helpful",
		request.Path,
	)
	assert.Equal(t, "application/json", request.ContentType)
	assert.Empty(t, request.Query)
	assert.NotEmpty(t, request.Body)
	assert.False(t, request.IsBeta)
	assert.JSONEq(t, `{
		"name": "Very helpful",
		"instructions": "Help the user.",
		"modelConfigKey": "claude",
		"modelConfigVersion": 3,
		"model": {"modelName": "claude-3-5-sonnet"},
		"outputFormat": {"type": "object"}
	}`, string(request.Body))
	assert.NotContains(t, string(request.Body), `"key"`)
	assert.NotContains(t, string(request.Body), `"mode"`)
}

// The API rejects an empty model config key with a 400, so a variation
// without a model config leaves the field out and LaunchDarkly keeps its
// value. The other owned fields are sent empty to clear them.
func TestClientUpdateVariationSendsEmptyOwnedFieldsToClearThem(t *testing.T) {
	transport := &recordingClient{}
	client := NewClient(transport, "token", "https://example.com")
	variation := syncdomain.Variation{
		Mode: syncdomain.VariationModeAgent,
		Key:  "helpful",
		Name: "Helpful",
	}

	require.NoError(t, client.UpdateVariation("project", "support", variation))

	require.Len(t, transport.Requests, 1)
	assert.JSONEq(t, `{
		"name": "Helpful",
		"instructions": "",
		"model": {},
		"outputFormat": {}
	}`, string(transport.Requests[0].Body))
	assert.NotContains(t, string(transport.Requests[0].Body), `"modelConfigKey"`)
}

func TestClientUpdateCompletionVariationOmitsAgentFields(t *testing.T) {
	transport := &recordingClient{}
	client := NewClient(transport, "token", "https://example.com")
	variation := testVariation(syncdomain.VariationModeCompletion)
	variation.Messages = []syncdomain.Message{{Role: "system", Content: "Help the user."}}

	require.NoError(t, client.UpdateVariation("project", "support", variation))

	require.Len(t, transport.Requests, 1)
	assert.JSONEq(t, `{
		"name": "Helpful",
		"modelConfigKey": "claude",
		"model": {"modelName": "claude-3-5-sonnet"},
		"outputFormat": {},
		"messages": [{"role": "system", "content": "Help the user."}]
	}`, string(transport.Requests[0].Body))
	assert.NotContains(t, string(transport.Requests[0].Body), `"instructions"`)
	assert.NotContains(t, string(transport.Requests[0].Body), `"description"`)
}

func TestClientUpdateCompletionVariationSendsEmptyMessagesToClearThem(t *testing.T) {
	transport := &recordingClient{}
	client := NewClient(transport, "token", "https://example.com")
	variation := testVariation(syncdomain.VariationModeCompletion)

	require.NoError(t, client.UpdateVariation("project", "support", variation))

	require.Len(t, transport.Requests, 1)
	assert.Contains(t, string(transport.Requests[0].Body), `"messages":[]`)
	assert.NotContains(t, string(transport.Requests[0].Body), `"instructions"`)
}

func TestClientUpdateVariationReturnsTransportError(t *testing.T) {
	client := NewClient(
		&recordingClient{Err: errors.New("conflict")},
		"token",
		"https://example.com",
	)

	err := client.UpdateVariation(
		"project",
		"support",
		testVariation(syncdomain.VariationModeAgent),
	)

	require.ErrorContains(t, err, `update config variation "helpful": conflict`)
}

func TestClientUpdateVariationReturnsEncodeError(t *testing.T) {
	transport := &recordingClient{}
	client := NewClient(transport, "token", "https://example.com")
	variation := testVariation(syncdomain.VariationModeAgent)
	variation.Model = map[string]any{"invalid": make(chan int)}

	err := client.UpdateVariation("project", "support", variation)

	require.ErrorContains(t, err, `encode config variation "helpful"`)
	assert.Empty(t, transport.Requests)
}

func TestClientArchiveVariation(t *testing.T) {
	transport := &recordingClient{}
	client := NewClient(transport, "token", "https://example.com")

	err := client.ArchiveVariation("project", "support", "helpful")

	require.NoError(t, err)
	require.Len(t, transport.Requests, 1)
	request := transport.Requests[0]
	assert.Equal(t, "token", request.AccessToken)
	assert.Equal(t, "PATCH", request.Method)
	assert.Equal(
		t,
		"https://example.com/api/v2/projects/project/ai-configs/support/variations/helpful",
		request.Path,
	)
	assert.Equal(t, "application/json", request.ContentType)
	assert.Empty(t, request.Query)
	assert.JSONEq(t, `{"state":"archived"}`, string(request.Body))
	assert.False(t, request.IsBeta)
}

func TestClientArchiveVariationReturnsTransportError(t *testing.T) {
	client := NewClient(
		&recordingClient{Err: errors.New("in use")},
		"token",
		"https://example.com",
	)

	err := client.ArchiveVariation("project", "support", "helpful")

	require.ErrorContains(t, err, `archive config variation "helpful": in use`)
}

func TestClientGetsSyncManifest(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{[]byte(`{
		"source": "git:example.com/acme/repo",
		"items": [{
			"resourceKind": "variation",
			"resourceLookupKey": "support/helpful",
			"fingerprint": "sha256:abc",
			"version": 3
		}]
	}`)}}
	client := NewClient(transport, "token", "https://example.com")

	manifest, err := client.GetSyncManifest("project", "git:example.com/acme/repo")

	require.NoError(t, err)
	require.Len(t, manifest.Items, 1)
	assert.Equal(t, 3, manifest.Items[0].Version)
	require.Len(t, transport.Requests, 1)
	request := transport.Requests[0]
	assert.Equal(t, http.MethodGet, request.Method)
	assert.Equal(t, "https://example.com/api/v2/projects/project/configs/sync/manifests", request.Path)
	assert.Equal(t, "git:example.com/acme/repo", request.Query.Get("source"))
}

func TestClientPatchesSyncManifest(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{[]byte(`{
		"source": "git:example.com/acme/repo",
		"items": []
	}`)}}
	client := NewClient(transport, "token", "https://example.com")

	_, err := client.PatchSyncManifest(
		"project",
		"git:example.com/acme/repo",
		[]SyncManifestUpsert{{
			ResourceKind: syncdomain.KindVariation, ResourceLookupKey: "support/helpful",
			Fingerprint: "sha256:abc", Version: 2,
		}},
		nil,
	)

	require.NoError(t, err)
	require.Len(t, transport.Requests, 1)
	request := transport.Requests[0]
	assert.Equal(t, http.MethodPatch, request.Method)
	assert.Equal(t, "application/json", request.ContentType)
	assert.JSONEq(t, `{
		"source": "git:example.com/acme/repo",
		"upserts": [{
			"resourceKind": "variation",
			"resourceLookupKey": "support/helpful",
			"fingerprint": "sha256:abc",
			"version": 2
		}],
		"deletions": []
	}`, string(request.Body))
}

// The manifest API has no format version. An empty manifest and a manifest
// with entries both read as they are.
func TestClientReadsAManifestWithoutAFormatVersion(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{
		[]byte(`{"items":[],"source":"git:example.com/acme/repo"}`),
		[]byte(`{"items":[{"resourceKind":"variation","resourceLookupKey":"support/helpful","fingerprint":"sha256:abc","version":1}],"source":"git:example.com/acme/repo"}`),
	}}
	client := NewClient(transport, "token", "https://example.com")

	empty, err := client.GetSyncManifest("project", "git:example.com/acme/repo")
	require.NoError(t, err)
	assert.Empty(t, empty.Items)

	written, err := client.GetSyncManifest("project", "git:example.com/acme/repo")
	require.NoError(t, err)
	require.Len(t, written.Items, 1)
	assert.Equal(t, 1, written.Items[0].Version)
}

func TestIsConflictRecognizesAPIStatus(t *testing.T) {
	assert.True(t, IsConflict(errors.New(`{"code":"conflict","statusCode":409}`)))
	assert.False(t, IsConflict(errors.New(`{"code":"invalid_request","statusCode":400}`)))
}

func TestContextualAPIErrorPreservesResponseFields(t *testing.T) {
	err := contextualAPIError(
		errors.New(`{
			"code":"not_found",
			"message":"AI config not found",
			"statusCode":404,
			"suggestion":"generic suggestion"
		}`),
		`get config "agent" in project "default"`,
		"default",
	)

	assert.JSONEq(t, `{
		"code":"not_found",
		"message":"get config \"agent\" in project \"default\"",
		"statusCode":404,
		"suggestion":"Verify the resource key and that it belongs to project \"default\"."
	}`, err.Error())
}

func TestContextualAPIErrorPreservesSpecificMutationFailure(t *testing.T) {
	err := contextualAPIError(
		errors.New(`{
			"code":"not_found",
			"message":"model config version not found",
			"statusCode":404,
			"suggestion":"Select an existing model config version."
		}`),
		`update config variation "default"`,
		"",
	)

	assert.JSONEq(t, `{
		"code":"not_found",
		"message":"update config variation \"default\": model config version not found",
		"statusCode":404,
		"suggestion":"Select an existing model config version."
	}`, err.Error())
}

func testVariation(mode syncdomain.VariationMode) syncdomain.Variation {
	return syncdomain.Variation{
		Mode:           mode,
		Key:            "helpful",
		Name:           "Helpful",
		Instructions:   "Help the user.",
		ModelConfigKey: "claude",
		Model:          map[string]any{"modelName": "claude-3-5-sonnet"},
	}
}

// A client with a source sends it in LD-Sync-Source with every read and
// write, so LaunchDarkly knows which repository syncs.
func TestClientWithSourceSendsTheSyncSourceHeader(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{[]byte(`[]`), nil}}
	client := NewClient(transport, "token", "https://example.com").WithSource("git:example/repo")

	_, err := client.ModelConfigs("project")
	require.NoError(t, err)
	err = client.ArchiveVariation("project", "support", "default")
	require.NoError(t, err)

	require.Len(t, transport.Requests, 2)
	for _, request := range transport.Requests {
		assert.Equal(t, "git:example/repo", request.Headers.Get(SyncSourceHeader), request.Method+" "+request.Path)
	}
}

// A client without a source sends no sync source header.
func TestClientWithoutSourceSendsNoSyncSourceHeader(t *testing.T) {
	transport := &recordingClient{Responses: [][]byte{[]byte(`[]`)}}
	client := NewClient(transport, "token", "https://example.com")

	_, err := client.ModelConfigs("project")

	require.NoError(t, err)
	require.Len(t, transport.Requests, 1)
	assert.Nil(t, transport.Requests[0].Headers)
}

// plainClient cannot send extra headers. It holds the recording client in a
// field, so that the header method is not promoted.
type plainClient struct {
	inner *recordingClient
}

var _ resources.Client = plainClient{}

func (client plainClient) MakeRequest(
	accessToken string,
	method string,
	path string,
	contentType string,
	query url.Values,
	body []byte,
	isBeta bool,
) ([]byte, error) {
	return client.inner.MakeRequest(accessToken, method, path, contentType, query, body, isBeta)
}

func (client plainClient) MakeUnauthenticatedRequest(method, path string, body []byte) ([]byte, error) {
	return client.inner.MakeUnauthenticatedRequest(method, path, body)
}

// A transport that cannot send headers still gets the request.
func TestClientWithSourceFallsBackToAPlainTransport(t *testing.T) {
	inner := &recordingClient{Responses: [][]byte{[]byte(`[]`)}}
	client := NewClient(plainClient{inner: inner}, "token", "https://example.com").WithSource("git:example/repo")

	_, err := client.ModelConfigs("project")

	require.NoError(t, err)
	require.Len(t, inner.Requests, 1)
	assert.Nil(t, inner.Requests[0].Headers)
}

// A rate limited request is sent again after the wait that LaunchDarkly asked
// for, and the response of the retry is the result.
func TestClientRetriesARateLimitedRequest(t *testing.T) {
	limited := errors.New(`{"code":"rate_limited","message":"You've exceeded the API rate limit.","statusCode":429,"retryAfter":"2"}`)
	transport := &recordingClient{
		Errors:    []error{limited, limited, nil},
		Responses: [][]byte{nil, nil, []byte(`{"key":"support"}`)},
	}
	client := NewClient(transport, "token", "https://example.test")
	var waits []time.Duration
	client.sleep = func(wait time.Duration) { waits = append(waits, wait) }

	response, err := client.read("get config", "production", nil, "api/v2/projects/production/ai-configs/support")

	require.NoError(t, err)
	assert.JSONEq(t, `{"key":"support"}`, string(response))
	assert.Len(t, transport.Requests, 3)
	assert.Equal(t, []time.Duration{2 * time.Second, 2 * time.Second}, waits)
}

// Without a Retry-After, the retries back off. When every retry is rate
// limited, the error says so and names the next step.
func TestClientReportsARateLimitThatStays(t *testing.T) {
	limited := errors.New(`{"code":"rate_limited","message":"You've exceeded the API rate limit.","statusCode":429}`)
	transport := &recordingClient{Err: limited}
	client := NewClient(transport, "token", "https://example.test")
	var waits []time.Duration
	client.sleep = func(wait time.Duration) { waits = append(waits, wait) }

	_, err := client.mutate(mutation{
		method: http.MethodPost, action: "create", resource: "tool", key: "cancel", body: map[string]string{"key": "cancel"},
	}, "api/v2/projects/production/ai-tools")

	require.Error(t, err)
	assert.Len(t, transport.Requests, 1+rateLimitRetries)
	assert.Equal(t, []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}, waits)
	assert.True(t, IsRateLimited(err))
	code, message, suggestion, ok := ResponseDetails(err)
	require.True(t, ok)
	assert.Equal(t, "rate_limited", code)
	assert.Equal(t, `create tool "cancel": LaunchDarkly rate limited the request, and the retries did not get through`, message)
	assert.Equal(t, "Wait a moment and run the command again. Sync continues from where it stopped.", suggestion)
	assert.False(t, MutationMayHaveSucceeded(err), "a 429 is a definite result")
}

func TestRetryAfterReadsSecondsAndDates(t *testing.T) {
	wait, ok := RetryAfter(errors.New(`{"statusCode":429,"retryAfter":"5"}`))
	assert.True(t, ok)
	assert.Equal(t, 5*time.Second, wait)

	_, ok = RetryAfter(errors.New(`{"statusCode":429}`))
	assert.False(t, ok)

	wait, ok = RetryAfter(errors.New(`{"statusCode":429,"retryAfter":"` + time.Now().Add(time.Minute).UTC().Format(http.TimeFormat) + `"}`))
	assert.True(t, ok)
	assert.Greater(t, wait, 50*time.Second)
}

// A Retry-After above the cap waits for the cap, so that one response cannot
// stall the command.
func TestClientCapsTheRateLimitWait(t *testing.T) {
	limited := errors.New(`{"code":"rate_limited","message":"You've exceeded the API rate limit.","statusCode":429,"retryAfter":"600"}`)
	transport := &recordingClient{
		Errors:    []error{limited, nil},
		Responses: [][]byte{nil, []byte(`{"key":"support"}`)},
	}
	client := NewClient(transport, "token", "https://example.test")
	var waits []time.Duration
	client.sleep = func(wait time.Duration) { waits = append(waits, wait) }

	_, err := client.read("get config", "production", nil, "api/v2/projects/production/ai-configs/support")

	require.NoError(t, err)
	assert.Len(t, transport.Requests, 2)
	assert.Equal(t, []time.Duration{maxRateLimitWait}, waits)
}

// When the context ends during the wait, the client sends no retry. The
// error keeps the 429 response, so that the write counts as not applied, and
// it matches the error of the context.
func TestClientStopsTheRateLimitRetryWhenTheContextEnds(t *testing.T) {
	limited := lderrors.NewError(`{"code":"rate_limited","message":"You've exceeded the API rate limit.","statusCode":429,"retryAfter":"2"}`)
	transport := &recordingClient{Err: limited}
	ctx, cancel := context.WithCancel(context.Background())
	client := NewClient(transport, "token", "https://example.test").WithContext(ctx)
	client.sleep = func(time.Duration) { cancel() }

	_, err := client.mutate(mutation{
		method: http.MethodPost, action: "create", resource: "tool", key: "cancel", body: map[string]string{"key": "cancel"},
	}, "api/v2/projects/production/ai-tools")

	require.Error(t, err)
	assert.Len(t, transport.Requests, 1, "no retry after the context ended")
	assert.ErrorIs(t, err, context.Canceled)
	var apiErr lderrors.Error
	assert.ErrorAs(t, err, &apiErr)
	var stopped stoppedRetryError
	assert.ErrorAs(t, err, &stopped)
	assert.True(t, IsRateLimited(err), "the 429 response stays in the error")
	assert.False(t, MutationMayHaveSucceeded(err), "a 429 means that the write was not applied")
	code, message, suggestion, ok := ResponseDetails(err)
	require.True(t, ok)
	assert.Equal(t, "rate_limited", code)
	assert.Equal(t, `create tool "cancel": LaunchDarkly rate limited the request, and the command stopped before the retry`, message)
	assert.Equal(t, "Wait a moment and run the command again. Sync continues from where it stopped.", suggestion)
}

// The real wait ends with the context, before the Retry-After passes.
func TestClientWaitEndsWithTheContext(t *testing.T) {
	limited := errors.New(`{"code":"rate_limited","message":"You've exceeded the API rate limit.","statusCode":429,"retryAfter":"30"}`)
	transport := &recordingClient{Err: limited}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	client := NewClient(transport, "token", "https://example.test").WithContext(ctx)

	started := time.Now()
	_, err := client.read("get config", "production", nil, "api/v2/projects/production/ai-configs/support")

	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.True(t, IsRateLimited(err))
	assert.Less(t, time.Since(started), 5*time.Second)
	assert.Len(t, transport.Requests, 1)
}
