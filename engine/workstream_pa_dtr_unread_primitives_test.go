//go:build !shn_coreonly

package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// The DTR requests a gateway cannot read whole name the network primitive
// they are refused on, and what is left unread once the request's patient is
// bound is the request's own shape: on the provider's DTR ingress, the payer's
// $next-question, and a request frame naming no operation the payer serves.

// levelDTRRecorded posts body to the provider's DTR ingress route at level
// and returns the exchange, the EHR's answer, the content findings and the
// exchange record.
func levelDTRRecorded(t *testing.T, level ConformanceEnforcement, body []byte) (*inProcessExchange, *httptest.ResponseRecorder, []ConformanceFinding, ExchangeRecord) {
	t.Helper()
	env := newInProcessExchange(t)
	env.originator.cfg.SoR = newPrefetchSoR().sor()
	env.originator.cfg.ConformanceEnforcement = level
	var findings []ConformanceFinding
	env.originator.cfg.Observer = func(e ObserverEvent) {
		var f ConformanceFinding
		if e.Kind == ConformanceObservedEvent && json.Unmarshal([]byte(e.Detail), &f) == nil && f.Kind == string(KindContent) {
			findings = append(findings, f)
		}
	}
	var got exchangeRecords
	env.originator.cfg.ExchangeObserved = got.observe
	declareFramedDTR(t, env, true)
	env.payerReturns(LegResult{Response: testResponse(packageAnswer)})
	req := httptest.NewRequest(http.MethodPost, "/Questionnaire/$questionnaire-package", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/fhir+json")
	rec := httptest.NewRecorder()
	env.originator.ingressRoute(RouteDTR)(rec, req)
	return env, rec, findings, got.only(t)
}

// A provider DTR request refused on a network rule is refused at every level
// before anything is sent, recorded with its primitive and a registered
// reason.
func TestDTRIngress_AnUnreadRequestNamesItsPrimitive(t *testing.T) {
	t.Parallel()
	cov := ehrCoverageParam(prefetchMember, "00001")
	order := ehrOrderParam("sr1", prefetchMember)
	deep := `{"name":"x","part":` + strings.Repeat("[", 70) + strings.Repeat("]", 70) + `}`
	many := `{"name":"x","valueString":"y","extension":[` + strings.Repeat("0,", 1_000_001) + `0]}`
	for name, row := range map[string]struct {
		body         []byte
		rule, reason string
		status       int
		msg          string
	}{
		"not one JSON document": {[]byte(`{"resourceType":"Parameters",`), RefusalAuthority, string(reasonDTRPackageUnreadable), http.StatusBadRequest, errDTRPackageUnreadable},
		"not a Parameters":      {[]byte(`{"resourceType":"Bundle","type":"collection"}`), RefusalAuthority, string(reasonDTRPackageUnreadable), http.StatusBadRequest, errDTRPackageUnreadable},
		"a repeated member name": {[]byte(`{"resourceType":"Parameters","resourceType":"Parameters","parameter":[` + cov + `,` + dtrQuestionnaire + `]}`),
			RefusalIntegrity, string(reasonDTRPackageUnreadable), http.StatusBadRequest, errDTRPackageUnreadable},
		"nested past the limit":      {ehrParams(cov, deep, dtrQuestionnaire), RefusalLimit, string(reasonDTRPackagePastLimits), http.StatusBadRequest, "questionnaire-package request is past the relay's carrying limits: it nests deeper than 64 levels"},
		"more tokens than the limit": {ehrParams(cov, many, dtrQuestionnaire), RefusalLimit, string(reasonDTRPackagePastLimits), http.StatusBadRequest, "questionnaire-package request is past the relay's carrying limits: it holds more than 1,000,000 JSON tokens"},
		"the parameter list is not a list": {[]byte(`{"resourceType":"Parameters","parameter":{}}`),
			RefusalAuthority, string(reasonDTRPackageUnreadable), http.StatusBadRequest, errDTRPackageUnreadable},
		"a parameter that is not an object": {ehrParams(cov, `5`, dtrQuestionnaire), RefusalAuthority, string(reasonDTRPackageUnreadable), http.StatusBadRequest, errDTRPackageUnreadable},
		"a Parameters with no parameter": {[]byte(`{"resourceType":"Parameters"}`),
			RefusalAuthority, string(reasonDTRCannotBind), http.StatusUnprocessableEntity, errDTRCannotBind},
		"nothing names a patient": {ehrParams(`{"name":"order","resource":{"resourceType":"ServiceRequest","id":"s","status":"active","intent":"order"}}`, dtrQuestionnaire),
			RefusalAuthority, string(reasonDTROrderNamesNoPatient), http.StatusForbidden, string(reasonDTROrderNamesNoPatient)},
		"a member name in another case": {[]byte(`{"resourceType":"Parameters","Parameter":[],"parameter":[` + cov + `,` + dtrQuestionnaire + `]}`),
			RefusalIntegrity, string(reasonDTRPackageUnreadable), http.StatusBadRequest, errDTRPackageUnreadable},
		"a coverage alone naming no patient": {ehrParams(strings.Replace(cov, "Patient/"+prefetchMember, "Group/g1", 1), dtrQuestionnaire),
			RefusalAuthority, string(reasonDTRCoverageNamesNoPatient), http.StatusForbidden, string(reasonDTRCoverageNamesNoPatient)},
		// The Coverage names the payer the request is addressed to: judged
		// before any order or nested parameter, an unread order included.
		"an unread order, then a coverage that is not a Coverage": {ehrParams(`{"name":"order","resource":"x"}`, `{"name":"coverage","resource":{"resourceType":"Patient","id":"p"}}`, dtrQuestionnaire),
			RefusalRouting, string(reasonDTRCoverageNotCoverage), http.StatusBadRequest, errDTRCoverageNotCoverage},
		"an unread order, a coverage that is not a Coverage, then one that binds": {ehrParams(`{"name":"order","resource":"x"}`, `{"name":"coverage","resource":{"resourceType":"Patient","id":"p"}}`, cov, dtrQuestionnaire),
			RefusalRouting, string(reasonDTRCoverageNotCoverage), http.StatusBadRequest, errDTRCoverageNotCoverage},
		// The Coverage names the payer the request is addressed to.
		"a coverage carrying no resource": {ehrParams(`{"name":"coverage"}`, order, dtrQuestionnaire),
			RefusalRouting, string(reasonDTRCoverageNoResource), http.StatusBadRequest, errDTRCoverageNoResource},
		"a coverage that is not an object": {ehrParams(`{"name":"coverage","resource":"x"}`, order, dtrQuestionnaire),
			RefusalRouting, string(reasonDTRCoverageNotCoverage), http.StatusBadRequest, errDTRCoverageNotCoverage},
		"a coverage that is not a Coverage": {ehrParams(`{"name":"coverage","resource":{"resourceType":"Patient","id":"p"}}`, order, dtrQuestionnaire),
			RefusalRouting, string(reasonDTRCoverageNotCoverage), http.StatusBadRequest, errDTRCoverageNotCoverage},
		// No coverage names the patient, so an order that cannot be read
		// before the first that names one leaves the subject unknown.
		"an unread order before the order that binds": {ehrParams(`{"name":"order","resource":"x"}`, order, dtrQuestionnaire),
			RefusalAuthority, string(reasonDTRPackageUnreadable), http.StatusBadRequest, errDTRPackageUnreadable},
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				env, rec, findings, r := levelDTRRecorded(t, level, row.body)
				refusedBeforeTheNetwork(t, env, rec, row.status, row.msg)
				if len(findings) != 0 {
					t.Fatalf("a network rule records no content finding, got %+v", findings)
				}
				wantRefusal(t, r, row.status, RefusedByProviderGateway, row.rule)
				if r.RefusalReason != row.reason {
					t.Fatalf("reason %q, want %q", r.RefusalReason, row.reason)
				}
			})
		}
	}
}

// Once the request's patient is bound (a coverage names it, or an earlier
// order does when no coverage does), what the ingress cannot read past is the
// request's own shape (RuleRequestShape): carried as sent at none, recorded at
// observe, refused at structural and strict. Nested parameters never decide
// the patient.
func TestDTRIngress_AnUnreadRemainderIsTheRequestsShape(t *testing.T) {
	t.Parallel()
	cov := ehrCoverageParam(prefetchMember, "00001")
	for name, body := range map[string][]byte{
		"a nested part that is not a list":          ehrParams(cov, `{"name":"x","part":{}}`, dtrQuestionnaire),
		"a nested part before the coverage":         ehrParams(`{"name":"x","part":{}}`, cov, dtrQuestionnaire),
		"a nested element that is not an object":    ehrParams(cov, `{"name":"x","part":[5]}`, dtrQuestionnaire),
		"an unread order beside a binding coverage": ehrParams(`{"name":"order","resource":"x"}`, cov, dtrQuestionnaire),
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				env, rec, findings, r := levelDTRRecorded(t, level, body)
				wantDTRLevelOutcome(t, level, env, rec, findings, body, RuleRequestShape, http.StatusBadRequest, errDTRPackageUnreadable)
				// What the ingress cannot read is judged once, as the
				// request's shape, and by nothing else.
				for _, f := range findings {
					if f.Rule != RuleRequestShape {
						t.Fatalf("at %s an unread part was judged again: %+v", level, findings)
					}
				}
				if refusesAt(level, RuleRequestShape) {
					if r.Outcome != ExchangeRefused || r.Rule != RefusalConformance {
						t.Fatalf("record %s/%s, want refused on conformance", r.Outcome, r.Rule)
					}
				} else if r.Outcome == ExchangeRefused {
					t.Fatalf("at %s the request is carried, record %s/%s", level, r.Outcome, r.Rule)
				}
			})
		}
	}
}

