package scan

import (
	"fmt"
	"os"

	"github.com/pkg/browser"
	"github.com/spf13/cobra"

	"github.com/launchdarkly/ldcli/internal/scan/output"
	"github.com/launchdarkly/ldcli/internal/scan/page"
)

const (
	openFlag = "open"
	htmlFlag = "html"
)

func writePage(cmd *cobra.Command, rep output.ScanReport, out string, open bool) error {
	file, err := createPage(out)
	if err != nil {
		return err
	}
	if err := page.Write(file, rep); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	fmt.Fprintln(cmd.ErrOrStderr(), "Wrote", file.Name())
	if open {
		return browser.OpenFile(file.Name())
	}
	return nil
}

func createPage(path string) (*os.File, error) {
	if path == "" {
		return os.CreateTemp("", "ldcli-scan-*.html")
	}
	return os.Create(path)
}
