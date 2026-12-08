package spec

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// WithInferredVersion states the version OCIAnnotations infers in the
// descriptor's existing version field. Explicit versions are returned
// unchanged. With no single inferred version, the document is also unchanged
// unless released readers would infer a version from namespaced package
// inventory alone. That case requires an explicit kit version rather than
// choosing a package's version. Publishers use this for vocabulary that
// older readers count as authored provides. The YAML rewrite preserves
// comments and aliases in the staged descriptor.
func WithInferredVersion(raw []byte) ([]byte, error) {
	d, err := Decode(raw)
	if err != nil {
		return nil, err
	}
	version := OCIAnnotations(d)[OCIAnnotationVersion]
	if d.Version != "" {
		return raw, nil
	}
	if version == "" {
		if legacy := releasedReaderVersion(d); legacy != "" {
			return nil, fmt.Errorf("namespaced package provides need a kit version stated explicitly in version; the kit has no inferred version, while released readers infer %s from package inventory", legacy)
		}
		return raw, nil
	}

	// An empty version can still carry an anchor used elsewhere. Reuse
	// the field remover's alias detachment before replacing it, so the
	// inferred kit version does not silently change another field.
	without, err := withoutRootField(raw, "version")
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(without, &doc); err != nil {
		return nil, fmt.Errorf("reparse descriptor to state inferred version: %w", err)
	}
	root := documentRoot(&doc)
	if root == nil {
		return nil, fmt.Errorf("descriptor is not a mapping")
	}
	root.Content = append(root.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "version"},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: version})
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, fmt.Errorf("encode descriptor with inferred version: %w", err)
	}
	return out, nil
}

// releasedReaderVersion freezes the m.13 and m.14 projection. Their parsers
// exclude only legacy package namespaces, so a single dotted inventory
// version can become OCI metadata even when the kit declares no version.
// This must not use IsDerivedProvide, whose new spellings are the reason the
// current projection and those released readers can disagree.
func releasedReaderVersion(d *Descriptor) string {
	version := ""
	for _, entry := range d.Provides {
		p, err := ParseProvide(entry)
		if err != nil || p.Version == "" {
			continue
		}
		namespace, _, _ := strings.Cut(p.Name, "/")
		if namespace == DebNamespace || namespace == ApkNamespace {
			continue
		}
		if version != "" && version != p.Version {
			return ""
		}
		version = p.Version
	}
	return version
}
