//go:build !shn_coreonly

package engine

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// The rest of the legs a provider sends a payer state their requester too
// (§7 rows 14 and 14a): CRD's order-select and order-dispatch hooks, coverage
// eligibility, DTR's questionnaire requests ($questionnaire-package and each
// $next-question round) and the CDex attachment submission. The forward to the payer's system names the
// provider the network authenticated, and the NPIs the registry attests for
// it, in exactly one RequesterHeader, with the body carried as sent; a
// sender the payer's gateway cannot state reaches nothing of its system.

// providerLegNPI is the NPI these rows attest for the requester.
const providerLegNPI = "1234567893"

// providerLeg is one of those legs as a level payer takes it: the leg, the
// frame operation it is sent with, the path its forward takes at the payer's
// system, its request, and the payer's setup that makes it a forward (the
// eligibility endpoint the payer declares).
type providerLeg struct {
	name, leg, operation, path string
	body                       func(t *testing.T) []byte
	setup                      func(p *levelPayer)
}

func providerLegs() []providerLeg {
	return []providerLeg{
		{"order select", "crd-order-select", "", crdSelectPath,
			func(*testing.T) []byte { return conformantCRD(dtrFrameMember, "72148") }, nil},
		{"order dispatch", "crd-order-dispatch", "", crdDispatchPath,
			func(*testing.T) []byte { return []byte(crdDispatchRequest) }, nil},
		{"eligibility", "coverage-eligibility", "", eligibilityPath,
			func(t *testing.T) []byte { return eligibilityRequest(t, dtrFrameMember) },
			func(p *levelPayer) {
				WithEligibilityURL(p.partner.srv.URL + eligibilityPath)(p.g.cfg.Responder.(*nativeResponder))
				p.partner.respByPath[eligibilityPath] = payersEligibilityAnswer("Patient/" + dtrFrameMember)
			}},
		{"questionnaire package", "dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage, packagePath,
			func(*testing.T) []byte {
				return dtrPackage(resourceParam("coverage", dtrCoverage("cov-1", dtrFrameMember)), resourceParam("order", dtrOrder(dtrFrameMember)))
			}, nil},
		{"next question", "dtr-questionnaire-fetch", shnsdk.FrameOperationNextQuestion, nextPath,
			func(*testing.T) []byte {
				return nqParamsUnder(nextQuestionQR(dtrFrameMember), "questionnaire-response")
			}, nil},
		{"attachment submission", legCDexSubmit, "", cdexSubmitPath,
			func(*testing.T) []byte { return cdexSubmissionBody(dtrFrameMember, cdexPayerCMS) },
			func(p *levelPayer) { p.partner.respByPath[cdexSubmitPath] = cdexPayersAnswer }},
	}
}

// Every PA leg one participant sends to another participant's own system
// states its requester, and only those do: a leg judged at a payer's or a
// provider's native seam names its sender to the recipient's system, unless
// it is a notification delivery (Signal), which states none, as a patient's
// DTR (judged at the PHG) does. A leg added to the catalog, a CRD hook among
// them, fails here until it states its requester or is one of those.
func TestPALegs_EveryLegToAParticipantsSystemStatesItsRequester(t *testing.T) {
	seen := 0
	for name, d := range paLegs {
		toParticipant := (d.Seam == paSeamPayer || d.Seam == paSeamProvider) && !d.Signal
		if toParticipant {
			seen++
		}
		if d.StatesRequester != toParticipant {
			t.Errorf("%s: StatesRequester is %v; a leg at seam %q (notification delivery: %v) states its requester exactly when it reaches a participant's own system as a request",
				name, d.StatesRequester, d.Seam, d.Signal)
		}
	}
	for _, leg := range []string{"crd-order-select", "crd-order-dispatch", "coverage-eligibility", "dtr-questionnaire-fetch", "pas-claim", legCDexSubmit} {
		if _, ok := paLegs[leg]; !ok {
			t.Errorf("the PA catalog does not hold %s", leg)
		}
	}
	if seen == 0 {
		t.Fatal("no PA leg reaches a participant's own system: the fence checked nothing")
	}
}

// attestNPI has the payer's registry attest npi for the requester.
func attestNPI(t *testing.T, p *levelPayer, npi string) {
	t.Helper()
	e, ok := p.g.cfg.Reg.Lookup(p.requester.ID)
	if !ok {
		t.Fatalf("the payer's registry does not hold %s", p.requester.ID)
	}
	e.ProviderIDs = []shnsdk.ProviderIdentifier{{System: "http://hl7.org/fhir/sid/us-npi", Value: npi}}
	p.g.cfg.Reg.Set(p.requester.ID, e)
}

