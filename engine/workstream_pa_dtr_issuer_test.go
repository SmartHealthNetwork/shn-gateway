//go:build !shn_coreonly

package engine

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
)

// The record of which payer issued each questionnaire canonical a provider's
// gateway carried, and the plain $next-question round it routes.

const (
	issuerQ   = "https://payer.example/fhir/Questionnaire/home-oxygen"
	issuerLib = "https://payer.example/fhir/Library/home-oxygen-cql"
	issuerVS  = "https://payer.example/fhir/ValueSet/oxygen-devices"
)

var issuerT0 = time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC)

func mustRecordIssuer(t *testing.T, s DTRIssuerStore, k DTRIssuerKey, rec DTRIssuerRecord) {
	t.Helper()
	if err := s.RecordDTRIssuers([]DTRIssuerKey{k}, rec); err != nil {
		t.Fatalf("RecordDTRIssuer(%+v): %v", k, err)
	}
}

func wantIssuer(t *testing.T, s DTRIssuerStore, k DTRIssuerKey, want DTRIssuerLookup, wantRec DTRIssuerRecord) {
	t.Helper()
	rec, look, err := s.LookupDTRIssuer(k)
	if err != nil || look != want || rec != wantRec {
		t.Fatalf("LookupDTRIssuer(%+v) = %+v, %v, %v; want %+v, %v, nil", k, rec, look, err, wantRec, want)
	}
}

// The record's contract, in memory (the durable store answers the same rows:
// pgstore's parity and dtrissuer rows). A canonical is found with its payer and
// line; the same payer again takes the new line and refreshes the record;
// another payer conflicts it, its first record never returned and never
// overwritten, and a conflicted canonical stays conflicted; two versions of one
// url are two keys.
func TestDTRIssuerRecord_Contract(t *testing.T) {
	now := issuerT0
	s := NewMemDTRIssuers()
	s.now = func() time.Time { return now }
	k := DTRIssuerKey{URL: issuerQ, Version: "1.0"}
	a22 := DTRIssuerRecord{Payer: "payer-a", Line: "2.2"}

	wantIssuer(t, s, k, DTRIssuerNone, DTRIssuerRecord{})
	mustRecordIssuer(t, s, k, a22)
	wantIssuer(t, s, k, DTRIssuerFound, a22)
	wantIssuer(t, s, DTRIssuerKey{URL: issuerQ}, DTRIssuerNone, DTRIssuerRecord{})
	wantIssuer(t, s, DTRIssuerKey{URL: issuerQ, Version: "2.0"}, DTRIssuerNone, DTRIssuerRecord{})

	a21 := DTRIssuerRecord{Payer: "payer-a", Line: "2.1"}
	mustRecordIssuer(t, s, k, a21)
	wantIssuer(t, s, k, DTRIssuerFound, a21)

	mustRecordIssuer(t, s, k, DTRIssuerRecord{Payer: "payer-b", Line: "2.1"})
	wantIssuer(t, s, k, DTRIssuerConflicted, DTRIssuerRecord{})
	mustRecordIssuer(t, s, k, a21)
	wantIssuer(t, s, k, DTRIssuerConflicted, DTRIssuerRecord{})
	if row := s.rows[k]; row.rec != a21 {
		t.Fatalf("the conflicted row keeps %+v, want its first record %+v", row.rec, a21)
	}
}

// Retention: a record lives DTRIssuerRetention from its last change. The same
// payer's answer refreshes it (a questionnaire in use stays known); past
// retention it reads unknown and is recorded afresh, a conflict included.
func TestDTRIssuerRecord_Retention(t *testing.T) {
	now := issuerT0
	s := NewMemDTRIssuers()
	s.now = func() time.Time { return now }
	k := DTRIssuerKey{URL: issuerQ}
	a := DTRIssuerRecord{Payer: "payer-a", Line: "2.2"}
	mustRecordIssuer(t, s, k, a)
	now = issuerT0.Add(DTRIssuerRetention - time.Second)
	wantIssuer(t, s, k, DTRIssuerFound, a)
	now = issuerT0.Add(DTRIssuerRetention + time.Second)
	wantIssuer(t, s, k, DTRIssuerNone, DTRIssuerRecord{})

	// Refreshed by the same payer at T+100d, it lives to T+100d+retention.
	now = issuerT0
	mustRecordIssuer(t, s, k, a)
	now = issuerT0.Add(100 * 24 * time.Hour)
	mustRecordIssuer(t, s, k, a)
	now = issuerT0.Add(100*24*time.Hour + DTRIssuerRetention - time.Second)
	wantIssuer(t, s, k, DTRIssuerFound, a)

	// A conflicted canonical recorded again keeps its time: retention counts
	// from the conflict, never extended by a later package.
	conflictAt := issuerT0.Add(200 * 24 * time.Hour)
	now = conflictAt
	k2 := DTRIssuerKey{URL: issuerQ, Version: "c"}
	mustRecordIssuer(t, s, k2, a)
	mustRecordIssuer(t, s, k2, DTRIssuerRecord{Payer: "payer-b", Line: "2.2"})
	now = conflictAt.Add(100 * 24 * time.Hour)
	mustRecordIssuer(t, s, k2, a)
	now = conflictAt.Add(DTRIssuerRetention + time.Second)
	wantIssuer(t, s, k2, DTRIssuerNone, DTRIssuerRecord{})

	// A conflict expires too, and the canonical is then recorded afresh.
	now = issuerT0.Add(400 * 24 * time.Hour)
	mustRecordIssuer(t, s, k, a)
	mustRecordIssuer(t, s, k, DTRIssuerRecord{Payer: "payer-b", Line: "2.2"})
	wantIssuer(t, s, k, DTRIssuerConflicted, DTRIssuerRecord{})
	now = now.Add(DTRIssuerRetention + time.Second)
	wantIssuer(t, s, k, DTRIssuerNone, DTRIssuerRecord{})
	b := DTRIssuerRecord{Payer: "payer-b", Line: "2.0"}
	mustRecordIssuer(t, s, k, b)
	wantIssuer(t, s, k, DTRIssuerFound, b)
}

