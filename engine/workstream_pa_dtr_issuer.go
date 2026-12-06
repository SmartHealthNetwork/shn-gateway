//go:build !shn_coreonly

// workstream_pa_dtr_issuer.go — the record of which payer issued each
// questionnaire canonical a provider's gateway carried.
//
// A DTR client configured with one payer endpoint, the base it fetched the
// package from, calls that base for the rest of the session: a $next-question
// round is posted to [base]/Questionnaire/$next-question (DTR's single payer
// endpoint). Through the network that base is the provider's gateway, which
// serves every payer, and a round carries no member, order or coverage to
// route by. So when the provider's gateway carries a package answer it
// records, for each Questionnaire and ValueSet that is a top-level
// entry of a Bundle in it, the canonical (url and version) with the payer that
// answered and the line the package was carried at. A round on the plain route
// that names no adaptive address this gateway issued is then routed to the
// payer that issued its Questionnaire, delivered at that payer's own DTR base,
// as the same client's round reaches a payer it is connected to directly.
//
// The record decides by structure: a canonical recorded for two payers is
// conflicted and names no one payer, and is never overwritten; a canonical
// the record does not hold, or holds past retention, or lost to a restart of
// an in-memory store, is unknown. Neither is guessed: the round is refused as
// routing, as it was before the record. A store failure is a failure, never
// read as unknown.
//
// The record holds the canonical, its version, the payer, the line and (in
// the durable store) the provider whose gateway carried it: never the
// questionnaire's content and never any patient value.
package engine

import (
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
)

// DTRIssuerRetention is how long a canonical's record survives its last
// change: the pend ledger's six months. A DTR session can be saved and resumed
// days or weeks later (an in-progress QuestionnaireResponse the provider's
// system keeps), and a round resumed then must still route; each package
// answer that names the canonical again refreshes it, so a questionnaire in
// use stays known. The record holds no content, so keeping it costs nothing a
// shorter window would protect.
const DTRIssuerRetention = PendLedgerRetention

// MaxDTRCanonicalBytes bounds a canonical's url and version together. A longer
// one is neither recorded nor looked up (it reads unknown): the canonical is
// part of the record's primary key, and a multi-kilobyte value would overflow
// its index on a healthy database.
const MaxDTRCanonicalBytes = 1024

// MaxDTRIssuersPerAnswer bounds how many canonicals one package answer
// records. The rest of a larger answer is carried as sent and not recorded;
// a round naming one of them reads unknown.
const MaxDTRIssuersPerAnswer = 256

// MaxMemDTRIssuerRows bounds the in-memory record: the canonicals are the
// payers' own, so a payer minting a new one per answer could otherwise grow it
// for the whole retention window. Past the bound, after the retention sweep,
// a new canonical is not recorded (ErrDTRIssuerFull) and reads unknown; a
// canonical already recorded is still refreshed or conflicted. The durable
// store has no such bound: its rows are purged on the same retention.
const MaxMemDTRIssuerRows = 1 << 17

// dtrIssuedResourceTypes are the resources a package entry is recorded for:
// those whose canonical a DTR client names back to the payer: a Questionnaire
// in a $next-question round and a ValueSet in an $expand. A Library is named
// in no such call, so it is not recorded.
var dtrIssuedResourceTypes = map[string]bool{"Questionnaire": true, "ValueSet": true}

// DTRIssuerKey names one canonical a package answer carried: its url and its
// version ("" when the resource states none). Two versions of one url are two
// keys; LookupDTRIssuer matches only the exact pair, and LookupDTRIssuerURL
// reads every version of a url together.
type DTRIssuerKey struct {
	URL, Version string
}

// DTRIssuerRecord is what a gateway keeps of a canonical: the payer whose
// package answer carried it and the pa.dtr line that answer was carried at.
type DTRIssuerRecord struct {
	Payer, Line string
}

// DTRIssuerLookup is what a lookup found.
type DTRIssuerLookup uint8

const (
	// DTRIssuerNone: no live record of the canonical.
	DTRIssuerNone DTRIssuerLookup = iota
	// DTRIssuerFound: the record for the key.
	DTRIssuerFound
	// DTRIssuerConflicted: two payers' answers carried the canonical; it
	// names no one payer.
	DTRIssuerConflicted
)

