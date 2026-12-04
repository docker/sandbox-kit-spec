package spec

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// commandImage adds permission and identity facts to the existing package
// fixtures. Each override names the entry itself, including symbolic links.
type commandImage struct {
	fakeImage
	metadata map[string]ImageEntry
	fail     string
}

func (f commandImage) ReadFile(ctx context.Context, name string) ([]byte, bool, error) {
	if name == f.fail {
		return nil, false, errors.New("image read failed")
	}
	return f.fakeImage.ReadFile(ctx, name)
}

func (f commandImage) ReadDir(ctx context.Context, name string) ([]ImageEntry, bool, error) {
	if name == f.fail {
		return nil, false, errors.New("image read failed")
	}
	entries, present, err := f.fakeImage.ReadDir(ctx, name)
	for i := range entries {
		entry := &entries[i]
		entry.Mode = 0755
		if entry.Dir {
			entry.Mode |= fs.ModeDir
		}
		if entry.Link != "" {
			entry.Mode |= fs.ModeSymlink
		}
		if metadata, ok := f.metadata[strings.TrimRight(name, "/")+"/"+entry.Name]; ok {
			entry.Mode, entry.UID, entry.GID = metadata.Mode, metadata.UID, metadata.GID
		}
	}
	return entries, present, err
}

func commandDebian() commandImage {
	return commandImage{fakeImage: debianImage(), metadata: map[string]ImageEntry{}}
}

func commandPlatforms(images ...ImageFiles) []CommandPlatform {
	var result []CommandPlatform
	for _, image := range images {
		result = append(result, CommandPlatform{PlatformFiles: PlatformFiles{Platform: "linux/arm64", Files: image}, Path: "/usr/local/bin:/usr/bin:/bin", Root: ImageEntry{Dir: true, Mode: fs.ModeDir | 0755}})
	}
	return result
}

func TestDiscoverCommandProvidesDebian(t *testing.T) {
	image := commandDebian()
	image.fakeImage["/usr/local/bin/ssh"] = "shadow"
	image.fakeImage["/usr/bin/noexec"] = "data"
	image.fakeImage[DpkgInfoDir+"/bash.list"] += "/usr/bin/noexec\n"
	image.metadata["/usr/bin/noexec"] = ImageEntry{Mode: 0644}
	image.fakeImage["/usr/bin/UPPER"] = "elf"
	got, err := DiscoverCommandProvides(context.Background(), commandPlatforms(image), []string{"com.docker.kit.cmd/bash"})
	require.NoError(t, err)
	require.Equal(t, []string{"com.docker.kit.cmd/awk@1.3.4", "com.docker.kit.cmd/mawk@1.3.4", "com.docker.kit.cmd/python3.14@3.14.10", "com.docker.kit.cmd/python3@3.14.10"}, got.Provides)
	require.Contains(t, strings.Join(got.Warnings, "\n"), "omit ssh")
	require.Contains(t, strings.Join(got.Warnings, "\n"), "omit claude")
	require.Contains(t, strings.Join(got.Warnings, "\n"), "omit pre")
	require.NotContains(t, strings.Join(got.Provides, "\n"), "deb/")
}

func TestDiscoverCommandProvidesApk(t *testing.T) {
	image := commandImage{fakeImage: fakeImage{
		ApkInstalledPath: "P:busybox\nV:1.37.0-r20\nF:bin\nR:busybox\n\nP:python3\nV:3.12.12-r0\nF:usr/bin\nR:python3\nR:python3.12\n",
		"/bin/busybox":   "elf", "/bin/sh": "-> busybox", "/bin/tar": "-> busybox",
		"/usr/bin/python3": "-> python3.12", "/usr/bin/python3.12": "elf",
	}}
	got, err := DiscoverCommandProvides(context.Background(), commandPlatforms(image), nil)
	require.NoError(t, err)
	require.Equal(t, []string{"com.docker.kit.cmd/busybox@1.37.0", "com.docker.kit.cmd/python3.12@3.12.12", "com.docker.kit.cmd/python3@3.12.12", "com.docker.kit.cmd/sh@1.37.0", "com.docker.kit.cmd/tar@1.37.0"}, got.Provides)
	require.Empty(t, got.Warnings)
}