// A key with no url, or over MaxDTRCanonicalBytes, and a record naming no payer
// or no line, are refused by both methods; a key at the bound is kept.
func TestDTRIssuerRecord_InvalidKeysAndRecords(t *testing.T) {
	s := NewMemDTRIssuers()
	a := DTRIssuerRecord{Payer: "payer-a", Line: "2.2"}
	for name, k := range map[string]DTRIssuerKey{
		"no url":               {Version: "1"},
		"one byte too long":    {URL: strings.Repeat("u", MaxDTRCanonicalBytes-1), Version: "12"},
		"a NUL in the url":     {URL: issuerQ + "\x00"},
		"a NUL in the version": {URL: issuerQ, Version: "1\x00"},
	} {
		if err := s.RecordDTRIssuers([]DTRIssuerKey{k}, a); !errors.Is(err, ErrDTRIssuerKey) {
			t.Errorf("%s: Record err = %v, want ErrDTRIssuerKey", name, err)
		}
		if _, look, err := s.LookupDTRIssuer(k); !errors.Is(err, ErrDTRIssuerKey) || look != DTRIssuerNone {
			t.Errorf("%s: Lookup = %v, %v, want none, ErrDTRIssuerKey", name, look, err)
		}
	}
	k := DTRIssuerKey{URL: issuerQ}
	for name, rec := range map[string]DTRIssuerRecord{"no payer": {Line: "2.2"}, "no line": {Payer: "payer-a"}, "a NUL in the payer": {Payer: "payer-a\x00", Line: "2.2"}} {
		if err := s.RecordDTRIssuers([]DTRIssuerKey{k}, rec); !errors.Is(err, ErrDTRIssuerKey) {
			t.Errorf("%s: Record err = %v, want ErrDTRIssuerKey", name, err)
		}
	}
	wantIssuer(t, s, k, DTRIssuerNone, DTRIssuerRecord{})
	atBound := DTRIssuerKey{URL: strings.Repeat("u", MaxDTRCanonicalBytes-1), Version: "1"}
	mustRecordIssuer(t, s, atBound, a)
	wantIssuer(t, s, atBound, DTRIssuerFound, a)
}

