//go:build !shn_coreonly

// gateway/engine/relay_inbound_test.go
package engine

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
)

// inboundTestRequester bundles the requester holder id (respondLegError's `requester`
// arg — a plain string, matching the real inbound-handler call sites, e.g.
// workstream_pa_crd_inbound.go's env.Metadata.Sender) with the X25519 key pair the test needs to
// Open the sealed response leg. A real peer Registry carries only PUBLIC keys
// (EncPub); the requester's PRIVATE key is kept here, out-of-band, purely so the
// test can decrypt what buildResponseLeg sealed TO it.
type inboundTestRequester struct {
	ID      string
	EncPub  *[32]byte
	EncPriv *[32]byte
}

// inboundAuthzStub is a minimal fake Authorization Framework for the respondLegError
// harness. respondLegError (via buildResponseLeg -> g.authorizeLeg) calls ONLY
// .../authorize to mint the response-leg token; it never calls the Hub /route (that
// round trip belongs to the ORIGINATOR's roundTripInner, not the payer's inbound
// response path) — so, unlike twoPayerSubstrate (payerrouting_test.go), this stub
// needs no /route branch. Lifted from twoPayerSubstrate.handleAuthorize.
type inboundAuthzStub struct {
	authzPriv ed25519.PrivateKey
	clock     func() time.Time
	// holder is the answering holder the minted token names; "payer" when
	// unset, the recipient every payer-side suite builds.
	holder string
	// involvement, when set, has a minted token carry the involvement it was
	// requested with, as the real Framework's does, so an involved list's
	// entries verify; unset, it carries none.
	involvement bool
}

func (s *inboundAuthzStub) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.HasSuffix(req.URL.Path, "/authorize") {
		return errResp("inboundAuthzStub: unexpected call to " + req.URL.Path), nil
	}
	body, _ := io.ReadAll(req.Body)
	var authReq struct {
		Frame         string `json:"frame"`
		Operation     string `json:"operation"`
		SubjectPCI    string `json:"subjectPCI"`
		CorrelationID string `json:"correlationId"`
		PayloadHash   string `json:"payloadHash"`
		Involvement   string `json:"involvement"`
	}
	_ = json.Unmarshal(body, &authReq)
	holder := s.holder
	if holder == "" {
		holder = "payer"
	}
	tok := shnsdk.Token{
		Operation:     authReq.Operation,
		Scope:         "crd-context",
		Subject:       authReq.SubjectPCI,
		Frame:         authReq.Frame,
		Holder:        holder,
		CorrelationID: authReq.CorrelationID,
		Expiry:        s.clock().Add(time.Hour),
		PayloadHash:   authReq.PayloadHash,
	}
	if s.involvement {
		tok.Involvement = authReq.Involvement
	}
	tok = signTestToken(tok, s.authzPriv)
	b, _ := json.Marshal(map[string]any{"token": tok})
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader(b)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}, nil
}

