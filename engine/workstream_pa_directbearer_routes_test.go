//go:build !shn_coreonly

package engine

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// A direct bearer is held to the URL it names and taken once on every route
// the verifier guards, a provider's and a payer's, at every conformance
// level: a network rule, authentication and replay. Each route refuses 401
// a token with "alg": "none", one whose aud names another route, and the
// token that carried a call presented again, whatever the first call's answer
// was past the credential, each with the RFC 6750 invalid_token challenge; it
// challenges a call that presents no bearer with the bare scheme; and it
// answers 503, never 401, a sound token the one-time-use record cannot take.

// directBearerRouteFill fills a mounted pattern's wildcards with values each
// route accepts as far as its credential check.
var directBearerRouteFill = strings.NewReplacer("{rest...}", "Questionnaire/$next-question", "{payer}", "payer", "{line}", "2.0", "{tag}", "t",
	"{id}", "shn-order-sign", "{subscriber}", "s", "{kid}", "k", "{sealed}", "x", "{provider}", "provider-1", "{vid}", "1")

// directBearerUnguarded are the mounted routes that take no ingress
// credential.
var directBearerUnguarded = []string{
	"GET /metadata", "POST /oauth/token", "GET /.well-known/smart-configuration",
	"GET /pas/payer/{payer}/.well-known/smart-configuration", "GET /.well-known/davinci-configuration",
	"POST /notify/cdex-task/{subscriber}/{kid}/{sealed}",
	"GET /cdex/provider/{provider}/metadata", "GET /cdex/provider/{provider}/.well-known/smart-configuration",
}

// guardedIngressRoutes are the method and filled path of each route g's role
// mounts that takes an ingress credential.
func guardedIngressRoutes(t *testing.T, g *Gateway, role string) [][2]string {
	t.Helper()
	var out [][2]string
	for _, w := range workstreams {
		for _, mr := range w.routes(g, role) {
			method, pattern, _ := strings.Cut(string(mr.pattern), " ")
			if slices.Contains(directBearerUnguarded, string(mr.pattern)) || strings.HasPrefix(pattern, "/substrate/") || strings.HasPrefix(pattern, "/scenario/") {
				continue
			}
			out = append(out, [2]string{method, directBearerRouteFill.Replace(pattern)})
		}
	}
	if len(out) == 0 {
		t.Fatalf("no %s ingress route mounted", role)
	}
	return out
}

// directBearerFor is client's direct bearer signed with priv by method, aud
// the URL of path and the given jti.
func directBearerFor(t *testing.T, method jwt.SigningMethod, priv any, client, path, jti string) string {
	t.Helper()
	now := ingressFixedClock()()
	path, _, _ = strings.Cut(path, "?")
	tok, err := jwt.NewWithClaims(method, jwt.MapClaims{
		"iss": client, "aud": testIngressBaseURL + path, "jti": jti,
		"iat": now.Unix(), "exp": now.Add(time.Minute).Unix(),
	}).SignedString(priv)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// otherRoute is a guarded path that is not path.
func otherRoute(path string) string {
	if path == "/Claim/$submit" {
		return "/Claim/$inquire"
	}
	return "/Claim/$submit"
}

// wantAuthenticationRefused holds rec to the ingress's 401 for a caller it
// does not admit, with the challenge RFC 6750 §3 owes it: error="invalid_token"
// for a caller that presented a bearer, the bare scheme for one that did not.
func wantAuthenticationRefused(t *testing.T, rec *httptest.ResponseRecorder, presented bool) {
	t.Helper()
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("answer %d %s, want 401", rec.Code, rec.Body)
	}
	challenge := "Bearer"
	if presented {
		challenge = `Bearer error="invalid_token"`
	}
	if got := rec.Header().Get("WWW-Authenticate"); got != challenge {
		t.Fatalf("challenge %q, want %q", got, challenge)
	}
	var body struct {
		Error string `json:"error"`
		Issue []struct {
			Code        string `json:"code"`
			Diagnostics string `json:"diagnostics"`
		} `json:"issue"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("401 body %s: %v", rec.Body, err)
	}
	if body.Error != msgIngressAuthentication && (len(body.Issue) != 1 || body.Issue[0].Code != "login" || body.Issue[0].Diagnostics != msgIngressAuthentication) {
		t.Fatalf("401 body %s, want the ingress's authentication refusal", rec.Body)
	}
}

// wantReplayRecordUnavailable holds rec to the ingress's 503 for a direct
// bearer the one-time-use record could not take: uncacheable, no challenge,
// naming the record, in the route's envelope.
func wantReplayRecordUnavailable(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("answer %d %s, want 503", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("WWW-Authenticate") != "" {
		t.Fatalf("503 headers %v, want no-store and no challenge", rec.Header())
	}
	var body struct {
		Error string `json:"error"`
		Issue []struct {
			Code        string `json:"code"`
			Diagnostics string `json:"diagnostics"`
		} `json:"issue"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("503 body %s: %v", rec.Body, err)
	}
	if body.Error != msgIngressReplayUnavailable && (len(body.Issue) != 1 || body.Issue[0].Code != "transient" || body.Issue[0].Diagnostics != msgIngressReplayUnavailable) {
		t.Fatalf("503 body %s, want the one-time-use record's outage", rec.Body)
	}
}

