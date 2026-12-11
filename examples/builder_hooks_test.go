package examples_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/docker/sandbox-kit-spec/v3/spec"
	"github.com/stretchr/testify/require"
)

func TestBuilderCacheReset(t *testing.T) {
	for _, metadata := range []bool{false, true} {
		name := "without saved client configuration"
		if metadata {
			name = "with saved client configuration"
		}
		t.Run(name, func(t *testing.T) {
			f := newBuilderFixture(t)
			f.seedCache(t, "old cache")
			if metadata {
				writeExampleFixture(t, filepath.Join(f.state, "client"), "sbx-builder", 0o644)
			}
			f.run(t, f.install, "docker is unavailable", false)
			require.FileExists(t, f.pending)
			f.run(t, f.startup, "", false)
			f.requireCache(t, "fresh cache")
			require.NoFileExists(t, f.pending)
			require.FileExists(t, filepath.Join(f.state, "trusted"))

			f.seedCache(t, "new cache")
			f.run(t, f.startup, "", false)
			f.requireCache(t, "new cache")

			f.run(t, f.install, "docker is unavailable", false)
			f.run(t, f.startup, "", false)
			f.requireCache(t, "fresh cache")
		})
	}
}

func TestBuilderResetRetriesAfterFailure(t *testing.T) {
	for _, failure := range []string{"container ls", "container rm", "volume ls", "volume rm", "buildx create", "cp"} {
		t.Run(failure, func(t *testing.T) {
			f := newBuilderFixture(t)
			f.seedCache(t, "old cache")
			f.run(t, f.install, "", false)
			f.run(t, f.startup, failure, true)
			require.FileExists(t, f.pending)
			f.run(t, f.startup, "", false)
			f.requireCache(t, "fresh cache")
			require.NoFileExists(t, f.pending)
			require.FileExists(t, filepath.Join(f.state, "trusted"))
		})
	}
}

func TestBuilderBootstrapsWithoutContainer(t *testing.T) {
	f := newBuilderFixture(t)
	f.seedCache(t, "preserved cache")
	writeExampleFixture(t, filepath.Join(f.state, "client"), "sbx-builder", 0o644)
	require.NoError(t, os.Remove(filepath.Join(f.state, "containers", "buildx_buildkit_sbx-builder0")))
	f.run(t, f.startup, "", false)
	f.requireCache(t, "preserved cache")
	require.FileExists(t, filepath.Join(f.state, "containers", "buildx_buildkit_sbx-builder0"))
	require.FileExists(t, filepath.Join(f.state, "trusted"))
}

type builderFixture struct {
	root, state, pending string
	install, startup     spec.CommandLine
}

func newBuilderFixture(t *testing.T) builderFixture {
	t.Helper()
	lifecycle, err := spec.LifecycleOf(exampleDescriptor(t, "builder").Capabilities)
	require.NoError(t, err)
	require.NotNil(t, lifecycle)
	require.Len(t, lifecycle.Install, 1)
	require.NotEmpty(t, lifecycle.Startup)
	root := t.TempDir()
	f := builderFixture{
		root: root, state: filepath.Join(root, "docker"),
		pending: filepath.Join(root, "home", ".config", "buildkit", "reset-pending"),
		install: lifecycle.Install[0].Command,
		startup: lifecycle.Startup[len(lifecycle.Startup)-1].Command,
	}
	writeExampleFixture(t, filepath.Join(root, "proxy-ca.crt"), "proxy CA", 0o644)
	writeExampleFixture(t, filepath.Join(root, "ca-certificates.crt"), "system trust", 0o644)
	writeExampleFixture(t, filepath.Join(f.state, "containers", "buildx_buildkit_sbx-builder00"), "other container", 0o644)
	writeExampleFixture(t, filepath.Join(f.state, "volumes", "buildx_buildkit_sbx-builder0_state-other", "cache"), "other cache", 0o644)
	writeExampleFixture(t, filepath.Join(root, "bin", "docker"), builderDockerFixture, 0o755)
	return f
}

func (f builderFixture) seedCache(t *testing.T, value string) {
	t.Helper()
	writeExampleFixture(t, filepath.Join(f.state, "containers", "buildx_buildkit_sbx-builder0"), "builder", 0o644)
	writeExampleFixture(t, filepath.Join(f.state, "volumes", "buildx_buildkit_sbx-builder0_state", "cache"), value, 0o644)
}

