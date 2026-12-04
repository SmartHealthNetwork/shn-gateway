//go:build !shn_coreonly

// workstream_pa_dtr_inbound.go — the payer-side DTR questionnaire responder and the shared (C)
// outbound subject fence. Part of package gateway (the Smart Gateway runs every
// holder role; this file is the payer-adjudication surface). The conformant PAS
// inbound handlers live in workstream_pa_pas_inbound.go; the minimized CRD/PAS handlers are no
// longer part of the contract. See gateway.go for the package doc.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// handleDTRInbound answers a DTR questionnaire request. A request frame that
// names an operation carries that operation's own input: the
// $questionnaire-package Parameters, or the SDC $next-question input. A
// request that names none is refused. The patient the request names is bound
// by this payer's own system (bindInboundSubject) before the responder sees
// it, and the responder is handed that binding; the answer is fenced and
// relayed.
func (g *Gateway) handleDTRInbound(w http.ResponseWriter, r *http.Request, env shnsdk.Envelope, tok shnsdk.Token, reqJSON []byte, answerTok string) {
	ctx := r.Context()

	// An SDC adaptive $next-question round carries a QuestionnaireResponse ABOUT A PATIENT
	// (its answers so far), and a package request carries the patient's Coverage and
	// orders — so both get the (A) bind every patient-bearing leg gets (the conformant PAS
	// bind's rule): the request must name one patient, bound by this payer's own system,
	// independently of what the responder does with it. Fails closed BEFORE the responder
	// (and before any partner forward) sees the bytes.
	var (
		nextQuestionSubject string
		isNextQuestion      bool
		subjectPCI          string
	)
	switch RequestFrameOperation(ctx) {
	case shnsdk.FrameOperationQuestionnairePackage:
		pci, status, msg := g.bindPackageParameters(ctx, reqJSON)
		if status != 0 {
			g.refuseInbound(w, r, legDTR, env, tok, answerTok, status, msg, nil)
			return
		}
		subjectPCI = pci
	case shnsdk.FrameOperationNextQuestion:
		subject, read := framedNextQuestionSubject(reqJSON)
		if read != nextQuestionInputRead {
			// Refused at every level on its primitive: input that repeats a
			// member name, or carries its QuestionnaireResponse under more
			// than one registered name, can be read two ways (integrity);
			// input past the relay's carrying limits is refused on limit,
			// saying which; any other input it cannot read names no
			// QuestionnaireResponse whose patient can be bound (authority).
			msg := "parse next-question input failed"
			var limit *relay.LimitError
			switch err := scanMessage(reqJSON); {
			case read == nextQuestionReadTwoWays:
				exchangeOf(ctx).refusing(RefusalIntegrity)
				msg = errNextQuestionTwoWays
			case errors.Is(err, relay.ErrDuplicateKey):
				exchangeOf(ctx).refusing(RefusalIntegrity)
			case errors.As(err, &limit):
				exchangeOf(ctx).refusing(RefusalLimit)
				msg = "next-question request is past the relay's carrying limits: it " + limit.Limit()
			default:
				exchangeOf(ctx).refusing(RefusalAuthority)
			}
			g.refuseInbound(w, r, legDTR, env, tok, answerTok, http.StatusBadRequest, msg, nil)
			return
		}
		nextQuestionSubject, isNextQuestion = subject, true
	case "":
		// The older request envelope (a canonical and a coverage in place of the
		// operation's own input) is no longer read: a request that names no
		// operation is refused, and the refusal names what to send. The
		// network has no route for it on this leg: routing, as frameRefusalRule
		// records a line the recipient does not serve.
		exchangeOf(ctx).refusing(RefusalRouting)
		g.refuseInbound(w, r, legDTR, env, tok, answerTok, http.StatusBadRequest, refusalDTRUnframed, nil)
		return
	default:
		// An operation this payer's DTR leg does not serve: routing.
		exchangeOf(ctx).refusing(RefusalRouting)
		g.refuseInbound(w, r, legDTR, env, tok, answerTok, http.StatusBadRequest, "unsupported DTR operation", nil)
		return
	}
	// A round called at an address this payer issued names it
	// (operationSubpath): it is delivered there only if its tag verifies for
	// the requesting provider, and refused as routing otherwise, before
	// anything is forwarded.
	verified, status, msg := g.verifyRoundSubpath(ctx, env.Metadata.Sender)
	if status != 0 {
		exchangeOf(ctx).refusing(frameRefusalRule(status))
		g.refuseInbound(w, r, legDTR, env, tok, answerTok, status, msg, nil)
		return
	}
	ctx = verified
	r = r.WithContext(ctx)
	// A round answered at another line than its address names (the line its
	// frame names, or this payer's own when it cannot answer at that one) is
	// delivered at the address's line, which its tag binds: carried as sent,
	// and the difference recorded as any carried mixed-line request is.
	if a, ok := verifiedRoundAddress(ctx); ok {
		if answered := shnsdk.LineOf(answerTok); answered != "" && answered != a.line {
			g.noteLineCarried(ctx, LineCarriedRequest, ObserverEvent{
				Direction: "ingress", LegType: env.Metadata.TransactionType, CorrelationID: env.Metadata.CorrelationID,
				Counterpart: env.Metadata.Sender, Detail: "round answered at " + boundedLine(answerTok) + "; its address names " + boundedLine("pa.dtr@"+a.line) + ", delivered there",
			})
		}
	}
	if isNextQuestion {
		pci, status, msg := g.bindNextQuestionSubjectContext(ctx, nextQuestionSubject, reqJSON)
		if status != 0 {
			g.refuseInbound(w, r, legDTR, env, tok, answerTok, status, msg, nil)
			return
		}
		subjectPCI = pci
	}

	g.noteSubjectBinding(r.Context(), "dtr-questionnaire-fetch", env.Metadata.CorrelationID, tok.Subject, subjectPCI)
	result, err := g.cfg.Responder.Handle(ctx, "dtr-questionnaire-fetch", env.Metadata.CorrelationID, subjectPCI, reqJSON)
	if err != nil {
		// build/marshal fault (gateway's own) → 500
		g.responderFailed(w, r, legDTR, env, tok, answerTok, err)
		return
	}
	if result.Status != 0 {
		// e.g. 400 "unknown questionnaire canonical"
		g.respondLegError(w, r, "payer-coverage", "dtr-questionnaire", "dtr-questionnaire-fetch",
			env.Metadata.CorrelationID, result, tok.Subject, env.Metadata.Sender, "", answerTok)
		return
	}
	responseFHIR, err := g.admit(result.Response, answerKey("dtr-questionnaire-fetch", relay.OutcomeAnswered))
	if err != nil {
		g.refuseInbound(w, r, legDTR, env, tok, answerTok, http.StatusInternalServerError, errOwnershipFault, nil)
		return
	}
	// The direction flips here: what is judged from here on is THIS participant's own
	// $questionnaire-package answer, relayed as it sent it, not the peer's request
	// handleInbound tagged the context with.
	fc := findingContextFrom(ctx)
	fc.Whose = "own"
	ctx = withFindingContext(ctx, fc)
	// A relayed answer is the participant's own content: its defects below
	// (an answer that is not a questionnaire-response, one about another
	// patient, a Questionnaire carrying a subject) are not checked at none,
	// recorded at observe and relayed as the payer sent them, and refused at
	// strict. An answer this gateway built is fenced at every level.
	refuses := func(rule string) bool {
		return !result.ResponseRelayed() || g.guard(ctx, KindContent, rule, responseFHIR)
	}
	if isNextQuestion {
		// (C) for the adaptive round: the answered QuestionnaireResponse must be about the
		// SAME patient the request carried — a partner (or a relay) must not swap the subject.
		if status, msg := fenceNextQuestionSubjectWith(r.Context(), nextQuestionSubject, result, refuses); status != 0 {
			g.refuseInbound(w, r, legDTR, env, tok, answerTok, status, msg, nil)
			return
		}
	} else if status, msg := g.fenceResponseSubjectWith(r.Context(), "dtr-questionnaire-fetch", "", env.Metadata.CorrelationID, result, refuses); status != 0 {
		g.refuseInbound(w, r, legDTR, env, tok, answerTok, status, msg, nil)
		return
	}
	// No egress $validate: the package is the payer participant's own,
	// relayed as it sent it (FR-G28, R-8). A real br-payer's
	// $questionnaire-package response carries Da Vinci DTR profiles this
	// gateway did not assemble and cannot vouch for, so certifying it would
	// refuse a conformant payer's answer. Ownership admits only a relayed answer
	// on this leg (admit, above), so no package this gateway built reaches
	// here; the subject fence above is what the relay passes.
	// Stamp honesty: a verbatim foreign package is relayed UNSTAMPED (the same rule as the PAS
	// relay); an SHN-produced package is stamped at the line it was built at.
	g.respondLeg(w, r, "payer-coverage", "dtr-questionnaire", "dtr-questionnaire-fetch", env.Metadata.CorrelationID, result.Response, result.stated(), tok.Subject, env.Metadata.Sender, "", answerTok)
}

