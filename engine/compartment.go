package engine

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// CompartmentError refuses a value holding a resource that is not about the
// bound patient, or whose patient cannot be determined. It never names a
// patient or an identifier.
type CompartmentError struct {
	ResourceType string
	Reason       string
	// otherPatient marks a refusal of a reference to a patient other than the
	// bound one: a Patient that is not the bound patient, or a reference
	// resolved to its target whose signals disagree and whose text or target
	// names another patient (contradiction, namesAnotherPatient). A reference refused
	// before it resolves, for a declared type its text contradicts, is not
	// marked. Callers decide by it, never by Reason's text.
	otherPatient bool
}

func (e *CompartmentError) Error() string {
	if e.ResourceType == "" {
		return "resource refused: " + e.Reason
	}
	return e.ResourceType + " refused: " + e.Reason
}

// patientFence decides whether a CDS Hooks prefetch value (a resource, a
// Bundle, or null) is about one bound patient, using the FHIR R4 Patient
// compartment (patientBindingPaths, generated from the R4 core package).
//
//   - Every Patient resource carried — top level, Bundle entry or contained —
//     must be the bound patient: it carries the bound member identifier, or
//     (outside `contained`) has a bound id, and carries no other member
//     identifier. No other person's record is carried.
//   - A resource of a Patient-compartment type is bound by the references on
//     its binding paths (its `patient` search parameter, such as
//     Coverage.beneficiary or Observation.subject). At least one of them must
//     reference a Patient, and every Patient reference there must resolve to
//     the bound patient; references there to other resource types are
//     ignored, and one that cannot be resolved is refused.
//   - Other references in the resource (Coverage.subscriber, a Claim payee,
//     an Observation performer, and so on) are not binding: they may name
//     another person, and they are not resolved.
//   - The one other person's record the fence carries is a Coverage's
//     party: a Patient contained in a Coverage that only the Coverage's
//     subscriber or policyHolder names, by the slot's own reference
//     (shnsdk.CoverageParty), or a Patient entry of a Bundle that the Bundle's
//     Coverages name as their party (shnsdk.CoverageEntryParties: among
//     other things, nothing else in the Bundle refers to it, and the
//     Coverage's beneficiary is another Patient entry of the same Bundle).
//     The Coverage is still bound by its beneficiary like any other; any
//     other entry for another Patient is still refused.
//   - A resource of any other R4 type is allowed; an unknown type is refused.
//
// A binding reference resolves as:
//   - `Patient/<id>` (optionally versioned) — to a Patient entry of the same
//     Bundle with that id, which is fenced like any other; otherwise by id;
//   - an absolute URL — only on one of the fence's base URLs, then by id;
//   - `#<id>` — to the containing resource's contained resource (`#` alone is
//     the container itself); a contained Patient must carry the member
//     identifier, since its id is local;
//   - a Bundle entry's fullUrl (such as `urn:uuid:`) — to that entry, whose
//     Patient is fenced like any other. Where the reference's own text names
//     a type and id (`Type/<id>`, relative or absolute, on any server), they
//     must be the entry's resourceType and id, and a declared type its
//     resourceType too; a reference that names one resource and resolves to
//     another is refused (contradiction), never read as its entry alone;
//   - an identifier with no reference — typed Patient, or in the member
//     identifier system, it must be the bound member identifier.
//
// Anything else that could name a Patient cannot be resolved and is refused.
// Nested Bundles and contained resources are fenced too.
type patientFence struct {
	memberSystem string
	member       string
	bases        []string
	ids          map[string]bool
	// refuseOpaque refuses every Binary resource (forPrefetch).
	refuseOpaque bool
	// noParties fences a Coverage's party like any other Patient, contained
	// or an entry (withoutParties).
	noParties bool
	// onlyEntries, when set, are the positions of the top-level Bundle's
	// entries that are fenced (checkEntries); every entry still resolves a
	// reference.
	onlyEntries map[int]bool
	run         *fenceRun
}

