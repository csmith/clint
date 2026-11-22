package lint

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"math"
	"strings"
	"unicode/utf8"

	"golang.org/x/tools/go/analysis"
)

const (
	// maxWidth is the widest a line can be before clint wraps it.
	maxWidth = 120
	// tabWidth is how many columns an indenting tab counts for.
	tabWidth = 4
)

// wrapAnalyzer lays out argument lists, parameter lists, composite literals,
// method chains and && / || conditions as rectangles. A list that would fit
// on one line is joined onto it; one that doesn't fit, or is only partly
// wrapped, gets one element per line. Nested lists are dealt with on later
// passes, once their parent's layout is settled.
var wrapAnalyzer = &analysis.Analyzer{
	Name: "wrap",
	Doc:  "wraps long or partly wrapped lists into rectangles",
	Run:  runWrap,
}

func runWrap(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		tf := pass.Fset.File(file.Pos())
		src, err := pass.ReadFile(tf.Name())
		if err != nil {
			return nil, err
		}
		w := &wrapper{
			pass:          pass,
			tf:            tf,
			src:           src,
			commentStarts: map[int]int{},
			chainLinks:    map[*ast.CallExpr]bool{},
			innerLogical:  map[*ast.BinaryExpr]bool{},
		}
		for _, g := range file.Comments {
			for _, c := range g.List {
				line := tf.Line(c.Pos())
				if _, ok := w.commentStarts[line]; !ok {
					w.commentStarts[line] = tf.Offset(c.Pos())
				}
			}
		}
		ast.Inspect(file, w.visit)
	}
	return nil, nil
}

type wrapper struct {
	pass *analysis.Pass
	tf   *token.File
	src  []byte

	// commentStarts maps a line to the offset of the first comment on it.
	commentStarts map[int]int
	// changed holds the line ranges edited in this pass. Anything else on
	// those lines waits for the next pass, when widths are known again.
	changed [][2]int
	// chainLinks are calls that are the receiver of another call in a chain.
	chainLinks map[*ast.CallExpr]bool
	// innerLogical are && / || operands of a larger && / || expression.
	innerLogical map[*ast.BinaryExpr]bool
}

// visit returns false once a node has been changed, so its children are left
// for the next pass.
func (w *wrapper) visit(n ast.Node) bool {
	if n == nil || !w.free(n) {
		return false
	}
	switch n := n.(type) {
	case *ast.CallExpr:
		return w.call(n)
	case *ast.CompositeLit:
		return w.composite(n)
	case *ast.FuncType:
		return w.funcType(n)
	case *ast.BinaryExpr:
		return w.logical(n)
	}
	return true
}

func (w *wrapper) call(c *ast.CallExpr) bool {
	if len(c.Args) == 0 {
		return w.chainLinks[c] || !w.chain(c, false)
	}

	l := w.callList(c)
	multiline := w.multiline(c.Lparen, c.Rparen)
	if multiline && !w.isKV(c) && w.join(c, c.Lparen, c.Rparen+1, c.Rparen+1, "f") {
		return false
	}
	wrapped := multiline && !w.hugs(c) && l.keep > 0 && l.keep < len(c.Args)
	if !w.chainLinks[c] && w.chain(c, wrapped) {
		return false
	}

	if multiline {
		if w.hugs(c) && w.codeWidth(w.line(c.Lparen)) <= maxWidth {
			return true
		}
		return !w.report(c, "wrap call arguments", l.expand())
	}

	if w.fits(c.Rparen + 1) {
		return true
	}
	if cl := hugTarget(c.Args[len(c.Args)-1]); cl != nil && w.width(cl.Lbrace)+1 <= maxWidth {
		return !w.report(c, "wrap composite literal", w.compositeList(cl).expand())
	}
	return !w.report(c, "wrap call arguments", l.expand())
}

