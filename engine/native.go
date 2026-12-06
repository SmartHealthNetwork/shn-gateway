// native.go — the native-forward payer LegResponder (Case 1). It
// forwards each leg to the participant's own system over a
// SMART-authenticated *http.Client and returns that system's answer. The engine still
// owns authority (the (A)/(B) inbound fences + the (C) outbound subject fence, now
// defending a real party), sealing, edge $validate, and audit (AI-11). The core
// responder holds what every leg shares (the client, the base, the version
// filter, the backend headers and deadline); the workstream declaring a leg
// sends it (forwardFor) and keeps its own forward state on the responder
// (workstream.newNativeState): the PA adapter's is in
// workstream_pa_native_state.go. It implements the internal, unstable
// engine.LegResponder (a Go API, SHN-internal like every other, STABILITY.md); it
// graduates to connectors/davinci when LegResponder promotes to shnsdk.
package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SmartHealthNetwork/shn-gateway/connectors/smartauth"
	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
)

const maxPartnerBody = 8 << 20 // 8 MiB cap on a partner response body

type nativeResponder struct {
	// party is whose own system the responder forwards to, as its errors and
	// log lines name it: "" for the payer's (WithUpstreamParty).
	party      string
	diagnostic DiagnosticSink
	client     *http.Client
	baseURL    string // the participant's own system's base; a workstream's option may name another for an operation
	// states is each compiled-in workstream's own forward state, by
	// workstream id (workstream.newNativeState), built by NewNativeResponder
	// before its options run. nil on a responder assembled without it.
	states map[string]nativeState
	clock  func() time.Time
	// declaredContractVersions is the operator-declared token set for the
	// foreign partner (PAYER_DAVINCI_CONTRACT_VERSIONS) — the peer-config
	// source of the routing filter. Empty = silent peer:
	// forward at own line, never refuse (the same pre-contract tolerance the
	// substrate filter applies).
	declaredContractVersions []string
	// requireSharedLine is the participant's opt-in (REQUIRE_SHARED_LINE,
	// WithRequireSharedLine) to refusing a leg whose contract shares no line
	// with declaredContractVersions. Unset, such a leg is forwarded as sent and
	// recorded.
	requireSharedLine bool
	// ownContractVersions is THIS deployment's declared token set — the same
	// SHN_CONTRACT_VERSIONS accessor the substrate filter, the published
	// CapabilityStatements and the registry declaration read (D1a). It is the
	// "own" half of the foreign-peer filter below. Empty ⇒ the build default,
	// which is what an unset SHN_CONTRACT_VERSIONS means everywhere else.
	//
	// Kept as CONFIG (an option) rather than read off the request context like the
	// per-leg answer line: this is a fail-closed refuse-before-forward GATE, and a
	// gate must not depend on a request-scoped value that could be absent.
	ownContractVersions []string

	// evMu guards endpointEvidence — the HRex per-version endpoint
	// evidence. SetEndpointEvidence
	// WHOLESALE-replaces the map once per checks cycle (app.go's runner
	// hook); resolvedURL reads it per-leg. Both run concurrently with the
	// request-serving path (Handle may be mid-flight on another goroutine
	// while a checks cycle completes), so this is a real mutex, not a
	// construction-time-only field like the options above.
	evMu sync.RWMutex
	// endpointEvidence is "<contract>@<line>" -> the partner's published
	// per-version base (HRex 1.2.0: the base its operations are invoked on;
	// publishedOperationURL adds the operation's path), ALREADY
	// same-origin-validated at set time
	// (SetEndpointEvidence drops anything else). nil/absent-token ⇒
	// resolvedURL falls back to the configured base+path — the fence
	// (TestNativeForwardSelectsLineEndpoint's byte-identical case).
	endpointEvidence map[string]string
	// endpointEvidenceObserver, when non-nil, receives one redaction-safe
	// note per SetEndpointEvidence call that drops an entry (same-origin
	// trust-rule rejection or a malformed URL) — the endpoint-evidence
	// "observer note". nil-safe (default: silent); app.go wires it to an
	// operator-visible log line via WithEndpointEvidenceObserver, the same
	// posture as this file's existing "gateway: WARNING ..." stdout
	// precedent (gateway/app/app.go).
	endpointEvidenceObserver func(note string)

	// backendHeaders are fixed request headers a partner system routes on (a
	// tenant or plan key its API gateway reads before any payload). They go on
	// every request this responder sends the partner, a workstream's own reads
	// among them, and never on the token endpoint (the token client
	// builds its own request). Addressing for the participant's own system,
	// never a change to the message: the body bytes are untouched. nil ⇒ none.
	backendHeaders http.Header
	// noBackendCorrelation: the leg's id is not sent as X-Correlation-Id
	// (WithoutBackendCorrelation).
	noBackendCorrelation bool
	// backendDeadline bounds each call to the partner's system, measured
	// from the leg's arrival at this gateway (WithBackendDeadline); 0 sets
	// none of its own.
	backendDeadline time.Duration

	// conformance is the policy of the gateway this responder runs in, passed
	// as an option because NewNativeResponder runs before engine.New. The zero
	// value is strict, so a responder built without the option is today's
	// behavior.
	conformance ConformancePolicy
	// moduleAbsent runs the responder with module 3 not loaded
	// (WithoutConformanceModuleForTest, a test build only). The zero value loads it.
	moduleAbsent bool
	// emitFinding is bound by engine.New (bindFindingEmitter) because no
	// gateway exists when this responder is constructed. nil is safe.
	emitFinding func(ConformanceFinding)
}

