package spec

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

const providesCommandsField = "providesCommands"

func validateProvidesCommands(d *Descriptor) error {
	if d.ProvidesCommands == nil {
		return nil
	}
	return validateProvidesCommandsKind(d)
}

func validateProvidesCommandsKind(d *Descriptor) error {
	if len(d.Kits) > 0 {
		return fieldErrorf(providesCommandsField, "providesCommands reads the filesystem this kit builds; a set builds none")
	}
	if d.Kind != KindWorkload {
		return fieldErrorf(providesCommandsField, "providesCommands is for kind: workload only; a mixin's layers are a delta rather than a complete filesystem")
	}
	return nil
}

// Null has the same decoded pointer as omission. Raw validation retains
// the kind restriction even when there is no boolean value to inspect.
func validateRawProvidesCommands(raw []byte, d *Descriptor) error {
	if d.ProvidesCommands != nil || !carriesProvidesCommands(raw) {
		return nil
	}
	if err := validateProvidesCommandsKind(d); err != nil {
		return err
	}
	return fieldErrorf(providesCommandsField, "providesCommands must be a boolean; omit the field or use false to disable discovery")
}

func carriesProvidesCommands(raw []byte) bool {
	var doc yaml.Node
	if yaml.Unmarshal(raw, &doc) != nil {
		return false
	}
	return newFieldRemoval(providesCommandsField).carries(documentRoot(&doc))
}

// WithoutProvidesCommands removes the authored command-discovery switch
// while retaining comments, YAML merges, and surviving aliases. Like
// WithoutProvidesFrom, it leaves an unchanged descriptor byte for byte.
func WithoutProvidesCommands(raw []byte) ([]byte, error) {
	out, err := withoutRootField(raw, providesCommandsField)
	if err != nil {
		return nil, fmt.Errorf("remove command discovery instruction: %w", err)
	}
	return out, nil
}
