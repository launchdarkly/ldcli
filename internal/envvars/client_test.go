package envvars

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/internal/resources"
)

func TestParseBaseURI(t *testing.T) {
	tests := map[string]struct {
		uri     string
		wantErr string
	}{
		"https":                   {uri: "https://app.launchdarkly.com"},
		"https with trailing /":   {uri: "https://app.launchdarkly.com/"},
		"http localhost":          {uri: "http://localhost:3000"},
		"http 127.0.0.1":          {uri: "http://127.0.0.1:3000"},
		"http ::1":                {uri: "http://[::1]:3000"},
		"http remote host":        {uri: "http://app.launchdarkly.com", wantErr: "must use HTTPS"},
		"http host like loopback": {uri: "http://localhost.example.com", wantErr: "must use HTTPS"},
		"other scheme":            {uri: "ftp://app.launchdarkly.com", wantErr: "must use HTTPS"},
		"no host":                 {uri: "app.launchdarkly.com", wantErr: "not a valid URL"},
		"user info":               {uri: "https://user:pass@app.launchdarkly.com", wantErr: "must not contain"},
		"query":                   {uri: "https://app.launchdarkly.com?x=1", wantErr: "must not contain"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := ParseBaseURI(tt.uri)
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestNewClientRequiresAccessToken(t *testing.T) {
	_, err := NewClient("https://app.launchdarkly.com", "", "test")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no access token")
}

func newTestClient(t *testing.T, handler http.HandlerFunc, opts ...Option) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c, err := NewClient(server.URL, "test-token", "test-version", opts...)
	require.NoError(t, err)
	return c
}

func TestDoSendsHeaders(t *testing.T) {
	var got http.Header
	var gotPath string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		gotPath = r.URL.EscapedPath()
		_, _ = w.Write([]byte(`{"items":[]}`))
	})

	var out struct {
		Items []Variable `json:"items"`
	}
	status, err := c.do(context.Background(), http.MethodGet, c.environmentPath("my proj", "prod/x", "variables"), nil, &out)

	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "test-token", got.Get("Authorization"))
	assert.Equal(t, resources.APIVersion, got.Get("LD-API-Version"))
	assert.Equal(t, "launchdarkly-cli/vtest-version", got.Get("User-Agent"))
	assert.Equal(t, "/api/v2/projects/my%20proj/environments/prod%2Fx/variables", gotPath)
}

func TestRevealSendsJSONContentType(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		assert.Equal(t, int64(0), r.ContentLength)
		_, _ = w.Write([]byte(`{"key":"API_KEY","value":"synthetic"}`))
	})

	_, err := c.Reveal(context.Background(), "demo", "production", "API_KEY")
	require.NoError(t, err)
}

func TestDoRefusesRedirects(t *testing.T) {
	var redirectTargetCalled bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectTargetCalled = true
	}))
	defer target.Close()

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
	})

	_, err := c.do(context.Background(), http.MethodPost, c.environmentPath("p", "e", "resolved-variables"), nil, nil)

	require.Error(t, err)
	var apiErr *APIError
	require.True(t, errors.As(err, &apiErr))
	assert.Equal(t, http.StatusFound, apiErr.StatusCode)
	assert.Contains(t, err.Error(), "does not follow redirects")
	assert.NotContains(t, err.Error(), target.URL)
	assert.False(t, redirectTargetCalled)
}

func TestDoErrorNeverShowsBody(t *testing.T) {
	const value = "postgres://user:hunter2@db"
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":"invalid_request","message":"bad value ` + value + `"}`))
	})

	_, err := c.do(context.Background(), http.MethodPut, c.environmentPath("p", "e", "variables", "K"), map[string]string{"value": value}, nil)

	require.Error(t, err)
	assert.Equal(t, "LaunchDarkly returned HTTP 400 (invalid_request)", err.Error())
	assert.NotContains(t, err.Error(), "hunter2")
}

func TestDoErrorDropsUnsafeCode(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"secret value here","message":"x"}`))
	})

	_, err := c.do(context.Background(), http.MethodGet, c.environmentPath("p", "e", "variables"), nil, nil)

	require.Error(t, err)
	assert.True(t, strings.HasPrefix(err.Error(), "LaunchDarkly returned HTTP 403: "))
	assert.NotContains(t, err.Error(), "secret value")
}

func TestDoCapsResponseSize(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("a", 100)))
	}, WithMaxResponseBytes(10))

	_, err := c.do(context.Background(), http.MethodGet, c.environmentPath("p", "e", "variables"), nil, nil)

	assert.ErrorIs(t, err, ErrResponseTooLarge)
}

func TestDoInvalidJSONDoesNotShowBody(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items": "hunter2`))
	})

	var out struct {
		Items []Variable `json:"items"`
	}
	_, err := c.do(context.Background(), http.MethodGet, c.environmentPath("p", "e", "variables"), nil, &out)

	require.Error(t, err)
	assert.NotContains(t, err.Error(), "hunter2")
}

func TestDoTimesOut(t *testing.T) {
	release := make(chan struct{})
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		<-release
	}, WithTimeout(50*time.Millisecond))
	defer close(release)

	_, err := c.do(context.Background(), http.MethodGet, c.environmentPath("p", "e", "variables"), nil, nil)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "timed out")
}
