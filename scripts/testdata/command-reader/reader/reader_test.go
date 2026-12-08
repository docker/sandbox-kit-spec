package reader_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/docker/sandbox-kit-spec/v3/resolve"
	"github.com/docker/sandbox-kit-spec/v3/spec"
	tckkit "github.com/docker/sandbox-kit-spec/v3/tck/kit"
	"github.com/docker/sandbox-kit-spec/v3/tck/report"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// These tests are copied into modules pinned to released readers. Importing the
// checkout here would prove only that the new parser understands its own output.
func TestPublishedRelationsWithReleasedReader(t *testing.T) {
	directory := os.Getenv("KIT_READER_DESCRIPTOR_DIR")
	if directory == "" {
		t.Fatal("KIT_READER_DESCRIPTOR_DIR is required")
	}
	for _, fixture := range []struct {
		name       string
		legacy     string
		namespaced string
		version    string
	}{
		{"debian", "deb/bash", "com.docker.kit.deb/bash", "5.2.37"},
		{"alpine", "apk/busybox", "com.docker.kit.apk/busybox", "1.37.0"},
	} {
		for _, suffix := range []string{"yaml", "json"} {
			t.Run(fixture.name+"."+suffix, func(t *testing.T) {
				raw, err := os.ReadFile(filepath.Join(directory, fixture.name+"."+suffix))
				if err != nil {
					t.Fatal(err)
				}
				for _, instruction := range []string{"providesCommands", "providesFrom"} {
					if bytes.Contains(raw, []byte(instruction)) {
						t.Fatalf("published descriptor retains build-only %s", instruction)
					}
				}
				d, err := spec.Decode(raw)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := spec.ValidatePublished(raw, d); err != nil {
					t.Fatal(err)
				}
				for _, provided := range []string{
					"openssl@3.5.7",
					"shell@" + fixture.version,
					"com.docker.kit.cmd/sh@" + fixture.version,
					fixture.legacy + "@" + fixture.version,
					fixture.namespaced + "@" + fixture.version,
				} {
					if !slices.Contains(d.Provides, provided) {
						t.Fatalf("published provides %v omit %s", d.Provides, provided)
					}
				}
				requirements := []string{
					"com.docker.kit.cmd/sh = " + fixture.version,
					"shell = " + fixture.version,
					"openssl >= 3.5",
					fixture.legacy + " = " + fixture.version,
					fixture.namespaced + " = " + fixture.version,
				}
				if err := resolveRequirements(d, requirements); err != nil {
					t.Fatal(err)
				}
				if err := resolveRequirements(d, []string{"sh >= 1"}); err == nil || !strings.Contains(err.Error(), "nothing in the set provides it") {
					t.Fatalf("command must not satisfy the bare semantic name; got %v", err)
				}
				for _, name := range []string{fixture.legacy, fixture.namespaced} {
					if err := resolveRequirements(d, []string{name + " >= 99999"}); err == nil || !strings.Contains(err.Error(), "set only offers") {
						t.Fatalf("%s must reject a version above its package version; got %v", name, err)
					}
					// Each spelling must be present on the wire. An older reader
					// cannot infer a missing package alias from its counterpart.
					without := *d
					without.Provides = slices.DeleteFunc(slices.Clone(d.Provides), func(entry string) bool {
						return entry == name+"@"+fixture.version
					})
					if err := resolveRequirements(&without, []string{name + " = " + fixture.version}); err == nil || !strings.Contains(err.Error(), "nothing in the set provides it") {
						t.Fatalf("missing %s must not match the retained spelling; got %v", name, err)
					}
					remaining := slices.DeleteFunc(slices.Clone(requirements), func(requirement string) bool {
						return requirement == name+" = "+fixture.version
					})
					if err := resolveRequirements(&without, remaining); err != nil {
						t.Fatalf("removing %s must preserve requirements on the retained spelling: %v", name, err)
					}
				}
			})
		}
	}
}

func resolveRequirements(d *spec.Descriptor, requirements []string) error {
	workload := &resolve.Unit{Reference: "example.com/shell:1", Descriptor: d}
	consumer := &resolve.Unit{Reference: "example.com/tool:1", Descriptor: &spec.Descriptor{
		SchemaVersion: "3", Kind: spec.KindMixin, Requires: requirements,
	}}
	_, err := resolve.Resolve([]*resolve.Unit{consumer, workload})
	return err
}

