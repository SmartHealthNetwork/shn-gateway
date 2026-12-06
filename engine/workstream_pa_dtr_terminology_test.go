//go:build !shn_coreonly

package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
)

// A DTR client's ValueSet $expand and $log-questionnaire-errors report, driven
// through the provider's ingress and the in-process network: each is
// carried as sent to one payer, named by its DTR base or, at the plain base,
// by the issuer record, and the payer's answer reaches the client as its
// system wrote it.

const (
	termVS = "https://payer.example/fhir/ValueSet/oxygen-devices"
	termQ  = issuerQ
)

// termExchange is the in-process exchange with both calls' four routes
// mounted, recording each exchange.
func termExchange(t *testing.T, level ConformanceEnforcement, opts ...func(*Config)) (*inProcessExchange, http.Handler, *exchangeRecords) {
	t.Helper()
	env := newInProcessExchange(t)
	env.originator.cfg.ConformanceEnforcement = level
	var got exchangeRecords
	env.originator.cfg.ExchangeObserved = got.observe
	for _, o := range opts {
		o(&env.originator.cfg)
	}
	mux := http.NewServeMux()
	for _, p := range []string{patternDTRExpandPayer, patternDTRExpandPlain} {
		mux.HandleFunc(p, env.originator.ingressRoute(RouteDTRExpand))
	}
	for _, p := range []string{patternDTRErrorLogPayer, patternDTRErrorLogPlain} {
		mux.HandleFunc(p, env.originator.ingressRoute(RouteDTRErrorLog))
	}
	return env, mux, &got
}

// expandParams is a $expand naming url (with its "|version", if any) in the
// client's own layout.
func expandParams(url string, extra ...string) []byte {
	return ehrParams(append([]string{`{"name":"url","valueUri":"` + url + `"}`}, extra...)...)
}

// errorLog21 is a 2.1.0 report naming canonical, with the OperationOutcome it
// reports.
func errorLog21(canonical string) []byte {
	return ehrParams(`{"name":"questionnaire","valueCanonical":"`+canonical+`"}`,
		`{"name":"outcome","resource":{"resourceType":"OperationOutcome","issue":[{"severity":"error","code":"processing","diagnostics":"CQL library failed to load"}]}}`)
}

// recordTerm records canonical k as issued by payer (env's payer when "").
func recordTerm(t *testing.T, env *inProcessExchange, k DTRIssuerKey, payer string) {
	t.Helper()
	st, ok := env.originator.dtrIssuers()
	if !ok {
		t.Fatal("no issuer record")
	}
	if payer == "" {
		payer = env.payerID
	}
	mustRecordIssuer(t, st, k, DTRIssuerRecord{Payer: payer, Line: "2.2"})
}

// termSent is the one request that left the gateway, its transaction type and
// the body the payer's side received, unframed.
func termSent(t *testing.T, env *inProcessExchange) (string, []byte) {
	t.Helper()
	env.substrate.mu.Lock()
	names, req := slices.Clone(env.substrate.sentNames), slices.Clone(env.substrate.lastReq)
	env.substrate.mu.Unlock()
	if len(names) != 1 {
		t.Fatalf("requests sent: %v, want one", names)
	}
	if shnsdk.IsFramed(req) {
		_, body, err := shnsdk.DecodeHTTPFrame(req)
		if err != nil {
			t.Fatalf("decode request frame: %v", err)
		}
		req = body
	}
	return names[0], req
}

// termCase is one call: where it is posted and what it is.
type termCase struct {
	name   string
	call   dtrCanonicalCall
	plain  string
	payer  string
	tx     string
	key    DTRIssuerKey
	body   func(canonical string) []byte
	answer []byte
}

var termCases = []termCase{
	{name: "$expand", call: dtrExpandCall, plain: "/ValueSet/$expand", payer: "/dtr/payer/payer/ValueSet/$expand",
		tx: "pa." + legDTRValueSetExpand, key: DTRIssuerKey{URL: termVS, Version: "3"},
		body:   func(c string) []byte { return expandParams(c) },
		answer: []byte("{ \"resourceType\" : \"ValueSet\", \"url\" : \"" + termVS + "\", \"expansion\" : { \"contains\" : [ { \"code\" : \"E1390\" } ] } }")},
	{name: "error report", call: dtrErrorLogCall, plain: "/Questionnaire/$log-questionnaire-errors", payer: "/dtr/payer/payer/Questionnaire/$log-questionnaire-errors",
		tx: "pa." + legDTRQuestionnaireErrorLog, key: DTRIssuerKey{URL: termQ, Version: "1"},
		body:   errorLog21,
		answer: []byte(`{"resourceType":"OperationOutcome","issue":[{"severity":"information","code":"informational"}]}`)},
}

func (c termCase) canonical(k DTRIssuerKey) string {
	if k.Version == "" {
		return k.URL
	}
	return k.URL + "|" + k.Version
}

