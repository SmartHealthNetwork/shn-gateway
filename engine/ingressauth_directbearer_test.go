//go:build !shn_coreonly

package engine

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// UDAP B2B direct-bearer: the ingress accepts a config-registered client's self-signed
// private_key_jwt presented DIRECTLY as the Authorization bearer (the form br-provider's
// BFF sends), verified per-call against the registered key.

func rsaTestClientKey(t *testing.T) (*rsa.PrivateKey, []byte) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatalf("marshal rsa pub: %v", err)
	}
	return k, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

func signJWT(t *testing.T, method jwt.SigningMethod, key any, claims jwt.MapClaims) string {
	t.Helper()
	s, err := jwt.NewWithClaims(method, claims).SignedString(key)
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return s
}

// directBearerPath is the route directBearerReq calls, and the aud directClaims
// tokens in these tests name.
const directBearerPath = "/cds-services/order-sign-crd"

// directBearerReq builds an ingress request to directBearerPath carrying the JWT as
// a direct bearer.
func directBearerReq(jwtStr string) *http.Request {
	return directBearerReqAt(directBearerPath, jwtStr)
}

// directBearerReqAt builds an ingress request to path carrying the JWT as a direct
// bearer.
func directBearerReqAt(path, jwtStr string) *http.Request {
	r, _ := http.NewRequest(http.MethodPost, testIngressBaseURL+path, nil)
	r.Header.Set("Authorization", "Bearer "+jwtStr)
	return r
}

// directJTIs numbers the jti directClaims gives each token: the ingress takes a
// jti once, and the tests' clock is fixed.
var directJTIs atomic.Int64

// directClaims is a valid direct-bearer claim set, FAITHFUL to br-provider's real CDS
// client JWT (CdsClientJwtService, which mints one per call): iss = client_id, aud =
// the URL of the ingress ENDPOINT called, a jti of its own, exp within the 5-min cap,
// and crucially NO sub (br-provider omits it).
func directClaims(clientID, aud string, now time.Time) jwt.MapClaims {
	return jwt.MapClaims{
		"iss": clientID, "aud": aud,
		"jti": fmt.Sprintf("dbjti-%s-%d", now.Format("150405.000000"), directJTIs.Add(1)),
		"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
	}
}

func TestDirectBearer_Accepted_ES384(t *testing.T) {
	key, pub := newTestClientKey(t)
	s := newTestAuthServer(t, "br-provider", pub, "ES384")
	now := ingressFixedClock()()
	aud := testIngressBaseURL + "/cds-services/order-sign-crd"
	tok := signJWT(t, jwt.SigningMethodES384, key, directClaims("br-provider", aud, now))
	if _, ok, _ := s.verifyDirectBearer(directBearerReq(tok)); !ok {
		t.Fatal("valid ES384 direct bearer rejected")
	}
}

func TestDirectBearer_Accepted_RS384(t *testing.T) {
	key, pub := rsaTestClientKey(t)
	s := newTestAuthServer(t, "br-provider", pub, "RS384") // br-provider is RSA
	now := ingressFixedClock()()
	aud := testIngressBaseURL + "/Questionnaire/$questionnaire-package"
	tok := signJWT(t, jwt.SigningMethodRS384, key, directClaims("br-provider", aud, now))
	if _, ok, _ := s.verifyDirectBearer(directBearerReqAt("/Questionnaire/$questionnaire-package", tok)); !ok {
		t.Fatal("valid RS384 direct bearer rejected")
	}
}

