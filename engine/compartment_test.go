package engine

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

const fenceBase = "https://sor.example/fhir/TENANT-A"

// testFence binds patient "p1" on the system of record, known to the network
// as member MBR-1.
func testFence() patientFence {
	return newPatientFence("urn:shn:member", "MBR-1", []string{fenceBase}, "p1", "MBR-1")
}

func TestPatientFence_Allows(t *testing.T) {
	cases := map[string]string{
		// The four compartment rows whose other paths name non-Patient
		// targets: only the Patient reference counts.
		"observation with practitioner performer": `{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p1"},"performer":[{"reference":"Practitioner/dr"},{"reference":"Organization/lab"}]}`,
		"coverage with organization payor":        `{"resourceType":"Coverage","id":"c","beneficiary":{"reference":"Patient/p1"},"payor":[{"reference":"Organization/payer"}],"subscriber":{"reference":"RelatedPerson/rp"}}`,
		"condition with practitioner asserter":    `{"resourceType":"Condition","id":"c","subject":{"reference":"Patient/p1"},"asserter":{"reference":"Practitioner/dr"}}`,
		"documentreference with org author":       `{"resourceType":"DocumentReference","id":"d","subject":{"reference":"Patient/p1"},"author":[{"reference":"Organization/o"},{"display":"Dr Who"}]}`,
		// Only the binding path must name the bound patient: other Patient
		// references are only references.
		"dependent coverage":             `{"resourceType":"Coverage","id":"c","beneficiary":{"reference":"Patient/p1"},"subscriber":{"reference":"Patient/parent"},"policyHolder":{"reference":"Patient/parent"},"payor":[{"reference":"Organization/payer"}]}`,
		"claim payee is another patient": `{"resourceType":"Claim","id":"cl","patient":{"reference":"Patient/p1"},"payee":{"type":{"text":"subscriber"},"party":{"reference":"Patient/parent"}}}`,
		"performer is another patient":   `{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p1"},"performer":[{"reference":"Patient/p2"}]}`,
		"untyped foreign performer":      `{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p1"},"performer":[{"identifier":{"system":"http://hl7.org/fhir/sid/us-npi","value":"1"}}]}`,
		"unresolvable non-binding ref":   `{"resourceType":"Coverage","id":"c","beneficiary":{"reference":"Patient/p1"},"subscriber":{"reference":"urn:uuid:55555555-5555-5555-5555-555555555555"}}`,
		"questionnaire response":         `{"resourceType":"QuestionnaireResponse","id":"q","status":"completed","subject":{"reference":"Patient/p1"},"author":{"reference":"Patient/parent"}}`,
		// Provenance bound through its targets.
		"provenance of a bound coverage": `{"resourceType":"Bundle","type":"collection","entry":[` +
			`{"fullUrl":"` + fenceBase + `/Coverage/c","resource":{"resourceType":"Coverage","id":"c","beneficiary":{"reference":"Patient/p1"}}},` +
			`{"resource":{"resourceType":"Provenance","id":"pv","target":[{"reference":"Coverage/c"},{"reference":"` + fenceBase + `/Coverage/c"}],"agent":[{"who":{"reference":"Practitioner/dr"}}]}}]}`,
		"provenance of a contained record": `{"resourceType":"Provenance","id":"pv","contained":[{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p1"}}],"target":[{"reference":"#o"}]}`,
		"provenance of the patient":        `{"resourceType":"Provenance","id":"pv","target":[{"reference":"Patient/p1"}]}`,
		"provenance of a provenance": `{"resourceType":"Bundle","type":"collection","entry":[` +
			`{"resource":{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p1"}}},` +
			`{"resource":{"resourceType":"Provenance","id":"a","target":[{"reference":"Observation/o"}]}},` +
			`{"resource":{"resourceType":"Provenance","id":"b","target":[{"reference":"Provenance/a/_history/1"}]}}]}`,
		// Reference forms.
		"member id reference":           `{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/MBR-1"}}`,
		"versioned reference":           `{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p1/_history/3"}}`,
		"absolute on the base":          `{"resourceType":"Observation","id":"o","subject":{"reference":"` + fenceBase + `/Patient/p1"}}`,
		"typed reference":               `{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p1","type":"Patient"}}`,
		"member identifier":             `{"resourceType":"Observation","id":"o","subject":{"type":"Patient","identifier":{"system":"urn:shn:member","value":"MBR-1"}}}`,
		"member identifier, no type":    `{"resourceType":"Observation","id":"o","subject":{"identifier":{"system":"urn:shn:member","value":"MBR-1"}}}`,
		"non-patient logical":           `{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p1"},"performer":[{"type":"Practitioner","identifier":{"system":"http://hl7.org/fhir/sid/us-npi","value":"1"}}]}`,
		"contained patient":             `{"resourceType":"Coverage","id":"c","contained":[{"resourceType":"Patient","id":"pat","identifier":[{"system":"urn:shn:member","value":"MBR-1"}]}],"beneficiary":{"reference":"#pat"}}`,
		"sibling contained patient":     `{"resourceType":"Claim","id":"cl","contained":[{"resourceType":"Patient","id":"pat","identifier":[{"system":"urn:shn:member","value":"MBR-1"}]},{"resourceType":"Coverage","id":"cov","beneficiary":{"reference":"#pat"}}],"patient":{"reference":"#pat"}}`,
		"contained points at container": `{"resourceType":"Patient","id":"p1","contained":[{"resourceType":"Observation","id":"o","subject":{"reference":"#"}}]}`,
		"contained practitioner":        `{"resourceType":"Observation","id":"o","contained":[{"resourceType":"Practitioner","id":"dr"}],"subject":{"reference":"Patient/p1"},"performer":[{"reference":"#dr"}]}`,
		"other server practitioner":     `{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p1"},"performer":[{"reference":"https://elsewhere.example/fhir/Practitioner/9"}]}`,
		"patient by id":                 `{"resourceType":"Patient","id":"p1"}`,
		"patient by member identifier":  `{"resourceType":"Patient","id":"ehr-77","identifier":[{"system":"urn:other","value":"x"},{"system":"urn:shn:member","value":"MBR-1"}]}`,
		"non-compartment resource":      `{"resourceType":"Organization","id":"o","partOf":{"reference":"Patient/other"}}`,
		"appointment actor array":       `{"resourceType":"Appointment","id":"a","participant":[{"actor":{"reference":"Practitioner/dr"}},{"actor":{"reference":"Patient/p1"}}]}`,
		"null prefetch value":           `null`,
		"searchset": `{"resourceType":"Bundle","type":"searchset","entry":[` +
			`{"fullUrl":"urn:uuid:11111111-1111-1111-1111-111111111111","resource":{"resourceType":"Patient","id":"p1"}},` +
			`{"resource":{"resourceType":"Observation","id":"o","subject":{"reference":"urn:uuid:11111111-1111-1111-1111-111111111111"}}},` +
			`{"fullUrl":"` + fenceBase + `/Patient/p1","resource":{"resourceType":"Patient","id":"p1"}},` +
			`{"resource":{"resourceType":"Condition","id":"c","subject":{"reference":"` + fenceBase + `/Patient/p1"}}},` +
			`{"resource":{"resourceType":"OperationOutcome","issue":[]},"search":{"mode":"outcome"}}]}`,
		"empty searchset": `{"resourceType":"Bundle","type":"searchset"}`,
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			if err := testFence().check([]byte(value)); err != nil {
				t.Fatalf("refused: %v", err)
			}
		})
	}
}