// Each call, at every level, is carried as the client sent it, byte for
// byte, on its own leg, and the payer's answer reaches the client as its
// system wrote it: at the payer's DTR base, naming no issuer match, and at
// the plain base routed by the issuer record, stating how it matched.
func TestDTRTerminology_CarriedAsSentAndAnsweredAsWritten(t *testing.T) {
	for _, level := range allLevels {
		for _, c := range termCases {
			for _, at := range []struct {
				name, path, match string
				named             DTRIssuerKey
			}{
				{"the payer's base", c.payer, "", c.key},
				{"the plain base, by url and version", c.plain, ExchangeIssuerMatchCanonical, c.key},
				{"the plain base, by url alone", c.plain, ExchangeIssuerMatchURL, DTRIssuerKey{URL: c.key.URL}},
			} {
				t.Run(fmt.Sprintf("%s/%s/%s", level, c.name, at.name), func(t *testing.T) {
					env, h, got := termExchange(t, level)
					if at.path == c.plain {
						recordTerm(t, env, c.key, "")
					}
					env.payerReturns(LegResult{Response: testResponse(c.answer)})
					body := c.body(c.canonical(at.named))
					rec := nqPost(h, at.path, body)
					if rec.Code != http.StatusOK {
						t.Fatalf("answer %d %s, want 200", rec.Code, rec.Body)
					}
					if !bytes.Equal(rec.Body.Bytes(), c.answer) {
						t.Fatalf("answer %q, want the payer's bytes %q", rec.Body, c.answer)
					}
					tx, sent := termSent(t, env)
					if tx != c.tx {
						t.Fatalf("sent on %q, want %q", tx, c.tx)
					}
					if !bytes.Equal(sent, body) {
						t.Fatalf("the payer received %q, want the client's bytes %q", sent, body)
					}
					if subj := env.substrate.authorizedSubjects; len(subj) != 1 || subj[0] != "" {
						t.Fatalf("authorized for %q, want no patient", subj)
					}
					x := got.only(t)
					if x.Exchange != c.call.leg || x.IssuerMatch != at.match {
						t.Fatalf("recorded kind %q match %q, want %q %q", x.Exchange, x.IssuerMatch, c.call.leg, at.match)
					}
				})
			}
		}
	}
}

// Routing by issuer knows only the issuers this gateway recorded: payer A's
// package carried the url, payer B issues the same url but its package never
// crossed this gateway, so a call naming the url alone goes to A, recorded as
// a url match. Two payers recorded for it name no one payer.
func TestDTRTerminology_RoutingByIssuerKnowsOnlyTheRecordedIssuers(t *testing.T) {
	for _, c := range termCases {
		t.Run(c.name, func(t *testing.T) {
			env, h, got := termExchange(t, EnforcementObserve)
			recordTerm(t, env, c.key, "")
			// Payer B is registered, and issues the url, unrecorded.
			b, _ := env.originator.cfg.Reg.Lookup(env.payerID)
			b.ID = "payer-b"
			env.originator.cfg.Reg.Set("payer-b", b)
			env.payerReturns(LegResult{Response: testResponse(c.answer)})
			if rec := nqPost(h, c.plain, c.body(c.key.URL)); rec.Code != http.StatusOK {
				t.Fatalf("answer %d %s, want 200", rec.Code, rec.Body)
			}
			if x := got.only(t); x.Recipient != env.payerID || x.IssuerMatch != ExchangeIssuerMatchURL {
				t.Fatalf("routed to %q (%q), want %q by url", x.Recipient, x.IssuerMatch, env.payerID)
			}
		})
	}
}

