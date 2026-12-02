package code

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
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

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const tsFlags = `
export const enableFoo = makeFlag('enable-foo', false);
export const barLimit = makeFlag('bar-limit', 10);
`

const goFlags = `package appflags

const (
	EnableFooFlagKey = "enable-foo"
	BarLimitFlagKey  = "bar-limit"
)

func init() {
	rawFlagsA.EnableFoo = flagkit.NewBool(EnableFooFlagKey, false, logErrors)
	rawFlagsB.EnableFoo = flagkit.NewBool(EnableFooFlagKey, false, logErrors)
	rawFlagsB.BarLimit = flagkit.NewInt(BarLimitFlagKey, 5, logErrors)
}
`

var goModule = map[string]string{
	"go.mod": "module example.com/app\n",
	"internal/appflags/flags_gen.go": `package appflags

const (
	EnableFooFlagKey = "enable-foo"
	TierSourceFlagKey = "tier-source"
)

func init() {
	rawFlags.EnableFoo = flagkit.NewBool(EnableFooFlagKey, false)
	rawFlags.TierSource = flagkit.NewString(TierSourceFlagKey, "legacy")
}
`,
	"internal/health/check.go": `package health

import "example.com/app/internal/appflags"

func ttl() int {
	v, _ := appflags.IntVariationX(ctx, appflags.EnableFooFlagKey, ldCtx, 5)
	return v
}
`,
	"internal/accounts/flags.go": "package accounts\n\nvar stringVariation = appflags.StringVariationX\n",
	"internal/accounts/tiers.go": `package accounts

import "example.com/app/internal/appflags"

func tierSource() string {
	v, _ := stringVariation(ctx, appflags.TierSourceFlagKey, ldCtx, "legacy")
	return v
}

func lit() string {
	v, _ := stringVariation(ctx, "literal-flag", ldCtx, "x")
	return v
}
`,
	"internal/ai/service.go": `package ai

func run(ctx context.Context) bool {
	return get.Flags(ctx).EnableFoo()
}
`,
}

const goAccessorCall = `package svc

func run(ctx context.Context) bool {
	return get.Flags(ctx).EnableFoo()
}
`

func goAccessorDefinition(key string) string {
	return "package flags\n\nfunc init() {\n\trawFlags.EnableFoo = flagkit.NewBool(\"" + key + "\", false)\n}\n"
}

