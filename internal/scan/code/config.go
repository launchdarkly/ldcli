package code

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// ConfigFileName is the name of the configuration file of a repository.
const ConfigFileName = ".ldcli-scan.yml"

// DefinitionPattern tells the scan where to look for accessor definitions
// outside the directory that it scans.
type DefinitionPattern struct {
	// Lang is go, typescript, or tsx.
	Lang string `yaml:"lang"`
	// Marker is the file or directory that marks the root of the search.
	// The default is go.mod for go and .git for the other languages.
	Marker string `yaml:"marker"`
	// Contains is the text that a definition file must contain.
	Contains string `yaml:"contains"`
}

// Config adds to the built-in SDK names. The file lists the wrappers of a repository.
type Config struct {
	// GoWrapperFactories maps the name of a Go function that creates a flag accessor
	// to the type of the value, for example NewBool: bool.
	GoWrapperFactories map[string]string `yaml:"goWrapperFactories"`
	// GoVariationMethods adds Go methods that evaluate a flag.
	GoVariationMethods map[string]VariationMethod `yaml:"goVariationMethods"`
	// TSWrapperFactories lists the TypeScript functions that create a flag accessor.
	TSWrapperFactories []string `yaml:"tsWrapperFactories"`
	// DefinitionPatterns lists where to find accessor definitions outside the scanned directory.
	DefinitionPatterns []DefinitionPattern `yaml:"definitionPatterns"`

	goMethods   map[string]VariationMethod
	tsFactories map[string]bool
}

func newConfig(c Config) *Config {
	c.goMethods = map[string]VariationMethod{}
	for name, vm := range builtinGoVariationMethods {
		c.goMethods[name] = vm
	}
	for name, vm := range c.GoVariationMethods {
		c.goMethods[name] = vm
	}
	c.tsFactories = map[string]bool{}
	for _, name := range c.TSWrapperFactories {
		c.tsFactories[name] = true
	}
	return &c
}

// LoadConfig reads the configuration file of the repository that contains root.
// It looks in root and in each parent directory, up to the first one that has a .git entry.
// If it finds no file, the result has only the built-in SDK names.
func LoadConfig(root string) (*Config, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return newConfig(Config{}), nil
	}
	for dir := abs; ; dir = filepath.Dir(dir) {
		path := filepath.Join(dir, ConfigFileName)
		if data, err := os.ReadFile(path); err == nil {
			var c Config
			if err := yaml.Unmarshal(data, &c); err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
			for _, p := range c.DefinitionPatterns {
				if p.Contains == "" || langByName(p.Lang) == nil {
					return nil, fmt.Errorf("%s: each definition pattern needs a contains value and the lang go, typescript, or tsx", path)
				}
			}
			return newConfig(c), nil
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil || filepath.Dir(dir) == dir {
			return newConfig(Config{}), nil
		}
	}
}

func langByName(name string) *Language {
	for i := range languages {
		if languages[i].Name == name {
			return &languages[i]
		}
	}
	return nil
}