func TestPatientFence_Refuses(t *testing.T) {
	cases := map[string]string{
		// The same four rows about another patient.
		"observation, other patient":       `{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p2"},"performer":[{"reference":"Practitioner/dr"}]}`,
		"coverage, other patient":          `{"resourceType":"Coverage","id":"c","beneficiary":{"reference":"Patient/p2"},"payor":[{"reference":"Organization/payer"}]}`,
		"condition, other patient":         `{"resourceType":"Condition","id":"c","subject":{"reference":"Patient/p2"},"asserter":{"reference":"Practitioner/dr"}}`,
		"documentreference, other patient": `{"resourceType":"DocumentReference","id":"d","subject":{"reference":"Patient/p2"},"author":[{"reference":"Organization/o"}]}`,
		// The binding reference must be the bound patient, and no other
		// person's Patient resource may be carried.
		"dependent coverage, other beneficiary": `{"resourceType":"Coverage","id":"c","beneficiary":{"reference":"Patient/parent"},"subscriber":{"reference":"Patient/p1"}}`,
		"claim for another patient":             `{"resourceType":"Claim","id":"cl","patient":{"reference":"Patient/p2"},"payee":{"party":{"reference":"Patient/p1"}}}`,
		"questionnaire response, other subject": `{"resourceType":"QuestionnaireResponse","id":"q","status":"completed","subject":{"reference":"Patient/p2"},"author":{"reference":"Patient/p1"}}`,
		"sibling parent patient": `{"resourceType":"Bundle","type":"searchset","entry":[` +
			`{"resource":{"resourceType":"Coverage","id":"c","beneficiary":{"reference":"Patient/p1"},"subscriber":{"reference":"urn:uuid:66666666-6666-6666-6666-666666666666"}}},` +
			`{"fullUrl":"urn:uuid:66666666-6666-6666-6666-666666666666","resource":{"resourceType":"Patient","id":"parent","identifier":[{"system":"urn:shn:member","value":"MBR-2"}]}}]}`,
		// A Coverage's party is carried only when its subscriber or
		// policyHolder alone references it (TestPatientFence_CoverageParty).
		"contained parent patient referenced elsewhere": `{"resourceType":"Coverage","id":"c","contained":[{"resourceType":"Patient","id":"parent"}],"beneficiary":{"reference":"Patient/p1"},"subscriber":{"reference":"#parent"},"payor":[{"reference":"#parent"}]}`,
		// A Provenance is bound through its targets, each resolved in the
		// same document and itself fenced.
		"provenance, unresolvable target": `{"resourceType":"Provenance","id":"pv","target":[{"reference":"Observation/o"}],"recorded":"2026-09-17T00:00:00Z","agent":[{"who":{"reference":"Practitioner/dr"}}]}`,
		"provenance, other patient's record": `{"resourceType":"Bundle","type":"collection","entry":[` +
			`{"fullUrl":"urn:uuid:77777777-7777-7777-7777-777777777777","resource":{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p2"}}},` +
			`{"resource":{"resourceType":"Provenance","id":"pv","target":[{"reference":"urn:uuid:77777777-7777-7777-7777-777777777777"}],"agent":[{"who":{"reference":"Practitioner/dr"}}]}}]}`,
		"provenance, one failing target": `{"resourceType":"Bundle","type":"collection","entry":[` +
			`{"resource":{"resourceType":"Coverage","id":"c","beneficiary":{"reference":"Patient/p1"}}},` +
			`{"resource":{"resourceType":"Provenance","id":"pv","target":[{"reference":"Coverage/c"},{"reference":"Observation/missing"}],"agent":[{"who":{"reference":"Practitioner/dr"}}]}}]}`,
		"provenance, other patient":   `{"resourceType":"Provenance","id":"pv","target":[{"reference":"Patient/p2"}]}`,
		"provenance, no target":       `{"resourceType":"Provenance","id":"pv","agent":[{"who":{"reference":"Practitioner/dr"}}]}`,
		"provenance, identifier only": `{"resourceType":"Provenance","id":"pv","target":[{"type":"Observation","identifier":{"system":"urn:x","value":"1"}}]}`,
		"provenance, circular": `{"resourceType":"Bundle","type":"collection","entry":[` +
			`{"resource":{"resourceType":"Provenance","id":"a","target":[{"reference":"Provenance/b"}]}},` +
			`{"resource":{"resourceType":"Provenance","id":"b","target":[{"reference":"Provenance/a"}]}}]}`,
		"unresolvable binding ref":            `{"resourceType":"Coverage","id":"c","beneficiary":{"reference":"urn:uuid:55555555-5555-5555-5555-555555555555"}}`,
		"appointment second actor":            `{"resourceType":"Appointment","id":"a","participant":[{"actor":{"reference":"Patient/p1"}},{"actor":{"reference":"Patient/p2"}}]}`,
		"no patient reference":                `{"resourceType":"Observation","id":"o","subject":{"reference":"Group/g"},"performer":[{"reference":"Practitioner/dr"}]}`,
		"no subject at all":                   `{"resourceType":"Condition","id":"c","asserter":{"reference":"Practitioner/dr"}}`,
		"display-only subject":                `{"resourceType":"Condition","id":"c","subject":{"display":"Jane"}}`,
		"contained patient mismatch":          `{"resourceType":"Coverage","id":"c","contained":[{"resourceType":"Patient","id":"pat","identifier":[{"system":"urn:shn:member","value":"MBR-2"}]}],"beneficiary":{"reference":"#pat"}}`,
		"contained patient, id only":          `{"resourceType":"Coverage","id":"c","contained":[{"resourceType":"Patient","id":"p1"}],"beneficiary":{"reference":"#p1"}}`,
		"unreferenced contained other":        `{"resourceType":"Observation","id":"o","contained":[{"resourceType":"Patient","id":"x","identifier":[{"system":"urn:shn:member","value":"MBR-2"}]}],"subject":{"reference":"Patient/p1"}}`,
		"contained observation other":         `{"resourceType":"DiagnosticReport","id":"r","contained":[{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p2"}}],"subject":{"reference":"Patient/p1"}}`,
		"sibling contained other":             `{"resourceType":"Claim","id":"cl","contained":[{"resourceType":"Patient","id":"pat","identifier":[{"system":"urn:shn:member","value":"MBR-2"}]},{"resourceType":"Coverage","id":"cov","beneficiary":{"reference":"#pat"}}],"patient":{"reference":"Patient/p1"}}`,
		"contained points at other container": `{"resourceType":"Patient","id":"p2","contained":[{"resourceType":"Observation","id":"o","subject":{"reference":"#"}}]}`,
		"nested contained":                    `{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p1"},"contained":[{"resourceType":"Observation","id":"i","subject":{"reference":"Patient/p1"},"contained":[]}]}`,
		"unresolvable contained":              `{"resourceType":"Coverage","id":"c","beneficiary":{"reference":"#missing"}}`,
		"unresolvable urn":                    `{"resourceType":"Observation","id":"o","subject":{"reference":"urn:uuid:22222222-2222-2222-2222-222222222222"}}`,
		"other server patient":                `{"resourceType":"Observation","id":"o","subject":{"reference":"https://elsewhere.example/fhir/Patient/p1"}}`,
		"base prefix only":                    `{"resourceType":"Observation","id":"o","subject":{"reference":"` + fenceBase + `X/Patient/p1"}}`,
		"absolute, other patient":             `{"resourceType":"Observation","id":"o","subject":{"reference":"` + fenceBase + `/Patient/p2"}}`,
		"absolute, unparseable":               `{"resourceType":"Observation","id":"o","subject":{"reference":"https://elsewhere.example/"}}`,
		"bare type":                           `{"resourceType":"Observation","id":"o","subject":{"reference":"Patient"}}`,
		"query reference":                     `{"resourceType":"Observation","id":"o","subject":{"reference":"Patient?identifier=x"}}`,
		"reference not a string":              `{"resourceType":"Observation","id":"o","subject":{"reference":7}}`,
		"reference not an object":             `{"resourceType":"Observation","id":"o","subject":"Patient/p1"}`,
		"type contradicts reference":          `{"resourceType":"Observation","id":"o","subject":{"reference":"Group/p1","type":"Patient"},"performer":[{"reference":"Patient/p1"}]}`,
		"identifier of other member":          `{"resourceType":"Observation","id":"o","subject":{"type":"Patient","identifier":{"system":"urn:shn:member","value":"MBR-2"}}}`,
		"patient identifier, no member":       `{"resourceType":"Observation","id":"o","subject":{"type":"Patient","identifier":{"system":"urn:mrn","value":"1"}}}`,
		"patient, other id":                   `{"resourceType":"Patient","id":"p2"}`,
		"patient, other member":               `{"resourceType":"Patient","id":"p1","identifier":[{"system":"urn:shn:member","value":"MBR-2"}]}`,
		"patient without id":                  `{"resourceType":"Patient"}`,
		"unknown resource type":               `{"resourceType":"Widget","id":"w","subject":{"reference":"Patient/p1"}}`,
		"no resource type":                    `{"id":"w","subject":{"reference":"Patient/p1"}}`,
		"not an object":                       `[{"resourceType":"Patient","id":"p1"}]`,
		"not JSON":                            `{`,
		"duplicate key":                       `{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p1"},"subject":{"reference":"Patient/p2"}}`,
		"one bad entry": `{"resourceType":"Bundle","type":"searchset","entry":[` +
			`{"resource":{"resourceType":"Observation","id":"o1","subject":{"reference":"Patient/p1"}}},` +
			`{"resource":{"resourceType":"Observation","id":"o2","subject":{"reference":"Patient/p2"}}}]}`,
		"urn resolves to other patient": `{"resourceType":"Bundle","type":"searchset","entry":[` +
			`{"fullUrl":"urn:uuid:33333333-3333-3333-3333-333333333333","resource":{"resourceType":"Patient","id":"p2"}},` +
			`{"resource":{"resourceType":"Observation","id":"o","subject":{"reference":"urn:uuid:33333333-3333-3333-3333-333333333333"}}}]}`,
		"urn resolves to non-patient": `{"resourceType":"Bundle","type":"searchset","entry":[` +
			`{"fullUrl":"urn:uuid:44444444-4444-4444-4444-444444444444","resource":{"resourceType":"Group","id":"g"}},` +
			`{"resource":{"resourceType":"Observation","id":"o","subject":{"reference":"urn:uuid:44444444-4444-4444-4444-444444444444"}}}]}`,
		"nested bundle": `{"resourceType":"Bundle","type":"searchset","entry":[{"resource":{"resourceType":"Bundle","type":"collection","entry":[` +
			`{"resource":{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p2"}}}]}}]}`,
		"entry without resource": `{"resourceType":"Bundle","type":"searchset","entry":[{"fullUrl":"x"}]}`,
		"entries not an array":   `{"resourceType":"Bundle","type":"searchset","entry":{}}`,
		"patient in bundle":      `{"resourceType":"Bundle","type":"searchset","entry":[{"resource":{"resourceType":"Patient","id":"p2"}}]}`,
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			err := testFence().check([]byte(value))
			var ce *CompartmentError
			if !errors.As(err, &ce) {
				t.Fatalf("not refused as a compartment error: %v", err)
			}
			if strings.Contains(err.Error(), "p2") || strings.Contains(err.Error(), "MBR-2") {
				t.Fatalf("error names a patient: %v", err)
			}
		})
	}
}

