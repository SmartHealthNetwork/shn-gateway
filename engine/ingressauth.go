// gateway/engine/ingressauth.go
//
// ingressauth.go — the gateway-hosted SMART Backend Services authorization server +
// bearer verifier for the DaVinciIngress. The gateway is BOTH the authorization server
// (issues bearers at /oauth/token) and the resource server (verifies them on every
// ingress route). This is a gateway-EDGE credential — it is NOT substrate authority:
// authorize() (gateway.go) mints the per-leg token + Hub assertion from the gateway's
// OWN identity and never reads the inbound Authorization header (AI-11/OWD-6; same
// boundary as gateway/connectors/smartauth, inbound twin).
//
// Bearers are ES384, 5-min TTL, signed with the key the IngressKeyStore hands out and
// carrying its kid so any replica behind the same store can resolve the verification
// key. The no-DSN default store is one process-local key (a restart makes clients
// re-fetch), which is correct only at a single reachable instance — New says so once
// in the log at boot. The client_assertion jti, and the jti of a client's direct
// bearer, are one-time-use through the ReplayStore, so the guard holds across
// replicas behind a shared store as well.
//
// These routes are PUBLIC once cloud exposure lands — no debug surface,
// return generic errors — never raw JWT/crypto detail in a response body.
package engine

import (
	"crypto/ecdsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/SmartHealthNetwork/shn-gateway/internal/contentcoding"
)

const (
	ingressTokenPath = "/oauth/token"
	// IngressBearerTTL is the lifetime of an issued ingress bearer. Exported so a
	// shared key store can size a key's verification life from it.
	IngressBearerTTL = 5 * time.Minute
	ingressJTIWindow = 5 * time.Minute
	ingressScope     = "system/Davinci.write"
	// TaskWriteScope is SMART v1's system-level write of the Task resource:
	// the scope a payer gateway's SMART configuration advertises and a payer's
	// ingress client is registered for when it lists none. The
	// attachment-request Task routes (POST <per-provider base>/Task, POST /Task,
	// GET /cdex/providers) take a bearer granted it or any other scope that
	// permits creating a Task (ingressscope.go), checked on every call
	// (ingressScopeRefused), as a provider's routes take their own
	// (routeScopeRefused).
	TaskWriteScope = "system/Task.write"
	// TaskReadScope is SMART v1's system-level read of the Task resource: the
	// scope the payer's read and vread of a Task at a provider's base
	// (GET <per-provider base>/Task/{id}) are asked for with, advertised by a
	// payer gateway's SMART configuration when one of its ingress clients is
	// registered for a scope that permits reading. Each read route takes a
	// bearer granted it or any other scope that permits reading a Task
	// (ingressscope.go): system/Task.*, or a v2 scope with r.
	TaskReadScope = "system/Task.read"
	assertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

	// maxAssertionLifetime caps the client_assertion lifetime (RFC 7523 / SMART
	// Backend Services recommends <= 5 min). It MUST be <= ingressJTIWindow so a jti is
	// remembered for the assertion's entire valid life — otherwise a long-lived assertion
	// could be replayed after the jti window evicts it.
	maxAssertionLifetime = 5 * time.Minute
)

// IngressClientRegistration is a config-registered inbound client (a provider EHR)
// the ingress trusts: its public key + permitted scopes. Registration is config-based;
// UDAP dynamic client registration is a planned future enhancement.
type IngressClientRegistration struct {
	Alg          string   // "ES384" | "RS384"
	PublicKeyPEM []byte   // PEM SubjectPublicKeyInfo
	Scopes       []string // permitted scopes
	// Module marks the client as a registered module ingress client of that
	// compiled-in module (ModuleIDs; moduleclient.go): its requests are the
	// gateway's own messages, each naming its builder in BuilderHeader. Empty
	// for a native client, the participant's own system.
	Module string
}