// chain breaks a method chain such as a.B().C() before each method when
// it's too long, only partly broken, or ends in a call whose arguments are
// wrapped. It reports whether it made a change.
func (w *wrapper) chain(c *ast.CallExpr, wrapped bool) bool {
	var links []*ast.SelectorExpr
	for x := c; ; {
		sel, ok := x.Fun.(*ast.SelectorExpr)
		if !ok {
			break
		}
		if recv, ok := sel.X.(*ast.CallExpr); ok {
			links = append(links, sel)
			w.chainLinks[recv] = true
			x = recv
			continue
		}
		if _, ok := sel.X.(*ast.CompositeLit); ok {
			links = append(links, sel)
		}
		break
	}
	if len(links) == 0 {
		return false
	}

	broken := 0
	overflows := false
	for _, sel := range links {
		if w.multiline(sel.X.End(), sel.Sel.Pos()) {
			broken++
			continue
		}
		line := w.line(sel.Sel.Pos())
		if line == w.line(c.End()) {
			overflows = overflows || w.effectiveEnd(c.End()) > maxWidth
		} else {
			overflows = overflows || w.codeWidth(line) > maxWidth
		}
	}
	if broken == len(links) || (broken == 0 && !overflows && !wrapped) {
		return false
	}

	e := &edits{w: w}
	for _, sel := range links {
		if !w.multiline(sel.X.End(), sel.Sel.Pos()) {
			e.add(analysis.TextEdit{Pos: sel.Sel.Pos(), End: sel.Sel.Pos(), NewText: []byte("\n")})
		}
	}
	return w.report(c, "break method chain", e)
}

func (w *wrapper) callList(c *ast.CallExpr) list {
	l := list{w: w, open: c.Lparen, close: c.Rparen}
	for _, a := range c.Args {
		l.elts = append(l.elts, span{a.Pos(), a.End()})
	}
	if c.Ellipsis.IsValid() {
		l.elts[len(l.elts)-1].end = c.Ellipsis + token.Pos(len(token.ELLIPSIS.String()))
	}

	// A leading context, and a multi-line raw string that starts on the
	// opening line, stay where they are.
	if isContext(c.Args[0]) && !w.multiline(c.Lparen, c.Args[0].Pos()) {
		l.keep = 1
	}
	if l.keep < len(c.Args) {
		if lit, ok := c.Args[l.keep].(*ast.BasicLit); ok &&
			w.multiline(lit.Pos(), lit.End()) &&
			!w.multiline(c.Lparen, lit.Pos()) {
			l.keep++
		}
	}

	// Structured logging calls get each key and value on a line together.
	pairs := len(c.Args)
	if msg, ok := w.kvMessage(c); ok {
		pairs = max(msg+1, l.keep)
	}
	for i := l.keep; i < pairs; i++ {
		l.units = append(l.units, [2]int{i, i})
	}
	for i := pairs; i < len(c.Args); i += 2 {
		l.units = append(l.units, [2]int{i, i + 1})
	}
	return l
}

var kvFuncs = map[string]bool{
	"Debug": true, "Info": true, "Warn": true, "Error": true,
	"DebugContext": true, "InfoContext": true, "WarnContext": true, "ErrorContext": true,
}

func (w *wrapper) isKV(c *ast.CallExpr) bool {
	_, ok := w.kvMessage(c)
	return ok
}

// kvMessage returns the index of the message argument if c looks like a
// structured logging call: a message followed by pairs of string keys and
// values.
func (w *wrapper) kvMessage(c *ast.CallExpr) (int, bool) {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok || !kvFuncs[sel.Sel.Name] {
		return 0, false
	}
	msg := 0
	if strings.HasSuffix(sel.Sel.Name, "Context") {
		msg = 1
	}
	rest := len(c.Args) - msg - 1
	if rest < 2 || rest%2 != 0 {
		return 0, false
	}
	for i := msg + 1; i < len(c.Args); i += 2 {
		if lit, ok := c.Args[i].(*ast.BasicLit); !ok || lit.Kind != token.STRING {
			return 0, false
		}
	}
	return msg, true
}

// hugs reports whether c's last argument is a literal whose braces wrap the
// call, as in t.Run(name, func(t *testing.T) {...}), with everything else on
// the opening line.
func (w *wrapper) hugs(c *ast.CallExpr) bool {
	if len(c.Args) == 0 || c.Ellipsis.IsValid() {
		return false
	}
	last := c.Args[len(c.Args)-1]
	if w.multiline(c.Lparen, last.Pos()) || w.multiline(last.End(), c.Rparen) {
		return false
	}
	switch last := last.(type) {
	case *ast.FuncLit, *ast.CompositeLit:
		return true
	case *ast.UnaryExpr:
		_, ok := last.X.(*ast.CompositeLit)
		return ok && last.Op == token.AND
	case *ast.CallExpr:
		return w.hugs(last)
	}
	return false
}

