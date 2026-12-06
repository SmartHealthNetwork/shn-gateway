//go:build !shn_coreonly

package engine

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// countingSoR is the census system of record, counting its member reads.
type countingSoR struct {
	*censusSoR
	mu    sync.Mutex
	reads int
}

// unreadableSoR is a system of record whose member reads fail.
type unreadableSoR struct{ *prefetchSoR }

func (unreadableSoR) ResolvePatientContext(context.Context, string) (string, Demo, bool, error) {
	return "", Demo{}, false, &SoRReadError{Kind: SoRUnavailable}
}

func (c *countingSoR) ResolvePatient(member string) (string, Demo, bool) {
	c.mu.Lock()
	c.reads++
	c.mu.Unlock()
	return c.censusSoR.ResolvePatient(member)
}

func (c *countingSoR) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads
}

// fakeAuthz is an Authorization Framework that mints a signed token echoing
// each request, counting the requests. refuse and fail name subjects it
// refuses (403) or fails (500); unlabelled names subjects whose token it mints
// without the involvement requested; tamper names subjects whose token it
// changes before signing; signFor names subjects it signs for with another key.
type fakeAuthz struct {
	mu                             sync.Mutex
	tamper                         map[string]func(*shnsdk.Token)
	signFor                        map[string]ed25519.PrivateKey
	requests                       []authorizeReq
	refuse, fail, unlabelled, hang map[string]bool
	inFlight, maxInFlight          int
}

func (f *fakeAuthz) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req authorizeReq
	_ = json.NewDecoder(r.Body).Decode(&req)
	f.mu.Lock()
	f.requests = append(f.requests, req)
	f.inFlight++
	f.maxInFlight = max(f.maxInFlight, f.inFlight)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.inFlight--
		f.mu.Unlock()
	}()
	time.Sleep(5 * time.Millisecond) // long enough for requests to overlap
	if f.hang[req.SubjectPCI] {
		<-r.Context().Done() // answers only once the caller gives up
		return
	}
	switch {
	case f.refuse[req.SubjectPCI]:
		http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
		return
	case f.fail[req.SubjectPCI]:
		// The Framework's answer to a decision it could not record.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, `{"error":"decision audit failed","rule":"audit"}`)
		return
	}
	tok := shnsdk.Token{Operation: req.Operation, Frame: req.Frame, Subject: req.SubjectPCI, CorrelationID: req.CorrelationID, PayloadHash: req.PayloadHash, Involvement: req.Involvement}
	tok.Holder, tok.Expiry = "provider", fakeAuthzNow.Add(time.Hour)
	if f.unlabelled[req.SubjectPCI] {
		tok.Involvement = ""
	}
	if change := f.tamper[req.SubjectPCI]; change != nil {
		change(&tok)
	}
	key := fakeAuthzKey
	if other := f.signFor[req.SubjectPCI]; other != nil {
		key = other
	}
	tok = signTestToken(tok, key)
	_ = json.NewEncoder(w).Encode(authorizeResp{Token: &tok})
}

// fakeAuthzKey signs fakeAuthz's tokens, which the gateway verifies against its
// public half; fakeAuthzNow is involvedGateway's clock.
var (
	fakeAuthzKey = ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	fakeAuthzNow = time.Date(2026, 9, 26, 12, 0, 0, 0, time.UTC)
)

func (f *fakeAuthz) calls() []authorizeReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]authorizeReq(nil), f.requests...)
}

// involvedGateway is a gateway whose Hub reads the involved list (or not),
// with a fake Authorization Framework, a counting system of record, and the
// omissions it reports.
func involvedGateway(t *testing.T, hubAccepts bool) (*Gateway, *fakeAuthz, *countingSoR, *[]string) {
	t.Helper()
	authz := &fakeAuthz{refuse: map[string]bool{}, fail: map[string]bool{}, unlabelled: map[string]bool{}, hang: map[string]bool{}}
	srv := httptest.NewServer(authz)
	t.Cleanup(srv.Close)
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	sor := &countingSoR{censusSoR: newCensusSoR()}
	var mu sync.Mutex
	omitted := &[]string{}
	g := &Gateway{cfg: Config{
		HolderID:           "provider",
		Identity:           shnsdk.Identity{HolderID: "provider", SignPriv: priv},
		Client:             srv.Client(),
		AuthzURL:           srv.URL,
		Clock:              func() time.Time { return fakeAuthzNow },
		AuthzPub:           fakeAuthzKey.Public().(ed25519.PublicKey),
		SoR:                sor,
		HubAcceptsInvolved: hubAccepts,
		InvolvedMetric: func(reason string) {
			mu.Lock()
			defer mu.Unlock()
			*omitted = append(*omitted, reason)
		},
	}}
	return g, authz, sor, omitted
}

// mustMembers is a leg's request members over a request it can read: one it
// cannot (errRequestPatientsUnreadable) fails the test.
func mustMembers(t *testing.T) func([]namedMember, error) []namedMember {
	t.Helper()
	return func(members []namedMember, err error) []namedMember {
		t.Helper()
		if err != nil {
			t.Fatalf("the leg could not read the request's members: %v", err)
		}
		return members
	}
}

func heldPCI(t *testing.T, member string) string {
	t.Helper()
	pci, _, ok := newCensusSoR().ResolvePatient(member)
	if !ok {
		t.Fatalf("fixture: %s must be held", member)
	}
	return pci
}

// A request naming members besides its subject, held (MBR-OX, and MBR-PAYERB
// by a versioned reference) and not, by a Patient it carries and by relative
// and absolute references.
func involvedRequest() []byte {
	return []byte(`{"resourceType":"Bundle","entry":[
	 {"resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR-COVERED"},"subject":{"reference":"Patient/MBR-OX"}}},
	 {"resource":{"resourceType":"Patient","id":"MBR-COVERED"}},
	 {"resource":{"resourceType":"Patient","id":"p-other","identifier":[{"system":"` + shnsdk.MemberSystem + `","value":"eSTRANGER"}],"birthDate":"1980-01-01","name":[{"family":"Other"}]}},
	 {"resource":{"resourceType":"Observation","subject":{"reference":"Patient/p-other"}}},
	 {"resource":{"resourceType":"Observation","subject":{"reference":"https://ehr.example/fhir/Patient/ABSOLUTE"}}},
	 {"resource":{"resourceType":"Observation","subject":{"reference":"Patient/MBR-PAYERB/_history/2"}}}
	]}`)
}

