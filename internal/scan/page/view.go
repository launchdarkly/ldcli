package page

import (
	_ "embed"
	"encoding/json"
	"io"
	"strings"

	"github.com/launchdarkly/ldcli/internal/scan/output"
)

//go:embed page.html
var page string

const dataPlaceholder = "__SCAN_DATA__"

func Write(w io.Writer, rep output.ScanReport) error {
	data, err := json.Marshal(rep)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, strings.Replace(page, dataPlaceholder, string(data), 1))
	return err
}