// What the provider's gateway refuses itself, at every level, before
// anything is sent: each recorded with the network primitive it is.
func TestDTRTerminology_RefusesBeforeAnythingIsSent(t *testing.T) {
	type row struct {
		path   func(termCase) string
		body   func(termCase) []byte
		setup  func(*testing.T, *inProcessExchange, termCase)
		status int
		msg    func(termCase) string
		rule   string
		reason func(termCase) refusalReason
	}
	plain := func(c termCase) string { return c.plain }
	named := func(c termCase) []byte { return c.body(c.canonical(c.key)) }
	rows := map[string]row{
		"a base naming no registered payer": {path: func(termCase) string { return "" }, body: named, status: http.StatusUnprocessableEntity,
			msg: func(termCase) string { return errDTRCallUnknownPayer }, rule: RefusalRouting, reason: func(termCase) refusalReason { return reasonDTRCallUnknownPayer }},
		"a plain call naming nothing recorded": {path: plain, body: named, status: http.StatusUnprocessableEntity,
			msg: func(c termCase) string { return c.call.noPayer }, rule: RefusalRouting, reason: func(c termCase) refusalReason { return c.call.noPayerReason }},
		"another version than the recorded one": {path: plain, body: func(c termCase) []byte { return c.body(c.key.URL + "|9") },
			setup: func(t *testing.T, env *inProcessExchange, c termCase) { recordTerm(t, env, c.key, "") }, status: http.StatusUnprocessableEntity,
			msg: func(c termCase) string { return c.call.noPayer }, rule: RefusalRouting, reason: func(c termCase) refusalReason { return c.call.noPayerReason }},
		"a body that is not a Parameters": {path: plain, body: func(termCase) []byte { return []byte(`{"resourceType":"Bundle"}`) },
			setup: func(t *testing.T, env *inProcessExchange, c termCase) { recordTerm(t, env, c.key, "") }, status: http.StatusUnprocessableEntity,
			msg: func(c termCase) string { return c.call.noPayer }, rule: RefusalRouting, reason: func(c termCase) refusalReason { return c.call.noPayerReason }},
		"two payers issued it": {path: plain, body: func(c termCase) []byte { return c.body(c.key.URL) },
			setup: func(t *testing.T, env *inProcessExchange, c termCase) {
				recordTerm(t, env, c.key, "")
				recordTerm(t, env, DTRIssuerKey{URL: c.key.URL, Version: "other"}, "payer-other")
			}, status: http.StatusUnprocessableEntity,
			msg: func(c termCase) string { return c.call.conflicted }, rule: RefusalRouting, reason: func(c termCase) refusalReason { return c.call.conflictedReason }},
		// Two payers' packages carried the same canonical: the record is
		// conflicted, whether the call names it with its version or by its
		// url alone.
		"a conflicted canonical, named with its version": {path: plain, body: named,
			setup: func(t *testing.T, env *inProcessExchange, c termCase) {
				recordTerm(t, env, c.key, "")
				recordTerm(t, env, c.key, "payer-other")
			}, status: http.StatusUnprocessableEntity,
			msg: func(c termCase) string { return c.call.conflicted }, rule: RefusalRouting, reason: func(c termCase) refusalReason { return c.call.conflictedReason }},
		"a conflicted canonical, named by its url alone": {path: plain, body: func(c termCase) []byte { return c.body(c.key.URL) },
			setup: func(t *testing.T, env *inProcessExchange, c termCase) {
				recordTerm(t, env, c.key, "")
				recordTerm(t, env, c.key, "payer-other")
			}, status: http.StatusUnprocessableEntity,
			msg: func(c termCase) string { return c.call.conflicted }, rule: RefusalRouting, reason: func(c termCase) refusalReason { return c.call.conflictedReason }},
		"its issuer is not a registered payer": {path: plain, body: named,
			setup: func(t *testing.T, env *inProcessExchange, c termCase) {
				recordTerm(t, env, c.key, "payer-unregistered")
			},
			status: http.StatusUnprocessableEntity,
			msg:    func(c termCase) string { return c.call.notAPayer }, rule: RefusalRouting, reason: func(c termCase) refusalReason { return c.call.notAPayerReason }},
		"it names more canonicals than a package records": {path: plain, body: func(c termCase) []byte { return termOverCap(c) },
			setup: func(t *testing.T, env *inProcessExchange, c termCase) { recordTerm(t, env, c.key, "") }, status: http.StatusUnprocessableEntity,
			msg: func(c termCase) string { return c.call.tooMany }, rule: RefusalRouting, reason: func(c termCase) refusalReason { return c.call.tooManyReason }},
		"a body over the network's request limit": {path: func(c termCase) string { return c.payer }, body: func(c termCase) []byte {
			return append(named(c), bytes.Repeat([]byte(" "), shnsdk.MaxRequestBytes)...)
			// Recorded as routing, as every ingress's body over the limit is
			// until the network's limits are recorded as limit.
		}, status: http.StatusRequestEntityTooLarge, rule: RefusalRouting},
	}
	for _, level := range allLevels {
		for _, c := range termCases {
			for name, row := range rows {
				t.Run(fmt.Sprintf("%s/%s/%s", level, c.name, name), func(t *testing.T) {
					env, h, got := termExchange(t, level)
					if row.setup != nil {
						row.setup(t, env, c)
					}
					path := row.path(c)
					if path == "" {
						path = strings.Replace(c.payer, "/payer/payer/", "/payer/nobody/", 1)
					}
					rec := nqPost(h, path, row.body(c))
					if rec.Code != row.status {
						t.Fatalf("answer %d %s, want %d", rec.Code, rec.Body, row.status)
					}
					if row.msg != nil && !strings.Contains(rec.Body.String(), row.msg(c)) {
						t.Fatalf("answer %s, want %q", rec.Body, row.msg(c))
					}
					nothingSent(t, env)
					x := got.only(t)
					if x.Outcome != ExchangeRefused || x.Rule != row.rule {
						t.Fatalf("recorded %q %q, want refused on %q", x.Outcome, x.Rule, row.rule)
					}
					if row.reason != nil && x.RefusalReason != string(row.reason(c)) {
						t.Fatalf("reason %q, want %q", x.RefusalReason, row.reason(c))
					}
				})
			}
		}
	}
}

