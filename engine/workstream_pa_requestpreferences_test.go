//go:build !shn_coreonly

package engine

import (
	"bytes"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// declaresV1Hdr adds shnsdk.RequestFrameV1Hdr to the payer's registry entry
// in env's provider gateway: the payer's gateway reads a request's preferences
// and is read for its answer's edits.
func declaresV1Hdr(t *testing.T, env *inProcessExchange) {
	t.Helper()
	e, ok := env.originator.cfg.Reg.Lookup(env.payerID)
	if !ok {
		t.Fatal("fixture: the payer is not in the registry")
	}
	e.RequestFrames = append(slices.Clone(e.RequestFrames), shnsdk.RequestFrameV1Hdr)
	env.originator.cfg.Reg.Set(env.payerID, e)
}

// What a participant's system states about the answer it wants is read as it
// sent it: Prefer is the field whole, lines joined as HTTP joins them. A value
// a frame cannot carry, an empty one, and a _format given more than once are
// recorded as not carried. A subscribe leg's Prefer, and the _format of a leg
// carrying its query, are not read here at all. Accept, _format and a Prefer
// stating return ask for another form of the answer, which gateway code reads:
// on every leg each is recorded and left out.
func TestParticipantRequestPreferences(t *testing.T) {
	t.Parallel()
	req := func(target string, h http.Header) *http.Request {
		r := httptest.NewRequest(http.MethodPost, target, nil)
		for k, vs := range h {
			r.Header[k] = vs
		}
		return r
	}
	form := func(names ...string) []string {
		var out []string
		for _, n := range names {
			out = append(out, n+":"+RequestHeaderAnswerFormNotCarried)
		}
		return out
	}
	for name, c := range map[string]struct {
		leg, target string
		h           http.Header
		want        requestPreferences
		notCarried  []string
	}{
		"Prefer, as sent": {"coverage-eligibility", "/CoverageEligibilityRequest",
			http.Header{"Prefer": {"handling=lenient", "wait=10"}},
			requestPreferences{prefer: "handling=lenient, wait=10", hasPrefer: true}, nil},
		"an answer form, left out": {"coverage-eligibility", "/CoverageEligibilityRequest?_format=application%2Ffhir%2Bjson",
			http.Header{"Prefer": {"return=representation", "handling=lenient"}, "Accept": {"application/fhir+json; fhirVersion=4.0"}},
			requestPreferences{}, form("Prefer", "Accept", "format")},
		"none": {"pas-claim", "/Claim/$submit", nil, requestPreferences{}, nil},
		"a _format given twice": {"coverage-eligibility", "/CoverageEligibilityRequest?_format=json&_format=xml", http.Header{"Accept": {"application/json"}},
			requestPreferences{}, append([]string{"format:" + RequestHeaderGivenMoreThanOnce}, form("Accept")...)},
		"an empty Prefer":                  {"pas-claim", "/Claim/$submit", http.Header{"Prefer": {""}}, requestPreferences{}, []string{"Prefer:" + RequestHeaderValueNotCarriable}},
		"an Accept the frame cannot carry": {"pas-claim", "/Claim/$submit", http.Header{"Accept": {"a\x01b"}}, requestPreferences{}, []string{"Accept:" + RequestHeaderValueNotCarriable}},
		"an empty _format":                 {"pas-claim", "/Claim/$submit?_format=", nil, requestPreferences{}, []string{"format:" + RequestHeaderValueNotCarriable}},
		"a subscribe leg's Prefer is its own": {legCDexTaskSubscribe, "/x", http.Header{"Prefer": {"return=minimal"}, "Accept": {"application/fhir+xml"}},
			requestPreferences{}, form("Accept")},
		"a read": {legCDexTaskStatus, "/Task/t-1", http.Header{"Prefer": {"handling=lenient"}, "Accept": {"application/fhir+xml"}},
			requestPreferences{prefer: "handling=lenient", hasPrefer: true}, form("Accept")},
		"PAS": {"pas-claim", "/Claim/$submit?_format=xml", http.Header{"Prefer": {"handling=lenient"}, "Accept": {"application/fhir+xml"}},
			requestPreferences{prefer: "handling=lenient", hasPrefer: true}, form("Accept", "format")},
		"a return preference": {"pas-claim-update", "/Claim/$submit", http.Header{"Prefer": {"handling=lenient", "return=minimal"}},
			requestPreferences{}, form("Prefer")},
		"a return preference on CRD": {"crd-order-select", "/cds-services/x", http.Header{"Prefer": {"return=minimal"}},
			requestPreferences{}, form("Prefer")},
		"DTR": {"dtr-questionnaire-fetch", "/Questionnaire/$questionnaire-package?_format=xml", http.Header{"Accept": {"application/fhir+xml"}},
			requestPreferences{}, form("Accept", "format")},
		"an asynchronous answer is not carried": {"crd-order-select", "/cds-services/x", http.Header{"Prefer": {"handling=lenient", "Respond-Async; x=1"}},
			requestPreferences{}, []string{"Prefer:" + RequestHeaderAsyncAnswer}},
		"a read's _format is in its path": {legCDexTaskStatus, "/Task/t-1?_format=json", nil, requestPreferences{}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got, notCarried := participantRequestPreferences(req(c.target, c.h), c.leg)
			if got != c.want || !slices.Equal(notCarried, c.notCarried) {
				t.Fatalf("got %+v %v, want %+v %v", got, notCarried, c.want, c.notCarried)
			}
		})
	}
}

// The provider's gateway frames its system's Prefer on each PAS request, as
// sent, to a payer that declares v1hdr. Its Accept and _format are recorded
// and never framed: the network's own edits read a PAS answer as JSON. To a
// payer that does not declare v1hdr, it frames no Prefer either, the request
// goes through, and each is recorded as not carried, never refused; a payer
// that reads no request frame at all receives the request bare, as before.
func TestRequestPreferencesAreFramedOnlyToARecipientThatReadsThem(t *testing.T) {
	t.Parallel()
	const (
		prefer = "handling=lenient, wait=10"
		accept = "application/fhir+json; fhirVersion=4.0"
		format = "json"
	)
	answerRead := []string{"Accept:" + RequestHeaderAnswerFormNotCarried, "format:" + RequestHeaderAnswerFormNotCarried}
	notRead := append(slices.Clone(answerRead), "Prefer:"+RequestHeaderRecipientDoesNotRead)
	for _, row := range []struct {
		name, line string
		v1hdr      bool
		framed     bool
	}{
		{"declares v1hdr", "2.2", true, true},
		{"declares no v1hdr", "2.2", false, false},
		{"reads no request frame", "2.0", true, false},
	} {
		for _, leg := range carriedAnswerLegsAt(row.line) {
			t.Run(row.name+"/"+leg.leg, func(t *testing.T) {
				env := newInProcessExchange(t)
				atPASLineFor(t, row.line)(env.originator)
				if row.v1hdr {
					declaresV1Hdr(t, env)
				}
				var got exchangeRecords
				env.originator.cfg.ExchangeObserved = got.observe
				env.payerReturns(LegResult{Response: testResponse(leg.answer(t))})
				body := leg.body(t)
				req := httptest.NewRequest(http.MethodPost, leg.path+"?_format="+format, strings.NewReader(body))
				req.Header.Set("Content-Type", "application/fhir+json")
				req.Header.Set("Prefer", prefer)
				req.Header.Set("Accept", accept)
				rec := httptest.NewRecorder()
				env.originator.ingressRoute(leg.route)(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("answer %d %s", rec.Code, rec.Body)
				}
				sent := env.lastRequestPayload()
				var headers map[string]string
				if shnsdk.IsFramed(sent) {
					hdr, b, err := shnsdk.DecodeHTTPFrame(sent)
					if err != nil {
						t.Fatal(err)
					}
					headers, sent = hdr.Headers, b
				}
				if string(sent) != body {
					t.Fatalf("the request crossed the network as %s, want it as sent", sent)
				}
				x := got.only(t)
				if row.framed {
					_, hasAccept := headers[shnsdk.FrameHeaderAccept]
					_, hasFormat := headers[shnsdk.FrameHeaderFormat]
					if headers[shnsdk.FrameHeaderPrefer] != prefer || hasAccept || hasFormat {
						t.Fatalf("framed %v, want the Prefer as sent and no Accept or format", headers)
					}
					if !slices.Equal(x.RequestHeadersNotCarried, answerRead) {
						t.Fatalf("recorded %v not carried, want %v", x.RequestHeadersNotCarried, answerRead)
					}
					return
				}
				for _, name := range requestPreferenceNames {
					if _, ok := headers[name]; ok {
						t.Fatalf("framed %s to a recipient that does not read it: %v", name, headers)
					}
				}
				if !slices.Equal(x.RequestHeadersNotCarried, notRead) {
					t.Fatalf("recorded %v not carried, want %v", x.RequestHeadersNotCarried, notRead)
				}
			})
		}
	}
}

