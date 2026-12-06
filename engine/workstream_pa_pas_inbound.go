//go:build !shn_coreonly

// workstream_pa_pas_inbound.go — the CONFORMANT PAS leg (pas-claim): a relaxed full-bundle subject-bind +
// the payer-side inbound handler for a conformant Da Vinci $submit Claim Bundle (Claim +
// Patient + Coverage + payor Org + Practitioner + ServiceRequest [+ QuestionnaireResponse], in any
// order). This is the only PA $submit contract — the minimized pas-claim leg + the strict
// shnsdk.ParseClaimBundle parse it used are no longer part of the contract. The PAS analog of
// workstream_pa_crd_inbound.go.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sort"
	"strings"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// The texts of the conformant PAS reads' refusals of a Claim Bundle they
// cannot read (readConformantPASSubjects).
const (
	errPASBundleUnreadable     = "parse claim bundle failed"
	errPASEntryUnreadable      = "parse bundle entry failed"
	errPASNotABundle           = "PAS request is not a Bundle"
	errPASNoClaimPatient       = "PAS bundle missing Claim.patient"
	errPASNoCoverage           = "PAS bundle carries no Coverage"
	errPASCoverageMayBeUnread  = "PAS bundle's Coverage cannot be read: an entry that cannot be read may be the Coverage the request is routed by"
	errPASAmendmentMayBeUnread = "PAS bundle has an entry that cannot be read and may be a Claim: whether it amends a prior authorization cannot be read"
)

// conformantPASSubjects holds what the conformant PAS bind extracted: the bound member and the QR/
// DiagnosticReport facts an in-process adjudicator needs (the live relay leaves adjudication to the RI).
type conformantPASSubjects struct {
	member string // the bound member id (Claim.patient, sans "Patient/")
	// refusal and reason name the network primitive, and the fixed reason, a
	// refusal the read made at every level (status != 0) is recorded on.
	refusal string
	reason  refusalReason
	// held is an opt-in refusal the bundle met, answered by the caller once
	// its network rules have judged the request (precedence).
	held *heldRefusal
	// noMember is the binding's refusal when Claim.patient resolves to a Patient
	// that holds no member key (errPatientCarriesNoMember); member is then "".
	noMember error
	qrJSON   []byte // the QuestionnaireResponse resource, or nil (R-5: optional on this leg)
	srJSON   []byte // the ServiceRequest resource (REQUIRED, R-4)
	hasDR    bool   // a DiagnosticReport entry is present (FR-20 pended branch)
}

// parseConformantPASSubjects is readConformantPASSubjects refusing every defect
// it finds, with a Coverage required. No request path calls it: every one
// judges content by its level through readConformantPASSubjects. It stays as
// the name the SDK's and the reference payer mirror's twin parsers cite, and
// as the whole-strictness read the goldens and the twin-fence tests pin.
func parseConformantPASSubjects(bundleJSON []byte) (conformantPASSubjects, int, string) {
	s, status, msg := readConformantPASSubjects(bundleJSON, true, func(string) bool { return true })
	if status == 0 && s.held != nil {
		return conformantPASSubjects{}, s.held.status, s.held.msg
	}
	return s, status, msg
}

// readConformantPASSubjects does ONE pass over a conformant PAS Claim Bundle, indexing entries by
// resourceType. Unlike the deleted strict shnsdk.ParseClaimBundle (which rejected any entry outside
// Claim/QR/SR/DR/Provenance), it TOLERATES the full conformant entry set (Patient, Coverage, payor
// Organization, Practitioner, PractitionerRole) while binding every patient reference to ONE member:
// Claim.patient + ServiceRequest.subject + Coverage.beneficiary (REQUIRED, R-4) — and
// QuestionnaireResponse.subject + DiagnosticReport.subject WHEN PRESENT (R-5: a real br-payer
// $submit may carry no QR). Engine-local (no SDK symbol).
//
// The content defects are handed to refuses, which reports whether the defect
// refuses the bundle. The checks run in the same order whatever it answers, so
// a caller whose refuses always answers true refuses every defect it finds.
//
// What refuses whatever refuses answers: a bundle that cannot be read, is not a
// Bundle or has an entry that cannot be read (the subject cannot be read, and a
// repeated member name is read one way only); a Claim with no patient (the
// subject, RuleSubjectPCI); and, when coverageAddresses is set, a bundle with
// no Coverage. coverageAddresses says the Coverage's payor addresses this
// request: the provider ingress routes it by that payor (recipientForWith). A
// payer receives a request that is already routed, so there no Coverage at all
// is the request's own shape (RuleRequestShape), handed to refuses. The other content defects, handed to
// refuses: no order and a Coverage with no beneficiary (RuleRequestShape: the
// subject is Claim.patient and routing reads Coverage.payor, so neither needs
// them), and an order, Coverage, QuestionnaireResponse or DiagnosticReport that
// names another patient, or a QuestionnaireResponse naming none
// (RulePatientMixed). A defect that does not refuse leaves the bundle bound to
// Claim.patient.
func readConformantPASSubjects(bundleJSON []byte, coverageAddresses bool, refuses func(rule string) bool) (conformantPASSubjects, int, string) {
	// A network refusal: every level, on its primitive, with the fixed reason
	// the provider's ingress records before the Hub.
	network := func(rule string, reason refusalReason, status int, msg string) (conformantPASSubjects, int, string) {
		return conformantPASSubjects{refusal: rule, reason: reason}, status, msg
	}
	var limit *relay.LimitError
	switch err := scanMessage(bundleJSON); {
	case err == nil:
	case errors.Is(err, relay.ErrDuplicateKey):
		// Read two ways: integrity.
		return network(RefusalIntegrity, reasonPASBundleUnreadable, http.StatusBadRequest, errPASBundleUnreadable)
	case errors.As(err, &limit):
		return network(RefusalLimit, reasonPASBundlePastLimits, http.StatusBadRequest, string(reasonPASBundlePastLimits)+": it "+limit.Limit())
	default:
		// No patient can be read: authority.
		return network(RefusalAuthority, reasonPASBundleUnreadable, http.StatusBadRequest, errPASBundleUnreadable)
	}
	var probe struct {
		ResourceType string          `json:"resourceType"`
		Entry        json.RawMessage `json:"entry"`
	}
	if err := decodeMessage(bundleJSON, &probe); err != nil {
		return network(RefusalAuthority, reasonPASBundleUnreadable, http.StatusBadRequest, errPASBundleUnreadable)
	}
	if probe.ResourceType != "Bundle" {
		return network(RefusalAuthority, reasonPASNotABundle, http.StatusBadRequest, errPASNotABundle)
	}
	var entries []json.RawMessage
	if len(probe.Entry) > 0 && string(probe.Entry) != "null" && json.Unmarshal(probe.Entry, &entries) != nil {
		// No entry, the Claim's among them, can be read: authority.
		return network(RefusalAuthority, reasonPASBundleUnreadable, http.StatusBadRequest, errPASBundleUnreadable)
	}
	var (
		s                          conformantPASSubjects
		claimPat                   string
		srSubject                  string
		qrSubject                  string
		covBene                    string
		drSubject                  string
		covJSON, drJSON            []byte
		haveClaim, haveSR, haveCov bool
		// unread is an entry after the Claim that cannot be read; one before
		// the first Coverage may be the Coverage the request is routed by.
		unread, unreadBeforeCoverage bool
	)
	// The entries are read in document order. One that cannot be read before
	// the Claim leaves the patient unread, so the subject cannot be bound
	// (authority). After it, the entry is passed over and the walk goes on:
	// what is left unread is the request's own shape, judged once the
	// network rules have judged the request.
	for _, raw := range entries {
		e, rt, ok := readPASEntry(raw)
		if !ok {
			if !haveClaim {
				return network(RefusalAuthority, reasonPASEntryUnreadable, http.StatusBadRequest, errPASEntryUnreadable)
			}
			unread = true
			// Only an entry that could itself be a Coverage may be the one the
			// request is routed by; one that cannot is the bundle's own shape.
			unreadBeforeCoverage = unreadBeforeCoverage || (!haveCov && couldBeCoverage(raw))
			continue
		}
		ref := func(field string) string {
			raw := map[string]json.RawMessage{"patient": rt.Patient, "subject": rt.Subject, "beneficiary": rt.Beneficiary}[field]
			var v struct {
				Reference string `json:"reference"`
			}
			_ = decodeMessage(raw, &v)
			return v.Reference
		}
		switch rt.ResourceType {
		case "Claim":
			// Bind the member from the OPERATIVE Claim — the FIRST Claim entry, exactly as br-payer
			// selects it (PasBundleValidator.validateCommon → getEntryFirstRep). A PAS Claim Update
			// may also carry the PRIOR Claim as a non-first entry: from PAS 2.1 the IG requires it
			// (the sdk carries the submitted Claim), and at 2.0 a requester's own update, one built at 2.1 or 2.2
			// and translated down, or one from an earlier SDK may still carry it. It must NOT clobber
			// the operative Claim.patient, whatever the line. First-Claim-wins.
			if !haveClaim {
				claimPat, haveClaim = ref("patient"), true
			}
		case "ServiceRequest", "DeviceRequest":
			// The ORDER entry — a procedure ServiceRequest OR a DME DeviceRequest (HomeOxygen
			// provider-data lane; the SDK PAS builder carries the order as convergence-sr or
			// convergence-dr per resourceType). Both bind the order subject the same way; haveSR
			// gates "an order is present" regardless of order resource type.
			srSubject, haveSR, s.srJSON = ref("subject"), true, e.Resource
		case "Coverage":
			covBene, haveCov, covJSON = ref("beneficiary"), true, e.Resource
		case "QuestionnaireResponse":
			qrSubject, s.qrJSON = ref("subject"), e.Resource
		case "DiagnosticReport":
			drSubject, s.hasDR, drJSON = ref("subject"), true, e.Resource
		default:
			// Patient / Organization / Practitioner / PractitionerRole / Provenance — tolerated.
		}
	}
	// The network rules first, at every level: a Claim that names no patient
	// (authority), and, where the Coverage's payor addresses the request
	// (coverageAddresses), a bundle that carries no Coverage or whose first
	// readable Coverage comes after an entry that cannot be read, which may
	// itself be the Coverage the request is routed by (routing).
	if !haveClaim || claimPat == "" {
		return network(RefusalAuthority, reasonPASNoClaimPatient, http.StatusBadRequest, errPASNoClaimPatient)
	}
	// An entry that cannot be read and could be the Coverage comes first: a
	// bundle whose only Coverage cannot be read may carry one, so it is
	// never told it carries none (unknown, not absent).
	if coverageAddresses && unreadBeforeCoverage {
		return network(RefusalRouting, reasonPASCoverageMayBeUnread, http.StatusBadRequest, errPASCoverageMayBeUnread)
	}
	if coverageAddresses && !haveCov {
		return network(RefusalRouting, reasonPASNoCoverage, http.StatusBadRequest, errPASNoCoverage)
	}
	// Claim.patient names the patient by FHIR's reference grammar. A
	// requester may write a bundle's references absolute
	// ("https://shn.example/fhir/Patient/MBR" not "Patient/MBR"), as SDK requesters before
	// shn-sdk v1.9.0 and gateways before v1.8.0 did on the reference-payer lane; either form
	// reads as the id, so the patient-consistency fence below compares the SAME member identity.
	// A Claim.patient that names no Patient, or names it by an id that names no one, is
	// bound to no one: the request is read no further, and the binding refuses it on
	// authority at every level (errMemberNamesNoOne).
	member, conforms, noMember := pasClaimSubject(bundleJSON, claimPat)
	if noMember != nil {
		return conformantPASSubjects{noMember: noMember}, 0, ""
	}
	if memberNamesNoOne(member) {
		return conformantPASSubjects{member: member}, 0, ""
	}
	// Then the opt-in checks, each handed to refuses. The first that refuses
	// is held (s.held), not answered: the caller answers it once its own
	// network rules have judged the request (the subject's binding, and on
	// the provider's side its routing), so a network rule decides first and
	// a request's recorded rule does not change with the level when one
	// bites. Nothing after it is judged by an opt-in check, as when it was
	// answered at once.
	hold := func(rule string, status int, msg string) {
		if s.held == nil && refuses(rule) {
			s.held = &heldRefusal{status, msg}
		}
	}
	// What is left unread after the Claim is the request's own shape: carried
	// below structural. It may be the order or the Coverage the bundle seems
	// to lack, so it is held first: a part judged missing beside it never
	// answers (unknown, not absent).
	if unread {
		hold(RuleRequestShape, http.StatusBadRequest, errPASEntryUnreadable)
	}
	if !haveSR {
		hold(RuleRequestShape, http.StatusBadRequest, "PAS bundle missing order (ServiceRequest or DeviceRequest)")
	}
	// No Coverage at all, where it does not address the request (a payer's
	// inbound: the request is already routed), and a Coverage without a
	// beneficiary, are the request's own shape.
	if !haveCov && s.held == nil {
		hold(RuleRequestShape, http.StatusBadRequest, errPASNoCoverage)
	}
	if haveCov && covBene == "" && s.held == nil {
		hold(RuleRequestShape, http.StatusBadRequest, "PAS bundle missing Coverage.beneficiary")
	}
	// Each other subject is read by the same structure as Claim.patient
	// (pasPatientRefMember): a URN or "#<id>" naming the member's Patient is the
	// member. One that names no Patient so is compared as written, which names
	// no member this binds.
	var doc map[string]any
	_ = decodeMessage(bundleJSON, &doc)
	subjectOf := func(holderJSON []byte, ref string) string {
		if id, _, ok := readPatientReference(ref); ok {
			return id
		}
		var holder map[string]any
		_ = decodeMessage(holderJSON, &holder)
		if m, _, err := pasPatientRefMember(doc, holder, ref); err == nil && m != "" {
			return m
		}
		return ref
	}
	// An id that names one Patient by structure but is not a FHIR id binds as
	// written: whether to refuse it is the participant's conformance choice.
	if !conforms && s.held == nil {
		hold(RuleRequestShape, http.StatusBadRequest, msgPASPatientIDNotFHIRID)
	}
	if s.held == nil && ((haveSR && subjectOf(s.srJSON, srSubject) != member) ||
		(covBene != "" && subjectOf(covJSON, covBene) != member)) {
		hold(RulePatientMixed, http.StatusForbidden, "inconsistent patient in PAS bundle")
	}
	// A QR with no subject could carry answers adjudicated for a different
	// patient, so when a QR is present its subject is REQUIRED. Identical to the
	// published SDK Responder's fence (sdk bindConformantClaimSubject), which
	// enforced this first — this twin had been left behind (twin-fence corpus:
	// upd-qr-missing-subject).
	if s.held == nil && s.qrJSON != nil && qrSubject == "" {
		hold(RulePatientMixed, http.StatusForbidden, "PAS bundle QuestionnaireResponse missing subject")
	}
	if s.held == nil && qrSubject != "" && subjectOf(s.qrJSON, qrSubject) != member {
		hold(RulePatientMixed, http.StatusForbidden, "inconsistent patient in PAS bundle")
	}
	if s.held == nil && s.hasDR && subjectOf(drJSON, drSubject) != member {
		hold(RulePatientMixed, http.StatusForbidden, "inconsistent patient in PAS bundle")
	}
	if s.held == nil && pasCarriesAnotherPatient(bundleJSON, member) {
		hold(RulePatientMixed, http.StatusForbidden, "inconsistent patient in PAS bundle")
	}
	s.member = member
	return s, 0, ""
}