// The payer's $next-question input it cannot read is refused at every level on
// its primitive; a request frame naming no operation, or one the payer does
// not serve, is routing.
func TestPayerDTR_AnUnreadRoundOrOperationNamesItsPrimitive(t *testing.T) {
	t.Parallel()
	own := resourceParam("coverage", dtrCoverage("cov-1", dtrFrameMember))
	deep := `{"resourceType":"QuestionnaireResponse","status":"in-progress","subject":{"reference":"Patient/` + dtrFrameMember + `"},"item":` + strings.Repeat("[", 70) + strings.Repeat("]", 70) + `}`
	next := shnsdk.FrameOperationNextQuestion
	for name, row := range map[string]struct {
		op, body, rule string
		msg            string
	}{
		"next-question: not JSON":               {next, `{`, RefusalAuthority, "parse next-question input failed"},
		"next-question: a package's Parameters": {next, string(dtrPackage(own)), RefusalAuthority, "parse next-question input failed"},
		"next-question: a Bundle":               {next, `{"resourceType":"Bundle","type":"collection"}`, RefusalAuthority, "parse next-question input failed"},
		"next-question: a repeated member name": {next, `{"resourceType":"QuestionnaireResponse","resourceType":"QuestionnaireResponse","status":"in-progress","subject":{"reference":"Patient/` + dtrFrameMember + `"}}`,
			RefusalIntegrity, "parse next-question input failed"},
		"next-question: past the limit": {next, deep, RefusalLimit, "next-question request is past the relay's carrying limits: it nests deeper than 64 levels"},
		"next-question: the QuestionnaireResponse under two names": {next, string(nqParamsUnder(nextQuestionQR(dtrFrameMember), "in", "questionnaire-response")),
			RefusalIntegrity, errNextQuestionTwoWays},
		"next-question: the QuestionnaireResponse under one name twice": {next, string(nqParamsUnder(nextQuestionQR(dtrFrameMember), "questionnaire-response", "questionnaire-response")),
			RefusalIntegrity, errNextQuestionTwoWays},
		"next-question: only an answer's name": {next, string(nqParamsUnder(nextQuestionQR(dtrFrameMember), "return")), RefusalAuthority, "parse next-question input failed"},
		"no operation":                         {"", string(dtrPackage(own)), RefusalRouting, refusalDTRUnframed},
		"an operation it does not serve":       {"questionnaire-fetch", string(dtrPackage(own)), RefusalRouting, "unsupported DTR operation"},
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				p, got := newRecordingLevelPayer(t, level)
				ans := p.sendAs(t, "dtr-questionnaire-fetch", row.op, []byte(row.body), p.pci)
				p.wantRefused(t, ans, http.StatusBadRequest, row.msg)
				if fs := p.content(); len(fs) != 0 {
					t.Fatalf("a network rule records no content finding, got %v", findingsText(fs))
				}
				wantRefusal(t, got.only(t), http.StatusBadRequest, partyAnswering("dtr-questionnaire-fetch"), row.rule)
			})
		}
	}
}

// With no coverage naming the patient, the first order's subject binds it: an
// order the ingress cannot read after that one is the request's own shape
// (read below structural, refused at structural and strict), one before it
// leaves the patient unknown (authority, at every level). The read alone
// decides it: read past the order below structural, it goes on to route by a
// Coverage from the system of record, which these rows do not hold.
func TestDTRIngress_AnUnreadOrderAfterTheBindingOrderIsTheRequestsShape(t *testing.T) {
	t.Parallel()
	order := ehrOrderParam("sr1", prefetchMember)
	after := ehrParams(order, `{"name":"order","resource":"x"}`, dtrQuestionnaire)
	before := ehrParams(`{"name":"order","resource":"x"}`, order, dtrQuestionnaire)
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			t.Parallel()
			env := newInProcessExchange(t)
			s := newPrefetchSoR()
			s.answer(t, "Coverage", searchPage(`{"resourceType":"Coverage","id":"c1","status":"active","beneficiary":{"reference":"Patient/`+prefetchSoRID+`"},"payor":[{"identifier":{"system":"`+shnsdk.CMSPayerIdentity.System+`","value":"00001"}}]}`))
			env.originator.cfg.SoR = s.sor()
			env.originator.cfg.ConformanceEnforcement = level
			// The system of record supplies the Coverage the request is
			// routed by, its payor named by identifier (nothing the unread
			// part could answer), so the only thing left to judge is the
			// order.
			p, status, msg := env.originator.prepareDTRPackageRouting(context.Background(), after)
			if status != 0 {
				t.Fatalf("after: %d %q, want the order read past and the request routed", status, msg)
			}
			if refusesAt(level, RuleRequestShape) {
				if p.held == nil || p.held.status != http.StatusBadRequest || p.held.msg != errDTRPackageUnreadable {
					t.Fatalf("after: held %+v, want the request's shape held for refusal", p.held)
				}
			} else if p.held != nil {
				t.Fatalf("after: at %s the order is held for refusal %+v, want it read past", level, p.held)
			}
			if _, status, msg := env.originator.prepareDTRPackageRequest(context.Background(), before); status != http.StatusBadRequest || msg != errDTRPackageUnreadable {
				t.Fatalf("before: %d %q, want refused at every level", status, msg)
			}
		})
	}
}

// What the ingress cannot read never cuts what it reads: every resource after
// it is still read, so the payer is looked up among all of them (never in the
// system of record for a payor the request carries) and two that disagree are
// still refused as naming two payers; and the patient fence still sees every
// readable resource. Each routing decision is a network rule, which decides
// before the request's own shape at every level.
func TestDTRIngress_AnUnreadPartCutsNothingAfterIt(t *testing.T) {
	t.Parallel()
	// The payor is named by its entry's exact fullUrl, which an unread part
	// cannot answer too (payorMayBeUnread), so the walk past that part is
	// what decides the payer.
	coverage := `{"name":"coverage","resource":` + refCoverage(prefetchMember, "urn:uuid:org-1") + `}`
	bad := `{"name":"x","part":{}}`
	org := func(v string) string {
		return `{"name":"referenced","resource":` + refCollection(refEntry("urn:uuid:org-1", refOrg("pay-1", v))) + `}`
	}
	order := ehrOrderParam("sr1", prefetchMember)
	for _, level := range allLevels {
		t.Run("the payor after it/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			s.reads["Organization/pay-1"] = []byte(refOrg("pay-1", "00001"))
			_, rec := dtrPayorRowRouted(t, s, level, false, ehrParams(order, dtrQuestionnaire, coverage, bad, org("00002")), twoRegisteredPayers(t))
			if read := payorReads(s); len(read) != 0 {
				t.Fatalf("the system of record was read for a payor the request carries after the unread part: %v (answer %d %s)", read, rec.Code, rec.Body.String())
			}
			// Organization 00002 routes to payer-b, which serves no framed
			// DTR: the answer is that payer's, not a refusal of the request.
			if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), string(reasonPayorMayBeUnread)) {
				t.Fatalf("answer %d %s, want routed to the payer the Organization after the unread part names", rec.Code, rec.Body.String())
			}
		})
		t.Run("two payors either side of it/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			s.reads["Organization/pay-1"] = []byte(refOrg("pay-1", "00001"))
			env, rec := dtrPayorRowRouted(t, s, level, false, ehrParams(order, dtrQuestionnaire, coverage, org("00001"), bad, org("00002")), twoRegisteredPayers(t))
			refusedBeforeTheNetwork(t, env, rec, http.StatusUnprocessableEntity, msgCoverageNamesTwoPayers)
		})
	}
	// At observe the fence still records another patient named after it.
	body := ehrParams(ehrCoverageParam(prefetchMember, "00001"), order, dtrQuestionnaire, `{"name":"y","part":{}}`,
		`{"name":"z","part":[{"name":"o","resource":{"resourceType":"ServiceRequest","id":"s2","status":"active","intent":"order","subject":{"reference":"Patient/other"}}}]}`)
	_, rec, findings, _ := levelDTRRecorded(t, EnforcementObserve, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("at observe the request is carried: %d %s", rec.Code, rec.Body.String())
	}
	var rules []string
	for _, f := range findings {
		rules = append(rules, f.Rule)
	}
	if !strings.Contains(strings.Join(rules, " "), RulePatientMixed) {
		t.Fatalf("at observe the fence must still judge what follows the unread part, got %v", rules)
	}
}

