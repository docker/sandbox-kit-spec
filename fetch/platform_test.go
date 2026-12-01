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

var darwinARM64 = ocispec.Platform{OS: "darwin", Architecture: "arm64"}

// publishKit tags repo:1.0.0 as an index holding one manifest per
// platform, each with its own layer, and returns the layers by platform.
func publishKit(t *testing.T, reg *registry, repo, kind string, descriptor *spec.Descriptor, platforms ...ocispec.Platform) map[string]ocispec.Descriptor {
	t.Helper()
	layers := map[string]ocispec.Descriptor{}
	var children []ocispec.Descriptor
	for _, p := range platforms {
		kit, blob := assemblyFixture(t, kind, repo, "usr/local/bin/"+repo+"-"+p.OS)
		kit.Config.Platform = p
		if descriptor != nil {
			kit.Manifest.Annotations[spec.AnnotationDescriptor] = string(kitJSON(t, descriptor))
		}
		configRaw, err := json.Marshal(kit.Config)
		require.NoError(t, err)
		kit.Manifest.Config.Digest, kit.Manifest.Config.Size = digest.FromBytes(configRaw), int64(len(configRaw))
		reg.mu.Lock()
		reg.blobs[repo+"/blobs/"+kit.Manifest.Config.Digest.String()] = configRaw
		reg.blobs[repo+"/blobs/"+kit.Manifest.Layers[0].Digest.String()] = blob
		reg.mu.Unlock()
		manifestRaw, err := json.Marshal(kit.Manifest)
		require.NoError(t, err)
		child := reg.descriptor(repo, manifestRaw, ocispec.MediaTypeImageManifest)
		child.Platform = &p
		children = append(children, child)
		layers[p.OS+"/"+p.Architecture] = kit.Manifest.Layers[0]
	}
	reg.tag(repo, "1.0.0", reg.index(t, children, nil))
	return layers
}

func TestAssembleDarwinSetFromMultiPlatformKits(t *testing.T) {
	reg := newRegistry(t)
	linux := ocispec.Platform{OS: "linux", Architecture: "arm64"}
	agent := publishKit(t, reg, "agent", spec.KindWorkload,
		&spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindWorkload, Provides: []string{"agent@1.0.0"}, Requires: []string{"tool"}},
		linux, darwinARM64)
	tool := publishKit(t, reg, "tool", spec.KindMixin, nil, linux, darwinARM64)
	client, err := New(WithPlatform(darwinARM64))
	require.NoError(t, err)

	result, err := Assemble(t.Context(), reqs(reg.ref("agent", "1.0.0"), reg.ref("tool", "1.0.0")),
		Options{Loader: client.LoadKit, LayerValidator: DefaultLayerValidator})
	require.NoError(t, err)
	require.Equal(t, darwinARM64, result.Image.Config.Platform)
	require.Equal(t, []ocispec.Descriptor{agent["darwin/arm64"], tool["darwin/arm64"]}, result.Image.Layers)

	resolution, err := resolve.Resolve(result.Resolved.Kits)
	require.NoError(t, err)
	lock := resolve.LockFrom(resolution)
	require.NoError(t, lock.VerifyRecreate(resolution))
	require.Equal(t, []string{spec.KindWorkload, spec.KindMixin}, []string{lock.Kits[0].Kind, lock.Kits[1].Kind})
}

func TestAssembleRefusesUnsupportedPlatforms(t *testing.T) {
	for _, p := range []ocispec.Platform{
		{OS: "darwin", Architecture: "amd64"},
		{OS: "windows", Architecture: "amd64"},
		{OS: "linux"},
		{},
	} {
		t.Run(p.OS+"/"+p.Architecture, func(t *testing.T) {
			kit, _ := assemblyFixture(t, spec.KindWorkload, "base", "usr/local/bin/base")
			kit.Config.Platform = p
			_, err := Assemble(t.Context(), fixtureRequests(1), Options{Loader: fixtureLoader(kit)})
			require.EqualError(t, err, `load kit example.com/kit0:1.0.0: kit image declares platform "`+p.OS+"/"+p.Architecture+`"; a kit is linux/<arch> or darwin/arm64`)
		})
	}
}

func TestAssembleRefusesMixedPlatforms(t *testing.T) {
	base, _ := assemblyFixture(t, spec.KindWorkload, "base", "usr/local/bin/base")
	tool, _ := assemblyFixture(t, spec.KindMixin, "tool", "usr/local/bin/tool")
	base.Config.Platform = ocispec.Platform{OS: "linux", Architecture: "arm64"}
	tool.Config.Platform = darwinARM64
	_, err := Assemble(t.Context(), fixtureRequests(2), Options{Loader: fixtureLoader(base, tool)})
	require.ErrorContains(t, err, "assemble: example.com/kit1:1.0.0 is darwin/arm64 but workload example.com/kit0:1.0.0 is linux/arm64")
}

func layerJSON(t *testing.T, layer ocispec.Descriptor) string {
	t.Helper()
	raw, err := json.Marshal(layer)
	require.NoError(t, err)
	return string(raw)
}
