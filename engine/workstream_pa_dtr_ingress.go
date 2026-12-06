//go:build !shn_coreonly

// workstream_pa_dtr_ingress.go — the DTR $questionnaire-package ingress: the EHR's own
// operation input (its Parameters) is carried to the payer exactly, or, when
// the participant opts in to enrichment, with the registered edits that add,
// from its system of record, the patient's Coverage when the request carries
// none and the patient's own record when the request carries no Patient. The
// ingress
// binds every resource the request carries to one patient, routes by every
// coverage, and names the operation in the request frame. It does not invoke
// the Populator: the EHR's own DTR application populates.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	"github.com/SmartHealthNetwork/shn-gateway/internal/fhirid"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// framedDTRRefusal refuses, before anything is sent, a DTR operation to a
// recipient whose registry entry does not declare shnsdk.RequestFrameV1Op
// (502, naming the upgrade the recipient needs). It returns (0, "") when the
// recipient declares it.
func (g *Gateway) framedDTRRefusal(recipient string) (int, string) {
	if entry, ok := g.cfg.Reg.Lookup(recipient); ok && shnsdk.SupportsRequestFrameV1Op(entry.RequestFrames) {
		return 0, ""
	}
	return http.StatusBadGateway, errFramedDTRUnsupported.Error()
}

// dtrPackageContentType is the media type a $questionnaire-package input is
// carried with.
const dtrPackageContentType = "application/fhir+json"

// dtrIngressRequest is an EHR's $questionnaire-package request ready to leave
// the provider.
type dtrIngressRequest struct {
	// unread is true when some part of the request could not be read and
	// was carried unread (the request's own shape, below structural): a
	// payor Organization it may hold is unknown, never absent
	// (dtrIngressRecipient).
	unread bool
	// opaque is true when a resource the request carries is neither an object
	// nor null (a list, a string), or one the payor resolution cannot read
	// all of (unreadByPayorResolution). It is carried and fenced as before, but nothing can
	// tell it is not the payor Organization a coverage names, so to the
	// payor rule alone it is unread too (payorUnknown).
	opaque bool
	// held is an opt-in refusal the request met: an order naming no patient
	// or another patient named (RulePatientMixed), a patient id that is not a
	// FHIR id, a member the system of record does not hold where known
	// members are required, the fence over the carried resources at strict,
	// or the request's own shape (RuleRequestShape). It is answered only
	// once every routing rule has judged the request (handleDTRIngress): a
	// routing rule decides first, so a request's recorded rule does not change
	// with the level when one bites. It is the first such refusal; nothing
	// after it is judged by an opt-in check, as when it was answered at once.
	held *heldRefusal
	// unreadRaw is the text of what the payor resolution could not read: a
	// part list or element it passed over, an order or resource that is not
	// an object, a carried Bundle it cannot read whole. It is read only for an
	// entry that may be a twin of one the payor's exact fullUrl names
	// (twins).
	unreadRaw [][]byte
	// twins indexes unreadRaw's fullUrls once, when the request is read, for
	// the payor rule (payorMayBeUnread).
	twins fullURLTwins
	// request is the EHR's Parameters: exact, or, only when the participant
	// opts in to enrichment (Config.EnrichNativeRequests), with the patient's
	// Coverage (relay.EditDTRCoverageObtain) and the provider's own Patient
	// record (relay.EditDTRPatientObtain) appended.
	request relay.Payload
	// member is the patient every resource names; pci is the network's
	// identifier for that patient.
	member, pci string
	// coverages are the Coverage resources the request is routed by, in
	// order: the EHR's, or the one obtained (carried onward only under
	// enrichment).
	coverages [][]byte
	// resources are every resource parameter the EHR sent (top level and
	// parts), for payor lookups.
	resources [][]byte
	// obtained holds what the system of record returned with an obtained
	// Coverage: the records its search included (payor Organizations).
	obtained [][]byte
	// coverageObtained is true when the Coverage the request is routed by was
	// read from the system of record (appended or only routed by), set once
	// its search answered: its payor is looked up among obtained, then in
	// that system.
	coverageObtained bool
	// carried records the finding for a Patient left out below strict
	// (RulePrefetchFill), once the request is routed: a request refused
	// before it is carried records none.
	carried carriedFindings
	// finishDTR fills the request and builds request (completeDTRRequest). It is run only
	// once every routing rule has judged the request and no opt-in check
	// refuses it, so no Patient record is read for a request either refuses.
	finishDTR func(context.Context, *dtrIngressRequest) (int, string)
}

// complete fills the request and builds what is sent (finishDTR), once.
func (r *dtrIngressRequest) completeDTRRequest(ctx context.Context) (int, string) {
	finish := r.finishDTR
	r.finishDTR = nil
	if finish == nil {
		return 0, ""
	}
	return finish(ctx, r)
}

// The provider DTR ingress's refusals of a request it cannot read, each
// registered as its reason (workstream_pa_refusalreason.go).
const (
	errDTRPackageUnreadable   = "parse questionnaire-package parameters failed"
	errDTRCannotBind          = "cannot bind the request to a patient"
	errDTRCoverageNoResource  = "coverage parameter carries no resource"
	errDTRCoverageNotCoverage = "questionnaire-package coverage parameter is not a Coverage"
)

// msgDTRPatientDoesNotResolve is the known-member check's refusal
// (Config.RequireKnownMembers): a member the system of record does not hold.
const msgDTRPatientDoesNotResolve = "request patient does not resolve"

// dtrPackageParam is one top-level parameter of the request, read in place.
type dtrPackageParam struct {
	name     string
	resource relay.NodeID
	hasRes   bool
}