// The canonicals a package answer records, read by structure at every line's
// shape: each Questionnaire and ValueSet that is a top-level entry of a
// Bundle, wherever the Parameters around it name it, and the adaptive
// Questionnaire contained in a top-level QuestionnaireResponse. A Library, a
// resource contained anywhere else, any other type and a url that is not a
// string are not read; a version that is not a string reads as none; one canonical
// twice is one; at most MaxDTRIssuersPerAnswer are read.
func TestDTRIssuer_ReadsEachTopLevelCanonical(t *testing.T) {
	entries := []string{
		`{"resourceType":"Questionnaire","url":"` + issuerQ + `","version":"1","contained":[{"resourceType":"Questionnaire","url":"https://payer.example/contained"}]}`,
		`{"resourceType":"Library","url":"` + issuerLib + `"}`,
		`{"resourceType":"ValueSet","url":"` + issuerVS + `","version":7}`,
		`{"resourceType":"Patient","id":"p"}`,
		`{"resourceType":"Questionnaire","url":42}`,
		`{"resourceType":"Questionnaire","url":"` + issuerQ + `","version":"1"}`,
		`{"resourceType":"QuestionnaireResponse","questionnaire":"#a","contained":[` +
			`{"resourceType":"Questionnaire","id":"a","url":"` + issuerQ + `-adaptive"},` +
			`{"resourceType":"ValueSet","id":"v","url":"https://payer.example/contained-vs"}]}`,
	}
	bundle := string(packageOf(entries...))
	// Questionnaires first, then the rest, each in document order.
	want := []DTRIssuerKey{{URL: issuerQ, Version: "1"}, {URL: issuerQ + "-adaptive"}, {URL: issuerVS}}
	for name, body := range map[string]string{
		"a bare Bundle":                     bundle,
		"Parameters naming PackageBundle":   `{"resourceType":"Parameters","parameter":[{"name":"PackageBundle","resource":` + bundle + `}]}`,
		"Parameters naming return":          `{"resourceType":"Parameters","parameter":[{"name":"return","resource":` + bundle + `}]}`,
		"a package part, two bundles apart": `{"resourceType":"Parameters","parameter":[{"name":"PackageBundle","part":[{"name":"bundle","resource":` + bundle + `}]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			d, err := relay.Doc(relay.NewBody([]byte(body), relay.OriginPeerFrame))
			if err != nil {
				t.Fatal(err)
			}
			if got := issuedCanonicals(d); !slices.Equal(got, want) {
				t.Fatalf("read %+v, want %+v", got, want)
			}
		})
	}
	var many []string
	for i := range MaxDTRIssuersPerAnswer + 5 {
		many = append(many, fmt.Sprintf(`{"resourceType":"ValueSet","url":"%s-%d"}`, issuerVS, i))
	}
	d, err := relay.Doc(relay.NewBody(packageOf(many...), relay.OriginPeerFrame))
	if err != nil {
		t.Fatal(err)
	}
	if got := issuedCanonicals(d); len(got) != MaxDTRIssuersPerAnswer {
		t.Fatalf("read %d canonicals, want the bound %d", len(got), MaxDTRIssuersPerAnswer)
	}
	// The bound never drops the Questionnaire for the value sets before it.
	d, err = relay.Doc(relay.NewBody(packageOf(append(many, `{"resourceType":"Questionnaire","url":"`+issuerQ+`"}`)...), relay.OriginPeerFrame))
	if err != nil {
		t.Fatal(err)
	}
	if got := issuedCanonicals(d); len(got) != MaxDTRIssuersPerAnswer || got[0] != (DTRIssuerKey{URL: issuerQ}) {
		t.Fatalf("read %d canonicals starting %+v, want the Questionnaire first", len(got), got[0])
	}
}

// The in-memory record is bounded: at MaxMemDTRIssuerRows a new canonical is
// not recorded (ErrDTRIssuerFull) and reads unknown, while one already
// recorded is still conflicted by another payer's package.
func TestDTRIssuerRecord_TheMemoryRecordIsBounded(t *testing.T) {
	s := NewMemDTRIssuers()
	a := DTRIssuerRecord{Payer: "payer-a", Line: "2.2"}
	keys := make([]DTRIssuerKey, MaxMemDTRIssuerRows)
	for i := range keys {
		keys[i] = DTRIssuerKey{URL: fmt.Sprintf("%s-%d", issuerVS, i)}
	}
	if err := s.RecordDTRIssuers(keys, a); err != nil {
		t.Fatalf("filling to the bound: %v", err)
	}
	over := DTRIssuerKey{URL: issuerQ}
	if err := s.RecordDTRIssuers([]DTRIssuerKey{over, keys[0]}, DTRIssuerRecord{Payer: "payer-b", Line: "2.2"}); !errors.Is(err, ErrDTRIssuerFull) {
		t.Fatalf("past the bound: err = %v, want ErrDTRIssuerFull", err)
	}
	wantIssuer(t, s, over, DTRIssuerNone, DTRIssuerRecord{})
	wantIssuer(t, s, keys[0], DTRIssuerConflicted, DTRIssuerRecord{})

	// Expired rows never hold the bound's slots: full of rows past retention,
	// the record drops them and takes the new canonical.
	now := issuerT0
	aged := NewMemDTRIssuers()
	aged.now = func() time.Time { return now }
	if err := aged.RecordDTRIssuers(keys, a); err != nil {
		t.Fatal(err)
	}
	now = issuerT0.Add(DTRIssuerRetention + time.Second)
	aged.lastPurge = now // the throttled sweep is not due: only the full record's own sweep can free a slot
	if err := aged.RecordDTRIssuers([]DTRIssuerKey{over}, a); err != nil {
		t.Fatalf("a full record of expired rows: %v", err)
	}
	wantIssuer(t, aged, over, DTRIssuerFound, a)
}

// issuerRound is a $next-question round whose contained Questionnaire names
// url (and version, when not empty) and no adaptive address.
func issuerRound(url, version string) []byte {
	v := ""
	if version != "" {
		v = `,"version":"` + version + `"`
	}
	return []byte(`{"resourceType":"QuestionnaireResponse","status":"in-progress",` +
		`"contained":[{"resourceType":"Questionnaire","id":"q","url":"` + url + `"` + v + `,"status":"active"}],` +
		`"questionnaire":"#q","subject":{"reference":"Patient/` + prefetchMember + `"}}`)
}

// failingIssuers is a store whose record cannot be read or written.
type failingIssuers struct{ *MemStore }

var errIssuerStoreDown = errors.New("issuer store down")

func (failingIssuers) RecordDTRIssuers([]DTRIssuerKey, DTRIssuerRecord) error {
	return errIssuerStoreDown
}
func (failingIssuers) LookupDTRIssuer(DTRIssuerKey) (DTRIssuerRecord, DTRIssuerLookup, error) {
	return DTRIssuerRecord{}, DTRIssuerNone, errIssuerStoreDown
}
func (failingIssuers) LookupDTRIssuerURL(string) (DTRIssuerRecord, DTRIssuerLookup, error) {
	return DTRIssuerRecord{}, DTRIssuerNone, errIssuerStoreDown
}

// roundOfCanonicals is a round whose contained Questionnaires name n distinct
// canonicals: issuerQ at version "1", then n-1 others.
func roundOfCanonicals(n int) []byte {
	var b strings.Builder
	for i := range n {
		url := issuerQ
		if i > 0 {
			url = fmt.Sprintf("%s-%d", issuerQ, i)
		}
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"resourceType":"Questionnaire","id":"q%d","url":"%s","version":"1","status":"active"}`, i, url)
	}
	return []byte(`{"resourceType":"QuestionnaireResponse","status":"in-progress","contained":[` + b.String() + `],` +
		`"questionnaire":"#q0","subject":{"reference":"Patient/` + prefetchMember + `"}}`)
}