// A CDS Hooks request's preferences are framed to a payer that declares
// v1hdr as a PAS request's are: Prefer on a leg other than a subscribe leg is
// the requester's preference, carried whole.
func TestRequestPreferencesAreFramedOnACDSHooksRequest(t *testing.T) {
	t.Parallel()
	env := newInProcessExchange(t)
	env.originator.cfg.ConformanceEnforcement = EnforcementNone
	e, _ := env.originator.cfg.Reg.Lookup(env.payerID)
	e.RequestFrames = []string{shnsdk.RequestFrameV1, shnsdk.RequestFrameV1Hdr}
	env.originator.cfg.Reg.Set(env.payerID, e)
	req := crdIngressPost(conformantCRDRequest("MBR-COVERED"))
	req.Header.Set("Prefer", "handling=lenient, wait=10")
	rec := httptest.NewRecorder()
	env.originator.ingressRoute(RouteCRD)(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
	hdr, _, err := shnsdk.DecodeHTTPFrame(env.lastRequestPayload())
	if err != nil {
		t.Fatal(err)
	}
	if got := hdr.Headers[shnsdk.FrameHeaderPrefer]; got != "handling=lenient, wait=10" {
		t.Fatalf("framed Prefer %q, want the field as sent", got)
	}
}

// A module ingress client's PAS request is the gateway's own message: none of
// the client's preferences is framed, even to a payer that reads them, and
// none is recorded as not carried. The participant's own system's request,
// through the same authenticated ingress, is framed with its Prefer (its
// Accept recorded: the network reads a PAS answer).
func TestRequestPreferencesAreNotFramedForAModuleClient(t *testing.T) {
	t.Parallel()
	for _, c := range moduleLegCases() {
		if c.route != RoutePAS && c.route != RoutePASInquire {
			continue
		}
		for _, client := range []struct {
			id, builder string
			framed      bool
		}{
			{moduleClientID, c.builder, false},
			{nativeClientID, "", true},
		} {
			t.Run(c.name+"/"+client.id, func(t *testing.T) {
				ex := c.exchange(t)
				atPASLineFor(t, "2.2")(ex.originator)
				declaresV1Hdr(t, ex)
				env := moduleClientEnvOn(t, ex, EnforcementNone)
				var got exchangeRecords
				ex.originator.cfg.ExchangeObserved = got.observe
				env.payerReturns(LegResult{Response: testResponse(c.answer(t))})
				req := c.request(t)
				req.Header.Set("Content-Type", "application/fhir+json")
				req.Header.Set("Accept", "application/fhir+json")
				req.Header.Set("Prefer", "handling=lenient")
				rec := env.call(c.route, env.as(t, req, client.id, client.builder, false))
				if env.routeHitCount() != 1 {
					t.Fatalf("answer %d %s: network hits %d, want the request sent once", rec.Code, rec.Body, env.routeHitCount())
				}
				hdr, _, err := shnsdk.DecodeHTTPFrame(env.lastRequestPayload())
				if err != nil {
					t.Fatal(err)
				}
				_, hasAccept := hdr.Headers[shnsdk.FrameHeaderAccept]
				_, hasPrefer := hdr.Headers[shnsdk.FrameHeaderPrefer]
				if hasAccept || hasPrefer != client.framed {
					t.Fatalf("framed %v, want the Prefer framed: %v, and no Accept", hdr.Headers, client.framed)
				}
				var want []string
				if client.framed {
					want = []string{"Accept:" + RequestHeaderAnswerFormNotCarried}
				}
				if x := lastRecord(&got); !slices.Equal(x.RequestHeadersNotCarried, want) {
					t.Fatalf("recorded %v not carried, want %v", x.RequestHeadersNotCarried, want)
				}
			})
		}
	}
}

// Preferences the request frame has no room for are left out, and the
// request goes through without them, recorded; a preference never costs a
// request.
func TestRequestPreferencesOverTheFrameLimitAreLeftOut(t *testing.T) {
	t.Parallel()
	leg := carriedAnswerLegsAt("2.2")[0]
	env := newInProcessExchange(t)
	atPASLineFor(t, "2.2")(env.originator)
	declaresV1Hdr(t, env)
	var got exchangeRecords
	env.originator.cfg.ExchangeObserved = got.observe
	env.payerReturns(LegResult{Response: testResponse(leg.answer(t))})
	req := httptest.NewRequest(http.MethodPost, leg.path, strings.NewReader(leg.body(t)))
	req.Header.Set("Content-Type", "application/fhir+json")
	req.Header.Set("Prefer", "x="+strings.Repeat("a", 70<<10))
	req.Header.Set("Accept", "application/fhir+json")
	rec := httptest.NewRecorder()
	env.originator.ingressRoute(leg.route)(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
	hdr, _, err := shnsdk.DecodeHTTPFrame(env.lastRequestPayload())
	if err != nil {
		t.Fatal(err)
	}
	_, hasPrefer := hdr.Headers[shnsdk.FrameHeaderPrefer]
	_, hasAccept := hdr.Headers[shnsdk.FrameHeaderAccept]
	if hasPrefer || hasAccept {
		t.Fatalf("framed %v: a preference left out for the frame's limit was framed", hdr.Headers)
	}
	if hdr.Headers["Content-Type"] == "" || hdr.Headers[shnsdk.FrameHeaderContractVersion] == "" {
		t.Fatalf("framed %v, want the request's own Content-Type and line still framed", hdr.Headers)
	}
	want := []string{"Accept:" + RequestHeaderAnswerFormNotCarried, "Prefer:" + RequestHeaderOverFrameLimit}
	if x := got.only(t); !slices.Equal(x.RequestHeadersNotCarried, want) {
		t.Fatalf("recorded %v not carried, want %v", x.RequestHeadersNotCarried, want)
	}
}

// On a leg whose answer the network reads (a PAS or DTR leg: the network's
// own edits re-key the answer's addresses), the payer's gateway sends its
// system the requester's framed Prefer on the leg's forward, at every level,
// and asks it for the FHIR JSON the network reads: the framed Accept and
// format are recorded and not sent, never refused. A framed Prefer that
// states the return preference asks for another form of the answer as Accept
// does: it is recorded and not sent either. A request framing none is sent as
// it always was.
func TestPayerInboundSendsPreferButAsksForJSONWhereTheNetworkReadsTheAnswer(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		for _, leg := range []struct {
			leg, path string
			headers   map[string]string
			body      func(*testing.T) []byte
		}{
			{"pas-claim", pasSubmitPath, map[string]string{"Content-Type": mediaFHIRJSON}, func(t *testing.T) []byte { return originatorBuiltConformantBundle(t, "MBR-COVERED") }},
			{"pas-claim-inquire", pasInquirePath, map[string]string{"Content-Type": mediaFHIRJSON}, func(*testing.T) []byte { return inquiryBundle("MBR-COVERED", "", "TRN-1", "72148") }},
			{"dtr-questionnaire-fetch", "", map[string]string{shnsdk.FrameHeaderOperation: shnsdk.FrameOperationQuestionnairePackage, "Content-Type": mediaFHIRJSON}, func(*testing.T) []byte {
				return dtrPackage(resourceParam("coverage", dtrCoverage("cov-1", dtrFrameMember)), resourceParam("order", dtrOrder(dtrFrameMember)))
			}},
		} {
			t.Run(level.String()+"/"+leg.leg, func(t *testing.T) {
				p := newLevelPayer(t, level)
				var got exchangeRecords
				p.g.cfg.ExchangeObserved = got.observe
				for _, pc := range []struct {
					prefer  string
					carried bool
				}{{"handling=lenient, wait=10", true}, {`Return="representation", handling=lenient`, false}} {
					h := map[string]string{shnsdk.FrameHeaderPrefer: pc.prefer, shnsdk.FrameHeaderAccept: "application/fhir+xml", shnsdk.FrameHeaderFormat: "xml"}
					for k, v := range leg.headers {
						h[k] = v
					}
					if got := p.sendFramed(t, leg.leg, h, leg.body(t), p.pci); got.status != http.StatusOK {
						t.Fatalf("answer %d %s", got.status, got.body)
					}
					if leg.path != "" && p.partner.lastPath != leg.path {
						t.Fatalf("the payer's system was called at %q, want %q", p.partner.lastPath, leg.path)
					}
					wantPrefer := []string{pc.prefer}
					want := []string{"Accept:" + RequestHeaderAnswerFormNotCarried, "format:" + RequestHeaderAnswerFormNotCarried}
					if !pc.carried {
						wantPrefer = nil
						want = append([]string{"Prefer:" + RequestHeaderAnswerFormNotCarried}, want...)
					}
					if pr, acc := p.partner.lastHeader.Values("Prefer"), p.partner.lastHeader.Values("Accept"); !slices.Equal(pr, wantPrefer) || !slices.Equal(acc, []string{mediaFHIRJSON}) {
						t.Fatalf("payer received Prefer %q Accept %q, want Prefer %q and the JSON the network reads", pr, acc, wantPrefer)
					}
					if q := p.partner.lastRawQuery; q != "" {
						t.Fatalf("payer received query %q, want no _format", q)
					}
					if x := lastRecord(&got); !slices.Equal(x.RequestHeadersNotCarried, want) {
						t.Fatalf("%s: recorded %v not carried, want %v", pc.prefer, x.RequestHeadersNotCarried, want)
					}
				}
				// The control: framing none, the forward is as before.
				if got := p.sendFramed(t, leg.leg, leg.headers, leg.body(t), p.pci); got.status != http.StatusOK {
					t.Fatalf("control: answer %d %s", got.status, got.body)
				}
				if p.partner.lastHeader.Values("Prefer") != nil || p.partner.lastHeader.Get("Accept") != mediaFHIRJSON || p.partner.lastRawQuery != "" {
					t.Fatalf("control: payer received Prefer %q Accept %q query %q", p.partner.lastHeader.Values("Prefer"), p.partner.lastHeader.Get("Accept"), p.partner.lastRawQuery)
				}
			})
		}
	}
}

// A framed format that is not one raw query value would name another
// parameter of the payer's system's query, or none: it is malformed framing
// between the gateways, refused 400 on integrity at every level, and nothing
// reaches the payer's system.
func TestPayerInboundRefusesAFormatThatIsNotOneQueryValue(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		for _, v := range []string{"json&_count=1", "json#x", "%zz", "a b"} {
			t.Run(level.String()+"/"+v, func(t *testing.T) {
				p := newLevelPayer(t, level)
				var got exchangeRecords
				p.g.cfg.ExchangeObserved = got.observe
				a := p.sendFramed(t, "pas-claim", map[string]string{"Content-Type": mediaFHIRJSON, shnsdk.FrameHeaderFormat: v}, originatorBuiltConformantBundle(t, "MBR-COVERED"), p.pci)
				if a.status != http.StatusBadRequest || !strings.Contains(string(a.body), refusalFormatNotQueryValue) {
					t.Fatalf("answer %d %s, want 400 %q", a.status, a.body, refusalFormatNotQueryValue)
				}
				if p.partner.lastPath != "" {
					t.Fatalf("the payer's system was called at %q", p.partner.lastPath)
				}
				wantRefusal(t, got.only(t), http.StatusBadRequest, RefusedByPayerGateway, RefusalIntegrity)
			})
		}
	}
}

