package setup_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd"
	setupcmd "github.com/launchdarkly/ldcli/cmd/setup"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/environments"
	"github.com/launchdarkly/ldcli/internal/errors"
	"github.com/launchdarkly/ldcli/internal/flags"
	"github.com/launchdarkly/ldcli/internal/projects"
	"github.com/launchdarkly/ldcli/internal/resources"
	"github.com/launchdarkly/ldcli/internal/setup"
)

const (
	yesToken   = "test-token"
	yesBaseURI = "http://localhost"
	yesSDKKey  = "sdk-test-key"
)

// yesAPI holds the mock API clients for one `setup --yes` run.
type yesAPI struct {
	projects *projects.MockClient
	envs     *environments.MockClient
	flags    *flags.MockClient
}

// newYesAPI returns mocks for an account like a new signup: one project
// "default" with the environments "production" and "test".
func newYesAPI() yesAPI {
	api := yesAPI{
		projects: &projects.MockClient{},
		envs:     &environments.MockClient{},
		flags:    &flags.MockClient{},
	}
	api.projects.On("List", yesToken, yesBaseURI, int64(100), int64(0)).
		Return([]byte(`{"items":[{"key":"default","name":"Default"}]}`), nil)
	api.envs.On("List", yesToken, yesBaseURI, "default", int64(100), int64(0)).
		Return([]byte(`{"items":[{"key":"production","name":"Production"},{"key":"test","name":"Test"}]}`), nil)
	api.envs.On("Get", yesToken, yesBaseURI, "test", "default").
		Return([]byte(`{"apiKey":"`+yesSDKKey+`","_id":"client-side-id","mobileKey":"mob-key"}`), nil)
	api.flags.On("Create", yesToken, yesBaseURI, "My New Flag", "my-new-flag", "default").
		Return([]byte(`{"key":"my-new-flag"}`), nil)
	return api
}

func (a yesAPI) clients(installer setup.Installer) cmd.APIClients {
	return cmd.APIClients{
		ProjectsClient:     a.projects,
		EnvironmentsClient: a.envs,
		FlagsClient:        a.flags,
		ResourcesClient:    &resources.MockClient{},
		Installer:          installer,
	}
}

// recordingInstaller records the detection that it got and returns a successful
// install, so no test runs a real package manager.
type recordingInstaller struct {
	got    *setup.DetectResult
	result *setup.InstallResult
}

func (r *recordingInstaller) Install(_ string, detection *setup.DetectResult) (*setup.InstallResult, error) {
	r.got = detection
	if r.result != nil {
		return r.result, nil
	}
	args, pkg := setup.InstallArgs("", detection.SDKID, detection.PackageManager)
	if len(args) == 0 {
		return &setup.InstallResult{SDKID: detection.SDKID, Package: pkg}, nil
	}
	return &setup.InstallResult{SDKID: detection.SDKID, Package: pkg, Command: args[0] + " ...", Success: true}, nil
}

// TestMain clears LAUNCHDARKLY_SDK_KEY, so that a key in the environment of the
// test process does not change the results. A test sets it with t.Setenv.
func TestMain(m *testing.M) {
	_ = os.Unsetenv("LAUNCHDARKLY_SDK_KEY")
	os.Exit(m.Run())
}

func writeFixture(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
}

func runYes(t *testing.T, clients cmd.APIClients, extra ...string) (setupcmd.YesResult, []byte, error) {
	t.Helper()
	args := append([]string{
		"setup", "--yes",
		"--access-token", yesToken,
		"--base-uri", yesBaseURI,
		"--output", "json",
	}, extra...)
	out, _, err := cmd.CallCmdCapturingStderr(t, clients, analytics.NoopClientFn{}.Tracker(), args)
	var res setupcmd.YesResult
	if len(out) > 0 {
		require.NoError(t, json.Unmarshal(out, &res), string(out))
	}
	return res, out, err
}