// hugTarget finds the composite literal in a call's last argument, e, whose
// braces could wrap the call instead of the call's own parentheses.
func hugTarget(e ast.Expr) *ast.CompositeLit {
	switch e := e.(type) {
	case *ast.CompositeLit:
		return e
	case *ast.UnaryExpr:
		if cl, ok := e.X.(*ast.CompositeLit); ok && e.Op == token.AND {
			return cl
		}
	case *ast.CallExpr:
		if len(e.Args) > 0 && !e.Ellipsis.IsValid() {
			return hugTarget(e.Args[len(e.Args)-1])
		}
	}
	return nil
}

func isContext(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && (id.Name == "ctx" || id.Name == "gtx" || strings.HasSuffix(id.Name, "Ctx"))
}

// composite wraps composite literals that are too long or partly wrapped.
// Multi-line literals are never joined, and elements may share lines as long
// as the braces are on lines of their own.
func (w *wrapper) composite(cl *ast.CompositeLit) bool {
	if len(cl.Elts) == 0 {
		return true
	}
	l := w.compositeList(cl)
	if w.multiline(cl.Lbrace, cl.Rbrace) {
		if l.expandEnds().empty() || w.hugsElement(cl) {
			return true
		}
		return !w.report(cl, "wrap composite literal", l.expand())
	}
	if w.fits(cl.Rbrace + 1) {
		return true
	}
	return !w.report(cl, "wrap composite literal", l.expand())
}

// hugsElement reports whether cl's only element is a literal whose braces
// wrap cl's, as in []T{{...}}.
func (w *wrapper) hugsElement(cl *ast.CompositeLit) bool {
	if len(cl.Elts) != 1 {
		return false
	}
	elt := cl.Elts[0]
	if u, ok := elt.(*ast.UnaryExpr); ok && u.Op == token.AND {
		elt = u.X
	}
	_, ok := elt.(*ast.CompositeLit)
	return ok && !w.multiline(cl.Lbrace, elt.Pos()) && !w.multiline(elt.End(), cl.Rbrace)
}

func (w *wrapper) compositeList(cl *ast.CompositeLit) list {
	l := list{w: w, open: cl.Lbrace, close: cl.Rbrace}
	for i, e := range cl.Elts {
		l.elts = append(l.elts, span{e.Pos(), e.End()})
		l.units = append(l.units, [2]int{i, i})
	}
	return l
}

func (w *wrapper) funcType(ft *ast.FuncType) bool {
	if fl := ft.Params; fl != nil && fl.Opening.IsValid() && len(fl.List) > 0 {
		end := fl.Closing + 1
		if ft.Results != nil && !w.multiline(fl.Closing, ft.End()) {
			end = ft.End()
		}
		if !w.fieldList(fl, end) {
			return false
		}
	}
	if fl := ft.Results; fl != nil && fl.Opening.IsValid() && len(fl.List) > 0 {
		return w.fieldList(fl, fl.Closing+1)
	}
	return true
}

// fieldList wraps a parameter or result list. When the list doesn't fit on
// the line, the fields go together on the next line if they fit there, and
// one per line otherwise. end is where the rest of the signature ends, if
// it's on the same line as the closing parenthesis.
func (w *wrapper) fieldList(fl *ast.FieldList, end token.Pos) bool {
	l := list{w: w, open: fl.Opening, close: fl.Closing}
	for i, f := range fl.List {
		l.elts = append(l.elts, span{f.Pos(), f.End()})
		l.units = append(l.units, [2]int{i, i})
	}
	first, last := fl.List[0].Pos(), fl.List[len(fl.List)-1].End()

	if w.multiline(fl.Opening, fl.Closing) {
		if w.join(fl, fl.Opening, fl.Closing+1, end, "func") {
			return false
		}
		if l.expandEnds().empty() && (!w.multiline(first, last) || l.expand().empty()) {
			return true
		}
	} else if w.fits(end) {
		return true
	}

	if joined, flat, ok := w.flatten(first, last, "func(", ")"); ok {
		inner := w.indent(w.line(fl.Opening)) + tabWidth + utf8.RuneCountInString(flat) + len(",")
		if inner <= maxWidth {
			e := l.expandEnds()
			e.add(joined...)
			return !w.report(fl, "wrap parameters", e)
		}
	}
	return !w.report(fl, "wrap parameters", l.expand())
}