// The members a request names, read as the leg's own subject binding reads
// them: each carried Patient's id (no fullUrl here), and each Patient
// reference by the id it names, without a version suffix, on every leg.
// A Patient's member identifier is not read. Sorted, each once.
func TestCarriedMembers_ReadsMembersAsEachLegsSubjectBindingDoes(t *testing.T) {
	for leg, want := range map[string][]string{
		"pas-claim":               {"ABSOLUTE", "MBR-COVERED", "MBR-OX", "MBR-PAYERB", "p-other"},
		"pas-claim-inquire":       {"ABSOLUTE", "MBR-COVERED", "MBR-OX", "MBR-PAYERB", "p-other"},
		"crd-order-select":        {"ABSOLUTE", "MBR-COVERED", "MBR-OX", "MBR-PAYERB", "p-other"},
		"dtr-questionnaire-fetch": {"ABSOLUTE", "MBR-COVERED", "MBR-OX", "MBR-PAYERB", "p-other"},
	} {
		if got := carriedMembers(involvedRequest(), leg); !slices.Equal(got, want) {
			t.Fatalf("%s: members %v, want %v", leg, got, want)
		}
	}
	if carriedMembers([]byte("not json"), "pas-claim") != nil || carriedMembers(nil, "pas-claim") != nil {
		t.Fatal("an unreadable request names no member")
	}
}

// A reference whose own text names a type or an id its carried target (the
// entry its fullUrl resolves to) does not have is one the patient fence
// refuses: its patient is uncertain, so the involved list records the
// omission (unreadable), and names every patient either reading names, never
// fewer: the patient the text names, and the carried Patient it resolves to.
// A reference whose text and target agree, that names no type (urn:uuid:), or
// whose contradiction is between other types, records no omission.
func TestCarriedMembers_AContradictingReferenceIsUnreadableAndNamesBothReadings(t *testing.T) {
	ehr := "https://ehr.example/fhir"
	bundle := func(actor2, fullURL, target string) string {
		return `{"resourceType":"Bundle","type":"searchset","entry":[{"resource":{"resourceType":"Appointment","id":"a","status":"booked","participant":[` +
			`{"actor":{"reference":"Patient/example"}},{"actor":{"reference":"` + actor2 + `"}}]}},` +
			`{"fullUrl":"` + fullURL + `","resource":` + target + `}]}`
	}
	practitioner := `{"resourceType":"Practitioner","id":"dr"}`
	for name, c := range map[string]struct {
		value      string
		want       []string
		unreadable bool
	}{
		"agrees: names a Practitioner, resolves to it":              {bundle(ehr+"/Practitioner/dr", ehr+"/Practitioner/dr", practitioner), []string{"example"}, false},
		"no type: a urn:uuid: resolves to a Practitioner":           {bundle("urn:uuid:11111111-1111-1111-1111-111111111111", "urn:uuid:11111111-1111-1111-1111-111111111111", practitioner), []string{"example"}, false},
		"type: names Patient/other, resolves to a Practitioner":     {bundle(ehr+"/Patient/other", ehr+"/Patient/other", practitioner), []string{"example", "other"}, true},
		"type: relative fullUrl Patient/other holds a Practitioner": {bundle("Patient/other", "Patient/other", practitioner), []string{"example", "other"}, true},
		"type: names a Practitioner, resolves to Patient third":     {bundle(ehr+"/Practitioner/dr", ehr+"/Practitioner/dr", `{"resourceType":"Patient","id":"third"}`), []string{"example", "third"}, true},
		"id: names Patient/other, resolves to Patient example":      {bundle(ehr+"/Patient/other", ehr+"/Patient/other", `{"resourceType":"Patient","id":"example"}`), []string{"example", "other"}, true},
		// A contradiction between other types names no patient.
		"no patient: names a Practitioner, resolves to another Practitioner": {bundle(ehr+"/Practitioner/dr", ehr+"/Practitioner/dr", `{"resourceType":"Practitioner","id":"nurse"}`), []string{"example"}, false},
	} {
		view, err := strictView([]byte(c.value))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, unreadable := carriedMembersIn(view, "crd-order-select")
		if !slices.Equal(got, c.want) || unreadable != c.unreadable {
			t.Errorf("%s: members %v unreadable %v, want %v %v", name, got, unreadable, c.want, c.unreadable)
		}
	}
}

// The involved list reads a request as the leg's deciding readers do: a
// request that repeats a member name, exactly or in another case, can be
// read two ways, so it names no member, as an unreadable request names none,
// and the leg's request members are errRequestPatientsUnreadable: the request
// is refused, never sent as naming no one.
// A lax reading would keep the last of two repeated names, or read a
// case-variant name as another member, and so name a patient the strict
// readers never saw. Each row's control, the same request without the
// repeat, names the member, so the refusal is the repeat's alone.
func TestCarriedMembers_ARequestThatRepeatsANameNamesNoMember(t *testing.T) {
	legs := []string{"pas-claim", "pas-claim-update", "pas-claim-inquire", "crd-order-select", "crd-order-dispatch", "dtr-questionnaire-fetch"}
	for _, tc := range []struct {
		name, repeated, control, member string
	}{
		{"a reference repeated",
			`{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"Observation","subject":{"reference":"Patient/MBR-OX","reference":"Patient/MBR-PAYERB"}}}]}`,
			`{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"Observation","subject":{"reference":"Patient/MBR-PAYERB"}}}]}`,
			"MBR-PAYERB"},
		{"a subject repeated",
			`{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"Observation","subject":{"reference":"Patient/MBR-OX"},"subject":{"reference":"Patient/MBR-PAYERB"}}}]}`,
			`{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"Observation","subject":{"reference":"Patient/MBR-PAYERB"}}}]}`,
			"MBR-PAYERB"},
		{"a Patient id repeated",
			`{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"Patient","id":"MBR-OX","id":"MBR-PAYERB"}}]}`,
			`{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"Patient","id":"MBR-PAYERB"}}]}`,
			"MBR-PAYERB"},
		{"a reference beside one in another case",
			`{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"Observation","subject":{"reference":"Patient/MBR-PAYERB","Reference":"Patient/MBR-OX"}}}]}`,
			`{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"Observation","subject":{"reference":"Patient/MBR-PAYERB"}}}]}`,
			"MBR-PAYERB"},
		{"a Patient id beside one in another case",
			`{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"Patient","id":"MBR-PAYERB","ID":"MBR-OX"}}]}`,
			`{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"Patient","id":"MBR-PAYERB"}}]}`,
			"MBR-PAYERB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := scanMessage([]byte(tc.repeated)); err == nil {
				t.Fatal("the deciding readers accept the repeated request: the row tests nothing")
			}
			for _, leg := range legs {
				if got := carriedMembers([]byte(tc.repeated), leg); got != nil {
					t.Errorf("%s: a request that repeats a name names %v, want no member", leg, got)
				}
				if got, err := (paWorkstream{}).requestMembers(leg, []byte(tc.repeated)); got != nil || !errors.Is(err, errRequestPatientsUnreadable) {
					t.Errorf("%s: the leg names %d members of a request that repeats a name (%v), want none and that its patients cannot be read", leg, len(got), err)
				}
				if got := carriedMembers([]byte(tc.control), leg); !slices.Contains(got, tc.member) {
					t.Errorf("%s: control names %v, want %s among them", leg, got, tc.member)
				}
			}
		})
	}
}