// termOverCap names MaxDTRIssuersPerAnswer+1 distinct canonicals.
func termOverCap(c termCase) []byte {
	var params []string
	for i := 0; i <= MaxDTRIssuersPerAnswer; i++ {
		u := fmt.Sprintf("%s-%d", c.key.URL, i)
		if c.call.leg == legDTRValueSetExpand {
			params = append(params, `{"name":"url","valueUri":"`+u+`"}`)
		} else {
			params = append(params, `{"name":"questionnaire","valueCanonical":"`+u+`"}`)
		}
	}
	return ehrParams(params...)
}

// An issuer record that cannot be read is the gateway's own failure, 503,
// never read as no payer and never a refusal of the call.
func TestDTRTerminology_AnUnreadableRecordIsTheGatewaysOwnFailure(t *testing.T) {
	for _, c := range termCases {
		t.Run(c.name, func(t *testing.T) {
			// Named with its version (read by url and version) and by its url
			// alone (read across every version recorded).
			for name, named := range map[string]string{"with its version": c.canonical(c.key), "by its url alone": c.key.URL} {
				t.Run(name, func(t *testing.T) {
					env, h, got := termExchange(t, EnforcementObserve, func(cfg *Config) { cfg.Store = failingIssuers{NewMemStore()} })
					rec := nqPost(h, c.plain, c.body(named))
					if rec.Code != http.StatusServiceUnavailable {
						t.Fatalf("answer %d %s, want 503", rec.Code, rec.Body)
					}
					nothingSent(t, env)
					if x := got.only(t); x.Outcome != ExchangeOther || x.Rule != "" {
						t.Fatalf("recorded %q %q, want the gateway's own failure", x.Outcome, x.Rule)
					}
				})
			}
		})
	}
}

// Neither call is judged for its conformance at any level: at strict, a body
// no profile would admit (a Parameters with a member FHIR does not define,
// and a parameter with no value) is carried byte for byte at the payer's base
// and at the plain base, and the payer's answer, itself no valid resource,
// reaches the client as written.
func TestDTRTerminology_NotJudgedEvenAtStrict(t *testing.T) {
	answer := []byte(`{"resourceType":"ValueSet","notAMember":true}`)
	for _, c := range termCases {
		for _, base := range []string{"payer", "plain"} {
			t.Run(c.name+"/"+base, func(t *testing.T) {
				env, h, got := termExchange(t, EnforcementStrict)
				recordTerm(t, env, c.key, "")
				env.payerReturns(LegResult{Response: testResponse(answer)})
				body := bytes.Replace(c.body(c.canonical(c.key)), []byte(`{`),
					[]byte(`{"notAMember":1,"parameter2":[{"name":"x"}],`), 1)
				if bytes.Equal(body, c.body(c.canonical(c.key))) {
					t.Fatal("the body was not made nonconformant")
				}
				path := c.payer
				if base == "plain" {
					path = c.plain
				}
				rec := nqPost(h, path, body)
				if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), answer) {
					t.Fatalf("answer %d %s, want the payer's bytes", rec.Code, rec.Body)
				}
				if _, sent := termSent(t, env); !bytes.Equal(sent, body) {
					t.Fatalf("the payer received %q, want the client's bytes", sent)
				}
				if x := got.only(t); x.Outcome == ExchangeRefused {
					t.Fatalf("recorded refused on %q", x.Rule)
				}
			})
		}
	}
}

// The payer's answer, whatever its status, reaches the client as its system
// wrote it: a 404 from a system that serves no $expand is carried, never
// turned into the gateway's own.
func TestDTRTerminology_ThePayersRefusalIsCarried(t *testing.T) {
	outcome := []byte(`{"resourceType":"OperationOutcome","issue":[{"severity":"error","code":"not-supported"}]}`)
	for _, c := range termCases {
		t.Run(c.name, func(t *testing.T) {
			env, h, _ := termExchange(t, EnforcementStrict)
			env.payerReturns(LegResult{Response: testResponse(outcome), AnswerStatus: http.StatusNotFound})
			rec := nqPost(h, c.payer, c.body(c.canonical(c.key)))
			if rec.Code != http.StatusNotFound || !bytes.Equal(rec.Body.Bytes(), outcome) {
				t.Fatalf("answer %d %q, want the payer's 404 as written", rec.Code, rec.Body)
			}
		})
	}
}

