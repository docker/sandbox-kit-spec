package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	ocispecs "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/require"

	"github.com/docker/sandbox-kit-spec/v3/resolve"
	"github.com/docker/sandbox-kit-spec/v3/spec"
)

func resolved(reference, kind string, config ocispecs.ImageConfig) resolvedKit {
	return resolvedKit{
		reference:  reference,
		descriptor: &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: kind},
		config:     ocispecs.Image{Config: config},
		stem:       reference,
	}
}

// A workload among a set's kits anchors the merged contract, and a
// mixin's own contract fields are ignored — they exist for a standalone
// docker run of it, the assembler's rule at create time too.
func TestMergedImageConfigWorkloadAnchorsTheContract(t *testing.T) {
	workload := resolved("shell", spec.KindWorkload, ocispecs.ImageConfig{
		Entrypoint: []string{"/bin/bash"},
		Cmd:        []string{"-l"},
		User:       "agent",
		WorkingDir: "/home/agent",
		Env:        []string{"PATH=/usr/bin", "BASE=1"},
	})
	mixin := resolved("gh", spec.KindMixin, ocispecs.ImageConfig{
		Entrypoint: []string{"gh"},
		Cmd:        []string{"--help"},
		User:       "root",
		Env:        []string{"PATH=/opt/gh/bin", "GH=1"},
	})

	config := mergedConfig(t, []resolvedKit{workload, mixin}, spec.KindWorkload)
	require.Equal(t, []string{"/bin/bash"}, config.Config.Entrypoint)
	require.Equal(t, []string{"-l"}, config.Config.Cmd)
	require.Equal(t, "agent", config.Config.User)
	require.Equal(t, "/home/agent", config.Config.WorkingDir)
	require.Contains(t, config.Config.Env, "PATH=/usr/bin:/opt/gh/bin",
		"PATH appends the mixin's elements instead of substituting them")
	require.Contains(t, config.Config.Env, "GH=1")
	require.Contains(t, config.Config.Env, "BASE=1")
}

// Nothing anchors a workload-free set, so a contract field survives only
// when exactly one kit states it: that keeps a standalone docker run of
// the merged overlay behaving as its one author wrote, and leaves the
// merged kit with neither rather than with whichever kit sorted last.
func TestMergedImageConfigMixinOnlyContract(t *testing.T) {
	stated := resolved("one", spec.KindMixin, ocispecs.ImageConfig{
		Entrypoint: []string{"/bin/echo"},
		Cmd:        []string{"one"},
		WorkingDir: "/opt",
	})
	silent := resolved("two", spec.KindMixin, ocispecs.ImageConfig{
		Env: []string{"TWO=1"},
	})

	config := mergedConfig(t, []resolvedKit{stated, silent}, spec.KindMixin)
	require.Equal(t, []string{"/bin/echo"}, config.Config.Entrypoint)
	require.Equal(t, []string{"one"}, config.Config.Cmd)
	require.Equal(t, "/opt", config.Config.WorkingDir)
	require.Contains(t, config.Config.Env, "TWO=1")

	// Two authors disagree, so the merged overlay states neither.
	other := resolved("three", spec.KindMixin, ocispecs.ImageConfig{
		Entrypoint: []string{"/bin/cat"},
	})
	config = mergedConfig(t, []resolvedKit{stated, other}, spec.KindMixin)
	require.Empty(t, config.Config.Entrypoint)
	require.Empty(t, config.Config.Cmd)
}

// Two kits setting one variable to different values is the config
// analogue of a file collision: composition order would pick a winner
// silently.
func TestMergedImageConfigRejectsEnvConflicts(t *testing.T) {
	a := resolved("a", spec.KindWorkload, ocispecs.ImageConfig{Env: []string{"MODE=fast"}})
	b := resolved("b", spec.KindMixin, ocispecs.ImageConfig{Env: []string{"MODE=slow"}})

	_, err := mergedImageConfig([]resolvedKit{a, b}, &spec.Descriptor{Kind: spec.KindWorkload}, nil)
	require.ErrorContains(t, err, "env conflict on MODE")
}

func mergedConfig(t *testing.T, kits []resolvedKit, kind string) ocispecs.Image {
	t.Helper()
	raw, err := mergedImageConfig(kits, &spec.Descriptor{Kind: kind}, nil)
	require.NoError(t, err)
	var out ocispecs.Image
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

// A set and the kits it lists stage their sources under the same root by
// filename stem, so a collision would leave the merged filesystem
// describing one kit with another's declarations.
func TestStemCollisions(t *testing.T) {
	gh := resolved("reg.io/gh:1", spec.KindMixin, ocispecs.ImageConfig{})
	gh.stem = "gh"
	shell := resolved("reg.io/shell:1", spec.KindWorkload, ocispecs.ImageConfig{})
	shell.stem = "shell"

	require.NoError(t, checkStemCollision("team", []resolvedKit{gh, shell}))
	require.ErrorContains(t, checkStemCollision("gh", []resolvedKit{gh, shell}),
		"which is where this set would stage its own")

	clash := resolved("reg.io/other-gh:1", spec.KindMixin, ocispecs.ImageConfig{})
	clash.stem = "gh"
	require.ErrorContains(t, checkKitCollisions([]resolvedKit{gh, clash}),
		"both stage their sources at")
}

// A kit's descriptor describes the kit, not one of its platforms: the
// annotation is written once for every platform manifest, so two
// platforms' merges disagreeing has to stop the build.
func TestSameDeclarations(t *testing.T) {
	a := &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindWorkload, Provides: []string{"a@1.0.0"}}
	b := &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindWorkload, Provides: []string{"a@1.0.0"}}
	require.NoError(t, sameDeclarations(a, b))

	b.Provides = []string{"a@2.0.0"}
	require.Error(t, sameDeclarations(a, b))
}

func TestSetIntersectsDerivedProvidesBeforeResolution(t *testing.T) {
	amd64 := &spec.Descriptor{
		SchemaVersion: spec.SchemaVersion, Kind: spec.KindWorkload,
		Provides: []string{"claude@2.1.296", "deb/bash@5.2.37", "deb/gcc-x86-64-linux-gnu@14.2.0", "deb/libquadmath0@14.2.0", "deb/moved@1.0", "apk/zlib@1.3.1"},
	}
	arm64 := &spec.Descriptor{
		SchemaVersion: spec.SchemaVersion, Kind: spec.KindWorkload,
		Provides: []string{"apk/zlib@1.3.1", "deb/gcc-aarch64-linux-gnu@14.2.0", "deb/moved@2.0", "claude@2.1.296", "deb/bash@5.2.37"},
	}
	kits := [][]resolvedKit{
		{{reference: "claude", descriptor: amd64}},
		{{reference: "claude", descriptor: arm64}},
	}
	intersectDerivedProvides(kits)
	for _, platform := range kits {
		require.Equal(t, []string{"claude@2.1.296", "apk/zlib@1.3.1", "deb/bash@5.2.37"}, platform[0].descriptor.Provides)
	}
	require.NoError(t, sameDeclarations(kits[0][0].descriptor, kits[1][0].descriptor))
	require.Contains(t, amd64.Provides, "deb/libquadmath0@14.2.0", "the published source descriptor stays intact")
	require.Contains(t, arm64.Provides, "deb/gcc-aarch64-linux-gnu@14.2.0")

	// Dropping after the merge would let these requirements disappear as
	// satisfied on one platform, leaving a set that promises too little.
	for _, platform := range kits {
		consumer := resolved("consumer", spec.KindMixin, ocispecs.ImageConfig{})
		consumer.descriptor.Requires = []string{"deb/libquadmath0 >= 14.0"}
		_, err := orderKits(append(platform, consumer), &spec.Descriptor{})
		require.Error(t, err, "an architecture-only package cannot satisfy a set member")
		consumer.descriptor.Requires = []string{"deb/bash >= 5.0"}
		_, err = orderKits(append(platform, consumer), &spec.Descriptor{})
		require.NoError(t, err, "common packages still satisfy dependencies")
	}
}

