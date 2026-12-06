//go:build !shn_coreonly

package engine

import (
	"bytes"
	"context"
	"net/http"
	"strings"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	"github.com/SmartHealthNetwork/shn-gateway/internal/endpointcert"
)

// A DTR client's two calls to its payer beside the questionnaire package and
// its rounds: the ValueSet $expand it expands a large value set with
// (dtr-valueset-expand), which the package leaves for the client to expand,
// and the $log-questionnaire-errors report it tells the payer of a
// Questionnaire's or its CQL's errors with (dtr-questionnaire-error-log). Each
// is its own leg: neither names a patient, so neither rides the package's
// leg, whose tokens each name one, and each has its own scope and Audit Plane
// class. The provider's gateway carries each, as sent, to one payer, and the
// payer's gateway delivers it at its own system's DTR base; the payer's
// answer reaches the client as its system wrote it. Neither is read for its
// conformance at any level, and an expansion is never parsed: it is held to
// the answer bound every carried leg is, the questionnaire package's
// included.
//
// The client names the payer by the payer's own DTR base on this gateway,
// /dtr/payer/{payer}/, the base an adaptive address the gateway issued for
// that payer is under. At the plain base (POST /ValueSet/$expand,
// POST /Questionnaire/$log-questionnaire-errors), which names no payer, a
// call is routed to the payer whose questionnaire package this gateway
// carried the ValueSet or Questionnaire it names in (the issuer record,
// workstream_pa_dtr_issuer.go): a canonical named with its version by the
// record of that url and version, and one named with none by the url alone,
// across every version recorded, so the one payer whose packages carried the
// url. Two payers, a conflicted record, or none, name no one payer, and the
// call is refused 422 on routing, naming the payer's base; nothing is sent.
// The exchange record states how a call was routed so (IssuerMatch). Routing
// by issuer knows only the issuers this gateway recorded: a url another payer
// also issues, whose package this gateway never carried, routes to the payer
// whose package it did carry.
//
// The network refuses a call only on its own primitives: a bearer whose
// scopes do not permit the call (authority, 403, before anything is read), a
// body over the network's limit (routing, 413), a base naming no registered
// payer or a plain-base call naming no one payer (routing, 422), and, at the
// Hub, a payer whose gateway does not take the leg, carried as on every leg.
// A report of errors must hold no PHI (DTR-oper-2b); the network never reads
// it for one, and records the call in the Audit Plane under its leg, naming
// no patient.

// The two calls' routes, as exchange records name them.
const (
	RouteDTRExpand   = "dtr-expand"
	RouteDTRErrorLog = "dtr-error-log"
)

// The two legs.
const (
	legDTRValueSetExpand        = "dtr-valueset-expand"
	legDTRQuestionnaireErrorLog = "dtr-questionnaire-error-log"
)

// The routes' mux patterns, which the handlers dispatch on. Each payer-base
// pattern is more specific than the adaptive addresses' POST
// /dtr/payer/{payer}/{rest...}, so the mux sends these two paths here: an
// adaptive address this gateway issues always ends in $next-question.
const (
	patternDTRExpandPayer   = "POST /dtr/payer/{payer}/ValueSet/$expand"
	patternDTRExpandPlain   = "POST /ValueSet/$expand"
	patternDTRErrorLogPayer = "POST /dtr/payer/{payer}/Questionnaire/$log-questionnaire-errors"
	patternDTRErrorLogPlain = "POST /Questionnaire/$log-questionnaire-errors"
)

// The paths each call is delivered at under the payer system's DTR base.
const (
	pathDTRExpand   = "/ValueSet/$expand"
	pathDTRErrorLog = "/Questionnaire/$log-questionnaire-errors"
)