// The fence reads the generated table: every compartment type is refused
// when its binding reference names another patient.
func TestPatientFence_EveryCompartmentType(t *testing.T) {
	for rt, paths := range patientBindingPaths {
		if len(paths) == 0 || rt == "Patient" || rt == "Provenance" {
			continue
		}
		for _, path := range paths {
			good := resourceWithRef(rt, path, "Patient/p1")
			if err := testFence().check(good); err != nil {
				t.Errorf("%s.%s bound patient refused: %v", rt, path, err)
			}
			bad := resourceWithRef(rt, path, "Patient/p2")
			if err := testFence().check(bad); err == nil {
				t.Errorf("%s.%s other patient allowed", rt, path)
			}
		}
	}
}

// resourceWithRef builds {"resourceType":rt, <path>: {"reference":ref}}, as
// an array at every level (the fence walks both shapes).
func resourceWithRef(rt, path, ref string) []byte {
	v := `{"reference":"` + ref + `"}`
	segs := strings.Split(path, ".")
	for i := len(segs) - 1; i >= 1; i-- {
		v = `[{"` + segs[i] + `":` + v + `}]`
	}
	return []byte(`{"resourceType":"` + rt + `","id":"x","` + segs[0] + `":` + v + `}`)
}

// provenanceLayers builds a Bundle of layers×width Provenances in which each
// Provenance targets every resource of the next layer, and the last layer is
// width Observations about the bound patient.
func provenanceLayers(layers, width int) []byte {
	var entries []string
	for w := 0; w < width; w++ {
		entries = append(entries, fmt.Sprintf(`{"resource":{"resourceType":"Observation","id":"o%d","subject":{"reference":"Patient/p1"}}}`, w))
	}
	for l := layers - 1; l >= 0; l-- {
		for w := 0; w < width; w++ {
			var targets []string
			for x := 0; x < width; x++ {
				if l == layers-1 {
					targets = append(targets, fmt.Sprintf(`{"reference":"Observation/o%d"}`, x))
				} else {
					targets = append(targets, fmt.Sprintf(`{"reference":"Provenance/l%d-%d"}`, l+1, x))
				}
			}
			entries = append([]string{fmt.Sprintf(`{"resource":{"resourceType":"Provenance","id":"l%d-%d","target":[%s]}}`, l, w, strings.Join(targets, ","))}, entries...)
		}
	}
	return []byte(`{"resourceType":"Bundle","type":"collection","entry":[` + strings.Join(entries, ",") + `]}`)
}

// Provenance targets are resolved once per document: a wide, deep acyclic
// graph costs one resolution per reference, and a document that needs more
// resolutions than the fence allows is refused.
func TestPatientFence_ProvenanceFanOutBounded(t *testing.T) {
	resolutions, err := testFence().checkCounting(provenanceLayers(16, 8))
	if err != nil {
		t.Fatalf("a bounded acyclic graph was refused: %v", err)
	}
	if want := 16 * 8 * 8; resolutions != want {
		t.Fatalf("resolutions = %d, want %d (one per reference)", resolutions, want)
	}
	width := 1
	for width*width <= maxFenceResolutions {
		width++
	}
	resolutions, err = testFence().checkCounting(provenanceLayers(1, width))
	var ce *CompartmentError
	if !errors.As(err, &ce) || resolutions > maxFenceResolutions+1 {
		t.Fatalf("a document over the resolution bound: err=%v resolutions=%d", err, resolutions)
	}
	// A cycle is refused wherever the check starts.
	for _, order := range []string{"ab", "ba"} {
		a := `{"resource":{"resourceType":"Provenance","id":"a","target":[{"reference":"Provenance/b"}]}}`
		b := `{"resource":{"resourceType":"Provenance","id":"b","target":[{"reference":"Provenance/a"}]}}`
		first, second := a, b
		if order == "ba" {
			first, second = b, a
		}
		if err := testFence().check([]byte(`{"resourceType":"Bundle","type":"collection","entry":[` + first + `,` + second + `]}`)); err == nil {
			t.Fatalf("cycle (%s) accepted", order)
		}
	}
}

