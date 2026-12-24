// SPDX-License-Identifier: Apache-2.0

package doccheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// TestEveryFunctionIsDocumented checks the documentation rule on every Go file.
//
// Every function, in code and in tests, needs a GoDoc comment that starts with
// its name, has a summary and a more detailed paragraph, and carries a
// "Parameters:" section when the function takes arguments and a "Returns:"
// section when it returns values.
//
// Parameters:
//   - t (*testing.T): the test handle; each function that breaks the rule is reported.
func TestEveryFunctionIsDocumented(t *testing.T) {
	root := filepath.Join("..", "..")
	n := 0
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			return nil
		}
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			n++
			name := fd.Name.Name
			where := filepath.ToSlash(path) + ": " + name
			if fd.Doc == nil {
				t.Errorf("%s has no comment", where)
				continue
			}
			doc := fd.Doc.Text()
			if !strings.HasPrefix(doc, name+" ") {
				t.Errorf("%s: the comment must start with %q", where, name)
			}
			paras := strings.Split(strings.TrimSpace(doc), "\n\n")
			if len(paras) < 2 || sectionStart(paras[1]) {
				t.Errorf("%s: a summary and a detailed paragraph are needed", where)
			}
			if fd.Type.Params != nil && len(fd.Type.Params.List) > 0 && !strings.Contains(doc, "Parameters:") {
				t.Errorf("%s: no Parameters: section", where)
			}
			if fd.Type.Results != nil && len(fd.Type.Results.List) > 0 && !strings.Contains(doc, "Returns:") {
				t.Errorf("%s: no Returns: section", where)
			}
		}
		return nil
	})
	if n < 200 {
		t.Fatalf("only %d functions found: the walk is broken", n)
	}
}

// sectionStart reports whether a paragraph is a section, not a description.
//
// The detailed paragraph must come before Parameters, Returns, Side effects
// and Example.
//
// Parameters:
//   - p (string): the paragraph.
//
// Returns:
//   - bool: true when the paragraph starts a section.
func sectionStart(p string) bool {
	for _, s := range []string{"Parameters:", "Returns:", "Side effects:", "Example:"} {
		if strings.HasPrefix(p, s) {
			return true
		}
	}
	return false
}
