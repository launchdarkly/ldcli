package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderTemplate(t *testing.T) {
	cfg := InitConfig{
		SDKKey:       "sdk-test-key-123",
		ClientSideID: "client-id-456",
		MobileKey:    "mob-key-789",
		FlagKey:      "my-test-flag",
	}

	tests := []struct {
		name       string
		sdkID      string
		wantSubstr string
	}{
		{"node-server", "node-server", "process.env.LAUNCHDARKLY_SDK_KEY"},
		{"react-client-sdk", "react-client-sdk", "client-id-456"},
		{"react-native", "react-native", "mob-key-789"},
		{"js-client-sdk", "js-client-sdk", "my-test-flag"},
		{"swift-client-sdk", "swift-client-sdk", "mob-key-789"},
		{"android-client-sdk", "android-client-sdk", "mob-key-789"},
		{"java-server-sdk", "java-server-sdk", `dotenv.get("LAUNCHDARKLY_SDK_KEY")`},
		{"ruby-server-sdk", "ruby-server-sdk", `ENV["LAUNCHDARKLY_SDK_KEY"]`},
		{"go-server-sdk", "go-server-sdk", `os.Getenv("LAUNCHDARKLY_SDK_KEY")`},
		{"python-server-sdk", "python-server-sdk", `os.environ.get("LAUNCHDARKLY_SDK_KEY")`},
		{"dotnet-server-sdk", "dotnet-server-sdk", `GetEnvironmentVariable("LAUNCHDARKLY_SDK_KEY")`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := RenderTemplate(tt.sdkID, cfg)
			require.NoError(t, err)
			assert.Contains(t, result, tt.wantSubstr)
			// No template writes the server-side SDK key into code.
			assert.NotContains(t, result, cfg.SDKKey)
		})
	}
}

// TestServerTemplates_ReadKeyFromEnv checks each server template: it reads the
// key from LAUNCHDARKLY_SDK_KEY, loads .env, and stops with a clear error when
// the variable is not set.
func TestServerTemplates_ReadKeyFromEnv(t *testing.T) {
	tests := []struct {
		sdkID    string
		entry    string
		loadsEnv string
		stops    string
	}{
		{"node-server", "index.js", "process.loadEnvFile();", "throw new Error('LAUNCHDARKLY_SDK_KEY is not set."},
		{"node-server", "index.mjs", "process.loadEnvFile();", "throw new Error('LAUNCHDARKLY_SDK_KEY is not set."},
		{"python-server-sdk", "main.py", "load_dotenv()", `raise RuntimeError("LAUNCHDARKLY_SDK_KEY is not set.`},
		{"ruby-server-sdk", "main.rb", "require 'dotenv/load'", `raise "LAUNCHDARKLY_SDK_KEY is not set.`},
		{"go-server-sdk", "main.go", "godotenv.Load()", `log.Fatal("LAUNCHDARKLY_SDK_KEY is not set.`},
		{"dotnet-server-sdk", "Program.cs", "DotNetEnv.Env.NoClobber().Load();", `throw new System.InvalidOperationException("LAUNCHDARKLY_SDK_KEY is not set.`},
		{"java-server-sdk", "Main.java", "Dotenv.configure().ignoreIfMissing().load()", `throw new IllegalStateException("LAUNCHDARKLY_SDK_KEY is not set.`},
	}
	for _, tt := range tests {
		t.Run(tt.sdkID+"/"+tt.entry, func(t *testing.T) {
			out, err := RenderTemplateForEntry(tt.sdkID, tt.entry, InitConfig{SDKKey: "sdk-must-not-appear", FlagKey: "f"})
			require.NoError(t, err)
			assert.Contains(t, out, "LAUNCHDARKLY_SDK_KEY")
			assert.Contains(t, out, tt.loadsEnv)
			assert.Contains(t, out, tt.stops)
			assert.NotContains(t, out, "sdk-must-not-appear")
		})
	}
}

// The append-safe templates must not put a generic import, such as "import os",
// in the import section: alreadyInitialized matches any import line, so a file
// that only imports os would count as set up and get no init code.
func TestAppendSafeTemplates_ImportsNameOnlyTheSDK(t *testing.T) {
	for sdkID := range appendSafeSDKs {
		out, err := RenderTemplate(sdkID, InitConfig{FlagKey: "f"})
		require.NoError(t, err)
		imports, _ := splitInitSections(out)
		for _, line := range strings.Split(imports, "\n") {
			assert.Regexp(t, `(?i)launchdarkly|ldclient`, line, "%s import line %q", sdkID, line)
		}
	}
}