// The member a check marks resources with cannot come from a document: its
// key is not UTF-8, which the strict decoding refuses.
func TestPatientFence_MarkKeyNotForgeable(t *testing.T) {
	doc := []byte(`{"resourceType":"Observation","` + fenceMarkKey + `":0,"subject":{"reference":"Patient/p1"}}`)
	var ce *CompartmentError
	if err := testFence().check(doc); !errors.As(err, &ce) {
		t.Fatalf("a document carrying the mark key was accepted: %v", err)
	}
}

// A prefetch value never carries a Binary: opaque content the fence cannot
// read for the patient. It is refused wherever it appears; the records fence
// is unchanged.
func TestPatientFence_PrefetchRefusesBinary(t *testing.T) {
	binary := `{"resourceType":"Binary","id":"b1","contentType":"application/pdf","data":"JVBERi0="}`
	for name, value := range map[string]string{
		"top level":     binary,
		"bundle entry":  `{"resourceType":"Bundle","type":"searchset","entry":[{"resource":{"resourceType":"Observation","id":"o1","subject":{"reference":"Patient/p1"}}},{"resource":` + binary + `}]}`,
		"nested bundle": `{"resourceType":"Bundle","type":"collection","entry":[{"resource":{"resourceType":"Bundle","type":"collection","entry":[{"resource":` + binary + `}]}}]}`,
		"contained":     `{"resourceType":"Observation","id":"o1","subject":{"reference":"Patient/p1"},"contained":[` + binary + `]}`,
	} {
		t.Run(name, func(t *testing.T) {
			err := testFence().forPrefetch().check([]byte(value))
			var ce *CompartmentError
			if !errors.As(err, &ce) || ce.ResourceType != "Binary" || ce.Reason != opaqueContentReason {
				t.Fatalf("got %v, want the Binary refused", err)
			}
			if err := testFence().check([]byte(value)); err != nil {
				t.Fatalf("records fence: %v", err)
			}
		})
	}
}

// depCoverage is a dependent's Coverage for the bound patient p1 whose parent
// is a contained Patient carrying only an MRN, referenced from the slots
// named (subscriber, policyHolder), plus any further members.
func depCoverage(slots []string, extra string) string {
	c := `{"resourceType":"Coverage","id":"c","contained":[{"resourceType":"Patient","id":"parent","identifier":[{"system":"urn:oid:1.2.3.4.5","value":"MRN-9"}],"name":[{"family":"Parent"}]}],` +
		`"beneficiary":{"reference":"Patient/p1"},"relationship":{"coding":[{"code":"child"}]},"payor":[{"reference":"Organization/payer"}]`
	for _, s := range slots {
		c += `,"` + s + `":{"reference":"#parent"}`
	}
	return c + extra + `}`
}

// A Coverage's party, a contained Patient that only the Coverage's
// subscriber or policyHolder references (by the slot's own reference),
// whatever identifiers it carries, is carried as part of the Coverage: its
// identity is not checked, but it is fenced as any contained resource
// otherwise is. The beneficiary still binds the Coverage, and a contained
// RelatedPerson is bound by its own patient reference.
func TestPatientFence_CoverageParty(t *testing.T) {
	allows := map[string]string{
		"subscriber only":   depCoverage([]string{"subscriber"}, ""),
		"policyHolder only": depCoverage([]string{"policyHolder"}, ""),
		"both slots":        depCoverage([]string{"subscriber", "policyHolder"}, ""),
		"in a searchset":    `{"resourceType":"Bundle","type":"searchset","entry":[{"resource":` + depCoverage([]string{"subscriber", "policyHolder"}, "") + `}]}`,
		// A contained parent with no identifier at all, the subscriber's.
		// The parent's own member identifier does not make it the patient.
		"a parent carrying another member's identifier": strings.Replace(depCoverage([]string{"subscriber"}, ""), `{"system":"urn:oid:1.2.3.4.5","value":"MRN-9"}`, `{"system":"urn:shn:member","value":"MBR-2"}`, 1),
		"a parent with no identifier":                   `{"resourceType":"Coverage","id":"c","contained":[{"resourceType":"Patient","id":"parent"}],"beneficiary":{"reference":"Patient/p1"},"subscriber":{"reference":"#parent"}}`,
		// A parent RelatedPerson is bound by its own patient reference.
		"a RelatedPerson naming the dependent": `{"resourceType":"Coverage","id":"c","contained":[{"resourceType":"RelatedPerson","id":"parent","patient":{"reference":"Patient/p1"}}],"beneficiary":{"reference":"Patient/p1"},"subscriber":{"reference":"#parent"}}`,
		"a contained beneficiary beside it": strings.Replace(strings.Replace(depCoverage([]string{"subscriber"}, ""),
			`"contained":[`, `"contained":[{"resourceType":"Patient","id":"me","identifier":[{"system":"urn:shn:member","value":"MBR-1"}]},`, 1),
			`"beneficiary":{"reference":"Patient/p1"}`, `"beneficiary":{"reference":"#me"}`, 1),
	}
	for name, value := range allows {
		t.Run("allows/"+name, func(t *testing.T) {
			if err := testFence().forPrefetch().check([]byte(value)); err != nil {
				t.Fatalf("refused: %v", err)
			}
		})
	}
	refuses := map[string]string{
		"also the payor":        depCoverage([]string{"subscriber"}, `,"insurer":{"reference":"#parent"}`),
		"also in payor's list":  strings.Replace(depCoverage([]string{"subscriber"}, ""), `"payor":[{"reference":"Organization/payer"}]`, `"payor":[{"reference":"#parent"}]`, 1),
		"also the beneficiary":  strings.Replace(depCoverage([]string{"subscriber"}, ""), `"beneficiary":{"reference":"Patient/p1"}`, `"beneficiary":{"reference":"#parent"}`, 1),
		"also in an extension":  depCoverage([]string{"subscriber"}, `,"extension":[{"url":"http://example.org/x","valueReference":{"reference":"#parent"}}]`),
		"no slot references it": depCoverage(nil, ""),
		// Another contained resource naming the parent, even where it binds
		// nothing (an Observation's performer), makes it no party only.
		"another contained refers":       strings.Replace(depCoverage([]string{"subscriber"}, ""), `"name":[{"family":"Parent"}]}]`, `"name":[{"family":"Parent"}]},{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p1"},"performer":[{"reference":"#parent"}]}]`, 1),
		"beneficiary unbound":            strings.Replace(depCoverage([]string{"subscriber"}, ""), `"beneficiary":{"reference":"Patient/p1"}`, `"beneficiary":{"display":"Child"}`, 1),
		"beneficiary another":            strings.Replace(depCoverage([]string{"subscriber"}, ""), `"beneficiary":{"reference":"Patient/p1"}`, `"beneficiary":{"reference":"Patient/p2"}`, 1),
		"a standalone parent entry":      `{"resourceType":"Bundle","type":"collection","entry":[{"resource":{"resourceType":"Coverage","id":"c","beneficiary":{"reference":"Patient/p1"},"subscriber":{"reference":"Patient/parent"}}},{"resource":{"resourceType":"Patient","id":"parent","identifier":[{"system":"urn:oid:1.2.3.4.5","value":"MRN-9"}]}}]}`,
		"a RelatedPerson naming another": `{"resourceType":"Coverage","id":"c","contained":[{"resourceType":"RelatedPerson","id":"parent","patient":{"reference":"Patient/p2"}}],"beneficiary":{"reference":"Patient/p1"},"subscriber":{"reference":"#parent"}}`,
		// Only a Coverage has a party: a member named like its slots on
		// another resource is no slot.
		"a slot-named member elsewhere": `{"resourceType":"Claim","id":"cl","contained":[{"resourceType":"Patient","id":"parent","identifier":[{"system":"urn:oid:1.2.3.4.5","value":"MRN-9"}]}],"patient":{"reference":"Patient/p1"},"subscriber":{"reference":"#parent"}}`,
		// The party is still fenced as a contained resource: it contains
		// nothing (no Binary, no other patient's record), and its identifiers
		// are a list.
		"a party containing a Binary":                 strings.Replace(depCoverage([]string{"subscriber"}, ""), `"name":[{"family":"Parent"}]}`, `"name":[{"family":"Parent"}],"contained":[{"resourceType":"Binary","id":"b","contentType":"application/pdf","data":"AA=="}]}`, 1),
		"a party containing another patient's record": strings.Replace(depCoverage([]string{"subscriber"}, ""), `"name":[{"family":"Parent"}]}`, `"name":[{"family":"Parent"}],"contained":[{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p2"}}]}`, 1),
		"a party whose identifier is not a list":      strings.Replace(depCoverage([]string{"subscriber"}, ""), `"identifier":[{"system":"urn:oid:1.2.3.4.5","value":"MRN-9"}]`, `"identifier":"junk"`, 1),
		// Only the slot's own reference names a party: one deeper in the
		// slot (an extension) is elsewhere.
		"further patients named inside the slot": `{"resourceType":"Coverage","id":"c","contained":[{"resourceType":"Patient","id":"a"},{"resourceType":"Patient","id":"b","identifier":[{"system":"urn:shn:member","value":"MBR-2"}]}],"beneficiary":{"reference":"Patient/p1"},"subscriber":{"reference":"#a","extension":[{"url":"http://x","valueReference":{"reference":"#b"}}]}}`,
		"the party also named inside its slot":   `{"resourceType":"Coverage","id":"c","contained":[{"resourceType":"Patient","id":"a"}],"beneficiary":{"reference":"Patient/p1"},"subscriber":{"reference":"#a","extension":[{"url":"http://x","valueReference":{"reference":"#a"}}]}}`,
		"not a Coverage":                         `{"resourceType":"Claim","id":"cl","contained":[{"resourceType":"Patient","id":"parent","identifier":[{"system":"urn:oid:1.2.3.4.5","value":"MRN-9"}]}],"patient":{"reference":"Patient/p1"},"payee":{"party":{"reference":"#parent"}}}`,
		"a non-Patient in the slot":              strings.Replace(depCoverage([]string{"subscriber"}, ""), `"resourceType":"Patient","id":"parent"`, `"resourceType":"Observation","id":"parent"`, 1),
	}
	for name, value := range refuses {
		t.Run("refuses/"+name, func(t *testing.T) {
			if err := testFence().forPrefetch().check([]byte(value)); err == nil {
				t.Fatal("allowed")
			}
		})
	}
	// The beneficiary naming another patient is the Coverage's own refusal,
	// the one the routing read answers 502 for, whatever the party.
	var ce *CompartmentError
	err := testFence().check([]byte(strings.Replace(depCoverage([]string{"subscriber", "policyHolder"}, ""), `"beneficiary":{"reference":"Patient/p1"}`, `"beneficiary":{"reference":"Patient/p2"}`, 1)))
	if !errors.As(err, &ce) || ce.ResourceType != "Coverage" || ce.Reason != fenceAnotherPatientReference {
		t.Fatalf("beneficiary naming another patient: %v", err)
	}
}