// countingIssuers is a Store whose issuer record counts its lookups.
type countingIssuers struct {
	*MemStore
	rec     *MemDTRIssuers
	lookups *int
}

func (c countingIssuers) RecordDTRIssuers(keys []DTRIssuerKey, rec DTRIssuerRecord) error {
	return c.rec.RecordDTRIssuers(keys, rec)
}
func (c countingIssuers) LookupDTRIssuer(k DTRIssuerKey) (DTRIssuerRecord, DTRIssuerLookup, error) {
	*c.lookups++
	return c.rec.LookupDTRIssuer(k)
}
func (c countingIssuers) LookupDTRIssuerURL(url string) (DTRIssuerRecord, DTRIssuerLookup, error) {
	*c.lookups++
	return c.rec.LookupDTRIssuerURL(url)
}

// Each canonical a round names is a lookup in the record, a query on a
// database: a round names at most MaxDTRIssuersPerAnswer, as many as a package
// answer records, and is routed at the bound; one naming more is refused with
// none looked up, never routed by the canonicals it happened to name first.
func TestDTRIssuer_ARoundsLookupsAreBounded(t *testing.T) {
	if !strings.Contains(errNextQuestionIssuerTooMany, fmt.Sprintf(" %d ", MaxDTRIssuersPerAnswer)) {
		t.Fatalf("the refusal names a bound other than MaxDTRIssuersPerAnswer (%d): %q", MaxDTRIssuersPerAnswer, errNextQuestionIssuerTooMany)
	}
	for _, row := range []struct {
		n, status, maxLookups int
	}{
		{MaxDTRIssuersPerAnswer, http.StatusOK, MaxDTRIssuersPerAnswer},
		{MaxDTRIssuersPerAnswer + 1, http.StatusUnprocessableEntity, 0},
		{20 * MaxDTRIssuersPerAnswer, http.StatusUnprocessableEntity, 0},
	} {
		t.Run(fmt.Sprint(row.n), func(t *testing.T) {
			env, h, _ := nqExchange(t, EnforcementNone, false)
			env.originator.cfg.IngressBaseURL = "https://provider-gw.example/"
			lookups := 0
			st := countingIssuers{NewMemStore(), NewMemDTRIssuers(), &lookups}
			env.originator.cfg.Store = st
			mustRecordIssuer(t, st, DTRIssuerKey{URL: issuerQ, Version: "1"}, DTRIssuerRecord{Payer: env.payerID, Line: "2.2"})
			rec := nqPost(h, "/Questionnaire/$next-question", roundOfCanonicals(row.n))
			if rec.Code != row.status {
				t.Fatalf("answer %d %s, want %d", rec.Code, rec.Body, row.status)
			}
			if lookups > row.maxLookups {
				t.Fatalf("%d lookups for %d canonicals, want at most %d", lookups, row.n, row.maxLookups)
			}
			if row.status == http.StatusOK {
				if lookups == 0 {
					t.Fatal("routed with no lookup: the fixture did not reach the record")
				}
				forwardedNamingNoAddress(t, env)
				return
			}
			if !strings.Contains(rec.Body.String(), errNextQuestionIssuerTooMany) {
				t.Fatalf("answer %s, want %q", rec.Body, errNextQuestionIssuerTooMany)
			}
			nothingSent(t, env)
		})
	}
}