func TestDiscoverCommandProvidesSeparatesSemanticNames(t *testing.T) {
	image := commandDebian()
	image.fakeImage[DpkgStatusPath] += "\nPackage: openssl\nStatus: install ok installed\nVersion: 3.5.7-1\n"
	image.fakeImage[DpkgInfoDir+"/openssl.list"] = "/usr/bin/openssl\n"
	image.fakeImage["/usr/bin/openssl"] = "elf"

	got, err := DiscoverCommandProvides(t.Context(), commandPlatforms(image), []string{"openssl", "com.docker.kit/bash"})
	require.NoError(t, err)
	require.Contains(t, got.Provides, "com.docker.kit.cmd/openssl@3.5.7", "the shared-runtime contract does not reserve the command name")
	require.Contains(t, got.Provides, "com.docker.kit.cmd/bash@5.2.37")

	got, err = DiscoverCommandProvides(t.Context(), commandPlatforms(image), []string{"openssl", "com.docker.kit.cmd/openssl"})
	require.NoError(t, err)
	require.NotContains(t, got.Provides, "com.docker.kit.cmd/openssl@3.5.7", "an explicit command declaration retains its chosen version")
	require.Contains(t, got.Provides, "com.docker.kit.cmd/bash@5.2.37")
}

func TestDiscoverCommandProvidesPermissions(t *testing.T) {
	for name, tc := range map[string]struct {
		user      string
		mode      fs.FileMode
		uid, gid  uint32
		passwd    string
		group     string
		available bool
	}{
		"root needs execution":                  {mode: 0644},
		"root any execution":                    {mode: 0010, available: true},
		"numeric owner":                         {user: "1000:2000", mode: 0100, uid: 1000, available: true},
		"owner lacks execution despite group":   {user: "1000:2000", mode: 0010, uid: 1000, gid: 2000},
		"numeric group":                         {user: "1000:2000", mode: 0010, gid: 2000, available: true},
		"other user":                            {user: "1000:2000", mode: 0001, available: true},
		"named user":                            {user: "app", mode: 0100, uid: 1000, passwd: "app:x:1000:1000::/:/bin/sh\n", available: true},
		"numeric uid primary group":             {user: "1000", mode: 0010, gid: 2000, passwd: "app:x:1000:2000::/:/bin/sh\n", available: true},
		"supplementary group":                   {user: "app", mode: 0010, gid: 2000, passwd: "app:x:1000:1000::/:/bin/sh\n", group: "tools:x:2000:app\n", available: true},
		"explicit group replaces supplementary": {user: "app:3000", mode: 0010, gid: 2000, passwd: "app:x:1000:1000::/:/bin/sh\n", group: "tools:x:2000:app\n"},
		"named group":                           {user: "1000:tools", mode: 0010, gid: 2000, group: "tools:x:2000:\n", available: true},
	} {
		t.Run(name, func(t *testing.T) {
			image := commandDebian()
			image.fakeImage["/etc/passwd"], image.fakeImage["/etc/group"] = tc.passwd, tc.group
			image.metadata["/usr/bin/ssh"] = ImageEntry{Mode: tc.mode, UID: tc.uid, GID: tc.gid}
			platforms := commandPlatforms(image)
			platforms[0].User = tc.user
			got, err := DiscoverCommandProvides(context.Background(), platforms, nil)
			require.NoError(t, err)
			require.Equal(t, tc.available, slices.Contains(got.Provides, "com.docker.kit.cmd/ssh@10.0"))
		})
	}
}