// entrySearchset is a Coverage searchset from the member's system of record
// carrying, as entries of their own, the member's Patient and the parent the
// Coverage's subscriber names; extra entries are appended.
func entrySearchset(extra ...string) string {
	b := `{"resourceType":"Bundle","type":"searchset","entry":[` +
		`{"fullUrl":"` + fenceBase + `/Coverage/c","resource":{"resourceType":"Coverage","id":"c","beneficiary":{"reference":"Patient/p1"},"subscriber":{"reference":"Patient/parent"},"relationship":{"coding":[{"code":"child"}]},"payor":[{"reference":"Organization/payer"}]},"search":{"mode":"match"}},` +
		`{"fullUrl":"` + fenceBase + `/Patient/p1","resource":{"resourceType":"Patient","id":"p1","identifier":[{"system":"urn:shn:member","value":"MBR-1"}]},"search":{"mode":"include"}},` +
		`{"fullUrl":"` + fenceBase + `/Patient/parent","resource":{"resourceType":"Patient","id":"parent","identifier":[{"system":"urn:oid:1.2.3.4.5","value":"MRN-9"}],"name":[{"family":"Parent"}]},"search":{"mode":"include"}}`
	for _, e := range extra {
		b += "," + e
	}
	return b + `]}`
}

// A Coverage's party carried as a Patient entry of its own is carried as one
// contained in the Coverage is: exactly the entries shnsdk.CoverageEntryParties
// names for the Bundle, the rule the PAS walks use. Every other Patient entry
// is still the bound patient or refused.
func TestPatientFence_CoverageEntryParty(t *testing.T) {
	allows := map[string]string{
		"the parent the subscriber names":   entrySearchset(),
		"the parent the policyHolder names": strings.Replace(entrySearchset(), `"subscriber":{"reference":"Patient/parent"}`, `"policyHolder":{"reference":"Patient/parent"}`, 1),
		"named by its fullUrl":              strings.Replace(entrySearchset(), `"subscriber":{"reference":"Patient/parent"}`, `"subscriber":{"reference":"`+fenceBase+`/Patient/parent"}`, 1),
		"in a nested Bundle":                `{"resourceType":"Bundle","type":"collection","entry":[{"resource":` + entrySearchset() + `}]}`,
	}
	for name, value := range allows {
		t.Run("allows/"+name, func(t *testing.T) {
			if err := testFence().forPrefetch().check([]byte(value)); err != nil {
				t.Fatalf("refused: %v", err)
			}
		})
	}
	other := `{"fullUrl":"` + fenceBase + `/Patient/other","resource":{"resourceType":"Patient","id":"other","identifier":[{"system":"urn:shn:member","value":"MBR-2"}]},"search":{"mode":"include"}}`
	refuses := map[string]string{
		// The rejection row: a second Patient no Coverage names as its party.
		"a second, unrelated Patient entry":              entrySearchset(other),
		"an unrelated Patient with no member identifier": entrySearchset(strings.Replace(other, `"identifier":[{"system":"urn:shn:member","value":"MBR-2"}]`, `"name":[{"family":"Else"}]`, 1)),
		// The rule's limits, kept: the beneficiary's own Patient is not an
		// entry (a search that does not include it), something else refers to
		// the parent, or the parent is the beneficiary.
		"the beneficiary not an entry":               strings.Replace(entrySearchset(), `{"fullUrl":"`+fenceBase+`/Patient/p1","resource":{"resourceType":"Patient","id":"p1","identifier":[{"system":"urn:shn:member","value":"MBR-1"}]},"search":{"mode":"include"}},`, "", 1),
		"another resource refers to the parent":      entrySearchset(`{"fullUrl":"` + fenceBase + `/Observation/o","resource":{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/p1"},"performer":[{"reference":"Patient/parent"}]}}`),
		"a Provenance targets the parent":            entrySearchset(`{"fullUrl":"` + fenceBase + `/Provenance/pv","resource":{"resourceType":"Provenance","id":"pv","target":[{"reference":"Patient/parent"}]}}`),
		"a Provenance targets the parent by fullUrl": entrySearchset(`{"fullUrl":"` + fenceBase + `/Provenance/pv","resource":{"resourceType":"Provenance","id":"pv","target":[{"reference":"` + fenceBase + `/Patient/parent"}]}}`),
		// A binding reference to the parent: the reference itself is checked
		// for the bound patient, whatever the entry is.
		"an Observation about the parent": entrySearchset(`{"fullUrl":"` + fenceBase + `/Observation/o","resource":{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/parent"}}}`),
		"the parent is the beneficiary":   strings.Replace(entrySearchset(), `"beneficiary":{"reference":"Patient/p1"}`, `"beneficiary":{"reference":"Patient/parent"}`, 1),
		"no slot names the parent":        strings.Replace(entrySearchset(), `"subscriber":{"reference":"Patient/parent"},`, "", 1),
		"the parent entry has no fullUrl": strings.Replace(entrySearchset(), `"fullUrl":"`+fenceBase+`/Patient/parent",`, "", 1),
		"the parent contains a resource":  strings.Replace(entrySearchset(), `"name":[{"family":"Parent"}]}`, `"name":[{"family":"Parent"}],"contained":[{"resourceType":"Observation","id":"x","subject":{"reference":"Patient/p2"}}]}`, 1),
	}
	for name, value := range refuses {
		t.Run("refuses/"+name, func(t *testing.T) {
			if err := testFence().forPrefetch().check([]byte(value)); err == nil {
				t.Fatal("allowed")
			}
		})
	}
	// The records fences carry no party, an entry party included.
	if err := testFence().withoutParties().check([]byte(entrySearchset())); err == nil {
		t.Fatal("a records fence carried a Coverage's entry party")
	}
	if err := requesterRecordsFence("p1").check([]byte(entrySearchset())); err == nil {
		t.Fatal("the requester's records fence carried a Coverage's entry party")
	}
}

