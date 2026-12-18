# `com.docker.sandbox/open-url@1`

Request HTTP or HTTPS navigation in the runtime host's default browser.
This is an explicit host interaction grant, not browser automation or
sandbox network access. The host is the machine running the runtime,
not necessarily the CLI client machine. A remote runtime does not
silently substitute the client's browser.

- **Shape**: singleton, **config-less**.
- **Permission surface**: yes — permission to request host browser
  navigation without per-URL confirmation.

## Config

```yaml
capabilities:
  - type: com.docker.sandbox/open-url@1
```

Use `optional: true` when printing a URL for the user to open is an
acceptable fallback.

- The entry **MUST NOT** carry `config`, including an empty or null <!-- tck: open-url@1/no-config -->
  value.

## Guest interface

A conforming runtime:

- **MUST** supply an executable helper as `xdg-open` on the workload's <!-- tck: open-url@1/guest-helper -->
  `PATH`, and set `BROWSER` to its absolute path, including in later
  exec sessions. The Kit need not install a helper. Both `xdg-open URL`
  and `"$BROWSER" URL` accept exactly one URL argument.
- **MUST** make this interface available before install hooks and to <!-- tck: open-url@1/guest-interface -->
  install hooks, startup hooks, and the workload. Hooks using `BROWSER`
  declare it in `env`, following [lifecycle@1](lifecycle@1.md)'s
  environment filtering; `xdg-open` remains available on `PATH`.
- **MUST** return zero from the helper only when the host opener accepts <!-- tck: open-url@1/opener-result -->
  the request, and nonzero on validation, transport, or opener failure.
  No shell interpretation of the URL occurs.
- **MUST** refuse a required entry it cannot provide during capability <!-- tck: open-url@1/required-unsatisfiable-refused -->
  preflight, by type name, before starting the workload. An optional
  unavailable entry is skipped and recorded. A runtime without access
  to a desktop browser does not advertise the type.

The runtime chooses the helper location and guest-to-host transport.
Acceptance does not mean that a tab opened or a page finished loading;
browser and desktop failures can still happen after acceptance.

## Scope and safety

A conforming runtime:

- **MUST** reject invalid requests through both guest helper entry <!-- tck: open-url@1/invalid-requests-rejected -->
  points using the URL and argument rules below.
- **MUST** validate requests on the host, accepting only absolute <!-- tck: open-url@1/url-validation -->
  HTTP/HTTPS URLs with a nonempty host. It rejects other schemes,
  filesystem paths, embedded credentials, whitespace, control
  characters, backslashes, malformed URLs, and requests with anything
  other than one URL argument. Guest-side validation alone is not a
  security boundary.
- **MUST NOT** interpret a URL as a shell command or let the sandbox <!-- tck: open-url@1/fixed-opener -->
  select the host executable or additional opener arguments. The host
  uses a fixed opener with the URL as one argument, protected from
  option interpretation.
- **MUST** bound request size, request duration, concurrent pending <!-- tck: open-url@1/bounded-requests -->
  requests, and the sign-in callback listeners one sandbox holds at
  once, and rate-limit browser launches. Exact limits are runtime
  policy; exceeding them fails rather than accumulating unbounded work,
  host ports, or browser processes.
- **MUST NOT** log raw URLs, including sign-in callback URLs, in <!-- tck: open-url@1/url-private -->
  runtime diagnostics or audit records. Query parameters and fragments
  can contain authentication codes.
- **MUST** stop admitting requests when the grant is revoked or the <!-- tck: open-url@1/revoked -->
  sandbox stops. Revocation does not close tabs already opened.

This permission can navigate to malicious sites and use the browser's
cookies, authenticated sessions, and local-network access. Sandbox
network policy does not govern browser traffic. Validation applies to
the initial URL, not redirects, downloads, or external-app prompts the
browser subsequently handles. Only grant it to trusted workloads.

