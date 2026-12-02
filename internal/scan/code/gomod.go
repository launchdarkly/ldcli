package code

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type outsideDefinitions struct {
	lang    string
	marker  string
	pattern []byte
}

func outsideDefinitionSources(cfg *Config) []outsideDefinitions {
	var out []outsideDefinitions
	for _, p := range cfg.DefinitionPatterns {
		marker := p.Marker
		if marker == "" {
			marker = ".git"
			if p.Lang == "go" {
				marker = "go.mod"
			}
		}
		out = append(out, outsideDefinitions{lang: p.Lang, marker: marker, pattern: []byte(p.Contains)})
	}
	return out
}

func rootHasLangFiles(files []string, fileRoot []int, root int, lang string) bool {
	for i, f := range files {
		if fileRoot[i] != root {
			continue
		}
		if l := langForFile(f); l != nil && l.Name == lang {
			return true
		}
	}
	return false
}

func outsideDefinitionFiles(rootDir string, source outsideDefinitions) []string {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil
	}
	modAbs := ""
	for dir := absRoot; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, source.marker)); err == nil {
			modAbs = dir
			break
		}
		if filepath.Dir(dir) == dir {
			return nil
		}
	}
	if modAbs == absRoot {
		return nil
	}
	up, err := filepath.Rel(absRoot, modAbs)
	if err != nil {
		return nil
	}
	modRoot := filepath.Join(rootDir, up)
	inScan := filepath.Clean(rootDir)

	var out []string
	_ = filepath.WalkDir(modRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != modRoot && (SkipDir(d.Name()) || filepath.Clean(path) == inScan) {
				return filepath.SkipDir
			}
			if path != modRoot && source.lang == "go" {
				if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if l := langForFile(path); l == nil || l.Name != source.lang || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err == nil && bytes.Contains(src, source.pattern) {
			out = append(out, path)
		}
		return nil
	})
	return out
}