func TestRenderTemplateUnknownSDK(t *testing.T) {
	_, err := RenderTemplate("nonexistent-sdk", InitConfig{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no initialization template")
	assert.Contains(t, err.Error(), "see docs")
}

func TestRenderTemplateUnknownSDK_KnownDocsPath(t *testing.T) {
	_, err := RenderTemplate("php-server-sdk", InitConfig{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "https://launchdarkly.com/docs/sdk/server-side/php")
}

func TestHasTemplate(t *testing.T) {
	assert.True(t, HasTemplate("node-server"))
	assert.True(t, HasTemplate("react-client-sdk"))
	// The detector emits "android"; "android-client-sdk" stays as an alias so any
	// caller still passing the old ID keeps working.
	assert.True(t, HasTemplate("android"))
	assert.True(t, HasTemplate("android-client-sdk"))
	assert.False(t, HasTemplate("nonexistent-sdk"))
}

func TestSupportedSDKIDs(t *testing.T) {
	ids := SupportedSDKIDs()
	assert.Len(t, ids, 12)
	assert.Contains(t, ids, "node-server")
	assert.Contains(t, ids, "react-client-sdk")
	assert.Contains(t, ids, "go-server-sdk")
}

func TestInjectIntoFile_NewFile(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "index.js")

	initializer := Initializer{}
	result, err := initializer.InjectIntoFile("node-server", filePath, InitConfig{
		SDKKey:  "test-key",
		FlagKey: "test-flag",
	})

	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Equal(t, "node-server", result.SDKID)

	content, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Contains(t, string(content), "process.env.LAUNCHDARKLY_SDK_KEY")
	assert.NotContains(t, string(content), "test-key")
	assert.Contains(t, string(content), "test-flag")
}

func TestInjectIntoFile_ExistingFile(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "app.js")

	err := os.WriteFile(filePath, []byte("// existing code\nconsole.log('hello');\n"), 0644)
	require.NoError(t, err)

	initializer := Initializer{}
	result, err := initializer.InjectIntoFile("node-server", filePath, InitConfig{
		SDKKey:  "test-key",
		FlagKey: "test-flag",
	})

	require.NoError(t, err)
	assert.True(t, result.Success)

	content, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Contains(t, string(content), "existing code")
	assert.Contains(t, string(content), "process.env.LAUNCHDARKLY_SDK_KEY")
}

// A shebang only works as the very first bytes of a file, and Python and Ruby only
// read an encoding cookie on the first two lines. Injecting imports above either one
// leaves the entry point unrunnable, which is how Django's manage.py arrives.
func TestInjectIntoFile_KeepsPrologueFirst(t *testing.T) {
	tests := []struct {
		name     string
		sdkID    string
		fileName string
		existing string
		wantHead string
	}{
		{
			name:     "shebang stays on the first line",
			sdkID:    "python-server-sdk",
			fileName: "manage.py",
			existing: "#!/usr/bin/env python\nimport os\n",
			wantHead: "#!/usr/bin/env python\n",
		},
		{
			name:     "encoding cookie stays within the first two lines",
			sdkID:    "python-server-sdk",
			fileName: "main.py",
			existing: "#!/usr/bin/env python\n# -*- coding: utf-8 -*-\nimport os\n",
			wantHead: "#!/usr/bin/env python\n# -*- coding: utf-8 -*-\n",
		},
		{
			name:     "cookie without a shebang stays first",
			sdkID:    "ruby-server-sdk",
			fileName: "main.rb",
			existing: "# coding: utf-8\nputs 'hi'\n",
			wantHead: "# coding: utf-8\n",
		},
		{
			name:     "shebang with no trailing newline still gets one",
			sdkID:    "node-server",
			fileName: "cli.js",
			existing: "#!/usr/bin/env node",
			wantHead: "#!/usr/bin/env node\n",
		},
		{
			name:     "future imports stay above other imports",
			sdkID:    "python-server-sdk",
			fileName: "app.py",
			existing: "from __future__ import annotations\n\nimport os\n",
			wantHead: "from __future__ import annotations\n",
		},
		{
			name:     "docstring stays first and future imports follow it",
			sdkID:    "python-server-sdk",
			fileName: "svc.py",
			existing: "#!/usr/bin/env python3\n\"\"\"Service entry point.\"\"\"\n\nfrom __future__ import annotations\n\nimport os\n",
			wantHead: "#!/usr/bin/env python3\n\"\"\"Service entry point.\"\"\"\n\nfrom __future__ import annotations\n",
		},
		{
			name:     "multi-line docstring stays first",
			sdkID:    "python-server-sdk",
			fileName: "multi.py",
			existing: "'''\nService entry point.\n'''\nimport os\n",
			wantHead: "'''\nService entry point.\n'''\n",
		},
		{
			name:     "parenthesized future import is kept whole",
			sdkID:    "python-server-sdk",
			fileName: "paren.py",
			existing: "from __future__ import (\n    annotations,\n    generator_stop,\n)\nimport os\n",
			wantHead: "from __future__ import (\n    annotations,\n    generator_stop,\n)\n",
		},
		{
			name:     "ruby magic comment stays above code",
			sdkID:    "ruby-server-sdk",
			fileName: "main.rb",
			existing: "#!/usr/bin/env ruby\n# frozen_string_literal: true\n\nputs 'hi'\n",
			wantHead: "#!/usr/bin/env ruby\n# frozen_string_literal: true\n",
		},
		{
			name:     "use strict stays the first statement",
			sdkID:    "node-server",
			fileName: "index.js",
			existing: "'use strict';\nconsole.log('hi');\n",
			wantHead: "'use strict';\n",
		},
		{
			name:     "use strict below a block comment header stays first",
			sdkID:    "node-server",
			fileName: "licensed.js",
			existing: "/*\n * Copyright someone.\n */\n'use strict';\nconsole.log('hi');\n",
			wantHead: "/*\n * Copyright someone.\n */\n'use strict';\n",
		},
		{
			name:     "single-line block comment header stays first",
			sdkID:    "node-server",
			fileName: "oneline.js",
			existing: "/* @flow */\n'use strict';\nconsole.log('hi');\n",
			wantHead: "/* @flow */\n'use strict';\n",
		},
		{
			name:     "use strict with a trailing comment stays first",
			sdkID:    "node-server",
			fileName: "trailing.js",
			existing: "'use strict'; // required\nconsole.log('hi');\n",
			wantHead: "'use strict'; // required\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			filePath := filepath.Join(dir, tt.fileName)
			require.NoError(t, os.WriteFile(filePath, []byte(tt.existing), 0644))

			initializer := Initializer{}
			result, err := initializer.InjectIntoFile(tt.sdkID, filePath, InitConfig{
				SDKKey:  "test-key",
				FlagKey: "test-flag",
			})
			require.NoError(t, err)
			require.True(t, result.Success)

			content, err := os.ReadFile(filePath)
			require.NoError(t, err)
			assert.True(t, strings.HasPrefix(string(content), tt.wantHead),
				"file must still start with %q, got:\n%s", tt.wantHead, content)
			assert.Contains(t, string(content), "LAUNCHDARKLY_SDK_KEY", "init code must still be injected")
		})
	}
}

