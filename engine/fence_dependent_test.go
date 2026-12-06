//go:build !shn_coreonly

package engine

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// A dependent's Coverage names the parent in its subscriber or policyHolder,
// often as a contained Patient that carries only an MRN. The patient fence
// carries that party as part of the Coverage (shnsdk.CoverageParty), wherever a
// Coverage is fenced: the routing read through fhirServer and its carry, the
// system of record's Coverage read with and without enrichment, a Coverage
// the EHR sent in prefetch.coverage, and the $questionnaire-package coverage,
// sent or obtained. The beneficiary still binds the Coverage.

// dependentParent is the parent, contained, carrying only an MRN.
const dependentParent = `{"resourceType":"Patient","id":"parent","identifier":[{"system":"urn:oid:1.2.3.4.5","value":"MRN-9"}],"name":[{"family":"Parent"}]}`

// dependentSlots are the party slot sets a dependent's Coverage may use.
var dependentSlots = map[string][]string{
	"subscriber":            {"subscriber"},
	"policyHolder":          {"policyHolder"},
	"subscriber and holder": {"subscriber", "policyHolder"},
}

// dependentMembers is the members a dependent's Coverage adds before its
// beneficiary: the contained parent and the slots naming it.
func dependentMembers(slots []string) string {
	m := `"contained":[` + dependentParent + `],"relationship":{"coding":[{"code":"child"}]},`
	for _, s := range slots {
		m += `"` + s + `":{"reference":"#parent"},`
	}
	return m
}

// beneficiaryOf returns how v writes Coverage.beneficiary naming patient:
// compactly, or in a server's spaced layout.
func beneficiaryOf(t *testing.T, v, patient string) string {
	t.Helper()
	for _, b := range []string{
		`"beneficiary":{"reference":"Patient/` + patient + `"}`,
		`"beneficiary" : { "reference" : "Patient/` + patient + `" }`,
	} {
		if strings.Contains(v, b) {
			return b
		}
	}
	t.Fatalf("fixture names no beneficiary Patient/%s", patient)
	return ""
}

// dependentOf turns the Coverage in v whose beneficiary is Patient/<patient>
// into a dependent's, the parent in slots.
func dependentOf(t *testing.T, v, patient string, slots []string) string {
	t.Helper()
	b := beneficiaryOf(t, v, patient)
	return strings.Replace(v, b, dependentMembers(slots)+b, 1)
}

// alsoFromPayor makes the parent referenced from the payor too: no longer a
// party only.
func alsoFromPayor(v string) string {
	return strings.Replace(v, `"relationship":`, `"insurer":{"reference":"#parent"},"relationship":`, 1)
}

// dependentCoverage is a Coverage for patient naming its payer inline.
func dependentCoverage(t *testing.T, id, patient string, slots []string) string {
	t.Helper()
	return dependentOf(t, `{"resourceType":"Coverage","id":"`+id+`","status":"active","beneficiary":{"reference":"Patient/`+patient+`"},"payor":[{"identifier":{"system":"`+shnsdk.CMSPayerIdentity.System+`","value":"00001"}}]}`, patient, slots)
}

// The read through the request's fhirServer routes a dependent's Coverage
// and carries it, the contained parent byte for byte, at every level.
func TestFHIRServerReadRoutesAndCarriesADependentsCoverage(t *testing.T) {
	t.Parallel()
	for name, slots := range dependentSlots {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				e := newEHRServer(t, nil)
				answer := dependentOf(t, serverAnswer(e.base), strangerMember, slots)
				e.handler = ehrAnswer(200, "application/fhir+json", answer)
				env, _ := fhirServerEnv(t, e, "")
				env.originator.cfg.ConformanceEnforcement = level
				rec := httptest.NewRecorder()
				env.originator.handleCRDIngress(rec, crdIngressPost(fhirServerRequest(e.base)))
				if rec.Code != http.StatusOK || env.routeHitCount() != 1 {
					t.Fatalf("answer %d %s", rec.Code, rec.Body.String())
				}
				got := carriedSearchsetOf(t, sentRequest(t, env))
				if len(got.matches) != 1 || got.matches[0] != serverResource(t, answer, "Coverage", "c9") || !strings.Contains(got.matches[0], dependentParent) {
					t.Fatalf("carried %+v", got)
				}
			})
		}
	}
}

