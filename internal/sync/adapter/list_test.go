package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncdomain "github.com/launchdarkly/ldcli/internal/sync"
)

// The select of a listed resource parses back to the resource with the path
// parser, so the listed command works, when the id holds a quote, a
// backslash, a control character, or a character that HTML escapes.
func TestListedSelectorParsesBackToTheSameID(t *testing.T) {
	for _, id := range []string{
		"plain",
		"say \"hi\"",
		"back\\slash",
		"bell\x01char",
		"tab\tand\nnewline",
		"<html> & 'quotes'",
		"caf\u00e9 \U0001F600",
	} {
		// A string constant is a resource whose value is the string.
		constant := Resource(id, nil)
		constant.Value = "Be brief."
		root := Collections(map[string][]*Node{"constants": {constant}})
		lister := lister{kind: syncdomain.KindVariation, primary: Document{Path: "texts.py"}}

		item, ok := lister.resource("constants", constant)
		require.True(t, ok, id)
		require.NoError(t, ParsePath(item.Select), item.Select)
		selected, err := root.Resolve(item.Select)
		require.NoError(t, err, item.Select)
		assert.Same(t, constant, selected, item.Select)
		assert.Equal(t, id, selected.Fields["id"].Value, item.Select)
	}
}
