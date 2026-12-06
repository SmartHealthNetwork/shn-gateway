//go:build !shn_coreonly

package engine

import (
	"bytes"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// answerLocationLeg is one leg E-24 is made on: what the payer's gateway is
// sent, and the path of its system the leg's answer comes from.
type answerLocationLeg struct {
	name, leg, operation, path string
	body                       func(t *testing.T, p *levelPayer) []byte
}

// answerLocationLegs are the legs whose 2xx answer the payer's gateway relays
// without its system's Location (E-24): CDS Hooks, both DTR operations, a DTR client's $expand and error report, a PAS
// submission, update and inquiry, coverage eligibility forwarded to the
// payer's own endpoint, and a CDex attachment submission.
func answerLocationLegs() []answerLocationLeg {
	return []answerLocationLeg{
		{"CRD order-select", "crd-order-select", "", crdSelectPath, func(*testing.T, *levelPayer) []byte {
			return conformantCRD("MBR-COVERED", "72148")
		}},
		{"CRD order-dispatch", "crd-order-dispatch", "", crdDispatchPath, func(*testing.T, *levelPayer) []byte { return []byte(crdDispatchRequest) }},
		{"DTR questionnaire-package", "dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage, packagePath, func(*testing.T, *levelPayer) []byte {
			return dtrPackage(resourceParam("coverage", dtrCoverage("cov-1", dtrFrameMember)), resourceParam("order", dtrOrder(dtrFrameMember)))
		}},
		{"DTR next-question", "dtr-questionnaire-fetch", shnsdk.FrameOperationNextQuestion, nextPath, func(*testing.T, *levelPayer) []byte {
			return nqParamsUnder(nextQuestionQR(dtrFrameMember), "questionnaire-response")
		}},
		{"DTR $expand", legDTRValueSetExpand, "", pathDTRExpand, func(*testing.T, *levelPayer) []byte {
			c := termCases[0]
			return c.body(c.canonical(c.key))
		}},
		{"DTR error report", legDTRQuestionnaireErrorLog, "", pathDTRErrorLog, func(*testing.T, *levelPayer) []byte {
			c := termCases[1]
			return c.body(c.canonical(c.key))
		}},
		{"PAS submit", "pas-claim", "", pasSubmitPath, func(t *testing.T, _ *levelPayer) []byte { return originatorBuiltConformantBundle(t, "MBR-COVERED") }},
		{"PAS update", "pas-claim-update", "", pasSubmitPath, func(t *testing.T, p *levelPayer) []byte {
			body, related := updateBundle(t)
			p.seedPend(t, related)
			return body
		}},
		{"PAS inquiry", "pas-claim-inquire", "", pasInquirePath, func(*testing.T, *levelPayer) []byte {
			return inquiryBundle("MBR-COVERED", "", "TRN-1", "72148")
		}},
		{"coverage eligibility", "coverage-eligibility", "", eligibilityPath, func(t *testing.T, p *levelPayer) []byte {
			WithEligibilityURL(p.partner.srv.URL + eligibilityPath)(p.g.cfg.Responder.(*nativeResponder))
			p.partner.respByPath[eligibilityPath] = payersEligibilityAnswer("Patient/" + dtrFrameMember)
			return eligibilityRequest(t, dtrFrameMember)
		}},
		{"CDex attachment submission", legCDexSubmit, "", cdexSubmitPath, func(_ *testing.T, p *levelPayer) []byte {
			p.partner.respByPath[cdexSubmitPath] = cdexPayersAnswer
			return cdexSubmissionBody("MBR-COVERED", cdexPayerCMS)
		}},
	}
}

// A payer's system that answers a CDS Hooks request, a DTR operation, a PAS
// submission, update or inquiry, a coverage eligibility request or a CDex
// attachment submission with a Location gets its answer relayed into the
// network without it, at every level (E-24): the body exactly as the
// system wrote it, its ETag and Retry-After still framed, since the body is
// unchanged, and no Location in the frame. The payer's gateway's record names
// the edit on the answer, which is the payer's own, edited. The address names
// the payer's own system; a provider's system could not reach it through the
// network.
func TestAnswerLocationRemove_APayersLocationIsRemovedAndRecorded(t *testing.T) {
	t.Parallel()
	for _, leg := range answerLocationLegs() {
		for _, level := range allLevels {
			t.Run(leg.name+"/"+level.String(), func(t *testing.T) {
				p, got := newRecordingLevelPayer(t, level)
				p.partner.answerHeader = http.Header{
					"Location":    {"https://payer-internal.example/fhir/ClaimResponse/cr-1/_history/1"},
					"Etag":        {`"v7"`},
					"Retry-After": {"30"},
				}
				body := leg.body(t, p)
				want := p.partner.respByPath[leg.path]
				ans := p.send(t, leg.leg, leg.operation, body)
				if ans.status != http.StatusOK || !ans.framed || !bytes.Equal(ans.body, want) {
					t.Fatalf("answer %d (framed %v) %s, want the payer's answer as its system wrote it", ans.status, ans.framed, ans.body)
				}
				if p.partner.lastPath != leg.path {
					t.Fatalf("the payer's system was called at %q, want %q", p.partner.lastPath, leg.path)
				}
				for name := range ans.frame {
					if strings.EqualFold(name, "Location") {
						t.Fatalf("the answer frame carries a Location: %v", ans.frame)
					}
				}
				if ans.frame[shnsdk.FrameHeaderETag] != `"v7"` || ans.frame[shnsdk.FrameHeaderRetryAfter] != "30" {
					t.Fatalf("the answer frame states %v, want the payer's ETag and Retry-After kept: the body is unchanged", ans.frame)
				}
				rec := got.only(t)
				if rec.AnswerOwnership != "edited" || !slices.Equal(rec.AnswerEdits, []string{string(relay.EditAnswerLocationRemove)}) {
					t.Fatalf("the payer's record names the answer %s with edits %v, want edited by E-24 alone", rec.AnswerOwnership, rec.AnswerEdits)
				}
			})
		}
	}
}