// fenceAnotherPatientReference is the refusal of a reference that names
// another patient: a Patient id other than the bound one's, or the member
// identifier with another member's value.
const fenceAnotherPatientReference = "reference to another patient"

// fenceTypeContradiction and fenceIDContradiction are the refusals of a
// reference whose structural signals disagree (contradiction): the type its
// own text names, the type it declares and the resourceType of its target;
// or the id its text names and its target's id.
const (
	fenceTypeContradiction = "reference type contradicts its target"
	fenceIDContradiction   = "reference id contradicts its target"
)

// opaqueContentReason is the refusal of a Binary in a prefetch value.
const opaqueContentReason = "opaque content is not carried in prefetch"

// forPrefetch is the fence for CDS Hooks prefetch values: it also refuses
// every Binary resource (top level, Bundle entry or contained), whose content
// the fence cannot read for the patient.
func (f patientFence) forPrefetch() patientFence {
	f.refuseOpaque = true
	return f
}

// withoutParties is the fence that carries no Coverage's party: every
// Patient, contained or an entry, must be the bound patient, as before the
// party rules. It
// is the requester's fence over a facility's disclosed records
// (requesterRecordsFence), which the party rule does not cover. (A facility's
// own fence reads only the member's Patient and the records queried, never a
// Coverage, so a party never reaches it.)
func (f patientFence) withoutParties() patientFence {
	f.noParties = true
	return f
}

// fenceRun is one check's memory: each resource is fenced at most once per
// document, a resource reached again while it is being fenced is a cycle,
// and the number of Provenance target resolutions is bounded.
type fenceRun struct {
	state       []fenceState
	resolutions int
}

// fenceMarkKey is the member under which a check marks each resource it
// reaches with its index in fenceRun.state. The key holds a byte that is not
// UTF-8, so no decoded document can carry it (relay.Decode refuses such
// text).
const fenceMarkKey = "\xfffence"

// mark returns res's index in the run, assigning one on first sight.
func (r *fenceRun) mark(res map[string]any) int {
	if i, ok := res[fenceMarkKey].(int); ok {
		return i
	}
	i := len(r.state)
	r.state = append(r.state, 0)
	res[fenceMarkKey] = i
	return i
}

type fenceState uint8

const (
	fenceInProgress fenceState = iota + 1
	fenceDone
)

// maxFenceResolutions bounds the Provenance target resolutions one value may
// need; a value that needs more is refused.
const maxFenceResolutions = 4096

// newPatientFence binds the patient known on the system of record by ids (its
// server id, and any other id it answers to) and to the network by the member
// identifier memberSystem|member. bases are the FHIR base URLs whose absolute
// references can be resolved.
func newPatientFence(memberSystem, member string, bases []string, ids ...string) patientFence {
	f := patientFence{memberSystem: memberSystem, member: member, ids: map[string]bool{}}
	for _, b := range bases {
		if b = strings.TrimRight(b, "/"); b != "" {
			f.bases = append(f.bases, b)
		}
	}
	for _, id := range ids {
		if id != "" {
			f.ids[id] = true
		}
	}
	return f
}

// check fences one prefetch value. Its JSON is read strictly (see
// relay.Decode): a value that repeats a member name is refused.
func (f patientFence) check(value []byte) error {
	_, err := f.checkCounting(value)
	return err
}

// checkEntries fences only the entries at positions of the Bundle bundle,
// each read against the whole Bundle: a reference resolves to any of its
// entries as check resolves it, and no other entry is fenced. It is how a
// requester checks the records it builds into a message of its own, apart
// from the rest of the answer they came in.
//
// Naming no position, or one the Bundle has no entry at, is refused: a check
// that fenced nothing would pass anything. A value that is not a Bundle is
// fenced whole, as check fences it.
func (f patientFence) checkEntries(bundle []byte, positions ...int) error {
	if len(positions) == 0 {
		return &CompartmentError{ResourceType: "Bundle", Reason: "no entry to check"}
	}
	f.onlyEntries = map[int]bool{}
	for _, p := range positions {
		f.onlyEntries[p] = true
	}
	return f.check(bundle)
}

