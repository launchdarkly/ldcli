package code

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"golang.org/x/mod/modfile"
)

type providers struct {
	goMod map[string][2]string
}

func newProviders() *providers {
	return &providers{goMod: map[string][2]string{}}
}

func (p *providers) goModule(dir string) (string, string) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", ""
	}
	if v, ok := p.goMod[abs]; ok {
		return v[0], v[1]
	}
	var v [2]string
	if path := goModulePath(filepath.Join(abs, "go.mod")); path != "" {
		v = [2]string{abs, path}
	} else if parent := filepath.Dir(abs); parent != abs {
		v[0], v[1] = p.goModule(parent)
	}
	p.goMod[abs] = v
	return v[0], v[1]
}

func goModulePath(goMod string) string {
	data, err := os.ReadFile(goMod)
	if err != nil {
		return ""
	}
	return modfile.ModulePath(data)
}

type definition struct {
	ref  FlagReference
	root int
}

type langMaps [2]map[string]string

func langFamily(path string) int {
	if filepath.Ext(path) == ".go" {
		return 1
	}
	return 0
}

func rootMaps(defs []definition, roots int) (exports, keyConsts []langMaps, wrappers []WrapperMapping) {
	won := make([]bool, len(defs))
	exports = make([]langMaps, roots)
	keyConsts = make([]langMaps, roots)
	for ri := range roots {
		exp := langMaps{{}, {}}
		kc := langMaps{{}, {}}
		for _, own := range []bool{true, false} {
			for di, d := range defs {
				if (d.root == ri) != own {
					continue
				}
				fam := langFamily(d.ref.FilePath)
				if c := d.ref.KeyConst; c != "" {
					if _, ok := kc[fam][c]; !ok {
						kc[fam][c] = d.ref.FlagKey
					}
				}
				if d.ref.VarScope != "" {
					continue
				}
				if _, ok := exp[fam][d.ref.WrapperName]; ok {
					continue
				}
				exp[fam][d.ref.WrapperName] = d.ref.FlagKey
				won[di] = true
			}
		}
		exports[ri], keyConsts[ri] = exp, kc
	}

	listed := map[string]bool{}
	for di, d := range defs {
		if !won[di] {
			continue
		}
		id := d.ref.WrapperName + "\x00" + d.ref.FilePath + "\x00" + strconv.Itoa(d.ref.Line)
		if listed[id] {
			continue
		}
		listed[id] = true
		wrappers = append(wrappers, WrapperMapping{
			ExportName:    d.ref.WrapperName,
			FlagKey:       d.ref.FlagKey,
			DefaultValue:  d.ref.DefaultValue,
			VariationType: d.ref.VariationType,
			KeyConst:      d.ref.KeyConst,
			FilePath:      d.ref.FilePath,
			Line:          d.ref.Line,
		})
	}
	return exports, keyConsts, wrappers
}

func goImportDirs(pkgNames map[string]string) map[string]string {
	dirs := make([]string, 0, len(pkgNames))
	for d := range pkgNames {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	prov := newProviders()
	out := map[string]string{}
	for _, d := range dirs {
		if ip := prov.goImportPath(d); ip != "" {
			if _, ok := out[ip]; !ok {
				out[ip] = d
			}
		}
	}
	return out
}

func (p *providers) goImportPath(dir string) string {
	modDir, mod := p.goModule(dir)
	if mod == "" {
		return ""
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(modDir, abs)
	if err != nil {
		return ""
	}
	if rel == "." {
		return mod
	}
	return mod + "/" + filepath.ToSlash(rel)
}