// withPatientEntries is base's answer with a dependent's Coverage (the
// parent in its subscriber) and the Patient entries given before its
// OperationOutcome.
func withPatientEntries(t *testing.T, base string, entries ...string) string {
	t.Helper()
	a := serverAnswer(base)
	b := beneficiaryOf(t, a, strangerMember)
	a = strings.Replace(a, b, `"subscriber":{"reference":"Patient/parent"},`+b, 1)
	i := strings.Index(a, `{"resource":{"resourceType":"OperationOutcome"`)
	return a[:i] + strings.Join(entries, ",") + "," + a[i:]
}

// A Patient entry the EHR's server returns on the fhirServer read, which asks
// for none, is dropped when no Coverage's beneficiary names it: the read
// carries no Patient, so it is not refused either. The beneficiary's own
// entry is kept for the fence and must be the patient: as another member it
// is refused (502). At every level; what is carried is the Coverage and its
// payor.
func TestFHIRServerReadDropsAPatientNoBeneficiaryNames(t *testing.T) {
	t.Parallel()
	parent := func(base string) string {
		return `{"fullUrl":"` + base + `/Patient/parent","resource":` + dependentParent + `,"search":{"mode":"include"}}`
	}
	beneficiary := func(base, identifier string) string {
		return `{"fullUrl":"` + base + `/Patient/` + strangerMember + `","resource":{"resourceType":"Patient","id":"` + strangerMember + `","identifier":[{"system":"` + shnsdk.MemberSystem + `","value":"` + identifier + `"}]},"search":{"mode":"include"}}`
	}
	routes := map[string]func(t *testing.T, base string) string{
		"the parent beside the beneficiary's own entry": func(t *testing.T, base string) string {
			return withPatientEntries(t, base, beneficiary(base, strangerMember), parent(base))
		},
		"the parent alone": func(t *testing.T, base string) string {
			return withPatientEntries(t, base, parent(base))
		},
		"the parent with no fullUrl": func(t *testing.T, base string) string {
			return withPatientEntries(t, base, `{"resource":`+dependentParent+`,"search":{"mode":"include"}}`)
		},
		"an unrelated Patient": func(t *testing.T, base string) string {
			return withPatientEntries(t, base, strings.ReplaceAll(parent(base), "parent", "stranger"))
		},
	}
	for name, answer := range routes {
		for _, level := range allLevels {
			t.Run("routes/"+name+"/"+level.String(), func(t *testing.T) {
				e := newEHRServer(t, nil)
				e.handler = ehrAnswer(200, "application/fhir+json", answer(t, e.base))
				env, _ := fhirServerEnv(t, e, "")
				env.originator.cfg.ConformanceEnforcement = level
				rec := httptest.NewRecorder()
				env.originator.handleCRDIngress(rec, crdIngressPost(fhirServerRequest(e.base)))
				if rec.Code != http.StatusOK || env.routeHitCount() != 1 {
					t.Fatalf("answer %d %s", rec.Code, rec.Body.String())
				}
				got := carriedSearchsetOf(t, sentRequest(t, env))
				carriedPatient := strings.Contains(string(sentRequest(t, env)), "MRN-9")
				for _, inc := range got.includes {
					carriedPatient = carriedPatient || strings.Contains(inc, `"resourceType":"Patient"`)
				}
				if len(got.matches) != 1 || len(got.includes) != 1 || carriedPatient {
					t.Fatalf("carried %+v: want the Coverage and its payor, no Patient", got)
				}
			})
		}
	}
	// The beneficiary's own entry is kept for the fence however the fence
	// reads the reference to it, so another member's record is refused.
	other := func(base string) string { return beneficiary(base, "MBR-OTHER") }
	refuses := map[string]struct {
		answer func(t *testing.T, base string) string
		status int
		msg    string
	}{
		"the beneficiary's entry another member": {func(t *testing.T, base string) string {
			return withPatientEntries(t, base, other(base), parent(base))
		}, http.StatusBadGateway, fhirServerOtherPatient},
		"another member under a versioned reference": {func(t *testing.T, base string) string {
			a := withPatientEntries(t, base, other(base), parent(base))
			return strings.Replace(a, beneficiaryOf(t, a, strangerMember), `"beneficiary" : { "reference" : "Patient/`+strangerMember+`/_history/3" }`, 1)
		}, http.StatusBadGateway, fhirServerOtherPatient},
		"another member under an absolute reference, its entry with no fullUrl": {func(t *testing.T, base string) string {
			entry := strings.Replace(other(base), `"fullUrl":"`+base+`/Patient/`+strangerMember+`",`, "", 1)
			a := withPatientEntries(t, base, entry, parent(base))
			return strings.Replace(a, beneficiaryOf(t, a, strangerMember), `"beneficiary" : { "reference" : "`+base+`/Patient/`+strangerMember+`" }`, 1)
		}, http.StatusBadGateway, fhirServerOtherPatient},
		// A beneficiary whose own text and the entry its fullUrl resolves to
		// disagree, where the text names another patient or the entry is
		// another patient, is another patient's coverage, as the fence marks
		// it (namesAnotherPatient), never one the read cannot use.
		"the beneficiary names a Practitioner whose entry is another patient": {func(t *testing.T, base string) string {
			entry := `{"fullUrl":"` + base + `/Practitioner/dr","resource":{"resourceType":"Patient","id":"someone-else"},"search":{"mode":"include"}}`
			a := withPatientEntries(t, base, entry, parent(base))
			return strings.Replace(a, beneficiaryOf(t, a, strangerMember), `"beneficiary" : { "reference" : "`+base+`/Practitioner/dr" }`, 1)
		}, http.StatusBadGateway, fhirServerOtherPatient},
		"the beneficiary names another patient whose entry is the patient's own": {func(t *testing.T, base string) string {
			entry := strings.Replace(beneficiary(base, strangerMember), `"fullUrl":"`+base+`/Patient/`+strangerMember+`"`, `"fullUrl":"`+base+`/Patient/someone-else"`, 1)
			a := withPatientEntries(t, base, entry, parent(base))
			return strings.Replace(a, beneficiaryOf(t, a, strangerMember), `"beneficiary" : { "reference" : "`+base+`/Patient/someone-else" }`, 1)
		}, http.StatusBadGateway, fhirServerOtherPatient},
		// A beneficiary whose signals disagree but each Patient signal is the
		// patient's own names no other patient: the read cannot use it (412),
		// never another patient's coverage.
		"the beneficiary names a Practitioner whose entry is the patient's own": {func(t *testing.T, base string) string {
			entry := strings.Replace(beneficiary(base, strangerMember), `"fullUrl":"`+base+`/Patient/`+strangerMember+`"`, `"fullUrl":"`+base+`/Practitioner/dr"`, 1)
			a := withPatientEntries(t, base, entry, parent(base))
			return strings.Replace(a, beneficiaryOf(t, a, strangerMember), `"beneficiary" : { "reference" : "`+base+`/Practitioner/dr" }`, 1)
		}, fhirServerRefused, fhirServerNotSearchset},
		// Not mark rows: the read takes only Coverage, Organization, Patient
		// and OperationOutcome entries, and refuses an entry of any other
		// type as not a Coverage searchset (412) before the fence reads it,
		// so a beneficiary resolving to a Practitioner never reaches the
		// fence's other-patient mark here, whatever its declared type or
		// text names.
		"an entry type the read does not take, refused before the fence: a beneficiary naming the patient resolves to a Practitioner": {func(t *testing.T, base string) string {
			entry := `{"fullUrl":"` + base + `/Patient/` + strangerMember + `","resource":{"resourceType":"Practitioner","id":"` + strangerMember + `"},"search":{"mode":"include"}}`
			a := withPatientEntries(t, base, entry, parent(base))
			return strings.Replace(a, beneficiaryOf(t, a, strangerMember), `"beneficiary" : { "reference" : "`+base+`/Patient/`+strangerMember+`", "type" : "Patient" }`, 1)
		}, fhirServerRefused, fhirServerNotSearchset},
		"an entry type the read does not take, refused before the fence: a beneficiary declaring a Patient resolves to a Practitioner": {func(t *testing.T, base string) string {
			entry := `{"fullUrl":"urn:uuid:44444444-4444-4444-4444-444444444444","resource":{"resourceType":"Practitioner","id":"dr"},"search":{"mode":"include"}}`
			a := withPatientEntries(t, base, entry, parent(base))
			return strings.Replace(a, beneficiaryOf(t, a, strangerMember), `"beneficiary" : { "reference" : "urn:uuid:44444444-4444-4444-4444-444444444444", "type" : "Patient" }`, 1)
		}, fhirServerRefused, fhirServerNotSearchset},
		// An Organization entry, which the read takes, reaches the fence: a
		// beneficiary whose text names another patient is another patient's
		// coverage (502); one whose only other signal is a declared Patient,
		// its text the patient's own, names no other patient (412).
		"the beneficiary names another patient whose entry is an Organization": {func(t *testing.T, base string) string {
			entry := `{"fullUrl":"` + base + `/Patient/someone-else","resource":{"resourceType":"Organization","id":"org-x"},"search":{"mode":"include"}}`
			a := withPatientEntries(t, base, entry, parent(base))
			return strings.Replace(a, beneficiaryOf(t, a, strangerMember), `"beneficiary" : { "reference" : "`+base+`/Patient/someone-else" }`, 1)
		}, http.StatusBadGateway, fhirServerOtherPatient},
		"the beneficiary declares the patient a Patient, its entry an Organization": {func(t *testing.T, base string) string {
			entry := `{"fullUrl":"` + base + `/Patient/` + strangerMember + `","resource":{"resourceType":"Organization","id":"org-x"},"search":{"mode":"include"}}`
			a := withPatientEntries(t, base, entry, parent(base))
			return strings.Replace(a, beneficiaryOf(t, a, strangerMember), `"beneficiary" : { "reference" : "`+base+`/Patient/`+strangerMember+`", "type" : "Patient" }`, 1)
		}, fhirServerRefused, fhirServerNotSearchset},
		"the beneficiary declares a RelatedPerson, its entry the patient's own": {func(t *testing.T, base string) string {
			a := withPatientEntries(t, base, beneficiary(base, strangerMember), parent(base))
			return strings.Replace(a, beneficiaryOf(t, a, strangerMember), `"beneficiary" : { "reference" : "`+base+`/Patient/`+strangerMember+`", "type" : "RelatedPerson" }`, 1)
		}, fhirServerRefused, fhirServerNotSearchset},
		// A fullUrl repeated across the answer is refused even when one of
		// the two is an entry the check leaves out.
		"a fullUrl repeated by a dropped Patient": {func(t *testing.T, base string) string {
			return withPatientEntries(t, base, strings.Replace(parent(base), base+"/Patient/parent", base+"/Coverage/c9", 1))
		}, fhirServerRefused, fhirServerNotSearchset},
		// Patients and no Coverage: nothing to route by.
		"Patients and no Coverage": {func(t *testing.T, base string) string {
			return `{"resourceType":"Bundle","type":"searchset","entry":[` + parent(base) + `]}`
		}, fhirServerRefused, fhirServerNoCoverage},
		// Only a Patient entry is read and dropped: an entry of another type
		// is not a Coverage searchset.
		"a RelatedPerson about another patient": {func(t *testing.T, base string) string {
			return withPatientEntries(t, base, `{"fullUrl":"`+base+`/RelatedPerson/r1","resource":{"resourceType":"RelatedPerson","id":"r1","patient":{"reference":"Patient/someone-else"}},"search":{"mode":"include"}}`)
		}, fhirServerRefused, fhirServerNotSearchset},
	}
	for name, row := range refuses {
		for _, level := range allLevels {
			t.Run("refuses/"+name+"/"+level.String(), func(t *testing.T) {
				e := newEHRServer(t, nil)
				e.handler = ehrAnswer(200, "application/fhir+json", row.answer(t, e.base))
				env, _ := fhirServerEnv(t, e, "")
				env.originator.cfg.ConformanceEnforcement = level
				rec := httptest.NewRecorder()
				env.originator.handleCRDIngress(rec, crdIngressPost(fhirServerRequest(e.base)))
				refusedBeforeTheNetwork(t, env, rec, row.status, row.msg)
			})
		}
	}
}

