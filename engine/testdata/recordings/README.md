# Validator lane recordings (certification)

What a real HAPI validator lane answered to certification requests, captured on 2026-09-27 from
three local HAPI FHIR 8.10.0 validator lanes, one each for the 2.0, 2.1 and 2.2 contract lines,
through an exact-bytes recording proxy. The exchanges whose request is a synthetic PAS request
bundle were captured again on 2026-10-06, the same way from lanes of the same pinned images, when
those bundles changed; the other exchanges are the 2026-09-27 capture, and the 2026-10-06 run's
answers to their requests were byte-identical to it.
Each lane runs the digest-pinned engine and backported WAR
the Smart Gateway's `deploy/validator` builds on, loaded with its line's IG closure and the shared
validation-support package. The requests are the validator code's own: the certification client
(`NewCertificationOperationValidator`) sent each one. No participant or patient data.

- `lane-2.0-certify-literal.json`, `lane-2.1-certify-literal.json`,
  `lane-2.2-certify-literal.json`: the literal `{"resourceType":"Claim"}` against the profile
  `profile` and against no profile. Each lane finds it invalid: eight
  `Validation_VAL_Profile_Minimum` errors from the core Claim profile, and with `profile` also
  `Validation_VAL_Profile_Unknown` for that profile. No lane calls it valid.
- `lane-2.0-certify-collect.json`, `lane-2.1-certify-collect.json`,
  `lane-2.2-certify-collect.json`: what the collector asks a lane, at that lane's line (the
  versioned PAS Claim or request-bundle profile), for five payloads, each asked twice and
  answered identically: the literal `{"resourceType":"Claim"}`, a Claim whose `status` is
  `PRIVATE-SYNTHETIC-SENTINEL` (the lane refuses to parse it and answers 400, quoting the value in
  its diagnostics), and the synthetic PAS request bundle of each of the three lines. Every
  answer holds errors (the lanes carry no X12 terminology); none of these payloads is valid on
  any lane.

These are HAPI FHIR 8 answers, kept as the evidence of that engine's shape: a code system the
lane cannot check is passed through as `Terminology_PassThrough_TX_Message`, with a
`Terminology_TX_NoValid_1_CC` miss beside it where the binding is required.

- `lane-2.0-certify-collect-hapi9.json`, `lane-2.1-certify-collect-hapi9.json`,
  `lane-2.2-certify-collect-hapi9.json`: the same requests, in the same order with the same
  `repeat` marks, answered on 2026-11-28 by three local HAPI FHIR 9.0.0 validator lanes
  (`hapiproject/hapi` `v9.0.0-1`, the digest-pinned engine and backported WAR, each lane's IG
  closure and the validation-support package), freshly restarted, the requests re-sent in
  recorded order by a replay script. HAPI FHIR 9.0 reports the code system it cannot check as one
  `UNKNOWN_CODESYSTEM` issue, in the words HAPI FHIR 8 passed through, and adds no
  `Terminology_TX_NoValid_1_CC` beside it. The literal and sentinel Claims are answered byte for
  byte as before. In the bundle answers three other things change, all with the engine:
  a profile no-match summary that quotes the inner message quotes the new one; a US Core
  extensible-binding miss on a coding whose code system the lane cannot check is no longer
  reported (a warning, which the `UNKNOWN_CODESYSTEM` warning for that system replaces); and a
  required code value outside its value set (the DTR information-origin code) is reported as
  `Terminology_TX_NoValid_16` alone, without the terminology service's `Unknown code` verdict
  passed through beside it. The `certify-literal` requests were answered byte for byte as
  recorded, so they have no HAPI FHIR 9.0 copy.

Scrub: answers are stored decoded (a client that asked for gzip got it); headers are kept only
where a client reads them (`Content-Type`); `Date`, `X-Request-Id`, `X-Powered-By`,
`Content-Location` and `Location` are dropped. A request answered the same way every time is kept
once and marked `repeat`. The sentinel value and the literal Claim are request bodies written for
the purpose. Besides IG and terminology canonical URLs, the recordings name only addresses the
fixtures carry: `shn.example` and `smarthealth.network`. Nothing else is changed.