// pasSubjectElements are the elements whose declared target is the patient a
// resource is about, the same set pasGraph.subjectMismatch binds: a reference
// there names a patient whether or not its type says so, so one that names it
// only by identifier names a patient.
var pasSubjectElements = map[string]bool{"patient": true, "subject": true, "beneficiary": true, "for": true, "subjectReference": true, "patientReference": true}

// patientByIdentifier reads ref, found under element, as a reference that
// names a patient by identifier alone: it has no reference, and its element's
// target is the patient (pasSubjectElements) or its type is Patient. ok is
// false for any other reference.
func patientByIdentifier(ref map[string]any, element string) (system, value string, ok bool) {
	if literal, _ := ref["reference"].(string); literal != "" {
		return "", "", false
	}
	id, isID := ref["identifier"].(map[string]any)
	if !isID {
		return "", "", false
	}
	typ, _ := ref["type"].(string)
	if !pasSubjectElements[element] && typ != "Patient" && typ != "http://hl7.org/fhir/StructureDefinition/Patient" {
		return "", "", false
	}
	system, _ = id["system"].(string)
	value, _ = id["value"].(string)
	return system, value, true
}

// pasCarriesIdentifier reports whether p carries the identifier id (a
// Reference's identifier) exactly: its system and value.
func pasCarriesIdentifier(p map[string]any, id any) bool {
	want, ok := id.(map[string]any)
	if !ok {
		return false
	}
	ids, _ := p["identifier"].([]any)
	for _, have := range ids {
		if m, ok := have.(map[string]any); ok && m["system"] == want["system"] && m["value"] == want["value"] {
			return true
		}
	}
	return false
}

// pasPartySlotMark is the member pasPartySlotsRead adds to its read of a
// slot naming an entry party, by which the walk knows that slot's reference
// names the party. Its name holds a byte that is not UTF-8, so no decoded
// document carries it: a decoder refuses or replaces such a byte.
const pasPartySlotMark = "\xffpas-party-slot"

// pasEntryParties is each Patient entry of doc that is a Coverage's party
// (shnsdk.CoverageEntryParties: a dependent's parent carried as an entry of its
// own), by its fullUrl. The rule is read once per Bundle.
func pasEntryParties(doc map[string]any) map[string]map[string]any {
	set := shnsdk.CoverageEntryParties(doc)
	if len(set) == 0 {
		return nil
	}
	out := make(map[string]map[string]any, len(set))
	entries, _ := doc["entry"].([]any)
	for _, e := range entries {
		em, _ := e.(map[string]any)
		fullURL, _ := em["fullUrl"].(string)
		if res, ok := em["resource"].(map[string]any); ok && set[fullURL] {
			out[fullURL] = res
		}
	}
	return out
}

// pasPartySlotsRead is cov, the resource of entry (a Coverage entry), as the
// walk reads it: a subscriber or policyHolder naming the Coverage's party
// names that person, not the member, so an identifier beside the slot's
// reference that the party carries is the party's and is not read; the rest
// of the slot is. The party is a Patient contained in the Coverage
// (shnsdk.CoverageParty), named by a local reference, which names no patient; or a
// Patient entry of the Bundle (one of entryParties), named by a reference
// that resolves to its fullUrl from entry (shnsdk.BundleReferenceURL): each such
// slot, as read, carries pasPartySlotMark, and its reference names the party,
// not a patient.
func pasPartySlotsRead(entry, cov map[string]any, entryParties map[string]map[string]any) map[string]any {
	out := make(map[string]any, len(cov))
	for k, v := range cov {
		out[k] = v
	}
	contained, _ := cov["contained"].([]any)
	for _, k := range []string{"subscriber", "policyHolder"} {
		slot, _ := cov[k].(map[string]any)
		ref, _ := slot["reference"].(string)
		var party map[string]any
		for _, c := range contained {
			if cr, ok := c.(map[string]any); ok && strings.HasPrefix(ref, "#") && cr["id"] == ref[1:] && shnsdk.CoverageParty(cov, cr) {
				party = cr
			}
		}
		entryParty := false
		if party == nil && ref != "" {
			party = entryParties[shnsdk.BundleReferenceURL(entry, ref)]
			entryParty = party != nil
		}
		if party == nil {
			continue
		}
		read := make(map[string]any, len(slot))
		for m, v := range slot {
			if m == "identifier" && pasCarriesIdentifier(party, v) {
				continue
			}
			read[m] = v
		}
		if entryParty {
			read[pasPartySlotMark] = true
		}
		out[k] = read
	}
	return out
}

// pasMemberIdentifiers reports whether p, a Patient, carries the member
// identifier for member (mine) and whether it carries one for anyone else
// (another).
func pasMemberIdentifiers(p map[string]any, member string) (mine, another bool) {
	ids, _ := p["identifier"].([]any)
	for _, id := range ids {
		m, ok := id.(map[string]any)
		if !ok || m["system"] != shnsdk.MemberSystem {
			continue
		}
		if m["value"] == member {
			mine = true
		} else {
			another = true
		}
	}
	return mine, another
}