// Older TCKs project OCI annotations from authored provides, and do not yet
// classify reverse-DNS package entries as inventory. The explicit version
// keeps that projection equal to the current publisher's inferred version.
func TestPublishedInferredVersionMetadataWithReleasedReader(t *testing.T) {
	directory := os.Getenv("KIT_READER_DESCRIPTOR_DIR")
	if directory == "" {
		t.Fatal("KIT_READER_DESCRIPTOR_DIR is required")
	}
	for _, suffix := range []string{"yaml", "json"} {
		t.Run(suffix, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(directory, "inferred."+suffix))
			if err != nil {
				t.Fatal(err)
			}
			d, err := spec.Decode(raw)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := spec.ValidatePublished(raw, d); err != nil {
				t.Fatal(err)
			}
			if d.Version != "1.0.0" {
				t.Fatalf("published inferred version = %q, want 1.0.0", d.Version)
			}
			if failures := metadataFailures(t, raw, "1.0.0"); len(failures) != 0 {
				t.Fatalf("released TCK rejects published OCI metadata: %v", failures)
			}
			// This is the regression, with only the materialized version
			// removed. Checking this fails proves the fixture needs it.
			d.Version = ""
			without, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			if failures := metadataFailures(t, without, "1.0.0"); len(failures) == 0 {
				t.Fatal("released TCK must reject the same inferred OCI version without an explicit descriptor version")
			}
		})
	}
}

func TestPublishedPackageOnlyMetadataNeedsAnExplicitKitVersion(t *testing.T) {
	directory := os.Getenv("KIT_READER_DESCRIPTOR_DIR")
	if directory == "" {
		t.Fatal("KIT_READER_DESCRIPTOR_DIR is required")
	}
	for _, suffix := range []string{"yaml", "json"} {
		t.Run(suffix, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(directory, "package-only."+suffix))
			if err != nil {
				t.Fatal(err)
			}
			d, err := spec.Decode(raw)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := spec.ValidatePublished(raw, d); err != nil {
				t.Fatal(err)
			}
			if failures := metadataFailures(t, raw, "1.0.0"); len(failures) != 0 {
				t.Fatalf("released TCK rejects explicit package-only kit version: %v", failures)
			}
			// With no authored tool version, the new projection is absent.
			// Older readers instead adopt the dotted package's version, so
			// merely omitting the annotation cannot preserve compatibility.
			d.Version = ""
			without, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			if failures := metadataFailures(t, without, ""); len(failures) == 0 {
				t.Fatal("released TCK must reject a package-only kit whose version and OCI annotation are both absent")
			}
		})
	}
}

// Only the OCI projection is judged here. Filesystem and layer checks belong
// to the actual artifact suite rather than this in-memory metadata fixture.
func metadataFailures(t *testing.T, raw []byte, version string) []report.Finding {
	t.Helper()
	annotations := map[string]string{spec.AnnotationDescriptor: string(raw)}
	if version != "" {
		annotations[spec.OCIAnnotationVersion] = version
	}
	rep, err := tckkit.Run(t.Context(), metadataArtifact{annotations: annotations})
	if err != nil {
		t.Fatal(err)
	}
	var failures []report.Finding
	for _, finding := range rep.Findings {
		if finding.Check == "oci-annotations" && finding.Severity == report.Fail {
			failures = append(failures, finding)
		}
	}
	return failures
}

type metadataArtifact struct{ annotations map[string]string }

func (a metadataArtifact) Annotations() map[string]string { return a.annotations }
func (metadataArtifact) Config(context.Context) (*ocispec.Image, error) {
	return &ocispec.Image{}, nil
}
func (metadataArtifact) Layers(context.Context) ([]ocispec.Descriptor, bool, error) {
	return nil, false, nil
}
func (metadataArtifact) ReadFile(context.Context, string) ([]byte, bool, error) {
	return nil, false, nil
}
func (metadataArtifact) StagedStems(context.Context) ([]string, error) { return nil, nil }
func (metadataArtifact) IndexAnnotations() (map[string]string, bool)   { return nil, false }
