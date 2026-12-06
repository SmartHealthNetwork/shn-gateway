package engine

import (
	"context"
	"net/http"
	"strings"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// A request's preferences are what a participant's system states about the
// answer it wants, beside its message: its Prefer and Accept fields and its
// query's _format parameter. A requester's gateway frames the Prefer as its
// system sent it (shnsdk.FrameHeaderPrefer), only to a recipient whose
// registry entry declares shnsdk.RequestFrameV1Hdr, and the recipient's
// gateway sends it to its own system on the leg's forward, as a direct call
// would carry it. Accept and _format, and a Prefer stating return or
// respond-async, are carried on no leg (leaveOutAnswerForm,
// leaveOutAsyncPrefer); the recipient's gateway reads FrameHeaderAccept and
// FrameHeaderFormat only to refuse a nonconforming frame and record them. To
// a recipient that does not declare the token, none is framed: each one the
// system sent is recorded as not carried, and the request goes through
// without it.

// Why a request's preference was not carried: nothing else leaves one out. A
// value is never judged as a preference or a media type.
const (
	// RequestHeaderRecipientDoesNotRead is a preference the recipient's
	// gateway does not read: its registry entry declares no
	// shnsdk.RequestFrameV1Hdr, or the request reached it without a frame.
	RequestHeaderRecipientDoesNotRead = "recipient-does-not-read"
	// RequestHeaderValueNotCarriable is a value a frame cannot carry exactly:
	// not an HTTP field value, or not UTF-8 (shnsdk.FrameCarriesHeaderValue).
	RequestHeaderValueNotCarriable = "value-not-carriable"
	// RequestHeaderGivenMoreThanOnce is a _format parameter the query states
	// more than once: the system stated no one value to carry.
	RequestHeaderGivenMoreThanOnce = "given-more-than-once"
	// RequestHeaderOverFrameLimit is a preference the request frame's header
	// segment has no room for.
	RequestHeaderOverFrameLimit = "over-frame-limit"
	// RequestHeaderAnswerFormNotCarried is an Accept, a _format, or a Prefer
	// stating the return preference: each asks the recipient's system for
	// another form of the answer, and none is carried on any leg
	// (leaveOutAnswerForm). Gateway code reads the answer as JSON on every
	// leg but the PAS notification's content leg and a DTR client's ValueSet
	// $expand and error report: a network rule's check, a
	// registered edit, a record it keeps, or a conformance check. The
	// recipient's gateway asks its system for the answer the leg's readers
	// read, so a requester's preference never makes a reader refuse an
	// answer, or leaves an edit unmade, that it reads today. Recorded by the
	// requester's gateway, which does not frame it, and by a recipient's
	// gateway that a frame carries it to anyway.
	RequestHeaderAnswerFormNotCarried = "answer-form-not-carried"
	// RequestHeaderRecipientConfigured is a Prefer a subscriber states for
	// the recipient's system on the forward itself: one its channel names on
	// a notification the recipient delivers. The subscriber's own wins, and
	// the recipient's gateway records the framed value as not carried. The
	// backend headers never state one (BackendRequestHeaders names Prefer).
	RequestHeaderRecipientConfigured = "recipient-configured"
	// RequestHeaderAsyncAnswer is a Prefer that states the respond-async
	// preference (RFC 7240 §4.1), as a preference or a parameter of one
	// (preferStates): an
	// asynchronous answer names its status resource in Content-Location,
	// which the network does not carry, so the recipient's system is asked
	// for the synchronous answer it gave before. The whole field is left out:
	// a field is carried whole or not at all. Recorded by the requester's
	// gateway, which does not frame it, and by a recipient's gateway that a
	// frame carries it to anyway.
	RequestHeaderAsyncAnswer = "answer-not-carried-async"
	// RequestHeaderRecipientAnsweredFromRecords is a preference framed to a
	// recipient's gateway that answered the leg without forwarding its
	// request to its system (from its participant's own records, or an
	// answer it built): no request was sent for the preference to ride on.
	// Recorded by the recipient's gateway.
	RequestHeaderRecipientAnsweredFromRecords = "recipient-answered-from-records"
)

// requestPreferenceNames are the frame headers a request's preferences ride
// in, in the order they are recorded.
var requestPreferenceNames = []string{shnsdk.FrameHeaderPrefer, shnsdk.FrameHeaderAccept, shnsdk.FrameHeaderFormat}

// RequestHeaderNotCarriedValues is the closed list
// ExchangeRecord.RequestHeadersNotCarried draws from.
var RequestHeaderNotCarriedValues = func() []string {
	var out []string
	for _, name := range requestPreferenceNames {
		out = append(out, name+":"+RequestHeaderValueNotCarriable)
	}
	return append(out,
		shnsdk.FrameHeaderPrefer+":"+RequestHeaderRecipientDoesNotRead,
		shnsdk.FrameHeaderPrefer+":"+RequestHeaderOverFrameLimit,
		shnsdk.FrameHeaderPrefer+":"+RequestHeaderRecipientConfigured,
		shnsdk.FrameHeaderPrefer+":"+RequestHeaderRecipientAnsweredFromRecords,
		shnsdk.FrameHeaderFormat+":"+RequestHeaderGivenMoreThanOnce,
		shnsdk.FrameHeaderPrefer+":"+RequestHeaderAnswerFormNotCarried,
		shnsdk.FrameHeaderAccept+":"+RequestHeaderAnswerFormNotCarried,
		shnsdk.FrameHeaderFormat+":"+RequestHeaderAnswerFormNotCarried,
		shnsdk.FrameHeaderPrefer+":"+RequestHeaderAsyncAnswer)
}()

// refusalFormatOnQueryLeg refuses a request frame stating format on a leg
// whose frame already carries the requester's query as its system sent it (a
// read's path, a topic Subscription's interaction): the _format parameter is
// in that query, and a second one would double or contradict it. A requester's
// gateway never frames one there, so it bites only a nonconforming gateway's
// frame, never a participant's request.
const refusalFormatOnQueryLeg = "a request's format is not framed on a leg that carries its query"

// refusalFormatNotQueryValue refuses a request frame whose format is not one
// raw query parameter value: the forward's query would read it as another
// parameter, or as none. A requester's gateway frames only the value its
// system's query stated, so it bites only a nonconforming gateway's frame.
const refusalFormatNotQueryValue = "a request's format is framed only as one query parameter value, as sent"

// refusalPreferenceNotFieldValue refuses a request frame whose Prefer or
// Accept is not a value an HTTP field carries exactly (a control character,
// NUL, not UTF-8): the forward to the recipient's system could not carry it
// as framed. A participant's system cannot send one over HTTP and a
// requester's gateway frames only what its system sent, so it bites only a
// nonconforming gateway's frame. An empty value is no preference, never this.
const refusalPreferenceNotFieldValue = "a request's Prefer and Accept are framed only as HTTP field values, as sent"

// isRawQueryValue reports whether v is one parameter value of a query as sent
// (RFC 3986 query characters, percent-encoding well formed), naming no other
// parameter: no '&', and no '#', which would end the query.
func isRawQueryValue(v string) bool {
	if v == "" {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case isASCIIAlnum(c):
		case strings.IndexByte("-._~!$'()*+,;=:@/?", c) >= 0:
		case c == '%':
			if i+2 >= len(v) || !isHexDigit(v[i+1]) || !isHexDigit(v[i+2]) {
				return false
			}
			i += 2
		default:
			return false
		}
	}
	return true
}

