package spec

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

// CommandPlatform supplies the final image configuration beside its
// filesystem. Discovery never runs an image's programs on the builder.
type CommandPlatform struct {
	PlatformFiles
	Path string
	User string
	// Root is the actual root directory metadata; listing its children
	// cannot establish whether the image user may traverse it.
	Root ImageEntry
}

// CommandDiscovery contains ordinary provides shared by every platform.
// Warnings explain omitted facts whose versions could not be established.
type CommandDiscovery struct {
	Provides []string
	Warnings []string
}

// ownershipUncertain distinguishes an absent package fact from a failed
// filesystem read. Automatic inventory may omit the former, but swallowing
// the latter would publish an incomplete inventory after an infrastructure
// failure. Explicit providesFrom continues to refuse both.
type ownershipUncertain struct{ message string }

func (e *ownershipUncertain) Error() string { return e.message }

func ownershipErrorf(format string, args ...any) error {
	return &ownershipUncertain{message: fmt.Sprintf(format, args...)}
}

// DiscoverCommandProvides discovers package-owned com.docker.kit.cmd/<basename>
// entries on each platform's PATH. The owning package supplies the version,
// as for providesFrom; this does not establish a separately bundled payload's
// version or a library ABI. Explicit provides and providesFrom reserve names
// through reservedNames and always retain their authored meaning.
func DiscoverCommandProvides(ctx context.Context, platforms []CommandPlatform, reservedNames []string) (CommandDiscovery, error) {
	var result CommandDiscovery
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if len(platforms) == 0 {
		return result, fmt.Errorf("providesCommands: no filesystem to read; the kit built no content")
	}
	reserved := map[string]bool{}
	for _, name := range reservedNames {
		reserved[NormalizeCapabilityName(name)] = true
	}
	versions := make([]map[string]string, 0, len(platforms))
	names := map[string]bool{}
	for _, platform := range platforms {
		found, warnings, err := discoverPlatformCommands(ctx, platform, reserved)
		if err != nil {
			return CommandDiscovery{}, fmt.Errorf("providesCommands%s: %w", onPlatform(platform.Platform), err)
		}
		result.Warnings = append(result.Warnings, warnings...)
		versions = append(versions, found)
		for name := range found {
			names[name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		version := versions[0][name]
		shared := version != ""
		for _, found := range versions[1:] {
			shared = shared && found[name] == version
		}
		if shared {
			result.Provides = append(result.Provides, name+"@"+version)
		} else {
			result.Warnings = append(result.Warnings, fmt.Sprintf("providesCommands: omit %s because its package version or executable availability differs across platforms", name))
		}
	}
	slices.Sort(result.Provides)
	slices.Sort(result.Warnings)
	result.Warnings = slices.Compact(result.Warnings)
	return result, nil
}

func discoverPlatformCommands(ctx context.Context, platform CommandPlatform, reserved map[string]bool) (map[string]string, []string, error) {
	found := map[string]string{}
	var warnings []string
	if platform.Files == nil {
		return nil, nil, fmt.Errorf("no filesystem to read; the kit built no content")
	}
	if platform.Path == "" {
		return found, []string{"providesCommands" + onPlatform(platform.Platform) + ": PATH is empty; no commands discovered"}, nil
	}
	directories := strings.Split(platform.Path, ":")
	for _, dir := range directories {
		if !path.IsAbs(dir) {
			// Relative entries can shadow later package commands after the
			// runtime changes cwd. Skipping them would certify the wrong file.
			return nil, nil, fmt.Errorf("PATH component %q is not absolute; use only absolute directories for command discovery", dir)
		}
	}
	owners, err := readFileOwners(ctx, platform.Files)
	if err != nil {
		return nil, nil, err
	}
	identity, err := commandUser(ctx, platform.Files, platform.User)
	if err != nil {
		return nil, nil, err
	}
	if !platform.Root.Dir {
		return nil, nil, fmt.Errorf("root directory metadata is missing; command discovery needs the final image root stat")
	}
	walker := commandWalker{owners: owners, user: identity, root: platform.Root}
	selected := map[string]bool{}
	for _, directory := range directories {
		resolved, entry, present, err := walker.resolve(ctx, directory)
		if err != nil {
			return nil, nil, err
		}
		if !present || !entry.Dir {
			continue
		}
		entries, cached := owners.dirs[resolved]
		if !cached {
			entries, _, err = platform.Files.ReadDir(ctx, resolved)
			if err != nil {
				return nil, nil, fmt.Errorf("read %s: %w", resolved, err)
			}
			owners.dirs[resolved] = entries
		}
		for _, candidate := range entries {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			name := candidate.Name
			command := CmdNamespace + "/" + name
			if selected[name] || reserved[command] || capabilityNameError(name) != nil {
				continue
			}
			written := strings.TrimRight(directory, "/") + "/" + name
			_, target, runnable, err := walker.resolve(ctx, written)
			if err != nil {
				return nil, nil, err
			}
			if !runnable || target.Dir || !target.Mode.IsRegular() || !identity.executable(target) {
				continue
			}
			// An executable chosen by PATH shadows later commands even if
			// no package owns it. Mark it before looking up its version.
			selected[name] = true
			version, err := owners.version(ctx, written)
			if err != nil {
				var uncertain *ownershipUncertain
				if !errors.As(err, &uncertain) {
					return nil, nil, err
				}
				warnings = append(warnings, fmt.Sprintf("providesCommands%s: omit %s: %v", onPlatform(platform.Platform), name, err))
				continue
			}
			found[command] = version
		}
	}
	return found, warnings, ctx.Err()
}

// commandIdentity is the image user and its effective group set. The host
// builder's credentials never participate in image permission decisions.
type commandIdentity struct {
	uid    uint32
	groups map[uint32]bool
}

func (u commandIdentity) executable(entry ImageEntry) bool {
	if u.uid == 0 {
		return entry.Dir || entry.Mode.Perm()&0111 != 0
	}
	bit := fs.FileMode(0001)
	if entry.UID == u.uid {
		bit = 0100
	} else if u.groups[entry.GID] {
		bit = 0010
	}
	return entry.Mode.Perm()&bit != 0
}

func commandUser(ctx context.Context, files ImageFiles, user string) (commandIdentity, error) {
	identity := commandIdentity{groups: map[uint32]bool{0: true}}
	if user == "" {
		return identity, nil
	}
	userName, groupName, _ := strings.Cut(user, ":")
	// An empty group suffix overrides nothing, including supplementary
	// membership. Docker resolves app: the same way it resolves app.
	explicitGroup := groupName != ""
	uid, numericUser := commandID(userName)
	if userName == "" {
		return identity, fmt.Errorf("image user %q is not a user or user:group identity", user)
	}
	if explicitGroup && numericUser {
		if gid, numericGroup := commandID(groupName); numericGroup {
			return commandIdentity{uid: uid, groups: map[uint32]bool{gid: true}}, nil
		}
	}
	passwd, _, err := files.ReadFile(ctx, "/etc/passwd")
	if err != nil {
		return identity, fmt.Errorf("read /etc/passwd: %w", err)
	}
	matched := false
	login := ""
	for _, line := range strings.Split(string(passwd), "\n") {
		// Commented records cannot supply the primary group for a UID.
		if strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, ":")
		if len(fields) < 4 {
			continue
		}
		recordedUID, validUID := commandID(fields[2])
		if (numericUser && (!validUID || recordedUID != uid)) || (!numericUser && fields[0] != userName) {
			continue
		}
		gid, validGID := commandID(fields[3])
		if !validUID || !validGID {
			return identity, fmt.Errorf("image user %q has an invalid uid or gid in /etc/passwd", userName)
		}
		identity.uid, identity.groups = recordedUID, map[uint32]bool{gid: true}
		login, matched = fields[0], true
		break
	}
	if !matched {
		if !numericUser {
			return identity, fmt.Errorf("image user %q is absent from /etc/passwd; use an existing user or numeric uid:gid for command discovery", userName)
		}
		identity.uid = uid
	}
	if explicitGroup {
		if gid, numericGroup := commandID(groupName); numericGroup {
			identity.groups = map[uint32]bool{gid: true}
			return identity, nil
		}
	}
	group, _, err := files.ReadFile(ctx, "/etc/group")
	if err != nil {
		return identity, fmt.Errorf("read /etc/group: %w", err)
	}
	for _, line := range strings.Split(string(group), "\n") {
		// Membership in a commented group grants no execute permission.
		if strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, ":")
		if len(fields) < 4 {
			continue
		}
		gid, valid := commandID(fields[2])
		if explicitGroup && fields[0] == groupName {
			if !valid {
				return identity, fmt.Errorf("image group %q has an invalid gid in /etc/group", groupName)
			}
			identity.groups = map[uint32]bool{gid: true}
			return identity, nil
		}
		if !explicitGroup && login != "" && valid && slices.Contains(strings.Split(fields[3], ","), login) {
			identity.groups[gid] = true
		}
	}
	if explicitGroup {
		return identity, fmt.Errorf("image group %q is absent from /etc/group", groupName)
	}
	return identity, ctx.Err()
}

