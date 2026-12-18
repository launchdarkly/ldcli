package setup

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInstallArgs_NodeSDKs(t *testing.T) {
	tests := []struct {
		sdkID   string
		pm      string
		wantCmd string
		wantPkg string
	}{
		{"react-client-sdk", "npm", "npm", "launchdarkly-react-client-sdk"},
		{"react-client-sdk", "yarn", "yarn", "launchdarkly-react-client-sdk"},
		{"react-client-sdk", "pnpm", "pnpm", "launchdarkly-react-client-sdk"},
		{"react-client-sdk", "bun", "bun", "launchdarkly-react-client-sdk"},
		{"react-client-sdk", "", "npm", "launchdarkly-react-client-sdk"},
		{"react-native", "npm", "npm", "@launchdarkly/react-native-client-sdk"},
		{"react-native", "bun", "bun", "@launchdarkly/react-native-client-sdk"},
		{"node-server", "npm", "npm", "@launchdarkly/node-server-sdk"},
		{"node-server", "yarn", "yarn", "@launchdarkly/node-server-sdk"},
		{"node-server", "pnpm", "pnpm", "@launchdarkly/node-server-sdk"},
		{"node-server", "bun", "bun", "@launchdarkly/node-server-sdk"},
		{"node-server", "", "npm", "@launchdarkly/node-server-sdk"},
		{"js-client-sdk", "npm", "npm", "launchdarkly-js-client-sdk"},
		{"js-client-sdk", "bun", "bun", "launchdarkly-js-client-sdk"},
	}

	for _, tt := range tests {
		t.Run(tt.sdkID+"/"+tt.pm, func(t *testing.T) {
			args, pkg := InstallArgs("", tt.sdkID, tt.pm)
			require.NotEmpty(t, args)
			assert.Equal(t, tt.wantCmd, args[0])
			assert.Equal(t, tt.wantPkg, pkg)
			assert.Contains(t, args, pkg)
		})
	}
}

// stubPath makes only the named executables appear to exist on PATH for the rest
// of the test.
func stubPath(t *testing.T, available ...string) {
	t.Helper()
	set := make(map[string]bool, len(available))
	for _, name := range available {
		set[name] = true
	}
	original := lookPath
	lookPath = func(name string) (string, error) {
		if set[name] {
			return "/usr/bin/" + name, nil
		}
		return "", exec.ErrNotFound
	}
	t.Cleanup(func() { lookPath = original })
}

func TestInstallArgs_Python(t *testing.T) {
	tests := []struct {
		packageManager string
		want           []string
	}{
		// IsInstalled calls InstallArgs with no package manager.
		{"", []string{"pip", "install", "launchdarkly-server-sdk"}},
		{"pip", []string{"pip", "install", "launchdarkly-server-sdk"}},
		{"poetry", []string{"poetry", "add", "launchdarkly-server-sdk"}},
		{"uv", []string{"uv", "add", "launchdarkly-server-sdk"}},
		{"pipenv", []string{"pipenv", "install", "launchdarkly-server-sdk"}},
		// Unrecognised values fall back to pip rather than being run as a command.
		{"conda", []string{"pip", "install", "launchdarkly-server-sdk"}},
	}
	for _, tt := range tests {
		t.Run(tt.packageManager, func(t *testing.T) {
			stubPath(t, "pip", "poetry", "uv", "pipenv")
			args, pkg := InstallArgs("", "python-server-sdk", tt.packageManager)
			assert.Equal(t, tt.want, args)
			assert.Equal(t, "launchdarkly-server-sdk", pkg)
		})
	}
}

func TestInstallArgs_Python_ResolvesAvailableTool(t *testing.T) {
	pkg := "launchdarkly-server-sdk"
	tests := []struct {
		name      string
		available []string
		want      []string
	}{
		// Recent macOS and Homebrew ship pip3 with no bare pip.
		{"only pip3", []string{"pip3", "python3"}, []string{"pip3", "install", pkg}},
		{"only pip", []string{"pip", "python"}, []string{"pip", "install", pkg}},
		// pip3 wins so a stale python2 pip is never chosen.
		{"both pip and pip3", []string{"pip", "pip3"}, []string{"pip3", "install", pkg}},
		// An interpreter is not a stand-in for pip: setup will not bootstrap tooling,
		// so the bare form is kept and Install warns rather than running it.
		{"interpreters but no pip", []string{"python3", "python"}, []string{"pip", "install", pkg}},
		{"nothing available", nil, []string{"pip", "install", pkg}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubPath(t, tt.available...)
			args, _ := InstallArgs("", "python-server-sdk", "")
			assert.Equal(t, tt.want, args)
		})
	}
}

func TestInstall_MissingToolReportsFailureNotExecError(t *testing.T) {
	stubPath(t) // nothing on PATH
	dir := t.TempDir()
	installer := PackageInstaller{
		run: func(string, []string) ([]byte, error) {
			t.Fatal("must not shell out to a tool that does not exist")
			return nil, nil
		},
	}

	result, err := installer.Install(dir, &DetectResult{SDKID: "python-server-sdk"})

	require.NoError(t, err)
	assert.True(t, result.Failed)
	assert.False(t, result.Success)
	assert.Contains(t, result.FailureReason, "pip is not installed or not on your PATH")
	assert.Contains(t, result.FailureReason, "python.org")
}