func TestDiscoverCommandProvidesEmptyGroupSuffix(t *testing.T) {
	for _, user := range []string{"app:", "1000:"} {
		t.Run(user, func(t *testing.T) {
			image := commandDebian()
			image.fakeImage["/etc/passwd"] = "app:x:1000:3000::/:/bin/sh\n"
			image.fakeImage["/etc/group"] = "tools:x:2000:app\n"
			image.metadata["/usr/bin/ssh"] = ImageEntry{Mode: 0010, GID: 2000}
			platforms := commandPlatforms(image)
			platforms[0].User = user
			got, err := DiscoverCommandProvides(t.Context(), platforms, nil)
			require.NoError(t, err)
			require.Contains(t, got.Provides, "com.docker.kit.cmd/ssh@10.0", "an empty suffix retains supplementary membership")

			image.metadata["/usr/bin/ssh"] = ImageEntry{Mode: 0010, GID: 3000}
			got, err = DiscoverCommandProvides(t.Context(), platforms, nil)
			require.NoError(t, err)
			require.Contains(t, got.Provides, "com.docker.kit.cmd/ssh@10.0", "an empty suffix retains the passwd primary group")
		})
	}
}

func TestDiscoverCommandProvidesIgnoresCommentedAccounts(t *testing.T) {
	for name, tc := range map[string]struct {
		user, passwd, group string
		gid                 uint32
		available           bool
	}{
		"commented primary group grants nothing": {
			user: "1000", passwd: "#old:x:1000:2000::/home/old:/bin/sh\napp:x:1000:3000::/:/bin/sh\n",
			gid: 2000,
		},
		"real primary group after comment": {
			user: "1000", passwd: "#old:x:1000:2000::/home/old:/bin/sh\napp:x:1000:3000::/:/bin/sh\n",
			gid: 3000, available: true,
		},
		"commented supplementary group grants nothing": {
			user: "app", passwd: "app:x:1000:3000::/:/bin/sh\n", group: "#tools:x:2000:app\n",
			gid: 2000,
		},
	} {
		t.Run(name, func(t *testing.T) {
			image := commandDebian()
			image.fakeImage["/etc/passwd"], image.fakeImage["/etc/group"] = tc.passwd, tc.group
			image.metadata["/usr/bin/ssh"] = ImageEntry{Mode: 0010, GID: tc.gid}
			platforms := commandPlatforms(image)
			platforms[0].User = tc.user
			got, err := DiscoverCommandProvides(t.Context(), platforms, nil)
			require.NoError(t, err)
			require.Equal(t, tc.available, slices.Contains(got.Provides, "com.docker.kit.cmd/ssh@10.0"))
		})
	}
}

// The earlier command resolves through these unowned links to a different
// package than the later PATH entry, making wrong precedence observable.
func addCommandLinkChain(image fakeImage, start, target string, links int) {
	for i := links - 1; i >= 0; i-- {
		name := start
		if i > 0 {
			name = "/opt/command-links/" + strconv.Itoa(i)
		}
		image[name] = "-> " + target
		target = name
	}
}

func TestDiscoverCommandProvidesSymlinkLookupLimit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		links   int
		cycle   bool
		version string
	}{
		{name: "seventeen links preserve earlier PATH command", links: 17, version: "5.2.37"},
		{name: "forty links preserve earlier PATH command", links: 40, version: "5.2.37"},
		{name: "forty-one links leave the later command", links: 41, version: "10.0"},
		{name: "cycle leaves the later command", links: 2, cycle: true, version: "10.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			image := commandDebian()
			target := "/usr/bin/bash"
			if tc.cycle {
				target = "/usr/local/bin/ssh"
			}
			addCommandLinkChain(image.fakeImage, "/usr/local/bin/ssh", target, tc.links)
			got, err := DiscoverCommandProvides(t.Context(), commandPlatforms(image), nil)
			require.NoError(t, err)
			var commands []string
			for _, entry := range got.Provides {
				if strings.HasPrefix(entry, "com.docker.kit.cmd/ssh@") {
					commands = append(commands, entry)
				}
			}
			require.Equal(t, []string{"com.docker.kit.cmd/ssh@" + tc.version}, commands)
		})
	}
}