// However a request refers to its own patient — by urn:uuid: to its entry, by
// #id to a contained Patient, or (on the DTR package) by a versioned
// reference beside an unversioned one — every reference reads as the subject
// binding reads it, so no one else is named.
func TestRequestNamedPatients_EveryFormOfTheSubjectsReferenceIsTheSubject(t *testing.T) {
	for _, tc := range []struct {
		name, leg, subjectMember, payload string
	}{
		{"urn:uuid entry", "pas-claim", "urn:uuid:abc",
			`{"resourceType":"Bundle","entry":[{"fullUrl":"urn:uuid:abc","resource":{"resourceType":"Patient","id":"X"}},{"resource":{"resourceType":"Claim","patient":{"reference":"urn:uuid:abc"}}}]}`},
		{"contained", "pas-claim", "#p1",
			`{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"Claim","contained":[{"resourceType":"Patient","id":"p1"}],"patient":{"reference":"#p1"}}}]}`},
		{"urn:uuid entry on the inquiry", "pas-claim-inquire", "MBR",
			`{"resourceType":"Bundle","entry":[{"fullUrl":"urn:uuid:1111","resource":{"resourceType":"Patient","id":"MBR"}},{"resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR"}}}]}`},
		{"urn:uuid entry on the DTR package", "dtr-questionnaire-fetch", "MBR",
			`{"resourceType":"Parameters","parameter":[{"name":"coverage","resource":{"resourceType":"Coverage","beneficiary":{"reference":"Patient/MBR"}}},{"name":"bundle","resource":{"resourceType":"Bundle","entry":[{"fullUrl":"urn:uuid:1111","resource":{"resourceType":"Patient","id":"MBR"}}]}}]}`},
		{"contained on the DTR package", "dtr-questionnaire-fetch", "MBR",
			`{"resourceType":"Parameters","parameter":[{"name":"coverage","resource":{"resourceType":"Coverage","beneficiary":{"reference":"Patient/MBR"},"contained":[{"resourceType":"Patient","id":"MBR"}]}}]}`},
		{"versioned on the DTR package", "dtr-questionnaire-fetch", "X",
			`{"resourceType":"Parameters","parameter":[{"name":"coverage","resource":{"resourceType":"Coverage","beneficiary":{"reference":"Patient/X/_history/2"}}},{"name":"referenced","resource":{"resourceType":"Patient","id":"X"}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, _, omitted := involvedGateway(t, true)
			subject, found, err := g.resolveSubjectPCI(context.Background(), tc.subjectMember, []byte(tc.payload))
			if err != nil || !found {
				t.Fatalf("subject: %v %v", found, err)
			}
			if got := g.requestNamedPatients(context.Background(), tc.leg, "corr-1", []byte(tc.payload), subject); got != nil {
				t.Fatalf("named %v, want no one", got)
			}
			if len(*omitted) != 0 {
				t.Fatalf("omitted %v", *omitted)
			}
		})
	}
}

// A request that names its own patient everywhere by the store's own id, with
// that Patient carried under a different member identifier or not carried at
// all, names no one else: every reference resolves to the leg's subject, which
// is bound by that same id.
func TestRequestNamedPatients_ServerIDOfTheSubjectIsTheSubject(t *testing.T) {
	carried := `{"resourceType":"Patient","id":"srv-123","identifier":[{"system":"` + shnsdk.MemberSystem + `","value":"MBR-COVERED"}],"birthDate":"1975-04-02","name":[{"family":"Johansson"}]}`
	for name, payload := range map[string]string{
		"carried": `{"resourceType":"Bundle","entry":[{"fullUrl":"https://ehr.example/fhir/Patient/srv-123","resource":` + carried + `},` +
			`{"resource":{"resourceType":"Claim","patient":{"reference":"Patient/srv-123"}}},` +
			`{"resource":{"resourceType":"Coverage","beneficiary":{"reference":"https://ehr.example/fhir/Patient/srv-123"}}}]}`,
		"not carried": `{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"Claim","patient":{"reference":"Patient/srv-123"}}}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			g, _, _, omitted := involvedGateway(t, true)
			subject, found, err := g.resolveSubjectPCI(context.Background(), "srv-123", []byte(payload))
			if err != nil || !found {
				t.Fatalf("subject: %v %v", found, err)
			}
			if got := g.requestNamedPatients(context.Background(), "pas-claim", "corr-1", []byte(payload), subject); got != nil {
				t.Fatalf("named %v, want no one: every reference is the leg's own patient", got)
			}
			if len(*omitted) != 0 {
				t.Fatalf("omitted %v", *omitted)
			}
		})
	}
}

// Every other patient the request names is identified through the system of
// record as the subject is (held, or derived from the Patient carried), and
// the leg's own patient is not named. A patient named by an id alone, which
// neither the system holds nor the request carries (ABSOLUTE), is unknown,
// never named under an identifier derived from that id.
func TestRequestNamedPatients_NamesEveryOtherPatient(t *testing.T) {
	g, _, _, omitted := involvedGateway(t, true)
	subject := heldPCI(t, "MBR-COVERED")
	got := g.requestNamedPatients(context.Background(), "pas-claim", "corr-1", involvedRequest(), subject)
	// On PAS, a patient the system does not hold is unknown even when the
	// request carries it with demographics (p-other): only the subject's own
	// names are decided by the request's structure there, and every other name
	// is named only under an identity the system holds.
	want := []involvedPatient{
		{pci: heldPCI(t, "MBR-OX"), involvement: shnsdk.InvolvementRequestNamed},
		{pci: heldPCI(t, "MBR-PAYERB"), involvement: shnsdk.InvolvementRequestNamed},
	}
	byPCI := func(a, b involvedPatient) int { return strings.Compare(a.pci, b.pci) }
	slices.SortFunc(got, byPCI)
	slices.SortFunc(want, byPCI)
	if !slices.Equal(got, want) {
		t.Fatalf("named %v, want %v", got, want)
	}
	if !slices.Equal(*omitted, []string{involvedOmitUnknown, involvedOmitUnknown}) {
		t.Fatalf("omitted %v, want ABSOLUTE and p-other, unknown", *omitted)
	}
}

