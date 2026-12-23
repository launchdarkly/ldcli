package errors_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	ldapi "github.com/launchdarkly/api-client-go/v24"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errs "github.com/launchdarkly/ldcli/internal/errors"
)

func TestAPIError(t *testing.T) {
	t.Run("with a 400 error has a JSON response", func(t *testing.T) {
		underlying := errs.NewAPIError(
			[]byte(`{"code":"conflict","message":"an error"}`),
			errors.New("400 an error"),
			[]string{},
		)

		err := errs.NewLDAPIError(underlying)

		require.Error(t, err)
		assert.JSONEq(t, `{"code": "conflict", "message": "an error"}`, err.Error())
	})

	t.Run("with a 401 error has a JSON response", func(t *testing.T) {
		rep := ldapi.UnauthorizedErrorRep{}
		repBytes, err := json.Marshal(rep)
		require.NoError(t, err)
		underlying := errs.NewAPIError(
			repBytes,
			errors.New("401 Unauthorized"),
			[]string{},
		)

		err = errs.NewLDAPIError(underlying)

		require.Error(t, err)
		assert.JSONEq(t, `{"code": "unauthorized", "message": "You do not have access to perform this action"}`, err.Error())
	})

	t.Run("a 401 body with its own code keeps the code and the message", func(t *testing.T) {
		underlying := errs.NewAPIError(
			[]byte(`{"code":"pending_account_claimed","message":"This account was claimed. Run `+"`ldcli login`"+`."}`),
			errors.New("401 Unauthorized"),
			[]string{},
		)

		err := errs.NewLDAPIError(underlying)

		require.Error(t, err)
		assert.JSONEq(t, `{"code":"pending_account_claimed","message":"This account was claimed. Run `+"`ldcli login`"+`."}`, err.Error())
	})

	t.Run("with a 403 error has a JSON response", func(t *testing.T) {
		underlying := errs.NewAPIError(
			[]byte(`{"code": "forbidden", "message": "an error"}`),
			errors.New("403 Forbidden"),
			[]string{},
		)

		err := errs.NewLDAPIError(underlying)

		require.Error(t, err)
		assert.JSONEq(t, `{"code": "forbidden", "message": "an error"}`, err.Error())
	})
}

func TestStatusError(t *testing.T) {
	t.Run("keeps the message and the status code", func(t *testing.T) {
		err := errs.NewStatusError(401, `{"code":"unauthorized"}`)

		assert.EqualError(t, err, `{"code":"unauthorized"}`)
		assert.True(t, errs.HasStatusCode(err, 401))
		assert.False(t, errs.HasStatusCode(err, 403))
	})

	t.Run("is still an Error", func(t *testing.T) {
		err := errs.NewStatusError(500, "boom")

		assert.ErrorAs(t, err, &errs.Error{})
		assert.ErrorIs(t, err, errs.Error{})
	})

	t.Run("finds the status code in a wrapped error", func(t *testing.T) {
		err := fmt.Errorf("outer: %w", errs.NewStatusError(401, "boom"))

		assert.True(t, errs.HasStatusCode(err, 401))
	})

	t.Run("has no status code for other errors", func(t *testing.T) {
		assert.False(t, errs.HasStatusCode(errs.NewError("boom"), 401))
		assert.False(t, errs.HasStatusCode(errors.New("boom"), 401))
		assert.False(t, errs.HasStatusCode(nil, 401))
	})
}
