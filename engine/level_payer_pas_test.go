//go:build !shn_coreonly

package engine

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// Per-level rows for the payer-side PAS legs ($submit, the amended re-POST
// and $inquire): the request's own content, the payer's answer, and the local
// write a payer gateway skips when it relays an answer it did not read.

// ---- the local record ----

// pendOf reads this gateway's ledger row for (pci, corr).
func (p *levelPayer) pendOf(t *testing.T, corr string) (PendRecord, bool) {
	t.Helper()
	rec, found, err := testLedger(p.store).PendRecordOf(p.pci, corr)
	if err != nil {
		t.Fatalf("read ledger: %v", err)
	}
	return rec, found
}

// wantSkipped asserts the local-write-skipped record for a row: one event on
// leg naming rule and carrying no payload below strict, none at strict.
func (p *levelPayer) wantSkipped(t *testing.T, leg, corr, rule string) {
	t.Helper()
	p.wantSkippedWhen(t, leg, corr, rule, refusesAt(p.level, rule))
}

// wantSkippedWhen is wantSkipped for a row whose refusal the caller states:
// an answer refused by its own FHIR check rather than by rule's content table.
func (p *levelPayer) wantSkippedWhen(t *testing.T, leg, corr, rule string, refused bool) {
	t.Helper()
	if refused {
		if len(p.skipped) != 0 {
			t.Fatalf("a refused answer skips nothing, got %+v", p.skipped)
		}
		return
	}
	if len(p.skipped) != 1 {
		t.Fatalf("want one %s event, got %+v", LocalWriteSkippedEvent, p.skipped)
	}
	e := p.skipped[0]
	if e.LegType != leg || e.CorrelationID != corr || e.Direction != "ingress" || !strings.Contains(e.Detail, rule) || len(e.Payload) != 0 {
		t.Fatalf("want a %s event on %s (%s) naming %s with no payload, got %+v", LocalWriteSkippedEvent, leg, corr, rule, e)
	}
}

// ---- the PAS line a row runs at ----

// pasLines are the PAS lines a row runs at: the library default and each
// later line.
var pasLines = []string{"2.0", "2.1", "2.2"}

// atPASLine makes p a payer gateway whose participant speaks PAS line, and
// keeps its exchange record of each leg. At 2.0 the gateway is as every row
// has always built it (no declared set: the library default line, a bare
// request). At a later line it declares that line, each leg's request frame
// claims it, as the requester's gateway frames a leg it routed at that line,
// and the participant's system answers with that line's messages: the pended
// $submit answer pendedAnswerAt builds and the decided inquiry answer
// decidedInquiryAnswerAt builds.
func (p *levelPayer) atPASLine(t *testing.T, line string) {
	t.Helper()
	p.records = &exchangeRecords{}
	p.g.cfg.ExchangeObserved = p.records.observe
	if line == "2.0" {
		return
	}
	tok := "pa.pas@" + line
	p.g.cfg.DeclaredContractVersions = []string{tok}
	p.claim = tok
	p.partner.respByPath[pasSubmitPath] = pendedAnswerAt(t, line)
	p.partner.respByPath[pasInquirePath] = decidedInquiryAnswerAt(t, line, shnsdk.PASItemTraceSystem, "trace-1")
}

// wantPASLine asserts the leg ran at PAS line, read from what the payer
// gateway produced, never from what the row asked for: its exchange record of
// the leg names the line it settled for the answer (a request claiming a line
// the gateway cannot answer at is answered, and recorded, at the line a bare
// request gets) and records nothing carried to another line, and an answer
// frame that states a contract token states that line's. The relayed answer
// of the participant's own system states none. A leg that fell back to, or
// was carried to, another line fails here.
func (p *levelPayer) wantPASLine(t *testing.T, got payerAnswer, line string) {
	t.Helper()
	if xr := p.records.only(t); xr.ContractLine != line || len(xr.LineCarried) != 0 {
		t.Fatalf("the payer gateway's record says the leg ran at PAS %q (carried %v), want %s", xr.ContractLine, xr.LineCarried, line)
	}
	if stamp := got.frame[shnsdk.FrameHeaderContractVersion]; stamp != "" && stamp != "pa.pas@"+line {
		t.Fatalf("the answer frame is stamped %q, want pa.pas@%s", stamp, line)
	}
}

// pendedAnswerAt is the payer's pended $submit answer at PAS line: the
// reference payer's own pended answer at 2.0 (assemblyRealPending), and at a
// later line the line's pended response (shnsdk.BuildPendedClaimResponseAtLineExact:
// the outcome, the Task profile and its inputs as that line defines them) to
// the submission built at that line, asking for an operative note and a
// questionnaire about its item, one Task for each. Like the reference payer's
// answer, it carries the submission's own entries after its own, so every
// reference in it resolves to an entry: the builder's Bundle alone names the
// payer Organization, the Patient and the Claim without carrying them, which a
// gateway reading a 2.2 answer's graph refuses at structural and strict.
func pendedAnswerAt(t *testing.T, line string) []byte {
	t.Helper()
	if line == "2.0" {
		return []byte(assemblyRealPending)
	}
	request := originatorBuiltConformantBundleAtLine(t, line, "MBR-COVERED")
	answers, err := shnsdk.PASAnswerRequestOf(request)
	if err != nil {
		t.Fatal(err)
	}
	var b struct {
		Entry []struct {
			FullURL  string `json:"fullUrl"`
			Resource struct {
				ResourceType string `json:"resourceType"`
				Patient      struct {
					Reference string `json:"reference"`
				} `json:"patient"`
			} `json:"resource"`
		} `json:"entry"`
	}
	if err := json.Unmarshal(request, &b); err != nil || len(b.Entry) == 0 || b.Entry[0].Resource.ResourceType != "Claim" {
		t.Fatalf("fixture: the submission at %s does not begin with its Claim (%v)", line, err)
	}
	claim := b.Entry[0]
	payer := shnsdk.PASIdentifier{System: shnsdk.CMSPayerIdentity.System, Value: shnsdk.CMSPayerIdentity.Value}
	pended, err := shnsdk.BuildPendedClaimResponseAtLineExact(line, shnsdk.PendedResponseInputs{
		Correlation: "convergence-pas-submit-0001",
		Created:     time.Date(2026, 6, 1, 12, 5, 0, 0, time.UTC),
		Task: shnsdk.PendedTaskInputs{
			Identifier: shnsdk.PASIdentifier{System: "urn:test:payer:pa-request", Value: "req-1"},
			Status:     "requested", Patient: claim.Resource.Patient.Reference, Claim: claim.FullURL,
			Requester: payer, Owner: payer, PayerURL: "https://payer.test/fhir",
			AuthoredOn: time.Date(2026, 6, 1, 12, 5, 0, 0, time.UTC),
			Items: []shnsdk.PendedItem{{Sequence: 1,
				AttachmentCodes:       []shnsdk.PASCoding{{System: "http://loinc.org", Code: "11504-8", Display: "Surgical operation note"}},
				QuestionnaireContexts: []string{"operative-diagnostic-report"}}},
		},
		Request: answers,
	})
	if err != nil {
		t.Fatal(err)
	}
	var out, req map[string]json.RawMessage
	if err := json.Unmarshal(pended, &out); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(request, &req); err != nil {
		t.Fatal(err)
	}
	var own, theirs []json.RawMessage
	if err := json.Unmarshal(out["entry"], &own); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(req["entry"], &theirs); err != nil {
		t.Fatal(err)
	}
	out["entry"] = mustJSON(t, append(own, theirs...))
	return mustJSON(t, out)
}

