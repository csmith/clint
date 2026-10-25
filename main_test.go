package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProcessArgWritesGoFilesUnderPattern(t *testing.T) {
	dir := t.TempDir()
	unformatted := "package x\nfunc  f( ) {}\n"
	files := []string{"a.go", "sub/b.go", "sub/notes.txt", "sub/.hidden.go"}
	for _, f := range files {
		path := filepath.Join(dir, f)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(unformatted), 0o644))
	}

	*write = true
	t.Cleanup(func() { *write = false })
	require.NoError(t, processArg(dir+"/..."))

	read := func(f string) string {
		b, err := os.ReadFile(filepath.Join(dir, f))
		require.NoError(t, err)
		return string(b)
	}
	formatted := "package x\n\nfunc f() {}\n"
	assert.Equal(t, formatted, read("a.go"))
	assert.Equal(t, formatted, read("sub/b.go"))
	assert.Equal(t, unformatted, read("sub/notes.txt"))
	assert.Equal(t, unformatted, read("sub/.hidden.go"))
}

func TestProcessArgPatternSkipsDirsLikeGoTool(t *testing.T) {
	dir := t.TempDir()
	unformatted := "package x\nfunc  f( ) {}\n"
	files := []string{"a.go", "sub/b.go", "testdata/c.go", "vendor/d.go", ".git/e.go", "_old/f.go", "sub/testdata/g.go"}
	for _, f := range files {
		path := filepath.Join(dir, f)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(unformatted), 0o644))
	}

	*write = true
	t.Cleanup(func() { *write = false })

	require.NoError(t, processArg(filepath.Join(dir, "testdata")+"/..."))
	require.NoError(t, processArg(dir+"/..."))

	changed := func(f string) bool {
		b, err := os.ReadFile(filepath.Join(dir, f))
		require.NoError(t, err)
		return string(b) != unformatted
	}
	assert.True(t, changed("a.go"))
	assert.True(t, changed("sub/b.go"))
	assert.True(t, changed("testdata/c.go"), "pattern root is never skipped")
	assert.False(t, changed("vendor/d.go"))
	assert.False(t, changed(".git/e.go"))
	assert.False(t, changed("_old/f.go"))
	assert.False(t, changed("sub/testdata/g.go"))
}

func TestProcessArgReportsParseErrors(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bad.go"), []byte("package x\nfunc {"), 0o644))

	*list = true
	t.Cleanup(func() { *list = false })
	assert.ErrorContains(t, processArg(dir), "bad.go")
}
