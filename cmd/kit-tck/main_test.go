package main

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEntryListsSplitTrimAndAccumulate(t *testing.T) {
	fs := flag.NewFlagSet("runtime", flag.ContinueOnError)
	var only entryList
	fs.Var(&only, "only", "")
	_, err := parseOperands(fs, []string{
		"--only", " ssh-agent@1 , SPEC-v3 §6/env-expanded,", "--only", "", "--only=volume@1",
	})
	require.NoError(t, err)
	require.Equal(t, entryList{"ssh-agent@1", "SPEC-v3 §6/env-expanded", "volume@1"}, only)
}

func TestRuntimeRefusesAnUnknownEntryBeforeTheAdapter(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "adapter")
	log := filepath.Join(dir, "invocations")
	require.NoError(t, os.WriteFile(executable, []byte("#!/bin/sh\necho \"$1\" >> "+log+"\n"), 0700))

	err := runRuntime([]string{"--adapter", executable, "--fixtures", dir, "--skip", "ssh-agent@1/typo"})
	require.ErrorContains(t, err, `--skip entry "ssh-agent@1/typo" matches no requirement`)
	require.NoFileExists(t, log)
}