// DTRIssuerStore is the record of which payer issued each canonical a
// gateway carried.
//
// RecordDTRIssuers records each of keys → rec, in one call (one round trip on
// the durable store, so recording one package answer costs one). A live key
// recorded again for the same payer takes rec's line and is refreshed; for
// another payer it is marked conflicted, its first record kept, never
// overwritten, and a conflicted key stays as it is, its time included. A
// record past DTRIssuerRetention is gone: never found, and recorded afresh.
// An invalid key or record refuses the whole call (ErrDTRIssuerKey) and
// records nothing. LookupDTRIssuer resolves k. The error channel is a store
// failure, so "unavailable" never reads as "none".
type DTRIssuerStore interface {
	RecordDTRIssuers(keys []DTRIssuerKey, rec DTRIssuerRecord) error
	LookupDTRIssuer(k DTRIssuerKey) (DTRIssuerRecord, DTRIssuerLookup, error)
}

// DTRIssuerURLStore is a DTRIssuerStore that can also resolve a url a call
// names with no version, from shn-gateway v1.19.0. A gateway finds it on its
// record by type assertion; a record that does not implement it resolves no
// url alone, so a call naming one with no version reads it as unknown, never
// as a guess, and one naming nothing else is refused as naming no payer.
//
// LookupDTRIssuerURL resolves url across every live record of the url,
// whatever its version (none included): found when they all name one payer
// and none is conflicted (the record returned is the one most recently
// changed, and of two changed at once the one whose version sorts last),
// conflicted when two payers or a conflicted record share the url, and none
// when no live record holds it. A url that cannot be a key's
// (ValidDTRIssuerKey with no version) is ErrDTRIssuerKey. The error channel
// is a store failure, so "unavailable" never reads as "none".
type DTRIssuerURLStore interface {
	DTRIssuerStore
	LookupDTRIssuerURL(url string) (DTRIssuerRecord, DTRIssuerLookup, error)
}

// ErrDTRIssuerKey is a key with no url, one over MaxDTRCanonicalBytes, or one
// carrying a NUL, or a record naming no payer or line or carrying a NUL.
// Callers never pass one; the stores refuse it. A NUL is refused because a
// text column cannot hold one: a client's canonical with one would otherwise
// read as a store outage on the durable store and as unknown in memory.
var ErrDTRIssuerKey = errors.New("dtr issuer record: the canonical has no url, is too long or carries a NUL, or the record names no payer or line")

// ErrDTRIssuerFull is the in-memory record at MaxMemDTRIssuerRows: a new
// canonical was not recorded.
var ErrDTRIssuerFull = errors.New("dtr issuer record: the in-memory record is full; a new canonical was not recorded")

// ValidDTRIssuerKey reports whether k can be recorded or looked up.
func ValidDTRIssuerKey(k DTRIssuerKey) bool {
	return k.URL != "" && len(k.URL)+len(k.Version) <= MaxDTRCanonicalBytes &&
		!strings.ContainsRune(k.URL, 0) && !strings.ContainsRune(k.Version, 0)
}

// ValidDTRIssuerRecord reports whether rec can be recorded.
func ValidDTRIssuerRecord(rec DTRIssuerRecord) bool {
	return rec.Payer != "" && rec.Line != "" &&
		!strings.ContainsRune(rec.Payer, 0) && !strings.ContainsRune(rec.Line, 0)
}

// dtrIssuerRow is one record in the in-memory store.
type dtrIssuerRow struct {
	rec        DTRIssuerRecord
	conflicted bool
	// changed is when the row was recorded, refreshed or marked conflicted:
	// retention counts from it.
	changed time.Time
}

// MemDTRIssuers is the in-memory DTRIssuerStore: the default for a deployment
// with no durable store. What it recorded before a restart is gone, so a round
// for such a canonical reads unknown and is refused as before the record.
type MemDTRIssuers struct {
	mu   sync.Mutex
	rows map[DTRIssuerKey]dtrIssuerRow
	// now is the store's own clock (retention). Injected so the retention
	// rows are deterministic; never reassigned outside tests.
	now       func() time.Time
	lastPurge time.Time
}