// With the Hub not reading the list, and on a leg whose request names no
// other patient (a federated query), the pass reads nothing and names no one.
func TestRequestNamedPatients_ReadsNothingUnlessTheHubReadsTheList(t *testing.T) {
	for _, tc := range []struct {
		name       string
		hubAccepts bool
		leg        string
	}{
		{"hub does not read the list", false, "pas-claim"},
		{"a leg naming no other patient", true, "federated-query"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, authz, sor, _ := involvedGateway(t, tc.hubAccepts)
			if got := g.requestNamedPatients(context.Background(), tc.leg, "corr-1", involvedRequest(), heldPCI(t, "MBR-COVERED")); got != nil {
				t.Fatalf("named %v, want none", got)
			}
			if sor.count() != 0 {
				t.Fatalf("%d system-of-record reads, want none", sor.count())
			}
			r := httptest.NewRequest(http.MethodPost, "/", nil)
			if got := g.involvedForRequest(context.Background(), r, tc.leg, "provider-tpo", "pas-submit", "corr-1", "hash-1", involvedRequest(), heldPCI(t, "MBR-COVERED")); got != "" {
				t.Fatalf("list %q, want none", got)
			}
			if sor.count() != 0 || len(authz.calls()) != 0 {
				t.Fatalf("%d system-of-record reads and %d authorize calls, want none", sor.count(), len(authz.calls()))
			}
		})
	}
}

// A base whose path contains /_history/ is part of the reference, not a
// version: the member it names is read, on every leg that drops a version.
func TestCarriedMembers_HistoryInTheBaseIsNoVersion(t *testing.T) {
	req := []byte(`{"resourceType":"Bundle","entry":[
	 {"resource":{"resourceType":"Observation","subject":{"reference":"https://ehr.example/_history/fhir/Patient/MBR-OX"}}},
	 {"resource":{"resourceType":"Observation","subject":{"reference":"https://ehr.example/_history/fhir/Patient/MBR-PAYERB/_history/2"}}}
	]}`)
	for _, leg := range []string{"pas-claim", "pas-claim-inquire", "crd-order-select", "dtr-questionnaire-fetch"} {
		if got, want := carriedMembers(req, leg), []string{"MBR-OX", "MBR-PAYERB"}; !slices.Equal(got, want) {
			t.Errorf("%s: members %v, want %v", leg, got, want)
		}
	}
}

// The request's own patient, named by a versioned reference, is the leg's
// subject and is not named again: a version suffix names the same
// patient, never a phantom other one.
func TestRequestNamedPatients_OwnVersionedReferenceNamesNoOne(t *testing.T) {
	req := []byte(`{"resourceType":"Bundle","entry":[
	 {"resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR-COVERED/_history/2"}}},
	 {"resource":{"resourceType":"Coverage","beneficiary":{"reference":"https://ehr.example/fhir/Patient/MBR-COVERED/_history/3"}}}
	]}`)
	// A CRD request names its patient by the hook's patientId; its draft
	// order and coverage may name it by versioned references.
	crd := []byte(`{"hook":"order-select","context":{"patientId":"MBR-COVERED","draftOrders":{"resourceType":"Bundle","entry":[
	 {"resource":{"resourceType":"ServiceRequest","id":"sr-1","status":"draft","intent":"order","subject":{"reference":"Patient/MBR-COVERED/_history/2"}}}]}},
	 "prefetch":{"coverage":{"resourceType":"Bundle","type":"searchset","entry":[{"resource":{"resourceType":"Coverage","id":"cov-1","beneficiary":{"reference":"https://ehr.example/fhir/Patient/MBR-COVERED/_history/3"}}}]}}}`)
	for leg, body := range map[string][]byte{"pas-claim": req, "pas-claim-update": req, "pas-claim-inquire": req, "crd-order-select": crd} {
		t.Run(leg, func(t *testing.T) {
			g, _, sor, omitted := involvedGateway(t, true)
			if got := g.requestNamedPatients(context.Background(), leg, "corr-1", body, heldPCI(t, "MBR-COVERED")); len(got) != 0 {
				t.Fatalf("named %v, want no one", got)
			}
			if len(*omitted) != 0 {
				t.Fatalf("left out %v, want nothing", *omitted)
			}
			// On PAS submit and update the subject's own reference is the
			// subject by the request's structure (Claim.patient), with no read.
			if sor.count() == 0 && leg != "pas-claim" && leg != "pas-claim-update" {
				t.Fatal("no system-of-record read: the row proves nothing")
			}
		})
	}
}

