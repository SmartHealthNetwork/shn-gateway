//go:build !shn_coreonly

// module1_originate_resume.go — the provider's mid-flow pend/resume machinery for the
// attestation scenarios (UC-06 clinician, UC-07 patient): run-to-PENDED, the
// single-call resume completers, and the two-phase start/complete/cancel handlers.
// Part of package gateway (the Smart Gateway runs every holder role; this file is
// the provider-origination resume surface). Behavior-preserving split of gateway.go
// (finding C); no logic change. See gateway.go for the package doc.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// scenarioToPend runs the shared run-to-PENDED prefix for the attestation
// scenarios (UC-06/UC-07): the CRD→DTR auto-fill prefix, the PAS submit, and the
// assertion that the payer PENDED awaiting the functional-status attestation. On
// any failure it writes the HTTP error and returns ok=false. The returned
// pendState carries everything completeClinician/completePatient needs to resume.
func (g *Gateway) scenarioToPend(w http.ResponseWriter, r *http.Request, scenario, member string) (pendState, bool) {
	ctx := r.Context()
	codes := originationCodes()
	var o orderTuple
	switch scenario {
	case "uc06":
		o = codes.uc06
	case "uc07":
		o = codes.uc07
	default:
		o = codes.uc03 // unreachable for current callers; safe default
	}
	res, ok := g.runCRDThenDTROrder(w, r, member, o.system, o.code, o.display, o.dx, false)
	if !ok {
		return pendState{}, false
	}
	// provider-data UC-06: the operated $populate on the 0-CQL HomeHealthAssessment auto-pops
	// nothing, so org-attest the base items from the seeded order (the UC-04 lane's attestation)
	// BEFORE the pended submit. The pended QR then carries org-sourced base provenance (1.1/3.1),
	// against which completeClinician's clinician-entered functional-status item contrasts (FR-17
	// mixed provenance). Verdict-INERT — HHA is 0-CQL and br-payer's A4→A1 is its pend-resolution
	// timer. The demo lane and UC-07 keep res.qrJSON byte-unchanged.
	qrForSubmit := res.qrJSON
	// questionnaireJSON is the tree the pended QR was filled against — for an SDC-adaptive
	// questionnaire the tree GROWN by the $next-question rounds (module1_dtr_adaptive.go), not the
	// package's first group(s). It is pinned into pendState so the resume leg's amendment
	// places its item where THAT tree puts it (3.2 inside group 3), never at the top level.
	questionnaireJSON := res.questionnaireJSON
	var baseTrace map[string]string
	if g.cfg.OriginationProfile == "provider-data" && (scenario == "uc06" || scenario == "uc07") {
		resolve, readErr := sorReferenceCallback(ctx, g.cfg.SoR)
		answers, err := uc04AttestationAnswers(res.srJSON, resolve)
		if failOriginReadErr(r.Context(), w, *readErr) {
			return pendState{}, false
		}
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), err.Error())})
			return pendState{}, false
		}
		orderRef, ok := resourceRef(res.srJSON)
		if !ok {
			exchangeOf(r.Context()).answerUnusable()
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": withCarriedLegs(r.Context(), "order missing id")})
			return pendState{}, false
		}
		// Attest at the selected DTR line (closes an earlier KNOWN GAP: this QR
		// used to be built at the frozen 2.0 shape regardless of the selected line — the
		// 2.2 two-RI run showed wrong-line QR bytes could pass SILENTLY, the UC-03 auto-fill
		// site this closes). Adaptive: drive $next-question first (see handleUC04).
		var status int
		var msg string
		qc := shnsdk.QRContext{PatientRef: res.patientRef, CoverageRef: res.coverageRef, OrderRef: orderRef, Authored: g.cfg.Clock()}
		qrForSubmit, questionnaireJSON, status, msg, err = g.attestAdaptiveQuestionnaire(ctx, r, res, answers, qc)
		if status != 0 {
			g.answerFollowFailure(r.Context(), w, status, msg, err)
			return pendState{}, false
		}
		res.qrSource = newAutomaticDTRBuildSource(questionnaireJSON, answers, qc)
		qrForSubmit, status, msg = g.completeDTRContext(ctx, qrForSubmit, res.dtrLine, shnsdk.QRContext{PatientRef: res.patientRef, CoverageRef: res.coverageRef, OrderRef: orderRef}, res.qrSource.declaresOwn())
		if status != 0 {
			writeJSON(w, status, map[string]string{"error": afterLegs(r.Context(), msg)})
			return pendState{}, false
		}
		baseTrace = attestedAnswerValues(answers)
	}
	pasCorr := g.cfg.CorrelationGen()
	// Select-before-build: the routed line CHOOSES the builder. This is also
	// the PENDED-LINE PIN — pas-claim and pas-claim-update share the pa.pas contract, so
	// one selection is contract-correct for both, and it is threaded verbatim to the
	// resume pas-claim-update leg (completeClinician/completePatient) via
	// pendState.pasToken. A resume leg never re-negotiates.
	route, ok := g.selectLegLineOrFail(r.Context(), w, res.recipient, "pas-claim", pasCorr, relay.BuilderSDKPASSubmit)
	if !ok {
		return pendState{}, false
	}
	targetLine := shnsdk.LineOf(route.Token)
	pasDTRLine, err := pairedDTRLine(targetLine)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), err.Error())})
		return pendState{}, false
	}
	pasQR, err := buildPASAttachment(res.qrSource, targetLine)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), err.Error())})
		return pendState{}, false
	}
	// What the claim's build needs of the request and the participant's
	// records that no earlier leg consumed, checked here, at the build of the
	// leg that consumes it (pasClaimInputOrRefuse).
	claimIn, inOK := g.pasClaimInputOrRefuse(w, r, &res)
	if !inOK {
		return pendState{}, false
	}
	pasProviderJSON, providerOK := g.pasProviderOrFail(w, r, res.recipient, "pas-claim", res.srJSON, res.requester...)
	if !providerOK {
		return pendState{}, false
	}
	pasMemberSystem, pstatus, pmsg := g.pasMemberSystem(res.memberSystem, res.member)
	if pstatus != 0 {
		writeJSON(w, pstatus, map[string]string{"error": afterLegs(r.Context(), pmsg)})
		return pendState{}, false
	}
	claimFacts := claimIn.facts()
	if !amendedClaimCarriesItsFacts(w, r, route.BuildLine, claimFacts) {
		return pendState{}, false
	}
	bundleJSON, err := buildModuleOnePASSubmit(route.BuildLine, shnsdk.ConformantClaimInputs{
		QR: pasQR, SR: res.srJSON, Provider: pasProviderJSON, Coverage: res.coverage, CoverageParties: res.coverageParties, Insurer: res.insurer, PatientRef: res.patientRef, CoverageRef: res.coverageRef, MemberID: res.member, MemberIDSystem: pasMemberSystem,
		Corr: pasCorr, Created: g.cfg.Clock(),
		ContainedInsurer: relaysReferencePayerBytes(g.cfg.OriginationProfile),
		PayerOrgEntry:    relaysReferencePayerBytes(g.cfg.OriginationProfile), // payer Org as a resolvable PAS bundle entry (br-payer findInBundle)
		Payer:            res.payer,
		PASClaimFacts:    claimFacts,
	}, res.requester)
	if err != nil {
		g.pasSubmitBuildFailure(w, r, res.recipient, err, "build bundle failed: "+err.Error())
		return pendState{}, false
	}
	// pasReports is the pended leg's own loss record: its Carried entries are
	// pinned into the pendState below so the resume leg's restoring
	// chain has an independent record to verify against. Everything else about
	// this call is unchanged.
	var evidenceEdits []relay.EditID
	bundleJSON, evidenceEdits, err = g.completeAuthoredPASRequest(ctx, bundleJSON, pasQR, res.srJSON, res.coverageRef, res.sorID, res.member, g.contextRequesterRead)
	if err != nil {
		failEvidenceLinkage(ctx, w, err)
		return pendState{}, false
	}
	// The submission the resume amendment carries as its prior Claim, recorded
	// off the bytes the leg sends (built and completed) and pinned in the pend
	// state. The amendment is built at the same line, completed the same way
	// and sent on the pinned route, so its prior-Claim entry reaches the payer
	// as this Claim did.
	submitted, err := recordPASSubmission(bundleJSON)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": afterLegs(r.Context(), err.Error())})
		return pendState{}, false
	}
	// This helper owns the pas-claim submit leg wholesale, on the correlation it
	// minted above — retag rather than inherit, since every caller's own entry tag
	// is either this same value or a different leg's (see the fix-round audit).
	ctx = withFindingContext(ctx, findingContext{
		LegType: "pas-claim", CorrelationID: pasCorr, Seam: "originate", Whose: "own",
	})
	sent, failed := g.sendLeg(ctx, r, legSend{
		Workstream: workstreamPA, Leg: "pas-claim", Recipient: res.recipient, PCI: res.pci, Corr: pasCorr, Route: &route,
		Build: &moduleBuild{
			Builder: relay.BuilderSDKPASSubmit, ContentType: "application/fhir+json", Body: bundleJSON, InputEdits: evidenceEdits, Contract: "pa.pas",
			Check: func(line string, body []byte) (int, string) {
				return g.validatePASAttachments(ctx, body, pasDTRLine, res.qrSource != nil, res.qrSource.declaresOwn())
			},
		},
	})
	if failed != nil {
		g.writeLegFailure(r.Context(), w, failed)
		return pendState{}, false
	}
	bundleJSON = sent.Bytes
	pasReports := sent.Reports
	pendedResp := sent.Answer
	// What follows reads the route the claim was sent on.
	route, targetLine = sent.Route, shnsdk.LineOf(sent.Route.Token)
	ctx = withFindingContext(ctx, findingContext{
		LegType: "pas-claim", CorrelationID: pasCorr, Seam: "originate", Whose: "peer",
	})
	if status, msg := g.validateFHIRPayerIngress(ctx, pendedResp, targetLine, "pa.pas", res.payer); status != 0 {
		writeJSON(w, status, map[string]string{"error": afterLegs(r.Context(), msg)})
		return pendState{}, false
	}
	pended, neededItems, err := shnsdk.ParsePendedResponse(pendedResp)
	if err != nil || !pended {
		exchangeOf(r.Context()).answerUnusable()
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), "expected pended response")})
		return pendState{}, false
	}
	submitted.pend = pendedResp
	needed := neededItemCodes(neededItems)
	return pendState{
		scenario:          scenario,
		qrSource:          res.qrSource,
		pasDTRLine:        pasDTRLine,
		qrJSON:            qrForSubmit,
		questionnaireJSON: questionnaireJSON,
		srJSON:            res.srJSON,
		requester:         res.requester,
		coverageParties:   res.coverageParties,
		patientRef:        res.patientRef,
		coverageRef:       res.coverageRef,
		coverage:          res.coverage,
		insurer:           res.insurer,
		member:            res.member,
		sorID:             res.sorID,
		memberSystem:      res.memberSystem,
		pci:               res.pci,
		pasCorr:           pasCorr,
		filled:            res.filled,
		needed:            needed,
		qrAnswers:         baseTrace,
		payer:             res.payer,     // thread the REAL payer identity to the resume ClaimUpdate builders (FR-G40)
		recipient:         res.recipient, // thread the coverage-derived payer HOLDER so the resume update legs route to it (FR-G40; no default)
		dtrLine:           res.dtrLine,
		pasToken:          route.Token, // the pended-line pin — selected once, resumed verbatim
		// The pended leg's declared CARRY record, pinned beside the routed token:
		// what THIS exchange's down-leg moved into shn-carried-content,
		// so the resume leg can refuse a payload that no longer bears it. Empty
		// for every flow this build originates today — see carriedEntriesFrom.
		carriedEntries: carriedEntriesFrom(pasReports),
		claimFacts:     claimFacts,
		submitted:      submitted,
	}, true
}

