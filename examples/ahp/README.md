# Try installed ACP agents through AHP

This mixin runs [AHP-ACP Gateway 0.2.2][gateway] as the workload user.
An AHP client can start new ACP sessions using concrete launch declarations
from the composed Kits. Compose an agent, its ACP adapter, and this Kit.
The gateway does not attach to an existing terminal or agent session.

[gateway]: https://github.com/formulahendry/ahp-acp-gateway

## Create a cloud trial

Use an `sbx` release with v3 cloud composition and cloud port publication.
Sign in to your cloud account and configure the chosen agent's credentials
with the usual `sbx` workflow first.

Publish the example into a registry you control, using your own builder
and registry credentials. The example is not available at `sbx/ahp`.
The following commands are publishing instructions for you to run.
Replace `registry.example.com/you` with your registry namespace.
From the repository root, build and publish the two mixins:

```sh
docker buildx build --builder kit-builder examples/ahp \
  -f examples/ahp/ahp.yaml --platform linux/amd64,linux/arm64 \
  -t registry.example.com/you/ahp:0.2.2 --push
docker buildx build --builder kit-builder examples/claude-acp \
  -f examples/claude-acp/claude-acp.yaml \
  --platform linux/amd64,linux/arm64 \
  -t registry.example.com/you/claude-acp:0.99.1 --push
```

Cloud creation needs pullable images. A local Docker image tag alone does
not make its content available to the cloud. The registry also needs to be
accessible to the cloud composition service.

Create a fresh sandbox with the published mixins:

```sh
sbx --cloud run --detach --name ahp-demo \
  --ttl 1h --on-timeout restart \
  --kit registry.example.com/you/claude-acp:0.99.1 \
  --kit registry.example.com/you/ahp:0.2.2 \
  --kit-arg ahp.exposure=tls-proxy sbx/claude
sbx --cloud exec ahp-demo ahp-gateway providers
sbx --cloud ports ahp-demo --publish 8765
sbx --cloud ports ahp-demo
```

`providers` lists normalized agent names and metadata sources. Expect a
`com.docker.kit/claude` entry. If no usable ACP declaration is installed,
startup fails and the diagnostics explain what was skipped.

Read back the assigned port URL. Before connecting, confirm that it is
HTTPS and that the ingress supports WebSocket upgrades. Use that host with
`wss://` and the `/ahp` path. For example, an assigned URL of
`https://assigned.example/` gives `wss://assigned.example/ahp`.
If the service supplies no HTTPS URL or cannot upgrade WebSockets, this
recipe does not establish a usable secure AHP connection.

Some clients, including AgentHostClient on iOS, send an `Origin` header
even when they also send a valid bearer token. For the example URL above,
allow that exact HTTPS origin, then restart the gateway process. Run these
commands from this repository's root on your host:

```sh
sbx --cloud exec ahp-demo ahp-gateway set-origins https://assigned.example
sbx --cloud exec ahp-demo bash --norc -c \
  'exec /opt/ahp/bin/node --input-type=module -e "$1"' \
  ahp-restart "$(cat examples/ahp/scripts/restart.mjs)"
```

Cloud `stop` suspends memory and disk. Resuming restores the gateway's old
in-memory settings, so stopping and resuming the sandbox does not apply
this change. The source helper above restarts only the current user's
exact gateway process. It keeps the token, database, workspace, listener
port, and exposure, but interrupts active agent turns. It uses the current
exec environment after the calling Bash loads `BASH_ENV`, then restores
the saved workspace for the gateway. No image rebuild is needed for this
helper. It supports the example's default state and metadata paths.
Expect `Gateway restarted and listening.` before reconnecting.

Use the assigned host's HTTPS origin, without `/ahp`. The external WSS
connection uses port 443 by default; cloud ingress forwards it to sandbox
port 8765. The backend port is already represented in the assigned host.
For `wss://assigned.example/ahp`, AgentHostClient sends the origin
`https://assigned.example`.

