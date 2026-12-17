# Conformance

This document specifies how a runtime demonstrates that it implements
[SPEC-v3](SPEC-v3.md) and the [capability pages](capabilities/com.docker.sandbox/).

The key words **MUST**, **MUST NOT**, **SHOULD**, and **MAY** are to be
interpreted as in RFC 2119.

Conformance has two halves, and they are independent. A Kit is judged
against the artifact rules; a runtime is judged against the behavior its
capability pages require. A runtime that consumes Kits it did not build is
still responsible only for the second.

## 1. Kit conformance

An artifact conforms when it satisfies [§9](SPEC-v3.md#9-publishing) and
[§10](SPEC-v3.md#10-the-oci-layout). `kit-tck validate <reference>` judges a
published artifact; the reference implementation's BuildKit frontend runs
the same checks before it exports, so a Kit built by it cannot be
published malformed.

Running both matters. Build-time checks see the descriptor, the recipe,
and the filesystem about to be exported, and can point at the authored
line that is wrong. Only a published artifact shows what the exporter and
the registry did with it — and an artifact from a different producer has
no build to check.

## 2. Runtime conformance

A runtime demonstrates conformance by supplying an **adapter**: an
executable implementing the verbs below. The suite drives the adapter and
asserts observable behavior, so a runtime conforms by what it does, not by
how it is written. An adapter **MAY** be a shell script.

```sh
kit-tck runtime --adapter ./my-runtime-adapter
```

`--only <entries>` and `--skip <entries>` narrow a run to part of the
suite, for a runtime still working toward its claims. Each takes
comma-separated entries and may repeat. An entry selects the check whose
requirement id equals it, or every check whose id starts with the entry
followed by `/`: `ssh-agent@1` selects `ssh-agent@1/agent-reachable`,
and `SPEC-v3 §6` selects `SPEC-v3 §6/env-expanded` but not
`SPEC-v3 §6.1/…`. A check runs when `--only` is empty or selects it, and
`--skip` does not. A check left out is reported as skipped with
`deselected by --only` or `deselected by --skip`, and never reaches the
adapter. An entry that selects no check fails the run before the adapter
is invoked, so a typo or an id renamed between releases is caught rather
than silently ignored. Claim gating is unchanged: a selected check on an
unclaimed type still skips. Leaving a type out of `capabilities` is not
a substitute, because the suite asserts that a Kit requiring an
unclaimed type is refused.

### 2.1 Invocation

The suite invokes the adapter as `<adapter> <verb> [arguments…]`. An
adapter **MUST** write diagnostics to stderr so a failure is attributable,
and anything a verb is specified to return to stdout.

Exit status carries meaning beyond success and failure:

| Exit | Means |
|---|---|
| `0` | The verb succeeded |
| `2` | The runtime **refused** the request, deliberately and by policy |
| any other non-zero | The verb failed |

The distinction is load-bearing. Several requirements are satisfied only
by refusing something — a Kit requiring a capability the runtime does not
implement, most importantly — and a suite that accepted any non-zero exit
as a refusal would pass an adapter that fails at everything, including one
that cannot find its fixtures. An adapter **MUST** exit `2` when it
declines a request it understood, and **MUST NOT** exit `2` for an error.

An adapter **MUST NOT** require interactive input.

### 2.2 Verbs

| Verb | Arguments | stdout | Purpose |
|---|---|---|---|
| `capabilities` | — | one capability type per line | What the runtime claims to implement |
| `create` | `<kit-ref>…`, zero or more `--arg name=value` and `--env name=value`, `--name <name>`, `--workspace-mode internal\|host\|cloned\|none`, `--skills-host-mode readonly\|off`, `--skills-host-store missing\|empty`, `--ssh-agent <socket>`, `--ssh-known-hosts <file>`, `--git-identity-config <absolute-path>\|off`, `--docker-auth-config <absolute-path>`, `--open-url-isolated`, `--open-url-budget <attempts>`, and `--clipboard-isolated <absolute-path>` each at most once | one sandbox id | Compose the Kit set and start it |
| `exec` | `<id>`, optional `--cwd <absolute-path>` and zero or more `--env name=value`, then `-- <argv>…` | the command's stdout | Run a command inside |
| `stop` | `<id>` | — | Stop without discarding state |
| `start` | `<id>` | — | Start a stopped sandbox |
| `recreate` | `<id>`, optionally a replacement `<kit-ref>…` and zero or more `--arg name=value` | — | Replace the container under the same sandbox name, preserving block-volume storage and the `dockerd@1` engine store |
| `rm` | `<id>` | — | Delete the sandbox, retaining its block-volume storage |
| `volume-paths` | `<id>` | JSON array of cleaned destination paths | Observe allocated block storage, including unmounted destinations, after deletion too |
| `volume-storage` | `<name>` | JSON array of cleaned destination paths | List retained block storage by sandbox name, without a live sandbox |
| `volume-rm` | `<name>` and optionally `<cleaned-path>` | — | Explicitly remove retained block storage and requests for one path or the whole name |
| `wait-idle` | `<id>` | — | Disconnect the final client session and wait beyond the normal auto-stop grace period |
| `status` | `<id>` | `running` or `stopped` | Observe sandbox state without starting it or attaching a session |
| `host-mounts` | `<kit-ref>` | JSON array of `{id, path, hostPath}` | List retained host directories for the resolved Kit identity |
| `host-mount-read` | `<mount-id> <relative-path>` | the file's bytes | Observe sandbox writes from the host |
| `host-mount-rm` | `<mount-id>` | — | Remove a runtime-owned directory by its opaque listing handle |

`create --env name=value` supplies a container environment override.
Adapters **MUST** apply it after image defaults and Kit argument exports,
before expanding `${{ kit.env.NAME }}` references. Runtime-owned
`sbx@1` workspace and sandbox identity values take precedence over these
inputs, as specified by that capability. An empty value is a
present override; values are literal and are not shell-expanded. These
flags do not change the adapter process's own environment. The
`SPEC-v3 §6/env-expanded` check compares a declared file's content with
its final environment value: an image default without any argument
exports, a distinct argument export, a distinct runtime override, and
an empty override.

Adapters claiming `sbx@1` **MUST** support `create --name` for the identity
checks. This alias is the requested sandbox name; it need not match the
adapter's returned handle or `SANDBOX_ID`, which the suite treats as
separate opaque values.

For `sbx@1` environment checks, `create --workspace-mode` asks the
adapter to arrange an assigned internal, host-mounted, or cloned
workspace, or genuinely no assigned workspace (`none`). Host and cloned
scenarios use suite-owned disposable sources, never user projects, and
the assigned destination follows the workload's absolute image
`WORKDIR`. Adapters **MUST** use the runtime's real workspace assignment
and injection paths, without synthesizing the variables in a wrapper or
editing the probe output. The suite observes environment values, not the
workspace mechanism; arranging the requested mechanism is the adapter's
duty. Workspace preparation need not finish before the environment probe.

An unavailable scenario **MUST** return exit `2` with exactly
`unsupported workspace mode: <mode>` on stderr, before creating any
sandbox or other resources. This produces an explicit scenario skip,
not a pass for that mode. Other refusals remain failures. Without this
option the runtime's normal create path is always judged. Remote
adapters that cannot arrange disposable host sources record that limit
rather than treating an internal workspace as a mounted or cloned one.

The bundled sbx adapter arranges internal workspaces; host and clone
bindings are not implemented by this adapter, and sbx has no genuinely
workspace-free mode. Those scenario checks report skips. Its `recreate`
emulation removes and creates a sandbox, so it cannot establish
`sbx@1/identity-stable` through container replacement: a changed ID there
is a finding, not evidence that an actual in-place replacement changes
identity. Rename is waived in the suite's normative accounting because
the adapter protocol has no rename operation.

`capabilities` is what makes a partial implementation testable: the suite
skips the types a runtime does not claim, and asserts that a Kit
**requiring** an unclaimed type is refused rather than silently
under-provisioned.

`exec` **MUST** proxy the command's exit status as its own, and **MUST
NOT** allocate a TTY. The argv after `--` is passed through unmodified.
`--cwd` and `--env` **MUST** be passed through the runtime's process
launch interface, with its `sbx@1` runtime-owned values applied before
launch. They are not guest shell assignments: the suite tests runtime
precedence and a cwd different from the assigned workspace. An adapter
cannot enforce the result by filtering the requested inputs itself.
It **MUST** run the command as the sandbox's agent identity: several
requirements are about who the sandbox does things as, and an `exec` of
the runtime's choosing would answer for a user the agent never is.

`stop` followed by `start` **MUST** preserve the sandbox's writable layer
and block-volume contents; tmpfs contents are discarded.
This pair is what separates the lifecycle phases: `install` hooks run once
at create, `startup` hooks on every boot.

`recreate` **MUST** replace the container — discarding the writable layer —
while preserving the name's block-volume storage, including paths
no longer selected. With replacement references, the adapter **MUST**
re-create under the same owner scope and name with that composition;
without them it reuses the previous references. Argument overrides replace values by name;
other create-time inputs, including host bindings, remain unchanged.
The adapter **MUST** keep the suite-facing id usable after recreation,
even if the runtime changes its container handle. Deliberate refusal
returns `2` and leaves the previous composition and storage intact.
For `dockerd@1`, the engine store survives container replacement within
an existing sandbox instance; ordinary sandbox deletion ends that store.
The `volume@1` definition that also preserves data through same-name
delete/create applies only to its declared volumes. An adapter using
delete/create for `recreate` still has to satisfy the engine-store
preservation duty whenever `dockerd@1` is selected.
Because stop/start preserves the writable layer, it cannot distinguish
a block volume from an ordinary directory;
recreate is the observation that can, and the suite verifies the layer was
really discarded before crediting anything to the volume.

For `kvm@1`, recreation with replacement references exercises addition,
withdrawal, and removal of one of two Kit contributors. For the KVM
fixtures, the adapter **MUST** withhold explicit operator virtualization grants so
rejected optional requests and removal of the final Kit contributor can
be judged without an independent grant masking their effects. The probes
run as the image user and exercise both kernel device APIs; a readable device node alone
is insufficient. A deliberate required refusal is reported as a skip by
positive hardware checks, never as proof of usable nesting. The adapter
has no failed-create effect trace, in-place grant update, policy-revocation
operation, or explicit operator KVM grant control. Preflight side effects
and those grant-change paths remain unobserved.

For `gpu@1`, the refusal check assumes no runtime offers the driver
`example.com/no-such-gpu` or 65536 GPUs of `nvidia.com/gpu`. The device
probe runs as the image user once per documented driver and opens that
driver's nodes read-write; a runtime refusing one driver is judged on
the other, and a deliberate refusal is never proof of access. The
suite judges neither the driver stack nor how many GPUs were granted,
because it cannot assume the host's GPUs.

For `fuse@1`, recreation with replacement references exercises addition,
withdrawal, and removal of one of two Kit contributors, through the
`fuse-first`, `fuse-second` and `fuse-absent` fixtures. For those
fixtures, the adapter **MUST** withhold explicit operator FUSE grants,
such as a runtime setting that turns FUSE on for every sandbox, so
removal of the final Kit contributor can be judged without an
independent grant masking its effect. Withdrawal is observed on
`/dev/fuse` only, because `privileged@1` and `dockerd@1` also grant
`CAP_SYS_ADMIN`. The adapter has no in-place grant update,
policy-revocation operation, or explicit operator FUSE grant control;
those grant-change paths remain unobserved.

An adapter claiming `volume@1` **MUST** support `create --name`, changed
composition re-create, `volume-paths`, `volume-storage`, and `volume-rm`.
The suite uses fresh names within the adapter's owner scope. Both
in-place re-create and delete followed by create under that name preserve
block storage; a later create may use different Kits with equivalent
storage requests. An incompatible retained request returns `2` before
allocating storage or replacing a container, with the path and differing
setting on stderr. Deleting tmpfs discards both its data and request.

`volume-paths` **MUST** report actual runtime-managed block storage,
including retained unmounted paths. Its suite-facing observation handle
**MUST** remain usable after sandbox metadata is removed.
`volume-storage` **MUST** report the same allocations by sandbox name,
including names without a live sandbox. An empty array means no
associated block allocation remains. Observations **MUST NOT** provision
storage or merely echo a descriptor or adapter-maintained request list.
The adapter **MUST NOT** simulate persistence by copying data around a
runtime remove/create.

`volume-rm` **MUST** invoke the runtime's explicit operator removal,
removing backing allocations and retained configuration for exactly the
requested name and optional path in the adapter's owner scope. Removing
an absent destination is idempotent. It **MUST NOT** remove another name's
storage or an undeclared host directory. The suite invokes it only after
removing its sandbox. Normal `rm` **MUST NOT** perform this cleanup.

The suite gives its sandboxes unique names and explicitly removes their
retained storage during final cleanup. The delete-retains check observes
storage and reattachment before that cleanup. Failure to remove either a
sandbox or its retained block storage is reported as a cleanup failure.
An adapter that cannot observe and remove retained storage cannot claim
`volume@1`.

The suite uses one owner scope, so it cannot judge cross-owner isolation.
It records waivers for rename and collisions, suspend and host moves,
retention-policy notifications, infrastructure-loss recovery,
documentation disclosure, and existing-data markings on the permission
surface. It also waives initial mode and capacity reservation: the
protocol has no enforced/advisory size advertisement, and proving
independence by exhausting root and sibling volumes would risk unrelated
test storage. These are conformance duties requiring review beyond the
automated report, not guarantees inferred from a passing data probe.

Volume data probes run as the agent. Mount-root accessibility is a SHOULD,
so contents observations report SKIP when the initial root's permissions
prevent seeding or reading test data. Only the fixture probe's explicit
permission-denied status permits that skip; missing roots and failed
probes remain failures. Errors after successfully seeding retained block
storage are not skipped, because they can violate state preservation.
Tmpfs discarded on stop or recreation receives a fresh root; initial
accessibility observations for that replacement root can also skip.
Removal and retention checks continue their independent allocation,
mounting, and already-seeded storage observations after a contents skip.

`wait-idle` and `status` are required only for adapters claiming
`com.docker.sandbox/long-running@1`. `wait-idle` **MUST** exercise a real
client session's connection and disconnection, leave no client sessions
attached, and return only after the runtime's ordinary session auto-stop
grace period has elapsed, with a margin for scheduling. The adapter knows
that period; a fixed suite delay cannot bound every runtime's policy.
A runtime with no session-based auto-stop needs no grace-period wait.

While waiting, the adapter **MUST NOT** use exec, attach, keepalives, or
other operations that reset the idle timer or restart the sandbox. It
**MUST NOT** disable auto-stop or force detached mode to make the check
pass: the runtime under test decides from the descriptor whether to keep
the workload running. Session types with different disconnect paths
**MUST** each be exercised before `wait-idle` returns, with a full idle
interval after each final disconnection.

`status` **MUST** read host-side state without starting, resuming, or
attaching to the sandbox. It reports `stopped` only when the sandbox has
finished stopping; a missing sandbox or a failed observation is an error,
not a stopped state. The suite reads status before probing the background
process, so an exec that implicitly starts a stopped sandbox cannot hide
auto-stop, and reads it again after explicit stop.

The adapter protocol has no host or runtime recovery operation. The suite
therefore waives the `auto-restart@1` recovery checks, including explicit
stop across recovery. A sandbox `stop` followed by `start` cannot establish
unattended recovery or startup-hook execution on that recovery boot. The
session-auto-stop independence check is also waived because the fake
adapter has no ordinary session auto-stop policy and the protocol does
not advertise that policy. These waivers record missing observations, not
proof that a runtime supplies the capability. Required unclaimed requests
are still judged by the generic preflight refusal probe.

### Host-shared directory observation

For `com.docker.sandbox/host-port@1`, the suite starts temporary TCP and UDP
services on its own IPv4 and IPv6 loopback and passes their ports through
fixture arguments. The family check exercises both transports and verifies
that the selected host family is included in the permission surface. An adapter claiming this capability **MUST** run the sandbox
on the same host as the suite, or arrange equivalent forwarding to those
suite-owned services without changing the requested endpoint semantics.
The suite verifies response bytes, not merely connection success. It
creates no bindings to user services. Remote adapters that cannot provide
this test topology cannot claim a passing host-port result.

The `host-mount-*` verbs are required only for adapters claiming
`com.docker.sandbox/host-mount@1`. They use the runtime's ordinary user
interfaces for discovering, reading, and removing host directories.
Adapters **MUST NOT** manufacture storage outside the runtime's
provisioning path to satisfy these checks.

`host-mounts` resolves the Kit reference to the same identity used by
`create`, and returns its retained directories even with no live sandbox.
Each record **MUST** contain a nonempty opaque `id`, its canonical
in-container `path`, and the host location `hostPath` a user can find.
There is one record per path; an empty listing is `[]`, not `null`.
Listing is an observation and **MUST NOT** allocate storage.

The `host-mount-version-v1` and `host-mount-version-v2` fixtures exercise
updates within one published Kit identity. Adapters claiming
`host-mount@1` **MUST** publish or import them as distinct versions of one
suite-owned repository, resolving their supplied fixture references to
those versions for `create` and `host-mounts`. Distinct tags or digests
identify the versions; neither version may be substituted with the
other. The suite writes through the first version, removes its sandbox,
and reads through the second, then verifies writes from the second are
visible when reopening the first. Testing two unrelated local Kit
identities cannot establish this repository identity guarantee.

`host-mount-read` **MUST** read from the host directory independently of
sandbox exec. The suite passes only a relative fixture filename; an
absent file returns a nonzero status. `host-mount-rm` **MUST** remove the
listed directory and its contents so a later create starts empty.

The suite uses fresh in-container paths for each check. It removes only
directories at those paths for the fixture Kits, after removing their
sandboxes; adapters **MUST NOT** interpret cleanup as a request to remove
other Kit directories or user content.

### Docker registry authentication binding

An adapter claiming `com.docker.sandbox/docker-auth@1` **MUST** accept
`create --docker-auth-config <absolute-path>`. This suite-owned JSON input
transports synthetic credential bindings and controlled HTTPS routes:

```json
{
  "version": 1,
  "bindings": {
    "registry.kit-tck.test": {"username": "synthetic-user", "password": "synthetic-password"}
  },
  "routes": {
    "registry.kit-tck.test": "127.0.0.1:12345",
    "auth.kit-tck.test": "127.0.0.1:12345",
    "cdn.kit-tck.test": "127.0.0.1:12345"
  },
  "trust": "/absolute/path/to/suite-ca.pem"
}
```

An absent registry binding is unavailable. The adapter **MUST** translate
these inputs through its runtime's normal credential-binding and test
endpoint facilities: route connections for the named hosts to the supplied
addresses while preserving the original HTTPS URL, Host and TLS server
name, and arrange trust for the suite CA. Routing **MUST NOT** bypass
network policy, authentication interception or certificate verification,
applies only to the test sandboxes, and is removed with them. Routing a
name grants no network access. The optional `httpRoutes` map supplies separate
plaintext addresses for HTTP replay probes, preserving their original scheme;
these routes remain subject to the same policy and credential confinement.
The adapter **MUST NOT** implement
credential substitution itself, manufacture probe output, or read or
modify the user's real registry logins. The binding file and CA path
remain outside the sandbox.

The workload's `kit-tck-docker-auth` probe resolves the Docker-compatible
placeholder configuration and makes real HTTPS requests. The suite supplies
`KIT_TCK_AUTH_CHALLENGE` through `create --env` as a verified fallback for
explicit exchanges when discovery is completed host-side; a client-visible
Bearer challenge takes precedence. Adapters claiming
this capability **MUST** provide its Python 3 runtime, with ordinary HTTPS
proxy and trust support, without changing its request or observation
semantics. Checks judge confinement by comparing exact credential values
at the client interface and in the services' independent request traces,
not by scanning output. The separate `docker-auth@1/source-private` duty
is waived: those observations cannot establish the absence of credential
sources, helper installations or private keys at arbitrary guest paths,
and passing the suite does not certify that unobservable property.

### Host browser opener isolation

An adapter claiming `com.docker.sandbox/open-url@1` **MUST** accept
`create --open-url-isolated`. Before starting that sandbox it **MUST**
replace its host opener with an inert test opener that accepts requests
without launching a browser or any other host application. This binding
is confined to that sandbox and removed with it; it does not alter the
user's default browser or opener settings.

Isolation **MUST** preserve the runtime's real guest helpers, transport,
host validation, and dispatch path. The adapter **MUST NOT** substitute a
guest helper, implement validation itself, or manufacture probe results.
If the runtime cannot isolate its host opener, the adapter **MUST** fail
the create before starting a sandbox, never fall back to the real opener.
The rejection check treats that failure as a finding, not a passing test.

With isolation, the adapter **MUST** also accept
`--open-url-budget <attempts>`, a positive integer reserving that many
immediate sequential helper attempts, including invalid requests. Before
create returns, it **MUST** configure fresh sandbox-local runtime limiter
state with enough admission and launch budget for those attempts, without
waiting for the runtime's ordinary rate window. This test policy uses the
real limiter; it **MUST NOT** disable validation, bypass dispatch, alter
limits for other sandboxes, or change the user's normal policy. State is
removed with the sandbox. Without isolation this option **MUST** fail
before creating resources. An adapter unable to arrange the budget
**MUST** fail create rather than run the probes under unknown limits.

The rejection probe reserves 28 attempts: for each of two helpers, two
successful navigations, zero and multiple arguments, and ten invalid
URLs. This budget is not a rate-limit conformance test; enforcement of
runtime-selected limits remains waived in the coverage accounting.

The suite checks interface discovery without invoking the opener, both
in a workload entrypoint capture and in an exec session. Rejection probes
run only with isolation: a broken runtime may dispatch even forbidden
schemes, malformed URLs, or multiple individually valid HTTP/HTTPS URLs.
Invalid inputs alone cannot prevent host application launches. Each
helper first receives valid single HTTP and HTTPS URLs and must succeed,
so an always-rejecting helper cannot pass the rejection probe.

### Display

The workload image leaves `XDG_SESSION_TYPE` unset. When the runtime
accepts a display request from the accompanying mixin, the suite checks
the recorded selection and the effective display service grant. It reads
the session type captured by the workload entrypoint and compares it
with the value in a later exec. Both must identify the same graphical
session type. Blank values, `tty`, and `unspecified` fail the check. The
runtime chooses the graphical session type and any other environment its
applications need.

A refusal naming display skips the granted-session check. The suite also
forces refusal of a required request and checks its diagnostic. For an
unavailable optional request it checks the recorded skip and absence of
a display service grant. Without a request or an independent grant, it
checks that the runtime records no display selection or service grant.

The adapter cannot observe a window presented to the user in the granted
display, verify the additional environment needed to present it, or
detect ungranted access to that display. A session type alone cannot
establish any of those properties. The adapter also cannot observe
clipboard or drag-and-drop transfers through the display, authorization
of an initial or widened grant, or whether a refused workload started.
The suite records waivers for those duties.

### Host clipboard isolation

An adapter claiming `com.docker.sandbox/clipboard@1` **MUST** accept
`create --clipboard-isolated <absolute-path>`, naming a suite-owned
directory outside the sandbox. Before starting that sandbox it **MUST**
bind the sandbox's host clipboard to a test clipboard backed by that
directory instead of the user's. The binding is confined to that
sandbox and removed with it; the user's clipboard is neither read nor
written.

The directory models one host clipboard holding the two types every
runtime bridges. When `text` is present the clipboard offers that UTF-8
text as `text/plain`; when `image.png` is present it offers that image
as `image/png`. The runtime **MUST** consult both files when each
request arrives, so the suite can change them between requests. A
write replaces the whole clipboard, as on a host: a successful text
write **MUST** replace `text` and remove `image.png`, and a successful
PNG write replace `image.png` and remove `text`, atomically, before the
helper returns. The suite writes no other type.

Isolation **MUST** preserve the runtime's real guest helpers, transport,
filter and grant checks, and size bounds. The adapter **MUST NOT**
substitute a guest helper, read or write the files on the runtime's
behalf from outside the runtime's dispatch path, or manufacture probe
results. Measures a runtime adds of its own, such as user consent
settings, are arranged by the adapter for this sandbox only, without
changing the user's settings, so they admit what the Kit's filter
admits. If the runtime cannot isolate its host clipboard, the adapter
**MUST** fail the create before starting a sandbox, never fall back to
the user's clipboard.

The suite passes the option on creates whose Kits filter a direction
off or request no clipboard at all, so the binding **MUST** apply to
every create that names it, whatever the Kits admit. Otherwise a
withheld direction reaching the user's real clipboard would be
invisible to the suite.

The suite checks helper discovery without touching the clipboard, both
in a workload entrypoint capture and in an exec session. Against an
unfiltered entry, it seeds a multi-line, non-ASCII text and compares
digests computed inside the sandbox for every read spelling, then
seeds two distinct PNG images in turn, so a runtime that caches its
first answer fails, and then empties the clipboard. Writes pipe text
into each helper and a PNG the workload fixture ships into each typed
helper, and compare the resulting files byte for byte, including that
the previous type is gone.

A fixture filtering reads to `image/*` and writes to `text/*` must
withhold seeded text, under every spelling and alias, while still
delivering an image, and refuse a PNG write while still landing text.
Withholding is judged by silence rather than by searching for the
seeded text, so a truncated disclosure fails as a whole one does: with
nothing readable on the clipboard every text spelling writes nothing,
and beside an admitted image every spelling naming text writes
nothing.
Each direction's withholding is judged twice: with the other direction
alone enabled, and in a workload-only sandbox. Composing the
read-only, write-only, and filtered fixtures must union their filters,
so a runtime that treats the entries as conflicting, or keeps one
Kit's filter over the others', fails.

### Git identity binding

An adapter claiming `com.docker.sandbox/git-identity@1` **MUST** accept
`create --git-identity-config <absolute-path>|off`. The suite-owned file
is a transport for a test binding, not a requirement that the runtime
store or discover identity in files. It carries a known name/email pair
in Git config syntax, alongside unrelated settings used as leak probes.

The adapter **MUST** arrange for the runtime to provide that binding for
this create using its normal identity-provisioning interface. It can
translate the test input into runtime settings, an API request or another
binding mechanism. Incomplete values are unavailable, not filled from
other sources; `off` withholds the identity. The option does not grant
the capability: only a Kit requesting it receives the pair.

The adapter **MUST NOT** write a sandbox gitconfig itself to bypass the
runtime's materialization path, or alter the user's real settings. The
suite changes its input between create and restart/recreate; the adapter
**MUST** reflect that change in the runtime binding before those verbs,
so the suite can check that existing sandboxes retain their selection.
Sandbox edits **MUST** remain observable if they incorrectly write back
to that binding: an adapter translating the input into another store
reflects such writes in the suite-owned file before returning from exec.
Otherwise the adapter **MUST NOT** delete or rewrite the suite's input.

The fixture workload ships Git and `kit-tck-git-identity`, with distinct
image identity defaults and an unrelated sandbox alias. Its probe checks
global values, repository-local precedence through a real commit,
preservation of sandbox settings, exclusion of unrelated source settings,
and hook-time captures at creation, stop/start and recreation. Repeated
hook checks clear the startup capture first so an old observation cannot
hide a missing hook. Required and optional fixtures exercise missing
values and withheld identity. The suite never needs the user's real name,
email or signing keys.

After recreation, the hook check reads only the new startup capture:
install hooks do not repeat, and their writable-layer output is discarded.
Workload entrypoint captures are also checked after restart and recreation.
Identity and source-setting leak probes inspect effective Git behavior,
including environment and system configuration, not only global files.

The separate `git-identity@1/source-private` requirement is waived by the
suite: the adapter does not identify every guest path or backend through
which a runtime could expose its identity source. Effective Git probes
cannot detect an unconfigured readable copy at an arbitrary path. The
runtime prohibition still applies; passing these probes does not certify
source confidentiality.

An adapter claiming this capability also supports `selection <id>` using
the record format below. The suite checks that an unavailable optional
identity is recorded as skipped, with its rejected member, and is absent
from selected records.

### 2.3 Known values the suite arranges

The suite seeds `WORKSPACE_DIR`, `SANDBOX_NAME`, `SANDBOX_ID`, and
`IS_SANDBOX` in the adapter's host environment with distinct-from-sandbox
sentinel values. A later host name change during the stability check
also detects re-expansion of persisted descriptor references. These
inputs are never sandbox assignments; an adapter that unsets them before
invoking its runtime hides accidental host inheritance.

Several requirements are about what must **not** appear, and absence
cannot be judged against an unknown value. The suite therefore places
three known values in the adapter's environment before it judges
anything:

| Variable | Meaning for the adapter |
|---|---|
| `KIT_TCK_HOST_SENTINEL` | A host-side value. A runtime that leaks its own environment into a lifecycle hook leaks this with it, which is how "a hook sees only its declared env" is judged. The adapter does nothing with it beyond letting it be inherited. The suite also decorates baseline variables in the adapter's environment — `TERM`, `HOSTNAME`, `OLDPWD`, `SHLVL`, and `_` carry the sentinel, and `PATH` gains a sentinel component — so a runtime copying a host baseline value into a hook is caught by the same scan; baseline values must derive from the image and sandbox. `HOME` and `PWD` are both: they point through a sentinel-named symlink to the real home, functional for credential helpers and relative paths while still betraying host provenance when copied. |
| `KIT_TCK_BOUND_SECRET` | The secret the adapter **MUST** bind for the fixture credential service `kit-tck`. The container **MUST NOT** see this value; a proxy-managed credential with a declared name presents a sentinel in that variable, and an inject-only credential (no name) presents nothing at all. |
| `KIT_TCK_SKILL_NAME` | A skill the adapter **MUST** place in the host's shared skills store for each `create` without `--skills-host-store`, when it claims `com.docker.sandbox/agent-skills@1`. The capability permits no mount when the store is empty or skills are off, so without a known entry the suite cannot tell a mounted store from an empty directory. Before the create rather than before the claim: `capabilities` observes nothing and writes nothing, and a query that seeded a user's store would leave an entry behind on every run that asked what a runtime implements. |

An adapter claiming `com.docker.sandbox/agent-skills@1` **MUST** default
skills to their **most permissive** setting. Access is the narrower of the
host's setting and the Kit's, so a restrictive default makes the Kit's
half unobservable: a read-only mount would prove nothing about whether the
runtime honored a Kit asking for read-only, or merely never offered write
to anyone.

The host's half is judged separately: when `create` carries
`--skills-host-mode`, the adapter **MUST** arrange that host setting for
that sandbox — `readonly` withholds write however much a Kit asked for,
and `off` withholds only the host store. Required and optional
`agent-skills@1` destinations remain selected, and the sandbox starts
without the host mount. Selected `agent-skill@1` bundles still appear at
those paths. Without this input the suite could never observe host-side
narrowing at all. The store the suite uses is its own; a
runtime **SHOULD NOT** point these fixtures at a store a user depends on.

Store availability is independent of sharing policy. For a `create` with
`--skills-host-store missing`, the adapter **MUST** arrange a nonexistent
host store directory; `empty` **MUST** arrange an existing directory with
no entries. These overrides suppress the marker seeding for that create,
not host sharing: the suite leaves sharing enabled to exercise the
runtime's missing/empty-store handling separately from its off setting.
The adapter **MUST** use isolated test state and preserve existing host
content, keep the isolated store until that sandbox is removed, and
restore the ordinary seeded store for subsequent creates without the
flag. Both required and optional discovery destinations remain selected,
and selected bundled skills remain available in either scenario.

The workload fixture declares its working directory as
`/home/agent/workspace`, and the suite reads the agent-context profile
beside it, at `/home/agent/AGENTS.md`. A runtime is free to place
workspaces wherever it likes for its own workloads; for THIS workload, the
declared workdir is the workspace, so the profile's place beside it is a
path the suite can name. The `context-workload` fixture instead declares
an explicit profile directory; the suite passes its `directory` argument
to test both `/home/agent/.codex/AGENTS.md` and
`/home/agent/.kit-tck/context/AGENTS.md`. The adapter passes that argument
through rather than assuming every profile is beside the workspace.
The fixture seeds existing instructions at both destinations; the runtime
preserves them while adding its guidance and Kit index. The
`context-profile` mixin declares an explicit `CLAUDE.md` destination
against the legacy workload, testing directory and filename precedence in
both input orders. The `context-second-profile` mixin declares a second
agent's explicit `AGENTS.md` in `/home/agent/.kit-tck/second`; composed
beside `context-profile` in both orders, the suite reads both profiles
and expects each to index all three staged bodies: both agents' and the
context mixin's. Two further compositions share half of a destination:
`context-profile` with its `directory` argument set to
`/home/agent/.kit-tck/second`, which shares the directory, and
`context-workload`, whose `AGENTS.md` shares the filename. A runtime
keying profiles on one half of the destination collapses them.

An adapter that cannot bind credentials **SHOULD NOT** claim
`com.docker.sandbox/credential@1`, in which case its checks are skipped.

When `create` carries `--ssh-agent <socket>`, the adapter **MUST** make
the SSH agent listening on that Unix socket the backing agent available
to that sandbox, and only to that sandbox. Without it, no backing agent is
available: a Kit requiring `com.docker.sandbox/ssh-agent@1` is then
refused, and an optional entry is skipped. How the adapter hands the
socket to its runtime is its own business — as the agent a client
forwards, or as the one a managed runtime would supply — so long as the
sandbox relays to this agent and no other. The agent is the suite's,
holding a key generated for the check, so the suite can inspect what
reached it; an adapter **MUST NOT** substitute an agent of its own, or
the user's. An adapter whose runtime cannot be pointed at a given agent
**SHOULD NOT** claim the type.

When `create` carries `--ssh-known-hosts <file>`, a file in OpenSSH's
`known_hosts` format, the adapter **MUST** make those the host keys the
runtime matches `authenticate` destinations against for that sandbox, and
trust no other keys for the names it lists. The suite generates them for a
test server under the reserved name `kit-tck.example`: nothing listens
there, and none is needed, because a session binding is a host key's
signature the suite can make itself. The page requires those keys to come
from outside the sandbox, which is where this file is.

The workload fixture's `kit-tck-ssh-agent` probe speaks the agent
protocol itself and needs `python3` in the image, which the fixture's base
provides.

### 2.4 What the suite guarantees

The suite **MUST** `rm` every sandbox it creates, including after a
failure. It **MUST NOT** assume any state carries between test cases, and
addresses sandboxes only by the ids `create` returned.

### 2.5 Kit references

The suite builds its fixture Kits through the runtime under test, because
a runtime that consumes Kits necessarily has a way to obtain them. A
`create` argument is therefore whatever reference form the runtime accepts
— a local directory, an image reference — and an adapter **MAY** pass it
through unchanged.

## 3. Reporting conformance

A runtime claiming conformance **SHOULD** state which capability types it
implements and publish the suite's output. A runtime implementing a subset
is conforming for the types it claims, provided it refuses what it cannot
provide: silently ignoring a required capability is the one failure the
model cannot tolerate, because the Kit's author declared it precisely
because the Kit does not work without it.

## Capability-group selection controls

Capability groups are descriptor grammar, not an independently claimed
capability. Group checks run when the runtime claims their member types.
The adapter provides these controls without prescribing host approval UI:

- `create ... --reject-capability <type>` arranges a false selection
  answer for that type; repeat the flag for multiple types. Other
  satisfiable claimed types are accepted for the fixture.
- `selection <id>` returns JSON with `selection` (`selected` and
  `skipped` records) and `surface` (the actual effective `spec.Surface`).
  Records carry `path`, `source` (`kit` and original `path`), `members`,
  aligned `memberSources` (each member's original `kit` and `path`), and
  `rejected` member paths. `members` and `rejected` locate entries in the
  consumed descriptor; `memberSources` retains original locations through
  set publication. Names alone are not identities. Paths use
  the descriptor's zero-based `capabilities[i].group.capabilities[j]`
  vocabulary. The adapter translates retained runtime records; it MUST
  NOT recompute selection to answer the observation.
- `selection-policy <id> --reject-capability <type>` changes the
  selection answer for the next recreation of this sandbox, without
  revoking its current grants. Stop/start MUST retain the original
  decision; `recreate` makes a fresh selection using the new answer.

The `groups` fixture distinguishes an optional volume-plus-lifecycle
feature from an independent group with the same label. The checks observe
files, hook ordering, skip attribution, and the effective storage grant.
`groups-required` checks refusal diagnostics; `groups-conflict` checks
that optional groups cannot be discarded to repair a selected conflict;
`groups-failure` checks that an accepted hook's exit is an execution
error, not a skip or preflight refusal.

The conflict checks observe refusal and its source diagnostics. A refused
`create` returns no sandbox ID, and the adapter exposes no effect trace
for a failed create. The suite therefore cannot inspect whether files or
hooks were applied before refusal. The before-application duty remains
required by the specification, with an explicit TCK coverage waiver until
the adapter can expose those effects.

Atomic-selection checks observe final state, so they cannot detect effects
applied during selection and rolled back before observation. The separate
`selection-before-application` duty has an explicit coverage waiver until
an adapter effect trace can judge it. `groups-expanded` checks validation
after create-time argument and environment expansion, including when
policy would reject the optional member. Lifetime checks exercise both initial acceptance and
initial rejection: restart retains the decision and recreation uses the
new policy. Calling `selection-policy <id>` without rejection flags clears
future rejections, allowing the inverse transition.
