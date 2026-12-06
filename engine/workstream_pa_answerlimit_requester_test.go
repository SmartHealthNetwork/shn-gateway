//go:build !shn_coreonly

package engine

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	"github.com/SmartHealthNetwork/shn-gateway/internal/contentcoding"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// originateFetch sends a questionnaire package request through the in-process
// exchange, whose fake Hub answers with what payerReturns set.
func originateFetch(t *testing.T, env *inProcessExchange) ([]byte, error) {
	t.Helper()
	declareFramedDTR(t, env, true)
	p, err := relay.Authored(relay.BuilderSDKDTRPackage, ehrParams(ehrCoverageParam("MBR-COVERED", "00001")), dtrPackageContentType)
	if err != nil {
		t.Fatal(err)
	}
	return env.originator.OriginateLeg(env.ctx, env.req, env.payerID, "dtr-questionnaire-fetch", "pci", "corr-1", "",
		Content{WorkstreamType: workstreamPA, Payload: p, Operation: shnsdk.FrameOperationQuestionnairePackage})
}

func lastAnswerMax(env *inProcessExchange) string {
	env.substrate.mu.Lock()
	defer env.substrate.mu.Unlock()
	if len(env.substrate.routeHeaders) == 0 {
		return "(no route)"
	}
	return env.substrate.routeHeaders[len(env.substrate.routeHeaders)-1].Get(shnsdk.AnswerMaxBytesHeader)
}

// The requester's gateway states the largest answer envelope it reads on
// every leg: the leg's own limit, 22 MiB on the questionnaire fetch and
// 8 MiB on every other leg.
func TestOriginate_StatesTheLegsAnswerLimit(t *testing.T) {
	t.Parallel()
	env := newInProcessExchange(t)
	if _, err := originateFetch(t, env); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if got, want := lastAnswerMax(env), strconv.Itoa(shnsdk.MaxResponseBytesFor("dtr-questionnaire-fetch")); got != want {
		t.Fatalf("the fetch stated %q, want %s", got, want)
	}
	if _, err := env.originator.OriginateLeg(env.ctx, env.req, env.payerID, "crd-order-select", "pci-1", "corr-2", "", Content{WorkstreamType: workstreamPA, Payload: testRequest(env.crdReq)}); err != nil {
		t.Fatalf("order-select: %v", err)
	}
	if got, want := lastAnswerMax(env), strconv.Itoa(shnsdk.MaxResponseBytes); got != want {
		t.Fatalf("order-select stated %q, want %s", got, want)
	}
}

// The requester's gateway reads the questionnaire package answer to the leg's
// limit and holds its opened body to the leg's 16 MiB, a framed refusal's body
// included: an answer of 16 MiB is read whole and one byte more is refused for
// its size as delivered, before anything reads it. The Hub holds only the
// envelope, so this is the check that catches a payer whose system answers
// without one. Nothing stays held after any of them. It is a network rule, so
// it holds at every conformance level.
func TestOriginate_AnAnswerIsHeldToTheLegsBodyLimit(t *testing.T) {
	t.Parallel()
	rows := map[string]struct {
		size, status int
		tooLarge     bool
	}{
		"12 MiB":                       {12 * mib, 0, false},
		"exactly 16 MiB":               {shnsdk.MaxQuestionnaireAnswerBytes, 0, false},
		"one byte over 16 MiB":         {shnsdk.MaxQuestionnaireAnswerBytes + 1, 0, true},
		"framed, one byte over 16 MiB": {shnsdk.MaxQuestionnaireAnswerBytes + 1, http.StatusOK, true},
		"a refusal, 16 MiB":            {shnsdk.MaxQuestionnaireAnswerBytes, http.StatusUnprocessableEntity, false},
		"a refusal, one byte over":     {shnsdk.MaxQuestionnaireAnswerBytes + 1, http.StatusUnprocessableEntity, true},
	}
	for _, level := range allLevels {
		for name, row := range rows {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				env := newInProcessExchange(t)
				env.originator.cfg.ConformanceEnforcement = level
				answer := bytes.Repeat([]byte("A"), row.size)
				lr := LegResult{Response: testResponse(answer)}
				switch {
				case row.status >= 400:
					lr.Status = row.status
				case row.status != 0:
					lr.AnswerStatus = row.status
				}
				env.payerReturns(lr)
				got, err := originateFetch(t, env)
				var lost *answerLostError
				switch {
				case row.tooLarge:
					if !errors.As(err, &lost) || !lost.tooLarge || !lost.verified || lost.rule != answerSizeRule {
						t.Fatalf("err %v, want the answer refused for its size, delivered", err)
					}
				case row.status >= 400:
					var re *RelayError
					if !errors.As(err, &re) || len(re.Body) != row.size {
						t.Fatalf("err %v, want the participant's refusal relayed whole", err)
					}
				default:
					if err != nil || !bytes.Equal(got, answer) {
						t.Fatalf("err %v, %d bytes, want the %d bytes read whole", err, len(got), len(answer))
					}
				}
				if held := env.originator.bodies.held; held != 0 {
					t.Fatalf("%d bytes held after the leg, want none", held)
				}
			})
		}
	}
}