// A Python interpreter is not a substitute for pip: using it would mean installing
// tooling onto the user's machine, so setup warns instead.
func TestInstall_InterpreterWithoutPipWarnsAndRunsNothing(t *testing.T) {
	stubPath(t, "python3", "python")
	installer := PackageInstaller{
		run: func(string, []string) ([]byte, error) {
			t.Fatal("must not install anything when pip is absent")
			return nil, nil
		},
	}

	result, err := installer.Install(t.TempDir(), &DetectResult{SDKID: "python-server-sdk"})

	require.NoError(t, err)
	assert.True(t, result.Failed)
	assert.Contains(t, result.FailureReason, "pip is not installed or not on your PATH")
	assert.NotContains(t, result.FailureReason, "ensurepip")
}

func TestInstall_MissingNodeToolReportsFailure(t *testing.T) {
	stubPath(t) // npm absent
	installer := PackageInstaller{
		run: func(string, []string) ([]byte, error) {
			t.Fatal("must not shell out to a tool that does not exist")
			return nil, nil
		},
	}

	result, err := installer.Install(t.TempDir(), &DetectResult{SDKID: "node-server"})

	require.NoError(t, err)
	assert.True(t, result.Failed)
	assert.Contains(t, result.FailureReason, "npm is not installed")
}

func TestInstall_PresentToolRuns(t *testing.T) {
	stubPath(t, "npm")
	var ran []string
	installer := PackageInstaller{
		run: func(_ string, args []string) ([]byte, error) {
			ran = args
			return nil, nil
		},
	}

	result, err := installer.Install(t.TempDir(), &DetectResult{SDKID: "node-server"})

	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.False(t, result.Failed)
	assert.Equal(t, []string{"npm", "install", "@launchdarkly/node-server-sdk"}, ran)
}

func TestInstallArgs_Go(t *testing.T) {
	args, pkg := InstallArgs("", "go-server-sdk", "")
	require.NotEmpty(t, args)
	assert.Equal(t, "go", args[0])
	assert.Equal(t, "get", args[1])
	assert.Equal(t, "github.com/launchdarkly/go-server-sdk/v7", pkg)
}

func TestInstallArgs_Ruby(t *testing.T) {
	args, pkg := InstallArgs("", "ruby-server-sdk", "")
	require.NotEmpty(t, args)
	assert.Equal(t, "gem", args[0])
	assert.Equal(t, "launchdarkly-server-sdk", pkg)
}

// A Gemfile means Bundler owns the project's gems, so the SDK must be added to the
// Gemfile; `gem install` would leave the app unable to require it under bundler.
func TestInstallArgs_Ruby_Bundler(t *testing.T) {
	args, pkg := InstallArgs("", "ruby-server-sdk", "bundle")
	assert.Equal(t, []string{"bundle", "add", "launchdarkly-server-sdk"}, args)
	assert.Equal(t, "launchdarkly-server-sdk", pkg)
}

func TestInstallArgs_Android_BothSpellings(t *testing.T) {
	for _, id := range []string{"android", "android-client-sdk"} {
		args, pkg := InstallArgs("", id, "gradle")
		assert.Nil(t, args, "Android has no automated install command")
		assert.Equal(t, "com.launchdarkly:launchdarkly-android-client-sdk", pkg)
		assert.True(t, RequiresManualInstall(id))
	}
}

func TestInstallArgs_Dotnet(t *testing.T) {
	args, pkg := InstallArgs("", "dotnet-server-sdk", "")
	require.NotEmpty(t, args)
	assert.Equal(t, "dotnet", args[0])
	assert.Equal(t, "LaunchDarkly.ServerSdk", pkg)
}

func TestInstallArgs_ManualSDKs(t *testing.T) {
	tests := []struct {
		sdkID   string
		wantPkg string
	}{
		{"java-server-sdk", "com.launchdarkly:launchdarkly-java-server-sdk"},
		{"android", "com.launchdarkly:launchdarkly-android-client-sdk"},
		{"android-client-sdk", "com.launchdarkly:launchdarkly-android-client-sdk"},
		{"swift-client-sdk", "LaunchDarkly"},
		{"ios-client-sdk", "LaunchDarkly"},
		{"unknown-sdk-xyz", "unknown-sdk-xyz"}, // unknown falls back to SDK ID
	}
	for _, tt := range tests {
		t.Run(tt.sdkID, func(t *testing.T) {
			args, pkg := InstallArgs("", tt.sdkID, "")
			assert.Nil(t, args, "expected nil args for manual SDK %s", tt.sdkID)
			assert.Equal(t, tt.wantPkg, pkg)
		})
	}
}

func TestPackageInstaller_Install_Success(t *testing.T) {
	stubPath(t, "npm")
	var capturedDir string
	var capturedArgs []string

	installer := PackageInstaller{
		run: func(dir string, args []string) ([]byte, error) {
			capturedDir = dir
			capturedArgs = args
			return []byte("added 1 package"), nil
		},
	}

	result, err := installer.Install("/my/project", &DetectResult{
		SDKID:          "node-server",
		PackageManager: "npm",
	})

	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Equal(t, "node-server", result.SDKID)
	assert.Equal(t, "@launchdarkly/node-server-sdk", result.Package)
	assert.Equal(t, "npm install @launchdarkly/node-server-sdk", result.Command)
	assert.Equal(t, "/my/project", capturedDir)
	assert.Equal(t, []string{"npm", "install", "@launchdarkly/node-server-sdk"}, capturedArgs)
}

