package spec

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestGuestPIDIsConfiglessAndSingleton(t *testing.T) {
	mixin := func(caps ...Capability) *Descriptor {
		return &Descriptor{SchemaVersion: SchemaVersion, Kind: KindMixin, Capabilities: caps}
	}
	for _, optional := range []bool{false, true} {
		_, err := Validate(mixin(Capability{Type: CapabilityGuestPID, Optional: optional}))
		require.NoError(t, err)
	}

	_, err := Validate(mixin(
		Capability{Type: CapabilityGuestPID},
		Capability{Type: CapabilityGuestPID, Optional: true},
	))
	require.ErrorContains(t, err, "already declared")

	for _, spelling := range []string{"{}", "null", `{"namespace": "host"}`} {
		t.Run(spelling, func(t *testing.T) {
			var fromYAML, fromJSON Capability
			require.NoError(t, yaml.Unmarshal([]byte("type: "+CapabilityGuestPID+"\nconfig: "+spelling+"\n"), &fromYAML))
			require.NoError(t, json.Unmarshal([]byte(`{"type":"`+CapabilityGuestPID+`","config":`+spelling+`}`), &fromJSON))
			for _, declaration := range []Capability{fromYAML, fromJSON} {
				_, err := Validate(mixin(declaration))
				require.ErrorContains(t, err, "takes no config")
			}
		})
	}
}

func TestGuestPIDComposesToOneRequiredGrant(t *testing.T) {
	merged, err := Compose([]Contribution{
		{Reference: "base", Descriptor: &Descriptor{
			SchemaVersion: SchemaVersion, Kind: KindWorkload,
			Capabilities: []Capability{{Type: CapabilityGuestPID, Optional: true}},
		}},
		{Reference: "monitor", Descriptor: &Descriptor{
			SchemaVersion: SchemaVersion, Kind: KindMixin,
			Capabilities: []Capability{{Type: CapabilityGuestPID}},
		}},
	})
	require.NoError(t, err)
	require.Len(t, merged.Capabilities, 1)
	require.Equal(t, CapabilityGuestPID, merged.Capabilities[0].Type)
	require.False(t, merged.Capabilities[0].Optional)
}

func TestGuestPIDSurfaceRequiresIndependentApproval(t *testing.T) {
	require.False(t, PrivilegedOf([]Capability{{Type: CapabilityGuestPID}}))
	for _, existing := range [][]Capability{
		nil,
		{{Type: CapabilityPrivileged}},
		{{Type: CapabilityDockerd}},
	} {
		descriptor := &Descriptor{Capabilities: existing}
		granted := SurfaceOf(descriptor)
		descriptor.Capabilities = append(descriptor.Capabilities, Capability{Type: CapabilityGuestPID})
		candidate := SurfaceOf(descriptor)
		require.Equal(t, []Widening{{Category: "services", Detail: CapabilityGuestPID}}, DiffWidenings(granted, candidate))
		require.Empty(t, DiffWidenings(candidate, granted))
	}
}