// On a payer's read of its CDex Task, the read's path carries the payer's
// system's query as sent, _format in it: a format framed beside it is
// refused 400 on integrity at every level and nothing reaches the provider's
// system; the path's own _format reaches it once, as sent; a Prefer is the
// requester's preference, carried, where it was once refused; and an Accept,
// or a Prefer stating return, is not carried, since the read's delivery check
// reads the answer as FHIR JSON: the provider's system is asked for that, and
// each is recorded.
func TestCDexRead_TheQueryIsCarriedOnceAndPreferIsCarried(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			sys := newReadTaskSystem(t, taskAnswer(readTask(t, nil)), taskAnswer(readTask(t, nil)), taskAnswer(readTask(t, nil)))
			p := newReadProvider(t, level, sys, nil)
			p.readFrame = map[string]string{shnsdk.FrameHeaderFormat: "json"}
			if a := p.readOf(t, "Task/t-1?_format=json"); a.status != http.StatusBadRequest || !strings.Contains(string(a.body), refusalFormatOnQueryLeg) {
				t.Fatalf("answer %d %s, want 400 %q", a.status, a.body, refusalFormatOnQueryLeg)
			}
			if n := len(sys.got); n != 0 {
				t.Fatalf("%d calls reached the provider's system, want none", n)
			}
			wantRefusal(t, p.got.only(t), http.StatusBadRequest, RefusedByProviderGateway, RefusalIntegrity)

			p.readFrame = map[string]string{shnsdk.FrameHeaderPrefer: "handling=lenient", shnsdk.FrameHeaderAccept: "application/fhir+xml"}
			p.got.mu.Lock()
			p.got.recs = nil
			p.got.mu.Unlock()
			if a := p.readOf(t, "Task/t-1?_format=json"); a.status != http.StatusOK {
				t.Fatalf("answer %d %s", a.status, a.body)
			}
			if len(sys.got) != 1 {
				t.Fatalf("%d calls reached the provider's system, want one", len(sys.got))
			}
			c := sys.got[0]
			if strings.Count(c.requestURI, "_format=") != 1 || !strings.HasSuffix(c.requestURI, "/Task/t-1?_format=json") {
				t.Fatalf("the provider's system was read at %q, want the path's own _format once", c.requestURI)
			}
			if c.header.Get("Prefer") != "handling=lenient" || c.header.Get("Accept") != mediaFHIRJSON {
				t.Fatalf("read with Prefer %q Accept %q, want the Prefer as framed and the JSON the read's check reads", c.header.Get("Prefer"), c.header.Get("Accept"))
			}
			if x := p.got.only(t); !slices.Equal(x.RequestHeadersNotCarried, []string{"Accept:" + RequestHeaderAnswerFormNotCarried}) {
				t.Fatalf("recorded %v not carried, want the Accept", x.RequestHeadersNotCarried)
			}

			p.readFrame = map[string]string{shnsdk.FrameHeaderPrefer: "return=minimal"}
			p.got.mu.Lock()
			p.got.recs = nil
			p.got.mu.Unlock()
			if a := p.readOf(t, "Task/t-1"); a.status != http.StatusOK {
				t.Fatalf("return: answer %d %s", a.status, a.body)
			}
			if len(sys.got) != 2 || sys.got[1].header.Values("Prefer") != nil {
				t.Fatalf("return: %d calls, the last with Prefer %q, want none sent", len(sys.got), sys.got[len(sys.got)-1].header.Values("Prefer"))
			}
			if x := p.got.only(t); !slices.Equal(x.RequestHeadersNotCarried, []string{"Prefer:" + RequestHeaderAnswerFormNotCarried}) {
				t.Fatalf("return: recorded %v not carried, want the Prefer", x.RequestHeadersNotCarried)
			}
		})
	}
}

// A topic Subscription's interaction carries its query in its frame: a
// format framed beside it is refused 400 on integrity at every level, on both
// topics, with nothing sent to the notifier's system. The leg's ownership
// check reads the answer as FHIR JSON, so a framed Accept is not carried on
// any call the interaction makes, and is recorded; the interaction goes
// through as before.
func TestSubscribe_FormatIsRefusedAndAcceptIsNotCarried(t *testing.T) {
	for _, tp := range subscribeTopics {
		for _, level := range allLevels {
			t.Run(tp.name+"/"+level.String(), func(t *testing.T) {
				sys := newSubStore(t)
				p, stored := tp.notifier(t, level, sys)
				own := stored(tp.subscriber)
				before := len(sys.calls())
				a := p.subscribe(t, subFrame{request: "GET Subscription/sub-1", format: "json", leg: tp.leg})
				if a.status != http.StatusBadRequest || !strings.Contains(string(a.body), refusalFormatOnQueryLeg) {
					t.Fatalf("answer %d %s, want 400 %q", a.status, a.body, refusalFormatOnQueryLeg)
				}
				if n := len(sys.calls()) - before; n != 0 {
					t.Fatalf("%d calls reached the notifier's system, want none", n)
				}
				const accept = "application/fhir+xml"
				for _, it := range subscribeInteractions(t, tp) {
					sys.store["sub-1"] = own
					sys.answer = func(r *http.Request) (readAnswer, bool) {
						if r.Method == http.MethodGet && r.URL.Path == "/fhir/Subscription/sub-1" && it.in != shnsdk.SubscriptionRead {
							return readAnswer{}, false
						}
						return readAnswer{status: http.StatusOK, header: fhirJSONHeader, body: own}, true
					}
					before := len(sys.calls())
					f := it.frame
					f.leg, f.accept = tp.leg, accept
					p.subscribe(t, f)
					calls := sys.calls()[before:]
					if len(calls) == 0 {
						t.Fatalf("%s: nothing reached the notifier's system", it.in)
					}
					for _, c := range calls {
						if got := c.header.Values("Accept"); !slices.Equal(got, []string{mediaFHIRJSON}) {
							t.Errorf("%s: %s %s asked the notifier's system for %q, want the JSON the ownership check reads", it.in, c.method, c.requestURI, got)
						}
					}
					if x := lastRecord(p.got); !slices.Equal(x.RequestHeadersNotCarried, []string{"Accept:" + RequestHeaderAnswerFormNotCarried}) {
						t.Errorf("%s: recorded %v not carried, want the Accept", it.in, x.RequestHeadersNotCarried)
					}
				}
			})
		}
	}
}

