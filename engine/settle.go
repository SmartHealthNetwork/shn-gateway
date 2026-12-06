package engine

// callFacts are what a call's record knows when it settles its outcome: the
// status answered, whether the handler panicked, the outcome its sites
// settled (decided) and the rule of a check that refused after it
// (refusing), and what became of its calls to the participant's system.
type callFacts struct {
	status   int
	panicked bool
	// self is the party this gateway is.
	self string
	// outcome, by, rule, stage and reason are the settled outcome (decided).
	outcome, by, rule, stage string
	reason                   refusalReason
	// guardRule, guardStage and guardReason name a check that refused after
	// the last settled outcome (refusing).
	guardRule, guardStage string
	guardReason           refusalReason
	// backendFailed: a call to the participant's system did not answer
	// usably. backendCancelled: one was cut short because the request ended.
	backendFailed, backendCancelled bool
}

// settledCall is a call's settled outcome: the refusing party, rule, a
// fidelity refusal's stage and a refusal's reason when the outcome is
// refused.
type settledCall struct {
	outcome, by, rule, stage string
	reason                   refusalReason
}

// settleCall settles a call's outcome from its facts. It is the one
// settlement: the exchange record's (emitExchange) and the mark a refusal
// this gateway writes carries on the wire (refusalMarkOf), so the two never
// disagree.
func settleCall(f callFacts) settledCall {
	s := settledCall{f.outcome, f.by, f.rule, f.stage, f.reason}
	ok := f.status/100 == 2
	switch {
	case f.panicked:
		s = settledCall{outcome: ExchangeOther}
	case f.guardRule != "" && !ok:
		// A check refused after the last settled outcome, and the answer
		// says so.
		s = settledCall{ExchangeRefused, f.self, f.guardRule, f.guardStage, f.guardReason}
	case s.outcome == ExchangeAnswered && !ok:
		// The leg was answered, and this gateway answered its caller with an
		// error anyway: its own refusal, on a rule nothing named.
		s = settledCall{outcome: ExchangeRefused, by: f.self, rule: ExchangeOther}
	case s.outcome != "":
	case ok:
		s.outcome = ExchangeAnswered
	case f.status/100 == 4:
		s.outcome, s.by, s.rule, s.reason = ExchangeRefused, f.self, ExchangeOther, ""
	default:
		s.outcome = ExchangeOther
	}
	if s.outcome == ExchangeRefused && (s.by == "" || s.by == f.self) && (s.rule == "" || s.rule == ExchangeOther) && f.backendFailed {
		// This gateway answered with its own refusal, naming no rule, because
		// its participant's system did not answer usably (its service listing
		// could not be read, or its error answer could not be sent to a
		// requester without a message frame): the failure is upstream.
		s.outcome, s.by, s.rule = ExchangeUpstreamError, "", ""
	}
	if f.backendCancelled && s.outcome != ExchangeAnswered {
		// A call to the participant's system was cut short because the
		// request ended: whatever refused it, it was not that system.
		s.outcome, s.by, s.rule = ExchangeOther, "", ""
	}
	return s
}
