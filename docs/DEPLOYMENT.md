# Deploying the Smart Gateway

The gateway is a stateless container. It runs as an unprivileged user
(`65532:65532`, distroless) and listens on **port 8080** by default.

Because it runs unprivileged it cannot bind ports below 1024. Do not try to make
it listen on 443 directly — publish it on 443 at your load balancer, or set
`PORT` to a high port such as `8443`. Both are one-line changes.

## Two supported topologies

### 1. Terminate TLS at your load balancer (recommended)

The common production shape. Your ALB / NLB / ingress controller holds the
certificate and forwards to the container.

```
Internet ──https:443──▶ ALB (ACM cert) ──http:8080──▶ gateway container
```

- Target group protocol HTTP, port 8080.
- Health check path: `/health`.
- The address you register (`--base-url`) is the **load balancer's** public
  https URL, not the container's.

### 2. Terminate TLS inside the container

For hops that must not carry plaintext even inside your own network — for
example an EHR or interface engine pushing PHI into the Da Vinci ingress, which
is authenticated with short-lived bearer tokens. Mount a certificate and set
both variables:

```
-e PORT=8443 \
-e TLS_CERT_FILE=/etc/shn/tls/tls.crt \
-e TLS_KEY_FILE=/etc/shn/tls/tls.key \
-v /your/certs:/etc/shn/tls:ro \
-p 8443:8443
```

- Both variables are required together. Setting one without the other is a
  startup error — the gateway will not fall back to plaintext.
- TLS 1.2 is the minimum accepted version.
- A bad or unreadable certificate fails at startup with a clear message, before
  the gateway reports that it is listening.
- The certificate is read once at startup. To rotate, restart the container.
- Files must be readable by uid `65532`.
- With TLS enabled the listener also offers HTTP/2 via ALPN (standard Go
  behavior); the plain-HTTP default speaks HTTP/1.1 only. All gateway routes
  are ordinary request/response, so both protocols behave identically.

On success the startup line names the scheme:

```
gateway: role=provider holder=<id> listening on https://0.0.0.0:8443
gateway: conformance enforcement=observe
```

## Your registered address must be https

Registration **rejects** any `baseURL` that is not a publicly resolvable https
URL — this is enforced, not advisory. A gateway fronted by plain http cannot be
registered at all. Private, loopback, and link-local addresses are refused too.

This applies to responders (payer, facility) that receive delivered requests.
Originator-only participants are never dialed, but the URL must still validate.

## What is already protected without any TLS configuration

TLS protects the hop. It is not what protects the payload:

- **Payloads are encrypted end to end** to the recipient's key. Intermediaries
  route on metadata and cannot read the contents.
- **Every inbound delivery is authenticated** with a signed, single-use,
  short-TTL assertion that is verified before the payload is touched. This
  verification has no "off" state — a gateway that cannot verify it will not
  start.
- **Authority is carried separately** from the channel, in a bound token
  checked per leg. Neither substitutes for the other.

So the case for configuring TLS is defense in depth and your own network policy
— not payload confidentiality on the delivery path, which does not depend on it.

## Running more than one replica

**Multi-replica ingress is supported when `SHN_STORE_DATABASE_URL` is set.** With the
database configured, every replica of a holder shares the ingress bearer signing key
(rotated daily; issued bearers carry a `kid`; kept only where the Da Vinci ingress is
enabled — a gateway that mounts no token endpoint stores no key), the one-time-use records behind
`client_assertion` `jti` and Hub assertions, and the exchange
correlation records (kept for `EXCHANGE_TTL`, default 7 days). A token issued by one
replica verifies at any other; a replayed assertion is refused at any replica; a
restart or a rolling deploy keeps outstanding tokens valid.

Without the database the gateway signs with a key generated in memory at startup and
logs, once, at boot:

```
ingress bearer key is ephemeral (no SHN_STORE_DATABASE_URL): run a single reachable instance
```

Run exactly one reachable instance in that mode. (A companion posture summary line,
`gateway: shared state: in-process (…)` or `gateway: shared state: postgres (…)`, names
which backend the shared state came from and the exchange TTL in force.)

The demo `/scenario/*` routes — `/scenario/reset` included — keep their two-phase session
in the process that served them, with or without the database. Drive them against one
instance directly, never through the load balancer that spreads requests over replicas: a
session started on one replica cannot be completed on another, and a reset served by one
leaves the other's session state standing. Scope that load balancer to the Da Vinci
ingress paths and leave the demo surface off it.

