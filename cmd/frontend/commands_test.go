package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"testing"

	gwclient "github.com/moby/buildkit/frontend/gateway/client"
	ocispecs "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/require"
	fstypes "github.com/tonistiigi/fsutil/types"

	"github.com/docker/sandbox-kit-spec/v3/spec"
)

type commandReference struct {
	packagedReference
	metadata map[string]*fstypes.Stat
}

func (r commandReference) StatFile(ctx context.Context, req gwclient.StatRequest) (*fstypes.Stat, error) {
	if info, ok := r.metadata[req.Path]; ok {
		return &fstypes.Stat{Path: req.Path, Mode: info.Mode, Uid: info.Uid, Gid: info.Gid}, nil
	}
	return r.packagedReference.StatFile(ctx, req)
}

func (r commandReference) ReadDir(ctx context.Context, req gwclient.ReadDirRequest) ([]*fstypes.Stat, error) {
	entries, err := r.packagedReference.ReadDir(ctx, req)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if info, ok := r.metadata[req.Path+"/"+entry.Path]; ok {
			entry.Mode, entry.Uid, entry.Gid = info.Mode, info.Uid, info.Gid
		}
	}
	return entries, nil
}

func commandConfig(t *testing.T, path, user string) []byte {
	t.Helper()
	body, err := json.Marshal(ocispecs.Image{Config: ocispecs.ImageConfig{
		Env: []string{"PATH=/not-the-final-path", "OTHER=value", "PATH=" + path}, User: user,
	}})
	require.NoError(t, err)
	return body
}

// Package versions only describe commands selected by the final PATH and
// runnable by the final image user. Earlier build-stage defaults cannot
// establish either fact.
func TestCommandProvidesUsesFinalConfigAndGatewayMetadata(t *testing.T) {
	ref := commandReference{
		packagedReference: debianReference("1:10.0p1-7+deb13u4"),
		metadata: map[string]*fstypes.Stat{
			"/usr/bin/ssh": {Mode: 0o700, Uid: 1000, Gid: 1000},
		},
	}
	builds := []platformBuild{{ref: ref, config: commandConfig(t, "/usr/bin", "1000:1000")}}
	got, err := commandProvides(t.Context(), true, nil, nil, builds)
	require.NoError(t, err)
	require.Equal(t, []string{"com.docker.kit.cmd/python3.14@3.14.10", "com.docker.kit.cmd/python3@3.14.10", "com.docker.kit.cmd/ssh@10.0"}, got.Provides)

	builds[0].config = commandConfig(t, "/usr/bin", "2000:2000")
	got, err = commandProvides(t.Context(), true, nil, nil, builds)
	require.NoError(t, err)
	require.Equal(t, []string{"com.docker.kit.cmd/python3.14@3.14.10", "com.docker.kit.cmd/python3@3.14.10"}, got.Provides)

	builds[0].config = commandConfig(t, "/opt/bin", "1000:1000")
	got, err = commandProvides(t.Context(), true, nil, nil, builds)
	require.NoError(t, err)
	require.Empty(t, got.Provides)

	ref.metadata["/"] = &fstypes.Stat{Mode: uint32(fs.ModeDir | 0o700)}
	builds[0].config = commandConfig(t, "/usr/bin", "1000:1000")
	got, err = commandProvides(t.Context(), true, nil, nil, builds)
	require.NoError(t, err)
	require.Empty(t, got.Provides, "the image user cannot traverse the image root")
}