// NativeOption configures optional nativeResponder behavior.
type NativeOption func(*nativeResponder)

// RequireSharedLineForTest reports whether the participant's REQUIRE_SHARED_LINE
// reached this responder (WithRequireSharedLine), so the build that wires it
// can be proven from another package.
func (n *nativeResponder) RequireSharedLineForTest() bool { return n.requireSharedLine }

// ClientForTest is the client the responder forwards to the payer's system with.
func (n *nativeResponder) ClientForTest() *http.Client { return n.client }

// WithUpstreamParty names whose own system the responder forwards to, as its
// errors and log lines say ("upstream provider …"): a provider's gateway
// forwarding the payer's attachment request to its own Task endpoint. The
// default is the payer's.
func WithUpstreamParty(party string) NativeOption {
	return func(n *nativeResponder) { n.party = party }
}

// upstreamParty is whose system the responder forwards to.
func (n *nativeResponder) upstreamParty() string {
	if n.party == "" {
		return "payer"
	}
	return n.party
}

// forwardHeadersKey carries the headers a leg's handler sets on its forward
// to the participant's own system.
type forwardHeadersKey struct{}

// withForwardHeaders returns ctx carrying h for the forward (nativeResponder.post).
func withForwardHeaders(ctx context.Context, h http.Header) context.Context {
	return context.WithValue(ctx, forwardHeadersKey{}, h)
}

// forwardHeadersFrom is the headers withForwardHeaders set, nil when none.
func forwardHeadersFrom(ctx context.Context) http.Header {
	h, _ := ctx.Value(forwardHeadersKey{}).(http.Header)
	return h
}

// WithBackendHeaders sets fixed request headers for a partner system that
// routes on one (PAYER_DAVINCI_BACKEND_HEADERS). Every request to the partner's
// bases carries them; the token endpoint never does, and neither does a
// redirect hop to another origin than the request's own. nil or empty ⇒
// nothing added.
// A header the gateway sets itself (BackendRequestHeaders: X-Correlation-Id,
// X-SHN-Requester, X-SHN-Edited among them) is never one of them: on a
// request to the partner's system it is only ever the gateway's own, or absent.
func WithBackendHeaders(h http.Header) NativeOption {
	return func(n *nativeResponder) {
		if len(h) == 0 {
			return
		}
		n.backendHeaders = h.Clone()
		own := BackendRequestHeaders()
		for k := range n.backendHeaders {
			if slices.Contains(own, http.CanonicalHeaderKey(k)) {
				delete(n.backendHeaders, k)
			}
		}
		if len(n.backendHeaders) == 0 {
			n.backendHeaders = nil
			return
		}
		// They were configured for the partner's own origin: a redirect to
		// another origin carries none of them, as it carries no Authorization.
		n.client = smartauth.ParticipantClientWith(n.client, n.backendHeaders)
	}
}

// WithoutBackendCorrelation stops the leg's id being sent to the partner's
// system as X-Correlation-Id (PAYER_DAVINCI_BACKEND_CORRELATION=off), for a
// system that validates that header its own way. The default sends it.
func WithoutBackendCorrelation() NativeOption {
	return func(n *nativeResponder) { n.noBackendCorrelation = true }
}

// WithBackendDeadline bounds each call to the partner's system at d from the
// leg's arrival at this gateway (PAYER_DAVINCI_BACKEND_TIMEOUT), so the work
// before the call (the member's lookup, a listing read, a token) counts
// against it too; a call outside an inbound leg counts from its own start. A
// system that has not answered by then is the partner's timeout: the
// requester is answered this gateway's own framed 504 while its leg budget
// still has room to carry it, instead of the requester giving up first and
// the call being cut short unanswered. d <= 0 sets no deadline of the
// responder's own.
func WithBackendDeadline(d time.Duration) NativeOption {
	return func(n *nativeResponder) { n.backendDeadline = d }
}

// applyBackendHeaders adds the partner's fixed request headers to req.
func (n *nativeResponder) applyBackendHeaders(req *http.Request) {
	for k, v := range n.backendHeaders {
		req.Header[k] = append([]string(nil), v...)
	}
}

// WithDeclaredContractVersions supplies the operator-declared contract tokens
// for the partner endpoint; legs whose contract shares no line refuse legibly
// instead of forwarding (the foreign-endpoint filter).
func WithDeclaredContractVersions(tokens []string) NativeOption {
	return func(n *nativeResponder) { n.declaredContractVersions = tokens }
}