// checkCounting is check, also reporting the Provenance target resolutions
// it made.
func (f patientFence) checkCounting(value []byte) (int, error) {
	f.run = &fenceRun{}
	err := f.value(value)
	return f.run.resolutions, err
}

func (f patientFence) value(value []byte) error {
	var v any
	if err := relay.Decode(relay.NewBody(value, relay.OriginIngressRequest), &v); err != nil {
		return &CompartmentError{Reason: "not a readable JSON value"}
	}
	if v == nil {
		return nil
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return &CompartmentError{Reason: "not a resource"}
	}
	return f.resource(obj, nil, nil, 0)
}

// maxFenceDepth bounds how deeply nested Bundles and contained resources are
// followed; deeper nesting is refused.
const maxFenceDepth = 16

// docIndex is what a Bundle's entries resolve by: fullUrl, and Type/id
// (refused when two entries share it).
type docIndex struct {
	fullURL   map[string]map[string]any
	typeID    map[string]map[string]any
	ambiguous map[string]bool
}

func (d *docIndex) byFullURL(s string) map[string]any {
	if d == nil {
		return nil
	}
	return d.fullURL[s]
}

// scope is what `#` and fullUrl references resolve against.
type fenceScope struct {
	container map[string]any
	contained map[string]map[string]any
	entries   *docIndex
	// parties are the contained ids that are the container Coverage's
	// parties (shnsdk.CoverageParty).
	parties map[string]bool
}

// resource fences res. parent is the scope of the resource that contains
// res, or nil: a contained resource's `#` references resolve against its
// container, as FHIR defines.
func (f patientFence) resource(res map[string]any, entries *docIndex, parent *fenceScope, depth int) error {
	key := f.run.mark(res)
	switch f.run.state[key] {
	case fenceDone:
		return nil
	case fenceInProgress:
		rt, _ := res["resourceType"].(string)
		return &CompartmentError{ResourceType: rt, Reason: "references form a cycle"}
	}
	f.run.state[key] = fenceInProgress
	err := f.resourceOnce(res, entries, parent, depth)
	if err == nil {
		f.run.state[key] = fenceDone
	}
	return err
}

