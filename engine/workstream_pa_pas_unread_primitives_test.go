//go:build !shn_coreonly

package engine

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// What a PAS request's unread parts are refused on, at either side's
// gateway: a network rule refuses at every level and is recorded by its
// primitive; an entry the request's shape check reads past is the
// participant's opt-in, carried below structural.

const (
	pasRowPatient  = `{"resource":{"resourceType":"Patient","id":"MBR-COVERED"}}`
	pasRowClaim    = `{"resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR-COVERED"}}}`
	pasRowOrder    = `{"resource":{"resourceType":"ServiceRequest","subject":{"reference":"Patient/MBR-COVERED"}}}`
	pasRowCoverage = `{"resource":{"resourceType":"Coverage","id":"cov1","beneficiary":{"reference":"Patient/MBR-COVERED"},"payor":[{"identifier":{"system":"urn:oid:2.16.840.1.113883.6.300","value":"00001"}}]}}`
	pasRowUnread   = `{"resource":"x"}`
	// pasRowCoverageUnread is an entry the subject read cannot read (a member
	// named in another case) that could be a Coverage.
	pasRowCoverageUnread = `{"resource":{"resourceType":"Coverage","Subject":{}}}`
)

func pasRowBundle(entries ...string) string {
	return `{"resourceType":"Bundle","type":"collection","entry":[` + strings.Join(entries, ",") + `]}`
}

// pasRowAt is raw with entry inserted at index at of its entry list (at < 0
// appends), every other entry kept as written.
func pasRowAt(t *testing.T, raw []byte, at int, entry string) []byte {
	t.Helper()
	var b map[string]json.RawMessage
	var entries []json.RawMessage
	if json.Unmarshal(raw, &b) != nil || json.Unmarshal(b["entry"], &entries) != nil {
		t.Fatal("fixture: not a Bundle with an entry list")
	}
	if at < 0 || at > len(entries) {
		at = len(entries)
	}
	entries = append(entries[:at], append([]json.RawMessage{json.RawMessage(entry)}, entries[at:]...)...)
	b["entry"] = mustJSON(t, entries)
	return mustJSON(t, b)
}

type pasProviderSeen struct {
	env      *inProcessExchange
	rec      *httptest.ResponseRecorder
	record   ExchangeRecord
	findings []ConformanceFinding
}

// pasProviderRow posts body to the provider's PAS ingress at level.
func pasProviderRow(t *testing.T, level ConformanceEnforcement, body []byte) pasProviderSeen {
	t.Helper()
	env := newInProcessExchange(t)
	env.originator.cfg.ConformanceEnforcement = level
	env.payerReturns(LegResult{Response: testResponse([]byte(assemblyRealPending))})
	var mu sync.Mutex
	var findings []ConformanceFinding
	env.originator.cfg.Observer = func(e ObserverEvent) {
		var f ConformanceFinding
		if e.Kind == ConformanceObservedEvent && json.Unmarshal([]byte(e.Detail), &f) == nil && f.Kind == string(KindContent) {
			mu.Lock()
			findings = append(findings, f)
			mu.Unlock()
		}
	}
	var got exchangeRecords
	env.originator.cfg.ExchangeObserved = got.observe
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/Claim/$submit", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/fhir+json")
	env.originator.ingressRoute(RoutePAS)(rec, req)
	return pasProviderSeen{env, rec, got.only(t), findings}
}

// lastLeg is the leg the provider's gateway routed the request as.
func (s pasProviderSeen) lastLeg(t *testing.T) string {
	t.Helper()
	exs := s.env.originator.ExchangeSnapshot()
	if len(exs) == 0 || len(exs[len(exs)-1].Legs) == 0 {
		t.Fatal("no leg was routed")
	}
	legs := exs[len(exs)-1].Legs
	return legs[len(legs)-1].Type
}

// wantNetworkRefusal: refused before anything is sent, with status and the
// registered reason msg, recorded by rule, the same at every level.
func (s pasProviderSeen) wantNetworkRefusal(t *testing.T, status int, rule, msg string) {
	t.Helper()
	refusedBeforeTheNetwork(t, s.env, s.rec, status, msg)
	if s.record.Rule != rule || s.record.RefusalReason != msg {
		t.Fatalf("recorded %q reason %q, want %q reason %q", s.record.Rule, s.record.RefusalReason, rule, msg)
	}
	if !registeredRefusalReason(refusalReason(msg)) {
		t.Fatalf("reason %q is not a registered pre-Hub reason", msg)
	}
}

// wantShape: the request's own shape, the participant's opt-in check, refused
// at structural and strict as request.shape, otherwise carried as sent.
func (s pasProviderSeen) wantShape(t *testing.T, level ConformanceEnforcement, body []byte) {
	t.Helper()
	if refusesAt(level, RuleRequestShape) {
		refusedBeforeTheNetwork(t, s.env, s.rec, http.StatusBadRequest, errPASEntryUnreadable)
		if s.record.Rule != RefusalConformance {
			t.Fatalf("recorded %q, want the request's shape (conformance)", s.record.Rule)
		}
		return
	}
	if s.rec.Code != http.StatusOK || s.env.routeHitCount() != 1 {
		t.Fatalf("answer %d %s, %d sent: want the request carried below structural", s.rec.Code, s.rec.Body.String(), s.env.routeHitCount())
	}
	if level == EnforcementObserve && !hasFinding(s.findings, RuleRequestShape) {
		t.Fatalf("findings %v, want the request's shape observed", findingsText(s.findings))
	}
	wantCarriedExactly(t, s.env, string(body))
}

func registeredRefusalReason(r refusalReason) bool {
	for _, known := range paRefusalReasons() {
		if known == r {
			return true
		}
	}
	return false
}

type pasPayerSeen struct {
	ans       payerAnswer
	forwarded bool
	rule      string
	findings  []ConformanceFinding
}

// pasPayerRow delivers body on leg to the payer's gateway at level; seed
// records the prior authorization an amendment binds.
func pasPayerRow(t *testing.T, level ConformanceEnforcement, leg string, body []byte, seed string) pasPayerSeen {
	t.Helper()
	p, recs := newRecordingLevelPayer(t, level)
	if seed != "" {
		p.seedPend(t, seed)
	}
	ans := p.sendAs(t, leg, "", body, p.pci)
	rule := ""
	if rs := recs.recs; len(rs) > 0 {
		rule = rs[len(rs)-1].Rule
	}
	return pasPayerSeen{ans, p.partner.lastPath != "", rule, p.content()}
}

// wantNetworkRefusal: refused with status before its system is asked,
// recorded by rule, with no finding but those of the opt-in checks named in
// judged: one that ran before the network rule refused the request (its
// refusal held), and records what it saw.
func (s pasPayerSeen) wantNetworkRefusal(t *testing.T, status int, rule string, judged ...string) {
	t.Helper()
	for _, f := range s.findings {
		if !slices.Contains(judged, f.Rule) {
			t.Fatalf("finding %v: a network rule records no other conformance finding", findingsText(s.findings))
		}
	}
	if s.ans.status != status || s.forwarded || s.rule != rule {
		t.Fatalf("answer %d %s, forwarded %v, recorded %q: want %d on %s before its system is asked", s.ans.status, s.ans.body, s.forwarded, s.rule, status, rule)
	}
}

