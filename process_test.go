package main

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var update = flag.Bool("update", false, "rewrite golden files with the current output")

func TestProcessWrappingGolden(t *testing.T) {
	inputs, err := filepath.Glob(filepath.Join("testdata", "wrapping", "*.input"))
	require.NoError(t, err)
	require.NotEmpty(t, inputs)

	for _, input := range inputs {
		t.Run(
			strings.TrimSuffix(filepath.Base(input), ".input"),
			func(t *testing.T) {
				src, err := os.ReadFile(input)
				require.NoError(t, err)
				got, err := process(input, src)
				require.NoError(t, err)

				golden := strings.TrimSuffix(input, ".input") + ".golden"
				if *update {
					require.NoError(t, os.WriteFile(golden, got, 0o644))
					return
				}
				want, err := os.ReadFile(golden)
				require.NoError(t, err)
				assert.Equal(t, string(want), string(got))

				again, err := process(golden, want)
				require.NoError(t, err)
				assert.Equal(t, string(want), string(again), "golden output should be left unchanged")
			},
		)
	}
}

func TestProcessReflowIsStable(t *testing.T) {
	inputs, err := filepath.Glob(filepath.Join("testdata", "wrapping", "*.input"))
	require.NoError(t, err)

	for _, input := range inputs {
		t.Run(
			strings.TrimSuffix(filepath.Base(input), ".input"),
			func(t *testing.T) {
				src, err := os.ReadFile(input)
				require.NoError(t, err)

				*reflow = true
				t.Cleanup(func() { *reflow = false })
				got, err := process(input, src)
				require.NoError(t, err)
				again, err := process(input, got)
				require.NoError(t, err)
				assert.Equal(t, string(got), string(again), "reflowed output should be left unchanged by -reflow")

				*reflow = false
				again, err = process(input, got)
				require.NoError(t, err)
				assert.Equal(t, string(got), string(again), "reflowed output should be left unchanged")
			},
		)
	}
}
