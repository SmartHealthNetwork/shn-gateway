//go:build !shn_coreonly

package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// The names a DTR $next-question exchange carries its QuestionnaireResponse
// under, at each line the network carries. A round and its answer are
// read under any registered name, whatever the round's line: a mixed-line pair
// is carried as sent, and whether a name fits the line is the validator's
// judgement, which a participant opts into.
var nqLineNames = []struct{ line, in, out string }{
	// DTR 2.0.1 defines no $next-question of its own: SDC 3.0.0's applies.
	{"DTR 2.0.1 (SDC 3.0.0's operation)", "questionnaire-response", "return"},
	{"DTR 2.1.0's Parameters profiles", "in", "out"},
	{"DTR 2.1.0's operation", "questionnaire-response-in", "questionnaire-response-out"},
	{"DTR 2.2.0", "questionnaire-response", "return"},
	{"the deployed reference payers' answer", "questionnaire-response", "questionnaire-response"},
}

// nqParamsUnder wraps resource as a Parameters with one parameter under each
// of names, in order.
func nqParamsUnder(resource string, names ...string) []byte {
	params := make([]string, len(names))
	for i, n := range names {
		params[i] = resourceParam(n, resource)
	}
	return dtrParams(params...)
}

// nqAnswerQR is the QuestionnaireResponse of a $next-question answer about
// subject: its contained Questionnaire holds the delivered group 1.
func nqAnswerQR(t *testing.T, subject string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"resourceType": "QuestionnaireResponse", "status": "in-progress",
		"subject":   map[string]string{"reference": subject},
		"contained": []map[string]any{{"resourceType": "Questionnaire", "id": nextQuestionContainedID, "item": rawItems(t, adaptiveTree(t, "1"))}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// nqAnswerUnder is a $next-question answer about subject, carried under each
// of names; with no name it is the bare QuestionnaireResponse, SDC's form for
// an operation whose one output is a resource.
func nqAnswerUnder(t *testing.T, subject string, names ...string) []byte {
	t.Helper()
	if len(names) == 0 {
		return []byte(nqAnswerQR(t, subject))
	}
	return nqParamsUnder(nqAnswerQR(t, subject), names...)
}

// The registered names are exactly those the pinned packages publish, and the
// one the deployed reference payers answer under.
func TestNextQuestionNames_AreThePublishedNames(t *testing.T) {
	if want := []string{"in", "questionnaire-response-in", "questionnaire-response"}; !slices.Equal(nextQuestionInputNames, want) {
		t.Fatalf("input names %q, want %q", nextQuestionInputNames, want)
	}
	if want := []string{"out", "questionnaire-response-out", "return", "questionnaire-response"}; !slices.Equal(nextQuestionAnswerNames, want) {
		t.Fatalf("answer names %q, want %q", nextQuestionAnswerNames, want)
	}
	for _, row := range nqLineNames {
		if !slices.Contains(nextQuestionInputNames, row.in) || !slices.Contains(nextQuestionAnswerNames, row.out) {
			t.Fatalf("%s: %q / %q is not registered", row.line, row.in, row.out)
		}
	}
}

// An answer is read under every registered answer name and as a bare
// QuestionnaireResponse; an input's name alone is no answer, and an answer
// that carries the QuestionnaireResponse under two parameters reads two ways.
func TestParseNextQuestionResponse_ReadsEveryRegisteredName(t *testing.T) {
	for _, name := range nextQuestionAnswerNames {
		qr, items, err := parseNextQuestionResponse(nqAnswerUnder(t, "Patient/X", name))
		if err != nil || len(items) != 1 || !bytes.Equal(qr, []byte(nqAnswerQR(t, "Patient/X"))) {
			t.Fatalf("%q: err=%v items=%d qr=%s, want the QuestionnaireResponse read", name, err, len(items), qr)
		}
	}
	qr, items, err := parseNextQuestionResponse(nqAnswerUnder(t, "Patient/X"))
	if err != nil || len(items) != 1 || !bytes.Equal(qr, []byte(nqAnswerQR(t, "Patient/X"))) {
		t.Fatalf("bare: err=%v items=%d, want the QuestionnaireResponse read", err, len(items))
	}
	for _, name := range []string{"in", "questionnaire-response-in", "QuestionnaireResponse", "Return"} {
		if _, _, err := parseNextQuestionResponse(nqAnswerUnder(t, "Patient/X", name)); err == nil || errors.Is(err, errNextQuestionAnswerTwoWays) {
			t.Fatalf("%q: err=%v, want no answer read", name, err)
		}
	}
	for _, names := range [][]string{{"out", "return"}, {"return", "return"}, {"questionnaire-response", "questionnaire-response-out"}} {
		if _, _, err := parseNextQuestionResponse(nqAnswerUnder(t, "Patient/X", names...)); !errors.Is(err, errNextQuestionAnswerTwoWays) {
			t.Fatalf("%q: err=%v, want it read two ways", names, err)
		}
	}
}

// A round is read under every registered input name; an answer's name alone
// is no input, and a round under two parameters reads two ways.
func TestFramedNextQuestionInput_ReadsEveryRegisteredName(t *testing.T) {
	qr := nextQuestionQR(dtrFrameMember)
	for _, name := range nextQuestionInputNames {
		subject, named, read := framedNextQuestionSubjectNamed(nqParamsUnder(qr, name))
		if read != nextQuestionInputRead || !named || subject != "Patient/"+dtrFrameMember {
			t.Fatalf("%q: %q named=%v read=%v, want the subject read", name, subject, named, read)
		}
	}
	for _, name := range []string{"out", "return", "questionnaire-response-out", "Questionnaire-Response"} {
		if _, _, read := framedNextQuestionSubjectNamed(nqParamsUnder(qr, name)); read != nextQuestionNotInput {
			t.Fatalf("%q: read=%v, want no input", name, read)
		}
	}
	for _, names := range [][]string{{"in", "questionnaire-response"}, {"in", "in"}, {"questionnaire-response-in", "questionnaire-response"}} {
		if _, _, read := framedNextQuestionSubjectNamed(nqParamsUnder(qr, names...)); read != nextQuestionReadTwoWays {
			t.Fatalf("%q: read=%v, want it read two ways", names, read)
		}
	}
}

// At every level and at each line's names, the payer's gateway carries the
// round to the payer's system exactly as sent and relays the answer exactly,
// recording no finding; under each name an answer about another patient
// meets the patient fence as it does under any other (patient.answer: carried
// at none, recorded at observe and structural, refused at strict).
func TestLevelPayerDTR_NextQuestionUnderEveryNameIsCarriedAndFenced(t *testing.T) {
	t.Parallel()
	rows := append(slices.Clone(nqLineNames), struct{ line, in, out string }{"a bare QuestionnaireResponse answer", "questionnaire-response", ""})
	for _, row := range rows {
		var outNames []string
		if row.out != "" {
			outNames = []string{row.out}
		}
		input := nqParamsUnder(nextQuestionQR(dtrFrameMember), row.in)
		for _, level := range allLevels {
			t.Run(row.line+"/"+level.String(), func(t *testing.T) {
				p := newLevelPayer(t, level)
				answer := nqAnswerUnder(t, "Patient/"+dtrFrameMember, outNames...)
				p.partner.respByPath[nextPath] = answer
				got := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationNextQuestion, input)
				if got.status != http.StatusOK || !got.framed || !bytes.Equal(got.body, answer) {
					t.Fatalf("answer = %d framed=%v %s, want the payer's answer relayed exactly", got.status, got.framed, got.body)
				}
				if p.partner.lastPath != nextPath || !bytes.Equal(p.partner.lastBody, input) {
					t.Fatalf("the payer's system received %s %s, want the round as sent", p.partner.lastPath, p.partner.lastBody)
				}
				if fs := p.content(); len(fs) != 0 {
					t.Fatalf("a conformant round recorded %v", findingsText(fs))
				}
			})
			t.Run(row.line+"/another patient/"+level.String(), func(t *testing.T) {
				p := newLevelPayer(t, level)
				answer := nqAnswerUnder(t, "Patient/"+dtrOtherMember, outNames...)
				p.partner.respByPath[nextPath] = answer
				got := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationNextQuestion, input)
				p.wantAnswerRow(t, "dtr-questionnaire-fetch", got, nextPath, answer, RulePatientAnswer, http.StatusForbidden, "response patient does not match request patient")
			})
		}
	}
}