// wantAdditionalInformationRequest asserts answer is a pended answer asking
// for more information: a collection Bundle whose first entry is a
// ClaimResponse with an item under review action A4 (Pended), carrying a PAS
// Task whose code is an attachment request; at a later line one Task for each
// kind of request, an attachment and a questionnaire.
func wantAdditionalInformationRequest(t *testing.T, answer []byte, line string) {
	t.Helper()
	var b struct {
		Type  string `json:"type"`
		Entry []struct {
			Resource json.RawMessage `json:"resource"`
		} `json:"entry"`
	}
	if err := json.Unmarshal(answer, &b); err != nil || b.Type != "collection" || len(b.Entry) == 0 {
		t.Fatalf("fixture: the pended answer at %s is not a collection Bundle (%v)", line, err)
	}
	var first struct {
		ResourceType string `json:"resourceType"`
	}
	_ = json.Unmarshal(b.Entry[0].Resource, &first)
	if first.ResourceType != "ClaimResponse" || !bytes.Contains(b.Entry[0].Resource, []byte(`"code":"A4"`)) {
		t.Fatalf("fixture: the pended answer at %s does not begin with a ClaimResponse pending an item (A4)", line)
	}
	tasks := map[string]bool{}
	for _, e := range b.Entry {
		var r struct {
			ResourceType string `json:"resourceType"`
			Code         struct {
				Coding []struct {
					System, Code string
				} `json:"coding"`
			} `json:"code"`
		}
		if json.Unmarshal(e.Resource, &r) != nil || r.ResourceType != "Task" {
			continue
		}
		for _, c := range r.Code.Coding {
			if c.System == pasTempCodesSystem && strings.HasPrefix(c.Code, "attachment-request-") {
				if tasks[c.Code] && line != "2.0" {
					t.Fatalf("fixture: the pended answer at %s asks for %s in two Tasks", line, c.Code)
				}
				tasks[c.Code] = true
			}
		}
	}
	if len(tasks) == 0 {
		t.Fatalf("fixture: the pended answer at %s carries no attachment-request Task", line)
	}
	// At a later line the answer asks for an attachment and a questionnaire,
	// one Task for each kind of request.
	if line != "2.0" && (!tasks["attachment-request-code"] || !tasks["attachment-request-questionnaire"]) {
		t.Fatalf("fixture: the pended answer at %s asks by %v, want one Task for each kind of request", line, tasks)
	}
}

// wantEachInstanceOnceAndItemsTraced asserts answer, a PAS response Bundle,
// holds each resource instance (resourceType and id) once, and that each of
// its ClaimResponses' items repeats the sequence of an item of the Claim in
// request.
func wantEachInstanceOnceAndItemsTraced(t *testing.T, answer, request []byte) {
	t.Helper()
	type entries struct {
		Entry []struct {
			Resource struct {
				ResourceType string `json:"resourceType"`
				ID           string `json:"id"`
				Item         []struct {
					Sequence     int `json:"sequence"`
					ItemSequence int `json:"itemSequence"`
				} `json:"item"`
			} `json:"resource"`
		} `json:"entry"`
	}
	var a, r entries
	if err := json.Unmarshal(answer, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(request, &r); err != nil {
		t.Fatal(err)
	}
	claimed := map[int]bool{}
	for _, e := range r.Entry {
		if e.Resource.ResourceType == "Claim" {
			for _, it := range e.Resource.Item {
				claimed[it.Sequence] = true
			}
			break
		}
	}
	seen := map[string]bool{}
	traced := 0
	for _, e := range a.Entry {
		key := e.Resource.ResourceType + "/" + e.Resource.ID
		if e.Resource.ID != "" && seen[key] {
			t.Fatalf("fixture: the answer holds %s twice", key)
		}
		seen[key] = true
		if e.Resource.ResourceType != "ClaimResponse" {
			continue
		}
		for _, it := range e.Resource.Item {
			if !claimed[it.ItemSequence] {
				t.Fatalf("fixture: ClaimResponse item %d repeats no item sequence of the request's Claim", it.ItemSequence)
			}
			traced++
		}
	}
	if traced == 0 {
		t.Fatal("fixture: the answer's ClaimResponse has no item")
	}
}

// decidedInquiryAnswerAt is the payer's decided inquiry answer at PAS line,
// each ClaimResponse item echoing the trace number system|value: at 2.0 and
// 2.1 one response Bundle (the 2.0.1 and 2.1.0 $inquire return), at 2.2 a
// Parameters of response Bundles (2.2.1's).
func decidedInquiryAnswerAt(t *testing.T, line, system, value string) []byte {
	t.Helper()
	if line == "2.0" {
		return decidedAnswer(t)
	}
	fixture := "pas-inquiry-response-2.0.json"
	if line == "2.2" {
		fixture = "pas-inquiry-response-2.2.json"
	}
	return answerEchoingTrace(t, inquiryFixture(t, fixture), system, value)
}

// inquiryAtLineWith is the inquiry built at PAS line
// (originatorBuiltInquiryBundleAtLine) with edit applied to its decoded JSON.
func inquiryAtLineWith(t *testing.T, line string, edit func(t *testing.T, b map[string]any)) []byte {
	t.Helper()
	var b map[string]any
	if err := json.Unmarshal(originatorBuiltInquiryBundleAtLine(t, line, "MBR-COVERED"), &b); err != nil {
		t.Fatal(err)
	}
	edit(t, b)
	return mustJSON(t, b)
}

// inquiryEntry is the resource of b's first entry of resource type rt.
func inquiryEntry(t *testing.T, b map[string]any, rt string) (entry, resource map[string]any) {
	t.Helper()
	for _, e := range b["entry"].([]any) {
		m := e.(map[string]any)
		if r := m["resource"].(map[string]any); r["resourceType"] == rt {
			return m, r
		}
	}
	t.Fatalf("fixture: the inquiry carries no %s", rt)
	return nil, nil
}

// ---- $submit: the request ----

// The bundle's own shape and consistency. The subject is
// Claim.patient.
func TestLevelPayerPASSubmit_RequestContent(t *testing.T) {
	t.Parallel()
	base := pasIngressBundle("00001", "")
	rows := map[string]struct {
		body   string
		rule   string
		status int
		msg    string
	}{
		"no order": {levelPASBundleWithout(t, `{"resource":{"resourceType":"ServiceRequest","subject":{"reference":"Patient/MBR-COVERED"}}},`),
			RuleRequestShape, http.StatusBadRequest, "PAS bundle missing order (ServiceRequest or DeviceRequest)"},
		"Coverage without a beneficiary": {levelPASBundleWithout(t, `"beneficiary":{"reference":"Patient/MBR-COVERED"},`),
			RuleRequestShape, http.StatusBadRequest, "PAS bundle missing Coverage.beneficiary"},
		"order for another patient": {strings.Replace(base, `"ServiceRequest","subject":{"reference":"Patient/MBR-COVERED"}`, `"ServiceRequest","subject":{"reference":"Patient/MBR-UC04"}`, 1),
			RulePatientMixed, http.StatusForbidden, "inconsistent patient in PAS bundle"},
		"QuestionnaireResponse for another patient": {levelPASBundleWithEntry(`{"resource":{"resourceType":"QuestionnaireResponse","status":"completed","subject":{"reference":"Patient/MBR-UC04"}}}`),
			RulePatientMixed, http.StatusForbidden, "inconsistent patient in PAS bundle"},
		"DiagnosticReport for another patient": {levelPASBundleWithEntry(`{"resource":{"resourceType":"DiagnosticReport","status":"final","subject":{"reference":"Patient/MBR-UC04"}}}`),
			RulePatientMixed, http.StatusForbidden, "inconsistent patient in PAS bundle"},
		"QuestionnaireResponse naming no patient": {levelPASBundleWithEntry(`{"resource":{"resourceType":"QuestionnaireResponse","status":"completed"}}`),
			RulePatientMixed, http.StatusForbidden, "PAS bundle QuestionnaireResponse missing subject"},
	}
	for name, row := range rows {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				p := newLevelPayer(t, level)
				got := p.send(t, "pas-claim", "", []byte(row.body))
				p.wantRequestRow(t, "pas-claim", got, []byte(row.body), pasSubmitPath, row.rule, row.status, row.msg)
			})
		}
	}
}