// guardPendCarry is the pinned-resume carry-intact enforcement point,
// the one chokepoint both resume sites share. It runs verifyPendCarryIntact
// over the payload BEFORE g.egressAdapt hands it to a chain that would restore,
// and on refusal:
//
//   - observes it on the SAME leg.failed seam egressAdapt's own transform
//     refusal uses — Route present, so a carry refusal is as legible as
//     any other routed-leg refusal rather than an observer-silent 502. The
//     emission lives HERE rather than inside egressAdapt because the declared
//     record is pendState's, which egressAdapt cannot see (it takes a route and
//     bytes, no cross-leg state — and giving it any would put pend state on
//     every leg's path);
//   - writes the 502 in the shape every resume site already uses for an
//     egressAdapt refusal, so what the scenario route's caller reads is unchanged.
//
// Returns false iff it refused (and has already written the response).
//
// FAIL-CLOSED WHEN LIVE, by construction: the payload both resume sites hand
// this guard is a FRESH build (buildModuleOnePASUpdate, over
// BuildConformantClaimUpdateBundleAtLineCarried, from
// st.qrJSON) and the only producers of shn-carried-content wrappers are the
// transform Down steps — so once the readiness trigger fires (a carry
// adjacency above the pinned target), a non-empty declared record + a
// restoring resume chain refuses unconditionally rather than distinguishing
// stripped from intact. That is the intended posture: no production path
// restores a payload it previously carried.
//
// SCOPE: the two-phase resume sites only. handleUC04/handleUC05 pend and amend
// inside ONE request — they hold no pendState, and their carry record never
// crosses a persistence window an operator (or a durable pend store) could
// interpose on, which is the strip window this guard exists for. Extending it
// there is additive, not load-bearing, and needs a real pended payload that
// genuinely carries before it would assert anything.
func (g *Gateway) guardPendCarry(ctx context.Context, w http.ResponseWriter, st pendState, route legRoute, payload []byte, x ExchangeIdentity) bool {
	err := verifyPendCarryIntact(st.carriedEntries, route, payload)
	if err == nil {
		return true
	}
	g.observe(ObserverEvent{
		Kind: "leg.failed", Direction: "originate",
		LegType: x.LegType, CorrelationID: x.CorrelationID,
		Counterpart: x.Counterpart, Detail: err.Error(),
		Route: routeInfoFor(route),
	})
	writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(ctx, err.Error())})
	return false
}