func isHexDigit(c byte) bool {
	return strings.IndexByte("0123456789abcdefABCDEF", c) >= 0
}

// isASCIIAlnum reports whether c is an ASCII letter or digit.
func isASCIIAlnum(c byte) bool {
	return strings.IndexByte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ", c) >= 0
}

// requestPreferences are the preferences a request frame states, or a
// participant's system sent, each as it came, and whether it states each.
type requestPreferences struct {
	prefer, accept, format          string
	hasPrefer, hasAccept, hasFormat bool
}

// headers are the frame headers p's preferences ride in.
func (p requestPreferences) headers() map[string]string {
	h := map[string]string{}
	if p.hasPrefer {
		h[shnsdk.FrameHeaderPrefer] = p.prefer
	}
	if p.hasAccept {
		h[shnsdk.FrameHeaderAccept] = p.accept
	}
	if p.hasFormat {
		h[shnsdk.FrameHeaderFormat] = p.format
	}
	return h
}

// names are the frame headers p states, in requestPreferenceNames order.
func (p requestPreferences) names() []string {
	var out []string
	h := p.headers()
	for _, name := range requestPreferenceNames {
		if _, ok := h[name]; ok {
			out = append(out, name)
		}
	}
	return out
}

// legCarriesQuery reports whether a request frame on legType already carries
// its requester's query as sent: a read's path (legSpec.ReadPath) or a topic
// Subscription's interaction (legSpec.Subscribe). Its _format is there, and is
// never framed apart from it.
func legCarriesQuery(legType string) bool {
	spec, _ := legSpecFor(legType)
	return spec.ReadPath || spec.Subscribe
}

