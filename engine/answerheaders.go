package engine

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	"github.com/SmartHealthNetwork/shn-gateway/internal/contentcoding"
)

// answerHeaderNames are the headers of a participant's answer the network
// carries, as a direct call would, on a 2xx and on any other status alike: each
// describes the answer, and none is an address into its system. A challenge
// (WWW-Authenticate) is not one: a participant's 401 or 403 is about its own
// gateway's credential, and the challenge names its authorization server.
var answerHeaderNames = []string{shnsdk.FrameHeaderETag, shnsdk.FrameHeaderLastModified, shnsdk.FrameHeaderRetryAfter}

// Why a header of an answer was not carried: nothing else leaves one out. A
// value is never judged as a validator or a date.
const (
	// AnswerHeaderValueNotCarriable is a value a frame cannot carry exactly: not
	// an HTTP field value, or not UTF-8 (shnsdk.FrameCarriesHeaderValue).
	AnswerHeaderValueNotCarriable = "value-not-carriable"
	// AnswerHeaderOverFrameLimit is a value the message frame's header segment
	// has no room for.
	AnswerHeaderOverFrameLimit = "over-frame-limit"
	// AnswerHeaderOverAnswerLimit is a header the answer was sealed without:
	// with it, the answer left less than answerHeaderMintMargin under the
	// sealed limit for its token and involved list. A header never costs an
	// answer, and an answer is authorized once.
	AnswerHeaderOverAnswerLimit = "over-answer-limit"
	// AnswerHeaderDecodedFromGzip is a strong ETag of an answer the transport
	// decoded from gzip: it named the coded bytes, not the ones carried.
	AnswerHeaderDecodedFromGzip = "decoded-from-gzip"
)

// addressHeaderNames are the address headers a recipient's gateway states on
// a 2xx answer for the requester's gateway alone (LegResult.AddressHeaders,
// statedAnswer.address): a payer's on a framed DTR operation's answer
// (operationBase, operationAddressTags, read by E-12), and a provider's on its
// answer to a payer's attachment-request Task (taskLocation, read by E-16),
// and a notifier's on its answer on a subscribe leg (statedBase, read by
// E-20, and a create's or an update's subscriptionLocation). None is ever
// written to a participant.
var addressHeaderNames = []string{shnsdk.FrameHeaderOperationBase, shnsdk.FrameHeaderOperationAddressTags, shnsdk.FrameHeaderTaskLocation, shnsdk.FrameHeaderStatedBase, shnsdk.FrameHeaderSubscriptionLocation}

// AnswerHeaderNotCarriedValues is the closed list
// ExchangeRecord.AnswerHeadersNotCarried draws from.
var AnswerHeaderNotCarriedValues = func() []string {
	out := []string{shnsdk.FrameHeaderETag + ":" + AnswerHeaderDecodedFromGzip}
	for _, name := range answerHeaderNames {
		out = append(out, name+":"+AnswerHeaderValueNotCarriable, name+":"+AnswerHeaderOverFrameLimit, name+":"+AnswerHeaderOverAnswerLimit)
	}
	// The address headers a recipient's gateway states, framed for the
	// requester's gateway alone, can be left out the same ways.
	for _, name := range addressHeaderNames {
		out = append(out, name+":"+AnswerHeaderValueNotCarriable, name+":"+AnswerHeaderOverFrameLimit, name+":"+AnswerHeaderOverAnswerLimit)
	}
	// The edit signal, framed to a requester that reads it, is never left out
	// for room (frameAnswer), only as a list longer than a frame states.
	out = append(out, shnsdk.FrameHeaderEdited+":"+AnswerHeaderValueNotCarriable)
	return out
}()