// The canonicals each call is routed by, read by structure at each line's
// shape; nothing else is read, the OperationOutcome never.
func TestDTRTerminology_TheCanonicalsEachCallNames(t *testing.T) {
	k := func(u, v string) DTRIssuerKey { return DTRIssuerKey{URL: u, Version: v} }
	for name, row := range map[string]struct {
		read func([]byte) ([]DTRIssuerKey, bool)
		body string
		want []DTRIssuerKey
	}{
		"$expand url":                            {expandRead, `{"resourceType":"Parameters","parameter":[{"name":"url","valueUri":"http://v|2"}]}`, []DTRIssuerKey{k("http://v", "2")}},
		"$expand url and valueSetVersion":        {expandRead, `{"resourceType":"Parameters","parameter":[{"name":"url","valueUri":"http://v"},{"name":"valueSetVersion","valueString":"4"}]}`, []DTRIssuerKey{k("http://v", "4")}},
		"$expand url's own version wins":         {expandRead, `{"resourceType":"Parameters","parameter":[{"name":"url","valueUri":"http://v|2"},{"name":"valueSetVersion","valueString":"4"}]}`, []DTRIssuerKey{k("http://v", "2")}},
		"$expand two valueSetVersions read none": {expandRead, `{"resourceType":"Parameters","parameter":[{"name":"url","valueUri":"http://v"},{"name":"valueSetVersion","valueString":"4"},{"name":"valueSetVersion","valueString":"5"}]}`, []DTRIssuerKey{k("http://v", "")}},
		"$expand a valueSet resource":            {expandRead, `{"resourceType":"Parameters","parameter":[{"name":"valueSet","resource":{"resourceType":"ValueSet","url":"http://v","version":"7"}}]}`, []DTRIssuerKey{k("http://v", "7")}},
		"$expand a filter names nothing":         {expandRead, `{"resourceType":"Parameters","parameter":[{"name":"filter","valueString":"http://v"}]}`, nil},
		"$expand not a Parameters":               {expandRead, `{"resourceType":"ValueSet","url":"http://v"}`, nil},
		"2.0.1 Questionnaire":                    {errorLogRead, `{"resourceType":"Parameters","parameter":[{"name":"Questionnaire","valueCanonical":"http://q|1"},{"name":"OperationOutcome","resource":{"resourceType":"OperationOutcome","issue":[{"diagnostics":"http://not-read"}]}}]}`, []DTRIssuerKey{k("http://q", "1")}},
		"2.1.0 questionnaire":                    {errorLogRead, `{"resourceType":"Parameters","parameter":[{"name":"questionnaire","valueCanonical":"http://q"}]}`, []DTRIssuerKey{k("http://q", "")}},
		"2.2.0 resource Parameters":              {errorLogRead, `{"resourceType":"Parameters","parameter":[{"name":"resource","resource":{"resourceType":"Parameters","parameter":[{"name":"questionnaire","valueCanonical":"http://q|3"}]}}]}`, []DTRIssuerKey{k("http://q", "3")}},
		"a Questionnaire resource":               {errorLogRead, `{"resourceType":"Parameters","parameter":[{"name":"questionnaire","resource":{"resourceType":"Questionnaire","url":"http://q","version":"5"}}]}`, []DTRIssuerKey{k("http://q", "5")}},
		"an OperationOutcome alone names none":   {errorLogRead, `{"resourceType":"OperationOutcome","issue":[{"severity":"error"}]}`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got, over := row.read([]byte(row.body))
			if over || !slices.Equal(got, row.want) {
				t.Fatalf("read %v (over %v), want %v", got, over, row.want)
			}
		})
	}
}

// readCanonicals reads b's canonicals with read.
func readCanonicals(b []byte, read func(*relay.Document) ([]DTRIssuerKey, bool)) ([]DTRIssuerKey, bool) {
	d, err := relay.Doc(relay.NewBody(b, relay.OriginIngressRequest))
	if err != nil {
		return nil, false
	}
	return read(d)
}

func expandRead(b []byte) ([]DTRIssuerKey, bool)   { return readCanonicals(b, expandCanonicals) }
func errorLogRead(b []byte) ([]DTRIssuerKey, bool) { return readCanonicals(b, errorLogCanonicals) }

// A report naming nothing the record holds, the OperationOutcome alone, is
// sent to the payer's own DTR base, which takes it as it is.
func TestDTRTerminology_AnOutcomeOnlyReportGoesToThePayersBase(t *testing.T) {
	report := []byte(`{"resourceType":"Parameters","parameter":[{"name":"outcome","resource":{"resourceType":"OperationOutcome","issue":[{"severity":"error","code":"processing"}]}}]}`)
	env, h, _ := termExchange(t, EnforcementObserve)
	env.payerReturns(LegResult{Response: testResponse(termCases[1].answer)})
	if rec := nqPost(h, termCases[1].payer, report); rec.Code != http.StatusOK {
		t.Fatalf("answer %d %s, want 200", rec.Code, rec.Body)
	}
	if _, sent := termSent(t, env); !bytes.Equal(sent, report) {
		t.Fatalf("the payer received %q", sent)
	}
	env2, h2, _ := termExchange(t, EnforcementObserve)
	if rec := nqPost(h2, termCases[1].plain, report); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("at the plain base: %d %s, want 422 naming the payer's base", rec.Code, rec.Body)
	}
	nothingSent(t, env2)
}

