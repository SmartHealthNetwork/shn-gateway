//go:build !shn_coreonly

package engine

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/SmartHealthNetwork/shn-gateway/pa/pastopic"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// headerRecorder sends each request on with next and records its path and
// the headers the gateway set on it, before net/http's transport adds its
// own. It stands where the gateway's client hands the request to net/http:
// below every transport of the gateway's own (the level payer's client has
// no credential transport, so nothing sits beneath it but net/http).
type headerRecorder struct {
	next  http.RoundTripper
	mu    sync.Mutex
	seen  []http.Header
	paths []string
}

func (r *headerRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.seen = append(r.seen, req.Header.Clone())
	r.paths = append(r.paths, req.Method+" "+req.URL.Path)
	r.mu.Unlock()
	return r.next.RoundTrip(req)
}

// wantOnlyListedHeaders fails for a header on a request to the participant's
// system that is neither one the gateway lists as its own
// (BackendRequestHeaders) nor one of also, the fields the participant
// configured or the transport writes.
func wantOnlyListedHeaders(t *testing.T, name string, seen []http.Header, also http.Header) {
	t.Helper()
	listed := BackendRequestHeaders()
	for _, h := range seen {
		for field := range h {
			if _, ok := also[field]; ok || slices.Contains(listed, field) {
				continue
			}
			t.Errorf("%s: a request to the participant's system carried %s, which BackendRequestHeaders does not list: add it there, so a participant's fixed request headers cannot set it", name, field)
		}
	}
}

// Every header the gateway sets on a request to its participant's own system
// is one BackendRequestHeaders lists, the list PAYER_DAVINCI_BACKEND_HEADERS
// is refused by at boot. A header a change adds to a forward, a read or a
// Subscription call without listing it fails here. The rows cover each leg
// a payer's gateway forwards (CRD, with its service listing read, DTR with
// its $expand and error report, PAS, the documentation submission and
// eligibility) and a provider's PAS
// Subscription update carrying its If-Match and Prefer.
func TestBackendRequestHeaders_EveryHeaderTheGatewaySetsIsListed(t *testing.T) {
	configured := http.Header{"X-Route-Key": {"plan-7"}}
	t.Run("forwards", func(t *testing.T) {
		p := newLevelPayer(t, EnforcementNone, WithBackendHeaders(configured))
		n := p.g.cfg.Responder.(*nativeResponder)
		WithEligibilityURL(p.partner.srv.URL + eligibilityPath)(n)
		p.partner.respByPath[eligibilityPath] = payersEligibilityAnswer("Patient/" + dtrFrameMember)
		p.partner.respByPath[cdexSubmitPath] = cdexPayersAnswer
		next := n.client.Transport
		if next == nil {
			next = http.DefaultTransport
		}
		rec := &headerRecorder{next: next}
		c := *n.client
		c.Transport = rec
		n.client = &c
		for _, row := range []struct {
			leg, operation string
			body           []byte
		}{
			{"crd-order-select", "", conformantCRD(dtrFrameMember, "72148")},
			{"crd-order-dispatch", "", []byte(crdDispatchRequest)},
			{"dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage,
				dtrPackage(resourceParam("coverage", dtrCoverage("cov-1", dtrFrameMember)), resourceParam("order", dtrOrder(dtrFrameMember)))},
			{"pas-claim", "", originatorBuiltConformantBundle(t, "MBR-COVERED")},
			{legCDexSubmit, "", cdexSubmissionBody(dtrFrameMember, cdexPayerCMS)},
			{"coverage-eligibility", "", eligibilityRequest(t, dtrFrameMember)},
			{legDTRValueSetExpand, "", expandParams(termVS + "|3")},
			{legDTRQuestionnaireErrorLog, "", errorLog21(termQ + "|1")},
		} {
			if ans := p.send(t, row.leg, row.operation, row.body); ans.status/100 != 2 {
				t.Fatalf("%s: answer %d %.300s, want it carried: the row would be vacuous", row.leg, ans.status, ans.body)
			}
		}
		rec.mu.Lock()
		defer rec.mu.Unlock()
		if !slices.Contains(rec.paths, http.MethodGet+" /cds-services") || len(rec.seen) < 9 {
			t.Fatalf("the payer's system got %v, want the service listing read and eight forwards", rec.paths)
		}
		requester := 0
		for _, h := range rec.seen {
			requester += len(h.Values(RequesterHeader))
		}
		if requester == 0 {
			t.Fatalf("no request named its sender: the row would not see %s", RequesterHeader)
		}
		wantOnlyListedHeaders(t, "forwards", rec.seen, configured)
	})
	t.Run("a Subscription update", func(t *testing.T) {
		sys := newSubStore(t)
		p := newPASSubPayer(t, EnforcementNone, sys, nil)
		sys.store["sub-1"] = pasStoredFor(t, p, "provider-x", pasSubscriptionJSON(nil))
		f := pasCreateFrame(t, pasSubscriptionJSON(nil))
		f.request, f.ifMatch, f.prefer, f.leg = "PUT Subscription/sub-1", `W/"1"`, "return=minimal", pastopic.SubscribeLeg
		if a := p.subscribe(t, f); a.status/100 != 2 {
			t.Fatalf("answer %d %s, want it carried: the row would be vacuous", a.status, a.body)
		}
		var seen []http.Header
		conditioned := false
		for _, c := range sys.calls() {
			seen = append(seen, c.header)
			conditioned = conditioned || (c.header.Get(shnsdk.FrameHeaderIfMatch) != "" && strings.HasPrefix(c.method, http.MethodPut))
		}
		if !conditioned {
			t.Fatalf("no call carried the subscriber's If-Match: the row would not see it (%d calls)", len(seen))
		}
		// The system records the request as it arrived, with the fields
		// net/http's transport writes itself, never the gateway.
		transport := http.Header{"User-Agent": nil, "Accept-Encoding": nil, "Content-Length": nil}
		wantOnlyListedHeaders(t, "a Subscription update", seen, transport)
	})
}