// WithRequireSharedLine is the participant's opt-in to refusing, as routing,
// a leg whose contract shares no line with the partner's declared tokens
// (WithDeclaredContractVersions). Unset, such a leg is forwarded as sent and
// recorded.
func WithRequireSharedLine(on bool) NativeOption {
	return func(n *nativeResponder) { n.requireSharedLine = on }
}

// WithOwnContractVersions supplies THIS deployment's declared contract tokens —
// the "own" half of the foreign-peer filter, and the
// sibling of WithDeclaredContractVersions, which supplies the PEER's half. Without
// it the filter fell back to the library build constant, so a deployment that
// declared 2.2 routed substrate legs at 2.2 yet refused to forward to a 2.2-only
// Da Vinci partner. Empty ⇒ the build default.
func WithOwnContractVersions(tokens []string) NativeOption {
	return func(n *nativeResponder) { n.ownContractVersions = tokens }
}

// ownDeclared is this responder's declared-set accessor — the nativeResponder mirror
// of Gateway.declaredContractVersions(), with the same empty-means-build-default
// rule, so the two halves of "what do we speak" cannot diverge.
func (n *nativeResponder) ownDeclared() []string {
	if len(n.ownContractVersions) > 0 {
		return n.ownContractVersions
	}
	return DefaultContractVersions()
}

var _ LegResponder = (*nativeResponder)(nil)

// NewNativeResponder builds the native-forward Responder over a ready *http.Client
// (in production a smartauth bearer client; in tests a fixed-bearer client).
// baseURL is the participant's own system. clock is the responder's own
// clock; nil ⇒ time.Now. Each compiled-in workstream's forward state is
// built before the options run, so a workstream's own options (the PA
// adapter's WithCRDService and WithPASStore among them) write into it.
//
// Returns the concrete *nativeResponder (not the LegResponder interface): every
// existing caller assigns the result to a LegResponder-typed slot or field (still
// legal — *nativeResponder satisfies LegResponder, var _ below), but app.go's
// checks-runner wiring needs SetEndpointEvidence, which is not part of the public
// LegResponder seam — a caller that only wants LegResponder narrows implicitly.
func NewNativeResponder(client *http.Client, baseURL string, clock func() time.Time, opts ...NativeOption) *nativeResponder {
	if clock == nil {
		clock = time.Now
	}
	n := &nativeResponder{client: smartauth.ParticipantClient(client), baseURL: baseURL, clock: clock}
	n.states = workstreamNativeStates(n)
	for _, o := range opts {
		o(n)
	}
	return n
}

func (n *nativeResponder) Handle(ctx context.Context, leg, corrID, subjectPCI string, requestFHIR []byte) (LegResult, error) {
	ctx = withResponderCorrelation(ctx, corrID)
	// Its one forward to the payer's system is recorded, so a failure can say
	// whether the system was asked.
	exchangeOf(ctx).trackForward()
	// Foreign-peer version filter: same rule as the
	// substrate OriginateLeg filter, sourced from the operator's per-peer
	// declaration instead of the registry. Refuse-before-forward: a refused
	// leg sends ZERO bytes to the partner.
	//
	// This stays ARM-1-ONLY (selectContractToken,
	// intersection-only) BY CONSTRUCTION — the forwarded body is PROVIDER-
	// BUILT bytes, not this gateway's own build product, so re-labeling or
	// chaining it under a native-reach/transform-chain token is out of scope
	// (transform-at-the-forward-edge is a recorded deferral). Pinned by
	// TestNativeForwardStaysArm1.
	contract, cerr := legContract(leg)
	if cerr != nil {
		// ok-guard: the unchecked map index this replaces returned the
		// zero legSpec for an unknown leg, whose empty Contract silently SKIPPED the
		// foreign-peer version filter. A legType this responder does not know must
		// fail closed, not forward unfiltered bytes to the partner.
		return LegResult{}, cerr
	}
	if contract != "" && len(n.declaredContractVersions) > 0 {
		// D1a: the DECLARED set, not the library build constant — a deployment that
		// declares 2.2 must be willing to forward to a 2.2-only partner.
		own := n.ownDeclared()
		if _, refused := selectContractToken(own, n.declaredContractVersions, true, contract); refused && !n.requireSharedLine {
			// No shared line: forwarded as sent by default, and recorded
			// (linecarry.go). Only the participant's own setting refuses.
			noteLineCarried(ctx, LineCarriedRequest, ObserverEvent{
				Direction: "ingress", LegType: leg, CorrelationID: corrID, Counterpart: "partner Da Vinci endpoint",
				Detail: "forwarded as sent; partner Da Vinci endpoint declares " +
					declaredOrNone(sortedTokens(contract, contractLineSet(n.declaredContractVersions, contract))) +
					"; this gateway speaks " + strings.Join(sortedTokens(contract, contractLineSet(own, contract)), ","),
			})
		} else if refused {
			exchangeOf(ctx).refusing(RefusalRouting)
			return LegResult{
				Status: http.StatusUnprocessableEntity,
				Message: (&RouteRefusalError{
					Contract: contract, LegType: leg, Recipient: "partner Da Vinci endpoint",
					Own:  sortedTokens(contract, contractLineSet(own, contract)),
					Peer: sortedTokens(contract, contractLineSet(n.declaredContractVersions, contract)),
				}).Error(),
			}, nil
		}
	}
	// The network's request, as it arrived. The workstream declaring the leg
	// sends it to the participant's own system (forwardFor): exactly, or with
	// only its registered edits.
	in := relay.NewBody(requestFHIR, relay.OriginPeerFrame)
	if forward := forwardFor(leg); forward != nil {
		return forward(n, ctx, contract, leg, corrID, subjectPCI, in, requestFHIR)
	}
	// A leg no compiled-in workstream forwards; defensive, since only such
	// workstreams' legs are routed here.
	return LegResult{}, fmt.Errorf("engine: nativeResponder: unhandled leg %q", leg)
}

