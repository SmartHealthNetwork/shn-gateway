//go:build !shn_coreonly

package pgstore

// dtrissuer_test.go — the DTR issuer record's durable rows, plus the hermetic
// rows that fence its table and its key check. The hermetic rows run with no
// database; the rest are pg-gated (testPool skips without
// SHN_TEST_DATABASE_URL) and run in the serial `pg` job. The contract rows
// both backends answer alike are in parity_test.go (dtrIssuerParityChecks).

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	engine "github.com/SmartHealthNetwork/shn-gateway/engine"
)

// TestDTRIssuerDDL_KeyBoundMatchesTheEngineConstant: gw_dtr_issuer's CHECK is
// the backstop for engine.MaxDTRCanonicalBytes, pinned as a literal.
func TestDTRIssuerDDL_KeyBoundMatchesTheEngineConstant(t *testing.T) {
	want := fmt.Sprintf("CHECK (octet_length(canonical_url) + octet_length(canonical_version) <= %d)", engine.MaxDTRCanonicalBytes)
	if body := ddlTableBody(t, "gw_dtr_issuer"); !strings.Contains(body, want) {
		t.Fatalf("gw_dtr_issuer does not declare %q: the schema and engine.MaxDTRCanonicalBytes have drifted.\n%s", want, body)
	}
}

// dtrIssuerColumns is gw_dtr_issuer's whole column set: the holder (the
// provider whose gateway carried the package), the canonical and its version,
// the payer, the line, a flag and a time. Pinned so no column carrying the
// questionnaire's content or a patient value arrives in the table quietly.
var dtrIssuerColumns = map[string]string{
	"holder_id": "TEXT", "canonical_url": "TEXT", "canonical_version": "TEXT",
	"payer_id": "TEXT", "line": "TEXT", "conflicted": "BOOLEAN", "changed_at": "TIMESTAMPTZ",
}

// TestDTRIssuerDDL_HoldsOnlyTheCanonicalPayerAndLine pins the stored shape.
func TestDTRIssuerDDL_HoldsOnlyTheCanonicalPayerAndLine(t *testing.T) {
	cols := parseDDLTables(t, ddl)["gw_dtr_issuer"]
	if len(cols) == 0 {
		t.Fatal("ddl declares no gw_dtr_issuer")
	}
	seen := map[string]bool{}
	for _, c := range cols {
		want, ok := dtrIssuerColumns[c.name]
		switch {
		case !ok:
			t.Errorf("gw_dtr_issuer.%s (%s) is not one of the record's pinned columns: it holds the canonical, the payer and the line only", c.name, c.typ)
		case normalizeSQLType(c.typ) != want:
			t.Errorf("gw_dtr_issuer.%s is %s, pinned as %s", c.name, c.typ, want)
		}
		seen[c.name] = true
	}
	for _, name := range sortedKeys(mapKeys(dtrIssuerColumns)) {
		if !seen[name] {
			t.Errorf("gw_dtr_issuer declares no %s", name)
		}
	}
}

func invalidDTRIssuerKeys() map[string]engine.DTRIssuerKey {
	return map[string]engine.DTRIssuerKey{
		"no url":            {Version: "1"},
		"one byte too long": {URL: strings.Repeat("u", engine.MaxDTRCanonicalBytes-1), Version: "12"},
		// A text column cannot hold a NUL: refused before the database, so a
		// client's canonical carrying one reads unknown, never an outage.
		"a NUL in the url":     {URL: "https://payer.example/Q\x00"},
		"a NUL in the version": {URL: "https://payer.example/Q", Version: "1\x00"},
	}
}

// TestDTRIssuer_InvalidKeyNeverReachesTheDatabase: a key with no url, or over
// engine.MaxDTRCanonicalBytes, and a record naming no payer or line, are
// refused before the store touches its pool (this store has none).
func TestDTRIssuer_InvalidKeyNeverReachesTheDatabase(t *testing.T) {
	s := &PgStore{holderID: "provider", now: time.Now}
	for name, k := range invalidDTRIssuerKeys() {
		if err := s.RecordDTRIssuers([]engine.DTRIssuerKey{k}, dtrRecA); !errors.Is(err, engine.ErrDTRIssuerKey) {
			t.Errorf("%s: Record err = %v, want ErrDTRIssuerKey", name, err)
		}
		rec, look, err := s.LookupDTRIssuer(k)
		if !errors.Is(err, engine.ErrDTRIssuerKey) || look != engine.DTRIssuerNone || rec != (engine.DTRIssuerRecord{}) {
			t.Errorf("%s: Lookup = %+v, %v, %v, want zero, none, ErrDTRIssuerKey", name, rec, look, err)
		}
	}
	for name, rec := range map[string]engine.DTRIssuerRecord{"no payer": {Line: "2.2"}, "no line": {Payer: "payer-a"}, "a NUL in the payer": {Payer: "payer-a\x00", Line: "2.2"}} {
		if err := s.RecordDTRIssuers([]engine.DTRIssuerKey{dtrKey}, rec); !errors.Is(err, engine.ErrDTRIssuerKey) {
			t.Errorf("%s: Record err = %v, want ErrDTRIssuerKey", name, err)
		}
	}
}