// prepareDTRPackageRequest reads the EHR's $questionnaire-package Parameters
// without re-encoding them and prepares them for the network:
//
//   - a request it cannot read is refused at every level on its network
//     primitive, with a registered reason: one that is not one JSON document,
//     or not a Parameters, or whose top-level parameter list it cannot read,
//     names no patient it can bind (authority); one that repeats a member
//     name can be read two ways (integrity); one past the relay's carrying
//     limits is refused on limit, saying which; a coverage parameter that
//     carries no resource, or whose resource is not a Coverage, names no
//     payer the request can be addressed to (routing). An order it cannot
//     read before the patient is bound (by a coverage, or by an earlier
//     order when no coverage names one) leaves the patient unknown
//     (authority); once the patient is bound, an order or a nested parameter
//     it cannot read is the request's own shape (RuleRequestShape: carried at
//     none, recorded at observe, refused at structural and strict), the
//     rest of the request carried unread;
//   - the patient is the one every coverage beneficiary and order subject
//     names; a request naming none is refused (422 or, when a coverage or
//     order names no patient, 403), and the patient must be known to the
//     system of record (403 otherwise): the subject, refused at every level;
//   - a request naming several patients (403), a coverage or order naming
//     none beside one that names the subject (403), and a resource the
//     request carries, at the top level or in a part, that the fence does
//     not bind to that patient by its binding path (403) are the payload's
//     own consistency (RulePatientMixed): refused at strict, recorded and
//     carried at observe, carried at none;
//   - a request carrying no coverage parameter is routed by the patient's
//     Coverage from the system of record's Coverage search, recorded as a
//     PrefetchObtainedEvent, and gains it (the dtr-coverage-obtain edit) only
//     under enrichment, and only when the system names the patient by the
//     request's member id. It is refused when the system holds no Coverage
//     (422), when the Coverages it chooses (routingCoverageChoice) name
//     different payers (422), when it cannot search (422) or is unavailable
//     (503); a Coverage about another patient is a 502. The request is
//     routed by that Coverage, so these refuse at every level.
//
// Nothing else changes: the EHR's parameters keep their order, repeats,
// values (a canonical's |version included), meta and unknown members.
func (g *Gateway) prepareDTRPackageRequest(ctx context.Context, raw []byte) (dtrIngressRequest, int, string) {
	out, status, msg := g.prepareDTRPackageRouting(ctx, raw)
	if status != 0 {
		return out, status, msg
	}
	if h := out.held; h != nil {
		// The opt-in refusal held, answered as handleDTRIngress answers it
		// once the network rules pass the request.
		return out, h.status, h.msg
	}
	status, msg = out.completeDTRRequest(ctx)
	return out, status, msg
}