// systemAnsweredKey is the context key for the hook a workstream attaches
// to learn that the participant's own system answered a forward.
type systemAnsweredKey struct{}

// withSystemAnswered attaches f, called once the participant's own system
// answers a forward on this exchange (any status): from then on the system
// may have acted on the request.
func withSystemAnswered(ctx context.Context, f func()) context.Context {
	return context.WithValue(ctx, systemAnsweredKey{}, f)
}

// systemAnswered calls the hook the exchange attached, if any.
func systemAnswered(ctx context.Context) {
	if f, _ := ctx.Value(systemAnsweredKey{}).(func()); f != nil {
		f()
	}
}

// forwardHandler sends one leg the native responder has admitted (the core's
// version rule) to the participant's own system and answers with its reply:
// in is the network's request as it arrived, contract the leg's contract.
type forwardHandler func(n *nativeResponder, ctx context.Context, contract, leg, corrID, subjectPCI string, in relay.Body, requestFHIR []byte) (LegResult, error)

// upstreamReply is a 2xx or non-2xx answer from the participant's own
// system: its bytes as they arrived, sealed (body) and as read by this
// gateway's own parsers (raw), and the media type it was answered with
// (application/fhir+json when the system named none).
type upstreamReply struct {
	body        relay.Body
	raw         []byte
	contentType string
	// declared is the Content-Type the upstream sent ("" when it sent none).
	declared string
	// status is the HTTP status the system answered with.
	status int
	// headers are the headers the network carries of the answer, of any
	// status, and notCarried the record of one it does not.
	headers    map[string]string
	notCarried []string
	// locations are a 2xx answer's Location values as the system answered
	// them, and answeredAt the URL that answer came from, after any redirect
	// the forward followed: the target a relative Location is resolved
	// against (RFC 9110 section 10.2.2). Neither is carried as a header; a
	// workstream's own forward reads them (E-16).
	locations  []string
	answeredAt *url.URL
	// redirected says the answer came after the call was redirected: a hop
	// the connector observed, or a final request other than the one sent. The
	// answer is then from another address than the one this gateway chose.
	redirected bool
}

// post forwards the request p on leg to base+path, after checking p against
// the leg's row for a recipient's request to its own system (a refused
// payload is a no-response fault: nothing is sent). An upstream that RETURNS
// an HTTP response — any status — is the recipient's answer: 2xx →
// (reply, LegResult{}, nil); non-2xx → (reply, LegResult{Status:<code>,
// Response:<upstream body, relayed>}, nil) for verbatim relay. A NO-RESPONSE
// fault (build/dial/read, or no answer by the responder's deadline) is
// (upstreamReply{}, LegResult{}, error) → responderFailed answers it as this
// gateway's own framed 502 or 504 (responderFailure).
func (n *nativeResponder) post(ctx context.Context, base, path string, p relay.Payload, leg, label string) (upstreamReply, LegResult, error) {
	return n.postVia(ctx, n.client, base, path, p, leg, label)
}

// postVia is post, sent with client: the CRD legs send with the CDS client
// (cdsHTTPClient), every other leg with the responder's own.
func (n *nativeResponder) postVia(ctx context.Context, client *http.Client, base, path string, p relay.Payload, leg, label string) (upstreamReply, LegResult, error) {
	return n.sendVia(ctx, client, http.MethodPost, base+path, nil, p, leg, label)
}

// getVia reads target with client: a GET with no body, p being the network's
// request it carries, which is empty (a read has none) and is checked against
// the leg's row as a POST's body is. target is sent exactly as built, its path
// and query never parsed again. It shares every failure class, the deadline,
// the backend record, the record of a resend after a 401 and of a redirect,
// and the leg's id sent to the system, with post.
func (n *nativeResponder) getVia(ctx context.Context, client *http.Client, target *url.URL, p relay.Payload, leg, label string) (upstreamReply, LegResult, error) {
	return n.sendVia(ctx, client, http.MethodGet, target.String(), target, p, leg, label)
}

