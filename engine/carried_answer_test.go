//go:build !shn_coreonly

package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// carriedAnswerLeg is one provider-ingress leg whose payer answer the gateway
// carries for its own participant's system: the request its system sends and the
// handler that serves it.
type carriedAnswerLeg struct {
	leg    string
	body   func(t *testing.T) string
	answer func(t *testing.T) []byte
	route  string
	path   string
}

func carriedAnswerLegs() []carriedAnswerLeg {
	update := func(t *testing.T) string { return string(readConformantGolden(t, "pas-update-request.json")) }
	submitAnswer := func(*testing.T) []byte { return levelPASPayerAnswer }
	return []carriedAnswerLeg{
		{"pas-claim", func(*testing.T) string { return pasIngressBundle("00001", "") }, submitAnswer, RoutePAS, "/Claim/$submit"},
		{"pas-claim-update", update, submitAnswer, RoutePAS, "/Claim/$submit"},
		{"pas-claim-inquire", func(t *testing.T) string { return levelInquiry(t, "MBR-COVERED", "MBR-COVERED") }, levelInquiryPayerAnswer, RoutePASInquire, "/Claim/$inquire"},
	}
}

// carriedAnswerLegsAt are carriedAnswerLegs at PAS line: at 2.0 the legs as
// they have always run; at a later line each request is the one built at that
// line (the Originator's builders) and the payer answers with that line's
// messages (pendedAnswerAt, decidedInquiryAnswerAt).
func carriedAnswerLegsAt(line string) []carriedAnswerLeg {
	if line == "2.0" {
		return carriedAnswerLegs()
	}
	pended := func(t *testing.T) []byte { return pendedAnswerAt(t, line) }
	return []carriedAnswerLeg{
		{"pas-claim", func(t *testing.T) string {
			return string(originatorBuiltConformantBundleAtLine(t, line, "MBR-COVERED"))
		}, pended, RoutePAS, "/Claim/$submit"},
		{"pas-claim-update", func(t *testing.T) string {
			return string(originatorBuiltConformantUpdateBundleAtLine(t, line, "convergence-pas-update-0001", "convergence-pas-submit-0001"))
		}, pended, RoutePAS, "/Claim/$submit"},
		{"pas-claim-inquire", func(t *testing.T) string { return string(originatorBuiltInquiryBundleAtLine(t, line, "MBR-COVERED")) },
			func(t *testing.T) []byte {
				return decidedInquiryAnswerAt(t, line, shnsdk.PASItemTraceSystem, "trace-1")
			}, RoutePASInquire, "/Claim/$inquire"},
	}
}

// atPASLineFor makes the harness's provider gateway and its payer a pair at
// PAS line. At 2.0 it changes nothing: the pair is as the harness has always
// built it (neither declares a set: the library default line; the payer reads
// no request frame, so each request is sent bare). At a later line each
// declares that line alone, and the payer reads request frames, so the leg it
// receives names the line it was routed at (wantLegAtPASLine).
func atPASLineFor(t *testing.T, line string) func(*Gateway) {
	return func(g *Gateway) {
		if line == "2.0" {
			return
		}
		payer, ok := g.cfg.Reg.Lookup("payer")
		if !ok {
			t.Fatal("fixture: the payer is not in the registry")
		}
		payer.RequestFrames = []string{shnsdk.RequestFrameV1}
		tok := "pa.pas@" + line
		g.cfg.DeclaredContractVersions = []string{tok}
		payer.ContractVersions = []string{tok}
		g.cfg.Reg.Set("payer", payer)
	}
}