func TestPackageInstaller_Install_CommandFailure(t *testing.T) {
	stubPath(t, "npm")
	installer := PackageInstaller{
		run: func(dir string, args []string) ([]byte, error) {
			return []byte("npm ERR! not found"), errors.New("exit status 1")
		},
	}

	_, err := installer.Install("/tmp", &DetectResult{
		SDKID:          "node-server",
		PackageManager: "npm",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "npm install @launchdarkly/node-server-sdk")
	assert.Contains(t, err.Error(), "npm ERR! not found")
}

func TestPackageInstaller_Install_ManualSDK_ReturnsNoError(t *testing.T) {
	installer := PackageInstaller{}

	result, err := installer.Install("/tmp", &DetectResult{SDKID: "java-server-sdk"})

	require.NoError(t, err)
	assert.False(t, result.Success)
	assert.Equal(t, "java-server-sdk", result.SDKID)
	assert.Empty(t, result.Command)
}

func TestPackageInstaller_Install_AlreadyInstalled_SkipsCommand(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, "package.json"),
		[]byte(`{"dependencies":{"@launchdarkly/node-server-sdk":"^9.0.0"}}`), 0644))

	installer := PackageInstaller{
		run: func(_ string, _ []string) ([]byte, error) {
			t.Fatal("package manager must not run when the SDK is already installed")
			return nil, nil
		},
	}

	result, err := installer.Install(dir, &DetectResult{SDKID: "node-server", PackageManager: "npm"})

	require.NoError(t, err)
	assert.True(t, result.AlreadyInstalled)
	assert.True(t, result.Success)
	assert.Empty(t, result.Command)
}

func TestRequiresManualInstall(t *testing.T) {
	assert.True(t, RequiresManualInstall("java-server-sdk"))
	assert.True(t, RequiresManualInstall("swift-client-sdk"))
	assert.False(t, RequiresManualInstall("node-server"))
	assert.False(t, RequiresManualInstall("ruby-server-sdk"))
}

func TestPackageInstaller_Install_UnknownSDK_ReturnsError(t *testing.T) {
	installer := PackageInstaller{}

	_, err := installer.Install("/tmp", &DetectResult{SDKID: "totally-unknown-sdk"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown SDK")
}

func TestPackageInstaller_Install_DefaultRunner_UsedWhenNil(t *testing.T) {
	// PackageInstaller{} (zero value) should not panic — it uses execRun.
	// We test this by using a manual SDK so no real command is executed.
	installer := PackageInstaller{}

	result, err := installer.Install("/tmp", &DetectResult{SDKID: "android"})

	require.NoError(t, err)
	assert.False(t, result.Success)
}

// A related package that starts with the SDK's name is not the SDK. Treating it as
// installed skips the install and leaves the integration package without the SDK
// it depends on.
func TestIsInstalled_RelatedPackageIsNotTheSDK(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
		content  string
		sdkID    string
		want     bool
	}{
		{"node redis integration only", "package.json",
			`{"dependencies":{"@launchdarkly/node-server-sdk-redis":"^4.0.0"}}`, "node-server", false},
		{"node sdk present", "package.json",
			`{"dependencies":{"@launchdarkly/node-server-sdk":"^9.13.0"}}`, "node-server", true},
		{"node sdk alongside integration", "package.json",
			`{"dependencies":{"@launchdarkly/node-server-sdk":"^9.13.0","@launchdarkly/node-server-sdk-redis":"^4.0.0"}}`, "node-server", true},
		{"python otel plugin only", "requirements.txt",
			"launchdarkly-server-sdk-otel==1.0.0\n", "python-server-sdk", false},
		{"python sdk pinned", "requirements.txt",
			"launchdarkly-server-sdk==9.16.1\n", "python-server-sdk", true},
		{"ruby sdk in gemfile", "Gemfile",
			"gem 'launchdarkly-server-sdk', '~> 8.14'\n", "ruby-server-sdk", true},
		{"ruby related gem only", "Gemfile",
			"gem 'launchdarkly-server-sdk-redis-store'\n", "ruby-server-sdk", false},
		{"go module in go.mod", "go.mod",
			"require github.com/launchdarkly/go-server-sdk/v7 v7.15.5\n", "go-server-sdk", true},
		{"go sdk name as a prefix", "go.mod",
			"require github.com/launchdarkly/go-server-sdk/v7-fork v1.0.0\n", "go-server-sdk", false},
		{"dotnet telemetry package only", "App.csproj",
			`<PackageReference Include="LaunchDarkly.ServerSdk.Telemetry" Version="1.0.0" />`, "dotnet-server-sdk", false},
		{"dotnet sdk present", "App.csproj",
			`<PackageReference Include="LaunchDarkly.ServerSdk" Version="8.16.0" />`, "dotnet-server-sdk", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, tt.manifest), []byte(tt.content), 0600))

			assert.Equal(t, tt.want, IsInstalled(dir, tt.sdkID))
		})
	}
}