// An answer over 8 MiB takes the body budget at the requester's gateway too,
// until the leg returns. With no room, it is refused as delivered on the
// answer-size rule, its caller told the wait beside it: never a 503, since the
// recipient answered. One at or under 8 MiB is never counted. It is a network
// rule, so it holds at every conformance level.
func TestOriginate_ALargeAnswerWithNoRoomIsRefusedDelivered(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) { largeAnswerNoRoom(t, level) })
	}
}

func largeAnswerNoRoom(t *testing.T, level ConformanceEnforcement) {
	env := newInProcessExchange(t)
	env.originator.cfg.ConformanceEnforcement = level
	env.originator.bodies = &bodyBudget{limit: 1 * mib}
	full, _ := env.originator.bodies.acquire(1 * mib)
	defer full()
	env.payerReturns(LegResult{Response: testResponse(bytes.Repeat([]byte("A"), 12*mib))})
	_, err := originateFetch(t, env)
	var lost *answerLostError
	if !errors.As(err, &lost) || !lost.atCapacity || lost.rule != answerSizeRule {
		t.Fatalf("err %v, want the answer refused for room", err)
	}
	rec := httptest.NewRecorder()
	if !env.originator.relayOriginationError(rec, err) {
		t.Fatal("relayOriginationError did not answer")
	}
	wantDeliveredProblem(t, rec, http.StatusBadGateway, deliveredYes, "application/json", errAnswerHeldNoRoom)
	if rec.Header().Get("Retry-After") != strconv.Itoa(bodyBudgetRetryAfter) {
		t.Fatalf("Retry-After %q, want %d", rec.Header().Get("Retry-After"), bodyBudgetRetryAfter)
	}
	x := &exchangeRecorder{self: RefusedByProviderGateway}
	x.legOutcome(err)
	if x.outcome != ExchangeRefused || x.party != RefusedByProviderGateway || x.rule != answerSizeRule {
		t.Fatalf("recorded %s by %q on %q, want refused by itself on the answer-size rule", x.outcome, x.party, x.rule)
	}

	small := bytes.Repeat([]byte("A"), 5*mib)
	env.payerReturns(LegResult{Response: testResponse(small)})
	if got, err := originateFetch(t, env); err != nil || !bytes.Equal(got, small) {
		t.Fatalf("a 5 MiB answer with no room: err %v, want it read, never counted", err)
	}
}

// postEnvelope reads a 2xx answer that states its length over the limit as too
// large before any of it is read or any budget is taken, and a refusal from
// the Hub to 8 MiB whatever the limit.
func TestPostEnvelope_AnAnswerThatStatesItsLength(t *testing.T) {
	t.Parallel()
	leg22 := shnsdk.MaxResponseBytesFor("dtr-questionnaire-fetch")
	for name, row := range map[string]struct {
		status, size int
		tooLarge     bool
	}{
		"2xx, stated over the limit": {http.StatusOK, leg22 + 1, true},
		"a refusal over 8 MiB":       {http.StatusBadGateway, shnsdk.MaxResponseBytes + 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(row.size))
				w.WriteHeader(row.status)
				_, _ = w.Write(bytes.Repeat([]byte(" "), row.size))
			}))
			defer hub.Close()
			env := newInProcessExchange(t)
			env.originator.bodies = &bodyBudget{limit: 1}
			hold := &answerHold{budget: env.originator.bodies, limit: int64(leg22)}
			defer hold.free()
			_, err := env.originator.postEnvelope(context.Background(), hub.Client(), hub.URL, []byte("{}"), "", leg22, hold)
			var lost *answerLostError
			if got := errors.As(err, &lost) && lost.tooLarge; got != row.tooLarge {
				t.Fatalf("err %v, refused for size %v, want %v", err, got, row.tooLarge)
			}
			if hold.release != nil {
				t.Fatal("budget taken")
			}
		})
	}
}