type ingressAuthServer struct {
	baseURL string                               // config-pinned; aud (never request-derived)
	clients map[string]IngressClientRegistration // client_id → registration
	pubKeys map[string]any                       // client_id → *ecdsa/*rsa PublicKey
	keys    IngressKeyStore                      // signs issued bearers; resolves kid → public key
	replay  ReplayStore                          // one-time-use on the assertion's and the direct bearer's jti (ReplayScopeIngressJTI)
	now     func() time.Time
	// storeErr counts a shared-state store failure (Config.StoreErrorMetric, via
	// Gateway.noteStoreError). Set by New; nil in a bare-constructed server, and
	// every call site is nil-guarded.
	storeErr func(store string)
	// scopes are the scopes the SMART configuration advertises: the ones the
	// routes of this gateway's ingress take. Set by New (ingressScopes); a
	// bare-constructed server advertises the provider ingress's.
	scopes []string
	// unnamedGrantsRegistered is set on a provider's ingress (by New): a token
	// request that names no scope is granted every scope the client is
	// registered for, where a payer's grants none.
	unnamedGrantsRegistered bool
}

// registeredScope is the scope set client is registered for, space-delimited
// as a grant is: every scope a bearer naming none is granted on a provider's
// ingress. A registered entry that is empty or holds a space is no one scope
// a request could name (grantScope), so it is not granted this way either.
func (s *ingressAuthServer) registeredScope(client string) string {
	var set []string
	for _, scope := range s.clients[client].Scopes {
		if scope != "" && !strings.Contains(scope, " ") && !slices.Contains(set, scope) {
			set = append(set, scope)
		}
	}
	return strings.Join(set, " ")
}

// noteStoreError counts one store failure on the token endpoint. Nil-safe.
func (s *ingressAuthServer) noteStoreError(store string) {
	if s.storeErr != nil {
		s.storeErr(store)
	}
}

// checkIngressBase refuses an ingress base that is not an absolute http or
// https URL with a host, no query or fragment and no user information: the SMART audience, and the
// base every path the gateway serves or names under its ingress (its token
// endpoint, its documentation return paths) is built under.
func checkIngressBase(baseURL string) error {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("ingress auth: baseURL (aud) %q is not an absolute http or https URL", baseURL)
	}
	// Refused by the byte: a bare trailing "?" or "#" parses as no query or
	// fragment at all.
	if strings.ContainsAny(baseURL, "?#") {
		return fmt.Errorf("ingress auth: baseURL (aud) %q carries a query or fragment", baseURL)
	}
	// Every path built under the base would carry the credential.
	if u.User != nil {
		return fmt.Errorf("ingress auth: baseURL (aud) %q carries user information", baseURL)
	}
	return nil
}

func newIngressAuthServer(baseURL string, clients map[string]IngressClientRegistration, now func() time.Time, keys IngressKeyStore, replay ReplayStore) (*ingressAuthServer, error) {
	if baseURL == "" {
		return nil, fmt.Errorf("ingress auth: baseURL (aud) required")
	}
	if err := checkIngressBase(baseURL); err != nil {
		return nil, err
	}
	if len(clients) == 0 {
		return nil, fmt.Errorf("ingress auth: at least one registered client required")
	}
	if keys == nil || replay == nil {
		return nil, fmt.Errorf("ingress auth: key store and replay store required")
	}
	if now == nil {
		now = time.Now
	}
	if err := checkModuleRegistrations(clients); err != nil {
		return nil, err
	}
	s := &ingressAuthServer{
		baseURL: strings.TrimRight(baseURL, "/"),
		clients: clients,
		pubKeys: map[string]any{},
		keys:    keys,
		replay:  replay,
		now:     now,
	}
	for id, reg := range clients {
		var (
			pk  any
			err error
		)
		switch reg.Alg {
		case "ES384":
			pk, err = jwt.ParseECPublicKeyFromPEM(reg.PublicKeyPEM)
		case "RS384":
			pk, err = jwt.ParseRSAPublicKeyFromPEM(reg.PublicKeyPEM)
		default:
			err = fmt.Errorf("client %q: unsupported alg %q", id, reg.Alg)
		}
		if err != nil {
			return nil, fmt.Errorf("ingress auth: registration %q: %w", id, err)
		}
		s.pubKeys[id] = pk
	}
	return s, nil
}

