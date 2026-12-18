package setup

import (
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	"github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/output"
	"github.com/launchdarkly/ldcli/internal/setup"
)

const (
	yesFlag         = "yes"
	projectFlag     = cliflags.ProjectFlag
	environmentFlag = cliflags.EnvironmentFlag

	// setupFlagKey and setupFlagName name the flag that setup creates. The wizard
	// creates the same flag.
	setupFlagKey  = "my-new-flag"
	setupFlagName = "My New Flag"

	// defaultProjectKey and defaultEnvKey are the keys that a new account gets.
	// The quickstart command uses the same defaults.
	defaultProjectKey = "default"
	defaultEnvKey     = "test"
)

// yesPins are the values that a caller can fix on the command line. An empty value
// means that setup chooses it.
type yesPins struct {
	dir            string
	project        string
	environment    string
	sdkID          string
	packageManager string
}

// YesResult is the JSON output of `setup --yes`. It never holds the SDK key or
// the mobile key. The output masks them. The code that setup writes reads the
// SDK key from LAUNCHDARKLY_SDK_KEY, and the key itself is only in .env.
type YesResult struct {
	Project        string               `json:"project"`
	Environment    string               `json:"environment"`
	Detect         *setup.DetectResult  `json:"detect"`
	PackageManager string               `json:"package_manager"`
	Install        *setup.InstallResult `json:"install"`
	FlagKey        string               `json:"flag_key"`
	Init           *setup.InitResult    `json:"init"`
	EnvFile        *setup.EnvFileResult `json:"env_file"`
	// NextSteps lists what the user or the agent must still do by hand.
	NextSteps []string `json:"next_steps"`
	// Success is false when a step failed. The command then exits with an error
	// after it writes this result.
	Success bool `json:"success"`
}

func addYesFlags(cmd *cobra.Command) {
	cmd.Flags().BoolP(yesFlag, "y", false,
		"Run every step with no prompts. Use this in scripts, CI, and coding agents")
	cmd.Flags().String(projectFlag, "",
		"With --yes: the project key. Default: the only project, or \""+defaultProjectKey+"\"")
	cmd.Flags().String(environmentFlag, "",
		"With --yes: the environment key. Default: the only environment, or \""+defaultEnvKey+"\"")
	cmd.Flags().String(sdkIDFlag, "",
		"With --yes: the SDK to install, for example node-server. Default: the detected SDK")
	cmd.Flags().String(packageManagerFlag, "",
		"With --yes: the package manager, for example npm or pnpm. Default: the one the project uses")
	cmd.Flags().String(pathFlag, "",
		"With --yes: the project directory. Default: the current directory")
}

// pinsWithoutYes returns the names of the --yes flags that the caller set without
// --yes. The wizard does not read them, so setting them alone is a mistake.
func pinsWithoutYes(cmd *cobra.Command) []string {
	var names []string
	for _, name := range []string{projectFlag, environmentFlag, sdkIDFlag, packageManagerFlag, pathFlag} {
		if cmd.Flags().Changed(name) {
			names = append(names, "--"+name)
		}
	}
	return names
}

func readPins(cmd *cobra.Command) (yesPins, error) {
	p := yesPins{
		dir:            getFlag(cmd, pathFlag),
		project:        getFlag(cmd, projectFlag),
		environment:    getFlag(cmd, environmentFlag),
		sdkID:          getFlag(cmd, sdkIDFlag),
		packageManager: getFlag(cmd, packageManagerFlag),
	}
	if p.dir == "" {
		dir, err := os.Getwd()
		if err != nil {
			return p, err
		}
		p.dir = dir
	}
	return p, nil
}

// runSetupYes runs the setup steps in order with no prompts: choose a project and
// an environment, detect the project, install the SDK, create the flag, and write
// the initialization code. It does the work of the hidden detect, install, and
// init subcommands, through the same service.
func runSetupYes(cmd *cobra.Command, svc setup.Service) error {
	return formatStepError(cliflags.GetOutputKind(cmd), runSetupYesSteps(cmd, svc))
}