// A participant's fixed request headers naming a header the gateway sets
// itself never send that value, on any request to the participant's system
// (WithBackendHeaders drops it): not on a forward, and not on a bodiless read
// such as the CDS service listing, where the gateway sets none. A routing
// header configured beside them rides on every request.
func TestBackendRequestHeaders_AConfiguredOneIsDroppedOnEveryRequest(t *testing.T) {
	const operators = "configured-by-the-operator"
	configured := http.Header{"X-Route-Key": {"plan-7"}}
	for _, name := range BackendRequestHeaders() {
		configured[name] = []string{operators}
	}
	t.Run("every request", func(t *testing.T) {
		p := newLevelPayer(t, EnforcementNone, WithBackendHeaders(configured))
		n := p.g.cfg.Responder.(*nativeResponder)
		WithEligibilityURL(p.partner.srv.URL + eligibilityPath)(n)
		p.partner.respByPath[eligibilityPath] = payersEligibilityAnswer("Patient/" + dtrFrameMember)
		p.partner.respByPath[cdexSubmitPath] = cdexPayersAnswer
		rec := &headerRecorder{next: n.client.Transport}
		if rec.next == nil {
			rec.next = http.DefaultTransport
		}
		c := *n.client
		c.Transport = rec
		n.client = &c
		for _, row := range []struct {
			leg, operation string
			body           []byte
		}{
			{"crd-order-dispatch", "", []byte(crdDispatchRequest)},
			{"crd-order-select", "", conformantCRD(dtrFrameMember, "72148")},
			{"dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage,
				dtrPackage(resourceParam("coverage", dtrCoverage("cov-1", dtrFrameMember)), resourceParam("order", dtrOrder(dtrFrameMember)))},
			{"pas-claim", "", originatorBuiltConformantBundle(t, "MBR-COVERED")},
			{legCDexSubmit, "", cdexSubmissionBody(dtrFrameMember, cdexPayerCMS)},
			{"coverage-eligibility", "", eligibilityRequest(t, dtrFrameMember)},
			{legDTRValueSetExpand, "", expandParams(termVS + "|3")},
			{legDTRQuestionnaireErrorLog, "", errorLog21(termQ + "|1")},
		} {
			if ans := p.send(t, row.leg, row.operation, row.body); ans.status/100 != 2 {
				t.Fatalf("%s: answer %d %.300s, want it carried: the row would be vacuous", row.leg, ans.status, ans.body)
			}
		}
		rec.mu.Lock()
		defer rec.mu.Unlock()
		if !slices.Contains(rec.paths, http.MethodGet+" /cds-services") || len(rec.seen) < 9 {
			t.Fatalf("the payer's system got %v, want the service listing read and eight forwards", rec.paths)
		}
		for i, h := range rec.seen {
			if h.Get("X-Route-Key") != "plan-7" {
				t.Errorf("%s: the routing header is missing", rec.paths[i])
			}
			for field, values := range h {
				if slices.Contains(values, operators) {
					t.Errorf("%s: %s carried the operator's configured value", rec.paths[i], field)
				}
			}
		}
	})
	// A payer's gateway taking a provider's Subscription to the PAS topic
	// sends the same fixed headers on its own client (PayerSubscriptionOptions):
	// the startup CapabilityStatement read, bodiless, and the Subscription
	// calls carry none of the dropped names either.
	t.Run("the Subscription calls and the CapabilityStatement read", func(t *testing.T) {
		sys := newSubStore(t)
		p := newPASSubPayer(t, EnforcementNone, sys, nil, func(c *Config) {
			c.PayerSubscriptionOptions = append(c.PayerSubscriptionOptions, WithBackendHeaders(configured))
		})
		p.g.CheckPASSubscriptionSupport(context.Background())
		sys.store["sub-1"] = pasStoredFor(t, p, "provider-x", pasSubscriptionJSON(nil))
		f := pasCreateFrame(t, pasSubscriptionJSON(nil))
		f.request, f.ifMatch, f.prefer, f.leg = "PUT Subscription/sub-1", `W/"1"`, "return=minimal", pastopic.SubscribeLeg
		if a := p.subscribe(t, f); a.status/100 != 2 {
			t.Fatalf("answer %d %s, want it carried: the row would be vacuous", a.status, a.body)
		}
		calls := sys.calls()
		metadata, put := false, false
		for _, c := range calls {
			metadata = metadata || (c.method == http.MethodGet && strings.HasSuffix(c.requestURI, "/metadata"))
			put = put || c.method == http.MethodPut
			if c.header.Get("X-Route-Key") != "plan-7" {
				t.Errorf("%s %s: the routing header is missing", c.method, c.requestURI)
			}
			for field, values := range c.header {
				if slices.Contains(values, operators) {
					t.Errorf("%s %s: %s carried the operator's configured value", c.method, c.requestURI, field)
				}
			}
		}
		if !metadata || !put {
			t.Fatalf("the payer's system got %d calls, want the CapabilityStatement read and the Subscription update", len(calls))
		}
	})
}
