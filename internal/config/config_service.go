package config

import (
	"net/http"
	"net/url"

	errs "github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/resources"
)

type Service struct {
	client resources.Client
}

func NewService(client resources.Client) Service {
	return Service{
		client: client,
	}
}

// VerifyAccessToken is true if the given access token is valid to make API requests.
func (s Service) VerifyAccessToken(accessToken string, baseURI string) bool {
	path, _ := url.JoinPath(baseURI, "api/v2/account")

	_, err := s.client.MakeRequest(accessToken, "HEAD", path, "application/json", nil, nil, false)

	return err == nil
}

// IsAccessTokenRejected is true if the API answers 401 for the given access token. The API gives a 401
// for a token that is expired, deleted, or unknown. Any other failure, such as a network error, is false.
func (s Service) IsAccessTokenRejected(accessToken string, baseURI string) bool {
	path, _ := url.JoinPath(baseURI, "api/v2/account")

	_, err := s.client.MakeRequest(accessToken, "HEAD", path, "application/json", nil, nil, false)

	return errs.HasStatusCode(err, http.StatusUnauthorized)
}
