package page

import (
	"bytes"
	"strings"
	"testing"

	"github.com/launchdarkly/ldcli/internal/scan/api"
	"github.com/launchdarkly/ldcli/internal/scan/output"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteEmbedsTheScan(t *testing.T) {
	var out bytes.Buffer
	since := "2026-06-04"
	rep := output.ScanReport{ProjectKey: "default", Flags: []output.Flag{{
		FlagKey: "enable-</script><b>", CallSites: []output.Site{},
		Live: &api.State{Found: true, Status: api.StatusStuck, Since: since},
	}}}
	require.NoError(t, Write(&out, rep))

	page := out.String()
	assert.NotContains(t, page, dataPlaceholder)
	assert.Equal(t, 2, strings.Count(page, "</script>"), "a flag key must not close the data script")
	assert.Contains(t, page, `"status":"stuck"`)
	assert.Contains(t, page, `"since":"2026-06-04"`)
}