func TestSetDerivedIntersectionUsesEveryPlatformAndEachKit(t *testing.T) {
	var kits [][]resolvedKit
	for range 3 {
		kits = append(kits, []resolvedKit{
			{descriptor: &spec.Descriptor{Provides: []string{"deb/common@1.0", "deb/partial@1.0"}}},
			{descriptor: &spec.Descriptor{Provides: []string{"apk/other@1.0"}}},
		})
	}
	kits[2][0].descriptor.Provides = []string{"deb/common@1.0"}
	// A different kit providing the missing entry does not establish
	// agreement for the kit whose inventory is being intersected.
	kits[2][1].descriptor.Provides = append(kits[2][1].descriptor.Provides, "deb/partial@1.0")
	intersectDerivedProvides(kits)
	for _, platform := range kits {
		require.Equal(t, []string{"deb/common@1.0"}, platform[0].descriptor.Provides)
		require.Equal(t, []string{"apk/other@1.0"}, platform[1].descriptor.Provides)
	}
}

func TestSetDerivedIntersectionNormalizesWhitespace(t *testing.T) {
	for _, whitespace := range []string{"leading", "trailing", "both"} {
		t.Run(whitespace, func(t *testing.T) {
			decorate := func(entry string) string {
				switch whitespace {
				case "leading":
					return " \t" + entry
				case "trailing":
					return entry + " \t"
				default:
					return " \t" + entry + " \t"
				}
			}
			a := &spec.Descriptor{Kind: spec.KindWorkload, Provides: []string{"claude@1.0", "deb/common@1.0", "apk/common@2.0"}}
			b := &spec.Descriptor{Kind: spec.KindWorkload, Provides: []string{"claude@1.0", decorate("deb/common@1.0"), decorate("apk/common@2.0"), decorate("deb/only-here@1.0")}}
			kits := [][]resolvedKit{{{reference: "claude", descriptor: a}}, {{reference: "claude", descriptor: b}}}
			intersectDerivedProvides(kits)
			for _, platform := range kits {
				require.Equal(t, []string{"claude@1.0", "apk/common@2.0", "deb/common@1.0"}, platform[0].descriptor.Provides)
				consumer := resolved("consumer", spec.KindMixin, ocispecs.ImageConfig{})
				consumer.descriptor.Requires = []string{"deb/common >= 1.0", "apk/common >= 2.0"}
				_, err := orderKits(append(platform, consumer), &spec.Descriptor{})
				require.NoError(t, err, "whitespace-equivalent packages satisfy dependencies on every platform")
			}
			require.NoError(t, sameDeclarations(kits[0][0].descriptor, kits[1][0].descriptor))
		})
	}
}

func TestSetDerivedIntersectionPreservesOtherDifferences(t *testing.T) {
	a := &spec.Descriptor{Provides: []string{"claude@1.0", "deb/bash@5.2"}, Licenses: []string{"MIT"}}
	b := &spec.Descriptor{Provides: []string{"claude@2.0"}, Licenses: []string{"Apache-2.0"}}
	kits := [][]resolvedKit{{{descriptor: a}}, {{descriptor: b}}}
	intersectDerivedProvides(kits)
	require.Equal(t, []string{"claude@1.0"}, kits[0][0].descriptor.Provides)
	require.Equal(t, []string{"claude@2.0"}, kits[1][0].descriptor.Provides)
	require.Error(t, sameDeclarations(kits[0][0].descriptor, kits[1][0].descriptor))
	// Even when authored provides agree, other declarations cannot vary.
	kits[1][0].descriptor.Provides = []string{"claude@1.0"}
	require.Error(t, sameDeclarations(kits[0][0].descriptor, kits[1][0].descriptor))
}

func TestSetSinglePlatformRetainsDerivedProvides(t *testing.T) {
	d := &spec.Descriptor{Provides: []string{"deb/only-here@1.0", "claude@1.0"}}
	kits := [][]resolvedKit{{{descriptor: d}}}
	intersectDerivedProvides(kits)
	require.Same(t, d, kits[0][0].descriptor)
	require.Equal(t, []string{"deb/only-here@1.0", "claude@1.0"}, d.Provides)
	intersectDerivedProvides(nil)
}

func TestSetIntersectsPreferredAndCompatibilityPackageNames(t *testing.T) {
	for _, namespace := range []string{"deb", "apk"} {
		t.Run(namespace, func(t *testing.T) {
			preferred := "com.docker.kit." + namespace
			pair := func(name, version string) []string {
				return []string{namespace + "/" + name + "@" + version, preferred + "/" + name + "@" + version}
			}
			first := &spec.Descriptor{Kind: spec.KindWorkload, Provides: []string{"shell@1.0", "com.docker.kit.cmd/sh@5.2"}}
			first.Provides = append(first.Provides, pair("common", "5.2")...)
			first.Provides = append(first.Provides, pair("moved", "1.0")...)
			first.Provides = append(first.Provides, pair("only-here", "1.0")...)
			second := &spec.Descriptor{Kind: spec.KindWorkload, Provides: []string{"shell@1.0", "com.docker.kit.cmd/sh@5.2"}}
			second.Provides = append(second.Provides, pair("common", "5.2")...)
			second.Provides = append(second.Provides, pair("moved", "2.0")...)
			kits := [][]resolvedKit{{{reference: "shell", descriptor: first}}, {{reference: "shell", descriptor: second}}}
			intersectDerivedProvides(kits)
			for _, platform := range kits {
				require.ElementsMatch(t, append([]string{"shell@1.0", "com.docker.kit.cmd/sh@5.2"}, pair("common", "5.2")...), platform[0].descriptor.Provides)
				consumer := resolved("consumer", spec.KindMixin, ocispecs.ImageConfig{})
				consumer.descriptor.Requires = []string{namespace + "/common >= 5.0", preferred + "/common >= 5.0"}
				_, err := orderKits(append(platform, consumer), &spec.Descriptor{})
				require.NoError(t, err, "both spellings of a common package can satisfy dependencies")
				for _, missing := range []string{namespace + "/only-here", preferred + "/only-here", namespace + "/moved", preferred + "/moved"} {
					consumer.descriptor.Requires = []string{missing + " >= 1.0"}
					_, err := orderKits(append(platform, consumer), &spec.Descriptor{})
					require.Error(t, err, "neither spelling may satisfy a dependency omitted by the intersection")
				}
			}
			require.NoError(t, sameDeclarations(kits[0][0].descriptor, kits[1][0].descriptor))
			require.Contains(t, first.Provides, preferred+"/only-here@1.0", "published source descriptors stay intact")

			// Independently published native images may straddle the
			// namespace migration. Carry only the names they both offer.
			legacyOnly := *second
			legacyOnly.Provides = nil
			for _, entry := range second.Provides {
				if !strings.HasPrefix(entry, preferred+"/") {
					legacyOnly.Provides = append(legacyOnly.Provides, entry)
				}
			}
			kits = [][]resolvedKit{{{reference: "shell", descriptor: first}}, {{reference: "shell", descriptor: &legacyOnly}}}
			intersectDerivedProvides(kits)
			for _, platform := range kits {
				require.Contains(t, platform[0].descriptor.Provides, namespace+"/common@5.2")
				require.NotContains(t, platform[0].descriptor.Provides, preferred+"/common@5.2")
				consumer := resolved("consumer", spec.KindMixin, ocispecs.ImageConfig{})
				consumer.descriptor.Requires = []string{namespace + "/common >= 5.0"}
				_, err := orderKits(append(platform, consumer), &spec.Descriptor{})
				require.NoError(t, err, "legacy consumers still resolve across publisher generations")
				consumer.descriptor.Requires = []string{preferred + "/common >= 5.0"}
				_, err = orderKits(append(platform, consumer), &spec.Descriptor{})
				require.Error(t, err, "new requirements cannot match a historical platform's missing name")
			}
			require.NoError(t, sameDeclarations(kits[0][0].descriptor, kits[1][0].descriptor))
		})
	}
}

// The merged descriptor stages as YAML like any other kit's sources, and
// carries only the fields the merge actually set.
func TestMarshalDescriptorYAML(t *testing.T) {
	raw, err := marshalDescriptorYAML(&spec.Descriptor{
		SchemaVersion: spec.SchemaVersion,
		Kind:          spec.KindWorkload,
		Provides:      []string{"team@1.0.0"},
		Kits:          []spec.Kit{{Ref: "reg.io/base:1", Digest: "sha256:" + testDigestHex}},
	})
	require.NoError(t, err)
	require.NotContains(t, string(raw), "displayName",
		"an unset field stages as nothing, not as an empty value")

	d, err := spec.Decode(raw)
	require.NoError(t, err)
	require.Equal(t, spec.KindWorkload, d.Kind)
	require.Equal(t, "reg.io/base:1", d.Kits[0].Ref)
}

const testDigestHex = "1111111111111111111111111111111111111111111111111111111111111111"

