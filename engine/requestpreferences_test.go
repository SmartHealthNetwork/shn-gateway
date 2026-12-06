package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
)

// A framed format is one raw query value, as a system's query states it:
// anything that would name another parameter, end the query, or is not a
// well-formed percent-encoding is not one.
func TestIsRawQueryValue(t *testing.T) {
	t.Parallel()
	for v, want := range map[string]bool{
		"json": true, "application/fhir+json": true, "application%2Ffhir%2Bjson": true, "xml;q=0.9": true, "a=b": true,
		"": false, "json&_count=1": false, "json#x": false, "%zz": false, "%2": false, "a b": false, "é": false,
	} {
		if got := isRawQueryValue(v); got != want {
			t.Errorf("isRawQueryValue(%q) = %v, want %v", v, got, want)
		}
	}
}

// An answer this gateway built in place of the participant's carries none of
// the edits the answering side's gateway made on the one it does not relay.
func TestStatedAnswerEditsAreNotDisclosedOnABuiltAnswer(t *testing.T) {
	t.Parallel()
	h := http.Header{}
	built, err := relay.Authored(relay.BuilderGatewayRefusal, []byte(`{}`), "application/json")
	if err != nil {
		t.Fatal(err)
	}
	setStatedEditsHeader(h, []string{"E-zz"}, built)
	if got := h.Values(EditedHeader); got != nil {
		t.Fatalf("a built answer disclosed %q", got)
	}
	setStatedEditsHeader(h, []string{"E-zz"}, relayedResponse([]byte(`{}`)))
	if got := h.Values(EditedHeader); !slices.Equal(got, []string{"E-zz"}) {
		t.Fatalf("a relayed answer disclosed %q", got)
	}
}

// A Prefer the leg sets on the forward (a subscriber's sealed channel
// headers) wins over a framed one, which is recorded
// (RequestHeaderRecipientConfigured): never doubled, never silently replaced.
// A forward's Accept leaves the framed Prefer to be sent.
func TestApplyRequestPreferences_AForwardsPreferWins(t *testing.T) {
	t.Parallel()
	prefs := requestPreferences{prefer: "handling=lenient", hasPrefer: true}
	for name, c := range map[string]struct {
		forward  http.Header
		prefer   string
		recorded []string
	}{
		"none":                         {nil, "handling=lenient", nil},
		"a forward's Accept":           {http.Header{"accept": {"application/json"}}, "handling=lenient", nil},
		"a forward's Prefer":           {http.Header{"Prefer": {"return=minimal"}}, "", []string{"Prefer:" + RequestHeaderRecipientConfigured}},
		"a forward's prefer, any case": {http.Header{"prefer": {"x"}}, "", []string{"Prefer:" + RequestHeaderRecipientConfigured}},
	} {
		t.Run(name, func(t *testing.T) {
			x := &exchangeRecorder{}
			ctx := withRequestPreferences(context.WithValue(context.Background(), exchangeRecorderKey{}, x), prefs)
			req := httptest.NewRequest(http.MethodPost, "http://payer.invalid/fhir/x", nil)
			applyRequestPreferences(ctx, req, c.forward)
			if req.Header.Get("Prefer") != c.prefer || req.Header.Get("Accept") != "" || req.URL.RawQuery != "" {
				t.Fatalf("set Prefer %q Accept %q query %q, want Prefer %q alone", req.Header.Get("Prefer"), req.Header.Get("Accept"), req.URL.RawQuery, c.prefer)
			}
			if !slices.Equal(x.rec.RequestHeadersNotCarried, c.recorded) {
				t.Fatalf("recorded %v, want %v", x.rec.RequestHeadersNotCarried, c.recorded)
			}
			if x.unforwardedPreferences != nil {
				t.Fatalf("left %v unforwarded", x.unforwardedPreferences)
			}
		})
	}
}

// The respond-async preference is read by RFC 7240's structure: a token
// before its value or parameters, in a comma-separated list, commas inside
// quoted strings not separating, compared case-insensitively; a parameter
// named respond-async counts too, as some recipient parsers read one.
func TestPreferStatesRespondAsync(t *testing.T) {
	t.Parallel()
	for v, want := range map[string]bool{
		"respond-async":                   true,
		"Respond-Async":                   true,
		"handling=lenient, respond-async": true,
		" respond-async ; x=1":            true,
		`a="x, respond-async", wait=10`:   false,
		`a="x\", respond-async", b`:       false,
		`a=x"y, respond-async`:            true,
		`a = "x, y", respond-async`:       true,
		"respond-asynchronously":          false,
		"return=representation":           false,
		"x=respond-async":                 false,
		"foo; respond-async":              true,
		"foo;respond-async=1":             true,
		`foo; a="x; respond-async"`:       false,
		"foo; respond-asynchronously":     false,
		`a="x, respond-async`:             true,
		`a="x" ,b="y, respond-async`:      true,
		"":                                false,
	} {
		if got := preferStatesRespondAsync(v); got != want {
			t.Errorf("preferStatesRespondAsync(%q) = %v, want %v", v, got, want)
		}
	}
}

// The return preference is read as respond-async is: as a preference or as a
// parameter of another, never inside a quoted string or a value.
func TestPreferStatesReturn(t *testing.T) {
	t.Parallel()
	for v, want := range map[string]bool{
		"return=minimal": true,
		"handling=lenient, RETURN=representation": true,
		"handling=lenient; return=minimal":        true,
		"handling=lenient;return":                 true,
		`handling=lenient; a="b; return=minimal"`: false,
		"x=return":                  false,
		`a="x; return=minimal`:      true,
		`a="x; b\"; return=minimal`: true,
		"returned=1":                false,
		"handling=lenient":          false,
	} {
		if got := preferStates(v, "return"); got != want {
			t.Errorf("preferStates(%q, return) = %v, want %v", v, got, want)
		}
	}
}

// The closed list holds exactly the values a gateway can record: Accept and
// format are framed on no leg, so they are never recorded as unread by the
// recipient, as over the frame's limit, or as configured or answered from
// records at a recipient that never sends them; only Prefer is.
func TestRequestHeaderNotCarriedValues_Closed(t *testing.T) {
	t.Parallel()
	want := []string{
		"Prefer:value-not-carriable", "Accept:value-not-carriable", "format:value-not-carriable",
		"Prefer:recipient-does-not-read", "Prefer:over-frame-limit",
		"Prefer:recipient-configured", "Prefer:recipient-answered-from-records",
		"format:given-more-than-once",
		"Prefer:answer-form-not-carried", "Accept:answer-form-not-carried", "format:answer-form-not-carried",
		"Prefer:answer-not-carried-async",
	}
	if !slices.Equal(RequestHeaderNotCarriedValues, want) {
		t.Fatalf("closed list %v, want %v", RequestHeaderNotCarriedValues, want)
	}
}