var scanCases = map[string]struct {
	files    map[string]string
	roots    []string
	want     []string
	wrappers []string
}{
	"ts variation methods": {
		files: map[string]string{"app.ts": `
const a = client.variation('f1', false);
const b = client.boolVariation('f2', false);
const c = client.stringVariation('f3', 'default');
const d = client.intVariation('f4', 0);
const e = client.numberVariation('f5', 0);
const f = client.jsonVariation('f6', {});
const g = client.variationDetail('f7', false);
const h = client.boolVariationDetail('f8', true);
const nested = someFunction(client.boolVariation('nested', false));
const ternary = client.variation('ternary', false) ? 'a' : 'b';
const cast = <number>client.intVariation('cast', 10);
`},
		want: []string{
			"app.ts:10 variation nested boolVariation",
			"app.ts:11 variation ternary variation",
			"app.ts:12 variation cast intVariation",
			"app.ts:2 variation f1 variation",
			"app.ts:3 variation f2 boolVariation",
			"app.ts:4 variation f3 stringVariation",
			"app.ts:5 variation f4 intVariation",
			"app.ts:6 variation f5 numberVariation",
			"app.ts:7 variation f6 jsonVariation",
			"app.ts:8 variation f7 variationDetail",
			"app.ts:9 variation f8 boolVariationDetail",
		},
	},
	"ts hooks in a tsx file": {
		files: map[string]string{"component.tsx": `
export function Banner() {
  const a = useVariation('h1', false);
  const b = useBoolVariation('h2', false);
  const c = useStringVariation('h3', '');
  const d = useNumberVariation('h4', 0);
  const e = useJsonVariation('h5', {});
  return a ? <div className="banner">Hello</div> : null;
}
`},
		want: []string{
			"component.tsx:3 hook h1 useVariation",
			"component.tsx:4 hook h2 useBoolVariation",
			"component.tsx:5 hook h3 useStringVariation",
			"component.tsx:6 hook h4 useNumberVariation",
			"component.tsx:7 hook h5 useJsonVariation",
		},
	},
	"a key that is not a constant gives no record": {
		files: map[string]string{
			"app.ts": `
function check(flagKey: string) {
  return client.variation(flagKey, false);
}
client.variation(getName(), false);
`,
			"main.go": `package main

func check(client *ld.LDClient) {
	key := "dynamic-flag"
	client.BoolVariation(key, ldCtx, false)
}
`},
		want: []string{},
	},
	"a call in a comment gives no record": {
		files: map[string]string{
			"app.ts": `
// client.variation('commented-out-flag', false);
/* client.boolVariation('block-commented', true); */
`,
			"main.go": `package main

func check(client *ld.LDClient) {
	// client.BoolVariation("commented-flag", ldCtx, false)
	/* client.StringVariation("block-commented", ldCtx, "") */
}
`},
		want: []string{},
	},
	"string forms of a key": {
		files: map[string]string{
			"app.ts":  "const a = client.variation('escaped\\x2dflag', false);\nconst b = client.variation(`template-flag`, false);\nconst c = client.variation(`dyn-${name}`, false);\n",
			"main.go": "package main\n\nfunc run() {\n\tclient.BoolVariation(\"go\\x2dflag\", ctx, false)\n\tclient.BoolVariation(`raw-flag`, ctx, false)\n}\n",
		},
		want: []string{
			"app.ts:1 variation escaped-flag variation",
			"app.ts:2 variation template-flag variation",
			"main.go:4 variation go-flag BoolVariation",
			"main.go:5 variation raw-flag BoolVariation",
		},
	},
	"dependency directories are not scanned": {
		files: map[string]string{
			"node_modules/pkg/index.ts": "const v = client.variation('should-skip', false);\n",
			"vendor/pkg/main.go":        "package pkg\n\nfunc check() {\n\tclient.BoolVariation(\"vendored-flag\", ldCtx, false)\n}\n",
			"src/app.ts":                "const v = client.variation('should-find', false);\n",
		},
		want: []string{
			"src/app.ts:1 variation should-find variation",
		},
	},
	"ts accessor calls": {
		files: map[string]string{
			"pkg/flags.ts": tsFlags,
			"app.ts": `
import { enableFoo, barLimit } from '@myapp/flags';
if (enableFoo()) {
  console.log('foo enabled, limit:', barLimit());
}
`,
			"Page.tsx": `
import { enableFoo as isFooEnabled, barLimit } from '@myapp/flags';
export function Page() {
  const on = isFooEnabled();
  return (
    <Layout header={on}>
      {isFooEnabled() && <Banner />}
      <Select limit={!barLimit()} />
    </Layout>
  );
}
`,
			"value.ts": `
import { enableFoo } from '@myapp/flags';
const ref = enableFoo;
someArray.filter(enableFoo);
`},
		want: []string{
			"Page.tsx:4 wrapper-call enable-foo isFooEnabled()",
			"Page.tsx:7 wrapper-call enable-foo isFooEnabled()",
			"Page.tsx:8 wrapper-call bar-limit barLimit()",
			"app.ts:3 wrapper-call enable-foo enableFoo()",
			"app.ts:4 wrapper-call bar-limit barLimit()",
			"pkg/flags.ts:2 wrapper-definition enable-foo makeFlag",
			"pkg/flags.ts:3 wrapper-definition bar-limit makeFlag",
		},
		wrappers: []string{
			"barLimit bar-limit 10",
			"enableFoo enable-foo false",
		},
	},
	"ts accessor called in its own file": {
		files: map[string]string{
			"pkg/flags.ts": tsFlags + "\nif (enableFoo()) {}\n",
		},
		want: []string{
			"pkg/flags.ts:2 wrapper-definition enable-foo makeFlag",
			"pkg/flags.ts:3 wrapper-definition bar-limit makeFlag",
			"pkg/flags.ts:" + strconv.Itoa(strings.Count(tsFlags, "\n")+2) + " wrapper-call enable-foo enableFoo()",
		},
		wrappers: []string{
			"barLimit bar-limit 10",
			"enableFoo enable-foo false",
		},
	},
	"ts thin wrappers": {
		files: map[string]string{
			"flags.ts": `
export const isFooEnabled = () => client.boolVariation('foo-flag', false);
export function isBarEnabled() {
  return client.boolVariation('bar-flag', false);
}
export function Banner() {
  const show = client.boolVariation('show-banner', false);
  return show;
}
`,
			"app.ts": `
import { isFooEnabled, isBarEnabled, Banner } from '@myapp/flags';
if (isFooEnabled()) { go(); }
isBarEnabled();
Banner();
`},
		want: []string{
			"app.ts:3 wrapper-call foo-flag isFooEnabled()",
			"app.ts:4 wrapper-call bar-flag isBarEnabled()",
			"flags.ts:2 variation foo-flag boolVariation",
			"flags.ts:2 wrapper-definition foo-flag boolVariation",
			"flags.ts:4 variation bar-flag boolVariation",
			"flags.ts:4 wrapper-definition bar-flag boolVariation",
			"flags.ts:7 variation show-banner boolVariation",
		},
		wrappers: []string{
			"isBarEnabled bar-flag false",
			"isFooEnabled foo-flag false",
		},
	},
	"ts subdirectory reads the definitions of its repository": {
		files: map[string]string{
			".git/HEAD":                   "ref: refs/heads/main\n",
			"packages/flags/src/flags.ts": tsFlags,
			"app/src/component.ts":        "import { enableFoo } from '@myapp/flags';\nif (enableFoo()) { doStuff(); }\n",
		},
		roots: []string{"app/src"},
		want: []string{
			"app/src/component.ts:2 wrapper-call enable-foo enableFoo()",
		},
	},
	"go variation methods": {
		files: map[string]string{"main.go": `package main

func check(client *ld.LDClient) {
	client.BoolVariation("f1", ldCtx, false)
	client.IntVariation("f2", ldCtx, 0)
	client.Float64Variation("f3", ldCtx, 0.0)
	client.StringVariation("f4", ldCtx, "")
	client.JSONVariation("f5", ldCtx, ldvalue.Null())
	client.BoolVariationDetail("f6", ldCtx, false)
	client.StringVariationCtx(ctx, "f7", ldCtx, "")
	client.IntVariationDetailCtx(ctx, "f8", ldCtx, 0)
}
`},
		want: []string{
			"main.go:10 variation f7 StringVariationCtx",
			"main.go:11 variation f8 IntVariationDetailCtx",
			"main.go:4 variation f1 BoolVariation",
			"main.go:5 variation f2 IntVariation",
			"main.go:6 variation f3 Float64Variation",
			"main.go:7 variation f4 StringVariation",
			"main.go:8 variation f5 JSONVariation",
			"main.go:9 variation f6 BoolVariationDetail",
		},
	},
	"go generated accessors": {
		files: map[string]string{
			"internal/appflags/flags_gen.go": goFlags,
			"internal/web/handler.go": `package web

func handle(ctx context.Context) {
	if get.Flags(ctx).EnableFoo() {
	}
	limit := get.Flags(ctx).BarLimit()
	flags := get.Flags(ctx)
	if flags.EnableFoo() {
	}
	_ = somethingElse.NotAFlag()
}
`},
		want: []string{
			"internal/appflags/flags_gen.go:10 wrapper-definition enable-foo NewBool",
			"internal/appflags/flags_gen.go:11 wrapper-definition bar-limit NewInt",
			"internal/appflags/flags_gen.go:9 wrapper-definition enable-foo NewBool",
			"internal/web/handler.go:4 wrapper-call enable-foo EnableFoo()",
			"internal/web/handler.go:6 wrapper-call bar-limit BarLimit()",
			"internal/web/handler.go:8 wrapper-call enable-foo EnableFoo()",
		},
		wrappers: []string{
			"BarLimit bar-limit 5 BarLimitFlagKey",
			"EnableFoo enable-foo false EnableFooFlagKey",
		},
	},
	"go call does not resolve to a ts accessor": {
		files: map[string]string{
			"flags.ts":     "export const flagFn = makeFlag('foo', false);\n",
			"migration.go": "package lifecycle\n\nfunc (f factory) pick() bool {\n\treturn f.flagFn() == \"B\"\n}\n",
		},
		want: []string{"flags.ts:1 wrapper-definition foo makeFlag"},
	},
	"go key constants of another package": {
		files: goModule,
		want: []string{
			"internal/accounts/tiers.go:11 variation literal-flag stringVariation",
			"internal/accounts/tiers.go:6 variation tier-source stringVariation",
			"internal/ai/service.go:4 wrapper-call enable-foo EnableFoo()",
			"internal/appflags/flags_gen.go:10 wrapper-definition tier-source NewString",
			"internal/appflags/flags_gen.go:9 wrapper-definition enable-foo NewBool",
			"internal/health/check.go:6 variation enable-foo IntVariationX",
		},
		wrappers: []string{
			"EnableFoo enable-foo false EnableFooFlagKey",
			`TierSource tier-source "legacy" TierSourceFlagKey`,
		},
	},
	"go subdirectory with an accessor call reads the module definitions": {
		files: goModule,
		roots: []string{"internal/ai"},
		want: []string{
			"internal/ai/service.go:4 wrapper-call enable-foo EnableFoo()",
		},
	},
	"go subdirectory with a key constant reads the module definitions": {
		files: goModule,
		roots: []string{"internal/health"},
		want: []string{
			"internal/health/check.go:6 variation enable-foo IntVariationX",
		},
	},
	"go flagkit evaluated in place": {
		files: map[string]string{"worker/flags.go": `package worker

const (
	winsorKey = "supported-hosted-winsorization"
	otelKey   = "grinch-emit-otel-metrics"
)

func winsor(ldCtx ldcontext.Context) json.RawMessage {
	raw := flagkit.NewJson(winsorKey, json.RawMessage(` + "`[]`" + `), flagkit.OnErrorLogAsError()).
		EvalContext(ldCtx)
	return raw
}

func otel(ldCtx ldcontext.Context) bool {
	return flagkit.NewBool(otelKey, false, flagkit.OnErrorLogAsError()).EvalContext(ldCtx)
}
`},
		want: []string{
			"worker/flags.go:15 variation grinch-emit-otel-metrics EvalContext",
			"worker/flags.go:9 variation supported-hosted-winsorization EvalContext",
		},
	},
	"go flagkit package variable stays in its package": {
		files: map[string]string{
			"scheduler/flags.go": "package scheduler\n\nvar enqueueDelayFlag = flagkit.NewInt(\"scheduler-enqueue-delay\", 240, flagkit.OnErrorLogAsError())\n",
			"scheduler/run.go":   "package scheduler\n\nfunc delay(ctx ldcontext.Context) int {\n\treturn enqueueDelayFlag.EvalContext(ctx)\n}\n",
			"pusher/monitor.go": `package pusher

var enqueueDelayFlag = flagkit.NewInt("pusher-enqueue-delay", 60)

func delay(ctx ldcontext.Context) int {
	return enqueueDelayFlag.EvalContext(ctx)
}
`},
		want: []string{
			"pusher/monitor.go:3 wrapper-definition pusher-enqueue-delay NewInt",
			"pusher/monitor.go:6 wrapper-call pusher-enqueue-delay EvalContext",
			"scheduler/flags.go:3 wrapper-definition scheduler-enqueue-delay NewInt",
			"scheduler/run.go:4 wrapper-call scheduler-enqueue-delay EvalContext",
		},
	},
	"go flagkit local variable stays in its function": {
		files: map[string]string{
			"accounts/limits.go": `package accounts

var limitFlags = map[string]flagkit.Int{
	"seats": flagkit.NewInt("account-limits-seats", -1),
}

func keysLimit(ctx ldcontext.Context) bool {
	flag := flagkit.NewBool("keys-limit", false)
	return flag.EvalContext(ctx)
}

func freeUnits(ctx ldcontext.Context) bool {
	flag := flagkit.NewBool("free-units", false)
	return flag.EvalContext(ctx)
}
`,
			"other/other_test.go": "package other\n\nfunc TestX(t *testing.T) {\n\t_ = tc.flag()\n}\n",
			"web/app.ts":          "export const x = tc.flag();\n",
		},
		want: []string{
			"accounts/limits.go:13 wrapper-definition free-units NewBool",
			"accounts/limits.go:14 wrapper-call free-units EvalContext",
			"accounts/limits.go:8 wrapper-definition keys-limit NewBool",
			"accounts/limits.go:9 wrapper-call keys-limit EvalContext",
		},
	},
	"each repository resolves against its own accessors first": {
		files: map[string]string{
			"a/go.mod":             "module example.com/a\n",
			"a/flags/flags_gen.go": goAccessorDefinition("a-enable-foo"),
			"a/svc/run.go":         goAccessorCall,
			"b/go.mod":             "module example.com/b\n",
			"b/flags/flags_gen.go": goAccessorDefinition("b-enable-foo"),
			"b/svc/run.go":         goAccessorCall,
			"c/go.mod":             "module example.com/c\n",
			"c/svc/run.go":         goAccessorCall,
		},
		roots: []string{"a", "b", "c"},
		want: []string{
			"a/flags/flags_gen.go:4 wrapper-definition a-enable-foo NewBool",
			"a/svc/run.go:4 wrapper-call a-enable-foo EnableFoo()",
			"b/flags/flags_gen.go:4 wrapper-definition b-enable-foo NewBool",
			"b/svc/run.go:4 wrapper-call b-enable-foo EnableFoo()",
			"c/svc/run.go:4 wrapper-call a-enable-foo EnableFoo()",
		},
		wrappers: []string{
			"EnableFoo a-enable-foo false",
			"EnableFoo b-enable-foo false",
		},
	},
	"go package constants and import names": {
		files: map[string]string{
			"go.mod":        "module example.com/app/v2\n",
			"core/flags.go": "package core\n\nconst sendContextsFlag = \"send-contexts\"\n",
			"core/contexts.go": `package core

func send(ctx context.Context) bool {
	enabled, _ := appflags.BoolVariationX(ctx, sendContextsFlag, appContext, false)
	return enabled
}
`,
			"shared/flags.go": `package shared

const RetryLimitFlag = "retry-limit"

var FlagSources = flagkit.NewBool("custom-sources", false)
`,
			"worker/run.go": `package worker

import (
	"reflect"
	sh "example.com/app/v2/shared"
)

type monitor struct{ flagKey string }

func (m *monitor) run(ctx context.Context, flagKey string) {
	n, _ := appflags.IntVariationX(ctx, sh.RetryLimitFlag, ldCtx, 3)
	_ = sh.FlagSources.EvalContext(appCtx)
	on, _ := appflags.BoolVariationX(ctx, flagKey, ldCtx, false)
	off, _ := m.sdk.BoolVariation(m.flagKey, user, false)
	_, _, _ = n, on, off
}
`,
			"audit/flags_gen.go": `package audit

const flagKey = "audit-log-read-es"

func init() {
	rawFlags.AuditLogReadEs = flagkit.NewBool(flagKey, false)
}
`},
		want: []string{
			"audit/flags_gen.go:6 wrapper-definition audit-log-read-es NewBool",
			"core/contexts.go:4 variation send-contexts BoolVariationX",
			"shared/flags.go:5 wrapper-definition custom-sources NewBool",
			"worker/run.go:11 variation retry-limit IntVariationX",
			"worker/run.go:12 wrapper-call custom-sources EvalContext",
		},
	},
}