// The payer's gateway states its own edits on an answer (E-24, removing its
// system's Location) in the frame's edit signal, by id, exactly the edits its
// record names, to a requester that declares v1hdr; a provider's gateway
// declares it whatever else it configures, a Task URL or none, so the answers
// to its requests disclose their edits. A requester that does not declare it
// gets no edit signal, and an answer with no edit states none.
func TestRequestFramesV1HdrProviderWithNoTaskReceivesEdited(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name     string
		frames   []string
		location bool
		want     string
	}{
		// declaredRequestFrames' set for a provider with no Task URL.
		{"a provider with no Task URL", append(shnsdk.SupportedRequestFrames(), shnsdk.RequestFrameV1Hdr), true, "E-24"},
		{"a provider taking the Task", append(shnsdk.SupportedRequestFrames(), shnsdk.RequestFrameCDexLoc, shnsdk.RequestFrameV1Hdr), true, "E-24"},
		{"a requester declaring no v1hdr", shnsdk.SupportedRequestFrames(), true, ""},
		{"an answer with no edit", append(shnsdk.SupportedRequestFrames(), shnsdk.RequestFrameV1Hdr), false, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			p := newLevelPayer(t, EnforcementNone)
			e, _ := p.g.cfg.Reg.Lookup(p.requester.ID)
			e.RequestFrames = row.frames
			p.g.cfg.Reg.Set(p.requester.ID, e)
			if row.location {
				p.partner.answerHeader = http.Header{"Location": {p.partner.srv.URL + "/Claim/c-1"}}
			}
			var got exchangeRecords
			p.g.cfg.ExchangeObserved = got.observe
			a := p.sendFramed(t, "pas-claim", map[string]string{"Content-Type": mediaFHIRJSON}, originatorBuiltConformantBundle(t, "MBR-COVERED"), p.pci)
			if a.status != http.StatusOK {
				t.Fatalf("answer %d %s", a.status, a.body)
			}
			v, ok := a.frame[shnsdk.FrameHeaderEdited]
			if row.want == "" {
				if ok {
					t.Fatalf("framed edited %q, want none", v)
				}
				return
			}
			x := got.only(t)
			if v != row.want || v != strings.Join(x.AnswerEdits, ",") {
				t.Fatalf("framed edited %q, want %q, the edits its record names (%v)", v, row.want, x.AnswerEdits)
			}
		})
	}
}

// The provider's gateway discloses the edits the payer's gateway states it
// made, by the registered name its own registry holds, or by id as stated
// when it holds none, and records both; its own system receives the answer
// as relayed.
func TestStatedAnswerEditsAreDisclosed(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name, edited         string
		disclosed            []string
		stated, unregistered []string
	}{
		{"a registered edit", "E-24", []string{"answer-location-remove"}, []string{"E-24"}, nil},
		{"an edit this registry does not hold", "E-99,E-24", []string{"E-99", "answer-location-remove"}, []string{"E-99", "E-24"}, []string{"E-99"}},
		{"a lettered id", "E-zz", []string{"E-zz"}, []string{"E-zz"}, []string{"E-zz"}},
	} {
		for _, level := range allLevels {
			t.Run(row.name+"/"+level.String(), func(t *testing.T) {
				env := newInProcessExchange(t)
				env.originator.cfg.ConformanceEnforcement = level
				var got exchangeRecords
				env.originator.cfg.ExchangeObserved = got.observe
				env.payerReturns(LegResult{Response: testResponse([]byte(`{"cards":[]}`)), AnswerStatus: http.StatusOK, AnswerHeaders: map[string]string{shnsdk.FrameHeaderEdited: row.edited}})
				rec := httptest.NewRecorder()
				env.originator.ingressRoute(RouteCRD)(rec, crdIngressPost(conformantCRDRequest("MBR-COVERED")))
				env.originator.drainObserveChecks()
				if rec.Code != http.StatusOK {
					t.Fatalf("answer %d %s", rec.Code, rec.Body)
				}
				if got := rec.Header().Values(EditedHeader); !slices.Equal(got, row.disclosed) {
					t.Fatalf("%s = %q, want %q", EditedHeader, got, row.disclosed)
				}
				x := got.only(t)
				if !slices.Equal(x.AnswerEditsStated, row.stated) || !slices.Equal(x.AnswerEditsUnregistered, row.unregistered) {
					t.Fatalf("recorded stated %v unregistered %v, want %v %v", x.AnswerEditsStated, x.AnswerEditsUnregistered, row.stated, row.unregistered)
				}
			})
		}
	}
}

// An edit signal that is not a comma-separated list of tokens (whitespace, an
// empty element, a character outside a token), or is longer than its bound,
// is malformed framing between the two gateways: the answer is not read, at
// every level, the provider's system is answered the gateway's 502, and the
// refusal is integrity.
func TestAMalformedEditSignalIsRefused(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("E-24,", maxStatedEditedBytes/5+1) + "E-ab"
	for v, want := range map[string]string{
		"E-24, E-10": errAnswerEditedMalformed, "E-24,": errAnswerEditedMalformed, ",": errAnswerEditedMalformed,
		`E-"24"`: errAnswerEditedMalformed, "E-24;x": errAnswerEditedMalformed, long: errAnswerEditedTooLong,
	} {
		for _, level := range allLevels {
			t.Run(fmt.Sprintf("%.24s/%s", v, level), func(t *testing.T) {
				env := newInProcessExchange(t)
				env.originator.cfg.ConformanceEnforcement = level
				var got exchangeRecords
				env.originator.cfg.ExchangeObserved = got.observe
				env.payerReturns(LegResult{Response: testResponse([]byte(`{"cards":[]}`)), AnswerStatus: http.StatusOK, AnswerHeaders: map[string]string{shnsdk.FrameHeaderEdited: v}})
				rec := httptest.NewRecorder()
				env.originator.ingressRoute(RouteCRD)(rec, crdIngressPost(conformantCRDRequest("MBR-COVERED")))
				if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), want) {
					t.Fatalf("EHR got %d %s, want 502 %q", rec.Code, rec.Body.String(), want)
				}
				if rec.Header().Values(EditedHeader) != nil {
					t.Fatalf("the refusal disclosed %q", rec.Header().Values(EditedHeader))
				}
				wantRefusal(t, got.only(t), http.StatusBadGateway, RefusedByProviderGateway, RefusalIntegrity)
			})
		}
	}
}

// The refusal of an edit signal over its bound names the bound.
func TestTheEditSignalBoundIsTheOneItsRefusalNames(t *testing.T) {
	if !strings.Contains(errAnswerEditedTooLong, " "+strconv.Itoa(maxStatedEditedBytes)+" bytes") {
		t.Fatalf("%q names another bound than %d bytes", errAnswerEditedTooLong, maxStatedEditedBytes)
	}
}

// A list of tokens this gateway cannot parse as edit ids (more than
// MaxFrameEdits, an id form it does not know, one given twice) is an
// answering gateway's statement of edits it made, perhaps of a later
// release: never a refusal. At every level the answer is relayed, each token
// is disclosed in X-SHN-Edited as stated, after this gateway's own, and the
// record counts them. They go in one field value, comma-separated as stated,
// so a long list is one header line.
func TestAnEditSignalNotParsedIsDisclosedAsStated(t *testing.T) {
	t.Parallel()
	var ids []string
	for i := range shnsdk.MaxFrameEdits + 1 {
		ids = append(ids, "E-"+string(rune('a'+i)))
	}
	for v, tokens := range map[string][]string{
		strings.Join(ids, ","): ids,
		"E-024":                {"E-024"},
		"E-24,E-24":            {"E-24", "E-24"},
		"x":                    {"x"},
		"E-ABC,E-24":           {"E-ABC", "E-24"},
	} {
		for _, level := range allLevels {
			t.Run(fmt.Sprintf("%.24s/%s", v, level), func(t *testing.T) {
				env := newInProcessExchange(t)
				env.originator.cfg.ConformanceEnforcement = level
				var got exchangeRecords
				env.originator.cfg.ExchangeObserved = got.observe
				env.payerReturns(LegResult{Response: testResponse([]byte(`{"cards":[]}`)), AnswerStatus: http.StatusOK, AnswerHeaders: map[string]string{shnsdk.FrameHeaderEdited: v}})
				rec := httptest.NewRecorder()
				env.originator.ingressRoute(RouteCRD)(rec, crdIngressPost(conformantCRDRequest("MBR-COVERED")))
				env.originator.drainObserveChecks()
				if rec.Code != http.StatusOK {
					t.Fatalf("EHR got %d %s, want the answer relayed", rec.Code, rec.Body.String())
				}
				if got := rec.Header().Values(EditedHeader); !slices.Equal(got, []string{v}) {
					t.Fatalf("%s = %q, want the tokens as stated, one value %q", EditedHeader, got, v)
				}
				if x := got.only(t); x.AnswerEditsNotParsed != len(tokens) || x.AnswerEditsStated != nil {
					t.Fatalf("recorded not parsed %d stated %v, want %d and none", x.AnswerEditsNotParsed, x.AnswerEditsStated, len(tokens))
				}
			})
		}
	}
}

// The payer's gateway's edits are disclosed before the provider's gateway's
// own, in the order they were made: E-24 at the payer, then the DTR re-key
// (E-12) at the provider. Tokens the provider's gateway cannot parse as edit
// ids come after its own, as stated.
func TestStatedAnswerEditsComeBeforeThisGatewaysOwn(t *testing.T) {
	for stated, want := range map[string][]string{
		"E-24":       {"answer-location-remove", "dtr-adaptive-address-rekey"},
		"E-ABC,E-24": {"dtr-adaptive-address-rekey", "E-ABC,E-24"},
	} {
		t.Run(stated, func(t *testing.T) { statedEditsBeforeOwn(t, stated, want) })
	}
}