// unattestedItems are the two QuestionnaireResponse items the attestation
// fence judges, each without the attestation it requires: a clinician-sourced
// item (FR-16/FR-17) and a patient-reported one (FR-27), with the refusal
// each draws at strict.
func unattestedItems(t *testing.T) map[string]struct{ qr, msg string } {
	t.Helper()
	clinician, err := shnsdk.BuildManualAttestedItem("functional-status-oswestry", "42", shnsdk.Attestation{NPI: "1999999999", Text: "I attest these are my clinical findings.", When: "2026-06-04"})
	if err != nil {
		t.Fatal(err)
	}
	patient, err := shnsdk.BuildPatientAttestedItem("functional-status-oswestry", "42", "Patient/MBR-COVERED", "2026-06-04")
	if err != nil {
		t.Fatal(err)
	}
	qr := func(item []byte) string {
		return `{"resource":{"resourceType":"QuestionnaireResponse","subject":{"reference":"Patient/MBR-COVERED"},"item":[` + string(stripItemExtension(t, item)) + `]}}`
	}
	return map[string]struct{ qr, msg string }{
		"clinician-sourced": {qr(clinician), "is clinician-sourced (FR-17)"},
		"patient-reported":  {qr(patient), "is patient-reported (FR-17)"},
	}
}

// A QuestionnaireResponse item without the attestation its source requires,
// on each PAS leg handleInbound fences. The attestation is the item's own
// content (qr.attestation): not checked at none, recorded and carried at
// observe and structural, refused at strict.
func TestLevelPayerPAS_UnattestedItem(t *testing.T) {
	t.Parallel()
	for kind, item := range unattestedItems(t) {
		rows := map[string]struct {
			leg, path string
			body      []byte
		}{
			"pas-claim":         {"pas-claim", pasSubmitPath, []byte(levelPASBundleWithEntry(item.qr))},
			"pas-claim-inquire": {"pas-claim-inquire", pasInquirePath, bytes.Replace(inquiryBundle("MBR-COVERED", "", "TRN-1", "72148"), []byte(`"entry":[`), []byte(`"entry":[`+item.qr+`,`), 1)},
		}
		for name, row := range rows {
			for _, level := range allLevels {
				t.Run(kind+"/"+name+"/"+level.String(), func(t *testing.T) {
					p := newLevelPayer(t, level)
					got := p.send(t, row.leg, "", row.body)
					p.wantRequestRow(t, row.leg, got, row.body, row.path, RuleAttestation, http.StatusForbidden, item.msg)
				})
			}
		}
	}
}

// The same fence on the amended re-POST: an amendment carrying an item
// without its attestation is carried below strict and refused at strict.
func TestLevelPayerPASUpdate_UnattestedItem(t *testing.T) {
	t.Parallel()
	for kind, item := range unattestedItems(t) {
		base, related := updateBundle(t)
		body := bytes.Replace(base, []byte(`"entry":[`), []byte(`"entry":[`+item.qr+`,`), 1)
		if bytes.Equal(body, base) {
			t.Fatal("the amended re-POST has no entry list to add the item to")
		}
		for _, level := range allLevels {
			t.Run(kind+"/"+level.String(), func(t *testing.T) {
				p := newLevelPayer(t, level)
				p.seedPend(t, related)
				got := p.send(t, "pas-claim-update", "", body)
				p.wantRequestRow(t, "pas-claim-update", got, body, pasSubmitPath, RuleAttestation, http.StatusForbidden, item.msg)
			})
		}
	}
}

// ---- the amended re-POST ----

// updateBundle is the conformant amended re-POST with the entries of the
// named resource types removed, and the prior authorization it amends.
func updateBundle(t *testing.T, removeTypes ...string) ([]byte, string) {
	t.Helper()
	return updateBundleAt(t, "2.0", removeTypes...)
}

// updateBundleAt is updateBundle built at PAS line.
func updateBundleAt(t *testing.T, line string, removeTypes ...string) ([]byte, string) {
	t.Helper()
	raw := originatorBuiltConformantUpdateBundleAtLine(t, line, "convergence-pas-update-0001", "convergence-pas-submit-0001")
	f, status, msg := parseConformantPASUpdateFacts(raw)
	if status != 0 || f.relatedClaim == "" {
		t.Fatalf("fixture: %d %s, related %q", status, msg, f.relatedClaim)
	}
	if len(removeTypes) == 0 {
		return raw, f.relatedClaim
	}
	var b map[string]any
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	var kept []any
	for _, e := range b["entry"].([]any) {
		rt := e.(map[string]any)["resource"].(map[string]any)["resourceType"]
		drop := false
		for _, want := range removeTypes {
			drop = drop || rt == want
		}
		if !drop {
			kept = append(kept, e)
		}
	}
	if len(kept) == len(b["entry"].([]any)) {
		t.Fatalf("fixture: nothing of %v removed", removeTypes)
	}
	b["entry"] = kept
	out, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return out, f.relatedClaim
}

// seedPend records the prior authorization an amendment binds to.
func (p *levelPayer) seedPend(t *testing.T, corr string) {
	t.Helper()
	if err := p.store.RecordPendedClaim(p.pci, corr); err != nil {
		t.Fatal(err)
	}
}

// The FR-32 attribution of the amendment's supplemental evidence.
func TestLevelPayerPASUpdate_Provenance(t *testing.T) {
	t.Parallel()
	missing, related := updateBundle(t, "Provenance")
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			p := newLevelPayer(t, level)
			p.seedPend(t, related)
			got := p.send(t, "pas-claim-update", "", missing)
			p.wantRequestRow(t, "pas-claim-update", got, missing, pasSubmitPath, RuleUpdateProvenance, http.StatusForbidden, "ClaimUpdate missing Provenance")
		})
	}
}

// updateBundleSetting is the conformant amended re-POST with key set to value
// on its first entry of resource type rt.
func updateBundleSetting(t *testing.T, rt, key string, value any) []byte {
	t.Helper()
	return updateBundleSettingAt(t, "2.0", rt, key, value)
}

// updateBundleSettingAt is updateBundleSetting on the amendment built at PAS
// line.
func updateBundleSettingAt(t *testing.T, line, rt, key string, value any) []byte {
	t.Helper()
	raw, _ := updateBundleAt(t, line)
	var b map[string]any
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	for _, e := range b["entry"].([]any) {
		if r := e.(map[string]any)["resource"].(map[string]any); r["resourceType"] == rt {
			r[key] = value
			return mustJSON(t, b)
		}
	}
	t.Fatalf("fixture: the amendment carries no %s", rt)
	return nil
}