func TestScan(t *testing.T) {
	for name, tc := range scanCases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, ConfigFileName, wrapperConfig)
			for file, content := range tc.files {
				writeFile(t, dir, file, content)
			}
			roots := []string{dir}
			if len(tc.roots) > 0 {
				roots = nil
				for _, r := range tc.roots {
					roots = append(roots, filepath.Join(dir, r))
				}
			}
			result, err := ScanRoots(roots)
			if err != nil {
				t.Fatal(err)
			}

			got := []string{}
			for _, r := range result.References {
				file, _ := filepath.Rel(dir, r.FilePath)
				got = append(got, fmt.Sprintf("%s:%d %s %s %s", filepath.ToSlash(file), r.Line, r.Kind, r.FlagKey, r.Method))
			}
			sort.Strings(got)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("references:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}

			if tc.wrappers == nil {
				return
			}
			wrappers := []string{}
			for _, w := range result.Wrappers {
				wrappers = append(wrappers, strings.TrimSpace(fmt.Sprintf("%s %s %s %s", w.ExportName, w.FlagKey, w.DefaultValue, w.KeyConst)))
			}
			sort.Strings(wrappers)
			if !reflect.DeepEqual(wrappers, tc.wrappers) {
				t.Errorf("wrappers:\n%s\nwant:\n%s", strings.Join(wrappers, "\n"), strings.Join(tc.wrappers, "\n"))
			}
		})
	}
}

