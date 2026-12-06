package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
)

// RefusalHeader marks an answer this network gave itself, never a
// participant's: every error answer a gateway builds (writeRefusal) carries
// it, naming its mark (RefusalMarks), and an answer a gateway carries from a
// participant never does (its headers are allowlisted). A requester tells a
// network refusal from its counterpart's by this header, never by the body's
// text.
const RefusalHeader = "X-SHN-Refusal"

// refusalSystem is the system of the coding an OperationOutcome a gateway
// builds names its mark with, on its first issue's details.
const refusalSystem = "tag:smarthealthnetwork.org,2026:network/refusal"

// The marks that name no network rule: the network's gateway answered, but
// not on one of its primitives.
const (
	// RefusalMarkParticipantSystem: a participant's own system, the
	// requester's or its counterpart's, did not answer usably (the record's
	// upstream-error).
	RefusalMarkParticipantSystem = "participant-system"
	// RefusalMarkUnreachable: the network could not reach the next party,
	// the Hub, the Authorization Framework or the recipient's gateway, or
	// got no answer from it (none in time, or its connection failed after
	// the request was sent), or the recipient's gateway took no action
	// because it does not know the requester's gateway yet (the record's
	// unreachable).
	RefusalMarkUnreachable = "unreachable"
	// RefusalMarkFault: a network component that was reached failed itself
	// (the record's other), or refused on no rule the mark can name.
	RefusalMarkFault = "fault"
)

// RefusalMarks is the closed set of marks RefusalHeader and the refusal
// coding carry: every refusal rule the exchange record names (RefusalRules
// without other), then the three that name none. "other" is never a mark.
var RefusalMarks = func() []string {
	var marks []string
	for _, r := range RefusalRules {
		if r != ExchangeOther {
			marks = append(marks, r)
		}
	}
	return append(marks, RefusalMarkParticipantSystem, RefusalMarkUnreachable, RefusalMarkFault)
}()

// isRefusalRule reports whether rule is one of the record's closed refusal
// rules other than other.
func isRefusalRule(rule string) bool {
	for _, r := range RefusalRules {
		if r == rule && r != ExchangeOther {
			return true
		}
	}
	return false
}

// refusalMark is the mark of a call settled s: a refusal's rule, a
// participant system's failure, the network unable to reach the next party
// or to get its answer, or its own fault. unnamed reports a refusal that named no rule, marked a
// fault: a gap to name, never a mark of its own.
func refusalMark(s settledCall) (mark string, unnamed bool) {
	switch s.outcome {
	case ExchangeRefused:
		if isRefusalRule(s.rule) {
			return s.rule, false
		}
		return RefusalMarkFault, true
	case ExchangeUpstreamError:
		return RefusalMarkParticipantSystem, false
	case ExchangeUnreachable:
		return RefusalMarkUnreachable, false
	}
	return RefusalMarkFault, false
}

// marksBody reports whether an answer written under x names its mark in its
// body too (markRefusal): every recorded route's does, and so
// does one written past every recorder (a handler driven directly; every
// mounted route has one); a route that keeps no record (markOnly) keeps its
// body and content type, and is marked by RefusalHeader alone.
func (x *exchangeRecorder) marksBody() bool {
	if x == nil {
		return true
	}
	var only bool
	x.with(func() { only = x.markOnly })
	return !only
}

// settledFor is the call settled as it would be were it to answer status
// now, as its record will be (settleCall). ok is false with no recorder.
func (x *exchangeRecorder) settledFor(status int) (s settledCall, route string, ok bool) {
	if x == nil {
		return settledCall{}, "", false
	}
	x.with(func() {
		backendFailed := x.rec.Backend != nil && x.rec.Backend.ErrorClass != "" && x.rec.Backend.ErrorClass != BackendCancelled
		s = settleCall(callFacts{
			status: status, self: x.self,
			outcome: x.outcome, by: x.party, rule: x.rule, stage: x.refusalStage, reason: x.reason,
			guardRule: x.guardRule, guardStage: x.guardStage, guardReason: x.guardReason,
			backendFailed: backendFailed, backendCancelled: x.cut,
		})
		route = x.rec.Route
	})
	return s, route, true
}