The capability supplies no browser control, DOM access, page contents,
cookies, clipboard access, or host file opening. Localhost URLs refer
to the host, not the sandbox. Use a separately published port for a
sandbox web server. The one exception is the callback of a sign-in
the workload started, which the runtime delivers as
[Sign-in callbacks](#sign-in-callbacks) describes.

## Sign-in callbacks

A native app signs in with OAuth by opening an authorize URL whose
`redirect_uri` points at a listener the app started on loopback
([RFC 8252 §7.3](https://www.rfc-editor.org/rfc/rfc8252#section-7.3)).
Inside a sandbox that listener is on the guest's loopback, which the
host browser cannot reach, so the runtime receives the callback on the
host and hands it to the workload that started the sign-in.

A request is a **sign-in request** when its URL carries a top-level
`redirect_uri` query parameter whose value is an `http` URL with host
`localhost` or `127.0.0.1` and an explicit port N from 1 to 65535,
and a nonempty top-level `state` query parameter. Every other request
opens the browser with no listener. The `state` requirement keeps the listener
from accepting a callback meant for any other flow, such as a host
app's sign-in on the same port.

A workload that starts a sign-in **MUST** use a fresh, unpredictable <!-- tck: open-url@1/fresh-state -->
`state` for every sign-in
([RFC 6749 §10.12](https://www.rfc-editor.org/rfc/rfc6749#section-10.12)),
so its callback can never match another sign-in's. The runtime's
refusal of a reused `state` below then only catches a misbehaving
client.

A callback carries its result in the redirect's path and query, the
query response mode native apps use. The runtime delivers only those.
A flow that returns its result in a POST body
(`response_mode=form_post`) is not supported: its callback has no
`state` in the query, so it is not delivered.

A conforming runtime:

- **MUST**, for a sign-in request, listen on port N at every host <!-- tck: open-url@1/callback-listener -->
  loopback address the browser may use for the redirect's host
  (`127.0.0.1` for `localhost`, and `::1` too when the host has an
  IPv6 loopback; a host with IPv6 disabled has no `::1` for the browser
  to use either) before the browser opens,
  and accept only a callback that carries the `state` the state rule
  below assigns to that sign-in. Holding only one address
  would let another host program on the other receive the code. It listens on N itself, never a remapped
  port: providers register a fixed loopback port (OpenAI's is 1455)
  and reject a redirect to any other. A callback with a different or
  missing `state` is not delivered.
- **MUST** refuse a sign-in request whose port N is unavailable at any <!-- tck: open-url@1/callback-port-taken -->
  of those host addresses, before the browser opens, with a message
  that names the port and what to do. The message is the same whether another sign-in,
  including another sandbox's, or another program holds the port, so
  one sandbox cannot learn whether another is signing in; the host's
  own diagnostics keep the cause. The helper prints that message and
  exits nonzero, so the user sees why sign-in did not start. No other
  port is substituted. The requesting workload's own earlier sign-in
  on N does not make N unavailable: the newer request replaces it, as
  the closing rule below describes.
- **MUST**, for a sign-in request, replace the `state` the workload <!-- tck: open-url@1/callback-state-wrapped -->
  sent with a fresh, unpredictable value the host chooses for that
  sign-in before the browser opens, and keep on the host a mapping from
  that value to the sign-in: its sandbox, its start time, and the
  workload's `state`. Only the `state` value changes; the rest of the
  URL is opened as the workload sent it. A callback is accepted only
  while its `state` is the live host value of that listener's sign-in,
  and the workload's `state` is put back before the callback is
  delivered, so the workload sees the value it chose. A late redirect
  meant for one sign-in can then not be accepted by another, even one
  that reused the workload's `state`. A sign-in request whose URL also
  carries a top-level `request` or `request_uri` parameter is opened
  unchanged instead, and its callback is accepted on the workload's
  own `state`: there the provider checks the `state` inside a signed
  request object or keeps it itself, so replacing it would break the
  sign-in. The reused-`state` refusal below still guards those.
- **MUST** limit how long one sandbox holds a port with sign-ins that <!-- tck: open-url@1/callback-reservation-capped -->
  end without a callback: at most 30 minutes in any 60 minutes per
  port. A further sign-in request from that sandbox for the port is
  refused with a message that names the port and when it frees, so a
  workload cannot keep a host port reserved by re-requesting it.
- **MUST** refuse a sign-in request whose `state` equals that of <!-- tck: open-url@1/callback-state-reuse-refused -->
  another sandbox's sign-in on the same port, active or ended in the
  last 15 minutes, or of one of the same sandbox's sign-ins on that
  port that ended in the last 15 minutes. The refusal comes before the
  browser opens, with a message that names a reused `state` as the
  cause without repeating it. A delayed redirect meant for the earlier
  sign-in would otherwise be accepted by the new one. The same
  workload's newer request with the same `state` replaces its own
  active sign-in instead, as the closing rule below describes, so a
  client that retries its sign-in is not refused.
- **MUST** deliver a callback only to the workload whose sign-in <!-- tck: open-url@1/callback-requester-only -->
  request started the listener, which then replays it to its own
  listener on guest loopback port N. No other workload, exec session,
  or sandbox receives it.
- **MUST** replay a callback only to a guest listener that belongs to <!-- tck: open-url@1/callback-recipient-verified -->
  a process that started the sign-in. When the request is made the
  helper records those processes: its ancestors, with process 1
  included only when it ran the helper directly, as a workload that is
  its sandbox's main process does. Process 1 reached as a further
  ancestor is not recorded, since it adopts every orphaned process and
  would otherwise count as the starter of a sign-in it never made.
  Before replaying, the helper checks that every guest listener that
  loopback port N reaches belongs to one of them. A listener that
  belongs to another process, or whose owner cannot be read, does not
  count; the helper then does not replay, and the browser page says
  the code was not handed over because the program on port N did not
  start the sign-in. Otherwise a process that bound N after the
  requester closed it would receive the code.
- **MUST** close the host listener once the first callback is delivered, <!-- tck: open-url@1/callback-listener-closed -->
  15 minutes after it started, when the requesting workload stops
  collecting before any callback has arrived (no collect request for
  longer than two collect waits, as when the workload exits), when the
  same workload's newer sign-in request for the same port replaces it,
  and when the sandbox stops or the grant is revoked.

A callback is delivered when the helper reports its result. Until then
the host serves the same callback to every collect request, so a
response lost in transit is served again, and the inactivity rule no
longer applies, so a replay that takes up to its 20-second bound is not
cut short. When no callback has arrived by the 15-minute timeout, the
workload receives a synthetic callback on the `redirect_uri`'s own
host, port, and path (`/` when the path is empty) whose query is
`error=timeout`, an `error_description`, and the workload's `state`, so
an app that checks `state` and serves only its redirect path still
stops waiting. The redirect's own query is not repeated. A callback
that arrived before the timeout is kept and served instead. When the
sandbox stops or the grant is revoked, a callback not yet delivered is
discarded, and later collect requests get no callback.

The workload's own listener on guest port N is the workload's to close;
the runtime only ends its host side. Sandbox network policy does not
govern callback delivery, as it does not govern the browser traffic
the callback completes: the callback comes from the host browser, not
from the sandbox. A granted workload can therefore start a sign-in at
any provider the host browser is signed in to and receive the
authorization code, which is one more reason to grant this capability
only to trusted workloads. Any host process that can reach port N and
knows the host's `state` for the sign-in can also present a callback. Whether a sign-in
request is accepted or refused also tells the workload whether host
loopback port N is free, and the workload holds the ports its
sign-ins claim for as long as those sign-ins last. Both come with the
grant.

The helper returns as soon as the host answers the open request and
collects the callback in the background, so a caller that waits for
`xdg-open` to exit is not held for the whole sign-in. Its exit status
still reports only whether the host accepted the open request.

### Helper exchange

The runtime supplies the helper, but a guest image can carry a helper
from a different release than its host, so the two sides need a fixed
exchange to interoperate. `<endpoint>` below is the URL the helper
sends its open request to.

A runtime whose helper reaches the host over HTTP **MUST** use this <!-- tck: open-url@1/callback-exchange -->
exchange:

1. **Ask to collect.** A helper that can collect callbacks sends
   `X-Sbx-Open-Url-Collect: 1` on its open request. When a listener
   started, the `200` response body is JSON
   `{"callback":{"ticket":"<base64url>","port":N}}`. The ticket is
   unguessable and names this one sign-in. Without the header the host
   still listens, so a taken port is still refused, but delivers
   nothing into the sandbox and tells the browser that the sandbox's
   helper cannot complete sign-in.
2. **Refusal.** A sign-in request whose port is taken gets `409` with a
   `text/plain` body carrying the message above, and one that reuses
   a `state` gets `409` with a `text/plain` body saying so. One from a
   sandbox
   already waiting on as many sign-ins as the runtime allows it gets
   `429` with a `text/plain` body saying so and asking the user to
   finish or cancel one. One from a sandbox that has held the port as
   long as the reservation limit allows gets `429` with a `text/plain`
   body naming the port and when it frees. One whose listener cannot
   start for any other
   reason gets `502` with a `text/plain` body naming the port and
   pointing at the host's diagnostics. The helper prints the body and
   exits nonzero in each case. When the listener started but the
   browser could not be opened, the host instead answers `502` with
   JSON
   `{"error":"<message>","url":"<authorize URL>","callback":{"ticket":"<base64url>","port":N}}`
   and keeps the listener. `url` is the authorize URL as the host
   would have opened it, carrying the host's `state` where the host
   replaced it: the URL the workload printed carries its own `state`,
   whose callback the host then does not accept. The helper prints the message and `url` for the
   user to open by hand, exits nonzero, and collects as usual; the
   callback from that URL is accepted like any other.
3. **Collect.** The helper sends `GET <endpoint>/callback` with
   `X-Sbx-Open-Url-Ticket: <ticket>`. As soon as a callback is
   available the host answers `200` with the callback URL, the
   workload's `state` restored, as `text/plain` (`http://<host>:N/<path>?<query>`, where `<host>` is
   `localhost` or `127.0.0.1` as the browser used), and it answers
   each later collect request with the same callback until the helper
   reports. While none is available it holds the request for a
   runtime-chosen time of at most 60 seconds, then answers `204` (the
   helper polls again). It answers `410` once the sign-in has ended,
   including after the helper has reported and after the grant is
   revoked (the helper stops).
4. **Report.** After replaying the callback to that host and port on
   its own loopback, the helper sends `POST <endpoint>/callback/result`
   with the same ticket header and the workload listener's HTTP status
   as a decimal body, `0` when the replay got no HTTP response (the
   connection was refused, or no answer came in time), or `refused`
   when the recipient check above failed, because a listener that port
   N reaches belongs to a process that did not start the sign-in or
   its owner cannot be read, and the helper did not replay. The report
   acknowledges delivery, and the host uses it to tell the browser
   whether sign-in succeeded, was answered with an error, or never
   reached the workload. The helper gives up on its replay after 20
   seconds, and the browser page waits up to 40 seconds for the
   report, so a slow workload listener still reports in time; with no
   report by then, the page says the sandbox did not confirm the
   sign-in reached the workload.

## Composition

A workload, mixin, or enclosing set can request this capability.
Identical declarations collapse. A required declaration wins over an
optional one; the composed request is optional only when every
requester can tolerate its absence.

## Gate

Presence is permission surface, represented as the type in the services
list because there is no config. Adding the capability widens the
grant. Optionality and display metadata do not change that permission.
There is no implied network-policy or port grant. The host loopback
listener a sign-in request opens belongs to the open-url grant, lasts
only as long as [Sign-in callbacks](#sign-in-callbacks) allows, and
publishes no port.

Sign-in callbacks were added to this version after it first shipped.
A runtime that adopts them delivers sign-in codes to sandboxes granted
this capability before the change, without a new gate decision: the
grant already let the workload open authorize URLs in the signed-in
host browser, and the callback returns only the code that browser
issues to that sign-in.