// pasCarriesAnotherPatient reports whether a conformant PAS bundle is, carries
// or names a patient other than member (Claim.patient's), anywhere in it: an
// entry, a contained resource or an element nested in either. The
// entry-level subjects are read by its callers themselves; this reads
// everything else the same way:
//   - a Patient is the member when it carries no member identifier for anyone
//     else and is the member by its own identity: an entry by its id or the
//     member identifier (its fullUrl alone does not make it the member), a
//     contained one by the member identifier (its id is local).
//   - a Coverage's party is another person the Coverage names (a dependent's
//     parent), so its own identity is not checked; what it names is. It is a
//     Patient contained in a Coverage entry that the Coverage's subscriber or
//     policyHolder names (shnsdk.CoverageParty; a Coverage carried inside another resource
//     has none), or a Patient entry of its own that only such slots name
//     (shnsdk.CoverageEntryParties, by its exact fullUrl or a relative reference
//     resolving to it from the Coverage entry, never by id alone). That
//     slot's reference, and an identifier the party carries beside it, name
//     the party; any other reference to the party names another patient.
//   - a reference whose identifier is in the member system names that member,
//     in any element, of any type and beside a literal reference or not;
//   - a reference whose reference names "Patient/<id>" names that member
//     (pasMemberFromRef: in either spelling, under any base, versioned or
//     not);
//   - a reference that carries a "Patient" segment but names no Patient by
//     FHIR's reference grammar (patientLike: "urn:Patient/<id>",
//     "#Patient/<id>", one behind white space, "Patient/" inside another
//     reference) names a patient this cannot know: it is unreadable, never
//     the member and never read as another patient by its text;
//   - any other reference with no reference that names a patient, by an
//     element whose target is the patient (pasSubjectElements) or by its type,
//     names the member only by one of the member's identifiers: the member
//     identifier, or one the member's Patient entry carries.
//
// A urn:uuid: or #id reference names the entry or contained resource it
// points at, which is read in its own right. The Bundle's own elements are
// read as well. A bundle this cannot read is reported as naming another
// patient: never read as naming no one.
//
// It is pasOtherPatients' two answers read as one: a request that names an
// unreadable patient may name another. A participant's own policy decides
// what each means (a payer's Smart Gateway at strict refuses either; the
// SDK's Responder refuses another and hands the unreadable to its
// Adjudicator).
func pasCarriesAnotherPatient(bundleJSON []byte, member string) bool {
	another, unreadable := pasOtherPatients(bundleJSON, member)
	return another || len(unreadable) > 0
}

// pasOtherPatients reads a PAS request Bundle as pasCarriesAnotherPatient
// does, with its two answers apart: another reports a patient other than
// member, and unreadable lists each reference that carries a "Patient"
// segment but names no Patient by FHIR's reference grammar (patientLike), as
// written, each once, in byte order. The read stops at the first other patient,
// so the list is complete only when another is false. Unknown is not empty: such
// a reference is never dropped, and never read as the member.
func pasOtherPatients(bundleJSON []byte, member string) (another bool, unreadable []string) {
	seen := map[string]bool{}
	another = pasReadOtherPatients(bundleJSON, member, seen)
	for ref := range seen {
		unreadable = append(unreadable, ref)
	}
	sort.Strings(unreadable)
	return another, unreadable
}

// pasReadOtherPatients is pasOtherPatients' read: it reports another patient,
// and adds each unreadable reference it meets to unreadable.
func pasReadOtherPatients(bundleJSON []byte, member string, unreadable map[string]bool) bool {
	var doc map[string]any
	if decodeMessage(bundleJSON, &doc) != nil {
		return true
	}
	entries, _ := doc["entry"].([]any)
	isMemberEntry := func(p map[string]any) bool {
		mine, another := pasMemberIdentifiers(p, member)
		return !another && (mine || p["id"] == member)
	}
	isMemberContained := func(p map[string]any) bool {
		mine, another := pasMemberIdentifiers(p, member)
		return mine && !another
	}
	// A Coverage's party carried as an entry of its own is another person:
	// neither its identity nor its identifiers are the member's.
	entryParties := pasEntryParties(doc)
	own := map[[2]string]bool{{shnsdk.MemberSystem, member}: true}
	for _, e := range entries {
		em, _ := e.(map[string]any)
		res, _ := em["resource"].(map[string]any)
		fullURL, _ := em["fullUrl"].(string)
		if res["resourceType"] != "Patient" || entryParties[fullURL] != nil || !isMemberEntry(res) {
			continue
		}
		ids, _ := res["identifier"].([]any)
		for _, id := range ids {
			if m, ok := id.(map[string]any); ok {
				system, _ := m["system"].(string)
				value, _ := m["value"].(string)
				own[[2]string{system, value}] = true
			}
		}
	}
	namesAnother := func(ref map[string]any, element string) bool {
		// A resource's own identifier (QuestionnaireResponse.identifier is a
		// single Identifier) is not a reference.
		if _, isResource := ref["resourceType"]; isResource {
			return false
		}
		// A member identifier names that member, beside a literal reference
		// or not.
		if id, ok := ref["identifier"].(map[string]any); ok && id["system"] == shnsdk.MemberSystem && id["value"] != member {
			return true
		}
		if literal, ok := ref["reference"].(string); ok && literal != "" {
			// A slot's reference to the Coverage's entry party names that
			// person, not a patient.
			if _, party := ref[pasPartySlotMark]; party {
				return false
			}
			if _, _, ok := readPatientReference(literal); !ok && patientLike(literal) {
				// Its patient is unknown: recorded, never compared by its text.
				unreadable[literal] = true
				return false
			}
			m, names := patientRefCompared(literal)
			return names && m != member
		}
		if id, ok := ref["identifier"].(map[string]any); ok && id["system"] == shnsdk.MemberSystem {
			return false
		}
		system, value, ok := patientByIdentifier(ref, element)
		return ok && !own[[2]string{system, value}]
	}
	// visit reads v, found under element; patient says whether a Patient there
	// is checked (not for an entry's own, read below, nor a party's).
	var visit func(v any, element string, patient bool) bool
	visit = func(v any, element string, patient bool) bool {
		switch x := v.(type) {
		case []any:
			for _, c := range x {
				if visit(c, element, patient) {
					return true
				}
			}
		case map[string]any:
			if patient && x["resourceType"] == "Patient" && !isMemberContained(x) {
				return true
			}
			if namesAnother(x, element) {
				return true
			}
			for k, c := range x {
				if visit(c, k, true) {
					return true
				}
			}
		}
		return false
	}
	// The Bundle's own elements (its signature's who and onBehalfOf among
	// them) are read as any other element is.
	for k, v := range doc {
		if k != "entry" && visit(v, k, true) {
			return true
		}
	}
	for _, e := range entries {
		em, _ := e.(map[string]any)
		res, _ := em["resource"].(map[string]any)
		fullURL, _ := em["fullUrl"].(string)
		// A Coverage's party carried as an entry of its own is another person,
		// so its identity is not checked; what it names is, below.
		if res["resourceType"] == "Patient" && entryParties[fullURL] == nil && !isMemberEntry(res) {
			return true
		}
		if res["resourceType"] == "Coverage" {
			// Only a Bundle entry's own Coverage has a party (shnsdk.CoverageParty),
			// as the answer's check reads it: a Coverage carried inside another
			// resource has none, so every Patient it contains is read.
			res = pasPartySlotsRead(em, res, entryParties)
			if list, ok := res["contained"].([]any); ok {
				for _, cr := range list {
					crm, _ := cr.(map[string]any)
					if visit(cr, "contained", crm == nil || !shnsdk.CoverageParty(res, crm)) {
						return true
					}
				}
				rest := make(map[string]any, len(res))
				for k, v := range res {
					if k != "contained" {
						rest[k] = v
					}
				}
				res = rest
			}
		}
		if visit(res, "", false) {
			return true
		}
	}
	return false
}

// pasMemberFromRef is the name a reference reads as on the PAS legs: the
// Patient id it names by FHIR's reference grammar (readPatientReference), in
// either the relative ("Patient/MBR") or the absolute ("https://host/base/Patient/MBR")
// form, versioned or not; any other reference reads as itself, so it never
// reads as a member id and the consistency fences compare it as written. A
// requester may write a bundle's references absolute (SDK requesters before
// shn-sdk v1.9.0 and gateways before v1.8.0 did on the reference-payer lane).
// "Patient/" found inside another reference ("Basic/1/_history/Patient/2",
// "#Patient/2") names no Patient.
func pasMemberFromRef(ref string) string {
	if id, _, ok := readPatientReference(ref); ok {
		return id
	}
	return ref
}

// msgPASPatientIDNotFHIRID is a PAS request whose Claim.patient names one
// Patient by an id that is not a FHIR id: the request's own shape
// (RuleRequestShape), refused only where the participant's level refuses it.
const msgPASPatientIDNotFHIRID = "PAS bundle Claim.patient names its Patient by an id that is not a FHIR id"

// pasPatientRefMember is the member a PAS request's patient reference names, read by
// structure: the one reading the inquiry, the submission and the update share, for
// Claim.patient and for each other subject they compare with it. holder is the
// resource that carries ref, whose contained list a "#<id>" names into.
//
// A Patient reference (readPatientReference) names its id. A "#<id>" or URN that
// names one Patient (claimPatientTarget: one the holder contains, or the one Bundle
// entry under that fullUrl) names that Patient's member, as a Patient/<id> naming it
// would: a contained Patient its member identifier (containedPatientMember; its id is
// local to its holder, never a member id), an entry its id, else its member
// identifier. Such a Patient that holds no member key names no one
// (errPatientCarriesNoMember): never the reference's text, which every request
// naming its patient so would share. Any other reference names no Patient: "", which
// names no one.
func pasPatientRefMember(doc, holder map[string]any, ref string) (member string, conforms bool, err error) {
	if id, conforms, ok := readPatientReference(ref); ok {
		return id, conforms, nil
	}
	p, contained, ambiguous := claimPatientTarget(doc, holder, ref)
	if ambiguous {
		// A URN a possible twin may answer names no single Patient: the
		// patient cannot be identified (authority), never bound by default.
		return "", false, errPASPatientReferenceAmbiguous
	}
	if p == nil {
		return "", false, nil
	}
	if !contained {
		if id, _ := p["id"].(string); id != "" {
			return id, true, nil
		}
	}
	if m, ok := containedPatientMember(p); ok {
		return m, true, nil
	}
	return "", true, errPatientCarriesNoMember
}

// pasClaimSubject is the member a PAS submit or update names by its operative
// Claim's patient reference (pasPatientRefMember), and whether the id it is read
// from is a FHIR id. A bundle that cannot be read as a JSON object names no one.
func pasClaimSubject(bundleJSON []byte, ref string) (member string, conforms bool, err error) {
	if id, conforms, ok := readPatientReference(ref); ok {
		return id, conforms, nil
	}
	var doc map[string]any
	if decodeMessage(bundleJSON, &doc) != nil {
		return "", false, nil
	}
	return pasPatientRefMember(doc, firstClaim(doc), ref)
}

