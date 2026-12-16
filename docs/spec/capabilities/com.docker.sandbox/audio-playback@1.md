# `com.docker.sandbox/audio-playback@1`

Send audio from the sandbox to a destination chosen outside it. A
media player can require playback while making recording optional.

```yaml
capabilities:
  - type: com.docker.sandbox/audio-playback@1
  - type: com.docker.sandbox/audio-capture@1
    optional: true
```

The entry **MUST NOT** carry `config`, including `{}` or `null`. <!-- tck: audio-playback@1/no-config -->

## Runtime behavior

- The runtime **MUST** provide a playback interface to the workload <!-- tck: audio-playback@1/interface -->
  user when granted and withhold audio from external destinations
  without a playback grant.
  The destination can be a program or a speaker. The runtime may
  discard samples while no destination is attached.
- The runtime **MUST** stop forwarding new samples when the grant is <!-- tck: audio-playback@1/stop -->
  revoked or the sandbox stops.

The workload can play unexpected sounds, including imitations of
trusted alerts. The grant gives it no control over the choice of
destination and no access to other applications' audio on the host.

## Composition and gate

A workload, mixin or enclosing set can request this config-less
singleton. The grant applies to the composed workload, including
hooks and exec sessions. A required request wins over an optional one
for this direction alone. The usual preflight rules apply to the
playback interface. A required request does not require a speaker.

The runtime **MUST** record an accepted request in `services` without <!-- tck: audio-playback@1/independent-grant -->
adding [capture](audio-capture@1.md) unless separately granted.

Adding playback **MUST** stop for approval under the <!-- tck: audio-playback@1/widening-gates -->
[permission gate](../../SPEC-v3.md#74-permission-surface-and-the-gate),
including when capture or display is already approved.