func runSetupYesSteps(cmd *cobra.Command, svc setup.Service) error {
	pins, err := readPins(cmd)
	if err != nil {
		return err
	}
	auth := setup.Auth{
		AccessToken: viper.GetString(cliflags.AccessTokenFlag),
		BaseURI:     viper.GetString(cliflags.BaseURIFlag),
	}

	// Detect first. It needs no network, so a directory that setup cannot read
	// fails before setup changes anything.
	detection, err := detectForYes(svc, pins)
	if err != nil {
		return err
	}

	project, err := chooseProject(svc, auth, pins.project)
	if err != nil {
		return err
	}
	env, err := chooseEnvironment(svc, auth, project, pins.environment)
	if err != nil {
		return err
	}
	keys, err := svc.EnvKeys(auth, project, env)
	if err != nil {
		return apiStepError(fmt.Sprintf("cannot read the SDK keys of environment %q in project %q", env, project), err)
	}
	keySource := "api"
	if fromEnv := strings.TrimSpace(os.Getenv(setup.SDKKeyEnvVar)); fromEnv != "" {
		keys.SDKKey = fromEnv
		keySource = "env"
	}

	res := YesResult{
		Project:        project,
		Environment:    env,
		Detect:         detection,
		PackageManager: detection.PackageManager,
		Success:        true,
	}

	// Write the key before the install, so that a failed install still leaves it.
	if keys.SDKKey != "" {
		envFile, err := setup.SaveSDKKey(pins.dir, keys.SDKKey, keySource)
		if err != nil {
			return err
		}
		res.EnvFile = envFile
	}

	install, err := svc.Install(pins.dir, detection)
	if err != nil {
		args, _ := setup.InstallArgs(pins.dir, detection.SDKID, detection.PackageManager)
		if len(args) > 0 {
			return fmt.Errorf("install failed: %w\nto install the SDK by hand, run: %s", err, strings.Join(args, " "))
		}
		return fmt.Errorf("install failed: %w", err)
	}
	res.Install = install
	switch {
	case install.Failed:
		res.Success = false
		step := "Install the SDK package " + install.Package + " by hand"
		if install.Command != "" {
			step += ": " + install.Command
		}
		if install.FailureReason != "" {
			step += " (" + install.FailureReason + ")"
		}
		res.NextSteps = append(res.NextSteps, step)
	case !install.Success && setup.RequiresManualInstall(install.SDKID):
		pkgs := install.Package
		if install.EnvLoaderPackage != "" {
			pkgs += " and " + install.EnvLoaderPackage
		}
		res.NextSteps = append(res.NextSteps,
			"Add "+pkgs+" to your build configuration by hand. "+setup.GetDocsURL(install.SDKID))
	}
	if install.Warning != "" {
		res.NextSteps = append(res.NextSteps, install.Warning)
	}

	// CreateFlag counts a 409 as success, so a second run does not fail here.
	flagKey, err := svc.CreateFlag(auth, project, setupFlagKey, setupFlagName)
	if err != nil {
		return apiStepError(fmt.Sprintf("cannot create flag %q in project %q", setupFlagKey, project), err)
	}
	res.FlagKey = flagKey

	initRes, err := svc.Inject(detection.SDKID, detection.EntryPoint, setup.InitConfig{
		SDKKey:       keys.SDKKey,
		ClientSideID: keys.ClientSideID,
		MobileKey:    keys.MobileKey,
		FlagKey:      flagKey,
	})
	if err != nil {
		return fmt.Errorf("cannot write the initialization code: %w", err)
	}
	// The server templates read the SDK key from the environment. A mobile
	// snippet has the mobile key in it, and the output must not show it.
	initRes.Snippet = setup.MaskSecrets(initRes.Snippet, keys.SDKKey, keys.MobileKey)
	res.Init = initRes
	switch {
	case initRes.Success && !initRes.AlreadyInitialized && !detection.EntryPointExists:
		res.NextSteps = append(res.NextSteps, fmt.Sprintf(
			"Setup found no entry file and created %s. Make sure that your app loads this file.", initRes.FilePath))
	case !initRes.Success && initRes.Snippet != "":
		res.NextSteps = append(res.NextSteps, fmt.Sprintf(
			"Add the initialization snippet in the output (init.snippet in JSON) to %s. %s",
			initRes.FilePath, initRes.DocsURL))
	case !initRes.Success:
		res.NextSteps = append(res.NextSteps, "Add the SDK initialization code by hand. "+initRes.DocsURL)
	}
	if initRes.HardcodedSDKKey {
		res.NextSteps = append(res.NextSteps, fmt.Sprintf(
			"%s has an SDK key in its code from an earlier ldcli version. Setup did not change the file. "+
				"Change the code to read the %s environment variable, then remove the key from the file.",
			initRes.FilePath, setup.SDKKeyEnvVar))
	}
	if res.EnvFile != nil {
		res.NextSteps = append(res.NextSteps, fmt.Sprintf(
			"The SDK key is in %s as %s. The code that setup writes reads the key from that variable. "+
				"%s lists %s, so git does not commit the key. To use another key, change only %s.",
			res.EnvFile.Path, setup.SDKKeyEnvVar, res.EnvFile.Gitignore, setup.EnvFileName, setup.EnvFileName))
	}
	res.NextSteps = append(res.NextSteps, fmt.Sprintf(
		"Start your app. To make sure that the SDK connects, run: ldcli environments get-sdk-active --project %s --environment %s",
		project, env))

	if err := writeYesResult(cmd, res); err != nil {
		return err
	}
	if !res.Success {
		return errors.NewError("setup did not finish: the SDK install failed. Read the next steps above")
	}
	return nil
}