// prepareDTRPackageRouting is prepareDTRPackageRequest up to what routes the
// request: everything it reads, every refusal of a network rule it can
// decide, the opt-in refusal it holds, and the Coverage it is routed by.
// What is left (the Patient fill and the request built) is done by
// completeDTRRequest, once the rest of the network rules have judged the request
// (handleDTRIngress).
func (g *Gateway) prepareDTRPackageRouting(ctx context.Context, raw []byte) (dtrIngressRequest, int, string) {
	var out dtrIngressRequest
	// A request whose patient cannot be read: the leg's authority cannot be
	// bound.
	parseFailed := func() (dtrIngressRequest, int, string) {
		exchangeOf(ctx).refusingFor(RefusalAuthority, reasonDTRPackageUnreadable)
		return out, http.StatusBadRequest, errDTRPackageUnreadable
	}
	body := relay.NewBody(raw, relay.OriginIngressRequest)
	doc, err := relay.Doc(body)
	var limit *relay.LimitError
	switch {
	case errors.Is(err, relay.ErrDuplicateKey):
		exchangeOf(ctx).refusingFor(RefusalIntegrity, reasonDTRPackageUnreadable)
		return out, http.StatusBadRequest, errDTRPackageUnreadable
	case errors.As(err, &limit):
		exchangeOf(ctx).refusingFor(RefusalLimit, reasonDTRPackagePastLimits)
		return out, http.StatusBadRequest, string(reasonDTRPackagePastLimits) + ": it " + limit.Limit()
	case err != nil || doc.Kind(doc.Root()) != relay.KindObject || docText(doc, doc.Root(), "resourceType") != "Parameters":
		return parseFailed()
	}
	root := doc.Root()
	paramArr, hasParams := doc.Member(root, "parameter")
	var params []dtrPackageParam
	if hasParams {
		if doc.Kind(paramArr) != relay.KindArray {
			return parseFailed()
		}
		for _, p := range doc.Elems(paramArr) {
			if doc.Kind(p) != relay.KindObject {
				return parseFailed()
			}
			res, hasRes := doc.Member(p, "resource")
			params = append(params, dtrPackageParam{name: docText(doc, p, "name"), resource: res, hasRes: hasRes})
		}
	}
	span := func(n relay.NodeID) []byte {
		s, e := doc.Span(n)
		return raw[s:e]
	}

	// boundElsewhere reports whether any coverage or order parameter names a
	// patient. It is read once, when a parameter naming none is met.
	var bound *bool
	boundElsewhere := func() bool {
		if bound == nil {
			found := false
			for _, p := range params {
				if !p.hasRes || (p.name != "coverage" && p.name != "order") || doc.Kind(p.resource) != relay.KindObject {
					continue
				}
				if _, ok := patientMember(patientRefOf(span(p.resource))); ok {
					found = true
					break
				}
			}
			bound = &found
		}
		return *bound
	}

	// The patient: every coverage beneficiary and order subject. The
	// request's subject is the patient its first coverage names, else its
	// first order's (the coverage is the operation's input about the member
	// the questionnaire is for); a request naming none cannot be bound
	// (RuleSubjectPCI, refused at every level).
	// namesPatient reports whether p is a readable coverage or order naming a
	// patient.
	namesPatient := func(p dtrPackageParam) bool {
		if !p.hasRes || doc.Kind(p.resource) != relay.KindObject {
			return false
		}
		if p.name == "coverage" && docText(doc, p.resource, "resourceType") != "Coverage" {
			return false
		}
		_, ok := patientMember(patientRefOf(span(p.resource)))
		return ok
	}
	// boundBefore reports whether the request's patient is bound whatever the
	// order at i holds: a coverage names one (the subject is the first
	// coverage's), or an order before i does (no coverage naming one, the
	// subject is the first order's).
	// Read once, so a request of many orders is judged in one pass.
	coverageBinds, firstOrderBinding := false, len(params)
	for j, p := range params {
		switch {
		case p.name == "coverage" && !coverageBinds && namesPatient(p):
			coverageBinds = true
		case p.name == "order" && firstOrderBinding == len(params) && namesPatient(p):
			firstOrderBinding = j
		}
	}
	boundBefore := func(i int) bool { return coverageBinds || firstOrderBinding < i }
	// A coverage parameter is the EHR's own, whatever it carries, so the
	// gateway never adds one beside it; one that carries no resource, or
	// whose resource is not a Coverage, cannot be routed and is refused.
	//
	// These stay refusals at every level, on routing, and are judged before
	// anything else the request holds: on the provider's side the Coverage
	// names the payer the request is addressed to (dtrIngressRecipient), so a
	// coverage parameter that carries none cannot be addressed. Carried, it
	// would either be routed by nothing or have a Coverage from the system of
	// record added beside the EHR's own.
	for _, p := range params {
		if p.name != "coverage" {
			continue
		}
		if !p.hasRes {
			exchangeOf(ctx).refusingFor(RefusalRouting, reasonDTRCoverageNoResource)
			return out, http.StatusBadRequest, errDTRCoverageNoResource
		}
		if doc.Kind(p.resource) != relay.KindObject || docText(doc, p.resource, "resourceType") != "Coverage" {
			exchangeOf(ctx).refusingFor(RefusalRouting, reasonDTRCoverageNotCoverage)
			return out, http.StatusBadRequest, errDTRCoverageNotCoverage
		}
	}
	// unread is a part of the request the ingress cannot read past, once the
	// patient is bound: the request's own shape, judged once it is all read.
	unread := false
	// hold holds an opt-in refusal (dtrIngressRequest.held): the first one
	// only, the rule its guard named cleared from the record so that a later
	// refusal is recorded by its own rule (the held one is named again when
	// it is answered). Every opt-in check after it is skipped once one is
	// held (out.held != nil), so nothing more is judged, as when it was
	// answered at once.
	hold := func(status int, msg string) {
		if out.held == nil {
			out.held = &heldRefusal{status, msg}
			exchangeOf(ctx).refusing("")
		}
	}
	patients := map[string]bool{}
	subject, coverageSubject := "", ""
	hasCoverage := false
	for i, p := range params {
		if !p.hasRes || (p.name != "coverage" && p.name != "order") {
			continue
		}
		if doc.Kind(p.resource) != relay.KindObject {
			// An order that cannot be read: before the patient is bound it
			// leaves the patient unknown; after, it is the request's own
			// shape, carried below structural.
			if !boundBefore(i) {
				return parseFailed()
			}
			unread = true
			out.unreadRaw = append(out.unreadRaw, span(p.resource))
			continue
		}
		if p.name == "coverage" {
			hasCoverage = true
			out.coverages = append(out.coverages, span(p.resource))
		}
		member, ok := patientMember(patientRefOf(span(p.resource)))
		if !ok {
			// A coverage or order naming no patient beside one that names the
			// subject is the payload's own consistency (RulePatientMixed): not
			// checked at none, recorded at observe, refused at strict, and
			// carried below strict behind the subject the others bind. When no
			// coverage or order names a patient the subject cannot be read,
			// which refuses at every level.
			if !boundElsewhere() {
				// Nothing names the request's patient: the leg's authority
				// cannot be bound, at every level.
				reason := reasonDTROrderNamesNoPatient
				if p.name == "coverage" {
					reason = reasonDTRCoverageNamesNoPatient
				}
				exchangeOf(ctx).refusingFor(RefusalAuthority, reason)
				return out, http.StatusForbidden, string(reason)
			}
			if out.held == nil && g.guard(ctx, KindContent, RulePatientMixed, raw) {
				hold(http.StatusForbidden, "questionnaire-package "+p.name+" names no patient")
			}
			continue
		}
		patients[member] = true
		if subject == "" {
			subject = member
		}
		if p.name == "coverage" && coverageSubject == "" {
			coverageSubject = member
		}
	}
	if coverageSubject != "" {
		subject = coverageSubject
	}
	switch len(patients) {
	case 0:
		// Nothing the request carries names a patient: the leg's authority
		// cannot be bound.
		exchangeOf(ctx).refusingFor(RefusalAuthority, reasonDTRCannotBind)
		return out, http.StatusUnprocessableEntity, errDTRCannotBind
	case 1:
	default:
		// Another patient named inside one request: the payload's own
		// consistency (RulePatientMixed). Below strict the request is carried
		// bound to its subject.
		if out.held == nil && g.guard(ctx, KindContent, RulePatientMixed, raw) {
			hold(http.StatusForbidden, "inconsistent patient reference in ingress payload")
		}
	}
	out.member = subject
	// An id that names one Patient by structure but is not a FHIR id binds as
	// written: whether to refuse it is the participant's conformance choice.
	if out.held == nil && !memberNamesNoOne(subject) && !idShape.MatchString(subject) && g.guard(ctx, KindContent, RuleRequestShape, raw) {
		hold(http.StatusBadRequest, msgDTRPatientIDNotFHIRID)
	}
	pci, found, err := g.resolveSubjectPCIFrom(ctx, out.member, raw, dtrSubjectResource(raw, out.member))
	if err != nil {
		status, msg := subjectBindingFailure(ctx, err)
		return out, status, msg
	}
	if !found {
		// Only a participant that requires known members gets here: a check
		// it opted into, held (and recorded as conformance when answered)
		// like every other opt-in check.
		hold(http.StatusForbidden, msgDTRPatientDoesNotResolve)
	}
	out.pci = pci
	// The payer binds the request's patient by the member id the request
	// names, so every resource is fenced to that id alone.
	fence := newPatientFence(shnsdk.MemberSystem, out.member, nil, out.member)

	// Every resource the request carries, at any depth of parts. The fence
	// over resources the request itself carries is the payload's own
	// consistency (RulePatientMixed): not checked at none, recorded at
	// observe, refused at strict; below strict the resource is carried as
	// sent.
	checkCarried := g.conformance().Runs(KindContent, RulePatientMixed)
	// A part list that is not a list, an element of one that is not an
	// object, and a top-level order whose resource is not an object are
	// passed over (unread), and the walk goes on through every sibling and
	// later parameter, so the fence and the payer's lookup (dtrPayorRefs) see
	// every resource that can be read. What is left unread is the request's
	// own shape (RuleRequestShape), judged once the walk is done: carried
	// below structural. Any other resource that is not an object goes to the
	// fence as before ("not a resource", RulePatientMixed) where the fence
	// runs, and is carried unjudged at none.
	var walk func(arr relay.NodeID, path string) (int, string)
	walk = func(arr relay.NodeID, path string) (int, string) {
		if doc.Kind(arr) != relay.KindArray {
			unread = true
			out.unreadRaw = append(out.unreadRaw, span(arr))
			return 0, ""
		}
		for _, p := range doc.Elems(arr) {
			if doc.Kind(p) != relay.KindObject {
				unread = true
				out.unreadRaw = append(out.unreadRaw, span(p))
				continue
			}
			name := path + docText(doc, p, "name")
			// A top-level order the ingress cannot read was judged above (the
			// request's own shape, or the patient left unknown) and is in
			// unreadRaw already; the fence does not judge it again.
			if res, ok := doc.Member(p, "resource"); ok && path == "" && docText(doc, p, "name") == "order" && doc.Kind(res) != relay.KindObject {
				unread = true
			} else if ok {
				value := span(res)
				// A null holds no resource, so no Organization either. A
				// resource the payor resolution cannot read whole
				// (carriedRefs) is as unread to it.
				switch k := doc.Kind(res); {
				case k != relay.KindObject && k != relay.KindNull:
					out.opaque = true
					out.unreadRaw = append(out.unreadRaw, value)
				case k == relay.KindObject:
					if unread := unreadByPayorResolution(value); len(unread) > 0 {
						out.opaque = true
						out.unreadRaw = append(out.unreadRaw, unread...)
					}
				}
				if checkCarried && out.held == nil {
					if err := fence.check(value); err != nil && g.guard(ctx, KindContent, RulePatientMixed, raw) {
						hold(http.StatusForbidden, "parameter "+name+" refused: "+err.Error())
					}
				}
				out.resources = append(out.resources, value)
			}
			if parts, ok := doc.Member(p, "part"); ok {
				if status, msg := walk(parts, name+"."); status != 0 {
					return status, msg
				}
			}
		}
		return 0, ""
	}
	if hasParams {
		if status, msg := walk(paramArr, ""); status != 0 {
			return out, status, msg
		}
	}
	if unread && out.held == nil && g.guard(ctx, KindContent, RuleRequestShape, raw) {
		hold(http.StatusBadRequest, errDTRPackageUnreadable)
	}
	out.unread = unread
	out.twins = newFullURLTwins(out.unreadRaw)

	var changes []relay.Change
	element := func(name string, resource []byte) []byte {
		e := make([]byte, 0, len(resource)+len(name)+24)
		e = append(e, `{"name":"`...)
		e = append(e, name...)
		e = append(e, `","resource":`...)
		e = append(e, resource...)
		return append(e, '}')
	}
	if !hasCoverage {
		// The Coverage obtained for a request that carries none is what the
		// request is routed by (dtrIngressRecipient): without it there is no
		// payer to carry the request to. Every failure to obtain it is
		// therefore routing and refuses at every level, not a fill carried as
		// sent below strict (RulePrefetchFill), which would only turn the
		// system of record's own answer into "no coverage".
		// It is appended to the request (E-04) only when the participant opts in
		// to enrichment (Config.EnrichNativeRequests), the system of record
		// names the patient by the request's member id and the coverage
		// template's search finds one; otherwise the request is carried as
		// sent and the Coverage is only routed by.
		appended, routed, status, msg := g.obtainDTRCoverage(ctx, &out, fence)
		if status != 0 {
			return out, status, msg
		}
		if appended != nil {
			changes = append(changes, relay.Change{Edit: relay.EditDTRCoverageObtain, Ops: []relay.Op{doc.AppendElement(paramArr, element("coverage", appended))}})
		}
		out.coverages = [][]byte{routed}
	}
	// What is left fills the request and builds what is sent (completeDTRRequest):
	// nothing of it decides where the request goes, so it waits until every
	// routing rule has judged the request, and none of it is done for a
	// request a routing rule refuses.
	out.finishDTR = func(ctx context.Context, out *dtrIngressRequest) (int, string) {
		appendParam := func(name string, resource []byte) relay.Op {
			return doc.AppendElement(paramArr, element(name, resource))
		}
		return g.finishDTRPackageRequest(ctx, out, raw, body, appendParam, changes, fence)
	}
	return out, 0, ""
}