// Stating the derived kind beside kits: is legal and says the same
// thing explicitly — but only when it is true, or the descriptor names
// a role its content does not play.
func TestCheckAuthoredKind(t *testing.T) {
	require.NoError(t, checkAuthoredKind(spec.KindSet, spec.KindWorkload),
		"kind: set asks for the kind to be derived, so it claims nothing")
	require.NoError(t, checkAuthoredKind(spec.KindSet, spec.KindMixin))
	require.NoError(t, checkAuthoredKind(spec.KindWorkload, spec.KindWorkload))
	require.NoError(t, checkAuthoredKind(spec.KindMixin, spec.KindMixin))

	require.ErrorContains(t, checkAuthoredKind(spec.KindWorkload, spec.KindMixin),
		"make it a mixin")
	require.ErrorContains(t, checkAuthoredKind(spec.KindMixin, spec.KindWorkload),
		"make it a workload")
}

// A version-shaped tag is what the resolver judges a kit by, so it has
// to be what the merge records too: a kit consumed as base:2.0.0 whose
// descriptor still says 1.0.0 satisfies an internal `base >= 2.0.0`
// during ordering, and a merge reading the descriptor alone would emit
// base@1.0.0 and keep the requirement the set already answered.
func TestListedKitTakesItsVersionFromTheReference(t *testing.T) {
	stale := &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindWorkload, Version: "1.0.0"}

	require.Equal(t, "2.0.0", resolve.EffectiveProvideVersion("reg.io/base:2.0.0", stale))
	require.Equal(t, "1.0.0", resolve.EffectiveProvideVersion("reg.io/base:dev", stale),
		"a tag that is not version-shaped leaves the descriptor as the only home")
}

// A set lists kits; a companion Dockerfile beside it is found by naming
// convention rather than declared, so only the frontend can catch it.
// Left alone it would be staged as the kit's recipe and never built.
func TestSetRejectsAConventionalCompanion(t *testing.T) {
	d := &spec.Descriptor{
		SchemaVersion: spec.SchemaVersion,
		Kind:          spec.KindSet,
		Kits:          []spec.Kit{{Ref: "reg.io/base:1.0.0"}},
	}
	// The grammar catches the declared forms; this is the pair it
	// cannot see, so the frontend's own guard is what refuses it.
	_, err := spec.Validate(d)
	require.NoError(t, err, "a companion file is invisible to the grammar")

	d.Dockerfile = "team.dockerfile"
	_, err = spec.Validate(d)
	require.ErrorContains(t, err, "a set's content is the kits it lists",
		"the declared form is the grammar's to refuse")
}

// A set of mixins derives to a mixin, which is a shape no member
// authored and no consumer would otherwise refuse.
func TestASetMayNotDeriveToAnUnpublishableDescriptor(t *testing.T) {
	derived := &spec.Descriptor{
		SchemaVersion: spec.SchemaVersion,
		Kind:          spec.KindMixin,
		DisplayName:   "Derived",
		Version:       "1.0.0",
		Provides:      []string{"demo@1.0.0"},
		Capabilities:  []spec.Capability{{Type: spec.CapabilitySbx}},
	}
	_, err := publishedSetDescriptor(derived)
	require.ErrorContains(t, err, "not publishable")
	require.ErrorContains(t, err, "workload-only")

	derived.Kind = spec.KindWorkload
	_, err = publishedSetDescriptor(derived)
	require.NoError(t, err)
}

// The resolver is handed the listed kits; the set's own declarations
// join afterwards as one more contribution. A relation the set states
// about something it contains would therefore go unjudged and flatten
// into a self-relation nothing can ever satisfy.
func TestCheckSetRelations(t *testing.T) {
	kits := []spec.Contribution{
		{Reference: "reg.io/shell:1.0.0", Descriptor: &spec.Descriptor{
			SchemaVersion: spec.SchemaVersion, Kind: spec.KindWorkload,
			Version: "1.0.0", Provides: []string{"shell"},
		}},
		{Reference: "reg.io/gh:2.72.0", Descriptor: &spec.Descriptor{
			SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin,
			Provides: []string{"gh@2.72.0"},
		}},
	}
	set := func(mutate func(*spec.Descriptor)) *spec.Descriptor {
		d := &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin}
		mutate(d)
		return d
	}

	// An ask of the composition the merged kit lands in survives: it is
	// the only kind that can still be met.
	require.NoError(t, checkSetRelations(set(func(d *spec.Descriptor) {
		d.Requires = []string{"node >= 20.0.0"}
	}), kits))
	require.NoError(t, checkSetRelations(set(func(d *spec.Descriptor) {
		d.Requires = []string{"shell >= 1.0.0"}
	}), kits), "a constraint its own kits meet is merely redundant")

	require.ErrorContains(t, checkSetRelations(set(func(d *spec.Descriptor) {
		d.Requires = []string{"shell >= 2.0.0"}
	}), kits), "could never resolve")
	require.ErrorContains(t, checkSetRelations(set(func(d *spec.Descriptor) {
		d.Integrates = []string{"gh >= 3.0.0"}
	}), kits), "could never resolve")
	require.ErrorContains(t, checkSetRelations(set(func(d *spec.Descriptor) {
		d.Conflicts = []string{"gh"}
	}), kits), "would exclude itself")
	require.ErrorContains(t, checkSetRelations(set(func(d *spec.Descriptor) {
		d.Provides = []string{"shell@9.0.0"}
	}), kits), "one name has one owner")
}

// Flattening erases a relation in either direction, so both are
// checked: a listed kit that conflicts with — or cannot integrate
// against — what the set itself provides would publish a kit whose
// incompatibility names itself, which every consumer skips.
func TestCheckSetRelationsJudgesTheReverseDirection(t *testing.T) {
	kit := func(mutate func(*spec.Descriptor)) []spec.Contribution {
		d := &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin, Version: "1.0.0"}
		mutate(d)
		return []spec.Contribution{{Reference: "reg.io/tool:1.0.0", Descriptor: d}}
	}
	set := &spec.Descriptor{
		SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin,
		Version: "1.0.0", Provides: []string{"team@1.0.0"},
	}

	require.NoError(t, checkSetRelations(set, kit(func(d *spec.Descriptor) {
		d.Requires = []string{"node >= 20.0.0"}
	})), "a name neither side provides is somebody else's to answer")
	require.NoError(t, checkSetRelations(set, kit(func(d *spec.Descriptor) {
		d.Integrates = []string{"team >= 1.0.0"}
	})), "a constraint the set meets is merely redundant")

	require.ErrorContains(t, checkSetRelations(set, kit(func(d *spec.Descriptor) {
		d.Conflicts = []string{"team"}
	})), "would exclude itself")
	require.ErrorContains(t, checkSetRelations(set, kit(func(d *spec.Descriptor) {
		d.Integrates = []string{"team >= 2.0.0"}
	})), "could never resolve")
}

// A set requirement only the set itself provides is unresolvable by
// construction, since every consumer skips self-provides. The merge
// carries it through honestly; this is what makes it fixable.
func TestCheckSetRelationsRefusesASelfRequirement(t *testing.T) {
	kits := []spec.Contribution{{Reference: "reg.io/shell:1.0.0", Descriptor: &spec.Descriptor{
		SchemaVersion: spec.SchemaVersion, Kind: spec.KindWorkload,
		Version: "1.0.0", Provides: []string{"shell@1.0.0"},
	}}}

	require.ErrorContains(t, checkSetRelations(&spec.Descriptor{
		SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin, Version: "1.0.0",
		Provides: []string{"team@1.0.0"},
		Requires: []string{"team >= 1.0.0"},
	}, kits), "the only thing providing")

	// A requirement something else answers is fine, and so is one
	// nobody in the set answers — that lands on the host composition.
	require.NoError(t, checkSetRelations(&spec.Descriptor{
		SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin, Version: "1.0.0",
		Provides: []string{"team@1.0.0"},
		Requires: []string{"shell >= 1.0.0", "node >= 20.0.0"},
	}, kits))
}

