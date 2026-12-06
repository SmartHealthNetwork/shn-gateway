//go:build !shn_coreonly

// workstream_pa_ingress.go — the DaVinciIngress origination driver: the second origination driver over
// OriginateLeg. Terminates the three inbound Da Vinci protocols, resolves+inlines prefetch
// (CRD), drives OriginateLeg per call through the ExchangeStore seam, and wraps each response
// back into its native envelope. Mounted on the provider role when Config.IngressEnabled.
package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// prefetchValues returns a CDS Hooks request's prefetch values in key order,
// null values left out: an external payor Organization arrives as another
// prefetch value (a resource, or an entry of a Bundle value), so the CRD
// ingress resolves against them (carriedRefs). A request may carry the same
// record under two keys.
func prefetchValues(prefetch map[string][]byte) [][]byte {
	keys := make([]string, 0, len(prefetch))
	for k := range prefetch {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([][]byte, 0, len(prefetch))
	for _, key := range keys {
		v := bytes.TrimSpace(prefetch[key])
		if len(v) == 0 || string(v) == "null" {
			continue
		}
		out = append(out, v)
	}
	return out
}

// noCoverageInRequestOrSoR refuses a request with no coverage to route by when
// the system of record holds the member: a null coverage prefetch or parameter,
// or none the system holds. The protocol tells partners that this reason begins
// the refusal, so its text is pinned byte for byte.
const noCoverageInRequestOrSoR = "no coverage in request or system of record"

// The refusals of a request whose own bytes no certified translation carries
// to the payer's line, when the participant requires a shared line
// (Config.RequireSharedLine).
const (
	msgCRDLineUnchanged = "the CDS Hooks request cannot be carried to the payer's line unchanged"
	msgDTRLineUnchanged = "the questionnaire-package request cannot be carried to the payer's line unchanged"
	// msgDTRCallLineUnchanged: the same, for a DTR client's $expand or error
	// report.
	msgDTRCallLineUnchanged = "the DTR call cannot be carried to the payer's line unchanged"
)

// crdIngressRecipient routes a prepared CDS Hooks request by the coverage it
// carries (FR-G40; no default): a bare Coverage or a Bundle of Coverages that
// name one payer. The payer's Organization is looked up among the request's
// own prefetch values and, for a coverage read from the system of record, in
// that system; for one read through the request's fhirServer, there (one
// read of each, up to five, fhirServerPayor). For a coverage the EHR sent
// naming its payor by reference alone (as the coverage template, which asks
// for no _include, lets it), the Organization is read only to route
// (sentPayorResolver): a payor nothing resolves is refused 422 with its
// reason and the remedy that would resolve that reference (unresolvedPayor), a refused
// fhirServer read of it with the read's status and reason under that
// coverage's prefix (sentPayorRefusal), and a failed system-of-record read
// with the system-of-record failure status.
func (g *Gateway) crdIngressRecipient(ctx context.Context, prepared crdIngressRequest) (string, int, string, refusalReason) {
	coverage, carried := prepared.values["coverage"]
	switch {
	case !carried && prepared.coverageStatus != 0:
		return "", prepared.coverageStatus, prepared.coverageMsg, prepared.coverageReason
	case !carried || string(bytes.TrimSpace(coverage)) == "null":
		// CDS Hooks' 412: the service could not obtain the data the request
		// left out (a null coverage prefetch, or none the system holds).
		return "", http.StatusPreconditionFailed, noCoverageInRequestOrSoR, reasonNoCoverage
	}
	// The payor is resolved among the prefetch values first (a coverage the
	// system of record supplied among them, with the records its search
	// included), by fullUrl or Type/id; matches that do not name one payer
	// are refused, never picked (bundleref.go).
	refs := &payorRefs{local: carriedRefs(prefetchValues(prepared.values)), disagree: payorDisagreesInRequest}
	if prepared.coverageFromSoR {
		refs.disagree = payorDisagreesWithSearch
	}
	readErr := new(error)
	fhirStatus, fhirMsg := new(int), new(string)
	if prepared.fhirServer != nil {
		// A payor the read through fhirServer did not resolve is read there
		// once more: the only other place that coverage's references live.
		refs.next, fhirStatus, fhirMsg = g.fhirServerPayor(ctx, prepared.fhirServer)
	}
	if prepared.coverageFromSoR {
		refs.next, readErr = sorReferenceCallback(ctx, g.cfg.SoR)
	}
	sent := !prepared.coverageFromSoR && prepared.fhirServer == nil
	unresolved := new(unresolvedPayor)
	if sent {
		// A coverage the EHR sent: a payor reference the request's own
		// resources do not answer is read only to route (sentPayorResolver).
		refs.next, unresolved, fhirStatus, fhirMsg, readErr = g.sentPayorResolver(ctx, prepared.sentPayor)
	}
	recipient, _, status, msg, reason := g.recipientForCoverages(coverageResources(coverage), refs)
	// A failed or refused read decides only when no payer is found: the
	// record it could not read may have named it (unknown is not empty).
	// A payor with an identifier of its own is never read (payorRefs.named).
	if status != 0 && *readErr != nil {
		status, msg := SoRFailureResponse(*readErr)
		return "", status, msg, ""
	}
	if status != 0 && *fhirStatus != 0 {
		if sent {
			// The request carried a coverage: its refusal is that coverage's
			// (no payer identifier), with the read's reason and status.
			return "", *fhirStatus, sentPayorRefusal(*fhirMsg), reasonNoPayerIdentifier
		}
		return "", *fhirStatus, *fhirMsg, reasonNoCoverageToRouteBy
	}
	if sent && msg == noPayerIdentifier {
		// An Organization or urn reference nothing resolved names the
		// remedy that resolves it (unresolvedPayor); another kind of payor
		// keeps the bare text. A resolved payor with no payer identifier
		// already says why (recipientForCoverages).
		return "", status, unresolved.refusal(msg), reason
	}
	return recipient, status, msg, reason
}

// handleIngressMetadata serves the provider ingress CapabilityStatement
// (FR-37 per-role). Public like the payer's
// /metadata — a conformance statement is discovery surface, not PHI.
func (g *Gateway) handleIngressMetadata(w http.ResponseWriter, _ *http.Request) {
	// D1a: the published conformance surface names THE DECLARED SET, single-sourced
	// through the same accessor selection and the registry stamp read — a gateway
	// cannot advertise one set and route on another.
	b, err := shnsdk.BuildProviderIngressCapabilityStatement(g.cfg.Clock(), g.declaredContractVersions())
	if err == nil {
		// The ingress serves a DTR client's ValueSet $expand and
		// $log-questionnaire-errors report (workstream_pa_dtr_terminology.go),
		// so it states them.
		b, err = shnsdk.WithDTRExpandAndErrorLog(b)
	}
	if err != nil {
		// The gateway's own fault: marked so, the text answer kept.
		w.Header().Set(RefusalHeader, RefusalMarkFault)
		http.Error(w, "capability statement build failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/fhir+json")
	_, _ = w.Write(b)
}

func (g *Gateway) handleCDSDiscovery(w http.ResponseWriter, r *http.Request) {
	if g.routeScopeRefused(w, r, scopeCDSService) {
		return
	}
	body, err := g.cdsDiscoveryJSON()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "build discovery failed"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// handleCRDIngress terminates a CDS Hooks request from the EHR at
// POST /cds-services/{id}: {id} must be an advertised service (404 otherwise)
// and the request's hook must be that service's hook (400 otherwise). The hook
// picks the leg (order-sign and order-select ride crd-order-select;
// order-dispatch rides crd-order-dispatch). The handler subject-binds the
// request, carries the EHR's own bytes (with the callback removed, a coverage
// read through the removed fhirServer to route by carried and, when the
// participant opts in to enrichment, absent prefetch obtained from its system
// of record), threads a
// metadata-only Exchange, and relays the payer's answer back to the EHR exactly
// once it meets the CDS Hooks response rules.
func (g *Gateway) handleCRDIngress(w http.ResponseWriter, r *http.Request) {
	w, scope := g.withScope(w, relay.RoleRequester)
	if g.routeScopeRefused(w, r, scopeCDSService) {
		return
	}
	svc, offered, known := g.advertisedCDSServiceByID(r.PathValue("id"))
	if !known {
		exchangeOf(r.Context()).refusedFor(RefusalRouting, reasonCRDUnknownService)
		writeJSON(w, http.StatusNotFound, map[string]any{"error": string(reasonCRDUnknownService) + " " + strconv.Quote(r.PathValue("id")), "offered": offered})
		return
	}
	legType := svc.Leg
	scope.leg = legType
	exchangeOf(r.Context()).leg(legType)
	exchangeOf(r.Context()).operation(svc.Hook)
	builder, ok := g.ingressBuilder(w, r, legType)
	if !ok {
		return
	}
	// Tag the leg for every check before routing; the correlation id is added
	// once the leg is routed.
	r = r.WithContext(withFindingContext(r.Context(), findingContext{LegType: legType, Seam: "provider-ingress", Whose: "own"}))
	body, ok := readIngressBody(w, r, shnsdk.MaxRequestBytes)
	if !ok {
		return
	}
	if !moduleCRDCallback(w, builder, body) {
		return
	}
	var head struct {
		Hook string `json:"hook"`
	}
	// A hook of the wrong type is decided, once, with every other value of
	// the wrong type when the request is read for its subject below.
	err := decodeMessage(body, &head)
	if err != nil && !valueTypeError(err) {
		exchangeOf(r.Context()).refusingFor(unreadableRule(err), reasonCRDRequestUnreadable)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": string(reasonCRDRequestUnreadable)})
		return
	}
	// A hook other than the service's is the request's own shape: below strict
	// it is carried on the leg of the service the EHR addressed. The payer's
	// gateway picks its service by the body's hook and refuses, at every level,
	// a hook that leg does not carry (selectCRDService).
	if err == nil && head.Hook != svc.Hook && g.guard(r.Context(), KindContent, RuleRequestShape, body) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("CDS service %s is for hook %s, not %s", svc.ID, svc.Hook, strconv.Quote(head.Hook))})
		return
	}
	// Bind the subject — every patient reference must resolve to one pci.
	pci, status, msg := g.ingressCRDSubjectPCIContext(r.Context(), body)
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	member := g.memberForPCI(body)
	// Keep the EHR's bytes; remove the callback and, under enrichment, add the
	// prefetch values it left out, from this participant's own system of record.
	prepared, status, msg := g.ingressEnsureSelfContainedContext(r.Context(), legType, body, member)
	if status != 0 {
		if status == http.StatusPreconditionFailed {
			// No coverage to route by could be obtained: a routing refusal.
			exchangeOf(r.Context()).routedFor(status, reasonNoCoverageToRouteBy)
		}
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	recipient, status, msg, reason := g.crdIngressRecipient(r.Context(), prepared)
	if status != 0 {
		exchangeOf(r.Context()).routedFor(status, reason)
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	// A coverage read through the request's own fhirServer is carried
	// (E-07) once routing has used it: the request is built now, after any
	// payor Organization read routing made. A request refused above builds
	// nothing and sends nothing.
	if status, msg := g.carryFHIRServerCoverage(&prepared); status != 0 {
		if isFillFenced(msg) {
			// What the carry writes is inserted (E-07): its fence is the
			// fidelity of this gateway's own edit.
			recordAnotherPatients(r.Context(), true)
		}
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	// Route selection (select-before-build promotion, site census 2026-08-14). This site
	// relays bytes the PARTNER built, so OriginateLeg's arm-1-only backfill would
	// normally be the honest posture (its own comment: an arm-2/3 token would
	// mis-stamp already-built bytes). For pa.crd that rationale is VACUOUS: pa.crd
	// bytes are LINE-INERT by verified derivation — workstream_pa_compat.go's 2.0->2.1 and
	// 2.1->2.2 rows are identity, live-re-derived against the real CRD
	// StructureDefinitions — so stamping the routed line is exactly as truthful
	// for partner-built CDS Hooks JSON as for our own. RE-ADJUDICATION TRIGGER —
	// this promotion must be re-opened, not silently carried, if EITHER (a) a
	// future CRD delta makes a line behaviorally distinguishable, OR (b) this
	// site starts relaying partner content outside the derivation's scope: the
	// line-inertness claim is PRODUCE-IFF, established over the four
	// sub-extensions sdk/crd.go's own producer/consumer touch, and a partner's
	// bytes are broader than that — a partner exercising CRD fields SHN neither
	// builds nor reads is not covered by it. Selection precedes the exchange so a
	// refusal costs no Exchange record.
	child := g.ingressCorrelation(w, r)
	route, ok := g.selectLegLineOrFail(r.Context(), w, recipient, legType, child, carriedRequest)
	if !ok {
		return
	}
	r = r.WithContext(withFindingContext(r.Context(), findingContext{
		LegType: legType, CorrelationID: child, Seam: "provider-ingress", Whose: "own",
	}))
	// Validation posture UNCHANGED: this driver $validates nothing on egress (it
	// relays a partner's envelope), and the promotion adds no enforcement point.
	// The CDS Hooks request is the same at every line, so the walk changes no
	// byte; a walk that would change one is not applied: the request is carried
	// as sent. The walk
	// reads the bytes this gateway sends (the callback removed, obtained
	// prefetch added), never the EHR's raw request. A module client's request
	// is the gateway's own, sent as its module built it.
	if prepared.request, ok = sealModuleRequest(w, builder, prepared.request, body); !ok {
		return
	}
	requestKey := contentRequestKey(legType, Content{Payload: prepared.request, Carried: true, OnBehalf: builder != ""})
	sent, terr := relay.Transmit(prepared.request, relay.Check(requestKey))
	if terr != nil {
		g.ownershipRefused(requestKey, terr)
		writeOwnershipFault(w)
		return
	}
	adapted, _, recordWalk, aerr := g.egressWalk(route, sent, ExchangeIdentity{CorrelationID: child, LegType: legType, Counterpart: recipient})
	if aerr != nil {
		writeJSON(w, adaptFailureStatus(aerr), map[string]string{"error": aerr.Error()})
		return
	}
	if !bytes.Equal(adapted, sent) {
		// No certified translation of the EHR's own bytes reaches the payer's
		// line: they are carried as sent, at the line they are in, and the
		// carry is recorded (OriginateLeg). The participant's own setting
		// refuses the pair as routing instead.
		if g.cfg.RequireSharedLine {
			exchangeOf(r.Context()).routedFor(http.StatusUnprocessableEntity, reasonCRDLineUnchanged)
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": msgCRDLineUnchanged})
			return
		}
		route = route.asSent()
	} else if err := recordWalk(); err != nil {
		writeJSON(w, adaptFailureStatus(err), map[string]string{"error": err.Error()})
		return
	}
	// The request is routed and carried: record the prefetch values it is
	// carried without (below strict), under the routed leg's correlation id.
	prepared.carried.record(r.Context())
	// One Exchange, one leg (the EHR owns grouping in pure pass-through).
	ex := g.exchanges.Begin(workstreamPA)
	request := prepared.request
	// The media type the payer stated for its answer, relayed to the EHR with it.
	var answerType string
	var stated statedAnswer
	respJSON, err := g.OriginateLeg(withStatedAnswerSink(withAnswerMediaTypeSink(r.Context(), &answerType), &stated), r, recipient, legType, pci, child, "",
		Content{WorkstreamType: workstreamPA, ProfileID: route.Token, Route: routeInfoFor(route), Payload: request, Carried: true, OnBehalf: builder != ""})
	leg := Leg{Type: legType, Physics: legPhysics(legType),
		Content: Content{WorkstreamType: workstreamPA, ProfileID: route.Token, Route: routeInfoFor(route), Payload: request, Carried: true, OnBehalf: builder != ""}, Subjects: []string{pci}}
	if err != nil {
		g.recordLeg(ex.ID, leg.Project(child, "error"))
		// The recipient answered non-2xx — relay its framed answer verbatim (Content-Type
		// from the frame; a non-empty answer stating none is application/fhir+json) via
		// the shared origination helper.
		if g.relayOriginationError(w, err) {
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	// The payer's answer is relayed exactly once it meets the CDS Hooks response
	// rules at the routed line; the outcome label is read from its coverage
	// information (metadata; never clinical content).
	outcome, status, msg := g.crdAnswerOutcome(r.Context(), respJSON, shnsdk.LineOf(route.Token))
	if status != 0 {
		g.recordLeg(ex.ID, leg.Project(child, "error"))
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	g.recordLeg(ex.ID, leg.Project(child, outcome))
	ct := cdsAnswerMediaType(answerType, g.framesItsSystemsAnswerType(recipient))
	g.writeRelayedAnswer(w, stated, ct, relay.Exact(relay.NewBody(respJSON, relay.OriginPeerFrame), ct),
		relay.Key{Leg: legType, Role: relay.RoleRequester, Direction: relay.DirectionResponse, Outcome: relay.OutcomeAnswered})
}

// handleDTRIngress terminates an EHR's $questionnaire-package request and
// carries the EHR's own Parameters to the payer on the
// dtr-questionnaire-fetch leg, naming the operation in the request frame:
// exactly as sent, or, when the participant opts in to enrichment, with the
// patient's Coverage and Patient added from its system of record when the
// request carries none (prepareDTRPackageRequest). Every resource is bound to
// one patient, the request is routed by every coverage it carries (or, when
// it carries none, by the one its system of record holds), a payer that does not
// accept framed DTR operations is refused before anything is sent, and the
// payer's answer is checked at this gateway's conformance level against the
// candidate lines (carriedAnswerRefused) and relayed to the EHR exactly, or,
// from a payer answering in another DTR line's names and with module 2 on,
// carried across to this gateway's one declared line (adaptAnswer, E-08). The
// ingress does not invoke the Populator: the EHR's own DTR application
// populates.
func (g *Gateway) handleDTRIngress(w http.ResponseWriter, r *http.Request) {
	// The adaptive rounds share this route and leg; the pattern the mux
	// matched decides which operation the call is.
	switch r.Pattern {
	case patternDTRNextQuestionPayer, patternDTRNextQuestionFetchServer, patternDTRNextQuestionPlain:
		g.handleDTRNextQuestionIngress(w, r)
		return
	}
	const legType = "dtr-questionnaire-fetch"
	w, scope := g.withScope(w, relay.RoleRequester)
	scope.leg = legType
	w = &fhirOperationWriter{w}
	if g.routeScopeRefused(w, r, scopeDTR) {
		return
	}
	// Named once the caller is authenticated, as on the other routes.
	exchangeOf(r.Context()).leg(legType)
	builder, ok := g.ingressBuilder(w, r, legType)
	if !ok {
		return
	}
	// Tag the leg for every check before routing; the correlation id is added
	// once the leg is routed.
	r = r.WithContext(withFindingContext(r.Context(), findingContext{LegType: legType, Seam: "provider-ingress", Whose: "own"}))
	body, ok := readIngressBody(w, r, shnsdk.MaxRequestBytes)
	if !ok {
		return
	}
	prepared, status, msg := g.prepareDTRPackageRouting(r.Context(), body)
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	// Route by every coverage the request carries (FR-G40; no default).
	recipient, payers, status, msg, reason := g.dtrIngressRecipient(r.Context(), prepared)
	if status != 0 {
		exchangeOf(r.Context()).routedFor(status, reason)
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	// A payer that has not declared framed DTR operations would drop the
	// operation header: refused before anything is sent.
	if status, msg := g.framedDTRRefusal(recipient); status != 0 {
		// Nothing to route the framed operation to: routing, as on the
		// $next-question route and module 1's origination.
		exchangeOf(r.Context()).refusedFor(RefusalRouting, reasonFramedDTRUnsupported)
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	// Select-before-send: the routed line is stamped on the request frame and
	// picks nothing in the EHR's bytes, which are carried as they are at every
	// line. The walk to the payer's line changes no byte of a questionnaire
	// request (envelopeEgressLegs); a walk that would change one is not
	// applied: the request is carried as sent.
	child := g.ingressCorrelation(w, r)
	route, ok := g.selectLegLineOrFail(r.Context(), w, recipient, legType, child, carriedRequest)
	if !ok {
		return
	}
	// Every routing rule has judged the request, the line it is carried at
	// included: an opt-in check that refuses it (prepareDTRPackageRequest's
	// held refusal) is answered now, recorded by that check's rule, before
	// anything is sent.
	if h := prepared.held; h != nil {
		exchangeOf(r.Context()).refusing(RefusalConformance)
		writeJSON(w, h.status, map[string]string{"error": h.msg})
		return
	}
	// Only now is the request filled (the Patient record, under enrichment)
	// and built: nothing is read for a request a routing rule refuses, and a
	// fill that refuses (the fill fence at every level, any other failure at
	// strict) is judged after every routing rule. The recipient's key, the
	// envelope's size and the leg's authorization are judged as it is sealed
	// and sent, after both.
	if status, msg := prepared.completeDTRRequest(r.Context()); status != 0 {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	r = r.WithContext(withFindingContext(r.Context(), findingContext{
		LegType: legType, CorrelationID: child, Seam: "provider-ingress", Whose: "own",
	}))
	// A module client's request is the gateway's own, sent as its module built it.
	if prepared.request, ok = sealModuleRequest(w, builder, prepared.request, body); !ok {
		return
	}
	requestKey := contentRequestKey(legType, Content{Payload: prepared.request, Carried: true, OnBehalf: builder != ""})
	sent, terr := relay.Transmit(prepared.request, relay.Check(requestKey))
	if terr != nil {
		g.ownershipRefused(requestKey, terr)
		writeOwnershipFault(w)
		return
	}
	adapted, _, recordWalk, aerr := g.egressWalk(route, sent, ExchangeIdentity{CorrelationID: child, LegType: legType, Counterpart: recipient})
	if aerr != nil {
		writeJSON(w, adaptFailureStatus(aerr), map[string]string{"error": aerr.Error()})
		return
	}
	if !bytes.Equal(adapted, sent) {
		// No certified translation of the EHR's own bytes reaches the payer's
		// line: they are carried as sent, at the line they are in, and the
		// carry is recorded (OriginateLeg). The participant's own setting
		// refuses the pair as routing instead.
		if g.cfg.RequireSharedLine {
			exchangeOf(r.Context()).routedFor(http.StatusUnprocessableEntity, reasonDTRLineUnchanged)
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": msgDTRLineUnchanged})
			return
		}
		route = route.asSent()
	} else if err := recordWalk(); err != nil {
		writeJSON(w, adaptFailureStatus(err), map[string]string{"error": err.Error()})
		return
	}
	// The request is routed and carried: record the Patient it is carried
	// without (below strict), under the routed leg's correlation id.
	prepared.carried.record(r.Context())
	ex := g.exchanges.Begin(workstreamPA)
	content := Content{WorkstreamType: workstreamPA, ProfileID: route.Token, Route: routeInfoFor(route),
		Payload: prepared.request, Carried: true, OnBehalf: builder != "", Operation: shnsdk.FrameOperationQuestionnairePackage,
		MediaType: carriedFHIRMediaType(r.Header.Get("Content-Type"))}
	var stated statedAnswer
	var answerType string
	pkgJSON, err := g.OriginateLeg(withStatedAnswerSink(withAnswerMediaTypeSink(r.Context(), &answerType), &stated), r, recipient, legType, prepared.pci, child, "", content)
	leg := Leg{Type: legType, Physics: legPhysics(legType), Content: content, Subjects: subjectsOf(prepared.pci)}
	if err != nil {
		g.recordLeg(ex.ID, leg.Project(child, "error"))
		// The recipient answered non-2xx — relay its framed answer verbatim (Content-Type
		// from the frame; a non-empty answer stating none is application/fhir+json) via
		// the shared origination helper.
		if g.relayOriginationError(w, err) {
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	// The payer's answer is judged as the PAS answers this ingress carries are,
	// whether or not module 2 then renames it: payload conformance at
	// this gateway's level, every payer alike. An empty answer (a 204, or a 2xx
	// with no body) carries no package to judge and is carried as sent.
	answerCtx := withFindingContext(r.Context(), findingContext{LegType: legType, CorrelationID: child, Seam: "provider-ingress", Whose: "peer"})
	if len(bytes.TrimSpace(pkgJSON)) > 0 && g.carriedAnswerRefused(answerCtx, w, pkgJSON, shnsdk.LineOf(route.Token), "pa.dtr", dtrOutputParametersProfile, payers) {
		g.recordLeg(ex.ID, leg.Project(child, "error"))
		return
	}
	// The answer reaches the EHR as it arrived, or, from a payer on another
	// DTR line and with module 2 on, under this gateway's line's parameter
	// names (E-08).
	// It keeps the media type the payer's system stated.
	ct := writableAnswerMediaType(answerType)
	answer, wrote, status, msg := g.adaptAnswer(r.Context(), dtrAnswerKey, pkgJSON, ct, route.Token,
		ExchangeIdentity{CorrelationID: child, LegType: legType, Counterpart: recipient})
	if status != 0 {
		g.recordLeg(ex.ID, leg.Project(child, "error"))
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	// The adaptive addresses the payer's gateway issued are re-keyed to this
	// gateway, so the client's next-question rounds stay on the network (E-12).
	rekeyed := g.rekeyPackageAnswer(r.Context(), answer, recipient, route.Token, stated, body)
	// Which payer issued each canonical the answer carries, at the line it
	// was carried at, so a later round naming its Questionnaire routes to
	// that payer (the issuer record, workstream_pa_dtr_issuer.go).
	g.recordDTRIssuers(pkgJSON, recipient, shnsdk.LineOf(route.Token))
	g.recordLeg(ex.ID, leg.Project(child, "ok"))
	g.writeRelayedAnswer(w, stated, ct, rekeyed, dtrAnswerKey)
	// The line the answer is written in, as adaptAnswer wrote it: the routed
	// one, or this gateway's own when E-08 carried it across, so evidence judges
	// the answer at its own line.
	exchangeOf(r.Context()).answerLine(wrote)
}

func (g *Gateway) handlePASIngress(w http.ResponseWriter, r *http.Request) {
	w, scope := g.withScope(w, relay.RoleRequester)
	w = &fhirOperationWriter{w}
	if g.routeScopeRefused(w, r, scopePASSubmit) {
		return
	}
	body, ok := readIngressBody(w, r, shnsdk.MaxRequestBytes)
	if !ok {
		return
	}
	// F-PB-INGRESS: discriminate $submit vs amended re-POST. A conformant $submit carrying
	// Claim.related[prior] is an AMENDMENT (FR-21) and MUST route the conformant UPDATE leg
	// (pas-claim-update) — its own provider-tpo PA-update authority + the FR-32 inbound
	// gate (conformantPASUpdateBind). Originating it as pas-claim would mis-bind the
	// authority/responder. An initial submit (no related[prior]) routes pas-claim. The
	// FR-32 Provenance/DR enforcement still fires DOWNSTREAM at the payer; the ingress only picks
	// the leg. One parse (F-B2 extractor) serves BOTH discrimination AND the corr-threading below.
	// It is read before the subject bind so every check is tagged with its leg.
	// A value of the wrong type outside Claim.related is the bundle's own shape:
	// below strict it is read past (the facts hold every value that fit), so an
	// amendment still picks the update leg; at strict the read fails as it always
	// has. Nothing is recorded here: the payer's gateway judges the update.
	f, fstatus, fmsg := readConformantPASUpdateFacts(body, func(rule string) bool {
		return g.conformance().Decide(KindContent, rule, VerdictInvalid) == Refuse
	})
	// An entry that cannot be read and could itself be a Claim, before any
	// Claim carrying related[] is read, may be the amendment's operative
	// Claim: which leg the request takes, and the authority it binds, cannot
	// be read (authority, at every level). One that cannot be a Claim leaves
	// the leg to the entries read.
	if fstatus == 0 && f.claimMayBeUnread {
		exchangeOf(r.Context()).refusingFor(RefusalAuthority, reasonPASAmendmentMayBeUnread)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errPASAmendmentMayBeUnread})
		return
	}
	leg := "pas-claim"
	if fstatus == 0 && f.relatedClaim != "" {
		leg = "pas-claim-update"
	}
	builder, ok := g.ingressBuilder(w, r, leg)
	if !ok {
		exchangeOf(r.Context()).leg(leg)
		return
	}
	// Tag the leg for every check before routing; the correlation id is added
	// once the leg is routed.
	r = r.WithContext(withFindingContext(r.Context(), findingContext{LegType: leg, Seam: "provider-ingress", Whose: "own"}))
	// A payer's base that names no registered payer is refused on routing
	// once the caller is authenticated, the body read (its Claim read only to
	// name the leg) and the builder header checked against that leg, before
	// the request's content is otherwise checked.
	if g.pasBaseRefused(w, r) {
		return
	}
	// Bind the subject across the conformant bundle (every patient reference → one pci). The
	// minimized ParseClaimBundle path is retired here — a real Da Vinci partner sends the full
	// conformant bundle (Patient + Coverage + payor Org + …), which ParseClaimBundle rejects. The
	// minimized pas-claim leg stays for the SDK / 8-scenario origination path (originate.go).
	pci, held, status, msg := g.ingressPASNativeSubject(r.Context(), body)
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	// The leg-pick read refused the bundle on a network rule the subject
	// read does not judge (a Claim whose related[] it cannot read, so which
	// leg the request takes, and the authority it binds, cannot be read):
	// answered at every level, before anything is sent. A request sent on
	// regardless would go as a submission whatever it amends.
	if fstatus != 0 {
		exchangeOf(r.Context()).refusingFor(f.refusal, f.reason)
		writeJSON(w, fstatus, map[string]string{"error": fmsg})
		return
	}
	// Route off the INBOUND bundle's Coverage (Case 2): a conformant $submit carries the patient's
	// Coverage; recipientFor derives the payer HOLDER from it. NO default — a bundle whose Coverage
	// carries no parseable payer FAILS CLOSED with 422 (FR-G40 / AI-G11 / OWD-G10). Runs AFTER the
	// subject-bind above so a subject-divergent bundle still 403s before routing.
	// Resolve an EXTERNAL Coverage.payor Organization against the inbound bundle's OWN entries
	// (Finding 1): a conformant $submit carries the payor Org as a sibling bundle entry (br-payer's
	// findInBundle form), NOT in the provider SoR; bundleref.go says which entry a reference
	// names. Contained / inline payor forms still route without hitting resolveRef.
	// At a payer's base (patternPASSubmitPayer) the claim is routed to the
	// payer the base names, and its Coverage only compared (N12).
	recipient, payers, note, status, msg, reason := g.pasIngressRecipient(r, body)
	if status != 0 {
		refusePASRouting(w, r, status, msg, reason)
		return
	}
	// The line the request is carried at, selected once (selectLegToken, as
	// OriginateLeg would for a leg whose caller names none) and handed to
	// OriginateLeg as the leg's ProfileID below, so nothing selects it twice.
	// It is a network rule: a payer that shares no line with this gateway
	// where it requires one (REQUIRE_SHARED_LINE) is refused on routing at
	// every level. Routing has judged the request, that line included, before
	// an opt-in refusal its subject read held is answered, before anything is
	// sent; never on the held check's rule.
	lineToken, lineErr := g.selectLegToken(recipient, leg)
	if held != nil {
		if lineErr != nil && g.relayOriginationError(w, lineErr) {
			return
		}
		status, msg := answerPASHeld(r.Context(), held)
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	scope.leg = leg
	exchangeOf(r.Context()).leg(leg)
	// R8 re-home (FR-16/FR-27): fence at the provider-facing edge too, before this
	// gateway ever originates the bundle onward — a nonconformant clinician/patient
	// QR item is rejected here regardless of which leg it routes as (the property
	// belongs to any QR item, not only to amends; mirrors the payer-side fence in
	// inbound.go). The attestation is the QR's own content (RuleAttestation): not
	// checked at none, recorded at observe and carried, refused at strict. The
	// payer's gateway fences it on its own side.
	if reason, ok := fenceAttestedItems(body); !ok && g.guard(r.Context(), KindContent, RuleAttestation, body) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": reason})
		return
	}
	ex := g.exchanges.Begin(workstreamPA)
	// Finding A (OWD-G6 corr-threading): when the bundle carries a Claim.identifier with
	// system=="urn:shn:correlation", use ITS value as the leg correlation. This keys the payer's
	// RecordPendedClaim(subjectPCI, corr) on the partner-supplied identifier, so the follow-up
	// amended re-POST can reference it via Claim.related[prior].claim.identifier — the submit→amend
	// handoff the two-RI proof requires. Falls back to a fresh generated corr when absent, so
	// the existing br-payer goldens (which use PATIENT_EVENT_TRACE_NUMBER, not urn:shn:correlation)
	// are unaffected: TestTwoRI_DVApprovePAS and TestTwoRI_DVPendPAS fall back unchanged.
	//
	// Security: the pend is keyed by (subjectPCI, corr) where subjectPCI is this gateway's own
	// binding of the member the request names (ingressPASNativeSubjectPCI above). A corr threads
	// only to that member's pends — no cross-member hijack via a crafted identifier.
	// The leg's id: the Claim's own urn:shn:correlation when it names one (the
	// payer's key for this authorization); else the caller's trace value when
	// that value is one of this Claim's own identifiers — the caller already
	// uses it as the Claim's identity, and an amend names it in related[] — else
	// a freshly minted id. A trace value that is not the Claim's identity never
	// becomes the key, so reusing it cannot collide two claims at the payer.
	var child string
	switch trace := ingressTrace(r); {
	case fstatus == 0 && f.claimCorrelation != "":
		child = f.claimCorrelation
	case fstatus == 0 && trace != "" && slices.Contains(f.claimIdentifiers, trace):
		child = trace
	}
	if child != "" {
		// The Claim's identity is the leg's id and the value the caller is told.
		stampIngressIDs(w, child, child)
		noteIngressTrace(r, ingressTrace(r), child)
	} else {
		child = g.ingressCorrelation(w, r)
	}
	r = r.WithContext(withFindingContext(r.Context(), findingContext{
		LegType: leg, CorrelationID: child, Seam: "provider-ingress", Whose: "own",
	}))
	// D-7 census, adjudicated 2026-08-14 — this site DELIBERATELY STAYS on
	// OriginateLeg's arm-1-only selection (selectLegToken, made above and
	// handed to OriginateLeg as the leg's ProfileID) while its CRD and
	// DTR-fetch siblings in this same driver were promoted to select-before-build.
	// The reason is contract-specific, not driver-specific: `body` is the
	// partner's PAS Bundle relayed VERBATIM, and pa.pas is LINE-SENSITIVE (a 2.2
	// Claim carries item extensions a 2.0 Claim must not — the very reason
	// selection had to precede the build for our own PAS legs). Routing these
	// bytes at an arm-2/3 line would either mis-stamp a payload built elsewhere
	// or transform a counterparty's content at the forward edge — the
	// transform-at-the-forward-edge deferral class, whose current posture is
	// native.go's arm-1 pin and which goes live with the strict-extensions work, not
	// here. pa.crd could be promoted precisely because it is line-INERT; pa.pas
	// cannot. Do not "finish the sweep" without re-adjudicating that deferral.
	requestObservation := append([]byte(nil), body...)
	var responseObservation []byte
	var observedTarget string
	defer func() {
		g.conformance().certify(leg, "provider-ingress", child, shnsdk.LineOf(observedTarget), requestObservation, responseObservation)
	}()
	observationContext := context.WithValue(r.Context(), certificationTargetKey{}, &observedTarget)
	// The participant's Bundle is carried exactly as it arrived, and the media
	// type it declared is framed with it (Content.MediaType); a module
	// client's is the gateway's own, sent as its module built it, and framed
	// as the gateway's own message is, application/fhir+json.
	request, ok := sealModuleRequest(w, builder, relay.Exact(relay.NewBody(body, relay.OriginIngressRequest), "application/fhir+json"), body)
	if !ok {
		return
	}
	g.notePASPayer(note, leg, child)
	var stated statedAnswer
	var answerType string
	// The line selected above: OriginateLeg's own refusal when none carries
	// the leg (its leg.refused event, then the error it would return), else
	// the leg carried at that line, which OriginateLeg does not select again.
	var crJSON []byte
	err := lineErr
	if err != nil {
		g.observeLegRefused(leg, child, recipient, err)
	} else {
		crJSON, err = g.OriginateLeg(withStatedAnswerSink(withAnswerMediaTypeSink(observationContext, &answerType), &stated), r, recipient, leg, pci, child, "",
			Content{WorkstreamType: workstreamPA, Payload: request, Carried: true, OnBehalf: builder != "", ProfileID: lineToken,
				MediaType: participantFHIRMediaType(builder, r)})
	}
	responseObservation = append([]byte(nil), crJSON...)
	var relayed *RelayError
	if errors.As(err, &relayed) {
		responseObservation = append([]byte(nil), relayed.Body...)
	}
	legProj := Leg{Type: leg, Physics: legPhysics(leg),
		Content: Content{WorkstreamType: workstreamPA, Payload: request, Carried: true, OnBehalf: builder != ""}, Subjects: []string{pci}}
	if err != nil {
		g.recordLeg(ex.ID, legProj.Project(child, "error"))
		// The recipient answered non-2xx — relay its framed answer verbatim (Content-Type
		// from the frame; a non-empty answer stating none is application/fhir+json) via
		// the shared origination helper.
		if g.relayOriginationError(w, err) {
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	// Every native operation response, including an external SDK holder's,
	// must satisfy the complete Bundle contract before reaching the caller.
	// Validate without rewriting the payer's bytes or repairing missing evidence.
	// The answer is the payer's content: an answer graph or decision this
	// gateway cannot read (RuleAnswerShape) and an answer whose subjects do not
	// bind to its ClaimResponse's patient (RulePatientAnswer) refuse at strict;
	// below strict the payer's bytes are relayed exactly as received, recorded
	// at observe. The answer is read at every level for the local record below,
	// which never acts on an answer it could not read.
	answerCtx := withFindingContext(r.Context(), findingContext{LegType: leg, CorrelationID: child, Seam: "provider-ingress", Whose: "peer"})
	unread := ""
	read := g.pasAnswerRead(observedTarget, crJSON)
	answerLine := read.Line
	if f, ok := laterLineFinding(findingContextFrom(answerCtx), g.conformance().Level().String(), RuleAnswerShape, read, crJSON); ok && g.conformance().Runs(KindContent, RuleAnswerShape) {
		g.emitFindingIn(answerCtx, f)
	}
	if _, bad := validateNativePASResponseAt(crJSON, answerLine); bad.Status != 0 {
		// A repeated member name is read one way only (RuleDuplicateKey): it
		// refuses at every level, with strict's refusal.
		if repeatsAMember(answerCtx, crJSON) || g.guard(answerCtx, KindContent, RuleAnswerShape, crJSON) {
			g.recordLeg(ex.ID, legProj.Project(child, "error"))
			msg := bad.Message
			// The payer answered, so it may have acted on the submission: as
			// the payer's gateway says when it refuses its own system's answer.
			if _, dup := repeatedMember(crJSON); dup {
				msg = withPayerAnsweredNote(msg)
			}
			writeJSON(w, bad.Status, map[string]string{"error": msg})
			return
		}
		unread = RuleAnswerShape
	}
	// An answer that cannot be read has no subjects to bind; the rule above
	// already covers it.
	if unread == "" && pasAnswerSubjectMismatch(crJSON, answerLine) != nil {
		if g.guard(answerCtx, KindContent, RulePatientAnswer, crJSON) {
			status, msg := refusePASResponseSubjectsAt(ex.ID, "pas-claim", answerLine, http.StatusBadGateway, crJSON)
			g.recordLeg(ex.ID, legProj.Project(child, "error"))
			writeJSON(w, status, map[string]string{"error": msg})
			return
		}
		unread = RulePatientAnswer
	}
	if g.carriedAnswerRefused(answerCtx, w, crJSON, shnsdk.LineOf(observedTarget), "pa.pas", "", payers) {
		g.recordLeg(ex.ID, legProj.Project(child, "error"))
		return
	}
	// Decision fields distinguish pending and terminal responses; both are Bundles.
	// The exchange's leg outcome is metadata; it is read from the decision only
	// when the answer was read. An answer relayed unread, or whose decision may
	// be about another patient, is recorded "answered" and nothing is derived
	// from it (localWriteSkipped).
	outcome := "complete"
	if unread != "" {
		outcome = "answered"
		g.localWriteSkipped(leg, child, unread)
	} else if pended, _, perr := shnsdk.ParsePendedResponse(crJSON); perr == nil && pended {
		outcome = "pended"
	} else if res, perr := shnsdk.ParseClaimResponse(crJSON); perr == nil && res.Outcome != "" {
		outcome = res.Outcome // approved | denied
	}
	// Near-relay: the payer's Bundle as it arrived, with the media type the
	// payer's system stated, apart from a pend's documentation return address,
	// re-keyed to the network (E-10).
	ct := writableAnswerMediaType(answerType)
	answer, err := g.pendReturnRekey(r.Context(), crJSON, ct, recipient)
	if err != nil {
		g.recordLeg(ex.ID, legProj.Project(child, "error"))
		refusePendRekey(w, r, err)
		return
	}
	g.recordLeg(ex.ID, legProj.Project(child, outcome))
	g.writeRelayedAnswer(w, stated, ct, answer,
		relay.Key{Leg: leg, Role: relay.RoleRequester, Direction: relay.DirectionResponse, Outcome: relay.OutcomeAnswered})
}

// carriedAnswerRefused is the ingress check of a payer's answer to a PAS
// submit, update or inquiry, or to a DTR questionnaire package request, this
// gateway carried for its own participant's system (contract names which): the
// answer is certified against the candidate lines, the routed line first, as on
// its own originated legs, but for every payer, against profile ("" for the
// profiles it declares; a DTR package answer is judged against the operation's
// output Parameters profile, which it need not declare). payers is the payer
// identities the exchange was routed by; a participant that tolerates every
// one of them (CONFORMANCE_TOLERATE_PEERS) has a defect its level would refuse
// recorded instead. It is payload
// conformance, the participant's own opt-in at its gateway's level: none runs
// nothing, observe records a finding and relays, structural refuses a
// structural defect and strict refuses every defect, and a check that could
// not run. An answer that conforms to no line is therefore refused at
// structural and strict, not carried silently. A refused answer is answered
// 502, as the provider ingress refuses its other carried answers; a check that
// could not run is the gateway's own failure, 500. It reports whether it wrote
// the refusal.
func (g *Gateway) carriedAnswerRefused(ctx context.Context, w http.ResponseWriter, answer []byte, line, contract, profile string, payers []shnsdk.PayerIdentifier) bool {
	status, msg := g.validatePayerAnswerAtCandidates(ctx, answer, line, contract, profile, payers)
	if status == 0 {
		return false
	}
	if status == http.StatusUnprocessableEntity {
		status, msg = http.StatusBadGateway, "ingress validation failed"
	}
	if status >= http.StatusInternalServerError && status != http.StatusBadGateway {
		// A check that could not run: the gateway's own failure, not a
		// refusal of the answer.
		exchangeOf(ctx).ownFailure()
	}
	writeJSON(w, status, map[string]string{"error": msg})
	return true
}

// LocalWriteSkippedEvent is the observer event emitted when a provider ingress
// relays a payer's answer it could not read (below strict) and so derives
// nothing from it for its own records. It carries the leg, the correlation id
// and the rule the answer broke; never the answer.
const LocalWriteSkippedEvent = "pa.local-write-skipped"

// localWriteSkipped records that the exchange's local record for leg took
// nothing from a relayed answer that broke rule: the leg outcome is recorded
// as "answered" rather than read from the answer. The provider ingress keeps
// no pend, continuation or authorization-number state from an answer (those
// belong to this gateway's own originator flows), so the outcome is the only
// thing the answer would have been read for. Metadata only: a log line and an
// observer event, no payload.
func (g *Gateway) localWriteSkipped(leg, correlationID, rule string) {
	detail := "answer not read for the local record (" + rule + "); leg outcome recorded as answered"
	log.Printf("gateway: %s: leg %s correlation %s: %s", LocalWriteSkippedEvent, leg, correlationID, detail)
	g.observe(ObserverEvent{
		Kind: LocalWriteSkippedEvent, Direction: "originate", LegType: leg,
		CorrelationID: correlationID, Detail: detail,
	})
}

// cdsAnswerMediaType is the media type a CDS Hooks answer is written to the
// EHR with: the one the payer's system stated, whatever it is, when
// writableMediaType accepts it. None, or one no header can carry, is written
// application/json, the CDS Hooks answer's own type.
//
// A payer gateway before v0.57.0 framed every success as
// application/fhir+json whatever its system sent, and a CDS Hooks answer is
// never a FHIR resource, so from a payer whose gateway may be that old
// (systemStated false: framesItsSystemsAnswerType) that stamp is read as
// unstated and written application/json. From any other payer it is the
// type its system stated, and is written as stated.
func cdsAnswerMediaType(stated string, systemStated bool) string {
	ct, mt := writableMediaType(stated)
	if ct == "" || (mt == mediaFHIRJSON && !systemStated) {
		return mediaJSON
	}
	return ct
}

// framesItsSystemsAnswerType reports whether recipient's gateway is known to
// state its own system's media type on every success frame, which a payer
// gateway does from v0.57.0. The registry records no gateway release, so it
// is read from a capability only a later release has: a holder that
// advertises the v1opsub request frame runs shn-gateway v1.8.0 or later. One
// that does not, or that the registry does not hold, may predate v0.57.0.
func (g *Gateway) framesItsSystemsAnswerType(recipient string) bool {
	entry, ok := g.cfg.Reg.Lookup(recipient)
	return ok && shnsdk.SupportsRequestFrameV1OpSub(entry.RequestFrames)
}

// participantFHIRMediaType is the media type a PAS request from the
// participant's own system is framed with: the FHIR JSON type it declared
// (carriedFHIRMediaType). A module ingress client's request (builder set) is
// the gateway's own message, sealed as application/fhir+json, so it frames
// none of its own and is framed as that.
func participantFHIRMediaType(builder relay.BuilderID, r *http.Request) string {
	if builder != "" {
		return ""
	}
	return carriedFHIRMediaType(r.Header.Get("Content-Type"))
}