// wantLegAtPASLine asserts the leg ran at PAS line, from what the run
// produced, never from what it was asked: the sealed request the payer
// received states that line's contract token in its frame, and the provider
// gateway's record of the call, where it names a line (a carried PAS leg's
// record names none), names that one and records nothing carried to another
// line. A leg that fell back to another line fails here.
//
// At 2.0, the default line, the line is not asserted: the harness's pair at
// 2.0 (atPASLineFor) sends each request bare, as it always has, so the
// request names no line, and a carried PAS leg's record names none. Framing
// the request to name it would change the 2.0 run. At 2.0 it asserts only that
// the request was sent bare and that the record carries nothing across lines.
func wantLegAtPASLine(t *testing.T, env *inProcessExchange, xr ExchangeRecord, line string) {
	t.Helper()
	if (xr.ContractLine != "" && xr.ContractLine != line) || len(xr.LineCarried) != 0 {
		t.Fatalf("the provider gateway's record says the leg ran at PAS %q (carried %v), want %s", xr.ContractLine, xr.LineCarried, line)
	}
	sent := env.lastRequestPayload()
	if line == "2.0" {
		if shnsdk.IsFramed(sent) {
			t.Fatal("at 2.0 the harness sends the request bare, and this one was framed")
		}
		return
	}
	if !shnsdk.IsFramed(sent) {
		t.Fatal("the payer received a bare request: it names no line")
	}
	hdr, _, err := shnsdk.DecodeHTTPFrame(sent)
	if err != nil {
		t.Fatalf("decode the sealed request frame: %v", err)
	}
	if got := hdr.Headers[shnsdk.FrameHeaderContractVersion]; got != "pa.pas@"+line {
		t.Fatalf("the sealed request states %q, want pa.pas@%s", got, line)
	}
}

// wantResponseBundlesBeginWithClaimResponse asserts each PAS response Bundle
// answer holds begins with a ClaimResponse: answer itself, or each Bundle a
// Parameters answer returns (2.2.1's $inquire).
func wantResponseBundlesBeginWithClaimResponse(t *testing.T, answer []byte) {
	t.Helper()
	type bundle struct {
		ResourceType string `json:"resourceType"`
		Entry        []struct {
			Resource struct {
				ResourceType string `json:"resourceType"`
			} `json:"resource"`
		} `json:"entry"`
	}
	var top struct {
		bundle
		Parameter []struct {
			Resource *bundle `json:"resource"`
		} `json:"parameter"`
	}
	if err := json.Unmarshal(answer, &top); err != nil {
		t.Fatal(err)
	}
	bundles := []bundle{top.bundle}
	if top.ResourceType == "Parameters" {
		bundles = nil
		for _, p := range top.Parameter {
			if p.Resource != nil {
				bundles = append(bundles, *p.Resource)
			}
		}
	}
	if len(bundles) == 0 {
		t.Fatal("fixture: the answer holds no response Bundle")
	}
	for i, b := range bundles {
		if b.ResourceType != "Bundle" || len(b.Entry) == 0 || b.Entry[0].Resource.ResourceType != "ClaimResponse" {
			t.Fatalf("fixture: response Bundle %d does not begin with a ClaimResponse", i)
		}
	}
}

// carriedAnswerRun serves leg at level with validator judging the payer's answer,
// and returns the EHR's answer, the payer answer's ingress findings and the
// exchange record.
func carriedAnswerRun(t *testing.T, leg carriedAnswerLeg, level ConformanceEnforcement, profile string, validator shnsdk.Validator, tune ...func(*Gateway)) (*inProcessExchange, *httptest.ResponseRecorder, []ConformanceFinding, ExchangeRecord, []byte) {
	t.Helper()
	answer := leg.answer(t)
	env := newInProcessExchange(t)
	env.originator.cfg.ConformanceEnforcement = level
	declareOriginationProfile(env.originator, profile)
	env.originator.cfg.Validator = validator
	for _, f := range tune {
		f(env.originator)
	}
	env.payerReturns(LegResult{Response: testResponse(answer)})
	var mu sync.Mutex
	var findings []ConformanceFinding
	env.originator.cfg.Observer = func(e ObserverEvent) {
		var f ConformanceFinding
		if e.Kind == ConformanceObservedEvent && json.Unmarshal([]byte(e.Detail), &f) == nil && f.Kind == string(KindFHIRIngress) {
			mu.Lock()
			findings = append(findings, f)
			mu.Unlock()
		}
	}
	var got exchangeRecords
	env.originator.cfg.ExchangeObserved = got.observe
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, leg.path, strings.NewReader(leg.body(t)))
	req.Header.Set("Content-Type", "application/fhir+json")
	env.originator.ingressRoute(leg.route)(rec, req)
	env.originator.drainObserveChecks()
	mu.Lock()
	defer mu.Unlock()
	return env, rec, append([]ConformanceFinding(nil), findings...), got.only(t), answer
}

