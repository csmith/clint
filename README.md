# clint

A Go formatter and linter that fixes uncontroversial issues. It builds on
gofmt, so its output is always gofmt-formatted.

## Usage

```
go install chameth.com/clint@latest
clint [-l] [-w] [path ...]
```

Paths can be files, directories (processed recursively), or package patterns
such as `./...`. With no paths, clint reads from standard input.

By default the formatted source is written to standard output. `-l` lists
files whose formatting differs from clint's instead, and `-w` rewrites them in
place.

Problems clint finds but can't fix are reported on standard error, and clint
exits with status 1.