// A value of the wrong type in the amendment's entries, off what the subject
// bind and the leg read (resourceType, Claim.related), is the update's own
// shape: below strict it is forwarded as sent and the FR-32 check reads what
// fit; strict refuses with the status and body it has always given.
func TestLevelPayerPASUpdate_WrongTypedContent(t *testing.T) {
	t.Parallel()
	levelPayerPASUpdateWrongTypedContent(t, "2.0")
}

// TestLevelPayerPASUpdate_WrongTypedContent at PAS 2.1.
func TestLevelPayerPASUpdate_WrongTypedContent_AtLine21(t *testing.T) {
	t.Parallel()
	levelPayerPASUpdateWrongTypedContent(t, "2.1")
}

// TestLevelPayerPASUpdate_WrongTypedContent at PAS 2.2.
func TestLevelPayerPASUpdate_WrongTypedContent_AtLine22(t *testing.T) {
	t.Parallel()
	levelPayerPASUpdateWrongTypedContent(t, "2.2")
}

// levelPayerPASUpdateWrongTypedContent is TestLevelPayerPASUpdate_WrongTypedContent
// at PAS line, on the amendment built at that line.
func levelPayerPASUpdateWrongTypedContent(t *testing.T, line string) {
	_, related := updateBundleAt(t, line)
	rows := map[string]struct {
		body []byte
		msg  string
	}{
		"Provenance.policy":        {updateBundleSettingAt(t, line, "Provenance", "policy", "x"), "parse update Provenance entry failed"},
		"QuestionnaireResponse.id": {updateBundleSettingAt(t, line, "QuestionnaireResponse", "id", 7), "parse update QR entry failed"},
		"Claim.identifier":         {updateBundleSettingAt(t, line, "Claim", "identifier", 5), "parse update Claim entry failed"},
	}
	for name, row := range rows {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				p := newLevelPayer(t, level)
				p.atPASLine(t, line)
				p.seedPend(t, related)
				got := p.send(t, "pas-claim-update", "", row.body)
				p.wantPASLine(t, got, line)
				p.wantRequestRow(t, "pas-claim-update", got, row.body, pasSubmitPath, RuleRequestShape, http.StatusBadRequest, row.msg)
			})
		}
	}
}

// An inquiry entry's id of the wrong type is the inquiry's own shape on the
// payer side too; a Patient entry's own id is a patient identity and must
// read at every level.
func TestLevelPayerPASInquire_WrongTypedEntryID(t *testing.T) {
	t.Parallel()
	base := inquiryBundle("MBR-COVERED", "", "TRN-1", "72148")
	coverageID := bytes.Replace(base, []byte(`"resourceType":"Coverage",`), []byte(`"resourceType":"Coverage","id":7,`), 1)
	if bytes.Equal(coverageID, base) {
		t.Fatal("fixture: the Coverage gained no id")
	}
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			p := newLevelPayer(t, level)
			got := p.send(t, "pas-claim-inquire", "", coverageID)
			p.wantRequestRow(t, "pas-claim-inquire", got, coverageID, pasInquirePath, RuleRequestShape, http.StatusBadRequest, "parse inquiry bundle entry failed")
		})
	}
	patientID := bytes.Replace(base, []byte(`"resourceType":"Patient","id":"MBR-COVERED"`), []byte(`"resourceType":"Patient","id":7`), 1)
	if bytes.Equal(patientID, base) {
		t.Fatal("fixture: the Patient id was not replaced")
	}
	runPayerNetworkRows(t, map[string]payerNetworkRow{
		"Patient id of the wrong type": {leg: "pas-claim-inquire", body: patientID,
			status: http.StatusBadRequest, msg: "parse inquiry bundle entry failed"},
	})
}

// ---- $submit and the amended re-POST: the payer's answer ----

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// pasAnswerRows are the answers a payer gateway cannot read or state, with
// the refusal strict gives them.
func pasAnswerRows(t *testing.T) map[string]struct {
	answer []byte
	rule   string
	status int
	msg    string
} {
	t.Helper()
	otherPatient := strings.Replace(assemblyRealPending, `"entry":[`, `"entry":[{"fullUrl":"http://localhost:8081/fhir/Patient/Other","resource":{"resourceType":"Patient","id":"Other"}},`, 1)
	return map[string]struct {
		answer []byte
		rule   string
		status int
		msg    string
	}{
		"graph":           {[]byte(`{"resourceType":"Bundle","type":"collection","entry":[]}`), RuleAnswerShape, http.StatusBadGateway, "invalid native PAS response Bundle"},
		"decision":        {[]byte(strings.Replace(assemblyRealPending, `"outcome":"queued"`, `"outcome":7`, 1)), RuleAnswerShape, http.StatusBadGateway, "invalid native PAS response decision"},
		"patient linkage": {[]byte(otherPatient), RulePatientAnswer, http.StatusForbidden, "PAS response has inconsistent patient linkage"},
	}
}

// On $submit: below strict the payer's answer is
// relayed exactly and nothing is written from it; strict refuses as before.
func TestLevelPayerPASSubmit_AnswerContent(t *testing.T) {
	t.Parallel()
	request := originatorBuiltConformantBundle(t, "MBR-COVERED")
	for name, row := range pasAnswerRows(t) {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				p := newLevelPayer(t, level)
				p.partner.respByPath[pasSubmitPath] = row.answer
				got := p.send(t, "pas-claim", "", request)
				p.wantAnswerRow(t, "pas-claim", got, pasSubmitPath, row.answer, row.rule, row.status, row.msg)
				p.wantSkipped(t, "pas-claim", got.corr, row.rule)
				if _, found := p.pendOf(t, got.corr); found {
					t.Fatalf("nothing may be written from this answer: pend found=%v", found)
				}
			})
		}
	}
}

