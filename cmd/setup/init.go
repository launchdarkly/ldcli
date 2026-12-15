package setup

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	"github.com/launchdarkly/ldcli/internal/setup"
)

func getFlag(cmd *cobra.Command, name string) string {
	v, _ := cmd.Flags().GetString(name)
	return v
}

const (
	fileFlag     = "file"
	sdkKeyFlag   = "sdk-key"
	clientIDFlag = "client-side-id"
	mobileFlag   = "mobile-key"
	flagKeyFlag  = "flag-key"
)

func newInitCmd(svc setup.Service) *cobra.Command {
	cmd := &cobra.Command{
		Use:    "init",
		Short:  "Inject LaunchDarkly SDK initialization code into a file",
		Hidden: true,
		RunE:   runInit(svc),
	}

	cmd.Flags().String(sdkIDFlag, "", "SDK identifier (e.g. node-server, react-client-sdk)")
	_ = cmd.MarkFlagRequired(sdkIDFlag)

	cmd.Flags().String(fileFlag, "", "Target file to inject initialization code into")
	_ = cmd.MarkFlagRequired(fileFlag)

	cmd.Flags().String(sdkKeyFlag, "", "Server-side SDK key")
	cmd.Flags().String(clientIDFlag, "", "Client-side environment ID")
	cmd.Flags().String(mobileFlag, "", "Mobile SDK key")
	cmd.Flags().String(flagKeyFlag, "", "Feature flag key to use in the initialization example")
	cmd.Flags().String(pathFlag, "", "Project directory for the .env file that gets --sdk-key (defaults to current directory)")

	return cmd
}

func runInit(svc setup.Service) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		sdkID, _ := cmd.Flags().GetString(sdkIDFlag)
		filePath, _ := cmd.Flags().GetString(fileFlag)
		cfg := setup.InitConfig{
			SDKKey:       getFlag(cmd, sdkKeyFlag),
			ClientSideID: getFlag(cmd, clientIDFlag),
			MobileKey:    getFlag(cmd, mobileFlag),
			FlagKey:      getFlag(cmd, flagKeyFlag),
		}

		result, err := svc.Inject(sdkID, filePath, cfg)
		if err != nil {
			return err
		}
		// The code reads the SDK key from LAUNCHDARKLY_SDK_KEY, so the key goes to
		// .env in the project directory, not into the code.
		var envFile *setup.EnvFileResult
		if cfg.SDKKey != "" {
			dir := getFlag(cmd, pathFlag)
			if dir == "" {
				if dir, err = os.Getwd(); err != nil {
					return err
				}
			}
			if envFile, err = setup.SaveSDKKey(dir, cfg.SDKKey, "flag"); err != nil {
				return err
			}
		}
		result.Snippet = setup.MaskSecrets(result.Snippet, cfg.SDKKey, cfg.MobileKey)

		outputKind := cliflags.GetOutputKind(cmd)
		if outputKind == "json" {
			data, _ := json.Marshal(struct {
				*setup.InitResult
				EnvFile *setup.EnvFileResult `json:"env_file,omitempty"`
			}{result, envFile})
			fmt.Fprintln(cmd.OutOrStdout(), string(data))
			return nil
		}
		if envFile != nil {
			fmt.Fprintf(cmd.OutOrStdout(), "Wrote %s=%s to %s. The code reads the key from %s.\n",
				envFile.Variable, envFile.SDKKey, envFile.Path, envFile.Variable)
		}

		if !result.Success {
			if result.Snippet != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "Manual setup required for %s — add the following to %s:\n\n%s\n\n", result.SDKID, result.FilePath, result.Snippet)
				fmt.Fprintf(cmd.OutOrStdout(), "Follow the setup guide at: %s\n", result.DocsURL)
				return nil
			}
			fmt.Fprintf(cmd.OutOrStdout(), "No initialization template available for %s\n", result.SDKID)
			fmt.Fprintf(cmd.OutOrStdout(), "Follow the setup guide at: %s\n", result.DocsURL)
			return nil
		}

		fmt.Fprintf(cmd.OutOrStdout(), "Injected %s initialization into %s\n", result.SDKID, result.FilePath)
		return nil
	}
}