// logical wraps a chain of && and || operators, breaking after each one.
func (w *wrapper) logical(b *ast.BinaryExpr) bool {
	if w.innerLogical[b] || (b.Op != token.LAND && b.Op != token.LOR) {
		return true
	}
	var operands []ast.Expr
	var ops []*ast.BinaryExpr
	var flatten func(e ast.Expr)
	flatten = func(e ast.Expr) {
		if be, ok := e.(*ast.BinaryExpr); ok && (be.Op == token.LAND || be.Op == token.LOR) {
			w.innerLogical[be] = true
			flatten(be.X)
			ops = append(ops, be)
			flatten(be.Y)
			return
		}
		operands = append(operands, e)
	}
	flatten(b)

	e := &edits{w: w}
	broken := 0
	for i, op := range ops {
		opEnd := op.OpPos + token.Pos(len(op.Op.String()))
		if w.multiline(opEnd, operands[i+1].Pos()) {
			broken++
		}
		e.breakBefore(opEnd, operands[i+1].Pos())
	}

	if broken > 0 && w.join(b, b.Pos(), b.End(), b.End(), "") {
		return false
	}
	switch {
	case broken == len(ops):
		return true
	case broken > 0:
		return !w.report(b, "wrap condition", e)
	case w.multiline(b.Pos(), b.End()):
		// An operand spans lines, but the operators share the first line.
		if w.codeWidth(w.line(b.Pos())) <= maxWidth {
			return true
		}
	case w.fits(b.End()):
		return true
	}
	return !w.report(b, "wrap condition", e)
}

// join joins the source from start to end onto one line, if it can be and
// the line would fit. tail is where the code following end on its line
// stops. prefix makes the joined text parse as an expression.
func (w *wrapper) join(n ast.Node, start, end, tail token.Pos, prefix string) bool {
	if !w.joinable(n) {
		return false
	}
	joined, flat, ok := w.flatten(start, end, prefix, "")
	if !ok {
		return false
	}
	width := w.width(start) + utf8.RuneCountInString(flat) + w.effectiveEnd(tail) - w.width(end)
	if width > maxWidth || w.joinedWidth(joined, start, flat) > maxWidth {
		return false
	}
	e := &edits{w: w}
	e.add(joined...)
	return w.report(n, "join onto one line", e)
}

// joinedWidth formats the file with joined applied, and returns the width of
// the joined line, ignoring any trailing comment. Joining can change how the
// surrounding lines are aligned, so the width can't be worked out from the
// current layout alone.
func (w *wrapper) joinedWidth(joined []analysis.TextEdit, start token.Pos, flat string) int {
	es := make([]edit, len(joined))
	for i, te := range joined {
		es[i] = edit{start: w.offset(te.Pos), end: w.offset(te.End), text: te.NewText}
	}
	out, err := format.Source(applyEdits(w.src, es))
	if err != nil {
		return math.MaxInt
	}
	ends := tokenEnds(out)
	last := len(tokenEnds(w.src[:w.offset(start)])) + len(tokenEnds([]byte(flat))) - 1
	if last >= len(ends) {
		return math.MaxInt
	}
	lineEnd := len(out)
	if i := bytes.IndexByte(out[ends[last]:], '\n'); i >= 0 {
		lineEnd = ends[last] + i
	}
	for last+1 < len(ends) && ends[last+1] <= lineEnd {
		last++
	}
	return width(out, ends[last])
}

// tokenEnds returns the offset of the end of each token in src, ignoring
// comments and automatically inserted semicolons.
func tokenEnds(src []byte) []int {
	fset := token.NewFileSet()
	var s scanner.Scanner
	s.Init(fset.AddFile("", -1, len(src)), src, nil, 0)
	var ends []int
	for {
		pos, t, lit := s.Scan()
		switch {
		case t == token.EOF:
			return ends
		case t == token.SEMICOLON && lit == "\n":
			continue
		}
		length := len(lit)
		if lit == "" {
			length = len(t.String())
		}
		ends = append(ends, fset.Position(pos).Offset+length)
	}
}

// joinable reports whether n has no multi-line composite literals or
// structured logging calls, whose layout is left alone once wrapped.
func (w *wrapper) joinable(n ast.Node) bool {
	ok := true
	ast.Inspect(
		n,
		func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CompositeLit:
				ok = ok && !w.multiline(n.Lbrace, n.Rbrace)
			case *ast.CallExpr:
				ok = ok && !(w.isKV(n) && w.multiline(n.Lparen, n.Rparen))
			}
			return ok
		},
	)
	return ok
}

