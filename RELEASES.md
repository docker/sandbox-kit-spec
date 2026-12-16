# Releases

Several version axes move independently in this repository; confusing them
is the main hazard. This page says what each one means and what forces it
to change. Schema-3 frontend releases and the Go module major share the
`v3.*` git tag namespace: the module path is
`github.com/docker/sandbox-kit-spec/v3`.

## Version axes

| Axis | Where it lives | Moves when |
|---|---|---|
| Module / schema-3 release | git tags `v3.X.Y` (+ Hub `docker/sandbox-kit:3.X.Y`) | A publish of the Go packages (`spec`, `resolve`, `assemble`, `fetch`, `tck`), the schema-3 BuildKit frontend, and `kit-tck` binaries |
| Schema version | `spec.SchemaVersion`, the descriptor's `schemaVersion: "3"` | The descriptor grammar changes shape incompatibly |
| Capability version | the `@N` in `com.docker.sandbox/<name>@N` | That capability's config schema or observable behavior changes after it has shipped, subject to the draft-stage exception below |
| Frontend floating tag | `docker/sandbox-kit:3` | Before stable v3, an explicitly promoted milestone; after stable v3 begins, the highest stable schema-3 frontend release |

A kit's own `version:` and its `provides` entries are a further axis, but
they belong to kit authors rather than to this repository;
[SPEC-v3 §5.2](docs/spec/SPEC-v3.md#52-versions) governs them.

`v3.*` git tags **are** Go module versions for
`github.com/docker/sandbox-kit-spec/v3`. Consumers import packages as
`github.com/docker/sandbox-kit-spec/v3/spec` (and siblings) and resolve
them with `go get github.com/docker/sandbox-kit-spec/v3@v3.X.Y`. The same
tag also publishes the frontend image and attaches `kit-tck` release
assets.

## Module tags

Tag when the Go packages (and the matching frontend / `kit-tck` release)
should be consumable at a new version:
`git tag -a v3.X.Y && git push origin v3.X.Y`. Prefer annotated tags.
Pre-release suffixes (`v3.0.0-m.2`, `v3.0.0-rc.1`) are valid module
versions and trigger the release workflow without automatically moving
floating Hub `:3`. Before the first stable v3 release, maintainers may
explicitly promote a milestone as described below.

## Frontend Go module

`cmd/frontend/go.mod` isolates BuildKit and its containerd dependencies
from the public library. Its module path is
`github.com/docker/sandbox-kit-spec/v3/cmd/frontend`, preserving the
frontend's import path and access to the shared `internal/version`
package. `cmd/kit-tck` remains in the root library module and GoReleaser
continues building it there.

The frontend is distributed as an image, not as a separately tagged Go
module. Keep using root `v3.X.Y` tags to release the library, `kit-tck`,
and the frontend image together. Do not create `cmd/frontend/vX.Y.Z`
tags: the nested module is a repository build boundary, not a new release
axis. Installing `cmd/frontend` with `go install ...@version` from the
root module is no longer supported; build the image or build from a
repository checkout instead. The public library package paths and APIs,
including `assemble` and `fetch`, are unchanged.

The frontend's library requirement records a published baseline, while
`replace github.com/docker/sandbox-kit-spec/v3 => ../..` makes every
repository build use that checkout's library. Leave the replacement in
place for releases: it ensures a tag builds against its own library
without needing to publish or resolve the new library tag first. No
per-release dependency update or `go.work` is required. Optional local
workspace setup is documented in
[CONTRIBUTING.md](.github/CONTRIBUTING.md#building-and-testing).

## Schema version

`schemaVersion: "3"` names the generation of the descriptor grammar.
Decoding is strict ([SPEC-v3 §1.2](docs/spec/SPEC-v3.md#12-strict-decoding)),
in two passes with two mechanisms. The descriptor itself is YAML-decoded
with `KnownFields(true)` (`spec.Decode`), which rejects an unrecognized
top-level field. A capability's `config` survives that pass as a plain
map and is decoded per type later, with `DisallowUnknownFields`
(`spec.DecodeCapabilityConfig`), which rejects an unrecognized key in a
well-known type's config. Config for a type the reader does not know is
the exception at both steps — it stays an opaque map, which is what lets
third-party types travel.

For anything the grammar defines, then, the compatibility question is not
"would an old reader ignore this?" — it would not; it would refuse the
document.

What that buys is a grammar where a descriptor is either understood
completely or rejected loudly. What it costs is that **adding a field is
not free**: a descriptor using one cannot be read by a frontend or
runtime built before it. Adding a field to a capability's config moves
that capability's version, which is the fine-grained lever; moving
`schemaVersion` is for changes that lever cannot express — a top-level
field added, renamed, or removed, or a different meaning for one that
stays. An addition counts: strict decoding means an older reader refuses
a descriptor that uses it.

Moving it is expensive: the frontend image tag follows, every `#
syntax=docker/sandbox-kit:N` line in the wild points at the old one, and
`spec.SchemaVersion` gates decoding. Treat it as a new specification
document (`docs/spec/SPEC-v4.md`) rather than an edit to the current one.

## Capability versions

Each capability type addresses its config schema and observable behavior
by version, so **the version moves when that contract changes** — the rule
[SPEC-v3 §7](docs/spec/SPEC-v3.md#7-capabilities) states — and the old
version stays published: `network-policy@1` and `@2` both exist, and a
descriptor states one of them.

"Changes" is not only "gains a field an old runtime would reject on
decode". A field whose meaning, default, or permitted values change is
worse, because an old runtime accepts it and then enforces the wrong
policy — a silent misreading of a permission grant rather than a loud
failure. Both move the version.

A capability that has never appeared in a tagged release may still
change in place. Once shipped, the versioning rule applies, subject to
the draft-stage exception below.

The specification is currently an early draft. During this phase,
maintainers may approve in-place capability contract changes even when
the capability appeared in a milestone pre-release tag. Those tags do
not freeze the draft contracts: consumers need the matching draft
specification and implementation. A pull request making such a change
records the maintainer-approved exception and its compatibility impact.

The in-place `sbx@1` environment addition in
[issue #208](https://github.com/docker/sandbox-kit-spec/issues/208) uses
this exception, approved by maintainer @cdupuis's instruction to implement
the proposal. It adds runtime injection of workspace and sandbox identity,
including universal `IS_SANDBOX=1`, workspace absence semantics, stable
sandbox IDs, and create-time expansion and hook duties. The four names
are runtime-owned and override conflicting image defaults, Kit argument
exports, and explicit runtime or process environment inputs. Runtimes
that previously allowed these overrides or supplied only some values
need to change to match this draft. Descriptor fields, capability config,
and `schemaVersion` are unchanged.

The in-place removal of `resources@1`'s `gpu` field uses this exception,
approved by maintainer @cdupuis, who proposed making GPU a first-class
capability and removing the field from `resources@1`. GPU requests move to
`gpu@1`, which names the driver the image is built for and is permission
surface; the removed selector granted GPU access without approval. A
descriptor that sets `resources.gpu` no longer decodes, and Go consumers
reading `spec.Resources.GPU` no longer compile; they read `spec.GPUOf`
instead. `schemaVersion` is unchanged.

The in-place `agent-context@2` delivery addition in
[issue #878](https://github.com/docker/sbx-releases/issues/878) uses the
same exception, approved by maintainer @cdupuis. It adds
`config.delivery` with `progressive` as the omitted default and `inline`
as the alternative for mixin guidance. Consumed workload guidance stays
in the root profile. Older strict readers reject descriptors using the
new field; runtimes that previously loaded all `@2` mixin guidance inline
need the matching draft implementation, even when the field is omitted.
`agent-context@1` and `schemaVersion` are unchanged.

The authored-only `providesFrom` field
([SPEC-v3 §9.7](docs/spec/SPEC-v3.md#97-provides-stated-from-a-path))
is a top-level addition made in place under the same draft-stage
latitude, approved by maintainer @cdupuis's instruction to implement it.
Publishing replaces the field with ordinary `provides` entries and
drops it, so published descriptors keep their shape: readers of
published Kits, runtimes included, need no change. A frontend or other
reader of authored descriptors built before the field refuses a
descriptor that uses it. `schemaVersion` and every capability version
are unchanged.

The authored-only `providesCommands` field
([SPEC-v3 §9.8](docs/spec/SPEC-v3.md#98-provides-discovered-from-commands))
uses the same draft-stage exception, approved by maintainer @cdupuis's
instruction to implement automatic command discovery. Workloads opt in
to package-backed `com.docker.kit.cmd/<basename>` entries from the final
image. Authors can also use these names in `provides` and `providesFrom`.
Publishing drops the field and emits ordinary `provides`, preserving the
published shape. Older frontends reject authored descriptors using the
field. Published command names use the existing reverse-DNS grammar, so
readers of published descriptors need no namespace update. Bare names
retain their meaning and do not match `com.docker.kit.cmd/` names. Publish
command providers before migrating consumers; package inventory and
explicit library contracts retain their existing names. The earlier
untagged draft used the single-label `cmd/` namespace, which released
readers reject. That spelling is no longer accepted; migrate authored
command entries and rebuild draft artifacts using `com.docker.kit.cmd/`.
This changes no descriptor field or capability config.
`schemaVersion` and every capability version are unchanged.

The in-place `agent-skills@1` addition of `mode: off` and its new default
uses this exception, approved by maintainer @cdupuis's instruction to add
the mode at `@1`. Omitted modes previously requested `readonly`; they now
request no host sharing while retaining bundled-skill destinations. Old
runtimes reject explicit `off` and interpret omission as read-only, so
consumers need a matching draft runtime and library. Kits that need host
skills explicitly select `readonly` or `readwrite`.

The in-place `network-policy@1` clarification that the install and
runtime phases are exclusive uses this exception, pending maintainer
@cdupuis's approval. The page scoped the install lists to the install
phase but did not say whether the runtime lists already applied while
install hooks ran. During install, egress is now judged by the install
lists alone: a host only the runtime lists allow is refused, and runtime
`deny` entries do not apply. `@2` inherits the duty. Runtimes that
opened the runtime lists during install need to change; Kits whose
install hooks reached a host only their `runtime` block allows list it
under `install` as well. Descriptor fields, capability config, and
`schemaVersion` are unchanged.

The in-place `open-url@1` addition of sign-in callback delivery uses
this exception, approved by maintainer @cdupuis in review of
[pull request #283](https://github.com/docker/sandbox-kit-spec/pull/283).
A runtime now receives a native-app OAuth callback on the host's own
loopback port and hands it only to the workload that started the
sign-in. Descriptor fields, capability config, and `schemaVersion` are
unchanged. Runtimes built to the earlier page do not deliver callbacks,
so sign-in inside their sandboxes keeps failing as before. A runtime
that adopts the change delivers sign-in codes to sandboxes granted
`open-url@1` before it, without a new gate decision.

The exception ends with the first stable specification release. After
that, changes to shipped capability meanings, defaults, permitted
values, reconciliation, or persistent-state transitions require a new
capability version, and the old contract remains published.

A type's §7.1 instance key is part of that contract. Integrations may
store the key `spec.InstanceKeyOf` returns to recognize an entry across
compositions, so changing a shipped type's key space, the order of its
parts, or how they are normalized moves the version like any other
contract change, under the same draft-stage exception.

Adding a whole new capability type is additive and moves nothing.

## Frontend image

Pushing a `v3.X.Y` (or `v3.X.Y-rc.N`) tag runs the release workflow, which
publishes `docker/sandbox-kit:3.X.Y` and, when that tag is the highest
stable `v3.*.*` on the remote, also moves floating `docker/sandbox-kit:3`.
Main commits publish `docker/sandbox-kit:<short-sha>` only.

Before the first stable v3 release, maintainers may explicitly promote a
milestone frontend to `:3` so the examples' syntax reference can use the
current draft. Milestone release workflows do not do this automatically.
Once stable v3 releases begin, `:3` tracks the highest stable release;
pre-releases do not replace it. Pin a release tag for controlled upgrades
or a digest for exact content.

To publish by hand:

```sh
FRONTEND_PUSH_OK=1 task frontend:push FRONTEND_VERSION=3.0.0
# also move floating :3 (subject to the promotion policy above):
FRONTEND_PUSH_OK=1 FRONTEND_PROMOTE_MAJOR=1 \
  task frontend:push FRONTEND_VERSION=3.0.0
```

`FRONTEND_PUSH_OK` is a precondition, not decoration: these tags are the
syntax references descriptors resolve, so publishing is never one
forgotten flag away. Kits name the floating major in their `# syntax=`
line, so `:3` must keep building every descriptor of that generation —
rebuild and promote it under the policy above when Kits need a newer
frontend. During the draft, consumers need a matching draft frontend;
the approved compatibility exceptions are recorded above. After stable
v3 begins, never repoint it at a frontend that would reject an older v3
descriptor.

## Build stamps

Both binaries carry the tag they were built from and the commit beside
it, in `internal/version`. Neither can read git for itself — GoReleaser
links `kit-tck` from a tagged checkout, and the frontend is linked inside
a Docker build whose context excludes `.git` — so the values are handed
down as linker flags, from `{{.Version}}`/`{{.FullCommit}}` in
[.goreleaser.yaml](.goreleaser.yaml) and from the `VERSION` / `REVISION`
build args in [Dockerfile](Dockerfile). A build nobody stamped says
`dev`, which is what a local `docker build` or `task kit:dev` produces.

The stamp is a reflection of the module tag, not a fourth axis: nothing
here moves on its own. Where it shows up:

| Surface | Form |
|---|---|
| `kit-tck version`, report header, `--format json` | `3.0.0-m.5 (2f9a1c4e)`; the JSON envelope keeps `version` and `revision` apart |
| Frontend build progress | `[internal] load kit descriptor <file> · sandbox-kit 3.0.0-m.5 (2f9a1c4e)` |
| Every kit the frontend publishes | the `vnd.docker.sandbox.kit.built-by` annotation ([SPEC-v3 §9.3](docs/spec/SPEC-v3.md#93-annotations)) |

`frontend:push` stamps the same string it tags the image with, so a
frontend can never report a release it was not published as — the rule
kit tags already follow. Only `kit-tck` feeds its version to spec links,
and it passes the tag alone: a revision is not a ref, and a URL built
from one resolves to nothing.

## Capability catalog

Each module release publishes `capabilities.json` and
`capability-notes.md`. The catalog describes capability types present in
the tagged specification and their config schemas; it contains no
runtime implementation status. The notes list additions and changes
relative to the preceding release. The first release has no preceding
tag, so its notes describe the initial catalog.

Each catalog entry also carries a short Markdown description extracted
from the opening prose of its capability specification page. Relative
links in that prose point to the tagged specification. The description
explains the specification contract; it does not assert runtime support.

The catalog also records `shared_spec_sha256` for `SPEC-v3.md` and
`conformance_sha256` for `conformance.md`. Notes report changes to these
shared normative documents separately, including edits that leave every
capability page and schema unchanged. The initial catalog lists both
documents in that section.

Each entry's `schema_sha256` hashes its linked capability schema file.
`schema_contract_sha256` also fingerprints the descriptor's shared
validation context, that type's conditional mapping, and the local
schema fragments reachable through their `$ref` links. The shared
context includes rules around capability groups and descriptor-wide
rules, so such changes conservatively mark affected capability contracts
as changed. Release notes use the contract hash to detect schema changes
without treating an unrelated type's mapping as a change to every
capability.

For a local snapshot, pass the tag and its full commit SHA explicitly:

```sh
task release:capabilities RELEASE_TAG=v3.X.Y \
  RELEASE_REVISION=<full-commit-sha> [PREVIOUS_REF=v3.X.Z]
```

The output is written under ignored `dist/capabilities/`. Omitting
`PREVIOUS_REF` is appropriate for the first release. The release workflow
generates the same files from the tag, attaches both to the GitHub
release, includes them in `checksums.txt`, and places the notes in the
release description.

The `docker/docs` workflow `.github/workflows/sync-sandbox-kit-spec.yml`
checks daily and on manual dispatch for a published catalog. It downloads
and verifies the JSON against the release checksum, then vendors the
unchanged bytes as `data/sandbox_kit_capabilities.json`. Its draft pull
request changes only that catalog. The workflow uses the docs repository's
`GITHUB_TOKEN`, so no cross-repository GitHub App credentials are needed.
GitHub Actions must be permitted to create pull requests in `docker/docs`.
Generated pull requests are drafts until Docker Sandboxes adopts the
specification. Because pull requests created with `GITHUB_TOKEN` do not
trigger pull request workflows, a maintainer must close and reopen the
pull request to start CI.

A Hugo inline shortcode joins the catalog with docs-owned runtime support
and restrictions in `data/sandbox_kit_support.json`. It renders one
section per capability with its description, local and cloud support,
restrictions, and specification link. Newly listed types receive
`Not verified` status because the catalog does not establish runtime
support. Existing support claims remain owned by `docker/docs`; a known
support entry missing from the catalog requires human review rather than
being dropped.

## Conformance suites and releases

`task tck:runtime ADAPTER=<path>` judges a runtime through its adapter,
and `task tck:kit REF=<ref>` judges a published artifact; `task test:tck`
runs the same runtime suite against the repository's fake adapter, which
is how the suite itself is kept honest. All are versioned with the module
rather than separately — a release of the Go packages is also the release of the
conformance suites, and a suite that gains a check can fail a runtime
that passed the previous tag. That is intended: the check reflects a duty
the specification already stated.

## Refining GitHub release notes

After the release job publishes `kit-tck` and the frontend successfully,
its dependent notes workflow drafts and publishes user-facing notes with
Claude inside a Docker Sandbox. It uses GoReleaser's recorded
`previous_tag`, the tagged source, public PRs, prior release formats,
actual release assets, and registry evidence. It does not republish
binaries, move image tags, or send notifications.

The repository must have access to `ANTHROPIC_API_KEY`, plus the existing
organization `DOCKERPUBLICBOT_USERNAME` variable and
`DOCKERPUBLICBOT_READ_PAT` secret. The Docker token needs only Read scope
for `sbx login`; Docker Hub OIDC for image publication does not replace
this sandbox sign-in. Configure secrets through repository or organization
settings before enabling the workflow. The workflow fails clearly when a
required credential is missing. No write-scoped PAT is passed to Claude.

The generation job has a read-only GitHub token and prefetches evidence
before starting the sandbox. Only the agent workspace is mounted; the
original snapshot and helper stay outside it. Claude receives the
Anthropic credential through the sandbox's host-side secret store and
writes a draft plus a claim/evidence report. A fresh runner publishes
with `contents: write` only after deterministic validation and a fresh
release/body/status/tag comparison. Concurrent edits or unresolved
evidence gaps fail the notes job without undoing the successful release.
The GitHub update is not atomic; a final read verifies the published body.

For an existing tag, run **release notes** from Actions with `tag` set
explicitly. `publish` defaults to false: inspect the baseline, draft,
evidence report, and diff artifacts first. Set `publish` to true to
publish on a subsequent run; it always takes a new snapshot and drafts
again. If the existing body has no compare link, supply `base` from that
release's GoReleaser metadata rather than guessing. Artifacts are retained
for 14 days, including available diagnostics on failure. Correct a missing
secret or evidence problem and rerun notes alone; the release job and its
asset/image publication do not need rerunning.

The workflow resolves the latest stable public Linux `sbx` release each
time it runs; the Claude template remains pinned. Local helper tests run
with `python3 scripts/test-release-notes.py`. Full sandbox and Claude
execution needs KVM and real credentials on a hosted runner; it cannot
run inside a sandbox without nested virtualization.