// packagePatientsRefused is a questionnaire request whose patients cannot be
// read or bound: the status and message it is answered with.
type packagePatientsRefused struct {
	status int
	msg    string
}

var (
	errNotPatientRef = packagePatientsRefused{http.StatusBadRequest,
		"questionnaire-package request names a coverage beneficiary or order subject that is not a Patient reference"}
	errNotCoverage     = packagePatientsRefused{http.StatusBadRequest, "questionnaire-package coverage parameter is not a Coverage"}
	errParseParameters = packagePatientsRefused{http.StatusBadRequest, "parse questionnaire-package parameters failed"}
	errNoPatient       = packagePatientsRefused{http.StatusBadRequest, "questionnaire-package request names no patient"}
	errPatientNoID     = packagePatientsRefused{http.StatusBadRequest,
		"questionnaire-package request carries a Patient resource with no id, which cannot be bound to the authorized patient"}
)

// msgDTRPatientIDNotFHIRID is the refusal of a DTR request whose patient
// reference names its Patient by an id that is not a FHIR id: the request's own
// shape, refused only by a participant that opted into it (structural and
// strict).
const msgDTRPatientIDNotFHIRID = "DTR request names its Patient by an id that is not a FHIR id"

// patientMember returns the member id a Patient reference names by FHIR's
// reference grammar (readPatientReference): relative ("Patient/<id>") or
// absolute (".../Patient/<id>"), with any _history suffix; ok is false when
// ref names no Patient so, "Patient/" found inside another reference
// ("Group/1/Patient/2", "Basic/1/_history/x/Patient/2") or followed by a
// trailing path ("Patient/2/x") included.
func patientMember(ref string) (string, bool) {
	id, _, ok := readPatientReference(ref)
	return id, ok
}

