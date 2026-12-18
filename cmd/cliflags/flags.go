package cliflags

import (
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// GetOutputKind returns the effective output kind, giving precedence to --json over --output.
func GetOutputKind(cmd *cobra.Command) string {
	if jsonFlag, err := cmd.Root().PersistentFlags().GetBool(JSONFlag); err == nil && jsonFlag {
		return "json"
	}
	return viper.GetString(OutputFlag)
}

// GetFields returns the list of fields to include in JSON output, or nil if not specified.
func GetFields(cmd *cobra.Command) []string {
	fields, err := cmd.Root().PersistentFlags().GetStringSlice(FieldsFlag)
	if err != nil {
		return nil
	}
	return fields
}

const (
	BaseURIDefault      = "https://app.launchdarkly.com"
	DevStreamURIDefault = "https://stream.launchdarkly.com"
	HostDefault         = "127.0.0.1"
	PortDefault         = "8765"

	AccessTokenFlag   = "access-token"
	AnalyticsOptOut   = "analytics-opt-out"
	BaseURIFlag       = "base-uri"
	CorsEnabledFlag   = "cors-enabled"
	CorsOriginFlag    = "cors-origin"
	DataFlag          = "data"
	DryRunFlag        = "dry-run"
	DevStreamURIFlag  = "dev-stream-uri"
	EmailsFlag        = "emails"
	EnvironmentFlag   = "environment"
	FieldsFlag        = "fields"
	FlagFlag          = "flag"
	HostFlag          = "host"
	JSONFlag          = "json"
	OutputFlag        = "output"
	PortFlag          = "port"
	ProjectFlag       = "project"
	RoleFlag          = "role"
	SyncOnceFlag      = "sync-once"
	UpdateCheckOptOut = "update-check-opt-out"

	AccessTokenFlagDescription = "LaunchDarkly access token with write-level access"
	AnalyticsOptOutDescription = "Opt out of analytics tracking"
	BaseURIFlagDescription     = "LaunchDarkly base URI"
	CorsEnabledFlagDescription = "Enable CORS headers for browser-based developer tools (default: false)"
	CorsOriginFlagDescription  = "Allowed CORS origin. Use '*' for all origins (default: '*')"
	DevStreamURIDescription    = "Streaming service endpoint that the dev server uses to obtain authoritative flag data. This may be a LaunchDarkly or Relay Proxy endpoint"
	DryRunFlagDescription      = "Validate the change without persisting it. Returns a preview of the result."
	EnvironmentFlagDescription = "Default environment key"
	FieldsFlagDescription      = "Comma-separated list of top-level fields to include in JSON output (e.g., --fields key,name,kind)"
	FlagFlagDescription        = "Default feature flag key"
	HostFlagDescription        = "Address for the dev server to listen on. Use 0.0.0.0 to accept connections from other machines or containers"
	JSONFlagDescription        = "Output JSON format (shorthand for --output json)"
	OutputFlagDescription      = "Output format: json, plaintext, or markdown (default: plaintext in a terminal, json otherwise)"
	// OutputFlagHelp is the --output flag text. Cobra appends the default
	// that applies to the run, so the text does not repeat it.
	OutputFlagHelp               = "Output format: json, plaintext, or markdown"
	PortFlagDescription          = "Port for the dev server to run on"
	ProjectFlagDescription       = "Default project key"
	SyncOnceFlagDescription      = "Only sync new projects. Existing projects will neither be resynced nor have overrides specified by CLI flags applied."
	UpdateCheckOptOutDescription = "Opt out of update check"
)

func AllFlagsHelp() map[string]string {
	return map[string]string{
		AccessTokenFlag:   AccessTokenFlagDescription,
		AnalyticsOptOut:   AnalyticsOptOutDescription,
		BaseURIFlag:       BaseURIFlagDescription,
		CorsEnabledFlag:   CorsEnabledFlagDescription,
		CorsOriginFlag:    CorsOriginFlagDescription,
		DevStreamURIFlag:  DevStreamURIDescription,
		EnvironmentFlag:   EnvironmentFlagDescription,
		FlagFlag:          FlagFlagDescription,
		HostFlag:          HostFlagDescription,
		OutputFlag:        OutputFlagDescription,
		PortFlag:          PortFlagDescription,
		ProjectFlag:       ProjectFlagDescription,
		SyncOnceFlag:      SyncOnceFlagDescription,
		UpdateCheckOptOut: UpdateCheckOptOutDescription,
	}
}

// DropAccessTokenRequirement removes the "required" annotation from
// --access-token on cmd, for commands that never call the LaunchDarkly API.
// Call it from a PersistentPreRun: cobra validates required flags after the
// pre-run hooks, and runs only the nearest PersistentPreRun, so a command under
// a parent with its own hook (e.g. a resource command) must call this itself.
func DropAccessTokenRequirement(cmd *cobra.Command) {
	if f := cmd.Flags().Lookup(AccessTokenFlag); f != nil {
		delete(f.Annotations, cobra.BashCompOneRequiredFlag)
	}
}