// ingressPASNativeSubject resolves the bound member of a conformant PAS
// bundle to a pci (origination side), with its
// opt-in refusals held (readConformantPASSubjects), not answered: the
// ingress answers the held refusal once its routing has judged the request,
// so a network rule decides first. Every refusal it answers is one at every
// level, recorded on its primitive.
func (g *Gateway) ingressPASNativeSubject(ctx context.Context, bundleJSON []byte) (string, *heldRefusal, int, string) {
	// The request is routed by its Coverage's payor: no Coverage refuses at
	// every level.
	s, status, msg := readConformantPASSubjects(bundleJSON, true, func(rule string) bool {
		return g.guard(ctx, KindContent, rule, bundleJSON)
	})
	if status != 0 {
		exchangeOf(ctx).refusingFor(s.refusal, s.reason)
		return "", nil, status, msg
	}
	// A refusal held leaves no rule behind for a later refusal that names
	// none of its own; it is named again when it is answered
	// (answerPASHeld).
	if s.held != nil {
		exchangeOf(ctx).refusing("")
	}
	if s.noMember != nil {
		status, msg := pasBindingFailure(ctx, s.noMember)
		return "", nil, status, msg
	}
	pci, found, readErr := g.resolveSubjectPCIFrom(ctx, s.member, bundleJSON, pasSubjectResource(bundleJSON))
	if readErr != nil {
		status, msg := subjectBindingFailure(ctx, readErr)
		return "", nil, status, msg
	}
	if !found {
		// Only a participant that requires known members gets here: a check
		// it opted into, recorded as conformance, and held as the bundle's
		// own opt-in refusals are.
		if s.held == nil {
			s.held = &heldRefusal{http.StatusBadRequest, "unknown member"}
		}
		return "", s.held, 0, ""
	}
	return pci, s.held, 0, ""
}

// handlePASNativeInbound serves the conformant PAS leg payer-side: decrypt, subject-bind the
// conformant request by this payer's own system, forward the bundle to the responder (native relays the
// bundle byte-verbatim to the real RI's /Claim/$submit AND records the submit-cell ledger write;
// an injected LegResponder adjudicates in-process AND records the same write), and relay the
// response. The response member-fence (R-7) is namespace-aware: on by default, standing down
// only for a foreign result; explained below. The response is never egress-$validated (R-8).
//
// Store side-effects: BOTH responder paths return a Commit — RecordPendedClaim on pend (the
// load-bearing pend→update handoff depends on it) and the decision on approve/deny. "Pure relay" is
// a WIRE property only — the ledger write is an ORTHOGONAL Store side-effect. This handler mirrors
// handlePASInbound's build-response-BEFORE-Commit ordering: build the response leg, run the
// Commit, THEN write — so a response-leg failure can never orphan the pend ledger. (A Commit-nil
// result simply relays.)
//
// Response member-fence (R-7) is NAMESPACE-AWARE: it runs BY DEFAULT and stands DOWN only when the
// responder declares the result foreign by its per-result flag (native-forward path). The bound REQUEST above + the
// substrate's correlation-binding (the response reaches only this exchange's originator) remain the
// backstop on the relay path. OWD-G6 / FR-36.
//
// R-7 (fence iff !ResponseSubjectForeign): a real RI responds in its OWN patient namespace (br-payer
// returns Patient/SubscriberExample, not the request's member), so a ClaimResponse.patient ==
// bound-member check is a category error for a verbatim relay and would 403 every valid response —
// hence the member-match stands down there; a non-relayed response IS member-fenced strict.
// (handleCRDNativeInbound has no response fence at all — but the reason differs: CRD cards carry no
// patient ref, whereas a ClaimResponse does.)
//
// R-8: a verbatim foreign RI's Da Vinci PAS output declares its source
// contract. SHN does not stamp or certify unchanged foreign bytes, so
// $validating it would 422 a valid response — the relay stands down
// (br-payer validates its own output). Ownership admits only a relayed answer
// on this leg (admit, below), so no answer this gateway built reaches it and
// the response is never egress-$validated.
func (g *Gateway) handlePASNativeInbound(w http.ResponseWriter, r *http.Request, env shnsdk.Envelope, tok shnsdk.Token, bundleJSON []byte, answerTok string) {
	boundPatientRef, subjectPCI, status, msg := g.conformantPASBindContext(r.Context(), bundleJSON)
	if status != 0 {
		g.refuseInbound(w, r, legPASClaim, env, tok, answerTok, status, msg, nil)
		return
	}
	// Everything the payer records about the claim is keyed by its own binding
	// of the member the claim names (bindInboundSubject), never by the token. A
	// correlation id is the requester's own trace id: another patient's
	// authorization under the same id shares nothing with this one, so the claim
	// is carried to the payer like any other.
	g.noteSubjectBinding(r.Context(), "pas-claim", env.Metadata.CorrelationID, tok.Subject, subjectPCI)
	// The carried request, judged at the payer's own level before its system
	// sees it; none and observe carry it unchecked.
	if !g.carriedRequestAccepted(w, r, legPASClaim, env, tok, answerTok, bundleJSON) {
		return
	}
	g.notePASRequester(r.Context(), bundleJSON, env.Metadata.CorrelationID, "pas-claim")
	capture := &nativeCertificationCapture{}
	defer func() {
		if capture.attempted {
			g.conformance().certify("pas-claim", "payer-native", env.Metadata.CorrelationID, shnsdk.LineOf(answerTok), capture.request, capture.response)
		}
	}()
	observationContext := context.WithValue(r.Context(), nativeCertificationKey{}, capture)
	// The verified requester this exchange came from, and the notes the leg raises
	// for the operator, travel beside it (workstream_pa_pasleg.go): the pend ledger namespaces
	// every lookup key by the requester that submitted the claim, and that is the
	// engine's fact, never the content seam's.
	observationContext, pasLeg := withPASLeg(observationContext, env.Metadata.Sender)
	result, err := g.cfg.Responder.Handle(observationContext, "pas-claim", env.Metadata.CorrelationID, subjectPCI, bundleJSON)

	// Rollback on any pre-commit early return (the seam carries it for the update leg; submit
	// acquires no claim, so Rollback is nil today). Mirrors handlePASInbound.
	committed := false
	defer func() {
		if !committed && result.Rollback != nil {
			// Releasing the claim is the pend ledger's write.
			stopLedger := exchangeOf(r.Context()).stage(addLedger)
			result.Rollback()
			stopLedger()
		}
	}()
	if err != nil {
		g.responderFailed(w, r, legPASClaim, env, tok, answerTok, err)
		return
	}
	if result.Status != 0 {
		// This gateway's own refusal (no body of the payer's) made after the
		// payer's system answered says so; the payer's own answer is relayed as
		// it is.
		if result.Response.Ownership() == 0 && pasLeg.afterPayerAnswered() {
			result.Message = withPayerAnsweredNote(result.Message)
		}
		g.respondLegError(w, r, "payer-coverage", "pas-response", "pas-claim",
			env.Metadata.CorrelationID, result, tok.Subject, env.Metadata.Sender, "", answerTok)
		return
	}
	responseFHIR, err := g.admit(result.Response, answerKey("pas-claim", relay.OutcomeAnswered))
	if err != nil {
		g.refuseAfterPayerAnswered(w, r, pasLeg, legPASClaim, env, tok, answerTok, http.StatusInternalServerError, errOwnershipFault, nil)
		return
	}
	// The direction flips here: everything validated below is THIS participant's own
	// answer (the payer's ClaimResponse), not the peer's request handleInbound
	// tagged the context with.
	fc := findingContextFrom(r.Context())
	fc.Whose = "own"
	r = r.WithContext(withFindingContext(r.Context(), fc))
	// Native operation success is always a complete Bundle, regardless of the
	// responder implementation. Resource-level builders and polling stay separate.
	// A relayed answer is the participant's own content: below strict an answer
	// this gateway cannot read, or whose subjects do not bind, is relayed as the
	// payer sent it and nothing is written from it (payerAnswerRead).
	read := g.newPayerAnswerRead(r.Context(), result, responseFHIR, pasLeg.unreadRule())
	if _, bad := validateNativePASResponseAt(responseFHIR, g.pasAnswerRead(answerTok, responseFHIR).Line); bad.Status != 0 && read.refusesUnreadable(RuleAnswerShape) {
		g.refuseAfterPayerAnswered(w, r, pasLeg, legPASClaim, env, tok, answerTok, bad.Status, bad.Message, nil)
		return
	}
	// (C) outbound fence — two-predicate, namespace-aware: member-fence
	// the ClaimResponse iff !ResponseSubjectForeign (R-7 — a real br-payer answers in its OWN namespace,
	// so the member-match stands down for a verbatim relay; a non-relaying LegResponder answers in SHN's
	// member namespace, both flags false, so it fences strict). Re-adds the (C) fence the minimized
	// pas-claim leg carries, before that leg is deleted (OWD-G6 prove-first).
	if status, msg := g.fenceResponseSubjectWith(r.Context(), "pas-claim", boundPatientRef, env.Metadata.CorrelationID, result, read.refuses); status != 0 {
		g.refuseAfterPayerAnswered(w, r, pasLeg, legPASClaim, env, tok, answerTok, status, msg, nil)
		return
	}
	// Build the response leg BEFORE committing payer state so a response-leg
	// failure (unknown requester, seal, encode) cannot orphan the pended-claim ledger.
	//
	// Stamp honesty: the stamp is
	// content-descriptive, so a VERBATIM FOREIGN RELAY is now left UNSTAMPED. With multiple
	// native lines, stamping SHN's own line onto a partner's bytes would assert something
	// about a payload this build did not produce and cannot vouch for — and the originator's
	// stamp-verify would then reject a perfectly good relay whose partner answered at another
	// line. Absence of a stamp is tolerated by design (the frames-absent precedent), so
	// omission is the honest answer. An SHN-produced answer is stamped at its BUILT line.
	stampTok := stampForBuiltAnswer(result, answerTok)
	respBytes, status, msg := g.buildResponseLeg(r, "payer-coverage", "pas-response", "pas-claim", env.Metadata.CorrelationID,
		result.Response, answerKey("pas-claim", relay.OutcomeAnswered), g.successFrame(r.Context(), env.Metadata.Sender, result.stated(), successMediaType(result.Response), stampTok, result.Response.Edits()),
		tok.Subject, env.Metadata.Sender, "")
	if status != 0 {
		writeResponseLegFailure(w, status, msg)
		return
	}
	writeFailed := false
	// An answer relayed unread writes nothing: the Commit is not run, and the
	// deferred Rollback releases whatever the responder acquired, exactly as
	// on any other exit that does not commit.
	if read.read() && result.Commit != nil {
		stopLedger := exchangeOf(r.Context()).stage(addLedger)
		err := result.Commit()
		stopLedger()
		if err != nil {
			// The payer has already answered, and the relay is not the ledger's
			// to withhold: what could not be recorded is reported to the
			// operator, and the payer's answer still reaches the requester.
			writeFailed = true
			g.payerLocalWriteFailed("pas-claim", env.Metadata.CorrelationID, err)
		}
	}
	committed = read.read() && !writeFailed
	if !read.read() {
		g.payerLocalWriteSkipped("pas-claim", env.Metadata.CorrelationID, read.unread)
	}
	for _, kind := range pasLeg.notes {
		g.observe(ObserverEvent{Kind: kind, Direction: "ingress", LegType: "pas-claim",
			CorrelationID: env.Metadata.CorrelationID, Counterpart: env.Metadata.Sender})
	}
	for _, n := range pasLeg.detailed {
		log.Printf("gateway: %s: leg pas-claim correlation %s: %s", n.kind, env.Metadata.CorrelationID, n.detail)
		g.observe(ObserverEvent{Kind: n.kind, Direction: "ingress", LegType: "pas-claim",
			CorrelationID: env.Metadata.CorrelationID, Counterpart: env.Metadata.Sender, Detail: n.detail})
	}
	writeLeg(w, respBytes)
}

