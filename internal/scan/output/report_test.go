package output

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/launchdarkly/ldcli/internal/scan/api"
	"github.com/launchdarkly/ldcli/internal/scan/code"
)

// wrapperConfig describes the wrappers of the test repositories.
const wrapperConfig = `goWrapperFactories:
  NewBool: bool
  NewInt: int
  NewFloat64: float64
  NewString: string
  NewJson: json
  NewJSON: json
goVariationMethods:
  BoolVariationX: {flagKeyArg: 1, defaultArg: 3}
  IntVariationX: {flagKeyArg: 1, defaultArg: 3}
  Float64VariationX: {flagKeyArg: 1, defaultArg: 3}
  StringVariationX: {flagKeyArg: 1, defaultArg: 3}
  JsonVariationX: {flagKeyArg: 1, defaultArg: 3}
  JSONVariationX: {flagKeyArg: 1, defaultArg: 3}
tsWrapperFactories: [makeFlag]
definitionPatterns:
  - {lang: go, contains: flagkit.New}
  - {lang: typescript, contains: makeFlag}
  - {lang: tsx, contains: makeFlag}
`

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func scan(t *testing.T, dir string) *code.ScanResult {
	t.Helper()
	res, err := code.ScanRoots([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func flag(t *testing.T, rep ScanReport, key string) Flag {
	t.Helper()
	for _, f := range rep.Flags {
		if f.FlagKey == key {
			return f
		}
	}
	t.Fatalf("no flag %q in the scan", key)
	return Flag{}
}

func tsFixture(t *testing.T) string {
	dir := t.TempDir()
	write(t, dir, code.ConfigFileName, wrapperConfig)
	write(t, dir, "flags.ts", "export const enableFoo = makeFlag('enable-foo', false);\n")
	write(t, dir, "app.tsx", `import { enableFoo } from './flags';

export function Guard() {
  return enableFoo() ? <New /> : <Old />;
}

export function Prop() {
  return <Select allow={enableFoo()} />;
}
`)
	return dir
}

func TestScanGroupsByFlag(t *testing.T) {
	dir := tsFixture(t)
	rep := Scan(scan(t, dir), dir, Options{ProjectKey: "proj"})
	if len(rep.Flags) != 1 {
		t.Fatalf("flags = %d, want 1", len(rep.Flags))
	}
	f := rep.Flags[0]
	if f.ProjectKey != "proj" || f.FlagKey != "enable-foo" {
		t.Errorf("flag record = %q/%q; each record must be ready to pass to MCP", f.ProjectKey, f.FlagKey)
	}
	if len(f.CallSites) != 2 || len(f.Accessors) != 1 || f.Accessors[0] != "enableFoo" {
		t.Errorf("call sites = %d, accessors = %v", len(f.CallSites), f.Accessors)
	}
	if got := strings.Join(f.SearchTerms, " "); got != "enable-foo enableFoo EnableFoo enable_foo ENABLE_FOO" {
		t.Errorf("search terms = %q", got)
	}
}

func TestScanGoKeyConst(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, code.ConfigFileName, wrapperConfig)
	write(t, dir, "go.mod", "module example.com/app\n")
	write(t, dir, "appflags/flags_gen.go", `package appflags

const TiersFlagKey = "tiers"

func init() {
	rawFlagFns.Tiers = flagkit.NewString(TiersFlagKey, "legacy")
}
`)
	write(t, dir, "accounts/tiers.go", `package accounts

import "example.com/app/appflags"

var stringVariation = appflags.StringVariationX

func source() string {
	v, _ := stringVariation(ctx, appflags.TiersFlagKey, ldCtx, "legacy")
	return v
}
`)
	write(t, dir, "accounts/tiers_test.go", `package accounts

func TestX(t *testing.T) {
	appflags.SetTestStringVariation(appflags.TiersFlagKey, "registry")
}
`)
	rep := flag(t, Scan(scan(t, dir), dir, Options{PathBase: dir}), "tiers")
	if len(rep.CallSites) != 1 || rep.CallSites[0].File != "accounts/tiers.go" || rep.CallSites[0].Line != 8 {
		t.Errorf("call sites = %+v, want accounts/tiers.go:8", rep.CallSites)
	}
	if len(rep.Definitions) != 1 || rep.Definitions[0].KeyConst != "TiersFlagKey" {
		t.Errorf("definitions = %+v, want the key constant TiersFlagKey", rep.Definitions)
	}
	if got := strings.Join(rep.SearchTerms, " "); got != "tiers Tiers TiersFlagKey" {
		t.Errorf("search terms = %q, want no case variants for a one-word key", got)
	}
}

func TestScanDirsAcrossRepos(t *testing.T) {
	root := t.TempDir()
	write(t, root, code.ConfigFileName, wrapperConfig)
	defs, app := filepath.Join(root, "flagdefs"), filepath.Join(root, "app")
	write(t, defs, "go.mod", "module example.com/flagdefs\n")
	write(t, defs, "appflags/flags_gen.go", "package appflags\n\nfunc init() {\n\trawFlags.EnableFoo = flagkit.NewBool(\"enable-foo\", false)\n}\n")
	write(t, app, "go.mod", "module example.com/app\n")
	write(t, app, "svc/run.go", "package svc\n\nfunc run(ctx context.Context) bool {\n\treturn get.Flags(ctx).EnableFoo()\n}\n")

	rep, err := ScanDirs([]string{defs, app}, Options{PathBase: root})
	if err != nil {
		t.Fatal(err)
	}
	f := flag(t, rep, "enable-foo")
	if len(f.CallSites) != 1 || f.CallSites[0].Repo != "app" || f.CallSites[0].File != filepath.Join("svc", "run.go") {
		t.Errorf("call sites = %+v, want app svc/run.go", f.CallSites)
	}
	if len(f.Definitions) == 0 || f.Definitions[0].Repo != "flagdefs" {
		t.Errorf("definitions = %+v, want flagdefs", f.Definitions)
	}

	missing := filepath.Join(root, "nope")
	for _, dirs := range [][]string{{missing}, {filepath.Join(app, "go.mod")}} {
		if _, err := ScanDirs(dirs, Options{}); err == nil || !strings.Contains(err.Error(), "cannot scan") {
			t.Errorf("%v: err = %v, want cannot scan", dirs, err)
		}
	}
}

func TestAddLive(t *testing.T) {
	envs := `{"items":[{"key":"production","critical":true}]}`
	found := `{"items":[{"key":"enable-foo","variations":[{"value":true}],"environments":{"production":{"on":true,"fallthrough":{"variation":0}}}}]}`
	flags := found
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/projects/proj/environments":
			_, _ = w.Write([]byte(envs))
		case "/api/v2/flags/proj":
			_, _ = w.Write([]byte(flags))
		case "/api/v2/flags/other":
			_, _ = w.Write([]byte(`{"items":[]}`))
		}
	}))
	t.Cleanup(server.Close)
	client := api.Client{BaseURI: server.URL, Token: "t"}

	dir := tsFixture(t)
	rep := Scan(scan(t, dir), dir, Options{ProjectKey: "proj"})
	if err := rep.AddLive(context.Background(), client, nil); err != nil {
		t.Fatal(err)
	}
	if l := rep.Flags[0].Live; l == nil || !l.Found || l.Environments["production"].Serves[0] != "true" {
		t.Errorf("live = %+v, want the production state", l)
	}

	flags = `{"items":[]}`
	if err := rep.AddLive(context.Background(), client, nil); err != nil || rep.Stats.Missing != 1 || rep.Flags[0].Live.Status != api.StatusMissing {
		t.Errorf("err = %v, missing = %d, status = %q, want one missing flag", err, rep.Stats.Missing, rep.Flags[0].Live.Status)
	}

	flags = found
	rep.Flags = append(rep.Flags, Flag{ProjectKey: "other", FlagKey: "enable-foo"})
	if err := rep.AddLive(context.Background(), client, []string{"production"}); err != nil || rep.Stats.Missing != 1 || !rep.Flags[0].Live.Found {
		t.Errorf("err = %v, missing = %d, want only the flag in the other project missing", err, rep.Stats.Missing)
	}

	envs = `{"items":[]}`
	if err := rep.AddLive(context.Background(), client, nil); !errors.Is(err, api.ErrNoCriticalEnvironments) {
		t.Errorf("err = %v, want ErrNoCriticalEnvironments", err)
	}
}