// The merged config takes user and working directory from the sole
// contract too, so a kit stating only one of those states a contract:
// reading it as none would overwrite it with nothing, and a second
// such kit would not register as the disagreement it is.
func TestMixinOnlyContractCountsEveryField(t *testing.T) {
	userOnly := resolved("one", spec.KindMixin, ocispecs.ImageConfig{User: "agent"})
	silent := resolved("two", spec.KindMixin, ocispecs.ImageConfig{Env: []string{"X=1"}})

	config := mergedConfig(t, []resolvedKit{userOnly, silent}, spec.KindMixin)
	require.Equal(t, "agent", config.Config.User, "the one kit that stated it keeps it")

	workdirOnly := resolved("three", spec.KindMixin, ocispecs.ImageConfig{WorkingDir: "/work"})
	config = mergedConfig(t, []resolvedKit{workdirOnly, silent}, spec.KindMixin)
	require.Equal(t, "/work", config.Config.WorkingDir)

	// Two authors disagree even when neither states an entrypoint.
	config = mergedConfig(t, []resolvedKit{userOnly, workdirOnly}, spec.KindMixin)
	require.Empty(t, config.Config.User)
	require.Empty(t, config.Config.WorkingDir)
}

// An integration names something a kit works with when present and
// functions without, and the resolver judges only present OTHER
// providers — so a capability the set provides itself is absent as far
// as the rule goes, which is a working kit rather than a stuck one.
func TestASetMayIntegrateWithWhatItProvides(t *testing.T) {
	kits := []spec.Contribution{{Reference: "reg.io/shell:1.0.0", Descriptor: &spec.Descriptor{
		SchemaVersion: spec.SchemaVersion, Kind: spec.KindWorkload,
		Version: "1.0.0", Provides: []string{"shell@1.0.0"},
	}}}
	set := func(mutate func(*spec.Descriptor)) *spec.Descriptor {
		d := &spec.Descriptor{
			SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin,
			Version: "1.0.0", Provides: []string{"team@1.0.0"},
		}
		mutate(d)
		return d
	}

	require.NoError(t, checkSetRelations(set(func(d *spec.Descriptor) {
		d.Integrates = []string{"team >= 1.0.0"}
	}), kits), "an integration with its own capability is simply absent")

	// A requirement is still refused: nothing can ever answer it.
	require.ErrorContains(t, checkSetRelations(set(func(d *spec.Descriptor) {
		d.Requires = []string{"team >= 1.0.0"}
	}), kits), "the only thing providing")
}

// The set contributes last, because it is the author with the whole
// composition in view — unless an edge says otherwise. Edges run both
// ways: a kit integrating with what the set provides makes the set its
// provider, and one each way is a circle nothing can order.
func TestOrderContributions(t *testing.T) {
	set := &spec.Descriptor{
		SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin,
		Version: "1.0.0", Provides: []string{"team@1.0.0"},
	}
	kit := func(ref string, mutate func(*spec.Descriptor)) spec.Contribution {
		d := &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin, Version: "1.0.0"}
		mutate(d)
		return spec.Contribution{Reference: ref, Descriptor: d}
	}
	provider := func(name string) func(*spec.Descriptor) {
		return func(d *spec.Descriptor) { d.Provides = []string{name + "@1.0.0"} }
	}

	ordered, err := orderContributions(set, []spec.Contribution{
		kit("a", provider("a")), kit("b", provider("b")),
	})
	require.NoError(t, err)
	require.Equal(t, []string{"a", "b", "the set descriptor"}, references(ordered))

	// A kit integrating with what the set provides puts the set first.
	ordered, err = orderContributions(set, []spec.Contribution{
		kit("a", provider("a")),
		kit("b", func(d *spec.Descriptor) {
			provider("b")(d)
			d.Integrates = []string{"team >= 1.0.0"}
		}),
	})
	require.NoError(t, err)
	require.Equal(t, []string{"a", "the set descriptor", "b"}, references(ordered))

	// And the reverse edge orders the other way.
	withRequire := &spec.Descriptor{
		SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin, Version: "1.0.0",
		Provides: []string{"team@1.0.0"}, Requires: []string{"a >= 1.0.0"},
	}
	ordered, err = orderContributions(withRequire, []spec.Contribution{kit("a", provider("a"))})
	require.NoError(t, err)
	require.Equal(t, []string{"a", "the set descriptor"}, references(ordered))

	// One edge each way is a circle.
	_, err = orderContributions(withRequire, []spec.Contribution{
		kit("a", func(d *spec.Descriptor) {
			provider("a")(d)
			d.Integrates = []string{"team >= 1.0.0"}
		}),
	})
	require.ErrorContains(t, err, "depend on each other in a circle")
}

func references(cs []spec.Contribution) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Reference)
	}
	return out
}

// An arg's env binding is an exact value, so it overrides what the
// image already says rather than sitting beside it — a duplicate key
// otherwise, and for PATH the additive treatment a mixin's PATH gets.
func TestApplyArgExportsOverrides(t *testing.T) {
	config := ocispecs.ImageConfig{Env: []string{"PATH=/usr/bin", "KEEP=yes"}}
	kits := []resolvedKit{{reference: "reg.io/tool:1", env: map[string]string{
		"PATH": "/opt/tool/bin", "TOOL_MODE": "fast",
	}}}
	require.NoError(t, applyArgExports(&config, kits))
	require.Equal(t, []string{"PATH=/opt/tool/bin", "KEEP=yes", "TOOL_MODE=fast"}, config.Env,
		"the exact value replaces the image's own, and a new one is appended")

	// Deterministic: the same inputs write the same config.
	for range 8 {
		fresh := ocispecs.ImageConfig{}
		require.NoError(t, applyArgExports(&fresh, []resolvedKit{{reference: "reg.io/tool:1", env: map[string]string{
			"A": "1", "B": "2", "C": "3", "D": "4",
		}}}))
		require.Equal(t, []string{"A=1", "B=2", "C=3", "D=4"}, fresh.Env)
	}

	// Two kits disagreeing about one variable is the disagreement the
	// config merge would have caught, had these been contributions.
	err := applyArgExports(&ocispecs.ImageConfig{}, []resolvedKit{
		{reference: "reg.io/a:1", env: map[string]string{"TOOL_MODE": "fast"}},
		{reference: "reg.io/b:1", env: map[string]string{"TOOL_MODE": "slow"}},
	})
	require.ErrorContains(t, err, "both export TOOL_MODE")

	// Agreeing is not a disagreement.
	require.NoError(t, applyArgExports(&ocispecs.ImageConfig{}, []resolvedKit{
		{reference: "reg.io/a:1", env: map[string]string{"TOOL_MODE": "fast"}},
		{reference: "reg.io/b:1", env: map[string]string{"TOOL_MODE": "fast"}},
	}))
}

// Layers and declarations follow one graph. orderKits knows the set
// only by what it provides, so a kit the set itself requires could
// land after a kit that requires the set — the content order is taken
// from the full contribution order instead.
func TestKitsFollowTheContributionOrder(t *testing.T) {
	kit := func(ref string) resolvedKit {
		return resolvedKit{reference: ref, descriptor: &spec.Descriptor{
			SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin, Version: "1.0.0",
		}}
	}
	// The resolver's reduced order, which put B ahead of Z.
	reduced := []resolvedKit{kit("reg.io/b:1"), kit("reg.io/z:1")}

	// The full graph knows the set requires Z, so Z precedes the set,
	// and B — which requires what the set provides — comes last.
	contributions := []spec.Contribution{
		{Reference: "reg.io/z:1"},
		{Reference: "the set descriptor"},
		{Reference: "reg.io/b:1"},
	}
	ordered := kitsInContributionOrder(contributions, reduced)
	require.Equal(t, []string{"reg.io/z:1", "reg.io/b:1"}, kitReferences(ordered),
		"transitively, Z precedes B; the set itself is not a kit")
}

func kitReferences(kits []resolvedKit) []string {
	out := make([]string, 0, len(kits))
	for _, k := range kits {
		out = append(out, k.reference)
	}
	return out
}

// An OCI config may carry a key twice, and a runtime reading the last
// one would see the value the override was meant to replace.
func TestApplyArgExportsClearsDuplicateKeys(t *testing.T) {
	config := ocispecs.ImageConfig{Env: []string{"MODE=old1", "KEEP=yes", "MODE=old2"}}
	require.NoError(t, applyArgExports(&config, []resolvedKit{
		{reference: "reg.io/tool:1", env: map[string]string{"MODE": "new"}},
	}))
	require.Equal(t, []string{"MODE=new", "KEEP=yes"}, config.Env,
		"one entry, in the first position the key held")

	// An entry that is not an assignment is left alone.
	config = ocispecs.ImageConfig{Env: []string{"BARE", "MODE=old"}}
	require.NoError(t, applyArgExports(&config, []resolvedKit{
		{reference: "reg.io/tool:1", env: map[string]string{"MODE": "new"}},
	}))
	require.Equal(t, []string{"BARE", "MODE=new"}, config.Env)
}