func commandID(value string) (uint32, bool) {
	if value == "" || strings.IndexFunc(value, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return 0, false
	}
	id, err := strconv.ParseUint(value, 10, 32)
	return uint32(id), err == nil
}

type commandWalker struct {
	owners *fileOwners
	user   commandIdentity
	root   ImageEntry
}

// resolve follows every link while checking each traversed directory.
// It does not clean paths in advance, since link/../file means the parent
// of the link's target. Missing or inaccessible paths simply cannot supply
// a command; actual image read failures remain errors.
func (w commandWalker) resolve(ctx context.Context, name string) (string, ImageEntry, bool, error) {
	pending := strings.Split(name, "/")
	resolved := "/"
	entry := w.root
	links := 0
	for len(pending) > 0 {
		if err := ctx.Err(); err != nil {
			return "", ImageEntry{}, false, err
		}
		part := pending[0]
		pending = pending[1:]
		if !entry.Dir || !w.user.executable(entry) {
			return "", ImageEntry{}, false, nil
		}
		switch part {
		case "", ".":
			continue
		case "..":
			resolved = path.Dir(resolved)
			if resolved == "/" {
				entry = w.root
				continue
			}
			var present bool
			var err error
			entry, present, err = w.owners.entry(ctx, resolved)
			if err != nil || !present {
				return "", ImageEntry{}, false, err
			}
			continue
		}
		candidate := path.Join(resolved, part)
		next, present, err := w.owners.entry(ctx, candidate)
		if err != nil || !present {
			return "", ImageEntry{}, false, err
		}
		if next.Link != "" {
			links++
			if links > maxProvidesFromLinks {
				return "", ImageEntry{}, false, nil
			}
			if path.IsAbs(next.Link) {
				resolved = "/"
				entry = w.root
			}
			pending = append(strings.Split(next.Link, "/"), pending...)
			continue
		}
		resolved, entry = candidate, next
	}
	if entry.Dir && !w.user.executable(entry) {
		return "", ImageEntry{}, false, nil
	}
	return resolved, entry, true, nil
}