func (s pasPayerSeen) wantShape(t *testing.T, level ConformanceEnforcement) {
	t.Helper()
	if refusesAt(level, RuleRequestShape) {
		if s.ans.status != http.StatusBadRequest || s.forwarded || s.rule != RefusalConformance {
			t.Fatalf("answer %d %s, forwarded %v, recorded %q: want the request's shape refused (conformance)", s.ans.status, s.ans.body, s.forwarded, s.rule)
		}
		return
	}
	if s.ans.status != http.StatusOK || !s.forwarded {
		t.Fatalf("answer %d %s, forwarded %v: want it delivered to the payer's system below structural", s.ans.status, s.ans.body, s.forwarded)
	}
	if level == EnforcementObserve && !hasFinding(s.findings, RuleRequestShape) {
		t.Fatalf("findings %v, want the request's shape observed", findingsText(s.findings))
	}
}

// wantUnreadShape is wantShape for a request left with an entry unread: where
// its shape refuses, the answer names the unread entry, never a part the
// bundle only seems to lack (an order, a Coverage) that the entry may be.
func (s pasPayerSeen) wantUnreadShape(t *testing.T, level ConformanceEnforcement) {
	t.Helper()
	s.wantShape(t, level)
	if refusesAt(level, RuleRequestShape) && !strings.Contains(string(s.ans.body), errPASEntryUnreadable) {
		t.Fatalf("answer %s: want the unread entry named (%q), not a part judged missing", s.ans.body, errPASEntryUnreadable)
	}
}

// A submit's unread parts on both sides: before the first Claim, the
// request's patient and authority cannot be read (authority); a repeated or
// case-variant member is integrity; past the carrying limits is limit;
// after the Claim, an entry that cannot be read is the request's shape. On
// the provider's ingress, which routes the request, an unread entry that
// could be the Coverage (before the first readable one, or where none can be
// read), then no Coverage, leaves its address unread (routing), deciding
// before the shape check: the recorded rule does not change with the level.
func TestPAS_UnreadPartsAreRefusedOnTheirPrimitive(t *testing.T) {
	t.Parallel()
	base := pasIngressBundle("00001", "")
	deep := strings.Replace(base, `"type":"collection"`, `"type":"collection","x":`+strings.Repeat("[", 70)+strings.Repeat("]", 70), 1)
	type want struct {
		status int
		rule   string // "" is the request's shape
		msg    string
	}
	authority := func(msg string) want { return want{http.StatusBadRequest, RefusalAuthority, msg} }
	shape := want{}
	for name, row := range map[string]struct {
		body            string
		provider, payer want
	}{
		"not JSON":                         {`{`, authority(errPASBundleUnreadable), authority("")},
		"a repeated member":                {strings.Replace(base, `"type":"collection"`, `"type":"collection","type":"collection"`, 1), want{http.StatusBadRequest, RefusalIntegrity, errPASBundleUnreadable}, want{http.StatusBadRequest, RefusalIntegrity, ""}},
		"a case-variant entry member":      {strings.Replace(base, `"type":"collection"`, `"type":"collection","Entry":[]`, 1), want{http.StatusBadRequest, RefusalIntegrity, errPASBundleUnreadable}, want{http.StatusBadRequest, RefusalIntegrity, ""}},
		"past the carrying limits":         {deep, want{http.StatusBadRequest, RefusalLimit, string(reasonPASBundlePastLimits)}, want{http.StatusBadRequest, RefusalLimit, ""}},
		"not a Bundle":                     {`{"resourceType":"Parameters"}`, authority(errPASNotABundle), authority("")},
		"an entry list that is no list":    {`{"resourceType":"Bundle","type":"collection","entry":{}}`, authority(errPASBundleUnreadable), authority("")},
		"no Claim.patient":                 {pasRowBundle(pasRowPatient, `{"resource":{"resourceType":"Claim"}}`, pasRowOrder, pasRowCoverage), authority(errPASNoClaimPatient), authority("")},
		"an entry not an object, first":    {pasRowBundle(`"x"`, pasRowPatient, pasRowClaim, pasRowOrder, pasRowCoverage), authority(errPASEntryUnreadable), authority("")},
		"a resource not an object, first":  {pasRowBundle(pasRowUnread, pasRowPatient, pasRowClaim, pasRowOrder, pasRowCoverage), authority(errPASEntryUnreadable), authority("")},
		"an undecodable resource, first":   {pasRowBundle(`{"resource":{"resourceType":5}}`, pasRowPatient, pasRowClaim, pasRowOrder, pasRowCoverage), authority(errPASEntryUnreadable), authority("")},
		"an entry not an object, last":     {pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, pasRowCoverage, `"x"`), shape, shape},
		"a resource not an object, last":   {pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, pasRowCoverage, pasRowUnread), shape, shape},
		"no Coverage":                      {pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder), want{http.StatusBadRequest, RefusalRouting, errPASNoCoverage}, shape},
		"no Coverage read, one unread":     {pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, pasRowUnread), want{http.StatusBadRequest, RefusalRouting, errPASNoCoverage}, shape},
		"an unread entry before Coverage":  {pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, pasRowCoverageUnread, pasRowCoverage), want{http.StatusBadRequest, RefusalRouting, errPASCoverageMayBeUnread}, shape},
		"an unread entry before the Claim": {pasRowBundle(pasRowPatient, pasRowUnread, pasRowClaim, pasRowOrder, pasRowCoverage), authority(errPASEntryUnreadable), authority("")},
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				body := []byte(row.body)
				prov := pasProviderRow(t, level, body)
				if row.provider.rule == "" {
					prov.wantShape(t, level, body)
				} else {
					prov.wantNetworkRefusal(t, row.provider.status, row.provider.rule, row.provider.msg)
					if row.provider.rule != RefusalRouting && len(prov.findings) != 0 {
						t.Fatalf("a network rule records no conformance finding, got %v", findingsText(prov.findings))
					}
				}
				pay := pasPayerRow(t, level, "pas-claim", body, "")
				if row.payer.rule == "" {
					pay.wantShape(t, level)
				} else {
					pay.wantNetworkRefusal(t, row.payer.status, row.payer.rule)
				}
			})
		}
	}
}

// The provider's ingress picks the update leg by the first Claim carrying
// related[]. An entry it cannot read after the first Claim that could itself
// be a Claim (its resource an object whose resourceType is "Claim", missing,
// or not text) may be that operative Claim: which leg the request takes,
// and the authority it binds, cannot be read (authority, at every level).
// One that cannot be a Claim leaves the leg to the entries read, and is the
// request's own shape: a submit carrying one is routed as pas-claim below
// structural. On the payer's pas-claim leg, which picks no leg, every one is
// the request's shape.
func TestPAS_AnUnreadEntryThatMayBeAClaimLeavesTheLegUnread(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct {
		entry string
		claim bool
	}{
		"an entry not an object":               {`"x"`, false},
		"a resource not an object":             {pasRowUnread, false},
		"an undecodable Patient":               {`{"resource":{"resourceType":"Patient","id":"MBR-COVERED","Subject":{}}}`, false},
		"an undecodable Claim":                 {`{"resource":{"resourceType":"Claim","Patient":{}}}`, true},
		"an undecodable resource with no type": {`{"resource":{"Subject":{}}}`, true},
		"a resourceType that is not text":      {`{"resource":{"resourceType":123}}`, true},
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				body := []byte(pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, pasRowCoverage, row.entry))
				prov := pasProviderRow(t, level, body)
				if row.claim {
					prov.wantNetworkRefusal(t, http.StatusBadRequest, RefusalAuthority, errPASAmendmentMayBeUnread)
				} else {
					prov.wantShape(t, level, body)
					if !refusesAt(level, RuleRequestShape) {
						if leg := prov.lastLeg(t); leg != "pas-claim" {
							t.Fatalf("routed %s, want pas-claim: the entries read decide the leg", leg)
						}
					}
				}
				pasPayerRow(t, level, "pas-claim", body, "").wantShape(t, level)
			})
		}
	}
}