// A CommonJS require does not run in an ESM or TypeScript entry point, and those are
// exactly what detection picks for Next.js and NestJS. Injecting the wrong module
// syntax reports success on code that fails at startup.
func TestInjectIntoFile_MatchesEntryModuleSyntax(t *testing.T) {
	tests := []struct {
		name        string
		entry       string
		packageJSON string
		wantImport  string
		notImport   string
	}{
		{
			name:       "typescript entry uses import",
			entry:      "src/main.ts",
			wantImport: "import * as LaunchDarkly from '@launchdarkly/node-server-sdk'",
			notImport:  "require(",
		},
		{
			name:       "next instrumentation uses import",
			entry:      "instrumentation.ts",
			wantImport: "import * as LaunchDarkly",
			notImport:  "require(",
		},
		{
			name:       "mjs entry uses import",
			entry:      "index.mjs",
			wantImport: "import * as LaunchDarkly",
			notImport:  "require(",
		},
		{
			name:        "plain js in a module package uses import",
			entry:       "index.js",
			packageJSON: `{"name":"app","type":"module"}`,
			wantImport:  "import * as LaunchDarkly",
			notImport:   "require(",
		},
		{
			name:        "plain js in a commonjs package uses require",
			entry:       "index.js",
			packageJSON: `{"name":"app"}`,
			wantImport:  "require('@launchdarkly/node-server-sdk')",
			notImport:   "import * as",
		},
		{
			name:        "cjs entry uses require even in a module package",
			entry:       "index.cjs",
			packageJSON: `{"name":"app","type":"module"}`,
			wantImport:  "require('@launchdarkly/node-server-sdk')",
			notImport:   "import * as",
		},
		{
			name:       "js entry with no package.json uses require",
			entry:      "index.js",
			wantImport: "require('@launchdarkly/node-server-sdk')",
			notImport:  "import * as",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.packageJSON != "" {
				require.NoError(t, os.WriteFile(filepath.Join(dir, "package.json"), []byte(tt.packageJSON), 0644))
			}
			filePath := filepath.Join(dir, tt.entry)
			require.NoError(t, os.MkdirAll(filepath.Dir(filePath), 0755))

			initializer := Initializer{}
			result, err := initializer.InjectIntoFile("node-server", filePath, InitConfig{
				SDKKey:  "test-key",
				FlagKey: "test-flag",
			})
			require.NoError(t, err)
			require.True(t, result.Success)

			content, err := os.ReadFile(filePath)
			require.NoError(t, err)
			assert.Contains(t, string(content), tt.wantImport)
			assert.NotContains(t, string(content), tt.notImport)
		})
	}
}