// A part of the request that cannot be read may hold the payor Organization
// a coverage names: unknown, not absent. A payor reference the resources read
// do not resolve is then refused on routing at every level, never looked up in
// the system of record, which could address a payer the request contradicts.
// With that part readable the request is routed by its own Organization; with
// nothing unread, a payor the request does not carry is looked up as before.
// A payor a relative reference resolves among the resources read is refused
// too: an Organization of that id in the unread part would answer it as well,
// joining the identifiers it is routed by. One resolved by its entry's exact
// fullUrl is routed as before.
func TestDTRIngress_APayorThatMayBeUnreadIsRouting(t *testing.T) {
	t.Parallel()
	coverage := `{"name":"coverage","resource":` + refCoverage(prefetchMember, "Organization/pay-1") + `}`
	order := ehrOrderParam("sr1", prefetchMember)
	orgParam := func(v string) string { return `{"name":"o","resource":` + refOrg("pay-1", v) + `}` }
	unreadOrg := ehrParams(order, dtrQuestionnaire, coverage, `{"name":"x","part":`+orgParam("00002")+`}`)
	readableOrg := ehrParams(order, dtrQuestionnaire, coverage, `{"name":"x","part":[`+orgParam("00002")+`]}`)
	notCarried := ehrParams(order, dtrQuestionnaire, coverage)
	resolvedBeside := ehrParams(order, dtrQuestionnaire, coverage, `{"name":"referenced","resource":`+refOrg("pay-1", "00001")+`}`, `{"name":"y","part":{}}`)
	byFullURL := ehrParams(order, dtrQuestionnaire, `{"name":"coverage","resource":`+refCoverage(prefetchMember, "urn:uuid:org-1")+`}`,
		`{"name":"referenced","resource":`+refCollection(refEntry("urn:uuid:org-1", refOrg("pay-1", "00001")))+`}`, `{"name":"y","part":{}}`)
	sor := func() *prefetchSoR {
		s := newPrefetchSoR()
		s.reads["Organization/pay-1"] = []byte(refOrg("pay-1", "00001"))
		return s
	}
	// Whatever names the payor by reference: a payor that carries an
	// identifier too, a reference after another payor's identifier, and a
	// Coverage the system of record supplies (the request carrying none).
	cms := shnsdk.CMSPayerIdentity.System
	refAndID := `{"name":"coverage","resource":{"resourceType":"Coverage","id":"c1","status":"active","beneficiary":{"reference":"Patient/` + prefetchMember + `"},"payor":[{"reference":"Organization/pay-1","identifier":{"system":"` + cms + `","value":"00001"}}]}}`
	idThenRef := `{"name":"coverage","resource":{"resourceType":"Coverage","id":"c1","status":"active","beneficiary":{"reference":"Patient/` + prefetchMember + `"},"payor":[{"identifier":{"system":"` + cms + `","value":"00001"}},{"reference":"Organization/pay-1"}]}}`
	unreadPart := `{"name":"x","part":` + orgParam("00002") + `}`
	mayBeUnread := map[string][]byte{
		"the Organization in an unread part":              unreadOrg,
		"a payor carrying an identifier too":              ehrParams(order, dtrQuestionnaire, refAndID, unreadPart),
		"a reference after another payor's identifier":    ehrParams(order, dtrQuestionnaire, idThenRef, unreadPart),
		"a Coverage the system of record supplies":        ehrParams(order, dtrQuestionnaire, unreadPart),
		"a relative reference the resources read resolve": resolvedBeside,
	}
	for name, body := range mayBeUnread {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				s := sor()
				if name == "a Coverage the system of record supplies" {
					s.answer(t, "Coverage", searchPage(refCoverage(prefetchSoRID, "Organization/pay-1")))
				}
				env := newInProcessExchange(t)
				env.originator.cfg.PayerRouter = twoRegisteredPayers(t)
				env.originator.cfg.SoR = s.sor()
				env.originator.cfg.ConformanceEnforcement = level
				var got exchangeRecords
				env.originator.cfg.ExchangeObserved = got.observe
				declareFramedDTR(t, env, true)
				env.payerReturns(LegResult{Response: testResponse(packageAnswer)})
				rec := postDTRIngressRoute(env, body)
				r := got.only(t)
				refusedBeforeTheNetwork(t, env, rec, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread))
				wantRefusal(t, r, http.StatusUnprocessableEntity, RefusedByProviderGateway, RefusalRouting)
				if r.RefusalReason != string(reasonPayorMayBeUnread) {
					t.Fatalf("reason %q", r.RefusalReason)
				}
				if read := payorReads(s); len(read) != 0 {
					t.Fatalf("the system of record was asked for a payor the request may carry: %v", read)
				}
			})
		}
	}
	for _, level := range allLevels {
		t.Run("the same Organization readable/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := sor()
			_, rec := dtrPayorRowRouted(t, s, level, false, readableOrg, twoRegisteredPayers(t))
			if strings.Contains(rec.Body.String(), string(reasonPayorMayBeUnread)) {
				t.Fatalf("a readable request refused as unread: %d %s", rec.Code, rec.Body.String())
			}
			if read := payorReads(s); len(read) != 0 {
				t.Fatalf("the system of record was read for a payor the request carries: %v", read)
			}
		})
		t.Run("nothing unread, the payor not carried/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := sor()
			_, rec := dtrPayorRow(t, s, level, false, notCarried)
			if rec.Code != http.StatusOK {
				t.Fatalf("answer %d %s, want routed by the system of record's Organization", rec.Code, rec.Body.String())
			}
			if read := payorReads(s); len(read) == 0 {
				t.Fatal("the system of record was not asked for a payor the request does not carry")
			}
		})
		t.Run("an unread part elsewhere, the payor resolved by its exact fullUrl/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := sor()
			_, rec := dtrPayorRow(t, s, level, false, byFullURL)
			if refusesAt(level, RuleRequestShape) {
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("answer %d %s, want the request's shape refused", rec.Code, rec.Body.String())
				}
				return
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("answer %d %s, want routed by the Organization it carries", rec.Code, rec.Body.String())
			}
			if read := payorReads(s); len(read) != 0 {
				t.Fatalf("the system of record was read for a payor the request carries: %v", read)
			}
		})
	}
}

// postDTRIngressRoute posts body to the provider's DTR ingress route, the
// exchange recorded.
func postDTRIngressRoute(env *inProcessExchange, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/Questionnaire/$questionnaire-package", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/fhir+json")
	rec := httptest.NewRecorder()
	env.originator.ingressRoute(RouteDTR)(rec, req)
	return rec
}

// A request of many orders the ingress cannot read is judged in one pass:
// 160,000 of them before the coverage that binds the patient, inside the body
// and token bounds, are read in well under the time a pass per order took.
func TestDTRIngress_ManyUnreadOrdersAreReadInOnePass(t *testing.T) {
	t.Parallel()
	params := make([]string, 0, 160_002)
	for range 160_000 {
		params = append(params, `{"name":"order","resource":1}`)
	}
	params = append(params, ehrCoverageParam(prefetchMember, "00001"), dtrQuestionnaire)
	body := ehrParams(params...)
	if len(body) >= shnsdk.MaxRequestBytes {
		t.Fatalf("fixture: %d bytes is past the body bound", len(body))
	}
	env := newInProcessExchange(t)
	env.originator.cfg.SoR = newPrefetchSoR().sor()
	env.originator.cfg.ConformanceEnforcement = EnforcementStrict
	start := time.Now()
	p, status, msg := env.originator.prepareDTRPackageRouting(context.Background(), body)
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("read in %s", took)
	}
	if status != 0 || p.held == nil || p.held.status != http.StatusBadRequest || p.held.msg != errDTRPackageUnreadable {
		t.Fatalf("%d %q, held %+v: want the request's shape held for refusal at strict", status, msg, p.held)
	}
}

// The payor rule judges only references the part that could not be read may
// answer: a contained Organization (#id) is the Coverage's own and a payor
// stating another type is routed by its own identifier, so a request whose
// payor is one of these is carried below structural as when nothing is
// unread. When the system of record supplies several Coverages, none of their
// payor Organizations is read from it to choose among them while part of the
// request is unread: refused on routing, the system not asked.
func TestDTRIngress_ThePayorRuleJudgesOnlyWhatTheUnreadPartMayAnswer(t *testing.T) {
	t.Parallel()
	cms := shnsdk.CMSPayerIdentity.System
	order := ehrOrderParam("sr1", prefetchMember)
	unreadPart := `{"name":"x","part":{}}`
	beneficiary := `"beneficiary":{"reference":"Patient/` + prefetchMember + `"}`
	contained := `{"name":"coverage","resource":{"resourceType":"Coverage","id":"c1","status":"active",` + beneficiary +
		`,"contained":[{"resourceType":"Organization","id":"o1","identifier":[{"system":"` + cms + `","value":"00001"}]}],"payor":[{"reference":"#o1"}]}}`
	typed := `{"name":"coverage","resource":{"resourceType":"Coverage","id":"c1","status":"active",` + beneficiary +
		`,"payor":[{"reference":"Practitioner/pr1","type":"Practitioner","identifier":{"system":"` + cms + `","value":"00001"}}]}}`
	for name, body := range map[string][]byte{
		"a contained payor":       ehrParams(order, dtrQuestionnaire, contained, unreadPart),
		"a payor of another type": ehrParams(order, dtrQuestionnaire, typed, unreadPart),
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				_, rec := dtrPayorRow(t, newPrefetchSoR(), level, false, body)
				if refusesAt(level, RuleRequestShape) {
					if rec.Code != http.StatusBadRequest {
						t.Fatalf("answer %d %s, want the request's shape refused", rec.Code, rec.Body.String())
					}
					return
				}
				if rec.Code != http.StatusOK {
					t.Fatalf("answer %d %s, want carried as when nothing is unread", rec.Code, rec.Body.String())
				}
			})
		}
	}
	for _, level := range allLevels {
		t.Run("several Coverages the system supplies/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			s.answer(t, "Coverage", searchPage(refCoverage(prefetchSoRID, "Organization/pay-1"), strings.Replace(refCoverage(prefetchSoRID, "Organization/pay-2"), `"id":"`, `"id":"b`, 1)))
			s.reads["Organization/pay-1"] = []byte(refOrg("pay-1", "00001"))
			s.reads["Organization/pay-2"] = []byte(refOrg("pay-2", "00002"))
			env, rec := dtrPayorRowRouted(t, s, level, false, ehrParams(order, dtrQuestionnaire, unreadPart), twoRegisteredPayers(t))
			refusedBeforeTheNetwork(t, env, rec, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread))
			if read := payorReads(s); len(read) != 0 {
				t.Fatalf("the system of record was asked to choose among the Coverages: %v", read)
			}
		})
	}
}