func (s *ingressAuthServer) tokenURL() string { return s.baseURL + ingressTokenPath }

// oauthErr writes a generic OAuth2 error — never an internal jwt/crypto detail.
// RFC 6749: token-error responses MUST carry Cache-Control: no-store. Its
// body is RFC 6749's; it is marked the network's by RefusalHeader alone,
// with the mark its site names (RefusalMarks): the token endpoint keeps no
// exchange record to settle one from.
func oauthErr(w http.ResponseWriter, status int, mark, code, desc string) {
	w.Header().Set(RefusalHeader, mark)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": desc})
}

// oauthUnavailable is the token endpoint's 503: a shared-store dependency could not be
// reached, so this replica cannot complete an issuance it would otherwise complete. 503
// (not 500) tells the client to retry, and the retry carries a FRESH client_assertion:
// a 503 never returns a token, but the one that follows a failed one-time-use record
// write cannot prove the record was not written (the write can commit and its
// acknowledgment be lost), so re-presenting the same assertion may be refused as
// replayed. Every refusal decided before that write leaves the assertion unspent, which
// is why the record is the endpoint's last step. no-store keeps a cache from pinning the
// outage (oauthErr sets it too; stated here so the header is not an accident of the
// helper).
func oauthUnavailable(w http.ResponseWriter, desc string) {
	w.Header().Set("Cache-Control", "no-store")
	oauthErr(w, http.StatusServiceUnavailable, RefusalMarkFault, "server_error", desc)
}