// preferStatesRespondAsync reports whether v, a Prefer field value, states
// the respond-async preference (preferStates).
func preferStatesRespondAsync(v string) bool { return preferStates(v, "respond-async") }

// preferStates reports whether v, a Prefer field value, names want: read by
// RFC 7240's structure, a list of preferences separated by commas outside
// quoted strings, each a token before its "=" value and its ";" parameters,
// each a token before its own "=" value. want counts where it is a
// preference's token or a parameter's (compared case-insensitively): some
// recipient parsers split a Prefer on ";" as on ",", and read a parameter as
// a preference. A quoted string opens only where a value does, after "=",
// and is one only once it closes: a stray quote elsewhere, or one never
// closed, is part of the text it stands in, never a quote that hides the
// separators after it.
func preferStates(v, want string) bool {
	literal := map[int]bool{} // quotes read as text: each one a scan found unclosed
	for {
		found, unclosed := preferScan(v, want, literal)
		if unclosed < 0 {
			return found
		}
		literal[unclosed] = true
	}
}

// preferScan is one pass of preferStates, reading the quotes at literal as
// text. It reports whether v names want and, when v ends inside a quoted
// string, the index of the quote that opened it (-1 otherwise): that quote
// is no quoted string's, and the pass is made again with it read as text.
func preferScan(v, want string, literal map[int]bool) (bool, int) {
	inQuote, escaped, start, opened := false, false, 0, -1
	var last byte // the last byte outside a quoted string that is not whitespace
	name := func(elem string) string {
		if i := strings.IndexByte(elem, '='); i >= 0 {
			elem = elem[:i]
		}
		return strings.TrimSpace(elem)
	}
	found := false
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case escaped:
			escaped = false
		case inQuote && c == '\\':
			escaped = true
		case inQuote && c == '"':
			inQuote = false
			last = c
		case c == '"' && last == '=' && !literal[i]:
			inQuote, opened = true, i
		case (c == ',' || c == ';') && !inQuote:
			if strings.EqualFold(name(v[start:i]), want) {
				found = true
			}
			start, last = i+1, c
		case !inQuote && c != ' ' && c != '\t':
			last = c
		}
	}
	if inQuote {
		return false, opened
	}
	return found || strings.EqualFold(name(v[start:]), want), -1
}

// leaveOutAsyncPrefer is p without its Prefer when that states the
// respond-async preference, recorded in notCarried (RequestHeaderAsyncAnswer).
func (p requestPreferences) leaveOutAsyncPrefer(notCarried []string) (requestPreferences, []string) {
	if p.hasPrefer && preferStatesRespondAsync(p.prefer) {
		notCarried = append(notCarried, shnsdk.FrameHeaderPrefer+":"+RequestHeaderAsyncAnswer)
		p = p.without(shnsdk.FrameHeaderPrefer)
	}
	return p, notCarried
}