// A resource the request carries that is not an object (a string, a list),
// or a carried Bundle whose entries the payor resolution cannot read whole
// (an entry that is not an object, an entry whose resource is not an object,
// an entry list that is not a list), may hold the payor Organization a
// coverage names: nothing can tell it does not. To the payor rule alone it is unread, so a payor reference the
// resources read leave unresolved is refused on routing, never looked up in
// the system of record. Everything else stays as it was: the fence judges it
// "not a resource" (patient.mixed: recorded at observe and structural,
// refused at strict) and it is never the request's own shape. With the payor
// named by its entry's exact fullUrl the level table is the fence's alone.
func TestDTRIngress_AResourceThatIsNotAnObjectIsUnreadToThePayorRule(t *testing.T) {
	t.Parallel()
	order := ehrOrderParam("sr1", prefetchMember)
	org := refOrg("pay-1", "00002")
	byRef := `{"name":"coverage","resource":` + refCoverage(prefetchMember, "Organization/pay-1") + `}`
	byFullURL := `{"name":"coverage","resource":` + refCoverage(prefetchMember, "urn:uuid:org-1") + `}`
	payorBundle := `{"name":"payor","resource":` + refCollection(refEntry("urn:uuid:org-1", refOrg("pay-1", "00001"))) + `}`
	for name, row := range map[string]struct{ param, refused string }{
		"a string":                {`{"name":"referenced","resource":"text"}`, "parameter referenced refused: resource refused: not a resource"},
		"a list":                  {`{"name":"referenced","resource":[` + org + `]}`, "parameter referenced refused: resource refused: not a resource"},
		"a list in a nested part": {`{"name":"x","part":[{"name":"o","resource":[` + org + `]}]}`, "parameter x.o refused: resource refused: not a resource"},
		"a carried Bundle entry that is not an object":          {`{"name":"referenced","resource":{"resourceType":"Bundle","type":"collection","entry":["x",{"resource":` + org + `}]}}`, "parameter referenced refused: Bundle refused: entry is not an object"},
		"a carried Bundle entry whose resource is a list":       {`{"name":"referenced","resource":{"resourceType":"Bundle","type":"collection","entry":[{"resource":[` + org + `]}]}}`, "parameter referenced refused: Bundle refused: entry has no resource"},
		"a carried Bundle entry whose resource is a number":     {`{"name":"referenced","resource":{"resourceType":"Bundle","type":"collection","entry":[{"resource":5}]}}`, "parameter referenced refused: Bundle refused: entry has no resource"},
		"a carried Bundle whose entry is an object, not a list": {`{"name":"referenced","resource":{"resourceType":"Bundle","type":"collection","entry":{"resource":` + org + `}}}`, "parameter referenced refused: Bundle refused: entry is not a list"},
	} {
		for _, level := range allLevels {
			t.Run("the payor rule, "+name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				s := newPrefetchSoR()
				s.reads["Organization/pay-1"] = []byte(refOrg("pay-1", "00001"))
				body := ehrParams(order, dtrQuestionnaire, byRef, row.param)
				env, rec, findings, r := levelDTRRecordedWith(t, s, level, body)
				if level != EnforcementNone {
					wantRules(t, findings, RulePatientMixed)
				}
				refusedBeforeTheNetwork(t, env, rec, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread))
				wantRefusal(t, r, http.StatusUnprocessableEntity, RefusedByProviderGateway, RefusalRouting)
				if r.RefusalReason != string(reasonPayorMayBeUnread) {
					t.Fatalf("reason %q", r.RefusalReason)
				}
				if read := payorReads(s); len(read) != 0 {
					t.Fatalf("the system of record was asked for a payor the request may carry: %v", read)
				}
			})
			t.Run("the level table, "+name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				body := ehrParams(order, dtrQuestionnaire, byFullURL, payorBundle, row.param)
				env, rec, findings := levelDTRRow(t, newPrefetchSoR(), level, false, body)
				wantDTRLevelOutcome(t, level, env, rec, findings, body, RulePatientMixed, http.StatusForbidden, row.refused)
				for _, f := range findings {
					if f.Rule == RuleRequestShape {
						t.Fatalf("a resource that is not an object is not the request's shape: %+v", f)
					}
				}
			})
		}
	}
}

// levelDTRRecordedWith is levelDTRRecorded with the system of record s and
// the two-payer directory.
func levelDTRRecordedWith(t *testing.T, s *prefetchSoR, level ConformanceEnforcement, body []byte) (*inProcessExchange, *httptest.ResponseRecorder, []ConformanceFinding, ExchangeRecord) {
	t.Helper()
	env := newInProcessExchange(t)
	env.originator.cfg.PayerRouter = twoRegisteredPayers(t)
	env.originator.cfg.SoR = s.sor()
	env.originator.cfg.ConformanceEnforcement = level
	var findings []ConformanceFinding
	env.originator.cfg.Observer = func(e ObserverEvent) {
		var f ConformanceFinding
		if e.Kind == ConformanceObservedEvent && json.Unmarshal([]byte(e.Detail), &f) == nil && f.Kind == string(KindContent) {
			findings = append(findings, f)
		}
	}
	var got exchangeRecords
	env.originator.cfg.ExchangeObserved = got.observe
	declareFramedDTR(t, env, true)
	env.payerReturns(LegResult{Response: testResponse(packageAnswer)})
	rec := postDTRIngressRoute(env, body)
	return env, rec, findings, got.only(t)
}

// wantRules asserts findings name exactly the rules want, in any order.
func wantRules(t *testing.T, findings []ConformanceFinding, want ...string) {
	t.Helper()
	got := map[string]bool{}
	for _, f := range findings {
		got[f.Rule] = true
	}
	for _, r := range want {
		if !got[r] {
			t.Fatalf("findings %+v, want one of rule %s", findings, r)
		}
		delete(got, r)
	}
	if len(got) != 0 {
		t.Fatalf("findings %+v name rules beyond %v", findings, want)
	}
}

