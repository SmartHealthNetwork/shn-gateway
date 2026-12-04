//go:build !shn_coreonly

package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/SmartHealthNetwork/shn-gateway/diagnostics"
	"github.com/SmartHealthNetwork/shn-gateway/pa/pastopic"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// The requester statement (requesterstatement.go) on the legs that state
// their requester: the PAS legs, where a payer's gateway names the provider
// to its system, and the CDex legs that reach a provider's system, where a
// provider's gateway names the payer.

// pasSubscribeRequester is the RequesterHeader value every call on the PAS
// topic's subscribe leg carries for the fixtures' provider: the provider, and
// the NPI the registry attests for it.
const pasSubscribeRequester = `provider-x; identifiers="http://hl7.org/fhir/sid/us-npi|` + pasProviderNPI + `"`

// Every call a payer's gateway makes to its system on the PAS topic's
// subscribe leg names the provider the network authenticated, and its
// attested NPI, in exactly one RequesterHeader, at every level: a create's;
// an update's, a delete's and a $status's, and the gateway's own read before
// each, which decides the provider's request; a read's; and a search's.
func TestPASSubscribe_EveryCallNamesTheProvider(t *testing.T) {
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			check := func(t *testing.T, name string, sys *subStore, want int) {
				t.Helper()
				calls := sys.calls()
				if len(calls) != want {
					t.Fatalf("%s: %d calls to the payer's system, want %d: %+v", name, len(calls), want, calls)
				}
				for i, c := range calls {
					if v := c.header.Values(RequesterHeader); !slices.Equal(v, []string{pasSubscribeRequester}) {
						t.Errorf("%s: call %d (%s %s) carried %s %q, want %q", name, i, c.method, c.requestURI, RequesterHeader, v, pasSubscribeRequester)
					}
				}
			}
			t.Run("create", func(t *testing.T) {
				sys := newSubStore(t)
				p := newPASSubPayer(t, level, sys, nil)
				if a := p.subscribe(t, pasCreateFrame(t, pasSubscriptionJSON(nil))); a.status/100 != 2 {
					t.Fatalf("answer %d %s", a.status, a.body)
				}
				check(t, "create", sys, 1)
			})
			for _, request := range []string{"PUT Subscription/sub-1", "DELETE Subscription/sub-1", "GET Subscription/sub-1/$status"} {
				t.Run(request, func(t *testing.T) {
					sys := newSubStore(t)
					p := newPASSubPayer(t, level, sys, nil)
					sys.store["sub-1"] = pasStoredFor(t, p, "provider-x", pasSubscriptionJSON(nil))
					f := subFrame{request: request}
					if strings.HasPrefix(request, "PUT ") {
						f = pasCreateFrame(t, pasSubscriptionJSON(nil))
						f.request = request
					}
					f.leg = pastopic.SubscribeLeg
					if a := p.subscribe(t, f); a.status/100 != 2 {
						t.Fatalf("answer %d %s", a.status, a.body)
					}
					check(t, request, sys, 2)
				})
			}
			t.Run("read", func(t *testing.T) {
				sys := newSubStore(t)
				p := newPASSubPayer(t, level, sys, nil)
				sys.store["sub-1"] = pasStoredFor(t, p, "provider-x", pasSubscriptionJSON(nil))
				if a := p.subscribe(t, subFrame{request: "GET Subscription/sub-1", leg: pastopic.SubscribeLeg}); a.status/100 != 2 {
					t.Fatalf("answer %d %s", a.status, a.body)
				}
				check(t, "read", sys, 1)
			})
			t.Run("search", func(t *testing.T) {
				sys := newSubStore(t)
				p := newPASSubPayer(t, level, sys, nil)
				sealed := pasProviderKeys(t).SealEndpointForSearch(pasBinding, pasProviderEndpoint)
				q, err := shnsdk.ParseSubscriptionSearch("url=" + url.QueryEscape(pasProviderEndpoint))
				if err != nil {
					t.Fatal(err)
				}
				if a := p.subscribe(t, subFrame{request: q.Request.String(), endpoint: strings.Join(sealed, " "), leg: pastopic.SubscribeLeg}); a.status/100 != 2 {
					t.Fatalf("answer %d %s", a.status, a.body)
				}
				check(t, "search", sys, 1)
			})
		})
	}
}