// Detection accepts a solution with no project file beside it, so the install has
// to find the project the solution refers to.
func TestIsInstalled_Dotnet_FindsNestedProject(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "MyApp.sln"), []byte(""), 0600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "src/MyApp"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "src/MyApp/MyApp.csproj"),
		[]byte(`<PackageReference Include="LaunchDarkly.ServerSdk" Version="8.16.0" />`), 0600))

	assert.True(t, IsInstalled(dir, "dotnet-server-sdk"))
}

func TestInstall_Dotnet_SolutionLayout_TargetsTheProject(t *testing.T) {
	stubPath(t, "dotnet")
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "MyApp.sln"), []byte(""), 0600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "src/MyApp"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "src/MyApp/MyApp.csproj"), []byte("<Project/>"), 0600))

	var got [][]string
	installer := PackageInstaller{run: func(_ string, args []string) ([]byte, error) {
		got = append(got, args)
		return nil, nil
	}}

	result, err := installer.Install(dir, &DetectResult{SDKID: "dotnet-server-sdk", PackageManager: "dotnet"})

	require.NoError(t, err)
	assert.True(t, result.Success)
	// A bare `dotnet add package` fails when the working directory holds no project.
	// The .env library goes to the same project.
	project := filepath.Join("src", "MyApp", "MyApp.csproj")
	assert.Equal(t, [][]string{
		{"dotnet", "add", "package", "LaunchDarkly.ServerSdk", "--project", project},
		{"dotnet", "add", "package", "DotNetEnv", "--project", project},
	}, got)
}

func TestInstall_Dotnet_SingleRootProject_RunsBareCommand(t *testing.T) {
	stubPath(t, "dotnet")
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "MyApp.csproj"), []byte("<Project/>"), 0600))

	var got [][]string
	installer := PackageInstaller{run: func(_ string, args []string) ([]byte, error) {
		got = append(got, args)
		return nil, nil
	}}

	_, err := installer.Install(dir, &DetectResult{SDKID: "dotnet-server-sdk", PackageManager: "dotnet"})

	require.NoError(t, err)
	assert.Equal(t, [][]string{
		{"dotnet", "add", "package", "LaunchDarkly.ServerSdk"},
		{"dotnet", "add", "package", "DotNetEnv"},
	}, got)
}

// Adding the SDK to an arbitrary assembly is worse than saying which projects exist.
func TestInstall_Dotnet_SeveralProjects_ReportsWhyItStopped(t *testing.T) {
	stubPath(t, "dotnet")
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "MyApp.sln"), []byte(""), 0600))
	for _, p := range []string{"src/Api/Api.csproj", "src/Worker/Worker.csproj"} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, filepath.Dir(p)), 0755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, p), []byte("<Project/>"), 0600))
	}

	ran := false
	installer := PackageInstaller{run: func(_ string, _ []string) ([]byte, error) {
		ran = true
		return nil, nil
	}}

	result, err := installer.Install(dir, &DetectResult{SDKID: "dotnet-server-sdk", PackageManager: "dotnet"})

	require.NoError(t, err)
	assert.False(t, ran, "a command that cannot succeed must not run")
	assert.True(t, result.Failed)
	assert.False(t, result.Success)
	assert.Contains(t, result.FailureReason, "--project")
	assert.Equal(t, "LaunchDarkly.ServerSdk", result.Package)
}

func TestInstall_Dotnet_NoProjectAtAll_ReportsWhyItStopped(t *testing.T) {
	stubPath(t, "dotnet")
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "MyApp.sln"), []byte(""), 0600))

	result, err := PackageInstaller{run: func(_ string, _ []string) ([]byte, error) {
		t.Fatal("install must not run without a project")
		return nil, nil
	}}.Install(dir, &DetectResult{SDKID: "dotnet-server-sdk", PackageManager: "dotnet"})

	require.NoError(t, err)
	assert.True(t, result.Failed)
	assert.Contains(t, result.FailureReason, "no .csproj")
}

// Build output can hold copies of project files and is large enough to matter.
func TestCsprojFiles_SkipsBuildOutput(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "MyApp.sln"), []byte(""), 0600))
	for _, p := range []string{"src/MyApp/MyApp.csproj", "src/MyApp/obj/Copy.csproj", "bin/Debug/Stale.csproj"} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, filepath.Dir(p)), 0755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, p), []byte("<Project/>"), 0600))
	}

	assert.Equal(t, []string{filepath.Join(dir, "src/MyApp/MyApp.csproj")}, csprojFiles(dir))
}

// The templates import the package InstallArgs installs; a mismatch means the user
// installs one package and the snippet requires another. These are the pairs where
// LaunchDarkly ships both a scoped and an unscoped package for the same SDK.
func TestInstallArgs_PackageMatchesTemplateImport(t *testing.T) {
	tests := []struct {
		sdkID      string
		wantImport string
	}{
		{"node-server", "@launchdarkly/node-server-sdk"},
		{"react-client-sdk", "launchdarkly-react-client-sdk"},
		{"react-native", "@launchdarkly/react-native-client-sdk"},
		{"js-client-sdk", "launchdarkly-js-client-sdk"},
	}
	for _, tt := range tests {
		t.Run(tt.sdkID, func(t *testing.T) {
			_, pkg := InstallArgs("", tt.sdkID, "npm")
			assert.Equal(t, tt.wantImport, pkg)

			rendered, err := RenderTemplate(tt.sdkID, InitConfig{})
			require.NoError(t, err)
			assert.Contains(t, rendered, "'"+tt.wantImport+"'",
				"template must import the package we install")

			esm, err := RenderTemplateForEntry(tt.sdkID, "src/main.ts", InitConfig{})
			require.NoError(t, err)
			assert.Contains(t, esm, "'"+tt.wantImport+"'",
				"ESM template must import the package we install")
		})
	}
}