// finishDTRPackageRequest fills the request routed (E-05) and builds the
// Parameters sent from body and the changes already made (the obtained
// Coverage). The Patient record is read only once the network rules have
// judged the request, and only for one no opt-in check refuses.
func (g *Gateway) finishDTRPackageRequest(ctx context.Context, out *dtrIngressRequest, raw []byte, body relay.Body, appendParam func(string, []byte) relay.Op, changes []relay.Change, fence patientFence) (int, string) {
	// E-05 is an enrichment: off on native traffic unless the participant opts in
	// (Config.EnrichNativeRequests), made through the enrichment hook.
	if hook := g.enrichment(); hook != nil && !carriesPatient(raw, out.member) {
		patient, status, msg := hook.dtrPatient(ctx, out.member, fence)
		if status == 0 && patient != nil {
			// The fill fence is the core's: what the hook read is fenced
			// again before it is inserted.
			if err := fence.check(patient); err != nil {
				patient = nil
				status, msg = fillFenceRefusal(err)
			}
		}
		// The fill fence refuses at every level: SHN never inserts another
		// patient's record. Any other failure to fill refuses at strict
		// (RulePrefetchFill); below strict the request is carried without
		// the Patient, binding by member id alone on both sides as it does
		// when the system of record does not hold the patient, and the
		// finding is recorded once the request is routed (carriedFindings),
		// as the CDS Hooks ingress records its fill findings.
		if status != 0 {
			if isFillFenced(msg) {
				// Read to be inserted: the fidelity of this gateway's edit.
				recordAnotherPatients(ctx, true)
				return status, msg
			}
			pol := g.conformance()
			if pol.Decide(KindContent, RulePrefetchFill, VerdictUnavailable) == Refuse {
				guardDefect(ctx, pol, g.emitFinding, KindContent, RulePrefetchFill, VerdictUnavailable, raw)
				return status, msg
			}
			if pol.Runs(KindContent, RulePrefetchFill) {
				out.carried = append(out.carried, func(routed context.Context) {
					guardDefect(routed, pol, g.emitFinding, KindContent, RulePrefetchFill, VerdictUnavailable, raw)
				})
			}
		}
		if patient != nil {
			changes = append(changes, relay.Change{Edit: relay.EditDTRPatientObtain, Ops: []relay.Op{appendParam("referenced", patient)}})
		}
	}
	if len(changes) == 0 {
		out.request = relay.Exact(body, dtrPackageContentType)
		return 0, ""
	}
	request, err := relay.ApplyChanges(body, dtrPackageContentType, changes...)
	var signed *relay.SignedContentError
	switch {
	case errors.As(err, &signed):
		return http.StatusUnprocessableEntity, signed.Error()
	case err != nil:
		return http.StatusInternalServerError, "prepare questionnaire-package request failed"
	}
	out.request = request
	return 0, ""
}

