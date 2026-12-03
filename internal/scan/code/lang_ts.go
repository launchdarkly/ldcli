package code

import (
	"sync"

	sitter "github.com/tree-sitter/go-tree-sitter"
	typescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

var (
	tsLang  = sync.OnceValue(func() *sitter.Language { return sitter.NewLanguage(typescript.LanguageTypescript()) })
	tsxLang = sync.OnceValue(func() *sitter.Language { return sitter.NewLanguage(typescript.LanguageTSX()) })
)

var tsSyntax = syntax{member: "member_expression", object: "object", property: "property", literal: extractStringLiteral}

var tsVariationArgs = VariationMethod{FlagKeyArg: 0, DefaultArg: 1}

var LangTypeScript = Language{
	Name:         "typescript",
	Extensions:   []string{".ts"},
	GetParser:    tsLang,
	syntax:       tsSyntax,
	ScanFile:     scanFileTS,
	ResolveCalls: resolveCallsTS,
}

var LangTSX = Language{
	Name:         "tsx",
	Extensions:   []string{".tsx", ".js", ".jsx"},
	GetParser:    tsxLang,
	syntax:       tsSyntax,
	ScanFile:     scanFileTS,
	ResolveCalls: resolveCallsTS,
}

func resolveCallsTS(rc ResolveContext) []FlagReference {
	localToExport := importedWrappers(rc.root, rc.src, rc.ExportToFlagKey)
	for local, export := range declaredWrappers(rc.root, rc.src, rc.ExportToFlagKey) {
		if _, imported := localToExport[local]; !imported {
			localToExport[local] = export
		}
	}
	if len(localToExport) == 0 {
		return nil
	}
	return findWrapperCalls(rc.file, localToExport, rc.ExportToFlagKey)
}

var tsVariationMethods = map[string]bool{
	"variation":             true,
	"boolVariation":         true,
	"stringVariation":       true,
	"intVariation":          true,
	"floatVariation":        true,
	"numberVariation":       true,
	"jsonVariation":         true,
	"doubleVariation":       true,
	"variationDetail":       true,
	"boolVariationDetail":   true,
	"stringVariationDetail": true,
	"intVariationDetail":    true,
	"floatVariationDetail":  true,
	"numberVariationDetail": true,
	"jsonVariationDetail":   true,
}

var tsVariationHooks = map[string]bool{
	"useVariation":       true,
	"useBoolVariation":   true,
	"useStringVariation": true,
	"useNumberVariation": true,
	"useJsonVariation":   true,
	"useVariationDetail": true,
}

func scanFileTS(f *file) []FlagReference {
	var refs []FlagReference
	f.consts = collectTSConsts(f.root, f.src)

	nodesOfType(f.root, func(node *sitter.Node) {
		found := tsCall(f, node)
		if found == nil {
			return
		}
		refs = append(refs, *found)
		if found.Kind == "variation" || found.Kind == "hook" {
			if name := thinWrapperName(node, f.src); name != "" {
				wd := *found
				wd.Kind = "wrapper-definition"
				wd.WrapperName = name
				refs = append(refs, wd)
			}
		}
	}, "call_expression")
	return refs
}

func tsCall(f *file, node *sitter.Node) *FlagReference {
	name, receiver, args := f.callee(node)
	switch {
	case tsVariationMethods[name] && receiver != "":
		return f.keyedRef(node, args, "variation", name, tsVariationArgs)
	case tsVariationHooks[name]:
		return f.keyedRef(node, args, "hook", name, tsVariationArgs)
	case f.cfg.tsFactories[name]:
		ref := f.keyedRef(node, args, "wrapper-definition", name, tsVariationArgs)
		if ref != nil {
			ref.WrapperName = findExportName(node, f.src)
		}
		return ref
	}
	return nil
}

func collectTSConsts(root *sitter.Node, src []byte) map[string]string {
	consts := make(map[string]string)

	var walk func(node *sitter.Node, enumName string)
	walk = func(node *sitter.Node, enumName string) {
		if node == nil {
			return
		}

		switch node.Kind() {
		case "variable_declarator":
			name := node.ChildByFieldName("name")
			value := node.ChildByFieldName("value")
			if name != nil && name.Kind() == "identifier" && value != nil {
				if lit := extractStringLiteral(value, src); lit != "" {
					consts[name.Utf8Text(src)] = lit
				}
			}
		case "enum_declaration":
			en := ""
			if nm := node.ChildByFieldName("name"); nm != nil {
				en = nm.Utf8Text(src)
			}
			for i := uint(0); i < node.ChildCount(); i++ {
				walk(node.Child(i), en)
			}
			return
		case "enum_assignment", "property_signature", "pair":
			if enumName != "" {
				nm := node.ChildByFieldName("name")
				val := node.ChildByFieldName("value")
				if nm != nil && val != nil {
					if lit := extractStringLiteral(val, src); lit != "" {
						consts[enumName+"."+nm.Utf8Text(src)] = lit
					}
				}
			}
		}

		for i := uint(0); i < node.ChildCount(); i++ {
			walk(node.Child(i), enumName)
		}
	}

	walk(root, "")
	return consts
}

func thinWrapperName(call *sitter.Node, src []byte) string {
	parent := call.Parent()
	if parent == nil {
		return ""
	}
	switch parent.Kind() {
	case "arrow_function":
		if body := parent.ChildByFieldName("body"); body == nil || !body.Equals(*call) {
			return ""
		}
		return bindingName(parent, src)
	case "return_statement":
		block := parent.Parent()
		if block == nil || block.Kind() != "statement_block" || block.NamedChildCount() != 1 {
			return ""
		}
		return bindingName(block.Parent(), src)
	}
	return ""
}

func bindingName(fnNode *sitter.Node, src []byte) string {
	if fnNode == nil {
		return ""
	}
	if fnNode.Kind() == "function_declaration" {
		if nm := fnNode.ChildByFieldName("name"); nm != nil {
			return nm.Utf8Text(src)
		}
		return ""
	}
	return findExportName(fnNode, src)
}