// The read through fhirServer still refuses: a parent referenced from
// anywhere but the party slots (412), and a beneficiary naming another patient
// (502), at every level.
func TestFHIRServerReadRefusesWhatIsNotADependentsCoverage(t *testing.T) {
	t.Parallel()
	rows := map[string]struct {
		answer func(t *testing.T, base string) string
		status int
		msg    string
	}{
		"the parent referenced from another element": {func(t *testing.T, base string) string {
			return alsoFromPayor(dependentOf(t, serverAnswer(base), strangerMember, []string{"subscriber"}))
		}, fhirServerRefused, fhirServerNotSearchset},
		"the beneficiary naming another patient": {func(t *testing.T, base string) string {
			a := dependentOf(t, serverAnswer(base), strangerMember, []string{"subscriber", "policyHolder"})
			return strings.Replace(a, beneficiaryOf(t, a, strangerMember), `"beneficiary":{"reference":"Patient/someone-else"}`, 1)
		}, http.StatusBadGateway, fhirServerOtherPatient},
	}
	for name, row := range rows {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				e := newEHRServer(t, nil)
				e.handler = ehrAnswer(200, "application/fhir+json", row.answer(t, e.base))
				env, _ := fhirServerEnv(t, e, "")
				env.originator.cfg.ConformanceEnforcement = level
				rec := httptest.NewRecorder()
				env.originator.handleCRDIngress(rec, crdIngressPost(fhirServerRequest(e.base)))
				refusedBeforeTheNetwork(t, env, rec, row.status, row.msg)
			})
		}
	}
}