// A facility's disclosed records are fenced without the party rule: a
// Coverage's contained parent there is another patient, as before.
func TestPatientFence_RecordsFencesCarryNoParty(t *testing.T) {
	dep := depCoverage([]string{"subscriber"}, "")
	if err := testFence().check([]byte(dep)); err != nil {
		t.Fatalf("the prefetch fence refused a dependent's Coverage: %v", err)
	}
	if err := testFence().withoutParties().check([]byte(dep)); err == nil {
		t.Fatal("a records fence carried a Coverage's contained parent")
	}
	if err := requesterRecordsFence("p1").check([]byte(dep)); err == nil {
		t.Fatal("the requester's records fence carried a Coverage's contained parent")
	}
}

// namesPatientEntry names a Patient entry as the fence resolves a binding
// reference to it: by its fullUrl (with or without an id), or by
// Patient/<id> in any version, relative or absolute on a fence base; nothing
// else.
func TestPatientFence_NamesPatientEntry(t *testing.T) {
	f := testFence()
	for _, row := range []struct {
		ref, fullURL, id string
		want             bool
	}{
		{"Patient/p9", "", "p9", true},
		{"Patient/p9/_history/2", "", "p9", true},
		{fenceBase + "/Patient/p9", "", "p9", true},
		{fenceBase + "/Patient/p9/_history/2", "", "p9", true},
		{"urn:uuid:4f1c2a9e-0000-4000-8000-000000000001", "urn:uuid:4f1c2a9e-0000-4000-8000-000000000001", "", true},
		{"https://other.example/fhir/Patient/p9", "https://other.example/fhir/Patient/p9", "p9", true},
		{"https://other.example/fhir/Patient/p9", "", "p9", false},
		{"Patient/p8", "", "p9", false},
		{"RelatedPerson/p9", "", "p9", false},
		{"Patient/p9", "", "", false},
		{"", "", "p9", false},
		{"#p9", "", "p9", false},
	} {
		if got := f.namesPatientEntry(row.ref, row.fullURL, row.id); got != row.want {
			t.Errorf("namesPatientEntry(%q, %q, %q) = %t, want %t", row.ref, row.fullURL, row.id, got, row.want)
		}
	}
}

// checkEntries fences only the entries it names, each read against the whole
// Bundle: a reference from a named entry resolves through any entry, and the
// Patient it reaches is checked. An entry it does not name is not fenced. No
// position, or one with no entry, is refused.
func TestPatientFence_CheckEntries(t *testing.T) {
	b := []byte(`{"resourceType":"Bundle","type":"searchset","entry":[` +
		`{"fullUrl":"urn:uuid:pat","resource":{"resourceType":"Patient","id":"pat-local","identifier":[{"system":"urn:shn:member","value":"MBR-1"}]}},` +
		`{"resource":{"resourceType":"DiagnosticReport","id":"dr-mine","status":"final","code":{"text":"x"},"subject":{"reference":"Patient/pat-local"}}},` +
		`{"resource":{"resourceType":"Observation","id":"obs-other","status":"final","code":{"text":"x"},"subject":{"reference":"Patient/MBR-2"}}},` +
		`{"resource":{"resourceType":"Patient","id":"other-local","identifier":[{"system":"urn:shn:member","value":"MBR-2"}]}},` +
		`{"resource":{"resourceType":"DiagnosticReport","id":"dr-other","status":"final","code":{"text":"x"},"subject":{"reference":"Patient/other-local"}}},` +
		// A named entry that is itself a Bundle is fenced whole: positions
		// name only the top-level Bundle's entries.
		`{"resource":{"resourceType":"Bundle","type":"collection","entry":[{"resource":{"resourceType":"Patient","id":"MBR-1"}},{"resource":{"resourceType":"Observation","id":"o2","status":"final","code":{"text":"x"},"subject":{"reference":"Patient/MBR-2"}}}]}}` +
		`]}`)
	fence := requesterRecordsFence("MBR-1")
	if err := fence.check(b); err == nil {
		t.Fatal("the whole Bundle passed with another patient's records in it")
	}
	if err := fence.checkEntries(b, 1); err != nil {
		t.Fatalf("a report about the member, through the member's Patient entry, refused: %v", err)
	}
	if err := fence.checkEntries(b, 0, 1); err != nil {
		t.Fatalf("the member's Patient and report refused: %v", err)
	}
	for name, positions := range map[string][]int{
		"a named record about another patient":                  {1, 2},
		"a named report whose Patient entry is another patient": {4},
		"a named Patient entry that is another patient":         {3},
		"no position": nil,
		"a named Bundle holding another patient's record past its first entry": {5},
		"a position past the last entry":                                       {6},
		"a negative position":                                                  {-1},
	} {
		t.Run("refuses/"+name, func(t *testing.T) {
			if err := fence.checkEntries(b, positions...); err == nil {
				t.Fatal("allowed")
			}
		})
	}
	if err := fence.checkEntries([]byte(`{"resourceType":"Bundle","type":"searchset"}`), 0); err == nil {
		t.Fatal("a Bundle with no entries passed a check of its first entry")
	}
	// Positions name only the top-level Bundle's entries: a named entry that
	// is itself a Bundle has every one of its entries fenced, whatever the
	// positions, here one the named position would also pick inside it.
	nested := []byte(`{"resourceType":"Bundle","type":"collection","entry":[` +
		`{"resource":{"resourceType":"Bundle","type":"collection","entry":[` +
		`{"resource":{"resourceType":"Patient","id":"MBR-1"}},` +
		`{"resource":{"resourceType":"Observation","id":"o3","status":"final","code":{"text":"x"},"subject":{"reference":"Patient/MBR-2"}}}]}},` +
		`{"resource":{"resourceType":"Patient","id":"MBR-1"}}]}`)
	if err := fence.checkEntries(nested, 0); err == nil {
		t.Fatal("a named nested Bundle's record about another patient passed")
	}
	if err := fence.checkEntries(nested, 1); err != nil {
		t.Fatalf("the member's Patient beside a nested Bundle refused: %v", err)
	}
	// What a named entry's check reads is unchanged by the others: the run
	// that fenced nothing else still refuses a report about another patient
	// that is named.
	if err := fence.checkEntries(b, 4, 1); err == nil {
		t.Fatal("a named report about another patient passed beside one about the member")
	}
}