// An answer carrying its QuestionnaireResponse under more than one registered
// name can be read two ways: it is refused at every level on message
// integrity, as a repeated member is, and the payer's system's answer is
// recorded malformed.
func TestLevelPayerDTR_AnAnswerReadTwoWaysRefusesOnIntegrity(t *testing.T) {
	t.Parallel()
	for _, names := range [][]string{{"out", "return"}, {"return", "return"}, {"questionnaire-response", "questionnaire-response-out"}} {
		for _, level := range allLevels {
			t.Run(strings.Join(names, "+")+"/"+level.String(), func(t *testing.T) {
				p, got := newRecordingLevelPayer(t, level)
				p.partner.respByPath[nextPath] = nqAnswerUnder(t, "Patient/"+dtrFrameMember, names...)
				ans := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationNextQuestion, nqParamsUnder(nextQuestionQR(dtrFrameMember), "questionnaire-response"))
				if ans.status != http.StatusBadGateway || !strings.Contains(string(ans.body), msgNextQuestionAnswerTwoWays) {
					t.Fatalf("answer = %d %s, want 502 naming %q", ans.status, ans.body, msgNextQuestionAnswerTwoWays)
				}
				if !ans.framed {
					t.Fatalf("the refusal was not framed: %d", ans.status)
				}
				if fs := p.content(); len(fs) != 0 || len(p.skipped) != 0 {
					t.Fatalf("a network rule records and skips nothing: %v %+v", findingsText(fs), p.skipped)
				}
				rec := got.only(t)
				if rec.Outcome != ExchangeRefused || rec.Rule != RefusalIntegrity || rec.Backend == nil || rec.Backend.ErrorClass != BackendMalformed {
					t.Fatalf("record = %s/%s backend %+v, want refused on integrity, the answer malformed", rec.Outcome, rec.Rule, rec.Backend)
				}
			})
		}
	}
}