// The refusals of a call that only the provider's gateway makes.
const (
	errDTRCallUnknownPayer = "this base names no registered payer: a payer's DTR base is /dtr/payer/{payer}/, the base the adaptive addresses this gateway issues for that payer are under; nothing was sent"

	errDTRExpandNoPayer = "the $expand names no payer: no ValueSet it names was carried in a payer's questionnaire package through this gateway. " +
		"Call it at the payer's own DTR base, /dtr/payer/{payer}/ValueSet/$expand; nothing was sent"
	errDTRExpandConflicted = "the ValueSet the $expand names was carried in more than one payer's questionnaire package, so it names no one payer. " +
		"Call it at the payer's own DTR base, /dtr/payer/{payer}/ValueSet/$expand; nothing was sent"
	errDTRExpandNotAPayer = "the payer whose questionnaire package carried the ValueSet the $expand names is not a registered payer; nothing was sent"
	// The bound is MaxDTRIssuersPerAnswer.
	errDTRExpandTooMany = "the $expand names more than 256 ValueSets, more than a questionnaire package records, so it names no one payer. " +
		"Call it at the payer's own DTR base, /dtr/payer/{payer}/ValueSet/$expand; nothing was sent"

	errDTRErrorLogNoPayer = "the report names no payer: no Questionnaire it names was carried in a payer's questionnaire package through this gateway. " +
		"Send it to the payer's own DTR base, /dtr/payer/{payer}/Questionnaire/$log-questionnaire-errors; nothing was sent"
	errDTRErrorLogConflicted = "the Questionnaire the report names was carried in more than one payer's questionnaire package, so it names no one payer. " +
		"Send it to the payer's own DTR base, /dtr/payer/{payer}/Questionnaire/$log-questionnaire-errors; nothing was sent"
	errDTRErrorLogNotAPayer = "the payer whose questionnaire package carried the Questionnaire the report names is not a registered payer; nothing was sent"
	// The bound is MaxDTRIssuersPerAnswer.
	errDTRErrorLogTooMany = "the report names more than 256 Questionnaires, more than a questionnaire package records, so it names no one payer. " +
		"Send it to the payer's own DTR base, /dtr/payer/{payer}/Questionnaire/$log-questionnaire-errors; nothing was sent"
)

// dtrCanonicalCall is what the two calls differ by.
type dtrCanonicalCall struct {
	leg          string
	scope        routeScope
	payerPattern string
	// canonicals reads the canonicals the call names, by structure; over is
	// a call naming more than MaxDTRIssuersPerAnswer.
	canonicals func(*relay.Document) (keys []DTRIssuerKey, over bool)
	// The plain base's refusals: no payer, two payers, an issuer that is not
	// a registered payer, too many canonicals.
	noPayer, conflicted, notAPayer, tooMany string
	noPayerReason, conflictedReason         refusalReason
	notAPayerReason, tooManyReason          refusalReason
}

var (
	dtrExpandCall = dtrCanonicalCall{
		leg: legDTRValueSetExpand, scope: scopeDTRExpand, payerPattern: patternDTRExpandPayer,
		canonicals: expandCanonicals,
		noPayer:    errDTRExpandNoPayer, conflicted: errDTRExpandConflicted, notAPayer: errDTRExpandNotAPayer, tooMany: errDTRExpandTooMany,
		noPayerReason: reasonDTRExpandNoPayer, conflictedReason: reasonDTRExpandConflicted,
		notAPayerReason: reasonDTRExpandNotAPayer, tooManyReason: reasonDTRExpandTooMany,
	}
	dtrErrorLogCall = dtrCanonicalCall{
		leg: legDTRQuestionnaireErrorLog, scope: scopeDTR, payerPattern: patternDTRErrorLogPayer,
		canonicals: errorLogCanonicals,
		noPayer:    errDTRErrorLogNoPayer, conflicted: errDTRErrorLogConflicted, notAPayer: errDTRErrorLogNotAPayer, tooMany: errDTRErrorLogTooMany,
		noPayerReason: reasonDTRErrorLogNoPayer, conflictedReason: reasonDTRErrorLogConflicted,
		notAPayerReason: reasonDTRErrorLogNotAPayer, tooManyReason: reasonDTRErrorLogTooMany,
	}
)