// stubVirtualEnv controls what looks like an active virtualenv, so the suite is not
// affected by the environment it happens to run in.
func stubVirtualEnv(t *testing.T, dir string) {
	t.Helper()
	original := virtualEnv
	virtualEnv = func() string { return dir }
	t.Cleanup(func() { virtualEnv = original })
}

// fakeVenv creates the pip executable a virtualenv would have.
func fakeVenv(t *testing.T, root string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "bin"), 0755))
	pip := filepath.Join(root, "bin", "pip")
	require.NoError(t, os.WriteFile(pip, []byte("#!/bin/sh\n"), 0700))
	return pip
}

// A virtualenv is where a project's dependencies belong, and on a PEP 668
// interpreter it is the only place pip can write at all.
func TestInstallArgs_Python_PrefersProjectVirtualenv(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "pip3") // a system pip exists and must still lose
	dir := t.TempDir()
	pip := fakeVenv(t, filepath.Join(dir, ".venv"))

	args, _ := InstallArgs(dir, "python-server-sdk", "")

	assert.Equal(t, []string{pip, "install", "launchdarkly-server-sdk"}, args)
}

func TestInstallArgs_Python_AcceptsVenvDirectoryName(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t)
	dir := t.TempDir()
	pip := fakeVenv(t, filepath.Join(dir, "venv"))

	args, _ := InstallArgs(dir, "python-server-sdk", "")

	assert.Equal(t, []string{pip, "install", "launchdarkly-server-sdk"}, args)
}

func TestInstallArgs_Python_PrefersActiveVirtualenvOverProjectOne(t *testing.T) {
	stubPath(t, "pip3")
	active := t.TempDir()
	activePip := fakeVenv(t, active)
	stubVirtualEnv(t, active)
	project := t.TempDir()
	fakeVenv(t, filepath.Join(project, ".venv"))

	args, _ := InstallArgs(project, "python-server-sdk", "")

	assert.Equal(t, activePip, args[0], "the environment the user activated wins")
}

// Without a project directory there is nothing to search, and a relative lookup
// would reach into whatever directory the process happens to be in.
func TestInstallArgs_Python_NoDirDoesNotSearchRelatively(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "pip3")

	args, _ := InstallArgs("", "python-server-sdk", "")

	assert.Equal(t, []string{"pip3", "install", "launchdarkly-server-sdk"}, args)
}

// PEP 668: Homebrew and most current distros mark their Python as OS-managed, and
// pip refuses to write into it. The raw refusal tells the user nothing actionable.
func TestInstall_ExternallyManagedEnvironment_ExplainsVirtualenv(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "pip3")
	dir := t.TempDir()
	installer := PackageInstaller{
		run: func(string, []string) ([]byte, error) {
			return []byte("error: externally-managed-environment\n\n× This environment is externally managed"),
				errors.New("exit status 1")
		},
	}

	result, err := installer.Install(dir, &DetectResult{SDKID: "python-server-sdk"})

	require.NoError(t, err, "a recoverable refusal must not dead-end the flow")
	assert.True(t, result.Failed)
	assert.Contains(t, result.FailureReason, "managed by your operating system")
	assert.Contains(t, result.FailureReason, "python3 -m venv .venv")
	assert.Contains(t, result.FailureReason, dir)
	// Forcing past the refusal would risk breaking the OS's own Python.
	assert.NotContains(t, result.FailureReason, "break-system-packages")
}

// Any other install failure keeps its existing error path.
func TestInstall_OtherFailuresStillError(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "npm")
	installer := PackageInstaller{
		run: func(string, []string) ([]byte, error) {
			return []byte("npm ERR! network timeout"), errors.New("exit status 1")
		},
	}

	_, err := installer.Install(t.TempDir(), &DetectResult{SDKID: "node-server", PackageManager: "npm"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "network timeout")
}

// The install runs with its working directory set to the project, and a relative
// executable path is resolved after that change — so a relative project dir would
// have the dir applied twice and the install would fail with the venv found.
func TestInstallArgs_Python_VenvPathIsAbsoluteForARelativeDir(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "pip3")
	parent := t.TempDir()
	fakeVenv(t, filepath.Join(parent, "app", ".venv"))
	chdirTo(t, parent)

	args, _ := InstallArgs("app", "python-server-sdk", "")

	require.NotEmpty(t, args)
	assert.True(t, filepath.IsAbs(args[0]),
		"a relative pip path is resolved against the command's working directory: %s", args[0])
	assert.FileExists(t, args[0])
}

// An absolute project dir must be left as it is.
func TestInstallArgs_Python_VenvPathKeepsAbsoluteDir(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "pip3")
	dir := t.TempDir()
	pip := fakeVenv(t, filepath.Join(dir, ".venv"))

	args, _ := InstallArgs(dir, "python-server-sdk", "")

	assert.Equal(t, pip, args[0])
}