// The system of record's Coverage read routes a dependent's Coverage, and
// under enrichment carries it with the parent byte for byte; a parent
// referenced from another element is refused (502) at every level.
func TestSystemOfRecordRoutesADependentsCoverage(t *testing.T) {
	t.Parallel()
	for name, slots := range dependentSlots {
		for _, enrich := range []bool{false, true} {
			for _, level := range allLevels {
				t.Run(name+"/"+level.String()+map[bool]string{false: "", true: "/enrich"}[enrich], func(t *testing.T) {
					cov := dependentCoverage(t, "cov-1", prefetchSoRID, slots)
					s := newPrefetchSoR()
					s.answer(t, "Coverage", page("", "", sorEntry(cov)))
					env, rec, _ := levelIngressRowWith(t, s, level, ehrRequest(patientOnly), enrich)
					if rec.Code != http.StatusOK || env.routeHitCount() != 1 {
						t.Fatalf("answer %d %s", rec.Code, rec.Body.String())
					}
					if carried := bytes.Contains(sentRequest(t, env), []byte(cov)); carried != enrich {
						t.Fatalf("the Coverage carried byte for byte: %t, want %t", carried, enrich)
					}
				})
			}
		}
	}
	for _, enrich := range []bool{false, true} {
		for _, level := range allLevels {
			t.Run("the parent referenced from another element/"+level.String()+map[bool]string{false: "", true: "/enrich"}[enrich], func(t *testing.T) {
				s := newPrefetchSoR()
				s.answer(t, "Coverage", page("", "", sorEntry(alsoFromPayor(dependentCoverage(t, "cov-1", prefetchSoRID, []string{"subscriber"})))))
				env, rec, _ := levelIngressRowWith(t, s, level, ehrRequest(patientOnly), enrich)
				refusedBeforeTheNetwork(t, env, rec, http.StatusBadGateway, fillFencedOtherPatient)
			})
		}
	}
}

