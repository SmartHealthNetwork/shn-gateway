//go:build !shn_coreonly

// workstream_pa_dtr_next_question.go — the PA adapter's reads of an SDC
// $next-question exchange: the payer's answer (the delivered tree) and a framed
// input's subject. The DTR inbound responder reads both, and the provider-side
// adaptive drive (module1_dtr_adaptive.go) reads the answer.
package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
)

// The names a $next-question exchange carries its QuestionnaireResponse under,
// each published by a package the validator pins. A round and its answer are
// read under any of them, whatever the round's line: a mixed-line pair is
// carried as sent, and whether a name fits the line is the validator's
// judgement, which a participant opts into. The set is closed: a parameter
// under any other name is not the QuestionnaireResponse.
var (
	// nextQuestionInputNames are a round's names:
	//   - "in": DTR 2.1.0's StructureDefinition dtr-next-question-input-parameters;
	//   - "questionnaire-response-in": DTR 2.1.0's OperationDefinition
	//     DTR-Questionnaire-next-question;
	//   - "questionnaire-response": SDC 3.0.0's OperationDefinition
	//     Questionnaire-next-question (the operation DTR 2.0.1 uses), and DTR
	//     2.2.0's profile and OperationDefinition.
	//
	// The SDK's Responder reads the same set (sdk/responder_dtr.go).
	nextQuestionInputNames = []string{"in", "questionnaire-response-in", "questionnaire-response"}
	// nextQuestionAnswerNames are an answer's names:
	//   - "out": DTR 2.1.0's StructureDefinition dtr-next-question-output-parameters;
	//   - "questionnaire-response-out": DTR 2.1.0's OperationDefinition
	//     DTR-Questionnaire-next-question;
	//   - "return": SDC 3.0.0's OperationDefinition Questionnaire-next-question,
	//     and DTR 2.2.0's profile and OperationDefinition;
	//   - "questionnaire-response": the name the deployed Da Vinci reference
	//     payer (HL7-DaVinci/br-payer) answers under, which is the operation's
	//     input name, carried as it sends it.
	nextQuestionAnswerNames = []string{"out", "questionnaire-response-out", "return", "questionnaire-response"}
)

// msgNextQuestionAnswerTwoWays is the refusal of an answer that carries its
// QuestionnaireResponse under more than one registered name.
const msgNextQuestionAnswerTwoWays = "next-question response carries its QuestionnaireResponse in more than one parameter " +
	"(out, questionnaire-response-out, return or questionnaire-response): it can be read two ways, so it is not carried"

// errNextQuestionAnswerTwoWays is parseNextQuestionResponse's error for an
// answer read two ways: message integrity, not the answer's shape.
var errNextQuestionAnswerTwoWays = errors.New(msgNextQuestionAnswerTwoWays)

// parseNextQuestionResponse reads a $next-question answer: a bare
// QuestionnaireResponse, or a Parameters carrying one under exactly one
// parameter named in nextQuestionAnswerNames, whose contained Questionnaire
// holds the delivered tree. A Parameters carrying it under two such
// parameters is errNextQuestionAnswerTwoWays. Anything else — a package
// Bundle, a Parameters without the parameter, a response with no contained
// Questionnaire — is an error.
func parseNextQuestionResponse(body []byte) (qrJSON []byte, deliveredItems []json.RawMessage, err error) {
	var top struct {
		ResourceType string `json:"resourceType"`
		Parameter    []struct {
			Name     string          `json:"name"`
			Resource json.RawMessage `json:"resource"`
		} `json:"parameter"`
	}
	if err := decodeMessage(body, &top); err != nil {
		return nil, nil, fmt.Errorf("parse: %w", err)
	}
	switch top.ResourceType {
	case "QuestionnaireResponse":
		qrJSON = body
	case "Parameters":
		found := 0
		for _, p := range top.Parameter {
			if slices.Contains(nextQuestionAnswerNames, p.Name) {
				found++
				qrJSON = p.Resource
			}
		}
		switch {
		case found > 1:
			return nil, nil, errNextQuestionAnswerTwoWays
		case found == 0:
			return nil, nil, fmt.Errorf("no QuestionnaireResponse parameter")
		}
	default:
		return nil, nil, fmt.Errorf("resourceType %q, want Parameters or QuestionnaireResponse", top.ResourceType)
	}
	var qr struct {
		ResourceType string            `json:"resourceType"`
		Contained    []json.RawMessage `json:"contained"`
	}
	if err := decodeMessage(qrJSON, &qr); err != nil || qr.ResourceType != "QuestionnaireResponse" {
		return nil, nil, fmt.Errorf("the answer's parameter is not a QuestionnaireResponse")
	}
	for _, c := range qr.Contained {
		var q struct {
			ResourceType string            `json:"resourceType"`
			Item         []json.RawMessage `json:"item"`
		}
		if err := json.Unmarshal(c, &q); err == nil && q.ResourceType == "Questionnaire" {
			return qrJSON, q.Item, nil
		}
	}
	return nil, nil, fmt.Errorf("the answer's QuestionnaireResponse carries no contained Questionnaire")
}