// dtrNoCoverageToRouteBy refuses a request without coverage for a member the
// system of record names no patient for (one it does not hold, or holds but
// cannot name): nothing to route by. It names what the participant sends
// instead.
const dtrNoCoverageToRouteBy = "no coverage to route by: send the coverage parameter (this gateway's records name no patient for this member)"

// obtainDTRCoverage reads the Coverage a request without one is routed by
// and, under enrichment, sent with: the system of record's Coverage search for
// the patient, recorded as a PrefetchObtainedEvent (key coverage, operation
// questionnaire-package). It returns the Coverage to append (nil for none) and
// the Coverage the request is routed by.
//
// Under enrichment the Coverage appended is the coverage prefetch value's
// search, narrowed as its advertised template is (status=active), with the
// payors; the request is routed on it, and it is appended. When that search
// finds none (a member with no active coverage), or the system cannot answer
// it, nothing is appended, and the request is routed as without enrichment,
// by the routing read, and refused only when that read fails too: the opt-in
// never leaves a member with less to route by than the default. A system that
// names the patient by another id has nothing to append (a Coverage it holds
// names the patient by an id the request does not use): the request is routed
// by the routing read under the system's id, as without enrichment. Read
// only to route by, the search asks for every Coverage with its payor.
//
// Either way the request is routed on the Coverages routingCoverageChoice
// picks from the search (the active ones, else the others), accepted only
// when they name one payer; the first is used (the routing rule of the
// member's own coverage). The Coverage is the system's bytes; the records the
// search included are kept in out.obtained for the payor lookup. The system's
// id for the patient is read here, only for a request that needs a Coverage.
func (g *Gateway) obtainDTRCoverage(ctx context.Context, out *dtrIngressRequest, fence patientFence) (appended, routed []byte, status int, msg string) {
	const leg = "dtr-questionnaire-fetch"
	ref, found, err := ReadSystemOfRecord(g.cfg.SoR).PatientFHIRRefContext(ctx, out.member)
	if err != nil {
		status, msg := SoRFailureResponse(err)
		return nil, nil, status, msg
	}
	sorID := ""
	if found {
		id, ok := strings.CutPrefix(ref, "Patient/")
		if !ok || !fhirid.Valid(id) {
			status, msg := SoRFailureResponse(&SoRReadError{Kind: SoRInvalidResponse})
			return nil, nil, status, msg
		}
		sorID = id
	}
	// A request this gateway can find no one payer for is refused on routing
	// at every level, with its registered reason: the system names no patient
	// for the member, holds no Coverage for it, cannot search for one, or
	// holds Coverages that do not name one payer. A system that cannot
	// answer (unavailable, or answering unreadably or out of bounds) is its
	// own failure, not a refusal.
	switch {
	case sorID == "":
		exchangeOf(ctx).refusingFor(RefusalRouting, reasonNoCoverageToRouteBy)
		return nil, nil, http.StatusUnprocessableEntity, dtrNoCoverageToRouteBy
	case sorID != out.member:
		// Read only to route by, never appended, with or without enrichment
		// (an appended Coverage would name the patient by an id the request
		// does not use): the system's own id for the patient serves. In that
		// system Patient/<member> is another patient (or none), so the
		// Coverage is fenced to the system's id alone.
		fence = newPatientFence(shnsdk.MemberSystem, out.member, nil, sorID)
	}
	search := func(filters ...SearchDateRange) sorSearchset {
		s := runSoRSearch(ctx, g.cfg.SoR, "Coverage", sorID, false, filters...)
		g.recordPrefetch(leg, prefetchObtained{Key: "coverage", Operation: shnsdk.FrameOperationQuestionnairePackage,
			Query: s.Query, Outcome: s.Outcome, Reason: s.Reason, Count: s.Count, Pages: s.Pages})
		return s
	}
	if hook := g.enrichment(); hook != nil && sorID == out.member {
		if s := search(hook.dtrCoverageFilters()...); s.Outcome == SearchOK {
			coverage, status, msg := g.dtrRoutingCoverage(ctx, out, fence, s, true)
			if status != 0 {
				return nil, nil, status, msg
			}
			return coverage, coverage, 0, ""
		}
		// No active coverage, or a system that could not answer the
		// template's search: nothing is appended, and the request is routed
		// by the routing read below, as without the opt-in.
	}
	s := search()
	switch s.Outcome {
	case SearchOK:
	case SearchZero:
		exchangeOf(ctx).refusingFor(RefusalRouting, reasonNoCoverage)
		return nil, nil, http.StatusUnprocessableEntity, noCoverageInRequestOrSoR
	default:
		status, msg := coverageOmitted(s.Outcome)
		// A system that cannot run the search names no payer: routing. One
		// that answers it unreadably or out of bounds, or not at all, is its
		// own failure, never a refusal.
		if s.Outcome == SearchUnsupported {
			exchangeOf(ctx).refusingFor(RefusalRouting, reasonCoverageNotSearchable)
		} else {
			exchangeOf(ctx).ownFailure()
		}
		return nil, nil, status, msg
	}
	coverage, status, msg := g.dtrRoutingCoverage(ctx, out, fence, s, false)
	if status != 0 {
		return nil, nil, status, msg
	}
	return nil, coverage, 0, ""
}

