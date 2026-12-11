# `com.docker.sandbox/guest-pid@1`

Requests the sandbox VM's initial PID namespace so tools can see
guest processes beyond the workload container, subject to normal
process permissions. The request is a config-less singleton and
contributes to the permission surface.

## Declaration

```yaml
- type: com.docker.sandbox/guest-pid@1
  description: Give the process monitor visibility across the sandbox VM
```

## Runtime behavior

When granted, the runtime **MUST** run the composed workload, including <!-- tck: guest-pid@1/guest-namespace -->
its lifecycle hooks and exec sessions, in the initial PID namespace
of the Linux VM that hosts the sandbox. This is the VM's own namespace.
A backend without a sandbox VM refuses the request.

The grant changes PID namespace membership only. Linux capabilities,
other namespaces, and the rest of the workload's permissions follow
their own settings. Without the grant, the workload uses the runtime's
default PID isolation. Neither `privileged@1` nor `dockerd@1` includes
this grant.

A host may refuse the request. A required refusal fails resolution.
An optional refusal is skipped and recorded under the usual selection
rules.

## Composition and gate

A workload or mixin may request the grant. One accepted request applies
it to the whole composed workload. Multiple requests compose to one
grant, required if any contributor requires it.

The lock records the type in its service grants. Adding it **MUST** <!-- tck: guest-pid@1/widening-gates -->
stop for approval, including when elevation was previously granted.
Changing the effective PID namespace may require recreating the
workload container.