// A plain round naming no adaptive address is routed by the payer that issued
// its Questionnaire, at every level: forwarded once as a next-question round
// naming no address, so the payer's gateway delivers it at its own DTR base,
// and to a payer whose gateway reads framed DTR operations but not addresses.
// It is refused 422 as routing, with nothing sent, when the record does not
// hold the canonical (another provider's gateway carried it, or this gateway's
// in-memory record was lost to a restart: unknown, never a guess), when two
// payers' packages carried it, when the payer it names is not a registered
// payer, or when it names more canonicals than a package records; 502 as routing when that payer's gateway does not read framed DTR
// operations, as the package route answers; and 503, never read as unknown,
// when the record cannot be read.
func TestDTRIssuer_APlainRoundIsRoutedByItsIssuer(t *testing.T) {
	type row struct {
		setup  func(t *testing.T, env *inProcessExchange)
		body   []byte
		status int
		msg    string
		reason refusalReason
	}
	record := func(recs ...DTRIssuerRecord) func(*testing.T, *inProcessExchange) {
		return func(t *testing.T, env *inProcessExchange) {
			st, ok := env.originator.dtrIssuers()
			if !ok {
				t.Fatal("no record")
			}
			for _, r := range recs {
				if r.Payer == "" {
					r.Payer = env.payerID
				}
				mustRecordIssuer(t, st, DTRIssuerKey{URL: issuerQ, Version: "1"}, r)
			}
		}
	}
	rows := map[string]row{
		"its issuer is recorded": {setup: record(DTRIssuerRecord{Line: "2.2"}), body: issuerRound(issuerQ, "1"), status: http.StatusOK},
		"named as the response's questionnaire": {setup: record(DTRIssuerRecord{Line: "2.2"}),
			body: []byte(`{"resourceType":"QuestionnaireResponse","status":"in-progress","questionnaire":"` + issuerQ + `|1",` +
				`"subject":{"reference":"Patient/` + prefetchMember + `"}}`), status: http.StatusOK},
		"in Parameters":        {setup: record(DTRIssuerRecord{Line: "2.2"}), body: nqParams(issuerRound(issuerQ, "1")), status: http.StatusOK},
		"another version":      {setup: record(DTRIssuerRecord{Line: "2.2"}), body: issuerRound(issuerQ, "2"), status: http.StatusUnprocessableEntity, msg: errNextQuestionNoPayer, reason: reasonNextQuestionNoPayer},
		"not recorded":         {body: issuerRound(issuerQ, "1"), status: http.StatusUnprocessableEntity, msg: errNextQuestionNoPayer, reason: reasonNextQuestionNoPayer},
		"two payers issued it": {setup: record(DTRIssuerRecord{Line: "2.2"}, DTRIssuerRecord{Payer: "payer-other", Line: "2.2"}), body: issuerRound(issuerQ, "1"), status: http.StatusUnprocessableEntity, msg: errNextQuestionIssuerConflicted, reason: reasonNextQuestionIssuerConflicted},
		"its two canonicals name two payers": {setup: func(t *testing.T, env *inProcessExchange) {
			st, _ := env.originator.dtrIssuers()
			mustRecordIssuer(t, st, DTRIssuerKey{URL: issuerQ, Version: "1"}, DTRIssuerRecord{Payer: env.payerID, Line: "2.2"})
			mustRecordIssuer(t, st, DTRIssuerKey{URL: issuerQ}, DTRIssuerRecord{Payer: "payer-other", Line: "2.2"})
		}, body: []byte(`{"resourceType":"QuestionnaireResponse","status":"in-progress","questionnaire":"` + issuerQ + `",` +
			`"contained":[{"resourceType":"Questionnaire","id":"q","url":"` + issuerQ + `","version":"1"}],` +
			`"subject":{"reference":"Patient/` + prefetchMember + `"}}`), status: http.StatusUnprocessableEntity, msg: errNextQuestionIssuerConflicted, reason: reasonNextQuestionIssuerConflicted},
		"another provider's gateway carried it": {setup: func(t *testing.T, env *inProcessExchange) {
			cfg := env.originator.cfg
			cfg.HolderID, cfg.Identity.HolderID, cfg.Store = "provider-two", "provider-two", NewMemStore()
			other := mustNew(t, cfg)
			other.recordDTRIssuers(packageOf(`{"resourceType":"Questionnaire","url":"`+issuerQ+`","version":"1"}`), env.payerID, "2.2")
			if st, _ := other.dtrIssuers(); st == nil {
				t.Fatal("the other provider's gateway has no record")
			} else if _, look, _ := st.LookupDTRIssuer(DTRIssuerKey{URL: issuerQ, Version: "1"}); look != DTRIssuerFound {
				t.Fatal("the other provider's gateway did not record its package")
			}
		}, body: issuerRound(issuerQ, "1"), status: http.StatusUnprocessableEntity, msg: errNextQuestionNoPayer, reason: reasonNextQuestionNoPayer},
		"its two canonicals name one payer at two lines": {setup: func(t *testing.T, env *inProcessExchange) {
			st, _ := env.originator.dtrIssuers()
			mustRecordIssuer(t, st, DTRIssuerKey{URL: issuerQ, Version: "1"}, DTRIssuerRecord{Payer: env.payerID, Line: "2.2"})
			mustRecordIssuer(t, st, DTRIssuerKey{URL: issuerQ}, DTRIssuerRecord{Payer: env.payerID, Line: "2.1"})
		}, body: []byte(`{"resourceType":"QuestionnaireResponse","status":"in-progress","questionnaire":"` + issuerQ + `",` +
			`"contained":[{"resourceType":"Questionnaire","id":"q","url":"` + issuerQ + `","version":"1"}],` +
			`"subject":{"reference":"Patient/` + prefetchMember + `"}}`), status: http.StatusOK},
		"it names more canonicals than a package records": {setup: record(DTRIssuerRecord{Line: "2.2"}), body: roundOfCanonicals(MaxDTRIssuersPerAnswer + 1), status: http.StatusUnprocessableEntity, msg: errNextQuestionIssuerTooMany, reason: reasonNextQuestionIssuerTooMany},
		"its issuer is not a registered payer":            {setup: record(DTRIssuerRecord{Payer: "payer-unregistered", Line: "2.2"}), body: issuerRound(issuerQ, "1"), status: http.StatusUnprocessableEntity, msg: errNextQuestionIssuerNotAPayer, reason: reasonNextQuestionIssuerNotAPayer},
		"its issuer's gateway does not read framed DTR operations": {setup: func(t *testing.T, env *inProcessExchange) {
			record(DTRIssuerRecord{Line: "2.2"})(t, env)
			declareFramedDTR(t, env, false)
		}, body: issuerRound(issuerQ, "1"), status: http.StatusBadGateway, msg: shnsdk.ErrFramedDTRUnsupported.Error(), reason: reasonFramedDTRUnsupported},
		"the record cannot be read": {setup: func(t *testing.T, env *inProcessExchange) {
			env.originator.cfg.Store = failingIssuers{NewMemStore()}
		}, body: issuerRound(issuerQ, "1"), status: http.StatusServiceUnavailable, msg: errDTRIssuerUnavailable.Error()},
	}
	for _, level := range allLevels {
		for name, row := range rows {
			t.Run(fmt.Sprintf("%s/%s", level, name), func(t *testing.T) {
				stores := new([]string)
				env, h, got := nqExchange(t, level, false, func(c *Config) {
					c.StoreErrorMetric = func(s string) { *stores = append(*stores, s) }
				})
				env.originator.cfg.IngressBaseURL = "https://provider-gw.example/"
				if row.setup != nil {
					row.setup(t, env)
				}
				rec := nqPost(h, "/Questionnaire/$next-question", row.body)
				if rec.Code != row.status {
					t.Fatalf("answer %d %s, want %d", rec.Code, rec.Body, row.status)
				}
				if row.status == http.StatusOK {
					forwardedNamingNoAddress(t, env)
					return
				}
				if !strings.Contains(rec.Body.String(), row.msg) {
					t.Fatalf("answer %s, want %q", rec.Body, row.msg)
				}
				nothingSent(t, env)
				if row.reason == "" {
					// The record unreadable: the gateway's own failure, not a
					// refusal, counted against its store.
					if x := got.only(t); x.Outcome != ExchangeOther || x.Rule != "" || x.RefusalReason != "" {
						t.Fatalf("recorded %q %q %q, want the gateway's own failure (other, no rule)", x.Outcome, x.Rule, x.RefusalReason)
					}
					if !slices.Equal(*stores, []string{storeErrDTRIssuer}) {
						t.Fatalf("store errors counted %v, want one %q", *stores, storeErrDTRIssuer)
					}
					return
				}
				if x := got.only(t); x.Rule != RefusalRouting || x.RefusalReason != string(row.reason) {
					t.Fatalf("recorded %q %q, want routing %q", x.Rule, x.RefusalReason, row.reason)
				}
			})
		}
	}
}

