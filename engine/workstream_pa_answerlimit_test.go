//go:build !shn_coreonly

package engine

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"testing"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// packageAnswerOf is a questionnaire package answer of exactly n bytes: a
// Bundle holding one Library whose base64 content fills it, the shape a
// package of Library questionnaires has, with trailing
// whitespace for the remainder.
func packageAnswerOf(t *testing.T, n int) []byte {
	t.Helper()
	head := `{"resourceType":"Bundle","type":"collection","entry":[{"resource":{"resourceType":"Library","id":"big","status":"active",` +
		`"type":{"coding":[{"system":"http://terminology.hl7.org/CodeSystem/library-type","code":"logic-library"}]},"content":[{"contentType":"text/cql","data":"`
	const tail = `"}]}}]}`
	pad := n - len(head) - len(tail)
	if pad < 0 {
		t.Fatalf("an answer of %d bytes is shorter than its frame", n)
	}
	data := pad - pad%4
	return []byte(head + strings.Repeat("A", data) + tail + strings.Repeat(" ", pad-data))
}

const mib = 1 << 20

// The payer's gateway holds its system's answer to the limit the leg's
// requester reads, as the Hub states it: on the questionnaire fetch, a
// requester that reads 22 MiB has an answer up to the leg's 16 MiB of body
// carried byte for byte, and one byte more refused for its size as delivered,
// at every level. A requester that states nothing, or something unreadable,
// reads 8 MiB, as every released requester does; one that states more than
// the leg carries reads the leg's limit; every other leg keeps 8 MiB. Nothing
// stays held after any of them.
func TestInbound_AnAnswerIsHeldToTheLimitItsRequesterReads(t *testing.T) {
	t.Parallel()
	request := dtrPackage(dtrStopOwn)
	leg22 := strconv.Itoa(shnsdk.MaxResponseBytesFor("dtr-questionnaire-fetch"))
	rows := map[string]struct {
		stated        string
		size          int
		carried       bool
		gzip, lengthy bool
	}{
		"exactly 16 MiB, gzip-coded":                 {stated: leg22, size: shnsdk.MaxQuestionnaireAnswerBytes, carried: true, gzip: true},
		"one byte over 16 MiB, gzip-coded":           {stated: leg22, size: shnsdk.MaxQuestionnaireAnswerBytes + 1, gzip: true},
		"12 MiB, gzip-coded, nothing stated":         {size: 12 * mib, gzip: true},
		"12 MiB, its length stated":                  {stated: leg22, size: 12 * mib, carried: true, lengthy: true},
		"one byte over 16 MiB, its length stated":    {stated: leg22, size: shnsdk.MaxQuestionnaireAnswerBytes + 1, lengthy: true},
		"12 MiB, read to the leg's limit":            {stated: leg22, size: 12 * mib, carried: true},
		"exactly 16 MiB, read to the leg's limit":    {stated: leg22, size: shnsdk.MaxQuestionnaireAnswerBytes, carried: true},
		"one byte over 16 MiB":                       {stated: leg22, size: shnsdk.MaxQuestionnaireAnswerBytes + 1, carried: false},
		"12 MiB, stated above the leg's limit":       {stated: strconv.Itoa(100 * mib), size: 12 * mib, carried: true},
		"one byte over 16 MiB, stated above the leg": {stated: strconv.Itoa(100 * mib), size: shnsdk.MaxQuestionnaireAnswerBytes + 1, carried: false},
		"12 MiB, nothing stated":                     {stated: "", size: 12 * mib, carried: false},
		"12 MiB, stated unreadably":                  {stated: "22MiB", size: 12 * mib, carried: false},
		"5 MiB, nothing stated":                      {stated: "", size: 5 * mib, carried: true},
		"12 MiB, stated 12 MiB":                      {stated: strconv.Itoa(12 * mib), size: 12 * mib, carried: false},
	}
	for name, row := range rows {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				p, got := newRecordingLevelPayer(t, level)
				p.answerMax = row.stated
				p.partner.gzipAnswer, p.partner.statedLength = row.gzip, row.lengthy
				answer := packageAnswerOf(t, row.size)
				p.partner.respByPath[packagePath] = answer
				ans := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage, request)
				if row.carried {
					if ans.status != http.StatusOK || !bytes.Equal(ans.body, answer) {
						t.Fatalf("answer %d of %d bytes (%.120s), want the %d bytes carried as sent", ans.status, len(ans.body), ans.body, len(answer))
					}
				} else {
					if ans.status != http.StatusBadGateway || string(bytes.TrimSpace(ans.body)) != attestedSize || ans.header.Get(HubDeliveredHeader) != "yes" {
						t.Fatalf("answer %d delivered=%q %.200s, want the raw 502 attested delivered", ans.status, ans.header.Get(HubDeliveredHeader), ans.body)
					}
					wantRefusal(t, got.only(t), http.StatusBadGateway, RefusedByPayerGateway, answerSizeRule)
				}
				if held := p.g.bodies.held; held != 0 {
					t.Fatalf("%d bytes held after the leg, want none", held)
				}
			})
		}
	}
}

