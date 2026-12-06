//go:build !shn_coreonly

package engine

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/SmartHealthNetwork/shn-gateway/connectors/smartauth"
	"github.com/golang-jwt/jwt/v5"
)

// crdProviderLegs is providerLegs' CRD legs, the legs crdLegHooks names.
func crdProviderLegs() []providerLeg {
	var crd []providerLeg
	for _, l := range providerLegs() {
		if _, ok := crdLegHooks[l.leg]; ok {
			crd = append(crd, l)
		}
	}
	return crd
}

// A CRD order-dispatch's hook call names the provider (§7 row 14), and the
// read of the payer's CDS service listing that chooses its service names no
// one, at every level: one read of the listing serves every CRD leg the
// payer's gateway carries while it holds it, never the one that started the
// read alone, so no sender is its own. (order-select reads the same listing,
// by the same call.)
func TestProviderLegs_CRDServiceListingNamesNoOne(t *testing.T) {
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			p := newLevelPayer(t, level)
			attestNPI(t, p, providerLegNPI)
			ans := p.send(t, "crd-order-dispatch", "", []byte(crdDispatchRequest))
			if p.partner.listingHeader == nil || p.partner.lastPath != crdDispatchPath {
				t.Fatalf("answer %d %.300s; the payer's system was asked %q, listing read %v: want the listing read and the hook call to %s, or the row would be vacuous", ans.status, ans.body, p.partner.lastPath, p.partner.listingHeader != nil, crdDispatchPath)
			}
			if v := p.partner.listingHeader.Values(RequesterHeader); len(v) != 0 {
				t.Fatalf("the CDS service listing read carried %s %q, want none", RequesterHeader, v)
			}
			want := p.requester.ID + `; identifiers="http://hl7.org/fhir/sid/us-npi|` + providerLegNPI + `"`
			if v := p.partner.lastHeader.Values(RequesterHeader); len(v) != 1 || v[0] != want {
				t.Fatalf("the hook call carried %s %q, want exactly %q", RequesterHeader, v, want)
			}
		})
	}
}

// zeroReader is a jti source that gives the same bytes on every read, so two
// JWTs minted at one instant for one URL differ only in their signatures.
type zeroReader struct{}

func (zeroReader) Read(b []byte) (int, error) {
	clear(b)
	return len(b), nil
}

// The CDS client JWT a payer's gateway signs its CRD hook calls with stays its
// own credential (§7 row 14): the provider's statement on the call changes
// nothing in the JWT's header or claims, so nothing in its signing input, at
// every level. A hook call made under the statement and the same call made
// with none, at one instant with one jti source, carry JWTs whose signing
// inputs are equal, and each verifies against the gateway's key.
func TestProviderLegs_CRDClientJWTIsTheGatewaysOwn(t *testing.T) {
	pk, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := smartauth.NewCDSClientKey("ES384", pk, "")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	for _, level := range allLevels {
		for _, l := range crdProviderLegs() {
			t.Run(level.String()+"/"+l.name, func(t *testing.T) {
				cds, err := smartauth.NewClientJWTHTTPClient(key, smartauth.ClientJWTConfig{
					Issuer: func() (string, bool) { return "https://payer-gw.example", true },
					JKU:    func() string { return "https://payer-gw.example/cds-client/jwks.json" },
					Now:    func() time.Time { return at },
					Rand:   zeroReader{},
				})
				if err != nil {
					t.Fatal(err)
				}
				p := newLevelPayer(t, level, WithCDSClient(cds))
				attestNPI(t, p, providerLegNPI)
				body := l.body(t)

				ans := p.send(t, l.leg, l.operation, body)
				if p.partner.lastPath != l.path || len(p.partner.lastHeader.Values(RequesterHeader)) != 1 {
					t.Fatalf("answer %d %.300s; the hook call went to %q with %s %q: want it to %s naming the provider, or the row would be vacuous", ans.status, ans.body, p.partner.lastPath, RequesterHeader, p.partner.lastHeader.Values(RequesterHeader), l.path)
				}
				stated := p.partner.lastHeader.Get("Authorization")

				n := p.g.cfg.Responder.(*nativeResponder)
				if res, err := n.Handle(context.Background(), l.leg, "c", p.pci, body); err != nil || res.Status != 0 {
					t.Fatalf("the same hook call with no statement: err=%v status=%d msg=%s", err, res.Status, res.Message)
				}
				if p.partner.lastPath != l.path || len(p.partner.lastHeader.Values(RequesterHeader)) != 0 {
					t.Fatalf("the control went to %q with %s %q: want it to %s naming no one", p.partner.lastPath, RequesterHeader, p.partner.lastHeader.Values(RequesterHeader), l.path)
				}
				plain := p.partner.lastHeader.Get("Authorization")

				signed := func(name, auth string) string {
					raw, ok := strings.CutPrefix(auth, "Bearer ")
					if !ok {
						t.Fatalf("%s: Authorization %q, want a client JWT", name, auth)
					}
					if _, err := jwt.Parse(raw, func(*jwt.Token) (any, error) { return &pk.PublicKey, nil }, jwt.WithValidMethods([]string{"ES384"}), jwt.WithTimeFunc(func() time.Time { return at })); err != nil {
						t.Fatalf("%s: the JWT does not verify against the gateway's key: %v", name, err)
					}
					return raw[:strings.LastIndex(raw, ".")]
				}
				if a, b := signed("under the statement", stated), signed("with none", plain); a != b {
					t.Fatalf("the statement changed the JWT's signing input:\n under the statement %s\n with none           %s", a, b)
				}
			})
		}
	}
}