// A restart of an in-memory record loses it: the same round that routed by
// its issuer before reads unknown after, refused as routing naming no payer,
// never routed by a guess and never answered as if the record were empty of
// a reason. A provider's gateway with a durable store keeps it (pgstore).
func TestDTRIssuer_AnInMemoryRecordReadsUnknownAfterARestart(t *testing.T) {
	env, h, got := nqExchange(t, EnforcementStrict, false)
	st, _ := env.originator.dtrIssuers()
	mustRecordIssuer(t, st, DTRIssuerKey{URL: issuerQ, Version: "1"}, DTRIssuerRecord{Payer: env.payerID, Line: "2.2"})
	if rec := nqPost(h, "/Questionnaire/$next-question", issuerRound(issuerQ, "1")); rec.Code != http.StatusOK {
		t.Fatalf("before the restart: %d %s", rec.Code, rec.Body)
	}
	got.only(t)
	// The restart: the gateway comes back with a fresh in-memory Store.
	env.originator.cfg.Store = NewMemStore()
	env.originator.fallbackStore.Store(nil)
	env.substrate.mu.Lock()
	env.substrate.sentNames, env.substrate.lastReq = nil, nil
	env.substrate.mu.Unlock()
	rec := nqPost(h, "/Questionnaire/$next-question", issuerRound(issuerQ, "1"))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), errNextQuestionNoPayer) {
		t.Fatalf("after the restart: %d %s, want 422 naming no payer", rec.Code, rec.Body)
	}
	nothingSent(t, env)
	if x := got.only(t); x.Rule != RefusalRouting || x.RefusalReason != string(reasonNextQuestionNoPayer) {
		t.Fatalf("recorded %q %q", x.Rule, x.RefusalReason)
	}
}

