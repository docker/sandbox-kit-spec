package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing/fstest"

	"gopkg.in/yaml.v3"

	"github.com/docker/sandbox-kit-spec/v3/spec"
)

// Package ownership and executable metadata use the same boundary as a build
// frontend. The reader receives only the resulting published descriptor.
type imageFiles struct{ fs.FS }

func (f imageFiles) ReadFile(_ context.Context, name string) ([]byte, bool, error) {
	body, err := fs.ReadFile(f.FS, strings.TrimPrefix(name, "/"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	return body, err == nil, err
}

func (f imageFiles) ReadDir(_ context.Context, name string) ([]spec.ImageEntry, bool, error) {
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

func main() {
	if err := publish(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func publish() error {
	if len(os.Args) != 2 {
		return fmt.Errorf("usage: command-reader-producer OUTPUT_DIRECTORY")
	}
	for _, fixture := range []struct {
		name  string
		files fstest.MapFS
	}{
		{"debian", fstest.MapFS{
			"var/lib/dpkg/status":         {Data: []byte("Package: bash\nStatus: install ok installed\nVersion: 5.2.37-2\n")},
			"var/lib/dpkg/info/bash.list": {Data: []byte("/usr/bin/sh\n")},
			"usr/bin/sh":                  {Data: []byte("executable"), Mode: 0o755},
		}},
		{"alpine", fstest.MapFS{
			"lib/apk/db/installed": {Data: []byte("P:busybox\nV:1.37.0-r1\nF:usr/bin\nR:sh\n")},
			"usr/bin/sh":           {Data: []byte("executable"), Mode: 0o755},
		}},
	} {
		if err := publishImage(fixture.name, imageFiles{fixture.files}); err != nil {
			return fmt.Errorf("%s: %w", fixture.name, err)
		}
	}
	inferred := &spec.Descriptor{SchemaVersion: "3", Kind: spec.KindWorkload, Provides: []string{"shell@1.0.0"}}
	for _, db := range spec.PackageDatabases() {
		if db.Namespace == spec.DebNamespace {
			inferred.Provides = append(inferred.Provides, db.DerivedProvides([][]spec.Package{{{Name: "bash", Version: "5.2.37-2"}}})...)
		}
	}
	if err := writeDescriptor("inferred", inferred); err != nil {
		return err
	}
	packageOnly := *inferred
	packageOnly.Provides = inferred.Provides[1:]
	raw, err := yaml.Marshal(&packageOnly)
	if err != nil {
		return err
	}
	if _, err := spec.WithInferredVersion(raw); err == nil || !strings.Contains(err.Error(), "kit version stated explicitly in version") {
		return fmt.Errorf("package-only publication must require an explicit kit version, got %v", err)
	}
	packageOnly.Version = "1.0.0"
	return writeDescriptor("package-only", &packageOnly)
}

func publishImage(name string, files imageFiles) error {
	raw := []byte(`schemaVersion: "3"
kind: workload
provides: [openssl@3.5.7]
providesCommands: true
providesFrom:
  shell: /usr/bin/sh
`)
	d, err := spec.Decode(raw)
	if err != nil {
		return err
	}
	platform := spec.PlatformFiles{Platform: "linux/amd64", Files: files}
	commands, err := spec.DiscoverCommandProvides(context.Background(), []spec.CommandPlatform{{
		PlatformFiles: platform, Path: "/usr/bin", Root: spec.ImageEntry{Dir: true, Mode: fs.ModeDir | 0o755},
	}}, []string{"openssl", "shell"})
	if err != nil {
		return err
	}
	aliases, err := spec.ProvidesFromPaths(context.Background(), d.ProvidesFrom, []spec.PlatformFiles{platform})
	if err != nil {
		return err
	}
	raw, err = spec.WithoutProvidesCommands(raw)
	if err != nil {
		return err
	}
	raw, err = spec.WithoutProvidesFrom(raw)
	if err != nil {
		return err
	}
	d, err = spec.Decode(raw)
	if err != nil {
		return err
	}
	d.Provides = append(d.Provides, aliases...)
	d.Provides = append(d.Provides, commands.Provides...)
	for _, db := range spec.PackageDatabases() {
		body, present, err := files.ReadFile(context.Background(), db.Path)
		if err != nil {
			return err
		}
		if !present {
			continue
		}
		packages, err := db.Read(bytes.NewReader(body))
		if err != nil {
			return err
		}
		d.Provides = append(d.Provides, db.DerivedProvides([][]spec.Package{packages})...)
	}
	return writeDescriptor(name, d)
}

func writeDescriptor(name string, d *spec.Descriptor) error {
	yamlBody, err := yaml.Marshal(d)
	if err != nil {
		return err
	}
	yamlBody, err = spec.WithInferredVersion(yamlBody)
	if err != nil {
		return err
	}
	d, err = spec.Decode(yamlBody)
	if err != nil {
		return err
	}
	jsonBody, err := json.Marshal(d)
	if err != nil {
		return err
	}
	for suffix, body := range map[string][]byte{"yaml": yamlBody, "json": jsonBody} {
		if err := os.WriteFile(filepath.Join(os.Args[1], name+"."+suffix), body, 0o600); err != nil {
			return err
		}
	}
	return nil
}