func TestScanNeedsConfigForWrappers(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "flags.go", "package flags\n\nfunc init() {\n\trawFlags.EnableFoo = flagkit.NewBool(\"enable-foo\", false)\n}\n")
	writeFile(t, dir, "app.go", "package app\n\nfunc run() {\n\tclient.BoolVariation(\"sdk-flag\", ctx, false)\n\tappflags.BoolVariationX(ctx, \"custom-flag\", ldCtx, false)\n}\n")
	result, err := ScanRoots([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range result.References {
		got = append(got, r.Kind+" "+r.FlagKey)
	}
	if want := []string{"variation sdk-flag"}; !slices.Equal(got, want) {
		t.Errorf("without a configuration file, references = %v, want %v", got, want)
	}
}

func TestLoadConfig(t *testing.T) {
	t.Run("uses the nearest file up to the repository root", func(t *testing.T) {
		repo := t.TempDir()
		writeFile(t, repo, ".git/HEAD", "ref: refs/heads/main\n")
		writeFile(t, repo, ConfigFileName, "tsWrapperFactories: [makeFlag]\n")
		writeFile(t, repo, "apps/web/x.ts", "")
		cfg, err := LoadConfig(filepath.Join(repo, "apps", "web"))
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.tsFactories["makeFlag"] {
			t.Error("the configuration file in the repository root was not read")
		}
		if _, ok := cfg.goMethods["BoolVariation"]; !ok {
			t.Error("the built-in SDK methods are missing")
		}
	})
	t.Run("does not look above the repository root", func(t *testing.T) {
		outer := t.TempDir()
		writeFile(t, outer, ConfigFileName, "tsWrapperFactories: [makeFlag]\n")
		writeFile(t, outer, "repo/.git/HEAD", "ref: refs/heads/main\n")
		cfg, err := LoadConfig(filepath.Join(outer, "repo"))
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.tsFactories) != 0 {
			t.Error("a file outside the repository was read")
		}
	})
	t.Run("rejects a bad file", func(t *testing.T) {
		for name, content := range map[string]string{
			"bad yaml":     "goWrapperFactories: [",
			"unknown lang": "definitionPatterns:\n  - {lang: ruby, contains: x}\n",
			"no contains":  "definitionPatterns:\n  - {lang: go}\n",
		} {
			dir := t.TempDir()
			writeFile(t, dir, ".git/HEAD", "")
			writeFile(t, dir, ConfigFileName, content)
			if _, err := LoadConfig(dir); err == nil {
				t.Errorf("%s: want an error", name)
			}
		}
	})
}