// A provider the registry attests no identifier for is named by its
// participant id alone: the statement leaves out the identifiers, never
// states one it cannot read. (Its create is refused on the filter rule, which
// holds its filter to the identifiers attested for it; a read is carried.)
func TestPASSubscribe_AProviderWithNoAttestedNPIIsNamedAlone(t *testing.T) {
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			sys := newSubStore(t)
			p := newPASSubPayer(t, level, sys, nil, func(c *Config) {
				e, _ := c.Reg.Lookup("provider-x")
				e.ProviderIDs = nil
				c.Reg.Set("provider-x", e)
			})
			sys.store["sub-1"] = pasStoredFor(t, p, "provider-x", pasSubscriptionJSON(nil))
			if a := p.subscribe(t, subFrame{request: "GET Subscription/sub-1", leg: pastopic.SubscribeLeg}); a.status/100 != 2 {
				t.Fatalf("answer %d %s", a.status, a.body)
			}
			calls := sys.calls()
			if len(calls) != 1 || !slices.Equal(calls[0].header.Values(RequesterHeader), []string{"provider-x"}) {
				t.Fatalf("calls %+v, want one read naming provider-x alone", calls)
			}
		})
	}
}

// requesterFault is how a row makes the leg's sender one the network cannot
// state: dropped from the recipient gateway's registry after the inbound route
// resolved it, or held there in a role the leg's row does not take as its
// sender's.
type requesterFault struct {
	name string
	// apply returns the option that makes the fault for sender.
	apply  func(sender string) func(*Config)
	status int
}

// requesterFaults are the two senders the network cannot state.
var requesterFaults = []requesterFault{
	{"dropped mid-leg", func(sender string) func(*Config) {
		return func(c *Config) {
			// The registry drops the sender as the leg opens: after the
			// inbound route resolved it, before any handler acts.
			reg := c.Reg
			c.Diagnostic = func(e diagnostics.Event) bool {
				if e.Kind == "recipient.opened" {
					reg.Delete(sender)
				}
				return true
			}
		}
	}, http.StatusInternalServerError},
	{"another role", func(sender string) func(*Config) {
		return func(c *Config) {
			e, _ := c.Reg.Lookup(sender)
			e.Role = "facility"
			c.Reg.Set(sender, e)
		}
	}, http.StatusForbidden},
}

// wantRequesterFault holds a leg answered for a sender the network cannot
// state: nothing reached the participant's system; the leg is this gateway's
// own fault (500), or refused 403 on per-leg authority; never stated as a
// sender that attests none.
func wantRequesterFault(t *testing.T, f requesterFault, status int, rec ExchangeRecord, calls int) {
	t.Helper()
	if calls != 0 {
		t.Fatalf("%s: %d calls reached the participant's system, want none", f.name, calls)
	}
	if status != f.status {
		t.Fatalf("%s: answer %d, want %d", f.name, status, f.status)
	}
	switch f.status {
	case http.StatusForbidden:
		if rec.Outcome != ExchangeRefused || rec.Rule != RefusalAuthority || rec.Status != http.StatusForbidden {
			t.Fatalf("%s: record %s %s/%s %d, want refused on authority 403", f.name, rec.Outcome, rec.RefusedBy, rec.Rule, rec.Status)
		}
	default:
		if rec.Outcome != ExchangeOther || rec.Rule != "" {
			t.Fatalf("%s: record %s %s/%s %d, want the gateway's own failure", f.name, rec.Outcome, rec.RefusedBy, rec.Rule, rec.Status)
		}
	}
}

// A provider's PAS Subscription interaction whose sender the payer's gateway
// cannot state reaches nothing of the payer's system, at every level: the
// gateway's own 500 for a provider dropped mid-leg, a 403 on authority for an
// entry of another role.
func TestPASSubscribe_ASenderTheNetworkCannotStateSendsNothing(t *testing.T) {
	for _, level := range allLevels {
		for _, f := range requesterFaults {
			for _, request := range []string{"GET Subscription/sub-1", "DELETE Subscription/sub-1", "POST Subscription"} {
				t.Run(level.String()+"/"+f.name+"/"+request, func(t *testing.T) {
					sys := newSubStore(t)
					p := newPASSubPayer(t, level, sys, nil, f.apply("provider-x"))
					sys.store["sub-1"] = pasStoredFor(t, p, "provider-x", pasSubscriptionJSON(nil))
					fr := subFrame{request: request}
					if request == "POST Subscription" {
						fr = pasCreateFrame(t, pasSubscriptionJSON(nil))
					}
					fr.leg = pastopic.SubscribeLeg
					a := p.subscribe(t, fr)
					wantRequesterFault(t, f, a.status, p.got.only(t), len(sys.calls()))
				})
			}
		}
	}
}