func (f builderFixture) requireCache(t *testing.T, value string) {
	t.Helper()
	for path, want := range map[string]string{
		"volumes/buildx_buildkit_sbx-builder0_state/cache":       value,
		"containers/buildx_buildkit_sbx-builder00":               "other container",
		"volumes/buildx_buildkit_sbx-builder0_state-other/cache": "other cache",
	} {
		got, err := os.ReadFile(filepath.Join(f.state, path))
		require.NoError(t, err)
		require.Equal(t, want, string(got), path)
	}
}

func (f builderFixture) run(t *testing.T, command spec.CommandLine, failure string, wantError bool) {
	t.Helper()
	replacer := strings.NewReplacer(
		"/home/agent", filepath.Join(f.root, "home"),
		"/usr/local/share/ca-certificates/proxy-ca.crt", filepath.Join(f.root, "proxy-ca.crt"),
		"/etc/ssl/certs/ca-certificates.crt", filepath.Join(f.root, "ca-certificates.crt"),
		"${{ kit.args.buildkitExpose }}", "false",
		"${{ kit.args.buildkitPort }}", "3330",
	)
	argv := make([]string, len(command))
	for i, arg := range command {
		argv[i] = replacer.Replace(arg)
	}
	_, stderr, err := runExampleCommand(t, []string{
		"PATH=" + filepath.Join(f.root, "bin") + string(os.PathListSeparator) + os.Getenv("PATH"),
		"MOCK_DOCKER_STATE=" + f.state,
		"MOCK_DOCKER_FAIL=" + failure,
	}, "", argv...)
	if wantError {
		require.Error(t, err, stderr)
	} else {
		require.NoError(t, err, stderr)
	}
}

const builderDockerFixture = `#!/bin/sh
set -eu
state=$MOCK_DOCKER_STATE
command=$1
case "$1" in info|cp) ;; *) command="$1 $2" ;; esac
if [ "$command" = "${MOCK_DOCKER_FAIL:-}" ] || [ "${MOCK_DOCKER_FAIL:-}" = 'docker is unavailable' ]; then
  echo "Docker failed: $command" >&2
  exit 1
fi
case "$command" in
  info) ;;
  'container ls'|'volume ls')
    kind=$1
    shift 2
    pattern='.*'
    while [ "$#" -gt 0 ]; do
      case "$1" in --filter) shift; pattern=${1#name=} ;; esac
      shift
    done
    for path in "$state/""$kind"s/*; do
      [ -e "$path" ] || continue
      name=${path##*/}
      value=$name
      if [ "$kind" = container ]; then value=/$name; fi
      if printf '%s\n' "$value" | grep -Eq "$pattern"; then printf '%s\n' "$name"; fi
    done
    ;;
  'container rm')
    shift 2
    [ "$1" != --force ] || shift
    rm "$state/containers/$1"
    ;;
  'volume rm')
    [ ! -e "$state/containers/buildx_buildkit_sbx-builder0" ] || exit 1
    rm -r "$state/volumes/$3"
    ;;
  'buildx inspect')
    [ -f "$state/client" ]
    ;;
  'buildx create')
    name= node= bootstrap=false
    shift 2
    while [ "$#" -gt 0 ]; do
      case "$1" in
        --name) shift; name=$1 ;;
        --node) shift; node=$1 ;;
        --bootstrap) bootstrap=true ;;
      esac
      shift
    done
    [ -n "$name" ] && [ -n "$node" ] && [ "$bootstrap" = true ]
    printf '%s' "$name" > "$state/client"
    mkdir -p "$state/containers" "$state/volumes/buildx_buildkit_${node}_state"
    touch "$state/containers/buildx_buildkit_$node"
    cache="$state/volumes/buildx_buildkit_${node}_state/cache"
    [ -f "$cache" ] || printf '%s' 'fresh cache' > "$cache"
    ;;
  cp)
    container=${3%%:*}
    [ -f "$state/containers/$container" ]
    cp "$2" "$state/trusted"
    ;;
  *) echo "Unsupported Docker command: $*" >&2; exit 1 ;;
esac
`