func (s *ingressAuthServer) handleToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		oauthErr(w, http.StatusMethodNotAllowed, RefusalIntegrity, "invalid_request", "POST required")
		return
	}
	// Before the form: ParseForm reads a body only under a form Content-Type.
	if contentcoding.Unsupported(r) {
		contentcoding.Advertise(w.Header())
		oauthErr(w, http.StatusUnsupportedMediaType, RefusalIntegrity, "invalid_request", errUnsupportedCoding)
		return
	}
	if err := r.ParseForm(); err != nil {
		oauthErr(w, http.StatusBadRequest, RefusalAuthentication, "invalid_request", "bad form")
		return
	}
	if r.FormValue("grant_type") != "client_credentials" {
		oauthErr(w, http.StatusBadRequest, RefusalAuthentication, "unsupported_grant_type", "want client_credentials")
		return
	}
	if r.FormValue("client_assertion_type") != assertionType {
		oauthErr(w, http.StatusBadRequest, RefusalAuthentication, "invalid_request", "bad client_assertion_type")
		return
	}
	assertion := r.FormValue("client_assertion")

	// Peek the issuer (unverified) to select the registered key + alg.
	var unv jwt.MapClaims
	if _, _, err := jwt.NewParser().ParseUnverified(assertion, &unv); err != nil {
		oauthErr(w, http.StatusUnauthorized, RefusalAuthentication, "invalid_client", "unparseable assertion")
		return
	}
	clientID, _ := unv["iss"].(string)
	reg, ok := s.clients[clientID]
	pub := s.pubKeys[clientID]
	if !ok || pub == nil {
		oauthErr(w, http.StatusUnauthorized, RefusalAuthentication, "invalid_client", "unknown client")
		return
	}

	claims := jwt.MapClaims{}
	_, err := jwt.NewParser(
		jwt.WithValidMethods([]string{reg.Alg}), // alg pinned from registration
		jwt.WithExpirationRequired(),
		jwt.WithAudience(s.tokenURL()), // CONFIG-pinned aud, never r.Host
		jwt.WithTimeFunc(s.now),
	).ParseWithClaims(assertion, claims, func(*jwt.Token) (any, error) { return pub, nil })
	if err != nil {
		oauthErr(w, http.StatusUnauthorized, RefusalAuthentication, "invalid_client", "assertion verification failed")
		return
	}
	if sub, _ := claims["sub"].(string); sub != clientID {
		oauthErr(w, http.StatusUnauthorized, RefusalAuthentication, "invalid_client", "iss != sub")
		return
	}
	// Cap assertion lifetime: exp must not be more than maxAssertionLifetime past now
	// (RFC 7523 / SMART Backend Services). WithExpirationRequired guarantees exp is
	// present and non-nil after a successful parse.
	expTime, err := claims.GetExpirationTime()
	if err != nil || expTime == nil || expTime.Time.After(s.now().Add(maxAssertionLifetime)) {
		oauthErr(w, http.StatusUnauthorized, RefusalAuthentication, "invalid_client", "assertion lifetime too long")
		return
	}
	jtiVal, _ := claims["jti"].(string)
	// One-time-use on the ASSERTION jti, per client_id (RFC 7523 §3), through the
	// shared record — so the guard holds across replicas, not just in this process.
	// NOT the issued bearer: that stays reusable within its lifetime.
	// replay==true ⇒ reject.
	now := s.now()
	if jtiVal == "" {
		oauthErr(w, http.StatusUnauthorized, RefusalAuthentication, "invalid_client", "missing or replayed jti")
		return
	}
	if len(jtiVal) > MaxReplayKeyBytes {
		// Refused as a bad credential, BEFORE the record is consulted: an oversized jti is
		// the client's own field, and letting it reach the store would turn it into a 503
		// (and a counted store error) on a perfectly healthy database.
		oauthErr(w, http.StatusUnauthorized, RefusalAuthentication, "invalid_client", "invalid jti")
		return
	}
	// ORDER IS LOAD-BEARING: EVERYTHING that can refuse this request runs before the
	// one-time-use record is written, and the record is the last step before the response.
	// A refusal raised after the record would answer on a credential already spent, so
	// the endpoint resolves the signing key, checks the scope and produces the signature
	// FIRST, into a local, and only then spends the jti — every refusal this endpoint can
	// decide for itself therefore leaves the assertion untouched. The record's own write is the one step
	// that cannot be moved earlier, and a failure THERE is ambiguous by nature (see
	// below): that is why the client's rule is one fresh assertion per request rather
	// than a retry of the one it already sent. Nothing is on the wire until the record has
	// been written, so CheckAndRecord remains the single atomic gate against a concurrent
	// replica: a replayed assertion costs one wasted signature and is still refused here.
	kid, key, kerr := s.keys.SigningKey(now)
	if kerr != nil {
		// The signing key lives in the shared store; without it no replica can issue.
		// Nothing has been recorded here, so this same assertion is still valid — but the
		// client's rule on ANY 503 from this endpoint is the same one rule: retry with a
		// FRESH client_assertion (one per request, the private_key_jwt norm). Re-sending
		// this one merely also happens to work.
		s.noteStoreError(storeErrIngressKey)
		oauthUnavailable(w, "signing key unavailable")
		return
	}
	// The requested scope is a space-delimited set (RFC 6749 §3.3), each one the
	// client is registered for; the bearer and the answer state the set granted.
	requested := r.FormValue("scope")
	if requested == "" && s.unnamedGrantsRegistered {
		// A provider's: a request that names no scope is granted the client's
		// registration (providerIngressGrant reads a bearer naming none so).
		requested = s.registeredScope(clientID)
	}
	scope, granted := grantScope(requested, reg.Scopes)
	if !granted {
		// A bad request, not a spent credential: the client fixes the scope and retries
		// with the assertion it already holds.
		oauthErr(w, http.StatusBadRequest, RefusalAuthority, "invalid_scope", "scope not allowed")
		return
	}
	bearer, serr := signBearer(kid, key, clientID, scope, s.baseURL, now)
	if serr != nil {
		// Signing failed with a key already in hand — a key row this build cannot sign
		// with, not an unreachable store, so nothing is counted against a store. Reachable
		// on a shared key table with more than one writer, which is exactly why it runs
		// before the record: nothing is spent here. As above, the client's rule is still a
		// FRESH assertion on any 503; the one it already holds also still works here.
		oauthUnavailable(w, "token could not be signed")
		return
	}
	replayed, rerr := s.replay.CheckAndRecord(ReplayScopeIngressJTI, clientID, jtiVal, now, now.Add(ingressJTIWindow))
	if rerr != nil {
		// The record could not be CONFIRMED — which is not the same as "not written". The
		// statement may have committed and only its acknowledgment been lost (a dropped
		// connection, a deadline fired while the commit was on its way back), so this jti
		// may or may not be spent; a store error never proves it was not.
		//
		// The assertion is not known to be replayed, so 401 would accuse an honest client
		// of a bad credential; answer the same retryable 503 the signing key answers. NO
		// token goes out: the bearer signed above is discarded. The client's retry carries
		// a FRESH client_assertion — a retry that re-sends THIS one may be refused as
		// replayed, and that refusal is correct, not a broken promise. Rows:
		// TestIngressToken_AckLostRecordWrite_FreshAssertionIsTheRetry (here) and the
		// Postgres twin in connectors/pgstore.
		s.noteStoreError(storeErrReplay)
		oauthUnavailable(w, "one-time-use record unavailable")
		return
	}
	if replayed {
		oauthErr(w, http.StatusUnauthorized, RefusalReplay, "invalid_client", "missing or replayed jti")
		return
	}
	// RFC 6749: successful token responses MUST carry Cache-Control: no-store.
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": bearer, "token_type": "bearer",
		"expires_in": int(IngressBearerTTL.Seconds()), "scope": scope,
	})
}

