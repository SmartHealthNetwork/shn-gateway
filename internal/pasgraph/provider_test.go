package pasgraph

import (
	"slices"
	"strings"
	"testing"
)

// providerBundle is a PAS request Bundle whose Claim names provider (the JSON
// of Claim.provider, or "" for none) beside the entries given.
func providerBundle(provider string, entries ...string) []byte {
	return providerBundleRaw(provider, "", entries...)
}

// providerBundleRaw is providerBundle with more appended to the Claim's
// members.
func providerBundleRaw(provider, more string, entries ...string) []byte {
	claim := `{"fullUrl":"http://ehr.example/fhir/Claim/c1","resource":{"resourceType":"Claim","id":"c1"`
	if provider != "" {
		claim += `,"provider":` + provider
	}
	claim += more + `}}`
	return []byte(`{"resourceType":"Bundle","type":"collection","entry":[` + strings.Join(append([]string{claim}, entries...), ",") + `]}`)
}

// containedBundle is providerBundle whose Claim contains the resources given
// before an "" and is followed by the entries given after it.
func containedBundle(provider string, rest ...string) []byte {
	contained, entries := rest, []string(nil)
	if i := slices.Index(rest, ""); i >= 0 {
		contained, entries = rest[:i], rest[i+1:]
	}
	return providerBundleRaw(provider, `,"contained":[`+strings.Join(contained, ",")+`]`, entries...)
}

// cOrg is an Organization a resource contains, its NPI one no entry states.
const cOrg = `{"resourceType":"Organization","id":"o1","identifier":[{"system":"http://hl7.org/fhir/sid/us-npi","value":"3333333333"}]}`

const (
	orgA     = `{"fullUrl":"http://ehr.example/fhir/Organization/oa","resource":{"resourceType":"Organization","id":"oa","identifier":[{"system":"http://hl7.org/fhir/sid/us-npi","value":"1111111111"},{"system":"urn:oid:2.16.840.1.113883.4.4","value":"TIN-1"}]}}`
	orgNoNPI = `{"fullUrl":"http://ehr.example/fhir/Organization/on","resource":{"resourceType":"Organization","id":"on","identifier":[{"system":"urn:oid:2.16.840.1.113883.4.4","value":"TIN-1"}]}}`
	roleA    = `{"fullUrl":"http://ehr.example/fhir/PractitionerRole/ra","resource":{"resourceType":"PractitionerRole","id":"ra","identifier":[{"system":"http://hl7.org/fhir/sid/us-npi","value":"2222222222"}],"organization":{"reference":"Organization/oa"}}}`
	roleNone = `{"fullUrl":"http://ehr.example/fhir/PractitionerRole/rn","resource":{"resourceType":"PractitionerRole","id":"rn","identifier":[{"system":"http://hl7.org/fhir/sid/us-npi","value":"2222222222"}]}}`
	pract    = `{"fullUrl":"http://ehr.example/fhir/Practitioner/p1","resource":{"resourceType":"Practitioner","id":"p1"}}`
)

