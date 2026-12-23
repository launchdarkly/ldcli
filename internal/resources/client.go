package resources

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/launchdarkly/ldcli/internal/errors"
)

// APIVersion is the LaunchDarkly REST API version sent with non-beta requests, so
// responses don't depend on the default version stored on the caller's access token.
const APIVersion = "20240415"

type UnauthenticatedClient interface {
	MakeUnauthenticatedRequest(
		method string,
		path string,
		data []byte,
	) ([]byte, error)
}

type Client interface {
	UnauthenticatedClient
	MakeRequest(accessToken, method, path, contentType string, query url.Values, data []byte, isBeta bool) ([]byte, error)
}

// HeaderClient is a Client that sends extra headers with one request. The
// extra headers are added after the headers that every request sends, so a
// caller cannot replace the User-Agent or the API version.
type HeaderClient interface {
	Client
	MakeRequestWithHeaders(
		accessToken, method, path, contentType string,
		query url.Values,
		data []byte,
		isBeta bool,
		headers http.Header,
	) ([]byte, error)
}

type ResourcesClient struct {
	cliVersion string
}

var _ HeaderClient = ResourcesClient{}

func NewClient(cliVersion string) ResourcesClient {
	return ResourcesClient{cliVersion: cliVersion}
}

func (c ResourcesClient) MakeUnauthenticatedRequest(
	method string,
	path string,
	data []byte,
) ([]byte, error) {
	return c.MakeRequest("", method, path, "application/json", nil, data, false)
}

func (c ResourcesClient) MakeRequest(
	accessToken, method, path, contentType string,
	query url.Values,
	data []byte,
	isBeta bool,
) ([]byte, error) {
	return c.MakeRequestWithHeaders(accessToken, method, path, contentType, query, data, isBeta, nil)
}

// MakeRequestWithHeaders sends one request with extra headers.
func (c ResourcesClient) MakeRequestWithHeaders(
	accessToken, method, path, contentType string,
	query url.Values,
	data []byte,
	isBeta bool,
	headers http.Header,
) ([]byte, error) {
	client := http.Client{}
	req, _ := http.NewRequest(method, path, bytes.NewReader(data))
	req.Header.Add("Authorization", accessToken)
	req.Header.Add("Content-Type", contentType)
	req.Header.Set("User-Agent", fmt.Sprintf("launchdarkly-cli/v%s", c.cliVersion))
	if isBeta {
		req.Header.Set("LD-API-Version", "beta")
	} else {
		req.Header.Set("LD-API-Version", APIVersion)
	}
	for name, values := range headers {
		for _, value := range values {
			req.Header.Add(name, value)
		}
	}
	req.URL.RawQuery = query.Encode()

	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}

	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	if res.StatusCode < http.StatusBadRequest {
		return body, nil
	}

	var baseURI string
	if parsed, err := url.Parse(path); err == nil && parsed.Scheme != "" {
		baseURI = parsed.Scheme + "://" + parsed.Host
	}

	if len(body) > 0 {
		var errMap map[string]interface{}
		if err := json.Unmarshal(body, &errMap); err != nil {
			errMap = map[string]interface{}{
				"code":       strings.ToLower(strings.ReplaceAll(http.StatusText(res.StatusCode), " ", "_")),
				"message":    string(body),
				"statusCode": res.StatusCode,
			}
		} else {
			if _, exists := errMap["statusCode"]; !exists {
				errMap["statusCode"] = res.StatusCode
			}
		}
		code, _ := errMap["code"].(string)
		if suggestion := errors.SuggestionForError(res.StatusCode, code, baseURI); suggestion != "" {
			errMap["suggestion"] = suggestion
		}
		addRetryAfter(errMap, res)
		body, _ = json.Marshal(errMap)
		return body, errors.NewStatusError(res.StatusCode, string(body))
	}

	errMap := map[string]interface{}{
		"code":       strings.ToLower(strings.ReplaceAll(http.StatusText(res.StatusCode), " ", "_")),
		"message":    http.StatusText(res.StatusCode),
		"statusCode": res.StatusCode,
	}
	if suggestion := errors.SuggestionForStatus(res.StatusCode, baseURI); suggestion != "" {
		errMap["suggestion"] = suggestion
	}
	addRetryAfter(errMap, res)
	resp, _ := json.Marshal(errMap)
	return body, errors.NewStatusError(res.StatusCode, string(resp))
}

// addRetryAfter keeps the Retry-After header of a rate limited response in
// the error body, so that a caller can wait that long before it tries again.
func addRetryAfter(errMap map[string]interface{}, res *http.Response) {
	if res.StatusCode != http.StatusTooManyRequests {
		return
	}
	if retryAfter := res.Header.Get("Retry-After"); retryAfter != "" {
		errMap["retryAfter"] = retryAfter
	}
}