// answerHeadersOf reads the headers the network carries from an answer, of any
// status, and the not-carried record of a strong ETag whose bytes the
// transport decoded.
func answerHeadersOf(resp *http.Response) (map[string]string, []string) {
	var out map[string]string
	var notCarried []string
	for _, name := range answerHeaderNames {
		v := resp.Header.Get(name)
		if v == "" {
			continue
		}
		if name == shnsdk.FrameHeaderETag && resp.Uncompressed && contentcoding.StrongETag(v) {
			notCarried = append(notCarried, name+":"+AnswerHeaderDecodedFromGzip)
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[name] = v
	}
	return out, notCarried
}

// statedAnswer is what an answer states besides its body: the 2xx status, 0
// when it states none, and its headers.
type statedAnswer struct {
	status  int
	headers map[string]string
	// address are the address headers an answer's frame states between the
	// two gateways (addressHeaderNames: a DTR answer's operationBase and
	// operationAddressTags, a Task create's taskLocation): framed with the
	// answer, read by the requester's gateway, and never written to a
	// participant (about leaves them out).
	address map[string]string
	// edits are the registered edits this gateway made on the answer it
	// frames, by id in the order made (relay.Payload.Edits): stated in the
	// frame's edit signal (shnsdk.FrameHeaderEdited) to a requester that
	// declares shnsdk.RequestFrameV1Hdr (editedFrameValue).
	edits []relay.EditID
}

// editedFrameValue is the edit signal an answer's frame states for edits, and
// whether it states one: the ids comma-separated, each from this gateway's
// own record of the answer, and none when there are none. A list
// shnsdk.ParseFrameEdited would not read (more than shnsdk.MaxFrameEdits
// edits) is not stated either, and notCarried records it
// (edited:value-not-carriable).
func editedFrameValue(edits []relay.EditID) (v string, ok bool, notCarried []string) {
	if len(edits) == 0 {
		return "", false, nil
	}
	ids := make([]string, len(edits))
	for i, id := range edits {
		ids[i] = string(id)
	}
	v = strings.Join(ids, ",")
	if _, err := shnsdk.ParseFrameEdited(v); err != nil {
		return "", false, []string{shnsdk.FrameHeaderEdited + ":" + AnswerHeaderValueNotCarriable}
	}
	return v, true, nil
}

// builtAnswer is what an answer this gateway built states: 200 and no header.
var builtAnswer = statedAnswer{status: http.StatusOK}

// about returns the answer's headers that still describe p: a registered edit
// of the body drops the ones its row names.
func (a statedAnswer) about(p relay.Payload) map[string]string {
	out := maps.Clone(a.headers)
	for _, id := range p.Edits() {
		for _, name := range relay.EditDropsAnswerHeaders(relayEdits, id) {
			delete(out, name)
		}
	}
	return out
}

// writableAnswerHeaders splits headers into those that can be carried and the
// not-carried record of those that cannot, in name order. It also reads what a
// peer's frame states: a decoder keeps a value as it came.
func writableAnswerHeaders(headers map[string]string) (map[string]string, []string) {
	out := make(map[string]string, len(headers))
	var notCarried []string
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		if !shnsdk.FrameCarriesHeaderValue(headers[name]) {
			notCarried = append(notCarried, name+":"+AnswerHeaderValueNotCarriable)
			continue
		}
		out[name] = headers[name]
	}
	return out, notCarried
}

// encodeAnswerFrame frames an answer with its base headers and as many of
// extra as the frame has room for, leaving out the largest until it fits: a
// header that cannot be carried never costs the answer its frame, and with it
// its status. It reports what it left out; base alone over the limit is
// shnsdk.ErrFrameHeaderTooLarge.
func encodeAnswerFrame(status int, base, extra map[string]string, payload []byte) ([]byte, []string, error) {
	headers := maps.Clone(base)
	maps.Copy(headers, extra)
	remaining := slices.Sorted(maps.Keys(extra))
	var notCarried []string
	for {
		framed, err := shnsdk.EncodeHTTPFrameHeaders(status, headers, payload)
		if !errors.Is(err, shnsdk.ErrFrameHeaderTooLarge) || len(remaining) == 0 {
			return framed, notCarried, err
		}
		largest := slices.MaxFunc(remaining, func(a, b string) int { return len(extra[a]) - len(extra[b]) })
		delete(headers, largest)
		remaining = slices.DeleteFunc(remaining, func(name string) bool { return name == largest })
		notCarried = append(notCarried, largest+":"+AnswerHeaderOverFrameLimit)
	}
}

// writeRelayedAnswer writes a peer's answer to this gateway's own participant
// with what the answer states, for each header that still describes p and can
// be written. An unframed answer states a 200 and no header. It reports
// whether the answer was delivered: false when its transmit was refused and
// this gateway's fault written instead.
func (g *Gateway) writeRelayedAnswer(w http.ResponseWriter, answer statedAnswer, contentType string, p relay.Payload, k relay.Key) bool {
	headers, notCarried := writableAnswerHeaders(answer.about(p))
	if !g.writeAnswer(w, relayedAnswerStatus(answer.status), contentType, headers, p, k) {
		return false
	}
	for _, value := range notCarried {
		exchangeOfWriter(w).answerHeaderNotCarried(value)
	}
	return true
}