func statedEditsBeforeOwn(t *testing.T, stated string, want []string) {
	answer := packageOf(adaptiveQ("a", `"valueUrl":"`+rekeyBase+`/forms/a"`))
	env := newInProcessExchange(t)
	g := env.originator
	g.cfg.SoR = newPrefetchSoR().sor()
	g.cfg.ConformanceEnforcement = EnforcementNone
	g.cfg.IngressBaseURL = rekeyIngress + "/"
	var mu sync.Mutex
	var records []ExchangeRecord
	g.cfg.ExchangeObserved = func(x ExchangeRecord) { mu.Lock(); records = append(records, x); mu.Unlock() }
	declareFramedDTR(t, env, true)
	e, _ := g.cfg.Reg.Lookup(env.payerID)
	e.RequestFrames = append(slices.Clone(e.RequestFrames), shnsdk.RequestFrameV1OpSub)
	g.cfg.Reg.Set(env.payerID, e)
	env.payerReturns(LegResult{Response: testResponse(answer), AnswerStatus: http.StatusOK,
		AddressHeaders: map[string]string{shnsdk.FrameHeaderOperationBase: rekeyBase, shnsdk.FrameHeaderOperationAddressTags: "/forms/a=" + rekeyTagA},
		AnswerHeaders:  map[string]string{shnsdk.FrameHeaderEdited: stated}})
	req := httptest.NewRequest(http.MethodPost, "/Questionnaire/$questionnaire-package", bytes.NewReader(dtrFixture(t, "dtr-package-params-2.0.json")))
	req.Header.Set("Content-Type", "application/fhir+json")
	rec := httptest.NewRecorder()
	g.ingressRoute(RouteDTR)(rec, req)
	g.drainObserveChecks()
	if rec.Code != http.StatusOK {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Values(EditedHeader); !slices.Equal(got, want) {
		t.Fatalf("%s = %q, want %q: the payer's parsed edits, this gateway's own, then those it cannot parse", EditedHeader, got, want)
	}
}

// lastRecord is the last exchange record c observed.
func lastRecord(c *exchangeRecords) ExchangeRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.recs) == 0 {
		return ExchangeRecord{}
	}
	return c.recs[len(c.recs)-1]
}

// A leg that carries no line and no operation (a coverage eligibility
// request, a CDex attachment submission) is framed for its Prefer alone to a
// recipient that declares v1hdr: the frame states nothing else, no line and
// no media type, so the recipient reads it as the bare request it was. Its
// Accept and _format are recorded and never framed. To a recipient that does
// not declare v1hdr, the request goes bare, as before, and each preference is
// recorded.
func TestRequestPreferencesAreFramedOnALegWithNoLine(t *testing.T) {
	t.Parallel()
	answerForm := []string{"Accept:" + RequestHeaderAnswerFormNotCarried, "format:" + RequestHeaderAnswerFormNotCarried}
	notRead := append(slices.Clone(answerForm), "Prefer:"+RequestHeaderRecipientDoesNotRead)
	for _, leg := range []struct {
		name, route string
		answer      []byte
		request     func(t *testing.T) (*http.Request, []byte)
	}{
		{"coverage-eligibility", RouteEligibility, payersEligibilityAnswer("Patient/MBR-COVERED"), func(t *testing.T) (*http.Request, []byte) {
			body := eligibilityRequest(t, "MBR-COVERED")
			return eligibilityIngressPost(body), body
		}},
		{legCDexSubmit, RouteCDexReturnSubmit, cdexPayersAnswer, func(*testing.T) (*http.Request, []byte) {
			body := cdexSubmissionBody("MBR-COVERED", nil)
			return cdexPost(body, "payer"), body
		}},
	} {
		for _, v1hdr := range []bool{true, false} {
			t.Run(leg.name+"/"+map[bool]string{true: "declares v1hdr", false: "declares none"}[v1hdr], func(t *testing.T) {
				env := newInProcessExchange(t)
				e, _ := env.originator.cfg.Reg.Lookup(env.payerID)
				e.RequestFrames = []string{shnsdk.RequestFrameV1}
				if v1hdr {
					e.RequestFrames = append(e.RequestFrames, shnsdk.RequestFrameV1Hdr)
				}
				env.originator.cfg.Reg.Set(env.payerID, e)
				var got exchangeRecords
				env.originator.cfg.ExchangeObserved = got.observe
				env.payerReturns(LegResult{Response: testResponse(leg.answer)})
				req, body := leg.request(t)
				req.URL.RawQuery = "_format=json"
				req.Header.Set("Prefer", "handling=lenient")
				req.Header.Set("Accept", "application/fhir+json; fhirVersion=4.0")
				rec := httptest.NewRecorder()
				env.originator.ingressRoute(leg.route)(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("answer %d %s", rec.Code, rec.Body)
				}
				sent := env.lastRequestPayload()
				x := got.only(t)
				if !v1hdr {
					if !bytes.Equal(sent, body) {
						t.Fatalf("sent %q, want the request bare, as sent", sent)
					}
					if !slices.Equal(x.RequestHeadersNotCarried, notRead) {
						t.Fatalf("recorded %v not carried, want %v", x.RequestHeadersNotCarried, notRead)
					}
					return
				}
				hdr, b, err := shnsdk.DecodeHTTPFrame(sent)
				if err != nil {
					t.Fatalf("sent %q, want a frame: %v", sent, err)
				}
				want := map[string]string{shnsdk.FrameHeaderPrefer: "handling=lenient"}
				if !bytes.Equal(b, body) || !maps.Equal(hdr.Headers, want) {
					t.Fatalf("framed %v around %q, want the Prefer alone around the request as sent", hdr.Headers, b)
				}
				if !slices.Equal(x.RequestHeadersNotCarried, answerForm) {
					t.Fatalf("recorded %v not carried, want %v", x.RequestHeadersNotCarried, answerForm)
				}
			})
		}
	}
}

// The payer's gateway sends a requester's Prefer framed on a leg with no line
// (a coverage eligibility request to its own endpoint, a CDex attachment
// submission) to its system on the leg's forward, at every level, as it does
// on a leg with one; a framed Accept and format are recorded and never sent,
// the system asked for the answer the leg's readers read.
func TestPayerInboundSendsPreferencesOnALegWithNoLine(t *testing.T) {
	t.Parallel()
	h := map[string]string{shnsdk.FrameHeaderPrefer: "handling=lenient", shnsdk.FrameHeaderAccept: "application/fhir+json; fhirVersion=4.0", shnsdk.FrameHeaderFormat: "json"}
	for _, level := range allLevels {
		t.Run(level.String()+"/coverage-eligibility", func(t *testing.T) {
			p := eligibilityPayer(t, level, true)
			p.partner.respByPath[eligibilityPath] = payersEligibilityAnswer("Patient/" + dtrFrameMember)
			if got := p.sendFramed(t, "coverage-eligibility", h, eligibilityRequest(t, dtrFrameMember), p.pci); got.status != http.StatusOK {
				t.Fatalf("answer %d %s", got.status, got.body)
			}
			wantForwardPreferences(t, p.partner, h)
		})
		t.Run(level.String()+"/"+legCDexSubmit, func(t *testing.T) {
			p := newLevelPayer(t, level)
			p.partner.respByPath[cdexSubmitPath] = cdexPayersAnswer
			if got := p.sendFramed(t, legCDexSubmit, h, cdexSubmissionBody(dtrFrameMember, cdexPayerCMS), p.pci); got.status != http.StatusOK {
				t.Fatalf("answer %d %s", got.status, got.body)
			}
			wantForwardPreferences(t, p.partner, h)
		})
	}
}

// wantForwardPreferences requires the payer's system's last request to carry
// the Prefer h frames, as framed, the leg's own Accept (one value, never the
// framed one), and no _format.
func wantForwardPreferences(t *testing.T, partner *stubPartner, h map[string]string) {
	t.Helper()
	if pr, acc := partner.lastHeader.Values("Prefer"), partner.lastHeader.Values("Accept"); !slices.Equal(pr, []string{h[shnsdk.FrameHeaderPrefer]}) || len(acc) != 1 || acc[0] == h[shnsdk.FrameHeaderAccept] {
		t.Fatalf("payer received Prefer %q Accept %q, want the Prefer as framed and the leg's own Accept", pr, acc)
	}
	if q := partner.lastRawQuery; q != "" {
		t.Fatalf("payer received query %q, want no _format", q)
	}
}

// The payer's gateway sends its CDS service a requester's Prefer on the leg's
// forward, at every level; the framed Accept and format are not sent, since
// gateway code reads a CRD answer as CDS Hooks JSON on both sides.
func TestPayerInboundSendsPreferencesOnCRD(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		for _, leg := range []struct {
			leg     string
			headers map[string]string
			body    func(t *testing.T) []byte
		}{
			{"crd-order-select", map[string]string{"Content-Type": mediaJSON}, func(*testing.T) []byte { return conformantCRD("MBR-COVERED", "72148") }},
		} {
			t.Run(level.String()+"/"+leg.leg, func(t *testing.T) {
				p := newLevelPayer(t, level)
				h := maps.Clone(leg.headers)
				maps.Copy(h, map[string]string{shnsdk.FrameHeaderPrefer: "handling=lenient", shnsdk.FrameHeaderAccept: "application/json; charset=utf-8", shnsdk.FrameHeaderFormat: "json"})
				if got := p.sendFramed(t, leg.leg, h, leg.body(t), p.pci); got.status != http.StatusOK {
					t.Fatalf("answer %d %s", got.status, got.body)
				}
				wantForwardPreferences(t, p.partner, h)
			})
		}
	}
}