// The answer a payer gives to a PAS submit, update or inquiry that this gateway
// carries for its own participant's system is validated at the gateway's level,
// against the candidate lines: relayed unchecked at none, relayed and recorded at
// observe, refused at structural for a structural defect (a deeper one is recorded
// and relayed) and at strict. An answer that conforms to no line is therefore not
// carried silently where the participant asked for checking.
func TestPASIngress_CarriedAnswerIsValidatedAtTheLevel(t *testing.T) {
	t.Parallel()
	structural := &shnsdk.Issue{Severity: "error", Code: "structure", MessageID: "Extension_EXTP_Context_Wrong"}
	deeper := &shnsdk.Issue{Severity: "error", Code: "processing", MessageID: "Terminology_TX_NoValid_1_CC"}
	for _, leg := range carriedAnswerLegs() {
		for _, row := range []struct {
			level   ConformanceEnforcement
			issue   *shnsdk.Issue
			refused bool
		}{
			{EnforcementNone, structural, false},
			{EnforcementObserve, structural, false},
			{EnforcementStructural, deeper, false},
			{EnforcementStructural, structural, true},
			{EnforcementStrict, deeper, true},
		} {
			t.Run(leg.leg+"/"+row.level.String()+"/"+row.issue.MessageID, func(t *testing.T) {
				v := &shnsdk.FakeValidator{RejectIfContains: `"ClaimResponse"`, RejectIssue: row.issue}
				env, rec, findings, xr, answer := carriedAnswerRun(t, leg, row.level, "", v)
				if env.routeHitCount() != 1 {
					t.Fatalf("the request must be carried once, network hits %d", env.routeHitCount())
				}
				if row.refused {
					// The payer answered, with an answer verified as its own, so the
					// refusal states it delivered yes, its status and text as before.
					wantDeliveredOutcome(t, rec, http.StatusBadGateway, deliveredYes, "ingress validation failed")
					wantRefusal(t, xr, http.StatusBadGateway, RefusedByProviderGateway, RefusalConformance)
					if o := lastLegOutcome(t, env.originator); o != "error" {
						t.Fatalf("a refused answer's leg is recorded error, got %q", o)
					}
				} else if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), relayedPASAnswer(t, answer)) ||
					len(rec.Header().Values(HubDeliveredHeader)) > 0 {
					t.Fatalf("answer %d delivered=%q %s, want the payer's answer relayed exactly, stating no delivery", rec.Code,
						rec.Header().Get(HubDeliveredHeader), rec.Body)
				}
				if row.level == EnforcementNone {
					if len(findings) != 0 {
						t.Fatalf("at none nothing is checked or recorded, got %+v", findings)
					}
					return
				}
				want := map[bool]string{true: "refused", false: "relayed"}[row.refused]
				if len(findings) != 1 || findings[0].Decision != want || findings[0].LegType != leg.leg ||
					findings[0].Whose != "peer" || findings[0].Seam != "provider-ingress" {
					t.Fatalf("want one %s finding on %s from the peer at the provider ingress, got %+v", want, leg.leg, findings)
				}
			})
		}
	}
}