// bearerToken is the token of an Authorization header in the bearer scheme,
// and whether there is one. The scheme is case-insensitive (RFC 7235 §2.1):
// the token answer names it "bearer", so a client that builds its header from
// that answer is a caller like any other. A wrong scheme, a scheme with
// no separating space and an empty token are none.
func bearerToken(h string) (string, bool) {
	const scheme = "Bearer "
	if len(h) < len(scheme) || !strings.EqualFold(h[:len(scheme)], scheme) {
		return "", false
	}
	raw := strings.TrimSpace(h[len(scheme):])
	return raw, raw != ""
}

// signBearer signs a bearer with an ALREADY-RESOLVED signing key and stamps its kid in
// the header, so a sibling replica behind the same store can resolve the verification key
// for it. Pure CPU: the key is passed in and the result is returned to the caller, which
// signs into a local BEFORE it writes the one-time-use record — so neither a key-store
// outage nor a key this build cannot sign with can consume the client's assertion.
func signBearer(kid string, key *ecdsa.PrivateKey, clientID, scope, aud string, now time.Time) (string, error) {
	tok := jwt.NewWithClaims(jwt.SigningMethodES384, jwt.MapClaims{
		"client_id": clientID, "scope": scope, "aud": aud,
		"iat": now.Unix(), "exp": now.Add(IngressBearerTTL).Unix(),
	})
	tok.Header["kid"] = kid
	return tok.SignedString(key)
}

// verifyBearer checks the Authorization bearer against the key store's public key
// for the bearer's kid, ES384-pinned, config-pinned aud. The alg and kid shape are
// checked BEFORE the store is consulted so a forged header cannot drive lookups;
// an unknown kid, a store error or a timeout rejects. No one-time-use: a bearer is
// reusable within its lifetime (standard SMART Backend Services).
//
// The second return says WHY a false refused (the shape verifyHubAssertion uses):
// unavailable=true means the KEY STORE could not tell — its backing store errored or
// timed out — so the route owes a retryable 503 rather than the 401 that reads as a bad
// credential. The refusal itself is the same either way: a bearer whose kid cannot be
// resolved is never admitted. The outage is counted here, at the one place that knows a
// store call failed.
func (s *ingressAuthServer) verifyBearer(r *http.Request) (client string, ok bool, unavailable bool) {
	client, _, ok, unavailable = s.verifyBearerScope(r)
	return client, ok, unavailable
}

