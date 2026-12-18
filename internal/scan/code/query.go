package code

import (
	"fmt"
	"strings"
	"sync"
	"unsafe"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

var queryCache sync.Map

type queryKey struct {
	lang    unsafe.Pointer
	pattern string
}

var cursorPool = sync.Pool{
	New: func() any { return sitter.NewQueryCursor() },
}

func nodesOfType(root *sitter.Node, visit func(*sitter.Node), types ...string) {
	if root == nil || len(types) == 0 {
		return
	}

	query, err := compiledQuery(root.Language(), types)
	if err != nil {
		panic(err)
	}

	cursor, _ := cursorPool.Get().(*sitter.QueryCursor)
	defer cursorPool.Put(cursor)

	matches := cursor.Matches(query, root, nil)
	for match := matches.Next(); match != nil; match = matches.Next() {
		for _, capture := range match.Captures {
			visit(&capture.Node)
		}
	}
}

func compiledQuery(lang *sitter.Language, types []string) (*sitter.Query, error) {
	var b strings.Builder
	for _, t := range types {
		fmt.Fprintf(&b, "(%s) @n ", t)
	}
	pattern := b.String()

	key := queryKey{lang: unsafe.Pointer(lang.Inner), pattern: pattern}
	if cached, ok := queryCache.Load(key); ok {
		return cached.(*sitter.Query), nil
	}

	query, qerr := sitter.NewQuery(lang, pattern)
	if qerr != nil {
		return nil, fmt.Errorf("compiling query %q: %s", pattern, qerr.Message)
	}

	actual, loaded := queryCache.LoadOrStore(key, query)
	if loaded {
		query.Close()
	}
	return actual.(*sitter.Query), nil
}