func TestInjectIntoFile_NewFile_OmitsSeparator(t *testing.T) {
	sdks := []struct {
		sdkID    string
		filename string
	}{
		{"python-server-sdk", "init_ld.py"},
		{"ruby-server-sdk", "init_ld.rb"},
		{"node-server", "index.js"},
	}

	for _, tt := range sdks {
		t.Run(tt.sdkID, func(t *testing.T) {
			dir := t.TempDir()
			filePath := filepath.Join(dir, tt.filename)

			initializer := Initializer{}
			result, err := initializer.InjectIntoFile(tt.sdkID, filePath, InitConfig{
				SDKKey:  "test-key",
				FlagKey: "test-flag",
			})

			require.NoError(t, err)
			assert.True(t, result.Success)

			content, err := os.ReadFile(filePath)
			require.NoError(t, err)
			assert.NotContains(t, string(content), "// --- init ---")
		})
	}
}

func TestInjectIntoFile_AndroidClientSdk_ReturnsGuidance(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "MainActivity.java")

	initializer := Initializer{}
	result, err := initializer.InjectIntoFile("android-client-sdk", filePath, InitConfig{
		MobileKey: "mob-test-key",
		FlagKey:   "test-flag",
	})

	require.NoError(t, err)
	// Android is a scoped language: statements can't live at file scope, so we
	// return guidance rather than write a broken file.
	assert.False(t, result.Success)
	assert.Equal(t, "android-client-sdk", result.SDKID)
	assert.Contains(t, result.Snippet, "mob-test-key")
	assert.NotEmpty(t, result.DocsURL)

	// The file must not have been created.
	_, statErr := os.Stat(filePath)
	assert.True(t, os.IsNotExist(statErr), "guidance-only SDK must not create the file")
}

func TestInjectIntoFile_Go_ReturnsGuidanceDoesNotModifyFile(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "main.go")

	existing := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n"
	err := os.WriteFile(filePath, []byte(existing), 0644)
	require.NoError(t, err)

	initializer := Initializer{}
	result, err := initializer.InjectIntoFile("go-server-sdk", filePath, InitConfig{
		SDKKey:  "sdk-test-key",
		FlagKey: "test-flag",
	})

	require.NoError(t, err)
	// Go statements are illegal at file scope, so appending would not compile.
	// We return the snippet as guidance and leave the file untouched.
	assert.False(t, result.Success)
	assert.NotContains(t, result.Snippet, "sdk-test-key")
	assert.Contains(t, result.Snippet, `os.Getenv("LAUNCHDARKLY_SDK_KEY")`)
	assert.Contains(t, result.Snippet, "github.com/joho/godotenv")
	assert.Contains(t, result.Snippet, "github.com/launchdarkly/go-server-sdk/v7")

	content, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Equal(t, existing, string(content), "existing file must not be modified")
}

