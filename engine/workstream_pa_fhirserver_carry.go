//go:build !shn_coreonly

package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	"github.com/SmartHealthNetwork/shn-gateway/internal/fhirid"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// Carrying the coverage read through the request's own fhirServer (E-07,
// relay.EditCDSCoverageCarry). The callback strip (E-01) removes fhirServer
// and fhirAuthorization, so a payer has no way to read the Coverage a CDS
// Hooks request left out. When the provider's gateway read that Coverage
// through fhirServer to route by (fhirserver_read.go), it carries what it
// read as prefetch.coverage, by default: a searchset the gateway writes
// around exactly the records routing used, each byte for byte as the EHR's
// server returned it, and nothing else of that server's answer (no link, no
// entry address of the server's own, no Bundle id or meta, no
// OperationOutcome). Every entry's fullUrl is a urn:uuid, except an included
// Organization that a carried Coverage names by an absolute reference on the
// request's own fhirServer base: its fullUrl is that reference, already in
// the Coverage's own bytes, so the payer resolves it.
// A request that carries a coverage key, even null, is never given another;
// with the read off, or no fhirServer named, nothing is read and nothing is
// carried.

// coverageCarry is what a CDS Hooks request whose coverage was read through
// its own fhirServer keeps until it is routed: the EHR's body and its
// structure, the edits already decided (E-01's removals, and any other), the
// read's answer and the fence it passed. The payor Organizations routing may
// read are read during routing, so the request is built only then
// (carryFHIRServerCoverage).
type coverageCarry struct {
	body relay.Body
	doc  *relay.Document
	root relay.NodeID
	// prefetch is the request's prefetch object, or the handle of the one
	// an earlier change creates; hasPrefetch is false when there is neither,
	// and the carry creates it.
	prefetch    relay.NodeID
	hasPrefetch bool
	changes     []relay.Change
	// answer is the Coverage searchset the read returned, exactly; fence is
	// the patient fence it passed.
	answer []byte
	fence  patientFence
}

// carryFHIRServerCoverage builds the request a routed CDS Hooks request
// leaves the provider as, when its coverage was read through its own
// fhirServer: the edits already decided (E-01) and prefetch.coverage
// inserted (E-07), the searchset fhirServerCoverageValue writes from the
// read and the payor Organizations routing read, if any. A request whose
// coverage came from anywhere else was built before routing and is left as
// it is. It is called only once the request is routed: a refused request
// builds nothing and sends nothing.
func (g *Gateway) carryFHIRServerCoverage(prepared *crdIngressRequest) (int, string) {
	c := prepared.carry
	if c == nil {
		return 0, ""
	}
	if prepared.fhirServer == nil {
		return http.StatusInternalServerError, "prepare cds request failed"
	}
	payors := prepared.fhirServer.payors
	// The request's other prefetch values resolve a payor reference for
	// routing too (crdIngressRecipient): read alike, never carried again.
	others := make(map[string][]byte, len(prepared.values))
	for k, v := range prepared.values {
		if k != "coverage" {
			others[k] = v
		}
	}
	value, status, msg := fhirServerCoverageValue(c.answer, payors, carriedRefs(prefetchValues(others)), prepared.fhirServer.read.base, c.fence)
	if status != 0 {
		return status, msg
	}
	var ops []relay.Op
	target := c.prefetch
	if !c.hasPrefetch {
		op, h := c.doc.EnsureObjectMember(c.root, "prefetch")
		ops = append(ops, op)
		target = relay.NodeID(h)
	}
	ops = append(ops, c.doc.InsertMember(target, "coverage", value))
	changes := append(append([]relay.Change(nil), c.changes...), relay.Change{Edit: relay.EditCDSCoverageCarry, Ops: ops})
	request, err := relay.ApplyChanges(c.body, "application/json", changes...)
	var signed *relay.SignedContentError
	switch {
	case errors.As(err, &signed):
		return http.StatusUnprocessableEntity, signed.Error()
	case err != nil:
		return http.StatusInternalServerError, "prepare cds request failed"
	}
	prepared.request = request
	return 0, ""
}