// dtrRoutingCoverage is the Coverage a request is routed by, of the matches
// of s, a Coverage search with at least one match: the first of the ones
// routingCoverageChoice picks, accepted only when they name one payer. Every
// match is fenced; the records the search included are kept in out.obtained
// for the payor lookup.
//
// A match the fence refuses (another patient's Coverage) refuses the request
// 502 at every level, recorded by what it is (recordAnotherPatients): the fidelity
// of this gateway's own edit (E-04) when it is the Coverage to be appended
// (appending, under enrichment: the first one chosen), else its system's own
// failure.
func (g *Gateway) dtrRoutingCoverage(ctx context.Context, out *dtrIngressRequest, fence patientFence, s sorSearchset, appending bool) ([]byte, int, string) {
	out.coverageObtained = true
	record := func(m searchMatch) []byte { return s.pages[m.page][m.start:m.end] }
	for _, m := range s.includes {
		out.obtained = append(out.obtained, record(m))
	}
	all := make([][]byte, 0, len(s.matches))
	for _, m := range s.matches {
		all = append(all, record(m))
	}
	chosen := routingCoverageChoice(all)
	// Only the first Coverage chosen is appended (appending), and it is
	// fenced first, so another patient's Coverage the gateway would append
	// is recorded as its edit's fidelity whatever the search's order: a
	// fenced match that is any other was read only to route by.
	order := make([]int, 0, len(all))
	if appending && len(chosen) > 0 {
		order = append(order, chosen[0])
	}
	for i := range all {
		if len(order) == 0 || i != order[0] {
			order = append(order, i)
		}
	}
	for n, i := range order {
		if err := fence.check(all[i]); err != nil {
			recordAnotherPatients(ctx, appending && n == 0 && len(chosen) > 0)
			return nil, http.StatusBadGateway, fillFencedOtherPatient
		}
	}
	var covs [][]byte
	for _, i := range chosen {
		covs = append(covs, all[i])
	}
	// Part of the request could not be read, or a resource it carries is not
	// an object: a payor Organization the Coverages name may be in it, so
	// nothing else is asked for it (dtrIngressRecipient), not even to choose
	// among them.
	if out.payorUnknown() {
		read := carriedRefs(out.resources)
		for _, c := range covs {
			if payorMayBeUnread(read, out.twins, c) {
				exchangeOf(ctx).refusingFor(RefusalRouting, reasonPayorMayBeUnread)
				return nil, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread)
			}
		}
	}
	if len(covs) > 1 {
		refs, _, readErr := g.dtrPayorRefs(ctx, out)
		// As readMemberCoverage: a failed read decides only when the records
		// then do not name one payer, since the record that failed to load
		// may have named it.
		var lists [][]shnsdk.PayerIdentifier
		for _, c := range covs {
			cands, perr := refs.candidates(c)
			if perr != nil {
				lists = nil
				break
			}
			lists = append(lists, cands...)
		}
		if lists == nil || !g.coveragesNameOnePayer(lists) {
			if *readErr != nil {
				status, msg := SoRFailureResponse(*readErr)
				return nil, status, msg
			}
			exchangeOf(ctx).refusingFor(RefusalRouting, reasonMemberCoverageTwoPayers)
			return nil, http.StatusUnprocessableEntity, msgAmbiguousCoverage
		}
	}
	return covs[0], 0, ""
}

// dtrPayorRefs resolves the payor references of a $questionnaire-package
// request's coverages among the request's own resources and, for a Coverage
// the system of record supplied, the records that system's search included,
// all by the agreement rule; then, for such a Coverage, in that system, and
// for a coverage the EHR sent, as keptPayorResolver says (only to route). The
// returned unresolvedPayor classifies a payor reference nothing resolved; the
// error pointer holds a failed read.
func (g *Gateway) dtrPayorRefs(ctx context.Context, prepared *dtrIngressRequest) (*payorRefs, *unresolvedPayor, *error) {
	refs := &payorRefs{local: carriedRefs(prepared.resources), disagree: payorDisagreesInRequest}
	if !prepared.coverageObtained {
		var unresolved *unresolvedPayor
		var readErr *error
		refs.next, unresolved, readErr = g.keptPayorResolver(ctx, prepared.member)
		return refs, unresolved, readErr
	}
	refs.local = append(refs.local, carriedRefs(prepared.obtained)...)
	refs.disagree = payorDisagreesWithSearch
	var readErr *error
	refs.next, readErr = sorReferenceCallback(ctx, g.cfg.SoR)
	return refs, new(unresolvedPayor), readErr
}