// handlePASUpdateNativeInbound serves the CONFORMANT amended-re-POST leg (pas-claim-update)
// payer-side: decrypt, subject-bind + FR-32-gate the conformant update request by this payer's own
// system (conformantPASUpdateBind — the subject + the supplemental-data Provenance attribution), forward the
// bundle to the responder, and relay the response. It is the UPDATE-family mirror of
// handlePASNativeInbound (the conformant SUBMIT leg): same Rollback-on-any-pre-commit-early-return +
// build-response-BEFORE-Commit ordering — the update responder DOES carry a
// Rollback (it acquires a claim via BeginClaimUpdate, like the minimized pas-claim-update leg).
//
// The REQUEST bundle is preserved unchanged: SHN enforces authority/FR-32 here, and judges the
// carried update at the payer's own conformance level before the payer's system sees it
// (carriedRequestAccepted), as handlePASNativeInbound does the submission:
// nothing at none and observe, a refusal at structural and strict only for what that level refuses.
//
// Response member-fence (R-7) is NAMESPACE-AWARE, mirror of the conformant submit leg: it runs BY
// DEFAULT and stands DOWN only when the result is declared foreign by its per-result flag (a real RI
// responds in its OWN patient namespace, so a response-subject == bound-member check is a category
// error for a verbatim relay). As on submit, ownership admits only a relayed answer, so the response
// is never egress-$validated (R-8).
// (The minimized pas-claim-update leg's (C) fence stays LIVE on its own leg until that leg is deleted.)
func (g *Gateway) handlePASUpdateNativeInbound(w http.ResponseWriter, r *http.Request, env shnsdk.Envelope, tok shnsdk.Token, bundleJSON []byte, answerTok string) {
	boundPatientRef, subjectPCI, status, msg := g.conformantPASUpdateBindContext(r.Context(), bundleJSON)
	if status != 0 {
		g.refuseInbound(w, r, legPASClaimUpdate, env, tok, answerTok, status, msg, nil)
		return
	}
	g.noteSubjectBinding(r.Context(), "pas-claim-update", env.Metadata.CorrelationID, tok.Subject, subjectPCI)
	// The carried update, judged at the payer's own level.
	if !g.carriedRequestAccepted(w, r, legPASClaimUpdate, env, tok, answerTok, bundleJSON) {
		return
	}
	g.notePASRequester(r.Context(), bundleJSON, env.Metadata.CorrelationID, "pas-claim-update")
	capture := &nativeCertificationCapture{}
	defer func() {
		if capture.attempted {
			g.conformance().certify("pas-claim-update", "payer-native", env.Metadata.CorrelationID, shnsdk.LineOf(answerTok), capture.request, capture.response)
		}
	}()
	observationContext := context.WithValue(r.Context(), nativeCertificationKey{}, capture)
	// The verified requester this exchange came from, and the notes the leg raises
	// for the operator, travel beside it (workstream_pa_pasleg.go): the pend ledger namespaces
	// every lookup key by the requester that submitted the claim, and that is the
	// engine's fact, never the content seam's.
	observationContext, pasLeg := withPASLeg(observationContext, env.Metadata.Sender)
	result, err := g.cfg.Responder.Handle(observationContext, "pas-claim-update", env.Metadata.CorrelationID, subjectPCI, bundleJSON)
	// Arm defer-rollback-unless-committed on the returned result BEFORE checking err: the update
	// responder acquires a claim in BeginClaimUpdate and returns LegResult{Rollback: release} even
	// alongside a build error, so the claim is still released by this defer. Mirrors handlePASInbound
	// (workstream_pa_dtr_inbound.go) and handlePASNativeInbound.
	committed := false
	defer func() {
		if !committed && result.Rollback != nil {
			// Releasing the claim is the pend ledger's write.
			stopLedger := exchangeOf(r.Context()).stage(addLedger)
			result.Rollback()
			stopLedger()
		}
	}()
	if err != nil {
		g.responderFailed(w, r, legPASClaimUpdate, env, tok, answerTok, err)
		return
	}
	if result.Status != 0 {
		// This gateway's own refusal (no body of the payer's) made after the
		// payer's system answered says so; the payer's own answer is relayed as
		// it is.
		if result.Response.Ownership() == 0 && pasLeg.afterPayerAnswered() {
			result.Message = withPayerAnsweredNote(result.Message)
		}
		g.respondLegError(w, r, "payer-coverage", "pas-update-response", "pas-claim-update",
			env.Metadata.CorrelationID, result, tok.Subject, env.Metadata.Sender, "", answerTok)
		return
	}
	responseFHIR, err := g.admit(result.Response, answerKey("pas-claim-update", relay.OutcomeAnswered))
	if err != nil {
		g.refuseAfterPayerAnswered(w, r, pasLeg, legPASClaimUpdate, env, tok, answerTok, http.StatusInternalServerError, errOwnershipFault, nil)
		return
	}
	// The direction flips here: everything validated below is THIS participant's own
	// answer (the payer's ClaimResponse), not the peer's request handleInbound
	// tagged the context with.
	fc := findingContextFrom(r.Context())
	fc.Whose = "own"
	r = r.WithContext(withFindingContext(r.Context(), fc))
	// Native operation success is always a complete Bundle, regardless of the
	// responder implementation. Resource-level builders and polling stay separate.
	// A relayed answer is the participant's own content: below strict an answer
	// this gateway cannot read, or whose subjects do not bind, is relayed as the
	// payer sent it and nothing is written from it (payerAnswerRead).
	read := g.newPayerAnswerRead(r.Context(), result, responseFHIR, pasLeg.unreadRule())
	if _, bad := validateNativePASResponseAt(responseFHIR, g.pasAnswerRead(answerTok, responseFHIR).Line); bad.Status != 0 && read.refusesUnreadable(RuleAnswerShape) {
		g.refuseAfterPayerAnswered(w, r, pasLeg, legPASClaimUpdate, env, tok, answerTok, bad.Status, bad.Message, nil)
		return
	}
	// (C) outbound fence — two-predicate, namespace-aware: member-fence
	// the ClaimResponse iff !ResponseSubjectForeign (R-7), mirror of the conformant submit handler.
	// The flag keeps the leg symmetric with submit so the native relay (both flags set) stands the
	// member-fence down. Re-adds the (C) fence before the minimized pas-claim-update leg is deleted (OWD-G6).
	if status, msg := g.fenceResponseSubjectWith(r.Context(), "pas-claim-update", boundPatientRef, env.Metadata.CorrelationID, result, read.refuses); status != 0 {
		g.refuseAfterPayerAnswered(w, r, pasLeg, legPASClaimUpdate, env, tok, answerTok, status, msg, nil)
		return
	}
	// Build the response leg BEFORE committing payer state so a response-leg
	// failure cannot orphan the claim acquired in BeginClaimUpdate (the deferred Rollback releases it).
	// Stamp honesty, mirror of the submit leg above: a VERBATIM FOREIGN RELAY is left UNSTAMPED (the stamp
	// describes bytes THIS build produced); an SHN-produced answer is stamped at its BUILT line.
	stampTok := stampForBuiltAnswer(result, answerTok)
	respBytes, status, msg := g.buildResponseLeg(r, "payer-coverage", "pas-update-response", "pas-claim-update", env.Metadata.CorrelationID,
		result.Response, answerKey("pas-claim-update", relay.OutcomeAnswered), g.successFrame(r.Context(), env.Metadata.Sender, result.stated(), successMediaType(result.Response), stampTok, result.Response.Edits()),
		tok.Subject, env.Metadata.Sender, "")
	if status != 0 {
		writeResponseLegFailure(w, status, msg)
		return
	}
	// An answer relayed unread writes nothing: the Commit is not run, and the
	// deferred Rollback releases whatever the responder acquired, exactly as
	// on any other exit that does not commit.
	writeFailed := false
	if read.read() && result.Commit != nil {
		stopLedger := exchangeOf(r.Context()).stage(addLedger)
		err := result.Commit()
		stopLedger()
		if err != nil {
			// The ledger records and never gates: the payer's answer still
			// reaches the requester, the operator is told what was not
			// recorded, and the deferred Rollback releases the claim.
			writeFailed = true
			g.payerLocalWriteFailed("pas-claim-update", env.Metadata.CorrelationID, err)
		}
	}
	committed = read.read() && !writeFailed
	if !read.read() {
		g.payerLocalWriteSkipped("pas-claim-update", env.Metadata.CorrelationID, read.unread)
	}
	for _, kind := range pasLeg.notes {
		g.observe(ObserverEvent{Kind: kind, Direction: "ingress", LegType: "pas-claim-update",
			CorrelationID: env.Metadata.CorrelationID, Counterpart: env.Metadata.Sender})
	}
	for _, n := range pasLeg.detailed {
		log.Printf("gateway: %s: leg pas-claim-update correlation %s: %s", n.kind, env.Metadata.CorrelationID, n.detail)
		g.observe(ObserverEvent{Kind: n.kind, Direction: "ingress", LegType: "pas-claim-update",
			CorrelationID: env.Metadata.CorrelationID, Counterpart: env.Metadata.Sender, Detail: n.detail})
	}
	writeLeg(w, respBytes)
}

// conformantPASBind is the payer-side subject bind: the conformant request must subject-bind
// (readConformantPASSubjects), and its member is bound by this payer's own system
// (bindInboundSubject). Returns the bound member ref ("Patient/<member>") as the first value on
// accept (the (C) fence's boundPatientRef — a namespace-aware response member-fence applies on
// this leg, fenceResponseSubject("pas-claim", …)) and the payer's binding of the member, which
// keys the pend ledger; "" on every reject. Status 0
// = accept.
//
// A bundle with no Coverage is the request's own shape (RuleRequestShape): the request is
// already routed here.
//
// The subject (Claim.patient, bound by this payer's own system, the unknown-member setting
// applying inside resolveSubjectPCI) and a bundle that cannot be read refuse at every
// level; the bundle's own shape and consistency (readConformantPASSubjects) are not checked at
// none, recorded at observe and refused at strict. Below strict the bundle is bound to Claim.patient and forwarded as sent.
func (g *Gateway) conformantPASBindContext(ctx context.Context, bundleJSON []byte) (memberRef, subjectPCI string, status int, msg string) {
	memberRef, subjectPCI, held, status, msg := g.conformantPASBind(ctx, bundleJSON)
	if status == 0 && held != nil {
		status, msg := answerPASHeld(ctx, held)
		return "", "", status, msg
	}
	return memberRef, subjectPCI, status, msg
}

