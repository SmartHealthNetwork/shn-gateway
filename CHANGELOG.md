# Changelog

What each `shn-gateway` release changed, section by section, newest release
first. Each release's notes are also published with it on GitHub. What the
stability promise covers is in [`STABILITY.md`](STABILITY.md).

## A reference that names one resource and resolves to another is refused as a contradiction (v1.19.0)

- **Fixed (both roles, on the patient checks listed below):** a reference that resolves through a Bundle entry's `fullUrl` must agree with that entry. The resource type its own text names, its declared `type` and the entry's `resourceType` must be one type, and the id its text names must be the entry's `id`. A reference that disagrees is refused; where the refusal states why, it reads `reference type contradicts its target` or `reference id contradicts its target`. A reference whose text names no type or id is read as the entry it resolves to, as before, and a reference that agrees with its entry is unchanged. Earlier releases did not check such a reference against the bound patient. Upgrade to apply the check.
- **Where, and at which level:** on the CDS Hooks prefetch values your system sends, the resources a DTR `$questionnaire-package` or `$next-question` request carries, and a federated-query answer's records, it is the content check it was before (`patient.mixed`, or `patient.answer` on a federated answer): refused at `strict`, recorded and carried as sent at `observe` and `structural`, and not checked at `none`. On the records your gateway reads from your own system and on the messages it builds itself, such as the claim update that carries a facility's report, it is refused at every level, as another patient's record is.
- **A Provenance target** that resolves through a Bundle entry's `fullUrl` is held to the same: one whose text or declared `type` names another type than that entry's, or whose text names another id, is refused as `target type contradicts its target` or `target id contradicts its target`.
- **The involved list** your gateway sends on a request that carries a reference whose text names a type or id its entry does not have, where either is a Patient, names every patient the text or the entry names, and records one `request-unreadable` omission for it, since which patient it means cannot be read with certainty.

## A requester's Prefer reaches the recipient's system, and the answering gateway's edits reach the requester's (v1.19.0)

- **Changed (payer and provider, every leg, at every conformance level):** your gateway declares `v1hdr`. On a request it carries from your system, it frames your system's `Prefer` as sent to a recipient's gateway that declares `v1hdr`, on every leg (a coverage eligibility request or a CDex attachment submission is framed for it alone), and records each preference it does not frame in `requestHeadersNotCarried`, never refusing the request. As recipient, it sends a framed `Prefer` to your system as the HTTP `Prefer` of the leg's forward. A `Prefer` framed on a leg other than a subscribe leg is carried, where v1.17.0 and v1.18.0 refused it.
- **Not carried: `Accept`, `_format` and a `Prefer` stating `return`, on any leg:** a `Prefer` states `return` when it is one of its preferences or a parameter of one (some recipient parsers split a `Prefer` on `;` as on `,`). Each asks your system for another form of the answer (another media type; `minimal`, an `OperationOutcome`). On every leg but the PAS notification's content leg and a DTR client's ValueSet `$expand` and error report, gateway code reads the answer in the form the leg asks for today: a network rule, a registered edit (E-08, E-10, E-12, E-20), a record the gateway keeps (a PAS pend or decision, an inquiry's outcome, the DTR questionnaire's issuer), or a conformance check. Not every one of those readers refuses an answer it cannot read: some would read nothing from it and say nothing, leaving an edit or a record unmade. So none of the three is carried, your system is asked for the answer it gave before, with the leg's own `Accept` and no `_format`, and each is recorded (`answer-form-not-carried`), on the requester's side and on the recipient's if a frame carries one.
- **Not carried: an asynchronous answer:** a `Prefer` stating `respond-async`, as a preference or a parameter of one, is never carried, and is recorded (`answer-not-carried-async`): the network does not carry an asynchronous answer's `Content-Location`, so your system's request is answered synchronously, as before.
- **A subscriber's channel wins (recipient):** a `Prefer` a subscriber's channel names on a notification your gateway delivers is kept, and the framed one is recorded (`recipient-configured`), never refused. `PAYER_DAVINCI_BACKEND_HEADERS` cannot set `Prefer` (from v1.19.0 it is dropped at boot), so a framed `Prefer` reaches your system as the requester's system sent it.
- **Recorded (recipient):** each preference framed to your gateway on a leg whose `2xx` it answers from your own records, or with an answer it builds, without forwarding the request to your system (`recipient-answered-from-records`).
- **Added (refusals, network rule, every level):** a request frame stating `format` on a leg whose frame already carries its query (a CDex Task read, a topic Subscription's interaction), a `format` that is not one query parameter value, or a `Prefer` or `Accept` that is not an HTTP field value (a control character, NUL), is refused `400` on message `integrity`, with nothing sent to your system. A participant's system cannot send such a value and a requester's gateway frames none of them, so each refusal bites only a nonconforming gateway's frame, never a participant's request. An empty `Prefer` or `Accept` is no preference, never refused.
- **Added (both roles):** the answering gateway frames the registered edits it made on a `2xx` answer (`edited`) to a requester that declares `v1hdr`, never leaving them out for room in the frame. The requester's gateway names them in `X-SHN-Edited` on the answer it relays to your system, before its own edits, by registered name, or by id when its registry holds none, and records them (`answerEditsStated`, `answerEditsUnregistered`). An `edited` that is not a comma-separated list of tokens, or is over 1024 bytes, is answered `502` on message `integrity`, and the answer is not read. A list of tokens the gateway cannot read as edit ids (more than 16, or an id form it does not know, as an answering gateway of a later release may state) is never refused: the tokens are disclosed in one `X-SHN-Edited` value, as stated, after the gateway's own edits, and counted (`answerEditsNotParsed`). Edits stated on an answer your gateway refuses after reading it, or replaces with one it builds, are neither disclosed nor recorded.
- **Unchanged:** a request your gateway builds, a module ingress client's among them, frames no preference. The gateway's own reads on a subscribe leg carry none, and a subscriber's return preference on a subscribe leg keeps its own rule. A leg that carries its query carries its `_format` there, once, as sent.
- **Mixed releases:** each change needs both gateways at v1.19.0. With an older gateway on either side, the request and the answer are carried as before, and the requester's gateway records the preferences it did not frame. A recipient's gateway rolled back to v1.17.0 or v1.18.0 refuses a framed `Prefer` on a leg other than a subscribe leg, as those releases did, until its capabilities, declared again at its start, reach the requester's gateway.

## A questionnaire package or value set expansion answer may be up to 16 MiB (v1.19.0)

- **Added (provider's gateway, every level):** on each leg it sends, your gateway states the largest answer it reads in `X-SHN-Answer-Max-Bytes`: 22 MiB of answer envelope on `dtr-questionnaire-fetch` and `dtr-valueset-expand`, which holds 16 MiB of answer body, and 8 MiB on every other leg. It reads the Hub's answer to that limit. It then holds the opened answer's body, a framed refusal's included, to the leg's body limit, 16 MiB on those two legs. An answer over it is refused `502 response body too large`, with `X-SHN-Delivered: yes`, since the payer's system answered, and recorded as your gateway's refusal on `limit`.
- **Changed (payer's gateway, every level):** your gateway reads your system's answer up to the limit the Hub states the requester reads: 16 MiB of body on `dtr-questionnaire-fetch` and `dtr-valueset-expand` when the requester reads 22 MiB, and 8 MiB otherwise, as before. It holds the sealed answer to that limit. A requester that states no limit, as every gateway before v1.19.0, or one it cannot read, is held to 8 MiB, as before. Every other leg keeps 8 MiB. An answer over the limit is refused as before, `502 response body too large` with `X-SHN-Delivered: yes`, now attested and recorded on `limit`: `{"error":"response body too large","rule":"limit"}`.
- **Added (both roles, every level):** an answer over 8 MiB takes the same budget your gateway's large request envelopes take (`ATTACHMENT_INFLIGHT_BYTES`; by default a tenth of the task's memory), until it is answered. With no room for it now, it is refused at once and never queued. It is refused with `502` and `Retry-After`, marked `X-SHN-Delivered: yes`, since the other participant's system answered and may have acted, and recorded on `limit`. It is never refused with `503`, which says nothing was acted on.
  - At the payer's gateway, the refusal is `{"error":"large answer refused: this gateway holds as many as it can","rule":"limit"}`.
  - At the provider's gateway, your system is told the recipient answered, that your gateway had no room to hold the answer now, and the wait.
- **Added (both roles, log):** each refusal of an answer for its size or for room logs one line naming the leg, the answer and body limits, the limit the requester stated, and the bytes read. The exchange record keeps the rule and the status, as before. You read the bound that applied from the leg and the requester's stated limit.
- **Changed (provider's gateway, every level):** when the Hub refuses an answer after the recipient answered and states a wait, your system is told the wait in `Retry-After`, beside the delivered answer. This covers the Hub's own refusal for its large-envelope budget, and the payer's gateway's refusal for room, whose wait the Hub relays from the network's deploy. Only a refusal for room carries a wait to your system: a delivered refusal on any other rule, or one that states no wait, is answered as before.
- **Changed (both roles, every level):** a refusal of an answer for its size, or for the room to hold it, is recorded on `limit`, where releases before v1.19.0 recorded `routing`. It covers your gateway's own refusal, the payer's gateway's attested refusal, and, as your gateway records them, the Hub's refusals of an answer over its limit or with no room to hold it (`502`, delivered). The Hub's refusal of a request it has no room for (`503`, nothing delivered) stays on `routing`. A gateway before v1.19.0 attested its size refusal on `routing`, as every gateway attests its refusal of its system's redirect to another origin; the Hub relays neither's text. Your gateway answers a refusal on `routing` as the recipient's gateway's refusal of its system's answer (`502`, delivered), no longer as `response body too large`, and records it on `routing` as attested. Before, a refusal of a redirect was answered as an answer too large.
- **Changed (provider's gateway before v1.19.0, behind a payer's gateway from v1.19.0):** a gateway before v1.19.0 reads a size refusal only on `routing`. When the payer's gateway refuses its system's answer for size, now attested on `limit`, the earlier gateway answers your system with its delivered refusal, `502` marked `X-SHN-Delivered: yes` (`the recipient received this request and answered, but its gateway refused to send the answer; …`), where it answered `502 response body too large`. It is still delivered yes, so nothing is sent again.

## The validator backport names who modified it and the upstream versions it matches; two deploy texts say what they mean (v1.19.0)

- **Changed:** the backport's modified `ValidatorWrapper.java` (`deploy/validator/backport/src/`)
  names who modified it, Smart Health Network, and the upstream versions it matches: it is modified
  from HAPI FHIR v8.10.0, whose `ValidatorWrapper.java` is unchanged through v9.0.0 (both tags hash
  to the backport's `upstream_source_sha256`). The comment keeps its two lines, so the compiled class,
  the patched WAR and every output hash in `provenance.json` are unchanged. Only
  `patched_source_sha256` moves, to the new source's hash.
- **Changed:** the evaluation HAPI image's Dockerfile (`deploy/eval/hapi/`) describes its IG set
  exactly: the validator image's 2.0-lane HL7 packages at the same versions and digests, with the
  same validation-support package and without SHN's carry package, which that lane also loads. It
  no longer compares the set with a deployment outside this module.
- **Changed:** the validator recordings' READMEs (`deploy/validator/testdata/recordings/`,
  `app/testdata/recordings/`, `engine/testdata/recordings/`) describe how each recording's
  requests were re-sent, without naming a script the module does not ship. Each recording's own
  `captured` record is unchanged.

## A DTR client's ValueSet $expand and $log-questionnaire-errors reach its payer through both gateways (v1.19.0)

- **Added (provider's gateway, at every conformance level, with no setting):** your gateway serves a DTR client's ValueSet `$expand` and its `$log-questionnaire-errors` report, the two calls DTR has it make to its payer beside the questionnaire package and its rounds. They ride two new legs, `dtr-valueset-expand` and `dtr-questionnaire-error-log` (evolving). Each is served at the payer's own DTR base on your gateway, `POST /dtr/payer/{payer}/ValueSet/$expand` and `POST /dtr/payer/{payer}/Questionnaire/$log-questionnaire-errors` (the base the adaptive addresses your gateway issues for that payer are under), and at the plain `POST /ValueSet/$expand` and `POST /Questionnaire/$log-questionnaire-errors`. A call at the plain endpoint goes to the payer whose questionnaire package, carried by your gateway, issued the ValueSet or Questionnaire it names: a canonical named with its version is matched by that url and version, and one named with none by its url, across every version your gateway recorded for it. Routing by issuer knows only the issuers your gateway has recorded: a url a second payer also issues, whose package your gateway never carried, goes to the payer whose package it did carry. Each call is carried as your client sent it, at the `pa.dtr` line the pair shares or, when they share none, at your gateway's own (refused for the pair only under your own `REQUIRE_SHARED_LINE`), and authorized for no patient. The payer's answer reaches your client as its system wrote it; an expansion is never parsed, and is held to the same answer bound as a questionnaire package's. Neither call nor answer is judged for its conformance at any level. A `$log-questionnaire-errors` report must carry no PHI (DTR-oper-2b); your gateway never reads it for any.
- **Added (provider's gateway):** the refusals your gateway makes itself, before anything is sent. A bearer whose scopes permit neither call is refused `403` (`insufficient_scope`) on `authority`, before the body is read: `$expand` takes a scope that permits reading a ValueSet (`system/ValueSet.read`, `system/ValueSet.r`, the DTR IG's `system/valueset.rs`, `system/*.read` or `system/Davinci.write`), and the report takes the scope the questionnaire routes take. A body over the network's request limit is refused `413`. A base naming no registered payer, a plain-endpoint call naming no ValueSet or Questionnaire your gateway recorded, one whose canonical more than one payer issued, and one naming more than 256 are each refused `422` on `routing`, naming the payer's DTR base. A gateway that cannot read its issuer record answers `503`, as its own failure. A payer whose gateway does not take the leg is refused by the network, and that refusal is carried as on every leg.
- **Added (provider's gateway):** the ingress CapabilityStatement at `GET /metadata` declares FHIR R4's `ValueSet.$expand` and DTR's `Questionnaire.$log-questionnaire-errors`, and the SMART configuration's `scopes_supported` adds `system/ValueSet.read`.
- **Added (access line and exchange record):** `issuerMatch`, on a call at a plain DTR endpoint whose payer your gateway found by issuer: `canonical` when each canonical the call named that your gateway recorded was matched by its url and version, `url` when one it named with no version was matched by its url alone. It is stated once the record names the payer, even if the call is then refused because that payer is not registered. Absent otherwise. The exchange kinds add `dtr-valueset-expand` and `dtr-questionnaire-error-log`, and the routes `dtr-expand` and `dtr-error-log`.
- **Added (payer's gateway, unconditionally):** your gateway takes both legs and declares them. Each is delivered, as the provider's client sent it, under your system's DTR base (`PAYER_DAVINCI_DTR_BASE_URL`, or `PAYER_DAVINCI_BASE_URL` without it, or the base your system publishes for the line), at `/ValueSet/$expand` and `/Questionnaire/$log-questionnaire-errors`, with `X-SHN-Requester` naming the provider as on the other DTR requests. Your system's answer, whatever its status, is carried to the provider as it wrote it, apart from a `Location` header it states, which your gateway removes as on every DTR answer (E-24). A system that serves neither operation answers for itself, and that answer is carried.
- **Added (provider's gateway, at start-up):** a provider's ingress client registering a ValueSet scope that SMART does not spell (for example `system/valueset.read`) is warned of as the gateway starts, naming the client and the scope. The gateway still starts, as it did before, and the scope permits nothing, so the `$expand` routes refuse that client `403` (`insufficient_scope`) on `authority` unless its other scopes (the umbrella, a wildcard or a correctly spelled ValueSet scope) admit it; the warning says which. Each such scope is warned of. SMART's spellings and the DTR IG's own `system/valueset.rs` warn of nothing.
- **Added (Go API):** in `engine`, `DTRIssuerURLStore`, a `DTRIssuerStore` that also resolves a url named with no version (`LookupDTRIssuerURL`), implemented by the in-memory record (`*MemDTRIssuers`) and, in `connectors/pgstore`, the Postgres store (`*PgStore`). A gateway finds it by type assertion, so a record that implements `DTRIssuerStore` alone works as before: it resolves no url alone, and a call at a plain DTR endpoint naming only such a url is refused `422` on `routing`, naming the payer's DTR base. Also `RouteDTRExpand`, `RouteDTRErrorLog`, `ExchangeRecord.IssuerMatch` with `ExchangeIssuerMatchCanonical`, `ExchangeIssuerMatchURL` and `ExchangeIssuerMatches`, `ProviderScopesReachResourceRoutes`, `ProviderBootRefusedScopeResources`, `ProviderBootWarnedScopeResources` and `ProviderBootRefusalRelease`; in `diagnostics`, the access line's `IssuerMatch`.
- **Deprecated (provider's gateway, at start-up):** starting with a misspelled ValueSet scope. From shn-gateway v2.0.0 the gateway will not start with one, as it already does not with a misspelled scope on another route's resource type.
- **Changed (metrics):** the exchange record's EMF series bound rises from 1,023 to 1,117 (1,342 with the conformance and in-flight metrics, from 1,248), and the HTTP server metric's series bound from 1,229,824 to 1,268,256, with the two legs' exchange kinds and the four routes. They are caps: a gateway reaches only the combinations its own traffic produces.

## A CRD request answered with another request's failed CDS service listing read is recorded as the payer's system's failure (v1.19.0)

- **Changed (payer's gateway, the access line, metrics and the exchange record):** a CRD request answered with a failed read of your CDS service listing that another request made settles as your system's upstream error, as the request that made the read does. That covers a request inside the five seconds a failed read is remembered, and one that waited for a read that failed. Its `backend` is that read's class, with no status and no latency, and `BackendCalls` counts no call of its own, so `BackendError`, where it counts the read's class, counts each such request, not one per failed read. Before v1.19.0 such a request was recorded as your gateway's own refusal, naming no rule.
- **Changed (payer's gateway):** a CRD request that ends while it waits for another request's read of your listing is recorded as `other`, as a call cut short by its request's end is. Before v1.19.0 it was recorded as your gateway's own refusal.
- **Unchanged:** the answer, `502 payer CDS service listing unavailable`, and what is sent to your system.

## A Hub refusal of a federated query whose token names no custodian is recorded on authority (v1.19.0)

- **Changed (requester's gateway, exchange record, every conformance level):** the network can
  now require a custodian on a consent-gated leg, behind a setting that is off in every
  environment. Where it is on, the Hub refuses `403` a federated query whose token names no
  custodian (`authz token names no custodian on a consent-gated leg`), or whose involved
  patient's token names none (`an involved patient's authz token names no custodian on a
  consent-gated leg`). Your gateway answers your system `502 hub refused the exchange: …` as
  for every Hub refusal of its own standing. It now records either refusal as `refused` on
  `authority`, the rule its `X-SHN-Refusal` names. Before, it was recorded with outcome `other`,
  naming no rule.
- **Unchanged:** while the network's setting is off, no such refusal is made. Your gateway
  declares the `custodian` token claim from shn-gateway v1.18.0, so its federated queries carry
  a custodian wherever the facility's gateway declares it too.

## A payer's system is told which provider the network authenticated as the sender of each CRD hook call (v1.19.0)

- **Added (payer's gateway, at every conformance level, with no setting):** each hook call your gateway makes to your CDS service within a provider's CRD request (`/cds-services/<service id>`, for the order-select, order-sign and order-dispatch hooks), and each read of your system of record within it, carries `X-SHN-Requester: <provider participant id>; identifiers="<system>|<value> …"`, naming the provider the network authenticated and the NPIs the network's registry attests for it, as on a provider's PAS request. The body is unchanged: a system that ignores the header receives exactly what it did before. Your gateway sets it alone and never carries one from a caller or from the provider's request frame. The read of your CDS service listing (`GET /cds-services`) names no one: one read of it serves every CRD request your gateway carries while it holds the listing. With CDS Hooks client authentication, the client JWT a hook call carries is your gateway's own credential, and the header changes nothing in it.
- **Changed (payer's gateway, on these legs, at every conformance level):** a sender the network cannot state reaches nothing of your system. A provider whose registry entry your gateway does not hold when the leg opens is answered `500 the gateway cannot name the request's sender to its participant's system: the sender left its registry after the request reached it; nothing was sent`. That is your gateway's own failure, never a judgment of the request, and it is recorded as that failure (outcome `other`, no rule), not as a refusal. A sender your gateway's registry holds in a role that does not send these requests is refused `403 the request's sender is not registered in a role that sends this request; nothing was sent` on `authority`. Before v1.19.0, such a request was carried, naming no sender.

## The validator and evaluation HAPI image builds take the Tomcat jars from an optional build context (v1.19.0)

- **Changed (build, `deploy/validator`, `deploy/validator/backport` and `deploy/eval/hapi`):** the
  three Tomcat 11.0.25 jars the build puts in place of the HAPI WAR's 11.0.22 ones are fetched in
  a `tomcat-jars` stage, which a build may replace with a build context of the same name
  (`--build-context tomcat-jars=docker-image://<image>@sha256:<digest>`, or compose
  `additional_contexts`). `deploy/validator/verify.sh` and `deploy/validator/backport/prepare.sh`
  pass one when `SHN_TOMCAT_JARS_CONTEXT` names it, and refuse a value other than
  `tomcat-jars=docker-image://<image>@sha256:<64 hex>`. Either way the
  build checks each jar against the same pinned sha256, so the context adds no trust.
- **Unchanged:** a build that passes no such context, as a build of your own does, fetches the
  jars from Maven Central against their pins, as before. The images' contents are unchanged.

## A payer's backend headers never carry a header the gateway sets itself (v1.19.0)

- **Deprecated (payer's gateway, `PAYER_DAVINCI_BACKEND_HEADERS`):** a header your gateway sets itself on a request to your system is never one of these fixed headers. `X-SHN-Requester`, `X-SHN-Edited` (the edits the network discloses), and `If-Match` and `Prefer` (a subscriber's own conditions on a call of its Subscription) are dropped from the setting, with a boot warning naming each, and never sent. Each is your gateway's or the network's statement, so a configured value never reaches your system on a request where the gateway sets none, such as the CDS service listing read or a connectivity probe. The names refused at boot (`Authorization`, `Content-Type`, `Accept`, `X-Correlation-Id` and the rest) stay refused.
- **Changed (Go API):** `engine.WithBackendHeaders` drops every name `engine.BackendRequestHeaders` lists, not `X-Correlation-Id` alone, and a set left with none adds nothing to the client.
- **Added (Go API):** `engine.BackendRequestHeaders`, the header fields the gateway sets itself on a request to its participant's own system, canonicalized.
- **Upgrade note (payer's gateway):** a gateway upgraded with `X-SHN-Requester`, `X-SHN-Edited`, `If-Match` or `Prefer`, in any case, in `PAYER_DAVINCI_BACKEND_HEADERS` boots, drops each with a warning (`gateway: WARNING PAYER_DAVINCI_BACKEND_HEADERS names <name>, a header this gateway sets itself: it is dropped and never sent; a later major release refuses it`), and keeps the rest of the setting. Dropped with a warning; refused from the next major. Remove the name from the setting: your gateway sets each of these itself where it applies.

## The gateway builds on shn-sdk v1.20.0 (v1.19.0)

- **Changed:** the gateway pins shn-sdk v1.20.0.
- **Changed (provider):** the provider ingress CapabilityStatement's `$next-question`
  documentation now says that a round sent to the plain endpoint with no address your gateway
  re-keyed is routed to the payer whose questionnaire package, carried by your gateway, issued the
  Questionnaire it names, and refused when no one payer did, as your gateway has routed such a
  round since shn-gateway v1.18.0. Before, it said such a round was refused.
- **Unchanged (every role):** shn-sdk v1.20.0's other changes are in code your gateway does not
  call with them set, or do not change what it sends, answers, refuses or records:
  - the consent check reads its answer to 8 MiB and fails one over it as a failed consent check,
    as it did when the answer was cut at that size;
  - the SDK's requesters, which your gateway does not call;
  - the leg table's `crd-visit` leg, named ahead of its taxonomy row, which the network routes
    nowhere until the row lands.

## A refusal the network makes itself is marked the network's, naming its rule (v1.19.0)

- **Added (every gateway, every route it mounts, every conformance level):** every error answer
  your gateway builds itself for your system carries `X-SHN-Refusal`, naming one mark:
  - the network rule it refused on: `authentication`, `authority`, `consent`, `routing`, `replay`,
    `integrity`, `audit`, `fidelity`, `conformance` or `limit`;
  - `participant-system`: a participant's own system, yours or your counterpart's, did not
    answer usably;
  - `unreachable`: the network could not reach the next party (the Hub, the Authorization
    Framework or the recipient's gateway) or got no answer from it (none in time, or its
    connection failed after the request was sent), or the recipient's gateway took no action
    because it does not know yours yet;
  - `fault`: a network component that was reached failed itself, or refused on no rule the mark
    can name.

  An answer carried from your counterpart never carries it, so the header tells an answer your
  gateway built from any answer carried from your counterpart, with no need to read the text. A
  refusal or failure of your counterpart's gateway, which the Hub delivers, is marked by how that
  gateway answered the Hub:
  - in its answer frame (the refusals it answers the leg with once it has read the request, when
    it can send that frame): carried as that gateway sent it, without the header;
  - with a `4xx` (a refusal before that, a request it could not decrypt among them): your gateway
    answers `the recipient's gateway refused the exchange (<status>)` and marks it `fault`, since
    the Hub states no rule of it;
  - with a `5xx` stating nothing the Hub reads: your gateway answers that the recipient may have
    received the request, and marks it `participant-system`. A known limitation: the Hub cannot
    tell that gateway's own refusal or failure, its refusal of an answer it cannot send among them,
    from its system's, so both are marked `participant-system`;
  - with its `502` stating that it refused to send its system's answer after its system answered:
    marked with the rule that gateway attests; `fault` when it attests none, or `fidelity`, whose
    stage the Hub's answer does not carry;
  - with its `503` stating that it took no action: `routing` when it had no room for the envelope,
    and `unreachable` when it does not know your gateway yet;
  - with no answer the Hub could read: `unreachable` when it could not be reached, none came in
    time or the connection failed after the request was sent, and `fault` when its answer could
    not be read.

  A refusal the Hub makes itself after forwarding (of an answer it could not carry, or for an audit
  record it could not append) is marked with the Hub's rule, whatever that gateway answered. An
  answer from a proxy or load balancer in front of that gateway, which the Hub cannot tell from
  that gateway's, is marked as if that gateway gave it: a known limitation, under which a `5xx`
  such a proxy answers while that gateway is down is marked `participant-system`, not
  `unreachable`.
- **Added (FHIR routes):** where a route that keeps an exchange record answers an
  `OperationOutcome` it builds (the FHIR operation routes, and a FHIR read's or search's `404`),
  its first issue names the mark in `details`, as a coding with system
  `tag:smarthealthnetwork.org,2026:network/refusal`, ahead of the delivery coding
  (`tag:smarthealthnetwork.org,2026:gateway/delivered`) when one is stated.
- **Added:** on the CDS Hooks route, the discovery and configuration documents, the token endpoint
  and the `/scenario` routes, the body and its content type are unchanged: the header alone marks
  the answer. On the token endpoint, an assertion whose `jti` was already spent is marked
  `replay`, and one with no `jti` is marked `authentication`; both keep the text `missing or
  replayed jti`.
- **Added:** the mark follows the exchange record, which the gateway now keeps for every call
  whether or not `ExchangeObserved` is set, and still emits only when it is. A refusal recorded
  on rule `other` is marked `fault` and logged:
  `gateway: refusal <status> on route <route> by <party> named no rule: marked fault`.
- **Changed (exchange record):** refusals that recorded `other` now record the network rule they
  refuse on, each with its registered reason. Their answers are unchanged.
  - Every ingress: a request body that cannot be read whole (`400 read body failed`) is
    `integrity`.
  - CDS Hooks ingress:
    - a request that cannot be read (`400 parse cds request failed`) is `authority`; one that
      repeats a member name is `integrity`; one past the relay's carrying limits is `limit`;
    - a request with no `context.patientId` is `authority`;
    - an unknown CDS service (`404`) is `routing`.
  - Eligibility, on the provider's ingress and the payer's gateway: a request that cannot be read
    (`parse eligibility request failed`, `parse member failed`) is `authority`; one that repeats a
    member name is `integrity`; one past the carrying limits is `limit`. A Bundle whose entries
    cannot be read one way only is `authority`. A request whose payer-naming members cannot be
    read is `routing`.
  - PAS inquiry, on the provider's ingress and the payer's gateway, follows the same rules:
    - a Bundle, entry or Claim that cannot be read is `authority`, `integrity` for a repeated
      member name, or `limit` past the carrying limits;
    - a body that is not a Bundle, a Claim with no patient, and a Bundle with no `Claim.patient`
      are `authority`.
  - A provider's base, or a payer's PAS base, that names no provider or payer (`404`) is `routing`,
    each with its registered reason.
  - Module 1's `/scenario` routes:
    - a request missing its member or continuation, or naming an unknown branch or persona set,
      is `integrity`;
    - an unknown or lost continuation, a member with no canary twin, and no such pending scenario
      are `routing`.
- **Changed (embedding the engine without `ExchangeObserved`):** the gateway now knows what it
  already knew with `ExchangeObserved` set, and answers as it did then:
  - a gateway that refuses its own answer after its system answered (a requester key it cannot
    seal to, or the answer's token refused) attests the refusal delivered to the Hub, with the text
    that says the recipient may have acted;
  - a responding gateway that fails says whether it failed before or after forwarding the request
    to its system, where it said that was not known.

  A gateway built from this repository always sets `ExchangeObserved`, so its answers are
  unchanged.
- **Changed (exchange record):** answers that recorded a refusal on `other` now record what they
  are. Their answers are unchanged.
  - The DTR answer carried across IG lines: when it cannot be renamed into your line, the record is
    `refused` on `fidelity`, stage `build`. When the renamed answer fails its check at your line,
    it is `fidelity`, stage `verify`.
  - The gateway's own failure is outcome `other`, never a refusal. This covers:
    - a check that could not run on an answer it carries (no validator lane, the validator
      unavailable, a profile that could not be checked);
    - the DTR answer's line check that could not run, or its Provenance record that failed;
    - a Coverage search your system answered unreadably on the DTR ingress;
    - module 1 finding an answered leg unusable for its scenario, its member's open order with no
      identity, or its own build of an item, amendment or Provenance after the legs answered;
    - a refusal this gateway built that its own ownership check then refused (a bare `500`).
- **Deprecated (CDS Hooks route):** the JSON error body, with its `error` member and the problem
  details members after it. From shn-gateway v2.0.0, the route answers its own errors as an
  `OperationOutcome` in `application/json`, carrying the mark's coding and the delivery coding,
  as CRD's hook-10 asks. Until then, the body is unchanged.

## The validator image's notices name only what its HAPI WAR carries (v1.19.0)

- **Fixed:** the validator image's third-party notices (`deploy/validator/licenses/`) are drawn
  from the notices of the Kit, which bundles a second WAR. Where that WAR carries another
  version of a library, a row named that version's licence, licence texts, jar-carried files and
  sources beside the HAPI WAR's. Each row now names only the version the image's HAPI WAR
  carries. Hibernate ORM lists only Apache-2.0 (its 7.x licence) and logback only its 1.6.5
  licence, and each jar-carried licence file named is in the HAPI WAR's own jar. Five licence
  texts leave `licenses/third-party-licenses/`: `EPL-1.0.txt`, `LGPL-2.1.txt`,
  `mssql-jdbc-12.4.3.jre11.txt` and `swagger-ui-5.21.0.txt`, which only the other versions
  needed, and `jul-to-slf4j-2.0.17.txt`, the same text as the licence file in the HAPI WAR's
  `jul-to-slf4j` jar, which its row now names.
- **Unchanged:** the libraries the image carries and their licences. No licence text the image
  needs was missing before, and none is removed now.

## A payer's Location on a 2xx answer is removed under a registered edit (E-24) (v1.19.0)

- **Changed (payer, on CDS Hooks, DTR `$questionnaire-package` and `$next-question`, the PAS submission, update and inquiry, coverage eligibility forwarded to your own endpoint, and the CDex `$submit-attachment`, at every conformance level):** when your system answers with a `2xx` that states a `Location`, your gateway relays the answer into the network without it as registered edit E-24 (`answer-location-remove`), and its exchange record names the edit (`answerOwnership` `edited`, `answerEdits` `["E-24"]`). The `Location` names an address in your own system, which the provider's system cannot reach through the network. Before, the `Location` was left out without a record.
- **Unchanged:** what the provider's system receives. The body is your system's byte for byte, so its `ETag`, `Last-Modified` and `Retry-After` are carried as before. An answer that states no `Location` is relayed exactly and records no edit. A CDex Task's `Location` is still E-16's, and a Subscription's E-23's. On a notification delivery's answer and a CDex Task read's answer the `Location` is still left out without a record.
- **Mixed releases:** the edit is made by the payer's gateway alone, so it needs no release of the provider's gateway.

## A PAS request keeps the media type its sender declared (v1.19.0)

- **Changed (provider, on the PAS submission, update and inquiry carried from its own system, at every conformance level):** your gateway frames the request with the FHIR JSON media type your system declared, `application/fhir+json` or `application/json`, with its parameters (for example `;charset=utf-8` or `;fhirVersion=4.0`), as it has framed a DTR operation, and the payer's gateway sends the payer's system that type as `Content-Type`, with the matching `Accept`, as a direct client's request would reach it. Your system's own `Accept` is never sent in its place: the network reads a PAS answer as FHIR JSON to carry it. A request that declares neither type is framed `application/fhir+json`, as before. Before, every PAS request reached the payer's system as `application/fhir+json`.
- **Unchanged:** a PAS request your gateway builds itself, a module ingress client's among them, is framed `application/fhir+json`. A CDS Hooks request is `application/json`.
- **Mixed releases:** every published payer's gateway that accepts request frames, as each does by default, already sends the type a PAS request frame declares, so the change takes effect when the provider's gateway is at v1.19.0, whatever the payer's release.

## A record your system of record answers for another patient is recorded by what it is (v1.19.0)

- **Changed (provider's gateway, CDS Hooks and `$questionnaire-package` ingress, every conformance
  level):** a request is still refused `502 system of record returned another patient's
  resource` (or `502 system of record returned a Binary resource`), with nothing sent, when a
  record your system of record answers for it is another patient's. From shn-gateway v1.19.0 the
  exchange record and the access line say what it is:
  - a record your gateway adds to the request: under enrichment (`ENRICH_NATIVE_REQUESTS`),
    the prefetch values it fills and the Patient and Coverage it adds to a
    `$questionnaire-package` request; and what it reads through your EHR's `fhirServer`, which it
    carries to the payer in a CDS Hooks request's `prefetch.coverage`. This includes a request
    refused `502 no coverage to route by: fhirServer returned another patient's coverage`. It is a
    refusal of the gateway's own edit: outcome `refused`, rule `fidelity`, stage `build`;
  - a Coverage your system of record answers only to choose the payer by, which your gateway
    does not send: by default; under enrichment, from a system that names the patient by an id
    other than the request's, or after the enrichment's own Coverage search could not be
    answered or found no active Coverage; and any Coverage but the one added to a
    `$questionnaire-package` request. No network rule refuses it: outcome `upstream-error`,
    naming no rule, your gateway answering for its system's failure.

  Before v1.19.0 each was recorded with outcome `other`.

## A payer's system is told which provider the network authenticated as the sender of each eligibility, DTR and documentation submission request (v1.19.0)

- **Added (payer's gateway, at every conformance level, with no setting):** each call your gateway makes to your system within a provider's coverage eligibility request (the forward to your `PAYER_ELIGIBILITY_URL`, or, without one, each read of your system of record the answer is built from), its DTR questionnaire requests (the `$questionnaire-package` forward and each `$next-question` round, with the member's lookups) and its documentation submission (the `$submit-attachment` forward) carries `X-SHN-Requester: <provider participant id>; identifiers="<system>|<value> …"`, naming the provider the network authenticated and the NPIs the network's registry attests for it, as on a provider's PAS request. The body is unchanged: a system that ignores the header receives exactly what it did before. Your gateway sets it alone and never carries one from a caller or from the provider's request frame.
- **Changed (payer's gateway, on these legs, at every conformance level):** a sender the network cannot state reaches nothing of your system. A provider whose registry entry your gateway does not hold when the leg opens is answered `500 the gateway cannot name the request's sender to its participant's system: the sender left its registry after the request reached it; nothing was sent`. That is your gateway's own failure, never a judgment of the request, and it is recorded as that failure (outcome `other`, no rule), not as a refusal. A sender your gateway's registry holds in a role that does not send these requests is refused `403 the request's sender is not registered in a role that sends this request; nothing was sent` on `authority`. Before v1.19.0, such a request was carried, naming no sender.

## A topic Subscription's closed shape does not read its meta.profile, and carries a channel.payload left out whose content is stated (v1.18.0)

- **Changed:** on the PAS topic's and the HRex Task topic's subscribe legs, the notifier's gateway holds a Subscription to its topic by its `criteria`, the topic's canonical, alone: its `meta.profile` is not read. A Subscription whose `meta.profile` names a topic's own Subscription profile alone (PAS 2.1.0's `profile-subscription`, which derives from R4's Subscription, as its example writes it), any other profile, or none reaches the notifier's system as sent, at every conformance level, the gateway adding no profile, and the notifier's own answer reaches the subscriber as sent. Before, a `meta.profile` that did not name the Backport Subscription profile was refused `403` on authority.
- **Changed:** a Subscription that states no `channel.payload` value, which PAS 2.1.0 makes optional, its content stated on `_payload` (the Backport payload-content extension), is carried as sent. Before, it was refused `403` on authority.
- **Changed:** the refusal of an extension outside the Backport IG's allowlist, still `403` on authority, says why: the network cannot tell whether an extension it does not know widens what the notifier's system sends, or to whom.
- **Changed:** the refusal of a channel stating no payload and no content at all, still `403` on authority, says why: its notifications would carry no body, which names nothing the notification leg, scoped to the subject a notification names, can bind to a subject.
- **Changed:** a `channel.type` carrying the Backport channel-type extension, which names a channel other than `rest-hook`, is refused `403` on authority saying why: the notifier's system would deliver on that channel around the network's notification address. Before, it was refused the same way as an extension outside the allowlist.
- **Unchanged:** a `criteria` other than the topic's canonical, a payload stated as anything but `application/fhir+json`, a content outside the topic's, a channel stating no payload and no content at all, and a `modifierExtension` are refused `403` on authority.

## The fhirServer read's startup line states the carry (v1.18.0)

- **Fixed (provider, with the Da Vinci ingress on):** the line a gateway logs at startup for `CDS_FHIR_SERVER_READ=public` or `private` says that the Coverage, and up to five payor Organizations, are read through the request's `fhirServer` to choose the payer, and that the records the gateway chose the payer by are carried to the payer as `prefetch.coverage` (edit E-07). Earlier releases logged that nothing read is carried, which has not held since v0.61.0, and named no Organization read. Only the log line changes; the read and the carry are as before.

## A facility's gateway refuses a federated query whose token names another custodian (v1.18.0)

- **Added (facility):** your gateway refuses `403`, on per-leg authority and at every conformance level, a federated query whose token names a custodian other than your facility. The refusal is an OperationOutcome naming `authz token's custodian is not the recipient`, the Hub's own sentence for the same rule. Your gateway refuses it before it reads your system of record or asks the consent service, so nothing is disclosed. The Hub already routes such a token only to its custodian, so your gateway holds the same rule a second time. A token that names your facility, or names no custodian, is answered as before. Only a token the network mints can name a custodian, and the network mints none yet, so no exchange meets this refusal until it does.

## A gateway declares the `custodian` token claim, and declares its capabilities again while it runs (v1.18.0)

- **Added (every role):** with its capabilities (`PUT /register/{id}/capabilities`), your
  gateway declares the token claims its SDK understands (`tokenClaims`), today `custodian`. The
  network names a custodian in a token only for a pair whose gateways both declare it, and names
  none yet, so nothing your gateway sends, answers, refuses or records changes until it does.
- **Changed (every role):** a running gateway declares its capabilities again every 6 hours,
  each wait moved by up to a tenth either way so a fleet does not renew in step. Before the
  network names a custodian in any token, it will treat a declared token claim that is not
  renewed as none. A renewal that fails is retried
  until the next is due, then starts over; it is logged and never stops your gateway serving, and
  `GET /health`'s `capability-declaration` check says where it stands. A `409` is now logged as
  `gateway: capability declaration not applied, declaring again at the next renewal`, and the next
  renewal declares again, where before the gateway did not resend it until its next start. A
  `404` or `405` starts its tries over at each renewal, so it is logged a few times every 6
  hours, where before it was logged once. Each renewal the registrar stores is recorded as the
  network records any declaration (`redeclared`), so the audit views show one about every 6
  hours for each running gateway.
- **Rolling back:** a release from v1.1.0 to v1.17.x declares its capabilities at each start
  without `tokenClaims`, so it clears the claim at its first start. A release before v1.1.0 never
  declares: it stops renewing the claim, which the network will treat as none before it names
  a custodian in any token. You do nothing in either case.

## A participant's error answer keeps its ETag, Last-Modified and Retry-After (v1.18.0)

- **Changed (every role, on every leg whose answer is relayed, at every conformance level):** a participant's own `4xx` or `5xx` answer reaches the requester's system with its `ETag`, `Last-Modified` and `Retry-After`, as its `2xx` has since v1.3.0, besides its status, media type and body. A payer's `429` or `503` now carries its back-off, so a provider can honour it as it would directly. Each value is carried as sent. One a message frame cannot carry is left out and named in the exchange record's `answerHeadersNotCarried`, and the answer goes through with the rest. Before, a non-`2xx` carried none of these headers.
- **Unchanged:** a refusal your gateway writes itself states none of its participant's headers, and the network's own `503`s keep their own `Retry-After`: the Authorization Framework's on its limit, the Hub's when it has no room for a large envelope or has not yet read the network's membership, and a recipient's gateway's attested wait when it took no action. No other header of an answer is carried. A `WWW-Authenticate` challenge on a participant's `401` or `403` is about its gateway's own credential to its system, not the requester's, and names an address inside that system.
- **Mixed releases:** the frame headers are already allowlisted, so a gateway from an earlier release reads such an answer and writes it without them. A gateway from v1.18.0 on that gets an error answer from an earlier one finds none to write.

## A PAS Subscription may name another filter parameter beside its organization filter (v1.18.0)

- **Changed:** a payer's gateway carries a parameter beside a PAS Subscription's organization filter to the payer's system as the provider wrote it, with a modifier, a comparator or a value list, at every PAS line and every conformance level, and the payer's own answer reaches the provider as sent. A Subscription's filters are a conjunction, so another parameter can only narrow what the payer sends. Before, any other parameter was refused `403` on authority.
- **Changed:** a parameter the payer's system could read as the organization filter in place of the one the gateway checks counts as the organization filter: a name equal to `org-identifier`, `orgIdentifier` or `identifier` once case, hyphens and underscores are set aside, and any of these with a modifier or after a resource type. Beside the organization filter it names the filter twice, refused `403` on authority, nothing reaching the payer's system.
- **Changed:** an organization filter listed for a resource other than `ClaimResponse`, the resource the PAS topic triggers on, is refused `403` on authority: it would not hold the notifications to the provider's own.
- **Unchanged:** every value of the organization filter's list is held to the provider's attested identifiers, and a filter holding a percent sign, plus sign, backslash, space or control character anywhere stays refused `403` on authority before it is read, another parameter's value that needs an escape among them, and so does a modifier holding more than letters, digits and hyphens, such as a chain after a type modifier.

## A PAS decision notification's receiver code is checked only when present (v1.18.0)

- **Changed:** a payer's gateway holds a ClaimResponse's `applicationReceiverCode` to the provider only when the ClaimResponse names one. PAS 2.0.1 and 2.1.0 define no `extension-TransmissionIdentifiers`, and at 2.2.1 the receiver code is optional; a decision notification whose ClaimResponse names none reaches the provider's endpoint, at every PAS line and every conformance level. The notification address the payer's gateway minted for the one Subscription holds it to its subscriber. Before, such a notification was refused `403` on authority.
- **Changed:** a notification whose content carries no ClaimResponse is refused `422` on authority, its patient unidentifiable: the `pas-subscription-notify` leg names the patient its ClaimResponse names, for its token and its Audit Plane record. Before, it was refused `403` on authority.
- **Changed:** a ClaimResponse whose extensions, or its TransmissionIdentifiers extension's own, are not an array of objects is refused `403` on authority, its receiver unreadable: a lenient reader may still take a receiver from such a form. Before, an element that was not an object was passed over.
- **Unchanged:** a receiver code naming an identifier the network does not attest for the provider, or one the gateway cannot read, is refused `403` on authority, and is checked before the patient.

## A DTR round at the plain base is routed by the payer that issued its Questionnaire (v1.18.0)

- **Added (provider's DTR ingress):** a `$next-question` round posted to the plain `/Questionnaire/$next-question` with no adaptive address the gateway issued is routed to the payer whose package carried its Questionnaire, so a DTR client configured with only the base it fetched its package from works. Each package answer the gateway carries records, for each Questionnaire and ValueSet in its bundle and the adaptive Questionnaire its QuestionnaireResponse contains, the canonical, the payer and the line: no questionnaire content and no patient value. The round is delivered at the payer's own DTR base. A record is kept 184 days from its last change; with `SHN_STORE_DATABASE_URL` it is shared by every replica and survives a restart (`gw_dtr_issuer`), and without it a restart empties it.
- **Changed:** a round naming no address and no Questionnaire a package carried is still refused `422` as `routing`, now naming both: `a $next-question round names no payer: it carries no member, order or coverage to route by, no adaptive address this gateway issued, and no Questionnaire this gateway carried in a payer's package. Fetch the questionnaire package through this gateway and call the questionnaireAdaptive address it returns`.
- **Added:** refusals of a round routed by its issuer, each recorded as `routing` at every level, with nothing sent:
  - a Questionnaire two payers' packages carried, or two canonicals naming two payers: `422 the round's Questionnaire was carried in more than one payer's package, so it names no one payer: call the questionnaireAdaptive address the package returned`;
  - a round naming more than 256 distinct Questionnaire canonicals, more than a package records, with none looked up: `422 the round names more than 256 Questionnaires, more than a questionnaire package records, so it names no one payer: call the questionnaireAdaptive address the package returned`;
  - a recorded payer that is no longer a registered payer: `422 the payer whose package carried the round's Questionnaire is not a registered payer: fetch the questionnaire package again`;
  - a payer whose gateway does not accept framed DTR operations: `502`, as the package route answers.
  A record the gateway cannot read is `503`, the gateway's own unavailability: recorded as its own failure (outcome `other`), never as a refusal or as no payer.
- **Added (metrics):** `StoreError` (`shn.gateway.store.errors`) counts `dtr-issuer`: the issuer record could not be written (the package answer is carried unchanged) or read (the round is answered `503`).

## The gateway builds on shn-sdk v1.19.0 (v1.18.0)

- **Changed:** the gateway pins shn-sdk v1.19.0.
- **Changed (every role):** a token that names a custodian (`custodian`, shn-sdk v1.19.0's
  `Token.Custodian`) is now carried as signed. Your gateway decodes the token it is minted into
  the pinned SDK's `Token` and re-encodes it to carry it in an envelope, and it verifies the one a
  leg brings by re-encoding it the same way. A release on an earlier SDK drops the field in either
  step, so a token that names a custodian would fail its signature. The network does not mint one yet, and will name a custodian only for
  a pair whose gateways both declare the `custodian` claim, so nothing your gateway sends,
  answers, refuses or records changes until it does.
- **Unchanged (every role):** shn-sdk v1.19.0's other changes are in code your gateway does not
  call with them set: the declared token claims (your gateway declares none with this pin alone),
  the route-bound assertion fields (`Method`, `Path`, which your gateway leaves unset, so its
  assertions sign as before), and the `Responder`'s reading of a DTR `$next-question` round.

## The validator image runs Tomcat 11.0.25 (v1.18.0)

- **Fixed:** the validator image (`deploy/validator`) and the evaluation HAPI image
  (`deploy/eval/hapi`) carry Tomcat 11.0.25 in place of the 11.0.22 the HAPI FHIR JPA server image
  `v9.0.0-1` bundles. 11.0.25 fixes the seven advisories `tomcat-embed-core` 11.0.22 carries:
  CVE-2026-55276, CVE-2026-65182, CVE-2026-65637, CVE-2026-65905 and CVE-2026-68525 (CRITICAL),
  CVE-2026-53404 (HIGH) and CVE-2026-55956 (MEDIUM). The build replaces the WAR's `tomcat-embed-core`,
  `tomcat-embed-el` and `tomcat-embed-websocket` with the unmodified 11.0.25 jars from Maven
  Central, each checked against its pinned checksum, each in its predecessor's place in the archive,
  so the order the server loads its jars in is unchanged, and names them in
  `WEB-INF/classpath.idx`. Every other member of the WAR is unchanged, and `/app/backport-provenance.json` records an
  identity of the replaced jars and one of the added jars.
- **Unchanged:** the validator's behavior and its answers. Only Tomcat's patch release changes,
  within the 11.0 line that Spring Boot 4.0.9 runs on.

## A payer's system is told which provider the network authenticated as the sender of each PAS request (v1.18.0)

- **Added (payer's gateway, on a provider's PAS request, at every conformance level, with no setting):** each call your gateway makes to your system within a provider's `$submit`, update, `$inquire` or Subscription to the PAS topic, the gateway's own read before an update, a delete or a `$status` included, and each read of your system of record within those legs (the member's lookup), carries `X-SHN-Requester: <provider participant id>; identifiers="<system>|<value> …"`: the provider the network authenticated as the request's sender, and the NPIs the network's registry attests for it (`http://hl7.org/fhir/sid/us-npi|<npi>`, space-separated; the `identifiers` part is left out when it attests none). It is the header a provider's system receives naming the payer on the CDex legs, in the same form. Your gateway sets it alone and never carries one from a caller. It changes no body: a system that ignores it receives what it received before, and nothing the network decides rests on it. Trust it on your gateway's own client alone: if your endpoint takes other clients, strip or ignore it from them. See `CONFIGURATION.md`, "Which provider sent it".
- **Added (payer's gateway, PAS `$submit`, update and `$inquire`):** a request whose provider organization is not one the network attests for the sender is carried as sent, at every level, and raises the observer event `pas.requester-differs` (evolving tier), which carries no identifier. `Claim.provider` is resolved within the Bundle by `fullUrl`, or, written `#<id>`, to the resource of that id contained in the resource that makes the reference: an Organization's NPIs are compared, or, for a PractitionerRole, its `organization`'s, never its own identifiers. A provider, or an Organization it reaches, that cannot be read raises the event; a request that states no organization NPI to compare raises none, nor does one whose provider is named by an identifier alone, which is not resolved (the sender is never matched by an identifier's text). The X12 sender code is not compared. It is never refused.
- **Changed (the PAS topic's subscribe leg):** each call names the provider in `X-SHN-Requester`. Before, the forward named the provider in no header. The filter is checked by your gateway, whatever your system does with the header.
- **Changed (payer's gateway on the PAS legs, provider's gateway on the CDex attachment request, the payer's read of its Task and its Subscription to the HRex Task topic, at every conformance level):** a sender the network cannot state reaches nothing of your system. A sender your gateway's registry does not hold when the leg opens is answered `500 the gateway cannot name the request's sender to its participant's system: the sender left its registry after the request reached it; nothing was sent`, your gateway's own fault. A sender it holds in a role the leg does not take as its sender's is refused `403 the request's sender is not registered in a role that sends this request; nothing was sent`, recorded `authority`; that is reached only where your gateway's registry and the network's Authorization Framework disagree about the sender. Before, on the CDex legs, each was carried with an `X-SHN-Requester` naming the payer with no identifiers; on the PAS legs, a Subscription create or update was refused on its filter, and every other request was carried with no header.

## A PAS Subscription's organization filter is named org-identifier or orgIdentifier (v1.18.0)

- **Changed:** a payer's gateway takes `orgIdentifier`, the name the PAS topic's `canFilterBy` and the IG's example Subscriptions use, as the same organization filter as `org-identifier`, the PAS specification's name, at every PAS line and at every conformance level. Its values are held to the rule `org-identifier`'s are: each an identifier the network attests for the provider that sends the Subscription. The filter is carried to the payer's system as the provider wrote it, its name included, and the payer's own answer, a refusal of a name its system does not read among them, reaches the provider as sent. Before, `orgIdentifier` was refused `403` on authority.
- **Changed:** a filter naming both `org-identifier` and `orgIdentifier` names the organization filter twice, and is refused `403` on authority, nothing reaching the payer's system.
- **Unchanged:** `identifier`, the name PAS 2.0.1's narrative gives the filter, stays refused `403` on authority: the subscribe leg settles no IG line, so nothing in the message tells the gateway a Subscription is 2.0.1's.

## The Hub's custodian refusals are recorded as the Hub's, on authority (v1.18.0)

- **Changed (requesting gateway's exchange record):** the Hub refuses `403`, with `X-SHN-Delivered: no`, a consent-gated leg whose token names a custodian other than its recipient (`authz token's custodian is not the recipient`), one where an involved patient's token names a custodian the leg's token does not name (`an involved patient's authz token names another custodian`), and a token naming a custodian on a leg that is not consent-gated (`authz token names a custodian on a leg that is not consent-gated`). The exchange record now names each as the Hub's refusal, on `authority`, with the Hub's reason. Before, it recorded the exchange as `other`. The answer to your system is unchanged: `502 hub refused the exchange: <the Hub's reason>`. Only a token the network mints can name a custodian, and the network mints none yet, so no exchange meets these refusals until it does.

## A direct bearer at the Da Vinci ingress names the URL it calls, and its jti is taken once (v1.18.0)

- **Changed:** a registered client's self-signed JWT presented directly as the bearer (the CDS Hooks client JWT form) is admitted only when one `aud` entry is the URL called: the configured ingress base plus the request's path. Before, any URL at or under the base was taken, so a JWT minted for one route was a credential at every other route its registration covers. An `aud` of the base alone, of another route, or of a path above or below the one called is now refused `401`, on every route that admits a direct bearer (a provider's CDS Hooks, DTR, PAS, eligibility, federated query, CDex and Subscription routes, and a payer's CDex Task routes), at every conformance level. A percent-escape of a character that needs none names the same URL (`/Claim/%24submit` is `/Claim/$submit`); `%2F` names another.
- **Changed:** the JWT's `jti` is single-use for its client: the gateway records it in the one-time-use record the token endpoint keeps for client assertions, for at least the JWT's whole life, and refuses the same `jti` again `401`, at the same route or another. A JWT refused `401` for any other reason spends nothing; one admitted and then refused `403` for its scope has spent its `jti`. A client mints one JWT per call, as the reference provider's CDS client does.
- **Changed:** when the one-time-use record cannot be read or written, a direct bearer is answered `503` `ingress one-time-use record unavailable`, uncacheable, never `401`. The retry carries a fresh JWT. An issued bearer is unaffected: it does not consult the record, and keeps the `503` `ingress key store unavailable` when the key store is down.
- **Added:** every `401` of a Da Vinci ingress route that takes a bearer (the CDS Hooks, DTR, PAS, eligibility, federated query, CDex and Subscription routes) carries the RFC 6750 challenge: `WWW-Authenticate: Bearer error="invalid_token"` when the caller presented a bearer, issued or direct, and `WWW-Authenticate: Bearer` when it presented none. The body is unchanged.

## The validator image runs HAPI FHIR 9.0 (v1.18.0)

- **Changed:** the validator image (`deploy/validator`) and the evaluation HAPI image
  (`deploy/eval/hapi`) build on the HAPI FHIR JPA server image `v9.0.0-1`
  (`hapiproject/hapi@sha256:08afec00897a5813b165ff2e8b03ca075986493518bd7a279b9f7c0b89de152f`): HAPI FHIR
  9.0.0, FHIR core 6.10.3, Spring Framework 7.0.10, Spring Boot 4.0.9 and Tomcat 11.0.22, in place of
  `v8.12.0-2` (HAPI FHIR 8.12.0, FHIR core 6.9.12, Spring Framework 6.2.19). The Spring Framework
  move clears its `spring-webmvc` advisories CVE-2026-47884 and CVE-2026-47890, which no open-source
  6.2 release fixes.
- **Unchanged:** the explicit-profile and regex-guard changes the image makes to two classes of the
  validator apply unchanged. Their rebuilt classes are byte-identical to those built from HAPI FHIR
  8.12.0 (`ValidatorWrapper.class` `51c76b59…`, the regex classes `f4c175e9…`), and
  the checks that pin what they change pass with the same results. The image's Java base, its user,
  its working directory and its environment, the MCP server off included, are unchanged.
- **Changed (what the validator reports):** a gateway that checks messages (`observe`, `structural`
  or `strict`) records the validator's issues, and HAPI FHIR 9.0 reports some of them differently.
  The verdicts the gateway reads from them do not change. What a participant may see change in
  the recorded issues:
  - a code from a code system the validator cannot check, such as X12 or CPT, comes as one
    `UNKNOWN_CODESYSTEM` issue, in place of `Terminology_PassThrough_TX_Message` with a
    `Terminology_TX_NoValid_1_CC` miss beside it under a required binding;
  - a profile no-match summary that quotes an inner message quotes the new one;
  - a US Core extensible-binding miss on a coding whose code system the validator cannot check is
    no longer reported (it was a warning);
  - a required code value outside its value set comes as `Terminology_TX_NoValid_16` alone,
    without the terminology service's `Unknown code` verdict beside it;
  - issue line and column positions;
  - the JSON parser's wording inside a `HAPI-0450` refusal of a body that does not parse (the same
    id and status).
- **Changed (notices):** the image's third-party notices list the libraries of the HAPI FHIR 9.0 WAR.
- **Upgrade note:** run the validator tag the gateway release's notes name, or a later one with a
  gateway release that names it. HAPI FHIR 9.0 reports a code system it cannot check under another
  message id, which a gateway that does not read that id as a terminology gap reads as
  `structural`.

## A validator on HAPI FHIR 9.0 reads a code system it cannot check as before (v1.18.0)

- **Fixed:** a validator on HAPI FHIR 9.0 reports a code it cannot check, because it does not
  hold the code system, under the message id `UNKNOWN_CODESYSTEM`, in the words HAPI FHIR 8 used
  (`CodeSystem is unknown and can't be validated: <system> for '<system>#<code>'`). HAPI FHIR 8
  passed the same verdict through as `Terminology_PassThrough_TX_Message`. The gateway now reads
  both the same way: a terminology gap (`unchecked`), recorded and never refused at any
  conformance level, as before. Licensed code systems that no IG package ships, such as X12 and
  CPT, are reported this way.
- **Unchanged:** the validator's own `UNKNOWN_CODESYSTEM` message ("A definition for CodeSystem …
  could not be found") reads as it did, and a code the validator checked and did not find, or a
  defect beside the gap, still refuses where it did. This is how the gateway reads a validator's
  answer; no network rule changes.
- **Upgrade note:** a gateway from an earlier release, checking against a validator on HAPI FHIR
  9.0, reads those codes as `structural`: at `structural` or `strict` it would refuse a conformant
  message that carries one. Pair a validator tag with the gateway release whose notes name it, or a
  later one.

## A DTR $next-question round and its answer are read under every name the DTR lines and SDC publish (v1.18.0)

- **Fixed (provider's DTR ingress and payer's `$next-question`):** an adaptive round is read under each name the published operation gives its input, whatever the round's line: `in` and `questionnaire-response-in` (DTR 2.1.0's Parameters profile and OperationDefinition) and `questionnaire-response` (SDC 3.0.0, which DTR 2.0.1 uses, and DTR 2.2.0), or as a bare `QuestionnaireResponse` as before. Before, a round under `in` or `questionnaire-response-in` was refused `400 parse next-question input failed` at every level, recorded as `authority`.
- **Fixed (payer's `$next-question` answer, and the rounds a provider's gateway drives itself):** the payer's answer is read as a bare `QuestionnaireResponse` or under `out` or `questionnaire-response-out` (DTR 2.1.0), `return` (SDC 3.0.0 and DTR 2.2.0) or `questionnaire-response` (the name the Da Vinci reference payer answers under). Before, only `questionnaire-response` was read. Any other answer was judged an answer the gateway could not read (`answer.shape`): recorded at `observe`, refused `502` at `structural` and `strict`, and never compared for its patient (`patient.answer`). The rounds a provider's gateway drives itself refused it `502` at every level. Whether a name fits the round's line is the validator's judgement, at the participant's level: a pair on different lines is carried as sent.
- **Changed:** a round or an answer that carries its `QuestionnaireResponse` in more than one of those parameters can be read two ways. It is refused at every level on message integrity, as a repeated member name is:
  - a round: `400 the round carries its QuestionnaireResponse in more than one parameter (in, questionnaire-response-in or questionnaire-response): it can be read two ways, so it is not read`, recorded as `integrity` (on the provider's ingress, with that reason). Before, the payer's gateway refused two `questionnaire-response` parameters `400 parse next-question input failed` as `authority`, and read a round under `in` beside `questionnaire-response` by the latter;
  - an answer: `502 next-question response carries its QuestionnaireResponse in more than one parameter (out, questionnaire-response-out, return or questionnaire-response): it can be read two ways, so it is not carried`, recorded as `integrity` with the payer's answer `malformed`, at the payer's gateway. A provider's gateway driving a round itself refuses it `502 next-question response is not a questionnaire-response: …` with that reason, as it does an answer with a repeated member name. Before, the first `questionnaire-response` parameter was read.
- **Changed:** the error a provider's gateway gives when it cannot read an answer to a round it drives itself names `no QuestionnaireResponse parameter`, `the answer's parameter is not a QuestionnaireResponse` or `the answer's QuestionnaireResponse carries no contained Questionnaire`, where before it named `questionnaire-response`.

## The validator and evaluation images compile their build stages with Temurin 21.0.13.1+2 (v1.18.0)

- **Changed:** the build-only stages run on `eclipse-temurin:21.0.13.1_2-jdk-jammy` at index
  `sha256:d8f38a1b0dd10ea48bfdd161614157d29ef6154ca86371446dcd54cadcda8faf`, pinned by digest, in
  place of `eclipse-temurin:21.0.11_10-jdk-jammy` at
  `sha256:dbfd085220ae632a0830166e443747d1ee89e9038d92e3b48c3e5e9d8292b9a7`. They are the
  validator image's backport compile and trust-store edit (`deploy/validator`), the evaluation
  HAPI image's (`deploy/eval/hapi`), and the trust-store edit that
  `deploy/validator/truststore/wrap-image.sh` applies to the evaluation kit's reference payer and
  requester images (`deploy/eval/brpayer`, `deploy/eval/brprovider`). The backport builder admits
  only the `21.0.13.1+2-LTS` compiler, at the platform children
  `sha256:7b175f5978be1490586b15feee7e1ae02bf683435ff0d5ecad2f0449938ea604` (linux/amd64) and
  `sha256:44a2a331382456047c7a13f948847fb434b6b00ac03f4dceb28362fa386855df` (linux/arm64).
- **Unchanged by the compiler move:** the classes the backport compiles, byte for byte on both
  platforms, for the same HAPI FHIR WAR. The WAR itself changes with the move to HAPI FHIR 9.0 (see
  that entry), and `deploy/validator/backport/provenance.json` records its hashes. The
  runtime bases and their Java runtimes do not change, and neither does what the validator checks.

## A PAS request a gateway cannot read whole is refused on its network primitive on both sides, and an entry after the Claim is the request's own shape (v1.18.0)

- **Changed (provider's PAS ingress and payer's PAS inbound):** a `Claim/$submit` Bundle that the gateway cannot read is refused at every level on the network primitive it refuses on, where before it recorded `other`. On the provider's ingress each refusal has its registered reason. The answer is unchanged unless noted.
  - A body that is not one JSON document, not a `Bundle`, or whose `entry` is not a list, is recorded as `authority`: no Claim, so no patient, can be read.
  - A body that repeats a member name, or names one in another case, is recorded as `integrity`.
  - A body past the relay's carrying limits is refused `400 PAS request is past the relay's carrying limits: it …`, saying which limit, and recorded as `limit`. Before, it answered `parse claim bundle failed`.
  - A Claim that names no patient is recorded as `authority`.
- **Changed (both sides):** an entry that cannot be read is read in document order. One before the first Claim (an entry that is not an object, a resource that is not an object, or one that cannot be decoded) leaves the request's patient unread, and is refused at every level (`authority`). One after the first Claim is the request's own shape (`request.shape`): carried as sent at `none`, recorded and carried at `observe`, and refused `400 parse bundle entry failed` at `structural` and `strict` (`conformance`). Before, each was refused at every level. What cannot be read is passed over, never a stop: every entry after it is still read.
- **Changed (provider's PAS ingress), what routes the request:** it is routed by its first Coverage's payor, so
  - a Bundle with no Coverage is refused `400 PAS bundle carries no Coverage` at every level (`routing`), the text unchanged;
  - an entry that cannot be read before the first Coverage that can, or in a bundle where no Coverage can be read, and could itself be a Coverage (its resource an object whose `resourceType` is `Coverage`, missing, or not a string), which may be that Coverage, is refused `400 PAS bundle's Coverage cannot be read: an entry that cannot be read may be the Coverage the request is routed by` at every level (`routing`), never told it carries no Coverage. One that cannot be a Coverage is read by its place, as any entry is;
  - a payor named by reference, in a request part of which cannot be read, is refused `422 the coverage's payor cannot be resolved: …` at every level (`routing`) exactly as on the DTR ingress: unless every entry read that answers it does so by its exact `fullUrl`, and no entry that cannot be read is a possible twin of that entry (an object whose `fullUrl` is the same, or is neither a string nor null). The system of record is not asked.
- **Changed (provider's PAS ingress), which leg the request takes:** the update leg is picked by the first Claim carrying `related[]`. An entry that cannot be read after the first Claim, and could itself be a Claim (its resource an object whose `resourceType` is `Claim`, missing, or not a string), may be that Claim: the request is refused `400 PAS bundle has an entry that cannot be read and may be a Claim: whether it amends a prior authorization cannot be read` at every level (`authority`). One that cannot be a Claim leaves the leg to the entries read, and is the request's own shape: a submit carrying one is routed as `pas-claim` below `structural`. The leg-pick read's own refusal is answered too: a first Claim whose `related[]` cannot be read is refused `400 parse update Claim entry failed` at every level (`authority`), where before it was carried as a submission whatever it amends. A Claim whose `fullUrl` is not text is read, as the subject read reads it: a `fullUrl` decides nothing about the leg.
- **Changed (payer's PAS update leg):** an entry that cannot be read before the operative update Claim (the first Claim carrying `related[]`) leaves the prior authorization the amendment binds unread, and is refused `400 parse update bundle entry failed` at every level (`authority`), also after a Claim the submit's read takes as the request's. One after it is the request's own shape. An entry the subject read cannot read is unread to every PAS read, routing included, so the Coverage a request is routed by is the first one the subject read reads. An unreadable Claim after the operative update Claim is the request's own shape too. The update's Provenance rule, which matches its target against the supplemental QuestionnaireResponse's or DiagnosticReport's exact `fullUrl`, concludes nothing when an entry that could be that supplemental data cannot be read (a `fullUrl` that is not text, among others): its target is unknown, not absent. An update whose QuestionnaireResponse holds a value of the wrong type now picks the update leg at every level.
- **Changed (both sides), a possible twin of the patient:** a Claim whose `patient` is a `urn:` reference names the one entry under that `fullUrl`. An entry whose `fullUrl` is neither a string nor null, of any type, may carry that `fullUrl` too, so the reference names no single Patient: the request is refused `400 cannot identify the patient: Claim.patient names a fullUrl that an entry whose fullUrl cannot be read may carry too` at every level (`authority`), nothing sent. Before, `pas-claim` and the provider's ingress bound the patient and carried the request, and `pas-claim-update` refused it as unreadable. The inquiry still refuses it as unreadable, before its patient is read. The involved-patient read takes such a patient as unknown, never as the request's own. The opt-in patient check compares such a URN on another resource as written: `patient.mixed`, recorded from observe, refused only at strict. The reads that decide a PAS request's leg, its patient and its route read an entry's members by their exact names, so a member named in another case (`FullUrl`) is no `fullUrl` to any of them.
- **Changed (both sides), the order of network rules:** where two refuse one request, the first met in reading order records. On the provider's ingress the leg pick's could-be-a-Claim rule (`authority`) comes first, then the request's base checks, then the subject read's: entry by entry, an entry that cannot be read before the first Claim (`authority`, whatever it could be); then a Claim that names no patient (`authority`); then an unread entry that could be the Coverage, then no Coverage (`routing`); then the patient's binding, an ambiguous or memberless patient among them (`authority`). After it come the leg-pick read's own refusal, then routing by the payor.
- **Changed (both sides), precedence:** a network rule this gateway decides before the request is sealed and sent decides before an opt-in check. The request's own shape and patient consistency (`patient.mixed`), and a member not held where known members are required, wait for the network rules to judge the request: authentication of the subject, routing (on the provider's ingress, the line the request is carried at included, where `REQUIRE_SHARED_LINE` requires a shared one), the leg's authority. A request one of the network rules decided before it is sealed and sent refuses is refused on that rule at every level; the first opt-in refusal held answers only a request none of those refuses, before anything is sent. On the provider's ingress, the recipient's key, the envelope's size and the Authorization Framework's decision on the leg are judged after them, as the request is sealed and sent, and the Hub decides once it is sent. The QR attestation check (`qr.attestation`, refused at `strict`) is not held: on the payer's side it is judged after the checks every inbound leg makes (the Hub's assertion, the envelope and the leg's token) and before the PAS request's own network rules (its read and the patient's binding), and on the provider's ingress, where nothing else is held, before the line the request is carried at. An entry the request's subject read cannot read, after the first Claim, is held first, before every other opt-in check: the request's shape is that entry, answered `400 parse bundle entry failed` at `structural` and `strict`, never a missing order or Coverage the entry may be, and at `strict` it answers before another patient named (`403 inconsistent patient`). The other opt-in checks are held in a fixed order after it; on the payer's update leg, an entry only the update's own read leaves unread (a QuestionnaireResponse or DiagnosticReport whose `fullUrl` is not text, after the operative update Claim) is held after them, as `400 parse update bundle entry failed`.
- **Changed (provider's DTR ingress), recorded only:** a request carrying no coverage, for which the system of record supplies no one payer, is now recorded as `routing` with its registered reason, where before it recorded `other`: a member the system names no patient for, no Coverage held, a system that cannot search for one, and Coverages that name more than one payer. A system that is unavailable, or answers unreadably or out of bounds, is its own failure, recorded as before. The answers are unchanged.

## The gateway builds on shn-sdk v1.18.0 (v1.18.0)

- **Changed:** the gateway pins shn-sdk v1.18.0.
- **Unchanged (every role):** nothing your gateway sends, answers, refuses or records changes with
  the pin:
  - Your gateway's capability declaration and its consent check now send through a copy of their
    client that follows no redirect. Your gateway already gives both a client that refuses every
    redirect (from shn-gateway v1.10.0), so a redirect fails as before, with the same error.
  - The capability declaration signs at the identity's clock, which your gateway leaves unset: it
    signs at the wall clock, as before.
  - shn-sdk v1.18.0's other changes (a holder's renewal, the redirect rule in the SDK's token
    request and prior-authorization sends, the `Responder`'s reading of a PAS `Claim.patient`, and
    the `shn` CLI) are in code your gateway does not call.

## A DTR request a gateway cannot read whole is refused on its network primitive on the provider's ingress and the payer's $next-question, and an operation the payer does not serve is routing (v1.18.0)

- **Changed (provider's DTR ingress):** a `$questionnaire-package` request from the EHR that the gateway cannot read is refused at every level on the network primitive it refuses on, where before it recorded `other`, each with its registered reason. The answer is unchanged unless noted.
  - A body that is not one JSON document, or not a `Parameters`, or whose top-level parameter list it cannot read, is recorded as `authority`.
  - A body that repeats a member name is recorded as `integrity`.
  - A body past the relay's carrying limits is refused `400 questionnaire-package request is past the relay's carrying limits: it …`, saying which limit, and recorded as `limit`. Before, it answered `parse questionnaire-package parameters failed`.
  - A coverage parameter that carries no resource, or whose resource is not a Coverage, is recorded as `routing`: the Coverage names the payer the request is addressed to. These are judged before any order or nested parameter. A coverage resource that is not an object now answers `questionnaire-package coverage parameter is not a Coverage`, where before it answered `parse questionnaire-package parameters failed`.
  - A request that names no patient: `422 cannot bind the request to a patient` is now recorded as `authority`, and `403 … names no patient` (already `authority`) now carries its reason.
- **Changed (provider's DTR ingress):** an order resource that is not an object is refused at every level, recorded as `authority`, only before the patient is bound, that is, when no coverage names it and no earlier order does. After that, it is the request's own shape (`request.shape`). So is a nested `part` that is not a list, or an element of one that is not an object: nested parameters never decide the patient. Such a request is carried as sent at `none`, recorded and carried at `observe`, and refused `400` at `structural` and `strict` (`conformance`). Before, each was refused at every level. What cannot be read is passed over, never a stop: every resource after it is still read, so the payer is looked up among all of them and the patient fence judges all of them. A payor Organization reference of any coverage (the EHR's or one the system of record supplies, whether or not the payor carries an identifier too; not a contained `#id` reference, nor a payor stating another type) in a request part of which could not be read is refused `422 the coverage's payor cannot be resolved: part of the request cannot be read, and the payor Organization may be in it` at every level (`routing`) when the request's readable resources do not resolve it, or when it is written relative (`Organization/id`), which an Organization of that id in the unread part would answer too, adding its identifiers to the payer's lookup. One resolved by its Bundle entry's exact `fullUrl` is routed as before, unless what could not be read holds a possible twin of that entry (an object whose `fullUrl` is the same, or is neither a string nor null): that is refused too. The entries of a carried Bundle that are read are never twins of the entry they are: only those it cannot read are. A resource that is not an object (a string or a list), and a carried Bundle whose entries cannot be read whole (an entry that is not an object or null, an entry whose resource is neither an object nor null, an entry whose `fullUrl` is neither a string nor null, or an `entry` that is not a list or is named in another case), count as unread for this rule alone. The patient fence still judges them as before, and they are never the request's own shape. The payor may be in such a part, so the system of record is not asked: it could address a payer the request contradicts. A routing rule decides before an opt-in check: every opt-in check is held behind the routing rules, so a request this rule, or any other routing rule, refuses is refused on `routing` at every level. That holds also where an opt-in check would refuse it: its unread part (`request.shape`), a patient id that is not a FHIR id (`request.shape`), an order naming no patient or another patient named, or the patient fence (`patient.mixed`), each at `structural` or `strict`, and a member the system of record does not hold where known members are required. Those checks refuse only a request none of the routing rules refuses, before anything is sent; the first one met, in the order the request is read, is the one answered. The rules on this gateway's own edits (the fill fence, signed content) are judged after them, and the recipient's key, the envelope's size and the leg's authorization as the request is sealed and sent, and what the Hub decides once it is sent. Under enrichment the patient's Patient record is now read and appended only once every routing rule has judged the request, so none is read for a request a routing rule refuses, and a failure to read it refuses at `strict` only a request the routing rules pass. The held refusal is answered before anything is sealed or sent; the gateway's checks of what it sends come after it. The record appended, and the request sent, are unchanged.
- **Changed (payer's `$next-question`):** input the payer's gateway cannot read is refused at every level, recorded as `authority`, or as `integrity` when it repeats a member name. Input past the relay's carrying limits is refused `400 next-question request is past the relay's carrying limits: it …` (`limit`). Before, all of these recorded `other`.
- **Changed (payer's DTR inbound):** a request frame that names no operation, or one the payer's DTR leg does not serve, is recorded as `routing`. The answer is unchanged.

## A DTR questionnaire-package request the payer's gateway cannot read whole is refused on its network primitive, and carried where only its own shape is unread (v1.18.0)

- **Changed:** a payer's gateway records each refusal of a `$questionnaire-package` request it cannot read on the network primitive it refuses on, where before it recorded `other`. A body that is not one JSON document, or not a `Parameters`, is recorded as `authority`, and one that repeats a member name as `integrity`. The answer to both is unchanged.
- **Changed:** a body past the relay's carrying limits is refused `400` at every level, saying which limit it passed (`questionnaire-package request nests deeper than 64 levels`, or `… holds more than 1,000,000 JSON tokens`), and recorded as `limit`. Before, it was answered `parse questionnaire-package parameters failed`.
- **Changed:** some shapes stop the gateway's read of the request: a parameter or `part` list that is not a list, an element of one that is not an object, a resource or coverage resource that is not an object, and a `Bundle` whose `entry` is not a list of objects. Before, each but the `Bundle` was refused at every level, recorded as `other` (the `Bundle` is fixed below). Now:
  - met before a coverage binds the request's patient, the request is refused at every level, recorded as `authority`, with the first problem in document order: a coverage past the stop could name another patient;
  - met after a coverage binds the patient, it is the request's own shape (`request.shape`): carried as sent at `none`, recorded and carried at `observe`, and refused `400` at `structural` and `strict`, recorded as `conformance`.
- **Fixed:** a `Bundle` whose `entry` is not a list, or holds an element that is not an object, was read as naming no one and carried unexamined, even at `strict`. It is now one of the shapes above.
- **Fixed:** a `coverage` parameter inside a nested `Parameters` was taken as the request's coverage, so it could choose the patient the request was bound to. Only a top-level `coverage` parameter is the request's now; a nested one's patient is another patient the request names (`patient.mixed`, refused at `strict`). The input profile's coverage cardinality and shape constrain the request's top-level parameters only, so a nested `coverage` parameter that is not a Coverage, or a Coverage with no beneficiary, is carried at every level and records nothing, where before it was the request's own shape, refused at `structural` and `strict`.
- **Changed:** a `Parameters` with no `parameter`, at the root or nested, is read as empty, since FHIR allows none. Nested, the request is carried. At the root, the request names no coverage and no patient, and is refused `400 questionnaire-package request has no coverage` (`authority`), where before it was `parse questionnaire-package parameters failed`.

## The validator and evaluation images run on a distroless Java base with Debian 13's C library and FreeType updates (v1.18.0)

- **Changed:** the validator image (`deploy/validator`) and the evaluation HAPI image
  (`deploy/eval/hapi`) run on `gcr.io/distroless/java21-debian13:nonroot` at index
  `sha256:128bd878463537eef7771b50fecf68faace9089f654a2d233f1c4f344e6817d9`, pinned by digest, in
  place of `sha256:e331c420616bf4771ac477c1c5b6cfc92de3d07a7d59bb15235bf2a7955ae881`. The new base
  carries Debian 13's security updates to the C library (`libc6` and `libc-bin` 2.41-12+deb13u5,
  from 2.41-12+deb13u4) and to FreeType (`libfreetype6` 2.13.3+dfsg-1+deb13u2, from
  2.13.3+dfsg-1+deb13u1).
- **Changed (linux/arm64 builds):** the base's Java runtime moves from Temurin 21.0.13+9 to
  Temurin 21.0.13.1+2, the build linux/amd64 already ran.
- **Unchanged:** the Java runtime on linux/amd64, Temurin 21.0.13.1+2, and the base's Java trust
  store on both platforms, the same file byte for byte, so after the build removes the eMudhra
  emSign roots both images trust the same roots as before. What the validator checks does not
  change.
- **Unchanged:** a validator or evaluation image built from a release before v1.18.0, or a
  validator tag published before it, keeps its own base: rebuild it from v1.18.0, or move to a
  validator tag published from it. The install bundle builds its validator from source, so
  rebuilding the bundle at v1.18.0 moves it to the new base.

## Your gateway signs a summary of each involved list it sends, for a network whose Hub reads one (v1.17.0)

- **Added (every role, on each leg that takes the involved list, at every conformance level):**
  when the network's discovery descriptor lists both `involved` and `involved-summary` in
  `hubAccepts`, your gateway sends, beside the involved list on each side it sends one (a
  request it sends, an answer it builds), its own signed summary of that list: how many patients
  it listed and, by reason, how many it left out, under the reasons the `InvolvedOmitted` count
  uses. The summary is signed with your holder signing key and bound to that side's own token.
  - The Hub records from it whether your gateway stated its list complete. A summary that leaves
    no one out is your gateway's own statement that its list is complete, recorded as yours; the
    network does not judge whether the list named every patient the message involves.
  - A side with no list states that it listed none, and either that it left no one out or why
    it left patients out: a request whose patients your gateway cannot read at all states one
    `request-unreadable`.
  - On an answer, whose list names your gateway's own binding of the member, the summary is sent
    only once that binding has run. A failed binding is stated under its reason
    (`system-of-record-unavailable`, `request-unreadable`, or `unknown-member`, which includes a
    member your system of record holds with no identifier), and its count is exactly the number
    of members the request named whose binding could not be read: observed from the request, one
    for each binding attempted, naming no one, and never an estimate of what your system of
    record holds. A failed binding is counted in the summary only, not in `InvolvedOmitted`, the
    access line's `involvedOmitted` or the exchange record, which count the list's own omissions
    as before.
  - No summary is sent when your gateway refused the leg before its binding ran, when the member
    the request names names no one, when it refused the leg after binding but before the bound
    patient entered the list, or when it refused a coverage-eligibility batch at the binding of a
    member other than its last, so that the members after it were never bound (whatever that
    member's own binding said). The Hub then records that it does not know whether the list was
    complete. A batch refused at its last member's binding states that member's course beside
    the earlier members' bindings: a failed binding under its reason, or, for a member not held
    under `REQUIRE_KNOWN_MEMBERS=true`, the list as complete.
  - The Hub never forwards the summary: the recipient never sees it.
  - Your gateway reads `hubAccepts` once, at start, and logs one line saying whether it sends
    summaries. Restart it after the network starts listing `involved-summary`.
- **Added (evolving):** the exchange record's `InvolvedSummaryNotSent` and the access line's
  `involvedSummaryNotSent` say why a summary due on the call was not sent, one value of the
  closed set `engine.InvolvedSummaryNotSentReasons`: `involved-summary-over-limit`,
  `involved-summary-unsigned`, or `involved-summary-binding-unsettled` (an answer whose binding
  had not settled, as above). On a call that sends more than one leg it is the first such leg's.
  Absent when every summary due was sent, and on a network that does not list both fields. Not a
  metric dimension.
- **Unchanged:** nothing is refused for a summary. One your gateway cannot make, or one whose
  removal alone brings the envelope within its size limit, is not sent, and the leg is carried as
  before; your gateway logs it and raises the observer event `involved.summary-not-sent`, whose
  Detail is `involved-summary-unsigned` or `involved-summary-over-limit`. An envelope over its
  limit without the summary is refused as too large, as before. To
  a network that does not list `involved-summary`, or does not list `involved`, your gateway sends
  no summary, and its envelopes are unchanged, byte for byte. The involved list itself, and the
  rest of what your gateway records, are as before.

## A subscribe leg delivers any answer shape that names no patient, whatever the interaction, and carries the subscriber's return preference (v1.17.0)

- **Changed (the notifier's gateway on `cdex-task-subscribe` and `pas-subscription-subscribe`, at
  every conformance level):** a `2xx` answer from your system passes the answer check when it
  holds nothing but shapes that name no patient, whatever the interaction it answers:
  - a Subscription, an OperationOutcome, no body, or a searchset Bundle of Subscriptions and
    OperationOutcomes, on any interaction;
  - a `$status` Bundle naming the Subscription, on an interaction that names one by id: on an
    update, a delete or an instance `$status` it is delivered; on a read or a vread, carrying no
    Subscription, it is the network's `404` (the ownership test below); on a create, a search or
    a page it is refused `502` as before.

  Before, each interaction passed only its own shape, so a delete answered with the deleted
  Subscription, or a read with an OperationOutcome, was refused `502` on authority.
- **Unchanged:** every containment refusal. A Subscription, an OperationOutcome or a Bundle
  holding a resource outside an entry's own, and anything that is not FHIR JSON, is still
  refused `502` on authority on every interaction.
- **Ownership still decides each Subscription an answer carries,** and is now the network's
  `404` where it was the answer check's `502`:
  - a read's or a vread's answer carries exactly one Subscription, the subscriber's, or it is the
    network's `404` (an OperationOutcome, no body or a `$status` Bundle included);
  - a create's or an update's carries at most one, the subscriber's, as before;
  - **new:** a delete's or a `$status`'s carries only the subscriber's, or it is the network's
    `404`;
  - a search's or a page's carries only the subscriber's, or `403`, as before.
- **Added (both gateways, every conformance level):** the subscriber's return preference.
  - The subscriber's gateway frames the first `return` preference in its system's `Prefer`
    (`return=minimal`, `return=representation`, `return=OperationOutcome`, or any other value)
    exactly as sent, in the request frame's `Prefer` header (shn-sdk v1.17.0), on any
    interaction. No other preference (`handling`, `respond-async`, `wait`) is carried. A return
    preference a frame cannot carry as sent (bytes that are not UTF-8) is refused `400`,
    `integrity`, with nothing sent.
  - The notifier's gateway sends it to your system as the HTTP `Prefer` of the interaction's own
    request, never of its own read before an update, a delete or a `$status`. A framed `Prefer`
    that is not exactly one return preference is refused `400`, `integrity`, with nothing sent,
    and so is one on any other leg.
  - Against a notifier's gateway before shn-gateway v1.17.0, the preference is dropped and your system
    answers by its own default, as before.

## Your gateway checks a large record it carries in one pass (v1.17.0)

- **Changed (provider, every conformance level):** when your gateway carries a record read from
  your system into a request it builds (a PAS submission or amendment, a provider-data request's
  evidence, a module 1 claim's dispatched supplier), it checks that no object in the record names
  a member twice, whatever its case, in one pass over the record's bytes. On a record near the
  gateway's carrying limits (16 MiB, 1,000,000 JSON tokens) the check allocated about 18 times
  the record's size in short-lived memory over its run (about 296 MB for a 16 MiB record) and
  took a few tenths of a second of CPU. On the same records it now allocates under 5 KiB and
  takes about a fifth to a seventh of the CPU (about half on a record that is one large string).
  Only an object with very many members still grows one set to hold their names.
- **Unchanged:** which records are refused, and how. A record that names a member twice, or in
  another case under Unicode case folding, is refused exactly as before, with the same status,
  reason, refusal rule and stage.

## Registered edit E-06 also re-keys the records a QuestionnaireResponse's contexts name (v1.17.0)

- **Changed (provider, module 1, `ORIGINATION_PROFILE=provider-data`, every conformance level):**
  - Registered edit E-06 (`evidence-subject-rekey`) is now registered per record type, at the
    element each type names its patient by. That is `subject` on a Condition, Observation,
    ClinicalImpression, Goal, DiagnosticReport, ServiceRequest, DeviceRequest,
    MedicationRequest or Encounter, and `patient` on a NutritionOrder. A type outside the
    registry is never re-keyed.
  - The ServiceRequest, DeviceRequest, MedicationRequest, NutritionOrder and Encounter places
    are new. When your system holds the member's Patient under its own id, a record your
    QuestionnaireResponse names in a `qr-context` is re-pointed to `Patient/<member id>` at
    that element before your gateway carries it, and the request names E-06 in
    `relayEdits`.
  - One a signature covers there is refused `502 signed content cannot be edited (E-06,
    <carrier>)`, the fidelity of SHN's own edit, before the payer.
- **Unchanged:** E-06's re-key of the clinical evidence and of a claim update's supplemental
  report.

## A provider's gateway carries the records its QuestionnaireResponse's contexts name, or refuses the request (v1.17.0)

- **Changed (provider, module 1, `ORIGINATION_PROFILE=provider-data`, every conformance level):**
  - A PAS submission or update the gateway builds now carries each record your
    QuestionnaireResponse names in a DTR `qr-context` beside the exchange's own order and
    Coverage, as your system of record holds it. Under PAS spec-13, a record the Claim's
    supporting information references is an entry of the request.
  - The record is a ServiceRequest, DeviceRequest, MedicationRequest, NutritionOrder or
    Encounter. It is read once from your system, at that `qr-context` occurrence only.
  - It must name exactly the request's patient: in `subject`, or for a NutritionOrder in
    `patient`.
  - The records its `requester` leads to (a NutritionOrder's `orderer`) ride with it, by the
    rule your order's requester does. An Encounter's participants, service provider and
    location do not, so an Encounter naming one is refused.
  - Nothing is minted, and your QuestionnaireResponse is carried as written.
  - Earlier releases carried such a context unread. On provider-data, a ServiceRequest or
    DeviceRequest was sent naming a record the request did not carry, which a payer holding
    the request to spec-13 refuses, and any other type was refused `502 PAS evidence linkage
    failed`, under no named rule. On demo, every literal context was sent unread.
- **Added (provider, module 1, every conformance level): new refusals.** Each is refused
  before the payer, `502`, the fidelity of the gateway's own build (refusal rule `fidelity`,
  stage `build`), with no `Retry-After` and nothing sent on the PAS leg:
  - `a record the request references cannot be filled: <type>/<id> is not held by the
    system of record`, for a context your system definitely does not hold;
  - `a record read from the system of record cannot be carried as read: <type>/<id>
    references <reference>, which a prior-authorization request this gateway builds cannot
    carry`:
    - for a context record that references something no context carries (another
      Coverage, a performer, a medication);
    - for a `qr-context` of a type outside those above, or in another shape (an absolute
      address, a `urn`) naming a record the request does not carry, naming the
      QuestionnaireResponse;
  - `a record read from the system of record cannot be carried as read: Appointment/<id> is
    an Appointment, which a prior-authorization request this gateway builds cannot carry
    yet: an Appointment names its patient as one of its participants`;
  - `a record read from the system of record cannot be carried as read: <type>/<id>: <the
    requester rule's reason>`, for a context whose requester's records cannot be carried;
  - `a record read from the system of record cannot be carried as read: <type>/<id> names no
    patient.reference`, for a NutritionOrder naming no patient. A context about another
    patient, naming no subject, whose bytes cannot be carried as read, or past the carrying
    limits is refused as the clinical evidence is;
  - on `ORIGINATION_PROFILE=demo`, which reads no orders from a system of record: `a record
    read from the system of record cannot be carried as read: <type>/<id> cannot be filled:
    this gateway's demo profile reads no orders from a system of record`.
- **Changed (provider, module 1): `422` to `502` for a ServiceRequest or DeviceRequest context
  your system does not hold.**
  - Earlier releases sent the request, and a payer holding it to spec-13 answered `422` for
    the reference it could not resolve, which your gateway relayed.
  - It is now refused `502` before the payer. It says what a record the request itself names
    says when your system does not hold it, but that one stays `422`. The context's
    reference came from your QuestionnaireResponse, what the gateway read from your system,
    not from the caller's request.
- **Unchanged:** a logical context, named by `identifier` alone, names no record and is
  carried as before, and so is a context naming a resource the QuestionnaireResponse
  contains. A context naming the exchange's own order or Coverage is linked as before.

## The gateway builds on shn-sdk v1.17.0 (v1.17.0)

- **Changed:** the gateway pins shn-sdk v1.17.0.
- **Changed (every role, every leg, at every conformance level):** from shn-gateway v1.17.0, a
  message frame that names `Prefer` twice, in any case, with different values is refused as a
  frame that cannot be read, on message integrity, as a frame naming any other header twice that
  way is: an inbound request is answered `400 request frame decode failed`, and an answer is
  refused as one that cannot be read. No SDK or gateway encoder writes such a frame; before, the
  decoder left `Prefer` out unread.
- **Unchanged (every role):** nothing else your gateway sends, answers, refuses or records changes
  with the pin:
  - A frame's single `Prefer` is now read. What your gateway does with it is the subscribe legs'
    own change: it carries a subscriber's return preference on a subscribe leg, and refuses a
    `Prefer` on any other leg.
  - The envelopes your gateway sends are byte for byte as before: it sets no involved-list
    summary.
  - shn-sdk v1.17.0's other changes (its participant reference grammar in the eligibility,
    prior-authorization and CDS Hooks readers, the involved-list summary, the `Responder`'s
    refusals) are in readers and builders your gateway does not call, or, where it reads a CDex
    data request's Task, give the same answer for every reference your gateway has already
    rewritten.

## A PAS request's Claim.patient that names a Patient it carries is identified as that Patient's member (v1.17.0)

- **Fixed (every role, PAS submission `pas-claim` and update `pas-claim-update`):** a request
  whose `Claim.patient` is a `#<id>` naming the one Patient the Claim contains, or a `urn:` naming
  the one Patient entry with that `fullUrl`, is identified as that Patient's member, as
  `Patient/<id>` is, on the requester's gateway and the payer's, at every conformance level. A
  contained Patient's member is its member identifier; an entry's member is its id, else its
  member identifier. The request's other subjects that name the same Patient so name the same
  member, so such a request is carried at `strict` too, and its involved list names that member as
  the request's patient. `STABILITY.md` ("A PAS request's Claim.patient is read by FHIR's
  reference grammar") states the reading.
- **Changed (PAS submission, update and inquiry):** a `Claim.patient` naming, by `#<id>` or
  `urn:`, a Patient that holds no member key (a contained Patient with no member identifier or two
  different ones, or an entry with neither an id nor a member identifier) is refused `400 cannot
  identify the patient: the request names its patient by a reference to a Patient it carries that
  holds no member identifier; name the patient by Patient/<id>, or give that Patient one member
  identifier`, recorded as `authority`, at every conformance level.

## Your gateway's audit outbox refuses a record that carries `involved` (v1.17.0)

- **Changed (every role):** the content guard in front of your gateway's audit outbox refuses a
  record that carries `involved`, beside the other members outside the two record classes a
  gateway writes. `involved` is a version 3 member that only the Hub writes; your gateway writes
  version 2 records only. The guard applies both when a record is stored and when a queued
  record is read back to send: a refused record is counted invalid and never sent.
- **Unchanged (every role):** no record your gateway writes carries `involved`, so every record
  it stored and sent before is stored and sent as before.

## A CDex attachment submission is identified as the attachment request it answers (v1.17.0)

- **Changed (every role; CDex `cdex-attachment-request`, on the payer's gateway and the
  provider's):** the attachment request's patient is identified from the Patient its `Task.for`
  names among the resources the Task contains: for a member your system of record does not hold,
  from that Patient's birth date and family name, else from the member number alone, never from
  another Patient the Task carries. A Task whose `Task.for` names no Patient it contains is
  identified as before. A Task whose subject Patient has neither fact, and that carries another
  Patient for the member with both and another person under the member's number (a coverage's
  subscriber, policyholder or payor), is refused `422 cannot identify the patient: the request's
  own Patient for its member has no birth date and name, …`, recorded as `authority`, at every
  conformance level. Earlier releases identified the CDex IG's own example by the member number
  alone, and refused it `422 cannot identify the patient: the request carries no Patient for its
  member …` beside a Coverage whose subscriber is another person under the member's number; it
  is now identified from its subject Patient. `docs/PARTICIPANT_PROTOCOL.md` (2026-11-23) lists
  each request probed to answer differently.
- **Changed (every role; CDex `cdex-attachment-submit`):** your gateway records each attachment
  request it carries (its tracking identifier, the other participant, the member and the
  patient it identified; nothing of its content), and a `$submit-attachment` for a member your
  system of record does not hold, between the same two participants, naming that tracking
  identifier as its `TrackingId` and that member as its `MemberId`, is identified as that request
  was, before anything it carries is read for its binding. Any other such submission is identified from its
  `MemberId` and the Patients it carries at its top level, never from its attachment content.
  Earlier releases read a Patient in the attachment content, so a submission could be identified
  differently from the request it answered. Three answers change: a submission carrying, at its top level, another
  person under the member's number and no Patient of the member's own with a birth date and
  family name is refused `400 cannot identify the patient: the request carries no Patient for its
  member …` (`authority`, every level), where earlier releases took such a Patient from its
  attachment content; one whose attachment content alone holds such a person is carried, where
  earlier releases refused it; and one that answers a request your gateway carried is identified
  as that request was even where earlier releases refused it for what it carried. Pairing itself
  never refuses a submission.
- **Added (observer event):** `cdex.request-unpaired`, raised for a submission that pairs with
  no attachment request your gateway carried, with the reason in `detail` (`no-tracking-id`,
  `no-record`, `counterparty-differs`, `member-differs`, `member-conflict` or `store-error`). A
  submission that answers a pended prior authorization rather than an attachment request raises
  it (`no-record`). It carries no identifier.
- **Added (metrics):** `StoreError` (`shn.gateway.store.errors`) counts `cdex-request`: a record
  of an attachment request that could not be written or read. The request is carried and the
  submission identified as one with no record; neither is refused.
- **Added (store):** with `SHN_STORE_DATABASE_URL` set, the records are kept in the new table
  `gw_cdex_request`, created at start like the other gateway tables, and removed six months
  after their last change by the same bounded background sweep as the pend ledger's. Without it
  they are kept in memory, and a restart clears them: a submission answering a request carried
  before the restart is identified as one with no record.
- **Upgrade and rollback:** nothing to run. A gateway rolled back to an earlier release does not
  read `gw_cdex_request` and identifies each submission from its own content, as that release
  did; the table can stay, or be dropped, losing only the records. Rolled forward again, a
  submission answering a request carried in between pairs with no record.
- **Added (Go API):** in `engine`, `CDexRequestStore` (implemented by the in-memory store and
  `pgstore.PgStore`), `CDexRequestKey`, `CDexRequestRecord`, `CDexRequestLookup` and its values,
  `CDexRequestsOf`, `MemCDexRequests`, `NewMemCDexRequests`, `ValidCDexRequestKey`,
  `ErrCDexRequestKey`, `MaxCDexTrackingBytes`, `CDexRequestRetention`,
  `CDexRequestUnpairedEvent`, the `CDexUnpaired…` reasons and `CDexUnpairedReasons`; in
  `pa/cdextask`, `Task.Tracking`, `CDexTempCodes` and `IdentifierTrackingID`.
- **Erratum (from v1.18.0):** where this section says a Task whose subject Patient has neither
  fact, it means one whose subject Patient does not have both: a subject Patient that lacks its
  birth date, its family name or both is not identified by them, and a Task whose subject Patient
  so lacks either, and that carries another Patient for the member with both and another person
  under the member's number, is refused as this section says.

## A member the system of record does not hold is identified from the request's own subject Patient (v1.17.0)

- **Changed (every role, and on the federated query `federated-query` the requester's; CRD `crd-order-select` and
  `crd-order-dispatch`, DTR `dtr-questionnaire-fetch`, coverage eligibility `coverage-eligibility`,
  PAS `pas-claim`, `pas-claim-update` and `pas-claim-inquire`):** a member your system of record
  does not hold is identified from the Patient the leg's subject reference resolves to inside the
  request, its birth date and family name. Another Patient the request carries for the member no
  longer changes the identifier. A subject Patient without a birth date and family name is
  identified by the member number alone. A request whose subject reference resolves to no Patient
  it carries is identified as before. A member your system of record holds is unchanged. The
  CDex attachment request and submission have their own entry. The involved list is unchanged, except that in a
  coverage-eligibility batch another request whose subject Patient has neither fact, beside another
  Patient for its member with both, is counted `unknown-member`, never named under an identifier
  derived from its member number alone; earlier releases named it under that other Patient's
  identity. `docs/PARTICIPANT_PROTOCOL.md`
  (2026-11-23) lists each request probed to answer differently: among them, earlier releases
  identified a request whose Patients for the member disagreed by the member number alone, and a
  subject Patient without demographics from another Patient the request carried for the member
  (CRD, DTR, PAS, the PAS inquiry, coverage eligibility, and the federated query on the requester's
  gateway). An earlier leg recorded before the upgrade, for a request whose identifier
  changes so, is not matched by a later leg sent after it.
- **Changed (PAS submission and CRD order-select, every conformance level):** a request whose
  subject Patient has a birth date and family name is identified from it even where it also
  carries another person under the member's number (a coverage's subscriber), contained under the
  member's own id or beside a same-id Patient in another resource. Earlier releases refused such
  requests `400 cannot identify the patient: the request carries no Patient for its member …`; a
  subject Patient without those facts is refused as before. At `strict`, the leg's own
  patient-consistency check refuses some of these requests first, as the protocol's entry lists.
- **Changed (every leg above with a subject Patient, every conformance level):** a request whose subject Patient has no
  birth date and family name, and that carries another Patient for the member with both and
  another person under the member's number (a coverage's subscriber, policyholder or payor), is
  refused `400 cannot identify the patient: the request's own Patient for its member has no birth
  date and name, and its member number is shared with another person it carries (a coverage's
  subscriber, policyholder or payor)`, recorded as `authority`. Earlier releases identified a PAS
  submission, a PAS inquiry, a coverage-eligibility request or a CRD order-select so formed from
  that other Patient. At `strict`, where the leg's
  own patient-consistency check refuses such a request first, it is refused as before, except on
  the requester's CRD gateway, which refuses it with this text where earlier releases answered
  `403 inconsistent patient reference in ingress payload`.
- **Erratum (from v1.18.0):** where this section says a subject Patient that has neither fact,
  or that has no birth date and family name, it means one that does not have both: a subject
  Patient that lacks its birth date, its family name or both is not identified by them. Each
  refusal and count this section describes for such a Patient applies when it lacks either.

## Every leg's patient reference is read by FHIR's reference forms (v1.17.0)

- **Fixed (every role, coverage eligibility `coverage-eligibility`, the federated query
  `federated-query`, the CRD order legs `crd-order-select` and `crd-order-dispatch`, the DTR
  questionnaire package and next question `dtr-questionnaire-fetch`, and the patient-authored DTR
  item `patient-dtr`):** the request's patient is read by the forms a PAS request's
  `Claim.patient` is read by. A patient reference that names no Patient by them, such as
  `urn:Patient/<id>`, `Group/<id>`, `Patient/<id>/x` or a bare id, names no one: it is refused on
  `authority` at every conformance level, before your system is asked, with the leg's text for a
  reference that names no one. Earlier releases read the member from the text after `Patient/`.
  `STABILITY.md` ("Every leg's patient reference is read by FHIR's reference grammar") states the
  forms and each leg's text.
- **Changed (CRD order legs):** a `context.patientId` other than an id or the one relative
  `Patient/<id>`, holding a `/`, names no one. The consistency check reads a versioned reference to
  the request's patient, an absolute one on the EHR's own server (`fhirServer`), and a `#<id>`
  naming the order's one contained Patient for the member, as the request's patient; earlier
  releases refused some of them at `strict`. An absolute reference on another server still names
  another patient.
- **Changed (the federated query, at the facility's gateway):** a `Task.for` that names no
  Patient is refused `400 cannot identify the patient: …`, as the provider's gateway refuses it.
  Earlier releases answered `403 query rejected: …`.
- **Changed (the federated query and coverage eligibility in a Bundle):** an absolute reference
  naming its Patient by an id that is not a FHIR id binds that id. Earlier releases refused it.
- **Changed (each of these legs, at `structural` and `strict`):** a patient reference naming its
  Patient by an id that is not a FHIR id is refused `400` as the request's own shape
  (`request.shape`). At `none` it binds that id as written, and `observe` records the finding.
- **Changed (DTR questionnaire package):** its involved list records a reference that carries a
  `Patient` segment but names no Patient (`request-unreadable`), as every other leg's does.

## Your gateway refuses a leg whose recipient's registered encryption key is not usable, on authentication, before anything is sent (v1.17.0)

- **Changed (every role, every leg, at every conformance level, `none` and `observe` included):**
  a request to a recipient whose registered encryption key is not usable is refused before
  anything is sent (authentication); the record's reason names the cause.
  - No token is asked for and nothing reaches the Hub. Your system is answered `502`
    `{"error":"the recipient's registered encryption key is not usable","rule":"authentication"}`
    (on a FHIR operation route, the route's OperationOutcome, whose `diagnostics` is that error).
    The exchange record names `refusal.rule` `authentication`, refused by your gateway, and its
    `refusal.reason` names the cause; so does your gateway's log.
  - shn-gateway v1.12.0 through v1.16.0 refused such a request unnamed, `502` `seal failed`,
    recorded as `other`, with nothing sent. Releases before v1.12.0 sent it to the recipient.
- **Changed (every role that answers a leg, at every conformance level):** an answer to a
  requester whose registered encryption key is not usable is refused the same way, before its
  token is asked for: your gateway answers the Hub `502` with the same body and rule, records its
  refusal on `authentication`, and its log names the cause.
  - Once your system has answered, the refusal is attested delivered (`X-SHN-Delivered: yes`),
    as every refusal to send your system's answer is. The Hub relays the rule: the requester's
    gateway tells its caller `502 the recipient received this request and answered, but its
    gateway refused to send the answer; …` and records the refusal on `authentication`, by your
    gateway.
  - An answer refused before your system answered (one your gateway builds itself) carries no
    attestation, so the Hub relays no rule and marks it delivered `unknown`: the requester's
    gateway tells its caller `502 the recipient may have received this request (forward to
    recipient failed: the recipient answered 502): check its outcome before resending` and
    records an upstream error, with no rule.
  - shn-gateway v1.12.0 through v1.16.0 answered the Hub `500` `seal failed`. Releases before
    v1.12.0 sent the answer.
- **Changed (every role, at start):** your gateway logs one line comparing your bundle's
  `manifest.json` `encPub` with the key `enc.key` derives, which is the key it opens with:
  `gateway: encryption key ok: …` when they agree, else a `gateway: WARNING: encryption key
  <verdict>: …` line, the verdict being `manifest-missing`, `manifest-malformed`,
  `manifest-low-order` or `manifest-differs-from-private-key`. It names each key by its
  fingerprint, never by the key itself.
- **Unchanged:** from shn-gateway v1.9.0, the network's deploy, the registrar refuses such a key
  at registration and rotation, so only a registration made before then can hold one; its
  operator replaces it by rotating its encryption key. Any other failure to seal is answered as
  before.

## Your gateway checks every binding of each token it verifies, and an answer's sender before its token (v1.17.0)

- **Changed (every role, every leg, at every conformance level):** your gateway verifies every
  token through shn-sdk's `VerifyBoundWant`, which states each binding it checks: the frame, the
  operation, the correlation, the holder, the payload hash and the patient. A binding that comes
  out empty is refused, never read as "not checked". What this changes for the messages your
  gateway receives:
  - A request whose envelope states no sender (empty, or only blanks) is answered `403` `authz
    verification failed`, recorded as `authority`, before the requester is looked up. Earlier
    releases answered it `503` with `Retry-After` and the `X-SHN-Not-Acted: requester-unknown`
    marker, as if the requester were not yet known.
  - A request whose envelope states a correlation id of only blanks is answered the same way,
    `403` `authz verification failed`, recorded as `authority`. Earlier releases answered it. (An
    empty correlation id is refused `400` `missing correlation id`, as before.)
  - An answer whose envelope names another sender than the holder your gateway's request was
    routed to is refused `response sender mismatch`, whoever holds its token: your gateway checks
    the answer's sender first, and then binds its token to the holder the request was routed to.
    Earlier releases refused such an answer `response leg authorization failed` when its token
    was not held by the sender it named. An answer from the holder the request was routed to
    whose token another holder holds is refused `response leg authorization failed`, as before.
    Either way your system sees `502 the recipient may have received this request (<reason>):
    check its outcome before resending`, as before.
- **Unchanged:** from the network's deploy that carries it, the Hub refuses each of these before
  it delivers them, so an exchange through the network meets none of them. Every request and
  answer that each side's gateway builds states each binding, and is verified as before.

## A PAS request's Claim.patient is read by FHIR's reference forms (v1.17.0)

- **Fixed (every role, PAS submission `pas-claim`, update `pas-claim-update` and inquiry
  `pas-claim-inquire`):** a request whose `Claim.patient` does not identify a patient is refused
  `400 cannot identify the patient: the request names its patient by a reference that names no
  one`, recorded as `authority`, at every conformance level. `Claim.patient` identifies a patient
  in FHIR's reference forms: `Patient/<id>`; an `http` or `https` URL under any base whose path
  ends in `Patient/<id>`, either with an optional `/_history/<version>`; a `#<id>` naming the one
  Patient the Claim contains; or a `urn:` naming the one Patient entry with that `fullUrl`.
  `STABILITY.md` ("A PAS request's Claim.patient is read by FHIR's reference grammar") states the
  forms.
- **Changed (PAS inquiry):** a `Claim.patient` that is the `urn:uuid:` (or other `urn:`) `fullUrl`
  of the one Patient entry binds that Patient's member, its id or else its member identifier, and
  a `#<id>` naming the one Patient the Claim contains binds that Patient's member identifier.
  Earlier releases refused both `400 PAS inquiry Bundle missing Claim.patient`.
- **Changed (PAS submission, update and inquiry, at `strict`):** a `Claim.patient` that does not
  identify a patient is refused `400 cannot identify the patient: …` at `strict` too, before the
  request's consistency is checked. Earlier releases answered `403 inconsistent patient in PAS
  bundle` or `403 inconsistent patient in PAS inquiry` first at `strict` when the request also
  named its patient elsewhere.
- **Changed (PAS submission, update and inquiry, at `structural` and `strict`):** a
  `Claim.patient` that names one Patient by an id that is not a FHIR id (such as one with an
  underscore or a space, or more than 64 characters), or by a version that is not one, is refused as the request's own shape
  (`request.shape`): `400 PAS bundle Claim.patient names its Patient by an id that is not a FHIR
  id`, or on the inquiry `400 PAS inquiry Claim.patient names its Patient by an id that is not a
  FHIR id`. At `none` and `observe` it binds that id as written, as before, and `observe` records
  the finding.
- **Changed (the PAS consistency checks, and the involved list of the PAS submission, update and
  inquiry and of the CRD order legs `crd-order-select` and `crd-order-dispatch`):** every other
  patient reference is read by the same `Patient/<id>` and URL forms. One that carries a
  `Patient` segment but names no Patient by them, and resolves to no Patient the request
  carries, leaves its patient unknown: the involved list names the members the request does
  name and records the omission once (`request-unreadable`). The PAS patient-mixed check
  compares it as written, so it names another patient than the request's. On the involved list
  and in that check of the request's other references, a `#<id>` and a well-formed reference to
  another type, whatever its base or id spells, are neither: each is read as the resource it
  names.

## The gateway builds on shn-sdk v1.16.0 (v1.17.0)

- **Changed:** the gateway pins shn-sdk v1.16.0.
- **Unchanged (every role):** nothing your gateway sends, answers, refuses or records changes with
  the pin:
  - Before your gateway records a prior-authorization continuation, it has already resolved the
    member through its system of record. That resolution refuses a member id that names no one,
    so shn-sdk v1.16.0's own refusal of one, when it reads the continuation's facts, is never
    reached.
  - The audit records your gateway writes are version 2, and they are encoded and signed exactly
    as before: shn-sdk v1.16.0 adds the version 3 `involved` member, which a version 2 record
    leaves out.
  - Your gateway verifies each token as before. shn-sdk v1.16.0 adds new verifier forms, but the
    form your gateway calls is unchanged.

## The evaluation smokes run from the published module (v1.17.0)

- **Fixed (evaluation bundle, `deploy/eval/smoke.sh` and `deploy/eval/payer/smoke.sh`):** both
  smokes find every file they use from their own directory, so they run from this module, started
  from its root or from any other directory, one whose path holds a space included. Until now
  each started from paths of SHN's source tree, outside the module's own layout, so neither ran
  from a release. Each uses the `shn` CLI on your `PATH`, as before.
- **Changed (evaluation bundle):** the evaluation README says how to run each smoke, and the payer
  README how to run the payer self-test: the variables each needs (`SHN_KIT_EVAL_LIVE=1`, a
  `--role provider` registration bundle, and for the self-test your payer's holder id), and that
  your payer must be running and publicly reachable.
- **Erratum (from v1.18.0):** v1.17.0 also moves the validator images and the evaluation
  bundle's HAPI image (`deploy/validator/Dockerfile`, `deploy/eval/hapi/Dockerfile`) to the
  distroless Java 21 index
  `gcr.io/distroless/java21-debian13:nonroot@sha256:e331c420616bf4771ac477c1c5b6cfc92de3d07a7d59bb15235bf2a7955ae881`,
  in place of `sha256:b22857e939bd95abd69d9d747f0421a274f9f70855ecfc335f7d97f6eeef578d`. Its
  linux/amd64 image carries Temurin 21.0.13.1+2, with CVE-2026-114938 (an out-of-bounds write in
  HotSpot's Base64 intrinsic on x86-64) fixed. The validator images published with v1.17.0
  are `2.0-0931da2dd634`, `2.1-0931da2dd634` and `2.2-0931da2dd634`; rebuild the evaluation
  bundle's HAPI image.

## A module ingress client registered for a Subscription scope refuses to start (v1.16.0)

- **Changed (a gateway with a module ingress client):** from shn-gateway v1.16.0 your gateway
  refuses to start when an `INGRESS_CLIENTS_FILE` entry marked `"module"` (`on-behalf`) is
  registered for a `Subscription` scope, in any spelling or case (`ingress auth: registration
  "<id>": module "on-behalf" is registered for "<scope>", a Subscription scope, but no module
  builds a Subscription interaction, so no route takes it from this client: remove the scope`).
  No module builds a Subscription interaction, and every Subscription route refuses a module's
  request, so the scope could be granted for nothing. Earlier releases started with it, so a
  configuration that started before may not start now: remove the scope from the module client.
  A wildcard scope is kept, and a client of no module may still register Subscription scopes.
  SHN Cloud refuses to save such a client for a tenant on v1.16.0 or later, and to move a tenant
  holding one to v1.16.0 or later.
- **Before you upgrade:** a module client whose `scopes` hold a Subscription scope stops the
  gateway from starting on v1.16.0: remove that scope from the module client (a client of no
  module may keep it). On SHN Cloud, save the clients without it before moving the tenant to
  v1.16.0, or the move is refused.
- **Added (Go API):** `engine.CheckModuleClientScopes`, that start-up rule.

## A federated query whose records its gateway cannot carry is refused 502 (v1.16.0)

- **Changed (facility's gateway, the federated query `federated-query`, a network rule at every
  conformance level):** an answer your gateway cannot carry within its own carrying limits is
  refused `502`, recorded with rule `fidelity` at stage `build`, with no `Retry-After`. The
  refusal names no record, and nothing of the answer is sent: no record is dropped to make it
  fit. The reason says which part went past the limits:
  - your records together, in the records `Bundle`: `502 federated query refused: the
    facility's records are past the gateway's own carrying limits; it cannot be answered until
    the facility's records change`;
  - the fulfillment, which extends the requester's `Task` with your records (such as a record
    nested into it past its depth, or a request `Task` within its own limits and your records
    together past its tokens): `502 federated query refused: the fulfillment is past the
    gateway's own carrying limits; it cannot be answered until the request or the facility's
    records change`.

  Earlier releases answered `500 build records bundle failed` or `500 build cdex result
  failed`, recorded under no named rule. A request `Task` past those limits by itself is still
  refused `422`.
- **Changed (facility's gateway, the federated query `federated-query`, a network rule at every
  conformance level):** records of the requested type past one search's per-answer bound (10
  pages, 200 entries or 4 MiB) are refused `502 federated query refused: the facility's <type>
  records are past the gateway's per-answer bound (10 pages, 200 entries or 4 MiB); it cannot be
  answered until the facility's records change`, recorded with rule `fidelity` at stage `build`,
  with no `Retry-After`, and never answered in part. Earlier releases refused them `422 records
  exceed the per-answer bound for <type>`, recorded under no named rule.

## The exchange record names the E-22 edits a provider's gateway did not make (v1.16.0)

- **Added (provider's gateway, a payer's PAS decision notification it delivers):** the
  exchange record's `editsNotMade`, which the access line carries (evolving), names why E-22
  was not made on a PAS Task's `payer-url` input:
  - `E-22:no-structural-payer-url`: a PAS Task's `payer-url` input that is not a string
    `valueUrl`;
  - `E-22:payer-does-not-take`: the payer is not known to take the documentation submission.

  An alert or script that reads `editsNotMade` as a closed list sees these two values. A
  notification E-22 cannot read one way only is refused, never carried.

## A provider's gateway lists no payer's PAS base without PROVIDER_PAS_SUBSCRIPTION (v1.16.0)

- **Changed (provider):** from shn-gateway v1.16.0, `GET /pas/payers`, which lists the payers at
  whose PAS bases your system can create a Subscription, answers `{"payers":[]}` when your gateway
  does not set `PROVIDER_PAS_SUBSCRIPTION`: without it your gateway serves no Subscription at any
  payer's base, so none is listed, a true empty. With the setting it lists each payer whose gateway
  takes the PAS subscribe leg, as before. Each base still takes that payer's claims either way.
  v1.15.0 lists each payer whose gateway takes the leg whatever your settings, so once payers'
  gateways take it (from v1.16.0), a v1.15.0 gateway lists bases that refuse a Subscription.
- **Changed (provider):** from shn-gateway v1.16.0, without `PROVIDER_PAS_SUBSCRIPTION` a
  Subscription at the plain base (`POST /Subscription` `422`; a search, read, update or delete
  `404`; `routing`) answers that this gateway takes no Subscription to the PAS topic at any
  payer's base (`PROVIDER_PAS_SUBSCRIPTION is not set`), in place of pointing at
  `GET /pas/payers`, which lists none there. With the setting the answer is as before.

## A requesting provider that is an Organization with the payer Organization's id is refused 502 (v1.16.0)

- **Changed (provider's gateway, every conformance level):** on every PAS submission and
  amendment your gateway builds, a requesting provider your system names that is an
  Organization with the payer Organization's id is refused before the build. The answer is
  `502 a record read from the system of record cannot be carried as read: the requesting
  provider is an Organization with the payer Organization's id (Organization/<id>), and the
  request carries each as an entry of its own`.
  - It is recorded as the fidelity of the gateway's own build (refusal rule `fidelity`, stage
    `build`), with no `Retry-After`, and no PAS request is sent.
  - Earlier releases let the SDK's build refuse it, and answered that `500` as the gateway's
    own failure.
  - Both records are what your gateway read from your own system, so the answer is `502`.
  - It is checked before the build's other checks, so a request that both names such a
    provider and lacks something the build needs is refused this way.

## The gateway builds on shn-sdk v1.15.0 (v1.16.0)

- **Changed:** the gateway pins shn-sdk v1.15.0.
- **Changed (every role, the coverage of your gateway's own edits):** your gateway reads what the
  signatures in a message cover through shn-sdk v1.15.0's package `signedcontent`, the reading
  the SDK's CDex fulfillment reads too, where earlier releases held their own copy of it. The
  reading is the same: every edit your gateway makes, and every edit it refuses as signed
  content, is as before. `relay.OwnSignatureMember` answers as `signedcontent.OwnSignatureMember`
  does, as before.
- **Fixed (facility's gateway, the federated query `federated-query`):** when it builds a CDex
  fulfillment, your gateway reads signed content by its own rule alone, the one each of its edits
  is held to. Earlier releases also refused, `422 federated query refused: the request Task
  carries signed content, which a fulfillment cannot extend`, content that rule finds nothing
  signed in that the fulfillment changes. Each such fulfillment is now built and sent:
  - a `Signature` in a resource the request `Task` contains, which covers that resource only,
    such as the own signature of a `Bundle` or a `Provenance` it contains, or of a contained
    `Provenance` whose targets are other resources;
  - an object with a `Signature`'s members (`type`, `when` and `who`, in any case) where your
    gateway's rule reads none: at a place FHIR R4 types otherwise (an `Annotation`, a
    `CodeableConcept`, a `Meta`), or as a resource's own members, the request `Task`'s, a resource
    it contains, or the records `Bundle`'s beside its `type`;
  - a signed `Provenance` target that names nothing the fulfillment changes: a `#` from a
    `Provenance` that is not contained, or that a resource other than the request `Task`
    contains, or a version path ending in `/`.
- **Changed (payer's gateway, the Da Vinci CDex ingress):** the security description of the
  ingress's `CapabilityStatement` names SMART's wildcard among the scopes each interaction takes:
  a create needs `system/Task.write`, `system/Task.*`, a SMART v2 Task scope with `c`, or a
  wildcard that permits it, such as `system/*.write`; a read or vread at a provider's base,
  `system/Task.read`, `system/Task.*`, a SMART v2 Task scope with `r`, or a wildcard such as
  `system/*.rs`. It now states the scopes the ingress takes.
- **Changed (the FHIR system-of-record connector, `connectors/fhirsor`):** a member's network
  identifier is derived with `shnsdk.ResolvePCIStrict`, which refuses a member id that names no
  one. Such a member is already refused before any read of your system of record, so nothing
  your gateway answers changes.
- **Changed (the connector template, `connectors/scaffold`):** the template derives its demo
  member's identifier with `shnsdk.ResolvePCIStrict` too, and reads a member id that names no one
  as a member it does not hold.

## A Patient id your system of record answers is never a dot segment (v1.16.0)

- **Fixed (every role; your own system-of-record connector):** a Patient id your system of record
  answers with that is `.` or `..` is an invalid answer at every point where the gateway writes it
  into a read or a search: a CRD origination's records and draft order, the native enrichment's
  Patient, the DTR and CDS Hooks ingresses' own records, and a facility's records for a federated
  query. Where that id is needed, the gateway refuses `502 system of record returned an invalid
  response` and reads nothing with it. A CDS Hooks request that carries its own coverage is still
  routed by it, and at strict the patient-mixed check refuses a reference in it to that id (`403
  prefetch coverage refused: …`), where earlier releases carried it. The built-in FHIR connector
  refuses one too. A search the gateway builds for a Patient never names one, and a Coverage party
  named `Patient/.` or `Patient/..` is never read, so a PAS request the gateway builds refuses
  that party as one it cannot carry.

## A subscriber's acknowledgement of a notification that names no patient is carried (v1.16.0)

- **Fixed (CDex Task notifications and PAS notifications without content, at every conformance
  level):** from shn-gateway v1.16.0 the subscriber's gateway carries back its endpoint's
  acknowledgement when it is the answer a FHIR server gives the transaction a notification is
  delivered as: a `transaction-response` or `batch-response` Bundle whose entries hold only their
  `response`, any `outcome` an `OperationOutcome` holding no resource. A HAPI FHIR subscriber, the
  reference PAS subscriber among them, answers a handshake, a heartbeat or an empty event so. On
  CDex Task notifications, earlier releases refused it `502` on `authority`, so the notifier's
  system was told a notification its subscriber had taken had failed, and a notifier that sent it
  again (HAPI FHIR leaves such a Subscription active and keeps delivering) delivered it to the
  subscriber twice. Any other FHIR answer, other than an `OperationOutcome` holding no resource,
  is still refused `502`, since these legs name no patient. The rule is decided by structure: on
  these legs an answer carries no resource, and its text and references (an OperationOutcome's
  `diagnostics`, a `response.location`, whatever they name) are carried as your endpoint wrote
  them.

## A facility's report the amendment cannot carry is refused 422, not read as absent (v1.16.0)

- **Changed (provider's gateway, every conformance level):** this covers the amendment your
  gateway builds from a facility's records, read on the federated-query leg. A records
  Bundle that holds reports none of which states an id exactly is now refused `422 build
  update bundle failed: the facility's report on the federated-query leg cannot be the claim
  update's evidence: it states no id exactly ...`. A report is an entry whose exact
  `resourceType` is `DiagnosticReport`; where any of them states an id exactly, the gateway
  takes it, as before.
  - The refusal is recorded as the fidelity of the gateway's own build (refusal rule
    `fidelity`, stage `build`). It names no patient, and no amendment is sent.
  - Earlier releases refused it `502 federated response parse failed: records Bundle holds
    no report`. That read a report the gateway cannot carry as absent, and answered a peer's
    message `502`.
- **Unchanged:** a records Bundle that holds no report keeps `502 federated response parse
  failed: records Bundle holds no report`.
- **Documentation (`STABILITY.md`):** "What the gateway cannot carry or edit" no longer lists
  it as a known divergence.

## A supplemental report your system does not hold, or holds with no id, is refused 502 (v1.16.0)

- **Changed (provider's gateway, every conformance level):** on the amendment your gateway
  builds after a pend, it reads the supplemental report from your system of record. That
  read is now refused `502` where earlier releases answered `500` as the gateway's own
  failure:
  - when your system holds no supplemental report for the member (`502 no supplemental
    report`);
  - when it holds one with no id (`502 supplemental report missing id`).

  Each reason is unchanged. Each is recorded as the fidelity of the gateway's own build
  (refusal rule `fidelity`, stage `build`), with no `Retry-After`. Unknown is never empty,
  and the gateway mints no report. No amendment is sent; the submission sent before it
  stands. `missing id` is the answer for a report that states no `id`, or no
  `resourceType`, as a string in any case. The gateway's own FHIR connector (`fhirsor`)
  refuses such a report at its read instead (`502 system of record returned an invalid
  response`), so `missing id` is reached through a connector of your own that returns the
  report's bytes as held. A report that states its `id` only in another case is refused by
  the amendment's build, with the SDK's reason.
- **Changed (the exchange record):** a report that cannot be read as a resource is still
  refused `502 supplemental report is not a resource`. It is now recorded as your system's
  invalid answer:
  - outcome `upstream-error`;
  - or refusal rule `integrity` when it repeats a member name.

  Earlier releases recorded it under no named rule. The gateway's own FHIR connector still
  refuses a report that repeats a member name, or is not JSON, at its read (`502 system of
  record returned an invalid response`); one that is not UTF-8, holds a lone surrogate
  escape, or is past the gateway's own limits reaches this answer through it.
- **Documentation (`STABILITY.md`):** "What the gateway cannot carry or edit" no longer
  lists the two `500`s as a known divergence.

## A supplemental report your system holds that the amendment build cannot carry as written is refused 502 (v1.16.0)

- **Changed (provider's gateway, every conformance level):** on the amendment your gateway
  builds after a pend, the supplemental report it reads from your system of record is
  refused `502` where earlier releases refused it `422` when the SDK's update build cannot
  carry it as written: its id is not a FHIR id, or its `resourceType` names another type.
  - The reason is the SDK's, unchanged (`... a participant's record cannot be carried as
    written ...: the supplemental report <why>`).
  - The refusal rule (`fidelity`) and the stage (`build`) are unchanged, and there is no
    `Retry-After`.
  - The report is what your gateway read from your own system, so the answer is `502`.
  - No amendment is sent, as before; the submission sent before it stands.
  - The gateway's own FHIR connector (`fhirsor`) still refuses a report with no id, or of
    another type, at its read (`502 system of record returned an invalid response`). Through
    it, this refusal is reached by a report whose id is not a FHIR id, or that states its `id`
    or `resourceType` only in another case.
- **Unchanged:** the same refusal of a facility's report or its Provenance, on the
  amendment that carries a report a facility returned, stays `422`: that is a peer's
  message.
- **Documentation (`STABILITY.md`):** the known divergence for the SDK build's refusals now
  covers only the case it cannot yet tell apart: two of your system's records of one type
  sharing an id, on the amendment that carries a facility's report.

## Every token your gateway verifies names the patient its leg's row says it does (v1.16.0)

- **Changed (every role, every leg):** your gateway holds each token it verifies to the leg's
  row in the leg taxonomy. On a leg whose request names its patient, a request's token must name
  a patient, and the token minted for your gateway's own request, or for its own answer, must
  name exactly the patient your gateway asked for. On a leg that names no patient (a topic
  Subscription's subscribe and signal legs), no token names one. On a leg that takes its patient
  from the answer (a payer's read of a CDex Task), the request's token names none, and the
  answer's names the patient it discloses, or none. A token that does not fit is refused as it
  is for any other binding that does not hold:
  - on a request it receives, `403 authz verification failed`, recorded as `authority`;
  - on a leg it originates, `502 the authorization service's answer carried no token this leg
    can use, so this leg was not sent`;
  - on an answer it receives, `502 the recipient may have received this request (response leg
    authorization failed): check its outcome before resending`, with the answer not relayed;
  - on its own answer, the answer is not sent. Your gateway answers the Hub `502 answer token
    does not verify` (recorded as `authority`) once your system has answered, or `502
    authorization failed` before, and the Hub does not relay that body: the requester sees `502
    the recipient received this request and answered, but its gateway refused to send the
    answer; it may have acted on the request: check its outcome before resending`, or `502 the
    recipient may have received this request (forward to recipient failed: the recipient
    answered 502): check its outcome before resending`.
- **Earlier releases** left this check to the Authorization Framework and the Hub; only a token
  minted for another leg's rule meets the new refusal.

## A coverage-eligibility request with no insurer is answered (v1.16.0)

- **Fixed (provider's gateway, coverage eligibility `coverage-eligibility`):** a request that
  names no `insurer` (or a `null` one), and no coverage that names a payer, is refused `422 no
  payer to route the eligibility request by: …`, recorded as `routing`, at every conformance
  level, as a request whose insurer names no payer already was. Earlier releases failed on it
  and sent no answer: the connection was dropped (a proxy in front may have answered `502`). Nothing is sent to the network.

## The HTTP server metric names the route of every request a gateway's routes serve (v1.16.0)

- **Fixed (monitoring, `http.server.request.duration`):** a request served by a route that only
  some configurations mount now records that route's `http.route`. Earlier releases recorded each
  of these with an empty `http.route`, as if no route had matched:
  - on a payer's gateway, the routes its Da Vinci ingress mounts (every route under
    `/cdex/provider/{provider}/`, `GET /cdex/providers`, and `GET /Task/{id}` with its history)
    and the CDS client's JWK Set (`GET /cds-client/jwks.json`);
  - on a provider's gateway, the CDex Task notification address (`POST /notify/cdex-task/…`).

  The routes shn-gateway v1.16.0 adds (a provider's Subscription routes at each payer's PAS
  base, `/pas/payer/{payer}/Subscription…`, and a payer's PAS notification address,
  `POST /notify/pas/…`) record theirs from v1.16.0 on. The metric's series bound rises with these
  routes, from 893,544 to 1,229,824. It is a cap: a gateway reaches only the combinations its own
  traffic produces.

## A payer's ingress routes take SMART's wildcard scope, as a provider's do (v1.16.0)

- **Changed (payer's gateway, the Da Vinci ingress, at every conformance level):** a wildcard
  scope, `system/*.` followed by SMART's permissions, permits each route for the permissions it
  grants, as it permits a provider's ingress routes. Earlier releases read one as another
  resource's scope, which permits nothing here, so a client registered as the Da Vinci reference
  provider registers (`system/*.rs`, `system/*.write`) was refused `403` on every route.
  - The Task create routes and `GET /cdex/providers` take a wildcard that permits create
    (`system/*.write`, `system/*.*`, or a v2 wildcard with `c`). The read and vread of a Task at a
    provider's base take one that permits read (`system/*.read`, `system/*.*`, or a v2 wildcard
    with `r`). Each Subscription route takes one that permits its interaction.
  - A wildcard with a query (`system/*.c?…`) permits nothing, as a granular Task scope permits
    nothing.
  - A bearer granted a wildcard that does not permit the route, such as `system/*.rs` on a Task
    create, is refused `403 insufficient_scope` as before, recorded with rule `authority`, and
    nothing is sent. The refusal's sentence now names a wildcard among the scopes the route
    takes, such as `insufficient_scope: this route takes a bearer granted a scope that permits
    creating a Task, such as system/Task.write, system/Task.c, system/*.c or system/Task.*, with
    no query`.
- **Changed (payer's gateway, startup):** a client whose `scopes` hold a wildcard that permits
  create (with no query) starts, with no `system/Task` scope beside it. A wildcard that SMART
  does not spell (such as `system/*.rc`, `system/*.x` or `System/*.read`) refuses the start,
  naming the client and the scope, as it does on a provider. The refusal of a client that can
  create no Task now reads `lists no system/Task scope or wildcard that permits creating a Task
  (system/Task.write, system/Task.*, a v2 scope with c, or a wildcard that grants c such as
  system/*.write, with no query), which the payer ingress's Task routes and its provider listing
  take (list one, or leave scopes out for system/Task.write)`.
- **Changed (payer's gateway, SMART configuration):** `scopes_supported` lists each wildcard a
  registered client lists, exactly as listed, that permits reading a Task or some Subscription
  interaction with no query, as it lists a `system/Task` read scope and a `system/Subscription`
  scope, each once.
- **Before you upgrade:** a client whose `scopes` hold a wildcard SMART does not spell stops the
  gateway at start. Correct or remove that scope first. A client registered for a wildcard is
  granted more routes than before, as many as the wildcard's permissions cover. Register a
  `system/Task` or `system/Subscription` scope in its place if the client should reach fewer.

## A dispatched supplier your system answers that cannot be carried as read is refused 502, naming it (v1.16.0)

- **Changed (provider's gateway, every conformance level):** on the PAS submission your
  gateway builds for an order dispatch, the supplier record it reads from your system of
  record (the order's performer) is checked before anything is built. That holds whether
  or not the Claim names the supplier as its provider. A record that cannot be carried as
  read is refused `502 a record read from the system of record cannot be carried as read:
  the dispatched supplier <the order's performer reference> <why>`, where `<why>` is one of:
  - it is not exactly one JSON object;
  - it is not UTF-8;
  - it holds a lone surrogate escape;
  - it names a member twice, or in another case.

  The refusal is recorded as the fidelity of the gateway's own build (refusal rule
  `fidelity`, stage `build`), with no `Retry-After`, and no PAS claim is sent.

  With the gateway's own FHIR connector (`fhirsor`), a supplier that names a member twice,
  or is not exactly one JSON object, is still refused at its read, as before (`502 system of
  record returned an invalid response`). Through it, this refusal is reached by a supplier
  that is not UTF-8 or holds a lone surrogate escape. A connector of your own that returns
  the record's bytes as held reaches it with each form.

  Earlier releases refused a supplier the Claim named as its provider that reached the build
  `502 PAS evidence linkage failed`, under no named rule, or, for one naming a member twice,
  `500` as the gateway's own failure. A supplier carried beside the Claim's provider is refused `502`, as above
  (earlier releases refused it `422`); its message now names the record too.
- **Documentation:** `STABILITY.md` and the participant protocol state it.

## A patient reference that names no one never binds a patient (v1.16.0)

- **Changed (every role, every leg that binds a request's patient):** a request whose patient is
  named by a reference that names no one (empty or blank, `Patient/` with no id, or a member id
  that is blank) is never read from your system of record. Your gateway refuses it as the caller's
  input, recorded as `authority`, at every conformance level: `400 cannot identify the patient: the
  request names its patient by a reference that names no one`, or the leg's own refusal where it
  reads the patient first. An empty or absent patient field keeps the leg's own missing-patient
  answer. `STABILITY.md` ("A patient reference that names no one") lists each leg's answer. Earlier
  releases read such a member from your system of record.
- **Changed (every role, coverage eligibility `coverage-eligibility`):** a request whose
  `patient.reference` names no one (as above, or a `#id` naming a contained Patient whose
  member identifier is blank) is refused `400 eligibility request names its patient by a
  reference that names no one, so the request names no patient to bind`, recorded as
  `authority`, by each gateway, whether it is sent alone, in a Bundle or in a batch. For a
  request sent alone, earlier releases read it from your system of record; a payer's gateway
  forwarding to its own endpoint instead refused an empty reference or a bare `Patient/`
  `400 unknown member`. In a Bundle or a batch, earlier releases refused a reference that is
  itself empty, blank or `Patient/` with a blank id `400 parse member failed`, and read a
  contained Patient or a Bundle entry whose member is blank from your system of record. A
  request that names its patient by no reference at all keeps its answer, `400 parse member
  failed`.
- **Changed (CDS Hooks and PAS consistency checks):** an order or other patient reference in the
  request that names no one is never the request's patient. Where the patient-mixed check
  refuses an order naming another patient, it refuses this one too.
- **Changed (the FHIR system-of-record connector, `connectors/fhirsor`):** a member id that is
  blank, or `Patient/` with no id, is never searched for. A read for it fails, and the gateway
  refuses the request. It is never read as a member your system does not hold.
- **Fixed (the FHIR system-of-record connector, `connectors/fhirsor`):** a member id is searched
  for exactly as written. Its backslash, comma, dollar sign or bar is escaped as FHIR search
  requires, where earlier releases sent it unescaped, so a member whose own identifier carries one
  is found. A Patient id your system answers with that is not a FHIR id, or is `.` or `..`, is an
  invalid answer, and a reference is read only as `Type/id` (or `Type/id/_history/vid`) with FHIR
  ids that are no `.` or `..` segment. The references a provider's gateway carries in a PAS
  request's records are read so too.
- **Changed (the federated query `federated-query`, at the facility; patient-authored DTR
  `patient-dtr`):** a request whose patient reference names no one is refused `400 cannot
  identify the patient: the request names its patient by a reference that names no one`,
  recorded as `authority`, where earlier releases read it from your system of record. On
  patient-authored DTR an empty `patientRef` still answers `400 patient-dtr request names no
  patient`; earlier releases answered that for a `patientRef` of `Patient/` too.
- **Changed (payer role; PAS submission `pas-claim` and update `pas-claim-update`, CRD
  order-select `crd-order-select` and order-dispatch `crd-order-dispatch`):** where the payer's
  gateway binds the member a request names, a reference that leaves no id (`Patient/`, and on
  PAS also `Patient/Patient/`) is refused `400 cannot identify the patient: the request names its
  patient by a reference that names no one`, recorded as `authority`. Earlier releases answered
  `400 unknown member`, with no rule recorded. A CRD order-select that names its patient nowhere
  (no `context.patientId`, its order and coverage naming no one either) is refused `400 missing
  context.patientId`, recorded as `authority`, as order-dispatch answers one with no
  `context.patientId`; earlier releases answered `400 unknown member`. Order-dispatch's refusal is
  recorded as `authority` too, where earlier releases recorded no rule.
- **Changed (CDex Task read `cdex-task-read`, at the provider's gateway):** a Task your system
  answers whose patient it names by a member identifier that names no one (the Task's member
  number, or the member identifier of the Patient its `Task.for` names) is not delivered: `502
  the provider's gateway cannot bind the Task to a patient, so it is not delivered: the
  provider's system names the Task's patient by a member identifier that names no one (it is
  blank, or a bare Patient/)`, recorded as `authority`. It is your system's answer, so it is a
  `502`, never a refusal of the reading payer's request.
- **Changed (a read for a member that names no one):** it is never recorded as your system's
  failure. An origination that meets one (for example an order dispatch for a member
  `Patient/`) refuses it `400`, recorded as `authority`, and the optional diagnostic events carry
  no `sor.read` event for it, since nothing was read.
- **Documented (`docs/INTEGRATION.md`, `engine.SystemOfRecord`):** a connector refuses a member
  that names no one as a failed read, never as a member it does not hold.

## The checks of a built PAS request's entries refuse a record read from your system 502 (v1.16.0)

- **Changed (provider's gateway, every conformance level):** on every PAS submission and
  amendment your gateway builds, the two checks of the built request's entries now refuse
  `502`. Earlier releases refused them `422`. The checks are:
  - `502 a record read from the system of record cannot be carried as read: it states its
    resourceType or id only in another spelling`;
  - `502 ... the build's own id for it cannot be set beside the id it spells another way`.

  The reason, the refusal rule (`fidelity`) and the stage (`build`) are unchanged, and there
  is no `Retry-After`. Every record these checks can refuse is one your gateway read from
  your own system: the Coverage, the payer's Organization, the Claim's provider or supplier,
  the order or the QuestionnaireResponse. So the answer is `502`. No PAS request is sent, as
  before. Alerts or scripts that read the status see `502` where they saw `422`.
- **Unchanged:** the facility's report and the Provenance attributing it, which a facility
  returns on the federated-query leg, are a peer's message. These checks can never refuse
  them:
  - the report is taken only by its exact `resourceType` and `id`;
  - neither is given an id of the build's own;
  - a Provenance with no exact `id` is refused, as before, by the SDK's build: `422`, the
    fidelity of the gateway's own build.
- **Documentation (`STABILITY.md`):** "What the gateway cannot carry or edit" no longer lists
  these checks as a known divergence.

## A supplemental report your system holds that the amendment cannot carry as read is refused 502 (v1.16.0)

- **Changed (provider's gateway, every conformance level):** on the PA amendment your gateway
  builds after a pend, the supplemental report it reads from your system of record is refused
  `502`, where earlier releases refused it `422`, when it:
  - names no `subject.reference` (`502 supplemental report names no subject.reference`);
  - names any other subject (`502 supplemental report's subject is not the member's patient in
    the system of record`);
  - is covered by a signature where E-06 would re-point its subject (`502 signed content cannot
    be edited (E-06, <carrier>)`).

  Each reason is unchanged. Each refusal is now recorded as the fidelity of the gateway's own
  build (refusal rule `fidelity`, stage `build`), where earlier releases recorded it under no
  named rule, and there is no `Retry-After`. The report is what your gateway read from your
  own system, so the answer is `502`. No amendment is sent, as before; the submission sent
  before it stands. Alerts or scripts that read the status see `502` where they saw `422`.
- **Unchanged:** a report that cannot be read as a resource stays `502 supplemental report is
  not a resource`.
- **Documentation:**
  - `STABILITY.md`'s "The supplemental report on an amendment the gateway builds" states the
    new statuses.
  - Its "What the gateway cannot carry or edit" no longer lists them as a known divergence.

## Your system subscribes to a payer's PAS decisions through your own gateway (v1.16.0)

- **Added (provider, with `PROVIDER_PAS_SUBSCRIPTION`):** from shn-gateway v1.16.0, your
  gateway serves your system's Subscription to the PAS topic at each payer's PAS base on the
  gateway, `[PROVIDER_DAVINCI_INGRESS_BASE_URL]/pas/payer/{payer}`, the base your system sends
  that payer's claims to (`GET /pas/payers` lists them): create
  (`POST [base]/Subscription`), read, vread and `$status`, update (`PUT`), delete and search by
  `url`, as it would at the payer's own base. Your gateway carries each to the payer on
  `pas-subscription-subscribe` (evolving), seals your endpoint and header values before the
  Subscription crosses the network (E-18), restores them in the payer's answers (E-20), and
  answers a create or an update with a `Location` at the payer's base on your gateway (E-23).
  The payer's notifications of that Subscription then reach the endpoint your system wrote. A
  gateway without the setting serves none of these routes.
- **Added (provider):** your gateway's SMART configuration advertises each Subscription scope
  with no query one of your own clients is registered for (`INGRESS_CLIENTS_FILE`), once
  `PROVIDER_PAS_SUBSCRIPTION` is set; register `system/Subscription.cruds`, or the permissions
  your system uses, for the client that manages its Subscriptions. `GET /pas/payers` takes that
  scope too, so the client finds each payer's base; `system/Davinci.write` permits none of these
  routes. Each scope the SMART configuration names suffices for a route, but it does not name
  every scope the routes take: among others, a SMART wildcard that grants the interaction's
  permission (such as `system/*.cruds`) is taken and not listed.
- **Added (provider, a network rule at every conformance level):** a bearer whose scopes permit
  no such interaction on Subscription is refused `403 insufficient_scope` (`authority`); a base
  naming no registered payer `422` for a create and `404` otherwise (`routing`); a `PATCH`
  `405`; and every refusal of the HRex Task topic's subscriber routes. Nothing is sent.
- **Added (Go API):** `engine.RoutePASSubscriptionBase`, the route a provider's exchange records
  name for these interactions (`pas-subscription-base`).
- **Not yet proven live:** the signal leg's handshake, heartbeat and `id-only` notifications,
  and E-22 on a notified decision, are pinned by the gateways' own tests through both gateways
  and the real Hub. The reference payer, which takes the provider's
  Subscription and notifies a pended claim's decision to the provider's endpoint, sends no
  handshake or heartbeat, names nothing that changed in an `id-only` notification, and puts no
  `payer-url` in a notified decision.

## Each provider ingress route takes its own scope (v1.16.0)

- **Changed (provider's gateway, the Da Vinci ingress):** each route now takes a bearer granted a
  scope that permits it, as a payer's ingress routes do, at every conformance level. Earlier
  releases admitted any bearer the ingress issued, or any registered client's own signed bearer,
  whatever scopes it was granted.
  - `system/Davinci.write` permits every route except a `Subscription` (below). It is the scope a
    client that lists no `scopes` is registered for, so a client registered for it, or with no
    `scopes`, reaches every other route unchanged.
  - Each route's own scope permits that route: a SMART system-level scope on the resource type the
    route's address names, permitting what the operation does (v1 or v2, with no query). This
    means `system/Questionnaire.read` for DTR's package and `$next-question`, `system/Claim.write`
    for `Claim/$submit` and `system/Claim.read` for `Claim/$inquire` (at the plain base and each
    payer's PAS base), `system/CoverageEligibilityRequest.write` for its `$submit`, and
    `system/DocumentReference.write` or `system/QuestionnaireResponse.write` for
    `$submit-attachment` at each of its addresses. A listing of the payers' bases
    (`GET /pas/payers`, `GET /cdex/payers`) takes any scope that some route under the bases it
    lists takes. The CDS services take `system/Davinci.write` alone.
  - A wildcard scope, `system/*.` followed by SMART's permissions (such as `system/*.rs` or
    `system/*.write`), permits each route that takes those permissions, but not a CDS service.
  - The DTR IG's own scopes as it writes them (`system/questionnaire.rs`, `system/valueset.rs`,
    `system/library.rs`) are read as the resource-type scopes they name.
  - A bearer granted none of these is refused `403` with `WWW-Authenticate: Bearer
    error="insufficient_scope", scope="<the route's own scope>"`, recorded with rule `authority`,
    and nothing is sent.
- **Before you upgrade:** a client registered with `scopes` that hold neither
  `system/Davinci.write` nor the own scope of each route it calls is refused `403` on those
  routes after the upgrade. For example, a client registered only for `system/*.read` still
  reaches DTR, `Claim/$inquire` and `GET /pas/payers`, but not the CDS services,
  `Claim/$submit`, eligibility or attachments. Add `system/Davinci.write`, or the routes' own
  scopes, to its registration first. A client registered for `system/Davinci.write`, or with no
  `scopes`, needs nothing for every route but a `Subscription`.
- **Changed (provider's gateway, the federated query `federated-query`):** `POST /Task` takes a
  scope that permits creating a `Task` (`system/Task.write`, `system/Task.c`, a wildcard with `c`,
  or `system/Davinci.write`), refused as above otherwise.
- **Changed (provider's gateway, a `Subscription` at the plain base):** it takes a Subscription
  scope that permits the interaction, or a wildcard that does, before it is refused for naming
  no payer. `system/Davinci.write` does not permit one, so a client holding only that scope is
  refused `403` (`insufficient_scope`), where shn-gateway v1.15.0 answered it `422` (`POST`) or
  `404`. A Subscription at a payer's PAS base, served where `PROVIDER_PAS_SUBSCRIPTION` is set,
  takes the same scope. A client that subscribes must be registered for a Subscription scope,
  or a wildcard that permits the interaction.
- **Changed (provider's gateway, the token endpoint):** a token request that names no `scope` is
  granted every scope the client is registered for, and the answer's `scope` says which. Earlier
  releases granted none. A client's own signed bearer with no `scope` claim holds its client's
  registration in the same way, and one naming a scope its registration does not hold is granted
  none.
- **Changed (provider's gateway, startup):** an ingress client's scope on one of these resource
  types, `system/Davinci.write`, a wildcard or `Subscription`, spelled in a way SMART does not
  spell it (such as `system/claim.c`, or an unknown permission), refuses the start, naming the
  client and the scope. The DTR IG's own scopes are the exception. A client that can be granted
  no scope a route takes starts, and this is logged once.
- **Changed (provider's gateway, SMART configuration):** `scopes_supported` lists
  `system/Davinci.write` and each route's own scope, where it listed `system/Davinci.write` alone.
- **Added (Go API):** `engine.ProviderUmbrellaScope`, `engine.CheckProviderIngressScopes`,
  `engine.RouteScopeResources` and `engine.ProviderScopesReachARoute`.
- **Erratum (from v1.17.0):** this section leaves out the evaluation bundle. Its reference
  provider's ingress client (`deploy/eval/brprovider/gencerts.sh`) is registered for
  `system/Davinci.write` beside `system/*.read`, so the CDS services, DTR, PAS and attachments
  it calls each permit its bearer under each route's own scope. `gencerts` keeps the keys and
  registration already in the bundle's `certs` volume, so a bundle brought up with an earlier
  release must be brought down with its volumes (`docker compose -f compose.eval.yml down -v`,
  with the `SHN_SECRETS` it was brought up with) before it is brought up on v1.16.0, or have
  `system/Davinci.write` added to that client's `scopes` in the volume's
  `ingress-clients.json`; otherwise its CDS and PAS calls are refused `403`.

## A payer's PAS decision notifications reach the provider's own endpoint (v1.16.0)

- **Added (payer, with `PAYER_DAVINCI_SUBSCRIPTION_SCOPE`):** from shn-gateway v1.16.0, a
  notification your system posts that carries its decision (a `full-resource` event
  notification) is sent to the provider on `pas-subscription-notify` (evolving). The leg names
  its patient. Your gateway reads every resource the notification
  carries, wherever a FHIR reader could take one (an entry's resource, an entry of a PAS Response
  Bundle at any depth, a SubscriptionStatus parameter's resource, an entry's `response.outcome`,
  a contained resource, a `resource` array), member names and `resourceType` in any case, and
  carries the entries' own `fullUrl`, `request`, `response` and `search` as sent. It binds the
  patient from the decision: the first ClaimResponse's `patient`, read as a PAS answer's is (a
  relative reference against its own entry's `fullUrl`, a `urn:uuid` or `urn:oid` reference to the
  entry whose `fullUrl` it is), bound by the member it names, in the order every PA leg binds
  one: your own member when your system of record holds it; otherwise from the demographics of
  the Patient entry its reference resolves to (or, where it resolves at your gateway's stated base
  to `Patient/<id>`, the one Patient of the decision written under a urn with that id, its
  `resourceType` and `id` read in any case; two such
  are neither the leg's, and both are listed), when that Patient carries a birth date and family
  name (`birthDate`, `name` and `family` read as FHIR spells them, as every leg's binding reads them); otherwise from the member id alone, the notification as a whole read only then, and only for
  whether the member's number is a Coverage party's (refused `422`). Every name that Patient is
  read under is the leg's patient. Every other patient the notification names, member names
  and `resourceType` in any case, is carried on the network's involved list: each Patient it
  carries, anywhere, once (one Patient is one person, under any of its names: a reference names
  the Patient at its exact identity first, a name two Patients share names neither, and a urn
  resolves in its own Bundle and outward); and any reference
  that names no carried Patient (in a resource or its own members, such as a SubscriptionStatus
  parameter's or part's `valueReference` or an `extension`) as an identity of its own; a urn-written Patient is read under its names at your gateway's
  stated base. Inside a decision (a bare ClaimResponse at its own entry's `fullUrl` when that ends
  in `/ClaimResponse/<its own id>`, else at your gateway's stated base), each
  reference resolves by the decision's own graph, as a PAS answer's does (else against your
  gateway's stated base); outside any decision, by FHIR R4's Bundle rule (against its RESTful
  entry's base, else against your gateway's stated base); and references resolving to two identities name two patients; two Patients under one member
  id anywhere in the notification are two, each named as its own identity.
- **Added (payer, a network rule at every conformance level):** every ClaimResponse the
  notification carries, wherever it sits, must name, as its `applicationReceiverCode`
  (`extension-TransmissionIdentifiers`, a `valueString`), an identifier the network attests for
  the provider, with or without its system; a code naming another identifier, a code that is not
  a string or carries a `value[x]` beside its `valueString`, a ClaimResponse naming none, a
  notification with no ClaimResponse, and one holding an object whose `resourceType` is not a
  string with a value are refused `403` (`authority`). A
  decision whose patient the network cannot identify (a ClaimResponse anywhere naming no patient
  it can identify among them, or an entry after the SubscriptionStatus whose resource is neither
  a Bundle nor a ClaimResponse), or larger than your gateway reads within its own limit, is refused
  `422` (`authority`). A notification the provider's gateway cannot make E-22 on, since it cannot
  be read one way only (a lone surrogate in a string, say), is refused `400` on the fidelity of
  SHN's own edit, as the provider's gateway refuses it. Nothing is sent.
- **Added (payer, conformance):** a notification naming more than one patient (by its
  ClaimResponses, by any patient on its involved list that binds otherwise than the leg's, or by
  the subject rule a PAS
  answer is held to) is refused `422` at `strict` (`patient.mixed`); a patient on that list your
  system of record cannot answer for is no second patient: the check cannot finish, recorded as
  an unavailable `patient.mixed` finding, and at `strict` the notification is refused with that
  system's failure as its status and message (`503` when it is unavailable, `502` otherwise). A decision that is a PAS
  Response Bundle is held to the graph rules a PAS answer is read by at the PAS lines
  `PAYER_DAVINCI_CONTRACT_VERSIONS` declares your system speaks, or at any line it could be on
  (2.0.1, 2.2, 2.1) when it declares none: it passes when
  any of those lines accepts it, and one that meets none (two ClaimResponses, a reference that
  does not resolve, a nested Bundle, say) is refused `422` at `structural` and `strict`
  (`answer.shape`), the refusal naming each line tried and its failure. Both are carried at the
  other levels.
- **Added (provider, with `PROVIDER_PAS_SUBSCRIPTION`):** your gateway takes the decision leg
  under the same setting as the signal leg, and delivers each decision notification to the
  endpoint your system wrote, its bytes as the payer's system sent them but one registered edit:
  E-22 (`pas-notified-return-rekey`) writes each PAS Task's `payer-url` as your gateway's own
  documentation return path for that payer, as E-10 does on the payer's answer. **E-22 is made
  even where a signature covers the `payer-url`; that signature then no longer verifies in your
  copy.** The delivery names the edit, and the signature, in `X-SHN-Edited`. A decision
  notification it cannot read one way only is refused `400` on the fidelity of SHN's own edit, as
  the payer's gateway refuses it, never delivered with the payer's `payer-url`.

## A record read from your system of record that the gateway cannot carry as read is refused 502 (v1.16.0)

- **Changed (provider's gateway, every conformance level):** on a PAS submission, update or
  resumed claim update your gateway builds, a record your system of record answers that the
  build cannot carry as read is refused `502`. Earlier releases refused it `422`. The refusal
  rule (`fidelity`) and the stage (`build`) are unchanged, and there is no `Retry-After`. The
  reason is also unchanged, except a dispatched supplier's, whose message now names it ("A
  dispatched supplier your system answers that cannot be carried as read is refused 502, naming
  it"). That covers:
  - on the provider-data origination profile, a clinical record carried as evidence:
    - whose subject is not exactly the request's patient (`502 a record read from the system
      of record cannot be carried as read: <type>/<id>'s subject is not exactly the request's
      patient`);
    - that names no `subject.reference`;
    - whose bytes are not UTF-8 or hold a lone surrogate escape;
    - that a signature covers where E-06 would re-point it (`502 signed content cannot be
      edited (E-06, <carrier>)`);
  - a record the order's requester leads to, or a dispatched supplier, that the splice
    cannot carry as read.

  What cannot be carried is what your gateway read from your own system, so the answer is
  `502`, as it already was for the same records past the gateway's own carrying limits. No
  PAS claim is sent, as before. Alerts or scripts that read the status see `502` where they
  saw `422`.
- **Unchanged:** a record the request references that your system does not hold (its read
  answers `404` or `410`) stays `422 a record the request references cannot be filled:
  <type>/<id> is not held by the system of record`, since the request named it.
- **Documentation (`STABILITY.md`):** "The evidence a provider-data request carries" states
  the new statuses. "What the gateway cannot carry or edit" no longer lists them as known
  divergences.

## The involved list and the binding read FHIR names in any case (v1.16.0)

- **Changed (requester, at every conformance level; `pas-claim`, `pas-claim-update`,
  `pas-claim-inquire`, `crd-order-select`, `crd-order-dispatch`, `dtr-questionnaire-fetch`):** a
  patient the request names inside a FHIR resource under a member name or resource type spelled in
  another case is now on the involved list, as the exact spelling is. Names outside every FHIR
  resource (a CDS Hooks request's own members, a vendor's extension object) are read as sent. The
  request's bytes are carried exactly as sent: the names are read in any case, never rewritten.
- **Changed (every role, at every conformance level, on every leg that binds a member from a
  Patient the request carries, coverage eligibility included):** the binding reads the same names
  the same way (a Parameters' `"Parameter"` included). A member spelled `"Contained"` outside
  every FHIR resource is still not read as contained resources. A request that earlier releases
  refused `400 cannot identify the patient: …` only because a Coverage's beneficiary was spelled
  in another case is now bound, as with the exact spelling. The demographics an identifier is
  derived from (`birthDate`, `name`, `family`) are still read by their exact names.
- **Changed (every role, at every conformance level):** a Patient carrying a decimal past the range
  of a double, such as `1e400`, which is valid FHIR, is now read: it is on the involved list and in
  the binding.
- **Changed (every role, at every conformance level, on every leg that binds a member from a
  Patient the request carries):** a request the binding cannot read at all (not one JSON document,
  or repeating a member name, exactly in any object or in another case within a FHIR resource) is
  refused `422`,
  recorded as a refusal on authority, with the reason `cannot read the request's patients: it is
  not one JSON document that names each member of a FHIR resource once, in any case`, where earlier
  releases bound its member by the member id alone. Each leg's own readers refuse such a request
  first, with the answer they gave before, so no request carried in earlier releases is refused by
  it. A Patient read from your own system of record (the CDex Task read's bare `Task.for`) that the
  binding cannot read still binds the member by its id alone, as before; the exchange record now
  says so, with `readsFailed` `malformed`, a read of your system the answer was built without.
- **Changed (requester, at every conformance level, with the Hub reading the involved list; every
  leg that names its patients, coverage eligibility included):** a request whose patients cannot be
  read at all, as the leg's own readers read it (on coverage eligibility and the PAS decision
  notification, an empty request too), and on coverage eligibility each request in it whose own
  patient cannot be read, is sent as before with no involved list for those patients, never
  refused for it, and each omission is counted once, under the new reason `request-unreadable` (in
  `InvolvedOmitted` and the exchange record's `involvedOmitted`); every patient the other requests
  name is still on the list. Each leg's own readers refuse such a request first, so only a program
  calling the engine's `OriginateLeg` directly sends one.

## The evaluation smokes give the gateway its bundle from memory when your keys stay on one volume (v1.16.0)

- **Changed (evaluation bundle, `deploy/eval/smoke.sh` and `deploy/eval/payer/smoke.sh`):** with
  `SHN_EVAL_KEYS_VOLUME` set, the gateway no longer bind-mounts the smoke's copy of your bundle,
  which Docker Desktop on macOS does not reliably do from a freshly attached RAM disk. Each smoke
  makes a `ramfs` volume in Docker's VM (memory only, never swapped to its disk), fills it from
  its copy through a pipe, and gives the gateway that volume at `/etc/shn`
  (`deploy/eval/compose.eval.ramfs.yml`). It refuses before your keys leave the volume unless it
  can check that the volume is mounted as `ramfs` and lists the same files as its copy, never
  falls back to the bind, and removes the volume and its containers however it exits. For a run
  killed outright, the container keeping the volume mounted ends on its own within 4 hours, and
  the keys go once the run's gateway stack is stopped too. The volume and its containers are
  labelled `org.shn.owner=eval` and `org.shn.run` with the work directory's name without its
  `shn-eval-` prefix (for example `provider.Ab12Cd`), and an `org.shn.expires` time;
  `SHN_EVAL_OWNER` and `SHN_EVAL_RUN` set those labels instead when you set them. With
  `SHN_EVAL_KEYS_VOLUME` unset, nothing changes.
- **Fixed (evaluation bundle):** a failed `docker compose down` in a smoke's teardown no longer
  ends the rest of it, so the work directory holding the bundle copy is removed anyway.
- **Note (evaluation bundle):** the two smokes are SHN's own checks of the evaluation bundle. They
  run from SHN's source tree, and this module cannot run them as published yet: each starts from
  paths outside the module's own layout.

## The subscriber's gateway refuses a notification it cannot carry 4xx, as the notifier's gateway does (v1.16.0)

- **Changed (payer's gateway, `cdex-task-signal`, every conformance level):** a provider's CDex
  Task notification that your gateway cannot read one way only at the places E-17 re-keys is
  refused `400`, on the fidelity of SHN's own edit (refusal rule `fidelity`, stage `build`), as
  before. Earlier releases refused it `502`. One outside the HRex Task topic's closed
  notification shape (an extension, a signature, a reference but its subscription's and each
  focus's) is refused `403` on authority, as before. Earlier releases refused it `502`. Each is
  now the status the provider's gateway answers for the same notification. Nothing is
  delivered, as before. Alerts or scripts that read the status see `400` or `403` where they saw
  `502`.
- **Unchanged:** a notification whose registered edit fails its own verification stays `502`, a
  fault in your gateway. An endpoint answer that is FHIR other than an `OperationOutcome` holding
  no resource or the acknowledgement a FHIR server gives the transaction a notification is
  delivered as stays `502` on authority, an answer your gateway read from your own system.
- **Documentation (`STABILITY.md`):** a new section, "What the gateway cannot carry or edit",
  states the rule these answers follow for every refusal, with the gateway's own carrying limits
  as one instance:
  - a message the gateway received, from its caller or from a peer through the Hub: a `4xx`;
  - what the gateway read from its own participant's system: `502`;
  - a fault in the gateway's own edit: a `5xx`.

  Its "Known divergences" lists the refusals of what your gateway read from your own system
  that do not follow that rule yet. A later release changes them.

## The gateway binary probes its own port, for a container health check (v1.16.0)

- **Added (deployment):** `gateway -probe <url>` reads one `http` URL on a loopback IP address
  (such as `127.0.0.1` or `[::1]`), never a name such as `localhost`. It exits:
  - `0` when the URL answers `200`;
  - `1` on any other answer, a redirect (which it does not follow) or a request that fails
    within 4 s;
  - `2` for any other usage: no URL, more than one, or one that is not such a URL.

  It writes nothing when it succeeds and one line when it does not, which never repeats the
  URL. It reads no setting, file or network first.
  - **Why:** the published image is distroless, with no shell or HTTP client, so a container
    runtime's health check can run only the binary itself, in exec form, against the gateway's
    own port. For example, as an ECS container `healthCheck`:
    `["CMD", "/gateway", "-probe", "http://127.0.0.1:8080/health"]`, with a timeout of 5 s
    (ECS's default) or more, past the probe's own 4 s.
  - **What it reads:** the URL's status alone. `GET /health` answers `200` once the gateway
    listens, whatever its checks report in the body, within the 2 s its store ping is bounded
    to. So a probe of it says the gateway is serving, and a dependency that is down or slow
    does not fail it.

## A payer's PAS notifications reach the provider's own endpoint (v1.16.0)

- **Added (payer, with `PAYER_DAVINCI_SUBSCRIPTION_SCOPE`):** from shn-gateway v1.16.0, your
  gateway serves the notification address it writes into each provider's Subscription to the PAS
  topic, `POST [PAYER_DAVINCI_INGRESS_BASE_URL]/notify/pas/…`, where your system posts each
  notification of that Subscription with the two header values the gateway wrote. It sends each
  handshake, heartbeat and `id-only` event notification, as your system posted it, to the
  provider on `pas-subscription-signal` (evolving), and carries the provider's endpoint's answer
  back. The leg names no patient on either side.
- **Added (payer, a network rule at every conformance level):** a notification without your
  gateway's credential for its address is refused `401` (`authentication`), before its body is
  read; one that is not a notification of the PAS topic `400` (`routing`); a no-content
  notification outside the PAS topic's closed notification shape `403` (`authority`). Nothing is
  sent. A notification that carries content (a `full-resource` event) goes on
  `pas-subscription-notify` instead, held to that leg's rules.
- **Added (provider, with `PROVIDER_PAS_SUBSCRIPTION`):** from shn-gateway v1.16.0, set
  `PROVIDER_PAS_SUBSCRIPTION=1`, with `PROVIDER_DAVINCI_INGRESS` and
  `PROVIDER_DAVINCI_INGRESS_BASE_URL`, and your gateway takes a payer's PAS notifications, from
  that setting alone, and delivers each to the endpoint your system wrote into its Subscription, with
  the header values your system wrote there and no credential of the network's, byte for byte as
  the payer's system sent it. Unset, your gateway takes none, and the Hub routes none to it; one
  that reaches it anyway is refused `422` (`routing`). `1` or `true` sets it, and `0`, `false`
  or no value leaves it unset; your gateway refuses to start with any other value (`gateway:
  PROVIDER_PAS_SUBSCRIPTION must be 1 or true to set it, …`). Your gateway refuses to start with
  the setting but without the Da Vinci ingress and its base (`gateway: PROVIDER_PAS_SUBSCRIPTION
  set requires PROVIDER_DAVINCI_INGRESS and PROVIDER_DAVINCI_INGRESS_BASE_URL: …`): a notified
  decision's documentation address is written under that base, as `PROVIDER_CDEX_TASK_URL`
  requires the same for a payer's attachment request. A payer gateway refuses to start with it
  set to `1` or `true`.
- **Added (provider, a network rule at every conformance level):** sealed values that do not open
  for this provider, payer and topic are refused `403` (`authority`); an endpoint that is not an
  absolute `https` URL `422`; a message that is not a no-content notification of the PAS topic
  `403`; a notification outside its closed shape `403`; an endpoint answer that is FHIR other than
  an `OperationOutcome` holding no resource or the acknowledgement a FHIR server gives the
  transaction a notification is delivered as, `502` (`authority`). Nothing is delivered.

## Provider-data evidence past the gateway's own carrying limits is refused under a named rule (v1.16.0)

- **Changed (provider's gateway, provider-data origination, every conformance level):** a
  record your system of record answers, which a PAS submission, update or resumed claim update
  carries as evidence, is refused `502 PAS evidence <type>/<id> read from the provider's system
  is past the gateway's own carrying limits: it <limit>; the request cannot be sent until that
  record changes` when it is past those limits, with no `Retry-After`. `<limit>` is one of:
  - `nests deeper than the request graph's 64 levels`;
  - `nests deeper than 64 levels as the request carries it`;
  - `holds more than 1,000,000 JSON tokens as the request carries it`;
  - `is larger than 16 MiB as the request carries it`;
  - `takes the request past its 8 MiB bound`, `takes the request past its 4096 references`,
    `takes the request past its 256 resources` or `takes the request past the relay's limits:
    the request holds more than 1,000,000 JSON tokens`, for a record that, with the records
    read before it, takes the request past that bound. Each record can be within the relay's
    limits while the request as a whole is not.

  Earlier releases refused each `502 PAS evidence linkage failed`, naming neither the record
  nor the limit. Records within the per-record limits that together took the request past the
  relay's token limit passed this check, and the request then failed later in the gateway's own
  build. No PAS claim is sent, as before.
- **Changed (exchange record):** that refusal is recorded with rule `fidelity` at stage
  `build`, the fidelity of your gateway's own build. Earlier releases recorded it under no
  named rule (`other`). Alerts or scripts that read the rule see `fidelity` where they saw
  `other`.
- **Documentation (`STABILITY.md`):** "What the gateway cannot carry or edit" (its "Carrying
  limits") states the rule these answers follow:
  - what cannot be carried is content the caller sent, or a peer's message: a `4xx` (E-14's
    `422` stands);
  - it is what your gateway read from your own system: `502`, recorded on the fidelity of the
    build, with no `Retry-After`.
- **Go API (`engine/relay`):** `(*LimitError).Limit`, which names the relay limit a body passed
  in words a refusal can carry, such as `nests deeper than 64 levels`.

## A payer's gateway carries a provider's Subscription to the PAS topic (v1.16.0)

- **Added (payer, with `PAYER_DAVINCI_SUBSCRIPTION_SCOPE`):** from shn-gateway v1.16.0, your
  gateway takes a provider's topic Subscription to the PAS topic (`pas-subscription-subscribe`,
  evolving) and carries it to your system's own Subscription endpoint, at your PAS base: its
  create, read and vread, update, delete, search by `url`, the pages of that search and the
  instance `$status`. The leg names no patient on either side. Your gateway declares it from the
  setting alone, and requires the Da Vinci ingress and its base, your Da Vinci base and your
  token endpoint; a gateway that does not take it answers it `422` (`routing`), and the Hub
  routes none to it.
- **Added (payer):** a create's or an update's channel is re-keyed to your gateway's
  notification address for the provider, under `PAYER_DAVINCI_INGRESS_BASE_URL`, with your
  gateway's credential for that address (E-19), and a search's `url` to that address (E-21), as a
  payer's on the HRex Task topic is at a provider. The forward names the provider in no header of
  the network's.
- **Added (payer, a network rule at every conformance level):** a Subscription's
  `org-identifier` must name only identifiers the network attests for the provider that sends
  it (an NPI today): a `system|value` must equal one, and a value with no system must equal the
  value of one. Any other is refused `403` (`authority`), and nothing reaches your system. A
  value is never rewritten.
- **Added (payer):** a Subscription that reaches a system that does not serve Subscription is
  carried to it, and that system's own answer goes back as sent. At startup your gateway reads
  your system's CapabilityStatement as a signal for you alone: where it declares no
  `Subscription`, or cannot be read, the gateway logs a warning and raises the observer event
  `pas.subscription-unsupported` (evolving). That read changes nothing your gateway declares or
  carries.
- **Changed (payer, a network rule at every conformance level):** an endpoint your system writes
  into its Subscription to a provider's CDex Tasks, or a notification is delivered to, that is a
  registered gateway's PAS notification address (`/notify/pas/…`) is now read as the network's
  own address, as one under `/notify/cdex-task/` already was, and refused on routing: a
  subscriber's endpoint must be its own system's, never another notification address of the
  network.

## A federated query's closed Task is declined as the facility, not refused by the network (v1.16.0)

- **Changed (facility's gateway, the federated query `federated-query`):** a request `Task`
  whose status does not allow it to be fulfilled (such as `cancelled` or `completed`) is the
  facility's own decision: your gateway builds the fulfillment as your facility, so it answers
  as a FHIR server answers a change its business rules do not allow. The answer is `422` with an
  `OperationOutcome` whose one issue has `severity` `error` and `code` `business-rule`, and whose
  `diagnostics` name the `Task`'s status (such as `the Task's status (cancelled) does not allow
  it to be fulfilled`), with no `Retry-After`, the same at every conformance level. It comes
  after the network's refusals of the request itself (consent, the patient's binding, a request
  that reads two ways, the request's shape); signed content bears only on an edit, and a decline
  makes none, so a signed `Task` that is closed is declined too. Earlier
  releases refused it `422 federated query refused: the request Task's status does not allow
  fulfillment`, written as your gateway's own refusal (issue `code` `not-supported`).
- **Changed (exchange record):** that answer is recorded as your facility's own error answer:
  `outcome` `upstream-error`, status `422`, `answerOwnership` `authored`, `answerBuilder`
  `cdex-decline`, and no `refusal`. Earlier releases recorded it `refused`, rule `other`,
  `answerBuilder` `gateway-refusal`. A requester's gateway that negotiated no message frame
  receives instead the gateway's existing refusal for such a requester, as for every
  participant's error answer.
- **Added (Go API):** `relay.BuilderCDexDecline`, the builder of that answer, admitted only on
  the federated query's error answer.

## The evaluation smokes copy your bundle only where TMPDIR says (v1.16.0)

- **Changed (evaluation bundle, `deploy/eval/smoke.sh` and `deploy/eval/payer/smoke.sh`):** each
  smoke copies the registration bundle you give it, private keys included, into a new directory
  under `TMPDIR` (or `/tmp` when it is unset), mode `0700`, and removes it on exit. Earlier
  releases made that directory with a bare `mktemp -d`, which on macOS ignores `TMPDIR` and
  creates it under the per-user `/var/folders/…/T`, on the system disk, so a run pointed at a RAM
  disk or an encrypted scratch volume still copied the keys there. The discovery document each
  smoke reads now goes in the same directory.
- **Added (evaluation bundle):** `SHN_EVAL_KEYS_VOLUME`, unset by default. Set it to the mount
  point of the volume your keys must stay on (such as `/Volumes/<your RAM disk>`), and point
  `TMPDIR` at a directory on it: each smoke then refuses before copying anything unless its work
  directory and your bundle both resolve, through any symbolic link, to that volume as `df`
  reports it, so a detached volume or a stray `TMPDIR` stops the run rather than writing the keys
  elsewhere. `deploy/eval/workdir.sh` holds the check.
- **Note (evaluation bundle):** the two smokes are SHN's own checks of the evaluation bundle. They
  run from SHN's source tree, and this module cannot run them as published yet: each starts from
  paths outside the module's own layout.

## A requester binding record sent again goes on a new connection (v1.16.0)

- **Changed (every role, at every conformance level):** a requester binding record that the Hub
  answered with a `503` carrying `X-SHN-Delivered: no` is still sent again once, the same request
  byte for byte, after the Hub's `Retry-After` bounded to 1 to 3 s and within the report's 10 s.
  That second send now goes on a new connection of its own. While a Hub instance starts, it can be
  reached inside the network beside a ready one, and a kept-alive connection that reached it
  would reach it again.
  - **Which clients:** a client whose base transport is Go's `*http.Transport`, as the released
    gateway's is. With any other transport (a program that embeds the engine with its own), the
    record is sent again on the client's own connections, as in earlier releases, which may reach
    the same instance.
- **Added (access line):** `requesterBinding.resentConnection`, with `resent`: `new` or `pooled`,
  the connection the second send went on.

## A call a starting Hub or Authorization Framework instance refused is sent again on a new connection (v1.16.0)

- **Changed (every role, at every conformance level):** when a Hub or Authorization Framework
  instance that has not yet read the network's membership refuses a leg's call, your gateway
  sends the call again, at most twice. The refusal is status `503` with `X-SHN-Delivered: no`
  and an `error` of exactly `registry not yet loaded`. Each retry goes on a new connection, with
  a fresh holder assertion, 250 ms and then 500 ms after the refusal: the Hub's leg within its
  own deadline and with the same sealed envelope, the authorize call within the call your
  gateway is answering. `X-SHN-Delivered: no` is the
  instance's statement that it read, decided, recorded and forwarded nothing, so sending the
  call again cannot act twice.
  - **Why a new connection:** while an instance starts, it can be reached inside the network
    beside a ready one, and a kept-alive connection that reached it would reach it again.
  - **Nothing else is sent again for this:** not a `503` without that header or with another
    `error`, nor a `502`, `504`, `429` or a failed connection.
  - **Refused every time:** the leg is answered and recorded as in earlier releases, the Hub's
    `503` as `routing` with its `Retry-After`, the Framework's as the authorization service not
    reached.
  - **Which clients retry:** only a client whose base transport is Go's `*http.Transport`, as the
    released gateway's is, since that is the only kind your gateway can make open a new
    connection. A program that embeds the engine with a transport of its own gets no retry.
- **Added (monitoring):** `shn.gateway.network.retries` (EMF `NetworkRetry`) counts each retry,
  by service (`hub`, `authz`) and result (`answered`, `refused`, `failed`). Each retry also
  writes one log line with the service, which retry it is and the leg's correlation id.

## A federated query's Task the fulfillment cannot extend is refused under a named rule (v1.16.0)

- **Changed (facility's gateway, the federated query `federated-query`):** a request `Task` that
  names `contained` or `output` only in another case (such as `Output` or `CONTAINED`), which
  the fulfillment's own member would repeat, is refused `422 federated query refused: the
  request Task names a member the fulfillment writes (contained, output) in another case`, at
  every conformance level, before the fulfillment is built. Earlier releases answered it `500`
  (`build cdex result failed`), or refused it first for its status or its signed content.
- **Changed (facility's gateway, the federated query `federated-query`):** a request `Task`
  past the gateway's own limits on a body it sends (nesting depth, tokens or size) is refused
  `422 federated query refused: the request Task is past the gateway's own limits for building
  a fulfillment`, at every conformance level. Earlier releases refused it `422 federated query
  refused: the request is not one well-formed Task`.
- **Changed (exchange record):** `422 federated query refused: the request is not one
  well-formed Task` is recorded with rule `integrity` when the request repeats a member name
  (exactly, or equal under case folding) or is not one JSON document, and with rule `fidelity`
  at stage `build` (the fidelity of your gateway's own edit) when its root is not a `Task` (its
  `resourceType` named exactly) or its `contained` or `output` is not an array. Earlier
  releases recorded each under no named rule (`other`). The two refusals above are recorded
  with rule `fidelity` at stage `build`.

## A federated query's Task is judged signed by the rule every edit is held to (v1.15.0)

- **Changed (facility's gateway, the federated query `federated-query`):** before it sends a
  CDex fulfillment, your gateway also asks whether a signature covers what the fulfillment
  changes, by the rule it holds every edit it makes to: the request `Task` (a signature that
  covers it as a whole, found as FHIR R4 places it, or a signed `Provenance` in the `Task` or among your system's
  records that targets it), and the records `Bundle` when the fulfillment writes its `id`. It
  refuses what that rule reads as signed even where the fulfillment's own reading finds no
  signature: such as a `Signature` at a place R4 types `Signature` (an extension's or a `Task`
  input's `valueSignature`) that lacks a member R4 requires, or a signed `Provenance` whose
  `resourceType`, `target` or `reference`, or the `id` of the `Task` it targets, is named in
  another case. It is refused `422 federated query refused: the request Task carries signed
  content, which a fulfillment cannot extend`, at every conformance level, where earlier
  releases sent the fulfillment.
- **Changed (exchange record):** that `422`, and the same `422` for a `Task` the fulfillment's
  own reading finds signed, is recorded with rule `fidelity` at stage `build` (the fidelity of
  your gateway's own edit); earlier releases recorded the latter under no named rule (`other`).
- **Added (Go API):** `relay.(*Document).SignedCarrier` names the signature that covers a value
  as a whole, by the rule `relay.Apply` refuses an edit of signed content by, or nothing.

## A signed Provenance's targets are read under their members' names in any case (v1.15.0)

- **Changed (every role, the coverage of your gateway's own edits):** in finding what a signature
  in a message covers before your gateway edits it, your gateway reads the members that say what a
  signed Provenance covers by their names in any case, as it reads the signature itself: the
  Provenance's `target` and each target's `reference`, and, in resolving a reference, a resource's
  `id`, a Bundle entry's `fullUrl` and `resource`, and a `contained` array (such as `Target`, `ID`
  or `Contained`). Earlier releases read them by their exact names only, so an edit your gateway
  made in a resource a target named only through one named in another case was made and disclosed
  without naming that Provenance's signature. That edit is refused as signed content (or, for
  an edit made even on signed content, disclosed naming `Provenance.signature`). An object whose
  `resourceType` is named in another case is read both ways: a signature in it is read by its
  required members and covers the resource enclosing it, and the object is also the
  resource it names, which a target may name and which, as a Bundle or a Provenance with its own
  signature, covers what that signature covers.

## The gateway builds on shn-sdk v1.13.0 (v1.15.0)

- **Changed:** the gateway pins shn-sdk v1.13.0.
- **Changed (facility's gateway, the federated query `federated-query`):** when it builds a CDex
  fulfillment, your gateway reads a signature's member names in any case (such as `Signature` or
  `SIGNATURE`): a `Signature` element found by its shape (`type`, `when` or `_when`, and `who`) in
  the request `Task`, and a `Provenance`'s own `signature` member, for a `Provenance` in the
  request `Task` that targets it or in your system's records that targets the `Task`, or, where
  the request `Task` already uses the records `Bundle`'s `id` so the fulfillment gives it another,
  in your system's records that targets the records `Bundle`. Such content is now refused `422
  federated query refused: the request Task carries signed content, which a fulfillment cannot
  extend`, where earlier releases could read it as unsigned and extend the `Task`.

## E-14 reads the facility's Provenance signature under its name in any case (v1.15.0)

- **Changed (provider's gateway, the claim update `pas-claim-update`):** when the facility's
  Provenance that attributes a report is signed under its own signature member named in another
  case (such as `Signature` or `SIGNATURE`), your gateway now refuses to re-point the report's
  subject (E-14) with `422 signed content cannot be edited (E-14, Provenance.signature)`, as it
  does for `signature`. Earlier releases re-pointed it as if the report were unsigned.
- **Added (Go API):** `relay.OwnSignatureMember` reports whether a member is a Bundle's or a
  Provenance's own signature, its name read in any case.

## A contained Provenance's `#` target covers the resource that contains it (v1.15.0)

- **Changed (every role, the coverage of your gateway's own edits):** in finding what a signature
  in a message covers before your gateway edits it, a Provenance that a resource contains, with
  its own signature and a target `#` (FHIR R4's reference to the resource containing it), covers
  that resource. Earlier releases read `#` as naming nothing, so such a Provenance covered
  only itself, and an edit your gateway made in the resource containing it was made and disclosed
  without naming that Provenance's signature. That edit is refused as signed content (or, for
  an edit made even on signed content, disclosed naming `Provenance.signature`). A `#` target in a
  Provenance that is not contained names nothing.

## A Bundle's or a Provenance's own signature is read under its name in any case (v1.15.0)

- **Changed (every role, the coverage of your gateway's own edits):** in finding what a signature
  in a message covers before your gateway edits it, your gateway reads a Bundle's or a
  Provenance's own signature in that message under its member's name in any case (such as
  `SIGNATURE`), as `Bundle.signature` or `Provenance.signature`. Earlier releases read one named
  in another case as a `Signature` in that resource only when its `type`, `when` and `who` were
  each named exactly (a refusal or disclosure named `Signature in Bundle` or `Signature in
  Provenance`, and a Provenance's covered only the Provenance itself), and otherwise read no
  signature there. So an edit your gateway makes in such a Bundle, in such a Provenance, or in a
  resource such a Provenance in the same message targets, which earlier releases made and
  disclosed with no signature named, or naming only `Signature in Provenance`, is now refused as
  signed content (or, for an edit made even on signed content, disclosed naming
  `Bundle.signature` or `Provenance.signature`).

## A provider's Subscription leg: an empty page of another payer's search, documented (v1.15.0)

- **Documented (provider):** on `cdex-task-subscribe`, a page that holds no Subscription is
  delivered without the ownership test, with its `total` and its links as your system wrote
  them. A payer holding another payer's page id learns that search's `total` and, if your system
  writes the search's `url` into a page's links, the other payer's notification address (its
  identity, key id and sealed endpoint value; never its endpoint or headers) and that search's
  other parameters. The address cannot be used to subscribe, search or notify as that payer.
  Keep your system's page ids random if the count matters to you. This is accepted, as closest
  to a direct connection.
- **Unchanged:** the gateway's behaviour; this documents what shn-gateway v1.15.0 does.

## A signature in a message is found by its place, as FHIR R4 types it (v1.15.0)

- **Changed (every role, the coverage of your gateway's own edits):** your gateway finds a `Signature` element in a message by
  the type FHIR R4 gives its place: at any place R4 types `Signature` (such as
  `Contract.signer.signature`, a Task input's or a Parameters parameter's `valueSignature`, an
  extension's `valueSignature` at any depth), the member names on its path read in any case. An
  object at a place R4 types as something else (an element of another type) does not mark its
  resource as signed because it has a `Signature`'s members (`type`, `when`, `who`): an edit
  there is made and disclosed with no signature named, where earlier releases refused it or named
  a signature. One exception: a facility's gateway refuses a CDex fulfillment of a request `Task`
  that holds such an object anywhere, or one that writes the `id` of a records `Bundle` holding such
  an object outside its entries' resources, because the fulfillment's own reading finds a
  `Signature` by its shape. Where no R4 type describes a place (outside any resource, in a resource whose type is
  not an R4 resource type, in a member R4 does not define there, or a value of another kind than
  its place's type), an object with those members is read as a signature.
- **Changed (every role, the coverage of your gateway's own edits):** your gateway also reads as a `Signature` an object at
  a place R4 types `Signature` that lacks a member R4 requires (among them a Bundle's or a
  Provenance's own signature named in another case; one named `signature` was read as one
  before too), and, where no R4 type describes the place, an object whose `Signature` members
  (`type`, `when`, `who`) are named in another case. So an edit your gateway makes in a
  resource holding one is refused as signed content (or, for an edit made even on signed
  content, disclosed naming the signature), where earlier releases made and disclosed it with no
  signature named.
- **Changed (every role, the coverage of your gateway's own edits):** a signed-content refusal or disclosure names a resource's
  type in its carrier (`Signature in <type>`) only when that is an R4 resource type, and
  `Signature` otherwise, so a message names at most one such carrier per R4 resource type,
  beside `Bundle.signature`, `Provenance.signature` and `Signature`.

## E-20's row states how a search answer's link `url` is restored (v1.15.0)

- **Fixed (Go API):** in package `pa/paedits`, the E-20 row (`subscription-endpoint-restore`)
  states the rule the gateway follows. Its `Precondition` said a link's `url` was
  restored only from a Subscription in the same answer. It now says that each address the `url`
  names leads to your endpoint either from the search your gateway framed (on the answer to a
  search by `url`, whatever Subscriptions the answer holds) or from a Subscription restored in
  the same answer, all to that one endpoint. It also says that any `url` parameter, with or
  without a modifier, that names a notification address or cannot be read and is not restored is
  carried as written and recorded. Its `Authority` names the search your gateway framed as the
  source of a search's link.
- **Documented (payer):** the E-20 paragraph of `docs/CONFIGURATION.md` states the same rule:
  each address a link's `url` names leads to your endpoint, from your search (on the answer to a
  search by `url`) or from a restored Subscription, all to that one endpoint.
- **Unchanged:** the gateway's behaviour.

## A provider's Subscription leg: a known metadata-only limit, and update-as-create, documented (v1.15.0)

- **Documented (provider):** on `cdex-task-subscribe`, a payer can tell an id that holds another
  payer's Subscription (the network's `404`) from one that holds none (your system's own `404` or
  `410`, carried as sent). If your system assigns Subscription ids in sequence, a payer can count
  other payers' Subscriptions, see them appear and disappear, and count their versions, and
  learns nothing of their content. Assign ids that are not sequential if that count matters to
  you. An update of an id that holds no Subscription gets every check a create gets and is sent
  as a create is (E-19), at the payer's id, as intended.
- **Unchanged:** the gateway's behaviour; this documents what shn-gateway v1.15.0 does.

## A provider's gateway serves PAS at each payer's base (v1.15.0)

- **Added (provider, with the Da Vinci ingress):** from shn-gateway v1.15.0, each registered
  payer has a base on your gateway, `{PROVIDER_DAVINCI_INGRESS_BASE_URL}/pas/payer/{payer}`,
  named by the payer's participant id. Your EHR configures it as that payer's base, as it would
  the payer's own base in a direct integration. `POST {base}/Claim/$submit` and
  `POST {base}/Claim/$inquire` are served on the plain base's routes (`pas`, `pas-inquire`) and
  legs, with the same checks, amendments and answers, and go to the payer the base names
  whatever the request's Coverage names. `GET {base}/.well-known/smart-configuration` is the
  plain base's SMART configuration. The base has no CapabilityStatement:
  `GET {base}/metadata` is answered `404`.
- **Added (provider):** a request at a payer's base is carried to the base's payer as sent.
  A Coverage your payer directory resolves to another registered payer is noted once as the
  observer event `pas.payer-differs` (evolving); one the gateway cannot resolve to a registered
  payer, with no payer directory set or for what the Coverage names, as `pas.payer-unresolved`
  (evolving). Neither carries a payer or member identifier, or refuses. At the plain base a
  Coverage naming no payer the gateway can resolve is refused `422`.
  `CONFORMANCE_TOLERATE_PEERS` applies to the base's payer, whose answer it is: by the
  identifier the Coverage names when that is the base's payer, and otherwise by the payer
  identifiers the base's payer registered.
- **Added (provider):** at every conformance level, a payer's base that names no registered
  payer is refused `404` with an OperationOutcome, on `routing`, before the request's content is
  otherwise checked and before anything is sent. Only what every request at the plain base meets
  first comes before it: the caller's authentication (`401`, or `503` when your gateway cannot
  check it), the body's size, coding and reading (`413` over the network's limit, `415`, `400`),
  and the `SHN-Builder` header and the builder it names (your own system must not send one; a
  module client must, once, naming a builder of its module for the request's leg, for which a
  `$submit`'s Claim is read only to tell a submission from an amendment). Its SMART
  configuration is answered `404` too, with no OperationOutcome and no record, as at a payer
  gateway's CDex base for an unknown provider.
- **Added (provider):** a Subscription names no payer, so the plain base cannot route one.
  Before anything is sent, at every conformance level, `POST /Subscription` is refused `422`,
  and `GET /Subscription`, `GET` below it (a read, vread, history or instance `$status` among
  them), and `PUT`, `PATCH` and `DELETE /Subscription/{id}` `404`, each with an OperationOutcome
  naming `/pas/payers`, on `routing`, recorded on the route `pas-subscription` (observer tag
  `pas-subscription-ingress`). These routes are evolving.
- **Added (provider):** `GET /pas/payers` (evolving) lists the registered payers whose bases take
  a Subscription, in participant id order, each with its participant id, the payer identifiers
  it registered and its base:
  `{"payers":[{"participant":"…","payerIdentifiers":[{"system":"…","value":"…"}],"base":"…"}]}`.
  In v1.15.0 no payer's base takes a Subscription, so the list is empty.
- **Upgrade note (provider):** make the routes shn-gateway v1.15.0 adds reachable at the ingress base before your EHR
  uses them. A provider whose own proxy, WAF or load balancer admits only the routes earlier
  releases served must add them.
- **Changed (monitoring):** the HTTP server metric names the ten routes shn-gateway v1.15.0 adds, so its series bound
  rises by fourteen method-route pairs.
- **Added (Go API):** `engine.PASPayersPath`, `engine.RoutePASSubscription`,
  `engine.PASPayerDiffersEvent` and `engine.PASPayerUnresolvedEvent`; the package
  `pa/pasroute`; and `cdexroute.BaseUnder`, the per-participant base rule
  `cdexroute.ProviderBase` and `pasroute.Base` share.
- **Not yet proven live:** the payer's PAS base, the payers' listing and the plain base's
  Subscription refusals are pinned by the gateway's own tests; no network gate sends to them.

## A payer's Subscription search's self link repeats the search, an empty answer's too (v1.14.0)

- **Fixed (payer):** on the answer to your Subscription search by `url` (every Subscription
  search your system makes, the one before a create included), the restore of the provider's
  answer (`subscription-endpoint-restore`, E-20) writes a link's `url` search parameter back to
  the endpoint your system searched by whenever each address it names is a notification address
  for you and the topic whose key id and sealed value are one your gateway sealed that search's
  endpoint to, whatever Subscriptions the answer holds. Before, it did so only when the answer
  carried a Subscription of yours restored from that address, so an empty answer's `self` link,
  and during a key rotation's overlap a link naming both keys' addresses, kept the provider
  gateway's address, and following it was refused on routing: `422` for an empty answer's link,
  `400` for a link naming both keys' addresses. Your gateway's core holds a link restored from
  your search to that search: the endpoint and sealed values it checks against come from the
  request your gateway framed, never from the provider's answer. A page fetch, a request with no
  `url`, keeps the rule that reads the answer's own restored Subscriptions.
- **Added (payer):** `E-20:link-url-not-restored` in the access line's `editsNotMade`: a link
  whose `url` search parameter names a notification address, or cannot be read, and that neither
  your search nor a Subscription restored in the same answer restores, keeps the provider's
  value. That includes a link outside the base the provider's gateway states, a relative or
  non-`http` link, and a link under no stated base. A link whose `url` parameter names no
  notification address keeps that parameter as sent (the link itself is re-keyed to your base
  when it is under the base the provider's gateway states) and is not recorded; an entry's
  `fullUrl` is never recorded under this value.
- **Added (Go API):** `subscription.Search`, `subscription.RestoreSearch`,
  `subscription.RestoreSearchEdits` and `subscription.NotMadeLinkURL`;
  `relay.SubscriptionRestoreInputs` and `relay.Change.Restore`, the search E-20's core check of a
  restored link reads; `engine.EditNotMadeRestoreLinkURL`.
- **Not yet proven live:** following a restored link against a provider's live FHIR server; the
  fix is pinned by the gateway's own tests against a stand-in for the provider's FHIR server.

## A provider's CDex Task notifications reach the payer's own endpoint (v1.13.0)

- **Added (provider):** with `PROVIDER_CDEX_SUBSCRIPTION_SCOPE` set, your gateway mounts the
  notification route your system posts each notification of the HRex Task topic to: `POST
  [PROVIDER_DAVINCI_INGRESS_BASE_URL]/notify/cdex-task/<payer>/<key id>/<sealed>`, the address
  your gateway wrote into the payer's Subscription, with the two `channel.header` values it wrote
  there (`Authorization` and `X-SHN-Channel`). Each handshake, heartbeat and `id-only` event
  notification is sent to that payer on the leg `cdex-task-signal` (in the evolving tier,
  naming no patient on either side), as your system posted it, with your FHIR base stated beside
  it. Your system gets the payer endpoint's own answer, or a refusal. A retry is a new
  notification, never refused as a replay. Each refusal is a network rule at every conformance
  level, nothing sent: a missing, repeated or unverified credential or `X-SHN-Channel`, or an
  address your gateway never writes, a query on it included (`401`, authentication, checked
  before the body is read, so an unauthenticated body is never read up to the limit); a body that, judged by its
  structure, is not a notification of the HRex Task topic (`400`, routing); a notification that
  carries a resource at any place, any object in it but the Bundle and its SubscriptionStatus
  being a resource (`403`, authority); a `notification-event` part named `additional-context`,
  which the topic does not declare (`403`, authority); an `http` or `https` address, or a
  network-path reference (`//`), at one of E-17's places below that is not an absolute URL naming
  its server plainly, the same server to every URL reader (no userinfo, a plain ASCII host or a
  canonical IP address, no trailing dot, no port with a leading zero, no backslash, tab, line
  break or surrounding space), which the payer's gateway could not re-key one way only (`422`,
  routing).
- **Added (payer):** your gateway takes `cdex-task-signal` with no setting, and delivers each
  notification by `POST` to the `channel.endpoint` your system wrote into its Subscription, with
  the `channel.header` values your system wrote and no credential of the network's, by the rules
  of every forward to your own system. Before delivering, it refuses, at every conformance
  level: sealed values that do not open for the provider that sent them (`403`, authority); an
  endpoint that fails the delivery rule (`422`); a message that carries content or an
  `additional-context` part (`403`, authority); an address at one of E-17's places that no URL
  reader reads one way only (`422`, routing); a header value that is not an HTTP field (`422`, never naming the value). Your
  endpoint's answer is carried back at every status, once it holds no resource but an
  OperationOutcome's own (`502`, authority, otherwise).
- **Added (payer):** registered edit `cdex-task-notification-address-rekey` (E-17) writes each
  address into the provider's FHIR server that a notification names (the Bundle's `link` `url`s,
  the `subscription` and `focus` references, each entry's `request.url` and `response.location`
  (an entry carries no `link`), and each `fullUrl` that is not a `urn:uuid`; identity members
  such as `meta.profile`, `implicitRules`, `meta.source` and a coding's `system` name rather than
  locate, and are carried as sent),
  under the base the provider's gateway states, at your base for that provider, where your
  system reads the Task: your base, then the address's path below the provider's base as written,
  percent-encoding kept, then its query. It is named in `X-SHN-Edited`. An address on another
  server is carried as sent, and the access line's `editsNotMade` says why (`E-17:no-stated-base`,
  `E-17:not-under-base`, `E-17:no-provider-base`). A notification it cannot read one way only at
  those places is refused, on the fidelity of its own edit: `400` by the provider's gateway,
  `502` by the payer's, nothing sent or delivered.
- **Added (both roles): the closed notification shape.** Both gateways hold a notification to
  the closed shape an instance `$status` answer is held to, as a `history` Bundle: the
  SubscriptionStatus first, each later entry carrying no resource, no extension and no signature
  anywhere, each `focus` a Task, no `additional-context`, and no reference but the subscription's
  and each focus's. Outside it, `403` by the provider's gateway and `502` by the payer's, on
  authority. A provider that signs its notifications cannot use this leg yet. E-17 is in the
  signed-content exempt set (`STABILITY.md`), but is never made on signed content here.
- **Added (both roles):** an address into the provider's own server, at one of E-17's places,
  that is not under its FHIR base (a fragment, a dot segment, or a path outside the base, escaped
  or not) is refused `422` on routing at both gateways: the payer's gateway could not write it at
  its own base. An address on another server is carried and recorded.
- **Added (every role):** `statedBase` is a request-frame header on a signal leg's
  request, and your gateway refuses `400` a request on any other leg whose frame names it, as it
  refuses a topic Subscription's other frame headers there.
- **Added (Go API):** `engine.Config.SubscriptionNotificationClient`, the client a payer's
  gateway delivers notifications with; nil is a client with the default transport.
- **Added (payer):** your gateway refuses a Subscription create or update whose `channel.header`
  holds a value it could never present to your endpoint as an HTTP field (`name: value`): `422`,
  the fidelity of its own edit (`E-18:not-sealable`), before anything is sealed or sent, the
  value never named.
- **Added (payer):** the restore of a provider's answer to your Subscription interactions
  (`subscription-endpoint-restore`, E-20) re-keys a search entry's `fullUrl` or a paging link only
  when its path below the provider's base holds no `.` or `..` segment, raw or percent-encoded,
  and no segment that decodes to one holding `/` or `\`; such an address could resolve above your
  base for the provider, and is carried as sent.
- **Not yet proven live:** a CDex Task notification end to end against a provider system that
  serves the HRex Task topic; none is available to run it against yet.

## A gateway checks the edits it makes to a peer's message in time near linear in its size (v1.13.0)

- **Fixed (every role, all legs):** a gateway's checks of the edits it makes to a peer's message
  now take time roughly proportional to the message's size.

## A payer's system subscribes to a provider's Tasks' changes through its gateway (v1.13.0)

- **Before you upgrade (payer, to subscribe):** register a Subscription scope for your
  ingress client beside its Task scopes (for example `system/Subscription.cruds`), and ask for
  it in the token. A client registered only for Task scopes is refused `403
  insufficient_scope` at the Subscription routes and admitted at its Task routes.
- **Added (payer):** your gateway serves your system's topic Subscription to the changes of the
  Tasks it created at a provider (`cdex-task-subscribe`, in the evolving tier) at that
  provider's base on the gateway, `{PAYER_DAVINCI_INGRESS_BASE_URL}/cdex/provider/{provider}`:
  the create (`POST Subscription`), the read (`GET Subscription/{id}`), the vread, the update
  (`PUT Subscription/{id}`), the delete (`DELETE Subscription/{id}`), the instance `$status`, a
  search by `url` (`GET Subscription?url=…`) and the search's pages at the links its answer names,
  each admitted on a bearer whose `system/Subscription` scope permits the interaction (create,
  read, update, delete or search, in SMART's spellings; a scope with a query permits nothing). A
  misspelled Subscription scope stops the gateway at start. Each provider's base's SMART
  configuration advertises each Subscription scope a registered client lists, and its
  CapabilityStatement declares `Subscription` (exactly the search parameters `url`, `status` and
  `_id`, and `$status`) only when that provider takes the leg.
- **Added (payer):** three registered edits on that leg. `subscription-header-seal` (E-18)
  seals a create's or update's channel: `channel.endpoint` and `channel.header` are removed from
  the body sent and travel only sealed, under a key only your gateway holds, so neither your
  endpoint nor your header values cross the network in clear. `subscription-endpoint-restore`
  (E-20) writes your own endpoint and headers back into each Subscription of yours the answer
  carries (one whose address ends in a notification address for you and the topic, and whose
  seals open for the provider that answered), and the provider's search entries and paging links
  at your base, a paging link's `url` restored to your own endpoint, when each address it names
  was one of the answer's Subscriptions it restored, so that following it repeats your search. `subscription-location-rekey` (E-23) answers a create or an update with a
  `Location` at your base. E-20 and E-23 are named in `X-SHN-Edited`; the provider's gateway
  names E-18 on its forward. A search's endpoint is sealed too, under both keys during a key
  rotation's overlap, so it finds exactly the Subscriptions you made with it; one sealed under a
  key past the overlap reads back with the provider gateway's address, recorded
  `E-20:key-retired`, and your search does not find it.
- **Added (payer): signed content.** E-18 and E-20 are made even where a signature covers what
  they change, and the answer says so (`subscription-endpoint-restore; signed="<signatures>"`);
  that signature does not verify at the recipient of the edited copy. This is a recorded
  exception to signed content travelling untouched (`STABILITY.md`), for these edits only, each
  at its own place.
- **Added (payer): the subscriber's rules,** each a network rule at every conformance level,
  named in the access line's `rule`, nothing sent: a `PATCH` (`405`, the fidelity of the
  gateway's own edit); an instance `_history`, a type-level `$status`, or a search without `url`
  or with a parameter outside `url`, `status`, `_id`, `_count` and `_elements` (`403`,
  authority); a search whose `url` names more than one endpoint, an interaction or id outside the
  closed set, or a base naming no registered provider (`400`, `404` or `422`, routing); a body on
  an interaction that carries none (`400`, integrity); a `channel.endpoint` that is not an
  absolute `https` URL with no userinfo or fragment (`422`, integrity) or that is itself a
  notification address (`422`, routing), as is a search whose `url` is one; a body that is FHIR
  JSON or XML of another resource
  type, or a Subscription holding a resource (`403`, authority), the body judged by its structure
  and never its `Content-Type`, as the provider's gateway judges it; and a Subscription the gateway
  cannot read or seal, FHIR XML among them (`415` or `400`, the fidelity of its own edit, with why
  E-18 was not made in `editsNotMade`).
  At the plain base, `POST /Subscription` is refused `422` and `GET /Subscription[/…]` `404`,
  each naming `/cdex/providers`, on routing.
- **Changed (Go API):** `relay.HeaderEdited` takes a payload with registered body edits as well
  as one relayed exactly, keeping its edits and the signatures they changed, so one answer can
  carry a body edit and a header edit; a payload with a header edit, a query edit or a builder is
  refused.
- **Added (Go API):** in package `pa/subscription`, `Restore` and `RestoreEdits`, which recognize
  a notification address by its tail (`ParseAddressTail`) and restore it only when its seals open
  for the binding naming the notifier that answered.

## A provider's gateway serves a payer's Subscription to its Tasks' changes (v1.13.0)

- **Added (provider, optional):** `PROVIDER_CDEX_SUBSCRIPTION_SCOPE`. Set beside
  `PROVIDER_CDEX_TASK_URL`, your gateway takes a payer's topic Subscription to the changes of
  the Tasks it created at your system (`cdex-task-subscribe`, in the evolving tier), declares
  it, and serves its create, read, vread, update, delete, search by `url`, the search's pages
  and the instance `$status` at your Subscription endpoint, at the FHIR base your Task endpoint
  is under, with its own token asked for that scope. Unset, the gateway takes no Subscription and declares none. The gateway does
  not start when the scope is set on another role, without the Task endpoint, with a Task
  endpoint whose path does not end in the segment `Task` (or with a query, fragment or dot
  segment), or without `PROVIDER_DAVINCI_INGRESS` and `PROVIDER_DAVINCI_INGRESS_BASE_URL`
  (`docs/CONFIGURATION.md`, "Take a payer's Subscription to its Tasks' changes"). The payer's gateway
  serves the leg's other half, and both gateways carry the notifications.
- **Added (provider):** two registered edits on that leg's forward to your system.
  `subscription-endpoint-rekey` (E-19) writes your gateway's notification address into a
  Subscription's `channel.endpoint` (added when the body states none, as the payer's gateway
  sends the endpoint only sealed; written over one it states), and its credential and the payer's sealed header values
  into `channel.header`, on a create or update; `subscription-url-search-rekey` (E-21) writes
  a search's `url`, that address, from the endpoint the payer's gateway sealed: a search reaches
  your gateway with no `url`. Each is named in `X-SHN-Edited`.
- **Added (provider):** a read's and a vread's `_elements` and `_summary`, and a page's trailing
  `_elements`, are carried to your system as sent. The ownership test reads only
  `channel.endpoint` and its credential, so only an answer whose subset hides the channel is the
  network's `404`; one that hides the criteria or the filter is delivered. An update's and a delete's `If-Match` is carried as the HTTP `If-Match`
  of that request, and refused (`400`) on any other interaction.
- **Added (provider): signed content.** E-19 is made even where a signature covers the
  channel, and the forward says so (`subscription-endpoint-rekey; signed="<signatures>"`); the
  signature then does not verify in your copy. This is a recorded exception to signed
  content travelling untouched (`STABILITY.md`), for this edit only, at the channel only.
- **Added (provider): the leg's rules,** each a network rule at every conformance level: the
  closed Subscription shape and the HRex Task topic's filter, its requester identifiers each
  written `system|value` (`403`), a Subscription that holds
  a resource, contained or as a member's value (`403`: the leg names no patient), an instance's
  `_history` or the type-level `$status` (`403`), a `PATCH` (`405`), any other interaction or
  id outside the closed set (`400`), a Subscription not the payer's (the network's `404`), a
  `2xx` answer that is not the shape of the interaction it answers (`502`: a read is answered
  with a Subscription; a create or update with one, no body or an OperationOutcome; a delete
  with an OperationOutcome or no body; a search or page with a searchset; an instance `$status`
  with a searchset or history Bundle of exactly one SubscriptionStatus naming that
  Subscription, its notification-event's focus a Task and with no additional-context, nothing else in it pointing anywhere; FHIR XML, and a body that is not FHIR, are refused too; a create's or an
  update's that carries another payer's Subscription is the network's `404`), a create or
  update whose body is FHIR JSON of another resource (`403`), and an unreadable Subscription
  (`415` for FHIR XML or another body that is not JSON, `400` otherwise), each named in the access
  line's `rule`, and why E-19 or E-21 was not made in its `editsNotMade`. Your system's own
  answers that are not a `2xx` are carried as sent, except FHIR other than an OperationOutcome
  holding no resource (in XML, one with no `contained` child) (`502`); a proxy's HTML page or
  plain text (a status line such as `404 Not Found` included), and a JSON value holding no
  resource followed by text (`[404] Not Found`, an error object followed by a server's warning in
  HTML), is carried, and a body in UTF-16 or UTF-32 (by its byte order mark, or any NUL
  byte), XML whose DOCTYPE holds an internal subset, XML whose root is named, case-exact, as a
  FHIR R4 resource type outside the FHIR namespace (`<Patient>` in no namespace, another one, or
  under an unbound prefix; not `<html>` or `<patient>`), XML outside the FHIR namespace that holds an element in it (a FHIR `<Patient>` wrapped in an
  `<error>` or a SOAP Body) or declares it where it cannot be read one way only, XML naming one
  attribute twice, with an element named `xmlns`, naming a DTD a reader would fetch other than the
  W3C's HTML and XHTML ones while declaring the FHIR namespace, or declaring an encoding that does
  not read ASCII as ASCII (UTF-7, EBCDIC, ISO-2022-JP; UTF-8, the WHATWG single-byte encodings,
  Shift_JIS, EUC-JP, EUC-KR, GBK, GB18030 and Big5 are read), a JSON object or array that holds a resource, a JSON object or array
  nested past the depth bound, and FHIR JSON after a first JSON value
  (`[{}] [{"resourceType":"Patient"}]`, `1 {"resourceType":"Patient"}`), never are: each is refused wherever a body is judged (a request body holding a
  resource, or FHIR XML of another type, `403`). An XML OperationOutcome passes only with no
  element named `contained`, or as a FHIR resource type, at any depth. Every body is judged by its structure, never the media
  type it is labelled with, so a JSON Subscription labelled otherwise is carried, and a JSON Patient
  labelled `text/plain` is not.
  The network carries no `Prefer` header, so your system answers a create or an update by its
  own default.
- **Added (provider):** on a create's or an update's `2xx`, your gateway frames
  `subscriptionLocation`, the tail of your system's `Location` (`Subscription/<id>` or
  `Subscription/<id>/_history/<vid>`), only when exactly one `Location` lies under your base by
  the segment-boundary match the created Task's `Location` uses, with no query or fragment and
  a FHIR id; otherwise nothing is framed and the answer is delivered. It is framed for
  the payer's gateway alone, and one not carried is named in the access line's
  `answerHeadersNotCarried` (`subscriptionLocation:<why>`). A create's or an update's `2xx`
  that frames none names why in `editsNotMade`: `subscriptionLocation:no-location` (no
  `Location`, or a blank one) or `subscriptionLocation:not-under-base`.
- **Fixed (provider):** the created Task's `Location` with an empty fragment (`…/Task/<id>#`)
  is not under your Task endpoint, as one with any other fragment is not: no `taskLocation` is
  framed for it, and why is recorded (`E-16:location-not-under-base`).
- **Added (every role):** a request frame naming `subscriptionRequest`, `subscriptionEndpoint`,
  `subscriptionChannel` or `If-Match` on any leg but a subscribe leg is refused `400`, on
  message integrity, before the leg's handler runs.
- **Added (every role, optional):** a predecessor directory whose `sign.key` holds a public
  half that is not its seed's is refused at start, as a key that is not one.
- **Added (Go API):** `engine.New` refuses a `Config` whose `Identity.HolderID` differs from
  `HolderID` when `ProviderCDexSubscriptionScope` is set: the notification keys are derived
  under one holder. Without the scope the two are not compared. The gateway app sets both from
  its registered bundle.
- **Added (Go API):** in package `pa/subscription`, `ClassifyBody`, the one structural reading
  of a body every topic's lane shares (`BodyKind`: `BodyEmpty`, `BodyNotFHIR`, `BodyFHIRJSON`,
  `BodyFHIRXML`; `ErrBodyUnreadable`; `FHIRNamespace`), and on it `ReadSubscription`,
  `CheckErrorAnswer` and `Refusal.Unreadable`.
- **Erratum (from v1.16.0):** the request-frame entry above says all four headers are refused
  on any leg but a subscribe leg. In v1.13.0, `subscriptionRequest` and `If-Match` are refused
  on any leg but a subscribe leg; `subscriptionEndpoint` and `subscriptionChannel` on any leg
  but a subscribe or a signal leg; and `statedBase` on any leg but a signal leg. Each is refused
  `400`, on message integrity, before the leg's handler runs.

## The gateway builds on shn-sdk v1.12.0 (v1.13.0)

- **Changed:** the gateway pins shn-sdk v1.12.0.

## A payer's gateway checks the PAS request it receives at its own level (v1.13.0)

- **Changed (payer, `structural` and `strict` only; at `none` and `observe` the request is carried unchecked):** your
  gateway checks a carried PAS request, a `$submit`, an update or an `$inquire`, before
  your system sees it, and never changes a byte of it.
  - A request that declares a profile is checked against what it declares.
  - One that declares none is checked against its line's own request Bundle profile,
    without a version: `profile-pas-request-bundle` on a `$submit` or an update, and
    `profile-pas-inquiry-request-bundle` on an `$inquire`. At PAS 2.1 and 2.2 a `$submit`'s
    or update's request Bundle is read per entry.

  The request is valid when any of its candidate lines accepts it, so a request is never
  refused for the line it was built at. Otherwise a structural defect is refused at both
  levels and a deeper one at `strict`, as `422 {"error":"ingress validation failed"}` with
  the issues (an OperationOutcome on these legs), and your system receives nothing. A
  check that cannot run is refused `500` at `strict` and recorded at `structural`. A code
  the validator cannot check is never refused. Because the profile is unversioned, run a validator lane per line, each
  loading its line's PAS package: a lane that does not hold the profile reads every
  undeclared request as a structural issue. A refusal is your conformance choice at your
  level, never a network rule.
- **Changed (payer, `structural` and `strict` only):** a payer gateway at `structural` or
  `strict` refuses a PAS 2.0 update that carries its prior Claim. shn-sdk's deprecated
  `BuildConformantClaimUpdateBundle` builds that shape at 2.0, so use
  `BuildConformantClaimUpdateBundleExact`.

## A rotation's overlap keeps the replaced signing key (v1.13.0)

- **Added (every role, optional):** `IDENTITY_PREDECESSOR_DIR`, the directory `shn rotate`
  kept your holder's replaced signing key in (`<out>/predecessor`). The gateway reads and checks
  it at start, and derives from it the keys the topic Subscription legs open and verify what
  was made under the replaced key with, never seal or issue with: a payer's gateway its own
  Subscriptions' seals, a provider's gateway its notification credentials. Unset, the gateway
  reads no replaced key.
  The gateway does not start when the directory holds no readable manifest naming a holder and
  ed25519 `sign.key`, holds another holder's key, or holds the current signing key
  (`docs/CONFIGURATION.md`, "Rotating your holder's keys"). It reads no `enc.key`.

## A translated message is checked at its target line's profile (v1.12.0)

- **Changed (provider, `TRANSLATE_IG_LINES`):** a message the gateway translates between IG
  lines is checked against the target line's own profile for its resource and leg, the profile
  that line certifies it at: a PAS request Bundle at the line's request Bundle profile on a
  `$submit` or an update, and at its inquiry request Bundle profile on an `$inquire`. A
  translation that is valid FHIR but not valid at that profile is refused `422` at every level,
  recorded as a `fidelity` refusal at stage `verify`, and nothing is sent. A resource no
  compiled-in workstream certifies at that line is checked at its base FHIR definition.
- **Changed (every role):** at PAS 2.1 and 2.2 a request Bundle read against its request Bundle
  profile, asked for or declared in its own `meta.profile`, is read per entry, in one
  `$validate` call: the validator can stop without a verdict (`HAPI-0389`) reading it against
  that profile. The validator reads the Bundle without that profile, each Claim declaring the
  line's version of the Claim profile it is built to (those its `meta.profile` names; else
  `profile-claim-update` when it names a related Claim, `profile-claim` when it does not), and
  the gateway reads the request Bundle profile's own constraints on the Bundle as the validator
  would. This reading changes only the copy sent to the validator, never a byte the gateway
  sends. So:
  - a translated request Bundle at 2.1 or 2.2 gets a verdict, as above;
  - a participant's request Bundle that declares the profile, at `observe`, `structural`
    or `strict`, gets a verdict;
  - the certification evidence certifies a 2.1 or 2.2 request Bundle.
- **Changed (provider, `TRANSLATE_IG_LINES`):** a translation whose only findings are codes
  the target line's lane could not check is carried, its finding's verdict `unchecked`, at
  every level, as any other check's is; so is a payer's questionnaire package answer the
  gateway renames into its own DTR line (E-08). A defect beside such a code refuses.

## The scenario driver returns the answer's headers (v1.12.0)

- **Additive (Go API, `scenariodriver`):** `HTTPResult.Header` holds the headers of the answer
  the driver read, beside its status and body, on every call that returns an `HTTPResult`. A
  caller reads a header that states something by structure from it, such as `X-SHN-Delivered`
  or the answer's media type.

## A payer's system reads its Task through its gateway (v1.12.0)

- **Added (payer, with the Da Vinci ingress):** from shn-gateway v1.12.0, your system reads the
  attachment-request Task it created (`cdex-task-status`, evolving) where it created it, at the
  provider's base: `GET {base}/Task/{id}`, or a version with
  `GET {base}/Task/{id}/_history/{vid}`, the query as sent. The read is carried exactly, with no
  body and no patient, and the provider's answer reaches your system as it came: a `2xx` with its
  status, media type, `ETag`, `Last-Modified` and `Retry-After`; any other with its status, media
  type and body, and none of its other headers. A `HEAD` on a read route is served as the `GET`,
  without the body, and its binding record is sent as for the `GET`.
- **Added (payer):** the read routes take a bearer whose scopes permit reading a Task
  (`system/Task.read`, `system/Task.*`, or a v2 scope with `r`, with no query); one granted only
  a create scope is refused `403 insufficient_scope`, naming `system/Task.read`, recorded on
  `authority`. A client registers at least one scope that permits creating a Task, whether or
  not it lists one that permits reading, or the gateway refuses to start.
- **Changed (payer):** the start-up refusal of a client whose scopes permit no create names the
  create scopes and the routes that take them:
  `lists no system/Task scope that permits creating a Task (system/Task.write, system/Task.*, or a v2 scope with c, with no query), which the payer ingress's Task routes and its provider listing take (list one, or leave scopes out for system/Task.write)`.
- **Added (payer):** before anything is sent, at every conformance level, a read at the plain
  `GET /Task/{id}` (and its vread) is answered `404` with an OperationOutcome naming where a Task
  is read, on `routing`; an id or version that is not a FHIR id, or a query that cannot be
  carried as one, is refused `400` on `routing`; a base that names no registered provider `404`
  on `routing`; and a read with a body `400` on `integrity`.
- **Added (payer):** after a `2xx` answer whose token names a patient is delivered, your gateway
  binds the Task's patient through your own records, as at the create, and sends the Hub a record
  of that binding (`POST /requester-binding`), within 10 s, never holding up or changing the
  answer. It is sent once, and sent again once only when the Hub answers `503` with
  `X-SHN-Delivered: no` (it took none of the record), after that answer's `Retry-After` bounded
  to 1 to 3 s, when the wait and another send fit inside the 10 s; any other answer, a `503`
  without that header included, is final, and so is a second refusal. The read's access line,
  written once that is done, says what became of it in `requesterBinding`: `binding` (`bound`
  or `unavailable`), `involvement`, `unbound`, `outcome`, `refusedBy`, `status`, `notSent` and
  `resent` (`true` when a second send of the record was begun).
- **Added (payer):** the access line's `requesterBinding.outcome` is one of `accepted` (the Hub's
  `204`); `refused`, with `status`, by the `hub` (any other answer, a final `503` and a
  redirect included) or by the `authorization-framework` (a refusal it states for the binding's
  token: its `403`, its `502` naming a rule, an earlier deploy's `400`; nothing sent); `unknown`
  (any byte of the record was written and no answer came); `not-sent`, with `notSent`
  `authorization-failed` (no token minted and no refusal stated: the Framework unreachable, or
  refusing or failing to mint the token without stating a refusal, as a bare `5xx`, a `429` or
  a `401`), `hub-unreachable` (no byte of the record written) or
  `record-unbuildable`; and `other`, a report that ended abnormally, a stop or the 10 s budget
  cutting it before any byte of the record was written included, as when the Authorization
  Framework or the Hub neither answered nor failed within the budget, and a stop during the wait
  before a resend.
- **Added (every role):** the access line's `method` is `HEAD` on a call that came as a `HEAD`,
  served as the `GET` its route takes without the body; absent otherwise.
- **Added (payer):** a stop waits up to 1 s for a binding record under way, then cuts it, which
  settles it `unknown` when any byte of it was written to the Hub and `other` when none was;
  every read's access line is written.
  A stop takes up to 44 s (`DEPLOYMENT.md`, "Stopping the gateway"), within the 45 s stop
  timeout.
- **Added (payer):** `GET /cdex/providers` states `reads` for each provider. Each base serves
  FHIR's capabilities interaction: `GET /metadata` declares Task `create` only, and
  `GET {base}/metadata` `create`, with `read` and `vread` where that provider serves them. Each
  provider's base serves `{base}/.well-known/smart-configuration`, and the SMART configuration
  advertises each scope a registered client lists, exactly as listed, that permits reading
  (such as `system/Task.read`), since the token endpoint grants only a scope the client lists.
- **Added (Go API):** `engine.TaskReadScope`; the routes `engine.RouteCDexReadBase` and
  `engine.RouteCDexRead`; `engine.ExchangeRecord.RequesterBinding` with
  `engine.RequesterBindingRecord` and its closed lists (`RequesterBindingOutcomes`,
  `RequesterUnboundReasons`, `RequesterNotSentReasons`); `diagnostics.AccessLine.RequesterBinding`
  and `diagnostics.AccessRequesterBinding`.
- **Added (SHN Cloud):** a hosted payer tenant's edge forwards the read routes, each base's
  CapabilityStatement and each provider's base's SMART configuration from v1.12.0, as a `GET`
  and as a `HEAD`, as a self-hosted gateway serves them. The provider listing and the plain
  base's SMART configuration are forwarded as a `GET` only.

## A Hub instance that has not yet read the network's membership is recorded as routing, and its wait reaches the caller (v1.12.0)

- **Changed (exchange record):** a leg the Hub refuses `503 {"error":"registry not yet
  loaded"}` with `X-SHN-Delivered: no` (a Hub instance that has not yet read the
  registrar's feed once since it started) is recorded as refused by the Hub on rule
  `routing`.
- **Changed (caller):** the caller's answer to that refusal, `503 {"error":"hub refused the
  exchange: registry not yet loaded"}` (an OperationOutcome with code `transient` on a FHIR
  operation route), carries the Hub's `Retry-After`, as the Hub's refusal of a large envelope
  does: the Hub's value when it is a whole number of seconds from 1 to 60, and `3` otherwise.
  Nothing was delivered, so the request can be sent again after that wait.
- **Documented (the network's Authorization Framework):** an Authorization Framework
  instance in the same state answers `503 {"error":"registry not yet loaded"}` before any
  decision. Your gateway reads it as the Framework not answering: the leg is
  not sent to the Hub, its caller gets the gateway's own `503`, and it is recorded as this
  gateway's refusal on rule `authority` with `authorizeError` `unreachable`, the record of
  any leg for which no authority could be obtained.

## An answer after the recipient may have acted says so by structure (v1.12.0)

- **Added (requester's gateway, every route that sends a leg):** an error answer to your system
  once the recipient may have received the request states that by structure as well as in its
  text, by one rule. Once a leg of the call has handed back an answer verified as its
  recipient's own, every error written on that call is `yes`, whatever refuses it: the gateway's
  own checks of the answer at any level (a repeated member name, the answer's shape or patient
  linkage), your conformance check at `structural` or `strict` (the `502` `ingress validation
  failed`, or, at `strict`, the `500` when the check could not run), an edit of SHN's that
  cannot be made, its own failure, and a later leg of the same call. A recipient may have acted:
  on a call that sends several legs, it may be an earlier leg's. Before any answer, a leg's own
  failure states what it says: the Hub's error marked `X-SHN-Delivered: yes` or `unknown`; a
  `5xx` in front of the Hub with no marker, a connection to the Hub lost after the request was
  written, and a leg with no answer within the gateway's wait after the request was sent (the
  `504`), each `unknown`; and a Hub answer the gateway could not accept (below). The marking is
  added to the answer the gateway writes for the failure, keeping its status, its text and, on
  every route but the `/scenario` routes, its media type. What your system receives:
  - **The header:** every such answer carries `X-SHN-Delivered`. It is `yes` when a recipient
    received the request and answered, and `unknown` when the recipient may have received it.
  - **On the CDS Hooks route:** the body is `application/json`: the gateway's error members,
    `error` first with its text, and after them RFC 9457 problem details members: `type`,
    `title`, `status` (the answer's status) and `detail` (the same text as `error`). `type` is
    `tag:smarthealthnetwork.org,2026:gateway/delivered/yes` or
    `tag:smarthealthnetwork.org,2026:gateway/delivered/unknown`.
  - **On the FHIR operation routes:** the body is an `OperationOutcome`. Its first issue,
    with its code and `diagnostics`, carries `details.coding` (any other issues follow it):
    `[{"system":"tag:smarthealthnetwork.org,2026:gateway/delivered","code":"yes"}]` (or
    `unknown`). A client that reads OperationOutcomes strictly must accept `details`.

  An answer that states no delivery carries none of this: before any leg of the call was
  answered, the Hub's error marked `no`, a leg that timed out before it was sent, `hub routing
  failed`, and every refusal the gateway makes before the request is sent. An answer from the
  recipient is carried as it was sent; after an earlier leg of the same call was answered, it
  also carries `X-SHN-Delivered: yes`.
- **Changed (requester's gateway, a Hub answer it cannot read or verify):** when the Hub's `200`
  could not be read, was not an envelope, carried an answer token that could not be read or
  failed verification, or named another sender than the recipient (`response sender
  mismatch`) or another correlation than the leg's (`response correlation mismatch`), the
  `502` reads `the recipient may have received this request (<reason>): check its outcome
  before resending`, marked `unknown`. Such an answer may have come from
  something other than the recipient, so nothing says the recipient answered. An answer
  verified as the recipient's own and then refused reads `… could not be accepted
  (<reason>) …`, marked `yes`: one that fails to decrypt (`response decryption failed`),
  whose frame fails to decode (`response frame decode failed`), whose frame states `204` and
  carries a body, or, with `REQUIRE_SHARED_LINE`, whose frame states another contract line
  than the leg's (`response contract version mismatch: …`).
- **Changed (provider's `/scenario` routes, test tooling):** a delivered answer there is
  `application/problem+json`, with the same members as on
  the CDS Hooks route.

## A payer reads its Task at the provider (v1.12.0)

- **Added (provider, opt-in):** the payer's read of the attachment-request Task it created
  (`cdex-task-status`, evolving): a plain FHIR read, `GET [base]/Task/{id}`, or vread,
  `GET [base]/Task/{id}/_history/{vid}`, with the query as sent. A provider's gateway takes it
  only when you set `PROVIDER_CDEX_READ_SCOPE`, the scope it asks your token endpoint for, with
  the Task create's client, to read a Task at `PROVIDER_CDEX_TASK_URL`. With it set,
  `PROVIDER_CDEX_TASK_URL` must end in a `Task` segment, with no query, fragment or dot segment,
  or the gateway refuses to start. Without it, the gateway serves no read (below).
- **Added (provider):** your system receives a `GET` below `PROVIDER_CDEX_TASK_URL` with no body,
  `Accept: application/fhir+json`, and the reading payer in `X-SHN-Requester`. Your answer that
  is not a `2xx` reaches the payer as you sent it. A `2xx` reaches the payer as you sent it, with
  its media type, `ETag`, `Last-Modified` and `Retry-After`, only when it is one JSON Task whose one `payer-url`
  is your gateway's documentation return path for that payer; any other is answered with the
  network's own `404` OperationOutcome (`Task not found`), the same bytes in every case, recorded
  on the leg's `authority`. A Task that passes is bound to its patient: a member number on
  `Task.for`, or a `Task.for` of `Patient/{id}` read from your system of record when your Task
  endpoint is served under that system's FHIR base and answered the read itself (not after a
  redirect). A Task that cannot be bound is answered `502`, naming why and, for a base that
  differs or a redirect, the fix. A subsetting query that leaves out `Task.input` (for example
  `_summary=true`, or `_elements` not naming `input`) leaves out the Task's `payer-url`, so even
  the payer's own Task gets the network's `404`, as an answer that is not JSON (`_format=xml`)
  does; one that keeps `Task.input` (`_elements` naming it, `_summary=false` or `data`) is
  delivered.
- **Added (provider):** a read path that is not a Task read or vread is refused `400` on
  `routing`, and a read that carries a body `400` on `integrity`, before anything is sent. A
  provider that sets no read scope refuses a read `422` on `routing`.
- **Changed (every role):** a request frame that names a `readPath` on any leg but the payer's
  read of its Task is refused `400 readPath header is not defined for this transaction type`,
  on message `integrity`, at every conformance level, before the leg's handler runs.
- **Added (SHN Cloud):** a hosted provider tenant sets `PROVIDER_CDEX_READ_SCOPE` from v1.12.0,
  held to the same rule on its Task endpoint.
- **Changed (provider, the attachment request):** a Task whose member your system of record
  reports as held but with no identifier is refused `400 unknown member`, recorded on the leg's
  `authority`.

## A created CDex Task's Location names it at the payer's gateway (v1.12.0)

- **Changed (payer and provider, CDex):** a payer's system that creates an attachment-request
  Task through the network is answered with a `Location` naming the Task at its own gateway's
  base for the provider the Task went to, `<ingress base>/cdex/provider/<provider>/Task/<id>`
  (or `…/_history/<vid>`), at that base and at the plain `POST /Task` alike (registered edit
  E-16, `cdex-task-location-rekey`), at every conformance level. The provider's gateway reads
  its system's `Location`, resolves a relative one against the URL the answer came from, and,
  only when it lies under `PROVIDER_CDEX_TASK_URL` by the segment-boundary match and names a
  Task id with an optional version, states `Task/<id>` or `Task/<id>/_history/<vid>` to the
  payer's gateway in the answer's message frame (`taskLocation`); the `Location` itself is never
  carried. A provider's gateway with `PROVIDER_CDEX_TASK_URL` set declares that it does so with
  the `cdexloc` request frame. The payer's gateway writes the `Location` and discloses it with
  `X-SHN-Edited: cdex-task-location-rekey`; the body is the provider's byte for byte, so its
  `ETag` is kept. Where either side cannot carry its half, the `2xx` is carried with no
  `Location`, and the exchange record says why. The payer's system reads the Task at that
  `Location` through its gateway (`cdex-task-status`) when that provider serves reads. See
  [The created Task's Location](docs/CONFIGURATION.md#the-created-tasks-location-e-16-payer-and-provider).
- **Changed (payer, configuration):** a payer's gateway with its Da Vinci ingress refuses to
  start with a `PAYER_DAVINCI_INGRESS_BASE_URL` whose path has a `.` or `..` segment, spelled or
  percent-escaped, or that holds a space, a control character, a character that is not ASCII,
  its host included, or another character outside RFC 3986's set (a backslash, a quote, `<`,
  `>`, `{`, `}`, `|`, `^` or a backtick): it begins the `Location` above, which no such base can.
  The refusal names the setting and the fix: remove the dot segments; percent-encode spaces
  (`%20`) or remove them; give the host in its ASCII (punycode) form, percent-encoding any other
  such character; percent-encode or remove a character outside RFC 3986's set. A control
  character the URL check refuses first is refused naming the setting.
- **Added (exchange record):** `editsNotMade` values `E-16:location-not-under-base` and
  `E-16:no-location` (at a provider's gateway), and `E-16:provider-gateway-older`,
  `E-16:no-tail` and `E-16:unreadable-tail` (at a payer's gateway), in
  `engine.EditNotMadeValues` as `engine.EditNotMadeTaskLocationNotUnderBase`,
  `engine.EditNotMadeTaskLocationNoLocation`, `engine.EditNotMadeTaskLocationProviderGatewayOlder`,
  `engine.EditNotMadeTaskLocationNoTail` and `engine.EditNotMadeTaskLocationUnreadableTail`; and
  `answerHeadersNotCarried` values `taskLocation:value-not-carriable`,
  `taskLocation:over-frame-limit` and `taskLocation:over-answer-limit`, in
  `engine.AnswerHeaderNotCarriedValues`.
- **Additive (Go API):** in package `engine/relay`, the edit id `EditCDexTaskLocationRekey`
  (`E-16`), the edit kind `EditKindSetHeader`, the fields `Edit.Header` and
  `Edit.HeaderInputs`, the type `HeaderInputs` and E-16's input names `TaskLocationInputBase`
  and `TaskLocationInputTail`, the closed list `EditableHeaders` (`Location`), the constructor
  `HeaderEdited`, which checks the value with the package's own check of the edit, and the
  method `Payload.EditedHeader`; in package `pa/paedits`, the E-16 row; in package
  `pa/cdexroute`, `ErrIngressBaseDotSegment`, `ErrIngressBaseNotASCII`,
  `ErrIngressBaseSpaceOrControl` and `ErrIngressBaseNotURLCharacter`, the ways
  `ProviderBase` refuses an ingress base that is not canonical; and in package `engine/relay`,
  `URLCharacter`, the set of characters both that rule and E-16's check admit.

## A clinical record that is not the request's patient's, names no subject, or is not held is refused 422 as the build's fidelity (v1.12.0)

- **Changed (provider role, `ORIGINATION_PROFILE=provider-data`, every level):** a
  prior-authorization request or a resume's claim update that the gateway builds can
  reference a clinical record your system holds: a Condition, Observation,
  ClinicalImpression, Goal or DiagnosticReport. When your system answers that record
  with a `subject.reference` that is not exactly the request's patient, the gateway
  refuses `422`, naming the record: `a record read from the system of record cannot be
  carried as read: <type>/<id>'s subject is not exactly the request's patient`. "Not
  exactly" covers another patient, the member id where your system holds the member's
  Patient under its own id, a versioned or absolute reference, a `Group` or other
  non-Patient reference, and a contained, `urn:`, malformed or empty reference. No claim
  or claim update is sent, and the answer names the legs already sent.
- **Changed (provider role, fix):** a record that names no `subject.reference` (no `subject`, or
  one with no string `reference`) is refused `422 a record read from the system of record cannot
  be carried as read: <type>/<id> names no subject.reference`: a record that does not say whose
  it is cannot be filled as this patient's evidence. The CDex supplemental report refuses the
  same shape `422`.
- **Changed (provider role, fix):** a record the request references that your system definitely
  does not hold (its read answers `404` or `410`) is refused `422 a record the request
  references cannot be filled: <type>/<id> is not held by the system of record`: the build fills
  evidence only from your system, and refuses as its own fidelity when your system cannot supply
  it. A read your system fails to answer (a timeout, a `5xx`, no answer at all) is not read as
  absence: it is `503 PAS evidence linkage failed: system of record unavailable`. A `410 Gone`
  read of any reference is absence, as a `404` is.
- **Changed (provider role, fix):** a record whose bytes are not UTF-8 or hold a lone
  surrogate escape is refused `422 a record read from the system of record cannot be
  carried as read: <type>/<id> is not UTF-8` (or `holds a lone surrogate escape`)
  whichever id your system holds the member under, naming the record.
- **Changed (provider role):** a record of the referenced type with another `id` is
  refused `502 PAS evidence linkage failed: <type>/<id> as the system answered it is not
  that resource`, naming the record.
- **Changed (provider role, fix):** a record nested deeper, or holding more JSON tokens, than
  the gateway carries in a request is refused `502 PAS evidence linkage failed`, the gateway's
  own limit, whichever id your system holds the member under. A record whose subject the build
  refuses is refused for that even when, with the other records, it would also take the request
  past its size bound, whichever id your system holds the member under.
- **Changed (exchange record):** each `422` above is recorded as this gateway's refusal,
  rule `fidelity` at stage `build`, and the record with another `id` with outcome
  `upstream-error`. Each is the same whatever legs the request or resume sent before it.

## The guides state what a first evaluation run on Linux needs (v1.12.0)

- **Documentation (`deploy/eval/README.md`, `deploy/eval/payer/README.md`,
  `deploy/bundle/README.md`, `README.md` §4, §6 and §7):** on Linux, the bundle `shn register`
  writes is readable by you only, and the gateway, uid/gid `65532`, stops at boot with
  `permission denied`. The guides give the step that lets it read the bundle: group
  `65532`, the directory `2750` and its files `0640`. The setgid bit keeps a file the CLI
  rewrites later, such as `scenario-callers.json` after `shn scenario-key --force`, in the group.
- **Documentation (`README.md` §4):** the quickstart creates the scenario caller and runs
  `shn send-test`, the steps its green run needs.
- **Documentation (`deploy/eval/README.md`):** "Before you start" lists what the provider
  evaluation bundle assumes of its host. "When something goes wrong" covers:
  - the permission error;
  - the default 2.1 and 2.2 validator lanes, which this bundle does not run, failing to
    qualify, as expected;
  - reseeding the bundled FHIR server, which keeps its data in memory;
  - a local build's `+dirty` version.
- **Documentation (`README.md` §3 and §6):** a provider's `--base-url` is checked at
  registration and dialed only when the provider takes a payer's request for documentation,
  and §6 says the same.
- **Documentation (`docs/CONFIGURATION.md`, "The build's own version"):** a `docker build`
  from a clean clone at a release tag, without `GATEWAY_VERSION`, reads `<tag>+dirty`; a
  `go build` from it reads the bare tag.

## The gateway builds on shn-sdk v1.11.0 (v1.12.0)

- **Changed:** the gateway pins shn-sdk v1.11.0.

## A PAS answer that declares no profile is checked against its line's profile (v1.12.0)

- **Changed (provider, `structural` and `strict` only):** a payer's PAS answer that declares no
  profile is checked against its line's own PAS profile, without a version:
  - a `$submit` or update answer's response Bundle against `profile-pas-response-bundle`,
    and a bare ClaimResponse against `profile-claimresponse`;
  - an inquiry answer's against `profile-pas-inquiry-response-bundle` and
    `profile-claiminquiryresponse`.

  That covers an answer your gateway carries for your system and one it takes for a request
  it originated. The answer is valid when any of its candidate lines accepts it, and its
  finding names the profile asked for in `profile`. So an answer missing an element its
  line's profile requires, such as `ClaimResponse.request` at PAS 2.1.0 and 2.2.1, is refused
  at these levels when no candidate line accepts it.

  None of this applies at `observe` or `none`, to the PAS 2.2.1 inquiry answer's `Parameters`
  wrapper or to a DTR answer, and an answer that declares a profile is checked against the
  profile it declares. Because the profile is unversioned, run a validator lane per line. A
  refusal is your conformance choice at your level, never a network rule.

## The payer identity mapping is removed (v1.12.0)

- **Removed (payer role):** from shn-gateway v1.12.0, the payer identity mapping
  (`PAYER_DAVINCI_PAYOR_OWN`, `PAYER_DAVINCI_PAYOR_BACKEND`, registered edit E-03) is
  removed. A payer's gateway carries the
  payer identifiers a CRD, DTR or PAS request names (each Coverage's payor, and a Claim's
  insurer) to your system exactly as the requester sent them: your system handles every
  payer identifier you register on the network, as the Da Vinci guides expect. The refusals
  the mapping made go with it: a request whose Coverage names another payer, or a payor
  reference that resolves to no resource or to several, is your system's to answer, and a
  PAS submission or amendment with no Coverage, or a `$questionnaire-package` coverage
  parameter that is not a Coverage, is the request's own shape, refused only at the
  conformance levels that refuse it (`structural` and `strict`, as without the mapping). A
  gateway that sets either setting to a non-empty value refuses to start, naming it; an
  empty value is unset. E-03 is retired and never reused. This is a full item removed in a
  minor release, by an owner decision recorded in STABILITY.md.
- **Removed (access line):** `editsNotMade` has no value `E-03:no-coverage`, and
  `relayEdits` never names `E-03`.
- **Go API:** removed with the mapping: `engine.WithPayorEdgeIdentity`,
  `engine.WithPayorEdgePublishedIdentities`, `engine.EditNotMadePayorEdgeNoCoverage`,
  `engine.RuleInsurer` (the `claim.insurer` rule, which only the mapping applied) and
  `relay.EditPayorEdgeRestamp` (`E-03`).
- **Before you upgrade:** if your gateway sets `PAYER_DAVINCI_PAYOR_OWN` or
  `PAYER_DAVINCI_PAYOR_BACKEND`, make your payer system handle every payer identifier you
  register on the network, then remove both settings. v1.12.0 refuses to start with a
  non-empty value of either.

## The Hub and the registrar answer 503 when their own store is unavailable (v1.12.0)

- **Changed (caller; the network's Hub, whichever gateway release you run):** when the Hub
  cannot write its own audit record for a request it marks `X-SHN-Delivered: no` (it refused
  before forwarding, or the recipient's gateway was not reached, refused the request at its edge
  or stated that it refused it before acting), it answers `503 {"error":"audit append failed"}`
  with `X-SHN-Delivered: no`. When the recipient may have acted (`X-SHN-Delivered: yes` or
  `unknown`), it answers `502`. A gateway passes a Hub `5xx` to its caller with its status, so a
  requester's system gets `503 {"error":"hub refused the exchange: audit append failed"}` (an
  OperationOutcome with code `transient` on a FHIR operation route). The recipient did not act
  on that leg, so it can be sent again with a freshly sealed envelope; on a route that sends
  several legs, the earlier ones may already have been answered.
- **Changed (the network's Hub, `POST /requester-binding`):** a requester-side binding record
  the Hub's audit store cannot write is refused `503 {"error":"audit append failed"}`. The
  refusal is final for that answer: the Hub's claim on it stays spent, so the same record sent
  again is refused `409`.
- **Changed (the network's registrar):** a refusal for the registrar's own store being
  unavailable answers `503 {"error":"store error"}`, on every route that answers it. A lifecycle
  audit failure and a provider identifier verification failure answer `502`. Every `503` the
  registrar answers is that store failure.
- **For a client of the Hub or the registrar:** one that reads a `502` as the audit or store
  failure above reads it from the `503`.

## The guide to opting a line in names the CLI's `--contract-versions` (v1.12.0)

- **Documentation (`docs/CONFIGURATION.md`, "Opting a line in", step 3):** the step says
  to rotate with `shn rotate --contract-versions` and the whole declared set, old lines
  included and written with no spaces (or quoted), as shn-sdk has allowed since v0.60.0. A
  rotate without the flag re-declares the set the registrar already holds, so after a
  change it publishes the old one.

## A code the validator cannot check is never refused (v1.12.0)

- **Changed (every role, `strict`):** a FHIR check whose every error is a code the validator
  could not check is carried at every level, `strict` included. That covers a code system the
  lane does not hold, X12 or any other, so it could neither check the code nor expand the value
  set bound there, and a slice-match consequence of such a code on the same entry. The finding
  records the verdict `unchecked` and names the code systems in the field
  `uncheckedCodeSystems`: an X12 code system canonical as written, any other by its size and
  digest, at most eight. A code the validator checked and did not find, and any other defect
  beside such a code, are errors that decide the check. Decode findings tolerantly: `verdict`
  and each `lines[].verdict` take the value `unchecked`.
- **Fixed:** at `strict`, a provider's gateway carries a payer's PAS answer that declares
  `profile-claimresponse` and carries a review action's reason or an error code from X12 (each
  bound to a whole X12 code system no IG package ships) when its only errors are those X12
  codes, which the validator cannot check.
- **Changed (certification evidence):** a code system named in a `terminology unavailable`
  reason is written as it is when it is one of X12's external code lists
  (`https://codesystem.x12.org/external/<list>`) or an X12 versioned code list.
- **Changed (observer):** `validate.result` and `crd.embedded.validated` say `unchecked`, not
  `invalid`, for a result whose every error is a code the validator could not check.

## A redirect to another origin carries only Accept, Accept-Language and User-Agent (v1.12.0)

- **Changed (every role, every read your own system redirects to another origin):** when
  your system answers a read (a `GET` or `HEAD` with no body: the CDS service listing, a
  connectivity probe, a read of your FHIR server) with a redirect to another origin
  (another scheme, host or port), the gateway sends that hop, and every later hop of the
  chain, even one back to your system, with no header but `Accept`, `Accept-Language` and
  `User-Agent`: no header the gateway sets for your system (such as `X-SHN-Requester`,
  which names the reading party, or `X-Correlation-Id`), no `Referer` naming your
  system's address, and no other header beyond those three. It carries no
  `Authorization` and no `PAYER_DAVINCI_BACKEND_HEADERS` header, even one named
  `Accept-Language` or `User-Agent`. A chain of redirects within your system's origin keeps
  every header, and a request that carries a body follows no redirect to another origin. The
  access line's `backend.redirects` names each hop.

## A payer's connectivity checks read its CDS service listing as CRD does (v1.11.0)

- **Added (payer, `/internal/checks`):** `PAYER_DAVINCI_CDS_SERVICES`, the read of your CDS
  service listing that CRD itself makes: `GET {PAYER_DAVINCI_CDS_BASE_URL, or
  PAYER_DAVINCI_BASE_URL when it is unset}/cds-services`, with
  `PAYER_DAVINCI_BACKEND_HEADERS`, the credential your CRD calls carry (the CDS client JWT,
  the access token, or none) and the same redirect rules, after the other checks that dial out. It passes
  on the listings CRD can use, a 2xx JSON object whose `services` is an array of entries
  each with an `id` and a `hook`, member names read exactly as written (case-sensitively), and its `detail` names the credential and the number of
  services. It fails `credential-rejected` on a `401` or `403` (or a credential that could
  not be obtained), `http-status` on any other failing status, `unreachable` when your
  system does not answer, and `invalid-cds-services` on a 2xx that is not a listing. It
  calls no hook and sends no patient data: a CDS service that answers its listing without
  authentication and refuses a hook call passes it.
- **Added (`/internal/checks`):** the failure code `invalid-cds-services`.

## A payer's CDS service listing is read by its exact member names (v1.11.0)

- **Changed (payer role, CDS Hooks):** a payer's gateway reads the CDS Hooks service
  listing its payer's system serves at `/cds-services` by its exact member names,
  case-sensitively, as JSON specifies: the document's `services`, and each entry's `id` and
  `hook`. An entry that names its id or hook only in another case (`ID`, `HOOK`) names
  none, so the listing cannot be read, as one with an entry naming no id or hook cannot:
  the gateway warns at start, and refuses CRD requests (`502`) until its payer's
  system serves a listing it can read.

## Go 1.26.11 (v1.11.0)

- **Changed (every role):** the gateway image is built with Go 1.26.11, and so are the
  validator image's healthcheck stage and the evaluation seeder.

## A redirect that would change the request is not followed (v1.11.0)

- **Changed (every role, every request with a body to your own system):** when your system
  answers a forwarded operation (a PAS, CRD, DTR, eligibility or CDex request) or a
  `$populate` request with a `301`, `302` or `303` within its own origin, the gateway does
  not follow it, at every conformance level: following it would send your system a `GET`
  with no body, a request nobody made. Your system's own `3xx` and its body are the
  answer: a forwarded operation's requester gets them as your system's answer, as it gets
  any answer that is not a `2xx`, and this gateway refuses nothing. A `$populate` request
  fails at `http_status` (`non_2xx`) with that status. Your gateway logs the status, never
  the redirect's address: answer with a `307` or `308`, which keep the method and body and
  are followed, or point your registered endpoint at the final address. A front end that
  answers a `POST` with a redirect to a sign-in page shows the requester that `302`, never
  the page. A read (a `GET` or `HEAD` with no body) follows a `301`, `302` or `303`, and a
  redirect to another origin of a request that carries a body is refused.
- **Added (exchange record):** the access line's `backend.redirects` names such a redirect
  `method-change-refused`; `backend` records your system's `3xx` status with
  `backend.errorClass` `http-3xx`.

## A payer's CDS calls carry a CDS Hooks client JWT (v1.10.0)

- **Changed (payer, CRD):** when your payer client has a signing key
  (`PAYER_DAVINCI_CLIENT_KEY` and `PAYER_DAVINCI_CLIENT_ALG`), each call your gateway makes
  to your CDS service (the service listing read and each CRD hook) carries
  `Authorization: Bearer <JWT>`, a JWT your gateway signs with that key, as CDS Hooks 2.0
  ("Trusting CDS Clients") and Da Vinci CRD define, in place of the SMART access token it
  carried before. `aud` is the exact URL called, `iss` is your gateway's own base URL
  (`PAYER_DAVINCI_INGRESS_BASE_URL`, else its base as registered on the network) unless
  `PAYER_DAVINCI_CDS_JWT_ISS` names another, `exp` is five minutes after `iat`, and every
  request, a redirect hop included, gets a new `jti`. DTR, PAS and eligibility carry what
  they did. A key and algorithm set without `PAYER_DAVINCI_TOKEN_URL` now sign your CDS
  calls too, and an algorithm other than `ES384` or `RS384` with a key refuses the boot.
  Until your gateway knows an issuer a CDS call is not sent, and the requester is answered
  `502`. See CONFIGURATION.md "CDS Hooks client authentication".
- **Added (payer):** your gateway serves your payer client key's public JWK Set, with no
  credential, at `GET /cds-client/jwks.json` (public members only), and each JWT's `jku`
  names it when your gateway's base is `https`. Register the issuer and that URL with your
  CDS service before you upgrade.
- **Added (payer):** `PAYER_DAVINCI_CDS_AUTH=access-token` keeps your CDS calls on the
  access token, for a CDS service built for it; `PAYER_DAVINCI_CDS_JWT_JKU` sets the `jku`
  or, with `off`, leaves it out. Your boot log names which credential your CDS calls carry,
  and why.

## Network-service, OTLP and sidecar clients follow no redirect (v1.10.0)

- **Changed (every role):** the gateway's clients for the network's own services
  (discovery and its two trust-anchor keys, the Hub, the Authorization Framework, consent,
  the registrar and the audit endpoint), its OTLP metrics export, and its validator and
  certification sidecars follow no redirect, and neither do the `/internal/checks` probes
  of those endpoints. A `3xx` answer is that call's failure, as when the endpoint does not
  answer usably; what is recorded names its status and the `Location`'s origin at most,
  never its path or query, and a hop from `https` to `http` is never made. A boot whose
  discovery, trust-anchor key or registrar feed redirects fails as when it does not answer
  usably; a leg fails as when the Hub or the Authorization Framework cannot be reached; a
  consent check fails as when the service cannot be reached; a capability declaration is
  not stored and is retried; an audit record stays queued and is retried; an OTLP export
  fails; a check fails; and a `$validate` or certification call finds its validator
  unavailable. A client or validator an embedding program passes to `engine.Config`
  (`Client`, `AuthzClient`, `ConsentClient`, `Validator` and the validator lane maps)
  follows the same rule. The clients that reach a participant's own system keep their own
  redirect rule.
- **Additive (access line, checks, metrics and logs): the class `redirect-refused`** tells
  such a failure apart from an outage. It is a new value of the access line's
  `authorizeError` and `answerError` (`recording.AnswerErrorClasses`,
  `recording.RedirectRefused`) for the Authorization Framework, and a new reason of
  `AuditAppendRetried`; a failed OTLP export's `telemetry-export` check, and a failed
  `/internal/checks` probe of one of these endpoints, is `http-status` with a `hint` naming
  the status and `redirect-refused`; and the boot error, the Hub leg, the consent check and
  the capability declaration name it with the status (`gateway: hub leg … failed:
  redirect-refused (HTTP <status>)`, `gateway: consent check failed: redirect-refused (HTTP
  <status>)`, `gateway: capability declaration not stored (redirect-refused) …`). A reader
  of a closed list should expect the new value.
- **Before you upgrade:** make sure `SHN_DISCOVERY_URL`, every network-service URL
  (`HUB_URL`, `AUTHZ_URL`, `CONSENT_URL`, `REGISTRAR_URL`, `AUTHZ_PUBKEY_URL`,
  `HUB_TRANSPORT_KEY_URL`), the OTLP endpoint, and every validator and certification URL
  (`FHIR_VALIDATE_URL*`, `FHIR_CERTIFY_URL_*`) names its final address, the one that
  answers itself. A URL that relies on a redirect, such as an `http://` URL for a host that
  only redirects to `https`, or a path that redirects, fails: these clients follow no redirect.
  Plain `http` to a local sidecar or an in-network service name that answers directly, such
  as `http://validator:8080`, is unaffected.

## A gateway names the Hub's refusal of a token whose patient does not fit its leg (v1.10.0)

- **Changed (every role, the exchange record):** the network's Hub refuses `403` a request
  whose token names no patient on a leg whose request names one, or a patient on a leg whose
  request names none, with the reason `authz token's patient does not fit the leg`. A gateway
  records that refusal as the Hub's, on the `authority` rule, as it records the Hub's other
  token refusals. An earlier release records it with no rule. The Authorization Framework
  mints no such token, so a gateway that asks it for its tokens never meets the refusal.

## Connection bounds on the main and observer listeners (v1.10.0)

The main listener and the observer hold a connection only while its client
makes progress. These bounds are fixed, with no settings:

- Request headers, and over TLS the handshake, must complete within 10 s. Over
  HTTP/2, a stream whose headers never complete is ended at the idle bound.
- Request headers may total up to 64 KiB. Past that, the answer is `431`.
- An idle kept-alive connection closes after 120 s, above a load balancer's usual
  60 s idle timeout.
- On the main listener, a request body is cut after 30 s with no byte, or once
  10 min have passed in all. A documentation attachment submission keeps its own
  30 s arrival rule.
- On the main listener, an answer is cut when the client does not take the next
  8 KiB of it within 30 s. Over HTTP/2, a connection that takes no frame (at
  most about 8 KiB) within 30 s is closed (Go's `WriteByteTimeout`, which Go
  leaves unset). The header-size and idle bounds above apply to HTTP/2 too. A
  long wait before the answer is never cut.

Each cut is counted in the new `shn.gateway.listener.cuts` counter (EMF
`ListenerCut`), by bound and listener. Each cut also writes one line,
`gateway: listener: cut a connection at its <bound> bound (listener=<listener>)`.
The line names no request data. A cut is not an exchange refusal. See
DEPLOYMENT.md, "Connection bounds", and MONITORING.md, "Connection cuts".

If your load balancer's idle timeout is 120 s or more, lower it below 120 s.

## The payer's ingress takes a set of SMART Task scopes (v1.10.0)

- **Changed (every role, the ingress token endpoint):** `POST /oauth/token` takes a `scope`
  that is a set, separated by single spaces, as SMART Backend Services asks for it. Every scope
  in it must be registered for the client, or the request is refused `400 invalid_scope`, as a
  single unregistered scope is. Duplicates count once, and the bearer and the answer's `scope`
  state the set granted, in the order asked. A request for one registered scope is granted
  exactly that scope, as before. A registered client's own signed bearer is taken with the set
  it states only when every scope in it is registered.
- **Changed (payer, the attachment-request Task routes):** `POST {base}/Task`, `POST /Task` and
  `GET /cdex/providers` take a bearer whose set holds a scope that permits creating a Task:
  `system/Task.write`, `system/Task.*`, or a SMART v2 `system/Task` scope with `c` (such as
  `system/Task.c` or `system/Task.cr`). Earlier releases took only a bearer granted exactly
  `system/Task.write`, so one token asked for `system/Task.write system/Task.read`, or a v2
  scope, was refused. A bearer whose scopes permit no create, such as one granted only
  `system/Task.read`, is refused `403 insufficient_scope`, recorded as `authority`, at every
  conformance level; the answer's `error` now names the scopes that permit the route. A
  granular scope (a v2 scope with a query, such as `system/Task.c?status=requested`) permits
  nothing on these routes: the gateway cannot enforce its query. The SMART configuration still
  advertises `system/Task.write` alone.
- **Changed (payer, `INGRESS_CLIENTS_FILE`):** a payer's ingress client registers any SMART
  `system/Task` scope, v1 (`read`, `write`, `*`) or v2 (some of `c r u d s`, in that order,
  with or without a query), and at least one, with no query, that permits a route of the
  payer's ingress. Every route creates a Task, so that is `system/Task.write`,
  `system/Task.*`, or a v2 scope with `c`: a client registered only to read
  (`system/Task.read`, say) refuses the gateway's start, as one without `system/Task.write`
  did before. A `system/Task`
  scope SMART does not spell (such as `system/Task.rc`, or `system/task.read`) refuses the
  gateway's start, naming the scope, and so does a client whose `scopes` hold no
  `system/Task` scope that permits a route (only a granular one, say, or only
  `system/Task.read` or `system/Task.uds`). Scopes for other resources are kept beside one, as before, and permit
  nothing on these routes. A client that lists no scopes is registered for
  `system/Task.write`, as before.
- **Additive (Go API):** `engine.CheckPayerIngressScopes`, the start-up rule for a payer's ingress
  client's scopes.

## A relayed answer keeps the media type its system stated (v1.10.0)

- **Before you upgrade (provider):** your gateway now writes a CRD, DTR or PAS answer to
  your EHR with the media type the payer's system stated, a change to a full item that
  `STABILITY.md` records as an exception. An EHR that dispatches on the media type must
  accept the payer's stated type before you upgrade, including the payer's own
  parameters (for example `;charset=UTF-8`): on a DTR or PAS answer, a type other than
  `application/fhir+json` (for example `application/json`); on a CDS Hooks answer,
  `application/fhir+json` from a payer whose gateway advertises the `v1opsub` request
  frame. The answer's bytes are unchanged.
- **Changed (provider and payer, every conformance level):** a peer's success answer is
  written to your system with the media type the answering system stated, whatever it
  is, as a direct client would see it: a PAS answer to a claim, an amendment or an
  inquiry, a DTR `$questionnaire-package` or `$next-question` answer, a CDex
  `$submit-attachment` answer, a CDex data request's answer, a coverage eligibility
  answer and a federated query answer. Earlier releases wrote a PAS or DTR answer
  `application/fhir+json` whatever the payer stated, and wrote the others
  `application/fhir+json` unless the answer stated `application/json` or
  `application/fhir+json`. The body is carried as before; a pend's documentation return
  address, an adaptive questionnaire's address and a DTR answer's line names are edited
  as before, and the answer keeps the stated type. An answer that states no media type,
  or one no header can carry (it does not parse as a media type, is over 256 bytes or
  holds a control character), is written `application/fhir+json`.
- **Changed (provider, CDS Hooks):** a payer's CDS Hooks answer stated
  `application/fhir+json` is written as stated when the payer's gateway advertises the
  `v1opsub` request frame (shn-gateway v1.8.0 and later); from any other payer it is
  written `application/json`, as before, since a payer gateway before v0.57.0 stated
  `application/fhir+json` for every answer. Any other stated type is written as stated,
  as before; one no header can carry is written `application/json`.

## Every answer carries `X-Content-Type-Options: nosniff` (v1.10.0)

- **Added (every role, every conformance level):** every answer the gateway writes carries
  `X-Content-Type-Options: nosniff`, whatever its status: its ingress and Hub routes,
  its refusals, `/internal/checks`, `/internal/stats` and `/health`, the observer
  stream's listener and the metrics pull listener's `/metrics`, so a browser that fetched
  an answer would read it as the media type it states and never as another. The header
  is the gateway's own, added beside the answer: it changes nothing else in it, and an
  answer your peer's system sent is relayed with the same bytes and `Content-Type` as
  before. An answer the HTTP server writes itself before the gateway reads the request
  does not carry it: a fixed error, plain text or empty, such as `400` (a request it
  cannot parse, or plain HTTP sent to a TLS listener), `417`, `431` (a header block over
  its limit), `501` or `505`, which carries nothing of any exchange. A program that embeds the
  engine gets the header on every answer of `(*engine.Gateway).Handler()`, and one that
  serves `app.Handler` on every answer it writes.

## A request that carries a body follows no redirect to another origin (v1.10.0)

- **Changed (every role, every request with a body to your own system):** a forwarded
  operation (a PAS, CRD, DTR, eligibility or CDex request) and a `$populate` request go
  only to your registered endpoint. When your system answers one with a redirect to
  another origin (another scheme, host or port), whatever its code, the gateway does not
  send it there, at every conformance level: the request and its body go only to the
  endpoint you registered. The rule is
  decided by the request you sent, so a redirect within your origin that turns it into a
  `GET` does not let a later hop leave it. A forwarded operation is refused `502` on
  routing, attested delivered (`X-SHN-Delivered: yes`): your system received the request
  and answered, so the requester checks the request's outcome before resending it. The
  reason is `the recipient's system redirected this request to another origin (<origin>),
  where this gateway does not send it; the recipient's operator must point its
  registered endpoint at the final address`, naming the redirect's origin only, never its
  path or query, and your gateway logs the same cause for you. A `$populate` request
  fails at its transport, reason `cross_origin_refused`, with the redirect's status. A
  redirect within your system's own origin is followed as before, a redirect from
  `https` to `http` is refused as before, and a request with no body (a read of your
  system) still follows a redirect to another origin, without your token or configured
  headers.
- **Added (exchange record):** the access line's `backend.redirects` names such a
  refused redirect `cross-origin-refused`; the forward's `backend` records your system's
  `3xx` status with `backend.errorClass` `http-3xx`.

## A payer's eligibility answer names the payer by its network identity, wherever its record lists it (v1.10.0)

- **Changed (payer):** the coverage eligibility answer a payer's gateway builds from its system
  of record (`PAYER_ELIGIBILITY_URL` unset) names its insurer by an identity the network knows
  this payer by, read from every payor of the member's Coverage, in any position: the first
  identity the holder publishes on the network feed, in document order. Earlier releases named
  the first identifier of `payor[0]`: an Organization listing an NPI before the payer identifier
  named the NPI.
- **Changed (payer):** a payor this payer's records cannot read as a payer (a clinic
  Organization the system of record does not hold, a self-pay payor) no longer hides this
  payer's identity on another payor of the Coverage.
- **Changed (payer):** a member with no Coverage is answered with the payer's own
  `Organization/payer` named the same way: its identifier that the holder publishes, before its
  first one.
- **Unchanged (payer):** when the Coverage, or the Organization, lists none of this payer's
  published identities, or the holder publishes none, the insurer is
  read as before: the first identifier of `payor[0]`, or of the Organization (when that names
  none, the request is refused as before).
- **Changed (payer):** a payor whose reference the system of record failed to read no longer
  decides the answer when another payor can be read: the answer names the first published
  identity the payors that could be read give, else is read as before. The payors are read in
  order until one names a published identity; a later payor is not read. An answer is never worse than reading
  `payor[0]` alone: when `payor[0]`'s own read fails and no other payor names this payer, the
  answer is the system's failure, as before.
- **Added (access line):** `readsFailed` (evolving) names the error class of each read of the
  system of record that failed while the answer was still built from what could be read, one
  per failed read, in read order; absent when none did. It never holds a URL, an identifier or
  text, and `backend` keeps its meaning. It is written today on the coverage eligibility answer
  a payer's gateway builds from its records, once the answer is built: an exchange refused
  before its answer is built records none. Each payor reference is read at most once.
- **Unchanged (payer):** answers the payer's own system sends (PAS, CRD, DTR, and eligibility
  through `PAYER_ELIGIBILITY_URL`) are carried as sent.

## A gateway's own refusal on a FHIR leg is an OperationOutcome (v1.10.0)

- **Changed (every role, every leg a client reaches through a FHIR operation):** when this
  gateway refuses a leg itself, with no answer from its participant's system to carry, the
  body its requester relays is now in the leg's answer envelope, a field of each leg in the
  network's leg taxonomy. On coverage eligibility, DTR (`$questionnaire-package` and `$next-question`),
  PAS (`$submit`, its update, and `$inquire`), CDex (`$submit-attachment` and the attachment
  request Task) and the federated query, it is an `OperationOutcome`
  (`application/fhir+json`): its first issue is the refusal, with severity `error`, a code
  from its status and the message as its `diagnostics`, followed by one `invalid` issue for
  each validator issue it echoes. On the CDS Hooks legs and patient-authored DTR it stays
  `{"error": …}` (`application/json`). The requesting gateway relays the answer as it
  arrives, so your FHIR client reads a counterpart gateway's refusal in the same shape as
  your own gateway's. Statuses, messages, refusal rules and the exchange record are
  unchanged, and a participant's own answer is carried as it was sent on every leg.
- **During a roll:** a counterpart on an earlier release still sends `{"error": …}` on every
  leg, relayed as it arrives, so read an `OperationOutcome` first and then `error`.

## A token request follows no redirect (v1.9.0)

- **Changed (every role, SMART Backend Services to your own system):** the gateway's token
  request to your authorization server (`FHIR_TOKEN_URL`, `PAYER_DAVINCI_TOKEN_URL`,
  `PROVIDER_DTR_POPULATE_TOKEN_URL`, `PROVIDER_CDEX_TOKEN_URL`) follows no redirect, whatever
  the redirect's origin or code, at every conformance level: its body is your client's
  credential (the client secret, or the signed assertion), and OAuth defines no redirect of
  it. A `3xx` answer fails the token request as a token endpoint that does not answer fails
  it: no token could be obtained, so the call that needed it is not sent and fails as it
  does when your authorization server cannot be reached. That holds for every `3xx`, one with
  no `Location` or with one that cannot be read included. A redirect from `https` to `http` is
  refused and recorded as any request's is (`https-to-http-refused`); any other failure names
  the answer's status and the origin its `Location` named, if any, never its path or query.
- **Added (exchange record):** the access line's `backend.redirects` names a token request's
  refused redirect `token-redirect-refused`.

## A request goes to the payer the network registers for any identifier of any payor (v1.9.0)

- **Changed (requester):** a provider's gateway routes a PAS, CRD, DTR or coverage eligibility
  request, and an exchange it originates from its own records, by the identifiers the payer
  directory registers (shn-sdk v1.10.0's `ChooseRegisteredPayer`), read from every payor of the
  Coverage, never by position. An Organization that lists an NPI or an EIN before its payer
  identifier, or a registered payor after an unregistered one, now goes to that payer. Earlier
  releases read only the first identifier of `payor[0]` and refused such a request `422 no
  registered payer for identifier <the NPI>`. A request whose payors name their payer first
  behaves as before, except as below.
- **Changed (requester):** these are refused `422` (routing), before any leg, at every
  conformance level:
  - no identifier is registered: `no registered payer for identifier <identifiers>: name the
    payer by an identifier the network registers for that payer, on the Organization that
    Coverage.payor references (see the Participant Wire Protocol §1a, Participant directory)`,
    or, on the eligibility insurer path, naming the insurer Organization the request names;
  - the identifiers name two different registered payers, including an Organization that
    earlier releases routed by its first identifier: as ambiguous;
  - a payor after `payor[0]` with no inline identifier that names no payer the gateway can read
    (its reference resolves to nothing, to an Organization with no identifier, or to another
    kind of resource): `no payer identifier on member coverage: payor[<i>] "<reference>" cannot
    be read as a payer Organization with an identifier, so the coverage's payer is unknown`
    (on a coverage eligibility request, `no payer to route the eligibility request by: …,
    payor[<i>] "<reference>" cannot be read as …`).
  `payor[0]`'s own refusals are unchanged, and it is refused even when a later payor names a
  payer. A `Patient` or `RelatedPerson` payor (self-pay) names no payer and is passed over; its
  identifiers never appear in a refusal.
- **Changed (requester):** a payor reference that several entries of the request answer, every
  one an Organization, names every identifier they name, and the directory decides as it does
  across payors: identifiers no participant registers are passed over, and two registered payers
  are ambiguous. Several entries that are not all Organizations are refused `422 no payer
  identifier on member coverage: Coverage.payor matches more than one resource of the request,
  and not every one is an Organization` (`… more than one entry of the Bundle …` for a PAS
  Bundle). Earlier releases routed several entries only when they named the same payer
  identifier.
- **Changed (requester):** a payor that carries an identifier of its own already names its payer:
  its reference counts when what the request carries resolves it, and is never read from the
  system of record or the EHR's `fhirServer` to route. A failed read of another payor's
  Organization leaves that payor unknown; when no payer is then found, a system-of-record read's
  failure is that system's (`502`, or `503` when it is unavailable), never a routing refusal, and
  a `fhirServer` read's is that read's refusal.
- **Changed (requester):** through the request's `fhirServer`, the gateway reads each payor
  Organization routing needs (one with no identifier of its own that nothing the request or the
  search answers), up to five for one request, and, on a coverage it read through `fhirServer`,
  carries each in `prefetch.coverage` (nothing is carried for a coverage the EHR sent). Earlier
  releases read one and refused a second (`… name more than one payor Organization by reference
  alone`); more than five are now refused `422 no coverage to route by: fhirServer's coverages
  name more payor Organizations by reference alone than this gateway reads for one request (5)`
  (for a coverage the EHR sent, `no payer identifier on member coverage: the request's coverages
  name more payor Organizations by reference alone than this gateway reads for one request (5)`).
- **Changed (requester):** a request the gateway builds from the participant's own records names
  the payer it routes to: a PAS Claim's insurer, and an inquiry's, is the Organization of the
  payor routing chose, never a payor named only because it is first; a questionnaire request
  carries the Organization of every payor of its Coverages as the system supplied it, and a CDS
  Hooks request's carried coverage search result includes the Organization of every payor
  routing resolved.
- **Changed (payer):** with the payer identity mapping on, a payer's gateway maps the
  identifier of every payor that names one of its own (its inline identifier or, failing that,
  the identifier the Organization it references lists, wherever it sits; edit E-03), and leaves
  every other identifier as sent. Earlier releases mapped only `payor[0]`, by its inline
  identifier, else its Organization's first identifier, and refused a Coverage whose first
  identifier was not one of the payer's own. A Coverage none of whose payors names one of the
  payer's own is still refused, judged by `payor[0]`, as before.
- **Changed (payer):** a payer's gateway answering a coverage eligibility request from its own
  records reads a member's several Coverages as naming it when each carries one of its own
  identities (those it publishes on the network feed and, with the mapping on, its configured
  and backend identities) on some payor, in any position; otherwise, as with no identity known,
  when the payer directory resolves their identifiers to one holder, or, when it resolves none of
  them, when they name the same identifiers in any order. Earlier releases compared the Coverages'
  first identifiers, so Coverages agreeing only on a first NPI and naming different identifiers
  after it were answered; they are now ambiguous (`422 ambiguous coverage for routing: the
  member's Coverage records do not name one payer`), unless each carries one of the payer's own
  identities, or the payer directory resolves them to one holder.

## The gateway builds on shn-sdk v1.10.0 (v1.9.0)

- **Changed:** the gateway pins shn-sdk v1.10.0. Payer routing uses its new
  `CoveragePayerCandidates` and `ChooseRegisteredPayer` (see "A request goes to the payer the
  network registers for any identifier of any payor"). Every SDK function the gateway called
  before answers as before for what it reads, and it reads none of the decision detail v1.10.0
  adds (`OtherReasons`, an `A6` approval's review action).

## A redirect from your own system is never followed to http, and never carries your token or configured headers elsewhere (v1.9.0)

- **Changed (every role, every call to your own system):** when your system of record,
  your Da Vinci endpoint in native-forward mode, your CDS service listing, your Task
  endpoint, your `$populate` engine, or a connectivity check (`/internal/checks`) is
  answered with a redirect, the gateway follows it as a direct client would, with two
  rules, whether or not the call carries a token. (A token request to your authorization
  server follows no redirect at all: see "A token request follows no redirect".) A redirect
  to another origin (another scheme, host or port) is followed
  without `Authorization` and without any header you configure in
  `PAYER_DAVINCI_BACKEND_HEADERS`, whatever its name or value, and neither is sent after
  the first hop to another origin, for the rest of the redirect chain, even when it
  leads back to your system: another origin chose that hop's path, and with a `307` or
  `308` its method and body. Your system answers such a request as it chooses (a `401`,
  say), and that is the answer, with no fresh token fetched. A chain of redirects within
  your system's own origin keeps your token and those headers on every hop. Every other
  header of the request is carried as a direct client would carry it. A `401` from
  another origin is its answer, with no fresh token fetched. **A redirect from
  `https` to `http` is never followed, whatever its origin, at every conformance level**:
  a `307` or `308` would send the request's body in cleartext (for a token request, your
  client secret or signed assertion). A read your system redirects that way fails as a
  read your system cannot answer does, and a token request as one your authorization
  server does not answer. A forwarded
  operation is refused `502` on message integrity, attested delivered: the requester's caller
  is told your system received the request, since it answered, and to check its outcome
  before resending. A search of your system of record still follows no redirect at all.
- **Added (exchange record):** the access line's `backend.redirects` names each redirect
  your system or your authorization server's token endpoint answered a call with, in
  order, by its class and never its URL: `same-origin`, `cross-origin`,
  `https-to-http-refused` for the downgrade that was not followed, or
  `token-redirect-refused` for a token request's redirect, which is never followed. A forward, or a read of
  your CDS service listing, it ends records your system's `3xx` status with
  `backend.errorClass` `http-3xx`; a read of your system of record it ends has
  `backend.errorClass` `http-3xx`. A `$populate`
  request it ends writes `gateway: populate_failure` with stage `transport`, reason
  `https_to_http_refused` and the redirect's status.

## A 401 from your own system gets one fresh token, and the request is sent once more (v1.9.0)

- **Changed (every role, SMART Backend Services to your own system):** when your system
  of record, your Da Vinci endpoint in native-forward mode (its CDS service listing
  included), your Task endpoint (`PROVIDER_CDEX_TASK_URL`), or your `$populate` engine
  answers `401` to the token the gateway cached, the gateway drops that token, fetches a
  new one from your authorization server and sends the same request once more, byte for
  byte the same apart from `Authorization` (its correlation id included), as a direct
  SMART client does. **Your own system may now see a request twice when it answers `401`
  to an expired token, as with a direct client.** That includes a PAS submission: a `401`
  is your system refusing the credential before acting on the request. Only once: a `401`
  to the fresh token too is your system's answer, passed back as it is. A `403`, or any
  other status, is never resent, and a request whose body cannot be read again is not
  resent (the next request goes with a fresh token). If the fresh token cannot be
  obtained, your system's `401` is the answer, as before. Requests refused together with
  the same token share one fresh token. A system that answers `401` for a reason other
  than the token (a key it checks in front of the token, a scope it never grants) now
  costs a token request and a second send for each request. Before, the gateway kept
  sending the cached token until it aged out, so every request failed until then.
- **Added (exchange record):** the access line's `backend.resends` names each call sent a
  second time: `reason` `credential-refreshed-after-401`, and `challenge`, what the `401`'s
  `WWW-Authenticate` said, recorded as observed and never used to decide (`invalid_token`,
  `other` or `none`). `backend.calls` counts each resend. A resend to your `$populate`
  engine, or by the connectivity checks (`/internal/checks`), is made the same way but is on
  no access line.

## With the payer identity mapping on, a PAS inquiry with no Coverage is carried as sent (v1.9.0)

- **Changed (payer, payer backend identity mapping):** a PAS `Claim/$inquire` that reaches
  your gateway carrying no `Coverage` anywhere is forwarded to your own system as it arrived,
  apart from the registered address restore (E-13), at every conformance level, as it already
  is without the mapping. Before, with
  `PAYER_DAVINCI_PAYOR_OWN` and `PAYER_DAVINCI_PAYOR_BACKEND` set, it was refused `400 payer
  backend identity mapping: inbound Coverage carries no resolvable payor identifier`. Such
  an inquiry names no payor for the mapping to re-stamp, and the network has already routed
  it to you; whether a Coverage is missing is your own system's to answer. An inquiry that
  holds a Coverage only where the mapping does not read one is still refused with that 400:
  the mapping reads only the Bundle's own entries spelled exactly `"resourceType": "Coverage"`,
  so an inquiry whose only Coverage is, for example, contained, nested in another resource, or
  an entry that spells `resourceType` or `Coverage` in another case is refused. A submission or
  amendment with no Coverage is refused as before.
- **Added (exchange record):** `editsNotMade` gains `E-03:no-coverage`, recorded when the
  mapping is on and a PAS inquiry, a CDS Hooks request or a DTR `$questionnaire-package`
  request your gateway forwards to your own system carries no Coverage anywhere, so the
  mapping made no edit (for a `$questionnaire-package` request, at `none` and `observe`: at
  `structural` and `strict` such a request is refused first). A CDS Hooks or DTR request with no Coverage was already forwarded as
  it arrived; its record now says so.
- **Unchanged (provider):** a provider's gateway routes an inquiry by its own Coverage, so one
  with no Coverage is still refused before any leg, at every level, as routing (`422 no payer
  identifier on member coverage`).

## The provider's `$populate` call is sent as a FHIR operation call (v1.9.0)

- **Changed (provider, `PROVIDER_DTR_POPULATE_URL`):** the SDC `Questionnaire/$populate` request the gateway sends
  to your own populate engine (`PROVIDER_DTR_POPULATE_URL`) carries `Content-Type:
  application/fhir+json`, as a direct FHIR client sends it; it was `application/json`. A provider
  system that parsed only `application/json` now receives `application/fhir+json`, which a FHIR
  server must accept. `Accept` lists `application/fhir+json` first and still lists
  `application/json` second, so an engine that answers as `application/json` is read as before.
  The request's body is unchanged.

## A request leg no authority could be obtained for tells its caller why (v1.9.0)

- **Changed (requester):** when the Authorization Framework gives no authority for a request
  leg, the leg is still not sent and its record is unchanged, but the caller's answer names the
  Framework's status and the failure's class in place of the opaque `502 authorization failed`.
  It never carries the Framework's own `error` text, nor a header of its answer apart from a
  `429`'s `Retry-After` (below). The answers, as
  `{"error": …}` or an `OperationOutcome` on the FHIR operation routes:
  - a `502` with `"rule":"audit"`: `502` `the authorization service could not record its
    decision, so this leg was not sent`;
  - any other `4xx` but `403` and `429`: `502` `the authorization service refused this gateway's request
    (answered N), so this leg was not sent`;
  - any other status: `502` `the authorization service failed (answered N), so this leg was
    not sent`;
  - a `2xx` with no token the leg can use, or one that does not verify for it: `502` `the
    authorization service's answer carried no token this leg can use, so this leg was not sent`;
  - an answer whose body could not be read: `502` `the authorization service's answer could not
    be read, so this leg was not sent`;
  - any other failure: `502` `the authorization service failed, so this leg was not sent`.
- **Changed (requester):** a Framework `429` is the gateway's own `503` `the authorization
  service is limiting this gateway, so this leg was not sent`, not retried, carrying the
  Framework's `Retry-After` only when it sent exactly one value that is a delay in whole seconds
  or an HTTP date in its preferred form (IMF-fixdate), and none otherwise. It is recorded, and counted in `LegOutcome`, as the
  Framework unavailable (`unreachable`), as a Framework that cannot be reached is: the access
  line's `authorizeError`, and `answerError` for a 429 on an answer's authorize call. Before, a
  Framework `429` was `502 authorization failed`, with `authorizeError` `other`, and counted
  `failed` in `LegOutcome`.
- **Unchanged:** `403` is `403 authorization denied`; no answer, a `503` or a `504` is the
  `503` that the authorization service could not be reached. A responder's own failure to
  authorize its answer before its system has answered is still a plain `502` to the Hub, which
  relays only its status.

## The CDex data request is checked at egress (v1.9.0)

- **Changed (module 1, UC-05):** the CDex data request Task the gateway builds and sends a
  facility is now checked at egress, at your conformance level, against the profile it declares
  in `meta.profile` (`cdex-task-data-request`), by the same validator that checks the facility's
  answer. A defect is recorded at `observe` and the request sent; it is refused `422 egress
  validation failed: …` before the request is sent at `strict`, and at `structural` for a
  structural issue (a deeper one, an invariant or a code outside its code list, is recorded and
  the request sent). A
  validator that cannot be reached refuses `500 validator unavailable` at `strict` and is recorded
  at `observe` and `structural`. Nothing is checked at `none`. A validator that does not hold the
  profile reads it as a structural issue: with your own validator at `structural` or `strict`,
  load `hl7.fhir.us.davinci-cdex` 2.1.0, or every data request is refused (the supplied validator
  image loads it). The PAS submission was already sent when the data request is refused: the
  payer's pend stands, and the answer says which legs were carried.
- **Removed (payer's gateway):** the egress check of a `$questionnaire-package`, PAS submission,
  update or inquiry answer the gateway built itself. A payer's gateway answers those legs only with
  its participant's own answer, relayed as sent, so the check could never run.

## A PAS request the gateway builds carries the report, its Provenance and the prior Claim as written (v1.8.0)

- **Changed (requester, amendments the gateway builds):** the provider's gateway builds its PAS
  requests with the SDK's Carried builders (shn-sdk v1.9.0). The update builder carries the
  report it attaches (UC-04: your system's supplemental report; UC-05: a facility's report and
  the facility's Provenance) as it reaches the build, apart from the registered edits made to it
  before (E-06, E-14): under its own id, with its `meta` (`meta.profile` included), member order
  and whitespace as written, at an entry whose `fullUrl` is built from that id, so the references
  in it resolve in the bundle under FHIR R4's Bundle rules. The facility's Provenance keeps its
  `target` as the facility wrote it. Releases before v1.8.0 gave these records bundle-local ids
  (the Provenance's `target` rewritten to match), dropped their `meta.profile` and re-encoded them.
  The submitted Claim an amendment carries as its prior Claim is carried byte for byte, where
  earlier releases compacted it.
- **Changed (requester, every PAS request the gateway builds):** the orders, Coverage, the
  persons the member's Coverage names and the payer's Organization keep the `meta.profile` your
  system wrote, where earlier releases dropped it.
- **Changed (requester, wherever your gateway runs `$validate` on a PAS request it builds):** the
  profiles your records declare, which the request now keeps, are in the request your gateway's
  own `$validate` checks, so each record is checked against them. A record that does not conform
  to a profile it declares is a defect, and a profile your gateway's validator does not hold is a
  check that could not run, each decided as any such finding is: for a request sent at the line
  it was built at, by the conformance level the participant set for its own gateway (nothing is
  checked at `none`, and no default refuses a payload); for a request module 2 translates
  between IG lines, a translation a participant opts into (`TRANSLATE_IG_LINES`), by module 2's
  check of a translated payload, which refuses anything not valid at every level. Earlier
  releases dropped these profiles from the request before the check; UC-04's report was, as
  before, also checked on its own against the profiles it declares.
- **Removed (requester):** the provider's gateway no longer writes a PAS request's references in
  absolute form, which releases before v1.8.0 did on the origination profiles that relay the
  reference payer's bytes, unregistered and named nowhere. A request's references resolve under
  FHIR R4's Bundle rules.
- **Changed (requester):** the records the provider's gateway adds to a request it built (the
  clinical records a provider-data request references, the records the order's requester leads
  to and a dispatched supplier, each where the request does not already hold it, as the Claim's
  provider or the payer's Organization, say) are spliced into the request's bytes as read from
  your system. Earlier releases decoded and re-encoded the whole request to add them. A record that reaches the splice and that
  it cannot carry as read (one that is not exactly one JSON object, one that is not UTF-8 or holds
  a lone surrogate escape, or one naming a member twice in an object, whatever its case under
  Unicode case folding; an order's requester or a dispatched supplier with no `resourceType` or
  `id` spelled exactly, whose entry is never addressed by an id the record does not state) is
  refused `422`, the fidelity of the gateway's own edit (`a record read from the system of record
  cannot be carried as read`, and why), and no PAS request is sent.
  Most such records are answered before the splice, as in earlier releases, by the read that
  takes them from your system or the edit made to them first, with the status that answers them.
- **The facility's Provenance target (requester, UC-05):** carried exactly as the facility wrote
  it, whatever it names; the provider's gateway never rewrites or judges it. The report attached
  is one with an `id` spelled exactly (a report with none is never the one attached), and where
  several of the facility's Provenances name it, the one whose `target` also names it in the
  amendment (the relative form) is taken. The report rides
  under its own id at the amendment's base, so a `target` the facility wrote as its own
  `fullUrl` (its server's, or the federated query's `urn:shn:fedquery:<n>`) names no entry of the
  amendment, and the payer's `pas.update-provenance` check reads it so. Releases before
  v1.8.0 rewrote the `target` to the report's bundle-local id, an unregistered change, whatever
  it named.
- **UC-04's Provenance (requester):** the Provenance the provider's gateway builds for your
  supplemental report has an id of its own for each amendment (`prov-<the amendment's
  correlation>`, or `prov-` and a digest of it when that is not a FHIR id), so two amendments
  attributing one report never share one. Earlier releases
  gave it the bundle-local id every amendment shared.
- **Newly refused (requester, every PAS submission and amendment the gateway builds):** two edits
  of the gateway's own build that cannot be made, checked once right after the build, each refused
  `422`, the fidelity of the gateway's own build, with nothing sent:
  - A record the build addresses by its own `resourceType` and `id` (the Coverage, the payer's
    Organization, the Claim's provider) that states either only in another spelling (`"ID"`, say),
    or any record whose `resourceType` is spelled so. Such a record has no
    FHIR id, and the build would address it (its entry's `fullUrl`, and the references the Claim
    and the Coverage make to it) by an id the participant never gave: `a record read from the
    system of record cannot be carried as read: it states its resourceType or id only in another
    spelling`.
  - A record the build gives an id of its own (the order, the `QuestionnaireResponse`, and the
    Provenance of an amendment with no report) that spells its id another way, alone or beside its
    own `id`. The build's id would sit beside that spelling, and a body naming its id twice under
    case folding is one the network's message integrity does not seal, since it can be read two
    ways: `a record read from the system of record cannot be carried as read: the build's own id
    for it cannot be set beside the id it spells another way`. Once the build carries these records
    as written, a lone member spelled so is carried, as the rest of the record is. A record the build
    carries under its own id (the Provenance attributing a report, say) that names its id in two
    spellings is the participant's own ambiguity, never refused as the build's re-id.

  This is a deliberate change: earlier releases, depending on the request, built and sent such a
  request or answered it as the gateway's own `500`. A report, or the Provenance attributing it,
  spelled so is refused by the build itself (below); a person the Coverage names spelled so is,
  as before, refused `422` as a person the request cannot carry.
- **Newly refused (requester, UC-04 and UC-05):** an amendment whose report or Provenance the
  build cannot carry as written: one with no id (the gateway never mints one), one that is not
  exactly one JSON object (a member named twice or spelled in another case among them), one that
  is not UTF-8 or holds a lone surrogate escape, one past the build's own limits (16 MiB, nesting
  64 deep, 1,000,000 JSON tokens; the sealed PAS update is capped at 8 MiB in any case), or a
  bundle in which two entries of one type would share an id (FHIR bdl-7). Each is refused with
  `422`, the fidelity of the gateway's own build, and no amendment is sent. Earlier releases gave
  such records ids of their own. A UC-04 report with no id is refused before the build, `500
  supplemental report missing id`, as before.
- **Changed (payer):** the payer's gateway reads an amendment's Provenance `target` (the
  `pas.update-provenance` content check) by the SDK `Responder`'s rule: exactly `<type>/<id>` or
  exactly the supplemental entry's own `fullUrl`, either one version specific only at the
  resource's own `meta.versionId`. Newly matched: a version-specific target at the resource's own
  version. Newly not matched: a reference under another base that ends in the resource's type and
  id, which under FHIR R4 names another server's resource. The check is a content rule, as
  before: not run at `none`, recorded at `observe` and `structural`, refused at `strict`.
- **Not carried as written yet (requester):** the order (`ServiceRequest` or `DeviceRequest`)
  takes a bundle-local id and is re-encoded; the Coverage, the persons it names and the payer's
  Organization keep their `meta.profile` but are re-encoded, the Coverage's payor and beneficiary
  pointed at the request's entries; on an amendment with no report (UC-06, UC-07), the amended
  `QuestionnaireResponse` and its Provenance take bundle-local ids, the Provenance's `target`
  pointed at the `QuestionnaireResponse`; and the Claim's requesting provider (a
  `PractitionerRole` or `Organization`, which may be the order's requester or the dispatched
  supplier) is re-encoded as the build places it.
- **Compatibility:** a payer whose own system cannot resolve relative references sees its own
  system's refusal, carried as sent, for a request a provider's gateway from v1.8.0 builds. A
  facility's Provenance whose `target` is version specific is now carried so; a payer's gateway
  before v1.8.0 reads no version-specific target, so at `strict` it refuses that amendment
  (`pas.update-provenance`), where earlier requesters rewrote the target.

## A questionnaire response the gateway's own engine filled has its declared profiles asked for (v1.8.0)

- **Changed (module 1, the DTR questionnaire response checks):** a response the gateway's own
  engine filled (its managed `$populate` fill or its automatic fill) declares the gateway's own
  profiles, the line's DTR profile the gateway adds included. Each is now asked for at the
  response's DTR check, as the line's DTR profile already was: a validator lane that does not hold
  one refuses the response as a structural issue where the level refuses one (`structural`,
  `strict`), and records it at `observe`. As in releases before v1.8.0, it is read as a structural
  defect, never as a check that could not run. A profile your own `PROVIDER_DTR_POPULATE_URL`
  engine declared on a response it returned, and that the lane does not hold, is from v1.8.0 a
  check that could not run, as any profile a payload declares is: an `unavailable` finding at
  `observe` and `structural`, the gateway's own `500` at `strict`, where releases before v1.8.0
  refused it `422` at `structural` and `strict`.
- **The DTR profile the gateway adds** to a response it completes is the one its DTR check then
  asks for, at every line, so at every level that runs the check the response cannot reach a payer,
  alone or in a PAS Bundle, without its profile having been checked at its own line.

## The gateway builds on shn-sdk v1.9.0 (v1.8.0)

- **Changed:** the gateway pins shn-sdk v1.9.0.

## A profile a payload declares that the validator does not hold is a check that could not run (v1.8.0)

- **Changed (every `$validate` check the conformance level governs, ingress and egress, and
  certification):** a resource may declare in `meta.profile` a profile that no package your
  validator lane loads defines (a facility's own report profile, say). The validator then says it
  has not checked the resource against that profile. From v1.8.0 that is read as a check that
  could not run, with the verdict `unavailable`, never a pass and never a defect of the payload,
  and decided as every check that could not run is: nothing runs at `none`; at `observe` and
  `structural` an `unavailable` finding is recorded and the message carried; at `strict` the
  gateway refuses with its own `500`, saying `profile could not be checked: <profiles>`, named as
  the finding names them. Releases before v1.8.0 read it as a structural defect: recorded at
  `observe`, refused with `422` at `structural` and `strict`.
- **Only the payload's own declaration:** the validator's not-checked issue
  (`VALIDATION_VAL_PROFILE_UNKNOWN_NOT_POLICY`), read on its own, must name the payload's own
  `meta.profile` element, holding exactly the profile the issue names, and a
  `Validation_VAL_Profile_Unknown` quoting that profile beside it is read with it; for a `Parameters` body
  (a questionnaire package answer), which the gateway sends its validator wrapped in another
  `Parameters`, the element as the validator names it within that wrap. A profile the gateway
  asks the validator for explicitly stays an error, decided as a structural defect. Beside a
  structural error the payload is refused for that error wherever the level refuses one, and a
  Bundle entry's no-match summary does not follow from such a profile: it reads as it would
  without the profile beside it, and in certification, beside only such a profile, it keeps
  the line `invalid`.
- **Only a profile no line held:** where the gateway reads a payload at several lines (a payer's
  answer at its candidate lines, a certification's lines, and module 2's search for a
  questionnaire package answer's own line), a profile one line's validator lacks and another's
  holds (another IG line's own profile, say) was checked there: the line that lacks it reads as
  before, a structural defect, and the search for an answer's line moves on to the line that
  holds it. Only a profile no line the gateway consulted holds is a check that could not run; a
  line that did not answer or stopped without a verdict held nothing, and is an outage, as
  always.
- **Where else the verdict shows:** the observer's `validate.result` detail says `validator
  unavailable`, and the `crd.embedded.validated` outcome is `unavailable`, for an embedded resource
  declaring such a profile (the observer reports each line's validator alone: where another line
  held the profile, it says `validator unavailable` for the line that lacks it while the check's
  finding is structural); module 2's search for a questionnaire package answer's own line
  records `E-08:check-could-not-run` only when no line it searched held the profile.
- **A translated payload:** module 2's check of a payload it translated between IG lines, refused
  at every level, refuses one declaring such a profile with the gateway's own `500` saying so,
  where releases before v1.8.0 refused it `422` as a structural defect.
- **Finding:** a finding gains `unresolvedProfiles`, naming the profiles the payload declares
  that the validator does not hold, on an `unavailable` finding they made unavailable and on an
  invalid one beside the defect that decided it. Each profile is named by its size and SHA-256,
  never as written, like every other payload-quoted string a finding keeps: the digest is the SHA-256 of the profile URL's bytes as
  declared, so you match it by hashing your own profiles' URLs. At most eight are named, sorted,
  and the rest counted (`and N more`).
- **Certification:** a `certify:` line whose lane does not hold a profile the payload declares,
  and found nothing else, is `unavailable` with `error` `profile unavailable: <profiles>` (two
  named at most); beside unchecked terminology or a regex check that could not run, the profiles
  are counted (`profiles unavailable: <n>`).
- **Go API:** `validatorissue.ProfileUnknownNotPolicy` and `validatorissue.ProfileUnknown` name the
  two issues; `engine.ConformanceFinding` gains `UnresolvedProfiles`;
  `engine.UnresolvedDeclaredProfilesForTest` is test-only introspection, like
  `engine.ClassifyFHIRForTest`.

## An adaptive questionnaire's rounds stay on the network (E-12) (v1.8.0)

- **Added (registered edit E-12, `dtr-adaptive-address-rekey`):** on a `$questionnaire-package`
  or `$next-question` answer a provider's gateway relays to its own DTR client, it re-keys each
  adaptive address the payer's gateway tagged to its own ingress:
  - a `valueUrl` to `<ingress base>/dtr/payer/<payer>/<line>/<tag><remainder>`, the remainder
    after the payer's base kept byte for byte;
  - a `valueBoolean` `true` to `<ingress base>/dtr/fetch-server/<payer>/<line>/<tag>`.

  The answer names the edit in `X-SHN-Edited` and loses its `ETag`. The re-key is made even where
  a signature covers the address, so the payer's signature over a re-keyed answer no longer
  verifies in the provider's copy, as the provider's over a restored request no longer verifies
  in the payer's (E-13). It is made only toward a payer whose gateway declares the `v1opsub`
  request frame.
- **Added (`editsNotMade`):** for an adaptive address not re-keyed, carried as sent:
  `E-12:payer-gateway-older`, `E-12:not-the-rounds-address`, `E-12:contained-in-package-response`,
  `E-12:request-carried-a-questionnaire`, `E-12:not-under-base`, `E-12:escaped-address`,
  `E-12:base-spelled-differently`, `E-12:unreadable-tag`, `E-12:unclean-remainder`,
  `E-12:unreadable-address`, `E-12:unreadable-answer` and `E-12:address-not-writable`.
- **Added (provider ingress, `dtr-questionnaire-fetch`):** three routes for the rounds, on the
  package's own leg, credential and scope: `POST /dtr/payer/{payer}/{rest...}` (the address E-12
  writes), `POST /dtr/fetch-server/{payer}/{line}/{tag}/Questionnaire/$next-question` (a `true`
  made explicit) and `POST /Questionnaire/$next-question` (routed by the one adaptive address in
  this gateway's form that the round's contained Questionnaire carries). A round is forwarded
  naming its address (`operationSubpath`), and the payer's gateway delivers it there only when
  its tag verifies. A call the package route refuses for its credential or key store is refused
  the same way. The rounds' own checks refuse as `routing`, apart from a content coding
  (`integrity`), an input or patient that cannot be bound (`authority`), a patient the system of
  record does not hold under `REQUIRE_KNOWN_MEMBERS` (`conformance`) and another patient at
  `strict`. CONFIGURATION lists them in order, per route.
- **Added (provider ingress):** the CapabilityStatement at `GET /metadata` lists SDC's
  `$next-question` beside `$questionnaire-package`. A client still calls each round at the
  `questionnaireAdaptive` address the package names, as DTR 2.2.0 has it do.
- **Added (payer):** a payer's gateway declares the request frames it serves, `v1opsub` among
  them, in the capability declaration it makes to the registrar at each start, so providers'
  gateways re-key addresses toward it and send it rounds. A provider's gateway declares no
  request frames of its own. A gateway rolled back to an earlier release gives the declaration
  back at its first start.
- **Added (payer):** a round framed at another line than its address names is delivered at the
  address's line and recorded as a line carry (`contract.line-carried`, `LineCarried` `request`).
- **Changed (payer):** a payer's gateway states no address tags on a `$questionnaire-package`
  answer at another DTR line than the one the request claims. The tag would bind its own line
  while the provider's gateway wrote the claimed line into the address, so every round would be
  refused. The address is carried as sent instead (`E-12:not-under-base` at the provider's
  gateway), and the client calls the payer directly. A request carried but answered at the line
  it claims is tagged as usual.
- **Upgrade note (provider):** make the three round routes reachable at the ingress base before
  upgrading. A provider whose own proxy, WAF or load balancer admits only the routes earlier
  releases served must add them. E-12 rewrites every tagged adaptive address to one of them and
  has no opt-out, so a proxy that blocks them blocks every round.
- **Changed (monitoring):** the HTTP server metric names the three new routes, so its series
  bound rises by three method-route pairs.
- **Changed (docs):** the provider's attachment-request Task section no longer says an adaptive
  questionnaire's rounds go outside the network.

## An amendment carries a facility's report with only its subject.reference re-pointed (E-14) (v1.8.0)

- **Changed (requester, UC-05):** when the gateway attaches a facility's report, read on the
  federated-query leg, to a prior-authorization amendment it builds, the only change it makes
  to the report is the new registered edit E-14 (`facility-report-subject-rekey`): the report's
  `subject.reference` is replaced with the Claim's patient reference. The `display`,
  `identifier` and `type` of its `subject`, and every other byte of the report, are the
  facility's as they reach the build. Releases before v1.8.0 replaced the whole `subject` with
  `{"reference":<the Claim's patient>}`, dropping its other members, and named no edit. The
  SDK's PAS update builder carries the report and the facility's Provenance as written (see "A
  PAS request the gateway builds carries the report, its Provenance and the prior Claim as
  written").
- **Precondition, unchanged:** the edit is made only once the report, and the Provenance that
  attributes it, are shown to be about the Claim's patient. A report about anyone else is
  refused with `422`, as before, with no edit made.
- **Carried as sent:** a report whose `subject.reference` is exactly the Claim's patient reference,
  and one whose `subject` names the member by identifier alone. Releases before v1.8.0 turned
  an identifier-only subject into a reference; v1.8.0 carries it as the facility wrote it.
- **Newly refused:** a report a signature covers (in the report, or in the facility's signed
  `Provenance` that attributes it), when the edit would change it, with
  `422 signed content cannot be edited (E-14, <carrier>)`, and no amendment is sent. Releases
  before v1.8.0 replaced the subject of a signed report. A signed report already naming the
  Claim's patient needs no edit and is carried as the facility wrote it.
- **Access line:** an amendment that carries a report E-14 changed names `E-14` in
  `relayEdits` and `requestEdits`, before any `E-06`. It stays `ownership: authored` with its
  `builder`.
- **Go API:** `relay.EditFacilityReportSubjectRekey` (`E-14`) is registered on
  `pas-claim-update`, on `DiagnosticReport.subject.reference`, and is an input edit
  (`relay.InputEditIDs` is `E-06`, `E-14`).

## A payer's gateway tags its adaptive questionnaire addresses and restores them (E-13) (v1.7.0)

- **Added (`dtr-questionnaire-fetch`):** on a 2xx answer to a framed `$questionnaire-package` or
  `$next-question` request, a payer's gateway states, inside the sealed answer frame, the base it
  delivered the operation under (`operationBase`), when an adaptive `valueUrl` in the answer is
  under it. It also states a tag for each adaptive `$next-question` address it issues
  (`operationAddressTags`), on the rules CONFIGURATION states: a `true`, and a `valueUrl` spelled
  exactly as that base followed by a clean remainder and written without JSON escapes. The answer is relayed exactly as the payer's system sent it. A provider's
  gateway reads the headers only from the release that turns on its re-key of the address
  (registered edit E-12). A header that cannot be carried is named in the exchange record's
  `answerHeadersNotCarried`.
- **Added:** a `$next-question` round that names its address (`operationSubpath`) is delivered at
  that address only when its tag verifies for the provider that sent it. Otherwise it is refused
  `422 not an address this payer issued, or its base or key changed; fetch the package again`,
  recorded as `routing`. A package request naming an address is refused `400`.
- **Added (registered edit E-13, `dtr-adaptive-address-restore`):** on `dtr-questionnaire-fetch`,
  `cdex-attachment-submit`, `pas-claim`, `pas-claim-update` and `pas-claim-inquire`, a payer's
  gateway restores an adaptive address a provider's gateway re-keyed, whose tag it issued to that
  provider and verifies, to the bytes the payer's system wrote. It does so before forwarding the
  request to that system.
  - The restore is made even where a signature covers the address, so that signature no longer
    verifies in the payer's copy.
  - The forward names the edit in `X-SHN-Edited`.
  - A provider's gateway does not re-key the address in v1.7.0. From the release that makes
    E-12, it re-keys an address only toward a payer's gateway that declares the `v1opsub`
    request frame, which v1.7.0 does not. So no request carries an address to restore yet.
- **Added (`editsNotMade`):** for a re-keyed address naming this payer that the restore cannot
  make, carried as sent: `E-13:unclean-remainder`, `E-13:not-verified` and
  `E-13:unreadable-request` (an address that cannot be rewritten). A request the payer's gateway
  cannot read as JSON is refused `400` by the leg's own read before the restore, so it records no
  E-13 reason.
- **Added (observer, full):** `dtr.adaptive-address-carried`, for an address in the re-keyed form
  that names another payer, carried as sent. It carries the event's kind, direction, leg and
  correlation only.
- **Changed (STABILITY):** a third recorded exception covers E-12 and E-13, at the adaptive address
  only, on the legs named above. The only edits the gateway may make to signed content are now
  E-10, E-11, E-12 and E-13.

## Registered edit ids for an adaptive questionnaire's address (v1.7.0)

- **Go API (additive):** `relay.EditDTRAdaptiveAddressRekey` (`E-12`,
  `dtr-adaptive-address-rekey`) and `relay.EditDTRAdaptiveAddressRestore` (`E-13`,
  `dtr-adaptive-address-restore`) are registered in the relay's closed edit set. The gateway does
  not make E-12 in v1.7.0; it makes E-13 only on an address a provider's gateway re-keyed
  with E-12.

## The gateway builds on shn-sdk v1.8.0 (v1.7.0)

- **Changed:** the gateway pins shn-sdk v1.8.0.

## Pre-Hub refusals that recorded no rule now name it (v1.7.0)

- **Access line and exchange record:** three refusals a gateway makes before the request
  reaches the Hub, which recorded `refusal.rule` `other`, now name their rule.
  - **An origination body over the network's limit:** `413` on the module origination routes
    (`/scenario/…`) that read their body against the limit, now `routing` (the rule of every
    size refusal) with `refusal.reason`.
  - **A payer without framed DTR operations at the DTR package route:** `502`, now `routing`
    with its reason, as module 1's origination records it.
  - **A member your system of record does not hold, under `REQUIRE_KNOWN_MEMBERS=true`:** on
    the CRD, DTR package request, PAS submission and inquiry, coverage eligibility and federated
    query routes, now `conformance`, as the CDex routes already recorded it: a check the
    participant opted into, so it carries no reason. Without the setting, such a member is
    bound from the request and carried, as before.
- **Unchanged:** every answer's status and bytes.
- **Documentation:** `REQUIRE_KNOWN_MEMBERS` is documented for every route that binds a
  member, not only the CRD, DTR and PAS legs.

## A refusal before the Hub records its reason (v1.7.0)

- **Access line and exchange record:** a refusal the gateway makes of its own participant's
  call before the request it refuses reaches the Hub now carries `refusal.reason` on its
  access line, and `RefusalReason` on its `engine.ExchangeRecord` (on a module's origination
  route, an earlier leg of the same call may have been sent). This covers refusals for authentication or
  scope at an ingress, message integrity, authority read from the body, routing with no
  recipient, and size.
  - The reason is the gateway's own fixed refusal sentence: the answer the caller is given,
    or the fixed sentence in it when the answer adds a detail (an identifier, a member name,
    a count, the contract lines). It is never a value from the request, a credential or patient data; a value the
    gateway has not registered is written as `other`.
  - The field is core; its sentences may be reworded or added to in a minor release, so
    decide by `refusal.rule`.
  - Such refusals reach no Hub record, so the gateway's own line and record keep them.
- **Unchanged:** every answer's status and bytes. Refusals of a leg received from the network,
  refusals by the Hub, a peer or the Authorization Framework, and a refusal of an answer that
  came back from the network carry no reason.

## A payer's attachment-request Task at the plain Task endpoint, routed by its owner (v1.7.0)

- **New (payer, `PAYER_DAVINCI_INGRESS`):** your system can create the Task with
  `POST {PAYER_DAVINCI_INGRESS_BASE_URL}/Task`. The gateway routes it by the organization its
  `Task.owner` names: the NPIs the owner states on the owner reference, on the `organization` of
  the PractitionerRole it contains, or on a contained Organization that the owner or that role's
  `organization` names. It goes to the one
  registered provider the network attests them for. The practitioner's NPI is never routed on,
  an identifier in another system names no one, and an NPI attested for no provider is passed
  over when another names a provider.
- **Refused `422`, on `routing`, before the Task crosses the network:**
  - an owner that cannot be read;
  - an owner that names no organization NPI the network attests for a provider;
  - an owner whose NPIs name different providers. The network never picks one.

  Each refusal points to the providers' bases, which work as before. A Task routed to a provider
  that does not take the request is refused by the Hub, `422` on `routing`, as at its base.
- **Records:** exchange records name the route `cdex-request` (`RouteCDexRequest`, new in the
  engine). The observer tag is `cdex-request-ingress`, as at a provider's base.
- **Hosted payers:** the tenant's edge forwards `POST /Task` once the tenant runs shn-gateway v1.7.0 or later.
- **STABILITY.md:** `POST /Task` is now listed once per role, `POST /Task (provider)` for the
  federated query and `POST /Task (payer)` for this route, each classed by its own workstream.

## A payer's attachment-request Task at a provider's base: the provider's identifiers and the owner (v1.7.0)

- **Listing (payer, `PAYER_DAVINCI_INGRESS`):** each entry of `GET /cdex/providers` now also
  carries `identifiers`: the organization NPIs the network attests for that provider, each a
  `{"system","value"}` pair, as the public holder feed serves them. It is omitted for a provider
  attested for none.
- **The owner (payer):** the gateway now reads the organization NPIs `Task.owner` states, on the
  owner reference, the `organization` of the PractitionerRole it contains, or a contained
  Organization that the owner or that role's `organization` names. The practitioner's NPI is
  never read for this. When one is an NPI the network attests for another registered provider,
  or the owner cannot be read, the gateway records the new observer event `cdex.owner-differs`,
  with no identifier. The Task is carried to the base's provider as sent, as before.
- **Reading the Task (`pa/cdextask`):** `Owner.ContainedOrganization` is the Organization a
  `Task.owner` reference, or its contained PractitionerRole's `organization`, names when the Task
  contains it, with its identifiers. Before, an owner naming one read as an unreadable
  PractitionerRole, and a role's contained organization was not read.

## A payer's attachment-request Task may ask for a questionnaire (v1.7.0)

- **Added (`cdex-attachment-request`, evolving):** the leg now also takes a CDex 2.1.0 Task
  Attachment Request coded
  `http://hl7.org/fhir/us/davinci-pas/CodeSystem/PASTempCodes#attachment-request-questionnaire`,
  a request for a questionnaire to be completed, besides one coded `attachment-request-code`.
  The payer's gateway and the provider's gateway take it alike. It is carried exactly as the
  payer's system sent it, apart from its `payer-url`, which the provider's gateway re-keys to its
  documentation return path (registered edit E-11, `cdex-task-return-rekey`), as for a request by
  code. That includes the questionnaire canonical in its `questionnaire-context` input and any
  `signature-flag` input. The canonical is the payer's identifier for the questionnaire, so it is
  never rewritten. Before, such a Task was refused `403` (`authority`) at both gateways. Your
  system fetches the questionnaire through its gateway's `$questionnaire-package`, on the
  network. An adaptive questionnaire's `$next-question` rounds go to the address its
  `questionnaireAdaptive` extension names, the payer's own system, outside the network.
- **Unchanged:** a Task with any other code is refused `403` with
  `the Task's code is not one this leg carries`, recorded as `authority`, at every conformance
  level. That includes the CDex data requests (`data-request-code`, `data-request-query`,
  `data-request-questionnaire`), either taken code under another system, and a Task with no code.
  The refusal's text now names both codes the leg takes.

## A provider-data request carries its evidence for a member your system keys by its own record id (v1.7.0)

- **Fix (requester, `ORIGINATION_PROFILE=provider-data`):** when your system of record holds the
  member's `Patient` under its own record id rather than the member id, the gateway names the
  patient by the member id in the prior-authorization request it builds. Registered edit E-06
  (`evidence-subject-rekey`) now also covers the clinical records it reads from your system to
  complete that request. For each `Condition`, `Observation`, `ClinicalImpression`, `Goal` or
  `DiagnosticReport` the request references, a record whose own `subject.reference` is exactly
  that record id is re-pointed to `Patient/<member id>`. Nothing else in the record changes, and a
  resource contained in it is not edited. Before, every such request was refused with
  `502 PAS evidence linkage failed`, after the CRD and questionnaire legs had gone out. That
  applied on each submission and update, at every conformance level.
- **Refused:** a record naming anything else, including another patient and a versioned or
  absolute reference, is refused with `502 PAS evidence linkage failed`.
- **Newly refused:** a record naming `Patient/<member id>` while your system holds the member
  under another id. In your system's own numbering it is another record. It was carried before;
  it is now refused with `502 PAS evidence linkage failed`. One a signature covers is refused
  with `422 signed content cannot be edited (E-06, <carrier>)`, as the supplemental report is.
- **Access line:** a request the gateway built that carries a record E-06 re-pointed (these
  records, or the supplemental report an update carries) now names `E-06` in `relayEdits` and
  the exchange record's `requestEdits`. It stays `ownership: authored` with its `builder`, since
  the edit is made to the record before the build. Through the registered transform it names
  `["E-06","E-09"]`. Earlier releases re-pointed the supplemental report's subject but did not
  name the edit there; the provider-data evidence is re-pointed only from v1.7.0, as above.
  A request whose records your system already names by the member id names nothing.
- **Unchanged:** a system that holds the member's `Patient` under the member id, a request that
  references no clinical record, how the supplemental report is re-pointed and refused, the
  `demo` profile, and your Da Vinci ingress and relays.
- **Go API:** `relay.EditEvidenceSubjectRekey` (`E-06`) is registered on `pas-claim` as well as
  `pas-claim-update`, on the five records' `subject.reference`. `relay.InputEdited`,
  `relay.InputEditIDs` and `Payload.InputEdits` are new: they note on the gateway's own message
  the registered edits made to a record its build carries (`E-06` alone). `relay.Rule` gains
  `InputEdits`, the input edits a transmit admits.

## A prior-authorization inquiry your gateway builds carries a dependent's parent (v1.6.0)

- **Behavior change (requester, `ORIGINATION_PROFILE`):** the inquiry the gateway builds to
  continue a pended authorization (`POST /scenario/pa/inquire`, and a route's own `?wait`)
  carries a dependent's parent as the submission does: a person the member's Coverage names as
  its `subscriber` or `policyHolder` by a reference to a `Patient` record of its own. The gateway
  reads that person's record from your system of record by the submission's rule, from the
  Coverage it reads again for every inquiry, and the inquiry carries it as a `Patient` entry of
  its own, your record's own bytes, the Coverage's party by shn-sdk's `CoverageEntryParties`
  (shn-sdk v1.6.0's `PASInquiryRecords.CoverageParties`). Before, the inquiry carried the
  Coverage alone, with a `subscriber` naming no entry of it, which a payer's gateway at `strict`
  refused as `patient.mixed`.
- **Refusals, on `POST /scenario/pa/inquire`, before the inquiry is sent:**
  - a person the Coverage names whose record your system does not hold, or whose record cannot
    ride the inquiry (shn-sdk's `ErrPASCoveragePartyNotCarried`, in its words): `422`, recorded
    as `fidelity` at stage `build`;
  - your system failing to answer the read, or answering with another record than the person's:
    `503` or `502`, recorded as a backend failure.

  On a route's own wait, either keeps the payer's pend and its continuation, as any inquiry that
  cannot be made does: the inquiry is not sent, and the observer event `pa.inquiry-failed` names
  why.
- **Unchanged:** a member who is their own subscriber, or a Coverage naming its parent as a
  contained `Patient`, is inquired about as before.
- **Changed:** the gateway pins shn-sdk v1.6.0.

## The integration guide covers the CDex documentation legs (v1.6.0)

- **Documentation (`docs/INTEGRATION.md`, "Documentation for a prior authorization (CDex)"):**
  the guide now says how a provider sends documentation to a payer (`$submit-attachment`, from
  v1.1.0) and how a payer asks a provider for it (the CDex Task Attachment Request, from v1.5.0):
  what each side sets, where a payer's system creates the Task, and what reaches a provider's
  system, linking each to its section of `docs/CONFIGURATION.md`. The "Native Da Vinci ingress"
  section's note that a signature inside a message travels untouched now names the re-keyed
  documentation return address as the exception. Nothing a gateway does changes.

## The stability promise and configuration guide name the release each statement applies to (v1.6.0)

- **Documentation (`STABILITY.md`, `docs/CONFIGURATION.md`):** statements that named their
  release relative to the reader, or named none, now name the release they apply to. Nothing a
  gateway does changes.

## A request your gateway builds names the member in a self-subscriber's Coverage slots (v1.6.0)

- **Fix (requester, `ORIGINATION_PROFILE`):** when your system of record names the member's
  `Patient` by its own record id rather than the member id, the requests the gateway builds name
  the patient by the member id. That re-key now also covers a Coverage's `subscriber` and
  `policyHolder` that name the member's own record, as well as its `beneficiary`. Before, such a
  Coverage named the subscriber by your system's record id, a record the request did not carry:
  - on the CRD request's prefetch `coverage`;
  - on the questionnaire-package request's `coverage`;
  - on the prior-authorization inquiry the gateway builds to continue a pend
    (`POST /scenario/pa/inquire`, and a route's own `?wait`). With shn-sdk v1.6.0's inquiry
    builder, such an inquiry would otherwise be refused as naming a person whose record was not
    supplied.
- **Unchanged:** the PAS submission and amendment, which already named the member in each slot;
  a slot naming another person, such as a dependent's parent; and a system that names the
  member's `Patient` by the member id.

## Another patient a request names is recorded under an identity it binds to, or left out and counted (v1.6.0)

- **Changed:** when the network reads the involved list, a patient a request names that your
  system of record does not hold as a member is never recorded under an identifier derived from
  its id alone: it is left out of the involved list (counted as `involvedOmitted`, reason
  `unknown-member`). Before, it was recorded under such an identifier, which names no one the
  network knows: a patient named by your system's record id, or by another server's, was
  recorded under an identifier derived from that id. On coverage eligibility, a patient a
  request carries as a Patient under that id or member identifier with a birth date and family
  name of its own is still recorded under the identifier derived from them; on every other leg
  it is left out and counted (below). A patient your system holds as a member is recorded under
  its held identity, as before.
- **Changed:** on PAS submit and update, the leg's own patient is decided by the request's
  structure alone, from the operative (first) Claim, as the leg's own binding reads it: the name
  its `patient` reference reads as, and, when that reference resolves to exactly one Patient
  entry (by the entry's `fullUrl`, or a `Patient/<id>` reference to the entry's id), that
  entry's `fullUrl`, id and member identifiers. None of these is recorded, or counted as left
  out, as another patient, unless another Patient the request carries goes by it too. Every other patient a PAS request names is recorded
  only under the identity your system of record holds for it, and is otherwise left out and
  counted: on PAS a Patient carried with demographics but not held is no longer recorded under
  an identifier derived from them.
- **Changed:** on CRD, DTR and the PAS inquiry, another patient a request names is recorded only
  under the identity your system of record holds for it (as on PAS submit and update, above), and
  only when nothing the request carries ties that name to the leg's own patient: every other
  patient is left out and counted (`unknown-member`), a Patient the request carries with a birth
  date and family name of its own but not held included, so none is recorded under an identifier
  derived from the request. A name is tied when some Patient the request carries, however it carries it
  (contained, in a Bundle entry with or without an id of its own, or as a Coverage's party), goes
  by it and by one of the leg's own patient's names, or by a name tied in turn: by its id, a
  `fullUrl` naming its id, or an identifier's value in any system. The leg's own patient's names
  are what the leg's binding reads it by: on CRD `context.patientId` (a `Patient/` prefix taken
  off), whether or not another resource references it, and never recorded as another patient.
  A name the request gives a patient that cannot be identified, or whose read fails, may be the
  leg's own patient read another way, so names tied to it are left out too (for a failed read,
  `system-of-record-unavailable`), and so are names tied to a member past the 32 members one
  request's pass reads, which is never read (`overflow`). Each distinct Patient the request carries
  under the leg's own patient's names beyond the first is counted too, never folded silently into
  the leg's own patient. When the involved pass runs out of time before it has followed every
  tie, no other patient is recorded for the request: each is counted (`budget`).
- **Known omissions, accepted:** on those legs, another patient your system of record does not
  hold, and a held one tied to the leg's own patient's names (its own member number on the leg's
  own Patient, a second Patient under its name that agrees with the first, or a Coverage's party
  that goes by the same name), are counted as left out. A single Patient the request carries under
  the leg's own patient's name is the leg's own patient, as the leg's own binding reads it.
- **Changed:** a Coverage's `subscriber` or `policyHolder` names no involved patient on any leg,
  even when it names the person by a bare reference the request does not carry (a dependent's
  parent, as a request your gateway builds sends it on CRD and DTR). A contained party, and on PAS
  a party carried as an entry of its own, were already no member.
- **Known omissions, accepted:** a recorded patient is never another person, so these are left
  out and counted rather than risk a wrong name:
  - on PAS, another patient carried with demographics that your system of record does not hold;
  - on PAS, a name the leg's own patient goes by that another Patient the request carries goes
    by too, `Claim.patient`'s own included;
  - on PAS, the leg's own patient's entry names other than `Claim.patient`'s own, when
    `Claim.patient` resolves to no entry or to several (for example, when it names the entry by
    its member identifier rather than its id or `fullUrl`);
  - on coverage eligibility, the leg's own patient named in a later request of a batch without
    the Patient that request's binding reads.
- The subject binding of every leg is unchanged: a member your system does not hold is bound as
  before, from the member id and the Patient the request carries, unless `REQUIRE_KNOWN_MEMBERS`
  is set.

## The configuration docs say which gateways read REQUIRE_KNOWN_MEMBERS (v1.6.0)

- **Documentation (`docs/CONFIGURATION.md`, "Members your system of record does not hold"):**
  a provider's and a payer's gateway read `REQUIRE_KNOWN_MEMBERS` wherever they bind a patient a
  request names, the federated query at a provider's ingress and the CDex attachment request
  included. A facility's gateway answers only the federated query, and a PHG's only the
  patient's questionnaire package; on that leg each refuses a patient its system of record does
  not hold (`403`), at every level, whatever the setting. Nothing a gateway does changes.

## A provider's gateway carries the payer's attachment request to its own system (v1.5.0)

- **Added (evolving):** from v1.5.0, `PROVIDER_CDEX_TASK_URL` names your system's own Task
  endpoint. With it set, a provider's gateway declares `cdex-attachment-request`, serves the
  route the Hub delivers it on, and carries the payer's Task to that endpoint. It requires the
  forward's SMART Backend Services credentials, `PROVIDER_CDEX_TOKEN_URL`,
  `PROVIDER_CDEX_CLIENT_ID` and `PROVIDER_CDEX_SCOPE` (no default) with either
  `PROVIDER_CDEX_CLIENT_KEY` and `PROVIDER_CDEX_CLIENT_ALG` (`ES384`, `RS384` or, on this
  setting only, `RS256`; `PROVIDER_CDEX_CLIENT_KID` optional, no `kid` sent without it) or
  `PROVIDER_CDEX_CLIENT_SECRET`, and `PROVIDER_DAVINCI_INGRESS` with its base URL. A gateway
  with any of them missing, or of another role with any of them set, does not start.
- **Added:** the Task reaches your system as the payer sent it but for its `payer-url`, which is
  re-keyed to your gateway's documentation return path for the payer that sent it (registered
  edit E-11, disclosed by `X-SHN-Edited: cdex-task-return-rekey`), and with
  `X-SHN-Requester: <payer participant id>; identifiers="<system>|<value> …"` naming that payer
  and the identities the network attests for it. A Task whose `requester` identifier is not one
  of them, or cannot be read, is carried and noted as the observer event
  `cdex.requester-differs`. Your system's answer, a `201` or an error, reaches the payer as your
  system wrote it.
- **Added:** before the Task is sent, your gateway refuses, at every conformance level, a body
  that reads two ways (`400`, integrity), one that is not a Task or whose `Task.code` is not
  `PASTempCodes#attachment-request-code` (`403`, authority), and a Task naming no one member
  number (`422`, authority); your gateway binds the member number against your system of record,
  as on every delivered leg. A Task whose `payer-url` cannot be re-keyed is carried as sent and
  the exchange record says why (see the `payer-url` re-key entry); only a re-key with no return
  path to write, for a payer whose participant id cannot form one, or one that fails its own
  verification, is refused `422` on the fidelity of SHN's own edit, and the Task is not sent.
- **Added:** the forward, its token request included, is bounded at 25 seconds, as a payer's
  gateway bounds its calls to its own system by default, so a provider's system that does not
  answer is answered to the payer inside the network's leg budget: `504 the provider's system …
  in time`. A token endpoint that does not answer in 10 seconds, the token client's own timeout,
  reads as `502 the provider's system could not be reached`.
- **Added:** the endpoint kinds `cdex-task` and `cdex-task-token` for the forward and its token
  endpoint, checked at boot like every outbound setting.
- **Note:** a hosted provider tenant takes it the same way on SHN Cloud, authenticating with
  `PROVIDER_CDEX_CLIENT_SECRET` or with a key SHN Cloud mints for it (`PROVIDER_CDEX_CLIENT_ALG`);
  the client assertion carries no `x5c`. A provider the network's provisioning registers itself
  cannot take the leg yet.

## A payer's attachment-request Task's payer-url is re-keyed to the network return path, even where signed (v1.5.0)

- **Before you upgrade:** this is a second edit the gateway makes to signed content, after the
  PAS pend's re-key, recorded as its own exception in `STABILITY.md`. It applies only to the
  payer's attachment-request leg (`cdex-attachment-request`), which is new in v1.5.0.
- **Added:** as a provider's gateway carries a payer's attachment-request Task to its own
  system, it replaces the `valueUrl` of the Task's one `payer-url` input with its own
  documentation return path for the payer that sent the Task (registered edit E-11,
  `cdex-task-return-rekey`), so documentation the provider sends there reaches that payer
  through the network. The value is rebuilt from that payer's network identity, never read
  from the Task. It is made by default, even where a signature covers the `payer-url`; that
  signature then no longer verifies in the provider's copy, and the forward names the edit, and
  any signature it broke, in `X-SHN-Edited`
  (`cdex-task-return-rekey; signed="<signatures>"`).
- **Added (record):** a Task the gateway cannot re-key is carried as the payer sent it, and the
  exchange record's `EditsNotMade` says why:
  - `E-11:no-structural-payer-url`: its one `payer-url` is not a non-empty `valueUrl`.
  - `E-11:unreadable-payer-url`: it has several `payer-url` inputs, or an input that cannot be
    read, so which address to re-key is unknown and none is.
  - `E-11:payer-does-not-take`: the payer is not known to take the documentation submission.

  A Task whose return path cannot be written (a payer whose participant id cannot form one), or
  whose re-key fails its own verification, is refused `422` as a fidelity refusal of the
  gateway's own edit, and is not sent.
- **Unchanged:** every other edit of signed content is still refused `422`, and E-10 and E-11
  are made only at a `payer-url`.

## A payer's own system creates the attachment-request Task at a provider's base on its gateway (v1.5.0)

- **Added (evolving, payer):**
  - **The ingress.** `PAYER_DAVINCI_INGRESS=1` mounts the payer-side Da Vinci ingress for the
    `cdex-attachment-request` leg. It needs `PAYER_DAVINCI_INGRESS_BASE_URL` and
    `INGRESS_CLIENTS_FILE`, by the provider ingress's all-or-nothing rule, and a gateway of any
    other role refuses to start with it set.
  - **Where your system posts.** Your system creates a CDex 2.1.0 Task Attachment Request at a
    provider's base on the gateway, `POST {PAYER_DAVINCI_INGRESS_BASE_URL}/cdex/provider/{provider}/Task`,
    and the gateway sends it through the network to that provider. `GET /cdex/providers` lists the
    bases of the registered providers whose gateways declare the leg, which a provider's gateway
    does only once it is configured to take the Task. There is no plain `POST /Task`:
    a Task names its provider only by an identifier the network does not hold for registered
    providers.
  - **Authentication.** It uses SMART Backend Services from the gateway's own `POST /oauth/token`.
    The Task routes take only a bearer granted exactly `system/Task.write`, which
    `/.well-known/smart-configuration` advertises on a payer's gateway. A client registered with no
    scopes is registered for it; one whose scopes leave it out refuses the gateway's start.
  - **Refusals**, made by the network at every conformance level and recorded as refused by
    `payer-gateway`:
    - a bearer without the scope: `403 insufficient_scope` (`authority`);
    - a body that reads two ways: `400` (`integrity`);
    - not a Task, or a `Task.code` other than `PASTempCodes#attachment-request-code`: `403`
      (`authority`);
    - a base naming no registered provider: `422` (`routing`);
    - a Task that names no one member number for `Task.for` (an identifier typed
      `v2-0203#MB`, on the contained Patient or on `Task.for.identifier`): `422`
      (`authority`). The patient is bound by that number. For a member your system of record
      does not hold, the identifier derives as on the provider's CDex submission: from the
      number alone, unless a carried Patient has the number as its `id` or under
      `urn:shn:member`. In that reading, a number shared with another person the Task carries,
      with no Patient of the member's own, is also `422` (`authority`);
    - a provider's answer that repeats a member name: `502` (`integrity`). It can be read two
      ways; an answer is otherwise relayed as the provider's side sent it.
  - **No `Location`** is added to the answer.
- **Changed (record):** a payer's gateway records a refusal on its own ingress as refused by
  `payer-gateway`. Until this ingress, only a provider's gateway had one.
- **Additive:**
  - the exchange route `cdex-request-base` and the observer tag `cdex-request-ingress`.
- **Additive (Go API):**
  - package `pa/cdexroute`: `cdexroute.ProviderBase` and `cdexroute.ProviderPrefix`;
  - `engine.TaskWriteScope`.

## A leg goes only to a gateway of the role that answers it (v1.5.0)

- **Added:** a gateway that receives a leg whose row names another role for its recipient (a
  misrouted or injected envelope) refuses it `422` before reading its token or calling its
  system (`this gateway cannot take <leg>: it is a <role> gateway, and <leg> is answered by
  <roles>`), recorded as `routing` and as its own refusal, at every conformance level. Before, a
  payer's gateway that received a provider's leg answered it with that leg's handler.
- **Added:** the network's Hub refuses a leg to a recipient registered with another role than
  the leg's row names for its recipient, before reaching it. Your caller gets that `422` with the
  Hub's reason as it stands (`the recipient cannot take <leg>: it is registered as <role>, and
  <leg> is answered by <roles>`), as for a leg the recipient does not take, recorded as refused by
  the Hub on `routing`.
- **Changed (record):** on the requester's gateway, a refusal by the recipient's gateway that the
  Hub relays is recorded as refused by the gateway of the role the leg's row names for its
  recipient: `provider-gateway` for the payer's attachment request, `payer-gateway` for every
  leg a payer answers, as before. A facility's or PHG's gateway has no refusing party of its own yet,
  so a refusal by one now reads `other` where it read `payer-gateway`.
- **Changed (record):** an answer over the size this gateway reads is recorded as this gateway's
  own refusal, whichever role sent the leg. It read `provider-gateway` on every gateway.
- **Changed:** when the Authorization Framework does not answer, the `503` reads `the
  authorization service could not be reached, so this leg was not sent to the recipient`, where it
  named the payer: a payer's gateway sends a leg to a provider too.
- **Changed:** a provider's gateway serves the route the Hub delivers legs on, and needs the
  Hub's transport key, only once it takes a leg the network delivers to it: from v1.5.0, the
  payer's attachment request, with `PROVIDER_CDEX_TASK_URL` set. Without it, a provider's gateway
  serves neither, as before. Which role serves the route is now decided by the legs it declares.

## The payer's CDex attachment request is a leg of the network (v1.5.0)

- **Added (evolving):** a new leg, `cdex-attachment-request` (staged
  `pa.cdex-attachment-request`): a payer's CDex 2.1.0 Task Attachment Request to a provider, the
  one leg a payer sends. Its request frame is `payer-payment` and its response frame
  `provider-disclosure`, with operations `cdex-attachment-request` and
  `cdex-attachment-request-response` and scope `attachment-request-only`. It is marked as coming
  in v1.5.0, so the network routes it only to a provider whose registry entry lists it.
- **Added:** a provider's gateway carries the Task only to a Task endpoint its own system has
  (`PROVIDER_CDEX_TASK_URL`). A provider's gateway without one does not declare the leg or
  serve the route the Hub delivers it on, so the Hub refuses a Task to it `422` (`the recipient
  does not take …`), recorded as refused by the Hub on `routing`, at every conformance level.
  Every other leg each role declares is unchanged.
- **Changed (record):** a provider's gateway records a refusal it makes of a leg the network
  delivered to it as its own, refused by `provider-gateway`, where it recorded `other`. Until
  this leg, no leg was delivered to a provider's gateway.
- **Changed:** the gateway pins shn-sdk v1.5.0.

## A questionnaire fill that fails the gateway's own check is refused, and every answer after a leg says which legs were carried (v1.5.0)

- **Before you upgrade (requester, `ORIGINATION_PROFILE`):** on the `/scenario/*` routes, a filled
  QuestionnaireResponse that fails the gateway's own check of its fill is now `422` (was `502`),
  recorded as `fidelity` at stage `verify` (was `other`), and ends with the sentence below. It
  comes after the coverage check and questionnaire legs, which were sent and stand, and the PAS
  claim is not sent:
  - `populated QR subject does not match patient`: a fill about another patient than the
    request's, or naming no patient, whether your operated `$populate` engine returned it or the
    gateway's own check finds it;
  - `populated QR questionnaire does not match canonical`: a fill for another questionnaire than
    the one fetched, or naming none.

  A fill that names the request's patient and the fetched questionnaire, with or without a
  version, is carried as before.
- **Changed (requester):** every other answer your gateway writes itself after a leg of the
  request was carried now ends with the sentence saying which legs it sent, for example `The
  crd-order-select and dtr-questionnaire-fetch legs this request sent were carried and stand.`,
  said once. Its status and what it is recorded as are unchanged. Among them:
  - `fetched questionnaire package has no Questionnaire`, `fetched questionnaire url parse
    failed` and `fetched questionnaire does not match advertised canonical`;
  - `expected pended response`, `parse pended response failed`, `claim response parse failed`,
    `expected PA-required card` and `expected denial but got approval`;
  - a payer answer your conformance level refuses, and your own built messages failing their
    validation after a leg;
  - `holder write failed (auth number)`;
  - on `/scenario/uc06/complete` and `/scenario/uc07/complete`, the same answers after the legs
    that call sent.

  An answer written before any leg is unchanged, and an answer relayed from a leg or the network
  is carried as it came. See CONFIGURATION, "Where a request your gateway builds is refused".

## A request your gateway builds carries a dependent's parent (v1.4.0)

- **Behavior change (requester, `ORIGINATION_PROFILE`):** a member whose Coverage names another
  person as its `subscriber` or `policyHolder`, by a reference to a `Patient` record of its own
  (a dependent's parent, the PAS IG's subscriber), now gets a prior-authorization request. Before,
  the request was not built: `500 build bundle failed`. On the `/scenario/*` routes, the gateway
  reads that person's record from your system of record at the PAS claim's build. Every PAS
  submission and amendment it builds under that Coverage carries the record as a `Patient` entry
  of its own. The Coverage's slot names that entry, the Coverage's party by shn-sdk's
  `CoverageEntryParties` (shn-sdk v1.4.0's `CoverageParties`). The request the gateway completes
  from your system of record (`ORIGINATION_PROFILE=provider-data`) keeps that entry. Any other
  second `Patient` entry is still refused there.
- **Refusals, at the PAS claim's build:**
  - a person the Coverage names whose record your system does not hold, or whose record cannot
    be carried as it is (it contains other resources, makes a reference, or is another version
    than the slot names): `422`, recorded as `fidelity` at stage `build`;
  - your system failing to answer the read, or answering with another record than the person's:
    `503` or `502`, recorded as a backend failure.

  Each comes after the legs the request sent before the claim (the coverage check, and the
  questionnaire when the payer asked for one), which stand. The answer names them.
- **Unchanged:** a member who is their own subscriber, or a Coverage naming its parent as a
  contained `Patient`, is built as before. A prior-authorization inquiry the gateway builds for a
  dependent does not yet carry the parent.

## A gateway reads a CDex Task Attachment Request by structure (v1.4.0)

- **Additive (Go API):** package `pa/cdextask`
  (`github.com/SmartHealthNetwork/shn-gateway/pa/cdextask`), which reads a CDex Task Attachment
  Request by structure. No route of v1.4.0 uses it.

## On a provider's /scenario/uc05, a facility record about another patient is refused at strict only, unless it is the claim update's evidence (v1.4.0)

- **Before you upgrade:** this changes what a provider gateway that declares
  `ORIGINATION_PROFILE` (`demo` or `provider-data`) answers on `POST /scenario/uc05` when the
  facility's federated answer carries a record about a patient other than the member.
  - **A record that is not the evidence:** at `none`, `observe` and `structural`, it is now
    carried, and the flow goes on to the claim update. Examples are a `DocumentReference`
    leg's record, or a record beside the report on the `DiagnosticReport` leg. The record is
    `patient.answer` (recorded at `observe` and `structural`; nothing is recorded at `none`).
    Before, it was refused `502 federated response refused: …` at every level. At `strict`
    it is still refused with that `502`, now recorded as `conformance`.
  - **The report the claim update carries as evidence** (and the `Provenance` that
    attributes it): if it is about another patient, it is now refused
    `422 build update bundle failed: … (fidelity of SHN's own build)` at every level. This
    is recorded as `fidelity` at the build stage, and no claim update is sent. Before, it was
    `502 federated response refused: …`. A caller that reads the `502` for this case reads
    the `422` instead.
  - **Both refusals** now say which legs the request had already sent; those legs were
    carried and stand.
- **Why the two differ:** the claim update is the provider's own message, and the gateway
  builds the report into it with the report's `subject` re-pointed at the Claim's patient,
  as it already did. Built from another patient's report, it would state what the facility
  never said, so that is a refusal of the gateway's own build, at every level. Any other
  record on either leg is used for nothing; whether it is about the member is the content
  check `patient.answer`. A participant's own federated query, through the facility's Da
  Vinci answer, already applies that check the same way.
- **Also refused 422 at every level:** on the report's leg, an answer whose entries the gateway
  cannot index to resolve the evidence's references (a repeated `fullUrl`, an entry whose
  `resource` is `null`). On the `DocumentReference` leg, the same answer is `patient.answer`,
  as above. Before, both were `502 federated response refused: …` at every level.
- **Unchanged:** a provider that does not declare `ORIGINATION_PROFILE` serves no
  `/scenario` route. A facility answer that cannot be read, or holds no report with its
  `Provenance`, is `502 federated response parse failed: …` as before.

## A system-of-record search your server says it cannot run is told apart from an error (v1.4.0)

- **Before you upgrade (provider):** the built-in FHIR connector no longer reads every error
  status from your FHIR server's search as "search not supported". It now reads the status and
  the answer's `OperationOutcome` by structure, never its text. Only `501`, or a `4xx` other
  than `401`, `403` and `429` whose `OperationOutcome` has at least one `error` or `fatal`
  issue, every one with the code `not-supported`, means your server cannot run the search. Any
  other error answer (`400`, `404` or `422` without that `OperationOutcome`) is a backend
  failure. These change, at every
  conformance level:
  - **A CDS Hooks or `$questionnaire-package` request that carries no coverage,** when the
    coverage search gets such an error answer: `502 the system of record answered the coverage
    search with an error` (was `422 coverage not in request, and the system of record cannot
    search for it`). It is never recorded as a refusal.
  - **A federated query's records,** when a search gets such an error answer: `502` (was the
    connector's `FacilityRecordsContext` records, one per type).
  - **An originated `order-select` request's draft order,** when its search gets such an
    error answer: `502` (was `422 the system of record cannot search for the member's draft
    order`).
  - **Recorded outcome:** such a search is now recorded as outcome `failed` (was
    `unsupported`) in the `prefetch.obtained` event and the holder log line. A monitor that
    matches `unsupported` sees the new value.

  A FHIR server that answers a search it does not support with a bare `400` or `404` now gets
  `502`s where it got `422`s. To keep the `422`, answer `501`, or include an
  `OperationOutcome` issue with code `not-supported`.
- **Unchanged:**
  - A prefetch value whose search gets an error answer is left out, as before.
  - The coverage read a request your gateway originates first makes to route by, behind the
    built-in FHIR connector, still answers `502` for a definite not-supported answer, as for an
    answer past the gateway's bounds.
- **New (connector authors):** `engine.SearchFailed` (`failed`) is the outcome of a search
  your system answered with an error that does not say it cannot run it. Return
  `engine.SearchUnsupported` only for a definite answer: the gateway reads it as your system
  being unable to supply the value. `SearchFailed` is recorded as a backend failure of class
  `http-4xx`.

## A PAS or DTR endpoint a payer publishes is the base its operations go under (v1.4.0)

- **Before you upgrade:** if your system publishes a full operation URL in its
  `.well-known/davinci-configuration` (for example `…/Claim/$submit` as
  `davinci_pas_submission_endpoint`) instead of the base HRex 1.2.0 defines,
  publish the base. The gateway adds the operation's path to the published
  value, so a full operation URL becomes
  `…/Claim/$submit/Claim/$submit`. A system that publishes a base, or publishes
  no `.well-known/davinci-configuration`, needs nothing.
- **Change (behaviour):** a payer gateway that follows the PAS or DTR endpoint
  the payer publishes in its `.well-known/davinci-configuration` invokes each
  operation under it, as HRex 1.2.0 defines the value:
  - `davinci_pas_submission_endpoint#<line>` is the base for `/Claim/$submit`
    (submit and update) and `/Claim/$inquire`;
  - `davinci_dtr_qpackage_endpoint#<line>` is the base for
    `/Questionnaire/$questionnaire-package`, and the gateway sends
    `/Questionnaire/$next-question` under the same base.

  Earlier releases posted every one of those operations to the published value
  itself, as if it were the operation's own URL. A payer publishing a base, as
  the IG defines, therefore received each PAS request Bundle at its FHIR base,
  and an inquiry went wherever a submission did.
- The operation's path is added where the published value's path ends,
  before any query or fragment: the slashes that end the published path are
  dropped first, so none is doubled, and the rest of the URL the gateway
  builds is the published value as written, sent as any URL the gateway
  calls is. Nothing is read from how the published path ends: a value that
  already names an operation is a base like any other.
- The CDex `$submit-attachment` forward already read
  `davinci_cdex_attachsubmit_endpoint` as a base; it now shares the same rule.
- Unchanged: a published value is followed only when it is same-origin with
  the base its contract uses. With none, the PAS and DTR forwards go under the
  configured base as before, and so does the CDex forward, except that a query
  or fragment on `PAYER_DAVINCI_BASE_URL` now stays after
  `/$submit-attachment` instead of coming before it.

## The validator and evaluation images run on the Temurin 21.0.13+9 distroless Java base (v1.4.0)

- **Changed:** the validator image (`deploy/validator`) and the evaluation HAPI image
  (`deploy/eval/hapi`) run on the Temurin 21.0.13+9 `gcr.io/distroless/java21-debian13:nonroot`
  base, pinned by digest, in place of Temurin 21.0.12.1+1. What the validator checks does not
  change.
- **Changed:** the new base's Java trust store no longer carries the Comodo "AAA Certificate
  Services" root. After the build removes the eMudhra emSign roots, as before, both images trust
  145 roots, where they trusted 146.
- **Changed:** `deploy/validator/verify.sh` checks the built image's environment against the
  runtime base it runs on, the image's `hapi-runtime` stage. That base must set the same variables
  as the validation engine image its WAR comes from, to the same values, apart from the JRE's
  version, which may differ only within the same Java feature release. The engine image still
  fixes the image's command, user and working directory.
- **Unchanged:** a validator or evaluation image built from a release before v1.4.0, or a
  validator tag published before it, keeps its own base: rebuild it from v1.4.0, or move to a
  validator tag published from it. The install bundle builds its validator from source, so
  rebuilding the bundle at v1.4.0 moves it to the new base.

## A request your gateway builds is refused at the leg that consumes what is missing (v1.4.0)

- **Before you upgrade (requester, `ORIGINATION_PROFILE`):** the `/scenario/*` routes your
  gateway answers now refuse at the first leg that cannot be built, never before an earlier leg
  that can still succeed. Some refusals that came before any leg now come after the coverage
  check (CRD) and the questionnaire (DTR) legs, which were sent and stand. Some change status. A
  caller that reads "nothing was sent" from these refusals must read their last sentence instead.
  These now come after legs were sent:
  - **At the PAS claim, after CRD and DTR,** `422`, recorded as `fidelity` at stage `build`:
    - the member the request names, and the order it states its claim facts for. A request
      naming no member or no order was `400`; it is now `422`;
    - a claim fact the routed line requires;
    - a payer Organization record your system does not hold;
    - the records the order's requester leads to;
    - the requesting provider your records cannot supply. This was `502`; it is now `422`;
    - UC-03's oxygen attestation clinician;
    - a dispatched order's supplier your system does not hold. This was `502`; it is now `422`;
    - an order with no product coding a claim's item can name. This was `502` before any leg;
      it is now `422` at the claim, and UC-02's coverage check now carries such an order.
  - **At the amendment, after the submission the payer pended:** an amendment's
    `certificationType` and `reportType`, UC-06's attesting clinician and UC-06's answer. The
    pend stays at the payer, as it would for any amendment not sent.
  - **At `/scenario/uc06/complete` and `/scenario/uc07/complete`,** the member, order, facts and
    route the amendment is built from are checked at the amendment. A request naming no member
    or no order was `400`; it is now `422`. An order of record with no product coding was `502`;
    it is now `422`. On `/scenario/uc07/complete` this comes after the patient questionnaire
    exchange, which needs none of it.
  - **At UC-07's patient questionnaire exchange:** UC-07's answer.
  - **A record your system fails to answer for** now fails where the record is first needed,
    not before any leg. It is answered `503` or `502`, a backend failure, never a refusal. The
    payer Organization record fails at the questionnaire request when the coverage check asks
    for a questionnaire, and otherwise at the PAS claim. The requester's records, the requesting
    provider and a dispatched order's supplier fail at the PAS claim.
  - **A payer that declares no framed DTR operations** is refused at the questionnaire leg,
    after CRD: `422` (was `502`), recorded as `routing`.
  - **No patient health gateway registered** for UC-07's patient exchange: `422` (was `500`),
    recorded as `routing`, before that exchange (after the submission, on the single call).
- **Changed (requester), before any leg:**
  - A `wait` that is not a whole number of seconds is refused `400` before any leg, on every
    route that follows a decision; it was refused after CRD and DTR.
  - A member your system does not hold: `400 unknown member`, now recorded as `routing`.
  - No open order or draft order, an open order about another product than the route
    originates for, a dispatched order with no id or performer, or a record the gateway cannot
    name the member in: `422` (was `502`), recorded as `fidelity` at stage `build`.
  - A record your system returns about another patient: `422` (was `502`), recorded as
    `fidelity` at stage `verify`.
  - A Coverage search your system fails to answer usably: before any leg, still `503` when it
    does not answer and `502` otherwise, now recorded as a backend failure (was `other`), or as
    `integrity` for an answer that repeats a member name, and ending with the sentence below.
    Behind the built-in FHIR connector this is any failure of that search, including an answer
    past the gateway's bounds and an error status, one saying your system does not support the
    search included. Behind a connector whose coverage read is not that search, the coverage
    the coverage check carries fails the same way when its search does, and is `502` (was
    `422`) for an answer the gateway cannot read or an error answer that does not say the
    search cannot run; a connector that cannot search, a definite not-supported answer, or an
    answer past the gateway's bounds stays `422`, recorded as `fidelity` at stage `build`.

  A read your system fails to answer stays `503` or `502`, before any leg or after some, and is
  now recorded as a backend failure wherever it comes (it was recorded as `other`, or, after a
  leg, as a refusal): the patient, the open order, a payer the coverage names by reference, the
  clinical context the questionnaire is filled from, an order's supporting records, the order's
  requester, the supplemental report UC-04's amendment attaches, the evidence a PAS request
  links, the patient reference a pended claim is recorded with, and, on `/scenario/pa/inquire`,
  the order, patient, coverage, provider and payer records an inquiry is built from. The
  evidence, the pended claim's patient reference and the inquiry's reads were `502` whatever
  the failure, and now answer `503` when your system does not answer. Your operated `$populate` engine failing to answer is recorded the
  same way. These failures after a leg now end with the sentence below too: a fill or an adaptive
  questionnaire round that fails, a decision that cannot be followed, a coverage card that
  cannot be read, an order with no id, evidence that cannot be linked, and a questionnaire
  request the gateway cannot carry unchanged. An answer relayed from a leg or the network is
  carried as it came. The sentence is said once.
- **Changed (requester), the refusals above:** each refusal and backend failure listed above ends
  with a sentence saying which legs it carried: `The crd-order-select and dtr-questionnaire-fetch
  legs this request sent were carried and stand.`, or `No leg of this request was sent.` A
  request that can still succeed without the refused leg is carried, whatever that leg would
  have needed:
  - a payer's not-covered answer;
  - the no-PA coverage check;
  - UC-01's eligibility check, which no longer checks the member the request names;
  - UC-05 when the disclosure is denied.

  See CONFIGURATION, "Where a request your gateway builds is refused".

## The involved list reads a request as the leg's deciding readers do (v1.4.0)

The involved list, the other patients a prior-authorization request carries and the Hub records the exchange under, now reads the request with the same strict decoder as the leg's subject binding and routing. A request that repeats a member name, exactly or in another case, names no other patient, just as an unreadable request names none.

Nothing changes on the wire, and no exchange's involved list changes. Every request this gateway sends on such a leg is already read strictly first, and one that repeats a member name is refused before it is sent. The involved list no longer depends on that.

## A Coverage's parent carried as a Patient entry is no longer read as another patient (v1.4.0)

- **Fix:** a coverage search the gateway runs on your system of record may return
  `Patient` entries as included records. The gateway now drops every one except the Patient
  a Coverage's `beneficiary` names, instead of reading it as another patient's record.
  - The usual one is the parent a dependent's Coverage names as its `subscriber` or
    `policyHolder`. R4 also lets a Coverage's `payor` name a Patient.
  - Earlier gateways refused such a search (`502`, at every conformance level) on these reads:
    - the routing read;
    - the coverage `ENRICH_NATIVE_REQUESTS` adds;
    - the coverage of a CRD request the gateway originates.
  - A dropped Patient is not sent to the payer.
  - The Patient a `beneficiary` names is kept and carried as before, and must be the patient.
    Each Coverage is still checked against the patient by its `beneficiary`.
  - The routing read of a `$questionnaire-package` request already checked each Coverage on
    its own and never carried an included record, so it does not change.
- **Fix:** the check that a prefetch or `$questionnaire-package` value is about one patient
  (`patient.mixed`) now accepts a Coverage's party carried as a `Patient` entry of its own,
  as it already accepted one contained in the Coverage. That check is not run at `none`,
  records at `observe` and `structural`, and refuses at `strict`.
  - The entry must be one shn-sdk's `CoverageEntryParties` names for its Bundle, the same
    rule the PAS checks use. Among its conditions: nothing else in the Bundle refers to the
    entry, and the Coverage's beneficiary is another `Patient` entry of the Bundle.
  - Any other `Patient` entry is still checked against the patient.
- **Fix:** the coverage read through a CDS Hooks request's `fhirServer` no longer refuses an
  answer because it holds a `Patient` entry (`412 … is not a Coverage searchset`, at every
  level). It treats one the way the gateway's own searches do.
  - A `Patient` entry a Coverage's `beneficiary` names is checked with the Coverages and must
    be the patient (`502` when it is another).
  - Any other `Patient` entry, such as the parent the EHR's server returns as an entry of its
    own, is dropped before the check.
  - What the read carries as `prefetch.coverage` does not change: the chosen Coverages and their
    payor Organizations, never a `Patient`.
- **Unchanged:** the federated-query checks read only a party contained in the Coverage.

## A dependent's parent carried as a Patient entry of its own is the Coverage's party, on the request and the answer (v1.4.0)

- **Behavior change:** a Coverage's party may be a `Patient` entry of its own that only a
  Coverage's `subscriber` or `policyHolder` names, as well as a Patient contained in the
  Coverage. The entry is named by its exact `fullUrl` or by a relative reference that resolves
  to it against the Coverage entry's base (never by id alone), and nothing else in the Bundle
  refers to it. shn-sdk's `CoverageEntryParties` decides it (shn-sdk v1.3.0); the gateway keeps
  no copy of the rule. The rule does not check that the Coverage's `beneficiary` is the member:
  the checks below do, and refuse another member as before. The PAS IG carries its subscriber
  profile this way.
  - The request's check for another patient (rule `patient.mixed`), on `Claim/$submit`, an
    amendment and `Claim/$inquire` (the inquiry's member check included), reads the parent's
    entry as the Coverage's party, as it reads a parent contained in the Coverage: its own
    identity is not read as another patient, the slot's reference and an identifier beside it
    that the parent carries name the parent, and what the parent's entry references is read.
  - The answer's check (rule `patient.answer`), on a `Claim/$submit` answer and a
    `Claim/$inquire` answer, at the payer's gateway and the provider's, reads it the same way:
    the parent's entry is no second patient, and the slot naming it, typed `Patient` or not, is
    no reference to the patient.
  - The patients a request involves, which the Hub records the exchange under, do not include
    the parent, and do include a patient the parent's entry names (one it links to, say),
    as for a parent contained in the Coverage. A refused token for that patient leaves them
    out with the refusal counted, and the leg is sent as usual.

  Before, such a request was refused at `strict` (`403 inconsistent patient in PAS bundle`,
  `403 inconsistent patient in PAS inquiry`), and such an answer refused at `strict` (`PAS
  response has inconsistent patient linkage`, `PAS inquiry answer has inconsistent patient
  linkage`), each recorded and carried at `observe` and `structural`. Now both are carried and
  read at every level, and the answer written from as any readable answer is.
- **Unchanged:** a `Patient` entry no Coverage names, one a relative reference names that does
  not resolve to its `fullUrl`, one anything else in the Bundle refers to (the Claim, an
  extension, a beneficiary), and another patient's Coverage entry beside that patient are
  refused at `strict` as another patient, and recorded and carried at `observe` and
  `structural`; nothing is checked at `none`. A `$submit` answer whose slot names, by a
  relative reference, an entry the Bundle does not hold is refused by the answer's own graph
  check (`answer.shape`) as before. The request a provider's gateway builds from its system of
  record (`ORIGINATION_PROFILE`) carries the parent as an entry of its own from v1.4.0
  (see "A request your gateway builds carries a dependent's parent"). The
  checks of CDS Hooks prefetch and `$questionnaire-package` values read a Coverage's party
  carried as a `Patient` entry by the same rule; federated query values read only a contained
  party.

## A payer's 2xx answer reaches the provider's system with its ETag, Last-Modified and Retry-After (v1.3.0)

- **Before you upgrade:** nothing to configure. The three headers reach a participant's system
  only when both the payer's gateway and the provider's gateway run v1.3.0 or later; until both
  do, answers arrive without them, as before. Once they do, your system receives a payer's
  `ETag`, `Last-Modified` and `Retry-After` on a 2xx answer as it would on a direct call, so a
  system that acts on them (a cache keyed on `ETag`, a client that honours `Retry-After`) starts
  doing so.

- **Added:** the gateway frames these three from its system's 2xx answer, and the
  requesting gateway writes them to its own participant's system as sent, on every Da
  Vinci ingress route, so they read as on a direct call. A value is never judged as a
  validator or a date. A non-2xx answer and an answer the gateway built state none.
  Locations are not carried: each is an address into the payer's system.
- **Added (record, access line):** `engine.ExchangeRecord.AnswerHeadersNotCarried` and
  the access line's `answerHeadersNotCarried` name a header that was not carried, and
  why, never its value: `value-not-carriable` (not an HTTP field value, or not UTF-8),
  `over-frame-limit`, `over-answer-limit` (with it, the answer
  would leave less than 64 KiB under the network's limit for its authorization, so it is
  sealed without its headers before that is minted) or `decoded-from-gzip`. The answer goes through without it: a header never
  costs an answer.
- **Changed:** an answer carrying a strong `ETag` is no longer gzip-coded for a caller
  that accepts gzip, since coding would make the validator untrue. A weak `ETag` is coded.
  A strong `ETag` on an answer the transport decoded from gzip is left out and recorded.
- **Changed (edits):** registered edits E-08 and E-10 drop the payer's `ETag` from the
  answer they change, under their own disclosure. `relay.ValidateEdits` refuses an edit
  of an answer whose row does not drop it (`relay.Edit.DropsAnswerHeaders`).
- **Fixed:** the limit on an answer also covers its frame header: an answer whose own
  `Content-Type` is over the frame's 64 KiB header limit is refused `502 response body too
  large`, delivered, recorded as `routing`. Before, the requesting gateway failed to read
  the frame.

## A questionnaire-package request your gateway builds carries the payer Organization your Coverage names (v1.3.0)

- **Changed (requester):** when your gateway builds the `$questionnaire-package`
  request itself, and a Coverage it carries names its payer (its first `payor`
  reference, the one routing reads) by a reference to a record outside itself, the
  request now also carries that payer Organization as a `referenced` parameter, each
  record your system supplied once, exactly as your system of record holds it.
  - It is the record your Coverage search included for a relative reference.
  - Otherwise, it is the record your system supplied for the same reference when the
    gateway read the payer of the Coverage it routes by.
  - A payer that resolves the Coverage's payor from the request itself can now do so.
    Before, the request carried the Coverage alone, and such a payer could refuse it.
  - A Coverage that contains its payer Organization, or names its payer by identifier
    alone, adds nothing.
  - So does a reference that no record your system supplied answers, or that several
    different Organizations answer. Leaving it out refuses nothing.
  - Once the request is built, such a reference is recorded at every conformance level
    as a `dtr.referenced` event: outcome `left-out`, reason `none-answers` or
    `several-answer`, and the reference's resource type only. Nothing is minted.

## A Coverage naming its payer by identifier alone is refused at the PAS build, not as an internal error (v1.3.0)

- **Changed (requester):** when your gateway builds a prior-authorization request
  from a Coverage that names its payer by identifier alone, with no reference to any
  Organization, it now answers `422 the member's Coverage names its
  payer by identifier alone, so your system of record supplies no payer Organization
  for a prior-authorization request to name`, recorded as `fidelity` at stage `build`.
  Before, it answered `500 build bundle failed`, recorded as the gateway's own failure.
  No `pas-claim` leg is sent, at every conformance level. A coverage check that ends
  the exchange is carried as before, so the refusal comes only when a
  prior-authorization request would be next, after any coverage and questionnaire legs.

## A route that amends its own claim refuses, before the claim, a reference the amendment certainly cannot carry (v1.3.0)

- **Changed (module 1, the UC-04 demo lane and the single-call UC-06 and UC-07):** from PAS 2.1 an amendment carries the submitted claim whole, so a reference your request states inside a claim fact must resolve in the amendment's bundle. On these routes, which amend in the same request, the gateway now checks just before the `pas-claim` leg, with shn-sdk v1.3.0's `CheckPASSubmittedFactsCarriedAtLine`, and refuses with no claim sent a reference to a resource type the amendment's bundle has no entry of, an absolute one under another base, and one that is not a type and an id: `422`, recorded as `fidelity` at stage `build`, the fidelity of the gateway's own build. Before, the claim went out first, the payer held a pend the amendment could not answer, and the request failed after it.
  - On these routes, a request stating such a reference whose payer answer did not pend answered `502 expected pended response`. It now answers `422`, recorded as `fidelity` at stage `build`, before that leg, as does any other failure the request would have met past that point.
  - A reference to a type the amendment's bundle does hold, or a local one, is still decided at the amendment's build, after the claim, as before.
  - A request that can end without a claim is carried as before: a CRD not-covered answer, UC-05's consented branch, which can end at `consentDenied`, and a two-phase `/start`, which ends at the pend. `/complete` amends a pend an earlier request made and is unchanged.
- **Changed:** the gateway pins shn-sdk v1.3.0.

## A patient a Coverage's party names is recorded as involved (v1.3.0)

- **Fix:** when the network lists `involved` in `hubAccepts`, a prior-authorization
  request's `involved` list now names a patient that only a Coverage's party names.
  The party is a `Patient` contained in the Coverage that its `subscriber` or
  `policyHolder` names, such as a dependent's parent. A patient the party links to, or
  names in any other element, is now listed.
  - The parent itself is still no member of the request, and the slot's reference to
    it still names no one.
  - Gateways v0.61.0 to v1.2.0 left such a patient out of the list, so the network had
    no record of the exchange under them and made no authorization decision about
    their involvement. Upgrading records them.
  - This holds wherever the request is carried, at `none`, `observe` and
    `structural`. At `strict` the PAS legs refuse a request that names another patient
    under `patient.mixed` before it is sent, as before.
  - As for any involved patient, a refused token leaves the patient out, with the
    refusal counted (`involvedOmitted`), and the leg is sent as usual. The list never
    refuses a request.

## Requests the gateway originates: what an active order means at CRD 2.0, and what your conformance check covers (v1.3.0)

- **Documentation:** "Requests the gateway originates" in `docs/CONFIGURATION.md` now
  states what each CRD line's order profile says about an active order, and what your
  gateway's conformance check of an order it originates covers.
  - CRD 2.0.1's `profile-devicerequest` and `profile-servicerequest` fix `status` to
    `draft`. The `order-sign` and `order-dispatch` requests carry your active order as
    your system holds it, so at CRD 2.0 the order does not conform to those profiles.
    CRD 2.1.0 and 2.2.1 fix no status.
  - The network carries the order as sent and never changes its status.
  - At `observe`, `structural` and `strict`, your gateway checks the order it
    originates for `order-sign` and `order-select` against base FHIR R4 and the
    profiles the order declares in its own `meta.profile`, not against the routed
    line's CRD order profile. An order that declares US Core, or no profile, draws no
    finding for its status at `observe`. The `order-dispatch` order is not checked
    before the `order-dispatch` request is sent.

  No behaviour changes.

## The validator check pulls its curl image by digest (v1.3.0)

`deploy/validator/verify.sh` now names the curl image it probes each validator lane with by digest, `curlimages/curl:8.11.1@sha256:c1fe1679c34d9784c1b0d1e5f62ac0a79fca01fb6377cdd33e90473c6f9f9a69`, so every run uses the same image, whatever a registry's tag serves that day. The validator images, and what the check proves, do not change.

## The 2.2 validator loads Clinical Practice Guidelines, so a DTR package's Library profiles are checked (v1.3.0)

- **Fixed (validator image, 2.2 line):** the image loads `hl7.fhir.uv.cpg` 1.0.0, the version `fhir.cqf.common` 4.0.1 depends on. A DTR package that carries the published FHIRHelpers or FHIR-ModelInfo Library declares CPG profiles. Without the package the validator answered an error for each, "has not been checked because it could not be found", having checked nothing, and your gateway recorded it at `observe` and refused it at `structural` and `strict`, unless you tolerate that payer. It now checks those profiles.
  - A resource that uses nothing from CPG reads as before.
  - The 2.0 and 2.1 lines do not change.
  - The 2.2 lane indexes 1,170 StructureDefinitions at start, up from 1,030, and `verify.sh` expects that number.

## An amendment links its attached answer at PAS 2.2 on the report type the request states (v1.2.0)

- **Additive (provider, amending routes):** a request may state `reportType`, one X12 755
  Coding: the X12 PWK01 report type of the answer the amendment attaches, the requester's
  own statement. At PAS 2.2 the amendment's `supportingInfo` entry then carries it as
  `extension-documentInformation`'s `reportTypeCode`, and the item the payer's pend ties the
  answer to gets its `informationSequence` and an `infoChanged` marker: `added`, or `changed`
  where the amendment changes that item otherwise. It is never read from the pend and never
  defaulted. With no statement, nothing links at PAS 2.2, as before.
- **Changed (provider, amendments, with `shn-sdk` v1.2.0):** a payer's pended
  `CommunicationRequest` now ties an attached answer to the item line it names, as a pended
  `Task` does: by a LOINC payload code the answer's `code` carries, or by the questionnaire
  its `extension-requestedQuestionnaire` names. So an amendment below PAS 2.2 answering such
  a pend now links with no statement, and that item carries the same `infoChanged` marker. A
  payer may then re-evaluate the item instead of answering with the decision it holds.
- **Changed:** a statement whose `system` is not X12 755, or that has no `code`, is refused
  `422` before any leg, at every level, as the amendment's facts are. The code itself is not
  checked: the list is licensed.
- **Changed (Go API):** `scenariodriver.ScenarioRouteInput` sends the `reportType` an amending
  persona states, and returns an error for a caller's `extra` naming `reportType`.
- **Additive (record, access line):** `engine.EditNotMadeReportTypeNotCarried`, in
  `engine.EditNotMadeValues`. A stated report type the amendment does not carry goes on
  without it and `editsNotMade` names `amendment:report-type-not-carried`: its line has no
  place for one, its build is bridged to another line, or the pend ties the answer to no
  item. A bridged amendment links nothing at PAS 2.2, as before.

## A check the validator could not run is reported as that, everywhere it is read (v1.2.0)

- **Fixed:** the validator's `REGEX_MATCH_TIMED_OUT`, for a regex a profile sets,
  is read as a check that could not run, by its message id, as
  `TYPE_SPECIFIC_CHECKS_DT_PRIMITIVE_REGEX_EXCEPTION` is. Before, it read as a
  structural defect.
- **Changed (provider, `TRANSLATE_IG_LINES`):** a check that could not run at a
  questionnaire package answer's own line, or a lane for that line still
  qualifying, no longer reads as "not valid at that line". The answer is carried
  as sent and the record names `E-08:check-could-not-run` (`editsNotMade` on the
  access line), at every level, even if another line of its name family
  validates: it is never renamed on a guess. Before, it could be renamed on one
  attempt and carried unrenamed on the next, with nothing recorded. A line the
  gateway has no lane for is unchanged: it is passed over. At `none`, the same
  record is made while the lane for your own line is qualifying: the renamed
  answer could not be checked, so it is carried as sent.
  - At `structural` and `strict` the gateway's own check of the answer runs
    first and can refuse it, as before, and then `editsNotMade` stays empty.
    When the check could not run at the routed line, or at every line it judges
    the answer at, that is `500` at `strict`, and at `structural` the answer is
    carried and recorded. Otherwise, when no line is valid, a defect that level
    refuses is `502`.
- **Fixed:** the `crd.embedded.validated` observation's outcome and the
  `validate.result` diagnostic event report a check that could not run as
  `unavailable` and `validator unavailable`, not `invalid`. The event has no line
  to read a PAS request Bundle's follow-on errors at, so on that Bundle it can
  still say `invalid` where the finding says `unavailable`.
- **Fixed:** `fhirseed.PutGlobalArtifact` says the check could not run, not that
  the artifact failed validation. It still does not write it.
- **Additive (Go API):** the `validatorissue` package (`CouldNotRun`,
  `OnlyCouldNotRun`, `RegexException`, `RegexTimedOut`), and
  `engine.EditNotMadeDTRCheckCouldNotRun` in `engine.EditNotMadeValues`.

## The gateway image can build from a local module directory (v1.2.0)

- **Additive:** `Dockerfile` reads Go modules from an optional `gomodules` build
  context (`--build-context gomodules=<dir>`, or compose `additional_contexts`),
  a directory laid out as a module proxy, when the build argument
  `GO_MODULES_PROXY` points at it (`file:///gomodules,off`). `go.sum` checks what
  it reads, as it checks a download, and a module the directory does not hold
  fails the build. A build that passes neither reads Go's default proxy as before.

## The image's runtime base is pinned by digest in the Dockerfile (v1.2.0)

`Dockerfile` and `Dockerfile.evalseed` now name each base image by digest, so a build from source uses the base a release used, whatever a registry's tag serves that day. The image's contents do not change: the published image was already built on this digest. Each release's notes name the runtime base digest.

## The order-dispatch refusal names the device history's statuses (v1.2.0)

- **Changed (requester):** the `422 build order-dispatch request failed` refusal
  for an order the device history does not hold now names the statuses that
  history selects: `… does not hold the dispatched order DeviceRequest/<id> at a
  status the device history selects (active, on-hold, completed)`. The history is
  searched at the published Da Vinci prefetch template's statuses, so "does not
  hold" alone read as if the order did not exist. The words are the same for an
  absent order and for one at another status. With the FHIR connector the open
  order is read at `active`, so an order at another status is answered
  `502 no open order for member in SoR` first: it reaches this refusal from a
  connector of your own, or if its status changes between the two reads. The
  status, the rule and the stage are unchanged: `fidelity` at stage `build`.

## The validator's primitive regex checks hold their verdict under load (v1.2.0)

- **Fixed (validator image):** `deploy/validator/backport` replaces the
  validator's regex guard with `org.hl7.fhir.core` 7.0.3's, verbatim, in every
  image and lane built from it. The guard evaluates on the calling thread, where
  it ran each regex in a new thread against a wall clock. It answers most of
  the regexes the FHIR specification puts on primitives with hand matchers,
  which use no regex engine and read no clock, and it reads the clock for any
  other regex only once per 1,024 characters that regex reads. So a CPU-starved
  validator gives a valid primitive value under about 1,000 characters the
  verdict it gives with CPU to spare, and a very long valid `code` or `oid`
  value, which overflowed the regex engine, validates clean.
  - The limit stays 500 ms, and a runaway regex, which reads far more characters
    than its value holds, still stops at it.
  - Short of CPU, a longer value can still reach the limit where a regex stays
    in the engine, and a regex that reads a value more than once can reach it on
    a shorter one. A `decimal`, `dateTime` or `instant` that does reads as a
    check that could not run, as before, and so does a regex a profile sets. A
    regex in a FHIRPath constraint reports no such id, and reads as that
    constraint failing.
  - `/app/backport-provenance.json` is now format `validator-backport-v2`, and
    records the utilities JAR and the regex classes beside the explicit-profile
    class. The images also carry the label
    `org.shn.validator.backport.regex-classes`.

## golang.org/x/net v0.62.0 (v1.2.0)

- **Changed:** `golang.org/x/net` moves to v0.62.0, the fix for GO-2026-6860 and
  GO-2026-6866 in its `html` package. This gateway does not import that package,
  so neither reached it, but a binary scan reads the module's version. Its
  requirements move `golang.org/x/crypto` to v0.58.0, `x/sync` to v0.24.0,
  `x/sys` to v0.49.0 and `x/text` to v0.43.0.

## A responder verifies its answer token, and attests its system answered when it cannot send the answer (v1.1.0)

- **Changed (responder):** the gateway verifies the token `POST /authorize`
  mints for each answer before sealing it in, as it does for a request leg:
  signed by the Authorization Framework's key and bound to exactly that answer
  (its frame, operation, correlation, this gateway as holder, the leg's
  patient and the answer's payload hash). A token that does not verify is a
  refusal on per-leg authority, a network rule, at every conformance level.
- **Changed (responder):** once the participant's system has answered (it may
  have acted), an answer the gateway cannot authorize is never sent, and the
  gateway says its system answered. It answers the Hub's forward with a raw
  `502 {"error": <reason>, "rule": <rule>}` marked `X-SHN-Delivered: yes`:
  - rule `authority`, refused by the gateway: the token does not verify
    (`answer token does not verify`), the Framework answered with no usable
    token (`answer authorization carries no token`), or the Framework could not
    be reached, timed out or failed (`answer authorization unavailable`; the
    record's answer error class says which, so it is not read as a denial);
  - rule `authority`, refused by the Authorization Framework: it denied the
    answer (`answer not authorized`);
  - rule `audit`, refused by the Authorization Framework: it could not record
    its decision (`answer authorization not recorded`).

  The Hub relays the rule to the requester's gateway, marked
  `X-SHN-Delivered: yes`: `502 forward to recipient failed: the recipient's
  gateway refused its system's answer`. The requester's gateway records the
  payer gateway's refusal on that rule, delivered yes, and answers its caller
  `502 the recipient received this request and answered, but its gateway
  refused to send the answer; it may have acted on the request: check its
  outcome before resending`. The token outcome says what happened (`failed`,
  `denied` or `unavailable`).
  - Before, an answer token that did not verify was sent, and the Hub refused
    it (`response leg authorization failed`, delivered yes); the requester
    recorded the Hub's refusal on `authority`. An answer the Framework
    answered with no token, or could not authorize, was answered with the
    payer gateway's plain `502 authorization failed`, which the Hub reported
    as delivery unknown and the requester recorded as `upstream-error`.
  - Only the system answering the forwarded operation counts, whatever its
    status. The gateway's own refusal, made before its system was asked to act
    (a read of its CDS service listing is not asking), an answer built from
    its records and a forward that got no answer still answer the plain
    `502 authorization failed`, which leaves delivery unknown, when they
    cannot be authorized.
  - A requester that left while the answer was being authorized is no refusal
    of the answer: the plain `502`, recorded `other`, on no rule. A refusal the
    gateway had already made keeps its rule, and a failure of its system stays
    an upstream error.
  - An answer the Framework authorized is sent as before.

## A regex check the validator could not run is not a payload verdict (v1.1.0)

- **Fixed:** an error the validator reports because it could not run a
  primitive's regex check (`TYPE_SPECIFIC_CHECKS_DT_PRIMITIVE_REGEX_EXCEPTION`)
  is read as a check that could not run, by its message id. The validator
  reports it on values that match: when it is short of CPU it gives up on a
  primitive's type regex after a fixed wall-clock limit, so the same message
  could be refused on one attempt and pass on the next; and a very long valid
  `code` or `oid` value can overflow its regex engine. A malformed `code`, `oid`
  or base64 value is refused by the validator's own checks before its regex
  runs, and stays refused.
  - Alone, or beside deeper rules' errors only, the check is `unavailable`:
    refused with `500` at `strict`, recorded as an `unavailable` finding and
    relayed at `observe` and `structural`, not run at `none`. Before, it read
    as a structural defect: refused `422` at `structural` and `strict`, and
    recorded and carried at both in an answer from a payer it tolerates.
  - Beside a structural error the message is invalid for that error, at every
    level that refuses one, as before.
  - A certification lane whose only errors are such checks (with any unchecked
    terminology and the no-match summaries on those entries) records
    `unavailable` with `error` `a primitive regex check could not run` (after
    the terminology reason when terminology was unchecked too), never `invalid`
    and never certified.
  - So `structural` relays a message whose primitive check could not run,
    recorded `unavailable`, as it relays any check that could not run: under
    CPU starvation, and for a very long valid `code` or `oid` value, which it
    refused before. A gateway at `strict` refuses either with `500`, including
    an answer from a payer it tolerates, which it carried before: a check that
    could not run is never tolerated.

## The IG-loaded images can build from a local package directory (v1.1.0)

- **Additive:** `deploy/validator/Dockerfile` and `deploy/eval/hapi/Dockerfile`
  read each IG package from an optional `igpackages` build context
  (`--build-context igpackages=<dir>`, or compose `additional_contexts`), a
  directory of `<name>-<version>.tgz` archives, before downloading it from the
  package registry. With the build argument `IG_PACKAGES_OFFLINE=1` the build
  refuses the registry, so a package the directory does not hold fails it.
  Every package, from either source, is checked against the sha256 the
  Dockerfile pins, as before. A build that passes neither downloads and checks
  every package exactly as before. `deploy/validator/verify.sh` passes
  `IG_PACKAGES_DIR`, when set, as that context.

## A requester records the Hub's large envelope refusal as routing (v1.1.0)

- **Changed (requester):** the Hub's `503 large envelope budget exhausted`, with
  `Retry-After`, is recorded as the Hub's `routing` refusal: transient, the
  network cannot carry this body right now. The caller's answer is that `503`
  with the Hub's `Retry-After`, a whole number of seconds from 1 to 60, or 5
  when the Hub's cannot be read.

## Module 1's coverage and unstated-claim-fact refusals record their rule (v1.1.0)

- **Changed (monitoring):** three refusals on module 1's origination routes
  now record their rule instead of `other`. Their answers are unchanged.
  - `422 no coverage on file for member` (the participant's own system holds
    no Coverage for the member, so no payer can be addressed) is `routing`, as
    a coverage naming no payer the network registers already was.
  - `422 ambiguous coverage for routing: the member's Coverage records do not
    name one payer` (Coverages naming different payers, or one whose payer
    cannot be read) is `routing` on the module 1 routes it ends (those that
    originate a submission, and `/scenario/pa/inquire`): no one recipient can
    be addressed. A waiting call's later inquiry that meets it keeps the pend,
    as before, and records no refusal.
  - A prior-authorization request that does not state a claim fact the PAS
    line requires, or states one its element cannot carry (`422` naming the
    element), is `fidelity` at stage `build`, as claim facts stated for an
    order the member does not hold already were.
- **Changed (monitoring):** a PAS build that fails for any other reason is
  still the gateway's own `500`, now recorded `other` in every case: an
  internal error, never a refusal. Before, when a leg of the same call had
  already been answered, it was recorded as this gateway's refusal on rule
  `other`.

## A Hub transport key that is not an Ed25519 public key refuses to start (v1.1.0)

- **Changed (Go API):** `engine.New` for a role that mounts the Hub-facing
  inbound (payer, facility, PHG) refuses to start when `HubTransportPub` is
  not an Ed25519 public key (32 bytes), where it refused only an empty one. A
  key of another length is a configuration error said at boot. Before, a
  request carrying a Hub assertion made the verifier panic, and the request
  was dropped. A gateway that fetches the key from the network's discovery
  is unaffected: that fetch already checks its length.

## Module 1's build refusals record what failed (v1.1.0)

- **Changed (monitoring):** the `422 build ... request failed` refusals on
  module 1's origination routes (the order-select, order-sign and
  order-dispatch requests, and the questionnaire-package request) now record
  what failed, instead of `other`. Their answers are unchanged.
  - The participant's own records cannot be built from faithfully: an order
    record the gateway cannot read, or a device history that does not hold
    the order being dispatched. That is `fidelity` at stage `build`, as an
    ordering clinician named nowhere already was.
  - The gateway's own assembly failing (reading the Coverage searchset it
    assembled from the participant's records, or sealing the
    questionnaire-package request) is `fidelity` at stage `verify`.
  - Each of these also reports a `leg.failed` observer event naming the leg,
    as an ordering clinician named nowhere already did.
  - A refusal by the shn-sdk request builder itself is still recorded on rule
    `other`: the SDK does not yet say whether the inputs or the call were at
    fault.

## An involved patient's token is verified, and a patient left out is on the record (v1.1.0)

- **Changed (requester and responder):** this gateway now verifies each involved
  patient's token before putting it in the leg's involved list, with shn-sdk's
  `VerifyInvolved`: signature, expiry, leg, operation, frame, holder, patient and
  payload hash. One that does not verify leaves its patient out, counted as
  `authorization-failed`, as a Framework failure does, and **the leg is sent,
  with no record of the exchange under that patient.** A token without the
  involvement asked for stays `involvement-not-carried`. Before, the
  gateway listed the token. On a request the Hub then refused the whole leg, and
  on an answer it dropped the entry. A token for another patient passed the Hub,
  which binds no subject, and recorded the exchange under that patient; it no
  longer reaches the list.
- **Additive:** a patient left out is now on the exchange record for every omit
  reason, on any gateway, with or without metrics: the record's
  `InvolvedOmitted`, and the access line's `involvedOmitted`, count them by
  reason, and are absent when no one was. Before, only the observer event and
  the metric said so.

## An amendment carries the submitted Claim as sent, and one that cannot is refused (v1.1.0)

- **Changed (requester):** from PAS 2.1, the amendment this gateway builds on
  module 1's routes carries the submitted Claim as sent as its prior-Claim entry,
  with its items, from shn-sdk v1.1.0. Before, that entry restated the Claim: its
  own id, status, use and references, and no items. A PAS 2.0 amendment still
  carries no prior-Claim entry.
- **Changed (requester):** an amendment whose recorded submission cannot be
  carried as the requester submitted it is refused `422`, in shn-sdk's own words,
  as `fidelity` at stage `build`, at every conformance level. From PAS 2.1 that is
  a claim fact stating a reference the amendment cannot carry as sent. No
  amendment is sent, and this gateway never rebuilds the Claim. Before, it answered
  `500 build update bundle failed`, recorded `other`. The submission itself was
  already sent, so the payer's pended authorization stands.

## A request leg with no authority is recorded as refused on authority (v1.1.0)

- **Changed (requester):** when no authority could be obtained for a leg this
  gateway was sending, the exchange record, the access line and the refusal
  metrics now say so: refused by this gateway on rule `authority`. That covers
  an authorize answer with no usable token, a token that does not verify for
  the leg, and the Authorization Framework failing or unreachable. A denial,
  and the Framework's audit refusal, are recorded as before. A request that
  ended first is no refusal. The answers are unchanged: `503` when the
  Framework could not be reached, else `502 authorization failed`, and the leg
  is not sent. A leg's `LegOutcome`, and so `LegError`, is unchanged: it is the
  signal an outage of the Framework alarms on.
- **Additive:** the record's `AuthorizeError`, and the access line's
  `authorizeError`, say why, with the classes `answerError` uses.

## A gateway bounds the large bodies it holds at once (v1.1.0)

- **Added (requester and recipient):** a gateway holds a bounded number of
  bytes of documentation attachments and large envelopes at once. A submission
  that does not fit is refused at the provider's gateway `503`
  `attachment budget exhausted` with `Retry-After`, recorded as its `routing`
  refusal, at every level, before any of it is read. One it holds must arrive
  within 30 seconds, or it is refused `400`, so a sender that stalls cannot keep
  the budget. An envelope over 8 MiB that
  does not fit is refused at the recipient's gateway `503` with `Retry-After`
  and `X-SHN-Not-Acted: at-capacity`, recorded as its `routing` refusal, before
  its system is called. An envelope at or under 8 MiB is never counted.
- **Added (requester):** the caller of a leg the recipient's gateway refused
  that way gets `503` with the wait: the Hub relays the attestation, and nothing
  was done, so the leg can be sent again.
- **Added (configuration):** `ATTACHMENT_INFLIGHT_BYTES` sets the budget. Unset,
  it is a tenth of the task's memory, read from the container's cgroup or, on
  Amazon ECS, from the task metadata endpoint, or 64 MiB when neither states it,
  and never below the attachment ceiling. The boot log states the value and
  where it came from.

## A documentation attachment has its own size bounds, and a payer may declare the largest file it accepts (v1.1.0)

- **Changed (requester and recipient):** a CDex documentation attachment
  submission (`cdex-attachment-submit`) is no longer held to the 8 MiB the
  network carries on every other leg (just under 6 MiB of body). Its body may
  be up to the network's attachment ceiling, 16 MiB, and its sealed envelope
  up to 22 MiB, the SDK's per-leg caps (`MaxAttachmentBytes`,
  `MaxRequestBytesFor`). The provider's gateway reads a submission up to its
  ceiling and refuses one over it `413` `request body too large` (`routing`)
  before reading anything in it; the payer's gateway refuses one over its own
  ceiling the same way before its system is called. An envelope over its
  leg's limit is refused `413` naming that limit. A gateway reads an envelope
  up to the largest limit of any leg, then holds it to its own leg's. A
  gzip-coded submission or envelope has the same bounds as an uncoded one.
- **Added (configuration):** `ATTACHMENT_CEILING_BYTES` sets a lower ceiling
  than the network's 16 MiB; a higher one refuses to boot.
  `PAYER_ATTACHMENT_MAX_BYTES` is a payer's optional declaration of the
  largest single inline attachment (file) its system accepts, in bytes after
  base64 decoding, the value its capability declaration states as
  `attachmentMaxBytes`; a provider
  gateway refuses to boot with it.
- **Added (requester):** a provider's gateway reads the payer's declared
  `attachmentMaxBytes` from the registry feed and refuses a submission
  carrying an inline file over the smaller of it and its own ceiling `413`
  `attachment too large: an inline attachment is N bytes, over the M the
  payer's system accepts` (`routing`), before anything is sent, at every
  level. Only inline files are measured, each on its own and from its base64
  length, never decoded and never from `Attachment.size`: a file by `url`,
  content with no inline file and `data` that is not well-formed base64 are
  carried.
  A payer that declares no limit has only the ceiling applied.

## An answer over the network's limit is refused, never relayed cut short (v1.1.0)

- **Fixed (responder):** an answer from the payer's system over what the
  network carries (the sealed answer is bounded by 8 MiB, so just under 6 MiB
  of answer fits) is refused for size and never relayed cut short. The
  payer's gateway answers the Hub `502 {"error":"response body too large",
  "rule":"routing"}` with `X-SHN-Delivered: yes`, its statement that its
  system answered and which refusal it made, and records its own `routing`
  refusal. That holds for a `2xx` answer and for an
  application error alike.
  - Before, a `2xx` answer was read up to 8 MiB and sealed as read, so an
    answer over it was relayed cut short (a DTR questionnaire package
    included), and one between about 6 and 8 MiB sealed over the Hub's limit
    and failed there. A non-`2xx` answer over 6 MiB was a `502` saying the
    payer's system gave no answer the gateway could carry.
- **Changed (Hub):** the Hub relays that statement as `502 forward to
  recipient failed: the recipient's gateway refused its system's answer`,
  delivered `yes`, with the statement's `rule` when it is one of the closed
  refusal rules (never the recipient's own reason), and refuses a `2xx`
  answer over the limit it reads itself as `502 response body too large`, delivered
  `yes`. It honours `X-SHN-Delivered: yes` from a recipient's gateway only on
  a `502`, which a gateway sets only when it refuses to send its system's
  answer.
- **Fixed (requester):** the requester's gateway answers its caller `502
  {"error":"response body too large"}` with `X-SHN-Delivered: yes`, and records
  a `routing` refusal by the payer's gateway, the Hub or itself, whichever
  refused the answer, with the Hub's delivery `yes` when the Hub refused it
  (none when this gateway refused the Hub's answer). A payer gateway's
  refusal on another rule is answered `502` saying the recipient answered and
  its gateway refused to send the answer, delivered `yes`, and recorded on
  the rule the Hub relayed (`other` when it relayed none). A missing
  `X-SHN-Delivered` on a gateway's own answer means delivery is not stated.

## Request bodies may be gzip-coded, and answers are gzip-coded on request (v1.1.0)

- **Added:** the provider's ingress (its PA routes, coverage eligibility, the
  CDex `$submit-attachment` routes at the plain endpoint and at each payer's
  return path, and `GET /cdex/payers`), the token endpoint, the route the
  network delivers a leg to, and the operator's `/scenario` routes read a
  request body sent with `Content-Encoding: gzip` decoded. What the
  gateway reads, carries, verifies, hashes and records is the decoded body,
  so a gzip-coded exchange is the exchange it would be uncoded; a `/scenario`
  caller's assertion is verified over the decoded body. The network's limit
  applies to the decoded body: one that decodes past it is refused `413
  request body too large`, as an uncoded one is, and is never inflated past
  the limit. The coded body is read no further than the most any gzip of a
  body at the limit takes: a coded body that decodes to little or nothing
  for longer is refused `413` the same way.
- **Changed (network rule, every level):** a request body in any other
  content coding, or in a stack of codings (`gzip, gzip` included), is refused
  `415 unsupported content coding` with `Accept-Encoding: gzip`, the coding
  the gateway decodes, and recorded as this gateway's refusal on message
  integrity. The Hub refuses one the same way, and a requester's gateway
  records the Hub's `415` as the Hub's refusal on message integrity. The body
  is not read to guess what it is. The coding is refused where the body is
  read, so a caller is refused first on any authentication that does not
  need the body: the ingress's bearer, the network's delivery assertion, the
  Hub's holder assertion, a `/scenario` caller with no assertion. Where the
  caller's credential is verified over the body (the token endpoint's form, a
  stated `/scenario` assertion), the coding is refused first. A FHIR operation
  route answers it as an `OperationOutcome`, as it answers each of its
  refusals; the token endpoint answers it as an OAuth error, `invalid_request`.
  - Before, the coding was not looked at: a body labelled with a coding but
    sent uncoded was read as sent, and a gzip-coded body was refused as
    whatever its coded bytes failed to parse as (`400`). A body that is not a
    whole gzip stream is still `400 read body failed`.
- **Added (answers):** on the provider's ingress, the CDex routes and
  `GET /cdex/payers` included, and the route the network delivers a leg to,
  an answer of at least 1 KiB is gzip-coded when the
  caller sends `Accept-Encoding: gzip`, and every answer states `Vary:
  Accept-Encoding`. An answer with no body, an event stream, or one already
  coded is sent as written. The token endpoint's answer, which carries a
  bearer, and the operator's `/scenario` answers, which carry a scenario's
  resume token, are never compressed and have no `Vary` header: a compressed
  answer's length can reveal a secret repeated across answers. The tokens an
  envelope carries are each bound to one leg and refused if replayed, so
  envelope answers are compressed.

## A gateway declares what it takes, and a leg its recipient does not take is a 422 (v1.1.0)

- **Added (declaration):** at each start a gateway declares to the registrar the
  legs it compiles for its role (`PUT /register/{id}/capabilities`). A gateway that
  answers none declares an empty list. It sends the declaration again, backing off
  to every 10 minutes, until the registrar has it. A `409` is logged once and not
  resent: the registrar holds a declaration issued no earlier, or the holder's list
  was set when the network was founded and no declaration applies to it. A `404` or
  `405`, as a registrar older than the declaration answers, is logged once after
  four tries and then tried hourly in silence, so a registrar updated later has the
  declaration with no restart. A failure is logged and never stops the gateway.
  `GET /health` gains the check `capability-declaration`, with a registrar, and with
  status always `ok`: `lastSuccess` when it was stored, `lastError` when it was not,
  and neither before the first answer.
- **Added (registry):** the registry a gateway converges from the feed carries each
  holder's `legs` and `attachmentMaxBytes`.
- **Changed (caller):** the network now refuses, before forwarding, a leg its
  recipient does not declare it takes: the Hub answers `422` with
  `X-SHN-Delivered: no`. A provider's gateway answers its caller `422` with the Hub's
  reason as it stands, where such an answer would be `502 hub refused the exchange: …`.
- **Changed (exchange record):** that refusal is the Hub's, on `routing`; before,
  such a reason read `other`. Both changes read the status and the header, never the
  reason.

## A pended PAS answer's payer-url is re-keyed to the network (v1.1.0)

- **Changed (provider, default):** a provider's gateway relaying a payer's
  answer to a PAS submit, update or inquiry to its own system re-keys the
  `payer-url` of each Task in it (registered edit `E-10`,
  `pas-pend-return-rekey`) to its documentation return path for the payer the
  exchange was routed to, `cdexroute.ReturnBase(PROVIDER_DAVINCI_INGRESS_BASE_URL,
  <payer participant id>)`, so documentation the provider sends there reaches
  that payer through the network. Only a `payer-url` input written as a
  `valueUrl` is re-keyed; nothing else in the answer changes, and the payer's
  answer crosses the network as its system sent it. The re-key is made only for
  a payer whose registry entry lists `cdex-attachment-submit`: the Hub refuses that
  leg to a payer that does not take it, so a payer on an earlier release keeps its
  own address, carried as sent.
  - Before, the answer was relayed exactly, and the `payer-url` named the
    payer's own address, off the network.
  - A gateway with no return path to write refuses such an answer `502` as a
    fidelity refusal of its own edit, stage `build`. A released gateway does
    not reach it: see the boot change below.
- **Changed (boot; can stop an upgraded gateway from starting):** with
  `PROVIDER_DAVINCI_INGRESS` on, the gateway refuses to start unless
  `PROVIDER_DAVINCI_INGRESS_BASE_URL` is an absolute `http` or `https` URL
  with a host, no `?` or `#` and no user information, so every return path can
  be built under it. These shapes now refuse to boot, where before they started:
  - a base with no host (`http://`, `https://`);
  - a base with a query, an empty one included (`https://gw.example/fhir?tenant=1`,
    `https://gw.example/fhir?`);
  - a base with a fragment, an empty one included (`https://gw.example/fhir#x`,
    `https://gw.example/fhir#`);
  - a base with user information (`https://user:pass@gw.example`), which every
    re-keyed `payer-url` would carry.

  A missing base and one that is not `http` or `https` refused to boot before
  and still do. A gateway with the provider ingress off is unaffected: it
  starts with any of these values set, as before. `engine.New` applies the same
  rule to `Config.IngressBaseURL` when the ingress is on, and returns an error
  for those shapes, where before it checked only that the base was set.
- **Changed (signed content):** the re-key is made even where an in-payload
  signature covers the `payer-url`; that signature then no longer verifies in
  the provider's copy. It is the only edit the gateway makes to signed content:
  every other edit is still refused `422 signed content cannot be edited`.
  This is a recorded exception to [`STABILITY.md`](STABILITY.md)'s terms for
  the full PAS pass-through, scoped to this edit (STABILITY.md, "One recorded
  exception, v1.1.0").
- **Additive (wire):** the answer the gateway writes to its own system names
  each disclosed edit in `X-SHN-Edited`, one value per edit: the edit's name,
  then `; signed="<signatures>"` when a signature covered what it changed,
  each signature named once by its carrier
  (`pas-pend-return-rekey; signed="Bundle.signature"`).
- **Additive (record, access line):** `engine.ExchangeRecord.EditsNotMade`,
  and the access line's `editsNotMade` (`diagnostics.AccessLine.EditsNotMade`), name a default
  edit the gateway could not make, and why (`engine.EditNotMadeValues`):
  `E-10:no-structural-payer-url` for a `payer-url` that is not a string
  `valueUrl`, carried as sent, `E-10:unreadable-answer` for an answer that
  cannot be read as JSON, and `E-10:payer-does-not-take` for a payer whose list
  lacks the leg, that declares no list, or that the gateway cannot read.
  `ExchangeRecord.AnswerEdits` names `E-10` when the
  re-key was made.
- **Additive (Go API):** `relay.EditPASPendReturnRekey` (`E-10`) and
  `relay.Payload.SignedEdited`; `engine.EditedHeader`,
  `engine.ExchangeRecord.EditsNotMade`, `engine.EditNotMadeNoStructuralPayerURL`,
  `engine.EditNotMadeUnreadableAnswer`, `engine.EditNotMadePayerDoesNotTake`
  and `engine.EditNotMadeValues`. The
  ownership rules of the `pas-claim`, `pas-claim-update` and
  `pas-claim-inquire` answers to the requester's system permit `edited` with
  `E-10`.

## A provider's system sends CDex documentation to a payer through the network (v1.1.0)

- **Added (requester, evolving):** the CDex 2.1.0 `$submit-attachment`, a new
  exchange leg, `cdex-attachment-submit` (staged `pa.cdex-attachment-submit`).
  A provider gateway with its Da Vinci ingress takes it at
  `POST /$submit-attachment`, routed by the submission's `PayerId` to the
  registered payer it names, and at each registered payer's return path,
  `POST /cdex/payer/{payer}` and `POST /cdex/payer/{payer}/$submit-attachment`,
  routed to that payer. `GET /cdex/payers` lists the payers that take the leg with
  their return paths. The submission and the payer's answer are carried as sent.
  Beside the size bounds, the content coding rule and the Hub's `422` for a payer
  that does not take the leg, the gateway refuses it with no registered payer to route to (422, `routing`: at the
  plain endpoint, no `PayerId`, two that differ, or one naming no registered
  payer; at a return path, a path naming no registered payer), when it names
  no one patient to bind (400, `authority`: a body that is not a
  `Parameters`, no readable `MemberId`, or two that differ), when it
  repeats a member name (400, `integrity`) or above the attachment ceiling (413),
  and a payer answer that repeats a member name is refused 502 (`integrity`).
  A `PayerId` that names another payer than the return path's, or one naming
  no registered payer, is carried and noted (`cdex.payer-id-differs`). The leg
  rides no declared contract line.
- **Added (recipient, evolving):** a payer gateway carries the submission to
  the payer's own `$submit-attachment`, under the CDex base the payer
  publishes in its `.well-known/davinci-configuration`
  (`davinci_cdex_attachsubmit_endpoint`), when same-origin with
  `PAYER_DAVINCI_BASE_URL`, else under `PAYER_DAVINCI_BASE_URL`. It binds the
  member from `MemberId` as on the other legs, and relays the payer's answer
  exactly, its media type included.
- **Additive:** a provider gateway's `.well-known/davinci-configuration` names
  its ingress base as `davinci_cdex_attachsubmit_endpoint#2.1`; the exchange
  kind `cdex-attachment-submit`, the exchange routes `cdex-submit` and
  `cdex-return-submit` and the observer tag `cdex-ingress` are added. The
  exchange metrics' series bound rises with the new kind (`MONITORING.md`).
- **Additive (Go API):** package `pa/cdexroute`
  (`github.com/SmartHealthNetwork/shn-gateway/pa/cdexroute`) builds a return
  path's address (`cdexroute.ReturnBase(ingressBase, payer)`, at
  `cdexroute.Prefix` plus the payer's path-escaped participant id), from the
  ingress base and the payer's participant id alone; and
  `scenariodriver.Driver.SubmitAttachment` (Evolving) posts a submission
  through the ingress.

## A request body over the network's limit is refused 413 (v1.1.0)

- **Fixed:** a request body over the network's limit (8 MiB, as the
  participant protocol states) is refused `413` with the published reason,
  `request body too large`, and recorded as a `routing` refusal: no route on
  the network carries it. That covers every provider ingress route (CRD, DTR,
  PAS, PAS inquire, eligibility, the federated query), the module 1 route
  `POST /scenario/pa/inquire`, the route the network delivers a leg to on the
  recipient's gateway, and the Hub's `/route`. A FHIR
  operation route answers it as an `OperationOutcome` with the reason as its
  diagnostics, as it answers each of its refusals; CDS Hooks, the delivery
  route and the Hub answer `{"error":"request body too large"}`.
  - Before, the body was cut at the limit and then refused as whatever the
    cut-off bytes failed to parse as: `400 parse … failed` at the ingress,
    `400 decode envelope failed` at the Hub, and `400 decode envelope failed`
    recorded as `integrity` at the delivery route.
- **Fixed (requester):** a request whose sealed envelope would be over the
  limit (the ciphertext is base64 in the envelope, so a body somewhat under 8
  MiB can seal over it) is refused `413 request body too large: sealed for the
  network it is over the 8 MiB an envelope may carry` before anything is
  sent, and before a token is minted unless only its token and involved list
  take its envelope over the limit, recorded as this gateway's `routing`
  refusal.
  The Hub's own `413` reaches the caller as a `413` and is recorded as the
  Hub's `routing` refusal.
  - Before, such a request was sent and cut at the Hub, and the caller got
    `502 hub refused the exchange: decode envelope failed`.

## The FHIR connector refuses an answer that repeats a member name (v1.1.0)

- **Changed (network rule, every level):** the bundled FHIR system-of-record
  connector read the participant's own FHIR server leniently: an answer that
  repeats a member name, exactly or under case folding, was read one way (the
  last of the repeated members) wherever no stricter reader looked at it
  afterwards, and acted on. FHIR JSON allows no such answer (property names
  SHALL be unique). Every read and search the connector makes now refuses it as
  the system's invalid response, wherever in the answer the repeat is, and the
  gateway records the refusal on message integrity, the call `malformed`, on a
  leg it answers. What each answer becomes; a repeat inside a resource that a
  stricter reader already refused keeps its refusal, except where noted:
  - **Federated query (a facility's gateway):** the member's Patient search
    repeating a member at the Bundle level was answered as if clean; it is now
    the patient-match `403`. The member's own Patient read repeating a member
    was refused `502 system of record returned another patient's resource`
    (the patient fence's strict reading); it is now `502 system of record
    returned an invalid response`. Records read from a server that cannot
    search, repeating a member at the Bundle level, were read one way; they are
    now refused `502`.
  - **Legs a payer's gateway answers (CRD order-select and order-dispatch, PAS
    claim and update, inquiry, the DTR questionnaire fetch):** the member's
    Patient search repeating a member at the Bundle level bound one reading
    and the leg was answered; it is now `502 system of record returned an
    invalid response`.
  - **Coverage eligibility (a payer's gateway):** the member's Patient, the
    Coverage and the insurer Organization repeating a member were read one
    way; each is now `502 system of record returned an invalid response`.
  - **Patient-authored DTR:** the member's Patient search repeating a member at
    the Bundle level was read one way; it is now the patient-match `403`.
  - **Requests a provider's participant sends (CRD, DTR and PAS ingress and
    origination):** the member's Patient, the payor Organization a request is
    routed by, the order, its supplier, the supplemental report, and the
    clinical facts a DTR fill or home-oxygen evidence reads were read one way
    where they repeated a member, and a filled value could come from either
    reading; each is now `502 system of record returned an invalid response`
    to the participant's own caller (a prefetch fill below `strict` carries the
    request unfilled, as for any read that fails).
  An answer with no repeated member is read exactly as before, including one
  the gateway's strict reader cannot finish (a string that is not well-formed
  UTF-8, or nesting past its bound): such an answer is walked as the
  connector's decoder reads it, and refused only for a repeat.
- **Changed (a bound on the repeat check, every level):** where the gateway's
  strict reader cannot finish a body, the check for a repeated member name
  walks it as encoding/json reads it. That walk now goes no deeper than 10,000
  levels of nested objects and arrays, encoding/json's own bound, so the
  memory the check takes is bounded on every body it reads,
  a peer's request included. A body nested deeper is read by no decoder, and
  the check stops where it goes deeper: a repeat before that point is still
  refused as a repeat; otherwise the path refuses the body as it refuses any
  body it cannot read. So on a request nested more than 10,000 levels deep
  whose only repeat is past that depth, or after it in the body, the answer's
  text is that path's unreadable-body refusal (for coverage eligibility, `400
  parse eligibility request failed: …`, not recorded as message integrity)
  where it was the repeated-member refusal; the status is unchanged.
- **Go API:** `engine.SoRRepeatedMember()` is the read error a connector
  returns for an answer that repeats a member name.

## A request leg's token is verified before the leg is sent (v1.1.0)

- **Changed (requester):** the gateway verifies the token `POST /authorize`
  mints for each request leg before sealing it in: signed by the
  Authorization Framework's key and bound to exactly that leg (its frame,
  operation, correlation, holder, patient and payload hash). A 2xx answer with
  no token, a `null` token or an unsigned one is an authorization failure too.
  Either way the leg is not sent, the caller gets `502 authorization failed`,
  the leg is recorded as this gateway's refusal on `authority`, and the token
  outcome is `failed`.
  - Before, such a leg was sent, and the Hub refused it: the caller got
    `502 hub refused the exchange: authz token verification failed`, and the
    leg was recorded as the Hub's refusal on `authority`.
- **Changed (responder):** an answer whose authorize answer carries no token,
  a `null` one or one with no signature is not sent. What the payer's gateway
  answers is in "A responder verifies its answer token, and attests its system
  answered when it cannot send the answer" above.
  - Before, the answer was sent with the zero token, and the Hub refused it
    (`response leg authorization failed`, delivered). The requester recorded
    that as the Hub's refusal on `authority`.
- **Changed (involved patients):** an involved patient whose authorize answer
  carries no token, or one with no signature, is left out of the involved list
  as `failed`. Before,
  an answer with no token was left out as `unlabelled`. An unsigned token that
  carried its label was put in the list, and the Hub then refused the whole leg
  (`involved patients refused`).

## The coverage refusals for a member the gateway names no patient for drop "system of record" (v1.1.0)

- **Changed (refusal text):** the Da Vinci ingress's no-coverage refusals for a
  member the participant's system of record names no patient for (one it does
  not hold, or holds but cannot name) end in `(this gateway's records name no
  patient for this member)`, where they ended in `(this gateway's system of
  record names no patient for this member)`:
  - CDS Hooks: `412 no coverage to route by: send prefetch.coverage or
    fhirServer (this gateway's records name no patient for this member)`, and,
    with `CDS_FHIR_SERVER_READ=off`, `412 no coverage to route by: send
    prefetch.coverage (this gateway's records name no patient for this member,
    and it does not read fhirServer)`;
  - DTR `$questionnaire-package`: `422 no coverage to route by: send the
    coverage parameter (this gateway's records name no patient for this
    member)`.

  Statuses and conditions are unchanged, and so is each reason's beginning,
  `no coverage to route by:`, the beginning the participant protocol documents
  for these CDS Hooks refusals. `no coverage in request or system of record`
  is unchanged byte for byte. A caller that matches a whole reason text must
  match the new explanation; one that matches the documented beginning is
  unaffected.

## A requester records the Authorization Framework's audit refusal by its rule (v1.1.0)

- **Changed (records and metrics):** when the Authorization Framework cannot
  record its decision, it answers `POST /authorize` with 502
  `{"error":"decision audit failed","rule":"audit"}`. A requester's gateway now
  reads `rule` and records the leg as refused by the Authorization Framework
  on the `audit` rule, where it recorded `other`. That covers the access line's
  `outcome` and `refusal`, `Exchange` (its `outcome`), `ExchangeRefused`,
  `ExchangeRefusedByRule`, `shn.gateway.exchanges` and
  `shn.gateway.refusals`. So a whole Audit Plane outage, which the Framework
  meets before the Hub does, reaches the per-rule `audit` refusal alarm.
  - The rule is read only from the field of a 502, never from the error
    text. A 502 that states no rule, or a rule this gateway does not read,
    and a 500 that states one, are this gateway's refusal on `authority`, as
    is a Framework that cannot be reached: no authority could be obtained. A
    403 stays the authority denial.
  - Your caller's answer is unchanged: the opaque 502 `authorization
    failed`.
  - `LegOutcome` (`failed`), the token outcome (`unavailable`), an answer's
    own authorization error class (`other`) and the involved-patient token
    omissions (`failed`) are unchanged.

## A system of record's answer that repeats a member name is recorded as message integrity on every leg (v1.1.0)

- **Changed (exchange record):** a read or search of the participant's own
  system of record whose answer the gateway knows repeats a member name (a
  search page, or a read the connector reports with `engine.SoRInvalidAnswer`:
  the bundled FHIR connector does, for a member's Patient) was recorded
  `upstream-error`, with no rule: on the federated query a facility answers,
  coverage eligibility, patient-authored DTR and the member binding of a leg
  the gateway answers. A requester's gateway records its own system's failed
  read as before.
  The participant's answer to a forwarded operation that repeats a member name
  was already recorded `refused` by the gateway on `integrity`, with the call
  `malformed`. These reads are now recorded the same way: a body that can be
  read two ways is refused on message integrity, and it was the participant's
  system's answer that was malformed. The refusal and the requester's answer
  are unchanged at every level, for example `502 system of record returned an
  invalid response` for a records search and the patient-match `403` for the
  federated query's patient lookup. An alarm that counts `upstream-error` no
  longer counts it; one that counts refusals on rule `integrity` does.
- **Go API:** `engine.SearchError` and `engine.SoRReadError` gain `Unwrap`,
  which reports an answer that repeats a member name as
  `relay.ErrDuplicateKey`, and an unexported field each, so a struct literal of
  either from another package must name its fields. `engine.SoRInvalidAnswer(body)`
  is the read error for an answer a connector could not read; it reports a
  repeated member name that way too.

## Module 1's origination routes are recorded, and a fidelity refusal names its stage (v1.1.0)

- **Additive (monitoring):** each call a provider's gateway answers on one of
  module 1's `/scenario` routes that originates (builds and sends a request of
  its own) now writes an access line and an exchange record, and reports the
  exchange metrics (EMF and OpenTelemetry), as an ingress call does: direction
  `ingress`, route `scenario-*` (the route's path joined by `-`, such as
  `scenario-uc07-complete`), `sender` this gateway, `exchange` and
  `correlationId` the first leg's the call sent (a refusal may belong to a
  later leg). Its latency is the whole call, a flow of legs: it is on the
  access line (`latencyMs`) but feeds neither `ExchangeLatency` nor the
  exchange duration and stage instruments nor `/internal/stats` latency; the
  exchange count, its outcome and its refusals count as for any exchange.
  A refusal carries its real rule: the Hub's or a peer's,
  `routing` for a coverage naming no payer the network registers,
  `authentication` for a refused `/scenario` caller, `fidelity` for claim facts
  stated for an order the member does not hold. Before, these calls wrote no
  access line and reported no refusal metric. The local routes (`uc06/cancel`,
  `uc07/cancel`, `uc07/pending`, `reset`) are not recorded. `ActiveRequests`
  counts the recorded calls as `ingress`. At `observe`, one diagnostic
  `conformance.result` closes an origination call, counting its legs'
  findings together.
- **Go API (additive):** `engine.ExchangeOriginationRoutes` names the routes
  of `engine.ExchangeRoutes` that module 1's origination calls are recorded
  under.
- **Additive (monitoring):** a fidelity refusal names its stage: the access
  line's `refusal.stage` and the record's `RefusalStage`
  (`recording.RefusalStages`; the engine adds no alias): `build`, SHN refused
  to build the message the refusal is about, because of what the caller
  declared or did not state; `verify`, an edit or message it built failed its
  own verification. The OpenTelemetry `shn.gateway.refusals` instrument gains
  the attribute `shn.refusal.stage` (`none` for every other rule, `build`,
  `verify`, `other`), so every one of its series gains the label
  (`shn_refusal_stage` in Prometheus, `none` off fidelity): a query that
  matches the series' labels exactly adds it, or aggregates it away
  (`sum without (shn_refusal_stage)`). ExchangeRefusedByRule{rule=fidelity} counts fidelity
  refusals at stage verify; build-stage refusals count in ExchangeRefused and
  the OTel refusals instrument with shn.refusal.stage=build. No EMF line's
  dimensions change.
- `deploy/monitoring/prometheus/alerts.yml`'s fidelity and audit rule leaves out
  `shn_refusal_stage="build"`.
- `docs/MONITORING.md`, "Access lines"; `docs/CONFIGURATION.md`, "Access
  lines (always on)"; `STABILITY.md`, "Access lines".

## The evaluation bundle's reference provider checks TLS certificate chains (v1.1.0)

- **Security (evaluation bundle):** the reference provider in `deploy/eval`
  (upstream `br-provider` at its pinned commit) skipped the TLS certificate
  chain check on its outbound HTTPS by default: upstream sets
  `security.ssl-verify` to false, which installs a trust manager that accepts
  any chain. Its connections to the gateway are plain HTTP, but a FHIR server
  a user adds in the provider's settings, and the discovery, UDAP
  registration, token and userinfo calls to it, went through that manager.
  `compose.eval.yml` now sets `SECURITY_SSL_VERIFY: "true"`, so a server's
  chain must reach a root in the image's JVM trust store. A server on a
  private CA needs that CA added to the trust store.

## The evaluation bundle's reference payer builds again (v1.0.0)

- **Fix (evaluation bundle):** `deploy/eval/brpayer/build.sh` failed in
  upstream's frontend stage, on type errors in test files upstream's
  `.dockerignore` leaves out of its build: the script sent the pinned tree
  to Docker on standard input, where `.dockerignore` does not apply. Both
  reference builds (`brpayer/build.sh` and `brprovider/build.sh`) now build
  from the pinned tree written out as a directory, as upstream builds it,
  and pin the images of the build's tools (bun, Python and Maven) by digest.
  The final image's base, the distroless Java runtime, is not pinned, so
  each build takes its current Java patches.

## The validator and evaluation images' JVM trusts no eMudhra emSign root (v1.0.0)

- **Security (deployment):** from v1.0.0, the validator image
  (`deploy/validator`, every IG line) and the evaluation kit's images
  (`deploy/eval`: HAPI, and the reference payer and requester) no longer trust
  the four eMudhra emSign root certificates (emSign Root CA - G1, emSign ECC
  Root CA - G3, emSign Root CA - C1, emSign ECC Root CA - C3) that Oracle's
  Security Alert for CVE-2026-114820 removes from the JRE. Their JRE reads its
  trust store through links to the runtime base's
  `/etc/ssl/certs/java/cacerts`; each build removes the four from that store
  by SHA-256 fingerprint, with no network, and fails if any remains
  (`deploy/validator/truststore/drop-emsign-roots.sh`). The reference payer
  and requester stay the pinned upstream commits' builds, plus that one edit
  (`deploy/validator/truststore/wrap-image.sh`, which also checks the built
  image); their build scripts rebuild an image built before v1.0.0. Every
  other root the base carries is unchanged. An image built from a release
  before v1.0.0 still trusts them: rebuild it from v1.0.0 or later.

## The gateway starts only on a network that accepts wire protocol 2.0.0 (v1.0.0)

- **Start:** the gateway sends wire protocol `2.0.0`'s leg names, so it reads
  discovery once at start and refuses to start unless the descriptor's
  `wireProtocolVersionsAccepted` contains `2.0.0` (with the field absent, unless
  `wireProtocolVersion` is `2.0.0`). The refusal names the network's accepted list
  and the remedy. There is no fallback to `1.1.0`'s names, and no setting skips the
  check.
- A descriptor the gateway cannot fetch or read stops the start, as before, and now
  says it cannot confirm what the network accepts.
- `docs/CONFIGURATION.md`, "The start check".

## The OpenTelemetry instruments are items of the promise, and the EMF cost is published (v1.0.0)

- **Documentation:** `STABILITY.md` lists every OpenTelemetry instrument the
  gateway exports and every attribute they carry, in the evolving
  `monitoring` class, with how their Prometheus names follow from them; the
  examples in `deploy/monitoring/` are outside the promise.
  `docs/MONITORING.md`, "What EMF costs", gives the EMF lines each kind of
  exchange writes, the lines, bytes and ingestion cost per 1,000 exchanges
  for an example payer's and provider's gateway, and the custom-metric
  cap's monthly cost, as estimates at list prices.

## The monitoring examples alert on refusals, certificates, the ingress key and the registrar feed (v1.0.0)

- **New (examples):** the monitoring examples alert on refusals by rule
  (fidelity and audit at one refusal in a 5-minute period, integrity and
  routing at three, in two of three periods), a server or own certificate
  expiring within 21 days, an ingress signing key within an hour of
  expiry, and a registrar feed not read for over five minutes, each with
  promtool unit tests. The dashboard gains refusals by rule and refusing
  party, request and answer sizes, certificate expiry, the ingress signing
  key, the registrar feed's age and peers, and Authorization Framework
  tokens.

## The OpenTelemetry export carries the Go runtime and process metrics (v1.0.0)

- **New (monitoring):** whenever an exporter is on, the OpenTelemetry export
  carries the Go runtime's `go.*` metrics and the process's
  `process.cpu.time`, `process.memory.usage` (Linux) and `process.uptime`, in
  the evolving `monitoring` class. `docs/MONITORING.md`'s catalogue lists
  each under its OpenTelemetry and Prometheus names.
- **Additive (monitoring):** the certificate expiry gauge now covers the
  OTLP collector's certificate and the gateway's own OTLP client and
  metrics-pull certificates.
- `OTEL_GO_X_DEPRECATED_RUNTIME_METRICS` has no effect, and a boot warning
  says so.

## One page for monitoring the gateway (v1.0.0)

- **New (documentation):** [`docs/MONITORING.md`](docs/MONITORING.md) covers
  every way to watch a gateway: `/health`, `/internal/checks` and
  `/internal/stats`, the access lines with per-party queries for CloudWatch
  Logs Insights, Loki and Splunk, CloudWatch EMF, OTLP push and Prometheus
  pull, and the catalogue of every instrument under its OpenTelemetry,
  Prometheus and EMF names. It also covers running several replicas, stopping
  and troubleshooting.

## Exchange metrics: refusals, stages, sizes, requests in flight, conformance and HTTP (v1.0.0)

- **Additive (metrics):** with `METRICS_SERVICE` set, new EMF metrics beside
  the existing ones, which are unchanged byte for byte: `ExchangeRefused` and
  `ExchangeRefusedByRule`, `ExchangeStageLatency`, `RequestBytes`,
  `ResponseBytes`, `ActiveRequests` (the peak each minute),
  `ConformanceFinding` (without the exchange, as `ExchangeRefused`),
  `ValidatorLatency` and `ObserveCheckDropped` (`docs/CONFIGURATION.md`,
  "Exchange metrics"). Each is also an
  OpenTelemetry instrument when an exporter is on, with the standard
  `http.server.request.duration` for every request the main listener serves.
  Each adds EMF lines per call: a leg from the network writes up to 10 more
  when answered and 12 when refused, a call from the participant's own
  system up to 4 and 6, and each `$validate` call and finding one more.
- **Additive (stages):** a call's stages add up to its latency on every leg:
  a leg from the network adds `rest`, the time in none of its seven stages,
  and a call from the participant's own system splits into `network` and
  `self`. A stage the call did not enter is not reported.
- **Go API (additive):** `engine.ExchangeRecord.RequestBytes` and
  `ResponseBytes`; `engine.Config.ActiveRequestMetric`, `FindingMetric`,
  `ValidatorMetric` and `ObserveCheckDroppedMetric` (`engine.FindingMetric`);
  `engine.CheckKinds`, `ConformanceLevels`, `FindingActions`,
  `ValidatorLaneRouting`, `ValidatorLaneCertification`;
  `engine.CertificationLaneUnavailable.Called`; the test helper
  `engine.Gateway.RoutePatternsForTest`. In `telemetry`: the new instruments
  (`Refusals`, `ExchangeStageDuration`, `ActiveRequests`,
  `ExchangeRequestSize`, `ExchangeResponseSize`, `ConformanceFindings`,
  `ValidatorDuration`, `ConformanceChecksDropped`,
  `HTTPServerRequestDuration`); their keys (`KeyRefusalRule`, `KeyRefusalBy`,
  `KeyStage`, `KeyFindingKind`, `KeyAction`, `KeyTolerated`, and the semantic
  convention's `KeyHTTPMethod`, `KeyHTTPStatusCode`, `KeyHTTPRoute`,
  `KeyURLScheme`, `KeyProtocolVersion`, `KeyErrorType`); their closed lists
  (`Stages` and the `Stage*` constants, `Booleans`, `HTTPMethods`,
  `HTTPStatusCodes`, `HTTPErrorTypes`, `URLSchemes`, `ProtocolVersions`,
  `HTTPRoutePatterns`) and `SemconvOther`; `HTTPRoute` and
  `HTTPStatusErrorPairs`; `Attribute.OtherValue`, `Int` and `Optional`,
  `Instrument.Bound`; and `EMF.SampleActiveRequests`.

## Deleting an ingress signing key retires it without a restart (v1.0.0)

- Deleting an ingress signing key's row now retires the key without a restart: every replica that can reach the database drops it from its cache at its next refresh, within about 30 seconds, and refuses bearers signed with it from then on. A replica that cannot reach the database keeps the key until a reload succeeds.

## The ingress key's log lines name the store error's class (v1.0.0)

- The shared-store ingress key's log lines (a failed reload, warm-up, out-of-band reload or refresh) name the store error's class, such as `timeout` or a Postgres error code, rather than its text, which could quote a host, a user or a statement. The refresh line also names its stage: reload, rotate, or a skipped retry.

## Token requests no longer queue behind a hung key write (v1.0.0)

- When the shared store answers reads but writing a new ingress signing key hangs, token requests no longer queue behind the slow write: after a failed attempt a replica grace-signs at once with its current key, and retries the write once per refresh interval. A token request waits at most one store timeout behind the attempt in flight.

## The gateway ships monitoring examples (v1.0.0)

- **New (examples):** `deploy/monitoring/` holds a Grafana dashboard,
  Prometheus alert rules with their promtool unit tests, a compose example
  (Prometheus and Grafana), and OpenTelemetry Collector recipes for Datadog,
  Splunk, New Relic, Azure Monitor, AWS (on the contrib Collector; ADOT
  carries the same components) and Grafana Cloud. They read
  the gateway's metrics as Prometheus stores them from OTLP push or the pull
  listener. The files are examples, outside the stability promise; the
  metric names and attributes they read are inside it.

## The gateway reports its operational state as metrics (v1.0.0)

- **New (monitoring):** the gateway reports its operational state as metrics, in the evolving `monitoring` class, every minute, over EMF (with `METRICS_SERVICE`) and OpenTelemetry. The metrics are:
  - `GatewayInfo`;
  - `CertificateExpiry`, plus `CertificateExpiryMin` for the server and self roles;
  - `IngressKeyRemaining` and `IngressKeyAge`;
  - `DependencyAge` and `DependencyAgeMax`, for the registrar feed;
  - `PeersKnown`;
  - `TokenAcquisition` by outcome, and `TokenLatency`.

  A value the gateway does not know is left out, never reported as 0. A custom trust bundle named by `SSL_CERT_FILE` or `SSL_CERT_DIR` is reported as one trust-root series.

## The ingress signing key rotates an hour early (v1.0.0)

- The shared-store ingress bearer signing key rotates every 23 hours instead of every 24; each key's validity is unchanged (24 h 6 min). A rotation stalled by an unreachable store, or by a store that reads but cannot write the new key, now grace-signs with the current key for an hour before `/oauth/token` answers 503, so it shows in the key's remaining life and age first. The stall's "rotation deferred" log line is written at most once per refresh tick, with a count of the deferred signings and the store error's class rather than its text.

## Every gateway reports its own exchange stats (v1.0.0)

- **New (monitoring):** `GET /internal/stats`, always on, answers with each
  replica's exchanges over the last minute, five minutes and hour, by direction
  and exchange kind: counts by outcome, rate, and latency at P50, P95 and P99,
  with the mergeable sketch they were read from, and the same for the
  exchanges that called the participant's own system, by exchange kind
  ([`docs/CONFIGURATION.md`](docs/CONFIGURATION.md), "Exchange stats"). It
  uses `/internal/checks`' access rule. Nothing per peer is kept.

## The gateway records what its certificate and key metrics read (v1.0.0)

- **Go API (additive):** `engine.Config.CertRecorder`, `AuthzClient` and
  `ConsentClient` (when the two clients are unset, each call uses `Client`);
  `checks.Target.Client`; `pgstore.IngressKeyStore.KeyTimes`
  (`pgstore.IngressKeyTimes`). Every outbound client keeps the transport,
  timeout and redirect policy it had: nothing about how the gateway connects
  changes. The metrics that read them are under "The gateway reports its
  operational state as metrics".

## How long a call from your own system waited on the network (v1.0.0)

- **Additive:** the access line of a call from the participant's own system
  carries `network` (`diagnostics.AccessNetwork`): `latencyMs`, from handing
  each sealed request to the transport for the Hub to reading the Hub's
  answer, or the connection failing, so the Hub's and the recipient's time
  together; and `calls`, the requests handed to the transport. Requests
  outstanding together are timed once, so it is at most the line's own
  `latencyMs`, and the difference is the gateway's own time. Before, such a
  call recorded only its total. It is absent on a leg from the network and
  on a call that handed nothing to the transport for the Hub. No metric
  dimension changes.
- **Go API (additive):** `engine.ExchangeRecord.Network`
  (`engine.NetworkWait`); `diagnostics.AccessLine.Network`
  (`diagnostics.AccessNetwork`).

## A stop has the time it needs, and an audit drain cut short still leaves its count (v1.0.0)

- **Documentation (deployment):** `docs/DEPLOYMENT.md`, "Stopping the gateway", lists
  each step of a stop with its bound: up to 43 s in all, or 32 s without
  `DIAGNOSTIC_SINK_URL`. It asks for a container stop timeout of 45 s, with the
  setting for `docker run`, Docker Compose, Kubernetes and Amazon ECS. CONFIGURATION.md
  understated the budget, as about 17 s at `observe` and about 28 s with diagnostic
  capture, since neither figure counted the in-memory audit outbox's 10 s drain.
- **Fix (deployment):** the bundle and the two evaluation compose files under
  `deploy/` set `stop_grace_period: 45s` on the gateway's service. Docker's default of
  10 s killed a stopping gateway before its drains ended. At `observe` it lost the
  findings of conformance checks still queued.
- **Audit outbox at stop:** an in-memory outbox with records queued reports their
  number `n` as `AuditQueueDepth` before its drain and, when discovery names an audit
  endpoint to send them to, logs
  `gateway: audit: stopping with <n> records in the in-memory outbox`. When the drain
  ends, it logs how many records were sent or refused (each counted, as before) and
  how many were left unsent (counted `AuditAppendDroppedBy{reason=stopped}`, as
  before), or that what was lost is unknown if the outbox cannot be read. A gateway
  killed during the drain therefore leaves the count it began with and no result, so
  its loss reads as unknown rather than as none. Nothing writes to the outbox yet
  (CONFIGURATION.md, "The audit outbox"), so this takes effect once something does.

## The gateway can export its metrics over OpenTelemetry, pushed or scraped (v1.0.0)

- **New (monitoring):** with `OTEL_METRICS_EXPORTER=otlp`, the gateway pushes
  its metrics over OTLP (`http/protobuf` or `grpc`), configured by a closed
  subset of the OpenTelemetry SDK's settings
  ([`docs/CONFIGURATION.md`](docs/CONFIGURATION.md), "OpenTelemetry metrics
  export"). The CloudWatch metrics are unchanged, line for line.
- **New (monitoring):** with `OTEL_METRICS_EXPORTER=prometheus` (alone or
  beside `otlp`), the gateway serves `GET /metrics` for a Prometheus server to
  scrape, on its own listener at `OTEL_EXPORTER_PROMETHEUS_HOST` and
  `OTEL_EXPORTER_PROMETHEUS_PORT` (default `localhost:9464`), never on the
  gateway's own listener. A bind other than this machine's is served only
  over TLS (`METRICS_PULL_TLS_CERT_FILE`, `METRICS_PULL_TLS_KEY_FILE`) with a
  bearer token (`METRICS_PULL_TOKEN`), a client CA
  (`METRICS_PULL_CLIENT_CA_FILE`) or both; without them nothing is served
  there, and `telemetry-config` says so. A scrape without the token gets
  `401`.
- It differs from the OpenTelemetry specification in two documented ways:
  - **Off by default:** `OTEL_METRICS_EXPORTER` unset means `none`, not `otlp`.
  - **A setting that is not valid never stops the gateway, and never sends
    metrics to a guessed place:** a tuning setting falls back to its default,
    a metrics form that is not valid gives way to a valid general form, and a
    destination or credential setting with no valid form left turns OTLP
    export off. Each is named in a boot line and fails the new
    `telemetry-config` check with the new code
    `invalid-telemetry-configuration`.
- **New (monitoring):** `OTEL_CONFIG_FILE` names an OpenTelemetry
  configuration file (`file_format` 1.0) that governs in place of the other
  `OTEL_*` settings. One periodic OTLP reader, one `prometheus/development`
  pull reader (protected by the same `METRICS_PULL_*` settings), the resource and
  views are honoured and build the same export and listener as the settings; what
  the gateway does not support (a second reader of either kind, a `console`
  exporter) is named in a boot line and in `telemetry-config` and turned off on
  its own, and a file that cannot be read or does not parse exports nothing
  ([`docs/CONFIGURATION.md`](docs/CONFIGURATION.md), "The configuration file").
- `/internal/checks` gains `telemetry-config`, present whenever a monitoring
  setting is set, and `telemetry-export`, present while OTLP export is on. Both carry the new result field
  `advisory: true`, which no other check carries. Both, the field and the code
  are in the evolving `monitoring` class.
- The final export runs at stop after the audit outbox drains and the observe
  checks flush, and before the diagnostic publisher's drain; it adds up to 5 s
  to the stop.
- The image carries `/licenses/THIRD_PARTY_NOTICES.md` and the gateway's
  `LICENSE`. The new dependencies are the OpenTelemetry Go SDK and its OTLP
  exporters (v1.47.0), with gRPC and protobuf; its Prometheus exporter
  (v0.69.0), with the Prometheus Go client; and otelconf (v0.27.0), which reads
  the configuration file. The binary links 58 Go modules, 18 of them through
  otelconf (its trace, log and stdout exporters and its propagators, which the
  gateway never runs: none of them has an `init` or sets a global), about 1.2 MB
  in all.

## A gateway other than a provider's that sets an origination profile needs no populate endpoint (v1.0.0)

- **Fix (configuration):** `ORIGINATION_PROFILE=demo` or `provider-data` requires
  `PROVIDER_DTR_POPULATE_URL` on a provider only, since only a provider
  originates. A gateway of any other role that sets a profile used to refuse
  to boot without an endpoint it never calls. It now boots, and builds no
  populate client for the profile. `PROVIDER_DTR_NATIVE=true` still requires
  the endpoint, on any role.
- A provider's gateway is unchanged: a profile without the endpoint still
  refuses to boot.

## The stability promise has tiers (v1.0.0)

- **Documentation (stability promise):** `STABILITY.md`, "Versioning policy",
  puts each item of the binary contract in one of three tiers, set by its class
  ("Tiers at v1.0"):
  - **Full:** only a major release may remove or rename the item, change what
    it means, or narrow its closed set of values. At v1.0 this is the network's
    own surface and guarantees (authentication, authority on each leg,
    consent, routing and addressing, replay, audit, message integrity, and the
    fidelity of the gateway's own edits), discovery, and the Prior
    Authorization workstream's CRD, DTR and PAS pass-through and routing.
  - **Evolving:** a minor release may also remove or rename the item, change
    what it means (its default included), or narrow its closed set of values,
    each with a note here. When a minor release changes an evolving setting's
    default, the gateway logs it at boot in that release, naming the setting and
    its old and new default. A setting still goes through the ignored or removed
    settings tables, so a gateway that still sets it is told, never silently
    changed. At v1.0 this is eligibility, patient-authored DTR, the Federated
    Query Services workstream, modules 1, 2 and 3, and, as before, the items
    inside the promise on the observer event feed and the access line, whose
    clauses widen to these terms; an item outside the promise there stays
    outside. The tiers table names when each evolving class graduates to the
    full terms.
  - **Outside the promise:** `test tooling`, `unsupported` and `SHN-own` items,
    as before.
- A new class, `PA workstream, evolving` (owner `PA workstream`), holds the
  Prior Authorization workstream's eligibility and patient-authored DTR items.
  Five rows move to it: the setting `PAYER_ELIGIBILITY_URL`, the endpoint
  `POST /CoverageEligibilityRequest/$submit`, the observer feed's `legType`
  value `eligibility-ingress`, and the protocol's `transactionType=coverage-eligibility`
  and `transactionType=patient-dtr`.
- A sixth row changes class: `CONFORMANCE_ENFORCEMENT` moves from `module 3` to
  `core`. Its name, its values (`none`, `observe`, `structural`, `strict`) and
  its unset default (`none`) are full; what each level checks is module 3's and
  stays evolving, and `CONFORMANCE_TOLERATE_PEERS` stays `module 3`. No other row
  changes class.
- A section that describes the behavior of an item of an evolving class opens
  with an **Evolving (v1.0)** line naming it.
- Nothing the gateway or the CLI does changes.

## The install bundle passes the conformance level through (v1.0.0)

- **Install bundle:** `deploy/bundle/compose.yml` passes `CONFORMANCE_ENFORCEMENT`
  and `CONFORMANCE_TOLERATE_PEERS` through from whoever runs it, as the
  evaluation bundle does. It sets no default, so the bundle runs at `none` and
  tolerates no payer unless you set them. Before, it passed neither, and the
  level could be set only by editing the file or adding an override file.
- **Install bundle:** it still starts its validator and waits for it to report
  healthy at every level; the gateway sends the validator no payload until a
  level is set (only its connectivity check reaches it). Its `README.md` says so.
- Nothing the gateway does changes.

## A PAS request carries the clinician its order names (v1.0.0)

- **Wire (module 1):** a PAS submission or amendment the gateway builds about
  an order whose `requester` names its clinician carries that clinician's
  records from your system of record: the record the `requester` names, plus
  the Practitioner, PractitionerRole, Organization and Location records it
  references, to two references from the requester, at most 16. The payer
  resolves the order's requester inside the request. Before, such a request
  was refused, by the payer or, on the `provider-data` profile, by the
  gateway's own guard (`502 PAS evidence linkage failed`), after the CRD and
  DTR legs had already gone out.
- **New refusal:** an order naming a clinician whose records your system
  cannot supply, or records outside those bounds, is refused before any leg
  (`422`, naming the reference and the reason), at every conformance level.
  An order naming no requester is unchanged.
- `docs/CONFIGURATION.md`, "Requests the gateway originates", documents the
  carry and the refusals.

## A CRD request's Bundle entries carry absolute fullUrls (v1.0.0)

- **Changed bytes, nothing refused (module 1):** the `draftOrders` Bundle in an
  `order-sign` or `order-select` CRD request the provider's gateway builds
  names each entry by an absolute `urn:uuid:` fullUrl, as FHIR R4 requires of a
  Bundle entry, instead of the order's relative `Type/id`. So does the
  `deviceHistory` prefetch Bundle it builds for an `order-dispatch` request
  when the provider's own search is left out.
- The UUID is a version 5 UUID derived from the request's `hookInstance` and
  the entry's place, never the order's own id, so the same exchange builds the
  same bytes. `selections` and `dispatchedOrders` still name orders as
  `Type/id`, and each order is carried as sent. A payer that resolves orders by
  their type and id is unaffected.

## The image is built for amd64 and arm64, each with an SBOM (v1.0.0)

- **Image:** the published image is an index for `linux/amd64` and
  `linux/arm64`, each image with an attested SPDX SBOM, where v0.63.0's was
  one `linux/amd64` image. Images are signed keyless with cosign; `README.md`
  gives the certificate identity and OIDC issuer to verify a signature with.
- No wire change, and no change to what the gateway sends.

## The gateway knows its own build version (v1.0.0)

- **Binary:** each gateway build carries its version. A release image is
  stamped with its release tag at build (`gateway/Dockerfile`'s
  `GATEWAY_VERSION`). A build without a stamp uses the module version Go
  records (`go install ...@v1.0.0`, or a build from a clone of the tagged
  repository), and otherwise reads as `v0.0.0-unstamped`.
- **`GET /health` (additive):** `version` now reports the build's version when
  `SHN_VERSION` is unset, where it was omitted before. `SHN_VERSION` still
  overrides it.
- The gateway logs its build version at boot, and when `SHN_VERSION` is set to
  something else, the line names both.
- **Binary (additive):** `gateway -version` prints the build's version and where it
  came from (`v1.0.0 stamp`) and exits 0, before it reads any setting, file or
  network.
- No wire change, and no change to what the gateway sends.

## The deprecated Go names stay past v1.0.0 (v1.0.0)

- **Documentation (Go API):** the deprecated `engine` names stay through
  v1.0.0, including those that earlier releases' notes said stay until the
  engine package split or until v1.0.0 (`engine.PendLedger`,
  `engine.InspectNativePASResponse`, `engine.RefusalRules`,
  `engine.Config.ValidatorsByLine` and the rest). So do
  `scenariodriver.Config.ConsoleURL` and `Driver.RunConsoleScenario`, whose doc
  comments said v1.0.0 removes them. A later minor release removes them all,
  naming each in its notes' "Go API" section. Their doc comments say so.
- Nothing the gateway or the CLI does changes.

## A core-only build profile (v1.0.0)

- **Build profile (no compatibility promise):** a build with the `shn_coreonly`
  tag leaves out the engine's workstream zones (the Prior Authorization and
  Federated Query Services adapters and on-behalf building) and the packages
  that assemble the Prior Authorization gateway (`app`, `cmd/gateway`, and
  `connectors/pgstore` while it reaches the Prior Authorization pend ledger and
  continuation store through package `engine`). It compiles only if the
  engine's core names no zone. It must compile in at least one workstream: with
  none, engine init panics.
- The default build, which every release image and `go install` uses, is
  unchanged: the same workstreams, modules, routes and API.
- No configuration or wire change.

## A Go API change is named in the release notes (v1.0.0)

- **Documentation (stability promise):** `STABILITY.md`, "Go APIs are
  SHN-internal", says how a change to the module's Go packages ships after
  v1.0.0, within a major: in a minor release, never a patch, with each
  incompatible change named in that release's notes, in their "Go API"
  section. The Go packages still carry no compatibility promise.
- Nothing the gateway or the CLI does changes.

## The test doubles exist only in a test build (v1.0.0)

- **Go API (no compatibility promise):** the gateway's test doubles and test-only
  seams are now behind the `shn_testdouble` build tag. An untagged build, as every
  release image and `go install` is, no longer links or exports
  `engine.LineFakeValidator`, `engine.NewLineFakeValidator`, `engine.LineFakeCall`,
  `engine.WithFHIRServerTrustForTest`, `engine.EnableIngressForTest` (the ingress
  auth bypass), `relay.ForTest` or `relay.BytesForTest`.
- The module's own tests need `-tags=shn_testdouble`: an untagged `go test ./...`
  of `engine`, `engine/relay` or `app` no longer compiles.
- No configuration or wire change. A released gateway already refused
  `SHN_FAKE_VALIDATOR` at boot, and still does.

## An unset conformance level is `none` (v1.0.0)

- **Behaviour change:** a gateway that leaves `CONFORMANCE_ENFORCEMENT` unset now
  runs at `none`: no payload conformance check runs, no finding is recorded, and
  no validator is needed to boot. Before, an unset level was `observe`, which
  checked every payload, recorded each defect and needed a validator. Payload
  conformance is the participant's opt-in; set `observe`, `structural` or `strict`
  to keep checking.
- Nothing is newly refused. The network rules and the check of a payload this
  gateway itself translated between IG lines refuse at every level, `none`
  included, as before.
- The boot line says when the level came from the unset default:
  `gateway: conformance enforcement=none (CONFORMANCE_ENFORCEMENT unset)`.
- A gateway that sets its level is unchanged.

## The stability promise from v1.0.0 (v1.0.0)

- **Documentation (stability promise):** `STABILITY.md` states the versioning
  policy that binds from v1.0.0, in the tiers below ("The stability promise has
  tiers"). A major release is the only one that may remove or rename a full item,
  change what it means, or narrow its closed set; a minor release may add items and
  values, and may change an evolving item on the evolving terms; a full item is
  deprecated, with a boot warning for at least one minor release, before a major
  release removes it.
- Settings, endpoints, metrics, `/internal/checks` results and their failure codes,
  the protocol (under its own wire protocol version) and the container image are
  covered on those terms, each item in its class's tier.
- The observer event feed and the access line stay evolving surfaces, on the
  evolving terms: a minor release may also remove or rename one of their items,
  change what it means, or narrow a closed set, with a note here. Each one's
  section of `STABILITY.md` says when it graduates; its items then take their
  classes' tiers.
- `/health` and `/internal/checks`: the payload shapes are covered; which checks a
  gateway reports follows its own configuration.
- Diagnostic collection (`DIAGNOSTIC_*`) is test tooling, outside the promise.
- The `shn` CLI, versioned with `shn-sdk`: from `shn-sdk` v1.0.0 the promise covers
  `keygen`, `register`, `login`, `clients`, `revoke`, `rotate` and `doctor`, with
  their flags, exit codes and the key files they write. `eligibility`, `priorauth`,
  `send-test`, `scenario-key` and `scenario-sign` are test tooling.
- Nothing the gateway or the CLI does changes.

## The evaluation bundle passes `CONFORMANCE_TOLERATE_PEERS` through (v1.0.0)

- **Evaluation bundle:** `deploy/eval/compose.eval.yml` passes
  `CONFORMANCE_TOLERATE_PEERS` through from whoever runs it, as it does
  `CONFORMANCE_ENFORCEMENT`. It sets no default, so the bundle tolerates no payer
  unless you set the variable, as any gateway's default.
- **Evaluation bundle:** `deploy/eval/smoke.sh`, SHN's own gate on the bundle,
  runs the gateway strict and tolerates the reference payers it drives, as SHN's
  own provider gateways do. A FHIR profile defect strict would refuse in their
  DTR or PAS answers is recorded as a tolerated finding, and the answer is
  carried. Every other payer and every other check stays strict.
  `payer/smoke.sh` sets neither variable.
- Nothing the gateway does changes.

## The evaluation smoke drives its scenarios with `shn send-test` (v1.0.0)

- **Evaluation bundle:** `deploy/eval/smoke.sh` drives the eight use cases with
  `shn send-test --follow 30`, the command the evaluation README gives you, in
  place of requests of its own. It keeps its `uc01` readiness probe and the
  conformant lane's checks. A scenario still pended after 30 seconds fails it, as
  before.
- **Documentation:** the evaluation README says that UC-06 and UC-07 take the
  attestation's `answer` from the request, which the descriptor's personas do
  not state and the gateway does not supply, and that `shn send-test` states it
  from shn-sdk v1.0.0, the `shn` the README's command needs.
- Nothing the gateway does changes.

## No payer is exempt from the answer checks; a participant tolerates the payers it lists (v1.0.0)

- **Behaviour change:** the reference-payer exemption leaves the gateway. Before, a
  provider gateway on the `provider-data` or `demo` origination lane skipped the check of a
  reference payer's answer to a leg it originated (`validateFHIRPayerIngress`: no validator
  call, no finding, relayed at every level). Every payer's answer is now checked at the
  gateway's level on every lane, and module 1's reference-payer identity set no longer
  reaches the conformance path (`engine.ReferencePayerIdentities` stays, as the set SHN's own
  tolerance lists are pinned to).
- **New setting (additive):** `CONFORMANCE_TOLERATE_PEERS`, `<system>|<value>` payer
  identities, comma-separated (`engine.ParseToleratePeers`; `engine.Config.ConformanceToleratePeers`).
  For a payer's answer, originated or carried (PAS and DTR), from an exchange routed by payer
  identities all listed, a defect the FHIR profile check would refuse is recorded instead and
  the answer carried. Only that check: the content rules (`answer.shape`, `patient.answer`),
  the CDS Hooks answer check, network rules and module 2's bridged certification refuse as
  ever, and a check that could not run is never tolerated. Empty tolerates no one; a malformed entry refuses
  boot; the list is logged at boot (`gateway: conformance tolerated peers=…`).
- **Observer and finding surface (additive):** `ConformanceFinding.Tolerated`
  (`"tolerated": true` on the `conformance.observed` detail), set when tolerance turned a
  refusal into a record. Module 3's.
- SHN's own provider gateways (preview `provider-gw`, `provider-data-gw`,
  `test-provider-gw`, and the Compose two-RI and multiprocess providers) list the reference
  payers until their answers conform. No list is set where a participant runs its own
  gateway: the Kit, a hosted tenant (which cannot set one yet) or the evaluation stack.

## A carried DTR package answer is validated at the provider ingress (v1.0.0)

- **Behaviour change:** a payer's answer to a DTR `$questionnaire-package` request that a
  provider gateway carries for its own participant's system through its Da Vinci ingress is
  `$validate`d at the gateway's conformance level against the operation's output Parameters
  profile (`dtr-qpackage-output-parameters`, which the answer need not declare), as the
  carried PAS answers are. Not at all at `none` or with module 3 absent; recorded at
  `observe`; at `structural` refused for a structural issue and recorded for a deeper one;
  refused at `strict`, where a check that cannot run is refused `500`. A refused answer is
  answered `502` (`ingress validation failed`), recorded as a `fhir-ingress` finding from
  the peer. An empty answer (a `204`, or a `2xx` with no body) has no package to judge and is
  carried as sent.
- **The lines it is judged at are the ones that profile its names.** Every line's output
  profile slices `parameter.name` open, so a line of the other name family leaves the
  package unprofiled and does not judge it. The answer is judged at the lines of the
  line-specific names it uses (`PackageBundle` and `operationOutcome`: 2.0 and 2.1;
  `packagebundle`: 2.2; `outcome` is every line's), the routed line first when it is one of
  them, and is valid when valid at one; an answer using both families must be valid at a
  line of each, and one using neither is judged at every line, where each profile judges
  the absence (2.0.1 requires `PackageBundle`). Module 1's DTR fetch uses the same grouping
  (below).
- Before, an answer that conformed to no DTR line was carried at every level, unless the
  gateway carried it into its own DTR line's names (E-08), which judged it at its names'
  lines. The check now runs before E-08 and whether or not E-08 then renames the answer;
  E-08's own check is gone, so an answer is judged once. A renamed answer is still certified
  at the gateway's line by module 2, refused at every level.
- **What changes for the answers E-08's check refused** (it judged an answer valid at neither
  line of its names at one of them, the routed line, else 2.0):
  - the refusal is `502` (`processing`, `ingress validation failed`, no issues listed), as
    for the carried PAS answers, where it was `422` (`not-supported`, with the issues);
    the issues are to be restored to the refusal;
  - the ingress classifies the answer by its best verdict across both lines, as it does a PAS
    answer across its lines, so one with a structural issue at the line E-08 judged and only
    a deeper one at the other is recorded at `structural`, where it was refused; at `strict`
    it is refused as before;
  - a claim the answer makes (a versioned profile's line, or the lines whose packages define
    a structural marker where it sits) none of whose lines can be judged, for want of a lane
    or a validator that answers, makes the check unavailable: recorded at `structural`,
    refused `500` at `strict`, where the one judged line decided (`422`). `qr-context`
    claims every line, so it alone never does;
  - a line of its names that is neither the routed line nor needed to meet a claim never
    decides when it cannot be judged: where E-08 judged such a line and could not (unavailable: carried at
    `structural`, `500` at `strict`), the other line's verdict now decides, refused `502` at
    `structural` and `strict` when it refuses.
- **Module 1's DTR fetch** judges a payer's package answer at the lines of its names by the
  same grouping, against the profiles the answer declares, as before. A line outside them,
  the routed line or a claimed line included, no longer judges it at all: it neither passes
  it, nor makes the check unavailable when it cannot be judged, nor gives the best verdict.
  An answer such a line passed, left unavailable or found only deeper is now decided by the
  lines of its names (refused at `structural` for a structural issue there); with no lane
  for any of them the check is unavailable (`500` at `strict`), where the routed line judged
  it.
- An unavailable finding names the line that could not be judged (the routed line or a line
  of a claim none of whose lines was judged, else the first line tried), for every payer
  answer judged at candidate lines, PAS included; it named the routed line.
- No reference payer is exempt on the ingress, as for the carried PAS answers. It is payload
  conformance, the participant's own opt-in.

## Each leg is named with its workstream's prefix (v1.0.0)

- **Behaviour change (wire):** the gateway sends every leg's envelope under the leg's
  workstream-prefixed name (`pa.pas-claim`, `fqs.federated-query`), and answers every leg
  under it, where it sent and answered the flat name (`pas-claim`). It reads a request
  under either name. The token's operations do not change.
- The network's Hub forwards each request under the flat name and returns each answer
  under the name its requester used, whatever the descriptor's
  `wireProtocolVersionsAccepted` lists (today `["1.1.0"]`), so a peer on an
  earlier release sends, receives and is answered under the flat names as before. A
  v1.0.0 gateway therefore needs a Hub that reads a leg under either name, as the
  network's Hub does.
- The access line, the observer feed, the metrics and the exchange records keep naming
  each leg by its flat name.

## Module 1 runs only where the participant declares it (v1.0.0)

From shn-gateway v1.0.0, a gateway runs module 1, the `/scenario/*` origination
API, only when `ORIGINATION_PROFILE` declares it (`demo` or `provider-data`). A
provider gateway in front of a system that speaks Da Vinci itself needs no
module 1 configuration.

- **Who is affected:** a provider gateway that calls its own `/scenario/*`
  routes and never set `ORIGINATION_PROFILE`. On v1.0.0 it no longer has those
  routes. To keep using them, set `ORIGINATION_PROFILE=demo`, which is what an
  unset profile meant before. Such a gateway that also sets
  `SCENARIO_CALLERS_FILE` refuses boot until it sets the profile. A gateway
  that already sets the profile, and every payer, facility and PHG gateway, is
  unaffected.
- **Breaking (configuration):** an unset `ORIGINATION_PROFILE` means module 1
  is off, on every role. Before v1.0.0 it meant `demo` for `ROLE=provider`.
  With module 1 off:
  - no `/scenario` route is mounted, and each answers `404`;
  - `PROVIDER_DTR_POPULATE_URL` is no longer required;
  - the Da Vinci ingress and relaying are unchanged.
- **Breaking (configuration):** `SCENARIO_CALLERS_FILE` with no
  `ORIGINATION_PROFILE` refuses boot:
  `gateway: SCENARIO_CALLERS_FILE requires ORIGINATION_PROFILE: with none, module 1 is off and no route serves /scenario`.
- **Behavior change (boot output):**
  - With module 1 off, the boot output says so:
    `gateway: ORIGINATION_PROFILE unset — module 1 is off, and no /scenario route is served`.
  - It names each module 1 setting that is set but unused: `NPI`,
    `PROVIDER_DTR_NATIVE`, `PROVIDER_DTR_POPULATE_URL` and
    `PROVIDER_DTR_POPULATE_TOKEN_URL`. They are still checked at boot as
    before: an invalid `NPI`, or an incomplete `PROVIDER_DTR_*` group, still
    refuses boot.
- **Behavior change (refusal):** the `503` an originating route answered when
  no profile was set
  (`{"error":"origination profile not set: set ORIGINATION_PROFILE (demo|provider-data)"}`)
  is gone, because the route no longer exists.
- **Migrating:**
  - A provider gateway that uses its `/scenario/*` routes sets
    `ORIGINATION_PROFILE` (`demo` keeps v0.63.0's behavior).
  - A provider gateway that only relays its system's own Da Vinci requests may
    drop `ORIGINATION_PROFILE`, `NPI`, and `PROVIDER_DTR_NATIVE` with every
    `PROVIDER_DTR_POPULATE_*` setting (as one group: a partial group still
    refuses boot). It must drop `SCENARIO_CALLERS_FILE`.

## Three retired settings are no longer read, and an unbound amendment's reason moves to `detail` (v1.0.0)

- **Behaviour change (observer feed):** `pend.amendment-unbound` is now one kind.
  The reason an amendment bound no pend this gateway recorded moves from the kind
  (`pend.amendment-unbound:<reason>`) to the event's `detail`. The reason is one of
  a closed set, listed in `STABILITY.md`: `not-pended`, `update-in-progress`,
  `already-decided`, `ledger-unavailable`, `no-prior-claim` or `other-requester`.
  A reader that matched the old kinds reads `kind` and `detail` instead. The event
  is also logged as `gateway: pend.amendment-unbound: leg … correlation …: <reason>`.
- **Behaviour change (configuration):** `PAYER_DAVINCI_PAS_NATIVE`,
  `PAYER_DAVINCI_STRICT_EXTENSIONS` and `SHN_ACCEPT_UNKNOWN_MEMBERS` are no longer
  read. A gateway that sets one, to any value, starts and logs
  `gateway: WARNING: <setting> is set but no longer read: …` once at boot; remove
  it. None of them changed what the gateway relays, refuses or stores:
  - `PAYER_DAVINCI_PAS_NATIVE` was no longer a switch from v0.39.0. Its boot line
    `… is set but is no longer a switch …` is replaced by the warning above.
  - `PAYER_DAVINCI_STRICT_EXTENSIONS` reserved a strict-extensions overlay that
    never had a routing effect.
  - `SHN_ACCEPT_UNKNOWN_MEMBERS` asked for the default, carrying members your
    system of record does not hold. Beside `REQUIRE_KNOWN_MEMBERS=true` it no
    longer refuses to boot: `REQUIRE_KNOWN_MEMBERS` alone decides.
- **Breaking (Go API):** `engine.WithStrictExtensions` is removed. It set a field
  nothing read.
- **Additive (Go API):** `engine.PendAmendmentUnboundReasons`, the closed set of
  `pend.amendment-unbound`'s `detail`.
- A gateway SHN hosts for you no longer renders `PAYER_DAVINCI_STRICT_EXTENSIONS`,
  and the hosted settings no longer offer it.

## The certification evidence's lane qualification backs off (v1.0.0)

- **Behaviour change (load on a validator):** the certification evidence's own qualification
  of a 2.1 or 2.2 validator retries on the gateway's shared backoff, 15 s after the first
  failure doubling to 5 min, each wait drawn from the upper half of its step, where v0.63.0
  retried every 15 s for an hour, then every 5 min. A default lane's first attempt, and each
  re-qualification, also starts after a random part of 15 s. Gateways that a deploy restarts
  together no longer retry one validator in lockstep.
- **Behaviour change (a default lane):** while routing is still retrying a default lane's
  qualification, the evidence posts no corpus of its own. Once routing's attempt passes on the
  same endpoint, for the same line, with the same qualification and within the same budget, that
  pass is the evidence's first qualification; any difference and the evidence runs its own.
  Every re-qualification is the evidence's own run.
- **Behaviour change (verdict text):** while the evidence defers, a default lane's
  `certification validator unavailable` verdict names routing's qualification:
  `…; default lane qualification pending (routing qualifying)`, then `…; default lane
  qualification failed, retrying (routing attempt <n>: <reason>)`, where it read `…; default lane
  qualification pending` or `…; default lane qualification failed, retrying`.
- **Behaviour change (budget):** an attempt lasts up to 120 s, routing's budget, where it lasted
  60 s. The budget bounds an attempt's cost, not what qualifying means: a lane qualifies only by
  passing the readiness corpus, as before. An attempt the budget cuts off is still discarded, never
  resumed.
- **Additive (logs):** `certification_lane_qualification` also logs a change of a failure's
  reason, and carries `attempts` and, on a failure, `next_retry_s`.

## The exchange operations come from the workstreams (v1.0.0)

- `engine.ExchangeOperations` is derived from the compiled-in workstreams, as
  `ExchangeKinds` and `ExchangeRoutes` are: the hooks of the Prior
  Authorization workstream's CDS services, in discovery order, then the
  operations its leg taxonomy declares for a DTR request frame, then `other`.
  Its values are unchanged. Their order is now the derivation's, so
  `order-sign` comes before `order-select`.
- Nothing the gateway relays, refuses, stores or records changes.

## The gateway has an audit outbox (v1.0.0)

- **Additive (store database):** with `SHN_STORE_DATABASE_URL`, your store database
  gains a table, `gw_audit_outbox`, created at start like the gateway's other tables. It
  holds audit records waiting to be sent to the network's Audit Plane, unsigned until
  each send signs them: metadata only, no clinical content, each deleted once the Audit
  Plane accepts or refuses it, at most 10,000 for your holder (one more drops the
  oldest). Without the DSN the outbox is in memory. v1.0.0 writes no record into it yet.
- **Additive (protocol):** the gateway reads the audit endpoint the network's discovery
  names (`endpoints.audit`) at start, and sends its own audit records there, signed with
  the holder key in your `SHN_SECRETS` bundle as each is sent, retrying with backoff. A
  key you rotate (stop the gateway, `shn rotate`, start it) signs what is still
  queued. No setting overrides it (`AUDIT_URL` is still not read).
- **Additive (`/internal/checks`):** a new result, `AUDIT_ENDPOINT`, checks that
  endpoint, and a new failure code, `endpoint-unknown`, says discovery names none (the
  outbox then queues and sends nothing, and the gateway logs it at start).
- **Additive (metrics, with `METRICS_SERVICE`):** `AuditAppendSent`, `AuditAppendRetried`,
  `AuditAppendDroppedBy`, `AuditAppendDropped`, `AuditQueueDepth` and
  `AuditEndpointUnknown`.
- Nothing an exchange sends, refuses or stores changes: queuing a record waits at most
  200 ms for the outbox, and a record that cannot be queued is counted and dropped while
  the exchange goes on as before. See `docs/CONFIGURATION.md`, "The audit outbox".

## A structural marker claims the lines whose IG packages define it (v1.0.0)

- **Behaviour change (fewer `unavailable` answers):** a provider gateway reads
  the structural markers in a payer's answer as claims on lines, and
  `qr-context`, `extension-certificationType` and
  `extension-serviceItemRequestType` each claimed 2.1 alone. A claimed line must
  be judged, so a gateway with no 2.1 validator lane read every answer carrying
  one of them as `unavailable`, whatever its own lines said. The PAS and DTR
  packages of 2.0, 2.1 and 2.2 all define these three where they sit, so each
  now claims every line and decides nothing on its own. Such an answer is
  decided at the lines that judge it. For an answer with a structural defect at
  2.0, at a gateway whose lanes are 2.0 only, by level:
  - `strict`: refused `422` (`ingress validation failed`) instead of `500`
    (`no FHIR validator lane configured for contract line 2.1`; or `validator
    unavailable` when the gateway had a 2.1 lane that did not answer).
  - `structural`: **refused `422`**, where it was recorded as `unavailable` and
    relayed. This is a new refusal: the level the participant chose, applied at
    the line that can now judge the answer.
  - `observe`: recorded as `structural` instead of `unavailable`, and relayed
    as before.
  An answer valid at a judged line is relayed at every level, as before.
- **Behaviour change (claims):** a claim is a set of lines, met when any one of
  them is judged. A versioned `meta.profile` claims its line. A structural
  marker claims the lines whose packages, as the validator lanes load them,
  define it where it sits; `qr-coverage` claims 2.2, as before. No other
  extension claims a line. Together with the qualifying-lane refusal below, an
  answer is unavailable while a claim none of whose lines was judged has a lane
  still qualifying; a claim another of its lines met decides as any line does.
- **Behaviour change (order):** an answer carrying one of the three markers is
  no longer tried at 2.1 before 2.0.
- **Data:** the lines each marker claims come from
  `engine/pa_extension_lines.json`, generated from the PAS and DTR packages each
  line's validator lane loads, never from a marker's name.

## A provider gateway never states a clinician its participant did not (v1.0.0)

From shn-gateway v1.0.0, the requests a provider gateway originates
(`ORIGINATION_PROFILE`) name only a clinician that a source the participant
controls states.

- **Behavior change (configuration):** `NPI` has no default. Before
  v1.0.0, an unset `NPI` stood in as `1234567890`, a placeholder that is not a
  valid NPI, and it reached the CDS Hooks `userId`, attestations and
  eligibility requests.
- **Breaking (configuration):** a set `NPI` must be a ten-digit NPI with a
  valid check digit. Any other value refuses boot:
  `gateway: NPI must be a ten-digit NPI with a valid check digit, got "<value>"`.
- **Behavior change (origination):** the ordering clinician (`userId`) and the
  attesting clinician (an attestation's NPI) come from the first of these that
  names one:
  1. an `npi` the request sends, when scenario caller authentication
     (`SCENARIO_CALLERS_FILE`) verified its caller;
  2. the order's `requester` in the participant's system of record;
  3. the configured `NPI`;
  4. an `npi` the request sends without a verified caller.

  Before v1.0.0, an attestation took a sent `npi` first and the configured
  `NPI` before the record, so the placeholder replaced a clinician the record
  named.
- **Behavior change (refusals):** with no source, the gateway refuses with
  `422` rather than build the request.
  - A CDS Hooks request is refused before any leg:
    `build order-sign request failed: order <ref> names no ordering clinician: …`.
  - An attestation is refused with `attestation names no clinician NPI: …`.
    The single-call UC-06 route and UC-03's oxygen attestation refuse before any
    leg. `/scenario/uc06/complete` refuses before its amendment, and the pend
    stays parked for a corrected request. `/scenario/uc06/start` takes no `npi`,
    so it is refused only when its own order-sign request names no ordering
    clinician.
  - A refusal is recorded as the leg it would have sent failing (`leg.failed`)
    and, where an exchange is recorded, as a fidelity refusal.
- **Behavior change (eligibility):** an eligibility request names the
  configured `NPI` as its provider, and no provider when `NPI` is unset.
- **Behavior change (attestation answers):** a UC-06 or UC-07 request must
  state its answer. Before v1.0.0, a request with no answer was built with
  `"42"` or a default functional-status text. It is now refused:
  `422 answer is required: the request states no answer for questionnaire item <linkId>, …`.
- **Behavior change (sent npi):** an `npi` a UC-06 request sends must be a
  valid NPI, or the request is refused before anything is sent:
  `400 npi must be a ten-digit NPI with a valid check digit`.
- **Additive (Go API):** `scenarioauth.WithCaller` and `scenarioauth.CallerFrom`.
  The gateway's scenario caller authentication puts the caller it verified
  into the request context, and a route reads it with `CallerFrom`.
- **Additive (Go API):** `engine.ValidNPI(npi)` reports whether a value is a
  ten-digit NPI with a valid check digit, the check the boot and a sent `npi`
  apply.
- **Evaluation bundle:** the UC-06 and UC-07 answers are stated by `shn send-test`,
  which `deploy/eval/smoke.sh` drives its scenarios with.
- **Migrating:**
  - A provider gateway whose records name no ordering clinician sets `NPI` to
    its clinician's NPI, or names each order's requester (a `Practitioner`, or
    a `PractitionerRole` and its Practitioner, with a `us-npi` identifier).
  - A gateway that set `NPI` to a value that is not a valid NPI corrects it.
  - A caller of the UC-06 or UC-07 routes states its `answer`.

## A default validator lane retries its qualification until it passes (v1.0.0)

- **Fix:** a default validator lane (`shn-validator-<line>`, when no
  `FHIR_VALIDATE_URL_<line>` is set) qualified once per process. If that one
  attempt failed, for example while several gateways restarted together and
  the validator was busy, the lane stayed unqualified until the gateway
  restarted: the gateway answered a request framed at that line at its own
  line instead, carried messages to a peer at that line rather than building
  them there, and certified no payer answer at it. Now a failed qualification
  is retried, 15 s after the first failure and doubling to every 5 minutes,
  with jitter, until one passes, and the lane serves from then on. A lane boot
  waits for retries inside the 600 s startup budget instead of failing boot on
  its first miss. Each attempt is bounded at 120 s. The log carries a lane's
  state changes, not each attempt: `validator_qualification` gains `attempts`
  and `next_retry_s`.
- **Additive (checks):** `/internal/checks` reports each default lane as
  `validator-lane-<line>`. It reads the lane's state, dials nothing and starts
  no attempt; a `GET` reads it afresh. A lane not yet qualified fails with the new code
  `lane-unqualified`, with a hint naming whether it is on its first attempt or
  retrying, the attempt count and the last failure's kind.
- **Additive (metrics):** the `ValidatorLane` gauge, 1 when a lane is
  qualified and 0 when not, by `line` and `lane` (`routing` or
  `certification`, the latter at every level but `none`), every minute; and
  the `ValidatorLaneAttempt` count of each attempt once the gateway serves, by
  `line`, `lane` and `outcome` (`ready` or `failed`).
- **Behaviour change (refusal at `strict`):** for a payer's answer whose
  routed OR claimed line is a lane still qualifying (configured, not yet
  qualified), the answer's check is unavailable, even if another line reads
  it valid, the routed line included: an answer that claims a line nothing
  has judged yet is not certified by passing at another. Before, another line's valid decided
  it, so the check was more permissive exactly while its lane was down. At
  `observe` and `structural` this is recorded as `unavailable`. At `strict`,
  the participant's opt-in level, the exchange is refused with a 500
  (`validator unavailable`) where it used to pass on another line. This is a
  conformance decision at that level, not a network rule. It lasts only
  while the lane qualifies, which the retry above keeps to minutes after a
  boot, and the two ship together. A decisive line with no lane configured at
  all is decided as before. A line still qualifying that the answer is
  neither routed at nor claims is now listed as `unavailable` among the
  answer's lines rather than left out; it decides nothing.

## A PAS 2.0.1 amendment the gateway builds is one Claim (v1.0.0)

- **Behaviour change (wire):** a payer at PAS 2.0.1 now receives an amendment the gateway
  builds itself at PAS 2.0.1 (an update or resume of a `/scenario/*` flow) as one Claim. The
  update Claim names the submission it amends by `Claim.related[0].claim.identifier`, and the
  request Bundle carries no prior Claim, as PAS 2.0.1's request Bundle allows one Claim.
  Before, the Bundle carried the prior Claim beside the update. The gateway builds it with the
  PAS builders of `github.com/SmartHealthNetwork/shn-sdk` v1.0.0, which it now requires, up
  from v0.62.0.
- An amendment it builds at PAS 2.1.0 or 2.2.1 still carries the prior Claim beside the
  update, as before, whatever the payer's line: also for a PAS 2.0.1 payer, when it is carried
  at the gateway's own line because the two share none, or translated down because the
  participant opted into line translation. An amendment a participant's own system sends is
  carried as sent.

## The DTR populator is a gateway option (v1.0.0)

- **Breaking (Go API):** `engine.Config` no longer has the `Populator` field.
  The DTR populator is the Prior Authorization workstream's own, so it is set
  with that workstream's option, `engine.WithPopulator(p)`, which `engine.New`
  now takes: `func New(cfg Config, opts ...Option) (*Gateway, error)`.
  `engine.Option` is new. A workstream's options are declared with that
  workstream, and `New` applies them, in order, after every workstream's state
  is built and before anything serves.
- **Migrating:** `engine.New(engine.Config{..., Populator: p})` becomes
  `engine.New(engine.Config{...}, engine.WithPopulator(p))`. A call that set no
  populator compiles unchanged and populates as before, through the managed
  populator over the participant's system of record. `WithPopulator(nil)`
  keeps that default, as a nil `Config.Populator` did. A value of type
  `func(engine.Config) (*engine.Gateway, error)` no longer holds `engine.New`.
- Nothing the gateway relays, refuses or stores changes. The managed populator
  still reads the system of record as `New` decorates it, and the native
  populator (`PROVIDER_DTR_NATIVE`, or an operated-populate origination
  profile) is set the same way from config.

## The PA scenario personas have their own package (v1.0.0)

- **Additive (Go API):** package `pa/personas`
  (`github.com/SmartHealthNetwork/shn-gateway/pa/personas`) holds the Prior
  Authorization workstream's synthetic scenario personas: the lanes
  (`LaneConformance`, `LaneProviderData`, `LaneDemo`), `ScenarioPersona` and
  `ScenarioRoster()`, `CanaryTwins`, the demo lane's orders (`DemoOrderTuple`,
  `DemoOrderSet`, `DemoOrderCodes()`, the `DemoDisplay*` and `DemoDx*`
  constants) and the bridging-demo payer identities (`BridgeDemoPayerID`,
  `BridgeRefusePayerID`). It also holds the scenario table the gateway's
  `/scenario/*` routes resolve their members from: `ScenarioMembers(scenario)`
  and `Scenarios()`. It imports no engine package, so
  a driver, a seed or a discovery descriptor names the same members and orders
  without importing the engine. Every member, order and identity is unchanged.
- **Deprecated (Go API):** the `engine` names (`engine.ScenarioRoster`,
  `engine.CanaryTwins`, `engine.DemoOrderCodes` and the rest) stay until a
  later minor release removes them. Each type is the `personas` type, each
  constant and identity the `personas` value, and `engine.CanaryTwins` is the
  same map.
- Nothing the gateway relays, refuses or records changes, and each
  `/scenario/*` route resolves the same member.

## The relay edits are declared by the workstreams (v1.0.0)

- **Additive (Go API):** package `engine/relay` declares the registered edit
  row (`relay.Edit`, with `relay.EditKind` and its five kinds) and three pure
  functions over a set of rows: `relay.ValidateEdits(rows)` refuses an id
  outside the closed set (`relay.EditIDs`) or an id two edits declare, and
  `relay.EditName(rows, id)` and `relay.EditReceivedBy(rows, id)` name an
  edit and the party whose received bytes it changes. They hold no state.
- **Additive (Go API):** package `pa/paedits`
  (`github.com/SmartHealthNetwork/shn-gateway/pa/paedits`) holds the Prior
  Authorization workstream's edits E-01 … E-09 (`paedits.Rows()`, a new slice
  each call). It imports no engine package, so a reader of recorded exchanges
  names an edit without importing the engine.
- The gateway gathers each compiled-in workstream's edits into its registry
  once, refusing an edit on a leg its own workstream's catalog does not
  declare. The registry's content is unchanged: every id, name, transmit, path,
  kind, precondition, authority and disclosure.
- **Deprecated (Go API):** `engine.RelayEditName` and
  `engine.RelayEditReceivedBy` read the same registry through `relay` and stay
  until a later minor release removes them.
- Nothing the gateway relays, refuses, edits or records changes.

## A validator that stops without a verdict is unavailable (v0.63.0)

- **Behavior change in v0.63.0 (conformance):** a FHIR validator that stops without a verdict
  (`HAPI-0389: … failed to validate, but no errors.`) is read as unavailable, as one that
  was given no resource to read (`HAPI-0992`) already is. It is never read as a structural
  defect.
  - **Where it happens:** on PAS 2.1 and 2.2 request Bundles that declare
    `profile-pas-request-bundle`, matching the Claim entry against the two profiles its slice
    allows can end the validation there, with no other entry checked. A PAS request Bundle
    that declares no profile is checked whole, as before.
  - **Each level** now does what it does for a check that cannot run:
    - `none` does not run the check;
    - `observe` and `structural` carry the message and record an `unavailable` finding;
    - `strict` refuses `500` as unavailable.
  - **Before v0.63.0,** such a Bundle read as structural, valid or not:
    - `structural` and `strict` refused it `422`;
    - `observe` recorded it as a structural defect.
  - **Both directions:** a valid Bundle of that shape is no longer refused at `structural`.
    A broken one is no longer refused there either, because the validator did not check it.
- **Behavior change in v0.63.0 (a bridged check):** module 2 decides a translated message's
  check at every level, and refuses a check that cannot run. So a translated PAS 2.1 or 2.2
  request Bundle that declares the profile and stops the validator is now refused `500
  validator unavailable`, where before v0.63.0 it was refused `422 egress validation failed`
  with the validator's issues.
- **Behavior change in v0.63.0 (certification evidence):** the same answer on a certification
  lane, or one that read no payload, is recorded `unavailable` ("certification validator did
  not judge the payload"), not `invalid`.

## A Coverage's subscriber, policyholder or payor is never taken for the member (v0.63.0)

- **Breaking (behaviour), a fix:** a gateway that derives a patient identifier for a member
  its system of record does not hold reads the member's Patient the request carries. A
  Patient that a Coverage in the request names as its `subscriber`, `policyHolder` or `payor`
  (a parent who holds or pays for a dependent's coverage), other than the Coverage's own
  `beneficiary`, is another person and is never read as the member, however the slot names
  it and wherever the request carries it:
  - by `#id`, beside the Coverage among the same resource's contained resources or in the
    Coverage's own (a `contained` that is a single object is read as the one resource a
    lenient reader reads it as);
  - by a Patient reference to its id (an id-less Patient in a Bundle entry has the id its
    RESTful `fullUrl` names) or by a Bundle entry's `fullUrl`;
  - by a logical reference to an identifier it carries (one with no system names the value in
    any system);
  - with the slot holding a Reference or a list of them, and with a slot, a reference or the
    Coverage's `resourceType` spelled in another case, as a reader that ignores case reads
    it.

  A Coverage whose `beneficiary.reference` names the Patient makes no party of it: a
  subscriber covered by the Coverage is its member. The tie holds only where every reader
  reads the request alike: a `beneficiary` that is not one Reference ties nothing, and no
  beneficiary ties a Patient in a request whose FHIR resources spell a name a reference is
  resolved by (`resourceType`, `id`, `fullUrl`, `resource`, `entry`, `parameter`,
  `contained`, `beneficiary`, `reference`) in another case, or nest contained resources.
  Members outside any resource, such as a vendor's own in a CDS Hooks request's `extension`,
  are no FHIR names and are not read. A Patient with a server of its own (an entry's RESTful
  `fullUrl`) is named as a Bundle resolves the reference: an absolute reference names only
  the entry whose `fullUrl` it is, and a relative one resolves against the RESTful base of
  the Coverage's entry; an entry whose `fullUrl` names another id than its Patient's is
  named by none. A Patient under a `urn:uuid` is named by that `fullUrl`, or by its type and
  id only through a relative reference that no RESTful base resolves, and one with no URL of
  its own (carried outside an entry, such as a CRD prefetch Patient, or in an entry without
  a `fullUrl`) is named by its type and id. A reference by type and id names no Patient when
  the request carries different Patients under that id, contained or not, since some readers
  resolve a reference by type and id to a contained resource too. A contained Patient is
  named only by its `#id`, a `#id` names a resource only among those contained with the
  Coverage (its own, or its container's when it is contained itself), and an id two of those
  resources share names neither. Only a Bundle's entries have a `fullUrl` a reference
  resolves by, and a Coverage's references resolve among its own Bundle's entries: an object
  elsewhere holding `fullUrl` and `resource` is no entry, and an entry of another Bundle is
  named only by the RESTful URL it is, while no different Patient is carried under its id,
  though a slot that may name a Patient, or names an identifier it carries, still may be it.
  A Coverage carried in no Bundle names a Patient by its type and id. Where the request
  carries a Coverage, a Patient in an entry whose `fullUrl` (versions, the case of its
  scheme and host, and a default port aside) an entry holding a different resource has, in
  its Bundle or another, is never read as the member. Patients are told apart by the facts a
  patient identifier is derived from (birth date and family name), each as the Patient
  carries it or not: versions of one person's record, or copies of one entry, are one, and
  Patients carrying different facts are told apart, whichever they lack. A reference nested
  within the beneficiary, such as an extension's or an identifier's assigner, ties nothing,
  and neither does a beneficiary spelled in another case. A Patient's id equal to the member
  id is no such tie, since the member may have been read from an identifier, and a contained
  resource's id is local to its container, never a member id. When the involved list looks
  up another patient a request names by a Patient's id, that Patient is the record of the
  very person looked up and is read as theirs.

  Where a Coverage's party slot may name a Patient (a reference, other than the Coverage's
  own beneficiary reference itself, that names no resource the request carries as another
  type, or an identifier in no system or the member system), a Patient bearing the member's
  id or number is read as the member only when that Coverage's `beneficiary` names it: any
  other is one the gateway cannot decide is the member, wherever the request carries it, and
  is never read as the member. Another Coverage naming it as its beneficiary does not decide
  it. A payor naming an Organization does not make it so.

  Before, such a parent carrying the member's family-level member number could be read as
  the member, so the dependent's exchange was authorized, recorded and filed under the
  identifier the parent's own requests derive.
- **New refusal:** a request that carries no Patient for the member with a birth date and
  name, and carries such a party under the member's own member number, is refused at every
  level, by each gateway, before anything is sent:
  `400 cannot identify the patient: the request carries no Patient for its member with a
  birth date and name, and its member number is shared with another person it carries (a
  coverage's subscriber, policyholder or payor)`, recorded as `authority`. The number is shared,
  so the member id alone would identify no one patient.
- A request carrying the member's own Patient is bound from it, on both gateways. A request
  naming no party is bound as before, from the member id alone when it carries no Patient;
  a member the system of record holds is bound through it, as before. The involved list names
  a party under its own identity, from its own record, and leaves out a member it cannot
  identify (`unknown-member`).

## A carried PAS answer is validated at the provider ingress (v0.63.0)

- **Behaviour change:** a payer's answer to a PAS `$submit` (a submission or an amendment) or
  `$inquire` that a provider gateway carries for its own participant's system through its Da
  Vinci ingress is `$validate`d at the gateway's conformance level, against the candidate
  IG lines its answers to the legs it originates are certified against (the routed line
  first, valid on any line is valid). Not at all at `none`; recorded at `observe`; at
  `structural` refused for a structural issue and recorded for a deeper one; refused at
  `strict`, where a check that cannot run is refused `500`. A refused answer is answered
  `502 {"error":"ingress validation failed"}`, as the provider ingress refuses its other
  carried answers, and recorded as a `fhir-ingress` finding from the peer, refused by the
  provider gateway under the `conformance` rule. Before, such an answer was read only by
  the content rules (its IG line's answer graph and its patient linkage), so one that
  conformed to no line was carried at every level with no finding.
- Unlike the answers to legs the gateway originates on the `provider-data` or `demo` lane,
  no reference payer's carried answer is exempt: a participant that sets a level has every
  answer it receives judged.
- It is payload conformance, the participant's own opt-in: a gateway at `none` carries the
  answer exactly as before.
- **Behaviour change (Go API, `scenariodriver`, Evolving):** `InjectShnCorrelation`,
  `BuildAmendedRePOST` and `BuildFederatedAmendedRePOST` set the PAS Claim's one identifier
  to its `urn:shn:correlation` instead of adding it beside the Claim's own identifier, and an
  amendment is the update Claim alone: it declares `profile-claim-update`, its
  `related[0].claim` names the submission by that correlation identifier, with no
  `reference`, and the Bundle carries no prior Claim. PAS 2.0.1 allows a Claim one identifier
  and a request Bundle one Claim, and the goldens these build from are PAS 2.0.1; before, the
  Bundles they built were not conformant at 2.0.1.
- **Behaviour change (Go API, `scenariodriver`, Evolving):** the `Provenance` that
  `BuildAmendedRePOST` and `BuildFederatedAmendedRePOST` add carries `recorded` (1..1 in base
  R4), the Bundle's own `timestamp`. A golden with no `timestamp` is refused. Before, the
  Provenance had no `recorded`, so it was not valid R4.

## A carried Patient's demographics are read by exact member names (v0.63.0)

- **Behaviour change:** a gateway that derives a patient identifier for a member its system of
  record does not hold (from the member id and the birth date and family name of the
  member's Patient the request carries) reads that Patient by its exact member names, as
  every reader of the request does. A Patient naming its `birthDate`, `name` or `family`
  only in another case has no demographics, and neither does a request whose FHIR resources
  repeat a member name, exactly or in another case (a vendor's own members outside any
  resource, such as in a CDS Hooks request's `extension`, are no FHIR names and are not
  read). A Coverage's contained resources named only in another case are no resources, so a
  parent its `subscriber` or `policyHolder` names there is never read as the member; nor is
  a parent in a Coverage that spells, in another case, a name the party rule reads
  (`resourceType`, `contained`, `subscriber`, `policyHolder`, `reference`, `id`,
  `identifier`), which that rule then names no party in though a reader that ignores case
  would: no Patient is read from such a Coverage's contained resources. Before, these names
  were read whatever their case, and such a parent's birth date and name could be read as
  the member's.
- The member a request names is bound as before; only the demographics an identifier is
  derived from change, and only for such requests. A provider gateway opted in to
  enrichment (`ENRICH_NATIVE_REQUESTS`) reads whether a DTR request carries the member's
  Patient the same way, so for such a request it may add the member's Patient from its
  system of record.
- **Behaviour change (Go API):** `engine.PatientDemographics` reads through the gateway's
  strict reader: by exact member names, and no demographics in a Patient that repeats a
  member name or that is past that reader's limits (not well-formed UTF-8 or a lone
  surrogate escape, nesting past 64 levels, more than 1,000,000 tokens). A holder's own
  record read through it (the `fhirsor` connector) is read the same way.

## A participant's 2xx answer reaches the other participant with its status (v0.63.0)

- **Behaviour change:** a payer's system that answers a relayed request with a 2xx other
  than `200` (a `201 Created` FAIS eligibility answer, a `202 Accepted`, a `204 No Content`)
  is answered to the provider's system with that status, on every Da Vinci ingress route
  (CRD, DTR `$questionnaire-package`, PAS `Claim/$submit` and `Claim/$inquire`,
  `CoverageEligibilityRequest/$submit`), at every level. Before v0.63.0 every relayed
  success was written `200`. The bytes are unchanged, as before. The federated query
  (`POST /Task`) follows the same rule; its answer is always built by the facility's
  gateway, so it is `200`.
- The payer gateway frames its system's own status in the answer frame, which has always
  carried a status, and, for a requester that decodes frames, records it on the leg
  (`ExchangeRecord.Status`). An answer the gateway built itself is `200`.
- **Additive in both directions:** a requester before v0.63.0 reads any 2xx frame as a
  success and writes `200`, as it always did; a payer gateway before v0.63.0 frames every
  success `200`, which a v0.63.0 requester writes as `200`. An unframed answer is `200`.
- **New refusal:** a frame stating `204` that carries a body is not read, at every level:
  the requester's gateway answers `502` and records `integrity`.
- A `204` answer has no body: wherever a level judges an answer's content, it judges an
  empty one exactly as it judged an empty `200`.
- **Additive (Go API):** `engine.LegResult.AnswerStatus`, the 2xx status a connector's
  relayed answer was given (`0` is `200`). `scenariodriver.Driver.SubmitPAS` reads the
  outcome of any 2xx answer, not only a `200`.

## Validator lanes are keyed by contract line (v0.63.0)

- **Additive (Go API):**
  - `engine.Config.ValidatorsByContractLine` holds the `$validate` lanes keyed by contract-version token (`"pa.pas@2.0"`). A value may be an `*engine.DiscoveredLane`, which serves once it has qualified.
  - `engine.ContractLineLanes` derives that map from per-line lanes.
  - `engine.CanonicalContractVersion` names the contract version the canonical validator (`FHIR_VALIDATE_URL`) resolves: `pa.pas@2.0`.
- **Deprecated (Go API):** `engine.Config.ValidatorsByLine`, `CanonicalFallbackLines` and `DefaultValidatorsByLine`. When a caller sets them and not `ValidatorsByContractLine`, `New` derives the contract-line lanes they name, with the same resolution as before, except that `pa.pdex`, which no leg uses, resolves no lane. They stay until v1.0.0.
- **The gateway's routing is unchanged:**
  - every contract it declares resolves the same lane at every line as before;
  - a single-line contract still borrows the canonical validator;
  - a multi-line contract still never does.
- `engine.ContractLineLanes` derives lanes for the contracts this gateway builds natively
  (`engine.NativeContractVersions`: CRD, DTR and PAS) and those its `declared` argument
  names, whatever the linked shn-sdk lists. `pa.pdex`, which no gateway declares, has no
  lane, as any contract the gateway does not build; no exchange validates on it.
- The per-line settings (`FHIR_VALIDATE_URL`, `FHIR_VALIDATE_URL_2_1`, `FHIR_VALIDATE_URL_2_2`) are unchanged.

## The gateway's contract sets come from its workstreams (v0.63.0)

- **Additive (Go API):** `engine.LegOperations` returns every compiled-in workstream's leg operations as `engine.LegOperation` rows, as `engine.PALegOperations` returns PA's as `engine.PALegOperation` rows (the same fields). A released gateway compiles in PA and Federated Query Services (below), so it returns the two workstreams' operations together.
- `engine.NativeContractVersions`, `DefaultContractVersions` and `ParseDeclaredContractVersions` read the compiled-in workstreams' contract lines, not the SDK's alone. A released gateway's sets are unchanged: the SDK's native and default sets without `pa.pdex@2.1`, in the SDK's order. The one visible difference is the error for a declared token the gateway cannot build: it lists the gateway's own native set, without `pa.pdex@2.1`, where the SDK's listed it.
- A test build with the `shn_toyworkstream` tag compiles in a second workstream, a test profile, to prove a second workstream is carried. A released gateway is never built with it.

## The federated query is the Federated Query Services workstream's leg (v0.63.0)

- **Narrowed (Go API):** `engine.PALegOperations` no longer returns `federated-query`. The network's leg taxonomy has a second workstream, Federated Query Services (`fqs`), and the federated query is its leg. `engine.FQSLegOperations` returns it, and `engine.LegOperations` still returns every leg, the federated query included. A caller that read the federated query from `PALegOperations` reads it from either of those.
- **Additive (Go API):** `engine.FQSLegOperations` returns the federated query's binding as an `engine.LegOperation` row, as `engine.PALegOperations` returns PA's.
- **The leg is unchanged on the wire:** its transaction type, its operations (`federated-query-submit`, `federated-query-response`), its frames, the roles that hold them, its minimum-necessary scope (`named-docs-only`) and its consent check. A Smart Gateway sends, answers and carries it as before, and the provider ingress's `POST /Task` route is unchanged.
- The discovery descriptor's `operations[]` is unchanged, in content and order.

## A provider's own system sends a coverage eligibility request (v0.63.0)

- **Addition in v0.63.0:** the provider gateway's Da Vinci ingress serves `POST
  /CoverageEligibilityRequest/$submit`, the base FHIR R4 operation (IHE FAIS ITI-124), under
  the same SMART Backend Services auth as the other ingress routes. The body is any of the
  operation's inputs: the `CoverageEligibilityRequest`; a `Bundle` carrying one request with the
  resources it references (IHE FAIS's CoverageEligibilityRequest Bundle); a `Bundle` that is a
  batch of requests, each alone or in such a Bundle; or a `Parameters` whose one `resource`
  parameter holds any of these. A `Bundle` that is neither form is refused `400`, as is one
  whose entries cannot be read one way only (an entry's `resource`, `fullUrl`, `resourceType`
  or `id` written in another case or with another JSON type, or an entry with no typed
  resource).
  - **Carried.** It goes to the payer on the `coverage-eligibility` leg exactly as sent, in the
    form it was sent, and the payer's answer is relayed exactly.
  - **Routing.** Each request is routed by its `insurer` (an identifier, or an Organization it
    carries), or failing that by the first payor of each Coverage it carries and names in
    `insurance`: every one must name a payer, all the same one. References resolve among the
    resources the request carries: a `#id` among the referring resource's contained resources,
    any other reference among the entries of a Bundle carrying the request. A relative
    `Organization/<id>` or `Coverage/<id>` that nothing carried answers is read from the
    participant's system of record, only to route, when that system names the request's patient
    by its member id; a failed read is that system's failure (`502`, `503` unavailable).
    Refused `422`: no payer identifier (`no payer to route the eligibility request
    by: …`, naming the coverage that names none when there is one, or the insurer, coverage or
    payor reference nothing resolved and what resolves it), coverages naming different
    payers (`the eligibility request names more than one payer: …`), a contained id it is
    routed by that more than one contained resource has, or a reference more than one Bundle
    entry answers (`ambiguous reference for routing: …`), and an unregistered payer (`no
    registered payer for identifier …`).
  - **The answer.** Relayed exactly; refused `502` at every level when it repeats a member
    name; refused `502` at `structural` and `strict` (recorded at `observe`) when it is not a
    `CoverageEligibilityResponse` naming its patient, or a `Bundle` of them; and `$validate`d
    at the provider's conformance level, as the answer to an eligibility request the gateway
    builds is (a validator the gateway cannot reach refuses `500` at `strict`).
  - **A batch.** One exchange to one payer: a batch whose requests name more than one payer is
    refused `422 the eligibility requests name more than one payer: …`. The exchange's patient
    is the first request's in document order; every other request's patient is named on the
    exchange's involved list.
  - **Recorded.** The exchange record's route is `eligibility`, a new value in `ExchangeRoutes`.
- **Payer side.** A payer gateway reads every input form as the requests it holds. Answering from
  its records, it answers one request (alone, in a FAIS Bundle, or in a `Parameters`) about that
  request's member, and a batch `501 this payer answers coverage eligibility from its records
  one request at a time, so it does not answer a batch of requests: this is the payer's answer,
  not a network refusal`. Forwarding to its
  own endpoint, it carries any form as received, binds each request's member, and reads a
  `Bundle` answer as its responses (its entries read by their exact member names; an entry
  carrying only its outcome is no response).
  A payer gateway before v0.63.0, or an shn-sdk Responder before shn-sdk v0.63.0, answers it
  `400 parse member failed`. From shn-sdk v0.63.0 a Responder reads every form, and refuses
  it, as a payer gateway answering from its records does.
- **Not advertised yet.** The ingress `CapabilityStatement` does not list the operation until
  the shn-sdk release that follows shn-gateway v0.62.0. The gateway serves it before then.
- **Go API (additive):** `engine.RouteEligibility`.

## An eligibility request is read one way only (v0.63.0)

- **Breaking (behaviour):** a payer gateway reads an inbound `CoverageEligibilityRequest` sent
  alone, or in a `Parameters`, by its exact member names, as it already read the `Bundle`
  forms. Before v0.63.0 it read such a request by a reading that ignores the case of member
  names and takes the last of a repeated one, and answered about the member that reading
  found, where a reader taking names exactly found another patient, or none.
  - A request that repeats a member name, exactly or in another case, anywhere in the body, is
    refused at every level: `400 eligibility request repeats the JSON member "<name>" in
    <where>: it can be read two ways, so it is not read`, recorded as `integrity`.
  - A request that names only in another case a member its patient is read through (its
    `resourceType`, a `Parameters`' `parameter`, the `name` of any of its parameters or the
    `resource` of its `resource` parameter, its `patient`, the patient's `reference`, or, for
    a `#id` patient reference, its `contained`) names no patient: refused at every level, `400
    eligibility request names "<member>" for "<name>": member names are case-sensitive, so the
    request names no patient to bind`, recorded as `authority`. A `Parameters`' other
    parameters are carried as sent, however they spell any member other than `name`.
  - A request's `contained` resources are read for its patient only through a `#id` reference:
    a payer gateway carries a request naming its patient otherwise whatever case its
    `contained` is named in, as before.
  - Before, these were answered about the member the folded reading found, or refused `400
    parse member failed`. A Bundle entry whose own members are named in another case is
    refused as before.
  - The provider gateway's ingress refuses the same requests, before anything is sent, with the
    same texts and rules, where it refused them `400 parse eligibility request failed: …` or
    `400 parse member failed`, or carried a request naming its patient only in another case.
  - None of these texts carries a value from the request. A request that reads one way only is
    read as before.
  - A body the strict reader refuses for its own limits (not well-formed UTF-8 or a lone
    surrogate escape, nesting past 64 levels, more tokens than its bound) is still read when it
    reads one way only, by its exact member names, as a body the strict reader reads: its
    patient reference names its member in every form (an absolute or versioned reference, as
    a relative one), and a `#id` one resolves through the contained resources so named. In
    such a body a repeated member name is refused as message integrity (`… repeats a member
    name: …`); a type, patient, reference or, for a `#id` reference, `contained` named only in
    another case is refused as `authority` (`400 eligibility request names its type or patient
    only in another case: member names are case-sensitive, so the request names no patient to
    bind`); and a `#id` reference no contained Patient answers is refused as below. Other
    members are read as before. The provider gateway's ingress routes only a body the strict
    reader reads, so it refuses such a body before anything is sent: with these texts where its
    patient cannot be read, and otherwise `400 parse eligibility request failed`.
  - In a body the strict reader refuses for not well-formed UTF-8 or a lone surrogate escape,
    the reader that reads it replaces each such byte or escape with U+FFFD, so member values
    that differ on the wire would bind as one. A member value read from such a byte or escape
    (the patient reference itself on the literal path, or the contained Patient's member
    identifier value on the contained path) names no patient one way only: each gateway refuses
    it at every level, before anything is read for the patient, as `authority` (`400 eligibility
    request names its patient by a value carrying a replaced character (not well-formed UTF-8 or
    a lone surrogate escape): readers read it two ways, so the request names no patient to
    bind`). A member value carrying U+FFFD as sent is read as before, wherever else such a body
    is not well-formed.
  - A `#id` patient reference that no contained Patient answers names no patient, including one
    whose `contained` is not a list of resources (an object, a string): each gateway refuses it
    `400 parse member failed` at every level, and never binds the reference's own text.

## A batch of coverage eligibility requests carries at most 17 (v0.63.0)

- **Part of the v0.63.0 addition** (the provider gateway's coverage eligibility ingress, and a
  payer gateway reading the operation's `Bundle` forms, are new in v0.63.0): an input of
  `CoverageEligibilityRequest/$submit` that submits more than 17 requests, in any form, is
  refused at every level, before anything is read from it:
  `413 the batch carries <n> coverage eligibility requests; a gateway reads at most 17 in one batch, so send them in batches of at most 17`, recorded as `limit`. The provider gateway refuses it at
  its ingress before routing it; a payer gateway refuses it on the leg before its system is
  called.
- **Why 17:** the exchange's patient and the 16 other patients the Hub records one leg under (its
  involved list). A larger batch could not be recorded under every patient it names. The gateway
  derives the bound from that size, so the two cannot differ.
- Send a larger set of requests as several batches. A request alone, or a FAIS Bundle carrying
  one, is unaffected.

## The pend ledger has its own package (v0.63.0)

- **Additive (Go API):** package `pa/pend`
  (`github.com/SmartHealthNetwork/shn-gateway/pa/pend`) holds the Prior
  Authorization workstream's payer pend ledger: the `PendLedger` interface a
  store implements, its records, keys, states, refusals and errors, and the
  state machine and matching rules (`PendBegin`, `PendRePend`, `PendDecide`,
  `ResolvePendMatch` and the rest), with `InProgressHeld`, which a store's own
  re-pend uses. It imports no engine package. Every name and every error text
  is unchanged.
- **Deprecated (Go API):** the `engine` names (`engine.PendLedger`,
  `engine.PendKeys` and the rest) stay until v1.0.0. Each type is an alias of
  the `pend` type, so a store whose methods name the engine's types still
  implements `pend.PendLedger`, and each constant, error and function is the
  `pend` one or forwards to it.
- `engine.LedgerOf` and `engine.FallbackDecision` stay in `engine` and are not
  deprecated: they read the engine's `Store`.
- Nothing the gateway relays, refuses or stores changes.

## The in-memory store keeps the pend ledger and continuations as Prior Authorization's own state (v0.63.0)

- **Breaking (Go API):** `*engine.MemStore` no longer has the pend ledger's or
  the continuation store's methods: `RecordPendedKeyed`, `LookupPended`,
  `RecordDecision`, `PendRecordOf`, `BeginClaimUpdateReason`,
  `PutContinuation`, `ReadContinuation` and `Durable`. It keeps the ledger and
  the continuation store as the Prior Authorization workstream's own state, so
  it no longer implements `engine.PendLedger` (`pend.PendLedger`) or
  `engine.ContinuationStore`. It still implements `engine.Store`, every method
  unchanged.
- **Migrating:** reach them through `engine.LedgerOf(store)` and
  `engine.ContinuationsOf(store)`. Both answer for a `*engine.MemStore` and for
  a type that embeds one, as they do for a store that implements the interfaces
  itself, such as the Postgres store. A type assertion of a `*engine.MemStore`
  to `engine.PendLedger` or `engine.ContinuationStore` is now false, and
  `var _ engine.PendLedger = (*engine.MemStore)(nil)` no longer compiles.
- **Breaking (Go API), for a type that embeds `*engine.MemStore` and declares
  some of those methods itself** (to time or fail one of them, say): it no
  longer implements the interface, so its own methods would be skipped for the
  embedded store's. `engine.New` refuses such a store as `Config.Store`,
  returning an error naming the type and the method, so the gateway does not
  start. `engine.LedgerOf` and `engine.ContinuationsOf` answer none for it
  rather than the embedded store's, and never panic. Implement the whole
  interface, forwarding the rest to what `LedgerOf` or `ContinuationsOf`
  answers for the embedded store.
- Nothing the gateway relays, refuses or stores changes. The ledger, its
  rules and retention, and the continuation store are the same code. `Reset`
  clears the auth numbers, the ledger and the continuations as before, each
  under its own lock rather than all under one.

## The PAS answer readers have their own package (v0.63.0)

- **Additive (Go API):** package `pa/pasanswer`
  (`github.com/SmartHealthNetwork/shn-gateway/pa/pasanswer`) holds the Prior
  Authorization workstream's readers of a native PAS answer:
  `NativePASFacts`, `InspectNativePASResponse`, `InspectNativePASResponseAt`,
  the `PASRefusal*` constants, `NativePASRefusalCauses`,
  `NativePASRefusalCause`, `NativePASRefusalCauseAt`,
  `NativePASGraphRefusalCause`, `NativePASUnresolvedReference`,
  `NativePASUnresolvedReferenceAt` and
  `CheckNativePASGraphWithoutClaimResponse`. It imports no engine package.
  Each reads exactly as before, by the one definition the gateway reads an
  answer by; the refusal texts and causes are unchanged.
- **Deprecated (Go API):** the `engine` names of these readers
  (`engine.InspectNativePASResponse` and the rest) forward to `pasanswer`
  and stay until v1.0.0. `engine.NativePASFacts` keeps its own type, field
  for field the same as `pasanswer.NativePASFacts`, and converts to it
  (`pasanswer.NativePASFacts(f)`); each `engine.PASRefusal*` constant is the
  `pasanswer` one, so code naming either compiles and reads the same.
- **Additive (Go API):** `pasanswer.InquiryAnswerReadsAt(body, line) (ok
  bool, detail string)` and `pasanswer.ConsistentInquiryAnswerSubjects(answer)
  bool` are the gateway's readers of a PAS `$inquire` answer: the rule it
  reads the answer by at an IG line, and its subject rule (`patient.answer`).
  The inquiry leg and these readers share one definition, so each reads
  exactly as before.
- **Deprecated (Go API):** `engine.PASInquiryAnswerReadsAt` and
  `engine.ConsistentPASInquiryAnswerSubjects` forward to them and stay until
  v1.0.0.
- Nothing the gateway relays or refuses changes.

## The exchange record vocabulary has its own package (v0.63.0)

- **Additive (Go API):** package `recording`
  (`github.com/SmartHealthNetwork/shn-gateway/recording`) holds the network's
  exchange record vocabulary: `ExchangeOther`, the directions, outcomes,
  refusing parties, refusal rules and backend error classes, and their closed
  lists (`ExchangeDirections`, `ExchangeOutcomes`, `RefusalParties`,
  `RefusalRules`, `BackendErrorClasses`, `AnswerErrorClasses`). It names no
  workstream and imports no engine package, so a reader of recorded exchanges
  can use the gateway's own words without importing the engine. Every value is
  unchanged.
- **Deprecated (Go API):** the `engine` names (`engine.RefusalRules`,
  `engine.ExchangeOther` and the rest) stay until the engine package split,
  before v1.0.0. Each constant is the `recording` one, and each list is the
  same slice.
- `engine.ExchangeKinds`, `engine.ExchangeRoutes` and
  `engine.ExchangeOperations` stay in `engine` and are not deprecated: the
  compiled-in workstreams declare them.
- Nothing the gateway records changes.

## The exchange kinds and routes come from the workstreams (v0.63.0)

- `engine.ExchangeKinds` and `engine.ExchangeRoutes` are derived from the
  workstreams compiled into the gateway: the legs of their catalogs, and their
  ingress routes with the inbound route. The values are unchanged; their order
  is not part of the API, so read them as sets.
- A gateway's ingress diagnostic events are named for its role
  (`provider.ingress.request`, `provider.ingress.response` on a provider, the
  only role with an ingress), as before.

## The relay ownership table is registered by the workstreams (v0.63.0)

- `relay.Check`, `relay.LegOwnership` and `relay.Legs` read the ownership
  table the gateway engine's workstreams register when the engine package
  loads, through the new `relay.RegisterOwnership`. A gateway's table is
  unchanged.
- **Behaviour change for a program that imports `engine/relay` without the
  engine.** No workstream is registered there, so the table is empty:
  `relay.Legs` is nil, `relay.LegOwnership` is empty, and `relay.Check`
  refuses every payload with an `*OwnershipError` that matches both
  `relay.ErrNoOwnershipRegistered` and `relay.ErrOwnershipRefused`. Link the
  engine (`import _ "github.com/SmartHealthNetwork/shn-gateway/engine"`) to
  read the gateway's table.
- `relay.RegisterOwnership` is called once, by the engine. A second call, or
  a call after the table was read, panics.

## A provider's own system sends a consented federated query (v0.63.0)

- **Addition in v0.63.0:** the provider gateway's Da Vinci ingress serves `POST /Task`, the Da
  Vinci CDex task-based data request a data consumer sends a data source
  (<https://hl7.org/fhir/us/davinci-cdex/task-based-approach.html>), under the same SMART Backend
  Services auth as the other ingress routes. The body is a `cdex-task-data-request` Task with one
  `data-query` input.
  - **Carried.** It goes to the facility on the `federated-query` leg exactly as sent, and the
    facility's answer (a facility's gateway answers with the request Task fulfilled with the
    records) is relayed exactly.
  - **Routing.** It is routed by its `owner`, a holder identifier
    (`http://smarthealth.network/ids/holder`), with no default. Refused `422`, saying what is
    missing: an owner naming no holder identifier, a value of another type among them (`no
    facility to route the federated query to: the Task's owner names no holder identifier …`), a
    holder the network does not register, and a holder that is not a facility.
  - **The patient.** `Task.for` is read as the facility reads it, so consent is checked for the
    patient the facility discloses for. Refused `400` (`federated query rejected: …`): a Task that
    is not a data request for one patient's named documents, or that a FHIR reader could read
    another way (a member repeated, or named only in another case, the owner's among them).
  - **Consent.** The Authorization Framework checks consent for that patient with the owner as
    custodian (`403 authorization denied` without it); the facility's gateway then applies its own
    backstop and binds the queried patient to the consented one, and its refusal is relayed
    exactly.
  - **What the network guarantees.** Consent is enforced where the disclosure is made: the
    facility's gateway checks it with its own backstop, binds the queried patient to the
    consented one, and builds the answer it serves from its system of record from that
    patient's records alone, at every level. The network does not guarantee that a facility's
    own system, answering through its gateway, discloses records about one patient only.
  - **The answer.** Relayed exactly; refused `502` at every level when it repeats a member name;
    refused `502` at `strict` (recorded at `observe` and `structural`, relayed at `none`) when it
    reads as about a patient other than the queried one (`RulePatientAnswer`), a best-effort
    check of the answer Task's own patient and of every resource it contains that judges no free
    text or encoded data; refused `502` at `structural`
    and `strict` (recorded at `observe`) when it is not a Task fulfilled with a records Bundle (a
    data-query output naming a Bundle it contains; the answer is not compared with the request); and `$validate`d at the provider's conformance level (a validator the gateway cannot
    reach, or has no lane for, refuses `500` at `strict`).
  - **Recorded.** The exchange record's route is `federated-query`, a new value in
    `ExchangeRoutes`.
- **Not advertised yet.** The ingress `CapabilityStatement` does not list the interaction until a
  later shn-sdk release. The gateway serves it before then.
- **Go API (additive):** `engine.RouteFederatedQuery`; `scenariodriver.Driver.SendFederatedQuery`.

## A released gateway refuses the validator test double (v0.63.0)

- **Breaking (configuration):** a released gateway (the published image, a
  `go install` of `cmd/gateway`, or any untagged `go build`) refuses to boot
  when `SHN_FAKE_VALIDATOR` is set to any value, at every
  `CONFORMANCE_ENFORCEMENT` level and whatever validator is configured beside
  it: `gateway: SHN_FAKE_VALIDATOR is set, but a released gateway has no
  validator test double: refusing to boot rather than appear to validate what
  it never checked (FR-36)`, followed by the supported path. Before v0.63.0,
  `SHN_FAKE_VALIDATOR=1` replaced every validator with a stand-in that checked
  a few PAS and DTR rules and accepted everything else.
- **What to do instead:** unset it, run the IG-loaded `$validate` beside the
  gateway and point `FHIR_VALIDATE_URL` at it. `deploy/bundle/compose.yml`
  ships that pairing, and `deploy/eval` runs a first end-to-end test with a
  real validator. Or, if your gateway is to check no payload, set
  `CONFORMANCE_ENFORCEMENT=none`, which from v0.63.0 needs no validator (the
  next section). Every other level still needs one
  ([CONFIGURATION.md](docs/CONFIGURATION.md#validation-required-to-boot--fr-36-and-conformance-enforcement)).
- The stand-in remains only in SHN's own test builds: a Go test binary, or a
  build tagged `shn_testdouble`, which logs a warning at boot whenever it runs.
- Nothing the gateway relays or refuses changes.

## A gateway at `none` starts without a validator (v0.63.0)

- **Change (configuration):** a gateway at `CONFORMANCE_ENFORCEMENT=none` starts
  with no validator at all: no `FHIR_VALIDATE_URL`, no `FHIR_VALIDATE_URL_<line>`
  for a line it declares, no default validator lane. It logs `gateway: no FHIR
  validator: …` at boot. Before v0.63.0 it refused to boot, as every level still does
  that checks a payload (`observe`, the default, `structural` and `strict`).
- **The boot refusals name it:** with no validator, or a declared line with no
  lane, the refusal at those levels now ends `or set CONFORMANCE_ENFORCEMENT=none to
  check no payload (this gateway then needs no validator)`, and so does the
  `SHN_FAKE_VALIDATOR` refusal (previous section), which still holds at `none`.
- **What it does without one:** it checks nothing, as at `none` with a validator. It
  builds and answers at every line it declares, honors a request that states one, and
  resumes a pended prior authorization at its pinned line. It never translates between
  IG lines: a peer that shares no declared line is carried as sent at its own line, or
  refused as `routing` under `REQUIRE_SHARED_LINE=true`
  ([CONFIGURATION.md](docs/CONFIGURATION.md#running-at-none-without-a-validator)).
- **With a validator, at `none`:** routing is unchanged, except that a declared Compose
  default lane is qualified in the background instead of before traffic, and a line
  the gateway declares is honored and resumed at with or without its lane.
- Nothing changes at any other level.

## A payer's Patient Access API is removed (v0.63.0)

- **Breaking (behavior):** a payer gateway no longer serves the CMS-0057 Patient Access API.
  `GET /metadata`, `GET /ExplanationOfBenefit` and `GET /ExplanationOfBenefit/{id}` answer
  `404` on a payer, as any route the gateway does not serve. Nothing else a payer serves
  changes, and `GET /health` remains every role's liveness.
- **Breaking (configuration):** the gateway no longer reads `AUDIT_URL` or `PHG_URL`, nor
  the `audit` and `phg` endpoints of network discovery; their only use was the Patient
  Access read's audit record and the provider scenario's read of the patient view below.
  `PATIENT_ACCESS_API` (v0.62.0, below) is gone with the routes it switched. A value still
  set for any of the three is read by nothing: the gateway, of any role, boots as before and
  logs one boot warning per setting, `gateway: WARNING: <setting> is set but no longer read:
  shn-gateway v0.63.0 removed …`, naming what the setting served (the Patient Access API,
  its audit record, or the provider gateway's read of the PHG's denial view).
- **Breaking (provider scenario answer):** the UC-08 denial scenario's answer no longer
  carries `patientDenialReason`, `patientDenialReasonDisplay`, `patientDenialReasonSystem`
  or `patientAppeal`, which the provider gateway read from the PHG's denial view. The
  denial itself (`denied`, `rationale`) is answered as before.
- A payer gateway no longer builds or stores a decision ExplanationOfBenefit either (see "A
  payer gateway builds no decision EOB" below).
- The boot refusal for a declared `pa.pdex@2.1` now says a gateway serves no Patient Access
  API and builds no PDex resource, rather than naming the Patient Access API's
  ExplanationOfBenefit.
- **Go API (breaking):** removed `engine.Config.AuditURL`, `engine.Config.PHGURL`,
  `engine.Config.PatientAccessOff`, `engine.ReplayScopePatientAccess`, `scenariodriver.Driver.GetAuthorizations` and
  `scenariodriver.AuthorizationView`. The one-time-use record no longer has a
  `patient-access` scope, so a replay store need not admit it.

## A certification lane that answers slowly keeps its qualification (v0.63.0)

- **Change (behaviour):** a qualified certification lane that does not answer a
  certification within its 2 s, while the collection is still waiting, no longer loses its
  qualification. That certification is still recorded `expired`. The lane is asked for its
  `GET /metadata` once, within 4 s, on a connection of its own, at most once every 30 s, and
  is re-qualified only when that goes unanswered; an answer of any status keeps it
  qualified. Before v0.63.0 every such timeout re-qualified the lane, and the line's
  certifications read `… re-qualifying`, dialing nothing, until a corpus run passed. A lane
  that fails at the connection (refused, reset or closed, or unreachable) re-qualifies as
  before.
- **Addition (log):** `certification_lane_timeout_check`, one line per check, with `version`,
  `line`, `host`, `answered`, `at` and `duration_ms`. A check cut short by shutdown logs
  nothing.

## Translating between IG lines is the participant's opt-in (v0.63.0)

- **Addition (configuration):** `TRANSLATE_IG_LINES` (`true` or `false`; unset means
  `false`, any other value refuses boot), and `engine.Config.TranslateIGLines`. When it is on
  the boot log says `TRANSLATE_IG_LINES=true`.
- **Change (behaviour):** unset, a gateway translates nothing between IG lines. It never
  walks a transform chain (arm 3) and never renames a questionnaire package answer (E-08). A
  pair that shares no line is built natively at a line the peer declares where the gateway
  can (arm 2, unchanged), and otherwise carried as sent and recorded. Before v0.63.0 every
  gateway translated. A deployment that relies on translation sets `TRANSLATE_IG_LINES=true`.
- **Change (behaviour):** with it on, module 2 never plans a chain that takes a gated step
  upward (pa.pas 2.0 to 2.1, whose step refuses every Claim). That pair is carried as sent and
  recorded, or refused as `routing` under `REQUIRE_SHARED_LINE=true`, naming the gated step.
  Before v0.63.0 it was refused `422` at apply time (`semantic-change refusal`). A gated step
  taken downward still plans.
- **Change (behaviour):** with it on, module 2 plans no chain to an explicitly configured lane
  (`FHIR_VALIDATE_URL_<line>`, or `FHIR_VALIDATE_URL` at its own line) that has failed at the
  connection. The leg is carried as sent
  and recorded, or refused as `routing` under `REQUIRE_SHARED_LINE=true`, naming the lane,
  until the lane answers its `GET /metadata` again: every 30 s for an hour, then every 5
  minutes. A lane that only failed to answer in time is asked once, and stays in use if it
  answers. The exchange that finds a lane down after its chain was planned is still refused
  `500`. Before v0.63.0 every such exchange was. The log lines
  `validator_lane_unreachable` and `validator_lane_reachable` are new. Governed checks and
  arm 2 call the lane exactly as before.
- **Change (origination API):** `/scenario/uc03`'s bridge exhibit branch `bridge-refuse` is
  now `line-carry`. Its persona key is `uc03-line-carry` (in `engine.ScenarioRoster` and the
  accounts descriptor); its member and payer are unchanged. Both bridge branches answer with
  `pasRoute`, the PAS leg's route (`engine.RouteInfo`). `bridge-refuse` answers `400`, as
  any unknown branch does.

## A request the gateway carries to the payer's PAS line keeps its builder (v0.63.0)

- **Change (record):** a PAS submission or update the gateway builds and carries to a
  payer's PAS line through the registered transform chain is sealed as the builder's
  message then registered edit E-09 (`registered-transform`). It is recorded as
  `ownership: edited`, with its `builder` and `relayEdits` `["E-09"]`; before v0.63.0
  it was recorded as `authored`, with no edit. The bytes sent are unchanged.
- **Change (behaviour):** before such a request is sealed, the gateway runs the compat
  manifest's own steps again on the request as built. They must make the same bytes
  twice, and only steps the manifest registers may be named. A request that fails
  that check is refused `500`, recorded as a `fidelity` refusal, at every level, and
  nothing is sent. The check at the payer's line still follows, at every level.
- **Go API (additive):**
  - `relay.EditRegisteredTransform` (`E-09`).
  - `relay.Transformed(src, id, out, rederive)` seals a transform's output as `src`,
    an authored payload, then the edit, after running `rederive` twice. Its errors
    are `relay.ErrVerifyMismatch`, `relay.ErrInvalidEdit` and `relay.ErrUnknownEdit`,
    and the scan errors (`relay.ErrInvalidJSON`, a duplicate member name) for
    malformed output.
  - `relay.Payload.Builder` also names the builder of a payload `Transformed` made.
  - `relay.ApplyChanges` refuses E-09 (`relay.ErrInvalidEdit`).
  - The ownership check refuses a transformed payload that names no builder, or one
    that names a builder the transmit does not list, and an edited payload that
    names a builder without a transform.
  - `engine.ExchangeRecord.Builder` and `diagnostics.AccessLine.Builder` name the
    builder of a transformed request too.

## A module ingress client's request is the gateway's own (v0.63.0)

- **Addition (configuration):** an `INGRESS_CLIENTS_FILE` entry may carry
  `"module": "on-behalf"`, registering that client as a module ingress client: a
  module that builds Da Vinci requests on the participant's behalf and sends them
  to the provider ingress. An unknown module, or a `builders` key on any entry,
  refuses to boot. Unmarked clients are the participant's own system, as before.
- **Change (behaviour):** a module client's request names its registered builder in
  the `SHN-Builder` header. It is sealed as the gateway's own message by that
  builder, sent as built, and recorded so. The gateway refuses (`422`, recorded as a
  `fidelity` refusal, at every level, before any leg is sent):
  - a native client that sends `SHN-Builder`;
  - a module client that names no builder, or repeats the header;
  - a builder that is not the module's or does not build the leg's request;
  - a module request the gateway would have to edit.

  A native client's request is carried as before.
- **Addition (record):** `engine.ExchangeRecord.Ownership` (`relayed`, `edited`,
  `authored`; the closed list `engine.ExchangeOwnerships`) and `Builder`: whose
  message the request the gateway sent on the leg was. They are on the access line as
  `ownership` and `builder` (omitted when empty). They are Evolving
  until the network's Audit Plane carries the same content-free record in the
  v1.0.0 signable-content change.
- **Go API (additive):** `engine.BuilderHeader`, `engine.ModuleOnBehalf`,
  `engine.ModuleIDs`, `engine.ModuleBuilders`,
  `engine.IngressClientRegistration.Module`, `engine.ExchangeRecord.Ownership` and
  `Builder`, `engine.ExchangeOwnerships`, `engine.Content.OnBehalf`,
  `diagnostics.AccessLine.Ownership` and `Builder`.

## Each body the gateway transmits is recorded on its own (v0.63.0)

- **Addition (record):** `engine.ExchangeRecord.AnswerOwnership` and `AnswerBuilder`
  (the closed lists `engine.ExchangeOwnerships` and the registered builders): whose
  message the answer the gateway wrote on the call was, as `Ownership` and `Builder`
  say of the request. Every refusal the gateway writes is `authored` by
  `gateway-refusal`, one written before any leg was opened included.
- **Addition (record):** `engine.ExchangeRecord.RequestEdits` and `AnswerEdits`: the
  ids in `Edits`, split by the body each edit was made to. `Edits` is unchanged.
- **Addition (access line):** `answerOwnership`, `answerBuilder`, `requestEdits` and
  `answerEdits` (omitted when empty).
- All of these are Evolving until the network's Audit Plane carries the same
  content-free record, one for each body, in the v1.0.0 signable-content change.
- **Go API (additive):** `engine.ExchangeRecord.AnswerOwnership`, `AnswerBuilder`,
  `RequestEdits` and `AnswerEdits`; `diagnostics.AccessLine.RequestEdits`,
  `AnswerOwnership`, `AnswerBuilder` and `AnswerEdits`.

## A pended request's follow-up is carried when its pinned line has no reach (v0.63.0)

- **Change (behaviour):** an amendment or inquiry the gateway builds itself
  about a pended prior authorization, on its participant's behalf, whose pinned
  line nothing reaches any more (its lane removed,
  the line no longer declared, or, after a restart, a default lane not yet
  qualified again) is built at a line the gateway declares (one the payer also
  declares, else the gateway's highest) and carried as sent to the pend's payer,
  about the same pend, at every conformance level. An amendment's attached
  QuestionnaireResponse is built at the DTR line paired with that line. Before
  v0.63.0 it was refused `422 … no bridge to the pinned line … remains
  available`. An amendment's pend is held in memory and does not outlive a
  restart, so the restart cases reach the inquiry about a continuation.
- **Not affected:** your system's own amendment (`POST /Claim/$submit`) and
  inquiry (`POST /Claim/$inquire`) are carried exactly as sent, as before; they
  carry no pin and are never rebuilt at another line.
- **Recorded:** the observer event `contract.line-carried`, whose detail names
  the pinned line, and the route's `pinned` on `leg.originated`.
- **The opt-in:** `REQUIRE_SHARED_LINE=true` refuses it as before, as `routing`.
  A pend or payer that cannot be resolved is refused as before, at every level.
- **Go API (additive):** `engine.RouteInfo.Pinned`.

## A PAS submission under another patient's correlation id is carried (v0.63.0)

- **Breaking (behavior):** a payer gateway's PAS submit leg no longer refuses a
  submission whose correlation id another patient's authorization already uses. It is
  carried to the payer and its answer relayed, at every conformance level, like any other
  submission. The `409 correlation id already names another patient's authorization` and
  the `502 holder read failed` the leg answered, before forwarding, when its store could
  not say whether the id was taken, are no longer answered.
- **Why:** nothing is shared between two patients' authorizations under one correlation
  id. The ledger keys each authorization by the payer's own binding of the member the
  request names as well as the correlation id, an amendment binds only its own patient's
  pend, and an inquiry matches on the identifiers the payer issued and records nothing for
  another patient (`pend.other-subject`). The refusal named no network primitive: the
  requester's own id, sealed afresh and carrying its own authority, is routed by the Hub
  on purpose.
- **Store outage:** the submit leg reads nothing from the store before forwarding. A store
  that cannot be written when the answer comes back is reported as `pa.local-write-failed`,
  and the payer's answer is still relayed.
- **Go API:** the gateway no longer calls `engine.EOBOwnerLookup`,
  `engine.PendCorrelationLookup` or `engine.DecisionEOBID`, and v0.63.0 removes them with
  the built-in stores' implementations (see "The gateway store's EOB API is removed"
  below).
- The v0.60.0 and v0.52.0 entries below that describe the refusal stay as the history of
  those releases.

## A payer gateway builds no decision EOB (v0.63.0)

- **Breaking (behavior):** a payer gateway no longer builds, validates or stores a decision
  ExplanationOfBenefit when it records the payer's decision, on the PAS submit leg or from an
  inquiry's answer. The decision itself is recorded on the pend ledger as before (decided,
  with the payer's outcome and date), and the payer's answer is relayed exactly as before.
  The store's ExplanationOfBenefit table is no longer written or read. Nothing removes a row
  an earlier release wrote: those rows stay until a later release drops the table on first
  boot (see "The gateway store's EOB API is removed" below).
- **Breaking (observer events):** `pa.decision-eob-not-written`, `pend.inquiry-eob-withheld`
  and `pend.eob-removed` are no longer emitted. `pend.decision-not-recorded` is no longer
  raised with the detail `eob id belongs to another patient`: a decision under a correlation
  id another patient's decision already used is recorded on its own patient's row (see "A PAS
  submission under another patient's correlation id is carried" above). The details of
  `pa.local-write-skipped` and of `pend.decision-not-recorded` for a denial that states
  `preAuthRef` now end `no pend or decision written` and `no decision written`.
- **Breaking (injected responders):** a `LegResponder` no longer returns side-effect FHIR for
  the gateway to validate and fence (`LegResult.SideEffectFHIR` is gone). A responder records
  what it keeps through its `Commit`, as the built-in responder does.
- **Behavior (observe):** at observe, every governed FHIR check now runs off the request path
  (queued, its finding emitted when the validator answers) except a bridged payload's, which
  refuses at every level. The decision EOB check was the one check that stayed on the request
  path at observe, under a 2-second budget; that budget is gone with it.
- **Go API (breaking):** removed `engine.DecisionEOBNotWrittenEvent`,
  `engine.PendInquiryEOBWithheldEvent`, `engine.PendEOBRemovedEvent` and the field
  `engine.LegResult.SideEffectFHIR`. The store's EOB API goes too, in the next section.
- The v0.62.0 and older entries below that describe the decision EOB stay as the history of
  those releases.

## The gateway store's EOB API is removed (v0.63.0)

- **Behavior:** the gateway store no longer reads or writes its ExplanationOfBenefit table.
  The Postgres store still creates the table, empty, on a database that lacks it, and
  nothing removes a row an earlier release wrote: those rows stay until a later release
  drops the table on first boot. Nothing a participant sees changes: with the Patient
  Access API, the correlation-id refusal and the decision EOB gone (above), no route,
  answer or event read the table.
- **Inquiry match:** an inquiry's pend match no longer weighs which authorization the
  inquiry's own lines (their trace numbers and authorization numbers) name. That told only
  the decision EOB what to state; the match and its verdict are unchanged.
- **Go API (breaking)**, as gorelease reports it against v0.62.0:
  - `engine`, removed: `Store.RecordEOB`, `Store.EOBsForPatient`, `Store.EOBByID`,
    `EOBRecord`, `ErrPendEOBInvalid`, `ErrEOBSubjectMismatch`,
    `DecisionEOBID`, `EOBOwnerLookup`, `PendCorrelationLookup`, `PendEOBStale`,
    `PendEOBWritable`, `PendAboutKeys`, `PendMatch.About`, `PendTransition.EOBRemoved`,
    `(*MemStore).RecordEOB`, `(*MemStore).EOBsForPatient`, `(*MemStore).EOBByID`,
    `(*MemStore).EOBOwner` and `(*MemStore).PendedForOtherSubject`.
  - `engine`, changed: `PendLedger.RecordDecision` and `(*MemStore).RecordDecision` lose
    their last parameter, `eob *EOBRecord`: `RecordDecision(subjectPCI, corrID, outcome
    string, decidedAt time.Time, k PendKeys) (PendTransition, error)`.
    `PendLedger.LookupPended` and `(*MemStore).LookupPended` lose `about []PendKeyRef`:
    `LookupPended(requesterHolder string, k PendKeys) (PendMatch, error)`.
    `ResolvePendMatch` loses `about []PendKeyRef` and `aboutHolders []PendCandidate`:
    `ResolvePendMatch(stated PendKeys, candidates []PendCandidate, held []PendKeyRef,
    echoed bool) PendMatch`.
  - `connectors/pgstore`, removed: `(*PgStore).RecordEOB`, `(*PgStore).EOBsForPatient`,
    `(*PgStore).EOBByID`, `(*PgStore).EOBOwner` and `(*PgStore).PendedForOtherSubject`;
    changed: `(*PgStore).RecordDecision` and `(*PgStore).LookupPended`, as on `MemStore`.
  - Renamed: `engine.PendEOBWritable` → `engine.PendDecisionKept`, with the same parameters
    and result. It decides whether the decision the ledger keeps after a write is this
    answer's, so whether its authorization number is indexed (`DecisionPendKeys`).
- **Go API (additive):** `engine.PendDecisionKept`.
- **Migrating:** a third-party ledger (an implementation of `engine.PendLedger`) drops the
  `eob` argument from `RecordDecision` and writes or removes no EOB, drops the `about`
  argument from `LookupPended` and no longer reads which authorizations hold those keys,
  calls `engine.PendDecisionKept` where it called `engine.PendEOBWritable` and stops calling
  `engine.PendEOBStale`; it, and any other caller of `ResolvePendMatch`, calls
  `engine.ResolvePendMatch(stated, candidates, held, echoed)`, the old call without its
  `about` and `aboutHolders` arguments. Nothing replaces them: they only set
  `PendMatch.About`, which only the decision EOB read, and the verdict is reached as before.
  A custom `Store` need no longer implement `RecordEOB`, `EOBsForPatient` or `EOBByID`.
  A ledger left on the old signatures still compiles, because the gateway finds the ledger
  by a runtime type check on the store, but it no longer implements `engine.PendLedger`, and
  the PAS legs then record through the ledger-less fallback without saying so. Add
  `var _ engine.PendLedger = (*YourStore)(nil)` beside the implementation, so the compiler
  refuses the old signatures.
- The "Breaking in v0.60.0" and "Breaking in v0.52.0" entries under "Supported seams"
  below, which tell a custom ledger to call `PendEOBWritable`, `PendEOBStale` and
  `ResolvePendMatch` with `about`, or describe `EOBOwnerLookup`, `PendCorrelationLookup`
  and `ErrEOBSubjectMismatch`, stay as the history of those releases.

## The validator image loads no PDex IG (v0.63.0)

- **Breaking (deployment):** the validator image built from v0.63.0's or a
  later `deploy/validator` no longer loads the Da Vinci PDex 2.1.0 IG, and its
  readiness corpus no longer validates a PDex ExplanationOfBenefit. The corpus
  is 41 rows, three of them profile-resolution rows. No gateway builds a PDex
  resource from v0.63.0, and none declares a PDex contract line from v0.62.0.
- **Upgrade the gateway before the image, or with it.** A gateway qualifies a
  default validator lane by running the same corpus before it routes to it, and
  qualifies a 2.1 or 2.2 lane given by address (`FHIR_VALIDATE_URL_<line>` or
  `FHIR_CERTIFY_URL_<line>`) the same way before it certifies on it. A v0.62.x
  gateway still runs the PDex row, which fails against an image built from
  v0.63.0, so:
  - a default lane it declares fails its boot, and any other default lane never
    becomes ready;
  - a lane given by address still routes, but its certification never
    qualifies, so no certification evidence is collected for that line.

  A v0.63.0 gateway qualifies an earlier image, which still loads the IG,
  because it asks one row fewer.
- `verify.sh` now expects 274, 292 and 1030 indexed StructureDefinitions on the
  2.0, 2.1 and 2.2 lines (37 fewer each).
- Nothing a gateway relays or refuses changes.

## A payer's Patient Access API can be turned off (v0.62.0)

- `PATIENT_ACCESS_API=off` on a payer gateway leaves its Patient Access API unmounted:
  `GET /metadata` and `GET /ExplanationOfBenefit[/{id}]` answer `404`, and nothing else
  changes. Unset or `on`, the default, serves it as before. Any other value, or any value on
  another role, refuses to boot.
- `GET /health` answers on every role either way. It is the gateway's liveness, and it never
  depends on the Patient Access API.
- Temporary: the Patient Access API is being removed in a later release, and this setting goes
  with it.
- **Go API (additive):** `engine.Config.PatientAccessOff`; its zero value serves the routes.

## One patient-match rule on eligibility, federated query and patient-authored DTR (v0.62.0)

- **Behavior change in v0.62.0 (eligibility):** a payer's gateway no longer
  compares the patient an eligibility leg's token names with the member the
  request names. A request whose token names another patient was refused
  `403 token subject does not match request patient` at every level when the
  gateway answered from its system of record. It is now answered about the
  member the request names, at every level, as on the CRD, DTR, PAS and inquiry
  legs and on a payer that declares its own eligibility endpoint. The gateway
  emits `subject.binding-differs`, and, when the Hub reads the involved list,
  names its own binding of the member on the answer (`payer-held`, or
  `payer-derived` for a member a payer that declares its own eligibility
  endpoint does not hold), on both eligibility paths. A member the system of record does not hold is still
  answered `400 unknown member`.
- **Behavior change in v0.62.0 (federated query):** a queried patient the
  facility's gateway does not hold, and one whose identifier is not the
  token's patient's, are refused alike at every level: `403 the queried patient
  cannot be matched to the patient the leg's consent covers` (was `400 unknown
  member` and `403 token subject does not match queried patient`), so the
  refusal does not say whether the facility holds the patient. A member whose
  records the facility's system answers out of shape (two Patients for one
  member, say) gets the same answer (was `502 system of record returned an
  invalid response`), and the exchange record keeps that system's failure; an
  outage still answers `503`. The exchange record names the refusal's rule as
  consent (was authority).
- **Behavior change in v0.62.0 (patient-authored DTR):** the same for the
  patient the PHG's gateway would sign as: `403 the patient cannot be matched
  to the patient the leg's authority names` (was `400 unknown member` and `403
  token subject does not match patient`), recorded as authority, and the same
  for a member whose records are out of shape. A request
  naming no patient is refused `400 patient-dtr request names no patient` (was
  `400 unknown member`).
- No Go API changes.

## A patient reference is read in every form on eligibility and federated query (v0.62.0)

- **Behavior change in v0.62.0:** a coverage-eligibility request's `patient`,
  and a federated query's `Task.for` and its query's `patient` parameter, are
  read in every reference form: relative (`Patient/<id>`), absolute
  (`https://…/Patient/<id>`, with or without `/_history/<version>`) and
  contained (`#<id>`, naming the contained Patient, whose member is the one
  `urn:shn:member` identifier it carries; its id is local to the request and
  is never read as a member). Before, an absolute or
  contained reference was read as a literal member id on eligibility (`400
  unknown member`, or a binding derived from the literal on a payer's own
  endpoint) and refused on federated query (`403 query rejected: cdex:
  Task.for missing/invalid`, or a query patient that did not match Task.for).
  The bytes carried are unchanged.
- Only a well-formed reference is resolved: an optional `http(s)` base, then
  `Patient/<id>` with a FHIR id, then an optional `/_history/<version>`; or
  `#<id>`. A contained reference that names no contained Patient, or more
  than one (an id the request does not carry or carries twice, a contained
  resource that is not a Patient, a contained Patient with no single member
  identifier), names no patient and is refused: `400 parse member failed` on
  eligibility, where a payer forwarding to its own endpoint carried it before;
  `403 query rejected: …` on federated query, before any record is read. On
  eligibility a contained Patient's member identifier is read whatever its
  shape, as an identifier value; the federated query writes only one in a
  FHIR id's shape into its query, and leaves any other as sent, refused as
  before. Any other reference is read as before: on eligibility as the
  member that follows `Patient/` (a bare id, an id outside a FHIR id's shape,
  a trailing path); on federated query, refused as before (a trailing path
  or operation, an escaped character, a percent-encoded reference, another
  resource type).
- A request this gateway cannot read strictly (a repeated member name, one
  that matches a FHIR name only by case folding, or another shape the strict
  reader does not accept) is read exactly as before, so no two readers of it
  see two patients and nothing it answered before is refused. From v0.63.0
  an eligibility request that repeats a member name, or names one only in
  another case, is refused ("An eligibility request is read one way only").
- No Go API changes.

## A pair that shares no IG line is carried by default (v0.62.0)

- **Behavior change in v0.62.0 (requests):** a leg to a peer that shares no
  declared line, and that no native reach or transform chain reaches, is
  carried at this gateway's own highest declared line, exactly as built,
  where it was refused `422 no shared contract line …`. This includes a PAS
  Bundle carried from a provider's own system. A CDS Hooks request from a
  provider's own system whose walk to the payer's line would change it is
  carried as sent, at the line it is in (was `502 the CDS Hooks request
  cannot be carried to the payer's line unchanged`). A payer gateway forwards
  to its own Da Vinci system when that system's declared lines
  (`PAYER_DAVINCI_CONTRACT_VERSIONS`) share none with its own (was `422`).
- **Behavior change in v0.62.0 (claims and stamps):** a request frame
  claiming a line this gateway cannot build or validate at is answered as a
  bare request is (was `422 request declares contract version …`), and a
  claim on a version-neutral leg is ignored (was `422`). A 2xx answer stamped
  with another line than the leg routed is relayed (was `502 … response
  contract version mismatch …`).
- **Behavior change in v0.62.0 (recorded):** each carry raises the observer
  event `contract.line-carried` (`engine.LineCarriedEvent`), whose detail
  names the lines, and the exchange record's `LineCarried` lists where it
  happened (`request`, `answer`); the access line carries it as
  `lineCarried`. A line a peer's frame states is named in them only in a
  token's shape. A walk to the peer's line that is not applied records no
  `leg.transformed` and no transform Provenance.
- **The participant's setting:** `REQUIRE_SHARED_LINE=true`
  (`engine.Config.RequireSharedLine`; `engine.WithRequireSharedLine` on the
  native responder) refuses each of these as before, except a request whose walk
  to the payer's line would change it, which it refuses `422 … cannot be carried to
  the payer's line unchanged` (was `502`). Where the call keeps an
  exchange record (a Da Vinci ingress or an inbound leg), the refusals are
  recorded as `routing`, the answer-stamp refusal included (v0.61.0 recorded
  it as `other`). A claim on a version-neutral leg is ignored either way. It
  never changes the line a pair that shares one routes at.
- Unchanged: a gated transform chain's refusal to make a lossy edit of a
  message this gateway builds (`422`, the fidelity of its own edits), and a
  pend's follow-up, which is never re-selected: it goes at the pend's line,
  or is refused when nothing reaches that line.
- **Go API (additive):** `engine.Config.RequireSharedLine`,
  `engine.WithRequireSharedLine`, `engine.LineCarriedEvent`,
  `engine.LineCarriedRequest`, `engine.LineCarriedAnswer`,
  `engine.LineCarriedValues`, `engine.ExchangeRecord.LineCarried`,
  `diagnostics.AccessLine.LineCarried`.

## A requester the answering gateway does not know yet (v0.62.0)

- **Behavior change in v0.62.0 (inbound):** the answering gateway resolves a
  leg's requester in its registry before acting on the leg, right after the
  leg's authority verifies. On a miss it re-reads the registrar feed once
  (`Config.RegistryRefresh`; one read shared by concurrent legs, bounded to
  2 seconds). A requester still unknown is refused before any handler runs,
  at every conformance level, with `503 {"error":"requester not yet in this
  gateway's registry"}` (uncacheable), `Retry-After: 3` and
  `X-SHN-Not-Acted: requester-unknown`: nothing is adjudicated or sent and no
  decision is recorded; the exchange record keeps the refusal, as `routing`.
  It used to act on the leg and then answer `500 requester not in
  registry`, which the Hub relayed as a recipient `5xx`. Every refusal ahead
  of it (the Hub assertion, the envelope, the authority) is unchanged.
- `X-SHN-Not-Acted` is reserved: the gateway removes it from every other
  answer on its inbound route, so neither a handler nor a connector can state
  on the gateway's behalf that it took no action.
- **Behavior change in v0.62.0 (origination):** a Hub `503` not delivered that
  relays `X-SHN-Not-Acted: requester-unknown` (the recipient's gateway did not
  know this one yet) is answered to the caller as this gateway's own `503`,
  uncacheable, with the relayed `Retry-After` (a whole number of seconds from
  1 to 60, else 3) and `the recipient's gateway has not read this gateway's
  registration yet and took no action on this leg; resend after <n>s` (an
  OperationOutcome with code `transient` on a FHIR operation route). It
  speaks for that leg: on a route that sends several legs, the earlier ones
  may have been answered. The leg is `unreachable`, as every Hub refusal not
  delivered is.
- **Go API (additive):** `engine.Config.RegistryRefresh`, which the
  application layer sets to its registrar feed read when a registrar is
  configured; `engine.NotActedHeader` and `engine.NotActedRequesterUnknown`.

## Refusal texts name the condition, and whether the payer may have acted (v0.62.0)

- **Behavior change in v0.62.0 (refusal texts):** the statuses are unchanged;
  a client that matches these texts exactly should match the new ones.
  - A PAS Bundle with no Coverage entry at all: `400 PAS bundle carries no
    Coverage` (was `PAS bundle missing Coverage.beneficiary`, which a Coverage
    with no beneficiary keeps). The shn-sdk Responder says the same from
    the SDK release after shn-sdk v0.62.0.
  - An answer that repeats a JSON member name, refused at every level, names
    the member and the object that repeats it (at most 64 characters of each
    name; a name that is not a plain identifier is quoted, `["a.b"]`):
    `502 payer CRD response repeats the JSON member "<name>" in <where>: it
    can be read two ways, so it is not carried` (was `payer CRD response is
    not a valid CDS Hooks response: response.json`); the same for `payer PAS
    response` (was `engine: invalid native PAS response Bundle: invalid or
    incomplete PAS response graph`), followed by `; the payer's system
    received and answered this request: check its outcome before resending`
    whichever gateway refuses it; for `payer inquiry answer` (was `engine:
    invalid prior-authorization inquiry answer`); `403 response repeats …` (was
    `response repeats a member name`); and `502 next-question response repeats
    …` (was `next-question response is not a questionnaire-response`).
  - An answer whose frame declares another contract line than the leg was
    routed at: `502 the recipient received this request and answered, but its
    answer could not be accepted (response contract version mismatch: frame
    declares <token>, leg routed <token>); it may have acted on the request:
    check its outcome before resending`, on every provider ingress (was the
    bare `response contract version mismatch: …`), when the participant sets
    `REQUIRE_SHARED_LINE=true`; by default the answer is relayed (see "A pair
    that shares no IG line is carried by default"). The exchange record counts
    the refusal on routing.
  - The payer gateway's own failure (was `500 responder failed`) says whether
    it had forwarded the request to the payer's system: `the payer's gateway
    failed before forwarding this request to the payer's system`, `… after
    forwarding this request to the payer's system, which may have acted on it:
    check its outcome before resending`, or, when it cannot tell (a connector
    that calls its system itself, one wrapping the native responder
    included, or a gateway that keeps no exchange record: no access log and
    no metrics), `the payer's gateway failed, and whether the payer's system
    received this request is not known: check its outcome before resending`.
- No Go API changes.

## A questionnaire package answer crosses a DTR line under its requester's names (v0.62.0)

- **Behavior change in v0.62.0 (relay):** a provider's gateway that declares
  exactly one DTR line renames the line-specific parameter names of a payer's
  `$questionnaire-package` answer to its own line's before the answer reaches
  its participant's system. DTR 2.0.1 and 2.1.0 name the package
  `PackageBundle` and the outcome `operationOutcome` (the output profile's
  name); DTR 2.2.0 names them `packagebundle` and `outcome`. Toward 2.2.0 both
  are renamed; toward 2.0.1 or 2.1.0 only the package is (`outcome` is every
  line's OperationDefinition name). `return` is never renamed. Each package
  QuestionnaireResponse crosses the lines through the registered `pa.dtr`
  compatibility steps along the manifest's chain (its Coverage between
  `qr-context` and `qr-coverage`, its intended-use code system, its origin
  code), each step reported under its own module on a `leg.transformed`
  event with the transform Provenance, and is spliced back into the payer's
  own bytes; every other byte is the payer's. This is a new registered edit,
  E-08 (`dtr-answer-line-names`),
  on the `dtr-questionnaire-fetch` answer a requester's gateway gives its own
  participant. It is made only when every line-specific name in the answer
  belongs to the other line, and the answer is valid at its own line against
  the DTR output Parameters profile. That check runs at every level as the
  edit's own precondition, and records nothing.
- **New refusal, at every level:** the renamed answer must be valid at the
  requester's line (a bridged check, `fhir-bridged`). An answer that is not is
  refused, its text saying the payer answered but its answer cannot be carried
  into the gateway's DTR line: a DTR 2.0.1 package with no QuestionnaireResponse
  (required at 2.2.0), several outcomes toward 2.2.0 (which allows one), or a
  Questionnaire, Library or ValueSet whose content differs by line, which no
  step rewrites. A registered step that refuses the QuestionnaireResponse
  refuses the answer the same way. The gateway never fills. The finding names the edit (`edit`) and carries the
  SHA-256 of the payer's answer (`sourcePayloadSha256`) beside that of the
  renamed answer (`payloadSha256`); the leg is recorded `error`.
- **Behavior change (observe and above, cross-line answers only):** an answer
  that is not valid at its own line is not renamed. It is carried as sent, and the payer-answer check
  reports it by level, as for the gateway's own DTR fetch: nothing at none,
  a finding at observe, decided by its defect at structural, refused at
  strict. Before, such an answer was carried unchecked at every level, as an
  answer in the requester's own line names still is.
- **Unchanged:** a gateway that declares several DTR lines carries every
  answer exactly, since it cannot know which names its participant's system
  reads; so does a gateway whose answer is already in its own line's names.
- **Additive (access line):** `diagnostics.AccessLine.AnswerLine` (JSON
  `answerLine`, omitted when empty) is, on an ingress call, the contract token
  of the IG line the answer the gateway wrote back is written in. From v0.62.0
  the provider's DTR ingress records it: the routed line when it carried the
  payer's answer as sent, its own line when E-08 carried it across. Evidence
  then judges the answer at the line it is written in, not the line its leg was
  sealed at (`engine.ExchangeRecord.AnswerLine` carries it to the line).
- **Go API:** `relay.EditDTRAnswerLineNames` (`E-08`) is new, and the ownership
  table admits it on the `dtr-questionnaire-fetch` requester answer.
  `engine.ConformanceFinding` gains `Edit` and `SourcePayloadSHA256` (both
  omitempty), set only on the check of a payload a registered edit changed.
  `engine.LineFakeValidator` checks the DTR output Parameters profile's package
  and outcome cardinalities, and reads a wrapped `$validate` request as HAPI
  does: it judges the wrapped resource when no profile is passed, and the
  wrapper when one is.
- **Fix (validation):** a check of a `Parameters` against an explicit profile
  now judges the `Parameters` itself. It used to send the wrapped request with
  `?profile=`, which HAPI reads as naming the wrapper, so it judged the
  wrapper. The check now asserts the profile as the wrapped copy's own
  `meta.profile`. Only the request to the gateway's own validator changes. No
  earlier check of a `Parameters` passed an explicit profile.

## A decision EOB states only what the payer's answer and the request supply (v0.62.0)

- **Behavior change in v0.62.0:** the ExplanationOfBenefit a payer gateway records for a
  payer's prior-authorization decision (the Patient Access record, never sent to a peer)
  reads every element from a source, carried as written: `type`, `provider`, `insurance`
  (`focal`, `coverage`), the item's `sequence` and `net` from the request Claim (on an
  inquiry, the inquiry's Claim); `created`, `insurer` and `outcome` from the ClaimResponse
  that carried the decision. Before, it wrote `type` `professional`, the gateway clock as
  `created`, `Organization/payer`, `Practitioner/reviewer-uc08`, `Coverage/<member>` with
  `focal` true, `outcome` `complete`, item `sequence` 1 and a `submitted` `0 USD`
  adjudication.
- **The item's adjudication is the payer's own:** the ClaimResponse's `item.adjudication`
  entries for that item, each with its category, its amount only where the payer stated
  one, and its reasons value for value (the EOB re-marshals them, so `<`, `>` and `&` may
  be escaped; no value changes). The payer's review action (PAS
  `extension-reviewAction`, defined only for ClaimResponse and Claim) is re-expressed value
  for value in `http://hl7.org/fhir/us/davinci-pdex/StructureDefinition/extension-reviewAction`,
  the one defined for the ExplanationOfBenefit adjudication context, through one registered
  table (`extension-reviewActionCode`, `number`, `reasonCode`, `secondSurgicalOpinionFlag`;
  every value copied exactly). A payer sub-extension that table does not map writes no EOB
  and is named in `pa.decision-eob-not-written` by its position only ("decision EOB not
  written: review action sub-extension 2 has no counterpart in the EOB review action"); no
  finding, event or log line echoes a value the payer stated. A review action on the
  ClaimResponse's header `adjudication` or on an `addItem` for the item is carried onto the
  EOB's header `adjudication` and `addItem` the same way. The EOB item is the request item
  that codes the order (on an inquiry, the line whose trace number the payer echoed), its
  `productOrService` carried as that item wrote it; the payer's adjudication paired with it
  is only that item's (on an inquiry, the ClaimResponse item carrying the same trace
  number), never another item's. A request with no item coding the order writes no EOB, and
  so does a decision no payer item answers that request item with: on submit, no
  ClaimResponse item states that item's sequence; on an inquiry, no ClaimResponse item echoes
  the trace number of the line (an answer that echoes none pairs with no line). An EOB that
  carried the request item without the payer's decision on it would read as an approval
  whatever the payer decided, so the decision is recorded without one and
  `pa.decision-eob-not-written` names the position only ("no item of the payer's
  ClaimResponse answers the sequence of the request Claim item that states the decision's
  product coding"; "… carries the item trace number of the inquiry line the decision
  answers"). No
  code system is defaulted, and a `processNote` carries its `number` only when the payer
  stated one. The request item's `net` is added as a
  `submitted` adjudication only when the payer stated no `submitted` entry of its own;
  with neither, the item carries no adjudication. No amount, review action (no `A3`),
  reason code or note is ever added.
- **`preAuthRef` is the payer's own authorization numbers as stated:** its
  `ClaimResponse.preAuthRef`, then each review action `number` on the item's adjudication,
  on the header adjudication and on each carried `addItem`'s adjudication, each once,
  whatever the decision. `outcome` is the ClaimResponse's.
- **Which `addItem`s are carried:** a payer `addItem` with no `itemSequence` (the claim as a
  whole), or one whose `itemSequence` names the request item (by its own sequence, or by
  the sequence of the payer item that answered it). The EOB carries that one item under the
  request item's sequence, so an `addItem` tied to it that also names any other sequence
  writes no EOB, and `pa.decision-eob-not-written` names it by position ("addItem 1 of the
  payer's ClaimResponse names an item sequence the EOB does not carry"); an `addItem` for
  another item is not this decision's. R4 names `ClaimResponse.addItem.subdetailSequence`
  `ExplanationOfBenefit.addItem.subDetailSequence`: the member is carried under the EOB's
  name, its value as written.
- **The EOB claims no profile, and the Patient Access CapabilityStatement no longer
  claims PDex:** it drops `supportedProfile` `pdex-priorauthorization` for
  `ExplanationOfBenefit` and its `implementationGuide` (the PDex 2.1.0 canonical). PDex
  2.1.0's closed adjudication slicing requires an amount, a reason or units on every
  adjudication, so it cannot carry a payer's amountless decision (the reference payer's
  `submitted` entry carrying only its review action) without an amount the payer never
  stated. The EOB is base FHIR R4; it uses the PDex review action extension only because
  that is the one defined for its adjudication context, and carries no `meta.profile`. A
  Patient Access client that selected EOBs by that profile or guide should read them as
  base R4 ExplanationOfBenefit. No gateway declares the `pa.pdex@2.1` contract line
  either (next section).
- **Partner-visible loosening: a payer decision this gateway used to refuse with
  502 is now relayed, at every conformance level.** The decision is never refused over this
  gateway's own record of it:
  - a decision whose detail the EOB cannot carry as written (a `processNote` typed outside
    `NoteType`, an unmapped review action sub-extension) is relayed exactly and recorded
    without an EOB, with `pa.decision-eob-not-written` naming the detail. Before, strict
    answered 502 and lower levels relayed it and wrote nothing.
  - a decision that reads as a denial yet states a top-level `ClaimResponse.preAuthRef`
    (possibly a partial certification) is relayed exactly on `$submit` and on the amended
    re-POST, and on `$inquire` the same; nothing is written from it (no decision, no EOB),
    and the gateway emits `pend.decision-not-recorded` saying so. Before, strict answered
    502. The decision reader still reads the reference payer's own denial shape (`A2` with
    no review action `number`) with a top-level `preAuthRef` as a denial, so that answer is
    relayed and nothing is written (that reading stays open).
  - review reasons in any code system, a denial reason in the payer's own system, an `A6`
    review action, and reason codes on an approval are carried on the EOB as the payer
    stated them (before, the first and last were refused).
  - a decision EOB that fails its own validation no longer refuses the payer's decision at
    strict (before: 422, or 500 when the validator could not answer). The EOB is this
    gateway's side record, neither the participant's payload nor an edit on the wire, which
    are what strict governs. At every level that checks it, and whether the payer's answer
    was relayed or produced by this gateway, the decision is relayed exactly and recorded,
    the EOB is not written, the EOB's validation finding is recorded as relayed, and
    `pa.decision-eob-not-written` names the failure by its first issue's code, message id
    and expression ("decision EOB not written: it fails its own validation (...)"), or says
    its validation could not run, which leaves the EOB unwritten only at `strict`: below
    `strict` that EOB is written, and at every level that validates the EOB the check is
    recorded as an `unavailable` finding. On `$inquire` each decision stands on its own: one
    EOB not written never keeps the answer's other decisions or their EOBs. Strict still refuses a participant's
    own non-conformant payload as before, during a validator outage included.
- A provider, insurer or coverage reference is stated by `Reference.identifier` when the
  source reference carries one or the resource it names in the source Bundle does (an NPI
  first, then a member identifier, else its first identifier), with the source's `display`;
  otherwise by the literal reference as written.
- An element the EOB requires that its source does not state (an unreadable request Claim;
  a request Claim without `type`, `provider`, `insurance` or the item's `sequence`; a
  ClaimResponse without `created`, `insurer` or `outcome`) writes no EOB. The decision is
  still relayed exactly and recorded, at every conformance level, and the gateway emits
  `engine.DecisionEOBNotWrittenEvent` (`pa.decision-eob-not-written`), whose detail names the
  element and its source. No Go API is removed; `engine.DecisionEOBNotWrittenEvent` is new.

## No gateway declares `pa.pdex@2.1` (v0.62.0)

- **Breaking (configuration), upgrade step:** remove `pa.pdex@2.1` from
  `SHN_CONTRACT_VERSIONS` before upgrading (on a hosted tenant, before rolling it to
  v0.62.0). A gateway whose declared set still names it refuses to boot: `gateway:
  SHN_CONTRACT_VERSIONS: contract-version token "pa.pdex@2.1" is no longer declared by
  any gateway: the Patient Access API's decision ExplanationOfBenefit is base FHIR R4 and
  does not meet Da Vinci PDex 2.1, so a declaration must not claim it: remove it from the
  declared set (SHN_CONTRACT_VERSIONS)`. The set without it boots on an earlier release
  too, so the step can be taken first. A hosted tenant's saved `SHN_CONTRACT_VERSIONS`
  takes the same step before the tenant is rolled to v0.62.0. SHN's own platform gateways (the
  bridge demo gateways and the provider test gateway) run the image built from the merge, so their declared sets drop the line in
  this same change. The refusal is the declared-set rule a gateway
  already applies (a declared token must be one this build can honour): a published
  declaration must not claim a conformance the gateway's output does not meet.
- The decision EOB is base FHIR R4 and the Patient Access CapabilityStatement claims no
  PDex (previous section), so the line no longer describes anything a gateway does. It
  leaves the native set and the build default: unset, `SHN_CONTRACT_VERSIONS` declares
  `pa.crd@2.0, pa.dtr@2.0, pa.pas@2.0`, and a payer that derives its declaration from
  `PAYER_DAVINCI_CONTRACT_VERSIONS` declares that system's CRD, DTR and PAS lines and
  nothing else (a PDex line the system names is still not a forwarded line). Discovery's
  `bridgedContractVersions` is the SDK's native set, so it names `pa.pdex@2.1` until the
  SDK release after shn-sdk v0.62.0 drops it. Patient Access is not a network leg, so
  no exchange, route or line selection changes.
- The connectivity checks still read a payer system's own PDex publication
  (`/us/davinci-pdex/` canonicals, `davinci_pdex_patient_endpoint`) as `pa.pdex`; with no
  `pa.pdex` line declared, such a publication is not version drift.
- Go API: shn-sdk v0.62.0 still names `pa.pdex@2.1` (`shnsdk.ContractPAPDex21`, in
  `NativeContractVersions` and `SupportedContractVersions`, and accepted by
  `ParseDeclaredContractVersions`); the SDK release after v0.62.0 drops it. The gateway's
  own native set and default omit it, and its declared-set rule refuses it, whatever the
  SDK names. **Go API (additive):** `engine.NativeContractVersions`,
  `engine.DefaultContractVersions` and `engine.ParseDeclaredContractVersions`, the SDK's
  native set, default and parser without `pa.pdex@2.1`, and `engine.ErrPDexUndeclared`, the
  parser's refusal of a set naming it.

## An origination route states the Claim's request facts (v0.62.0)

- **Breaking in v0.62.0:** every prior-authorization origination route (`POST /scenario/*`
  that sends a PAS submission or amendment, including `/scenario/uc06/complete` and
  `/scenario/uc07/complete`) now takes the Claim's request facts from its JSON request
  body, beside the route's existing keys, and carries each exactly as stated:

  ```json
  {"claimFacts": {"claimType": {Coding}, "priority": {Coding}, "serviceCategory": {Coding},
                  "placeOfService": {Coding}, "requestType": {Coding}},
   "certificationType": {Coding}}
  ```

  `claimType` is `Claim.type` (claim-type), `priority` is `Claim.priority`, `serviceCategory`
  is `Claim.item.category` (X12 1365), `placeOfService` is `Claim.item.location[x]` (CMS place
  of service) and `requestType` is the item's `requestType` extension (X12 1525);
  `certificationType` (X12 1322) is the amendment's, on a route that sends one. Before, the
  gateway wrote the same constants on every Claim: `professional`, priority `normal` with no
  system, X12 1365 `1` Medical Care, place of service `11` and request type `IN`, and
  certificationType `I` on every amendment.
- **What a caller must change:** state `claimFacts` on every origination request, and
  `certificationType` on a request that sends an amendment at PAS 2.1 or 2.2. The gateway reads
  these facts from nowhere else — not the order, not an Encounter, not configuration — and
  supplies none of them. A resume request (`/complete`) that states no `claimFacts` amends with
  the facts the pended submission's request stated; its `certificationType` is always its own.
- **Refusal:** a fact the PAS Claim profile snapshot requires at the line and the request does
  not state is refused with 422 before any leg of the request is sent (no coverage check, no
  order-dispatch, no questionnaire fetch, no claim), on the order-dispatch routes
  (`/scenario/homeoxygen`, `/scenario/dispatch`, `/scenario/uc03`) as on the others: `Claim.type`, `Claim.priority` and `Claim.item.category` at
  every line; `Claim.item.location[x]` and `requestType` at 2.1 and 2.2; the amendment's
  `certificationType` at 2.1 and 2.2 on a route that amends in the same request (the UC-04
  in-flow amendment, consented UC-05, the single-call `/scenario/uc06` and `/scenario/uc07`).
  The line is the one the submission's route selection picks, and the check is the SDK
  builder's own rule (`shnsdk.CheckPASClaimFactsAtLine`, `CheckPASUpdateFactsAtLine`). A
  resume request (`/complete`) is checked the same way before its first leg, the UC-07
  patient-DTR exchange included: its member, its order, and the amendment's facts and
  `certificationType` at the pinned line. A fact stated as JSON `null` is absent. At 2.0 a
  stated place of service, request type or amendment `certificationType` is carried (each
  0..1 on `Claim.item` there) and an unstated one is omitted; a submission states no
  certificationType at 2.0 (its `I` Initial is written from 2.1). The body is the SDK builder's text, for example
  `{"error":"shnsdk: conformant submit: Claim.type absent at its source, so the request is not
  built: SHN's build never supplies a value the requester's own system does not state
  (fidelity of SHN's own build) (expected from the requester's ClaimType)"}`. A stated coding
  with no code or system, or from a system the element does not draw from, is refused 422 the
  same way ("not a coding this Claim element can carry"). A body that is not JSON is 400.
- **An amendment's PAS `infoChanged` marker is derived, not stated.** Every amendment the
  gateway sends used to carry `infoChanged` `changed` on every item. It now carries the
  marker only on an item that differs from the recorded submission (`changed`) or that the
  submission had no item for (`added`), read off the bytes the submission sent; an item
  re-sent exactly as submitted carries none (the extension's context is `Claim.item`, so the
  amendment's new documentation is not marked). Every in-flow amendment (UC-04, UC-05) and
  every resume that states the pended submission's facts re-sends its item unchanged, so its
  item is not marked `changed`; it is marked `added` only where the amendment links its
  attached answer to it (next point: the UC-06 and UC-07 resumes at PAS 2.0 and 2.1, when
  the payer's pend names the need), and otherwise carries no `infoChanged`. The reference
  payer re-evaluates only items that carry it, and answers an amendment whose items carry
  none with the decision it holds for the item. The prior-Claim entry restates the
  submission's type and priority as sent, every member of each coding.
- **An amendment links its attached answer to the item the payer asked for it about.** The
  gateway keeps the payer's pended answer with the submission record. When a
  pended-response `Task` names an item's line with a need the amendment's attached answer
  meets (the report's code is the requested attachment code, or the amended
  QuestionnaireResponse answers the requested questionnaire), the amendment's Claim gains a
  `supportingInfo` entry (PASTempCodes `additionalInformation`, referencing the answer), the
  item an `informationSequence` pointing at it, and the item `infoChanged` `added`. Nothing
  else is linked or marked, and nothing is linked on an amendment that reaches the payer at
  PAS 2.2 (bridged or built there), whose `supportingInfo` slice requires an X12 PWK01 report
  type no source states. On the hermetic stack the UC-04 and UC-05 amendments' reports answer
  no need the payer's pend names, so they link nothing; the UC-06 and UC-07 amended
  QuestionnaireResponse answers the questionnaire the pend asks item 1 for, so at PAS 2.0
  and 2.1 item 1 is linked and carries `infoChanged` `added`, and the payer re-evaluates it.
- **The request names its member and order.** Every origination route's body also carries
  `"member"` (the member the route originates for) and, on a route that builds a PAS claim,
  `"order": {"system": ..., "code": ...}` (the product coding of the order the claim facts are
  stated for). The route still resolves its member by scenario, lane and `?personaSet` (see
  `engine.ScenarioRoster()`, which lists every scenario, lane, persona set, member and product);
  the request must name that member. Refusals, before any leg: no `member` → 400; another
  member → 422 `this route originates for <resolved>; the request names <member>`; no `order`
  → 400; an order the member does not hold in the system of record → 422 `the request states
  its claim facts for order <system>|<code> and the member's open order is <system>|<code>: SHN
  does not build a claim carrying facts stated for an order the member does not hold (fidelity
  of SHN's own build)`. `/scenario/uc06/complete` and `/scenario/uc07/complete` name the pend's
  member and order; `GET /scenario/uc07/pending` returns them (`member`, `order`) for a caller
  that holds only the patient. `/scenario/uc01` (eligibility) needs only `member`;
  `/scenario/dispatch` already took `member`.
- An amendment's prior-Claim entry restates the recorded submission's own `type`, `priority`
  and `created` (read off the bytes the submission sent), never the amendment's time. The
  durable continuation records the submitted Claim's `created` (`claim_created`, added to an
  existing pgstore table as `TEXT NOT NULL DEFAULT ''`); an amendment built from a
  continuation recorded before v0.62.0 is refused rather than restating the amendment's time.
- **Additive (`engine`):** `ScenarioPersona` and `ScenarioRoster()` (every scenario, lane,
  persona set, member and product a `/scenario/*` route resolves), the lane names
  `LaneConformance`, `LaneDemo` and `LaneProviderData`, and `Continuation.ClaimCreated` (the
  submitted Claim's `created`, as sent).
- **Additive (`scenariodriver`):** `ScenarioRouteInput`, `ScenarioRouteBody`, `ScenarioKey`,
  `PersonaRouteBody` and `ErrNoScenarioPersona` build an origination route's request body from
  the persona the network's discovery descriptor states (its member, order, claim facts and,
  for an amending route, the amendment's certificationType), refusing a route the descriptor
  states no persona for.
- Release order: shn-sdk first (the builders and `PASClaimFacts`), then this gateway, then the
  Kit.

## Refusal texts carry no internal prefix (v0.62.0)

- **Behavior change in v0.62.0 (refusal texts):** a payer gateway's `502`
  refusals of a payer answer it cannot carry (`invalid native PAS response
  Bundle: …`, `invalid native PAS response decision`, `invalid
  prior-authorization inquiry answer…`) and a provider gateway's `502`
  answers to a failed `$populate` (`$populate upstream failed`, `populated QR
  subject does not match patient`, `no clinical context for member`) no
  longer begin with `engine: `. The status codes and the rest of each text
  are unchanged; a client that matched the prefix should match the text after
  it. No Go API changes.

## An exchange with no capture slot keeps its trace proof (v0.62.0)

- **Behavior change in v0.62.0 (diagnostics):** an observed exchange that
  finds no free capture session (`diagnostics.BodyNotKeptCaptureBudget`)
  still keeps no body, and now keeps one header: the `X-SHN-Test-Trace`
  proof a test endpoint sends, its first value, when it is at most 2 KiB (a
  proof grows with its request URI: one for a plain URI of more than about
  1.3 KiB is past it and not kept, and each `&`, `<` or `>` in the URI
  counts six bytes, so a long query string reaches it sooner). Its other
  headers are dropped as before, and `HeadersComplete` is false unless that
  header, with one value, was its only one. A provider gateway's ingress
  past its capture budget so keeps the proof the evidence needs to link the
  call to the test endpoint's, as it did with a session. The proof takes
  nothing from the capture budget's bytes, so each such event holds at most
  2 KiB of header capture. No Go API changes.

## A PAS answer is read at its IG line (v0.62.0)

- **Behavior change in v0.62.0 (`answer.shape`, opt-in):** a payer's PAS
  `$submit` or amendment answer is read by the graph rule of its IG line, as
  each line's specification states it, instead of by PAS 2.0.1's at every
  line:
  - **2.0.1:** every reference the answer makes resolves to an entry, a
    contained resource of its owner, or a version the Bundle holds, the
    request Claim's included (unchanged);
  - **2.1.0:** an answer need carry only its ClaimResponse and what the
    decision made or changed, so its `ClaimResponse.request` must name the
    request Claim, by a reference to a Claim or by an identifier with a
    value, and no reference need resolve;
  - **2.2.1:** `ClaimResponse.request` must name the request Claim, by a
    reference to a Claim or by an identifier with a value; a reference to
    that Claim need not resolve, and every other reference must.

  At every line the Bundle carries one ClaimResponse, every entry is
  identified by an absolute `fullUrl`, and no reference is empty.
- **The answer is read at its candidate lines,** in the order a payer's
  answer is certified at (FR-G29): the line the leg was routed at, then the
  lines the answer claims, then 2.2, 2.1 and 2.0. It is read only at the
  routed line and at lines this gateway has a validator lane for, the lines
  its certification can find it valid at: a validator that serves several
  lines judges an answer once, at the first of them, so a gateway whose one
  validator serves every line reads an answer at its routed line only. Valid
  on any line is valid. An answer read at a line after the first is recorded at
  that line (`verdict` `valid`, `line`, `declaredLine`, `lines`), at
  `observe`, `structural` and `strict`. Two consequences:
  - a gateway with a 2.1 lane carries any answer that names its request
    Claim, however incomplete for 2.0.1 or 2.2.1; a gateway judging answers
    at 2.0.1 alone still refuses one missing a resource it references;
  - a rule only one line states (PAS 2.2.1 §spec-44, below) refuses only on
    a gateway whose candidate lines all carry it.
- **`$inquire` answers:** an inquiry answer's graph is not read at any line;
  it may name a Claim it does not carry. At 2.2.1 (§spec-44) each
  ClaimResponse it carries names the Claim it answers, by a reference to a
  Claim or by an identifier with a value, or gives a Data Absent Reason on
  its `request`. One that does
  neither is `answer.shape` on a gateway whose candidate lines are 2.2 only.
- **The patient check (`patient.answer`)** reads an answer at the line its
  graph rule held on, or, when it held on none, at the routed line. At 2.0.1
  and 2.2.1 it reads as before. At 2.1.0 a
  subject no entry resolves binds by the patient its `Patient/<id>` names,
  and the Bundle need not carry the ClaimResponse's patient; a Patient it
  carries, and every subject, must still be that patient, one identity (the
  same id at another base is another patient), and a reference that resolves
  to more than one entry is refused at every line.
- `answer.shape` stays as it was otherwise: relayed unread at `none` and
  `observe` (recorded at `observe`, nothing written from the answer),
  refused at `structural` and `strict`.
- **Additive (Go API):** `engine.PASInquiryAnswerReadsAt(body, line) (ok
  bool, detail string)` is the rule above for a `$inquire` answer at IG line
  `2.0`, `2.1` or `2.2`, exactly as the gateway reads one at that line: `ok`
  when the answer meets it, else `detail`, the refusal. It judges at the one
  line it is given; the gateway itself carries an answer that is valid at
  any of its candidate lines. It is exported so a reader of
  retained evidence judges an inquiry answer as the gateway does; it reads
  and decides nothing for the relay. Nothing the gateway relays or refuses
  changes.
- **Additive (Go API):** `engine.NativePASRefusalCause(body) string` and
  `engine.NativePASGraphRefusalCause(body) string` name why
  `InspectNativePASResponse` and `CheckNativePASGraphWithoutClaimResponse`
  refuse a Bundle, as one cause of the closed set
  `engine.NativePASRefusalCauses` (the `PASRefusal*` constants), and `""`
  when they read it. A cause names why, never a value from the Bundle, so a
  reader of retained evidence can say why an answer was not read. They read
  and decide nothing for the relay; the refusal texts are unchanged.
- **Additive (Go API):** `engine.InspectNativePASResponseAt(body, line)`,
  `engine.NativePASRefusalCauseAt(body, line)` and
  `engine.NativePASUnresolvedReferenceAt(body, line)` read a PAS `$submit` or
  amendment answer at IG line `2.0`, `2.1` or `2.2` (any other, or none, as
  2.0.1) exactly as the gateway checks one there: they and the gateway's own
  check share one per-line definition. The line-less readers are these at no
  line. Nothing the gateway relays or refuses changes.
- These readers now live in `pa/pasanswer` (`engine.PASInquiryAnswerReadsAt`
  as `pasanswer.InquiryAnswerReadsAt`); the `engine` names are deprecated
  forwarders that stay until v1.0.0 (see "The PAS answer readers have their
  own package").

## Another patient inside a PAS request (v0.61.0)

- **Behavior change in v0.61.0, at `strict` (`patient.mixed`):** a PAS
  `$submit`, amendment or `$inquire` is read for another patient everywhere in
  it (the Bundle's own elements, every entry, every contained resource and
  every element nested in them), not only in its entries' own `patient`,
  `subject` and `beneficiary`:
  - a `Patient` entry is the request's patient by its id or the member
    identifier; a `fullUrl` naming the member does not make it so;
  - a contained `Patient` is the request's patient by the member identifier
    (its id is local);
  - a `Patient`, entry or contained, carrying another member's member
    identifier is another patient, whatever else it carries, unless it is a
    Coverage's party (below), whose own identity is not checked;
  - a literal reference names the patient whose `Patient/<id>` it names,
    compared without any `/_history/<version>`, under any base;
  - a reference whose identifier is in the member system (`urn:shn:member`)
    names that member, in any element, whatever its `type` and beside a
    literal reference or not;
  - any other reference that names a patient by identifier alone, in a
    subject element (`patient`, `subject`, `beneficiary`, `for`,
    `subjectReference`, `patientReference`) or with `type` `Patient`, must
    carry an identifier of the request's patient: the member identifier or
    one its `Patient` entry carries;
  - a Coverage's party (the parent a dependent's Coverage, an entry of the
    Bundle, names as a contained `Patient` through its `subscriber` or
    `policyHolder`; a Coverage carried inside another resource has none) is not
    itself read as the request's patient, but what it references is; the
    slot's own reference, and an identifier beside it that the party
    carries, name the party;
  - the parent carried any other way is another patient: a `subscriber` or
    `policyHolder` naming the parent as a literal `Patient/<parent>`, and a
    `Patient` entry of its own for the parent, even one the member's
    Coverage names. The PAS IG allows the subscriber as a Bundle entry, so
    such a request is refused at `strict` though it is conformant; carry
    the parent contained in the Coverage instead.

  Such a request is refused `403 inconsistent patient in PAS bundle`
  (`403 inconsistent patient in PAS inquiry` for an inquiry) at `strict`, by
  the provider's gateway before it is routed and by the payer's gateway before
  your system sees it; recorded and carried at `observe` and `structural`; not
  checked at `none`. Before, a request whose Coverage contained a resource
  naming another member (a `RelatedPerson`, a `Patient`, or a reference by
  identifier) was carried at every level.
- **Unchanged:** an order, Coverage, QuestionnaireResponse or
  DiagnosticReport entry naming another patient is refused as before, and a
  contained `RelatedPerson` whose `patient` is the request's patient is
  carried.

## A dependent's Coverage passes the patient check (v0.61.0)

- **Behavior change in v0.61.0:** the check that a Coverage is the request's
  patient's accepts a dependent's Coverage that names the parent, its
  subscriber or policyHolder, as a contained `Patient`, whatever identifiers
  that Patient carries (an MRN, or the parent's own member identifier). Such a
  Patient is a party to the coverage, part of the Coverage record itself: it
  is carried byte for byte with the Coverage and never binds or routes
  anything; the Coverage's `beneficiary` still binds it to the request's
  patient. It is accepted only when the slot's own reference (`subscriber`,
  `policyHolder` or both) names it, its `id` is one no other resource in the
  Coverage's `contained` list has, nothing else in the Coverage references it
  (not the beneficiary, the payor, an extension, even one inside the slot, or
  another contained resource), it holds as a contained resource (it contains
  nothing, and its `identifier`, if present, is a list), and every member the
  rule reads is spelled exactly (no `Reference` in the slot, no
  `ResourceType`, `Id`, `Contained` or `Identifier` in the party, no
  `ResourceType`, `Subscriber`, `PolicyHolder` or `Contained` beside the
  Coverage's own). The gateway decides it by shn-sdk's
  `CoverageParty`. Any other contained Patient is checked as the
  request's patient, as before. A gateway
  that derives the identity of a member its system of record does not hold
  never reads it (the member's own carried Patient is read, as before), and
  the patients a request names for the Hub's involved list never include it.
  Both read a contained Patient that is no party (one whose `id` another
  contained resource shares included) as before, so the rule can only take
  patients off the involved list, never add any. Before,
  every contained Patient had to be the request's patient, so such a Coverage
  was refused.
- It applies wherever a Coverage is checked: the coverage read through the
  request's `fhirServer` (routed, and carried as `prefetch.coverage`; before,
  `412 no coverage to route by: fhirServer's answer is not a Coverage
  searchset`), the system of record's Coverage read (routed, and under
  `ENRICH_NATIVE_REQUESTS` carried when that system names the patient by the
  member id; before, `502 system of record returned another patient's
  resource`), a `prefetch.coverage` the EHR sent (before,
  refused `403` at `strict`), and the `$questionnaire-package` coverage, sent or
  obtained.
- **Behavior change in v0.61.0:** the same party passes the check that a PAS
  answer names one patient (rule `patient.answer`), on a `Claim/$submit` answer
  (an amendment's included) and a `Claim/$inquire` answer, at the payer's
  gateway and at the provider's. A Coverage entry of the answer that names the
  parent this way carries it as part of the Coverage: the parent is not read as
  a second patient, and the slot naming it (`subscriber`, `policyHolder`, typed
  `Patient` or not) is not read as a reference to the patient. The party is
  decided by the same rule (`CoverageParty`, as the shn-sdk PAS response check
  decides it), and only a Coverage that is itself an entry of the answer has
  one. The check a
  provider's gateway applies to the PAS request it completes from its system
  of record (`ORIGINATION_PROFILE=provider-data`) reads the party the same
  way. Before, such an answer was refused at `strict` (`403` at
  the payer's gateway, `502` at the provider's, both `PAS response has
  inconsistent patient linkage` on `Claim/$submit` and `PAS inquiry answer has
  inconsistent patient linkage` on `Claim/$inquire`), and below `strict` relayed
  unread, recorded as `patient.answer` at `observe` and `structural`, with no
  pend, decision or ExplanationOfBenefit written from it. Now it is read and
  relayed at every level, and written from as any readable answer is.
- **Unchanged:** a Coverage whose beneficiary names another patient (`502 …
  another patient's coverage` on the `fhirServer` read); a contained
  `RelatedPerson`, bound by its own `patient` reference as before; another
  Patient carried as a standalone entry; and a contained Patient referenced
  from anywhere but those two slots, all refused as before. The check a
  requester applies to a facility's disclosed records accepts no such party. In
  a PAS answer, a contained Patient no slot names, a party also named elsewhere
  (an extension, even one inside the slot, the beneficiary, the payor), a
  contained Patient whose `id` another contained resource shares, one that
  contains anything, whose `identifier` is not a list or that spells a member
  the rule reads in another case, a parent carried as its own entry, and a
  Patient contained in a Coverage that is not itself an entry are another
  patient, as before. On a `Claim/$submit` answer, one whose `id` another
  contained resource shares, or that contains anything, is refused first by
  the answer's graph check (`answer.shape`).

## A versioned Patient reference names the patient it versions (v0.61.0)

- **Behavior change in v0.61.0, at every level:** a versioned reference,
  `Patient/<id>/_history/<version>` (relative, or absolute under any base),
  names the patient `<id>`, as the same reference without the version does.
  Only a trailing `/_history/<version>` is a version: a base whose path
  contains `/_history/` is part of the reference.
  - A PAS `$submit`, amendment or `$inquire` is bound to the member its
    `Claim.patient` names, versioned or not. The order's, Coverage's,
    QuestionnaireResponse's and DiagnosticReport's subjects (and, on an
    inquiry, every `patient`, `subject`, `beneficiary` and `for`) are compared
    with it without the version.
  - The patients a prior-authorization request names for the Hub's involved
    list are read the same way. Another member named by a versioned
    reference is named, and a versioned reference to the request's own
    patient never names that patient a second time.

  Before, the version was read as part of the member id: a versioned
  `Claim.patient` named no member your system of record holds, and a
  versioned reference to the request's own patient was another patient to
  the PAS patient check. Another member named by a versioned reference was
  left off the involved list, or named under an identity derived from the
  versioned id. The `$questionnaire-package` request already read a versioned
  reference this way.
- The member is bound by its id. The version is not compared with the
  `Patient` entry the request carries.
- **Unchanged:** the CRD legs' own patient check (`patient.mixed`) compares an
  order's subject and a Coverage's beneficiary with the hook's `patientId` as
  written, version included. A versioned reference to the hook's own patient
  is another patient there: refused at `strict`, recorded at `observe` and
  `structural`.

## A payor that names no payer, and a urn payor reference (v0.61.0)

- **Behavior change in v0.61.0:** on the CDS Hooks and
  `Questionnaire/$questionnaire-package` ingresses, a Coverage whose payor
  reference resolved (among the request's resources, from the system of
  record, or through `fhirServer`) to a resource that names no payer
  identifier is refused with the reason after `no payer identifier on member
  coverage: `, as a PAS Bundle's is: `the payor Organization carries no
  identifier with both a system and a value, such as a NAIC code or payer id`,
  or `Coverage.payor references a resource that is not an Organization`. In
  v0.60.0 both were the bare `422 no payer identifier on member coverage`.
- A coverage the EHR sent whose payor is a `urn:uuid:` or `urn:oid:` reference
  that nothing resolves is refused `422 no payer identifier on member
  coverage: Coverage.payor is a urn reference no Bundle entry's fullUrl
  matches; send the payor Organization as a Bundle entry whose fullUrl is that
  reference, or a payor identifier`; the payor Organization as an entry, with
  that `fullUrl`, of a Bundle the request carries routes it. In v0.60.0 it
  was the bare refusal.
- The message keeps its prefix, so a matcher on it still matches. A payor of
  another kind that nothing resolves (a `RelatedPerson`, a `Patient`) keeps
  the bare refusal.

## A request fingerprint is whole when its body is not kept (v0.61.0)

- **Behavior change in v0.61.0:** `RequestFingerprint.Complete` means the
  fingerprint's hash saw every byte of the request body. It no longer also
  requires the body to have been kept. Before, an exchange the capture budget
  had no room for (`diagnostics.NewCaptureBudget`'s concurrent exchanges, all
  in use) recorded a whole hash but `Complete: false`, so
  `diagnostics.FingerprintLink` could not match it to the other end of the
  same forward. A fingerprint whose hash missed bytes (the handler stopped
  reading, the read failed, the body was cut off) is still incomplete.
  `Event.BodyComplete` is unchanged: it still says whether the body itself
  was kept.
- It applies wherever a fingerprint is recorded: on an observed request and
  its answer, on a forwarded request (`diagnostics.ObserveTransport`), and in
  `diagnostics.IngressFingerprint`, which the gateway stamps on its
  `leg.sealed` and `leg.failed` records. The gateway observes its own ingress
  with the package's default budget (8 concurrent exchanges a process), so a
  gateway past that many concurrent requests is the one this changes.

## Where a leg's time went, and why its answer was not authorized (v0.61.0)

- **Additive:** the access line of a leg from the network carries `stages`
  (`diagnostics.AccessStages`): the milliseconds spent unwrapping the leg,
  reading the participant's own system, forwarding the operation to it,
  validating synchronously, sealing and authorizing the answer, in the pend
  ledger, and writing the answer. Before, it carried the total and one
  `backend` call, the forward replacing the read before it. The stages do not
  overlap and sum to at most `latencyMs`. No metric dimension changes.
- **Additive:** when the answer to a leg (the participant's system's, or the
  gateway's own refusal) cannot be authorized, the access line's
  `answerError` names why
  (`cancelled`, `timeout`, `auth`, `unreachable`, `other`;
  `engine.AnswerErrorClasses`), and the gateway logs one line naming the
  class and the leg's id. Before, nothing said why. The answer to the Hub is
  unchanged: `502 authorization failed`.
- **Additive:** a conformance finding from a check that called the validator
  carries `validatorMs`, the time its `$validate` calls took, every line tried
  together, and each entry of its `lines` carries `ms`, that line's own call's
  time. Each is rounded down to whole milliseconds on its own and left out
  when that is 0, so the lines' `ms` need not add up to `validatorMs`. At
  `observe` they are the only record of a deferred check's time.
  Likewise a `crd.embedded.validated` observation carries `ms`, its
  `$validate` call's time.
- **Go API (additive):** `engine.ExchangeRecord.Stages` (`engine.LegStages`)
  and `engine.ExchangeRecord.AnswerError`, `engine.AnswerErrorClasses`;
  `engine.ConformanceFinding.ValidatorMs`, `engine.LineVerdictSummary.Ms` (a
  `LineVerdictSummary` literal without field names no longer compiles: name
  its fields);
  `diagnostics.AccessLine.Stages` (`diagnostics.AccessStages`) and
  `diagnostics.AccessLine.AnswerError`.

## The coverage read through the request's fhirServer is carried (v0.61.0)

- **Behavior change in v0.61.0 (on by default; not an enrichment opt-in):** when
  a provider's gateway routes a CDS Hooks request by the coverage it read
  through the request's own `fhirServer` (the request carries no
  `prefetch.coverage` key, the system of record names no patient for the
  member, and `CDS_FHIR_SERVER_READ` is not `off`), it carries that coverage as
  `prefetch.coverage`, creating `prefetch` when the request has none. This is a
  new registered edit, E-07 (`cds-callback-coverage-carry`), on the
  `crd-order-dispatch` and `crd-order-select` requests a provider's gateway
  carries. It compensates for E-01: with `fhirServer` and `fhirAuthorization`
  removed, the payer cannot read that coverage itself, and a payer that needs
  it (the Da Vinci reference payer answers `400` without one) can now decide.
  In v0.60.0 nothing either read returned was carried.
- The value is a `searchset` the gateway writes (as for the system-of-record
  fill, E-02): a `match` entry for each Coverage routing chose (the active ones,
  else all of them), in the server's order, and an `include` entry for the
  payor Organization routing resolved for each of them (by routing's own rule:
  the first payor, read only when it carries no identifier of its own), whether
  the server's search returned it (resolved by `fullUrl` or
  `Organization/<id>`) or the gateway read it
  (`GET {fhirServer}/Organization/<id>`); a second payor, or an Organization
  routing did not resolve, is never included. Each resource is the server's
  bytes exactly; each `fullUrl` is a `urn:uuid:` the gateway assigns, except an
  included Organization that a carried Coverage names by an absolute reference
  on the request's `fhirServer` base (the base compared with the scheme and
  host lowercased, the default port dropped and a trailing slash trimmed):
  its `fullUrl` is that reference, exactly as the Coverage writes it and
  already in the Coverage's own bytes, so the reference resolves in the
  `searchset`. Each included record has at most one such reference: a search
  entry answers an absolute reference only when its `fullUrl` is that
  reference, and the Organization read only the reference written on the
  `fhirServer` base itself, so two chosen Coverages writing an Organization's
  address differently each resolve their own record, and both records are
  carried, each with the reference that resolved it. A relative reference
  resolves by type and id either way. `total` is
  the number of Coverages. The records are byte for byte, so any reference a
  record holds (an absolute one on the server included) is carried as written.
  Nothing else of the server's answer is carried: no link, no entry address of
  the server's, no Bundle `id` or `meta`, no
  `OperationOutcome`, no Coverage routing did not choose and no Organization
  only such a Coverage names. What is carried is checked against the request's
  patient again (another patient's record refuses the request `502` at every
  level, as the read already does).
- The request is built once it is routed: a request refused while routing (an
  ambiguous coverage, no payer identifier, an unregistered payer, a refused
  Organization read) carries nothing and is not sent, as before. The rest of the
  request is the EHR's bytes, with `fhirServer` and `fhirAuthorization` removed.
- Unchanged: a `coverage` prefetch key the EHR sends, even `null`, is never
  changed or replaced; with `CDS_FHIR_SERVER_READ=off`, or no `fhirServer`,
  nothing is read or carried and the request is refused `412` as in v0.60.0; a
  coverage read from the system of record is carried only under
  `ENRICH_NATIVE_REQUESTS=true` (E-02); the payor Organization read for a
  coverage the EHR sent is never carried.
- **Payers:** a CDS Hooks request may now arrive with a gateway-written coverage
  `searchset`, recognisable by its `urn:uuid:` entries, where v0.60.0 sent none.
  A payer gateway that maps its payer identity maps it like any other coverage.
  An EHR server whose entry addresses use another base than the `fhirServer`
  URL it hands out may see a payer answer `400` (or `422` from a payer gateway
  that maps its identity) for a Coverage whose absolute payor reference is on
  that other base, where v0.60.0 carried no coverage: that Organization is
  carried under a `urn:uuid:`, which the reference does not resolve.
- **Go API:** `relay.EditCDSCoverageCarry` (`E-07`) is new, and the ownership
  table admits it on the two CRD request transmits a provider's gateway carries.
  `engine.WithFHIRServerTrustForTest` is test support (it panics outside a test
  binary); it is not a stable API.
- **Additive (records and diagnostics):** the registered edits a gateway applies
  to the bytes it transmits on a leg are now named, E-07 among them. The access
  line gains `relayEdits` (`diagnostics.AccessLine.RelayEdits`) and the exchange
  record `engine.ExchangeRecord.Edits`: the edit ids (`E-01` …), in transmit
  order, each once, only ids the registry holds, and only for bytes sent (a
  provider's request to the network, a payer's forward to its own system):
  the receiver answered, with anything (a refusal or an unreadable answer
  included), or the connection failed after the request was written. A request
  never sent names none: refused before it was sent (by routing or by the
  Authorization Framework), a connection that could not be made, or a bearer
  token that could not be obtained. Ids only, never a value an edit removed
  or wrote. A line whose leg carried its message exactly has no `relayEdits` key,
  so it is the v0.60.0 line byte for byte. With diagnostic collection configured,
  the `leg.sealed` event of a provider's request and the `native.request` event
  of a payer's forward carry the ids the request was built with as their `Detail`
  (`diagnostics.RelayEditsDetail`, `{"relayEdits":[…]}`), captured before the
  send: a `leg.sealed` once the request is sealed, before the Authorization
  Framework is asked, and a `native.request` just before the forward. So the
  event can name edits the record does not, for a request then never sent; a
  transmit with no edit has no `Detail`, as before. `engine.RelayEditName` and
  `engine.RelayEditReceivedBy` read the registry: an edit's registered name, and
  the party whose received bytes it changes (a requester's request edit reaches
  the recipient; the payer identity mapping, E-03, reaches no other party). An
  edit made inside a request a gateway builds itself (the supplemental report's
  subject, E-06) is not named: that request is the gateway's own, not a relayed
  one.

## A patient the system of record names by another id, under the opt-in (v0.61.0)

- **Behavior change in v0.61.0 (`ENRICH_NATIVE_REQUESTS=true` only):** when
  the provider's system of record names the patient by an id other than the
  request's member id (`context.patientId` on CDS Hooks, the patient the
  coverage and orders name on `$questionnaire-package`), a CDS Hooks request
  that carries its `patient` but no `prefetch.coverage`, and a
  `$questionnaire-package` request that carries no `coverage` parameter, are
  routed as without the opt-in: by the coverage read from the system of record
  under its own Patient id only to choose the payer (every Coverage, routed on
  the active ones, else the others), fenced to that id alone, so a Coverage it
  returns naming `Patient/<member id>` (another patient there) is refused `502`
  at every level. Nothing is added: no `prefetch.coverage` (E-02), no
  `coverage` parameter (E-04) and, as before, no `referenced` Patient (E-05);
  a value from that system would name the patient by an id the request does
  not use. In v0.60.0 both requests were refused `422` (`system of record names
  the patient differently from context.patientId; supply patient and coverage
  prefetch in the request` on CDS Hooks, `system of record names the patient
  differently from the request; supply the coverage parameter in the request`
  on `$questionnaire-package`), where the same request without the opt-in was
  routed. The opt-in never leaves a member with less to route by than the
  default; a prefetch value it cannot fill is still decided by `strict`, below.
- A CDS Hooks request under the opt-in that leaves out `patient` is still
  refused `422` at `strict` before anything is read (the patient cannot be
  supplied under the request's id) and, below `strict`, sent without it, as in
  v0.60.0; a coverage it also leaves out is then read to route by, as above.
  The refusal's text is now `system of record names the patient differently
  from context.patientId; supply the patient prefetch in the request`; a client
  matching the text up to the semicolon keeps matching. History keys are left
  out with the `not-run` reason `patient named differently in the system of
  record`, unchanged.
- The `$questionnaire-package` refusal `system of record names the patient
  differently from the request; supply the coverage parameter in the request`
  is gone: no request is refused with it.

## A body the capture budget left out says so (v0.61.0)

- **Additive (diagnostics):** an observed exchange's event (`diagnostics.ObserveHTTP`,
  `diagnostics.ObserveTransport`) now says when the capture budget, not the
  body cap, kept its body from being captured whole. Its `Detail` is
  `diagnostics.BodyNotKeptCaptureBudget` (`body not kept: capture budget`)
  when the exchange found no free capture session, so neither its headers nor
  its body were kept, and `diagnostics.BodyPartialCaptureBudget`
  (`body capture partial: capture budget`) when the budget's bytes ran out
  part way, so a prefix was kept. `BodyComplete` is false in both cases, as
  before. A body cut by the body cap, or captured whole, carries no such
  detail. Only a body's loss is named: headers cut short by the budget show
  only as `HeadersComplete` false. An event whose body the queue's retained-body
  limit later cuts keeps the budget's detail rather than `body capture
  partial: retention cap reached`.
- **Go API (additive):** `diagnostics.BodyNotKeptCaptureBudget` and
  `diagnostics.BodyPartialCaptureBudget`.

## The Hub's word on whether a leg was delivered (v0.61.0)

- **Additive:** the access line of a call from a participant's own system
  whose leg the Hub answered with an error carries `hubDelivered`: the value
  of the Hub's `X-SHN-Delivered` header on that answer
  (`engine.HubDeliveredHeader`), which says whether the recipient's gateway
  received the leg:
  - `no`: the Hub refused before forwarding, or the recipient's gateway was
    not reached or refused the leg at its edge;
  - `yes`: the recipient's gateway answered, and its answer was lost on the
    way back (the Hub could not read, verify, decode or audit it);
  - `unknown`: the recipient's gateway may have received it (it answered
    5xx, the connection failed after the request was sent, or it did not
    answer in time).
- The key is absent when the leg drew no error answer from the Hub's route
  handler: for example, the leg was answered, it never reached the Hub, no
  answer came back from the Hub (a timeout, or a connection that failed after
  the request was sent), or the error came from in front of the Hub (no
  `X-SHN-Delivered`, or a value other than these three). The gateway never infers it. When a call makes more than one leg,
  it is the last leg's. A leg from the network never carries it.
- Unchanged: what the caller is answered, the line's `outcome` and
  `refusal`, and the metrics (it is not a metric dimension).
- **Go API (additive):** `engine.ExchangeRecord.HubDelivered` and
  `diagnostics.AccessLine.HubDelivered` (JSON `hubDelivered`, omitted when
  empty).

## Observe checks do not hold the message (v0.60.0)

- **Behavior change in v0.60.0:** at `observe` (the default level), a payload
  check that can only record (`$validate` of a request or answer, and the CRD
  answer's embedded resources) is queued and does not hold the message; its
  finding is written when the validator answers. The answer's bytes and status
  are unchanged. The queue is bounded: a check that finds it full is dropped and
  logged (`gateway: observe check dropped`). `structural` and `strict` still wait
  for every check, because they refuse on it, and a payload this gateway
  translated between IG lines is checked before the answer at every level.
- A payer gateway's checks of the decision ExplanationOfBenefits it builds still
  run before the answer, because whether each decision is written depends on
  them. At `observe` all of one exchange's decision checks share one fixed
  2-second budget; a check the budget does not reach is recorded as unavailable
  and its decision written. At `structural` and `strict` they are not bounded.
- `Gateway.Close` flushes the queue, waiting at most 10 seconds before it cancels
  the validator calls still running (each is recorded as unavailable).
  `WaitObserverCompletion` waits for the checks an operation queued.
- **Access lines:** at `observe`, `findings` carries `"deferred": true` with no
  count (`count` 0, `kinds` left out); `refused` is still carried.
  `AccessFindings.Deferred` and `FindingSummary.Deferred` are new fields; nothing
  is removed. Read a call's findings from its `conformance:` lines.
- **Diagnostic collection:** each finding is also captured as a
  `diagnostics.KindConformanceFinding` event (metadata only, bound to its call
  like the gateway's other events), and at `observe` each exchange is closed by
  one `diagnostics.KindConformanceResult` event with its finding count
  (`truncated` past `diagnostics.FindingEventsPerLeg`, 32, findings captured on
  their own; `incomplete` when a check's finding was not recorded, because it was
  dropped or failed while running).
- `Gateway.WaitObserveChecksForTest` is test support for harnesses that read
  findings; it is not a stable API.

## A coverage read through the request's fhirServer (v0.60.0)

- **Behavior change in v0.60.0 (on by default):** a CDS Hooks request that
  carries no `prefetch.coverage`, for a member the provider's system of record
  does not hold, and that names `fhirServer`, has its coverage read through that
  server, only to choose the payer, instead of being refused. One
  `GET {fhirServer}/Coverage?patient={context.patientId}` (no status filter, no
  `_include`; one page), with the request's `fhirAuthorization` token as a
  Bearer credential when it carries one. It routes on the active Coverages when
  any is active, otherwise on the others when they name one payer (two payers
  among the chosen Coverages are `422 ambiguous coverage for routing`). A
  Coverage whose `status` cannot be read (not a string) counts as not active,
  as on the system-of-record path. When a
  chosen Coverage names its payor only as
  `Organization/<id>` on that server and the answer does not resolve it, one
  more read, `GET {fhirServer}/Organization/<id>`, with the same token and
  checks: at most two reads a request. Before, the gateway never called
  `fhirServer`.
- `CDS_FHIR_SERVER_READ` takes `private` (the default; unset is the same),
  `public` or `off`. `private` reads an `https` server in the participant's own
  network or on the internet: any port at a private address, port 443 at a
  public one, and never an address no mode reads (loopback, link-local with the
  cloud metadata and credential endpoints, `fd00:ec2::254`, `fd00:ec2::23`, `fd20:ce::254`, `100.100.100.200`, unspecified,
  multicast, broadcast, `0.0.0.0/8`, `240.0.0.0/4`, `::/96`, a zoned address,
  or a NAT64 or 6to4 address embedding one). `public` reads only an `https`
  server on port 443 at a public address. `off` is the opt-out: the gateway
  never calls `fhirServer`, and a request with no coverage to route by is
  refused `412` (v0.59.0 answered `422`). Any other value refuses
  to boot, and so does a value other than `off` set without
  `PROVIDER_DAVINCI_INGRESS`; unset needs no ingress. A gateway SHN hosts runs
  `public` (or `off`, if its tenant sets that).
- Nothing either read returns is carried: the request is sent as the EHR sent
  it, with `fhirServer` and `fhirAuthorization` still removed (E-01, unchanged).
  From v0.61.0 the coverage read is carried (E-07; see that section).
- The read is fenced in every mode: an `https` base URL with no query, fragment
  or credentials; the mode's address rules on an address literal, on every
  resolved address and again on the address connected to; no redirects, no
  proxy, verified TLS (1.2 or later); 2 s to connect, 2 s for TLS, one 4 s
  budget for both reads, at most 512 KiB an answer; a Coverage `searchset`
  about the request's patient, and the Organization asked for. Each refusal
  begins `no coverage to route by: ` and names its reason. See
  CONFIGURATION.md, "Reading the coverage through `fhirServer`".
- **Behavior change in v0.60.0: a CRD request the provider gateway cannot
  obtain a coverage to route by for is answered `412`** (CDS Hooks: the service
  could not obtain the data it needs), on the CDS Hooks ingress only. That is
  `no coverage in request or system of record` (a `null` coverage prefetch, or
  none the system of record holds; `422` before), the request for a member the
  system of record does not hold (`422 patient not found in system of record`
  before; now `412 no coverage to route by: send prefetch.coverage or
  fhirServer (this gateway's system of record names no patient for this
  member)` when it names no `fhirServer`, and `412 no coverage to route by: send
  prefetch.coverage (this gateway's system of record names no patient for this
  member, and it does not read fhirServer)` under `off`), and every refusal of
  the read, including no Coverage for the patient and no Organization for the payor
  (`404` or `410`). A Coverage naming another patient and an answer that is
  not the payor Organization are `502` at every enforcement level;
  routing ambiguity stays `422` (two payor Organizations by reference alone,
  `ambiguous coverage for routing`, a payer id no route registers, `no payer
  identifier on member coverage`, which a payor reference to another server, a
  versioned one, or an Organization with no payer identifier also gets); a
  malformed request keeps its `400` or `422`; DTR and PAS never answer a `412`
  of their own. The exchange record records each `412` as the provider
  gateway's refusal, rule `routing`.
- **Changed text in v0.60.0:** a DTR `$questionnaire-package` request for a
  member the system of record does not hold, with no `coverage` parameter, is
  still refused `422`, now with `no coverage to route by: send the coverage
  parameter (this gateway's system of record names no patient for this
  member)`, where it was `patient not found in system of record`. A client
  matching the text exactly should match the new text; `patient not found in
  system of record` is still answered under `ENRICH_NATIVE_REQUESTS=true` at
  `strict` when the system of record names the member's Patient but returns no
  such Patient.
- Each read is recorded as its own `prefetch.obtained` event with key
  `coverage` and `source` `fhirServer` (its path and query, never the host);
  every other `prefetch.obtained` event keeps `source` `system-of-record`.

## A CRD request with no Coverage at a payer that maps its identity (v0.60.0)

- **Behavior change in v0.60.0:** at a payer gateway running payer backend
  identity mapping (`PAYER_DAVINCI_PAYOR_OWN` with `PAYER_DAVINCI_PAYOR_BACKEND`),
  a CDS Hooks request (`order-select`, `order-sign`, `order-dispatch`) that
  carries no Coverage at all has no payor to map: it is forwarded to the
  payer's own system exactly as it arrived, and that system answers it. Such a
  request has a `prefetch`, or `prefetch.coverage`, that is absent or `null`,
  or a `prefetch.coverage` Bundle whose `entry` is absent, `null`, or holds
  only entries whose `resource` is an `OperationOutcome`; and no
  `"resourceType": "Coverage"` object anywhere else in the request (another
  prefetch member, `context`, a nested Bundle, a contained resource), the
  `resourceType` member matched without regard to case in its name and its
  value, and a `prefetch`, `coverage` or `entry` member named in another case
  counting as present. v0.59.0
  and earlier refused it `400 payer backend identity mapping: inbound Coverage
  carries no resolvable payor identifier (…)`. A provider gateway sends such a
  request when it routes by a Coverage it read only to choose the payer
  (above), and carries nothing it read (from v0.61.0, a coverage read through
  `fhirServer` is carried, E-07).
- **Unchanged:** a Coverage whose payor cannot be read, a `prefetch` or
  `prefetch.coverage` that is present but not a JSON object, a coverage Bundle
  with any other entry, and a request whose only Coverage is outside
  `prefetch.coverage` are refused with that `400`; a Coverage naming another
  payer with `400 … does not match …`; Coverages naming two payers and an
  unresolved payor reference with `422`; a Coverage naming the payer is
  re-stamped as before. The payer's own level still decides: an `order-select`
  or `order-sign` request whose coverage beneficiary cannot be read is the
  request's own shape, refused at `structural` and `strict` and carried below.
  A DTR request with no coverage parameter was already forwarded as it arrived;
  a PAS Bundle with no Coverage is still refused.

## An Authorization Framework that does not answer (v0.60.0)

- **Behavior change in v0.60.0:** when the Authorization Framework gives a
  request leg no answer (the connection to `POST {authz}/authorize` is refused,
  reset or closed, or fails some other way before any response; no answer
  within the client timeout; or a `503` or `504`, which the Framework never
  answers itself, from a proxy or load balancer in front of it), the
  originating gateway answers its own `503`, uncacheable:
  `{"error":"the authorization service could not be reached, so this leg was not sent to the payer"}`
  (an `OperationOutcome` with issue code `transient` on the FHIR operation
  routes). Before, it was `502 {"error":"authorization failed"}`. The leg is
  not sent to the Hub. The exchange record's outcome is `unreachable`, with no
  refusing party, and `LegMetric` counts the leg `unreachable`, not `failed`.
- The gateway makes the call once more, with a fresh holder assertion (the
  Framework accepts each assertion once), only when the first attempt failed
  with a refused, reset or closed connection before its request was written.
  After the write the Framework may already have decided and recorded its
  decision, so that call is not repeated.
- **Unchanged:** a `403` from the Framework is `403 authorization denied`
  (`LegMetric` `denied`); any other status from it, or an answer the gateway
  cannot read, is `502 authorization failed` (`failed`). Neither is retried.
  A payer gateway signing its answer's leg gets the same single retry; a
  failure there is still its `502 authorization failed` to the Hub.

## The PAS payor reference (v0.60.0)

- **Behavior change in v0.60.0:** the Da Vinci ingress (`Claim/$submit`,
  `Claim/$inquire`) resolves the first Coverage's `payor` reference among the
  Bundle's entries. An absolute reference (a URL, or a `urn:uuid`) names the
  entry whose `fullUrl` equals it, as FHIR resolves it in a Bundle, and a
  relative `Organization/<id>` names the entry with that type and id,
  whatever its `fullUrl`. Before, only the relative form resolved, so a Bundle
  referencing its payor Organization by `fullUrl` was refused
  `422 no payer identifier on member coverage`; it now routes. A reference
  several entries answer routes when every one is an Organization naming the
  same payer identifier (a Bundle that repeats its payor, as before); when
  they name different payers, or one names none, it is refused, where before
  the first one was taken when it named a payer. A reference no entry
  answers is still refused:
  the gateway never reads the payor from outside the Bundle. A payer
  gateway's identity mapping matches payor and insurer references the same
  way, and still refuses a reference several entries answer, as before.
- The `no payer identifier on member coverage` refusal on these routes now
  adds, after `: `, which part failed, when the gateway can tell (an
  unreadable body or Coverage, or a payor Organization that carries an
  identifier with both a system and a value but cannot otherwise be read, such
  as one with a non-string `id`, keeps the bare text). It echoes nothing the
  request carried.
  A client matching the text exactly should match its prefix. The reasons (the
  first is seen on `$inquire`: a `$submit` Bundle with no Coverage is refused
  `400 PAS bundle missing Coverage.beneficiary` before routing):
  - `the Bundle carries no Coverage`
  - `the Coverage names no payor`
  - `Coverage.payor carries neither a reference nor an identifier with both a system and a value`
  - `Coverage.payor names a contained resource the Coverage does not contain`
  - `Coverage.payor matches more than one entry of the Bundle, and they do not name one payer`
  - `Coverage.payor is an absolute reference that is no entry's fullUrl: the payor Organization must be an entry of the Bundle`
  - `Coverage.payor is a relative reference that matches no entry of the Bundle: the payor Organization must be an entry of the Bundle`
  - `Coverage.payor references a resource that is not an Organization`
  - `the contained payor Organization carries no identifier with both a system and a value, such as a NAIC code or payer id`
  - `the payor Organization in the Bundle carries no identifier with both a system and a value, such as a NAIC code or payer id`

## The CRD and DTR payor reference (v0.60.0)

- **Behavior change in v0.60.0:** the CDS Hooks and
  `Questionnaire/$questionnaire-package` ingresses resolve every Coverage
  `payor` reference among the resources the request carries (every prefetch
  value, or every resource parameter, and the entries of each that is a
  Bundle) by the PAS rule: an absolute reference (a URL, or a `urn:uuid`)
  names the Bundle entry whose `fullUrl` equals it, and a relative
  `Organization/<id>` names the resource with that type and id. Before, an
  absolute reference resolved only to an entry of the coverage value itself
  (a Bundle of Coverages carrying its payor), so one naming another prefetch
  value's or parameter's entry was refused `422 no payer identifier on member
  coverage` (or, for a coverage read from the system of record or through
  `fhirServer`, looked up there); it now routes on the request's own
  Organization.
- A reference several of those resources answer routes when every one is an
  Organization naming the same payer identifier (the same Organization under
  two prefetch keys, as before). When they name different payers, or one
  names none, the request is refused at every level with `422 no payer
  identifier on member coverage: Coverage.payor matches more than one
  resource of the request, and they do not name one payer`, and the payor is
  never read from the system of record or `fhirServer` instead. Before, the
  first one was taken: the coverage value's own entry, then the first in key
  (CRD) or parameter (DTR) order.
- A CDS Hooks coverage value is read by its exact member names: a value whose
  `resourceType`, `entry` or an entry's `resource` (or that resource's
  `resourceType`) is written in another case holds no Coverage to route by,
  and neither does a value that is neither a Coverage nor a Bundle. Such a
  request is refused `422 no payer identifier on member coverage` (at
  `strict`, a `resourceType` or an entry's `resource` written in another case
  is refused first, `403`). Before, these
  members were read in any case, and a value with a `payor` but no
  `resourceType` was routed.
- For a coverage the system of record supplied, the records its Coverage
  search returned are resolved among together with the request's resources,
  and a disagreement among them is refused with `… Coverage.payor matches more
  than one resource of the request and the system of record's Coverage search,
  and they do not name one payer`. Several Coverages a DTR search returns are
  checked for one payer the same way, refused as before with `422 ambiguous
  coverage for routing: …` when they do not name one.
- A DTR request with no coverage, routed by the system of record's Coverage
  without `ENRICH_NATIVE_REQUESTS`, resolves that Coverage's payor reference
  among the request's resources and the records the search included, then in
  the system of record, as it does under the opt-in. Before, it was looked up
  only among the request's own resources and refused `422 no payer identifier
  on member coverage`. A reference nothing answers is resolved as before.
- A client matching these refusals' text exactly should match its prefix.

## CDS Hooks prefetch templates (v0.60.0)

- **Behavior change in v0.60.0:** the CRD discovery's prefetch templates
  (`GET /cds-services`, every service) are the Da Vinci reference payer's
  order-sign templates: `coverage` is
  `Coverage?patient={{context.patientId}}&status=active`, `serviceHistory`
  `ServiceRequest?patient={{context.patientId}}&status=active,completed`,
  `deviceHistory`
  `DeviceRequest?patient={{context.patientId}}&status=active,on-hold,completed`,
  `medicationHistory`
  `MedicationRequest?patient={{context.patientId}}&status=active,completed`
  and `questionnaireResponses`
  `QuestionnaireResponse?patient={{context.patientId}}&status=completed`;
  `patient` is unchanged (`Patient/{{context.patientId}}`). Before, each named
  the patient `Patient/{{context.patientId}}`, had no status filter, and the
  coverage and device templates asked for `_include=Coverage:payor` and
  `_include=DeviceRequest:performer`. CDS Hooks 2.0 does not list `_include`
  among the query features a client supports, so an EHR that left out a key it
  could not fulfil can now send it. What the payer receives from an EHR that
  fulfils the templates is only its active coverage and its active or completed
  orders (active, on hold or completed device orders; completed
  questionnaire responses), without the payor Organization or the device
  performer unless the EHR adds them.
- The gateway's own search of its participant's system of record for the same
  values (the fill under `ENRICH_NATIVE_REQUESTS=true`, including the
  `$questionnaire-package` Coverage it appends, and the history values of a CRD
  request it originates) uses the same status filter, read from the same
  table, and keeps its includes: a value it reads is carried to the payer,
  which cannot fetch the payor Organization or a device order's performer
  itself once `fhirServer` is removed. The query is
  `<type>?patient=Patient/<id>&status=<codes>` (with
  `&_include=Coverage:payor` or `&_include=DeviceRequest:performer`). A filled
  value is what the system of record answers that search, so a server that
  applies the filter no longer returns a record the template excludes (a
  cancelled coverage, a draft or cancelled order, an in-progress questionnaire
  response); the gateway does not filter the answer again by status. A member
  with no active Coverage has `null` filled coverage (and no `coverage`
  parameter is appended to a `$questionnaire-package` request); the request
  is still routed, by the routing read below, as without the opt-in. So is a
  request whose system of record cannot answer the filtered search: the
  filled coverage is left out and the routing read chooses the payer.
- The coverage the gateway chooses a payer by is the one exception on the
  filter, the same everywhere: a CDS Hooks or `$questionnaire-package` request
  that carries none (read only to route by, not added; under the opt-in, read
  when the filled search finds no Coverage or cannot be answered, and
  otherwise the filled search routed by the same rule), a CRD request the
  gateway originates (its own request, nothing filled into a partner's
  message) and the inquiry about a pended prior authorization it submitted. It reads every Coverage
  (`Coverage?patient=Patient/<id>&_include=Coverage:payor`) and routes on the
  active ones when any is active, so a stale cancelled coverage naming another
  payer no longer makes routing ambiguous (before, every Coverage counted, and
  two payers was a `422`); when none is active, on the others, provided they
  name one payer (`422 ambiguous coverage for routing` otherwise), so the
  payer of a coverage no longer in force is still the one that answers. An
  originated request carries the Coverages it is routed by, with their payors
  (a payor only a Coverage not chosen names is left out), and its
  `$questionnaire-package` and PAS legs, and an inquiry about a pended PAS
  submission, name the same coverage (before, every Coverage counted for both,
  so a stale one at another payer refused them `422 ambiguous coverage for
  routing`, and a cancelled one listed first was the one they named).
- A coverage the EHR itself sent that names its payor Organization by
  reference alone, which the request does not resolve (what an EHR fulfilling
  the coverage template exactly sends), has that Organization read only to
  choose the payer; nothing is added to or changed in what is carried.
  `Organization/<id>` is an id on the EHR's server, so a CDS Hooks request
  reads it where that server is: when the request names no `fhirServer`, or
  one at the system of record's own FHIR base (compared with the scheme and
  host lowercased, the default port dropped and a trailing slash trimmed),
  from the system of record when that system names the patient by
  `context.patientId`, otherwise (or when that system holds no such
  Organization) once through that `fhirServer`; when the request's
  `fhirServer` is at another base, only once through it, never from the
  system of record. The read through `fhirServer` uses its
  `fhirAuthorization` token, within the fhirServer read's checks and budget,
  and not with `CDS_FHIR_SERVER_READ=off`. It is recorded as a
  `prefetch.obtained` event with key `coverage`, `source` `fhirServer` and
  `reason` `payor Organization of the coverage the EHR sent` (followed by the
  read's reason when refused), and logged as that read. Its refusals keep the
  fhirServer read's statuses (`412` for none there or a refused token, `502`
  for an answer that is not the Organization), with the read's reason after
  `no payer identifier on member coverage: ` instead of `no coverage to route
  by: `, since the request carried a coverage (for example `412 no payer
  identifier on member coverage: fhirServer holds no Organization for the
  coverage's payor`). A failed read of the Organization in the system of
  record is the system-of-record failure (`503 system of record
  unavailable`, or `502` for an answer it cannot read), and `fhirServer` is
  then not read. A `$questionnaire-package`
  request, which names no `fhirServer`, reads it only from the system of
  record, when that system names the patient by the request's member id; a
  system that cannot name the patient counts as one that does not hold it,
  so that request is refused `422` with the reason and remedy below, as a CDS Hooks
  request naming no `fhirServer` is. A reference written on another server,
  versioned, with a fragment, a leading slash or a dot segment is never read.
  Before, such a request was
  refused `422 no payer identifier on member coverage`, except a
  `$questionnaire-package` request the gateway edited (under
  `ENRICH_NATIVE_REQUESTS`, its Patient appended), whose payor reference,
  written any way, was read from the system of record: a reference written
  any way but `Organization/<id>` (versioned, with a fragment or a query,
  for example) is now refused there as everywhere (the default refused it
  already). It still is refused when
  nothing can read the payor, now in the form of the PAS refusals above:
  the prefix, `: ` and the reason, and only for a payor nothing could
  resolve (not the request, the system of record or the `fhirServer` read)
  the remedy after the reason. The message keeps its prefix, so a matcher on
  it still matches. The remedy is added only for a reference to an
  Organization, and is the one that resolves that reference; an unresolved
  payor of another kind (a RelatedPerson, a Patient) keeps the bare refusal,
  and so, in v0.60.0, does a resolved payor Organization that carries no
  payer identifier (v0.61.0 gives its reason, above). Every other refusal of
  the payor read is one of these texts:
  - `no payer identifier on member coverage: Coverage.payor is a reference to an Organization the gateway could not read; send the payor Organization with the coverage, or a payor identifier`
    (`422`; CDS Hooks and `$questionnaire-package`; a reference written
    `Organization/<id>`, which the Organization sent with the coverage
    resolves)
  - `no payer identifier on member coverage: Coverage.payor is a reference to an Organization the gateway could not resolve; send the payor Organization as a Bundle entry whose fullUrl is that reference, or a payor identifier`
    (`422`; CDS Hooks and `$questionnaire-package`; an absolute reference
    that a Bundle entry's `fullUrl` can be, with no `/_history/`, query,
    fragment or dot segment, which an entry with that `fullUrl` of a Bundle
    the request carries resolves)
  - `no payer identifier on member coverage: Coverage.payor is a reference to an Organization the gateway does not read; send a payor identifier with the coverage`
    (`422`; CDS Hooks and `$questionnaire-package`; any other reference to an
    Organization: versioned, with a fragment, a leading slash or a dot
    segment)
  - `no payer identifier on member coverage: the request's coverages name more than one payor Organization by reference alone`
    (`422`; CDS Hooks, two different Organizations by reference alone left
    for the `fhirServer` read)
  - on CDS Hooks, a refused `fhirServer` read of the payor Organization, `412`
    except the last, which is `502`:
    - `no payer identifier on member coverage: fhirServer is not an absolute base URL (no query or fragment)`
    - `no payer identifier on member coverage: fhirServer must be https`
    - `no payer identifier on member coverage: fhirServer must not carry credentials`
    - `no payer identifier on member coverage: fhirAuthorization is not a bearer token`
    - `no payer identifier on member coverage: fhirServer's address is one a gateway never reads (loopback, link-local, metadata or reserved)`
    - `no payer identifier on member coverage: fhirServer at a public address must use port 443`
    - `no payer identifier on member coverage: fhirServer must use port 443`
    - `no payer identifier on member coverage: fhirServer's address is not public`
    - `no payer identifier on member coverage: fhirServer's host did not resolve`
    - `no payer identifier on member coverage: fhirServer redirected; redirects are not followed`
    - `no payer identifier on member coverage: fhirServer's TLS could not be verified`
    - `no payer identifier on member coverage: fhirServer could not be reached`
    - `no payer identifier on member coverage: fhirServer did not answer in time`
    - `no payer identifier on member coverage: fhirServer's answer exceeds 512 KiB`
    - `no payer identifier on member coverage: fhirServer refused the fhirAuthorization token`
    - `no payer identifier on member coverage: fhirServer answered with an error`
    - `no payer identifier on member coverage: fhirServer holds no Organization for the coverage's payor`
    - `no payer identifier on member coverage: fhirServer's answer is not the payor Organization`
  In v0.60.0 a resolved payor Organization that carries no payer identifier
  keeps the bare `422 no payer identifier on member coverage`; v0.61.0 gives
  its reason (above).
- Under the earlier templates `_include=Coverage:payor` brought the
  Organization with the coverage, so such a request was routed with no read;
  an EHR that fulfils the templates exactly is now refused when neither the
  system of record nor the `fhirServer` read resolves the payor. A payor
  identifier avoids that, and so does the payor Organization sent with the
  coverage where its reference resolves: beside it for `Organization/<id>`,
  or as an entry of a Bundle the request carries whose `fullUrl` is the
  absolute reference.
- **Unchanged:** the gateway's search for a gateway-originated order (a draft
  order), the Coverage read for eligibility (UC-01) and on the payer side, and
  a facility's clinical data search are not narrowed by status.
- **Breaking (Go API):** `engine.SearchDateRange.AnyOf` is a slice, so
  `SearchDateRange` is no longer comparable: code that compares two values
  with `==` or keys a map by one does not build. Compare the fields instead,
  `AnyOf` with `slices.Equal`. A narrowing with
  `AnyOf` set is a token filter (`Param=a,b`, any of the codes) that
  `engine.SoRSearchQuery` writes after the patient and any date range and
  before the include; a code holding a character a query or token list gives a
  meaning to is refused (`SearchMalformed`). A connector that sends
  `engine.SoRSearchQuery`'s query (the built-in FHIR connector does) needs no
  change; one that builds its own query must apply it.
- **Go API (additive):** `engine.SystemOfRecordFHIRBase`, an optional
  connector interface: `FHIRBase()` names the FHIR base the connector reads,
  compared with a CDS Hooks request's `fhirServer` as above (`fhirsor.SoR`
  implements it with its configured base). A connector that does not implement it is never at the
  same base: a sent payor is then read in its system of record only for a
  request naming no `fhirServer`.

## The payer system's deadline (v0.59.0)

- **Behavior change in v0.59.0:** a payer gateway waits for its participant's
  system at most `PAYER_DAVINCI_BACKEND_TIMEOUT` (25 s by default), counted
  from the leg's arrival at the gateway, on each operation it forwards: under
  the requester's 30 s leg budget. A system slower than that is answered to
  the requester as the gateway's own framed `504` (the system's timeout; the
  message says whether the request was sent and may have been acted on),
  where before the requester's own gateway's hub-leg timeout ran out first.
  The access line records the call as `timeout` and the exchange as
  `upstream-error`, so it counts in `BackendError`. The gateway logs one line
  for it:

  `gateway: upstream payer <leg label> call timed out after <deadline>, this gateway's deadline for its system: answered 504 (host <host>, leg <leg>, correlation <id>, request written: yes|no)`

  If the gateway's own work before the call used the whole deadline, it does
  not send the operation to its system. The access line records the exchange
  as `other` and no call of the forwarded operation; if a read ran before it,
  such as the member's lookup or the CDS service listing, the last one is
  still its `backend`. The gateway answers its own `504` saying the payer's
  system did not receive the request.

- **Upgrade effect:** a payer system that answers between the deadline (25 s)
  and the requester's leg budget (30 s) could get its answer through before;
  from v0.59.0 it gets the gateway's `504`. For a system that needs longer,
  raise `PAYER_DAVINCI_BACKEND_TIMEOUT`, up to `28s`.
- **Additive setting:** `PAYER_DAVINCI_BACKEND_TIMEOUT`, a duration from `1s`
  to `28s`; any other value refuses the boot. Go API:
  `engine.WithBackendDeadline(d)`; without it the responder sets no deadline
  of its own, as before.

## A payer's declaration follows its own system (v0.59.0)

- **Behavior change in v0.59.0:** a payer gateway that forwards to its own
  system (`PAYER_DAVINCI_BASE_URL`), with that system's versions declared
  (`PAYER_DAVINCI_CONTRACT_VERSIONS`) and `SHN_CONTRACT_VERSIONS` unset, no
  longer declares the build default. It declares its system's `pa.crd`,
  `pa.dtr` and `pa.pas` lines, plus `pa.pdex@2.1`, which it answers itself,
  and logs:

  `gateway: declaring <set>, derived from PAYER_DAVINCI_CONTRACT_VERSIONS (SHN_CONTRACT_VERSIONS is unset); the registry entry peers select this gateway against must declare the same set`

  Before, it declared the build default and refused (FR-G48) every leg whose
  contract shares no line with its system, so a system on another line was
  unreachable. An explicit `SHN_CONTRACT_VERSIONS` still wins.
- **Upgrade effect:** such a payer's declared set can change. Its registry
  entry must declare the new set (CONFIGURATION.md, "Opting a line in",
  step 3), and a derived `2.1` or `2.2` line needs its validator lane
  (`FHIR_VALIDATE_URL_<line>`), exactly as a declared one does.
- **Breaking (configuration):** these now refuse to boot, naming what to set:
  - a payer forwarding to its own system whose declaration, set or derived,
    has no `pa.crd`, `pa.dtr` or `pa.pas` line (for example
    `SHN_CONTRACT_VERSIONS=pa.pdex@2.1`);
  - with `SHN_CONTRACT_VERSIONS` unset, a `PAYER_DAVINCI_CONTRACT_VERSIONS`
    that names no `pa.crd`, `pa.dtr` or `pa.pas` line, or one this build
    cannot exchange;
  - with `SHN_CONTRACT_VERSIONS` unset, a derived line with no validator lane.
- **Go API (additive):** `engine.DeriveDeclaredContractVersions(system)` (the
  set such a payer declares) and `engine.RequireForwardedContractLine(declared)`
  (the refusal above).

## Go API notes before v1.0.0

Before v1.0.0, `STABILITY.md` named Go packages partners could depend on across
minor versions. The Go APIs are SHN-internal ([`STABILITY.md`](STABILITY.md),
"Go APIs are SHN-internal"); what earlier releases said is kept here as a
record.

### Supported seams

Partners may depend on the following packages across minor versions (breaking
changes will be noted in the changelog):

| Package | Description |
|---|---|
| `engine` | Leg-processing core — the `Config`, `Engine`, and `Handler` types; `SystemOfRecord` and `Store` connector interfaces (`shnsdk.Adjudicator` is the SDK-level decision interface — see below) |
| `app` | Config-only gateway runner — `app.Run` and `app.Handler`/`app.HandlerWithClock` for embedding |
| `connectors/fhirsor` | FHIR-backed `SystemOfRecord` connector |
| `connectors/pgstore` | Postgres-backed `Store` connector |
| `connectors/scaffold` | Runnable `SystemOfRecord` skeleton for custom / legacy backends |
| `connectors/smartauth` | SMART Backend Services HTTP client for FHIR SoR authentication |

`engine.Config.Adjudicator` (`shnsdk.Adjudicator`) is **declared for source
compatibility but no longer consumed by the engine** since the v0.39.0 payer
retirement (its breaking entry below); setting it alone does nothing. The
supported custom-adjudication paths are (1) the **standalone `shnsdk.Responder`**,
which drives the same `shnsdk.Adjudicator` interface outside the gateway (see the
SDK's PREVIEW guide §3c; `crd-order-dispatch` is not currently served), and
(2) **native-forward** to your own Da Vinci endpoint (`PAYER_DAVINCI_*`).
In-gateway injection — a `LegResponder` on `Config.Responder` — remains an
internal 0.x seam: do not depend on it (see below).

**Additive native population diagnostics (FR-G23).**
`engine.NewNativePopulator(client, url)` retains its exact two-argument function
type and behavior. `engine.NewNativePopulatorWithFailureObserver(client, url,
observer)` adds an optional immutable callback; the old constructor delegates with
nil. `engine.PopulateFailure` has only `Stage`, `Reason`, and `Status` with JSON
names `stage`, `reason`, and `status`. The app adds `version: 1` when formatting
its fixed-field output record (see the README troubleshooting table).

Callbacks run synchronously, once per upstream failure, and may run concurrently
for separate calls. They must return promptly and be safe for concurrent use.
There is no mutable setter, background delivery, payload retention, or callback
error return. A nil callback disables diagnostic delivery and formatting. Subject
and canonical refusals keep their distinct behavior and produce no upstream record.

`connectors/smartauth.IsTokenAcquisitionError(err)` recognizes only failures
marked at the bearer transport's token acquisition boundary, through wrapped
errors. Existing error text and the immediate unwrap target are preserved;
resource-request errors with similar text remain unmarked. This does not change
token cache, refresh, credentials, timeout, or retry behavior.

`connectors/smartauth.WithTokenAcquisitionObservation(ctx)` returns a derived
context and a `*TokenAcquisitionObservation` with a read-only `Failed()` method.
Use one fresh handle per `http.Client.Do`; its zero value is unmarked and it must
not be copied after use. The handle records only an actual token acquisition
failure returned by the bearer transport, never an acquisition in progress or a
timeout alone. It retains no error or payload and can be read concurrently.

Native population creates fresh evidence for every request, even with a nil
callback, and shadows any inherited caller observation. The derived context
preserves values, cancellation and deadlines. This request-local evidence keeps
the acquisition boundary available when an outer client timeout replaces the
returned error chain; resource timeouts remain transport failures. No client-wide
or global failure state is introduced.

**Breaking in v0.39.0** (payer wiring):

- `engine.New` returns `(*Gateway, error)`. It errors — rather than starting — for the two
  conditions a deployment can hit with otherwise-valid config: a `role=payer` gateway with
  no content occupant, and an unusable ingress client registration.
- A `role=payer` gateway REQUIRES `engine.Config.Responder` (from the published binary:
  `PAYER_DAVINCI_BASE_URL`). The engine no longer synthesizes an in-process payer from
  `Config.Adjudicator`; a payer with no occupant fails closed at boot rather than answering
  Da Vinci legs out of the gateway itself.
- Every role REQUIRES a `SystemOfRecord` (from the published binary: `FHIR_DATA_URL`). The
  in-process persona stub (`engine.StubHolderData`) is gone. Its Store half survives as
  `engine.NewMemStore` — the in-memory `Store` default, carrying no persona content.

**Breaking in v0.39.0** (wire behaviour — new refusal class):

- **The gateway now enforces the FR-16 / FR-27 attestation requirements at the inbound
  gate, before dispatch, and answers `403`.** This runs on all three PAS entrances — the
  payer inbound `pas-claim` and `pas-claim-update` legs, and the provider-facing Da Vinci
  ingress. No earlier gateway inspected attestations on the wire, so **every refusal in this
  class is new**: traffic a v0.38.x gateway forwarded to the occupant can now be stopped at
  the door, and the occupant never sees it.

  A `QuestionnaireResponse` item that declares itself manually entered (the DTR
  information-origin extension with `source="manual"`) and names a `Practitioner` author
  must carry a complete clinician attestation: `npi`, `text`, and `date`, each present and
  non-empty. One naming a `Patient` author must carry a complete
  `questionnaireresponse-signature`: a signature `type` code, `when`, a `who` carrying a
  non-empty `reference` OR an `identifier` with a non-empty `value` (`system` optional —
  both of FHIR R4's legal `Signature.who` forms are accepted), and `data`. Whitespace-only
  counts as empty. A system-sourced item — one with no manual-source
  marker at all — is untouched and requires no attestation. The refusal names the failing
  requirement, the item's `linkId`, and the specific field that is absent or empty.

  `Config.Adjudicator` is unaffected in shape; what changes is that a nonconformant item is
  refused before any adjudication runs, rather than being handed to it.

**Breaking in v0.52.0** (wire behaviour — a timed-out Hub leg answers `504`):

- An originating gateway whose Hub leg produces no answer within its HTTP client's
  timeout (`engine.Config.Client.Timeout`; 30 seconds in the published binary) no longer
  reports it as `502 {"error":"hub routing failed"}`. The caller receives `504` with
  `error` set to `no answer on the hub leg within 30s (hub leg timeout)` — the number
  is the client's own timeout, applied by the gateway as its own deadline on the leg;
  `hub leg timed out` with no number when the caller's request deadline ended the wait
  first — and the FHIR operation routes
  carry it as an `OperationOutcome` with issue code `timeout`. A caller that matched the
  generic `502` for a timed-out leg now sees the `504`. `LegMetric` outcomes are unchanged:
  a timed-out leg is still `unreachable`. Every other Hub-leg transport fault keeps the
  generic `502`.

**Breaking in v0.54.0** (wire behaviour — the outcome behind the Hub is reported, not `502 hub routing failed`):

- An originating gateway no longer reports every failure behind the Hub as
  `502 {"error":"hub routing failed"}`, which now means only that the Hub could not be
  reached. Instead:
  - the Hub's own refusal reads `hub refused the exchange: <reason>`: `409` for a replayed
    envelope, `502` for every other Hub refusal;
  - an Authorization Framework denial is `403 authorization denied`;
  - a recipient gateway's edge refusal is `502 the recipient's gateway refused the exchange
    (<status>)`;
  - a leg the recipient may have received or answered is a `502` that says so and asks the
    caller to check the outcome before resending.
- A timed-out Hub leg whose request had already been sent adds `; the recipient may have
  received this request: check its outcome before resending` to the `504` text.
- A payer gateway's own failure after the leg is authenticated (its system not reached,
  or reached with no usable answer; a system-of-record read that failed; a validator it
  cannot reach) is framed as its answer, so the requester reads that status and message.
  On a PAS submit or update, every refusal it makes after its payer's system answered
  adds `the payer's system received and answered this request: check its outcome before
  resending`.
- `LegMetric`: a framed counterpart failure is `answered`, not `failed`. The counterpart
  reports it, and it no longer counts toward the requester's leg errors.
- The Hub (`POST /route`) marks every error `X-SHN-Delivered: no | yes | unknown`.

**Breaking in v0.60.0** (`Store` connectors: an inquiry answer decides only the claim it names):

- `engine.PendLedger.LookupPended` is `LookupPended(requesterHolder string, k engine.PendKeys,
  about []engine.PendKeyRef) (engine.PendMatch, error)` instead of returning
  `(subjectPCI, corrID string, found, ambiguous bool, err error)`. `PendMatch` carries the
  authorization when its `Verdict` is `engine.PendMatchFound`, and otherwise why none was
  named: `PendMatchNoStrongKey`, `PendMatchNone`, `PendMatchAmbiguous`,
  `PendMatchDisagrees` (with the disagreeing key `Kind`) or `PendMatchRequesterKeyOnly`.
- A lookup now **searches by the strong keys only**, the payer's own ClaimResponse
  identifier and its preAuthRef (`engine.StrongPendProbe`). A request identifier or an item
  trace number no longer finds an authorization on its own: reused example claims share
  them, and matching on one recorded one claim's decision on another. The one authorization
  a strong key finds must agree with every key the answer states, of each kind it holds
  (`engine.PendKeysAgree`), except that a match by the payer's preAuthRef does not require the
  ClaimResponse identifier to agree: a payer may issue a new ClaimResponse for its decision.
  Two authorizations holding one preAuthRef are ambiguous. A ClaimResponse identifier whose
  value is the value of one of an authorization's own request identifiers, whatever system
  it is stated under, is the requester's claim identifier echoed by the payer
  (`engine.EchoedClaimIdentifier`): it never finds that authorization, and when it is all
  that would have, the lookup answers `PendMatchRequesterKeyOnly` and records nothing.
- `about` are the follow-up's own keys (`engine.PendAboutKeys`: its lines' trace numbers and
  authorization numbers). They never search. `PendMatch.About` is true only when the match
  holds every one of them and no other authorization in the requester's namespace holds
  any; only then is a decision's EOB built from the follow-up's own lines. A follow-up with a
  line that states neither has no `about` keys.
- A third-party `PendLedger` backend must, inside one transaction or lock: probe its index
  with `engine.StrongPendProbe(k)` (at most two distinct authorizations), leaving out an
  authorization a ClaimResponse identifier finds only as an echo of its own request
  identifier (and noting that it did); when there is exactly one, read the keys it holds in
  the requester's namespace and the distinct authorizations holding any `about` key (at
  most two); and return `engine.ResolvePendMatch(k, about, candidates, held, aboutHolders,
  echoed)`. Reuse
  `ResolvePendMatch` rather than reimplementing the verdict, so a custom backend answers as
  `MemStore` and `PgStore` do.
- `RecordDecision` is `RecordDecision(subjectPCI, corrID, outcome string, decidedAt time.Time,
  k engine.PendKeys, eob *engine.EOBRecord)`: `k` carries the requester and the decision's
  keys, `k.PreAuthRef` its authorization number. It writes the decision's EOB only when
  `engine.PendEOBWritable` says the decision the ledger keeps after the write is this one: the
  same outcome, dated no earlier. A losing or older decision no longer replaces the kept
  decision's EOB; a later restatement of the kept decision may supply an EOB an earlier answer
  could not, and advances the date the decision is kept by. When the write changes the kept
  outcome and brings no EOB of its own, the decision EOB (`engine.DecisionEOBID`) is removed in
  the same write (`engine.PendEOBStale`) and `PendTransition.EOBRemoved` says so; a
  `RecordPendedKeyed` re-pend that supersedes a decision removes it the same way. The keys
  `engine.DecisionPendKeys` names are indexed under the authorization's requester in the
  same write: the kept decision's authorization number for an authorization already in the
  ledger, and every key of `k` for one decided with no row before it (a payer that decided at
  submit), which then belongs to `k.RequesterHolder`. A decision that names a requester for
  an authorization filed under another requester is refused with
  `engine.ErrPendRequesterMismatch`, as a re-pend is. A custom backend must apply the same
  rules.
- A payer gateway's inquiry emits one `pend.inquiry-unmatched` observer event counting, by
  verdict, every ClaimResponse in the answer it could not record (before, those were skipped
  silently), and one `pend.inquiry-eob-withheld` event counting the decisions it recorded
  without an EOB because the inquiry's own lines do not name the authorization alone and it
  has none yet. A ledger write that removes a stale decision EOB emits `pend.eob-removed`. The
  payer's answer is relayed unchanged either way.
- `engine.PendCorrelationLookup.PendedForOtherSubject` reports another patient's authorization
  under the correlation id in any state, decided included. A payer gateway therefore refuses
  (`409`) a submission for one patient under a correlation id another patient's decided
  authorization holds even when that decision has no EOB (one with no product coding, or one
  removed when its outcome changed); before, only an EOB filed for that patient or an
  undecided authorization refused it. A custom store implementing the capability must count
  decided rows too.
- **Upgrading.** A ledger is not rewritten on upgrade. Decisions and EOBs it stored before
  v0.60.0 keep their state, including a decision an earlier answer filed on the wrong claim, and
  a decision recorded at submit before v0.60.0 holds no keys for a later inquiry to find it by.
  Inquiries from v0.60.0 on are judged under these rules.

**Breaking in v0.54.0** (a payer gateway's pend ledger records and never gates):

- A payer gateway no longer refuses a PAS amendment itself. The `409`s for no pend
  recorded, an authorization already decided, and another amendment in progress are gone.
  Every amendment reaches the payer's system and its answer is relayed. The ledger
  records that answer; an amendment that did not bind a local pend is noted
  `pend.amendment-unbound:<reason>`.
- A record that cannot be written after the payer answered no longer withholds the
  answer (it was `502 holder write failed`). The gateway emits `pa.local-write-failed`.
- The payer's own `409` version conflict is relayed; the payer's gateway no longer re-sends
  the amendment once. The `retry:version-conflict` observer note is gone. (From v0.56.0 the
  provider's gateway, as the requester, re-sends an amendment it built once; see above.)
- `engine.PendBegin` and `engine.PendRePend` take the current `PendRecord` and the store's
  clock (`PendBegin(cur PendRecord, found bool, now time.Time)`,
  `PendRePend(cur PendRecord, found bool, created, now time.Time)`), so a backend applies
  `engine.PendInProgressStale`. An amendment's hold lapses after it, and a re-pend leaves a
  live hold, its time included, alone. A third-party `PendLedger` backend must pass both
  and must not refresh `LastTransition` itself after `PendRePend`.

**Breaking in v0.54.0** (a caller's `X-Correlation-Id` is a trace value, never spent):

- At the Da Vinci ingress, the caller's `X-Correlation-Id` is a trace value. Each call's
  leg is sent under a freshly minted id, or under the PAS Claim's `urn:shn:correlation`
  (the payer's key for the authorization). A value equal to one of the Claim's own
  identifiers is also kept as the leg id. Every answer still echoes the caller's value as
  `X-Correlation-Id` and adds the leg's id as `X-SHN-Leg-Id`. The gateway logs the mapping.
- Reusing an `X-Correlation-Id`, or retrying, is never refused. The Hub's replay guard
  keys the envelope (its correlation id and ciphertext hash), so only a byte-identical
  envelope is refused `409`, and every call is sealed afresh.

**Breaking in v0.52.0** (wire behaviour — a correlation id belongs to one patient):

- A payer gateway refuses a prior-authorization submission with `409` (`correlation id
  already names another patient's authorization`) before its payer's system is asked, in
  two cases: a decision EOB for another patient is filed under that correlation id, or
  another patient's authorization is still awaiting its decision under it. Such a
  submission previously reached the payer. If the gateway cannot read its store to
  decide, it answers `502 {"error":"holder read failed"}` without asking the payer (framed
  as its answer since v0.54.0; before that the requester saw `502 hub routing failed`).

**Breaking in v0.52.0** (`Store` connectors):

- `RecordEOB` and `RecordDecision` on `engine.MemStore` and `pgstore.PgStore` return
  `engine.ErrEOBSubjectMismatch` instead of replacing an EOB filed for another patient.
  A decision caught this way is not recorded. The gateway emits a
  `pend.decision-not-recorded` observer event and relays the payer's answer as sent.
- Two optional `Store` capabilities are added, and both built-in stores implement them.
  A custom `Store` gets each half of the pre-forward correlation check above by
  implementing its capability:
  - `engine.EOBOwnerLookup` covers an EOB already filed under the id.
  - `engine.PendCorrelationLookup` covers an authorization still awaiting its decision.

  Without either capability, the custom store's submissions reach the payer as before.
- `(*engine.Gateway).CertificationClientForTest`, a test helper outside the supported
  surface, is removed.

### Internal seams (not for partner use)

Everything under `engine.*` beyond the supported seams listed above — including
`engine.LegResponder`, `engine.NewNativeResponder`, `engine.Populator`, and their
helper functions and types — is gateway-internal and **unstable**: it may change
in any 0.x minor version without notice, and none of it is a published `shn-sdk`
contract. Partners should not import or depend on these directly.

To customize partner behavior, use the stable public paths instead: implement
`shnsdk.Adjudicator` and run it behind the standalone `shnsdk.Responder` (or
native-forward to your own Da Vinci endpoint) to control payer decisions, and build against
the published `shnsdk` types for wire data — never the internal `engine.*`
equivalents. Internal seams are promoted to `shnsdk` once their shape has proven
stable; until then, treat them as an implementation detail that may disappear or
change shape without notice.

**`engine.NewNativeResponder` (v1.0.0).** The CDS service id for the order-select
leg and the Store the PAS legs keep their pend ledger in are options, not
parameters. Before:

```go
engine.NewNativeResponder(client, baseURL, crdServiceID, store, clock, opts...)
```

From shn-gateway v1.0.0:

```go
engine.NewNativeResponder(client, baseURL, clock,
	append(opts, engine.WithCRDService(crdServiceID), engine.WithPASStore(store))...)
```

An empty service id and a nil store need no option, as before. Nothing else
changes: the responder forwards the same requests to the same places.

### Unsupported internals

`internal/` packages and `cmd/` binaries are implementation details and may
change without notice between any versions. Do not import `internal/`
directly.

### Go API notes from STABILITY.md's behavior sections

These notes stood in `STABILITY.md` beside the behavior they accompanied,
under the section titles below. They describe Go APIs, which are
SHN-internal, and are kept here as a record.

#### Access lines

**New in v0.58.0.**

- `engine.ReadSystemOfRecord` now returns a wrapper that notes each read on
  the exchange record; a caller that type-asserts its result to the connector
  it was given no longer gets the connector back. `engine.NoSystemOfRecord()`,
  which reads nothing, is returned as it was given.

#### One record per exchange

**New in v0.58.0.** Go API only (additive); nothing a participant sends or
receives changes.

- `engine.Config.ExchangeObserved func(engine.ExchangeRecord)` receives one
  record for every call a gateway answers on a Da Vinci ingress route or for
  a leg it receives from the network, after the answer is written. That
  includes every refusal, the earliest authentication refusal among them, and
  a handler that panics. Nil (the default) records nothing.

#### Native PAS response contract

**Breaking in v0.46.0** (the assembly path is gone):

- `engine.WithPendReQuery` is REMOVED. It configured the pend re-query the poll
  performed; there is no poll.
- `engine.LegResult.ResponseAssembled` is REMOVED. A partner `LegResponder` that
  set it no longer compiles. It marked an answer this gateway had assembled, and
  a relayed answer is never one — delete the assignment; nothing replaces it.

#### A payer that keeps no system of record

**Additive in v0.58.0.**

- **Go API (additive):** `engine.NoSystemOfRecord()` (a `SystemOfRecord` that holds no
  one; pass it as `Config.SoR`) and `engine.ErrNoSystemOfRecord` (the failure of a read
  it cannot answer).

#### Origination profiles

**Behavior change in v0.57.0.**

- **Go API:** `engine.New` returns an error for a non-empty
  `Config.OriginationProfile` that is not one of `engine.OriginationProfiles()`, on
  every role, matched exactly:
  `gateway: Config.OriginationProfile "<value>" is not an origination profile (must be demo|provider-data)`.
- **Go API:** a provider built with an empty `Config.OriginationProfile` still
  serves its Da Vinci ingress and relays, but refuses to originate. Every route that
  originates (`POST /scenario/uc01` through `uc08`, `uc02-payerb`,
  `uc02-unknownpayer`, `uc07hcpcs`, `homeoxygen`, `dispatch`, `uc06/start`,
  `uc06/complete`, `uc07/start`, `uc07/complete` and `pa/inquire`) answers `503`,
  `Cache-Control: no-store`, with
  `{"error":"origination profile not set: set ORIGINATION_PROFILE (demo|provider-data)"}`,
  before it reads, builds or sends anything. The routes that only touch the
  gateway's own pended state (`uc06/cancel`, `uc07/cancel`, `uc07/pending`,
  `reset`) serve as before. Earlier releases originated on no known lane instead. The
  published binary never builds such a provider: it sets `demo` for an unset
  `ORIGINATION_PROFILE`. Payer, facility and PHG gateways originate nothing and may
  leave it empty.
- A prior authorization a provider pended while it had a lane cannot be followed up
  after it is rebuilt with an empty profile, even when its `Store` keeps the
  continuation: `pa/inquire`, `uc06/complete` and `uc07/complete` refuse as above.
  A parked UC-06 or UC-07 can still be cancelled, and the participant's own system
  can still inquire through `POST /Claim/$inquire` on the ingress.

- **Go API (additive):** `engine.OriginationProfiles` (the accepted values; it
  returns a copy).

#### Conformance enforcement levels

**Behavior change in v0.53.0: members the system of record does not hold are
carried by default.**

- **Breaking (Go API):** `engine.Config.AcceptUnknownMembers` is removed; use
  `engine.Config.RequireKnownMembers`. Its zero value carries unknown members.

- **Breaking (Go API):** a `LegResponder` on the payer's CRD, DTR, PAS and inquiry
  legs is handed the payer's own binding of the member the request names as its
  subject, not the leg token's subject.

#### The supplemental report on an amendment the gateway builds

**Behavior change in v0.57.0.**

- No configuration changes. Go API: `relay.EditEvidenceSubjectRekey` (`E-06`)
  is added; nothing is removed.

#### Amendments a provider's gateway builds, after a payer's 409

**Behavior change in v0.56.0.**

- No configuration changes. The Go API adds `engine.LegResentEvent`, the new
  event's kind. An observer consumer that switches on `Kind` sees one new kind.

#### A payer's DTR and PAS answers on the legs a provider originates

**Behavior change in v0.55.0.**

- **Go API (additive):** `engine.ReferencePayerIdentities` (the identities above;
  it returns a copy), `engine.ConformanceFinding.DeclaredLine`,
  `engine.ConformanceFinding.Lines` and `engine.LineVerdictSummary`.
  `engine.ConformanceFinding.Verdict` can now be `valid`, on a payer-answer
  finding that is not a defect; the signatures are unchanged.

#### Identifiers for members the system of record does not hold

**Behavior change in v0.55.0.**

- **Go API (additive):** `pgstore.OpenPends` and `pgstore.OpenPend`, which
  list a payer's undecided pended authorizations for an operator. It only
  reads, and never creates or alters the store's schema.

#### Patients an exchange involves

**New in v0.55.0 (additive).**

- **Go API (additive):** `engine.Config.HubAcceptsInvolved`,
  `engine.Config.InvolvedBudget` (zero selects 2 seconds) and
  `engine.Config.InvolvedMetric`; `engine.InvolvedOmittedEvent`.

#### Enrichment of native requests

**Behavior change in v0.54.0: a Da Vinci-native request is carried as sent unless
the participant opts in to enrichment.**

- **Go API (additive):** `engine.Config.EnrichNativeRequests`; its zero value adds
  nothing.

#### Payer eligibility endpoint

Added in v0.54.0.

- **Go API (additive):** `engine.WithEligibilityURL`, a `NativeOption`.

#### Observational source certification

Call `Gateway.Close()` after stopping service and before releasing dependencies.
It cancels observation HTTP work, closes idle connections and joins the worker.
It waits for cooperative callbacks; it cannot forcibly cancel a blocked callback.
The app runner and managed app handlers own this cleanup. Tests may use
`FlushCertificationForTest` as a context-bounded completion barrier, and
`DisableCertificationForTest` for evidence-off comparison runs.

#### Evolving surfaces

These surfaces evolve: fields, event kinds, check names and closed-set values may
be added in minor releases, so decode them tolerantly. The wire surfaces among
them (the observer event feed, `GET /health` and the `/internal/checks` results)
are part of the binary contract on those terms. The Go hooks and packages named
with them (`engine.Config.Observer`, `observer.Hub`, `scenarioauth`,
`scenariodriver`, `fhirseed`, `LegMetric` and `ExchangeObserved` among them) are Go
APIs, and SHN-internal (above). The `/demo/*` endpoints on the observer listener
are test tooling, outside the promise.

New exported engine surface backing these v0.35.0 additions (described in
STABILITY.md, "The observer stream"), each its own release-notes bullet:

  - `engine.ChainSteps(contract, from, to string) []ChainStep` — a read-only accessor reporting
    the compatibility chain `RunTransformChain` would walk, without running any step function.
  - `engine.EdgeCapture` — the pre-seal before/after payload-pair type the capture store holds
    (`CorrelationID`, `LegType`, `Contract`, `From`, `To`, `Chain`, `LossReports`, `Before`,
    `After`, `CapturedAt`).
  - `(*Gateway) EdgeCaptureFor(id string) (EdgeCapture, bool)` — the production read seam the
    capture-fetch endpoint reads through.
  - `(*Gateway) RecordEdgeCaptureForTest(e EdgeCapture)` — a test seam over the same store for
    cross-package tests that need to seed a known capture entry without driving a full leg
    through the engine.
  - `Config.DemoEdgeCapture bool` — the config field `SHN_DEMO_EDGE_CAPTURE` parses into.

- **`scenarioauth`** (`AudiencePrefix`/`AudienceFor`, `HeaderName`, `PathPrefix`, `TTL`, `MaxIssueSkew`, the `Caller*` labels,
  `Binding`/`BindingHash`, `Sign`, `Transport`, `Client`, `KeyEnv`/`KeyFileEnv`/`GatewayEnv`, `ErrNoGateway`, `ParseKey`, `ParseCallers`,
  `LoadKeyFile`, `KeyFromEnv`, `ClientFromEnv`, `SignerOf`, `StartupLine`, `Caller`, `Verify`): new in v0.63.0.
  It authenticates a caller of a provider gateway's `/scenario` routes. A request carries an
  `X-Holder-Assertion` for the gateway it is sent to (audience `scenario:` and that gateway's holder
  id), signed with the caller's own Ed25519 key under its label, valid for at most one minute. The
  assertion is bound to the request's method, target (path and query) and body. A caller signs
  through the `Transport`, naming the gateway it calls; `ClientFromEnv` reads it from
  `SCENARIO_GATEWAY` and refuses a key without it (`ErrNoGateway`). `Verify` admits only the
  callers, by label and public key, that the gateway passes it, and only for the gateway's own
  holder id, so an assertion for one gateway is refused at every other. A signed request goes out
  on a connection of its own (a copy of the base `*http.Transport` with keep-alives off), so Go's
  transport never resends an assertion the gateway may already have spent; a base of another kind
  is used as it is, and its retries are its own. The wire format, in the
  SDK's `docs/PARTICIPANT_PROTOCOL.md` (§3.4a), is the contract, not this package: the `shn`
  CLI's `scenario-key`, `scenario-sign` and `send-test` implement it too, and what they write
  and sign is tested against this package's `Verify` and key reader. A provider gateway checks
  these assertions when `SCENARIO_CALLERS_FILE` names its callers (`engine.Config.ScenarioCallers`,
  also new in v0.63.0; see `docs/CONFIGURATION.md`), and records each one used in its replay
  store under `engine.ReplayScopeScenarioJTI` (new in v0.63.0), so a replay store that admits
  named scopes must admit that one. **Evolving**: consumers pin exact
  gateway versions.

- **`scenariodriver`** (`Config`, `Driver`, transport methods, builders, `Cards`/`ParseCards`):
  the UC-01…08 scenario-driving package. New in v0.19.0 and **evolving** — signatures and
  return shapes may change in minor releases as the SHN Kit's daemon and the live conformance
  gate exercise it further. Consumers pin exact gateway versions.

- **`fhirseed`** (`Client` and its methods, `CRPrepopLibraries`, `DemoProviderPersonasBundle`,
  `DemoLumbarLibrary`, `PutGlobalArtifact`, `ProviderDataSeedBundle`, `ConformantSeedBundle`):
  the partner/Kit FHIR seed loader, baked persona fixture, and the two downloadable seed-bundle
  getters (embedded baked artifacts). **Evolving** — the seed sequence, fixture contents, and
  bundle bytes may change in minor releases as the Kit stabilizes its seeding needs. Consumers pin
  exact gateway versions.

  **BREAKING in v0.39.0** (evolving tier — announced, not guarded): `SandboxProviderPersonasBundle`
  is renamed `DemoProviderPersonasBundle` and `SandboxLumbarLibrary` is renamed
  `DemoLumbarLibrary`. The bytes each returns are unchanged; only the names are: the old prefix
  named the retired preview-era demo world and describes nothing in the platform today. A
  consumer on the old names updates the two call sites and re-pins.

- **`LegMetric`** (`engine.Config.LegMetric func(outcome string)`, consts
  `engine.LegOutcomeRouted/Answered/Denied/Unreachable/Failed`): new in v0.29.0 and
  **evolving** — a nil-safe hook that receives one outcome string per origination-leg event at
  the roundTrip choke point. Nil (the published-binary default) means no emission; the hook
  carries no payloads and is conformance-neutral (`TestLegMetric_ConformanceNeutral` — responses
  are byte-identical hook-on vs hook-off). `gateway/app` wires it to CloudWatch EMF behind the
  `METRICS_SERVICE` opt-in (see `docs/CONFIGURATION.md`). `Unreachable` means the Hub leg did not
  complete; it also covers a Hub refusal after an unverifiable recipient response envelope and
  does not prove the responder itself was unreachable. Requires `shn-sdk` ≥ v0.31.0.

- **`ExchangeObserved`** (`engine.Config.ExchangeObserved func(engine.ExchangeRecord)`):
  new in v0.58.0 and **evolving** — fields and closed-set values may be added in minor
  releases; decode tolerantly. See STABILITY.md, "One record per exchange". Nil means no record; a
  panic in it is recovered and never reaches the answer (`TestExchangeRecord_Panics`).

#### Optional diagnostic events (evolving)

`engine.Config.Diagnostic` (an `engine.DiagnosticSink`, which is
`func(diagnostics.Event) bool`) is a separate opt-in sink
for raw HTTP and participant-stage observations. `DiagnosticTraceKey` verifies
optional private ingress call attribution. `engine.WithNativeDiagnostic` adds the
same sink to native forwarding. Nil disables each hook. Sinks run synchronously,
may be called concurrently, must return promptly without blocking, and must
reserve bounded memory before copying read-only event bytes. Sink panics are
contained. The app supplies the bounded `diagnostics.Queue` publisher and owns its
shutdown in both `Run` and the closable `Handler` constructors.

`diagnostics.IngressFingerprint(ctx)` snapshots the handler-consumed ingress hash;
it never reads the body. `diagnostics.IngressBody(ctx)` exposes a synchronous read-only view of the bounded
body for existing observer adapters. `diagnostics.RequestIdentity(ctx, event)` projects the
verified envelope identity carried by `WithRequestIdentity`. A partial fingerprint
cannot establish a byte link. HTTP transport events inherit that identity through
token acquisition and native forwarding. No SDK metadata or wire field changes.

`connectors/smartauth.Config.Transport` optionally selects the authorized
operation transport beneath bearer injection; nil retains `http.DefaultTransport`.
`Config.HTTPClient` continues to select only the token-acquisition client. Keys,
token caching, caller-request cloning and failure behavior are unchanged.