// packagePatients collects the patients a questionnaire request names.
//
// A content defect the walk meets (packageDefect) does not stop it: the
// resource or reference that has it names no member, and the defect is kept,
// in document order, for bindPackageParameters to judge once it knows whether
// the request has a subject at all. A shape the walk cannot read past stops
// it: a parameter, part or Bundle entry list that is not a list, an element
// of one that is not an object, and a resource or coverage parameter that is
// not an object. What lies past a stop is unknown, never read as naming no
// one.
type packagePatients struct {
	d       *relay.Document
	members map[string]bool
	// first is the first member named, in document order; coverage is the
	// first member a top-level coverage parameter's beneficiary names. The
	// request's subject is coverage, else first (the provider's DTR ingress
	// binds the same way).
	first, coverage string
	defects         []packageDefect
}

// packageDefect is a content defect of a questionnaire request: the rule it
// breaks and the refusal strict answers it with.
type packageDefect struct {
	rule    string
	refused packagePatientsRefused
}

// defect keeps a content defect; the walk goes on.
func (p *packagePatients) defect(rule string, refused packagePatientsRefused) {
	p.defects = append(p.defects, packageDefect{rule, refused})
}

// add records a member the request names.
func (p *packagePatients) add(member string) {
	if p.first == "" {
		p.first = member
	}
	p.members[member] = true
}

// patientBearing are the members through which a resource names the patient
// it is about. Coverage.subscriber is not one: the subscriber may be another
// person.
var patientBearing = []string{"beneficiary", "subject", "patient"}