func TestScanGroupsByProject(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, code.ConfigFileName, wrapperConfig)
	write(t, dir, "app.ts", "const a = client.variation('shared-key', false);\n")
	write(t, dir, "admin/app.ts", "const b = client.variation('shared-key', false);\n")
	_, projects, err := ParseProjects([]string{filepath.Join(dir, "admin") + "=admin"})
	if err != nil {
		t.Fatal(err)
	}
	rep := Scan(scan(t, dir), dir, Options{ProjectKey: "proj", Projects: projects, PathBase: dir})
	var got []string
	for _, f := range rep.Flags {
		got = append(got, f.ProjectKey+"/"+f.FlagKey+" "+f.CallSites[0].File)
	}
	if want := "admin/shared-key admin/app.ts,proj/shared-key app.ts"; strings.Join(got, ",") != want {
		t.Errorf("flags = %v, want %s", got, want)
	}
}

func TestParseProjects(t *testing.T) {
	def, dirs, err := ParseProjects([]string{"proj", "apps/admin=admin"})
	if err != nil || def != "proj" || len(dirs) != 1 || dirs[0].Key != "admin" || !filepath.IsAbs(dirs[0].Dir) {
		t.Errorf("ParseProjects = %q %+v %v", def, dirs, err)
	}
	for _, bad := range [][]string{{"a", "b"}, {"=admin"}, {"apps/admin="}} {
		if _, _, err := ParseProjects(bad); err == nil {
			t.Errorf("%v: want an error", bad)
		}
	}
}