// A refusal after the recipient answered that states a wait carries it to
// the caller beside the delivered answer: the Hub's own, with no room to hold
// the answer, and the recipient's gateway's, as the Hub relays it. One that
// states none is answered as before, with no wait.
func TestOrigination_ADeliveredRefusalForRoomCarriesItsWait(t *testing.T) {
	t.Parallel()
	refusal := func(body string, wait string) error {
		h := http.Header{}
		if wait != "" {
			h.Set("Retry-After", wait)
		}
		e := hubRefusal(http.StatusBadGateway, []byte(body), "yes")
		e.fromHub = true
		e.leg = "dtr-questionnaire-fetch"
		return withHubWait(e, h)
	}
	relayed := `{"error":"` + hubReasonRecipientRefusedAnswer + `","rule":"` + answerSizeRule + `"}`
	hubOwn := `{"error":"` + hubReasonEnvelopeBudget + `"}`
	for name, row := range map[string]struct {
		err        error
		wait, text string
	}{
		"the recipient's gateway, with its wait": {refusal(relayed, "7"), "7", errAnswerAtCapacityDelivered},
		"the recipient's gateway, no wait":       {refusal(relayed, ""), "", errResponseTooLarge},
		"the Hub, with its wait":                 {refusal(hubOwn, "4"), "4", "the recipient received this request and answered, but its answer was lost on the way back (" + hubReasonEnvelopeBudget + "); it may have acted on the request: check its outcome before resending"},
		"the Hub, no wait":                       {refusal(hubOwn, ""), "", "the recipient received this request and answered, but its answer was lost on the way back (" + hubReasonEnvelopeBudget + "); it may have acted on the request: check its outcome before resending"},
	} {
		t.Run(name, func(t *testing.T) {
			env := newInProcessExchange(t)
			rec := httptest.NewRecorder()
			if !env.originator.relayOriginationError(rec, row.err) {
				t.Fatal("relayOriginationError did not answer")
			}
			wantDeliveredProblem(t, rec, http.StatusBadGateway, deliveredYes, "application/json", row.text)
			if got := rec.Header().Get("Retry-After"); got != row.wait {
				t.Fatalf("Retry-After %q, want %q", got, row.wait)
			}
		})
	}
}