func TestInjectIntoFile_React_ReturnsGuidanceDoesNotModifyFile(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "App.tsx")

	existing := "export default function App() { return null }\n"
	err := os.WriteFile(filePath, []byte(existing), 0644)
	require.NoError(t, err)

	initializer := Initializer{}
	result, err := initializer.InjectIntoFile("react-client-sdk", filePath, InitConfig{
		ClientSideID: "client-id-456",
		FlagKey:      "test-flag",
	})

	require.NoError(t, err)
	// React init must be wired into the component tree, not appended, so we
	// return guidance rather than corrupt the file.
	assert.False(t, result.Success)
	assert.Contains(t, result.Snippet, "asyncWithLDProvider")

	content, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Equal(t, existing, string(content), "existing file must not be modified")
}

func TestInjectIntoFile_UnsupportedSDK_ReturnsDocsURL(t *testing.T) {
	initializer := Initializer{}
	result, err := initializer.InjectIntoFile("php-server-sdk", "/tmp/fake.php", InitConfig{})
	require.NoError(t, err)
	assert.False(t, result.Success)
	assert.Equal(t, "https://launchdarkly.com/docs/sdk/server-side/php", result.DocsURL)
}

func TestInjectIntoFile_CompletelyUnknownSDK_ReturnsFallbackDocsURL(t *testing.T) {
	initializer := Initializer{}
	result, err := initializer.InjectIntoFile("nonexistent-sdk", "/tmp/fake.txt", InitConfig{})
	require.NoError(t, err)
	assert.False(t, result.Success)
	assert.Equal(t, "https://launchdarkly.com/docs/sdk", result.DocsURL)
}

func TestGetDocsURL(t *testing.T) {
	assert.Equal(t, "https://launchdarkly.com/docs/sdk/server-side/go", GetDocsURL("go-server-sdk"))
	assert.Equal(t, "https://launchdarkly.com/docs/sdk/client-side/react", GetDocsURL("react-client-sdk"))
	assert.Equal(t, "https://launchdarkly.com/docs/sdk/server-side/python", GetDocsURL("python-server-sdk"))
	assert.Equal(t, "https://launchdarkly.com/docs/sdk", GetDocsURL("totally-unknown"))
}

// The mobile SDKs return a snippet the user pastes by hand, so a snippet that does
// not compile is the whole deliverable being wrong. Neither config type can be
// built without its environment-attributes argument: LDConfig's only public
// initializer takes autoEnvAttributes, and LDConfig.Builder's only constructor
// takes AutoEnvAttributes. There is no Swift or Java toolchain here to catch it.
func TestRenderTemplate_MobileConfigCarriesRequiredArguments(t *testing.T) {
	tests := []struct {
		sdkID string
		want  []string
	}{
		{"swift-client-sdk", []string{
			`LDConfig(mobileKey: "mob-456", autoEnvAttributes: .enabled)`,
			// build() returns a Result. `try ...get()` only compiles inside a
			// throwing function, and the paste sites are not throwing.
			`guard case .success(let ldContext) = LDContextBuilder(key: "example-user-key").build()`,
		}},
		{"android", []string{
			"new LDConfig.Builder(AutoEnvAttributes.Enabled)",
			// AutoEnvAttributes is nested in LDConfig.Builder, so the package
			// wildcard import does not bring it into scope.
			"import com.launchdarkly.sdk.android.LDConfig.Builder.AutoEnvAttributes;",
		}},
		{"android-client-sdk", []string{"new LDConfig.Builder(AutoEnvAttributes.Enabled)"}},
	}
	for _, tt := range tests {
		t.Run(tt.sdkID, func(t *testing.T) {
			result, err := RenderTemplate(tt.sdkID, InitConfig{MobileKey: "mob-456", FlagKey: "my-flag"})

			require.NoError(t, err)
			for _, want := range tt.want {
				assert.Contains(t, result, want)
			}
			assert.NotContains(t, result, "new LDConfig.Builder()",
				"the no-argument Builder constructor does not exist")
			assert.NotContains(t, result, "try ",
				"a snippet pasted into a non-throwing function cannot use try")
		})
	}
}