// A bearer whose scopes permit only a misspelled ValueSet scope, one the
// gateway starts with (ProviderBootWarnedScopeResources), is refused $expand
// 403 on authority at every level, and nothing is sent.
func TestDTRTerminology_AMisspelledValueSetScopePermitsNothing(t *testing.T) {
	priv, pub := newTestClientKey(t)
	for _, level := range allLevels {
		for _, path := range []string{"/ValueSet/$expand", "/dtr/payer/payer/ValueSet/$expand"} {
			t.Run(fmt.Sprintf("%s%s", level, path), func(t *testing.T) {
				var got exchangeRecords
				g := providerScopeGateway(t, pub, []string{"system/valueset.read"}, func(c *Config) {
					c.ConformanceEnforcement = level
					c.ExchangeObserved = got.observe
				})
				route := paRouteRequest{name: path, method: http.MethodPost, path: path, scope: scopeDTRExpand}
				wantScopeRefused(t, providerCall(g, http.MethodPost, path, providerDirectBearer(t, priv, "", path)), &got, route)
			})
		}
	}
}

// The payer's gateway, at every level, delivers each leg as the provider's
// client sent it, at the operation's path under its own system's DTR base,
// naming the provider in X-SHN-Requester and authorized for no patient; the
// system's answer, a 2xx or not, reaches the requester as it wrote it.
func TestDTRTerminology_ThePayersGatewayDeliversAtItsDTRBase(t *testing.T) {
	for _, level := range allLevels {
		for _, c := range termCases {
			path := pathDTRExpand
			if c.call.leg == legDTRQuestionnaireErrorLog {
				path = pathDTRErrorLog
			}
			for _, status := range []int{http.StatusOK, http.StatusNotFound} {
				t.Run(fmt.Sprintf("%s/%s/%d", level, c.name, status), func(t *testing.T) {
					p := newLevelPayer(t, level)
					WithDTRBaseURL(p.partner.srv.URL + "/dtr")(p.g.cfg.Responder.(*nativeResponder))
					p.partner.respByPath["/dtr"+path] = c.answer
					if status != http.StatusOK {
						p.partner.status, p.partner.errBody = status, []byte(`{"resourceType":"OperationOutcome","issue":[{"severity":"error","code":"not-supported"}]}`)
					}
					body := c.body(c.canonical(c.key))
					got := p.send(t, c.call.leg, "", body)
					if p.partner.lastPath != "/dtr"+path {
						t.Fatalf("delivered at %q, want %q under the DTR base", p.partner.lastPath, "/dtr"+path)
					}
					if !bytes.Equal(p.partner.lastBody, body) {
						t.Fatalf("the system received %q, want the client's bytes %q", p.partner.lastBody, body)
					}
					if v := p.partner.lastHeader.Get(RequesterHeader); !strings.HasPrefix(v, p.requester.ID) {
						t.Fatalf("%s = %q, want the provider named", RequesterHeader, v)
					}
					want := c.answer
					if status != http.StatusOK {
						want = p.partner.errBody
					}
					if got.status != status || !bytes.Equal(got.body, want) {
						t.Fatalf("answer %d %q, want %d %q as the system wrote it", got.status, got.body, status, want)
					}
				})
			}
		}
	}
}

// At each DTR line the pair shares, each call is carried at that line, as the
// client sent it, and answered as the payer's system wrote it.
func TestDTRTerminology_CarriedAtEachLine(t *testing.T) {
	for _, line := range []string{"2.0", "2.1", "2.2"} {
		for _, c := range termCases {
			t.Run(line+"/"+c.name, func(t *testing.T) {
				env, h, got := termExchange(t, EnforcementNone)
				env.originator.cfg.DeclaredContractVersions = []string{"pa.crd@" + line, "pa.dtr@" + line, "pa.pas@" + line}
				declareRecipientVersions(t, env, []string{"pa.dtr@" + line})
				declareRecipientRequestFrames(t, env)
				env.payerReturns(LegResult{Response: testResponse(c.answer)})
				body := c.body(c.canonical(c.key))
				rec := nqPost(h, c.payer, body)
				if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), c.answer) {
					t.Fatalf("answer %d %q, want the payer's bytes", rec.Code, rec.Body)
				}
				if claim := frameClaim(t, env.lastRequestPayload()); claim != "pa.dtr@"+line {
					t.Fatalf("carried at %q, want pa.dtr@%s", claim, line)
				}
				if _, sent := termSent(t, env); !bytes.Equal(sent, body) {
					t.Fatalf("the payer received %q, want the client's bytes", sent)
				}
				if x := got.only(t); x.ContractLine != "pa.dtr@"+line && x.ContractLine != line {
					t.Fatalf("recorded line %q, want %s", x.ContractLine, line)
				}
			})
		}
	}
}