// A framed format in the form the IG names a media type by, percent-encoded
// where a query needs it, is one query value: never refused, at every level,
// and, as any format, recorded and not sent.
func TestPayerInboundDoesNotRefuseAPercentEncodedFormat(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			p := eligibilityPayer(t, level, true)
			p.partner.respByPath[eligibilityPath] = payersEligibilityAnswer("Patient/" + dtrFrameMember)
			h := map[string]string{shnsdk.FrameHeaderFormat: "application/fhir%2Bjson"}
			if got := p.sendFramed(t, "coverage-eligibility", h, eligibilityRequest(t, dtrFrameMember), p.pci); got.status != http.StatusOK {
				t.Fatalf("answer %d %s", got.status, got.body)
			}
			if q := p.partner.lastRawQuery; q != "" {
				t.Fatalf("payer received query %q, want no _format", q)
			}
		})
	}
}

// An empty Prefer or Accept in a request frame states no preference (a
// conforming encoder never frames one): the leg's own Accept is kept, and no
// Prefer is sent, at every level.
func TestPayerInboundReadsAnEmptyPreferenceAsNone(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			p := newLevelPayer(t, level)
			body := originatorBuiltConformantBundle(t, "MBR-COVERED")
			got := p.sendFramed(t, "pas-claim", nil, rawFrame(`{"status":200,"headers":{"Content-Type":"application/fhir+json","Prefer":"","Accept":""}}`, body), p.pci)
			if got.status != http.StatusOK {
				t.Fatalf("answer %d %s", got.status, got.body)
			}
			if pr, acc := p.partner.lastHeader.Values("Prefer"), p.partner.lastHeader.Values("Accept"); pr != nil || !slices.Equal(acc, []string{mediaFHIRJSON}) {
				t.Fatalf("payer received Prefer %q Accept %q, want no Prefer and the leg's own Accept", pr, acc)
			}
		})
	}
}

// A Prefer named in the payer's backend headers (PAYER_DAVINCI_BACKEND_HEADERS)
// never reaches its system: the boot drops it with a warning
// (TestBuild_BackendHeadersTheGatewaySetsAreDroppedWithABootWarning), and so
// does WithBackendHeaders, which the boot hands the setting to. So the
// requester's framed Prefer reaches the payer's system as sent, beside the
// routing header the setting keeps, and nothing is recorded as
// recipient-configured, at every level. The one live recipient-configured
// source is a subscriber's channel (TestNotificationDeliveryKeepsTheChannelsPrefer).
func TestPayerInboundSendsTheFramedPreferOverABackendHeadersPrefer(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			p := newLevelPayer(t, level, WithBackendHeaders(http.Header{"Prefer": {"handling=strict"}, "X-Route-Key": {"plan-7"}}))
			var got exchangeRecords
			p.g.cfg.ExchangeObserved = got.observe
			h := map[string]string{"Content-Type": mediaFHIRJSON, shnsdk.FrameHeaderPrefer: "handling=lenient"}
			if a := p.sendFramed(t, "pas-claim", h, originatorBuiltConformantBundle(t, "MBR-COVERED"), p.pci); a.status != http.StatusOK {
				t.Fatalf("answer %d %s", a.status, a.body)
			}
			if pr, rk := p.partner.lastHeader.Values("Prefer"), p.partner.lastHeader.Get("X-Route-Key"); !slices.Equal(pr, []string{"handling=lenient"}) || rk != "plan-7" {
				t.Fatalf("payer received Prefer %q X-Route-Key %q, want the framed Prefer and the routing header", pr, rk)
			}
			if x := got.only(t); len(x.RequestHeadersNotCarried) != 0 {
				t.Fatalf("recorded %v not carried, want none", x.RequestHeadersNotCarried)
			}
		})
	}
}

// A Prefer a subscriber's channel names is the subscriber's own, and wins on
// the notification its gateway delivers: the requester's framed Prefer is
// not sent and is recorded (recipient-configured), never refused, at every
// level. With no Prefer in the channel, the framed one is sent as framed and
// nothing is recorded. This is the one source a framed Prefer can lose to:
// the backend headers never carry one
// (TestPayerInboundSendsTheFramedPreferOverABackendHeadersPrefer).
func TestNotificationDeliveryKeepsTheChannelsPrefer(t *testing.T) {
	t.Parallel()
	event := []byte(signalEvent(signalProviderBase + "/Task/t1"))
	for _, level := range allLevels {
		for name, c := range map[string]struct {
			channel  []string
			prefer   string
			recorded []string
		}{
			"the channel's Prefer":     {[]string{"Authorization: Bearer payer-secret", "Prefer: handling=strict"}, "handling=strict", []string{"Prefer:" + RequestHeaderRecipientConfigured}},
			"no Prefer in the channel": {[]string{"Authorization: Bearer payer-secret"}, "handling=lenient", nil},
		} {
			t.Run(level.String()+"/"+name, func(t *testing.T) {
				p := newSignalPayer(t, level)
				se, sh := p.sealed(t, "provider-x", payerEndpoint, c.channel)
				a := p.signal(t, map[string]string{shnsdk.FrameHeaderSubscriptionEndpoint: se, shnsdk.FrameHeaderSubscriptionChannel: sh,
					shnsdk.FrameHeaderStatedBase: signalProviderBase, "Content-Type": "application/fhir+json", shnsdk.FrameHeaderPrefer: "handling=lenient"}, event)
				if a.status != http.StatusNoContent {
					t.Fatalf("answer %d %s", a.status, a.body)
				}
				p.mu.Lock()
				defer p.mu.Unlock()
				if len(p.received) != 1 {
					t.Fatalf("the endpoint got %d requests, want 1", len(p.received))
				}
				if pr := p.received[0].Header.Values("Prefer"); !slices.Equal(pr, []string{c.prefer}) {
					t.Fatalf("the endpoint received Prefer %q, want %q", pr, c.prefer)
				}
				if x := p.got.only(t); !slices.Equal(x.RequestHeadersNotCarried, c.recorded) {
					t.Fatalf("recorded %v not carried, want %v", x.RequestHeadersNotCarried, c.recorded)
				}
			})
		}
	}
}

// A refused answer's stated edits are not recorded, nor disclosed: an answer
// stamped with another line than the leg was routed at, which the
// participant's RequireSharedLine refuses, states E-24, and neither the
// refusal nor the record names it.
func TestStatedAnswerEditsOfARefusedAnswerAreNotRecorded(t *testing.T) {
	t.Parallel()
	env := newInProcessExchange(t)
	env.originator.cfg.RequireSharedLine = true
	env.originator.cfg.ConformanceEnforcement = EnforcementNone
	var got exchangeRecords
	env.originator.cfg.ExchangeObserved = got.observe
	env.payerReturns(LegResult{Response: testResponse([]byte(`{"cards":[]}`)), AnswerStatus: http.StatusOK,
		AnswerHeaders: map[string]string{shnsdk.FrameHeaderEdited: "E-24", shnsdk.FrameHeaderContractVersion: "pa.crd@9.9"}})
	rec := httptest.NewRecorder()
	env.originator.ingressRoute(RouteCRD)(rec, crdIngressPost(conformantCRDRequest("MBR-COVERED")))
	if rec.Code/100 == 2 {
		t.Fatalf("answer %d %s, want the mis-stamped answer refused", rec.Code, rec.Body)
	}
	if v := rec.Header().Values(EditedHeader); v != nil {
		t.Fatalf("the refusal disclosed %q", v)
	}
	if x := got.only(t); x.AnswerEditsStated != nil || x.AnswerEditsUnregistered != nil {
		t.Fatalf("recorded stated %v unregistered %v on a refused answer", x.AnswerEditsStated, x.AnswerEditsUnregistered)
	}
}

// A framed Prefer or Accept that is not an HTTP field value (a control
// character, NUL) is malformed framing between the gateways: refused 400 on
// message integrity at every level, nothing sent to the payer's system. A
// participant's system cannot send one, so only a nonconforming gateway's
// frame meets it.
func TestPayerInboundRefusesAPreferenceThatIsNotAFieldValue(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		for name, seg := range map[string]string{
			"Prefer": `{"status":200,"headers":{"Content-Type":"application/fhir+json","Prefer":"a\u0001b"}}`,
			"Accept": `{"status":200,"headers":{"Content-Type":"application/fhir+json","Accept":"x\u0000y"}}`,
		} {
			t.Run(level.String()+"/"+name, func(t *testing.T) {
				p := newLevelPayer(t, level)
				var got exchangeRecords
				p.g.cfg.ExchangeObserved = got.observe
				a := p.sendFramed(t, "pas-claim", nil, rawFrame(seg, originatorBuiltConformantBundle(t, "MBR-COVERED")), p.pci)
				if a.status != http.StatusBadRequest || !strings.Contains(string(a.body), refusalPreferenceNotFieldValue) {
					t.Fatalf("answer %d %s, want 400 %q", a.status, a.body, refusalPreferenceNotFieldValue)
				}
				if p.partner.lastPath != "" {
					t.Fatalf("the payer's system was called at %q", p.partner.lastPath)
				}
				wantRefusal(t, got.only(t), http.StatusBadRequest, RefusedByPayerGateway, RefusalIntegrity)
			})
		}
	}
}