// Through the package route: the package answer the provider's gateway carries
// records its Questionnaire's issuer at the line it was carried at, and a later
// plain round naming that Questionnaire, with no adaptive address, is routed
// to that payer. A package answer refused or not carried records nothing.
func TestDTRIssuer_ThePackageRouteRecordsItsIssuer(t *testing.T) {
	env, h, _ := nqExchange(t, EnforcementNone, false)
	g := env.originator
	h2 := http.NewServeMux()
	h2.Handle("/", h)
	h2.HandleFunc("POST /Questionnaire/$questionnaire-package", g.ingressRoute(RouteDTR))
	env.payerReturns(LegResult{Response: testResponse(packageOf(`{"resourceType":"Questionnaire","url":"` + issuerQ + `","version":"1","status":"active"}`)), AnswerStatus: http.StatusOK})
	req := httptest.NewRequest(http.MethodPost, "/Questionnaire/$questionnaire-package", bytes.NewReader(dtrFixture(t, "dtr-package-params-2.0.json")))
	req.Header.Set("Content-Type", "application/fhir+json")
	rec := httptest.NewRecorder()
	h2.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("package: %d %s", rec.Code, rec.Body)
	}
	g.drainObserveChecks()
	st, _ := g.dtrIssuers()
	r, look, err := st.LookupDTRIssuer(DTRIssuerKey{URL: issuerQ, Version: "1"})
	if err != nil || look != DTRIssuerFound || r.Payer != env.payerID || !dtrContractLines()[r.Line] {
		t.Fatalf("recorded %+v, %v, %v; want %s at a pa.dtr line", r, look, err, env.payerID)
	}
	env.substrate.mu.Lock()
	env.substrate.sentNames, env.substrate.lastReq = nil, nil
	env.substrate.mu.Unlock()
	if rec := nqPost(h2, "/Questionnaire/$next-question", issuerRound(issuerQ, "1")); rec.Code != http.StatusOK {
		t.Fatalf("round: %d %s", rec.Code, rec.Body)
	}
	forwardedNamingNoAddress(t, env)
}

// forwardedNamingNoAddress fails unless exactly one frame left the gateway, a
// next-question round with no operationSubpath.
func forwardedNamingNoAddress(t *testing.T, env *inProcessExchange) {
	t.Helper()
	env.substrate.mu.Lock()
	names, req := append([]string(nil), env.substrate.sentNames...), append([]byte(nil), env.substrate.lastReq...)
	env.substrate.mu.Unlock()
	if len(names) != 1 {
		t.Fatalf("frames sent: %v, want the one round", names)
	}
	hdr, _, err := shnsdk.DecodeHTTPFrame(req)
	if err != nil {
		t.Fatalf("the round was not framed: %v", err)
	}
	if hdr.Headers[shnsdk.FrameHeaderOperation] != shnsdk.FrameOperationNextQuestion {
		t.Fatalf("frame headers %v, want a next-question round", hdr.Headers)
	}
	if v, named := hdr.Headers[shnsdk.FrameHeaderOperationSubpath]; named {
		t.Fatalf("the round names the address %q, want none: routed by its issuer it is delivered at the payer's own base", v)
	}
}

// A round routed by its issuer: an address in the payer's answer is re-keyed at
// the line this forward was sealed at, which the payer's gateway tagged it at,
// never the line the record holds from an older package.
func TestDTRIssuer_ARoutedRoundsAnswerIsReKeyedAtItsOwnLine(t *testing.T) {
	env, h, got := nqExchange(t, EnforcementNone, true)
	env.originator.cfg.IngressBaseURL = rekeyIngress + "/"
	st, _ := env.originator.dtrIssuers()
	mustRecordIssuer(t, st, DTRIssuerKey{URL: issuerQ, Version: "1"}, DTRIssuerRecord{Payer: env.payerID, Line: "2.1"})
	// The payer's answer names its own DTR base as the next round's address
	// (a round with no address of its own re-keys only that one).
	answer := `{"resourceType":"QuestionnaireResponse","status":"in-progress","contained":[` +
		adaptiveQ("q", `"valueUrl":"`+rekeyBase+`"`) + `],"questionnaire":"#q","subject":{"reference":"Patient/` + prefetchMember + `"}}`
	env.payerReturns(LegResult{Response: testResponse([]byte(answer)), AnswerStatus: http.StatusOK,
		AddressHeaders: map[string]string{shnsdk.FrameHeaderOperationBase: rekeyBase, shnsdk.FrameHeaderOperationAddressTags: "=" + rekeyTagA}})
	rec := nqPost(h, "/Questionnaire/$next-question", issuerRound(issuerQ, "1"))
	if rec.Code != http.StatusOK {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
	x := got.only(t)
	if x.ContractLine == "" || x.ContractLine == "2.1" {
		t.Fatalf("fixture: the forward was sealed at %q; the row needs a line other than the record's 2.1", x.ContractLine)
	}
	want := `"` + rekeyIngress + "/dtr/payer/payer/" + x.ContractLine + "/" + rekeyTagA + `"`
	if !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("the answer's address is not re-keyed at the forward's line %s: %s", x.ContractLine, rec.Body)
	}
}