// conformantPASBind is conformantPASBindContext with the bundle's opt-in
// refusal held, for a leg with network rules of its own to judge first (the
// update's, conformantPASUpdateBindContext).
func (g *Gateway) conformantPASBind(ctx context.Context, bundleJSON []byte) (memberRef, subjectPCI string, held *heldRefusal, status int, msg string) {
	// The request is already routed here, so no Coverage is its own shape.
	s, status, msg := readConformantPASSubjects(bundleJSON, false, func(rule string) bool {
		return g.guard(ctx, KindContent, rule, bundleJSON)
	})
	if status != 0 {
		exchangeOf(ctx).refusing(s.refusal)
		return "", "", nil, status, msg
	}
	// A refusal held leaves no rule behind for a later refusal that names
	// none of its own; it is named again when it is answered
	// (answerPASHeld).
	if s.held != nil {
		exchangeOf(ctx).refusing("")
	}
	if s.noMember != nil {
		status, msg := pasBindingFailure(ctx, s.noMember)
		return "", "", nil, status, msg
	}
	subjectPCI, _, status, msg, _, optIn := g.bindSubjectOptIn(ctx, s.member, bundleJSON, pasSubjectResource(bundleJSON), http.StatusBadRequest, true)
	if optIn {
		// A member not held where known members are required: the
		// participant's own check, held as the bundle's are (the first held,
		// as they were read, answers), behind the leg's network rules.
		exchangeOf(ctx).refusing("")
		if s.held == nil {
			s.held = &heldRefusal{status, msg}
		}
		return "Patient/" + s.member, "", s.held, 0, ""
	}
	if status != 0 {
		return "", "", nil, status, msg
	}
	// The subject's binding, the network rule this leg has, has judged the
	// request; an opt-in refusal the bundle met is the caller's to answer.
	return "Patient/" + s.member, subjectPCI, s.held, 0, ""
}

// conformantUpdateFacts is the CONFORMANT analog of shnsdk.ClaimBundle's FR-32 exposure
// (sdk/pasresponder.go) — the cross-resource facts readConformantPASSubjects does NOT surface
// (it returns only {member, qrJSON, srJSON, hasDR}). These are exactly the fields the inbound
// update gate enforces against (the FR-32 arms mirror workstream_pa_dtr_inbound.go:393-424).
type conformantUpdateFacts struct {
	// refusal names the network primitive a refusal the read made at every
	// level (status != 0) is recorded on.
	refusal string
	// reason is the registered reason of a refusal on a network rule
	// (refusal), as the provider's ingress records it.
	reason refusalReason
	// unreadBeforeOperative is an entry that cannot be read before the
	// operative update Claim (the first Claim carrying related[]) is read, or
	// in a bundle that has none; claimMayBeUnread is such an entry, after the
	// first Claim, that could itself be a Claim (couldBeClaim), so whether
	// the bundle is an amendment, and which prior authorization it binds,
	// cannot be read.
	unreadBeforeOperative, claimMayBeUnread bool
	// held is an opt-in refusal the bundle met (a value of the wrong type, an
	// entry after the operative Claim that cannot be read), answered by the
	// caller once its network rules have judged the request.
	held                    *heldRefusal
	provenanceJSON          []byte   // the Provenance resource bytes, or nil (FR-32: REQUIRED on the update leg)
	provenanceAgents        []string // Provenance.agent[].who reference or qualified business identifier
	provenanceTargets       []string // Provenance.target[].reference
	provenancePolicies      []string // Provenance.policy[] (UC-05 consent cite — surfaced, not yet enforced)
	hasDR                   bool     // a DiagnosticReport entry is present (DR-variant supplemental data)
	diagnosticReportID      string   // DiagnosticReport.id
	diagnosticReportVersion string   // DiagnosticReport.meta.versionId, or "" (metaVersionIDOf)
	diagnosticReportFullURL string   // the DiagnosticReport entry's fullUrl
	qrID                    string   // QuestionnaireResponse.id (the QR-variant supplemental data)
	qrVersion               string   // QuestionnaireResponse.meta.versionId, or "" (metaVersionIDOf)
	qrFullURL               string   // the QuestionnaireResponse entry's fullUrl
	// supplementalMayBeUnread is an entry the read could not read that
	// could be the supplemental data (a QuestionnaireResponse or a
	// DiagnosticReport, couldBe), its fullUrl included: a possible twin of
	// the one read, so the Provenance's target cannot be matched.
	supplementalMayBeUnread bool
	relatedClaim            string   // Claim.related[0].claim.identifier.value (the amendment's distinguishing field, FR-21)
	claimCorrelation        string   // Claim.identifier[].value where system=="urn:shn:correlation", or "" (Finding A: partner-supplied leg corr)
	claimIdentifiers        []string // every Claim.identifier[].value of that same Claim
}

// parseConformantPASUpdateFacts is readConformantPASUpdateFacts refusing every
// defect it finds. No request path calls it: the provider ingress, the payer's
// update bind and its responder all read by their level through
// readConformantPASUpdateFacts. It stays as the name the SDK's twin parser and
// the scenario driver cite, and as the whole-strictness read the tests pin.
func parseConformantPASUpdateFacts(bundleJSON []byte) (conformantUpdateFacts, int, string) {
	f, status, msg := readConformantPASUpdateFacts(bundleJSON, func(string) bool { return true })
	switch {
	case status != 0:
		return f, status, msg
	case f.unreadBeforeOperative:
		return conformantUpdateFacts{}, http.StatusBadRequest, "parse update bundle entry failed"
	case f.held != nil:
		return conformantUpdateFacts{}, f.held.status, f.held.msg
	}
	return f, 0, ""
}

