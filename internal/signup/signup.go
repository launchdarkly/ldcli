// Package signup calls the LaunchDarkly routes that create and claim an account from the CLI.
//
// The signup and pending-account routes are unauthenticated. The claim routes
// use the access token of the pending account. The server returns 404 for the
// routes while their flag (enable-cli-signup or enable-cli-pending-accounts) is
// off, or when the server is older than the routes.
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
	StartPath       = "/internal/account/cli-signup"
	VerifyPath      = "/internal/account/cli-signup/verify"
	PendingPath     = "/internal/account/cli-pending"
	ClaimStartPath  = "/internal/account/cli-claim"
	ClaimVerifyPath = "/internal/account/cli-claim/verify"
	// ClaimLinkPath makes a new claim link for a pending account (decision 13).
	ClaimLinkPath = "/internal/account/cli-pending/claim-link"
	// ClaimStatusPath tells if a pending account is pending, claimed or expired (decision 14).
	ClaimStatusPath = "/internal/account/cli-pending/status"
	// CallerIdentityPath is the route that ldcli login also uses to find if
	// LaunchDarkly accepts an access token.
	CallerIdentityPath = "/api/v2/caller-identity"
)

// Values of the state field of the claim status response.
const (
	StatePending = "pending"
	StateClaimed = "claimed"
	StateExpired = "expired"
)

// Values of the outcome field in a 2xx response of the verify route.
const (
	OutcomeAccountCreated = "account_created"
	// OutcomeDomainMatch means that an account with the same email domain exists.
	// The server created nothing. The response has a joinUrl. The code stays
	// valid, so the CLI can send it again with newAccount.
	OutcomeDomainMatch = "domain_match"
	// OutcomeClaimed is the outcome of a claim verify request that claimed the account.
	OutcomeClaimed = "claimed"
)

// Error codes that the routes can return. The CLI gives a next step for each one.
const (
	// CodeTrialLimit (403) means that the email address has too many trial accounts.
	CodeTrialLimit = "trial_limit_reached"
	// CodeTrialLimitOld is the code that the first version of gonfalon #85082 sent
	// for the trial limit. IsTrialLimit accepts it too.
	CodeTrialLimitOld = "trial_account_limit"
	// CodeInvalidCode (400) means that the code is wrong. The body also has attemptsRemaining.
	CodeInvalidCode = "invalid_code"
	// CodeCodeExpired (400) means that the code expired.
	CodeCodeExpired = "code_expired"
	// CodeMaxAttempts (400) means that the person used all the attempts for this code.
	CodeMaxAttempts = "max_attempts"
	// CodeAccountExists (409) means that the email address already has an account.
	CodeAccountExists = "account_exists"
	// CodeSSOEnforced (409) means that the email domain belongs to a team that uses SSO.
	CodeSSOEnforced = "sso_enforced"
	// CodeRateLimited (429) means that the server got too many requests.
	CodeRateLimited = "rate_limited"
	// CodeAlreadyClaimed means that somebody claimed the pending account already.
	CodeAlreadyClaimed = "already_claimed"
	// CodePendingClaimed (401) means that somebody claimed the pending
	// account, so the server revoked its token. Run ldcli login.
	CodePendingClaimed = "pending_account_claimed"
	// CodeExpired (410) is the code of the claim-link route for an expired
	// pending account. The claim routes send CodePendingExpired.
	CodeExpired = "expired"
	// CodePendingExpired (410) means that the pending account expired.
	CodePendingExpired = "pending_account_expired"
	// CodeUnauthorized (401) means that the token is not the token of a pending account.
	CodeUnauthorized = "unauthorized"
	// CodeServiceUnavailable (503) means that the server cannot create a pending account now.
	CodeServiceUnavailable = "service_unavailable"
)

// IsTrialLimit reports whether code is a trial-limit code.
func IsTrialLimit(code string) bool {
	return code == CodeTrialLimit || code == CodeTrialLimitOld
}

// IsCodeError returns true for the codes of a verify-code 400 response.
// Older servers send no code for these errors.
func IsCodeError(code string) bool {
	return code == CodeInvalidCode || code == CodeCodeExpired || code == CodeMaxAttempts
}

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
	Key          string `json:"key"`
	Name         string `json:"name,omitempty"`
	ClientSideID string `json:"clientSideId,omitempty"`
}