// An answer whose system states no Location, or only a blank one, is relayed
// exactly, with no edit made or recorded: the removal is made only on an
// answer that states one.
func TestAnswerLocationRemove_NoLocationIsRelayedExactly(t *testing.T) {
	t.Parallel()
	for _, leg := range answerLocationLegs() {
		for name, header := range map[string]http.Header{
			"no Location":      {"Etag": {`"v7"`}},
			"a blank Location": {"Location": {" "}, "Etag": {`"v7"`}},
		} {
			t.Run(leg.name+"/"+name, func(t *testing.T) {
				p, got := newRecordingLevelPayer(t, EnforcementNone)
				p.partner.answerHeader = header
				body := leg.body(t, p)
				want := p.partner.respByPath[leg.path]
				ans := p.send(t, leg.leg, leg.operation, body)
				if ans.status != http.StatusOK || !bytes.Equal(ans.body, want) || ans.frame[shnsdk.FrameHeaderETag] != `"v7"` {
					t.Fatalf("answer %d %s (frame %v), want the payer's answer and its ETag", ans.status, ans.body, ans.frame)
				}
				rec := got.only(t)
				if rec.AnswerOwnership != "relayed" || len(rec.AnswerEdits) != 0 {
					t.Fatalf("the payer's record names the answer %s with edits %v, want relayed exactly", rec.AnswerOwnership, rec.AnswerEdits)
				}
			})
		}
	}
}

// relayedAnswer makes the removal only through the registry: with E-24's row
// taken out of it, an answer stating a Location is refused as this gateway's
// own fault, never relayed with the Location silently dropped. An answer
// stating none is still relayed exactly.
func TestAnswerLocationRemove_TheRemovalReadsTheRegistry(t *testing.T) {
	held := relayEdits
	t.Cleanup(func() { relayEdits = held })
	up := upstreamReply{body: relay.NewBody([]byte(`{}`), relay.OriginUpstreamResponse), locations: []string{"https://payer-internal.example/x"}}
	p, err := relayedAnswer(up, "application/fhir+json")
	if err != nil || p.Ownership() != relay.OwnershipEdited || !slices.Equal(p.Edits(), []relay.EditID{relay.EditAnswerLocationRemove}) {
		t.Fatalf("with the registry's row the answer is %s %v (%v), want edited by E-24", p.Ownership(), p.Edits(), err)
	}
	relayEdits = slices.DeleteFunc(slices.Clone(held), func(e relay.Edit) bool { return e.ID == relay.EditAnswerLocationRemove })
	if p, err := relayedAnswer(up, "application/fhir+json"); err == nil || p.Ownership() != 0 {
		t.Fatalf("with no E-24 row the answer is %s (%v), want refused", p.Ownership(), err)
	}
	none := up
	none.locations = nil
	if p, err := relayedAnswer(none, "application/fhir+json"); err != nil || p.Ownership() != relay.OwnershipRelayed {
		t.Fatalf("an answer stating no Location is %s (%v), want relayed exactly", p.Ownership(), err)
	}
	// End to end, on every leg: the payer's system was asked and answered, and
	// its answer is not sent; the gateway's own fault stands in its place.
	for _, leg := range answerLocationLegs() {
		t.Run(leg.name, func(t *testing.T) {
			p, got := newRecordingLevelPayer(t, EnforcementNone)
			p.partner.answerHeader = http.Header{"Location": {"https://payer-internal.example/fhir/x/1"}}
			body := leg.body(t, p)
			want := p.partner.respByPath[leg.path]
			ans := p.send(t, leg.leg, leg.operation, body)
			if p.partner.lastPath != leg.path {
				t.Fatalf("the payer's system was called at %q, want %q", p.partner.lastPath, leg.path)
			}
			if ans.status != http.StatusInternalServerError || (len(want) > 0 && bytes.Contains(ans.body, want)) {
				t.Fatalf("answer %d (framed %v) %.300s, want this gateway's fault and not the payer's answer", ans.status, ans.framed, ans.body)
			}
			rec := got.only(t)
			if rec.Outcome == ExchangeAnswered || len(rec.AnswerEdits) != 0 {
				t.Fatalf("record %s with answer edits %v, want no answer relayed", rec.Outcome, rec.AnswerEdits)
			}
		})
	}
}