// refusalMarkOf is the mark of the error answer status about to be written
// on w, read from the call's settlement: the one its record holds
// (settleCall), or, on a route that keeps none, the one its mark-only
// recorder settles (markRefusals). A refusal that named no rule is marked a
// fault and logged with its route, so the site is found and named; it is
// counted by the record's refusals on rule other.
func refusalMarkOf(w http.ResponseWriter, status int, v any) string {
	x := exchangeOfWriter(w)
	s, route, ok := x.settledFor(status)
	if !ok {
		// Written past every route's recorder (a handler driven directly):
		// nothing settled, so the network's own fault.
		if status < http.StatusInternalServerError {
			log.Printf("gateway: refusal %d named no rule outside any route's record: marked %s", status, RefusalMarkFault)
			if seen := unnamedRefusalSeen; seen != nil {
				seen("", status, ExchangeOther, "", v)
			}
		}
		return RefusalMarkFault
	}
	site := x.takeNoRuleSite()
	mark, unnamed := refusalMark(s)
	if unnamed {
		by := s.by
		if by == "" {
			by = ExchangeOther
		}
		log.Printf("gateway: refusal %d on route %s by %s named no rule: marked %s", status, route, by, mark)
		if seen := unnamedRefusalSeen; seen != nil {
			seen(route, status, by, site, v)
		}
	}
	return mark
}

// noRuleSite names a site that writes a refusal naming no rule by design
// (namesNoRule), so the package's tests tell it from a site that has yet to
// name its rule.
type noRuleSite string

// siteRecipientRefusal: a recipient's gateway refused the forward at its
// edge, or refused to send its answer, and the Hub's answer names no rule of
// that refusal, so the requester's gateway cannot name one.
const siteRecipientRefusal noRuleSite = "recipient-refusal"

// namesNoRule declares that the next refusal written under x names no rule
// by design, at site. The write takes the declaration (refusalMarkOf), so it
// covers that one refusal only: one written after it is undeclared.
func (x *exchangeRecorder) namesNoRule(site noRuleSite) {
	if x == nil {
		return
	}
	x.with(func() { x.noRuleSite = site })
}

// takeNoRuleSite returns the declared site (namesNoRule) and clears it.
func (x *exchangeRecorder) takeNoRuleSite() (site noRuleSite) {
	if x == nil {
		return ""
	}
	x.with(func() { site, x.noRuleSite = x.noRuleSite, "" })
	return site
}

// unnamedRefusalSeen, when set (by the package's tests), is told of every
// refusal marked a fault because it named no rule, with the site that
// declared it (namesNoRule), or none: the test run fails on one no site
// declared, so every refusal site its rows reach names its rule.
// Nil outside tests.
var unnamedRefusalSeen func(route string, status int, by string, site noRuleSite, v any)

// markRefusals mounts h, a route that keeps no exchange record of its own
// (discovery, configuration, the token endpoint, or a route whose handler
// records its exchange itself), under a recorder that is never emitted: the
// rule a refusal on it settles (routeScopeRefused's authentication and
// authority among them) marks its answer, as on a route that keeps one
// (refusalMarkOf), by RefusalHeader alone (marksBody). A handler that records its exchange itself puts its own
// recorder under this one, and that one is read.
func (g *Gateway) markRefusals(pattern routePattern, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		x := &exchangeRecorder{self: g.exchangeParty(DirectionIngress), now: g.exchangeClock, markOnly: true}
		// Never emitted: the route names the refusal a mark logs.
		x.rec.Route = string(pattern)
		h(&exchangeWriter{ResponseWriter: w, x: x}, r.WithContext(context.WithValue(r.Context(), exchangeRecorderKey{}, x)))
	}
}

// markRefusal is b, an error answer this gateway built, with its mark named
// by structure when b is an OperationOutcome: its first issue gains details
// whose one coding has system refusalSystem and code mark. Any other body is
// unchanged (nil): RefusalHeader alone marks it. It runs before
// markDelivered, which adds delivery's coding after this one.
func markRefusal(b []byte, mark string) []byte {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var doc map[string]any
	if len(b) == 0 || dec.Decode(&doc) != nil || doc == nil || doc["resourceType"] != "OperationOutcome" {
		return nil
	}
	issues, _ := doc["issue"].([]any)
	if len(issues) == 0 {
		return nil
	}
	first, ok := issues[0].(map[string]any)
	if _, has := first["details"]; !ok || has {
		return nil
	}
	first["details"] = map[string]any{"coding": []any{map[string]any{"system": refusalSystem, "code": mark}}}
	out, err := json.Marshal(doc)
	if err != nil {
		return nil
	}
	return append(out, '\n')
}