// A member that cannot be identified is left out, with the reason, and the
// others are still named.
func TestRequestNamedPatients_LeavesOutWhatCannotBeIdentified(t *testing.T) {
	t.Parallel()
	t.Run("system of record unavailable", func(t *testing.T) {
		g, _, _, omitted := involvedGateway(t, true)
		g.cfg.SoR = unreadableSoR{newPrefetchSoR()}
		if got := g.requestNamedPatients(context.Background(), "pas-claim", "corr-1", involvedRequest(), "pci:subject"); got != nil {
			t.Fatalf("named %v, want none", got)
		}
		// Four: the subject's own name (Claim.patient) is the subject by the
		// request's structure, with no read.
		if want := []string{involvedOmitUnreadable, involvedOmitUnreadable, involvedOmitUnreadable, involvedOmitUnreadable}; !slices.Equal(*omitted, want) {
			t.Fatalf("omitted %v, want %v", *omitted, want)
		}
	})
	t.Run("a member whose number a Coverage's party carries", func(t *testing.T) {
		g, _, _, omitted := involvedGateway(t, true)
		payload := []byte(`{"resourceType":"Bundle","entry":[
		 {"resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR-COVERED"},"subject":{"reference":"Patient/eFAM"}}},
		 {"resource":{"resourceType":"Coverage","beneficiary":{"reference":"Patient/eFAM"},"subscriber":{"reference":"Patient/parent-x"}}},
		 {"resource":{"resourceType":"Patient","id":"parent-x","identifier":[{"system":"` + shnsdk.MemberSystem + `","value":"eFAM"}],"birthDate":"1970-01-01","name":[{"family":"Parentname"}]}}
		]}`)
		// The member whose number the party carries cannot be identified,
		// and the party itself, which the system does not hold, is not named
		// on PAS under an identifier derived from its demographics: both are
		// left out and counted, never named under another person's identity.
		got := g.requestNamedPatients(context.Background(), "pas-claim", "corr-1", payload, heldPCI(t, "MBR-COVERED"))
		if got != nil {
			t.Fatalf("named %v, want no one", got)
		}
		if !slices.Equal(*omitted, []string{involvedOmitUnknown, involvedOmitUnknown}) {
			t.Fatalf("omitted %v, want the member and the party, unknown", *omitted)
		}
	})
	t.Run("a dependent's Coverage naming the parent", func(t *testing.T) {
		g, _, _, omitted := involvedGateway(t, true)
		payload := []byte(`{"resourceType":"Bundle","entry":[
		 {"resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR-COVERED"}}},
		 {"resource":{"resourceType":"Coverage","beneficiary":{"reference":"Patient/MBR-COVERED"},"subscriber":{"reference":"Patient/parent-x"}}},
		 {"resource":{"resourceType":"Patient","id":"parent-x","birthDate":"1970-01-01","name":[{"family":"Parentname"}]}}
		]}`)
		// The subscriber element names no member; the parent's Patient, which
		// the system does not hold, is not named on PAS under an identifier
		// derived from its demographics: left out and counted.
		got := g.requestNamedPatients(context.Background(), "pas-claim", "corr-1", payload, heldPCI(t, "MBR-COVERED"))
		if got != nil || !slices.Equal(*omitted, []string{involvedOmitUnknown}) {
			t.Fatalf("named %v, omitted %v; want no one, the parent counted unknown", got, *omitted)
		}
	})
	t.Run("known members required", func(t *testing.T) {
		g, _, _, omitted := involvedGateway(t, true)
		g.cfg.RequireKnownMembers = true
		got := g.requestNamedPatients(context.Background(), "pas-claim", "corr-1", involvedRequest(), heldPCI(t, "MBR-COVERED"))
		pcis := []string{}
		for _, p := range got {
			pcis = append(pcis, p.pci)
		}
		want := []string{heldPCI(t, "MBR-OX"), heldPCI(t, "MBR-PAYERB")}
		slices.Sort(pcis)
		slices.Sort(want)
		if !slices.Equal(pcis, want) {
			t.Fatalf("named %v, want only the held MBR-OX and MBR-PAYERB (by its versioned reference)", got)
		}
		if !slices.Equal(*omitted, []string{involvedOmitUnknown, involvedOmitUnknown}) {
			t.Fatalf("omitted %v, want two unknown members", *omitted)
		}
	})
	t.Run("more members than are read", func(t *testing.T) {
		g, _, sor, omitted := involvedGateway(t, true)
		var entries []string
		for i := range maxInvolvedMembers + 3 {
			entries = append(entries, fmt.Sprintf(`{"resource":{"resourceType":"Patient","id":"m%03d","birthDate":"1970-01-01","name":[{"family":"Member"}]}}`, i))
		}
		payload := []byte(`{"resourceType":"Bundle","entry":[` + joinComma(entries) + `]}`)
		// Only maxInvolvedMembers are read; the rest are overflow (and, not
		// held, those read are unknown).
		got := g.requestNamedPatients(context.Background(), "crd-order-select", "corr-1", payload, "pci:subject")
		if len(got) != 0 || sor.count() != maxInvolvedMembers {
			t.Fatalf("named %d after %d reads, want none after %d", len(got), sor.count(), maxInvolvedMembers)
		}
		if len(*omitted) != maxInvolvedMembers+3 || !slices.Equal((*omitted)[:3], []string{involvedOmitOverflow, involvedOmitOverflow, involvedOmitOverflow}) {
			t.Fatalf("omitted %v, want three overflows then %d unknown", *omitted, maxInvolvedMembers)
		}
	})
}

func joinComma(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += ","
		}
		out += v
	}
	return out
}

// Each named patient gets a token bound to the leg with its involvement. The
// leg's own patient and repeats are dropped and the rest ordered; a refused,
// failed or unlabelled token leaves its patient out, never the leg.
func TestInvolvedList_MintsBoundTokensAndLeavesOutWhatFails(t *testing.T) {
	g, authz, _, omitted := involvedGateway(t, true)
	authz.refuse["pci:refused"], authz.fail["pci:failed"], authz.unlabelled["pci:unlabelled"] = true, true, true
	entries := []involvedPatient{
		{pci: "pci:b", involvement: shnsdk.InvolvementRequestNamed},
		{pci: "pci:subject", involvement: shnsdk.InvolvementRequestNamed},
		{pci: "pci:refused", involvement: shnsdk.InvolvementRequestNamed},
		{pci: "pci:a", involvement: shnsdk.InvolvementRequestNamed},
		{pci: "pci:failed", involvement: shnsdk.InvolvementRequestNamed},
		{pci: "pci:b", involvement: shnsdk.InvolvementRequestNamed},
		{pci: "pci:unlabelled", involvement: shnsdk.InvolvementRequestNamed},
	}
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	encoded := g.involvedList(r, "originate", "pas-claim", "provider-tpo", "pas-submit", "corr-1", "hash-1", "pci:subject", entries)
	list, err := shnsdk.DecodeInvolved(encoded)
	if err != nil {
		t.Fatal(err)
	}
	var subjects []string
	for _, e := range list {
		var tok shnsdk.Token
		if err := json.Unmarshal([]byte(e.Token), &tok); err != nil {
			t.Fatal(err)
		}
		if tok.Frame != "provider-tpo" || tok.Operation != "pas-submit" || tok.CorrelationID != "corr-1" || tok.PayloadHash != "hash-1" || tok.Involvement != e.Involvement || e.Involvement != shnsdk.InvolvementRequestNamed {
			t.Fatalf("token not bound to the leg: %+v (entry %q)", tok, e.Involvement)
		}
		subjects = append(subjects, tok.Subject)
	}
	if !slices.Equal(subjects, []string{"pci:a", "pci:b"}) {
		t.Fatalf("listed %v, want pci:a then pci:b", subjects)
	}
	slices.Sort(*omitted)
	if want := []string{involvedOmitFailed, involvedOmitRefused, involvedOmitUnlabelled}; !slices.Equal(*omitted, want) {
		t.Fatalf("omitted %v, want %v", *omitted, want)
	}
	if n := len(authz.calls()); n != 5 {
		t.Fatalf("%d authorize calls, want one per distinct other patient (5)", n)
	}
}