func (f patientFence) resourceOnce(res map[string]any, entries *docIndex, parent *fenceScope, depth int) error {
	rt, _ := res["resourceType"].(string)
	if rt == "" {
		return &CompartmentError{Reason: "no resource type"}
	}
	if depth > maxFenceDepth {
		return &CompartmentError{ResourceType: rt, Reason: "references nest too deeply"}
	}
	if rt == "Bundle" {
		return f.bundle(res, depth)
	}
	if rt == "Binary" && f.refuseOpaque {
		return &CompartmentError{ResourceType: rt, Reason: opaqueContentReason}
	}
	paths, known := patientBindingPaths[rt]
	if !known {
		return &CompartmentError{ResourceType: rt, Reason: "not an R4 resource type"}
	}
	sc := fenceScope{container: res, entries: entries, contained: map[string]map[string]any{}}
	if parent != nil {
		sc = *parent
		if _, nested := res["contained"]; nested {
			return &CompartmentError{ResourceType: rt, Reason: "contained resource contains resources"}
		}
	}
	if raw, ok := res["contained"]; ok {
		list, ok := raw.([]any)
		if !ok {
			return &CompartmentError{ResourceType: rt, Reason: "contained is not a list"}
		}
		var order []map[string]any
		for _, c := range list {
			cr, ok := c.(map[string]any)
			if !ok {
				return &CompartmentError{ResourceType: rt, Reason: "contained resource is not an object"}
			}
			id, _ := cr["id"].(string)
			if id == "" || sc.contained[id] != nil {
				return &CompartmentError{ResourceType: rt, Reason: "contained resource without a unique id"}
			}
			sc.contained[id] = cr
			order = append(order, cr)
		}
		for _, cr := range order {
			// Only a Coverage has a party (shnsdk.CoverageParty decides it,
			// the Coverage check included). The mark the run put on res and
			// on the contained resources fenced so far is no reference, and
			// the rule ignores it.
			if !f.noParties && shnsdk.CoverageParty(res, cr) {
				if sc.parties == nil {
					sc.parties = map[string]bool{}
				}
				id, _ := cr["id"].(string)
				sc.parties[id] = true
			}
			if err := f.resource(cr, entries, &sc, depth+1); err != nil {
				return err
			}
		}
	}
	if rt == "Patient" {
		if id, _ := res["id"].(string); parent != nil && parent.parties[id] {
			// A Coverage's party is another person, so its identity is not
			// checked. shnsdk.CoverageParty names it only when it holds as a
			// contained resource: it contains nothing, its identifier is a
			// list, and it spells the members the rule reads exactly.
			return nil
		}
		return f.patient(res, parent != nil)
	}
	if rt == "Provenance" {
		return f.provenance(res, sc, depth)
	}
	if len(paths) == 0 {
		return nil
	}
	patientRefs := 0
	for _, path := range paths {
		var refs []any
		collect(res, strings.Split(path, "."), &refs)
		for _, ref := range refs {
			isPatient, err := f.reference(ref, sc)
			if err != nil {
				return &CompartmentError{ResourceType: rt, Reason: err.Reason, otherPatient: err.otherPatient}
			}
			if isPatient {
				patientRefs++
			}
		}
	}
	if patientRefs == 0 {
		return &CompartmentError{ResourceType: rt, Reason: "no reference to the patient"}
	}
	return nil
}