// Every other leg keeps 8 MiB, whatever its requester states.
func TestInbound_EveryOtherLegKeeps8MiB(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			p := eligibilityPayer(t, level, true)
			p.answerMax = strconv.Itoa(22 * mib)
			p.partner.respByPath[eligibilityPath] = bytes.Repeat([]byte(" "), maxPartnerBody+1)
			ans := p.send(t, "coverage-eligibility", "", eligibilityRequest(t, dtrFrameMember))
			if ans.status != http.StatusBadGateway || string(bytes.TrimSpace(ans.body)) != attestedSize {
				t.Fatalf("answer %d %.200s, want the 502 for size", ans.status, ans.body)
			}
		})
	}
}

// An answer over 8 MiB takes the body budget: the leg's whole effective
// limit, held until the answer is written. With no room it is refused at once
// as delivered, 502 with Retry-After on the answer-size rule, never a 503 and
// never queued: the system answered and may have acted. One at or under
// 8 MiB is never counted, so it is carried with no room. At a budget of the
// 512 MiB hosted default's (51.2 MiB), two large answers are held at once and a
// third is refused; once one is answered, the third is carried. Every level.
func TestInbound_ALargeAnswerWithNoRoomIsRefusedDelivered(t *testing.T) {
	t.Parallel()
	request := dtrPackage(dtrStopOwn)
	leg22 := shnsdk.MaxResponseBytesFor("dtr-questionnaire-fetch")
	want := `{"error":"` + refusalAnswerAtCapacity + `","rule":"` + answerSizeRule + `"}`
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			p, got := newRecordingLevelPayer(t, level)
			p.answerMax = strconv.Itoa(leg22)
			p.g.bodies = &bodyBudget{limit: 512 * mib / 10}
			// Two large answers already held.
			first, ok1 := p.g.bodies.acquire(int64(leg22))
			second, ok2 := p.g.bodies.acquire(int64(leg22))
			if !ok1 || !ok2 {
				t.Fatal("the default hosted budget holds two large answers")
			}
			large := packageAnswerOf(t, 12*mib)
			p.partner.respByPath[packagePath] = large
			// Stated and unstated lengths are each refused for room: a stated
			// one before any of it is read.
			p.partner.statedLength = true
			if ans := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage, request); ans.status != http.StatusBadGateway || ans.header.Get("Retry-After") == "" {
				t.Fatalf("a stated 12 MiB answer with no room: %d Retry-After %q, want 502 with a wait", ans.status, ans.header.Get("Retry-After"))
			}
			p.partner.statedLength = false
			_ = got.only(t)
			got.reset()
			ans := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage, request)
			if ans.status != http.StatusBadGateway || string(bytes.TrimSpace(ans.body)) != want ||
				ans.header.Get(HubDeliveredHeader) != "yes" || ans.header.Get("Retry-After") != strconv.Itoa(bodyBudgetRetryAfter) {
				t.Fatalf("answer %d delivered=%q Retry-After=%q %.200s, want 502 delivered yes with a wait", ans.status, ans.header.Get(HubDeliveredHeader), ans.header.Get("Retry-After"), ans.body)
			}
			if ans.header.Get(NotActedHeader) != "" {
				t.Fatalf("a refusal after the system answered states %s %q", NotActedHeader, ans.header.Get(NotActedHeader))
			}
			wantRefusal(t, got.only(t), http.StatusBadGateway, RefusedByPayerGateway, answerSizeRule)

			small := packageAnswerOf(t, 8*mib)
			p.partner.respByPath[packagePath] = small
			if ans := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage, request); ans.status != http.StatusOK || !bytes.Equal(ans.body, small) {
				t.Fatalf("an 8 MiB answer with no room: %d, want it carried, never counted", ans.status)
			}

			first()
			p.partner.respByPath[packagePath] = large
			if ans := p.send(t, "dtr-questionnaire-fetch", shnsdk.FrameOperationQuestionnairePackage, request); ans.status != http.StatusOK || !bytes.Equal(ans.body, large) {
				t.Fatalf("with room again: %d, want the large answer carried", ans.status)
			}
			second()
			if held := p.g.bodies.held; held != 0 {
				t.Fatalf("%d bytes held after every leg, want none", held)
			}
		})
	}
}

// The label of every refusal of an answer for its size or for the room to hold
// it is the one constant answerSizeRule: limit, the rule of a bound the
// network itself sets.
func TestAnswerSizeRule_IsLimit(t *testing.T) {
	if answerSizeRule != RefusalLimit {
		t.Fatalf("answerSizeRule is %q, want limit", answerSizeRule)
	}
}
