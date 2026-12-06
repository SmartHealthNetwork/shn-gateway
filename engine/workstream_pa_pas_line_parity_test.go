//go:build !shn_coreonly

package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// pasLineParitySummary is what a PAS submit the provider's ingress carries
// leaves behind, with the values a run mints (times, ids) taken out: the
// answer's status, the observer events, the exchange record, and the request
// as the payer receives it (its frame and the line it names included). It is
// the state the line the leg is carried at decides.
func pasLineParitySummary(t *testing.T, peerLines []string) string {
	t.Helper()
	body := `{"resourceType":"Bundle","type":"collection","entry":[` + strings.Join([]string{
		`{"resource":{"resourceType":"Claim","use":"preauthorization","patient":{"reference":"Patient/MBR-COVERED"}}}`,
		`{"resource":{"resourceType":"Patient","id":"MBR-COVERED"}}`,
		`{"resource":{"resourceType":"ServiceRequest","subject":{"reference":"Patient/MBR-COVERED"}}}`,
		`{"resource":{"resourceType":"Coverage","id":"cov1","beneficiary":{"reference":"Patient/MBR-COVERED"},"payor":[{"identifier":{"system":"urn:oid:2.16.840.1.113883.6.300","value":"00001"}}]}}`,
	}, ",") + `]}`
	env := newInProcessExchange(t)
	env.originator.cfg.ConformanceEnforcement = EnforcementNone
	declareRecipientVersions(t, env, peerLines)
	// The payer reads the request frame, so the line the leg is carried at
	// is named in the request it receives (its contract-version header).
	entry, _ := env.originator.cfg.Reg.Lookup(env.payerID)
	entry.RequestFrames = []string{shnsdk.RequestFrameV1}
	env.originator.cfg.Reg.Set(env.payerID, entry)
	evs := lockedEvents(env)
	var mu sync.Mutex
	var records []ExchangeRecord
	env.originator.cfg.ExchangeObserved = func(r ExchangeRecord) { mu.Lock(); records = append(records, r); mu.Unlock() }
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/Claim/$submit", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/fhir+json")
	env.originator.ingressRoute(RoutePAS)(rec, req)
	corr := env.lastCorrelation()
	// leg.certified comes from the certification goroutine, whenever it runs:
	// left out, as it is no part of what the line decides.
	var events []ObserverEvent
	for _, e := range evs.all() {
		if e.Kind != "leg.certified" {
			events = append(events, e)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	scrub := func(v any) any {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var m any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		var walk func(any) any
		walk = func(x any) any {
			switch y := x.(type) {
			case map[string]any:
				for k, v := range y {
					switch k {
					case "Time", "Start", "CorrelationID", "Trace", "CallID", "Elapsed", "Duration", "LegID", "Ends", "RequestCiphertextHash", "ResponseCiphertextHash":
						delete(y, k)
					case "IssuerMatch":
						// A field the record gained after the pinned summaries
						// (a plain DTR base's routing), which a PAS submit
						// never sets: absent from the summary unless set.
						if v == "" {
							delete(y, k)
						} else {
							y[k] = walk(v)
						}
					default:
						y[k] = walk(v)
					}
				}
			case []any:
				for i := range y {
					y[i] = walk(y[i])
				}
			case string:
				if corr != "" {
					return strings.ReplaceAll(y, corr, "<corr>")
				}
			}
			return x
		}
		return walk(m)
	}
	kinds := make([]string, 0, len(events))
	for _, e := range events {
		kinds = append(kinds, e.Kind)
	}
	sort.Strings(kinds)
	sent := strings.ReplaceAll(string(env.lastRequestPayload()), corr, "<corr>")
	out, err := json.Marshal(map[string]any{
		"status": rec.Code, "kinds": kinds, "events": scrub(events), "records": scrub(records), "sent": sent,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// The line a PAS submit is carried at, selected once at the ingress and
// handed to OriginateLeg, leaves the state OriginateLeg's own selection left:
// at a line both declare, and at a pair sharing none (carried at this
// gateway's own line), the answer, the events, the exchange record and the
// request the payer receives are the same as a selection OriginateLeg made.
// The expected summaries are the provider's ingress on the commit before
// the line was handed on (the same input, the same harness).
func TestPAS_TheLineHandedToOriginateLegLeavesTheSameState(t *testing.T) {
	for name, lines := range map[string][]string{
		"a shared line":  {"pa.pas@2.0", "pa.crd@2.0", "pa.dtr@2.0"},
		"no shared line": {"pa.pas@2.2", "pa.crd@2.2", "pa.dtr@2.2"},
	} {
		t.Run(name, func(t *testing.T) {
			got := pasLineParitySummary(t, lines)
			t.Logf("PARITY %s %s", name, got)
			sum := sha256.Sum256([]byte(got))
			if h := hex.EncodeToString(sum[:]); h != pasLineParityWant[name] {
				t.Fatalf("state differs from OriginateLeg's own selection (summary sha256 %s, want %s):\n%s", h, pasLineParityWant[name], got)
			}
		})
	}
}

// pasLineParityWant is each summary's sha256 on the commit before the line
// was handed on, and on main, which agree: the request the payer receives
// names pa.pas@2.0 in both (the shared line; this gateway's own, carried).
// The record's fields for a request's preferences not carried and an answer's
// stated edits (empty here) are part of each summary; without them the sums
// are the ones before those fields (1c11795b..., 7415da60...).
var pasLineParityWant = map[string]string{
	"a shared line":  "d278bdd8b9cacf7af9f9fe27c5ac1512140f7e694876ae1b5b39b26585f55f4f",
	"no shared line": "83ef1a2821cce3562a705ffdcacfb9a5685cfb293be4790d65b0ffea014434f0",
}

// pasLineEventLog is the observer events a gateway emits, held under a lock: the
// certification goroutine emits as the request goroutine does.
type pasLineEventLog struct {
	mu  sync.Mutex
	evs []ObserverEvent
}

func (l *pasLineEventLog) all() []ObserverEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]ObserverEvent(nil), l.evs...)
}

func (l *pasLineEventLog) ofKind(kind string) []ObserverEvent {
	var out []ObserverEvent
	for _, e := range l.all() {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// lockedEvents captures env's originator's observer events under a lock.
func lockedEvents(env *inProcessExchange) *pasLineEventLog {
	l := &pasLineEventLog{}
	env.originator.cfg.Observer = func(e ObserverEvent) {
		l.mu.Lock()
		l.evs = append(l.evs, e)
		l.mu.Unlock()
	}
	return l
}
