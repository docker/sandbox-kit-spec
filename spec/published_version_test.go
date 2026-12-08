package spec

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestInferredVersionBecomesExplicitWithoutChangingItsAnnotation(t *testing.T) {
	for _, empty := range []string{
		"",
		"version: null # Keep the version rationale.\n",
		"version: &empty \"\" # Keep the version rationale.\ndescription: *empty\n",
		"<<: &defaults\n  version: \"\" # Keep the version rationale.\n",
	} {
		t.Run(empty, func(t *testing.T) {
			raw := []byte("schemaVersion: \"3\"\nkind: workload\n# Keep the kit rationale.\n" + empty +
				"provides: [shell@1.0.0, deb/bash@5.2.37, com.docker.kit.deb/bash@5.2.37]\n")
			before, err := Decode(raw)
			require.NoError(t, err)
			out, err := WithInferredVersion(raw)
			require.NoError(t, err)
			after, err := Decode(out)
			require.NoError(t, err)
			require.Equal(t, "1.0.0", after.Version)
			require.Equal(t, before.Description, after.Description)
			require.Equal(t, before.Provides, after.Provides)
			require.Equal(t, OCIAnnotations(before), OCIAnnotations(after))
			require.Contains(t, string(out), "# Keep the kit rationale.")
			if empty != "" {
				require.Contains(t, string(out), "# Keep the version rationale.")
			}
			_, err = ValidatePublished(out, after)
			require.NoError(t, err)
			again, err := WithInferredVersion(out)
			require.NoError(t, err)
			require.Equal(t, out, again)
		})
	}
}

func TestInferredVersionLeavesExplicitOrAmbiguousVersionsUntouched(t *testing.T) {
	for _, fields := range []string{
		"version: '2.0.0'\nprovides: [shell@1.0.0, com.docker.kit.deb/bash@5.2.37]\n",
		"provides: [first@1.0.0, second@2.0.0, com.docker.kit.deb/bash@5.2.37]\n",
		"provides: [deb/bash@5.2.37]\n",
		"provides: [deb/bash@5.2.37, com.docker.kit.deb/bash@5.2.37, deb/other@2.0, com.docker.kit.deb/other@2.0]\n",
	} {
		raw := []byte("schemaVersion: \"3\"\nkind: workload\n" + fields)
		out, err := WithInferredVersion(raw)
		require.NoError(t, err)
		require.Equal(t, raw, out)
	}
}

func TestPackageInventoryCannotSupplyAnUnknownKitVersion(t *testing.T) {
	for _, namespace := range []string{DebNamespace, ApkNamespace} {
		for _, packages := range [][]Package{
			{{Name: "bash", Version: "5.2.37"}},
			{{Name: "bash", Version: "5.2.37"}, {Name: "other", Version: "5.2.37"}},
		} {
			d := &Descriptor{SchemaVersion: "3", Kind: KindWorkload}
			for _, db := range PackageDatabases() {
				if db.Namespace == namespace {
					d.Provides = db.DerivedProvides([][]Package{packages})
				}
			}
			raw, err := yaml.Marshal(d)
			require.NoError(t, err)
			require.NotContains(t, OCIAnnotations(d), OCIAnnotationVersion)
			out, err := WithInferredVersion(raw)
			require.ErrorContains(t, err, "kit version stated explicitly in version")
			require.Nil(t, out, "publication must stop instead of adopting a package version")

			d.Version = "1.0.0"
			raw, err = yaml.Marshal(d)
			require.NoError(t, err)
			out, err = WithInferredVersion(raw)
			require.NoError(t, err)
			require.Equal(t, raw, out, "an authored kit version resolves the ambiguity unchanged")
		}
	}
}