// participantRequestPreferences reads the preferences r, a request from the
// participant's own system, states for a leg of legType, and the not-carried
// record of each that cannot be carried as sent. Prefer and Accept are each
// the field whole: lines given more than once are one field, joined with ", "
// as HTTP joins them. _format is its raw value in the query, as sent, never
// decoded: a query naming it more than once states no one value. A subscribe
// leg's Prefer rides in its own frame header (subscribeFrame) under that
// leg's rule, and a leg carrying its query carries its _format there, so
// neither is read here. Accept, _format and a Prefer stating return are
// recorded and left out on every leg (leaveOutAnswerForm,
// RequestHeaderAnswerFormNotCarried).
func participantRequestPreferences(r *http.Request, legType string) (requestPreferences, []string) {
	var p requestPreferences
	var notCarried []string
	field := func(name string) (string, bool) {
		values := r.Header.Values(name)
		if len(values) == 0 {
			return "", false
		}
		return strings.Join(values, ", "), true
	}
	spec, _ := legSpecFor(legType)
	if !spec.Subscribe {
		p.prefer, p.hasPrefer = field("Prefer")
	}
	p.accept, p.hasAccept = field("Accept")
	if !legCarriesQuery(legType) && r.URL != nil {
		var formats []string
		for _, pair := range strings.Split(r.URL.RawQuery, "&") {
			if name, value, _ := strings.Cut(pair, "="); name == "_format" {
				formats = append(formats, value)
			}
		}
		switch len(formats) {
		case 0:
		case 1:
			p.format, p.hasFormat = formats[0], true
		default:
			notCarried = append(notCarried, shnsdk.FrameHeaderFormat+":"+RequestHeaderGivenMoreThanOnce)
		}
	}
	// An empty value is one the frame leaves out, so it is not carriable
	// either; nor is a _format that is not one raw query value.
	for _, name := range requestPreferenceNames {
		v, ok := p.headers()[name]
		if ok && (v == "" || !shnsdk.FrameCarriesHeaderValue(v) || (name == shnsdk.FrameHeaderFormat && !isRawQueryValue(v))) {
			notCarried = append(notCarried, name+":"+RequestHeaderValueNotCarriable)
			p = p.without(name)
		}
	}
	p, notCarried = p.leaveOutAsyncPrefer(notCarried)
	p, notCarried = p.leaveOutAnswerForm(notCarried)
	return p, notCarried
}

// leaveOutAnswerForm is p without its Accept and _format, and without a
// Prefer that states the return preference, which asks for another form of
// the answer (RFC 7240 §4.2: minimal, an OperationOutcome) just as Accept
// does; each is recorded in notCarried (RequestHeaderAnswerFormNotCarried).
// A Prefer stating other preferences only is carried.
func (p requestPreferences) leaveOutAnswerForm(notCarried []string) (requestPreferences, []string) {
	if p.hasPrefer && preferStates(p.prefer, "return") {
		notCarried = append(notCarried, shnsdk.FrameHeaderPrefer+":"+RequestHeaderAnswerFormNotCarried)
		p = p.without(shnsdk.FrameHeaderPrefer)
	}
	for _, name := range []string{shnsdk.FrameHeaderAccept, shnsdk.FrameHeaderFormat} {
		if _, ok := p.headers()[name]; ok {
			notCarried = append(notCarried, name+":"+RequestHeaderAnswerFormNotCarried)
			p = p.without(name)
		}
	}
	return p, notCarried
}

// without is p stating no name.
func (p requestPreferences) without(name string) requestPreferences {
	switch name {
	case shnsdk.FrameHeaderPrefer:
		p.prefer, p.hasPrefer = "", false
	case shnsdk.FrameHeaderAccept:
		p.accept, p.hasAccept = "", false
	case shnsdk.FrameHeaderFormat:
		p.format, p.hasFormat = "", false
	}
	return p
}

// requestPreferencesKey carries the preferences an inbound request frame
// states, for the leg's forward to the participant's own system.
type requestPreferencesKey struct{}

// withRequestPreferences returns ctx carrying p for the leg's own forward
// (nativeResponder.sendVia).
func withRequestPreferences(ctx context.Context, p requestPreferences) context.Context {
	return context.WithValue(ctx, requestPreferencesKey{}, p)
}