// fhirServerCoverageValue writes the searchset E-07 carries
// (assembleSoRSearchset, each record an embed of the read's own bytes):
//
//   - a match entry for each Coverage routing chose (routingCoverageChoice:
//     the active ones, else all of them), in the answer's order;
//   - an include entry for the payor Organization routing resolved for each
//     chosen Coverage (fhirServerCarriedEntries: routing's own rule), an
//     Organization entry of the answer or the one routing read through
//     fhirServer (payor: the whole answer to that read), once each.
//
// Every entry's fullUrl is a urn:uuid the gateway assigns, with one
// exception: an included Organization that a chosen Coverage names by an
// absolute reference on the request's own fhirServer base (base) has that
// reference, as the Coverage writes it, as its fullUrl, so the reference the
// Coverage already carries resolves in the searchset (absolutePayorOnBase). No
// other entry (an OperationOutcome, any other resource) and nothing else of
// the answer (its links, entry addresses, id or meta) is carried; total is
// the number of matches. What is written passes the fill fence before it is
// carried: every record in it is the bound patient's own or names no patient
// (a refusal at every level, as for any record SHN adds to a message).
func fhirServerCoverageValue(answer []byte, payors [][]byte, others []bundleRefEntry, base string, fence patientFence) ([]byte, int, string) {
	entries, total, ok := fhirServerCarriedEntries(answer, payors, others, base)
	if !ok {
		return nil, http.StatusInternalServerError, "prepare cds request failed"
	}
	pages := append([][]byte{answer}, payors...)
	value, _, err := assembleSoRSearchset(pages, entries, total)
	if err != nil {
		return nil, http.StatusInternalServerError, "prepare cds request failed"
	}
	// The fill fence: the routing read was fenced as a whole; what is carried
	// is fenced again as written, so nothing reaches the payer that did not
	// pass it.
	if err := fence.check(value); err != nil {
		status, msg := fillFenceRefusal(err)
		return nil, status, msg
	}
	return value, 0, ""
}

// fhirServerFencedValue is what the patient fence reads of a fhirServer
// coverage answer: a searchset the gateway writes of its Coverages, its
// Organizations and each Patient entry a Coverage's beneficiary names as the
// fence reads it (namesPatientEntry), each under the fullUrl the server gave it, so a reference
// resolves in it as in the answer. Any other Patient entry, one the server
// returned unasked (the parent a dependent's Coverage names as its subscriber,
// say), is dropped: the read carries no Patient (fhirServerCarriedEntries), so
// what it reads and then discards is not refused. The server's messages
// (OperationOutcome entries) name no patient and are left out. ok is false for
// an answer that cannot be read as the read read it, or that repeats a fullUrl.
func fhirServerFencedValue(answer []byte, fence patientFence) ([]byte, bool) {
	doc, err := relay.Doc(relay.NewBody(answer, relay.OriginUpstreamResponse))
	if err != nil || doc.Kind(doc.Root()) != relay.KindObject {
		return nil, false
	}
	list, _ := doc.Member(doc.Root(), "entry")
	type located struct {
		typ, id, fullURL string
		span             EntrySpan
	}
	var all []located
	var beneficiaries []string
	seen := map[string]bool{}
	for _, e := range doc.Elems(list) {
		res, ok := doc.Member(e, "resource")
		if !ok || doc.Kind(res) != relay.KindObject {
			return nil, false
		}
		typ, _ := stringMember(doc, res, "resourceType")
		id, _ := stringMember(doc, res, "id")
		fullURL, _ := stringMember(doc, e, "fullUrl")
		// A repeated fullUrl is refused over the whole answer, as when the
		// fence read it whole, whichever entries are then left out.
		if fullURL != "" {
			if seen[fullURL] {
				return nil, false
			}
			seen[fullURL] = true
		}
		s, end := doc.Span(res)
		if typ == "Coverage" {
			var c struct {
				Beneficiary struct {
					Reference string `json:"reference"`
				} `json:"beneficiary"`
			}
			if decodeMessage(answer[s:end], &c) == nil && c.Beneficiary.Reference != "" {
				beneficiaries = append(beneficiaries, c.Beneficiary.Reference)
			}
		}
		all = append(all, located{typ, id, fullURL, EntrySpan{Page: 0, Start: s, End: end}})
	}
	var entries []assemblyEntry
	total := 0
	for _, l := range all {
		switch l.typ {
		case "Coverage":
			entries = append(entries, assemblyEntry{res: l.span, mode: "match", fullURL: l.fullURL})
			total++
		case "Patient":
			named := false
			for _, ref := range beneficiaries {
				named = named || fence.namesPatientEntry(ref, l.fullURL, l.id)
			}
			if named {
				entries = append(entries, assemblyEntry{res: l.span, mode: "include", fullURL: l.fullURL})
			}
		case "OperationOutcome":
		default:
			entries = append(entries, assemblyEntry{res: l.span, mode: "include", fullURL: l.fullURL})
		}
	}
	value, _, err := assembleSoRSearchset([][]byte{answer}, entries, total)
	if err != nil {
		return nil, false
	}
	return value, true
}

