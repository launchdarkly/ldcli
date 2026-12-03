package output

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/launchdarkly/ldcli/internal/scan/api"
	"github.com/launchdarkly/ldcli/internal/scan/code"
)

type Options struct {
	ProjectKey string
	Projects   []ProjectDir
	PathBase   string
	Repos      []Repo
}

type ProjectDir struct {
	Dir string
	Key string
}

func ParseProjects(values []string) (string, []ProjectDir, error) {
	var def string
	var dirs []ProjectDir
	for _, v := range values {
		dir, key, ok := strings.Cut(v, "=")
		if !ok {
			if def != "" && def != v {
				return "", nil, fmt.Errorf("more than one default project: %s and %s", def, v)
			}
			def = v
			continue
		}
		abs, err := filepath.Abs(dir)
		if dir == "" || key == "" || err != nil {
			return "", nil, fmt.Errorf("cannot read project %q: use <key> or <dir>=<key>", v)
		}
		dirs = append(dirs, ProjectDir{Dir: abs, Key: key})
	}
	return def, dirs, nil
}

func (o Options) projectOf(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return o.ProjectKey
	}
	key, best := o.ProjectKey, -1
	for _, p := range o.Projects {
		if (abs == p.Dir || strings.HasPrefix(abs, p.Dir+string(filepath.Separator))) && len(p.Dir) > best {
			key, best = p.Key, len(p.Dir)
		}
	}
	return key
}

type Site struct {
	Repo     string `json:"repo,omitempty"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Kind     string `json:"kind"`
	Method   string `json:"method"`
	Accessor string `json:"accessor,omitempty"`
	Default  string `json:"default,omitempty"`
}

type Definition struct {
	Repo     string `json:"repo,omitempty"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Accessor string `json:"accessor"`
	Default  string `json:"default,omitempty"`
	Type     string `json:"type,omitempty"`
	KeyConst string `json:"keyConst,omitempty"`

	path string
}

type Flag struct {
	ProjectKey          string       `json:"projectKey,omitempty"`
	FlagKey             string       `json:"flagKey"`
	Accessors           []string     `json:"accessors,omitempty"`
	Defaults            []string     `json:"defaults,omitempty"`
	SearchTerms         []string     `json:"searchTerms"`
	DefaultCheck        string       `json:"defaultCheck,omitempty"`
	DefaultMismatchEnvs []string     `json:"defaultMismatchEnvs,omitempty"`
	CallSites           []Site       `json:"callSites"`
	Definitions         []Definition `json:"definitions,omitempty"`
	Live                *api.State   `json:"live,omitempty"`
}

type ScanReport struct {
	ProjectKey string `json:"projectKey,omitempty"`
	Dir        string `json:"dir,omitempty"`
	Repos      []Repo `json:"repos,omitempty"`
	Stats      Stats  `json:"stats"`
	Flags      []Flag `json:"flags"`
}

type Stats struct {
	FilesScanned int `json:"filesScanned"`
	Flags        int `json:"flags"`
	CallSites    int `json:"callSites"`
	Definitions  int `json:"definitions"`
	Missing      int `json:"missing,omitempty"`
}

func ScanDirs(dirs []string, opts Options) (ScanReport, error) {
	if len(dirs) == 0 {
		dirs = []string{"."}
	}
	for _, d := range dirs {
		info, err := os.Stat(d)
		if err != nil {
			return ScanReport{}, fmt.Errorf("cannot scan %s: %w", d, err)
		}
		if !info.IsDir() {
			return ScanReport{}, fmt.Errorf("cannot scan %s: it is not a directory", d)
		}
	}
	res, err := code.ScanRoots(dirs)
	if err != nil {
		return ScanReport{}, err
	}
	if opts.PathBase == "" {
		opts.PathBase, _ = os.Getwd()
	}
	if len(dirs) > 1 {
		opts.Repos = NewRepos(dirs)
	}
	return Scan(res, dirs[0], opts), nil
}

func (r *ScanReport) AddLive(ctx context.Context, c api.Client, envs []string) error {
	keys := map[string][]string{}
	var projects []string
	for _, f := range r.Flags {
		if _, ok := keys[f.ProjectKey]; !ok {
			projects = append(projects, f.ProjectKey)
		}
		keys[f.ProjectKey] = append(keys[f.ProjectKey], f.FlagKey)
	}
	states := map[string]map[string]api.State{}
	for _, p := range projects {
		s, err := c.Flags(ctx, p, keys[p], envs)
		if err != nil {
			return err
		}
		states[p] = s
	}
	r.Stats.Missing = 0
	for i := range r.Flags {
		state := states[r.Flags[i].ProjectKey][r.Flags[i].FlagKey]
		r.Flags[i].Live = &state
		if envs := defaultMismatchEnvs(r.Flags[i].Defaults, state); len(envs) > 0 {
			r.Flags[i].DefaultCheck = DefaultMismatch
			r.Flags[i].DefaultMismatchEnvs = envs
		}
		if !state.Found {
			r.Stats.Missing++
		}
	}
	return nil
}

// DefaultMismatch marks a flag whose code default is not the off variation.
const DefaultMismatch = "differs-from-off"

// defaultMismatchEnvs returns the environments where a literal code default
// is not the off variation, sorted by name.
func defaultMismatchEnvs(defaults []string, state api.State) []string {
	var values []string
	for _, d := range defaults {
		if v, ok := jsonValue(d); ok {
			values = append(values, v)
		}
	}
	var envs []string
	for name, env := range state.Environments {
		if env.Off == "" {
			continue
		}
		for _, v := range values {
			if v != env.Off {
				envs = append(envs, name)
				break
			}
		}
	}
	slices.Sort(envs)
	return envs
}