func TestKitDeclarationsRejectsMalformedReExportedNetworkPolicy(t *testing.T) {
	published, err := spec.Decode([]byte(`schemaVersion: "3"
kind: mixin
args:
  host: {required: true}
capabilities:
  - type: com.docker.sandbox/network-policy@2
    config:
      runtime:
        allow:
          - "${{ kit.args.host }}"
          - hosts: ["${{ kit.args.host }}"]
            methods: []
`))
	require.NoError(t, err)

	_, _, err = kitDeclarations(published, spec.Kit{
		Args: map[string]string{"host": "${{ kit.args.target }}"},
	}, map[string]spec.Arg{"target": {Required: true}})
	require.ErrorContains(t, err, "declarations are invalid once the set's args are applied")
	require.ErrorContains(t, err, "empty methods list")
}

func TestStageSetContextRejectsReExportedBodyBeforeWriting(t *testing.T) {
	for _, grouped := range []bool{false, true} {
		name := "combined"
		if grouped {
			name = "separate"
		}
		t.Run(name, func(t *testing.T) {
			entry := spec.Capability{Type: spec.CapabilityAgentContext, Config: map[string]any{"content": "Team: ${{ kit.args.team }}"}}
			if grouped {
				entry = spec.Capability{Group: &spec.CapabilityGroup{Optional: true, Capabilities: []spec.Capability{entry}}}
			}
			published := &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin,
				Args: map[string]spec.Arg{"team": {Required: true}}, Capabilities: []spec.Capability{entry}}
			declarations, _, err := kitDeclarations(published, spec.Kit{Args: map[string]string{"team": "${{ kit.args.target }}"}}, map[string]spec.Arg{"target": {Required: true}})
			require.NoError(t, err)
			merged, err := spec.Merge([]spec.Contribution{{Reference: "source-kit", Descriptor: declarations}}, spec.MergeOptions{ContextPath: "/set/context.md"})
			require.NoError(t, err)
			require.Len(t, merged.ContextSources, 1)
			// A valid body first proves validation completes before any staging.
			first := spec.ContextSource{Reference: "first-kit", Content: "already resolved"}
			if grouped {
				first.Target = "/set/first.md"
				require.NotEmpty(t, merged.ContextSources[0].Target)
			}
			sources := append([]spec.ContextSource{first}, merged.ContextSources...)
			_, err = stageSetContext(t.Context(), nil, nil, nil, "/set/context.md", sources)
			require.ErrorContains(t, err, "source-kit references [target]")
			require.ErrorContains(t, err, "create-phase expansion never reaches")
		})
	}
}

func TestKitDeclarationsPreserveFinalEnvironment(t *testing.T) {
	for _, reference := range []string{"${{ kit.env.HOME }}", "${{\nkit.env.HOME}}"} {
		t.Run(reference, func(t *testing.T) {
			published := &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin,
				Capabilities: []spec.Capability{{Type: spec.CapabilityLifecycle, Config: map[string]any{
					"files": []any{map[string]any{"path": reference + "/.config/tool", "content": "configured"}},
				}}},
			}
			d, _, err := kitDeclarations(published, spec.Kit{}, nil)
			require.NoError(t, err)
			merged, err := spec.Merge([]spec.Contribution{{Reference: "tool", Descriptor: d}}, spec.MergeOptions{})
			require.NoError(t, err)
			members := spec.DeclaredCapabilities(merged.Descriptor.Capabilities)
			lc, err := spec.LifecycleOf(members)
			require.NoError(t, err)
			require.Equal(t, reference+"/.config/tool", lc.Files[0].Path)
		})
	}
}

// Exercise the publisher's re-export path, not default expansion: two
// independently published Kits feed text references into the set merge.
func TestSetReExportsVolumeRequests(t *testing.T) {
	for _, tc := range []struct {
		name, field, first, second, value, other string
		match                                    bool
	}{
		{"shared size", "size", "${{ kit.args.shared }}", "${{ kit.args.shared }}", "2g", "", true},
		{"shared byte size", "size", "${{ kit.args.shared }}", "${{ kit.args.shared }}", "1024", "", true},
		{"shared fractional byte size", "size", "${{ kit.args.shared }}", "${{ kit.args.shared }}", "1.5", "", true},
		{"shared large byte size", "size", "${{ kit.args.shared }}", "${{ kit.args.shared }}", "18446744073709551617", "", true},
		{"equivalent byte size", "size", "${{ kit.args.shared }}", "${{ kit.args.other }}", "1024", "1k", true},
		{"distinct precise byte sizes", "size", "${{ kit.args.shared }}", "${{ kit.args.other }}", "9007199254740992", "9007199254740993", false},
		{"shared unpadded mode", "mode", "${{ kit.args.shared }}", "${{ kit.args.shared }}", "755", "", true},
		{"equivalent unpadded mode", "mode", "${{ kit.args.shared }}", "${{ kit.args.other }}", "755", "0755", true},
		{"shared zero byte size", "size", "${{ kit.args.shared }}", "${{ kit.args.shared }}", "0", "", true},
		{"equivalent independent sizes", "size", "${{ kit.args.shared }}", "${{ kit.args.other }}", "1g", "1024m", true},
		{"conflicting independent sizes", "size", "${{ kit.args.shared }}", "${{ kit.args.other }}", "1g", "2g", false},
		{"equivalent literal size", "size", "${{ kit.args.shared }}", "1024m", "1g", "", true},
		{"conflicting literal size", "size", "${{ kit.args.shared }}", "2g", "1g", "", false},
		{"shared mode", "mode", "${{ kit.args.shared }}", "${{ kit.args.shared }}", "0755", "", true},
		{"shared destination", "path", "${{ kit.args.shared }}", "${{ kit.args.shared }}", "/cache", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setArgs := map[string]spec.Arg{"shared": {Required: true}, "other": {Required: true}}
			var inputs []spec.Contribution
			for i, supplied := range []string{tc.first, tc.second} {
				config := map[string]any{"path": "/cache", tc.field: "${{ kit.args.request }}"}
				published := &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin,
					Args:         map[string]spec.Arg{"request": {Required: true}},
					Capabilities: []spec.Capability{{Type: spec.CapabilityVolume, Config: config}},
				}
				raw, err := json.Marshal(published)
				require.NoError(t, err)
				_, err = spec.ValidatePublished(raw, published)
				require.NoError(t, err)
				declarations, _, err := kitDeclarations(published, spec.Kit{
					Args: map[string]string{"request": supplied},
				}, setArgs)
				require.NoError(t, err)
				inputs = append(inputs, spec.Contribution{Reference: fmt.Sprintf("cache-kit-%d", i), Descriptor: declarations})
			}
			merged, err := spec.Merge(inputs, spec.MergeOptions{})
			require.NoError(t, err, "publication cannot judge sizes that still depend on create-phase inputs")
			merged.Descriptor.Args = setArgs
			raw, err := publishedSetDescriptor(merged.Descriptor)
			require.NoError(t, err)
			members := spec.DeclaredCapabilities(merged.Descriptor.Capabilities)
			require.Len(t, members, 2, "keep both requests until their concrete settings can reconcile")
			require.Equal(t, tc.first, members[0].Config[tc.field])
			require.Equal(t, "cache-kit-0", members[0].Source.Kit)
			require.Equal(t, "cache-kit-1", members[1].Source.Kit)

			expanded, err := spec.ExpandCreateArgs(raw, setArgs, map[string]string{"shared": tc.value, "other": tc.other})
			require.NoError(t, err)
			d, err := spec.Decode(expanded)
			require.NoError(t, err)
			_, err = spec.ValidateExpandedDeclarations(expanded, d)
			require.NoError(t, err)
			selected, err := spec.SelectCapabilities(t.Context(), "test-kit", d, spec.Supported(spec.CapabilityVolume))
			require.NoError(t, err)
			d.Capabilities = selected.Capabilities
			composed, err := spec.Compose([]spec.Contribution{{Reference: "published-set", Descriptor: d}})
			if !tc.match {
				require.Nil(t, composed)
				require.ErrorContains(t, err, "different com.docker.sandbox/volume@1 configurations at /cache")
				require.ErrorContains(t, err, "cache-kit-0")
				require.ErrorContains(t, err, "cache-kit-1")
				return
			}
			require.NoError(t, err)
			volumes, err := spec.VolumesOf(composed.Capabilities)
			require.NoError(t, err)
			require.Len(t, volumes, 1)
			require.Equal(t, tc.value, composed.Capabilities[0].Config[tc.field])
		})
	}
}

