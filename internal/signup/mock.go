package signup

import "github.com/stretchr/testify/mock"

// MockClient is a Client for tests.
type MockClient struct {
	mock.Mock
}

var _ Client = &MockClient{}

func (c *MockClient) Start(baseURI string, input StartInput) error {
	args := c.Called(baseURI, input)

	return args.Error(0)
}

func (c *MockClient) Verify(baseURI string, input VerifyInput) (VerifyResult, error) {
	args := c.Called(baseURI, input)

	return args.Get(0).(VerifyResult), args.Error(1)
}

func (c *MockClient) CreatePending(baseURI string, input PendingInput) (PendingAccount, error) {
	args := c.Called(baseURI, input)

	return args.Get(0).(PendingAccount), args.Error(1)
}

// ClaimStart takes Return(err) or Return(ClaimStartResult, err).
func (c *MockClient) ClaimStart(baseURI, accessToken string, input ClaimStartInput) (ClaimStartResult, error) {
	args := c.Called(baseURI, accessToken, input)
	if len(args) == 1 {
		return ClaimStartResult{}, args.Error(0)
	}

	return args.Get(0).(ClaimStartResult), args.Error(1)
}

func (c *MockClient) ClaimVerify(baseURI, accessToken string, input ClaimVerifyInput) (Account, error) {
	args := c.Called(baseURI, accessToken, input)

	return args.Get(0).(Account), args.Error(1)
}

func (c *MockClient) NewClaimLink(baseURI, accessToken string) (ClaimLink, error) {
	args := c.Called(baseURI, accessToken)

	return args.Get(0).(ClaimLink), args.Error(1)
}

func (c *MockClient) ClaimStatus(baseURI, accessToken string) (ClaimStatus, error) {
	args := c.Called(baseURI, accessToken)

	return args.Get(0).(ClaimStatus), args.Error(1)
}

func (c *MockClient) CheckToken(baseURI, accessToken string) error {
	args := c.Called(baseURI, accessToken)

	return args.Error(0)
}