// flatten returns the edits that put the source from start to end on one
// line, and the result as gofmt would print it. It fails if the source has
// comments, statements, multi-line strings or a broken method chain.
func (w *wrapper) flatten(start, end token.Pos, prefix, suffix string) ([]analysis.TextEdit, string, bool) {
	text := w.src[w.offset(start):w.offset(end)]
	fset := token.NewFileSet()
	var s scanner.Scanner
	s.Init(fset.AddFile("", -1, len(text)), text, nil, scanner.ScanComments)

	type tok struct {
		tok        token.Token
		start, end int
	}
	var toks []tok
	for {
		pos, t, lit := s.Scan()
		off := fset.Position(pos).Offset
		if t == token.EOF {
			break
		}
		switch {
		case t == token.SEMICOLON && lit == "\n":
			if off < len(text) {
				return nil, "", false
			}
			continue
		case t == token.COMMENT, t == token.STRING && strings.Contains(lit, "\n"):
			return nil, "", false
		}
		length := len(lit)
		if lit == "" {
			length = len(t.String())
		}
		toks = append(toks, tok{t, off, off + length})
	}

	var joined []analysis.TextEdit
	var flat bytes.Buffer
	last := 0
	for i := 1; i < len(toks); i++ {
		prev, next := toks[i-1], toks[i]
		if !bytes.Contains(text[prev.end:next.start], []byte("\n")) {
			continue
		}
		if prev.tok == token.PERIOD {
			return nil, "", false
		}
		from, repl := prev.end, " "
		switch {
		case next.tok == token.RPAREN || next.tok == token.RBRACK || next.tok == token.RBRACE:
			repl = ""
			if prev.tok == token.COMMA {
				from = prev.start
			}
		case prev.tok == token.LPAREN || prev.tok == token.LBRACK || prev.tok == token.LBRACE:
			repl = ""
		}
		flat.Write(text[last:from])
		flat.WriteString(repl)
		last = next.start
		joined = append(
			joined,
			analysis.TextEdit{Pos: start + token.Pos(from), End: start + token.Pos(next.start), NewText: []byte(repl)},
		)
	}
	flat.Write(text[last:])

	expr, err := parser.ParseExpr(prefix + flat.String() + suffix)
	if err != nil {
		return nil, "", false
	}
	var out bytes.Buffer
	if err := format.Node(&out, token.NewFileSet(), expr); err != nil {
		return nil, "", false
	}
	return joined, strings.TrimSuffix(strings.TrimPrefix(out.String(), prefix), suffix), true
}

// report suggests e as a fix for n, if it changes anything, and reports
// whether it did.
func (w *wrapper) report(n ast.Node, msg string, e *edits) bool {
	if e.empty() {
		return false
	}
	w.changed = append(w.changed, [2]int{w.line(n.Pos()), w.line(n.End())})
	w.pass.Report(
		analysis.Diagnostic{
			Pos:            n.Pos(),
			End:            n.End(),
			Message:        msg,
			SuggestedFixes: []analysis.SuggestedFix{{Message: msg, TextEdits: e.list}},
		},
	)
	return true
}

func (w *wrapper) free(n ast.Node) bool {
	start, end := w.line(n.Pos()), w.line(n.End())
	for _, r := range w.changed {
		if start <= r[1] && r[0] <= end {
			return false
		}
	}
	return true
}

type span struct{ start, end token.Pos }

// list is a bracketed, comma-separated list of elements. Its units are the
// groups of elements that each get a line of their own when it's wrapped,
// after the first keep elements, which stay on the opening line.
type list struct {
	w           *wrapper
	open, close token.Pos
	elts        []span
	units       [][2]int
	keep        int
}

// expand returns the edits that put each unit on its own line. A list that
// is already laid out that way gets none.
func (l list) expand() *edits {
	e := &edits{w: l.w}
	if len(l.units) == 0 {
		return e
	}
	prev := l.open + 1
	if l.keep > 0 {
		prev = l.w.commaAfter(l.elts[l.keep-1].end)
	}
	for _, u := range l.units {
		e.breakBefore(prev, l.elts[u[0]].start)
		prev = l.w.commaAfter(l.elts[u[1]].end)
	}
	e.closeList(l.elts[len(l.elts)-1].end, l.close)
	return e
}

// expandEnds returns the edits that put the brackets on lines of their own.
func (l list) expandEnds() *edits {
	e := &edits{w: l.w}
	e.breakBefore(l.open+1, l.elts[0].start)
	e.closeList(l.elts[len(l.elts)-1].end, l.close)
	return e
}

type edits struct {
	w    *wrapper
	list []analysis.TextEdit
}

func (e *edits) empty() bool {
	return len(e.list) == 0
}