func TestDefaultMismatchEnvs(t *testing.T) {
	env := func(off string) api.EnvironmentState { return api.EnvironmentState{Off: off} }
	cases := map[string]struct {
		defaults []string
		envs     map[string]api.EnvironmentState
		want     []string
	}{
		"default is the off value":  {[]string{"false"}, map[string]api.EnvironmentState{"production": env("false")}, nil},
		"default differs":           {[]string{"true"}, map[string]api.EnvironmentState{"production": env("false"), "catamorphic": env("true")}, []string{"production"}},
		"call sites disagree":       {[]string{"false", "true"}, map[string]api.EnvironmentState{"b": env("false"), "a": env("true")}, []string{"a", "b"}},
		"ts string literal":         {[]string{"'legacy'"}, map[string]api.EnvironmentState{"production": env(`"legacy"`)}, nil},
		"go string literal differs": {[]string{`"legacy"`}, map[string]api.EnvironmentState{"production": env(`"registry"`)}, []string{"production"}},
		"number":                    {[]string{"5"}, map[string]api.EnvironmentState{"production": env("5")}, nil},
		"not a literal":             {[]string{"defaultLimit"}, map[string]api.EnvironmentState{"production": env("5")}, nil},
		"no off value":              {[]string{"true"}, map[string]api.EnvironmentState{"production": env("")}, nil},
		"no live data":              {[]string{"true"}, nil, nil},
	}
	for name, tc := range cases {
		if got := defaultMismatchEnvs(tc.defaults, api.State{Environments: tc.envs}); !slices.Equal(got, tc.want) {
			t.Errorf("%s: defaultMismatchEnvs = %v, want %v", name, got, tc.want)
		}
	}
}
