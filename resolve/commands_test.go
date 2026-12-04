package resolve

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/docker/sandbox-kit-spec/v3/spec"
)

// commandFiles exposes package records and executable metadata through the
// same boundary the build frontend supplies. Resolution sees only discovery's
// published provides, so package-manager names cannot affect its result.
type commandFiles struct{ fs.FS }

func (f commandFiles) ReadFile(_ context.Context, name string) ([]byte, bool, error) {
	body, err := fs.ReadFile(f.FS, strings.TrimPrefix(name, "/"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	return body, err == nil, err
}

func (f commandFiles) ReadDir(_ context.Context, name string) ([]spec.ImageEntry, bool, error) {
	name = strings.TrimPrefix(name, "/")
	if name == "" {
		name = "."
	}
	entries, err := fs.ReadDir(f.FS, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var result []spec.ImageEntry
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return nil, false, err
		}
		result = append(result, spec.ImageEntry{Name: entry.Name(), Dir: entry.IsDir(), Mode: info.Mode()})
	}
	return result, true, nil
}

func TestResolveDiscoveredCommandsAcrossPackageManagers(t *testing.T) {
	for name, records := range map[string]fstest.MapFS{
		"debian": {
			"var/lib/dpkg/status":       {Data: []byte("Package: jq\nStatus: install ok installed\nVersion: 1.8.2-1\n")},
			"var/lib/dpkg/info/jq.list": {Data: []byte("/usr/bin/jq\n")},
		},
		"apk": {
			"lib/apk/db/installed": {Data: []byte("P:jq\nV:1.8.2-r0\nF:usr/bin\nR:jq\n")},
		},
	} {
		t.Run(name, func(t *testing.T) {
			records["usr/bin/jq"] = &fstest.MapFile{Data: []byte("executable"), Mode: 0755}
			inventory, err := spec.DiscoverCommandProvides(t.Context(), []spec.CommandPlatform{{
				PlatformFiles: spec.PlatformFiles{Platform: "linux/amd64", Files: commandFiles{records}},
				Path:          "/usr/bin",
				Root:          spec.ImageEntry{Dir: true, Mode: fs.ModeDir | 0755},
			}}, nil)
			require.NoError(t, err)
			require.Equal(t, []string{"com.docker.kit.cmd/jq@1.8.2"}, inventory.Provides)
			workload := unit("reg.io/base:1", spec.KindWorkload, provides(inventory.Provides...))
			consumer := unit("reg.io/tool:1", spec.KindMixin, requires("com.docker.kit.cmd/jq >= 1.7"))
			_, err = Resolve([]*Unit{consumer, workload})
			require.NoError(t, err)

			consumer.Descriptor.Requires = []string{"jq >= 1.7"}
			_, err = Resolve([]*Unit{consumer, workload})
			require.ErrorContains(t, err, "nothing in the set provides it")

			duplicate := unit("reg.io/jq-mixin:1", spec.KindMixin, provides("com.docker.kit.cmd/jq@1.8.2"))
			_, err = Resolve([]*Unit{duplicate, workload})
			require.ErrorContains(t, err, `capability "com.docker.kit.cmd/jq" is provided by more than one kit`)
		})
	}
}
