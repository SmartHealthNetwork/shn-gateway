//go:build !shn_coreonly

package engine

// The issuer record's shape row. It reads the record's types by reflection,
// so it lives apart from the issuer rows that import the relay package
// (test/invariants: relay payloads are sealed from reflection).

import (
	"reflect"
	"testing"
)

// The record holds the canonical, its version, the payer and the line, and
// nothing else: never the questionnaire's content, never a patient value. The
// types pin the shape; the row reads a package whose Questionnaire carries
// items, a patient and an identifier, and finds none of it stored.
func TestDTRIssuerRecord_HoldsOnlyTheCanonicalPayerAndLine(t *testing.T) {
	fields := func(v any) []string {
		var out []string
		ty := reflect.TypeOf(v)
		for i := range ty.NumField() {
			f := ty.Field(i)
			out = append(out, f.Name+" "+f.Type.String())
		}
		return out
	}
	for name, row := range map[string]struct {
		got  []string
		want []string
	}{
		"key":    {fields(DTRIssuerKey{}), []string{"URL string", "Version string"}},
		"record": {fields(DTRIssuerRecord{}), []string{"Payer string", "Line string"}},
		"row":    {fields(dtrIssuerRow{}), []string{"rec engine.DTRIssuerRecord", "conflicted bool", "changed time.Time"}},
	} {
		if !reflect.DeepEqual(row.got, row.want) {
			t.Errorf("the %s holds %v, pinned as %v: the record holds the canonical, its version, the payer and the line only", name, row.got, row.want)
		}
	}

	env := newInProcessExchange(t)
	g := env.originator
	answer := packageOf(`{"resourceType":"Questionnaire","url":"` + issuerQ + `","version":"3","status":"active",` +
		`"item":[{"linkId":"sat","text":"Resting oxygen saturation","type":"decimal"}],` +
		`"subjectType":["Patient"],"identifier":[{"value":"member-0042"}]}`)
	g.recordDTRIssuers(answer, "payer-a", "2.2")
	st, ok := g.dtrIssuers()
	if !ok {
		t.Fatal("no record")
	}
	mem := st.(*MemDTRIssuers)
	if len(mem.rows) != 1 {
		t.Fatalf("%d rows, want the one canonical", len(mem.rows))
	}
	for k, row := range mem.rows {
		if k != (DTRIssuerKey{URL: issuerQ, Version: "3"}) || row.rec != (DTRIssuerRecord{Payer: "payer-a", Line: "2.2"}) {
			t.Fatalf("stored %+v → %+v, want the canonical, its version, the payer and the line only", k, row.rec)
		}
	}
}