// handleDTRExpandIngress is a provider DTR client's ValueSet $expand, at a
// payer's DTR base or the plain base.
func (g *Gateway) handleDTRExpandIngress(w http.ResponseWriter, r *http.Request) {
	w, ok := g.admitDTRCanonicalCall(w, r, dtrExpandCall)
	if !ok {
		return
	}
	exchangeOf(r.Context()).leg(legDTRValueSetExpand)
	g.serveDTRCanonicalCall(w, r, dtrExpandCall)
}

// handleDTRErrorLogIngress is a provider DTR client's
// $log-questionnaire-errors report, at a payer's DTR base or the plain base.
func (g *Gateway) handleDTRErrorLogIngress(w http.ResponseWriter, r *http.Request) {
	w, ok := g.admitDTRCanonicalCall(w, r, dtrErrorLogCall)
	if !ok {
		return
	}
	exchangeOf(r.Context()).leg(legDTRQuestionnaireErrorLog)
	g.serveDTRCanonicalCall(w, r, dtrErrorLogCall)
}

// admitDTRCanonicalCall holds the caller's bearer to the call's scope, before
// anything is read, and answers in the call's FHIR envelope from then on.
func (g *Gateway) admitDTRCanonicalCall(w http.ResponseWriter, r *http.Request, call dtrCanonicalCall) (http.ResponseWriter, bool) {
	w, scope := g.withScope(w, relay.RoleRequester)
	scope.leg = call.leg
	w = &fhirOperationWriter{w}
	return w, !g.routeScopeRefused(w, r, call.scope)
}

// serveDTRCanonicalCall names the payer of an admitted call, whose leg is
// recorded, and carries the call. See the comment at the top of this file.
func (g *Gateway) serveDTRCanonicalCall(w http.ResponseWriter, r *http.Request, call dtrCanonicalCall) {
	// A module ingress client builds no such call: no builder builds either
	// leg's request.
	if _, ok := g.ingressBuilder(w, r, call.leg); !ok {
		return
	}
	r = r.WithContext(withFindingContext(r.Context(), findingContext{LegType: call.leg, Seam: "provider-ingress", Whose: "own"}))
	ctx := r.Context()
	body, ok := readIngressBody(w, r, shnsdk.MaxRequestBytes)
	if !ok {
		return
	}
	refuse := func(status int, msg string, reason refusalReason) {
		exchangeOf(ctx).refusedFor(RefusalRouting, reason)
		writeJSON(w, status, map[string]string{"error": msg})
	}
	var payer string
	if r.Pattern == call.payerPattern {
		p, ok := pathPayer(r)
		if !ok || !g.registeredPayer(p) {
			refuse(http.StatusUnprocessableEntity, errDTRCallUnknownPayer, reasonDTRCallUnknownPayer)
			return
		}
		payer = p
	} else {
		rec, status, msg, reason := g.dtrCallIssuer(ctx, call, body)
		switch {
		case status == http.StatusServiceUnavailable:
			// The gateway's own store is down: its own unavailability,
			// never a refusal judged on the call and never read as an
			// unknown issuer.
			exchangeOf(ctx).ownFailure()
			writeUnavailable(w, msg)
			return
		case status != 0:
			refuse(status, msg, reason)
			return
		}
		payer = rec
	}
	g.forwardDTRCanonicalCall(w, r, call.leg, payer, body)
}

// pathPayer is the payer a payer-base route's path names, read from the
// escaped path as the adaptive addresses' is (escapedRest).
func pathPayer(r *http.Request) (string, bool) {
	payer, _, ok := escapedRest(r, "/dtr/payer/")
	return payer, ok
}

// registeredPayer reports whether id is a registered payer.
func (g *Gateway) registeredPayer(id string) bool {
	e, ok := g.cfg.Reg.Lookup(id)
	return ok && e.Role == "payer"
}

