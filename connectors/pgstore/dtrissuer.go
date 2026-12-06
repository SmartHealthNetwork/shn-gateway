//go:build !shn_coreonly

// dtrissuer.go — the durable half of the DTR issuer record
// (engine.DTRIssuerStore): which payer issued each questionnaire canonical a
// provider's gateway carried, so a plain-route call naming that canonical is
// routed to that payer.
//
// Written here, the record is shared by every replica of the holder's gateway
// and survives a restart, so a $next-question round landing anywhere, or
// after a redeploy, still routes. The in-memory record is the fallback for a
// deployment with no Postgres.
//
// It answers exactly as engine.MemDTRIssuers does: a live canonical recorded
// again for the same payer takes the new line and is refreshed; for another
// payer it is marked conflicted, keeping its first record, never overwritten;
// a conflicted canonical stays as it is; a record past
// engine.DTRIssuerRetention is never found and is recorded afresh. The
// record-or-conflict decision is ONE statement (INSERT … ON CONFLICT … DO
// UPDATE … WHERE), so two replicas racing on one canonical cannot overwrite
// each other.
//
// AI-1 holds: the canonical, its version, the payer, the line, a flag and the
// store's own time, keyed by the holder (the provider whose gateway carried
// it). No questionnaire content and no patient value, and no JSON or BYTEA
// column.
package pgstore

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	engine "github.com/SmartHealthNetwork/shn-gateway/engine"
)

// The durable store ships the DTR issuer record.
var _ engine.DTRIssuerURLStore = (*PgStore)(nil)

// recordDTRIssuerSQL writes k → rec in one statement. $6 is now, $7 the
// retention cutoff (now - engine.DTRIssuerRetention).
//
// The DO UPDATE runs only when the existing row is past retention (it is then
// replaced, as a fresh record) or is live and not conflicted. A live row for
// the same payer takes the new line and time; one for another payer is marked
// conflicted at now, its payer and line kept. A live conflicted row is left
// as it is, time included.
const recordDTRIssuerSQL = `
INSERT INTO gw_dtr_issuer (holder_id, canonical_url, canonical_version, payer_id, line, conflicted, changed_at)
VALUES ($1, $2, $3, $4, $5, false, $6)
ON CONFLICT (holder_id, canonical_url, canonical_version) DO UPDATE
  SET payer_id   = CASE WHEN gw_dtr_issuer.changed_at <= $7
                        THEN EXCLUDED.payer_id ELSE gw_dtr_issuer.payer_id END,
      line       = CASE WHEN gw_dtr_issuer.changed_at <= $7 OR gw_dtr_issuer.payer_id = EXCLUDED.payer_id
                        THEN EXCLUDED.line ELSE gw_dtr_issuer.line END,
      conflicted = gw_dtr_issuer.changed_at > $7 AND gw_dtr_issuer.payer_id <> EXCLUDED.payer_id,
      changed_at = EXCLUDED.changed_at
  WHERE gw_dtr_issuer.changed_at <= $7 OR NOT gw_dtr_issuer.conflicted`

// RecordDTRIssuers records each of keys → rec. See engine.DTRIssuerStore.
// The statements go in one batch, one round trip however many canonicals one
// package answer carries, and a batch is one implicit transaction: all of it
// is recorded or, on a failure, none. Each statement is its own upsert, so a
// race on one canonical is decided per row as above, and the keys are queued
// in one total order (url, then version) so two batches sharing canonicals
// lock their rows in the same order and cannot deadlock. The retention sweep,
// when due, shares the call's one store timeout.
func (s *PgStore) RecordDTRIssuers(keys []engine.DTRIssuerKey, rec engine.DTRIssuerRecord) error {
	if !engine.ValidDTRIssuerRecord(rec) {
		return engine.ErrDTRIssuerKey
	}
	for _, k := range keys {
		if !engine.ValidDTRIssuerKey(k) {
			return engine.ErrDTRIssuerKey
		}
	}
	if len(keys) == 0 {
		return nil
	}
	ctx, cancel := storeCtx()
	defer cancel()
	s.maybePurgeDTRIssuers(ctx)
	// Truncated to what the column holds (see PutContinuation), so retention is
	// cut against the instant the row actually stores.
	now := s.now().Truncate(time.Microsecond)
	cutoff := now.Add(-engine.DTRIssuerRetention)
	var b pgx.Batch
	for _, k := range dtrIssuerLockOrder(keys) {
		b.Queue(recordDTRIssuerSQL, s.holderID, k.URL, k.Version, rec.Payer, rec.Line, now, cutoff)
	}
	if err := s.pool.SendBatch(ctx, &b).Close(); err != nil {
		return fmt.Errorf("pgstore: RecordDTRIssuers: %w", err)
	}
	return nil
}

// dtrIssuerLockOrder is keys in the one order every batch locks its rows in:
// url, then version. A new slice; keys is not changed.
func dtrIssuerLockOrder(keys []engine.DTRIssuerKey) []engine.DTRIssuerKey {
	return slices.SortedFunc(slices.Values(keys), func(a, b engine.DTRIssuerKey) int {
		return cmp.Or(cmp.Compare(a.URL, b.URL), cmp.Compare(a.Version, b.Version))
	})
}