// --- pg-gated rows ---

var (
	dtrT0   = time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC)
	dtrKey  = engine.DTRIssuerKey{URL: "https://payer.example/fhir/Questionnaire/home-oxygen", Version: "1"}
	dtrRecA = engine.DTRIssuerRecord{Payer: "payer-a", Line: "2.2"}
	dtrDay  = 24 * time.Hour
)

func dtrIssuerStore(t *testing.T, holder string, clock func() time.Time) *PgStore {
	t.Helper()
	s, err := NewPgStore(context.Background(), testPool(t), holder)
	if err != nil {
		t.Fatalf("NewPgStore: %v", err)
	}
	if clock != nil {
		s.now = clock
	}
	return s
}

func dtrIssuerRowCount(t *testing.T, s *PgStore) int {
	t.Helper()
	var n int
	if err := s.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM gw_dtr_issuer WHERE holder_id=$1`, s.holderID).Scan(&n); err != nil {
		t.Fatalf("count gw_dtr_issuer: %v", err)
	}
	return n
}

func mustRecordDTRIssuer(t *testing.T, s *PgStore, k engine.DTRIssuerKey, rec engine.DTRIssuerRecord) {
	t.Helper()
	if err := s.RecordDTRIssuers([]engine.DTRIssuerKey{k}, rec); err != nil {
		t.Fatalf("RecordDTRIssuer(%+v): %v", k, err)
	}
}

func wantDTRIssuer(t *testing.T, s *PgStore, k engine.DTRIssuerKey, want engine.DTRIssuerLookup, wantRec engine.DTRIssuerRecord) {
	t.Helper()
	rec, look, err := s.LookupDTRIssuer(k)
	if err != nil || look != want || rec != wantRec {
		t.Fatalf("LookupDTRIssuer(%+v) = %+v, %v, %v; want %+v, %v, nil", k, rec, look, err, wantRec, want)
	}
}

// TestDTRIssuerPg_Retention: a record lives engine.DTRIssuerRetention from its
// last change; the same payer's record refreshes it; past retention it reads
// unknown and is recorded afresh, a conflict included; and the sweep removes
// it.
func TestDTRIssuerPg_Retention(t *testing.T) {
	now := dtrT0
	s := dtrIssuerStore(t, "provider", func() time.Time { return now })
	mustRecordDTRIssuer(t, s, dtrKey, dtrRecA)
	now = dtrT0.Add(100 * dtrDay)
	mustRecordDTRIssuer(t, s, dtrKey, dtrRecA)
	now = dtrT0.Add(100*dtrDay + engine.DTRIssuerRetention - time.Second)
	wantDTRIssuer(t, s, dtrKey, engine.DTRIssuerFound, dtrRecA)
	now = dtrT0.Add(100*dtrDay + engine.DTRIssuerRetention + time.Second)
	wantDTRIssuer(t, s, dtrKey, engine.DTRIssuerNone, engine.DTRIssuerRecord{})

	// A conflicted canonical recorded again keeps its time: retention counts
	// from the conflict, never extended by a later package.
	k2 := dtrKey
	k2.Version = "c"
	conflictAt := now
	mustRecordDTRIssuer(t, s, k2, dtrRecA)
	mustRecordDTRIssuer(t, s, k2, engine.DTRIssuerRecord{Payer: "payer-b", Line: "2.2"})
	now = conflictAt.Add(100 * dtrDay)
	mustRecordDTRIssuer(t, s, k2, dtrRecA)
	now = conflictAt.Add(engine.DTRIssuerRetention + time.Second)
	wantDTRIssuer(t, s, k2, engine.DTRIssuerNone, engine.DTRIssuerRecord{})
	now = dtrT0.Add(100*dtrDay + engine.DTRIssuerRetention + time.Second)

	mustRecordDTRIssuer(t, s, dtrKey, dtrRecA)
	mustRecordDTRIssuer(t, s, dtrKey, engine.DTRIssuerRecord{Payer: "payer-b", Line: "2.2"})
	wantDTRIssuer(t, s, dtrKey, engine.DTRIssuerConflicted, engine.DTRIssuerRecord{})
	now = now.Add(engine.DTRIssuerRetention + time.Second)
	wantDTRIssuer(t, s, dtrKey, engine.DTRIssuerNone, engine.DTRIssuerRecord{})
	b := engine.DTRIssuerRecord{Payer: "payer-b", Line: "2.0"}
	mustRecordDTRIssuer(t, s, dtrKey, b)
	wantDTRIssuer(t, s, dtrKey, engine.DTRIssuerFound, b)

	now = now.Add(engine.DTRIssuerRetention + time.Hour)
	wantDTRIssuer(t, s, dtrKey, engine.DTRIssuerNone, engine.DTRIssuerRecord{})
	if n := dtrIssuerRowCount(t, s); n != 0 {
		t.Fatalf("rows after the sweep = %d, want 0", n)
	}
}

// TestDTRIssuerPg_HolderScoped: another provider's record, on the same
// database, is never this provider's: it reads unknown.
func TestDTRIssuerPg_HolderScoped(t *testing.T) {
	a := dtrIssuerStore(t, "provider", nil)
	b, err := NewPgStore(context.Background(), a.pool, "provider-two")
	if err != nil {
		t.Fatal(err)
	}
	mustRecordDTRIssuer(t, b, dtrKey, dtrRecA)
	wantDTRIssuer(t, a, dtrKey, engine.DTRIssuerNone, engine.DTRIssuerRecord{})
	recB := engine.DTRIssuerRecord{Payer: "payer-b", Line: "2.1"}
	mustRecordDTRIssuer(t, a, dtrKey, recB)
	wantDTRIssuer(t, a, dtrKey, engine.DTRIssuerFound, recB)
	wantDTRIssuer(t, b, dtrKey, engine.DTRIssuerFound, dtrRecA)
}

// TestDTRIssuerPg_InvalidKey: an invalid key writes nothing; a key at the
// bound is recorded; and the table's CHECK refuses an oversized key written
// past the store.
func TestDTRIssuerPg_InvalidKey(t *testing.T) {
	s := dtrIssuerStore(t, "provider", nil)
	for name, k := range invalidDTRIssuerKeys() {
		if err := s.RecordDTRIssuers([]engine.DTRIssuerKey{k}, dtrRecA); !errors.Is(err, engine.ErrDTRIssuerKey) {
			t.Errorf("%s: Record err = %v, want ErrDTRIssuerKey", name, err)
		}
	}
	if n := dtrIssuerRowCount(t, s); n != 0 {
		t.Fatalf("invalid keys wrote %d rows", n)
	}
	atBound := engine.DTRIssuerKey{URL: strings.Repeat("u", engine.MaxDTRCanonicalBytes-1), Version: "1"}
	mustRecordDTRIssuer(t, s, atBound, dtrRecA)
	wantDTRIssuer(t, s, atBound, engine.DTRIssuerFound, dtrRecA)
	_, err := s.pool.Exec(context.Background(), `
INSERT INTO gw_dtr_issuer (holder_id, canonical_url, canonical_version, payer_id, line, changed_at)
VALUES ($1, $2, '12', 'payer-a', '2.2', now())`,
		s.holderID, strings.Repeat("u", engine.MaxDTRCanonicalBytes-1))
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatalf("an oversized key written past the store: err = %v, want a check_violation (23514)", err)
	}
}

// TestDTRIssuerPg_SurvivesReopen: the record is durable. A store opened on a
// new pool over the same database, after the first is closed, still finds it:
// a provider's gateway with this store keeps routing across a restart.
func TestDTRIssuerPg_SurvivesReopen(t *testing.T) {
	before := dtrIssuerStore(t, "provider", nil)
	mustRecordDTRIssuer(t, before, dtrKey, dtrRecA)
	before.pool.Close()
	pool, err := pgxpool.New(context.Background(), os.Getenv("SHN_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	after, err := NewPgStore(context.Background(), pool, "provider")
	if err != nil {
		t.Fatal(err)
	}
	wantDTRIssuer(t, after, dtrKey, engine.DTRIssuerFound, dtrRecA)
}

// TestDTRIssuerPg_AnOlderSchemaIsUpgradedAtStart: a database a previous
// release created, with every gateway table but gw_dtr_issuer, gains it when a
// gateway from v1.18.0 opens its store (NewPgStore runs EnsureSchema before
// the gateway serves anything, and a failure stops the gateway starting), and
// the tables it already had keep their rows.
func TestDTRIssuerPg_AnOlderSchemaIsUpgradedAtStart(t *testing.T) {
	old := dtrIssuerStore(t, "provider", nil)
	ctx := context.Background()
	if err := old.StoreAuthNumber("ServiceRequest/sr-1", "PA-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := old.pool.Exec(ctx, `DROP TABLE gw_dtr_issuer`); err != nil {
		t.Fatal(err)
	}
	upgraded, err := NewPgStore(ctx, old.pool, "provider")
	if err != nil {
		t.Fatalf("NewPgStore over the older schema: %v", err)
	}
	mustRecordDTRIssuer(t, upgraded, dtrKey, dtrRecA)
	wantDTRIssuer(t, upgraded, dtrKey, engine.DTRIssuerFound, dtrRecA)
	if ref, ok := upgraded.AuthNumber("ServiceRequest/sr-1"); !ok || ref != "PA-1" {
		t.Fatalf("an existing table's row after the upgrade: %q %v", ref, ok)
	}
}

// TestDTRIssuer_BatchesLockInOneOrder (hermetic): every batch queues its
// canonicals in one total order, url then version, whatever order the answer
// named them in, and leaves the caller's slice as it was. This is what keeps
// two batches sharing canonicals from deadlocking; the pg row below exercises
// it, but a deadlock needs an interleaving it can miss.
func TestDTRIssuer_BatchesLockInOneOrder(t *testing.T) {
	keys := []engine.DTRIssuerKey{{URL: "b"}, {URL: "a", Version: "2"}, {URL: "c"}, {URL: "a", Version: "1"}, {URL: "a"}}
	given := slices.Clone(keys)
	want := []engine.DTRIssuerKey{{URL: "a"}, {URL: "a", Version: "1"}, {URL: "a", Version: "2"}, {URL: "b"}, {URL: "c"}}
	if got := dtrIssuerLockOrder(keys); !slices.Equal(got, want) {
		t.Fatalf("lock order %v, want %v", got, want)
	}
	if !slices.Equal(keys, given) {
		t.Fatalf("the caller's keys were reordered: %v", keys)
	}
	reversed := slices.Clone(keys)
	slices.Reverse(reversed)
	if !slices.Equal(dtrIssuerLockOrder(reversed), want) {
		t.Fatal("two orders of the same canonicals lock in two orders")
	}
}

// TestDTRIssuerPg_BatchesSharingCanonicalsDoNotDeadlock: two package answers
// recorded at once whose canonicals overlap in opposite orders both land. A
// batch is one transaction, so without one lock order they could deadlock and
// one package would go unrecorded. Whether a run interleaves the batches is
// timing: this row can miss a lost order, which the hermetic
// TestDTRIssuer_BatchesLockInOneOrder pins.
func TestDTRIssuerPg_BatchesSharingCanonicalsDoNotDeadlock(t *testing.T) {
	s := dtrIssuerStore(t, "provider", nil)
	for round := range 20 {
		v := func(name string) engine.DTRIssuerKey {
			return engine.DTRIssuerKey{URL: "https://payer.example/fhir/ValueSet/" + name, Version: fmt.Sprint(round)}
		}
		forward := []engine.DTRIssuerKey{v("q1"), v("a"), v("b"), v("c"), v("d")}
		backward := []engine.DTRIssuerKey{v("q2"), v("d"), v("c"), v("b"), v("a")}
		var wg sync.WaitGroup
		for i, keys := range [][]engine.DTRIssuerKey{forward, backward, forward, backward} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := s.RecordDTRIssuers(keys, dtrRecA); err != nil {
					t.Errorf("round %d batch %d: %v", round, i, err)
				}
			}()
		}
		wg.Wait()
		for _, k := range append(forward, v("q2")) {
			wantDTRIssuer(t, s, k, engine.DTRIssuerFound, dtrRecA)
		}
	}
}

// TestDTRIssuerPg_StoreErrorIsReturned: a store that cannot be read says so;
// "unavailable" never reads as "none".
func TestDTRIssuerPg_StoreErrorIsReturned(t *testing.T) {
	s := dtrIssuerStore(t, "provider", nil)
	s.pool.Close()
	if err := s.RecordDTRIssuers([]engine.DTRIssuerKey{dtrKey}, dtrRecA); err == nil {
		t.Fatal("Record over a closed pool returned no error")
	}
	if _, _, err := s.LookupDTRIssuer(dtrKey); err == nil {
		t.Fatal("Lookup over a closed pool returned no error")
	}
}

// TestDTRIssuerPg_RacingReplicasCannotOverwrite: replicas of one provider's
// gateway recording one canonical for two payers at once leave it conflicted,
// never one replica's payer standing as found.
func TestDTRIssuerPg_RacingReplicasCannotOverwrite(t *testing.T) {
	s := dtrIssuerStore(t, "provider", nil)
	for round := range 20 {
		k := dtrKey
		k.Version = fmt.Sprint(round)
		var wg sync.WaitGroup
		for i, payer := range []string{"payer-a", "payer-b", "payer-a", "payer-b"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := s.RecordDTRIssuers([]engine.DTRIssuerKey{k}, engine.DTRIssuerRecord{Payer: payer, Line: "2.2"}); err != nil {
					t.Errorf("replica %d: %v", i, err)
				}
			}()
		}
		wg.Wait()
		wantDTRIssuer(t, s, k, engine.DTRIssuerConflicted, engine.DTRIssuerRecord{})
	}
}
