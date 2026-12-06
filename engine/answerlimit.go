package engine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"sync"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// answerlimit.go holds an answer to the limit its requester reads.
// A requester states the largest answer envelope it reads on every request
// (shnsdk.AnswerMaxBytesHeader); the Hub forwards the limit it reads that as,
// and the recipient's gateway holds its system's answer to it. A value that
// is absent or unreadable reads as 8 MiB, the limit every released requester
// has, and one above the leg's own limit as the leg's
// (shnsdk.EffectiveAnswerLimit). An answer over 8 MiB, at either gateway,
// takes the body budget large request envelopes take (bodybudget.go), so the
// two share one bound.

// answerSizeRule is the rule every refusal of an answer for its size, or for
// the room to hold it, is recorded and attested under: limit, the rule of a
// bound the network itself sets, never routing. This constant is the one place
// the label is set. A gateway before shn-gateway v1.19.0 attested such a refusal
// on routing, as it attests a refusal of its system's cross-origin redirect;
// the Hub relays neither's text, so a requester reads a routing refusal of an
// answer as neither (relayOriginationError), never guessing which.
const answerSizeRule = RefusalLimit

// refusalAnswerAtCapacity is a gateway's refusal of an answer over 8 MiB it
// has no room to hold now. The answer was given, so it is refused as
// delivered, with a wait (bodyBudgetRetryAfter), never as not acted on.
const refusalAnswerAtCapacity = "large answer refused: this gateway holds as many as it can"

// errAnswerAtCapacityDelivered is the requester's gateway's answer to its
// caller when the recipient's gateway refused its system's answer for the room
// to hold it: delivered, so the caller checks before resending, with the wait
// (Retry-After) the recipient's gateway stated.
const errAnswerAtCapacityDelivered = "the recipient received this request and answered, but its gateway had no room to hold the answer now; it may have acted on the request: check its outcome before resending"

// errAnswerHeldNoRoom is the requester's gateway's answer to its caller when
// it had no room itself to hold the recipient's answer now.
const errAnswerHeldNoRoom = "the recipient received this request and answered, but this gateway had no room to hold the answer now; it may have acted on the request: check its outcome before resending"

// errAnswerAtCapacity is a participant's system answering over 8 MiB when
// this gateway has no room to hold the answer.
var errAnswerAtCapacity = errors.New(refusalAnswerAtCapacity)

// answerAllowance is the limit a recipient's gateway holds its system's answer
// to on one inbound leg, and the budget it takes for an answer over 8 MiB. It
// lives on the leg's context from the leg's arrival until its answer is
// written (handleInbound).
type answerAllowance struct {
	// envelope is the effective limit of the sealed answer's envelope: what
	// the Hub reads for this leg's requester.
	envelope int
	// stated is the value the Hub stated, bounded, for the log line of a
	// refusal (logAnswerRefused): never read for anything else.
	stated string
	budget *bodyBudget

	mu      sync.Mutex
	release []func()
	// closed: the leg's answer is written and its budget given back; any
	// later take holds nothing, so nothing can outlive the leg.
	closed bool
}

type answerAllowanceKey struct{}

// withAnswerAllowance returns ctx carrying the answer limit for leg that the
// Hub stated on r, and the release of whatever budget the answer takes, which
// the caller defers until the answer is written.
func (g *Gateway) withAnswerAllowance(ctx context.Context, r *http.Request, leg string) (context.Context, func()) {
	stated := r.Header.Get(shnsdk.AnswerMaxBytesHeader)
	a := &answerAllowance{
		envelope: shnsdk.EffectiveAnswerLimit(leg, stated),
		stated:   stated[:min(len(stated), maxStatedLogged)],
		budget:   g.bodies,
	}
	return context.WithValue(ctx, answerAllowanceKey{}, a), a.free
}

// maxStatedLogged bounds how much of a stated limit a log line repeats: a
// readable one has at most 19 digits.
const maxStatedLogged = 32

// logAnswerRefused is the log line of a refusal of an answer for its size or
// for the room to hold it: the leg, the effective envelope limit and the body
// limit, what the requester stated, and how many bytes were read. The
// exchange record keeps only the rule and the status: an operator
// reads the bound from the leg and the stated limit.
func logAnswerRefused(leg, why string, envelope, body int, stated string, read int64, correlation string) {
	log.Printf("gateway: %s answer refused: %s (answer limit %d bytes, body limit %d, requester stated %q, %d bytes read) (correlation %s)",
		leg, why, envelope, body, stated, read, boundedID(correlation))
}