### The signing key's trust boundary

The holder's ingress bearer signing key is stored in the database as a plaintext PKCS#8
PEM (a P-384 / ES384 private key, in `gw_ingress_key`). **Anyone who can `SELECT` from
that table can mint a bearer this gateway's ingress accepts.** The database role in
`SHN_STORE_DATABASE_URL` is therefore the signing authority for the holder's ingress
bearers, and the DSN is a credential of the same weight as a private key file: protect it
the same way.

- Require TLS on the connection to the database, and enable encryption at rest.
- Give the gateway a least-privilege role — only the `gw_*` tables it uses, no
  superuser.
- Where your deployment allows it, give each holder its own database or its own role, so
  one holder's DSN is not also the signing authority for another's ingress.
- Treat the DSN like key material in your secret store, your logs and your backups; a
  database dump contains the signing key.

To retire a key you believe is exposed, delete its `gw_ingress_key` row. Every replica
drops the key from its cache at its next refresh, within about 30 seconds: the refresh
interval, plus that reload's own round trip. From then on it refuses bearers signed with
that key and signs new tokens with another. A replica that cannot reach the database keeps
the key until a reload succeeds (see the note on such a replica at the end of "Running
more than one replica").

Point `SHN_STORE_DATABASE_URL` at the database's primary, not a read replica: the cache
treats a key missing from what it reads as deleted, so a copy that lags behind a new key's
commit would drop a live key.

### Behaviour during a database outage

If the database is unreachable when a client requests a token, `/oauth/token` answers
`503 server_error`; bearers already issued keep verifying from the replica's cache
until the database returns. **That one is retryable by the client, and the retry carries a
NEW `client_assertion`:** a `503` never returns a token, so nothing is lost by minting a
fresh assertion — which is what a `private_key_jwt` client does anyway, one per request.
Whether the previous `jti` was recorded is immaterial to such a client.

Re-sending the SAME assertion after a `503` **may be refused `401 invalid_client` as
replayed**, and that refusal is correct. The endpoint runs everything that can refuse a
request — resolving the signing key, checking the scope, producing the signature — before
it writes the assertion's one-time-use record, so those refusals leave the `jti` unspent.
But the record's write is the last step and a failure there is ambiguous: the row may have
committed with only its acknowledgment lost. The gateway cannot tell, so it answers `503`
rather than accusing an honest client — and the one rule that always holds is the fresh
assertion. An `invalid_scope` `400` is not a `503`: it is decided before the record, so the
client fixes the `scope` and retries with the assertion it already holds.

An ingress route answers `503` with diagnostic `ingress key store unavailable` and
`Cache-Control: no-store` when the shared key store cannot be read at all — a well-formed
`kid` the gateway can neither resolve nor rule out. This is distinct from the `401` an
unknown or bad credential gets: the `401` still means "your bearer is not accepted", the
`503` means "this gateway could not tell". A client may retry a `503` with the same
bearer. On `$submit` and `$questionnaire-package`, this is a FHIR
`OperationOutcome` with media type `application/fhir+json`; CDS Hooks routes retain
the JSON `{"error":"ingress key store unavailable"}` envelope.

From v1.18.0 a client's direct bearer (its own signed JWT presented as the bearer) is
single-use: the ingress records its `jti` in the same one-time-use records, so it
consults them on every call. When they cannot be read or written, the route answers
`503` with diagnostic `ingress one-time-use record unavailable` and `Cache-Control:
no-store`, in the same envelopes, rather than `401`. As on the token endpoint, the
record's write may have committed with only its acknowledgment lost, so the client's
retry carries a **fresh** JWT; re-sending the same one may be refused `401` as
replayed. An issued bearer does not consult the records and keeps verifying through
the outage. Without `SHN_STORE_DATABASE_URL` each replica keeps its own records, so a
direct bearer replayed at another replica is not caught; run more than one replica
only with the shared store.

The one-time-use records are consulted on one more path, which **refuses, fail-closed,**
for the duration of a database outage: every Hub-authenticated delivery at
`/substrate/inbound` checks its record before the request is served. Such a leg is
refused rather than served on a record the gateway could not verify. It answers `503`
rather than a denial, which makes the *cause* truthful — the sender is not told its Hub
assertion was bad — but **the request does not survive**: the Hub does not retry a
forward, so it turns the `503` into its own `502 "forward to recipient failed"` and audits
the leg as failed. A database blip at the recipient loses that delivery. The path resumes
as soon as the database returns. The retry rule is the same as on the token endpoint — a
retry needs a fresh credential (a new Hub assertion), because a `503` here can also be a
record whose write was committed but not acknowledged. Nothing retries it today: the Hub
does not re-forward.
Without `SHN_STORE_DATABASE_URL` the same records are kept in each process and no
database is involved.

### Latency and back-pressure during a database outage

Two bounds are worth knowing when you size health checks and client timeouts:

- **An ingress bearer whose `kid` is not in the replica's cache is answered immediately**
  whenever the cache holds any key. The request is not held while the replica goes
  looking: it is refused with the ordinary `401`, and the reload it needed runs in the
  background (at most one miss-driven load per second per replica, plus the 30-second
  refresh and the load the token endpoint's own key rotation makes). A lagging warm
  replica can refuse a bearer from a sibling's later rotation until a successful reload
  learns that key. The one-second throttle limits queries; it does not guarantee
  acceptance within a second or on the next request. Nothing on this path waits on the
  database, which is deliberate: the bearer
  header is read before its signature is checked, so any wait here would be a wait an
  unauthenticated caller could ask for.

  **A replica that has just started is not in that window.** Until its first load has
  *succeeded* — normally milliseconds, since it starts loading before it serves — a
  replica is *cold*: its cache has never held a snapshot, so it cannot tell an unknown
  `kid` from one it has simply not loaded yet, and it never refuses a bearer on that
  evidence. A cold replica answers a miss only from a load that **started after the
  request arrived** — the only snapshot that can be trusted to carry a key minted before
  the request — and parks the request until one completes: on the load already running
  (started by the refresh loop, or by another request), then, if that one was older than
  the request, on the next load slot. So a request that arrives before the first load
  has finished is still answered correctly, and a restart, and therefore a rolling
  deploy, accepts bearers already in flight on the first call.

  What that costs, plainly: in **both** states the miss path puts at most **one load per
  second per replica** on the database, and at most one at a time, however many requests
  arrive — the once-a-second throttle applies while cold exactly as it does while warm,
  and a load that fails is logged once. (The 30-second refresh and the token endpoint's
  key rotation are separate loads on top of that.) What the cold state adds is one **parked request per
  concurrent request**, for **at most one store timeout (2 s)** each, measured from the
  request's arrival across every wait it takes. A request that reaches that bound is
  answered with a retryable `503`, never a `401` against a live bearer. Nothing here waits
  on the database itself: the parked request waits on the load's completion signal, and
  one load serves every waiter.

  A successful load that finds **no rows** ends the cold state like any other: a
  brand-new holder whose replicas read an empty table are on the ordinary once-a-second
  bill from then on. A replica holding no key still does not answer from that empty
  snapshot: when the throttle allows, the request runs the one load itself and returns
  when it does — at most one such request per throttle second, held for at most one
  store timeout, every other miss answered at once — and so verifies the first key a
  sibling minted on the very first call if that load succeeds and includes the key.
  An armed throttle or an incomplete reload can still cause refusal.

  **Concurrent initial creators adopt one committed key.** Both the token endpoint's
  creation path and the background refresh coordinate through a holder-specific
  database transaction lock, then read the newest readable eligible key after the lock.
  Once both initial creation/adoption operations have succeeded, both replicas cache
  the same committed signing key: the first authenticated cross-replica call succeeds
  even with an armed throttle or a later reload stalled. This guarantee does not cover
  an arbitrarily lagging replica during a later rotation or older-version writers that
  do not use this coordination. Existing sibling keys stay valid until their expiry.
  Begin, lock, selection, insertion and commit share one two-second deadline; this is
  not a two-second bound on the whole token request, which has other store operations
  and existing signing/reload waits.

  What keeps a replica cold
  is only a database it cannot read: an outage that outlasts start-up keeps it cold for as
  long as the outage lasts, and while it does each request that misses parks for up to
  that one store timeout while the replica's single load stream retries once per second,
  then comes back with its retryable `503`. Size the replica's request concurrency and
  your client's timeout for that. Once the first load has succeeded the wait is gone and
  the immediate answer above is the only path there is.
- **The exchange correlation seam stops calling the database for five seconds after a
  failure** and then lets exactly one request through as a probe: success resumes normal
  operation, failure re-opens the window. The seam is best-effort by contract, so a
  skipped call costs no more than the failed call it stands in for — it just stops a
  sustained outage from putting a database round trip in front of every request. The
  one-time-use records and the signing key get no such window: they decide whether a
  caller is admitted, so they always ask.

The shared-state connection pool is sized by `SHN_STORE_MAX_CONNS` (default `8`, with a
warm floor of 2) and each connection attempt is bounded at one second, so a database that
accepts packets but never completes a handshake fails fast instead of waiting out the
operating system's TCP timeout.

The demo `/scenario/*` routes keep their two-phase session in the process that served
them. A `/scenario/reset` therefore clears the holder's shared exchange records
everywhere and the demo session state of the replica that received the call — one more
reason to put those routes behind a single instance. They are mounted on the **provider**
role only, which is why: the reset carries no credential of the network's (with
`SCENARIO_CALLERS_FILE` set it is admitted only from a caller the file names, as every
`/scenario` route is), and the payer role's mux is a public FHIR surface.

If the shared exchange records cannot be cleared — the database is unreachable —
`/scenario/reset` answers `503` with `{"error":"exchange store reset failed"}` rather than
`200`. A reset that cleared nothing must not read as a clean slate.

The payer role exposes no `/scenario/reset` route; requests return `404`.

A key row deleted from the database leaves each replica's cache at that replica's next
refresh, within about 30 seconds, and bearers signed with it are refused from then on. A replica
that cannot reach the database cannot see the deletion: it keeps verifying with the cached
key until a reload succeeds, and at most until the key's own `not_after` (24 hours, plus a
bearer lifetime and a minute). To retire the key there at once, restart that replica.

