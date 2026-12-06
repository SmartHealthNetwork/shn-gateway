# Integration guide

Every gateway role requires a real system of record — `FHIR_DATA_URL` is required at
boot; there is no built-in in-process persona stub to fall back on for a no-backend
first run any more. The one exception, from shn-gateway v0.58.0, is a payer whose own
system answers every exchange (native-forward mode, below): it may keep no system of
record at all. To carry **your** data, point the gateway at your systems through
connectors. This applies to both sides: a provider reads the clinical and coverage data
it originates from; a payer's Da Vinci legs forward to the payer's own system by default
(see [Payer decisioning](#payer-decisioning) — there is no built-in decision policy, and
in-process decisioning is an advanced Go-integration path, not a config-only one).

For the field-by-field reference of every environment variable mentioned
below, see [CONFIGURATION.md](CONFIGURATION.md).

- [The common case — point at your FHIR server (no code)](#the-common-case--point-at-your-fhir-server-no-code)
- [Authenticating to your backend (SMART Backend Services)](#authenticating-to-your-backend-smart-backend-services)
- [Provider-data origination](#provider-data-origination)
- [Native Da Vinci ingress](#native-da-vinci-ingress)
  - [Calling the ingress from your EHR](#calling-the-ingress-from-your-ehr)
- [Documentation for a prior authorization (CDex)](#documentation-for-a-prior-authorization-cdex)
- [A non-FHIR backend (custom connector)](#a-non-fhir-backend-custom-connector)
- [Payer decisioning](#payer-decisioning)
- [Native-forward payer mode](#native-forward-payer-mode)
- [Provider DTR population](#provider-dtr-population)
- [Durable claim state](#durable-claim-state)
- [Seed your own FHIR server](#seed-your-own-fhir-server)

---

## The common case — point at your FHIR server (no code)

If your backend exposes **FHIR R4** (Epic, and increasingly Availity /
Surescripts — the CMS-0057 direction), you write **no code**. Set `FHIR_DATA_URL`
to your US Core FHIR base URL and, if it requires authenticated access, the SMART
Backend Services credential block:

```sh
docker run --rm \
  -e SHN_DISCOVERY_URL=https://accounts.shn-preview.org/discovery \
  -e ROLE=provider \
  -e FHIR_VALIDATE_URL=https://your-hapi.example.com/fhir \
  -e FHIR_DATA_URL=https://fhir.your-org.example.com/r4 \
  -e FHIR_TOKEN_URL=https://fhir.your-org.example.com/oauth2/token \
  -e FHIR_CLIENT_ID=shn-gateway \
  -e FHIR_CLIENT_KEY=/etc/shn/client-key.pem \
  -e FHIR_CLIENT_ALG=ES384 \
  -e SHN_SECRETS=/etc/shn/bundle \
  -v "$PWD/provider-bundle:/etc/shn/bundle:ro" \
  -v "$PWD/client-key.pem:/etc/shn/client-key.pem:ro" \
  -p 8080:8080 \
  shn-gateway
```

`FHIR_CLIENT_KEY` is a **path to a mounted PEM file**, not the key text. See
[Authenticating to your backend](#authenticating-to-your-backend-smart-backend-services)
for creating that key pair and registering its public key with your server.

Trust anchors, the Hub/authz/registrar, and the consent/audit/PHG planes are all
resolved from `SHN_DISCOVERY_URL` — nothing else to wire. Payer routing resolves
off your own patients' Coverage by default (`FeedPayerRouter`, see
[CONFIGURATION.md](CONFIGURATION.md#per-role)); set `PAYER_DIRECTORY` only if you
need the static override.

## Authenticating to your backend (SMART Backend Services)

Wherever the gateway connects **out to a server you run** — your FHIR system of
record (`FHIR_CLIENT_*`, above), a Da Vinci payer endpoint in
[native-forward mode](#native-forward-payer-mode) (`PAYER_DAVINCI_*`) or the SDC
`$populate` engine behind `PROVIDER_DTR_POPULATE_URL` (`PROVIDER_DTR_POPULATE_*`) — it
authenticates the same way, as an OAuth2 `client_credentials` client — by default a
**SMART Backend Services** signed JWT assertion (`private_key_jwt`).

The gateway supports two client-auth modes at this edge, exactly one per
credential block. **`private_key_jwt` (asymmetric, preferred):** the gateway signs
each token request with a private key (ES384 or RS384) — register the public key
on that client at your authorization server and point the gateway at your private
key (below); the private key never leaves your environment. **`client_secret_post`
(shared secret):** for authorization servers that can issue only a `client_id` +
`client_secret`, set `*_CLIENT_SECRET` instead of the key/alg pair. The secret's
value goes in the env var directly — it is **not a path**, unlike `*_CLIENT_KEY`.
Prefer `private_key_jwt` whenever your server supports asymmetric registration.

**The client identity is yours, not the network's.** The gateway is just a
client of *your* authorization server, exactly like any other backend
integration. Nothing is issued by the network operator: your **public** key is
registered at your authorization server, and the **private** key never leaves
your environment. (From shn-gateway v1.10.0 a payer's gateway also signs its calls
to the payer's CDS service with the same `PAYER_DAVINCI_CLIENT_KEY`, as a CDS Hooks
client JWT, and serves that key's **public** JWK Set at `GET /cds-client/jwks.json`
for the CDS service to verify them: see
[CDS Hooks client authentication](CONFIGURATION.md#cds-hooks-client-authentication-payer_davinci_cds_auth).)
Three steps:

1. **Generate an asymmetric key pair** — EC P-384 (for `ES384`) or RSA (for
   `RS384`). For example, with `openssl`:

   ```sh
   # EC P-384 private key — use with ALG=ES384
   openssl ecparam -name secp384r1 -genkey -noout -out client-key.pem
   # the matching public key, to register with your authorization server
   openssl ec -in client-key.pem -pubout -out client-pub.pem
   ```

2. **Register the public key** (`client-pub.pem`) with your authorization server
   as this client's key, and note the **client id** it is registered under. Most
   servers take the public key as a JWK / JWK Set — convert the PEM if yours
   does.

3. **Point the gateway at the private key and that client id.** The
   `PAYER_DAVINCI_*` names are shown here; the `FHIR_CLIENT_*` set is identical:

   ```sh
   -e PAYER_DAVINCI_TOKEN_URL=https://auth.your-backend.example/oauth/token \
   -e PAYER_DAVINCI_CLIENT_ID=<the client id from step 2> \
   -e PAYER_DAVINCI_CLIENT_KEY=/etc/shn/client-key.pem \
   -e PAYER_DAVINCI_CLIENT_ALG=ES384 \
   -v "$PWD/client-key.pem:/etc/shn/client-key.pem:ro"
   ```

Worth checking:

- **`*_CLIENT_KEY` is a file path, not the key text.** Mount the PEM file into
  the container and give its path; an inline PEM string is not read as a key.
- **`aud`.** The gateway sets the assertion's `aud` to your `*_TOKEN_URL`, so
  that must be the exact audience your authorization server expects.
- **Scope.** The gateway requests `*_SCOPE` (default `system/*.read`). Make sure
  it is a scope your server actually grants this client, in the scope syntax it
  expects. `system/*.read` covers the read-only legs (coverage eligibility, CRD,
  DTR); PAS submit and update always forward too, so on a payer gateway widen it
  to include the write a claim submission needs.
- **Optional `*_CLIENT_KID`.** Set it only if your server pins a specific key id
  in the assertion header.
- **A `401` gets one fresh token (from shn-gateway v1.9.0).** The gateway keeps the
  token your authorization server issues until shortly before its `expires_in`. If your
  server answers a request with `401` before then (it revoked the token, or it expires
  tokens sooner than it says), the gateway drops that token, fetches a new one and sends
  the same request once more, byte for byte the same apart from `Authorization`, as a
  direct SMART client does. So your system may see a request twice when it answers `401`
  to an expired token. Only once: a `401` to the fresh token too is your system's answer,
  and is passed back as it is; if the fresh token cannot be obtained, your system's first
  `401` is the answer. A `403`, or any other status, is never resent. A system that
  answers `401` for a reason other than the token (a key it checks in front of the token,
  a scope it never grants) therefore costs a token request and a second send for each
  request: fix that `401` at its cause. Before v1.9.0 the gateway kept sending the cached
  token until it aged out.
- **A token request follows no redirect (from shn-gateway v1.9.0).** The token request to
  your authorization server is never redirected, whatever the redirect's origin or code:
  its body is your client's credential (the client secret, or the signed assertion), and
  OAuth defines no redirect of it. Any `3xx` answer fails the token request as a token
  endpoint that does not answer fails it, so the call that needed the token is not sent;
  the failure names the answer's status and the origin its `Location` named, if any, never
  its path or query.
- **A request that carries a body follows no redirect to another origin (from
  shn-gateway v1.10.0).** A forwarded operation (a PAS, CRD, DTR, eligibility or CDex
  request) and a `$populate` request go only to your registered endpoint: when your
  system answers one with a redirect to another origin (another scheme, host or port),
  whatever its code, the gateway does not send it there. A forwarded operation is
  refused `502` on routing, and the requester is told your system received it, since it
  answered; the reason names the redirect's origin, never its path or query, and your
  gateway logs it, so point your registered endpoint at the final address. A `$populate`
  request fails at its transport (`cross_origin_refused`). A redirect within your
  system's own origin is followed as before when it keeps the request's method and
  body (a `307` or `308`).
- **A redirect that would change the request is not followed (from shn-gateway
  v1.11.0).** When your system answers a request that carries a body (a forwarded
  operation or a `$populate` request) with a `301`, `302` or `303` within its own
  origin, following it would send your system a `GET` with no body, a request nobody
  made, and the message would be lost. The gateway does not
  follow it: your system's own `3xx` and its body are the answer, carried to the
  requester as any answer that is not a `2xx` is, and your gateway logs the status for
  you. Answer with a `307` or `308`, which keep the method and body, or point your
  registered endpoint at the final address. A front end that answers a `POST` with a
  redirect to a sign-in page shows the requester that `302`, never the page. A read (a
  `GET` or `HEAD` with no body) follows a `301`, `302` or `303` as before.
- **Redirects (from shn-gateway v1.9.0).** When your system answers a call with a
  redirect, the gateway follows it as a direct client would, with two rules, whether or
  not the call carries a token. A
  redirect to another origin (another scheme, host or port), of a read (a `GET` or `HEAD` with no body)
  from v1.10.0, is followed without
  `Authorization`, whatever set it, and without any header `PAYER_DAVINCI_BACKEND_HEADERS`
  configures: the token was issued for your system, and those headers configured for it,
  so neither is sent elsewhere. From v1.12.0, such a hop carries no header at all but
  `Accept`, `Accept-Language` and `User-Agent`, what any client sends any server: no
  header the gateway sets for your system (such as `X-SHN-Requester` or
  `X-Correlation-Id`), no `Referer`, and no `PAYER_DAVINCI_BACKEND_HEADERS` header,
  even one named `Accept-Language` or `User-Agent`. Every later hop of the chain is sent
  the same way, even when it leads back to your system: another origin chose that hop.
  A chain of redirects within your system's origin keeps every header. A `401`
  from another origin, or from your system to a hop back, is the answer, with no fresh
  token fetched. A redirect from `https` to `http` is never followed, whatever its origin: a
  `307` or `308` would send the request's body in cleartext. A read your system
  redirects that way fails, as a read your system cannot answer does; a forwarded
  operation (a PAS, DTR, CRD or CDex request) is refused on message integrity, and the
  requester is told your system received it, since it answered. The access line's
  `backend.redirects` names each redirect by its class.

## Provider-data origination

For testing and onboarding, `ORIGINATION_PROFILE=provider-data` lets the gateway
originate the use cases itself through its `/scenario` routes: it reads each
exchange's order and clinical data from your FHIR system of record
(`FHIR_DATA_URL`) and builds the CRD/DTR/PAS exchange. It is a test tool. It is
not offered as a way to send your production exchanges, which come from your own
Da Vinci system through the [native Da Vinci ingress](#native-da-vinci-ingress).

`ORIGINATION_PROFILE=provider-data` requires `PROVIDER_DTR_POPULATE_URL` — a real
SDC `Questionnaire/$populate` engine. The gateway resolves the payer's DTR
questionnaire by running its prepopulation CQL against your data, rather than by
asking you to answer the questionnaire yourself; that is what makes the
originated request genuinely conformant rather than a canned shape. See
[Provider DTR population](#provider-dtr-population) below for how to point this
at an engine you operate.

## Native Da Vinci ingress

If your EHR or reference implementation is **already** Da Vinci-conformant —
speaking CDS Hooks `order-sign`, `order-select` and `order-dispatch` (CRD),
`Questionnaire/$questionnaire-package` (DTR), and `Claim/$submit` (PAS) natively —
point it at the gateway's own
ingress instead of `provider-data` origination. Your systems call the gateway
directly, inside your own boundary; the gateway forwards your EHR's own request
bytes through to the Hub. It removes `fhirServer` and `fhirAuthorization` (the
payer never gets a route or a credential into your systems; by default the
gateway itself reads a coverage through `fhirServer`, your EHR's own FHIR server,
to choose the payer when the request carries none and your system of record does
not hold the member, and from shn-gateway v0.61.0 carries what it routed by as the
request's `prefetch.coverage`: your server's Coverage records and the payor Organization
routing resolved for them,
byte for byte (so any reference they hold, an absolute one on your server included, is
carried as written), in a `searchset` the gateway writes with `urn:uuid:` entry addresses and
none of your server's links or entry addresses outside those records (except that the payor
Organization your Coverage names by an absolute reference on your `fhirServer` base gets that
reference, already in the Coverage, as its `fullUrl`) (before v0.61.0 it carried nothing it read); your server must answer that
read in JSON (`application/fhir+json` or `application/json`), with headers of at most 64 KiB
and a body of at most 512 KiB; `CDS_FHIR_SERVER_READ=off` turns the read off: see
[Reading the coverage through `fhirServer`](CONFIGURATION.md#reading-the-coverage-through-fhirserver)),
and by default adds nothing else: send every prefetch value
you want the payer to see. With `ENRICH_NATIVE_REQUESTS=true` it adds the prefetch
values the request leaves out, read from your own system of record — never made up.
See [CDS Hooks prefetch](CONFIGURATION.md#cds-hooks-prefetch) for the rules. The
gateway's `GET /cds-services` lists one service per hook (`shn-order-sign`,
`shn-order-select`, `shn-order-dispatch`); post each CDS Hooks request to the service
for its hook. The payer's answer comes back exactly as the payer sent it.
A `$questionnaire-package` request is carried as your EHR sent it; with
`ENRICH_NATIVE_REQUESTS=true`, your Coverage and Patient are appended when it carries
none. A Coverage a request leaves out is read from your system of record either way,
to choose the payer. A Coverage read from your system of record only to choose the payer
is not sent, so a CDS Hooks request with no `prefetch.coverage`, for a member your system
of record holds, reaches the payer with no Coverage (one read through `fhirServer` is
carried, as above), and gets
whatever the payer's own system answers for it (a payer's gateway carries it as sent).
Send `prefetch.coverage`, with a payor that names the payer (its
identifier, or a payor Organization carrying it in the same prefetch), when you want
the payer to decide on the member's coverage. A signature inside a message travels untouched, apart from
the documentation return address re-keyed as [below](#documentation-for-a-prior-authorization-cdex);
HTTP-level signatures are not carried, so sign inside the payload when you need an
end-to-end signature. To have values added, the request's patient must be named by the
network member id; see the member id limitation in
[CDS Hooks prefetch](CONFIGURATION.md#cds-hooks-prefetch).

From shn-gateway v1.15.0, an EHR that keeps one base per payer, as a directly integrated
EHR does, configures each payer's base on the gateway,
`{PROVIDER_DAVINCI_INGRESS_BASE_URL}/pas/payer/{payer}`, and sends `Claim/$submit` and
`Claim/$inquire` there, and discovers the token endpoint at its
`.well-known/smart-configuration`: the request goes to that payer whatever its Coverage names,
and a Coverage naming another payer, or one the gateway cannot resolve, is noted, never
refused. The payer's base serves no CapabilityStatement yet (see
[A payer's PAS base](CONFIGURATION.md#accept-da-vinci-requests-from-a-provider-ehr-provider-optional)).
A Subscription sent to the plain base names no payer, so it is refused, naming
`/pas/payers`, where the payers' bases that take one are listed; from v1.16.0, without
`PROVIDER_PAS_SUBSCRIPTION`, it says instead that the gateway takes no Subscription to the PAS
topic at any payer's base.

See [`PROVIDER_DAVINCI_INGRESS` and related variables in
CONFIGURATION.md](CONFIGURATION.md#accept-da-vinci-requests-from-a-provider-ehr-provider-optional)
for the full field reference, the SMART Backend Services inbound authentication
model, and the private-integration rule (this ingress is never a public-internet
surface — only the gateway↔Hub leg is).

### Calling the ingress from your EHR

The ingress is the one place where a system **you** run authenticates *to the
gateway* — everywhere else in this guide, the gateway authenticates to you. Two
things are easy to conflate here:

- The **secrets bundle** (`SHN_SECRETS`: `manifest.json`, `sign.key`, `enc.key`)
  is the gateway's own identity toward the SHN network. The gateway uses it to
  authenticate *itself* to the Hub. It is never turned into a bearer token, and
  your EHR or integration engine never touches it.
- **Inbound** requests authenticate against a small **SMART Backend Services**
  authorization server built into the gateway. It issues its own bearers at
  `POST /oauth/token`, and the only clients it trusts are the ones you list in
  `INGRESS_CLIENTS_FILE`. It does not accept tokens from any other issuer, and
  nothing for this side is issued by SHN.

Four steps, all on your side:

1. **Generate a key pair for the calling system** — EC P-384 (`ES384`) or RSA
   (`RS384`), exactly as in
   [Authenticating to your backend](#authenticating-to-your-backend-smart-backend-services)
   step 1. The private key stays with the caller.

2. **Register its public key with the gateway.** Add an entry to the JSON array
   in `INGRESS_CLIENTS_FILE` (the `client_id` is any string you choose) and
   restart the gateway:

   ```json
   [
     {
       "client_id": "my-ehr",
       "alg": "ES384",
       "public_key_pem": "-----BEGIN PUBLIC KEY-----\n...\n-----END PUBLIC KEY-----\n",
       "scopes": ["system/Davinci.write"]
     }
   ]
   ```

   `GET {PROVIDER_DAVINCI_INGRESS_BASE_URL}/.well-known/smart-configuration`
   confirms the ingress is up and reports the exact `token_endpoint` to use.

3. **Exchange a signed assertion for a bearer.** Sign a JWT with the private key
   from step 1 — standard SMART Backend Services / RFC 7523 client
   authentication — and POST it form-encoded to the token endpoint:

   | Claim | What the gateway requires |
   |---|---|
   | header `alg` | the `alg` you registered (`ES384` or `RS384`); anything else is rejected |
   | `iss`, `sub` | both your `client_id` |
   | `aud` | exactly the `token_endpoint` from `smart-configuration`, i.e. `{PROVIDER_DAVINCI_INGRESS_BASE_URL}/oauth/token` — pinned from config, not taken from the request's `Host` |
   | `exp` | required, and at most 5 minutes in the future |
   | `jti` | required and unique — each assertion is accepted once |

   ```sh
   BASE=https://gateway.internal.example   # your PROVIDER_DAVINCI_INGRESS_BASE_URL
   curl -s "$BASE/oauth/token" \
     -d grant_type=client_credentials \
     -d client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer \
     -d client_assertion="$ASSERTION" \
     -d scope=system/Davinci.write
   # → {"access_token":"eyJ…","token_type":"bearer","expires_in":300,"scope":"system/Davinci.write"}
   ```

   `scope` is optional; if you send one it must be among the client's registered
   `scopes`. From shn-gateway v1.10.0 it may be a set, separated by single spaces, each one
   registered for the client; the answer's `scope` states the set granted. From shn-gateway
   v1.16.0 a request that names no `scope` is granted every scope the client is registered for
   (a client registered with no `scopes` is registered for `system/Davinci.write`), and the
   answer's `scope` says which; earlier releases granted it none. Bearers live
   **5 minutes**. Without `SHN_STORE_DATABASE_URL` they are
   signed with a key the gateway generates at startup, so a restart invalidates
   outstanding bearers — fetch one per run rather than caching across sessions; with
   the store DSN set the signing key is shared and outlives a restart.

   A `503` from the token endpoint means the gateway could not complete the issuance —
   not that your credential was refused. It never returns a token, so **retry with a
   newly minted `client_assertion`**. Mint one per request (the `private_key_jwt` norm)
   and a `503` costs you nothing. Re-sending the same assertion may be refused `401` as
   replayed: the gateway cannot always tell whether the one-time-use record for that `jti`
   was written before the failure, so it will not promise you that one back. An
   `invalid_scope` `400` is different — it is decided before the `jti` is recorded, so fix
   the `scope` and retry with the assertion you already hold.

4. **Call the ingress with the bearer:**

   ```sh
   curl -s "$BASE/Claim/\$submit" \
     -H "Authorization: Bearer $TOKEN" \
     -H 'Content-Type: application/json' \
     --data-binary @pas-bundle.json
   ```

   The header is `Authorization: Bearer <token>`. From shn-gateway v0.62.0 the
   scheme is matched without regard to case (RFC 7235), so the token answer's
   `token_type` (`bearer`) can be used as it is; earlier releases accept only
   `Bearer`. A missing or rejected bearer returns `401` with the body
   FHIR `OperationOutcome`, whose issue diagnostic is
   `ingress authentication required`.
   From shn-gateway v1.18.0 that `401` also carries the RFC 6750 challenge:
   `WWW-Authenticate: Bearer error="invalid_token"` when a bearer was presented,
   whatever made it unacceptable, and `WWW-Authenticate: Bearer` when none was.

   From shn-gateway v1.16.0 each route takes a bearer granted a scope that permits it:
   `system/Davinci.write` permits every route but a `Subscription`, and each route's own scope (such as
   `system/Claim.write` for `$submit`, or `system/Questionnaire.read` for DTR) permits that
   route. A bearer granted neither is refused `403` with `WWW-Authenticate: Bearer
   error="insufficient_scope", scope="<the route's own scope>"`. A client registered as in step 2,
   or with no `scopes`, holds `system/Davinci.write` and reaches every Da Vinci route as before;
   a `Subscription` at the plain base, or with `PROVIDER_PAS_SUBSCRIPTION` at a payer's PAS base,
   takes a Subscription scope instead. The routes, their scopes and the wildcard and DTR
   spellings the ingress reads are listed in
   [CONFIGURATION.md](CONFIGURATION.md#each-routes-own-scope).

   `$submit` and `$questionnaire-package` return a relayed success with the media
   type the payer's system stated from v1.10.0 (`application/fhir+json` before, and
   when it states none or one no header can carry), and `application/fhir+json`
   for locally generated errors. Local errors carry an
   `OperationOutcome` with `issue[].severity`, `code`, and `diagnostics`; status
   codes retain their authentication, subject, routing, and availability meanings.
   A framed upstream refusal keeps the upstream status, body, and media type. From
   v1.10.0 a counterpart gateway's own refusal on these routes is itself an
   `OperationOutcome` (`application/fhir+json`), so the routes answer a client
   with one error shape whichever gateway refused; a counterpart on an earlier
   release still sends `{"error": …}`, relayed as it arrived.
   CDS Hooks routes retain JSON responses, and the token endpoint retains OAuth
   error responses.

**Alternative — present the signed JWT directly.** The ingress also accepts a
registered client's self-signed JWT *as* the bearer, with no token call (the
UDAP B2B form). Same key, same registration; the claims differ slightly:

| Claim | What the gateway requires |
|---|---|
| header `alg` | the `alg` you registered (`ES384` or `RS384`) |
| `iss` | your `client_id` |
| `sub` | optional; if present, must equal `iss` |
| `aud` | the URL of the call it authenticates: `{BASE}` plus the path you call, without a query (e.g. `{BASE}/Claim/$submit`, or `{BASE}/cds-services` for CDS Hooks discovery), as a CDS Hooks client JWT names the service it invokes. From v1.18.0 it must be exactly that URL; before, any URL at or under `{BASE}` was taken: `{BASE}` itself, another route, or a path above or below the one called is refused `401`. A percent-escape of a character that needs none (`%24` for `$`) names the same URL; `%2F` does not |
| `exp` | required, and at most 5 minutes in the future |
| `jti` | required, and single-use from v1.18.0: the gateway records it for your `client_id`, and the same `jti` again, at any route, is refused `401`. Mint one JWT per call; a CDS Hooks client sends discovery and each hook with JWTs of their own |

From v1.18.0, a direct bearer the gateway cannot check against its one-time-use record, because the
record could not be read or written, is answered `503` (`ingress one-time-use record
unavailable`), never `401`. Retry with a fresh JWT: the one you sent may have been
recorded.

Token-endpoint errors are deliberately generic (`invalid_client`,
`invalid_scope`, `unsupported_grant_type`, `invalid_request`) and never echo key
or signature detail — check the assertion against the tables above rather than
the response body.

## Documentation for a prior authorization (CDex)

Two legs carry documentation for a prior authorization, and a payer's request for it, between a
provider and a payer, each as the CDex 2.1.0 IG's own message, and each in the evolving tier
(see `STABILITY.md`). Each refusal, and the settings that change one, is in the sections of
[CONFIGURATION.md](CONFIGURATION.md) linked below, and the size bounds on documentation are in
[Documentation attachment size](CONFIGURATION.md#documentation-attachment-size-every-role).

**A provider sends documentation** (from shn-gateway v1.1.0). Your EHR posts a CDex
`$submit-attachment` to its gateway's Da Vinci ingress (`PROVIDER_DAVINCI_INGRESS=1`),
`POST /$submit-attachment`, and it reaches the payer as your EHR sent it. The payer's gateway
takes it with no setting and sends it to the payer's own `$submit-attachment` (see
[Native-forward payer mode](#native-forward-payer-mode)). The payer's answer reaches your EHR
exactly. When a payer the network lists as taking the submission pends a claim and asks for
documentation, by default its Task's documentation return address (a `payer-url` given as a
`valueUrl`) reaches your EHR re-keyed to your gateway's return path for that payer, so documentation sent there reaches that
payer through the network. See
[the provider's ingress in CONFIGURATION.md](CONFIGURATION.md#accept-da-vinci-requests-from-a-provider-ehr-provider-optional).

**A payer asks a provider for documentation** (from shn-gateway v1.5.0), by creating a CDex
Task Attachment Request.

- **On the payer's side,** set `PAYER_DAVINCI_INGRESS=1`, with the gateway's public base URL
  (`PAYER_DAVINCI_INGRESS_BASE_URL`) and your system's registered clients
  (`INGRESS_CLIENTS_FILE`). Your system gets a bearer from the gateway's own token endpoint
  (SMART Backend Services, `system/Task.write`, or from shn-gateway v1.10.0 any `system/Task`
  scope that permits creating a Task with no query, such as `system/Task.c`, and from v1.16.0 a
  wildcard that does, such as `system/*.write`), lists the providers that take
  the request with `GET /cdex/providers`, and creates the Task at a provider's base,
  `POST {base}/Task`. The base
  names the provider, so the network routes the Task by the address alone. From shn-gateway
  v1.7.0, it can instead create the Task at the gateway's plain `POST /Task`, which routes it to
  the provider whose organization NPI its `Task.owner` names. From shn-gateway v1.12.0, the
  provider's `2xx` reaches your system with a `Location` naming the created Task at the base of
  the provider it went to, at either route, when the provider's gateway states the Task's id
  (disclosed by `X-SHN-Edited: cdex-task-location-rekey`; the body and its `ETag` are the
  provider's). Your system reads the Task at that `Location` when that provider serves reads
  (below). See
  [the payer's attachment-request Task in CONFIGURATION.md](CONFIGURATION.md#ask-a-provider-for-documentation-the-payers-attachment-request-task-payer-optional)
  and [the created Task's Location](CONFIGURATION.md#the-created-tasks-location-e-16-payer-and-provider).
- **On the provider's side,** set `PROVIDER_CDEX_TASK_URL` to the endpoint your system takes the
  Task at, with your gateway's Da Vinci ingress and its base URL (`PROVIDER_DAVINCI_INGRESS`,
  `PROVIDER_DAVINCI_INGRESS_BASE_URL`), and the client your gateway authenticates to your system
  as (`PROVIDER_CDEX_TOKEN_URL`, `PROVIDER_CDEX_CLIENT_ID`, `PROVIDER_CDEX_SCOPE`, and a key with
  its algorithm or a secret). Until you set it, your gateway does not take the request, payers'
  listings leave it out, and a payer's Task to it is refused by the network. A provider the
  network's provisioning registers itself (a founding holder) cannot take it yet, whatever it
  sets. The Task reaches
  your system as the payer sent it, apart from its documentation return address: when the Task
  names one `payer-url`, given as a `valueUrl`, and the network lists the payer as taking the
  submission, that address is re-keyed to your gateway's return path for that payer, so documentation your system sends
  there with `$submit-attachment` reaches that payer through the network. The forward says so in
  an `X-SHN-Edited` header, and names the payer the network authenticated in an
  `X-SHN-Requester` header. Your system's answer reaches the payer's system as it sent it; from
  shn-gateway v1.12.0 its `Location` is not carried, and, when it lies under
  `PROVIDER_CDEX_TASK_URL`, your gateway states the Task's id to the payer's gateway, which names
  the Task at its own address instead. From shn-gateway v1.18.0, a payer the network cannot
  state reaches nothing of your system: a payer your gateway's registry does not hold when the
  leg opens is answered with your gateway's own `500`, and one it holds in a role other than a
  payer's is refused `403` on `authority`, where earlier releases carried the Task with a header
  naming the payer and no identifiers. See
  [the provider's attachment-request Task in CONFIGURATION.md](CONFIGURATION.md#take-a-payers-request-for-documentation-the-attachment-request-task-provider-optional).
  In the other direction, a payer's system is told, the same way, which provider the network
  authenticated as the sender of each PAS request your system sends: your participant id and the
  NPIs the network attests for you.

**A payer reads its Task at a provider** (from shn-gateway v1.12.0), to learn its status: a plain
FHIR read or vread of the Task it created.

- **On the provider's side,** set `PROVIDER_CDEX_READ_SCOPE` beside `PROVIDER_CDEX_TASK_URL`: the
  scope your gateway asks the same token endpoint, with the same client, for to read a Task
  (`system/Task.r` or `system/Task.read`, as your authorization server registers it), so your
  client must be allowed to read Tasks. `PROVIDER_CDEX_TASK_URL` must then end in a `Task`
  segment, with no query, fragment or dot segment, or your gateway refuses to start. Your system receives a
  `GET` of `PROVIDER_CDEX_TASK_URL/{id}` (or `/{id}/_history/{vid}`) with the payer's query as
  sent, no body, `Accept: application/fhir+json`, and the reading payer named in
  `X-SHN-Requester`, which your system need not read. Your system answers as it would any read.
  The network delivers a Task only to the payer it carried that Task for, judged by the Task's
  `payer-url` (the return path your gateway wrote at the create); any other `2xx` answer reaches
  the payer as the network's own `404`, never your Task. A subsetting query that leaves out `Task.input` (for example `_summary=true`, or `_elements` not naming `input`) leaves out the `payer-url`, so it gets that `404` too; one that keeps `Task.input` is delivered. Your own `404`, `410` and other errors
  reach the payer as you sent them. A Task that is delivered is bound to its patient: keep the
  member number on `Task.for`, or serve your Tasks under your system of record's FHIR base
  (`FHIR_DATA_URL`) when `Task.for` becomes a reference to your own `Patient`. See
  [the payer's read of its Task in CONFIGURATION.md](CONFIGURATION.md#take-a-payers-read-of-its-task-provider-optional).
- **On the payer's side,** register a scope that permits reading a Task (`system/Task.read`,
  `system/Task.*`, a v2 scope with `r`, or from shn-gateway v1.16.0 a wildcard that does, such
  as `system/*.rs`) for your system's client, beside its create scope, and
  ask for both in one token. Your system reads the Task where it created it: at the provider's
  base, `GET {base}/Task/{id}`, or a version with `GET {base}/Task/{id}/_history/{vid}`, as at a
  provider's own FHIR server (the direct-integration shape: create and read at one base, every
  address relative to it). The read is carried exactly, its query as sent, and the provider's
  answer comes back as it came: a `2xx` with its status, media type, `ETag`, `Last-Modified`
  and `Retry-After`; any other with its status, media type and body, and from shn-gateway
  v1.18.0 its `ETag`, `Last-Modified` and `Retry-After` too (before it, none of its other
  headers). A `HEAD` is served as the `GET`, without the body.
  `GET /cdex/providers` marks each base that serves reads (`"reads": true`), and each base's
  `GET {base}/metadata` declares `read` and `vread` exactly there, so no base advertises a read
  the network would refuse. A read at the gateway's plain `GET /Task/{id}` names no provider and
  is answered `404`, with an OperationOutcome naming where a Task is read: a Task created at the
  plain endpoint is read at the base of the provider it was routed to. After a `2xx` answer, your
  gateway binds the Task's patient through your own records, as at the create, and reports that
  binding to the network, which records the read under the patient your create was; your access
  line says what became of the report (`requesterBinding`). See
  [the payer's read of its Task in CONFIGURATION.md](CONFIGURATION.md#read-the-task-at-the-providers-base-payer-from-shn-gateway-v1120).

### Reading the Task back

**What the network's `404` still lets a payer tell apart.** A provider's gateway delivers a read's
answer only for a Task the network carried for the reading payer: one whose `payer-url` is that
gateway's return path for that payer. Any other `2xx` answer of the provider's is answered with
the network's own `404`, an OperationOutcome its gateway writes (`Task not found`), the same bytes
whatever is wrong with the Task, and recorded as that gateway's own refusal on `authority`. The
provider's own `404` for an id it does not hold, and its `410` for a deleted Task, are carried as
the provider sent them: the network does not replace them. So your system can tell an id that
exists at that provider but is not yours from one that does not exist there, by the body: the
network's `404` is always the same fixed OperationOutcome,
`{"resourceType":"OperationOutcome","issue":[{"severity":"error","code":"not-found","diagnostics":"Task not found"}]}`.
Your own gateway's access line records any non-`2xx` of the provider's side the same way, as
`upstream-error`, with no author or rule (the Hub's own refusals are recorded `refused` by the
`hub`, with their rule); that the network's `404` was written by the provider's
gateway, on `authority`, is on the provider gateway's own record and in the network's audit. Your
system learns nothing of that Task's content or its patient.

This is accepted and stated rather than closed: making the network's `404` match the provider's
own would mean replacing the provider's own `404` and `410`, which would change what the
provider's answer says. Integrated directly, a provider that does not separate payers releases
the whole Task, and one that answers forbidden reveals the same existence; only a provider that
answers not found in both cases reveals less. FHIR R4 notes the same kind of disclosure for a
server that allows a create at a client-chosen address (`security.html`, Access Denied Response
Handling).

These Tasks cannot be read through the network, and each is answered that `404`: a Task created
outside the network or by the provider itself, one whose stored copy lost its `payer-url`, and one
whose `payer-url` the provider's gateway did not re-key when it was created (its access line
names why, `E-11:…`). `X-SHN-Requester`, which names your payer on the provider's forward, is
information only: no provider's system is required to read it, and nothing the network decides
depends on it.

### Subscribing to a provider's Tasks' changes (payer)

From shn-gateway v1.13.0 your system subscribes to the changes of the Tasks it created at a
provider, on the HRex Task topic, as it would at that provider's own server, at the provider's
base on your gateway (`{PAYER_DAVINCI_INGRESS_BASE_URL}/cdex/provider/{provider}`, which
`/cdex/providers` lists): configure that base as the provider's FHIR base for `Subscription`, the
same base your Tasks are created and read at, and change nothing else. Your ingress client needs
a Subscription scope beside its Task scopes (`docs/CONFIGURATION.md`, "Subscribe to the
provider's Tasks' changes").

**What you read back is your own.** Your Subscription's `channel.endpoint` and `channel.header`
cross the network only sealed, under a key only your gateway holds: neither the provider nor the
network reads your endpoint or your secret. The provider's system stores its gateway's
notification address in their place, and delivers each notification there. Every answer your
system receives carries your own endpoint and headers back in each Subscription that is yours,
and the provider's search entries and paging links at your base, as a directly integrated
server's answer would; the provider's own normalisations (its `status`, its stored filter) come
back as it stored them. A create's or update's answer names the Subscription at your base in its
`Location`. Each answer names these edits in `X-SHN-Edited`. A restored answer carries no `ETag`,
since the provider's named the provider's bytes: for an update's or a delete's `If-Match`, send
`W/"<meta.versionId>"` of the Subscription you read back. A Subscription made before your
gateway's key rotation reads back with the provider gateway's address once the rotation's overlap
is over, and your next search does not find it: create it again.

**The closed shape.** The provider's gateway carries a Subscription only in the shape the network
closes (a topic Subscription on the HRex Task topic, `rest-hook`, `application/fhir+json`,
`id-only`, the Backport IG's extensions only, a `requester:identifier` filter naming only the
payer identifiers the network attests for you), and refuses any other `403`, as the
participant protocol (the shn-sdk module's `docs/PARTICIPANT_PROTOCOL.md`, §6.3) lists. Your
`channel.endpoint` must be an absolute `https` URL with no userinfo or fragment, where your gateway
will deliver your notifications.

**Searching.** A search names its endpoint in exactly one `url`, which your gateway seals, so it
finds only the Subscriptions you made with that endpoint, whatever headers you set: the dedupe
search a subscriber makes before it creates one works as it would directly. One `url` names one
endpoint: a value naming several, FHIR search's comma-separated alternatives, is refused (search
for each on its own). The search may also carry `status`, `_id`, `_count` and `_elements`
(keeping `channel`), and nothing else, no modifier among them. A read's `_elements` or `_summary`
that hides `channel` cannot be shown to be yours, and is answered the network's `404`.

**Receiving notifications.** From shn-gateway v1.13.0 your endpoint receives the provider's
notifications through your gateway: each handshake, heartbeat and `id-only` event notification is
posted to the `channel.endpoint` your system wrote, with the `channel.header` values it wrote, as a
provider's server posting it directly would, and with no credential of the network's. An `id-only`
notification names the Task and carries none: its addresses into the provider's server (the
Bundle's links, the SubscriptionStatus's `subscription` and `focus` references, each entry's
`request.url`, `response.location` and `fullUrl` but a `urn:uuid`) arrive at your base
for that provider, so your system then reads the
Task there (`GET {base}/Task/{id}`), as it reads any Task it created. The delivery names that edit
in `X-SHN-Edited` (`cdex-task-notification-address-rekey`). Whatever your endpoint answers goes back
to the provider's system as answered, once it holds no resource but an OperationOutcome's own: the
leg names no patient. The provider's system may post the same notification again after a timeout;
each arrives, and you de-duplicate by its event number, as you would directly. No provider's
system serving the HRex Task topic has been run with it live yet.

**Not carried.** `PATCH`, an instance `_history`, a type-level `$status` and a search at the plain
base are refused. From shn-gateway v1.17.0 at both gateways, the first return preference in
your `Prefer` (`return=minimal`, `return=representation`, `return=OperationOutcome`) reaches the
provider's system as sent; no other preference does, so the provider's system answers those by
its own default. A Subscription names no provider, so one at the
plain base is never sent to every provider: create it at the provider's base.

### A payer subscribes to its CDex Task

From shn-gateway v1.13.0, a payer's system can follow the attachment-request Tasks it created at a
provider, end to end, as it would at that provider's own server. This is the whole path in one
place; the settings and the full refusal tables are in CONFIGURATION, [for the
payer](CONFIGURATION.md#subscribe-to-the-providers-tasks-changes-payer-from-shn-gateway-v1130)
and [for the provider](CONFIGURATION.md#take-a-payers-subscription-to-its-tasks-changes-provider-optional).

**Setup, the payer.** Register a SMART `system/Subscription` scope for your ingress client at your
gateway, beside its Task scopes, and ask for it in the token: each interaction needs its own
permission, create (`c`), read (`r`, for a read, a vread and `$status`), update (`u`), delete
(`d`) and search (`s`), so `system/Subscription.cruds` covers them all. Configure
`{PAYER_DAVINCI_INGRESS_BASE_URL}/cdex/provider/{provider}` as that provider's FHIR base for
`Subscription`: the same base your Tasks are created and read at (`/cdex/providers` lists them).

**Setup, the provider.** Set `PROVIDER_CDEX_SUBSCRIPTION_SCOPE` beside `PROVIDER_CDEX_TASK_URL`.
Your system's FHIR server, at the base of your Task endpoint, must accept topic Subscriptions
(the Subscriptions Backport IG) on the HRex Task topic and send REST-hook notifications.

**What the payer's system sends and gets back.**
- A Subscription to the HRex Task topic
  (`http://hl7.org/fhir/us/davinci-hrex/SubscriptionTopic/Task`), with content `id-only`, a
  `rest-hook` channel with payload `application/fhir+json`, and a `requester:identifier` filter
  naming only your own payer identifiers, as the network attests them.
- Your `channel.endpoint` and `channel.header` cross the network only sealed, under a key only
  your gateway holds, and every answer reads them back exactly as you wrote them.
- A create or an update is answered with a `Location` at your base for the provider.
- Every address into the provider's server, in an answer (a search's entries and paging links)
  and in a notification, arrives written at your base for that provider.
- A search names exactly one endpoint in `url`, and may add `status`, `_id`, `_count` and
  `_elements`. A read back carries no `ETag`: for an update's or a delete's `If-Match`, send
  `W/"<meta.versionId>"` of the Subscription you read.
- After a notification, read the Task it names at your base for the provider
  (`GET {base}/Task/{id}`).

**What a notification looks like.** Only notifications that carry no content: an `id-only`
event naming the Task, a handshake and a heartbeat. No notification ever carries a resource, and
none names anything beside its Task (an `additional-context`); one holding, where your gateway
writes addresses at your base, an address that URL readers could take for different servers, or
one into the provider's own server outside its base, is refused before it reaches you. A
notification is held to the closed shape a `$status` answer is: no extension and no signature, so
a provider that signs its notifications cannot reach you on this leg yet. Each
is delivered to the endpoint your system wrote, with the header values it wrote. The provider's
system may send the same notification again after a timeout, and each one arrives: de-duplicate
by its event number.

**What is refused, and why.** Each refusal is the network's own, the same at every conformance
level, and nothing is sent:

| Refusal | Status | Why |
|---|---|---|
| A Subscription outside the closed shape, or a filter naming an identifier not yours | `403` | authority |
| A read, update, delete or `$status` of a Subscription that is not yours | `404` | authority |
| A `channel.endpoint` that is not an absolute `https` URL with no userinfo or fragment | `422` | integrity |
| A `channel.endpoint` that is itself a notification address of the network | `422` | routing |
| A `channel.header` value that is not an HTTP field (`name: value`); the value is never named | `422` | the fidelity of the gateway's own edit |
| A search whose `url` names more than one endpoint | `400` | routing |
| A body holding a resource (a `contained` member, or another resource type) | `403` | authority |
| A `PATCH` | `405` | the fidelity of the gateway's own edit |
| An instance `_history`, or a type-level `$status` | `403` | authority |
| A Subscription at the plain base, which names no provider | `422` create, `404` read or search | routing |
| A bearer whose scopes do not permit the interaction | `403` `insufficient_scope` | authority |

**The limit.** A provider's base on your gateway declares `Subscription` in its
CapabilityStatement only when that provider's gateway takes your Subscriptions, and names the HRex
Task topic only once the provider's own statement advertises it; until then it names no topic.
Until a provider's system serves the Task topic, delivery end to end depends on that system: the
network carries the notifications it sends, and has nothing to carry until it does.

## A non-FHIR backend (custom connector)

For a legacy or non-FHIR system of record (HL7v2, X12, SQL, SOAP), implement the
`engine.SystemOfRecord` interface starting from the runnable scaffold. See
[`connectors/scaffold/README.md`](../connectors/scaffold/README.md) for the
step-by-step: copy `scaffold.go`, fill the read methods against your backend
(obtaining the network's opaque patient identifier from `shnsdk.ResolvePCI`), and wire your
connector through the already-public `engine.Config.SoR` seam. This is a Go
integration: the Go APIs carry no compatibility promise
([`STABILITY.md`](../STABILITY.md)), so pin the gateway version you build against.

## System-of-record read failures

The built-in FHIR connector distinguishes absent records from failed reads. A valid
empty Patient search keeps the existing unknown-member result. A failed token request,
unreachable server or invalid FHIR response is a backend failure, not evidence that the
patient is missing.

| Backend result | Local HTTP status | Safe message |
|---|---|---|
| Authentication or credential refusal | 502 | `system of record authentication failed` |
| Transport failure, timeout, rate limit or upstream server outage | 503 | `system of record unavailable` |
| Malformed or unusable required response data | 502 | `system of record returned an invalid response` |

FHIR operation endpoints carry these errors in an `OperationOutcome`; ordinary JSON
and CDS Hooks endpoints keep their existing response families. A recipient failure
relayed through the Hub keeps the Hub's generic failure response. Raw backend responses,
URLs, member identifiers and token details are not exposed in these new error messages.
Check backend credentials and service health before changing a patient's identifier.

The built-in FHIR connector sends a read (a GET) once more after 250 ms when the first
try fails within 1 s with no answer (the connection refused, reset or closed) or with
502, 503 or 504, and the request's deadline leaves time for the pause. A server, or the
proxy in front of it, that is moving to a new task fails at once and often answers the
next try. A slower failure is not tried again, so the answer reaches the requester within
its own wait. A SMART token request that gets no answer is tried again the same way, with
the read, under a new token request. Every other answer, a 4xx among them, is the answer at
once, and the second try's answer is classified as in the table above. A connector you
supply through `engine.Config.SoR` keeps its own behaviour.
The gateway's own 503 does not promise an automatic retry or make repeating a clinical
write safe.

A member id your connector is given is an opaque value that names exactly one patient. Match it
exactly, never as a pattern, a prefix or one of several alternatives. A connector that searches a
FHIR server by identifier escapes the value as FHIR token search requires (a backslash, comma,
dollar sign or bar, each with a backslash); an unescaped value can match other members. The
gateway never asks for a member that names no one (empty, only whitespace, or `Patient/` with no
id), and your connector refuses one too: as a failed read (an `engine.SoRReadError`; the built-in
FHIR connector answers `SoRInvalidResponse`), never as a member it does not hold, which a leg can
carry on as an unknown member. The gateway cannot escape a value for your connector's own query
language. The built-in FHIR connector escapes every value it searches by, and reads a reference
only as `Type/id` (or `Type/id/_history/vid`) with FHIR ids that are no `.` or `..` segment.

Custom connectors can additionally implement `engine.ContextSystemOfRecord`. Its nine
`Context`-suffixed read methods accept the request context and return an error as their
last result. Return a nil error for actual absence and an `engine.SoRReadError` with
`SoRAuthenticationFailed`, `SoRUnavailable` or `SoRInvalidResponse` for a failed read.
Do not include protected backend details in errors. The engine selects this optional
interface automatically, including through its observer wrapper, and stops before
using missing-data defaults or starting further exchange work when a read fails.

A connector that reads a FHIR server can also implement `engine.SystemOfRecordFHIRBase`,
whose `FHIRBase()` returns that server's base URL (the built-in FHIR connector returns its
configured base). The gateway uses it only to decide where a payor `Organization/<id>` a
CDS Hooks request names means something: when the request names no `fhirServer`, or one at
the same base, and your connector names the patient by `context.patientId`, the reference is
read from your connector (then through the `fhirServer` if your connector holds no such
Organization); otherwise only through that `fhirServer`. A connector without it is treated
as a different base. The full rules are in [CONFIGURATION.md](CONFIGURATION.md#cds-hooks-prefetch).

`OpenCoverageContext` returns every Coverage record the member has, exactly as your
system returned it (an empty result means none). The gateway decides what several
records mean. For eligibility and on the payer's side, when they do not all name one
payer, the exchange is refused with `422 ambiguous coverage for routing` rather than
routed on whichever record came first. A CRD, DTR or PAS request the gateway originates,
and the PAS inquiry, first choose the active records (or, when none is active, all of
them), and are refused that way only when the chosen records do not all name one payer. The single-record `OpenCoverage` of the built-in FHIR connector answers only when
exactly one record exists. The built-in FHIR connector reads the Coverages with its bounded
patient search (below): every page, within the search bounds; a search over the bounds is a
failed read (`SoRInvalidResponse`), never a partial answer.

This is a change from earlier releases, where `OpenCoverageContext` returned
`([]byte, bool, error)`. A connector that still has the earlier method no longer satisfies
`engine.ContextSystemOfRecord`, so `engine.New` refuses it with
`engine.ErrSystemOfRecordSignature` rather than silently treating its read failures as
absence. To migrate, return every matching Coverage as `[][]byte` (nil or empty for none)
and the error as before.

A connector can also implement `engine.SearchSystemOfRecord` to let the gateway search
your FHIR server for one patient's records: it sends exactly the query
`engine.SoRSearchQuery` returns for the arguments it is given
(`<type>?patient=Patient/<id>`, each narrowing, and the type's include). From shn-gateway
v0.60.0 a narrowing may also be a token filter (`engine.SearchDateRange` with `AnyOf`
set, sent as `status=active,completed`; `AnyOf` is a slice, so a `SearchDateRange` cannot be
compared with `==` or used as a map key: compare its fields, `AnyOf` with `slices.Equal`):
the gateway's search for a CDS Hooks prefetch value narrows by the status the advertised
template names, and keeps the
`_include=Coverage:payor` or `_include=DeviceRequest:performer` the template leaves out
(see [CDS Hooks prefetch](CONFIGURATION.md#cds-hooks-prefetch)). A connector that builds
its own query instead must apply every narrowing it is given; one that ignored a status
filter would hand the payer records the template excludes. The built-in FHIR connector
searches through `engine.SoRSearchQuery`: it refuses
redirects, follows `next` links only on the configured server and under its base path,
stops on a repeated page, and stops at fixed bounds (10 pages, 200 entries, 4 MiB,
5 seconds). It returns each page's bytes unchanged. It answers `engine.SearchUnsupported`
only when your server says definitely that it cannot run the search (`501`, or an
`OperationOutcome` with at least one error issue, every one of them `not-supported`), and `engine.SearchFailed` for
any other error answer (see [System-of-record search
errors](CONFIGURATION.md#system-of-record-search-errors)). A connector that searches its own
way must do the same: `SearchUnsupported` tells the gateway that your system cannot supply
the value, so a request that needs it is refused (`422`), while `SearchFailed` is a backend
failure (`502`). The gateway sends the result as a
searchset it writes, however many pages there were: each matching and included record is a
byte-for-byte copy of your server's record, under an entry `fullUrl` the gateway assigns;
your server's links, entry addresses, search messages and `Bundle.total` are not used.

A provider gateway uses the same search to find the coverage an EHR's request leaves
out, to choose the payer, and, with `ENRICH_NATIVE_REQUESTS=true`, to obtain the CDS
Hooks prefetch values (`coverage` and the history keys) it adds; a connector without it
cannot obtain them (see [CDS Hooks prefetch](CONFIGURATION.md#cds-hooks-prefetch)). From
shn-gateway v0.60.0 the coverage read only to choose the payer is given no status filter
(every Coverage); the gateway routes on the active ones first. With
`ENRICH_NATIVE_REQUESTS=true` the coverage it adds is the template's search
(`status=active`); when that finds none the request carries `null` coverage, and when your
server cannot answer it the `coverage` key is left out. Either way the request is routed by
this read, the one that chooses the payer, as without the opt-in.

A facility gateway answers a clinical data request (CDex) from the same search:
- **Records.** Every record of each requested type whose own date falls within the
  requested dates, exactly as your server returned it (`DiagnosticReport` by
  `effectiveDateTime`, else the end, else the start of `effectivePeriod`;
  `DocumentReference` by `date`). The search is narrowed with the type's `date` search
  parameter (`date=ge<start>&date=le<end>`, each widened by one day so a server comparing
  instants never drops an edge-day record); the gateway still selects each record by its
  own date. Both record types a request may name have that parameter.
- **Bounds.** Each type's search is held to the bounds above (10 pages, 200 entries,
  4 MiB, 5 seconds). From shn-gateway v1.16.0, more records than that is refused `502
  federated query refused: the facility's <type> records are past the gateway's per-answer
  bound (10 pages, 200 entries or 4 MiB); it cannot be answered until the facility's records
  change`, recorded with rule `fidelity` at stage `build`, never a partial answer (earlier
  releases refused it `422 records exceed the per-answer bound for <type>`). An answer past the
  gateway's own carrying limits is refused `502` too ("Carrying limits" in `STABILITY.md`). A
  search that runs out of time is `503`.
- **Identity binding.** The gateway reads the member's `Patient` (`PatientFHIRRef`, then
  `ResolveByReference`) to confirm it exists and is that member, but does not send it. It
  sends only a `Patient` it writes itself, with your server's Patient id and the
  `urn:shn:member` identifier, so the requester can resolve your records' patient
  reference. No `Patient` for the member is `404`; a `Patient` your server does not return
  is `502`.
- **Checks.** Each record must name that patient; a record about anyone else, or the same
  record returned twice, stops the answer with `502`.
- **Connectors without search.** A connector without `SearchSystemOfRecord`, or one whose
  search answers `SearchUnsupported`, is read through `FacilityRecordsContext` (one record per
  type, sent as returned). A search answered `SearchFailed` is `502`, never that read.

Return records as your system holds them; do not rewrite their `subject`.

The original `engine.SystemOfRecord` interface is unchanged. Existing implementations
remain source compatible; the adapter cannot reconstruct an error that a legacy
connector discarded, or cancel a legacy call already in progress. Implement the optional
interface to obtain accurate failure classification and request cancellation. Valid
absence of optional clinical facts retains its prior behavior; a failed subsidiary read
does not produce a partial successful clinical context.

## Payer decisioning

A payer gateway answers Da Vinci legs (CRD, DTR, PAS) out of a **content occupant** —
there is no built-in/default decision policy any more, and a `role=payer` gateway with no
occupant configured **refuses to boot**. The published binary's occupant is
**native-forward** (`PAYER_DAVINCI_BASE_URL`, below): every Da Vinci leg forwards to your
own real payer endpoint. There is no config-only way to plug in custom in-process
decisioning. Coverage eligibility is answered separately: by default the engine itself
reads the member's Coverage record, not any occupant; a payer whose system has its own
eligibility endpoint declares it with `PAYER_ELIGIBILITY_URL`, and the request is then
carried there and your answer relayed.

If you want the engine to answer PA legs from your own decision logic instead of
forwarding to a separate Da Vinci endpoint, build a custom binary against the gateway
module and implement `engine.LegResponder` yourself
(`Handle(ctx, leg, corrID, subjectPCI, requestFHIR) (LegResult, error)`), then set it on
`Config.Responder` — this is an in-process Go integration, not something the published
binary's environment variables expose. `Config.Adjudicator` (`shnsdk.Adjudicator` — the
same interface the standalone SDK `shnsdk.Responder` uses) is declared for source
compatibility but is **no longer read by anything**: setting it alone does nothing;
wrap it in your own `LegResponder` implementation if you want the engine to call it. See
[`STABILITY.md`](../STABILITY.md): the Go APIs, `engine` among them, are SHN-internal.

> **Note:** The `engine.LegResponder` interface, like every Go API of the
> gateway, carries no compatibility promise — it may change in any release. Do
> not depend on it directly.

## Native-forward payer mode

`PAYER_DAVINCI_BASE_URL` is **required** for `role=payer` — with it unset, boot fails
closed (there is no in-process occupant to fall back to). With it set, the Da Vinci payer
legs (CRD, DTR, PAS submit, PAS update and inquiry) forward to your real partner Da Vinci
endpoint over a SMART-authenticated client. Coverage eligibility forwards the same way only
when you set `PAYER_ELIGIBILITY_URL`; otherwise the gateway answers it from your Coverage
records, or, if it keeps no system of record (`FHIR_DATA_URL` unset, from v0.58.0), answers
`501` "coverage eligibility is not offered by this payer". A native-forward payer may leave
`FHIR_DATA_URL` unset: its gateway then binds each member from the request that names it,
as it binds any member a system of record does not hold. `PAYER_DAVINCI_PAS_NATIVE`
is no longer read: PAS forwarding was never independently optional-off, since the
in-process fallback it used to gate is deleted. From shn-gateway v1.0.0, setting it
to any value only logs `gateway: WARNING: PAYER_DAVINCI_PAS_NATIVE is set but no
longer read` at boot, and leaving it unset logs nothing. Earlier releases printed a
notice that PAS forwards regardless: v0.60.0 through v0.63.x when it was set,
v0.39.0 through v0.59.x whenever it was not `true`, unset included.

See [CONFIGURATION.md](CONFIGURATION.md#native-forward-payer-mode-payer_davinci_)
for the full field reference, including the exactly-one-mode credential rule, and
[Authenticating to your backend](#authenticating-to-your-backend-smart-backend-services)
to set up the `PAYER_DAVINCI_CLIENT_*` credentials.

**Which provider sent it** (from shn-gateway v1.18.0). Every call your gateway makes to your
system within a provider's PAS request (the `$submit`, update and `$inquire` forwards, each call of
a provider's Subscription to the PAS topic, and each read of your system of record within those
legs) names the provider the network authenticated as the sender, in
`X-SHN-Requester: <provider participant id>; identifiers="<system>|<value> …"`, with the NPIs the
network attests for it. From shn-gateway v1.19.0 so does every call within a provider's coverage
eligibility request, its DTR questionnaire requests (`$questionnaire-package` and each
`$next-question` round), its DTR client's ValueSet `$expand` and `$log-questionnaire-errors`
report, its documentation submission (`$submit-attachment`) and each hook call of
its CRD request, the reads of your system of record within them included; the read of your CDS
service listing serves every CRD request and names no one. Your gateway sets it alone and never carries one from a caller. It is
information only, so a system that ignores it receives exactly what it did before; trust it on
your gateway's own client alone, and strip or ignore it from any other client your endpoint takes.
A claim naming another provider organization than the sender's is carried and observed, never
refused. See [Which provider sent it](CONFIGURATION.md#native-forward-payer-mode-payer_davinci_)
for the form, the cases where nothing is sent, and the observer event.

The engine continues to own authority enforcement regardless of native-forward
mode: every forwarded leg is still independently authorized, sealed, and audited.
A native-forwarded PAS or DTR answer, and a coverage-eligibility answer when you
declare `PAYER_ELIGIBILITY_URL`, is checked for the patient it names. If your system
returns an answer about a different patient than the request, the engine rejects it
before sealing at enforcement `strict` (a 403, not a sealed foreign-patient leg);
below `strict` it is relayed as sent, and recorded as a finding at `observe` and
`structural`.

## Provider DTR population

On the **provider** side, the DTR leg fills the payer's questionnaire from the
member's clinical data. By default the gateway uses a **managed** populator that
fills a built-in questionnaire from your `FHIR_DATA_URL` system of record (there is
no stub fallback — `FHIR_DATA_URL` is required for every role but a native-forward payer). To populate
**arbitrary** DTR questionnaires — the real Da
Vinci DTR case, where questionnaires carry CQL expressions the gateway does not
itself evaluate — forward population to an SDC `Questionnaire/$populate` engine
(see [CONFIGURATION.md](CONFIGURATION.md#provider-dtr-population-provider_dtr_)
for the variables that control this). The connector authenticates to that engine
with its own SMART Backend Services credential block (`PROVIDER_DTR_POPULATE_*`),
the same `private_key_jwt` / `client_secret_post` shape as the SoR and payer
connectors, and fails the leg closed if the token endpoint refuses.

A **CMS-0057-conformant** provider runs its own DTR client and points
`PROVIDER_DTR_POPULATE_URL` at it. A provider without a DTR client yet can point it
at a `$populate` CQL engine you operate (for example a HAPI FHIR Clinical Reasoning
server) — the same SDC contract, populated centrally (DTR-as-a-service). Either way
the engine keeps authority: the populated `QuestionnaireResponse` is fenced to the
member it was populated for — a response about a different patient is rejected before
it can reach PAS — then sealed and audited like any other leg.

## Durable claim state

Set `SHN_STORE_DATABASE_URL` to a Postgres DSN to persist in-flight
(pended/resumable) claim state across restarts and replicas, instead of the
default in-memory store.

The same database also shares the ingress signing key and one-time-use records
across replicas (see [DEPLOYMENT.md](DEPLOYMENT.md), "Running more than one replica").

## Conformance enforcement

Your gateway can check the FHIR resources it sends or receives with its `$validate`
endpoint — and, for a payer's CDS Hooks answer, against the CDS Hooks response rules —
along with the message's own consistency (for example, one patient throughout a
request). What the FHIR check covers, per leg:

- A resource is checked against the profiles it declares in its own `meta.profile`,
  and otherwise against its base FHIR R4 definition only, with one exception: from
  v1.12.0, at `structural` and `strict`, a payer's PAS answer that declares no
  profile is checked against its line's own PAS profile. A `$submit` or update
  answer's response Bundle is checked against `profile-pas-response-bundle` and a
  bare ClaimResponse against `profile-claimresponse`; an inquiry answer's against
  `profile-pas-inquiry-response-bundle` and `profile-claiminquiryresponse`. The
  answer is valid when any candidate line accepts it. The PAS 2.2.1 inquiry
  answer's `Parameters` wrapper has no profile and is checked as before.
- A few resources your gateway builds are checked against a named profile: the
  DTR QuestionnaireResponse it sends (the DTR QuestionnaireResponse profile of
  the leg's IG line), a QuestionnaireResponse it populates (base R4
  QuestionnaireResponse), and a PAS inquiry it builds (the PAS inquiry
  request-bundle profile of the line).
- Of a CDS Hooks request, the draft order is validated, and on `order-select` and
  `order-sign` the Coverage too.
- From shn-gateway v0.56.0, a payer's CDS Hooks answer on a CRD leg your provider
  gateway originates itself (`order-sign`, `order-select` and `order-dispatch`)
  is checked against the CDS Hooks response rules at your gateway's level, as an
  answer it relays through its Da Vinci ingress already is.
- A PAS request carried from your own system (the `$submit` ingress) is not
  `$validate`d by your gateway; only the content checks and the network rules
  apply to it there. From v1.13.0, a payer's gateway at `structural` or `strict`
  checks the request it receives, at its own level, before its system sees it: against
  what the request declares, or its line's request Bundle profile when it
  declares none, valid when any candidate line accepts it. A refusal reaches
  you as a `422` OperationOutcome naming `ingress validation failed` with the
  issues, or a `500` when its check cannot run at `strict`; your request is never
  changed. A PAS submit or update the gateway builds from your records is
  validated: the Bundle for base R4 shape, and its QuestionnaireResponse
  attachments against the DTR profile.
- From shn-gateway v0.55.0, a payer's answer to a leg your provider gateway sends — the DTR
  `$questionnaire-package` and `$next-question` answers and the PAS ClaimResponse
  answers — is validated on ingress at your gateway's level, against the IG lines
  your gateway supports: first the line the leg was sent at (the payer's declared
  line, or your gateway's own line when the payer declared none), then the lines
  the answer's versioned `meta.profile` names, then the lines its structural
  markers claim, then 2.2, 2.1 and 2.0 where your gateway can validate them. What
  the answer claims is read as claims, each a set of lines met when any one of them
  is judged: a versioned `meta.profile` claims its line, and a structural marker
  (`qr-context`, `qr-coverage`, `extension-certificationType` or
  `extension-serviceItemRequestType`) claims the lines whose IG packages define it
  where it sits. From v1.0.0, `qr-coverage` claims 2.2 and the other three claim
  every line, so they decide nothing on their own; no other extension claims a line.
  It is valid if it conforms to any line (from v1.0.0, not while the line the leg
  was sent at, or a claim none of whose lines was judged, has a default validator
  lane that has not qualified yet: the check is then unavailable), refused only when
  it conforms to none, and one
  finding records the line the leg was sent at and each line tried with its
  verdict (a finding that the answer was valid only on another line is not a
  defect). If no line is valid and the line the leg was sent at could not be
  checked, or a claim the answer makes was met by none of its lines, the check is
  unavailable: recorded at
  `observe` and `structural`, refused at `strict`. Each line beyond the one the leg
  was sent at gets at most 2 seconds; one that does not answer in time is recorded
  as unavailable for that line. An answer that names a supported line your gateway
  has no validator for is recorded rather than refused at `structural`, because that
  line could not be checked. When your gateway has no validator for the line the leg
  was sent at, the first line it actually checks gets the same 2-second bound. At `strict` an answer whose check cannot run
  is refused. No payer is exempt (from shn-gateway v1.0.0; before, a gateway on the
  `provider-data` or `demo` lane did not validate SHN's reference payers' answers). To
  tolerate a payer's known defects, list it in `CONFORMANCE_TOLERATE_PEERS`
  (CONFIGURATION.md): a defect this check would refuse is then recorded and the answer
  carried, the finding marked `tolerated`; the content rules on the answer still refuse,
  and a check that cannot run is still refused.
  SHN's reference payers, identified by payer identity
  (`urn:oid:2.16.840.1.113883.6.300` `00001`, `00300`, `00301`, and SHN's two
  bridging-demo payers under `urn:shn:demo-payer`, which front `00001`), do not yet
  conform at every request (the 2.0 reference payer's DTR package to a request with no
  order fails DTR 2.0.1), so a gateway at `structural` or `strict` that originates to them
  lists them to carry their answers. Judging a payer's confirmed line alone, more
  strictly, may be introduced later.
- From shn-gateway v0.63.0, a payer's answer to a PAS submission, amendment or inquiry your
  provider gateway carries for your own system through its Da Vinci ingress (`$submit`,
  `$inquire`) is validated the same way, at the same lines and level: refused `502`
  ("ingress validation failed") where it would be refused, and `500` at `strict` when the
  check cannot run. No payer's carried answer is exempt, and from v1.0.0 the payers listed
  in `CONFORMANCE_TOLERATE_PEERS` are tolerated here too. Before v0.63.0 such an
  answer was read only by the content rules (its answer graph and its patient linkage), so
  one that conformed to no IG line was carried at every level.
- Of coverage eligibility, the payer's gateway validates the request, and both gateways
  validate the answer: the answer the payer's gateway builds from its records or, when
  the payer declares its own endpoint (`PAYER_ELIGIBILITY_URL`), the payer system's
  answer. The requesting gateway validates a request it builds itself too; a request a
  provider's own system sends (`CoverageEligibilityRequest/$submit` on the Da Vinci
  ingress, from v0.63.0) is carried as sent.
- Of a federated query, the facility's gateway validates the answer it builds, and the
  requesting gateway validates the answer it receives: to a query it builds itself, and to a
  query a provider's own system sends (`POST /Task` on the Da Vinci ingress, the CDex
  task-based data request, from v0.63.0), whose Task is carried as sent.

A level applies only to what these checks cover. Whether they run, and what a
defect does, is `CONFORMANCE_ENFORCEMENT`, a setting on your own gateway:

- `none` (from v1.0.0, the default when the variable is unset): no payload
  conformance check runs and no finding is recorded. The message
  relays as sent, apart from the gateway's registered edits (the callback removed,
  prefetch and coverage obtained when the provider opts in with
  `ENRICH_NATIVE_REQUESTS=true`; participant protocol §7a.4).
- `observe` (the default when the variable is unset, before v1.0.0): every check runs and each
  defect is recorded as a finding — it does not stop the message, which is carried
  as sent, apart from the gateway's registered edits. A validator that cannot be
  reached is recorded the same way. From v0.60.0 a check that can only record
  does not hold the message either: it is queued, and its finding is written
  when the validator answers. Before v0.63.0 a payer gateway's checks of the
  decision ExplanationOfBenefits it built from your system's answer also waited,
  sharing at most 2 seconds per exchange at `observe`; from v0.63.0 it builds
  none.
- `structural` (v0.54.0 and later): every check runs; a message whose structure is
  broken is refused as at `strict`, and every other defect is recorded as at
  `observe`. Broken structure is a missing required element, an element the
  resource does not define, a value of the wrong JSON type or one that cannot be
  read, a CDS Hooks answer that cannot be read or lacks a required member, and a
  request or answer the gateway cannot read. A FHIR issue is read by the
  validator's message id: only invariants and a code outside its code list (a code
  the bound value set or code system does not contain, or a code system the
  validator cannot check, licensed ones included), as the validator's recognized
  code-list issues report it, are recorded (from v0.55.0 that includes a code
  system the validator does not know, `Terminology_TX_System_Unknown`; from
  v1.18.0, a code system a validator on HAPI FHIR 9.0 cannot check, which it
  reports as `UNKNOWN_CODESYSTEM` with diagnostics saying the code system is
  unknown and can't be validated, or that a value set could not be expanded
  because the code system could not be found; at error severity, that message
  id in any other wording is structural, as it was before); every
  other FHIR profile issue (cardinality, fixed and pattern values, slicing,
  extensions, lengths, any other terminology issue, or one the gateway cannot
  classify) and every fatal issue refuses. CDS Hooks summary length,
  topic and selection behavior, another patient in one message, and the content
  business rules are recorded. A validator that cannot be reached is recorded,
  and so is a regex check the validator could not run
  (`TYPE_SPECIFIC_CHECKS_DT_PRIMITIVE_REGEX_EXCEPTION`, which a validator gives
  when a regex overruns its time limit, or, from v1.2.0, `REGEX_MATCH_TIMED_OUT`,
  for a regex a profile sets), unless an issue that refuses at this level is
  beside it.
- `strict`: a defect refuses the message. A FHIR profile refusal names the
  validator issues it was based on; a CDS Hooks response-rules refusal names the
  rule (and the violating path) as well.

Any other value refuses to boot.

Some checks are not about a payload's conformance and refuse at every level:
authentication, authority (including a token presented with a request other than
the one it was issued for), consent, the patient binding (each gateway identifies
the member the request names by its own system), routing, replay, and a repeated
member name in any body. From v0.62.0 an answer stamped with another contract line than its
leg was routed at is relayed, and refused only under `REQUIRE_SHARED_LINE=true`.

**Reading a finding.** At `observe`, `structural` and `strict`, findings appear in your own gateway log and observer
stream: look for the `conformance:` log line, or the `conformance.observed` event
if you're watching the observer stream. At `observe` a finding can appear a few
seconds after the exchange's own log lines, once the validator has answered.

## Seed your own FHIR server

To exercise the gateway against your own FHIR server, seed it with the same
synthetic personas the SHN reference payer recognizes. Two bundles are shipped
as ready-to-POST FHIR transaction Bundles:

- **`seed/provider-personas.json`** — plain-EHR (provider-data) personas:
  self-contained clinical records (Patient, Coverage, Condition, DeviceRequest,
  Observations) for the plain-EHR flows.
- **`seed/conformant-personas.json`** — the conformant-lane Patient roster
  (members `MBR-COVERED`, `MBR-NOTCOVERED`, `MBR-UC06`, `MBR-UC07HCPCS`, `MBR-UC08`).

Load either with a single transaction POST to your FHIR base (run from the repo root):

    curl -X POST -H "Content-Type: application/fhir+json" \
      --data-binary @seed/provider-personas.json \
      https://your-fhir-server/fhir

The reference payer's system of record holds **only** the member ids in these bundles. A
request for any other member is carried by default and bound by the member id and the
Patient it carries (see CONFIGURATION, "Members your system of record does not hold"); the
reference payer answers for that member from its own records, which hold nothing for it.

### Keep the provider-data Observations recent

The provider-data bundle's Observations carry fixed dates. One flow (home-oxygen
DTR pre-population) reads clinical Observations from the last three months, so a
long-committed file can age out. Refresh the dates to "now" before loading:

    jq --arg now "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
      '(.entry[].resource | select(.resourceType=="Observation")).effectiveDateTime = $now' \
      seed/provider-personas.json > provider-personas.fresh.json

Then POST `provider-personas.fresh.json`. The conformant bundle is Patient-only
(no dated resources) and needs no refresh.

> DTR questionnaire pre-population runs on SHN's operated CQL engine, so your
> server needs only this data. Running native DTR `$populate` on your own server
> would additionally require the CQL libraries — a later, advanced setup.
