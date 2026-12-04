package engine

import (
	"testing"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// RequesterHeader's value, one grammar for both roles: the participant's id
// alone when the registry attests no identifier for it, and each identifier
// as system|value, space-separated, in a quoted-string otherwise, a quote or
// a backslash escaped. A provider's organization identifiers and a payer's
// identities are written the same way, and each statement lists only its own
// role's.
func TestRequesterHeaderValue_OneGrammarForBothRoles(t *testing.T) {
	for _, c := range []struct {
		name string
		s    requesterStatement
		want string
	}{
		{"a provider with none", requesterStatement{id: "provider-x"}, "provider-x"},
		{"a payer with none", requesterStatement{id: "payer-x"}, "payer-x"},
		{"a provider's NPI", requesterStatement{id: "provider-x", providerIDs: []shnsdk.ProviderIdentifier{{System: "http://hl7.org/fhir/sid/us-npi", Value: "1234567893"}}},
			`provider-x; identifiers="http://hl7.org/fhir/sid/us-npi|1234567893"`},
		{"a provider's two NPIs", requesterStatement{id: "provider-x", providerIDs: []shnsdk.ProviderIdentifier{{System: "s1", Value: "v1"}, {System: "s2", Value: "v2"}}},
			`provider-x; identifiers="s1|v1 s2|v2"`},
		{"a payer's identity", requesterStatement{id: "payer-x", payerIDs: []shnsdk.PayerIdentifier{{System: "s1", Value: "v1"}}},
			`payer-x; identifiers="s1|v1"`},
		{"a payer's two identities", requesterStatement{id: "payer-x", payerIDs: []shnsdk.PayerIdentifier{{System: "s1", Value: "v1"}, {System: "s2", Value: "v2"}}},
			`payer-x; identifiers="s1|v1 s2|v2"`},
		{"a quote and a backslash, a provider's", requesterStatement{id: "provider-x", providerIDs: []shnsdk.ProviderIdentifier{{System: `s"q`, Value: `v\b`}}},
			`provider-x; identifiers="s\"q|v\\b"`},
		{"a quote and a backslash, a payer's", requesterStatement{id: "payer-x", payerIDs: []shnsdk.PayerIdentifier{{System: `s"q`, Value: `v\b`}}},
			`payer-x; identifiers="s\"q|v\\b"`},
	} {
		if got := c.s.header(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