// A token the Framework mints for an involved patient is verified before it
// joins the list, one binding at a time: one that does not verify for this leg
// and patient leaves its patient out as a failed authorization, and the token
// metric says failed. The Hub binds no subject, so a token for another patient
// is caught only here. The leg's other patient stays listed: nothing here
// refuses the leg.
func TestInvolvedList_LeavesOutATokenThatDoesNotVerify(t *testing.T) {
	t.Parallel()
	other := ed25519.NewKeyFromSeed(append(make([]byte, ed25519.SeedSize-1), 1))
	for _, row := range []struct {
		name   string
		change func(*shnsdk.Token)
		resign ed25519.PrivateKey
	}{
		{"signed by another key", func(*shnsdk.Token) {}, other},
		{"for another leg", func(k *shnsdk.Token) { k.CorrelationID = "another-leg" }, nil},
		{"for another payload", func(k *shnsdk.Token) { k.PayloadHash = "another-hash" }, nil},
		{"with no payload hash", func(k *shnsdk.Token) { k.PayloadHash = "" }, nil},
		{"for another patient", func(k *shnsdk.Token) { k.Subject = "pci:another" }, nil},
		{"for another holder", func(k *shnsdk.Token) { k.Holder = "payer" }, nil},
		{"for another operation", func(k *shnsdk.Token) { k.Operation = "pas-update" }, nil},
		{"for another frame", func(k *shnsdk.Token) { k.Frame = "payer-coverage" }, nil},
		{"expired", func(k *shnsdk.Token) { k.Expiry = fakeAuthzNow.Add(-time.Second) }, nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			g, authz, _, omitted := involvedGateway(t, true)
			var outcomes []string
			var mu sync.Mutex
			g.cfg.TokenMetric = func(outcome string, _ time.Duration) {
				mu.Lock()
				defer mu.Unlock()
				outcomes = append(outcomes, outcome)
			}
			authz.tamper = map[string]func(*shnsdk.Token){"pci:bad": row.change}
			if row.resign != nil {
				authz.signFor = map[string]ed25519.PrivateKey{"pci:bad": row.resign}
			}
			entries := []involvedPatient{
				{pci: "pci:bad", involvement: shnsdk.InvolvementRequestNamed},
				{pci: "pci:good", involvement: shnsdk.InvolvementRequestNamed},
			}
			r := httptest.NewRequest(http.MethodPost, "/", nil)
			encoded := g.involvedList(r, "originate", "pas-claim", "provider-tpo", "pas-submit", "corr-1", "hash-1", "pci:subject", entries)
			list, err := shnsdk.DecodeInvolved(encoded)
			if err != nil {
				t.Fatal(err)
			}
			if len(list) != 1 {
				t.Fatalf("listed %d, want only the patient whose token verifies", len(list))
			}
			var tok shnsdk.Token
			if err := json.Unmarshal([]byte(list[0].Token), &tok); err != nil {
				t.Fatal(err)
			}
			if tok.Subject != "pci:good" {
				t.Fatalf("listed %q, want pci:good", tok.Subject)
			}
			if !slices.Equal(*omitted, []string{involvedOmitFailed}) {
				t.Fatalf("omitted %v, want %s", *omitted, involvedOmitFailed)
			}
			slices.Sort(outcomes)
			if !slices.Equal(outcomes, []string{TokenFailed, TokenOK}) {
				t.Fatalf("token outcomes %v, want one failed and one ok", outcomes)
			}
		})
	}
}

// A token minted with another involvement than the one asked for keeps its own
// reason: it is not verified, so the token metric says ok, and it never lists.
func TestInvolvedList_AnotherInvolvementKeepsItsOwnReason(t *testing.T) {
	g, authz, _, omitted := involvedGateway(t, true)
	var outcomes []string
	g.cfg.TokenMetric = func(outcome string, _ time.Duration) { outcomes = append(outcomes, outcome) }
	authz.tamper = map[string]func(*shnsdk.Token){"pci:other": func(k *shnsdk.Token) { k.Involvement = shnsdk.InvolvementPayerHeld }}
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	encoded := g.involvedList(r, "originate", "pas-claim", "provider-tpo", "pas-submit", "corr-1", "hash-1", "pci:subject",
		[]involvedPatient{{pci: "pci:other", involvement: shnsdk.InvolvementRequestNamed}})
	if encoded != "" || !slices.Equal(*omitted, []string{involvedOmitUnlabelled}) || !slices.Equal(outcomes, []string{TokenOK}) {
		t.Fatalf("list %q, omitted %v, token outcomes %v", encoded, *omitted, outcomes)
	}
}

