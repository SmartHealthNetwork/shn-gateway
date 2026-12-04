//go:build !shn_coreonly

package engine

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// A payer's $questionnaire-package answer is carried to the EHR exactly as the
// payer sent it at each DTR line the provider's gateway declares, at every
// conformance level, with module 2 (translation) and enrichment off: the
// participant's defaults. Each line is its own top-level test, so the engine's
// hash shards spread them, and each asserts the line the leg was sent at, read
// from the sealed request's frame, not the line the test meant to set.
//
// The answer is in the line's own names: 2.0.1's and 2.1.0's PackageBundle and
// operationOutcome, 2.2.0's packagebundle and outcome. Its package Bundle holds
// exactly one Questionnaire, and, at 2.1.0 and 2.2.0, exactly one DTR
// QuestionnaireResponse (the QPackageBundle's questionnaire and
// questionnaireResponse slices: dtr.md DTR-sd-qpkgbundle-entry-q and
// DTR-sd-qpkgbundle-entry-qr), and the retrieval is synchronous (DTR-bg-902).

func TestDTRPackageAnswer_CarriedAsSentAtDTR20(t *testing.T) {
	t.Parallel()
	dtrPackageAnswerCarriedAtLine(t, "2.0")
}

func TestDTRPackageAnswer_CarriedAsSentAtDTR21(t *testing.T) {
	t.Parallel()
	dtrPackageAnswerCarriedAtLine(t, "2.1")
}

func TestDTRPackageAnswer_CarriedAsSentAtDTR22(t *testing.T) {
	t.Parallel()
	dtrPackageAnswerCarriedAtLine(t, "2.2")
}

// dtrLineAnswers is, per DTR line, the provider's declaration, a package answer
// in that line's names, and how many QuestionnaireResponse entries its package
// Bundle holds (2.0.1's package profile has no such slice).
var dtrLineAnswers = map[string]struct {
	declared []string
	answer   []byte
	qrs      int
}{
	"2.0": {declares20, e08Answer("PackageBundle", []string{"Questionnaire"}, false, "operationOutcome"), 0},
	"2.1": {declares21, e08Answer("PackageBundle", []string{"Questionnaire", "QuestionnaireResponse"}, false, "operationOutcome"), 1},
	"2.2": {declares22, e08Answer("packagebundle", []string{"Questionnaire", "QuestionnaireResponse"}, false, "outcome"), 1},
}

func dtrPackageAnswerCarriedAtLine(t *testing.T, line string) {
	t.Helper()
	row, ok := dtrLineAnswers[line]
	if !ok {
		t.Fatalf("no DTR line %q", line)
	}
	if q, qr := dtrPackageEntryCounts(t, row.answer); q != 1 || qr != row.qrs {
		t.Fatalf("fixture at %s: the package holds %d Questionnaire and %d QuestionnaireResponse entries, want 1 and %d", line, q, qr, row.qrs)
	}
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			r := e08RowTuned(t, level, row.declared, row.answer, nil, nil, nil, func(g *Gateway) {
				g.cfg.TranslateIGLines = false
				g.cfg.EnrichNativeRequests = false
			})
			if got, want := frameClaim(t, r.env.lastRequestPayload()), "pa.dtr@"+line; got != want {
				t.Fatalf("the leg was sent at %q, want %q", got, want)
			}
			r.wantAnswered(t, row.answer, false)
			for _, f := range r.findings {
				if f.LegType == dtrLeg {
					t.Fatalf("a finding for an answer valid at the routed line %s: %+v", line, f)
				}
			}
		})
	}
}

// dtrPackageEntryCounts is how many Questionnaire and QuestionnaireResponse
// entries the package Bundle of a $questionnaire-package answer holds, read
// from its PackageBundle or packagebundle parameter.
func dtrPackageEntryCounts(t *testing.T, answer []byte) (questionnaires, responses int) {
	t.Helper()
	var params struct {
		Parameter []struct {
			Name     string `json:"name"`
			Resource struct {
				ResourceType string `json:"resourceType"`
				Entry        []struct {
					Resource struct {
						ResourceType string `json:"resourceType"`
					} `json:"resource"`
				} `json:"entry"`
			} `json:"resource"`
		} `json:"parameter"`
	}
	if err := json.Unmarshal(answer, &params); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	for _, p := range params.Parameter {
		if (p.Name != "PackageBundle" && p.Name != "packagebundle") || p.Resource.ResourceType != "Bundle" {
			continue
		}
		for _, e := range p.Resource.Entry {
			switch e.Resource.ResourceType {
			case "Questionnaire":
				questionnaires++
			case "QuestionnaireResponse":
				responses++
			}
		}
	}
	return questionnaires, responses
}