// A payer's attachment-request Task, a leg with no line, carries its
// system's Prefer both ways: the payer's gateway frames it alone to a
// provider that declares v1hdr, and the provider's gateway sends it to its
// system's Task endpoint, at every level. Its Accept and _format are recorded
// on each side and never sent: the payer's gateway reads the answer.
func TestCDexRequest_PreferencesAreCarried(t *testing.T) {
	t.Parallel()
	t.Run("requester", func(t *testing.T) {
		env, _ := payerIngressExchange(t, EnforcementNone)
		const provider = "provider-v1hdr"
		env.originator.cfg.Reg.Set(provider, shnsdk.RegistryEntry{ID: provider, Role: "provider",
			EncPub: env.substrate.recipientEncPub, Legs: []string{legCDexRequest}, MessageFrames: shnsdk.SupportedMessageFrames(),
			RequestFrames: []string{shnsdk.RequestFrameV1, shnsdk.RequestFrameV1Hdr}})
		env.payerReturns(LegResult{Response: relayedResponse(cdexRequestAnswer), AnswerStatus: http.StatusCreated})
		body := cdexAttachmentRequestTask()
		req := cdexRequestPost(body, provider)
		req.Header.Set("Prefer", "handling=lenient")
		req.Header.Set("Accept", "application/fhir+json; fhirVersion=4.0")
		rec := httptest.NewRecorder()
		env.originator.ingressRoute(RouteCDexRequestBase)(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("answer %d %s", rec.Code, rec.Body)
		}
		hdr, b, err := shnsdk.DecodeHTTPFrame(env.lastRequestPayload())
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(b, body) || !maps.Equal(hdr.Headers, map[string]string{shnsdk.FrameHeaderPrefer: "handling=lenient"}) {
			t.Fatalf("framed %v around %q, want the Prefer alone around the Task as sent", hdr.Headers, b)
		}
	})
	answer := []byte(`{"resourceType":"Task","id":"t-1","status":"requested","intent":"order"}`)
	for _, level := range allLevels {
		t.Run("recipient/"+level.String(), func(t *testing.T) {
			sys := newProviderTaskSystem(t, http.StatusCreated, answer)
			p := configuredProvider(t, level, sys)
			p.sendFrame = map[string]string{shnsdk.FrameHeaderPrefer: "handling=lenient", shnsdk.FrameHeaderAccept: "application/fhir+xml", shnsdk.FrameHeaderFormat: "xml"}
			if ans := p.send(t, cdexRequestTask(t)); ans.status != http.StatusCreated {
				t.Fatalf("answer %d %s", ans.status, ans.body)
			}
			sys.mu.Lock()
			defer sys.mu.Unlock()
			if len(sys.header) != 1 {
				t.Fatalf("the provider's Task endpoint was called %d times, want once", len(sys.header))
			}
			if h := sys.header[0]; h.Get("Prefer") != "handling=lenient" || h.Get("Accept") == "application/fhir+xml" || strings.Contains(sys.uris[0], "_format") {
				t.Fatalf("the Task endpoint got Prefer %q Accept %q at %q, want the Prefer as framed, the leg's own Accept and no _format", h.Get("Prefer"), h.Get("Accept"), sys.uris[0])
			}
		})
	}
}

// An answer the requester's gateway reads and then refuses for its own
// reasons (a CDS Hooks answer that is not one, at strict) discloses none of
// the edits the answering side's gateway stated on it, and its record names
// none.
func TestStatedAnswerEditsOfAnAnswerRefusedAfterItIsReadAreNotRecorded(t *testing.T) {
	t.Parallel()
	env := newInProcessExchange(t)
	env.originator.cfg.ConformanceEnforcement = EnforcementStrict
	var got exchangeRecords
	env.originator.cfg.ExchangeObserved = got.observe
	env.payerReturns(LegResult{Response: testResponse([]byte(`{"cards":"not a list"}`)), AnswerStatus: http.StatusOK,
		AnswerHeaders: map[string]string{shnsdk.FrameHeaderEdited: "E-24"}})
	rec := httptest.NewRecorder()
	env.originator.ingressRoute(RouteCRD)(rec, crdIngressPost(conformantCRDRequest("MBR-COVERED")))
	env.originator.drainObserveChecks()
	if rec.Code/100 == 2 {
		t.Fatalf("answer %d %s, want the answer refused at strict", rec.Code, rec.Body)
	}
	if v := rec.Header().Values(EditedHeader); v != nil {
		t.Fatalf("the refusal disclosed %q", v)
	}
	if x := got.only(t); x.AnswerEditsStated != nil || x.AnswerEditsUnregistered != nil {
		t.Fatalf("recorded stated %v unregistered %v on an answer refused after it was read", x.AnswerEditsStated, x.AnswerEditsUnregistered)
	}
}

// Accept, _format and a Prefer stating return each ask for another form of
// the answer, which gateway code reads on every leg but the PAS notification's
// content leg and a DTR client's ValueSet $expand and error report: on every
// leg of every workstream's catalog, a request from the
// participant's own system stating them frames none, and records each
// (answer-form-not-carried); a Prefer stating other preferences is framed.
func TestNoLegCarriesAnAnswerForm(t *testing.T) {
	t.Parallel()
	for _, w := range workstreams {
		for leg := range w.catalog() {
			for prefer, framed := range map[string]bool{"handling=lenient": true, "return=minimal": false, "handling=lenient; return=minimal": false} {
				r := httptest.NewRequest(http.MethodPost, "/x?_format=xml", nil)
				r.Header.Set("Prefer", prefer)
				r.Header.Set("Accept", "application/fhir+xml")
				p, notCarried := participantRequestPreferences(r, leg)
				if p.hasAccept || p.hasFormat {
					t.Errorf("%s: frames %+v, want no Accept or format", leg, p)
				}
				if slices.Contains(notCarried, "Accept:"+RequestHeaderAnswerFormNotCarried) == false {
					t.Errorf("%s: recorded %v, want the Accept", leg, notCarried)
				}
				spec, _ := legSpecFor(leg)
				if spec.Subscribe {
					continue // its Prefer rides in its own frame header, under its own rule
				}
				if p.hasPrefer != framed || slices.Contains(notCarried, "Prefer:"+RequestHeaderAnswerFormNotCarried) == framed {
					t.Errorf("%s: Prefer %q framed %v, recorded %v, want framed %v", leg, prefer, p.hasPrefer, notCarried, framed)
				}
			}
		}
	}
}

// An empty framed format states none, as an empty Prefer or Accept does: no
// _format reaches the payer's system and nothing is refused, at every level,
// on a leg that carries its query and on one that does not.
func TestPayerInboundReadsAnEmptyFormatAsNone(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run(level.String()+"/coverage-eligibility", func(t *testing.T) {
			p := eligibilityPayer(t, level, true)
			p.partner.respByPath[eligibilityPath] = payersEligibilityAnswer("Patient/" + dtrFrameMember)
			got := p.sendFramed(t, "coverage-eligibility", nil, rawFrame(`{"status":200,"headers":{"format":""}}`, eligibilityRequest(t, dtrFrameMember)), p.pci)
			if got.status != http.StatusOK {
				t.Fatalf("answer %d %s", got.status, got.body)
			}
			if q := p.partner.lastRawQuery; q != "" {
				t.Fatalf("payer received query %q, want none", q)
			}
		})
	}
	// On a leg that carries its query, the frame decoder reads an empty
	// format as stated and empty: never the leg's refusal.
	p, notCarried, status, msg := inboundFramePreferences(legCDexTaskStatus, rawFrame(`{"status":200,"headers":{"format":"","readPath":"Task/t-1"}}`, nil))
	if status != 0 || msg != "" || p.hasFormat || notCarried != nil {
		t.Fatalf("got %+v %v %d %q, want no format and no refusal", p, notCarried, status, msg)
	}
}

// An edit list longer than a frame states is not framed, and is recorded
// (edited:value-not-carriable), never framed in part.
func TestEditedFrameValueLeavesOutAListAFrameCannotState(t *testing.T) {
	t.Parallel()
	edits := make([]relay.EditID, shnsdk.MaxFrameEdits+1)
	for i := range edits {
		edits[i] = relay.EditID(fmt.Sprintf("E-%02d", i+1))
	}
	if v, ok, notCarried := editedFrameValue(edits); ok || v != "" || !slices.Equal(notCarried, []string{"edited:" + AnswerHeaderValueNotCarriable}) {
		t.Fatalf("got %q %v %v, want none stated and the list recorded", v, ok, notCarried)
	}
	if v, ok, notCarried := editedFrameValue(edits[:2]); !ok || v != "E-01,E-02" || notCarried != nil {
		t.Fatalf("got %q %v %v, want both stated", v, ok, notCarried)
	}
	if !slices.Contains(AnswerHeaderNotCarriedValues, "edited:"+AnswerHeaderValueNotCarriable) {
		t.Fatal("edited:value-not-carriable is not on the closed list")
	}
}

// asyncPrefer states the respond-async preference beside another, as RFC
// 7240 lists them.
const asyncPrefer = `handling=lenient, respond-async; x="a,b", wait=10`

