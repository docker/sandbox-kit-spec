package spec

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestAudioDeclarations(t *testing.T) {
	for _, typ := range []string{CapabilityAudioPlayback, CapabilityAudioCapture} {
		t.Run(typ, func(t *testing.T) {
			validate := func(entries ...Capability) error {
				_, err := Validate(&Descriptor{SchemaVersion: SchemaVersion, Kind: KindMixin, Capabilities: entries})
				return err
			}
			require.NoError(t, validate(Capability{Type: typ}))
			require.ErrorContains(t, validate(Capability{Type: typ}, Capability{Type: typ, Optional: true}), "already declared")
			for _, value := range []string{"null", "{}", `{"device":"default"}`} {
				var y, j Capability
				require.NoError(t, yaml.Unmarshal([]byte("type: "+typ+"\nconfig: "+value), &y))
				require.NoError(t, json.Unmarshal([]byte(`{"type":"`+typ+`","config":`+value+`}`), &j))
				for _, entry := range []Capability{y, j} {
					require.ErrorContains(t, validate(entry), "takes no config")
				}
			}
		})
	}
}

func TestAudioDirectionsComposeIndependently(t *testing.T) {
	merged, err := Compose([]Contribution{
		{Reference: "base", Descriptor: &Descriptor{SchemaVersion: SchemaVersion, Kind: KindWorkload, Capabilities: []Capability{
			{Type: CapabilityAudioPlayback, Optional: true}, {Type: CapabilityAudioCapture, Optional: true},
		}}},
		{Reference: "player", Descriptor: &Descriptor{SchemaVersion: SchemaVersion, Kind: KindMixin, Capabilities: []Capability{{Type: CapabilityAudioPlayback}}}},
	})
	require.NoError(t, err)
	require.Len(t, merged.Capabilities, 2)
	optional := map[string]bool{}
	for _, c := range merged.Capabilities {
		optional[c.Type] = c.Optional
	}
	require.Equal(t, map[string]bool{CapabilityAudioPlayback: false, CapabilityAudioCapture: true}, optional)
}

func TestAudioPermissionGate(t *testing.T) {
	for _, typ := range []string{CapabilityAudioCapture, CapabilityAudioPlayback} {
		for _, prior := range []string{CapabilityDisplay, CapabilityPrivileged, CapabilityAudioPlayback, CapabilityAudioCapture} {
			if prior == typ {
				continue
			}
			d := &Descriptor{Capabilities: []Capability{{Type: prior}}}
			before := SurfaceOf(d)
			d.Capabilities = append(d.Capabilities, Capability{Type: typ})
			after := SurfaceOf(d)
			require.Equal(t, []Widening{{Category: "services", Detail: typ}}, DiffWidenings(before, after))
			require.Empty(t, DiffWidenings(after, before))
		}
	}
}
