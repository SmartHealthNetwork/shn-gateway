//go:build !shn_coreonly

package engine

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// The provider's PAS ingress frames the media type the participant declared
// for its submission, update or inquiry, so the payer's gateway sends it on
// as a direct client's request would have stated it: its parameters and a
// plain application/json are kept. An undeclared or unusable one frames
// application/fhir+json, as the request has always been framed.
func TestPASIngressFramesTheDeclaredMediaType(t *testing.T) {
	const line = "2.2"
	cases := map[string]string{
		"application/fhir+json; fhirVersion=4.0; charset=utf-8": "application/fhir+json; fhirVersion=4.0; charset=utf-8",
		"application/json":      "application/json",
		"application/fhir+json": "application/fhir+json",
		"":                      "application/fhir+json",
		"text/plain":            "application/fhir+json",
	}
	for _, leg := range carriedAnswerLegsAt(line) {
		for declared, want := range cases {
			t.Run(leg.leg+"/"+declared, func(t *testing.T) {
				env := newInProcessExchange(t)
				atPASLineFor(t, line)(env.originator)
				env.payerReturns(LegResult{Response: testResponse(leg.answer(t))})
				body := leg.body(t)
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, leg.path, strings.NewReader(body))
				if declared != "" {
					req.Header.Set("Content-Type", declared)
				}
				env.originator.ingressRoute(leg.route)(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("answer %d %s", rec.Code, rec.Body)
				}
				hdr, sent, err := shnsdk.DecodeHTTPFrame(env.lastRequestPayload())
				if err != nil {
					t.Fatal(err)
				}
				if got := hdr.Headers["Content-Type"]; got != want {
					t.Fatalf("framed Content-Type %q, want %q", got, want)
				}
				if string(sent) != body {
					t.Fatalf("the request crossed the network as %s, want it as sent", sent)
				}
			})
		}
	}
}

// A module ingress client's PAS submission or inquiry is the gateway's own
// message, sealed as application/fhir+json: it is framed as that, whatever
// type the client declared, and the module's bytes cross unchanged. The same
// request from the participant's own system, through the same authenticated
// ingress, is framed with the type it declared.
func TestPASIngressFramesAModuleClientsRequestAsTheGatewaysOwn(t *testing.T) {
	t.Parallel()
	const declared = "application/json; charset=utf-8"
	for _, c := range moduleLegCases() {
		if c.route != RoutePAS && c.route != RoutePASInquire {
			continue
		}
		for _, client := range []struct {
			id, builder, want string
		}{
			{moduleClientID, c.builder, "application/fhir+json"},
			{nativeClientID, "", declared},
		} {
			t.Run(c.name+"/"+client.id, func(t *testing.T) {
				ex := c.exchange(t)
				atPASLineFor(t, "2.2")(ex.originator)
				env := moduleClientEnvOn(t, ex, EnforcementNone)
				env.payerReturns(LegResult{Response: testResponse(c.answer(t))})
				req := c.request(t)
				req.Header.Set("Content-Type", declared)
				body := readBody(t, req)
				rec := env.call(c.route, env.as(t, req, client.id, client.builder, false))
				if env.routeHitCount() != 1 {
					t.Fatalf("answer %d %s: network hits %d, want the request sent once", rec.Code, rec.Body, env.routeHitCount())
				}
				hdr, sent, err := shnsdk.DecodeHTTPFrame(env.lastRequestPayload())
				if err != nil {
					t.Fatal(err)
				}
				if got := hdr.Headers["Content-Type"]; got != client.want {
					t.Fatalf("framed Content-Type %q, want %q", got, client.want)
				}
				if !bytes.Equal(sent, body) {
					t.Fatalf("the request crossed the network as %s, want it as sent", sent)
				}
			})
		}
	}
}

// The payer's half: a PAS submission or inquiry whose frame declares a media
// type reaches the payer's system with it as Content-Type, and the Accept a
// direct client of that type sends.
func TestNativePASSendsTheFramedMediaType(t *testing.T) {
	declared := "application/json; charset=utf-8"
	for _, c := range []struct {
		leg  string
		body func(*testing.T) []byte
	}{
		{"pas-claim", func(t *testing.T) []byte { return originatorBuiltConformantBundle(t, "MBR-COVERED") }},
		{"pas-claim-inquire", func(t *testing.T) []byte { return []byte(levelInquiry(t, "MBR-COVERED", "MBR-COVERED")) }},
	} {
		t.Run(c.leg, func(t *testing.T) {
			var got http.Header
			answer := fixturePASResponse(t, approvedClaimResponse(nil), true)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.Header.Clone()
				w.Header().Set("Content-Type", mediaFHIRJSON)
				_, _ = w.Write(answer)
			}))
			t.Cleanup(srv.Close)
			n := NewNativeResponder(srv.Client(), srv.URL, fixedClock, WithCRDService("shn-order-select"), WithPASStore(newCensusSoR()))
			if _, err := n.Handle(withRequestMediaType(context.Background(), declared), c.leg, "corr-media", "PCI-1", c.body(t)); err != nil {
				t.Fatal(err)
			}
			if got == nil {
				t.Fatal("the payer's system was not called")
			}
			if ct, acc := got.Get("Content-Type"), got.Get("Accept"); ct != declared || acc != mediaJSON {
				t.Fatalf("PAS sent Content-Type %q Accept %q, want %q and %q", ct, acc, declared, mediaJSON)
			}
		})
	}
}

// The payer's gateway's real inbound handler accepts a PAS submission or
// inquiry whose request frame declares a participant's media type, and its
// system receives that type. A frame stating application/fhir+json, as every
// earlier provider's gateway framed it, is sent as it always was.
func TestPayerInboundSendsAPASRequestsFramedMediaTypeOn(t *testing.T) {
	t.Parallel()
	for _, leg := range []struct {
		leg, path string
		body      func(*testing.T) []byte
	}{
		{"pas-claim", pasSubmitPath, func(t *testing.T) []byte { return originatorBuiltConformantBundle(t, "MBR-COVERED") }},
		{"pas-claim-inquire", pasInquirePath, func(*testing.T) []byte { return inquiryBundle("MBR-COVERED", "", "TRN-1", "72148") }},
	} {
		for framed, wantAccept := range map[string]string{
			"application/fhir+json; fhirVersion=4.0": "application/fhir+json; fhirVersion=4.0",
			"application/json":                       mediaJSON,
			mediaFHIRJSON:                            mediaFHIRJSON,
		} {
			t.Run(leg.leg+"/"+framed, func(t *testing.T) {
				p := newLevelPayer(t, EnforcementNone)
				got := p.sendFramed(t, leg.leg, map[string]string{"Content-Type": framed}, leg.body(t), p.pci)
				if got.status != http.StatusOK {
					t.Fatalf("answer %d %s", got.status, got.body)
				}
				if p.partner.lastPath != leg.path {
					t.Fatalf("the payer's system was called at %q, want %q", p.partner.lastPath, leg.path)
				}
				if ct, acc := p.partner.lastHeader.Get("Content-Type"), p.partner.lastHeader.Get("Accept"); ct != framed || acc != wantAccept {
					t.Fatalf("payer received Content-Type %q Accept %q, want %q and %q", ct, acc, framed, wantAccept)
				}
			})
		}
	}
}