// The EHR's $questionnaire-package request, POSTed to the provider's one DTR
// endpoint, is routed behind it to the payer its Coverage names and carried to
// the payer's side exactly as sent, at each DTR line the provider's gateway
// declares, at every conformance level, with module 2 and enrichment off. Each
// line is its own top-level test (the engine's hash shards spread them), and
// each asserts the line the leg was sent at, read from the sealed request's
// frame.
//
// At 2.0.1 and 2.1.0 a row carries the referenced input, holding the payer's
// Organization and nothing from supportingInformation; 2.2.0's
// OperationDefinition has no referenced input, so its rows carry none. The
// rows evidence dtr.md DTR-bg-901 (one endpoint, routing behind it),
// DTR-spec-932 (each Coverage's payer), DTR-spec-933 (POST) and, at 2.0.1 and
// 2.1.0, DTR-op-qpkg-902.

func TestDTRIngress_PackageRequestCarriedAtDTR20(t *testing.T) {
	t.Parallel()
	dtrPackageRequestCarriedAtLine(t, "2.0")
}

func TestDTRIngress_PackageRequestCarriedAtDTR21(t *testing.T) {
	t.Parallel()
	dtrPackageRequestCarriedAtLine(t, "2.1")
}

func TestDTRIngress_PackageRequestCarriedAtDTR22(t *testing.T) {
	t.Parallel()
	dtrPackageRequestCarriedAtLine(t, "2.2")
}

// dtrLineRequests is, per DTR line, the EHR requests a payer of that line
// takes: a Coverage naming its payer inline, and, where the line defines the
// referenced input, a Coverage whose payor is the referenced Organization.
func dtrLineRequests(line string) map[string][]byte {
	rows := map[string][]byte{
		"a Coverage naming its payer inline, an order and a canonical": ehrParams(ehrCoverageParam(prefetchMember, "00001"), ehrOrderParam("sr1", prefetchMember), dtrQuestionnaire),
	}
	if line != "2.2" {
		rows["a Coverage whose payor is the referenced Organization"] = dtrPayorParams(refCoverage(prefetchMember, "Organization/pay-1"), refOrg("pay-1", "00001"))
	}
	return rows
}

func dtrPackageRequestCarriedAtLine(t *testing.T, line string) {
	t.Helper()
	row, ok := dtrLineAnswers[line]
	if !ok {
		t.Fatalf("no DTR line %q", line)
	}
	for name, body := range dtrLineRequests(line) {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				s := newPrefetchSoR()
				env, rec := dtrIngressAtLine(t, s, level, row.declared, body)
				if rec.Code != http.StatusOK || env.routeHitCount() != 1 {
					t.Fatalf("answer %d %s, %d legs sent; want the payer's answer over one leg", rec.Code, rec.Body.String(), env.routeHitCount())
				}
				if got, want := frameClaim(t, env.lastRequestPayload()), "pa.dtr@"+line; got != want {
					t.Fatalf("the leg was sent at %q, want %q", got, want)
				}
				op, sent := sentOperation(t, env)
				if op != shnsdk.FrameOperationQuestionnairePackage {
					t.Fatalf("operation header %q", op)
				}
				if !bytes.Equal(sent, body) {
					t.Fatalf("the payer's side received other bytes:\n got %s\nwant %s", sent, body)
				}
				if searched, read := s.calls(); len(searched) != 0 || len(read) != 0 {
					t.Fatalf("the system of record was asked for a payor the request carries: searched %v, read %v", searched, read)
				}
				if !bytes.Equal(rec.Body.Bytes(), packageAnswer) {
					t.Fatalf("the EHR received other bytes: %s", rec.Body.Bytes())
				}
			})
		}
	}
}