// verifyBearerScope is verifyBearer with the scope set the token endpoint
// granted the bearer ("" when the client asked for none).
func (s *ingressAuthServer) verifyBearerScope(r *http.Request) (client, scope string, ok bool, unavailable bool) {
	raw, present := bearerToken(r.Header.Get("Authorization"))
	if !present {
		return "", "", false, false
	}
	storeDown := false
	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(raw, claims, func(tok *jwt.Token) (any, error) {
		if tok.Method.Alg() != jwt.SigningMethodES384.Alg() {
			return nil, fmt.Errorf("alg")
		}
		kid, _ := tok.Header["kid"].(string)
		if !validKID(kid) {
			return nil, fmt.Errorf("kid")
		}
		pub, found, kerr := s.keys.VerificationKey(kid, s.now())
		if kerr != nil {
			// A well-formed kid the store could not look up. Distinguished from an
			// unknown kid: this one is an outage, and only the caller of the store can
			// say so. (A malformed kid never gets here, so this cannot be driven by a
			// forged header.)
			storeDown = true
			return nil, fmt.Errorf("key store unavailable: %w", kerr)
		}
		// IngressKeyStore is a public seam: a third-party store answering
		// (nil, true) must reject like an unknown kid, never reach ecdsa.Verify.
		if !found || pub == nil {
			return nil, fmt.Errorf("unknown kid")
		}
		return pub, nil
	},
		jwt.WithValidMethods([]string{"ES384"}),
		jwt.WithExpirationRequired(),
		jwt.WithAudience(s.baseURL),
		jwt.WithTimeFunc(s.now))
	if err != nil && storeDown {
		s.noteStoreError(storeErrIngressKey)
		return "", "", false, true
	}
	if err != nil {
		return "", "", false, false
	}
	// The client the gateway issued the bearer to (signBearer), and the scope
	// it granted.
	client, _ = claims["client_id"].(string)
	scope, _ = claims["scope"].(string)
	return client, scope, true, false
}

// audNamesCall reports whether aud is the URL r calls: the config-pinned base
// (never r.Host) plus the request's path, as the CDS Hooks client JWT names the
// service it invokes. Never a prefix: an aud naming one route is no
// credential at another. The two paths are compared with every percent-escape
// decoded but those that change what the path names (canonicalAudPath), so
// "/Claim/$submit" and "/Claim/%24submit" are one URL and "/a%2Fb" and "/a/b"
// are two.
func (s *ingressAuthServer) audNamesCall(aud string, r *http.Request) bool {
	rest, ok := strings.CutPrefix(aud, s.baseURL)
	if !ok || !strings.HasPrefix(rest, "/") {
		return false
	}
	want, ok := canonicalAudPath(r.URL.EscapedPath())
	if !ok {
		return false
	}
	got, ok := canonicalAudPath(rest)
	return ok && got == want
}

// canonicalAudPath is p with each percent-escape decoded, except one of a byte
// that would change the path's structure ("/", "?", "#" or "%"), which stays
// escaped in upper case. A literal "?" or "#" stays as it is, so an aud with a
// query or fragment never equals a request path. ok is false for a malformed
// escape.
func canonicalAudPath(p string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] != '%' {
			b.WriteByte(p[i])
			continue
		}
		if i+2 >= len(p) {
			return "", false
		}
		v, err := strconv.ParseUint(p[i+1:i+3], 16, 8)
		if err != nil {
			return "", false
		}
		switch c := byte(v); c {
		case '/', '?', '#', '%':
			fmt.Fprintf(&b, "%%%02X", c)
		default:
			b.WriteByte(c)
		}
		i += 2
	}
	return b.String(), true
}