// Account is the result of a verify request that created an account.
type Account struct {
	AccessToken      string        `json:"accessToken"`
	AccountID        string        `json:"accountId"`
	ProjectKey       string        `json:"projectKey"`
	Environments     []Environment `json:"environments"`
	PasswordResetURL string        `json:"passwordResetUrl,omitempty"`
	// Credentials and Cleanup come only from claim verify. Credentials are the
	// keys of the default project, and Cleanup is what the claim removed.
	Credentials []Credential `json:"credentials,omitempty"`
	Cleanup     *Cleanup     `json:"cleanup,omitempty"`
}

// Credential tells which keys an environment has. It never has a key.
type Credential struct {
	ProjectKey          string `json:"projectKey"`
	EnvironmentKey      string `json:"environmentKey"`
	EnvironmentName     string `json:"environmentName,omitempty"`
	ClientSideID        string `json:"clientSideId,omitempty"`
	HasSDKKey           bool   `json:"hasSdkKey"`
	HasMobileKey        bool   `json:"hasMobileKey"`
	RotateSDKKeyPath    string `json:"rotateSdkKeyPath,omitempty"`
	RotateMobileKeyPath string `json:"rotateMobileKeyPath,omitempty"`
	// CreatedWhilePending is true if the keys existed before the claim, so
	// the agent that created the pending account can have them.
	CreatedWhilePending bool `json:"createdWhilePending"`
}

// Cleanup counts what a claim removed from the account.
type Cleanup struct {
	AccessTokensRevoked int `json:"accessTokensRevoked"`
	MembersRemoved      int `json:"membersRemoved"`
	WebhooksRemoved     int `json:"webhooksRemoved"`
}

// VerifyResult is the result of a verify request. Exactly one of Account and
// JoinURL is set. JoinURL is set when the email domain matches an existing account.
type VerifyResult struct {
	Account *Account
	JoinURL string
}

// PendingInput is the body of the pending-account request.
type PendingInput struct {
	DeviceName string `json:"deviceName"`
}

// PendingAccount is the result of a pending-account request.
type PendingAccount struct {
	AccessToken string `json:"accessToken"`
	// SDKKey is the server-side SDK key of the test environment.
	SDKKey   string `json:"sdkKey"`
	ClaimURL string `json:"claimUrl"`
	// ExpiresAt is an RFC 3339 time. LaunchDarkly deletes the account then unless somebody claims it.
	ExpiresAt string `json:"expiresAt"`
	// ClaimLinkExpiresAt is an RFC 3339 time. The claim link stops working
	// then. Older servers do not send it, and then it is empty.
	ClaimLinkExpiresAt string        `json:"claimLinkExpiresAt,omitempty"`
	AccountID          string        `json:"accountId"`
	ProjectKey         string        `json:"projectKey"`
	Environments       []Environment `json:"environments"`
}

// ClaimLink is a new claim link for a pending account.
type ClaimLink struct {
	ClaimURL string `json:"claimUrl"`
	// ClaimLinkExpiresAt and AccountExpiresAt are RFC 3339 times.
	ClaimLinkExpiresAt string `json:"claimLinkExpiresAt"`
	AccountExpiresAt   string `json:"accountExpiresAt"`
}

// ClaimStatus is the state of a pending account.
type ClaimStatus struct {
	State string `json:"state"`
	// AccountExpiresAt and ClaimLinkExpiresAt are RFC 3339 times, for the pending state.
	AccountExpiresAt   string `json:"accountExpiresAt,omitempty"`
	ClaimLinkExpiresAt string `json:"claimLinkExpiresAt,omitempty"`
	// ClaimedAt is an RFC 3339 time, for the claimed state.
	ClaimedAt string `json:"claimedAt,omitempty"`
}

// ClaimStartResult is the result of a claim start request. A claim start
// makes a new claim link and stops the old one. The server can send the new
// claim link and its expiry. An older server sends neither.
type ClaimStartResult struct {
	ClaimURL           string `json:"claimUrl,omitempty"`
	ClaimLinkExpiresAt string `json:"claimLinkExpiresAt,omitempty"`
	AccountExpiresAt   string `json:"accountExpiresAt,omitempty"`
}

// ClaimStartInput is the body of the claim start request.
type ClaimStartInput struct {
	Email      string `json:"email"`
	DeviceName string `json:"deviceName"`
}

// ClaimVerifyInput is the body of the claim verify request.
type ClaimVerifyInput struct {
	Email      string `json:"email"`
	Code       string `json:"code"`
	DeviceName string `json:"deviceName"`
}