// dtrIngressAtLine posts body to the provider's DTR ingress at level, the
// provider's gateway declaring declared, module 2 and enrichment off, the payer
// declaring framed operations and answering with packageAnswer.
func dtrIngressAtLine(t *testing.T, s *prefetchSoR, level ConformanceEnforcement, declared []string, body []byte) (*inProcessExchange, *httptest.ResponseRecorder) {
	t.Helper()
	env := newInProcessExchange(t)
	env.originator.cfg.SoR = s.sor()
	env.originator.cfg.ConformanceEnforcement = level
	env.originator.cfg.DeclaredContractVersions = declared
	env.originator.cfg.TranslateIGLines = false
	optInEnrichment(env.originator, false)
	declareFramedDTR(t, env, true)
	env.payerReturns(LegResult{Response: testResponse(packageAnswer)})
	return env, postDTRIngress(env, body)
}

// The network's own security refusals on the provider's DTR package route hold
// at each DTR line the provider's gateway declares, at every conformance level:
// a request with no bearer, or with a bearer signed by a key no client
// registered, is refused 401 (authentication); a client registered only for
// another route's scope is refused 403 insufficient_scope (per-leg authority),
// and the refusal is on the exchange record (audit); a client registered for
// the route's own scope is admitted. One representative refusal per primitive,
// at each line (dtr.md DTR-spec-4 and DTR-sec-1), each asserting the line the
// gateway would send the leg at. Not parallel: providerDirectBearer numbers its
// assertions from one package counter, as the route-scope tests do.

func TestDTRIngress_SecurityRefusalsAtDTR20(t *testing.T) {
	dtrSecurityRefusalsAtLine(t, "2.0")
}

func TestDTRIngress_SecurityRefusalsAtDTR21(t *testing.T) {
	dtrSecurityRefusalsAtLine(t, "2.1")
}

func TestDTRIngress_SecurityRefusalsAtDTR22(t *testing.T) {
	dtrSecurityRefusalsAtLine(t, "2.2")
}

func dtrSecurityRefusalsAtLine(t *testing.T, line string) {
	t.Helper()
	row, ok := dtrLineAnswers[line]
	if !ok {
		t.Fatalf("no DTR line %q", line)
	}
	var route paRouteRequest
	for _, r := range paRouteRequests {
		if r.name == "DTR package" {
			route = r
		}
	}
	if route.name == "" {
		t.Fatal("no DTR package route in paRouteRequests")
	}
	priv, pub := newTestClientKey(t)
	other, _ := newTestClientKey(t)
	for _, level := range allLevels {
		gateway := func(t *testing.T, scopes []string, got *exchangeRecords) *Gateway {
			t.Helper()
			g := providerScopeGateway(t, pub, scopes, func(c *Config) {
				c.ConformanceEnforcement = level
				c.DeclaredContractVersions = row.declared
				if got != nil {
					c.ExchangeObserved = got.observe
				}
			})
			if tok, err := g.selectLegToken("payer", dtrLeg); err != nil || tok != "pa.dtr@"+line {
				t.Fatalf("the gateway would send the leg at %q (%v), want pa.dtr@%s", tok, err, line)
			}
			return g
		}
		t.Run("authentication, no bearer/"+level.String(), func(t *testing.T) {
			rec := providerCall(gateway(t, []string{route.own}, nil), route.method, route.path, "")
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("answer %d %s, want 401", rec.Code, rec.Body)
			}
		})
		t.Run("authentication, an unregistered key/"+level.String(), func(t *testing.T) {
			rec := providerCall(gateway(t, []string{route.own}, nil), route.method, route.path, providerDirectBearer(t, other, "", route.path))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("answer %d %s, want 401", rec.Code, rec.Body)
			}
		})
		t.Run("per-leg authority, another route's scope/"+level.String(), func(t *testing.T) {
			var got exchangeRecords
			rec := providerCall(gateway(t, []string{"system/Task.c"}, &got), route.method, route.path, providerDirectBearer(t, priv, "", route.path))
			got.mu.Lock()
			n := len(got.recs)
			got.mu.Unlock()
			if n != 1 {
				t.Fatalf("%d exchange records, want the refusal recorded once", n)
			}
			wantScopeRefused(t, rec, &got, route)
		})
		t.Run("the route's own scope is admitted/"+level.String(), func(t *testing.T) {
			wantScopeAdmitted(t, providerCall(gateway(t, []string{route.own}, nil), route.method, route.path, providerDirectBearer(t, priv, "", route.path)))
		})
	}
}