func TestSetReExportStillReconcilesConcreteStorage(t *testing.T) {
	for _, tc := range []struct {
		name, secondType string
		secondConfig     map[string]any
		conflict         string
	}{
		{"matching volumes", spec.CapabilityVolume, map[string]any{"path": "/cache/./", "size": "1024m", "mode": "755", "tmpfs": false}, ""},
		{"different size", spec.CapabilityVolume, map[string]any{"path": "/cache", "size": "2g", "mode": "0755"}, "different"},
		{"different mode", spec.CapabilityVolume, map[string]any{"path": "/cache", "size": "1g", "mode": "0700"}, "different"},
		{"different backing", spec.CapabilityVolume, map[string]any{"path": "/cache", "size": "1g", "mode": "0755", "tmpfs": true}, "different"},
		{"host mount collision", spec.CapabilityHostMount, map[string]any{"path": "/cache"}, "host mount has one owner"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setArgs := map[string]spec.Arg{"shared_size": {Required: true}}
			var inputs []spec.Contribution
			for i := range 2 {
				concrete := spec.Capability{Type: spec.CapabilityVolume, Optional: true,
					Config: map[string]any{"path": "/cache", "size": "1g", "mode": "0755"}}
				if i == 1 {
					concrete = spec.Capability{Type: tc.secondType, Name: "Shared cache", Config: tc.secondConfig}
				}
				published := &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin,
					Args: map[string]spec.Arg{"size": {Required: true}},
					Capabilities: []spec.Capability{
						{Type: spec.CapabilityVolume, Config: map[string]any{"path": "/dynamic", "size": "${{ kit.args.size }}"}},
						concrete,
					},
				}
				raw, err := json.Marshal(published)
				require.NoError(t, err)
				_, err = spec.ValidatePublished(raw, published)
				require.NoError(t, err)
				declarations, _, err := kitDeclarations(published, spec.Kit{
					Args: map[string]string{"size": "${{ kit.args.shared_size }}"},
				}, setArgs)
				require.NoError(t, err)
				inputs = append(inputs, spec.Contribution{Reference: fmt.Sprintf("cache-kit-%d", i), Descriptor: declarations})
			}
			merged, err := spec.Merge(inputs, spec.MergeOptions{})
			if tc.conflict != "" {
				require.Nil(t, merged)
				require.ErrorContains(t, err, tc.conflict)
				require.ErrorContains(t, err, "cache-kit-0")
				require.ErrorContains(t, err, "cache-kit-1")
				return
			}
			require.NoError(t, err)
			merged.Descriptor.Args = setArgs
			_, err = publishedSetDescriptor(merged.Descriptor)
			require.NoError(t, err)
			members := spec.DeclaredCapabilities(merged.Descriptor.Capabilities)
			require.Len(t, members, 3, "concrete requests collapse while both unresolved requests survive")
			require.Equal(t, "/dynamic", members[0].Config["path"])
			require.Equal(t, "/cache", members[1].Config["path"])
			require.Equal(t, "/dynamic", members[2].Config["path"])
			require.Equal(t, "Shared cache", members[1].Name)
			require.Nil(t, merged.Descriptor.Capabilities[1].Group, "concrete storage remains reconcilable by enclosing sets")
			require.False(t, members[1].Optional, "the required contributor wins")
			require.Equal(t, &spec.CapabilitySource{Kit: "cache-kit-0", Path: "capabilities[1]"}, members[1].Source)
			require.Equal(t, "${{ kit.args.shared_size }}", members[0].Config["size"])
			require.Equal(t, "${{ kit.args.shared_size }}", members[2].Config["size"])
			_, err = spec.Merge([]spec.Contribution{
				{Reference: "published-set", Descriptor: merged.Descriptor},
				{Reference: "larger-cache", Descriptor: &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin,
					Capabilities: []spec.Capability{{Type: spec.CapabilityVolume, Config: map[string]any{"path": "/cache", "size": "2g", "mode": "0755"}}},
				}},
			}, spec.MergeOptions{})
			require.ErrorContains(t, err, "different com.docker.sandbox/volume@1 configurations at /cache", "enclosing sets still reject concrete conflicts")
		})
	}
}

func TestSetReExportRejectsLiteralStorageCollisions(t *testing.T) {
	for _, tc := range []struct {
		name          string
		first, second spec.Capability
	}{
		{"volume size", spec.Capability{Type: spec.CapabilityVolume, Config: map[string]any{"path": "/cache", "size": "1g"}}, spec.Capability{Type: spec.CapabilityVolume, Config: map[string]any{"path": "/data/../cache", "size": "${{ kit.args.request }}"}}},
		{"volume mode", spec.Capability{Type: spec.CapabilityVolume, Config: map[string]any{"path": "/cache"}}, spec.Capability{Type: spec.CapabilityVolume, Config: map[string]any{"path": "/cache/./", "mode": "${{ kit.env.MODE }}"}}},
		{"host and deferred volume", spec.Capability{Type: spec.CapabilityHostMount, Config: map[string]any{"path": "/cache"}}, spec.Capability{Type: spec.CapabilityVolume, Config: map[string]any{"path": "/cache/./", "size": "${{ kit.args.request }}"}}},
		{"volume and deferred host", spec.Capability{Type: spec.CapabilityVolume, Config: map[string]any{"path": "/cache/./"}}, spec.Capability{Type: spec.CapabilityHostMount, Config: map[string]any{"path": "/cache", "mode": "${{ kit.args.request }}"}}},
		{"host mode", spec.Capability{Type: spec.CapabilityHostMount, Config: map[string]any{"path": "/cache"}}, spec.Capability{Type: spec.CapabilityHostMount, Config: map[string]any{"path": "/cache", "mode": "${{ kit.args.request }}"}}},
	} {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reverse=%t", tc.name, reverse), func(t *testing.T) {
				capabilities := []spec.Capability{tc.first, tc.second}
				if reverse {
					capabilities[0], capabilities[1] = capabilities[1], capabilities[0]
				}
				published := &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin,
					Args: map[string]spec.Arg{"request": {Required: true}}, Capabilities: capabilities}
				raw, err := json.Marshal(published)
				require.NoError(t, err)
				_, err = spec.ValidatePublished(raw, published)
				require.Error(t, err, "unrelated deferred settings cannot hide literal storage collisions at publication")
				_, _, err = kitDeclarations(published, spec.Kit{Args: map[string]string{"request": "${{ kit.args.shared }}"}}, map[string]spec.Arg{"shared": {Required: true}})
				require.Error(t, err, "re-export cannot turn an invalid declaration block into independently reconcilable requests")
			})
		}
	}
}