// sendVia sends the request p on leg to rawURL with method and client: a POST
// carries p as its body, with its media type; a GET carries none, and asks
// for FHIR JSON. target, when set, is the URL the request is sent to as
// built, in place of rawURL parsed again; rawURL then only names it in log
// lines, which read its host alone.
func (n *nativeResponder) sendVia(ctx context.Context, client *http.Client, method, rawURL string, target *url.URL, p relay.Payload, leg, label string) (upstreamReply, LegResult, error) {
	// The label names whose system the call is to: the payer's, unless the
	// responder forwards to another party's (WithUpstreamParty).
	label = n.upstreamParty() + " " + label
	k := relay.Key{Leg: leg, Role: relay.RoleRecipient, Direction: relay.DirectionRequest, Outcome: relay.OutcomeCarried}
	body, err := relay.Transmit(p, relay.Check(k))
	if err != nil {
		// The responder has no gateway: the refusal is logged here and
		// observed by the inbound handler (responderFailed).
		(*Gateway)(nil).ownershipRefused(k, err)
		return upstreamReply{}, LegResult{}, fmt.Errorf("upstream %s request not sent: %w", label, err)
	}
	// A read, and a delete, carry no body: one handed a body would send a
	// request other than the network's.
	read := method == http.MethodGet || method == http.MethodDelete
	if read && len(body) != 0 {
		return upstreamReply{}, LegResult{}, fmt.Errorf("upstream %s request not sent: a %s carries no body", label, method)
	}
	// The call runs under the responder's own deadline, when it has one;
	// the request's end still cuts it short (callEndedClass reads which).
	callCtx := ctx
	if n.backendDeadline > 0 {
		arrived, ok := legArrival(ctx)
		if !ok {
			arrived = time.Now()
		}
		var cancel context.CancelFunc
		callCtx, cancel = context.WithDeadline(ctx, arrived.Add(n.backendDeadline))
		defer cancel()
	}
	timedOut := func() bool {
		return n.backendDeadline > 0 && ctx.Err() == nil && errors.Is(callCtx.Err(), context.DeadlineExceeded)
	}
	// The gateway's own work before the call (validation, the member's
	// lookup) used the whole deadline: the operation is not sent, and the
	// time is not the payer's system's failure. A read of that system that
	// ran first (the member's lookup, a workstream's own read) is still
	// recorded, and the last one is the exchange's backend.
	if timedOut() {
		logDeadlineSpent(ctx, label, leg, n.backendDeadline)
		return upstreamReply{}, LegResult{}, &deadlineSpent{deadline: n.backendDeadline}
	}
	// A call its connector sends again with a refreshed credential after a 401
	// is noted on the record as one more call, and why.
	refreshCtx, refresh := smartauth.WithCredentialRefreshObservation(callCtx)
	refreshCtx, redirects := smartauth.WithRedirectObservation(refreshCtx)
	var reqBody io.Reader
	if !read {
		reqBody = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(refreshCtx, method, rawURL, reqBody)
	if err != nil {
		return upstreamReply{}, LegResult{}, fmt.Errorf("upstream %s request build failed: %w", label, err)
	}
	if target != nil {
		u := *target
		req.URL, req.Host = &u, u.Host
	}
	if read {
		// A FHIR read or delete, as a direct client makes it: no body, no
		// media type, and the answer asked for as FHIR JSON, which the
		// network reads.
		req.Header.Set("Accept", "application/fhir+json")
	} else {
		// Each leg's own media type (or the sender's declared FHIR media
		// type), as a direct client would send it: application/json on a
		// FHIR operation only when its sender declared it.
		ct := nativeRequestMediaType(ctx, p)
		req.Header.Set("Content-Type", ct)
		req.Header.Set("Accept", acceptFor(ct))
	}
	n.applyBackendHeaders(req)
	// The requester's Prefer, as its gateway framed it, on the leg's forward
	// alone (requestpreferences.go); the Accept above is the leg's own. The
	// backend headers never carry a Prefer (BackendRequestHeaders), so only a
	// subscriber's own, on this forward, can win over it.
	applyRequestPreferences(ctx, req, forwardHeadersFrom(ctx))
	// The headers a leg's handler sets on this forward (withForwardHeaders: a
	// subscriber's If-Match and Prefer, and an edit its gateway disclosed), and the disclosure
	// of each registered edit the network discloses on it (E-11).
	for name, values := range forwardHeadersFrom(ctx) {
		req.Header[name] = append([]string(nil), values...)
	}
	// The leg's authenticated sender, on a leg that states it
	// (requesterstatement.go): set here alone, over anything else.
	if st, ok := requesterStatementFrom(ctx); ok {
		req.Header.Set(RequesterHeader, st.header())
	}
	setEditedHeader(req.Header, p)
	if n.noBackendCorrelation {
		req.Header.Del(CorrelationHeader)
	} else {
		setBackendCorrelation(ctx, req)
	}
	capture, _ := ctx.Value(nativeCertificationKey{}).(*nativeCertificationCapture)
	if capture != nil {
		capture.attempted = true
		capture.request = append([]byte(nil), body...)
		capture.response = nil
	}
	// The forward's event names the registered edits it is sent with (the
	// adaptive address restore, E-13); the record names them once the bytes
	// are sent (below).
	n.emitDiagnosticDetail(ctx, "native.request", body, true, 0, relayEditsDetail(p.Edits()), req, req.Header)
	// Whether the request was written decides what a failure tells the
	// requester: before, the payer's system never saw it; after, it may have
	// acted on it.
	var wrote atomic.Bool // once any attempt was written, it may have been received
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				wrote.Store(true)
			}
		},
	}))
	started := time.Now()
	x := exchangeOf(ctx)
	var callStart time.Time
	if x != nil {
		callStart = n.now()
	}
	resp, err := client.Do(req)
	x.resent(refresh.Resends())
	x.redirected(redirects.Hops())
	// The system answered with a redirect within its origin that would change
	// the request's method or drop its body: the hop was not sent, and its 3xx
	// is the system's answer, carried below as any answer that is not a 2xx.
	// This gateway's operator is told why (smartauth.RefuseMethodChangeRedirect).
	if err == nil && resp != nil && slices.Contains(redirects.Hops(), smartauth.RedirectMethodChangeRefused) {
		logMethodChangeRedirect(ctx, label, leg, resp.StatusCode)
	}
	// The system redirected the forward from https to http: the hop was not
	// sent (smartauth.CheckRedirect). The system answered, with its 3xx, and
	// the request was sent to it, so it is refused as delivered on message
	// integrity (responderFailed).
	// The response is the system's own 3xx. A token endpoint's downgrade has
	// none (the request was never sent), and fails as any token failure
	// does, below.
	if err != nil && errors.Is(err, smartauth.ErrCleartextRedirect) && resp != nil {
		x.backend(resp.StatusCode, x.since(n.now, callStart), BackendHTTP3xx)
		x.sent(p)
		systemAnswered(ctx)
		logUpstreamAbandoned(ctx, label, leg, rawURL, time.Since(started), true)
		return upstreamReply{}, LegResult{}, &upstreamFailure{err: fmt.Errorf("upstream %s redirected from https to http: %w", label, err), sent: true, cleartextRedirect: true}
	}
	// The system redirected the forward, a request that carries a body, to
	// another origin: the hop was not sent (smartauth.ErrCrossOriginBodyRedirect).
	// The system answered, with its 3xx, and the request was sent to it, so it
	// is refused as delivered, on routing (responderFailed). The failure
	// carries the refusal alone, never net/http's URL error, which holds the
	// redirect's path and query; this gateway's log names the cause for its
	// own operator.
	if cross := (*smartauth.CrossOriginRedirectError)(nil); err != nil && errors.As(err, &cross) && resp != nil {
		x.backend(resp.StatusCode, x.since(n.now, callStart), BackendHTTP3xx)
		x.sent(p)
		systemAnswered(ctx)
		logCrossOriginRedirect(ctx, label, leg, cross)
		return upstreamReply{}, LegResult{}, &upstreamFailure{err: fmt.Errorf("upstream %s: %w", label, cross), sent: true, crossOriginRedirect: cross.Origin}
	}
	if err != nil {
		class := callEndedClass(callCtx, backendClass(0, err))
		if timedOut() {
			// Past the deadline whatever failed (a token endpoint as slow as
			// the system itself): the system's timeout, not its credentials.
			class = BackendTimeout
		}
		x.backend(0, x.since(n.now, callStart), class)
		// A request whose bearer could not be obtained was never sent.
		sent := wrote.Load() && !smartauth.IsTokenAcquisitionError(err)
		if sent {
			// Written before the call failed: the edits were sent.
			x.sent(p)
		}
		if timedOut() {
			logUpstreamTimedOut(ctx, label, leg, rawURL, n.backendDeadline, sent)
			return upstreamReply{}, LegResult{}, &upstreamFailure{err: fmt.Errorf("upstream %s did not answer within %s: %w", label, n.backendDeadline, err), sent: sent, timedOut: true}
		}
		logUpstreamAbandoned(ctx, label, leg, rawURL, time.Since(started), sent)
		return upstreamReply{}, LegResult{}, &upstreamFailure{err: fmt.Errorf("upstream %s unreachable: %w", label, err), sent: sent}
	}
	// The payer's system answered: the edits the forward carried were sent.
	x.sent(p)
	systemAnswered(ctx)
	defer resp.Body.Close()
	// The answer is read to the limit its requester reads on this leg
	// (answerBodyLimit): 8 MiB unless the leg's requester reads more. One
	// over 8 MiB holds the body budget until it is answered.
	bodyLimit := answerBodyLimit(ctx, leg)
	counted := &countingReader{r: resp.Body}
	rb, err := readLargeAnswer(counted, resp.ContentLength, int64(bodyLimit), func() bool { return takeAnswerBudget(ctx) }, errAnswerAtCapacity)
	n.emitDiagnostic(ctx, "native.response", rb, resp.StatusCode, diagnosticReadDetail(err, len(rb), bodyLimit), req, resp.Header)
	// An answer over what this gateway reads is never relayed cut short: the
	// system answered, so the refusal says it was delivered (responderFailed).
	if isBodyTooLarge(err) {
		x.backend(resp.StatusCode, x.since(n.now, callStart), backendClass(resp.StatusCode, nil))
		return upstreamReply{}, LegResult{}, &upstreamFailure{err: fmt.Errorf("upstream %s answer over %d bytes: %w", label, bodyLimit, errAnswerTooLarge), sent: true, answerRead: counted.n}
	}
	// An answer over 8 MiB this gateway has no room to hold now is refused
	// as delivered too, with a wait: the system answered.
	if errors.Is(err, errAnswerAtCapacity) {
		x.backend(resp.StatusCode, x.since(n.now, callStart), backendClass(resp.StatusCode, nil))
		return upstreamReply{}, LegResult{}, &upstreamFailure{err: fmt.Errorf("upstream %s answer over %d bytes: %w", label, maxPartnerBody, errAnswerAtCapacity), sent: true, answerRead: counted.n}
	}
	if capture != nil {
		capture.response = append([]byte(nil), rb...)
	}
	if err != nil {
		class := callEndedClass(callCtx, bodyReadClass(err))
		if timedOut() {
			class = BackendTimeout
		}
		x.backend(resp.StatusCode, x.since(n.now, callStart), class)
		if timedOut() {
			logUpstreamTimedOut(ctx, label, leg, rawURL, n.backendDeadline, true)
			return upstreamReply{}, LegResult{}, &upstreamFailure{err: fmt.Errorf("upstream %s answer not read within %s: %w", label, n.backendDeadline, err), sent: true, timedOut: true}
		}
		logUpstreamAbandoned(ctx, label, leg, rawURL, time.Since(started), true)
		return upstreamReply{}, LegResult{}, &upstreamFailure{err: fmt.Errorf("upstream %s read failed: %w", label, err), sent: true}
	}
	x.backend(resp.StatusCode, x.since(n.now, callStart), backendClass(resp.StatusCode, nil))
	reply, result, err := upstreamAnswer(resp, rb, label)
	if reply.status/100 == 2 && reply.answeredAt == nil {
		// A transport that names no request answered the one sent.
		u := *req.URL
		reply.answeredAt = &u
	}
	for _, value := range reply.notCarried {
		x.answerHeaderNotCarried(value)
	}
	// Read from the hops the connector observed and, for a client that
	// observes none, from the request that was answered.
	reply.redirected = len(redirects.Hops()) > 0 || (resp.Request != nil && resp.Request.URL != nil && resp.Request.URL.String() != req.URL.String())
	return reply, result, err
}

