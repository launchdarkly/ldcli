// Package envvars is a small HTTP client for the environment variables API in
// LaunchDarkly. The API stores configuration values and secrets for one
// environment.
//
// The client does not use the generic resources client. It does not follow
// redirects, it requires HTTPS for hosts that are not loopback, and it never
// shows a response body in an error. A response body can contain a value.
package envvars

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	// APIVersion is the LaunchDarkly API version that the client sends.
	APIVersion = "20240415"

	// DefaultTimeout is the maximum time for one request.
	DefaultTimeout = 30 * time.Second

	// DefaultMaxResponseBytes is the maximum size of a response body. The API
	// allows 500 variables of 64 KiB each in one environment, and the JSON
	// encoding can make a value larger.
	DefaultMaxResponseBytes int64 = 64 << 20
)

// Kinds of variable.
const (
	KindPlain     = "plain"
	KindSensitive = "sensitive"
	KindSecret    = "secret"
)

// Variable is the metadata of a variable. Value is only set for plain variables.
type Variable struct {
	Key       string  `json:"key"`
	Kind      string  `json:"kind"`
	Value     *string `json:"value,omitempty"`
	Version   int     `json:"version"`
	CreatedAt int64   `json:"createdAt"`
	UpdatedAt int64   `json:"updatedAt"`
}

// ErrResponseTooLarge is the error when a response body is larger than the limit.
var ErrResponseTooLarge = errors.New("the response from LaunchDarkly is too large")

// errCodePattern is the format of an error code that the client can show.
// Other text in the code field is not shown, because it can contain a value.
var errCodePattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// APIError is an error response from LaunchDarkly. It contains only the HTTP
// status and the error code. It never contains the response body.
type APIError struct {
	StatusCode int
	Code       string
}

func (e *APIError) Error() string {
	msg := fmt.Sprintf("LaunchDarkly returned HTTP %d", e.StatusCode)
	if e.Code != "" {
		msg += fmt.Sprintf(" (%s)", e.Code)
	}
	if hint := statusHint(e.StatusCode); hint != "" {
		msg += ": " + hint
	}
	return msg
}

func statusHint(status int) string {
	switch {
	case status >= 300 && status < 400:
		return "ldcli does not follow redirects. Make sure that --base-uri is the correct LaunchDarkly URL"
	case status == http.StatusUnauthorized:
		return "the access token is not valid"
	case status == http.StatusForbidden:
		return "the access token does not have permission for this action in this environment"
	case status == http.StatusNotFound:
		return "the project, environment, or variable does not exist, or environment variables are not turned on for this account"
	case status == http.StatusConflict:
		return "a variable with this key exists with a different kind. You cannot change the kind of a variable"
	case status == http.StatusRequestEntityTooLarge:
		return "the request is too large"
	case status == http.StatusTooManyRequests:
		return "too many requests. Wait and try again"
	}
	return ""
}

// Client calls the environment variables API.
type Client struct {
	baseURL          *url.URL
	accessToken      string
	cliVersion       string
	httpClient       *http.Client
	maxResponseBytes int64
}

// Option changes a Client.
type Option func(*Client)

// WithTimeout sets the maximum time for one request.
func WithTimeout(d time.Duration) Option {
	return func(c *Client) { c.httpClient.Timeout = d }
}

// WithMaxResponseBytes sets the maximum size of a response body.
func WithMaxResponseBytes(n int64) Option {
	return func(c *Client) { c.maxResponseBytes = n }
}

// NewClient makes a Client. The base URI must use HTTPS, unless its host is a
// loopback address such as localhost or 127.0.0.1.
func NewClient(baseURI, accessToken, cliVersion string, opts ...Option) (*Client, error) {
	if accessToken == "" {
		return nil, errors.New("no access token configured. Run `ldcli login` or set LD_ACCESS_TOKEN")
	}
	u, err := ParseBaseURI(baseURI)
	if err != nil {
		return nil, err
	}
	c := &Client{
		baseURL:     u,
		accessToken: accessToken,
		cliVersion:  cliVersion,
		httpClient: &http.Client{
			Timeout: DefaultTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		maxResponseBytes: DefaultMaxResponseBytes,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c, nil
}

// ParseBaseURI checks the base URI and returns it as a URL.
func ParseBaseURI(baseURI string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(baseURI, "/"))
	if err != nil || u.Host == "" {
		return nil, errors.New("base-uri is not a valid URL")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("base-uri must not contain a user name, a query, or a fragment")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !isLoopback(u.Hostname()) {
			return nil, errors.New("base-uri must use HTTPS. Plain HTTP is only allowed for localhost")
		}
	default:
		return nil, errors.New("base-uri must use HTTPS")
	}
	return u, nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// environmentPath returns the API path for an environment, with an optional
// suffix. Each part is escaped.
func (c *Client) environmentPath(projectKey, environmentKey string, suffix ...string) string {
	parts := []string{"api", "v2", "projects", url.PathEscape(projectKey), "environments", url.PathEscape(environmentKey)}
	for _, s := range suffix {
		parts = append(parts, url.PathEscape(s))
	}
	return c.baseURL.String() + "/" + strings.Join(parts, "/")
}

// do sends a request. If out is not nil, do decodes a successful response body into it.
// It returns the HTTP status of a successful response.
func (c *Client) do(ctx context.Context, method, requestURL string, body, out any) (int, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, errors.New("could not encode the request")
		}
		reader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, requestURL, reader)
	if err != nil {
		return 0, errors.New("could not make the request")
	}
	req.Header.Set("Authorization", c.accessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("LD-API-Version", APIVersion)
	req.Header.Set("User-Agent", fmt.Sprintf("launchdarkly-cli/v%s", c.cliVersion))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	res, err := c.httpClient.Do(req)
	if err != nil {
		return 0, requestError(err)
	}
	defer res.Body.Close()

	data, err := io.ReadAll(io.LimitReader(res.Body, c.maxResponseBytes+1))
	if err != nil {
		return 0, errors.New("could not read the response from LaunchDarkly")
	}
	if int64(len(data)) > c.maxResponseBytes {
		return 0, ErrResponseTooLarge
	}

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return 0, &APIError{StatusCode: res.StatusCode, Code: errorCode(data)}
	}

	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return 0, errors.New("could not read the response from LaunchDarkly")
		}
	}
	return res.StatusCode, nil
}

// requestError makes a safe error from a transport error. It keeps the
// method and the URL, which contain only keys, and the cause.
func requestError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if urlErr.Timeout() {
			return errors.New("the request to LaunchDarkly timed out")
		}
		return fmt.Errorf("could not connect to LaunchDarkly: %s", urlErr.Err.Error())
	}
	return errors.New("could not connect to LaunchDarkly")
}

// errorCode returns the code field of an error body, if it has a safe format.
func errorCode(data []byte) string {
	var body struct {
		Code string `json:"code"`
	}
	if json.Unmarshal(data, &body) != nil {
		return ""
	}
	if !errCodePattern.MatchString(body.Code) {
		return ""
	}
	return body.Code
}
