# clint

> [!CAUTION]
> This code was written entirely by LLMs and hasn't been reviewed by a
> human. I think it's worth releasing because it does something useful,
> and I use it regularly myself. It works for how I use it, but I offer
> no guarantees beyond that.

A Go formatter and linter that fixes uncontroversial issues. It builds on
gofmt, so its output is always gofmt-formatted.

## Usage

```
go install chameth.com/clint@latest
clint [-l] [-w] [-reflow] [path ...]
```

On Arch, clint is published as the `clint` package in the
`packages.main.git.yak-wall.ts.net` pacman repository, which is how the
author's machines get it. `make` builds a binary in the checkout without
installing it.

Paths can be files, directories (processed recursively), or package patterns
such as `./...`. With no paths, clint reads from standard input.

By default the formatted source is written to standard output. `-l` lists
files whose formatting differs from clint's instead, and `-w` rewrites them in
place.

`-reflow` ignores the existing layout: every multi-line expression is joined
onto one line and then wrapped as usual, so the output depends only on the
code. Expressions containing comments, function bodies or multi-line raw
strings keep their line breaks. Running it over a codebase and reading the
diff is a way to find layouts clint's rules handle badly.

Generated files are left alone: clint doesn't rewrite, list or report on a
file with Go's standard `// Code generated ... DO NOT EDIT.` line before its
package clause, even when it's named on the command line.

Problems clint finds but can't fix are reported on standard error, and clint
exits with status 1.

## Line wrapping

On top of gofmt, clint wraps lines longer than 120 columns (counting a tab as
four). Argument lists, parameter lists, composite literals, method chains and
`&&` / `||` conditions that don't fit, or are only partly wrapped, get one
element per line, with parameters that share a type, as in
`from, to time.Time`, counting as one. Ones that would fit on a single line are joined onto it,
unless they contain comments, function bodies, multi-line literals, wrapped
structured logging calls or broken method chains.

A wrapped call's leading context (`ctx`, `gtx` or a name ending `Ctx`) goes
on the call line, as in `remote.Serve(ctx,`, with the other arguments one per
line below it, unless a comment comes before it.

A composite literal is only kept on one line if none of its elements
contains another composite literal, even an empty one, so reading a line
never means counting braces. Otherwise its elements go one per line, and
each is checked in the same way. A literal passed to a call, as in
`append(rs, host.Dir{Path: c.Dir})`, isn't nested.

When a line is too long:

- The outermost list on it is wrapped first, and lists inside it only if
  their own lines are still too long. A lone trailing method, as in
  `}.Layout(…)`, stays on the receiver's closing line, with the receiver's
  list wrapped instead. Operators like `/` aren't lists, so `a(…) / b(…)`
  wraps one of the calls rather than breaking at the `/`.
- In a mixed `&&` / `||` condition, the lowest-precedence operator is broken
  first, so each `&&` group stays on a line of its own if it fits.
- Siblings get the same layout: if one composite literal in a list is
  expanded, so is every other literal of the same type in it, such as the
  rows of a test table. A trailing literal or closure only hugs the call, as
  in `t.Run(name, func(…) {`, when it's the call's only literal or closure.
- String concatenations are filled: the line breaks after the last `+` that
  fits, with the rest indented once. A string ending in `\n` ends its line,
  so each line of the text being built gets a line of code. This also
  applies to a concatenation that has a line to itself, such as an argument
  in a wrapped call, and one laid out this way is never joined.

## Development

Line-wrapping behaviour is specified by golden files in `testdata/wrapping`:
each `<name>.input` is run through clint and compared with `<name>.golden`.
Edit a golden file to change the expected output, or run
`go test -run Golden -update` to rewrite them all from clint's current output.
Inputs must already be gofmt-formatted.