// chdirTo moves into dir for the duration of the test.
func chdirTo(t *testing.T, dir string) {
	t.Helper()
	original, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(dir))
	t.Cleanup(func() { _ = os.Chdir(original) })
}

// `uv venv` creates a virtualenv with no pip in it. Falling through to a pip on
// PATH would install outside the project, or be refused by PEP 668 and then advise
// creating the virtualenv already sitting there.
func TestInstall_VenvWithoutPip_ReportsItRatherThanUsingSystemPip(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "pip3")
	dir := t.TempDir()
	root := filepath.Join(dir, ".venv")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "bin"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "pyvenv.cfg"), []byte("home = /usr\n"), 0600))

	installer := PackageInstaller{
		run: func(string, []string) ([]byte, error) {
			t.Fatal("must not install with a pip outside the project's virtualenv")
			return nil, nil
		},
	}

	result, err := installer.Install(dir, &DetectResult{SDKID: "python-server-sdk"})

	require.NoError(t, err)
	assert.True(t, result.Failed)
	assert.Contains(t, result.FailureReason, "has no pip")
	assert.Contains(t, result.FailureReason, root)
	assert.Contains(t, result.FailureReason, "uv pip install launchdarkly-server-sdk")
	// Do not offer a command that would install outside the virtualenv.
	assert.Empty(t, result.Command)
}

// A manager that owns its own environment is unaffected by a pip-less virtualenv.
func TestInstall_VenvWithoutPip_LeavesUvAlone(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "uv")
	dir := t.TempDir()
	root := filepath.Join(dir, ".venv")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "bin"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "pyvenv.cfg"), []byte("home = /usr\n"), 0600))

	var ran [][]string
	installer := PackageInstaller{
		run: func(_ string, args []string) ([]byte, error) { ran = append(ran, args); return nil, nil },
	}

	result, err := installer.Install(dir, &DetectResult{SDKID: "python-server-sdk", PackageManager: "uv"})

	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Equal(t, [][]string{{"uv", "add", "launchdarkly-server-sdk"}, {"uv", "add", "python-dotenv"}}, ran)
}

// The PEP 668 reason says not to run that pip, so the done screen must not offer it
// back as "install it yourself with".
func TestInstall_ExternallyManaged_OffersNoCommand(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "pip3")
	installer := PackageInstaller{
		run: func(string, []string) ([]byte, error) {
			return []byte("error: externally-managed-environment"), errors.New("exit status 1")
		},
	}

	result, err := installer.Install(t.TempDir(), &DetectResult{SDKID: "python-server-sdk"})

	require.NoError(t, err)
	assert.True(t, result.Failed)
	assert.Empty(t, result.Command, "the screen would offer the pip the reason says not to run")
}

// The plan screen, --dry-run and the picker all read InstallArgs, and a command shown
// there is one a reader may run by hand. With a pip-less virtualenv present, none of
// them may name a pip from PATH: running it installs outside the project.
func TestInstallArgs_Python_PipLessVenvNeverPreviewsSystemPip(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "pip3", "pip")
	dir := t.TempDir()
	root := filepath.Join(dir, ".venv")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "bin"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "pyvenv.cfg"), []byte("home = /usr\n"), 0600))

	args, _ := InstallArgs(dir, "python-server-sdk", "")

	require.NotEmpty(t, args)
	assert.Equal(t, filepath.Join(root, "bin", "pip"), args[0],
		"the preview names a pip outside the project's virtualenv")
	assert.NotContains(t, filepath.Base(args[0]), "pip3")
}

// A virtualenv that does have pip is still used, and the preview matches.
func TestInstallArgs_Python_SeededVenvPreviewMatchesRun(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "pip3")
	dir := t.TempDir()
	pip := fakeVenv(t, filepath.Join(dir, ".venv"))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".venv", "pyvenv.cfg"), []byte("home = /usr\n"), 0600))

	args, _ := InstallArgs(dir, "python-server-sdk", "")

	assert.Equal(t, []string{pip, "install", "launchdarkly-server-sdk"}, args)
}

// With no virtualenv at all, a pip from PATH is still the right answer.
func TestInstallArgs_Python_NoVenvStillUsesPath(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "pip3")

	args, _ := InstallArgs(t.TempDir(), "python-server-sdk", "")

	assert.Equal(t, []string{"pip3", "install", "launchdarkly-server-sdk"}, args)
}

// A bare pip install leaves requirements.txt untouched, so a fresh checkout and CI
// do not get the SDK. poetry, uv, pipenv and pdm record it themselves and Ruby gets
// `bundle add`; pip has no equivalent, and editing someone's manifest unasked is not
// something setup does — so it says what is missing.
func TestInstall_PipLeavesManifestUnrecorded_Warns(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "pip3")
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "requirements.txt"), []byte("flask\n"), 0600))
	installer := PackageInstaller{run: func(string, []string) ([]byte, error) { return nil, nil }}

	result, err := installer.Install(dir, &DetectResult{SDKID: "python-server-sdk"})

	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Contains(t, result.Warning, "did not record it in requirements.txt")
	assert.Contains(t, result.Warning, "launchdarkly-server-sdk")
}