// handleUC06 is the single-call clinician-attestation path (FR-16/17), preserved
// for the harness + the platform's smoke gate + conformance: run to PENDED, then resume to
// APPROVED with the clinician's answer, and optionally its npi, in one request.
func (g *Gateway) handleUC06(w http.ResponseWriter, r *http.Request) {
	if !waitOrFail(w, r) {
		return
	}
	// The clinician's answer is the request's to state; its npi is one source
	// of the attesting clinician (clinicianSources). A MALFORMED body 400s.
	var body struct {
		Answer string `json:"answer"`
		NPI    string `json:"npi"`
	}
	r = ensureOriginationClaimInput(r)
	if _, err := shnsdk.DecodeJSONBody(w, r, &body); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": afterLegs(r.Context(), "bad request")})
		return
	}
	member, ok := g.scenarioMember(w, r, "uc06")
	if !ok {
		return
	}
	// A stated NPI that is no NPI is the request malformed, refused before the
	// first leg. The answer and the attesting clinician are the amendment's,
	// checked at its build (completeClinician), after the legs before it.
	if !requireValidStatedNPI(r.Context(), w, body.NPI) {
		return
	}
	r = withStatedClinician(r, body.NPI)
	r = r.WithContext(withFindingContext(r.Context(), findingContext{
		LegType: "pas-claim", Seam: "originate", Whose: "own",
	}))
	// The single call resumes its own pend with an amendment in this request.
	r = routeAmendsItsOwnClaim(r)
	st, ok := g.scenarioToPend(w, r, "uc06", member)
	if !ok {
		return
	}
	g.completeClinician(w, r, st, body.Answer)
}