// nextQuestionInputReading is how a framed $next-question input reads. Its zero
// value is nextQuestionNotInput, so a reading left unset fails closed.
type nextQuestionInputReading int

const (
	// nextQuestionNotInput: no QuestionnaireResponse under a registered name.
	nextQuestionNotInput nextQuestionInputReading = iota
	// nextQuestionInputRead: one QuestionnaireResponse, read.
	nextQuestionInputRead
	// nextQuestionReadTwoWays: a QuestionnaireResponse under more than one
	// registered name, which can be read two ways (message integrity).
	nextQuestionReadTwoWays
)

// framedNextQuestionSubject reads the subject of a framed $next-question
// input, the SDC operation's own body: a bare QuestionnaireResponse, or a
// Parameters with exactly one parameter named in nextQuestionInputNames whose
// resource is a QuestionnaireResponse. The subject is "" when the
// QuestionnaireResponse names none, or carries a subject with no string
// reference (a logical identifier), which the bind refuses.
func framedNextQuestionSubject(body []byte) (subject string, read nextQuestionInputReading) {
	subject, _, read = framedNextQuestionSubjectNamed(body)
	return subject, read
}

// framedNextQuestionSubjectNamed is framedNextQuestionSubject, with named
// true when the QuestionnaireResponse carries a subject at all: a subject
// that is present but carries no string reference (a logical identifier)
// is named and reads as "", which is not a Patient reference, not no subject.
func framedNextQuestionSubjectNamed(body []byte) (subject string, named bool, read nextQuestionInputReading) {
	d, err := relay.Doc(relay.NewBody(body, relay.OriginPeerFrame))
	if err != nil || d.Kind(d.Root()) != relay.KindObject {
		return "", false, nextQuestionNotInput
	}
	qr := d.Root()
	switch docText(d, qr, "resourceType") {
	case "QuestionnaireResponse":
	case "Parameters":
		params, ok := d.Member(qr, "parameter")
		if !ok || d.Kind(params) != relay.KindArray {
			return "", false, nextQuestionNotInput
		}
		found := 0
		for _, p := range d.Elems(params) {
			if !slices.Contains(nextQuestionInputNames, docText(d, p, "name")) {
				continue
			}
			found++
			if res, ok := d.Member(p, "resource"); ok {
				qr = res
			}
		}
		if found > 1 {
			return "", false, nextQuestionReadTwoWays
		}
		if found == 0 || qr == d.Root() || docText(d, qr, "resourceType") != "QuestionnaireResponse" {
			return "", false, nextQuestionNotInput
		}
	default:
		return "", false, nextQuestionNotInput
	}
	if s, ok := d.Member(qr, "subject"); ok {
		subject, named = docText(d, s, "reference"), true
	}
	return subject, named, nextQuestionInputRead
}