// A conformant answer is carried exactly at every level, and recorded at no level,
// at every PAS line, each response Bundle beginning with its ClaimResponse.
func TestPASIngress_CarriedConformantAnswerIsCarriedAtEveryLevel(t *testing.T) {
	t.Parallel()
	for _, line := range pasLines {
		for _, leg := range carriedAnswerLegsAt(line) {
			for _, level := range allLevels {
				t.Run(leg.leg+"/"+line+"/"+level.String(), func(t *testing.T) {
					env, rec, findings, xr, answer := carriedAnswerRun(t, leg, level, "", shnsdk.NewFakeValidator(), atPASLineFor(t, line))
					wantLegAtPASLine(t, env, xr, line)
					wantResponseBundlesBeginWithClaimResponse(t, answer)
					if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), relayedPASAnswer(t, answer)) {
						t.Fatalf("answer %d %s, want the payer's answer relayed exactly", rec.Code, rec.Body)
					}
					for _, f := range findings {
						if f.Decision != "relayed" || len(f.Issues) != 0 {
							t.Fatalf("a conformant answer records no defect, got %+v", findings)
						}
					}
				})
			}
		}
	}
}

// The carried check judges a reference payer's answer, on an origination lane that
// relays reference-payer bytes too, as it judges every payer's: a participant that
// asks its gateway to judge what it receives has every answer judged, unless it
// lists the payer. The submit names payer 00001, a reference payer identity.
func TestPASIngress_CarriedAnswerSkipsNoReferencePayer(t *testing.T) {
	t.Parallel()
	if !slices.Contains(ReferencePayerIdentities(), shnsdk.PayerIdentifier{System: referencePayerSystem, Value: "00001"}) || !relaysReferencePayerBytes("demo") {
		t.Fatal("fixture: 00001 must be a reference payer and demo a lane that relays its bytes")
	}
	for _, leg := range carriedAnswerLegs() {
		t.Run(leg.leg, func(t *testing.T) {
			v := &shnsdk.FakeValidator{RejectIfContains: `"ClaimResponse"`}
			_, rec, findings, _, _ := carriedAnswerRun(t, leg, EnforcementStrict, "demo", v)
			if rec.Code != http.StatusBadGateway || len(findings) != 1 || findings[0].Decision != "refused" {
				t.Fatalf("at strict the reference payer's invalid answer is refused: %d %s %+v", rec.Code, rec.Body, findings)
			}
		})
	}
}

// A check that could not run is the gateway's own failure at strict (500), never
// the payer's; below strict the answer is relayed.
func TestPASIngress_CarriedAnswerCheckUnavailable(t *testing.T) {
	t.Parallel()
	for _, leg := range carriedAnswerLegs() {
		for _, level := range []ConformanceEnforcement{EnforcementObserve, EnforcementStrict} {
			t.Run(leg.leg+"/"+level.String(), func(t *testing.T) {
				_, rec, _, _, answer := carriedAnswerRun(t, leg, level, "", &shnsdk.FakeValidator{Err: errors.New("validator down")})
				if level == EnforcementStrict {
					// The gateway's own failure, after the payer answered: delivered yes.
					if rec.Code != http.StatusInternalServerError {
						t.Fatalf("answer %d %s, want the gateway's own failure 500", rec.Code, rec.Body)
					}
					text := readOutcome(t, rec).Issue[0].Diagnostics
					if text == "" {
						t.Fatalf("the 500 must say what failed: %s", rec.Body)
					}
					wantDeliveredOutcome(t, rec, http.StatusInternalServerError, deliveredYes, text)
					return
				}
				if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), relayedPASAnswer(t, answer)) ||
					len(rec.Header().Values(HubDeliveredHeader)) > 0 {
					t.Fatalf("answer %d delivered=%q %s, want the payer's answer relayed exactly, stating no delivery", rec.Code,
						rec.Header().Get(HubDeliveredHeader), rec.Body)
				}
			})
		}
	}
}
