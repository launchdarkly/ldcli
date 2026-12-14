// Package api is the LaunchDarkly REST client for sync. It reads and writes
// config variations, tools, skills, model configs, and sync manifests.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/launchdarkly/ldcli/internal/resources"
)

// SyncSourceHeader names the request header that carries the sync source of
// the repository, for example git:acme/support-agent. LaunchDarkly uses it to
// tell a sync write from a UI or API write, and to check the write against
// the sources that sync the resource.
const SyncSourceHeader = "LD-Sync-Source"

// Client calls the LaunchDarkly REST API with one access token.
type Client struct {
	transport   resources.Client
	accessToken string
	baseURI     string
	// source is the sync source that every request sends in SyncSourceHeader.
	// An empty source sends no header.
	source string
	// ctx ends the wait before a retry when the command stops. Nil means
	// context.Background.
	ctx context.Context
	// sleep waits before a retry. Tests replace it. Nil means a timer that
	// the context can stop.
	sleep func(time.Duration)
}

// NewClient creates a client for the API at baseURI.
func NewClient(transport resources.Client, accessToken, baseURI string) Client {
	return Client{transport: transport, accessToken: accessToken, baseURI: baseURI}
}

// WithSource returns a client that sends source in SyncSourceHeader with
// every request.
func (client Client) WithSource(source string) Client {
	client.source = source
	return client
}

// WithContext returns a client that stops the wait before a retry when ctx
// ends. The client then sends no retry. The error that it returns keeps the
// 429 response and matches the error of ctx in errors.Is.
func (client Client) WithContext(ctx context.Context) Client {
	client.ctx = ctx
	return client
}

// rateLimitRetries is the number of times that a request is sent again
// after a 429 response. A 429 means that LaunchDarkly did not process the
// request, so a write is as safe to repeat as a read.
const rateLimitRetries = 3

// rateLimitBackoff is the wait before each retry when the response names no
// Retry-After.
var rateLimitBackoff = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}

// maxRateLimitWait caps the wait before a retry. A Retry-After above the cap
// waits for the cap, so that one response cannot stall the command.
const maxRateLimitWait = 30 * time.Second

// send makes one request. It adds the sync source header when the client
// has a source and the transport can send headers. A rate limited request is
// sent again after the wait that LaunchDarkly asked for, a few times. When
// the context of the client ends during the wait, send returns an error
// that keeps the 429 response and the error of the context.
func (client Client) send(method, endpoint, contentType string, query url.Values, body []byte) ([]byte, error) {
	ctx := client.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	for attempt := 0; ; attempt++ {
		response, err := client.sendOnce(method, endpoint, contentType, query, body)
		if err == nil || !IsRateLimited(err) || attempt >= rateLimitRetries {
			return response, err
		}
		wait, ok := RetryAfter(err)
		if !ok {
			wait = rateLimitBackoff[min(attempt, len(rateLimitBackoff)-1)]
		}
		if waitErr := client.wait(ctx, min(wait, maxRateLimitWait)); waitErr != nil {
			return nil, stoppedRetryError{response: err, cause: waitErr}
		}
	}
}

// wait sleeps for the duration, or until ctx ends. It returns the error of
// ctx when ctx ended. A test sleep hook runs in place of the timer, and the
// context check after it still applies.
func (client Client) wait(ctx context.Context, duration time.Duration) error {
	if client.sleep != nil {
		client.sleep(duration)
		return ctx.Err()
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (client Client) sendOnce(method, endpoint, contentType string, query url.Values, body []byte) ([]byte, error) {
	transport, canSendHeaders := client.transport.(resources.HeaderClient)
	if client.source == "" || !canSendHeaders {
		return client.transport.MakeRequest(client.accessToken, method, endpoint, contentType, query, body, false)
	}
	headers := http.Header{}
	headers.Set(SyncSourceHeader, client.source)
	return transport.MakeRequestWithHeaders(client.accessToken, method, endpoint, contentType, query, body, false, headers)
}

// Page is one server-filtered page of catalog items.
type Page[T any] struct {
	Items      []T `json:"items"`
	TotalCount int `json:"totalCount"`
}

// mutation describes one write request. The action, resource, and key name
// the write in error messages, for example `create config variation "x"`.
type mutation struct {
	method   string
	action   string
	resource string
	key      string
	body     any
}

// read sends a GET request. If the request fails, the error starts with the
// description and suggests a fix when the resource does not exist in projectKey.
func (client Client) read(description, projectKey string, query url.Values, path ...string) ([]byte, error) {
	endpoint, err := client.endpoint(path...)
	if err != nil {
		return nil, err
	}
	response, err := client.send(http.MethodGet, endpoint, "", query, nil)
	if err != nil {
		return nil, contextualAPIError(err, description, projectKey)
	}
	return response, nil
}

// mutate sends one JSON write request. The returned error records whether
// the write can have succeeded without a response.
func (client Client) mutate(request mutation, path ...string) ([]byte, error) {
	body, err := json.Marshal(request.body)
	if err != nil {
		return nil, fmt.Errorf("encode %s %q: %w", request.resource, request.key, err)
	}
	endpoint, err := client.endpoint(path...)
	if err != nil {
		return nil, err
	}
	response, err := client.send(request.method, endpoint, "application/json", nil, body)
	if err != nil {
		return nil, newMutationError(request.action, request.resource, request.key, err)
	}
	return response, nil
}

func (client Client) endpoint(path ...string) (string, error) {
	endpoint, err := url.JoinPath(client.baseURI, path...)
	if err != nil {
		return "", fmt.Errorf("build API endpoint: %w", err)
	}
	return endpoint, nil
}

// projectPath returns the path of a resource in one project.
func projectPath(projectKey string, path ...string) []string {
	return append([]string{"api/v2/projects", projectKey}, path...)
}

// pageQuery returns the query values for one catalog page.
func pageQuery(limit, offset int) url.Values {
	return url.Values{"limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(offset)}}
}

// decodeJSON decodes one response. The description names the response in errors.
func decodeJSON[T any](data []byte, description string) (T, error) {
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		return value, fmt.Errorf("decode %s: %w", description, err)
	}
	return value, nil
}