func TestInstall_PipManifestAlreadyRecorded_NoWarning(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "pip3")
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "requirements.txt"),
		[]byte("flask\nlaunchdarkly-server-sdk\npython-dotenv\n"), 0600))
	installer := PackageInstaller{run: func(string, []string) ([]byte, error) { return nil, nil }}

	result, err := installer.Install(dir, &DetectResult{SDKID: "python-server-sdk"})

	require.NoError(t, err)
	assert.Empty(t, result.Warning)
}

// The managers that record the dependency themselves must not be nagged about it.
func TestInstall_ManagersThatRecordDependencies_NoWarning(t *testing.T) {
	// pdm arrives with the confidence work; these are the managers this build drives.
	for _, pm := range []string{"uv", "poetry", "pipenv"} {
		t.Run(pm, func(t *testing.T) {
			stubVirtualEnv(t, "")
			stubPath(t, pm)
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "requirements.txt"), []byte("flask\n"), 0600))
			installer := PackageInstaller{run: func(string, []string) ([]byte, error) { return nil, nil }}

			result, err := installer.Install(dir, &DetectResult{SDKID: "python-server-sdk", PackageManager: pm})

			require.NoError(t, err)
			assert.True(t, result.Success)
			assert.Empty(t, result.Warning)
		})
	}
}

// Windows keeps a virtualenv's pip in Scripts, so naming bin would point the plan at
// a path the environment never has.
func TestVenvPipLayouts_PlatformFirst(t *testing.T) {
	layouts := venvPipLayouts()
	require.Len(t, layouts, 2)
	if runtime.GOOS == "windows" {
		assert.Contains(t, layouts[0], "Scripts")
	} else {
		assert.Contains(t, layouts[0], "bin")
	}
	assert.NotEqual(t, layouts[0], layouts[1], "both layouts are still considered")
}

// A related package pinned in the manifest is not the SDK. Reading it as one would
// suppress the warning while the project still lacks the dependency.
func TestInstall_RelatedPackagePinned_StillWarns(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "pip3")
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "requirements.txt"),
		[]byte("flask\nlaunchdarkly-server-sdk-otel==1.2.0\n"), 0600))
	installer := PackageInstaller{run: func(string, []string) ([]byte, error) { return nil, nil }}

	result, err := installer.Install(dir, &DetectResult{SDKID: "python-server-sdk"})

	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Contains(t, result.Warning, "did not record it in requirements.txt")
}

// A pinned version of the SDK itself does count as recorded.
func TestInstall_PinnedSdkVersion_NoWarning(t *testing.T) {
	stubVirtualEnv(t, "")
	stubPath(t, "pip3")
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "requirements.txt"),
		[]byte("flask\nlaunchdarkly-server-sdk==9.16.1\npython-dotenv==1.0.1\n"), 0600))
	installer := PackageInstaller{run: func(string, []string) ([]byte, error) { return nil, nil }}

	result, err := installer.Install(dir, &DetectResult{SDKID: "python-server-sdk"})

	require.NoError(t, err)
	assert.Empty(t, result.Warning)
}

// Corepack needs one exact version, so both a missing version and a range stop the
// manager running. Repairing someone's manifest is not ours to do, so the failure
// has to say what is wrong.
func TestInstall_BadPackageManagerSpec_ExplainsIt(t *testing.T) {
	for _, out := range []string{
		`No version specified for pnpm in "packageManager" of package.json`,
		"Invalid package manager specification in package.json (pnpm@^11.13.0); expected a semver version",
	} {
		t.Run(out[:24], func(t *testing.T) {
			stubVirtualEnv(t, "")
			stubPath(t, "pnpm")
			installer := PackageInstaller{
				run: func(string, []string) ([]byte, error) {
					return []byte(out), errors.New("exit status 1")
				},
			}

			result, err := installer.Install(t.TempDir(), &DetectResult{
				SDKID: "node-server", PackageManager: "pnpm",
			})

			require.NoError(t, err, "a malformed manifest must not dead-end the flow")
			assert.True(t, result.Failed)
			assert.Contains(t, result.FailureReason, "packageManager field")
			assert.Contains(t, result.FailureReason, "one exact version")
			assert.Contains(t, result.FailureReason, "pnpm@11.13.0")
		})
	}
}

// Only a Node failure about package.json may be answered with advice about that
// file. Another ecosystem's error keeps its own text, whatever phrases it contains.
func TestInstall_OtherEcosystemErrorsKeepTheirText(t *testing.T) {
	for _, out := range []string{
		"ERROR:  Could not find a valid gem 'x' (>= 0), here is why:\n  No version specified",
		"ERROR: Could not find a version that satisfies the requirement x; expected a semver version",
		"go: module x: invalid version: expected a semver version",
	} {
		t.Run(out[:20], func(t *testing.T) {
			stubVirtualEnv(t, "")
			stubPath(t, "npm")
			installer := PackageInstaller{
				run: func(string, []string) ([]byte, error) {
					return []byte(out), errors.New("exit status 1")
				},
			}

			_, err := installer.Install(t.TempDir(), &DetectResult{
				SDKID: "node-server", PackageManager: "npm",
			})

			require.Error(t, err, "the real failure must reach the caller")
			assert.Contains(t, err.Error(), out, "the real error text is kept")
			assert.NotContains(t, err.Error(), "packageManager field")
		})
	}
}

