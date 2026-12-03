package code

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/launchdarkly/ldcli/internal/sync/adapter/code"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

var languages = []Language{
	LangTypeScript,
	LangTSX,
	LangGo,
}

var extToLang map[string]*Language

func init() {
	extToLang = make(map[string]*Language)
	for i := range languages {
		for _, ext := range languages[i].Extensions {
			extToLang[ext] = &languages[i]
		}
	}
}

func ScanRoots(roots []string) (*ScanResult, error) {
	var files []string
	var fileRoot []int
	seen := map[string]bool{}
	cfgs := make([]*Config, len(roots))
	for ri, root := range roots {
		cfg, err := LoadConfig(root)
		if err != nil {
			return nil, err
		}
		cfgs[ri] = cfg
		rootFiles, err := collectFiles(root)
		if err != nil {
			return nil, err
		}
		for _, f := range rootFiles {
			abs, err := filepath.Abs(f)
			if err != nil {
				abs = f
			}
			if seen[abs] {
				continue
			}
			seen[abs] = true
			files = append(files, f)
			fileRoot = append(fileRoot, ri)
		}
	}

	result := &ScanResult{}

	var defs []definition
	flagVars := make(map[string]string)
	addDefinition := func(root int) func(FlagReference) {
		return func(ref FlagReference) {
			if ref.Kind != "wrapper-definition" || ref.WrapperName == "" {
				return
			}
			if ref.VarScope != "" {
				flagVars[AliasKey(ref.VarScope, ref.WrapperName)] = ref.FlagKey
			}
			defs = append(defs, definition{ref: ref, root: root})
		}
	}

	type fileResult struct {
		refs []FlagReference
		ok   bool
	}
	results := make([]fileResult, len(files))

	scanFilesParallel(files, func(i int) *Config { return cfgs[fileRoot[i]] }, func(i int, lang *Language, f *file) {
		results[i] = fileResult{refs: lang.ScanFile(f), ok: true}
	})

	aliases := make(map[string]string)
	pkgConsts := map[string]string{}
	pkgNames := map[string]string{}
	for i := range results {
		if !results[i].ok {
			continue
		}
		for _, ref := range results[i].refs {
			if ref.Kind == KindVariationAlias {
				aliases[AliasKey(filepath.Dir(ref.FilePath), ref.WrapperName)] = ref.Method
				continue
			}
			if ref.Kind == KindGoConst {
				pkgConsts[AliasKey(filepath.Dir(ref.FilePath), ref.WrapperName)] = ref.FlagKey
				continue
			}
			if ref.Kind == KindGoPackage {
				pkgNames[filepath.Dir(ref.FilePath)] = ref.WrapperName
				continue
			}
			result.References = append(result.References, ref)
			addDefinition(fileRoot[i])(ref)
		}
		result.Stats.FilesScanned++
	}

	for ri, rootDir := range roots {
		for _, source := range outsideDefinitionSources(cfgs[ri]) {
			if rootHasLangFiles(files, fileRoot, ri, source.lang) {
				scanDefinitionFiles(outsideDefinitionFiles(rootDir, source), cfgs[ri], addDefinition(ri))
			}
		}
	}

	importDirs := goImportDirs(pkgNames)
	exportMaps, keyConstMaps, wrappers := rootMaps(defs, len(roots))
	result.Wrappers = wrappers
	anyAccessors := false
	for _, m := range exportMaps {
		anyAccessors = anyAccessors || len(m[0]) > 0 || len(m[1]) > 0
	}

	if anyAccessors || len(flagVars) > 0 || len(pkgConsts) > 0 {
		resolved := make([][]FlagReference, len(files))
		scanFilesParallel(files, func(i int) *Config { return cfgs[fileRoot[i]] }, func(i int, lang *Language, f *file) {
			if lang.ResolveCalls == nil {
				return
			}
			resolved[i] = lang.ResolveCalls(ResolveContext{
				file:             f,
				ExportToFlagKey:  exportMaps[fileRoot[i]][langFamily(f.path)],
				KeyConsts:        keyConstMaps[fileRoot[i]][langFamily(f.path)],
				VariationAliases: aliases,
				FlagVars:         flagVars,
				GoPackageConsts:  pkgConsts,
				GoImportDirs:     importDirs,
				GoPackageNames:   pkgNames,
			})
		})
		for i := range resolved {
			result.References = append(result.References, resolved[i]...)
		}
	}

	return result, nil
}