// The payor rule's edges for a resource that is not an object, and for a
// reference resolved by its fullUrl: a null holds no Organization and is
// carried as before; a resource that is not an object stops the system of
// record from being asked to choose among the Coverages it supplies, as an
// unread part does; and a reference an entry answers by its type and id,
// however it is written, may be answered by an entry of that type and id in
// the unread part.
func TestDTRIngress_ThePayorRuleAtItsEdges(t *testing.T) {
	t.Parallel()
	order := ehrOrderParam("sr1", prefetchMember)
	for _, level := range allLevels {
		t.Run("a null resource/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			s.reads["Organization/pay-1"] = []byte(refOrg("pay-1", "00001"))
			body := ehrParams(order, dtrQuestionnaire, `{"name":"coverage","resource":`+refCoverage(prefetchMember, "Organization/pay-1")+`}`,
				`{"name":"referenced","resource":`+refOrg("pay-1", "00001")+`}`, `{"name":"n","resource":null}`)
			_, rec, findings, _ := levelDTRRecordedWith(t, s, level, body)
			if rec.Code != http.StatusOK || len(findings) != 0 {
				t.Fatalf("answer %d %s, findings %+v: want carried as before, unjudged", rec.Code, rec.Body.String(), findings)
			}
			if read := payorReads(s); len(read) != 0 {
				t.Fatalf("the system of record was read for a payor the request carries: %v", read)
			}
		})
		t.Run("a null Bundle entry/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			s.reads["Organization/pay-1"] = []byte(refOrg("pay-1", "00001"))
			body := ehrParams(order, dtrQuestionnaire, `{"name":"coverage","resource":`+refCoverage(prefetchMember, "Organization/pay-1")+`}`,
				`{"name":"referenced","resource":`+refOrg("pay-1", "00001")+`}`, `{"name":"b","resource":{"resourceType":"Bundle","type":"collection","entry":[null]}}`)
			env, rec, _, _ := levelDTRRecordedWith(t, s, level, body)
			if refusesAt(level, RulePatientMixed) {
				refusedBeforeTheNetwork(t, env, rec, http.StatusForbidden, "parameter b refused: Bundle refused: entry is not an object")
				return
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("answer %d %s, want carried as before: a null entry holds nothing", rec.Code, rec.Body.String())
			}
			if read := payorReads(s); len(read) != 0 {
				t.Fatalf("the system of record was read for a payor the request carries: %v", read)
			}
		})
		caseEntry := `{"name":"referenced","resource":{"resourceType":"Bundle","type":"collection","Entry":[{"resource":` + refOrg("pay-1", "00002") + `}]}}`
		t.Run("a Bundle entry list named in another case, the payor unresolved/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			s.reads["Organization/pay-1"] = []byte(refOrg("pay-1", "00001"))
			body := ehrParams(order, dtrQuestionnaire, `{"name":"coverage","resource":`+refCoverage(prefetchMember, "Organization/pay-1")+`}`, caseEntry)
			env, rec, _, r := levelDTRRecordedWith(t, s, level, body)
			refusedBeforeTheNetwork(t, env, rec, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread))
			wantRefusal(t, r, http.StatusUnprocessableEntity, RefusedByProviderGateway, RefusalRouting)
			if read := payorReads(s); len(read) != 0 {
				t.Fatalf("the system of record was asked for a payor the request may carry: %v", read)
			}
		})
		t.Run("a Bundle entry list named in another case, the payor resolved/"+level.String(), func(t *testing.T) {
			t.Parallel()
			body := ehrParams(order, dtrQuestionnaire, `{"name":"coverage","resource":`+refCoverage(prefetchMember, "urn:uuid:org-1")+`}`,
				`{"name":"payor","resource":`+refCollection(refEntry("urn:uuid:org-1", refOrg("pay-1", "00001")))+`}`, caseEntry)
			_, rec, findings, _ := levelDTRRecordedWith(t, newPrefetchSoR(), level, body)
			if rec.Code != http.StatusOK || len(findings) != 0 {
				t.Fatalf("answer %d %s, findings %+v: want relayed, unjudged, as before", rec.Code, rec.Body.String(), findings)
			}
		})
		numberURL := `{"name":"b","resource":{"resourceType":"Bundle","type":"collection","entry":[{"fullUrl":5,"resource":` + refOrg("pay-1", "00002") + `}]}}`
		t.Run("a Bundle entry whose fullUrl is not a string, the payor unresolved/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			s.reads["Organization/pay-1"] = []byte(refOrg("pay-1", "00001"))
			body := ehrParams(order, dtrQuestionnaire, `{"name":"coverage","resource":`+refCoverage(prefetchMember, "Organization/pay-1")+`}`, numberURL)
			env, rec, _, r := levelDTRRecordedWith(t, s, level, body)
			refusedBeforeTheNetwork(t, env, rec, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread))
			wantRefusal(t, r, http.StatusUnprocessableEntity, RefusedByProviderGateway, RefusalRouting)
			if read := payorReads(s); len(read) != 0 {
				t.Fatalf("the system of record was asked for a payor the request may carry: %v", read)
			}
		})
		// A fullUrl the resolution cannot read may be the very one the payor
		// names: a possible twin, so the payor its exact fullUrl resolves is
		// refused too (fullURLTwins).
		t.Run("a Bundle entry whose fullUrl is not a string, the payor named by fullUrl/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			body := ehrParams(order, dtrQuestionnaire, `{"name":"coverage","resource":`+refCoverage(prefetchMember, "urn:uuid:org-1")+`}`,
				`{"name":"payor","resource":`+refCollection(refEntry("urn:uuid:org-1", refOrg("pay-1", "00001")))+`}`, numberURL)
			env, rec, _, r := levelDTRRecordedWith(t, s, level, body)
			refusedBeforeTheNetwork(t, env, rec, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread))
			wantRefusal(t, r, http.StatusUnprocessableEntity, RefusedByProviderGateway, RefusalRouting)
			if read := payorReads(s); len(read) != 0 {
				t.Fatalf("the system of record was asked for a payor the request may carry: %v", read)
			}
		})
		// JSON is case-sensitive: a member named in another case is not the
		// member, so the entry has no fullUrl or resource, as on main.
		t.Run("a Bundle entry's FullUrl, read as no fullUrl/"+level.String(), func(t *testing.T) {
			t.Parallel()
			body := ehrParams(order, dtrQuestionnaire, `{"name":"coverage","resource":`+refCoverage(prefetchMember, "urn:uuid:org-1")+`}`,
				`{"name":"b","resource":{"resourceType":"Bundle","type":"collection","entry":[{"FullUrl":"urn:uuid:org-1","resource":`+refOrg("pay-1", "00001")+`}]}}`)
			_, rec, _, _ := levelDTRRecordedWith(t, newPrefetchSoR(), level, body)
			if rec.Code != http.StatusUnprocessableEntity || strings.Contains(rec.Body.String(), string(reasonPayorMayBeUnread)) || !strings.Contains(rec.Body.String(), "no Bundle entry") {
				t.Fatalf("answer %d %s, want the urn payor refused as one no entry answers, as before", rec.Code, rec.Body.String())
			}
		})
		t.Run("a Bundle entry's Resource, read as no resource/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			s.reads["Organization/pay-1"] = []byte(refOrg("pay-1", "00001"))
			body := ehrParams(order, dtrQuestionnaire, `{"name":"coverage","resource":`+refCoverage(prefetchMember, "Organization/pay-1")+`}`,
				`{"name":"b","resource":{"resourceType":"Bundle","type":"collection","entry":[{"Resource":`+refOrg("pay-1", "00002")+`}]}}`)
			env, rec, _, _ := levelDTRRecordedWith(t, s, level, body)
			if refusesAt(level, RulePatientMixed) {
				refusedBeforeTheNetwork(t, env, rec, http.StatusForbidden, "parameter b refused: Bundle refused: entry has no resource")
				return
			}
			if rec.Code != http.StatusOK || len(payorReads(s)) == 0 {
				t.Fatalf("answer %d %s, reads %v: want the payor looked up in the system of record, as before", rec.Code, rec.Body.String(), payorReads(s))
			}
		})
		t.Run("several Coverages the system supplies, beside a resource that is not an object/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			s.answer(t, "Coverage", searchPage(refCoverage(prefetchSoRID, "Organization/pay-1"), strings.Replace(refCoverage(prefetchSoRID, "Organization/pay-2"), `"id":"`, `"id":"b`, 1)))
			s.reads["Organization/pay-1"] = []byte(refOrg("pay-1", "00001"))
			s.reads["Organization/pay-2"] = []byte(refOrg("pay-2", "00002"))
			env, rec := dtrPayorRowRouted(t, s, level, false, ehrParams(order, dtrQuestionnaire, `{"name":"n","resource":"x"}`), twoRegisteredPayers(t))
			refusedBeforeTheNetwork(t, env, rec, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread))
			if read := payorReads(s); len(read) != 0 {
				t.Fatalf("the system of record was asked to choose among the Coverages: %v", read)
			}
		})
		for name, carried := range map[string]string{
			"a relative reference an entry answers by its fullUrl":       `{"name":"referenced","resource":` + refCollection(refEntry("Organization/pay-1", refOrg("other", "00001"))) + `}`,
			"an entry answering by both its fullUrl and its type and id": `{"name":"referenced","resource":` + refCollection(refEntry("Organization/a://b", refOrg("a://b", "00001"))) + `}`,
		} {
			ref := "Organization/pay-1"
			if strings.Contains(carried, "a://b") {
				ref = "Organization/a://b"
			}
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				body := ehrParams(order, dtrQuestionnaire, `{"name":"coverage","resource":`+refCoverage(prefetchMember, ref)+`}`, carried, `{"name":"y","part":{}}`)
				env, rec := dtrPayorRowRouted(t, newPrefetchSoR(), level, false, body, twoRegisteredPayers(t))
				refusedBeforeTheNetwork(t, env, rec, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread))
			})
		}
		t.Run("an absolute reference nothing read answers/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			body := ehrParams(order, dtrQuestionnaire, `{"name":"coverage","resource":`+refCoverage(prefetchMember, "urn:uuid:org-9")+`}`, `{"name":"n","resource":"x"}`)
			env, rec := dtrPayorRowRouted(t, s, level, false, body, twoRegisteredPayers(t))
			refusedBeforeTheNetwork(t, env, rec, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread))
			if read := payorReads(s); len(read) != 0 {
				t.Fatalf("the system of record was asked for a payor the request may carry: %v", read)
			}
		})
		t.Run("a reference an entry answers by type and id/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			body := ehrParams(order, dtrQuestionnaire, `{"name":"coverage","resource":`+refCoverage(prefetchMember, "Organization/a://b")+`}`,
				`{"name":"referenced","resource":`+refOrg("a://b", "00001")+`}`, `{"name":"y","part":{}}`)
			env, rec := dtrPayorRowRouted(t, s, level, false, body, twoRegisteredPayers(t))
			refusedBeforeTheNetwork(t, env, rec, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread))
		})
	}
}

// A network rule decides before an opt-in check (precedence): the request is
// judged by every network rule first and refused by the opt-in check only if
// none bites, before anything is sent. One the opt-in check will refuse is
// filled with nothing: with enrichment on, no Patient record is read for it,
// while one carried at a level that does not refuse it is filled as before.
func TestDTRIngress_AnOptInRefusalWaitsForTheNetworkRules(t *testing.T) {
	t.Parallel()
	order := ehrOrderParam("sr1", prefetchMember)
	other := `{"name":"referenced","resource":{"resourceType":"Observation","id":"o1","status":"final","code":{"text":"x"},"subject":{"reference":"Patient/other"}}}`
	body := ehrParams(ehrCoverageParam(prefetchMember, "00001"), order, dtrQuestionnaire, other)
	patientReads := func(s *prefetchSoR) (n int) {
		_, read := s.calls()
		for _, r := range read {
			if strings.HasPrefix(r, "Patient/") {
				n++
			}
		}
		return n
	}
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			env, rec := dtrPayorRow(t, s, level, true, body)
			if refusesAt(level, RulePatientMixed) {
				refusedBeforeTheNetwork(t, env, rec, http.StatusForbidden, "parameter referenced refused")
				if n := patientReads(s); n != 0 {
					t.Fatalf("a request the fence refuses read the Patient record %d times", n)
				}
				return
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("answer %d %s, want carried", rec.Code, rec.Body.String())
			}
		})
	}
}

// dtrRowRecorded posts body to the provider's DTR ingress at level, the
// two-payer directory routing it (the harness's own when setup is given) and
// setup run on the exchange first, and
// returns the exchange, the answer, the content findings and the record.
func dtrRowRecorded(t *testing.T, s *prefetchSoR, level ConformanceEnforcement, body []byte, setup func(*inProcessExchange)) (*inProcessExchange, *httptest.ResponseRecorder, []ConformanceFinding, ExchangeRecord) {
	t.Helper()
	env := newInProcessExchange(t)
	if setup == nil {
		env.originator.cfg.PayerRouter = twoRegisteredPayers(t)
	}
	env.originator.cfg.SoR = s.sor()
	env.originator.cfg.ConformanceEnforcement = level
	var mu sync.Mutex
	var findings []ConformanceFinding
	env.originator.cfg.Observer = func(e ObserverEvent) {
		var f ConformanceFinding
		if e.Kind == ConformanceObservedEvent && json.Unmarshal([]byte(e.Detail), &f) == nil && f.Kind == string(KindContent) {
			mu.Lock()
			findings = append(findings, f)
			mu.Unlock()
		}
	}
	var got exchangeRecords
	env.originator.cfg.ExchangeObserved = got.observe
	declareFramedDTR(t, env, true)
	if setup != nil {
		setup(env)
	}
	env.payerReturns(LegResult{Response: testResponse(packageAnswer)})
	rec := postDTRIngressRoute(env, body)
	return env, rec, findings, got.only(t)
}

