//go:build !shn_coreonly

package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"

	"github.com/SmartHealthNetwork/shn-gateway/diagnostics"
	engine "github.com/SmartHealthNetwork/shn-gateway/engine"
)

func refusedRecord() engine.ExchangeRecord {
	return engine.ExchangeRecord{
		Start: time.Date(2026, 10, 7, 14, 0, 0, 0, time.UTC), CorrelationID: "leg-1", Trace: "caller-1", CallID: "call-1",
		Direction: engine.DirectionInbound, Route: engine.RouteSubstrateInbound, Exchange: "pas-claim", Operation: "",
		ContractLine: "2.1", Sender: "provider-a", Recipient: "payer-b",
		RequestCiphertextHash: strings.Repeat("a", 64), ResponseCiphertextHash: strings.Repeat("b", 64),
		Outcome: engine.ExchangeRefused, RefusedBy: engine.RefusedByPayerGateway, Rule: engine.RefusalConformance,
		Status: 400, Latency: 1500 * time.Millisecond,
		Backend: &engine.BackendCall{Status: 503, Latency: 250 * time.Millisecond, ErrorClass: engine.BackendHTTP5xx}, BackendCalls: 2,
		Findings: engine.FindingSummary{Count: 2, Refused: true, Kinds: []string{"content"}},
	}
}