// typedRefBundle is a searchset: an Appointment whose actors are the bound
// patient and actor2, and an entry at fullURL holding other.
func typedRefBundle(actor2, declared, fullURL, other string) string {
	typ := ""
	if declared != "" {
		typ = `,"type":"` + declared + `"`
	}
	return `{"resourceType":"Bundle","type":"searchset","entry":[` +
		`{"resource":{"resourceType":"Appointment","id":"a","status":"booked","participant":[` +
		`{"actor":{"reference":"Patient/p1"},"status":"accepted"},` +
		`{"actor":{"reference":"` + actor2 + `"` + typ + `},"status":"accepted"}]}},` +
		`{"fullUrl":"` + fullURL + `","resource":` + other + `}]}`
}

const typedRefPractitioner = `{"resourceType":"Practitioner","id":"dr"}`

// typedRefFences are the fences the gateway builds: with the system's base
// (the CRD ingress), for a prefetch value, with no base (the DTR routes, the
// facility's records), and over a facility's disclosed records.
func typedRefFences() map[string]patientFence {
	noBases := newPatientFence("urn:shn:member", "MBR-1", nil, "p1", "MBR-1")
	return map[string]patientFence{
		"with a base": testFence(), "prefetch": testFence().forPrefetch(),
		"no base": noBases, "records": noBases.withoutParties(),
	}
}

// A reference's structural signals must agree: the type its own text names
// (relative, absolute on a base, or on another server), the type it declares,
// and the resourceType of the target it resolves to; and the id its text
// names and the target's id. A reference that names Patient/p2 and resolves,
// by a Bundle entry's fullUrl, to a Practitioner or to Patient p1 (or names a
// Practitioner and resolves to a Patient) is refused under every fence, never
// read as its target alone; a Provenance target resolved by a Bundle entry's
// fullUrl is held to the same, its declared type too. A
// urn:uuid: or #id reference names no type and no id.
func TestPatientFence_ReferenceTypeAgreesWithItsTarget(t *testing.T) {
	const contradicts = fenceTypeContradiction
	elsewhere := "https://elsewhere.example/fhir"
	refused := map[string]struct{ value, reason string }{
		"names Patient/p2 on the base, resolves to a Practitioner": {
			typedRefBundle(fenceBase+"/Patient/p2", "", fenceBase+"/Patient/p2", typedRefPractitioner), contradicts},
		"names Patient/p2 on another server, resolves to a Practitioner": {
			typedRefBundle(elsewhere+"/Patient/p2", "", elsewhere+"/Patient/p2", typedRefPractitioner), contradicts},
		"names Patient/p2 relative, a fullUrl Patient/p2 holds a Practitioner": {
			typedRefBundle("Patient/p2", "", "Patient/p2", typedRefPractitioner), contradicts},
		"names a version of Patient/p2, resolves to a Practitioner": {
			typedRefBundle(fenceBase+"/Patient/p2/_history/1", "", fenceBase+"/Patient/p2/_history/1", typedRefPractitioner), contradicts},
		"names a Practitioner, resolves to the bound Patient": {
			`{"resourceType":"Bundle","type":"searchset","entry":[{"resource":{"resourceType":"Observation","id":"o","status":"final","code":{"text":"x"},"subject":{"reference":"` + fenceBase + `/Practitioner/dr"}}},` +
				`{"fullUrl":"` + fenceBase + `/Practitioner/dr","resource":{"resourceType":"Patient","id":"p1"}}]}`, contradicts},
		"an array at a single-reference path, one element contradicting": {
			`{"resourceType":"Bundle","type":"searchset","entry":[{"resource":{"resourceType":"Observation","id":"o","status":"final","code":{"text":"x"},"subject":[{"reference":"Patient/p1"},{"reference":"` + fenceBase + `/Patient/p2"}]}},` +
				`{"fullUrl":"` + fenceBase + `/Patient/p2","resource":` + typedRefPractitioner + `}]}`, contradicts},
		"a Provenance target naming an Observation that resolves to a Coverage": {
			`{"resourceType":"Bundle","type":"collection","entry":[` +
				`{"fullUrl":"` + fenceBase + `/Observation/o","resource":{"resourceType":"Coverage","id":"c","beneficiary":{"reference":"Patient/p1"}}},` +
				`{"resource":{"resourceType":"Provenance","id":"pv","target":[{"reference":"` + fenceBase + `/Observation/o"}]}}]}`, "target type contradicts its target"},
		"a Provenance target declaring an Organization that resolves to a Coverage": {
			`{"resourceType":"Bundle","type":"collection","entry":[` +
				`{"fullUrl":"urn:uuid:55555555-5555-5555-5555-555555555555","resource":{"resourceType":"Coverage","id":"c","beneficiary":{"reference":"Patient/p1"}}},` +
				`{"resource":{"resourceType":"Provenance","id":"pv","target":[{"reference":"urn:uuid:55555555-5555-5555-5555-555555555555","type":"Organization"}]}}]}`, "target type contradicts its target"},
		// The id its text names must be the target's (fenceIDContradiction):
		// a reference naming another patient that resolves to the bound
		// Patient, on each form a text names an id in, the reverse, and a
		// target with no id.
		"names Patient/p2 on the base, resolves to the bound Patient p1": {
			typedRefBundle(fenceBase+"/Patient/p2", "", fenceBase+"/Patient/p2", `{"resourceType":"Patient","id":"p1"}`), fenceIDContradiction},
		"names Patient/p2 on another server, resolves to the bound Patient p1": {
			typedRefBundle(elsewhere+"/Patient/p2", "", elsewhere+"/Patient/p2", `{"resourceType":"Patient","id":"p1"}`), fenceIDContradiction},
		"names Patient/p2 relative, a fullUrl Patient/p2 holds the bound Patient p1": {
			typedRefBundle("Patient/p2", "", "Patient/p2", `{"resourceType":"Patient","id":"p1"}`), fenceIDContradiction},
		"names a version of Patient/p2, resolves to the bound Patient p1": {
			typedRefBundle(fenceBase+"/Patient/p2/_history/1", "", fenceBase+"/Patient/p2/_history/1", `{"resourceType":"Patient","id":"p1"}`), fenceIDContradiction},
		"names the bound Patient p1, resolves to Patient p2": {
			typedRefBundle(fenceBase+"/Patient/p1", "", fenceBase+"/Patient/p1", `{"resourceType":"Patient","id":"p2"}`), fenceIDContradiction},
		"names Practitioner/dr, resolves to a Practitioner with another id": {
			typedRefBundle(fenceBase+"/Practitioner/dr", "", fenceBase+"/Practitioner/dr", `{"resourceType":"Practitioner","id":"nurse"}`), fenceIDContradiction},
		"names Practitioner/dr, resolves to a Practitioner with no id": {
			typedRefBundle(fenceBase+"/Practitioner/dr", "", fenceBase+"/Practitioner/dr", `{"resourceType":"Practitioner"}`), fenceIDContradiction},
		"a Provenance target naming Coverage/c that resolves to Coverage/other": {
			`{"resourceType":"Bundle","type":"collection","entry":[` +
				`{"fullUrl":"` + fenceBase + `/Coverage/c","resource":{"resourceType":"Coverage","id":"other","beneficiary":{"reference":"Patient/p1"}}},` +
				`{"resource":{"resourceType":"Provenance","id":"pv","target":[{"reference":"` + fenceBase + `/Coverage/c"}]}}]}`, "target id contradicts its target"},
		// The controls, refused before too: a declared type that contradicts
		// the target; a reference naming a Practitioner whose entry is another
		// patient (before, as another patient; now, the contradiction is
		// read first); and a Patient reference no entry resolves.
		"declares Patient, resolves to a Practitioner": {
			typedRefBundle(fenceBase+"/Patient/p2", "Patient", fenceBase+"/Patient/p2", typedRefPractitioner), contradicts},
		"names a Practitioner, resolves to another Patient": {
			typedRefBundle(fenceBase+"/Practitioner/dr", "", fenceBase+"/Practitioner/dr", `{"resourceType":"Patient","id":"p2"}`), contradicts},
		"names Patient/p2, no entry has that fullUrl": {
			typedRefBundle("Patient/p2", "", fenceBase+"/Practitioner/dr", typedRefPractitioner), fenceAnotherPatientReference},
	}
	allowed := map[string]string{
		"names a Practitioner on the base, resolves to it":       typedRefBundle(fenceBase+"/Practitioner/dr", "", fenceBase+"/Practitioner/dr", typedRefPractitioner),
		"names a Practitioner on another server, resolves to it": typedRefBundle(elsewhere+"/Practitioner/dr", "Practitioner", elsewhere+"/Practitioner/dr", typedRefPractitioner),
		// A path segment that is no R4 resource type names no resource: the
		// reference is read as the entry it resolves to.
		"a fullUrl whose segments name no R4 type, resolves to a Practitioner":   typedRefBundle(fenceBase+"/Documents/dr", "", fenceBase+"/Documents/dr", typedRefPractitioner),
		"another server's fullUrl naming no R4 type, resolves to a Practitioner": typedRefBundle(elsewhere+"/Documents/dr", "", elsewhere+"/Documents/dr", typedRefPractitioner),
		"a urn:uuid: names no type, resolves to a Practitioner":                  typedRefBundle("urn:uuid:11111111-1111-1111-1111-111111111111", "", "urn:uuid:11111111-1111-1111-1111-111111111111", typedRefPractitioner),
		"names the bound Patient, resolves to it": `{"resourceType":"Bundle","type":"searchset","entry":[{"resource":{"resourceType":"Observation","id":"o","status":"final","code":{"text":"x"},"subject":{"reference":"` + fenceBase + `/Patient/p1/_history/2"}}},` +
			`{"fullUrl":"` + fenceBase + `/Patient/p1/_history/2","resource":{"resourceType":"Patient","id":"p1"}}]}`,
		"a Provenance target naming its own type": `{"resourceType":"Bundle","type":"collection","entry":[` +
			`{"fullUrl":"` + fenceBase + `/Coverage/c","resource":{"resourceType":"Coverage","id":"c","beneficiary":{"reference":"Patient/p1"}}},` +
			`{"resource":{"resourceType":"Provenance","id":"pv","target":[{"reference":"` + fenceBase + `/Coverage/c"}]}}]}`,
	}
	for fname, f := range typedRefFences() {
		for name, c := range refused {
			t.Run(fname+"/refused/"+name, func(t *testing.T) {
				err := f.check([]byte(c.value))
				var ce *CompartmentError
				if !errors.As(err, &ce) || ce.Reason != c.reason {
					t.Fatalf("got %v, want refused: %s", err, c.reason)
				}
			})
		}
		for name, value := range allowed {
			t.Run(fname+"/allowed/"+name, func(t *testing.T) {
				if err := f.check([]byte(value)); err != nil {
					t.Fatalf("refused: %v", err)
				}
			})
		}
	}
}