`set-origins` replaces the complete allowlist. Pass each trusted origin
as a separate argument, or pass none to clear it. Settings apply at the
next gateway startup and persist in its private state directory. Native
clients that omit `Origin` need no allowlist entry. All clients still
need the correct token, and other origins remain rejected.

Retrieve the generated token through authenticated sandbox exec:

```sh
sbx --cloud exec ahp-demo ahp-gateway token
```

Configure a native AHP client with the WebSocket URL and
`Authorization: Bearer <token>`. The upstream gateway also accepts
`?token=<token>` when a client cannot set a header. Query tokens can enter
URL history and proxy logs, so prefer the header. The pinned gateway does
not accept the `tkn` query parameter used by some clients as a fallback.
AgentHostClient's primary bearer authentication works once its origin is
allowed. The Origin allowlist starts empty; configure clients that send
that header with `set-origins` before connecting.

The `tls-proxy` setting listens on `0.0.0.0:8765` and sets upstream's
`tlsTerminated` acknowledgement. The gateway itself serves plain HTTP and
WebSocket inside the sandbox. This setting relies on your external HTTPS
ingress to terminate TLS. Do not expose it directly over public HTTP.
Anyone with the token can drive the installed agents and access files as
the workload user. The token is not a boundary between users of one
sandbox.

## Configure startup

| Create argument | Default | Meaning |
|---|---|---|
| `exposure` | `loopback` | `loopback` binds `127.0.0.1`; `tls-proxy` binds all IPv4 interfaces behind an external HTTPS proxy. |

The safe default is reachable only from inside the sandbox. Publishing a
port does not make a loopback listener reachable from the cloud ingress.
The descriptor requests port 8765 and optional `long-running@1`. A
supporting runtime keeps the sandbox alive after client sessions
disconnect. Runtimes without that capability can start the gateway, but
their ordinary session-based auto-stop policy may stop the sandbox.
An AHP WebSocket connection alone does not guarantee that the runtime
counts it as an attached session. Use your runtime's lifetime controls
or keep an `sbx exec` session attached when needed.
Explicit stop and removal still apply. The Kit does not restart a crashed
gateway automatically.

### Restart at the cloud TTL

The cloud creation command above sets `--ttl 1h --on-timeout restart`.
At each TTL expiry, cloud stops the sandbox and starts it again. A
supplied TTL must be at least one hour for this action and remains subject
to your account's maximum. This timeout action is separate from
session-based auto-stop and gateway crash recovery.

Cloud suspension preserves running processes in memory. Do not rely on a
sandbox stop/start cycle to reload gateway settings or replay startup
hooks. Use the gateway-process restart helper above to apply saved
origins. AHP clients may need to reconnect after a cloud restart.

Set these flags when creating a fresh sandbox. An existing sandbox keeps
its original timeout policy; adding the flags to a resume command is
rejected. Use a new name to create another sandbox with the restart
policy. To inspect or extend the current TTL, run:

```sh
sbx --cloud ttl ahp-demo
sbx --cloud ttl +1h ahp-demo
```

Extending the TTL moves its deadline; it does not change the timeout
action. To stop at expiry instead, create with `--on-timeout stop`.

### Configure the gateway process

If an older published copy fails preflight with `unsupported capability
type com.docker.sandbox/long-running@1`, rebuild and republish the AHP Kit
from this example. The image used by cloud needs the optional declaration;
editing the local YAML alone does not change a published image.

The startup hook runs Bash as `agent` to load `BASH_ENV`, then uses `exec`
to run `ahp-gateway serve`. The launcher uses
`WORKSPACE_DIR` when set and otherwise its invocation directory. The
workspace must be an existing absolute directory. Each ACP provider
starts there unless an AHP session requests another working directory.

