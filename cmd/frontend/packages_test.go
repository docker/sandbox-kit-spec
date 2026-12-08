package main

import (
	"testing"

	gwclient "github.com/moby/buildkit/frontend/gateway/client"
	"github.com/stretchr/testify/require"

	"github.com/docker/sandbox-kit-spec/v3/spec"
)

// Package aliases must describe the same inventory on every platform.
// Otherwise one spelling could satisfy a requirement the other cannot.
func TestDerivedPackageProvidesShareBothNamespaceIntersections(t *testing.T) {
	for _, tc := range []struct {
		name, database, first, second string
		want                          []string
	}{
		{
			name: "debian", database: spec.DpkgStatusPath,
			first: "Package: common\nStatus: install ok installed\nVersion: 1:5.2.37-2\n\n" +
				"Package: moved\nStatus: install ok installed\nVersion: 1.0-1\n\n" +
				"Package: only-here\nStatus: install ok installed\nVersion: 3.0-1\n",
			second: "Package: common\nStatus: install ok installed\nVersion: 5.2.37-3\n\n" +
				"Package: moved\nStatus: install ok installed\nVersion: 2.0-1\n",
			want: []string{"deb/common@5.2.37", "com.docker.kit.deb/common@5.2.37"},
		},
		{
			name: "alpine", database: spec.ApkInstalledPath,
			first:  "P:common\nV:5.2.37-r1\n\nP:moved\nV:1.0-r0\n\nP:only-here\nV:3.0-r0\n",
			second: "P:common\nV:5.2.37-r2\n\nP:moved\nV:2.0-r0\n",
			want:   []string{"apk/common@5.2.37", "com.docker.kit.apk/common@5.2.37"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := packagedReference{files: map[string]string{tc.database: tc.first}}
			second := packagedReference{files: map[string]string{tc.database: tc.second}}
			got, err := derivedProvides(t.Context(), []gwclient.Reference{first, second})
			require.NoError(t, err)
			require.ElementsMatch(t, tc.want, got,
				"neither spelling publishes a platform-only package or a changing version")

			raw, published, err := withDerivedProvides([]byte(`schemaVersion: "3"
kind: workload
# The release version belongs to the kit, not its package inventory.
provides: ["shell@1.2.3"]
`), got)
			require.NoError(t, err)
			require.ElementsMatch(t, append([]string{"shell@1.2.3"}, tc.want...), published.Provides)
			staged, err := spec.Decode(raw)
			require.NoError(t, err)
			require.Equal(t, published.Provides, staged.Provides,
				"the staged YAML and annotation descriptor carry both names")
			require.Equal(t, "1.2.3", spec.OCIAnnotations(published)[spec.OCIAnnotationVersion])
			require.Contains(t, string(raw), "# The release version belongs")

			got, err = derivedProvides(t.Context(), []gwclient.Reference{first, packagedReference{}})
			require.NoError(t, err)
			require.Empty(t, got, "a missing database drops both names")
		})
	}
}
