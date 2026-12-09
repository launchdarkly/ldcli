package envvars

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	// MaxKeyLength is the maximum length of a variable key.
	MaxKeyLength = 256

	// MaxValueBytes is the maximum size of a variable value.
	MaxValueBytes = 64 * 1024
)

var keyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidateKey returns an error if the key is not a valid variable key. A key
// must be a valid shell variable name, and it must not start with LD_ in any
// case, because ldcli reads LD_ variables for its own configuration.
func ValidateKey(key string) error {
	if len(key) > MaxKeyLength {
		return fmt.Errorf("the key is longer than %d characters", MaxKeyLength)
	}
	if !keyPattern.MatchString(key) {
		return fmt.Errorf("%q is not a valid key. A key must start with a letter or _ and contain only letters, digits, and _", key)
	}
	if strings.HasPrefix(strings.ToUpper(key), "LD_") {
		return fmt.Errorf("%q is not a valid key. Keys that start with LD_ are reserved for LaunchDarkly tools", key)
	}
	return nil
}

// ValidateValue returns an error if the value is not a valid variable value.
// The error never contains the value.
func ValidateValue(value string) error {
	if len(value) > MaxValueBytes {
		return fmt.Errorf("the value is larger than %d KiB", MaxValueBytes/1024)
	}
	if strings.ContainsRune(value, 0) {
		return errors.New("the value contains a NUL character")
	}
	if !utf8.ValidString(value) {
		return errors.New("the value is not valid UTF-8 text")
	}
	return nil
}

// ValidateKind returns an error if the kind is not plain, sensitive, or secret.
func ValidateKind(kind string) error {
	switch kind {
	case KindPlain, KindSensitive, KindSecret:
		return nil
	}
	return fmt.Errorf("%q is not a valid kind. Use plain, sensitive, or secret", kind)
}