// On the payer's update leg the operative update Claim is the first Claim
// carrying related[]: an entry it cannot read before that Claim leaves the
// prior authorization the amendment binds unread (authority, at every level),
// even after a Claim the submit's read takes as the request's. One after it
// is the request's shape. The provider's ingress, which routes the
// amendment, refuses one before its Coverage on routing at every level.
func TestPAS_TheUpdateLegsUnreadEntries(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run("before the operative Claim/"+level.String(), func(t *testing.T) {
			t.Parallel()
			raw, related := updateBundle(t)
			body := pasRowAt(t, pasRowAt(t, raw, 0, pasRowUnread), 0, `{"resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR-COVERED"}}}`)
			// The submit's read judged the unread entry after its first
			// Claim (request.shape, held) before the update's read refused it.
			pasPayerRow(t, level, "pas-claim-update", body, related).wantNetworkRefusal(t, http.StatusBadRequest, RefusalAuthority, RuleRequestShape)
		})
		t.Run("after the operative Claim/"+level.String(), func(t *testing.T) {
			t.Parallel()
			raw, related := updateBundle(t)
			body := pasRowAt(t, raw, -1, pasRowUnread)
			pasPayerRow(t, level, "pas-claim-update", body, related).wantShape(t, level)
		})
		t.Run("after the operative Claim, before the Coverage, at the provider/"+level.String(), func(t *testing.T) {
			t.Parallel()
			body := []byte(pasRowBundle(pasRowPatient, `{"resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR-COVERED"},"related":[{"claim":{"identifier":{"value":"PRIOR-1"}}}]}}`, pasRowCoverageUnread, pasRowOrder, pasRowCoverage))
			pasProviderRow(t, level, body).wantNetworkRefusal(t, http.StatusBadRequest, RefusalRouting, errPASCoverageMayBeUnread)
		})
	}
}

// The payor rule over what the provider's ingress cannot read, as on DTR: a
// payor named by reference that the entries read do not resolve is refused
// on routing at every level; one an entry's exact fullUrl answers stays
// resolved unless an entry it cannot read is a possible twin (an object
// whose fullUrl is the same, or is not text). The system of record is not
// asked. A resolved payor leaves the unread entry to the shape check.
func TestPAS_ThePayorRuleOverWhatCannotBeRead(t *testing.T) {
	t.Parallel()
	covBy := func(ref string) string {
		return `{"resource":{"resourceType":"Coverage","id":"cov1","beneficiary":{"reference":"Patient/MBR-COVERED"},"payor":[{"reference":"` + ref + `"}]}}`
	}
	org := func(fullURL, id string) string {
		e := `{"resource":{"resourceType":"Organization","id":"` + id + `","identifier":[{"system":"urn:oid:2.16.840.1.113883.6.300","value":"00001"}]}}`
		if fullURL != "" {
			e = `{"fullUrl":"` + fullURL + `",` + e[1:]
		}
		return e
	}
	for name, row := range map[string]struct {
		body string
		twin bool
	}{
		"a relative payor, its Organization after the unread entry": {pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, covBy("Organization/pay-1"), pasRowUnread, org("", "pay-1")), true},
		"a relative payor, no Organization":                         {pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, covBy("Organization/pay-1"), pasRowUnread), true},
		"by fullUrl, an unread twin with the same fullUrl":          {pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, covBy("urn:uuid:org-1"), org("urn:uuid:org-1", "pay-1"), `{"fullUrl":"urn:uuid:org-1","resource":"x"}`), true},
		"by fullUrl, an unread entry whose fullUrl is not text":     {pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, covBy("urn:uuid:org-1"), org("urn:uuid:org-1", "pay-1"), `{"fullUrl":5,"resource":"x"}`), true},
		"by fullUrl, an unread entry with another fullUrl":          {pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, covBy("urn:uuid:org-1"), org("urn:uuid:org-1", "pay-1"), `{"fullUrl":"urn:uuid:org-2","resource":"x"}`), false},
		"by fullUrl, an unread entry with no fullUrl":               {pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, covBy("urn:uuid:org-1"), org("urn:uuid:org-1", "pay-1"), pasRowUnread), false},
		"by fullUrl, an unread entry that is not an object":         {pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, covBy("urn:uuid:org-1"), org("urn:uuid:org-1", "pay-1"), `"urn:uuid:org-1"`), false},
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				body := []byte(row.body)
				prov := pasProviderRow(t, level, body)
				if row.twin {
					prov.wantNetworkRefusal(t, http.StatusUnprocessableEntity, RefusalRouting, string(reasonPayorMayBeUnread))
				} else {
					prov.wantShape(t, level, body)
				}
				pasPayerRow(t, level, "pas-claim", body, "").wantShape(t, level)
			})
		}
	}
}

// A held opt-in refusal leaves no rule behind: a later refusal that names
// none of its own (the payer's own system failing the subject's binding,
// after the bundle's shape was judged) is never recorded as the held check's
// conformance.
func TestPAS_AHeldRefusalLeavesNoRuleBehind(t *testing.T) {
	t.Parallel()
	// No order: the request's own shape, held at structural and strict.
	body := []byte(pasRowBundle(pasRowPatient, pasRowClaim, pasRowCoverage))
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			t.Parallel()
			p, recs := newRecordingLevelPayer(t, level)
			p.g.cfg.SoR = failingSoR{SystemOfRecord: p.g.cfg.SoR, ContextSystemOfRecord: ReadSystemOfRecord(p.g.cfg.SoR), err: &SoRReadError{Kind: SoRUnavailable}}
			ans := p.sendAs(t, "pas-claim", "", body, p.pci)
			r := recs.only(t)
			if ans.status < 500 || p.partner.lastPath != "" {
				t.Fatalf("answer %d %s, forwarded %v: want the system's failure", ans.status, ans.body, p.partner.lastPath != "")
			}
			if r.Rule == RefusalConformance {
				t.Fatalf("recorded %s: the held check's rule outlived its hold", r.Rule)
			}
		})
	}
}

