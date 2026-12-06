package engine

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// hubRefusalTable is testdata/hub-refusals.json: every error the Hub's
// POST /route answers, with what the Hub states by structure beside its
// reason. The platform's invariant suite pins each of the Hub's
// writers to a row (test/invariants TestHubStatementsAreTheTable).
type hubRefusalTable struct {
	Rows []hubRefusalRow `json:"rows"`
}

type hubRefusalRow struct {
	Status    int              `json:"status"`
	Reason    string           `json:"reason"`
	Delivered string           `json:"delivered"`
	Stated    hubRefusalStated `json:"stated"`
}

type hubRefusalStated struct {
	Outcome   string `json:"outcome"`
	RefusedBy string `json:"refused_by"`
	Rule      string `json:"rule"`
}

func readHubRefusalTable(t *testing.T) []hubRefusalRow {
	t.Helper()
	b, err := os.ReadFile("testdata/hub-refusals.json")
	if err != nil {
		t.Fatal(err)
	}
	var tab hubRefusalTable
	if err := json.Unmarshal(b, &tab); err != nil {
		t.Fatal(err)
	}
	if len(tab.Rows) == 0 {
		t.Fatal("no rows")
	}
	return tab.Rows
}

// The record a gateway reads from each of the Hub's answers, sent as the Hub
// sends it (its reason with the statement beside it), is what the Hub states.
// So the members the Hub adds change nothing a gateway reads today, and a
// gateway can later read them in place of the reason. A row stating the rule
// a recipient's gateway attested is read with every rule it can attest; a
// relayed fidelity is the one the record reads as other, since it records a
// fidelity refusal with its stage, which the attestation does not carry
// (relayedRule).
func TestHubRefusals_TheRecordReadsEachRow(t *testing.T) {
	for _, attested := range RefusalRules {
		if attested != ExchangeOther {
			recordReadsEachRow(t, attested)
		}
	}
}

func recordReadsEachRow(t *testing.T, attested string) {
	t.Helper()
	const leg = "crd-order-select" // its recipient is a payer's gateway
	for _, row := range readHubRefusalTable(t) {
		body := map[string]string{"error": row.Reason, "outcome": row.Stated.Outcome}
		if row.Stated.RefusedBy != "" {
			body["refused_by"] = row.Stated.RefusedBy
		}
		if row.Stated.Rule == "$attested" {
			body["rule"] = attested
		} else if row.Stated.Rule != "" {
			body["rule"] = row.Stated.Rule
		}
		b, _ := json.Marshal(body)
		e := hubRefusal(row.Status, b, row.Delivered)
		e.leg = leg
		outcome, by, rule := hubRefusalOutcome(e)

		want := row.Stated
		if want.Outcome == ExchangeRefused {
			switch want.RefusedBy {
			case "", "hub":
				want.RefusedBy = RefusedByHub
			case "recipient":
				want.RefusedBy = recipientParty(leg)
			}
			switch want.Rule {
			case "":
				want.Rule = ExchangeOther
			case "$attested":
				want.Rule = attested
				if attested == RefusalFidelity {
					want.Rule = ExchangeOther
				}
			}
		}
		if outcome != want.Outcome || by != want.RefusedBy || rule != want.Rule {
			t.Errorf("%d %q (%s, attested %s): the record reads %s %s/%s, want %s %s/%s", row.Status, row.Reason, row.Delivered, attested,
				outcome, by, rule, want.Outcome, want.RefusedBy, want.Rule)
		}
	}
}

// Every value a row states is one of the record's own closed sets: the Hub
// states nothing a gateway's record could not hold.
func TestHubRefusals_StatementsAreTheRecordsVocabulary(t *testing.T) {
	outcomes := []string{ExchangeRefused, ExchangeUnreachable, ExchangeUpstreamError, ExchangeOther}
	for _, row := range readHubRefusalTable(t) {
		s := row.Stated
		if !slices.Contains(outcomes, s.Outcome) {
			t.Errorf("%q: outcome %q is no leg outcome the Hub states", row.Reason, s.Outcome)
		}
		if s.Outcome != ExchangeRefused && (s.RefusedBy != "" || s.Rule != "") {
			t.Errorf("%q: a %s states who refused or a rule", row.Reason, s.Outcome)
		}
		if s.RefusedBy != "" && s.RefusedBy != "hub" && s.RefusedBy != "recipient" {
			t.Errorf("%q: refused_by %q is neither hub nor recipient", row.Reason, s.RefusedBy)
		}
		if s.Rule != "" && s.Rule != "$attested" && (s.Rule == ExchangeOther || !slices.Contains(RefusalRules, s.Rule)) {
			t.Errorf("%q: rule %q is no closed refusal rule", row.Reason, s.Rule)
		}
		if s.Rule == RefusalFidelity {
			t.Errorf("%q: the Hub makes no edit, so it refuses nothing on fidelity", row.Reason)
		}
	}
}
