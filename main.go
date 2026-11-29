package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"chameth.com/clint/internal/lint"
)

var (
	list   = flag.Bool("l", false, "list files whose formatting differs from clint's")
	write  = flag.Bool("w", false, "write result to (source) file instead of stdout")
	reflow = flag.Bool("reflow", false, "ignore the existing layout, joining expressions before wrapping them")
)

func main() {
	flag.Usage = func() {
		_, _ = fmt.Fprintf(os.Stderr, "usage: clint [flags] [path ...]\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if flag.NArg() == 0 {
		if *write {
			fail("cannot use -w with standard input")
		}
		if err := processStdin(); err != nil {
			fail(err.Error())
		}
		exit(false)
	}

	failed := false
	for _, arg := range flag.Args() {
		if err := processArg(arg); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			failed = true
		}
	}
	exit(failed)
}

// unfixed records whether any analyzer reported a problem it couldn't fix.
var unfixed bool

func exit(failed bool) {
	switch {
	case failed:
		os.Exit(2)
	case unfixed:
		os.Exit(1)
	}
}

func process(filename string, src []byte) ([]byte, error) {
	if isGenerated(filename, src) {
		return src, nil
	}
	if *reflow {
		var err error
		if src, err = lint.Reflow(filename, src); err != nil {
			return nil, err
		}
	}
	res, diagnostics, err := lint.Process(filename, src, lint.Analyzers)
	for _, d := range diagnostics {
		_, _ = fmt.Fprintln(os.Stderr, d)
		unfixed = true
	}
	return res, err
}

// isGenerated reports whether src carries Go's "Code generated ... DO NOT
// EDIT." marker before its package clause.
func isGenerated(filename string, src []byte) bool {
	file, err := parser.ParseFile(token.NewFileSet(), filename, src, parser.PackageClauseOnly|parser.ParseComments)
	return err == nil && ast.IsGenerated(file)
}

func processStdin() error {
	src, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	res, err := process("<standard input>", src)
	if err != nil {
		return err
	}
	if *list {
		if !bytes.Equal(src, res) {
			fmt.Println("<standard input>")
		}
		return nil
	}
	_, err = os.Stdout.Write(res)
	return err
}

// processArg handles a single path argument. Files are processed directly
// and directories are walked recursively, as gofmt does. A directory followed
// by "/..." is walked like a Go package pattern, skipping testdata, vendor,
// and directories starting with "." or "_".
func processArg(arg string) error {
	root, pattern := strings.CutSuffix(arg, "...")
	if pattern {
		root = filepath.Clean(strings.TrimSuffix(root, "/"))
		if root == "" {
			root = "."
		}
	}

	info, err := os.Stat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return processFile(root)
	}

	var errs []error
	err = filepath.WalkDir(
		root,
		func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				errs = append(errs, err)
				return nil
			}
			if d.IsDir() {
				if pattern && path != root && skipPackageDir(d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if isGoFile(d.Name()) {
				if err := processFile(path); err != nil {
					errs = append(errs, err)
				}
			}
			return nil
		},
	)
	if err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func processFile(path string) error {
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	res, err := process(path, src)
	if err != nil {
		return err
	}

	changed := !bytes.Equal(src, res)
	if *list && changed {
		fmt.Println(path)
	}
	if *write {
		if changed {
			info, err := os.Stat(path)
			if err != nil {
				return err
			}
			return os.WriteFile(path, res, info.Mode().Perm())
		}
		return nil
	}
	if !*list {
		_, err = os.Stdout.Write(res)
	}
	return err
}

func skipPackageDir(name string) bool {
	return name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

func isGoFile(name string) bool {
	return strings.HasSuffix(name, ".go") && !strings.HasPrefix(name, ".")
}

func fail(msg string) {
	_, _ = fmt.Fprintln(os.Stderr, msg)
	os.Exit(2)
}