// The served ingress CapabilityStatement at GET /metadata declares both
// operations: $expand on ValueSet and $log-questionnaire-errors on
// Questionnaire.
func TestDTRTerminology_TheServedStatementDeclaresBoth(t *testing.T) {
	_, pub := newTestClientKey(t)
	g := gatewayWithAuth(t, "br-provider", pub)
	rr := httptest.NewRecorder()
	g.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/metadata", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /metadata: %d %s", rr.Code, rr.Body)
	}
	var cs struct {
		Rest []struct {
			Resource []struct {
				Type      string `json:"type"`
				Operation []struct {
					Name       string `json:"name"`
					Definition string `json:"definition"`
				} `json:"operation"`
			} `json:"resource"`
		} `json:"rest"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &cs); err != nil {
		t.Fatal(err)
	}
	stated := map[string]string{}
	for _, rest := range cs.Rest {
		for _, res := range rest.Resource {
			for _, op := range res.Operation {
				stated[res.Type+"/"+op.Name] = op.Definition
			}
		}
	}
	for _, want := range []string{"ValueSet/expand", "Questionnaire/log-questionnaire-errors"} {
		if _, ok := stated[want]; !ok {
			t.Errorf("the statement does not declare %s; it states %v", want, stated)
		}
	}
}

// At the plain base, a report in each DTR line's own shape is routed by the
// Questionnaire it names, and a $expand by each way it can name its value set,
// at every level: carried as sent to the payer that issued it.
func TestDTRTerminology_ThePlainBaseRoutesEachShape(t *testing.T) {
	q := termCases[1].key
	vs := termCases[0].key
	outcome := `{"name":"outcome","resource":{"resourceType":"OperationOutcome","issue":[{"severity":"error","code":"processing"}]}}`
	for name, row := range map[string]struct {
		c    termCase
		body []byte
	}{
		"report at 2.0.1 (Questionnaire)":        {termCases[1], ehrParams(`{"name":"Questionnaire","valueCanonical":"`+q.URL+`|`+q.Version+`"}`, `{"name":"OperationOutcome","resource":{"resourceType":"OperationOutcome","issue":[{"severity":"error","code":"processing"}]}}`)},
		"report at 2.1.0 (questionnaire)":        {termCases[1], ehrParams(`{"name":"questionnaire","valueCanonical":"`+q.URL+`|`+q.Version+`"}`, outcome)},
		"report at 2.2.0 (resource Parameters)":  {termCases[1], ehrParams(`{"name":"resource","resource":{"resourceType":"Parameters","parameter":[{"name":"questionnaire","valueCanonical":"` + q.URL + `|` + q.Version + `"},` + outcome + `]}}`)},
		"report naming a Questionnaire resource": {termCases[1], ehrParams(`{"name":"questionnaire","resource":{"resourceType":"Questionnaire","url":"`+q.URL+`","version":"`+q.Version+`"}}`, outcome)},
		"$expand url and valueSetVersion":        {termCases[0], ehrParams(`{"name":"url","valueUri":"`+vs.URL+`"}`, `{"name":"valueSetVersion","valueString":"`+vs.Version+`"}`)},
		"$expand a valueSet resource":            {termCases[0], ehrParams(`{"name":"valueSet","resource":{"resourceType":"ValueSet","url":"` + vs.URL + `","version":"` + vs.Version + `"}}`)},
	} {
		for _, level := range allLevels {
			t.Run(fmt.Sprintf("%s/%s", level, name), func(t *testing.T) {
				env, h, got := termExchange(t, level)
				recordTerm(t, env, row.c.key, "")
				env.payerReturns(LegResult{Response: testResponse(row.c.answer)})
				rec := nqPost(h, row.c.plain, row.body)
				if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), row.c.answer) {
					t.Fatalf("answer %d %s, want the payer's answer", rec.Code, rec.Body)
				}
				if _, sent := termSent(t, env); !bytes.Equal(sent, row.body) {
					t.Fatalf("the payer received %q, want the client's bytes", sent)
				}
				if x := got.only(t); x.IssuerMatch != ExchangeIssuerMatchCanonical {
					t.Fatalf("matched %q, want canonical", x.IssuerMatch)
				}
			})
		}
	}
}

// issuersWithoutURL is a record that implements DTRIssuerStore alone, as one
// written before shn-gateway v1.19.0 does: it resolves no url alone.
type issuersWithoutURL struct {
	*MemStore
	rec *MemDTRIssuers
}

func (s issuersWithoutURL) RecordDTRIssuers(keys []DTRIssuerKey, rec DTRIssuerRecord) error {
	return s.rec.RecordDTRIssuers(keys, rec)
}
func (s issuersWithoutURL) LookupDTRIssuer(k DTRIssuerKey) (DTRIssuerRecord, DTRIssuerLookup, error) {
	return s.rec.LookupDTRIssuer(k)
}

// A record that is no DTRIssuerURLStore resolves no url alone: a call at the
// plain base naming only a url with no version reads it as unknown, never a
// guess, and is refused 422 on routing naming the payer's own DTR base, with
// nothing sent. The control: the same call naming the url and its version
// routes to the payer that issued it.
func TestDTRTerminology_ARecordWithoutTheURLLookupKnowsNoURLAlone(t *testing.T) {
	if _, ok := any(issuersWithoutURL{}).(DTRIssuerURLStore); ok {
		t.Fatal("the stand-in record resolves a url alone; it must implement DTRIssuerStore only")
	}
	for _, level := range allLevels {
		for _, c := range termCases {
			t.Run(fmt.Sprintf("%s/%s", level, c.name), func(t *testing.T) {
				env, h, got := termExchange(t, level, func(cfg *Config) {
					cfg.Store = issuersWithoutURL{MemStore: NewMemStore(), rec: NewMemDTRIssuers()}
				})
				recordTerm(t, env, c.key, "")

				rec := nqPost(h, c.plain, c.body(c.key.URL))
				if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), c.call.noPayer) {
					t.Fatalf("url alone: answer %d %s, want 422 %q", rec.Code, rec.Body, c.call.noPayer)
				}
				if !strings.Contains(c.call.noPayer, "/dtr/payer/{payer}/") {
					t.Fatalf("the refusal %q names no payer's DTR base", c.call.noPayer)
				}
				nothingSent(t, env)
				if x := got.only(t); x.Outcome != ExchangeRefused || x.Rule != RefusalRouting || x.IssuerMatch != "" {
					t.Fatalf("recorded %q %q match %q, want refused on routing with no match", x.Outcome, x.Rule, x.IssuerMatch)
				}

				env.payerReturns(LegResult{Response: testResponse(c.answer)})
				if rec := nqPost(h, c.plain, c.body(c.canonical(c.key))); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), c.answer) {
					t.Fatalf("url and version: answer %d %s, want the payer's answer", rec.Code, rec.Body)
				}
			})
		}
	}
}

// On a record that is no DTRIssuerURLStore, a call naming a canonical with
// its version and another url with none routes by the versioned one alone:
// the url is unknown, never matched, even though another payer's package
// carried it, so the call reaches the versioned canonical's payer, matched
// as canonical. (On a DTRIssuerURLStore the url would name the other payer,
// and the call is refused as naming no one payer: the control.)
func TestDTRTerminology_ARecordWithoutTheURLLookupRoutesByTheVersionedCanonical(t *testing.T) {
	for _, level := range allLevels {
		for _, c := range termCases {
			t.Run(fmt.Sprintf("%s/%s", level, c.name), func(t *testing.T) {
				env, h, got := termExchange(t, level, func(cfg *Config) {
					cfg.Store = issuersWithoutURL{MemStore: NewMemStore(), rec: NewMemDTRIssuers()}
				})
				recordTerm(t, env, c.key, "")
				other := DTRIssuerKey{URL: c.key.URL + "-other", Version: "1"}
				recordTerm(t, env, other, "payer-other")

				name := "questionnaire"
				if c.call.leg == legDTRValueSetExpand {
					name = "url"
				}
				valueKind := "valueCanonical"
				if name == "url" {
					valueKind = "valueUri"
				}
				body := ehrParams(
					`{"name":"`+name+`","`+valueKind+`":"`+c.canonical(c.key)+`"}`,
					`{"name":"`+name+`","`+valueKind+`":"`+other.URL+`"}`)
				env.payerReturns(LegResult{Response: testResponse(c.answer)})
				rec := nqPost(h, c.plain, body)
				if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), c.answer) {
					t.Fatalf("answer %d %s, want the versioned canonical's payer's answer", rec.Code, rec.Body)
				}
				if _, sent := termSent(t, env); !bytes.Equal(sent, body) {
					t.Fatalf("the payer received %s, want the client's bytes", sent)
				}
				if x := got.only(t); x.Outcome != ExchangeAnswered || x.Recipient != env.payerID || x.IssuerMatch != ExchangeIssuerMatchCanonical {
					t.Fatalf("recorded %q to %q match %q, want answered by %q, matched as canonical", x.Outcome, x.Recipient, x.IssuerMatch, env.payerID)
				}

				// The control: on a record that resolves a url alone, the
				// same call names two payers, and is refused before
				// anything is sent.
				env2, h2, _ := termExchange(t, level)
				recordTerm(t, env2, c.key, "")
				recordTerm(t, env2, other, "payer-other")
				if rec := nqPost(h2, c.plain, body); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), c.call.conflicted) {
					t.Fatalf("control: answer %d %s, want 422 %q", rec.Code, rec.Body, c.call.conflicted)
				}
				nothingSent(t, env2)
			})
		}
	}
}