// requestPreferencesFrom is the preferences withRequestPreferences set.
func requestPreferencesFrom(ctx context.Context) requestPreferences {
	p, _ := ctx.Value(requestPreferencesKey{}).(requestPreferences)
	return p
}

// inboundFramePreferences reads the preferences an inbound request frame
// states, as they came, and the not-carried record of each it leaves out.
// Accept and format are read on any leg, and Prefer on any leg but a
// subscribe leg's, whose frame carries it under that leg's rule
// (inboundFrameSubscription). An empty value states none. A Prefer or Accept
// that is not an HTTP field value is refused (400,
// refusalPreferenceNotFieldValue). A frame stating format on a leg that
// carries its query is refused (400, refusalFormatOnQueryLeg), and so is one
// whose format is not one query value (400, refusalFormatNotQueryValue). An
// Accept, a format or a Prefer stating return is left out and recorded
// (leaveOutAnswerForm, RequestHeaderAnswerFormNotCarried): the gateway asks
// its system for the answer the leg's readers read. A payload that is not a
// frame states none.
func inboundFramePreferences(legType string, payload []byte) (requestPreferences, []string, int, string) {
	if !shnsdk.IsFramed(payload) {
		return requestPreferences{}, nil, 0, ""
	}
	hdr, _, err := shnsdk.DecodeHTTPFrame(payload)
	if err != nil {
		return requestPreferences{}, nil, http.StatusBadRequest, "request frame decode failed"
	}
	var p requestPreferences
	var notCarried []string
	spec, _ := legSpecFor(legType)
	if !spec.Subscribe {
		p.prefer, p.hasPrefer = hdr.Headers[shnsdk.FrameHeaderPrefer]
	}
	p.accept, p.hasAccept = hdr.Headers[shnsdk.FrameHeaderAccept]
	p.format, p.hasFormat = hdr.Headers[shnsdk.FrameHeaderFormat]
	for _, name := range requestPreferenceNames {
		if v, ok := p.headers()[name]; ok && v == "" {
			p = p.without(name)
		}
	}
	if p.hasFormat && legCarriesQuery(legType) {
		return requestPreferences{}, nil, http.StatusBadRequest, refusalFormatOnQueryLeg
	}
	if p.hasFormat && !isRawQueryValue(p.format) {
		return requestPreferences{}, nil, http.StatusBadRequest, refusalFormatNotQueryValue
	}
	// A value no HTTP field carries exactly is malformed framing between the
	// gateways (refusalPreferenceNotFieldValue).
	for _, name := range []string{shnsdk.FrameHeaderPrefer, shnsdk.FrameHeaderAccept} {
		if v, ok := p.headers()[name]; ok && !shnsdk.FrameCarriesHeaderValue(v) {
			return requestPreferences{}, nil, http.StatusBadRequest, refusalPreferenceNotFieldValue
		}
	}
	p, notCarried = p.leaveOutAsyncPrefer(notCarried)
	p, notCarried = p.leaveOutAnswerForm(notCarried)
	return p, notCarried, 0, ""
}

// applyRequestPreferences sets on req, the leg's forward to the participant's
// own system, the Prefer ctx carries, as framed, as an HTTP field: the only
// preference a recipient's gateway is left to send, since it leaves out a
// framed Accept and format (leaveOutAnswerForm). A Prefer forward names (the
// headers the leg's handler sets on this forward: a subscriber's sealed
// channel headers on a notification it delivers) wins: it is kept and the
// framed one recorded (RequestHeaderRecipientConfigured), so the field is
// never doubled or silently replaced. It notes the preferences forwarded
// (requestPreferencesForwarded).
func applyRequestPreferences(ctx context.Context, req *http.Request, forward http.Header) {
	p := requestPreferencesFrom(ctx)
	if !p.hasPrefer {
		return
	}
	x := exchangeOf(ctx)
	x.requestPreferencesForwarded()
	for k := range forward {
		if strings.EqualFold(k, "Prefer") {
			x.requestHeaderNotCarried(shnsdk.FrameHeaderPrefer + ":" + RequestHeaderRecipientConfigured)
			return
		}
	}
	req.Header.Set("Prefer", p.prefer)
}