func (e *edits) add(te ...analysis.TextEdit) {
	e.list = append(e.list, te...)
}

// breakBefore starts next on a new line, breaking straight after from (the
// end of the previous token) if they're on the same line.
func (e *edits) breakBefore(from, next token.Pos) {
	if !e.w.multiline(from, next) {
		e.add(analysis.TextEdit{Pos: from, End: from, NewText: []byte("\n")})
	}
}

// closeList puts the closing bracket at end on its own line after the last
// element, adding the trailing comma that needs.
func (e *edits) closeList(last, end token.Pos) {
	comma := e.w.commaAfter(last)
	if comma == last {
		if !e.w.multiline(last, end) {
			e.add(analysis.TextEdit{Pos: last, End: last, NewText: []byte(",\n")})
		}
		return
	}
	e.breakBefore(comma, end)
}

// commaAfter returns the position just after the comma that follows pos,
// skipping whitespace and comments, or pos if there isn't one.
func (w *wrapper) commaAfter(pos token.Pos) token.Pos {
	off := w.offset(pos)
	for off < len(w.src) {
		rest := w.src[off:]
		switch {
		case rest[0] == ',':
			return w.tf.Pos(off + 1)
		case rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\n':
			off++
		case bytes.HasPrefix(rest, []byte("//")):
			i := bytes.IndexByte(rest, '\n')
			if i < 0 {
				return pos
			}
			off += i
		case bytes.HasPrefix(rest, []byte("/*")):
			i := bytes.Index(rest, []byte("*/"))
			if i < 0 {
				return pos
			}
			off += i + 2
		default:
			return pos
		}
	}
	return pos
}

func (w *wrapper) offset(pos token.Pos) int {
	return w.tf.Offset(pos)
}

func (w *wrapper) line(pos token.Pos) int {
	return w.tf.Line(pos)
}

func (w *wrapper) multiline(from, to token.Pos) bool {
	return w.line(from) != w.line(to)
}

func (w *wrapper) width(pos token.Pos) int {
	return width(w.src, w.offset(pos))
}

func (w *wrapper) effectiveEnd(pos token.Pos) int {
	return effectiveEnd(w.src, w.offset(pos))
}

// fits reports whether a node on one line, ending at end, fits. It fits if
// its line does, or if it ends within the limit and is followed by a bracket
// that can be wrapped instead.
func (w *wrapper) fits(end token.Pos) bool {
	if w.effectiveEnd(end) > maxWidth {
		return false
	}
	line := w.line(end)
	if w.codeWidth(line) <= maxWidth {
		return true
	}
	rest := w.src[w.offset(end):]
	rest = rest[:bytes.IndexByte(rest, '\n')+1]
	if c, ok := w.commentStarts[line]; ok && c >= w.offset(end) {
		rest = rest[:c-w.offset(end)]
	}
	return bytes.ContainsAny(rest, "([")
}

// codeWidth is the display width of a line, ignoring any trailing comment.
func (w *wrapper) codeWidth(line int) int {
	start := w.offset(w.tf.LineStart(line))
	end := len(w.src)
	if line < w.tf.LineCount() {
		end = w.offset(w.tf.LineStart(line+1)) - 1
	}
	if c, ok := w.commentStarts[line]; ok {
		end = c
	}
	return displayWidth(bytes.TrimRight(w.src[start:end], " \t"))
}

func (w *wrapper) indent(line int) int {
	start := w.offset(w.tf.LineStart(line))
	tabs := 0
	for start+tabs < len(w.src) && w.src[start+tabs] == '\t' {
		tabs++
	}
	return tabs * tabWidth
}

// width is the display width of off's line up to off.
func width(src []byte, off int) int {
	return displayWidth(src[bytes.LastIndexByte(src[:off], '\n')+1 : off])
}

// effectiveEnd is the width of off's line up to off, plus any closing
// brackets and separators that follow it.
func effectiveEnd(src []byte, off int) int {
	rest := src[off:]
	if i := bytes.IndexByte(rest, '\n'); i >= 0 {
		rest = rest[:i]
	}
	n := 0
	for n < len(rest) && strings.IndexByte(" )]}{,;:", rest[n]) >= 0 {
		n++
	}
	return width(src, off) + len(bytes.TrimRight(rest[:n], " "))
}

func displayWidth(b []byte) int {
	return utf8.RuneCount(b) + bytes.Count(b, []byte("\t"))*(tabWidth-1)
}