// completeClinician resumes a PENDED UC-06 PA: it amends the QR with the
// clinician-attested functional-status item (score + NPI), builds the Provenance
// (FR-32) and ClaimUpdate, exchanges it, and asserts APPROVED — writing the
// approval on success. On failure it writes the HTTP error and returns false so
// the caller keeps the resume token (the operator can retry). The score is the
// request's own answer, refused when it states none; the attesting clinician
// is the first of clinicianSources (attestingNPI), refused, before the
// amendment leg, when none names one.
func (g *Gateway) completeClinician(w http.ResponseWriter, r *http.Request, st pendState, score string) bool {
	ctx := r.Context()
	// This helper always resumes to the pas-claim-update leg, whichever caller
	// reached it (the single-call handleUC06 tags its own headline leg, pas-claim,
	// at entry; handleUC06Complete already tags pas-claim-update) — retag rather
	// than inherit, so a finding from a check below never carries the wrong leg.
	ctx = withFindingContext(ctx, findingContext{
		LegType: "pas-claim-update", Seam: "originate", Whose: "own",
	})
	// The order this authorization is about, as the participant's own system
	// names it — the reference the approval is filed under and the one the
	// continuation re-reads the order by. It was a per-scenario literal naming an
	// order no system held.
	srRef, refOK := resourceRef(st.srJSON)
	if !refOK {
		exchangeOf(r.Context()).answerUnusable()
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), "the member's open order carries no identity in the system of record")})
		return false
	}
	// Everything the amendment's build needs from the resume request, read
	// and checked before anything is built or sent.
	amend, ok := g.resumeAmendmentOrFail(w, r, st)
	if !ok {
		return false
	}
	linkID := oswestryLinkID
	const uc06QRID = "qr-uc06"
	// UC-06 attests the HHA's free-text functional-status item (clinician-entered
	// manual entry), NOT the 72148/lumbar oswestry item. The attested value is
	// operator-supplied (D-2RI-1); verdict-inert (the A4→A1 is the
	// pend-resolution timer).
	// Every lane whose UC-06 order is G0151 attests the HomeHealthAssessment's OWN
	// free-text functional-status item — provider-data (a seeded order) and demo (the
	// §4.3 family tuple) alike. The lumbar Oswestry linkId is NOT an item of that
	// questionnaire: the HHA is SDC-adaptive, so AmendQRWithItemIn would place a
	// foreign linkId at the top level as an "undelivered group" rather than refuse it,
	// and the amendment would carry an answer to a question the payer never asked.
	if g.attestsOnHHA() {
		linkID = hhaFunctionalStatusLinkID
	}
	if !g.requireStatedAnswer(ctx, w, score, st.recipient, "pas-claim-update") {
		return false
	}
	npi, status, msg, err := g.attestingNPI(ctx, st.srJSON, st.requester)
	if status == http.StatusUnprocessableEntity {
		g.refuseOwnBuild(ctx, w, st.recipient, "pas-claim-update", msg)
		return false
	}
	if status != 0 {
		if !failOriginRead(ctx, w, status, msg, err) {
			writeJSON(w, status, map[string]string{"error": withCarriedLegs(ctx, msg)})
		}
		return false
	}
	itemJSON, err := shnsdk.BuildManualAttestedItem(linkID, score,
		shnsdk.Attestation{NPI: npi, Text: "I attest these are my clinical findings.", When: g.cfg.Clock().Format("2006-01-02")})
	if err != nil {
		exchangeOf(r.Context()).answerUnusable()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": afterLegs(r.Context(), "build manual item failed")})
		return false
	}
	amendedSource := st.qrSource.withAmendment(itemJSON, "").withQRID(uc06QRID)
	amendedQR, err := amendedSource.buildAtLine(st.dtrLine)
	if err != nil {
		// The cause stays server-side (the wire body is the same opaque 500 as before),
		// but it is LOGGED: a silent "amend qr failed" cost a CloudWatch dig to learn the
		// amend had refused an undelivered adaptive-questionnaire item.
		log.Printf("completeClinician: amend qr failed (linkId %s): %v", linkID, err)
		exchangeOf(r.Context()).answerUnusable()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": afterLegs(r.Context(), "amend qr failed")})
		return false
	}
	if status, msg := g.validateDTRQuestionnaireResponse(ctx, amendedQR, st.dtrLine, amendedSource.declaresOwn()); status != 0 {
		writeJSON(w, status, map[string]string{"error": afterLegs(r.Context(), msg)})
		return false
	}
	provJSON, err := buildEvidenceProvenance("", "QuestionnaireResponse/"+uc06QRID, "http://hl7.org/fhir/sid/us-npi", npi, "", "", g.cfg.Clock())
	if err != nil {
		exchangeOf(r.Context()).answerUnusable()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": afterLegs(r.Context(), "build provenance failed")})
		return false
	}
	if status, msg := g.validateFHIRForContract(ctx, provJSON, "egress", "pa.dtr", st.dtrLine, ""); status != 0 {
		writeJSON(w, status, map[string]string{"error": afterLegs(r.Context(), msg)})
		return false
	}
	// UC-06: diagnosticReport=nil; the amended QR is the supplemental data.
	// The route resumeAmendmentOrFail selected at the pin.
	route := amend.route
	targetLine := shnsdk.LineOf(route.Token)
	pasDTRLine, err := amendmentDTRLine(st, route)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), err.Error())})
		return false
	}
	pasQR, err := amendedSource.buildAtLine(pasDTRLine)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), err.Error())})
		return false
	}
	pasProviderJSON, providerOK := g.pasProviderOrFail(w, r, st.recipient, "pas-claim-update", st.srJSON, st.requester...)
	if !providerOK {
		return false
	}
	pasMemberSystem, pstatus, pmsg := g.pasMemberSystem(st.memberSystem, st.member)
	if pstatus != 0 {
		writeJSON(w, pstatus, map[string]string{"error": afterLegs(r.Context(), pmsg)})
		return false
	}
	// The route the amendment was sent on, which what follows reads.
	sentRoute := route
	updateCorr, updateBundle, updateResp, handled, err := g.sendAmendment(st.recipient, func(updateCorr string) ([]byte, []byte, bool, error) {
		ctx := withFindingContext(ctx, findingContext{
			LegType: "pas-claim-update", CorrelationID: updateCorr, Seam: "originate", Whose: "own",
		})
		updateBundle, err := buildModuleOnePASUpdate(route.BuildLine, shnsdk.ConformantClaimUpdateInputs{
			QR: pasQR, SR: st.srJSON, Provider: pasProviderJSON, Coverage: st.coverage, CoverageParties: st.coverageParties, Insurer: st.insurer, PatientRef: st.patientRef, CoverageRef: st.coverageRef, MemberID: st.member, MemberIDSystem: pasMemberSystem,
			Provenance: provJSON, DiagnosticReport: nil, Corr: updateCorr, OriginalCorr: st.pasCorr, Created: g.cfg.Clock(),
			ContainedInsurer: relaysReferencePayerBytes(g.cfg.OriginationProfile),
			PayerOrgEntry:    relaysReferencePayerBytes(g.cfg.OriginationProfile), // payer Org as a resolvable PAS bundle entry (br-payer findInBundle)
			Payer:            st.payer,
			// The amendment states the facts the resume request states, or —
			// when it states none — the facts the pended submission's request
			// stated (the requester's own earlier statement, pinned at
			// run-to-PENDED); its certificationType is always the resume
			// request's (the builder refuses one required and not stated). The
			// prior Claim it carries is the submitted Claim, read off the bytes
			// the submission's leg sent and carried as sent — never rebuilt; the
			// infoChanged marker is derived from it by the builder.
			PASClaimFacts:     amend.facts,
			CertificationType: amend.certificationType,
			PriorClaim:        st.submitted.prior,
			// The payer's own pend: the amended QR is linked to the items it
			// asks the QR for, and to no other.
			Pend:       st.submitted.pendFor(route),
			ReportType: reportTypeFor(route, amend.reportType),
		}, st.requester)
		if err != nil {
			pasBuildFailure(w, r, err, "build update bundle failed")
			return nil, nil, true, nil
		}
		recordReportTypeNotCarried(ctx, amend.reportType, updateBundle)
		// Carry-intact guard: BEFORE the chain runs (pasStep2122Up's restore cannot itself tell
		// "never carried" from "carried, then stripped"), refuse a payload that no
		// longer bears content THIS pend's own loss record declares carried.
		pasUpdateID := ExchangeIdentity{CorrelationID: updateCorr, LegType: "pas-claim-update", Counterpart: st.recipient}
		if !g.guardPendCarry(r.Context(), w, st, route, updateBundle, pasUpdateID) {
			return nil, nil, true, nil
		}
		var evidenceEdits []relay.EditID
		updateBundle, evidenceEdits, err = g.completeAuthoredPASRequest(ctx, updateBundle, pasQR, st.srJSON, st.coverageRef, st.sorID, st.member, g.contextRequesterRead)
		if err != nil {
			failEvidenceLinkage(ctx, w, err)
			return nil, nil, true, nil
		}
		sent, failed := g.sendLeg(ctx, r, legSend{
			Workstream: workstreamPA, Leg: "pas-claim-update", Recipient: st.recipient, PCI: st.pci, Corr: updateCorr, Route: &route,
			Build: &moduleBuild{
				Builder: relay.BuilderSDKPASUpdate, ContentType: "application/fhir+json", Body: updateBundle, InputEdits: evidenceEdits, Contract: "pa.pas",
				Check: func(_ string, body []byte) (int, string) {
					return g.validatePASAttachments(ctx, body, pasDTRLine, true, amendedSource.declaresOwn())
				},
			},
		})
		if failed != nil && !failed.FromLeg {
			writeJSON(w, failed.Status, map[string]string{"error": afterLegs(r.Context(), failed.Msg)})
			return nil, nil, true, nil
		}
		updateBundle = sent.Bytes
		if failed != nil {
			return updateBundle, nil, false, failed.Err
		}
		sentRoute = sent.Route
		return updateBundle, sent.Answer, false, nil
	})
	if handled {
		return false
	}
	if err != nil {
		if g.relayOriginationError(w, err) {
			return false
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), err.Error())})
		return false
	}
	route, targetLine = sentRoute, shnsdk.LineOf(sentRoute.Token)
	ctx = withFindingContext(ctx, findingContext{
		LegType: "pas-claim-update", CorrelationID: updateCorr, Seam: "originate", Whose: "peer",
	})
	if status, msg := g.validateFHIRPayerIngress(ctx, updateResp, targetLine, "pa.pas", st.payer); status != 0 {
		writeJSON(w, status, map[string]string{"error": afterLegs(r.Context(), msg)})
		return false
	}
	// The payer's answer to the amendment is reported as the payer gave it. UC-06's
	// distinctive is DTR fill + clinician attestation → Attested. AmendmentCorr is the
	// evidence the attestation re-POST leg ran. A re-pend is answered with its
	// continuation, which the caller continues rather than being told the request failed.
	wait, _ := pasWaitOf(r) // checked on the route's entry (waitOrFail)
	decision, status, msg, err := g.followDecision(ctx, r,
		pasSubmission{corr: updateCorr, route: route, bundleJSON: updateBundle, respJSON: updateResp},
		pasFollowInputs{pci: st.pci, patientRef: st.patientRef, member: st.member, sorID: st.sorID,
			recipient: st.recipient, orderRef: srRef, orderJSON: st.srJSON, wait: wait})
	if status != 0 {
		g.answerFollowFailure(r.Context(), w, status, msg, err)
		return false
	}
	if decision.Decision == PASDecisionApproved {
		if err := g.cfg.Store.StoreAuthNumber(srRef, decision.Parsed.PreAuthRef); err != nil {
			exchangeOf(r.Context()).answerUnusable()
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), "holder write failed (auth number)")})
			return false
		}
	}
	resp := decision.applyTo(uc03Resp{PARequired: true, AmendmentCorr: updateCorr, QRItems: st.filled, PendedItems: st.needed, Attested: true})
	// The org-attested base trace (1.1/3.1 from the seeded order) is a provider-data-only field;
	// On the demo lane st.qrAnswers is nil (omitempty) so this gate is byte-identical, but it keeps
	// the "every provider-data path gates on OriginationProfile" invariant explicit (review note).
	if g.cfg.OriginationProfile == "provider-data" {
		resp.QRAnswers = st.qrAnswers
	}
	writeJSON(w, http.StatusOK, resp)
	return true
}