// A Prefer stating respond-async, or return, is never carried, whether it
// names it as a preference or as a parameter of another (some recipient
// parsers split a Prefer on ";" as on ","): an asynchronous answer names its
// status resource in Content-Location, which the network does not carry, and
// return asks for another form of the answer, which gateway code reads. The
// provider's gateway does not frame it, on any leg, and records it; a
// recipient's gateway that a frame carries it to anyway sends its system no
// Prefer, so the system answers as before, at every level, on each leg family
// (PAS, DTR, CRD, coverage eligibility, a CDex attachment submission and
// request, a CDex Task read), and records it.
func TestAPreferAskingForAnotherAnswerIsNotCarried(t *testing.T) {
	t.Parallel()
	for form, c := range map[string]struct {
		prefer string
		reason string
	}{
		"async":            {asyncPrefer, RequestHeaderAsyncAnswer},
		"async-parameter":  {"handling=lenient; respond-async", RequestHeaderAsyncAnswer},
		"return":           {"handling=lenient, return=minimal", RequestHeaderAnswerFormNotCarried},
		"return-parameter": {"handling=lenient; return=minimal", RequestHeaderAnswerFormNotCarried},
	} {
		prefer, want := c.prefer, []string{"Prefer:" + c.reason}
		t.Run(form+"/requester", func(t *testing.T) {
			leg := carriedAnswerLegsAt("2.2")[0]
			env := newInProcessExchange(t)
			atPASLineFor(t, "2.2")(env.originator)
			declaresV1Hdr(t, env)
			var got exchangeRecords
			env.originator.cfg.ExchangeObserved = got.observe
			env.payerReturns(LegResult{Response: testResponse(leg.answer(t))})
			req := httptest.NewRequest(http.MethodPost, leg.path, strings.NewReader(leg.body(t)))
			req.Header.Set("Content-Type", "application/fhir+json")
			req.Header.Set("Prefer", prefer)
			rec := httptest.NewRecorder()
			env.originator.ingressRoute(leg.route)(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("answer %d %s", rec.Code, rec.Body)
			}
			if shnsdk.IsFramed(env.lastRequestPayload()) {
				hdr, _, err := shnsdk.DecodeHTTPFrame(env.lastRequestPayload())
				if err != nil {
					t.Fatal(err)
				}
				if _, ok := hdr.Headers[shnsdk.FrameHeaderPrefer]; ok {
					t.Fatalf("framed %v, want no Prefer", hdr.Headers)
				}
			}
			if x := got.only(t); !slices.Equal(x.RequestHeadersNotCarried, want) {
				t.Fatalf("recorded %v not carried, want %v", x.RequestHeadersNotCarried, want)
			}
		})
		noPrefer := func(t *testing.T, h http.Header, recorded []string) {
			t.Helper()
			if v := h.Values("Prefer"); v != nil {
				t.Fatalf("the system received Prefer %q, want none", v)
			}
			if !slices.Equal(recorded, want) {
				t.Fatalf("recorded %v not carried, want %v", recorded, want)
			}
		}
		for _, level := range allLevels {
			for _, leg := range []struct {
				leg     string
				headers map[string]string
				body    func(*testing.T) []byte
			}{
				{"pas-claim", map[string]string{"Content-Type": mediaFHIRJSON}, func(t *testing.T) []byte { return originatorBuiltConformantBundle(t, "MBR-COVERED") }},
				{"dtr-questionnaire-fetch", map[string]string{shnsdk.FrameHeaderOperation: shnsdk.FrameOperationQuestionnairePackage, "Content-Type": mediaFHIRJSON}, func(*testing.T) []byte {
					return dtrPackage(resourceParam("coverage", dtrCoverage("cov-1", dtrFrameMember)), resourceParam("order", dtrOrder(dtrFrameMember)))
				}},
				{"crd-order-select", map[string]string{"Content-Type": mediaJSON}, func(*testing.T) []byte { return conformantCRD("MBR-COVERED", "72148") }},
			} {
				t.Run(form+"/"+level.String()+"/"+leg.leg, func(t *testing.T) {
					p := newLevelPayer(t, level)
					var got exchangeRecords
					p.g.cfg.ExchangeObserved = got.observe
					h := maps.Clone(leg.headers)
					h[shnsdk.FrameHeaderPrefer] = prefer
					if a := p.sendFramed(t, leg.leg, h, leg.body(t), p.pci); a.status != http.StatusOK {
						t.Fatalf("answer %d %s", a.status, a.body)
					}
					noPrefer(t, p.partner.lastHeader, lastRecord(&got).RequestHeadersNotCarried)
				})
			}
			t.Run(form+"/"+level.String()+"/coverage-eligibility", func(t *testing.T) {
				p := eligibilityPayer(t, level, true)
				var got exchangeRecords
				p.g.cfg.ExchangeObserved = got.observe
				p.partner.respByPath[eligibilityPath] = payersEligibilityAnswer("Patient/" + dtrFrameMember)
				if a := p.sendFramed(t, "coverage-eligibility", map[string]string{shnsdk.FrameHeaderPrefer: prefer}, eligibilityRequest(t, dtrFrameMember), p.pci); a.status != http.StatusOK {
					t.Fatalf("answer %d %s", a.status, a.body)
				}
				noPrefer(t, p.partner.lastHeader, lastRecord(&got).RequestHeadersNotCarried)
			})
			t.Run(form+"/"+level.String()+"/"+legCDexSubmit, func(t *testing.T) {
				p := newLevelPayer(t, level)
				var got exchangeRecords
				p.g.cfg.ExchangeObserved = got.observe
				p.partner.respByPath[cdexSubmitPath] = cdexPayersAnswer
				if a := p.sendFramed(t, legCDexSubmit, map[string]string{shnsdk.FrameHeaderPrefer: prefer}, cdexSubmissionBody(dtrFrameMember, cdexPayerCMS), p.pci); a.status != http.StatusOK {
					t.Fatalf("answer %d %s", a.status, a.body)
				}
				noPrefer(t, p.partner.lastHeader, lastRecord(&got).RequestHeadersNotCarried)
			})
			t.Run(form+"/"+level.String()+"/"+legCDexRequest, func(t *testing.T) {
				sys := newProviderTaskSystem(t, http.StatusCreated, []byte(`{"resourceType":"Task","id":"t-1","status":"requested","intent":"order"}`))
				p := configuredProvider(t, level, sys)
				p.sendFrame = map[string]string{shnsdk.FrameHeaderPrefer: prefer}
				if a := p.send(t, cdexRequestTask(t)); a.status != http.StatusCreated {
					t.Fatalf("answer %d %s", a.status, a.body)
				}
				sys.mu.Lock()
				h := sys.header[0]
				sys.mu.Unlock()
				noPrefer(t, h, p.got.only(t).RequestHeadersNotCarried)
			})
			t.Run(form+"/"+level.String()+"/"+legCDexTaskStatus, func(t *testing.T) {
				sys := newReadTaskSystem(t, taskAnswer(readTask(t, nil)), taskAnswer(readTask(t, nil)))
				p := newReadProvider(t, level, sys, nil)
				p.readFrame = map[string]string{shnsdk.FrameHeaderPrefer: prefer}
				if a := p.readOf(t, "Task/t-1"); a.status != http.StatusOK {
					t.Fatalf("answer %d %s", a.status, a.body)
				}
				noPrefer(t, sys.got[0].header, p.got.only(t).RequestHeadersNotCarried)
			})
		}
	}
}

// Preferences framed to a payer's gateway that answers the leg from its own
// records, never forwarding the request to its system (coverage eligibility
// with no PAYER_ELIGIBILITY_URL), are recorded as such, at every level: no
// request was sent for them to ride on. A request the gateway refuses was
// answered from nothing: its refusal crosses to the Hub framed, under HTTP
// 200, and records none of them.
func TestPreferencesToARecipientAnsweringFromItsRecordsAreRecorded(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			p := eligibilityPayer(t, level, false)
			var got exchangeRecords
			p.g.cfg.ExchangeObserved = got.observe
			h := map[string]string{shnsdk.FrameHeaderPrefer: "handling=lenient"}
			if a := p.sendFramed(t, "coverage-eligibility", h, eligibilityRequest(t, dtrFrameMember), p.pci); a.status != http.StatusOK {
				t.Fatalf("answer %d %s", a.status, a.body)
			}
			if p.partner.lastPath == eligibilityPath {
				t.Fatalf("the payer's eligibility endpoint was called, want the answer from its records")
			}
			want := []string{"Prefer:" + RequestHeaderRecipientAnsweredFromRecords}
			if x := lastRecord(&got); !slices.Equal(x.RequestHeadersNotCarried, want) {
				t.Fatalf("recorded %v not carried, want %v", x.RequestHeadersNotCarried, want)
			}
			// Refused on integrity: a request that names its type twice.
			twice := []byte(`{"resourceType":"CoverageEligibilityRequest","resourceType":"CoverageEligibilityRequest"}`)
			if a := p.sendFramed(t, "coverage-eligibility", h, twice, p.pci); a.status != http.StatusBadRequest {
				t.Fatalf("refusal: answer %d %s, want 400", a.status, a.body)
			}
			x := lastRecord(&got)
			if x.Outcome != ExchangeRefused || x.Status != http.StatusBadRequest {
				t.Fatalf("refusal recorded %s %d, want refused 400", x.Outcome, x.Status)
			}
			if x.RequestHeadersNotCarried != nil {
				t.Fatalf("refusal recorded %v not carried, want none", x.RequestHeadersNotCarried)
			}
		})
	}
}