// The access line is the record, in the JSON the network's stats service
// reads: durations in milliseconds, a refusal only on a refused outcome, the
// backend only when the participant's system was called.
func TestAccessLineFor(t *testing.T) {
	b, err := json.Marshal(accessLineFor(refusedRecord()))
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"time":"2026-10-07T14:00:00Z","correlationId":"leg-1","trace":"caller-1","callId":"call-1","direction":"inbound","route":"substrate-inbound","exchange":"pas-claim","contractLine":"2.1","sender":"provider-a","recipient":"payer-b",` +
		`"requestCiphertextHash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","responseCiphertextHash":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",` +
		`"outcome":"refused","refusal":{"by":"payer-gateway","rule":"conformance"},"status":400,"latencyMs":1500,"backend":{"status":503,"latencyMs":250,"errorClass":"http-5xx","calls":2},"findings":{"count":2,"refused":true,"kinds":["content"]}}`
	if string(b) != want {
		t.Fatalf("access line\n got %s\nwant %s", b, want)
	}

	answered := engine.ExchangeRecord{Direction: engine.DirectionIngress, Route: engine.RouteCRD, Exchange: "crd-order-select", Outcome: engine.ExchangeAnswered, Status: 200}
	line := accessLineFor(answered)
	if line.Refusal != nil || line.Backend != nil || line.RelayEdits != nil {
		t.Fatalf("an answered ingress call rendered %+v", line)
	}

	// The registered edits the leg was transmitted with are named last, as
	// ids, in transmit order; a line with none is the line above, byte for
	// byte (the golden holds no relayEdits key).
	edited := refusedRecord()
	edited.Edits = []string{"E-01", "E-07"}
	b, err = json.Marshal(accessLineFor(edited))
	if err != nil {
		t.Fatal(err)
	}
	if wantEdited := strings.TrimSuffix(want, "}") + `,"relayEdits":["E-01","E-07"]}`; string(b) != wantEdited {
		t.Fatalf("access line with edits\n got %s\nwant %s", b, wantEdited)
	}

	// Each body's ownership, builder and edits follow, in that order; a line
	// with none holds none of their keys (the golden above).
	bodies := refusedRecord()
	bodies.Edits, bodies.Ownership, bodies.RequestEdits = []string{"E-01", "E-08"}, "edited", []string{"E-01"}
	bodies.AnswerOwnership, bodies.AnswerEdits = "edited", []string{"E-08"}
	b, err = json.Marshal(accessLineFor(bodies))
	if err != nil {
		t.Fatal(err)
	}
	if wantBodies := strings.TrimSuffix(want, "}") + `,"relayEdits":["E-01","E-08"],"ownership":"edited","requestEdits":["E-01"],"answerOwnership":"edited","answerEdits":["E-08"]}`; string(b) != wantBodies {
		t.Fatalf("access line with each body's ownership\n got %s\nwant %s", b, wantBodies)
	}
	// A default edit the gateway could not make is named after the bodies'
	// edits, with why.
	notMade := refusedRecord()
	notMade.AnswerHeadersNotCarried = []string{"ETag:" + engine.AnswerHeaderValueNotCarriable}
	notMade.AnswerEdits, notMade.EditsNotMade = []string{"E-10"}, []string{engine.EditNotMadeNoStructuralPayerURL}
	b, err = json.Marshal(accessLineFor(notMade))
	if err != nil {
		t.Fatal(err)
	}
	if wantNotMade := strings.TrimSuffix(want, "}") + `,"answerEdits":["E-10"],"editsNotMade":["E-10:no-structural-payer-url"],"answerHeadersNotCarried":["ETag:value-not-carriable"]}`; string(b) != wantNotMade {
		t.Fatalf("access line with an edit not made\n got %s\nwant %s", b, wantNotMade)
	}
	// The failed reads of the system of record an answer was built without
	// follow, as classes in read order; a line with none holds no
	// readsFailed key (the golden above).
	unread := refusedRecord()
	unread.ReadsFailed = []string{engine.ExchangeOther, engine.BackendTimeout}
	b, err = json.Marshal(accessLineFor(unread))
	if err != nil {
		t.Fatal(err)
	}
	if wantUnread := strings.TrimSuffix(want, "}") + `,"readsFailed":["other","timeout"]}`; string(b) != wantUnread {
		t.Fatalf("access line with failed reads\n got %s\nwant %s", b, wantUnread)
	}
	// A refusal the gateway made before the request reached the Hub carries its
	// fixed reason beside the rule.
	reasoned := refusedRecord()
	reasoned.Direction, reasoned.Route, reasoned.Rule, reasoned.RefusalReason = engine.DirectionIngress, engine.RoutePAS, engine.RefusalRouting, "no registered payer for identifier"
	b, err = json.Marshal(accessLineFor(reasoned))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"refusal":{"by":"payer-gateway","rule":"routing","reason":"no registered payer for identifier"}`) {
		t.Fatalf("access line with a refusal's reason: %s", b)
	}

	refusal := refusedRecord()
	refusal.AnswerOwnership, refusal.AnswerBuilder = "authored", "gateway-refusal"
	b, err = json.Marshal(accessLineFor(refusal))
	if err != nil {
		t.Fatal(err)
	}
	if wantRefusal := strings.TrimSuffix(want, "}") + `,"answerOwnership":"authored","answerBuilder":"gateway-refusal"}`; string(b) != wantRefusal {
		t.Fatalf("access line with the gateway's own answer\n got %s\nwant %s", b, wantRefusal)
	}

	// The line the answer was written in follows the routed line; a line
	// with none holds no answerLine key (the golden above).
	written := refusedRecord()
	written.AnswerLine = "pa.dtr@2.2"
	b, err = json.Marshal(accessLineFor(written))
	if err != nil {
		t.Fatal(err)
	}
	if wantWritten := strings.Replace(want, `"contractLine":"2.1",`, `"contractLine":"2.1","answerLine":"pa.dtr@2.2",`, 1); string(b) != wantWritten {
		t.Fatalf("access line with the answer's line\n got %s\nwant %s", b, wantWritten)
	}

	// Where the leg was carried between two lines follows the answer's line;
	// a line with none holds no lineCarried key (the golden above).
	carried := refusedRecord()
	carried.LineCarried = []string{engine.LineCarriedRequest, engine.LineCarriedAnswer}
	b, err = json.Marshal(accessLineFor(carried))
	if err != nil {
		t.Fatal(err)
	}
	if wantCarried := strings.Replace(want, `"contractLine":"2.1",`, `"contractLine":"2.1","lineCarried":["request","answer"],`, 1); string(b) != wantCarried {
		t.Fatalf("access line with the line carry\n got %s\nwant %s", b, wantCarried)
	}

	// The Hub's delivery value on an ingress leg's error answer is its own
	// key, named last; a line without one holds no hubDelivered key (the
	// golden above).
	for _, v := range []string{"no", "yes", "unknown"} {
		hub := refusedRecord()
		hub.HubDelivered = v
		b, err = json.Marshal(accessLineFor(hub))
		if err != nil {
			t.Fatal(err)
		}
		if wantHub := strings.TrimSuffix(want, "}") + `,"hubDelivered":"` + v + `"}`; string(b) != wantHub {
			t.Fatalf("access line with the Hub's delivery value\n got %s\nwant %s", b, wantHub)
		}
	}

	// An inbound leg's stages render each in its own key, in milliseconds,
	// and the reason its answer could not be authorized follows them; the
	// golden above holds neither key.
	staged := refusedRecord()
	staged.Stages = &engine.LegStages{
		Unwrap: 1 * time.Millisecond, Reads: 2 * time.Millisecond, Forward: 3 * time.Millisecond, Validate: 4 * time.Millisecond,
		Seal: 5 * time.Millisecond, Ledger: 6 * time.Millisecond, Write: 7*time.Millisecond + 900*time.Microsecond,
	}
	staged.AnswerError = "timeout"
	b, err = json.Marshal(accessLineFor(staged))
	if err != nil {
		t.Fatal(err)
	}
	const stages = `"stages":{"unwrapMs":1,"readsMs":2,"forwardMs":3,"validateMs":4,"sealMs":5,"ledgerMs":6,"writeMs":7},"answerError":"timeout",`
	if wantStaged := strings.Replace(want, `"findings":`, stages+`"findings":`, 1); string(b) != wantStaged {
		t.Fatalf("access line with stages\n got %s\nwant %s", b, wantStaged)
	}
	// Why no authority could be obtained for a request leg: on the line, and
	// off it when there is nothing to say.
	unauthorized := refusedRecord()
	unauthorized.AuthorizeError = "unreachable"
	if b, err = json.Marshal(accessLineFor(unauthorized)); err != nil || !bytes.Contains(b, []byte(`"authorizeError":"unreachable"`)) {
		t.Fatalf("a request leg with no authority: %s %v", b, err)
	}
	// A patient left out of an involved list has no record of the exchange
	// under it: on the line, on any gateway, and off it when no one was.
	gap := refusedRecord()
	gap.InvolvedOmitted = map[string]int{"authorization-failed": 2}
	if b, err = json.Marshal(accessLineFor(gap)); err != nil || !bytes.Contains(b, []byte(`"involvedOmitted":{"authorization-failed":2}`)) {
		t.Fatalf("an exchange that left a patient out: %s %v", b, err)
	}
	if b, err = json.Marshal(accessLineFor(answered)); err != nil || bytes.Contains(b, []byte(`"involvedOmitted"`)) {
		t.Fatalf("a call that left no one out rendered involvedOmitted: %s %v", b, err)
	}
	// Why a summary of an involved list was not sent: on the line, and off it
	// when every summary due was sent.
	for _, reason := range engine.InvolvedSummaryNotSentReasons {
		unsent := answered
		unsent.InvolvedSummaryNotSent = reason
		if b, err = json.Marshal(accessLineFor(unsent)); err != nil || !bytes.Contains(b, []byte(`"involvedSummaryNotSent":"`+reason+`"`)) {
			t.Fatalf("a call whose summary was not sent (%s): %s %v", reason, b, err)
		}
	}
	if b, err = json.Marshal(accessLineFor(answered)); err != nil || bytes.Contains(b, []byte(`"involvedSummaryNotSent"`)) {
		t.Fatalf("a call that sent every summary rendered involvedSummaryNotSent: %s %v", b, err)
	}
	if b, err = json.Marshal(accessLineFor(answered)); err != nil || bytes.Contains(b, []byte(`"authorizeError"`)) {
		t.Fatalf("a call with authority rendered an authorize error: %s %v", b, err)
	}
	if b, err = json.Marshal(accessLineFor(answered)); err != nil || bytes.Contains(b, []byte(`"stages"`)) || bytes.Contains(b, []byte(`"answerError"`)) {
		t.Fatalf("an ingress call rendered stages or an answer error: %s %v", b, err)
	}

	// An ingress call's wait on the network renders as network.latencyMs, in
	// whole milliseconds, with the requests it counts (MON-R22); a call that
	// handed nothing to the transport for the Hub holds no network key (the
	// golden above).
	waited := refusedRecord()
	waited.Network = &engine.NetworkWait{Latency: 42*time.Millisecond + 900*time.Microsecond, Calls: 1}
	b, err = json.Marshal(accessLineFor(waited))
	if err != nil {
		t.Fatal(err)
	}
	if wantWaited := strings.Replace(want, `"findings":`, `"network":{"latencyMs":42,"calls":1},"findings":`, 1); string(b) != wantWaited {
		t.Fatalf("access line with the network stage\n got %s\nwant %s", b, wantWaited)
	}
}

// The line is always written; with capture configured the same JSON is
// published as a metadata-only event that carries no body and no headers.
func TestAccessHook(t *testing.T) {
	var logged []string
	logf := func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }
	now := time.Date(2026, 10, 7, 14, 0, 2, 0, time.UTC)

	accessHook(logf, nil, func() time.Time { return now })(refusedRecord())
	if len(logged) != 1 || !strings.HasPrefix(logged[0], accessLinePrefix) {
		t.Fatalf("logged %q", logged)
	}
	detail := strings.TrimPrefix(logged[0], accessLinePrefix)
	var line diagnostics.AccessLine
	if err := json.Unmarshal([]byte(detail), &line); err != nil || line.CorrelationID != "leg-1" {
		t.Fatalf("the logged line is not the access line JSON: %v %q", err, detail)
	}

	var events []diagnostics.Event
	logged = nil
	accessHook(logf, func(e diagnostics.Event) bool { events = append(events, e); return true }, func() time.Time { return now })(refusedRecord())
	if len(logged) != 1 || len(events) != 1 {
		t.Fatalf("logged %d lines and published %d events, want 1 and 1", len(logged), len(events))
	}
	e := events[0]
	if e.Kind != diagnostics.KindAccess || e.Detail != detail || e.CorrelationID != "leg-1" || e.CallID != "call-1" ||
		e.RequestCiphertextHash != strings.Repeat("a", 64) || e.Sender != "provider-a" || e.Recipient != "payer-b" ||
		e.LegType != "pas-claim" || e.Status != 400 || e.DurationNanos != int64(1500*time.Millisecond) || !e.Time.Equal(now) {
		t.Fatalf("event = %+v", e)
	}
	if e.Body != nil || e.Headers != nil || e.URL != "" {
		t.Fatalf("the access event carries more than metadata: %+v", e)
	}
}

// One consumer that panics does not stop the next.
func TestExchangeObservers_IsolatesPanics(t *testing.T) {
	var logBuf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(prev)
	var ran []string
	exchangeObservers(
		func(engine.ExchangeRecord) { ran = append(ran, "first"); panic("boom\ngateway: access: {}") },
		nil,
		func(engine.ExchangeRecord) { ran = append(ran, "second") },
	)(engine.ExchangeRecord{})
	if strings.Join(ran, ",") != "first,second" {
		t.Fatalf("ran %v", ran)
	}
	// The panic is visible, and cannot start an access line of its own.
	if got := logBuf.String(); !strings.Contains(got, `an exchange observer panicked: "boom\ngateway: access: {}"`) || strings.Contains(got, "\n"+accessLinePrefix) {
		t.Fatalf("log: %q", got)
	}
}

// The access line is on in every built gateway, with nothing to configure:
// the earliest refusal a payer's gateway gives — a call without the Hub's
// assertion — is written as one.
func TestBuild_WritesAnAccessLinePerExchange(t *testing.T) {
	dir := t.TempDir()
	id, err := shnsdk.GenerateIdentity("h-payer")
	if err != nil {
		t.Fatal(err)
	}
	if err := shnsdk.WriteBundle(dir, id, "payer", "https://holder.example"); err != nil {
		t.Fatal(err)
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	keyBody := fmt.Sprintf(`{"pubkey":%q}`, base64.StdEncoding.EncodeToString(pub))
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(keyBody)) }))
	defer keys.Close()
	disc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{`+acceptingWire+`"endpoints":{},"authzPublicKeyURL":%q,"hubTransportKeyURL":%q}`, keys.URL, keys.URL)
	}))
	defer disc.Close()
	// The payer's own system, never called by this refusal.
	payerSystem := httptest.NewServer(http.NotFoundHandler())
	defer payerSystem.Close()
	env := map[string]string{
		"ROLE": "payer", "SHN_SECRETS": dir, "SHN_DISCOVERY_URL": disc.URL, "SHN_FAKE_VALIDATOR": "1",
		"FHIR_DATA_URL": "https://fhir.test", "PAYER_DAVINCI_BASE_URL": payerSystem.URL,
	}
	// Swaps the process-global logger: gateway/app has no t.Parallel() test.
	var logBuf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(prev)
	b, err := build(context.Background(), func(k string) string { return env[k] }, io.Discard, nil)
	t.Cleanup(func() {
		if b.gateway != nil {
			_ = b.gateway.Close()
		}
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	w := httptest.NewRecorder()
	b.handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/substrate/inbound", strings.NewReader("{}")))
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var line diagnostics.AccessLine
	for _, l := range strings.Split(logBuf.String(), "\n") {
		if _, after, ok := strings.Cut(l, accessLinePrefix); ok {
			if err := json.Unmarshal([]byte(after), &line); err != nil {
				t.Fatalf("access line is not JSON: %v %q", err, l)
			}
		}
	}
	if line.Outcome != engine.ExchangeRefused || line.Refusal == nil || line.Refusal.Rule != engine.RefusalAuthentication ||
		line.Direction != engine.DirectionInbound || line.Status != http.StatusForbidden {
		t.Fatalf("access line = %+v in log:\n%s", line, logBuf.String())
	}
}

// PAYER_DAVINCI_BACKEND_CORRELATION=off reaches the payer's responder: the
// built gateway says its partner requests carry no X-Correlation-Id, and
// says nothing of it by default.
// buildPayerAt builds a payer gateway whose own system is at payerSystem, with
// extra environment on top of the minimal set; the gateway is closed at the
// test's end.
func buildPayerAt(t *testing.T, payerSystem string, extra map[string]string) (built, string) {
	t.Helper()
	dir := t.TempDir()
	id, err := shnsdk.GenerateIdentity("h-payer")
	if err != nil {
		t.Fatal(err)
	}
	if err := shnsdk.WriteBundle(dir, id, "payer", "https://holder.example"); err != nil {
		t.Fatal(err)
	}
	return buildPayerFrom(t, dir, payerSystem, extra)
}

// buildPayerFrom is buildPayerAt with the bundle in dir.
func buildPayerFrom(t *testing.T, dir, payerSystem string, extra map[string]string) (built, string) {
	t.Helper()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	keyBody := fmt.Sprintf(`{"pubkey":%q}`, base64.StdEncoding.EncodeToString(pub))
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(keyBody)) }))
	t.Cleanup(keys.Close)
	disc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{`+acceptingWire+`"endpoints":{},"authzPublicKeyURL":%q,"hubTransportKeyURL":%q}`, keys.URL, keys.URL)
	}))
	t.Cleanup(disc.Close)
	env := map[string]string{
		"ROLE": "payer", "SHN_SECRETS": dir, "SHN_DISCOVERY_URL": disc.URL, "SHN_FAKE_VALIDATOR": "1",
		"FHIR_DATA_URL": "https://fhir.test", "PAYER_DAVINCI_BASE_URL": payerSystem,
	}
	for k, v := range extra {
		env[k] = v
	}
	var stdout bytes.Buffer
	b, err := build(context.Background(), func(k string) string { return env[k] }, &stdout, nil)
	if b.gateway != nil {
		t.Cleanup(func() { _ = b.gateway.Close() })
	}
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	return b, stdout.String()
}

// orderSelectHook is a minimal CRD order-select request.
var orderSelectHook = []byte(`{"hook":"order-select","hookInstance":"d1577c69-dfbe-44ad-ba6d-3e05e953b2ea","context":{"userId":"Practitioner/p1","patientId":"p1","selections":["DeviceRequest/d1"],"draftOrders":{"resourceType":"Bundle","type":"collection","entry":[{"resource":{"resourceType":"DeviceRequest","id":"d1","status":"draft","intent":"order","subject":{"reference":"Patient/p1"}}}]}}}`)

func TestBuild_BackendCorrelationOffReachesTheResponder(t *testing.T) {
	// The payer's system lists one CRD service and answers every hook with no
	// cards, recording the X-Correlation-Id each hook call carried.
	var mu sync.Mutex
	var sent []string
	payerSystem := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"services":[{"id":"crd-select","hook":"order-select"}]}`))
			return
		}
		mu.Lock()
		sent = append(sent, r.Header.Get("X-Correlation-Id"))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"cards":[]}`))
	}))
	defer payerSystem.Close()
	for value, want := range map[string]string{"": "leg-0001", "on": "leg-0001", "off": ""} {
		b, _ := buildPayerAt(t, payerSystem.URL, map[string]string{"PAYER_DAVINCI_BACKEND_CORRELATION": value})
		mu.Lock()
		sent = nil
		mu.Unlock()
		res, err := b.responder.Handle(context.Background(), "crd-order-select", "leg-0001", "", orderSelectHook)
		mu.Lock()
		got := slices.Clone(sent)
		mu.Unlock()
		if err != nil || len(got) != 1 {
			t.Fatalf("%q: the hook was not forwarded once: %d calls, %+v %v", value, len(got), res, err)
		}
		if got[0] != want {
			t.Errorf("%q: the payer's system was sent X-Correlation-Id %q, want %q", value, got[0], want)
		}
	}
}

// PAYER_DAVINCI_BACKEND_TIMEOUT reaches the responder: a payer's system slower
// than it fails the forward as its own timeout, well before its answer.
func TestBuild_BackendTimeoutReachesTheResponder(t *testing.T) {
	payerSystem := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"services":[{"id":"crd-select","hook":"order-select"}]}`))
			return
		}
		// Read the request first: net/http then ends r.Context() when the
		// gateway gives up, and the stub returns with it.
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-time.After(5 * time.Second):
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte(`{"cards":[]}`))
	}))
	defer payerSystem.Close()
	b, stdout := buildPayerAt(t, payerSystem.URL, map[string]string{"PAYER_DAVINCI_BACKEND_TIMEOUT": "1s"})
	if !strings.Contains(stdout, "partner requests time out after 1s (PAYER_DAVINCI_BACKEND_TIMEOUT)") {
		t.Errorf("boot does not say the timeout:\n%s", stdout)
	}
	start := time.Now()
	_, err := b.responder.Handle(context.Background(), "crd-order-select", "leg-0001", "", orderSelectHook)
	if waited := time.Since(start); err == nil || !strings.Contains(err.Error(), "did not answer within 1s") || waited > 4*time.Second {
		t.Fatalf("after %s: %v, want the payer system's timeout at 1s", waited, err)
	}
}