// handleUC07 is the single-call patient-attestation path (FR-21), preserved for
// the harness + the platform's smoke gate + conformance.
func (g *Gateway) handleUC07(w http.ResponseWriter, r *http.Request) {
	if !waitOrFail(w, r) {
		return
	}
	// The patient's answer arrives in the caller's answer body, and a request
	// that states none is refused. A malformed body is rejected.
	var body struct {
		Answer string `json:"answer"`
	}
	r = ensureOriginationClaimInput(r)
	if tooLarge, err := shnsdk.DecodeJSONBody(w, r, &body); err != nil && !errors.Is(err, io.EOF) {
		if tooLarge {
			// The network's body limit: a size refusal, recorded as routing.
			exchangeOf(r.Context()).refusedFor(RefusalRouting, reasonRequestTooLarge)
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": afterLegs(r.Context(), "request body too large")})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": afterLegs(r.Context(), "bad request")})
		return
	}
	member, ok := g.scenarioMember(w, r, "uc07")
	if !ok {
		return
	}
	// The patient's answer is the request's to state, checked at the leg
	// that carries it, the patient-DTR exchange (completePatient).
	r = r.WithContext(withFindingContext(r.Context(), findingContext{
		LegType: "pas-claim", Seam: "originate", Whose: "own",
	}))
	// The single call resumes its own pend with an amendment in this request.
	r = routeAmendsItsOwnClaim(r)
	st, ok := g.scenarioToPend(w, r, "uc07", member)
	if !ok {
		return
	}
	g.completePatient(w, r, st, body.Answer)
}

