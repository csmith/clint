# Changelog

## Unreleased

- Initial version: formats Go files the same way as gofmt
- Wraps long or partly wrapped calls, signatures, literals, method chains and
  conditions into rectangles, outermost first, and joins ones that fit on a
  line
- Keeps a wrapped call's leading context on the call line
- Puts the elements of a composite literal that contains another literal on
  lines of their own
- Fills long string concatenations, ending a line after each string that
  ends in a newline
- Adds `-reflow` to lay code out afresh, ignoring its existing line breaks
- Leaves generated files alone
- Published as an Arch package