## Connection bounds

The main listener and the loopback observer stream hold a connection only while
the client on it makes progress. These are fixed bounds: there is no setting for
any of them. The Prometheus pull listener, when it is on, keeps its own: request
headers and the whole request within 10 s, the answer within 30 s, and an idle
connection closed after 60 s.

| Bound | Value | What happens past it |
| --- | --- | --- |
| Request headers | 10 s | The connection is closed. Over TLS the handshake must also finish within it. |
| Header size | 64 KiB | The request is answered `431 Request Header Fields Too Large`. |
| Idle keep-alive | 120 s | An idle kept-alive connection is closed. |
| Request body, no progress | 30 s | A body that sends no byte for 30 s is cut (main listener). |
| Request body, in all | 10 min | A body still arriving after 10 min is cut (main listener). |
| Answer, no progress | 30 s | A client that does not take the next 8 KiB of the answer within 30 s is cut (main listener). Over HTTP/2, also a connection that takes no frame (at most about 8 KiB) within 30 s. |

What these mean in practice:

- **Headers within 10 s.** Over HTTP/1.1 a client that has not sent its whole
  header block 10 s after it started is cut. Over HTTP/2 (TLS inside the
  container) a stream whose headers never complete is ended by the idle bound
  instead, at 120 s.
- **Headers up to 64 KiB.** That is the same ceiling an AWS Application Load
  Balancer places on a request's headers, and many times the size of the
  headers the network itself adds to a call.