// The init code reads .env with a small library, so Install adds it with the same
// tool as the SDK.
func TestInstall_AddsEnvLoader(t *testing.T) {
	tests := []struct {
		sdkID, pm, tool string
		want            [][]string
	}{
		{"python-server-sdk", "poetry", "poetry", [][]string{{"poetry", "add", "launchdarkly-server-sdk"}, {"poetry", "add", "python-dotenv"}}},
		{"go-server-sdk", "go", "go", [][]string{{"go", "get", "github.com/launchdarkly/go-server-sdk/v7"}, {"go", "get", "github.com/joho/godotenv"}}},
		{"ruby-server-sdk", "bundle", "bundle", [][]string{{"bundle", "add", "launchdarkly-server-sdk"}, {"bundle", "add", "dotenv"}}},
		{"node-server", "npm", "npm", [][]string{{"npm", "install", "@launchdarkly/node-server-sdk"}}},
	}
	for _, tt := range tests {
		t.Run(tt.sdkID, func(t *testing.T) {
			stubVirtualEnv(t, "")
			stubPath(t, tt.tool)
			var ran [][]string
			installer := PackageInstaller{run: func(_ string, args []string) ([]byte, error) {
				ran = append(ran, args)
				return nil, nil
			}}

			result, err := installer.Install(t.TempDir(), &DetectResult{SDKID: tt.sdkID, PackageManager: tt.pm})

			require.NoError(t, err)
			assert.True(t, result.Success)
			assert.Equal(t, tt.want, ran)
			if len(tt.want) == 2 {
				assert.Equal(t, strings.Join(tt.want[1], " "), result.EnvLoaderCommand)
				assert.NotEmpty(t, result.EnvLoaderPackage)
			} else {
				assert.Empty(t, result.EnvLoaderPackage, "Node.js needs no library")
			}
		})
	}
}

// A project that already has the SDK still gets the .env library, and a project
// that has both gets nothing.
func TestInstall_EnvLoader_SkipsWhatTheProjectHas(t *testing.T) {
	stubPath(t, "bundle")
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Gemfile"), []byte("gem \"launchdarkly-server-sdk\"\n"), 0600))
	var ran [][]string
	installer := PackageInstaller{run: func(_ string, args []string) ([]byte, error) {
		ran = append(ran, args)
		return nil, nil
	}}

	result, err := installer.Install(dir, &DetectResult{SDKID: "ruby-server-sdk", PackageManager: "bundle"})
	require.NoError(t, err)
	assert.True(t, result.AlreadyInstalled)
	assert.Equal(t, [][]string{{"bundle", "add", "dotenv"}}, ran)

	require.NoError(t, os.WriteFile(filepath.Join(dir, "Gemfile"),
		[]byte("gem \"launchdarkly-server-sdk\"\ngem \"dotenv\"\n"), 0600))
	ran = nil
	result, err = installer.Install(dir, &DetectResult{SDKID: "ruby-server-sdk", PackageManager: "bundle"})
	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Empty(t, ran)
	assert.Empty(t, result.EnvLoaderCommand)
}

func TestInstall_EnvLoaderFailure_FailsTheInstall(t *testing.T) {
	stubPath(t, "go")
	installer := PackageInstaller{run: func(_ string, args []string) ([]byte, error) {
		if args[len(args)-1] == "github.com/joho/godotenv" {
			return []byte("no network"), errors.New("exit status 1")
		}
		return nil, nil
	}}

	result, err := installer.Install(t.TempDir(), &DetectResult{SDKID: "go-server-sdk", PackageManager: "go"})

	require.NoError(t, err)
	assert.False(t, result.Success)
	assert.True(t, result.Failed)
	assert.Equal(t, "go get github.com/joho/godotenv", result.Command)
	assert.Contains(t, result.FailureReason, "no network")
}

func TestInstall_Java_NamesTheEnvLoader(t *testing.T) {
	result, err := PackageInstaller{}.Install(t.TempDir(), &DetectResult{SDKID: "java-server-sdk"})
	require.NoError(t, err)
	assert.False(t, result.Success)
	assert.Equal(t, "io.github.cdimascio:dotenv-java", result.EnvLoaderPackage)
}

func TestPlannedInstallCommand(t *testing.T) {
	stubVirtualEnv(t, "")
	assert.Equal(t, "go get github.com/launchdarkly/go-server-sdk/v7 && go get github.com/joho/godotenv",
		PlannedInstallCommand("", "go-server-sdk", "go"))
	assert.Equal(t, "npm install @launchdarkly/node-server-sdk", PlannedInstallCommand("", "node-server", "npm"))

	// A project that has the SDK still needs the library, and then nothing.
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("require github.com/launchdarkly/go-server-sdk/v7 v7.0.0\n"), 0600))
	assert.Equal(t, "go get github.com/joho/godotenv", PlannedInstallCommand(dir, "go-server-sdk", "go"))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("require (\n\tgithub.com/launchdarkly/go-server-sdk/v7 v7.0.0\n\tgithub.com/joho/godotenv v1.5.1\n)\n"), 0600))
	assert.Equal(t, "", PlannedInstallCommand(dir, "go-server-sdk", "go"))
}