// TestSetupYes_PerDetector runs `setup --yes` against a fixture project for each
// detector in internal/setup/detector.go.
func TestSetupYes_PerDetector(t *testing.T) {
	tests := []struct {
		name       string
		files      map[string]string
		wantSDK    string
		wantPM     string
		wantInject bool     // true when init writes runnable code into the entry file
		extra      []string // more flags for the run
	}{
		{
			name:       "go",
			files:      map[string]string{"go.mod": "module example.com/app\n\ngo 1.21\n", "main.go": "package main\n\nfunc main() {}\n"},
			wantSDK:    "go-server-sdk",
			wantPM:     "go",
			wantInject: false,
		},
		{
			// requirements.txt alone fits pip, uv, and poetry, so the run must pin it.
			name:       "python with requirements.txt",
			files:      map[string]string{"requirements.txt": "flask\n", "app.py": "print('hi')\n"},
			wantSDK:    "python-server-sdk",
			wantPM:     "pip",
			wantInject: true,
			extra:      []string{"--package-manager", "pip"},
		},
		{
			name:       "ruby",
			files:      map[string]string{"Gemfile": "source 'https://rubygems.org'\n", "Gemfile.lock": "GEM\n", "app.rb": "puts 'hi'\n"},
			wantSDK:    "ruby-server-sdk",
			wantPM:     "bundle",
			wantInject: true,
		},
		{
			name:    "java with maven",
			files:   map[string]string{"pom.xml": "<project></project>\n"},
			wantSDK: "java-server-sdk",
		},
		{
			name:    "swift package",
			files:   map[string]string{"Package.swift": "// swift-tools-version:5.9\n"},
			wantSDK: "swift-client-sdk",
		},
		{
			name:    "dotnet",
			files:   map[string]string{"App.csproj": "<Project Sdk=\"Microsoft.NET.Sdk\"></Project>\n", "Program.cs": "Console.WriteLine(1);\n"},
			wantSDK: "dotnet-server-sdk",
			wantPM:  "dotnet",
		},
		{
			name:       "node with npm lockfile",
			files:      map[string]string{"package.json": `{"name":"app","main":"index.js"}`, "package-lock.json": "{}", "index.js": "console.log('hi')\n"},
			wantSDK:    "node-server",
			wantPM:     "npm",
			wantInject: true,
		},
		{
			name: "react with pnpm",
			files: map[string]string{
				"package.json":   `{"name":"app","packageManager":"pnpm@9.1.0","dependencies":{"react":"18.0.0","react-dom":"18.0.0"}}`,
				"src/index.jsx":  "import React from 'react';\n",
				"pnpm-lock.yaml": "lockfileVersion: 9\n",
			},
			wantSDK: "react-client-sdk",
			wantPM:  "pnpm",
		},
		{
			name: "react native with yarn",
			files: map[string]string{
				"package.json": `{"name":"app","dependencies":{"react":"18.0.0","react-native":"0.74.0"}}`,
				"yarn.lock":    "",
				"index.js":     "import {AppRegistry} from 'react-native';\n",
			},
			wantSDK: "react-native",
			wantPM:  "yarn",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFixture(t, dir, tt.files)
			api := newYesAPI()
			installer := &recordingInstaller{}

			res, out, err := runYes(t, api.clients(installer), append([]string{"--path", dir}, tt.extra...)...)

			require.NoError(t, err, string(out))
			assert.True(t, res.Success)
			assert.Equal(t, "default", res.Project)
			assert.Equal(t, "test", res.Environment)
			assert.Equal(t, tt.wantSDK, res.Detect.SDKID)
			require.NotNil(t, installer.got, "the installer must run")
			assert.Equal(t, tt.wantSDK, installer.got.SDKID)
			if tt.wantPM != "" {
				assert.Equal(t, tt.wantPM, installer.got.PackageManager)
				assert.Equal(t, tt.wantPM, res.PackageManager)
			}
			assert.Equal(t, "my-new-flag", res.FlagKey)
			api.flags.AssertExpectations(t)
			require.NotNil(t, res.Init)
			assert.Equal(t, tt.wantInject, res.Init.Success && !res.Init.AlreadyInitialized,
				"init result: %+v", res.Init)
			if tt.wantInject {
				data, readErr := os.ReadFile(res.Init.FilePath)
				require.NoError(t, readErr)
				// The code reads the key from the environment and never holds it.
				assert.NotContains(t, string(data), yesSDKKey)
				assert.Contains(t, string(data), "LAUNCHDARKLY_SDK_KEY")
				assert.Contains(t, string(data), "my-new-flag")
			}
			assert.NotEmpty(t, res.NextSteps)
			// The output never shows the key, also not in the snippet.
			assert.NotContains(t, string(out), yesSDKKey)
			assert.NotContains(t, string(out), "mob-key")
			require.NotNil(t, res.EnvFile)
			assert.Equal(t, "api", res.EnvFile.Source)
			assert.Equal(t, "sdk-****-key", res.EnvFile.SDKKey)
			envData, readErr := os.ReadFile(filepath.Join(dir, ".env"))
			require.NoError(t, readErr)
			assert.Equal(t, "LAUNCHDARKLY_SDK_KEY="+yesSDKKey+"\n", string(envData))
			ignoreData, readErr := os.ReadFile(filepath.Join(dir, ".gitignore"))
			require.NoError(t, readErr)
			assert.Equal(t, ".env\n", string(ignoreData))
		})
	}
}