// fhirServerCarriedEntries locates, in the read's own bytes, the records
// fhirServerCoverageValue carries, and the number of matches. ok is false for
// an answer that holds no Coverage or cannot be read as the read read it.
//
// The Organizations included are exactly the ones routing resolved: each
// chosen Coverage is read for its payers by routing's own rule
// (shnsdk.CoveragePayerCandidates: every payor, in document order, its inline
// identifier and then the contained or referenced Organization it names, a
// self-pay payor passed over), with a resolver that answers a reference as
// routing's does from these records (an Organization entry of the answer, by
// fullUrl or Organization/<id>, entryAnswers; else the payor Organization
// routing read, by its id) and records what it answered. So every payor's
// Organization routing resolved is included, whichever payor names the payer
// routing chose (the payer reads every payor too), and an Organization only a
// Coverage not chosen names never is.
func fhirServerCarriedEntries(answer []byte, payors [][]byte, others []bundleRefEntry, base string) (entries []assemblyEntry, total int, ok bool) {
	doc, err := relay.Doc(relay.NewBody(answer, relay.OriginUpstreamResponse))
	if err != nil || doc.Kind(doc.Root()) != relay.KindObject {
		return nil, 0, false
	}
	list, _ := doc.Member(doc.Root(), "entry")
	type located struct {
		typ, id, fullURL string
		span             EntrySpan
	}
	var all []located
	var covs [][]byte
	var covAt []int
	for _, e := range doc.Elems(list) {
		res, ok := doc.Member(e, "resource")
		if !ok || doc.Kind(res) != relay.KindObject {
			return nil, 0, false
		}
		typ, _ := stringMember(doc, res, "resourceType")
		id, _ := stringMember(doc, res, "id")
		fullURL, _ := stringMember(doc, e, "fullUrl")
		s, end := doc.Span(res)
		if typ == "Coverage" {
			covs, covAt = append(covs, answer[s:end]), append(covAt, len(all))
		}
		all = append(all, located{typ, id, fullURL, EntrySpan{Page: 0, Start: s, End: end}})
	}
	if len(covs) == 0 {
		return nil, 0, false
	}
	// readAt is the position the first payor Organization routing read takes
	// among the answer's entries: past them, each further one after it.
	readAt := len(all)
	payorIDs := make([]string, len(payors))
	for k, p := range payors {
		_, payorIDs[k] = entryHead(p)
	}
	// Routing resolves a payor reference against what it routes by
	// (routingCoverages): the chosen Coverages and every entry that is not a
	// Coverage. A Coverage not chosen is never what a reference resolves to.
	chosen := make(map[int]bool, len(covs))
	choice := routingCoverageChoice(covs)
	for _, i := range choice {
		chosen[covAt[i]] = true
	}
	// resolved holds the positions of the Organizations routing resolved;
	// absolute, the absolute reference on the base that resolved one
	// (absolutePayorOnBase). One position has at most one such reference: an
	// answer entry answers an absolute reference only when its fullUrl is that
	// reference, and the read only the one reference payorOrganizationID
	// spells on the base for its id.
	resolved := map[int]bool{}
	absolute := map[int]string{}
	record := func(at int, ref, id string) {
		resolved[at] = true
		if absolutePayorOnBase(ref, base, id) {
			absolute[at] = ref
		}
	}
	for _, i := range choice {
		typed := typedPayorRefs(covs[i])
		_, _ = shnsdk.CoveragePayerCandidates(covs[i], func(ref string) ([]byte, bool) {
			// A payor stating another type than Organization names no payer
			// routing reads from its reference: nothing it references is
			// carried for it.
			if typed[ref] {
				return nil, false
			}
			// Every Organization entry that answers ref is one routing
			// resolved (resolveAmong reads them all), so each is carried.
			var ats []int
			for at, l := range all {
				if l.typ == "Coverage" && !chosen[at] {
					continue
				}
				if entryAnswers(ref, l.fullURL, l.typ, l.id) {
					if l.typ != "Organization" {
						return nil, false
					}
					ats = append(ats, at)
				}
			}
			// The request's other prefetch values answer ref as routing's
			// local resources do: they count, and are not carried again.
			var elsewhere [][]byte
			for _, o := range others {
				if entryAnswers(ref, o.fullURL, o.typ, o.id) {
					if o.typ != "Organization" {
						return nil, false
					}
					elsewhere = append(elsewhere, o.resource)
				}
			}
			if len(ats) > 0 || len(elsewhere) > 0 {
				// An entry repeated byte for byte is carried once, and only
				// the first carried for ref may take ref as its fullUrl: a
				// fullUrl is never carried twice.
				var ids []shnsdk.PayerIdentifier
				var kept [][]byte
				for _, o := range elsewhere {
					for _, p := range shnsdk.OrganizationIdentifiers(o) {
						if !slices.Contains(ids, p) {
							ids = append(ids, p)
						}
					}
				}
				for _, at := range ats {
					l := all[at]
					res := answer[l.span.Start:l.span.End]
					if slices.ContainsFunc(kept, func(k []byte) bool { return bytes.Equal(k, res) }) {
						continue
					}
					if len(kept) == 0 {
						record(at, ref, l.id)
					} else {
						resolved[at] = true
					}
					kept = append(kept, res)
					for _, p := range shnsdk.OrganizationIdentifiers(res) {
						if !slices.Contains(ids, p) {
							ids = append(ids, p)
						}
					}
				}
				if len(ats) == 1 && len(elsewhere) == 0 {
					l := all[ats[0]]
					return answer[l.span.Start:l.span.End], true
				}
				return routingOrganization(ids), true
			}
			if id, ok := payorOrganizationID(ref, base); ok {
				for k, payorID := range payorIDs {
					if id == payorID {
						record(readAt+k, ref, payorID)
						return payors[k], true
					}
				}
			}
			return nil, false
		})
	}
	include := func(at int, span EntrySpan) assemblyEntry {
		return assemblyEntry{res: span, mode: "include", fullURL: absolute[at]}
	}
	for at, l := range all {
		switch {
		case chosen[at]:
			entries = append(entries, assemblyEntry{res: l.span, mode: "match"})
			total++
		case resolved[at]:
			entries = append(entries, include(at, l.span))
		}
	}
	for k, p := range payors {
		if resolved[readAt+k] {
			entries = append(entries, include(readAt+k, EntrySpan{Page: 1 + k, Start: 0, End: len(p)}))
		}
	}
	return entries, total, true
}