func TestDirectBearer_EveryGuardedRouteAtEveryLevel(t *testing.T) {
	priv, pub := newTestClientKey(t)
	var jtis int
	jti := func() string { jtis++; return fmt.Sprintf("routes-%d", jtis) }
	for _, role := range []struct {
		name   string
		client string
		build  func(level ConformanceEnforcement) *Gateway
	}{
		{"provider", providerScopeClient, func(level ConformanceEnforcement) *Gateway {
			return providerScopeGateway(t, pub, []string{ProviderUmbrellaScope}, takesPASNotifications(t), func(c *Config) { c.ConformanceEnforcement = level })
		}},
		{"payer", "payer-system", func(level ConformanceEnforcement) *Gateway {
			return payerGatewayWithAuth(t, "payer-system", pub, func(c *Config) { c.ConformanceEnforcement = level })
		}},
	} {
		for _, level := range allLevels {
			g := role.build(level)
			record := &outageReplayStore{inner: g.ingressAuth.replay}
			g.ingressAuth.replay = record
			for _, route := range guardedIngressRoutes(t, g, role.name) {
				method, path := route[0], route[1]
				call := func(bearer string) *httptest.ResponseRecorder {
					return payerPost(g, method, path, bearer, []byte(`{}`))
				}
				t.Run(fmt.Sprintf("%s/%s/%s %s", role.name, level, method, path), func(t *testing.T) {
					t.Run("no bearer", func(t *testing.T) {
						wantAuthenticationRefused(t, call(""), false)
					})
					t.Run("another scheme", func(t *testing.T) {
						req := httptest.NewRequest(method, testIngressBaseURL+path, strings.NewReader(`{}`))
						req.Header.Set("Content-Type", "application/fhir+json")
						req.Header.Set("Authorization", "Basic "+directBearerFor(t, jwt.SigningMethodES384, priv, role.client, path, jti()))
						rec := httptest.NewRecorder()
						g.Handler().ServeHTTP(rec, req)
						wantAuthenticationRefused(t, rec, false)
					})
					t.Run("alg none", func(t *testing.T) {
						wantAuthenticationRefused(t, call(directBearerFor(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, role.client, path, jti())), true)
					})
					t.Run("another route's aud", func(t *testing.T) {
						wantAuthenticationRefused(t, call(directBearerFor(t, jwt.SigningMethodES384, priv, role.client, otherRoute(path), jti())), true)
					})
					t.Run("the same token again", func(t *testing.T) {
						tok := directBearerFor(t, jwt.SigningMethodES384, priv, role.client, path, jti())
						if first := call(tok); first.Code == http.StatusUnauthorized {
							t.Fatalf("first call: %d %s, want the credential admitted", first.Code, first.Body)
						}
						wantAuthenticationRefused(t, call(tok), true)
					})
					t.Run("the one-time-use record down", func(t *testing.T) {
						record.down = true
						defer func() { record.down = false }()
						wantReplayRecordUnavailable(t, call(directBearerFor(t, jwt.SigningMethodES384, priv, role.client, path, jti())))
					})
				})
			}
		}
	}
}

// The test is held to the routes it names: each role mounts guarded routes,
// and the provider's include the CDS discovery and hook, DTR, PAS, and the
// payer's the CDex Task routes.
func TestDirectBearer_EveryGuardedRouteListsTheRoles(t *testing.T) {
	_, pub := newTestClientKey(t)
	provider := guardedIngressRoutes(t, providerScopeGateway(t, pub, []string{ProviderUmbrellaScope}, takesPASNotifications(t)), "provider")
	payer := guardedIngressRoutes(t, payerGatewayWithAuth(t, "payer-system", pub), "payer")
	for _, want := range []struct {
		routes [][2]string
		route  [2]string
	}{
		{provider, [2]string{"GET", "/cds-services"}},
		{provider, [2]string{"POST", "/cds-services/shn-order-sign"}},
		{provider, [2]string{"POST", "/Questionnaire/$questionnaire-package"}},
		{provider, [2]string{"POST", "/Claim/$submit"}},
		{provider, [2]string{"POST", "/Claim/$inquire"}},
		{payer, [2]string{"POST", "/Task"}},
		{payer, [2]string{"POST", "/cdex/provider/provider-1/Task"}},
	} {
		if !slices.Contains(want.routes, want.route) {
			t.Errorf("%s %s is not among the guarded routes", want.route[0], want.route[1])
		}
	}
}