func TestSetupYes_ExistingFlagCountsAsSuccess(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{"go.mod": "module example.com/app\n"})
	api := newYesAPI()
	api.flags = &flags.MockClient{}
	api.flags.On("Create", yesToken, yesBaseURI, "My New Flag", "my-new-flag", "default").
		Return([]byte(nil), errors.NewError(`{"code":"conflict","message":"already exists"}`))

	res, out, err := runYes(t, api.clients(&recordingInstaller{}), "--path", dir)

	require.NoError(t, err, string(out))
	assert.True(t, res.Success)
	assert.Equal(t, "my-new-flag", res.FlagKey)
}

func TestSetupYes_SecondRunIsANoOp(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{"package.json": `{"name":"app"}`, "package-lock.json": "{}", "index.js": "console.log('hi')\n"})

	first, _, err := runYes(t, newYesAPI().clients(&recordingInstaller{}), "--path", dir)
	require.NoError(t, err)
	require.True(t, first.Init.Success)
	before, err := os.ReadFile(first.Init.FilePath)
	require.NoError(t, err)

	second, _, err := runYes(t, newYesAPI().clients(&recordingInstaller{}), "--path", dir)
	require.NoError(t, err)
	assert.True(t, second.Init.AlreadyInitialized)
	after, err := os.ReadFile(first.Init.FilePath)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after))
}

