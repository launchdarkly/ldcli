package code

import sitter "github.com/tree-sitter/go-tree-sitter"

type Language struct {
	Name       string
	Extensions []string
	GetParser  func() *sitter.Language
	syntax

	ScanFile func(f *file) []FlagReference

	ResolveCalls func(rc ResolveContext) []FlagReference
}

type syntax struct {
	member   string
	object   string
	property string
	literal  func(node *sitter.Node, src []byte) string
}

type file struct {
	syntax
	cfg    *Config
	root   *sitter.Node
	src    []byte
	path   string
	consts map[string]string
}

type ResolveContext struct {
	*file
	ExportToFlagKey  map[string]string
	KeyConsts        map[string]string
	VariationAliases map[string]string
	FlagVars         map[string]string
	GoPackageConsts  map[string]string
	GoImportDirs     map[string]string
	GoPackageNames   map[string]string
}

// VariationMethod gives the position of the flag key and of the default value in a call.
type VariationMethod struct {
	FlagKeyArg int `yaml:"flagKeyArg"`
	DefaultArg int `yaml:"defaultArg"`
}

const KindVariationAlias = "variation-alias"

func AliasKey(dir, name string) string { return dir + "\x00" + name }