// A payor named by an absolute reference and answered by an entry's exact
// fullUrl stays resolved unless what could not be read holds a possible
// twin: an object whose fullUrl is that reference, or one it cannot read.
// A twin is refused on routing at every level, deciding before the
// request's own shape; an entry that is not an object, has no fullUrl, or
// has another one, leaves the payor resolved and the shape judged as
// before.
func TestDTRIngress_APossibleFullURLTwinIsRouting(t *testing.T) {
	t.Parallel()
	order := ehrOrderParam("sr1", prefetchMember)
	coverage := `{"name":"coverage","resource":` + refCoverage(prefetchMember, "urn:uuid:org-1") + `}`
	payor := `{"name":"payor","resource":` + refCollection(refEntry("urn:uuid:org-1", refOrg("pay-1", "00001"))) + `}`
	unreadWith := func(entry string) string {
		return `{"name":"x","part":{"name":"o","resource":{"resourceType":"Bundle","type":"collection","entry":[` + entry + `]}}}`
	}
	org2 := refOrg("pay-1", "00002")
	for name, row := range map[string]struct {
		entry string
		twin  bool
	}{
		"the same fullUrl":       {`{"fullUrl":"urn:uuid:org-1","resource":` + org2 + `}`, true},
		"a fullUrl not a string": {`{"fullUrl":5,"resource":` + org2 + `}`, true},
		"another fullUrl":        {`{"fullUrl":"urn:uuid:org-2","resource":` + org2 + `}`, false},
		"no fullUrl":             {`{"resource":` + org2 + `}`, false},
		"an entry not an object": {`"urn:uuid:org-1"`, false},
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				s := newPrefetchSoR()
				body := ehrParams(order, dtrQuestionnaire, coverage, payor, unreadWith(row.entry))
				env, rec, _, r := dtrRowRecorded(t, s, level, body, nil)
				switch {
				case row.twin:
					refusedBeforeTheNetwork(t, env, rec, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread))
					wantRefusal(t, r, http.StatusUnprocessableEntity, RefusedByProviderGateway, RefusalRouting)
				case refusesAt(level, RuleRequestShape):
					refusedBeforeTheNetwork(t, env, rec, http.StatusBadRequest, errDTRPackageUnreadable)
					if r.Rule != RefusalConformance {
						t.Fatalf("recorded %s, want the request's shape (conformance)", r.Rule)
					}
				default:
					if rec.Code != http.StatusOK {
						t.Fatalf("answer %d %s, want routed by the payor its fullUrl names", rec.Code, rec.Body.String())
					}
				}
				if read := payorReads(s); len(read) != 0 {
					t.Fatalf("the system of record was asked for a payor the request carries: %v", read)
				}
			})
		}
	}
}

// Every opt-in check the ingress meets waits for the network rules: the
// patient id that is not a FHIR id (request.shape), an order naming no
// patient and another patient named (patient.mixed at strict) are held as
// the fence and the request's shape are, so a routing rule that refuses the
// request (the payor rule here; the shared line below) is the one recorded,
// at every level. A held refusal leaves no rule behind for a later refusal
// that names none of its own. And once one is held, no later opt-in check
// judges the request, as when it was answered at once.
func TestDTRIngress_EveryOptInCheckWaitsForTheNetworkRules(t *testing.T) {
	t.Parallel()
	order := ehrOrderParam("sr1", prefetchMember)
	unreadPart := `{"name":"y","part":{}}`
	byRef := func(member string) string {
		return `{"name":"coverage","resource":` + refCoverage(member, "Organization/pay-1") + `}`
	}
	for name, body := range map[string][]byte{
		"a patient id that is not a FHIR id": ehrParams(ehrOrderParam("sr1", "ex_ample"), dtrQuestionnaire, byRef("ex_ample"), unreadPart),
		"another patient's order":            ehrParams(order, ehrOrderParam("sr2", "other"), dtrQuestionnaire, byRef(prefetchMember), unreadPart),
		"an order naming no patient":         ehrParams(order, `{"name":"order","resource":{"resourceType":"ServiceRequest","id":"sr3","status":"active","intent":"order"}}`, dtrQuestionnaire, byRef(prefetchMember), unreadPart),
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				s := newPrefetchSoR()
				s.reads["Organization/pay-1"] = []byte(refOrg("pay-1", "00001"))
				env, rec, _, r := dtrRowRecorded(t, s, level, body, nil)
				refusedBeforeTheNetwork(t, env, rec, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread))
				wantRefusal(t, r, http.StatusUnprocessableEntity, RefusedByProviderGateway, RefusalRouting)
			})
		}
	}
	other := `{"name":"referenced","resource":{"resourceType":"Observation","id":"o1","status":"final","code":{"text":"x"},"subject":{"reference":"Patient/other"}}}`
	for _, level := range allLevels {
		t.Run("the shared line/"+level.String(), func(t *testing.T) {
			t.Parallel()
			body := ehrParams(ehrCoverageParam(prefetchMember, "00001"), order, dtrQuestionnaire, other)
			env, rec, _, r := dtrRowRecorded(t, newPrefetchSoR(), level, body, func(env *inProcessExchange) {
				// A line no native build or translation reaches, which the
				// participant's own setting refuses to carry.
				env.originator.cfg.RequireSharedLine = true
				declareRecipientVersions(t, env, []string{"pa.dtr@9.9"})
			})
			if rec.Code != http.StatusUnprocessableEntity || r.Rule != RefusalRouting || env.routeHitCount() != 0 {
				t.Fatalf("answer %d %s, recorded %s, hits %d: want the line refused on routing at every level", rec.Code, rec.Body.String(), r.Rule, env.routeHitCount())
			}
		})
		t.Run("a later refusal that names no rule/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			s.answer(t, "Coverage", searchPage())
			body := ehrParams(order, dtrQuestionnaire, other)
			_, rec, _, r := dtrRowRecorded(t, s, level, body, nil)
			if rec.Code != http.StatusUnprocessableEntity || r.Rule == RefusalConformance {
				t.Fatalf("answer %d %s, recorded %s: want the coverage refusal recorded by its own rule, not the held one", rec.Code, rec.Body.String(), r.Rule)
			}
		})
		t.Run("nothing judged after a held refusal/"+level.String(), func(t *testing.T) {
			t.Parallel()
			other2 := strings.Replace(other, `"o1"`, `"o2"`, 1)
			body := ehrParams(ehrCoverageParam(prefetchMember, "00001"), order, dtrQuestionnaire, other, other2)
			_, _, findings, _ := dtrRowRecorded(t, newPrefetchSoR(), level, body, nil)
			want := map[ConformanceEnforcement]int{EnforcementNone: 0, EnforcementObserve: 2, EnforcementStructural: 2, EnforcementStrict: 1}[level]
			if len(findings) != want {
				t.Fatalf("%d findings %+v, want %d: after the fence's refusal is held at strict nothing more is judged", len(findings), findings, want)
			}
		})
	}
}

// A carried Bundle that can be read but holds an entry that cannot is unread
// to the payor rule in that entry alone: the entries read answer references,
// so the payor's own entry is never a twin of itself. Only an entry that
// cannot be read and has the payor's fullUrl, or one that is not text, is.
func TestDTRIngress_AReadableBundleIsNoTwinOfItsOwnEntry(t *testing.T) {
	t.Parallel()
	order := ehrOrderParam("sr1", prefetchMember)
	coverage := `{"name":"coverage","resource":` + refCoverage(prefetchMember, "urn:uuid:org-1") + `}`
	payorEntry := refEntry("urn:uuid:org-1", refOrg("pay-1", "00001"))
	bundle := func(entries ...string) string {
		return `{"name":"payor","resource":{"resourceType":"Bundle","type":"collection","entry":[` + strings.Join(entries, ",") + `]}}`
	}
	for name, row := range map[string]struct {
		params []string
		twin   bool
	}{
		"beside an entry whose resource is a list":         {[]string{bundle(payorEntry, `{"resource":[1]}`)}, false},
		"beside an entry whose resource is a number":       {[]string{bundle(payorEntry, `{"resource":5}`)}, false},
		"in a second Bundle beside one with a bad entry":   {[]string{bundle(payorEntry), bundle(`{"resource":[1]}`)}, false},
		"beside an unread entry with the same fullUrl":     {[]string{bundle(payorEntry, `{"fullUrl":"urn:uuid:org-1","resource":[1]}`)}, true},
		"beside an unread entry whose fullUrl is not text": {[]string{bundle(payorEntry, `{"fullUrl":5,"resource":{"resourceType":"Organization"}}`)}, true},
		"named in a part element that is not an object":    {[]string{bundle(payorEntry), `{"name":"x","part":[[` + payorEntry + `]]}`}, true},
		"named in an order resource that is not an object": {[]string{bundle(payorEntry), `{"name":"order","resource":[` + payorEntry + `]}`}, true},
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				s := newPrefetchSoR()
				body := ehrParams(append([]string{coverage, order, dtrQuestionnaire}, row.params...)...)
				env, rec, _, r := dtrRowRecorded(t, s, level, body, nil)
				switch {
				case row.twin:
					refusedBeforeTheNetwork(t, env, rec, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread))
					wantRefusal(t, r, http.StatusUnprocessableEntity, RefusedByProviderGateway, RefusalRouting)
				case r.Rule == RefusalRouting:
					t.Fatalf("answer %d %s: refused on routing, but the payor's own entry was read", rec.Code, rec.Body.String())
				case level != EnforcementStrict && rec.Code != http.StatusOK:
					t.Fatalf("answer %d %s, want routed by the payor its fullUrl names", rec.Code, rec.Body.String())
				}
				if read := payorReads(s); len(read) != 0 {
					t.Fatalf("the system of record was asked for a payor the request carries: %v", read)
				}
			})
		}
	}
}