// A reference that names, or may name, another patient is marked so on the
// fence's refusal (CompartmentError.otherPatient), which its callers decide
// by, never by the refusal's text: a Patient that is not the bound one, and a
// contradiction whose text names another Patient or whose target is another
// Patient. A contradiction whose every Patient signal is the bound patient,
// one whose only Patient signal is a declared type (which names no id), one
// between other types, and a reference that cannot be resolved, are not.
func TestPatientFence_MarksARefusalThatMayNameAnotherPatient(t *testing.T) {
	for name, c := range map[string]struct {
		value        string
		otherPatient bool
	}{
		"another Patient, no entry":                        {typedRefBundle("Patient/p2", "", fenceBase+"/Practitioner/dr", typedRefPractitioner), true},
		"names Patient/p2, resolves to a Practitioner":     {typedRefBundle(fenceBase+"/Patient/p2", "", fenceBase+"/Patient/p2", typedRefPractitioner), true},
		"names a Practitioner, resolves to Patient p2":     {typedRefBundle(fenceBase+"/Practitioner/dr", "", fenceBase+"/Practitioner/dr", `{"resourceType":"Patient","id":"p2"}`), true},
		"names Patient/p2, resolves to the bound Patient":  {typedRefBundle(fenceBase+"/Patient/p2", "", fenceBase+"/Patient/p2", `{"resourceType":"Patient","id":"p1"}`), true},
		"declares a Patient, resolves to a Practitioner":   {typedRefBundle("urn:uuid:11111111-1111-1111-1111-111111111111", "Patient", "urn:uuid:11111111-1111-1111-1111-111111111111", typedRefPractitioner), false},
		"names a Practitioner, resolves to another one":    {typedRefBundle(fenceBase+"/Practitioner/dr", "", fenceBase+"/Practitioner/dr", `{"resourceType":"Practitioner","id":"nurse"}`), false},
		"names the bound Patient, resolves to Patient p2":  {typedRefBundle(fenceBase+"/Patient/p1", "", fenceBase+"/Patient/p1", `{"resourceType":"Patient","id":"p2"}`), true},
		"contained: declares a Patient, is a Practitioner": {`{"resourceType":"Bundle","type":"searchset","entry":[{"resource":{"resourceType":"Appointment","id":"a","status":"booked","contained":[{"resourceType":"Practitioner","id":"b"}],"participant":[{"actor":{"reference":"Patient/p1"},"status":"accepted"},{"actor":{"reference":"#b","type":"Patient"},"status":"accepted"}]}}]}`, false},
		// Every Patient signal the bound patient: refused, not marked.
		"names a Practitioner, resolves to the bound Patient":                     {typedRefBundle(fenceBase+"/Practitioner/dr", "", fenceBase+"/Practitioner/dr", `{"resourceType":"Patient","id":"p1"}`), false},
		"declares a RelatedPerson, resolves to the bound Patient":                 {typedRefBundle("urn:uuid:33333333-3333-3333-3333-333333333333", "RelatedPerson", "urn:uuid:33333333-3333-3333-3333-333333333333", `{"resourceType":"Patient","id":"p1"}`), false},
		"names the bound Patient, declares a RelatedPerson":                       {typedRefBundle(fenceBase+"/Patient/p1", "RelatedPerson", fenceBase+"/Patient/p1", `{"resourceType":"Patient","id":"p1"}`), false},
		"contained: declares a RelatedPerson, is the bound Patient":               {`{"resourceType":"Bundle","type":"searchset","entry":[{"resource":{"resourceType":"Appointment","id":"a","status":"booked","contained":[{"resourceType":"Patient","id":"b","identifier":[{"system":"urn:shn:member","value":"MBR-1"}]}],"participant":[{"actor":{"reference":"Patient/p1"},"status":"accepted"},{"actor":{"reference":"#b","type":"RelatedPerson"},"status":"accepted"}]}}]}`, false},
		"names the bound Patient, declares a Patient, resolves to a Practitioner": {typedRefBundle(fenceBase+"/Patient/p1", "Patient", fenceBase+"/Patient/p1", typedRefPractitioner), false},
		"cannot be resolved": {typedRefBundle("urn:uuid:22222222-2222-2222-2222-222222222222", "", fenceBase+"/Practitioner/dr", typedRefPractitioner), false},
	} {
		var ce *CompartmentError
		if err := testFence().check([]byte(c.value)); !errors.As(err, &ce) || ce.otherPatient != c.otherPatient {
			t.Errorf("%s: got %v (otherPatient %v), want refused with otherPatient %v", name, err, ce != nil && ce.otherPatient, c.otherPatient)
		}
	}
}
