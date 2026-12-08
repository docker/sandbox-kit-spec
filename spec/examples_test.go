package spec

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Every descriptor this repository ships must decode and validate against
// the current grammar; one the spec has drifted away from is worse than
// none.
//
// Two globs, because a kit that has to live next to the content it ships
// sits outside examples/ and would otherwise have no coverage at all — a
// grammar change could then break a published kit with every test green.
// skills/ is the only such kit today and is named literally rather than
// discovered: a wildcard over the repository root would silently stop
// covering a kit that moved, which is the failure this exists to prevent.
// Another one means another glob here, deliberately.
func TestExamplesDecodeAndValidate(t *testing.T) {
	// Each glob is asserted non-empty on its own, before they are joined.
	// A single check on the combined list would be satisfied by either one,
	// so a renamed examples/ would leave this green while covering only the
	// skills kit — the same silent loss of coverage the second glob exists
	// to prevent.
	matches, err := filepath.Glob(filepath.Join("..", "examples", "*", "*.yaml"))
	require.NoError(t, err)
	require.NotEmpty(t, matches, "the examples/ descriptors must be covered")

	rootKits, err := filepath.Glob(filepath.Join("..", "skills", "*.yaml"))
	require.NoError(t, err)
	require.NotEmpty(t, rootKits, "the skills kit descriptor must be covered")

	matches = append(matches, rootKits...)
	for _, path := range matches {
		t.Run(filepath.Base(path), func(t *testing.T) {
			raw, err := os.ReadFile(path)
			require.NoError(t, err)
			d, err := Decode(raw)
			require.NoError(t, err)
			_, err = ValidateDeclarations(raw, d)
			require.NoError(t, err)
			contexts := map[string]Capability{}
			for _, c := range DeclaredCapabilities(d.Capabilities) {
				if c.Type == CapabilityAgentContext || c.Type == CapabilityAgentContextV2 {
					require.True(t, c.Optional, "context versions must remain optional during rollout")
					contexts[c.Type] = c
				}
			}
			if len(contexts) > 0 {
				require.Len(t, contexts, 2, "offer legacy and modern context")
				modernConfig := maps.Clone(contexts[CapabilityAgentContextV2].Config)
				// Delivery is specific to @2; both versions retain the same body
				// and discovery destination throughout the example rollout.
				delete(modernConfig, "delivery")
				require.Equal(t, contexts[CapabilityAgentContext].Config, modernConfig)
				values, err := ResolveArgs(d.Args, nil)
				require.NoError(t, err)
				expanded, err := ExpandBuildArgs(raw, d.Args, values)
				require.NoError(t, err)
				expanded, err = ExpandCreateArgs(expanded, d.Args, values)
				require.NoError(t, err)
				d, err = Decode(expanded)
				require.NoError(t, err)
				for _, version := range []string{CapabilityAgentContext, CapabilityAgentContextV2} {
					selected := selectExampleContext(t, d, version)
					require.True(t, HasCapability(selected.Capabilities, version))
					rawSelected, err := json.Marshal(selected)
					require.NoError(t, err)
					_, err = ValidateEffective(rawSelected, selected)
					require.NoError(t, err, "selected %s must satisfy cross-entry rules", version)
				}
			} else {
				_, err = ValidateRaw(raw, d)
				require.NoError(t, err)
			}
		})
	}
}

// Model a runtime that supports one context version and the other example
// capabilities. Selection must precede composition, even for a single Kit.
func selectExampleContext(t *testing.T, d *Descriptor, version string) *Descriptor {
	t.Helper()
	var supported []string
	for _, typ := range KnownCapabilities() {
		if typ != CapabilityAgentContext && typ != CapabilityAgentContextV2 || typ == version {
			supported = append(supported, typ)
		}
	}
	selection, err := SelectCapabilities(t.Context(), "example", d, Supported(supported...))
	require.NoError(t, err)
	selected := *d
	selected.Capabilities = selection.Capabilities
	return &selected
}

// Cloud runtimes that lack session-lifetime control must still select the
// gateway's startup hook and port. Supporting runtimes retain that control.
func TestAHPExampleSelectionWithoutLongRunningSupport(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "examples", "ahp", "ahp.yaml"))
	require.NoError(t, err)
	d, err := Decode(raw)
	require.NoError(t, err)
	for _, tc := range []struct {
		name        string
		longRunning bool
	}{
		{name: "unsupported"},
		{name: "supported", longRunning: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			supported := []string{CapabilityLifecycle, CapabilityPort}
			if tc.longRunning {
				supported = append(supported, CapabilityLongRunning)
			}
			selection, err := SelectCapabilities(t.Context(), "ahp", d, Supported(supported...))
			require.NoError(t, err)
			require.True(t, HasCapability(selection.Capabilities, CapabilityLifecycle))
			require.True(t, HasCapability(selection.Capabilities, CapabilityPort))
			require.Equal(t, tc.longRunning, HasCapability(selection.Capabilities, CapabilityLongRunning))
			selectedByType := map[string]Capability{}
			for _, capability := range selection.Capabilities {
				selectedByType[capability.Type] = capability
			}
			for _, capability := range d.Capabilities {
				if capability.Type == CapabilityLifecycle || capability.Type == CapabilityPort {
					require.Equal(t, capability.Config, selectedByType[capability.Type].Config)
				}
			}
			if tc.longRunning {
				require.Empty(t, selection.Skipped)
			} else {
				require.Len(t, selection.Skipped, 1)
			}
			selected := *d
			selected.Capabilities = selection.Capabilities
			selectedRaw, err := json.Marshal(selected)
			require.NoError(t, err)
			_, err = ValidateEffective(selectedRaw, &selected)
			require.NoError(t, err)
		})
	}
}