// LookupDTRIssuer resolves k. See engine.DTRIssuerStore. Only a row changed
// inside retention counts; a store failure is returned, never read as none.
func (s *PgStore) LookupDTRIssuer(k engine.DTRIssuerKey) (engine.DTRIssuerRecord, engine.DTRIssuerLookup, error) {
	if !engine.ValidDTRIssuerKey(k) {
		return engine.DTRIssuerRecord{}, engine.DTRIssuerNone, engine.ErrDTRIssuerKey
	}
	ctx, cancel := storeCtx()
	defer cancel()
	s.maybePurgeDTRIssuers(ctx)
	cutoff := s.now().Truncate(time.Microsecond).Add(-engine.DTRIssuerRetention)
	var (
		rec        engine.DTRIssuerRecord
		conflicted bool
	)
	err := s.pool.QueryRow(ctx, `
SELECT payer_id, line, conflicted FROM gw_dtr_issuer
 WHERE holder_id=$1 AND canonical_url=$2 AND canonical_version=$3 AND changed_at > $4`,
		s.holderID, k.URL, k.Version, cutoff).Scan(&rec.Payer, &rec.Line, &conflicted)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return engine.DTRIssuerRecord{}, engine.DTRIssuerNone, nil
	case err != nil:
		return engine.DTRIssuerRecord{}, engine.DTRIssuerNone, fmt.Errorf("pgstore: LookupDTRIssuer: %w", err)
	case conflicted:
		return engine.DTRIssuerRecord{}, engine.DTRIssuerConflicted, nil
	}
	return rec, engine.DTRIssuerFound, nil
}

// LookupDTRIssuerURL resolves url across its versions. See
// engine.DTRIssuerURLStore. One statement reads the url's live rows by the
// primary key's (holder, url) prefix: how many payers they name, whether any
// is conflicted, and the most recently changed (of two changed at once, the
// greater version, compared byte by byte as Go compares strings), so it
// answers as engine.MemDTRIssuers does, its times kept to the microsecond: of
// two rows changed within one, the record returned may differ in its Line,
// which routing does not read. A
// store failure is returned, never read as none.
func (s *PgStore) LookupDTRIssuerURL(url string) (engine.DTRIssuerRecord, engine.DTRIssuerLookup, error) {
	if !engine.ValidDTRIssuerKey(engine.DTRIssuerKey{URL: url}) {
		return engine.DTRIssuerRecord{}, engine.DTRIssuerNone, engine.ErrDTRIssuerKey
	}
	ctx, cancel := storeCtx()
	defer cancel()
	s.maybePurgeDTRIssuers(ctx)
	cutoff := s.now().Truncate(time.Microsecond).Add(-engine.DTRIssuerRetention)
	var (
		rec        engine.DTRIssuerRecord
		payers     int
		conflicted bool
	)
	err := s.pool.QueryRow(ctx, `
WITH live AS (
  SELECT payer_id, line, conflicted, changed_at, canonical_version FROM gw_dtr_issuer
   WHERE holder_id=$1 AND canonical_url=$2 AND changed_at > $3)
SELECT (SELECT count(DISTINCT payer_id) FROM live),
       (SELECT coalesce(bool_or(conflicted), false) FROM live),
       latest.payer_id, latest.line
  FROM (SELECT payer_id, line FROM live
         ORDER BY changed_at DESC, canonical_version COLLATE "C" DESC LIMIT 1) AS latest`,
		s.holderID, url, cutoff).Scan(&payers, &conflicted, &rec.Payer, &rec.Line)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return engine.DTRIssuerRecord{}, engine.DTRIssuerNone, nil
	case err != nil:
		return engine.DTRIssuerRecord{}, engine.DTRIssuerNone, fmt.Errorf("pgstore: LookupDTRIssuerURL: %w", err)
	case conflicted || payers > 1:
		return engine.DTRIssuerRecord{}, engine.DTRIssuerConflicted, nil
	}
	return rec, engine.DTRIssuerFound, nil
}

// maybePurgeDTRIssuers sweeps this holder's issuer records last changed longer
// than engine.DTRIssuerRetention ago, on the same throttle and per-call bound
// the other sweeps use, so the two backends' observable retention is one rule.
// Best-effort: a failure is logged, never returned. A row the sweep has not
// reached yet is still never found: both methods cut on retention themselves.
func (s *PgStore) maybePurgeDTRIssuers(ctx context.Context) {
	now := s.now()
	s.mu.Lock()
	due, _ := engine.DuePendPurge(now, s.lastDTRIssuerPurge)
	if due {
		s.lastDTRIssuerPurge = now
	}
	s.mu.Unlock()
	if !due {
		return
	}
	if _, err := s.pool.Exec(ctx, `
DELETE FROM gw_dtr_issuer
 WHERE ctid IN (
   SELECT ctid FROM gw_dtr_issuer
    WHERE holder_id=$1 AND changed_at <= $2
    LIMIT $3)`, s.holderID, now.Add(-engine.DTRIssuerRetention), engine.PendPurgeMax); err != nil {
		log.Printf("pgstore: dtr issuer purge: %v", err)
	}
}