// newInboundTestGateway builds a hermetic PAYER Gateway wired to a fake Authorization
// Framework (inboundAuthzStub) and a Registry carrying one requester holder
// ("requester", role provider) — everything respondLegError's buildResponseLeg call
// needs to mint a token and seal a response leg to that requester. When frameCapable
// is true the requester's registry entry advertises MessageFrames:["v1"] (the
// negotiation switch): the responder frames its answers only to a
// peer that declared it can decode; a non-capable requester gets the pre-v0.27.0 bare
// contract. Returns the gateway plus the requester's id + key pair (the test needs the
// private half to Open the seal — a real Registry never carries it).
func newInboundTestGateway(t *testing.T, frameCapable bool) (*Gateway, inboundTestRequester) {
	t.Helper()
	authzPub, authzPriv := genED25519(t)
	_, paySignPriv := genED25519(t)
	payEncPub, payEncPriv := genKeyPair(t)
	reqEncPub, reqEncPriv := genKeyPair(t)
	reqSignPub, _ := genED25519(t)

	clock := func() time.Time { return time.Unix(1700000000, 0).UTC() }

	reg := shnsdk.NewRegistry()
	reqEntry := shnsdk.RegistryEntry{ID: "requester", Role: "provider", EncPub: reqEncPub, SignPub: reqSignPub}
	if frameCapable {
		reqEntry.MessageFrames = shnsdk.SupportedMessageFrames()
	}
	reg.Set("requester", reqEntry)

	sor := newCensusSoR()
	gw := mustNew(t, Config{
		Role:            "payer",
		HolderID:        "payer",
		Identity:        shnsdk.Identity{HolderID: "payer", SignPriv: paySignPriv, EncPub: payEncPub, EncPriv: payEncPriv},
		AuthzURL:        "http://stub.test",
		AuthzPub:        authzPub,
		HubTransportPub: authzPub, // payer role requires a non-empty HubTransportPub (hop-auth); unused by respondLegError
		Reg:             reg,
		Validator:       shnsdk.NewFakeValidator(),
		SoR:             sor,
		Store:           sor,
		Responder:       unusedResponder{}, // payer role requires a content occupant; this suite drives none
		Clock:           clock,
		Client:          &http.Client{Transport: &inboundAuthzStub{authzPriv: authzPriv, clock: clock}},
	})
	return gw, inboundTestRequester{ID: "requester", EncPub: reqEncPub, EncPriv: reqEncPriv}
}

// newSignedInboundRequest returns a bare inbound request carrying a background
// context. g.authorizeLeg (respondLegError's only outbound call, via buildResponseLeg)
// reads ONLY r.Context() off the request — it mints a FRESH holder assertion itself
// and never reads any inbound token/header off r — so no signing is needed here; the
// name matches the shape of the real inbound-handler call sites (an *http.Request
// already past the Hub's per-hop verification).
func newSignedInboundRequest(t *testing.T, g *Gateway, requester string) *http.Request {
	t.Helper()
	return httptest.NewRequest(http.MethodPost, "/", nil).WithContext(context.Background())
}

// openResponseLeg decodes the sealed response-leg envelope a handler wrote to the
// ResponseRecorder body and Opens it with the requester's key pair (Open needs only
// the RECIPIENT's own X25519 pair — box.OpenAnonymous — never the sender's key, since
// Seal uses an anonymous sealed box). It returns the RAW sealed payload — a v1 message
// frame for a capable requester, a bare application body for a legacy one.
func openResponseLeg(t *testing.T, requester inboundTestRequester, body []byte) []byte {
	t.Helper()
	env, err := shnsdk.DecodeEnvelope(body)
	if err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	payload, err := shnsdk.Open(env, requester.EncPub, requester.EncPriv)
	if err != nil {
		t.Fatalf("open envelope: %v", err)
	}
	return payload
}

// TestRespondLegErrorFramesForCapableRequester (new↔new): a responder's application
// NON-2xx answer to a frame-capable requester is sealed as a v1 message frame carrying
// the app status, relayed 200-to-Hub. The sealed payload decodes (shnsdk.DecodeHTTPFrame)
// to the verbatim app status + body.
func TestRespondLegErrorFramesForCapableRequester(t *testing.T) {
	g, requester := newInboundTestGateway(t, true)
	oo := []byte(`{"resourceType":"OperationOutcome","issue":[{"severity":"error"}]}`)
	rec := httptest.NewRecorder()
	r := newSignedInboundRequest(t, g, requester.ID)
	g.respondLegError(rec, r, "payer-coverage", "crd-cards", "crd-order-select",
		"corr-1", LegResult{Status: 422, Response: testResponse(oo)}, "pci-1", requester.ID, "", "")
	if rec.Code != 200 {
		t.Fatalf("to-Hub status = %d, want 200 (framed app answer is 200-to-Hub)", rec.Code)
	}
	payload := openResponseLeg(t, requester, rec.Body.Bytes())
	if !shnsdk.IsFramed(payload) {
		t.Fatalf("capable requester: response payload is not a v1 frame: %q", payload)
	}
	hdr, body, err := shnsdk.DecodeHTTPFrame(payload)
	if err != nil {
		t.Fatalf("decode frame: %v", err)
	}
	if hdr.Status != 422 || string(body) != string(oo) {
		t.Fatalf("framed answer = %d/%s, want 422 + OperationOutcome verbatim", hdr.Status, body)
	}
	if hdr.Headers["Content-Type"] != "application/fhir+json" {
		t.Fatalf("framed Content-Type = %q, want application/fhir+json", hdr.Headers["Content-Type"])
	}
}