// detectForYes detects the project and applies the --sdk-id and
// --package-manager pins. An ambiguous package manager is an error, because
// this mode cannot ask.
func detectForYes(svc setup.Service, pins yesPins) (*setup.DetectResult, error) {
	detected, detectErr := svc.Detect(pins.dir)
	if detectErr != nil && pins.sdkID == "" {
		return nil, fmt.Errorf("%w\nto choose the SDK, pass --sdk-id with one of: %s", detectErr, knownSDKIDs())
	}

	result := setup.DetectResult{}
	if detected != nil {
		result = *detected
	}
	if pins.sdkID != "" && pins.sdkID != result.SDKID {
		sdk, ok := knownSDK(pins.sdkID)
		if !ok {
			return nil, fmt.Errorf("unknown SDK %q\npass --sdk-id with one of: %s", pins.sdkID, knownSDKIDs())
		}
		// The detected entry point and package manager are for the detected
		// language, so derive them again for the SDK that the caller chose. The
		// wizard does the same when the user picks another SDK.
		result.SDKID = sdk.ID
		result.Language = sdk.Language
		result.Framework = ""
		result.EntryPoint, result.EntryPointExists = setup.EntryPointFor(pins.dir, sdk.ID)
		result.PackageManager = setup.PackageManagerFor(pins.dir, sdk.ID)
		result.PackageManagerConfidence = ""
		result.PackageManagerReason = ""
	}

	if pins.packageManager != "" {
		result.PackageManager = pins.packageManager
		result.PackageManagerConfidence = ""
		result.PackageManagerReason = ""
		return &result, nil
	}
	pm, err := chosenPackageManager(pins.dir, result.SDKID)
	if err != nil {
		return nil, err
	}
	if pm != "" {
		result.PackageManager = pm
	}
	return &result, nil
}

func knownSDK(id string) (setup.SDKOption, bool) {
	for _, sdk := range setup.KnownSDKs {
		if sdk.ID == id {
			return sdk, true
		}
	}
	return setup.SDKOption{}, false
}

func knownSDKIDs() string {
	ids := make([]string, 0, len(setup.KnownSDKs))
	for _, sdk := range setup.KnownSDKs {
		ids = append(ids, sdk.ID)
	}
	return strings.Join(ids, ", ")
}

// chooseProject returns the pinned project, or the only project, or the
// project with the key "default". It does not guess between other projects.
func chooseProject(svc setup.Service, auth setup.Auth, pinned string) (string, error) {
	if pinned != "" {
		return pinned, nil
	}
	projects, err := svc.ListProjects(auth)
	if err != nil {
		return "", apiStepError("cannot list projects", err)
	}
	keys := make([]string, len(projects))
	for i, p := range projects {
		keys[i] = p.Key
	}
	return chooseKey("project", projectFlag, defaultProjectKey, keys)
}

// chooseEnvironment returns the pinned environment, or the only environment, or
// the environment with the key "test".
func chooseEnvironment(svc setup.Service, auth setup.Auth, project, pinned string) (string, error) {
	if pinned != "" {
		return pinned, nil
	}
	envs, err := svc.ListEnvironments(auth, project)
	if err != nil {
		return "", apiStepError(fmt.Sprintf("cannot list the environments of project %q", project), err)
	}
	keys := make([]string, len(envs))
	for i, e := range envs {
		keys[i] = e.Key
	}
	return chooseKey("environment", environmentFlag, defaultEnvKey, keys)
}

