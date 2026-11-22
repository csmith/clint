# clint

A Go formatter and linter that fixes uncontroversial issues. It builds on
gofmt, so its output is always gofmt-formatted.

## Usage

```
go install chameth.com/clint@latest
clint [-l] [-w] [path ...]
```

To build from a checkout and install to `/usr/local/bin`:

```
make && sudo make install
```

Paths can be files, directories (processed recursively), or package patterns
such as `./...`. With no paths, clint reads from standard input.

By default the formatted source is written to standard output. `-l` lists
files whose formatting differs from clint's instead, and `-w` rewrites them in
place.

Problems clint finds but can't fix are reported on standard error, and clint
exits with status 1.

## Line wrapping

On top of gofmt, clint wraps lines longer than 120 columns (counting a tab as
four). Argument lists, parameter lists, composite literals, method chains and
`&&` / `||` conditions that don't fit, or are only partly wrapped, get one
element per line. Ones that would fit on a single line are joined onto it,
unless they contain comments, function bodies, multi-line literals, wrapped
structured logging calls or broken method chains.

## Development

Line-wrapping behaviour is specified by golden files in `testdata/wrapping`:
each `<name>.input` is run through clint and compared with `<name>.golden`.
Edit a golden file to change the expected output, or run
`go test -run Golden -update` to rewrite them all from clint's current output.
Inputs must already be gofmt-formatted.