// The Patient fill (enrichment) and the known-member check are opt-in
// checks too: a request a network rule refuses is refused on routing at
// every level, strict included, and no Patient record is read for it. A
// request no network rule refuses meets them as before: the fill refuses at
// strict only, the known-member check at every level, and a refusal held
// before the known-member check is the one answered.
func TestDTRIngress_TheFillAndTheKnownMemberCheckWaitForTheNetworkRules(t *testing.T) {
	t.Parallel()
	order := ehrOrderParam("sr1", prefetchMember)
	patientDown := func(s *prefetchSoR) {
		s.readErrs = map[string]error{"Patient/" + prefetchSoRID: &SoRReadError{Kind: SoRUnavailable}}
	}
	enriched := func(router bool, known bool) func(*inProcessExchange) {
		return func(env *inProcessExchange) {
			if router {
				env.originator.cfg.PayerRouter = twoRegisteredPayers(t)
			}
			optInEnrichment(env.originator, true)
			env.originator.cfg.RequireKnownMembers = known
		}
	}
	patientReads := func(s *prefetchSoR) int {
		_, read := s.calls()
		n := 0
		for _, x := range read {
			if strings.HasPrefix(x, "Patient/") {
				n++
			}
		}
		return n
	}
	for _, level := range allLevels {
		t.Run("the fill behind two payers/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			patientDown(s)
			body := ehrParams(ehrCoverageParam(prefetchMember, "00001"), ehrCoverageParam(prefetchMember, "00002"), order, dtrQuestionnaire)
			env, rec, _, r := dtrRowRecorded(t, s, level, body, enriched(true, false))
			if rec.Code != http.StatusUnprocessableEntity || r.Rule != RefusalRouting || env.routeHitCount() != 0 {
				t.Fatalf("answer %d %s, recorded %s: want two payers refused on routing at every level", rec.Code, rec.Body.String(), r.Rule)
			}
			if n := patientReads(s); n != 0 {
				t.Fatalf("%d Patient reads for a request refused on routing", n)
			}
		})
		t.Run("the fill behind a payer serving no framed DTR/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			patientDown(s)
			body := ehrParams(ehrCoverageParam(prefetchMember, "00002"), order, dtrQuestionnaire)
			env, rec, _, r := dtrRowRecorded(t, s, level, body, enriched(true, false))
			if r.Rule != RefusalRouting || r.RefusalReason != string(reasonFramedDTRUnsupported) || env.routeHitCount() != 0 {
				t.Fatalf("answer %d %s, recorded %s %q: want the payer refused on routing at every level", rec.Code, rec.Body.String(), r.Rule, r.RefusalReason)
			}
			if n := patientReads(s); n != 0 {
				t.Fatalf("%d Patient reads for a request refused on routing", n)
			}
		})
		t.Run("the fill with the request routed/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			patientDown(s)
			body := ehrParams(ehrCoverageParam(prefetchMember, "00001"), order, dtrQuestionnaire)
			env, rec, _, r := dtrRowRecorded(t, s, level, body, enriched(false, false))
			if level == EnforcementStrict {
				if rec.Code != http.StatusServiceUnavailable || r.Rule != RefusalConformance || env.routeHitCount() != 0 {
					t.Fatalf("answer %d %s, recorded %s: want the fill refused at strict (conformance)", rec.Code, rec.Body.String(), r.Rule)
				}
				return
			}
			if rec.Code != http.StatusOK || env.routeHitCount() != 1 {
				t.Fatalf("answer %d %s: want the request carried without the Patient below strict", rec.Code, rec.Body.String())
			}
		})
		t.Run("the known member beside an unresolved payor/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			body := ehrParams(ehrOrderParam("sr1", strangerMember), dtrQuestionnaire, `{"name":"coverage","resource":`+refCoverage(strangerMember, "Organization/pay-1")+`}`, `{"name":"y","part":{}}`)
			env, rec, _, r := dtrRowRecorded(t, s, level, body, func(env *inProcessExchange) {
				env.originator.cfg.PayerRouter = twoRegisteredPayers(t)
				env.originator.cfg.RequireKnownMembers = true
			})
			refusedBeforeTheNetwork(t, env, rec, http.StatusUnprocessableEntity, string(reasonPayorMayBeUnread))
			wantRefusal(t, r, http.StatusUnprocessableEntity, RefusedByProviderGateway, RefusalRouting)
		})
		t.Run("the known member, routed/"+level.String(), func(t *testing.T) {
			t.Parallel()
			body := ehrParams(ehrCoverageParam(strangerMember, "00001"), ehrOrderParam("sr1", strangerMember), dtrQuestionnaire)
			env, rec, _, r := dtrRowRecorded(t, newPrefetchSoR(), level, body, enriched(false, true))
			refusedBeforeTheNetwork(t, env, rec, http.StatusForbidden, msgDTRPatientDoesNotResolve)
			if r.Rule != RefusalConformance {
				t.Fatalf("recorded %s, want the known-member check (conformance)", r.Rule)
			}
		})
		t.Run("the first held refusal answers/"+level.String(), func(t *testing.T) {
			t.Parallel()
			// A member id that is not a FHIR id (request.shape, at
			// structural and strict) is read before the known-member check.
			const notAnID = "ex_ample"
			body := ehrParams(ehrCoverageParam(notAnID, "00001"), ehrOrderParam("sr1", notAnID), dtrQuestionnaire)
			env, rec, _, _ := dtrRowRecorded(t, newPrefetchSoR(), level, body, enriched(false, true))
			if refusesAt(level, RuleRequestShape) {
				refusedBeforeTheNetwork(t, env, rec, http.StatusBadRequest, msgDTRPatientIDNotFHIRID)
				return
			}
			refusedBeforeTheNetwork(t, env, rec, http.StatusForbidden, msgDTRPatientDoesNotResolve)
		})
	}
}

// Filled once the network rules have judged the request, the request is
// filled exactly as before: the same Patient record appended to the EHR's
// own bytes, the body sent the one the whole preparation builds.
func TestDTRIngress_TheFillIsUnchangedByWaiting(t *testing.T) {
	t.Parallel()
	body := ehrParams(ehrCoverageParam(prefetchMember, "00001"), ehrOrderParam("sr1", prefetchMember), dtrQuestionnaire)
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			t.Parallel()
			s := newPrefetchSoR()
			env, rec, _, _ := dtrRowRecorded(t, s, level, body, func(env *inProcessExchange) { optInEnrichment(env.originator, true) })
			if rec.Code != http.StatusOK || env.routeHitCount() != 1 {
				t.Fatalf("answer %d %s", rec.Code, rec.Body.String())
			}
			_, sent := sentOperation(t, env)
			g := prefetchGateway(newPrefetchSoR())
			g.cfg.ConformanceEnforcement = level
			optInEnrichment(g, true)
			whole, status, msg := g.prepareDTRPackageRequest(context.Background(), body)
			if status != 0 || whole.held != nil {
				t.Fatalf("whole preparation %d %s held %+v", status, msg, whole.held)
			}
			if !bytes.Equal(sent, relay.BytesForTest(whole.request)) {
				t.Fatalf("sent\n%s\nwant the body the whole preparation builds\n%s", sent, relay.BytesForTest(whole.request))
			}
			k := bytes.LastIndex(body, []byte("\n  ]"))
			if k < 0 || !bytes.HasPrefix(sent, body[:k]) || !bytes.HasSuffix(sent, body[k:]) || !bytes.Contains(sent[k:], []byte(`"resourceType" : "Patient"`)) {
				t.Fatalf("want the EHR's bytes with the Patient record appended, got\n%s", sent)
			}
		})
	}
}

// What could not be read is decoded once for the payor rule, however many
// payors it judges: N coverages naming payors by fullUrl beside K unread
// parts decode K parts, never N×K, so a large request costs the gateway
// one pass over what it could not read.
func TestDTRIngress_TheUnreadPartIsDecodedOnceForThePayorRule(t *testing.T) {
	var mu sync.Mutex
	decodes := 0
	was := decodeUnreadPart
	decodeUnreadPart = func(raw []byte, v *any) error {
		mu.Lock()
		decodes++
		mu.Unlock()
		return was(raw, v)
	}
	t.Cleanup(func() { decodeUnreadPart = was })
	const payors, parts = 40, 7
	params := []string{ehrOrderParam("sr1", prefetchMember), dtrQuestionnaire}
	var entries []string
	for i := 0; i < payors; i++ {
		url := "urn:uuid:org-" + strconv.Itoa(i)
		params = append(params, `{"name":"coverage","resource":`+refCoverage(prefetchMember, url)+`}`)
		entries = append(entries, refEntry(url, refOrg("pay-"+strconv.Itoa(i), "00001")))
	}
	params = append(params, `{"name":"payor","resource":`+refCollection(entries...)+`}`)
	for i := 0; i < parts; i++ {
		params = append(params, `{"name":"x`+strconv.Itoa(i)+`","part":{}}`)
	}
	g := prefetchGateway(newPrefetchSoR())
	g.cfg.PayerRouter = twoRegisteredPayers(t)
	p, status, msg := g.prepareDTRPackageRouting(context.Background(), ehrParams(params...))
	if status != 0 {
		t.Fatalf("prepare %d %s", status, msg)
	}
	if _, _, status, msg, _ := g.dtrIngressRecipient(context.Background(), p); status != 0 {
		t.Fatalf("recipient %d %s, want the payors resolved by their fullUrls", status, msg)
	}
	if decodes != parts {
		t.Fatalf("%d decodes of what could not be read for %d payors beside %d unread parts, want %d", decodes, payors, parts, parts)
	}
}

// A null fullUrl names nothing: an unread entry carrying one is no twin, and
// the payor its exact fullUrl names stays resolved.
func TestDTRIngress_ANullFullURLIsNoTwin(t *testing.T) {
	t.Parallel()
	order := ehrOrderParam("sr1", prefetchMember)
	coverage := `{"name":"coverage","resource":` + refCoverage(prefetchMember, "urn:uuid:org-1") + `}`
	payor := `{"name":"payor","resource":` + refCollection(refEntry("urn:uuid:org-1", refOrg("pay-1", "00001"))) + `}`
	unread := `{"name":"x","part":{"name":"o","resource":{"resourceType":"Bundle","type":"collection","entry":[{"fullUrl":null,"resource":[1]}]}}}`
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			t.Parallel()
			env, rec, _, r := dtrRowRecorded(t, newPrefetchSoR(), level, ehrParams(order, dtrQuestionnaire, coverage, payor, unread), nil)
			if r.Rule == RefusalRouting {
				t.Fatalf("answer %d %s: refused on routing for a null fullUrl", rec.Code, rec.Body.String())
			}
			if !refusesAt(level, RuleRequestShape) && (rec.Code != http.StatusOK || env.routeHitCount() != 1) {
				t.Fatalf("answer %d %s, want routed by the payor its fullUrl names", rec.Code, rec.Body.String())
			}
		})
	}
}

