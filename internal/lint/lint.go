package lint

import (
	"bytes"
	"cmp"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/analysis"
)

// Analyzers are the rules clint applies by default.
var Analyzers = []*analysis.Analyzer{wrapAnalyzer}

// maxPasses bounds how many times fixes are applied to a single file. Fixes
// that conflict with others are skipped on one pass and retried on the next.
const maxPasses = 10

// Diagnostic is a problem an analyzer found that clint couldn't fix.
type Diagnostic struct {
	Position token.Position
	Analyzer string
	Message  string
}

func (d Diagnostic) String() string {
	return fmt.Sprintf("%s: %s (%s)", d.Position, d.Message, d.Analyzer)
}

// Process formats src with gofmt, then repeatedly runs the analyzers over it
// and applies the first suggested fix of each diagnostic, formatting again
// after each pass. It returns the final source and the diagnostics that
// remain. Diagnostic positions refer to the returned source, not src.
//
// Analyzers see a single file at a time and no type information, so
// pass.TypesInfo, pass.Pkg and pass.TypesSizes are nil.
func Process(filename string, src []byte, analyzers []*analysis.Analyzer) ([]byte, []Diagnostic, error) {
	fset, file, err := parse(filename, src)
	if err != nil {
		return nil, nil, err
	}
	src, err = render(fset, file)
	if err != nil {
		return nil, nil, err
	}

	for range maxPasses {
		fset, file, err := parse(filename, src)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: fixes produced invalid code: %w", filename, err)
		}

		diagnostics, err := run(fset, file, src, analyzers)
		if err != nil {
			return nil, nil, err
		}

		edits, remaining := selectEdits(fset, diagnostics)
		if len(edits) == 0 {
			return src, remaining, nil
		}

		src, err = format.Source(applyEdits(src, edits))
		if err != nil {
			return nil, nil, fmt.Errorf("%s: fixes produced invalid code: %w", filename, err)
		}
	}

	return nil, nil, fmt.Errorf("%s: fixes did not settle after %d passes", filename, maxPasses)
}

// Reflow joins each multi-line expression in src onto one line, so that
// Process lays it out afresh. Expressions containing comments, function
// bodies or multi-line strings keep their line breaks, though the expressions
// inside them are still joined. The result isn't gofmt-formatted.
func Reflow(filename string, src []byte) ([]byte, error) {
	fset, file, err := parse(filename, src)
	if err != nil {
		return nil, err
	}
	tf := fset.File(file.Pos())
	var edits []edit
	ast.Inspect(
		file,
		func(n ast.Node) bool {
			var start, end token.Pos
			switch n := n.(type) {
			case *ast.FieldList:
				if !n.Opening.IsValid() {
					return true
				}
				start, end = n.Opening, n.Closing+1
			case ast.Expr:
				start, end = n.Pos(), n.End()
			default:
				return true
			}
			if tf.Line(start) == tf.Line(end) {
				return false
			}
			joined, ok := joinLines(src, tf.Offset(start), tf.Offset(end), true)
			if !ok {
				return true
			}
			edits = append(edits, joined...)
			return false
		},
	)
	return applyEdits(src, edits), nil
}

type analyzerDiagnostic struct {
	analysis.Diagnostic
	analyzer *analysis.Analyzer
}

// run executes the analyzers, and any they require, over a single file.
func run(
	fset *token.FileSet,
	file *ast.File,
	src []byte,
	analyzers []*analysis.Analyzer,
) ([]analyzerDiagnostic, error) {
	var diagnostics []analyzerDiagnostic
	results := map[*analysis.Analyzer]any{}

	var exec func(a *analysis.Analyzer) error
	exec = func(a *analysis.Analyzer) error {
		if _, done := results[a]; done {
			return nil
		}
		resultOf := map[*analysis.Analyzer]any{}
		for _, req := range a.Requires {
			if err := exec(req); err != nil {
				return err
			}
			resultOf[req] = results[req]
		}

		res, err := a.Run(
			&analysis.Pass{
				Analyzer: a,
				Fset:     fset,
				Files:    []*ast.File{file},
				ResultOf: resultOf,
				Report: func(d analysis.Diagnostic) {
					diagnostics = append(diagnostics, analyzerDiagnostic{d, a})
				},
				ReadFile: func(filename string) ([]byte, error) {
					if filename != fset.File(file.Pos()).Name() {
						return nil, fmt.Errorf("%s: not the file being processed", filename)
					}
					return src, nil
				},
				ImportObjectFact:  func(types.Object, analysis.Fact) bool { return false },
				ExportObjectFact:  func(types.Object, analysis.Fact) {},
				ImportPackageFact: func(*types.Package, analysis.Fact) bool { return false },
				ExportPackageFact: func(analysis.Fact) {},
				AllObjectFacts:    func() []analysis.ObjectFact { return nil },
				AllPackageFacts:   func() []analysis.PackageFact { return nil },
			},
		)
		if err != nil {
			return fmt.Errorf("%s: %s: %w", fset.File(file.Pos()).Name(), a.Name, err)
		}
		results[a] = res
		return nil
	}

	for _, a := range analyzers {
		if err := exec(a); err != nil {
			return nil, err
		}
	}
	return diagnostics, nil
}

type edit struct {
	start, end int
	text       []byte
}

// selectEdits picks the first suggested fix of each diagnostic, skipping any
// fix that overlaps one already chosen, and returns the chosen edits sorted
// by offset. Diagnostics without a fix are returned as remaining; skipped
// fixes are not, as they'll be retried on the next pass.
func selectEdits(fset *token.FileSet, diagnostics []analyzerDiagnostic) ([]edit, []Diagnostic) {
	var chosen []edit
	var remaining []Diagnostic

	for _, d := range diagnostics {
		if len(d.SuggestedFixes) == 0 {
			remaining = append(
				remaining,
				Diagnostic{
					Position: fset.Position(d.Pos),
					Analyzer: d.analyzer.Name,
					Message:  d.Message,
				},
			)
			continue
		}

		textEdits := d.SuggestedFixes[0].TextEdits
		edits := make([]edit, len(textEdits))
		for i, te := range textEdits {
			end := te.End
			if !end.IsValid() {
				end = te.Pos
			}
			edits[i] = edit{
				start: fset.Position(te.Pos).Offset,
				end:   fset.Position(end).Offset,
				text:  te.NewText,
			}
		}
		if !slices.ContainsFunc(edits, func(e edit) bool { return overlapsAny(e, chosen) }) {
			chosen = append(chosen, edits...)
		}
	}

	slices.SortFunc(
		chosen,
		func(a, b edit) int { return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.end, b.end)) },
	)
	return chosen, remaining
}

func overlapsAny(e edit, others []edit) bool {
	for _, o := range others {
		if e.start == e.end && o.start == o.end {
			// Two insertions at the same point would have an ambiguous order.
			if e.start == o.start {
				return true
			}
		} else if e.start < o.end && o.start < e.end {
			return true
		}
	}
	return false
}

func applyEdits(src []byte, edits []edit) []byte {
	var buf bytes.Buffer
	last := 0
	for _, e := range edits {
		buf.Write(src[last:e.start])
		buf.Write(e.text)
		last = e.end
	}
	buf.Write(src[last:])
	return buf.Bytes()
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