// A member not held where known members are required is the participant's
// own check, held behind the network rules as the bundle's are: alone it
// refuses at every level (conformance); after a held refusal of the
// bundle's own, the first held answers; and a network rule that refuses the
// request (routing at the provider, the update's authority at the payer)
// decides first, at every level.
func TestPAS_TheKnownMemberCheckWaitsForTheNetworkRules(t *testing.T) {
	t.Parallel()
	const stranger = "MBR-NOT-HELD"
	not := func(b string) []byte { return []byte(strings.ReplaceAll(b, "MBR-COVERED", stranger)) }
	knownPayer := func(t *testing.T, level ConformanceEnforcement, leg string, body []byte, seed string) pasPayerSeen {
		t.Helper()
		p, recs := newRecordingLevelPayer(t, level)
		p.g.cfg.RequireKnownMembers = true
		if seed != "" {
			p.seedPend(t, seed)
		}
		ans := p.send(t, leg, "", body)
		rule := ""
		if rs := recs.recs; len(rs) > 0 {
			rule = rs[len(rs)-1].Rule
		}
		return pasPayerSeen{ans, p.partner.lastPath != "", rule, p.content()}
	}
	for _, level := range allLevels {
		t.Run("alone, at the payer/"+level.String(), func(t *testing.T) {
			t.Parallel()
			s := knownPayer(t, level, "pas-claim", not(pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, pasRowCoverage)), "")
			if s.ans.status != http.StatusBadRequest || !strings.Contains(string(s.ans.body), "unknown member") || s.forwarded || s.rule != RefusalConformance {
				t.Fatalf("answer %d %s, forwarded %v, recorded %s: want the known-member check at every level", s.ans.status, s.ans.body, s.forwarded, s.rule)
			}
		})
		t.Run("after the bundle's own held refusal, at the payer/"+level.String(), func(t *testing.T) {
			t.Parallel()
			// No order: the request's own shape, read before the binding.
			s := knownPayer(t, level, "pas-claim", not(pasRowBundle(pasRowPatient, pasRowClaim, pasRowCoverage)), "")
			want := "unknown member"
			if refusesAt(level, RuleRequestShape) {
				want = "PAS bundle missing order"
			}
			if s.ans.status != http.StatusBadRequest || !strings.Contains(string(s.ans.body), want) || s.rule != RefusalConformance {
				t.Fatalf("answer %d %s, recorded %s: want the first held refusal (%s)", s.ans.status, s.ans.body, s.rule, want)
			}
		})
		t.Run("behind the update's authority, at the payer/"+level.String(), func(t *testing.T) {
			t.Parallel()
			raw, related := updateBundle(t)
			body := pasRowAt(t, pasRowAt(t, raw, 0, pasRowUnread), 0, pasRowClaim)
			s := knownPayer(t, level, "pas-claim-update", not(string(body)), related)
			s.wantNetworkRefusal(t, http.StatusBadRequest, RefusalAuthority, RuleRequestShape)
		})
		t.Run("behind routing, at the provider/"+level.String(), func(t *testing.T) {
			t.Parallel()
			env := newInProcessExchange(t)
			env.originator.cfg.ConformanceEnforcement = level
			env.originator.cfg.RequireKnownMembers = true
			var got exchangeRecords
			env.originator.cfg.ExchangeObserved = got.observe
			body := not(pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, pasRowCoverageUnread, pasRowCoverage))
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/Claim/$submit", strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/fhir+json")
			env.originator.ingressRoute(RoutePAS)(rec, req)
			refusedBeforeTheNetwork(t, env, rec, http.StatusBadRequest, errPASCoverageMayBeUnread)
			if r := got.only(t); r.Rule != RefusalRouting {
				t.Fatalf("recorded %s, want routing at every level", r.Rule)
			}
		})
	}
}

// Routing reads the Bundle as the subject read does: the Coverage it is
// routed by is the first one the subject read reads, and an entry the
// subject read cannot read is unread to routing too. An entry whose fullUrl
// is not text is read (its fullUrl as absent) and is a possible twin.
func TestPAS_RoutingReadsTheBundleAsTheSubjectReadDoes(t *testing.T) {
	t.Parallel()
	covWithFullURL := func(fullURL, payer string) string {
		return `{"fullUrl":` + fullURL + `,"resource":{"resourceType":"Coverage","id":"cov1","beneficiary":{"reference":"Patient/MBR-COVERED"},"payor":[{"identifier":{"system":"urn:oid:2.16.840.1.113883.6.300","value":"` + payer + `"}}]}}`
	}
	covBy := `{"resource":{"resourceType":"Coverage","id":"cov1","beneficiary":{"reference":"Patient/MBR-COVERED"},"payor":[{"reference":"Organization/p1"}]}}`
	for _, level := range allLevels {
		t.Run("the first Coverage, its fullUrl not text, routes/"+level.String(), func(t *testing.T) {
			t.Parallel()
			body := []byte(pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, covWithFullURL("5", "99999"), pasRowCoverage))
			s := pasProviderRow(t, level, body)
			if s.rec.Code != http.StatusUnprocessableEntity || s.record.Rule != RefusalRouting || s.env.routeHitCount() != 0 {
				t.Fatalf("answer %d %s, recorded %s, sent %d: want the first Coverage's unregistered payer refused on routing", s.rec.Code, s.rec.Body.String(), s.record.Rule, s.env.routeHitCount())
			}
		})
		t.Run("a lone Coverage, its fullUrl not text, routes/"+level.String(), func(t *testing.T) {
			t.Parallel()
			body := []byte(pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, covWithFullURL("5", "00001")))
			s := pasProviderRow(t, level, body)
			if s.rec.Code != http.StatusOK || s.env.routeHitCount() != 1 {
				t.Fatalf("answer %d %s: want it routed by its payor's identifier", s.rec.Code, s.rec.Body.String())
			}
			wantCarriedExactly(t, s.env, string(body))
		})
		t.Run("a payor resolved only through an entry the subject read cannot read/"+level.String(), func(t *testing.T) {
			t.Parallel()
			org := `{"resource":{"resourceType":"Organization","id":"p1","Subject":{},"identifier":[{"system":"urn:oid:2.16.840.1.113883.6.300","value":"00001"}]}}`
			body := []byte(pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, covBy, org))
			pasProviderRow(t, level, body).wantNetworkRefusal(t, http.StatusUnprocessableEntity, RefusalRouting, string(reasonPayorMayBeUnread))
		})
	}
}

// A network rule decides before a held opt-in refusal: a bundle with no
// order (the request's own shape, held at structural and strict) that a
// network rule also refuses is refused on that rule at every level.
func TestPAS_AHeldRefusalWaitsForEveryNetworkRule(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct {
		body   string
		status int
		rule   string
		msg    string
	}{
		"no Coverage":                     {pasRowBundle(pasRowPatient, pasRowClaim), http.StatusBadRequest, RefusalRouting, errPASNoCoverage},
		"an unread entry before Coverage": {pasRowBundle(pasRowPatient, pasRowClaim, pasRowCoverageUnread, pasRowCoverage), http.StatusBadRequest, RefusalRouting, errPASCoverageMayBeUnread},
		"a Claim naming no patient":       {pasRowBundle(pasRowPatient, `{"resource":{"resourceType":"Claim"}}`, pasRowCoverage), http.StatusBadRequest, RefusalAuthority, errPASNoClaimPatient},
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				s := pasProviderRow(t, level, []byte(row.body))
				refusedBeforeTheNetwork(t, s.env, s.rec, row.status, row.msg)
				if s.record.Rule != row.rule {
					t.Fatalf("recorded %s, want %s at every level", s.record.Rule, row.rule)
				}
			})
		}
	}
}

// On the payer's update leg a Claim after the operative update Claim whose
// related[] cannot be read is the request's own shape, as any entry there
// is: carried below structural, refused at structural and strict.
func TestPAS_AnUnreadClaimAfterTheOperativeOneIsShape(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			t.Parallel()
			raw, related := updateBundle(t)
			body := pasRowAt(t, raw, -1, `{"resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR-COVERED"},"related":"x"}}`)
			pasPayerRow(t, level, "pas-claim-update", body, related).wantShape(t, level)
		})
	}
}

