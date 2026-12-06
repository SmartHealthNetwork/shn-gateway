//go:build !shn_coreonly

package engine

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	vocab "github.com/SmartHealthNetwork/shn-gateway/recording"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// A record the system of record answers for another patient refuses the
// request 502 at every level, with nothing sent, on the provider's CDS Hooks
// and $questionnaire-package ingress alike, and is recorded by what it is.
// Where the record would be added to the request (the opt-in's fill), it is
// the fidelity of this gateway's own edit, stage build. Read only to route
// by (the default; under the opt-in, a system naming the patient by another
// id, or one refusing the opt-in's search), nothing of it is added: no
// network rule refuses it, and the gateway answers for its system's failure
// (upstream-error, naming no rule).
func TestFillFence_AnotherPatientsRecordIsRecordedByPath(t *testing.T) {
	t.Parallel()
	otherCoverage := strings.Replace(sorPayorCoverage("cov-a", "active", "pay-a"), "Patient/"+prefetchSoRID, "Patient/other", 1)
	answering := func(coverage string) func(*testing.T) *prefetchSoR {
		return func(t *testing.T) *prefetchSoR {
			s := newPrefetchSoR()
			s.answer(t, "Coverage", searchPage(coverage))
			return s
		}
	}
	elsewhere := func(t *testing.T) *prefetchSoR {
		// In a system naming the patient sor-9, a Coverage naming the
		// member's id is another patient's.
		s := answering(sorPayorCoverage("cov-a", "active", "pay-a"))(t)
		s.sorID = "sor-9"
		return s
	}
	searchRefused := func(t *testing.T) *prefetchSoR {
		s := newPrefetchSoR()
		s.byQuery[enrichedCoverageQuery] = searchAnswer{err: &SearchError{Outcome: SearchUnsupported, Reason: "status filter not supported"}}
		s.byQuery[routingCoverageQuery] = searchAnswer{res: resultOf(t, "Coverage", searchPage(otherCoverage))}
		return s
	}
	searchFoundNone := func(t *testing.T) *prefetchSoR {
		s := newPrefetchSoR()
		s.byQuery[enrichedCoverageQuery] = searchAnswer{res: resultOf(t, "Coverage", searchPage())}
		s.byQuery[routingCoverageQuery] = searchAnswer{res: resultOf(t, "Coverage", searchPage(otherCoverage))}
		return s
	}
	// Two active Coverages: the first, the patient's own, is the one
	// appended; the second, another patient's, is read only to route by.
	secondMatch := func(t *testing.T) *prefetchSoR {
		s := newPrefetchSoR()
		s.answer(t, "Coverage", searchPage(sorPayorCoverage("cov-own", "active", "pay-a"), strings.Replace(otherCoverage, `"cov-a"`, `"cov-b"`, 1)))
		return s
	}
	// A system that ignores the opt-in's status filter answers a cancelled
	// Coverage first: the active one after it is the one appended, and it
	// is fenced first, so the record is the edit's whatever the order.
	appendedLater := func(t *testing.T) *prefetchSoR {
		s := newPrefetchSoR()
		cancelled := strings.Replace(sorPayorCoverage("cov-b", "cancelled", "pay-a"), "Patient/"+prefetchSoRID, "Patient/other", 1)
		s.answer(t, "Coverage", searchPage(cancelled, otherCoverage))
		return s
	}
	otherPatientRead := func(*testing.T) *prefetchSoR {
		s := newPrefetchSoR()
		s.reads["Patient/"+prefetchSoRID] = otherPatient
		return s
	}
	type row struct {
		route    string // "crd" or "dtr"
		enrich   bool
		sor      func(*testing.T) *prefetchSoR
		fidelity bool
	}
	rows := map[string]row{
		"crd/coverage routed by only, by default":                       {"crd", false, answering(otherCoverage), false},
		"crd/coverage routed by only, under the opt-in, another id":     {"crd", true, elsewhere, false},
		"crd/coverage routed by only, the opt-in's search refused":      {"crd", true, searchRefused, false},
		"crd/coverage routed by only, the opt-in's search found none":   {"crd", true, searchFoundNone, false},
		"crd/coverage added under the opt-in":                           {"crd", true, answering(otherCoverage), true},
		"crd/patient added under the opt-in":                            {"crd", true, otherPatientRead, true},
		"dtr/coverage routed by only, by default":                       {"dtr", false, answering(otherCoverage), false},
		"dtr/coverage routed by only, by default, another id":           {"dtr", false, elsewhere, false},
		"dtr/coverage routed by only, under the opt-in, another id":     {"dtr", true, elsewhere, false},
		"dtr/coverage routed by only, the opt-in's search refused":      {"dtr", true, searchRefused, false},
		"dtr/coverage added under the opt-in":                           {"dtr", true, answering(otherCoverage), true},
		"dtr/coverage routed by only, under the opt-in, a second match": {"dtr", true, secondMatch, false},
		"dtr/patient added under the opt-in":                            {"dtr", true, otherPatientRead, true},
		"dtr/coverage added under the opt-in, after one not chosen":     {"dtr", true, appendedLater, true},
	}
	for name, row := range rows {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				s := row.sor(t)
				var env *inProcessExchange
				var rec *httptest.ResponseRecorder
				var r ExchangeRecord
				if row.route == "crd" {
					body := ehrRequest(patientOnly)
					if strings.HasPrefix(name, "crd/patient") {
						body = ehrRequest("-")
					}
					env, rec, r = crdRowRecorded(t, s, level, body, row.enrich)
				} else {
					body := ehrParams(ehrOrderParam("sr1", prefetchMember), dtrQuestionnaire)
					if strings.HasPrefix(name, "dtr/patient") {
						body = ehrParams(ehrOrderParam("sr1", prefetchMember), ehrCoverageParam(prefetchMember, "00001"), dtrQuestionnaire)
					}
					env, rec, _, r = dtrRowRecorded(t, s, level, body, func(env *inProcessExchange) { optInEnrichment(env.originator, row.enrich) })
				}
				if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), fillFencedOtherPatient) || env.routeHitCount() != 0 {
					t.Fatalf("answer %d %s, %d sent: want 502 %q before anything is sent", rec.Code, rec.Body.String(), env.routeHitCount(), fillFencedOtherPatient)
				}
				if row.fidelity {
					wantRefusal(t, r, http.StatusBadGateway, RefusedByProviderGateway, RefusalFidelity)
					if r.RefusalStage != vocab.RefusalStageBuild {
						t.Fatalf("stage %q, want %q", r.RefusalStage, vocab.RefusalStageBuild)
					}
					return
				}
				if r.Outcome != ExchangeUpstreamError || r.Rule != "" || r.RefusedBy != "" {
					t.Fatalf("recorded %s by %q on %q: want the system's own failure, upstream-error, naming no rule", r.Outcome, r.RefusedBy, r.Rule)
				}
			})
		}
	}
}