// Once an opt-in refusal is held, no later opt-in check judges the request,
// as when it was answered at once: each check after the first one held
// records no finding of its own.
func TestDTRIngress_NoCheckJudgesAfterAHeldRefusal(t *testing.T) {
	t.Parallel()
	noPatient := func(id string) string {
		return `{"name":"order","resource":{"resourceType":"ServiceRequest","id":"` + id + `","status":"active","intent":"order"}}`
	}
	other := `{"name":"referenced","resource":{"resourceType":"Observation","id":"o1","status":"final","code":{"text":"x"},"subject":{"reference":"Patient/other"}}}`
	cov := ehrCoverageParam(prefetchMember, "00001")
	for name, row := range map[string]struct {
		body  []byte
		level ConformanceEnforcement
	}{
		// The order checks, at strict (patient.mixed): two orders naming no
		// patient; one naming none, then another patient's.
		"a second order naming no patient":              {ehrParams(cov, ehrOrderParam("sr1", prefetchMember), noPatient("sr2"), noPatient("sr3"), dtrQuestionnaire), EnforcementStrict},
		"another patient's order after one naming none": {ehrParams(cov, ehrOrderParam("sr1", prefetchMember), noPatient("sr2"), ehrOrderParam("sr4", "other"), dtrQuestionnaire), EnforcementStrict},
		// The id check after another patient's order, at strict.
		"an id that is not a FHIR id after another patient's order": {ehrParams(ehrCoverageParam("ex_ample", "00001"), ehrOrderParam("sr1", "ex_ample"), ehrOrderParam("sr2", "other"), dtrQuestionnaire), EnforcementStrict},
		// The request's shape after the fence, at strict.
		"an unread part after the fence": {ehrParams(cov, ehrOrderParam("sr1", prefetchMember), dtrQuestionnaire, other, `{"name":"y","part":{}}`), EnforcementStrict},
		// The request's shape after the id check, at structural.
		"the request's shape after an id that is not a FHIR id": {ehrParams(ehrCoverageParam("ex_ample", "00001"), ehrOrderParam("sr1", "ex_ample"), dtrQuestionnaire, `{"name":"y","part":{}}`), EnforcementStructural},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, rec, findings, _ := dtrRowRecorded(t, newPrefetchSoR(), row.level, row.body, nil)
			if rec.Code < 400 || len(findings) != 1 {
				t.Fatalf("answer %d %s, findings %+v: want the first held refusal answered and nothing judged after it", rec.Code, rec.Body.String(), findings)
			}
		})
	}
}

// laneCounter counts the validations a lane is asked for, answering as inner.
type laneCounter struct {
	inner shnsdk.Validator
	mu    sync.Mutex
	n     int
}

func (c *laneCounter) Validate(ctx context.Context, resourceJSON []byte, profile string) (shnsdk.Result, error) {
	c.mu.Lock()
	c.n++
	c.mu.Unlock()
	return c.inner.Validate(ctx, resourceJSON, profile)
}

func (c *laneCounter) calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// With the participant's translation on (TRANSLATE_IG_LINES) and a payer at
// another line, the questionnaire-package request is still never translated:
// the translation step never runs, at any level. A request an opt-in check
// holds (the patient fence, at strict) is answered before anything is
// translated, certified, validated or sent: line selection only picks the
// route, and nothing it reaches judges the request ahead of the held answer.
func TestDTRIngress_TranslationNeverReachesTheRequestAheadOfTheHeldAnswer(t *testing.T) {
	other := `{"name":"referenced","resource":{"resourceType":"Observation","id":"o1","status":"final","code":{"text":"x"},"subject":{"reference":"Patient/other"}}}`
	clean := ehrParams(ehrOrderParam("sr1", prefetchMember), ehrCoverageParam(prefetchMember, "00001"), dtrQuestionnaire)
	fenced := ehrParams(ehrOrderParam("sr1", prefetchMember), ehrCoverageParam(prefetchMember, "00001"), dtrQuestionnaire, other)
	for _, level := range allLevels {
		for name, body := range map[string][]byte{"carried": clean, "held": fenced} {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				walked := swapStep(t, "pa.dtr")
				lane := &laneCounter{inner: shnsdk.NewFakeValidator()}
				s := newPrefetchSoR()
				env, rec, _, r := dtrRowRecorded(t, s, level, body, func(env *inProcessExchange) {
					env.originator.cfg.ValidatorsByContractLine = contractLanes(map[string]shnsdk.Validator{"2.0": lane, "2.1": lane})
					env.originator.cfg.EgressNativeLines = []string{"2.0"}
					env.originator.cfg.TranslateIGLines = true
					declareRecipientVersions(t, env, []string{"pa.dtr@2.1"})
				})
				if *walked != 0 {
					t.Fatalf("the translation step ran %d times: the request was translated", *walked)
				}
				if name == "held" && level == EnforcementStrict {
					if rec.Code != http.StatusForbidden || r.Rule != RefusalConformance || env.routeHitCount() != 0 {
						t.Fatalf("answer %d %s, recorded %s, sent %d: want the held fence refusal before anything is sent", rec.Code, rec.Body.String(), r.Rule, env.routeHitCount())
					}
					if n := lane.calls(); n != 0 {
						t.Fatalf("%d validations before the held answer: want none", n)
					}
					return
				}
				if rec.Code != http.StatusOK || env.routeHitCount() != 1 {
					t.Fatalf("answer %d %s: want the request carried", rec.Code, rec.Body.String())
				}
				if sent := env.lastRequestPayload(); !bytes.Contains(sent, []byte(`"Patient/`+prefetchMember+`"`)) {
					t.Fatalf("sent %s", sent)
				}
			})
		}
	}
}

// A held opt-in refusal never stands in for a network rule: with another
// patient's order held at strict, a binding the system of record cannot make
// is still answered as that failure, not as the held refusal, at every
// level.
func TestDTRIngress_AHeldRefusalNeverSkipsTheBinding(t *testing.T) {
	t.Parallel()
	body := ehrParams(ehrCoverageParam(prefetchMember, "00001"), ehrOrderParam("sr1", prefetchMember), ehrOrderParam("sr2", "other"), dtrQuestionnaire)
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			t.Parallel()
			env, rec, _, r := dtrRowRecorded(t, newPrefetchSoR(), level, body, func(env *inProcessExchange) {
				sor := env.originator.cfg.SoR
				env.originator.cfg.SoR = failingSoR{SystemOfRecord: sor, ContextSystemOfRecord: ReadSystemOfRecord(sor), err: &SoRReadError{Kind: SoRUnavailable}}
			})
			if rec.Code != http.StatusServiceUnavailable || r.Rule == RefusalConformance || env.routeHitCount() != 0 {
				t.Fatalf("answer %d %s, recorded %s: want the binding's failure answered, never the held refusal", rec.Code, rec.Body.String(), r.Rule)
			}
		})
	}
}

// A request carrying no coverage is routed by the one the system of record
// supplies: when it can find no one payer there, the request is refused on
// routing at every level, with the reason registered for it. A system that
// cannot answer is its own failure, never relabelled as a refusal.
func TestDTRIngress_TheCoverageObtainedIsRouting(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct {
		member string
		sor    func(*testing.T, *prefetchSoR)
		status int
		reason refusalReason // "" for the system's own failure
	}{
		"a member the system names no patient for": {strangerMember, nil, http.StatusUnprocessableEntity, reasonNoCoverageToRouteBy},
		"no Coverage held":                         {prefetchMember, func(t *testing.T, s *prefetchSoR) { s.answer(t, "Coverage", searchPage()) }, http.StatusUnprocessableEntity, reasonNoCoverage},
		"a system that cannot search for one": {prefetchMember, func(t *testing.T, s *prefetchSoR) {
			s.searches["Coverage"] = searchAnswer{err: &SearchError{Outcome: SearchUnsupported, Reason: "no search"}}
		}, http.StatusUnprocessableEntity, reasonCoverageNotSearchable},
		"Coverages naming two payers": {prefetchMember, func(t *testing.T, s *prefetchSoR) {
			s.answer(t, "Coverage", searchPage(sorCoverage("ca", "00001"), sorCoverage("cb", "00002")))
		}, http.StatusUnprocessableEntity, reasonMemberCoverageTwoPayers},
		"a system that answers unreadably": {prefetchMember, func(t *testing.T, s *prefetchSoR) {
			s.searches["Coverage"] = searchAnswer{err: &SearchError{Outcome: SearchMalformed, Reason: "unreadable"}}
		}, http.StatusUnprocessableEntity, ""},
		"a system that is unavailable": {prefetchMember, func(t *testing.T, s *prefetchSoR) {
			s.searches["Coverage"] = searchAnswer{err: &SearchError{Outcome: SearchUnavailable, Reason: "down"}}
		}, http.StatusServiceUnavailable, ""},
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				s := newPrefetchSoR()
				if row.sor != nil {
					row.sor(t, s)
				}
				body := ehrParams(ehrOrderParam("sr1", row.member), dtrQuestionnaire)
				env, rec, _, r := dtrRowRecorded(t, s, level, body, nil)
				if rec.Code != row.status || env.routeHitCount() != 0 {
					t.Fatalf("answer %d %s, %d sent: want %d before anything is sent", rec.Code, rec.Body.String(), env.routeHitCount(), row.status)
				}
				if row.reason == "" {
					if r.Rule == RefusalRouting || r.RefusalReason != "" {
						t.Fatalf("recorded %s %q: the system's own failure is no routing refusal", r.Rule, r.RefusalReason)
					}
					return
				}
				wantRefusal(t, r, row.status, RefusedByProviderGateway, RefusalRouting)
				if r.RefusalReason != string(row.reason) {
					t.Fatalf("reason %q, want %q", r.RefusalReason, row.reason)
				}
			})
		}
	}
}
