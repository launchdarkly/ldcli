package code

import (
	"path"
	"path/filepath"
	"regexp"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

const (
	KindGoConst   = "go-const"
	KindGoPackage = "go-package"
)

func goPackageRecords(root *sitter.Node, src []byte, filePath string) []FlagReference {
	var refs []FlagReference
	for i := uint(0); i < root.NamedChildCount(); i++ {
		child := root.NamedChild(i)
		switch child.Kind() {
		case "package_clause":
			if id := child.NamedChild(0); id != nil {
				refs = append(refs, FlagReference{Kind: KindGoPackage, FilePath: filePath, WrapperName: id.Utf8Text(src)})
			}
		case "const_declaration":
			for name, value := range collectGoConsts(child, src) {
				if !goKeyLike.MatchString(value) {
					continue
				}
				refs = append(refs, FlagReference{Kind: KindGoConst, FilePath: filePath, WrapperName: name, FlagKey: value})
			}
		}
	}
	return refs
}

var goKeyLike = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$`)

var goMajorVersion = regexp.MustCompile(`^v[0-9]+$`)

func goImportNames(rc ResolveContext) map[string]string {
	out := map[string]string{}
	nodesOfType(rc.root, func(spec *sitter.Node) {
		p := spec.ChildByFieldName("path")
		if p == nil {
			return
		}
		ip := extractGoStringLiteral(p, rc.src)
		if ip == "" {
			return
		}
		dir := rc.GoImportDirs[ip]
		name := ""
		if n := spec.ChildByFieldName("name"); n != nil {
			name = n.Utf8Text(rc.src)
			if name == "_" || name == "." {
				return
			}
		} else if pkg, ok := rc.GoPackageNames[dir]; ok && dir != "" {
			name = pkg
		} else {
			name = path.Base(ip)
			if goMajorVersion.MatchString(name) && path.Dir(ip) != "." {
				name = path.Base(path.Dir(ip))
			}
		}
		out[name] = dir
	}, "import_spec")
	return out
}

func goKeyFromPackages(rc ResolveContext, keyNode *sitter.Node, imports map[string]string) string {
	switch keyNode.Kind() {
	case "identifier":
		return rc.GoPackageConsts[AliasKey(filepath.Dir(rc.path), keyNode.Utf8Text(rc.src))]
	case "selector_expression":
		operand, field := keyNode.ChildByFieldName("operand"), keyNode.ChildByFieldName("field")
		if operand == nil || field == nil || operand.Kind() != "identifier" {
			return ""
		}
		dir, imported := imports[operand.Utf8Text(rc.src)]
		if !imported {
			return ""
		}
		name := field.Utf8Text(rc.src)
		if dir != "" {
			if v, ok := rc.GoPackageConsts[AliasKey(dir, name)]; ok {
				return v
			}
		}
		return rc.KeyConsts[name]
	}
	return ""
}