// TestLevelPayerPAS_DecisionTheLedgerCannotHold: a payer decision this
// gateway's own record cannot hold is relayed exactly at every level, never
// refused, and the operator is told why. A decision read as a denial yet
// stating preAuthRef writes no decision on $submit or on the amended re-POST.
// (A note typed outside NoteType is recorded like any decision:
// TestPASDecision_NoteOutsideNoteTypeIsRecorded.)
func TestLevelPayerPAS_DecisionTheLedgerCannotHold(t *testing.T) {
	t.Parallel()
	// Still open (the decision reader): the reference payer's own denial shape (A2
	// "Not Certified" on its submitted entry, testdata/brpayer-current/
	// known-member-graph2/repeat-submission.response.json) with a top-level
	// preAuthRef. The reader still takes A2 without a number as a denial, so
	// the gateway relays it and writes nothing, which is honest.
	denialWithNumber := fixturePASResponse(t, withPreAuthRef(deniedClaimResponse(reviewActionExt("A2", "Not Certified", "", ""), nil), "PA-PARTIAL"), true)
	request := originatorBuiltConformantBundle(t, "MBR-COVERED")
	updateReq, related := updateBundle(t)
	for _, level := range allLevels {
		t.Run("submit, denial with number/"+level.String(), func(t *testing.T) {
			p := newLevelPayer(t, level)
			p.partner.respByPath[pasSubmitPath] = denialWithNumber
			got := p.send(t, "pas-claim", "", request)
			if got.status != http.StatusOK || !bytes.Equal(got.body, denialWithNumber) {
				t.Fatalf("the payer's decision must be relayed exactly, got %d %s", got.status, got.body)
			}
			p.wantSkippedWhen(t, "pas-claim", got.corr, RuleEOBDecision, false)
			p.wantSideRecord(t, "pas-claim", pendDecisionNotRecordedEvent, decisionReadAsDenialWithAuthNumber)
			if _, found := p.pendOf(t, got.corr); found {
				t.Fatalf("nothing may be written from this answer: pend found=%v", found)
			}
		})
		t.Run("update, denial with number/"+level.String(), func(t *testing.T) {
			p := newLevelPayer(t, level)
			p.seedPend(t, related)
			p.partner.respByPath[pasSubmitPath] = denialWithNumber
			got := p.send(t, "pas-claim-update", "", updateReq)
			if got.status != http.StatusOK || !bytes.Equal(got.body, denialWithNumber) {
				t.Fatalf("the payer's decision must be relayed exactly, got %d %s", got.status, got.body)
			}
			p.wantSkippedWhen(t, "pas-claim-update", got.corr, RuleEOBDecision, false)
			p.wantSideRecord(t, "pas-claim-update", pendDecisionNotRecordedEvent, decisionReadAsDenialWithAuthNumber)
			if rec, found := p.pendOf(t, related); !found || rec.State != PendStatePended {
				t.Fatalf("the prior authorization must stay pended, got found=%v %+v", found, rec)
			}
		})
	}
}

// TestLevelPayerPASUpdate_UnboundAmendmentOnTheFeed: an amendment that binds
// no pend this gateway recorded reaches the payer, its answer is relayed, and
// the observer feed carries one pend.amendment-unbound on the update leg with
// the reason as its detail, at every level.
func TestLevelPayerPASUpdate_UnboundAmendmentOnTheFeed(t *testing.T) {
	t.Parallel()
	approved := fixturePASResponse(t, approvedClaimResponse(nil), true)
	updateReq, _ := updateBundle(t)
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			p := newLevelPayer(t, level)
			p.partner.respByPath[pasSubmitPath] = approved
			got := p.send(t, "pas-claim-update", "", updateReq)
			if got.status != http.StatusOK || !bytes.Equal(got.body, approved) {
				t.Fatalf("the payer's answer must be relayed exactly, got %d %s", got.status, got.body)
			}
			p.mu.Lock()
			defer p.mu.Unlock()
			if len(p.unbound) != 1 || p.unbound[0].LegType != "pas-claim-update" || p.unbound[0].Detail != string(PendRefusalNotPended) {
				t.Fatalf("want one %s on pas-claim-update with detail %q, got %+v", PendAmendmentUnboundEvent, PendRefusalNotPended, p.unbound)
			}
		})
	}
}

// wantSideRecord asserts exactly one event of kind on leg with detail.
func (p *levelPayer) wantSideRecord(t *testing.T, leg, kind, detail string) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.sideRecord) != 1 || p.sideRecord[0].Kind != kind || p.sideRecord[0].LegType != leg || p.sideRecord[0].Detail != detail {
		t.Fatalf("want one %s on %s naming %q, got %+v", kind, leg, detail, p.sideRecord)
	}
}

// On the amended re-POST: the amendment's claim is released,
// so the prior authorization stays pended exactly as before the amendment.
func TestLevelPayerPASUpdate_AnswerContent(t *testing.T) {
	t.Parallel()
	request, related := updateBundle(t)
	rows := pasAnswerRows(t)
	for _, name := range []string{"graph", "patient linkage"} {
		row := rows[name]
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				p := newLevelPayer(t, level)
				p.seedPend(t, related)
				p.partner.respByPath[pasSubmitPath] = row.answer
				got := p.send(t, "pas-claim-update", "", request)
				p.wantAnswerRow(t, "pas-claim-update", got, pasSubmitPath, row.answer, row.rule, row.status, row.msg)
				p.wantSkipped(t, "pas-claim-update", got.corr, row.rule)
				rec, found := p.pendOf(t, related)
				if !found || rec.State != PendStatePended || rec.Outcome != "" {
					t.Fatalf("the prior authorization must stay pended and released, got found=%v %+v", found, rec)
				}
				if claimed, why, err := testLedger(p.store).BeginClaimUpdateReason(p.pci, related); err != nil || !claimed {
					t.Fatalf("the amendment's claim was not released: claimed=%v why=%v err=%v", claimed, why, err)
				}
			})
		}
	}
}

// A DECIDED answer relayed unread below strict writes nothing: the answer
// approves, and read it would decide the authorization
// (TestLevelPayerPAS_ReadableAnswerIsWritten), but it also carries another
// patient's record, so below strict the payer's bytes are relayed exactly and
// no decision is written. On the amended re-POST the seeded prior
// authorization stays pended. A later amended re-POST of a $submit whose
// answer was relayed unread finds no pend, since none was written, and reaches
// the payer all the same: the ledger records and never gates.
func TestLevelPayerPAS_DecidedAnswerRelayedUnreadWritesNothing(t *testing.T) {
	t.Parallel()
	approved := fixturePASResponse(t, approvedClaimResponse(nil), true)
	foreign := bytes.Replace(approved, []byte(`"entry":[`), []byte(`"entry":[{"fullUrl":"http://localhost:8081/fhir/Patient/Other","resource":{"resourceType":"Patient","id":"Other"}},`), 1)
	if bytes.Equal(foreign, approved) {
		t.Fatal("fixture: no foreign Patient entry added")
	}
	if pasResponseSubjectMismatch(foreign) == nil {
		t.Fatal("fixture: the answer's subjects must not bind")
	}
	for _, level := range []ConformanceEnforcement{EnforcementNone, EnforcementObserve, EnforcementStructural} {
		t.Run("submit/"+level.String(), func(t *testing.T) {
			p := newLevelPayer(t, level)
			p.partner.respByPath[pasSubmitPath] = foreign
			got := p.send(t, "pas-claim", "", originatorBuiltConformantBundle(t, "MBR-COVERED"))
			if got.status != http.StatusOK || !bytes.Equal(got.body, foreign) {
				t.Fatalf("the payer's answer must be relayed exactly: %d %s", got.status, got.body)
			}
			p.wantSkipped(t, "pas-claim", got.corr, RulePatientAnswer)
			if rec, found := p.pendOf(t, got.corr); found {
				t.Fatalf("no decision may be written: found=%v %+v", found, rec)
			}
			request, related := updateBundle(t)
			update := p.send(t, "pas-claim-update", "", request)
			if update.status != http.StatusOK || !bytes.Equal(update.body, foreign) {
				t.Fatalf("an amendment that finds no pend still reaches the payer and gets its answer: %d %s (related %s)", update.status, update.body, related)
			}
			if rec, found := p.pendOf(t, related); found {
				t.Fatalf("the amendment's unread answer wrote a pend: %+v", rec)
			}
		})
		t.Run("update/"+level.String(), func(t *testing.T) {
			p := newLevelPayer(t, level)
			request, related := updateBundle(t)
			p.seedPend(t, related)
			p.partner.respByPath[pasSubmitPath] = foreign
			got := p.send(t, "pas-claim-update", "", request)
			if got.status != http.StatusOK || !bytes.Equal(got.body, foreign) {
				t.Fatalf("the payer's answer must be relayed exactly: %d %s", got.status, got.body)
			}
			p.wantSkipped(t, "pas-claim-update", got.corr, RulePatientAnswer)
			if rec, found := p.pendOf(t, related); !found || rec.State != PendStatePended || rec.Outcome != "" {
				t.Fatalf("the prior authorization must stay pended: found=%v %+v", found, rec)
			}
		})
	}
}