// A token that does not verify is a failed authorization even when the budget
// ends as it is read: the docs' reason for it, and what the token metric says.
func TestMintInvolved_AnUnverifiedTokenAsTheBudgetEndsIsNoBudgetOmission(t *testing.T) {
	g, _, _, _ := involvedGateway(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tok := signTestToken(shnsdk.Token{Frame: "provider-tpo", Operation: "pas-submit", Subject: "pci:another", CorrelationID: "corr-1", PayloadHash: "hash-1",
		Holder: "provider", Involvement: shnsdk.InvolvementRequestNamed, Expiry: fakeAuthzNow.Add(time.Hour)}, fakeAuthzKey)
	answer, err := json.Marshal(authorizeResp{Token: &tok})
	if err != nil {
		t.Fatal(err)
	}
	g.cfg.AuthzClient = &http.Client{Transport: certRoundTrip(func(*http.Request) (*http.Response, error) {
		cancel()
		return tokenAnswer(http.StatusOK, string(answer))(nil)
	})}
	r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
	_, reason := g.mintInvolved(r, "provider-tpo", "pas-submit", "corr-1", "hash-1",
		involvedPatient{pci: "pci:bad", involvement: shnsdk.InvolvementRequestNamed})
	if reason != involvedOmitFailed || ctx.Err() == nil {
		t.Fatalf("reason %q (context %v), want %s", reason, ctx.Err(), involvedOmitFailed)
	}
}

// The answer side's list reaches the record through the context its budget
// runs in, as the request side's does: the payer's own binding left out of an
// answer is on the payer's record for the call.
func TestInvolvedForAnswer_AnOmissionIsOnTheRecord(t *testing.T) {
	g, authz, _, _ := involvedGateway(t, true)
	authz.tamper = map[string]func(*shnsdk.Token){"pci:held": func(k *shnsdk.Token) { k.Subject = "pci:another" }}
	x := &exchangeRecorder{}
	c := &involvedCollector{held: map[string]bool{}}
	c.bindingRead("pci:held", true, true, nil)
	c.differs("pci:held")
	ctx := context.WithValue(context.WithValue(context.Background(), exchangeRecorderKey{}, x), involvedCollectorKey{}, c)
	r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
	if got := g.involvedForAnswer(r, "pas-claim", "payer-tpo", "pas-respond", "corr-1", "hash-1", "pci:subject"); got != "" {
		t.Fatalf("listed %q", got)
	}
	if !maps.Equal(x.rec.InvolvedOmitted, map[string]int{involvedOmitFailed: 1}) {
		t.Fatalf("record %v, want one %s", x.rec.InvolvedOmitted, involvedOmitFailed)
	}
}

// A patient left out of an involved list has no record of the exchange under
// it, so that is never silent: every reason reaches the call's record, the
// observer event and the metric, and a call that left no one out says nothing.
func TestOmitInvolved_EveryReasonReachesTheRecordTheEventAndTheMetric(t *testing.T) {
	g, _, _, omitted := involvedGateway(t, true)
	var events []ObserverEvent
	g.cfg.Observer = func(e ObserverEvent) { events = append(events, e) }
	x := &exchangeRecorder{}
	ctx := context.WithValue(context.Background(), exchangeRecorderKey{}, x)
	want := map[string]int{}
	for _, reason := range InvolvedOmitReasons {
		g.omitInvolved(ctx, "originate", "pas-claim", "corr-1", reason)
		want[reason] = 1
	}
	g.omitInvolved(ctx, "originate", "pas-claim", "corr-1", involvedOmitFailed)
	want[involvedOmitFailed] = 2
	if !maps.Equal(x.rec.InvolvedOmitted, want) {
		t.Fatalf("record %v, want %v", x.rec.InvolvedOmitted, want)
	}
	if len(*omitted) != len(InvolvedOmitReasons)+1 || len(events) != len(*omitted) {
		t.Fatalf("metric %v, events %d, want one of each per patient", *omitted, len(events))
	}
	for i, e := range events {
		if e.Kind != InvolvedOmittedEvent || e.Detail != (*omitted)[i] {
			t.Fatalf("event %+v, want %s for %q", e, InvolvedOmittedEvent, (*omitted)[i])
		}
	}
	none := &exchangeRecorder{}
	g.involvedList(httptest.NewRequest(http.MethodPost, "/", nil).WithContext(context.WithValue(context.Background(), exchangeRecorderKey{}, none)),
		"originate", "pas-claim", "provider-tpo", "pas-submit", "corr-1", "hash-1", "pci:subject",
		[]involvedPatient{{pci: "pci:a", involvement: shnsdk.InvolvementRequestNamed}})
	if none.rec.InvolvedOmitted != nil {
		t.Fatalf("a call that left no one out recorded %v", none.rec.InvolvedOmitted)
	}
}

// A token that does not verify reaches the call's record through the list that
// left its patient out, and a reason outside the closed list reads other.
func TestInvolvedList_AnUnverifiedTokenIsOnTheRecord(t *testing.T) {
	g, authz, _, _ := involvedGateway(t, true)
	authz.tamper = map[string]func(*shnsdk.Token){"pci:bad": func(k *shnsdk.Token) { k.Subject = "pci:another" }}
	x := &exchangeRecorder{}
	r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(context.WithValue(context.Background(), exchangeRecorderKey{}, x))
	g.involvedList(r, "originate", "pas-claim", "provider-tpo", "pas-submit", "corr-1", "hash-1", "pci:subject",
		[]involvedPatient{{pci: "pci:bad", involvement: shnsdk.InvolvementRequestNamed}})
	if !maps.Equal(x.rec.InvolvedOmitted, map[string]int{involvedOmitFailed: 1}) {
		t.Fatalf("record %v, want one %s", x.rec.InvolvedOmitted, involvedOmitFailed)
	}
	x.involvedOmitted("not-a-reason")
	if x.rec.InvolvedOmitted[ExchangeOther] != 1 {
		t.Fatalf("record %v: a reason outside the list must read %s", x.rec.InvolvedOmitted, ExchangeOther)
	}
}

// Past the Hub's limit the rest are left out, and no token is requested for them.
func TestInvolvedList_LeavesOutPastTheHubsLimit(t *testing.T) {
	g, authz, _, omitted := involvedGateway(t, true)
	var entries []involvedPatient
	for i := range maxInvolved + 2 {
		entries = append(entries, involvedPatient{pci: fmt.Sprintf("pci:%02d", i), involvement: shnsdk.InvolvementRequestNamed})
	}
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	list, err := shnsdk.DecodeInvolved(g.involvedList(r, "originate", "pas-claim", "provider-tpo", "pas-submit", "corr-1", "hash-1", "pci:subject", entries))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != maxInvolved || len(authz.calls()) != maxInvolved {
		t.Fatalf("listed %d after %d authorize calls, want %d each", len(list), len(authz.calls()), maxInvolved)
	}
	if !slices.Equal(*omitted, []string{involvedOmitOverflow, involvedOmitOverflow}) {
		t.Fatalf("omitted %v, want two overflows", *omitted)
	}
}

// The payer's own binding is named only when it differs from the leg token's
// patient: payer-held when its system of record holds the member, else
// payer-derived. With the Hub not reading the list there is no collector.
func TestInvolvedCollector_NamesADifferingPayerBinding(t *testing.T) {
	g, _, _, _ := involvedGateway(t, true)
	ctx := g.withInvolvedCollector(context.Background(), "pas-claim")
	if _, status, msg := g.bindInboundSubject(ctx, "MBR-COVERED", nil); status != 0 {
		t.Fatalf("bind: %d %s", status, msg)
	}
	if _, status, msg := g.bindInboundSubject(ctx, "eSTRANGER", nil); status != 0 {
		t.Fatalf("bind: %d %s", status, msg)
	}
	held, derived := heldPCI(t, "MBR-COVERED"), derivedPCI("eSTRANGER", "", "")
	g.noteSubjectBinding(ctx, "pas-claim", "corr-1", held, held) // agrees: not named
	g.noteSubjectBinding(ctx, "pas-claim", "corr-1", "pci:token", held)
	g.noteSubjectBinding(ctx, "pas-claim", "corr-1", "pci:token", derived)
	want := []involvedPatient{{pci: held, involvement: shnsdk.InvolvementPayerHeld}, {pci: derived, involvement: shnsdk.InvolvementPayerDerived}}
	if got := involvedCollectorFrom(ctx).list(); !slices.Equal(got, want) {
		t.Fatalf("collected %v, want %v", got, want)
	}

	off, _, _, _ := involvedGateway(t, false)
	ctx = off.withInvolvedCollector(context.Background(), "pas-claim")
	if involvedCollectorFrom(ctx) != nil {
		t.Fatal("no collector when the Hub does not read the list")
	}
	if involvedCollectorFrom(g.withInvolvedCollector(context.Background(), "coverage-eligibility")) == nil {
		t.Fatal("no collector on eligibility, whose answer names the payer's binding")
	}
	if involvedCollectorFrom(g.withInvolvedCollector(context.Background(), "federated-query")) != nil {
		t.Fatal("a collector on a leg whose answer names no payer binding")
	}
	off.noteSubjectBinding(ctx, "pas-claim", "corr-1", "pci:token", held) // nil-safe
}

// hangingSoR is a system of record whose member read for hang answers only
// once its caller gives up.
type hangingSoR struct {
	*prefetchSoR
	hang string
}

func (h hangingSoR) ResolvePatientContext(ctx context.Context, member string) (string, Demo, bool, error) {
	if member == h.hang {
		<-ctx.Done()
		return "", Demo{}, false, ctx.Err()
	}
	return h.prefetchSoR.ResolvePatientContext(ctx, member)
}

// A system of record that does not answer holds the leg only as long as the
// budget: the pass returns when it runs out, and every member it had not
// named is left out for the budget.
func TestInvolvedForRequest_SlowSystemOfRecordStopsAtTheBudget(t *testing.T) {
	g, authz, _, omitted := involvedGateway(t, true)
	g.cfg.SoR = hangingSoR{prefetchSoR: newPrefetchSoR(), hang: "a-slow"}
	g.cfg.InvolvedBudget = 50 * time.Millisecond
	// The two members are other patients the request names (the operative
	// Claim's patient is the subject by the request's structure, with no read).
	payload := []byte(`{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"Claim","patient":{"reference":"Patient/s-subject"}}},{"resource":{"resourceType":"Observation","subject":{"reference":"Patient/a-slow"}}},{"resource":{"resourceType":"Observation","subject":{"reference":"Patient/b-after"}}}]}`)
	start := time.Now()
	got := g.involvedForRequest(context.Background(), httptest.NewRequest(http.MethodPost, "/", nil), "pas-claim", "provider-tpo", "pas-submit", "corr-1", "hash-1", payload, "pci:subject")
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("the pass held the leg %s, past its 50ms budget", elapsed)
	}
	if got != "" || len(authz.calls()) != 0 {
		t.Fatalf("list %q after %d authorize calls, want none", got, len(authz.calls()))
	}
	if !slices.Equal(*omitted, []string{involvedOmitBudget, involvedOmitBudget}) {
		t.Fatalf("omitted %v, want both members left out for the budget", *omitted)
	}
}

