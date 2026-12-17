package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/docker/sandbox-kit-spec/v3/tck/adapter"
	"github.com/docker/sandbox-kit-spec/v3/tck/report"
)

func TestSelectionEntryMatchesWholePathSegments(t *testing.T) {
	for _, tc := range []struct {
		entry, requirement string
		want               bool
	}{
		{"ssh-agent@1/agent-reachable", "ssh-agent@1/agent-reachable", true},
		{"ssh-agent@1", "ssh-agent@1/agent-reachable", true},
		{"SPEC-v3 §6", "SPEC-v3 §6/env-expanded", true},
		{"SPEC-v3 §7.1.1", "SPEC-v3 §7.1.1/conflicts", true},
		{"ssh-agent", "ssh-agent@1/agent-reachable", false},
		{"ssh-agent@1/agent", "ssh-agent@1/agent-reachable", false},
		{"SPEC-v3 §7", "SPEC-v3 §7.1.1/conflicts", false},
		{"ssh-agent@1/", "ssh-agent@1/agent-reachable", false},
		{"", "ssh-agent@1/agent-reachable", false},
	} {
		require.Equal(t, tc.want, selects(tc.entry, tc.requirement), "%q against %q", tc.entry, tc.requirement)
	}
}

// recordingAdapter logs every verb it is invoked with, so a test can prove
// the suite never reached it.
func recordingAdapter(t *testing.T) (*adapter.Adapter, string) {
	t.Helper()
	dir := t.TempDir()
	executable := filepath.Join(dir, "adapter")
	log := filepath.Join(dir, "invocations")
	require.NoError(t, os.WriteFile(executable, []byte("#!/bin/sh\necho \"$1\" >> \"$INVOCATIONS\"\n"), 0700))
	a := adapter.New(executable)
	a.Env = []string{"INVOCATIONS=" + log}
	return a, log
}

func TestDeselectedChecksAreReportedWithoutRunning(t *testing.T) {
	a, log := recordingAdapter(t)
	ran := map[string]bool{}
	record := func(name string) func(context.Context, *Env) []report.Finding {
		return func(context.Context, *Env) []report.Finding {
			ran[name] = true
			return nil
		}
	}
	selected := []check{
		{requirement: "a@1/kept", run: record("a@1/kept")},
		{requirement: "a@1/skipped", run: record("a@1/skipped")},
		{requirement: "a@1/unclaimed", capability: "c@1", run: record("a@1/unclaimed")},
		{requirement: "b@1/outside", run: record("b@1/outside")},
		{requirement: "b@1/both", run: record("b@1/both")},
	}
	rep, err := runChecks(t.Context(), &Env{
		Adapter:  a,
		Fixtures: func(name string) string { return name },
		Claimed:  map[string]bool{},
		Only:     []string{"a@1"},
		Skip:     []string{"a@1/skipped", "b@1/both"},
	}, selected)
	require.NoError(t, err)

	require.Equal(t, map[string]bool{"a@1/kept": true}, ran)
	require.NoFileExists(t, log, "deselected and unclaimed checks must not reach the adapter")
	require.Len(t, rep.Checks, len(selected), "deselected checks stay in the report")
	details := map[string]string{}
	for _, f := range rep.Findings {
		require.Equal(t, report.Skip, f.Severity)
		details[f.Check] = f.Detail
	}
	require.Equal(t, map[string]string{
		"a@1/skipped":   "deselected by --skip",
		"a@1/unclaimed": "runtime does not claim c@1",
		"b@1/outside":   "deselected by --only",
		"b@1/both":      "deselected by --only",
	}, details)
}

func TestUnknownSelectionEntryFailsBeforeTheAdapterRuns(t *testing.T) {
	for _, tc := range []struct {
		env  Env
		want []string
	}{
		{Env{Only: []string{"a@1", "a@2"}}, []string{`--only entry "a@2"`}},
		{Env{Skip: []string{"a@1/typo"}}, []string{`--skip entry "a@1/typo"`}},
		{Env{Only: []string{"b@1"}, Skip: []string{"a"}}, []string{`--only entry "b@1"`, `--skip entry "a"`}},
	} {
		a, log := recordingAdapter(t)
		tc.env.Adapter, tc.env.Fixtures = a, func(name string) string { return name }
		_, err := runChecks(t.Context(), &tc.env, []check{{requirement: "a@1/kept", run: func(context.Context, *Env) []report.Finding {
			t.Error("a check ran despite an unknown entry")
			return nil
		}}})
		require.Error(t, err)
		for _, w := range tc.want {
			require.Contains(t, err.Error(), w)
		}
		require.NoFileExists(t, log, "an unknown entry must fail before capabilities is asked")
	}
}

// The CLI splits entry lists on commas, so an id holding one could never
// be selected or skipped.
func TestRequirementsHoldNoComma(t *testing.T) {
	for _, r := range Requirements() {
		require.NotContains(t, r, ",", "requirement id %q", r)
	}
}