// A readable, bound answer is written as before at every level, and nothing
// is skipped: the rows above are not vacuous.
func TestLevelPayerPAS_ReadableAnswerIsWritten(t *testing.T) {
	t.Parallel()
	levelPayerPASReadableAnswerIsWritten(t, "2.0")
}

// TestLevelPayerPAS_ReadableAnswerIsWritten at PAS 2.1.
func TestLevelPayerPAS_ReadableAnswerIsWritten_AtLine21(t *testing.T) {
	t.Parallel()
	levelPayerPASReadableAnswerIsWritten(t, "2.1")
}

// TestLevelPayerPAS_ReadableAnswerIsWritten at PAS 2.2.
func TestLevelPayerPAS_ReadableAnswerIsWritten_AtLine22(t *testing.T) {
	t.Parallel()
	levelPayerPASReadableAnswerIsWritten(t, "2.2")
}

// levelPayerPASReadableAnswerIsWritten is TestLevelPayerPAS_ReadableAnswerIsWritten
// at PAS line: the requests are built at that line and the pended answer is
// the line's own (pendedAnswerAt). The approval is the same at every line:
// the PAS ClaimResponse profile differs across 2.0.1, 2.1.0 and 2.2.1 only in
// ClaimResponse.request, which fixturePASResponse states, and "complete" is in
// each line's outcome value set.
func levelPayerPASReadableAnswerIsWritten(t *testing.T, line string) {
	approved := fixturePASResponse(t, approvedClaimResponse(nil), true)
	pended := pendedAnswerAt(t, line)
	wantAdditionalInformationRequest(t, pended, line)
	submitted := originatorBuiltConformantBundleAtLine(t, line, "MBR-COVERED")
	amended, _ := updateBundleAt(t, line)
	wantEachInstanceOnceAndItemsTraced(t, pended, submitted)
	wantEachInstanceOnceAndItemsTraced(t, approved, submitted)
	wantEachInstanceOnceAndItemsTraced(t, approved, amended)
	for _, level := range allLevels {
		t.Run("submit pended/"+level.String(), func(t *testing.T) {
			p := newLevelPayer(t, level)
			p.atPASLine(t, line)
			got := p.send(t, "pas-claim", "", originatorBuiltConformantBundleAtLine(t, line, "MBR-COVERED"))
			p.wantPASLine(t, got, line)
			if got.status != http.StatusOK || !bytes.Equal(got.body, pended) {
				t.Fatalf("answer %d %s", got.status, got.body)
			}
			if rec, found := p.pendOf(t, got.corr); !found || rec.State != PendStatePended {
				t.Fatalf("the pend must be recorded, got found=%v %+v", found, rec)
			}
			if len(p.skipped) != 0 || len(p.content()) != 0 {
				t.Fatalf("a readable answer records and skips nothing: %+v %+v", p.content(), p.skipped)
			}
		})
		t.Run("submit decided/"+level.String(), func(t *testing.T) {
			p := newLevelPayer(t, level)
			p.atPASLine(t, line)
			p.partner.respByPath[pasSubmitPath] = approved
			got := p.send(t, "pas-claim", "", originatorBuiltConformantBundleAtLine(t, line, "MBR-COVERED"))
			p.wantPASLine(t, got, line)
			if got.status != http.StatusOK || !bytes.Equal(got.body, approved) {
				t.Fatalf("answer %d %s", got.status, got.body)
			}
			if rec, found := p.pendOf(t, got.corr); !found || rec.State != PendStateDecided || rec.Outcome != PendOutcomeApproved {
				t.Fatalf("the decision must be written, got found=%v %+v", found, rec)
			}
			if len(p.skipped) != 0 {
				t.Fatalf("a readable answer skips nothing: %+v", p.skipped)
			}
		})
		t.Run("update decided/"+level.String(), func(t *testing.T) {
			p := newLevelPayer(t, level)
			p.atPASLine(t, line)
			request, related := updateBundleAt(t, line)
			p.seedPend(t, related)
			p.partner.respByPath[pasSubmitPath] = approved
			got := p.send(t, "pas-claim-update", "", request)
			p.wantPASLine(t, got, line)
			if got.status != http.StatusOK || !bytes.Equal(got.body, approved) {
				t.Fatalf("answer %d %s", got.status, got.body)
			}
			if rec, found := p.pendOf(t, related); !found || rec.State != PendStateDecided {
				t.Fatalf("the amendment's decision must be written, got found=%v %+v", found, rec)
			}
		})
	}
}

// Strict is not weakened by the rows above: on the same leg, a participant's
// own non-conformant payload (the payer's PAS answer, checked under the
// participant's opt-in) is still refused at strict, as it is today.
func TestLevelPayerPASSubmit_StrictStillRefusesThePayload(t *testing.T) {
	request := originatorBuiltConformantBundle(t, "MBR-COVERED")
	row := pasAnswerRows(t)["graph"]
	p := newLevelPayer(t, EnforcementStrict)
	p.partner.respByPath[pasSubmitPath] = row.answer
	got := p.send(t, "pas-claim", "", request)
	p.wantAnswerRow(t, "pas-claim", got, pasSubmitPath, row.answer, row.rule, row.status, row.msg)
	if got.status != row.status {
		t.Fatalf("strict must still refuse the participant's non-conformant answer with %d, got %d", row.status, got.status)
	}
}

// ---- $inquire ----

func inquiryWith(t *testing.T, old, new string) []byte {
	t.Helper()
	body := inquiryBundle("MBR-COVERED", "", "TRN-1", "72148")
	out := bytes.Replace(body, []byte(old), []byte(new), 1)
	if bytes.Equal(out, body) {
		t.Fatalf("fixture: %q not replaced", old)
	}
	return out
}