- **Idle at 120 s.** This sits above a load balancer's usual 60 s idle timeout
  (the AWS Application Load Balancer's default), so the load balancer always
  closes an idle connection first and never sends a request on one the gateway
  is closing. If you raise your load balancer's idle timeout, keep it under 120 s.
- **Bodies by progress, not by size.** A slow upload that keeps moving is never
  cut for being slow: a large request over a slow link completes as long as no
  30 s pass without a byte and it is done within 10 min. A documentation
  attachment submission keeps its own rule instead: the whole submission must
  arrive within 30 s of the gateway starting to read it (16 MiB at the default
  ceiling, so about 4.5 Mbit/s).
  A body the gateway does not read to its end (up to 256 KiB of the rest is
  drained so the connection can be reused) is held to the same rules while it
  drains: cut after 30 s with no byte, or once the body's 10 min have passed
  (for a drain that starts within 30 s of that or later, 30 s after it starts).
- **Answers by progress, not by time.** A call whose answer takes a long time
  to prepare (a prior authorization the payer holds open, a large search) is
  never cut for the wait. Only a client that stops taking the answer once it
  is being sent is cut: the gateway sends an answer 8 KiB at a time, and cuts
  the call when a piece is not taken within 30 s (about 270 bytes a second at
  the slowest). Over HTTP/2, a connection that takes no frame (at most about
  8 KiB) within 30 s is closed, with every call on it.
- **HTTP/2.** Over TLS the gateway offers HTTP/2 with Go's standard settings,
  among them at most 250 concurrent streams on one connection. The header-size
  and idle bounds above apply to HTTP/2 too (the header limit is the header list
  size it advertises), and the main listener departs from Go's settings in one
  more field: its connection write progress bound (Go's
  `WriteByteTimeout`) is 30 s, where Go sets none. The observer keeps Go's
  settings.
- **The observer.** The loopback observer stream carries the header, header
  size and idle bounds only, so its event stream runs for as long as its
  reader stays.

With TLS at the load balancer (topology 1), the load balancer reads each
request's headers itself before it forwards the request, so slow-header
clients rarely reach the gateway. With TLS inside the container (topology 2),
clients reach the gateway directly and these bounds are what protect it.

A cut is not an exchange refusal: nothing records it as one. Each cut is
counted in `shn.gateway.listener.cuts` and logged on one line (see
MONITORING.md, "Connection cuts").

## Stopping the gateway

On `SIGTERM` or an interrupt, the gateway stops in this order, each step bounded:

| Step | Up to | When it takes time |
| --- | --- | --- |
| The listener stops taking calls and waits for the calls in flight | 5 s | calls in flight |
| The calls still running are cut, and their handlers return | 2 s | calls that outlast the listener's wait |
| The in-memory audit outbox sends what it holds | 10 s | records queued, without `SHN_STORE_DATABASE_URL` |
| A payer's requester-side binding records under way finish, or are cut and written as they stand | 1 s | a payer's reads of its CDex Task just answered |
| Queued conformance checks finish | 10 s | checks queued, at `observe` |
| The final metrics export | 5 s | OpenTelemetry export on (`OTEL_METRICS_EXPORTER=otlp`) |
| The diagnostic publisher delivers what it holds | 10 s | `DIAGNOSTIC_SINK_URL` set |
| The diagnostic publisher's last heartbeat | 1 s | `DIAGNOSTIC_SINK_URL` set |

In all, a stop takes up to 44 s, or 33 s without `DIAGNOSTIC_SINK_URL`. Give the
gateway's container a stop timeout of 45 s:

- `docker run --stop-timeout 45`;
- Docker Compose: `stop_grace_period: 45s` on the gateway's service (the bundle and the
  evaluation files under `gateway/deploy/` set it);
