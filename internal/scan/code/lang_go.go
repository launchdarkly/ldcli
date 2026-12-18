package code

import (
	"bytes"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	sitter "github.com/tree-sitter/go-tree-sitter"
	tsgo "github.com/tree-sitter/tree-sitter-go/bindings/go"
)

var goLang = sync.OnceValue(func() *sitter.Language { return sitter.NewLanguage(tsgo.Language()) })

var LangGo = Language{
	Name:         "go",
	Extensions:   []string{".go"},
	GetParser:    goLang,
	syntax:       syntax{member: "selector_expression", object: "operand", property: "field", literal: extractGoStringLiteral},
	ScanFile:     scanFileGo,
	ResolveCalls: resolveCallsGo,
}

var builtinGoVariationMethods = map[string]VariationMethod{
	"BoolVariation":             {FlagKeyArg: 0, DefaultArg: 2},
	"BoolVariationCtx":          {FlagKeyArg: 1, DefaultArg: 3},
	"BoolVariationDetail":       {FlagKeyArg: 0, DefaultArg: 2},
	"BoolVariationDetailCtx":    {FlagKeyArg: 1, DefaultArg: 3},
	"IntVariation":              {FlagKeyArg: 0, DefaultArg: 2},
	"IntVariationCtx":           {FlagKeyArg: 1, DefaultArg: 3},
	"IntVariationDetail":        {FlagKeyArg: 0, DefaultArg: 2},
	"IntVariationDetailCtx":     {FlagKeyArg: 1, DefaultArg: 3},
	"Float64Variation":          {FlagKeyArg: 0, DefaultArg: 2},
	"Float64VariationCtx":       {FlagKeyArg: 1, DefaultArg: 3},
	"Float64VariationDetail":    {FlagKeyArg: 0, DefaultArg: 2},
	"Float64VariationDetailCtx": {FlagKeyArg: 1, DefaultArg: 3},
	"StringVariation":           {FlagKeyArg: 0, DefaultArg: 2},
	"StringVariationCtx":        {FlagKeyArg: 1, DefaultArg: 3},
	"StringVariationDetail":     {FlagKeyArg: 0, DefaultArg: 2},
	"StringVariationDetailCtx":  {FlagKeyArg: 1, DefaultArg: 3},
	"JSONVariation":             {FlagKeyArg: 0, DefaultArg: 2},
	"JSONVariationCtx":          {FlagKeyArg: 1, DefaultArg: 3},
	"JSONVariationDetail":       {FlagKeyArg: 0, DefaultArg: 2},
	"JSONVariationDetailCtx":    {FlagKeyArg: 1, DefaultArg: 3},
	"MigrationVariation":        {FlagKeyArg: 0, DefaultArg: 2},
	"MigrationVariationCtx":     {FlagKeyArg: 1, DefaultArg: 3},
}

var goFactoryArgs = VariationMethod{FlagKeyArg: 0, DefaultArg: 1}

func scanFileGo(f *file) []FlagReference {
	var refs []FlagReference
	f.consts = collectGoConsts(f.root, f.src)

	nodesOfType(f.root, func(node *sitter.Node) {
		if found := goCall(f, node); found != nil {
			refs = append(refs, *found)
		}
	}, "call_expression")

	if bytes.Contains(f.src, []byte("Variation")) {
		for name, method := range collectGoVariationAliases(f.root, f.src, f.cfg) {
			refs = append(refs, FlagReference{Kind: KindVariationAlias, FilePath: f.path, WrapperName: name, Method: method})
		}
	}

	refs = append(refs, goPackageRecords(f.root, f.src, f.path)...)
	return refs
}

func goCall(f *file, node *sitter.Node) *FlagReference {
	name, receiver, args := f.callee(node)
	if receiver == "" {
		return nil
	}
	if vm, ok := f.cfg.goMethods[name]; ok {
		return f.keyedRef(node, args, "variation", name, vm)
	}
	varType, ok := f.cfg.GoWrapperFactories[name]
	if !ok {
		return nil
	}
	if outer, method := goInPlaceEval(node, f.src); outer != nil {
		ref := f.keyedRef(outer, args, "variation", method, goFactoryArgs)
		if ref != nil {
			ref.VariationType, ref.KeyConst = varType, goConstName(args.NamedChild(0), f.src)
		}
		return ref
	}
	accessor, plainVar := goAssignmentTargetName(node, f.src)
	if accessor == "" {
		return nil
	}
	ref := f.keyedRef(node, args, "wrapper-definition", name, goFactoryArgs)
	if ref == nil {
		return nil
	}
	ref.WrapperName, ref.VariationType = accessor, varType
	ref.KeyConst = goConstName(args.NamedChild(0), f.src)
	if plainVar {
		ref.VarScope = goVarScope(node, f.path)
	}
	return ref
}

