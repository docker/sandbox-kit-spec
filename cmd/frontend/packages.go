package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/containerd/platforms"
	gwclient "github.com/moby/buildkit/frontend/gateway/client"
	ocispecs "github.com/opencontainers/image-spec/specs-go/v1"
	fstypes "github.com/tonistiigi/fsutil/types"

	"github.com/docker/sandbox-kit-spec/v3/spec"
)

// derivedProvides reads what every platform's filesystem says it carries
// and renders the provides entries they agree on (§9.6).
//
// Read from the built filesystems rather than declared, because a base
// image's contents are not something an author knows: a kit that names
// `bash` in provides is stating a fact about content it inherited, and
// the only honest version for it is the one dpkg recorded. Nothing is
// derived for a mixin — its delta is not a root filesystem, and §5.3
// admits one workload per composition, so a workload-only rule gives
// every derived name exactly one owner.
func derivedProvides(ctx context.Context, refs []gwclient.Reference) ([]string, error) {
	var out []string
	for _, db := range spec.PackageDatabases() {
		listings := make([][]spec.Package, 0, len(refs))
		for _, ref := range refs {
			// A declaration-only kit has no filesystem to read, which is
			// not the same as one whose filesystem holds no packages: the
			// first cannot be judged, and treating it as an empty listing
			// would make every platform disagree with it.
			if ref == nil {
				return nil, nil
			}
			body, present, err := readImageFile(ctx, ref, db.Path)
			if err != nil {
				return nil, fmt.Errorf("read %s: %w", db.Path, err)
			}
			if !present {
				// An image with no such database installs through
				// something else — a DHI rootfs assembled from debs
				// carries no dpkg at all — and has nothing to say here.
				listings = nil
				break
			}
			packages, err := db.Read(bytes.NewReader(body))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", db.Path, err)
			}
			listings = append(listings, packages)
		}
		// Both namespace spellings come from the same intersection, so
		// retaining the compatibility name cannot advertise a package
		// the preferred name omits, or a different version of it.
		out = append(out, db.DerivedProvides(listings)...)
	}
	return out, nil
}

// statedProvides resolves the kit's providesFrom declaration against
// every platform's filesystem (§9.7): each path to the installed package
// that owns it, and each name to that package's version.
func statedProvides(ctx context.Context, from map[string]string, builds []platformBuild) ([]string, error) {
	if len(from) == 0 {
		return nil, nil
	}
	files := make([]spec.PlatformFiles, 0, len(builds))
	for _, b := range builds {
		p := spec.PlatformFiles{Platform: platforms.FormatAll(platformOrDefault(b.platform))}
		if b.ref != nil {
			p.Files = imageFiles{ref: b.ref}
		}
		files = append(files, p)
	}
	return spec.ProvidesFromPaths(ctx, from, files)
}

// commandProvides adapts final image configuration and filesystem facts to
// command discovery. The opt-in is checked before decoding configuration or
// reading file lists, so existing kits keep their publication behavior.
func commandProvides(ctx context.Context, enabled bool, provides []string, from map[string]string, builds []platformBuild) (spec.CommandDiscovery, error) {
	if !enabled {
		return spec.CommandDiscovery{}, nil
	}
	var reserved []string
	for _, entry := range provides {
		p, err := spec.ParseProvide(entry)
		if err != nil {
			return spec.CommandDiscovery{}, err
		}
		reserved = append(reserved, p.Name)
	}
	for name := range from {
		reserved = append(reserved, name)
	}
	files := make([]spec.CommandPlatform, 0, len(builds))
	for _, b := range builds {
		p := spec.CommandPlatform{PlatformFiles: spec.PlatformFiles{
			Platform: platforms.FormatAll(platformOrDefault(b.platform)),
		}}
		if b.ref != nil {
			p.Files = imageFiles{ref: b.ref}
			root, err := b.ref.StatFile(ctx, gwclient.StatRequest{Path: "/"})
			if err != nil {
				return spec.CommandDiscovery{}, fmt.Errorf("command provides on %s: stat image root: %w", p.Platform, err)
			}
			if root == nil {
				return spec.CommandDiscovery{}, fmt.Errorf("command provides on %s: image root has no metadata", p.Platform)
			}
			p.Root = imageEntry(root)
		}
		var config ocispecs.Image
		if len(b.config) > 0 {
			if err := json.Unmarshal(b.config, &config); err != nil {
				return spec.CommandDiscovery{}, fmt.Errorf("command provides on %s: parse final image config: %w", p.Platform, err)
			}
		}
		p.User = config.Config.User
		for _, entry := range config.Config.Env {
			if value, ok := strings.CutPrefix(entry, "PATH="); ok {
				p.Path = value
			}
		}
		files = append(files, p)
	}
	return spec.DiscoverCommandProvides(ctx, files, reserved)
}

// imageFiles reads a solved filesystem for the spec package, which
// knows what to look for and not what a BuildKit reference is.
type imageFiles struct{ ref gwclient.Reference }

func (f imageFiles) ReadFile(ctx context.Context, name string) ([]byte, bool, error) {
	return readImageFile(ctx, f.ref, name)
}

// ReadDir lists a directory through the gateway, which walks it without
// following its entries: a symbolic link arrives with its target, which
// is the one thing StatFile cannot say — it resolves the whole path and
// answers for wherever that ends.
func (f imageFiles) ReadDir(ctx context.Context, name string) ([]spec.ImageEntry, bool, error) {
	stats, err := f.ref.ReadDir(ctx, gwclient.ReadDirRequest{Path: name})
	if err != nil {
		if isNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	entries := make([]spec.ImageEntry, 0, len(stats))
	for _, st := range stats {
		entries = append(entries, imageEntry(st))
	}
	return entries, true, nil
}

// imageEntry preserves permission facts for both directory children and
// the root, whose metadata cannot be obtained by listing its parent.
func imageEntry(st *fstypes.Stat) spec.ImageEntry {
	return spec.ImageEntry{
		Name: st.Path,
		Dir:  os.FileMode(st.Mode).IsDir(),
		Link: st.Linkname,
		Mode: os.FileMode(st.Mode),
		UID:  st.Uid,
		GID:  st.Gid,
	}
}
