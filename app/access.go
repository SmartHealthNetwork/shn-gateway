//go:build !shn_coreonly

package app

import (
	"encoding/json"
	"time"

	"github.com/SmartHealthNetwork/shn-gateway/diagnostics"
	engine "github.com/SmartHealthNetwork/shn-gateway/engine"
)

// accessLinePrefix begins the one log line a gateway writes per exchange.
const accessLinePrefix = "gateway: access: "

// accessLineFor renders an exchange record as its access line.
func accessLineFor(r engine.ExchangeRecord) diagnostics.AccessLine {
	line := diagnostics.AccessLine{
		Time: r.Start.UTC(), CorrelationID: r.CorrelationID, Trace: r.Trace, CallID: r.CallID,
		Direction: r.Direction, Route: r.Route, Method: r.Method, Exchange: r.Exchange, Operation: r.Operation,
		ContractLine: r.ContractLine, AnswerLine: r.AnswerLine, IssuerMatch: r.IssuerMatch, LineCarried: r.LineCarried, Sender: r.Sender, Recipient: r.Recipient,
		RequestCiphertextHash: r.RequestCiphertextHash, ResponseCiphertextHash: r.ResponseCiphertextHash,
		Outcome: r.Outcome, Status: r.Status, LatencyMs: r.Latency.Milliseconds(),
		Findings:   diagnostics.AccessFindings{Count: r.Findings.Count, Refused: r.Findings.Refused, Kinds: r.Findings.Kinds, Deferred: r.Findings.Deferred},
		RelayEdits: r.Edits, Ownership: r.Ownership, Builder: r.Builder, HubDelivered: r.HubDelivered,
		RequestEdits: r.RequestEdits, AnswerOwnership: r.AnswerOwnership, AnswerBuilder: r.AnswerBuilder, AnswerEdits: r.AnswerEdits,
		EditsNotMade:             r.EditsNotMade,
		AnswerHeadersNotCarried:  r.AnswerHeadersNotCarried,
		RequestHeadersNotCarried: r.RequestHeadersNotCarried,
		AnswerEditsStated:        r.AnswerEditsStated,
		AnswerEditsUnregistered:  r.AnswerEditsUnregistered,
		AnswerEditsNotParsed:     r.AnswerEditsNotParsed,
		ReadsFailed:              r.ReadsFailed,
	}
	if r.Outcome == engine.ExchangeRefused {
		line.Refusal = &diagnostics.AccessRefusal{By: r.RefusedBy, Rule: r.Rule, Stage: r.RefusalStage, Reason: r.RefusalReason}
	}
	if b := r.Backend; b != nil {
		line.Backend = &diagnostics.AccessBackend{Status: b.Status, LatencyMs: b.Latency.Milliseconds(), ErrorClass: b.ErrorClass, Calls: r.BackendCalls}
		for _, rs := range r.BackendResends {
			line.Backend.Resends = append(line.Backend.Resends, diagnostics.AccessResend{Reason: rs.Reason, Challenge: rs.Challenge})
		}
		line.Backend.Redirects = r.BackendRedirects
	}
	if st := r.Stages; st != nil {
		line.Stages = &diagnostics.AccessStages{
			UnwrapMs: st.Unwrap.Milliseconds(), ReadsMs: st.Reads.Milliseconds(), ForwardMs: st.Forward.Milliseconds(),
			ValidateMs: st.Validate.Milliseconds(), SealMs: st.Seal.Milliseconds(), LedgerMs: st.Ledger.Milliseconds(),
			WriteMs: st.Write.Milliseconds(),
		}
	}
	if n := r.Network; n != nil {
		line.Network = &diagnostics.AccessNetwork{LatencyMs: n.Latency.Milliseconds(), Calls: n.Calls}
	}
	line.AnswerError = r.AnswerError
	line.AuthorizeError = r.AuthorizeError
	line.InvolvedOmitted = r.InvolvedOmitted
	line.InvolvedSummaryNotSent = r.InvolvedSummaryNotSent
	if b := r.RequesterBinding; b != nil {
		line.RequesterBinding = &diagnostics.AccessRequesterBinding{
			Binding: b.Binding, Involvement: b.Involvement, Unbound: b.Unbound,
			Outcome: b.Outcome, RefusedBy: b.RefusedBy, Status: b.Status, NotSent: b.NotSent, Resent: b.Resent,
			ResentConnection: b.ResentConnection,
		}
	}
	return line
}

// accessHook returns the engine.Config.ExchangeObserved consumer that writes
// each exchange's access line with logf, always, and, when emit is set (the
// gateway's diagnostic capture is configured), publishes the same line as a
// metadata-only diagnostics event.
func accessHook(logf func(string, ...any), emit func(diagnostics.Event) bool, clock func() time.Time) func(engine.ExchangeRecord) {
	return func(r engine.ExchangeRecord) {
		line := accessLineFor(r)
		b, err := json.Marshal(line)
		if err != nil {
			return
		}
		logf("%s%s", accessLinePrefix, b)
		if emit == nil {
			return
		}
		emit(diagnostics.Event{
			Time: clock(), Kind: diagnostics.KindAccess, CallID: line.CallID, CorrelationID: line.CorrelationID,
			RequestCiphertextHash: line.RequestCiphertextHash, Sender: line.Sender, Recipient: line.Recipient,
			LegType: line.Exchange, ContractLine: line.ContractLine, Status: line.Status,
			DurationNanos: r.Latency.Nanoseconds(), Detail: string(b),
		})
	}
}
