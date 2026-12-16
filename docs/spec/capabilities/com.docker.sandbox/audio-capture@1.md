# `com.docker.sandbox/audio-capture@1`

Receive audio from a source chosen outside the sandbox. A dictation
tool that also accepts typed text can make capture optional.

```yaml
capabilities:
  - type: com.docker.sandbox/audio-capture@1
    optional: true
```

The entry **MUST NOT** carry `config`, including `{}` or `null`. <!-- tck: audio-capture@1/no-config -->

## Runtime behavior

- The runtime **MUST** provide a recording interface to the workload <!-- tck: audio-capture@1/interface -->
  user when granted and withhold audio from external sources
  without a capture grant.
  The source can supply generated samples or a recording. With no
  source attached the interface can return silence.
- The runtime **MUST NOT** start sharing a live microphone without <!-- tck: audio-capture@1/live-consent -->
  a separate, explicit action by the user identifying the source and
  receiving sandbox. A saved grant, system microphone permission or
  an application opening the recording interface is insufficient.
  Restarting the sandbox requires a new action.
- The runtime **MUST** indicate active microphone sharing outside the <!-- tck: audio-capture@1/stop -->
  sandbox, let the user stop it there and stop forwarding new samples
  when sharing ends, the grant is revoked or the sandbox stops.

Any process with access to the interface can record while sharing is
active. Stopping sharing cannot recall audio already delivered.

## Composition and gate

A workload, mixin or enclosing set can request this config-less
singleton. The grant applies to the composed workload, including
hooks and exec sessions. A required request wins over an optional one
for this direction alone. The usual preflight rules apply to the
recording interface. A required request does not require a live source.

The runtime **MUST** record an accepted request in `services` without <!-- tck: audio-capture@1/independent-grant -->
adding [playback](audio-playback@1.md) unless separately granted.

Adding capture **MUST** stop for approval under the <!-- tck: audio-capture@1/widening-gates -->
[permission gate](../../SPEC-v3.md#74-permission-surface-and-the-gate),
including when playback or display is already approved.