// Running setup twice must not append a second copy. In Node the injected code
// declares const bindings, so a duplicate is a SyntaxError that stops the app.
func TestInjectIntoFile_SecondRunLeavesFileUnchanged(t *testing.T) {
	tests := []struct {
		sdkID   string
		name    string
		initial string
	}{
		{"node-server", "index.js", "'use strict'\nconst express = require('express')\n\nexpress()\n"},
		{"node-server", "src/main.ts", "import express from 'express'\n\nexpress()\n"},
		{"python-server-sdk", "app.py", "\"\"\"docstring.\"\"\"\nimport os\n\nprint(os.getcwd())\n"},
		{"ruby-server-sdk", "config.ru", "# frozen_string_literal: true\nrequire 'rack'\n"},
	}
	for _, tt := range tests {
		t.Run(tt.sdkID+"/"+tt.name, func(t *testing.T) {
			dir := t.TempDir()
			entry := filepath.Join(dir, tt.name)
			require.NoError(t, os.MkdirAll(filepath.Dir(entry), 0755))
			require.NoError(t, os.WriteFile(entry, []byte(tt.initial), 0644))

			cfg := InitConfig{SDKKey: "sdk-KEY", FlagKey: "my-flag"}
			first, err := Initializer{}.InjectIntoFile(tt.sdkID, entry, cfg)
			require.NoError(t, err)
			require.True(t, first.Success)
			require.False(t, first.AlreadyInitialized)
			afterFirst, err := os.ReadFile(entry)
			require.NoError(t, err)

			second, err := Initializer{}.InjectIntoFile(tt.sdkID, entry, cfg)
			require.NoError(t, err)
			assert.True(t, second.AlreadyInitialized, "second run must report the file was already set up")
			assert.True(t, second.Success)

			afterSecond, err := os.ReadFile(entry)
			require.NoError(t, err)
			assert.Equal(t, string(afterFirst), string(afterSecond), "second run must not modify the file")
		})
	}
}

// A file that only mentions a similarly-named package must still get injected;
// skipping it would leave the user with no initialization at all.
func TestInjectIntoFile_SimilarPackageNameStillInjects(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "index.js")
	initial := "// TODO: evaluate @launchdarkly/node-server-sdk-metrics\n" +
		"const other = require('@launchdarkly/node-server-sdk-metrics');\n"
	require.NoError(t, os.WriteFile(entry, []byte(initial), 0644))

	result, err := Initializer{}.InjectIntoFile("node-server", entry, InitConfig{SDKKey: "sdk-KEY"})
	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.False(t, result.AlreadyInitialized)

	out, err := os.ReadFile(entry)
	require.NoError(t, err)
	assert.Contains(t, string(out), "const LaunchDarkly = require('@launchdarkly/node-server-sdk');")
}

// An entry file that an earlier ldcli version set up has the SDK key in its code.
// Setup leaves the file as it is and reports the key, so the user can change it.
func TestInjectIntoFile_OldHardcodedKeyIsReported(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "index.js")
	old := "const LaunchDarkly = require('@launchdarkly/node-server-sdk');\n" +
		"const ldClient = LaunchDarkly.init('sdk-01234567-89ab-cdef-0123-456789abcdef');\n"
	require.NoError(t, os.WriteFile(entry, []byte(old), 0644))

	result, err := Initializer{}.InjectIntoFile("node-server", entry, InitConfig{FlagKey: "f"})
	require.NoError(t, err)
	assert.True(t, result.AlreadyInitialized)
	assert.True(t, result.HardcodedSDKKey)
	content, err := os.ReadFile(entry)
	require.NoError(t, err)
	assert.Equal(t, old, string(content), "setup must not change the file")
}

func TestInjectIntoFile_NewCodeIsNotReportedAsHardcoded(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "index.js")
	_, err := Initializer{}.InjectIntoFile("node-server", entry, InitConfig{FlagKey: "f"})
	require.NoError(t, err)

	again, err := Initializer{}.InjectIntoFile("node-server", entry, InitConfig{FlagKey: "f"})
	require.NoError(t, err)
	assert.True(t, again.AlreadyInitialized)
	assert.False(t, again.HardcodedSDKKey)
}