// dtrCallIssuer names the payer a plain-base call is routed to by the issuer
// record, recording how it matched (IssuerMatch). status is non-zero when it
// names none: 422 with the call's routing refusal, or 503 when the record
// cannot be read.
func (g *Gateway) dtrCallIssuer(ctx context.Context, call dtrCanonicalCall, body []byte) (payer string, status int, msg string, reason refusalReason) {
	d, err := relay.Doc(relay.NewBody(body, relay.OriginIngressRequest))
	if err != nil {
		return "", http.StatusUnprocessableEntity, call.noPayer, call.noPayerReason
	}
	keys, over := call.canonicals(d)
	if over {
		return "", http.StatusUnprocessableEntity, call.tooMany, call.tooManyReason
	}
	rec, look, match, err := g.canonicalsIssuer(keys, true)
	switch {
	case err != nil:
		return "", http.StatusServiceUnavailable, err.Error(), ""
	case look == DTRIssuerConflicted:
		return "", http.StatusUnprocessableEntity, call.conflicted, call.conflictedReason
	case look != DTRIssuerFound:
		return "", http.StatusUnprocessableEntity, call.noPayer, call.noPayerReason
	}
	exchangeOf(ctx).issuerMatch(match)
	if !g.registeredPayer(rec.Payer) {
		return "", http.StatusUnprocessableEntity, call.notAPayer, call.notAPayerReason
	}
	return rec.Payer, 0, "", ""
}

