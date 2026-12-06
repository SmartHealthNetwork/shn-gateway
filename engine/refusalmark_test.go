package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
)

// refusalText is the text of an error answer this gateway built: an
// OperationOutcome's first issue's diagnostics (a FHIR route), else its
// error member (the CDS Hooks route and every other).
func refusalText(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var doc struct {
		Error        string `json:"error"`
		ResourceType string `json:"resourceType"`
		Issue        []struct {
			Diagnostics string `json:"diagnostics"`
		} `json:"issue"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("answer %d %s is not JSON: %v", rec.Code, rec.Body.String(), err)
	}
	if doc.ResourceType == "OperationOutcome" {
		if len(doc.Issue) == 0 {
			t.Fatalf("answer %d %s: an OperationOutcome with no issue", rec.Code, rec.Body.String())
		}
		return doc.Issue[0].Diagnostics
	}
	return doc.Error
}

// unnamedRefusal is a refusal this test run saw marked a fault because it
// named no rule (unnamedRefusalSeen): its route, status and refusing party,
// the site that declared it (namesNoRule), or none, and its text, which
// helps find an undeclared site.
type unnamedRefusal struct {
	route  string
	status int
	by     string
	site   noRuleSite
	text   string
}

func (u unnamedRefusal) String() string {
	site := string(u.site)
	if site == "" {
		site = "no site declared"
	}
	return fmt.Sprintf("%s %d %s (%s) %q", u.route, u.status, u.by, site, u.text)
}

var unnamedRefusals struct {
	mu   sync.Mutex
	seen map[unnamedRefusal]int
}

func noteUnnamedRefusal(route string, status int, by string, site noRuleSite, v any) {
	if route == "" {
		// Written past every route's recorder: a handler a unit test drives
		// directly. Every mounted route has one (markRefusals).
		return
	}
	u := unnamedRefusal{route: route, status: status, by: by, site: site}
	if m, ok := v.(map[string]string); ok {
		u.text = m["error"]
	} else if m, ok := v.(map[string]any); ok {
		u.text, _ = m["error"].(string)
	}
	unnamedRefusals.mu.Lock()
	defer unnamedRefusals.mu.Unlock()
	if unnamedRefusals.seen == nil {
		unnamedRefusals.seen = map[unnamedRefusal]int{}
	}
	unnamedRefusals.seen[u]++
}

// siteFallbackRow is the fallback's own row's declared site
// (TestRefusalMark_ARefusalThatNamedNoRuleIsMarkedAFaultAndLogged).
const siteFallbackRow noRuleSite = "fallback-row"

// unnamedRefusalsExpected are the sites that write a refusal naming no rule
// by design, each with why. A refusal no site declared (namesNoRule), or one
// a site not listed here declared, fails the run (TestMain): every refusal
// site a row reaches names its rule. A declaration covers one refusal, so a
// second refusal behind a declared one is undeclared.
var unnamedRefusalsExpected = map[noRuleSite]string{
	siteRecipientRefusal: "a recipient's gateway's refusal names no rule the Hub states, until the counterpart's frame carries its mark",
	siteFallbackRow:      "the fallback's own row",
}

// unnamedRefusalExpected reports whether u is a refusal a listed site
// declared.
func unnamedRefusalExpected(u unnamedRefusal) bool {
	_, ok := unnamedRefusalsExpected[u.site]
	return u.site != "" && ok
}

// takeUnnamedRefusals returns, sorted, each unexpected unnamed refusal the
// run saw, with its count.
func takeUnnamedRefusals() []string {
	unnamedRefusals.mu.Lock()
	defer unnamedRefusals.mu.Unlock()
	var out []string
	for u, n := range unnamedRefusals.seen {
		if !unnamedRefusalExpected(u) {
			out = append(out, fmt.Sprintf("  %s (x%d)", u, n))
		}
	}
	sort.Strings(out)
	return out
}

// The marks are the record's closed refusal rules without other, and the
// three that name none: each once, other never.
func TestRefusalMarks_AreTheRulesAndThreeMore(t *testing.T) {
	t.Parallel()
	if slices.Contains(RefusalMarks, ExchangeOther) {
		t.Fatalf("%v holds %q: a refusal that named no rule is marked a fault, never other", RefusalMarks, ExchangeOther)
	}
	want := []string{RefusalMarkParticipantSystem, RefusalMarkUnreachable, RefusalMarkFault}
	for _, r := range RefusalRules {
		if r != ExchangeOther {
			want = append(want, r)
		}
	}
	got := slices.Clone(RefusalMarks)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) || len(slices.Compact(slices.Clone(got))) != len(got) {
		t.Fatalf("marks %v, want %v, each once", got, want)
	}
}

// Each settled outcome's mark: a refusal's rule, the participant's system,
// the next party unreached, and the network's own fault, a refusal that named
// no rule among them, reported unnamed.
func TestRefusalMark_EachSettlement(t *testing.T) {
	t.Parallel()
	for _, rule := range RefusalRules {
		mark, unnamed := refusalMark(settledCall{outcome: ExchangeRefused, rule: rule})
		if rule == ExchangeOther {
			if mark != RefusalMarkFault || !unnamed {
				t.Errorf("refused on other: %q unnamed=%v, want %q unnamed", mark, unnamed, RefusalMarkFault)
			}
			continue
		}
		if mark != rule || unnamed {
			t.Errorf("refused on %s: %q unnamed=%v, want %q", rule, mark, unnamed, rule)
		}
	}
	for s, want := range map[settledCall]string{
		{outcome: ExchangeRefused}:                             RefusalMarkFault,
		{outcome: ExchangeRefused, rule: "not-a-rule"}:         RefusalMarkFault,
		{outcome: ExchangeUpstreamError}:                       RefusalMarkParticipantSystem,
		{outcome: ExchangeUnreachable}:                         RefusalMarkUnreachable,
		{outcome: ExchangeOther}:                               RefusalMarkFault,
		{outcome: ExchangeOther, rule: RefusalConsent}:         RefusalMarkFault,
		{outcome: ExchangeUpstreamError, rule: RefusalRouting}: RefusalMarkParticipantSystem,
	} {
		mark, unnamed := refusalMark(s)
		if mark != want || unnamed != (s.outcome == ExchangeRefused) {
			t.Errorf("%+v: %q unnamed=%v, want %q", s, mark, unnamed, want)
		}
	}
}

// refusalMarkCoding is the code of the refusal coding an OperationOutcome
// answer names first on its first issue, or "".
func refusalMarkCoding(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var o struct {
		Issue []struct {
			Details struct {
				Coding []struct{ System, Code string }
			}
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &o); err != nil || len(o.Issue) == 0 || len(o.Issue[0].Details.Coding) == 0 {
		return ""
	}
	if c := o.Issue[0].Details.Coding[0]; c.System == refusalSystem {
		return c.Code
	}
	return ""
}

// A refusal that named no rule is marked a fault, never left unmarked, and
// logged naming its route, so the site is found and named. Its record stays
// refused on other.
func TestRefusalMark_ARefusalThatNamedNoRuleIsMarkedAFaultAndLogged(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	x := &exchangeRecorder{self: RefusedByProviderGateway}
	x.rec.Route = "fallback-row"
	x.refused(ExchangeOther)
	x.namesNoRule(siteFallbackRow)
	rec := httptest.NewRecorder()
	writeJSON(&fhirOperationWriter{&exchangeWriter{ResponseWriter: rec, x: x}}, http.StatusBadRequest, map[string]string{"error": "a refusal naming no rule"})
	if got := rec.Header().Values(RefusalHeader); len(got) != 1 || got[0] != RefusalMarkFault || refusalMarkCoding(t, rec) != RefusalMarkFault {
		t.Fatalf("answer %v %s, want marked %s by header and coding", got, rec.Body.String(), RefusalMarkFault)
	}
	if s, _, _ := x.settledFor(http.StatusBadRequest); s.outcome != ExchangeRefused || s.rule != ExchangeOther {
		t.Fatalf("settled %+v, want refused on other", s)
	}
	if !strings.Contains(logged.String(), "refusal 400 on route fallback-row by "+RefusedByProviderGateway+" named no rule: marked fault") {
		t.Fatalf("log %q names no route", logged.String())
	}
}

// A site's declaration that its refusal names no rule covers the one refusal
// written after it: a second refusal written behind it is undeclared, and
// fails the run's tally. Not parallel: it reads the tally's hook alone.
func TestRefusalMark_ADeclarationCoversOneRefusalOnly(t *testing.T) {
	log.SetOutput(io.Discard)
	defer log.SetOutput(os.Stderr)
	var seen []unnamedRefusal
	prev := unnamedRefusalSeen
	unnamedRefusalSeen = func(route string, status int, by string, site noRuleSite, _ any) {
		seen = append(seen, unnamedRefusal{route: route, status: status, by: by, site: site})
	}
	defer func() { unnamedRefusalSeen = prev }()

	x := &exchangeRecorder{self: RefusedByProviderGateway}
	x.rec.Route = "declaration-row"
	x.refused(ExchangeOther)
	x.namesNoRule(siteFallbackRow)
	for range 2 {
		writeJSON(&exchangeWriter{ResponseWriter: httptest.NewRecorder(), x: x}, http.StatusBadRequest, map[string]string{"error": "a refusal naming no rule"})
	}
	if len(seen) != 2 {
		t.Fatalf("seen %v, want both refusals", seen)
	}
	if !unnamedRefusalExpected(seen[0]) {
		t.Errorf("the declared refusal %v is not expected", seen[0])
	}
	if seen[1].site != "" || unnamedRefusalExpected(seen[1]) {
		t.Errorf("the refusal behind it %v is expected, want it undeclared", seen[1])
	}
	// A site no entry lists is not expected either.
	if unnamedRefusalExpected(unnamedRefusal{route: "r", status: 400, by: RefusedByProviderGateway, site: "unlisted"}) {
		t.Error("an unlisted site's refusal is expected")
	}
}
