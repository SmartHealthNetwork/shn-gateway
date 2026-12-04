package engine

import (
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"
	"time"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// A token signed with a custodian verifies through the gateway's own verify
// path and is carried as signed: the gateway holds it as the pinned SDK's
// Token, carries it in the envelope through tokenJSON, and the recipient
// decodes and verifies what it carried. A release whose Token has no Custodian
// drops the field on that decode and re-encode, and the signature then fails,
// which the control row shows by dropping it by hand. That the network's
// signed bytes match the SDK's is test/sdkparity's TestTokenCustodianParity.
func TestTokenCustodian_CarriedAsSigned(t *testing.T) {
	priv := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	pub := priv.Public().(ed25519.PublicKey)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	minted := signTestToken(shnsdk.Token{
		Frame:         "fqs.federated-query",
		Operation:     "federated-query-submit",
		Subject:       "pci:custodian-carry",
		CorrelationID: "corr-custodian",
		Holder:        "provider",
		PayloadHash:   "h",
		Expiry:        now.Add(time.Minute),
		Custodian:     "facility-a",
	}, priv)
	verify := func(tok shnsdk.Token) error {
		return verifyBoundWant(tok, pub, now, "fqs.federated-query", "federated-query-submit", "corr-custodian", "provider", subjectIs("pci:custodian-carry"), "h")
	}

	carried, err := tokenJSON(minted)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(carried, `"custodian":"facility-a"`) {
		t.Fatalf("the carried token lost its custodian: %s", carried)
	}
	var received shnsdk.Token
	if err := json.Unmarshal([]byte(carried), &received); err != nil {
		t.Fatal(err)
	}
	if received.Custodian != "facility-a" {
		t.Fatalf("custodian = %q after decode, want facility-a", received.Custodian)
	}
	if err := verify(received); err != nil {
		t.Fatalf("the carried token does not verify: %v", err)
	}

	// Control: the same token with its custodian dropped, as a release
	// without the field re-encodes it, no longer verifies.
	var m map[string]any
	if err := json.Unmarshal([]byte(carried), &m); err != nil {
		t.Fatal(err)
	}
	delete(m, "custodian")
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var dropped shnsdk.Token
	if err := json.Unmarshal(b, &dropped); err != nil {
		t.Fatal(err)
	}
	if err := verify(dropped); err == nil {
		t.Fatal("a token whose custodian was dropped still verifies; the row proves nothing")
	}
}