func jsonValue(code string) (string, bool) {
	if n := len(code); n >= 2 && (code[0] == '\'' || code[0] == '`') && code[n-1] == code[0] && !strings.Contains(code, "${") {
		raw, _ := json.Marshal(code[1 : n-1])
		code = string(raw)
	}
	var v any
	if json.Unmarshal([]byte(code), &v) != nil {
		return "", false
	}
	raw, err := json.Marshal(v)
	return string(raw), err == nil
}

func Scan(res *code.ScanResult, dir string, opts Options) ScanReport {
	rep := ScanReport{ProjectKey: opts.ProjectKey, Dir: rel(dir, opts.PathBase)}
	if len(opts.Repos) > 1 {
		rep.Dir, rep.Repos = "", opts.Repos
	}
	byKey := map[string]*Flag{}
	byFlag := map[string][]*Flag{}
	var order []string
	get := func(path, key string) *Flag {
		project := opts.projectOf(path)
		id := key + "\x00" + project
		if f, ok := byKey[id]; ok {
			return f
		}
		f := &Flag{ProjectKey: project, FlagKey: key, CallSites: []Site{}}
		byKey[id] = f
		byFlag[key] = append(byFlag[key], f)
		order = append(order, id)
		return f
	}

	for _, ref := range res.References {
		switch ref.Kind {
		case "wrapper-definition":
			f := get(ref.FilePath, ref.FlagKey)
			repo, file := opts.place(ref.FilePath)
			f.Definitions = append(f.Definitions, Definition{
				Repo: repo, File: file, Line: ref.Line, Accessor: ref.WrapperName,
				Default: ref.DefaultValue, Type: ref.VariationType, KeyConst: ref.KeyConst, path: ref.FilePath,
			})
			rep.Stats.Definitions++
		default:
			f := get(ref.FilePath, ref.FlagKey)
			f.CallSites = append(f.CallSites, siteOf(ref, opts))
			rep.Stats.CallSites++
		}
	}

	seenDef := map[string]bool{}
	for _, f := range byKey {
		for _, d := range f.Definitions {
			seenDef[d.path+":"+fmt.Sprint(d.Line)] = true
		}
	}
	for _, w := range res.Wrappers {
		candidates := byFlag[w.FlagKey]
		if len(candidates) == 0 || seenDef[w.FilePath+":"+fmt.Sprint(w.Line)] {
			continue
		}
		f := candidates[0]
		for _, c := range candidates {
			if c.ProjectKey == opts.projectOf(w.FilePath) {
				f = c
			}
		}
		seenDef[w.FilePath+":"+fmt.Sprint(w.Line)] = true
		repo, file := opts.place(w.FilePath)
		f.Definitions = append(f.Definitions, Definition{
			Repo: repo, File: file, Line: w.Line, Accessor: w.ExportName,
			Default: w.DefaultValue, Type: w.VariationType, KeyConst: w.KeyConst, path: w.FilePath,
		})
		rep.Stats.Definitions++
	}

	sort.Strings(order)
	for _, key := range order {
		f := byKey[key]
		f.Accessors, f.Defaults = accessorsAndDefaults(f)
		f.SearchTerms = searchTerms(f)
		sortSites(f.CallSites)
		rep.Flags = append(rep.Flags, *f)
	}
	if rep.Flags == nil {
		rep.Flags = []Flag{}
	}
	rep.Stats.FilesScanned = res.Stats.FilesScanned
	rep.Stats.Flags = len(rep.Flags)
	return rep
}

func siteOf(ref code.FlagReference, opts Options) Site {
	repo, file := opts.place(ref.FilePath)
	return Site{
		Repo: repo, File: file, Line: ref.Line, Column: ref.Column,
		Kind: ref.Kind, Method: ref.Method, Accessor: ref.WrapperName, Default: ref.DefaultValue,
	}
}

func accessorsAndDefaults(f *Flag) ([]string, []string) {
	acc, def := map[string]bool{}, map[string]bool{}
	for _, d := range f.Definitions {
		acc[d.Accessor] = true
		if d.Default != "" {
			def[d.Default] = true
		}
	}
	for _, s := range f.CallSites {
		if s.Accessor != "" {
			acc[s.Accessor] = true
		}
		if s.Default != "" {
			def[s.Default] = true
		}
	}
	return keys(acc), keys(def)
}

func searchTerms(f *Flag) []string {
	terms := append([]string{f.FlagKey}, f.Accessors...)
	for _, d := range f.Definitions {
		terms = append(terms, d.KeyConst)
	}
	terms = append(terms, keyVariants(f.FlagKey)...)
	seen := map[string]bool{}
	var out []string
	for _, t := range terms {
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

func keyVariants(key string) []string {
	words := strings.FieldsFunc(key, func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == ' ' })
	if len(words) < 2 {
		return nil
	}
	camel, pascal := "", ""
	for i, w := range words {
		w = strings.ToLower(w)
		words[i] = w
		title := strings.ToUpper(w[:1]) + w[1:]
		if i == 0 {
			camel = w
		} else {
			camel += title
		}
		pascal += title
	}
	snake := strings.Join(words, "_")
	return []string{camel, pascal, snake, strings.ToUpper(snake)}
}

func keys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortSites(s []Site) {
	sort.SliceStable(s, func(i, j int) bool {
		if s[i].File != s[j].File {
			return s[i].File < s[j].File
		}
		return s[i].Line < s[j].Line
	})
}

func rel(path, base string) string {
	if base == "" {
		return path
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	r, err := filepath.Rel(base, abs)
	if err != nil || r == ".." || len(r) >= 3 && r[:3] == "../" {
		return abs
	}
	return r
}
