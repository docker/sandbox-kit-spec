package sandbox

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/docker/sandbox-kit-spec/v3/spec"
	"github.com/docker/sandbox-kit-spec/v3/tck/adapter"
	"github.com/docker/sandbox-kit-spec/v3/tck/report"
)

const capDisplay = spec.CapabilityDisplay

func displaySessionType(ctx context.Context, e *Env) []report.Finding {
	const fixture = "display"
	id, cleanup, err := e.sandbox(ctx, []string{"display-workload", fixture}, nil)
	defer cleanup()
	var refused *adapter.RefusedError
	if errors.As(err, &refused) && diagnosticNames(refused.Detail, capDisplay) {
		return []report.Finding{report.Skipf("runtime refused display: %s", refused.Detail)}
	}
	if err != nil {
		return []report.Finding{report.Failf("create display sandbox: %v", err)}
	}
	state, err := e.Adapter.Selection(ctx, id)
	if err != nil {
		return []report.Finding{report.Failf("read display selection: %v", err)}
	}
	if len(state.Selection.Selected) != 1 || len(state.Selection.Skipped) != 0 || !slices.Contains(state.Surface.Services, capDisplay) {
		return []report.Finding{report.Failf("expected a selected display request and service grant, got %+v", state)}
	}
	record := state.Selection.Selected[0]
	if !displayRecordMatches(e, record, fixture) || len(record.Rejected) != 0 {
		return []report.Finding{report.Failf("incorrect display selection record: %+v", record)}
	}

	output, finding := execOutput(ctx, e, id, "printenv", "XDG_SESSION_TYPE")
	if finding != nil {
		return []report.Finding{*finding}
	}
	sessionType := strings.TrimSuffix(output, "\n")
	switch strings.TrimSpace(sessionType) {
	case "", "tty", "unspecified":
		return []report.Finding{report.Failf("exec XDG_SESSION_TYPE must identify a graphical session, got %q", sessionType)}
	}

	// Create can return before the entrypoint publishes its session type.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		captured, finding := execOutput(ctx, e, id, "cat", "/var/tmp/kit-tck-display-at-launch")
		if finding == nil {
			if got := strings.TrimSuffix(captured, "\n"); got != sessionType {
				return []report.Finding{report.Failf("XDG_SESSION_TYPE at workload launch was %q, exec received %q", got, sessionType)}
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return []report.Finding{report.Failf("read workload session type: %s", finding.Detail)}
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func displayRecordMatches(e *Env, record spec.SelectionRecord, fixture string) bool {
	const path = "capabilities[0]"
	return record.Path == path && record.Source != nil && record.Source.Path == path &&
		(record.Source.Kit == fixture || record.Source.Kit == e.Fixtures(fixture)) &&
		slices.Equal(record.Members, []string{path}) && slices.Equal(record.MemberSources, []spec.CapabilitySource{*record.Source})
}

func displayNoGrant(ctx context.Context, e *Env) []report.Finding {
	id, cleanup, err := e.sandbox(ctx, []string{"display-workload"}, nil)
	defer cleanup()
	if err != nil {
		return []report.Finding{report.Failf("create sandbox without display: %v", err)}
	}
	state, err := e.Adapter.Selection(ctx, id)
	if err != nil {
		return []report.Finding{report.Failf("read selection without display: %v", err)}
	}
	// The workload declares no capabilities and the suite supplies no independent grant.
	if len(state.Selection.Selected) != 0 || slices.Contains(state.Surface.Services, capDisplay) {
		return []report.Finding{report.Failf("sandbox without a display request has a selection or display service grant: %+v", state)}
	}
	return nil
}

func displayRequiredRefused(ctx context.Context, e *Env) []report.Finding {
	_, cleanup, err := e.sandboxWith(ctx, []string{"display-workload", "display"}, adapter.CreateOptions{RejectCapabilities: []string{capDisplay}})
	defer cleanup()
	var refused *adapter.RefusedError
	if !errors.As(err, &refused) || !diagnosticNames(refused.Detail, capDisplay) {
		return []report.Finding{report.Failf("expected required display refusal naming %s, got %v", capDisplay, err)}
	}
	return nil
}

func displayOptionalSkipped(ctx context.Context, e *Env) []report.Finding {
	const fixture = "display-optional"
	id, cleanup, err := e.sandboxWith(ctx, []string{"display-workload", fixture}, adapter.CreateOptions{RejectCapabilities: []string{capDisplay}})
	defer cleanup()
	if err != nil {
		return []report.Finding{report.Failf("create sandbox with unavailable optional display: %v", err)}
	}
	state, err := e.Adapter.Selection(ctx, id)
	if err != nil {
		return []report.Finding{report.Failf("read optional display selection: %v", err)}
	}
	// The workload has no declarations; only the optional display can be recorded.
	if len(state.Selection.Selected) != 0 || len(state.Selection.Skipped) != 1 || slices.Contains(state.Surface.Services, capDisplay) {
		return []report.Finding{report.Failf("expected only a skipped display request and no display grant, got %+v", state)}
	}
	record := state.Selection.Skipped[0]
	if !displayRecordMatches(e, record, fixture) || !slices.Equal(record.Rejected, record.Members) {
		return []report.Finding{report.Failf("incomplete optional display skip record: %+v", record)}
	}
	return nil
}
