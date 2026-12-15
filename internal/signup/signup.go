// Package signup calls the LaunchDarkly routes that create an account from the CLI.
//
// The routes are unauthenticated. The server returns 404 for them while the
// enable-cli-signup flag is off, or when the server is older than the routes.
package signup

import (
	"encoding/json"
	stderrors "errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/launchdarkly/ldcli/internal/resources"
)

// Paths of the CLI signup routes, relative to the base URI.
const (
	StartPath  = "/internal/account/cli-signup"
	VerifyPath = "/internal/account/cli-signup/verify"
)

// Error codes that the verify route can return. The CLI gives a next step for each one.
const (
	// CodeDomainMatch means that an account with the same email domain exists.
	// The server created nothing. The response has a joinUrl.
	CodeDomainMatch = "domain_match"
	// CodeTrialLimit means that the email address has too many trial accounts.
	CodeTrialLimit = "trial_limit_reached"
	// CodeAccountExists means that the email address already has an account.
	CodeAccountExists = "account_exists"
)

// ErrNotAvailable means that the server does not have the CLI signup routes,
// or that the routes are turned off. The server returned 404.
var ErrNotAvailable = stderrors.New("CLI signup is not available on this server")

// StartInput is the body of the start request.
type StartInput struct {
	Email      string `json:"email"`
	DeviceName string `json:"deviceName"`
}

// VerifyInput is the body of the verify request.
type VerifyInput struct {
	Email      string `json:"email"`
	Code       string `json:"code"`
	DeviceName string `json:"deviceName"`
	NewAccount bool   `json:"newAccount"`
}

// Environment is one environment of the new account.
type Environment struct {
	Key  string `json:"key"`
	Name string `json:"name,omitempty"`
}

// Account is the result of a verify request that created an account.
type Account struct {
	AccessToken      string        `json:"accessToken"`
	AccountID        string        `json:"accountId"`
	ProjectKey       string        `json:"projectKey"`
	Environments     []Environment `json:"environments"`
	PasswordResetURL string        `json:"passwordResetUrl,omitempty"`
}

// VerifyResult is the result of a verify request. Exactly one of Account and
// JoinURL is set. JoinURL is set when the email domain matches an existing account.
type VerifyResult struct {
	Account *Account
	JoinURL string
}

// APIError is an error response from a CLI signup route.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
	// JoinURL is set when Code is CodeDomainMatch.
	JoinURL string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Code != "" {
		return e.Code
	}
	return fmt.Sprintf("the server returned status %d", e.StatusCode)
}

// Client calls the CLI signup routes. Stage 2 (pending accounts and claims) can add methods here.
type Client interface {
	// Start asks the server to send a six-digit code to the email address.
	Start(baseURI string, input StartInput) error
	// Verify sends the code. If the code is correct, the server creates the account.
	Verify(baseURI string, input VerifyInput) (VerifyResult, error)
}

type client struct {
	http resources.UnauthenticatedClient
}

// NewClient returns a Client that sends requests with the given HTTP client.
func NewClient(httpClient resources.UnauthenticatedClient) Client {
	return client{http: httpClient}
}

func (c client) Start(baseURI string, input StartInput) error {
	_, err := c.post(baseURI, StartPath, input)
	return err
}

func (c client) Verify(baseURI string, input VerifyInput) (VerifyResult, error) {
	body, err := c.post(baseURI, VerifyPath, input)
	if err != nil {
		var apiErr *APIError
		if stderrors.As(err, &apiErr) && apiErr.Code == CodeDomainMatch && apiErr.JoinURL != "" {
			return VerifyResult{JoinURL: apiErr.JoinURL}, nil
		}
		return VerifyResult{}, err
	}

	var res struct {
		Account
		JoinURL string `json:"joinUrl"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return VerifyResult{}, fmt.Errorf("could not read the signup response: %w", err)
	}
	if res.AccessToken != "" {
		account := res.Account
		return VerifyResult{Account: &account}, nil
	}
	if res.JoinURL != "" {
		return VerifyResult{JoinURL: res.JoinURL}, nil
	}

	return VerifyResult{}, stderrors.New("the signup response has no access token")
}

func (c client) post(baseURI, path string, input interface{}) ([]byte, error) {
	endpoint, err := url.JoinPath(baseURI, path)
	if err != nil {
		return nil, fmt.Errorf("could not make the signup URL: %w", err)
	}
	data, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}

	body, err := c.http.MakeUnauthenticatedRequest(http.MethodPost, endpoint, data)
	if err != nil {
		return nil, toAPIError(err)
	}

	return body, nil
}

// toAPIError reads the JSON error that resources.ResourcesClient returns for a
// status of 400 or more. If the error is not JSON, for example a network error,
// it returns the error unchanged.
func toAPIError(err error) error {
	var body struct {
		StatusCode int    `json:"statusCode"`
		Code       string `json:"code"`
		Message    string `json:"message"`
		JoinURL    string `json:"joinUrl"`
	}
	if jsonErr := json.Unmarshal([]byte(err.Error()), &body); jsonErr != nil || body.StatusCode == 0 {
		return err
	}
	if body.StatusCode == http.StatusNotFound {
		return ErrNotAvailable
	}

	return &APIError{
		StatusCode: body.StatusCode,
		Code:       body.Code,
		Message:    body.Message,
		JoinURL:    body.JoinURL,
	}
}