// logResponderAnswerRefused logs a responder's refusal of its system's answer
// for size or room, with what was read (upstreamFailure.answerRead).
func logResponderAnswerRefused(ctx context.Context, leg, why, correlation string, err error) {
	var read int64
	if uf := (*upstreamFailure)(nil); errors.As(err, &uf) {
		read = uf.answerRead
	}
	logAnswerRefused(leg, why, answerEnvelopeLimit(ctx), answerBodyLimit(ctx, leg), answerStated(ctx), read, correlation)
}

// answerStated is the limit the Hub stated on ctx's leg, as logged.
func answerStated(ctx context.Context) string {
	if a := answerAllowanceOf(ctx); a != nil {
		return a.stated
	}
	return ""
}

// countingReader counts the bytes read through it.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func answerAllowanceOf(ctx context.Context) *answerAllowance {
	a, _ := ctx.Value(answerAllowanceKey{}).(*answerAllowance)
	return a
}

// answerEnvelopeLimit is the limit of the sealed answer's envelope on ctx's
// leg: 8 MiB where nothing states one.
func answerEnvelopeLimit(ctx context.Context) int {
	if a := answerAllowanceOf(ctx); a != nil {
		return a.envelope
	}
	return shnsdk.MaxResponseBytes
}

// answerBodyLimit is the largest answer body a recipient's gateway reads from
// its system on ctx's leg: the smaller of the leg's body limit and the
// effective envelope limit. 8 MiB whenever the requester reads 8 MiB.
func answerBodyLimit(ctx context.Context, leg string) int {
	return min(shnsdk.MaxResponseBodyBytesFor(leg), answerEnvelopeLimit(ctx))
}

// take holds the budget for one answer over 8 MiB on ctx's leg: the
// effective envelope limit, until the leg's answer is written. False means no
// room, and nothing is held. With no allowance (a leg read outside
// handleInbound) nothing is held, as before.
func takeAnswerBudget(ctx context.Context) bool {
	a := answerAllowanceOf(ctx)
	if a == nil || a.budget == nil {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return false
	}
	release, ok := a.budget.acquire(int64(a.envelope))
	if !ok {
		return false
	}
	a.release = append(a.release, release)
	return true
}

func (a *answerAllowance) free() {
	a.mu.Lock()
	release := a.release
	a.release, a.closed = nil, true
	a.mu.Unlock()
	for _, f := range release {
		f()
	}
}

// readLargeAnswer reads an answer body to limit, taking the budget once it is
// over 8 MiB, through hold. An answer at or under 8 MiB is never counted. One
// whose stated length is over limit is refused for size before any of it is
// read or any budget is taken; one that states a length over 8 MiB takes the
// budget before it is read; one that states none is read to 8 MiB uncounted
// first. A refusal for room is errNoRoom, with nothing more read.
func readLargeAnswer(body io.Reader, contentLength, limit int64, hold func() bool, errNoRoom error) ([]byte, error) {
	if limit <= shnsdk.MaxResponseBytes {
		return readCapped(body, limit)
	}
	if contentLength > limit {
		return nil, &http.MaxBytesError{Limit: limit}
	}
	if contentLength > shnsdk.MaxResponseBytes {
		if !hold() {
			return nil, errNoRoom
		}
		return readCapped(body, limit)
	}
	head, err := io.ReadAll(io.LimitReader(body, shnsdk.MaxResponseBytes+1))
	if err != nil || len(head) <= shnsdk.MaxResponseBytes {
		return head, err
	}
	if !hold() {
		return nil, errNoRoom
	}
	return readCapped(io.MultiReader(bytes.NewReader(head), body), limit)
}

// answerBodyOver reports whether an opened answer's body is over limit: a
// framed answer's body, whatever its status, or a bare answer whole. A frame
// that does not decode is left to the caller's own check.
func answerBodyOver(payload []byte, limit int) bool {
	if !shnsdk.IsFramed(payload) {
		return len(payload) > limit
	}
	_, body, err := shnsdk.DecodeHTTPFrame(payload)
	return err == nil && len(body) > limit
}

// answerHold is the body budget a requester's gateway holds for one leg's
// answer over 8 MiB, from its read until the leg's round trip returns.
type answerHold struct {
	budget      *bodyBudget
	limit       int64
	leg         string
	correlation string
	release     func()
}

// correlationID is the leg's correlation, as its log lines name it.
func (h *answerHold) correlationID() string {
	if h == nil {
		return ""
	}
	return h.correlation
}

// legName is the leg the hold is for, as its log lines name it.
func (h *answerHold) legName() string {
	if h == nil {
		return ""
	}
	return h.leg
}

// take holds the budget for the leg's whole answer limit; false means no room.
func (h *answerHold) take() bool {
	if h == nil || h.budget == nil {
		return true
	}
	release, ok := h.budget.acquire(h.limit)
	if !ok {
		return false
	}
	h.release = release
	return true
}

func (h *answerHold) free() {
	if h != nil && h.release != nil {
		h.release()
		h.release = nil
	}
}
