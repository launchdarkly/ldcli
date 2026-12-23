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