func scanFilesParallel(paths []string, cfgFor func(i int) *Config, visit func(i int, lang *Language, f *file)) {
	handles := make(map[string]*sitter.Language, len(languages))
	for i := range languages {
		handles[languages[i].Name] = languages[i].GetParser()
	}

	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < runtime.GOMAXPROCS(0); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()

			parsers := make(map[string]*sitter.Parser)
			defer func() {
				for _, p := range parsers {
					p.Close()
				}
			}()
			for i := range jobs {
				path := paths[i]
				lang := langForFile(path)
				if lang == nil {
					continue
				}

				parser, ok := parsers[lang.Name]
				if !ok {
					parser = sitter.NewParser()
					if err := parser.SetLanguage(handles[lang.Name]); err != nil {
						continue
					}
					parsers[lang.Name] = parser
				}

				src, err := os.ReadFile(path)
				if err != nil {
					continue
				}
				tree := parser.Parse(src, nil)
				if tree == nil {
					continue
				}

				visit(i, lang, &file{syntax: lang.syntax, cfg: cfgFor(i), root: tree.RootNode(), src: src, path: path})

				tree.Close()
			}
		}()
	}
	for i := range paths {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
}

func scanDefinitionFiles(paths []string, cfg *Config, add func(FlagReference)) {
	results := make([][]FlagReference, len(paths))
	scanFilesParallel(paths, func(int) *Config { return cfg }, func(i int, lang *Language, f *file) {
		results[i] = lang.ScanFile(f)
	})
	for _, refs := range results {
		for _, ref := range refs {
			add(ref)
		}
	}
}

func langForFile(path string) *Language {
	ext := filepath.Ext(path)
	return extToLang[ext]
}

var skipDirs = map[string]bool{
	"node_modules": true, "dist": true, "build": true,
	".git": true, ".next": true, "coverage": true,
	"__generated__": true, ".cache": true, "vendor": true,
}

func collectFiles(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if SkipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if langForFile(path) != nil {
			files = append(files, path)
		}
		return nil
	})
	return files, err
}

func (f *file) callee(call *sitter.Node) (name, receiver string, args *sitter.Node) {
	fn, args := call.ChildByFieldName("function"), call.ChildByFieldName("arguments")
	if fn == nil || args == nil {
		return "", "", nil
	}
	switch fn.Kind() {
	case "identifier":
		return fn.Utf8Text(f.src), "", args
	case f.member:
		property := fn.ChildByFieldName(f.property)
		if property == nil {
			return "", "", nil
		}
		if object := fn.ChildByFieldName(f.object); object != nil {
			receiver = object.Utf8Text(f.src)
		}
		return property.Utf8Text(f.src), receiver, args
	}
	return "", "", nil
}

func (f *file) key(node *sitter.Node) string {
	if lit := f.literal(node, f.src); lit != "" {
		return lit
	}
	if kind := node.Kind(); kind == "identifier" || kind == f.member {
		return f.consts[node.Utf8Text(f.src)]
	}
	return ""
}

func (f *file) keyedRef(call, args *sitter.Node, kind, method string, vm VariationMethod) *FlagReference {
	keyNode := nthNamedChild(args, vm.FlagKeyArg)
	if keyNode == nil {
		return nil
	}
	key := f.key(keyNode)
	if key == "" {
		return nil
	}
	ref := f.ref(call, kind, method, key)
	ref.DefaultValue = f.arg(args, vm.DefaultArg)
	return &ref
}

func (f *file) ref(node *sitter.Node, kind, method, key string) FlagReference {
	return FlagReference{
		FlagKey:  key,
		Kind:     kind,
		Method:   method,
		FilePath: f.path,
		Line:     int(node.StartPosition().Row) + 1,
		Column:   int(node.StartPosition().Column) + 1,
	}
}

func (f *file) wrapperCall(node *sitter.Node, key, method, accessor string) FlagReference {
	ref := f.ref(node, "wrapper-call", method, key)
	ref.WrapperName = accessor
	return ref
}

func (f *file) arg(args *sitter.Node, n int) string {
	if n < 0 {
		return ""
	}
	if node := nthNamedChild(args, n); node != nil {
		return truncate(node.Utf8Text(f.src), 80)
	}
	return ""
}

func findExportName(node *sitter.Node, src []byte) string {
	current := node
	for current != nil {
		if current.Kind() == "variable_declarator" {
			nameNode := current.ChildByFieldName("name")
			if nameNode != nil {
				return nameNode.Utf8Text(src)
			}
		}
		if current.Kind() == "lexical_declaration" || current.Kind() == "export_statement" {
			break
		}
		current = current.Parent()
	}
	return ""
}

func extractStringLiteral(node *sitter.Node, src []byte) string {
	if node.Kind() != "string" && node.Kind() != "template_string" {
		return ""
	}
	s, _, err := code.DecodeJSString([]byte(node.Utf8Text(src)))
	if err != nil {
		return ""
	}
	return s
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func SkipDir(name string) bool {
	return skipDirs[name] || (strings.HasPrefix(name, ".") && name != ".")
}
