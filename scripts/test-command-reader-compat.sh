#!/bin/sh
# Current publishing code and released readers need separate modules: MVS or a
# local replace must not let the reader accidentally use the producer's parser.
set -eu
export GOWORK=off
cd "$(dirname "$0")/.."
library_root=$(pwd -P)
compat_dir=$(mktemp -d)
trap 'rm -rf "$compat_dir"' EXIT HUP INT TERM

mkdir "$compat_dir/descriptors"
go build -mod=readonly -o "$compat_dir/producer" ./scripts/testdata/command-reader/producer
"$compat_dir/producer" "$compat_dir/descriptors"

for release in v3.0.0-m.13 v3.0.0-m.14; do
  reader_dir="$compat_dir/$release"
  mkdir "$reader_dir"
  cp "$library_root/scripts/testdata/command-reader/reader/reader_test.go" "$reader_dir/"
  (
    cd "$reader_dir"
    go mod init example.com/kit-released-reader
    go mod edit "-require=github.com/docker/sandbox-kit-spec/v3@$release"
    go mod tidy
    selected=$(go list -m -f '{{.Version}}{{if .Replace}} replacement={{.Replace.Path}}{{end}}' github.com/docker/sandbox-kit-spec/v3)
    if [ "$selected" != "$release" ]; then
      printf 'released reader must use %s without a replacement; selected %s\n' "$release" "$selected" >&2
      exit 1
    fi
    printf 'Checking published commands and package namespaces with reader %s\n' "$release"
    KIT_READER_DESCRIPTOR_DIR="$compat_dir/descriptors" go test -mod=readonly -v ./...
  )
done