// resource records every patient resource n names: a Patient resource's own
// id, and each patient-bearing reference, which must name a Patient. A
// Bundle's entries and a Parameters' resources are read the same way.
func (p *packagePatients) resource(n relay.NodeID) *packagePatientsRefused {
	d := p.d
	if d.Kind(n) != relay.KindObject {
		return &errParseParameters
	}
	switch docText(d, n, "resourceType") {
	case "Patient":
		// A Patient with no id (a name and birth date only) could be anyone,
		// so it is refused rather than left unbound (RuleRequestShape; below
		// strict it names no member).
		id := docText(d, n, "id")
		if id == "" {
			p.defect(RuleRequestShape, errPatientNoID)
		} else {
			p.add(id)
		}
	case "Bundle":
		// Entries the walk cannot read could name any patient: a stop, never
		// read as naming no one.
		if entries, ok := d.Member(n, "entry"); ok {
			if d.Kind(entries) != relay.KindArray {
				return &errParseParameters
			}
			for _, e := range d.Elems(entries) {
				if d.Kind(e) != relay.KindObject {
					return &errParseParameters
				}
				if r, ok := d.Member(e, "resource"); ok {
					if refused := p.resource(r); refused != nil {
						return refused
					}
				}
			}
		}
	case "Parameters":
		// A nested Parameters' coverage parameters are not the request's:
		// only a top-level one names the request's coverage. One with no
		// parameter names no one.
		if params, ok := d.Member(n, "parameter"); ok {
			if _, refused := p.parameterList(params, false); refused != nil {
				return refused
			}
		}
	}
	for _, key := range patientBearing {
		el, ok := d.Member(n, key)
		if !ok {
			continue
		}
		ref := docText(d, el, "reference")
		member, ok := patientMember(ref)
		if !ok {
			// A patient-bearing reference that names no Patient is the
			// request's own shape (RuleRequestShape); below strict it names
			// no member.
			p.defect(RuleRequestShape, errNotPatientRef)
			continue
		}
		p.add(member)
	}
	return nil
}

// parameters records the patients of every resource in the request's
// Parameters and counts its coverage parameters. A Parameters with no
// parameter names no one (parameter is 0..*): it is read whole, not a stop.
func (p *packagePatients) parameters(n relay.NodeID) (coverages int, refused *packagePatientsRefused) {
	params, ok := p.d.Member(n, "parameter")
	if !ok {
		return 0, nil
	}
	return p.parameterList(params, true)
}

// parameterList reads one parameter (or part) array. Coverage parameters are
// counted at the top level only.
func (p *packagePatients) parameterList(arr relay.NodeID, top bool) (coverages int, refused *packagePatientsRefused) {
	d := p.d
	if d.Kind(arr) != relay.KindArray {
		return 0, &errParseParameters
	}
	for _, param := range d.Elems(arr) {
		if d.Kind(param) != relay.KindObject {
			return 0, &errParseParameters
		}
		if res, ok := d.Member(param, "resource"); ok {
			isCoverage := top && docText(d, param, "name") == "coverage"
			if isCoverage {
				// A coverage parameter that cannot be read stops the walk
				// (bindPackageParameters judges the stop). One that is not a
				// Coverage is the request's own shape (RuleRequestShape) and
				// names no coverage: the request is already routed here. A
				// Coverage with no beneficiary is the request's own shape too.
				switch {
				case d.Kind(res) != relay.KindObject:
					return 0, &errNotCoverage
				case docText(d, res, "resourceType") != "Coverage":
					p.defect(RuleRequestShape, errNotCoverage)
					isCoverage = false
				default:
					if _, ok := d.Member(res, "beneficiary"); !ok {
						p.defect(RuleRequestShape, errNotPatientRef)
					}
					coverages++
				}
			}
			if refused := p.resource(res); refused != nil {
				return 0, refused
			}
			if isCoverage && p.coverage == "" {
				if b, ok := d.Member(res, "beneficiary"); ok {
					if member, ok := patientMember(docText(d, b, "reference")); ok {
						p.coverage = member
					}
				}
			}
		}
		if parts, ok := d.Member(param, "part"); ok {
			if _, refused := p.parameterList(parts, false); refused != nil {
				return 0, refused
			}
		}
	}
	return coverages, nil
}

// docText returns obj's member key when it is a string, else "".
func docText(d *relay.Document, obj relay.NodeID, key string) string {
	if d.Kind(obj) != relay.KindObject {
		return ""
	}
	v, ok := d.Member(obj, key)
	if !ok || d.Kind(v) != relay.KindString {
		return ""
	}
	s, err := d.StringValue(v)
	if err != nil {
		return ""
	}
	return s
}

