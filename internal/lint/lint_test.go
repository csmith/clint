package lint

import (
	"go/ast"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

func TestProcessAppliesFixesAndFormats(t *testing.T) {
	res, diagnostics, err := Process(
		"x.go",
		[]byte("package x\nfunc  f( ) int { return foo }\n"),
		[]*analysis.Analyzer{rename("foo", "longerName")},
	)
	require.NoError(t, err)
	assert.Empty(t, diagnostics)
	assert.Equal(t, "package x\n\nfunc f() int { return longerName }\n", string(res))
}

func TestProcessReportsUnfixableDiagnosticsAgainstOutput(t *testing.T) {
	src := "package x\nfunc  f( ) int { return foo }\n"
	report := &analysis.Analyzer{
		Name:     "report",
		Requires: []*analysis.Analyzer{inspect.Analyzer},
		Run: func(pass *analysis.Pass) (any, error) {
			for _, id := range idents(pass) {
				if id.Name == "foo" {
					pass.Reportf(id.Pos(), "found foo")
				}
			}
			return nil, nil
		},
	}

	_, diagnostics, err := Process("x.go", []byte(src), []*analysis.Analyzer{report})
	require.NoError(t, err)
	require.Len(t, diagnostics, 1)
	assert.Equal(t, "x.go:3:23: found foo (report)", diagnostics[0].String())
}

func TestProcessRunsFurtherPassesForChainedFixes(t *testing.T) {
	res, _, err := Process(
		"x.go",
		[]byte("package x\n\nvar a = foo\n"),
		[]*analysis.Analyzer{rename("bar", "baz"), rename("foo", "bar")},
	)
	require.NoError(t, err)
	assert.Equal(t, "package x\n\nvar a = baz\n", string(res))
}

func TestProcessSkipsOverlappingFixes(t *testing.T) {
	res, _, err := Process(
		"x.go",
		[]byte("package x\n\nvar a = foo\n"),
		[]*analysis.Analyzer{rename("foo", "bar"), rename("foo", "qux")},
	)
	require.NoError(t, err)
	assert.Equal(t, "package x\n\nvar a = bar\n", string(res))
}

func TestProcessAppliesInsertionBeforeReplacementAtSameOffset(t *testing.T) {
	src := "package x\n\nvar a = foo\n"
	insert := &analysis.Analyzer{
		Name:     "insert",
		Requires: []*analysis.Analyzer{inspect.Analyzer},
		Run: func(pass *analysis.Pass) (any, error) {
			for _, id := range idents(pass) {
				if id.Name == "foo" {
					pass.Report(
						analysis.Diagnostic{
							Pos: id.Pos(),
							SuggestedFixes: []analysis.SuggestedFix{{
								TextEdits: []analysis.TextEdit{
									{Pos: id.Pos(), NewText: []byte("1 + ")},
								},
							}},
						},
					)
				}
			}
			return nil, nil
		},
	}

	res, _, err := Process("x.go", []byte(src), []*analysis.Analyzer{rename("foo", "bar"), insert})
	require.NoError(t, err)
	assert.Equal(t, "package x\n\nvar a = 1 + bar\n", string(res))
}

func TestProcessFailsWhenFixesDoNotSettle(t *testing.T) {
	grow := &analysis.Analyzer{
		Name:     "grow",
		Requires: []*analysis.Analyzer{inspect.Analyzer},
		Run: func(pass *analysis.Pass) (any, error) {
			for _, id := range idents(pass) {
				if strings.HasPrefix(id.Name, "foo") {
					fix(pass, id, id.Name+"o")
				}
			}
			return nil, nil
		},
	}

	_, _, err := Process("x.go", []byte("package x\n\nvar a = foo\n"), []*analysis.Analyzer{grow})
	assert.ErrorContains(t, err, "did not settle")
}

func TestProcessFailsWhenFixesBreakTheCode(t *testing.T) {
	_, _, err := Process("x.go", []byte("package x\n\nvar a = foo\n"), []*analysis.Analyzer{rename("foo", "(")})
	assert.ErrorContains(t, err, "invalid code")
}

func rename(from, to string) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name:     "rename_" + from,
		Requires: []*analysis.Analyzer{inspect.Analyzer},
		Run: func(pass *analysis.Pass) (any, error) {
			for _, id := range idents(pass) {
				if id.Name == from {
					fix(pass, id, to)
				}
			}
			return nil, nil
		},
	}
}

func idents(pass *analysis.Pass) []*ast.Ident {
	var ids []*ast.Ident
	for n := range pass.ResultOf[inspect.Analyzer].(*inspector.Inspector).PreorderSeq((*ast.Ident)(nil)) {
		ids = append(ids, n.(*ast.Ident))
	}
	return ids
}

func fix(pass *analysis.Pass, id *ast.Ident, text string) {
	pass.Report(
		analysis.Diagnostic{
			Pos:     id.Pos(),
			Message: "rename " + id.Name,
			SuggestedFixes: []analysis.SuggestedFix{{
				TextEdits: []analysis.TextEdit{
					{Pos: id.Pos(), End: id.End(), NewText: []byte(text)},
				},
			}},
		},
	)
}

func TestReflowIgnoresExistingLayout(t *testing.T) {
	reflow := func(src string) string {
		t.Helper()
		joined, err := Reflow("x.go", []byte(src))
		require.NoError(t, err)
		return wrap(t, string(joined))
	}
	compact := `package x

func f(alpha string, bravo int) error {
	rows := []row{
		{name: "one", value: 1},
		{name: "two", value: 2},
	}
	keep := []int{
		1, // the first
		2,
	}
	return run(ctx, alpha, bravo, rows, keep, func() error {
		return check(alpha, bravo)
	})
}
`
	sprawling := `package x

func f(
	alpha string,
	bravo int,
) error {
	rows := []row{
		{
			name:  "one",
			value: 1,
		},
		{name: "two", value: 2},
	}
	keep := []int{
		1, // the first
		2,
	}
	return run(ctx, alpha, bravo, rows, keep, func() error {
		return check(
			alpha,
			bravo,
		)
	})
}
`
	got := reflow(compact)
	assert.Equal(t, compact, got)
	assert.Equal(t, got, reflow(sprawling))
	assert.Equal(t, got, wrap(t, got))
}