// readConformantPASUpdateFacts does ONE pass over a conformant amended-re-POST Bundle, extracting the
// FR-32 cross-resource facts readConformantPASSubjects does NOT surface, for the CONFORMANT shape: it
// tolerates the full conformant entry set (Patient/Coverage/Org/Practitioner are present and ignored,
// like readConformantPASSubjects) and reads Claim.related[prior], the supplemental DiagnosticReport id,
// the amended QR id, and the Provenance agents/targets/policies. Returns (facts, 0, "") on a parseable
// Bundle; (_, 400, msg) on malformed. Engine-local (no SDK symbol).
//
// WHICH Claim entry the facts come from: a bundle can carry MORE THAN ONE Claim. From PAS 2.1 the sdk
// appends the ORIGINAL SUBMIT's Claim as a resolvable bundle ENTRY after the operative update Claim
// (the submitted Claim as sent — so the update Claim's related[].claim.reference resolves, as the IG
// requires), and at 2.0 a requester's own update, one translated down, or one from an earlier sdk may
// still carry it; that prior entry's first identifier is urn:shn:correlation|<original submit corr>.
// So relatedClaim and claimCorrelation
// are read from THE OPERATIVE UPDATE CLAIM — the (first) Claim entry carrying related[] — and, when
// no Claim carries related[] (a plain initial submit), from the FIRST Claim entry. A later Claim
// entry never overwrites either: letting the prior-Claim entry win threaded the SUBMIT's
// correlation onto the AMEND's envelope in handlePASIngress, which the Hub's replay guard rejected
// as a duplicate — the partner saw 502 {"error":"hub routing failed"} on every amendment.
func readConformantPASUpdateFacts(bundleJSON []byte, refuses func(rule string) bool) (conformantUpdateFacts, int, string) {
	network := func(rule string, reason refusalReason) (conformantUpdateFacts, int, string) {
		return conformantUpdateFacts{refusal: rule, reason: reason}, http.StatusBadRequest, string(reason)
	}
	var probe struct {
		ResourceType string          `json:"resourceType"`
		Entry        json.RawMessage `json:"entry"`
	}
	if err := decodeMessage(bundleJSON, &probe); err != nil {
		if errors.Is(err, relay.ErrDuplicateKey) {
			return network(RefusalIntegrity, reasonPASUpdateBundleUnreadable)
		}
		return network(RefusalAuthority, reasonPASUpdateBundleUnreadable)
	}
	if probe.ResourceType != "Bundle" {
		return network(RefusalAuthority, reasonPASUpdateNotABundle)
	}
	var entries []json.RawMessage
	if len(probe.Entry) > 0 && string(probe.Entry) != "null" && json.Unmarshal(probe.Entry, &entries) != nil {
		return network(RefusalAuthority, reasonPASUpdateBundleUnreadable)
	}
	var f conformantUpdateFacts
	// A value of the wrong type is the bundle's own shape: shape says whether
	// it refuses, and the first that does is held. asked records that it was
	// consulted, so a read that fails for another reason is told apart.
	asked := false
	shape := func() bool {
		asked = true
		return refuses(RuleRequestShape)
	}
	hold := func(status int, msg string) {
		if f.held == nil {
			f.held = &heldRefusal{status, msg}
		}
	}
	unreadAfterOperative := false
	// Claim-entry selection state (see the doc comment): the first Claim entry's own correlation,
	// and the operative update Claim's — the first Claim entry carrying related[]. Resolved after
	// the pass so a LATER Claim entry (the sdk's prior-Claim entry) can never overwrite either.
	var (
		firstClaimCorr     string
		sawClaim           bool
		operativeClaimCorr string
		firstClaimIDs      []string
		operativeClaimIDs  []string
		sawOperativeClaim  bool
	)
	// An entry that cannot be read is passed over: before the operative
	// update Claim is read it is noted (unreadBeforeOperative), and the caller
	// judges it on authority; after it, it is the bundle's own shape.
	unreadEntry := func(raw json.RawMessage) {
		// An unread entry that could be the supplemental data is a possible
		// twin of it: the Provenance's target cannot be matched against it.
		f.supplementalMayBeUnread = f.supplementalMayBeUnread || couldBe(raw, "QuestionnaireResponse") || couldBe(raw, "DiagnosticReport")
		if !sawOperativeClaim {
			f.unreadBeforeOperative = true
			// An entry that could be a Claim may be the operative one. Before
			// the first Claim, an entry this read cannot read is one the
			// subject read cannot read either (this read reads every entry it
			// reads, but a QuestionnaireResponse's or DiagnosticReport's whose
			// fullUrl is not text, which cannot be a Claim), and the subject
			// read refuses it on authority itself.
			f.claimMayBeUnread = f.claimMayBeUnread || (sawClaim && couldBeClaim(raw))
			return
		}
		unreadAfterOperative = true
	}
	for _, raw := range entries {
		// The entry as the subject read reads it (readPASEntry): one it
		// cannot read is unread here too, and one it reads, this read reads
		// too. Its fullUrl is read by its exact name, as the subject read
		// leaves it unread. A fullUrl that is not text decides nothing about
		// the leg, so it is read as absent, except where the update's own
		// checks match references against it (the QuestionnaireResponse and
		// the DiagnosticReport): there it is unknown, and the entry unread.
		e, rt, ok := readPASEntry(raw)
		var members map[string]json.RawMessage
		if !ok || decodeMessage(raw, &members) != nil {
			unreadEntry(raw)
			continue
		}
		if !textOrAbsent(members["fullUrl"]) && (rt.ResourceType == "QuestionnaireResponse" || rt.ResourceType == "DiagnosticReport") {
			unreadEntry(raw)
			continue
		}
		fullURL := jsonText(members["fullUrl"])
		asked = false
		switch rt.ResourceType {
		case "Claim":
			var c struct {
				Identifier []struct {
					System string `json:"system"`
					Value  string `json:"value"`
				} `json:"identifier"`
				Related []struct {
					Claim struct {
						Identifier struct {
							Value string `json:"value"`
						} `json:"identifier"`
					} `json:"claim"`
				} `json:"related"`
			}
			var core struct {
				Related []struct {
					Claim struct {
						Identifier struct {
							Value string `json:"value"`
						} `json:"identifier"`
					} `json:"claim"`
				} `json:"related"`
			}
			if err := decodeContent(e.Resource, &c, &core, shape); err != nil {
				if !asked {
					// After the operative update Claim, a Claim that cannot be
					// read is the bundle's own shape, as any entry there is.
					if sawOperativeClaim {
						unreadEntry(raw)
						continue
					}
					// Before it, the Claim's related[], the prior
					// authorization an amendment binds, cannot be read:
					// authority.
					return network(RefusalAuthority, reasonPASUpdateClaimUnreadable)
				}
				hold(http.StatusBadRequest, "parse update Claim entry failed")
			}
			// Finding A: surface the Claim's own urn:shn:correlation so handlePASIngress can key
			// the pend on the partner-supplied identifier, enabling the submit→amend corr handoff.
			corr := ""
			var ids []string
			for _, id := range c.Identifier {
				if id.System == "urn:shn:correlation" && id.Value != "" && corr == "" {
					corr = id.Value
				}
				if id.Value != "" {
					ids = append(ids, id.Value)
				}
			}
			if !sawClaim {
				sawClaim, firstClaimCorr, firstClaimIDs = true, corr, ids
			}
			// The operative update Claim is the one carrying related[prior]; the sdk's prior-Claim
			// entry carries none, so it can never claim this slot.
			if len(c.Related) > 0 && !sawOperativeClaim {
				sawOperativeClaim, operativeClaimCorr, operativeClaimIDs = true, corr, ids
				f.relatedClaim = c.Related[0].Claim.Identifier.Value
			}
		case "QuestionnaireResponse":
			var qr struct {
				Id string `json:"id"`
			}
			if err := decodeContent(e.Resource, &qr, &struct{}{}, shape); err != nil {
				if !asked {
					unreadEntry(raw)
				} else {
					hold(http.StatusBadRequest, "parse update QR entry failed")
				}
			}
			f.qrID = qr.Id
			f.qrVersion = metaVersionIDOf(e.Resource)
			f.qrFullURL = fullURL
		case "DiagnosticReport":
			var dr struct {
				Id string `json:"id"`
			}
			if err := decodeContent(e.Resource, &dr, &struct{}{}, shape); err != nil {
				if !asked {
					unreadEntry(raw)
				} else {
					hold(http.StatusBadRequest, "parse update DiagnosticReport entry failed")
				}
			}
			f.hasDR = true
			f.diagnosticReportID = dr.Id
			f.diagnosticReportVersion = metaVersionIDOf(e.Resource)
			f.diagnosticReportFullURL = fullURL
		case "Provenance":
			f.provenanceJSON = e.Resource
			var prov struct {
				Target []struct {
					Reference string `json:"reference"`
				} `json:"target"`
				Agent []struct {
					Who struct {
						Reference  string `json:"reference"`
						Identifier struct {
							System string `json:"system"`
							Value  string `json:"value"`
						} `json:"identifier"`
					} `json:"who"`
				} `json:"agent"`
				Policy []string `json:"policy"`
			}
			if err := decodeContent(e.Resource, &prov, &struct{}{}, shape); err != nil {
				if !asked {
					unreadEntry(raw)
				} else {
					hold(http.StatusBadRequest, "parse update Provenance entry failed")
				}
			}
			for _, tgt := range prov.Target {
				if tgt.Reference != "" {
					f.provenanceTargets = append(f.provenanceTargets, tgt.Reference)
				}
			}
			for _, a := range prov.Agent {
				if a.Who.Reference != "" {
					f.provenanceAgents = append(f.provenanceAgents, a.Who.Reference)
				} else if id := a.Who.Identifier; strings.TrimSpace(id.Value) != "" && (id.System == "http://hl7.org/fhir/sid/us-npi" || id.System == "http://smarthealth.network/ids/holder") {
					f.provenanceAgents = append(f.provenanceAgents, id.System+"|"+id.Value)
				}
			}
			for _, p := range prov.Policy {
				if p != "" {
					f.provenancePolicies = append(f.provenancePolicies, p)
				}
			}
		default:
			// Patient / Coverage / ServiceRequest / Organization / Practitioner / PractitionerRole —
			// tolerated (readConformantPASSubjects already binds their subjects).
		}
	}
	if sawOperativeClaim {
		f.claimCorrelation, f.claimIdentifiers = operativeClaimCorr, operativeClaimIDs
	} else {
		f.claimCorrelation, f.claimIdentifiers = firstClaimCorr, firstClaimIDs
	}
	// What is left unread after the operative Claim is the bundle's own
	// shape: carried below structural.
	if unreadAfterOperative && f.held == nil && refuses(RuleRequestShape) {
		hold(http.StatusBadRequest, "parse update bundle entry failed")
	}
	return f, 0, ""
}

// answerPASHeld answers a PAS request's held opt-in refusal, once the network
// rules have judged the request, recorded by the rule of the check that held
// it (conformance).
func answerPASHeld(ctx context.Context, h *heldRefusal) (int, string) {
	exchangeOf(ctx).refusing(RefusalConformance)
	return h.status, h.msg
}

// errPASPatientReferenceAmbiguous is a URN Claim.patient a possible twin may
// answer: an entry whose fullUrl is neither a string nor null may carry that
// fullUrl too, so it names no single Patient (claimPatientTarget).
var errPASPatientReferenceAmbiguous = errors.New(errPASPatientReferenceAmbiguousText)

const errPASPatientReferenceAmbiguousText = "cannot identify the patient: Claim.patient names a fullUrl that an entry whose fullUrl cannot be read may carry too"

// pasBindingFailure answers a PAS submission's or update's failed bind
// (subjectBindingFailure), a Claim.patient a possible twin may answer
// included: the patient cannot be identified, refused on authority at every
// level. The inquiry never meets that error: its read of the Bundle reads
// every entry's fullUrl as text and refuses the request when one is not, so
// no possible twin reaches its bind.
func pasBindingFailure(ctx context.Context, err error) (int, string) {
	if errors.Is(err, errPASPatientReferenceAmbiguous) {
		exchangeOf(ctx).refusingFor(RefusalAuthority, reasonPASPatientReferenceAmbiguous)
		return http.StatusBadRequest, errPASPatientReferenceAmbiguousText
	}
	return subjectBindingFailure(ctx, err)
}

// pasEntryHead is what the subject read reads of a PAS entry's resource. The
// patient-bearing members are read by their exact names: a member that
// matches one only when case is ignored is refused, because the recipient
// would not read it.
type pasEntryHead struct {
	ResourceType string          `json:"resourceType"`
	Patient      json.RawMessage `json:"patient"`
	Subject      json.RawMessage `json:"subject"`
	Beneficiary  json.RawMessage `json:"beneficiary"`
}

// pasEntry is a PAS Bundle entry as the subject read reads it.
type pasEntry struct {
	Resource json.RawMessage `json:"resource"`
}

// readPASEntry reads one PAS Bundle entry as the subject read does; ok is
// false for one it cannot read. Every PAS reader passes over at least the
// entries this cannot read, so an entry is unread to all of them alike.
func readPASEntry(raw json.RawMessage) (e pasEntry, head pasEntryHead, ok bool) {
	if decodeMessage(raw, &e) != nil || decodeMessage(e.Resource, &head) != nil {
		return pasEntry{}, pasEntryHead{}, false
	}
	return e, head, true
}

// pasEntryUnread reports whether the subject read cannot read the entry raw
// (readPASEntry): unread to every PAS reader, routing included.
func pasEntryUnread(raw json.RawMessage) bool {
	_, _, ok := readPASEntry(raw)
	return !ok
}

// couldBeClaim reports whether an entry that cannot be read could itself be
// a Claim (couldBe): it could be the amendment's operative Claim.
func couldBeClaim(raw json.RawMessage) bool { return couldBe(raw, "Claim") }

// couldBeCoverage reports whether an entry that cannot be read could itself
// be a Coverage (couldBe): it could be the Coverage the request is routed by.
func couldBeCoverage(raw json.RawMessage) bool { return couldBe(raw, "Coverage") }

// couldBe reports whether an entry that cannot be read could be a resource
// of type typ: one whose resource is an object whose resourceType is typ,
// missing (or null), or not a string. An entry that is not an object (or is
// null), one whose resource is not an object (or that carries none), and
// one whose resourceType reads as another type cannot be.
func couldBe(raw json.RawMessage, typ string) bool {
	var e map[string]json.RawMessage
	if json.Unmarshal(raw, &e) != nil || e == nil {
		return false
	}
	var res map[string]json.RawMessage
	if json.Unmarshal(e["resource"], &res) != nil || res == nil {
		return false
	}
	t, ok := res["resourceType"]
	if !ok || string(t) == "null" {
		return true
	}
	var got string
	if json.Unmarshal(t, &got) != nil {
		return true
	}
	return got == typ
}