func TestDiscoverCommandProvidesDirectorySymlinkLookupLimit(t *testing.T) {
	for _, links := range []int{17, 40, 41} {
		t.Run(strconv.Itoa(links), func(t *testing.T) {
			image := commandDebian()
			image.fakeImage["/opt/early/ssh"] = "elf"
			image.fakeImage[DpkgInfoDir+"/bash.list"] += "/opt/early/ssh\n"
			addCommandLinkChain(image.fakeImage, "/opt/command-directory", "/opt/early", links)
			platforms := commandPlatforms(image)
			platforms[0].Path = "/opt/command-directory:/usr/bin"
			got, err := DiscoverCommandProvides(t.Context(), platforms, nil)
			require.NoError(t, err)
			version := "5.2.37"
			if links > 40 {
				version = "10.0"
			}
			require.Contains(t, got.Provides, "com.docker.kit.cmd/ssh@"+version)
		})
	}
}

func TestDiscoverCommandProvidesPathSearch(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate    func(commandImage)
		user      string
		available bool
	}{
		"unowned executable shadows": {mutate: func(image commandImage) { image.fakeImage["/usr/local/bin/ssh"] = "elf" }},
		"nonexecutable does not shadow": {mutate: func(image commandImage) {
			image.fakeImage["/usr/local/bin/ssh"] = "data"
			image.metadata["/usr/local/bin/ssh"] = ImageEntry{Mode: 0644}
		}, available: true},
		"device does not supply command": {mutate: func(image commandImage) { image.metadata["/usr/bin/ssh"] = ImageEntry{Mode: fs.ModeDevice | 0755} }},
		"linked directory without traversal": {user: "1000:1000", mutate: func(image commandImage) {
			image.fakeImage["/usr/local/bin"] = "-> /private/bin"
			image.fakeImage["/private/bin/ssh"] = "elf"
			image.metadata["/private"] = ImageEntry{Mode: fs.ModeDir | 0700}
		}, available: true},
		"parent without traversal": {user: "1000:1000", mutate: func(image commandImage) { image.metadata["/usr"] = ImageEntry{Mode: fs.ModeDir | 0700} }},
		"file target without execution": {mutate: func(image commandImage) {
			image.fakeImage["/usr/bin/ssh"] = "-> /private/ssh"
			image.fakeImage["/private/ssh"] = "data"
			image.metadata["/private/ssh"] = ImageEntry{Mode: 0644}
		}},
		"owned symlink version": {mutate: func(image commandImage) {
			image.fakeImage["/usr/bin/ssh"] = "-> /usr/bin/bash"
		}, available: true},
	} {
		t.Run(name, func(t *testing.T) {
			image := commandDebian()
			tc.mutate(image)
			platforms := commandPlatforms(image)
			platforms[0].User = tc.user
			got, err := DiscoverCommandProvides(context.Background(), platforms, nil)
			require.NoError(t, err)
			require.Equal(t, tc.available, slices.Contains(got.Provides, "com.docker.kit.cmd/ssh@10.0"), "%v", got)
		})
	}
}

func TestDiscoverCommandProvidesAcrossPlatforms(t *testing.T) {
	arm, amd := commandDebian(), commandDebian()
	amd.fakeImage[DpkgStatusPath] = strings.ReplaceAll(amd.fakeImage[DpkgStatusPath], "1:10.0p1-7+deb13u4+dhi3", "1:10.1p1-1")
	delete(amd.fakeImage, "/usr/bin/bash")
	got, err := DiscoverCommandProvides(context.Background(), commandPlatforms(arm, amd), nil)
	require.NoError(t, err)
	require.NotContains(t, got.Provides, "com.docker.kit.cmd/ssh@10.0")
	require.NotContains(t, got.Provides, "com.docker.kit.cmd/ssh@10.1")
	require.NotContains(t, got.Provides, "com.docker.kit.cmd/bash@5.2.37")
	require.Contains(t, got.Provides, "com.docker.kit.cmd/awk@1.3.4")
	require.Contains(t, strings.Join(got.Warnings, "\n"), "omit com.docker.kit.cmd/ssh because")
	require.Contains(t, strings.Join(got.Warnings, "\n"), "omit com.docker.kit.cmd/bash because")
}