func TestSetReExportRetainsStorageDeclarationBlocks(t *testing.T) {
	for _, tc := range []struct {
		name, firstType, secondType, secondPath string
	}{
		{"two argument paths", spec.CapabilityVolume, spec.CapabilityVolume, "${{ kit.args.second }}"},
		{"literal and argument path", spec.CapabilityVolume, spec.CapabilityVolume, "/cache/./"},
		{"environment and argument path", spec.CapabilityVolume, spec.CapabilityVolume, "${{ kit.env.CACHE }}"},
		{"host mount duplicates", spec.CapabilityHostMount, spec.CapabilityHostMount, "${{ kit.args.second }}"},
		{"host and private collision", spec.CapabilityHostMount, spec.CapabilityVolume, "${{ kit.args.second }}"},
		{"private and host collision", spec.CapabilityVolume, spec.CapabilityHostMount, "${{ kit.args.second }}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := map[string]spec.Arg{"first": {Required: true}, "second": {Required: true}}
			input := &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin, Args: args,
				Capabilities: []spec.Capability{
					{Type: tc.firstType, Optional: true, Config: map[string]any{"path": "${{ kit.args.first }}"},
						Source: &spec.CapabilitySource{Kit: "diagnostic-one", Path: "capabilities[7]"}},
					{Type: tc.secondType, Optional: true, Config: map[string]any{"path": tc.secondPath},
						Source: &spec.CapabilitySource{Kit: "diagnostic-two", Path: "capabilities[8]"}},
				}}
			declarations, _, err := kitDeclarations(input, spec.Kit{Args: map[string]string{
				"first": "${{ kit.args.first }}", "second": "${{ kit.args.second }}",
			}}, args)
			require.NoError(t, err)
			merged, err := spec.Merge([]spec.Contribution{{Reference: "cache-kit", Descriptor: declarations}}, spec.MergeOptions{})
			require.NoError(t, err)
			for depth := range 3 {
				merged.Descriptor.Args = args
				raw, err := publishedSetDescriptor(merged.Descriptor)
				require.NoError(t, err)
				// Exercise the actual published JSON, including a nested set.
				roundTrip, err := spec.Decode(raw)
				require.NoError(t, err)
				for _, collide := range []bool{false, true} {
					first := "/other"
					if collide {
						first = "/cache"
					}
					second := "/data/../cache"
					if tc.secondType == spec.CapabilityHostMount {
						second = "/cache"
					}
					expanded, err := spec.ExpandCreateArgs(raw, args, map[string]string{"first": first, "second": second})
					require.NoError(t, err)
					d, err := spec.Decode(expanded)
					require.NoError(t, err)
					d, err = spec.ExpandEnvironment(d, map[string]string{"CACHE": "/cache/"})
					require.NoError(t, err)
					expanded, err = json.Marshal(d)
					require.NoError(t, err)
					_, err = spec.ValidateExpandedDeclarations(expanded, d)
					if !collide {
						require.NoError(t, err, "depth %d: distinct requests remain valid", depth)
						selected, err := spec.SelectCapabilities(t.Context(), "test-kit", d, func(_ context.Context, _ spec.SelectionTarget, _ spec.Descriptor, c spec.Capability) spec.CapabilityDecision {
							return spec.CapabilityDecision{Accepted: c.Config["path"] != "/other"}
						})
						require.NoError(t, err)
						require.Len(t, selected.Capabilities, 1, "optional declarations still select independently")
						continue
					}
					require.Error(t, err, "depth %d: publication must retain same-block collisions", depth)
					_, err = spec.SelectCapabilities(t.Context(), "test-kit", d, func(context.Context, spec.SelectionTarget, spec.Descriptor, spec.Capability) spec.CapabilityDecision {
						t.Fatal("invalid expanded declarations must fail before even a rejecting selector runs")
						return spec.CapabilityDecision{}
					})
					require.Error(t, err)
				}
				merged, err = spec.Merge([]spec.Contribution{{Reference: "nested-set", Descriptor: roundTrip}}, spec.MergeOptions{})
				require.NoError(t, err)
			}
		})
	}
}

func TestSetReExportScopesBlocksToContributionOccurrences(t *testing.T) {
	args := map[string]spec.Arg{"path": {Required: true}}
	input := &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin, Args: args,
		Capabilities: []spec.Capability{{Type: spec.CapabilityVolume, Config: map[string]any{"path": "${{ kit.args.path }}"}}}}
	for depth := range 3 {
		merged, err := spec.Merge([]spec.Contribution{
			{Reference: "same-reference", Descriptor: input},
			{Reference: "same-reference", Descriptor: input},
		}, spec.MergeOptions{})
		require.NoError(t, err)
		merged.Descriptor.Args = args
		raw, err := publishedSetDescriptor(merged.Descriptor)
		require.NoError(t, err)
		expanded, err := spec.ExpandCreateArgs(raw, args, map[string]string{"path": "/cache"})
		require.NoError(t, err)
		d, err := spec.Decode(expanded)
		require.NoError(t, err)
		_, err = spec.ValidateExpandedDeclarations(expanded, d)
		require.NoError(t, err, "depth %d: separate occurrences remain separate declaration blocks", depth)
		selected, err := spec.SelectCapabilities(t.Context(), "test-kit", d, spec.Supported(spec.CapabilityVolume))
		require.NoError(t, err)
		d.Capabilities = selected.Capabilities
		composed, err := spec.Compose([]spec.Contribution{{Reference: "set", Descriptor: d}})
		require.NoError(t, err)
		require.Len(t, composed.Capabilities, 1)
		require.Empty(t, composed.Capabilities[0].DeclarationBlocks)
		input, err = spec.Decode(raw)
		require.NoError(t, err)
	}
}

func TestSetReExportRetainsEveryConcreteStorageBlock(t *testing.T) {
	args := map[string]spec.Arg{"first": {Required: true}, "second": {Required: true}}
	var contributions []spec.Contribution
	for _, arg := range []string{"first", "second"} {
		contributions = append(contributions, spec.Contribution{Reference: arg, Descriptor: &spec.Descriptor{
			SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin, Args: args,
			Capabilities: []spec.Capability{
				{Type: spec.CapabilityVolume, Config: map[string]any{"path": "${{ kit.args." + arg + " }}"}},
				{Type: spec.CapabilityVolume, Config: map[string]any{"path": "/cache"}},
			},
		}})
	}
	merged, err := spec.Merge(contributions, spec.MergeOptions{})
	require.NoError(t, err)
	merged.Descriptor.Args = args
	for depth := range 2 {
		merged.Descriptor.Args = args
		raw, err := publishedSetDescriptor(merged.Descriptor)
		require.NoError(t, err)
		require.Len(t, merged.Descriptor.Capabilities[1].DeclarationBlocks, 2, "collapsed concrete request belongs to both original blocks")
		for _, collision := range []string{"first", "second"} {
			values := map[string]string{"first": "/one", "second": "/two"}
			values[collision] = "/cache/"
			expanded, err := spec.ExpandCreateArgs(raw, args, values)
			require.NoError(t, err)
			d, err := spec.Decode(expanded)
			require.NoError(t, err)
			_, err = spec.ValidateExpandedDeclarations(expanded, d)
			require.Error(t, err, "depth %d: concrete reconciliation must retain the %s block", depth, collision)
		}
		d, err := spec.Decode(raw)
		require.NoError(t, err)
		merged, err = spec.Merge([]spec.Contribution{{Reference: "nested", Descriptor: d}}, spec.MergeOptions{})
		require.NoError(t, err)
	}
}