// The inquiry's own shape and consistency. The subject is
// Claim.patient.
//
// Each row runs at every PAS line: at 2.0 on the minimal inquiry it always ran
// on, and at 2.1 and 2.2 on the inquiry built at that line
// (originatorBuiltInquiryBundleAtLine) with the row's one change, answered by
// that line's inquiry answer.
func TestLevelPayerInquire_RequestContent(t *testing.T) {
	t.Parallel()
	rows := map[string]struct {
		at20   []byte
		edit   func(t *testing.T, b map[string]any)
		rule   string
		status int
		msg    string
	}{
		"not a collection": {inquiryWith(t, `"type":"collection"`, `"type":"searchset"`),
			func(t *testing.T, b map[string]any) { b["type"] = "searchset" },
			RuleRequestShape, http.StatusBadRequest, "PAS inquiry Bundle is not a collection"},
		"entry request": {inquiryWith(t, `{"fullUrl":"urn:uuid:patient",`, `{"fullUrl":"urn:uuid:patient","request":{"method":"GET","url":"Patient/MBR-COVERED"},`),
			func(t *testing.T, b map[string]any) {
				e, _ := inquiryEntry(t, b, "Patient")
				e["request"] = map[string]any{"method": "GET", "url": "Patient/MBR-COVERED"}
			},
			RuleRequestShape, http.StatusBadRequest, "PAS inquiry Bundle entries carry no request or response"},
		"not preauthorization": {inquiryWith(t, `"use":"preauthorization"`, `"use":"claim"`),
			func(t *testing.T, b map[string]any) { _, c := inquiryEntry(t, b, "Claim"); c["use"] = "claim" },
			RuleRequestShape, http.StatusBadRequest, "PAS inquiry Claim is not a preauthorization"},
		"another patient": {inquiryBundle("MBR-COVERED", "MBR-UC04", "TRN-1", "72148"),
			func(t *testing.T, b map[string]any) {
				_, c := inquiryEntry(t, b, "Coverage")
				c["beneficiary"] = map[string]any{"reference": "Patient/MBR-UC04"}
			},
			RulePatientMixed, http.StatusForbidden, "inconsistent patient in PAS inquiry"},
	}
	for name, row := range rows {
		for _, line := range pasLines {
			body := row.at20
			if line != "2.0" {
				body = inquiryAtLineWith(t, line, row.edit)
			}
			for _, level := range allLevels {
				t.Run(name+"/"+line+"/"+level.String(), func(t *testing.T) {
					p := newLevelPayer(t, level)
					p.atPASLine(t, line)
					got := p.send(t, "pas-claim-inquire", "", body)
					p.wantPASLine(t, got, line)
					p.wantRequestRow(t, "pas-claim-inquire", got, body, pasInquirePath, row.rule, row.status, row.msg)
				})
			}
		}
	}
}

// seedInquiryPend records the authorization decidedAnswer names, under this
// payer's requester, so an inquiry answer read for the ledger decides it.
func (p *levelPayer) seedInquiryPend(t *testing.T, corr string) {
	t.Helper()
	if _, err := testLedger(p.store).RecordPendedKeyed(p.pci, corr, fixedClock(), PendKeys{RequesterHolder: p.requester.ID, ClaimResponseIDs: []string{inquiryCRKey}, ItemTraceNumbers: []string{inquiryTraceKey}}); err != nil {
		t.Fatal(err)
	}
}

// An inquiry answer this gateway cannot read, or whose subjects do not bind.
// Each answer decides the seeded authorization if read, so an unchanged ledger
// below strict is the skip, not an answer that decided nothing.
func TestLevelPayerInquire_AnswerContent(t *testing.T) {
	t.Parallel()
	decided := decidedAnswer(t)
	var b map[string]any
	if err := json.Unmarshal(decided, &b); err != nil {
		t.Fatal(err)
	}
	b["entry"] = append(b["entry"].([]any), map[string]any{"resource": map[string]any{"resourceType": "Patient", "id": "OTHER-PATIENT"}})
	twoPatients := mustJSON(t, b)
	if validatePASInquiryAnswer(twoPatients).Status != 0 || consistentPASInquiryAnswerSubjects(twoPatients) {
		t.Fatal("fixture: want a readable answer naming two patients")
	}
	rows := map[string]struct {
		answer []byte
		rule   string
		status int
		msg    string
	}{
		"unreadable answer": {[]byte(`{"resourceType":"Patient","id":"x"}`), RuleAnswerShape, http.StatusBadGateway, "invalid prior-authorization inquiry answer"},
		"patient linkage":   {twoPatients, RulePatientAnswer, http.StatusForbidden, "PAS inquiry answer has inconsistent patient linkage"},
	}
	for name, row := range rows {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				p := newLevelPayer(t, level)
				p.seedInquiryPend(t, "corr-submit-1")
				p.partner.respByPath[pasInquirePath] = row.answer
				got := p.send(t, "pas-claim-inquire", "", inquiryBundle("MBR-COVERED", "", "TRN-1", "72148"))
				refused := refusesAt(level, row.rule)
				p.wantAnswerRow(t, "pas-claim-inquire", got, pasInquirePath, row.answer, row.rule, row.status, row.msg)
				p.wantSkippedWhen(t, "pas-claim-inquire", got.corr, row.rule, refused)
				if rec, found := p.pendOf(t, "corr-submit-1"); !found || rec.State != PendStatePended || rec.Outcome != "" {
					t.Fatalf("nothing may be written from this answer: %+v", rec)
				}
			})
		}
	}
}

// A readable inquiry answer decides the seeded authorization at every level:
// the rows above are not vacuous.
func TestLevelPayerInquire_ReadableAnswerIsWritten(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			p := newLevelPayer(t, level)
			p.seedInquiryPend(t, "corr-submit-1")
			got := p.send(t, "pas-claim-inquire", "", inquiryBundle("MBR-COVERED", "", "TRN-1", "72148"))
			if got.status != http.StatusOK || !bytes.Equal(got.body, decidedAnswer(t)) {
				t.Fatalf("answer %d %s", got.status, got.body)
			}
			if rec, _ := p.pendOf(t, "corr-submit-1"); rec.State != PendStateDecided || len(p.skipped) != 0 {
				t.Fatalf("a readable answer decides: %+v, skipped %+v", rec, p.skipped)
			}
		})
	}
}

// A later $inquire about an exchange whose $submit answer was relayed unread
// behaves sanely: it finds nothing in the ledger, relays the payer's answer,
// and records no decision — not from the skipped answer, and not from the
// inquiry's. The control shows the same inquiry deciding the authorization
// when the $submit answer was read.
func TestLevelPayerInquire_AfterSkippedSubmit(t *testing.T) {
	t.Parallel()
	// The payer's inquiry answer decides the authorization its pended $submit
	// answer named: the same ClaimResponse identifier.
	// The pended answer's ClaimResponse identifier, read from the fixture.
	const traceSystem = `"system":"http://example.org/PATIENT_EVENT_TRACE_NUMBER","value":"`
	start := strings.Index(assemblyRealPending, traceSystem)
	if start < 0 {
		t.Fatal("fixture: the pended answer carries no trace identifier")
	}
	pendedTrace := assemblyRealPending[start+len(traceSystem):]
	pendedTrace = pendedTrace[:strings.IndexByte(pendedTrace, '"')]
	// Its item echoes the trace number the inquiry asks by (the submitted
	// claim's own), as the payer answering that line does.
	traceSystem2, traceValue := submittedItemTrace(t, originatorBuiltConformantBundle(t, "MBR-COVERED"))
	echoing := answerEchoingTrace(t, inquiryFixture(t, "pas-inquiry-response-2.0.json"), traceSystem2, traceValue)
	decided := bytes.Replace(echoing, []byte(`"value": "111099"`), []byte(`"value": "`+pendedTrace+`"`), 1)
	if bytes.Equal(decided, echoing) {
		t.Fatal("fixture: the inquiry answer's identifier was not replaced")
	}
	otherPatient := []byte(strings.Replace(assemblyRealPending, `"entry":[`, `"entry":[{"fullUrl":"http://localhost:8081/fhir/Patient/Other","resource":{"resourceType":"Patient","id":"Other"}},`, 1))
	for _, tc := range []struct {
		name     string
		level    ConformanceEnforcement
		answer   []byte
		skipped  bool
		decision bool
	}{
		{"control: submit read", EnforcementObserve, []byte(assemblyRealPending), false, true},
		{"observe: submit relayed unread", EnforcementObserve, otherPatient, true, false},
		{"none: submit relayed unread", EnforcementNone, otherPatient, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newLevelPayer(t, tc.level)
			p.partner.respByPath[pasSubmitPath] = tc.answer
			submitted := originatorBuiltConformantBundle(t, "MBR-COVERED")
			submit := p.send(t, "pas-claim", "", submitted)
			if submit.status != http.StatusOK || !bytes.Equal(submit.body, tc.answer) {
				t.Fatalf("submit answer %d %s", submit.status, submit.body)
			}
			if (len(p.skipped) == 1) != tc.skipped {
				t.Fatalf("submit skipped = %+v, want %v", p.skipped, tc.skipped)
			}
			p.partner.respByPath[pasInquirePath] = decided
			// The inquiry asks about the claim just submitted, by that claim's own
			// item trace number, as a requester's follow-up does.
			inquiry := p.send(t, "pas-claim-inquire", "", inquiryAbout(t, submitted))
			if inquiry.status != http.StatusOK || !bytes.Equal(inquiry.body, decided) {
				t.Fatalf("the later inquiry must relay the payer's answer: %d %s", inquiry.status, inquiry.body)
			}
			for _, e := range p.skipped {
				if e.LegType == "pas-claim-inquire" {
					t.Fatalf("the inquiry's own answer was read; nothing is skipped for it: %+v", e)
				}
			}
			rec, found := p.pendOf(t, submit.corr)
			if tc.decision {
				if !found || rec.State != PendStateDecided {
					t.Fatalf("control: the inquiry must decide the pend, got found=%v %+v", found, rec)
				}
				return
			}
			if found {
				t.Fatalf("nothing may be recorded for a skipped exchange: found=%v %+v", found, rec)
			}
		})
	}
}