var _ DTRIssuerURLStore = (*MemDTRIssuers)(nil)

// NewMemDTRIssuers returns an empty in-memory record.
func NewMemDTRIssuers() *MemDTRIssuers {
	return &MemDTRIssuers{rows: map[DTRIssuerKey]dtrIssuerRow{}, now: time.Now}
}

// RecordDTRIssuers records each of keys → rec. See DTRIssuerStore.
func (m *MemDTRIssuers) RecordDTRIssuers(keys []DTRIssuerKey, rec DTRIssuerRecord) error {
	if !ValidDTRIssuerRecord(rec) {
		return ErrDTRIssuerKey
	}
	for _, k := range keys {
		if !ValidDTRIssuerKey(k) {
			return ErrDTRIssuerKey
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.purgeLocked()
	now := m.now()
	var full error
	swept := false
	for _, k := range keys {
		row, ok := m.rows[k]
		if !ok && len(m.rows) >= MaxMemDTRIssuerRows && !swept {
			// Full: drop every expired row first, so dead rows never hold
			// the slots a live canonical needs.
			m.sweepExpiredLocked(now)
			swept = true
		}
		switch {
		case !ok && len(m.rows) >= MaxMemDTRIssuerRows:
			full = ErrDTRIssuerFull
		case !ok || !row.changed.After(now.Add(-DTRIssuerRetention)):
			m.rows[k] = dtrIssuerRow{rec: rec, changed: now}
		case row.conflicted:
		case row.rec.Payer == rec.Payer:
			m.rows[k] = dtrIssuerRow{rec: rec, changed: now}
		default:
			row.conflicted = true
			row.changed = now
			m.rows[k] = row
		}
	}
	return full
}

// LookupDTRIssuer resolves k. See DTRIssuerStore.
func (m *MemDTRIssuers) LookupDTRIssuer(k DTRIssuerKey) (DTRIssuerRecord, DTRIssuerLookup, error) {
	if !ValidDTRIssuerKey(k) {
		return DTRIssuerRecord{}, DTRIssuerNone, ErrDTRIssuerKey
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.purgeLocked()
	row, ok := m.rows[k]
	if !ok || !row.changed.After(m.now().Add(-DTRIssuerRetention)) {
		return DTRIssuerRecord{}, DTRIssuerNone, nil
	}
	if row.conflicted {
		return DTRIssuerRecord{}, DTRIssuerConflicted, nil
	}
	return row.rec, DTRIssuerFound, nil
}

// LookupDTRIssuerURL resolves url across its versions. See DTRIssuerURLStore.
// The scan is over every row: the in-memory record is bounded
// (MaxMemDTRIssuerRows), and a lookup is made only for a call that names a url
// with no version.
func (m *MemDTRIssuers) LookupDTRIssuerURL(url string) (DTRIssuerRecord, DTRIssuerLookup, error) {
	if !ValidDTRIssuerKey(DTRIssuerKey{URL: url}) {
		return DTRIssuerRecord{}, DTRIssuerNone, ErrDTRIssuerKey
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.purgeLocked()
	cutoff := m.now().Add(-DTRIssuerRetention)
	var (
		found    dtrIssuerRow
		foundKey DTRIssuerKey
		have     bool
		another  bool
	)
	for k, row := range m.rows {
		if k.URL != url || !row.changed.After(cutoff) {
			continue
		}
		if row.conflicted {
			return DTRIssuerRecord{}, DTRIssuerConflicted, nil
		}
		switch {
		case !have:
			found, foundKey, have = row, k, true
		case row.rec.Payer != found.rec.Payer:
			another = true
		case row.changed.After(found.changed),
			row.changed.Equal(found.changed) && k.Version > foundKey.Version:
			// The most recently changed record, and of two changed at once
			// the greater version, so the line returned is one answer
			// whatever order the map is read in.
			found, foundKey = row, k
		}
	}
	switch {
	case another:
		return DTRIssuerRecord{}, DTRIssuerConflicted, nil
	case !have:
		return DTRIssuerRecord{}, DTRIssuerNone, nil
	}
	return found.rec, DTRIssuerFound, nil
}

// resetDTRIssuers clears the record (the demo reset contract).
func (m *MemDTRIssuers) resetDTRIssuers() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows = map[DTRIssuerKey]dtrIssuerRow{}
	m.lastPurge = time.Time{}
}

// sweepExpiredLocked removes every row past retention, unbounded: run only
// when the record is full.
func (m *MemDTRIssuers) sweepExpiredLocked(now time.Time) {
	cutoff := now.Add(-DTRIssuerRetention)
	for k, row := range m.rows {
		if !row.changed.After(cutoff) {
			delete(m.rows, k)
		}
	}
}

// purgeLocked runs the lazy retention sweep on the pend ledger's throttle and
// bound (DuePendPurge, PendPurgeMax), so the two backends' observable
// retention is one rule.
func (m *MemDTRIssuers) purgeLocked() {
	now := m.now()
	due, _ := DuePendPurge(now, m.lastPurge)
	if !due {
		return
	}
	m.lastPurge = now
	cutoff := now.Add(-DTRIssuerRetention)
	purged := 0
	for k, row := range m.rows {
		if purged >= PendPurgeMax {
			return
		}
		if row.changed.After(cutoff) {
			continue
		}
		delete(m.rows, k)
		purged++
	}
}

// DTRIssuersOf reports the Store's record of canonical issuers, if it has one:
// the Store itself when it implements DTRIssuerStore (the durable store), or
// the PA workstream's in-memory record when it is, or embeds, an in-memory
// Store. A store that embeds one and declares only part of DTRIssuerStore is
// answered with none; New refuses such a store (checkStore).
func DTRIssuersOf(s Store) (DTRIssuerStore, bool) {
	if c, ok := s.(DTRIssuerStore); ok {
		return c, true
	}
	if st, ok := memPAStateOf(s); ok && partialDTRIssuerStore(s) == "" {
		return st.dtrIssuers, true
	}
	return nil, false
}

// dtrIssuers returns this gateway's record: the configured Store's own, and
// otherwise the in-memory default the continuation store also falls back to.
func (g *Gateway) dtrIssuers() (DTRIssuerStore, bool) {
	if cs, ok := DTRIssuersOf(g.cfg.Store); ok {
		return cs, true
	}
	fallback := g.fallbackStore.Load()
	if fallback == nil {
		fresh := NewMemStore()
		if g.fallbackStore.CompareAndSwap(nil, fresh) {
			fallback = fresh
		} else {
			fallback = g.fallbackStore.Load()
		}
	}
	return DTRIssuersOf(fallback)
}

// issuedCanonicals reads, by structure, the canonical of each Questionnaire
// and ValueSet that is a top-level entry of a Bundle in doc (a package
// bundle at every pa.dtr line, whatever the Parameters around it name it), and
// of each Questionnaire contained directly in a QuestionnaireResponse that is
// such an entry: the adaptive questionnaire an adaptive package starts its
// client from (SDC), which its rounds name. Any other contained resource, or
// one whose url is not a string, is not read; a version that is not a string
// is read as none. At most MaxDTRIssuersPerAnswer distinct keys are returned.
func issuedCanonicals(doc *relay.Document) []DTRIssuerKey {
	parent := documentParents(doc)
	// Questionnaires first, so the bound never drops the canonical a round
	// names for the libraries and value sets beside it.
	var questionnaires, others []relay.NodeID
	for n := relay.NodeID(0); int(n) < doc.Len(); n++ {
		if doc.Kind(n) != relay.KindObject || !dtrIssuedResourceTypes[docText(doc, n, "resourceType")] {
			continue
		}
		if !topLevelEntry(doc, parent, n) && !containedInTopLevelResponse(doc, parent, n) {
			continue
		}
		if docText(doc, n, "resourceType") == "Questionnaire" {
			questionnaires = append(questionnaires, n)
		} else {
			others = append(others, n)
		}
	}
	seen := map[DTRIssuerKey]bool{}
	var out []DTRIssuerKey
	for _, n := range append(questionnaires, others...) {
		u, ok := doc.Member(n, "url")
		if !ok || doc.Kind(u) != relay.KindString {
			continue
		}
		url, err := doc.StringValue(u)
		if err != nil {
			continue
		}
		k := DTRIssuerKey{URL: url}
		if v, ok := doc.Member(n, "version"); ok && doc.Kind(v) == relay.KindString {
			if version, err := doc.StringValue(v); err == nil {
				k.Version = version
			}
		}
		if !ValidDTRIssuerKey(k) || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
		if len(out) == MaxDTRIssuersPerAnswer {
			break
		}
	}
	return out
}

// containedInTopLevelResponse reports whether n is a Questionnaire in the
// contained array of a QuestionnaireResponse that is a top-level Bundle entry.
func containedInTopLevelResponse(doc *relay.Document, parent []relay.NodeID, n relay.NodeID) bool {
	if docText(doc, n, "resourceType") != "Questionnaire" {
		return false
	}
	arr := parent[n]
	if arr < 0 || doc.Kind(arr) != relay.KindArray {
		return false
	}
	qr := parent[arr]
	if qr < 0 || doc.Kind(qr) != relay.KindObject || docText(doc, qr, "resourceType") != "QuestionnaireResponse" {
		return false
	}
	if c, ok := doc.Member(qr, "contained"); !ok || c != arr {
		return false
	}
	return topLevelEntry(doc, parent, qr)
}

// recordDTRIssuers records the canonicals of a package answer this gateway
// carried from payer at line, in one store call, before the answer is
// written: a client that posts its first round the moment it has the package
// must find the record. Recording is best-effort: an answer that cannot be
// read records nothing, and a store failure is logged and counted, never
// returned, so the client's answer is carried unchanged whatever the record
// does (a stalled durable store holds it for at most the store's one timeout,
// the retention sweep included).
// A canonical not recorded reads unknown later, which refuses a round as
// before the record. Known limit: a write lost to a store failure cannot mark
// a conflict, so a canonical a second payer's package carried during the
// failure stays the first payer's.
func (g *Gateway) recordDTRIssuers(answer []byte, payer, line string) {
	if payer == "" || line == "" || len(answer) == 0 {
		return
	}
	d, err := relay.Doc(relay.NewBody(answer, relay.OriginPeerFrame))
	if err != nil {
		return
	}
	keys := issuedCanonicals(d)
	if len(keys) == 0 {
		return
	}
	store, ok := g.dtrIssuers()
	if !ok {
		return
	}
	if err := store.RecordDTRIssuers(keys, DTRIssuerRecord{Payer: payer, Line: line}); err != nil {
		log.Printf("gateway: dtr issuer record: %v", err)
		// A full in-memory record is a bound reached, not a store failure.
		if !errors.Is(err, ErrDTRIssuerFull) {
			g.noteStoreError(storeErrDTRIssuer)
		}
	}
}

// roundCanonicals reads the canonicals a $next-question round names for its
// Questionnaire, by structure: the QuestionnaireResponse's questionnaire when
// it is an absolute canonical (url, then "|version"), and the url and version
// of each Questionnaire anywhere in the round, contained ones included. A
// round naming more than MaxDTRIssuersPerAnswer distinct canonicals, more
// than one package answer records, is reported over (the keys are then
// incomplete and not to be routed by): each one read is a store lookup.
func roundCanonicals(doc *relay.Document) (keys []DTRIssuerKey, over bool) {
	seen := map[DTRIssuerKey]bool{}
	var out []DTRIssuerKey
	add := func(k DTRIssuerKey) {
		if ValidDTRIssuerKey(k) && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for n := relay.NodeID(0); int(n) < doc.Len(); n++ {
		if len(out) > MaxDTRIssuersPerAnswer {
			return nil, true
		}
		if doc.Kind(n) != relay.KindObject {
			continue
		}
		switch docText(doc, n, "resourceType") {
		case "QuestionnaireResponse":
			q, ok := doc.Member(n, "questionnaire")
			if !ok || doc.Kind(q) != relay.KindString {
				continue
			}
			v, err := doc.StringValue(q)
			if err != nil || !strings.Contains(v, "://") {
				continue
			}
			url, version, _ := strings.Cut(v, "|")
			add(DTRIssuerKey{URL: url, Version: version})
		case "Questionnaire":
			u, ok := doc.Member(n, "url")
			if !ok || doc.Kind(u) != relay.KindString {
				continue
			}
			url, err := doc.StringValue(u)
			if err != nil {
				continue
			}
			k := DTRIssuerKey{URL: url}
			if v, ok := doc.Member(n, "version"); ok && doc.Kind(v) == relay.KindString {
				if version, err := doc.StringValue(v); err == nil {
					k.Version = version
				}
			}
			add(k)
		}
	}
	if len(out) > MaxDTRIssuersPerAnswer {
		return nil, true
	}
	return out, false
}

// errDTRIssuerUnavailable: the record could not be read, so the round names
// no payer this gateway can know. Never read as unknown.
var errDTRIssuerUnavailable = errors.New("the record of which payer issued the questionnaire could not be read")

// errDTRIssuerTooManyCanonicals: the round names more canonicals than one
// package answer records, so no lookup of them can name one payer; none is
// looked up.
var errDTRIssuerTooManyCanonicals = errors.New("the round names more questionnaire canonicals than a package records")

// roundIssuer resolves the payer that issued a round's Questionnaire from the
// canonicals it names (canonicalsIssuer, each matched by its url and version).
// A round naming more canonicals than a package records, with none looked up,
// is errDTRIssuerTooManyCanonicals.
func (g *Gateway) roundIssuer(doc *relay.Document) (DTRIssuerRecord, DTRIssuerLookup, error) {
	keys, over := roundCanonicals(doc)
	if over {
		return DTRIssuerRecord{}, DTRIssuerNone, errDTRIssuerTooManyCanonicals
	}
	rec, look, _, err := g.canonicalsIssuer(keys, false)
	return rec, look, err
}

// canonicalsIssuer resolves the payer that issued the canonicals a call names:
// found only when every canonical the record holds names one payer (the first
// found's line is kept; the call is framed at its own route's line). A
// conflicted canonical, or two canonicals naming two payers, name no one payer
// (conflicted); none the record holds is unknown (none). With byURL, a
// canonical named with no version is matched by its url alone, across every
// version recorded (LookupDTRIssuerURL, when the record is a
// DTRIssuerURLStore; a record that is not holds no url alone, so the
// canonical is unknown), and match is then ExchangeIssuerMatchURL; otherwise each is matched by its url and version
// (LookupDTRIssuer), and match is ExchangeIssuerMatchCanonical. A store
// failure is returned as errDTRIssuerUnavailable.
func (g *Gateway) canonicalsIssuer(keys []DTRIssuerKey, byURL bool) (rec DTRIssuerRecord, look DTRIssuerLookup, match string, err error) {
	if len(keys) == 0 {
		return DTRIssuerRecord{}, DTRIssuerNone, "", nil
	}
	store, ok := g.dtrIssuers()
	if !ok {
		return DTRIssuerRecord{}, DTRIssuerNone, "", nil
	}
	var (
		found DTRIssuerRecord
		have  bool
	)
	match = ExchangeIssuerMatchCanonical
	for _, k := range keys {
		var (
			r   DTRIssuerRecord
			l   DTRIssuerLookup
			err error
		)
		urlOnly := byURL && k.Version == ""
		if urlOnly {
			if byURLStore, ok := store.(DTRIssuerURLStore); ok {
				r, l, err = byURLStore.LookupDTRIssuerURL(k.URL)
			} else {
				l = DTRIssuerNone
			}
		} else {
			r, l, err = store.LookupDTRIssuer(k)
		}
		if err != nil {
			log.Printf("gateway: dtr issuer lookup: %v", err)
			g.noteStoreError(storeErrDTRIssuer)
			return DTRIssuerRecord{}, DTRIssuerNone, "", errDTRIssuerUnavailable
		}
		switch l {
		case DTRIssuerConflicted:
			return DTRIssuerRecord{}, DTRIssuerConflicted, "", nil
		case DTRIssuerFound:
			// One payer is one issuer, whatever lines its packages were
			// carried at: the line a call is framed at is its own route's.
			if have && r.Payer != found.Payer {
				return DTRIssuerRecord{}, DTRIssuerConflicted, "", nil
			}
			if !have {
				found, have = r, true
			}
			if urlOnly {
				match = ExchangeIssuerMatchURL
			}
		}
	}
	if !have {
		return DTRIssuerRecord{}, DTRIssuerNone, "", nil
	}
	return found, DTRIssuerFound, match, nil
}
