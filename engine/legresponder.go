package engine

import (
	"context"
	"net/http"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
)

// LegResponder is the per-leg payer CONTENT seam (FHIR-in / FHIR-out). The engine
// owns authority (the A/B inbound fences + the C outbound fence), sealing, edge
// $validate, and audit; the connector owns content only — the decision and the
// response FHIR.
//
// leg is the inbound TransactionType. corrID + subjectPCI are engine-owned,
// leg-invariant authority outputs the connector needs for builders/Store keys
// (subjectPCI is the payer's own binding of the member the request names — its record,
// else the one derived from the request — never the leg token's subject; the connector
// never resolves it). requestFHIR is
// the already-opened, already-authority-fenced request plaintext.
type LegResponder interface {
	Handle(ctx context.Context, leg, corrID, subjectPCI string, requestFHIR []byte) (LegResult, error)
}

// LegResult is what a LegResponder returns.
type LegResult struct {
	// Response is the answer sealed back to the requester. Its ownership says
	// whose message it is: relay.Exact (or an edit) for the participant's own
	// answer, relayed; relay.Authored for a message this gateway built. The
	// engine checks it against the leg's ownership table before it is fenced,
	// $validated or sent. Its ContentType is the answer's media type.
	//
	// On a non-2xx Status, a set Response is the participant's application
	// error, relayed; an unset Response means the gateway (or the connector)
	// refuses, and Message is the refusal text.
	Response relay.Payload
	// AnswerStatus is the 2xx status the participant's system answered a
	// relayed Response with, carried to the requester as it was given. 0 is
	// 200, and an answer this gateway built is always 200.
	AnswerStatus int
	// AnswerHeaders are the headers the network carries of the participant's
	// answer, as it gave them: of a relayed Response, and of its application
	// error on a non-2xx Status. An answer or a refusal this gateway built
	// states none.
	AnswerHeaders map[string]string
	// AddressHeaders are the address headers a recipient's gateway states on
	// a 2xx answer (addressHeaderNames): a payer's on a framed DTR operation's
	// answer (operationBase, operationAddressTags), a provider's on its answer
	// to a payer's Task (taskLocation), framed for the requester's gateway
	// only: never written to a participant.
	AddressHeaders map[string]string
	Status         int          // connector-signalled HTTP outcome (409/422); 0 = proceed
	Message        string       // body for a non-zero Status
	Commit         func() error // NON-FHIR durable state (Store writes); fired after buildResponseLeg, before writeLeg; error => 502
	Rollback       func()       // undo a claim acquired in Handle; engine arms defer-rollback-unless-committed
	// ResponseSubjectForeign identifies the payer's patient namespace. The full
	// graph must remain internally subject-consistent; it is not compared with
	// the request's SHN member id.
	ResponseSubjectForeign bool
}

// ResponseRelayed reports whether the answer is the participant's own message
// (relayed, possibly with registered edits) rather than one this gateway
// built. Relayed bytes are neither certified nor stamped by this gateway.
func (r LegResult) ResponseRelayed() bool {
	o := r.Response.Ownership()
	return o == relay.OwnershipRelayed || o == relay.OwnershipEdited
}

// answerStatus is the status the answer is framed with: the participant's own
// 2xx for an answer relayed from its system, 200 for one this gateway built.
func (r LegResult) answerStatus() int {
	if r.ResponseRelayed() && r.AnswerStatus/100 == 2 {
		return r.AnswerStatus
	}
	return http.StatusOK
}

// stated is what the answer is framed as stating: its status, and for an
// answer relayed from the participant's system the headers it gave.
func (r LegResult) stated() statedAnswer {
	answer := statedAnswer{status: r.answerStatus()}
	if r.ResponseRelayed() && r.AnswerStatus/100 == 2 {
		answer.headers = statedAnswer{headers: r.AnswerHeaders}.about(r.Response)
		answer.address = r.AddressHeaders
	}
	return answer
}

// ResponseContentType is the answer's media type.
func (r LegResult) ResponseContentType() string { return r.Response.ContentType() }
