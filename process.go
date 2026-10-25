package main

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
)

// process formats src with gofmt, walks the resulting AST, and formats the
// result again. The filename is only used in error messages.
func process(filename string, src []byte) ([]byte, error) {
	formatted, err := gofmt(filename, src)
	if err != nil {
		return nil, err
	}

	fset, file, err := parse(filename, formatted)
	if err != nil {
		return nil, err
	}

	ast.Inspect(file, func(ast.Node) bool {
		return true
	})

	return render(fset, file)
}

func gofmt(filename string, src []byte) ([]byte, error) {
	fset, file, err := parse(filename, src)
	if err != nil {
		return nil, err
	}
	return render(fset, file)
}

func parse(filename string, src []byte) (*token.FileSet, *ast.File, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, parser.ParseComments|parser.SkipObjectResolution)
	return fset, file, err
}

func render(fset *token.FileSet, file *ast.File) ([]byte, error) {
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, file); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