// conformantPASUpdateBind is the payer-side authority + FR-32 check for the CONFORMANT update leg
// (pas-claim-update). The request must subject-bind (conformantPASBind — three-way patient
// bind, bound by this payer's own system), AND carry a Provenance with an agent that TARGETS the supplemental
// resource — the DiagnosticReport when present, else the amended QuestionnaireResponse. This mirrors
// the minimized leg's FR-32 enforcement (workstream_pa_dtr_inbound.go:393-424) for the conformant shape: a Provenance
// for an unrelated/wrong-id resource, or with no agent, does not attribute the evidence and is
// rejected. Returns the bound member ref ("Patient/<member>", from conformantPASBind) as the first
// value on accept (the (C) fence's boundPatientRef — a namespace-aware response
// member-fence applies on this leg too) and the payer's binding of the member, which keys the
// claim and ledger lookups; "" on every reject. Status 0 = accept.
//
// The FR-32 attribution is the update's own content (RuleUpdateProvenance): not checked at none,
// recorded at observe and forwarded as sent, refused at strict with the status and body strict has
// always given. A value of the wrong type in the update's entries is its own shape
// (RuleRequestShape, readConformantPASUpdateFacts), handled the same way. An update whose related[]
// or entry types cannot be read refuses at every level, as a bundle that cannot be read does.
func (g *Gateway) conformantPASUpdateBindContext(ctx context.Context, bundleJSON []byte) (memberRef, subjectPCI string, status int, msg string) {
	memberRef, subjectPCI, held, status, msg := g.conformantPASBind(ctx, bundleJSON)
	if status != 0 {
		return "", "", status, msg
	}
	f, status, msg := readConformantPASUpdateFacts(bundleJSON, func(rule string) bool {
		return g.guard(ctx, KindContent, rule, bundleJSON)
	})
	if status != 0 {
		exchangeOf(ctx).refusing(f.refusal)
		return "", "", status, msg
	}
	// An entry that cannot be read before the operative update Claim is read
	// leaves the prior authorization the amendment binds unread: authority,
	// at every level.
	if f.unreadBeforeOperative {
		exchangeOf(ctx).refusing(RefusalAuthority)
		return "", "", http.StatusBadRequest, "parse update bundle entry failed"
	}
	// The network rules have judged the update: its opt-in refusals now, the
	// bundle's own first, as they were read.
	if held == nil {
		held = f.held
	}
	if held != nil {
		status, msg := answerPASHeld(ctx, held)
		return "", "", status, msg
	}
	if why := updateProvenanceDefect(f); why != "" && g.guard(ctx, KindContent, RuleUpdateProvenance, bundleJSON) {
		return "", "", http.StatusForbidden, why
	}
	return memberRef, subjectPCI, 0, ""
}

// updateProvenanceDefect is the FR-32 gate over an update's facts: "" when a Provenance with an
// agent targets the supplemental resource — the DiagnosticReport when present, else the amended
// QuestionnaireResponse — else the refusal naming what is missing. This mirrors the minimized leg's
// FR-32 enforcement (workstream_pa_dtr_inbound.go:393-424) for the conformant shape: a Provenance for an
// unrelated/wrong-id resource, or with no agent, does not attribute the evidence.
func updateProvenanceDefect(f conformantUpdateFacts) string {
	if f.provenanceJSON == nil {
		return "ClaimUpdate missing Provenance"
	}
	if len(f.provenanceAgents) == 0 {
		return "ClaimUpdate Provenance missing agent"
	}
	// The supplemental data, or a twin of it, may be in an entry the read
	// could not read (its fullUrl one that is not text, among others): its
	// target is unknown, never absent, so nothing is concluded of it. The
	// unread entry is the bundle's own shape, judged as such.
	if f.supplementalMayBeUnread {
		return ""
	}
	wantType, wantID, wantVersion, wantURL := "QuestionnaireResponse", f.qrID, f.qrVersion, f.qrFullURL
	if f.hasDR {
		if f.diagnosticReportID == "" {
			return "supplemental DiagnosticReport missing id"
		}
		wantType, wantID, wantVersion, wantURL = "DiagnosticReport", f.diagnosticReportID, f.diagnosticReportVersion, f.diagnosticReportFullURL
	} else if f.qrID == "" {
		return "supplemental QuestionnaireResponse missing id"
	}
	for _, ref := range f.provenanceTargets {
		// The SDK Responder's rule (shnsdk.ProvenanceTargetNames): exactly the relative
		// "<type>/<id>" or exactly the supplemental entry's own fullUrl, version specific
		// only at the resource's own meta.versionId. A version the resource does not carry,
		// or a reference under another base, names no entry of the Bundle (FHIR R4 Bundle
		// resolution), whatever its path ends in.
		if shnsdk.ProvenanceTargetNames(ref, wantURL, wantType, wantID, wantVersion) {
			return ""
		}
	}
	return "ClaimUpdate Provenance does not target the supplemental data"
}

// stampForBuiltAnswer resolves the contractVersion frame stamp for an answer
// (the stamp-honesty rule). A verbatim foreign relay is UNSTAMPED: the stamp
// is content-descriptive, and this build neither produced the partner's bytes nor
// can vouch for the line they were built at — absence is tolerated by design, a
// wrong claim is not. Anything SHN produced is stamped at answerTok, the line the
// responder built it at.
//
// The rule is NOT PAS-specific — it holds for every leg that can relay foreign
// bytes. The two PAS legs call it directly because they build their response frame
// inline (they must seal BEFORE Commit); every other leg gets the same decision
// through respondLeg, which the DTR native-forward leg exercises (workstream_pa_forward.go's
// dtr-questionnaire-fetch case relays its Response).
func stampForBuiltAnswer(result LegResult, answerTok string) string {
	if result.ResponseRelayed() {
		return ""
	}
	return answerTok
}

// payerAnswerRead tracks whether a payer gateway read its participant's answer
// for its own records on a PAS or inquiry leg. An answer this gateway built is
// its own (local consumption): every defect refuses, at every level, as ever.
// A relayed answer is the participant's content: a defect is not checked at
// none, recorded at observe and refused at strict; a defect that does not
// refuse marks the answer unread, the answer is relayed exactly as the payer
// sent it, its remaining content checks are skipped (an answer that was not
// read has nothing further to judge) and nothing is written from it — no pend or
// decision (payerLocalWriteSkipped). The writes an answer that is read
// makes keep their order.
type payerAnswerRead struct {
	g       *Gateway
	ctx     context.Context
	relayed bool
	answer  []byte
	// unread is the rule the answer broke below strict: the responder's
	// (pasLeg.unread), or the first check here that did not refuse. "" when
	// the answer was read.
	unread string
}

func (g *Gateway) newPayerAnswerRead(ctx context.Context, result LegResult, answer []byte, unread string) *payerAnswerRead {
	return &payerAnswerRead{g: g, ctx: ctx, relayed: result.ResponseRelayed(), answer: answer, unread: unread}
}

// read reports whether the answer was read, so the local record may be
// written from it.
func (a *payerAnswerRead) read() bool { return a.unread == "" }

// refuses is the refuses callback for the answer's content checks.
func (a *payerAnswerRead) refuses(rule string) bool {
	switch {
	case !a.relayed:
		return true
	case a.unread != "":
		return false
	case a.g.guard(a.ctx, KindContent, rule, a.answer):
		return true
	}
	a.unread = rule
	return false
}

// refusesUnreadable is refuses for an answer this gateway cannot read: a
// repeated member name is read one way only and refuses at every level.
func (a *payerAnswerRead) refusesUnreadable(rule string) bool {
	if repeatsAMember(a.ctx, a.answer) {
		return true
	}
	return a.refuses(rule)
}

// notePayerAnswered is added to every refusal of this gateway's own on a PAS
// submit or update once the payer's system has answered it — a failure of its
// own, or its refusal of the payer's answer: the payer may have acted on the
// request, so the requester checks its outcome before resending rather than
// submitting it twice.
const notePayerAnswered = "the payer's system received and answered this request: check its outcome before resending"

func withPayerAnsweredNote(msg string) string { return msg + "; " + notePayerAnswered }

// refuseAfterPayerAnswered is refuseInbound for a PAS submit or update once the
// responder has returned. The note is added only when the payer's own system did
// answer (an injected responder may never have contacted one).
func (g *Gateway) refuseAfterPayerAnswered(w http.ResponseWriter, r *http.Request, pasLeg *pasLeg, leg inboundLeg, env shnsdk.Envelope, tok shnsdk.Token, answerTok string, status int, msg string, detail map[string]any) {
	if pasLeg.afterPayerAnswered() {
		msg = withPayerAnsweredNote(msg)
	}
	g.refuseInbound(w, r, leg, env, tok, answerTok, status, msg, detail)
}

// metaVersionIDOf is a resource's meta.versionId when it is a string, else "",
// read by exact member name as FHIR JSON names them. It is read apart from the
// resource's typed decode, so a versionId of another type is no version, never
// a refusal of the record.
func metaVersionIDOf(raw []byte) string {
	var r, meta map[string]json.RawMessage
	var v string
	if json.Unmarshal(raw, &r) != nil || json.Unmarshal(r["meta"], &meta) != nil || json.Unmarshal(meta["versionId"], &v) != nil {
		return ""
	}
	return v
}

// claimPatientTarget is the Patient a PAS request's Claim.patient names when
// readPatientReference does not read it: a "#<id>" names the one resource
// the Claim contains with that id, and a URN ("urn:uuid:…", "urn:oid:…")
// names the one entry of the Bundle whose fullUrl it is. doc is the Bundle
// and claim the Claim, each read as a JSON object. contained reports a
// contained Patient. nil is a reference that names no Patient: no such
// resource, more than one, or one of another type. Nothing else is resolved:
// a relative or http reference to another type names that type, never a
// Patient, whatever an entry under it holds. ambiguous is a URN the Bundle may
// answer twice: an entry whose fullUrl is neither a string nor null is a
// possible twin of any fullUrl, whatever its type, so the URN names no single
// resource and the patient cannot be read (unknown, not absent).
func claimPatientTarget(doc, claim map[string]any, ref string) (patient map[string]any, contained, ambiguous bool) {
	var found []map[string]any
	switch {
	case strings.HasPrefix(ref, "#"):
		// A contained resource's id is one path segment: "#Patient/1" names
		// no contained resource, whatever one carries as its id.
		id := ref[1:]
		if id == "" || strings.Contains(id, "/") {
			return nil, false, false
		}
		list, _ := claim["contained"].([]any)
		for _, c := range containedObjects(list) {
			if cid, _ := c["id"].(string); cid == id {
				found = append(found, c)
			}
		}
		contained = true
	case strings.HasPrefix(ref, "urn:"):
		entries, _ := doc["entry"].([]any)
		for _, e := range entries {
			em, _ := e.(map[string]any)
			if u, present := em["fullUrl"]; present && u != nil {
				if _, isText := u.(string); !isText {
					return nil, false, true
				}
			}
			if u, _ := em["fullUrl"].(string); u == ref {
				r, _ := em["resource"].(map[string]any)
				found = append(found, r)
			}
		}
	}
	if len(found) != 1 || found[0] == nil || found[0]["resourceType"] != "Patient" {
		return nil, false, false
	}
	return found[0], contained, false
}

// firstClaim is a PAS Bundle's operative Claim, its first Claim entry's
// resource, read as a JSON object; nil when it carries none.
func firstClaim(doc map[string]any) map[string]any {
	entries, _ := doc["entry"].([]any)
	for _, e := range entries {
		em, _ := e.(map[string]any)
		if r, _ := em["resource"].(map[string]any); r != nil && r["resourceType"] == "Claim" {
			return r
		}
	}
	return nil
}