// TestRespondLegErrorConnectorMisuse2xxRoutesToSuccess: a LegResult with a 2xx Status
// handed to respondLegError is connector misuse (a success belongs on the success seal).
// The guard reroutes it through respondLeg, so a capable requester gets a framed 200
// SUCCESS carrying the body verbatim — never a framed error (a 2xx would be nonsensical
// as an *AppAnswerError/*RelayError), and never bare.
func TestRespondLegErrorConnectorMisuse2xxRoutesToSuccess(t *testing.T) {
	g, requester := newInboundTestGateway(t, true)
	fhir := []byte(`{"resourceType":"ClaimResponse","status":"active"}`)
	rec := httptest.NewRecorder()
	r := newSignedInboundRequest(t, g, requester.ID)
	g.respondLegError(rec, r, "payer-coverage", "crd-cards", "crd-order-select",
		"corr-1", LegResult{Status: 200, Response: testResponse(fhir)}, "pci-1", requester.ID, "", "")
	if rec.Code != 200 {
		t.Fatalf("to-Hub status = %d, want 200", rec.Code)
	}
	payload := openResponseLeg(t, requester, rec.Body.Bytes())
	if !shnsdk.IsFramed(payload) {
		t.Fatalf("capable requester: 2xx-misuse payload must be a framed success, got bare: %q", payload)
	}
	hdr, body, err := shnsdk.DecodeHTTPFrame(payload)
	if err != nil {
		t.Fatalf("decode frame: %v", err)
	}
	if hdr.Status != 200 || string(body) != string(fhir) {
		t.Fatalf("2xx-misuse framed = %d/%s, want a 200 success carrying the body verbatim", hdr.Status, body)
	}
	if hdr.Headers["Content-Type"] != "application/fhir+json" {
		t.Fatalf("2xx-misuse Content-Type = %q, want application/fhir+json (success seal)", hdr.Headers["Content-Type"])
	}
}

// TestRespondLegErrorFramesSynthesizedErrorForCapableRequester: a NON-2xx answer with an
// EMPTY Response (the shape most internal-rejection call sites carry — a DTR 400
// "unknown questionnaire canonical", say, that sets only Message) frames a
// synthesized {"error": Message} body as application/json, not an empty one.
func TestRespondLegErrorFramesSynthesizedErrorForCapableRequester(t *testing.T) {
	g, requester := newInboundTestGateway(t, true)
	msg := "unknown questionnaire canonical"
	rec := httptest.NewRecorder()
	r := newSignedInboundRequest(t, g, requester.ID)
	g.respondLegError(rec, r, "payer-coverage", "crd-cards", "crd-order-select",
		"corr-1", LegResult{Status: 409, Message: msg}, "pci-1", requester.ID, "", "")
	if rec.Code != 200 {
		t.Fatalf("to-Hub status = %d, want 200 (framed app answer is 200-to-Hub)", rec.Code)
	}
	hdr, body, err := shnsdk.DecodeHTTPFrame(openResponseLeg(t, requester, rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode frame: %v", err)
	}
	if hdr.Status != 409 {
		t.Fatalf("framed status = %d, want 409", hdr.Status)
	}
	if hdr.Headers["Content-Type"] != "application/json" {
		t.Fatalf("synthesized-body Content-Type = %q, want application/json", hdr.Headers["Content-Type"])
	}
	var synth map[string]string
	if err := json.Unmarshal(body, &synth); err != nil {
		t.Fatalf("synthesized body not valid JSON: %v (%s)", err, body)
	}
	if synth["error"] != msg {
		t.Fatalf("synthesized body error = %q, want %q", synth["error"], msg)
	}
}

// TestRespondLegErrorBareForLegacyRequester (new↔legacy): a NON-2xx answer to a
// non-capable requester keeps the pre-v0.27.0 contract — a BARE non-2xx {"error": msg}
// writeJSON (which the payload-blind Hub reports as its generic mechanical 502). Byte-
// identical to the legacy shape: HTTP status == result.Status, body == {"error": msg}.
func TestRespondLegErrorBareForLegacyRequester(t *testing.T) {
	g, requester := newInboundTestGateway(t, false)
	msg := "upstream payer PAS submit returned 502 Bad Gateway"
	rec := httptest.NewRecorder()
	r := newSignedInboundRequest(t, g, requester.ID)
	g.respondLegError(rec, r, "payer-coverage", "crd-cards", "crd-order-select",
		"corr-1", LegResult{Status: 502, Message: msg}, "pci-1", requester.ID, "", "")
	if rec.Code != 502 {
		t.Fatalf("legacy requester: to-Hub status = %d, want 502 (bare non-2xx)", rec.Code)
	}
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("legacy body not valid JSON: %v (%s)", err, rec.Body.String())
	}
	if len(got) != 1 || got["error"] != msg {
		t.Fatalf("legacy body = %v, want exactly {\"error\": %q}", got, msg)
	}
}

