//go:build !shn_coreonly

package engine

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
	"github.com/golang-jwt/jwt/v5"
)

type unreadableIngressBody struct{}

func (unreadableIngressBody) Read([]byte) (int, error) { return 0, errors.New("read failed") }
func (unreadableIngressBody) Close() error             { return nil }

func TestFHIRIngressLocalErrors(t *testing.T) {
	for _, protocol := range []string{"pas", "dtr"} {
		for _, tc := range []struct {
			name   string
			bypass bool
			body   io.ReadCloser
			status int
		}{
			{"authentication", false, io.NopCloser(strings.NewReader("{}")), 401},
			{"body read", true, unreadableIngressBody{}, 400},
			{"malformed", true, io.NopCloser(strings.NewReader("{")), 400},
			{"missing fields", true, io.NopCloser(strings.NewReader(`{"resourceType":"Bundle","entry":[]}`)), 400},
		} {
			t.Run(protocol+"/"+tc.name, func(t *testing.T) {
				g := &Gateway{cfg: Config{ingressAuthBypass: tc.bypass}}
				r := httptest.NewRequest(http.MethodPost, "/", tc.body)
				w := httptest.NewRecorder()
				if protocol == "pas" {
					g.handlePASIngress(w, r)
				} else {
					g.handleDTRIngress(w, r)
				}
				assertFHIRIngressError(t, w, tc.status)
			})
		}
	}
}