// bindPackageParameters is the (A) inbound bind for a framed
// $questionnaire-package: the input must carry at least one coverage (the
// input profile's cardinality), and every patient it names — each coverage
// beneficiary, each order's subject and patient, every Patient resource and
// every other resource's patient reference — must be one patient. It returns
// this payer's binding of that patient (bindInboundSubject).
//
// The request's subject is the patient its first coverage's beneficiary
// names, else the first patient it names, bound by this payer's own system
// (RuleSubjectPCI when the participant requires known members). Each refusal
// at every level names its network primitive:
//   - a body that is not one JSON document, or not a Parameters, names no
//     patient this gateway can read (authority);
//   - one that repeats a member name can be read two ways (integrity);
//   - one past the relay's carrying limits is refused on limit, saying which;
//   - a request whose subject is not bound, because nothing names it or the
//     walk stopped before a coverage bound it (a coverage past the stop would
//     decide it), is refused on authority with the first defect in document
//     order, the stop's own or "names no patient" last.
//
// The rest is the request's own content, not checked at none and recorded at
// observe: no coverage, a coverage parameter that is not a Coverage, a
// Coverage with no beneficiary, a patient-bearing reference naming no Patient,
// a Patient with no id and, once a coverage has bound the subject, a shape the
// walk cannot read past (RuleRequestShape, refused at structural and strict),
// and more than one patient (RulePatientMixed, refused at strict), each
// refusal with strict's status and body. Where it is not refused, the request
// is bound by its subject and forwarded as sent.
func (g *Gateway) bindPackageParameters(ctx context.Context, body []byte) (pci string, status int, msg string) {
	d, err := relay.Doc(relay.NewBody(body, relay.OriginPeerFrame))
	var limit *relay.LimitError
	switch {
	case errors.Is(err, relay.ErrDuplicateKey):
		exchangeOf(ctx).refusing(RefusalIntegrity)
		return "", errParseParameters.status, errParseParameters.msg
	case errors.As(err, &limit):
		exchangeOf(ctx).refusing(RefusalLimit)
		return "", http.StatusBadRequest, "questionnaire-package request " + limit.Limit()
	case err != nil || d.Kind(d.Root()) != relay.KindObject || docText(d, d.Root(), "resourceType") != "Parameters":
		exchangeOf(ctx).refusing(RefusalAuthority)
		return "", errParseParameters.status, errParseParameters.msg
	}
	p := &packagePatients{d: d, members: map[string]bool{}}
	coverages, stopped := p.parameters(d.Root())
	if stopped != nil {
		// The stop is the last defect in document order: nothing past it
		// was read.
		p.defect(RuleRequestShape, *stopped)
	} else if coverages == 0 {
		p.defect(RuleRequestShape, packagePatientsRefused{http.StatusBadRequest, "questionnaire-package request has no coverage"})
	}
	subject := p.coverage
	if subject == "" && stopped == nil {
		subject = p.first
	}
	if subject == "" {
		// Nothing names the request's patient, or the walk stopped before a
		// coverage bound it: the leg's authority cannot be bound. The first
		// defect says why; "names no patient" is last, for a request that
		// has no other.
		p.defect(RuleRequestShape, errNoPatient)
		exchangeOf(ctx).refusing(RefusalAuthority)
		return "", p.defects[0].refused.status, p.defects[0].refused.msg
	}
	if len(p.members) > 1 {
		p.defect(RulePatientMixed, packagePatientsRefused{http.StatusForbidden, "questionnaire-package request covers more than one patient"})
	}
	for _, def := range p.defects {
		if g.guard(ctx, KindContent, def.rule, body) {
			return "", def.refused.status, def.refused.msg
		}
	}
	return g.bindNextQuestionSubjectContext(ctx, "Patient/"+subject, body)
}

// bindNextQuestionSubject is the (A) inbound bind for an adaptive $next-question round:
// the carried QuestionnaireResponse's subject ("Patient/<member>", the member namespace) is
// bound by this payer's own system (bindInboundSubject), and that binding is returned. Mirrors
// conformantPASBind: no patient subject, or an unknown member where known members are
// required → 400.
func (g *Gateway) bindNextQuestionSubjectContext(ctx context.Context, subject string, body []byte) (pci string, status int, msg string) {
	member, ok := patientMember(subject)
	if !ok {
		exchangeOf(ctx).refusing(RefusalAuthority)
		return "", http.StatusBadRequest, "next-question request carries no patient subject"
	}
	// An id that names one Patient by structure but is not a FHIR id binds as
	// written: whether to refuse it is the participant's conformance choice.
	if !memberNamesNoOne(member) && !idShape.MatchString(member) && g.guard(ctx, KindContent, RuleRequestShape, body) {
		return "", http.StatusBadRequest, msgDTRPatientIDNotFHIRID
	}
	return g.bindInboundSubjectFrom(ctx, member, body, dtrSubjectResource(body, member))
}