// readLargeAnswer reads nothing past 8 MiB before the budget is held: an
// answer that states a length over its limit is refused for size, and one
// that states a length over 8 MiB with no room is refused for room, each
// before any of it is read; one that states none is read to 8 MiB first. One
// at or under 8 MiB never takes the budget.
func TestReadLargeAnswer_NothingPast8MiBUncounted(t *testing.T) {
	t.Parallel()
	errNoRoom := errors.New("no room")
	const limit = 22 * mib
	for name, row := range map[string]struct {
		size, stated int64
		room         bool
		wantErr      error
		tooLarge     bool
		read, holds  int64
	}{
		"stated over the limit":        {size: limit + 1, stated: limit + 1, room: true, tooLarge: true, read: 0, holds: 0},
		"stated over 8 MiB, no room":   {size: 12 * mib, stated: 12 * mib, wantErr: errNoRoom, read: 0, holds: 1},
		"stated over 8 MiB, with room": {size: 12 * mib, stated: 12 * mib, room: true, read: 12 * mib, holds: 1},
		"unstated over 8 MiB, no room": {size: 12 * mib, stated: -1, wantErr: errNoRoom, read: 8*mib + 1, holds: 1},
		"unstated over 8 MiB, room":    {size: 12 * mib, stated: -1, room: true, read: 12 * mib, holds: 1},
		"unstated over the limit":      {size: limit + 1, stated: -1, room: true, tooLarge: true, read: limit + 1, holds: 1},
		"unstated, 8 MiB":              {size: 8 * mib, stated: -1, read: 8 * mib, holds: 0},
		"stated 8 MiB, no room":        {size: 8 * mib, stated: 8 * mib, read: 8 * mib, holds: 0},
	} {
		t.Run(name, func(t *testing.T) {
			counted := &countingReader{r: bytes.NewReader(bytes.Repeat([]byte("A"), int(row.size)))}
			var holds int64
			_, err := readLargeAnswer(counted, row.stated, limit, func() bool { holds++; return row.room }, errNoRoom)
			switch {
			case row.tooLarge:
				if !isBodyTooLarge(err) {
					t.Fatalf("err %v, want too large", err)
				}
			case row.wantErr != nil:
				if !errors.Is(err, row.wantErr) {
					t.Fatalf("err %v, want %v", err, row.wantErr)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
			}
			if counted.n > row.read || holds != row.holds {
				t.Fatalf("read %d bytes and held %d times, want at most %d read and %d holds", counted.n, holds, row.read, row.holds)
			}
		})
	}
}

// The Hub may gzip-code an answer for a gateway that asks for it, as Go's
// transport does: decoded, it states no length, so it is read to 8 MiB, then
// holds the budget and is read on to the limit. With no room it is refused for
// room; with room it is read whole and the budget given back with the hold.
func TestPostEnvelope_AGzipAnswerOver8MiB(t *testing.T) {
	t.Parallel()
	leg22 := shnsdk.MaxResponseBytesFor("dtr-questionnaire-fetch")
	want := shnsdk.Envelope{
		Metadata:   shnsdk.Metadata{Sender: "payer", Recipient: "provider", TransactionType: "dtr-questionnaire-fetch", CorrelationID: "corr-coded"},
		Ciphertext: bytes.Repeat([]byte("answer "), 12*mib/7),
	}
	raw, err := shnsdk.EncodeEnvelope(want)
	if err != nil {
		t.Fatal(err)
	}
	hub := httptest.NewServer(contentcoding.Compress(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	})))
	defer hub.Close()
	for _, room := range []bool{true, false} {
		budget := &bodyBudget{limit: int64(leg22)}
		if !room {
			budget.limit = 1
			full, _ := budget.acquire(1)
			defer full()
		}
		hold := &answerHold{budget: budget, limit: int64(leg22)}
		got, err := (&Gateway{}).postEnvelope(context.Background(), &http.Client{}, hub.URL+"/route", []byte("{}"), "assertion", leg22, hold)
		var lost *answerLostError
		switch {
		case room && (err != nil || !bytes.Equal(got.Ciphertext, want.Ciphertext)):
			t.Fatalf("with room: err %v, want the coded answer read whole", err)
		case room && budget.held != int64(leg22):
			t.Fatalf("with room: %d held while the leg runs, want %d", budget.held, leg22)
		case !room && (!errors.As(err, &lost) || !lost.atCapacity):
			t.Fatalf("no room: err %v, want it refused for room", err)
		}
		hold.free()
		if room && budget.held != 0 {
			t.Fatalf("%d held after the hold is freed", budget.held)
		}
	}
}

// Only a refusal for room carries a wait to the caller: a relayed refusal of
// an answer on another rule that states a Retry-After keeps its own answer and
// states no wait, and so does a delivered refusal of the Hub's for any reason
// but its budget.
func TestOrigination_OnlyARefusalForRoomCarriesAWait(t *testing.T) {
	t.Parallel()
	refusal := func(body string) error {
		e := hubRefusal(http.StatusBadGateway, []byte(body), "yes")
		e.fromHub = true
		e.leg = "dtr-questionnaire-fetch"
		return withHubWait(e, http.Header{"Retry-After": {"7"}})
	}
	for name, row := range map[string]struct {
		err  error
		text string
	}{
		"the recipient's gateway, on authority": {refusal(`{"error":"` + hubReasonRecipientRefusedAnswer + `","rule":"` + RefusalAuthority + `"}`), errAnswerRefusedDelivered},
		"the recipient's gateway, no rule":      {refusal(`{"error":"` + hubReasonRecipientRefusedAnswer + `"}`), errAnswerRefusedDelivered},
		"the Hub, another reason":               {refusal(`{"error":"audit append failed"}`), "the recipient received this request and answered, but its answer was lost on the way back (audit append failed); it may have acted on the request: check its outcome before resending"},
	} {
		t.Run(name, func(t *testing.T) {
			env := newInProcessExchange(t)
			rec := httptest.NewRecorder()
			if !env.originator.relayOriginationError(rec, row.err) {
				t.Fatal("relayOriginationError did not answer")
			}
			wantDeliveredProblem(t, rec, http.StatusBadGateway, deliveredYes, "application/json", row.text)
			if got := rec.Header().Get("Retry-After"); got != "" {
				t.Fatalf("Retry-After %q on a refusal not for room", got)
			}
		})
	}
}