// inquiryAbout is the fixture inquiry for MBR-COVERED, asking about the
// submitted claim by its own item trace number.
func inquiryAbout(t *testing.T, submitted []byte) []byte {
	t.Helper()
	return withSubmittedTrace(t, inquiryBundle("MBR-COVERED", "", "TRN-1", "72148"), submitted)
}

// withTrace replaces a fixture inquiry's "TRN-1" line trace number with
// system|value.
func withTrace(t *testing.T, inquiry []byte, system, value string) []byte {
	t.Helper()
	out := bytes.Replace(inquiry,
		[]byte(`"system":"http://provider.example/trn","value":"TRN-1"`),
		[]byte(`"system":"`+system+`","value":"`+value+`"`), 1)
	if bytes.Contains(out, []byte(`"TRN-1"`)) {
		t.Fatal("fixture: the inquiry's trace number was not replaced")
	}
	return out
}

// withSubmittedTrace replaces a fixture inquiry's "TRN-1" line trace number
// with the submitted claim's own, so the inquiry asks about that claim.
func withSubmittedTrace(t *testing.T, inquiry, submitted []byte) []byte {
	t.Helper()
	system, value := submittedItemTrace(t, submitted)
	return withTrace(t, inquiry, system, value)
}

// submittedItemTrace reads the first item trace number a submission's Claim
// states.
func submittedItemTrace(t *testing.T, submitted []byte) (system, value string) {
	t.Helper()
	var b struct {
		Entry []struct {
			Resource struct {
				ResourceType string `json:"resourceType"`
				Item         []struct {
					Extension []struct {
						URL             string            `json:"url"`
						ValueIdentifier map[string]string `json:"valueIdentifier"`
					} `json:"extension"`
				} `json:"item"`
			} `json:"resource"`
		} `json:"entry"`
	}
	if err := json.Unmarshal(submitted, &b); err != nil {
		t.Fatalf("read the submission: %v", err)
	}
	for _, e := range b.Entry {
		if e.Resource.ResourceType != "Claim" {
			continue
		}
		for _, it := range e.Resource.Item {
			for _, x := range it.Extension {
				if x.URL == pasExtItemTraceNumberURL {
					return x.ValueIdentifier["system"], x.ValueIdentifier["value"]
				}
			}
		}
	}
	t.Fatal("fixture: the submission carries no item trace number")
	return "", ""
}

// PAS 2.2.1 §spec-44: an inquiry answer's ClaimResponse names the Claim it
// answers, or gives a Data Absent Reason. The rule is 2.2.1's alone, and an
// answer is read at its candidate lines (FR-G29: valid on any line is valid),
// so it refuses only on a payer whose every candidate line is 2.2: there it is
// the answer.shape rule (relayed unread at none, recorded at observe, refused
// at structural and strict). That is a payer with a 2.2 lane only, and one
// whose one validator serves every line, which certification judges once, at
// the routed line. On a payer with a validator for each line the answer is
// carried at every level, and the line it was read at is recorded.
func TestLevelPayerInquire_AnswerNamesNoClaim(t *testing.T) {
	t.Parallel()
	var b map[string]any
	if err := json.Unmarshal(decidedAnswer(t), &b); err != nil {
		t.Fatal(err)
	}
	named := 0
	for _, e := range b["entry"].([]any) {
		if r := e.(map[string]any)["resource"].(map[string]any); r["resourceType"] == "ClaimResponse" {
			delete(r, "request")
			named++
		}
	}
	if named == 0 {
		t.Fatal("fixture: the answer carries no ClaimResponse")
	}
	noClaim := mustJSON(t, b)
	for _, lanes := range []string{"2.2 only", "one validator for every line", "a validator for each line"} {
		onlyAt22 := lanes != "a validator for each line"
		for _, level := range allLevels {
			t.Run(lanes+"/"+level.String(), func(t *testing.T) {
				p := newLevelPayer(t, level)
				p.g.cfg.DeclaredContractVersions = []string{"pa.pas@2.2"}
				switch lanes {
				case "2.2 only":
					p.g.cfg.ValidatorsByContractLine = contractLanes(map[string]shnsdk.Validator{"2.2": p.g.cfg.Validator})
				case "a validator for each line":
					p.g.cfg.ValidatorsByContractLine = contractLanes(map[string]shnsdk.Validator{"2.0": NewLineFakeValidator("2.0"), "2.1": NewLineFakeValidator("2.1"), "2.2": NewLineFakeValidator("2.2")})
				}
				p.seedInquiryPend(t, "corr-submit-1")
				p.partner.respByPath[pasInquirePath] = noClaim
				got := p.send(t, "pas-claim-inquire", "", inquiryBundle("MBR-COVERED", "", "TRN-1", "72148"))
				if onlyAt22 {
					p.wantAnswerRow(t, "pas-claim-inquire", got, pasInquirePath, noClaim, RuleAnswerShape, http.StatusBadGateway, "names no Claim and gives no data-absent-reason for it (PAS 2.2.1)")
					return
				}
				if got.status != http.StatusOK || !bytes.Equal(got.body, noClaim) {
					t.Fatalf("the payer's answer must be relayed exactly: %d %s", got.status, got.body)
				}
				p.g.WaitObserveChecksForTest()
				var later []ConformanceFinding
				p.mu.Lock()
				for _, f := range p.findings {
					if f.Rule == RuleAnswerShape {
						later = append(later, f)
					}
				}
				p.mu.Unlock()
				if level == EnforcementNone {
					if len(later) != 0 {
						t.Fatalf("none records nothing: %+v", later)
					}
					return
				}
				if len(later) != 1 || later[0].Verdict != "valid" || later[0].Line != "2.1" || later[0].DeclaredLine != "2.2" {
					t.Fatalf("want one finding: read at 2.1 after 2.2, got %+v", later)
				}
			})
		}
	}
}
