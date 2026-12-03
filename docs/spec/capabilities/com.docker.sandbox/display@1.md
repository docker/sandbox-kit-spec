# `com.docker.sandbox/display@1`

Request a graphical display session in the sandbox so applications can
present windows to the user. The runtime starts the session and sets
up the workload environment. The Kit only declares the capability.

- **Shape**: config-less singleton.
- **Permission surface**: the sandbox can present windows to the user,
  including windows that could impersonate trusted UI.

## Declaration

```yaml
capabilities:
  - type: com.docker.sandbox/display@1
```

The entry **MUST NOT** carry `config`, including `{}` or `null`. <!-- tck: display@1/no-config -->

A workload, mixin, or enclosing set can request display. Selected
requests compose into one grant for the sandbox. A required request
takes precedence over an optional one. Use `optional: true` for an
application that can also run headless.

## Runtime behavior

- The runtime **MUST** obtain explicit authorization for the individual <!-- tck: display@1/explicit-consent -->
  sandbox before granting display access.
  The Kit declares the request. The host chooses how the user or
  operator authorizes it.
- When it grants display access, the runtime **MUST** set <!-- tck: display@1/session-type -->
  `XDG_SESSION_TYPE` to the type of graphical session it provides
  inside the sandbox. The workload inherits this value at launch, as
  do subsequent commands run in the sandbox.
- The runtime **MUST** start the granted display session before the <!-- tck: display@1/session-usable -->
  workload starts. It sets any additional environment variables that
  applications need to use the session, both for the workload and
  for subsequent commands. An application running as the workload
  user can then present windows to the user.
- The runtime **MUST NOT** record `display@1` on the Kit's permission <!-- tck: display@1/no-grant -->
  surface unless a Kit display request was selected.
- The runtime **MUST** withhold the display it provides unless the <!-- tck: display@1/display-access -->
  sandbox has a selected display request or an independent explicit
  display grant.
- The display grant alone **MUST NOT** allow clipboard or drag-and-drop <!-- tck: display@1/clipboard-isolation -->
  payloads to pass between the sandbox and the host in either direction.
  [clipboard@1](clipboard@1.md) governs a separate clipboard grant.
- If a display session is unavailable or access is denied, the runtime <!-- tck: display@1/required-unsatisfiable-refused -->
  **MUST** refuse a required request by type name.
- This refusal **MUST** occur during capability preflight, before the <!-- tck: display@1/required-preflight -->
  workload starts.
- The runtime **MUST** skip and record an unavailable optional request. <!-- tck: display@1/optional-unavailable-skipped -->

## Gate

The permission surface records the type in `services`. Adding display <!-- tck: display@1/widening-gates -->
to a recorded grant **MUST** stop for approval under
[the permission gate](../../SPEC-v3.md#74-permission-surface-and-the-gate).