// verifyDirectBearer implements the UDAP B2B direct-bearer path: a
// CONFIG-registered client's self-signed private_key_jwt presented DIRECTLY as
// the Authorization bearer (the form a CDS Hooks client JWT takes, and the one
// br-provider's BFF sends on each CDS call, minted for that call), verified
// against the registered key. Distinct from verifyBearer (the gateway's OWN
// ephemeral ES384 bearer); the two are token-shape DISJOINT (an issued bearer
// carries no iss), so the OR in ingressAuthGrant cannot fail open. Its aud must
// be the URL called and its jti is single-use, so it touches the replay
// store: an outage of that store is unavailable, never a refusal of the
// credential. Authority is edge-only (never reaches authorize()); org-level
// TPO. Each route takes its own scope on both paths: a provider's
// (routeScopeRefused), a payer's Task routes one that permits creating a Task
// (ingressScopeRefused). A registered client implicitly gains both auth modes.
func (s *ingressAuthServer) verifyDirectBearer(r *http.Request) (client string, ok, unavailable bool) {
	client, _, ok, unavailable = s.verifyDirectBearerScope(r)
	return client, ok, unavailable
}

// verifyDirectBearerScope is verifyDirectBearer with the scope set the token
// states, kept, as the token endpoint would grant it, only when the client's
// registration allows every scope in it ("" otherwise): a client cannot grant
// itself a scope its registration does not.
func (s *ingressAuthServer) verifyDirectBearerScope(r *http.Request) (client, scope string, ok, unavailable bool) {
	client, claims, ok, unavailable := s.verifyDirectBearerClaims(r)
	if !ok {
		return "", "", false, unavailable
	}
	if stated, _ := claims["scope"].(string); stated != "" {
		if granted, allowed := grantScope(stated, s.clients[client].Scopes); allowed {
			scope = granted
		}
	}
	return client, scope, true, false
}

// verifyDirectBearerNamed is verifyDirectBearerScope with whether the token
// names a scope at all: a direct bearer that names none is told apart from one
// whose stated scope its registration does not allow, which is granted none
// (providerIngressGrant).
func (s *ingressAuthServer) verifyDirectBearerNamed(r *http.Request) (client, scope string, named, ok, unavailable bool) {
	client, claims, ok, unavailable := s.verifyDirectBearerClaims(r)
	if !ok {
		return "", "", false, false, unavailable
	}
	claim, present := claims["scope"]
	stated, isString := claim.(string)
	if !present || (isString && stated == "") {
		return client, "", false, true, false
	}
	if !isString {
		// A scope claim that is not a string names a scope this gateway
		// cannot read: granted none.
		return client, "", true, true, false
	}
	if granted, allowed := grantScope(stated, s.clients[client].Scopes); allowed {
		scope = granted
	}
	return client, scope, true, true, false
}

// directBearerOutcome is one call's verification of the direct bearer it
// carries, kept on the call (ingressCaller) so a handler that asks again on
// the same call is answered the same, and the token's single-use jti is
// recorded once for the call it authenticates.
type directBearerOutcome struct {
	raw             string
	client          string
	claims          jwt.MapClaims
	ok, unavailable bool
}

// verifyDirectBearerClaims is verifyDirectBearer with the token's verified
// claims. A call is verified once: a second ask on the same call, with the
// same token, is answered from the first (directBearerOutcome).
func (s *ingressAuthServer) verifyDirectBearerClaims(r *http.Request) (string, jwt.MapClaims, bool, bool) {
	raw, present := bearerToken(r.Header.Get("Authorization"))
	if !present {
		return "", nil, false, false
	}
	caller := ingressCallerOf(r.Context())
	if caller != nil && caller.direct != nil && caller.direct.raw == raw {
		d := caller.direct
		return d.client, d.claims, d.ok, d.unavailable
	}
	client, claims, ok, unavailable := s.checkDirectBearer(r, raw)
	if caller != nil {
		caller.direct = &directBearerOutcome{raw: raw, client: client, claims: claims, ok: ok, unavailable: unavailable}
	}
	return client, claims, ok, unavailable
}