func (f patientFence) bundle(b map[string]any, depth int) error {
	raw, ok := b["entry"]
	if !ok {
		if depth == 0 && f.onlyEntries != nil {
			return &CompartmentError{ResourceType: "Bundle", Reason: "no entry at a position to check"}
		}
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return &CompartmentError{ResourceType: "Bundle", Reason: "entry is not a list"}
	}
	// The Bundle's entry parties, by fullUrl: one walk of the Bundle, by the
	// rule the PAS walks use. The mark the run put on b is no reference, and
	// the rule ignores it.
	var parties map[string]bool
	if !f.noParties {
		parties = shnsdk.CoverageEntryParties(b)
	}
	entries := &docIndex{fullURL: map[string]map[string]any{}, typeID: map[string]map[string]any{}, ambiguous: map[string]bool{}}
	var resources []map[string]any
	for _, e := range list {
		eo, ok := e.(map[string]any)
		if !ok {
			return &CompartmentError{ResourceType: "Bundle", Reason: "entry is not an object"}
		}
		res, ok := eo["resource"].(map[string]any)
		if !ok {
			return &CompartmentError{ResourceType: "Bundle", Reason: "entry has no resource"}
		}
		full, _ := eo["fullUrl"].(string)
		if full != "" {
			if entries.fullURL[full] != nil {
				return &CompartmentError{ResourceType: "Bundle", Reason: "repeated fullUrl"}
			}
			entries.fullURL[full] = res
		}
		if rt, _ := res["resourceType"].(string); rt == "Patient" && parties[full] {
			// A Coverage's party is another person, so its identity is not
			// checked. shnsdk.CoverageEntryParties names it only when it
			// contains nothing and nothing else in the Bundle refers to it,
			// so no binding reference reaches it; one that did would still
			// be refused, since a reference to a Patient is checked for the
			// bound patient whatever this entry is.
			f.run.state[f.run.mark(res)] = fenceDone
		}
		rt, _ := res["resourceType"].(string)
		if id, _ := res["id"].(string); rt != "" && id != "" {
			key := rt + "/" + id
			if entries.typeID[key] != nil {
				entries.ambiguous[key] = true
			}
			entries.typeID[key] = res
		}
		resources = append(resources, res)
	}
	if depth == 0 && f.onlyEntries != nil {
		for p := range f.onlyEntries {
			if p < 0 || p >= len(resources) {
				return &CompartmentError{ResourceType: "Bundle", Reason: "no entry at a position to check"}
			}
		}
	}
	for i, res := range resources {
		if depth == 0 && f.onlyEntries != nil && !f.onlyEntries[i] {
			continue
		}
		if err := f.resource(res, entries, nil, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// provenance binds a Provenance through its targets: every target must resolve within the same document — a
// contained resource, or a Bundle entry by fullUrl or Type/id (relative, or
// absolute on a fence base; a version suffix is ignored) — to a resource
// that itself passes the fence, or name the bound patient. Any other target
// is refused. A target resolved by a Bundle entry's fullUrl must also agree
// with that entry (contradiction): the type its text or declared type names
// must be the entry's resourceType, and the id its text names the entry's id;
// the contained and Type/id paths do not read a declared type. Each resource
// is fenced once per value (a cycle is refused), and the total number of
// target resolutions is bounded.
func (f patientFence) provenance(res map[string]any, sc fenceScope, depth int) error {
	refuse := func(reason string) error { return &CompartmentError{ResourceType: "Provenance", Reason: reason} }
	targets, _ := res["target"].([]any)
	if len(targets) == 0 {
		return refuse("no target")
	}
	for _, t := range targets {
		f.run.resolutions++
		if f.run.resolutions > maxFenceResolutions {
			return refuse("too many references to resolve")
		}
		ref, _ := t.(map[string]any)
		s, _ := ref["reference"].(string)
		if s == "" {
			return refuse("target cannot be resolved")
		}
		if strings.HasPrefix(s, "#") {
			if s == "#" {
				return refuse("target is the Provenance itself")
			}
			cr := sc.contained[s[1:]]
			if cr == nil {
				return refuse("target cannot be resolved")
			}
			if err := f.resource(cr, sc.entries, &sc, depth); err != nil {
				return err
			}
			continue
		}
		if entry := sc.entries.byFullURL(s); entry != nil {
			namedType, namedID, _ := f.named(s)
			declared, _ := ref["type"].(string)
			switch contradiction(namedType, namedID, declared, entry) {
			case fenceTypeContradiction:
				return refuse("target type contradicts its target")
			case fenceIDContradiction:
				return refuse("target id contradicts its target")
			}
			if err := f.resource(entry, sc.entries, nil, depth); err != nil {
				return err
			}
			continue
		}
		path := s
		if strings.Contains(s, ":") {
			matched := false
			for _, b := range f.bases {
				if rest, ok := strings.CutPrefix(s, b+"/"); ok {
					path, matched = rest, true
					break
				}
			}
			if !matched {
				return refuse("target cannot be resolved")
			}
		}
		m := relativeRef.FindStringSubmatch(path)
		if m == nil {
			return refuse("target cannot be resolved")
		}
		key := m[1] + "/" + m[2]
		if sc.entries != nil && sc.entries.ambiguous[key] {
			return refuse("target names several entries")
		}
		if sc.entries != nil {
			if entry := sc.entries.typeID[key]; entry != nil {
				if err := f.resource(entry, sc.entries, nil, depth); err != nil {
					return err
				}
				continue
			}
		}
		if m[1] == "Patient" && f.ids[m[2]] {
			continue
		}
		if m[1] == "Patient" {
			return refuse("target is another patient")
		}
		return refuse("target cannot be resolved")
	}
	return nil
}

// patient accepts only the bound patient. A contained Patient's id is local,
// so it must carry the member identifier.
func (f patientFence) patient(p map[string]any, isContained bool) error {
	matched := false
	if raw, ok := p["identifier"]; ok {
		list, ok := raw.([]any)
		if !ok {
			return &CompartmentError{ResourceType: "Patient", Reason: "identifier is not a list"}
		}
		for _, i := range list {
			ident, _ := i.(map[string]any)
			if sys, _ := ident["system"].(string); sys == f.memberSystem {
				if val, _ := ident["value"].(string); val != f.member {
					return &CompartmentError{ResourceType: "Patient", Reason: "another patient"}
				}
				matched = true
			}
		}
	}
	if matched {
		return nil
	}
	if id, _ := p["id"].(string); !isContained && f.ids[id] {
		return nil
	}
	return &CompartmentError{ResourceType: "Patient", Reason: "another patient"}
}

// collect appends the values at path under v, walking lists at every step.
func collect(v any, path []string, out *[]any) {
	switch t := v.(type) {
	case []any:
		for _, e := range t {
			collect(e, path, out)
		}
	case map[string]any:
		if len(path) == 0 {
			*out = append(*out, t)
			return
		}
		if next, ok := t[path[0]]; ok {
			collect(next, path[1:], out)
		}
	default:
		if len(path) == 0 {
			*out = append(*out, v) // a malformed reference; reference() refuses it
		}
	}
}

var (
	relativeRef = regexp.MustCompile(`^([A-Z][A-Za-z]+)/([A-Za-z0-9\-.]{1,64})(/_history/[A-Za-z0-9\-.]{1,64})?$`)
	typeName    = regexp.MustCompile(`^[A-Z][A-Za-z]+$`)
)

// foreignType reads the resource type and id of an absolute RESTful URL
// (…/Type/id or …/Type/id/_history/v).
func foreignType(s string) (typ, id string, ok bool) {
	u, err := url.Parse(s)
	if err != nil || !u.IsAbs() || u.Opaque != "" {
		return "", "", false
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	if n := len(segs); n >= 4 && segs[n-2] == "_history" {
		segs = segs[:n-2]
	}
	n := len(segs)
	if n < 2 || !typeName.MatchString(segs[n-2]) || segs[n-1] == "" {
		return "", "", false
	}
	return segs[n-2], segs[n-1], true
}

// r4Named is typ, id and ok when typ is an R4 resource type, the fence's own
// (patientBindingPaths), and none otherwise: a path segment that only looks
// like a type, such as a server's own Documents/abc, names no resource.
func r4Named(typ, id string, ok bool) (string, string, bool) {
	if _, known := patientBindingPaths[typ]; !ok || !known {
		return "", "", false
	}
	return typ, id, true
}

// named reads the resource type and id a reference's own text names: a
// relative Type/id (or Type/id/_history/v), the same absolute on one of the
// fence's bases, or an absolute RESTful URL on any other server
// (foreignType), each only by an R4 resource type (r4Named). A urn:uuid: or
// #id reference, and any other text, names none (ok false): what it means is
// the entry or contained resource it resolves to.
func (f patientFence) named(s string) (typ, id string, ok bool) {
	if strings.HasPrefix(s, "#") {
		return "", "", false
	}
	if !strings.Contains(s, ":") {
		if m := relativeRef.FindStringSubmatch(s); m != nil {
			return r4Named(m[1], m[2], true)
		}
		return "", "", false
	}
	for _, b := range f.bases {
		if rest, cut := strings.CutPrefix(s, b+"/"); cut {
			if m := relativeRef.FindStringSubmatch(rest); m != nil {
				return r4Named(m[1], m[2], true)
			}
		}
	}
	return r4Named(foreignType(s))
}

// contradiction is why a reference's structural signals disagree, or "":
// the type its own text names (named), the type it declares, and the
// resourceType of the target it resolves to must be one type wherever each
// is stated (fenceTypeContradiction); and when its text names an id, the
// target's id must be that id (fenceIDContradiction; a target with no id is
// not that id). A reference that names Patient/x but resolves, by a Bundle
// entry's fullUrl, to a Practitioner, to Patient/y, or that names a
// Practitioner and resolves to a Patient, is none of them: it is refused,
// never read as the target alone.
func contradiction(namedType, namedID, declared string, target map[string]any) string {
	rt, _ := target["resourceType"].(string)
	id, _ := target["id"].(string)
	switch {
	case (declared != "" && declared != rt) || (namedType != "" && namedType != rt):
		return fenceTypeContradiction
	case namedID != "" && namedID != id:
		return fenceIDContradiction
	}
	return ""
}

// contradictsAPatient reports whether a contradiction is about a patient:
// one of its signals, the type the text names, the declared type or the
// target's resourceType, is Patient, so the reference may name another
// patient. One between other types (a Practitioner reference whose entry is
// another Practitioner) names none.
func contradictsAPatient(namedType, declared string, target map[string]any) bool {
	rt, _ := target["resourceType"].(string)
	return namedType == "Patient" || declared == "Patient" || rt == "Patient"
}

// namesAnotherPatient reports whether a contradicting reference resolved to
// target names a patient other than the bound one, the fence's
// CompartmentError.otherPatient: its text names a Patient id that is not the
// bound patient's, or its target is a Patient that is not the bound patient.
// Any other contradiction names no other patient and is refused unmarked: one
// whose every Patient signal is the bound patient (a reference naming a
// Practitioner, or the bound Patient, whose entry is the bound Patient or a
// Practitioner), and one whose only Patient signal is a declared type, which
// names no id, as a declared-type contradiction was refused before.
func (f patientFence) namesAnotherPatient(namedType, namedID string, target map[string]any, isContained bool) bool {
	if namedType == "Patient" && !f.ids[namedID] {
		return true
	}
	rt, _ := target["resourceType"].(string)
	return rt == "Patient" && f.patient(target, isContained) != nil
}

// textContradictsAPatient reports whether a reference's own text names a type
// or an id that target, the entry it resolves to, does not have, where one of
// them is a Patient: the fence's reading of the reference's text (named,
// contradiction, contradictsAPatient), for the involved list. A declared type
// is not read here: the involved list names patients by what a reference's
// text and target name, and a declared type names no patient.
func textContradictsAPatient(ref string, target map[string]any) bool {
	typ, id, named := patientFence{}.named(ref)
	return named && contradiction(typ, id, "", target) != "" && contradictsAPatient(typ, "", target)
}

// refError is a reference's refusal; otherPatient is CompartmentError's.
type refError struct {
	Reason       string
	otherPatient bool
}

// reference reports whether ref targets a Patient; a Patient target that is
// not the bound patient, or a reference that cannot be resolved, is an
// error.
func (f patientFence) reference(v any, sc fenceScope) (bool, *refError) {
	ref, ok := v.(map[string]any)
	if !ok {
		return false, &refError{Reason: "reference is not an object"}
	}
	declared := ""
	if raw, ok := ref["type"]; ok {
		if declared, ok = raw.(string); !ok {
			return false, &refError{Reason: "reference type is not a string"}
		}
	}
	rawRef, hasRef := ref["reference"]
	if !hasRef {
		rawIdent, hasIdent := ref["identifier"]
		if !hasIdent {
			return false, nil // display only: names no target
		}
		ident, _ := rawIdent.(map[string]any)
		sys, _ := ident["system"].(string)
		val, _ := ident["value"].(string)
		switch {
		case sys == f.memberSystem && (declared == "" || declared == "Patient"):
			if val != f.member {
				return false, &refError{fenceAnotherPatientReference, true}
			}
			return true, nil
		case declared == "Patient":
			return false, &refError{Reason: "patient identifier cannot be resolved"}
		case declared == "":
			return false, &refError{Reason: "logical reference with no type cannot be resolved"}
		}
		return false, nil
	}
	s, ok := rawRef.(string)
	if !ok || s == "" {
		return false, &refError{Reason: "reference is not a string"}
	}
	namedType, namedID, _ := f.named(s)
	target := func(res map[string]any, isContained bool) (bool, *refError) {
		rt, _ := res["resourceType"].(string)
		if why := contradiction(namedType, namedID, declared, res); why != "" {
			return false, &refError{why, f.namesAnotherPatient(namedType, namedID, res, isContained)}
		}
		if rt != "Patient" {
			return false, nil
		}
		if err := f.patient(res, isContained); err != nil {
			return false, &refError{fenceAnotherPatientReference, true}
		}
		return true, nil
	}
	if strings.HasPrefix(s, "#") {
		if s == "#" {
			return target(sc.container, false)
		}
		res := sc.contained[s[1:]]
		if res == nil {
			return false, &refError{Reason: "contained reference cannot be resolved"}
		}
		return target(res, true)
	}
	if res := sc.entries.byFullURL(s); res != nil {
		return target(res, false)
	}
	path := s
	if strings.Contains(s, ":") {
		matched := false
		for _, b := range f.bases {
			if rest, ok := strings.CutPrefix(s, b+"/"); ok {
				path, matched = rest, true
				break
			}
		}
		if !matched {
			// Another server's resource: allowed only when it is plainly
			// not a Patient.
			rt, _, ok := foreignType(s)
			switch {
			case !ok:
				return false, &refError{Reason: "reference cannot be resolved"}
			case rt == "Patient" || declared == "Patient":
				return false, &refError{Reason: "patient on another server cannot be resolved"}
			case declared != "" && declared != rt:
				return false, &refError{Reason: fenceTypeContradiction}
			}
			return false, nil
		}
	}
	m := relativeRef.FindStringSubmatch(path)
	if m == nil {
		return false, &refError{Reason: "reference cannot be resolved"}
	}
	if declared != "" && declared != m[1] {
		return false, &refError{Reason: fenceTypeContradiction}
	}
	if m[1] != "Patient" {
		return false, nil
	}
	key := m[1] + "/" + m[2]
	if sc.entries != nil && sc.entries.ambiguous[key] {
		return false, &refError{Reason: "reference names several entries"}
	}
	if sc.entries != nil {
		if entry := sc.entries.typeID[key]; entry != nil {
			// A Patient carried in the same Bundle: the reference means that
			// Patient, which must itself be the bound patient.
			return target(entry, false)
		}
	}
	if !f.ids[m[2]] {
		return false, &refError{fenceAnotherPatientReference, true}
	}
	return true, nil
}

// namesPatientEntry reports whether ref, read as the fence reads a binding
// reference, names the Patient entry with fullURL and id: that fullUrl, or
// Patient/<id> in any version, relative or absolute on one of the fence's
// bases. A rule that drops a Patient entry before the fence keeps every entry
// this names, so it drops no Patient the fence would read through ref.
func (f patientFence) namesPatientEntry(ref, fullURL, id string) bool {
	if ref == "" {
		return false
	}
	if fullURL != "" && ref == fullURL {
		return true
	}
	if id == "" {
		return false
	}
	path := ref
	if strings.Contains(ref, ":") {
		matched := false
		for _, b := range f.bases {
			if rest, ok := strings.CutPrefix(ref, b+"/"); ok {
				path, matched = rest, true
				break
			}
		}
		if !matched {
			return false
		}
	}
	m := relativeRef.FindStringSubmatch(path)
	return m != nil && m[1] == "Patient" && m[2] == id
}

// requesterRecordsFence is the fence a requester applies to the records a
// facility disclosed for member: a record binds to the member through its
// patient reference, which names either the member itself or a Patient the
// facility carried in the same Bundle with the member identifier.
func requesterRecordsFence(member string) patientFence {
	return newPatientFence(shnsdk.MemberSystem, member, nil, member).withoutParties()
}