func assertFHIRIngressError(t *testing.T, w *httptest.ResponseRecorder, status int) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status=%d want=%d body=%s", w.Code, status, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); got != "application/fhir+json" {
		t.Errorf("Content-Type=%q", got)
	}
	var oo struct {
		ResourceType string                                         `json:"resourceType"`
		Issue        []struct{ Severity, Code, Diagnostics string } `json:"issue"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &oo); err != nil {
		t.Fatal(err)
	}
	if oo.ResourceType != "OperationOutcome" || len(oo.Issue) != 1 || oo.Issue[0].Severity != "error" || oo.Issue[0].Code == "" || oo.Issue[0].Diagnostics == "" {
		t.Errorf("invalid OperationOutcome: %s", w.Body.String())
	}
	// FHIR R4 IssueType codes (https://hl7.org/fhir/R4/codesystem-issue-type.html),
	// pinned independently of the response encoder.
	wantCode := map[int]string{400: "invalid", 401: "login", 403: "forbidden", 422: "not-supported", 500: "processing", 502: "processing", 503: "transient", 504: "timeout"}[status]
	if len(oo.Issue) == 1 && oo.Issue[0].Code != wantCode {
		t.Errorf("issue code=%q want=%q", oo.Issue[0].Code, wantCode)
	}
}

func TestFHIRIngressKeyStoreOutage(t *testing.T) {
	priv, pub := newTestClientKey(t)
	now := ingressFixedClock()()
	kid, err := newKID()
	if err != nil {
		t.Fatal(err)
	}
	bearer := mintAssertionKID(t, priv, kid, jwt.MapClaims{"client_id": "br-provider", "aud": testIngressBaseURL, "iat": now.Unix(), "exp": now.Add(time.Minute).Unix()})
	for _, path := range []string{"/Claim/$submit", "/Questionnaire/$questionnaire-package"} {
		t.Run(path, func(t *testing.T) {
			eph, err := newEphemeralKeyStore()
			if err != nil {
				t.Fatal(err)
			}
			down := &unavailableKeyStore{IngressKeyStore: eph}
			g := gatewayWithAuthStores(t, "br-provider", pub, down, nil)
			req := httptest.NewRequest(http.MethodPost, testIngressBaseURL+path, strings.NewReader("{}"))
			req.Header.Set("Authorization", "Bearer "+bearer)
			w := httptest.NewRecorder()
			g.Handler().ServeHTTP(w, req)
			assertFHIRIngressError(t, w, 503)
			if w.Header().Get("Cache-Control") != "no-store" || down.calls != 1 || len(g.ExchangeSnapshot()) != 0 {
				t.Fatal("outage must consult store once, refuse before exchange, and prevent caching")
			}
		})
	}
}

// Encoder coverage, not handler branch coverage. DTR's defensive marshal failure
// is unreachable with parsed RawMessages, and its envelope adaptation cannot
// fail: egressAdapt passes dtr-questionnaire-fetch bytes through unchanged.
// Keep their defensive encodings covered without inventing a runtime fault seam.
// Reachable failures are exercised through the handlers in the other tests.
func TestFHIRIngressFailureEncoding(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		write  func(http.ResponseWriter)
	}{
		{"store unavailable", 503, func(w http.ResponseWriter) { writeStoreUnavailable(w, "ingress key store unavailable") }},
		{"route refusal", 422, func(w http.ResponseWriter) {
			if !(&Gateway{}).relayOriginationError(w, &RouteRefusalError{Contract: "pa.dtr", LegType: "dtr-questionnaire-fetch", Recipient: "payer"}) {
				t.Fatal("route refusal not handled")
			}
		}},
		{"adaptation or unframed relay failure", 502, func(w http.ResponseWriter) {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "exchange failed"})
		}},
		{"build failure", 500, func(w http.ResponseWriter) {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "build dtr fetch failed"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			tc.write(&fhirOperationWriter{w})
			assertFHIRIngressError(t, w, tc.status)
			if tc.status == 503 && w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("store failure must not be cached")
			}
		})
	}
}

func TestFHIRIngressPreservesFramedUpstreamFailure(t *testing.T) {
	for _, contentType := range []string{"application/fhir+json", "application/json", ""} {
		t.Run(contentType, func(t *testing.T) {
			const body = "{\"resourceType\":\"OperationOutcome\",\"issue\":[{\"severity\":\"error\",\"code\":\"business-rule\",\"diagnostics\":\"payer refusal\"}]}\n"
			w := httptest.NewRecorder()
			if !(&Gateway{}).relayOriginationError(&fhirOperationWriter{w}, &RelayError{Status: 409, Body: []byte(body), ContentType: contentType, leg: "pas-claim"}) {
				t.Fatal("framed failure not handled")
			}
			wantType := contentType
			if wantType == "" {
				wantType = "application/fhir+json"
			}
			if w.Code != 409 || w.Body.String() != body || w.Header().Get("Content-Type") != wantType {
				t.Fatalf("upstream answer changed: %d %s %s", w.Code, w.Header(), w.Body.String())
			}
		})
	}
}

// TestFHIRIngressRelaysEitherCounterpartRefusalAsSent is the mixed roll at
// the requester: a counterpart gateway before the release that writes its
// own refusal on a FHIR leg as an OperationOutcome answers {"error"}
// (application/json), and one from that release answers the OperationOutcome;
// this gateway relays either to its FHIR client byte for byte with its own
// media type, never re-enveloping a counterpart's answer.
func TestFHIRIngressRelaysEitherCounterpartRefusalAsSent(t *testing.T) {
	for name, row := range map[string]struct{ body, ct string }{
		"an earlier counterpart's {error}": {`{"error":"not an address this payer issued, or its base or key changed; fetch the package again"}` + "\n", "application/json"},
		"a counterpart's OperationOutcome": {`{"issue":[{"code":"not-supported","diagnostics":"not an address this payer issued, or its base or key changed; fetch the package again","severity":"error"}],"resourceType":"OperationOutcome"}`, "application/fhir+json"},
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			if !(&Gateway{}).relayOriginationError(&fhirOperationWriter{w}, &RelayError{Status: http.StatusUnprocessableEntity, Body: []byte(row.body), ContentType: row.ct, leg: "dtr-questionnaire-fetch"}) {
				t.Fatal("framed refusal not handled")
			}
			if w.Code != http.StatusUnprocessableEntity || w.Body.String() != row.body || w.Header().Get("Content-Type") != row.ct {
				t.Fatalf("the counterpart's refusal changed: %d %q %s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
			}
		})
	}
}

// The CDS Hooks routes keep their own content type, application/json, and
// their JSON error member, marked the network's by RefusalHeader alone.
func TestNonFHIRIngressKeepsJSONErrors(t *testing.T) {
	for _, handler := range []func(http.ResponseWriter, *http.Request){(&Gateway{}).handleCRDIngress, (&Gateway{}).handleCDSDiscovery} {
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{}")))
		if w.Code != 401 || w.Header().Get("Content-Type") != "application/json" || !strings.Contains(w.Body.String(), `"error":`) || w.Header().Get(RefusalHeader) == "" {
			t.Fatalf("non-FHIR envelope changed: %d %s %s", w.Code, w.Header(), w.Body.String())
		}
	}
}

func TestFHIRIngressExchangeFailures(t *testing.T) {
	t.Parallel()
	const coverage = `{"resourceType":"Coverage","id":"cov1","beneficiary":{"reference":"Patient/MBR-COVERED"},"payor":[{"identifier":{"system":"urn:oid:2.16.840.1.113883.6.300","value":"00001"}}]}`
	for _, protocol := range []string{"pas", "dtr"} {
		body := `{"resourceType":"Bundle","type":"collection","entry":[{"resource":{"resourceType":"Patient","id":"MBR-COVERED"}},{"resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR-COVERED"}}},{"resource":{"resourceType":"ServiceRequest","subject":{"reference":"Patient/MBR-COVERED"}}},{"resource":` + coverage + `}]}`
		if protocol == "dtr" {
			body = `{"resourceType":"Parameters","parameter":[{"name":"questionnaire","valueCanonical":"urn:test:questionnaire"},{"name":"coverage","resource":` + coverage + `}]}`
		}
		failures := []string{"framed upstream", "unframed transport", "unsupported contract", "payer absent"}
		if protocol == "pas" {
			failures = append(failures, "unattested item")
		}
		for _, failure := range failures {
			t.Run(protocol+"/"+failure, func(t *testing.T) {
				env := newInProcessExchange(t)
				if protocol == "dtr" {
					declareFramedDTR(t, env, true)
				}
				requestBody := body
				const upstream = `{"resourceType":"OperationOutcome","issue":[{"severity":"error","code":"business-rule","diagnostics":"payer refusal"}]}`
				env.payerReturns(LegResult{Status: 409, Response: testResponse([]byte(upstream))})
				switch failure {
				case "unframed transport":
					env.substrate.mutateResp = func([]byte) []byte { return []byte(`{`) }
				case "unsupported contract":
					// Refused only under the participant's own setting; by
					// default the pair is carried (line_carry_test.go).
					env.originator.cfg.RequireSharedLine = true
					declareRecipientVersions(t, env, []string{"pa.crd@2.0"})
				case "payer absent":
					requestBody = strings.ReplaceAll(body, `,"payor":[{"identifier":{"system":"urn:oid:2.16.840.1.113883.6.300","value":"00001"}}]`, "")
				case "unattested item":
					item, err := shnsdk.BuildManualAttestedItem("functional-status-oswestry", "42", shnsdk.Attestation{NPI: "1999999999", Text: "I attest these are my clinical findings.", When: "2026-06-04"})
					if err != nil {
						t.Fatal(err)
					}
					qr := `{"resource":{"resourceType":"QuestionnaireResponse","subject":{"reference":"Patient/MBR-COVERED"},"item":[` + string(stripItemExtension(t, item)) + `]}},`
					requestBody = strings.Replace(body, `"entry":[`, `"entry":[`+qr, 1)
				}
				w := httptest.NewRecorder()
				r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(requestBody))
				if protocol == "pas" {
					env.originator.handlePASIngress(w, r)
				} else {
					env.originator.handleDTRIngress(w, r)
				}
				switch failure {
				case "framed upstream":
					if w.Code != 409 || w.Body.String() != upstream || w.Header().Get("Content-Type") != "application/fhir+json" {
						t.Fatalf("upstream reply changed: %d %s %s", w.Code, w.Header(), w.Body.String())
					}
				case "unframed transport":
					assertFHIRIngressError(t, w, 502)
				case "unsupported contract", "payer absent":
					assertFHIRIngressError(t, w, 422)
				case "unattested item":
					assertFHIRIngressError(t, w, 403)
					if !strings.Contains(w.Body.String(), "FR-16") {
						t.Fatalf("attestation diagnostic lost: %s", w.Body.String())
					}
				}
			})
		}
	}
}

// TestFHIRIngressHubLegTimeoutIsTimeoutOutcome: a $submit whose Hub leg produces
// no answer within the gateway's leg deadline answers 504 as an OperationOutcome
// with issue code "timeout" and the reason text carrying the budget. The Hub is
// held open until the deadline; nothing else in the exchange is changed.
func TestFHIRIngressHubLegTimeoutIsTimeoutOutcome(t *testing.T) {
	env := newInProcessExchange(t)
	base := env.originator.cfg.Client.Transport
	held := diagnosticRoundTripper(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/route") {
			select {
			case <-time.After(5 * time.Second):
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		return base.RoundTrip(r)
	})
	env.originator.cfg.Client = &http.Client{Transport: held, Timeout: 50 * time.Millisecond}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/Claim/$submit", strings.NewReader(pasIngressBundle("00001", "")))
	env.originator.handlePASIngress(w, r)

	assertFHIRIngressError(t, w, http.StatusGatewayTimeout)
	const want = `"diagnostics":"no answer on the hub leg within 50ms (hub leg timeout)"`
	if !strings.Contains(w.Body.String(), want) {
		t.Fatalf("body=%s want to contain %s", w.Body.String(), want)
	}
}

// TestRefusalOutcome_IssueCodesAreAClosedSetOfIssueType is the tripwire on
// the codes this gateway's own refusal OperationOutcome states (refusalOutcome,
// both ends): each is a code of FHIR R4's IssueType value set
// (http://hl7.org/fhir/ValueSet/issue-type, a required binding on
// OperationOutcome.issue.code), the refusal's from its status and every echoed
// validator issue's "invalid". $validate certifies the structure in the
// validate gate; this pins the codes, which an invented one could pass.
func TestRefusalOutcome_IssueCodesAreAClosedSetOfIssueType(t *testing.T) {
	want := map[int]string{
		http.StatusBadRequest: "invalid", http.StatusUnauthorized: "login", http.StatusForbidden: "forbidden",
		http.StatusUnprocessableEntity: "not-supported", http.StatusServiceUnavailable: "transient", http.StatusGatewayTimeout: "timeout",
	}
	issueType := map[string]bool{"invalid": true, "login": true, "forbidden": true, "not-supported": true, "transient": true, "timeout": true, "processing": true}
	for status := 400; status <= 599; status++ {
		o := refusalOutcome(status, "m", []string{"echoed"})
		issues := o["issue"].([]map[string]string)
		code, ok := want[status]
		if !ok {
			code = "processing"
		}
		if o["resourceType"] != "OperationOutcome" || len(issues) != 2 || issues[0]["code"] != code || issues[0]["severity"] != "error" || issues[0]["diagnostics"] != "m" ||
			issues[1]["code"] != "invalid" || issues[1]["severity"] != "error" || issues[1]["diagnostics"] != "echoed" {
			t.Fatalf("%d: %+v, want code %q then the echoed issue as invalid", status, o, code)
		}
		if !issueType[issues[0]["code"]] {
			t.Fatalf("%d: code %q is outside the pinned IssueType codes", status, issues[0]["code"])
		}
	}
}