// The provider organization a PAS request's Claim names, read by structure, an
// entry of the Bundle or a resource contained (#<id>) alike: an
// Organization's own NPIs; through a PractitionerRole, its organization's,
// never the role's own; nothing to compare where the Claim states no
// organization NPI, or names it by an identifier alone; unreadable where the
// provider or what it reaches cannot be read.
func TestClaimProviderNPIs(t *testing.T) {
	for _, c := range []struct {
		name string
		raw  []byte
		npis []string
		read ProviderRead
	}{
		{"an Organization, relative", providerBundle(`{"reference":"Organization/oa"}`, orgA), []string{"1111111111"}, ProviderStated},
		{"an Organization, absolute", providerBundle(`{"reference":"http://ehr.example/fhir/Organization/oa"}`, orgA), []string{"1111111111"}, ProviderStated},
		{"a PractitionerRole's organization, never its own NPI", providerBundle(`{"reference":"PractitionerRole/ra"}`, roleA, orgA), []string{"1111111111"}, ProviderStated},
		{"no provider", providerBundle(""), nil, ProviderStatesNone},
		{"an identifier alone", providerBundle(`{"identifier":{"system":"http://hl7.org/fhir/sid/us-npi","value":"1111111111"}}`), nil, ProviderStatesNone},
		{"a reference to no entry", providerBundle(`{"reference":"Organization/missing"}`, orgA), nil, ProviderStatesNone},
		{"a contained Organization", containedBundle(`{"reference":"#o1"}`, cOrg), []string{"3333333333"}, ProviderStated},
		{"a contained PractitionerRole's contained organization, never its own NPI", containedBundle(`{"reference":"#r1"}`, cOrg, `{"resourceType":"PractitionerRole","id":"r1","identifier":[{"system":"http://hl7.org/fhir/sid/us-npi","value":"2222222222"}],"organization":{"reference":"#o1"}}`), []string{"3333333333"}, ProviderStated},
		{"a contained PractitionerRole's organization in the Bundle", containedBundle(`{"reference":"#r1"}`, `{"resourceType":"PractitionerRole","id":"r1","organization":{"reference":"Organization/oa"}}`, "", orgA), []string{"1111111111"}, ProviderStated},
		{"a PractitionerRole entry's own contained organization", providerBundle(`{"reference":"PractitionerRole/rc"}`, `{"fullUrl":"http://ehr.example/fhir/PractitionerRole/rc","resource":{"resourceType":"PractitionerRole","id":"rc","contained":[`+cOrg+`],"organization":{"reference":"#o1"}}}`), []string{"3333333333"}, ProviderStated},
		{"a contained reference to no contained resource", containedBundle(`{"reference":"#o9"}`, cOrg), nil, ProviderStatesNone},
		{"a contained reference, nothing contained", providerBundle(`{"reference":"#o1"}`), nil, ProviderStatesNone},
		{"a contained Organization with no NPI", containedBundle(`{"reference":"#o1"}`, `{"resourceType":"Organization","id":"o1"}`), nil, ProviderStatesNone},
		{"a contained PractitionerRole with no organization", containedBundle(`{"reference":"#r1"}`, `{"resourceType":"PractitionerRole","id":"r1"}`), nil, ProviderStatesNone},
		{"the Claim itself (#)", containedBundle(`{"reference":"#"}`, cOrg), nil, ProviderUnreadable},
		{"a contained list that is not one", providerBundleRaw(`{"reference":"#o1"}`, `,"contained":{"resourceType":"Organization","id":"o1"}`), nil, ProviderUnreadable},
		{"two contained resources of the id", containedBundle(`{"reference":"#o1"}`, cOrg, cOrg), nil, ProviderUnreadable},
		{"a contained resource of the id naming no type", containedBundle(`{"reference":"#o1"}`, `{"id":"o1"}`), nil, ProviderUnreadable},
		{"a contained element that is not an object, skipped", containedBundle(`{"reference":"#o1"}`, `"o1"`, cOrg), []string{"3333333333"}, ProviderStated},
		{"a contained Practitioner", containedBundle(`{"reference":"#p1"}`, `{"resourceType":"Practitioner","id":"p1"}`), nil, ProviderUnreadable},
		{"a contained PractitionerRole whose organization is a PractitionerRole", containedBundle(`{"reference":"#r1"}`, `{"resourceType":"PractitionerRole","id":"r1","organization":{"reference":"#r1"}}`), nil, ProviderUnreadable},
		{"a PractitionerRole with no organization", providerBundle(`{"reference":"PractitionerRole/rn"}`, roleNone), nil, ProviderStatesNone},
		{"a PractitionerRole whose organization is no entry", providerBundle(`{"reference":"PractitionerRole/ra"}`, roleA), nil, ProviderStatesNone},
		{"an Organization with no NPI", providerBundle(`{"reference":"Organization/on"}`, orgNoNPI), nil, ProviderStatesNone},
		{"an Organization with no identifier", providerBundle(`{"reference":"Organization/ox"}`, `{"fullUrl":"http://ehr.example/fhir/Organization/ox","resource":{"resourceType":"Organization","id":"ox"}}`), nil, ProviderStatesNone},
		{"a provider that is not a reference", providerBundle(`"Organization/oa"`, orgA), nil, ProviderUnreadable},
		{"a reference that is not a string", providerBundle(`{"reference":7}`, orgA), nil, ProviderUnreadable},
		{"an identifier that is not one", providerBundle(`{"identifier":[]}`), nil, ProviderUnreadable},
		{"a reference to a Practitioner", providerBundle(`{"reference":"Practitioner/p1"}`, pract), nil, ProviderUnreadable},
		{"an organization that is a PractitionerRole", providerBundle(`{"reference":"PractitionerRole/rx"}`, `{"fullUrl":"http://ehr.example/fhir/PractitionerRole/rx","resource":{"resourceType":"PractitionerRole","id":"rx","organization":{"reference":"PractitionerRole/rx"}}}`), nil, ProviderUnreadable},
		{"identifiers that are not a list", providerBundle(`{"reference":"Organization/oy"}`, `{"fullUrl":"http://ehr.example/fhir/Organization/oy","resource":{"resourceType":"Organization","id":"oy","identifier":{"system":"http://hl7.org/fhir/sid/us-npi","value":"1"}}}`), nil, ProviderUnreadable},
		{"an NPI whose value is not a string", providerBundle(`{"reference":"Organization/oz"}`, `{"fullUrl":"http://ehr.example/fhir/Organization/oz","resource":{"resourceType":"Organization","id":"oz","identifier":[{"system":"http://hl7.org/fhir/sid/us-npi","value":1}]}}`), nil, ProviderUnreadable},
		{"an Organization entry whose resource is not an object", providerBundle(`{"reference":"Organization/ob"}`, `{"fullUrl":"http://ehr.example/fhir/Organization/ob","resource":"Organization/ob"}`), nil, ProviderUnreadable},
		{"an entry whose resource names no type", providerBundle(`{"reference":"Organization/ob"}`, `{"fullUrl":"http://ehr.example/fhir/Organization/ob","resource":{"id":"ob"}}`), nil, ProviderUnreadable},
		{"a PractitionerRole's organization whose resource does not parse", providerBundle(`{"reference":"PractitionerRole/ra"}`, roleA, `{"fullUrl":"http://ehr.example/fhir/Organization/oa","resource":["x"]}`), nil, ProviderUnreadable},
		{"an Organization repeated under its identity", providerBundle(`{"reference":"Organization/oa"}`, orgA, orgA), nil, ProviderUnreadable},
		{"two Claims", []byte(`{"resourceType":"Bundle","type":"collection","entry":[{"fullUrl":"http://ehr.example/fhir/Claim/c1","resource":{"resourceType":"Claim","id":"c1"}},{"fullUrl":"http://ehr.example/fhir/Claim/c2","resource":{"resourceType":"Claim","id":"c2"}}]}`), nil, ProviderUnreadable},
		{"no Claim", []byte(`{"resourceType":"Bundle","type":"collection","entry":[` + orgA + `]}`), nil, ProviderUnreadable},
		{"not a Bundle", []byte(`{"resourceType":"Claim"}`), nil, ProviderUnreadable},
		{"not JSON", []byte(`{`), nil, ProviderUnreadable},
	} {
		npis, read := ClaimProviderNPIs(c.raw)
		if read != c.read || !slices.Equal(npis, c.npis) {
			t.Errorf("%s: %v %v, want %v %v", c.name, npis, read, c.npis, c.read)
		}
	}
}
