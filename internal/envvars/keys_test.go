package envvars

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidateKey(t *testing.T) {
	for _, key := range []string{"DATABASE_URL", "_x", "a1", strings.Repeat("A", MaxKeyLength)} {
		assert.NoError(t, ValidateKey(key), key)
	}
	for _, key := range []string{"", "1A", "A-B", "A B", "LD_ACCESS_TOKEN", "ld_x", "Ld_x", strings.Repeat("A", MaxKeyLength+1)} {
		assert.Error(t, ValidateKey(key), key)
	}
}

func TestValidateValue(t *testing.T) {
	assert.NoError(t, ValidateValue(""))
	assert.NoError(t, ValidateValue(strings.Repeat("a", MaxValueBytes)))

	err := ValidateValue(strings.Repeat("a", MaxValueBytes+1))
	assert.Error(t, err)

	err = ValidateValue("hunter2\x00")
	assert.Error(t, err)
	assert.NotContains(t, err.Error(), "hunter2")

	err = ValidateValue("hunter2\xff")
	assert.Error(t, err)
	assert.NotContains(t, err.Error(), "hunter2")
	assert.NoError(t, ValidateValue("héllo wörld"))
}

func TestValidateKind(t *testing.T) {
	for _, kind := range []string{KindPlain, KindSensitive, KindSecret} {
		assert.NoError(t, ValidateKind(kind))
	}
	assert.Error(t, ValidateKind("Secret"))
	assert.Error(t, ValidateKind(""))
}