// Each leg's forward to the payer's system, at every level (§7 rows 14 and
// 6): it names the provider and its attested NPI in exactly one
// RequesterHeader, or the provider alone when the registry attests none, and
// carries the provider's body as sent.
func TestProviderLegs_EveryForwardNamesTheProvider(t *testing.T) {
	for _, level := range allLevels {
		for _, l := range providerLegs() {
			for _, attested := range []bool{true, false} {
				name := level.String() + "/" + l.name + "/no NPI attested"
				if attested {
					name = level.String() + "/" + l.name + "/an NPI attested"
				}
				t.Run(name, func(t *testing.T) {
					p := newLevelPayer(t, level)
					if l.setup != nil {
						l.setup(p)
					}
					want := p.requester.ID
					if attested {
						attestNPI(t, p, providerLegNPI)
						want += `; identifiers="http://hl7.org/fhir/sid/us-npi|` + providerLegNPI + `"`
					}
					body := l.body(t)
					ans := p.send(t, l.leg, l.operation, body)
					if p.partner.lastPath != l.path {
						t.Fatalf("answer %d %.300s; the payer's system was asked %q, want the forward to %s: the row would be vacuous", ans.status, ans.body, p.partner.lastPath, l.path)
					}
					if !bytes.Equal(p.partner.lastBody, body) {
						t.Fatalf("the forward's body is not the provider's, byte for byte:\n%s", p.partner.lastBody)
					}
					if v := p.partner.lastHeader.Values(RequesterHeader); len(v) != 1 || v[0] != want {
						t.Fatalf("the forward carried %s %q, want exactly %q", RequesterHeader, v, want)
					}
				})
			}
		}
	}
}

// Each leg whose sender the payer's gateway cannot state reaches nothing of
// the payer's system, at every level (§7 row 14a): the gateway's own 500,
// recorded as its own failure and never as a refusal, for a provider dropped
// from its registry mid-leg; a 403 on authority for an entry of another role.
// The forward row above is the control: the same request reaches the system.
func TestProviderLegs_ASenderTheNetworkCannotStateSendsNothing(t *testing.T) {
	for _, level := range allLevels {
		for _, f := range requesterFaults {
			for _, l := range providerLegs() {
				t.Run(level.String()+"/"+f.name+"/"+l.name, func(t *testing.T) {
					p, got := newRecordingLevelPayer(t, level)
					if l.setup != nil {
						l.setup(p)
					}
					f.apply(p.requester.ID)(&p.g.cfg)
					ans := p.send(t, l.leg, l.operation, l.body(t))
					wantRequesterFault(t, f, ans.status, got.only(t), int(p.partner.calls.Load()))
				})
			}
		}
	}
}

// crossOriginFront stands in front of the payer's system: it records each
// request for the leg's forward (the system's host and the forward's path)
// and answers it with a permanent redirect to another origin, and passes any
// other request (a followed hop, or a CRD leg's service listing read) to the
// transport it replaces, so a followed hop would reach that origin.
type crossOriginFront struct {
	host, path, to string
	next           http.RoundTripper
	mu             sync.Mutex
	seen           []http.Header
}

func (r *crossOriginFront) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host != r.host || req.URL.Path != r.path {
		return r.next.RoundTrip(req)
	}
	if req.Body != nil {
		_, _ = io.ReadAll(req.Body)
		_ = req.Body.Close()
	}
	r.mu.Lock()
	r.seen = append(r.seen, req.Header.Clone())
	r.mu.Unlock()
	return &http.Response{StatusCode: http.StatusPermanentRedirect, Status: "308 Permanent Redirect",
		Header: http.Header{"Location": {r.to + req.URL.Path}}, Body: http.NoBody, Request: req}, nil
}

// Each of these forwards carries a body and follows no redirect to another
// origin, at every level (§7 row 7): the payer's system receives the forward
// naming the provider, as the inbound route stated it, the other origin
// receives nothing, so the statement reaches no other origin, and the leg is
// refused on routing.
func TestProviderLegs_ACrossOriginRedirectCarriesNoStatement(t *testing.T) {
	for _, level := range allLevels {
		for _, l := range providerLegs() {
			t.Run(level.String()+"/"+l.name, func(t *testing.T) {
				var otherHits atomic.Int32
				other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
					otherHits.Add(1)
					_, _ = io.ReadAll(r.Body)
				}))
				t.Cleanup(other.Close)
				p, got := newRecordingLevelPayer(t, level)
				if l.setup != nil {
					l.setup(p)
				}
				attestNPI(t, p, providerLegNPI)
				n := p.g.cfg.Responder.(*nativeResponder)
				next := n.client.Transport
				if next == nil {
					next = http.DefaultTransport
				}
				partner, err := url.Parse(p.partner.srv.URL)
				if err != nil {
					t.Fatal(err)
				}
				front := &crossOriginFront{host: partner.Host, path: l.path, to: other.URL, next: next}
				c := *n.client
				c.Transport = front
				n.client = &c
				ans := p.send(t, l.leg, l.operation, l.body(t))
				want := p.requester.ID + `; identifiers="http://hl7.org/fhir/sid/us-npi|` + providerLegNPI + `"`
				front.mu.Lock()
				defer front.mu.Unlock()
				if len(front.seen) != 1 || !slices.Equal(front.seen[0].Values(RequesterHeader), []string{want}) {
					t.Fatalf("answer %d %.200s; the payer's system got %d requests (%v), want one naming the provider", ans.status, ans.body, len(front.seen), front.seen)
				}
				if otherHits.Load() != 0 {
					t.Fatalf("the other origin received %d requests, want none", otherHits.Load())
				}
				if rec := got.only(t); rec.Rule != RefusalRouting {
					t.Fatalf("answer %d; the redirected forward recorded %s %s/%s %d, want refused on routing", ans.status, rec.Outcome, rec.RefusedBy, rec.Rule, rec.Status)
				}
			})
		}
	}
}