Lifecycle hooks receive a restricted environment. The descriptor
explicitly passes proxy variables in both cases, CA certificate variables,
`WORKSPACE_DIR`, `BASH_ENV`, the current Claude and Codex path and auth
variables, and the named MCP gateway variables. The exact allowlist is in
[ahp.yaml](ahp.yaml). Concrete `acp@1` `config.env` values overlay that
environment for the adapter process.

This static allowlist cannot reproduce every agent's session environment.
An additional adapter may need more declared hook inputs. For a foreground
trial with a normal exec session's environment, stop the background
process first, then run `ahp-gateway serve` through `sbx exec`. The
foreground command stays attached. It uses the same discovery and token
as background startup. No helper reads another process's environment.
A second gateway using the same state directory refuses to start before
opening the gateway database.

## Understand discovery and retention

The helper reads `/usr/share/sandbox/kit/*/kit.yaml`. These published
descriptors advertise installed commands. They do not identify which
optional capabilities the runtime selected or expanded at creation.
This example therefore does not implement host ACP endpoint selection.
Use it only where launching the installed adapter is intended.

Discovery accepts concrete top-level `com.docker.sandbox/acp@1` entries
and one-member ACP group wrappers used by published sets. It skips ACP
inside coupled groups and configs with unresolved Kit placeholders.
An unresolved provide is skipped independently. Unrelated capability
placeholders do not hide concrete ACP entries. The agent must occur in
the composed concrete `provides`. ACP protocol 1 is the only supported
major version.

Bare agent names normalize to `com.docker.kit/<name>`. Identical set and
member declarations collapse. Different commands, env, or protocol majors
for the same normalized agent fail discovery before protocol filtering.
Malformed ACP configs also fail. String commands run through `sh -c`;
list commands retain their exact argv. Every upstream built-in provider
is disabled, so the gateway never falls back to a built-in `npx` install.

The gateway creates its token, private config, lock, and SQLite database
under `$HOME/.local/state/ahp-gateway`. The directory has mode 0700;
the token and config have mode 0600. It does not print the token during
startup. `ahp-gateway providers` prints metadata without command arguments
or environment values. `ahp-gateway token` is the explicit secret read.
`set-origins` stores the exact allowlist in `origins.json` with mode 0600.
It accepts HTTP or HTTPS origins and rejects wildcards, credentials,
paths, query strings, and fragments. A missing file leaves the allowlist
empty; a malformed or linked file prevents startup.

No volume is declared, including no Claude private volume. Token and
gateway database retention follow the sandbox filesystem's behavior.
Gateway SQLite records AHP sessions and transcripts. It does not itself
retain the agent's conversation context. Reconnection depends on the
adapter's ACP session-loading support and its own retained state.
Deletion or recreation has no retention guarantee.

## Verify locally

The overlay carries a private Node 24 runtime and its C++ runtime libraries
under `/opt/ahp`. It does not add a global `node` or replace the workload's
`PATH`. It targets Debian 13 compatible glibc workloads, including the
current hardened agent examples. Alpine and other musl workloads are
outside this example's supported baseline.

Run the offline behavior tests against the built overlay on a base with
no Node:

```sh
task test:ahp BUILDER=kit-builder
```

The tests use the pinned gateway and a fake ACP stdio agent. They check
authentication, the installed-only provider catalog, prompt and reply,
workspace, literal argv, environment overlays, duplicate-start refusal,
SIGTERM child cleanup, and SQLite transcript retention across restart.
They also check allowed and foreign origins, authentication with an
allowed origin, and allowlist retention across gateway restart.
Discovery tests cover published group wrappers, aliases, metadata limits,
conflicts, invalid config, and secret-free diagnostics.
These are local container checks. They do not verify a real cloud ingress,
cloud credential injection, or an external AHP application's integration.

For diagnostics, `serve`, `providers`, and `token` accept `--state-dir`.
Discovery commands accept `--kit-root`; `serve` also accepts `--port` and
`--exposure`. These switches do not alter the descriptor's fixed port
request. Keep the default port for the cloud recipe.
