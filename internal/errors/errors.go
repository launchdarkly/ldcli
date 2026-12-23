package errors

import (
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/pkg/errors"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
)

var ErrInvalidBaseURI = NewError(fmt.Sprintf("%s is invalid", cliflags.BaseURIFlag))

type Error struct {
	err     error
	message string
}

func (e Error) Error() string {
	return e.message
}

func (e Error) Unwrap() error {
	return e.err
}

func (e Error) Is(err error) bool {
	_, ok := err.(Error)

	return ok
}

func NewError(message string) error {
	return errors.WithStack(Error{
		err:     errors.New(message),
		message: message,
	})
}

// StatusError is an error from an HTTP response that carries the status code.
type StatusError struct {
	StatusCode int
	cause      error
}

func (e StatusError) Error() string {
	return e.cause.Error()
}

func (e StatusError) Unwrap() error {
	return e.cause
}

// NewStatusError returns an Error that also carries the HTTP status code of the response.
func NewStatusError(statusCode int, message string) error {
	return errors.WithStack(StatusError{
		StatusCode: statusCode,
		cause:      NewError(message),
	})
}

// HasStatusCode is true if err comes from an HTTP response with the given status code.
func HasStatusCode(err error, statusCode int) bool {
	var statusErr StatusError

	return errors.As(err, &statusErr) && statusErr.StatusCode == statusCode
}

func NewErrorWrapped(message string, underlying error) error {
	return errors.WithStack(Error{
		err:     underlying,
		message: message,
	})
}

// LDAPIError is an error from the LaunchDarkly API client.
type LDAPIError interface {
	Body() []byte
	Error() string
	Model() interface{}
}

type APIError struct {
	body  []byte
	err   error
	model interface{}
}

func NewAPIError(body []byte, err error, model interface{}) APIError {
	return APIError{
		body:  body,
		err:   err,
		model: model,
	}
}

func (e APIError) Error() string {
	return e.err.Error()
}

func (e APIError) Body() []byte {
	return e.body
}

func (e APIError) Model() interface{} {
	return e.model
}

// NewLDAPIError converts the error returned from API calls to LaunchDarkly to have a
// consistent Error() JSON structure.
func NewLDAPIError(err error) error {
	var apiErr LDAPIError
	ok := errors.As(err, &apiErr)
	if ok {
		// the 401 response does not have a body, so we need to create one for a
		// consistent response. A 401 body with its own code keeps the code, for
		// example pending_account_claimed for the old token of a claimed account.
		if err.Error() == "401 Unauthorized" && !hasErrorCode(apiErr.Body()) {
			errMsg, err := normalizeUnauthorizedJSON()
			if err != nil {
				return err
			}

			return NewError(string(errMsg))
		}

		return NewErrorWrapped(string(apiErr.Body()), apiErr)
	}

	return err
}

// hasErrorCode tells if body is a JSON error with a code.
func hasErrorCode(body []byte) bool {
	var e struct {
		Code string `json:"code"`
	}

	return json.Unmarshal(body, &e) == nil && e.Code != ""
}

func normalizeUnauthorizedJSON() ([]byte, error) {
	e := struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}{
		Code:    "unauthorized",
		Message: "You do not have access to perform this action",
	}
	errMsg, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}

	return errMsg, nil
}

func AccessTokenInvalidErrMessage(baseURI string) string {
	path, _ := url.JoinPath(baseURI, "settings/authorization")

	return fmt.Sprintf("Go to %s to create an access token.", path)
}