// The reverse direction holds the same rule: a payer's attachment-request
// Task, its read of that Task and its Subscription interaction, whose sender
// the provider's gateway cannot state, reach nothing of the provider's
// system, at every level; never a header that reads "attests none".
func TestCDex_ASenderTheNetworkCannotStateSendsNothing(t *testing.T) {
	for _, level := range allLevels {
		for _, f := range requesterFaults {
			t.Run(level.String()+"/"+f.name+"/attachment request", func(t *testing.T) {
				sys := newProviderTaskSystem(t, http.StatusCreated, []byte(`{"resourceType":"Task","id":"t-1","status":"requested","intent":"order"}`))
				p := configuredProvider(t, level, sys, f.apply("payer-x"))
				a := p.send(t, cdexRequestTask(t))
				wantRequesterFault(t, f, a.status, p.got.only(t), sys.calls())
			})
			t.Run(level.String()+"/"+f.name+"/Subscription read", func(t *testing.T) {
				sys := newSubStore(t)
				p := newSubProvider(t, level, sys, f.apply("payer-x"))
				sys.store["sub-1"] = p.storedFor(t, "payer-x", cdexSubscriptionJSON(nil))
				a := p.subscribe(t, subFrame{request: "GET Subscription/sub-1"})
				wantRequesterFault(t, f, a.status, p.got.only(t), len(sys.calls()))
			})
			t.Run(level.String()+"/"+f.name+"/Task read", func(t *testing.T) {
				// An answer, so a read that does reach the system ends.
				sys := newReadTaskSystem(t, readAnswer{status: http.StatusNotFound})
				p := newReadProvider(t, level, sys, nil, f.apply("payer-x"))
				a := p.read(t, legCDexTaskStatus, "Task/t-1", true, nil)
				wantRequesterFault(t, f, a.status, p.got.only(t), len(sys.calls()))
			})
		}
	}
}

// A PAS Subscription call the payer's system answers with a redirect to
// another origin (§7 row 7), at every level: a read is followed there with
// no header but Accept and the transport's own, so the provider's statement
// reaches no other origin; a delete is not sent there at all, and the leg is
// refused on routing, as a request other than a read is on every forward.
func TestPASSubscribe_ARedirectToAnotherOriginCarriesNoStatement(t *testing.T) {
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			var p *cdexRequestProvider
			// Another origin, over plain HTTP as the payer's system is here.
			other := &recordingOrigin{}
			other.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				other.mu.Lock()
				other.seen = append(other.seen, r.Header.Clone())
				other.mu.Unlock()
				w.Header().Set("Content-Type", "application/fhir+json")
				_, _ = w.Write(pasStoredFor(t, p, "provider-x", pasSubscriptionJSON(nil)))
			}))
			t.Cleanup(other.Close)
			sys := newSubStore(t)
			p = newPASSubPayer(t, level, sys, nil)
			sys.store["sub-1"] = pasStoredFor(t, p, "provider-x", pasSubscriptionJSON(nil))
			redirectMethod := ""
			sys.answer = func(r *http.Request) (readAnswer, bool) {
				if r.Method != redirectMethod {
					return readAnswer{}, false
				}
				return readAnswer{status: http.StatusTemporaryRedirect, header: map[string]string{"Location": other.URL + "/fhir/Subscription/sub-1"}}, true
			}

			redirectMethod = http.MethodGet
			p.subscribe(t, subFrame{request: "GET Subscription/sub-1", leg: pastopic.SubscribeLeg})
			calls, away := sys.calls(), other.requests()
			if len(calls) != 1 || !slices.Equal(calls[0].header.Values(RequesterHeader), []string{pasSubscribeRequester}) {
				t.Fatalf("the payer's system got %+v, want one read naming the provider", calls)
			}
			if len(away) != 1 {
				t.Fatalf("the other origin got %d requests, want the read's hop", len(away))
			}
			requireOnlyFreshReadHeaders(t, "the other origin", "application/fhir+json", away[0])

			redirectMethod = http.MethodDelete
			p.got.mu.Lock()
			p.got.recs = nil
			p.got.mu.Unlock()
			p.subscribe(t, subFrame{request: "DELETE Subscription/sub-1", leg: pastopic.SubscribeLeg})
			if away := other.requests(); len(away) != 1 {
				t.Fatalf("the delete was sent to the other origin (%d requests there)", len(away))
			}
			if rec := p.got.only(t); rec.Rule != RefusalRouting {
				t.Fatalf("the redirected delete recorded %s %s/%s %d, want refused on routing", rec.Outcome, rec.RefusedBy, rec.Rule, rec.Status)
			}
		})
	}
}

