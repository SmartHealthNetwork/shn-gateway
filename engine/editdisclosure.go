package engine

import (
	"net/http"
	"slices"
	"strings"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// EditedHeader names, on an answer the gateway writes to its own
// participant's system, each registered edit it made to that answer which the
// network discloses there: the edit's published name (relay.EditName), then,
// when the edit changed content an in-payload signature covers,
// `; signed="<carriers>"`, the signatures by carrier as a SignedContentError
// names them, comma-separated. One value per edit; absent when no disclosed
// edit was made.
const EditedHeader = "X-SHN-Edited"

// headerDisclosedEdits are the registered edits EditedHeader names: the PAS
// pend's and the attachment-request Task's return-path re-keys, and the
// adaptive address's re-key and restore, made even on signed content, so a
// failed signature check on the participant's side has an explanation; and
// the attachment-request Task's Location (E-16), a header the provider's
// system did not write; and a topic Subscription's channel re-key (E-19), made
// even on signed content, and its url search re-key (E-21), each a change of a
// payer's request the provider's system did not see sent; and on the
// subscriber's answer, the restore of its Subscriptions (E-20), made even on
// signed content, and a create's or update's Location (E-23), a header the
// notifier's system did not write; and on a CDex Task notification the payer's
// gateway delivers, the re-key of its addresses into the provider's server
// (E-17), made even on signed content.
var headerDisclosedEdits = []relay.EditID{relay.EditPASPendReturnRekey, relay.EditCDexTaskReturnRekey, relay.EditDTRAdaptiveAddressRekey, relay.EditDTRAdaptiveAddressRestore, relay.EditCDexTaskLocationRekey,
	relay.EditSubscriptionEndpointRekey, relay.EditSubscriptionURLSearchRekey, relay.EditSubscriptionEndpointRestore, relay.EditSubscriptionLocationRekey,
	relay.EditCDexTaskNotificationAddressRekey, relay.EditPASNotifiedReturnRekey}

// setEditedHeader adds EditedHeader for each disclosed edit p carries, in the
// order headerDisclosedEdits lists them, whatever order they were made in. The
// signatures p names (SignedEdited) are its body edits': a header edit
// changes no byte of the body, so it names none.
func setEditedHeader(h http.Header, p relay.Payload) {
	made := p.Edits()
	for _, id := range headerDisclosedEdits {
		if !slices.Contains(made, id) {
			continue
		}
		name, ok := relay.EditName(relayEdits, id)
		if !ok {
			name = string(id)
		}
		if signed := p.SignedEdited(); len(signed) > 0 && !headerEdit(id) {
			name += `; signed="` + strings.Join(signed, ", ") + `"`
		}
		h.Add(EditedHeader, name)
	}
}

// errAnswerEditedMalformed is the refusal of an answer whose frame states an
// edit signal (shnsdk.FrameHeaderEdited) that is not a comma-separated list
// of tokens (readStatedEdited): malformed framing between the two gateways.
const errAnswerEditedMalformed = "response frame states an edit signal that is not a list of edit ids"

// maxStatedEditedBytes bounds the edit signal an answer's frame states: the
// most this gateway discloses as stated, even of a list it cannot parse.
const maxStatedEditedBytes = 1024

// errAnswerEditedTooLong is the refusal of an answer whose frame states an
// edit signal longer than maxStatedEditedBytes.
const errAnswerEditedTooLong = "response frame states an edit signal longer than 1024 bytes"

// readStatedEdited reads the edit signal an answer's frame states (v), by its
// structure alone. A list shnsdk.ParseFrameEdited reads is ids: the edits by
// id. A list of tokens it does not read (more than shnsdk.MaxFrameEdits, an id
// in a form the reading gateway does not know, one given twice) is notParsed: each
// token as stated, so an edit the network made still reaches the
// participant's system when this gateway cannot name it, and an answering
// gateway of a later release that states more, or another id form, never has
// its answers refused here. cause names the refusal of a value that is not a
// comma-separated list of tokens (an empty element, whitespace, a character
// outside a token) or is longer than maxStatedEditedBytes: malformed framing,
// refused on integrity. An empty value states none.
func readStatedEdited(v string) (ids, notParsed []string, cause string) {
	if v == "" {
		return nil, nil, ""
	}
	if len(v) > maxStatedEditedBytes {
		return nil, nil, errAnswerEditedTooLong
	}
	if ids, err := shnsdk.ParseFrameEdited(v); err == nil {
		return ids, nil, ""
	}
	tokens := strings.Split(v, ",")
	for _, tok := range tokens {
		if tok == "" || strings.IndexFunc(tok, func(r rune) bool { return !isTokenChar(r) }) >= 0 {
			return nil, nil, errAnswerEditedMalformed
		}
	}
	return nil, tokens, ""
}

// isTokenChar reports whether r is an HTTP token character (RFC 9110 tchar).
func isTokenChar(r rune) bool {
	return r < 0x80 && strings.IndexByte("!#$%&'*+-.^_`|~0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ", byte(r)) >= 0
}

// unregisteredEdits are the ids of ids this gateway's registry does not hold.
func unregisteredEdits(ids []string) []string {
	var out []string
	for _, id := range ids {
		if _, ok := relay.EditName(relayEdits, relay.EditID(id)); !ok {
			out = append(out, id)
		}
	}
	return out
}

// setStatedEditsHeader adds EditedHeader for each edit the answering side's
// gateway stated it made on p (ExchangeRecord.AnswerEditsStated), in the order
// stated, before this gateway's own (setEditedHeader): the edit's published
// name when this gateway's registry holds it, its id as stated when it does
// not. An answer this gateway built in place of the participant's carries
// none: the edits were made on an answer it does not relay. It reports
// whether it disclosed any.
func setStatedEditsHeader(h http.Header, stated []string, p relay.Payload) bool {
	if !isRelayedAnswer(p) {
		return false
	}
	for _, id := range stated {
		name, ok := relay.EditName(relayEdits, relay.EditID(id))
		if !ok {
			name = id
		}
		h.Add(EditedHeader, name)
	}
	return len(stated) > 0
}

// setNotParsedEditsHeader adds EditedHeader once for the tokens of an edit
// signal this gateway could not parse (readStatedEdited), as stated and in the
// order stated, comma-separated in one field value (one line, however many
// tokens), after this gateway's own: an edit the network made reaches the
// participant's system even when this gateway cannot name it. An answer this
// gateway built carries none. It reports whether it disclosed any.
func setNotParsedEditsHeader(h http.Header, tokens []string, p relay.Payload) bool {
	if !isRelayedAnswer(p) || len(tokens) == 0 {
		return false
	}
	h.Add(EditedHeader, strings.Join(tokens, ","))
	return true
}

// isRelayedAnswer reports whether p is the participant's answer as relayed or
// edited, not one this gateway built in its place.
func isRelayedAnswer(p relay.Payload) bool {
	o := p.Ownership()
	return o == relay.OwnershipRelayed || o == relay.OwnershipEdited
}

// headerEdit reports whether the registry's row for id is a header edit
// (relay.EditKindSetHeader).
func headerEdit(id relay.EditID) bool {
	return slices.ContainsFunc(relayEdits, func(e relay.Edit) bool { return e.ID == id && e.Kind == relay.EditKindSetHeader })
}