// A call to the participant's system sent a second time after a 401 reaches the
// access line under backend.resends, each with its closed reason and the
// challenge as observed; a record with none carries no resends member.
func TestAccessLineFor_BackendResends(t *testing.T) {
	rec := refusedRecord()
	rec.BackendCalls = 3
	rec.BackendResends = []engine.BackendResend{{Reason: engine.BackendResendCredentialRefreshed, Challenge: "invalid_token"}}
	b, err := json.Marshal(accessLineFor(rec).Backend)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"status":503,"latencyMs":250,"errorClass":"http-5xx","calls":3,"resends":[{"reason":"credential-refreshed-after-401","challenge":"invalid_token"}]}`
	if string(b) != want {
		t.Fatalf("backend\n got %s\nwant %s", b, want)
	}
	if b, _ := json.Marshal(accessLineFor(refusedRecord()).Backend); strings.Contains(string(b), "resends") {
		t.Fatalf("a record with no resend rendered %s", b)
	}
}

// The redirect hops the participant's system answered with reach the access
// line under backend.redirects, each by its closed class; a record with none
// carries no redirects member.
func TestAccessLineFor_BackendRedirects(t *testing.T) {
	rec := refusedRecord()
	rec.BackendRedirects = []string{"cross-origin", "https-to-http-refused"}
	b, err := json.Marshal(accessLineFor(rec).Backend)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"status":503,"latencyMs":250,"errorClass":"http-5xx","calls":2,"redirects":["cross-origin","https-to-http-refused"]}`
	if string(b) != want {
		t.Fatalf("backend\n got %s\nwant %s", b, want)
	}
	if b, _ := json.Marshal(accessLineFor(refusedRecord()).Backend); strings.Contains(string(b), "redirects") {
		t.Fatalf("a record with no redirect rendered %s", b)
	}
}

