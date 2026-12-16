package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	lderrors "github.com/launchdarkly/ldcli/internal/errors"
)

// IsNotFound reports whether a LaunchDarkly API error has a 404 status.
func IsNotFound(err error) bool {
	status, ok := responseStatusCode(err)
	return ok && status == http.StatusNotFound
}

// IsConflict reports whether a LaunchDarkly API error has a 409 status.
func IsConflict(err error) bool {
	status, ok := responseStatusCode(err)
	return ok && status == http.StatusConflict
}

// MutationMayHaveSucceeded reports whether a write failed before the client
// received a response with a status code. The write can still have succeeded,
// so the caller must read the resource to find its state.
func MutationMayHaveSucceeded(err error) bool {
	var mutation mutationError
	return errors.As(err, &mutation) && mutation.uncertain
}

type mutationError struct {
	err       error
	uncertain bool
}

func (err mutationError) Error() string { return err.err.Error() }
func (err mutationError) Unwrap() error { return err.err }

// newMutationError adds the write description to err. It also records whether
// the API sent a status code, which is a definite result.
func newMutationError(action, resource, key string, err error) error {
	_, definite := responseStatusCode(err)
	return mutationError{
		err:       contextualAPIError(err, fmt.Sprintf("%s %s %q", action, resource, key), ""),
		uncertain: !definite,
	}
}

// stoppedRetryError is the error of a rate limited request whose retry wait
// ended with the context of the client. Its chain keeps the 429 response,
// which is a definite result, so that a write counts as not applied. It also
// matches the error of the context in errors.Is.
type stoppedRetryError struct {
	response error
	cause    error
}

func (err stoppedRetryError) Error() string {
	return "the command stopped before a retry of the rate limited request: " + err.cause.Error()
}

// Unwrap returns the 429 response.
func (err stoppedRetryError) Unwrap() error { return err.response }

// Is matches the error of the context, such as context.Canceled.
func (err stoppedRetryError) Is(target error) bool { return errors.Is(err.cause, target) }

// contextualAPIError adds a description to an API error. It keeps the
// structured fields of the response. If the resource is not found in
// projectKey, the error suggests a fix.
func contextualAPIError(err error, description, projectKey string) error {
	response, ok := responseError(err)
	if !ok {
		return fmt.Errorf("%s: %w", description, err)
	}

	status, _ := response["statusCode"].(float64)
	message, _ := response["message"].(string)
	switch {
	case int(status) == http.StatusNotFound && projectKey != "":
		response["message"] = description
		response["suggestion"] = fmt.Sprintf("Verify the resource key and that it belongs to project %q.", projectKey)
	case int(status) == http.StatusTooManyRequests:
		response["code"] = "rate_limited"
		response["message"] = description + ": LaunchDarkly rate limited the request, and the retries did not get through"
		if errors.As(err, new(stoppedRetryError)) {
			response["message"] = description + ": LaunchDarkly rate limited the request, and the command stopped before the retry"
		}
		response["suggestion"] = "Wait a moment and run the command again. Sync continues from where it stopped."
	case message != "":
		response["message"] = description + ": " + strings.ReplaceAll(message, "AI config", "config")
	default:
		response["message"] = description
	}
	body, _ := json.Marshal(response)
	return lderrors.NewErrorWrapped(string(body), err)
}

func responseStatusCode(err error) (int, bool) {
	response, ok := responseError(err)
	if !ok {
		return 0, false
	}
	status, ok := response["statusCode"].(float64)
	return int(status), ok && status != 0
}

// responseError finds the JSON response body in an error chain. The resources
// client reports an API failure as an error whose text is the response body.
func responseError(err error) (map[string]any, bool) {
	for current := err; current != nil; current = errors.Unwrap(current) {
		var response map[string]any
		if json.Unmarshal([]byte(current.Error()), &response) == nil && len(response) != 0 {
			return response, true
		}
	}
	return nil, false
}

// IsForbidden reports whether a LaunchDarkly API error has a 403 status.
func IsForbidden(err error) bool {
	status, ok := responseStatusCode(err)
	return ok && status == http.StatusForbidden
}

// ResponseCode returns the machine-readable code of a LaunchDarkly API error
// body, or "" when the body has none.
func ResponseCode(err error) string {
	response, ok := responseError(err)
	if !ok {
		return ""
	}
	code, _ := response["code"].(string)
	return code
}

// IsRateLimited reports whether a LaunchDarkly API error has a 429 status.
func IsRateLimited(err error) bool {
	status, ok := responseStatusCode(err)
	return ok && status == http.StatusTooManyRequests
}

// RetryAfter returns the wait that a rate limited response asked for, from
// its Retry-After header, or false when the response named none.
func RetryAfter(err error) (time.Duration, bool) {
	response, ok := responseError(err)
	if !ok {
		return 0, false
	}
	switch value := response["retryAfter"].(type) {
	case float64:
		return time.Duration(value * float64(time.Second)), value > 0
	case string:
		if seconds, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
			return time.Duration(seconds) * time.Second, seconds > 0
		}
		if at, err := http.ParseTime(value); err == nil {
			return time.Until(at), true
		}
	}
	return 0, false
}

// ResponseDetails returns the code, the message, and the suggestion of a
// LaunchDarkly API error in an error chain, so that a command can report
// them instead of the raw error text.
func ResponseDetails(err error) (code, message, suggestion string, ok bool) {
	response, ok := responseError(err)
	if !ok {
		return "", "", "", false
	}
	code, _ = response["code"].(string)
	message, _ = response["message"].(string)
	suggestion, _ = response["suggestion"].(string)
	return code, message, suggestion, true
}