// TestRespondLegErrorLegacyRequesterNeverGetsParticipantBytes: a participant's
// application error is never written bare to a requester that negotiated no
// frame, since a bare answer reaches the payload-blind Hub unsealed. The
// requester gets the status and the gateway's own refusal instead, whatever
// the participant's body; an error payload the table does not admit is still
// a local fault.
func TestRespondLegErrorLegacyRequesterNeverGetsParticipantBytes(t *testing.T) {
	const marker = "member-000-SYNTHETIC"
	for _, row := range []struct {
		name string
		body string
		ct   string
	}{
		{"FHIR error", `{"resourceType":"OperationOutcome","issue":[{"severity":"error","code":"invalid","diagnostics":"` + marker + `"}]}`, "application/fhir+json"},
		{"untyped error", `{"message":"` + marker + `"}`, ""},
		{"empty error", "", "text/plain"},
	} {
		t.Run(row.name, func(t *testing.T) {
			g, requester := newInboundTestGateway(t, false)
			rec := httptest.NewRecorder()
			p := relay.Exact(relay.NewBody([]byte(row.body), relay.OriginUpstreamResponse), row.ct)
			g.respondLegError(rec, newSignedInboundRequest(t, g, requester.ID), "payer-coverage", "pas-response", "pas-claim",
				"corr-1", LegResult{Status: http.StatusUnprocessableEntity, Response: p}, "pci-1", requester.ID, "", "")
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("to-Hub status = %d, want 422 (bare non-2xx)", rec.Code)
			}
			if strings.Contains(rec.Body.String(), marker) {
				t.Fatalf("the participant's bytes reached the Hub unsealed: %s", rec.Body.String())
			}
			// The gateway's refusal, in the leg's answer envelope (an
			// OperationOutcome on pas-claim).
			msg, echoed := gatewayRefusal(t, "pas-claim", rec.Header().Get("Content-Type"), rec.Body.Bytes())
			if want := "pas-claim: recipient answered 422; its answer is carried only in a message frame"; msg != want || len(echoed) != 0 {
				t.Fatalf("legacy body = %s, want exactly the refusal %q", rec.Body.Bytes(), want)
			}
		})
	}
	t.Run("a payload the table does not admit", func(t *testing.T) {
		g, requester := newInboundTestGateway(t, false)
		rec := httptest.NewRecorder()
		p, err := relay.Authored(relay.BuilderCDexFulfillment, []byte(`{"error":"x"}`), "application/json")
		if err != nil {
			t.Fatal(err)
		}
		g.respondLegError(rec, newSignedInboundRequest(t, g, requester.ID), "payer-coverage", "crd-cards", "crd-order-select",
			"corr-1", LegResult{Status: http.StatusUnprocessableEntity, Response: p}, "pci-1", requester.ID, "", "")
		assertLocalFault(t, rec)
	})
}