// The requester-side binding record a payer's read reported reaches the access
// line under requesterBinding, each outcome kept apart with only the members
// it has, resent only on a record sent a second time; a record with none
// carries no requesterBinding member.
func TestAccessLineFor_RequesterBinding(t *testing.T) {
	for _, row := range []struct {
		rec  engine.RequesterBindingRecord
		want string
	}{
		{engine.RequesterBindingRecord{Binding: "bound", Involvement: "requester-held", Outcome: engine.RequesterBindingAccepted},
			`{"binding":"bound","involvement":"requester-held","outcome":"accepted"}`},
		{engine.RequesterBindingRecord{Binding: "unavailable", Unbound: engine.RequesterUnboundNoMember, Outcome: engine.RequesterBindingRefused, RefusedBy: engine.RefusedByHub, Status: 409},
			`{"binding":"unavailable","unbound":"no-member","outcome":"refused","refusedBy":"hub","status":409}`},
		{engine.RequesterBindingRecord{Binding: "bound", Involvement: "requester-derived", Outcome: engine.RequesterBindingRefused, RefusedBy: engine.RefusedByAuthorizationFramework, Status: 403},
			`{"binding":"bound","involvement":"requester-derived","outcome":"refused","refusedBy":"authorization-framework","status":403}`},
		{engine.RequesterBindingRecord{Binding: "bound", Involvement: "requester-held", Outcome: engine.RequesterBindingUnknown},
			`{"binding":"bound","involvement":"requester-held","outcome":"unknown"}`},
		{engine.RequesterBindingRecord{Binding: "bound", Involvement: "requester-held", Outcome: engine.RequesterBindingNotSent, NotSent: engine.RequesterNotSentHubUnreachable},
			`{"binding":"bound","involvement":"requester-held","outcome":"not-sent","notSent":"hub-unreachable"}`},
		{engine.RequesterBindingRecord{Binding: "bound", Involvement: "requester-held", Outcome: engine.RequesterBindingAccepted, Resent: true, ResentConnection: engine.RequesterResentNew},
			`{"binding":"bound","involvement":"requester-held","outcome":"accepted","resent":true,"resentConnection":"new"}`},
		{engine.RequesterBindingRecord{Binding: "bound", Involvement: "requester-held", Outcome: engine.RequesterBindingRefused, RefusedBy: engine.RefusedByHub, Status: 503, Resent: true, ResentConnection: engine.RequesterResentPooled},
			`{"binding":"bound","involvement":"requester-held","outcome":"refused","refusedBy":"hub","status":503,"resent":true,"resentConnection":"pooled"}`},
	} {
		rec := refusedRecord()
		rec.RequesterBinding = &row.rec
		b, err := json.Marshal(accessLineFor(rec).RequesterBinding)
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != row.want {
			t.Errorf("requesterBinding\n got %s\nwant %s", b, row.want)
		}
	}
	if b, _ := json.Marshal(accessLineFor(refusedRecord())); strings.Contains(string(b), "requesterBinding") {
		t.Fatalf("a record with no report rendered %s", b)
	}
}