// Each of a provider's PAS claim legs ($submit, its update and $inquire)
// whose sender the payer's gateway cannot state reaches nothing of the
// payer's system, at every level (§7 rows 5 and 5b): the gateway's own 500
// for a provider dropped mid-leg, a 403 on authority for an entry of another
// role. The check is the inbound route's, made for every leg that states its
// requester; each leg has its own row, so none can lose it unseen.
func TestPASClaimLegs_ASenderTheNetworkCannotStateSendsNothing(t *testing.T) {
	legs := []struct {
		leg  string
		body func(t *testing.T) []byte
	}{
		{"pas-claim", func(t *testing.T) []byte { return originatorBuiltConformantBundle(t, "MBR-COVERED") }},
		{"pas-claim-update", func(t *testing.T) []byte { request, _ := updateBundle(t); return request }},
		{"pas-claim-inquire", func(t *testing.T) []byte { return inquiryBundle("MBR-COVERED", "", "TRN-1", "72148") }},
	}
	for _, level := range allLevels {
		for _, f := range requesterFaults {
			for _, l := range legs {
				t.Run(level.String()+"/"+f.name+"/"+l.leg, func(t *testing.T) {
					p, got := newRecordingLevelPayer(t, level)
					f.apply(p.requester.ID)(&p.g.cfg)
					ans := p.send(t, l.leg, "", l.body(t))
					wantRequesterFault(t, f, ans.status, got.only(t), int(p.partner.calls.Load()))
				})
			}
		}
	}
}

// A Claim.provider is read by structure, never by text. Named by an
// identifier alone it is not resolved, and raises no pas.requester-differs
// whatever NPI the identifier holds: unknown is not empty, and the gateway
// never matches the sender by an identifier's text. A reference to a
// resource the Claim contains (#<id>) is resolved like an entry of the
// Bundle: a contained Organization, or a contained PractitionerRole's
// organization (contained or an entry), raises the event where its NPI is
// not attested for the sender and none where it is. The control, an
// Organization entry whose NPI is not attested for the sender, raises it.
func TestPASRequester_TheProviderIsResolvedByStructureNeverByText(t *testing.T) {
	const (
		other    = `{"system":"http://hl7.org/fhir/sid/us-npi","value":"1111111111"}`
		attested = `{"system":"http://hl7.org/fhir/sid/us-npi","value":"` + pasProviderNPI + `"}`
	)
	org := func(id, npi string) string {
		return `{"resourceType":"Organization","id":"` + id + `","identifier":[` + npi + `]}`
	}
	role := func(organization string) string {
		return `{"resourceType":"PractitionerRole","id":"r1","organization":{"reference":"` + organization + `"}}`
	}
	bundle := func(provider string, contained []string, more ...string) []byte {
		entries := append([]string{`{"fullUrl":"http://ehr.example/fhir/Claim/c1","resource":{"resourceType":"Claim","id":"c1","provider":` + provider + `,"contained":[` + strings.Join(contained, ",") + `]}}`}, more...)
		return []byte(`{"resourceType":"Bundle","type":"collection","entry":[` + strings.Join(entries, ",") + `]}`)
	}
	entry := func(npi string) string {
		return `{"fullUrl":"http://ehr.example/fhir/Organization/o2","resource":` + org("o2", npi) + `}`
	}
	for _, c := range []struct {
		name   string
		raw    []byte
		raised bool
	}{
		{"an identifier alone, another NPI", bundle(`{"identifier":`+other+`}`, nil), false},
		{"an identifier alone, the attested NPI", bundle(`{"identifier":`+attested+`}`, nil), false},
		{"a contained Organization, another NPI", bundle(`{"reference":"#o1"}`, []string{org("o1", other)}), true},
		{"a contained Organization, the attested NPI", bundle(`{"reference":"#o1"}`, []string{org("o1", attested)}), false},
		{"a contained PractitionerRole's contained organization, another NPI", bundle(`{"reference":"#r1"}`, []string{role("#o1"), org("o1", other)}), true},
		{"a contained PractitionerRole's contained organization, the attested NPI", bundle(`{"reference":"#r1"}`, []string{role("#o1"), org("o1", attested)}), false},
		{"a contained PractitionerRole's organization entry, another NPI", bundle(`{"reference":"#r1"}`, []string{role("Organization/o2")}, entry(other)), true},
		{"a contained PractitionerRole's organization entry, the attested NPI", bundle(`{"reference":"#r1"}`, []string{role("Organization/o2")}, entry(attested)), false},
		{"a contained reference to no contained resource", bundle(`{"reference":"#o9"}`, []string{org("o1", other)}), false},
		{"an Organization entry, another NPI", bundle(`{"reference":"Organization/o2"}`, nil, entry(other)), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newLevelPayer(t, EnforcementNone)
			var raised []ObserverEvent
			p.g.cfg.Observer = func(e ObserverEvent) {
				if e.Kind == PASRequesterDiffersEvent {
					raised = append(raised, e)
				}
			}
			stated := requesterStatement{id: "provider-x", providerIDs: []shnsdk.ProviderIdentifier{{System: "http://hl7.org/fhir/sid/us-npi", Value: pasProviderNPI}}}
			ctx := context.WithValue(context.Background(), requesterStatementKey{}, stated)
			p.g.notePASRequester(ctx, c.raw, "corr-1", "pas-claim")
			if got := len(raised) == 1; got != c.raised || len(raised) > 1 {
				t.Fatalf("raised %d events, want raised=%v", len(raised), c.raised)
			}
		})
	}
}