func TestDiscoverCommandProvidesUncertainOwners(t *testing.T) {
	image := commandDebian()
	image.fakeImage[DpkgInfoDir+"/libfoo:arm64.list"] += "/usr/bin/ssh\n"
	image.fakeImage[DpkgInfoDir+"/gone.list"] += "/usr/bin/gone\n"
	image.fakeImage["/usr/bin/gone"] = "elf"
	got, err := DiscoverCommandProvides(context.Background(), commandPlatforms(image), nil)
	require.NoError(t, err)
	require.NotContains(t, got.Provides, "com.docker.kit.cmd/ssh@10.0")
	require.Contains(t, strings.Join(got.Warnings, "\n"), "listed by deb/libfoo and deb/openssh-client")
	require.Contains(t, strings.Join(got.Warnings, "\n"), "omit gone")
}

func TestDiscoverCommandProvidesRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		path, user string
		fail       string
		want       string
	}{
		"relative path":                {path: "bin:/usr/bin", want: "not absolute"},
		"empty path component":         {path: "/usr/bin:", want: "not absolute"},
		"unknown user":                 {path: "/usr/bin", user: "missing", want: "absent from /etc/passwd"},
		"unknown group":                {path: "/usr/bin", user: "1000:missing", want: "absent from /etc/group"},
		"root read error":              {path: "/usr/bin", fail: "/", want: "image read failed"},
		"database read error":          {path: "/usr/bin", fail: DpkgStatusPath, want: "image read failed"},
		"list read error":              {path: "/usr/bin", fail: DpkgInfoDir + "/bash.list", want: "image read failed"},
		"command directory read error": {path: "/usr/bin", fail: "/usr/bin", want: "image read failed"},
		"identity read error":          {path: "/usr/bin", user: "app", fail: "/etc/passwd", want: "image read failed"},
	} {
		t.Run(name, func(t *testing.T) {
			image := commandDebian()
			image.fail = tc.fail
			platforms := commandPlatforms(image)
			platforms[0].Path, platforms[0].User = tc.path, tc.user
			_, err := DiscoverCommandProvides(context.Background(), platforms, nil)
			require.ErrorContains(t, err, tc.want)
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := DiscoverCommandProvides(ctx, commandPlatforms(commandDebian()), nil)
	require.ErrorIs(t, err, context.Canceled)
	_, err = DiscoverCommandProvides(context.Background(), nil, nil)
	require.ErrorContains(t, err, "no filesystem")
	_, err = DiscoverCommandProvides(context.Background(), commandPlatforms(nil), nil)
	require.ErrorContains(t, err, "no filesystem")
	_, err = DiscoverCommandProvides(context.Background(), commandPlatforms(commandImage{fakeImage: fakeImage{"/bin/x": "elf"}}), nil)
	require.ErrorContains(t, err, "neither")
}

func TestDiscoverCommandProvidesEmptyPath(t *testing.T) {
	platforms := commandPlatforms(commandImage{fakeImage: fakeImage{}})
	platforms[0].Path = ""
	got, err := DiscoverCommandProvides(context.Background(), platforms, nil)
	require.NoError(t, err)
	require.Empty(t, got.Provides)
	require.Contains(t, strings.Join(got.Warnings, "\n"), "PATH is empty")
}

func TestDiscoverCommandProvidesRootPermissions(t *testing.T) {
	platforms := commandPlatforms(commandDebian())
	platforms[0].User = "1000:1000"
	platforms[0].Root.Mode = fs.ModeDir | 0700
	got, err := DiscoverCommandProvides(context.Background(), platforms, nil)
	require.NoError(t, err)
	require.Empty(t, got.Provides)
	platforms[0].Root = ImageEntry{}
	_, err = DiscoverCommandProvides(context.Background(), platforms, nil)
	require.ErrorContains(t, err, "root directory metadata is missing")
}