func goVarScope(node *sitter.Node, filePath string) string {
	for n := node.Parent(); n != nil; n = n.Parent() {
		switch n.Kind() {
		case "function_declaration", "method_declaration", "func_literal":
			return GoFuncScope(filePath, n)
		}
	}
	return filepath.Dir(filePath)
}

func GoFuncScope(filePath string, fn *sitter.Node) string {
	return filePath + "#" + strconv.FormatUint(uint64(fn.StartByte()), 10)
}

func goInPlaceEval(factory *sitter.Node, src []byte) (*sitter.Node, string) {
	sel := factory.Parent()
	if sel == nil || sel.Kind() != "selector_expression" {
		return nil, ""
	}
	operand, field := sel.ChildByFieldName("operand"), sel.ChildByFieldName("field")
	if operand == nil || field == nil || !operand.Equals(*factory) {
		return nil, ""
	}
	method := field.Utf8Text(src)
	if !strings.HasPrefix(method, "Eval") {
		return nil, ""
	}
	call := sel.Parent()
	if call == nil || call.Kind() != "call_expression" {
		return nil, ""
	}
	if fn := call.ChildByFieldName("function"); fn == nil || !fn.Equals(*sel) {
		return nil, ""
	}
	return call, method
}

func goConstName(n *sitter.Node, src []byte) string {
	switch n.Kind() {
	case "identifier":
		return n.Utf8Text(src)
	case "selector_expression":
		if f := n.ChildByFieldName("field"); f != nil {
			return f.Utf8Text(src)
		}
	}
	return ""
}

func goAssignmentTargetName(node *sitter.Node, src []byte) (name string, plainVar bool) {
	current := node
	for current != nil {
		switch current.Kind() {
		case "var_spec":
			list := node.Parent()
			if list == nil || list.Kind() != "expression_list" || list.Parent() == nil || !list.Parent().Equals(*current) {
				return "", false
			}
			if n := current.ChildByFieldName("name"); n != nil {
				return n.Utf8Text(src), true
			}
			return "", false
		case "assignment_statement", "short_var_declaration":
			left := current.ChildByFieldName("left")
			if left == nil {
				return "", false
			}
			target := left.NamedChild(0)
			if target == nil {
				return "", false
			}
			switch target.Kind() {
			case "selector_expression":
				if field := target.ChildByFieldName("field"); field != nil {
					return field.Utf8Text(src), false
				}
			case "identifier":
				return target.Utf8Text(src), true
			}
			return "", false
		case "function_declaration", "method_declaration", "func_literal", "source_file":
			return "", false
		}
		current = current.Parent()
	}
	return "", false
}

func resolveCallsGo(rc ResolveContext) []FlagReference {
	var refs []FlagReference
	if len(rc.KeyConsts) > 0 || len(rc.GoPackageConsts) > 0 {
		refs = append(refs, resolveGoKeyConstCalls(rc)...)
	}
	if len(rc.FlagVars) > 0 {
		refs = append(refs, resolveGoFlagVarCalls(rc)...)
	}
	if len(rc.ExportToFlagKey) == 0 {
		return refs
	}

	nodesOfType(rc.root, func(node *sitter.Node) {
		name, receiver, args := rc.callee(node)
		if receiver == "" || args.NamedChildCount() != 0 {
			return
		}
		if flagKey, ok := rc.ExportToFlagKey[name]; ok {
			refs = append(refs, rc.wrapperCall(node, flagKey, name+"()", name))
		}
	}, "call_expression")
	return refs
}