// dtrIngressRecipient routes a prepared request by every coverage it
// carries: each must name a registered payer, and all of them the same one
// (422 otherwise). Each payor Organization is looked up as dtrPayorRefs
// says. payers is the payer identities the coverages named, each once: the
// identity the exchange is routed by, which decides whose answer it is.
func (g *Gateway) dtrIngressRecipient(ctx context.Context, prepared dtrIngressRequest) (string, []shnsdk.PayerIdentifier, int, string, refusalReason) {
	// Part of the request could not be read, or a resource it carries is not
	// an object, and a payor Organization any coverage names by reference may
	// be in it: unknown, not absent. Every payor reference, whether its payor
	// carries an identifier too and whether the coverage is the EHR's or the
	// system of record's, must then resolve among the resources read by an
	// entry's exact fullUrl, or the request is refused on routing
	// (payorMayBeUnread): a lookup anywhere else could address a payer the
	// request itself contradicts.
	if prepared.payorUnknown() {
		read := carriedRefs(prepared.resources)
		for _, cov := range prepared.coverages {
			if payorMayBeUnread(read, prepared.twins, cov) {
				return "", nil, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread), reasonPayorMayBeUnread
			}
		}
	}
	refs, unresolved, readErr := g.dtrPayorRefs(ctx, &prepared)
	recipient := ""
	var payers []shnsdk.PayerIdentifier
	for _, cov := range prepared.coverages {
		holder, pid, status, msg, reason := g.recipientForCoverages([][]byte{cov}, refs)
		// A failed read decides only when no payer is found: the record that
		// failed to load may have named it (unknown is not empty).
		if status != 0 && *readErr != nil {
			status, msg := SoRFailureResponse(*readErr)
			return "", nil, status, msg, ""
		}
		if msg == noPayerIdentifier {
			// An Organization reference nothing resolved names the remedy
			// that resolves it (unresolvedPayor); another kind of payor
			// keeps the bare text. A resolved payor with no payer
			// identifier already says why (recipientForCoverages).
			return "", nil, status, unresolved.refusal(msg), reason
		}
		if status != 0 {
			return "", nil, status, msg, reason
		}
		if recipient != "" && holder != recipient {
			return "", nil, http.StatusUnprocessableEntity, msgCoveragesNameTwoPayers, reasonCoveragesNameTwoPayers
		}
		recipient = holder
		if !slices.Contains(payers, pid) {
			payers = append(payers, pid)
		}
	}
	if recipient == "" {
		return "", nil, http.StatusUnprocessableEntity, noCoverageInRequestOrSoR, reasonNoCoverage
	}
	return recipient, payers, 0, "", ""
}

// unreadByPayorResolution is what of the resource res the payor resolution
// (carriedRefs) cannot read, as written, or nil when it reads all of it:
// res whole when it cannot be decoded, or is a Bundle whose entries cannot
// be read (readBundleRefs: an entry list that is not a list of objects, or
// one named in another case); otherwise each entry of a Bundle whose
// resource is neither an object nor null, or whose fullUrl is neither a
// string nor null. The entries it reads are read, so none of them is a twin
// of the payor they answer (fullURLTwins). A null entry holds
// nothing. Any of these may hold the payor Organization a coverage names.
func unreadByPayorResolution(res []byte) [][]byte {
	// Only a carried Bundle holds entries the payor resolution reads. One it
	// cannot read whole (readBundleRefs: an entry list that is not a list of
	// objects, or one named in another case; a resource that cannot be
	// decoded is none it can read) leaves every entry unread.
	var whole map[string]json.RawMessage
	if decodeMessage(res, &whole) == nil && jsonText(whole["resourceType"]) != "Bundle" {
		return nil
	}
	if !readBundleRefs(res).readable {
		return [][]byte{res}
	}
	var entries []json.RawMessage
	_ = json.Unmarshal(whole["entry"], &entries)
	var unread [][]byte
	for _, raw := range entries {
		// Members are read by their exact names: JSON is case-sensitive, so
		// a "Resource" or "FullUrl" is no resource or fullUrl, not one
		// unread. A null decodes into either target, as holding nothing.
		var entry map[string]json.RawMessage
		_ = json.Unmarshal(raw, &entry)
		var url string
		var obj map[string]json.RawMessage
		if u, ok := entry["fullUrl"]; ok && json.Unmarshal(u, &url) != nil {
			unread = append(unread, raw)
		} else if r, ok := entry["resource"]; ok && json.Unmarshal(r, &obj) != nil {
			unread = append(unread, raw)
		}
	}
	return unread
}

// heldRefusal is an opt-in refusal held until the network rules have judged
// the request (dtrIngressRequest.held).
type heldRefusal struct {
	status int
	msg    string
}

// payorUnknown reports whether a payor Organization a coverage names may be in
// a part of the request that could not be read: the request's own shape left
// unread (unread), or a resource that is not an object (opaque), which is
// unread to this rule alone.
func (r *dtrIngressRequest) payorUnknown() bool { return r.unread || r.opaque }