// absolutePayorOnBase reports whether ref is an absolute reference to the
// Organization id on the request's fhirServer base: "<b>/Organization/<id>",
// where b and base are the same FHIR base once each is normalised as
// sameFHIRBase does (scheme and host lowercased, the default port dropped, a
// trailing slash trimmed). A version, query or fragment, or any other base,
// is never one.
func absolutePayorOnBase(ref, base, id string) bool {
	if !fhirid.Valid(id) {
		return false
	}
	refBase, ok := strings.CutSuffix(ref, "/Organization/"+id)
	if !ok || !strings.Contains(refBase, "://") {
		return false
	}
	return sameFHIRBase(refBase, base)
}

// typedPayorRefs is the set of payor references of coverage that every payor
// naming them states a type (Reference.type) other than Organization.
func typedPayorRefs(coverage []byte) map[string]bool {
	var probe struct {
		Payor []struct {
			Reference string          `json:"reference"`
			Type      json.RawMessage `json:"type"`
		} `json:"payor"`
	}
	if json.Unmarshal(coverage, &probe) != nil {
		return nil
	}
	typed := map[string]bool{}
	for _, p := range probe.Payor {
		if p.Reference == "" {
			continue
		}
		var stated string
		t := json.Unmarshal(p.Type, &stated) == nil && stated != "" && stated != "Organization"
		if v, seen := typed[p.Reference]; !seen || v {
			typed[p.Reference] = t
		}
	}
	return typed
}