func resolveGoFlagVarCalls(rc ResolveContext) []FlagReference {
	var refs []FlagReference
	var imports map[string]string
	pkgDir := filepath.Dir(rc.path)
	lookup := func(node *sitter.Node, name string) (string, bool) {
		for n := node.Parent(); n != nil; n = n.Parent() {
			switch n.Kind() {
			case "function_declaration", "method_declaration", "func_literal":
				if key, ok := rc.FlagVars[AliasKey(GoFuncScope(rc.path, n), name)]; ok {
					return key, true
				}
			}
		}
		key, ok := rc.FlagVars[AliasKey(pkgDir, name)]
		return key, ok
	}
	add := func(node *sitter.Node, flagKey, method, name string) {
		refs = append(refs, rc.wrapperCall(node, flagKey, method, name))
	}
	nodesOfType(rc.root, func(node *sitter.Node) {
		fn := node.ChildByFieldName("function")
		if fn == nil || fn.Kind() != "selector_expression" {
			return
		}
		operand, field := fn.ChildByFieldName("operand"), fn.ChildByFieldName("field")
		if operand == nil || field == nil {
			return
		}
		method := field.Utf8Text(rc.src)
		if !strings.HasPrefix(method, "Eval") {
			return
		}
		if operand.Kind() == "selector_expression" {
			v := operand.ChildByFieldName("field")
			if pkg := operand.ChildByFieldName("operand"); pkg == nil || pkg.Kind() != "identifier" || v == nil {
				return
			}
			name := v.Utf8Text(rc.src)
			if name == "" || name[0] < 'A' || name[0] > 'Z' {
				return
			}
			if imports == nil {
				imports = goImportNames(rc)
			}
			pkg := operand.ChildByFieldName("operand").Utf8Text(rc.src)
			if dir := imports[pkg]; dir != "" {
				if flagKey, ok := rc.FlagVars[AliasKey(dir, name)]; ok {
					add(node, flagKey, method, name)
				}
			}
			return
		}
		if operand.Kind() != "identifier" {
			return
		}
		name := operand.Utf8Text(rc.src)
		flagKey, ok := lookup(node, name)
		if !ok {
			return
		}
		add(node, flagKey, method, name)
	}, "call_expression")
	return refs
}

func collectGoVariationAliases(root *sitter.Node, src []byte, cfg *Config) map[string]string {
	aliases := map[string]string{}
	nodesOfType(root, func(spec *sitter.Node) {
		name := spec.ChildByFieldName("name")
		val := spec.ChildByFieldName("value")
		if name == nil || val == nil || val.NamedChildCount() != 1 {
			return
		}
		v := val.NamedChild(0)
		if v.Kind() != "selector_expression" {
			return
		}
		field := v.ChildByFieldName("field")
		if field == nil {
			return
		}
		if _, ok := cfg.goMethods[field.Utf8Text(src)]; ok {
			aliases[name.Utf8Text(src)] = field.Utf8Text(src)
		}
	}, "var_spec")
	return aliases
}

func resolveGoKeyConstCalls(rc ResolveContext) []FlagReference {
	pkgDir := filepath.Dir(rc.path)
	var imports map[string]string
	var refs []FlagReference
	nodesOfType(rc.root, func(node *sitter.Node) {
		name, receiver, args := rc.callee(node)
		vm, isMethod := rc.cfg.goMethods[name]
		isMethod = isMethod && receiver != ""
		alias, isAlias := rc.cfg.goMethods[rc.VariationAliases[AliasKey(pkgDir, name)]]
		if !isMethod && (!isAlias || receiver != "") {
			return
		}
		if isAlias && !isMethod {
			vm = alias
		}
		keyNode := nthNamedChild(args, vm.FlagKeyArg)
		if keyNode == nil {
			return
		}
		if rc.consts == nil {
			rc.consts = collectGoConsts(rc.root, rc.src)
		}
		key := rc.key(keyNode)
		if isMethod && key != "" {
			return
		}
		if key == "" {
			if imports == nil {
				imports = goImportNames(rc)
			}
			key = goKeyFromPackages(rc, keyNode, imports)
		}
		if key == "" {
			return
		}
		ref := rc.ref(node, "variation", name, key)
		ref.DefaultValue = rc.arg(args, vm.DefaultArg)
		refs = append(refs, ref)
	}, "call_expression")
	return refs
}

func collectGoConsts(root *sitter.Node, src []byte) map[string]string {
	consts := make(map[string]string)

	nodesOfType(root, func(node *sitter.Node) {
		var name string
		var lit string
		for i := uint(0); i < node.NamedChildCount(); i++ {
			child := node.NamedChild(i)
			switch child.Kind() {
			case "identifier":
				if name == "" {
					name = child.Utf8Text(src)
				}
			case "expression_list":
				if v := child.NamedChild(0); v != nil {
					lit = extractGoStringLiteral(v, src)
				}
			}
		}
		if name != "" && lit != "" {
			consts[name] = lit
		}
	}, "const_spec")
	return consts
}

func extractGoStringLiteral(node *sitter.Node, src []byte) string {
	if node.Kind() != "interpreted_string_literal" && node.Kind() != "raw_string_literal" {
		return ""
	}
	s, err := strconv.Unquote(node.Utf8Text(src))
	if err != nil {
		return ""
	}
	return s
}

func nthNamedChild(node *sitter.Node, n int) *sitter.Node {
	count := int(node.NamedChildCount())
	if n < count {
		return node.NamedChild(uint(n))
	}
	return nil
}