// fenceNextQuestionSubject is the (C) outbound fence for an adaptive $next-question round:
// the answered questionnaire-response must name the patient the request carried. A
// non-2xx relay (result.Status set) carries no QuestionnaireResponse and passes through to
// respondLegError untouched; an unparseable 2xx is refused (502) rather than relayed blind.
func fenceNextQuestionSubject(requestSubject string, res LegResult) (int, string) {
	return fenceNextQuestionSubjectWith(context.Background(), requestSubject, res, nil)
}

// fenceNextQuestionSubjectWith is fenceNextQuestionSubject with the answer's
// content defects handed to refuses (nil: every defect refuses): an answer that
// is not a questionnaire-response (RuleAnswerShape) and one about another
// patient (RulePatientAnswer). A repeated member name refuses whatever refuses
// answers. An answer whose defect does not refuse passes, to be relayed as the
// payer sent it; one that cannot be read has no subject to compare.
func fenceNextQuestionSubjectWith(ctx context.Context, requestSubject string, res LegResult, refuses func(rule string) bool) (int, string) {
	if refuses == nil {
		refuses = func(string) bool { return true }
	}
	if res.Status != 0 {
		return 0, ""
	}
	// No gateway here: a refusal is logged only. The caller, handleDTRInbound,
	// has already checked the same payload against the same row and observed
	// any refusal there.
	responseFHIR, err := (*Gateway)(nil).admit(res.Response, answerKey("dtr-questionnaire-fetch", relay.OutcomeAnswered))
	if err != nil {
		return http.StatusInternalServerError, errOwnershipFault
	}
	qr, _, err := parseNextQuestionResponse(responseFHIR)
	if err != nil {
		// A repeated member name is named, with where, so the payer can fix it.
		if repeatsAMember(ctx, responseFHIR) {
			dup, _ := repeatedMember(responseFHIR)
			return http.StatusBadGateway, "next-question response repeats " + dup + ": it can be read two ways, so it is not carried"
		}
		// So is a QuestionnaireResponse under more than one registered
		// name: refused at every level, the payer's answer malformed.
		if errors.Is(err, errNextQuestionAnswerTwoWays) {
			x := exchangeOf(ctx)
			x.refusing(RefusalIntegrity)
			x.malformed()
			return http.StatusBadGateway, msgNextQuestionAnswerTwoWays
		}
		if refuses(RuleAnswerShape) {
			return http.StatusBadGateway, "next-question response is not a questionnaire-response"
		}
		return 0, ""
	}
	subj, serr := questionnaireResponseSubject(qr)
	if (serr != nil || subj != requestSubject) && refuses(RulePatientAnswer) {
		return http.StatusForbidden, "response patient does not match request patient"
	}
	return 0, ""
}

// fenceResponseSubject is the (C) outbound fence: a connector must not swap the
// patient between the request it was handed and the response it returned. It
// compares the response resource's patient ref to boundPatientRef (the inbound
// member-namespace ref, e.g. "Patient/<member>", already bound by (A) through this
// payer's own system). NOT compared to tok.Subject, which is a derived PCI.
// The response is read after the same ownership check its transmit applies.
// Returns (0,"") on pass or (status, msg) to write. Per-leg arms are added as
// each leg moves behind the seam.
func (g *Gateway) fenceResponseSubject(leg, boundPatientRef, corrID string, res LegResult) (int, string) {
	return g.fenceResponseSubjectWith(context.Background(), leg, boundPatientRef, corrID, res, nil)
}

