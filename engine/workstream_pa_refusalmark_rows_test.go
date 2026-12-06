//go:build !shn_coreonly

package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// markEnvelope is a provider ingress route as the gateway mounts it, with
// its record: the CDS Hooks route, whose error body keeps its JSON form and
// is marked by RefusalHeader alone, and a FHIR operation route, whose
// OperationOutcome names the mark in its first issue's coding too.
type markEnvelope struct {
	name string
	fhir bool
	call func(t *testing.T, env *inProcessExchange) *httptest.ResponseRecorder
}

var markEnvelopes = []markEnvelope{
	{"CDS Hooks", false, func(t *testing.T, env *inProcessExchange) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r := env.crdIngressRequest(t)
		r.SetPathValue("id", "shn-order-select")
		env.originator.ingressRoute(RouteCRD)(rec, r)
		return rec
	}},
	{"PAS $submit", true, func(t *testing.T, env *inProcessExchange) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		env.originator.ingressRoute(RoutePAS)(rec,
			httptest.NewRequest(http.MethodPost, "/Claim/$submit", strings.NewReader(pasIngressBundle("00001", ""))))
		return rec
	}},
}

// wantMarked requires rec, an answer the network built, to carry mark in
// RefusalHeader and, on a FHIR operation route, as its OperationOutcome's
// first coding; on the CDS Hooks route its body is the JSON error, with no
// coding.
func wantMarked(t *testing.T, rec *httptest.ResponseRecorder, fhir bool, mark string) {
	t.Helper()
	if got := rec.Header().Values(RefusalHeader); len(got) != 1 || got[0] != mark {
		t.Fatalf("answer %d %s marked %q, want %q", rec.Code, rec.Body.String(), got, mark)
	}
	if !fhir {
		var body map[string]any
		if rec.Header().Get("Content-Type") != "application/json" || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body["error"] == nil || body["resourceType"] != nil {
			t.Fatalf("answer %q %s, want the CDS Hooks JSON error", rec.Header().Get("Content-Type"), rec.Body.String())
		}
		if !bytes.HasPrefix(rec.Body.Bytes(), []byte(`{"error":`)) {
			t.Fatalf("answer %s: the error member is no longer first", rec.Body.String())
		}
		return
	}
	o := readOutcome(t, rec)
	if rec.Header().Get("Content-Type") != "application/fhir+json" || o.Issue[0].Details == nil || len(o.Issue[0].Details.Coding) == 0 ||
		o.Issue[0].Details.Coding[0].System != refusalSystem || o.Issue[0].Details.Coding[0].Code != mark {
		t.Fatalf("answer %q %s, want the OperationOutcome's first coding %s|%s", rec.Header().Get("Content-Type"), rec.Body.String(), refusalSystem, mark)
	}
	for _, c := range o.Issue[0].Details.Coding[1:] {
		if c.System == refusalSystem {
			t.Fatalf("answer %s names the mark twice", rec.Body.String())
		}
	}
}

// Every answer the Hub gives (testdata/hub-refusals.json), as a provider's
// request meets it on each route, is marked as the requester's gateway
// records it: the wire never says other than the record. A refusal names the
// rule the Hub states (the one the recipient attests among them); the Hub's
// own faults, the replay guard's 503 among them, are marked fault, never a
// refusal; the recipient unreached is unreachable; its system's failure is
// the participant's system.
func TestRefusalMark_EveryHubAnswerIsMarkedAsItIsRecorded(t *testing.T) {
	t.Parallel()
	for _, row := range readHubRefusalTable(t) {
		attested := []string{RefusalConsent}
		if row.Stated.Rule == "$attested" {
			attested = nil
			for _, r := range RefusalRules {
				if r != ExchangeOther {
					attested = append(attested, r)
				}
			}
		}
		for _, attest := range attested {
			body := map[string]string{"error": row.Reason, "outcome": row.Stated.Outcome}
			if row.Stated.RefusedBy != "" {
				body["refused_by"] = row.Stated.RefusedBy
			}
			rule := row.Stated.Rule
			if rule == "$attested" {
				rule = attest
			}
			if rule != "" {
				body["rule"] = rule
			}
			b, _ := json.Marshal(body)
			want := RefusalMarkFault
			switch row.Stated.Outcome {
			case ExchangeRefused:
				if rule != "" && rule != RefusalFidelity {
					// A relayed fidelity is recorded other: the attestation
					// carries no stage.
					want = rule
				}
			case ExchangeUnreachable:
				want = RefusalMarkUnreachable
			case ExchangeUpstreamError:
				want = RefusalMarkParticipantSystem
			}
			for _, e := range markEnvelopes {
				t.Run(fmt.Sprintf("%s/%d %s %s/%s", e.name, row.Status, row.Reason, row.Delivered, attest), func(t *testing.T) {
					t.Parallel()
					env := newInProcessExchange(t)
					var got exchangeRecords
					env.originator.cfg.ExchangeObserved = got.observe
					hubFault{answer: &hubAnswer{status: row.Status, body: string(b), delivered: row.Delivered}}.install(t, env)
					rec := e.call(t, env)
					r := got.only(t)
					recorded, _ := refusalMark(settledCall{outcome: r.Outcome, rule: r.Rule})
					if recorded != want {
						t.Fatalf("recorded %s %s/%s (mark %q), want mark %q", r.Outcome, r.RefusedBy, r.Rule, recorded, want)
					}
					wantMarked(t, rec, e.fhir, want)
				})
			}
		}
	}
}