// completePatient resumes a PENDED UC-07 PA: it runs the patient-DTR exchange
// (provider↔Hub↔PHG) to obtain the patient-authored, signature-attested item,
// amends the QR, builds the patient-attributed Provenance (FR-32) and ClaimUpdate,
// and asserts APPROVED — writing the approval on success. On failure it writes the
// HTTP error and returns false so the caller keeps the resume token. The score
// is the request's own answer, refused when it states none.
func (g *Gateway) completePatient(w http.ResponseWriter, r *http.Request, st pendState, score string) bool {
	ctx := r.Context()
	// This helper always resumes to the pas-claim-update leg, whichever caller
	// reached it (the single-call handleUC07 tags its own headline leg, pas-claim,
	// at entry; handleUC07Complete already tags pas-claim-update) — retag rather
	// than inherit, so a finding from a check below never carries the wrong leg.
	ctx = withFindingContext(ctx, findingContext{
		LegType: "pas-claim-update", Seam: "originate", Whose: "own",
	})
	// The order this authorization is about, as the participant's own system
	// names it — the reference the approval is filed under and the one the
	// continuation re-reads the order by. It was a per-scenario literal naming an
	// order no system held.
	srRef, refOK := resourceRef(st.srJSON)
	if !refOK {
		exchangeOf(r.Context()).answerUnusable()
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), "the member's open order carries no identity in the system of record")})
		return false
	}
	linkID := oswestryLinkID
	const uc07QRID = "qr-uc07"
	// UC-07 attests the HHA's free-text functional-status item (patient-entered),
	// NOT the 72148/lumbar oswestry item. The attested value is operator-supplied
	// (D-2RI-1); verdict-inert (the A4→A1 is the pend-resolution timer). Patient
	// analog of completeClinician's own attestation branch.
	// Patient analog of completeClinician's HHA branch: every G0151 lane attests the
	// HomeHealthAssessment's own free-text item, never the lumbar Oswestry linkId (see
	// that function's note). ValidatePatientAnswer is Oswestry-SCORE validation (a 0-100
	// integer) and is deliberately NOT applied to the free-text narrative.
	if !g.requireStatedAnswer(ctx, w, score, st.recipient, "patient-dtr") {
		return false
	}
	if g.attestsOnHHA() {
		linkID = hhaFunctionalStatusLinkID
	} else {
		// #5: fail fast on an invalid provided score before burning the sealed
		// patient-dtr leg — a clean 400 for the caller rather than an opaque round-trip
		// error.
		if err := shnsdk.ValidatePatientAnswer(oswestryLinkID, score); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": withCarriedLegs(ctx, "invalid patient answer: "+err.Error())})
			return false
		}
	}

	// --- Patient-DTR exchange: ask the Trust PHG to have the patient author + attest. ---
	phg, ok := g.cfg.Reg.LookupByRole("phg")
	if !ok {
		refuseOriginRouting(ctx, w, http.StatusUnprocessableEntity, msgNoPHG, reasonNoPHG)
		return false
	}
	pdReq, err := json.Marshal(patientDTRRequest{LinkID: linkID, Answer: score, PatientRef: st.patientRef})
	if err != nil {
		exchangeOf(r.Context()).answerUnusable()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": afterLegs(r.Context(), "build patient-dtr request failed")})
		return false
	}
	pdCorr := g.cfg.CorrelationGen()
	sent, failed := g.sendLeg(ctx, r, legSend{
		Workstream: workstreamPA, Leg: "patient-dtr", Recipient: phg.ID, PCI: st.pci, Corr: pdCorr,
		Sealed: sealRequest(relay.BuilderSDKPatientDTR, pdReq, "application/json"),
	})
	pdRespJSON := sent.Answer
	if failed != nil {
		err := failed.Err
		if g.relayOriginationError(w, err) {
			return false
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), "patient-dtr exchange failed: "+err.Error())})
		return false
	}
	var pdResp patientDTRResponse
	if err := json.Unmarshal(pdRespJSON, &pdResp); err != nil {
		exchangeOf(r.Context()).answerUnusable()
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), "parse patient-dtr response failed")})
		return false
	}

	// Amend the QR with the patient-authored attested item (FR-21).
	amendedSource := st.qrSource.withAmendment(pdResp.AttestedItem, "").withQRID(uc07QRID)
	amendedQR, err := amendedSource.buildAtLine(st.dtrLine)
	if err != nil {
		log.Printf("completePatient: amend qr failed (linkId %s): %v", linkID, err)
		exchangeOf(r.Context()).answerUnusable()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": afterLegs(r.Context(), "amend qr failed")})
		return false
	}
	if status, msg := g.validateDTRQuestionnaireResponse(ctx, amendedQR, st.dtrLine, amendedSource.declaresOwn()); status != 0 {
		writeJSON(w, status, map[string]string{"error": afterLegs(r.Context(), msg)})
		return false
	}
	// Provenance attributes the patient-authored QR to the PATIENT (FR-32, source=patient).
	provJSON, err := shnsdk.BuildProvenanceRecord(shnsdk.ProvenanceInputs{Target: "QuestionnaireResponse/" + uc07QRID, Agent: st.patientRef, Recorded: g.cfg.Clock()})
	if err != nil {
		exchangeOf(r.Context()).answerUnusable()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": afterLegs(r.Context(), "build provenance failed")})
		return false
	}
	if status, msg := g.validateFHIRForContract(ctx, provJSON, "egress", "pa.dtr", st.dtrLine, ""); status != 0 {
		writeJSON(w, status, map[string]string{"error": afterLegs(r.Context(), msg)})
		return false
	}
	// Everything the amendment's build needs from the resume request, read
	// and checked here, at the amendment's build: after the patient-DTR
	// exchange, which needs none of it and stands whatever this refuses.
	amend, ok := g.resumeAmendmentOrFail(w, r, st)
	if !ok {
		return false
	}
	// The route resumeAmendmentOrFail selected at the pin.
	route := amend.route
	targetLine := shnsdk.LineOf(route.Token)
	pasDTRLine, err := amendmentDTRLine(st, route)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), err.Error())})
		return false
	}
	pasQR, err := amendedSource.buildAtLine(pasDTRLine)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), err.Error())})
		return false
	}
	pasProviderJSON, providerOK := g.pasProviderOrFail(w, r, st.recipient, "pas-claim-update", st.srJSON, st.requester...)
	if !providerOK {
		return false
	}
	pasMemberSystem, pstatus, pmsg := g.pasMemberSystem(st.memberSystem, st.member)
	if pstatus != 0 {
		writeJSON(w, pstatus, map[string]string{"error": afterLegs(r.Context(), pmsg)})
		return false
	}
	// The route the amendment was sent on, which what follows reads.
	sentRoute := route
	updateCorr, updateBundle, updateResp, handled, err := g.sendAmendment(st.recipient, func(updateCorr string) ([]byte, []byte, bool, error) {
		ctx := withFindingContext(ctx, findingContext{
			LegType: "pas-claim-update", CorrelationID: updateCorr, Seam: "originate", Whose: "own",
		})
		updateBundle, err := buildModuleOnePASUpdate(route.BuildLine, shnsdk.ConformantClaimUpdateInputs{
			QR: pasQR, SR: st.srJSON, Provider: pasProviderJSON, Coverage: st.coverage, CoverageParties: st.coverageParties, Insurer: st.insurer, PatientRef: st.patientRef, CoverageRef: st.coverageRef, MemberID: st.member, MemberIDSystem: pasMemberSystem,
			Provenance: provJSON, DiagnosticReport: nil, Corr: updateCorr, OriginalCorr: st.pasCorr, Created: g.cfg.Clock(),
			ContainedInsurer: relaysReferencePayerBytes(g.cfg.OriginationProfile),
			PayerOrgEntry:    relaysReferencePayerBytes(g.cfg.OriginationProfile), // payer Org as a resolvable PAS bundle entry (br-payer findInBundle)
			Payer:            st.payer,
			// The amendment states the facts the resume request states, or —
			// when it states none — the facts the pended submission's request
			// stated (the requester's own earlier statement, pinned at
			// run-to-PENDED); its certificationType is always the resume
			// request's (the builder refuses one required and not stated). The
			// prior Claim it carries is the submitted Claim, read off the bytes
			// the submission's leg sent and carried as sent — never rebuilt; the
			// infoChanged marker is derived from it by the builder.
			PASClaimFacts:     amend.facts,
			CertificationType: amend.certificationType,
			PriorClaim:        st.submitted.prior,
			// The payer's own pend: the amended QR is linked to the items it
			// asks the QR for, and to no other.
			Pend:       st.submitted.pendFor(route),
			ReportType: reportTypeFor(route, amend.reportType),
		}, st.requester)
		if err != nil {
			pasBuildFailure(w, r, err, "build update bundle failed")
			return nil, nil, true, nil
		}
		recordReportTypeNotCarried(ctx, amend.reportType, updateBundle)
		// The same pre-chain carry-intact guard completeClinician's sibling
		// leg runs — both resume sites, or the guard is only half wired.
		pasUpdateID := ExchangeIdentity{CorrelationID: updateCorr, LegType: "pas-claim-update", Counterpart: st.recipient}
		if !g.guardPendCarry(r.Context(), w, st, route, updateBundle, pasUpdateID) {
			return nil, nil, true, nil
		}
		var evidenceEdits []relay.EditID
		updateBundle, evidenceEdits, err = g.completeAuthoredPASRequest(ctx, updateBundle, pasQR, st.srJSON, st.coverageRef, st.sorID, st.member, g.contextRequesterRead)
		if err != nil {
			failEvidenceLinkage(ctx, w, err)
			return nil, nil, true, nil
		}
		sent, failed := g.sendLeg(ctx, r, legSend{
			Workstream: workstreamPA, Leg: "pas-claim-update", Recipient: st.recipient, PCI: st.pci, Corr: updateCorr, Route: &route,
			Build: &moduleBuild{
				Builder: relay.BuilderSDKPASUpdate, ContentType: "application/fhir+json", Body: updateBundle, InputEdits: evidenceEdits, Contract: "pa.pas",
				Check: func(_ string, body []byte) (int, string) {
					return g.validatePASAttachments(ctx, body, pasDTRLine, true, amendedSource.declaresOwn())
				},
			},
		})
		if failed != nil && !failed.FromLeg {
			writeJSON(w, failed.Status, map[string]string{"error": afterLegs(r.Context(), failed.Msg)})
			return nil, nil, true, nil
		}
		updateBundle = sent.Bytes
		if failed != nil {
			return updateBundle, nil, false, failed.Err
		}
		sentRoute = sent.Route
		return updateBundle, sent.Answer, false, nil
	})
	if handled {
		return false
	}
	if err != nil {
		if g.relayOriginationError(w, err) {
			return false
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), err.Error())})
		return false
	}
	route, targetLine = sentRoute, shnsdk.LineOf(sentRoute.Token)
	ctx = withFindingContext(ctx, findingContext{
		LegType: "pas-claim-update", CorrelationID: updateCorr, Seam: "originate", Whose: "peer",
	})
	if status, msg := g.validateFHIRPayerIngress(ctx, updateResp, targetLine, "pa.pas", st.payer); status != 0 {
		writeJSON(w, status, map[string]string{"error": afterLegs(r.Context(), msg)})
		return false
	}
	// UC-07 is patient attestation → Attested. Reference-payer UC-07 (L8000) → A1 approve
	// directly (no pend); the amendment-resolution path is shared with UC-04/06. AmendmentCorr is
	// the evidence the attestation re-POST leg ran. A payer that re-pends is answered with its
	// continuation.
	wait, _ := pasWaitOf(r) // checked on the route's entry (waitOrFail)
	decision, status, msg, err := g.followDecision(ctx, r,
		pasSubmission{corr: updateCorr, route: route, bundleJSON: updateBundle, respJSON: updateResp},
		pasFollowInputs{pci: st.pci, patientRef: st.patientRef, member: st.member, sorID: st.sorID,
			recipient: st.recipient, orderRef: srRef, orderJSON: st.srJSON, wait: wait})
	if status != 0 {
		g.answerFollowFailure(r.Context(), w, status, msg, err)
		return false
	}
	if decision.Decision == PASDecisionApproved {
		if err := g.cfg.Store.StoreAuthNumber(srRef, decision.Parsed.PreAuthRef); err != nil {
			exchangeOf(r.Context()).answerUnusable()
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": afterLegs(r.Context(), "holder write failed (auth number)")})
			return false
		}
	}
	resp := decision.applyTo(uc03Resp{PARequired: true, AmendmentCorr: updateCorr, QRItems: st.filled, PendedItems: st.needed, Attested: true})
	// The org-attested base trace (1.1/3.1 from the seeded order) is a provider-data-only field;
	// On the demo lane st.qrAnswers is nil (omitempty) so this gate is byte-identical, but it keeps
	// the "every provider-data path gates on OriginationProfile" invariant explicit (review note).
	if g.cfg.OriginationProfile == "provider-data" {
		resp.QRAnswers = st.qrAnswers
	}
	writeJSON(w, http.StatusOK, resp)
	return true
}

