package code

import (
	sitter "github.com/tree-sitter/go-tree-sitter"
)

func importedWrappers(root *sitter.Node, src []byte, exportToFlagKey map[string]string) map[string]string {
	result := make(map[string]string)

	nodesOfType(root, func(node *sitter.Node) {
		specs := make(map[string]string)
		for i := uint(0); i < node.NamedChildCount(); i++ {
			child := node.NamedChild(i)
			if child.Kind() == "import_clause" {
				extractNamedImports(child, src, specs)
			}
		}
		for local, exported := range specs {
			if exportToFlagKey[exported] != "" {
				result[local] = exported
			}
		}
	}, "import_statement")
	return result
}

// declaredWrappers finds wrappers that this file declares itself, so calls in
// the same file resolve without an import.
func declaredWrappers(root *sitter.Node, src []byte, exportToFlagKey map[string]string) map[string]string {
	result := make(map[string]string)
	nodesOfType(root, func(node *sitter.Node) {
		name := node.ChildByFieldName("name")
		if name == nil || name.Kind() != "identifier" {
			return
		}
		if n := name.Utf8Text(src); exportToFlagKey[n] != "" {
			result[n] = n
		}
	}, "variable_declarator", "function_declaration")
	return result
}

func extractNamedImports(clause *sitter.Node, src []byte, result map[string]string) {
	nodesOfType(clause, func(node *sitter.Node) {
		name := node.ChildByFieldName("name")
		alias := node.ChildByFieldName("alias")
		if name != nil {
			exportedName := name.Utf8Text(src)
			localName := exportedName
			if alias != nil {
				localName = alias.Utf8Text(src)
			}
			result[localName] = exportedName
		}
	}, "import_specifier")
}

func findWrapperCalls(f *file, localToExport map[string]string, exportToFlagKey map[string]string) []FlagReference {
	var refs []FlagReference
	nodesOfType(f.root, func(node *sitter.Node) {
		fn := node.ChildByFieldName("function")
		if fn == nil || fn.Kind() != "identifier" {
			return
		}
		localName := fn.Utf8Text(f.src)
		exportedName, isWrapper := localToExport[localName]
		if !isWrapper {
			return
		}
		flagKey, known := exportToFlagKey[exportedName]
		if !known {
			return
		}
		refs = append(refs, f.wrapperCall(node, flagKey, localName+"()", exportedName))
	}, "call_expression")
	return refs
}