// fenceResponseSubjectWith is fenceResponseSubject with the answer's content
// defects handed to refuses (nil: every defect refuses): a Questionnaire in a
// package that carries a subject (RuleAnswerShape), and a PAS or inquiry
// answer whose subjects do not bind to one patient (RulePatientAnswer). A
// defect that refuses answers false for passes, and the answer is relayed. A
// repeated member name, the bound-member comparison of an answer this gateway
// built and the fence over this gateway's own side-effects refuse whatever
// refuses answers.
func (g *Gateway) fenceResponseSubjectWith(ctx context.Context, leg, boundPatientRef, corrID string, res LegResult, refuses func(rule string) bool) (int, string) {
	if refuses == nil {
		refuses = func(string) bool { return true }
	}
	responseFHIR, err := g.admit(res.Response, answerKey(leg, relay.OutcomeAnswered))
	if err != nil {
		return http.StatusInternalServerError, errOwnershipFault
	}
	// A response that repeats a member name can be read two ways; the fence
	// would judge one of them and the requester might read the other.
	if repeatsAMember(ctx, responseFHIR) {
		dup, _ := repeatedMember(responseFHIR)
		return http.StatusForbidden, "response repeats " + dup + ": it can be read two ways, so it is not carried"
	}
	switch leg {
	case "coverage-eligibility":
		// The answer this gateway built from the payer's records. A payer's own
		// answer, relayed, is fenced by fenceEligibilityAnswer instead.
		ref, err := ParseCoverageEligibilityResponsePatient(responseFHIR)
		if err != nil {
			return http.StatusInternalServerError, "parse response subject failed"
		}
		if ref != boundPatientRef {
			return http.StatusForbidden, "response patient does not match request patient"
		}
	case "dtr-questionnaire-fetch":
		// The response is a $questionnaire-package Bundle; walk its Questionnaire
		// entries (the wrapper has no top-level subject) and reject if any carries one.
		if packageQuestionnaireHasSubject(responseFHIR) && refuses(RuleAnswerShape) {
			return http.StatusForbidden, "questionnaire response unexpectedly carries a subject"
		}
	case "pas-claim", "pas-claim-update":
		// Converged conformant PAS leg, served by either an injected LegResponder (in-process,
		// SHN member namespace → fence strict) or the native-forward responder (verbatim relay
		// of a real RI answering in its OWN namespace → stand down, R-7). The responder declares
		// which via res.ResponseSubjectForeign.
		var responseShape struct {
			ResourceType string `json:"resourceType"`
		}
		_ = json.Unmarshal(responseFHIR, &responseShape)
		if res.ResponseSubjectForeign || responseShape.ResourceType == "Bundle" {
			answerLine := answerGraphRead(answerCandidateLinesFrom(ctx, responseFHIR), responseFHIR).Line
			if pasAnswerSubjectMismatch(responseFHIR, answerLine) != nil && refuses(RulePatientAnswer) {
				return refusePASResponseSubjectsAt(corrID, leg, answerLine, http.StatusForbidden, responseFHIR)
			}
		}
		if !res.ResponseSubjectForeign {
			refs, err := ParsePASResponsePatients(responseFHIR)
			if err != nil {
				return http.StatusInternalServerError, "parse response subject failed"
			}
			for _, ref := range refs {
				if ref != boundPatientRef {
					return http.StatusForbidden, "response patient does not match request patient"
				}
			}
		}
	case "pas-claim-inquire":
		// An inquiry's answer takes two shapes by IG line (workstream_pa_inquire.go), and a
		// legitimate answer may name NO authorization at all — "nothing matched" is
		// an answer, not a subject violation. So the rule here is about the patients
		// the answer DOES name, and it reads ALL of them, as deep as the submit
		// legs' response check: every subject-bearing field of every entry of every
		// `return` Bundle, contained resources included. An answer whose Coverage
		// beneficiary or Patient entry names a different member than its
		// ClaimResponses is refused — one inquiry asks about one member.
		if !consistentPASInquiryAnswerSubjects(responseFHIR) && refuses(RulePatientAnswer) {
			return http.StatusForbidden, "PAS inquiry answer has inconsistent patient linkage"
		}
		// The payer answers in its own patient namespace, so the bound-member
		// comparison applies only where the answer is this gateway's own.
		//
		// A parse failure is a REFUSAL here, exactly as on the submit legs above.
		// It used to be swallowed, which made the fence fail open: an answer this
		// reader could not read was treated as an answer naming nobody, so nothing
		// was compared and the answer went out. The one error that is not a
		// failure is "this answer names no authorization at all" — an inquiry that
		// matched nothing is a legitimate answer, and it names no patient to
		// compare.
		if !res.ResponseSubjectForeign {
			refs, err := ParsePASResponsePatients(responseFHIR)
			switch {
			case errors.Is(err, ErrNoPASResponsePatient):
				// nothing matched; no patient to compare
			case err != nil:
				return http.StatusInternalServerError, "parse response subject failed"
			}
			for _, ref := range refs {
				if ref != boundPatientRef {
					return http.StatusForbidden, "response patient does not match request patient"
				}
			}
		}
	}
	return 0, ""
}
