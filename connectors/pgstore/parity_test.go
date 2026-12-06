//go:build !shn_coreonly

package pgstore_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SmartHealthNetwork/shn-gateway/connectors/pgstore"
	engine "github.com/SmartHealthNetwork/shn-gateway/engine"
)

// storeUnderTest is the engine.Store contract both impls satisfy.
type storeUnderTest = engine.Store

func pgStore(t *testing.T) storeUnderTest {
	t.Helper()
	// Skips when SHN_TEST_DATABASE_URL is unset; drops every gw_* table and
	// recreates the schema (one shared table list — see pgstore.gwTables).
	pool := pgstore.TestPool(t)
	s, err := pgstore.NewPgStore(context.Background(), pool, "payer")
	if err != nil {
		t.Fatalf("NewPgStore: %v", err)
	}
	return s
}

// parityChecks runs the Store contract both impls must satisfy identically: a
// mirror that is more permissive than the oracle is hermetic green and live red.
func parityChecks(t *testing.T, s storeUnderTest) {
	t.Helper()
	// auth number
	if _, ok := s.AuthNumber("SR/1"); ok {
		t.Fatal("AuthNumber empty = ok")
	}
	if err := s.StoreAuthNumber("SR/1", "PA-1"); err != nil {
		t.Fatal(err)
	}
	if ref, ok := s.AuthNumber("SR/1"); !ok || ref != "PA-1" {
		t.Fatalf("AuthNumber = %q,%v", ref, ok)
	}
	// ledger
	if ok, _ := s.BeginClaimUpdate("p", "c"); ok {
		t.Fatal("Begin never-pended = true")
	}
	if err := s.RecordPendedClaim("p", "c"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.BeginClaimUpdate("p", "c"); !ok {
		t.Fatal("Begin pended = false")
	}
	if ok, _ := s.BeginClaimUpdate("p", "c"); ok {
		t.Fatal("Begin in-progress = true")
	}
	if err := s.FinalizeClaimUpdate("p", "c"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.BeginClaimUpdate("p", "c"); ok {
		t.Fatal("Begin after finalize = true")
	}
}

func TestParity_Mem(t *testing.T) { parityChecks(t, engine.NewMemStore()) }
func TestParity_Pg(t *testing.T)  { parityChecks(t, pgStore(t)) }

// cdexParityChecks runs the CDex request record's contract (engine.CDexRequestStore)
// that both backends must answer identically. The rows that need the injected
// clock, the table or a second store are in cdexrequest_test.go.
func cdexParityChecks(t *testing.T, s engine.CDexRequestStore) {
	t.Helper()
	k := engine.CDexRequestKey{Counterparty: "payer-a", System: "urn:payer-a:tracking", Value: "trk-1"}
	recA := engine.CDexRequestRecord{Member: "MBR-1", PCI: "pci:one"}
	look := func(k engine.CDexRequestKey, want engine.CDexRequestLookup, wantRec engine.CDexRequestRecord) {
		t.Helper()
		rec, got, err := s.LookupCDexRequest(k)
		if err != nil || got != want || rec != wantRec {
			t.Fatalf("Lookup(%+v) = %+v, %v, %v; want %+v, %v, nil", k, rec, got, err, wantRec, want)
		}
	}
	record := func(k engine.CDexRequestKey, rec engine.CDexRequestRecord) {
		t.Helper()
		if err := s.RecordCDexRequest(k, rec); err != nil {
			t.Fatalf("Record(%+v): %v", k, err)
		}
	}
	look(k, engine.CDexRequestNone, engine.CDexRequestRecord{})
	record(k, recA)
	look(k, engine.CDexRequestFound, recA)
	record(k, recA) // the same record again changes nothing
	look(k, engine.CDexRequestFound, recA)

	other := k
	other.Counterparty = "payer-b"
	look(other, engine.CDexRequestOtherCounterparty, engine.CDexRequestRecord{})
	unrelated := k
	unrelated.Value = "trk-unrelated"
	look(unrelated, engine.CDexRequestNone, engine.CDexRequestRecord{})

	// Another member conflicts; so does the same member with another patient;
	// and a conflicted key stays conflicted whatever is recorded next.
	record(k, engine.CDexRequestRecord{Member: "MBR-2", PCI: "pci:one"})
	look(k, engine.CDexRequestConflicted, engine.CDexRequestRecord{})
	record(k, recA)
	look(k, engine.CDexRequestConflicted, engine.CDexRequestRecord{})
	k2 := k
	k2.Value = "trk-2"
	record(k2, recA)
	record(k2, engine.CDexRequestRecord{Member: "MBR-1", PCI: "pci:other"})
	look(k2, engine.CDexRequestConflicted, engine.CDexRequestRecord{})

	for name, bad := range map[string]engine.CDexRequestKey{
		"no participant":    {System: "urn:sys", Value: "t"},
		"no tracking value": {Counterparty: "payer-a", System: "urn:sys"},
		"one byte too long": {Counterparty: "payer-a", Value: strings.Repeat("v", engine.MaxCDexTrackingBytes+1)},
	} {
		if err := s.RecordCDexRequest(bad, recA); !errors.Is(err, engine.ErrCDexRequestKey) {
			t.Errorf("%s: Record err = %v, want ErrCDexRequestKey", name, err)
		}
		if _, got, err := s.LookupCDexRequest(bad); !errors.Is(err, engine.ErrCDexRequestKey) || got != engine.CDexRequestNone {
			t.Errorf("%s: Lookup = %v, %v, want none, ErrCDexRequestKey", name, got, err)
		}
	}
	atBound := engine.CDexRequestKey{Counterparty: "payer-a", Value: strings.Repeat("v", engine.MaxCDexTrackingBytes)}
	record(atBound, recA)
	look(atBound, engine.CDexRequestFound, recA)
}

func TestCDexParity_Mem(t *testing.T) { cdexParityChecks(t, engine.NewMemCDexRequests()) }
func TestCDexParity_Pg(t *testing.T) {
	cdexParityChecks(t, pgStore(t).(*pgstore.PgStore))
}

// dtrIssuerParityChecks runs the DTR issuer record's contract
// (engine.DTRIssuerStore) that both backends must answer identically. The rows
// that need the injected clock, the table or a second store are in
// dtrissuer_test.go and the engine's own rows.
func dtrIssuerParityChecks(t *testing.T, s engine.DTRIssuerURLStore) {
	t.Helper()
	k := engine.DTRIssuerKey{URL: "https://payer.example/fhir/Questionnaire/home-oxygen", Version: "1"}
	a22 := engine.DTRIssuerRecord{Payer: "payer-a", Line: "2.2"}
	look := func(k engine.DTRIssuerKey, want engine.DTRIssuerLookup, wantRec engine.DTRIssuerRecord) {
		t.Helper()
		rec, got, err := s.LookupDTRIssuer(k)
		if err != nil || got != want || rec != wantRec {
			t.Fatalf("Lookup(%+v) = %+v, %v, %v; want %+v, %v, nil", k, rec, got, err, wantRec, want)
		}
	}
	record := func(k engine.DTRIssuerKey, rec engine.DTRIssuerRecord) {
		t.Helper()
		if err := s.RecordDTRIssuers([]engine.DTRIssuerKey{k}, rec); err != nil {
			t.Fatalf("Record(%+v): %v", k, err)
		}
	}
	look(k, engine.DTRIssuerNone, engine.DTRIssuerRecord{})
	record(k, a22)
	look(k, engine.DTRIssuerFound, a22)
	look(engine.DTRIssuerKey{URL: k.URL}, engine.DTRIssuerNone, engine.DTRIssuerRecord{})
	look(engine.DTRIssuerKey{URL: k.URL, Version: "2"}, engine.DTRIssuerNone, engine.DTRIssuerRecord{})

	// The same payer at another line takes the line.
	a21 := engine.DTRIssuerRecord{Payer: "payer-a", Line: "2.1"}
	record(k, a21)
	look(k, engine.DTRIssuerFound, a21)

	// Another payer conflicts; a conflicted canonical stays conflicted.
	record(k, engine.DTRIssuerRecord{Payer: "payer-b", Line: "2.1"})
	look(k, engine.DTRIssuerConflicted, engine.DTRIssuerRecord{})
	record(k, a21)
	look(k, engine.DTRIssuerConflicted, engine.DTRIssuerRecord{})

	for name, bad := range map[string]engine.DTRIssuerKey{
		"no url":            {Version: "1"},
		"one byte too long": {URL: strings.Repeat("u", engine.MaxDTRCanonicalBytes+1)},
	} {
		if err := s.RecordDTRIssuers([]engine.DTRIssuerKey{bad}, a22); !errors.Is(err, engine.ErrDTRIssuerKey) {
			t.Errorf("%s: Record err = %v, want ErrDTRIssuerKey", name, err)
		}
		if _, got, err := s.LookupDTRIssuer(bad); !errors.Is(err, engine.ErrDTRIssuerKey) || got != engine.DTRIssuerNone {
			t.Errorf("%s: Lookup = %v, %v, want none, ErrDTRIssuerKey", name, got, err)
		}
	}
	// Several canonicals in one call: each decided on its own row.
	held := engine.DTRIssuerKey{URL: k.URL, Version: "3"}
	record(held, a22)
	vs1, vs2 := engine.DTRIssuerKey{URL: "https://payer.example/fhir/ValueSet/one"}, engine.DTRIssuerKey{URL: "https://payer.example/fhir/ValueSet/two"}
	b22 := engine.DTRIssuerRecord{Payer: "payer-b", Line: "2.2"}
	if err := s.RecordDTRIssuers([]engine.DTRIssuerKey{vs2, held, vs1}, b22); err != nil {
		t.Fatalf("Record of three canonicals: %v", err)
	}
	look(vs1, engine.DTRIssuerFound, b22)
	look(vs2, engine.DTRIssuerFound, b22)
	look(held, engine.DTRIssuerConflicted, engine.DTRIssuerRecord{})

	atBound := engine.DTRIssuerKey{URL: strings.Repeat("u", engine.MaxDTRCanonicalBytes)}
	record(atBound, a22)
	look(atBound, engine.DTRIssuerFound, a22)

	// A url named with no version: across every version recorded for it,
	// found while they name one payer (the latest record, of two recorded at
	// once the greater version), conflicted once two payers or a conflicted
	// record share it, none when nothing holds it.
	lookURL := func(url string, want engine.DTRIssuerLookup, wantRec engine.DTRIssuerRecord) {
		t.Helper()
		rec, got, err := s.LookupDTRIssuerURL(url)
		if err != nil || got != want || rec != wantRec {
			t.Fatalf("LookupURL(%q) = %+v, %v, %v; want %+v, %v, nil", url, rec, got, err, wantRec, want)
		}
	}
	vs := "https://payer.example/fhir/ValueSet/url-lookup"
	lookURL(vs, engine.DTRIssuerNone, engine.DTRIssuerRecord{})
	record(engine.DTRIssuerKey{URL: vs, Version: "1"}, a22)
	lookURL(vs, engine.DTRIssuerFound, a22)
	record(engine.DTRIssuerKey{URL: vs, Version: "2"}, a21)
	lookURL(vs, engine.DTRIssuerFound, a21)
	lookURL(vs+"/other", engine.DTRIssuerNone, engine.DTRIssuerRecord{})
	record(engine.DTRIssuerKey{URL: vs, Version: "3"}, b22)
	lookURL(vs, engine.DTRIssuerConflicted, engine.DTRIssuerRecord{})
	// A canonical conflicted at its version conflicts its url.
	lookURL(k.URL, engine.DTRIssuerConflicted, engine.DTRIssuerRecord{})
	for name, bad := range map[string]string{"no url": "", "one byte too long": strings.Repeat("u", engine.MaxDTRCanonicalBytes+1)} {
		if _, got, err := s.LookupDTRIssuerURL(bad); !errors.Is(err, engine.ErrDTRIssuerKey) || got != engine.DTRIssuerNone {
			t.Errorf("%s: LookupURL = %v, %v, want none, ErrDTRIssuerKey", name, got, err)
		}
	}
}

func TestDTRIssuerParity_Mem(t *testing.T) { dtrIssuerParityChecks(t, engine.NewMemDTRIssuers()) }
func TestDTRIssuerParity_Pg(t *testing.T) {
	dtrIssuerParityChecks(t, pgStore(t).(*pgstore.PgStore))
}