// The two bearer forms are disjoint: an issued ephemeral bearer must NOT pass
// the direct path (it has no iss), and a direct bearer must NOT pass verifyBearer.
func TestDirectBearer_Disjoint(t *testing.T) {
	key, pub := newTestClientKey(t)
	s := newTestAuthServer(t, "br-provider", pub, "ES384")
	now := ingressFixedClock()()

	// The issued form, minted the way handleToken mints it: the signing key is resolved
	// from the store first, then the bearer is signed with it.
	kid, signKey, err := s.keys.SigningKey(now)
	if err != nil {
		t.Fatal(err)
	}
	issued, err := signBearer(kid, signKey, "br-provider", ingressScope, s.baseURL, now)
	if err != nil {
		t.Fatal(err)
	}
	issuedReq, _ := http.NewRequest(http.MethodPost, testIngressBaseURL+"/cds-services/x", nil)
	issuedReq.Header.Set("Authorization", "Bearer "+issued)
	if _, ok, _ := s.verifyDirectBearer(issuedReq); ok {
		t.Error("issued ephemeral bearer wrongly accepted by the direct path (it has no iss)")
	}

	aud := testIngressBaseURL + "/cds-services/order-sign-crd"
	direct := signJWT(t, jwt.SigningMethodES384, key, directClaims("br-provider", aud, now))
	if _, ok, unavailable := s.verifyBearer(directBearerReq(direct)); ok || unavailable {
		t.Errorf("direct bearer through verifyBearer = ok:%v unavailable:%v; want a plain refusal (foreign key, not a store outage)", ok, unavailable)
	}
}