// An entry the subject read cannot read, after the first Claim and before the
// first readable Coverage, leaves the request's address unread only if it
// could itself be a Coverage (couldBeCoverage): its resource an object whose
// resourceType is Coverage, missing, or not text. Then it is routing at every
// level. One that cannot be a Coverage is the request's own shape. One that
// could be a Claim too is refused first by the leg pick, on authority.
func TestPAS_AnUnreadEntryBeforeTheCoverageIsRoutingOnlyIfItCouldBeOne(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct {
		entry string
		want  string // "shape", RefusalRouting or RefusalAuthority
	}{
		"an entry not an object":                  {`"x"`, "shape"},
		"a null entry":                            {`null`, "shape"},
		"an entry with no resource":               {`{}`, "shape"},
		"a resource not an object":                {pasRowUnread, "shape"},
		"an undecodable resource of another type": {`{"resource":{"resourceType":"Patient","id":"MBR-COVERED","Subject":{}}}`, "shape"},
		"an undecodable Coverage":                 {pasRowCoverageUnread, RefusalRouting},
		"an undecodable resource with no type":    {`{"resource":{"Subject":{}}}`, RefusalAuthority},
		"a resourceType that is not text":         {`{"resource":{"resourceType":7}}`, RefusalAuthority},
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				body := []byte(pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, row.entry, pasRowCoverage))
				prov := pasProviderRow(t, level, body)
				switch row.want {
				case "shape":
					prov.wantShape(t, level, body)
				case RefusalRouting:
					prov.wantNetworkRefusal(t, http.StatusBadRequest, RefusalRouting, errPASCoverageMayBeUnread)
				case RefusalAuthority:
					prov.wantNetworkRefusal(t, http.StatusBadRequest, RefusalAuthority, errPASAmendmentMayBeUnread)
				}
				pasPayerRow(t, level, "pas-claim", body, "").wantShape(t, level)
			})
		}
	}
}

// The leg-pick read refusing a bundle on authority is answered at every
// level, nothing sent: the first Claim's related[] cannot be read, so which
// leg the request takes, and the authority it binds, cannot be read. A Claim
// with related[] whose fullUrl is not text is read (a fullUrl decides nothing
// about the leg) and takes the update leg, as its related[] says.
func TestPAS_TheLegPickReadsRefusalIsAnswered(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run("a first Claim whose related cannot be read/"+level.String(), func(t *testing.T) {
			t.Parallel()
			body := []byte(pasRowBundle(pasRowPatient, `{"resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR-COVERED"},"related":"x"}}`, pasRowOrder, pasRowCoverage))
			pasProviderRow(t, level, body).wantNetworkRefusal(t, http.StatusBadRequest, RefusalAuthority, string(reasonPASUpdateClaimUnreadable))
		})
		t.Run("a Claim with related and a fullUrl not text/"+level.String(), func(t *testing.T) {
			t.Parallel()
			body := []byte(pasRowBundle(pasRowPatient, `{"fullUrl":5,"resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR-COVERED"},"related":[{"claim":{"identifier":{"value":"PRIOR-1"}}}]}}`, pasRowOrder, pasRowCoverage))
			s := pasProviderRow(t, level, body)
			if s.rec.Code != http.StatusOK || s.env.routeHitCount() != 1 {
				t.Fatalf("answer %d %s: want the amendment routed", s.rec.Code, s.rec.Body.String())
			}
			if leg := s.lastLeg(t); leg != "pas-claim-update" {
				t.Fatalf("routed %s, want pas-claim-update: its related[] reads", leg)
			}
		})
	}
}

// The update's Provenance rule matches its target against the supplemental
// data's exact fullUrl. A DiagnosticReport whose fullUrl is not text is
// unread to it: a possible twin of the supplemental data, never an absent
// one, so the rule concludes nothing of a Provenance that targets it by its
// fullUrl, and the unread entry is the bundle's own shape.
func TestPAS_AnUnreadSupplementalIsAPossibleTwinToTheProvenanceRule(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			t.Parallel()
			raw, related := updateBundle(t)
			var b map[string]any
			if err := json.Unmarshal(raw, &b); err != nil {
				t.Fatal(err)
			}
			var drURL any
			var prov map[string]any
			for _, e := range b["entry"].([]any) {
				m := e.(map[string]any)
				switch m["resource"].(map[string]any)["resourceType"] {
				case "DiagnosticReport":
					drURL, m["fullUrl"] = m["fullUrl"], 5
				case "Provenance":
					prov = m["resource"].(map[string]any)
				}
			}
			if drURL == nil || prov == nil {
				t.Fatal("fixture: the amendment carries no DiagnosticReport or Provenance")
			}
			// The Provenance targets the DiagnosticReport by its fullUrl.
			prov["target"] = []any{map[string]any{"reference": drURL}}
			s := pasPayerRow(t, level, "pas-claim-update", mustJSON(t, b), related)
			if hasFinding(s.findings, RuleUpdateProvenance) {
				t.Fatalf("findings %v: the Provenance rule concluded of a target it cannot match", findingsText(s.findings))
			}
			s.wantShape(t, level)
		})
	}
}

// Every PAS read reads an entry by its exact member names: a member named in
// another case ("FullUrl") is no fullUrl, not one unread, so the leg pick and
// the update read read the entry as the subject read does. A Claim with
// related[] beside such a member takes the update leg, and the payer's update
// leg reads a Patient beside one.
func TestPAS_AMemberInAnotherCaseIsNoFullURL(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run("a Claim with related, at the provider/"+level.String(), func(t *testing.T) {
			t.Parallel()
			body := []byte(pasRowBundle(pasRowPatient, `{"FullUrl":"urn:uuid:c1","resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR-COVERED"},"related":[{"claim":{"identifier":{"value":"PRIOR-1"}}}]}}`, pasRowOrder, pasRowCoverage))
			s := pasProviderRow(t, level, body)
			if s.rec.Code != http.StatusOK || s.env.routeHitCount() != 1 {
				t.Fatalf("answer %d %s: want the amendment routed", s.rec.Code, s.rec.Body.String())
			}
			if leg := s.lastLeg(t); leg != "pas-claim-update" {
				t.Fatalf("routed %s, want pas-claim-update", leg)
			}
		})
		t.Run("a Patient, at the payer's update leg/"+level.String(), func(t *testing.T) {
			t.Parallel()
			raw, related := updateBundle(t)
			var b map[string]any
			if err := json.Unmarshal(raw, &b); err != nil {
				t.Fatal(err)
			}
			for _, e := range b["entry"].([]any) {
				m := e.(map[string]any)
				if m["resource"].(map[string]any)["resourceType"] == "Patient" {
					m["FullUrl"] = m["fullUrl"]
					delete(m, "fullUrl")
				}
			}
			s := pasPayerRow(t, level, "pas-claim-update", mustJSON(t, b), related)
			if s.ans.status != http.StatusOK || !s.forwarded || s.rule != "" {
				t.Fatalf("answer %d %s, forwarded %v, recorded %q: want the update delivered, the entry read as the subject read reads it", s.ans.status, s.ans.body, s.forwarded, s.rule)
			}
		})
	}
}