// An Authorization Framework that does not answer for one patient costs only
// that patient: the others are minted, at most involvedConcurrency at a time,
// and the pass returns when the budget runs out.
func TestInvolvedList_SlowAuthorizationStopsAtTheBudget(t *testing.T) {
	g, authz, _, omitted := involvedGateway(t, true)
	authz.hang["pci:03"] = true
	var entries []involvedPatient
	for i := range 8 {
		entries = append(entries, involvedPatient{pci: fmt.Sprintf("pci:%02d", i), involvement: shnsdk.InvolvementRequestNamed})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	list, err := shnsdk.DecodeInvolved(g.involvedList(httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), "originate", "pas-claim", "provider-tpo", "pas-submit", "corr-1", "hash-1", "pci:subject", entries))
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("the pass held the leg %s, past its budget", elapsed)
	}
	if len(list) != 7 || !slices.Equal(*omitted, []string{involvedOmitBudget}) {
		t.Fatalf("listed %d, omitted %v; want 7 listed and the hanging one left out for the budget", len(list), *omitted)
	}
	authz.mu.Lock()
	defer authz.mu.Unlock()
	if authz.maxInFlight > involvedConcurrency {
		t.Fatalf("%d token requests at once, want at most %d", authz.maxInFlight, involvedConcurrency)
	}
}

// partyNamingRequest is a dependent's request whose Coverage's contained party,
// the parent, links to another member the system of record holds (MBR-OX).
func partyNamingRequest() []byte {
	return []byte(`{"resourceType":"Bundle","entry":[
	 {"resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR-COVERED"},"insurance":[{"coverage":{"reference":"urn:uuid:cov"}}]}},
	 {"resource":{"resourceType":"Patient","id":"MBR-COVERED"}},
	 {"fullUrl":"urn:uuid:cov","resource":{"resourceType":"Coverage","id":"cov","contained":[{"resourceType":"Patient","id":"parent","name":[{"family":"Parent"}],
	   "link":[{"other":{"reference":"Patient/MBR-OX"},"type":"seealso"}]}],
	  "subscriber":{"reference":"#parent"},"beneficiary":{"reference":"Patient/MBR-COVERED"}}}
	]}`)
}

// A patient that only a Coverage's party names is involved in the leg like any
// other patient the request names: it is listed, with a token bound to the
// leg, and the party itself is not. When the Authorization Framework refuses
// that patient's token, the patient is left out with the refusal recorded and
// the list still goes, as for any involved patient: the list is recording
// only. (The rows at each conformance level are
// TestLevelPASIngress_APatientAPartyNamesIsInvolved.)
func TestInvolvedList_APatientACoveragesPartyNamesIsInvolved(t *testing.T) {
	other := heldPCI(t, "MBR-OX")
	t.Run("listed", func(t *testing.T) {
		g, _, _, omitted := involvedGateway(t, true)
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		encoded := g.involvedForRequest(context.Background(), r, "pas-claim", "provider-tpo", "pas-submit", "corr-1", "hash-1", partyNamingRequest(), heldPCI(t, "MBR-COVERED"))
		if got := involvedSubjects(t, encoded); !slices.Equal(got, []string{other}) {
			t.Fatalf("listed %v, want only the patient the party names (%s)", got, other)
		}
		if len(*omitted) != 0 {
			t.Fatalf("omitted %v, want none", *omitted)
		}
	})
	t.Run("refused", func(t *testing.T) {
		g, authz, _, omitted := involvedGateway(t, true)
		authz.refuse[other] = true
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		encoded := g.involvedForRequest(context.Background(), r, "pas-claim", "provider-tpo", "pas-submit", "corr-1", "hash-1", partyNamingRequest(), heldPCI(t, "MBR-COVERED"))
		if got := involvedSubjects(t, encoded); len(got) != 0 {
			t.Fatalf("listed %v, want the refused patient left out", got)
		}
		if !slices.Equal(*omitted, []string{involvedOmitRefused}) {
			t.Fatalf("omitted %v, want the refusal recorded", *omitted)
		}
		if !slices.ContainsFunc(authz.calls(), func(c authorizeReq) bool { return c.SubjectPCI == other }) {
			t.Fatal("the Authorization Framework was never asked about the patient the party names")
		}
	})
}

// involvedSubjects is the subject of each token an encoded involved list
// carries, in order; none for an empty list.
func involvedSubjects(t *testing.T, encoded string) []string {
	t.Helper()
	list, err := shnsdk.DecodeInvolved(encoded)
	if err != nil {
		t.Fatal(err)
	}
	var subjects []string
	for _, e := range list {
		var tok shnsdk.Token
		if err := json.Unmarshal([]byte(e.Token), &tok); err != nil {
			t.Fatal(err)
		}
		subjects = append(subjects, tok.Subject)
	}
	return subjects
}