func TestCommandProvidesKeepsExplicitNamesAndIntersectsPlatforms(t *testing.T) {
	arm := &ocispecs.Platform{OS: "linux", Architecture: "arm64"}
	amd := &ocispecs.Platform{OS: "linux", Architecture: "amd64"}
	builds := []platformBuild{
		{platform: arm, ref: debianReference("1:10.0p1-7+deb13u4"), config: commandConfig(t, "/bin", "")},
		{platform: amd, ref: debianReference("1:10.1p1-1"), config: commandConfig(t, "/bin", "")},
	}
	got, err := commandProvides(t.Context(), true, []string{"com.docker.kit.cmd/python3@99.0"}, map[string]string{"com.docker.kit.cmd/python3.14": "/usr/bin/python3.14"}, builds)
	require.NoError(t, err)
	require.Empty(t, got.Provides, "the authored names win and ssh has no common version")
	require.NotEmpty(t, got.Warnings)

	builds[1].ref = debianReference("1:10.0p1-7+deb13u4")
	got, err = commandProvides(t.Context(), true, []string{"com.docker.kit.cmd/python3@99.0"}, map[string]string{"com.docker.kit.cmd/python3.14": "/usr/bin/python3.14"}, builds)
	require.NoError(t, err)
	require.Equal(t, []string{"com.docker.kit.cmd/ssh@10.0"}, got.Provides)
}

func TestCommandProvidesOptOutDoesNotInspectBuilds(t *testing.T) {
	got, err := commandProvides(t.Context(), false, nil, nil, []platformBuild{{config: []byte("not JSON")}})
	require.NoError(t, err)
	require.Empty(t, got.Provides)
	require.Empty(t, got.Warnings)

	_, err = commandProvides(t.Context(), true, nil, nil, []platformBuild{{config: []byte("not JSON")}})
	require.ErrorContains(t, err, "parse final image config")
}

func TestImageFilesRetainsCommandPermissionFacts(t *testing.T) {
	ref := commandReference{
		packagedReference: debianReference("10.0"),
		metadata: map[string]*fstypes.Stat{
			"/usr/bin/ssh": {Mode: 0o751, Uid: 1001, Gid: 2001},
		},
	}
	entries, present, err := (imageFiles{ref: ref}).ReadDir(t.Context(), "/usr/bin")
	require.NoError(t, err)
	require.True(t, present)
	var ssh spec.ImageEntry
	for _, entry := range entries {
		if entry.Name == "ssh" {
			ssh = entry
		}
	}
	require.Equal(t, spec.ImageEntry{Name: "ssh", Mode: fs.FileMode(0o751), UID: 1001, GID: 2001}, ssh)
}

// The same amended YAML is staged in the image and serialized into its
// annotation. Both must expose the discovered entries and omit authored
// discovery instructions. The command names use the existing reverse-DNS
// grammar, so readers do not need to understand command discovery.
func TestCommandProvidesPublishesOrdinaryEntries(t *testing.T) {
	raw := []byte(`schemaVersion: "3"
kind: workload
version: "2.0.0"
# Keep the agent's independently installed release authoritative.
provides: ["com.docker.kit.cmd/ssh@99.0"]
providesCommands: true
providesFrom: {python: /usr/bin/python3}
`)
	d, err := spec.Decode(raw)
	require.NoError(t, err)
	stripped, err := spec.WithoutProvidesFrom(raw)
	require.NoError(t, err)
	stripped, err = spec.WithoutProvidesCommands(stripped)
	require.NoError(t, err)
	builds := []platformBuild{{ref: debianReference("10.0"), config: commandConfig(t, "/usr/bin", "")}}
	commands, err := commandProvides(t.Context(), *d.ProvidesCommands, d.Provides, d.ProvidesFrom, builds)
	require.NoError(t, err)
	stated, err := statedProvides(t.Context(), d.ProvidesFrom, builds)
	require.NoError(t, err)
	yamlBody, published, err := withDerivedProvides(stripped, append(stated, commands.Provides...))
	require.NoError(t, err)
	require.Contains(t, string(yamlBody), "# Keep the agent's independently installed release authoritative.")
	jsonBody, err := json.Marshal(published)
	require.NoError(t, err)
	for _, body := range [][]byte{yamlBody, jsonBody} {
		require.NotContains(t, string(body), "providesCommands")
		require.NotContains(t, string(body), "providesFrom")
		decoded, err := spec.Decode(body)
		require.NoError(t, err)
		_, err = spec.ValidatePublished(body, decoded)
		require.NoError(t, err)
		require.Equal(t, []string{"com.docker.kit.cmd/ssh@99.0", "python@3.14.10", "com.docker.kit.cmd/python3.14@3.14.10", "com.docker.kit.cmd/python3@3.14.10"}, decoded.Provides)
	}
}