// A URN Claim.patient names the one entry under that fullUrl. An entry whose
// fullUrl is neither a string nor null, of any type, is a possible twin of
// it: the URN names no single Patient, the patient cannot be identified, and
// the request is refused on authority at every level, on both sides, nothing
// sent. Another readable fullUrl, a null one, and an entry that is not an
// object leave the patient bound.
func TestPAS_APossibleTwinOfTheURNPatientLeavesItUnbound(t *testing.T) {
	t.Parallel()
	patient := `{"fullUrl":"urn:uuid:p1","resource":{"resourceType":"Patient","id":"MBR-COVERED"}}`
	claim := `{"resource":{"resourceType":"Claim","patient":{"reference":"urn:uuid:p1"}}}`
	org := func(fullURL string) string {
		return `{"fullUrl":` + fullURL + `,"resource":{"resourceType":"Organization","id":"o1"}}`
	}
	for name, row := range map[string]struct {
		entry string
		twin  bool
		shape bool
	}{
		"an Organization whose fullUrl is not text": {org("5"), true, false},
		"an Organization with another fullUrl":      {org(`"urn:uuid:o1"`), false, false},
		"an Organization with a null fullUrl":       {org("null"), false, false},
		"an entry that is not an object":            {`"x"`, false, true},
	} {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				body := []byte(pasRowBundle(patient, claim, pasRowOrder, pasRowCoverage, row.entry))
				prov := pasProviderRow(t, level, body)
				pay := pasPayerRow(t, level, "pas-claim", body, "")
				switch {
				case row.twin:
					prov.wantNetworkRefusal(t, http.StatusBadRequest, RefusalAuthority, errPASPatientReferenceAmbiguousText)
					if prov.record.Rule != RefusalAuthority {
						t.Fatalf("provider recorded %s, want authority", prov.record.Rule)
					}
					pay.wantNetworkRefusal(t, http.StatusBadRequest, RefusalAuthority)
				case row.shape:
					prov.wantShape(t, level, body)
					pay.wantShape(t, level)
				default:
					if prov.rec.Code != http.StatusOK || prov.env.routeHitCount() != 1 {
						t.Fatalf("provider answer %d %s: want the patient bound and the request routed", prov.rec.Code, prov.rec.Body.String())
					}
					if pay.ans.status != http.StatusOK || !pay.forwarded {
						t.Fatalf("payer answer %d %s: want the patient bound and the request delivered", pay.ans.status, pay.ans.body)
					}
				}
			})
		}
	}
	for _, level := range allLevels {
		t.Run("the update leg, a possible twin/"+level.String(), func(t *testing.T) {
			t.Parallel()
			raw, related := updateBundle(t)
			var b map[string]any
			if err := json.Unmarshal(raw, &b); err != nil {
				t.Fatal(err)
			}
			for _, e := range b["entry"].([]any) {
				m := e.(map[string]any)
				r := m["resource"].(map[string]any)
				switch r["resourceType"] {
				case "Patient":
					m["fullUrl"] = "urn:uuid:p1"
				case "Claim":
					if r["related"] != nil {
						r["patient"] = map[string]any{"reference": "urn:uuid:p1"}
					}
				case "Organization":
					m["fullUrl"] = 5
				}
			}
			pasPayerRow(t, level, "pas-claim-update", mustJSON(t, b), related).wantNetworkRefusal(t, http.StatusBadRequest, RefusalAuthority)
		})
	}
}

// The inquiry's read of the Bundle reads every fullUrl as text, so a possible
// twin of its URN patient never reaches its bind (pasBindingFailure): the
// request is refused as unreadable at every level, nothing delivered, never
// answered as its system's failure.
func TestPAS_TheInquiryRefusesAPossibleTwinBeforeItsBind(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			t.Parallel()
			var b map[string]any
			if err := json.Unmarshal(inquiryBundle("MBR-COVERED", "", "TRN-1", "72148"), &b); err != nil {
				t.Fatal(err)
			}
			for _, e := range b["entry"].([]any) {
				m := e.(map[string]any)
				r := m["resource"].(map[string]any)
				switch r["resourceType"] {
				case "Patient":
					m["fullUrl"] = "urn:uuid:p1"
				case "Claim":
					r["patient"] = map[string]any{"reference": "urn:uuid:p1"}
				}
			}
			b["entry"] = append(b["entry"].([]any), map[string]any{"fullUrl": 5, "resource": map[string]any{"resourceType": "Organization", "id": "o1"}})
			s := pasPayerRow(t, level, "pas-claim-inquire", mustJSON(t, b), "")
			if s.ans.status != http.StatusBadRequest || s.forwarded || !strings.Contains(string(s.ans.body), "parse inquiry bundle failed") {
				t.Fatalf("answer %d %s, forwarded %v: want the inquiry refused as unreadable before its bind", s.ans.status, s.ans.body, s.forwarded)
			}
		})
	}
}

// The involved-patient read reads a URN Claim.patient a possible twin may
// answer as the binding does: it names no single Patient, so no Patient the
// request carries is the leg's own (unknown, never the subject), whether or
// not a subject read ran before it (a leg an embedder originates). Without
// the twin, the Patient under that fullUrl is the subject.
func TestPAS_TheInvolvedReadTakesAPossibleTwinAsUnknown(t *testing.T) {
	t.Parallel()
	bundle := func(otherURL string) []byte {
		return []byte(`{"resourceType":"Bundle","type":"collection","entry":[
			{"resource":{"resourceType":"Claim","patient":{"reference":"urn:uuid:p1"}}},
			{"fullUrl":"urn:uuid:p1","resource":{"resourceType":"Patient","id":"OTHER-B"}},
			{"fullUrl":` + otherURL + `,"resource":{"resourceType":"Patient","id":"MBR-A"}}]}`)
	}
	for _, leg := range []string{"pas-claim", "pas-claim-update"} {
		t.Run(leg+"/a possible twin", func(t *testing.T) {
			ms, err := paWorkstream{}.requestMembers(leg, bundle("5"))
			if err != nil {
				t.Fatal(err)
			}
			if len(ms) == 0 {
				t.Fatal("no member named")
			}
			for _, m := range ms {
				if m.subject {
					t.Fatalf("%s read as the subject, but the reference names no single Patient", m.member)
				}
			}
		})
		t.Run(leg+"/no twin", func(t *testing.T) {
			ms, err := paWorkstream{}.requestMembers(leg, bundle(`"urn:uuid:p2"`))
			if err != nil {
				t.Fatal(err)
			}
			subject := map[string]bool{}
			for _, m := range ms {
				subject[m.member] = m.subject
			}
			// Each Patient is named by its fullUrl: the one the URN names
			// is the subject, the other is not.
			if !subject["urn:uuid:p1"] || subject["urn:uuid:p2"] {
				t.Fatalf("subject by name %v: want urn:uuid:p1 the subject, urn:uuid:p2 not", subject)
			}
		})
	}
}