// packageThroughTheRoute drives the package route once with the payer
// answering res, and returns the client's answer.
func packageThroughTheRoute(t *testing.T, env *inProcessExchange, res LegResult) *httptest.ResponseRecorder {
	t.Helper()
	g := env.originator
	mux := http.NewServeMux()
	mux.HandleFunc("POST /Questionnaire/$questionnaire-package", g.ingressRoute(RouteDTR))
	env.payerReturns(res)
	req := httptest.NewRequest(http.MethodPost, "/Questionnaire/$questionnaire-package", bytes.NewReader(dtrFixture(t, "dtr-package-params-2.0.json")))
	req.Header.Set("Content-Type", "application/fhir+json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	g.drainObserveChecks()
	return rec
}

var issuerPackage = packageOf(`{"resourceType":"Questionnaire","url":"` + issuerQ + `","version":"1","status":"active"}`)

// A full in-memory record is a bound reached, not a store failure: the package
// is carried and nothing is counted against the store.
func TestDTRIssuer_AFullMemoryRecordIsNotAStoreFailure(t *testing.T) {
	var stores []string
	env, _, _ := nqExchange(t, EnforcementNone, false, func(c *Config) {
		c.StoreErrorMetric = func(s string) { stores = append(stores, s) }
	})
	st, _ := env.originator.dtrIssuers()
	keys := make([]DTRIssuerKey, MaxMemDTRIssuerRows)
	for i := range keys {
		keys[i] = DTRIssuerKey{URL: fmt.Sprintf("%s-%d", issuerVS, i)}
	}
	if err := st.RecordDTRIssuers(keys, DTRIssuerRecord{Payer: env.payerID, Line: "2.2"}); err != nil {
		t.Fatal(err)
	}
	rec := packageThroughTheRoute(t, env, LegResult{Response: testResponse(issuerPackage), AnswerStatus: http.StatusOK})
	if rec.Code != http.StatusOK {
		t.Fatalf("package: %d %s", rec.Code, rec.Body)
	}
	if _, look, _ := st.LookupDTRIssuer(DTRIssuerKey{URL: issuerQ, Version: "1"}); look != DTRIssuerNone {
		t.Fatalf("fixture: the full record took the new canonical (%v)", look)
	}
	if len(stores) != 0 {
		t.Fatalf("a full record counted as a store failure: %v", stores)
	}
}

// A package answer not carried as an answer records nothing: the payer's own
// error, whatever it carries, is relayed and its canonicals are not the
// payer's issue to this provider.
func TestDTRIssuer_APackageErrorRecordsNothing(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusInternalServerError} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			env, _, _ := nqExchange(t, EnforcementNone, false)
			rec := packageThroughTheRoute(t, env, LegResult{Response: testResponse(issuerPackage), AnswerStatus: status})
			if rec.Code == http.StatusOK {
				t.Fatalf("fixture: the payer's %d was answered 200", status)
			}
			st, _ := env.originator.dtrIssuers()
			if _, look, err := st.LookupDTRIssuer(DTRIssuerKey{URL: issuerQ, Version: "1"}); err != nil || look != DTRIssuerNone {
				t.Fatalf("a %d answer recorded its canonical: %v %v", status, look, err)
			}
		})
	}
}

// Recording never changes the answer: with the record failing, the package
// reaches the client exactly as it does with the record working, and the
// failure is counted against the store.
func TestDTRIssuer_AFailedRecordStillCarriesThePackageUnchanged(t *testing.T) {
	ok, _, _ := nqExchange(t, EnforcementNone, false)
	want := packageThroughTheRoute(t, ok, LegResult{Response: testResponse(issuerPackage), AnswerStatus: http.StatusOK})
	var stores []string
	failing, _, _ := nqExchange(t, EnforcementNone, false, func(c *Config) {
		c.Store = failingIssuers{NewMemStore()}
		c.StoreErrorMetric = func(s string) { stores = append(stores, s) }
	})
	got := packageThroughTheRoute(t, failing, LegResult{Response: testResponse(issuerPackage), AnswerStatus: http.StatusOK})
	if want.Code != http.StatusOK || got.Code != want.Code || !bytes.Equal(got.Body.Bytes(), want.Body.Bytes()) {
		t.Fatalf("with the record failing: %d %s; with it working: %d %s", got.Code, got.Body, want.Code, want.Body)
	}
	if !slices.Equal(stores, []string{storeErrDTRIssuer}) {
		t.Fatalf("store errors counted %v, want one %q", stores, storeErrDTRIssuer)
	}
}
