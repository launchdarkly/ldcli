package login_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/login"
	"github.com/launchdarkly/ldcli/internal/resources"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type mockClient struct {
	mock.Mock
}

var _ resources.UnauthenticatedClient = &mockClient{}

func (c *mockClient) MakeUnauthenticatedRequest(
	method string,
	path string,
	data []byte,
) ([]byte, error) {
	args := c.Called(method, path, data)

	return args.Get(0).([]byte), args.Error(1)
}

func TestFetchDeviceAuthorization(t *testing.T) {
	baseURI := "http://test.com"
	mockClient := mockClient{}
	mockClient.On(
		"MakeUnauthenticatedRequest",
		"POST",
		"http://test.com/internal/device-authorization",
		[]byte(`{
			"clientId": "test-client-id",
			"deviceName": "local-device"
		}`),
	).Return([]byte(`{
		"deviceCode": "test-device-code",
		"expiresIn": 1,
		"userCode": "0001",
		"verificationUri": "/confirm-auth/test-device-code"
	}`), nil)
	expected := login.DeviceAuthorization{
		DeviceCode:      "test-device-code",
		ExpiresIn:       1,
		UserCode:        "0001",
		VerificationURI: "/confirm-auth/test-device-code",
	}

	result, err := login.FetchDeviceAuthorization(
		&mockClient,
		"test-client-id",
		"local-device",
		baseURI,
	)

	require.NoError(t, err)
	assert.Equal(t, expected, result)
}

func TestFetchToken(t *testing.T) {
	neverExpiresBody, err := json.Marshal(map[string]any{
		"deviceCode":   "test-device-code",
		"neverExpires": true,
	})
	require.NoError(t, err)

	tests := map[string]struct {
		neverExpires bool
		body         []byte
	}{
		"with a token response": {
			body: []byte(`{"deviceCode":"test-device-code"}`),
		},
		"with a token that never expires": {
			neverExpires: true,
			body:         neverExpiresBody,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			mockClient := mockClient{}
			mockClient.On(
				"MakeUnauthenticatedRequest",
				"POST",
				"http://test.com/internal/device-authorization/token",
				tt.body,
			).Return([]byte(`{"accessToken":"test-access-token"}`), nil).Once()

			result, err := login.FetchToken(
				&mockClient,
				"test-device-code",
				"http://test.com",
				time.Microsecond,
				1,
				tt.neverExpires,
			)

			require.NoError(t, err)
			assert.Equal(t, "test-access-token", result)
			mockClient.AssertExpectations(t)
		})
	}
}

func TestFetchToken_WithError(t *testing.T) {
	tests := map[string]struct {
		errCode     string
		expectedErr string
	}{
		"with an authorization pending response": {
			errCode:     "authorization_pending",
			expectedErr: "The request timed out after too many attempts.",
		},
		"with an access denied response": {
			errCode:     "access_denied",
			expectedErr: "Your request has been denied.",
		},
		"with an expired token response": {
			errCode:     "expired_token",
			expectedErr: "Your request has expired. Please try logging in again.",
		},
		"with an expiry required response": {
			errCode:     "expiry_required",
			expectedErr: "Your organization requires CLI tokens to expire. Run ldcli login again without --never-expires.",
		},
		"with an error response": {
			errCode:     "error_code",
			expectedErr: "We cannot complete your request: error message",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			minimalDuration := 1 * time.Microsecond
			minimalAttempts := 1
			neverExpires := tt.errCode == "expiry_required"
			payload := map[string]any{
				"deviceCode": "test-device-code",
			}
			if neverExpires {
				payload["neverExpires"] = true
			}
			input, _ := json.Marshal(payload)
			output, _ := json.Marshal(map[string]string{
				"code":    tt.errCode,
				"message": "error message",
			})
			responseErr := errors.NewError(string(output))
			mockClient := mockClient{}
			mockClient.On(
				"MakeUnauthenticatedRequest",
				"POST",
				"http://test.com/internal/device-authorization/token",
				input,
			).Return([]byte(""), responseErr)

			_, err := login.FetchToken(
				&mockClient,
				"test-device-code",
				"http://test.com",
				minimalDuration,
				minimalAttempts,
				neverExpires,
			)

			assert.EqualError(t, err, tt.expectedErr)
		})
	}
}