// A dependent's Coverage the EHR sent in prefetch.coverage is carried at
// every level, strict included; one whose parent is referenced from another
// element is refused at strict (the request's own consistency) and carried as
// sent below it.
func TestSentPrefetchCoverageOfADependent(t *testing.T) {
	t.Parallel()
	for name, slots := range dependentSlots {
		for _, level := range allLevels {
			t.Run(name+"/"+level.String(), func(t *testing.T) {
				body := ehrRequest(patientOnly + `,"coverage":` + dependentCoverage(t, "c1", "example", slots))
				env, rec, _ := levelIngressRowWith(t, newPrefetchSoR(), level, body, false)
				if rec.Code != http.StatusOK || env.routeHitCount() != 1 {
					t.Fatalf("answer %d %s", rec.Code, rec.Body.String())
				}
			})
		}
	}
	for _, level := range allLevels {
		t.Run("the parent referenced from another element/"+level.String(), func(t *testing.T) {
			body := ehrRequest(patientOnly + `,"coverage":` + alsoFromPayor(dependentCoverage(t, "c1", "example", []string{"subscriber"})))
			env, rec, _ := levelIngressRowWith(t, newPrefetchSoR(), level, body, false)
			if level == EnforcementStrict {
				refusedBeforeTheNetwork(t, env, rec, http.StatusForbidden, "prefetch coverage refused: Patient refused: another patient")
				return
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("below strict the request is carried as sent: %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// The $questionnaire-package ingress routes a dependent's Coverage, sent as
// the coverage parameter or obtained from the system of record, at every
// level; an obtained one whose parent is referenced from another element is
// refused (502).
func TestDTRIngressRoutesADependentsCoverage(t *testing.T) {
	t.Parallel()
	for name, slots := range dependentSlots {
		for _, level := range allLevels {
			t.Run("sent/"+name+"/"+level.String(), func(t *testing.T) {
				body := ehrParams(ehrOrderParam("sr1", prefetchMember), `{"name":"coverage","resource":`+dependentCoverage(t, "c1", prefetchMember, slots)+`}`, dtrQuestionnaire)
				env, rec := dtrIngressRowAt(t, newPrefetchSoR(), body, level)
				if rec.Code != http.StatusOK || env.routeHitCount() != 1 {
					t.Fatalf("answer %d %s", rec.Code, rec.Body.String())
				}
			})
			t.Run("obtained/"+name+"/"+level.String(), func(t *testing.T) {
				s := newPrefetchSoR()
				s.answer(t, "Coverage", page("", "", sorEntry(dependentCoverage(t, "cov-1", prefetchSoRID, slots))))
				env, rec := dtrIngressRowAt(t, s, ehrParams(ehrOrderParam("sr1", prefetchMember), dtrQuestionnaire), level)
				if rec.Code != http.StatusOK || env.routeHitCount() != 1 {
					t.Fatalf("answer %d %s", rec.Code, rec.Body.String())
				}
			})
		}
	}
	for _, level := range allLevels {
		t.Run("obtained, the parent referenced from another element/"+level.String(), func(t *testing.T) {
			s := newPrefetchSoR()
			s.answer(t, "Coverage", page("", "", sorEntry(alsoFromPayor(dependentCoverage(t, "cov-1", prefetchSoRID, []string{"subscriber"})))))
			env, rec := dtrIngressRowAt(t, s, ehrParams(ehrOrderParam("sr1", prefetchMember), dtrQuestionnaire), level)
			refusedBeforeTheNetwork(t, env, rec, http.StatusBadGateway, fillFencedOtherPatient)
		})
	}
}

// A Coverage's party is another person: a payer (or a provider) that does not
// hold the member derives the member's identity from the member's own carried
// Patient, never from the parent, even one carrying the member's id or member
// identifier (a family-level member number).
func TestSubjectDerivationNeverReadsACoveragesParty(t *testing.T) {
	parent := `{"resourceType":"Patient","id":"` + strangerMember + `","identifier":[{"system":"` + shnsdk.MemberSystem + `","value":"` + strangerMember + `"}],"name":[{"family":"Parentname"}],"birthDate":"1970-01-01"}`
	child := `{"resourceType":"Patient","id":"` + strangerMember + `","name":[{"family":"Childname"}],"birthDate":"2015-06-01"}`
	coverage := `{"resourceType":"Coverage","id":"c","contained":[` + strings.Replace(parent, `"id":"`+strangerMember+`"`, `"id":"parent"`, 1) + `],` +
		`"subscriber":{"reference":"#parent"},"policyHolder":{"reference":"#parent"},"beneficiary":{"reference":"Patient/` + strangerMember + `"}}`
	g := &Gateway{cfg: Config{SoR: newCensusSoR()}}
	for name, row := range map[string]struct {
		payload string
		want    string
	}{
		// The parent alone carries the member's number and the request no
		// Patient of the member's own: the member cannot be identified.
		"the parent alone":         {`{"prefetch":{"coverage":` + coverage + `}}`, ""},
		"the parent and the child": {`{"prefetch":{"patient":` + child + `,"coverage":` + coverage + `}}`, derivedPCI(strangerMember, "2015-06-01", "Childname")},
		"in a searchset":           {`{"prefetch":{"coverage":{"resourceType":"Bundle","type":"searchset","entry":[{"resource":` + coverage + `}]}}}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			wantNoParent(t, g, row.payload, row.want)
		})
	}
	// The same contained Patient named from anywhere but the party slots is
	// read as before: it is no party.
	notParty := strings.Replace(coverage, `"subscriber":{"reference":"#parent"},"policyHolder":{"reference":"#parent"},`, `"contract":[{"reference":"#parent"}],`, 1)
	if notParty == coverage {
		t.Fatal("fixture: the party slots were not found")
	}
	if d, ok := carriedPatientDemographics([]byte(`{"prefetch":{"coverage":`+notParty+`}}`), strangerMember); !ok || d.FamilyName != "Parentname" {
		t.Fatalf("a contained Patient that is no party: %+v %v", d, ok)
	}
	// One a party slot names is never read as the member, though another
	// element names it too, which the party rule reads as naming no party: the
	// walk cannot decide it is the member.
	alsoContract := strings.Replace(coverage, `"policyHolder":{"reference":"#parent"},`, `"contract":[{"reference":"#parent"}],`, 1)
	if d, ok := carriedPatientDemographics([]byte(`{"prefetch":{"coverage":`+alsoContract+`}}`), strangerMember); ok && d.FamilyName == "Parentname" {
		t.Fatalf("a contained Patient the subscriber names was read as the member: %+v", d)
	}
}

// A Coverage's party is no member of the request: the involved list names the
// patient the Coverage binds, never the parent its subscriber or policyHolder
// names (whose contained id is local), on every leg. A contained Patient that
// is no party is still read as before.
func TestCarriedMembersSkipACoveragesParty(t *testing.T) {
	coverage := `{"resourceType":"Coverage","id":"c","contained":[{"resourceType":"Patient","id":"parent","name":[{"family":"Parent"}]}],` +
		`"subscriber":{"reference":"#parent"},"policyHolder":{"reference":"#parent"},"beneficiary":{"reference":"Patient/m1"}}`
	payload := `{"resourceType":"Bundle","type":"collection","entry":[{"fullUrl":"urn:uuid:c1","resource":` + coverage + `}]}`
	for _, leg := range []string{"crd-order-select", "dtr-questionnaire-fetch", "pas-claim", "pas-claim-inquire"} {
		if got := carriedMembers([]byte(payload), leg); !slices.Equal(got, []string{"m1"}) {
			t.Fatalf("%s: members %v, want only the beneficiary", leg, got)
		}
		// A contained that is not a list is walked as before.
		odd := `{"resourceType":"Coverage","id":"c","contained":{"resourceType":"Patient","id":"x"},"subscriber":{"reference":"#x"},"beneficiary":{"reference":"Patient/m1"}}`
		if got := carriedMembers([]byte(odd), leg); !slices.Contains(got, "x") && !slices.Contains(got, "#x") {
			t.Fatalf("%s: an object-shaped contained Patient: members %v", leg, got)
		}
		notParty := strings.Replace(payload, `"policyHolder":{"reference":"#parent"},`, `"payor":[{"reference":"#parent"}],`, 1)
		if got := carriedMembers([]byte(notParty), leg); len(got) < 2 {
			t.Fatalf("%s: a contained Patient that is no party: members %v", leg, got)
		}
	}
}

// What a Coverage's party names is read like the rest of the request: the
// party's own identity names no member, but another patient it links to, or
// names in any other element, is involved, on every leg. Only the party is
// passed over, never the patients it names.
func TestCarriedMembersReadWhatACoveragesPartyNames(t *testing.T) {
	parent := func(members string) string {
		return `{"resourceType":"Coverage","id":"c","contained":[{"resourceType":"Patient","id":"parent",` + members +
			`"name":[{"family":"Parent"}]}],"subscriber":{"reference":"#parent"},"beneficiary":{"reference":"Patient/m1"}}`
	}
	bundle := func(coverage string) []byte {
		return []byte(`{"resourceType":"Bundle","type":"collection","entry":[{"fullUrl":"urn:uuid:c1","resource":` + coverage + `}]}`)
	}
	for name, members := range map[string]string{
		"a link to another patient":            `"link":[{"other":{"reference":"Patient/other"},"type":"seealso"}],`,
		"another patient in any other element": `"generalPractitioner":[{"reference":"Patient/other"}],`,
		"a versioned reference":                `"link":[{"other":{"reference":"Patient/other/_history/2"},"type":"seealso"}],`,
	} {
		for _, leg := range []string{"crd-order-select", "crd-order-dispatch", "dtr-questionnaire-fetch", "pas-claim", "pas-claim-update", "pas-claim-inquire"} {
			got := carriedMembers(bundle(parent(members)), leg)
			if !slices.Contains(got, "other") || !slices.Contains(got, "m1") {
				t.Fatalf("%s, %s: members %v, want the beneficiary and the patient the party names", name, leg, got)
			}
			for _, m := range got {
				if m == "parent" || m == "#parent" {
					t.Fatalf("%s, %s: the party itself is named a member: %v", name, leg, got)
				}
			}
		}
	}
	// A party that names no one adds no one.
	if got := carriedMembers(bundle(parent("")), "pas-claim"); !slices.Equal(got, []string{"m1"}) {
		t.Fatalf("a party naming no one: members %v, want only the beneficiary", got)
	}
}

// When the system of record names the patient by an id other than the
// request's, its Coverage read only routes, fenced to the system's own id
// alone, with the opt-in on or off. A dependent's Coverage there still
// carries its party, so a dependent member is routed (CDS Hooks and
// $questionnaire-package) and the parent is carried nowhere, while a
// dependent's Coverage whose beneficiary is the request's id (another patient
// in that system) is still refused, at every level.
func TestDependentCoverageRoutedWhenTheSystemNamesThePatientDifferently(t *testing.T) {
	t.Parallel()
	for name, slots := range dependentSlots {
		for _, enrich := range []bool{false, true} {
			for _, level := range allLevels {
				t.Run("cds-hooks/"+name+"/"+level.String()+optInLabel(enrich), func(t *testing.T) {
					s := namedDifferently(t)
					cov := strings.ReplaceAll(sorCoverage("cov-1", "00001"), "Patient/example", "Patient/pat-elsewhere")
					s.answer(t, "Coverage", searchPage(dependentOf(t, cov, "pat-elsewhere", slots)))
					env, rec, _ := levelIngressRowWith(t, s, level, ehrRequest(patientOnly), enrich)
					if rec.Code != http.StatusOK || env.routeHitCount() != 1 {
						t.Fatalf("answer %d %s", rec.Code, rec.Body.String())
					}
					if strings.Contains(string(sentRequest(t, env)), "MRN-9") {
						t.Fatal("the parent was carried in the request")
					}
				})
				t.Run("cds-hooks-request-id/"+name+"/"+level.String()+optInLabel(enrich), func(t *testing.T) {
					s := namedDifferently(t)
					s.answer(t, "Coverage", searchPage(dependentOf(t, sorCoverage("cov-1", "00001"), "example", slots)))
					env, rec, _ := levelIngressRowWith(t, s, level, ehrRequest(patientOnly), enrich)
					refusedBeforeTheNetwork(t, env, rec, http.StatusBadGateway, fillFencedOtherPatient)
				})
				t.Run("questionnaire-package/"+name+"/"+level.String()+optInLabel(enrich), func(t *testing.T) {
					s := newPrefetchSoR()
					s.sorID = "sor-9"
					cov := strings.ReplaceAll(sorCoverage("cov-1", shnsdk.CMSPayerIdentity.Value), "Patient/"+prefetchSoRID, "Patient/sor-9")
					s.answer(t, "Coverage", searchPage(dependentOf(t, cov, "sor-9", slots)))
					env, rec := dtrIngressRowWith(t, s, ehrParams(ehrOrderParam("sr1", prefetchMember), dtrQuestionnaire), level, enrich)
					if rec.Code != http.StatusOK || env.routeHitCount() != 1 {
						t.Fatalf("answer %d %s", rec.Code, rec.Body.String())
					}
					if strings.Contains(string(sentRequest(t, env)), "MRN-9") {
						t.Fatal("the parent was carried in the request")
					}
				})
				t.Run("questionnaire-package-request-id/"+name+"/"+level.String()+optInLabel(enrich), func(t *testing.T) {
					s := newPrefetchSoR()
					s.sorID = "sor-9"
					cov := strings.ReplaceAll(sorCoverage("cov-1", shnsdk.CMSPayerIdentity.Value), "Patient/"+prefetchSoRID, "Patient/"+prefetchMember)
					s.answer(t, "Coverage", searchPage(dependentOf(t, cov, prefetchMember, slots)))
					env, rec := dtrIngressRowWith(t, s, ehrParams(ehrOrderParam("sr1", prefetchMember), dtrQuestionnaire), level, enrich)
					refusedBeforeTheNetwork(t, env, rec, http.StatusBadGateway, fillFencedOtherPatient)
				})
			}
		}
	}
}
