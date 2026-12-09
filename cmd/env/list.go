package env

import (
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	"github.com/launchdarkly/ldcli/internal/envvars"
	"github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/output"
)

func newListCmd(version string) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the variables in an environment",
		Long: `List the variables in an environment.

The command shows the value of plain variables. It shows a mask for sensitive
variables and "(hidden)" for secret variables. LaunchDarkly does not send
those values to this command.`,
		Example: `  ldcli env list --project demo --environment production`,
		Args:    validateArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runList(cmd, version)
		},
	}
}

func runList(cmd *cobra.Command, version string) error {
	t, err := readTarget(cmd)
	if err != nil {
		return err
	}
	client, err := newClient(version)
	if err != nil {
		return err
	}
	items, err := client.List(cmd.Context(), t.project, t.environment)
	if err != nil {
		return errors.NewError(err.Error())
	}

	out := cmd.OutOrStdout()
	if cliflags.GetOutputKind(cmd) != "json" {
		warnFieldsIgnored(cmd)
	}
	if cliflags.GetOutputKind(cmd) == "json" {
		if items == nil {
			items = []envvars.Variable{}
		}
		return writeJSON(cmd, map[string]any{"items": items})
	}

	if len(items) == 0 {
		fmt.Fprintf(out, "No variables in %s. To add one, run:\n  printf 'value' | ldcli env set KEY --kind plain --project %s --environment %s\n", t.environment, t.project, t.environment)
		return nil
	}

	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "KEY\tKIND\tVALUE\tUPDATED")
	for _, v := range items {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", v.Key, v.Kind, displayValue(v), formatTime(v.UpdatedAt))
	}
	return w.Flush()
}

func formatTime(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

// writeJSON writes v as JSON. It keeps only the fields in --fields, if set.
func writeJSON(cmd *cobra.Command, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return errors.NewError("could not encode the output")
	}
	if fields := cliflags.GetFields(cmd); len(fields) > 0 {
		if b, err = output.FilterFields(b, fields); err != nil {
			return errors.NewError("could not encode the output")
		}
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(b))
	return err
}

// displayValue is the text that list shows in the value column.
func displayValue(v envvars.Variable) string {
	switch v.Kind {
	case envvars.KindPlain:
		if v.Value == nil {
			return ""
		}
		if hasControl(*v.Value) {
			return fmt.Sprintf("%q", *v.Value)
		}
		return *v.Value
	case envvars.KindSensitive:
		return "********"
	default:
		return "(hidden)"
	}
}

// hasControl reports whether s has a control character, such as a newline or
// a terminal escape sequence.
func hasControl(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) >= 0
}

// warnFieldsIgnored tells the user that --fields applies only to JSON output.
func warnFieldsIgnored(cmd *cobra.Command) {
	if len(cliflags.GetFields(cmd)) > 0 {
		fmt.Fprintln(cmd.ErrOrStderr(), "note: --fields is only supported with JSON output; ignoring")
	}
}
