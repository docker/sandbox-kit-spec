package reader_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/docker/sandbox-kit-spec/v3/resolve"
	"github.com/docker/sandbox-kit-spec/v3/spec"
)

// These tests are copied into modules pinned to released readers. Importing the
// checkout here would prove only that the new parser understands its own output.
func TestPublishedCommandsWithReleasedReader(t *testing.T) {
	directory := os.Getenv("KIT_READER_DESCRIPTOR_DIR")
	if directory == "" {
		t.Fatal("KIT_READER_DESCRIPTOR_DIR is required")
	}
	for _, name := range []string{"published.yaml", "published.json"} {
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(directory, name))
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
			for _, provided := range []string{"openssl@3.5.7", "shell@5.2.37", "com.docker.kit.cmd/sh@5.2.37"} {
				if !slices.Contains(d.Provides, provided) {
					t.Fatalf("published provides %v omit %s", d.Provides, provided)
				}
			}
			workload := &resolve.Unit{Reference: "example.com/shell:1", Descriptor: d}
			consumer := &resolve.Unit{Reference: "example.com/tool:1", Descriptor: &spec.Descriptor{
				SchemaVersion: "3", Kind: spec.KindMixin, Requires: []string{"com.docker.kit.cmd/sh >= 5.2", "shell >= 5.2", "openssl >= 3.5"},
			}}
			if _, err := resolve.Resolve([]*resolve.Unit{consumer, workload}); err != nil {
				t.Fatal(err)
			}
			consumer.Descriptor.Requires = []string{"sh >= 5.2"}
			if _, err := resolve.Resolve([]*resolve.Unit{consumer, workload}); err == nil || !strings.Contains(err.Error(), "nothing in the set provides it") {
				t.Fatalf("command must not satisfy the bare semantic name; got %v", err)
			}
		})
	}
}
