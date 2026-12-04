//go:build !shn_coreonly

package engine

import (
	"bytes"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	"github.com/SmartHealthNetwork/shn-gateway/pa/dtraddress"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// A DTR $next-question round is carried at each DTR line, in that line's own
// names, with every gateway declaring the line and translation between lines
// and enrichment off: the participants' defaults, at every conformance level.
// Each line is its own top-level test, so the engine's hash shards spread
// them, and each asserts the line the round was carried at, read from a
// sealed frame or the gateway's exchange record, not the line the test meant
// to set.
//
// At the provider's gateway, a round under each input name the line
// publishes, and posted on its own, is sent to the payer at the line exactly
// as the client posted it, and the payer's answer under each output name the
// line publishes, and on its own, reaches the client byte for byte. At the
// payer's gateway, a round framed as the provider's gateway carries one,
// claiming the line and naming the payer's address at that line with the tag
// issued for it, is delivered at that address and answered at the line; the
// round reaches the payer's system as sent, and the answer is relayed
// exactly. Each gateway's exchange record names the line and no carry
// between lines. At each line the same tables carry an answer that completes
// the form, an answer whose QuestionnaireResponse contains a Library and a
// ValueSet, and the payer's 400 with its OperationOutcome on an invalid
// round; the provider's gateway re-keys the answer's adaptive address to its
// own address at the line (E-12), and the payer's gateway restores an address
// it issued at the line before its system sees the round (E-13).
//
// Every round and answer is an adaptive QuestionnaireResponse whose one
// contained Questionnaire carries questionnaireAdaptive.

func TestDTRNextQuestion_CarriedAtDTR20(t *testing.T) {
	t.Parallel()
	nqCarriedAtLine(t, "2.0")
}

func TestDTRNextQuestion_CarriedAtDTR21(t *testing.T) {
	t.Parallel()
	nqCarriedAtLine(t, "2.1")
}

func TestDTRNextQuestion_CarriedAtDTR22(t *testing.T) {
	t.Parallel()
	nqCarriedAtLine(t, "2.2")
}

// nqLineForms is, per DTR line, the gateways' declaration and the names the
// line publishes for a round's input and for its answer; "" is the
// QuestionnaireResponse posted or answered on its own. DTR 2.0.1 defines no
// $next-question of its own, so SDC 3.0.0's names apply there; DTR 2.1.0
// publishes two pairs, its Parameters profiles' and its operation's.
var nqLineForms = map[string]struct {
	declared []string
	in, out  []string
}{
	"2.0": {declares20, []string{"questionnaire-response", ""}, []string{"return", ""}},
	"2.1": {declares21, []string{"in", "questionnaire-response-in", ""}, []string{"out", "questionnaire-response-out", ""}},
	"2.2": {declares22, []string{"questionnaire-response", ""}, []string{"return", ""}},
}

// nqUnder is resource under name, or resource on its own when name is "".
func nqUnder(resource []byte, name string) []byte {
	if name == "" {
		return resource
	}
	return nqParamsUnder(string(resource), name)
}

// nqNameLabel names a parameter name in a subtest's name.
func nqNameLabel(name string) string {
	if name == "" {
		return "on its own"
	}
	return name
}

const (
	nqItem1 = `{"linkId":"1","type":"boolean","text":"Has the patient tried conservative therapy?"}`
	nqItem2 = `{"linkId":"2","type":"choice","text":"Which therapy?","answerValueSet":"#therapies"}`
	nqAns1  = `{"linkId":"1","answer":[{"valueBoolean":true}]}`
	// nqAdaptiveTrue is questionnaireAdaptive stating only that the form is
	// adaptive, with no address of its own.
	nqAdaptiveTrue = `"valueBoolean":true`
)

// nqAdaptiveQR is an adaptive QuestionnaireResponse about subject with
// status: its one contained Questionnaire carries questionnaireAdaptive
// (adaptive, an extension value) and items, beside the extra contained
// resources, and it answers answers.
func nqAdaptiveQR(subject, status, adaptive, items, extra, answers string) []byte {
	contained := `{"resourceType":"Questionnaire","id":"q","status":"active",` +
		`"extension":[{"url":"` + questionnaireAdaptiveExtension + `",` + adaptive + `}],"item":[` + items + `]}`
	if extra != "" {
		contained += "," + extra
	}
	return []byte(`{"resourceType":"QuestionnaireResponse","status":"` + status + `","contained":[` + contained + `],` +
		`"questionnaire":"#q","subject":{"reference":"` + subject + `"},"item":[` + answers + `]}`)
}

// nqRoundFor is a round about subject: the first question answered.
func nqRoundFor(subject string) []byte {
	return nqAdaptiveQR(subject, "in-progress", nqAdaptiveTrue, nqItem1, "", nqAns1)
}

// nqNextAnswer is the payer's answer about subject posing the next question,
// its adaptive extension adaptive.
func nqNextAnswer(subject, adaptive string) []byte {
	return nqAdaptiveQR(subject, "in-progress", adaptive, nqItem1+","+nqItem2, "", nqAns1)
}

// nqLibraryAnswer poses the next question with the CQL Library and the
// ValueSet it needs, contained beside the Questionnaire.
func nqLibraryAnswer(subject string) []byte {
	library := `{"resourceType":"Library","id":"rules","status":"active",` +
		`"type":{"coding":[{"system":"http://terminology.hl7.org/CodeSystem/library-type","code":"logic-library"}]},` +
		`"content":[{"contentType":"text/cql","data":"bGlicmFyeSBSdWxlcw=="}]}`
	valueSet := `{"resourceType":"ValueSet","id":"therapies","status":"active","url":"http://example.org/ValueSet/therapies"}`
	return nqAdaptiveQR(subject, "in-progress", nqAdaptiveTrue, nqItem1+","+nqItem2, library+","+valueSet, nqAns1)
}

// nqCompletingAnswer ends the form: complete, every question answered, no
// further item.
func nqCompletingAnswer(subject string) []byte {
	return nqAdaptiveQR(subject, "completed", nqAdaptiveTrue, nqItem1, "", nqAns1)
}

// nqInvalidRoundOutcome is the payer's OperationOutcome for a round its
// Questionnaire's rules find invalid.
var nqInvalidRoundOutcome = []byte(`{"resourceType":"OperationOutcome","issue":[{"severity":"error","code":"invalid",` +
	`"diagnostics":"item 1 requires an answer"}]}`)

// nqAnswerCases are the answers carried at each line beyond the next
// question itself, each under the line's first output name.
var nqAnswerCases = []struct {
	name   string
	status int
	body   func(subject, out string) []byte
}{
	{"an answer that completes the form", http.StatusOK, func(subject, out string) []byte {
		return nqUnder(nqCompletingAnswer(subject), out)
	}},
	{"an answer containing a Library and a ValueSet", http.StatusOK, func(subject, out string) []byte {
		return nqUnder(nqLibraryAnswer(subject), out)
	}},
	{"the payer's 400 on an invalid round", http.StatusBadRequest, func(string, string) []byte {
		return nqInvalidRoundOutcome
	}},
}

func nqCarriedAtLine(t *testing.T, line string) {
	t.Helper()
	form, ok := nqLineForms[line]
	if !ok {
		t.Fatalf("no DTR line %q", line)
	}
	provider, payer := "Patient/"+prefetchMember, "Patient/"+dtrFrameMember
	for _, in := range form.in {
		for _, out := range form.out {
			name := "in " + nqNameLabel(in) + ", out " + nqNameLabel(out)
			for _, level := range allLevels {
				t.Run("provider's gateway/"+name+"/"+level.String(), func(t *testing.T) {
					nqIngressCarriesAtLine(t, line, level, nqUnder(nqRoundFor(provider), in), http.StatusOK, nqUnder(nqNextAnswer(provider, nqAdaptiveTrue), out))
				})
				t.Run("payer's gateway/"+name+"/"+level.String(), func(t *testing.T) {
					round := nqUnder(nqRoundFor(payer), in)
					nqPayerCarriesAtLine(t, line, level, nil, round, round, http.StatusOK, nqUnder(nqNextAnswer(payer, nqAdaptiveTrue), out))
				})
			}
		}
	}
	in, out := form.in[0], form.out[0]
	for _, level := range allLevels {
		for _, c := range nqAnswerCases {
			t.Run("provider's gateway/"+c.name+"/"+level.String(), func(t *testing.T) {
				nqIngressCarriesAtLine(t, line, level, nqUnder(nqRoundFor(provider), in), c.status, c.body(provider, out))
			})
			t.Run("payer's gateway/"+c.name+"/"+level.String(), func(t *testing.T) {
				round := nqUnder(nqRoundFor(payer), in)
				nqPayerCarriesAtLine(t, line, level, nil, round, round, c.status, c.body(payer, out))
			})
		}
		t.Run("provider's gateway/the answer's address re-keyed/"+level.String(), func(t *testing.T) {
			nqIngressRekeysAtLine(t, line, level, nqUnder(nqRoundFor(provider), in), out)
		})
		t.Run("payer's gateway/an issued address restored/"+level.String(), func(t *testing.T) {
			nqPayerRestoresAtLine(t, line, level, in, out)
		})
	}
}

// nqIngressAt is the provider's gateway of an in-process exchange declaring
// line, at level, with translation and enrichment off, its payer declaring
// the same line, framed DTR operations and the adaptive-address token.
func nqIngressAt(t *testing.T, line string, level ConformanceEnforcement) (*inProcessExchange, http.Handler, *exchangeRecords) {
	t.Helper()
	env, h, got := nqExchange(t, level, true, func(c *Config) {
		c.DeclaredContractVersions = nqLineForms[line].declared
		c.TranslateIGLines = false
	})
	optInEnrichment(env.originator, false)
	entry, ok := env.originator.cfg.Reg.Lookup(env.payerID)
	if !ok {
		t.Fatal("no payer in the registry")
	}
	entry.ContractVersions = nqLineForms[line].declared
	env.originator.cfg.Reg.Set(env.payerID, entry)
	return env, h, got
}

// nqIngressPath is the payer's adaptive address at line, as the provider's
// gateway issues it.
func nqIngressPath(line, remainder string) string {
	return "/dtr/payer/payer/" + line + "/" + nqTag + remainder + "/Questionnaire/$next-question"
}

// nqSentAtLine fails unless the round left the provider's gateway once, at
// line, exactly as posted, and its exchange record names the line.
func nqSentAtLine(t *testing.T, env *inProcessExchange, path, line string, round []byte) {
	t.Helper()
	forwardedOnce(t, env, path)
	if got, want := frameClaim(t, env.lastRequestPayload()), "pa.dtr@"+line; got != want {
		t.Fatalf("the round was sent at %q, want %q", got, want)
	}
	if op, sent := sentOperation(t, env); op != shnsdk.FrameOperationNextQuestion || !bytes.Equal(sent, round) {
		t.Fatalf("the payer's side received %q with other bytes:\n got %s\nwant %s", op, sent, round)
	}
}

// nqIngressCarriesAtLine posts round to the provider's gateway at line and
// level, its payer answering with status and answer; it fails unless the
// round was sent once, at the line, exactly as posted, and the answer
// reached the client exactly.
func nqIngressCarriesAtLine(t *testing.T, line string, level ConformanceEnforcement, round []byte, status int, answer []byte) {
	t.Helper()
	env, h, got := nqIngressAt(t, line, level)
	env.payerReturns(framedAnswer(answer, "application/fhir+json", status))
	path := nqIngressPath(line, "")
	rec := nqPost(h, path, round)
	wantWritten(t, rec, status, "application/fhir+json", answer)
	nqSentAtLine(t, env, path, line, round)
	nqRecordedAtLine(t, got.only(t), line)
}

// nqIngressRekeysAtLine posts round to the provider's gateway at line and
// level, its payer answering under out with an answer whose adaptive address
// its gateway issued a tag for; the answer reaches the client with that
// address re-keyed to the provider's gateway's own address for the payer at
// the line, the edit named on the answer and on the record, and nothing else
// changed.
func nqIngressRekeysAtLine(t *testing.T, line string, level ConformanceEnforcement, round []byte, out string) {
	t.Helper()
	env, h, got := nqIngressAt(t, line, level)
	env.originator.cfg.IngressBaseURL = rekeyIngress + "/"
	subject := "Patient/" + prefetchMember
	payersAddress := `"valueUrl":"` + rekeyBase + `/forms/a"`
	ownAddress := `"valueUrl":"` + rekeyIngress + "/dtr/payer/payer/" + line + "/" + rekeyTagA + `/forms/a"`
	nqTypedAnswer(env, nqUnder(nqNextAnswer(subject, payersAddress), out), "application/fhir+json", true)
	path := nqIngressPath(line, "/forms/a")
	rec := nqPost(h, path, round)
	wantWritten(t, rec, http.StatusOK, "application/fhir+json", nqUnder(nqNextAnswer(subject, ownAddress), out))
	if v := rec.Header().Values(EditedHeader); !slices.Equal(v, []string{"dtr-adaptive-address-rekey"}) {
		t.Fatalf("%s = %q", EditedHeader, v)
	}
	nqSentAtLine(t, env, path, line, round)
	x := got.only(t)
	nqRecordedAtLine(t, x, line)
	if !slices.Contains(x.Edits, string(relay.EditDTRAdaptiveAddressRekey)) || x.AnswerLine != "pa.dtr@"+line {
		t.Fatalf("recorded edits %v, answer line %q; want the re-key, at pa.dtr@%s", x.Edits, x.AnswerLine, line)
	}
}

// nqRecordedAtLine fails unless x is a leg that ran at line, carried between
// no two lines, and was not refused.
func nqRecordedAtLine(t *testing.T, x ExchangeRecord, line string) {
	t.Helper()
	if x.Outcome == ExchangeRefused {
		t.Fatalf("a carried round recorded as refused: %+v", x)
	}
	if x.ContractLine != line || len(x.LineCarried) != 0 {
		t.Fatalf("recorded at line %q, carried between lines %v; want %s and none", x.ContractLine, x.LineCarried, line)
	}
}

// nqPayerRig is a payer's gateway and the exchange records it produced.
type nqPayerRig struct {
	p    *levelPayer
	recs *exchangeRecords
	line string
}

// nqPayerAt is the payer's gateway declaring line and serving it, and only
// it, at level, with translation and enrichment off, its exchange records
// observed.
func nqPayerAt(t *testing.T, line string, level ConformanceEnforcement) *nqPayerRig {
	t.Helper()
	p := newLevelPayer(t, level)
	// The payer's gateway answers a round at the line the round claims only
	// where it serves that line.
	p.g.cfg.DeclaredContractVersions = nqLineForms[line].declared
	p.g.cfg.ValidatorsByContractLine = contractLanes(map[string]shnsdk.Validator{line: shnsdk.NewFakeValidator()})
	p.g.cfg.TranslateIGLines = false
	optInEnrichment(p.g, false)
	var recs exchangeRecords
	p.g.cfg.ExchangeObserved = recs.observe
	return &nqPayerRig{p: p, recs: &recs, line: line}
}

// nqRemainder is the remainder of the payer's adaptive address every round
// here is called at: its system answers rounds under its base plus this.
const nqRemainder = "/forms/a"

// issuedTag is the tag this payer's gateway issued the requesting provider
// for the payer's adaptive address at the rig's line.
func (r *nqPayerRig) issuedTag() string {
	return r.p.g.paState().addressKey.Tag(dtraddress.Address{Family: dtraddress.FamilyPayer, Payer: r.p.g.cfg.HolderID,
		Provider: r.p.requester.ID, Line: r.line, Base: r.p.partner.srv.URL, Remainder: nqRemainder})
}

// send delivers round to the payer's gateway as the provider's gateway
// carries it: in a request frame claiming the rig's line and naming the
// address it was called at, the payer's address at that line with the tag
// issued for it.
func (r *nqPayerRig) send(t *testing.T, round []byte) payerAnswer {
	t.Helper()
	return r.p.sendFramed(t, "dtr-questionnaire-fetch", map[string]string{
		shnsdk.FrameHeaderOperation:        shnsdk.FrameOperationNextQuestion,
		shnsdk.FrameHeaderContractVersion:  "pa.dtr@" + r.line,
		shnsdk.FrameHeaderOperationSubpath: "/payer/" + r.line + "/" + r.issuedTag() + nqRemainder,
	}, round, r.p.pci)
}

// nqPayerCarriesAtLine delivers round to the payer's gateway at line and
// level (rig, when set, is that gateway, made by nqPayerAt), its system
// answering with status and answer. It fails unless the round was delivered
// at the address it names and the payer's system received want there, the
// answer was relayed exactly, the gateway answered at the line the round
// claims (its record names the line and no carry between lines), and no
// content finding was recorded. A relayed answer's frame states no line of
// its own: the gateway never stamps bytes it did not build. It returns the
// gateway's exchange record.
func nqPayerCarriesAtLine(t *testing.T, line string, level ConformanceEnforcement, rig *nqPayerRig, round, want []byte, status int, answer []byte) ExchangeRecord {
	t.Helper()
	if rig == nil {
		rig = nqPayerAt(t, line, level)
	}
	p := rig.p
	at := nqRemainder + nextPath
	if status == http.StatusOK {
		p.partner.respByPath[at] = answer
	} else {
		p.partner.status, p.partner.errBody = status, answer
	}
	got := rig.send(t, round)
	if got.status != status || !got.framed || !bytes.Equal(got.body, answer) {
		t.Fatalf("answer = %d framed=%v %s, want %d with the payer's answer relayed exactly", got.status, got.framed, got.body, status)
	}
	if p.partner.lastPath != at || !bytes.Equal(p.partner.lastBody, want) {
		t.Fatalf("the payer's system received %s\n%s\nwant %s\n%s", p.partner.lastPath, p.partner.lastBody, at, want)
	}
	if claim := got.frame[shnsdk.FrameHeaderContractVersion]; claim != "" {
		t.Fatalf("the payer's own answer was stamped %q", claim)
	}
	x := rig.recs.only(t)
	nqRecordedAtLine(t, x, line)
	if fs := p.content(); len(fs) != 0 {
		t.Fatalf("a round carried at %s recorded %v", line, findingsText(fs))
	}
	return x
}

// nqPayerRestoresAtLine delivers, under in, a round whose adaptive address is
// one the payer's gateway issued at line: its system receives the round with
// its own address restored and nothing else changed, the restore is on the
// record, and the answer, under out, is relayed exactly.
func nqPayerRestoresAtLine(t *testing.T, line string, level ConformanceEnforcement, in, out string) {
	t.Helper()
	rig := nqPayerAt(t, line, level)
	p := rig.p
	issued := `"valueUrl":"https://provider-gw.example/dtr/payer/` + p.g.cfg.HolderID + "/" + line + "/" + rig.issuedTag() + nqRemainder + `"`
	restored := `"valueUrl":"` + p.partner.srv.URL + nqRemainder + `"`
	subject := "Patient/" + dtrFrameMember
	round := nqUnder(nqAdaptiveQR(subject, "in-progress", issued, nqItem1, "", nqAns1), in)
	want := nqUnder(nqAdaptiveQR(subject, "in-progress", restored, nqItem1, "", nqAns1), in)
	if !strings.Contains(string(round), issued) || bytes.Equal(round, want) {
		t.Fatalf("fixture: the round does not carry the issued address")
	}
	x := nqPayerCarriesAtLine(t, line, level, rig, round, want, http.StatusOK, nqUnder(nqNextAnswer(subject, nqAdaptiveTrue), out))
	if !slices.Contains(x.Edits, string(relay.EditDTRAdaptiveAddressRestore)) {
		t.Fatalf("recorded edits %v, want the restore", x.Edits)
	}
}
