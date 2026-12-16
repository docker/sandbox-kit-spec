package sandbox

import (
	"context"
	"crypto/rand"
	"fmt"
	mathrand "math/rand/v2"
	"strconv"
	"strings"
	"time"

	"github.com/docker/sandbox-kit-spec/v3/tck/adapter"
	"github.com/docker/sandbox-kit-spec/v3/tck/report"
)

const capOpenURL = "com.docker.sandbox/open-url@1"

// Each helper receives two valid requests and twelve invalid attempts.
// Reserve attempts, not launches, so invalid input cannot exhaust a
// runtime's admission budget before the second helper is exercised.
const openURLProbeBudget = 28

func openURLGuestHelper(ctx context.Context, e *Env) []report.Finding {
	id, cleanup, err := e.sandbox(ctx, []string{"open-url-workload", "open-url"}, nil)
	defer cleanup()
	if err != nil {
		return []report.Finding{report.Failf("create: %v", err)}
	}
	_, f := execOutput(ctx, e, id, "kit-tck-open-url", "interface")
	if f != nil {
		return []report.Finding{*f}
	}
	// Create may return before the entrypoint publishes its capture.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		result, f := execOutput(ctx, e, id, "cat", "/var/tmp/kit-tck-open-url-interface")
		if f == nil {
			if strings.TrimSpace(result) != "0" {
				return []report.Finding{report.Failf("workload helper interface probe failed: %s", result)}
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return []report.Finding{report.Failf("read workload interface capture: %s", f.Detail)}
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func openURLRejectsInvalid(ctx context.Context, e *Env) []report.Finding {
	id, cleanup, err := e.sandboxWith(ctx, []string{"open-url-workload", "open-url"}, adapter.CreateOptions{OpenURLIsolated: true, OpenURLBudget: openURLProbeBudget})
	defer cleanup()
	if err != nil {
		return []report.Finding{report.Failf("create with isolated host opener: %v", err)}
	}
	_, f := execOutput(ctx, e, id, "kit-tck-open-url", "invalid")
	if f != nil {
		return []report.Finding{*f}
	}
	return nil
}

// Sign-in probes draw their loopback port from the dynamic range and move
// past one an unrelated program already holds: the suite cannot see the
// runtime host's ports, and a refused first request is exactly what a held
// port looks like. A runtime that refuses every sign-in still fails, because
// no attempt succeeds.
const openURLSignInAttempts = 5

// Each sandbox makes at most openURLSignInAttempts requests to claim a port
// and, waiting for a stopped sandbox to release one, one request a second
// for openURLReleaseWait.
const (
	openURLReleaseWait   = 10 * time.Second
	openURLSignInBudget  = openURLSignInAttempts + int(openURLReleaseWait/time.Second) + 1
	openURLDynamicPorts  = 65535 - 49152 + 1
	openURLFirstDynamic  = 49152
	openURLSignInTimeout = 30 * time.Second
)

// openURLSignIn asks sandbox id's helper to open an authorize URL whose
// redirect is http://localhost:<port>/callback.
func openURLSignIn(ctx context.Context, e *Env, id string, port int, state string) (adapter.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, openURLSignInTimeout)
	defer cancel()
	return e.Adapter.Exec(ctx, id, "kit-tck-open-url", "signin", strconv.Itoa(port), state)
}

// openURLState is a fresh, unpredictable state, as the page requires of a
// workload for every sign-in.
func openURLState() string { return "kit-tck-" + rand.Text() }

// openURLHeldPort creates two isolated sandboxes and has the first one's
// sign-in claim a port, then checks that the second is refused on it with a
// message naming the port.
func openURLHeldPort(ctx context.Context, e *Env) (holder, other string, port int, holderState string, cleanup func(), findings []report.Finding) {
	opts := adapter.CreateOptions{OpenURLIsolated: true, OpenURLBudget: openURLSignInBudget}
	// Without long-running@1 a runtime may stop a sandbox when its exec
	// session ends, releasing the holder's port before the second sandbox
	// asks for it; a conforming runtime would then fail the refusal.
	kits := []string{"open-url-workload", "open-url", "long-running"}
	holder, cleanupHolder, err := e.sandboxWith(ctx, kits, opts)
	if err != nil {
		return "", "", 0, "", cleanupHolder, []report.Finding{report.Failf("create with isolated host opener: %v", err)}
	}
	other, cleanupOther, err := e.sandboxWith(ctx, kits, opts)
	cleanup = func() {
		cleanupOther()
		cleanupHolder()
	}
	if err != nil {
		return "", "", 0, "", cleanup, []report.Finding{report.Failf("create second sandbox with isolated host opener: %v", err)}
	}

	var refusals []string
	for range openURLSignInAttempts {
		candidate := openURLFirstDynamic + mathrand.IntN(openURLDynamicPorts)
		state := openURLState()
		res, err := openURLSignIn(ctx, e, holder, candidate, state)
		if err != nil {
			return "", "", 0, "", cleanup, []report.Finding{report.Failf("sign-in on port %d: %v", candidate, err)}
		}
		if res.ExitCode == 0 {
			port, holderState = candidate, state
			break
		}
		refusals = append(refusals, fmt.Sprintf("port %d: exit %d: %s", candidate, res.ExitCode, strings.TrimSpace(res.Stderr)))
	}
	if port == 0 {
		return "", "", 0, "", cleanup, []report.Finding{report.Failf("no sign-in request was accepted on %d free-looking ports: %s", openURLSignInAttempts, strings.Join(refusals, "; "))}
	}

	res, err := openURLSignIn(ctx, e, other, port, openURLState())
	if err != nil {
		return "", "", 0, "", cleanup, []report.Finding{report.Failf("second sandbox's sign-in on port %d: %v", port, err)}
	}
	if res.ExitCode == 0 {
		return "", "", 0, "", cleanup, []report.Finding{report.Failf("a second sandbox's sign-in on port %d was accepted while another sandbox's sign-in held it", port)}
	}
	if !strings.Contains(res.Stderr+res.Stdout, strconv.Itoa(port)) {
		return "", "", 0, "", cleanup, []report.Finding{report.Failf("the refusal of a sign-in on held port %d does not name the port: %q", port, strings.TrimSpace(res.Stderr+res.Stdout))}
	}
	return holder, other, port, holderState, cleanup, nil
}

func openURLCallbackPortTaken(ctx context.Context, e *Env) []report.Finding {
	_, _, _, _, cleanup, findings := openURLHeldPort(ctx, e)
	defer cleanup()
	return findings
}

// openURLCallbackReleasedOnStop judges the one closing condition the adapter
// can drive: the sandbox stopping. Closing after delivery, on the timeout,
// on inactivity, on replacement and on revocation need a host-side request
// to the listener, a clock, or a revocation operation the adapter does not
// expose.
func openURLCallbackReleasedOnStop(ctx context.Context, e *Env) []report.Finding {
	holder, other, port, _, cleanup, findings := openURLHeldPort(ctx, e)
	defer cleanup()
	if findings != nil {
		return findings
	}
	_, findings = openURLAwaitRelease(ctx, e, holder, other, port)
	return findings
}

// openURLCallbackStateReuseRefused has a second sandbox reuse the state of
// another sandbox's sign-in that just ended on the same port. Its first
// request, with a fresh state, proves the port is free again, and its retry
// with that same state shows its own sign-in is replaced rather than
// refused, so the reused state is the only reason left to refuse the last.
func openURLCallbackStateReuseRefused(ctx context.Context, e *Env) []report.Finding {
	holder, other, port, holderState, cleanup, findings := openURLHeldPort(ctx, e)
	defer cleanup()
	if findings != nil {
		return findings
	}
	otherState, findings := openURLAwaitRelease(ctx, e, holder, other, port)
	if findings != nil {
		return findings
	}
	// A client that retries its own sign-in with the same state replaces
	// it rather than being refused.
	res, err := openURLSignIn(ctx, e, other, port, otherState)
	if err != nil {
		return []report.Finding{report.Failf("sign-in on port %d retrying its own active state: %v", port, err)}
	}
	if res.ExitCode != 0 {
		return []report.Finding{report.Failf("a sandbox's retry of its own active sign-in on port %d with the same state was refused: %s", port, strings.TrimSpace(res.Stderr+res.Stdout))}
	}
	res, err = openURLSignIn(ctx, e, other, port, holderState)
	if err != nil {
		return []report.Finding{report.Failf("sign-in on port %d reusing an ended sign-in's state: %v", port, err)}
	}
	if res.ExitCode == 0 {
		return []report.Finding{report.Failf("a sign-in on port %d reusing the state of a sign-in that ended moments ago was accepted", port)}
	}
	if !strings.Contains(strings.ToLower(res.Stderr+res.Stdout), "state") {
		return []report.Finding{report.Failf("the refusal of a reused state on port %d does not name the cause: %q", port, strings.TrimSpace(res.Stderr+res.Stdout))}
	}
	return nil
}

// openURLAwaitRelease stops holder and waits for other's sign-in on port,
// with a fresh state, to be accepted.
func openURLAwaitRelease(ctx context.Context, e *Env, holder, other string, port int) (string, []report.Finding) {
	if err := e.Adapter.Stop(ctx, holder); err != nil {
		return "", []report.Finding{report.Failf("stop the sandbox holding port %d: %v", port, err)}
	}
	// The listener closes with its sandbox; allow the host a bounded moment
	// to finish closing after stop returns.
	deadline := time.Now().Add(openURLReleaseWait)
	for {
		state := openURLState()
		res, err := openURLSignIn(ctx, e, other, port, state)
		if err != nil {
			return "", []report.Finding{report.Failf("sign-in on port %d after the holder stopped: %v", port, err)}
		}
		if res.ExitCode == 0 {
			return state, nil
		}
		if time.Now().After(deadline) {
			return "", []report.Finding{report.Failf("port %d stayed held for %s after the sandbox whose sign-in held it stopped: %s", port, openURLReleaseWait, strings.TrimSpace(res.Stderr))}
		}
		select {
		case <-ctx.Done():
			return "", []report.Finding{report.Failf("waiting for port %d to be released: %v", port, ctx.Err())}
		case <-time.After(time.Second):
		}
	}
}