// The rejection table — every guard ships its rejection test.
func TestDirectBearer_Rejections(t *testing.T) {
	t.Parallel()
	key, pub := newTestClientKey(t)
	wrongKey, _ := newTestClientKey(t)
	s := newTestAuthServer(t, "br-provider", pub, "ES384")
	now := ingressFixedClock()()
	goodAud := testIngressBaseURL + "/cds-services/order-sign-crd"

	es := func(c jwt.MapClaims) string { return signJWT(t, jwt.SigningMethodES384, key, c) }

	rows := []struct {
		name string
		tok  string
	}{
		{"unknown client", es(directClaims("stranger", goodAud, now))},
		{"wrong key", signJWT(t, jwt.SigningMethodES384, wrongKey, directClaims("br-provider", goodAud, now))},
		{"alg confusion (RS384 token vs ES384 reg)", func() string {
			rk, _ := rsaTestClientKey(t)
			return signJWT(t, jwt.SigningMethodRS384, rk, directClaims("br-provider", goodAud, now))
		}()},
		// THE load-bearing aud case: suffix-of-authority bypass MUST be rejected.
		{"aud suffix-of-authority", es(directClaims("br-provider", testIngressBaseURL+".evil.com/x", now))},
		{"aud foreign", es(directClaims("br-provider", "https://evil/cds-services/x", now))},
		// The aud names the URL called, never a prefix of it.
		{"aud the base only", es(directClaims("br-provider", testIngressBaseURL, now))},
		{"aud the base with a slash", es(directClaims("br-provider", testIngressBaseURL+"/", now))},
		{"aud discovery, at a hook", es(directClaims("br-provider", testIngressBaseURL+"/cds-services", now))},
		{"aud another hook", es(directClaims("br-provider", testIngressBaseURL+"/cds-services/order-select-crd", now))},
		{"aud a path the called one extends", es(directClaims("br-provider", testIngressBaseURL+"/cds-services/order-sign", now))},
		{"aud the called path extended", es(directClaims("br-provider", testIngressBaseURL+directBearerPath+"x", now))},
		{"aud under the called path", es(directClaims("br-provider", testIngressBaseURL+directBearerPath+"/x", now))},
		{"aud the called path with a query", es(directClaims("br-provider", testIngressBaseURL+directBearerPath+"?x=1", now))},
		{"aud another base, the called path", es(directClaims("br-provider", "https://other-ingress.test"+directBearerPath, now))},
		{"aud another scheme, the called path", es(directClaims("br-provider", "http://shn-ingress.test"+directBearerPath, now))},
		{"alg none", unsignedNone(directClaims("br-provider", goodAud, now))},
		{"jti over the record's bound", es(func() jwt.MapClaims {
			c := directClaims("br-provider", goodAud, now)
			c["jti"] = string(make([]byte, MaxReplayKeyBytes+1))
			return c
		}())},
		{"aud missing", es(jwt.MapClaims{
			"iss": "br-provider", "sub": "br-provider", "jti": "j1",
			"iat": now.Unix(), "exp": now.Add(time.Minute).Unix(),
		})},
		{"iss != sub", es(jwt.MapClaims{
			"iss": "br-provider", "sub": "someone-else", "aud": goodAud, "jti": "j2",
			"iat": now.Unix(), "exp": now.Add(time.Minute).Unix(),
		})},
		{"expired", es(jwt.MapClaims{
			"iss": "br-provider", "sub": "br-provider", "aud": goodAud, "jti": "j3",
			"iat": now.Add(-10 * time.Minute).Unix(), "exp": now.Add(-time.Minute).Unix(),
		})},
		{"exp too long", es(jwt.MapClaims{
			"iss": "br-provider", "sub": "br-provider", "aud": goodAud, "jti": "j4",
			"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		})},
		{"missing jti", es(jwt.MapClaims{
			"iss": "br-provider", "sub": "br-provider", "aud": goodAud,
			"iat": now.Unix(), "exp": now.Add(time.Minute).Unix(),
		})},
	}
	for _, row := range rows {
		if _, ok, _ := s.verifyDirectBearer(directBearerReq(row.tok)); ok {
			t.Errorf("%s: direct bearer wrongly ACCEPTED", row.name)
		}
	}
}

// unsignedNone is claims as an unsecured JWT: "alg": "none" and no signature.
func unsignedNone(claims jwt.MapClaims) string {
	tok, err := jwt.NewWithClaims(jwt.SigningMethodNone, claims).SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		panic(err)
	}
	return tok
}

// The aud a direct bearer must name is the URL called: the config base plus the
// path, as sent or as decoded (they name the same URL), at every route shape the
// ingress serves.
func TestDirectBearer_AudIsTheURLCalled(t *testing.T) {
	key, pub := newTestClientKey(t)
	s := newTestAuthServer(t, "br-provider", pub, "ES384")
	now := ingressFixedClock()()
	for _, row := range []struct{ called, aud string }{
		{"/cds-services", "/cds-services"},
		{"/cds-services/order-sign-crd", "/cds-services/order-sign-crd"},
		{"/Questionnaire/$questionnaire-package", "/Questionnaire/$questionnaire-package"},
		{"/Claim/$submit", "/Claim/$submit"},
		{"/Claim/%24submit", "/Claim/%24submit"},
		{"/Claim/%24submit", "/Claim/$submit"},
		{"/cdex/payer/payer%2Fa", "/cdex/payer/payer%2Fa"},
		{"/cdex/payer/payer%2Fa", "/cdex/payer/payer%2fa"},
		{"/cdex/payer/payer-a", "/cdex/payer/payer%2Da"},
	} {
		tok := signJWT(t, jwt.SigningMethodES384, key, directClaims("br-provider", testIngressBaseURL+row.aud, now))
		if _, ok, _ := s.verifyDirectBearer(directBearerReqAt(row.called, tok)); !ok {
			t.Errorf("aud %s at %s refused", row.aud, row.called)
		}
	}
	// A route's aud is no credential at another.
	for _, row := range []struct{ called, aud string }{
		{"/cds-services/order-sign-crd", "/cds-services"},
		{"/Claim/$submit", "/cds-services/order-sign-crd"},
		{"/Claim/$inquire", "/Claim/$submit"},
		{"/cdex/payer/payer%2Fa", "/cdex/payer/payer/a"},
		{"/cdex/payer/payer/a", "/cdex/payer/payer%2Fa"},
		{"/Claim/$submit", "/Claim/%2"},
		{"/Claim/$submit", "/Claim/$submit%"},
		{"/Claim/$submit", "/Claim/%24submit%3Fx"},
		{"/Claim/$submit", "/Claim/$submit#x"},
	} {
		tok := signJWT(t, jwt.SigningMethodES384, key, directClaims("br-provider", testIngressBaseURL+row.aud, now))
		if _, ok, _ := s.verifyDirectBearer(directBearerReqAt(row.called, tok)); ok {
			t.Errorf("aud %s accepted at %s", row.aud, row.called)
		}
	}
}

// A direct bearer's jti is taken once per client: the same token again, at
// the same route or another its aud does not name, is refused, whether or not the
// first was admitted; a token refused for another reason spends nothing, and
// another client's use of the same jti is its own.
func TestDirectBearer_JTISingleUse(t *testing.T) {
	key, pub := newTestClientKey(t)
	s := newTestAuthServer(t, "br-provider", pub, "ES384")
	now := ingressFixedClock()()
	aud := testIngressBaseURL + directBearerPath
	tok := signJWT(t, jwt.SigningMethodES384, key, directClaims("br-provider", aud, now))
	if _, ok, _ := s.verifyDirectBearer(directBearerReq(tok)); !ok {
		t.Fatal("first presentation refused")
	}
	if _, ok, unavailable := s.verifyDirectBearer(directBearerReq(tok)); ok || unavailable {
		t.Errorf("the same jti again at the same route: ok=%v unavailable=%v, want a refusal", ok, unavailable)
	}

	// The same jti in a token naming a second route: refused there too.
	claims := directClaims("br-provider", testIngressBaseURL+"/Claim/$submit", now)
	claims["jti"] = "shared-jti"
	first := directClaims("br-provider", aud, now)
	first["jti"] = "shared-jti"
	if _, ok, _ := s.verifyDirectBearer(directBearerReq(signJWT(t, jwt.SigningMethodES384, key, first))); !ok {
		t.Fatal("first use of shared-jti refused")
	}
	if _, ok, _ := s.verifyDirectBearer(directBearerReqAt("/Claim/$submit", signJWT(t, jwt.SigningMethodES384, key, claims))); ok {
		t.Error("the same jti at a second route was accepted")
	}

	// Refused for its aud first: the jti is not spent, and the client's token for
	// the right URL with it is still admitted.
	wrong := directClaims("br-provider", testIngressBaseURL+"/cds-services", now)
	wrong["jti"] = "unspent-jti"
	if _, ok, _ := s.verifyDirectBearer(directBearerReq(signJWT(t, jwt.SigningMethodES384, key, wrong))); ok {
		t.Fatal("wrong aud accepted")
	}
	right := directClaims("br-provider", aud, now)
	right["jti"] = "unspent-jti"
	if _, ok, _ := s.verifyDirectBearer(directBearerReq(signJWT(t, jwt.SigningMethodES384, key, right))); !ok {
		t.Error("a jti a refused token carried was spent")
	}
}

// The jti is recorded per client: two clients' tokens with one jti are each
// admitted once.
func TestDirectBearer_JTIIsPerClient(t *testing.T) {
	keyA, pubA := newTestClientKey(t)
	keyB, pubB := newTestClientKey(t)
	keys, err := newEphemeralKeyStore()
	if err != nil {
		t.Fatal(err)
	}
	s, err := newIngressAuthServer(testIngressBaseURL, map[string]IngressClientRegistration{
		"client-a": {Alg: "ES384", PublicKeyPEM: pubA, Scopes: []string{ingressScope}},
		"client-b": {Alg: "ES384", PublicKeyPEM: pubB, Scopes: []string{ingressScope}},
	}, ingressFixedClock(), keys, NewInMemoryReplayStore())
	if err != nil {
		t.Fatal(err)
	}
	now := ingressFixedClock()()
	for _, c := range []struct {
		id  string
		key any
	}{{"client-a", keyA}, {"client-b", keyB}} {
		claims := directClaims(c.id, testIngressBaseURL+directBearerPath, now)
		claims["jti"] = "one-jti"
		tok := signJWT(t, jwt.SigningMethodES384, c.key, claims)
		if _, ok, _ := s.verifyDirectBearer(directBearerReq(tok)); !ok {
			t.Errorf("%s: its own first use of one-jti refused", c.id)
		}
		if _, ok, _ := s.verifyDirectBearer(directBearerReq(tok)); ok {
			t.Errorf("%s: its second use of one-jti accepted", c.id)
		}
	}
}

// A one-time-use record that cannot be confirmed is unavailable, never a refusal
// of the credential (unknown is not empty), and is counted against the replay
// store. The token is not admitted either.
func TestDirectBearer_ReplayStoreOutageIsUnavailable(t *testing.T) {
	key, pub := newTestClientKey(t)
	s := newTestAuthServer(t, "br-provider", pub, "ES384")
	store := &outageReplayStore{inner: s.replay, down: true}
	s.replay = store
	var counted []string
	s.storeErr = func(name string) { counted = append(counted, name) }
	now := ingressFixedClock()()
	tok := signJWT(t, jwt.SigningMethodES384, key, directClaims("br-provider", testIngressBaseURL+directBearerPath, now))
	if _, ok, unavailable := s.verifyDirectBearer(directBearerReq(tok)); ok || !unavailable {
		t.Fatalf("replay store down: ok=%v unavailable=%v, want unavailable", ok, unavailable)
	}
	if len(counted) != 1 || counted[0] != storeErrReplay {
		t.Errorf("store errors counted = %v, want [%s]", counted, storeErrReplay)
	}
	// A token refused before the record never asks the store, so it is a plain
	// refusal even while the store is down.
	calls := store.calls
	bad := signJWT(t, jwt.SigningMethodES384, key, directClaims("br-provider", testIngressBaseURL, now))
	if _, ok, unavailable := s.verifyDirectBearer(directBearerReq(bad)); ok || unavailable || store.calls != calls {
		t.Errorf("wrong aud with the store down: ok=%v unavailable=%v store calls %d -> %d, want a refusal that asks nothing", ok, unavailable, calls, store.calls)
	}

}

// One call is verified once: a handler that asks again on the same call is
// answered the same, and the token's jti is spent for that call only once.
func TestDirectBearer_OneCallIsVerifiedOnce(t *testing.T) {
	key, pub := newTestClientKey(t)
	s := newTestAuthServer(t, "br-provider", pub, "ES384")
	now := ingressFixedClock()()
	tok := signJWT(t, jwt.SigningMethodES384, key, directClaims("br-provider", testIngressBaseURL+directBearerPath, now))
	var r *http.Request
	withIngressCaller(func(_ http.ResponseWriter, req *http.Request) { r = req })(nil, directBearerReq(tok))
	for i := range 3 {
		if client, ok, _ := s.verifyDirectBearer(r); !ok || client != "br-provider" {
			t.Fatalf("ask %d on one call: client=%q ok=%v", i+1, client, ok)
		}
	}
	// A second call with the same token is a replay.
	var again *http.Request
	withIngressCaller(func(_ http.ResponseWriter, req *http.Request) { again = req })(nil, directBearerReq(tok))
	if _, ok, _ := s.verifyDirectBearer(again); ok {
		t.Error("the same token on a second call was accepted")
	}
}

// The direct bearer's half of the one-time-use key bound (MaxReplayKeyBytes):
// an over-long jti is the client's own field, refused as a bad credential
// before the record is asked, with no store error counted; a jti at the bound
// is a good credential.
func TestDirectBearer_OversizedJTIRefusedBeforeTheRecord(t *testing.T) {
	key, pub := newTestClientKey(t)
	s := newTestAuthServer(t, "br-provider", pub, "ES384")
	rec := &countingReplayStore{inner: s.replay}
	s.replay = rec
	var counted []string
	s.storeErr = func(name string) { counted = append(counted, name) }
	now := ingressFixedClock()()
	claims := directClaims("br-provider", testIngressBaseURL+directBearerPath, now)
	claims["jti"] = strings.Repeat("j", MaxReplayKeyBytes+1)
	if _, ok, unavailable := s.verifyDirectBearer(directBearerReq(signJWT(t, jwt.SigningMethodES384, key, claims))); ok || unavailable {
		t.Fatalf("oversized jti: ok=%v unavailable=%v, want a plain refusal", ok, unavailable)
	}
	if len(rec.keys) != 0 || len(counted) != 0 {
		t.Fatalf("oversized jti asked the record %d times and counted %v, want neither", len(rec.keys), counted)
	}
	claims["jti"] = strings.Repeat("j", MaxReplayKeyBytes)
	if _, ok, _ := s.verifyDirectBearer(directBearerReq(signJWT(t, jwt.SigningMethodES384, key, claims))); !ok {
		t.Fatal("a jti at the bound was refused")
	}
}