// An answer the fence cannot read is never read as one whose patient passed:
// under a name no package publishes, an answer about another patient is
// judged as an answer this gateway cannot read (answer.shape: carried at none,
// where no content check runs, recorded at observe, refused at structural and
// strict) and is never given a patient.answer verdict it could not make.
func TestLevelPayerDTR_AnUnreadAnswerIsNeverReadAsPassed(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"Return", "response"} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				p, got := newRecordingLevelPayer(t, level)
				answer := nqAnswerUnder(t, "Patient/"+dtrOtherMember, name)
				p.partner.respByPath[nextPath] = answer
				ans := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationNextQuestion, nqParamsUnder(nextQuestionQR(dtrFrameMember), "questionnaire-response"))
				p.wantAnswerRow(t, "dtr-questionnaire-fetch", ans, nextPath, answer, RuleAnswerShape, http.StatusBadGateway, "next-question response is not a questionnaire-response")
				for _, f := range p.content() {
					if f.Rule == RulePatientAnswer {
						t.Fatalf("an answer that cannot be read was judged on its patient: %v", findingsText(p.content()))
					}
				}
				rec := got.only(t)
				if level == EnforcementNone {
					if rec.Findings.Count != 0 || rec.Outcome == ExchangeRefused {
						t.Fatalf("at none no content check runs and the answer is carried: %+v", rec)
					}
					return
				}
				// The finding itself is asserted above (wantAnswerRow); the
				// record says the payer's answer could not be read.
				if rec.Backend == nil || rec.Backend.ErrorClass != BackendMalformed {
					t.Fatalf("at %s the record must say the answer could not be read: backend %+v", level, rec.Backend)
				}
			})
		}
	}
}