// payorMayBeUnread reports whether coverage names a payor by a reference the
// part of the request that could not be read may answer: one that read, the
// request's readable resources, does not resolve, or one written relative
// (Organization/id), which an Organization of that id in the unread part
// would answer too, joining the identifiers the payor is routed by
// (resolveAmong). An absolute reference that entries answer only by their
// exact fullUrl stays resolved (resolvedByFullURLOnly). A contained reference (#id) is answered by the Coverage
// itself, a self-pay payor names no payer, and a payor stating a type other
// than Organization is routed by its own identifier alone; the unread part
// can answer none of them.
func payorMayBeUnread(read []bundleRefEntry, twins fullURLTwins, coverage []byte) bool {
	var probe struct {
		Payor []struct {
			Reference string          `json:"reference"`
			Type      json.RawMessage `json:"type"`
		} `json:"payor"`
	}
	if json.Unmarshal(coverage, &probe) != nil {
		return false
	}
	for _, p := range probe.Payor {
		if p.Reference == "" || strings.HasPrefix(p.Reference, "#") || selfPayPayor(coverage, p.Type, p.Reference) {
			continue
		}
		var stated string
		if json.Unmarshal(p.Type, &stated) == nil && stated != "" && stated != "Organization" {
			continue
		}
		if !resolvedByFullURLOnly(read, p.Reference) || twins.possibleTwin(p.Reference) {
			return true
		}
	}
	return false
}

// resolvedByFullURLOnly reports whether ref is an absolute reference that at
// least one of entries answers, and every one that answers it does so by its
// exact fullUrl, never by its type and id: a part of the request that could
// not be read may hold an entry of that type and id, which would answer too.
func resolvedByFullURLOnly(entries []bundleRefEntry, ref string) bool {
	if !referenceIsAbsolute(ref) {
		return false
	}
	matched := false
	for _, e := range entries {
		if !entryAnswers(ref, e.fullURL, e.typ, e.id) {
			continue
		}
		if e.fullURL != ref || (e.typ != "" && e.id != "" && ref == e.typ+"/"+e.id) {
			return false
		}
		matched = true
	}
	return matched
}

// fullURLTwins is what the payor resolution could not read, indexed once
// (newFullURLTwins) for an entry that may be a twin of the one an absolute
// reference's exact fullUrl names: an object whose fullUrl is that very
// reference, or a fullUrl it cannot read (present, neither a string nor
// null), which may be any. Read together, the twin would answer the
// reference too. An entry that is not an object, has no fullUrl, or has
// another readable one, is no twin.
type fullURLTwins struct {
	urls       map[string]bool
	unreadable bool
}

// decodeUnreadPart decodes one part the payor resolution could not read, for
// the twin index: each is decoded once, however many payors are judged.
var decodeUnreadPart = func(raw []byte, v *any) error { return json.Unmarshal(raw, v) }

// newFullURLTwins indexes the fullUrls in unread, decoding each part once.
func newFullURLTwins(unread [][]byte) fullURLTwins {
	t := fullURLTwins{urls: map[string]bool{}}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if u, ok := x["fullUrl"]; ok && u != nil {
				if s, isText := u.(string); isText {
					t.urls[s] = true
				} else {
					t.unreadable = true
				}
			}
			for _, c := range x {
				walk(c)
			}
		case []any:
			for _, c := range x {
				walk(c)
			}
		}
	}
	for _, raw := range unread {
		var v any
		if decodeUnreadPart(raw, &v) == nil {
			walk(v)
		}
	}
	return t
}

// possibleTwin reports whether the unread part may hold a twin of the entry
// ref's exact fullUrl names.
func (t fullURLTwins) possibleTwin(ref string) bool { return t.unreadable || t.urls[ref] }

// msgCoveragesNameTwoPayers is the refusal of a request whose coverages do not
// name one payer.
const msgCoveragesNameTwoPayers = "coverages name more than one payer"

// keptPayorResolver resolves a payor Organization that a coverage the EHR
// sent names by reference alone, when the request's own resources do not
// (dtrPayorRefs asks it only then):
// the network's routing read, done only to choose the payer; nothing it reads
// is added to or changed in what is carried. It reads the Organization from
// the system of record only when that system names the patient by the
// request's member id (its records are the request's: a $questionnaire-package
// request names no fhirServer, so the system of record is the EHR's own server
// for it); the system's id for the patient is read once, only for such a
// reference. A system that cannot name the patient (its read fails) counts as
// one that does not hold it, as on a CDS Hooks request: the reference is
// unresolved, and the request is refused 422 naming the remedy. A reference
// written absolute, versioned, with a fragment, a leading slash or a dot
// segment is never read (payorOrganizationID). *unresolved classifies the
// last reference asked, when nothing resolved it, by the remedy that would
// (classifyUnresolvedPayor). *readErr holds a failed read of the Organization in the
// system of record.
func (g *Gateway) keptPayorResolver(ctx context.Context, member string) (resolve func(string) ([]byte, bool), unresolved *unresolvedPayor, readErr *error) {
	unresolved, readErr = new(unresolvedPayor), new(error)
	asked := false
	var fromSoR func(string) ([]byte, bool)
	var sorErr *error
	resolve = func(ref string) ([]byte, bool) {
		if id, ok := payorOrganizationID(ref, ""); ok && *readErr == nil {
			if !asked {
				asked = true
				named, found, err := ReadSystemOfRecord(g.cfg.SoR).PatientFHIRRefContext(ctx, member)
				switch {
				case err != nil:
					// Not held, as far as this request can tell (the failed
					// read is on the sor.read observer event): nothing is
					// read from the system of record.
				case found && named == "Patient/"+member:
					fromSoR, sorErr = sorReferenceCallback(ctx, g.cfg.SoR)
				}
			}
			if fromSoR != nil {
				if b, ok := fromSoR("Organization/" + id); ok {
					return b, true
				}
				if *sorErr != nil {
					*readErr = *sorErr
					return nil, false
				}
			}
		}
		*unresolved = classifyUnresolvedPayor(ref)
		return nil, false
	}
	return resolve, unresolved, readErr
}