// startResp is the /scenario/<uc>/start JSON: the PA ran to PENDED and is parked
// under resumeToken awaiting the attestation.
type startResp struct {
	Pended      bool     `json:"pended"`
	Needed      []string `json:"needed"`
	ResumeToken string   `json:"resumeToken"`
}

// handleUC06Start runs UC-06 to PENDED and parks it under a resume token.
func (g *Gateway) handleUC06Start(w http.ResponseWriter, r *http.Request) {
	member, ok := g.scenarioMember(w, r, "uc06")
	if !ok {
		return
	}
	r = r.WithContext(withFindingContext(r.Context(), findingContext{
		LegType: "pas-claim", Seam: "originate", Whose: "own",
	}))
	st, ok := g.scenarioToPend(w, r, "uc06", member)
	if !ok {
		return
	}
	token := g.storePending(st)
	writeJSON(w, http.StatusOK, startResp{Pended: true, Needed: st.needed, ResumeToken: token})
}

// handleUC07Start runs UC-07 to PENDED and parks it under a resume token.
func (g *Gateway) handleUC07Start(w http.ResponseWriter, r *http.Request) {
	member, ok := g.scenarioMember(w, r, "uc07")
	if !ok {
		return
	}
	r = r.WithContext(withFindingContext(r.Context(), findingContext{
		LegType: "pas-claim", Seam: "originate", Whose: "own",
	}))
	st, ok := g.scenarioToPend(w, r, "uc07", member)
	if !ok {
		return
	}
	token := g.storePending(st)
	writeJSON(w, http.StatusOK, startResp{Pended: true, Needed: st.needed, ResumeToken: token})
}