- Kubernetes: `terminationGracePeriodSeconds: 45` on the pod;
- Amazon ECS: `"stopTimeout": 45` on the gateway's container.

The defaults are shorter: 10 s for Docker and Compose, 30 s for Kubernetes and ECS.

A gateway killed before its stop ends loses what the remaining steps would have done:
the findings of conformance checks still queued, the metrics the final export would
have sent, the diagnostic observations not yet delivered, the audit records still
in an in-memory outbox, and the access lines of a payer's reads whose binding records were
still under way. A stop that reaches the binding records' step waits 0.5 s for them, cuts
them, and waits 0.5 s more; each read's access line is then written with what its record had
come to: `unknown` once any byte of it was written to the Hub, `other` before, and `other` while
it waits to send it again after the Hub's `503` stated it took none of it. An outbox that drains
logs how many records it holds before it starts
(`gateway: audit: stopping with <n> records in the in-memory outbox`) and reports the
same count as `AuditQueueDepth`. When the drain ends, it counts what it could not
send as `AuditAppendDroppedBy{reason=stopped}`. A gateway killed first leaves the
count it started with and no result, so what it lost is unknown rather than none.
With `SHN_STORE_DATABASE_URL` the outbox is durable: its records wait for the next
start, and the step takes no time.

## Checklist

- [ ] Container runs as `65532:65532`; certificate files readable by that uid
- [ ] TLS terminated at the load balancer, or `TLS_CERT_FILE` + `TLS_KEY_FILE` set
- [ ] `PORT` matches what the load balancer targets
- [ ] Health check on `/health`
- [ ] Registered `--base-url` is the public https address, and does not redirect
- [ ] `SHN_STORE_DATABASE_URL` set if the Da Vinci ingress routes run at more than one replica (a single reachable instance otherwise)
- [ ] That DSN and its database protected as key material — TLS, encryption at rest, least-privilege role (see "The signing key's trust boundary")
- [ ] The container's stop timeout is 45 s (see "Stopping the gateway")
- [ ] The load balancer's idle timeout is under 120 s (see "Connection bounds")