// forwardDTRCanonicalCall carries a checked call to its payer as the package
// fetch carries its request: the participant's own bytes, at the line the
// carried selection picks and never rebuilt (refused for its lines only under
// the participant's own REQUIRE_SHARED_LINE), authorized for no patient. The
// payer's answer reaches the client as its system wrote it: never parsed,
// judged or edited here.
func (g *Gateway) forwardDTRCanonicalCall(w http.ResponseWriter, r *http.Request, legType, payer string, body []byte) {
	child := g.ingressCorrelation(w, r)
	route, ok := g.selectLegLineOrFail(r.Context(), w, payer, legType, child, carriedRequest)
	if !ok {
		return
	}
	r = r.WithContext(withFindingContext(r.Context(), findingContext{
		LegType: legType, CorrelationID: child, Seam: "provider-ingress", Whose: "own",
	}))
	request := relay.Exact(relay.NewBody(body, relay.OriginIngressRequest), mediaFHIRJSON)
	requestKey := contentRequestKey(legType, Content{Payload: request, Carried: true})
	sent, terr := relay.Transmit(request, relay.Check(requestKey))
	if terr != nil {
		g.ownershipRefused(requestKey, terr)
		writeOwnershipFault(w)
		return
	}
	adapted, _, recordWalk, aerr := g.egressWalk(route, sent, ExchangeIdentity{CorrelationID: child, LegType: legType, Counterpart: payer})
	if aerr != nil {
		writeJSON(w, adaptFailureStatus(aerr), map[string]string{"error": aerr.Error()})
		return
	}
	if !bytes.Equal(adapted, sent) {
		// No registered edit carries either call to another line: the
		// participant's bytes go as sent, refused for the pair only under its
		// own REQUIRE_SHARED_LINE.
		if g.cfg.RequireSharedLine {
			exchangeOf(r.Context()).routedFor(http.StatusUnprocessableEntity, reasonDTRCallLineUnchanged)
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": msgDTRCallLineUnchanged})
			return
		}
		route = route.asSent()
	} else if err := recordWalk(); err != nil {
		writeJSON(w, adaptFailureStatus(err), map[string]string{"error": err.Error()})
		return
	}
	ex := g.exchanges.Begin(workstreamPA)
	content := Content{WorkstreamType: workstreamPA, ProfileID: route.Token, Route: routeInfoFor(route),
		Payload: request, Carried: true, MediaType: carriedFHIRMediaType(r.Header.Get("Content-Type"))}
	var stated statedAnswer
	var answerType string
	// Neither leg names a patient (its row's subject: none), so the call is
	// authorized for none.
	answer, err := g.OriginateLeg(withStatedAnswerSink(withAnswerMediaTypeSink(r.Context(), &answerType), &stated), r, payer, legType, "", child, "", content)
	leg := Leg{Type: legType, Physics: legPhysics(legType), Content: content}
	if err != nil {
		g.recordLeg(ex.ID, leg.Project(child, "error"))
		if g.relayOriginationError(w, err) {
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	g.recordLeg(ex.ID, leg.Project(child, "ok"))
	ct := writableAnswerMediaType(answerType)
	g.writeRelayedAnswer(w, stated, ct, relay.Exact(relay.NewBody(answer, relay.OriginPeerFrame), ct),
		relay.Key{Leg: legType, Role: relay.RoleRequester, Direction: relay.DirectionResponse, Outcome: relay.OutcomeAnswered})
	exchangeOf(r.Context()).answerLine(route.Token)
}

// expandCanonicals reads, by structure, the ValueSets a $expand's Parameters
// names (FHIR R4 ValueSet-expand, and DTR's DTR-ValueSet-expand on it): the
// url parameter's valueUri, with the valueSetVersion parameter's valueString
// as its version, or, when the url carries one, the version after its "|";
// and the url and version of a ValueSet in a valueSet parameter. A body that
// is not a Parameters names none. At most MaxDTRIssuersPerAnswer distinct
// keys are read; more is over.
func expandCanonicals(d *relay.Document) (keys []DTRIssuerKey, over bool) {
	params, ok := parametersOf(d, d.Root())
	if !ok {
		return nil, false
	}
	var (
		urls     []string
		version  string
		versions int
		c        canonicalSet
	)
	for _, p := range params {
		switch docText(d, p, "name") {
		case "url":
			if v, ok := stringMember(d, p, "valueUri"); ok {
				urls = append(urls, v)
			}
		case "valueSetVersion":
			if v, ok := stringMember(d, p, "valueString"); ok {
				version, versions = v, versions+1
			}
		case "valueSet":
			if res, ok := d.Member(p, "resource"); ok && docText(d, res, "resourceType") == "ValueSet" {
				c.addResource(d, res)
			}
		}
	}
	for _, u := range urls {
		k := splitCanonical(u)
		// valueSetVersion names the version of the value set the url names;
		// it is read only when exactly one is stated and the url states none.
		if k.Version == "" && versions == 1 {
			k.Version = version
		}
		c.add(k)
	}
	return c.collected()
}

// errorLogCanonicals reads, by structure, the Questionnaires a
// $log-questionnaire-errors report names, at each DTR line's own shape: the
// valueCanonical of a parameter named questionnaire (2.1.0's input profile,
// and 2.2.0's inside its resource) or Questionnaire (the 2.0.1 and 2.1.0
// OperationDefinition's name), the url and version after its "|", and the url
// and version of a Questionnaire such a parameter carries as its resource; in
// the report's own Parameters and in the Parameters a 2.2.0 report carries in
// its resource parameter. Nothing else is read: never the OperationOutcome.
// At most MaxDTRIssuersPerAnswer distinct keys are read; more is over.
func errorLogCanonicals(d *relay.Document) (keys []DTRIssuerKey, over bool) {
	params, ok := parametersOf(d, d.Root())
	if !ok {
		return nil, false
	}
	var c canonicalSet
	read := func(params []relay.NodeID) {
		for _, p := range params {
			switch docText(d, p, "name") {
			case "questionnaire", "Questionnaire":
				if v, ok := stringMember(d, p, "valueCanonical"); ok {
					c.add(splitCanonical(v))
				}
				if res, ok := d.Member(p, "resource"); ok && docText(d, res, "resourceType") == "Questionnaire" {
					c.addResource(d, res)
				}
			}
		}
	}
	read(params)
	for _, p := range params {
		if docText(d, p, "name") != "resource" {
			continue
		}
		if res, ok := d.Member(p, "resource"); ok {
			if inner, ok := parametersOf(d, res); ok {
				read(inner)
			}
		}
	}
	return c.collected()
}

// parametersOf is the parameter array of n when n is a Parameters, each
// element an object.
func parametersOf(d *relay.Document, n relay.NodeID) ([]relay.NodeID, bool) {
	if d.Kind(n) != relay.KindObject || docText(d, n, "resourceType") != "Parameters" {
		return nil, false
	}
	arr, ok := d.Member(n, "parameter")
	if !ok || d.Kind(arr) != relay.KindArray {
		return nil, true
	}
	var out []relay.NodeID
	for _, e := range d.Elems(arr) {
		if d.Kind(e) == relay.KindObject {
			out = append(out, e)
		}
	}
	return out, true
}

// splitCanonical reads a canonical as FHIR writes one: its url, then its
// version after a "|".
func splitCanonical(v string) DTRIssuerKey {
	u, version, _ := strings.Cut(v, "|")
	return DTRIssuerKey{URL: u, Version: version}
}

// canonicalSet collects the distinct valid keys a call names, up to
// MaxDTRIssuersPerAnswer.
type canonicalSet struct {
	seen map[DTRIssuerKey]bool
	keys []DTRIssuerKey
	over bool
}

func (c *canonicalSet) add(k DTRIssuerKey) {
	if !ValidDTRIssuerKey(k) || c.seen[k] {
		return
	}
	if len(c.keys) == MaxDTRIssuersPerAnswer {
		c.over = true
		return
	}
	if c.seen == nil {
		c.seen = map[DTRIssuerKey]bool{}
	}
	c.seen[k] = true
	c.keys = append(c.keys, k)
}

// addResource adds the url and version of the resource res, a version that is
// not a string read as none.
func (c *canonicalSet) addResource(d *relay.Document, res relay.NodeID) {
	u, ok := stringMember(d, res, "url")
	if !ok {
		return
	}
	k := DTRIssuerKey{URL: u}
	if v, ok := stringMember(d, res, "version"); ok {
		k.Version = v
	}
	c.add(k)
}

func (c *canonicalSet) collected() ([]DTRIssuerKey, bool) {
	if c.over {
		return nil, true
	}
	return c.keys, false
}

// The two legs as the payer's gateway answers them (inboundLeg).
var (
	legDTRValueSetExpandInbound        = inboundLeg{"payer-coverage", "dtr-valueset-expansion", legDTRValueSetExpand}
	legDTRQuestionnaireErrorLogInbound = inboundLeg{"payer-coverage", "dtr-questionnaire-error-logged", legDTRQuestionnaireErrorLog}
)

// dtrCarriedInbound is the payer gateway's answer to a leg it delivers to its
// own system as sent, binding no patient: the leg names none, and its token
// none. The system's answer, whatever its status, is relayed as it wrote it.
func dtrCarriedInbound(leg inboundLeg) answerHandler {
	return func(g *Gateway, w http.ResponseWriter, r *http.Request, env shnsdk.Envelope, tok shnsdk.Token, body []byte, answerTok string) {
		result, err := g.cfg.Responder.Handle(r.Context(), leg.tx, env.Metadata.CorrelationID, "", body)
		if err != nil {
			g.responderFailed(w, r, leg, env, tok, answerTok, err)
			return
		}
		if result.Status != 0 {
			g.respondLegError(w, r, leg.frame, leg.op, leg.tx, env.Metadata.CorrelationID, result, tok.Subject, env.Metadata.Sender, "", answerTok)
			return
		}
		g.respondLeg(w, r, leg.frame, leg.op, leg.tx, env.Metadata.CorrelationID, result.Response, result.stated(), tok.Subject, env.Metadata.Sender, "", answerTok)
	}
}

// forwardDTRCanonicalCallNative delivers a call at path under the payer
// system's DTR base, the one the package is delivered under at the line
// (resolvedURL), exactly as sent. A non-2xx answer is relayed as the system
// wrote it.
func forwardDTRCanonicalCallNative(path, label string) forwardHandler {
	return func(n *nativeResponder, ctx context.Context, contract, leg, _, _ string, in relay.Body, _ []byte) (LegResult, error) {
		target := n.resolvedURL(ctx, contract, n.dtrBase(), path)
		up, bad, err := n.post(endpointcert.WithTag(ctx, endpointcert.Of(endpointcert.PayerDTR)), target, "", relay.Exact(in, "application/fhir+json"), leg, label)
		if err != nil {
			return LegResult{}, err
		}
		if bad.Status != 0 {
			return bad, nil
		}
		relayed, err := relayedAnswer(up, up.contentType)
		if err != nil {
			return LegResult{}, err
		}
		return LegResult{Response: relayed, AnswerStatus: up.status, AnswerHeaders: up.headers}, nil
	}
}