// resumeReq is the body of /complete and /cancel.
type resumeReq struct {
	ResumeToken string `json:"resumeToken"`
	Answer      string `json:"answer"`
	NPI         string `json:"npi"`
}

// handleUC06Complete resumes a parked UC-06 PA with the operator's clinician
// attestation. The token is deleted only on success (a ClaimUpdate failure leaves
// it parked so the operator can retry).
func (g *Gateway) handleUC06Complete(w http.ResponseWriter, r *http.Request) {
	if !waitOrFail(w, r) {
		return
	}
	var body resumeReq
	r = ensureOriginationClaimInput(r)
	if _, err := shnsdk.DecodeJSONBody(w, r, &body); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": afterLegs(r.Context(), "bad request")})
		return
	}
	st, ok := g.loadPending(body.ResumeToken)
	if !ok || st.scenario != "uc06" {
		exchangeOf(r.Context()).refusedFor(RefusalRouting, reasonScenarioNoPendingScenario)
		writeJSON(w, http.StatusNotFound, map[string]string{"error": afterLegs(r.Context(), string(reasonScenarioNoPendingScenario))})
		return
	}
	r = r.WithContext(withFindingContext(r.Context(), findingContext{
		LegType: "pas-claim-update", Seam: "originate", Whose: "own",
	}))
	if !requireValidStatedNPI(r.Context(), w, body.NPI) {
		return
	}
	if g.completeClinician(w, withStatedClinician(r, body.NPI), st, body.Answer) {
		g.dropPending(body.ResumeToken)
	}
}

// handleUC07Complete resumes a parked UC-07 PA with the patient's attestation.
func (g *Gateway) handleUC07Complete(w http.ResponseWriter, r *http.Request) {
	if !waitOrFail(w, r) {
		return
	}
	var body resumeReq
	r = ensureOriginationClaimInput(r)
	if _, err := shnsdk.DecodeJSONBody(w, r, &body); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": afterLegs(r.Context(), "bad request")})
		return
	}
	st, ok := g.loadPending(body.ResumeToken)
	if !ok || st.scenario != "uc07" {
		exchangeOf(r.Context()).refusedFor(RefusalRouting, reasonScenarioNoPendingScenario)
		writeJSON(w, http.StatusNotFound, map[string]string{"error": afterLegs(r.Context(), string(reasonScenarioNoPendingScenario))})
		return
	}
	r = r.WithContext(withFindingContext(r.Context(), findingContext{
		LegType: "pas-claim-update", Seam: "originate", Whose: "own",
	}))
	if g.completePatient(w, r, st, body.Answer) {
		g.dropPending(body.ResumeToken)
	}
}

// handleScenarioCancel drops a parked PA (the PA stays PENDED at the payer; the
// demo just abandons it). Idempotent — dropping an absent token is still 200.
func (g *Gateway) handleScenarioCancel(w http.ResponseWriter, r *http.Request) {
	var body resumeReq
	r = ensureOriginationClaimInput(r)
	if _, err := shnsdk.DecodeJSONBody(w, r, &body); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": afterLegs(r.Context(), "bad request")})
		return
	}
	g.dropPending(body.ResumeToken)
	writeJSON(w, http.StatusOK, map[string]bool{"cancelled": true})
}

// amendmentDTRLine is the DTR line an amendment's QuestionnaireResponse attachment
// is built and checked at: the one paired with the pend's pinned line, or, when
// the amendment is carried away from the pin (route.Pinned), the one paired with
// the line it is built at, so the bundle never mixes lines.
func amendmentDTRLine(st pendState, route legRoute) (string, error) {
	if route.Pinned == "" {
		return st.pasDTRLine, nil
	}
	return pairedDTRLine(route.BuildLine)
}