// crdRowRecorded posts body to the provider's CDS Hooks ingress route, as
// levelIngressRowWith does, and returns the call's exchange record.
func crdRowRecorded(t *testing.T, s *prefetchSoR, level ConformanceEnforcement, body []byte, enrich bool) (*inProcessExchange, *httptest.ResponseRecorder, ExchangeRecord) {
	t.Helper()
	env := newInProcessExchange(t)
	env.originator.cfg.SoR = s.sor()
	env.originator.cfg.ConformanceEnforcement = level
	optInEnrichment(env.originator, enrich)
	var got exchangeRecords
	env.originator.cfg.ExchangeObserved = got.observe
	rec := httptest.NewRecorder()
	env.originator.ingressRoute(RouteCRD)(rec, crdIngressPost(body))
	return env, rec, got.only(t)
}

// A Coverage the provider's own fhirServer answers for another patient
// refuses a CDS Hooks request 502 at every level, with nothing sent. The
// read is the gateway's own and what it reads is carried once routed (E-07),
// so it is the fidelity of that edit, refused at its build, though the
// routing read meets it before the carry does.
func TestFillFence_AnotherPatientsFHIRServerCoverageIsTheEditsFidelity(t *testing.T) {
	t.Parallel()
	beneficiary := `"beneficiary":{"reference":"Patient/` + strangerMember + `"},`
	for name, answer := range map[string]string{
		"by Patient id": coverageSearchset("someone-else", "00001"),
		"by identifier": strings.Replace(coverageSearchset(strangerMember, "00001"), beneficiary,
			`"beneficiary":{"type":"Patient","identifier":{"system":"`+shnsdk.MemberSystem+`","value":"someone-else"}},`, 1),
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				e := newEHRServer(t, ehrAnswer(200, "application/fhir+json", answer))
				env, _ := fhirServerEnv(t, e, FHIRServerReadPrivate)
				env.originator.cfg.ConformanceEnforcement = level
				var got exchangeRecords
				env.originator.cfg.ExchangeObserved = got.observe
				rec := httptest.NewRecorder()
				env.originator.ingressRoute(RouteCRD)(rec, crdIngressPost(fhirServerRequest(e.base)))
				refusedBeforeTheNetwork(t, env, rec, http.StatusBadGateway, fhirServerOtherPatient)
				r := got.only(t)
				wantRefusal(t, r, http.StatusBadGateway, RefusedByProviderGateway, RefusalFidelity)
				if r.RefusalStage != vocab.RefusalStageBuild {
					t.Fatalf("stage %q, want %q", r.RefusalStage, vocab.RefusalStageBuild)
				}
			})
		}
	}
}