// The opt-in patient check compares a subject reference it cannot resolve as
// written: a URN a possible twin may answer, on a resource other than the
// Claim, names no single Patient, so it is no proof the request names one
// patient. It is the check's finding, never a network refusal: carried at
// none, recorded at observe and structural, refused only at strict.
func TestPAS_ThePatientCheckComparesAPossibleTwinAsWritten(t *testing.T) {
	t.Parallel()
	body := []byte(pasRowBundle(`{"fullUrl":"urn:uuid:p1","resource":{"resourceType":"Patient","id":"MBR-COVERED"}}`, pasRowClaim,
		`{"resource":{"resourceType":"ServiceRequest","subject":{"reference":"urn:uuid:p1"}}}`, pasRowCoverage,
		`{"fullUrl":5,"resource":{"resourceType":"Organization","id":"o1"}}`))
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			t.Parallel()
			s := pasPayerRow(t, level, "pas-claim", body, "")
			if level == EnforcementStrict {
				if s.ans.status != http.StatusForbidden || s.forwarded || s.rule != RefusalConformance || !hasFinding(s.findings, RulePatientMixed) {
					t.Fatalf("answer %d %s, recorded %q, findings %v: want the patient check to refuse at strict", s.ans.status, s.ans.body, s.rule, findingsText(s.findings))
				}
				return
			}
			if s.ans.status != http.StatusOK || !s.forwarded || s.rule != "" {
				t.Fatalf("answer %d %s, recorded %q: want it carried", s.ans.status, s.ans.body, s.rule)
			}
			if got := hasFinding(s.findings, RulePatientMixed); got != (level != EnforcementNone) {
				t.Fatalf("findings %v at %s", findingsText(s.findings), level)
			}
		})
	}
}

// A bundle whose only Coverage cannot be read may carry the Coverage the
// request is routed by: it is refused as one whose Coverage cannot be read,
// on routing at every level, never told it carries no Coverage (unknown, not
// absent). Nothing is sent.
func TestPAS_AnUnreadOnlyCoverageIsNeverNoCoverage(t *testing.T) {
	t.Parallel()
	body := []byte(pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, pasRowCoverageUnread))
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			t.Parallel()
			pasProviderRow(t, level, body).wantNetworkRefusal(t, http.StatusBadRequest, RefusalRouting, errPASCoverageMayBeUnread)
			// The payer, which is not routing the request, reads the unread
			// entry after the Claim as the request's own shape, and never
			// tells the requester it carries no Coverage.
			pasPayerRow(t, level, "pas-claim", body, "").wantUnreadShape(t, level)
		})
	}
}

// An entry left unread after the Claim may be the order the bundle seems to
// lack: the payer reads the request's shape as the unread entry, never as a
// missing order, at every level that judges it.
func TestPAS_AnUnreadEntryIsNeverAMissingOrder(t *testing.T) {
	t.Parallel()
	body := []byte(pasRowBundle(pasRowPatient, pasRowClaim, pasRowCoverage, `{"resource":{"resourceType":"ServiceRequest","Subject":{"reference":"Patient/MBR-COVERED"}}}`))
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			t.Parallel()
			pasPayerRow(t, level, "pas-claim", body, "").wantUnreadShape(t, level)
		})
	}
}

// A network rule decides before the unread entry's shape: one entry that is
// both unread and a possible twin of a URN Claim.patient (an object whose
// fullUrl is not text, its resource unreadable) leaves the patient unbound,
// refused on authority at every level, structural and strict included, on
// both sides and the update leg, nothing sent: never the 400 shape refusal
// the unread entry alone would draw. The base, the URN patient alone, binds.
func TestPAS_AnUnreadTwinOfThePatientIsAuthorityNotShape(t *testing.T) {
	t.Parallel()
	const twin = `{"fullUrl":5,"resource":"x"}`
	patient := `{"fullUrl":"urn:uuid:p1","resource":{"resourceType":"Patient","id":"MBR-COVERED"}}`
	claim := `{"resource":{"resourceType":"Claim","patient":{"reference":"urn:uuid:p1"}}}`
	for _, level := range allLevels {
		t.Run("the submission/"+level.String(), func(t *testing.T) {
			t.Parallel()
			base := []byte(pasRowBundle(patient, claim, pasRowOrder, pasRowCoverage))
			if s := pasPayerRow(t, level, "pas-claim", base, ""); s.ans.status != http.StatusOK || !s.forwarded {
				t.Fatalf("base: answer %d %s: want the URN patient bound and delivered", s.ans.status, s.ans.body)
			}
			body := []byte(pasRowBundle(patient, claim, pasRowOrder, pasRowCoverage, twin))
			pasProviderRow(t, level, body).wantNetworkRefusal(t, http.StatusBadRequest, RefusalAuthority, errPASPatientReferenceAmbiguousText)
			pay := pasPayerRow(t, level, "pas-claim", body, "")
			pay.wantNetworkRefusal(t, http.StatusBadRequest, RefusalAuthority)
			if !strings.Contains(string(pay.ans.body), errPASPatientReferenceAmbiguousText) {
				t.Fatalf("payer answer %s: want the ambiguous patient, not the unread entry's shape", pay.ans.body)
			}
		})
		t.Run("the update leg/"+level.String(), func(t *testing.T) {
			t.Parallel()
			raw, related := updateBundle(t)
			var b map[string]any
			if err := json.Unmarshal(raw, &b); err != nil {
				t.Fatal(err)
			}
			for _, e := range b["entry"].([]any) {
				m := e.(map[string]any)
				r := m["resource"].(map[string]any)
				switch r["resourceType"] {
				case "Patient":
					m["fullUrl"] = "urn:uuid:p1"
				case "Claim":
					if r["related"] != nil {
						r["patient"] = map[string]any{"reference": "urn:uuid:p1"}
					}
				}
			}
			if s := pasPayerRow(t, level, "pas-claim-update", mustJSON(t, b), related); s.ans.status != http.StatusOK || !s.forwarded {
				t.Fatalf("base: answer %d %s: want the URN patient bound and the update delivered", s.ans.status, s.ans.body)
			}
			b["entry"] = append(b["entry"].([]any), map[string]any{"fullUrl": 5, "resource": "x"})
			s := pasPayerRow(t, level, "pas-claim-update", mustJSON(t, b), related)
			s.wantNetworkRefusal(t, http.StatusBadRequest, RefusalAuthority)
			if !strings.Contains(string(s.ans.body), errPASPatientReferenceAmbiguousText) {
				t.Fatalf("answer %s: want the ambiguous patient, not the unread entry's shape", s.ans.body)
			}
		})
	}
}

// A network rule decides before the unread entry's shape, where the leg's
// own read refuses: an operative update Claim whose related[] cannot be read
// leaves the prior authorization the amendment binds unread, refused on
// authority at every level, structural and strict included, beside an entry
// left unread after it; on the provider's ingress the leg-pick read refuses
// a first Claim so on authority first too. Never the 400 shape refusal the
// unread entry alone would draw. Nothing is sent.
func TestPAS_TheLegsOwnReadDecidesBeforeAnUnreadEntrysShape(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run("the payer's update leg/"+level.String(), func(t *testing.T) {
			t.Parallel()
			_, related := updateBundle(t)
			var b map[string]any
			if err := json.Unmarshal(updateBundleSetting(t, "Claim", "related", 5), &b); err != nil {
				t.Fatal(err)
			}
			b["entry"] = append(b["entry"].([]any), map[string]any{"resource": "x"})
			pasPayerRow(t, level, "pas-claim-update", mustJSON(t, b), related).wantNetworkRefusal(t, http.StatusBadRequest, RefusalAuthority, RuleRequestShape)
		})
		t.Run("the provider's leg pick/"+level.String(), func(t *testing.T) {
			t.Parallel()
			body := []byte(pasRowBundle(pasRowPatient, `{"resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR-COVERED"},"related":"x"}}`, pasRowOrder, pasRowCoverage, pasRowUnread))
			pasProviderRow(t, level, body).wantNetworkRefusal(t, http.StatusBadRequest, RefusalAuthority, string(reasonPASUpdateClaimUnreadable))
		})
	}
}