// APIError is an error response from a CLI signup route.
type APIError struct {
	StatusCode int
	// Code can be empty for the code errors of the verify route, for example a
	// wrong code. Newer servers send invalid_code, code_expired or max_attempts.
	Code    string
	Message string
	// AttemptsRemaining is set for a wrong code and for too many attempts.
	AttemptsRemaining *int
	// RetryAfter is the Retry-After header of a 429 response, if it has one.
	RetryAfter string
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

// Client calls the CLI signup and claim routes.
type Client interface {
	// Start asks the server to send a six-digit code to the email address.
	Start(baseURI string, input StartInput) error
	// Verify sends the code. If the code is correct, the server creates the account.
	Verify(baseURI string, input VerifyInput) (VerifyResult, error)
	// CreatePending creates a pending account with no email address.
	CreatePending(baseURI string, input PendingInput) (PendingAccount, error)
	// ClaimStart asks the server to send a six-digit code to the email address.
	// The access token is the token of the pending account.
	ClaimStart(baseURI, accessToken string, input ClaimStartInput) (ClaimStartResult, error)
	// ClaimVerify sends the code. If the code is correct, the person with the
	// email address owns the account, and the server returns a new access token.
	ClaimVerify(baseURI, accessToken string, input ClaimVerifyInput) (Account, error)
	// NewClaimLink makes a new claim link for the pending account of the
	// access token. The server stops the old claim link.
	NewClaimLink(baseURI, accessToken string) (ClaimLink, error)
	// ClaimStatus tells if the pending account of the access token is still pending.
	// The token of a claimed account gets the state claimed. The old pending
	// token of a claimed account gives an APIError with CodePendingClaimed. An
	// older server gives CodeAlreadyClaimed (409) to the token of a claimed
	// account. An expired account gives an APIError with status 410.
	ClaimStatus(baseURI, accessToken string) (ClaimStatus, error)
	// CheckToken returns nil if LaunchDarkly accepts the access token.
	// Otherwise it returns an APIError, or another error for a network problem.
	CheckToken(baseURI, accessToken string) error
}

type client struct {
	http resources.Client
}

// NewClient returns a Client that sends requests with the given HTTP client.
func NewClient(httpClient resources.Client) Client {
	return client{http: httpClient}
}

func (c client) Start(baseURI string, input StartInput) error {
	_, err := c.post(baseURI, StartPath, input)
	return err
}

func (c client) Verify(baseURI string, input VerifyInput) (VerifyResult, error) {
	body, err := c.post(baseURI, VerifyPath, input)
	if err != nil {
		return VerifyResult{}, err
	}

	return parseVerify(baseURI, body)
}

// parseVerify reads a 2xx response of a verify route.
func parseVerify(baseURI string, body []byte) (VerifyResult, error) {
	var res struct {
		Account
		Outcome string `json:"outcome"`
		JoinURL string `json:"joinUrl"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return VerifyResult{}, fmt.Errorf("could not read the signup response: %w", err)
	}
	if res.Outcome == OutcomeDomainMatch {
		if res.JoinURL == "" {
			return VerifyResult{}, stderrors.New("the signup response has no join link")
		}
		return VerifyResult{JoinURL: absoluteURL(baseURI, res.JoinURL)}, nil
	}
	if res.AccessToken == "" {
		return VerifyResult{}, stderrors.New("the signup response has no access token")
	}
	account := res.Account

	return VerifyResult{Account: &account}, nil
}

// absoluteURL makes a path such as /welcome/<token> absolute with the base URI.
// It returns an absolute URL as it is.
func absoluteURL(baseURI, ref string) string {
	base, err := url.Parse(baseURI)
	if err != nil {
		return ref
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ref
	}

	return base.ResolveReference(r).String()
}

func (c client) CreatePending(baseURI string, input PendingInput) (PendingAccount, error) {
	body, err := c.post(baseURI, PendingPath, input)
	if err != nil {
		return PendingAccount{}, err
	}

	var res PendingAccount
	if err := json.Unmarshal(body, &res); err != nil {
		return PendingAccount{}, fmt.Errorf("could not read the pending account response: %w", err)
	}
	if res.AccessToken == "" {
		return PendingAccount{}, stderrors.New("the pending account response has no access token")
	}

	return res, nil
}

func (c client) ClaimStart(baseURI, accessToken string, input ClaimStartInput) (ClaimStartResult, error) {
	body, err := c.postWithToken(baseURI, ClaimStartPath, accessToken, input)
	if err != nil {
		return ClaimStartResult{}, err
	}

	// The claim start already worked, so a body that is not JSON is not an error.
	var res ClaimStartResult
	_ = json.Unmarshal(body, &res)
	if res.ClaimURL != "" {
		res.ClaimURL = absoluteURL(baseURI, res.ClaimURL)
	}

	return res, nil
}

func (c client) ClaimVerify(baseURI, accessToken string, input ClaimVerifyInput) (Account, error) {
	body, err := c.postWithToken(baseURI, ClaimVerifyPath, accessToken, input)
	if err != nil {
		return Account{}, err
	}

	// The claim verify response has the same shape as the signup verify response.
	res, err := parseVerify(baseURI, body)
	if err != nil {
		return Account{}, err
	}
	if res.Account == nil {
		return Account{}, stderrors.New("the claim response has no access token")
	}

	return *res.Account, nil
}

func (c client) post(baseURI, path string, input interface{}) ([]byte, error) {
	return c.postWithToken(baseURI, path, "", input)
}

// postWithToken sends a POST request. If accessToken is empty, the request has no authorization.
func (c client) postWithToken(baseURI, path, accessToken string, input interface{}) ([]byte, error) {
	endpoint, err := url.JoinPath(baseURI, path)
	if err != nil {
		return nil, fmt.Errorf("could not make the signup URL: %w", err)
	}
	data, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}

	body, err := c.http.MakeRequest(accessToken, http.MethodPost, endpoint, "application/json", nil, data, false)
	if err != nil {
		return nil, toAPIError(err)
	}

	return body, nil
}

func (c client) NewClaimLink(baseURI, accessToken string) (ClaimLink, error) {
	body, err := c.postWithToken(baseURI, ClaimLinkPath, accessToken, struct{}{})
	if err != nil {
		return ClaimLink{}, err
	}

	var res ClaimLink
	if err := json.Unmarshal(body, &res); err != nil {
		return ClaimLink{}, fmt.Errorf("could not read the claim link response: %w", err)
	}
	if res.ClaimURL == "" {
		return ClaimLink{}, stderrors.New("the claim link response has no claim URL")
	}

	return res, nil
}

func (c client) ClaimStatus(baseURI, accessToken string) (ClaimStatus, error) {
	endpoint, err := url.JoinPath(baseURI, ClaimStatusPath)
	if err != nil {
		return ClaimStatus{}, fmt.Errorf("could not make the claim status URL: %w", err)
	}
	body, err := c.http.MakeRequest(accessToken, http.MethodGet, endpoint, "application/json", nil, nil, false)
	if err != nil {
		return ClaimStatus{}, toAPIError(err)
	}

	var res ClaimStatus
	if err := json.Unmarshal(body, &res); err != nil {
		return ClaimStatus{}, fmt.Errorf("could not read the claim status response: %w", err)
	}
	if res.State == "" {
		return ClaimStatus{}, stderrors.New("the claim status response has no state")
	}

	return res, nil
}

func (c client) CheckToken(baseURI, accessToken string) error {
	endpoint, err := url.JoinPath(baseURI, CallerIdentityPath)
	if err != nil {
		return fmt.Errorf("could not make the caller identity URL: %w", err)
	}
	if _, err := c.http.MakeRequest(accessToken, http.MethodGet, endpoint, "application/json", nil, nil, false); err != nil {
		return toAPIError(err)
	}

	return nil
}

// toAPIError reads the JSON error that resources.ResourcesClient returns for a
// status of 400 or more. If the error is not JSON, for example a network error,
// it returns the error unchanged.
func toAPIError(err error) error {
	var body struct {
		StatusCode        int    `json:"statusCode"`
		Code              string `json:"code"`
		Message           string `json:"message"`
		AttemptsRemaining *int   `json:"attemptsRemaining"`
		RetryAfter        string `json:"retryAfter"`
	}
	if jsonErr := json.Unmarshal([]byte(err.Error()), &body); jsonErr != nil || body.StatusCode == 0 {
		return err
	}
	if body.StatusCode == http.StatusNotFound {
		return ErrNotAvailable
	}

	return &APIError{
		StatusCode:        body.StatusCode,
		Code:              body.Code,
		Message:           body.Message,
		AttemptsRemaining: body.AttemptsRemaining,
		RetryAfter:        body.RetryAfter,
	}
}
