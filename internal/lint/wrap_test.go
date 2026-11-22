package lint

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/analysis"
)

func wrap(t *testing.T, src string) string {
	t.Helper()
	res, diagnostics, err := Process("x.go", []byte(src), []*analysis.Analyzer{wrapAnalyzer})
	require.NoError(t, err)
	assert.Empty(t, diagnostics)
	return string(res)
}

func TestWrapCountsCodeAfterTheCallInTheLine(t *testing.T) {
	src := `package x

func f() {
	if err := store.UpdateMediaRelation(ctx, entityType, entityID, mediaPath, titlePtr, altTextPtr, rolePtr); err != nil {
		return
	}
}
`
	want := `package x

func f() {
	if err := store.UpdateMediaRelation(ctx,
		entityType,
		entityID,
		mediaPath,
		titlePtr,
		altTextPtr,
		rolePtr,
	); err != nil {
		return
	}
}
`
	assert.Equal(t, want, wrap(t, src))
	assert.Equal(t, want, wrap(t, want))
}

func TestWrapLeavesCallsBeforeAnotherCallInTheLine(t *testing.T) {
	src := "package x\n\nvar total = first(a, b) + second(alpha, bravo, charlie, delta, echo, foxtrot, golf, " +
		"hotel, india, juliet, kilo, lima, mike)\n"
	want := `package x

var total = first(a, b) + second(
	alpha,
	bravo,
	charlie,
	delta,
	echo,
	foxtrot,
	golf,
	hotel,
	india,
	juliet,
	kilo,
	lima,
	mike,
)
`
	assert.Equal(t, want, wrap(t, src))
}

func TestWrapJoinsOnlyWhenTheAlignedLineFits(t *testing.T) {
	// Joining the call would put it back in the aligned block, padding the
	// key so the line no longer fits.
	got := wrap(
		t,
		`package x

var table = T{
	{
		Prefix:     netip.PrefixFrom(netip.AddrFrom16([16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x01}), 128),
		Precedence: 50,
	},
}
`,
	)
	assert.Equal(t, got, wrap(t, got))
	assert.Contains(t, got, "Prefix: netip.PrefixFrom(\n")
}

func TestWrapLeavesCompositeHuggingItsOnlyElement(t *testing.T) {
	src := `package x

func f() []action {
	return []action{{
		Label: "Don't include posts like this",
		Slug:  slug,
	}}
}
`
	assert.Equal(t, src, wrap(t, src))
}

func TestWrapKeepsContextBeforeLogMessage(t *testing.T) {
	src := "package x\n\nfunc f() {\n\tslog.InfoContext(ctx, \"Request completed successfully\", " +
		"\"method\", r.Method, \"path\", r.URL.Path, \"status\", status, \"bytes\", n)\n}\n"
	want := `package x

func f() {
	slog.InfoContext(ctx,
		"Request completed successfully",
		"method", r.Method,
		"path", r.URL.Path,
		"status", status,
		"bytes", n,
	)
}
`
	assert.Equal(t, want, wrap(t, src))
}

func TestWrapLeavesChainWhenArgumentsAreAlreadyRectangular(t *testing.T) {
	src := `package x

func f() []byte {
	return message.NewPrinter(language.English).Sprintf(
		"Request ID %s served by %s in %dμs using %d db queries, which is quite a long message",
		requestID,
		shortCommit,
	)
}
`
	assert.Equal(t, src, wrap(t, src))
}

func TestWrapKeepsCommentsWhenExpanding(t *testing.T) {
	src := "package x\n\nfunc f() {\n\tcall(alpha, /* the second */ bravo, charlie, delta, echo, foxtrot, golf, " +
		"hotel, india, juliet, kilo, lima, mike, november)\n}\n"
	want := `package x

func f() {
	call(
		alpha, /* the second */
		bravo,
		charlie,
		delta,
		echo,
		foxtrot,
		golf,
		hotel,
		india,
		juliet,
		kilo,
		lima,
		mike,
		november,
	)
}
`
	assert.Equal(t, want, wrap(t, src))
}