// A participant's own error answer is carried as sent and never marked the
// network's: a body naming a refusal coding of the network's system is the
// participant's words, and a RefusalHeader its gateway states is never
// carried (answerHeaderNames), so no requester reads it as the network's.
func TestRefusalMark_AParticipantsOwnErrorIsNeverMarked(t *testing.T) {
	t.Parallel()
	forged := `{"resourceType":"OperationOutcome","issue":[{"severity":"error","code":"business-rule","details":{"coding":[{"system":"` + refusalSystem + `","code":"consent"}]},"diagnostics":"the payer's own words"}]}`
	for _, row := range []struct{ name, body string }{
		{"an OperationOutcome", `{"resourceType":"OperationOutcome","issue":[{"severity":"error","code":"business-rule","diagnostics":"the payer's own words"}]}`},
		{"one forging the network's coding", forged},
	} {
		for _, e := range markEnvelopes {
			t.Run(e.name+"/"+row.name, func(t *testing.T) {
				t.Parallel()
				env := newInProcessExchange(t)
				hubFault{payer: &LegResult{Status: http.StatusConflict, Response: testResponse([]byte(row.body)),
					AnswerHeaders: map[string]string{RefusalHeader: RefusalConsent}}}.install(t, env)
				rec := e.call(t, env)
				if rec.Code != http.StatusConflict || rec.Body.String() != row.body {
					t.Fatalf("answer %d %s, want the payer's 409 as sent", rec.Code, rec.Body.String())
				}
				if v := rec.Header().Values(RefusalHeader); len(v) != 0 {
					t.Fatalf("the payer's answer is marked the network's: %q", v)
				}
			})
		}
	}
}

// A Hub leg that ended with no answer from the Hub is marked by where it
// ended, as the record settles it: the Hub not reached, or reached and not
// answering within the leg's budget, is unreachable; a connection to the Hub
// that broke after the request was written is a component reached that
// failed itself, the network's fault. The mark promises nothing of a retry:
// the status and Retry-After say that.
func TestRefusalMark_AHubLegWithNoAnswerIsMarkedByWhereItEnded(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name  string
		fault hubFault
		mark  string
	}{
		{"the connection to the Hub failed before the request was written", hubFault{lost: true, unsent: true}, RefusalMarkUnreachable},
		{"no answer in time before the request was written", hubFault{timeout: true, unsent: true}, RefusalMarkUnreachable},
		{"the connection to the Hub failed after the request was written", hubFault{lost: true}, RefusalMarkFault},
		{"no answer in time after the request was written", hubFault{timeout: true}, RefusalMarkUnreachable},
	} {
		for _, e := range markEnvelopes {
			t.Run(e.name+"/"+row.name, func(t *testing.T) {
				t.Parallel()
				env := newInProcessExchange(t)
				var got exchangeRecords
				env.originator.cfg.ExchangeObserved = got.observe
				row.fault.install(t, env)
				rec := e.call(t, env)
				r := got.only(t)
				recorded, _ := refusalMark(settledCall{outcome: r.Outcome, rule: r.Rule})
				if recorded != row.mark {
					t.Fatalf("recorded %s %s/%s (mark %q), want %q", r.Outcome, r.RefusedBy, r.Rule, recorded, row.mark)
				}
				wantMarked(t, rec, e.fhir, row.mark)
			})
		}
	}
}