// now is the responder's clock; a responder built without the constructor
// (tests) reads the wall clock.
func (n *nativeResponder) now() time.Time {
	if n.clock == nil {
		return time.Now()
	}
	return n.clock()
}

// setBackendCorrelation names the leg on a request to the participant's own
// system: X-Correlation-Id carries the leg's id, the id the network's records
// and both gateways' access lines know the exchange by, so the participant's
// logs join them. It is metadata about the request, as a participant's own
// routing headers are: the message bytes are untouched, and a system that
// ignores the header is sent exactly what it was sent before. An id that is
// not one bounded token (a Claim may name its own) is not sent: a header is
// never the reason the request fails.
func setBackendCorrelation(ctx context.Context, req *http.Request) {
	req.Header.Del(CorrelationHeader)
	if corr, _ := ctx.Value(responderCorrelationKey{}).(string); correlationShape.MatchString(corr) {
		req.Header.Set(CorrelationHeader, corr)
	}
}

type responderCorrelationKey struct{}

// withResponderCorrelation names the exchange a responder call serves, so a
// line about that call can name it too.
func withResponderCorrelation(ctx context.Context, corrID string) context.Context {
	return context.WithValue(ctx, responderCorrelationKey{}, corrID)
}

// logCrossOriginRedirect tells this gateway's operator that its participant's
// system redirected a request that carries a body to another origin, which
// was not followed: the registered endpoint is to be pointed at the final
// address. It names the redirect's status and origin, never its path or
// query.
func logCrossOriginRedirect(ctx context.Context, label, leg string, cross *smartauth.CrossOriginRedirectError) {
	corr, _ := ctx.Value(responderCorrelationKey{}).(string)
	log.Printf("gateway: upstream %s: your system answered %d, a redirect to another origin (%s), and a request that carries a body is not sent there: point the registered endpoint at the final address (leg %s, correlation %s)", label, cross.StatusCode, cross.Origin, leg, corr)
}