// A key that still holds a reference is not known until create, so
// publication keeps its request apart and create keys it once expanded:
// one that repeats another kit's request reconciles with it under the
// type's contract, and one that repeats a request in its own kit's block
// is refused there. A reference beside a literal key does not defer the
// key, so publication still reconciles that request.
func TestSetReExportKeepsReferenceKeysApart(t *testing.T) {
	const value = "${{ kit.args.value }}"
	port := func(transport, name string) spec.Capability {
		return spec.Capability{Type: spec.CapabilityPort, Config: map[string]any{"container": 8080, "transport": transport, "name": name}}
	}
	credential := func(service string) spec.Capability {
		return spec.Capability{Type: spec.CapabilityCredential, Config: map[string]any{"service": service, "phase": "runtime", "apiKey": map[string]any{"name": "TOKEN"}}}
	}
	acp := func(agent string) spec.Capability {
		return spec.Capability{Type: spec.CapabilityACP, Config: map[string]any{"agent": agent, "command": []any{"claude-acp"}}}
	}
	skills := func(path, mode string) spec.Capability {
		c := spec.Capability{Type: spec.CapabilityAgentSkills, Config: map[string]any{"path": path}}
		if mode != "" {
			c.Config["mode"] = mode
		}
		return c
	}
	skill := func(path, name string) spec.Capability {
		return spec.Capability{Type: spec.CapabilityAgentSkill, Config: map[string]any{"path": path, "name": name}}
	}
	phased := func(typ string, config map[string]any) spec.Capability {
		return spec.Capability{Type: typ, Config: config}
	}
	for _, tc := range []struct {
		name       string
		kits       [][]spec.Capability
		value      string
		deferred   bool
		composed   int
		err        string
		skillsMode string
	}{
		{"port repeating another kit's", [][]spec.Capability{{port(value, "a")}, {port("tcp", "b")}}, "tcp", true, 1, "", ""},
		{"port distinct from another kit's", [][]spec.Capability{{port(value, "a")}, {port("tcp", "b")}}, "udp", true, 2, "", ""},
		{"one reference in two kits", [][]spec.Capability{{port(value, "a")}, {port(value, "b")}}, "tcp", true, 1, "", ""},
		{"one reference twice in one kit", [][]spec.Capability{{port(value, "a"), port(value, "b")}}, "tcp", true, 0, "port 8080 already declared", ""},
		{"reference beside a literal key", [][]spec.Capability{{port("tcp", value)}, {port("tcp", "b")}}, "api", false, 1, "", ""},
		{"credential repeating another kit's", [][]spec.Capability{{credential(value)}, {credential("github")}}, "github", true, 0, "one credential has one owner", ""},
		{"credential distinct from another kit's", [][]spec.Capability{{credential(value)}, {credential("github")}}, "gitlab", true, 2, "", ""},
		{"credential over several phases", [][]spec.Capability{{phased(spec.CapabilityCredential, map[string]any{"service": value, "phase": []any{"install", "runtime"}, "apiKey": map[string]any{"name": "TOKEN"}})}, {credential("github")}}, "gitlab", true, 3, "", ""},
		{"credential over several phases repeating", [][]spec.Capability{{phased(spec.CapabilityCredential, map[string]any{"service": value, "phase": []any{"install", "runtime"}, "apiKey": map[string]any{"name": "TOKEN"}})}, {credential("github")}}, "github", true, 0, "one credential has one owner", ""},
		{"ssh-agent phase among several", [][]spec.Capability{{phased(spec.CapabilitySSHAgent, map[string]any{"phase": []any{"install", value}})}, {phased(spec.CapabilitySSHAgent, map[string]any{"phase": "runtime", "unrestricted": false, "sign": []any{"git"}})}}, "runtime", true, 2, "", ""},
		{"acp repeating another kit's", [][]spec.Capability{{acp(value)}, {acp("claude")}}, "claude", true, 1, "", ""},
		{"skill named like another kit's", [][]spec.Capability{{skill("/opt/skills/review-v2", value)}, {skill("/opt/skills/review", "review")}}, "review", true, 0, "ask for different things", ""},
		{"skill named apart from another kit's", [][]spec.Capability{{skill("/opt/skills/review-v2", value)}, {skill("/opt/skills/review", "review")}}, "lint", true, 2, "", ""},
		{"skills widened to another kit's", [][]spec.Capability{{skills(value, spec.SkillsReadOnly)}, {skills("/home/agent/.claude/skills", spec.SkillsReadWrite)}}, "/home/agent/.claude/skills", true, 1, "", spec.SkillsReadWrite},
		{"off skills enabled by another kit", [][]spec.Capability{{skills(value, spec.SkillsOff)}, {skills("/home/agent/.claude/skills", spec.SkillsReadWrite)}}, "/home/agent/.claude/skills", true, 1, "", spec.SkillsReadWrite},
		{"default skills enabled by another kit", [][]spec.Capability{{skills(value, "")}, {skills("/home/agent/.claude/skills", spec.SkillsReadOnly)}}, "/home/agent/.claude/skills", true, 1, "", spec.SkillsReadOnly},
		// Create types a whole-value reference, so a key a merge would
		// otherwise have to read as a number rides through too.
		{"port container", [][]spec.Capability{{{Type: spec.CapabilityPort, Config: map[string]any{"container": value}}}, {port("tcp", "b")}}, "8080", true, 1, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setArgs := map[string]spec.Arg{"value": {Required: true}}
			var inputs []spec.Contribution
			for i, capabilities := range tc.kits {
				published := &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin, Capabilities: capabilities}
				kit := spec.Kit{}
				if strings.Contains(fmt.Sprint(capabilities), value) {
					published.Args = map[string]spec.Arg{"value": {Required: true}}
					kit.Args = map[string]string{"value": value}
				}
				raw, err := json.Marshal(published)
				require.NoError(t, err)
				_, err = spec.ValidatePublished(raw, published)
				require.NoError(t, err)
				declarations, _, err := kitDeclarations(published, kit, setArgs)
				require.NoError(t, err)
				inputs = append(inputs, spec.Contribution{Reference: fmt.Sprintf("kit-%d", i), Descriptor: declarations})
			}
			merged, err := spec.Merge(inputs, spec.MergeOptions{})
			require.NoError(t, err, "an unresolved key is not evidence of a conflict")
			// A nested set keeps the requests apart as the first did.
			for depth := range 2 {
				merged.Descriptor.Args = setArgs
				raw, err := publishedSetDescriptor(merged.Descriptor)
				require.NoError(t, err)
				if tc.deferred {
					require.Len(t, spec.DeclaredCapabilities(merged.Descriptor.Capabilities), len(slices.Concat(tc.kits...)), "depth %d", depth)
					for _, c := range merged.Descriptor.Capabilities {
						require.NotNil(t, c.Group, "depth %d: each request stays its own contribution", depth)
					}
				} else {
					require.Len(t, merged.Descriptor.Capabilities, tc.composed, "a literal key still reconciles at publication")
				}
				expanded, err := spec.ExpandCreateArgs(raw, setArgs, map[string]string{"value": tc.value})
				require.NoError(t, err)
				d, err := spec.Decode(expanded)
				require.NoError(t, err)
				var composed *spec.Descriptor
				if _, err = spec.ValidateExpandedDeclarations(expanded, d); err == nil {
					var selected spec.Selection
					selected, err = spec.SelectCapabilities(t.Context(), "set", d, spec.Supported(spec.CapabilityPort, spec.CapabilityCredential, spec.CapabilitySSHAgent, spec.CapabilityACP, spec.CapabilityAgentSkill, spec.CapabilityAgentSkills))
					require.NoError(t, err)
					d.Capabilities = selected.Capabilities
					composed, err = spec.Compose([]spec.Contribution{{Reference: "published-set", Descriptor: d}})
				}
				if tc.err != "" {
					require.ErrorContains(t, err, tc.err, "depth %d", depth)
				} else {
					require.NoError(t, err, "depth %d", depth)
					require.Len(t, composed.Capabilities, tc.composed, "depth %d", depth)
					if tc.skillsMode != "" {
						// Publication preserves the declarations until the shared
						// path is concrete, when their widest grant must survive.
						dirs, err := spec.AgentSkillsOf(composed.Capabilities)
						require.NoError(t, err)
						require.Len(t, dirs, 1, "depth %d", depth)
						require.Equal(t, tc.skillsMode, spec.SkillsMode(dirs[0].AgentSkills), "depth %d", depth)
					}
				}
				nested, err := spec.Decode(raw)
				require.NoError(t, err)
				merged, err = spec.Merge([]spec.Contribution{{Reference: "nested-set", Descriptor: nested}}, spec.MergeOptions{})
				require.NoError(t, err)
			}
		})
	}
}

func TestKitDeclarationsPreservesParameterizedContextAlternatives(t *testing.T) {
	for _, placeholder := range []string{"${{ kit.env.TEAM }}", "${{ kit.args.team }}"} {
		t.Run(placeholder, func(t *testing.T) {
			published := &spec.Descriptor{SchemaVersion: spec.SchemaVersion, Kind: spec.KindMixin,
				Capabilities: []spec.Capability{
					{Type: spec.CapabilityAgentContext, Optional: true, Config: map[string]any{"content": "legacy " + placeholder}},
					{Type: spec.CapabilityAgentContextV2, Optional: true, Config: map[string]any{"content": "modern " + placeholder}},
				}}
			kit := spec.Kit{}
			setArgs := map[string]spec.Arg{}
			if spec.ContainsArgRef(placeholder) {
				published.Args = map[string]spec.Arg{"team": {Required: true}}
				kit.Args = map[string]string{"team": "${{ kit.args.shared }}"}
				setArgs["shared"] = spec.Arg{Required: true}
			}
			d, _, err := kitDeclarations(published, kit, setArgs)
			require.NoError(t, err, "publication must preserve alternatives until selection")
			d.Args = setArgs
			raw, err := json.Marshal(d)
			require.NoError(t, err)
			expanded, err := spec.ExpandCreateArgs(raw, setArgs, map[string]string{"shared": "platform"})
			require.NoError(t, err)
			d, err = spec.Decode(expanded)
			require.NoError(t, err)
			d, err = spec.ExpandEnvironment(d, map[string]string{"TEAM": "platform"})
			require.NoError(t, err)
			for _, version := range []string{spec.CapabilityAgentContext, spec.CapabilityAgentContextV2} {
				selected, err := spec.SelectCapabilities(t.Context(), "set", d, spec.Supported(version))
				require.NoError(t, err)
				input := *d
				input.Capabilities = selected.Capabilities
				composed, err := spec.Compose([]spec.Contribution{{Reference: "set", Descriptor: &input}})
				require.NoError(t, err)
				if version == spec.CapabilityAgentContextV2 {
					require.Empty(t, composed.Capabilities, "progressive body-only guidance stays in selected declarations")
					contexts, err := spec.AgentContextsV2Of(input.Capabilities)
					require.NoError(t, err)
					require.Equal(t, "modern platform", contexts[0].Content)
				} else {
					require.Len(t, composed.Capabilities, 1)
					require.Equal(t, version, composed.Capabilities[0].Type)
				}
			}
			_, err = spec.Compose([]spec.Contribution{{Reference: "set", Descriptor: d}})
			require.ErrorContains(t, err, "@1 and @2", "selection of both versions still refuses")
		})
	}
}