// TestRespondLegErrorNeverEmptyMessage_Framed is the fail-closed guard's pin, frame-capable
// side: a connector/responder answering non-2xx
// with an EMPTY Message and no Response -- a loopback payer answering from its own
// process does exactly this on every one of its rejection paths (a truly empty body); this is
// the class the observed `pas-submit: ... 422: {"error":""}` belongs to -- must NOT
// synthesize a bare `{"error":""}`. legibleLegErrorMessage's fallback names the leg
// (txType) and status instead.
func TestRespondLegErrorNeverEmptyMessage_Framed(t *testing.T) {
	g, requester := newInboundTestGateway(t, true)
	rec := httptest.NewRecorder()
	r := newSignedInboundRequest(t, g, requester.ID)
	g.respondLegError(rec, r, "payer-coverage", "pas-response", "pas-claim",
		"corr-1", LegResult{Status: 422}, "pci-1", requester.ID, "", "")
	if rec.Code != 200 {
		t.Fatalf("to-Hub status = %d, want 200 (framed app answer is 200-to-Hub)", rec.Code)
	}
	hdr, body, err := shnsdk.DecodeHTTPFrame(openResponseLeg(t, requester, rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode frame: %v", err)
	}
	if hdr.Status != 422 {
		t.Fatalf("framed status = %d, want 422", hdr.Status)
	}
	synth, _ := gatewayRefusal(t, "pas-claim", hdr.Headers["Content-Type"], body)
	if synth == "" {
		t.Fatalf("synthesized body error is EMPTY -- the exact smoke-caught defect; body=%s", body)
	}
	if !strings.Contains(synth, "pas-claim") || !strings.Contains(synth, "422") {
		t.Fatalf("synthesized body error = %q, want it to name the leg (pas-claim) and status (422)", synth)
	}
}

// TestRespondLegErrorNeverEmptyMessage_Legacy is the same guard's pin, legacy-requester
// side (the bare non-2xx contract) -- same empty-Message input, same non-empty/legible
// requirement on the bare {"error": ...} body.
func TestRespondLegErrorNeverEmptyMessage_Legacy(t *testing.T) {
	g, requester := newInboundTestGateway(t, false)
	rec := httptest.NewRecorder()
	r := newSignedInboundRequest(t, g, requester.ID)
	g.respondLegError(rec, r, "payer-coverage", "pas-response", "pas-claim",
		"corr-1", LegResult{Status: 422}, "pci-1", requester.ID, "", "")
	if rec.Code != 422 {
		t.Fatalf("legacy requester: to-Hub status = %d, want 422 (bare non-2xx)", rec.Code)
	}
	got, _ := gatewayRefusal(t, "pas-claim", rec.Header().Get("Content-Type"), rec.Body.Bytes())
	if got == "" {
		t.Fatalf("legacy body error is EMPTY -- the exact smoke-caught defect; body=%s", rec.Body.String())
	}
	if !strings.Contains(got, "pas-claim") || !strings.Contains(got, "422") {
		t.Fatalf("legacy body error = %q, want it to name the leg (pas-claim) and status (422)", got)
	}
}

// TestRespondLegFramesSuccessForCapableRequester (success framing): a 2xx answer to a
// frame-capable requester is sealed as a v1 frame(200, application/fhir+json, body).
func TestRespondLegFramesSuccessForCapableRequester(t *testing.T) {
	g, requester := newInboundTestGateway(t, true)
	fhir := []byte(`{"resourceType":"ClaimResponse","status":"active"}`)
	rec := httptest.NewRecorder()
	r := newSignedInboundRequest(t, g, requester.ID)
	g.respondLeg(rec, r, "payer-coverage", "crd-cards", "crd-order-select",
		"corr-1", testResponse(fhir), builtAnswer, "pci-1", requester.ID, "", "")
	if rec.Code != 200 {
		t.Fatalf("to-Hub status = %d, want 200", rec.Code)
	}
	payload := openResponseLeg(t, requester, rec.Body.Bytes())
	if !shnsdk.IsFramed(payload) {
		t.Fatalf("capable requester: success payload is not a v1 frame: %q", payload)
	}
	hdr, body, err := shnsdk.DecodeHTTPFrame(payload)
	if err != nil {
		t.Fatalf("decode frame: %v", err)
	}
	if hdr.Status != 200 || string(body) != string(fhir) {
		t.Fatalf("framed success = %d/%s, want 200 + FHIR verbatim", hdr.Status, body)
	}
}

// TestRespondLegBareSuccessForLegacyRequester (success framing): a 2xx answer to a
// non-capable requester stays BARE (the pre-v0.27.0 contract) — the sealed payload is
// the FHIR body itself, NOT a frame.
func TestRespondLegBareSuccessForLegacyRequester(t *testing.T) {
	g, requester := newInboundTestGateway(t, false)
	fhir := []byte(`{"resourceType":"ClaimResponse","status":"active"}`)
	rec := httptest.NewRecorder()
	r := newSignedInboundRequest(t, g, requester.ID)
	g.respondLeg(rec, r, "payer-coverage", "crd-cards", "crd-order-select",
		"corr-1", testResponse(fhir), builtAnswer, "pci-1", requester.ID, "", "")
	if rec.Code != 200 {
		t.Fatalf("to-Hub status = %d, want 200", rec.Code)
	}
	payload := openResponseLeg(t, requester, rec.Body.Bytes())
	if shnsdk.IsFramed(payload) {
		t.Fatalf("legacy requester: success payload must be bare, got a frame")
	}
	if string(payload) != string(fhir) {
		t.Fatalf("legacy success payload = %s, want bare FHIR verbatim", payload)
	}
}

// mustToken is the test-side shorthand for g.contractTokenForLeg, failing the test
// on the ok-guard error (an unknown legType) rather than swallowing it.
func mustToken(t *testing.T, g *Gateway, legType, builtToken string) string {
	t.Helper()
	tok, err := g.contractTokenForLeg(legType, builtToken)
	if err != nil {
		t.Fatalf("contractTokenForLeg(%q): %v", legType, err)
	}
	return tok
}

// TestFramePayloadStampsContractVersion: a framed success answer to a
// v1-negotiated requester carries the contractVersion header — the token of
// the line this build actually produced (content-descriptive).
// Legacy requesters stay bare; version-neutral legs stay unstamped.
func TestFramePayloadStampsContractVersion(t *testing.T) {
	reg := shnsdk.NewRegistry()
	reg.Set("prov-1", shnsdk.RegistryEntry{ID: "prov-1", Role: "provider", MessageFrames: shnsdk.SupportedMessageFrames()})
	reg.Set("legacy-prov", shnsdk.RegistryEntry{ID: "legacy-prov", Role: "provider"})
	g := &Gateway{cfg: Config{Reg: reg}}

	framed := frameForTest(g, "prov-1", mustToken(t, g, "pas-claim", ""))
	hdr, _, err := shnsdk.DecodeHTTPFrame(framed)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if hdr.Headers[shnsdk.FrameHeaderContractVersion] != "pa.pas@2.0" {
		t.Fatalf("stamp = %q, want pa.pas@2.0", hdr.Headers[shnsdk.FrameHeaderContractVersion])
	}

	// Version-neutral leg: framed but unstamped.
	neutral := frameForTest(g, "prov-1", mustToken(t, g, "federated-query", ""))
	nh, _, _ := shnsdk.DecodeHTTPFrame(neutral)
	if _, has := nh.Headers[shnsdk.FrameHeaderContractVersion]; has {
		t.Fatal("version-neutral leg must not be stamped")
	}

	// Legacy (non-negotiated) requester: bare payload, byte-unchanged.
	bare := frameForTest(g, "legacy-prov", mustToken(t, g, "pas-claim", ""))
	if shnsdk.IsFramed(bare) {
		t.Fatal("legacy requester must stay bare")
	}
}

// TestPASNativeSuccessFramedForCapableRequester drives the conformant PAS submit
// handler (handlePASNativeInbound) — whose response leg is built at the direct
// buildResponseLeg site (workstream_pa_pas_inbound.go:277) — end to end for a frame-capable
// requester, and proves that direct site frames too: the sealed response leg decodes
// to frame(200, application/fhir+json, ClaimResponse) — stamped pa.pas@2.0 (this
// build's own native line), the content-descriptive frame stamp.
func TestPASNativeSuccessFramedForCapableRequester(t *testing.T) {
	g, requester := newInboundTestGateway(t, true)
	pci, _, ok := g.cfg.SoR.ResolvePatient("MBR-COVERED")
	if !ok {
		t.Fatal("MBR-COVERED not resolvable in censusSoR")
	}
	bundle := conformantPASBundleWithQR(t, "MBR-COVERED")
	// The subject is the FRAMING of a payer answer, so any real occupant will do.
	g.cfg.Responder = approvingPASResponder{clock: g.cfg.Clock}

	env, err := shnsdk.Seal(shnsdk.Metadata{
		Sender:          requester.ID,
		Recipient:       "payer",
		TransactionType: "pas-claim",
		AuthorityFrame:  "payer-coverage",
		Timestamp:       g.cfg.Clock().Format(time.RFC3339),
		CorrelationID:   "corr-pas-1",
	}, bundle, g.cfg.Identity.EncPub)
	if err != nil {
		t.Fatalf("seal inbound PAS envelope: %v", err)
	}
	tok := shnsdk.Token{Operation: "pas-submit", Subject: pci, CorrelationID: "corr-pas-1"}

	rec := httptest.NewRecorder()
	r := newSignedInboundRequest(t, g, requester.ID)
	g.handlePASNativeInbound(rec, r, env, tok, bundle, "pa.pas@2.0")
	if rec.Code != 200 {
		t.Fatalf("to-Hub status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	payload := openResponseLeg(t, requester, rec.Body.Bytes())
	if !shnsdk.IsFramed(payload) {
		t.Fatalf("capable requester: PAS response payload is not a v1 frame: %q", payload)
	}
	hdr, body, err := shnsdk.DecodeHTTPFrame(payload)
	if err != nil {
		t.Fatalf("decode frame: %v", err)
	}
	if hdr.Status != 200 || hdr.Headers["Content-Type"] != "application/fhir+json" {
		t.Fatalf("framed PAS answer = %d/%q, want 200 + application/fhir+json", hdr.Status, hdr.Headers["Content-Type"])
	}
	if hdr.Headers[shnsdk.FrameHeaderContractVersion] != "pa.pas@2.0" {
		t.Fatalf("framed PAS stamp = %q, want pa.pas@2.0", hdr.Headers[shnsdk.FrameHeaderContractVersion])
	}
	if parsed, perr := shnsdk.ParseClaimResponse(body); perr != nil || parsed.Outcome != "approved" {
		t.Fatalf("framed PAS body not an approved ClaimResponse: %+v err=%v", parsed, perr)
	}
}

// frameForTest frames a 200 answer as a recipient's gateway does.
func frameForTest(g *Gateway, requester, contractToken string) []byte {
	out, _, _, _, _ := g.frameAnswer(requester, builtAnswer, "application/fhir+json", contractToken, []byte(`{}`))
	return out
}

// A payer's gateway frames its system's own error answer with the headers it
// gave, as it frames a 2xx: a 429's or a 503's Retry-After, and a 4xx's ETag
// and Last-Modified. A refusal this gateway writes states none of the
// payer's, whatever its result names. A value the frame cannot carry is left
// out, and the answer goes through with the rest.
func TestRespondLegError_FramesTheParticipantsErrorHeaders(t *testing.T) {
	outcome := []byte(`{"resourceType":"OperationOutcome","issue":[{"severity":"error","code":"throttled"}]}`)
	refusal, err := relay.Authored(relay.BuilderGatewayRefusal, outcome, "application/fhir+json")
	if err != nil {
		t.Fatal(err)
	}
	retry := map[string]string{shnsdk.FrameHeaderRetryAfter: "120"}
	for _, row := range []struct {
		name string
		r    LegResult
		want map[string]string // the frame's headers besides Content-Type; nil is none
	}{
		{"the payer's 429", LegResult{Status: http.StatusTooManyRequests, Response: relayedResponse(outcome), AnswerHeaders: retry}, retry},
		{"the payer's 503, a date", LegResult{Status: http.StatusServiceUnavailable, Response: relayedResponse(outcome),
			AnswerHeaders: map[string]string{shnsdk.FrameHeaderRetryAfter: "Sat, 31 Oct 2026 21:00:00 GMT"}},
			map[string]string{shnsdk.FrameHeaderRetryAfter: "Sat, 31 Oct 2026 21:00:00 GMT"}},
		{"the payer's 412", LegResult{Status: http.StatusPreconditionFailed, Response: relayedResponse(outcome),
			AnswerHeaders: map[string]string{shnsdk.FrameHeaderETag: `"v2"`, shnsdk.FrameHeaderLastModified: "Sat, 31 Oct 2026 21:00:00 GMT"}},
			map[string]string{shnsdk.FrameHeaderETag: `"v2"`, shnsdk.FrameHeaderLastModified: "Sat, 31 Oct 2026 21:00:00 GMT"}},
		{"the payer's 503, a value no frame carries", LegResult{Status: http.StatusServiceUnavailable, Response: relayedResponse(outcome),
			AnswerHeaders: map[string]string{shnsdk.FrameHeaderETag: "a\x01b", shnsdk.FrameHeaderRetryAfter: "120"}}, retry},
		{"the payer's 503, a value over the frame's header limit", LegResult{Status: http.StatusServiceUnavailable, Response: relayedResponse(outcome),
			AnswerHeaders: map[string]string{shnsdk.FrameHeaderETag: strings.Repeat("a", 70<<10), shnsdk.FrameHeaderRetryAfter: "120"}}, retry},
		{"the payer's 500, none given", LegResult{Status: http.StatusInternalServerError, Response: relayedResponse(outcome)}, nil},
		{"this gateway's refusal", LegResult{Status: http.StatusServiceUnavailable, Message: "not now", AnswerHeaders: retry}, nil},
		{"this gateway's refusal with a body", LegResult{Status: http.StatusServiceUnavailable, Response: refusal, AnswerHeaders: retry}, nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			g, requester := newInboundTestGateway(t, true)
			rec := httptest.NewRecorder()
			g.respondLegError(rec, newSignedInboundRequest(t, g, requester.ID), "payer-coverage", "pas-response", "pas-claim",
				"corr-1", row.r, "pci-1", requester.ID, "", "")
			hdr, got, err := shnsdk.DecodeHTTPFrame(openResponseLeg(t, requester, rec.Body.Bytes()))
			if err != nil {
				t.Fatalf("decode frame: %v", err)
			}
			if hdr.Status != row.r.Status {
				t.Fatalf("framed %d, want %d", hdr.Status, row.r.Status)
			}
			if row.r.Response.Ownership() == relay.OwnershipRelayed && !bytes.Equal(got, outcome) {
				t.Fatalf("framed %q, want the payer's answer exactly", got)
			}
			stated := maps.Clone(hdr.Headers)
			delete(stated, "Content-Type")
			if len(stated) == 0 {
				stated = nil
			}
			if !maps.Equal(stated, row.want) {
				t.Fatalf("framed headers %v, want %v", stated, row.want)
			}
			if _, stamped := hdr.Headers[shnsdk.FrameHeaderContractVersion]; stamped {
				t.Fatalf("an error answer is stamped: %v", hdr.Headers)
			}
		})
	}
}