// Every network rule decided after an unread entry is found decides before
// its shape, at every level, structural and strict included, never the 400
// shape refusal the unread entry alone would draw, nothing sent:
//   - a Claim that names no patient, or one that names no one (authority),
//     on both sides;
//   - the subject's binding failing in its system of record (the system's
//     own failure, never conformance), on both sides;
//   - on the payer's update leg, an entry before the operative update Claim
//     that the update read cannot read (authority), beside one after it that
//     only the update read leaves unread (a DiagnosticReport whose fullUrl is
//     not text, held as the update's own shape): the two together are what
//     put that hold behind the rule.
func TestPAS_NetworkRulesAfterAnUnreadEntryDecideFirst(t *testing.T) {
	t.Parallel()
	for name, claim := range map[string]string{
		"a Claim naming no patient": `{"resource":{"resourceType":"Claim"}}`,
		"a Claim naming no one":     `{"resource":{"resourceType":"Claim","patient":{"reference":"Patient/ "}}}`,
	} {
		body := []byte(pasRowBundle(pasRowPatient, claim, pasRowOrder, pasRowCoverage, pasRowUnread))
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				t.Parallel()
				prov := pasProviderRow(t, level, body)
				if prov.record.Rule != RefusalAuthority || prov.env.routeHitCount() != 0 || prov.rec.Code != http.StatusBadRequest {
					t.Fatalf("provider answer %d %s, recorded %q: want authority, nothing routed", prov.rec.Code, prov.rec.Body.String(), prov.record.Rule)
				}
				pasPayerRow(t, level, "pas-claim", body, "").wantNetworkRefusal(t, http.StatusBadRequest, RefusalAuthority, RuleRequestShape)
			})
		}
	}
	body := []byte(pasRowBundle(pasRowPatient, pasRowClaim, pasRowOrder, pasRowCoverage, pasRowUnread))
	sorDown := func(sor SystemOfRecord) SystemOfRecord {
		return failingSoR{SystemOfRecord: sor, ContextSystemOfRecord: ReadSystemOfRecord(sor), err: &SoRReadError{Kind: SoRUnavailable}}
	}
	for _, level := range allLevels {
		t.Run("the provider's system failing the binding/"+level.String(), func(t *testing.T) {
			env := newInProcessExchange(t)
			env.originator.cfg.ConformanceEnforcement = level
			env.originator.cfg.SoR = sorDown(env.originator.cfg.SoR)
			var got exchangeRecords
			env.originator.cfg.ExchangeObserved = got.observe
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/Claim/$submit", strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/fhir+json")
			env.originator.ingressRoute(RoutePAS)(rec, req)
			if r := got.only(t); rec.Code < 500 || r.Rule == RefusalConformance || env.routeHitCount() != 0 {
				t.Fatalf("answer %d %s, recorded %q: want the system's failure, nothing routed", rec.Code, rec.Body.String(), r.Rule)
			}
		})
		t.Run("the payer's system failing the binding/"+level.String(), func(t *testing.T) {
			p, recs := newRecordingLevelPayer(t, level)
			p.g.cfg.SoR = sorDown(p.g.cfg.SoR)
			ans := p.sendAs(t, "pas-claim", "", body, p.pci)
			if r := recs.only(t); ans.status < 500 || p.partner.lastPath != "" || r.Rule == RefusalConformance {
				t.Fatalf("answer %d %s, recorded %q: want the system's failure, nothing delivered", ans.status, ans.body, r.Rule)
			}
		})
	}
	raw, related := updateBundle(t)
	var b map[string]any
	if err := json.Unmarshal(pasRowAt(t, raw, 0, `{"fullUrl":5,"resource":{"resourceType":"QuestionnaireResponse","id":"q0","subject":{"reference":"Patient/MBR-COVERED"}}}`), &b); err != nil {
		t.Fatal(err)
	}
	for _, e := range b["entry"].([]any) {
		em := e.(map[string]any)
		if r, _ := em["resource"].(map[string]any); r != nil && r["resourceType"] == "DiagnosticReport" {
			em["fullUrl"] = 5
		}
	}
	update := mustJSON(t, b)
	for _, level := range allLevels {
		t.Run("the update leg, unread before and after the operative Claim/"+level.String(), func(t *testing.T) {
			t.Parallel()
			pasPayerRow(t, level, "pas-claim-update", update, related).wantNetworkRefusal(t, http.StatusBadRequest, RefusalAuthority, RuleRequestShape)
		})
	}
}

// The line a request is carried at is a network rule where the gateway
// requires a shared one (REQUIRE_SHARED_LINE): a payer that shares no PAS
// line with it is refused on routing at every level, nothing sent, and an
// entry left unread beside it (the request's own shape, held) never answers
// first, at structural and strict included.
func TestPAS_TheSharedLineDecidesBeforeAHeldRefusal(t *testing.T) {
	t.Parallel()
	for name, parts := range map[string][]string{
		"the base":                            {pasRowPatient, pasRowClaim, pasRowOrder, pasRowCoverage},
		"beside an unread entry":              {pasRowPatient, pasRowClaim, pasRowOrder, pasRowCoverage, pasRowUnread},
		"an amendment beside an unread entry": {pasRowPatient, `{"resource":{"resourceType":"Claim","patient":{"reference":"Patient/MBR-COVERED"},"related":[{"claim":{"identifier":{"value":"PRIOR-1"}}}]}}`, pasRowOrder, pasRowCoverage, pasRowUnread},
	} {
		body := pasRowBundle(parts...)
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				env := newInProcessExchange(t)
				env.originator.cfg.ConformanceEnforcement = level
				env.originator.cfg.RequireSharedLine = true
				declareRecipientVersions(t, env, []string{"pa.crd@2.0"})
				var got exchangeRecords
				env.originator.cfg.ExchangeObserved = got.observe
				evs := lockedEvents(env)
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/Claim/$submit", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/fhir+json")
				env.originator.ingressRoute(RoutePAS)(rec, req)
				r := got.only(t)
				if rec.Code != http.StatusUnprocessableEntity || r.Rule != RefusalRouting || r.RefusalReason != string(reasonNoSharedLine) || env.routeHitCount() != 0 {
					t.Fatalf("answer %d %s, recorded %q (%q), routed %d: want 422 routing, no shared line, nothing sent", rec.Code, rec.Body.String(), r.Rule, r.RefusalReason, env.routeHitCount())
				}
				if n := len(evs.ofKind("leg.originated")); n != 0 {
					t.Fatalf("%d leg.originated events: nothing is originated", n)
				}
				// Where no refusal is held, the refusal is OriginateLeg's own,
				// as before: its leg.refused event, naming the leg and the
				// payer. Where one is held, routing answers at the ingress,
				// before any leg, as its other routing refusals do.
				refused := evs.ofKind("leg.refused")
				if held := name != "the base" && refusesAt(level, RuleRequestShape); !held {
					if len(refused) != 1 || !strings.HasPrefix(refused[0].LegType, "pas-claim") || refused[0].CorrelationID == "" || refused[0].Route == nil {
						t.Fatalf("leg.refused events %+v: want OriginateLeg's one, for the leg, with its route", refused)
					}
				} else if len(refused) != 0 {
					t.Fatalf("leg.refused events %+v: want none where routing answers at the ingress", refused)
				}
			})
		}
	}
}
