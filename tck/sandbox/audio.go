package sandbox

import (
	"context"
	"errors"
	"slices"

	"github.com/docker/sandbox-kit-spec/v3/tck/adapter"
	"github.com/docker/sandbox-kit-spec/v3/tck/report"
)

// Probe the permission surface without playing sound or opening a microphone.
func audioGrant(fixture, requested, other string) func(context.Context, *Env) []report.Finding {
	return func(ctx context.Context, e *Env) []report.Finding {
		id, cleanup, err := e.sandbox(ctx, []string{fixtureWorkload, fixture}, nil)
		defer cleanup()
		var refused *adapter.RefusedError
		if errors.As(err, &refused) && diagnosticNames(refused.Detail, requested) {
			return []report.Finding{report.Skipf("runtime refused %s: %s", requested, refused.Detail)}
		}
		if err != nil {
			return []report.Finding{report.Failf("create %s sandbox: %v", fixture, err)}
		}
		state, err := e.Adapter.Selection(ctx, id)
		if err != nil {
			return []report.Finding{report.Failf("read %s selection: %v", fixture, err)}
		}
		services := state.Surface.Services
		if !slices.Contains(services, requested) || slices.Contains(services, other) {
			return []report.Finding{report.Failf("expected %s without %s, got %v", requested, other, services)}
		}
		return nil
	}
}
