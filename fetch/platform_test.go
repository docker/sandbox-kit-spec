package fetch

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/require"

	"github.com/docker/sandbox-kit-spec/v3/resolve"
	"github.com/docker/sandbox-kit-spec/v3/spec"
)

// A Linux set's lock and assembled metadata are pinned byte for byte, so a
// change that admits another platform cannot move what a Linux runtime
// already records and runs.
func TestAssembleLinuxSetOutputIsPinned(t *testing.T) {
	linux := ocispec.Platform{OS: "linux", Architecture: "amd64"}
	base, _ := assemblyFixture(t, spec.KindWorkload, "base", "usr/local/bin/base")
	tool, _ := assemblyFixture(t, spec.KindMixin, "tool", "usr/local/bin/tool")
	for _, kit := range []*LoadedKit{base, tool} {
		kit.Config.Platform = linux
	}
	base.Config.Config.Entrypoint = []string{"/bin/agent"}
	base.Descriptor = kitJSON(t, &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindWorkload, Requires: []string{"tool"}})
	result, err := Assemble(t.Context(), fixtureRequests(2), Options{LayerValidator: DefaultLayerValidator, Loader: fixtureLoader(base, tool)})
	require.NoError(t, err)

	resolution, err := resolve.Resolve(result.Resolved.Kits)
	require.NoError(t, err)
	lock, err := resolve.LockFrom(resolution).Marshal()
	require.NoError(t, err)
	manifest, err := result.Image.Manifest()
	require.NoError(t, err)
	manifestRaw, err := json.Marshal(manifest)
	require.NoError(t, err)
	configRaw, err := json.Marshal(result.Image.Config)
	require.NoError(t, err)

	require.Equal(t, `{
  "version": 1,
  "kits": [
    {
      "reference": "example.com/kit0:1.0.0",
      "digest": "`+digest.FromString("base").String()+`",
      "image": "example.com/kit0@`+digest.FromString("base").String()+`",
      "kind": "workload",
      "permissions": {}
    },
    {
      "reference": "example.com/kit1:1.0.0",
      "digest": "`+digest.FromString("tool").String()+`",
      "image": "example.com/kit1@`+digest.FromString("tool").String()+`",
      "kind": "mixin",
      "permissions": {}
    }
  ]
}`, string(lock))
	require.Equal(t, `{"architecture":"amd64","os":"linux","config":{"Entrypoint":["/bin/agent"]},"rootfs":{"type":"layers","diff_ids":["`+
		base.Config.RootFS.DiffIDs[0].String()+`","`+tool.Config.RootFS.DiffIDs[0].String()+`"]},"history":[{"created_by":"sandbox-kit assemble `+
		digest.FromString("tool").String()+`","comment":"kit overlay layer"}]}`, string(configRaw))
	require.Equal(t, `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"`+
		digest.FromBytes(configRaw).String()+`","size":`+strconv.Itoa(len(configRaw))+`},"layers":[`+
		layerJSON(t, base.Manifest.Layers[0])+`,`+layerJSON(t, tool.Manifest.Layers[0])+`]}`, string(manifestRaw))
}

func layerJSON(t *testing.T, layer ocispec.Descriptor) string {
	t.Helper()
	raw, err := json.Marshal(layer)
	require.NoError(t, err)
	return string(raw)
}