func TestSetupYes_AmbiguousPackageManager_ListsChoices(t *testing.T) {
	dir := t.TempDir()
	// Two lockfiles: the project does not say which manager it uses.
	writeFixture(t, dir, map[string]string{
		"package.json":      `{"name":"app"}`,
		"package-lock.json": "{}",
		"yarn.lock":         "",
	})
	api := newYesAPI()
	installer := &recordingInstaller{}

	_, _, err := runYes(t, api.clients(installer), "--path", dir)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot tell which package manager to use")
	assert.Contains(t, err.Error(), "--package-manager")
	assert.Contains(t, err.Error(), "npm")
	assert.Contains(t, err.Error(), "yarn")
	assert.Nil(t, installer.got, "setup must not install with a guessed manager")
	api.flags.AssertNotCalled(t, "Create", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestSetupYes_PackageManagerPinResolvesAmbiguity(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{
		"package.json":      `{"name":"app"}`,
		"package-lock.json": "{}",
		"yarn.lock":         "",
	})
	installer := &recordingInstaller{}

	res, out, err := runYes(t, newYesAPI().clients(installer), "--path", dir, "--package-manager", "yarn")

	require.NoError(t, err, string(out))
	assert.Equal(t, "yarn", installer.got.PackageManager)
	assert.Equal(t, "yarn", res.PackageManager)
}

func TestSetupYes_Pins(t *testing.T) {
	dir := t.TempDir()
	// The project is Go, but the caller pins the Node SDK.
	writeFixture(t, dir, map[string]string{"go.mod": "module example.com/app\n", "package.json": `{"name":"web"}`, "package-lock.json": "{}"})
	api := yesAPI{projects: &projects.MockClient{}, envs: &environments.MockClient{}, flags: &flags.MockClient{}}
	api.envs.On("Get", yesToken, yesBaseURI, "production", "my-proj").
		Return([]byte(`{"apiKey":"`+yesSDKKey+`"}`), nil)
	api.flags.On("Create", yesToken, yesBaseURI, "My New Flag", "my-new-flag", "my-proj").
		Return([]byte(`{}`), nil)
	installer := &recordingInstaller{}

	res, out, err := runYes(t, api.clients(installer),
		"--path", dir, "--project", "my-proj", "--environment", "production", "--sdk-id", "node-server")

	require.NoError(t, err, string(out))
	assert.Equal(t, "my-proj", res.Project)
	assert.Equal(t, "production", res.Environment)
	assert.Equal(t, "node-server", installer.got.SDKID)
	assert.Equal(t, "npm", installer.got.PackageManager)
	assert.Equal(t, filepath.Join(dir, "index.js"), res.Init.FilePath)
	// Pinned keys are not listed.
	api.projects.AssertNotCalled(t, "List", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestSetupYes_ManyProjects_AsksForPin(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{"go.mod": "module example.com/app\n"})
	api := newYesAPI()
	api.projects = &projects.MockClient{}
	api.projects.On("List", yesToken, yesBaseURI, int64(100), int64(0)).
		Return([]byte(`{"items":[{"key":"web"},{"key":"mobile"}]}`), nil)

	_, _, err := runYes(t, api.clients(&recordingInstaller{}), "--path", dir)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "pass --project with one of: web, mobile")
}

func TestSetupYes_UnknownProject_SDKIDHelps(t *testing.T) {
	_, _, err := runYes(t, newYesAPI().clients(&recordingInstaller{}), "--path", t.TempDir())

	require.Error(t, err)
	assert.Contains(t, err.Error(), "could not detect")
	assert.Contains(t, err.Error(), "pass --sdk-id with one of: node-server")
}

func TestSetupYes_UnknownSDKID(t *testing.T) {
	_, _, err := runYes(t, newYesAPI().clients(&recordingInstaller{}), "--path", t.TempDir(), "--sdk-id", "cobol")

	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown SDK "cobol"`)
}

func TestSetupYes_FailedInstall_ReportsAndExitsWithError(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{"requirements.txt": "flask\n", "app.py": ""})
	installer := &recordingInstaller{result: &setup.InstallResult{
		SDKID:         "python-server-sdk",
		Package:       "launchdarkly-server-sdk",
		Command:       "pip install launchdarkly-server-sdk",
		Failed:        true,
		FailureReason: "pip is not installed",
	}}

	res, out, err := runYes(t, newYesAPI().clients(installer), "--path", dir, "--package-manager", "pip")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "setup did not finish")
	assert.False(t, res.Success, string(out))
	require.NotEmpty(t, res.NextSteps)
	assert.Contains(t, res.NextSteps[0], "pip install launchdarkly-server-sdk")
	assert.Contains(t, res.NextSteps[0], "pip is not installed")
}

func TestSetupYes_NoAuth(t *testing.T) {
	_, err := cmd.CallCmd(t, cmd.APIClients{ResourcesClient: &resources.MockClient{}},
		analytics.NoopClientFn{}.Tracker(), []string{"setup", "--yes"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "ldcli login")
}

func TestSetup_PinWithoutYes_IsAnError(t *testing.T) {
	_, err := cmd.CallCmd(t, cmd.APIClients{ResourcesClient: &resources.MockClient{}},
		analytics.NoopClientFn{}.Tracker(), []string{"setup", "--access-token", yesToken, "--project", "p"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "--project only works with --yes")
}

func TestSetupYes_Plaintext(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{"go.mod": "module example.com/app\n"})
	args := []string{"setup", "--yes", "--access-token", yesToken, "--base-uri", yesBaseURI, "--path", dir}

	stdout, stderr, err := cmd.CallCmdCapturingStderr(t, newYesAPI().clients(&recordingInstaller{}),
		analytics.NoopClientFn{}.Tracker(), args)

	require.NoError(t, err)
	assert.Contains(t, string(stdout), "Project: default")
	assert.Contains(t, string(stdout), "Environment: test")
	assert.Contains(t, string(stdout), "Flag: my-new-flag")
	assert.Contains(t, string(stdout), "Next steps:")
	// The wizard notice is not for --yes.
	assert.NotContains(t, string(stderr), "guided setup wizard")
}

func TestSetupYes_SDKKeyFromEnvVar(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{
		"package.json":      `{"name":"app"}`,
		"package-lock.json": "{}",
		"index.js":          "console.log('hi')\n",
		".env":              "PORT=3000\nLAUNCHDARKLY_SDK_KEY=sdk-old-value-0000\nDEBUG=1\n",
		".gitignore":        "node_modules\n.env\n",
	})
	const fromEnv = "sdk-from-the-env-var-9876"
	t.Setenv("LAUNCHDARKLY_SDK_KEY", fromEnv)

	res, out, err := runYes(t, newYesAPI().clients(&recordingInstaller{}), "--path", dir)

	require.NoError(t, err, string(out))
	assert.NotContains(t, string(out), fromEnv)
	assert.NotContains(t, string(out), yesSDKKey)
	require.NotNil(t, res.EnvFile)
	assert.Equal(t, "env", res.EnvFile.Source)
	assert.Equal(t, "sdk-****9876", res.EnvFile.SDKKey)
	assert.False(t, res.EnvFile.GitignoreUpdated)

	envData, err := os.ReadFile(filepath.Join(dir, ".env"))
	require.NoError(t, err)
	assert.Equal(t, "PORT=3000\nLAUNCHDARKLY_SDK_KEY="+fromEnv+"\nDEBUG=1\n", string(envData))
	ignoreData, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	require.NoError(t, err)
	assert.Equal(t, "node_modules\n.env\n", string(ignoreData), "no second .env entry")
	// The init code reads the variable. The key is only in .env.
	entry, err := os.ReadFile(filepath.Join(dir, "index.js"))
	require.NoError(t, err)
	assert.NotContains(t, string(entry), fromEnv)
	assert.Contains(t, string(entry), "process.env.LAUNCHDARKLY_SDK_KEY")
}

func TestSetupYes_GoSnippetReadsKeyFromEnv(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{"go.mod": "module example.com/app\n", "main.go": "package main\n"})

	res, out, err := runYes(t, newYesAPI().clients(&recordingInstaller{}), "--path", dir)

	require.NoError(t, err, string(out))
	require.NotEmpty(t, res.Init.Snippet)
	assert.Contains(t, res.Init.Snippet, `os.Getenv("LAUNCHDARKLY_SDK_KEY")`)
	assert.NotContains(t, string(out), yesSDKKey)
}

// A mobile snippet holds the mobile key, because a mobile app cannot read .env
// at run time. The output masks it.
func TestSetupYes_MobileSnippetMasksKey(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{
		"package.json": `{"name":"app","dependencies":{"react":"18.0.0","react-native":"0.74.0"}}`,
		"yarn.lock":    "",
		"index.js":     "import {AppRegistry} from 'react-native';\n",
	})

	res, out, err := runYes(t, newYesAPI().clients(&recordingInstaller{}), "--path", dir)

	require.NoError(t, err, string(out))
	require.NotEmpty(t, res.Init.Snippet)
	assert.Contains(t, res.Init.Snippet, "ReactNativeLDClient('****'")
	assert.NotContains(t, string(out), "mob-key")
}

// The key lives in .env. A second run with another key changes only .env and
// leaves the entry file as the first run wrote it.
func TestSetupYes_SecondRunWithAnotherKey_ChangesOnlyEnvFile(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{"package.json": `{"name":"app"}`, "package-lock.json": "{}", "index.js": "console.log('hi')\n"})

	first, _, err := runYes(t, newYesAPI().clients(&recordingInstaller{}), "--path", dir)
	require.NoError(t, err)
	entryAfterFirst, err := os.ReadFile(first.Init.FilePath)
	require.NoError(t, err)

	const second = "sdk-second-key-from-the-env-5555"
	t.Setenv("LAUNCHDARKLY_SDK_KEY", second)
	res, out, err := runYes(t, newYesAPI().clients(&recordingInstaller{}), "--path", dir)
	require.NoError(t, err, string(out))

	assert.True(t, res.Init.AlreadyInitialized)
	assert.False(t, res.Init.HardcodedSDKKey)
	entryAfterSecond, err := os.ReadFile(first.Init.FilePath)
	require.NoError(t, err)
	assert.Equal(t, string(entryAfterFirst), string(entryAfterSecond), "the entry file must not change")
	envData, err := os.ReadFile(filepath.Join(dir, ".env"))
	require.NoError(t, err)
	assert.Equal(t, "LAUNCHDARKLY_SDK_KEY="+second+"\n", string(envData))
	ignoreData, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	require.NoError(t, err)
	assert.Equal(t, ".env\n", string(ignoreData))
	assert.NotContains(t, string(out), second)
}

// next_steps tells the agent where the key is and which variable the code reads.
func TestSetupYes_NextStepsNameEnvFileAndVariable(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{"package.json": `{"name":"app"}`, "package-lock.json": "{}", "index.js": ""})

	res, _, err := runYes(t, newYesAPI().clients(&recordingInstaller{}), "--path", dir)

	require.NoError(t, err)
	joined := strings.Join(res.NextSteps, "\n")
	assert.Contains(t, joined, "The SDK key is in "+filepath.Join(dir, ".env")+" as LAUNCHDARKLY_SDK_KEY.")
	assert.Contains(t, joined, "reads the key from that variable")
}

// An entry file from an earlier ldcli version has the key in its code. Setup
// leaves it alone and says what to change, with no key in the output.
func TestSetupYes_OldHardcodedKey_IsReported(t *testing.T) {
	dir := t.TempDir()
	const oldKey = "sdk-01234567-89ab-cdef-0123-456789abcdef"
	old := "const LaunchDarkly = require('@launchdarkly/node-server-sdk');\nconst ldClient = LaunchDarkly.init('" + oldKey + "');\n"
	writeFixture(t, dir, map[string]string{"package.json": `{"name":"app"}`, "package-lock.json": "{}", "index.js": old})

	res, out, err := runYes(t, newYesAPI().clients(&recordingInstaller{}), "--path", dir)

	require.NoError(t, err, string(out))
	assert.True(t, res.Init.HardcodedSDKKey)
	assert.Contains(t, strings.Join(res.NextSteps, "\n"), "has an SDK key in its code from an earlier ldcli version")
	assert.NotContains(t, string(out), oldKey)
	entry, err := os.ReadFile(filepath.Join(dir, "index.js"))
	require.NoError(t, err)
	assert.Equal(t, old, string(entry))
}

func TestSetupYes_Plaintext_MasksKey(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{"go.mod": "module example.com/app\n", "main.go": "package main\n"})
	args := []string{"setup", "--yes", "--access-token", yesToken, "--base-uri", yesBaseURI, "--path", dir}

	stdout, stderr, err := cmd.CallCmdCapturingStderr(t, newYesAPI().clients(&recordingInstaller{}),
		analytics.NoopClientFn{}.Tracker(), args)

	require.NoError(t, err)
	assert.Contains(t, string(stdout), "SDK key: LAUNCHDARKLY_SDK_KEY=sdk-****-key in "+filepath.Join(dir, ".env"))
	assert.NotContains(t, string(stdout), yesSDKKey)
	assert.NotContains(t, string(stderr), yesSDKKey)
}

const claimedBody = `{"code":"pending_account_claimed","message":"This account was claimed. Run ` + "`ldcli login`" + `."}`

// claimedProjectsAPI answers the project list as the server answers the old
// pending token of a claimed account: 401 with the code pending_account_claimed.
func claimedProjectsAPI() yesAPI {
	api := newYesAPI()
	api.projects = &projects.MockClient{}
	api.projects.On("List", yesToken, yesBaseURI, int64(100), int64(0)).
		Return([]byte(nil), errors.NewLDAPIError(errors.NewAPIError([]byte(claimedBody), fmt.Errorf("401 Unauthorized"), nil)))
	return api
}

func TestSetupYes_ClaimedPendingToken_JSON(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{"go.mod": "module example.com/app\n"})

	_, out, err := runYes(t, claimedProjectsAPI().clients(&recordingInstaller{}), "--path", dir)

	require.Error(t, err, "the command exits with a non-zero status")
	assert.Empty(t, out)
	var body map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(err.Error()), &body), err.Error())
	assert.Equal(t, "pending_account_claimed", body["code"])
	assert.Equal(t, "This account was claimed. Run `ldcli login`.", body["message"])
	assert.Equal(t, "cannot list projects", body["step"])
}

func TestSetupYes_ClaimedPendingToken_Plaintext(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{"go.mod": "module example.com/app\n"})

	_, _, err := runYes(t, claimedProjectsAPI().clients(&recordingInstaller{}), "--path", dir, "--output", "plaintext")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot list projects: This account was claimed. Run `ldcli login`.")
	assert.NotContains(t, err.Error(), "unauthorized")
}

func TestSetupYes_PendingQuota_JSON(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{"go.mod": "module example.com/app\n"})
	message := "Pending accounts are limited to 1 flags. Claim this account to remove the limit: run `ldcli claim`."
	api := newYesAPI()
	api.flags = &flags.MockClient{}
	api.flags.On("Create", yesToken, yesBaseURI, "My New Flag", "my-new-flag", "default").
		Return([]byte(nil), errors.NewError(`{"code":"pending_account_quota_exceeded","message":"`+message+`","limit":"maxFlags","max":1}`))

	_, out, err := runYes(t, api.clients(&recordingInstaller{}), "--path", dir)

	require.Error(t, err, "the command exits with a non-zero status")
	assert.Empty(t, out)
	var body map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(err.Error()), &body), err.Error())
	assert.Equal(t, "pending_account_quota_exceeded", body["code"])
	assert.Equal(t, message, body["message"])
	assert.Equal(t, "maxFlags", body["limit"])
	assert.Equal(t, float64(1), body["max"])
	assert.Equal(t, `cannot create flag "my-new-flag" in project "default"`, body["step"])
}

func TestSetupYes_PendingQuota_Plaintext(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{"go.mod": "module example.com/app\n"})
	api := newYesAPI()
	api.flags = &flags.MockClient{}
	api.flags.On("Create", yesToken, yesBaseURI, "My New Flag", "my-new-flag", "default").
		Return([]byte(nil), errors.NewError(`{"code":"pending_account_quota_exceeded","message":"Pending accounts are limited to 1 flags.","limit":"maxFlags","max":1}`))

	_, _, err := runYes(t, api.clients(&recordingInstaller{}), "--path", dir, "--output", "plaintext")

	require.Error(t, err)
	assert.Contains(t, err.Error(), `cannot create flag "my-new-flag" in project "default": Pending accounts are limited to 1 flags. (code: pending_account_quota_exceeded)`)
}