// logMethodChangeRedirect tells this gateway's operator that its participant's
// system answered a request that carries a body with a redirect within its
// origin that would have changed the request's method or dropped its body,
// which was not followed: the system's 3xx was carried as its answer. It
// names the status only, never the redirect's address.
func logMethodChangeRedirect(ctx context.Context, label, leg string, status int) {
	corr, _ := ctx.Value(responderCorrelationKey{}).(string)
	log.Printf("gateway: upstream %s: your system answered %d to a request that carries a body, a redirect that would change its method or drop its body; it is not followed, and your system's %d is the answer: answer with 307 or 308, or point the registered endpoint at the final address (leg %s, correlation %s)", label, status, status, leg, corr)
}

// logUpstreamAbandoned writes the payer gateway's own line when its call to
// its participant's system ended because the request it serves ended: most
// often the requester stopped waiting (its hub-leg budget ran out, or it went
// away), or this gateway is shutting down. Without it only the requester logs
// the timeout, and the payer side's operator cannot see that an answer from
// their system was abandoned. It names the elapsed time, the upstream host
// (never the path or query), the leg, the correlation id and whether the
// request was written; never a body, a header or a credential. A call that
// failed while its request was still live is "unreachable", not this line.
func logUpstreamAbandoned(ctx context.Context, label, leg, rawURL string, elapsed time.Duration, written bool) {
	cause := ctx.Err()
	if cause == nil {
		return
	}
	host := ""
	if u, err := url.Parse(rawURL); err == nil {
		host = u.Hostname()
	}
	corr, _ := ctx.Value(responderCorrelationKey{}).(string)
	wrote := "no"
	if written {
		wrote = "yes"
	}
	log.Printf("gateway: upstream %s call abandoned after %.1fs: the request it serves ended (%v) (host %s, leg %s, correlation %s, request written: %s)", label, elapsed.Seconds(), cause, host, leg, corr, wrote)
}