// A call that came as a HEAD says so on its access line (method HEAD); every
// other call carries no method member.
func TestAccessLineFor_Method(t *testing.T) {
	rec := refusedRecord()
	rec.Method = http.MethodHead
	b, err := json.Marshal(accessLineFor(rec))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"method":"HEAD"`) {
		t.Fatalf("line %s, want method HEAD", b)
	}
	if b, _ := json.Marshal(accessLineFor(refusedRecord())); strings.Contains(string(b), `"method"`) {
		t.Fatalf("a record with no method rendered %s", b)
	}
}

// A gateway booted with PAYER_DAVINCI_BACKEND_HEADERS naming a header it sets
// itself prints the warning the upgrade note quotes, one line per dropped
// name, counts only the headers it keeps, and sends a dropped one on no
// request to its system.
func TestBuild_BackendHeadersTheGatewaySetsAreDroppedWithABootWarning(t *testing.T) {
	var mu sync.Mutex
	var sent []http.Header
	payerSystem := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sent = append(sent, r.Header.Clone())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"services":[{"id":"crd-select","hook":"order-select"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"cards":[]}`))
	}))
	defer payerSystem.Close()
	b, stdout := buildPayerAt(t, payerSystem.URL, map[string]string{"PAYER_DAVINCI_BACKEND_HEADERS": "X-Route-Key: plan-7, Prefer: operators, x-shn-requester: operators"})
	for _, name := range []string{"Prefer", "X-Shn-Requester"} {
		want := "gateway: WARNING PAYER_DAVINCI_BACKEND_HEADERS names " + name + ", a header this gateway sets itself: it is dropped and never sent; a later major release refuses it\n"
		if strings.Count(stdout, want) != 1 {
			t.Errorf("boot prints the warning for %s other than one time:\n%s", name, stdout)
		}
	}
	if !strings.Contains(stdout, "partner requests carry 1 fixed header(s) (PAYER_DAVINCI_BACKEND_HEADERS)") {
		t.Errorf("boot does not count the kept header alone:\n%s", stdout)
	}
	if _, err := b.responder.Handle(context.Background(), "crd-order-select", "leg-0001", "", orderSelectHook); err != nil {
		t.Fatalf("the hook was not carried: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sent) < 2 {
		t.Fatalf("the payer's system got %d requests, want the listing read and the hook", len(sent))
	}
	for i, h := range sent {
		if h.Get("X-Route-Key") != "plan-7" {
			t.Errorf("request %d: the routing header is missing", i)
		}
		for field, values := range h {
			if slices.Contains(values, "operators") {
				t.Errorf("request %d: %s carried the configured value", i, field)
			}
		}
	}
}