// checkDirectBearer verifies raw, the direct bearer r carries, and records its
// jti as spent once every other check has passed: a token refused for any
// other reason spends nothing.
func (s *ingressAuthServer) checkDirectBearer(r *http.Request, raw string) (string, jwt.MapClaims, bool, bool) {
	// Peek iss (unverified) → select the registered key + alg. An issued ephemeral bearer
	// has no iss, so it fails here — keeping the two paths disjoint.
	var unv jwt.MapClaims
	if _, _, err := jwt.NewParser().ParseUnverified(raw, &unv); err != nil {
		return "", nil, false, false
	}
	clientID, _ := unv["iss"].(string)
	if clientID == "" {
		return "", nil, false, false
	}
	reg, ok := s.clients[clientID]
	pub := s.pubKeys[clientID]
	if !ok || pub == nil {
		return "", nil, false, false
	}

	// alg PINNED to the registration (no alg confusion, and never "none"); exp
	// required; signature vs the registered key. aud is checked below against
	// the URL called (audNamesCall), which the parser's WithAudience cannot.
	now := s.now()
	claims := jwt.MapClaims{}
	if _, err := jwt.NewParser(
		jwt.WithValidMethods([]string{reg.Alg}),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(s.now),
	).ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return pub, nil }); err != nil {
		return "", nil, false, false
	}
	// sub is OPTIONAL: br-provider's CDS client JWT omits it (verified against the real
	// token — it emits iss/aud/exp/iat/jti only). RFC 7523 client auth identifies the
	// client by iss, which we verify against the REGISTERED key; an absent sub is accepted,
	// but a PRESENT sub that differs from iss is rejected (no identity confusion).
	if sub, present := claims["sub"].(string); present && sub != clientID {
		return "", nil, false, false
	}
	// aud: one entry must be exactly the URL called.
	auds, err := claims.GetAudience()
	if err != nil {
		return "", nil, false, false
	}
	if !slices.ContainsFunc(auds, func(a string) bool { return s.audNamesCall(a, r) }) {
		return "", nil, false, false
	}
	// exp capped to <= now + maxAssertionLifetime (same as the assertion path).
	expTime, err := claims.GetExpirationTime()
	if err != nil || expTime == nil || expTime.Time.After(now.Add(maxAssertionLifetime)) {
		return "", nil, false, false
	}
	jtiVal, _ := claims["jti"].(string)
	if jtiVal == "" {
		return "", nil, false, false
	}
	// An over-long jti is refused as the credential it is, before the store is
	// asked: one would read as a store outage on a healthy database
	// (MaxReplayKeyBytes).
	if len(jtiVal) > MaxReplayKeyBytes {
		return "", nil, false, false
	}
	// jti single-use per client, through the replay store the client assertion's
	// jti is recorded in (ReplayScopeIngressJTI: both are the client's own
	// self-signed JWTs at this ingress), for at least the token's whole valid
	// life (ingressJTIWindow >= maxAssertionLifetime). A record that could not be
	// confirmed is unavailable, never a refusal of the credential; as at the
	// token endpoint, the client's retry carries a fresh token.
	replayed, rerr := s.replay.CheckAndRecord(ReplayScopeIngressJTI, clientID, jtiVal, now, now.Add(ingressJTIWindow))
	if rerr != nil {
		s.noteStoreError(storeErrReplay)
		return "", nil, false, true
	}
	if replayed {
		return "", nil, false, false
	}
	return clientID, claims, true, false
}

func (s *ingressAuthServer) handleSmartConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"token_endpoint":                                   s.tokenURL(),
		"grant_types_supported":                            []string{"client_credentials"},
		"token_endpoint_auth_methods_supported":            []string{"private_key_jwt"},
		"token_endpoint_auth_signing_alg_values_supported": []string{"ES384", "RS384"},
		"scopes_supported":                                 s.supportedScopes(),
	})
}

// supportedScopes are the scopes the SMART configuration advertises.
func (s *ingressAuthServer) supportedScopes() []string {
	if len(s.scopes) == 0 {
		return []string{ingressScope}
	}
	return s.scopes
}