// deadlineSpent is a forward never sent: the responder's deadline had passed
// before the call, spent on this gateway's own work. It is not the payer
// system's failure.
type deadlineSpent struct{ deadline time.Duration }

func (e *deadlineSpent) Error() string {
	return fmt.Sprintf("the deadline for the payer's system (%s) passed before the call was sent", e.deadline)
}

// logDeadlineSpent writes the payer gateway's line for a forward it never
// sent because its own work before the call used the deadline.
func logDeadlineSpent(ctx context.Context, label, leg string, deadline time.Duration) {
	corr, _ := ctx.Value(responderCorrelationKey{}).(string)
	log.Printf("gateway: upstream %s call not sent: this gateway's own work used its %s deadline for its system: answered 504 (leg %s, correlation %s)", label, deadline, leg, corr)
}

// logUpstreamTimedOut writes the payer gateway's own line when its call to
// its participant's system ran past the responder's deadline: the system's
// timeout, answered by this gateway as its own 504 while the requester was
// still waiting. Like logUpstreamAbandoned it names the upstream host (never
// the path or query), the leg and the correlation id, and whether the
// request was written; never a body, a header or a credential.
func logUpstreamTimedOut(ctx context.Context, label, leg, rawURL string, deadline time.Duration, written bool) {
	host := ""
	if u, err := url.Parse(rawURL); err == nil {
		host = u.Hostname()
	}
	corr, _ := ctx.Value(responderCorrelationKey{}).(string)
	wrote := "no"
	if written {
		wrote = "yes"
	}
	log.Printf("gateway: upstream %s call timed out after %s, this gateway's deadline for its system: answered 504 (host %s, leg %s, correlation %s, request written: %s)", label, deadline, host, leg, corr, wrote)
}

// upstreamAnswer classifies a read upstream response for post and get.
func upstreamAnswer(resp *http.Response, rb []byte, label string) (upstreamReply, LegResult, error) {
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/fhir+json"
	}
	reply := upstreamReply{body: relay.NewBody(rb, relay.OriginUpstreamResponse), raw: rb, contentType: ct, declared: resp.Header.Get("Content-Type"), status: resp.StatusCode}
	// Any answer states its headers, a refusal or an error as a 2xx does: a
	// payer's Retry-After on its 429 or 503 is its back-off, which a direct
	// call would have read.
	reply.headers, reply.notCarried = answerHeadersOf(resp)
	if resp.StatusCode/100 != 2 {
		// Whether it fits the sealed answer is decided exactly when it is
		// sealed (buildResponseLeg), as a 2xx answer's is.
		return reply, LegResult{Status: resp.StatusCode, Response: relay.Exact(reply.body, resp.Header.Get("Content-Type")), AnswerHeaders: reply.headers}, nil
	}
	reply.locations = slices.Clone(resp.Header.Values("Location"))
	if resp.Request != nil && resp.Request.URL != nil {
		u := *resp.Request.URL
		reply.answeredAt = &u
	}
	return reply, LegResult{}, nil
}

type legArrivalKey struct{}

// withLegArrival notes when an inbound leg reached this gateway, the start
// of the responder's deadline for its participant's system.
func withLegArrival(ctx context.Context, at time.Time) context.Context {
	return context.WithValue(ctx, legArrivalKey{}, at)
}

// legArrival is when the leg ctx serves reached this gateway, if it is an
// inbound leg.
func legArrival(ctx context.Context) (time.Time, bool) {
	at, ok := ctx.Value(legArrivalKey{}).(time.Time)
	return at, ok
}
