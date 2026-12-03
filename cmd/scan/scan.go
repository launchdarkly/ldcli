package scan

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	cmdAnalytics "github.com/launchdarkly/ldcli/cmd/analytics"
	"github.com/launchdarkly/ldcli/cmd/cliflags"
	resourcescmd "github.com/launchdarkly/ldcli/cmd/resources"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/scan/output"
)

func NewScanCmd(analyticsTrackerFn analytics.TrackerFn) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "scan [dir...]",
		Short: "Find feature flag evaluations in source code",
		Long: `Find where feature flags are evaluated in source code. The scan finds SDK calls,
React hooks, and generated or hand-written wrappers. These commands read code only, unless you pass --live.

With --live, each flag also gets its state from the LaunchDarkly API: the name,
description, tags, maintainer, and the variations that each critical environment serves.
Each flag also gets a status. The status is permanent if the flag is not temporary, and new
if someone created the flag in the last 30 days. Otherwise, the status is removable if every
environment serves one value. A removable flag is never-on if that value is the off variation, and fully-on if
not. The status is stuck if the environments differ and no targeting changed for 30 days.
Otherwise it is active. The status is missing if the project has no flag with that key.
Code that evaluates a missing flag always gets its default value.

With --live, defaultCheck is differs-from-off if a literal code default is not the off variation.
defaultMismatchEnvs lists the environments where this happens.

With --html, the scan writes one HTML page in place of the JSON output. The page has a
row for each flag, with its status and the values that each environment serves. Click a
row to see its call sites. The page contains the data, so you can
share the file. With --open, the scan also opens the page in the browser.

To find your own wrappers, add a .ldcli-scan.yml file to the root of the repository.
It lists the factory functions, the evaluation methods, and where to find definitions outside the scanned directory.

Supports TypeScript, TSX, JavaScript, and Go. If you scan a part of a repository,
the scan also reads the wrapper definitions in the rest of that repository.

To scan more than one repository together, give more than one directory. The calls of a repository resolve
against its own accessor definitions first, then against those of the other repositories.
If part of the code uses another project, pass --project <dir>=<key> for that directory.
The files in that directory then get that project, and --live reads the flags from it.

Each record then has the repository name, from its git origin URL.`,
		Example: `  ldcli scan .
  ldcli scan ~/code/app ~/code/flag-definitions
  ldcli scan . --live
  ldcli scan . --live --env production --env staging
  ldcli scan . --project default --project apps/admin=admin --live
  ldcli scan . --live --open
  ldcli scan ~/code/app ~/code/flag-definitions --live --html flags.html`,
		Args: cobra.ArbitraryArgs,
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			cliflags.DropAccessTokenRequirement(cmd)
			analyticsTrackerFn(
				viper.GetString(cliflags.AccessTokenFlag),
				viper.GetString(cliflags.BaseURIFlag),
				viper.GetBool(cliflags.AnalyticsOptOut),
			).SendCommandRunEvent(cmdAnalytics.CmdRunEventProperties(cmd, "scan", map[string]interface{}{
				"action": cmd.Name(),
			}))
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			opts, err := projectOptions(cmd)
			if err != nil {
				return err
			}
			rep, err := output.ScanDirs(args, opts)
			if err != nil {
				return err
			}
			if on, _ := cmd.Flags().GetBool(liveFlag); on {
				if err := addLive(cmd, &rep); err != nil {
					return err
				}
			}
			htmlOut, _ := cmd.Flags().GetString(htmlFlag)
			open, _ := cmd.Flags().GetBool(openFlag)
			if htmlOut == "" && !open {
				return writeOutput(cmd, rep)
			}
			return writePage(cmd, rep, htmlOut, open)
		},
	}
	initFlags(cmd)
	cmd.Flags().String(htmlFlag, "", "Write the scan as an HTML page to this file")
	cmd.Flags().Bool(openFlag, false, "Write the scan as an HTML page and open it in the browser")
	return cmd
}

func initFlags(cmd *cobra.Command) {
	cmd.SetUsageTemplate(resourcescmd.SubcommandUsageTemplate())
	cmd.Flags().StringArray(cliflags.ProjectFlag, nil, "Project key to put on each flag record (default: the configured project). "+
		"Use <dir>=<key> for the files in a directory. Repeat it for more than one directory")
	cmd.Flags().Bool(liveFlag, false, "Add the flag state from the LaunchDarkly API")
	cmd.Flags().StringSlice(envFlag, nil, "With --live, the environments to read. Repeat it for more than one (default: the critical environments)")
}

func projectOptions(cmd *cobra.Command) (output.Options, error) {
	values, _ := cmd.Flags().GetStringArray(cliflags.ProjectFlag)
	project, dirs, err := output.ParseProjects(values)
	if err != nil {
		return output.Options{}, err
	}
	if project == "" {
		project = viper.GetString(cliflags.ProjectFlag)
	}
	if project == "" {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: no LaunchDarkly project is set, so the records have no projectKey for MCP tools. "+
			"Pass --%s <key> or set a project in the ldcli configuration.\n", cliflags.ProjectFlag)
	}
	return output.Options{ProjectKey: project, Projects: dirs}, nil
}

func writeOutput(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