func chooseKey(kind, flag, fallback string, keys []string) (string, error) {
	switch len(keys) {
	case 0:
		return "", errors.NewError(fmt.Sprintf("the account has no %s. Create one, then run setup again", kind))
	case 1:
		return keys[0], nil
	}
	for _, k := range keys {
		if k == fallback {
			return k, nil
		}
	}
	return "", errors.NewError(fmt.Sprintf(
		"cannot tell which %s to use\npass --%s with one of: %s", kind, flag, strings.Join(keys, ", ")))
}

func writeYesResult(cmd *cobra.Command, res YesResult) error {
	out := cmd.OutOrStdout()
	if cliflags.GetOutputKind(cmd) == "json" {
		data, err := json.Marshal(res)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, string(data))
		return nil
	}
	writeYesPlaintext(out, res)
	return nil
}

func writeYesPlaintext(out io.Writer, res YesResult) {
	fmt.Fprintf(out, "Project: %s\n", res.Project)
	fmt.Fprintf(out, "Environment: %s\n", res.Environment)
	fmt.Fprintf(out, "SDK: %s\n", res.Detect.SDKID)
	if res.PackageManager != "" {
		fmt.Fprintf(out, "Package manager: %s\n", res.PackageManager)
	}
	switch {
	case res.Install.AlreadyInstalled:
		fmt.Fprintf(out, "Install: %s is already installed\n", res.Install.Package)
	case res.Install.Failed:
		fmt.Fprintf(out, "Install: failed\n")
	case res.Install.Success:
		cmds := res.Install.Command
		if res.Install.EnvLoaderCommand != "" {
			if cmds != "" {
				cmds += " && "
			}
			cmds += res.Install.EnvLoaderCommand
		}
		fmt.Fprintf(out, "Install: %s\n", cmds)
	default:
		fmt.Fprintf(out, "Install: manual\n")
	}
	fmt.Fprintf(out, "Flag: %s\n", res.FlagKey)
	switch {
	case res.Init.AlreadyInitialized:
		fmt.Fprintf(out, "Initialization: %s already initializes the SDK\n", res.Init.FilePath)
	case res.Init.Success:
		fmt.Fprintf(out, "Initialization: wrote %s\n", res.Init.FilePath)
	case res.Init.Snippet != "":
		fmt.Fprintf(out, "Initialization: add this code to %s:\n\n%s\n\n", res.Init.FilePath, res.Init.Snippet)
	default:
		fmt.Fprintf(out, "Initialization: manual\n")
	}
	if res.EnvFile != nil {
		fmt.Fprintf(out, "SDK key: %s=%s in %s. The code reads the key from %s.\n",
			res.EnvFile.Variable, res.EnvFile.SDKKey, res.EnvFile.Path, res.EnvFile.Variable)
	}
	if len(res.NextSteps) > 0 {
		fmt.Fprintln(out, "Next steps:")
		for i, s := range res.NextSteps {
			fmt.Fprintf(out, "%d. %s\n", i+1, s)
		}
	}
}

// stepError is an API error of one setup step. formatStepError formats it.
type stepError struct {
	step string
	err  error
}

func (e stepError) Error() string {
	return fmt.Sprintf("%s: %s", e.step, e.err)
}

func (e stepError) Unwrap() error {
	return e.err
}

func apiStepError(step string, err error) error {
	return stepError{step: step, err: err}
}

// formatStepError formats an API error as every other command does, so the
// error keeps the code, the message, and the other fields of the server, for
// example limit and max. For JSON output the error is a JSON object with the
// step. An error that is not an API error keeps its text.
func formatStepError(outputKind string, err error) error {
	var se stepError
	if !stderrors.As(err, &se) {
		return err
	}
	var body map[string]interface{}
	if json.Unmarshal([]byte(se.err.Error()), &body) != nil || (body["code"] == nil && body["message"] == nil) {
		return errors.NewErrorWrapped(se.Error(), se.err)
	}

	formatted := output.CmdOutputError(outputKind, errors.NewError(se.err.Error()))
	if outputKind != "json" {
		return errors.NewErrorWrapped(se.step+": "+formatted, se.err)
	}
	var out map[string]interface{}
	if json.Unmarshal([]byte(formatted), &out) != nil {
		return errors.NewErrorWrapped(formatted, se.err)
	}
	out["step"] = se.step
	data, _ := json.Marshal(out)

	return errors.NewErrorWrapped(string(data), se.err)
}
